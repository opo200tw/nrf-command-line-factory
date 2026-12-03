package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const (
	flashAbortedMessage   = "燒錄已被強制中止，目標可能只寫入一部分，請重新燒錄"
	flashTimeoutMessage   = "燒錄逾時，已停止 nrfutil"
	installAbortedMessage = "安裝已被強制中止"
	installTimeoutMessage = "安裝逾時"
	detectAbortedMessage  = "偵測已被強制中止"
	detectTimeoutMessage  = "偵測逾時"
)

// blockingRunner answers `device list` and then blocks every other command
// until its context ends, the way a real nrfutil is killed by execCommand.
// started receives the args of each blocked command.
func blockingRunner(started chan<- []string) commandRunner {
	return gatedRunner(started, nil)
}

func waitFor[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// A forced stop must end the running flash as a failure: error event with the
// "partly written" warning, no count, busy released, temporary firmware gone.
func TestAbortOperationsFailsRunningFlash(t *testing.T) {
	started := make(chan []string, 1)
	application := newApp("nrfutil", blockingRunner(started), true, "ready")

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, flashRequest(t, "R", "app.hex", ":00000001FF\n"))
		close(done)
	}()
	args := waitFor(t, started, "program stage")
	firmwarePath := args[indexOf(args, "--firmware")+1]
	if _, err := os.Stat(firmwarePath); err != nil {
		t.Fatalf("temporary firmware missing during program: %v", err)
	}
	if !application.isBusy() {
		t.Fatal("not busy during program")
	}

	application.abortOperations()
	waitFor(t, done, "flash handler to return after abort")

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success {
		t.Fatalf("last event = %+v", last)
	}
	if last.Message != flashAbortedMessage {
		t.Errorf("message = %q, want %q", last.Message, flashAbortedMessage)
	}
	if last.State == nil || last.State.LeftCount != 0 || last.State.RightCount != 0 || last.State.Busy {
		t.Errorf("state = %+v, want both counts 0 and not busy", last.State)
	}
	if application.isBusy() {
		t.Error("still busy after the aborted flash returned")
	}
	if _, err := os.Stat(firmwarePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary firmware still present after abort (stat err = %v)", err)
	}
}

// The handler's own timeout must keep its own message, so the operator can
// tell "nrfutil hung" apart from "someone forced a stop".
func TestFlashTimeoutKeepsItsOwnMessage(t *testing.T) {
	started := make(chan []string, 1)
	application := newApp("nrfutil", blockingRunner(started), true, "ready")
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	application.opCtx = expired

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, flashRequest(t, "L", "app.hex", ":00000001FF\n"))
		close(done)
	}()
	// In a goroutine so a flash that ignores opCtx fails here instead of
	// hanging the suite for the full flashTimeout.
	waitFor(t, done, "flash handler to return after its deadline")

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != flashTimeoutMessage {
		t.Fatalf("last event = %+v, want error %q", last, flashTimeoutMessage)
	}
	if last.State == nil || last.State.LeftCount != 0 || last.State.Busy || application.isBusy() {
		t.Errorf("state = %+v, isBusy = %v", last.State, application.isBusy())
	}
}

// Closing the browser tab must NOT abort a write; only abortOperations may.
// (The request-cancellation test covers the success path; this pins that the
// two cancellation sources stay separate after the opCtx change.)
func TestRequestCancellationIsNotAnAbort(t *testing.T) {
	started := make(chan []string, 1)
	application := newApp("nrfutil", blockingRunner(started), true, "ready")

	requestCtx, cancelRequest := context.WithCancel(context.Background())
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, flashRequest(t, "L", "app.hex", ":00000001FF\n").WithContext(requestCtx))
		close(done)
	}()
	waitFor(t, started, "program stage")

	cancelRequest()
	select {
	case <-done:
		t.Fatal("flash ended when only the HTTP request was cancelled")
	case <-time.After(150 * time.Millisecond):
	}
	if !application.isBusy() {
		t.Fatal("busy released when only the HTTP request was cancelled")
	}

	application.abortOperations()
	waitFor(t, done, "flash handler to return after abort")
}

