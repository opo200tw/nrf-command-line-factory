package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errSerialActionConfirm = errors.New("需要確認")

func serialConfirmToken(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:8])
}

type serialActionResponse[T any] struct {
	Status  string    `json:"status"`
	Confirm *T        `json:"confirm,omitempty"`
	State   *snapshot `json:"state,omitempty"`
}

type reworkStartConfirm struct {
	Old           uint64 `json:"old"`
	New           uint64 `json:"new"`
	OldDoneL      bool   `json:"oldDoneL"`
	OldDoneR      bool   `json:"oldDoneR"`
	OldVoid       bool   `json:"oldVoid"`
	OldUnrecorded bool   `json:"oldUnrecorded"`
	Token         string `json:"token"`
}

type serialActionPending struct {
	Side    string `json:"side"`
	Flashed bool   `json:"flashed"`
}

type reworkCancelConfirm struct {
	Old      uint64                `json:"old"`
	New      uint64                `json:"new"`
	DoneL    bool                  `json:"doneL"`
	DoneR    bool                  `json:"doneR"`
	Pending  []serialActionPending `json:"pending,omitempty"`
	VoidsNew bool                  `json:"voidsNew"`
	OldVoid  bool                  `json:"oldVoid"`
	Token    string                `json:"token"`
}

type serialAbandonConfirm struct {
	Side          string `json:"side"`
	Serial        uint64 `json:"serial"`
	Flashed       bool   `json:"flashed"`
	CancelsRework bool   `json:"cancelsRework"`
	OtherPending  bool   `json:"otherPending"`
	OtherFlashed  bool   `json:"otherFlashed"`
	OtherDone     bool   `json:"otherDone"`
	Token         string `json:"token"`
}

func otherSerialSide(side string) string {
	if side == "L" {
		return "R"
	}
	return "L"
}

// Callers hold sp.mu.
func (sp *serialProject) pendingFlashedLocked(l serialLedger, side string) (serialPending, bool, bool) {
	p, ok := l.Pending[side]
	return p, ok, ok && (p.Flashed || sp.flashed[serialUse{side, p.Serial}])
}

func pendingSides(l serialLedger) string {
	var parts []string
	for _, side := range []string{"L", "R"} {
		if p, ok := l.Pending[side]; ok {
			parts = append(parts, fmt.Sprintf("%s 側流水號 %d", side, p.Serial))
		}
	}
	return strings.Join(parts, "、")
}

// The question and the answer are compared under the same lock as the save,
// so a token for facts that have changed since is asked again instead of
// applied. The in-process flashed marks of a serial voided here are kept: the
// serial may still be on a board.
func (sp *serialProject) confirmed(token string, plan func(l serialLedger) (serialLedger, string, error)) (serialLedger, error) {
	return sp.apply(false, func(l serialLedger) (serialLedger, error) {
		next, want, err := plan(l)
		if err != nil {
			return l, err
		}
		if token != want {
			return l, errSerialActionConfirm
		}
		return next, nil
	})
}

func (a *app) serialActionForm(w http.ResponseWriter, r *http.Request, fields ...string) (projectCounts, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return projectCounts{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	err := r.ParseMultipartForm(4096)
	if errors.Is(err, http.ErrNotMultipart) {
		err = r.ParseForm()
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return projectCounts{}, false
	}
	for _, key := range append([]string{"project", "confirm"}, fields...) {
		if len(r.PostForm[key]) > 1 {
			writeError(w, http.StatusBadRequest, "欄位 "+key+" 重複")
			return projectCounts{}, false
		}
	}
	target, problem := a.lookupProject(r.PostFormValue("project"))
	if problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return projectCounts{}, false
	}
	if target.identity == nil {
		writeError(w, http.StatusBadRequest, "此專案沒有裝置識別設定，不使用流水號")
		return projectCounts{}, false
	}
	return target, true
}

