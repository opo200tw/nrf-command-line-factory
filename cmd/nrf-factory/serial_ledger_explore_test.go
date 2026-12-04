package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const serialExploreLimit = 5

type serialExploreEvent struct {
	kind  string
	side  string
	apply func(serialLedger) (serialLedger, uint64, error)
}

func serialExploreKey(t *testing.T, l serialLedger) string {
	return serialMustJSON(t, l)
}

func serialExploreEvents(l serialLedger, now time.Time) []serialExploreEvent {
	var events []serialExploreEvent
	add := func(kind, side string, apply func(serialLedger) (serialLedger, uint64, error)) {
		events = append(events, serialExploreEvent{kind, side, apply})
	}
	for _, side := range []string{"L", "R"} {
		pending := l.Pending[side].Serial
		add("begin", side, func(l serialLedger) (serialLedger, uint64, error) {
			return l.begin(side, serialExploreLimit, "b", now)
		})
		add("succeed", side, func(l serialLedger) (serialLedger, uint64, error) {
			out, err := l.succeed(side, pending, now)
			return out, pending, err
		})
		add("unconfirmed", side, func(l serialLedger) (serialLedger, uint64, error) {
			out, err := l.unconfirmed(side, pending, "u")
			return out, pending, err
		})
		add("abort", side, func(l serialLedger) (serialLedger, uint64, error) {
			out, err := l.abort(side, pending)
			return out, pending, err
		})
		add("abandon", side, func(l serialLedger) (serialLedger, uint64, error) {
			out, err := l.abandonPending(side, now)
			return out, pending, err
		})
		for n := uint64(1); n <= serialExploreLimit+1; n++ {
			add("reserve", side, func(l serialLedger) (serialLedger, uint64, error) {
				out, err := l.reserve(side, n, serialExploreLimit, now)
				return out, n, err
			})
			add("adoptSucceed", side, func(l serialLedger) (serialLedger, uint64, error) {
				out, err := l.adoptSucceed(side, n, now)
				return out, n, err
			})
		}
	}
	for n := uint64(1); n <= serialExploreLimit; n++ {
		add("rework", "", func(l serialLedger) (serialLedger, uint64, error) {
			return l.startRework(n, serialExploreLimit)
		})
	}
	add("cancel", "", func(l serialLedger) (serialLedger, uint64, error) {
		out, err := l.cancelRework(now)
		return out, 0, err
	})
	for start := uint64(1); start <= 3; start++ {
		add("start", "", func(l serialLedger) (serialLedger, uint64, error) {
			out, err := l.setStart(start, serialExploreLimit)
			return out, start, err
		})
	}
	add("restart", "", func(l serialLedger) (serialLedger, uint64, error) {
		data, err := encodeSerialLedger(l)
		if err != nil {
			return l, 0, err
		}
		out, err := decodeSerialLedger(data)
		return out, 0, err
	})
	return events
}

// Written apart from cancelledSources, so a change to that rule does not change
// this check with it.
func serialUnrecordedFroms(l serialLedger) []uint64 {
	var froms []uint64
	for _, v := range l.Void {
		if v.From == nil || slices.Contains(froms, *v.From) {
			continue
		}
		n := *v.From
		_, void := l.Void[n]
		d := l.Done[n]
		if !void && d.L == nil && d.R == nil {
			froms = append(froms, n)
		}
	}
	slices.Sort(froms)
	return froms
}

// Derivations written from the ledger's fields, apart from nextSerial and
// startRework, so a rule that skips too much or too little fails the explore.
func serialExploreTaken(l serialLedger, n uint64) bool {
	_, void := l.Void[n]
	_, held := l.Hold[n]
	return void || held || l.Done[n].Chip != "" || slices.Contains(serialUnrecordedFroms(l), n)
}

func serialExploreFirst(from uint64, free func(uint64) bool) (uint64, bool) {
	for n := from; n <= serialExploreLimit; n++ {
		if free(n) {
			return n, true
		}
	}
	return 0, false
}

func serialExploreNext(l serialLedger, side string) (uint64, bool) {
	return serialExploreFirst(*l.Start, func(n uint64) bool {
		d := l.Done[n]
		done := side == "L" && d.L != nil || side == "R" && d.R != nil
		return !done && !serialExploreTaken(l, n)
	})
}

