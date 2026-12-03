package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func pairingTestLedger(t *testing.T) serialLedger {
	t.Helper()
	at := serialTime(serialTestNow)
	p := &at
	start := uint64(10)
	l := serialLedger{
		Schema: serialLedgerSchema,
		Start:  &start,
		Done: map[uint64]serialDone{
			10: {L: p, R: p},
			11: {L: p},
			12: {R: p},
			14: {L: p, R: p, Chip: "L"},
			15: {L: p, Chip: "L"},
			16: {L: p, R: p, Chip: "LR"},
			17: {L: p},
			18: {R: p},
			30: {L: p, R: p},
		},
		Void: map[uint64]serialVoid{
			13: {At: at, Replacements: []uint64{30}},
			19: {At: at},
		},
		Hold:   map[uint64]serialSideTimes{18: {L: p}, 21: {R: p}},
		Rework: &serialRework{Old: 5, New: 22},
		Pending: map[string]serialPending{
			"L": {Serial: 20, Started: at, Reason: "flashing"},
			"R": {Serial: 17, Started: at, Reason: "flashing"},
		},
	}
	return serialRoundTrip(t, l)
}

func pairingMust(t *testing.T, l serialLedger, from, to uint64) pairingReport {
	t.Helper()
	r, err := l.pairing(from, to, serialTestLimit)
	if err != nil {
		t.Fatalf("pairing %d-%d: %v", from, to, err)
	}
	return r
}

func pairingTotal(s pairingSummary) uint64 {
	return s.Paired + s.OnlyL + s.OnlyR + s.Missing + s.Void + s.Unfinished
}

// Kept independent of pairingEntry so the property test compares two readings
// of the rules in design section 8.
func pairingOracle(l serialLedger, n uint64) string {
	if _, ok := l.Void[n]; ok {
		return pairingVoid
	}
	l1, r1 := l.doneOn(n, "L"), l.doneOn(n, "R")
	if l1 && r1 {
		return pairingPaired
	}
	if l1 {
		return pairingOnlyL
	}
	if r1 {
		return pairingOnlyR
	}
	for _, p := range l.Pending {
		if p.Serial == n {
			return pairingUnfinished
		}
	}
	if _, ok := l.Hold[n]; ok {
		return pairingUnfinished
	}
	if l.Rework != nil && l.Rework.New == n {
		return pairingUnfinished
	}
	return pairingMissing
}

func pairingOracleOtherSideUnfinished(l serialLedger, n uint64) bool {
	var other string
	switch pairingOracle(l, n) {
	case pairingOnlyL:
		other = "R"
	case pairingOnlyR:
		other = "L"
	default:
		return false
	}
	if p, ok := l.Pending[other]; ok && p.Serial == n {
		return true
	}
	if h, ok := l.Hold[n]; ok && (other == "L" && h.L != nil || other == "R" && h.R != nil) {
		return true
	}
	return l.Rework != nil && l.Rework.New == n
}

func pairingExpand(r pairingReport) map[uint64]pairingException {
	out := map[uint64]pairingException{}
	for _, e := range r.Exceptions {
		for n := e.From; n <= e.To; n++ {
			out[n] = e
		}
	}
	return out
}

