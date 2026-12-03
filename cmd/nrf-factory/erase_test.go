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
const ctrlAPOptions = "chip_erase_mode=ERASE_CTRL_AP,verify=VERIFY_READ,reset=RESET_SYSTEM"
const rangesOptions = "chip_erase_mode=ERASE_RANGES_TOUCHED_BY_FIRMWARE,verify=VERIFY_READ,reset=RESET_SYSTEM"

var errFakeProgram = errors.New("fake program failure")

type eraseRunner struct {
	mu          sync.Mutex
	calls       [][]string
	lists       []string
	listN       int
	programs    []programStep
	programN    int
	programWait chan<- struct{}
	onProgram   func()
	// chip turns on `device read`; without it a read is an unexpected command.
	chip *fakeChip
	// reads[n] answers the n-th read in place of the chip when not nil.
	reads []func(args []string, output io.Writer) error
	readN int
}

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
	case "program":
		if r.programWait != nil {
			r.mu.Unlock()
			r.programWait <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		step = nthStep(r.programs, r.programN, programStep{})
		r.programN++
	case "read":
		if r.chip == nil {
			r.mu.Unlock()
			return errors.New("unexpected command")
		}
		var answer func([]string, io.Writer) error
		if r.readN < len(r.reads) {
			answer = r.reads[r.readN]
		}
		r.readN++
		r.mu.Unlock()
		if answer != nil {
			return answer(args, output)
		}
		return r.chip.read(args, output)
	default:
		r.mu.Unlock()
		return errors.New("unexpected command")
	}
	onProgram := r.onProgram
	chip := r.chip
	r.mu.Unlock()
	_, _ = io.WriteString(output, step.output)
	if onProgram != nil {
		onProgram()
	}
	if step.err == nil && chip != nil {
		chip.program(args)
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

func assertOnlyListAndProgram(t *testing.T, runner *eraseRunner) {
	t.Helper()
	for _, stage := range runner.stages() {
		if stage != "list" && stage != "program" {
			t.Fatalf("stages = %q, want only list and program", runner.stages())
		}
	}
}

func TestFlashEraseAllRunsOneCtrlAPProgram(t *testing.T) {
	runner := &eraseRunner{programs: []programStep{{output: "fake program output\n"}}}
	application := eraseApp(t, runner)

	events := flashOK(t, application, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))

	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	program := runner.callsOf("program")[0]
	if !containsPair(program, "--serial-number", eraseTestSerial) {
		t.Fatalf("program args = %q", program)
	}
	if !containsPair(program, "--options", ctrlAPOptions) {
		t.Fatalf("program options = %q, want %q", program, ctrlAPOptions)
	}

	if events[0].Message != "整片 · L 側：準備燒錄 fw.hex" {
		t.Fatalf("first event = %+v", events[0])
	}
	if got := countMessage(events, "整片抹除…"); got != 1 {
		t.Fatalf("erase line appeared %d times, want 1: %q", got, flashMessages(events))
	}
	jlink := indexOfMessage(events, "J-Link "+eraseTestSerial)
	erasing := indexOfMessage(events, "整片抹除…")
	programOutput := indexOfMessage(events, "fake program output")
	if jlink < 0 || erasing != jlink+1 || programOutput < erasing || events[erasing].Level != "info" {
		t.Fatalf("want the J-Link line, then the erase line, then program output: %q", flashMessages(events))
	}
	if counts := projectCountsOf(*events[len(events)-1].State); counts["wipe"] != [2]int{1, 0} {
		t.Fatalf("counts = %v", counts)
	}
}

func TestProgramEraseAllFailureReportsErase(t *testing.T) {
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
	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestFlashEraseAllFailureReportsErase(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programs: []programStep{{output: "Error: verify failed\n", err: errFakeProgram}}}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "wipe")

	assertFlashFailed(t, application, events, "燒錄失敗：nrfutil program: fake program failure"+erasedNotice)
}

