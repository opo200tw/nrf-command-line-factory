package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// noWriteRunner answers `device list` with list after listGate opens (nil
// gate: at once) and fails every `device program` with programOutput; with
// blockRetry, every program after the first runs until it is aborted; with a
// non-nil retryListStarted, every list after the first program reports on it
// and runs until it is aborted.
type noWriteRunner struct {
	list             string
	listStarted      chan struct{}
	listGate         <-chan struct{}
	programOutput    string
	blockRetry       bool
	programN         atomic.Int32
	programDone      chan struct{}
	retryListStarted chan struct{}
}

func (n *noWriteRunner) run(ctx context.Context, _ string, args []string, output io.Writer) error {
	if args[1] == "list" && n.retryListStarted != nil && n.programN.Load() > 0 {
		select {
		case n.retryListStarted <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if args[1] == "list" {
		select {
		case n.listStarted <- struct{}{}:
		default:
		}
		if n.listGate != nil {
			<-n.listGate
		}
		_, _ = io.WriteString(output, n.list)
		return nil
	}
	if n.programN.Add(1) > 1 && n.blockRetry {
		<-ctx.Done()
		return ctx.Err()
	}
	_, _ = io.WriteString(output, n.programOutput)
	select {
	case n.programDone <- struct{}{}:
	default:
	}
	return errors.New("exit status 1")
}

type noWriteFlash struct {
	application *app
	runner      *noWriteRunner
	rec         *syncRecorder
	runLog      *bytes.Buffer
	done        chan struct{}
}

func startNoWriteFlash(t *testing.T, runner *noWriteRunner) (*noWriteFlash, *stopRun) {
	t.Helper()
	return startNoWriteFlashWith(t, runner, 5*time.Second, false)
}

func startNoWriteFlashWith(t *testing.T, runner *noWriteRunner, grace time.Duration, eraseAll bool) (*noWriteFlash, *stopRun) {
	t.Helper()
	runner.listStarted = make(chan struct{}, 1)
	runner.programDone = make(chan struct{}, 1)
	application := newApp("nrfutil", runner.run, true, "ready")
	application.inflightDir = filepath.Join(t.TempDir(), inflightDirName)
	releaseHeldOnCleanup(t, application)
	f := &noWriteFlash{
		application: application,
		runner:      runner,
		rec:         &syncRecorder{header: http.Header{}},
		runLog:      &bytes.Buffer{},
		done:        make(chan struct{}),
	}
	application.runLog = f.runLog
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(grace))
	request := flashRequest(t, "L", "app.hex", ":00000001FF\n")
	if eraseAll {
		application.setProjects([]project{{id: "wipe", name: "整片", eraseAll: true}}, nil)
		request = projectFlashRequest(t, "wipe", "L", "app.hex", ":00000001FF\n")
	}
	go func() {
		application.handleFlash(f.rec, request)
		close(f.done)
	}()
	t.Cleanup(func() {
		application.abortOperations()
		<-f.done
	})
	return f, r
}

func newWritesHalted(application *app) bool {
	select {
	case <-application.writesHalted:
		return true
	default:
		return false
	}
}

func waitHalted(t *testing.T, application *app) {
	t.Helper()
	select {
	case <-application.writesHalted:
	case <-time.After(2 * time.Second):
		t.Fatal("new writes were not halted after the deadline signal")
	}
}

// checkNoWriteResult pins the outcome of a flash stopped before it changed
// the target: a definite failure, logged, uncounted, with no marker left.
func checkNoWriteResult(t *testing.T, f *noWriteFlash, wantPrograms int32) {
	t.Helper()
	waitFor(t, f.done, "flash handler to return")
	if got := f.runner.programN.Load(); got != wantPrograms {
		t.Errorf("program calls = %d, want %d", got, wantPrograms)
	}
	if aborted(f.application) {
		t.Error("abortOperations called although nothing was written")
	}
	events := decodeEvents(t, f.rec.bytes())
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != closeNoWriteMessage {
		t.Errorf("last event = %+v, want the no-write failure", last)
	}
	if last.State == nil || last.State.LeftCount != 0 || last.State.Busy {
		t.Errorf("last state = %+v, want L count 0 and not busy", last.State)
	}
	if n := countMessage(events, closeUnconfirmedEvent); n != 0 {
		t.Errorf("unconfirmed-result event sent %d time(s)", n)
	}
	if !strings.Contains(f.runLog.String(), "燒錄結果："+closeNoWriteMessage+"\n") {
		t.Errorf("run log = %q, want the no-write result line", f.runLog.String())
	}
	if markers := inflightMarkers(t, f.application); len(markers) != 0 {
		t.Errorf("unconfirmed-flash markers = %v, want none", markers)
	}
}

// The deadline arrives while the read-only list runs: the list finishes on
// its own and the program step never starts.
func TestCloseDuringListNeverStartsProgram(t *testing.T) {
	gate := make(chan struct{})
	f, r := startNoWriteFlash(t, &noWriteRunner{list: oneJLink, listGate: gate})
	waitFor(t, f.runner.listStarted, "device list")
	r.send(t, syscall.SIGTERM)
	waitHalted(t, f.application)
	close(gate)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
	checkShortShutdown(t, r)
	checkNoWriteResult(t, f, 0)
}

func TestCloseDuringJLinkWaitEndsWaitAtOnce(t *testing.T) {
	// A poll far longer than the bound below, so only the halt can end the wait.
	shortenJLinkSettle(t, time.Minute, 30*time.Second)
	f, r := startNoWriteFlash(t, &noWriteRunner{list: zeroDevices})
	waitFor(t, f.runner.listStarted, "device list")
	sent := time.Now()
	r.send(t, syscall.SIGTERM)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
	waitFor(t, f.done, "flash handler to return")
	if elapsed := time.Since(sent); elapsed > time.Second {
		t.Errorf("flash ended %v after the signal, want well under the 5s grace", elapsed)
	}
	checkNoWriteResult(t, f, 0)
}

// After a program attempt, even one that failed to open the probe, the halt
// no longer applies: the retry runs and an unfinished flash stays unconfirmed.
func TestCloseAfterProbeOpenFailureKeepsRetrying(t *testing.T) {
	for _, eraseAll := range []bool{false, true} {
		name := "erase touched"
		if eraseAll {
			name = "erase all"
		}
		t.Run(name, func(t *testing.T) {
			// The poll outlasts the halt, so the halt lands during the retry wait.
			shortenJLinkSettle(t, time.Minute, 300*time.Millisecond)
			f, r := startNoWriteFlashWith(t, &noWriteRunner{list: oneJLink, programOutput: probeFailure + "\n", blockRetry: true}, time.Second, eraseAll)
			waitFor(t, f.runner.programDone, "first program attempt")
			r.send(t, syscall.SIGTERM)
			waitHalted(t, f.application)
			want := "收到 " + syscall.SIGTERM.String() + "，停止服務\n" + closeUnconfirmedEvent + "\n" + closeExitNotice + "\n"
			if code := waitFor(t, r.code, "runStop to return"); code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if got := r.out.String(); got != want {
				t.Errorf("output = %q, want %q", got, want)
			}
			if len(r.fakes.calls) != 0 {
				t.Errorf("calls = %v, want no session kill and no Shutdown", r.fakes.calls)
			}
			if got := f.runner.programN.Load(); got != 2 {
				t.Errorf("program calls = %d, want 2", got)
			}
			if aborted(f.application) {
				t.Error("abortOperations called although the retry must keep running")
			}
			if markers := inflightMarkers(t, f.application); len(markers) != 1 {
				t.Errorf("unconfirmed-flash markers = %v, want one", markers)
			}
			events := decodeEvents(t, f.rec.bytes())
			last := events[len(events)-1]
			if last.Level != "error" || !last.Done || last.Success || last.Message != closeUnconfirmedEvent {
				t.Errorf("last event = %+v, want the unconfirmed-result error", last)
			}
			if n := countMessage(events, closeNoWriteMessage); n != 0 {
				t.Errorf("no-write result sent %d time(s)", n)
			}
			if strings.Contains(f.runLog.String(), closeNoWriteMessage) {
				t.Errorf("run log = %q, want no no-write result", f.runLog.String())
			}
		})
	}
}

// The grace runs out between attempts, while no nrfutil runs, so the last
// word says the flash was waiting to retry rather than that nrfutil may still
// be writing.
func TestCloseDuringRetryWaitSaysWaiting(t *testing.T) {
	// The poll outlasts the grace, so the grace ends inside the retry wait.
	shortenJLinkSettle(t, time.Minute, time.Minute)
	f, r := startNoWriteFlashWith(t, &noWriteRunner{list: oneJLink, programOutput: probeFailure + "\n"}, time.Second, false)
	waitFor(t, f.runner.programDone, "first program attempt")
	r.send(t, syscall.SIGTERM)
	want := "收到 " + syscall.SIGTERM.String() + "，停止服務\n" + closeRetryWaitEvent + "\n" + closeExitNotice + "\n"
	if code := waitFor(t, r.code, "runStop to return"); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if got := r.out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if got := f.runner.programN.Load(); got != 1 {
		t.Errorf("program calls = %d, want 1", got)
	}
	if markers := inflightMarkers(t, f.application); len(markers) != 1 {
		t.Errorf("unconfirmed-flash markers = %v, want one", markers)
	}
	events := decodeEvents(t, f.rec.bytes())
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != closeRetryWaitEvent {
		t.Errorf("last event = %+v, want the retry-wait unconfirmed error", last)
	}
	if n := countMessage(events, closeUnconfirmedEvent); n != 0 {
		t.Errorf("nrfutil-may-be-writing event sent %d time(s)", n)
	}
}

// The device list between attempts belongs to the retry wait too: no write
// runs while it does.
func TestCloseDuringRetryListSaysWaiting(t *testing.T) {
	shortenJLinkSettle(t, time.Minute, 10*time.Millisecond)
	runner := &noWriteRunner{list: oneJLink, programOutput: probeFailure + "\n", retryListStarted: make(chan struct{}, 1)}
	f, r := startNoWriteFlashWith(t, runner, time.Second, false)
	waitFor(t, runner.retryListStarted, "device list of the retry")
	r.send(t, syscall.SIGTERM)
	want := "收到 " + syscall.SIGTERM.String() + "，停止服務\n" + closeRetryWaitEvent + "\n" + closeExitNotice + "\n"
	if code := waitFor(t, r.code, "runStop to return"); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if got := r.out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if got := f.runner.programN.Load(); got != 1 {
		t.Errorf("program calls = %d, want 1", got)
	}
	events := decodeEvents(t, f.rec.bytes())
	if last := events[len(events)-1]; last.Message != closeRetryWaitEvent {
		t.Errorf("last event = %+v, want the retry-wait unconfirmed error", last)
	}
}

func TestProgramHaltedBeforeEraseAll(t *testing.T) {
	runner := &scriptedListRunner{lists: []string{oneJLink}}
	application := newApp("nrfutil", runner.run, true, "ready")
	application.haltNewWrites()
	application.haltNewWrites()
	var output bytes.Buffer
	err := application.program(context.Background(), &output, "app.hex", true)
	if !errors.Is(err, errNoWriteBeforeClose) || errors.As(err, new(*erasedError)) {
		t.Fatalf("err = %v, want the bare no-write error", err)
	}
	if got := runner.programN.Load(); got != 0 {
		t.Errorf("program calls = %d, want 0", got)
	}
	if strings.Contains(output.String(), "整片抹除") {
		t.Errorf("output announces the erase: %q", output.String())
	}
}

// Only a stop with a system deadline halts new writes.
func TestOnlyDeadlineStopHaltsWrites(t *testing.T) {
	t.Run("interrupt", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
		r.send(t, os.Interrupt)
		r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n")
		if newWritesHalted(application) {
			t.Error("Ctrl+C halted new writes")
		}
	})

	t.Run("term without deadline", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		r := startRunStop(t, application, nil, nil, time.Minute)
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		if newWritesHalted(application) {
			t.Error("SIGTERM without a deadline halted new writes")
		}
	})

	t.Run("browser closed", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		closed := make(chan struct{})
		close(closed)
		r := startRunStopLimits(t, application, closed, nil, closeGraceLimits(time.Second))
		r.finish(t, 0, "app 視窗已關閉，停止服務\n")
		if newWritesHalted(application) {
			t.Error("closing the app window halted new writes")
		}
	})

	t.Run("forced", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		busyUntilAbort(application)
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
		r.send(t, os.Interrupt)
		r.waitForOutput(t, stopWaitingLine)
		r.send(t, os.Interrupt)
		r.finish(t, 1, "收到 "+os.Interrupt.String()+"，停止服務\n"+stopWaitingLine+"收到 "+os.Interrupt.String()+stopForcedTail)
		if newWritesHalted(application) {
			t.Error("a forced stop halted new writes")
		}
	})

	t.Run("deadline", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		if !newWritesHalted(application) {
			t.Error("the deadline stop did not halt new writes")
		}
	})

	t.Run("interrupt then deadline", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		gen, _ := application.beginFlash()
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
		r.send(t, os.Interrupt)
		r.waitForOutput(t, stopWaitingLine)
		if newWritesHalted(application) {
			t.Error("Ctrl+C alone halted new writes")
		}
		r.send(t, syscall.SIGTERM)
		waitHalted(t, application)
		application.clearBusy(gen)
		r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n"+stopWaitingLine)
	})
}