func serialExploreReworkNew(l serialLedger, old uint64) (uint64, bool) {
	nextL, okL := serialExploreNext(l, "L")
	nextR, okR := serialExploreNext(l, "R")
	if !okL || !okR {
		return 0, false
	}
	return serialExploreFirst(max(nextL, nextR), func(n uint64) bool {
		d := l.Done[n]
		return n != old && d.L == nil && d.R == nil && !serialExploreTaken(l, n)
	})
}

func serialExploreCheck(l, out serialLedger, e serialExploreEvent, serial uint64) []string {
	var bad []string
	fail := func(format string, args ...any) { bad = append(bad, fmt.Sprintf(format, args...)) }
	for n := range l.Hold {
		for _, side := range []string{"L", "R"} {
			if !l.heldOn(n, side) || out.heldOn(n, side) || out.voided(n) ||
				out.doneOn(n, side) && strings.Contains(out.Done[n].Chip, side) {
				continue
			}
			fail("hold %d %s left without a chip success on that side or a void", n, side)
		}
	}
	for n, d := range l.Done {
		o := out.Done[n]
		if d.L != nil && (o.L == nil || !o.L.Equal(*d.L)) || d.R != nil && (o.R == nil || !o.R.Equal(*d.R)) {
			fail("done %d changed", n)
		}
		for _, side := range []string{"L", "R"} {
			if strings.Contains(d.Chip, side) && !strings.Contains(o.Chip, side) {
				fail("chip %s on %d lost", side, n)
			}
		}
	}
	for n, v := range l.Void {
		if !out.voided(n) {
			fail("void %d undone", n)
		}
		if w := out.Void[n]; v.From != nil && (w.From == nil || *w.From != *v.From) {
			fail("from of void %d changed", n)
		}
	}
	for n, v := range out.Void {
		if l.voided(n) {
			continue
		}
		cancelled := l.Rework != nil && l.Rework.New == n
		if cancelled && (v.From == nil || *v.From != l.Rework.Old) || !cancelled && v.From != nil {
			fail("void %d from %v, rework before %+v", n, v.From, l.Rework)
		}
	}
	if r := out.Rework; r != nil {
		for n, v := range out.Void {
			if v.From != nil && *v.From == r.Old && !out.reworkLinked(n) {
				fail("void %d from the rework's old %d is not linked", n, r.Old)
			}
			if root, live := out.liveReworkSource(n); live && root != r.Old && out.reworkLinked(n) {
				fail("void %d is linked to the rework of %d but its from leads to the live %d", n, r.Old, root)
			}
		}
	}
	if e.kind == "rework" {
		if _, live := l.liveReworkSource(out.Rework.Old); live {
			fail("rework of %d started although its from leads to a live serial", out.Rework.Old)
		}
	}
	for n, d := range out.Done {
		for _, side := range []string{"L", "R"} {
			if !out.doneOn(n, side) || l.doneOn(n, side) {
				continue
			}
			if l.voided(n) {
				fail("void %d became done on %s", n, side)
			}
			if e.kind == "succeed" && l.adopted(n) {
				fail("succeed %s on the adopted %d", side, n)
			}
			if e.kind == "adoptSucceed" && !strings.Contains(d.Chip, side) {
				fail("adoptSucceed %s %d without the chip mark", side, n)
			}
		}
	}
	for n := range out.Hold {
		if l.voided(n) {
			fail("void %d entered the hold", n)
		}
	}
	if e.kind == "begin" {
		if p, ok := l.Pending[e.side]; !(ok && p.Serial == serial) && l.adopted(serial) {
			fail("begin handed out the adopted %d", serial)
		}
	}
	if e.kind == "rework" && (l.adopted(out.Rework.New) || l.recorded(out.Rework.New)) {
		fail("rework new serial %d is adopted or recorded", out.Rework.New)
	}
	if e.kind == "begin" && slices.Contains(serialUnrecordedFroms(l), serial) {
		fail("begin handed out %d, the unrecorded old serial of a cancelled rework", serial)
	}
	if e.kind == "rework" && slices.Contains(serialUnrecordedFroms(l), out.Rework.New) {
		fail("rework new serial %d is the unrecorded old serial of a cancelled rework", out.Rework.New)
	}
	if _, pending := l.Pending[e.side]; e.kind == "begin" && !pending && l.Rework == nil && l.Start != nil {
		if want, ok := serialExploreNext(l, e.side); !ok || serial != want {
			fail("begin %s handed out %d, want %d (found %t)", e.side, serial, want, ok)
		}
	}
	if e.kind == "rework" {
		want, ok := serialExploreReworkNew(l, out.Rework.Old)
		if !ok || out.Rework.New != want {
			fail("rework of %d chose new serial %d, want %d (found %t)", out.Rework.Old, out.Rework.New, want, ok)
		}
	}
	for side, p := range out.Pending {
		if slices.Contains(serialUnrecordedFroms(out), p.Serial) {
			fail("pending %s %d is the unrecorded old serial of a cancelled rework", side, p.Serial)
		}
	}
	for _, side := range []string{"L", "R"} {
		p, ok := l.Pending[side]
		if !ok || !p.Flashed {
			continue
		}
		if q, ok := out.Pending[side]; ok && q.Serial == p.Serial {
			if !q.Flashed {
				fail("flashed pending %s %d lost its flashed mark", side, p.Serial)
			}
			continue
		}
		if e.kind == "succeed" && e.side == side && out.doneOn(p.Serial, side) || out.voided(p.Serial) || e.kind == "start" {
			continue
		}
		fail("flashed pending %s %d left without a success on that side, a void or a new start", side, p.Serial)
	}
	// Written from the fields, apart from abort: it drops exactly an entry
	// not marked flashed.
	if e.kind == "abort" {
		want := l.clone()
		if !want.Pending[e.side].Flashed {
			delete(want.Pending, e.side)
		}
		got, errGot := encodeSerialLedger(out)
		wanted, errWant := encodeSerialLedger(want)
		if errGot != nil || errWant != nil || !bytes.Equal(got, wanted) {
			fail("%s %s %d gave %s, want %s", e.kind, e.side, serial, got, wanted)
		}
	}
	return bad
}

