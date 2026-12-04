package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	reworkStartPath  = "/api/rework-start"
	reworkCancelPath = "/api/rework-cancel"
	abandonPath      = "/api/serial-abandon"
)

func serialActionQuery[T any](t *testing.T, handler http.Handler, path string, form url.Values, method, query string) (int, serialActionResponse[T], string) {
	t.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:17832"+path+query, strings.NewReader(form.Encode()))
	request.Host = "127.0.0.1:17832"
	request.Header.Set("Origin", "http://127.0.0.1:17832")
	request.Header.Set(sessionTokenHeader, "token")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var response serialActionResponse[T]
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
	}
	return recorder.Code, response, recorder.Body.String()
}

func serialAction[T any](t *testing.T, handler http.Handler, path string, form url.Values) (int, serialActionResponse[T], string) {
	t.Helper()
	return serialActionQuery[T](t, handler, path, form, http.MethodPost, "")
}

func reworkForm(project string, old uint64, token string) url.Values {
	form := url.Values{"project": {project}, "old": {strconv.FormatUint(old, 10)}}
	if token != "" {
		form.Set("confirm", token)
	}
	return form
}

func cancelForm(project, token string) url.Values {
	form := url.Values{"project": {project}}
	if token != "" {
		form.Set("confirm", token)
	}
	return form
}

func abandonForm(project, side, token string) url.Values {
	form := url.Values{"project": {project}, "side": {side}}
	if token != "" {
		form.Set("confirm", token)
	}
	return form
}

func askReworkStart(t *testing.T, handler http.Handler, old uint64) reworkStartConfirm {
	t.Helper()
	code, response, body := serialAction[reworkStartConfirm](t, handler, reworkStartPath, reworkForm(identityTestID, old, ""))
	if code != http.StatusOK || response.Status != "confirm" || response.Confirm == nil || response.State != nil {
		t.Fatalf("rework start question = %d %s", code, body)
	}
	return *response.Confirm
}

func startReworkConfirmed(t *testing.T, handler http.Handler, old uint64) (reworkStartConfirm, *snapshot) {
	t.Helper()
	facts := askReworkStart(t, handler, old)
	code, response, body := serialAction[reworkStartConfirm](t, handler, reworkStartPath, reworkForm(identityTestID, old, facts.Token))
	if code != http.StatusOK || response.Status != "done" || response.State == nil || response.Confirm != nil {
		t.Fatalf("rework start answer = %d %s", code, body)
	}
	return facts, response.State
}

func askReworkCancel(t *testing.T, handler http.Handler) reworkCancelConfirm {
	t.Helper()
	code, response, body := serialAction[reworkCancelConfirm](t, handler, reworkCancelPath, cancelForm(identityTestID, ""))
	if code != http.StatusOK || response.Status != "confirm" || response.Confirm == nil {
		t.Fatalf("rework cancel question = %d %s", code, body)
	}
	return *response.Confirm
}

func answerDone[T any](t *testing.T, handler http.Handler, path string, form url.Values) *snapshot {
	t.Helper()
	code, response, body := serialAction[T](t, handler, path, form)
	if code != http.StatusOK || response.Status != "done" || response.State == nil || response.State.Busy {
		t.Fatalf("%s answer = %d %s", path, code, body)
	}
	return response.State
}

func askAbandon(t *testing.T, handler http.Handler, side string) serialAbandonConfirm {
	t.Helper()
	code, response, body := serialAction[serialAbandonConfirm](t, handler, abandonPath, abandonForm(identityTestID, side, ""))
	if code != http.StatusOK || response.Status != "confirm" || response.Confirm == nil {
		t.Fatalf("abandon question = %d %s", code, body)
	}
	return *response.Confirm
}

func (e *identityEnv) handler() http.Handler {
	return serverHandler(e.app, "127.0.0.1:17832", "token")
}

func (e *identityEnv) flashBoard(side string, onChip uint64) apiEvent {
	e.t.Helper()
	e.chip.set(e.record(onChip, side))
	last, _ := e.flashDone(side)
	return last
}

func (e *identityEnv) blank() []byte {
	return bytes.Repeat([]byte{0xFF}, len(e.spec.template))
}

func (e *identityEnv) flashBlank(side string) apiEvent {
	e.t.Helper()
	e.chip.set(e.blank())
	last, _ := e.flashDone(side)
	return last
}

// flashFails leaves the serial pending and flashed on side, as after a
// program step that ran and failed.
func (e *identityEnv) flashFails(side string, onChip []byte) apiEvent {
	e.t.Helper()
	e.runner.mu.Lock()
	e.runner.programs = []programStep{{output: "Programming\nError: fake\n", err: errFakeProgram}}
	e.runner.mu.Unlock()
	e.chip.set(onChip)
	last, _ := e.flashDone(side)
	e.runner.mu.Lock()
	e.runner.programs = nil
	e.runner.mu.Unlock()
	return last
}

func (e *identityEnv) unchanged(before []byte, what string) {
	e.t.Helper()
	if !bytes.Equal(e.disk(), before) {
		e.t.Fatalf("%s changed the serial ledger file", what)
	}
}

