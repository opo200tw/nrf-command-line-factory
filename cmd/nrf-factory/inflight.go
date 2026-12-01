package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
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
)

var inflightNameRe = regexp.MustCompile(`^flash-\d+-\d+\.json$`)

type inflightRecord struct {
	Project  string    `json:"project"`
	Side     string    `json:"side"`
	Firmware string    `json:"firmware"`
	Started  time.Time `json:"started"`
	Done     bool      `json:"done,omitempty"`
}

var inflightDoneContent = []byte(`{"done":true}`)

func inflightDone(data []byte) bool {
	var record inflightRecord
	return json.Unmarshal(data, &record) == nil && record.Done
}

type inflightMarker struct {
	file *os.File
	path string
	once sync.Once
}

func inflightName(pid int, started time.Time) string {
	return fmt.Sprintf("flash-%d-%d.json", pid, started.UnixNano())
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
	return &inflightMarker{file: file, path: path}, nil
}

func (m *inflightMarker) release() {
	if m == nil {
		return
	}
	m.once.Do(func() { releaseInflight(m.file, m.path) })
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
	return "上次有一筆燒錄沒有得到結果（" + strings.Join(parts, "、") + "）" + inflightNoticeEnd
}

func validInflight(record inflightRecord) bool {
	return (record.Side == "L" || record.Side == "R") &&
		record.Firmware != "" &&
		!strings.ContainsAny(record.Firmware, `/\`) &&
		!record.Started.IsZero()
}
