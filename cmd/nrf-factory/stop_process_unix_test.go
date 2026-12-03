//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// These tests build the real binary and drive main() the way an operator's
// terminal does: Ctrl+C is a SIGINT to the whole foreground process group.
// nrfutil is replaced by a shell script with the same three-process shape, so
// no probe or target is touched. Skipped with -short (they build and wait).

// fakeNRFUtilScript answers the calls the app makes and, for `device program`,
// runs launcher -> core -> device in the foreground with default signal
// handling. FAKE_DIR receives the pid files; FAKE_SECONDS is the write time.
const fakeNRFUtilScript = `#!/bin/sh
case "$1" in
  __device) echo $$ > "$FAKE_DIR/device.pid"; exec sleep "$FAKE_SECONDS" ;;
  __core)   echo $$ > "$FAKE_DIR/core.pid"; "$0" __device; exit $? ;;
esac
case "$1 $2" in
  "--version "*) echo "nrfutil 0.0.0-fake" ;;
  "device --version") echo "nrfutil-device 0.0.0-fake" ;;
  "device list") echo '{"type":"info","data":{"devices":[{"serialNumber":"FAKE0001","traits":{"jlink":true}}]}}' ;;
  "device program")
    echo $$ > "$FAKE_DIR/launcher.pid"
    echo "Programming (fake)"
    "$0" __core || exit $?
    echo done > "$FAKE_DIR/finished"
    echo "Verified (fake)"
    ;;
  *) echo "fake nrfutil: unexpected $*" >&2; exit 2 ;;
esac
`

var (
	buildAppOnce sync.Once
	builtAppPath string
	buildAppErr  error
)

