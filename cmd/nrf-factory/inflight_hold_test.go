package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// failingProgramRunner answers `device list` with one J-Link and fails every
// `device program`; with a non-nil fail it first reports on started and blocks
// until fail is closed.
func failingProgramRunner(started chan<- struct{}, fail <-chan struct{}) commandRunner {
	return func(ctx context.Context, _ string, args []string, output io.Writer) error {
		if len(args) > 1 && args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		if fail != nil {
			started <- struct{}{}
			select {
			case <-fail:
			case <-ctx.Done():
			}
		}
		return errors.New("exit status 1")
	}
}

// releaseHeldOnCleanup releases what the hold still owns before the temporary
// directory goes: on Windows an open marker blocks its removal.
func releaseHeldOnCleanup(t *testing.T, application *app) {
	t.Helper()
	t.Cleanup(func() {
		h := application.held
		h.mu.Lock()
		defer h.mu.Unlock()
		for m, timer := range h.markers {
			if timer != nil {
				timer.Stop()
			}
			m.release()
		}
		h.markers = nil
	})
}

func newHoldApp(t *testing.T, run commandRunner) *app {
	t.Helper()
	isolateTemp(t)
	application := newApp("nrfutil", run, true, "ready")
	application.inflightDir = filepath.Join(t.TempDir(), inflightDirName)
	releaseHeldOnCleanup(t, application)
	return application
}

// nextStartNotices ends the program the way a process exit does, closing every
// held marker without releasing it, then scans as the next start would.
func nextStartNotices(t *testing.T, application *app) []string {
	t.Helper()
	h := application.held
	h.mu.Lock()
	for m, timer := range h.markers {
		if timer != nil {
			timer.Stop()
		}
		if err := m.file.Close(); err != nil {
			t.Error(err)
		}
	}
	h.markers = nil
	h.mu.Unlock()
	return scanUntilEmpty(t, application.inflightDir)
}

const (
	cutOffNoticeLead      = "上次有一筆燒錄沒有得到結果（"
	failedWriteNoticeLead = "上次有一筆燒錄執行過寫入命令但沒有成功，程式隨後停止（"
)

// checkNotice wants one notice naming side and firmware: the failed-write
// notice when failedWrite is set, otherwise the cut-off one.
func checkNotice(t *testing.T, notices []string, side, firmware string, failedWrite bool) {
	t.Helper()
	lead, end := cutOffNoticeLead, inflightNoticeEnd
	if failedWrite {
		lead, end = failedWriteNoticeLead, inflightFailedEnd
	}
	if len(notices) != 1 || !strings.HasPrefix(notices[0], lead) || !strings.HasSuffix(notices[0], "）"+end) ||
		!strings.Contains(notices[0], side+" 側") || !strings.Contains(notices[0], firmware) {
		t.Errorf("notices at the next start = %q, want one starting %q, ending %q and naming %s 側 and %s", notices, lead, end, side, firmware)
	}
}

func checkNoNotice(t *testing.T, application *app) {
	t.Helper()
	if notices := nextStartNotices(t, application); len(notices) != 0 {
		t.Errorf("notices at the next start = %q, want none", notices)
	}
}

func checkNoMarker(t *testing.T, application *app, when string) {
	t.Helper()
	if markers := inflightMarkers(t, application); len(markers) != 0 {
		t.Errorf("markers %s = %v, want none", when, markers)
	}
}

// flashFileTo runs one flash to its end and reports whether the marker was
// still on disk when the final event went out.
func flashFileTo(t *testing.T, application *app, side, firmware string) bool {
	t.Helper()
	recorder := &markerCheckingRecorder{ResponseRecorder: httptest.NewRecorder(), dir: application.inflightDir}
	application.handleFlash(recorder, flashRequest(t, side, firmware, ":00000001FF\n"))
	if !recorder.finalSeen {
		t.Fatalf("no final event; body = %s", recorder.Body.String())
	}
	return !recorder.goneWhenFinal
}

func flashToFailure(t *testing.T, application *app) {
	t.Helper()
	if !flashFileTo(t, application, "R", "demo-right.hex") {
		t.Error("marker already gone when the final event was sent")
	}
}

func termLimits(deadline bool) (string, stopLimits) {
	if deadline {
		return "with deadline", stopLimits{wait: time.Minute, grace: time.Minute, termDeadline: windowsTermDeadline}
	}
	return "without deadline", stopLimits{wait: time.Minute, grace: time.Minute, termDeadline: noTermDeadline}
}