func TestProgramEraseAllRetriesWhenProbeCannotBeOpened(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure), {}}}

	var output bytes.Buffer
	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.stages(), []string{"list", "program", "list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	for _, program := range runner.callsOf("program") {
		if !containsPair(program, "--options", ctrlAPOptions) {
			t.Fatalf("program options = %q, want %q", program, ctrlAPOptions)
		}
	}
	text := output.String()
	if got := strings.Count(text, openRetryNotice); got != 1 {
		t.Fatalf("retry notice appeared %d times, want 1; output = %q", got, text)
	}
	if got := strings.Count(text, "整片抹除…"); got != 1 || strings.Index(text, "整片抹除…") > strings.Index(text, openRetryNotice) {
		t.Fatalf("want the erase line once, before the retry notice; output = %q", text)
	}
}

func TestFlashEraseAllRetryWritesEraseLineOnce(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure), openFailure(probeFailure), {}}}
	application := eraseApp(t, runner)

	events := flashOK(t, application, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))

	if got, want := runner.deviceSteps(), []string{"program", "program", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
	if got := countMessage(events, "整片抹除…"); got != 1 {
		t.Fatalf("erase line appeared %d times, want 1: %q", got, flashMessages(events))
	}
}

func TestProgramEraseAllRelistsEachAttempt(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	const other = "000000000456"
	runner := &eraseRunner{
		lists:    []string{eraseTestJLink, strings.ReplaceAll(eraseTestJLink, eraseTestSerial, other)},
		programs: []programStep{openFailure(probeFailure), {}},
	}

	var output bytes.Buffer
	if err := eraseApp(t, runner).program(context.Background(), &output, "fw.hex", true); err != nil {
		t.Fatalf("program: %v", err)
	}
	if got, want := runner.stages(), []string{"list", "program", "list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	programs := runner.callsOf("program")
	if !containsPair(programs[0], "--serial-number", eraseTestSerial) || !containsPair(programs[1], "--serial-number", other) {
		t.Fatalf("program calls = %q, want serials %s then %s", programs, eraseTestSerial, other)
	}
	if got := strings.Count(output.String(), "整片抹除…"); got != 1 {
		t.Fatalf("erase line appeared %d times, want 1; output = %q", got, output.String())
	}
}

func TestProgramEraseAllGivesUpWhenProbeNeverOpens(t *testing.T) {
	shortenOpenRetry(t, 100*time.Millisecond, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure)}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if errors.As(err, new(*erasedError)) || !errors.As(err, new(*probeOpenError)) || strings.Contains(err.Error(), erasedNotice) {
		t.Fatalf("err = %v, want *probeOpenError without *erasedError: the probe never opened", err)
	}
	if !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want it to wrap %v", err, errProgramExit)
	}
	assertOnlyListAndProgram(t, runner)
}

func TestFlashEraseAllGivesUpIsNotErased(t *testing.T) {
	isolateTemp(t)
	shortenOpenRetry(t, 100*time.Millisecond, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure)}}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "wipe")

	assertFlashFailed(t, application, events, "燒錄失敗：J-Link 無法連線，請確認連接後再試一次")
	if last := events[len(events)-1]; strings.Contains(last.Message, "目標已開始整片抹除") {
		t.Fatalf("last event = %+v, must not claim the erase began", last)
	}
}

func TestProgramCancelDuringEraseAllProgramReportsErase(t *testing.T) {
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
	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestAbortDuringEraseAllProgramReportsErase(t *testing.T) {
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

const fullRetryNotice = "J-Link 尚未就緒，等待後重試…"

func TestProgramCancelWhileWaitingToRetryEraseAllIsNotErased(t *testing.T) {
	shortenOpenRetry(t, 0, 2*time.Second, 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure)}}
	output := &cancelOnWrite{marker: fullRetryNotice, cancel: cancel}

	err := eraseApp(t, runner).program(ctx, output, "fw.hex", true)

	if err == nil || errors.As(err, new(*erasedError)) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled without *erasedError: the probe never opened", err)
	}
	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

type abortOnWrite struct {
	*httptest.ResponseRecorder
	marker string
	abort  func()
	once   sync.Once
}

func (w *abortOnWrite) Write(p []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(p)
	if bytes.Contains(p, []byte(w.marker)) {
		w.once.Do(w.abort)
	}
	return n, err
}

