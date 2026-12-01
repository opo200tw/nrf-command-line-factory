package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

const openRetryNotice = "等待後重試"

var errProgramExit = errors.New("exit status 1")

const (
	serialA = "100000001"
	serialB = "100000002"
)

func jlinkList(serial string) string {
	return `{"type":"info","data":{"devices":[{"serialNumber":"` + serial + `","traits":{"jlink":true}}]}}` + "\n"
}

func shortenOpenRetry(t *testing.T, openWait, settleWait, poll time.Duration) {
	t.Helper()
	shortenJLinkSettle(t, settleWait, poll)
	old := jlinkOpenRetryWait
	jlinkOpenRetryWait = openWait
	t.Cleanup(func() { jlinkOpenRetryWait = old })
}

type programStep struct {
	output string
	err    error
}

// openRetryRunner answers the n-th `device list` with lists[n] and the n-th
// `device program` with programs[n]; the last entry of each repeats.
type openRetryRunner struct {
	mu       sync.Mutex
	lists    []string
	programs []programStep
	listN    int
	programN int
}

func (s *openRetryRunner) run(_ context.Context, _ string, args []string, output io.Writer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch args[1] {
	case "list":
		n := min(s.listN, len(s.lists)-1)
		s.listN++
		_, _ = io.WriteString(output, s.lists[n])
		return nil
	case "program":
		n := min(s.programN, len(s.programs)-1)
		s.programN++
		_, _ = io.WriteString(output, s.programs[n].output)
		return s.programs[n].err
	default:
		return errors.New("unexpected command")
	}
}

func (s *openRetryRunner) programCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.programN
}

func openFailure(line string) programStep {
	return programStep{output: "Error: " + line + "\n", err: errProgramExit}
}

func TestProgramRetriesWhenProbeCannotBeOpened(t *testing.T) {
	cases := map[string]string{
		"probe":      "Cannot connect to the probe/programmer",
		"emulator":   "No emulator with connection info",
		"upper case": "CANNOT CONNECT TO THE PROBE/PROGRAMMER",
		"mixed case": "no Emulator With Connection INFO",
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
			runner := &openRetryRunner{
				lists:    []string{oneJLink},
				programs: []programStep{openFailure(line), {}},
			}
			application := newApp("nrfutil", runner.run, true, "ready")

			var output bytes.Buffer
			if err := application.program(context.Background(), &output, "app.hex", false); err != nil {
				t.Fatalf("program: %v", err)
			}
			if got := runner.programCalls(); got != 2 {
				t.Fatalf("program calls = %d, want 2", got)
			}
			if got := strings.Count(output.String(), openRetryNotice); got != 1 {
				t.Fatalf("retry notice appeared %d times, want 1; output = %q", got, output.String())
			}
		})
	}
}

func TestProgramGivesUpWhenProbeNeverOpens(t *testing.T) {
	const wait = 100 * time.Millisecond
	const failure = "Cannot connect to the probe/programmer"
	shortenOpenRetry(t, wait, 2*time.Second, 10*time.Millisecond)
	runner := &openRetryRunner{
		lists:    []string{jlinkList(serialA)},
		programs: []programStep{openFailure(failure)},
	}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	start := time.Now()
	err := application.program(context.Background(), &output, "app.hex", false)
	elapsed := time.Since(start)
	if err == nil || err.Error() != "J-Link 無法連線，請確認連接後再試一次" {
		t.Fatalf("err = %v, want exactly the J-Link connect error", err)
	}
	if !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want it to wrap %v", err, errProgramExit)
	}
	if elapsed < wait || elapsed > wait+time.Second {
		t.Fatalf("gave up after %v, want about %v", elapsed, wait)
	}
	if got := runner.programCalls(); got < 3 {
		t.Fatalf("program calls = %d, want at least 3", got)
	}
	if got := strings.Count(output.String(), openRetryNotice); got != 1 {
		t.Fatalf("retry notice appeared %d times, want 1; output = %q", got, output.String())
	}
	if got := strings.Count(output.String(), failure); got != 2 {
		t.Fatalf("nrfutil error appeared %d times, want 2 (first and last); output = %q", got, output.String())
	}
	if got := strings.Count(output.String(), "J-Link "+serialA+"\n"); got != 1 {
		t.Fatalf("serial line appeared %d times, want 1; output = %q", got, output.String())
	}
}