func TestReworkScenarioThroughAPI(t *testing.T) {
	e := newIdentityEnv(t, false)
	l := serialWithStart(t, 1)
	for range 120 {
		l, _ = serialFlash(t, l, "L")
	}
	for range 100 {
		l, _ = serialFlash(t, l, "R")
	}
	e.seed(l)
	h := e.handler()

	before := e.disk()
	facts := askReworkStart(t, h, 50)
	if facts.Old != 50 || facts.New != 121 || !facts.OldDoneL || !facts.OldDoneR || facts.OldVoid || facts.OldUnrecorded || facts.Token == "" {
		t.Fatalf("facts = %+v", facts)
	}
	e.unchanged(before, "the question")
	state := answerDone[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 50, facts.Token))
	s := state.Projects[0].Serials
	if s.Rework == nil || *s.Rework != (serialReworkView{Old: 50, New: 121}) || *s.NextL != 121 || *s.NextR != 121 {
		t.Fatalf("summary after start = %+v", s)
	}

	if last := e.flashBoard("L", 50); !last.Success || last.Message != "L 側燒錄成功，流水號 121" {
		t.Fatalf("rework L = %+v", last)
	}
	if v := e.diskLedger().Void[50]; !slices.Equal(v.Replacements, []uint64{121}) {
		t.Fatalf("void[50] = %+v", v)
	}
	if r := e.app.currentSnapshot().Projects[0].Serials.Rework; r == nil || !r.DoneL || r.DoneR {
		t.Fatalf("summary rework after L = %+v", r)
	}
	if last := e.flashBoard("R", 50); !last.Success || last.Message != "R 側燒錄成功，流水號 121" {
		t.Fatalf("rework R = %+v", last)
	}
	l = e.diskLedger()
	if l.Rework != nil || serialNext(t, l, "L") != 122 || serialNext(t, l, "R") != 101 {
		t.Fatalf("after the rework = %s", serialMustJSON(t, l))
	}
	if s := e.app.currentSnapshot().Projects[0].Serials; s.Rework != nil || *s.NextL != 122 || *s.NextR != 101 {
		t.Fatalf("summary after the rework = %+v", s)
	}

	for want := uint64(101); want <= 120; want++ {
		if last := e.flashBlank("R"); last.Message != "R 側燒錄成功，流水號 "+strconv.FormatUint(want, 10) {
			t.Fatalf("R %d = %+v", want, last)
		}
	}
	if last := e.flashBlank("R"); last.Message != "R 側燒錄成功，流水號 122" {
		t.Fatalf("R after 120 = %+v", last)
	}

	if code, body := setStartConfirmed(t, h, "200"); code != http.StatusOK || !strings.Contains(body, `"status":"done"`) {
		t.Fatalf("start 200 = %d %s", code, body)
	}
	if l := e.diskLedger(); serialNext(t, l, "L") != 200 {
		t.Fatalf("after start 200 = %s", serialMustJSON(t, l))
	}
	if code, body := setStartConfirmed(t, h, "1"); code != http.StatusOK || !strings.Contains(body, `"status":"done"`) {
		t.Fatalf("start back to 1 = %d %s", code, body)
	}
	l = e.diskLedger()
	if *l.Start != 1 || !l.voided(50) || serialNext(t, l, "L") != 122 || serialNext(t, l, "R") != 123 {
		t.Fatalf("after start 1 = %s", serialMustJSON(t, l))
	}
}

func reworkEnv(t *testing.T) (*identityEnv, http.Handler) {
	t.Helper()
	e := newIdentityEnv(t, false)
	e.seed(serialPairs(t, serialWithStart(t, 1), 3))
	return e, e.handler()
}

func TestReworkOldVoidOnlyWhenFirstSideSucceeds(t *testing.T) {
	e, h := reworkEnv(t)
	startReworkConfirmed(t, h, 2)
	if l := e.diskLedger(); l.voided(2) || *l.Rework != (serialRework{Old: 2, New: 4}) {
		t.Fatalf("after start = %s", serialMustJSON(t, l))
	}
	if last := e.flashFails("L", e.record(2, "L")); last.Success {
		t.Fatalf("failing flash = %+v", last)
	}
	if l := e.diskLedger(); l.voided(2) || l.Pending["L"].Serial != 4 {
		t.Fatalf("after a failed side = %s", serialMustJSON(t, l))
	}
	if last := e.flashBoard("L", 2); last.Message != "L 側燒錄成功，流水號 4" {
		t.Fatalf("first side = %+v", last)
	}
	if v, ok := e.diskLedger().Void[2]; !ok || !slices.Equal(v.Replacements, []uint64{4}) {
		t.Fatalf("void[2] = %+v %v", v, ok)
	}
}

func TestReworkCancelBeforeAnySideChangesNothing(t *testing.T) {
	e, h := reworkEnv(t)
	before := e.disk()
	startReworkConfirmed(t, h, 2)
	facts := askReworkCancel(t, h)
	if facts.Old != 2 || facts.New != 4 || facts.DoneL || facts.DoneR || facts.Pending != nil || facts.VoidsNew || facts.OldVoid {
		t.Fatalf("facts = %+v", facts)
	}
	state := answerDone[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, facts.Token))
	if state.Projects[0].Serials.Rework != nil {
		t.Fatalf("summary still has the rework")
	}
	e.unchanged(before, "a rework started and cancelled before any side")
}

func TestReworkCancelAfterOneSideVoidsNew(t *testing.T) {
	e, h := reworkEnv(t)
	startReworkConfirmed(t, h, 2)
	e.flashBoard("L", 2)
	facts := askReworkCancel(t, h)
	if !facts.DoneL || facts.DoneR || facts.Pending != nil || !facts.VoidsNew || !facts.OldVoid {
		t.Fatalf("facts = %+v", facts)
	}
	answerDone[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, facts.Token))
	l := e.diskLedger()
	if l.Rework != nil || !l.voided(4) || !l.voided(2) || serialNext(t, l, "R") != 5 || serialNext(t, l, "L") != 5 {
		t.Fatalf("after cancel = %s", serialMustJSON(t, l))
	}
}

