package main

import (
	"encoding/csv"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A full 16 MiB ledger holds about 260,000 pairs (design 5.1); a CSV this long is about 90 MB.
const maxPairingSpan = 1_000_000

const (
	pairingPaired     = "paired"
	pairingOnlyL      = "onlyL"
	pairingOnlyR      = "onlyR"
	pairingMissing    = "missing"
	pairingVoid       = "void"
	pairingUnfinished = "unfinished"
)

const (
	pairingDuplicateNote = "同一個流水號的同一側不會配出第二次，所以配號紀錄內沒有重複：這是配號時擋下的，不是事後偵測的；實體上的重複程式看不到。"
	pairingReflashNote   = "重燒已完成的板子不改配號紀錄，所以成對核對與匯出看不到重燒，只有記錄檔有。"
)

const (
	pairingSourceChip    = "晶片上已有"
	pairingSourceStation = "本工站配號"
)

var (
	errPairingRangeReversed = errors.New("pairing range starts after it ends")
	errPairingRangeTooWide  = errors.New("pairing range is too wide")
)

var pairingStatusText = map[string]string{
	pairingPaired:     "成對",
	pairingOnlyL:      "只有 L",
	pairingOnlyR:      "只有 R",
	pairingMissing:    "缺號",
	pairingVoid:       "作廢",
	pairingUnfinished: "未完成",
}

const pairingCSVBOM = "\xef\xbb\xbf"

var pairingCSVHeader = []string{"流水號", "L 時間", "L 來源", "R 時間", "R 來源", "狀態", "改配的新號"}

type pairingSummary struct {
	Paired     uint64 `json:"paired"`
	OnlyL      uint64 `json:"onlyL"`
	OnlyR      uint64 `json:"onlyR"`
	Missing    uint64 `json:"missing"`
	Void       uint64 `json:"void"`
	Unfinished uint64 `json:"unfinished"`
}

// A paired range appears only when a side came from the chip, so every
// adopted serial can be found in the list.
type pairingException struct {
	From                uint64   `json:"from"`
	To                  uint64   `json:"to"`
	Status              string   `json:"status"`
	Replacements        []uint64 `json:"replacements,omitempty"`
	Chip                string   `json:"chip,omitempty"`
	OtherSideUnfinished bool     `json:"otherSideUnfinished,omitempty"`
}

type pairingReport struct {
	From       uint64             `json:"from"`
	To         uint64             `json:"to"`
	Summary    pairingSummary     `json:"summary"`
	Exceptions []pairingException `json:"exceptions"`
}

type pairingEntry struct {
	status              string
	replacements        []uint64
	chip                string
	otherSideUnfinished bool
}

func (l serialLedger) unfinishedOn(serial uint64, side string) bool {
	p, ok := l.Pending[side]
	return ok && p.Serial == serial || l.heldOn(serial, side) || l.Rework != nil && l.Rework.New == serial
}

func (l serialLedger) pairingEntry(serial uint64) pairingEntry {
	d := l.Done[serial]
	e := pairingEntry{chip: d.Chip}
	if v, ok := l.Void[serial]; ok {
		e.status = pairingVoid
		e.replacements = v.Replacements
		return e
	}
	_, held := l.Hold[serial]
	switch {
	case d.L != nil && d.R != nil:
		e.status = pairingPaired
	case d.L != nil:
		e.status = pairingOnlyL
		e.otherSideUnfinished = l.unfinishedOn(serial, "R")
	case d.R != nil:
		e.status = pairingOnlyR
		e.otherSideUnfinished = l.unfinishedOn(serial, "L")
	case l.pendingSerial(serial) || held || l.Rework != nil && l.Rework.New == serial:
		e.status = pairingUnfinished
	default:
		e.status = pairingMissing
	}
	return e
}

func checkPairingRange(from, to, limit uint64) error {
	switch {
	case from > to:
		return errPairingRangeReversed
	case to > serialLimit(limit):
		return errSerialOutOfRange
	case to-from >= maxPairingSpan:
		return errPairingRangeTooWide
	}
	return nil
}

func (l serialLedger) pairing(from, to, limit uint64) (pairingReport, error) {
	if err := checkPairingRange(from, to, limit); err != nil {
		return pairingReport{}, err
	}
	return l.pairingSpan(from, to), nil
}

// Missing serials between ledger entries are counted as whole gaps, so the
// cost follows the number of entries, not the width of the range.
func (l serialLedger) pairingSpan(from, to uint64) pairingReport {
	r := pairingReport{From: from, To: to, Exceptions: []pairingException{}}
	var serials []uint64
	add := func(n uint64) {
		if n >= from && n <= to {
			serials = append(serials, n)
		}
	}
	for n := range l.Done {
		add(n)
	}
	for n := range l.Void {
		add(n)
	}
	for n := range l.Hold {
		add(n)
	}
	for _, p := range l.Pending {
		add(p.Serial)
	}
	if l.Rework != nil {
		add(l.Rework.New)
	}
	slices.Sort(serials)
	serials = slices.Compact(serials)
	next := from
	for _, n := range serials {
		if n > next {
			r.add(next, n-1, pairingEntry{status: pairingMissing})
		}
		r.add(n, n, l.pairingEntry(n))
		next = n + 1
	}
	if next <= to {
		r.add(next, to, pairingEntry{status: pairingMissing})
	}
	return r
}

func (r *pairingReport) add(from, to uint64, e pairingEntry) {
	count := to - from + 1
	s := &r.Summary
	switch e.status {
	case pairingPaired:
		s.Paired += count
	case pairingOnlyL:
		s.OnlyL += count
	case pairingOnlyR:
		s.OnlyR += count
	case pairingMissing:
		s.Missing += count
	case pairingVoid:
		s.Void += count
	case pairingUnfinished:
		s.Unfinished += count
	}
	if e.status == pairingPaired && e.chip == "" {
		return
	}
	if n := len(r.Exceptions); n > 0 {
		last := &r.Exceptions[n-1]
		if last.To+1 == from && last.Status == e.status && last.Chip == e.chip &&
			last.OtherSideUnfinished == e.otherSideUnfinished && slices.Equal(last.Replacements, e.replacements) {
			last.To = to
			return
		}
	}
	r.Exceptions = append(r.Exceptions, pairingException{
		From:                from,
		To:                  to,
		Status:              e.status,
		Replacements:        slices.Clone(e.replacements),
		Chip:                e.chip,
		OtherSideUnfinished: e.otherSideUnfinished,
	})
}

func (l serialLedger) pairingDefaultRange() (from, to uint64, ok bool, err error) {
	if l.Start == nil {
		return 0, 0, false, errSerialStartUnset
	}
	from = *l.Start
	top, found := uint64(0), false
	see := func(n uint64) {
		if !found || n > top {
			top, found = n, true
		}
	}
	for n := range l.Done {
		see(n)
	}
	for n := range l.Void {
		see(n)
	}
	for n := range l.Hold {
		see(n)
	}
	for _, p := range l.Pending {
		see(p.Serial)
	}
	if l.Rework != nil {
		see(l.Rework.New)
	}
	if !found || top < from {
		return 0, 0, false, nil
	}
	return from, min(top, from+maxPairingSpan-1), true, nil
}

func pairingCSVTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func pairingCSVSource(t *time.Time, chip, side string) string {
	switch {
	case t == nil:
		return ""
	case strings.Contains(chip, side):
		return pairingSourceChip
	}
	return pairingSourceStation
}

func pairingCSVStatus(e pairingEntry) string {
	text := pairingStatusText[e.status]
	switch {
	case e.status == pairingVoid && len(e.replacements) == 0:
		return text + "，沒有改配的新號"
	case e.otherSideUnfinished && e.status == pairingOnlyL:
		return text + "，R 未完成"
	case e.otherSideUnfinished && e.status == pairingOnlyR:
		return text + "，L 未完成"
	}
	return text
}

// The byte order mark makes Excel read the file as UTF-8 rather than the
// system code page. Rows end in LF: the repository stores text files with LF
// (.gitattributes), so a CRLF golden file would not survive a checkout.
func (l serialLedger) writePairingCSV(w io.Writer, from, to, limit uint64) error {
	if err := checkPairingRange(from, to, limit); err != nil {
		return err
	}
	if _, err := io.WriteString(w, pairingCSVBOM); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(pairingCSVHeader); err != nil {
		return err
	}
	row := make([]string, len(pairingCSVHeader))
	var replacements []string
	for n := from; n <= to; n++ {
		e := l.pairingEntry(n)
		d := l.Done[n]
		replacements = replacements[:0]
		for _, r := range e.replacements {
			replacements = append(replacements, strconv.FormatUint(r, 10))
		}
		row[0] = strconv.FormatUint(n, 10)
		row[1] = pairingCSVTime(d.L)
		row[2] = pairingCSVSource(d.L, d.Chip, "L")
		row[3] = pairingCSVTime(d.R)
		row[4] = pairingCSVSource(d.R, d.Chip, "R")
		row[5] = pairingCSVStatus(e)
		row[6] = strings.Join(replacements, " ")
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