// Busy is held for the whole check and save, as for the start serial, so no
// flash can begin between them.
func runSerialAction[T any](a *app, w http.ResponseWriter, target projectCounts, what string, act func(sp *serialProject, facts **T) error, refuse func(sp *serialProject, l serialLedger, err error) (int, string)) {
	sp := a.serialProject(target.id)
	if sp == nil {
		writeError(w, http.StatusConflict, "配號紀錄沒有開啟，無法"+what)
		return
	}
	gen, ok := a.beginFlash()
	if !ok {
		writeError(w, http.StatusConflict, a.refusalMessage("燒錄進行中，無法"+what))
		return
	}
	var facts *T
	err := func() error {
		defer a.clearBusy(gen)
		return act(sp, &facts)
	}()
	switch {
	case errors.Is(err, errSerialActionConfirm):
		writeJSON(w, http.StatusOK, serialActionResponse[T]{Status: "confirm", Confirm: facts})
	case err != nil:
		l, _ := sp.current()
		code, message := refuse(sp, l, err)
		if message == "" {
			code, message = http.StatusConflict, "無法"+what+"："+err.Error()
		}
		writeError(w, code, message)
	default:
		state := a.currentSnapshot()
		writeJSON(w, http.StatusOK, serialActionResponse[T]{Status: "done", State: &state})
	}
}

func (a *app) handleReworkStart(w http.ResponseWriter, r *http.Request) {
	target, ok := a.serialActionForm(w, r, "old")
	if !ok {
		return
	}
	old, err := strconv.ParseUint(strings.TrimSpace(r.PostFormValue("old")), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "舊流水號必須是 0 以上的整數")
		return
	}
	token := r.PostFormValue("confirm")
	runSerialAction(a, w, target, "開始重工", func(sp *serialProject, facts **reworkStartConfirm) error {
		_, err := sp.confirmed(token, func(l serialLedger) (serialLedger, string, error) {
			if old > serialLimit(sp.limit) {
				return l, "", errSerialOutOfRange
			}
			next, serial, err := l.startRework(old, sp.limit)
			if err != nil {
				return l, "", err
			}
			f := &reworkStartConfirm{Old: old, New: serial, OldDoneL: l.doneOn(old, "L"), OldDoneR: l.doneOn(old, "R"), OldVoid: l.voided(old)}
			f.OldUnrecorded = !f.OldDoneL && !f.OldDoneR && !f.OldVoid
			f.Token = serialConfirmToken(fmt.Sprintf("action=rework-start;project=%s;old=%d;new=%d;doneL=%t;doneR=%t;void=%t;unrecorded=%t",
				sp.id, f.Old, f.New, f.OldDoneL, f.OldDoneR, f.OldVoid, f.OldUnrecorded))
			*facts = f
			return next, f.Token, nil
		})
		return err
	}, func(sp *serialProject, l serialLedger, err error) (int, string) {
		switch {
		case errors.Is(err, errSerialOutOfRange):
			return http.StatusBadRequest, fmt.Sprintf("舊流水號超出上限 %d", serialLimit(sp.limit))
		case errors.Is(err, errSerialReworkActive) && l.Rework != nil:
			return http.StatusConflict, fmt.Sprintf("重工進行中（舊號 %d、新號 %d），同時只能有一個重工；請先完成或取消這一個", l.Rework.Old, l.Rework.New)
		case errors.Is(err, errSerialPendingActive):
			return http.StatusConflict, pendingSides(l) + " 上一筆沒有完成，不能開始重工；請先完成那一片或放棄那一筆"
		case errors.Is(err, errSerialStartUnset):
			return http.StatusConflict, "尚未設定起始流水號，請先設定後再開始重工"
		case errors.Is(err, errSerialsExhausted):
			return http.StatusConflict, fmt.Sprintf("流水號已用盡（上限 %d），無法配發重工的新號", serialLimit(sp.limit))
		}
		return 0, ""
	})
}

