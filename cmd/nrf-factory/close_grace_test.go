package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
)

// syncRecorder lets a test read the flash stream while the handler is still
// writing to it.
type syncRecorder struct {
	mu     sync.Mutex
	header http.Header
	body   bytes.Buffer
}

func (r *syncRecorder) Header() http.Header { return r.header }

func (r *syncRecorder) WriteHeader(int) {}

func (r *syncRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.body.Write(p)
}

func (r *syncRecorder) Flush() {}

func (r *syncRecorder) bytes() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]byte(nil), r.body.Bytes()...)
}

// gatedRunner blocks the program step until release is closed (success) or
// opCtx is cancelled (abort). A nil release never succeeds.
func gatedRunner(started chan<- []string, release <-chan struct{}) commandRunner {
	return func(ctx context.Context, _ string, args []string, output io.Writer) error {
		if len(args) > 1 && args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		started <- append([]string(nil), args...)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func newCloseGraceApp(t *testing.T, release <-chan struct{}) (*app, chan []string) {
	t.Helper()
	started := make(chan []string, 4)
	application := newApp("nrfutil", gatedRunner(started, release), true, "ready")
	application.inflightDir = filepath.Join(t.TempDir(), inflightDirName)
	releaseHeldOnCleanup(t, application)
	return application, started
}

type runningFlash struct {
	rec      *syncRecorder
	done     chan struct{}
	firmware string
}

func startFlash(t *testing.T, application *app, started <-chan []string) *runningFlash {
	t.Helper()
	f := &runningFlash{rec: &syncRecorder{header: http.Header{}}, done: make(chan struct{})}
	request := flashRequest(t, "L", "app.hex", ":00000001FF\n")
	go func() {
		application.handleFlash(f.rec, request)
		close(f.done)
	}()
	args := waitFor(t, started, "program stage")
	f.firmware = args[indexOf(args, "--firmware")+1]
	t.Cleanup(func() {
		application.abortOperations()
		<-f.done
	})
	return f
}

func inflightMarkers(t *testing.T, application *app) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(application.inflightDir, "flash-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func closeGraceLimits(grace time.Duration) stopLimits {
	return stopLimits{wait: time.Minute, grace: grace, termDeadline: windowsTermDeadline}
}

func checkShortShutdown(t *testing.T, r *stopRun) {
	t.Helper()
	if left := r.fakes.shutdownLeft; left <= 0 || left > closeShutdownLimit {
		t.Errorf("Shutdown had %v left, want at most %v", left, closeShutdownLimit)
	}
}

// checkLeftRunning pins what a flash cut off by the grace must keep: nrfutil
// not aborted, no Shutdown, the app window open, and the marker, temporary
// firmware and uploaded tool directory in place.
func checkLeftRunning(t *testing.T, application *app, r *stopRun, flash *runningFlash) {
	t.Helper()
	if aborted(application) {
		t.Error("abortOperations called although the flash must keep running")
	}
	if len(r.fakes.calls) != 0 {
		t.Errorf("calls = %v, want no session kill and no Shutdown", r.fakes.calls)
	}
	if !application.isBusy() {
		t.Error("flash no longer running")
	}
	if markers := inflightMarkers(t, application); len(markers) != 1 {
		t.Errorf("unconfirmed-flash markers = %v, want one", markers)
	}
	if _, err := os.Stat(flash.firmware); err != nil {
		t.Errorf("temporary firmware gone while nrfutil still reads it: %v", err)
	}
	if _, err := os.Stat(r.fakes.toolDir); err != nil {
		t.Errorf("tool directory gone while nrfutil may run from it: %v", err)
	}
	events := decodeEvents(t, flash.rec.bytes())
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != closeUnconfirmedEvent {
		t.Errorf("last event = %+v, want the unconfirmed-result error", last)
	}
}

// After the program exits the handler may still finish; its result must not
// show up as a second result on the page.
func checkSingleResult(t *testing.T, application *app, flash *runningFlash) {
	t.Helper()
	application.abortOperations()
	waitFor(t, flash.done, "flash handler to return")
	events := decodeEvents(t, flash.rec.bytes())
	results := 0
	for _, e := range events {
		if e.Done {
			results++
		}
	}
	if last := events[len(events)-1]; results != 1 || last.Message != closeUnconfirmedEvent {
		t.Errorf("%d results, last = %+v; want only the unconfirmed-result event", results, last)
	}
}

func TestTermDeadline(t *testing.T) {
	if ok := termDeadline(syscall.SIGTERM); ok != (runtime.GOOS == "windows") {
		t.Errorf("termDeadline(SIGTERM) = %v on %s", ok, runtime.GOOS)
	}
	if termDeadline(os.Interrupt) {
		t.Error("termDeadline(Interrupt) = true, want false")
	}
	if closeGrace+closeShutdownLimit >= consoleCloseDeadline {
		t.Errorf("closeGrace %v + closeShutdownLimit %v leaves no margin under %v", closeGrace, closeShutdownLimit, consoleCloseDeadline)
	}
}

func TestRunStopDeadlineIdle(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Minute))
	r.send(t, syscall.SIGTERM)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
	checkShortShutdown(t, r)
	if aborted(application) {
		t.Error("abortOperations called with nothing running")
	}
}

