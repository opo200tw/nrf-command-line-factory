package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const identityProjectRequired = "請指定專案：此專案有裝置識別設定"

func newSingleIdentityEnv(t *testing.T) *identityEnv {
	t.Helper()
	e := newIdentityEnv(t, false)
	e.app.setProjects([]project{e.app.projects[0].project}, nil)
	if len(e.app.projects) != 1 || e.app.projects[0].identity == nil {
		t.Fatalf("projects = %+v", e.app.projects)
	}
	e.seed(serialPairs(t, serialWithStart(t, 1), 3))
	return e
}

func TestLookupProjectOmittedID(t *testing.T) {
	spec := mustDemoSpec(t)
	for _, c := range []struct {
		name    string
		project project
		id      string
		problem string
	}{
		{"single project without identity", project{id: "only", name: "唯一"}, "", ""},
		{"single project with identity", project{id: identityTestID, identity: spec}, "", identityProjectRequired},
		{"identity project named", project{id: identityTestID, identity: spec}, identityTestID, ""},
	} {
		application := newApp("nrfutil", nil, true, "ready")
		application.setProjects([]project{c.project}, nil)
		got, problem := application.lookupProject(c.id)
		if problem != c.problem {
			t.Errorf("%s: problem = %q, want %q", c.name, problem, c.problem)
		}
		if c.problem == "" && got.id != c.project.id {
			t.Errorf("%s: project = %q, want %q", c.name, got.id, c.project.id)
		}
	}
}

func TestSingleIdentityProjectRefusesOmittedProject(t *testing.T) {
	e := newSingleIdentityEnv(t)
	h := e.handler()
	before := e.disk()
	blank := e.chip.bytes()

	recorder := httptest.NewRecorder()
	e.app.handleFlash(recorder, projectFlashRequest(t, "", "L", "shared.hex", identityShared("L")))
	expectRejectedBeforeFlash(t, "flash", e.app, recorder, identityProjectRequired, 0)

	if code, _, body := inspect(t, e.app.routes(), "", identityShared("L")); code != http.StatusBadRequest || errorText(t, body) != identityProjectRequired {
		t.Errorf("inspect = %d %s", code, body)
	}
	if code, _, body := serialStartCall(t, h, url.Values{"start": {"100"}}, http.MethodPost); code != http.StatusBadRequest || errorText(t, body) != identityProjectRequired {
		t.Errorf("serial-start = %d %s", code, body)
	}
	for _, c := range []struct {
		path string
		form url.Values
	}{
		{reworkStartPath, url.Values{"old": {"2"}}},
		{reworkCancelPath, url.Values{}},
		{abandonPath, url.Values{"side": {"L"}}},
	} {
		if code, _, body := serialAction[json.RawMessage](t, h, c.path, c.form); code != http.StatusBadRequest || errorText(t, body) != identityProjectRequired {
			t.Errorf("%s = %d %s", c.path, code, body)
		}
	}
	if got := pairingGet(t, h, "?from=1&to=3"); got.Code != http.StatusBadRequest || errorText(t, got.Body.String()) != identityProjectRequired {
		t.Errorf("serial-pairing = %d %s", got.Code, got.Body.String())
	}

	if !bytes.Equal(e.disk(), before) {
		t.Errorf("a refused request changed the ledger file: %s", e.disk())
	}
	if e.programs() != 0 || !bytes.Equal(e.chip.bytes(), blank) {
		t.Errorf("programs = %d, chip = %x", e.programs(), e.chip.bytes())
	}
	if left, right := e.counts(); left != 0 || right != 0 {
		t.Errorf("counts = %d, %d", left, right)
	}
}

func TestSingleIdentityProjectNamedWorks(t *testing.T) {
	e := newSingleIdentityEnv(t)
	h := e.handler()

	if got := pairingGet(t, h, "?project="+identityTestID+"&from=1&to=3"); got.Code != http.StatusOK {
		t.Errorf("serial-pairing = %d %s", got.Code, got.Body.String())
	}
	if code, body := setStartConfirmed(t, h, "10"); code != http.StatusOK || !strings.Contains(body, `"status":"done"`) {
		t.Fatalf("serial-start = %d %s", code, body)
	}
	last, _ := e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 10" {
		t.Fatalf("flash = %+v", last)
	}
	if !e.diskLedger().doneOn(10, "L") {
		t.Errorf("ledger = %s", serialMustJSON(t, e.diskLedger()))
	}
	if facts := askReworkStart(t, h, 2); facts.Old != 2 {
		t.Errorf("rework-start facts = %+v", facts)
	}
}
