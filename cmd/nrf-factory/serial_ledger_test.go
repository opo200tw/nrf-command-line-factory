package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const serialTestLimit = maxSerialValue

var serialTestNow = time.Date(2031, 4, 5, 6, 7, 8, 9, time.FixedZone("test", 8*3600))

func serialRoundTrip(t *testing.T, l serialLedger) serialLedger {
	t.Helper()
	data, err := encodeSerialLedger(l)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	back, err := decodeSerialLedger(data)
	if err != nil {
		t.Fatalf("decode: %v\n%s", err, data)
	}
	again, err := encodeSerialLedger(back)
	if err != nil {
		t.Fatalf("re-encode: %v", err)
	}
	if !bytes.Equal(data, again) {
		t.Fatalf("round trip changed the ledger:\n%s\n%s", data, again)
	}
	return back
}

func serialMustJSON(t *testing.T, l serialLedger) string {
	t.Helper()
	data, err := encodeSerialLedger(l)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return string(data)
}

func serialWithStart(t *testing.T, start uint64) serialLedger {
	t.Helper()
	l, err := newSerialLedger().setStart(start, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	serialRoundTrip(t, l)
	return l
}

func serialBegin(t *testing.T, l serialLedger, side string) (serialLedger, uint64) {
	t.Helper()
	l, serial, err := l.begin(side, serialTestLimit, "flashing", serialTestNow)
	if err != nil {
		t.Fatalf("begin %s: %v", side, err)
	}
	serialRoundTrip(t, l)
	return l, serial
}

func serialFlash(t *testing.T, l serialLedger, side string) (serialLedger, uint64) {
	t.Helper()
	l, serial := serialBegin(t, l, side)
	l, err := l.succeed(side, serial, serialTestNow)
	if err != nil {
		t.Fatalf("succeed %s %d: %v", side, serial, err)
	}
	serialRoundTrip(t, l)
	return l, serial
}

func serialNext(t *testing.T, l serialLedger, side string) uint64 {
	t.Helper()
	n, err := l.nextSerial(side, serialTestLimit)
	if err != nil {
		t.Fatalf("next %s: %v", side, err)
	}
	return n
}

func serialPairs(t *testing.T, l serialLedger, pairs int) serialLedger {
	t.Helper()
	for range pairs {
		l, _ = serialFlash(t, l, "L")
		l, _ = serialFlash(t, l, "R")
	}
	return l
}

func TestSerialNextPerSide(t *testing.T) {
	tests := []struct {
		name         string
		start        uint64
		flashes      string
		wantL, wantR uint64
	}{
		{"nothing flashed", 7000, "", 7000, 7000},
		{"only L", 7000, "LLL", 7003, 7000},
		{"only R", 7000, "RR", 7000, 7002},
		{"interleaved", 7000, "LRLLR", 7003, 7002},
		{"start zero", 0, "LR", 1, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := serialWithStart(t, tt.start)
			want := map[string]uint64{"L": tt.start, "R": tt.start}
			for _, c := range tt.flashes {
				side := string(c)
				var got uint64
				l, got = serialFlash(t, l, side)
				if got != want[side] {
					t.Fatalf("%s flash got %d, want %d", side, got, want[side])
				}
				want[side]++
			}
			if got := serialNext(t, l, "L"); got != tt.wantL {
				t.Errorf("next L = %d, want %d", got, tt.wantL)
			}
			if got := serialNext(t, l, "R"); got != tt.wantR {
				t.Errorf("next R = %d, want %d", got, tt.wantR)
			}
		})
	}
}

func TestSerialStartUnset(t *testing.T) {
	l := newSerialLedger()
	if _, err := l.nextSerial("L", serialTestLimit); !errors.Is(err, errSerialStartUnset) {
		t.Errorf("next = %v, want errSerialStartUnset", err)
	}
	if _, _, err := l.begin("R", serialTestLimit, "x", serialTestNow); !errors.Is(err, errSerialStartUnset) {
		t.Errorf("begin = %v, want errSerialStartUnset", err)
	}
	if _, _, err := l.startRework(3, serialTestLimit); !errors.Is(err, errSerialStartUnset) {
		t.Errorf("startRework = %v, want errSerialStartUnset", err)
	}
	if _, _, err := serialWithStart(t, 1).begin("X", serialTestLimit, "x", serialTestNow); !errors.Is(err, errSerialSide) {
		t.Errorf("begin with side X = %v, want errSerialSide", err)
	}
}

func TestSerialOutcomes(t *testing.T) {
	tests := []struct {
		name        string
		apply       func(serialLedger, uint64) (serialLedger, error)
		wantPending bool
		wantFlashed bool
		wantReason  string
		wantNext    uint64
	}{
		{"failed before the flash command", func(l serialLedger, n uint64) (serialLedger, error) {
			return l.abort("L", n)
		}, false, false, "", 4200},
		{"flash command ran without success", func(l serialLedger, n uint64) (serialLedger, error) {
			return l.unconfirmed("L", n, "flash failed")
		}, true, true, "flash failed", 4200},
		{"read back not completed", func(l serialLedger, n uint64) (serialLedger, error) {
			return l.unconfirmed("L", n, "read back not completed")
		}, true, true, "read back not completed", 4200},
		{"read back mismatch", func(l serialLedger, n uint64) (serialLedger, error) {
			return l.unconfirmed("L", n, "serial mismatch")
		}, true, true, "serial mismatch", 4200},
		{"killed during the flash", func(l serialLedger, n uint64) (serialLedger, error) {
			return l.unconfirmed("L", n, serialStartedReason)
		}, true, true, serialStartedReason, 4200},
		{"killed before the flash command", func(l serialLedger, _ uint64) (serialLedger, error) {
			return l, nil
		}, true, false, "flashing", 4200},
		{"success", func(l serialLedger, n uint64) (serialLedger, error) {
			return l.succeed("L", n, serialTestNow)
		}, false, false, "", 4201},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, serial := serialBegin(t, serialWithStart(t, 4200), "L")
			if serial != 4200 {
				t.Fatalf("begin = %d, want 4200", serial)
			}
			l, err := tt.apply(l, serial)
			if err != nil {
				t.Fatal(err)
			}
			serialRoundTrip(t, l)
			p, pending := l.Pending["L"]
			if pending != tt.wantPending || (pending && (p.Serial != serial || p.Reason != tt.wantReason || p.Flashed != tt.wantFlashed)) {
				t.Errorf("pending = %+v (%v), want %v flashed %v reason %q", p, pending, tt.wantPending, tt.wantFlashed, tt.wantReason)
			}
			if got := l.recorded(serial); got != (tt.wantNext != serial) {
				t.Errorf("recorded(%d) = %v", serial, got)
			}
			if got := serialNext(t, l, "L"); got != tt.wantNext {
				t.Errorf("next L = %d, want %d", got, tt.wantNext)
			}
			if got := serialNext(t, l, "R"); got != 4200 {
				t.Errorf("next R = %d, want 4200", got)
			}
			again, next, err := l.begin("L", serialTestLimit, "retry", serialTestNow)
			if err != nil || next != tt.wantNext || len(again.Pending) != 1 {
				t.Errorf("next begin = %d, %v, pending %+v; want %d", next, err, again.Pending, tt.wantNext)
			}
		})
	}
}

func TestSerialPendingSurvivesRetryAndAbort(t *testing.T) {
	tests := []struct {
		name        string
		prepare     func(serialLedger, uint64) serialLedger
		wantFlashed bool
		wantReason  string
	}{
		{"unconfirmed then retried", func(l serialLedger, n uint64) serialLedger {
			l, err := l.unconfirmed("L", n, "read back not completed")
			if err != nil {
				t.Fatal(err)
			}
			return l
		}, true, "read back not completed"},
		{"read back from disk after a kill during the flash", func(l serialLedger, n uint64) serialLedger {
			l, err := l.unconfirmed("L", n, serialStartedReason)
			if err != nil {
				t.Fatal(err)
			}
			return serialRoundTrip(t, l)
		}, true, serialStartedReason},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, serial := serialBegin(t, serialWithStart(t, 8800), "L")
			l = tt.prepare(l, serial)
			l, again, err := l.begin("L", serialTestLimit, "retry", serialTestNow.Add(time.Hour))
			if err != nil || again != serial {
				t.Fatalf("retry begin = %d, %v; want %d", again, err, serial)
			}
			l, err = l.abort("L", serial)
			if err != nil {
				t.Fatal(err)
			}
			serialRoundTrip(t, l)
			p, ok := l.Pending["L"]
			if !ok || p.Serial != serial || p.Flashed != tt.wantFlashed || p.Reason != tt.wantReason || !p.Started.Equal(serialTime(serialTestNow)) {
				t.Fatalf("pending after the retried abort = %+v, %v", p, ok)
			}
			if _, next, err := l.begin("L", serialTestLimit, "again", serialTestNow); err != nil || next != serial {
				t.Errorf("next begin = %d, %v; want %d", next, err, serial)
			}
		})
	}
}

func TestSerialAbortClearsEntryNeverFlashed(t *testing.T) {
	l, serial := serialBegin(t, serialWithStart(t, 8800), "L")
	l = serialRoundTrip(t, l)
	l, again := serialBegin(t, l, "L")
	if again != serial {
		t.Fatalf("retry begin = %d, want %d", again, serial)
	}
	l, err := l.abort("L", serial)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Pending) != 0 || serialNext(t, l, "L") != serial {
		t.Errorf("after begin, reload, begin, abort = %s; want no pending", serialMustJSON(t, l))
	}
}

func serialMarkFlashed(t *testing.T, l serialLedger, side string, serial uint64) serialLedger {
	t.Helper()
	l, err := l.unconfirmed(side, serial, serialStartedReason)
	if err != nil {
		t.Fatalf("mark flashed %s %d: %v", side, serial, err)
	}
	serialRoundTrip(t, l)
	return l
}

func TestSerialRetryAfterLostOutcomeKeepsPending(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		l, serial := serialBegin(t, serialWithStart(t, 8800), "L")
		l = serialMarkFlashed(t, l, "L", serial)
		l, again := serialBegin(t, l, "L")
		if again != serial {
			t.Fatalf("retry begin = %d, want %d", again, serial)
		}
		l, err := l.abort("L", serial)
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := l.Pending["L"]; !ok || p.Serial != serial {
			t.Fatalf("pending after begin, begin, abort = %+v, %v; want %d kept", p, ok, serial)
		}
	})
	t.Run("rework serial", func(t *testing.T) {
		l, serial, err := serialPairs(t, serialWithStart(t, 1), 10).startRework(4, serialTestLimit)
		if err != nil {
			t.Fatal(err)
		}
		l, _ = serialBegin(t, l, "L")
		l = serialMarkFlashed(t, l, "L", serial)
		l, again := serialBegin(t, l, "L")
		if again != serial {
			t.Fatalf("retry begin = %d, want the rework serial %d", again, serial)
		}
		if l, err = l.abort("L", serial); err != nil {
			t.Fatal(err)
		}
		if p, ok := l.Pending["L"]; !ok || p.Serial != serial {
			t.Fatalf("pending after begin, begin, abort = %+v, %v; want %d kept", p, ok, serial)
		}
		if l, err = l.cancelRework(serialTestNow); err != nil {
			t.Fatal(err)
		}
		serialRoundTrip(t, l)
		if !l.voided(serial) || len(l.Pending) != 0 {
			t.Errorf("after cancel: void %+v pending %+v; want %d void", l.Void, l.Pending, serial)
		}
	})
}

