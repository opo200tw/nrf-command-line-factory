package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const eraseTestSerial = "000000000123"
const eraseTestJLink = `{"type":"info","data":{"devices":[{"serialNumber":"` + eraseTestSerial + `","traits":{"jlink":true}}]}}` + "\n"
const protectedMessage = "目標的開機區受保護，需要整片抹除：請在專案設定檔把 erase 設為 all 後重新燒錄"
const protectedOutput = "Programming\nError: address 0x00000000 is in a Protected RRAMC region\n"
const probeFailure = "Cannot connect to the probe/programmer"

var errFakeProgram = errors.New("fake program failure")

type eraseRunner struct {
	mu        sync.Mutex
	calls     [][]string
	lists     []string
	listN     int
	resets    []programStep
	erases    []programStep
	programs  []programStep
	resetN    int
	eraseN    int
	programN  int
	eraseWait chan<- struct{}
	onReset   func()
	onErase   func()
	onProgram func()
}

const fakeResetOutput = "fake reset output"

func nthStep(steps []programStep, n int, fallback programStep) programStep {
	if len(steps) == 0 {
		return fallback
	}
	return steps[min(n, len(steps)-1)]
}

func (r *eraseRunner) run(ctx context.Context, _ string, args []string, output io.Writer) error {
	r.mu.Lock()
	r.calls = append(r.calls, append([]string(nil), args...))
	var step programStep
	switch args[1] {
	case "list":
		listing := eraseTestJLink
		if len(r.lists) > 0 {
			listing = r.lists[min(r.listN, len(r.lists)-1)]
		}
		r.listN++
		r.mu.Unlock()
		_, _ = io.WriteString(output, listing)
		return nil
	case "reset":
		step = nthStep(r.resets, r.resetN, programStep{output: fakeResetOutput + "\n"})
		r.resetN++
	case "erase":
		if r.eraseWait != nil {
			r.mu.Unlock()
			r.eraseWait <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		step = nthStep(r.erases, r.eraseN, programStep{output: "fake erase output\n"})
		r.eraseN++
	case "program":
		step = nthStep(r.programs, r.programN, programStep{})
		r.programN++
	default:
		r.mu.Unlock()
		return errors.New("unexpected command")
	}
	onReset, onErase, onProgram := r.onReset, r.onErase, r.onProgram
	r.mu.Unlock()
	_, _ = io.WriteString(output, step.output)
	if args[1] == "reset" && onReset != nil {
		onReset()
	}
	if args[1] == "erase" && onErase != nil {
		onErase()
	}
	if args[1] == "program" && onProgram != nil {
		onProgram()
	}
	return step.err
}

func (r *eraseRunner) stages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	stages := make([]string, 0, len(r.calls))
	for _, call := range r.calls {
		stages = append(stages, call[1])
	}
	return stages
}

func (r *eraseRunner) callsOf(stage string) [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var calls [][]string
	for _, call := range r.calls {
		if call[1] == stage {
			calls = append(calls, call)
		}
	}
	return calls
}

func (r *eraseRunner) deviceSteps() []string {
	var steps []string
	for _, stage := range r.stages() {
		if stage != "list" {
			steps = append(steps, stage)
		}
	}
	return steps
}

func eraseApp(t *testing.T, runner *eraseRunner) *app {
	t.Helper()
	application := newApp("nrfutil", runner.run, true, "ready")
	application.setProjects([]project{
		{id: "keep", name: "保留"},
		{id: "wipe", name: "整片", eraseAll: true},
	}, nil)
	return application
}

