package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	serialsDirName     = "serials"
	serialLedgerSchema = 1
	serialLedgerExt    = ".json"
	// Starts with a dot, so no project id can name the same file.
	serialLockName = ".lock"
	// A pair at a five-digit serial takes 64 bytes in the compact form with
	// whole-second times (TestSerialLedgerPairSize), so this holds about 260,000
	// pairs. Past it the ledger fails closed rather than slowing every flash.
	maxSerialLedgerBytes = 16 << 20
	maxSerialReasonBytes = 256
	// Room a begin or a reserve leaves for what follows a flash on both sides,
	// so a flash whose pending or reserve entry was saved can always record its
	// outcome. A side can hold a pending entry and a reserve at once, so per
	// side that is an unconfirmed, which grows the ledger by its reason escaped
	// to six bytes per byte (1,536 bytes at the cap), a succeed by under 200
	// bytes and an adoptSucceed by under 100 bytes; both sides at the worst
	// came to 2,879 bytes (TestSerialSucceedGrowth, TestSerialAdoptSucceedGrowth,
	// TestSerialBeginLeavesRoomForOutcomes). Reserves of other boards that
	// failed and come back later are not counted here: each comes back through
	// another reserve saved with this same room.
	serialLedgerReserve = 4 << 10
	// The page shows serials as JavaScript numbers, which are exact only up to here (design 4.3).
	maxSerialValue = 1<<53 - 1
)

var (
	errSerialLedgerInvalid   = errors.New("serial ledger content is not valid")
	errSerialLedgerSchema    = errors.New("serial ledger schema is not supported")
	errSerialLedgerConflict  = errors.New("serial ledger content contradicts itself")
	errSerialLedgerTooLarge  = errors.New("serial ledger is too large")
	errSerialLockHeld        = errors.New("serial ledger directory is locked by another process")
	errSerialProjectID       = errors.New("not a valid project id for a serial ledger")
	errSerialSide            = errors.New("side must be L or R")
	errSerialStartUnset      = errors.New("start serial is not set")
	errSerialOutOfRange      = errors.New("serial is out of range")
	errSerialsExhausted      = errors.New("no serial left within the limit")
	errSerialNotPending      = errors.New("no matching pending flash on this side")
	errSerialPendingConflict = errors.New("this side has a pending flash of another serial")
	errSerialPendingActive   = errors.New("a pending flash must be completed or abandoned first")
	errSerialReworkActive    = errors.New("a rework is in progress")
	errSerialNoRework        = errors.New("no rework in progress")
	errSerialReworkSideDone  = errors.New("this side of the rework is already done")
	errSerialAdoptVoid       = errors.New("serial on the chip is void")
	errSerialAdoptRework     = errors.New("serial on the chip belongs to the rework in progress")
	errSerialAdoptPending    = errors.New("serial on the chip is a pending flash")
	errSerialAdoptDone       = errors.New("serial on the chip is already done on this side")
	errSerialNotReserved     = errors.New("serial on the chip is not reserved on this side")
	errSerialReworkFromLive  = errors.New("old serial was handed out by a rework whose old serial is still in use")
)

type serialReworkFromError struct {
	Old, From, Root uint64
}

func (e *serialReworkFromError) Error() string {
	return fmt.Sprintf("serial %d was handed out by the rework of %d; rework %d instead", e.Old, e.From, e.Root)
}

func (e *serialReworkFromError) Unwrap() error {
	return errSerialReworkFromLive
}

var renameSerialLedger = replaceSerialLedger

var serialTempRe = regexp.MustCompile(`^\.[A-Za-z0-9][A-Za-z0-9._-]{0,63}\.json\.\d+\.tmp$`)

type serialSideTimes struct {
	L *time.Time `json:"L,omitempty"`
	R *time.Time `json:"R,omitempty"`
}

// Chip names the sides, "L", "R" or "LR", whose success came from adopting a
// serial already on the chip rather than one this ledger handed out.
type serialDone struct {
	L    *time.Time `json:"L,omitempty"`
	R    *time.Time `json:"R,omitempty"`
	Chip string     `json:"chip,omitempty"`
}

// From is the old serial of the rework that handed this serial out, set when
// the rework's new serial is voided by a cancel, so a board that may carry it
// is still known to belong to that pair (design 7.2).
type serialVoid struct {
	At           time.Time `json:"at"`
	Replacements []uint64  `json:"replacements,omitempty"`
	From         *uint64   `json:"from,omitempty"`
}

