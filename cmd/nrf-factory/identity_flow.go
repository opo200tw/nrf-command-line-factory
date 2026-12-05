package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
)

const (
	identityStatusShared    = "shared"
	identityStatusHasRecord = "hasRecord"

	// The hint has to show well before a retry's begin is refused for size,
	// which happens past maxSerialLedgerBytes-serialLedgerReserve; 1 MiB is about
	// 16,000 pairs at 64 bytes each (TestSerialLedgerPairSize).
	serialLedgerWarnBytes = maxSerialLedgerBytes - 1<<20

	// MoveFileExW and CreateFileW without the \\?\ prefix fail past MAX_PATH
	// (260 UTF-16 units including the terminating NUL); serial_ledger_windows.go
	// calls both on the raw path.
	windowsMaxPath = 259
	// os.CreateTemp fills the * with a decimal uint32.
	serialTempMaxDigits = "4294967295"

	serialStartedReason = "燒錄指令已開始，尚未得到結果"
)

var serialPathOS = runtime.GOOS

type serialBook struct {
	store    *serialStore
	projects map[string]*serialProject
}

type serialProject struct {
	mu      sync.Mutex
	id      string
	limit   uint64
	store   *serialStore
	problem string
	loaded  bool
	loadErr string
	ledger  serialLedger
	size    int64
	view    atomic.Pointer[serialSummary]
}

type serialPendingView struct {
	Side    string    `json:"side"`
	Serial  uint64    `json:"serial"`
	Started time.Time `json:"started"`
	Reason  string    `json:"reason"`
	Flashed bool      `json:"flashed"`
}

type serialReworkView struct {
	Old   uint64 `json:"old"`
	New   uint64 `json:"new"`
	DoneL bool   `json:"doneL"`
	DoneR bool   `json:"doneR"`
}

type serialSummary struct {
	Ready       bool                `json:"ready"`
	Start       *uint64             `json:"start,omitempty"`
	Limit       uint64              `json:"limit"`
	NextL       *uint64             `json:"nextL,omitempty"`
	NextR       *uint64             `json:"nextR,omitempty"`
	Pending     []serialPendingView `json:"pending,omitempty"`
	Rework      *serialReworkView   `json:"rework,omitempty"`
	Problem     string              `json:"problem,omitempty"`
	FileWarning string              `json:"fileWarning,omitempty"`
}

type identityCheck struct {
	IdentityStatus  string `json:"identityStatus,omitempty"`
	IdentityMessage string `json:"identityMessage,omitempty"`
}

type inspectResponse struct {
	inspectResult
	identityCheck
}

// An invalid file gets no identity status: the side check already reports it.
func checkSharedFile(firmware io.Reader, spec *identitySpec) identityCheck {
	img, err := parseIntelHex(firmware)
	if err != nil {
		return identityCheck{}
	}
	if identityRangeHasData(img, spec.address, len(spec.template)) {
		return identityCheck{IdentityStatus: identityStatusHasRecord, IdentityMessage: errIdentityNotSharedFile.Error()}
	}
	return identityCheck{IdentityStatus: identityStatusShared}
}

func serialPathProblem(goos, dir, projectID string) string {
	if goos != "windows" {
		return ""
	}
	longest := dir + `\.` + projectID + serialLedgerExt + "." + serialTempMaxDigits + ".tmp"
	n := len(utf16.Encode([]rune(longest)))
	if n <= windowsMaxPath {
		return ""
	}
	return fmt.Sprintf("配號紀錄檔的路徑過長（存檔時最長 %d 個字元，Windows 上限 %d）：%s；此專案不能燒錄，請工程人員把狀態目錄改到較短的路徑", n, windowsMaxPath, filepath.Join(dir, projectID+serialLedgerExt))
}