func flashEvents(t *testing.T, application *app, projectID string) []apiEvent {
	t.Helper()
	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, projectFlashRequest(t, projectID, "L", "fw.hex", ":00000001FF\n"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	return decodeEvents(t, recorder.Body.Bytes())
}

func indexOfMessage(events []apiEvent, message string) int {
	for i, event := range events {
		if event.Message == message {
			return i
		}
	}
	return -1
}

func countMessage(events []apiEvent, message string) int {
	n := 0
	for _, event := range events {
		if event.Message == message {
			n++
		}
	}
	return n
}

func assertFlashFailed(t *testing.T, application *app, events []apiEvent, message string) {
	t.Helper()
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != message {
		t.Fatalf("last event = %+v, want error %q", last, message)
	}
	if last.State == nil || last.State.LeftCount != 0 || last.State.RightCount != 0 || last.State.Busy {
		t.Fatalf("state = %+v", last.State)
	}
	if application.isBusy() {
		t.Fatal("busy left set")
	}
}

func TestFlashEraseAllRunsEraseBeforeProgram(t *testing.T) {
	runner := &eraseRunner{}
	application := eraseApp(t, runner)

	events := flashOK(t, application, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))

	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	if got, want := runner.callsOf("erase"), [][]string{{"device", "erase", "--all", "--serial-number", eraseTestSerial}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("erase args = %q, want %q", got, want)
	}
	program := runner.callsOf("program")[0]
	if !containsPair(program, "--serial-number", eraseTestSerial) {
		t.Fatalf("program args = %q", program)
	}
	if !containsPair(program, "--options", "chip_erase_mode=ERASE_RANGES_TOUCHED_BY_FIRMWARE,verify=VERIFY_READ,reset=RESET_SYSTEM") {
		t.Fatalf("program options changed: %q", program)
	}

	if events[0].Message != "整片 · L 側：準備燒錄 fw.hex" {
		t.Fatalf("first event = %+v", events[0])
	}
	if indexOfMessage(events, "此專案燒錄前會整片抹除") >= 0 {
		t.Fatalf("removed notice still sent: %q", flashMessages(events))
	}
	if got := countMessage(events, "整片抹除…"); got != 1 {
		t.Fatalf("erase line appeared %d times, want 1: %q", got, flashMessages(events))
	}
	erasing := indexOfMessage(events, "整片抹除…")
	eraseOutput := indexOfMessage(events, "fake erase output")
	if eraseOutput < 0 || erasing > eraseOutput || events[erasing].Level != "info" {
		t.Fatalf("events = %q", flashMessages(events))
	}
	if counts := projectCountsOf(*events[len(events)-1].State); counts["wipe"] != [2]int{1, 0} {
		t.Fatalf("counts = %v", counts)
	}
}

func TestProgramEraseThenProgramFailureReportsErase(t *testing.T) {
	runner := &eraseRunner{programs: []programStep{{output: "Error: verify failed\n", err: errFakeProgram}}}
	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	var erased *erasedError
	if !errors.As(err, &erased) {
		t.Fatalf("err = %v, want *erasedError", err)
	}
	if !strings.HasPrefix(err.Error(), "nrfutil program:") || !strings.HasSuffix(err.Error(), erasedNotice) {
		t.Fatalf("err = %q", err.Error())
	}
	if !errors.Is(err, errFakeProgram) {
		t.Fatalf("original error not wrapped: %v", err)
	}
}

func TestFlashEraseThenProgramFailureReportsErase(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programs: []programStep{{output: "Error: verify failed\n", err: errFakeProgram}}}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "wipe")

	last := events[len(events)-1]
	if !strings.Contains(last.Message, "目標已開始整片抹除") {
		t.Fatalf("last event = %+v", last)
	}
	assertFlashFailed(t, application, events, "燒錄失敗：nrfutil program: fake program failure"+erasedNotice)
}

func TestProgramEraseFailureStopsBeforeProgram(t *testing.T) {
	runner := &eraseRunner{erases: []programStep{{output: "Error: erase failed\n", err: errors.New("fake erase failure")}}}
	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if got, want := runner.stages(), []string{"list", "reset", "list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	if !errors.As(err, new(*erasedError)) || !strings.Contains(err.Error(), "nrfutil erase:") {
		t.Fatalf("err = %v, want *erasedError from nrfutil erase", err)
	}
}

func TestFlashEraseFailureStopsBeforeProgram(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{erases: []programStep{{err: errors.New("fake erase failure")}}}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "wipe")

	if got, want := runner.stages(), []string{"list", "reset", "list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	assertFlashFailed(t, application, events, "燒錄失敗：nrfutil erase: fake erase failure"+erasedNotice)
}