func TestAbortOperationsFailsRunningInstall(t *testing.T) {
	started := make(chan []string, 1)
	application := newApp("nrfutil", blockingRunner(started), false, "缺 device command")
	var probeCalls atomic.Int32
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{message: "仍缺 device command"}
	}
	var runLog bytes.Buffer
	application.runLog = &runLog

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleInstallDevice(recorder, httptest.NewRequest(http.MethodPost, "/api/install-device", nil))
		close(done)
	}()
	waitFor(t, started, "install to start")
	application.abortOperations()
	waitFor(t, done, "install handler to return after abort")

	// The re-probe runs real tools and can take seconds; a forced stop must not
	// wait for it.
	if got := probeCalls.Load(); got != 0 {
		t.Errorf("preflight probe ran %d time(s) after a forced stop", got)
	}

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != installAbortedMessage {
		t.Fatalf("last event = %+v, want error %q", last, installAbortedMessage)
	}
	assertInstallLogged(t, runLog.String(), installAbortedMessage)
	if last.State == nil || last.State.Busy || application.isBusy() {
		t.Errorf("state = %+v, isBusy = %v", last.State, application.isBusy())
	}
}

func TestInstallTimeoutHasItsOwnMessage(t *testing.T) {
	started := make(chan []string, 1)
	application := newApp("nrfutil", blockingRunner(started), false, "缺 device command")
	var probeCalls atomic.Int32
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{message: "逾時後重新檢查"}
	}
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	application.opCtx = expired
	var runLog bytes.Buffer
	application.runLog = &runLog

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleInstallDevice(recorder, httptest.NewRequest(http.MethodPost, "/api/install-device", nil))
		close(done)
	}()
	waitFor(t, done, "install handler to return after its deadline")

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != installTimeoutMessage {
		t.Fatalf("last event = %+v, want error %q", last, installTimeoutMessage)
	}
	assertInstallLogged(t, runLog.String(), installTimeoutMessage)
	if got := probeCalls.Load(); got != 1 {
		t.Errorf("preflight probe ran %d time(s) after a timeout, want 1", got)
	}
	if last.State == nil || last.State.Busy || last.State.ToolMessage != "逾時後重新檢查" || application.isBusy() {
		t.Errorf("state = %+v, isBusy = %v", last.State, application.isBusy())
	}
}

func TestAbortOperationsEndsRunningDetect(t *testing.T) {
	started := make(chan []string, 1)
	// Block on the very first command (device list) as well.
	runner := func(ctx context.Context, _ string, args []string, _ io.Writer) error {
		started <- args
		<-ctx.Done()
		return ctx.Err()
	}
	application := newApp("nrfutil", runner, true, "ready")

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleDetect(recorder, httptest.NewRequest(http.MethodPost, "/api/detect", nil))
		close(done)
	}()
	waitFor(t, started, "detect to start")
	application.abortOperations()
	waitFor(t, done, "detect handler to return after abort")

	if application.isBusy() {
		t.Error("still busy after the aborted detect returned")
	}
	result := decodeDetect(t, recorder)
	if result.JLink.Found || result.JLink.Message != detectAbortedMessage {
		t.Errorf("jlink = %+v, want not found with %q", result.JLink, detectAbortedMessage)
	}
	if result.MCU.Found {
		t.Errorf("mcu = %+v, want not found", result.MCU)
	}
}

func decodeDetect(t *testing.T, recorder *httptest.ResponseRecorder) detectResult {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var result detectResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return result
}

// Aborted while reading the MCU: the probe was found, so only the MCU row may
// carry the stop message, and it must not claim the chip is unpowered.
func TestAbortDuringDetectMCUStage(t *testing.T) {
	started := make(chan []string, 1)
	application := newApp("nrfutil", blockingRunner(started), true, "ready")

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleDetect(recorder, httptest.NewRequest(http.MethodPost, "/api/detect", nil))
		close(done)
	}()
	if args := waitFor(t, started, "device-info to start"); args[1] != "device-info" {
		t.Fatalf("blocked command = %v, want device-info", args)
	}
	application.abortOperations()
	waitFor(t, done, "detect handler to return after abort")

	result := decodeDetect(t, recorder)
	if !result.JLink.Found {
		t.Errorf("jlink = %+v, want found", result.JLink)
	}
	if result.MCU.Found || result.MCU.Message != detectAbortedMessage {
		t.Errorf("mcu = %+v, want not found with %q", result.MCU, detectAbortedMessage)
	}
}

