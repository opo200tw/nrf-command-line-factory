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

// A full 16 MiB ledger holds about 260,000 pairs (design 5.1); its CSV over
// the widest range is about 37 MB (measured in the PR 115 review).
const maxPairingSpan = 1_000_000

// A pathological ledger yields some 880,000 exceptions, a 40 MB JSON reply and
// about 300 MB of peak memory (PR 115 review), more than the page can show; the
// summary stays complete and the CSV still has every serial.
const maxPairingExceptions = 10_000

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

// ExceptionsTotal counts the exceptions before the cut and is set only when
// ExceptionsTruncated is. last is the latest exception, kept or not, so ranges
// past the cut still merge as they would in the full list.
type pairingReport struct {
	From                uint64             `json:"from"`
	To                  uint64             `json:"to"`
	Summary             pairingSummary     `json:"summary"`
	Exceptions          []pairingException `json:"exceptions"`
	ExceptionsTruncated bool               `json:"exceptionsTruncated,omitempty"`
	ExceptionsTotal     int                `json:"exceptionsTotal,omitempty"`
	Notes               []string           `json:"notes"`
	last                pairingException
	total               int
}

// Top is the largest serial this station handed out within the limit; when
// the span to it is over maxPairingSpan, To stops short of it and Truncated is set.
type pairingDefault struct {
	From      uint64 `json:"from"`
	To        uint64 `json:"to"`
	Top       uint64 `json:"top"`
	Truncated bool   `json:"truncated"`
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

func (l serialLedger) ledgerSerials() []uint64 {
	var serials []uint64
	for n := range l.Done {
		serials = append(serials, n)
	}
	for n, v := range l.Void {
		serials = append(serials, n)
		serials = append(serials, v.Replacements...)
	}
	for n := range l.Hold {
		serials = append(serials, n)
	}
	for _, p := range l.Pending {
		serials = append(serials, p.Serial)
	}
	if l.Rework != nil {
		serials = append(serials, l.Rework.New)
	}
	slices.Sort(serials)
	return slices.Compact(serials)
}

// Only for ranges that passed checkPairingRange: on wider ones the counts wrap.
// Missing serials between ledger entries are counted as whole gaps, so the
// cost follows the number of entries, not the width of the range.
func (l serialLedger) pairingSpan(from, to uint64) pairingReport {
	r := pairingReport{
		From:       from,
		To:         to,
		Exceptions: []pairingException{},
		Notes:      []string{pairingDuplicateNote, pairingReflashNote},
	}
	serials := l.ledgerSerials()
	first, _ := slices.BinarySearch(serials, from)
	next := from
	for _, n := range serials[first:] {
		if n > to {
			break
		}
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
	if last := &r.last; r.total > 0 && last.To+1 == from && last.Status == e.status && last.Chip == e.chip &&
		last.OtherSideUnfinished == e.otherSideUnfinished && slices.Equal(last.Replacements, e.replacements) {
		last.To = to
		if r.total <= maxPairingExceptions {
			r.Exceptions[len(r.Exceptions)-1].To = to
		}
		return
	}
	r.total++
	r.last = pairingException{
		From:                from,
		To:                  to,
		Status:              e.status,
		Replacements:        slices.Clone(e.replacements),
		Chip:                e.chip,
		OtherSideUnfinished: e.otherSideUnfinished,
	}
	if r.total <= maxPairingExceptions {
		r.Exceptions = append(r.Exceptions, r.last)
		return
	}
	r.ExceptionsTruncated, r.ExceptionsTotal = true, r.total
}

// Serials from other stations, which come in as adopted chip serials or as
// the old serial of a rework, can lie far above this station's, so they do
// not stretch the default range. A void serial with a From was handed out here
// as a rework's new serial, even if a later rework replaced it.
func (l serialLedger) handedOut(serial uint64, replacements map[uint64]bool) bool {
	d := l.Done[serial]
	v, voided := l.Void[serial]
	return d.L != nil && !strings.Contains(d.Chip, "L") || d.R != nil && !strings.Contains(d.Chip, "R") ||
		l.pendingSerial(serial) || l.Rework != nil && l.Rework.New == serial ||
		voided && (len(v.Replacements) == 0 || v.From != nil) || replacements[serial]
}

func (l serialLedger) pairingDefaultRange(limit uint64) (pairingDefault, bool, error) {
	if l.Start == nil {
		return pairingDefault{}, false, errSerialStartUnset
	}
	from, limit := *l.Start, serialLimit(limit)
	replacements := map[uint64]bool{}
	for _, v := range l.Void {
		for _, n := range v.Replacements {
			replacements[n] = true
		}
	}
	serials := l.ledgerSerials()
	for i := len(serials) - 1; i >= 0; i-- {
		top := serials[i]
		if top < from {
			break
		}
		if top > limit || !l.handedOut(top, replacements) {
			continue
		}
		d := pairingDefault{From: from, To: top, Top: top}
		if top-from >= maxPairingSpan {
			d.To, d.Truncated = from+maxPairingSpan-1, true
		}
		return d, true, nil
	}
	return pairingDefault{}, false, nil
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