func TestReworkCancelWithPendingNewVoidsIt(t *testing.T) {
	e, h := reworkEnv(t)
	startReworkConfirmed(t, h, 2)
	e.flashFails("L", e.record(2, "L"))
	facts := askReworkCancel(t, h)
	if facts.DoneL || facts.DoneR || !slices.Equal(facts.Pending, []serialActionPending{{Side: "L", Flashed: true}}) || !facts.VoidsNew || facts.OldVoid {
		t.Fatalf("facts = %+v", facts)
	}
	state := answerDone[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, facts.Token))
	l := e.diskLedger()
	if l.Rework != nil || len(l.Pending) != 0 || !l.voided(4) || l.voided(2) {
		t.Fatalf("after cancel = %s", serialMustJSON(t, l))
	}
	if s := state.Projects[0].Serials; s.Rework != nil || s.Pending != nil || *s.NextL != 5 {
		t.Fatalf("summary = %+v", s)
	}
}

func TestReworkOldNotInLedger(t *testing.T) {
	e, h := reworkEnv(t)
	facts, _ := startReworkConfirmed(t, h, 5000)
	if facts.New != 4 || facts.OldDoneL || facts.OldDoneR || facts.OldVoid || !facts.OldUnrecorded {
		t.Fatalf("facts = %+v", facts)
	}
	if last := e.flashBoard("L", 5000); last.Message != "L 側燒錄成功，流水號 4" {
		t.Fatalf("rework L = %+v", last)
	}
	if v, ok := e.diskLedger().Void[5000]; !ok || !slices.Equal(v.Replacements, []uint64{4}) {
		t.Fatalf("void[5000] = %+v %v", v, ok)
	}
}

func TestReworkCancelledForeignOldNotHandedOut(t *testing.T) {
	e, h := reworkEnv(t)
	if facts, _ := startReworkConfirmed(t, h, 5); facts.New != 4 || !facts.OldUnrecorded {
		t.Fatalf("rework of 5 = %+v", facts)
	}
	if last := e.flashFails("L", e.record(5, "L")); last.Success {
		t.Fatalf("failing flash = %+v", last)
	}
	facts := askReworkCancel(t, h)
	state := answerDone[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, facts.Token))
	l := e.diskLedger()
	if v := l.Void[4]; l.Rework != nil || v.From == nil || *v.From != 5 || l.voided(5) || l.recorded(5) {
		t.Fatalf("after cancel = %s", serialMustJSON(t, l))
	}
	if s := state.Projects[0].Serials; *s.NextL != 6 || *s.NextR != 6 {
		t.Fatalf("summary after cancel: next L %d, next R %d; want 6", *s.NextL, *s.NextR)
	}
	if last := e.flashBlank("L"); last.Message != "L 側燒錄成功，流水號 6" {
		t.Fatalf("blank L = %+v", last)
	}
	if last := e.flashBlank("R"); last.Message != "R 側燒錄成功，流水號 6" {
		t.Fatalf("blank R = %+v", last)
	}
	if last := e.flashBoard("L", 5); !last.Success {
		t.Fatalf("L board with 5 = %+v", last)
	}
	if d := e.diskLedger().Done[5]; d.L == nil || d.Chip != "L" {
		t.Fatalf("done[5] = %+v", d)
	}
	if last := e.flashBlank("R"); last.Message != "R 側燒錄成功，流水號 7" {
		t.Fatalf("blank R after 5 adopted = %+v", last)
	}
}