func TestDetectTimeoutHasItsOwnMessage(t *testing.T) {
	started := make(chan []string, 1)
	runner := func(ctx context.Context, _ string, args []string, _ io.Writer) error {
		started <- args
		<-ctx.Done()
		return ctx.Err()
	}
	application := newApp("nrfutil", runner, true, "ready")
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	application.opCtx = expired

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleDetect(recorder, httptest.NewRequest(http.MethodPost, "/api/detect", nil))
		close(done)
	}()
	waitFor(t, done, "detect handler to return after its deadline")

	if result := decodeDetect(t, recorder); result.JLink.Message != detectTimeoutMessage {
		t.Errorf("jlink = %+v, want %q", result.JLink, detectTimeoutMessage)
	}
}

// Once shutdown has begun nothing new may start nrfutil, even though no
// operation is running: a request that was still uploading when the signal
// arrived would otherwise start a write main no longer waits for.
func TestStopAcceptingRejectsNewOperations(t *testing.T) {
	isolateTemp(t)
	var runnerCalls, probeCalls atomic.Int32
	runner := func(context.Context, string, []string, io.Writer) error {
		runnerCalls.Add(1)
		return nil
	}
	application := newApp("nrfutil", runner, true, "ready")
	application.devMode = true
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{ready: true, deviceReady: true, message: "probed"}
	}

	application.stopAccepting()

	rejected := []struct {
		name    string
		handler http.HandlerFunc
		request *http.Request
	}{
		{"flash", application.handleFlash, flashRequest(t, "L", "app.hex", ":00000001FF\n")},
		{"install-device", application.handleInstallDevice, httptest.NewRequest(http.MethodPost, "/api/install-device", nil)},
		{"detect", application.handleDetect, httptest.NewRequest(http.MethodPost, "/api/detect", nil)},
		{"tool", application.handleTool, toolRequest(t, "nrfutil", "fake-binary")},
	}
	for _, tc := range rejected {
		recorder := httptest.NewRecorder()
		tc.handler(recorder, tc.request)
		if recorder.Code != http.StatusConflict {
			t.Errorf("%s: status = %d, want %d, body = %s", tc.name, recorder.Code, http.StatusConflict, recorder.Body.String())
		} else if got := decodeAPIError(t, recorder); got != stoppingRefusedText {
			t.Errorf("%s: error = %q, want %q", tc.name, got, stoppingRefusedText)
		}
		if application.isBusy() {
			t.Errorf("%s: a rejected request left the app busy", tc.name)
		}
	}
	if got := runnerCalls.Load(); got != 0 {
		t.Errorf("nrfutil ran %d time(s) after stopAccepting", got)
	}
	if got := probeCalls.Load(); got != 0 {
		t.Errorf("preflight probe ran %d time(s) after stopAccepting", got)
	}
	if command := application.currentCommand(); command != "nrfutil" {
		t.Errorf("command changed to %q after stopAccepting", command)
	}

	// Reading state stays available so the UI can still render.
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if recorder.Code != http.StatusOK {
		t.Errorf("state: status = %d, want 200", recorder.Code)
	}
}

// A flash that already started keeps running after stopAccepting; only new
// operations are refused.
func TestStopAcceptingLetsRunningFlashFinish(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		if args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		close(started)
		<-release
		return nil
	}
	application := newApp("nrfutil", runner, true, "ready")

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, flashRequest(t, "R", "app.hex", ":00000001FF\n"))
		close(done)
	}()
	waitFor(t, started, "program stage")
	application.stopAccepting()
	close(release)
	waitFor(t, done, "flash handler to return")

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if !last.Done || !last.Success || last.State == nil || last.State.RightCount != 1 || last.State.Busy {
		t.Fatalf("last event = %+v, state = %+v", last, last.State)
	}
}