func TestProgramEraseRetriesWhenProbeCannotBeOpened(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{erases: []programStep{openFailure(probeFailure), {}}}

	var output bytes.Buffer
	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "list", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	if got := strings.Count(output.String(), openRetryNotice); got != 1 {
		t.Fatalf("retry notice appeared %d times, want 1; output = %q", got, output.String())
	}
	if got := strings.Count(output.String(), "整片抹除…"); got != 1 {
		t.Fatalf("erase line appeared %d times, want 1; output = %q", got, output.String())
	}
}

func TestProgramEraseGivesUpWhenProbeNeverOpens(t *testing.T) {
	shortenOpenRetry(t, 100*time.Millisecond, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{erases: []programStep{openFailure(probeFailure)}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if errors.As(err, new(*erasedError)) || !errors.As(err, new(*probeOpenError)) {
		t.Fatalf("err = %v, want *probeOpenError without *erasedError: the probe never opened", err)
	}
	if !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want it to wrap %v", err, errProgramExit)
	}
	for _, stage := range runner.stages() {
		if stage == "program" {
			t.Fatalf("program ran after the erase gave up: %q", runner.stages())
		}
	}
}

func TestProgramAfterEraseRetriesWithoutRelisting(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure), {}}}

	var output bytes.Buffer
	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "program", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	if retried := runner.callsOf("program")[1]; !containsPair(retried, "--serial-number", eraseTestSerial) {
		t.Fatalf("retried program args = %q", retried)
	}
	if got := strings.Count(output.String(), openRetryNotice); got != 1 {
		t.Fatalf("retry notice appeared %d times, want 1; output = %q", got, output.String())
	}
}

const fullRetryNotice = "J-Link 尚未就緒，等待後重試…"

func TestProgramAfterEraseRetryStreamsProgramOutput(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	var output bytes.Buffer
	var seenDuringProgram string
	runner := &eraseRunner{
		erases:    []programStep{openFailure(probeFailure), {}},
		programs:  []programStep{{output: "fake program progress\n"}},
		onProgram: func() { seenDuringProgram = output.String() },
	}

	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "list", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	if !strings.Contains(seenDuringProgram, "fake program progress") {
		t.Fatalf("program output held back as if retrying; output while program ran = %q", seenDuringProgram)
	}
}

func TestProgramAfterEraseRetryStartsItsOwnRetry(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{
		erases:   []programStep{openFailure(probeFailure), {}},
		programs: []programStep{openFailure(probeFailure), {}},
	}

	var output bytes.Buffer
	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "list", "erase", "program", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	if got := strings.Count(output.String(), fullRetryNotice); got != 2 {
		t.Fatalf("retry notice appeared %d times, want 2 (the program failure must start a fresh retry); output = %q", got, output.String())
	}
}

func TestProgramAfterEraseGivesUpReportsErase(t *testing.T) {
	shortenOpenRetry(t, 0, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure)}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if !errors.As(err, new(*erasedError)) || !errors.As(err, new(*probeOpenError)) {
		t.Fatalf("err = %v, want both *erasedError and *probeOpenError", err)
	}
	if !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want it to wrap %v", err, errProgramExit)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "program", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q (no list after the erase)", got, want)
	}
}

func TestProgramCancelDuringProgramAfterEraseReportsErase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{
		programs:  []programStep{{output: "Programming\n", err: errProgramExit}},
		onProgram: cancel,
	}

	err := eraseApp(t, runner).program(ctx, io.Discard, "fw.hex", true)

	if !errors.As(err, new(*erasedError)) {
		t.Fatalf("err = %v, want *erasedError", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestAbortDuringProgramAfterEraseReportsErase(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programs: []programStep{{output: "Programming\n", err: errProgramExit}}}
	application := eraseApp(t, runner)
	runner.onProgram = application.abortOperations

	events := flashEvents(t, application, "wipe")

	assertFlashFailed(t, application, events, "燒錄已被強制中止"+erasedNotice)
}

type cancelOnWrite struct {
	buf    bytes.Buffer
	marker string
	cancel context.CancelFunc
}

func (w *cancelOnWrite) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if strings.Contains(w.buf.String(), w.marker) {
		w.cancel()
	}
	return n, err
}

