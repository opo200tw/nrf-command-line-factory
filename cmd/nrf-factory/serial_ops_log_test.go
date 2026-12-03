package main

import (
	"net/http"
	"strings"
	"testing"
)

const serialOpLogPrefix = "配號操作：示範耳機（demo-earbud） · "

func (e *identityEnv) logMark() int {
	return len(e.log.String())
}

func (e *identityEnv) wantLogSince(mark int, want ...string) {
	e.t.Helper()
	added := e.log.String()[mark:]
	var got []string
	if added != "" {
		got = strings.Split(strings.TrimSuffix(added, "\n"), "\n")
	}
	if len(got) != len(want) {
		e.t.Fatalf("run log added %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != serialOpLogPrefix+want[i] {
			e.t.Fatalf("run log line %d = %q, want %q", i, got[i], serialOpLogPrefix+want[i])
		}
	}
}

func TestSerialStartWritesRunLog(t *testing.T) {
	e := newIdentityEnv(t, false)
	h := e.handler()

	mark := e.logMark()
	if code, response, body := serialStartCall(t, h, startForm("5", ""), http.MethodPost); code != http.StatusOK || response.Status != "done" {
		t.Fatalf("start 5 = %d %s", code, body)
	}
	e.wantLogSince(mark, "起始流水號已設定為 5")

	mark = e.logMark()
	if code, response, body := serialStartCall(t, h, startForm("5", ""), http.MethodPost); code != http.StatusOK || response.Status != "done" {
		t.Fatalf("start 5 again = %d %s", code, body)
	}
	e.wantLogSince(mark, "起始流水號仍為 5，沒有變更")
}

func TestSerialStartClearingPendingWritesRunLog(t *testing.T) {
	e, h := reworkEnv(t)
	l, _ := identityPendingFlashed(t, e.ledger(), "R", "讀回未完成")
	e.seed(l)

	mark := e.logMark()
	code, response, body := serialStartCall(t, h, startForm("10", ""), http.MethodPost)
	if code != http.StatusOK || response.Status != "confirm" || response.Confirm == nil {
		t.Fatalf("start 10 question = %d %s", code, body)
	}
	e.wantLogSince(mark)

	code, response, body = serialStartCall(t, h, startForm("10", response.Confirm.Token), http.MethodPost)
	if code != http.StatusOK || response.Status != "done" {
		t.Fatalf("start 10 answer = %d %s", code, body)
	}
	e.wantLogSince(mark, "起始流水號已設定為 10，已清掉 R 側尚未確認的那一筆（流水號 4）")
}

func TestSerialStartRefusedWritesNoRunLog(t *testing.T) {
	e, h := reworkEnv(t)
	startReworkConfirmed(t, h, 2)
	mark := e.logMark()
	if code, _, body := serialStartCall(t, h, startForm("10", ""), http.MethodPost); code != http.StatusConflict {
		t.Fatalf("start during a rework = %d %s", code, body)
	}
	e.wantLogSince(mark)
}

func TestReworkStartWritesRunLog(t *testing.T) {
	e, h := reworkEnv(t)

	mark := e.logMark()
	facts := askReworkStart(t, h, 2)
	e.wantLogSince(mark)
	answerDone[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 2, facts.Token))
	e.wantLogSince(mark, "已開始重工：舊號 2，新號 4")

	mark = e.logMark()
	if code, _, body := serialAction[reworkStartConfirm](t, h, reworkStartPath, reworkForm(identityTestID, 3, "")); code != http.StatusConflict {
		t.Fatalf("second rework = %d %s", code, body)
	}
	e.wantLogSince(mark)
}

func TestReworkCancelWritesRunLog(t *testing.T) {
	t.Run("new not voided", func(t *testing.T) {
		e, h := reworkEnv(t)
		startReworkConfirmed(t, h, 2)
		mark := e.logMark()
		facts := askReworkCancel(t, h)
		e.wantLogSince(mark)
		answerDone[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, facts.Token))
		e.wantLogSince(mark, "已取消重工（舊號 2、新號 4），新號 4 未作廢")
	})
	t.Run("new voided", func(t *testing.T) {
		e, h := reworkEnv(t)
		startReworkConfirmed(t, h, 2)
		e.flashBoard("L", 2)
		mark := e.logMark()
		facts := askReworkCancel(t, h)
		e.wantLogSince(mark)
		answerDone[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, facts.Token))
		e.wantLogSince(mark, "已取消重工（舊號 2、新號 4），新號 4 已作廢")
	})
	t.Run("refused", func(t *testing.T) {
		e, h := reworkEnv(t)
		mark := e.logMark()
		if code, _, body := serialAction[reworkCancelConfirm](t, h, reworkCancelPath, cancelForm(identityTestID, "")); code != http.StatusConflict {
			t.Fatalf("cancel without a rework = %d %s", code, body)
		}
		e.wantLogSince(mark)
	})
}

func TestSerialAbandonWritesRunLog(t *testing.T) {
	t.Run("pending", func(t *testing.T) {
		e, h := reworkEnv(t)
		l, _ := serialBegin(t, e.ledger(), "R")
		e.seed(l)
		mark := e.logMark()
		facts := askAbandon(t, h, "R")
		e.wantLogSince(mark)
		answerDone[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "R", facts.Token))
		e.wantLogSince(mark, "已放棄 R 側的那一筆，流水號 4 已作廢")
	})
	t.Run("pending on both sides", func(t *testing.T) {
		e, h := reworkEnv(t)
		l, _ := identityPendingFlashed(t, e.ledger(), "L", "讀回未完成")
		l, _ = serialBegin(t, l, "R")
		e.seed(l)
		mark := e.logMark()
		facts := askAbandon(t, h, "R")
		e.wantLogSince(mark)
		answerDone[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "R", facts.Token))
		e.wantLogSince(mark, "已放棄 R 側的那一筆，流水號 4 已作廢，L 側同一號尚未確認的那一筆一併清掉")
	})
	t.Run("cancels rework", func(t *testing.T) {
		e, h := reworkEnv(t)
		startReworkConfirmed(t, h, 2)
		e.flashFails("L", e.record(2, "L"))
		mark := e.logMark()
		facts := askAbandon(t, h, "L")
		e.wantLogSince(mark)
		answerDone[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", facts.Token))
		e.wantLogSince(mark, "已放棄 L 側的那一筆，流水號 4 已作廢，重工已取消（舊號 2、新號 4）")
	})
	t.Run("refused", func(t *testing.T) {
		e, h := reworkEnv(t)
		mark := e.logMark()
		if code, _, body := serialAction[serialAbandonConfirm](t, h, abandonPath, abandonForm(identityTestID, "L", "")); code != http.StatusConflict {
			t.Fatalf("abandon without a pending = %d %s", code, body)
		}
		e.wantLogSince(mark)
	})
}