func TestPairingStatusPerSerial(t *testing.T) {
	l := pairingTestLedger(t)
	r := pairingMust(t, l, 9, 31)
	want := []pairingException{
		{From: 9, To: 9, Status: pairingMissing},
		{From: 11, To: 11, Status: pairingOnlyL},
		{From: 12, To: 12, Status: pairingOnlyR},
		{From: 13, To: 13, Status: pairingVoid, Replacements: []uint64{30}},
		{From: 14, To: 14, Status: pairingPaired, Chip: "L"},
		{From: 15, To: 15, Status: pairingOnlyL, Chip: "L"},
		{From: 16, To: 16, Status: pairingPaired, Chip: "LR"},
		{From: 17, To: 17, Status: pairingOnlyL, OtherSideUnfinished: true},
		{From: 18, To: 18, Status: pairingOnlyR, OtherSideUnfinished: true},
		{From: 19, To: 19, Status: pairingVoid},
		{From: 20, To: 22, Status: pairingUnfinished},
		{From: 23, To: 29, Status: pairingMissing},
		{From: 31, To: 31, Status: pairingMissing},
	}
	if !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("exceptions:\n%+v\nwant\n%+v", r.Exceptions, want)
	}
	wantSum := pairingSummary{Paired: 4, OnlyL: 3, OnlyR: 2, Missing: 9, Void: 2, Unfinished: 3}
	if r.Summary != wantSum {
		t.Errorf("summary %+v, want %+v", r.Summary, wantSum)
	}
	if pairingTotal(r.Summary) != 31-9+1 {
		t.Errorf("summary adds up to %d", pairingTotal(r.Summary))
	}
}

func TestPairingOneSideDoneOtherSidePendingOrHeld(t *testing.T) {
	l := serialWithStart(t, 1)
	l, _ = serialFlash(t, l, "L")
	l, _ = serialBegin(t, l, "R")
	r := pairingMust(t, l, 1, 1)
	want := []pairingException{{From: 1, To: 1, Status: pairingOnlyL, OtherSideUnfinished: true}}
	if !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("L done, R pending: %+v", r.Exceptions)
	}

	l = serialWithStart(t, 1)
	l, err := l.reserve("R", 40, serialTestLimit, serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if r := pairingMust(t, l, 40, 40); r.Exceptions[0].Status != pairingUnfinished || r.Summary.Unfinished != 1 {
		t.Errorf("held only: %+v", r)
	}
	l, err = l.adoptSucceed("R", 40, serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if l, err = l.reserve("L", 40, serialTestLimit, serialTestNow); err != nil {
		t.Fatal(err)
	}
	r = pairingMust(t, l, 40, 40)
	want = []pairingException{{From: 40, To: 40, Status: pairingOnlyR, Chip: "R", OtherSideUnfinished: true}}
	if !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("R adopted, L held: %+v", r.Exceptions)
	}
}

func TestPairingReworkStages(t *testing.T) {
	l := serialPairs(t, serialWithStart(t, 1), 2)
	l, n, err := l.startRework(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("rework new serial %d", n)
	}
	r := pairingMust(t, l, 1, 3)
	want := []pairingException{{From: 3, To: 3, Status: pairingUnfinished}}
	if !reflect.DeepEqual(r.Exceptions, want) || r.Summary.Paired != 2 {
		t.Errorf("before either side, old serial still paired: %+v", r)
	}
	l, _ = serialFlash(t, l, "L")
	r = pairingMust(t, l, 1, 3)
	want = []pairingException{
		{From: 1, To: 1, Status: pairingVoid, Replacements: []uint64{3}},
		{From: 3, To: 3, Status: pairingOnlyL, OtherSideUnfinished: true},
	}
	if !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("after the first side the old serial is void and R still to flash: %+v", r.Exceptions)
	}

	done := serialPairs(t, serialWithStart(t, 1), 1)
	done, _ = serialFlash(t, done, "L")
	if r := pairingMust(t, done, 2, 2); r.Exceptions[0].OtherSideUnfinished {
		t.Errorf("one side done without a rework is not marked: %+v", r.Exceptions)
	}
	l, _ = serialFlash(t, l, "R")
	r = pairingMust(t, l, 1, 3)
	if want := (pairingSummary{Paired: 2, Void: 1}); r.Summary != want {
		t.Errorf("rework done: %+v", r.Summary)
	}
}

