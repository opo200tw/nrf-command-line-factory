package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const settleNotice = "等待重新列舉"

// shortenJLinkSettle makes the re-enumeration wait fast for one test.
func shortenJLinkSettle(t *testing.T, wait, poll time.Duration) {
	t.Helper()
	oldWait, oldPoll := jlinkSettleWait, jlinkSettlePoll
	jlinkSettleWait, jlinkSettlePoll = wait, poll
	t.Cleanup(func() {
		jlinkSettleWait, jlinkSettlePoll = oldWait, oldPoll
	})
}

// scriptedListRunner answers the n-th `device list` with lists[n] (the last
// entry repeats once the script runs out) and counts every call.
type scriptedListRunner struct {
	lists    []string
	listErr  error
	listN    atomic.Int32
	programN atomic.Int32
}

func (s *scriptedListRunner) run(_ context.Context, _ string, args []string, output io.Writer) error {
	switch args[1] {
	case "list":
		n := int(s.listN.Add(1)) - 1
		if s.listErr != nil {
			return s.listErr
		}
		if n >= len(s.lists) {
			n = len(s.lists) - 1
		}
		_, _ = io.WriteString(output, s.lists[n])
		return nil
	case "program":
		s.programN.Add(1)
		return nil
	default:
		return errors.New("unexpected command")
	}
}

func TestProgramWaitsForJLinkToReEnumerate(t *testing.T) {
	shortenJLinkSettle(t, 2*time.Second, 10*time.Millisecond)
	runner := &scriptedListRunner{lists: []string{zeroDevices, zeroDevices, oneJLink}}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	if err := application.program(context.Background(), &output, "app.hex", false); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got := runner.listN.Load(); got != 3 {
		t.Fatalf("list calls = %d, want 3", got)
	}
	if got := runner.programN.Load(); got != 1 {
		t.Fatalf("program calls = %d, want 1", got)
	}
	if got := strings.Count(output.String(), settleNotice); got != 1 {
		t.Fatalf("settle notice appeared %d times, want 1; output = %q", got, output.String())
	}
}

func TestProgramGivesUpWhenJLinkNeverReturns(t *testing.T) {
	const wait = 100 * time.Millisecond
	shortenJLinkSettle(t, wait, 10*time.Millisecond)
	runner := &scriptedListRunner{lists: []string{zeroDevices}}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	start := time.Now()
	err := application.program(context.Background(), &output, "app.hex", false)
	elapsed := time.Since(start)
	if err == nil || err.Error() != "找不到 J-Link" {
		t.Fatalf("err = %v, want 找不到 J-Link", err)
	}
	if elapsed < wait || elapsed > wait+time.Second {
		t.Fatalf("gave up after %v, want about %v", elapsed, wait)
	}
	if got := runner.programN.Load(); got != 0 {
		t.Fatalf("program calls = %d, want 0", got)
	}
	if got := strings.Count(output.String(), settleNotice); got != 1 {
		t.Fatalf("settle notice appeared %d times, want 1; output = %q", got, output.String())
	}
}

func TestProgramStopsWaitingWhenSeveralJLinksAppear(t *testing.T) {
	shortenJLinkSettle(t, 2*time.Second, 10*time.Millisecond)
	runner := &scriptedListRunner{lists: []string{zeroDevices, twoJLinks, oneJLink}}
	application := newApp("nrfutil", runner.run, true, "ready")

	err := application.program(context.Background(), io.Discard, "app.hex", false)
	if err == nil || !strings.Contains(err.Error(), "多個") {
		t.Fatalf("err = %v, want the multiple J-Link error", err)
	}
	if got := runner.listN.Load(); got != 2 {
		t.Fatalf("list calls = %d, want 2", got)
	}
	if got := runner.programN.Load(); got != 0 {
		t.Fatalf("program calls = %d, want 0", got)
	}
}

func TestProgramRejectsSeveralJLinksImmediately(t *testing.T) {
	shortenJLinkSettle(t, 2*time.Second, 10*time.Millisecond)
	runner := &scriptedListRunner{lists: []string{twoJLinks, oneJLink}}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	err := application.program(context.Background(), &output, "app.hex", false)
	if err == nil || !strings.Contains(err.Error(), "多個") {
		t.Fatalf("err = %v, want the multiple J-Link error", err)
	}
	if got := runner.listN.Load(); got != 1 {
		t.Fatalf("list calls = %d, want 1", got)
	}
	if strings.Contains(output.String(), settleNotice) {
		t.Fatalf("unexpected settle notice; output = %q", output.String())
	}
}

func TestProgramListFailureIsNotRetried(t *testing.T) {
	shortenJLinkSettle(t, 2*time.Second, 10*time.Millisecond)
	runner := &scriptedListRunner{lists: []string{oneJLink}, listErr: errors.New("exit status 1")}
	application := newApp("nrfutil", runner.run, true, "ready")

	err := application.program(context.Background(), io.Discard, "app.hex", false)
	if err == nil || !strings.Contains(err.Error(), "無法列舉 J-Link") {
		t.Fatalf("err = %v, want the list failure", err)
	}
	if got := runner.listN.Load(); got != 1 {
		t.Fatalf("list calls = %d, want 1", got)
	}
	if got := runner.programN.Load(); got != 0 {
		t.Fatalf("program calls = %d, want 0", got)
	}
}

func TestProgramWaitEndsWhenContextIsCanceled(t *testing.T) {
	const wait = 5 * time.Second
	shortenJLinkSettle(t, wait, 10*time.Millisecond)
	runner := &scriptedListRunner{lists: []string{zeroDevices}}
	application := newApp("nrfutil", runner.run, true, "ready")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(50*time.Millisecond, cancel)

	start := time.Now()
	err := application.program(ctx, io.Discard, "app.hex", false)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed > time.Second {
		t.Fatalf("returned after %v, want well under %v", elapsed, wait)
	}
	if got := runner.programN.Load(); got != 0 {
		t.Fatalf("program calls = %d, want 0", got)
	}
}
