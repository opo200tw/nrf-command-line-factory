package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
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

func TestFlashVersionOnlyNonHexReportsUnknownVersion(t *testing.T) {
	calls := 0
	var programmed string
	application := versionApp(t, firmwareCapturingRunner(&calls, &programmed))
	content := "FWVER=1.2.3, not a hex file"

	events := flashOK(t, application, projectFlashRequest(t, "versioned", "L", "fw.hex", content))
	want := []string{"版本 · L 側：準備燒錄 fw.hex", "讀不到韌體版本"}
	if got := flashMessages(events); len(got) < len(want) || !reflect.DeepEqual(got[:len(want)], want) {
		t.Fatalf("messages = %q, want prefix %q", got, want)
	}
	for _, event := range events {
		if strings.Contains(event.Message, "判定") || strings.Contains(event.Message, "1.2.3") {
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

const versionTimeoutMessage = "韌體版本判定逾時（樣式過慢），不影響燒錄"

func TestFlashContinuesWhenVersionTimesOut(t *testing.T) {
	detectorCalls := stallVersionDetector(t, 10*time.Millisecond)
	for _, c := range []struct {
		project string
		want    []string
	}{
		{"versioned", []string{"版本 · L 側：準備燒錄 fw.hex", versionTimeoutMessage}},
		{"both", []string{"兩者 · L 側：準備燒錄 fw.hex", "韌體內容判定為 L 側", versionTimeoutMessage}},
	} {
		calls := 0
		var programmed string
		application := versionApp(t, firmwareCapturingRunner(&calls, &programmed))
		firmware := sideHex("SIDE=L FWVER=1.2.3")
		before := detectorCalls.Load()

		for round := 1; round <= 2; round++ {
			programmed = ""
			events := flashOK(t, application, projectFlashRequest(t, c.project, "L", "fw.hex", firmware))
			got := flashMessages(events)
			if len(got) < len(c.want) || !reflect.DeepEqual(got[:len(c.want)], c.want) {
				t.Errorf("%s round %d: messages = %q, want prefix %q", c.project, round, got, c.want)
			}
			if programmed != firmware {
				t.Errorf("%s round %d: programmed = %q", c.project, round, programmed)
			}
			if counts := projectCountsOf(*events[len(events)-1].State)[c.project]; counts != [2]int{round, 0} {
				t.Errorf("%s round %d: counts = %v", c.project, round, counts)
			}
		}
		if got := detectorCalls.Load() - before; got != 1 {
			t.Errorf("%s: detector calls = %d, want 1 (the breaker skips the second flash)", c.project, got)
		}
	}
}

// stallLoosePattern stalls only matches that use loosePattern, so one project
// can time out while another still detects its version.
func stallLoosePattern(t *testing.T) *atomic.Int32 {
	t.Helper()
	release := make(chan struct{})
	calls := new(atomic.Int32)
	oldDetector, oldTimeout := versionDetector, versionDetectTimeout
	versionDetector = func(img *hexImage, patterns []*regexp.Regexp, abort *atomic.Bool) (string, string) {
		if patterns[0] != loosePattern {
			return detectVersion(img, patterns, abort)
		}
		calls.Add(1)
		<-release
		return versionStatusDetected, "9.9.9"
	}
	versionDetectTimeout = 10 * time.Millisecond
	t.Cleanup(func() {
		close(release)
		waitVersionSlotsIdle()
		versionDetector, versionDetectTimeout = oldDetector, oldTimeout
	})
	return calls
}

func TestInspectVersionTimeoutTripsProjectBreaker(t *testing.T) {
	stalls := stallLoosePattern(t)
	application := newApp("nrfutil", nil, true, "ready")
	application.setProjects([]project{
		{id: "slow", name: "慢專案", version: []*regexp.Regexp{loosePattern}},
		{id: "fast", name: "快專案", version: []*regexp.Regexp{fwverPattern}},
	}, nil)
	handler := application.routes()
	firmware := sideHex("FWVER=1.2.3;")
	timeout := inspectResult{sideResult{Status: sideStatusDisabled}, versionStatusTimeout, ""}

	if code, got, body := inspect(t, handler, "slow", firmware); code != http.StatusOK || got != timeout {
		t.Fatalf("first: status = %d, result = %+v (body %s)", code, got, body)
	}
	versionDetectTimeout = time.Hour
	if code, got, body := inspect(t, handler, "slow", firmware); code != http.StatusOK || got != timeout {
		t.Fatalf("second: status = %d, result = %+v (body %s)", code, got, body)
	}
	if stalls.Load() != 1 {
		t.Fatalf("slow matches = %d, want 1", stalls.Load())
	}

	detected := inspectResult{sideResult{Status: sideStatusDisabled}, versionStatusDetected, "1.2.3"}
	if code, got, body := inspect(t, handler, "fast", firmware); code != http.StatusOK || got != detected {
		t.Fatalf("other project: status = %d, result = %+v (body %s)", code, got, body)
	}
}

func TestInspectVersionBusyDoesNotTripBreaker(t *testing.T) {
	handler := versionApp(t, nil).routes()
	firmware := sideHex("FWVER=1.2.3")
	for i := 0; i < cap(versionSlots); i++ {
		versionSlots <- struct{}{}
	}
	code, got, body := inspect(t, handler, "versioned", firmware)
	for i := 0; i < cap(versionSlots); i++ {
		<-versionSlots
	}
	if want := (inspectResult{sideResult{Status: sideStatusDisabled}, versionStatusUnknown, ""}); code != http.StatusOK || got != want {
		t.Fatalf("busy: status = %d, result = %+v (body %s)", code, got, body)
	}
	code, got, body = inspect(t, handler, "versioned", firmware)
	if want := (inspectResult{sideResult{Status: sideStatusDisabled}, versionStatusDetected, "1.2.3"}); code != http.StatusOK || got != want {
		t.Fatalf("after busy: status = %d, result = %+v (body %s)", code, got, body)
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