func TestWaitUntilIdle(t *testing.T) {
	t.Run("idle returns at once", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		begin := time.Now()
		if reason, _ := waitUntilIdle(application, nil, time.Minute, io.Discard, nil); reason != "" {
			t.Fatalf("reason = %q, want empty", reason)
		}
		if elapsed := time.Since(begin); elapsed > 500*time.Millisecond {
			t.Fatalf("took %v for an idle app", elapsed)
		}
	})

	t.Run("returns empty once the operation finishes", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		gen, _ := application.beginFlash()
		go func() {
			time.Sleep(120 * time.Millisecond)
			application.clearBusy(gen)
		}()
		begin := time.Now()
		if reason, _ := waitUntilIdle(application, make(chan os.Signal), time.Minute, io.Discard, nil); reason != "" {
			t.Fatalf("reason = %q, want empty", reason)
		}
		if elapsed := time.Since(begin); elapsed < 100*time.Millisecond || elapsed > 2*time.Second {
			t.Fatalf("returned after %v, want shortly after the 120ms operation", elapsed)
		}
	})

	t.Run("signal while busy", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		application.beginFlash()
		sig := make(chan os.Signal, 1)
		sig <- os.Interrupt
		reason, _ := waitUntilIdle(application, sig, time.Minute, io.Discard, nil)
		if want := "收到 " + os.Interrupt.String(); reason != want {
			t.Fatalf("reason = %q, want %q", reason, want)
		}
		if !application.isBusy() {
			t.Fatal("waitUntilIdle must not release busy itself")
		}
	})

	t.Run("limit while busy", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		application.beginFlash()
		begin := time.Now()
		reason, _ := waitUntilIdle(application, nil, 150*time.Millisecond, io.Discard, nil)
		if reason != "等待逾時" {
			t.Fatalf("reason = %q, want 等待逾時", reason)
		}
		if elapsed := time.Since(begin); elapsed < 150*time.Millisecond || elapsed > 2*time.Second {
			t.Fatalf("gave up after %v, want about 150ms", elapsed)
		}
	})
}

func TestWaitUntilIdleOnlyInterruptForces(t *testing.T) {
	t.Run("SIGTERM keeps waiting until the operation finishes", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		gen, _ := application.beginFlash()
		sig := make(chan os.Signal)
		go func() {
			sig <- syscall.SIGTERM
			time.Sleep(100 * time.Millisecond)
			application.clearBusy(gen)
		}()
		var out bytes.Buffer
		if reason, _ := waitUntilIdle(application, sig, time.Minute, &out, nil); reason != "" {
			t.Fatalf("reason = %q, want empty (no forced stop)", reason)
		}
		if !strings.Contains(out.String(), stopRequestNotice) {
			t.Fatalf("output = %q, want the still-waiting notice", out.String())
		}
	})

	t.Run("SIGTERM then interrupt forces", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		application.beginFlash()
		sig := make(chan os.Signal)
		go func() {
			sig <- syscall.SIGTERM
			sig <- os.Interrupt
		}()
		reason, _ := waitUntilIdle(application, sig, time.Minute, io.Discard, nil)
		if want := "收到 " + os.Interrupt.String(); reason != want {
			t.Fatalf("reason = %q, want %q", reason, want)
		}
		if !application.isBusy() {
			t.Fatal("waitUntilIdle must not release busy itself")
		}
	})

	t.Run("notice is printed once", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		gen, _ := application.beginFlash()
		sig := make(chan os.Signal)
		go func() {
			for range 3 {
				sig <- syscall.SIGTERM
			}
			application.clearBusy(gen)
		}()
		var out bytes.Buffer
		if reason, _ := waitUntilIdle(application, sig, time.Minute, &out, nil); reason != "" {
			t.Fatalf("reason = %q, want empty", reason)
		}
		if n := strings.Count(out.String(), stopRequestNotice); n != 1 {
			t.Fatalf("notice printed %d times, want 1; output = %q", n, out.String())
		}
	})
}

const (
	stopWaitingLine = "作業仍在進行，等待完成後才停止（再按一次 Ctrl+C 可強制停止）\n"
	stopForcedTail  = "，強制停止：中止 nrfutil；若正在燒錄，目標可能只寫入一部分，請重新燒錄\n"
)

type stopOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *stopOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *stopOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

type stopFakes struct {
	calls               []string
	toolDir             string
	toolDirPresent      bool
	shutdownHadDeadline bool
	shutdownLeft        time.Duration
}

type fakeStopSession struct{ f *stopFakes }

func (s fakeStopSession) kill() { s.f.calls = append(s.f.calls, "kill") }