func TestFailureThenStopKeepsInflightMarker(t *testing.T) {
	type stop struct {
		name   string
		limits stopLimits
		begin  func(t *testing.T, application *app, limits stopLimits) *stopRun
		output string
	}
	bySignal := func(s os.Signal) func(*testing.T, *app, stopLimits) *stopRun {
		return func(t *testing.T, application *app, limits stopLimits) *stopRun {
			r := startRunStopLimits(t, application, nil, nil, limits)
			r.send(t, s)
			return r
		}
	}
	var stops []stop
	for _, deadline := range []bool{true, false} {
		name, limits := termLimits(deadline)
		stops = append(stops, stop{"term " + name, limits, bySignal(syscall.SIGTERM), "收到 " + syscall.SIGTERM.String() + "，停止服務\n"})
	}
	stops = append(stops,
		stop{"interrupt", closeGraceLimits(time.Minute), bySignal(os.Interrupt), "收到 " + os.Interrupt.String() + "，停止服務\n"},
		stop{"app window closed", closeGraceLimits(time.Minute), func(t *testing.T, application *app, limits stopLimits) *stopRun {
			closed := make(chan struct{})
			close(closed)
			return startRunStopLimits(t, application, closed, nil, limits)
		}, "app 視窗已關閉，停止服務\n"},
		stop{"serve error", closeGraceLimits(time.Minute), func(t *testing.T, application *app, limits stopLimits) *stopRun {
			serveErr := make(chan error, 1)
			serveErr <- errors.New("serve failed")
			return startRunStopLimits(t, application, nil, serveErr, limits)
		}, ""},
	)
	for _, s := range stops {
		t.Run(s.name, func(t *testing.T) {
			application := newHoldApp(t, failingProgramRunner(nil, nil))
			application.held.period = time.Hour
			flashToFailure(t, application)
			r := s.begin(t, application, s.limits)
			r.finish(t, 0, s.output)
			checkMarkerOutlivesHold(t, application)
			checkNotice(t, nextStartNotices(t, application), "R", "demo-right.hex", true)
		})
	}
}

// A marker kept by the failed-write hold names the failure at the next start,
// not a flash cut off while it ran.
func TestFailedWriteMarkerGetsFailedWriteNotice(t *testing.T) {
	application := newHoldApp(t, failingProgramRunner(nil, nil))
	application.held.period = time.Hour
	flashToFailure(t, application)
	application.held.keep()
	notices := nextStartNotices(t, application)
	if len(notices) != 1 ||
		!strings.HasPrefix(notices[0], "上次有一筆燒錄執行過寫入命令但沒有成功，程式隨後停止（R 側、demo-right.hex、") ||
		!strings.HasSuffix(notices[0], "）：目標的內容不確定，請重新燒錄那一片確認") {
		t.Errorf("notices at the next start = %q, want the failed-write notice", notices)
	}
}

func TestFailedWriteMarkerRewriteFailureIsReported(t *testing.T) {
	application := newHoldApp(t, nil)
	application.held.period = time.Hour
	var console bytes.Buffer
	application.console = &console
	marker, err := writeInflightMarker(application.inflightDir, testInflightRecord(), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	_ = marker.file.Close()
	if !application.endFailedFlash(marker, true) {
		t.Error("marker not handed to the hold")
	}
	if !strings.HasPrefix(console.String(), "無法更新未確認燒錄標記，標記照常保留：") {
		t.Errorf("console = %q, want the rewrite failure reported", console.String())
	}
}

// checkMarkerOutlivesHold fires every hold timer and checks that the one
// failed marker stays on disk.
func checkMarkerOutlivesHold(t *testing.T, application *app) {
	t.Helper()
	// The stop can outlive the hold: Shutdown alone may take 5 s.
	application.held.mu.Lock()
	for _, timer := range application.held.markers {
		if timer != nil {
			timer.Reset(0)
		}
	}
	application.held.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	if markers := inflightMarkers(t, application); len(markers) != 1 {
		t.Errorf("markers after the stop outlived the hold = %v, want the failed one", markers)
	}
}

// A second Ctrl+C cancels nrfutil after it began writing, so the target may be
// partly written.
func TestForcedStopKeepsInflightMarker(t *testing.T) {
	started := make(chan struct{}, 1)
	application := newHoldApp(t, failingProgramRunner(started, make(chan struct{})))
	application.held.period = time.Hour
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Minute))
	recorder := &markerCheckingRecorder{ResponseRecorder: httptest.NewRecorder(), dir: application.inflightDir}
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, flashRequest(t, "R", "demo-right.hex", ":00000001FF\n"))
		close(done)
	}()
	t.Cleanup(func() {
		application.abortOperations()
		<-done
	})
	waitFor(t, started, "program stage")
	r.send(t, os.Interrupt)
	r.waitForOutput(t, stopWaitingLine)
	r.send(t, os.Interrupt)
	interrupt := "收到 " + os.Interrupt.String()
	r.finish(t, 1, interrupt+"，停止服務\n"+stopWaitingLine+interrupt+stopForcedTail)
	waitFor(t, done, "flash handler to return")
	if !aborted(application) {
		t.Error("abortOperations not called")
	}
	if !recorder.finalSeen || recorder.goneWhenFinal || !strings.Contains(recorder.Body.String(), "燒錄已被強制中止") {
		t.Errorf("final seen = %v, marker gone at it = %v, body = %s; want the forced failure sent with the marker kept", recorder.finalSeen, recorder.goneWhenFinal, recorder.Body.String())
	}
	checkMarkerOutlivesHold(t, application)
	checkNotice(t, nextStartNotices(t, application), "R", "demo-right.hex", false)
}