func (a *app) handleReworkCancel(w http.ResponseWriter, r *http.Request) {
	target, ok := a.serialActionForm(w, r)
	if !ok {
		return
	}
	token := r.PostFormValue("confirm")
	runSerialAction(a, w, target, "取消重工", func(sp *serialProject, facts **reworkCancelConfirm) error {
		_, err := sp.confirmed(token, func(l serialLedger) (serialLedger, string, error) {
			next, err := l.cancelRework(time.Now())
			if err != nil {
				return l, "", err
			}
			rw := l.Rework
			f := &reworkCancelConfirm{Old: rw.Old, New: rw.New, DoneL: l.doneOn(rw.New, "L"), DoneR: l.doneOn(rw.New, "R"), VoidsNew: next.voided(rw.New), OldVoid: l.voided(rw.Old)}
			var b strings.Builder
			fmt.Fprintf(&b, "action=rework-cancel;project=%s;old=%d;new=%d;doneL=%t;doneR=%t", sp.id, f.Old, f.New, f.DoneL, f.DoneR)
			for _, side := range []string{"L", "R"} {
				if p, has, flashed := sp.pendingFlashedLocked(l, side); has && p.Serial == rw.New {
					f.Pending = append(f.Pending, serialActionPending{Side: side, Flashed: flashed})
					fmt.Fprintf(&b, ";pending=%s:%t", side, flashed)
				}
			}
			fmt.Fprintf(&b, ";voidsNew=%t;oldVoid=%t", f.VoidsNew, f.OldVoid)
			f.Token = serialConfirmToken(b.String())
			*facts = f
			return next, f.Token, nil
		})
		return err
	}, func(_ *serialProject, _ serialLedger, err error) (int, string) {
		if errors.Is(err, errSerialNoRework) {
			return http.StatusConflict, "沒有進行中的重工"
		}
		return 0, ""
	})
}

func (a *app) handleSerialAbandon(w http.ResponseWriter, r *http.Request) {
	target, ok := a.serialActionForm(w, r, "side")
	if !ok {
		return
	}
	side := strings.ToUpper(strings.TrimSpace(r.PostFormValue("side")))
	if !validSerialSide(side) {
		writeError(w, http.StatusBadRequest, "請選擇 L 或 R")
		return
	}
	token := r.PostFormValue("confirm")
	runSerialAction(a, w, target, "放棄這一筆", func(sp *serialProject, facts **serialAbandonConfirm) error {
		_, err := sp.confirmed(token, func(l serialLedger) (serialLedger, string, error) {
			next, err := l.abandonPending(side, time.Now())
			if err != nil {
				return l, "", err
			}
			p, _, flashed := sp.pendingFlashedLocked(l, side)
			other := otherSerialSide(side)
			f := &serialAbandonConfirm{Side: side, Serial: p.Serial, Flashed: flashed, CancelsRework: l.Rework != nil && l.Rework.New == p.Serial, OtherDone: l.doneOn(p.Serial, other)}
			if q, has, otherFlashed := sp.pendingFlashedLocked(l, other); has && q.Serial == p.Serial {
				f.OtherPending, f.OtherFlashed = true, otherFlashed
			}
			f.Token = serialConfirmToken(fmt.Sprintf("action=abandon;project=%s;side=%s;serial=%d;flashed=%t;cancelsRework=%t;otherPending=%t;otherFlashed=%t;otherDone=%t",
				sp.id, f.Side, f.Serial, f.Flashed, f.CancelsRework, f.OtherPending, f.OtherFlashed, f.OtherDone))
			*facts = f
			return next, f.Token, nil
		})
		return err
	}, func(_ *serialProject, _ serialLedger, err error) (int, string) {
		if errors.Is(err, errSerialNotPending) {
			return http.StatusConflict, side + " 側沒有尚未確認的那一筆"
		}
		return 0, ""
	})
}