type serialRework struct {
	Old uint64 `json:"old"`
	New uint64 `json:"new"`
}

type serialPending struct {
	Serial  uint64    `json:"serial"`
	Started time.Time `json:"started"`
	Reason  string    `json:"reason"`
	Flashed bool      `json:"flashed,omitempty"`
	// Set only by the begin that created the entry and never stored, so an
	// entry read back from disk, which a killed run may have flashed, is never
	// taken for one that certainly was not.
	fresh bool
}

type serialLedger struct {
	Schema  int                        `json:"schema"`
	Start   *uint64                    `json:"start,omitempty"`
	Done    map[uint64]serialDone      `json:"done,omitempty"`
	Void    map[uint64]serialVoid      `json:"void,omitempty"`
	Hold    map[uint64]serialSideTimes `json:"hold,omitempty"`
	Rework  *serialRework              `json:"rework,omitempty"`
	Pending map[string]serialPending   `json:"pending,omitempty"`
}

func newSerialLedger() serialLedger {
	return serialLedger{Schema: serialLedgerSchema}
}

func validSerialSide(side string) bool {
	return side == "L" || side == "R"
}

func serialTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

func serialLimit(limit uint64) uint64 {
	return min(limit, maxSerialValue)
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}

func (l serialLedger) clone() serialLedger {
	out := serialLedger{Schema: l.Schema, Start: clonePtr(l.Start), Rework: clonePtr(l.Rework)}
	if l.Done != nil {
		out.Done = make(map[uint64]serialDone, len(l.Done))
		for n, d := range l.Done {
			out.Done[n] = serialDone{L: clonePtr(d.L), R: clonePtr(d.R), Chip: d.Chip}
		}
	}
	if l.Void != nil {
		out.Void = make(map[uint64]serialVoid, len(l.Void))
		for n, v := range l.Void {
			out.Void[n] = serialVoid{At: v.At, Replacements: slices.Clone(v.Replacements), From: clonePtr(v.From)}
		}
	}
	if l.Hold != nil {
		out.Hold = make(map[uint64]serialSideTimes, len(l.Hold))
		for n, h := range l.Hold {
			out.Hold[n] = serialSideTimes{L: clonePtr(h.L), R: clonePtr(h.R)}
		}
	}
	if l.Pending != nil {
		out.Pending = make(map[string]serialPending, len(l.Pending))
		for side, p := range l.Pending {
			out.Pending[side] = p
		}
	}
	return out
}

func (l serialLedger) doneOn(serial uint64, side string) bool {
	d, ok := l.Done[serial]
	if !ok {
		return false
	}
	if side == "L" {
		return d.L != nil
	}
	return d.R != nil
}

func (l serialLedger) voided(serial uint64) bool {
	_, ok := l.Void[serial]
	return ok
}

func (l serialLedger) pendingSerial(serial uint64) bool {
	for _, p := range l.Pending {
		if p.Serial == serial {
			return true
		}
	}
	return false
}

func (l serialLedger) recorded(serial uint64) bool {
	return l.doneOn(serial, "L") || l.doneOn(serial, "R")
}

func (l serialLedger) heldOn(serial uint64, side string) bool {
	h, ok := l.Hold[serial]
	if !ok {
		return false
	}
	if side == "L" {
		return h.L != nil
	}
	return h.R != nil
}

// A serial taken over from a chip may still be on a board of the other side
// that has not come in yet, so neither side hands it out to a new board.
func (l serialLedger) adopted(serial uint64) bool {
	_, held := l.Hold[serial]
	return held || l.Done[serial].Chip != ""
}

func validSerialChip(chip string) bool {
	return chip == "" || chip == "L" || chip == "R" || chip == "LR"
}

func addSerialChip(chip, side string) string {
	if strings.Contains(chip, side) {
		return chip
	}
	if chip == "" {
		return side
	}
	return "LR"
}

func firstFreeSerial(from, limit uint64, free func(uint64) bool) (uint64, error) {
	limit = serialLimit(limit)
	for n := from; n <= limit; n++ {
		if free(n) {
			return n, nil
		}
	}
	return 0, errSerialsExhausted
}