func waitKept(t *testing.T, application *app) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		application.held.mu.Lock()
		kept := application.held.kept
		application.held.mu.Unlock()
		if kept {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("hold not kept 2s after the termination signal")
		}
	}
}

// The termination signal arrives while nrfutil still runs and nrfutil fails
// afterwards, as when the system ends it during the wait.
func TestTermThenFailureKeepsInflightMarker(t *testing.T) {
	type order struct {
		name      string
		interrupt bool
	}
	for _, o := range []order{{"term first", false}, {"interrupt then term", true}} {
		for _, deadline := range []bool{true, false} {
			name, limits := termLimits(deadline)
			t.Run(o.name+" "+name, func(t *testing.T) {
				started := make(chan struct{}, 1)
				fail := make(chan struct{})
				application := newHoldApp(t, failingProgramRunner(started, fail))
				r := startRunStopLimits(t, application, nil, nil, limits)
				recorder := &markerCheckingRecorder{ResponseRecorder: httptest.NewRecorder(), dir: application.inflightDir}
				done := make(chan struct{})
				go func() {
					application.handleFlash(recorder, flashRequest(t, "R", "demo-right.hex", ":00000001FF\n"))
					close(done)
				}()
				t.Cleanup(func() {
					application.abortOperations()
					<-done
				})
				waitFor(t, started, "program stage")
				if o.interrupt {
					r.send(t, os.Interrupt)
					r.waitForOutput(t, stopWaitingLine)
				}
				r.send(t, syscall.SIGTERM)
				r.waitForOutput(t, "停止服務\n")
				waitKept(t, application)
				close(fail)
				if code := waitFor(t, r.code, "runStop to return"); code != 0 {
					t.Errorf("exit code = %d, want 0; output = %q", code, r.out.String())
				}
				waitFor(t, done, "flash handler to return")
				if !recorder.finalSeen || recorder.goneWhenFinal {
					t.Errorf("final seen = %v, marker gone at it = %v; want the failure sent with the marker kept", recorder.finalSeen, recorder.goneWhenFinal)
				}
				if aborted(application) {
					t.Error("abortOperations called")
				}
				checkNotice(t, nextStartNotices(t, application), "R", "demo-right.hex", false)
			})
		}
	}
}

func waitHoldExpired(t *testing.T, application *app) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); len(inflightMarkers(t, application)) != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("marker still there 2s after a 50ms hold")
		}
	}
}

func TestFailedMarkerReleased(t *testing.T) {
	t.Run("hold expires", func(t *testing.T) {
		application := newHoldApp(t, failingProgramRunner(nil, nil))
		application.held.period = 50 * time.Millisecond
		flashToFailure(t, application)
		waitHoldExpired(t, application)
		checkNoNotice(t, application)
	})

	t.Run("app window closed after the hold expired", func(t *testing.T) {
		application := newHoldApp(t, failingProgramRunner(nil, nil))
		application.held.period = 50 * time.Millisecond
		flashToFailure(t, application)
		waitHoldExpired(t, application)
		closed := make(chan struct{})
		close(closed)
		r := startRunStopLimits(t, application, closed, nil, closeGraceLimits(time.Minute))
		r.finish(t, 0, "app 視窗已關閉，停止服務\n")
		checkNoMarker(t, application, "after runStop returned")
		checkNoNotice(t, application)
	})

	t.Run("failed before any write", func(t *testing.T) {
		shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
		application := newHoldApp(t, func(_ context.Context, _ string, args []string, output io.Writer) error {
			if args[1] == "list" {
				_, _ = io.WriteString(output, zeroDevices)
				return nil
			}
			t.Error("program ran without a J-Link")
			return nil
		})
		if flashFileTo(t, application, "R", "demo-right.hex") {
			t.Error("marker still there when a failure before any write was sent")
		}
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Minute))
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		checkNoNotice(t, application)
	})

	t.Run("success", func(t *testing.T) {
		application := newHoldApp(t, func(_ context.Context, _ string, args []string, output io.Writer) error {
			if args[1] == "list" {
				_, _ = io.WriteString(output, oneJLink)
			}
			return nil
		})
		if flashFileTo(t, application, "R", "demo-right.hex") {
			t.Error("marker still there when the success was sent")
		}
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Minute))
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		checkNoNotice(t, application)
	})
}