func TestProgramRetryShowsOutputOfTheSuccessfulAttempt(t *testing.T) {
	const failure = "Cannot connect to the probe/programmer"
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &openRetryRunner{
		lists: []string{jlinkList(serialA)},
		programs: []programStep{
			openFailure(failure),
			openFailure(failure),
			{output: "Programmed and verified\n"},
		},
	}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	if err := application.program(context.Background(), &output, "app.hex", false); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got := runner.programCalls(); got != 3 {
		t.Fatalf("program calls = %d, want 3", got)
	}
	if !strings.Contains(output.String(), "Programmed and verified") {
		t.Fatalf("missing the successful attempt's output; output = %q", output.String())
	}
	if got := strings.Count(output.String(), failure); got != 1 {
		t.Fatalf("nrfutil error appeared %d times, want 1; output = %q", got, output.String())
	}
}

func TestProgramRetryShowsOutputOfAnotherFailure(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &openRetryRunner{
		lists: []string{jlinkList(serialA)},
		programs: []programStep{
			openFailure("Cannot connect to the probe/programmer"),
			{output: "Error: verify failed\n", err: errProgramExit},
		},
	}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	err := application.program(context.Background(), &output, "app.hex", false)
	if err == nil || !strings.HasPrefix(err.Error(), "nrfutil program") {
		t.Fatalf("err = %v, want the nrfutil program error", err)
	}
	if !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want it to wrap %v", err, errProgramExit)
	}
	if got := runner.programCalls(); got != 2 {
		t.Fatalf("program calls = %d, want 2", got)
	}
	if !strings.Contains(output.String(), "verify failed") {
		t.Fatalf("missing the failing attempt's output; output = %q", output.String())
	}
}

func TestProgramRetryShowsAChangedSerial(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &openRetryRunner{
		lists:    []string{jlinkList(serialA), jlinkList(serialB)},
		programs: []programStep{openFailure("Cannot connect to the probe/programmer"), {}},
	}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	if err := application.program(context.Background(), &output, "app.hex", false); err != nil {
		t.Fatalf("program: %v", err)
	}
	for _, serial := range []string{serialA, serialB} {
		if got := strings.Count(output.String(), "J-Link "+serial+"\n"); got != 1 {
			t.Fatalf("serial line for %s appeared %d times, want 1; output = %q", serial, got, output.String())
		}
	}
}

func TestProgramDoesNotRetryOtherFailures(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &openRetryRunner{
		lists:    []string{oneJLink},
		programs: []programStep{{output: "Error: verify failed\n", err: errProgramExit}, {}},
	}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	err := application.program(context.Background(), &output, "app.hex", false)
	if err == nil || !strings.HasPrefix(err.Error(), "nrfutil program") {
		t.Fatalf("err = %v, want the nrfutil program error", err)
	}
	if got := runner.programCalls(); got != 1 {
		t.Fatalf("program calls = %d, want 1", got)
	}
	if strings.Contains(output.String(), openRetryNotice) {
		t.Fatalf("unexpected retry notice; output = %q", output.String())
	}
}

func TestProgramRetryWaitsForJLinkToReEnumerate(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &openRetryRunner{
		lists:    []string{oneJLink, zeroDevices, zeroDevices, oneJLink},
		programs: []programStep{openFailure("No emulator with connection info"), {}},
	}
	application := newApp("nrfutil", runner.run, true, "ready")

	var output bytes.Buffer
	if err := application.program(context.Background(), &output, "app.hex", false); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got := runner.programCalls(); got != 2 {
		t.Fatalf("program calls = %d, want 2", got)
	}
	if got := strings.Count(output.String(), settleNotice); got != 1 {
		t.Fatalf("settle notice appeared %d times, want 1; output = %q", got, output.String())
	}
}

func TestProgramRetryRejectsSeveralJLinks(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &openRetryRunner{
		lists:    []string{oneJLink, twoJLinks},
		programs: []programStep{openFailure("Cannot connect to the probe/programmer"), {}},
	}
	application := newApp("nrfutil", runner.run, true, "ready")

	err := application.program(context.Background(), io.Discard, "app.hex", false)
	if err == nil || !strings.Contains(err.Error(), "多個") {
		t.Fatalf("err = %v, want the multiple J-Link error", err)
	}
	if got := runner.programCalls(); got != 1 {
		t.Fatalf("program calls = %d, want 1", got)
	}
}

func TestProgramRetryWaitEndsWhenContextIsCanceled(t *testing.T) {
	shortenOpenRetry(t, 30*time.Second, 2*time.Second, 5*time.Second)
	runner := &openRetryRunner{
		lists:    []string{oneJLink},
		programs: []programStep{openFailure("Cannot connect to the probe/programmer")},
	}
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
		t.Fatalf("returned after %v, want well under the 5s poll", elapsed)
	}
	if got := runner.programCalls(); got != 1 {
		t.Fatalf("program calls = %d, want 1", got)
	}
}