// The directory is opened only when some identity project has a ledger path
// that fits, so a station without one never creates the directory or the
// lock. The store is kept on the app for the whole process: the lock is
// released when its file is collected.
func (a *app) attachSerials(state string, stateErr error, out io.Writer) {
	a.mu.Lock()
	var targets []project
	for _, p := range a.projects {
		if p.identity != nil {
			targets = append(targets, p.project)
		}
	}
	a.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	book := &serialBook{projects: make(map[string]*serialProject, len(targets))}
	problems := serialCaseCollisions(targets)
	if stateErr != nil {
		for _, p := range targets {
			if problems[p.id] == "" {
				problems[p.id] = "無法取得狀態目錄，有裝置識別設定的專案不能燒錄：" + stateErr.Error()
			}
		}
	} else {
		dir := filepath.Join(state, serialsDirName)
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		usable := false
		for _, p := range targets {
			if problems[p.id] == "" {
				problems[p.id] = serialPathProblem(serialPathOS, dir, p.id)
			}
			usable = usable || problems[p.id] == ""
		}
		problem := ""
		if usable {
			store, err := openSerialStore(dir)
			switch {
			case errors.Is(err, errSerialLockHeld):
				problem = "配號紀錄目錄 " + dir + " 正由另一個 nrf-factory 使用，這個程式內有裝置識別設定的專案不能燒錄；請關閉另一個程式後重新啟動"
			case err != nil:
				problem = "無法開啟配號紀錄目錄，有裝置識別設定的專案不能燒錄：" + err.Error()
			default:
				book.store = store
			}
		}
		for _, p := range targets {
			if problems[p.id] == "" {
				problems[p.id] = problem
			}
		}
	}
	for _, p := range targets {
		sp := &serialProject{id: p.id, limit: p.identity.serialMax(), store: book.store, problem: problems[p.id]}
		sp.mu.Lock()
		message := sp.ensureLoadedLocked()
		sp.mu.Unlock()
		if message != "" {
			fmt.Fprintf(out, "專案 %s：%s\n", p.name, message)
		}
		book.projects[p.id] = sp
	}
	a.mu.Lock()
	a.serials = book
	a.mu.Unlock()
}

// Ledger files are named by project id, and Windows and macOS file systems
// are usually case-insensitive, so ids differing only in case would share one
// ledger file and the later save would overwrite the other's serials.
func serialCaseCollisions(targets []project) map[string]string {
	groups := make(map[string][]string, len(targets))
	for _, p := range targets {
		key := strings.ToLower(p.id)
		groups[key] = append(groups[key], p.id)
	}
	problems := make(map[string]string, len(targets))
	for _, ids := range groups {
		if len(ids) < 2 {
			continue
		}
		message := "專案 id " + strings.Join(ids, "、") + " 只差在大小寫，在不分大小寫的磁碟上會共用同一份配號紀錄檔，這些專案都不能燒錄；請工程人員把專案資料夾改成不只差在大小寫的名稱"
		for _, id := range ids {
			problems[id] = message
		}
	}
	return problems
}

func (a *app) serialProject(projectID string) *serialProject {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.serials == nil {
		return nil
	}
	return a.serials.projects[projectID]
}

func serialLoadMessage(err error) string {
	return "配號紀錄檔無法使用，此專案不能燒錄：" + err.Error() + "；請聯絡工程人員"
}

func (sp *serialProject) ensureLoadedLocked() string {
	if sp.problem != "" {
		sp.publishLocked()
		return sp.problem
	}
	if !sp.loaded {
		l, err := sp.store.load(sp.id)
		if err != nil {
			sp.loadErr = serialLoadMessage(err)
			sp.publishLocked()
			return sp.loadErr
		}
		sp.ledger, sp.loaded, sp.loadErr = l, true, ""
		sp.size = sp.fileSize()
		sp.publishLocked()
	}
	return ""
}