func TestIdentityFailureThenTermInflightMarker(t *testing.T) {
	t.Run("program step failed", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		e.app.inflightDir = filepath.Join(t.TempDir(), inflightDirName)
		releaseHeldOnCleanup(t, e.app)
		e.app.held.period = time.Hour
		e.seed(serialWithStart(t, 1021))
		e.runner.programs = []programStep{{output: "Programming\nError: fake\n", err: errFakeProgram}}
		if last, _ := e.flashDone("L"); last.Success {
			t.Fatalf("last event = %+v", last)
		}
		if markers := inflightMarkers(t, e.app); len(markers) != 1 {
			t.Errorf("markers after the failure = %v, want one", markers)
		}
		r := startRunStopLimits(t, e.app, nil, nil, closeGraceLimits(time.Minute))
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		checkNotice(t, nextStartNotices(t, e.app), "L", "shared.hex", true)
	})

	t.Run("stopped before the program step", func(t *testing.T) {
		shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
		e := newIdentityEnv(t, false)
		e.app.inflightDir = filepath.Join(t.TempDir(), inflightDirName)
		releaseHeldOnCleanup(t, e.app)
		e.seed(serialWithStart(t, 1021))
		e.runner.lists = []string{eraseTestJLink, zeroDevices}
		if last, _ := e.flashDone("L"); last.Success || !strings.Contains(last.Message, "找不到 J-Link") {
			t.Fatalf("last event = %+v", last)
		}
		if e.programs() != 0 {
			t.Error("program ran")
		}
		checkNoMarker(t, e.app, "after the failure")
		r := startRunStopLimits(t, e.app, nil, nil, closeGraceLimits(time.Minute))
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		checkNoNotice(t, e.app)
	})
}

func testMarkers(t *testing.T, dir string, n int) []*inflightMarker {
	t.Helper()
	base := testInflightRecord()
	var markers []*inflightMarker
	for i := 0; i < n; i++ {
		record := base
		record.Started = base.Started.Add(time.Duration(i))
		marker, err := writeInflightMarker(dir, record, 4321)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(marker.release)
		markers = append(markers, marker)
	}
	return markers
}

// A failure the program reports after the stop began is kept like one before.
func TestMarkerHoldAfterKeepIsKept(t *testing.T) {
	dir := t.TempDir()
	marker := testMarkers(t, dir, 1)[0]
	h := &markerHold{period: time.Millisecond}
	h.keep()
	h.hold(marker)
	time.Sleep(50 * time.Millisecond)
	h.drop()
	if names := inflightFiles(t, dir); len(names) != 1 {
		t.Errorf("markers on disk = %v, want the one held after keep", names)
	}
}

func TestMarkerHoldDrop(t *testing.T) {
	t.Run("not kept", func(t *testing.T) {
		dir := t.TempDir()
		markers := testMarkers(t, dir, 3)
		h := &markerHold{period: time.Hour}
		h.hold(markers[0])
		h.hold(markers[1])
		h.drop()
		if names := inflightFiles(t, dir); len(names) != 1 {
			t.Errorf("markers on disk after drop = %v, want only the one never held", names)
		}
		if len(h.markers) != 0 {
			t.Errorf("hold still owns %d markers after drop", len(h.markers))
		}
		h.hold(markers[2])
		if names := inflightFiles(t, dir); len(names) != 1 {
			t.Errorf("markers on disk after a hold following drop = %v, want it held", names)
		}
	})

	t.Run("kept", func(t *testing.T) {
		dir := t.TempDir()
		markers := testMarkers(t, dir, 2)
		h := &markerHold{period: time.Hour}
		h.hold(markers[0])
		h.keep()
		h.hold(markers[1])
		h.drop()
		if names := inflightFiles(t, dir); len(names) != 2 {
			t.Errorf("markers on disk after drop = %v, want both kept", names)
		}
	})
}