func TestProgramCancelWhileWaitingToRetryEraseIsNotErased(t *testing.T) {
	shortenOpenRetry(t, time.Hour, 2*time.Second, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{erases: []programStep{openFailure(probeFailure)}}
	output := &cancelOnWrite{marker: fullRetryNotice, cancel: cancel}

	err := eraseApp(t, runner).program(ctx, output, "fw.hex", true)

	if err == nil || errors.As(err, new(*erasedError)) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled without *erasedError: the probe never opened", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestProgramEraseProbeFailureAfterContextEndsReportsErase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{erases: []programStep{openFailure(probeFailure)}, onErase: cancel}

	err := eraseApp(t, runner).program(ctx, io.Discard, "fw.hex", true)

	if !errors.As(err, new(*erasedError)) || !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want *erasedError wrapping %v: an ended context means the erase may have run", err, errProgramExit)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestProgramEraseOpenFailureAfterProgressIsDeliberatelyNotErased(t *testing.T) {
	shortenOpenRetry(t, 0, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{erases: []programStep{{output: "Erasing flash 40%\nError: " + probeFailure + "\n", err: errProgramExit}}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if errors.As(err, new(*erasedError)) || !errors.As(err, new(*probeOpenError)) {
		t.Fatalf("err = %v, want *probeOpenError without *erasedError by the 2026-12-01 decision: open-failure phrases mean the erase never touched the target", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase", "list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

const apProtectOutput = "Error: Failed to attach to target: The Application core access port is currently closed. AP-Protect might be enabled (NotAvailableBecauseProtection)\n"
const readbackOutput = "Error: The operation is unavailable for some of the devices because they have readback protection enabled. These devices might be possible to unlock using the `recover` subcommand.\n"
const readbackMessage = "目標已啟用讀取保護，無法抹除或燒錄：請由工程人員執行 nrfutil device recover 解除後再燒錄（recover 會清除晶片上所有內容）"

func readbackStep() programStep {
	return programStep{output: apProtectOutput + readbackOutput, err: errProgramExit}
}

func resetReadbackStep() programStep {
	return programStep{output: strings.Replace(apProtectOutput, "Error:", "Error: One or more reset tasks failed:", 1), err: errProgramExit}
}

func TestReadbackProtected(t *testing.T) {
	cases := map[string]bool{
		"NotAvailableBecauseProtection":             true,
		"AP-Protect might be enabled":               true,
		"readback protection enabled":               true,
		"NOTAVAILABLEBECAUSEPROTECTION":             true,
		"ap-protect MIGHT BE ENABLED":               true,
		"Readback Protection Enabled":               true,
		apProtectOutput:                             true,
		readbackOutput:                              true,
		"Error: verify failed\n":                    false,
		"Error: " + probeFailure + "\n":             false,
		"Error: No emulator with connection info\n": false,
		protectedOutput:                             false,
	}
	for output, want := range cases {
		if got := readbackProtected([]byte(output)); got != want {
			t.Errorf("readbackProtected(%q) = %v, want %v", output, got, want)
		}
	}
}

func TestProgramRangesReadbackProtected(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{readbackStep(), {}}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false)

	if !errors.As(err, new(*readbackProtectedError)) || errors.As(err, new(*erasedError)) || errors.As(err, new(*protectedRegionError)) {
		t.Fatalf("err = %v, want *readbackProtectedError only", err)
	}
	if err.Error() != readbackMessage || !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v", err)
	}
	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q (no retry)", got, want)
	}
}

func TestProgramEraseReadbackProtectedIsNotErased(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{erases: []programStep{readbackStep(), {}}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if !errors.As(err, new(*readbackProtectedError)) || errors.As(err, new(*erasedError)) {
		t.Fatalf("err = %v, want *readbackProtectedError without *erasedError", err)
	}
	if strings.Contains(err.Error(), "目標已開始整片抹除") {
		t.Fatalf("err = %q, must not claim the erase began", err.Error())
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestProgramReadbackProtectedAfterEraseReportsErase(t *testing.T) {
	runner := &eraseRunner{programs: []programStep{readbackStep()}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if !errors.As(err, new(*erasedError)) || !errors.As(err, new(*readbackProtectedError)) {
		t.Fatalf("err = %v, want both *erasedError and *readbackProtectedError", err)
	}
	if err.Error() != readbackMessage+erasedNotice {
		t.Fatalf("err = %q", err.Error())
	}
}

func TestProgramReadbackProtectedAfterContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{programs: []programStep{readbackStep()}, onProgram: cancel}

	err := eraseApp(t, runner).program(ctx, io.Discard, "fw.hex", false)

	if err == nil || errors.As(err, new(*readbackProtectedError)) {
		t.Fatalf("err = %v, want the raw nrfutil program error", err)
	}
	if !strings.HasPrefix(err.Error(), "nrfutil program:") || !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v", err)
	}
}

func TestFlashReadbackProtectedEvent(t *testing.T) {
	cases := map[string]struct {
		resets, erases, programs []programStep
		projects                 bool
		projectID                string
	}{
		"all reset":        {resets: []programStep{resetReadbackStep()}, projects: true, projectID: "wipe"},
		"all erase":        {erases: []programStep{readbackStep()}, projects: true, projectID: "wipe"},
		"ranges program":   {programs: []programStep{readbackStep()}, projects: true, projectID: "keep"},
		"implicit default": {programs: []programStep{readbackStep()}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			isolateTemp(t)
			runner := &eraseRunner{resets: tc.resets, erases: tc.erases, programs: tc.programs}
			application := newApp("nrfutil", runner.run, true, "ready")
			if tc.projects {
				application = eraseApp(t, runner)
			}

			events := flashEvents(t, application, tc.projectID)

			assertFlashFailed(t, application, events, "燒錄失敗："+readbackMessage)
		})
	}
}

func TestFlashTimeoutDuringEraseReportsErase(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{eraseWait: make(chan struct{}, 1)}
	application := eraseApp(t, runner)
	deadline, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	application.opCtx = deadline

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))
		close(done)
	}()
	waitFor(t, done, "flash handler to return after its deadline")

	if got, want := runner.stages(), []string{"list", "reset", "list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	assertFlashFailed(t, application, decodeEvents(t, recorder.Body.Bytes()), flashTimeoutMessage+erasedNotice)
}

func TestAbortDuringEraseReportsErase(t *testing.T) {
	isolateTemp(t)
	started := make(chan struct{})
	runner := &eraseRunner{eraseWait: started}
	application := eraseApp(t, runner)

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))
		close(done)
	}()
	waitFor(t, started, "erase stage")
	application.abortOperations()
	waitFor(t, done, "flash handler to return after abort")

	assertFlashFailed(t, application, decodeEvents(t, recorder.Body.Bytes()), "燒錄已被強制中止"+erasedNotice)
}