func (sp *serialProject) fileSize() int64 {
	path, err := sp.store.path(sp.id)
	if err != nil {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

func (sp *serialProject) current() (serialLedger, string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if message := sp.ensureLoadedLocked(); message != "" {
		return serialLedger{}, message
	}
	return sp.ledger, ""
}

// Every call saves, even when the event leaves the ledger as it was: a
// re-reserve must still pass the size check that guarantees its adoptSucceed
// will fit (design 5.5).
func (sp *serialProject) apply(beforeFlash bool, event func(serialLedger) (serialLedger, error)) (serialLedger, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if message := sp.ensureLoadedLocked(); message != "" {
		return serialLedger{}, errors.New(message)
	}
	next, err := event(sp.ledger)
	if err != nil {
		return sp.ledger, err
	}
	save := sp.store.save
	if beforeFlash {
		save = sp.store.saveBeforeFlash
	}
	if err := save(sp.id, next); err != nil {
		return sp.ledger, err
	}
	sp.ledger = next
	sp.size = sp.fileSize()
	sp.publishLocked()
	return next, nil
}

// An entry an earlier attempt already marked keeps the reason that attempt
// ended with.
func (sp *serialProject) markFlashed(side string, serial uint64) error {
	if l, problem := sp.current(); problem == "" {
		if p, ok := l.Pending[side]; ok && p.Serial == serial && p.Flashed {
			return nil
		}
	}
	_, err := sp.apply(false, func(l serialLedger) (serialLedger, error) {
		return l.unconfirmed(side, serial, serialStartedReason)
	})
	return err
}

func (l serialLedger) planned(side string, limit uint64) (uint64, error) {
	if p, ok := l.Pending[side]; ok {
		return p.Serial, nil
	}
	return l.serialFor(side, limit)
}

func (sp *serialProject) publishLocked() {
	s := &serialSummary{Limit: serialLimit(sp.limit)}
	switch {
	case sp.problem != "":
		s.Problem = sp.problem
	case !sp.loaded:
		s.Problem = sp.loadErr
	default:
		l := sp.ledger
		s.Start = clonePtr(l.Start)
		s.Ready = l.Start != nil
		if l.Start != nil {
			if n, err := l.planned("L", sp.limit); err == nil {
				s.NextL = &n
			}
			if n, err := l.planned("R", sp.limit); err == nil {
				s.NextR = &n
			}
		}
		for _, side := range []string{"L", "R"} {
			if p, ok := l.Pending[side]; ok {
				s.Pending = append(s.Pending, serialPendingView{Side: side, Serial: p.Serial, Started: p.Started, Reason: p.Reason, Flashed: p.Flashed})
			}
		}
		if r := l.Rework; r != nil {
			s.Rework = &serialReworkView{Old: r.Old, New: r.New, DoneL: l.doneOn(r.New, "L"), DoneR: l.doneOn(r.New, "R")}
		}
		if sp.size >= serialLedgerWarnBytes {
			s.FileWarning = fmt.Sprintf("配號紀錄檔接近大小上限（%.1f MiB，上限 %d MiB）；請工程人員封存這個檔案，再以大於所有已用號碼的起始流水號重新開始",
				float64(sp.size)/(1<<20), maxSerialLedgerBytes>>20)
		}
	}
	sp.view.Store(s)
}

// Only void serials are walked, along both replacements and From links, so no
// usable serial other than the rework's old one is ever reached (design 7.2).
func (l serialLedger) reworkLinked(serial uint64) bool {
	r := l.Rework
	if r == nil || !l.voided(serial) {
		return false
	}
	seen := map[uint64]bool{r.Old: true}
	queue := []uint64{r.Old}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		var next []uint64
		next = append(next, l.Void[n].Replacements...)
		if from := l.Void[n].From; from != nil {
			next = append(next, *from)
		}
		for m, v := range l.Void {
			if slices.Contains(v.Replacements, n) || v.From != nil && *v.From == n {
				next = append(next, m)
			}
		}
		for _, m := range next {
			if seen[m] || !l.voided(m) {
				continue
			}
			if m == serial {
				return true
			}
			seen[m] = true
			queue = append(queue, m)
		}
	}
	return false
}

type chipKind int

const (
	kindUnreadable chipKind = iota
	kindBlank
	kindPending
	kindReworkBoard
	kindNextSame
	kindReflash
	kindAdopt
)

type chipDecision struct {
	kind    chipKind
	serial  uint64
	blocked string
	readErr error
}

func (d chipDecision) assigns() bool {
	return d.kind != kindReflash && d.kind != kindAdopt
}

// Steps 1 to 7 of design 6.5 are decided before reserve is tried: reserve
// checks "pending on any side" before "done on this side", so it alone would
// send a board whose own side is done to step 8.
func classifyChip(spec *identitySpec, l serialLedger, side string, limit uint64, chip []byte, readErr error) chipDecision {
	if readErr != nil {
		return chipDecision{kind: kindUnreadable, readErr: readErr}
	}
	got, err := spec.parseRecord(chip)
	if err != nil {
		return chipDecision{kind: kindUnreadable, readErr: err}
	}
	if !got.checksumOK || !got.templateOK {
		return chipDecision{kind: kindBlank}
	}
	if got.side == "" || !got.serialOK {
		return chipDecision{blocked: "板子上的裝置識別紀錄無法判定側別或流水號，未燒錄"}
	}
	s := got.serial
	if got.side != side {
		return chipDecision{blocked: fmt.Sprintf("板子上已有 %s 側的流水號 %d，與選擇的 %s 側不符，未燒錄", got.side, s, side)}
	}
	pending, hasPending := l.Pending[side]
	if r := l.Rework; r != nil {
		switch {
		case s == r.Old || l.reworkLinked(s):
			return chipDecision{kind: kindReworkBoard, serial: s}
		case s == r.New && hasPending && pending.Serial == s:
			return chipDecision{kind: kindPending, serial: s}
		case s == r.New && l.doneOn(s, side):
			return chipDecision{kind: kindReflash, serial: s}
		case s == r.New:
			return chipDecision{kind: kindNextSame, serial: s}
		}
		return chipDecision{blocked: fmt.Sprintf("重工進行中（舊號 %d、新號 %d），這片板子上是流水號 %d，請放上重工的板子，或先取消重工", r.Old, r.New, s)}
	}
	if hasPending && pending.Serial == s {
		return chipDecision{kind: kindPending, serial: s}
	}
	if l.voided(s) {
		return chipDecision{blocked: voidBlockedMessage(l, s)}
	}
	if l.doneOn(s, side) {
		return chipDecision{kind: kindReflash, serial: s}
	}
	if _, err := l.reserve(side, s, limit, time.Now()); errors.Is(err, errSerialAdoptPending) || errors.Is(err, errSerialAdoptRework) {
		if next, err := l.planned(side, limit); err == nil && next == s {
			return chipDecision{kind: kindNextSame, serial: s}
		}
		other := "另一"
		for _, o := range []string{"L", "R"} {
			if p, ok := l.Pending[o]; ok && o != side && p.Serial == s {
				other = o
			}
		}
		return chipDecision{blocked: fmt.Sprintf("板子上的流水號 %d 正由 %s 側上一筆使用中，未燒錄；請先完成或放棄 %s 側那一筆再燒", s, other, other)}
	}
	return chipDecision{kind: kindAdopt, serial: s}
}

func voidBlockedMessage(l serialLedger, s uint64) string {
	message := fmt.Sprintf("板子上的流水號 %d 已作廢", s)
	var notes []string
	if from := l.Void[s].From; from != nil {
		notes = append(notes, fmt.Sprintf("重工 %d 時配的新號", *from))
	}
	if replacements := l.Void[s].Replacements; len(replacements) > 0 {
		parts := make([]string, len(replacements))
		for i, r := range replacements {
			parts[i] = fmt.Sprint(r)
		}
		notes = append(notes, "重工改配 "+strings.Join(parts, "、"))
	}
	if len(notes) > 0 {
		message += "（" + strings.Join(notes, "；") + "）"
	}
	message += "，未燒錄；"
	old := s
	if root, ok := l.liveReworkSource(s); ok {
		old = root
	}
	if len(l.Pending) > 0 {
		var pending []string
		for _, side := range []string{"L", "R"} {
			if p, ok := l.Pending[side]; ok {
				pending = append(pending, fmt.Sprintf("%s 側流水號 %d", side, p.Serial))
			}
		}
		return message + fmt.Sprintf("這片板子要再用，請先完成 %s 那一片或放棄那一筆，再以 %d 為舊號開始重工", strings.Join(pending, "、"), old)
	}
	return message + fmt.Sprintf("這片板子要再用，請以 %d 為舊號開始重工", old)
}

func beginRefusal(err error, side string, l serialLedger, limit uint64) string {
	switch {
	case errors.Is(err, errSerialsExhausted):
		return fmt.Sprintf("流水號已用盡（上限 %d），無法為 %s 側配發新的流水號，未燒錄", serialLimit(limit), side)
	case errors.Is(err, errSerialReworkSideDone):
		return fmt.Sprintf("重工進行中（舊號 %d、新號 %d），%s 側已用新號燒錄成功，請燒另一側或取消重工；未燒錄", l.Rework.Old, l.Rework.New, side)
	case errors.Is(err, errSerialStartUnset):
		return "尚未設定起始流水號，請先設定後再燒錄"
	case errors.Is(err, errSerialPendingConflict):
		return fmt.Sprintf("%s 側上一筆的流水號與這次要配的號不同，請先完成或放棄那一筆；未燒錄", side)
	case errors.Is(err, errSerialLedgerTooLarge):
		return "配號紀錄檔已接近大小上限，無法再記下新的一筆，未燒錄；請工程人員封存配號紀錄檔，再以大於所有已用號碼的起始流水號重新開始"
	}
	return "配號紀錄寫不進磁碟，未燒錄：" + err.Error()
}

type identityOutcome struct {
	message   string
	success   bool
	credit    bool
	cause     error
	note      string
	untouched bool
	priorRan  bool
}

func (sp *serialProject) pendingFlashed(side string) bool {
	l, problem := sp.current()
	p, ok := l.Pending[side]
	return problem == "" && ok && p.Flashed
}

func (a *app) logIdentity(output io.Writer, message string) {
	_, _ = io.WriteString(output, message+"\n")
	fmt.Fprintln(a.runLog, "燒錄前讀取："+logSafe(message))
}

// A chip that already carries the serial to use must get that same serial
// from begin (design 6.5 step 8), or the board would end up with two serials.
func (a *app) assignSerial(sp *serialProject, side string, d chipDecision) (uint64, *identityOutcome) {
	var n uint64
	l, err := sp.apply(true, func(l serialLedger) (serialLedger, error) {
		out, got, err := l.begin(side, sp.limit, "燒錄開始", time.Now())
		n = got
		return out, err
	})
	if err != nil {
		return 0, &identityOutcome{message: beginRefusal(err, side, l, sp.limit)}
	}
	if (d.kind == kindPending || d.kind == kindNextSame) && n != d.serial {
		out := a.identityFailure(sp, true, side, n, fmt.Sprintf("晶片上是流水號 %d（%s 側），配號紀錄配出的卻是 %d，未燒錄", d.serial, side, n), nil, "")
		return 0, &out
	}
	return n, nil
}

func (a *app) runIdentityFlash(ctx context.Context, output io.Writer, target projectCounts, sp *serialProject, side string, shared []byte, trace *programTrace) identityOutcome {
	spec := target.identity
	command := a.currentCommand()
	jlink, err := a.waitForOneJLink(ctx, command, output, a.writesHalted)
	if err != nil {
		return identityOutcome{cause: err, untouched: true, priorRan: sp.pendingFlashed(side)}
	}
	chip, readErr := readChipBytes(ctx, a.run, command, jlink, spec.address, len(spec.template))
	if ctx.Err() != nil {
		return identityOutcome{cause: ctx.Err(), untouched: true, priorRan: sp.pendingFlashed(side)}
	}
	ledger, problem := sp.current()
	if problem != "" {
		return identityOutcome{message: problem}
	}
	d := classifyChip(spec, ledger, side, sp.limit, chip, readErr)
	if d.blocked != "" {
		return identityOutcome{message: d.blocked}
	}
	if d.kind == kindUnreadable {
		_, _ = io.WriteString(output, "燒錄前讀取："+d.readErr.Error()+"\n")
	}

	serial := d.serial
	switch {
	case d.assigns():
		n, refused := a.assignSerial(sp, side, d)
		if refused != nil {
			return *refused
		}
		serial = n
	case d.kind == kindAdopt:
		if _, err := sp.apply(true, func(l serialLedger) (serialLedger, error) {
			return l.reserve(side, serial, sp.limit, time.Now())
		}); err != nil {
			return identityOutcome{message: fmt.Sprintf("晶片上是流水號 %d（%s 側），不在本工站的配號紀錄中；保留清單寫不進磁碟，未燒錄：%v", serial, side, err)}
		}
	}

	switch d.kind {
	case kindUnreadable:
		a.logIdentity(output, fmt.Sprintf("燒錄前讀不到晶片上的裝置識別紀錄（讀取指令失敗），照配號紀錄使用流水號 %d（%s 側）", serial, side))
	case kindBlank:
		_, _ = fmt.Fprintf(output, "晶片上沒有裝置識別紀錄，配發流水號 %d（%s 側）\n", serial, side)
	case kindPending:
		a.logIdentity(output, fmt.Sprintf("晶片上是流水號 %d（%s 側），是上次沒有完成的那一號，接續燒錄", serial, side))
	case kindReworkBoard:
		a.logIdentity(output, fmt.Sprintf("晶片上是流水號 %d（%s 側），是重工的板子，改用重工的新號 %d", d.serial, side, serial))
	case kindNextSame:
		a.logIdentity(output, fmt.Sprintf("晶片上是流水號 %d（%s 側），正是這一側接下來要配的號，照配號紀錄使用這一號", serial, side))
	case kindReflash:
		a.logIdentity(output, fmt.Sprintf("晶片上是流水號 %d（%s 側），這一號的 %s 側已完成，沿用原號重燒，成功不計數", serial, side, side))
	case kindAdopt:
		a.logIdentity(output, fmt.Sprintf("晶片上是流水號 %d（%s 側），不在本工站的配號紀錄中，沿用這一號", serial, side))
	}

	fail := func(message string, cause error, reason string) identityOutcome {
		return a.identityFailure(sp, d.assigns(), side, serial, message, cause, reason)
	}

	address, record, err := spec.buildRecord(serial, side)
	if err != nil {
		return fail("產生裝置識別紀錄失敗："+err.Error(), nil, "")
	}
	if check, err := spec.parseRecord(record); err != nil || check.serial != serial || !check.serialOK || check.side != side || !check.checksumOK || !check.templateOK {
		return fail("產生的裝置識別紀錄自我檢查不符，未燒錄", nil, "")
	}
	if !d.assigns() && !bytes.Equal(record, chip) {
		return fail("產生的裝置識別紀錄與晶片上原有的不同，未燒錄", nil, "")
	}
	merged, err := mergeIdentityRecord(shared, address, record)
	if err != nil {
		return fail("產生暫存映像失敗："+err.Error(), nil, "")
	}
	if img, err := parseIntelHex(bytes.NewReader(merged)); err != nil {
		return fail("暫存映像無法解析："+err.Error(), nil, "")
	} else if result := sideResultFor(img, target.side); result.Status != sideStatusDetected || result.Side != side {
		return fail("暫存映像的側別判定與韌體不同，未燒錄", nil, "")
	}
	tempPath, err := writeTempFirmware(merged)
	if err != nil {
		return fail("無法建立暫存映像："+err.Error(), nil, "")
	}
	defer os.Remove(tempPath)

	trace.expect = jlink
	var markErr error
	if d.assigns() {
		trace.onRun = func() error {
			markErr = sp.markFlashed(side, serial)
			return markErr
		}
	}
	if err := a.programTraced(ctx, output, tempPath, target.eraseAll, trace); err != nil {
		if markErr != nil {
			return fail("配號紀錄寫不進磁碟，未燒錄："+markErr.Error(), nil, "")
		}
		if errors.Is(err, errJLinkChanged) {
			if !trace.ran {
				return fail("燒錄失敗："+err.Error()+"；這一筆沒有開始寫入", nil, "")
			}
			return fail("燒錄失敗："+err.Error()+"；先前的嘗試已執行燒錄指令，目標可能已被寫入", nil, serialReason("燒錄未完成："+err.Error()))
		}
		if !trace.ran {
			priorRan := sp.pendingFlashed(side)
			out := fail("", err, "")
			out.untouched, out.priorRan = true, priorRan
			return out
		}
		return fail("", err, serialReason("燒錄未完成："+err.Error()))
	}
	if trace.serial != jlink {
		return fail(fmt.Sprintf("燒錄步驟用的 J-Link %s 與燒錄前讀取的 %s 不同，未計數", trace.serial, jlink), nil, "讀回未完成")
	}

	readback, err := readChipBytes(ctx, a.run, command, jlink, address, len(record))
	if err != nil {
		return fail("燒錄完成，但讀回讀不到晶片上的裝置識別紀錄，未計數："+err.Error(), nil, "讀回未完成")
	}
	if !bytes.Equal(readback, record) {
		items := readbackMismatch(spec, readback, serial, side)
		return fail("燒錄完成，但讀回的裝置識別紀錄不符（"+items+"），未計數", nil, "讀回不符："+items)
	}

	now := time.Now()
	event := func(l serialLedger) (serialLedger, error) { return l.adoptSucceed(side, serial, now) }
	suffix := ""
	switch {
	case d.assigns():
		event = func(l serialLedger) (serialLedger, error) { return l.succeed(side, serial, now) }
	case d.kind == kindAdopt:
		suffix = "（沿用原號）"
	default:
		suffix = "（重燒，不計數）"
	}
	if _, err := sp.apply(false, event); err != nil {
		return fail("燒錄與讀回都相符，但配號紀錄寫不進磁碟，這一筆不計數："+err.Error(), nil, "讀回相符，配號紀錄寫不進磁碟")
	}
	return identityOutcome{
		success: true,
		credit:  d.kind != kindReflash,
		message: fmt.Sprintf("%s 側燒錄成功，流水號 %d%s", side, serial, suffix),
	}
}

// A reason is given only once this attempt's program step has run. Without
// one, abort decides from the entry's Flashed whether an earlier attempt or
// run may have written the board, and keeps the entry if so.
func (a *app) identityFailure(sp *serialProject, assigned bool, side string, serial uint64, message string, cause error, reason string) identityOutcome {
	out := identityOutcome{message: message, cause: cause}
	if !assigned {
		out.note = fmt.Sprintf("晶片上的流水號 %d 未記為完成", serial)
		return out
	}
	l, err := sp.apply(false, func(l serialLedger) (serialLedger, error) {
		if reason == "" {
			return l.abort(side, serial)
		}
		return l.unconfirmed(side, serial, reason)
	})
	if p, ok := l.Pending[side]; ok && p.Serial == serial {
		out.note = fmt.Sprintf("流水號 %d 保留給 %s 側", serial, side)
	} else if err == nil {
		out.note = fmt.Sprintf("流水號 %d 沒有使用", serial)
	}
	if err != nil {
		out.note += "；配號紀錄寫不進磁碟：" + err.Error()
	}
	out.note = strings.TrimPrefix(out.note, "；")
	return out
}

func readbackMismatch(spec *identitySpec, readback []byte, serial uint64, side string) string {
	got, err := spec.parseRecord(readback)
	if err != nil {
		return "長度"
	}
	var items []string
	if got.serial != serial || !got.serialOK {
		items = append(items, fmt.Sprintf("流水號：讀到 %d，應為 %d", got.serial, serial))
	}
	if got.side != side {
		items = append(items, "側別")
	}
	if !got.checksumOK {
		items = append(items, "檢查碼")
	}
	if !got.templateOK {
		items = append(items, "其餘位元組")
	}
	if len(items) == 0 {
		items = append(items, "內容")
	}
	return strings.Join(items, "、")
}

func writeTempFirmware(data []byte) (string, error) {
	temp, err := os.CreateTemp("", "nrf-factory-*.hex")
	if err != nil {
		return "", err
	}
	_, writeErr := temp.Write(data)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(temp.Name())
		return "", err
	}
	return temp.Name(), nil
}