func TestFlashAbortWhileWaitingToRetryEraseAllIsNotErased(t *testing.T) {
	isolateTemp(t)
	shortenOpenRetry(t, 0, 2*time.Second, 5*time.Second)
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure)}}
	application := eraseApp(t, runner)
	recorder := &abortOnWrite{ResponseRecorder: httptest.NewRecorder(), marker: fullRetryNotice, abort: application.abortOperations}

	application.handleFlash(recorder, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))

	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	assertFlashFailed(t, application, decodeEvents(t, recorder.Body.Bytes()), flashAbortedMessage)
}

func TestProgramEraseAllProbeFailureAfterContextEndsReportsErase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &eraseRunner{programs: []programStep{openFailure(probeFailure)}, onProgram: cancel}

	err := eraseApp(t, runner).program(ctx, io.Discard, "fw.hex", true)

	if !errors.As(err, new(*erasedError)) || !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %v, want *erasedError wrapping %v: an ended context means the erase may have run", err, errProgramExit)
	}
	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestProgramEraseAllOpenFailureAfterProgressIsDeliberatelyNotErased(t *testing.T) {
	shortenOpenRetry(t, 0, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{{output: "Erasing flash 40%\nError: " + probeFailure + "\n", err: errProgramExit}}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if errors.As(err, new(*erasedError)) || !errors.As(err, new(*probeOpenError)) {
		t.Fatalf("err = %v, want *probeOpenError without *erasedError: by a deliberate trade-off, an attempt ending with open-failure phrases does not count as having begun the erase", err)
	}
	if got, want := runner.stages(), []string{"list", "program", "list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

const noJLinkListing = `{"type":"info","data":{"devices":[]}}` + "\n"
const twoJLinkListing = `{"type":"info","data":{"devices":[{"serialNumber":"` + eraseTestSerial + `","traits":{"jlink":true}},{"serialNumber":"000000000456","traits":{"jlink":true}}]}}` + "\n"

var errFakeList = errors.New("fake list failure")

func failRelist(application *app, runner *eraseRunner) {
	lists := 0
	application.run = func(ctx context.Context, command string, args []string, output io.Writer) error {
		if args[1] == "list" {
			lists++
			if lists > 1 {
				runner.mu.Lock()
				runner.calls = append(runner.calls, append([]string(nil), args...))
				runner.mu.Unlock()
				return errFakeList
			}
		}
		return runner.run(ctx, command, args, output)
	}
}

func TestProgramEraseAllRelistFailureAfterOpenFailureIsNotErased(t *testing.T) {
	cases := map[string]struct {
		lists      []string
		failList   bool
		wantPrefix string
	}{
		"no J-Link until give up": {lists: []string{eraseTestJLink, noJLinkListing}, wantPrefix: "找不到 J-Link"},
		"two J-Links":             {lists: []string{eraseTestJLink, twoJLinkListing}, wantPrefix: "找到多個 J-Link，請只保留一個：" + eraseTestSerial + ", 000000000456"},
		"list command fails":      {failList: true, wantPrefix: "無法列舉 J-Link"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			shortenOpenRetry(t, 2*time.Second, 100*time.Millisecond, 10*time.Millisecond)
			runner := &eraseRunner{lists: tc.lists, programs: []programStep{openFailure(probeFailure), {}}}
			application := eraseApp(t, runner)
			if tc.failList {
				failRelist(application, runner)
			}

			err := application.program(context.Background(), io.Discard, "fw.hex", true)

			if err == nil || errors.As(err, new(*erasedError)) || strings.Contains(err.Error(), erasedNotice) {
				t.Fatalf("err = %v, want a failure without *erasedError: the only program attempt failed to open the probe", err)
			}
			if !strings.HasPrefix(err.Error(), tc.wantPrefix) {
				t.Fatalf("err = %q, want prefix %q", err.Error(), tc.wantPrefix)
			}
			if got := len(runner.callsOf("program")); got != 1 {
				t.Fatalf("program ran %d times, want 1: %q", got, runner.stages())
			}
			if got, want := runner.deviceSteps(), []string{"program"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("device steps = %q, want %q", got, want)
			}
		})
	}
}

func TestFlashEraseAllNoJLinkAfterOpenFailureIsNotErased(t *testing.T) {
	isolateTemp(t)
	shortenOpenRetry(t, 2*time.Second, 100*time.Millisecond, 10*time.Millisecond)
	runner := &eraseRunner{lists: []string{eraseTestJLink, noJLinkListing}, programs: []programStep{openFailure(probeFailure), {}}}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "wipe")

	assertFlashFailed(t, application, events, "燒錄失敗：找不到 J-Link")
	if last := events[len(events)-1]; strings.Contains(last.Message, erasedNotice) {
		t.Fatalf("last event = %+v, must not carry the erase notice", last)
	}
	if got, want := runner.deviceSteps(), []string{"program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("device steps = %q, want %q", got, want)
	}
}

const apProtectOutput = "Error: Failed to attach to target: The Application core access port is currently closed. AP-Protect might be enabled (NotAvailableBecauseProtection)\n"
const readbackOutput = "Error: The operation is unavailable for some of the devices because they have readback protection enabled. These devices might be possible to unlock using the `recover` subcommand.\n"
const readbackMessage = "目標已啟用讀取保護，無法抹除或燒錄：請由工程人員執行 nrfutil device recover 解除後再燒錄（recover 會清除晶片上所有內容）"

func readbackStep() programStep {
	return programStep{output: apProtectOutput + readbackOutput, err: errProgramExit}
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

func TestProgramEraseAllReadbackProtectedIsNotErased(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	runner := &eraseRunner{programs: []programStep{readbackStep(), {}}}

	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)

	if !errors.As(err, new(*readbackProtectedError)) || errors.As(err, new(*erasedError)) {
		t.Fatalf("err = %v, want *readbackProtectedError without *erasedError", err)
	}
	if err.Error() != readbackMessage || !errors.Is(err, errProgramExit) {
		t.Fatalf("err = %q, must be the readback message without the erase notice", err.Error())
	}
	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q (no retry)", got, want)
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
		projects  bool
		projectID string
	}{
		"all program":      {projects: true, projectID: "wipe"},
		"ranges program":   {projects: true, projectID: "keep"},
		"implicit default": {},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			isolateTemp(t)
			runner := &eraseRunner{programs: []programStep{readbackStep()}}
			application := newApp("nrfutil", runner.run, true, "ready")
			if tc.projects {
				application = eraseApp(t, runner)
			}

			events := flashEvents(t, application, tc.projectID)

			assertFlashFailed(t, application, events, "燒錄失敗："+readbackMessage)
		})
	}
}

