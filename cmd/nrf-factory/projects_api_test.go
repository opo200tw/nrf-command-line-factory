package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
)

// fakeFlashRunner answers nrfutil list with one J-Link and accepts program.
func fakeFlashRunner(calls *int) commandRunner {
	return func(_ context.Context, _ string, args []string, output io.Writer) error {
		*calls++
		switch args[1] {
		case "list":
			_, _ = io.WriteString(output, oneJLink)
			return nil
		case "program":
			return nil
		default:
			return errors.New("unexpected command")
		}
	}
}

// projectFlashRequest is flashRequest with an optional project field.
func projectFlashRequest(t *testing.T, projectID, side, filename, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if projectID != "" {
		if err := writer.WriteField("project", projectID); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.WriteField("side", side); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("firmware", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/flash", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func twoProjectApp(t *testing.T, calls *int) *app {
	t.Helper()
	application := newApp("nrfutil", fakeFlashRunner(calls), true, "ready")
	application.setProjects([]project{
		{id: "demo-a", name: "示範 A"},
		{id: "demo-b", name: "示範 B"},
	}, nil)
	return application
}

func flashOK(t *testing.T, application *app, request *http.Request) []apiEvent {
	t.Helper()
	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	events := decodeEvents(t, recorder.Body.Bytes())
	if last := events[len(events)-1]; !last.Success || last.State == nil {
		t.Fatalf("last event = %+v", last)
	}
	return events
}

func projectCountsOf(state snapshot) map[string][2]int {
	counts := map[string][2]int{}
	for _, p := range state.Projects {
		counts[p.ID] = [2]int{p.LeftCount, p.RightCount}
	}
	return counts
}

func TestFlashCountsPerProject(t *testing.T) {
	calls := 0
	application := twoProjectApp(t, &calls)

	flashOK(t, application, projectFlashRequest(t, "demo-b", "R", "fw.hex", ":00000001FF\n"))
	events := flashOK(t, application, projectFlashRequest(t, "demo-a", "L", "fw.hex", ":00000001FF\n"))
	state := *events[len(events)-1].State

	want := map[string][2]int{"demo-a": {1, 0}, "demo-b": {0, 1}}
	if got := projectCountsOf(state); !reflect.DeepEqual(got, want) {
		t.Fatalf("project counts = %v, want %v", got, want)
	}
	if state.LeftCount != 1 || state.RightCount != 1 {
		t.Fatalf("totals = %d/%d, want 1/1", state.LeftCount, state.RightCount)
	}
}

func TestFlashUnknownProjectRejected(t *testing.T) {
	tempDir := isolateTemp(t)
	calls := 0
	application := twoProjectApp(t, &calls)

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, projectFlashRequest(t, "missing", "L", "fw.hex", ":00000001FF\n"))

	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "未知的專案") {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if calls != 0 {
		t.Fatalf("runner called %d times", calls)
	}
	if application.isBusy() {
		t.Fatal("busy left set")
	}
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "nrf-factory-") {
			t.Fatalf("temporary firmware created: %s", entry.Name())
		}
	}
}

func resetRequest(t *testing.T, application *app, form url.Values) (int, snapshot) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/reset", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	application.handleReset(recorder, request)
	var state snapshot
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
	}
	return recorder.Code, state
}