func TestFlashEraseAllResetsBeforeErase(t *testing.T) {
	runner := &eraseRunner{}
	application := eraseApp(t, runner)

	events := flashOK(t, application, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))

	if got, want := runner.deviceSteps(), []string{"reset", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
	if got, want := runner.callsOf("reset"), [][]string{{"device", "reset", "--serial-number", eraseTestSerial}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reset args = %q, want %q", got, want)
	}
	if got, want := runner.callsOf("erase"), [][]string{{"device", "erase", "--all", "--serial-number", eraseTestSerial}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("erase args = %q, want %q", got, want)
	}
	if programs := runner.callsOf("program"); len(programs) != 1 || !containsPair(programs[0], "--serial-number", eraseTestSerial) {
		t.Fatalf("program args = %q", programs)
	}
	if got := countMessage(events, "整片抹除…"); got != 1 {
		t.Fatalf("erase line appeared %d times, want 1: %q", got, flashMessages(events))
	}
	for _, message := range flashMessages(events) {
		if strings.Contains(message, fakeResetOutput) {
			t.Fatalf("successful reset output reached the trace: %q", flashMessages(events))
		}
	}
}

func TestFlashWithoutEraseAllHasNoReset(t *testing.T) {
	cases := map[string]struct {
		projects  bool
		projectID string
	}{
		"ranges":           {projects: true, projectID: "keep"},
		"implicit default": {},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &eraseRunner{}
			application := newApp("nrfutil", runner.run, true, "ready")
			if tc.projects {
				application = eraseApp(t, runner)
			}

			flashOK(t, application, projectFlashRequest(t, tc.projectID, "L", "fw.hex", ":00000001FF\n"))

			if got, want := runner.deviceSteps(), []string{"program"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("device steps = %q, want %q", got, want)
			}
		})
	}
}