// The old serial of a cancelled rework may be another station's serial still on
// a board of that pair, so while this ledger records nothing else about it no
// side hands it out to a new board (design 5.5). Collected in one pass per
// derivation rather than per candidate, so the cost stays linear in the void
// records, as the clone and save of every event already are.
func (l serialLedger) cancelledSources() map[uint64]bool {
	var sources map[uint64]bool
	for _, v := range l.Void {
		if v.From == nil || l.voided(*v.From) || l.recorded(*v.From) {
			continue
		}
		if sources == nil {
			sources = make(map[uint64]bool)
		}
		sources[*v.From] = true
	}
	return sources
}

func (l serialLedger) nextSerial(side string, limit uint64) (uint64, error) {
	if !validSerialSide(side) {
		return 0, errSerialSide
	}
	if l.Start == nil {
		return 0, errSerialStartUnset
	}
	sources := l.cancelledSources()
	return firstFreeSerial(*l.Start, limit, func(n uint64) bool {
		return !l.doneOn(n, side) && !l.voided(n) && (l.Rework == nil || l.Rework.New != n) && !l.adopted(n) && !sources[n]
	})
}

func (l serialLedger) serialFor(side string, limit uint64) (uint64, error) {
	if !validSerialSide(side) {
		return 0, errSerialSide
	}
	if l.Start == nil {
		return 0, errSerialStartUnset
	}
	if l.Rework != nil {
		if l.doneOn(l.Rework.New, side) {
			return 0, errSerialReworkSideDone
		}
		return l.Rework.New, nil
	}
	return l.nextSerial(side, limit)
}

func (l serialLedger) setStart(start, limit uint64) (serialLedger, error) {
	if l.Rework != nil {
		return l, errSerialReworkActive
	}
	if start > serialLimit(limit) {
		return l, errSerialOutOfRange
	}
	out := l.clone()
	if out.Start != nil && *out.Start == start {
		return out, nil
	}
	out.Start = &start
	out.Pending = nil
	return out, nil
}

func (l serialLedger) begin(side string, limit uint64, reason string, now time.Time) (serialLedger, uint64, error) {
	serial, err := l.serialFor(side, limit)
	if err != nil {
		return l, 0, err
	}
	if p, ok := l.Pending[side]; ok {
		if p.Serial != serial {
			return l, 0, errSerialPendingConflict
		}
		// The caller may hold this entry from before a flash whose outcome it
		// failed to save, so it is no longer certain the serial was not flashed.
		out := l.clone()
		p.fresh = false
		out.Pending[side] = p
		return out, serial, nil
	}
	out := l.clone()
	if out.Pending == nil {
		out.Pending = make(map[string]serialPending)
	}
	out.Pending[side] = serialPending{Serial: serial, Started: serialTime(now), Reason: serialReason(reason), fresh: true}
	return out, serial, nil
}

func serialReason(reason string) string {
	reason = strings.ToValidUTF8(reason, string(utf8.RuneError))
	if len(reason) <= maxSerialReasonBytes {
		return reason
	}
	cut := maxSerialReasonBytes
	for cut > 0 && !utf8.RuneStart(reason[cut]) {
		cut--
	}
	return reason[:cut]
}

func (l serialLedger) matchPending(side string, serial uint64) error {
	if !validSerialSide(side) {
		return errSerialSide
	}
	p, ok := l.Pending[side]
	if !ok || p.Serial != serial {
		return errSerialNotPending
	}
	return nil
}

func (l serialLedger) abort(side string, serial uint64) (serialLedger, error) {
	if err := l.matchPending(side, serial); err != nil {
		return l, err
	}
	out := l.clone()
	if p := out.Pending[side]; p.fresh && !p.Flashed {
		delete(out.Pending, side)
	}
	return out, nil
}

func (l serialLedger) unconfirmed(side string, serial uint64, reason string) (serialLedger, error) {
	if err := l.matchPending(side, serial); err != nil {
		return l, err
	}
	out := l.clone()
	p := out.Pending[side]
	p.Reason = serialReason(reason)
	p.Flashed = true
	out.Pending[side] = p
	return out, nil
}