type fakeStopServer struct{ f *stopFakes }

func (s fakeStopServer) Shutdown(ctx context.Context) error {
	s.f.calls = append(s.f.calls, "shutdown")
	if _, err := os.Stat(s.f.toolDir); err == nil {
		s.f.toolDirPresent = true
	}
	var deadline time.Time
	deadline, s.f.shutdownHadDeadline = ctx.Deadline()
	s.f.shutdownLeft = time.Until(deadline)
	return nil
}

type stopRun struct {
	sig   chan os.Signal
	out   *stopOutput
	fakes *stopFakes
	code  chan int
}

// The signal channel is unbuffered so a completed send proves runStop has
// received that signal.
func startRunStop(t *testing.T, application *app, browserClosed <-chan struct{}, serveErr <-chan error, waitLimit time.Duration) *stopRun {
	t.Helper()
	return startRunStopLimits(t, application, browserClosed, serveErr, stopLimits{wait: waitLimit, grace: time.Minute, termDeadline: noTermDeadline})
}

func noTermDeadline(os.Signal) bool { return false }

// windowsTermDeadline is termDeadline as on Windows, for every platform.
func windowsTermDeadline(s os.Signal) bool { return s == syscall.SIGTERM }

func startRunStopLimits(t *testing.T, application *app, browserClosed <-chan struct{}, serveErr <-chan error, limits stopLimits) *stopRun {
	t.Helper()
	return startRunStopVariant(t, application, false, browserClosed, serveErr, limits)
}

func startRunStopVariant(t *testing.T, application *app, gui bool, browserClosed <-chan struct{}, serveErr <-chan error, limits stopLimits) *stopRun {
	t.Helper()
	isolateTemp(t)
	toolDir, err := application.ensureToolDir()
	if err != nil {
		t.Fatal(err)
	}
	r := &stopRun{
		sig:   make(chan os.Signal),
		out:   &stopOutput{},
		fakes: &stopFakes{toolDir: toolDir},
		code:  make(chan int, 1),
	}
	go func() {
		r.code <- runStop(application, gui, fakeStopSession{r.fakes}, fakeStopServer{r.fakes}, r.sig, browserClosed, serveErr, limits, r.out)
	}()
	return r
}

func (r *stopRun) send(t *testing.T, s os.Signal) {
	t.Helper()
	select {
	case r.sig <- s:
	case <-time.After(2 * time.Second):
		t.Fatalf("runStop did not receive %v", s)
	}
}

