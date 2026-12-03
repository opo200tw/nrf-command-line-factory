package main

import (
	"bytes"
	"encoding/hex"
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
	"time"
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

	if code, body := setStartConfirmed(t, handler, "70000"); code != http.StatusOK {
		t.Fatalf("serial-start = %d %s", code, body)
	}
	if err := json.Unmarshal(stateProjects(t, handler)[0]["serials"], &summary); err != nil || !summary.Ready || *summary.Start != 70000 || *summary.NextL != 70000 || *summary.NextR != 70000 {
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

	// Computed outside the product code: CRC-16 with poly 0x1021, init 0xFFFF,
	// no reflection, xorout 0, over bytes 0-17, stored little-endian.
	wantRecord := map[string]string{
		"L": "d0d1d2d3d4d5011170e0e1e2e301f0f1f2f3a8b0",
		"R": "d0d1d2d3d4d5011170e0e1e2e302f0f1f2f37a5e",
	}
	for _, side := range []string{"L", "R"} {
		chip.set(bytes.Repeat([]byte{0xFF}, len(spec.template)))
		last, _ := e.flashDone(side)
		if !last.Success || last.Message != side+" 側燒錄成功，流水號 70000" {
			t.Fatalf("%s = %+v", side, last)
		}
		if got := hex.EncodeToString(chip.bytes()); got != wantRecord[side] {
			t.Errorf("chip after %s = %s, want %s", side, got, wantRecord[side])
		}
	}
	if got := runner.stages(); !slices.Equal(got, []string{"list", "read", "list", "program", "read", "list", "read", "list", "program", "read"}) {
		t.Errorf("stages = %q", got)
	}
	if l := e.diskLedger(); !l.doneOn(70000, "L") || !l.doneOn(70000, "R") || len(l.Pending) != 0 {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}
	if left, right := e.counts(); left != 1 || right != 1 {
		t.Errorf("counts = %d, %d", left, right)
	}

	got := pairingGet(t, handler, "?project="+identityTestID+"&from=70000&to=70000")
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"summary":{"paired":1,"onlyL":0,"onlyR":0,"missing":0,"void":0,"unfinished":0}`) {
		t.Errorf("pairing = %d %s", got.Code, got.Body.String())
	}
}

func TestIdentityProjectIDsDifferingInCase(t *testing.T) {
	isolateTemp(t)
	spec := mustDemoSpec(t)
	runner := &eraseRunner{}
	application := newApp("nrfutil", runner.run, true, "ready")
	application.setProjects([]project{
		{id: "Demo-Earbud", name: "大寫", side: []sideRule{textRule}, identity: spec},
		{id: "PLAIN", name: "無規則大寫"},
		{id: "demo-earbud", name: "小寫", side: []sideRule{textRule}, identity: spec},
		{id: "other", name: "另一個", side: []sideRule{textRule}, identity: spec},
		{id: "plain", name: "無規則"},
	}, nil)
	state := t.TempDir()
	var out strings.Builder
	application.attachSerials(state, nil, &out)
	t.Cleanup(func() {
		if application.serials.store != nil {
			_ = application.serials.store.close()
		}
	})

	byID := map[string]*serialSummary{}
	for _, p := range application.currentSnapshot().Projects {
		byID[p.ID] = p.Serials
	}
	const want = "專案 id Demo-Earbud、demo-earbud 只差在大小寫，在不分大小寫的磁碟上會共用同一份配號紀錄檔，這些專案都不能燒錄；請工程人員把專案資料夾改成不只差在大小寫的名稱"
	for _, id := range []string{"Demo-Earbud", "demo-earbud"} {
		if s := byID[id]; s == nil || s.Ready || s.Problem != want {
			t.Errorf("%s serials = %+v", id, s)
		}
	}
	if s := byID["other"]; s == nil || s.Problem != "" {
		t.Errorf("other serials = %+v", s)
	}
	for _, id := range []string{"PLAIN", "plain"} {
		if byID[id] != nil {
			t.Errorf("%s has serials", id)
		}
	}
	if !strings.Contains(out.String(), "專案 小寫："+want) || !strings.Contains(out.String(), "專案 大寫："+want) {
		t.Errorf("console = %q", out.String())
	}

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, projectFlashRequest(t, "demo-earbud", "L", "shared.hex", identityShared("L")))
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "只差在大小寫") || len(runner.stages()) != 0 {
		t.Errorf("flash = %d %s, stages %q", recorder.Code, recorder.Body.String(), runner.stages())
	}
	entries, err := os.ReadDir(filepath.Join(state, serialsDirName))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), "demo-earbud"+serialLedgerExt) {
			t.Errorf("ledger written for a colliding id: %s", entry.Name())
		}
	}
}

func TestIdentityCaseCollisionOpensNoLedgerDirectory(t *testing.T) {
	isolateTemp(t)
	spec := mustDemoSpec(t)
	application := newApp("nrfutil", (&eraseRunner{}).run, true, "ready")
	application.setProjects([]project{
		{id: "Demo", name: "大寫", side: []sideRule{textRule}, identity: spec},
		{id: "demo", name: "小寫", side: []sideRule{textRule}, identity: spec},
	}, nil)
	state := t.TempDir()
	application.attachSerials(state, nil, io.Discard)
	if application.serials.store != nil {
		_ = application.serials.store.close()
		t.Error("ledger store opened")
	}
	if _, err := os.Stat(filepath.Join(state, serialsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("serials dir: %v", err)
	}
}

func TestIdentityLedgerLoadProblemReachesConsoleAndRunLog(t *testing.T) {
	isolateTemp(t)
	spec := mustDemoSpec(t)
	application := newApp("nrfutil", (&eraseRunner{}).run, true, "ready")
	application.setProjects([]project{{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: spec}}, nil)
	state := t.TempDir()
	t.Setenv("NRF_FACTORY_STATE_DIR", state)
	var console bytes.Buffer
	now := time.Now()
	logs := setupRunLog(&console, io.Discard, now, 4343)
	application.attachRunLog(logs)
	dir := filepath.Join(state, serialsDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, identityTestID+serialLedgerExt)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	application.attachSerials(state, nil, logs.stdout)
	if application.serials.store != nil {
		_ = application.serials.store.close()
	}
	if err := logs.close(); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "配號紀錄檔無法使用，此專案不能燒錄：" + abs + ": 配號紀錄檔的內容無效；請聯絡工程人員"
	line := "專案 示範耳機：" + want
	if got := console.String(); got != line+"\n" {
		t.Errorf("console = %q, want %q", got, line+"\n")
	}
	content, err := os.ReadFile(filepath.Join(state, "logs", runLogName(now, 4343)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(content), " "+line+"\n") {
		t.Errorf("run log = %q, want it to end with %q", content, line)
	}
	if s := application.currentSnapshot().Projects[0].Serials; s == nil || s.Problem != want {
		t.Errorf("serials = %+v", s)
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
