package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func versionApp(t *testing.T, runner commandRunner) *app {
	t.Helper()
	application := newApp("nrfutil", runner, true, "ready")
	application.setProjects([]project{
		{id: "plain", name: "無規則"},
		{id: "sided", name: "側別", side: []sideRule{textRule}},
		{id: "versioned", name: "版本", version: []*regexp.Regexp{fwverPattern}},
		{id: "both", name: "兩者", side: []sideRule{textRule}, version: []*regexp.Regexp{fwverPattern}},
	}, nil)
	return application
}

func TestStateReportsVersionDetection(t *testing.T) {
	application := versionApp(t, nil)
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]bool{}
	for _, p := range state.Projects {
		got[p.ID] = [2]bool{p.SideDetection, p.VersionDetection}
	}
	want := map[string][2]bool{
		"plain":     {false, false},
		"sided":     {true, false},
		"versioned": {false, true},
		"both":      {true, true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("detection flags = %v, want %v", got, want)
	}
	if !strings.Contains(recorder.Body.String(), `"versionDetection":false`) {
		t.Fatalf("versionDetection false must be present: %s", recorder.Body.String())
	}
}

func TestInspectVersionFields(t *testing.T) {
	handler := versionApp(t, nil).routes()
	detectedL := sideResult{Status: "detected", Side: "L", Message: "韌體判定為 L 側"}
	detectedR := sideResult{Status: "detected", Side: "R", Message: "韌體判定為 R 側"}
	invalidSide := sideResult{Status: "invalid", Message: "韌體不是有效的 Intel HEX"}
	unknownSide := sideResult{Status: "unknown", Message: "韌體內容不符合此專案的側別規則"}
	disabledSide := sideResult{Status: "disabled"}
	cases := []struct {
		name     string
		project  string
		firmware string
		want     inspectResult
	}{
		{"neither", "plain", sideHex("SIDE=L FWVER=1.2.3"), inspectResult{disabledSide, "disabled", ""}},
		{"neither invalid", "plain", "not a hex file", inspectResult{disabledSide, "disabled", ""}},
		{"side only", "sided", sideHex("SIDE=L FWVER=1.2.3"), inspectResult{detectedL, "disabled", ""}},
		{"side only invalid", "sided", "not a hex file", inspectResult{invalidSide, "disabled", ""}},
		{"version only detected", "versioned", sideHex("SIDE=L FWVER=1.2.3"), inspectResult{disabledSide, "detected", "1.2.3"}},
		{"version only unknown", "versioned", sideHex("nothing"), inspectResult{disabledSide, "unknown", ""}},
		{"version only conflict", "versioned", sideHex("FWVER=1.2.3 FWVER=2.0.0"), inspectResult{disabledSide, "conflict", ""}},
		{"version only invalid", "versioned", "FWVER=1.2.3 not a hex file", inspectResult{disabledSide, "invalid", ""}},
		{"both detected", "both", sideHex("SIDE=R FWVER=1.2.3"), inspectResult{detectedR, "detected", "1.2.3"}},
		{"both side unknown", "both", sideHex("FWVER=1.2.3"), inspectResult{unknownSide, "detected", "1.2.3"}},
		{"both version unknown", "both", sideHex("SIDE=L"), inspectResult{detectedL, "unknown", ""}},
		{"both invalid", "both", "not a hex file", inspectResult{invalidSide, "invalid", ""}},
	}
	for _, c := range cases {
		if code, got, body := inspect(t, handler, c.project, c.firmware); code != http.StatusOK || got != c.want {
			t.Errorf("%s: status = %d, result = %+v, want %+v (body %s)", c.name, code, got, c.want, body)
		}
	}
}

func flashMessages(events []apiEvent) []string {
	messages := make([]string, 0, len(events))
	for _, event := range events {
		messages = append(messages, event.Message)
	}
	return messages
}

func TestFlashVersionEvents(t *testing.T) {
	cases := []struct {
		name     string
		project  string
		side     string
		firmware string
		want     []string
	}{
		{"both detected", "both", "R", sideHex("SIDE=R FWVER=1.2.3"), []string{"兩者 · R 側：準備燒錄 fw.hex", "韌體內容判定為 R 側", "韌體版本 1.2.3"}},
		{"both unknown", "both", "L", sideHex("SIDE=L"), []string{"兩者 · L 側：準備燒錄 fw.hex", "韌體內容判定為 L 側", "讀不到韌體版本"}},
		{"version only detected", "versioned", "L", sideHex("FWVER=1.2.3"), []string{"版本 · L 側：準備燒錄 fw.hex", "韌體版本 1.2.3"}},
		{"version only unknown", "versioned", "R", sideHex("nothing"), []string{"版本 · R 側：準備燒錄 fw.hex", "讀不到韌體版本"}},
		{"version only conflict", "versioned", "L", sideHex("FWVER=1.2.3 FWVER=2.0.0"), []string{"版本 · L 側：準備燒錄 fw.hex", "讀不到韌體版本"}},
	}
	for _, c := range cases {
		calls := 0
		var programmed string
		application := versionApp(t, firmwareCapturingRunner(&calls, &programmed))

		events := flashOK(t, application, projectFlashRequest(t, c.project, c.side, "fw.hex", c.firmware))
		got := flashMessages(events)
		if len(got) < len(c.want) || !reflect.DeepEqual(got[:len(c.want)], c.want) {
			t.Errorf("%s: messages = %q, want prefix %q", c.name, got, c.want)
			continue
		}
		for _, event := range events[:len(c.want)] {
			if event.Level != "info" {
				t.Errorf("%s: event %q level = %q", c.name, event.Message, event.Level)
			}
		}
		if programmed != c.firmware {
			t.Errorf("%s: programmed firmware = %q, want %q", c.name, programmed, c.firmware)
		}
		counts := projectCountsOf(*events[len(events)-1].State)
		want := [2]int{1, 0}
		if c.side == "R" {
			want = [2]int{0, 1}
		}
		if counts[c.project] != want {
			t.Errorf("%s: counts = %v", c.name, counts)
		}
	}
}