func (r *stopRun) waitForOutput(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(r.out.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("output = %q, want it to contain %q", r.out.String(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *stopRun) finish(t *testing.T, wantCode int, wantOutput string) {
	t.Helper()
	code := waitFor(t, r.code, "runStop to return")
	if code != wantCode {
		t.Errorf("exit code = %d, want %d", code, wantCode)
	}
	if got := r.out.String(); got != wantOutput {
		t.Errorf("output = %q, want %q", got, wantOutput)
	}
	if got := strings.Join(r.fakes.calls, ","); got != "kill,shutdown" {
		t.Errorf("calls = %q, want kill,shutdown", got)
	}
	if !r.fakes.toolDirPresent {
		t.Error("tool directory was already gone when Shutdown ran")
	}
	if !r.fakes.shutdownHadDeadline {
		t.Error("Shutdown got a context without a deadline")
	}
	if _, err := os.Stat(r.fakes.toolDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tool directory still present after runStop (stat err = %v)", err)
	}
}

// busyUntilAbort marks a flash running that ends only when abortOperations
// runs, the way an aborted handler releases busy.
func busyUntilAbort(application *app) {
	gen, _ := application.beginFlash()
	go func() {
		<-application.opCtx.Done()
		application.clearBusy(gen)
	}()
}

func aborted(application *app) bool {
	return application.opCtx.Err() != nil
}

func TestRunStopIdleSignal(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	r := startRunStop(t, application, nil, nil, time.Minute)
	r.send(t, syscall.SIGTERM)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
	if aborted(application) {
		t.Error("abortOperations called with nothing running")
	}
}

func TestRunStopRefusesNewOperations(t *testing.T) {
	var runnerCalls atomic.Int32
	runner := func(context.Context, string, []string, io.Writer) error {
		runnerCalls.Add(1)
		return nil
	}
	application := newApp("nrfutil", runner, true, "ready")
	r := startRunStop(t, application, nil, nil, time.Minute)
	r.send(t, syscall.SIGTERM)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, flashRequest(t, "L", "app.hex", ":00000001FF\n"))
	if recorder.Code != http.StatusConflict {
		t.Errorf("flash after runStop: status = %d, want %d, body = %s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	if got := runnerCalls.Load(); got != 0 {
		t.Errorf("nrfutil ran %d time(s) after runStop", got)
	}
}

func TestRunStopServeError(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	serveErr := make(chan error, 1)
	serveErr <- errors.New("serve failed")
	r := startRunStop(t, application, nil, serveErr, time.Minute)
	r.finish(t, 0, "")
}

func TestRunStopBrowserClosed(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	closed := make(chan struct{})
	r := startRunStop(t, application, closed, nil, time.Minute)
	close(closed)
	r.finish(t, 0, "app 視窗已關閉，停止服務\n")
}

func TestRunStopWaitsForRunningOperation(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	gen, _ := application.beginFlash()
	r := startRunStop(t, application, nil, nil, time.Minute)
	r.send(t, os.Interrupt)
	r.waitForOutput(t, stopWaitingLine)
	application.clearBusy(gen)
	r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n"+stopWaitingLine)
	if aborted(application) {
		t.Error("abortOperations called although the operation finished on its own")
	}
}

func TestRunStopWaitingLineByVariant(t *testing.T) {
	for _, tc := range []struct {
		name string
		gui  bool
		want string
	}{
		{"gui", true, "作業仍在進行，等待完成後才停止\n"},
		{"console", false, "作業仍在進行，等待完成後才停止（再按一次 Ctrl+C 可強制停止）\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			application := newApp("nrfutil", nil, true, "ready")
			gen, _ := application.beginFlash()
			closed := make(chan struct{})
			r := startRunStopVariant(t, application, tc.gui, closed, nil, stopLimits{wait: time.Minute, grace: time.Minute, termDeadline: noTermDeadline})
			close(closed)
			r.waitForOutput(t, tc.want)
			application.clearBusy(gen)
			r.finish(t, 0, "app 視窗已關閉，停止服務\n"+tc.want)
		})
	}
}

func TestRunStopSecondInterruptForces(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	busyUntilAbort(application)
	r := startRunStop(t, application, nil, nil, time.Minute)
	r.send(t, os.Interrupt)
	r.send(t, os.Interrupt)
	r.finish(t, 1, "收到 "+os.Interrupt.String()+"，停止服務\n"+stopWaitingLine+"收到 "+os.Interrupt.String()+stopForcedTail)
	if !aborted(application) {
		t.Error("abortOperations not called on a forced stop")
	}
}

func TestRunStopTermWhileWaitingDoesNotForce(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	gen, _ := application.beginFlash()
	r := startRunStop(t, application, nil, nil, time.Minute)
	r.send(t, os.Interrupt)
	r.send(t, syscall.SIGTERM)
	r.send(t, syscall.SIGTERM)
	application.clearBusy(gen)
	r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n"+stopWaitingLine+stopRequestNotice+"\n")
	if aborted(application) {
		t.Error("abortOperations called on SIGTERM")
	}
}

func TestRunStopTermThenInterruptForces(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	busyUntilAbort(application)
	r := startRunStop(t, application, nil, nil, time.Minute)
	r.send(t, syscall.SIGTERM)
	r.send(t, os.Interrupt)
	r.finish(t, 1, "收到 "+syscall.SIGTERM.String()+"，停止服務\n"+stopWaitingLine+"收到 "+os.Interrupt.String()+stopForcedTail)
	if !aborted(application) {
		t.Error("abortOperations not called on a forced stop")
	}
}

func TestRunStopWaitLimitForces(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	busyUntilAbort(application)
	r := startRunStop(t, application, nil, nil, 150*time.Millisecond)
	r.send(t, syscall.SIGTERM)
	r.finish(t, 1, "收到 "+syscall.SIGTERM.String()+"，停止服務\n"+stopWaitingLine+"等待逾時"+stopForcedTail)
	if !aborted(application) {
		t.Error("abortOperations not called after the wait limit")
	}
}