func TestPairingVoidWithoutReplacement(t *testing.T) {
	l := serialWithStart(t, 1)
	l, _ = serialBegin(t, l, "L")
	l, err := l.abandonPending("L", serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	r := pairingMust(t, l, 1, 1)
	if want := []pairingException{{From: 1, To: 1, Status: pairingVoid}}; !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("abandoned: %+v", r.Exceptions)
	}

	l = serialPairs(t, serialWithStart(t, 1), 1)
	l, _, err = l.startRework(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	l, _ = serialFlash(t, l, "L")
	if l, err = l.cancelRework(serialTestNow); err != nil {
		t.Fatal(err)
	}
	r = pairingMust(t, l, 1, 2)
	want := []pairingException{
		{From: 1, To: 1, Status: pairingVoid, Replacements: []uint64{2}},
		{From: 2, To: 2, Status: pairingVoid},
	}
	if !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("cancelled after one side: %+v", r.Exceptions)
	}
	var buf bytes.Buffer
	if err := l.writePairingCSV(&buf, 2, 2, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), ",作廢，沒有改配的新號,\n") {
		t.Errorf("CSV does not mark the missing replacement:\n%s", buf.String())
	}
}

func TestPairingMergesRanges(t *testing.T) {
	at := serialTime(serialTestNow)
	p := &at
	start := uint64(1)
	l := serialRoundTrip(t, serialLedger{
		Schema: serialLedgerSchema,
		Start:  &start,
		Done: map[uint64]serialDone{
			5: {L: p}, 6: {L: p}, 7: {L: p}, 8: {L: p, R: p}, 9: {L: p},
			20: {L: p, R: p, Chip: "L"}, 21: {L: p, R: p, Chip: "L"}, 22: {L: p, R: p, Chip: "R"},
		},
		Void: map[uint64]serialVoid{
			30: {At: at, Replacements: []uint64{40}}, 31: {At: at, Replacements: []uint64{41}},
			32: {At: at}, 33: {At: at},
		},
	})
	tests := []struct {
		name     string
		from, to uint64
		want     []pairingException
	}{
		{"missing up to the first entry", 1, 6, []pairingException{
			{From: 1, To: 4, Status: pairingMissing},
			{From: 5, To: 6, Status: pairingOnlyL},
		}},
		{"interrupted by a pair", 5, 10, []pairingException{
			{From: 5, To: 7, Status: pairingOnlyL},
			{From: 9, To: 9, Status: pairingOnlyL},
			{From: 10, To: 10, Status: pairingMissing},
		}},
		{"starts and ends inside a gap", 11, 18, []pairingException{
			{From: 11, To: 18, Status: pairingMissing},
		}},
		{"chip marks merge only when equal", 20, 22, []pairingException{
			{From: 20, To: 21, Status: pairingPaired, Chip: "L"},
			{From: 22, To: 22, Status: pairingPaired, Chip: "R"},
		}},
		{"voids merge only with equal replacements", 30, 34, []pairingException{
			{From: 30, To: 30, Status: pairingVoid, Replacements: []uint64{40}},
			{From: 31, To: 31, Status: pairingVoid, Replacements: []uint64{41}},
			{From: 32, To: 33, Status: pairingVoid},
			{From: 34, To: 34, Status: pairingMissing},
		}},
		{"single serial at the end", 9, 9, []pairingException{
			{From: 9, To: 9, Status: pairingOnlyL},
		}},
		{"no exceptions", 8, 8, []pairingException{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pairingMust(t, l, tt.from, tt.to)
			if !reflect.DeepEqual(r.Exceptions, tt.want) {
				t.Errorf("got %+v\nwant %+v", r.Exceptions, tt.want)
			}
			if pairingTotal(r.Summary) != tt.to-tt.from+1 {
				t.Errorf("summary %+v adds up to %d", r.Summary, pairingTotal(r.Summary))
			}
		})
	}

	empty := newSerialLedger()
	r := pairingMust(t, empty, 1, 5)
	if want := []pairingException{{From: 1, To: 5, Status: pairingMissing}}; !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("ledger without a start serial: %+v", r.Exceptions)
	}
}