func TestRunStopDeadlineFlashFinishesInGrace(t *testing.T) {
	release := make(chan struct{})
	application, started := newCloseGraceApp(t, release)
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
	flash := startFlash(t, application, started)
	r.send(t, syscall.SIGTERM)
	time.Sleep(100 * time.Millisecond)
	close(release)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
	checkShortShutdown(t, r)
	waitFor(t, flash.done, "flash handler to return")

	if aborted(application) {
		t.Error("abortOperations called although the flash finished in time")
	}
	events := decodeEvents(t, flash.rec.bytes())
	last := events[len(events)-1]
	if last.Level != "success" || !last.Done || last.State == nil || last.State.LeftCount != 1 {
		t.Errorf("last event = %+v, want the real success with L count 1", last)
	}
	if n := countMessage(events, closeUnconfirmedEvent); n != 0 {
		t.Errorf("unconfirmed-result event sent %d time(s) for a flash with a result", n)
	}
	if markers := inflightMarkers(t, application); len(markers) != 0 {
		t.Errorf("markers = %v, want none after a result", markers)
	}
}

func TestRunStopDeadlineFlashStillRunning(t *testing.T) {
	application, started := newCloseGraceApp(t, nil)
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(150*time.Millisecond))
	flash := startFlash(t, application, started)
	r.send(t, syscall.SIGTERM)
	if code := waitFor(t, r.code, "runStop to return"); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	want := "收到 " + syscall.SIGTERM.String() + "，停止服務\n" + closeUnconfirmedEvent + "\n" + closeExitNotice + "\n"
	if got := r.out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	checkLeftRunning(t, application, r, flash)
	checkSingleResult(t, application, flash)
}

func TestRunStopInterruptThenDeadline(t *testing.T) {
	t.Run("finishes in grace", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		gen, _ := application.beginFlash()
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
		r.send(t, os.Interrupt)
		r.waitForOutput(t, stopWaitingLine)
		r.send(t, syscall.SIGTERM)
		application.clearBusy(gen)
		r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n"+stopWaitingLine)
		checkShortShutdown(t, r)
		if aborted(application) {
			t.Error("abortOperations called although the operation finished")
		}
	})

	t.Run("still running", func(t *testing.T) {
		application, started := newCloseGraceApp(t, nil)
		grace := 100 * time.Millisecond
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(grace))
		flash := startFlash(t, application, started)
		r.send(t, os.Interrupt)
		r.waitForOutput(t, stopWaitingLine)
		// Longer than the grace, so a grace counted from Ctrl+C would end at once.
		time.Sleep(2*grace + 50*time.Millisecond)
		sent := time.Now()
		r.send(t, syscall.SIGTERM)
		if code := waitFor(t, r.code, "runStop to return"); code != 1 {
			t.Errorf("exit code = %d, want 1", code)
		}
		if elapsed := time.Since(sent); elapsed < grace {
			t.Errorf("returned %v after the signal, want at least the %v grace", elapsed, grace)
		}
		want := "收到 " + os.Interrupt.String() + "，停止服務\n" + stopWaitingLine + closeUnconfirmedEvent + "\n" + closeExitNotice + "\n"
		if got := r.out.String(); got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
		checkLeftRunning(t, application, r, flash)
		checkSingleResult(t, application, flash)
	})
}