func TestReworkVoidSerialAsOld(t *testing.T) {
	e, h := reworkEnv(t)
	e.flashFails("L", e.blank())
	if p := e.diskLedger().Pending["L"]; p.Serial != 4 {
		t.Fatalf("pending = %+v", p)
	}
	abandon := askAbandon(t, h, "L")
	answerDone[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", abandon.Token))
	if l := e.diskLedger(); !l.voided(4) || len(l.Pending) != 0 {
		t.Fatalf("after abandon = %s", serialMustJSON(t, l))
	}

	facts, _ := startReworkConfirmed(t, h, 4)
	if facts.New != 5 || !facts.OldVoid || facts.OldUnrecorded || facts.OldDoneL || facts.OldDoneR {
		t.Fatalf("facts = %+v", facts)
	}
	if last := e.flashBoard("L", 4); last.Message != "L 側燒錄成功，流水號 5" {
		t.Fatalf("rework L = %+v", last)
	}
	if v := e.diskLedger().Void[4]; !slices.Equal(v.Replacements, []uint64{5}) {
		t.Fatalf("void[4] = %+v", v)
	}
}

func TestReworkAfterCancelledNewFlashedOnOneBoard(t *testing.T) {
	for _, how := range []string{"cancel", "abandon"} {
		t.Run(how, func(t *testing.T) {
			e, h := reworkEnv(t)
			startReworkConfirmed(t, h, 2)
			e.flashFails("L", e.record(2, "L"))
			if how == "cancel" {
				facts := askReworkCancel(t, h)
				answerDone[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, facts.Token))
			} else {
				facts := askAbandon(t, h, "L")
				answerDone[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", facts.Token))
			}
			l := e.diskLedger()
			if v := l.Void[4]; l.Rework != nil || v.From == nil || *v.From != 2 || l.voided(2) {
				t.Fatalf("after %s = %s", how, serialMustJSON(t, l))
			}

			before := e.disk()
			e.chip.set(e.record(4, "L"))
			if last, _ := e.flashDone("L"); last.Success || last.Message != "板子上的流水號 4 已作廢（重工 2 時配的新號），未燒錄；這片板子要再用，請以 2 為舊號開始重工" {
				t.Fatalf("L board with 4 and no rework = %+v", last)
			}
			e.unchanged(before, "a blocked void board")
			for _, token := range []string{"", "x"} {
				code, _, body := serialAction[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 4, token))
				if code != http.StatusConflict || errorText(t, body) != "流水號 4 是重工 2 時配的新號，請以 2 為舊號開始重工" {
					t.Fatalf("rework of 4 with token %q = %d %s", token, code, body)
				}
			}
			e.unchanged(before, "a rework of the cancelled new serial")

			if facts, _ := startReworkConfirmed(t, h, 2); facts.New != 5 || facts.OldVoid {
				t.Fatalf("rework of 2 = %+v", facts)
			}
			before = e.disk()
			e.chip.set(e.record(3, "L"))
			if last, _ := e.flashDone("L"); last.Success || last.Message != "重工進行中（舊號 2、新號 5），這片板子上是流水號 3，請放上重工的板子，或先取消重工" {
				t.Fatalf("unrelated board during the rework = %+v", last)
			}
			e.unchanged(before, "an unrelated board during the rework")
			if last := e.flashBoard("L", 4); !last.Success || last.Message != "L 側燒錄成功，流水號 5" {
				t.Fatalf("L board with 4 = %+v", last)
			}
			if last := e.flashBoard("R", 2); !last.Success || last.Message != "R 側燒錄成功，流水號 5" {
				t.Fatalf("R board with 2 = %+v", last)
			}
			l = e.diskLedger()
			if l.Rework != nil || !l.voided(2) || !l.voided(4) || !l.doneOn(5, "L") || !l.doneOn(5, "R") ||
				!slices.Equal(l.Void[2].Replacements, []uint64{5}) || len(l.Void[4].Replacements) != 0 {
				t.Fatalf("after the rework = %s", serialMustJSON(t, l))
			}
		})
	}
}

func TestReworkOfCancelledNewNamesEveryLink(t *testing.T) {
	from2, from4 := uint64(2), uint64(4)
	for _, c := range []struct {
		name string
		void map[uint64]serialVoid
		old  uint64
		want string
	}{
		{"two links", map[uint64]serialVoid{4: {At: serialTestNow, From: &from2}, 6: {At: serialTestNow, From: &from4}}, 6,
			"流水號 6 是重工 4 時配的新號，而 4 又是重工 2 時配的新號，請以 2 為舊號開始重工"},
		{"one link", map[uint64]serialVoid{4: {At: serialTestNow, From: &from2}}, 4,
			"流水號 4 是重工 2 時配的新號，請以 2 為舊號開始重工"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, h := reworkEnv(t)
			l := e.ledger().clone()
			l.Void = c.void
			e.seed(l)
			before := e.disk()
			code, _, body := serialAction[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, c.old, ""))
			if code != http.StatusConflict || errorText(t, body) != c.want {
				t.Fatalf("rework of %d = %d %s", c.old, code, body)
			}
			e.unchanged(before, "a refused rework")
		})
	}
}

func TestReworkRefusedWhilePending(t *testing.T) {
	e, h := reworkEnv(t)
	l, _ := identityPendingFlashed(t, e.ledger(), "R", "讀回未完成")
	e.seed(l)
	before := e.disk()
	for _, token := range []string{"", "x"} {
		code, _, body := serialAction[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 2, token))
		if code != http.StatusConflict || errorText(t, body) != "R 側流水號 4 上一筆沒有完成，不能開始重工；請先完成那一片或放棄那一筆" {
			t.Fatalf("rework with a pending = %d %s", code, body)
		}
	}
	e.unchanged(before, "a refused rework")
}

func TestAbandonReworkNewCancelsRework(t *testing.T) {
	e, h := reworkEnv(t)
	startReworkConfirmed(t, h, 2)
	e.flashFails("L", e.record(2, "L"))
	facts := askAbandon(t, h, "L")
	if facts.Side != "L" || facts.Serial != 4 || !facts.Flashed || !facts.CancelsRework || facts.OtherPending || facts.OtherDone ||
		facts.ReworkOld == nil || *facts.ReworkOld != 2 || facts.ReworkOldVoid == nil || *facts.ReworkOldVoid {
		t.Fatalf("facts = %+v", facts)
	}
	state := answerDone[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", facts.Token))
	l := e.diskLedger()
	if l.Rework != nil || len(l.Pending) != 0 || !l.voided(4) || l.voided(2) {
		t.Fatalf("after abandon = %s", serialMustJSON(t, l))
	}
	if s := state.Projects[0].Serials; s.Rework != nil || s.Pending != nil {
		t.Fatalf("summary = %+v", s)
	}
}

func TestAbandonClearsOtherSideOfTheSameSerial(t *testing.T) {
	e, h := reworkEnv(t)
	l, _ := identityPendingFlashed(t, e.ledger(), "L", "讀回未完成")
	l, _ = serialBegin(t, l, "R")
	e.seed(l)
	facts := askAbandon(t, h, "R")
	if facts.Serial != 4 || facts.Flashed || facts.CancelsRework || !facts.OtherPending || !facts.OtherFlashed || facts.OtherDone || facts.ReworkOld != nil || facts.ReworkOldVoid != nil {
		t.Fatalf("facts = %+v", facts)
	}
	answerDone[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "R", facts.Token))
	if l := e.diskLedger(); len(l.Pending) != 0 || !l.voided(4) {
		t.Fatalf("after abandon = %s", serialMustJSON(t, l))
	}
}