func TestFlashVersionOnlyIgnoresNonHexContent(t *testing.T) {
	calls := 0
	var programmed string
	application := versionApp(t, firmwareCapturingRunner(&calls, &programmed))
	content := "FWVER=1.2.3, not a hex file"

	events := flashOK(t, application, projectFlashRequest(t, "versioned", "L", "fw.hex", content))
	for _, event := range events {
		if strings.Contains(event.Message, "韌體版本") || strings.Contains(event.Message, "判定") {
			t.Fatalf("unexpected detection event: %+v", event)
		}
	}
	if programmed != content {
		t.Fatalf("programmed firmware = %q, want %q", programmed, content)
	}
	if got := projectCountsOf(*events[len(events)-1].State)["versioned"]; got != [2]int{1, 0} {
		t.Fatalf("counts = %v", got)
	}
}

func TestFlashContinuesWhenVersionTimesOut(t *testing.T) {
	stallVersionDetector(t, 10*time.Millisecond)
	for _, c := range []struct {
		project string
		want    []string
	}{
		{"versioned", []string{"版本 · L 側：準備燒錄 fw.hex", "讀不到韌體版本"}},
		{"both", []string{"兩者 · L 側：準備燒錄 fw.hex", "韌體內容判定為 L 側", "讀不到韌體版本"}},
	} {
		calls := 0
		var programmed string
		application := versionApp(t, firmwareCapturingRunner(&calls, &programmed))
		firmware := sideHex("SIDE=L FWVER=1.2.3")

		events := flashOK(t, application, projectFlashRequest(t, c.project, "L", "fw.hex", firmware))
		got := flashMessages(events)
		if len(got) < len(c.want) || !reflect.DeepEqual(got[:len(c.want)], c.want) {
			t.Errorf("%s: messages = %q, want prefix %q", c.project, got, c.want)
		}
		if calls == 0 || programmed != firmware {
			t.Errorf("%s: runner calls = %d, programmed = %q", c.project, calls, programmed)
		}
	}
}

func TestRejectedVersionCaptureNeverReachesOutput(t *testing.T) {
	for _, captured := range []string{"1.2\x013", strings.Repeat("9", versionMaxLength+1)} {
		calls := 0
		var programmed string
		application := newApp("nrfutil", firmwareCapturingRunner(&calls, &programmed), true, "ready")
		application.setProjects([]project{{id: "loose", name: "寬鬆", version: []*regexp.Regexp{loosePattern}}}, nil)
		firmware := sideHex("FWVER=" + captured + ";")

		code, result, body := inspect(t, application.routes(), "loose", firmware)
		if code != http.StatusOK || result.VersionStatus != versionStatusUnknown || result.Version != "" {
			t.Errorf("%q: inspect status = %d, result = %+v", captured, code, result)
		}
		if strings.Contains(body, "1.2") || strings.Contains(body, captured) {
			t.Errorf("%q: inspect body leaks the capture: %s", captured, body)
		}

		events := flashOK(t, application, projectFlashRequest(t, "loose", "R", "fw.hex", firmware))
		for _, message := range flashMessages(events) {
			if strings.Contains(message, captured) {
				t.Errorf("%q: flash event leaks the capture: %q", captured, message)
			}
		}
		if !reflect.DeepEqual(flashMessages(events)[:2], []string{"寬鬆 · R 側：準備燒錄 fw.hex", "讀不到韌體版本"}) {
			t.Errorf("%q: events = %q", captured, flashMessages(events))
		}
	}
}

func TestFlashBothKeepsSideRejection(t *testing.T) {
	cases := []struct {
		name     string
		side     string
		firmware string
		message  string
	}{
		{"mismatch", "L", sideHex("SIDE=R FWVER=1.2.3"), "韌體內容判定為 R 側，與選擇的 L 側不符"},
		{"side unknown", "L", sideHex("FWVER=1.2.3"), "韌體內容不符合此專案的側別規則"},
		{"invalid", "L", "SIDE=L FWVER=1.2.3 not a hex file", "韌體不是有效的 Intel HEX"},
	}
	for _, c := range cases {
		isolateTemp(t)
		calls := 0
		application := versionApp(t, fakeFlashRunner(&calls))

		recorder := httptest.NewRecorder()
		application.handleFlash(recorder, projectFlashRequest(t, "both", c.side, "fw.hex", c.firmware))
		var body map[string]string
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: body %q: %v", c.name, recorder.Body.String(), err)
		}
		if recorder.Code != http.StatusBadRequest || body["error"] != c.message {
			t.Errorf("%s: status = %d, error = %q, want %q", c.name, recorder.Code, body["error"], c.message)
		}
		if calls != 0 {
			t.Errorf("%s: runner called %d times", c.name, calls)
		}
	}
}