func TestPairingMatchesPerSerial(t *testing.T) {
	const from, to = 0, serialExploreLimit + 3
	rng := rand.New(rand.NewSource(1))
	first := serialWithStart(t, 1)
	seen := map[string]bool{}
	defer func() {
		for status := range pairingStatusText {
			if !seen[status] {
				t.Errorf("no walk reached a serial that is %s", status)
			}
		}
		if !seen["chip"] || !seen["otherSideUnfinished"] || !seen["voidChip"] {
			t.Errorf("walks reached only %v", seen)
		}
	}()
	for walk := 0; walk < 300; walk++ {
		l := first
		for step := 0; step < 60; step++ {
			events := serialExploreEvents(l, serialTestNow)
			if out, _, err := events[rng.Intn(len(events))].apply(l); err == nil {
				l = out
			}
		}
		r := pairingMust(t, l, from, to)
		if pairingTotal(r.Summary) != to-from+1 {
			t.Fatalf("walk %d: summary %+v adds up to %d", walk, r.Summary, pairingTotal(r.Summary))
		}
		listed := pairingExpand(r)
		var csvOut bytes.Buffer
		if err := l.writePairingCSV(&csvOut, from, to, serialTestLimit); err != nil {
			t.Fatal(err)
		}
		rows := pairingReadCSV(t, csvOut.Bytes())
		if len(rows) != to-from+2 {
			t.Fatalf("walk %d: %d CSV rows", walk, len(rows))
		}
		csvCount := map[string]uint64{}
		for n := uint64(from); n <= to; n++ {
			want := pairingOracle(l, n)
			e, isListed := listed[n]
			got := pairingPaired
			if isListed {
				got = e.Status
			}
			if want == pairingPaired && isListed != (l.Done[n].Chip != "") {
				t.Errorf("walk %d: paired %d listed %v with chip mark %q", walk, n, isListed, l.Done[n].Chip)
			}
			if want := pairingOracleOtherSideUnfinished(l, n); e.OtherSideUnfinished != want {
				t.Errorf("walk %d: serial %d other side unfinished %v, want %v\n%s", walk, n, e.OtherSideUnfinished, want, serialMustJSON(t, l))
			}
			if isListed && e.Chip != l.Done[n].Chip {
				t.Errorf("walk %d: serial %d listed with chip %q, ledger has %q", walk, n, e.Chip, l.Done[n].Chip)
			}
			seen[want] = true
			seen["chip"] = seen["chip"] || isListed && e.Chip != ""
			seen["otherSideUnfinished"] = seen["otherSideUnfinished"] || isListed && e.OtherSideUnfinished
			seen["voidChip"] = seen["voidChip"] || want == pairingVoid && l.Done[n].Chip != ""
			if got != want {
				t.Errorf("walk %d: serial %d is %s, want %s\n%s", walk, n, got, want, serialMustJSON(t, l))
			}
			row := rows[n-from+1]
			if row[0] != strconv.FormatUint(n, 10) {
				t.Fatalf("walk %d: row %v for serial %d", walk, row, n)
			}
			status, _, _ := strings.Cut(row[5], "，")
			csvCount[status]++
		}
		s := r.Summary
		wantCount := map[string]uint64{}
		for status, count := range map[string]uint64{
			pairingPaired: s.Paired, pairingOnlyL: s.OnlyL, pairingOnlyR: s.OnlyR,
			pairingMissing: s.Missing, pairingVoid: s.Void, pairingUnfinished: s.Unfinished,
		} {
			if count > 0 {
				wantCount[pairingStatusText[status]] = count
			}
		}
		if !reflect.DeepEqual(csvCount, wantCount) {
			t.Errorf("walk %d: CSV statuses %v, summary %v", walk, csvCount, wantCount)
		}
	}
}