func TestReworkOnlyOneAtATime(t *testing.T) {
	e, h := reworkEnv(t)
	startReworkConfirmed(t, h, 2)
	before := e.disk()
	code, _, body := serialAction[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 3, ""))
	if code != http.StatusConflict || errorText(t, body) != "重工進行中（舊號 2、新號 4），同時只能有一個重工；請先完成或取消這一個" {
		t.Fatalf("second rework = %d %s", code, body)
	}
	e.unchanged(before, "a second rework")
}

func TestSerialActionsRefusedWhileBusy(t *testing.T) {
	for _, c := range []struct {
		name, path, want string
		ledger           func(t *testing.T, l serialLedger) serialLedger
		form             func(token string) url.Values
	}{
		{"rework start", reworkStartPath, "燒錄進行中，無法開始重工",
			func(t *testing.T, l serialLedger) serialLedger { return l },
			func(token string) url.Values { return reworkForm(identityTestID, 2, token) }},
		{"rework cancel", reworkCancelPath, "燒錄進行中，無法取消重工",
			func(t *testing.T, l serialLedger) serialLedger {
				l, _, err := l.startRework(2, serialTestLimit)
				if err != nil {
					t.Fatal(err)
				}
				return l
			},
			func(token string) url.Values { return cancelForm(identityTestID, token) }},
		{"abandon", abandonPath, "燒錄進行中，無法放棄這一筆",
			func(t *testing.T, l serialLedger) serialLedger {
				l, _ = identityPendingFlashed(t, l, "L", "讀回未完成")
				return l
			},
			func(token string) url.Values { return abandonForm(identityTestID, "L", token) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, h := reworkEnv(t)
			e.seed(c.ledger(t, e.ledger()))
			code, asked, body := serialAction[struct {
				Token string `json:"token"`
			}](t, h, c.path, c.form(""))
			if code != http.StatusOK || asked.Confirm == nil {
				t.Fatalf("question = %d %s", code, body)
			}
			before := e.disk()
			gen, _ := e.app.beginFlash()
			code, _, body = serialAction[struct{}](t, h, c.path, c.form(asked.Confirm.Token))
			stillBusy := e.app.isBusy()
			e.app.clearBusy(gen)
			if code != http.StatusConflict || !strings.Contains(body, c.want) || !stillBusy {
				t.Fatalf("while busy = %d %s, busy kept %v", code, body, stillBusy)
			}
			e.unchanged(before, "a request while busy")
		})
	}
}

