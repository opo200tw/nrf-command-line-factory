package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadProfileApp(t *testing.T, profiles map[string]string, runner *eraseRunner) (*app, string) {
	t.Helper()
	root := t.TempDir()
	for id, content := range profiles {
		writeProject(t, root, id, content)
	}
	projects, warnings := loadProjects(root)
	if len(warnings) != 0 || len(projects) != len(profiles) {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
	application := newApp("nrfutil", runner.run, true, "ready")
	application.setProjects(projects, warnings)
	state := t.TempDir()
	application.attachSerials(state, nil, io.Discard)
	t.Cleanup(func() {
		if application.serials != nil && application.serials.store != nil {
			_ = application.serials.store.close()
		}
	})
	return application, state
}

func stateProjects(t *testing.T, handler http.Handler) []map[string]json.RawMessage {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:17832/api/state", nil)
	request.Host = "127.0.0.1:17832"
	request.Header.Set(sessionTokenHeader, "token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var state struct {
		Projects []map[string]json.RawMessage `json:"projects"`
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("state = %d %s", recorder.Code, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	return state.Projects
}

func TestIdentityProfileEndToEnd(t *testing.T) {
	isolateTemp(t)
	example, err := os.ReadFile(filepath.Join("..", "..", "examples", "project.identity.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	runner := &eraseRunner{}
	application, state := loadProfileApp(t, map[string]string{
		identityTestID: string(example),
		"plain":        `{"schema":1,"name":"無規則"}`,
	}, runner)
	spec := application.projects[0].identity
	if spec == nil {
		t.Fatalf("project %s loaded without identity", identityTestID)
	}
	chip := &fakeChip{address: spec.address, mem: bytes.Repeat([]byte{0xFF}, len(spec.template))}
	runner.chip = chip
	log := &strings.Builder{}
	application.runLog = log
	e := &identityEnv{t: t, app: application, runner: runner, chip: chip, spec: spec, state: state, log: log}
	handler := serverHandler(application, "127.0.0.1:17832", "token")

	if _, err := os.Stat(filepath.Join(state, serialsDirName, serialLockName)); err != nil {
		t.Fatalf("serials lock: %v", err)
	}
	projects := stateProjects(t, handler)
	var summary serialSummary
	if err := json.Unmarshal(projects[0]["serials"], &summary); err != nil || summary.Ready || summary.Start != nil || summary.Limit != 1<<24-1 {
		t.Fatalf("serials before start = %s, %v", projects[0]["serials"], err)
	}
	if _, ok := projects[1]["serials"]; ok {
		t.Errorf("plain project state has serials: %s", projects[1]["serials"])
	}

	if code, body := setStartConfirmed(t, handler, "1021"); code != http.StatusOK {
		t.Fatalf("serial-start = %d %s", code, body)
	}
	if err := json.Unmarshal(stateProjects(t, handler)[0]["serials"], &summary); err != nil || !summary.Ready || *summary.Start != 1021 || *summary.NextL != 1021 || *summary.NextR != 1021 {
		t.Fatalf("serials after start = %+v, %v", summary, err)
	}

	for _, side := range []string{"L", "R"} {
		recorder := httptest.NewRecorder()
		firmware := identityShared(side)
		application.routes().ServeHTTP(recorder, inspectRequest(t, identityTestID, &firmware))
		var got inspectResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil || recorder.Code != http.StatusOK || got.IdentityStatus != identityStatusShared || got.Side != side {
			t.Fatalf("inspect %s = %d %s", side, recorder.Code, recorder.Body.String())
		}
	}

	last, _ := e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 1021" {
		t.Fatalf("L = %+v", last)
	}
	if !bytes.Equal(chip.bytes(), e.record(1021, "L")) {
		t.Errorf("chip after L = %x", chip.bytes())
	}
	chip.set(bytes.Repeat([]byte{0xFF}, len(spec.template)))
	last, _ = e.flashDone("R")
	if !last.Success || last.Message != "R 側燒錄成功，流水號 1021" {
		t.Fatalf("R = %+v", last)
	}
	if !bytes.Equal(chip.bytes(), e.record(1021, "R")) {
		t.Errorf("chip after R = %x", chip.bytes())
	}
	if got := runner.stages(); !slices.Equal(got, []string{"list", "read", "list", "program", "read", "list", "read", "list", "program", "read"}) {
		t.Errorf("stages = %q", got)
	}
	if l := e.diskLedger(); !l.doneOn(1021, "L") || !l.doneOn(1021, "R") || len(l.Pending) != 0 {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}
	if left, right := e.counts(); left != 1 || right != 1 {
		t.Errorf("counts = %d, %d", left, right)
	}

	got := pairingGet(t, handler, "?project="+identityTestID+"&from=1021&to=1021")
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"summary":{"paired":1,"onlyL":0,"onlyR":0,"missing":0,"void":0,"unfinished":0}`) {
		t.Errorf("pairing = %d %s", got.Code, got.Body.String())
	}
}

func TestProjectWithoutIdentityKeepsBehavior(t *testing.T) {
	isolateTemp(t)
	runner := &eraseRunner{}
	application, state := loadProfileApp(t, map[string]string{
		"plain": `{"schema":1,"name":"無規則","identity":null}`,
		"sided": `{"schema":1,"name":"有規則","side":{"rules":[{"type":"text","left":"SIDE=L","right":"SIDE=R"}]}}`,
	}, runner)
	for _, p := range application.projects {
		if p.identity != nil {
			t.Fatalf("project %s has identity", p.id)
		}
	}
	if application.serials != nil {
		t.Errorf("serial book attached without identity projects")
	}
	if _, err := os.Stat(filepath.Join(state, serialsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("serials dir: %v", err)
	}
	handler := serverHandler(application, "127.0.0.1:17832", "token")
	for _, p := range stateProjects(t, handler) {
		if _, ok := p["serials"]; ok {
			t.Errorf("state has serials: %s", p["serials"])
		}
	}
	firmware := sideHex("SIDE=L")
	recorder := httptest.NewRecorder()
	application.routes().ServeHTTP(recorder, inspectRequest(t, "sided", &firmware))
	if recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), "identity") {
		t.Errorf("inspect = %d %s", recorder.Code, recorder.Body.String())
	}
	for _, id := range []string{"plain", "sided"} {
		recorder := httptest.NewRecorder()
		application.handleFlash(recorder, projectFlashRequest(t, id, "L", "fw.hex", firmware))
		events := decodeEvents(t, recorder.Body.Bytes())
		if recorder.Code != http.StatusOK || !events[len(events)-1].Success || strings.Contains(recorder.Body.String(), "流水號") {
			t.Errorf("%s flash = %d %s", id, recorder.Code, recorder.Body.String())
		}
	}
	if got := runner.stages(); !slices.Equal(got, []string{"list", "program", "list", "program"}) {
		t.Errorf("stages = %q", got)
	}
}