func (l serialLedger) succeed(side string, serial uint64, now time.Time) (serialLedger, error) {
	if err := l.matchPending(side, serial); err != nil {
		return l, err
	}
	now = serialTime(now)
	out := l.clone()
	delete(out.Pending, side)
	if out.Done == nil {
		out.Done = make(map[uint64]serialDone)
	}
	d := out.Done[serial]
	*sideTime(side, &d.L, &d.R) = &now
	out.Done[serial] = d
	if r := out.Rework; r != nil && r.New == serial {
		v, wasVoid := out.Void[r.Old]
		if !slices.Contains(v.Replacements, r.New) {
			if !wasVoid {
				v.At = now
			}
			v.Replacements = append(v.Replacements, r.New)
			if out.Void == nil {
				out.Void = make(map[uint64]serialVoid)
			}
			out.Void[r.Old] = v
			delete(out.Hold, r.Old)
			maps.DeleteFunc(out.Pending, func(_ string, p serialPending) bool { return p.Serial == r.Old })
		}
		if out.doneOn(r.New, "L") && out.doneOn(r.New, "R") {
			out.Rework = nil
		}
	}
	return out, nil
}

func sideTime(side string, l, r **time.Time) **time.Time {
	if side == "L" {
		return l
	}
	return r
}

func (l serialLedger) reserve(side string, serial, limit uint64, now time.Time) (serialLedger, error) {
	if !validSerialSide(side) {
		return l, errSerialSide
	}
	if l.Start == nil {
		return l, errSerialStartUnset
	}
	switch {
	case serial > serialLimit(limit):
		return l, errSerialOutOfRange
	case l.voided(serial):
		return l, errSerialAdoptVoid
	case l.Rework != nil && (l.Rework.Old == serial || l.Rework.New == serial):
		return l, errSerialAdoptRework
	case l.pendingSerial(serial):
		return l, errSerialAdoptPending
	case l.doneOn(serial, side):
		return l, errSerialAdoptDone
	}
	out := l.clone()
	if out.heldOn(serial, side) {
		return out, nil
	}
	if out.Hold == nil {
		out.Hold = make(map[uint64]serialSideTimes)
	}
	now = serialTime(now)
	h := out.Hold[serial]
	*sideTime(side, &h.L, &h.R) = &now
	out.Hold[serial] = h
	return out, nil
}

func (l serialLedger) adoptSucceed(side string, serial uint64, now time.Time) (serialLedger, error) {
	if !validSerialSide(side) {
		return l, errSerialSide
	}
	if l.voided(serial) {
		return l, errSerialAdoptVoid
	}
	if l.Rework != nil && l.Rework.Old == serial {
		return l, errSerialAdoptRework
	}
	if l.doneOn(serial, side) {
		return l.clone(), nil
	}
	if l.Rework != nil && l.Rework.New == serial {
		return l, errSerialAdoptRework
	}
	if !l.heldOn(serial, side) {
		return l, errSerialNotReserved
	}
	out := l.clone()
	h := out.Hold[serial]
	*sideTime(side, &h.L, &h.R) = nil
	if h.L == nil && h.R == nil {
		delete(out.Hold, serial)
	} else {
		out.Hold[serial] = h
	}
	if out.Done == nil {
		out.Done = make(map[uint64]serialDone)
	}
	now = serialTime(now)
	d := out.Done[serial]
	*sideTime(side, &d.L, &d.R) = &now
	d.Chip = addSerialChip(d.Chip, side)
	out.Done[serial] = d
	return out, nil
}

func (l serialLedger) startRework(old, limit uint64) (serialLedger, uint64, error) {
	if l.Start == nil {
		return l, 0, errSerialStartUnset
	}
	if l.Rework != nil {
		return l, 0, errSerialReworkActive
	}
	if len(l.Pending) > 0 {
		return l, 0, errSerialPendingActive
	}
	if old > maxSerialValue {
		return l, 0, errSerialOutOfRange
	}
	nextL, err := l.nextSerial("L", limit)
	if err != nil {
		return l, 0, err
	}
	nextR, err := l.nextSerial("R", limit)
	if err != nil {
		return l, 0, err
	}
	sources := l.cancelledSources()
	serial, err := firstFreeSerial(max(nextL, nextR), limit, func(n uint64) bool {
		return n != old && !l.recorded(n) && !l.voided(n) && !l.adopted(n) && !sources[n]
	})
	if err != nil {
		return l, 0, err
	}
	// Reworking the void serial would leave the live old serial on the other
	// board of the pair valid in the ledger after that board is renumbered.
	if root, ok := l.liveReworkSource(old); ok {
		return l, 0, &serialReworkFromError{Old: old, From: *l.Void[old].From, Root: root}
	}
	out := l.clone()
	out.Rework = &serialRework{Old: old, New: serial}
	return out, serial, nil
}