func TestPairingWideRangeIsCheap(t *testing.T) {
	l := pairingTestLedger(t)
	r := pairingMust(t, l, 0, maxPairingSpan-1)
	if pairingTotal(r.Summary) != maxPairingSpan || r.Summary.Missing != maxPairingSpan-23+9 {
		t.Errorf("widest range: %+v", r.Summary)
	}
	if last := r.Exceptions[len(r.Exceptions)-1]; last.From != 31 || last.To != maxPairingSpan-1 {
		t.Errorf("last exception %+v", last)
	}
	narrow := testing.AllocsPerRun(20, func() { _, _ = l.pairing(9, 31, serialTestLimit) })
	wide := testing.AllocsPerRun(20, func() { _, _ = l.pairing(0, maxPairingSpan-1, serialTestLimit) })
	if wide > narrow {
		t.Errorf("a range of %d serials made %v allocations, a range of 23 made %v", maxPairingSpan, wide, narrow)
	}
	top := testing.AllocsPerRun(20, func() {
		_, _ = l.pairing(maxSerialValue-maxPairingSpan+1, maxSerialValue, serialTestLimit)
	})
	if top > narrow {
		t.Errorf("a range at the serial limit made %v allocations, a range of 23 made %v", top, narrow)
	}
}

func TestPairingRangeErrors(t *testing.T) {
	l := pairingTestLedger(t)
	tests := []struct {
		name            string
		from, to, limit uint64
		want            error
	}{
		{"reversed", 20, 19, serialTestLimit, errPairingRangeReversed},
		{"past the field limit", 1, 1000, 999, errSerialOutOfRange},
		{"past the serial limit", 1, maxSerialValue + 1, ^uint64(0), errSerialOutOfRange},
		{"too wide", 0, maxPairingSpan, serialTestLimit, errPairingRangeTooWide},
		{"widest allowed", 0, maxPairingSpan - 1, serialTestLimit, nil},
		{"at the field limit", 999, 999, 999, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := l.pairing(tt.from, tt.to, tt.limit)
			if !errors.Is(err, tt.want) {
				t.Errorf("pairing: %v, want %v", err, tt.want)
			}
			if tt.want == nil {
				return
			}
			var buf bytes.Buffer
			err = l.writePairingCSV(&buf, tt.from, tt.to, tt.limit)
			if !errors.Is(err, tt.want) || buf.Len() != 0 {
				t.Errorf("CSV: %v after %d bytes, want %v and nothing written", err, buf.Len(), tt.want)
			}
		})
	}
}

func pairingPairsLedger(t *testing.T, pairs uint64) serialLedger {
	t.Helper()
	at := serialTime(serialTestNow)
	start := uint64(1)
	l := serialLedger{Schema: serialLedgerSchema, Start: &start, Done: map[uint64]serialDone{}}
	for n := uint64(1); n <= pairs; n++ {
		l.Done[n] = serialDone{L: &at, R: &at}
	}
	return serialRoundTrip(t, l)
}

func pairingMustDefault(t *testing.T, l serialLedger, limit uint64) pairingDefault {
	t.Helper()
	d, ok, err := l.pairingDefaultRange(limit)
	if !ok || err != nil {
		t.Fatalf("default range: ok %v, %v", ok, err)
	}
	if _, err := l.pairing(d.From, d.To, limit); err != nil {
		t.Errorf("default range %+v is refused: %v", d, err)
	}
	return d
}