func (a *app) serialFlashReady(projectID string) (*serialProject, string) {
	sp := a.serialProject(projectID)
	if sp == nil {
		return nil, "配號紀錄沒有開啟，此專案不能燒錄"
	}
	l, problem := sp.current()
	if problem != "" {
		return nil, problem
	}
	if l.Start == nil {
		return nil, "尚未設定起始流水號，請先設定後再燒錄"
	}
	return sp, ""
}

func (a *app) flashIdentity(w http.ResponseWriter, firmware io.Reader, target projectCounts, side, displayName, versionMessage string) {
	shared, err := io.ReadAll(firmware)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "無法讀取韌體檔案")
		return
	}
	if check := checkSharedFile(bytes.NewReader(shared), target.identity); check.IdentityStatus != identityStatusShared {
		message := check.IdentityMessage
		if message == "" {
			message = "韌體不是有效的 Intel HEX"
		}
		writeError(w, http.StatusBadRequest, message)
		return
	}
	sp, problem := a.serialFlashReady(target.id)
	if problem != "" {
		writeError(w, http.StatusConflict, problem)
		return
	}
	gen, ok := a.beginFlash()
	if !ok {
		writeError(w, http.StatusConflict, a.refusalMessage("已有燒錄工作進行中"))
		return
	}
	defer a.clearBusy(gen)
	marker := a.markInflight(target.name, side, displayName)
	handed := false
	defer func() {
		if !handed {
			marker.release()
		}
	}()

	stream := newEventWriter(w)
	a.setActiveStream(stream)
	defer func() {
		stream.finish()
		a.setActiveStream(nil)
	}()
	a.announceFlash(stream, target, side, displayName, versionMessage)

	ctx, cancel := a.opContext(flashTimeout)
	defer cancel()
	trace := &programTrace{}
	outcome := a.runIdentityFlash(ctx, stream, target, sp, side, shared, trace)
	_ = stream.flushPending()

	state := a.finishProjectFlash(gen, target.id, side, outcome.success && outcome.credit)
	message := outcome.message
	if outcome.success {
		fmt.Fprintln(a.runLog, "燒錄結果："+logSafe(message))
		marker.release()
		_ = stream.event("success", message, true, true, &state)
		return
	}
	if message == "" && outcome.cause != nil {
		message = flashFailureMessage(ctx, outcome.cause, target.id)
		if outcome.untouched {
			lead := ""
			switch {
			case errors.Is(ctx.Err(), context.DeadlineExceeded):
				lead = "燒錄逾時"
			case errors.Is(ctx.Err(), context.Canceled):
				lead = "燒錄已被強制中止"
			}
			if lead != "" && outcome.priorRan {
				message = lead + "，這一次沒有開始寫入；先前的嘗試可能已寫入目標"
			} else if lead != "" {
				message = lead + "，這一筆沒有開始寫入，目標沒有被改動"
			}
		}
	}
	if outcome.note != "" {
		message += "（" + outcome.note + "）"
	}
	fmt.Fprintln(a.runLog, "燒錄結果："+logSafe(message))
	handed = a.endFailedFlash(marker, trace.ran)
	_ = stream.event("error", message, true, false, &state)
}