func TestResetPerProject(t *testing.T) {
	calls := 0
	application := twoProjectApp(t, &calls)
	for _, id := range []string{"demo-a", "demo-b"} {
		gen, ok := application.beginFlash()
		if !ok {
			t.Fatal("could not start flash")
		}
		application.finishProjectFlash(gen, id, "L", true)
	}

	code, state := resetRequest(t, application, url.Values{"project": {"demo-b"}})
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if want := map[string][2]int{"demo-a": {1, 0}, "demo-b": {0, 0}}; !reflect.DeepEqual(projectCountsOf(state), want) {
		t.Fatalf("after project reset = %v, want %v", projectCountsOf(state), want)
	}
	if state.LeftCount != 1 {
		t.Fatalf("total left = %d, want 1", state.LeftCount)
	}

	if code, _ := resetRequest(t, application, url.Values{"project": {"missing"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown project status = %d, want 400", code)
	}

	// The project may also come from the query string.
	request := httptest.NewRequest(http.MethodPost, "/api/reset?project=demo-a", nil)
	recorder := httptest.NewRecorder()
	application.handleReset(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"leftCount":0,"rightCount":0,"projects"`) {
		t.Fatalf("query reset: status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	gen, ok := application.beginFlash()
	if !ok {
		t.Fatal("could not start flash")
	}
	application.finishProjectFlash(gen, "demo-a", "R", true)
	application.finishProjectFlash(gen, "demo-b", "R", true)
	code, state = resetRequest(t, application, url.Values{})
	if code != http.StatusOK || state.LeftCount != 0 || state.RightCount != 0 {
		t.Fatalf("reset all: status = %d, state = %+v", code, state)
	}
	for _, p := range state.Projects {
		if p.LeftCount != 0 || p.RightCount != 0 {
			t.Fatalf("project %s not cleared: %+v", p.ID, p)
		}
	}
}

func TestFlashProjectFieldAfterFirmware(t *testing.T) {
	calls := 0
	application := twoProjectApp(t, &calls)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("side", "R"); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("firmware", "fw.hex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, ":00000001FF\n"); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("project", "demo-b"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/flash", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())

	events := flashOK(t, application, request)
	want := map[string][2]int{"demo-a": {0, 0}, "demo-b": {0, 1}}
	if got := projectCountsOf(*events[len(events)-1].State); !reflect.DeepEqual(got, want) {
		t.Fatalf("project counts = %v, want %v", got, want)
	}
}

// countedTwoProjectApp is twoProjectApp with one L success on each project.
func countedTwoProjectApp(t *testing.T) *app {
	t.Helper()
	calls := 0
	application := twoProjectApp(t, &calls)
	for _, id := range []string{"demo-a", "demo-b"} {
		gen, ok := application.beginFlash()
		if !ok {
			t.Fatal("could not start flash")
		}
		application.finishProjectFlash(gen, id, "L", true)
	}
	return application
}

func TestResetMultipartProject(t *testing.T) {
	application := countedTwoProjectApp(t)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("project", "demo-b"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/reset", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	application.handleReset(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	want := map[string][2]int{"demo-a": {1, 0}, "demo-b": {0, 0}}
	if got := projectCountsOf(application.currentSnapshot()); !reflect.DeepEqual(got, want) {
		t.Fatalf("project counts = %v, want %v", got, want)
	}
}

func TestResetMalformedMultipartRejected(t *testing.T) {
	application := countedTwoProjectApp(t)

	request := httptest.NewRequest(http.MethodPost, "/api/reset", strings.NewReader("this is not a multipart body"))
	request.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
	recorder := httptest.NewRecorder()
	application.handleReset(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "請求格式錯誤") {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	want := map[string][2]int{"demo-a": {1, 0}, "demo-b": {1, 0}}
	if got := projectCountsOf(application.currentSnapshot()); !reflect.DeepEqual(got, want) {
		t.Fatalf("project counts = %v, want %v", got, want)
	}
}

func TestResetWithoutBodyClearsAll(t *testing.T) {
	application := countedTwoProjectApp(t)

	request := httptest.NewRequest(http.MethodPost, "/api/reset", nil)
	request.Header.Del("Content-Type")
	recorder := httptest.NewRecorder()
	application.handleReset(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	want := map[string][2]int{"demo-a": {0, 0}, "demo-b": {0, 0}}
	if got := projectCountsOf(application.currentSnapshot()); !reflect.DeepEqual(got, want) {
		t.Fatalf("project counts = %v, want %v", got, want)
	}
}

func TestResetBusyUnknownProjectConflict(t *testing.T) {
	application := countedTwoProjectApp(t)
	gen, ok := application.beginFlash()
	if !ok {
		t.Fatal("could not start flash")
	}
	defer application.clearBusy(gen)

	if code, _ := resetRequest(t, application, url.Values{"project": {"missing"}}); code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", code)
	}
}

func TestDefaultProjectWithoutProfiles(t *testing.T) {
	calls := 0
	application := newApp("nrfutil", fakeFlashRunner(&calls), true, "ready")
	application.setProjects(nil, nil)

	events := flashOK(t, application, projectFlashRequest(t, "", "R", "fw.hex", ":00000001FF\n"))
	state := *events[len(events)-1].State
	want := []projectState{{ID: "", Name: "", LeftCount: 0, RightCount: 1, Erase: "ranges"}}
	if !reflect.DeepEqual(state.Projects, want) {
		t.Fatalf("projects = %+v, want %+v", state.Projects, want)
	}
	if state.RightCount != 1 || state.LeftCount != 0 || state.ProjectWarnings != nil {
		t.Fatalf("state = %+v", state)
	}

	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	body := recorder.Body.String()
	if !strings.Contains(body, `"projects":[{"id":"","name":"","leftCount":0,"rightCount":1,"sideDetection":false,"versionDetection":false,"erase":"ranges"}]`) {
		t.Fatalf("state body = %s", body)
	}
	if strings.Contains(body, "projectWarnings") {
		t.Fatalf("projectWarnings must be omitted when empty: %s", body)
	}
}

func TestProjectWarningsInSnapshot(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	application.setProjects(nil, []string{"專案 demo-x：name 必須是 1 到 40 個字元"})
	state := application.currentSnapshot()
	if len(state.Projects) != 1 || state.Projects[0].ID != "" {
		t.Fatalf("projects = %+v", state.Projects)
	}
	if !reflect.DeepEqual(state.ProjectWarnings, []string{"專案 demo-x：name 必須是 1 到 40 個字元"}) {
		t.Fatalf("warnings = %q", state.ProjectWarnings)
	}
}

func TestFlashFirstEventNamesProject(t *testing.T) {
	calls := 0
	named := twoProjectApp(t, &calls)
	events := flashOK(t, named, projectFlashRequest(t, "demo-b", "L", "fw.hex", ":00000001FF\n"))
	if got, want := events[0].Message, "示範 B · L 側：準備燒錄 fw.hex"; got != want {
		t.Fatalf("named first event = %q, want %q", got, want)
	}

	unnamed := newApp("nrfutil", fakeFlashRunner(&calls), true, "ready")
	events = flashOK(t, unnamed, projectFlashRequest(t, "", "L", "fw.hex", ":00000001FF\n"))
	if got, want := events[0].Message, "L 側：準備燒錄 fw.hex"; got != want {
		t.Fatalf("unnamed first event = %q, want %q", got, want)
	}
}