func TestSerialBeginRefusesOtherPendingSerial(t *testing.T) {
	const at = `"2031-04-05T06:07:08Z"`
	l, err := decodeSerialLedger([]byte(`{"schema":1,"start":1,"pending":{"L":{"serial":3,"started":` + at + `,"reason":"r","flashed":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	before := serialMustJSON(t, l)
	if _, _, err := l.begin("L", serialTestLimit, "x", serialTestNow); !errors.Is(err, errSerialPendingConflict) {
		t.Errorf("begin = %v, want errSerialPendingConflict", err)
	}
	if serialMustJSON(t, l) != before {
		t.Error("refused begin changed the ledger")
	}
	if _, serial, err := l.begin("R", serialTestLimit, "x", serialTestNow); err != nil || serial != 1 {
		t.Errorf("begin R = %d, %v; want 1", serial, err)
	}
}

func TestSerialEventsRequireMatchingPending(t *testing.T) {
	base := serialWithStart(t, 10)
	started, serial := serialBegin(t, base, "L")
	tests := []struct {
		name  string
		apply func() error
	}{
		{"succeed without pending", func() error { _, err := base.succeed("L", 10, serialTestNow); return err }},
		{"succeed on the other side", func() error { _, err := started.succeed("R", serial, serialTestNow); return err }},
		{"succeed with another serial", func() error { _, err := started.succeed("L", serial+1, serialTestNow); return err }},
		{"abort without pending", func() error { _, err := base.abort("L", 10); return err }},
		{"unconfirmed with another serial", func() error { _, err := started.unconfirmed("L", serial+1, "x"); return err }},
		{"unconfirmed on the other side", func() error { _, err := started.unconfirmed("R", serial, "x"); return err }},
		{"abandon without pending", func() error { _, err := started.abandonPending("R", serialTestNow); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.apply(); !errors.Is(err, errSerialNotPending) {
				t.Errorf("err = %v, want errSerialNotPending", err)
			}
		})
	}
}

func TestSerialSetStart(t *testing.T) {
	used := serialWithStart(t, 300)
	for range 5 {
		used, _ = serialFlash(t, used, "L")
	}
	used, _ = serialFlash(t, used, "R")
	withPending, serial := serialBegin(t, used, "R")
	withPending, err := withPending.unconfirmed("R", serial, "flash failed")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name         string
		from         serialLedger
		start        uint64
		wantErr      error
		wantL, wantR uint64
		wantPending  bool
	}{
		{"first start", newSerialLedger(), 50, nil, 50, 50, false},
		{"same start keeps pending", withPending, 300, nil, 305, 301, true},
		{"changed start clears pending", withPending, 900, nil, 900, 900, false},
		{"lower start skips used serials", used, 302, nil, 305, 302, false},
		{"lower start before all used", used, 1, nil, 1, 1, false},
		{"above the limit", used, maxSerialValue + 1, errSerialOutOfRange, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, err := tt.from.setStart(tt.start, serialTestLimit)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			serialRoundTrip(t, l)
			if got := serialNext(t, l, "L"); got != tt.wantL {
				t.Errorf("next L = %d, want %d", got, tt.wantL)
			}
			if got := serialNext(t, l, "R"); got != tt.wantR {
				t.Errorf("next R = %d, want %d", got, tt.wantR)
			}
			if got := len(l.Pending) > 0; got != tt.wantPending {
				t.Errorf("pending = %+v, want present %v", l.Pending, tt.wantPending)
			}
		})
	}

	low, err := used.setStart(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	for want := uint64(1); want <= 307; want++ {
		if want >= 300 && want <= 304 {
			continue
		}
		var got uint64
		low, got = serialFlash(t, low, "L")
		if got != want {
			t.Fatalf("L after lowering the start got %d, want %d", got, want)
		}
	}
}

func TestSerialReworkScenario(t *testing.T) {
	l := serialWithStart(t, 1)
	for range 120 {
		l, _ = serialFlash(t, l, "L")
	}
	for range 100 {
		l, _ = serialFlash(t, l, "R")
	}

	l, serial, err := l.startRework(50, serialTestLimit)
	if err != nil || serial != 121 {
		t.Fatalf("startRework = %d, %v; want 121", serial, err)
	}
	serialRoundTrip(t, l)
	if _, err := l.setStart(1, serialTestLimit); !errors.Is(err, errSerialReworkActive) {
		t.Errorf("setStart during the rework = %v, want errSerialReworkActive", err)
	}
	if _, _, err := l.startRework(60, serialTestLimit); !errors.Is(err, errSerialReworkActive) {
		t.Errorf("second rework = %v, want errSerialReworkActive", err)
	}
	if l.voided(50) {
		t.Error("old serial void before any side of the rework succeeded")
	}

	l, got := serialFlash(t, l, "L")
	if got != 121 {
		t.Fatalf("rework L got %d, want 121", got)
	}
	if v, ok := l.Void[50]; !ok || !slices.Equal(v.Replacements, []uint64{121}) {
		t.Fatalf("void[50] = %+v, %v; want replaced by 121", v, ok)
	}
	if _, _, err := l.begin("L", serialTestLimit, "flashing", serialTestNow); !errors.Is(err, errSerialReworkSideDone) {
		t.Errorf("L again during the rework = %v, want errSerialReworkSideDone", err)
	}
	l, got = serialFlash(t, l, "R")
	if got != 121 || l.Rework != nil {
		t.Fatalf("rework R got %d, rework %+v; want 121 and finished", got, l.Rework)
	}

	if got := serialNext(t, l, "L"); got != 122 {
		t.Errorf("next L after the rework = %d, want 122", got)
	}
	for want := uint64(101); want <= 122; want++ {
		if want == 121 {
			continue
		}
		l, got = serialFlash(t, l, "R")
		if got != want {
			t.Fatalf("R after the rework got %d, want %d", got, want)
		}
	}

	l, err = l.setStart(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !l.voided(50) {
		t.Error("50 is no longer void")
	}
	for _, side := range []string{"L", "R"} {
		if got := serialNext(t, l, side); got == 50 {
			t.Errorf("next %s after resetting the start is the void serial 50", side)
		}
	}
}

func TestSerialReworkOtherStationSerial(t *testing.T) {
	l := serialWithStart(t, 1)
	if l.recorded(1) {
		t.Fatal("serial 1 recorded on an empty ledger")
	}
	l, serial, err := l.startRework(1, serialTestLimit)
	if err != nil || serial != 2 {
		t.Fatalf("rework of an unrecorded serial at the next number = %d, %v; want 2", serial, err)
	}
	l, _ = serialFlash(t, l, "R")
	l, _ = serialFlash(t, l, "L")
	if !l.voided(1) || l.Rework != nil {
		t.Fatalf("after the rework: void %+v rework %+v", l.Void, l.Rework)
	}
	for _, side := range []string{"L", "R"} {
		if got := serialNext(t, l, side); got != 3 {
			t.Errorf("next %s = %d, want 3 (1 void, 2 used by the rework)", side, got)
		}
	}

	far, serial, err := serialWithStart(t, 1).startRework(900, serialTestLimit)
	if err != nil || serial != 1 {
		t.Fatalf("rework of a serial above the next number = %d, %v; want 1", serial, err)
	}
	far, _ = serialFlash(t, far, "L")
	if !far.voided(900) {
		t.Error("old serial above the next number not void after the first side")
	}
}

func TestSerialReworkOfVoidSerial(t *testing.T) {
	l := serialPairs(t, serialWithStart(t, 1), 60)
	l, first, err := l.startRework(50, serialTestLimit)
	if err != nil || first != 61 {
		t.Fatalf("startRework(50) = %d, %v; want 61", first, err)
	}
	l, _ = serialFlash(t, l, "L")
	l, err = l.cancelRework(serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	firstVoid := l.Void[50]
	if !l.voided(61) || !slices.Equal(firstVoid.Replacements, []uint64{61}) {
		t.Fatalf("after cancel: void %+v", l.Void)
	}

	for _, old := range []uint64{50, 61} {
		t.Run(fmt.Sprint(old), func(t *testing.T) {
			again, serial, err := l.startRework(old, serialTestLimit)
			if err != nil || serial != 62 {
				t.Fatalf("startRework(%d) = %d, %v; want 62", old, serial, err)
			}
			again, _ = serialFlash(t, again, "R")
			again, _ = serialFlash(t, again, "L")
			v := again.Void[old]
			want := slices.Clone(l.Void[old].Replacements)
			want = append(want, 62)
			if !slices.Equal(v.Replacements, want) || !v.At.Equal(l.Void[old].At) {
				t.Errorf("void[%d] = %+v, want replacements %v and the first void time", old, v, want)
			}
			for _, side := range []string{"L", "R"} {
				if got := serialNext(t, again, side); got != 63 {
					t.Errorf("next %s = %d, want 63", side, got)
				}
			}
		})
	}
}

func TestSerialReworkRefusedWithPending(t *testing.T) {
	for _, flashed := range []bool{false, true} {
		l, serial := serialBegin(t, serialPairs(t, serialWithStart(t, 1), 3), "L")
		if flashed {
			var err error
			if l, err = l.unconfirmed("L", serial, "flash failed"); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := l.startRework(2, serialTestLimit); !errors.Is(err, errSerialPendingActive) {
			t.Errorf("flashed %v: startRework = %v, want errSerialPendingActive", flashed, err)
		}
	}
}

func TestSerialReworkCancel(t *testing.T) {
	tests := []struct {
		name        string
		doneSide    string
		pendingSide string
		unconfirmed bool
		wantVoid    []uint64
	}{
		{"before either side, nothing pending", "", "", false, nil},
		{"before either side, L begun", "", "L", false, []uint64{41}},
		{"before either side, L unconfirmed", "", "L", true, []uint64{41}},
		{"after L, nothing pending", "L", "", false, []uint64{30, 41}},
		{"after L, R unconfirmed", "L", "R", true, []uint64{30, 41}},
		{"after R, L begun", "R", "L", false, []uint64{30, 41}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := serialPairs(t, serialWithStart(t, 1), 40)
			l, serial, err := l.startRework(30, serialTestLimit)
			if err != nil || serial != 41 {
				t.Fatalf("startRework = %d, %v", serial, err)
			}
			if tt.doneSide != "" {
				l, _ = serialFlash(t, l, tt.doneSide)
			}
			if tt.pendingSide != "" {
				l, _ = serialBegin(t, l, tt.pendingSide)
				if tt.unconfirmed {
					if l, err = l.unconfirmed(tt.pendingSide, 41, "flash failed"); err != nil {
						t.Fatal(err)
					}
				}
			}
			l, err = l.cancelRework(serialTestNow)
			if err != nil {
				t.Fatal(err)
			}
			serialRoundTrip(t, l)
			if l.Rework != nil || len(l.Pending) != 0 {
				t.Errorf("after cancel: rework %+v pending %+v", l.Rework, l.Pending)
			}
			for _, n := range []uint64{30, 41} {
				if got, want := l.voided(n), slices.Contains(tt.wantVoid, n); got != want {
					t.Errorf("void(%d) = %v, want %v", n, got, want)
				}
			}
			if l.voided(41) && len(l.Void[41].Replacements) != 0 {
				t.Errorf("cancelled new serial has replacements %v", l.Void[41].Replacements)
			}
			for _, side := range []string{"L", "R"} {
				for range 3 {
					var got uint64
					l, got = serialFlash(t, l, side)
					if got == 41 && l.voided(41) {
						t.Fatalf("%s got the void rework serial 41", side)
					}
				}
			}
		})
	}
	if _, err := serialWithStart(t, 1).cancelRework(serialTestNow); !errors.Is(err, errSerialNoRework) {
		t.Errorf("cancel without a rework = %v, want errSerialNoRework", err)
	}
}

func TestSerialAbandonPending(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		l, serial := serialBegin(t, serialWithStart(t, 5), "L")
		l, err := l.unconfirmed("L", serial, "flash failed")
		if err != nil {
			t.Fatal(err)
		}
		l, err = l.abandonPending("L", serialTestNow)
		if err != nil {
			t.Fatal(err)
		}
		serialRoundTrip(t, l)
		if v, ok := l.Void[5]; !ok || len(v.Replacements) != 0 || len(l.Pending) != 0 {
			t.Fatalf("void %+v pending %+v", l.Void, l.Pending)
		}
		if got := serialNext(t, l, "L"); got != 6 {
			t.Errorf("next L = %d, want 6", got)
		}
		if got := serialNext(t, l, "R"); got != 6 {
			t.Errorf("next R = %d, want 6", got)
		}
	})
	t.Run("serial done on the other side", func(t *testing.T) {
		l, _ := serialFlash(t, serialWithStart(t, 5), "R")
		l, _ = serialBegin(t, l, "L")
		l, err := l.abandonPending("L", serialTestNow)
		if err != nil {
			t.Fatal(err)
		}
		serialRoundTrip(t, l)
		if !l.voided(5) || !l.doneOn(5, "R") {
			t.Errorf("void %+v done %+v", l.Void, l.Done)
		}
	})
	t.Run("both sides pending on the serial", func(t *testing.T) {
		l, _ := serialBegin(t, serialWithStart(t, 5), "L")
		l, _ = serialBegin(t, l, "R")
		l, err := l.abandonPending("R", serialTestNow)
		if err != nil {
			t.Fatal(err)
		}
		serialRoundTrip(t, l)
		if !l.voided(5) || len(l.Pending) != 0 {
			t.Errorf("void %+v pending %+v", l.Void, l.Pending)
		}
	})
	for _, doneFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("rework serial, one side done %v", doneFirst), func(t *testing.T) {
			l := serialPairs(t, serialWithStart(t, 1), 10)
			l, serial, err := l.startRework(4, serialTestLimit)
			if err != nil {
				t.Fatal(err)
			}
			if doneFirst {
				l, _ = serialFlash(t, l, "R")
			}
			l, _ = serialBegin(t, l, "L")
			viaCancel, err := l.cancelRework(serialTestNow)
			if err != nil {
				t.Fatal(err)
			}
			l, err = l.abandonPending("L", serialTestNow)
			if err != nil {
				t.Fatal(err)
			}
			serialRoundTrip(t, l)
			if got, want := serialMustJSON(t, l), serialMustJSON(t, viaCancel); got != want {
				t.Errorf("abandon of the rework serial:\n%s\nwant the same as cancelRework:\n%s", got, want)
			}
			if l.Rework != nil || !l.voided(serial) || l.voided(4) != doneFirst {
				t.Errorf("rework %+v void %+v", l.Rework, l.Void)
			}
		})
	}
}

func TestSerialCancelledNewRecordsFrom(t *testing.T) {
	tests := []struct {
		name        string
		doneSide    string
		pendingSide string
		unconfirmed bool
		abandon     bool
		wantVoid    bool
	}{
		{"cancel, nothing flashed", "", "", false, false, false},
		{"cancel, L begun", "", "L", false, false, true},
		{"cancel, L unconfirmed", "", "L", true, false, true},
		{"cancel after L", "L", "", false, false, true},
		{"cancel after L, R unconfirmed", "L", "R", true, false, true},
		{"abandon L begun", "", "L", false, true, true},
		{"abandon L unconfirmed", "", "L", true, true, true},
		{"abandon R after L", "L", "R", true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := serialPairs(t, serialWithStart(t, 1), 40)
			l, serial, err := l.startRework(30, serialTestLimit)
			if err != nil || serial != 41 {
				t.Fatalf("startRework = %d, %v", serial, err)
			}
			if tt.doneSide != "" {
				l, _ = serialFlash(t, l, tt.doneSide)
			}
			if tt.pendingSide != "" {
				l, _ = serialBegin(t, l, tt.pendingSide)
				if tt.unconfirmed {
					if l, err = l.unconfirmed(tt.pendingSide, 41, "flash failed"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tt.abandon {
				l, err = l.abandonPending(tt.pendingSide, serialTestNow)
			} else {
				l, err = l.cancelRework(serialTestNow)
			}
			if err != nil {
				t.Fatal(err)
			}
			l = serialRoundTrip(t, l)
			v, ok := l.Void[41]
			if ok != tt.wantVoid {
				t.Fatalf("void(41) = %v, want %v: %s", ok, tt.wantVoid, serialMustJSON(t, l))
			}
			if ok && (v.From == nil || *v.From != 30 || len(v.Replacements) != 0) {
				t.Errorf("void[41] = %+v, want from 30 and no replacements", v)
			}
			if old := l.Void[30]; old.From != nil {
				t.Errorf("void[30] = %+v, want no from", old)
			}
			if tt.doneSide != "" && !slices.Equal(l.Void[30].Replacements, []uint64{41}) {
				t.Errorf("void[30] = %+v, want replaced by 41", l.Void[30])
			}
		})
	}
	t.Run("plain abandon", func(t *testing.T) {
		l, serial := serialBegin(t, serialWithStart(t, 5), "L")
		l, err := l.abandonPending("L", serialTestNow)
		if err != nil {
			t.Fatal(err)
		}
		if v := l.Void[serial]; v.From != nil {
			t.Errorf("void[%d] = %+v, want no from", serial, v)
		}
	})
	t.Run("old serial zero", func(t *testing.T) {
		l := serialPairs(t, serialWithStart(t, 0), 3)
		l, serial, err := l.startRework(0, serialTestLimit)
		if err != nil || serial != 3 {
			t.Fatalf("startRework(0) = %d, %v; want 3", serial, err)
		}
		l, _ = serialBegin(t, l, "R")
		if l, err = l.cancelRework(serialTestNow); err != nil {
			t.Fatal(err)
		}
		if data := serialMustJSON(t, l); !strings.Contains(data, `"3":{"at":"2031-04-04T22:07:08Z","from":0}`) {
			t.Errorf("source old 0 not written: %s", data)
		}
		if v := serialRoundTrip(t, l).Void[3]; v.From == nil || *v.From != 0 {
			t.Errorf("void[3] read back = %+v, want from 0", v)
		}
	})
}

func TestSerialReworkOfCancelledNew(t *testing.T) {
	cancelled := func(t *testing.T, doneFirst bool) serialLedger {
		t.Helper()
		l := serialPairs(t, serialWithStart(t, 1), 3)
		l, serial, err := l.startRework(2, serialTestLimit)
		if err != nil || serial != 4 {
			t.Fatalf("startRework(2) = %d, %v; want 4", serial, err)
		}
		if doneFirst {
			l, _ = serialFlash(t, l, "R")
		}
		l, _ = serialBegin(t, l, "L")
		if l, err = l.unconfirmed("L", 4, "flash failed"); err != nil {
			t.Fatal(err)
		}
		if l, err = l.cancelRework(serialTestNow); err != nil {
			t.Fatal(err)
		}
		return serialRoundTrip(t, l)
	}

	t.Run("source old still in use", func(t *testing.T) {
		l := cancelled(t, false)
		before := serialMustJSON(t, l)
		_, _, err := l.startRework(4, serialTestLimit)
		var fromLive *serialReworkFromError
		if !errors.As(err, &fromLive) || !errors.Is(err, errSerialReworkFromLive) || *fromLive != (serialReworkFromError{Old: 4, From: 2, Root: 2}) {
			t.Fatalf("startRework(4) = %v, want refused toward 2", err)
		}
		if serialMustJSON(t, l) != before {
			t.Error("refused rework changed its input")
		}
		again, serial, err := l.startRework(2, serialTestLimit)
		if err != nil || serial != 5 {
			t.Fatalf("startRework(2) = %d, %v; want 5", serial, err)
		}
		if !again.reworkLinked(4) {
			t.Error("the cancelled new serial 4 is not linked to the rework of 2")
		}
	})
	t.Run("source old void", func(t *testing.T) {
		l := cancelled(t, true)
		if !l.voided(2) {
			t.Fatalf("2 not void after a side succeeded: %s", serialMustJSON(t, l))
		}
		again, serial, err := l.startRework(4, serialTestLimit)
		if err != nil || serial != 5 {
			t.Fatalf("startRework(4) = %d, %v; want 5", serial, err)
		}
		if !again.reworkLinked(2) {
			t.Error("the old serial 2 is not linked to the rework of 4")
		}
	})

	const at = `"2031-04-05T06:07:08Z"`
	tests := []struct {
		name string
		void string
		old  uint64
		want *serialReworkFromError
	}{
		{"two links to a live serial", `"4":{"at":` + at + `,"from":2},"6":{"at":` + at + `,"from":4}`, 6, &serialReworkFromError{Old: 6, From: 4, Root: 2}},
		{"two links to a void serial", `"2":{"at":` + at + `},"4":{"at":` + at + `,"from":2},"6":{"at":` + at + `,"from":4}`, 6, nil},
		{"links in a loop", `"4":{"at":` + at + `,"from":6},"6":{"at":` + at + `,"from":4}`, 6, nil},
		{"void without from", `"4":{"at":` + at + `}`, 4, nil},
		{"live old", `"4":{"at":` + at + `,"from":2}`, 2, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, err := decodeSerialLedger([]byte(`{"schema":1,"start":1,"void":{` + tt.void + `}}`))
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = l.startRework(tt.old, serialTestLimit)
			var fromLive *serialReworkFromError
			switch {
			case tt.want == nil && err != nil:
				t.Errorf("startRework(%d) = %v, want accepted", tt.old, err)
			case tt.want != nil && (!errors.As(err, &fromLive) || *fromLive != *tt.want):
				t.Errorf("startRework(%d) = %v, want %+v", tt.old, err, *tt.want)
			}
		})
	}
}

func serialCancelRework(t *testing.T, l serialLedger, old, wantNew uint64, side string) serialLedger {
	t.Helper()
	l, serial, err := l.startRework(old, serialTestLimit)
	if err != nil || serial != wantNew {
		t.Fatalf("startRework(%d) = %d, %v; want %d", old, serial, err, wantNew)
	}
	l, _ = serialBegin(t, l, side)
	if l, err = l.unconfirmed(side, wantNew, "flash failed"); err != nil {
		t.Fatal(err)
	}
	if l, err = l.cancelRework(serialTestNow); err != nil {
		t.Fatal(err)
	}
	if v := l.Void[wantNew]; v.From == nil || *v.From != old {
		t.Fatalf("void[%d] = %+v, want from %d", wantNew, v, old)
	}
	return serialRoundTrip(t, l)
}

func serialFlashSeq(t *testing.T, l serialLedger, side string, want ...uint64) serialLedger {
	t.Helper()
	for _, w := range want {
		var got uint64
		if l, got = serialFlash(t, l, side); got != w {
			t.Fatalf("%s flash got %d, want %d: %s", side, got, w, serialMustJSON(t, l))
		}
	}
	return l
}

// Another station's 7 is reworked here and the rework cancelled after L may
// have taken the new serial, so 7 is on a board this ledger knows nothing else
// about.
func TestSerialNextSkipsCancelledReworkSource(t *testing.T) {
	foreign := func(t *testing.T) serialLedger {
		t.Helper()
		return serialCancelRework(t, serialPairs(t, serialWithStart(t, 1), 3), 7, 4, "L")
	}
	t.Run("both sides skip it", func(t *testing.T) {
		l := foreign(t)
		if serialNext(t, l, "L") != 5 || serialNext(t, l, "R") != 5 {
			t.Fatalf("next = %d, %d; want 5", serialNext(t, l, "L"), serialNext(t, l, "R"))
		}
		l = serialFlashSeq(t, l, "L", 5, 6, 8)
		l = serialFlashSeq(t, l, "R", 5, 6, 8)
		if l.recorded(7) {
			t.Fatalf("7 handed out: %s", serialMustJSON(t, l))
		}
	})
	t.Run("a rework does not take it as the new serial", func(t *testing.T) {
		l := serialPairs(t, foreign(t), 2)
		if _, serial, err := l.startRework(1, serialTestLimit); err != nil || serial != 8 {
			t.Fatalf("startRework(1) = %d, %v; want 8", serial, err)
		}
		if _, serial, err := l.startRework(5, serialTestLimit); err != nil || serial != 8 {
			t.Fatalf("startRework(5) = %d, %v; want 8", serial, err)
		}
	})
	t.Run("a rework searching from below it skips it", func(t *testing.T) {
		l, err := foreign(t).setStart(6, serialTestLimit)
		if err != nil {
			t.Fatal(err)
		}
		l = serialFlashSeq(t, l, "R", 6)
		if l, err = l.setStart(1, serialTestLimit); err != nil {
			t.Fatal(err)
		}
		l = serialFlashSeq(t, l, "L", 5)
		if serialNext(t, l, "L") != 6 || serialNext(t, l, "R") != 5 {
			t.Fatalf("next = %d, %d; want 6, 5", serialNext(t, l, "L"), serialNext(t, l, "R"))
		}
		if _, serial, err := l.startRework(1, serialTestLimit); err != nil || serial != 8 {
			t.Fatalf("startRework(1) = %d, %v; want 8", serial, err)
		}
	})
	t.Run("a smaller start still skips it", func(t *testing.T) {
		l := serialPairs(t, foreign(t), 2)
		for _, start := range []uint64{7, 1} {
			var err error
			if l, err = l.setStart(start, serialTestLimit); err != nil {
				t.Fatal(err)
			}
			if serialNext(t, l, "L") != 8 || serialNext(t, l, "R") != 8 {
				t.Fatalf("start %d: next = %d, %d; want 8", start, serialNext(t, l, "L"), serialNext(t, l, "R"))
			}
		}
	})
	t.Run("it can still be reworked", func(t *testing.T) {
		l := foreign(t)
		l, serial, err := l.startRework(7, serialTestLimit)
		if err != nil || serial != 5 {
			t.Fatalf("startRework(7) = %d, %v; want 5", serial, err)
		}
		if !l.reworkLinked(4) {
			t.Error("the cancelled new serial 4 is not linked to the rework of 7")
		}
		l, _ = serialFlash(t, l, "L")
		l, _ = serialFlash(t, l, "R")
		if !l.voided(7) || l.Rework != nil {
			t.Fatalf("after the rework of 7: %s", serialMustJSON(t, l))
		}
		serialFlashSeq(t, l, "L", 6, 8)
	})
	t.Run("it can still be adopted from the chip", func(t *testing.T) {
		l := foreign(t)
		for _, side := range []string{"L", "R"} {
			var err error
			if l, err = l.reserve(side, 7, serialTestLimit, serialTestNow); err != nil {
				t.Fatalf("reserve %s 7: %v", side, err)
			}
			if l, err = l.adoptSucceed(side, 7, serialTestNow); err != nil {
				t.Fatalf("adoptSucceed %s 7: %v", side, err)
			}
			l = serialRoundTrip(t, l)
		}
		if l.Done[7].Chip != "LR" {
			t.Fatalf("done[7] = %+v", l.Done[7])
		}
		serialFlashSeq(t, l, "R", 5, 6, 8)
	})
	t.Run("the other side gets it once one side is done", func(t *testing.T) {
		l := serialWithStart(t, 1)
		l = serialFlashSeq(t, l, "L", 1, 2, 3, 4, 5, 6, 7)
		l = serialFlashSeq(t, l, "R", 1, 2, 3, 4, 5, 6)
		l = serialCancelRework(t, l, 7, 8, "L")
		if got := serialNext(t, l, "R"); got != 7 {
			t.Fatalf("next R = %d, want 7, the pair of the L board done with 7", got)
		}
		if got := serialNext(t, l, "L"); got != 9 {
			t.Fatalf("next L = %d, want 9", got)
		}
	})
	t.Run("a source that is this station's pair changes nothing", func(t *testing.T) {
		l := serialCancelRework(t, serialPairs(t, serialWithStart(t, 1), 3), 2, 4, "L")
		if serialNext(t, l, "L") != 5 || serialNext(t, l, "R") != 5 {
			t.Fatalf("next = %d, %d; want 5", serialNext(t, l, "L"), serialNext(t, l, "R"))
		}
		if _, serial, err := l.startRework(1, serialTestLimit); err != nil || serial != 5 {
			t.Fatalf("startRework(1) = %d, %v; want 5", serial, err)
		}
	})
}

func TestSerialSaveFailureKeepsPending(t *testing.T) {
	dir := t.TempDir()
	store := openTestSerialStore(t, dir)
	l, serial := serialBegin(t, serialWithStart(t, 1021), "L")
	if err := store.saveBeforeFlash("demo-earbud", l); err != nil {
		t.Fatal(err)
	}
	done, err := l.succeed("L", serial, serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	failRenames(t)
	if err := store.save("demo-earbud", done); err == nil {
		t.Fatal("save succeeded with a failing rename")
	}
	back, err := store.load("demo-earbud")
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := back.Pending["L"]; !ok || p.Serial != serial || back.recorded(serial) {
		t.Fatalf("reloaded ledger lost the pending flash: %+v", back)
	}
	if got := serialNext(t, back, "L"); got != serial {
		t.Errorf("next L after the failed save = %d, want %d", got, serial)
	}
}

func TestSerialExhausted(t *testing.T) {
	tests := []struct {
		name  string
		start uint64
		limit uint64
	}{
		{"encoding limit", 998, 999},
		{"limit above the page precision", maxSerialValue - 1, ^uint64(0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, err := newSerialLedger().setStart(tt.start, tt.limit)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				var serial uint64
				l, serial, err = l.begin("L", tt.limit, "flashing", serialTestNow)
				if err != nil {
					t.Fatal(err)
				}
				if l, err = l.succeed("L", serial, serialTestNow); err != nil {
					t.Fatal(err)
				}
			}
			serialRoundTrip(t, l)
			if _, err := l.nextSerial("L", tt.limit); !errors.Is(err, errSerialsExhausted) {
				t.Errorf("next L = %v, want errSerialsExhausted", err)
			}
			if _, _, err := l.startRework(1, tt.limit); !errors.Is(err, errSerialsExhausted) {
				t.Errorf("startRework = %v, want errSerialsExhausted", err)
			}
			if n, err := l.nextSerial("R", tt.limit); err != nil || n != tt.start {
				t.Errorf("next R = %d, %v; want %d", n, err, tt.start)
			}
		})
	}
	if _, err := newSerialLedger().setStart(1000, 999); !errors.Is(err, errSerialOutOfRange) {
		t.Errorf("start above the limit = %v, want errSerialOutOfRange", err)
	}
}

func TestSerialEventsDoNotChangeInput(t *testing.T) {
	l := serialPairs(t, serialWithStart(t, 1), 1)
	l = serialAdopt(t, serialReserve(t, l, "L", 50), "L", 50)
	l = serialReserve(t, l, "R", 60)
	l, _, _ = l.startRework(1, serialTestLimit)
	l, _ = serialFlash(t, l, "L")
	l, serial := serialBegin(t, l, "R")
	if len(l.Hold) == 0 || l.Done[50].Chip == "" || l.Rework == nil {
		t.Fatalf("input does not cover hold, chip and rework: %s", serialMustJSON(t, l))
	}
	before := serialMustJSON(t, l)
	events := map[string]func() (serialLedger, error){
		"reserve": func() (serialLedger, error) { return l.reserve("R", 70, serialTestLimit, serialTestNow) },
		"adoptSucceed": func() (serialLedger, error) {
			return l.adoptSucceed("R", 60, serialTestNow.Add(time.Hour))
		},
		"succeed": func() (serialLedger, error) { return l.succeed("R", serial, serialTestNow.Add(time.Hour)) },
		"abort":   func() (serialLedger, error) { return l.abort("R", serial) },
		"unconfirmed": func() (serialLedger, error) {
			return l.unconfirmed("R", serial, "changed")
		},
		"cancel":  func() (serialLedger, error) { return l.cancelRework(serialTestNow.Add(time.Hour)) },
		"abandon": func() (serialLedger, error) { return l.abandonPending("R", serialTestNow.Add(time.Hour)) },
	}
	for name, event := range events {
		out, err := event()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		serialRoundTrip(t, out)
		if serialMustJSON(t, out) == before {
			t.Errorf("%s left the ledger unchanged", name)
		}
		for n, d := range out.Done {
			if d.L != nil {
				*d.L = time.Time{}
			}
			d.Chip = "RL"
			out.Done[n] = d
		}
		for n, h := range out.Hold {
			if h.R != nil {
				*h.R = time.Time{}
			}
			delete(out.Hold, n)
		}
		for _, v := range out.Void {
			for i := range v.Replacements {
				v.Replacements[i] = 999
			}
		}
		for side := range out.Pending {
			delete(out.Pending, side)
		}
		if got := serialMustJSON(t, l); got != before {
			t.Fatalf("%s changed its input:\n%s\nwant\n%s", name, got, before)
		}
	}
}

func serialReserve(t *testing.T, l serialLedger, side string, serial uint64) serialLedger {
	t.Helper()
	l, err := l.reserve(side, serial, serialTestLimit, serialTestNow)
	if err != nil {
		t.Fatalf("reserve %s %d: %v", side, serial, err)
	}
	return serialRoundTrip(t, l)
}

func serialAdopt(t *testing.T, l serialLedger, side string, serial uint64) serialLedger {
	t.Helper()
	l, err := l.adoptSucceed(side, serial, serialTestNow)
	if err != nil {
		t.Fatalf("adoptSucceed %s %d: %v", side, serial, err)
	}
	return serialRoundTrip(t, l)
}

func serialExpectNext(t *testing.T, l serialLedger, want uint64) {
	t.Helper()
	for _, side := range []string{"L", "R"} {
		if got := serialNext(t, l, side); got != want {
			t.Errorf("next %s = %d, want %d", side, got, want)
		}
	}
}

func TestSerialReserve(t *testing.T) {
	stamp := serialTime(serialTestNow)
	later := serialTestNow.Add(time.Hour)
	t.Run("not in the ledger", func(t *testing.T) {
		l, pending := serialBegin(t, serialWithStart(t, 100), "L")
		out := serialReserve(t, l, "L", 500)
		if h := out.Hold[500]; h.L == nil || !h.L.Equal(stamp) || h.R != nil {
			t.Errorf("hold[500] = %+v, want L at %v", h, stamp)
		}
		if p := out.Pending["L"]; p.Serial != pending || len(out.Pending) != 1 {
			t.Errorf("pending = %+v, want L %d untouched", out.Pending, pending)
		}
	})
	t.Run("below the start serial", func(t *testing.T) {
		out := serialReserve(t, serialWithStart(t, 100), "R", 7)
		if !out.heldOn(7, "R") {
			t.Errorf("hold = %+v", out.Hold)
		}
	})
	t.Run("already held on this side", func(t *testing.T) {
		l := serialReserve(t, serialWithStart(t, 100), "L", 500)
		out, err := l.reserve("L", 500, serialTestLimit, later)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := serialMustJSON(t, out), serialMustJSON(t, l); got != want {
			t.Errorf("second reserve changed the ledger:\n%s\nwant\n%s", got, want)
		}
	})
	t.Run("held on the other side", func(t *testing.T) {
		l := serialReserve(t, serialWithStart(t, 100), "L", 500)
		out, err := l.reserve("R", 500, serialTestLimit, later)
		if err != nil {
			t.Fatal(err)
		}
		serialRoundTrip(t, out)
		if h := out.Hold[500]; !h.L.Equal(stamp) || h.R == nil || !h.R.Equal(serialTime(later)) {
			t.Errorf("hold[500] = %+v, want both sides with their own times", h)
		}
	})
	t.Run("done on the other side", func(t *testing.T) {
		l, n := serialFlash(t, serialWithStart(t, 100), "L")
		out := serialReserve(t, l, "R", n)
		if !out.heldOn(n, "R") || !out.doneOn(n, "L") {
			t.Errorf("hold %+v done %+v", out.Hold, out.Done)
		}
	})

	paired := serialPairs(t, serialWithStart(t, 1), 4)
	reworked, newSerial, err := paired.startRework(2, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	voided, _ := serialBegin(t, serialWithStart(t, 2), "L")
	if voided, err = voided.abandonPending("L", serialTestNow); err != nil {
		t.Fatal(err)
	}
	withPending, _ := serialBegin(t, serialWithStart(t, 30), "R")
	tests := []struct {
		name    string
		l       serialLedger
		side    string
		serial  uint64
		limit   uint64
		wantErr error
	}{
		{"unknown side", serialWithStart(t, 1), "X", 5, serialTestLimit, errSerialSide},
		{"start not set", newSerialLedger(), "L", 5, serialTestLimit, errSerialStartUnset},
		{"above the limit", serialWithStart(t, 1), "L", 1000, 999, errSerialOutOfRange},
		{"above the page precision", serialWithStart(t, 1), "L", maxSerialValue + 1, ^uint64(0), errSerialOutOfRange},
		{"void", voided, "R", 2, serialTestLimit, errSerialAdoptVoid},
		{"old serial of the rework", reworked, "L", 2, serialTestLimit, errSerialAdoptRework},
		{"new serial of the rework", reworked, "L", newSerial, serialTestLimit, errSerialAdoptRework},
		{"pending on this side", withPending, "R", 30, serialTestLimit, errSerialAdoptPending},
		{"pending on the other side", withPending, "L", 30, serialTestLimit, errSerialAdoptPending},
		{"done on this side", paired, "R", 3, serialTestLimit, errSerialAdoptDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := serialMustJSON(t, tt.l)
			if _, err := tt.l.reserve(tt.side, tt.serial, tt.limit, serialTestNow); !errors.Is(err, tt.wantErr) {
				t.Errorf("reserve = %v, want %v", err, tt.wantErr)
			}
			if serialMustJSON(t, tt.l) != before {
				t.Error("refused reserve changed the ledger")
			}
		})
	}
	if _, err := serialWithStart(t, 1).reserve("L", 999, 999, serialTestNow); err != nil {
		t.Errorf("reserve at the limit = %v", err)
	}
}

func TestSerialAdoptSucceed(t *testing.T) {
	t.Run("done on this side is a no-op", func(t *testing.T) {
		l, n := serialFlash(t, serialWithStart(t, 10), "L")
		l, other := serialBegin(t, l, "L")
		before := serialMustJSON(t, l)
		out, err := l.adoptSucceed("L", n, serialTestNow.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if got := serialMustJSON(t, out); got != before {
			t.Errorf("adoptSucceed of a done serial changed the ledger:\n%s\nwant\n%s", got, before)
		}
		if p := out.Pending["L"]; p.Serial != other {
			t.Errorf("pending L = %+v, want %d kept", p, other)
		}
	})
	t.Run("held on this side", func(t *testing.T) {
		l, pending := serialBegin(t, serialWithStart(t, 10), "R")
		l = serialReserve(t, l, "L", 500)
		l = serialReserve(t, l, "R", 500)
		l = serialAdopt(t, l, "L", 500)
		if d := l.Done[500]; d.L == nil || d.R != nil || d.Chip != "L" {
			t.Errorf("done[500] = %+v, want L from the chip", d)
		}
		if h := l.Hold[500]; h.L != nil || h.R == nil {
			t.Errorf("hold[500] = %+v, want R only", h)
		}
		if p := l.Pending["R"]; p.Serial != pending {
			t.Errorf("pending R = %+v, want %d untouched", p, pending)
		}
		l = serialAdopt(t, l, "R", 500)
		if d := l.Done[500]; d.L == nil || d.R == nil || d.Chip != "LR" {
			t.Errorf("done[500] = %+v, want both sides from the chip", d)
		}
		if len(l.Hold) != 0 {
			t.Errorf("hold = %+v, want empty", l.Hold)
		}
		if p := l.Pending["R"]; p.Serial != pending {
			t.Errorf("pending R = %+v, want %d untouched", p, pending)
		}
	})
	heldL := serialReserve(t, serialWithStart(t, 10), "L", 500)
	doneThenVoid, _ := serialFlash(t, serialWithStart(t, 10), "L")
	doneThenVoid, _ = serialBegin(t, doneThenVoid, "R")
	doneThenVoid, err := doneThenVoid.abandonPending("R", serialTestNow)
	if err != nil || !doneThenVoid.voided(10) || !doneThenVoid.doneOn(10, "L") {
		t.Fatalf("setup: %v %+v", err, doneThenVoid)
	}
	heldOld, _, err := serialReserve(t, serialPairs(t, serialWithStart(t, 1), 2), "L", 600).startRework(600, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	reworkNew, newSerial, err := serialPairs(t, serialWithStart(t, 1), 2).startRework(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	reworkNew, _ = serialFlash(t, reworkNew, "L")
	t.Run("new serial of a rework, done on this side, is a no-op", func(t *testing.T) {
		before := serialMustJSON(t, reworkNew)
		out, err := reworkNew.adoptSucceed("L", newSerial, serialTestNow.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if got := serialMustJSON(t, out); got != before {
			t.Errorf("reflash of the rework new serial changed the ledger:\n%s\nwant\n%s", got, before)
		}
	})
	tests := []struct {
		name    string
		l       serialLedger
		side    string
		serial  uint64
		wantErr error
	}{
		{"not reserved", serialWithStart(t, 10), "L", 500, errSerialNotReserved},
		{"reserved on the other side", heldL, "R", 500, errSerialNotReserved},
		{"pending, not reserved", func() serialLedger { l, _ := serialBegin(t, serialWithStart(t, 10), "L"); return l }(), "L", 10, errSerialNotReserved},
		{"unknown side", heldL, "X", 500, errSerialSide},
		{"void, though done on this side", doneThenVoid, "L", 10, errSerialAdoptVoid},
		{"reserved, then the old serial of a rework", heldOld, "L", 600, errSerialAdoptRework},
		{"new serial of a rework, not done on this side", reworkNew, "R", newSerial, errSerialAdoptRework},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := serialMustJSON(t, tt.l)
			if _, err := tt.l.adoptSucceed(tt.side, tt.serial, serialTestNow); !errors.Is(err, tt.wantErr) {
				t.Errorf("adoptSucceed = %v, want %v", err, tt.wantErr)
			}
			if serialMustJSON(t, tt.l) != before {
				t.Error("refused adoptSucceed changed the ledger")
			}
		})
	}
}

func TestSerialNextSkipsAdoptedSerials(t *testing.T) {
	l := serialWithStart(t, 100)
	l = serialReserve(t, l, "L", 100)
	serialExpectNext(t, l, 101)
	l = serialReserve(t, l, "R", 101)
	serialExpectNext(t, l, 102)
	l = serialAdopt(t, l, "L", 100)
	serialExpectNext(t, l, 102)
	l, serial, err := l.startRework(5, serialTestLimit)
	if err != nil || serial != 102 {
		t.Fatalf("startRework = %d, %v; want 102 past the adopted serials", serial, err)
	}
	held := serialReserve(t, serialWithStart(t, 100), "L", 101)
	if _, serial, err = held.startRework(100, serialTestLimit); err != nil || serial != 102 {
		t.Fatalf("startRework(100) = %d, %v; want 102 past the old serial and the reserved 101", serial, err)
	}
}

func TestSerialAdoptAcrossBoards(t *testing.T) {
	l := serialWithStart(t, 498)
	l = serialReserve(t, l, "L", 500)
	l = serialAdopt(t, l, "L", 500)
	var got []uint64
	for range 3 {
		var n uint64
		l, n = serialFlash(t, l, "L")
		got = append(got, n)
		l, n = serialFlash(t, l, "R")
		got = append(got, n)
	}
	if want := []uint64{498, 498, 499, 499, 501, 501}; !slices.Equal(got, want) {
		t.Fatalf("flashes after adopting 500 on L = %v, want %v", got, want)
	}
	l = serialReserve(t, l, "R", 500)
	l = serialAdopt(t, l, "R", 500)
	if d := l.Done[500]; d.L == nil || d.R == nil || d.Chip != "LR" || len(l.Hold) != 0 {
		t.Fatalf("done[500] = %+v hold %+v; want both sides from the chip and no hold", d, l.Hold)
	}
	serialExpectNext(t, l, 502)
}

func TestSerialReserveSurvivesFailedFlash(t *testing.T) {
	l := serialReserve(t, serialWithStart(t, 500), "L", 500)
	l = serialRoundTrip(t, l)
	if !l.heldOn(500, "L") {
		t.Fatalf("hold after a restart = %+v", l.Hold)
	}
	serialExpectNext(t, l, 501)
	l, n := serialFlash(t, l, "L")
	if n != 501 {
		t.Fatalf("flash after the failed adoption got %d, want 501", n)
	}
	before := serialMustJSON(t, l)
	again, err := l.reserve("L", 500, serialTestLimit, serialTestNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if serialMustJSON(t, again) != before {
		t.Error("reserving again for the returning board changed the ledger")
	}
	l = serialAdopt(t, again, "L", 500)
	if d := l.Done[500]; d.L == nil || d.Chip != "L" || len(l.Hold) != 0 {
		t.Errorf("done[500] = %+v hold %+v", d, l.Hold)
	}
}

func TestSerialAdoptOwnSerialOnTheOtherSide(t *testing.T) {
	l, n := serialFlash(t, serialWithStart(t, 10), "L")
	if got := serialNext(t, l, "R"); got != n {
		t.Fatalf("next R = %d, want %d", got, n)
	}
	l = serialReserve(t, l, "R", n)
	if got := serialNext(t, l, "R"); got == n {
		t.Fatalf("next R = %d while %d is reserved", got, n)
	}
	l = serialAdopt(t, l, "R", n)
	if d := l.Done[n]; d.L == nil || d.R == nil || d.Chip != "R" {
		t.Errorf("done[%d] = %+v, want R from the chip and L from this station", n, d)
	}
	serialExpectNext(t, l, n+1)
}

func TestSerialAdoptReflashOfDoneSerial(t *testing.T) {
	l, n := serialFlash(t, serialWithStart(t, 10), "L")
	l, other := serialBegin(t, l, "L")
	before, err := encodeSerialLedger(l)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.reserve("L", n, serialTestLimit, serialTestNow); !errors.Is(err, errSerialAdoptDone) {
		t.Fatalf("reserve of a done serial = %v, want errSerialAdoptDone", err)
	}
	out := serialAdopt(t, l, "L", n)
	after, err := encodeSerialLedger(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Errorf("reflash changed the ledger:\n%s\nwant\n%s", after, before)
	}
	if p := out.Pending["L"]; p.Serial != other {
		t.Errorf("pending L = %+v, want %d kept", p, other)
	}
}

func TestSerialVoidRemovesReserve(t *testing.T) {
	t.Run("reserved serial as the rework old serial", func(t *testing.T) {
		l := serialReserve(t, serialPairs(t, serialWithStart(t, 1), 3), "L", 700)
		l, serial, err := l.startRework(700, serialTestLimit)
		if err != nil || serial != 4 {
			t.Fatalf("startRework(700) = %d, %v; want 4", serial, err)
		}
		serialRoundTrip(t, l)
		l, _ = serialFlash(t, l, "L")
		if v, ok := l.Void[700]; !ok || !slices.Equal(v.Replacements, []uint64{4}) {
			t.Fatalf("void[700] = %+v, %v", v, ok)
		}
		if _, ok := l.Hold[700]; ok {
			t.Errorf("hold %+v still has the void serial 700", l.Hold)
		}
		if err := l.validate(); err != nil {
			t.Error(err)
		}
	})
	t.Run("adopted serial as the rework old serial", func(t *testing.T) {
		l := serialAdopt(t, serialReserve(t, serialPairs(t, serialWithStart(t, 1), 3), "L", 800), "L", 800)
		l, _, err := l.startRework(800, serialTestLimit)
		if err != nil {
			t.Fatal(err)
		}
		l, _ = serialFlash(t, l, "R")
		if !l.voided(800) || l.Done[800].Chip != "L" {
			t.Errorf("void %+v done[800] %+v; want void with the chip mark kept", l.Void, l.Done[800])
		}
	})
}

func TestSerialSetStartKeepsReserve(t *testing.T) {
	l := serialReserve(t, serialWithStart(t, 1), "R", 50)
	l, err := l.setStart(40, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	serialRoundTrip(t, l)
	if !l.heldOn(50, "R") {
		t.Fatalf("hold after a new start = %+v", l.Hold)
	}
	for want := uint64(40); want <= 52; want++ {
		if want == 50 {
			continue
		}
		var got uint64
		if l, got = serialFlash(t, l, "L"); got != want {
			t.Fatalf("L got %d, want %d", got, want)
		}
	}
}

func TestSerialAdoptSucceedGrowth(t *testing.T) {
	const largest = maxSerialValue
	base, err := newSerialLedger().setStart(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]serialLedger{
		"reserved on this side only": serialReserve(t, base, "L", largest),
		"reserved on both sides":     serialReserve(t, serialReserve(t, base, "R", largest), "L", largest),
		"other side from the chip":   serialReserve(t, serialAdopt(t, serialReserve(t, base, "R", largest), "R", largest), "L", largest),
	}
	ownR, _ := newSerialLedger().setStart(largest, serialTestLimit)
	ownR, _ = serialFlash(t, ownR, "R")
	cases["other side from this station"] = serialReserve(t, ownR, "L", largest)
	for name, l := range cases {
		done, err := l.adoptSucceed("L", largest, serialTestNow)
		if err != nil {
			t.Fatal(err)
		}
		growth := len(serialMustJSON(t, done)) - len(serialMustJSON(t, l))
		t.Logf("%s: adoptSucceed grows the ledger by %d bytes", name, growth)
		if growth >= 100 {
			t.Errorf("%s grows the ledger by %d bytes; the reserve comment says under 100", name, growth)
		}
	}
}

func TestSerialLedgerDecode(t *testing.T) {
	const at = `"2031-04-05T06:07:08Z"`
	pretty, err := json.MarshalIndent(serialPairs(t, serialWithStart(t, 7), 2), "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		data    string
		wantErr error
	}{
		{"empty", `{"schema":1}`, nil},
		{"start only", `{"schema":1,"start":5}`, nil},
		{"extra whitespace", string(pretty) + "\n\n", nil},
		{"cancelled rework after one side", `{"schema":1,"start":1,"done":{"7":{"L":` + at + `}},` +
			`"void":{"3":{"at":` + at + `,"replacements":[7]},"7":{"at":` + at + `}}}`, nil},
		{"rework half done", `{"schema":1,"start":1,"done":{"7":{"R":` + at + `}},` +
			`"void":{"3":{"at":` + at + `,"replacements":[7]}},"rework":{"old":3,"new":7}}`, nil},
		{"rework of a void serial", `{"schema":1,"start":1,"void":{"3":{"at":` + at + `,"replacements":[5]}},"rework":{"old":3,"new":7}}`, nil},
		{"void with a source old", `{"schema":1,"start":1,"void":{"4":{"at":` + at + `,"from":2}}}`, nil},
		{"source old zero", `{"schema":1,"start":0,"void":{"4":{"at":` + at + `,"from":0}}}`, nil},
		{"source old beside replacements", `{"schema":1,"start":1,"done":{"7":{"L":` + at + `}},` +
			`"void":{"3":{"at":` + at + `,"replacements":[7]},"7":{"at":` + at + `,"from":3}}}`, nil},
		{"source old before the time", `{"schema":1,"start":1,"void":{"4":{"from":2,"at":` + at + `}}}`, errSerialLedgerInvalid},
		{"source old null", `{"schema":1,"start":1,"void":{"4":{"at":` + at + `,"from":null}}}`, errSerialLedgerInvalid},
		{"source old as text", `{"schema":1,"start":1,"void":{"4":{"at":` + at + `,"from":"2"}}}`, errSerialLedgerInvalid},
		{"source old in another case", `{"schema":1,"start":1,"void":{"4":{"at":` + at + `,"From":2}}}`, errSerialLedgerInvalid},
		{"source old twice", `{"schema":1,"start":1,"void":{"4":{"at":` + at + `,"from":2,"from":3}}}`, errSerialLedgerInvalid},
		{"source old is itself", `{"schema":1,"start":1,"void":{"4":{"at":` + at + `,"from":4}}}`, errSerialLedgerConflict},
		{"source old above the limit", `{"schema":1,"start":1,"void":{"4":{"at":` + at + `,"from":9007199254740992}}}`, errSerialLedgerConflict},
		{"not JSON", `{"schema":1,`, errSerialLedgerInvalid},
		{"empty file", ``, errSerialLedgerInvalid},
		{"trailing data", `{"schema":1} {}`, errSerialLedgerInvalid},
		{"unknown field", `{"schema":1,"next":4}`, errSerialLedgerInvalid},
		{"serial not a number", `{"schema":1,"start":1,"done":{"x":{"L":` + at + `}}}`, errSerialLedgerInvalid},
		{"negative start", `{"schema":1,"start":-1}`, errSerialLedgerInvalid},
		{"7 and 007 together", `{"schema":1,"start":1,"done":{"007":{"R":` + at + `},"7":{"L":` + at + `}}}`, errSerialLedgerInvalid},
		{"leading zero key", `{"schema":1,"start":1,"done":{"07":{"L":` + at + `}}}`, errSerialLedgerInvalid},
		{"duplicate start", `{"schema":1,"start":1,"start":9}`, errSerialLedgerInvalid},
		{"field name in another case", `{"schema":1,"Start":1}`, errSerialLedgerInvalid},
		{"side in another case", `{"schema":1,"start":1,"done":{"1":{"l":` + at + `}}}`, errSerialLedgerInvalid},
		{"newer schema", `{"schema":2,"start":1,"other":true}`, errSerialLedgerSchema},
		{"schema missing", `{"start":1}`, errSerialLedgerSchema},
		{"schema as text", `{"schema":"1"}`, errSerialLedgerSchema},
		{"records without start", `{"schema":1,"done":{"1":{"L":` + at + `}}}`, errSerialLedgerConflict},
		{"start above the limit", `{"schema":1,"start":9007199254740992}`, errSerialLedgerConflict},
		{"done entry without a side", `{"schema":1,"start":1,"done":{"1":{}}}`, errSerialLedgerConflict},
		{"void without time", `{"schema":1,"start":1,"void":{"1":{"at":"0001-01-01T00:00:00Z"}}}`, errSerialLedgerConflict},
		{"rework new serial void", `{"schema":1,"start":1,"void":{"7":{"at":` + at + `}},"rework":{"old":3,"new":7}}`, errSerialLedgerConflict},
		{"rework onto itself", `{"schema":1,"start":1,"rework":{"old":3,"new":3}}`, errSerialLedgerConflict},
		{"old replaced before any side", `{"schema":1,"start":1,"void":{"3":{"at":` + at + `,"replacements":[7]}},"rework":{"old":3,"new":7}}`, errSerialLedgerConflict},
		{"rework both sides done", `{"schema":1,"start":1,"done":{"7":{"L":` + at + `,"R":` + at + `}},` +
			`"void":{"3":{"at":` + at + `,"replacements":[7]}},"rework":{"old":3,"new":7}}`, errSerialLedgerConflict},
		{"pending on an unknown side", `{"schema":1,"start":1,"pending":{"X":{"serial":1,"started":` + at + `,"reason":"r"}}}`, errSerialLedgerConflict},
		{"pending already done", `{"schema":1,"start":1,"done":{"1":{"L":` + at + `}},` +
			`"pending":{"L":{"serial":1,"started":` + at + `,"reason":"r"}}}`, errSerialLedgerConflict},
		{"pending on a void serial", `{"schema":1,"start":1,"void":{"1":{"at":` + at + `}},` +
			`"pending":{"R":{"serial":1,"started":` + at + `,"reason":"r"}}}`, errSerialLedgerConflict},
		{"hold on both sides", `{"schema":1,"start":1,"hold":{"9":{"L":` + at + `,"R":` + at + `}}}`, nil},
		{"hold beside the other side done", `{"schema":1,"start":1,"done":{"9":{"L":` + at + `}},"hold":{"9":{"R":` + at + `}}}`, nil},
		{"hold on the old serial of a rework", `{"schema":1,"start":1,"hold":{"3":{"L":` + at + `}},"rework":{"old":3,"new":7}}`, nil},
		{"chip on both sides", `{"schema":1,"start":1,"done":{"9":{"L":` + at + `,"R":` + at + `,"chip":"LR"}}}`, nil},
		{"chip on a void serial", `{"schema":1,"start":1,"done":{"10":{"L":` + at + `,"R":` + at + `},"9":{"L":` + at + `,"chip":"L"}},` +
			`"void":{"9":{"at":` + at + `,"replacements":[10]}}}`, nil},
		{"hold without start", `{"schema":1,"hold":{"9":{"L":` + at + `}}}`, errSerialLedgerConflict},
		{"hold without a side", `{"schema":1,"start":1,"hold":{"9":{}}}`, errSerialLedgerConflict},
		{"hold on an unknown side", `{"schema":1,"start":1,"hold":{"9":{"X":` + at + `}}}`, errSerialLedgerInvalid},
		{"hold side in another case", `{"schema":1,"start":1,"hold":{"9":{"l":` + at + `}}}`, errSerialLedgerInvalid},
		{"hold above the limit", `{"schema":1,"start":1,"hold":{"9007199254740992":{"L":` + at + `}}}`, errSerialLedgerConflict},
		{"hold on a void serial", `{"schema":1,"start":1,"void":{"9":{"at":` + at + `}},"hold":{"9":{"L":` + at + `}}}`, errSerialLedgerConflict},
		{"hold on a side already done", `{"schema":1,"start":1,"done":{"9":{"L":` + at + `}},"hold":{"9":{"L":` + at + `}}}`, errSerialLedgerConflict},
		{"hold on a pending serial", `{"schema":1,"start":1,"hold":{"9":{"L":` + at + `}},` +
			`"pending":{"R":{"serial":9,"started":` + at + `,"reason":"r"}}}`, errSerialLedgerConflict},
		{"hold on the new serial of a rework", `{"schema":1,"start":1,"hold":{"7":{"L":` + at + `}},"rework":{"old":3,"new":7}}`, errSerialLedgerConflict},
		{"chip in the other order", `{"schema":1,"start":1,"done":{"9":{"L":` + at + `,"R":` + at + `,"chip":"RL"}}}`, errSerialLedgerConflict},
		{"chip of an unknown side", `{"schema":1,"start":1,"done":{"9":{"L":` + at + `,"chip":"X"}}}`, errSerialLedgerConflict},
		{"chip on a side not done", `{"schema":1,"start":1,"done":{"9":{"L":` + at + `,"chip":"R"}}}`, errSerialLedgerConflict},
		{"chip on L with only R done", `{"schema":1,"start":1,"done":{"9":{"R":` + at + `,"chip":"L"}}}`, errSerialLedgerConflict},
		{"empty chip written out", `{"schema":1,"start":1,"done":{"9":{"L":` + at + `,"chip":""}}}`, errSerialLedgerInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, err := decodeSerialLedger([]byte(tt.data))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil {
				serialRoundTrip(t, l)
			}
		})
	}
}

func TestSerialTimesStoredToTheSecond(t *testing.T) {
	l, _ := serialFlash(t, serialWithStart(t, 1), "L")
	data := serialMustJSON(t, l)
	if !strings.Contains(data, `"L":"2031-04-04T22:07:08Z"`) {
		t.Errorf("stored success time not in whole UTC seconds: %s", data)
	}
	if strings.Contains(data, "\n ") || strings.Count(data, "\n") != 1 {
		t.Errorf("stored ledger is not compact: %q", data)
	}
}

func TestSerialReasonNormalized(t *testing.T) {
	tests := []struct {
		name   string
		reason string
		want   string
	}{
		{"invalid UTF-8", "read \xff\xfe back \xc3", "read � back �"},
		{"short", "flash failed", "flash failed"},
		{"at the cap", strings.Repeat("a", maxSerialReasonBytes+10), strings.Repeat("a", maxSerialReasonBytes)},
		{"cut inside a character", "a" + strings.Repeat("é", maxSerialReasonBytes), "a" + strings.Repeat("é", maxSerialReasonBytes/2-1)},
		{"replacements past the cap", strings.Repeat("\xffa", maxSerialReasonBytes), strings.Repeat("�a", maxSerialReasonBytes/4)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			store := openTestSerialStore(t, dir)
			l, serial, err := serialWithStart(t, 1).begin("L", serialTestLimit, tt.reason, serialTestNow)
			if err != nil {
				t.Fatal(err)
			}
			l, _, err = l.begin("R", serialTestLimit, "flashing", serialTestNow)
			if err != nil {
				t.Fatal(err)
			}
			if l, err = l.unconfirmed("R", serial, tt.reason); err != nil {
				t.Fatal(err)
			}
			if err := store.saveBeforeFlash("demo-earbud", l); err != nil {
				t.Fatal(err)
			}
			back, err := store.load("demo-earbud")
			if err != nil {
				t.Fatal(err)
			}
			for _, side := range []string{"L", "R"} {
				if got := back.Pending[side].Reason; got != tt.want {
					t.Errorf("%s reason read back = %q, want %q", side, got, tt.want)
				}
			}
		})
	}
}

func TestSerialSaveRefusesUnreadableLedger(t *testing.T) {
	dir := t.TempDir()
	store := openTestSerialStore(t, dir)
	l, serial := serialBegin(t, serialWithStart(t, 1), "L")
	if err := store.saveBeforeFlash("demo-earbud", l); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "demo-earbud.json")
	old, _ := os.ReadFile(path)
	bad := l.clone()
	bad.Pending["L"] = serialPending{Serial: serial, Started: serialTime(serialTestNow), Reason: "bad \xff"}
	err := store.save("demo-earbud", bad)
	// Go 1.22 writes invalid UTF-8 as an escaped U+FFFD, which reads back as
	// the raw character and so fails the canonical check; later releases write
	// the raw character, which reads back.
	if escaped, _ := json.Marshal("\xff"); !bytes.ContainsRune(escaped, '\\') {
		if err != nil {
			t.Fatalf("save = %v; this Go release writes invalid UTF-8 in a form that reads back", err)
		}
		if _, err := store.load("demo-earbud"); err != nil {
			t.Fatalf("saved ledger does not load: %v", err)
		}
		return
	}
	if !errors.Is(err, errSerialLedgerInvalid) {
		t.Fatalf("save of a ledger that does not read back = %v, want errSerialLedgerInvalid", err)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, old) {
		t.Error("refused save changed the ledger file")
	}
	if got := strings.Join(serialDirNames(t, dir), ","); got != serialLockName+",demo-earbud.json" {
		t.Errorf("files after a refused save = %s", got)
	}
}

func TestSerialLedgerGolden(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "serial_ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := decodeSerialLedger(data)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	chip := false
	for _, d := range l.Done {
		chip = chip || d.Chip != ""
	}
	if l.Rework == nil || len(l.Done) == 0 || len(l.Void[2].Replacements) == 0 || len(l.Pending) != 2 ||
		l.Pending["L"].Flashed == l.Pending["R"].Flashed || len(l.Hold) == 0 || !chip {
		t.Fatalf("golden ledger no longer covers every record kind: %+v", l)
	}
	again, err := encodeSerialLedger(l)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, data) {
		t.Errorf("re-encoded golden ledger differs:\n%s\nwant\n%s", again, data)
	}
}

// The golden ledger must stay a state the events can reach, so it is rebuilt
// here from an empty ledger.
func TestSerialLedgerGoldenFromEvents(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "serial_ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2031, 4, 4, 22, 7, 8, 0, time.UTC)
	tick := func() time.Time {
		at = at.Add(97 * time.Second)
		return at
	}
	must := func(l serialLedger, err error) serialLedger {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return serialRoundTrip(t, l)
	}
	begin := func(l serialLedger, side, reason string, want uint64) serialLedger {
		t.Helper()
		l, serial, err := l.begin(side, serialTestLimit, reason, tick())
		if err != nil || serial != want {
			t.Fatalf("begin %s = %d, %v; want %d", side, serial, err, want)
		}
		return serialRoundTrip(t, l)
	}
	flash := func(l serialLedger, side string, want uint64) serialLedger {
		t.Helper()
		return must(begin(l, side, "燒錄中", want).succeed(side, want, tick()))
	}
	rework := func(l serialLedger, old, want uint64) serialLedger {
		t.Helper()
		l, serial, err := l.startRework(old, serialTestLimit)
		if err != nil || serial != want {
			t.Fatalf("startRework(%d) = %d, %v; want %d", old, serial, err, want)
		}
		return serialRoundTrip(t, l)
	}

	l := must(newSerialLedger().setStart(1, serialTestLimit))
	l = flash(flash(flash(flash(l, "L", 1), "R", 1), "L", 2), "R", 2)
	l = must(l.reserve("L", 10, serialTestLimit, tick()))
	l = must(l.adoptSucceed("L", 10, tick()))
	l = flash(flash(rework(l, 2, 3), "L", 3), "R", 3)
	l = must(begin(l, "L", "燒錄中", 4).unconfirmed("L", 4, "燒錄失敗"))
	l = must(l.abandonPending("L", tick()))
	l = must(l.reserve("R", 20, serialTestLimit, tick()))
	l = rework(l, 1, 5)
	l = must(begin(l, "L", "燒錄中", 5).unconfirmed("L", 5, "讀回失敗：流水號不符"))
	l = begin(l, "R", "燒錄中", 5)

	got := serialMustJSON(t, l)
	if got != string(data) {
		t.Errorf("events give:\n%s\nwant the golden ledger:\n%s", got, data)
	}
}

func TestSerialLedgerWithoutAdoptionEncodesAsBefore(t *testing.T) {
	const pr100 = `{"schema":1,"start":1,"done":{"1":{"L":"2031-04-04T22:07:08Z","R":"2031-04-04T22:07:08Z"},` +
		`"2":{"L":"2031-04-04T22:07:08Z","R":"2031-04-04T22:07:08Z"},"4":{"L":"2031-04-04T22:07:08Z"}},` +
		`"void":{"2":{"at":"2031-04-04T22:07:08Z","replacements":[4]},"3":{"at":"2031-04-04T22:07:08Z"}},` +
		`"rework":{"old":2,"new":4},` +
		`"pending":{"R":{"serial":4,"started":"2031-04-04T22:07:08Z","reason":"讀回失敗","flashed":true}}}` + "\n"
	l := serialPairs(t, serialWithStart(t, 1), 2)
	l, n := serialBegin(t, l, "L")
	l, err := l.unconfirmed("L", n, "x")
	if err != nil {
		t.Fatal(err)
	}
	if l, err = l.abandonPending("L", serialTestNow); err != nil {
		t.Fatal(err)
	}
	if l, _, err = l.startRework(2, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	l, _ = serialFlash(t, l, "L")
	l, n = serialBegin(t, l, "R")
	if l, err = l.unconfirmed("R", n, "讀回失敗"); err != nil {
		t.Fatal(err)
	}
	if got := serialMustJSON(t, l); got != pr100 {
		t.Errorf("ledger without adoption encodes as\n%s\nwant the PR 100 bytes\n%s", got, pr100)
	}
	back, err := decodeSerialLedger([]byte(pr100))
	if err != nil {
		t.Fatal(err)
	}
	if got := serialMustJSON(t, back); got != pr100 {
		t.Errorf("PR 100 ledger re-encodes as\n%s", got)
	}
}

func TestSerialLedgerPairSize(t *testing.T) {
	size := func(pairs uint64) int {
		l := serialWithStart(t, 10000)
		stamp := serialTime(serialTestNow)
		l.Done = make(map[uint64]serialDone)
		for n := uint64(10000); n < 10000+pairs; n++ {
			l.Done[n] = serialDone{L: &stamp, R: &stamp}
		}
		return len(serialMustJSON(t, l))
	}
	if got := (size(1001) - size(1)) / 1000; got != 64 {
		t.Errorf("bytes per pair at five-digit serials = %d, want 64", got)
	}
	if pairs := maxSerialLedgerBytes / 64; pairs < 260000 {
		t.Errorf("limit holds %d pairs, the comment says about 260,000", pairs)
	}
}

func TestSerialSucceedGrowth(t *testing.T) {
	const largest = maxSerialValue
	first, err := newSerialLedger().setStart(largest-2, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]serialLedger{"first success": first}
	rework, _, err := first.startRework(largest, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	cases["first side of a rework"] = rework
	for name, l := range cases {
		begun, serial := serialBegin(t, l, "L")
		begun.Pending["L"] = serialPending{Serial: serial, Started: serialTime(serialTestNow)}
		done, err := begun.succeed("L", serial, serialTestNow)
		if err != nil {
			t.Fatal(err)
		}
		growth := len(serialMustJSON(t, done)) - len(serialMustJSON(t, begun))
		if growth >= 200 || growth > serialLedgerReserve {
			t.Errorf("%s grows the ledger by %d bytes; the reserve is %d and its comment says under 200", name, growth, serialLedgerReserve)
		}
	}
}

var serialWorstReason = strings.Repeat("<", maxSerialReasonBytes)

func serialEncodedSize(t *testing.T, l serialLedger) int {
	t.Helper()
	data, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return len(data) + 1
}

func serialBeginL(l serialLedger) (serialLedger, error) {
	l, _, err := l.begin("L", serialTestLimit, "flashing", serialTestNow)
	return l, err
}

func serialReserveL(l serialLedger) (serialLedger, error) {
	return l.reserve("L", maxSerialValue, serialTestLimit, serialTestNow)
}

func serialPadded(t *testing.T, size int, step func(serialLedger) (serialLedger, error)) serialLedger {
	t.Helper()
	base, _, err := serialWithStart(t, 1).begin("R", serialTestLimit, "", serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	stamp := serialTime(serialTestNow)
	withDone := func(n int) serialLedger {
		l := base.clone()
		l.Done = make(map[uint64]serialDone, n)
		for i := range n {
			l.Done[1000000+uint64(i)] = serialDone{L: &stamp}
		}
		return l
	}
	begunSize := func(l serialLedger) int {
		begun, err := step(l)
		if err != nil {
			t.Fatal(err)
		}
		return serialEncodedSize(t, begun)
	}
	one := begunSize(withDone(1))
	entry := begunSize(withDone(2)) - one
	l := withDone(1 + (size-one-maxSerialReasonBytes+entry-1)/entry)
	p := l.Pending["R"]
	p.Reason = strings.Repeat("a", size-begunSize(l)+len(p.Reason))
	l.Pending["R"] = p
	if got := begunSize(l); got != size || len(p.Reason) > maxSerialReasonBytes {
		t.Fatalf("padded begun ledger takes %d bytes with a %d-byte reason, want %d", got, len(p.Reason), size)
	}
	return l
}

func TestSerialUnconfirmedGrowth(t *testing.T) {
	begun, serial, err := serialWithStart(t, maxSerialValue).begin("L", serialTestLimit, "", serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	out, err := begun.unconfirmed("L", serial, serialWorstReason+"tail")
	if err != nil {
		t.Fatal(err)
	}
	growth := len(serialMustJSON(t, out)) - len(serialMustJSON(t, begun))
	t.Logf("unconfirmed with the longest escaped reason grows the ledger by %d bytes", growth)
	if growth > 6*maxSerialReasonBytes+len(`,"flashed":true`) {
		t.Errorf("unconfirmed grows the ledger by %d bytes", growth)
	}
	if 2*(growth+200) > serialLedgerReserve {
		t.Errorf("an unconfirmed and a succeed on each side need %d bytes; the reserve is %d", 2*(growth+200), serialLedgerReserve)
	}
}

// The 16 MiB ledgers make this the slowest test under -race (264 seconds run
// one subtest at a time on an Apple silicon Mac), so it runs in parallel with
// the other slow single-goroutine serial tests.
func TestSerialBeginLeavesRoomForOutcomes(t *testing.T) {
	t.Parallel()
	const serial = 1
	type outcome struct {
		name  string
		apply func(serialLedger) (serialLedger, error)
	}
	unconfirmedL := outcome{"unconfirmed L", func(l serialLedger) (serialLedger, error) { return l.unconfirmed("L", serial, serialWorstReason) }}
	unconfirmedR := outcome{"unconfirmed R", func(l serialLedger) (serialLedger, error) { return l.unconfirmed("R", serial, serialWorstReason) }}
	succeedL := outcome{"succeed L", func(l serialLedger) (serialLedger, error) { return l.succeed("L", serial, serialTestNow) }}
	succeedR := outcome{"succeed R", func(l serialLedger) (serialLedger, error) { return l.succeed("R", serial, serialTestNow) }}
	adoptL := outcome{"adoptSucceed L", func(l serialLedger) (serialLedger, error) {
		return l.adoptSucceed("L", maxSerialValue, serialTestNow)
	}}
	adoptR := outcome{"adoptSucceed R", func(l serialLedger) (serialLedger, error) {
		return l.adoptSucceed("R", maxSerialValue, serialTestNow)
	}}
	pendingAndReservedBoth := func(l serialLedger) (serialLedger, error) {
		l, err := serialBeginL(l)
		if err != nil {
			return l, err
		}
		if l, err = l.reserve("R", maxSerialValue, serialTestLimit, serialTestNow); err != nil {
			return l, err
		}
		return serialReserveL(l)
	}
	tests := []struct {
		name     string
		step     func(serialLedger) (serialLedger, error)
		outcomes []outcome
	}{
		{"begin", serialBeginL, []outcome{unconfirmedL, unconfirmedR, succeedL, succeedR}},
		{"reserve", serialReserveL, []outcome{unconfirmedR, succeedR, adoptL}},
		{"reserve with both sides pending and reserved", pendingAndReservedBoth,
			[]outcome{unconfirmedL, unconfirmedR, adoptL, adoptR, succeedL, succeedR}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			store := openTestSerialStore(t, dir)
			fits := serialPadded(t, maxSerialLedgerBytes-serialLedgerReserve, tt.step)
			if err := store.save("demo-earbud", fits); err != nil {
				t.Fatal(err)
			}
			l, err := tt.step(fits)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.saveBeforeFlash("demo-earbud", l); err != nil {
				t.Fatalf("%s at exactly the reserve refused: %v", tt.name, err)
			}
			for _, o := range tt.outcomes {
				if l, err = o.apply(l); err != nil {
					t.Fatal(err)
				}
				if err := store.save("demo-earbud", l); err != nil {
					t.Fatalf("%s after an accepted %s refused: %v", o.name, tt.name, err)
				}
				t.Logf("after %s the ledger leaves %d bytes", o.name, maxSerialLedgerBytes-serialEncodedSize(t, l))
			}

			over := serialPadded(t, maxSerialLedgerBytes-serialLedgerReserve+1, tt.step)
			if err := store.save("demo-earbud", over); err != nil {
				t.Fatal(err)
			}
			old, _ := os.ReadFile(filepath.Join(dir, "demo-earbud.json"))
			if l, err = tt.step(over); err != nil {
				t.Fatal(err)
			}
			if err := store.saveBeforeFlash("demo-earbud", l); !errors.Is(err, errSerialLedgerTooLarge) {
				t.Fatalf("%s one byte into the reserve = %v, want errSerialLedgerTooLarge", tt.name, err)
			}
			if now, _ := os.ReadFile(filepath.Join(dir, "demo-earbud.json")); !bytes.Equal(now, old) {
				t.Errorf("refused %s changed the ledger file", tt.name)
			}
		})
	}
}

type serialFlashedKey struct {
	side   string
	serial uint64
}

type serialRandomChecker struct {
	t          *testing.T
	last       map[string]uint64
	everVoided map[uint64]bool
	// Serials the flash command ran for on a side, kept apart from the
	// ledger's own Flashed field so a ledger that lost that fact is caught.
	flashed map[serialFlashedKey]bool
	// Serials ever reserved, and every side and serial that ever succeeded,
	// kept apart from the ledger for the same reason.
	adopted   map[uint64]bool
	succeeded map[serialFlashedKey]bool
	depth     map[string]int
}

func (c *serialRandomChecker) check(step int, kind, side string, before, out serialLedger, serial uint64, startChanged bool) {
	t := c.t
	for n, v := range before.Void {
		if !out.voided(n) {
			t.Fatalf("step %d %s: void serial %d came back", step, kind, n)
		}
		if w := out.Void[n]; v.From != nil && (w.From == nil || *w.From != *v.From) {
			t.Fatalf("step %d %s: from of void serial %d changed", step, kind, n)
		}
	}
	for n, v := range out.Void {
		c.everVoided[n] = true
		if before.voided(n) {
			continue
		}
		cancelled := before.Rework != nil && before.Rework.New == n
		if cancelled && (v.From == nil || *v.From != before.Rework.Old) || !cancelled && v.From != nil {
			t.Fatalf("step %d %s: void serial %d has from %v, rework before %+v", step, kind, n, v.From, before.Rework)
		}
		if cancelled {
			c.depth["cancelled new with from"]++
		}
	}
	if r := out.Rework; r != nil {
		for n, v := range out.Void {
			if v.From != nil && *v.From == r.Old && !out.reworkLinked(n) {
				t.Fatalf("step %d %s: void serial %d from the rework's old %d is not linked", step, kind, n, r.Old)
			}
			if root, live := out.liveReworkSource(n); live && root != r.Old && out.reworkLinked(n) {
				t.Fatalf("step %d %s: void serial %d is linked to the rework of %d but its from leads to the live %d", step, kind, n, r.Old, root)
			}
		}
	}
	if kind == "rework" {
		if _, live := before.liveReworkSource(out.Rework.Old); live {
			t.Fatalf("step %d: rework of %d started although its from leads to a live serial", step, out.Rework.Old)
		}
	}
	for n := range before.Hold {
		if _, ok := out.Hold[n]; !ok && out.voided(n) {
			c.depth["reserved then void"]++
		}
	}
	if (kind == "begin" || kind == "rework") && c.adopted[serial] {
		t.Fatalf("step %d: %s %s handed out %d, a serial taken over from a chip", step, kind, side, serial)
	}
	if kind == "begin" && (before.voided(serial) || before.doneOn(serial, side)) {
		t.Fatalf("step %d: begin %s handed out %d, already void or done", step, side, serial)
	}
	if kind == "begin" || kind == "rework" {
		froms := serialUnrecordedFroms(before)
		if slices.Contains(froms, serial) {
			t.Fatalf("step %d: %s %s handed out %d, the unrecorded old serial of a cancelled rework", step, kind, side, serial)
		}
		if slices.ContainsFunc(froms, func(n uint64) bool { return n >= *before.Start && n < serial }) {
			c.depth["handed out past an unrecorded old of a cancelled rework"]++
		}
	}
	if kind == "reserve" {
		if serial > maxSerialValue || before.voided(serial) || before.pendingSerial(serial) || before.doneOn(serial, side) ||
			before.Rework != nil && (before.Rework.Old == serial || before.Rework.New == serial) {
			t.Fatalf("step %d: reserve %s accepted %d, which is in the ledger or out of range", step, side, serial)
		}
		if !out.heldOn(serial, side) {
			t.Fatalf("step %d: reserve %s %d did not hold the serial", step, side, serial)
		}
		if before.heldOn(serial, side) && serialMustJSON(t, out) != serialMustJSON(t, before) {
			t.Fatalf("step %d: reserving %d on %s again changed the ledger", step, serial, side)
		}
		c.adopted[serial] = true
		c.flashed[serialFlashedKey{side, serial}] = true
		c.depth["reserve"]++
	}
	if kind == "adoptSucceed" {
		key := serialFlashedKey{side, serial}
		if !before.doneOn(serial, side) && !before.heldOn(serial, side) {
			t.Fatalf("step %d: adoptSucceed %s %d without reserving it first", step, side, serial)
		}
		changed := serialMustJSON(t, out) != serialMustJSON(t, before)
		if before.voided(serial) || before.Rework != nil && (before.Rework.Old == serial || changed && before.Rework.New == serial) {
			t.Fatalf("step %d: adoptSucceed %s accepted %d, void or part of the rework", step, side, serial)
		}
		if before.doneOn(serial, side) {
			if serialMustJSON(t, out) != serialMustJSON(t, before) {
				t.Fatalf("step %d: adoptSucceed %s %d of a done serial changed the ledger", step, side, serial)
			}
		} else {
			if c.succeeded[key] || !out.doneOn(serial, side) || !strings.Contains(out.Done[serial].Chip, side) {
				t.Fatalf("step %d: adoptSucceed %s %d succeeded twice or without the chip mark", step, side, serial)
			}
			c.succeeded[key] = true
			c.depth["adoptSucceed"]++
			if out.Done[serial].Chip == "LR" {
				c.depth["adopted on both sides"]++
			}
		}
	}
	if kind == "succeed" {
		key := serialFlashedKey{side, serial}
		if before.doneOn(serial, side) || c.succeeded[key] || c.everVoided[serial] && !out.voided(serial) {
			t.Fatalf("step %d: %s succeeded twice or on a void serial %d", step, side, serial)
		}
		c.succeeded[key] = true
		if before.Rework == nil || before.Rework.New != serial {
			if last, ok := c.last[side]; ok && serial <= last {
				t.Fatalf("step %d: %s success %d after %d without a rework", step, side, serial, last)
			}
			c.last[side] = serial
		}
	}
	if startChanged {
		clear(c.last)
	}
	for k := range c.flashed {
		if p, ok := out.Pending[k.side]; ok && p.Serial == k.serial || out.heldOn(k.serial, k.side) {
			continue
		}
		if !out.doneOn(k.serial, k.side) && !out.voided(k.serial) && !startChanged {
			t.Fatalf("step %d %s %s: flashed serial %d on %s is neither pending, done nor void", step, kind, side, k.serial, k.side)
		}
		delete(c.flashed, k)
	}
}

func TestSerialRandomEvents(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20312))
	l := serialWithStart(t, 100)
	c := &serialRandomChecker{t: t, last: map[string]uint64{}, everVoided: map[uint64]bool{}, flashed: map[serialFlashedKey]bool{},
		adopted: map[uint64]bool{}, succeeded: map[serialFlashedKey]bool{}, depth: map[string]int{}}
	pick := func(l serialLedger, fallback uint64, want func(uint64) bool) uint64 {
		var keys []uint64
		for n := range l.Done {
			if want(n) {
				keys = append(keys, n)
			}
		}
		for n := range l.Hold {
			if want(n) && !l.recorded(n) {
				keys = append(keys, n)
			}
		}
		if len(keys) == 0 {
			return fallback
		}
		slices.Sort(keys)
		return keys[rng.Intn(len(keys))]
	}
	now := serialTestNow
	for step := range 3000 {
		now = now.Add(time.Second)
		side := []string{"L", "R"}[rng.Intn(2)]
		before := l
		beforeJSON := serialMustJSON(t, l)
		var out serialLedger
		var err error
		var serial uint64
		var kind string
		startChanged := false
		other := map[string]string{"L": "R", "R": "L"}[side]
		nextAny := func() uint64 {
			n, err := l.nextSerial([]string{"L", "R"}[rng.Intn(2)], serialTestLimit)
			if err != nil {
				return *l.Start
			}
			return n
		}
		inLedger := func() uint64 {
			var keys []uint64
			for _, p := range l.Pending {
				keys = append(keys, p.Serial)
			}
			if l.Rework != nil {
				keys = append(keys, l.Rework.Old, l.Rework.New)
			}
			if len(keys) == 0 {
				return *l.Start
			}
			slices.Sort(keys)
			return keys[rng.Intn(len(keys))]
		}
		switch k := rng.Intn(140); {
		case k < 28:
			kind = "begin"
			out, serial, err = l.begin(side, serialTestLimit, "flashing", now)
		case k < 50:
			kind = "succeed"
			serial = l.Pending[side].Serial
			out, err = l.succeed(side, serial, now)
		case k < 60:
			kind = "unconfirmed"
			serial = l.Pending[side].Serial
			out, err = l.unconfirmed(side, serial, fmt.Sprintf("failure %d", step))
			if err == nil {
				c.flashed[serialFlashedKey{side, serial}] = true
			}
		case k < 68:
			kind = "abort"
			out, err = l.abort(side, l.Pending[side].Serial)
		case k < 76:
			kind = "started, outcome not saved"
			serial = l.Pending[side].Serial
			out, err = l.unconfirmed(side, serial, serialStartedReason)
			if err == nil {
				c.flashed[serialFlashedKey{side, serial}] = true
			}
		case k < 80:
			kind = "abandon"
			out, err = l.abandonPending(side, now)
		case k < 84:
			kind = "rework"
			old := *l.Start + uint64(rng.Intn(60))
			switch rng.Intn(5) {
			case 0:
				old = *l.Start - min(*l.Start, 1)
			case 1:
				old = pick(l, old, func(n uint64) bool { _, held := l.Hold[n]; return held })
			case 2:
				nextL, errL := l.nextSerial("L", serialTestLimit)
				nextR, errR := l.nextSerial("R", serialTestLimit)
				if errL == nil && errR == nil {
					old = max(nextL, nextR)
				}
			case 3:
				var voids []uint64
				for n, v := range l.Void {
					if v.From != nil {
						voids = append(voids, n)
					}
				}
				if len(voids) > 0 {
					slices.Sort(voids)
					old = voids[rng.Intn(len(voids))]
				}
			}
			out, serial, err = l.startRework(old, serialTestLimit)
			var fromLive *serialReworkFromError
			if errors.As(err, &fromLive) {
				if root, live := l.liveReworkSource(old); !live || root != fromLive.Root || l.voided(root) {
					t.Fatalf("step %d: rework of %d refused with %v, from leads to %d (live %t)", step, old, err, root, live)
				}
				c.depth["rework refused for a live from"]++
			} else if err == nil && l.voided(old) && l.Void[old].From != nil {
				c.depth["rework of a void with from"]++
			}
		case k < 88:
			kind = "cancel"
			out, err = l.cancelRework(now)
		case k < 92:
			kind = "start"
			start := *l.Start
			switch rng.Intn(3) {
			case 0:
				start += uint64(rng.Intn(30))
			case 1:
				start -= min(start, uint64(rng.Intn(80)))
			}
			startChanged = start != *l.Start
			out, err = l.setStart(start, serialTestLimit)
		case k < 100:
			kind = "restart"
			out = serialRoundTrip(t, l)
		case k < 120:
			kind = "reserve"
			switch r := rng.Intn(30); {
			case r < 9:
				serial = *l.Start + uint64(rng.Intn(60))
			case r < 11:
				serial = *l.Start - min(*l.Start, uint64(rng.Intn(20)))
			case r < 15:
				serial = pick(l, *l.Start, func(n uint64) bool { return l.doneOn(n, other) || l.heldOn(n, other) })
			case r < 19:
				serial = nextAny() + uint64(rng.Intn(3))
			case r < 24:
				serial = inLedger()
			case r < 26:
				serial = maxSerialValue + 1 + uint64(rng.Intn(2))
			default:
				serial = pick(l, *l.Start, func(n uint64) bool { return l.heldOn(n, side) })
			}
			out, err = l.reserve(side, serial, serialTestLimit, now)
		default:
			kind = "adoptSucceed"
			switch r := rng.Intn(10); {
			case r < 2:
				serial = pick(l, *l.Start, func(n uint64) bool { return l.doneOn(n, side) })
			case r < 7:
				serial = pick(l, *l.Start+uint64(rng.Intn(60)), func(n uint64) bool { return l.heldOn(n, side) })
			case r < 8:
				serial = inLedger()
			default:
				serial = pick(l, *l.Start+uint64(rng.Intn(60)), func(n uint64) bool { return !l.heldOn(n, side) && !l.doneOn(n, side) })
			}
			out, err = l.adoptSucceed(side, serial, now)
		}
		if err != nil {
			if serialMustJSON(t, l) != beforeJSON {
				t.Fatalf("step %d: refused %s changed its input", step, kind)
			}
			continue
		}
		c.check(step, kind, side, before, out, serial, startChanged)
		serialRoundTrip(t, out)
		l = out
	}
	if len(l.Done) < 100 || len(l.Void) == 0 {
		t.Errorf("random run too shallow: %d done, %d void", len(l.Done), len(l.Void))
	}
	t.Logf("depth: %v", c.depth)
	for _, name := range []string{"reserve", "adoptSucceed", "adopted on both sides", "reserved then void", "cancelled new with from", "rework refused for a live from",
		"handed out past an unrecorded old of a cancelled rework"} {
		if c.depth[name] == 0 {
			t.Errorf("random run never reached %q: %v", name, c.depth)
		}
	}
}

func openTestSerialStore(t *testing.T, dir string) *serialStore {
	t.Helper()
	store, err := openSerialStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.close() })
	return store
}

// A test that calls this must not run in parallel: it replaces a package
// variable that the parallel serial tests read.
func failRenames(t *testing.T) {
	t.Helper()
	renameSerialLedger = func(string, string) error { return errors.New("interrupted") }
	t.Cleanup(func() { renameSerialLedger = replaceSerialLedger })
}

func serialDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestSerialStoreRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), serialsDirName)
	store := openTestSerialStore(t, dir)
	l, err := store.load("demo-earbud")
	if err != nil || l.Start != nil || l.Schema != serialLedgerSchema {
		t.Fatalf("load of a missing file = %+v, %v; want an empty ledger", l, err)
	}
	if got := serialDirNames(t, dir); strings.Join(got, ",") != serialLockName {
		t.Fatalf("loading a missing ledger created files: %v", got)
	}
	l = serialWithStart(t, 1021)
	l, _ = serialFlash(t, l, "L")
	l, _ = serialBegin(t, l, "R")
	if err := store.saveBeforeFlash("demo-earbud", l); err != nil {
		t.Fatal(err)
	}
	back, err := store.load("demo-earbud")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := serialMustJSON(t, back), serialMustJSON(t, l); got != want {
		t.Errorf("reloaded ledger:\n%s\nwant\n%s", got, want)
	}
	if got := serialDirNames(t, dir); strings.Join(got, ",") != serialLockName+",demo-earbud.json" {
		t.Errorf("files after save = %v", got)
	}
	if p := back.Pending["R"]; p.Serial != 1021 || !p.Started.Equal(serialTime(serialTestNow)) {
		t.Errorf("pending R after reload = %+v", p)
	}
}

func TestSerialStoreRejectsBadProjectID(t *testing.T) {
	store := openTestSerialStore(t, t.TempDir())
	for _, id := range []string{"", "../demo", ".lock", "demo/earbud", ".demo"} {
		if _, err := store.load(id); !errors.Is(err, errSerialProjectID) {
			t.Errorf("load(%q) = %v, want errSerialProjectID", id, err)
		}
		if err := store.save(id, newSerialLedger()); !errors.Is(err, errSerialProjectID) {
			t.Errorf("save(%q) = %v, want errSerialProjectID", id, err)
		}
	}
}

func TestSerialStoreBadFile(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		wantErr error
	}{
		{"corrupt", []byte("{\"schema\":1,\"start\":"), errSerialLedgerInvalid},
		{"schema mismatch", []byte(`{"schema":9}`), errSerialLedgerSchema},
		{"contradiction", []byte(`{"schema":1,"start":1,"rework":{"old":3,"new":3}}`), errSerialLedgerConflict},
		{"too large", append([]byte(`{"schema":1}`), bytes.Repeat([]byte(" "), maxSerialLedgerBytes)...), errSerialLedgerTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			store := openTestSerialStore(t, dir)
			path := filepath.Join(dir, "demo-earbud.json")
			if err := os.WriteFile(path, tt.data, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := store.load("demo-earbud")
			if !errors.Is(err, tt.wantErr) || !strings.Contains(err.Error(), path) {
				t.Fatalf("load = %v, want %v naming %s", err, tt.wantErr, path)
			}
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(data, tt.data) {
				t.Errorf("a bad ledger was changed by loading it")
			}
		})
	}
	t.Run("directory in place of the file", func(t *testing.T) {
		dir := t.TempDir()
		store := openTestSerialStore(t, dir)
		if err := os.Mkdir(filepath.Join(dir, "demo-earbud.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := store.load("demo-earbud"); !errors.Is(err, errSerialLedgerInvalid) {
			t.Errorf("load = %v, want errSerialLedgerInvalid", err)
		}
	})
}

func TestSerialStoreRefusesOversizedSave(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := openTestSerialStore(t, dir)
	l, _ := serialBegin(t, serialWithStart(t, 1), "L")
	if err := store.saveBeforeFlash("demo-earbud", l); err != nil {
		t.Fatal(err)
	}
	old, _ := os.ReadFile(filepath.Join(dir, "demo-earbud.json"))
	big, _, err := serialPadded(t, maxSerialLedgerBytes+1, serialBeginL).begin("L", serialTestLimit, "flashing", serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.save("demo-earbud", big); !errors.Is(err, errSerialLedgerTooLarge) {
		t.Fatalf("save of an oversized ledger = %v, want errSerialLedgerTooLarge", err)
	}
	now, _ := os.ReadFile(filepath.Join(dir, "demo-earbud.json"))
	if !bytes.Equal(old, now) {
		t.Error("refused save changed the ledger file")
	}
}

func TestSerialStoreUnusableDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, serialsDirName)
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if store, err := openSerialStore(dir); err == nil {
		_ = store.close()
		t.Fatal("openSerialStore succeeded with a file in place of the directory")
	}
	if store, err := openSerialStore(filepath.Join(dir, "below")); err == nil {
		_ = store.close()
		t.Fatal("openSerialStore succeeded below a regular file")
	}
}

func TestSerialStoreReadOnlyDir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permission bits do not block writes here")
	}
	t.Run("open", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		if store, err := openSerialStore(dir); err == nil {
			_ = store.close()
			t.Fatal("openSerialStore succeeded in a read-only directory")
		}
	})
	t.Run("save", func(t *testing.T) {
		dir := t.TempDir()
		store := openTestSerialStore(t, dir)
		l := serialWithStart(t, 1)
		if err := store.save("demo-earbud", l); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "demo-earbud.json")
		old, _ := os.ReadFile(path)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		l, _ = serialFlash(t, l, "L")
		if err := store.save("demo-earbud", l); err == nil {
			t.Fatal("save succeeded in a read-only directory")
		}
		if now, _ := os.ReadFile(path); !bytes.Equal(now, old) {
			t.Error("failed save changed the ledger file")
		}
		if back, err := store.load("demo-earbud"); err != nil || serialMustJSON(t, back) != string(old) {
			t.Errorf("load after a failed save = %v", err)
		}
	})
}

func TestSerialStoreInterruptedWrite(t *testing.T) {
	dir := t.TempDir()
	store := openTestSerialStore(t, dir)
	first, _ := serialFlash(t, serialWithStart(t, 1), "L")
	if err := store.save("demo-earbud", first); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "demo-earbud.json")
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	second, _ := serialFlash(t, first, "R")
	full, err := encodeSerialLedger(second)
	if err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(dir, ".demo-earbud.json.123.tmp")
	if err := os.WriteFile(planted, full[:len(full)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if back, err := store.load("demo-earbud"); err != nil || serialMustJSON(t, back) != string(old) {
		t.Fatalf("load beside a half-written temp file = %v", err)
	}

	failRenames(t)
	if err := store.save("demo-earbud", second); err == nil {
		t.Fatal("save succeeded with a failing rename")
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, old) {
		t.Errorf("ledger after a failed save:\n%s\nwant\n%s", now, old)
	}
	want := strings.Join([]string{filepath.Base(planted), serialLockName, "demo-earbud.json"}, ",")
	if got := strings.Join(serialDirNames(t, dir), ","); got != want {
		t.Errorf("files after a failed save = %s, want %s", got, want)
	}
}

func TestSerialStoreRemovesLeftoverTemps(t *testing.T) {
	dir := t.TempDir()
	keep := []string{".demo-earbud.json.tmp", ".notes", "demo-earbud.json", "other.json.123.tmp"}
	remove := []string{".demo-earbud.json.123.tmp", ".x.json.4567.tmp"}
	for _, name := range append(slices.Clone(keep), remove...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	openTestSerialStore(t, dir)
	want := append([]string{serialLockName}, keep...)
	slices.Sort(want)
	if got := serialDirNames(t, dir); !slices.Equal(got, want) {
		t.Errorf("files after open = %v, want %v", got, want)
	}
}

func TestSerialLockSameProcess(t *testing.T) {
	dir := t.TempDir()
	first, err := openSerialStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := openSerialStore(dir); !errors.Is(err, errSerialLockHeld) {
		if err == nil {
			_ = second.close()
		}
		_ = first.close()
		t.Fatalf("second open = %v, want errSerialLockHeld", err)
	}
	if err := first.close(); err != nil {
		t.Fatal(err)
	}
	openTestSerialStore(t, dir)
}

const serialLockHolderEnv = "NRF_FACTORY_TEST_SERIAL_LOCK_HOLDER"

// TestSerialLockHolderHelper is not a test: started by the test below with
// serialLockHolderEnv set to a directory, it takes the lock there, says ready
// and holds it until it is killed.
func TestSerialLockHolderHelper(t *testing.T) {
	dir := os.Getenv(serialLockHolderEnv)
	if dir == "" {
		return
	}
	store, err := openSerialStore(dir)
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	runtime.KeepAlive(store)
	os.Exit(0)
}

func TestSerialLockHeldByAnotherProcess(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.Command(self, "-test.run=^TestSerialLockHolderHelper$")
	cmd.Env = append(os.Environ(), serialLockHolderEnv+"="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := false
	defer func() {
		if !exited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		ready <- line
	}()
	select {
	case line := <-ready:
		if strings.TrimRight(line, "\r\n") != "ready" {
			t.Fatalf("helper said %q", line)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("helper did not take the lock")
	}

	if store, err := openSerialStore(dir); !errors.Is(err, errSerialLockHeld) {
		if err == nil {
			_ = store.close()
		}
		t.Fatalf("open while another process holds the lock = %v, want errSerialLockHeld", err)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	exited = true

	deadline := time.Now().Add(5 * time.Second)
	for {
		store, err := openSerialStore(dir)
		if err == nil {
			_ = store.close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock still held after the holder died: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