func buildApp(t *testing.T) string {
	t.Helper()
	buildAppOnce.Do(func() {
		dir, err := os.MkdirTemp("", "nrf-factory-stop-test-")
		if err != nil {
			buildAppErr = err
			return
		}
		builtAppPath = filepath.Join(dir, "nrf-factory")
		out, err := exec.Command("go", "build", "-o", builtAppPath, ".").CombinedOutput()
		if err != nil {
			buildAppErr = errors.New("go build: " + err.Error() + "\n" + string(out))
		}
	})
	if buildAppErr != nil {
		t.Fatal(buildAppErr)
	}
	return builtAppPath
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type runningApp struct {
	t        *testing.T
	cmd      *exec.Cmd
	base     string
	token    string
	fakeDir  string
	tempDir  string
	stateDir string
	console  *syncBuffer
	output   *os.File
	exited   chan error
}

// startApp launches the binary as the leader of its own process group, the
// position it has when started from an interactive shell.
func startApp(t *testing.T, writeSeconds string) *runningApp {
	t.Helper()
	return launchApp(t, writeSeconds, false, t.TempDir())
}

// startAppWithState is startApp with a state directory shared across
// restarts, so markers left by one run are seen by the next.
func startAppWithState(t *testing.T, writeSeconds, stateDir string) *runningApp {
	t.Helper()
	return launchApp(t, writeSeconds, false, stateDir)
}

// startAppOnPipe is startApp with stdout and stderr both on one pipe, as in
// `nrf-factory 2>&1 | tee log`; closeOutput then plays the reader dying.
func startAppOnPipe(t *testing.T, writeSeconds string) *runningApp {
	t.Helper()
	return launchApp(t, writeSeconds, true, t.TempDir())
}

func launchApp(t *testing.T, writeSeconds string, sharedPipe bool, stateDir string) *runningApp {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
	binary := buildApp(t)
	fakeDir := t.TempDir()
	tempDir := t.TempDir()
	script := filepath.Join(fakeDir, "nrfutil")
	if err := os.WriteFile(script, []byte(fakeNRFUtilScript), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binary, "-dev", "-no-browser", "-addr", "127.0.0.1:0")
	cmd.Dir = t.TempDir()
	cmd.Env = append(appTestEnv(t),
		"NRFUTIL_PATH="+script,
		"NRFUTIL_HOME="+t.TempDir(),
		"FAKE_DIR="+fakeDir,
		"FAKE_SECONDS="+writeSeconds,
		"TMPDIR="+tempDir,
		"NRF_FACTORY_STATE_DIR="+stateDir,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	console := &syncBuffer{}
	var stdout io.Reader
	var output, outputWriter *os.File
	if sharedPipe {
		var err error
		output, outputWriter, err = os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdout = outputWriter
		cmd.Stderr = outputWriter
		stdout = output
	} else {
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = console
		stdout = pipe
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if outputWriter != nil {
		outputWriter.Close()
	}
	app := &runningApp{t: t, cmd: cmd, fakeDir: fakeDir, tempDir: tempDir, stateDir: stateDir, console: console, output: output, exited: make(chan error, 1)}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		for _, level := range treeLevels {
			if pid, ok := app.pid(level); ok && alive(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		if output != nil {
			_ = output.Close()
		}
	})

	urlCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			_, _ = io.WriteString(console, line+"\n")
			if rest, ok := strings.CutPrefix(line, "nRF Factory: "); ok {
				urlCh <- strings.TrimSpace(rest)
			}
		}
		app.exited <- cmd.Wait()
	}()
	var printed string
	select {
	case printed = <-urlCh:
	case <-time.After(20 * time.Second):
		t.Fatalf("app did not print its URL; console:\n%s", console.String())
	}
	parsed, err := url.Parse(printed)
	if err != nil {
		t.Fatalf("printed URL %q: %v", printed, err)
	}
	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil {
		t.Fatalf("printed URL %q fragment: %v", printed, err)
	}
	app.base = parsed.Scheme + "://" + parsed.Host
	app.token = fragment.Get("token")
	if app.token == "" {
		t.Fatalf("printed URL %q carries no #token=", printed)
	}

	request, err := http.NewRequest(http.MethodGet, app.base+"/api/state", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set(sessionTokenHeader, app.token)
	state, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(state.Body)
	state.Body.Close()
	if !strings.Contains(string(body), `"command":"`+script+`"`) {
		t.Fatalf("app is not using the fake nrfutil, refusing to flash: %s", body)
	}
	return app
}

func (a *runningApp) pid(level string) (int, bool) {
	raw, err := os.ReadFile(filepath.Join(a.fakeDir, level+".pid"))
	if err != nil {
		return 0, false
	}
	var pid int
	for _, c := range strings.TrimSpace(string(raw)) {
		if c < '0' || c > '9' {
			return 0, false
		}
		pid = pid*10 + int(c-'0')
	}
	return pid, pid > 0
}

func (a *runningApp) post(path, contentType string, body io.Reader) (*http.Response, error) {
	request, err := http.NewRequest(http.MethodPost, a.base+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Origin", a.base)
	request.Header.Set(sessionTokenHeader, a.token)
	return http.DefaultClient.Do(request)
}

// startFlash posts a firmware and returns a channel with the full NDJSON body.
func (a *runningApp) startFlash() <-chan string {
	a.t.Helper()
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	_ = writer.WriteField("side", "L")
	part, _ := writer.CreateFormFile("firmware", "app.hex")
	_, _ = io.WriteString(part, ":00000001FF\n")
	_ = writer.Close()

	result := make(chan string, 1)
	go func() {
		response, err := a.post("/api/flash", writer.FormDataContentType(), &form)
		if err != nil {
			result <- "POST failed: " + err.Error()
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		result <- string(body)
	}()
	return result
}

func (a *runningApp) waitForWrite() map[string]int {
	a.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		pids := map[string]int{}
		for _, level := range treeLevels {
			if pid, ok := a.pid(level); ok {
				pids[level] = pid
			}
		}
		if len(pids) == len(treeLevels) {
			return pids
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("fake write did not start, have %v; console:\n%s", pids, a.console.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (a *runningApp) closeOutput() {
	a.t.Helper()
	if err := a.output.Close(); err != nil {
		a.t.Fatalf("close the output pipe: %v", err)
	}
}

func (a *runningApp) assertTreeAlive(pids map[string]int, cause string) {
	a.t.Helper()
	for _, level := range treeLevels {
		if !alive(pids[level]) {
			a.t.Fatalf("%s (pid %d) died from %s; console:\n%s", level, pids[level], cause, a.console.String())
		}
	}
}

// ctrlC does what the terminal does: SIGINT to the app's process group.
func (a *runningApp) ctrlC() {
	a.t.Helper()
	if err := syscall.Kill(-a.cmd.Process.Pid, syscall.SIGINT); err != nil {
		a.t.Fatalf("signal process group: %v", err)
	}
}

func (a *runningApp) waitExit(limit time.Duration) int {
	a.t.Helper()
	select {
	case err := <-a.exited:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		if err != nil {
			a.t.Fatalf("wait: %v", err)
		}
		return 0
	case <-time.After(limit):
		a.t.Fatalf("app did not exit within %v; console:\n%s", limit, a.console.String())
		return -1
	}
}

func (a *runningApp) leftoverFirmware() []string {
	matches, _ := filepath.Glob(filepath.Join(a.tempDir, "nrf-factory-*.hex"))
	return matches
}

func lastLine(body string) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	return lines[len(lines)-1]
}

// One Ctrl+C during a flash: the write must finish untouched, the count goes
// up, and only then does the app exit cleanly.
func TestCtrlCOnceWaitsForRunningFlash(t *testing.T) {
	app := startApp(t, "3")
	flash := app.startFlash()
	pids := app.waitForWrite()

	app.ctrlC()
	time.Sleep(500 * time.Millisecond)
	app.assertTreeAlive(pids, "a single Ctrl+C")

	// Shutdown has begun: nothing new may start while the flash finishes.
	response, err := app.post("/api/detect", "application/json", nil)
	if err != nil {
		t.Fatalf("detect during shutdown: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusConflict {
		t.Errorf("detect during shutdown: status = %d, want %d", response.StatusCode, http.StatusConflict)
	}

	app.assertFlashCompleted(flash)
}

// A second Ctrl+C forces the stop: every nrfutil process is gone, the client
// is told the target may be partly written, nothing is counted, the temporary
// firmware is removed and the exit code says it was not a clean stop.
func TestCtrlCTwiceKillsRunningFlash(t *testing.T) {
	app := startApp(t, "60")
	flash := app.startFlash()
	pids := app.waitForWrite()

	app.ctrlC()
	time.Sleep(300 * time.Millisecond)
	app.ctrlC()

	begin := time.Now()
	code := app.waitExit(abortGrace + 10*time.Second)
	if code != 1 {
		t.Errorf("exit code = %d, want 1; console:\n%s", code, app.console.String())
	}
	if elapsed := time.Since(begin); elapsed > abortGrace {
		t.Errorf("forced stop took %v, want well inside abortGrace (%v)", elapsed, abortGrace)
	}
	assertTreeGone(t, pids)

	body := waitFor(t, flash, "flash response")
	last := lastLine(body)
	if !strings.Contains(last, `"level":"error"`) || !strings.Contains(last, flashAbortedMessage) || !strings.Contains(last, `"leftCount":0`) {
		t.Errorf("last flash event = %s", last)
	}
	if _, err := os.Stat(filepath.Join(app.fakeDir, "finished")); err == nil {
		t.Error("fake write ran to completion despite the forced stop")
	}
	if left := app.leftoverFirmware(); len(left) != 0 {
		t.Errorf("temporary firmware left behind: %v", left)
	}
	if console := app.console.String(); !strings.Contains(console, "強制停止") {
		t.Errorf("console does not announce the forced stop:\n%s", console)
	}
}

func (a *runningApp) assertFlashCompleted(flash <-chan string) {
	a.t.Helper()
	var body string
	select {
	case body = <-flash:
	case <-time.After(15 * time.Second):
		a.t.Fatalf("flash did not finish; console:\n%s", a.console.String())
	}
	if last := lastLine(body); !strings.Contains(last, `"success":true`) || !strings.Contains(last, `"leftCount":1`) {
		a.t.Errorf("last flash event = %s", last)
	}
	if code := a.waitExit(10 * time.Second); code != 0 {
		a.t.Errorf("exit code = %d, want 0; console:\n%s", code, a.console.String())
	}
	if _, err := os.Stat(filepath.Join(a.fakeDir, "finished")); err != nil {
		a.t.Errorf("fake write did not run to completion: %v", err)
	}
	if left := a.leftoverFirmware(); len(left) != 0 {
		a.t.Errorf("temporary firmware left behind: %v", left)
	}
}

// Ctrl+C, then the console window is closed (or the system asks the app to
// end): the SIGTERM must not count as the second Ctrl+C.
func TestCtrlCThenSIGTERMWaitsForRunningFlash(t *testing.T) {
	app := startApp(t, "3")
	flash := app.startFlash()
	pids := app.waitForWrite()

	app.ctrlC()
	time.Sleep(300 * time.Millisecond)
	if err := app.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	app.assertTreeAlive(pids, "Ctrl+C followed by SIGTERM")

	app.assertFlashCompleted(flash)
	console := app.console.String()
	if strings.Contains(console, "強制停止：") {
		t.Errorf("console announces a forced stop:\n%s", console)
	}
	if n := strings.Count(console, stopRequestNotice); n != 1 {
		t.Errorf("still-waiting notice printed %d times, want 1; console:\n%s", n, console)
	}
}

// Closing the terminal sends SIGHUP to the foreground job; it must stop the app
// the same way as one Ctrl+C, after the write has finished.
func TestSIGHUPWaitsForRunningFlash(t *testing.T) {
	skipIfSIGHUPIgnored(t)
	app := startApp(t, "3")
	flash := app.startFlash()
	pids := app.waitForWrite()

	if err := syscall.Kill(-app.cmd.Process.Pid, syscall.SIGHUP); err != nil {
		t.Fatalf("signal process group: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	app.assertTreeAlive(pids, "SIGHUP")

	app.assertFlashCompleted(flash)
}

// Output piped to tee, then the terminal is closed: tee dies first, and the
// app's next console write after the SIGHUP must not kill it mid-flash.
func TestSIGHUPWithBrokenOutputPipeWaitsForRunningFlash(t *testing.T) {
	skipIfSIGHUPIgnored(t)
	app := startAppOnPipe(t, "3")
	flash := app.startFlash()
	pids := app.waitForWrite()

	app.closeOutput()
	if err := syscall.Kill(-app.cmd.Process.Pid, syscall.SIGHUP); err != nil {
		t.Fatalf("signal process group: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	app.assertTreeAlive(pids, "SIGHUP with a broken output pipe")

	app.assertFlashCompleted(flash)
}

func skipIfSIGHUPIgnored(t *testing.T) {
	t.Helper()
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("the test process ignores SIGHUP (e.g. run under nohup), so the app never receives it")
	}
}

func TestCtrlCWhileIdleExitsCleanly(t *testing.T) {
	app := startApp(t, "1")
	app.ctrlC()
	if code := app.waitExit(10 * time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0; console:\n%s", code, app.console.String())
	}
}

func TestNonLoopbackAddrRefusesToStart(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
	binary := buildApp(t)
	fakeDir := t.TempDir()
	script := filepath.Join(fakeDir, "nrfutil")
	if err := os.WriteFile(script, []byte(fakeNRFUtilScript), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binary, "-dev", "-no-browser", "-addr", "0.0.0.0:0")
	cmd.Dir = t.TempDir()
	cmd.Env = append(appTestEnv(t),
		"NRFUTIL_PATH="+script,
		"NRFUTIL_HOME="+t.TempDir(),
		"FAKE_DIR="+fakeDir,
		"FAKE_SECONDS=1",
		"TMPDIR="+t.TempDir(),
		"NRF_FACTORY_STATE_DIR="+t.TempDir(),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout := &syncBuffer{}
	stderr := &syncBuffer{}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var err error
	select {
	case err = <-exited:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-exited
		t.Fatalf("app still running after 10s with a non-loopback address; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("exit = %v, want exit code 2; stdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), `監聽位址 "0.0.0.0:0" 不是 loopback 位址`) {
		t.Errorf("stderr does not show the address being refused before listening:\n%s", stderr.String())
	}
}