func TestProgramResetRetriesWhenProbeCannotBeOpened(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{resets: []programStep{openFailure(probeFailure), openFailure(probeFailure), {}}}

	var output bytes.Buffer
	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.stages(), []string{"list", "reset", "list", "reset", "list", "reset", "list", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	text := output.String()
	if got := strings.Count(text, fullRetryNotice); got != 1 {
		t.Fatalf("retry notice appeared %d times, want 1; output = %q", got, text)
	}
	if got := strings.Count(text, "整片抹除…"); got != 1 || strings.Index(text, "整片抹除…") < strings.Index(text, fullRetryNotice) {
		t.Fatalf("erase line must appear once after the retry notice; output = %q", text)
	}
	if strings.Contains(text, probeFailure) {
		t.Fatalf("held reset output reached the trace; output = %q", text)
	}
}

func TestProgramResetGivesUpWhenProbeNeverOpens(t *testing.T) {
	shortenOpenRetry(t, 100*time.Millisecond, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{resets: []programStep{openFailure(probeFailure)}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if errors.As(err, new(*erasedError)) || !errors.As(err, new(*probeOpenError)) || strings.Contains(err.Error(), erasedNotice) {
		t.Fatalf("err = %v, want *probeOpenError without the erase notice: the erase never started", err)
	}
	if !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want it to wrap %v", err, errProgramExit)
	}
	if erases, programs := runner.callsOf("erase"), runner.callsOf("program"); len(erases) != 0 || len(programs) != 0 {
		t.Fatalf("erase or program ran after the reset gave up: %q", runner.stages())
	}
}

func TestProgramResetFailureStopsBeforeErase(t *testing.T) {
	errFakeReset := errors.New("fake reset failure")
	runner := &eraseRunner{resets: []programStep{{output: "Error: Device error: something\n", err: errFakeReset}}}

	var output bytes.Buffer
	err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true)

	if !errors.As(err, new(*resetFailedError)) || !errors.Is(err, errFakeReset) {
		t.Fatalf("err = %v, want *resetFailedError wrapping the nrfutil reset failure", err)
	}
	if got, want := err.Error(), "nrfutil reset: fake reset failure"+resetFailedNotice; got != want {
		t.Fatalf("err = %q, want %q", got, want)
	}
	if errors.As(err, new(*erasedError)) || strings.Contains(err.Error(), erasedNotice) {
		t.Fatalf("err = %q, must not claim the erase began", err.Error())
	}
	if got, want := runner.deviceSteps(), []string{"reset"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
	if !strings.Contains(output.String(), "Device error: something") {
		t.Fatalf("reset output missing from the trace; output = %q", output.String())
	}
}

func TestFlashResetFailureTellsTheOperatorNothingWasErased(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{resets: []programStep{{output: "Error: Device error: something\n", err: errors.New("fake reset failure")}}}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "wipe")

	if got, want := runner.deviceSteps(), []string{"reset"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
	assertFlashFailed(t, application, events, "燒錄失敗：nrfutil reset: fake reset failure"+resetFailedNotice)
}

func TestProgramResetsAgainWhenTheProbeChanges(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	const other = "000000000456"
	runner := &eraseRunner{
		lists:  []string{eraseTestJLink, eraseTestJLink, strings.ReplaceAll(eraseTestJLink, eraseTestSerial, other)},
		erases: []programStep{openFailure(probeFailure), {}},
	}

	if err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.deviceSteps(), []string{"reset", "erase", "reset", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
	resets := runner.callsOf("reset")
	if got, want := []string{resets[0][3], resets[1][3]}, []string{eraseTestSerial, other}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reset serials = %q, want %q", got, want)
	}
	if got := runner.callsOf("erase")[1][4]; got != other {
		t.Fatalf("second erase serial = %q, want %q", got, other)
	}
}

func TestProgramResetReadbackProtectedIsNotErased(t *testing.T) {
	runner := &eraseRunner{resets: []programStep{resetReadbackStep()}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if !errors.As(err, new(*readbackProtectedError)) || errors.As(err, new(*erasedError)) {
		t.Fatalf("err = %v, want *readbackProtectedError without *erasedError", err)
	}
	if err.Error() != readbackMessage || !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %q", err.Error())
	}
	if got, want := runner.deviceSteps(), []string{"reset"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
}

func TestProgramCancelDuringResetIsNotErased(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{
		resets:  []programStep{{output: "Resetting\n", err: errProgramExit}},
		onReset: cancel,
	}

	err := eraseApp(t, runner).program(ctx, io.Discard, "fw.hex", true)

	if err == nil || errors.As(err, new(*erasedError)) || strings.Contains(err.Error(), erasedNotice) {
		t.Fatalf("err = %v, want a failure without the erase notice: the erase never started", err)
	}
	if !strings.HasPrefix(err.Error(), "nrfutil reset:") {
		t.Fatalf("err = %v", err)
	}
	if got, want := runner.deviceSteps(), []string{"reset"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
}

func TestAbortDuringResetIsNotErased(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{resets: []programStep{{output: "Resetting\n", err: errProgramExit}}}
	application := eraseApp(t, runner)
	runner.onReset = application.abortOperations

	events := flashEvents(t, application, "wipe")

	if got, want := runner.deviceSteps(), []string{"reset"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
	assertFlashFailed(t, application, events, flashAbortedMessage)
}

func TestProgramEraseRetryAfterResetDoesNotResetAgain(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{erases: []programStep{openFailure(probeFailure), {}}}

	var output bytes.Buffer
	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.deviceSteps(), []string{"reset", "erase", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q (one reset only)", got, want)
	}
	text := output.String()
	erasing, retry := strings.Index(text, "整片抹除…"), strings.Index(text, fullRetryNotice)
	if erasing < 0 || retry < erasing || strings.Count(text, fullRetryNotice) != 1 || strings.Count(text, "整片抹除…") != 1 {
		t.Fatalf("want the erase line once, then the retry notice once; output = %q", text)
	}
}

func TestFlashRangesHasNoErase(t *testing.T) {
	runner := &eraseRunner{}
	application := eraseApp(t, runner)

	events := flashOK(t, application, projectFlashRequest(t, "keep", "L", "fw.hex", ":00000001FF\n"))

	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	for _, message := range flashMessages(events) {
		if strings.Contains(message, "抹除") {
			t.Fatalf("unexpected erase event %q", message)
		}
	}
}

func TestFlashDefaultProjectHasNoErase(t *testing.T) {
	runner := &eraseRunner{}
	application := newApp("nrfutil", runner.run, true, "ready")

	flashOK(t, application, projectFlashRequest(t, "", "R", "fw.hex", ":00000001FF\n"))

	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestProgramRangesFailuresAreNotErased(t *testing.T) {
	shortenOpenRetry(t, 50*time.Millisecond, 2*time.Second, 10*time.Millisecond)
	cases := map[string][]programStep{
		"program failure": {{output: "Error: verify failed\n", err: errFakeProgram}},
		"probe give up":   {openFailure(probeFailure)},
	}
	for name, programs := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &eraseRunner{programs: programs}
			err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false)
			if err == nil || errors.As(err, new(*erasedError)) || strings.Contains(err.Error(), erasedNotice) {
				t.Fatalf("err = %v, want a failure without the erase notice", err)
			}
			for _, stage := range runner.stages() {
				if stage == "erase" {
					t.Fatalf("erase ran under ranges: %q", runner.stages())
				}
			}
		})
	}
}

func TestFlashDefaultProjectFailureIsNotErased(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programs: []programStep{{err: errFakeProgram}}}
	application := newApp("nrfutil", runner.run, true, "ready")

	events := flashEvents(t, application, "")

	assertFlashFailed(t, application, events, "燒錄失敗：nrfutil program: fake program failure")
}

func TestProgramProtectedRegionHint(t *testing.T) {
	runner := &eraseRunner{programs: []programStep{{output: protectedOutput, err: errFakeProgram}}}
	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false)
	var protected *protectedRegionError
	if !errors.As(err, &protected) || err.Error() != protectedMessage {
		t.Fatalf("ranges error = %v, want %q", err, protectedMessage)
	}
	if !errors.Is(err, errFakeProgram) {
		t.Fatalf("original error not wrapped: %v", err)
	}

	runner = &eraseRunner{programs: []programStep{{output: protectedOutput, err: errFakeProgram}}}
	err = eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)
	if err == nil || err.Error() != "nrfutil program: fake program failure"+erasedNotice || !errors.Is(err, errFakeProgram) {
		t.Fatalf("all error = %v", err)
	}
	if errors.As(err, new(*protectedRegionError)) {
		t.Fatal("all policy must not convert the error")
	}

	runner = &eraseRunner{programs: []programStep{{output: "Error: something else\n", err: errFakeProgram}}}
	err = eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false)
	if err == nil || err.Error() != "nrfutil program: fake program failure" {
		t.Fatalf("unrelated failure = %v", err)
	}

	runner = &eraseRunner{programs: []programStep{{output: protectedOutput}}}
	if err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false); err != nil {
		t.Fatalf("successful program returned %v", err)
	}
}

func TestProgramProtectedRegionAfterContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{
		programs:  []programStep{{output: protectedOutput, err: errFakeProgram}},
		onProgram: cancel,
	}

	err := eraseApp(t, runner).program(ctx, io.Discard, "fw.hex", false)

	if err == nil || errors.As(err, new(*protectedRegionError)) {
		t.Fatalf("err = %v, want the raw nrfutil program error", err)
	}
	if !strings.HasPrefix(err.Error(), "nrfutil program:") || !errors.Is(err, errFakeProgram) {
		t.Fatalf("err = %v", err)
	}
}

func TestFlashProtectedRegionEvent(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programs: []programStep{{output: "address 0x0 IS IN A PROTECTED region\n", err: errFakeProgram}}}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "keep")

	if indexOfMessage(events, "address 0x0 IS IN A PROTECTED region") < 0 {
		t.Fatalf("program output not streamed: %q", flashMessages(events))
	}
	assertFlashFailed(t, application, events, "燒錄失敗："+protectedMessage)
}

func TestFlashProtectedRegionWithoutProfile(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programs: []programStep{{output: protectedOutput, err: errFakeProgram}}}
	application := newApp("nrfutil", runner.run, true, "ready")

	events := flashEvents(t, application, "")

	assertFlashFailed(t, application, events, "燒錄失敗：目標的開機區受保護，需要整片抹除：請建立專案設定檔並把 erase 設為 all 後重新燒錄")
}