// The seen set guards against a ledger file whose From links form a loop.
func (l serialLedger) liveReworkSource(serial uint64) (uint64, bool) {
	seen := map[uint64]bool{}
	for {
		v, ok := l.Void[serial]
		if !ok {
			return serial, len(seen) > 0
		}
		if v.From == nil || seen[serial] {
			return 0, false
		}
		seen[serial] = true
		serial = *v.From
	}
}

// Once the new serial has been flashed on either side, or may have been
// (pending), a board can carry it, so it is voided rather than handed out again.
func (l serialLedger) cancelRework(now time.Time) (serialLedger, error) {
	if l.Rework == nil {
		return l, errSerialNoRework
	}
	out := l.clone()
	r := *out.Rework
	out.Rework = nil
	if out.recorded(r.New) || out.pendingSerial(r.New) {
		if out.Void == nil {
			out.Void = make(map[uint64]serialVoid)
		}
		out.Void[r.New] = serialVoid{At: serialTime(now), From: &r.Old}
		delete(out.Hold, r.New)
		maps.DeleteFunc(out.Pending, func(_ string, p serialPending) bool { return p.Serial == r.New })
	}
	return out, nil
}

func (l serialLedger) abandonPending(side string, now time.Time) (serialLedger, error) {
	if !validSerialSide(side) {
		return l, errSerialSide
	}
	p, ok := l.Pending[side]
	if !ok {
		return l, errSerialNotPending
	}
	if l.Rework != nil && l.Rework.New == p.Serial {
		return l.cancelRework(now)
	}
	out := l.clone()
	if out.Void == nil {
		out.Void = make(map[uint64]serialVoid)
	}
	out.Void[p.Serial] = serialVoid{At: serialTime(now)}
	delete(out.Hold, p.Serial)
	maps.DeleteFunc(out.Pending, func(_ string, q serialPending) bool { return q.Serial == p.Serial })
	return out, nil
}

func (l serialLedger) validate() error {
	if l.Schema != serialLedgerSchema {
		return errSerialLedgerSchema
	}
	if l.Start == nil {
		if len(l.Done) > 0 || len(l.Void) > 0 || len(l.Hold) > 0 || len(l.Pending) > 0 || l.Rework != nil {
			return fmt.Errorf("%w: records without a start serial", errSerialLedgerConflict)
		}
		return nil
	}
	if *l.Start > maxSerialValue {
		return fmt.Errorf("%w: start serial out of range", errSerialLedgerConflict)
	}
	for n, d := range l.Done {
		if n > maxSerialValue || (d.L == nil && d.R == nil) || !validSerialChip(d.Chip) ||
			(d.L == nil && strings.Contains(d.Chip, "L")) || (d.R == nil && strings.Contains(d.Chip, "R")) {
			return fmt.Errorf("%w: done entry %d", errSerialLedgerConflict, n)
		}
	}
	for n, h := range l.Hold {
		if n > maxSerialValue || (h.L == nil && h.R == nil) || (h.L != nil && l.doneOn(n, "L")) ||
			(h.R != nil && l.doneOn(n, "R")) || l.voided(n) || l.pendingSerial(n) ||
			(l.Rework != nil && l.Rework.New == n) {
			return fmt.Errorf("%w: hold entry %d", errSerialLedgerConflict, n)
		}
	}
	for n, v := range l.Void {
		if n > maxSerialValue || v.At.IsZero() || slices.ContainsFunc(v.Replacements, func(r uint64) bool { return r > maxSerialValue }) ||
			v.From != nil && (*v.From == n || *v.From > maxSerialValue) {
			return fmt.Errorf("%w: void entry %d", errSerialLedgerConflict, n)
		}
	}
	if r := l.Rework; r != nil {
		partial := l.recorded(r.New)
		if r.Old == r.New || r.Old > maxSerialValue || r.New > maxSerialValue || l.voided(r.New) ||
			(l.doneOn(r.New, "L") && l.doneOn(r.New, "R")) ||
			slices.Contains(l.Void[r.Old].Replacements, r.New) != partial {
			return fmt.Errorf("%w: rework %d to %d", errSerialLedgerConflict, r.Old, r.New)
		}
	}
	for side, p := range l.Pending {
		if !validSerialSide(side) || p.Serial > maxSerialValue || p.Started.IsZero() ||
			l.doneOn(p.Serial, side) || l.voided(p.Serial) {
			return fmt.Errorf("%w: pending entry %q", errSerialLedgerConflict, side)
		}
	}
	return nil
}

