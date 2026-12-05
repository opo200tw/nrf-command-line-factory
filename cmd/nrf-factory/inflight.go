package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	inflightDirName   = "inflight"
	maxInflightBytes  = 4096
	inflightTimeFmt   = "2006-01-02 15:04:05"
	inflightNoticeEnd = "：程式在燒錄中被結束，目標可能已經寫完也可能沒有，請重新燒錄那一片確認"
	inflightBareNote  = "上次有一筆燒錄沒有得到結果：程式在燒錄中被結束，請重新燒錄那一片確認"
	inflightFailedEnd = "：目標的內容不確定，請重新燒錄那一片確認"
)

// A temporary or claim file lives for milliseconds; one this old was left by a
// process that died mid-step and holds nothing anyone still needs.
const inflightLeftoverAge = time.Hour

// Same bound as staleFirmwareAge: a flash and the kill after its timeout end within it.
const inflightActiveAge = staleFirmwareAge

var (
	inflightNameRe  = regexp.MustCompile(`^flash-\d+-\d+\.json$`)
	inflightTempRe  = regexp.MustCompile(`^\.flash-\d+-\d+\.json\.tmp$`)
	inflightClaimRe = regexp.MustCompile(`^\.flash-\d+-\d+\.json\.claim-\d+-(\d+)$`)
)

type inflightRecord struct {
	Project  string    `json:"project"`
	Side     string    `json:"side"`
	Firmware string    `json:"firmware"`
	Started  time.Time `json:"started"`
	Done     bool      `json:"done,omitempty"`
	// Markers from older versions lack it and keep the older notice.
	WriteFailed bool `json:"writeFailed,omitempty"`
}

var inflightDoneContent = []byte(`{"done":true}`)

func inflightDone(data []byte) bool {
	var record inflightRecord
	return json.Unmarshal(data, &record) == nil && record.Done
}

type inflightMarker struct {
	file   *os.File
	path   string
	record inflightRecord
	once   sync.Once
}

func inflightName(pid int, started time.Time) string {
	return fmt.Sprintf("flash-%d-%d.json", pid, started.UnixNano())
}

func inflightTempPath(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
}

// The claim time is in the name because a rename keeps the marker's own
// modification time, which is as old as the flash.
func inflightClaimPath(path string, pid int, now time.Time) string {
	return filepath.Join(filepath.Dir(path), fmt.Sprintf(".%s.claim-%d-%d", filepath.Base(path), pid, now.UnixNano()))
}

func removeInflightLeftovers(dir string, entries []os.DirEntry, now time.Time) {
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		var made time.Time
		if m := inflightClaimRe.FindStringSubmatch(e.Name()); m != nil {
			ns, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil {
				continue
			}
			made = time.Unix(0, ns)
		} else if inflightTempRe.MatchString(e.Name()) {
			info, err := e.Info()
			if err != nil {
				continue
			}
			made = info.ModTime()
		} else {
			continue
		}
		if now.Sub(made) > inflightLeftoverAge {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func writeInflightMarker(dir string, record inflightRecord, pid int) (*inflightMarker, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, inflightName(pid, record.Started))
	file, err := createInflight(path, data)
	if err != nil {
		return nil, err
	}
	return &inflightMarker{file: file, path: path, record: record}, nil
}

// The rewrite goes over the old content in place without truncating: the new
// record only adds a field, so it is longer and leaves no old bytes behind, and
// the marker is never empty for a scan to misread.
func (m *inflightMarker) markWriteFailed() error {
	if m == nil {
		return nil
	}
	record := m.record
	record.WriteFailed = true
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if _, err := m.file.WriteAt(data, 0); err != nil {
		return err
	}
	return m.file.Sync()
}

func (m *inflightMarker) release() {
	if m == nil {
		return
	}
	m.once.Do(func() { releaseInflight(m.file, m.path) })
}

// Logoff and shutdown end nrfutil before the program hears of it: on a Windows
// 11 VM on 2026-12-05 the failed result came before the termination signal by
// 1.8 s and 1.16 s (logoff) and 0.6 s and 0.43 s (shutdown), two runs each.
const failedMarkerHold = 10 * time.Second

// A marker held after keep has a nil timer.
type markerHold struct {
	mu      sync.Mutex
	period  time.Duration
	kept    bool
	markers map[*inflightMarker]*time.Timer
}

// hold records the failed write in the marker only while no stop has begun:
// a failure that arrives after the stop began, a forced stop's included, may
// have been caused by the stop, so its marker keeps the cut-off notice. The
// check and the rewrite share the lock with keep, so a stop cannot slip
// between them.
func (h *markerHold) hold(m *inflightMarker) error {
	if m == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.markers == nil {
		h.markers = map[*inflightMarker]*time.Timer{}
	}
	if h.kept {
		h.markers[m] = nil
		return nil
	}
	err := m.markWriteFailed()
	h.markers[m] = time.AfterFunc(h.period, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.markers[m]; ok && !h.kept {
			delete(h.markers, m)
			m.release()
		}
	})
	return err
}

func (h *markerHold) keep() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kept = true
}

func (h *markerHold) drop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.kept {
		return
	}
	for m, timer := range h.markers {
		timer.Stop()
		m.release()
	}
	h.markers = nil
}

func readInflight(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxInflightBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxInflightBytes {
		return nil, errors.New("inflight marker too large")
	}
	return data, nil
}

func scanInflight(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	removeInflightLeftovers(dir, entries, time.Now())
	var notices []string
	for _, e := range entries {
		if !e.Type().IsRegular() || !inflightNameRe.MatchString(e.Name()) {
			continue
		}
		data, ok := claimInflight(filepath.Join(dir, e.Name()))
		if !ok || inflightDone(data) {
			continue
		}
		notices = append(notices, inflightNotice(data))
	}
	return notices
}

// Listing only: opening a marker can fail the Windows holder's delete, and a probing flock makes a concurrent scan skip it.
func inflightActive(dir string, now time.Time) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !inflightNameRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		// A real record is always longer than the done content the Windows holder rewrites its marker to.
		if info.Size() == int64(len(inflightDoneContent)) {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".json")
		ns, err := strconv.ParseInt(stem[strings.LastIndexByte(stem, '-')+1:], 10, 64)
		if err != nil {
			continue
		}
		// An unheld marker still counts while young: nrfutil keeps writing after the app is hard-stopped.
		// A start far in the future means the clock was set back, and would otherwise skip every check.
		if age := now.Sub(time.Unix(0, ns)); age < inflightActiveAge && age > -inflightActiveAge {
			return true
		}
	}
	return false
}

func inflightNotice(data []byte) string {
	var record inflightRecord
	if json.Unmarshal(data, &record) != nil || !validInflight(record) {
		return inflightBareNote
	}
	var parts []string
	if record.Project != "" {
		parts = append(parts, record.Project)
	}
	parts = append(parts, record.Side+" 側", record.Firmware, record.Started.Local().Format(inflightTimeFmt))
	details := "（" + strings.Join(parts, "、") + "）"
	if record.WriteFailed {
		return logSafe("上次有一筆燒錄執行過寫入命令但沒有成功，程式隨後停止" + details + inflightFailedEnd)
	}
	return logSafe("上次有一筆燒錄沒有得到結果" + details + inflightNoticeEnd)
}

func validInflight(record inflightRecord) bool {
	return (record.Side == "L" || record.Side == "R") &&
		record.Firmware != "" &&
		!strings.ContainsAny(record.Firmware, `/\`) &&
		!record.Started.IsZero()
}