func TestFlashProtectedRegionSoleProjectKeepsProfileHint(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programs: []programStep{{output: protectedOutput, err: errFakeProgram}}}
	application := newApp("nrfutil", runner.run, true, "ready")
	application.setProjects([]project{{id: "only", name: "唯一"}}, nil)

	events := flashEvents(t, application, "")

	assertFlashFailed(t, application, events, "燒錄失敗："+protectedMessage)
}

func TestTailBufferKeepsLastBytes(t *testing.T) {
	var tail tailBuffer
	_, _ = io.WriteString(&tail, "is in a protected")
	_, _ = tail.Write(bytes.Repeat([]byte("x"), programOutputTail))
	if len(tail.buf) != programOutputTail || bytes.Contains(tail.buf, []byte("protected")) {
		t.Fatalf("tail length = %d", len(tail.buf))
	}
}

func TestStateReportsErase(t *testing.T) {
	application := eraseApp(t, &eraseRunner{})
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range state.Projects {
		got[p.ID] = p.Erase
	}
	if want := map[string]string{"keep": "ranges", "wipe": "all"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("erase = %v, want %v", got, want)
	}
	if !strings.Contains(recorder.Body.String(), `"erase":"ranges"`) || !strings.Contains(recorder.Body.String(), `"erase":"all"`) {
		t.Fatalf("state body = %s", recorder.Body.String())
	}

	implicit := newApp("nrfutil", nil, true, "ready").currentSnapshot()
	if len(implicit.Projects) != 1 || implicit.Projects[0].Erase != "ranges" {
		t.Fatalf("implicit projects = %+v", implicit.Projects)
	}
}