type serialSkip struct {
	Count uint64 `json:"count"`
	First uint64 `json:"first"`
	Last  uint64 `json:"last"`
}

type serialStartPending struct {
	Side       string `json:"side"`
	Serial     uint64 `json:"serial"`
	Flashed    bool   `json:"flashed"`
	MayReissue bool   `json:"mayReissue"`
}

type serialStartConfirm struct {
	Start   uint64               `json:"start"`
	Pending []serialStartPending `json:"pending,omitempty"`
	Skip    *serialSkip          `json:"skip,omitempty"`
	Token   string               `json:"token"`
}

func (c *serialStartConfirm) digest() string {
	var b strings.Builder
	fmt.Fprintf(&b, "start=%d", c.Start)
	for _, p := range c.Pending {
		fmt.Fprintf(&b, ";pending=%s:%d:%t", p.Side, p.Serial, p.Flashed)
	}
	if s := c.Skip; s != nil {
		fmt.Fprintf(&b, ";skip=%d:%d:%d", s.Count, s.First, s.Last)
	}
	return serialConfirmToken(b.String())
}

func (l serialLedger) usedFrom(start uint64) *serialSkip {
	used := map[uint64]bool{}
	for n := range l.Done {
		used[n] = true
	}
	for n := range l.Void {
		used[n] = true
	}
	for n := range l.Hold {
		used[n] = true
	}
	if l.Rework != nil {
		used[l.Rework.New] = true
	}
	for n := range l.cancelledSources() {
		used[n] = true
	}
	var skip serialSkip
	for n := range used {
		if n < start {
			continue
		}
		if skip.Count == 0 || n < skip.First {
			skip.First = n
		}
		skip.Last = max(skip.Last, n)
		skip.Count++
	}
	if skip.Count == 0 {
		return nil
	}
	return &skip
}

