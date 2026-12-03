package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxRunLogAge = 30 * 24 * time.Hour
	// maxRunLogs only stops the directory from growing without bound; age is
	// the real retention rule, since -version and -check runs also leave logs.
	maxRunLogs    = 500
	runLogTimeFmt = "20060102-150405"
)

var runLogNameRe = regexp.MustCompile(`^nrf-factory-\d{8}-\d{6}-\d+\.log$`)

func stateDir() (string, error) {
	if dir := os.Getenv("NRF_FACTORY_STATE_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "nrf-factory"), nil
}

func runLogName(now time.Time, pid int) string {
	return fmt.Sprintf("nrf-factory-%s-%d.log", now.Format(runLogTimeFmt), pid)
}

// openRunLog prunes old logs before creating this run's, so maxRunLogs
// counts the new file: at most maxRunLogs remain after it is created.
func openRunLog(dir string, now time.Time, pid int) (*os.File, error) {
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return nil, err
	}
	pruneLogs(logs, now, maxRunLogs-1, maxRunLogAge)
	return os.OpenFile(filepath.Join(logs, runLogName(now, pid)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

// pruneLogs removes logs older than maxAge by modification time, then the
// oldest beyond the newest keep. Removal errors are ignored: on Windows another running
// instance holds its own log open.
func pruneLogs(dir string, now time.Time, keep int, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type runLog struct {
		path    string
		modTime time.Time
	}
	var logs []runLog
	for _, e := range entries {
		if !e.Type().IsRegular() || !runLogNameRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		logs = append(logs, runLog{filepath.Join(dir, e.Name()), info.ModTime()})
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].modTime.After(logs[j].modTime) })
	for i, l := range logs {
		if i >= keep || now.Sub(l.modTime) > maxAge {
			_ = os.Remove(l.path)
		}
	}
}

// teeWriter writes to every writer and ignores their errors. io.MultiWriter
// stops at the first failure, and a GUI build's stdout is an invalid handle
// that would then keep everything out of the log file.
type teeWriter []io.Writer

func (t teeWriter) Write(p []byte) (int, error) {
	for _, w := range t {
		_, _ = w.Write(p)
	}
	return len(p), nil
}

// Callers must write whole lines in one Write; otherwise fragments from
// different sources end up joined on one line.
type stampWriter struct {
	mu      sync.Mutex
	w       io.Writer
	now     func() time.Time
	midLine bool
}

func (s *stampWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var buf bytes.Buffer
	for rest := p; len(rest) > 0; {
		if !s.midLine {
			buf.WriteString(s.now().Format("2006-01-02 15:04:05.000 "))
		}
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line = rest[:i+1]
		}
		buf.Write(line)
		rest = rest[len(line):]
		s.midLine = line[len(line)-1] != '\n'
	}
	_, _ = s.w.Write(buf.Bytes())
	return len(p), nil
}

type runLogging struct {
	stdout io.Writer
	stderr io.Writer
	file   io.Writer
	close  func() error
	handle uintptr
}

// setupRunLog never fails: without a log file the program still runs and
// writes only to the console, after one warning on stderr.
func setupRunLog(stdout, stderr io.Writer, now time.Time, pid int) runLogging {
	dir, err := stateDir()
	var f *os.File
	if err == nil {
		f, err = openRunLog(dir, now, pid)
	}
	if err != nil {
		fmt.Fprintf(stderr, "無法建立記錄檔，本次執行不寫記錄檔：%v\n", err)
		return runLogging{stdout: stdout, stderr: stderr, file: io.Discard, close: func() error { return nil }}
	}
	file := &stampWriter{w: f, now: time.Now}
	return runLogging{
		stdout: teeWriter{stdout, file},
		stderr: teeWriter{stderr, file},
		file:   file,
		close:  f.Close,
		handle: f.Fd(),
	}
}

// startRunLog also routes the log package through the run log, so log.Fatal
// and the HTTP server's error log reach the file.
func startRunLog(stdout, stderr io.Writer, now time.Time, pid int) runLogging {
	logs := setupRunLog(stdout, stderr, now, pid)
	log.SetOutput(logs.stderr)
	return logs
}

func (a *app) attachRunLog(logs runLogging) {
	a.runLog = logs.file
	a.console = logs.stdout
}

// Callers of toolCheckLine hold a.mu once the server is running.
func (a *app) toolCheckLine(prefix string) string {
	s := a.toolProbe
	var parts []string
	if a.toolBlock != "" && a.toolRejected != "" {
		parts = append(parts, a.toolRejected)
	}
	if a.toolSource != "" {
		parts = append(parts, "nrfutil 來源："+sourceLabel(a.toolSource))
	}
	if s.path != "" {
		nrfutil := "nrfutil：" + s.path
		if s.coreVersion != "" {
			nrfutil += " · " + s.coreVersion
		}
		parts = append(parts, nrfutil)
	}
	if s.deviceVersion != "" {
		parts = append(parts, "nrfutil device："+s.deviceVersion)
	}
	switch {
	case s.jLinkReady:
		parts = append(parts, "J-Link 軟體："+s.jLinkDetail)
	case s.jLinkDetail != "":
		parts = append(parts, "J-Link 軟體：未就緒")
	default:
		parts = append(parts, "J-Link 軟體：未檢查（nrfutil 或 device 命令未就緒）")
	}
	parts = append(parts, "狀態："+a.statusMessageLocked())
	return prefix + logSafe(strings.Join(parts, "；"))
}

func (a *app) toolCheckLog(prefix string) string {
	line := a.toolCheckLine(prefix)
	if a.toolProbe.jLinkExe != "" {
		line += "\n" + logSafe(a.toolProbe.jLinkExe)
	}
	return line
}

// logSafe keeps an uploaded file name containing a newline from forging a
// separate line in the run log.
func logSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