// Only the form encodeSerialLedger writes is accepted: re-encoding has to give
// the input with its whitespace removed, which rejects duplicate keys, keys
// with leading zeros and field names in another case that the decoder would
// otherwise merge silently.
func decodeSerialLedger(data []byte) (serialLedger, error) {
	var head struct {
		Schema json.RawMessage `json:"schema"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return serialLedger{}, errSerialLedgerInvalid
	}
	var schema int
	if head.Schema == nil || json.Unmarshal(head.Schema, &schema) != nil || schema != serialLedgerSchema {
		return serialLedger{}, errSerialLedgerSchema
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var l serialLedger
	if err := decoder.Decode(&l); err != nil {
		return serialLedger{}, errSerialLedgerInvalid
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return serialLedger{}, errSerialLedgerInvalid
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return serialLedger{}, errSerialLedgerInvalid
	}
	canonical, err := json.Marshal(l)
	if err != nil || !bytes.Equal(canonical, compact.Bytes()) {
		return serialLedger{}, errSerialLedgerInvalid
	}
	if err := l.validate(); err != nil {
		return serialLedger{}, err
	}
	return l, nil
}

func encodeSerialLedger(l serialLedger) ([]byte, error) {
	if err := l.validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if len(data) > maxSerialLedgerBytes {
		return nil, errSerialLedgerTooLarge
	}
	return data, nil
}

type serialStore struct {
	dir  string
	lock *os.File
}

// Holding the lock makes this process the only writer, so any temporary file
// left in the directory belongs to a save that died.
func openSerialStore(dir string) (*serialStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := lockSerialDir(dir)
	if err != nil {
		return nil, err
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.Type().IsRegular() && serialTempRe.MatchString(e.Name()) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return &serialStore{dir: dir, lock: lock}, nil
}

func (s *serialStore) close() error {
	return s.lock.Close()
}

func (s *serialStore) path(projectID string) (string, error) {
	if !projectIDPattern.MatchString(projectID) {
		return "", errSerialProjectID
	}
	return filepath.Join(s.dir, projectID+serialLedgerExt), nil
}

// A missing file is an empty ledger with no start serial: moving the file
// away is how an engineer resets a station (design 5.3).
func (s *serialStore) load(projectID string) (serialLedger, error) {
	path, err := s.path(projectID)
	if err != nil {
		return serialLedger{}, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return newSerialLedger(), nil
	}
	if err != nil {
		return serialLedger{}, err
	}
	if !info.Mode().IsRegular() {
		return serialLedger{}, fmt.Errorf("%s: %w", path, errSerialLedgerInvalid)
	}
	file, err := os.Open(path)
	if err != nil {
		return serialLedger{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSerialLedgerBytes+1))
	if err != nil {
		return serialLedger{}, err
	}
	if len(data) > maxSerialLedgerBytes {
		return serialLedger{}, fmt.Errorf("%s: %w", path, errSerialLedgerTooLarge)
	}
	l, err := decodeSerialLedger(data)
	if err != nil {
		return serialLedger{}, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

func (s *serialStore) save(projectID string, l serialLedger) error {
	return s.write(projectID, l, maxSerialLedgerBytes)
}

func (s *serialStore) saveBeforeFlash(projectID string, l serialLedger) error {
	return s.write(projectID, l, maxSerialLedgerBytes-serialLedgerReserve)
}

func (s *serialStore) write(projectID string, l serialLedger, maxBytes int) error {
	path, err := s.path(projectID)
	if err != nil {
		return err
	}
	data, err := encodeSerialLedger(l)
	if err == nil && len(data) > maxBytes {
		err = errSerialLedgerTooLarge
	}
	if err == nil {
		_, err = decodeSerialLedger(data)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	temp, err := os.CreateTemp(s.dir, "."+projectID+serialLedgerExt+".*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tempPath)
		}
	}()
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := renameSerialLedger(tempPath, path); err != nil {
		return err
	}
	committed = true
	return nil
}