func TestFlashTimeoutDuringEraseAllProgramReportsErase(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programWait: make(chan struct{}, 1)}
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

	if got, want := runner.stages(), []string{"list", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	assertFlashFailed(t, application, decodeEvents(t, recorder.Body.Bytes()), flashTimeoutMessage+erasedNotice)
}

func TestAbortWhileEraseAllProgramRunsReportsErase(t *testing.T) {
	isolateTemp(t)
	started := make(chan struct{})
	runner := &eraseRunner{programWait: started}
	application := eraseApp(t, runner)

	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		application.handleFlash(recorder, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))
		close(done)
	}()
	waitFor(t, started, "program stage")
	application.abortOperations()
	waitFor(t, done, "flash handler to return after abort")

	assertFlashFailed(t, application, decodeEvents(t, recorder.Body.Bytes()), "燒錄已被強制中止"+erasedNotice)
}

func TestFlashWithoutEraseAllProgramsTouchedRanges(t *testing.T) {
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

			events := flashOK(t, application, projectFlashRequest(t, tc.projectID, "L", "fw.hex", ":00000001FF\n"))

			if got, want := runner.deviceSteps(), []string{"program"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("device steps = %q, want %q", got, want)
			}
			if program := runner.callsOf("program")[0]; !containsPair(program, "--options", rangesOptions) {
				t.Fatalf("program options = %q, want %q", program, rangesOptions)
			}
			if got := countMessage(events, "整片抹除…"); got != 0 {
				t.Fatalf("erase line appeared %d times, want 0: %q", got, flashMessages(events))
			}
		})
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
			assertOnlyListAndProgram(t, runner)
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
