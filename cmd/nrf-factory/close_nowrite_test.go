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
// gate: at once) and fails every `device program` with programOutput.
type noWriteRunner struct {
	list          string
	listStarted   chan struct{}
	listGate      <-chan struct{}
	programOutput string
	programN      atomic.Int32
	programDone   chan struct{}
}

func (n *noWriteRunner) run(_ context.Context, _ string, args []string, output io.Writer) error {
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
	n.programN.Add(1)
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
	runner.listStarted = make(chan struct{}, 1)
	runner.programDone = make(chan struct{}, 1)
	application := newApp("nrfutil", runner.run, true, "ready")
	application.inflightDir = filepath.Join(t.TempDir(), inflightDirName)
	f := &noWriteFlash{
		application: application,
		runner:      runner,
		rec:         &syncRecorder{header: http.Header{}},
		runLog:      &bytes.Buffer{},
		done:        make(chan struct{}),
	}
	application.runLog = f.runLog
	r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(5*time.Second))
	request := flashRequest(t, "L", "app.hex", ":00000001FF\n")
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

// A failed probe open did not touch the target, so its retry is held back.
func TestCloseDuringProbeOpenRetryStopsRetry(t *testing.T) {
	shortenJLinkSettle(t, time.Minute, 30*time.Second)
	f, r := startNoWriteFlash(t, &noWriteRunner{list: oneJLink, programOutput: probeFailure + "\n"})
	waitFor(t, f.runner.programDone, "first program attempt")
	sent := time.Now()
	r.send(t, syscall.SIGTERM)
	r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
	waitFor(t, f.done, "flash handler to return")
	if elapsed := time.Since(sent); elapsed > time.Second {
		t.Errorf("flash ended %v after the signal, want well under the 5s grace", elapsed)
	}
	checkNoWriteResult(t, f, 1)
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
		if application.newWritesHalted() {
			t.Error("Ctrl+C halted new writes")
		}
	})

	t.Run("term without deadline", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		r := startRunStop(t, application, nil, nil, time.Minute)
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		if application.newWritesHalted() {
			t.Error("SIGTERM without a deadline halted new writes")
		}
	})

	t.Run("browser closed", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		closed := make(chan struct{})
		close(closed)
		r := startRunStopLimits(t, application, closed, nil, closeGraceLimits(time.Second))
		r.finish(t, 0, "app 視窗已關閉，停止服務\n")
		if application.newWritesHalted() {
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
		if application.newWritesHalted() {
			t.Error("a forced stop halted new writes")
		}
	})

	t.Run("deadline", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
		r.send(t, syscall.SIGTERM)
		r.finish(t, 0, "收到 "+syscall.SIGTERM.String()+"，停止服務\n")
		if !application.newWritesHalted() {
			t.Error("the deadline stop did not halt new writes")
		}
	})

	t.Run("interrupt then deadline", func(t *testing.T) {
		application := newApp("nrfutil", nil, true, "ready")
		gen, _ := application.beginFlash()
		r := startRunStopLimits(t, application, nil, nil, closeGraceLimits(time.Second))
		r.send(t, os.Interrupt)
		r.waitForOutput(t, stopWaitingLine)
		if application.newWritesHalted() {
			t.Error("Ctrl+C alone halted new writes")
		}
		r.send(t, syscall.SIGTERM)
		waitHalted(t, application)
		application.clearBusy(gen)
		r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n"+stopWaitingLine)
	})
}