type serialStartResponse struct {
	Status  string              `json:"status"`
	Confirm *serialStartConfirm `json:"confirm,omitempty"`
	State   *snapshot           `json:"state,omitempty"`
}

// Busy is held for the whole check and save, so no flash can begin between
// them and lose its pending entry to the new start.
func (a *app) handleSerialStart(w http.ResponseWriter, r *http.Request) {
	target, ok := a.serialActionForm(w, r, "此專案沒有裝置識別設定，不使用起始流水號", "start")
	if !ok {
		return
	}
	start, err := strconv.ParseUint(strings.TrimSpace(r.PostFormValue("start")), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "起始流水號必須是 0 以上的整數")
		return
	}
	sp := a.serialProject(target.id)
	if sp == nil {
		writeError(w, http.StatusConflict, "配號紀錄沒有開啟，無法設定起始流水號")
		return
	}
	gen, ok := a.beginFlash()
	if !ok {
		writeError(w, http.StatusConflict, a.refusalMessage("燒錄進行中，無法設定起始流水號"))
		return
	}
	facts, err := func() (*serialStartConfirm, error) {
		defer a.clearBusy(gen)
		return sp.setStart(start, r.PostFormValue("confirm"))
	}()
	switch {
	case errors.Is(err, errSerialConfirm):
		writeJSON(w, http.StatusOK, serialStartResponse{Status: "confirm", Confirm: facts})
	case errors.Is(err, errSerialOutOfRange):
		writeError(w, http.StatusBadRequest, fmt.Sprintf("起始流水號超出上限 %d", serialLimit(sp.limit)))
	case errors.Is(err, errSerialReworkActive):
		writeError(w, http.StatusConflict, "重工進行中，不能變更起始流水號")
	case err != nil:
		writeError(w, http.StatusConflict, "無法設定起始流水號："+err.Error())
	default:
		message := fmt.Sprintf("起始流水號仍為 %d，沒有變更", start)
		if facts != nil {
			message = fmt.Sprintf("起始流水號已設定為 %d", start)
			for _, p := range facts.Pending {
				message += fmt.Sprintf("，已清掉 %s 側尚未確認的那一筆（流水號 %d）", p.Side, p.Serial)
			}
		}
		a.logSerialOp(target, message)
		state := a.currentSnapshot()
		writeJSON(w, http.StatusOK, serialStartResponse{Status: "done", State: &state})
	}
}