// With a zero period every timer races keep. Right after keep a marker is
// either already released or still registered with its file on disk; a
// registered one must survive every timer that fires later.
func TestMarkerHoldKeepRacesTimer(t *testing.T) {
	dir := t.TempDir()
	base := testInflightRecord()
	var kept []*inflightMarker
	for i := 0; i < 200; i++ {
		record := base
		record.Started = base.Started.Add(time.Duration(i))
		marker, err := writeInflightMarker(dir, record, 4321)
		if err != nil {
			t.Fatal(err)
		}
		h := &markerHold{}
		h.hold(marker)
		h.keep()
		h.mu.Lock()
		_, registered := h.markers[marker]
		h.mu.Unlock()
		_, statErr := os.Stat(marker.path)
		if registered != (statErr == nil) {
			t.Fatalf("round %d: registered = %v, file err = %v", i, registered, statErr)
		}
		if registered {
			kept = append(kept, marker)
		}
	}
	for _, marker := range kept {
		if _, err := os.Stat(marker.path); err != nil {
			t.Errorf("kept marker released later: %v", err)
		}
		marker.release()
	}
}

// keep may wait for a timer that holds the lock while it releases a marker;
// a deadline stop must halt new writes before that wait.
func TestRunStopHaltsBeforeKeep(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	gen, _ := application.beginFlash()
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Minute))
	application.held.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			application.held.mu.Unlock()
		}
	}
	defer unlock()
	r.send(t, syscall.SIGTERM)
	waitHalted(t, application)
	unlock()
	application.clearBusy(gen)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
}

// gatedProgramRunner answers `device list` with one J-Link and runs each
// `device program` with the next function from programs.
func gatedProgramRunner(t *testing.T, programs <-chan func(context.Context) error) commandRunner {
	return func(ctx context.Context, _ string, args []string, output io.Writer) error {
		if len(args) > 1 && args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		select {
		case program := <-programs:
			return program(ctx)
		default:
			t.Error("unexpected program call")
			return errors.New("exit status 1")
		}
	}
}

func failProgram(context.Context) error { return errors.New("exit status 1") }

// A new flash within the hold means the program was still in use after the
// failure, so that failure was shown and no stop cut it off.
func TestNewFlashReleasesHeldMarker(t *testing.T) {
	t.Run("reflash succeeds while the app window closes", func(t *testing.T) {
		programs := make(chan func(context.Context) error, 2)
		application := newHoldApp(t, gatedProgramRunner(t, programs))
		application.held.period = time.Hour
		programs <- failProgram
		if !flashFileTo(t, application, "L", "board.hex") {
			t.Fatal("marker already gone when the failure was sent")
		}
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		programs <- func(ctx context.Context) error {
			started <- struct{}{}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		recorder := &markerCheckingRecorder{ResponseRecorder: httptest.NewRecorder(), dir: application.inflightDir}
		done := make(chan struct{})
		go func() {
			application.handleFlash(recorder, flashRequest(t, "L", "board.hex", ":00000001FF\n"))
			close(done)
		}()
		t.Cleanup(func() {
			application.abortOperations()
			<-done
		})
		waitFor(t, started, "reflash program stage")
		closed := make(chan struct{})
		r := startRunStopLimits(t, application, closed, nil, closeGraceLimits(time.Minute))
		close(closed)
		r.waitForOutput(t, stopWaitingLine)
		waitKept(t, application)
		close(release)
		r.finish(t, 0, "app 視窗已關閉，停止服務\n"+stopWaitingLine)
		waitFor(t, done, "reflash handler to return")
		if !recorder.finalSeen || !recorder.goneWhenFinal {
			t.Errorf("final seen = %v, marker gone at it = %v; want the success sent with no marker", recorder.finalSeen, recorder.goneWhenFinal)
		}
		checkNoMarker(t, application, "after runStop returned")
		checkNoNotice(t, application)
	})

	t.Run("reflash fails, then a stop within the hold", func(t *testing.T) {
		programs := make(chan func(context.Context) error, 2)
		application := newHoldApp(t, gatedProgramRunner(t, programs))
		application.held.period = time.Hour
		programs <- failProgram
		if !flashFileTo(t, application, "L", "first.hex") {
			t.Fatal("marker already gone when the first failure was sent")
		}
		programs <- failProgram
		if !flashFileTo(t, application, "L", "second.hex") {
			t.Fatal("marker already gone when the second failure was sent")
		}
		closed := make(chan struct{})
		close(closed)
		r := startRunStopLimits(t, application, closed, nil, closeGraceLimits(time.Minute))
		r.finish(t, 0, "app 視窗已關閉，停止服務\n")
		checkNotice(t, nextStartNotices(t, application), "L", "second.hex", true)
	})
}