func TestSerialActionConfirmBindsFacts(t *testing.T) {
	t.Run("rework start", func(t *testing.T) {
		e, h := reworkEnv(t)
		asked := askReworkStart(t, h, 2)
		l, _ := serialFlash(t, e.ledger(), "L")
		e.seed(l)
		before := e.disk()
		code, again, body := serialAction[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 2, asked.Token))
		if code != http.StatusOK || again.Status != "confirm" || again.Confirm.New != 5 || again.Confirm.Token == asked.Token {
			t.Fatalf("stale answer = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
	})
	t.Run("rework cancel", func(t *testing.T) {
		e, h := reworkEnv(t)
		startReworkConfirmed(t, h, 2)
		asked := askReworkCancel(t, h)
		l, _ := serialFlash(t, e.ledger(), "L")
		e.seed(l)
		before := e.disk()
		code, again, body := serialAction[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, asked.Token))
		if code != http.StatusOK || again.Status != "confirm" || !again.Confirm.DoneL || !again.Confirm.VoidsNew {
			t.Fatalf("stale answer = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
	})
	t.Run("abandon after the program step started", func(t *testing.T) {
		e, h := reworkEnv(t)
		l, serial := serialBegin(t, e.ledger(), "L")
		e.seed(l)
		asked := askAbandon(t, h, "L")
		if asked.Flashed {
			t.Fatalf("facts = %+v", asked)
		}
		e.seed(serialMarkFlashed(t, l, "L", serial))
		before := e.disk()
		code, again, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", asked.Token))
		if code != http.StatusOK || again.Status != "confirm" || !again.Confirm.Flashed {
			t.Fatalf("stale answer = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
	})
	t.Run("abandon after the other side finished the serial", func(t *testing.T) {
		e, h := reworkEnv(t)
		l, _ := identityPendingFlashed(t, e.ledger(), "L", "讀回未完成")
		e.seed(l)
		asked := askAbandon(t, h, "L")
		l, _ = serialFlash(t, e.ledger(), "R")
		e.seed(l)
		before := e.disk()
		code, again, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", asked.Token))
		if code != http.StatusOK || again.Status != "confirm" || !again.Confirm.OtherDone {
			t.Fatalf("stale answer = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
	})

	for _, c := range []struct {
		name   string
		old    uint64
		change func(t *testing.T, l serialLedger) serialLedger
		want   func(f reworkStartConfirm) bool
	}{
		{"rework start after R finished the old serial", 4,
			func(t *testing.T, l serialLedger) serialLedger { l, _ = serialFlash(t, l, "R"); return l },
			func(f reworkStartConfirm) bool { return f.OldDoneL && f.OldDoneR && !f.OldVoid && !f.OldHeld }},
		{"rework start after L finished the old serial", 11,
			func(t *testing.T, l serialLedger) serialLedger { l, _ = serialFlash(t, l, "L"); return l },
			func(f reworkStartConfirm) bool { return f.OldDoneL && !f.OldDoneR && !f.OldVoid && !f.OldHeld }},
		{"rework start after the old serial was voided", 4,
			func(t *testing.T, l serialLedger) serialLedger {
				l, _ = serialBegin(t, l, "R")
				l, err := l.abandonPending("R", serialTestNow)
				if err != nil {
					t.Fatal(err)
				}
				return l
			},
			func(f reworkStartConfirm) bool { return f.OldDoneL && !f.OldDoneR && f.OldVoid && !f.OldHeld }},
		{"rework start after the old serial was reserved", 5000,
			func(t *testing.T, l serialLedger) serialLedger { return serialReserve(t, l, "L", 5000) },
			func(f reworkStartConfirm) bool { return f.OldHeld && !f.OldUnrecorded && !f.OldDoneL && !f.OldVoid }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newIdentityEnv(t, false)
			e.seed(serialTenAndThree(t))
			h := e.handler()
			asked := askReworkStart(t, h, c.old)
			e.seed(c.change(t, e.ledger()))
			before := e.disk()
			code, again, body := serialAction[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, c.old, asked.Token))
			if code != http.StatusOK || again.Status != "confirm" || again.Confirm.New != asked.New || again.Confirm.Token == asked.Token || !c.want(*again.Confirm) {
				t.Fatalf("asked %+v, stale answer = %d %s", asked, code, body)
			}
			e.unchanged(before, "a stale answer")
		})
	}

	t.Run("abandon after the other side began the same serial", func(t *testing.T) {
		e, h := reworkEnv(t)
		l, serial := identityPendingFlashed(t, e.ledger(), "L", "讀回未完成")
		e.seed(l)
		asked := askAbandon(t, h, "L")
		l, _ = serialBegin(t, e.ledger(), "R")
		e.seed(l)
		before := e.disk()
		code, again, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", asked.Token))
		if code != http.StatusOK || again.Status != "confirm" || !again.Confirm.OtherPending || again.Confirm.OtherFlashed {
			t.Fatalf("stale answer = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
		e.seed(serialMarkFlashed(t, l, "R", serial))
		before = e.disk()
		code, third, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", again.Confirm.Token))
		if code != http.StatusOK || third.Status != "confirm" || !third.Confirm.OtherPending || !third.Confirm.OtherFlashed {
			t.Fatalf("answer before the other side was flashed = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
	})
	t.Run("rework cancel after the other side began the new serial", func(t *testing.T) {
		e, h := reworkEnv(t)
		startReworkConfirmed(t, h, 2)
		e.flashBoard("L", 2)
		asked := askReworkCancel(t, h)
		if !asked.DoneL || !asked.VoidsNew || asked.Pending != nil {
			t.Fatalf("facts = %+v", asked)
		}
		l, serial := serialBegin(t, e.ledger(), "R")
		e.seed(l)
		before := e.disk()
		code, again, body := serialAction[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, asked.Token))
		if code != http.StatusOK || again.Status != "confirm" || !slices.Equal(again.Confirm.Pending, []serialActionPending{{Side: "R"}}) {
			t.Fatalf("stale answer = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
		e.seed(serialMarkFlashed(t, l, "R", serial))
		before = e.disk()
		code, third, body := serialAction[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, again.Confirm.Token))
		if code != http.StatusOK || third.Status != "confirm" || !slices.Equal(third.Confirm.Pending, []serialActionPending{{Side: "R", Flashed: true}}) {
			t.Fatalf("answer before the new serial was flashed = %d %s", code, body)
		}
		e.unchanged(before, "a stale answer")
	})
}

func serialTenAndThree(t *testing.T) serialLedger {
	t.Helper()
	l := serialWithStart(t, 1)
	for range 10 {
		l, _ = serialFlash(t, l, "L")
	}
	for range 3 {
		l, _ = serialFlash(t, l, "R")
	}
	return l
}

var englishWord = regexp.MustCompile(`(?i)serial|ledger|pending|rework|flash|must|in progress`)

func errorText(t *testing.T, body string) string {
	t.Helper()
	var v struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if strings.TrimSpace(v.Error) != v.Error || englishWord.MatchString(v.Error) {
		t.Errorf("refusal message %q", v.Error)
	}
	return v.Error
}

func TestAbandonReworkNewReportsVoidOld(t *testing.T) {
	e, h := reworkEnv(t)
	l, _ := serialBegin(t, e.ledger(), "L")
	l, err := l.abandonPending("L", serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	l, _, err = l.startRework(4, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	l, _ = identityPendingFlashed(t, l, "L", "讀回未完成")
	e.seed(l)
	facts := askAbandon(t, h, "L")
	if facts.Serial != 5 || !facts.CancelsRework || facts.ReworkOld == nil || *facts.ReworkOld != 4 || facts.ReworkOldVoid == nil || !*facts.ReworkOldVoid {
		t.Fatalf("facts = %+v", facts)
	}
}

func TestReworkStartHeldOld(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialReserve(t, serialTenAndThree(t), "R", 5000))
	h := e.handler()
	facts, _ := startReworkConfirmed(t, h, 5000)
	if facts.New != 11 || !facts.OldHeld || facts.OldUnrecorded || facts.OldDoneL || facts.OldDoneR || facts.OldVoid {
		t.Fatalf("facts = %+v", facts)
	}
	if last := e.flashBoard("R", 5000); last.Message != "R 側燒錄成功，流水號 11" {
		t.Fatalf("rework R = %+v", last)
	}
	if l := e.diskLedger(); !l.voided(5000) || l.heldOn(5000, "R") {
		t.Fatalf("after the first side = %s", serialMustJSON(t, l))
	}
}

func TestSerialActionConfirmInQueryIgnored(t *testing.T) {
	e, h := reworkEnv(t)
	asked := askReworkStart(t, h, 2)
	before := e.disk()
	code, response, body := serialActionQuery[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 2, ""), http.MethodPost, "?confirm="+asked.Token)
	if code != http.StatusOK || response.Status != "confirm" {
		t.Fatalf("rework start = %d %s", code, body)
	}
	e.unchanged(before, "a rework start confirmed in the query")

	startReworkConfirmed(t, h, 2)
	cancel := askReworkCancel(t, h)
	before = e.disk()
	code, _, body = serialActionQuery[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, ""), http.MethodPost, "?confirm="+cancel.Token)
	if code != http.StatusOK || !strings.Contains(body, `"status":"confirm"`) {
		t.Fatalf("rework cancel = %d %s", code, body)
	}
	e.unchanged(before, "a rework cancel confirmed in the query")

	e.flashFails("L", e.record(2, "L"))
	abandon := askAbandon(t, h, "L")
	before = e.disk()
	code, _, body = serialActionQuery[serialAbandonConfirm](t, h, abandonPath, url.Values{"project": {identityTestID}}, http.MethodPost, "?side=L&confirm="+abandon.Token)
	if code != http.StatusBadRequest || !strings.Contains(body, "請選擇 L 或 R") {
		t.Fatalf("abandon with fields in the query = %d %s", code, body)
	}
	code, _, body = serialActionQuery[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", ""), http.MethodPost, "?confirm="+abandon.Token)
	if code != http.StatusOK || !strings.Contains(body, `"status":"confirm"`) {
		t.Fatalf("abandon = %d %s", code, body)
	}
	e.unchanged(before, "an abandon confirmed in the query")
}

func TestSerialActionRequests(t *testing.T) {
	e, h := reworkEnv(t)
	before := e.disk()
	for _, c := range []struct {
		name, path string
		form       url.Values
		method     string
		code       int
		want       string
	}{
		{"start method", reworkStartPath, reworkForm(identityTestID, 2, ""), http.MethodGet, http.StatusMethodNotAllowed, "method not allowed"},
		{"cancel method", reworkCancelPath, cancelForm(identityTestID, ""), http.MethodPut, http.StatusMethodNotAllowed, "method not allowed"},
		{"abandon method", abandonPath, abandonForm(identityTestID, "L", ""), http.MethodGet, http.StatusMethodNotAllowed, "method not allowed"},
		{"start unknown project", reworkStartPath, reworkForm("nope", 2, ""), http.MethodPost, http.StatusBadRequest, "未知的專案"},
		{"cancel no identity", reworkCancelPath, cancelForm("plain", ""), http.MethodPost, http.StatusBadRequest, "此專案沒有裝置識別設定"},
		{"abandon no identity", abandonPath, abandonForm("plain", "L", ""), http.MethodPost, http.StatusBadRequest, "此專案沒有裝置識別設定"},
		{"old not a number", reworkStartPath, url.Values{"project": {identityTestID}, "old": {"-1"}}, http.MethodPost, http.StatusBadRequest, "舊流水號必須是 0 以上的整數"},
		{"old above the limit", reworkStartPath, reworkForm(identityTestID, e.spec.serialMax()+1, "x"), http.MethodPost, http.StatusBadRequest, "舊流水號超出上限 16777215"},
		{"no rework", reworkCancelPath, cancelForm(identityTestID, "x"), http.MethodPost, http.StatusConflict, "沒有進行中的重工"},
		{"bad side", abandonPath, abandonForm(identityTestID, "X", ""), http.MethodPost, http.StatusBadRequest, "請選擇 L 或 R"},
		{"no pending", abandonPath, abandonForm(identityTestID, "r", "x"), http.MethodPost, http.StatusConflict, "R 側沒有尚未確認的那一筆"},
		{"start project twice", reworkStartPath, url.Values{"project": {identityTestID, identityTestID}, "old": {"2"}}, http.MethodPost, http.StatusBadRequest, "欄位 project 重複"},
		{"start old twice", reworkStartPath, url.Values{"project": {identityTestID}, "old": {"2", "2"}}, http.MethodPost, http.StatusBadRequest, "欄位 old 重複"},
		{"start confirm twice", reworkStartPath, url.Values{"project": {identityTestID}, "old": {"2"}, "confirm": {"a", "a"}}, http.MethodPost, http.StatusBadRequest, "欄位 confirm 重複"},
		{"cancel project twice", reworkCancelPath, url.Values{"project": {identityTestID, identityTestID}}, http.MethodPost, http.StatusBadRequest, "欄位 project 重複"},
		{"cancel confirm twice", reworkCancelPath, url.Values{"project": {identityTestID}, "confirm": {"a", "b"}}, http.MethodPost, http.StatusBadRequest, "欄位 confirm 重複"},
		{"abandon project twice", abandonPath, url.Values{"project": {identityTestID, identityTestID}, "side": {"L"}}, http.MethodPost, http.StatusBadRequest, "欄位 project 重複"},
		{"abandon side twice", abandonPath, url.Values{"project": {identityTestID}, "side": {"L", "L"}}, http.MethodPost, http.StatusBadRequest, "欄位 side 重複"},
		{"abandon confirm twice", abandonPath, url.Values{"project": {identityTestID}, "side": {"L"}, "confirm": {"a", "b"}}, http.MethodPost, http.StatusBadRequest, "欄位 confirm 重複"},
	} {
		code, _, body := serialActionQuery[struct{}](t, h, c.path, c.form, c.method, "")
		if code != c.code || !strings.Contains(body, c.want) {
			t.Errorf("%s = %d %s", c.name, code, body)
		}
		if code != http.StatusMethodNotAllowed {
			errorText(t, body)
		}
	}
	e.unchanged(before, "a refused request")
}

func TestSerialActionLedgerRefusals(t *testing.T) {
	t.Run("start serial unset", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		code, _, body := serialAction[reworkStartConfirm](t, e.handler(), reworkStartPath, reworkForm(identityTestID, 2, ""))
		if code != http.StatusConflict || errorText(t, body) != "尚未設定起始流水號，請先設定後再開始重工" || e.disk() != nil {
			t.Fatalf("rework without a start = %d %s", code, body)
		}
	})
	t.Run("serials exhausted", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		l, _ := serialFlash(t, serialWithStart(t, e.spec.serialMax()), "L")
		l, _ = serialFlash(t, l, "R")
		e.seed(l)
		before := e.disk()
		code, _, body := serialAction[reworkStartConfirm](t, e.handler(), reworkStartPath, reworkForm(identityTestID, 2, ""))
		if code != http.StatusConflict || errorText(t, body) != "流水號已用盡（上限 16777215），無法配發重工的新號" {
			t.Fatalf("rework with no serial left = %d %s", code, body)
		}
		e.unchanged(before, "a rework with no serial left")
	})
	for _, c := range []struct {
		path, want string
		form       url.Values
	}{
		{reworkStartPath, "無法開始重工：配號紀錄檔無法使用", reworkForm(identityTestID, 2, "x")},
		{reworkCancelPath, "無法取消重工：配號紀錄檔無法使用", cancelForm(identityTestID, "x")},
		{abandonPath, "無法放棄這一筆：配號紀錄檔無法使用", abandonForm(identityTestID, "L", "x")},
	} {
		t.Run("unusable ledger "+c.path, func(t *testing.T) {
			e := newIdentityEnv(t, false)
			if err := os.WriteFile(e.path(), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			sp := e.sp()
			sp.mu.Lock()
			sp.loaded = false
			sp.mu.Unlock()
			code, _, body := serialAction[struct{}](t, e.handler(), c.path, c.form)
			if code != http.StatusConflict || !strings.Contains(body, c.want) {
				t.Fatalf("unusable ledger = %d %s", code, body)
			}
			e.unchanged([]byte("{"), "a request on an unusable ledger")
		})
	}
}

func TestSerialActionTokensNotShared(t *testing.T) {
	t.Run("another endpoint", func(t *testing.T) {
		e, h := reworkEnv(t)
		startReworkConfirmed(t, h, 2)
		e.flashFails("L", e.record(2, "L"))
		abandon := askAbandon(t, h, "L")
		cancel := askReworkCancel(t, h)
		before := e.disk()
		code, response, body := serialAction[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, abandon.Token))
		if code != http.StatusOK || response.Status != "confirm" || response.Confirm.Token != cancel.Token {
			t.Fatalf("cancel with the abandon token = %d %s", code, body)
		}
		code, again, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", cancel.Token))
		if code != http.StatusOK || again.Status != "confirm" {
			t.Fatalf("abandon with the cancel token = %d %s", code, body)
		}
		e.unchanged(before, "a token of another endpoint")
	})
	t.Run("start serial token", func(t *testing.T) {
		e, h := reworkEnv(t)
		l, _ := identityPendingFlashed(t, e.ledger(), "L", "讀回未完成")
		e.seed(l)
		code, asked, body := serialStartCall(t, h, startForm("2", ""), http.MethodPost)
		if code != http.StatusOK || asked.Status != "confirm" {
			t.Fatalf("start serial question = %d %s", code, body)
		}
		before := e.disk()
		code, again, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", asked.Confirm.Token))
		if code != http.StatusOK || again.Status != "confirm" {
			t.Fatalf("abandon with the start serial token = %d %s", code, body)
		}
		e.unchanged(before, "the start serial token")
	})
	t.Run("another project", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		const other = "demo-earbud-b"
		e.app.setProjects([]project{
			{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: e.spec},
			{id: other, name: "示範耳機 B", side: []sideRule{textRule}, identity: e.spec},
		}, nil)
		_ = e.app.serials.store.close()
		e.app.attachSerials(e.state, nil, io.Discard)
		h := e.handler()
		l, _ := identityPendingFlashed(t, serialPairs(t, serialWithStart(t, 1), 3), "L", "讀回未完成")
		for _, id := range []string{identityTestID, other} {
			sp := e.app.serialProject(id)
			if err := sp.store.save(id, l); err != nil {
				t.Fatal(err)
			}
			sp.mu.Lock()
			sp.loaded = false
			sp.mu.Unlock()
		}
		code, asked, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(other, "L", ""))
		if code != http.StatusOK || asked.Status != "confirm" {
			t.Fatalf("question on the other project = %d %s", code, body)
		}
		mine := askAbandon(t, h, "L")
		if mine.Token == asked.Confirm.Token {
			t.Fatal("the two projects share a token")
		}
		before := e.disk()
		code, again, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", asked.Confirm.Token))
		if code != http.StatusOK || again.Status != "confirm" {
			t.Fatalf("abandon with the other project's token = %d %s", code, body)
		}
		e.unchanged(before, "another project's token")
	})
}