var errSerialConfirm = errors.New("需要確認")

// The facts are recomputed under the lock and compared with the token of the
// question the operator answered; anything that changed since is asked again
// instead of applied.
func (sp *serialProject) setStart(start uint64, token string) (*serialStartConfirm, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if message := sp.ensureLoadedLocked(); message != "" {
		return nil, errors.New(message)
	}
	l := sp.ledger
	next, err := l.setStart(start, sp.limit)
	if err != nil {
		return nil, err
	}
	var facts *serialStartConfirm
	if l.Start == nil || *l.Start != start {
		facts = &serialStartConfirm{Start: start, Skip: l.usedFrom(start)}
		for _, side := range []string{"L", "R"} {
			if p, ok := l.Pending[side]; ok {
				facts.Pending = append(facts.Pending, serialStartPending{
					Side: side, Serial: p.Serial,
					Flashed:    p.Flashed,
					MayReissue: start <= p.Serial,
				})
			}
		}
		facts.Token = facts.digest()
		if (len(facts.Pending) > 0 || facts.Skip != nil) && token != facts.Token {
			return facts, errSerialConfirm
		}
	}
	if err := sp.store.save(sp.id, next); err != nil {
		return nil, err
	}
	sp.ledger = next
	sp.size = sp.fileSize()
	sp.publishLocked()
	return facts, nil
}
