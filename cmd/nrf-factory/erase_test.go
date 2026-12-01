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
	"testing"
)

const eraseTestSerial = "000000000123"
const eraseTestJLink = `{"type":"info","data":{"devices":[{"serialNumber":"` + eraseTestSerial + `","traits":{"jlink":true}}]}}` + "\n"
const protectedMessage = "目標的開機區受保護，需要整片抹除：請在專案設定檔把 erase 設為 all 後重新燒錄"

var errFakeProgram = errors.New("fake program failure")

type eraseRunner struct {
	calls         [][]string
	eraseErr      error
	programOutput string
	programErr    error
}

func (r *eraseRunner) run(_ context.Context, _ string, args []string, output io.Writer) error {
	r.calls = append(r.calls, append([]string(nil), args...))
	switch args[1] {
	case "list":
		_, _ = io.WriteString(output, eraseTestJLink)
		return nil
	case "erase":
		_, _ = io.WriteString(output, "fake erase output\n")
		return r.eraseErr
	case "program":
		_, _ = io.WriteString(output, r.programOutput)
		return r.programErr
	default:
		return errors.New("unexpected command")
	}
}

func (r *eraseRunner) stages() []string {
	stages := make([]string, 0, len(r.calls))
	for _, call := range r.calls {
		stages = append(stages, call[1])
	}
	return stages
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

func TestFlashEraseAllRunsEraseBeforeProgram(t *testing.T) {
	runner := &eraseRunner{}
	application := eraseApp(t, runner)

	events := flashOK(t, application, projectFlashRequest(t, "wipe", "L", "fw.hex", ":00000001FF\n"))

	if got, want := runner.stages(), []string{"list", "erase", "program"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	if got, want := runner.calls[1], []string{"device", "erase", "--all", "--serial-number", eraseTestSerial}; !reflect.DeepEqual(got, want) {
		t.Fatalf("erase args = %q, want %q", got, want)
	}
	program := runner.calls[2]
	if !containsPair(program, "--serial-number", eraseTestSerial) {
		t.Fatalf("program args = %q", program)
	}
	if !containsPair(program, "--options", "chip_erase_mode=ERASE_RANGES_TOUCHED_BY_FIRMWARE,verify=VERIFY_READ,reset=RESET_SYSTEM") {
		t.Fatalf("program options changed: %q", program)
	}

	if events[0].Message != "整片 · L 側：準備燒錄 fw.hex" {
		t.Fatalf("first event = %+v", events[0])
	}
	notice := indexOfMessage(events, "此專案燒錄前會整片抹除")
	if notice != 1 || events[notice].Level != "info" {
		t.Fatalf("notice index = %d, events = %q", notice, flashMessages(events))
	}
	erasing := indexOfMessage(events, "整片抹除…")
	eraseOutput := indexOfMessage(events, "fake erase output")
	if erasing < 0 || eraseOutput < 0 || !(notice < erasing && erasing < eraseOutput) || events[erasing].Level != "info" {
		t.Fatalf("events = %q", flashMessages(events))
	}
	if counts := projectCountsOf(*events[len(events)-1].State); counts["wipe"] != [2]int{1, 0} {
		t.Fatalf("counts = %v", counts)
	}
}

func TestFlashEraseFailureStopsBeforeProgram(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{eraseErr: errors.New("fake erase failure")}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "wipe")

	if got, want := runner.stages(), []string{"list", "erase"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
	last := events[len(events)-1]
	if last.Level != "error" || !last.Done || last.Success || last.Message != "燒錄失敗：nrfutil erase: fake erase failure" {
		t.Fatalf("last event = %+v", last)
	}
	if last.State == nil || last.State.LeftCount != 0 || last.State.RightCount != 0 {
		t.Fatalf("state = %+v", last.State)
	}
	if application.isBusy() {
		t.Fatal("busy left set")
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

func TestProgramProtectedRegionHint(t *testing.T) {
	output := "Programming\nError: address 0x00000000 is in a Protected RRAMC region\n"

	runner := &eraseRunner{programOutput: output, programErr: errFakeProgram}
	err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false)
	if err == nil || err.Error() != protectedMessage {
		t.Fatalf("ranges error = %v, want %q", err, protectedMessage)
	}
	if !errors.Is(err, errFakeProgram) {
		t.Fatalf("original error not wrapped: %v", err)
	}

	runner = &eraseRunner{programOutput: output, programErr: errFakeProgram}
	err = eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", true)
	if err == nil || err.Error() != "nrfutil program: fake program failure" || !errors.Is(err, errFakeProgram) {
		t.Fatalf("all error = %v", err)
	}
	var protected protectedRegionError
	if errors.As(err, &protected) {
		t.Fatal("all policy must not convert the error")
	}

	runner = &eraseRunner{programOutput: "Error: something else\n", programErr: errFakeProgram}
	err = eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false)
	if err == nil || err.Error() != "nrfutil program: fake program failure" {
		t.Fatalf("unrelated failure = %v", err)
	}

	runner = &eraseRunner{programOutput: output}
	if err := eraseApp(t, runner).program(context.Background(), io.Discard, "fw.hex", false); err != nil {
		t.Fatalf("successful program returned %v", err)
	}
}

func TestFlashProtectedRegionEvent(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{programOutput: "address 0x0 IS IN A PROTECTED region\n", programErr: errFakeProgram}
	application := eraseApp(t, runner)

	events := flashEvents(t, application, "keep")

	last := events[len(events)-1]
	if last.Level != "error" || last.Message != "燒錄失敗："+protectedMessage {
		t.Fatalf("last event = %+v", last)
	}
	if indexOfMessage(events, "address 0x0 IS IN A PROTECTED region") < 0 {
		t.Fatalf("program output not streamed: %q", flashMessages(events))
	}
	if application.isBusy() {
		t.Fatal("busy left set")
	}
}

func TestTailBufferKeepsLastBytes(t *testing.T) {
	var tail tailBuffer
	_, _ = io.WriteString(&tail, "is in a protected")
	_, _ = tail.Write(bytes.Repeat([]byte("x"), tailBufferLimit))
	if got := tail.String(); len(got) != tailBufferLimit || strings.Contains(got, "protected") {
		t.Fatalf("tail length = %d", len(got))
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