func TestPairingDefaultRange(t *testing.T) {
	if _, _, err := newSerialLedger().pairingDefaultRange(serialTestLimit); !errors.Is(err, errSerialStartUnset) {
		t.Errorf("no start serial: %v", err)
	}
	if _, ok, err := serialWithStart(t, 7).pairingDefaultRange(serialTestLimit); ok || err != nil {
		t.Errorf("nothing handed out: ok %v, %v", ok, err)
	}
	l, err := pairingPairsLedger(t, 3).setStart(100, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := l.pairingDefaultRange(serialTestLimit); ok || err != nil {
		t.Errorf("everything below the start serial: ok %v, %v", ok, err)
	}

	l = pairingTestLedger(t)
	if d := pairingMustDefault(t, l, serialTestLimit); d != (pairingDefault{From: 10, To: 30, Top: 30}) {
		t.Errorf("default range %+v, want 10-30", d)
	}
	l.Rework = nil
	l.Pending = map[string]serialPending{"L": {Serial: 35, Started: serialTime(serialTestNow), Reason: "flashing"}}
	l = serialRoundTrip(t, l)
	if d := pairingMustDefault(t, l, serialTestLimit); d.To != 35 {
		t.Errorf("pending serial above every record: %+v, want to 35", d)
	}
}

func TestPairingDefaultRangeIgnoresOtherStations(t *testing.T) {
	l := pairingPairsLedger(t, 500)
	l, _, err := l.startRework(9_000_000, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	if d := pairingMustDefault(t, l, serialTestLimit); d != (pairingDefault{From: 1, To: 501, Top: 501}) {
		t.Errorf("rework of a far serial from another station: %+v", d)
	}
	l, _ = serialFlash(t, l, "L")
	if d := pairingMustDefault(t, l, serialTestLimit); d != (pairingDefault{From: 1, To: 501, Top: 501}) {
		t.Errorf("after the far old serial is void: %+v", d)
	}

	l = pairingPairsLedger(t, 500)
	if l, err = l.reserve("L", 7_000_000, serialTestLimit, serialTestNow); err != nil {
		t.Fatal(err)
	}
	if d := pairingMustDefault(t, l, serialTestLimit); d.To != 500 || d.Truncated {
		t.Errorf("held far serial: %+v", d)
	}
	if l, err = l.adoptSucceed("L", 7_000_000, serialTestNow); err != nil {
		t.Fatal(err)
	}
	if d := pairingMustDefault(t, l, serialTestLimit); d.To != 500 || d.Truncated {
		t.Errorf("adopted far serial: %+v", d)
	}

	l = pairingPairsLedger(t, 500)
	at := serialTime(serialTestNow)
	l.Done[20_000] = serialDone{L: &at}
	l = serialRoundTrip(t, l)
	if d := pairingMustDefault(t, l, 9999); d != (pairingDefault{From: 1, To: 500, Top: 500}) {
		t.Errorf("project limit 9999: %+v", d)
	}
	if d := pairingMustDefault(t, l, 400); d != (pairingDefault{From: 1, To: 400, Top: 400}) {
		t.Errorf("project limit 400: %+v", d)
	}
}

// 12 is the new serial of a rework of 11, cancelled and voided with 11 as its
// old serial, then reworked itself to 1 after the start moved down.
func TestPairingDefaultRangeKeepsReworkedCancelledNew(t *testing.T) {
	l := serialFlashSeq(t, serialWithStart(t, 10), "L", 10)
	l = serialFlashSeq(t, l, "R", 10)
	l, serial := serialBegin(t, l, "L")
	l, err := l.abandonPending("L", serialTestNow)
	if err != nil || serial != 11 {
		t.Fatalf("abandon %d: %v", serial, err)
	}
	l = serialCancelRework(t, l, 11, 12, "L")
	if l, err = l.setStart(1, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	if l, serial, err = l.startRework(12, serialTestLimit); err != nil || serial != 1 {
		t.Fatalf("startRework(12) = %d, %v; want 1", serial, err)
	}
	l = serialFlashSeq(t, l, "L", 1)
	if v := l.Void[12]; v.From == nil || *v.From != 11 || len(v.Replacements) != 1 || v.Replacements[0] != 1 {
		t.Fatalf("void[12] = %+v", v)
	}
	if d := pairingMustDefault(t, l, serialTestLimit); d != (pairingDefault{From: 1, To: 12, Top: 12}) {
		t.Errorf("default range %+v, want 1-12", d)
	}
}

func TestPairingDefaultRangeTruncated(t *testing.T) {
	l := pairingPairsLedger(t, 2)
	at := serialTime(serialTestNow)
	l.Done[2_000_000] = serialDone{R: &at}
	l = serialRoundTrip(t, l)
	want := pairingDefault{From: 1, To: maxPairingSpan, Top: 2_000_000, Truncated: true}
	if d := pairingMustDefault(t, l, serialTestLimit); d != want {
		t.Errorf("default range %+v, want %+v", d, want)
	}
}

func TestPairingVoidKeepsChipMark(t *testing.T) {
	l := serialWithStart(t, 1)
	l, err := l.reserve("L", 40, serialTestLimit, serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if l, err = l.adoptSucceed("L", 40, serialTestNow); err != nil {
		t.Fatal(err)
	}
	l, n, err := l.startRework(40, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	l, _ = serialFlash(t, l, "L")
	r := pairingMust(t, l, 40, 40)
	want := []pairingException{{From: 40, To: 40, Status: pairingVoid, Replacements: []uint64{n}, Chip: "L"}}
	if !reflect.DeepEqual(r.Exceptions, want) {
		t.Errorf("adopted serial voided by a rework: %+v, want %+v", r.Exceptions, want)
	}
	var buf bytes.Buffer
	if err := l.writePairingCSV(&buf, 40, 40, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	if row := pairingReadCSV(t, buf.Bytes())[1]; row[2] != pairingSourceChip || row[5] != "作廢" || row[6] != strconv.FormatUint(n, 10) {
		t.Errorf("CSV row %v", row)
	}
}

func pairingReadCSV(t *testing.T, data []byte) [][]string {
	t.Helper()
	body, ok := bytes.CutPrefix(data, []byte("\xef\xbb\xbf"))
	if !ok {
		t.Fatalf("CSV does not start with a byte order mark")
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("CSV: %v", err)
	}
	for _, row := range rows {
		for _, field := range row {
			if field != "" && strings.ContainsAny(field[:1], "=+-@\t\r") {
				t.Errorf("CSV field %q could be read as a formula", field)
			}
		}
	}
	return rows
}

func TestPairingCSVGolden(t *testing.T) {
	l := pairingTestLedger(t)
	v := l.Void[13]
	v.Replacements = []uint64{25, 30}
	l.Void[13] = v
	at := serialTime(serialTestNow)
	l.Done[25] = serialDone{L: &at, R: &at}
	l = serialRoundTrip(t, l)
	var buf bytes.Buffer
	if err := l.writePairingCSV(&buf, 9, 31, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "pairing_report.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("CSV differs from the golden file:\n%s\nwant\n%s", buf.Bytes(), want)
	}
	rows := pairingReadCSV(t, want)
	if !reflect.DeepEqual(rows[0], pairingCSVHeader) || len(rows) != 31-9+2 {
		t.Errorf("golden header %v with %d rows", rows[0], len(rows))
	}
}

type pairingFailWriter struct{ left int }

func (w *pairingFailWriter) Write(p []byte) (int, error) {
	if len(p) > w.left {
		n := w.left
		w.left = 0
		return n, errors.New("disk full")
	}
	w.left -= len(p)
	return len(p), nil
}

func TestPairingCSVWriteError(t *testing.T) {
	l := pairingTestLedger(t)
	for _, left := range []int{0, 1, 100, 10_000} {
		if err := l.writePairingCSV(&pairingFailWriter{left: left}, 0, 2000, serialTestLimit); err == nil {
			t.Errorf("writer failing after %d bytes: no error", left)
		}
	}
}

// Done on L at every odd serial up to last: over 1 to last the exceptions
// alternate between onlyL and missing, one per serial.
func pairingAlternatingLedger(t *testing.T, last uint64) serialLedger {
	t.Helper()
	at := serialTime(serialTestNow)
	start := uint64(1)
	l := serialLedger{Schema: serialLedgerSchema, Start: &start, Done: map[uint64]serialDone{}}
	for n := uint64(1); n <= last; n += 2 {
		l.Done[n] = serialDone{L: &at}
	}
	return serialRoundTrip(t, l)
}

func TestPairingExceptionsCap(t *testing.T) {
	l := pairingAlternatingLedger(t, maxPairingExceptions+1)

	r := pairingMust(t, l, 1, maxPairingExceptions)
	if len(r.Exceptions) != maxPairingExceptions || r.ExceptionsTruncated || r.ExceptionsTotal != 0 {
		t.Errorf("exactly at the cap: %d exceptions, truncated %v, total %d", len(r.Exceptions), r.ExceptionsTruncated, r.ExceptionsTotal)
	}

	to := uint64(maxPairingExceptions + 10)
	r = pairingMust(t, l, 1, to)
	want := pairingSummary{OnlyL: maxPairingExceptions/2 + 1, Missing: maxPairingExceptions/2 + 9}
	if len(r.Exceptions) != maxPairingExceptions || !r.ExceptionsTruncated || r.ExceptionsTotal != maxPairingExceptions+2 || r.Summary != want {
		t.Errorf("past the cap: %d exceptions, truncated %v, total %d, summary %+v", len(r.Exceptions), r.ExceptionsTruncated, r.ExceptionsTotal, r.Summary)
	}
	if pairingTotal(r.Summary) != to {
		t.Errorf("summary covers %d serials, want %d", pairingTotal(r.Summary), to)
	}
	for i, e := range r.Exceptions {
		n := uint64(i + 1)
		status := pairingMissing
		if n%2 == 1 {
			status = pairingOnlyL
		}
		if e.From != n || e.To != n || e.Status != status {
			t.Fatalf("kept exception %d = %+v", i, e)
		}
	}

	l = pairingAlternatingLedger(t, maxPairingExceptions-1)
	r = pairingMust(t, l, 1, to)
	if len(r.Exceptions) != maxPairingExceptions || r.ExceptionsTruncated {
		t.Errorf("a missing run merged into the last kept exception: %d exceptions, truncated %v", len(r.Exceptions), r.ExceptionsTruncated)
	}
	if last := r.Exceptions[len(r.Exceptions)-1]; last.From != maxPairingExceptions || last.To != to || last.Status != pairingMissing {
		t.Errorf("last exception %+v, want %d-%d missing", last, maxPairingExceptions, to)
	}
}

func TestPairingJSON(t *testing.T) {
	l := pairingTestLedger(t)
	data, err := json.Marshal(pairingMust(t, l, 12, 18))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"from":12,"to":18,` +
		`"summary":{"paired":2,"onlyL":2,"onlyR":2,"missing":0,"void":1,"unfinished":0},` +
		`"exceptions":[` +
		`{"from":12,"to":12,"status":"onlyR"},` +
		`{"from":13,"to":13,"status":"void","replacements":[30]},` +
		`{"from":14,"to":14,"status":"paired","chip":"L"},` +
		`{"from":15,"to":15,"status":"onlyL","chip":"L"},` +
		`{"from":16,"to":16,"status":"paired","chip":"LR"},` +
		`{"from":17,"to":17,"status":"onlyL","otherSideUnfinished":true},` +
		`{"from":18,"to":18,"status":"onlyR","otherSideUnfinished":true}],` +
		`"notes":["同一個流水號的同一側不會配出第二次，所以配號紀錄內沒有重複：這是配號時擋下的，不是事後偵測的；實體上的重複程式看不到。",` +
		`"重燒已完成的板子不改配號紀錄，所以成對核對與匯出看不到重燒，只有記錄檔有。"]}`
	if string(data) != want {
		t.Errorf("JSON:\n%s\nwant\n%s", data, want)
	}
	data, err = json.Marshal(pairingMust(t, l, 10, 10))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"exceptions":[]`) {
		t.Errorf("no exceptions should be an empty list: %s", data)
	}
}