// The handler's result reached the page first while busy still reads true:
// that result stands and the stop is a normal one.
func TestRunStopDeadlineResultAlreadySent(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	gen, _ := application.beginFlash()
	t.Cleanup(func() { application.clearBusy(gen) })
	recorder := &syncRecorder{header: http.Header{}}
	stream := newEventWriter(recorder)
	if err := stream.event("success", "L 側燒錄成功", true, true, nil); err != nil {
		t.Fatal(err)
	}
	application.setActiveStream(stream)
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(50*time.Millisecond))
	r.send(t, syscall.SIGTERM)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
	checkShortShutdown(t, r)
	events := decodeEvents(t, recorder.bytes())
	if len(events) != 1 || events[0].Message != "L 側燒錄成功" {
		t.Errorf("events = %+v, want only the handler's result", events)
	}
}

// A handler that returns without a result (here nrfutil panics) must leave a
// stream nobody can write to any more.
func TestFlashStreamClosedAfterHandlerReturns(t *testing.T) {
	isolateTemp(t)
	var application *app
	var stream *eventWriter
	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		if len(args) > 1 && args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		stream = application.activeStream()
		panic("nrfutil runner failed")
	}
	application = newApp("nrfutil", runner, true, "ready")
	recorder := &syncRecorder{header: http.Header{}}
	request := flashRequest(t, "L", "app.hex", ":00000001FF\n")
	func() {
		defer func() { _ = recover() }()
		application.handleFlash(recorder, request)
	}()
	if stream == nil {
		t.Fatal("no active stream during the flash")
	}
	if application.activeStream() != nil {
		t.Error("active stream still set after the handler returned")
	}
	before := len(recorder.bytes())
	if err := stream.event("error", closeUnconfirmedEvent, true, false, nil); !errors.Is(err, errStreamFinished) {
		t.Errorf("event after return: err = %v, want errStreamFinished", err)
	}
	if after := len(recorder.bytes()); after != before {
		t.Errorf("stream wrote %d bytes after the handler returned", after-before)
	}
}

// A busy operation that is not a flash (install, detect, tool upload) has no
// stream to tell; only the console says the program left it running.
func TestRunStopDeadlineOtherOperationStillRunning(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	gen, _ := application.beginFlash()
	t.Cleanup(func() { application.clearBusy(gen) })
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(150*time.Millisecond))
	r.send(t, syscall.SIGTERM)
	if code := waitFor(t, r.code, "runStop to return"); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	want := "收到 " + syscall.SIGTERM.String() + "，停止服務\n" + closeOperationNotice + "\n"
	if got := r.out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if aborted(application) {
		t.Error("abortOperations called although the operation must keep running")
	}
	if len(r.fakes.calls) != 0 {
		t.Errorf("calls = %v, want no session kill and no Shutdown", r.fakes.calls)
	}
}

// Without a system deadline (SIGTERM on Unix) the grace never applies: the
// stop waits for the operation as before and Shutdown keeps its full limit.
func TestRunStopTermWithoutDeadlineKeepsWaiting(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	gen, _ := application.beginFlash()
	r := startRunStopLimits(t, application, nil, nil, stopLimits{wait: time.Minute, grace: 50 * time.Millisecond, termDeadline: noTermDeadline})
	r.send(t, syscall.SIGTERM)
	r.waitForOutput(t, stopWaitingLine)
	select {
	case code := <-r.code:
		t.Fatalf("runStop returned %d while the operation was still running", code)
	case <-time.After(200 * time.Millisecond):
	}
	application.clearBusy(gen)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n"+stopWaitingLine)
	if r.fakes.shutdownLeft <= closeShutdownLimit {
		t.Errorf("Shutdown had %v left, want the normal limit", r.fakes.shutdownLeft)
	}
	if aborted(application) {
		t.Error("abortOperations called on SIGTERM")
	}
}