// Every sequence of events up to the depth, from one ledger with serials
// limited to 5, with duplicate states pruned.
func TestSerialExploreAllEvents(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("explores every event sequence")
	}
	now := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	first, err := newSerialLedger().setStart(1, serialExploreLimit)
	if err != nil {
		t.Fatal(err)
	}
	type node struct {
		l    serialLedger
		path []string
	}
	// Without -race depth 6 reaches 104,126 states in about 8 seconds on an
	// Apple silicon Mac; depth 7 would take several times longer. The explore
	// runs on one goroutine, so -race finds nothing here and only slows it:
	// depth 6 took 142 seconds and depth 5 took 34, so race builds stop at 5.
	maxDepth := 6
	if raceEnabled {
		maxDepth = 5
	}
	seen := map[string]bool{serialExploreKey(t, first): true}
	front := []node{{first, nil}}
	failures := 0
	skipBegins := 0
	for depth := 1; depth <= maxDepth && failures == 0; depth++ {
		var next []node
		for _, nd := range front {
			before := serialExploreKey(t, nd.l)
			for _, e := range serialExploreEvents(nd.l, now) {
				out, serial, err := e.apply(nd.l)
				path := append(slices.Clone(nd.path), fmt.Sprintf("%s %s %d", e.kind, e.side, serial))
				var bad []string
				if serialExploreKey(t, nd.l) != before {
					bad = append(bad, "event changed its input")
				}
				if err == nil && e.kind == "begin" && slices.ContainsFunc(serialUnrecordedFroms(nd.l), func(n uint64) bool {
					return n >= *nd.l.Start && n <= serialExploreLimit
				}) {
					skipBegins++
				}
				if err == nil {
					data, err := encodeSerialLedger(out)
					if err != nil {
						bad = append(bad, fmt.Sprintf("encode: %v", err))
					} else if back, err := decodeSerialLedger(data); err != nil {
						bad = append(bad, fmt.Sprintf("decode: %v", err))
					} else if again, _ := encodeSerialLedger(back); !bytes.Equal(again, data) {
						bad = append(bad, "round trip changed the ledger")
					} else {
						bad = append(bad, serialExploreCheck(nd.l, out, e, serial)...)
					}
				}
				for _, msg := range bad {
					if failures++; failures <= 15 {
						t.Errorf("%s\n  after: %s", msg, strings.Join(path, "; "))
					}
				}
				if err != nil || len(bad) > 0 {
					continue
				}
				if key := serialExploreKey(t, out); !seen[key] {
					seen[key] = true
					next = append(next, node{out, path})
				}
			}
		}
		t.Logf("depth %d: %d new states, %d in all", depth, len(next), len(seen))
		front = next
	}
	t.Logf("begins with an unrecorded old serial of a cancelled rework in range: %d", skipBegins)
	if failures == 0 && skipBegins == 0 {
		t.Error("the explore never began with an unrecorded old serial of a cancelled rework in range")
	}
}
