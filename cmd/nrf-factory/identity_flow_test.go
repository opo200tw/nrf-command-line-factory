package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const identityTestID = "demo-earbud"

// fakeChip holds the bytes at the identity record address of an invented
// target: `device read` answers from it, and a successful `device program`
// copies the record bytes of the firmware file into it.
type fakeChip struct {
	mu           sync.Mutex
	address      uint32
	mem          []byte
	afterProgram func(mem []byte)
}

func argValue(args []string, key string) string {
	i := indexOf(args, key)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

func (c *fakeChip) read(args []string, output io.Writer) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if argValue(args, "--address") != fmt.Sprintf("0x%X", c.address) || argValue(args, "--bytes") != strconv.Itoa(len(c.mem)) {
		return errors.New("exit status 1")
	}
	values := make([]string, len(c.mem))
	for i, b := range c.mem {
		values[i] = strconv.Itoa(int(b))
	}
	_, _ = fmt.Fprintf(output, `{"devices":[{"memoryData":[{"startAddress":"0x%x","values":[%s]}],"name":"memory-read","serialNumber":"%s"}]}`+"\n",
		c.address, strings.Join(values, ","), argValue(args, "--serial-number"))
	return nil
}

func (c *fakeChip) program(args []string) {
	data, err := os.ReadFile(argValue(args, "--firmware"))
	if err != nil {
		return
	}
	img, err := parseIntelHex(bytes.NewReader(data))
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if got, ok := img.read(c.address, len(c.mem)); ok {
		copy(c.mem, got)
	}
	if c.afterProgram != nil {
		c.afterProgram(c.mem)
	}
}

func (c *fakeChip) set(record []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	copy(c.mem, record)
}

func (c *fakeChip) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.mem)
}

type identityEnv struct {
	t      *testing.T
	app    *app
	runner *eraseRunner
	chip   *fakeChip
	spec   *identitySpec
	state  string
	log    *strings.Builder
}

func identityShared(side string) string {
	return sideHex("SIDE=" + side)
}

func newIdentityEnv(t *testing.T, eraseAll bool) *identityEnv {
	t.Helper()
	return newIdentityEnvIn(t, eraseAll, t.TempDir())
}

func newIdentityEnvIn(t *testing.T, eraseAll bool, state string) *identityEnv {
	t.Helper()
	isolateTemp(t)
	spec := mustDemoSpec(t)
	chip := &fakeChip{address: spec.address, mem: bytes.Repeat([]byte{0xFF}, len(spec.template))}
	runner := &eraseRunner{chip: chip}
	application := newApp("nrfutil", runner.run, true, "ready")
	application.setProjects([]project{
		{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, eraseAll: eraseAll, identity: spec},
		{id: "plain", name: "無規則"},
	}, nil)
	log := &strings.Builder{}
	application.runLog = log
	application.attachSerials(state, nil, io.Discard)
	t.Cleanup(func() {
		if application.serials.store != nil {
			_ = application.serials.store.close()
		}
	})
	return &identityEnv{t: t, app: application, runner: runner, chip: chip, spec: spec, state: state, log: log}
}

func (e *identityEnv) sp() *serialProject {
	return e.app.serialProject(identityTestID)
}

func (e *identityEnv) path() string {
	return filepath.Join(e.state, serialsDirName, identityTestID+serialLedgerExt)
}

// seed stores l and makes the app read it back, as after a restart.
func (e *identityEnv) seed(l serialLedger) {
	e.t.Helper()
	sp := e.sp()
	if err := sp.store.save(identityTestID, l); err != nil {
		e.t.Fatal(err)
	}
	sp.mu.Lock()
	sp.loaded = false
	sp.mu.Unlock()
	if _, problem := sp.current(); problem != "" {
		e.t.Fatal(problem)
	}
}

func (e *identityEnv) ledger() serialLedger {
	e.t.Helper()
	l, problem := e.sp().current()
	if problem != "" {
		e.t.Fatal(problem)
	}
	return l
}

func (e *identityEnv) disk() []byte {
	e.t.Helper()
	data, err := os.ReadFile(e.path())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		e.t.Fatal(err)
	}
	return data
}

func (e *identityEnv) diskLedger() serialLedger {
	e.t.Helper()
	l, err := decodeSerialLedger(e.disk())
	if err != nil {
		e.t.Fatal(err)
	}
	return l
}

func (e *identityEnv) record(serial uint64, side string) []byte {
	e.t.Helper()
	_, record, err := e.spec.buildRecord(serial, side)
	if err != nil {
		e.t.Fatal(err)
	}
	return record
}

func (e *identityEnv) flash(side, firmware string) (int, []apiEvent, string) {
	e.t.Helper()
	recorder := httptest.NewRecorder()
	e.app.handleFlash(recorder, projectFlashRequest(e.t, identityTestID, side, "shared.hex", firmware))
	if recorder.Code != http.StatusOK {
		return recorder.Code, nil, recorder.Body.String()
	}
	return recorder.Code, decodeEvents(e.t, recorder.Body.Bytes()), recorder.Body.String()
}

func (e *identityEnv) flashDone(side string) (apiEvent, []apiEvent) {
	e.t.Helper()
	code, events, body := e.flash(side, identityShared(side))
	if code != http.StatusOK {
		e.t.Fatalf("status = %d, body = %s", code, body)
	}
	return events[len(events)-1], events
}

func (e *identityEnv) counts() (int, int) {
	state := e.app.currentSnapshot()
	return state.Projects[0].LeftCount, state.Projects[0].RightCount
}

func (e *identityEnv) programs() int {
	return len(e.runner.callsOf("program"))
}

func hasEventText(events []apiEvent, text string) bool {
	for _, event := range events {
		if strings.Contains(event.Message, text) {
			return true
		}
	}
	return false
}

func resignDemo(mem []byte) {
	putIdentityUint(mem[18:20], uint64(demoCRC.compute(mem[:18])), true)
}

func identityPendingFlashed(t *testing.T, l serialLedger, side, reason string) (serialLedger, uint64) {
	t.Helper()
	l, serial := serialBegin(t, l, side)
	l, err := l.unconfirmed(side, serial, reason)
	if err != nil {
		t.Fatal(err)
	}
	return l, serial
}

func failSerialRenames(t *testing.T, failing *atomic.Bool) {
	t.Helper()
	renameSerialLedger = func(temp, path string) error {
		if failing.Load() {
			return errors.New("interrupted")
		}
		return replaceSerialLedger(temp, path)
	}
	t.Cleanup(func() { renameSerialLedger = replaceSerialLedger })
}

func TestIdentityFlashAssignsRecordsAndCounts(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))

	last, events := e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 1021" {
		t.Fatalf("last event = %+v", last)
	}
	if !hasEventText(events, "晶片上沒有裝置識別紀錄，配發流水號 1021（L 側）") {
		t.Errorf("trace does not say the chip had no record: %+v", events)
	}
	if strings.Contains(e.log.String(), "晶片上沒有裝置識別紀錄") || !strings.Contains(e.log.String(), "燒錄結果：L 側燒錄成功，流水號 1021") {
		t.Errorf("run log = %q", e.log.String())
	}
	l := e.diskLedger()
	if !l.doneOn(1021, "L") || len(l.Pending) != 0 || serialNext(t, l, "L") != 1022 {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}
	if left, right := e.counts(); left != 1 || right != 0 {
		t.Errorf("counts = %d, %d", left, right)
	}
	if !bytes.Equal(e.chip.bytes(), e.record(1021, "L")) {
		t.Errorf("chip = %x", e.chip.bytes())
	}
	if got := e.runner.stages(); !slices.Equal(got, []string{"list", "read", "list", "program", "read"}) {
		t.Errorf("stages = %q", got)
	}
}

func TestIdentityFlashFailsBeforeProgramClearsFreshPending(t *testing.T) {
	shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	e.runner.lists = []string{eraseTestJLink, zeroDevices}

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "找不到 J-Link") || !strings.Contains(last.Message, "流水號 1021 沒有使用") {
		t.Fatalf("last event = %+v", last)
	}
	if l := e.diskLedger(); len(l.Pending) != 0 || serialNext(t, l, "L") != 1021 {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}
	if e.programs() != 0 {
		t.Error("program ran")
	}
	if left, _ := e.counts(); left != 0 {
		t.Errorf("left count = %d", left)
	}
}

func TestIdentityFlashFailsBeforeProgramKeepsUnconfirmedPending(t *testing.T) {
	shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
	e := newIdentityEnv(t, false)
	l, serial := identityPendingFlashed(t, serialWithStart(t, 1021), "L", "燒錄未完成：先前那一次")
	e.seed(l)
	e.runner.lists = []string{eraseTestJLink, zeroDevices}

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "流水號 1021 保留給 L 側") {
		t.Fatalf("last event = %+v", last)
	}
	p, ok := e.diskLedger().Pending["L"]
	if !ok || p.Serial != serial || !p.Flashed || p.Reason != "燒錄未完成：先前那一次" {
		t.Errorf("pending = %+v, %v", p, ok)
	}
	if e.programs() != 0 {
		t.Error("program ran")
	}
}

func TestIdentityFlashProgramFailureKeepsPending(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	e.runner.programs = []programStep{{output: "Programming\nError: fake\n", err: errFakeProgram}}

	last, _ := e.flashDone("L")
	if last.Success || !strings.HasPrefix(last.Message, "燒錄失敗：") || !strings.Contains(last.Message, "流水號 1021 保留給 L 側") {
		t.Fatalf("last event = %+v", last)
	}
	p, ok := e.diskLedger().Pending["L"]
	if !ok || p.Serial != 1021 || !p.Flashed || !strings.HasPrefix(p.Reason, "燒錄未完成：") {
		t.Errorf("pending = %+v, %v", p, ok)
	}
	if left, _ := e.counts(); left != 0 {
		t.Errorf("left count = %d", left)
	}
}

func TestIdentityFlashForcedStop(t *testing.T) {
	t.Run("during program", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		e.seed(serialWithStart(t, 1021))
		e.runner.programs = []programStep{{err: context.Canceled}}
		e.runner.onProgram = e.app.abortOperations

		last, _ := e.flashDone("L")
		want := "燒錄已被強制中止，目標可能只寫入一部分，請重新燒錄（流水號 1021 保留給 L 側）"
		if last.Success || last.Message != want {
			t.Fatalf("last event = %+v", last)
		}
		if !strings.Contains(e.log.String(), "燒錄結果："+want+"\n") {
			t.Errorf("run log = %q", e.log.String())
		}
		if p, ok := e.diskLedger().Pending["L"]; !ok || p.Serial != 1021 || !p.Flashed {
			t.Errorf("pending = %+v, %v", p, ok)
		}
		if left, _ := e.counts(); left != 0 {
			t.Errorf("left count = %d", left)
		}
	})
	t.Run("during pre-read", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		e.seed(serialWithStart(t, 1021))
		before := e.disk()
		e.runner.reads = []fakeRead{func(context.Context, []string, io.Writer) error {
			e.app.abortOperations()
			return context.Canceled
		}}

		last, _ := e.flashDone("L")
		want := "燒錄已被強制中止，這一筆沒有開始寫入，目標沒有被改動"
		if last.Success || last.Message != want {
			t.Fatalf("last event = %+v", last)
		}
		if !strings.Contains(e.log.String(), "燒錄結果："+want+"\n") {
			t.Errorf("run log = %q", e.log.String())
		}
		if e.programs() != 0 || !bytes.Equal(e.disk(), before) {
			t.Errorf("stages = %q", e.runner.stages())
		}
	})
	abortPreRead := func(e *identityEnv) {
		e.runner.reads = []fakeRead{func(context.Context, []string, io.Writer) error {
			e.app.abortOperations()
			return context.Canceled
		}}
	}
	for _, c := range []struct {
		name string
		seed func(e *identityEnv)
	}{
		{"pre-read after an earlier attempt on record", func(e *identityEnv) {
			l, _ := identityPendingFlashed(t, serialWithStart(t, 1021), "L", "讀回未完成")
			e.seed(l)
		}},
		{"pre-read after a run killed during the program step", func(e *identityEnv) {
			l, serial := serialBegin(t, serialWithStart(t, 1021), "L")
			e.seed(serialMarkFlashed(t, l, "L", serial))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newIdentityEnv(t, false)
			c.seed(e)
			before := e.disk()
			abortPreRead(e)

			last, _ := e.flashDone("L")
			want := "燒錄已被強制中止，這一次沒有開始寫入；先前的嘗試可能已寫入目標"
			if last.Success || last.Message != want {
				t.Fatalf("last event = %+v", last)
			}
			if !strings.Contains(e.log.String(), "燒錄結果："+want+"\n") {
				t.Errorf("run log = %q", e.log.String())
			}
			if e.programs() != 0 || !bytes.Equal(e.disk(), before) {
				t.Errorf("stages = %q", e.runner.stages())
			}
		})
	}
	t.Run("timed out during pre-read", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		e.seed(serialWithStart(t, 1021))
		before := e.disk()
		deadline, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		t.Cleanup(cancel)
		e.app.opCtx = deadline
		e.runner.reads = []fakeRead{func(ctx context.Context, _ []string, _ io.Writer) error {
			<-ctx.Done()
			return ctx.Err()
		}}

		last, _ := e.flashDone("L")
		want := "燒錄逾時，這一筆沒有開始寫入，目標沒有被改動"
		if last.Success || last.Message != want {
			t.Fatalf("last event = %+v", last)
		}
		if !strings.Contains(e.log.String(), "燒錄結果："+want+"\n") {
			t.Errorf("run log = %q", e.log.String())
		}
		if e.programs() != 0 || !bytes.Equal(e.disk(), before) {
			t.Errorf("stages = %q", e.runner.stages())
		}
	})
	t.Run("while waiting for the J-Link after taking a serial", func(t *testing.T) {
		shortenJLinkSettle(t, 5*time.Second, 5*time.Millisecond)
		e := newIdentityEnv(t, false)
		e.seed(serialWithStart(t, 1021))
		e.runner.lists = []string{eraseTestJLink, noJLinkListing}
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			for {
				e.runner.mu.Lock()
				waiting := e.runner.listN >= 3
				e.runner.mu.Unlock()
				if waiting {
					e.app.abortOperations()
					return
				}
				select {
				case <-stop:
					return
				case <-time.After(time.Millisecond):
				}
			}
		}()

		last, _ := e.flashDone("L")
		want := "燒錄已被強制中止，這一筆沒有開始寫入，目標沒有被改動（流水號 1021 沒有使用）"
		if last.Success || last.Message != want {
			t.Fatalf("last event = %+v", last)
		}
		if e.programs() != 0 || len(e.diskLedger().Pending) != 0 {
			t.Errorf("stages = %q, ledger = %s", e.runner.stages(), e.disk())
		}
	})
}

func TestIdentityFlashReadbackUnreadableKeepsPending(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	e.runner.reads = []fakeRead{nil, func(context.Context, []string, io.Writer) error { return errors.New("exit status 1") }}

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "燒錄完成，但讀回讀不到晶片上的裝置識別紀錄") || strings.Contains(last.Message, "燒錄前讀不到") {
		t.Fatalf("last event = %+v", last)
	}
	if p := e.diskLedger().Pending["L"]; p.Serial != 1021 || !p.Flashed || p.Reason != "讀回未完成" {
		t.Errorf("pending = %+v", p)
	}
	if left, _ := e.counts(); left != 0 {
		t.Errorf("left count = %d", left)
	}
}

func TestIdentityFlashReadbackMismatch(t *testing.T) {
	cases := []struct {
		name string
		edit func(mem []byte)
		item string
	}{
		{"serial", func(mem []byte) { mem[8]++; resignDemo(mem) }, "流水號：讀到 1022，應為 1021"},
		{"side", func(mem []byte) { mem[13] = 0x02; resignDemo(mem) }, "側別"},
		{"checksum", func(mem []byte) { mem[18] ^= 0xFF }, "檢查碼"},
		{"other bytes", func(mem []byte) { mem[0] ^= 0xFF; resignDemo(mem) }, "其餘位元組"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newIdentityEnv(t, false)
			e.seed(serialWithStart(t, 1021))
			e.chip.afterProgram = c.edit

			last, _ := e.flashDone("L")
			if last.Success || !strings.Contains(last.Message, "讀回的裝置識別紀錄不符（"+c.item+"）") {
				t.Fatalf("last event = %+v", last)
			}
			l := e.diskLedger()
			if p := l.Pending["L"]; p.Serial != 1021 || !p.Flashed || p.Reason != "讀回不符："+c.item || l.recorded(1021) {
				t.Errorf("ledger = %s", serialMustJSON(t, l))
			}
			if left, _ := e.counts(); left != 0 {
				t.Errorf("left count = %d", left)
			}
		})
	}
}

func TestIdentityOutcomeSaveFailureKeepsLedger(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	var failing atomic.Bool
	failSerialRenames(t, &failing)
	var afterProgram []byte
	e.chip.afterProgram = func([]byte) {
		afterProgram = e.disk()
		failing.Store(true)
	}

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "燒錄與讀回都相符，但配號紀錄寫不進磁碟") || !strings.Contains(last.Message, "流水號 1021 保留給 L 側") {
		t.Fatalf("last event = %+v", last)
	}
	if !bytes.Equal(e.disk(), afterProgram) {
		t.Errorf("disk changed after the failed saves:\n%s\n%s", afterProgram, e.disk())
	}
	l := e.ledger()
	if p := l.Pending["L"]; p.Serial != 1021 || !p.Flashed || p.Reason != serialStartedReason || l.recorded(1021) {
		t.Errorf("memory ledger = %s", serialMustJSON(t, l))
	}
	if left, _ := e.counts(); left != 0 {
		t.Errorf("left count = %d", left)
	}
}

func TestIdentityFlashNoJLinkBeforeReadLeavesLedger(t *testing.T) {
	shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	before := e.disk()
	e.runner.lists = []string{zeroDevices}

	last, _ := e.flashDone("L")
	if last.Success || last.Message != "燒錄失敗：找不到 J-Link" {
		t.Fatalf("last event = %+v", last)
	}
	if got := e.runner.stages(); slices.Contains(got, "read") || slices.Contains(got, "program") {
		t.Errorf("stages = %q", got)
	}
	if !bytes.Equal(e.disk(), before) {
		t.Error("ledger file changed")
	}
}

func identityVoidLedger(t *testing.T, replacements []uint64) serialLedger {
	t.Helper()
	l := serialWithStart(t, 1)
	stamp := serialTime(serialTestNow)
	l.Void = map[uint64]serialVoid{1003: {At: stamp, Replacements: replacements}}
	if len(replacements) > 0 {
		l.Done = map[uint64]serialDone{replacements[0]: {L: &stamp, R: &stamp}}
	}
	return serialRoundTrip(t, l)
}

func TestIdentityFlashBlockedByChip(t *testing.T) {
	cases := []struct {
		name   string
		ledger func(t *testing.T) serialLedger
		chip   func(e *identityEnv) []byte
		want   string
	}{
		{
			"other side",
			func(t *testing.T) serialLedger { return serialWithStart(t, 1021) },
			func(e *identityEnv) []byte { return e.record(1021, "R") },
			"板子上已有 R 側的流水號 1021，與選擇的 L 側不符，未燒錄",
		},
		{
			"side neither",
			func(t *testing.T) serialLedger { return serialWithStart(t, 1021) },
			func(e *identityEnv) []byte {
				r := e.record(1021, "L")
				r[13] = 0x03
				resignDemo(r)
				return r
			},
			"板子上的裝置識別紀錄無法判定側別或流水號，未燒錄",
		},
		{
			"void",
			func(t *testing.T) serialLedger { return identityVoidLedger(t, nil) },
			func(e *identityEnv) []byte { return e.record(1003, "L") },
			"板子上的流水號 1003 已作廢，未燒錄；這片板子要再用，請以 1003 為舊號開始重工",
		},
		{
			"void with replacement",
			func(t *testing.T) serialLedger { return identityVoidLedger(t, []uint64{1030}) },
			func(e *identityEnv) []byte { return e.record(1003, "L") },
			"板子上的流水號 1003 已作廢（重工改配 1030），未燒錄；這片板子要再用，請以 1003 為舊號開始重工",
		},
		{
			"void with a pending flash",
			func(t *testing.T) serialLedger {
				l, _ := serialBegin(t, identityVoidLedger(t, []uint64{1030}), "R")
				return l
			},
			func(e *identityEnv) []byte { return e.record(1003, "L") },
			"板子上的流水號 1003 已作廢（重工改配 1030），未燒錄；這片板子要再用，請先完成 R 側流水號 1 那一片或放棄那一筆，再以 1003 為舊號開始重工",
		},
		{
			"cancelled rework's new serial",
			identityCancelledNewLedger,
			func(e *identityEnv) []byte { return e.record(4, "L") },
			"板子上的流水號 4 已作廢（重工 2 時配的新號），未燒錄；這片板子要再用，請以 2 為舊號開始重工",
		},
		{
			"cancelled rework's new serial with a pending flash",
			func(t *testing.T) serialLedger {
				l, _ := serialBegin(t, identityCancelledNewLedger(t), "R")
				return l
			},
			func(e *identityEnv) []byte { return e.record(4, "L") },
			"板子上的流水號 4 已作廢（重工 2 時配的新號），未燒錄；這片板子要再用，請先完成 R 側流水號 5 那一片或放棄那一筆，再以 2 為舊號開始重工",
		},
		{
			"cancelled rework's new serial, source old void",
			func(t *testing.T) serialLedger { return identityCancelledAfterOneSide(t, false) },
			func(e *identityEnv) []byte { return e.record(4, "L") },
			"板子上的流水號 4 已作廢（重工 2 時配的新號），未燒錄；這片板子要再用，請以 4 為舊號開始重工",
		},
		{
			"cancelled rework's new serial, later replaced",
			func(t *testing.T) serialLedger { return identityCancelledAfterOneSide(t, true) },
			func(e *identityEnv) []byte { return e.record(4, "L") },
			"板子上的流水號 4 已作廢（重工 2 時配的新號；重工改配 5），未燒錄；這片板子要再用，請以 4 為舊號開始重工",
		},
		{
			"another board during rework",
			func(t *testing.T) serialLedger {
				l, _, err := serialWithStart(t, 1).startRework(50, serialTestLimit)
				if err != nil {
					t.Fatal(err)
				}
				return l
			},
			func(e *identityEnv) []byte { return e.record(1015, "L") },
			"重工進行中（舊號 50、新號 1），這片板子上是流水號 1015，請放上重工的板子，或先取消重工",
		},
		{
			"serial pending on the other side",
			func(t *testing.T) serialLedger {
				l, _ := serialFlash(t, serialWithStart(t, 1), "R")
				l, _ = serialBegin(t, l, "R")
				return l
			},
			func(e *identityEnv) []byte { return e.record(2, "L") },
			"板子上的流水號 2 正由 R 側上一筆使用中，未燒錄；請先完成或放棄 R 側那一筆再燒",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newIdentityEnv(t, false)
			e.seed(c.ledger(t))
			e.chip.set(c.chip(e))
			before := e.disk()

			last, _ := e.flashDone("L")
			if last.Success || last.Level != "error" || last.Message != c.want {
				t.Fatalf("last event = %+v\nwant %q", last, c.want)
			}
			if !bytes.Equal(e.disk(), before) {
				t.Error("ledger file changed")
			}
			if e.programs() != 0 || len(e.runner.callsOf("read")) != 1 {
				t.Errorf("stages = %q", e.runner.stages())
			}
			if left, right := e.counts(); left != 0 || right != 0 {
				t.Errorf("counts = %d, %d", left, right)
			}
			if !strings.Contains(e.log.String(), "燒錄結果："+c.want) {
				t.Errorf("run log = %q", e.log.String())
			}
		})
	}
}

func identityReworkLinkedLedger(t *testing.T) serialLedger {
	t.Helper()
	l, first, err := serialWithStart(t, 1).startRework(50, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	l, _ = serialFlash(t, l, "L")
	if l, err = l.cancelRework(serialTestNow); err != nil {
		t.Fatal(err)
	}
	if l, _, err = l.startRework(50, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	if !l.voided(first) || l.Rework.New != 2 {
		t.Fatalf("ledger = %s", serialMustJSON(t, l))
	}
	return serialRoundTrip(t, l)
}

func TestIdentityFlashUsesChipClassification(t *testing.T) {
	type flowCase struct {
		name       string
		ledger     func(t *testing.T) serialLedger
		chip       func(e *identityEnv) []byte
		read       fakeRead
		wantSerial uint64
		wantTrace  string
		logged     bool
		credit     bool
		suffix     string
	}
	failRead := func(output string, err error) fakeRead {
		return func(_ context.Context, _ []string, w io.Writer) error {
			_, _ = io.WriteString(w, output)
			return err
		}
	}
	timeout := chipReadTimeout
	chipReadTimeout = 100 * time.Millisecond
	t.Cleanup(func() { chipReadTimeout = timeout })
	hang := func(ctx context.Context, _ []string, _ io.Writer) error {
		select {
		case <-ctx.Done():
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Errorf("read ended by %v, want its own deadline", ctx.Err())
			}
			return ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("the pre-flash read has no deadline")
			return errors.New("no deadline")
		}
	}
	unreadable := "燒錄前讀不到晶片上的裝置識別紀錄（讀取指令失敗），照配號紀錄使用流水號 1021（L 側）"
	start := func(t *testing.T) serialLedger { return serialWithStart(t, 1021) }
	cases := []flowCase{
		{"refused", start, nil, failRead("", errors.New("exit status 1")), 1021, unreadable, true, true, ""},
		{"timed out", start, nil, hang, 1021, unreadable, true, true, ""},
		{"connect failed", start, nil, failRead(`{"type":"task_end","data":{"result":"fail","message":"cannot connect"}}`+"\n", errors.New("exit status 1")), 1021, unreadable, true, true, ""},
		{"unparsable output", start, nil, failRead("not json\n", nil), 1021, unreadable, true, true, ""},
		{"all ones", start, nil, nil, 1021, "晶片上沒有裝置識別紀錄，配發流水號 1021（L 側）", false, true, ""},
		{"checksum mismatch", start, func(e *identityEnv) []byte {
			r := e.record(2003, "L")
			r[18] ^= 1
			return r
		}, nil, 1021, "晶片上沒有裝置識別紀錄，配發流水號 1021（L 側）", false, true, ""},
		{"other bytes differ", start, func(e *identityEnv) []byte {
			r := e.record(2003, "L")
			r[2] ^= 1
			resignDemo(r)
			return r
		}, nil, 1021, "晶片上沒有裝置識別紀錄，配發流水號 1021（L 側）", false, true, ""},
		{"step 1 rework old", func(t *testing.T) serialLedger {
			l := serialPairs(t, serialWithStart(t, 50), 1)
			l, _, err := l.startRework(50, serialTestLimit)
			if err != nil {
				t.Fatal(err)
			}
			return l
		}, func(e *identityEnv) []byte { return e.record(50, "L") }, nil, 51, "晶片上是流水號 50（L 側），是重工的板子，改用重工的新號 51", true, true, ""},
		{"step 2 rework new pending", func(t *testing.T) serialLedger {
			l, _, err := serialWithStart(t, 1).startRework(50, serialTestLimit)
			if err != nil {
				t.Fatal(err)
			}
			l, _ = identityPendingFlashed(t, l, "L", "讀回未完成")
			return l
		}, func(e *identityEnv) []byte { return e.record(1, "L") }, nil, 1, "晶片上是流水號 1（L 側），是上次沒有完成的那一號，接續燒錄", true, true, ""},
		{"step 2 rework new done", func(t *testing.T) serialLedger {
			l, _, err := serialWithStart(t, 1).startRework(50, serialTestLimit)
			if err != nil {
				t.Fatal(err)
			}
			l, _ = serialFlash(t, l, "L")
			return l
		}, func(e *identityEnv) []byte { return e.record(1, "L") }, nil, 1, "晶片上是流水號 1（L 側），這一號的 L 側已完成，沿用原號重燒，成功不計數", true, false, "（重燒，不計數）"},
		{"step 2 and 8 rework new on a fresh side", func(t *testing.T) serialLedger {
			l, _, err := serialWithStart(t, 1).startRework(50, serialTestLimit)
			if err != nil {
				t.Fatal(err)
			}
			l, _ = serialFlash(t, l, "R")
			return l
		}, func(e *identityEnv) []byte { return e.record(1, "L") }, nil, 1, "晶片上是流水號 1（L 側），正是這一側接下來要配的號，照配號紀錄使用這一號", true, true, ""},
		{"step 3 linked void", identityReworkLinkedLedger, func(e *identityEnv) []byte { return e.record(1, "L") }, nil, 2, "晶片上是流水號 1（L 側），是重工的板子，改用重工的新號 2", true, true, ""},
		{"step 5 pending", func(t *testing.T) serialLedger {
			l, _ := identityPendingFlashed(t, serialWithStart(t, 1021), "L", "燒錄未完成：先前")
			return l
		}, func(e *identityEnv) []byte { return e.record(1021, "L") }, nil, 1021, "晶片上是流水號 1021（L 側），是上次沒有完成的那一號，接續燒錄", true, true, ""},
		{"step 8 next on this side", func(t *testing.T) serialLedger {
			l, _ := serialBegin(t, serialWithStart(t, 1), "R")
			return l
		}, func(e *identityEnv) []byte { return e.record(1, "L") }, nil, 1, "晶片上是流水號 1（L 側），正是這一側接下來要配的號，照配號紀錄使用這一號", true, true, ""},
		{"step 9 not in the ledger", start, func(e *identityEnv) []byte { return e.record(2003, "L") }, nil, 2003, "晶片上是流水號 2003（L 側），不在本工站的配號紀錄中，沿用這一號", true, true, "（沿用原號）"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newIdentityEnv(t, false)
			e.seed(c.ledger(t))
			if c.chip != nil {
				e.chip.set(c.chip(e))
			}
			if c.read != nil {
				e.runner.reads = []fakeRead{c.read}
			}
			last, events := e.flashDone("L")
			want := fmt.Sprintf("L 側燒錄成功，流水號 %d%s", c.wantSerial, c.suffix)
			if !last.Success || last.Message != want {
				t.Fatalf("last event = %+v, want %q", last, want)
			}
			if !hasEventText(events, c.wantTrace) {
				t.Errorf("trace lacks %q: %+v", c.wantTrace, events)
			}
			if logged := strings.Contains(e.log.String(), "燒錄前讀取："+c.wantTrace); logged != c.logged {
				t.Errorf("run log has the line = %v, want %v: %q", logged, c.logged, e.log.String())
			}
			l := e.diskLedger()
			if _, pending := l.Pending["L"]; !l.doneOn(c.wantSerial, "L") || pending {
				t.Errorf("ledger = %s", serialMustJSON(t, l))
			}
			wantCount := 0
			if c.credit {
				wantCount = 1
			}
			if left, _ := e.counts(); left != wantCount {
				t.Errorf("left count = %d, want %d", left, wantCount)
			}
		})
	}
}

func TestIdentityReflashOfDoneSerialChangesNothing(t *testing.T) {
	e := newIdentityEnv(t, false)
	l, _ := serialFlash(t, serialWithStart(t, 1015), "L")
	l, _ = serialBegin(t, l, "L")
	e.seed(l)
	e.chip.set(e.record(1015, "L"))

	last, _ := e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 1015（重燒，不計數）" {
		t.Fatalf("last event = %+v", last)
	}
	got := e.diskLedger()
	if serialMustJSON(t, got) != serialMustJSON(t, l) {
		t.Errorf("ledger changed:\n%s\n%s", serialMustJSON(t, l), serialMustJSON(t, got))
	}
	if left, _ := e.counts(); left != 0 {
		t.Errorf("left count = %d", left)
	}
}

func TestIdentityReflashFailureChangesNothing(t *testing.T) {
	e := newIdentityEnv(t, false)
	l, _ := serialFlash(t, serialWithStart(t, 1015), "L")
	e.seed(l)
	e.chip.set(e.record(1015, "L"))
	e.runner.programs = []programStep{{err: errFakeProgram}}
	before := e.disk()

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "晶片上的流水號 1015 未記為完成") {
		t.Fatalf("last event = %+v", last)
	}
	if !bytes.Equal(e.disk(), before) {
		t.Error("ledger file changed")
	}
}

func TestIdentityAdoptRecordsChipSource(t *testing.T) {
	e := newIdentityEnv(t, false)
	l, _ := serialBegin(t, serialWithStart(t, 1), "R")
	e.seed(l)
	e.chip.set(e.record(2003, "L"))

	last, _ := e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 2003（沿用原號）" {
		t.Fatalf("last event = %+v", last)
	}
	got := e.diskLedger()
	if !got.doneOn(2003, "L") || got.Done[2003].Chip != "L" || len(got.Hold) != 0 || got.Pending["R"].Serial != 1 {
		t.Errorf("ledger = %s", serialMustJSON(t, got))
	}
	if left, _ := e.counts(); left != 1 {
		t.Errorf("left count = %d", left)
	}
}

// A held serial has no release event (design 5.5): a later flash of another
// board leaves it held and never hands it out.
func TestIdentityAdoptFailureKeepsHold(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 2003))
	e.chip.set(e.record(2003, "L"))
	e.runner.programs = []programStep{{err: errFakeProgram}}

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "晶片上的流水號 2003 未記為完成") {
		t.Fatalf("last event = %+v", last)
	}
	if l := e.diskLedger(); !l.heldOn(2003, "L") || l.recorded(2003) || len(l.Pending) != 0 {
		t.Fatalf("ledger = %s", serialMustJSON(t, l))
	}

	e.runner.programs = nil
	e.chip.set(bytes.Repeat([]byte{0xFF}, len(e.spec.template)))
	last, _ = e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 2004" {
		t.Fatalf("blank board after the failed adopt = %+v", last)
	}
	l := e.diskLedger()
	if !l.heldOn(2003, "L") || serialNext(t, l, "R") != 2004 {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}
}

func TestIdentityAdoptHoldNotSavedDoesNotFlash(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1))
	e.chip.set(e.record(2003, "L"))
	var failing atomic.Bool
	failing.Store(true)
	failSerialRenames(t, &failing)
	before := e.disk()

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "晶片上是流水號 2003（L 側），不在本工站的配號紀錄中；保留清單寫不進磁碟，未燒錄") {
		t.Fatalf("last event = %+v", last)
	}
	if e.programs() != 0 || !bytes.Equal(e.disk(), before) {
		t.Errorf("stages = %q", e.runner.stages())
	}
}

// The same board coming back is reserved again with a save even though the
// ledger does not change: that save is the size check that keeps room for its
// adoptSucceed.
func TestIdentityReReserveAlwaysSaves(t *testing.T) {
	e := newIdentityEnv(t, false)
	l := serialReserve(t, serialWithStart(t, 1), "L", 2003)
	e.seed(l)
	e.chip.set(e.record(2003, "L"))
	var failing atomic.Bool
	failing.Store(true)
	failSerialRenames(t, &failing)

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "保留清單寫不進磁碟") || e.programs() != 0 {
		t.Fatalf("last event = %+v, stages = %q", last, e.runner.stages())
	}

	failing.Store(false)
	var saves atomic.Int32
	renameSerialLedger = func(temp, path string) error {
		saves.Add(1)
		return replaceSerialLedger(temp, path)
	}
	last, _ = e.flashDone("L")
	if !last.Success || saves.Load() != 2 {
		t.Fatalf("last event = %+v, saves = %d, want reserve and adoptSucceed", last, saves.Load())
	}
}

func TestIdentityFlashStep4Checks(t *testing.T) {
	t.Run("exhausted", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		limit := e.spec.serialMax()
		l, _ := serialFlash(t, serialWithStart(t, limit), "L")
		e.seed(l)
		before := e.disk()
		last, _ := e.flashDone("L")
		if last.Success || last.Message != fmt.Sprintf("流水號已用盡（上限 %d），無法為 L 側配發新的流水號，未燒錄", limit) {
			t.Fatalf("blank board = %+v", last)
		}
		if e.programs() != 0 || !bytes.Equal(e.disk(), before) {
			t.Error("flashed or wrote the ledger")
		}
		e.chip.set(e.record(limit, "L"))
		if last, _ := e.flashDone("L"); !last.Success || !strings.Contains(last.Message, "（重燒，不計數）") {
			t.Fatalf("reflash at the limit = %+v", last)
		}
	})
	t.Run("rework side done", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		l, _, err := serialWithStart(t, 1).startRework(50, serialTestLimit)
		if err != nil {
			t.Fatal(err)
		}
		l, _ = serialFlash(t, l, "L")
		e.seed(l)
		before := e.disk()
		last, _ := e.flashDone("L")
		if last.Success || last.Message != "重工進行中（舊號 50、新號 1），L 側已用新號燒錄成功，請燒另一側或取消重工；未燒錄" {
			t.Fatalf("blank board = %+v", last)
		}
		e.chip.set(e.record(1, "L"))
		e.runner.reads = []fakeRead{nil, func(context.Context, []string, io.Writer) error { return errors.New("exit status 1") }}
		if last, _ := e.flashDone("L"); last.Success || last.Message != "重工進行中（舊號 50、新號 1），L 側已用新號燒錄成功，請燒另一側或取消重工；未燒錄" {
			t.Fatalf("unreadable board = %+v", last)
		}
		if e.programs() != 0 || !bytes.Equal(e.disk(), before) {
			t.Error("flashed or wrote the ledger")
		}
		if last, _ := e.flashDone("L"); !last.Success || !strings.Contains(last.Message, "（重燒，不計數）") {
			t.Fatalf("reflash of the rework side = %+v", last)
		}
	})
}

func TestIdentityFlashReadsBeforeAnyWrite(t *testing.T) {
	for _, eraseAll := range []bool{false, true} {
		t.Run(fmt.Sprintf("eraseAll=%v", eraseAll), func(t *testing.T) {
			e := newIdentityEnv(t, eraseAll)
			e.seed(serialWithStart(t, 1021))
			last, events := e.flashDone("L")
			if !last.Success {
				t.Fatalf("last event = %+v", last)
			}
			if got := e.runner.stages(); !slices.Equal(got, []string{"list", "read", "list", "program", "read"}) {
				t.Errorf("stages = %q", got)
			}
			reads := e.runner.callsOf("read")
			program := e.runner.callsOf("program")[0]
			for _, call := range append(reads, program) {
				if argValue(call, "--serial-number") != eraseTestSerial {
					t.Errorf("call %q does not name the listed J-Link", call)
				}
			}
			for _, read := range reads {
				if argValue(read, "--address") != "0xFE000" || argValue(read, "--bytes") != "20" {
					t.Errorf("read = %q", read)
				}
			}
			wantOptions := rangesOptions
			if eraseAll {
				wantOptions = ctrlAPOptions
				if indexOfMessage(events, "整片抹除…") < 0 {
					t.Error("no erase line")
				}
			}
			if argValue(program, "--options") != wantOptions {
				t.Errorf("program = %q", program)
			}
		})
	}
}

var identityKnownExecSites = []string{
	"browser.go:startAppWindow",
	"main.go:execCommand",
	"main.go:installedJLinkVersion",
	"main.go:openBrowser",
	"main.go:prepareBundled",
	"main.go:testedJLinkVersion",
	"main.go:versionFromJLinkExe",
	"main.go:versionOutputLine",
	"nrfutil_install.go:nrfutilCommand",
	"proc_windows.go:killCommandTree",
}

// Every nrfutil call goes through app.run, so the fake runner sees all of
// them; a new exec site would bypass it and the tests would not notice.
func TestExecOnlyFromKnownFunctions(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "exec" && strings.HasPrefix(sel.Sel.Name, "Command") {
					found[name+":"+fn.Name.Name] = true
				}
				return true
			})
		}
	}
	var got []string
	for key := range found {
		got = append(got, key)
	}
	slices.Sort(got)
	if !slices.Equal(got, identityKnownExecSites) {
		t.Errorf("exec sites = %q, want %q", got, identityKnownExecSites)
	}
}

// The ran flag decides abort against unconfirmed, so it has to be set before
// the program command starts, not after it returns.
func TestProgramTraceMarksRunBeforeTheCommand(t *testing.T) {
	trace := &programTrace{}
	runner := &eraseRunner{}
	runner.onProgram = func() {
		if !trace.ran || trace.serial != eraseTestSerial {
			t.Errorf("during program: ran = %v, serial = %q", trace.ran, trace.serial)
		}
	}
	application := eraseApp(t, runner)
	if err := application.programTraced(context.Background(), io.Discard, "fw.hex", false, trace); err != nil {
		t.Fatal(err)
	}
	if runner.programN != 1 {
		t.Fatalf("programs = %d", runner.programN)
	}
}

const otherTestSerial = "000000000456"
const otherTestJLink = `{"type":"info","data":{"devices":[{"serialNumber":"` + otherTestSerial + `","traits":{"jlink":true}}]}}` + "\n"

func TestIdentityFlashRefusesAnotherJLink(t *testing.T) {
	t.Run("first attempt", func(t *testing.T) {
		e := newIdentityEnv(t, false)
		e.seed(serialWithStart(t, 1021))
		e.runner.lists = []string{eraseTestJLink, otherTestJLink}

		last, _ := e.flashDone("L")
		want := "燒錄失敗：J-Link 與燒錄前讀取時不同；請確認只接著一顆 J-Link 後重試（燒錄前讀取用 " + eraseTestSerial + "，現在是 " + otherTestSerial + "）；這一筆沒有開始寫入（流水號 1021 沒有使用）"
		if last.Success || last.Message != want {
			t.Fatalf("last event = %+v", last)
		}
		if !strings.Contains(e.log.String(), "燒錄結果："+want+"\n") {
			t.Errorf("run log = %q", e.log.String())
		}
		if e.programs() != 0 || len(e.runner.callsOf("read")) != 1 {
			t.Errorf("stages = %q", e.runner.stages())
		}
		if l := e.diskLedger(); len(l.Pending) != 0 {
			t.Errorf("ledger = %s", serialMustJSON(t, l))
		}
	})
	t.Run("retry", func(t *testing.T) {
		shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
		e := newIdentityEnv(t, false)
		e.seed(serialWithStart(t, 1021))
		e.runner.lists = []string{eraseTestJLink, eraseTestJLink, otherTestJLink}
		e.runner.programs = []programStep{{output: probeFailure + "\n", err: errFakeProgram}}

		last, _ := e.flashDone("L")
		changed := "J-Link 與燒錄前讀取時不同；請確認只接著一顆 J-Link 後重試（燒錄前讀取用 " + eraseTestSerial + "，現在是 " + otherTestSerial + "）"
		want := "燒錄失敗：" + changed + "；先前的嘗試已執行燒錄指令，目標可能已被寫入（流水號 1021 保留給 L 側）"
		if last.Success || last.Message != want {
			t.Fatalf("last event = %+v", last)
		}
		if !strings.Contains(e.log.String(), "燒錄結果："+want+"\n") {
			t.Errorf("run log = %q", e.log.String())
		}
		if p := e.diskLedger().Pending["L"]; p.Serial != 1021 || !p.Flashed || p.Reason != "燒錄未完成："+changed {
			t.Errorf("pending = %+v", p)
		}
		for _, call := range append(e.runner.callsOf("program"), e.runner.callsOf("read")...) {
			if argValue(call, "--serial-number") != eraseTestSerial {
				t.Errorf("call %q went to another J-Link", call)
			}
		}
		if e.programs() != 1 {
			t.Errorf("programs = %d", e.programs())
		}
	})
}

func TestIdentityAssignSerialMustMatchChip(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	before := e.disk()
	for _, kind := range []chipKind{kindPending, kindNextSame} {
		serial, refused := e.app.assignSerial(e.sp(), "L", chipDecision{kind: kind, serial: 1500})
		if refused == nil || serial != 0 || !strings.Contains(refused.message, "晶片上是流水號 1500（L 側），配號紀錄配出的卻是 1021，未燒錄") || refused.note != "流水號 1021 沒有使用" {
			t.Fatalf("kind %d: serial = %d, outcome = %+v", kind, serial, refused)
		}
		if len(e.diskLedger().Pending) != 0 || len(e.ledger().Pending) != 0 || !bytes.Equal(e.disk(), before) {
			t.Errorf("ledger = %s", e.disk())
		}
	}
	if serial, refused := e.app.assignSerial(e.sp(), "L", chipDecision{kind: kindBlank}); refused != nil || serial != 1021 {
		t.Fatalf("blank board = %d, %+v", serial, refused)
	}
}

func TestIdentityFlowLeavesPlainProjectsUnchanged(t *testing.T) {
	runner := &eraseRunner{}
	application := eraseApp(t, runner)
	state := t.TempDir()
	application.attachSerials(state, nil, io.Discard)
	if application.serials != nil {
		t.Fatal("serials attached without an identity project")
	}
	if _, err := os.Stat(filepath.Join(state, serialsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("serials dir: %v", err)
	}
	for _, id := range []string{"keep", "wipe"} {
		events := flashEvents(t, application, id)
		if last := events[len(events)-1]; !last.Success {
			t.Errorf("%s: last event = %+v", id, last)
		}
	}
	if got := runner.stages(); !slices.Equal(got, []string{"list", "program", "list", "program"}) {
		t.Errorf("stages = %q", got)
	}

	e := newIdentityEnv(t, false)
	recorder := httptest.NewRecorder()
	e.app.handleFlash(recorder, projectFlashRequest(t, "plain", "L", "fw.hex", ":00000001FF\n"))
	if events := decodeEvents(t, recorder.Body.Bytes()); recorder.Code != http.StatusOK || !events[len(events)-1].Success {
		t.Errorf("plain flash = %d %s", recorder.Code, recorder.Body.String())
	}
	if got := e.runner.stages(); !slices.Equal(got, []string{"list", "program"}) {
		t.Errorf("stages = %q", got)
	}
	recorder = httptest.NewRecorder()
	e.app.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var raw struct {
		Projects []map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Projects[1]["serials"]; ok {
		t.Errorf("plain project state = %s", recorder.Body.String())
	}
	if _, ok := raw.Projects[0]["serials"]; !ok {
		t.Errorf("identity project state = %s", recorder.Body.String())
	}
	if code, result, body := inspect(t, e.app.routes(), "plain", sideHex("SIDE=L")); code != http.StatusOK || result.Status != "disabled" || strings.Contains(body, "identity") {
		t.Errorf("plain inspect = %d %s", code, body)
	}
}

func TestIdentityInspectReportsSharedFile(t *testing.T) {
	e := newIdentityEnv(t, false)
	withRecord := hexRecord(0x00, 0x0000, []byte("SIDE=L")) + hexLinear(0x000F) + hexRecord(0x00, 0xE000, []byte{1, 2}) + hexEOF()
	for _, c := range []struct {
		firmware, status, message string
	}{
		{identityShared("L"), identityStatusShared, ""},
		{withRecord, identityStatusHasRecord, errIdentityNotSharedFile.Error()},
	} {
		recorder := httptest.NewRecorder()
		firmware := c.firmware
		e.app.handleInspect(recorder, inspectRequest(t, identityTestID, &firmware))
		var got inspectResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != http.StatusOK || got.IdentityStatus != c.status || got.IdentityMessage != c.message || got.Side != "L" {
			t.Errorf("inspect = %d %s", recorder.Code, recorder.Body.String())
		}
	}
	e.seed(serialWithStart(t, 1))
	code, _, body := e.flash("L", withRecord)
	if code != http.StatusBadRequest || !strings.Contains(body, errIdentityNotSharedFile.Error()) {
		t.Errorf("flash with a record = %d %s", code, body)
	}
}

func TestIdentityFlashPrecheckRejects(t *testing.T) {
	cases := []struct {
		name     string
		setup    func(e *identityEnv)
		side     string
		firmware string
		code     int
		want     string
	}{
		{"start unset", func(*identityEnv) {}, "L", identityShared("L"), http.StatusConflict, "尚未設定起始流水號，請先設定後再燒錄"},
		{"side mismatch", func(e *identityEnv) { e.seed(serialWithStart(t, 1)) }, "R", identityShared("L"), http.StatusBadRequest, "韌體內容判定為 L 側，與選擇的 R 側不符"},
		{"unusable ledger", func(e *identityEnv) {
			if err := os.WriteFile(e.path(), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			sp := e.sp()
			sp.mu.Lock()
			sp.loaded = false
			sp.mu.Unlock()
		}, "L", identityShared("L"), http.StatusConflict, "配號紀錄檔無法使用"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newIdentityEnv(t, false)
			c.setup(e)
			before := e.disk()
			code, _, body := e.flash(c.side, c.firmware)
			if code != c.code || !strings.Contains(body, c.want) {
				t.Fatalf("flash = %d %s", code, body)
			}
			if len(e.runner.stages()) != 0 || !bytes.Equal(e.disk(), before) {
				t.Errorf("stages = %q", e.runner.stages())
			}
		})
	}
}

func TestIdentityStateSummary(t *testing.T) {
	e := newIdentityEnv(t, false)
	l, _ := identityPendingFlashed(t, serialWithStart(t, 1021), "L", "讀回未完成")
	e.seed(l)
	got := e.app.currentSnapshot().Projects[0].Serials
	if got == nil || !got.Ready || *got.Start != 1021 || got.Limit != e.spec.serialMax() || *got.NextL != 1021 || *got.NextR != 1021 ||
		len(got.Pending) != 1 || got.Pending[0].Side != "L" || !got.Pending[0].Flashed || got.Pending[0].Reason != "讀回未完成" || got.Problem != "" || got.FileWarning != "" {
		data, _ := json.Marshal(got)
		t.Fatalf("summary = %s", data)
	}
	data, err := json.Marshal(e.app.currentSnapshot().Projects[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"serials":{"ready":true,"start":1021,"limit":16777215,"nextL":1021,"nextR":1021,"pending":[{"side":"L","serial":1021`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("state = %s, want %s", data, key)
		}
	}
}

func serialStartCall(t *testing.T, handler http.Handler, form url.Values, method string) (int, serialStartResponse, string) {
	t.Helper()
	return serialStartCallQuery(t, handler, form, method, "")
}

func serialStartCallQuery(t *testing.T, handler http.Handler, form url.Values, method, query string) (int, serialStartResponse, string) {
	t.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:17832/api/serial-start"+query, strings.NewReader(form.Encode()))
	request.Host = "127.0.0.1:17832"
	request.Header.Set("Origin", "http://127.0.0.1:17832")
	request.Header.Set(sessionTokenHeader, "token")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var response serialStartResponse
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
	}
	return recorder.Code, response, recorder.Body.String()
}

func startForm(start, token string) url.Values {
	form := url.Values{"project": {identityTestID}, "start": {start}}
	if token != "" {
		form.Set("confirm", token)
	}
	return form
}

func setStartConfirmed(t *testing.T, handler http.Handler, start string) (int, string) {
	t.Helper()
	code, response, body := serialStartCall(t, handler, startForm(start, ""), http.MethodPost)
	if code != http.StatusOK || response.Status != "confirm" {
		return code, body
	}
	code, _, body = serialStartCall(t, handler, startForm(start, response.Confirm.Token), http.MethodPost)
	return code, body
}

func TestSerialStartEndpoint(t *testing.T) {
	e := newIdentityEnv(t, false)
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")

	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:17832/api/serial-start", strings.NewReader("project=demo-earbud&start=1"))
	request.Host = "127.0.0.1:17832"
	request.Header.Set("Origin", "http://127.0.0.1:17832")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || e.disk() != nil {
		t.Fatalf("without the session token = %d", recorder.Code)
	}

	for _, c := range []struct {
		name   string
		form   url.Values
		method string
		code   int
		want   string
	}{
		{"method", startForm("1", ""), http.MethodGet, http.StatusMethodNotAllowed, "method not allowed"},
		{"unknown project", url.Values{"project": {"nope"}, "start": {"1"}}, http.MethodPost, http.StatusBadRequest, "未知的專案"},
		{"no identity", url.Values{"project": {"plain"}, "start": {"1"}}, http.MethodPost, http.StatusBadRequest, "此專案沒有裝置識別設定"},
		{"not a number", startForm("1e3", ""), http.MethodPost, http.StatusBadRequest, "起始流水號必須是 0 以上的整數"},
		{"negative", startForm("-1", ""), http.MethodPost, http.StatusBadRequest, "起始流水號必須是 0 以上的整數"},
		{"above the limit", startForm(strconv.FormatUint(e.spec.serialMax()+1, 10), "x"), http.MethodPost, http.StatusBadRequest, "起始流水號超出上限 16777215"},
		{"project twice", url.Values{"project": {identityTestID, identityTestID}, "start": {"1"}}, http.MethodPost, http.StatusBadRequest, "欄位 project 重複"},
		{"start twice", url.Values{"project": {identityTestID}, "start": {"1", "1"}}, http.MethodPost, http.StatusBadRequest, "欄位 start 重複"},
		{"confirm twice", url.Values{"project": {identityTestID}, "start": {"1"}, "confirm": {"a", "b"}}, http.MethodPost, http.StatusBadRequest, "欄位 confirm 重複"},
	} {
		code, _, body := serialStartCall(t, handler, c.form, c.method)
		if code != c.code || !strings.Contains(body, c.want) {
			t.Errorf("%s = %d %s", c.name, code, body)
		}
	}
	if e.disk() != nil {
		t.Fatal("a refused request wrote the ledger")
	}

	code, response, body := serialStartCall(t, handler, startForm("1021", ""), http.MethodPost)
	if code != http.StatusOK || response.Status != "done" || response.State == nil || *response.State.Projects[0].Serials.Start != 1021 || response.State.Busy {
		t.Fatalf("first start = %d %s", code, body)
	}
	if l := e.diskLedger(); *l.Start != 1021 {
		t.Fatalf("ledger = %s", serialMustJSON(t, l))
	}
	if e.app.currentSnapshot().Busy {
		t.Fatal("busy was not released")
	}

	gen, _ := e.app.beginFlash()
	code, _, body = serialStartCall(t, handler, startForm("5", "x"), http.MethodPost)
	e.app.clearBusy(gen)
	if code != http.StatusConflict || !strings.Contains(body, "燒錄進行中，無法設定起始流水號") {
		t.Errorf("while busy = %d %s", code, body)
	}

	l, _ := identityPendingFlashed(t, e.ledger(), "L", "讀回未完成")
	e.seed(l)
	before := e.disk()
	code, response, body = serialStartCall(t, handler, startForm("1000", ""), http.MethodPost)
	if code != http.StatusOK || response.Status != "confirm" || response.Confirm == nil || response.Confirm.Start != 1000 || response.Confirm.Token == "" ||
		!slices.Equal(response.Confirm.Pending, []serialStartPending{{Side: "L", Serial: 1021, Flashed: true, MayReissue: true}}) || response.Confirm.Skip != nil {
		t.Fatalf("pending without confirm = %d %s", code, body)
	}
	if !bytes.Equal(e.disk(), before) {
		t.Fatal("an unconfirmed change wrote the ledger")
	}
	token := response.Confirm.Token
	for _, wrong := range []string{"1", "x", strings.ToUpper(token)} {
		if code, response, body = serialStartCall(t, handler, startForm("1000", wrong), http.MethodPost); code != http.StatusOK || response.Status != "confirm" || !bytes.Equal(e.disk(), before) {
			t.Fatalf("confirm %q = %d %s", wrong, code, body)
		}
	}
	if code, response, body = serialStartCallQuery(t, handler, startForm("1000", ""), http.MethodPost, "?confirm="+token); code != http.StatusOK || response.Status != "confirm" || !bytes.Equal(e.disk(), before) {
		t.Fatalf("confirm in the query = %d %s", code, body)
	}
	if code, response, body = serialStartCall(t, handler, startForm("1021", ""), http.MethodPost); code != http.StatusOK || response.Status != "done" || e.diskLedger().Pending["L"].Serial != 1021 {
		t.Fatalf("same start = %d %s", code, body)
	}
	if code, response, body = serialStartCall(t, handler, startForm("999", token), http.MethodPost); code != http.StatusOK || response.Status != "confirm" {
		t.Fatalf("a token for another start = %d %s", code, body)
	}
	if code, response, body = serialStartCall(t, handler, startForm("1000", token), http.MethodPost); code != http.StatusOK || response.Status != "done" || len(e.diskLedger().Pending) != 0 {
		t.Fatalf("confirmed = %d %s", code, body)
	}

	e.seed(serialPairs(t, serialWithStart(t, 1), 3))
	code, response, body = serialStartCall(t, handler, startForm("2", ""), http.MethodPost)
	if code != http.StatusOK || response.Status != "confirm" || response.Confirm.Pending != nil || *response.Confirm.Skip != (serialSkip{Count: 2, First: 2, Last: 3}) {
		t.Fatalf("skip without confirm = %d %s", code, body)
	}
	if code, response, body = serialStartCall(t, handler, startForm("2", response.Confirm.Token), http.MethodPost); code != http.StatusOK || response.Status != "done" || serialNext(t, e.diskLedger(), "L") != 4 {
		t.Fatalf("skip confirmed = %d %s", code, body)
	}
	if code, response, body = serialStartCall(t, handler, startForm("10", ""), http.MethodPost); code != http.StatusOK || response.Status != "done" {
		t.Fatalf("raise past every used serial = %d %s", code, body)
	}

	l, _, err := e.ledger().startRework(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	e.seed(l)
	if code, _, body = serialStartCall(t, handler, startForm("20", "x"), http.MethodPost); code != http.StatusConflict || !strings.Contains(body, "重工進行中，不能變更起始流水號") {
		t.Errorf("during rework = %d %s", code, body)
	}

	if err := os.WriteFile(e.path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := e.sp()
	sp.mu.Lock()
	sp.loaded = false
	sp.mu.Unlock()
	if code, _, body = serialStartCall(t, handler, startForm("20", "x"), http.MethodPost); code != http.StatusConflict || !strings.Contains(body, "配號紀錄檔無法使用") {
		t.Errorf("unusable ledger = %d %s", code, body)
	}
}

func TestSerialStartSkipCountsCancelledReworkSource(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialCancelRework(t, serialPairs(t, serialWithStart(t, 1), 3), 7, 4, "L"))
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	for _, c := range []struct {
		start string
		want  serialSkip
	}{
		{"5", serialSkip{Count: 1, First: 7, Last: 7}},
		{"7", serialSkip{Count: 1, First: 7, Last: 7}},
		{"2", serialSkip{Count: 4, First: 2, Last: 7}},
	} {
		code, response, body := serialStartCall(t, handler, startForm(c.start, ""), http.MethodPost)
		if code != http.StatusOK || response.Status != "confirm" || response.Confirm.Skip == nil || *response.Confirm.Skip != c.want {
			t.Fatalf("start %s = %d %s, want skip %+v", c.start, code, body, c.want)
		}
	}
	if code, body := setStartConfirmed(t, handler, "5"); code != http.StatusOK || !strings.Contains(body, `"status":"done"`) {
		t.Fatalf("start 5 confirmed = %d %s", code, body)
	}
	if l := e.diskLedger(); *l.Start != 5 || serialNext(t, l, "L") != 5 {
		t.Fatalf("ledger = %s", serialMustJSON(t, l))
	}
	if code, response, body := serialStartCall(t, handler, startForm("8", ""), http.MethodPost); code != http.StatusOK || response.Status != "done" {
		t.Fatalf("start past the skipped serial = %d %s", code, body)
	}
}

func TestSerialStartKeepsHold(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialReserve(t, serialWithStart(t, 1), "L", 2003))
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	if code, body := setStartConfirmed(t, handler, "5"); code != http.StatusOK || !strings.Contains(body, `"status":"done"`) {
		t.Fatalf("set start = %d %s", code, body)
	}
	if l := e.diskLedger(); !l.heldOn(2003, "L") {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}
}

// The token binds the confirmation to the facts the operator saw: a pending
// entry flashed after the question was asked is not cleared by the answer.
func TestSerialStartConfirmBindsFacts(t *testing.T) {
	e := newIdentityEnv(t, false)
	l, _ := identityPendingFlashed(t, serialWithStart(t, 1021), "L", "讀回未完成")
	e.seed(l)
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	code, asked, body := serialStartCall(t, handler, startForm("1000", ""), http.MethodPost)
	if code != http.StatusOK || asked.Status != "confirm" {
		t.Fatalf("question = %d %s", code, body)
	}

	l, _ = identityPendingFlashed(t, e.ledger(), "R", "燒錄未完成：中途")
	e.seed(l)
	before := e.disk()
	code, again, body := serialStartCall(t, handler, startForm("1000", asked.Confirm.Token), http.MethodPost)
	if code != http.StatusOK || again.Status != "confirm" || again.Confirm.Token == asked.Confirm.Token || len(again.Confirm.Pending) != 2 || !again.Confirm.Pending[1].Flashed {
		t.Fatalf("stale answer = %d %s", code, body)
	}
	if !bytes.Equal(e.disk(), before) || e.diskLedger().Pending["R"].Serial != 1021 {
		t.Fatal("a stale answer changed the ledger")
	}

	l, serial := serialBegin(t, serialWithStart(t, 1021), "L")
	e.seed(serialMarkFlashed(t, l, "L", serial))
	code, marked, body := serialStartCall(t, handler, startForm("1000", ""), http.MethodPost)
	if code != http.StatusOK || marked.Status != "confirm" || !marked.Confirm.Pending[0].Flashed {
		t.Fatalf("pending marked before its program step = %d %s", code, body)
	}
	if s := e.app.currentSnapshot().Projects[0].Serials; !s.Pending[0].Flashed {
		t.Errorf("state pending = %+v, want flashed as in the question", s.Pending[0])
	}
}

// Once a serial's program step has run in any attempt it is never aborted,
// even after an unconfirmed that could not be saved was rolled back and the
// next attempt's begin could not be saved either: the board may carry it.
func TestIdentityNeverAbortsAFlashedSerial(t *testing.T) {
	shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	var failing atomic.Bool
	failSerialRenames(t, &failing)
	e.runner.lists = []string{eraseTestJLink, eraseTestJLink, eraseTestJLink, eraseTestJLink, zeroDevices}
	e.runner.programs = []programStep{{err: errFakeProgram}}
	e.runner.onProgram = func() { failing.Store(true) }

	if last, _ := e.flashDone("L"); last.Success || !strings.Contains(last.Message, "配號紀錄寫不進磁碟") {
		t.Fatalf("first attempt = %+v", last)
	}
	if p := e.ledger().Pending["L"]; p.Serial != 1021 || !p.Flashed || p.Reason != serialStartedReason {
		t.Fatalf("after the failed unconfirmed the memory holds %+v, want the begin marked flashed", p)
	}
	e.runner.onProgram = nil

	if last, _ := e.flashDone("L"); last.Success || !strings.Contains(last.Message, "配號紀錄寫不進磁碟，未燒錄") {
		t.Fatalf("second attempt = %+v", last)
	}

	failing.Store(false)
	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "找不到 J-Link") || !strings.Contains(last.Message, "流水號 1021 保留給 L 側") {
		t.Fatalf("third attempt = %+v", last)
	}
	if p, ok := e.diskLedger().Pending["L"]; !ok || p.Serial != 1021 || !p.Flashed {
		t.Errorf("pending on disk = %+v, %v; want kept and unconfirmed", p, ok)
	}
	if e.programs() != 1 {
		t.Errorf("programs = %d", e.programs())
	}
}

// A pending entry whose program step had started before a restart survives a
// failure before the program step (abort returns nil but keeps it) and
// leaves only through a success on the same side.
func TestIdentityRestartPendingLeavesOnlyBySuccess(t *testing.T) {
	shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
	e := newIdentityEnv(t, false)
	l, serial := serialBegin(t, serialWithStart(t, 1021), "L")
	e.seed(serialMarkFlashed(t, l, "L", serial))
	e.runner.lists = []string{eraseTestJLink, zeroDevices}

	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "流水號 1021 保留給 L 側") {
		t.Fatalf("last event = %+v", last)
	}
	if p, ok := e.diskLedger().Pending["L"]; !ok || p.Serial != 1021 || !p.Flashed {
		t.Fatalf("pending = %+v, %v", p, ok)
	}

	e.runner.lists = nil
	last, _ = e.flashDone("R")
	if !last.Success || e.diskLedger().Pending["L"].Serial != 1021 {
		t.Fatalf("R success = %+v, ledger = %s", last, serialMustJSON(t, e.diskLedger()))
	}
	e.chip.set(bytes.Repeat([]byte{0xFF}, len(e.spec.template)))
	last, _ = e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 1021" || len(e.diskLedger().Pending) != 0 {
		t.Fatalf("L success = %+v", last)
	}
}

// A collected lock file would release the directory lock silently.
// The test keeps only the app, as main does; nothing here refers to the store.
func TestIdentitySerialStoreStaysReachable(t *testing.T) {
	state := t.TempDir()
	application := newApp("nrfutil", (&eraseRunner{}).run, true, "ready")
	application.setProjects([]project{{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: mustDemoSpec(t)}}, nil)
	application.attachSerials(state, nil, io.Discard)
	for range 5 {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	store, err := openSerialStore(filepath.Join(state, serialsDirName))
	if err == nil {
		_ = store.close()
	}
	if !errors.Is(err, errSerialLockHeld) {
		t.Fatalf("second open after GC = %v, want errSerialLockHeld", err)
	}
	if application.serials != nil && application.serials.store != nil {
		_ = application.serials.store.close()
	}
}

func TestIdentityLockHeldBlocksIdentityProjects(t *testing.T) {
	state := t.TempDir()
	holder := openTestSerialStore(t, filepath.Join(state, serialsDirName))
	e := newIdentityEnv(t, false)
	var out strings.Builder
	application := newApp("nrfutil", e.runner.run, true, "ready")
	application.setProjects([]project{{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: e.spec}}, nil)
	application.attachSerials(state, nil, &out)
	if !strings.Contains(out.String(), "正由另一個 nrf-factory 使用") {
		t.Errorf("console = %q", out.String())
	}
	if s := application.currentSnapshot().Projects[0].Serials; s == nil || !strings.Contains(s.Problem, "正由另一個 nrf-factory 使用") || s.Ready {
		t.Errorf("summary = %+v", s)
	}
	handler := serverHandler(application, "127.0.0.1:17832", "token")
	if code, _, body := serialStartCall(t, handler, startForm("1", "x"), http.MethodPost); code != http.StatusConflict || !strings.Contains(body, "正由另一個 nrf-factory 使用") {
		t.Errorf("set start = %d %s", code, body)
	}
	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, projectFlashRequest(t, identityTestID, "L", "shared.hex", identityShared("L")))
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "正由另一個 nrf-factory 使用") || len(e.runner.stages()) != 0 {
		t.Errorf("flash = %d %s", recorder.Code, recorder.Body.String())
	}
	if _, err := os.Stat(filepath.Join(state, serialsDirName, identityTestID+serialLedgerExt)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ledger file: %v", err)
	}
	runtime.KeepAlive(holder)
}

// Moving the ledger away and entering the old start again reissues serials,
// so the message must not suggest deleting or moving the file.
func TestIdentityLoadFailureMessage(t *testing.T) {
	e := newIdentityEnv(t, false)
	if err := os.WriteFile(e.path(), []byte(`{"schema":9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := e.sp()
	sp.mu.Lock()
	sp.loaded = false
	message := sp.ensureLoadedLocked()
	sp.mu.Unlock()
	if !strings.Contains(message, e.path()) || !strings.Contains(message, "請聯絡工程人員") {
		t.Errorf("message = %q", message)
	}
	for _, word := range []string{"刪", "移走", "移除", "搬"} {
		if strings.Contains(message, word) {
			t.Errorf("message %q contains %q", message, word)
		}
	}
	if got := e.app.currentSnapshot().Projects[0].Serials.Problem; got != message {
		t.Errorf("state problem = %q", got)
	}
}

func TestIdentitySerialLimitFixed(t *testing.T) {
	e := newIdentityEnv(t, false)
	limit := e.spec.serialMax()
	if got := e.sp().limit; got != limit {
		t.Fatalf("project limit = %d, want %d", got, limit)
	}
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	if code, _, body := serialStartCall(t, handler, startForm(strconv.FormatUint(limit+1, 10), "x"), http.MethodPost); code != http.StatusBadRequest {
		t.Fatalf("start above the limit = %d %s", code, body)
	}
	if code, _, body := serialStartCall(t, handler, startForm(strconv.FormatUint(limit, 10), "x"), http.MethodPost); code != http.StatusOK {
		t.Fatalf("start at the limit = %d %s", code, body)
	}
	if last, _ := e.flashDone("L"); !last.Success || last.Message != fmt.Sprintf("L 側燒錄成功，流水號 %d", limit) {
		t.Fatalf("flash at the limit = %+v", last)
	}
	e.chip.set(bytes.Repeat([]byte{0xFF}, len(e.spec.template)))
	if last, _ := e.flashDone("L"); last.Success || !strings.Contains(last.Message, "流水號已用盡") {
		t.Fatalf("flash past the limit = %+v", last)
	}
	if s := e.app.currentSnapshot().Projects[0].Serials; s.Limit != limit {
		t.Errorf("summary limit = %d", s.Limit)
	}
}

// On Windows a ledger path past MAX_PATH would make every save fail, so the
// project is refused up front with the reason.
func TestSerialPathProblem(t *testing.T) {
	short := `C:\Users\op\AppData\Local\nrf-factory\serials`
	if got := serialPathProblem("windows", short, identityTestID); got != "" {
		t.Errorf("short path = %q", got)
	}
	fits := strings.Repeat("a", windowsMaxPath-len(`\.`+identityTestID+".json.4294967295.tmp"))
	if got := serialPathProblem("windows", fits, identityTestID); got != "" {
		t.Errorf("path at the limit = %q", got)
	}
	if got := serialPathProblem("windows", fits+"a", identityTestID); !strings.Contains(got, "配號紀錄檔的路徑過長（存檔時最長 260 個字元，Windows 上限 259）") {
		t.Errorf("path one past the limit = %q", got)
	}
	room := len(fits)
	if got := serialPathProblem("windows", strings.Repeat("\U00020000", room/2+1), identityTestID); got == "" {
		t.Error("a path over the limit in UTF-16 units but under it in runes passed")
	}
	if got := serialPathProblem("windows", strings.Repeat("字", room), identityTestID); got != "" {
		t.Errorf("a path at the limit in UTF-16 units but over it in bytes = %q", got)
	}
	if got := serialPathProblem("darwin", fits+"a", identityTestID); got != "" {
		t.Errorf("non-Windows = %q", got)
	}

	serialPathOS = "windows"
	t.Cleanup(func() { serialPathOS = runtime.GOOS })
	state := filepath.Join(t.TempDir(), strings.Repeat("d", 230))
	e := newIdentityEnv(t, false)
	application := newApp("nrfutil", e.runner.run, true, "ready")
	application.setProjects([]project{{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: e.spec}}, nil)
	application.attachSerials(state, nil, io.Discard)
	t.Cleanup(func() {
		if application.serials != nil && application.serials.store != nil {
			_ = application.serials.store.close()
		}
	})
	if s := application.currentSnapshot().Projects[0].Serials; s == nil || !strings.Contains(s.Problem, "配號紀錄檔的路徑過長") {
		t.Fatalf("summary = %+v", s)
	}
	if _, err := os.Stat(state); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("state dir with every path too long: %v", err)
	}
	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, projectFlashRequest(t, identityTestID, "L", "shared.hex", identityShared("L")))
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "配號紀錄檔的路徑過長") {
		t.Errorf("flash = %d %s", recorder.Code, recorder.Body.String())
	}
	handler := serverHandler(application, "127.0.0.1:17832", "token")
	if code, _, body := serialStartCall(t, handler, startForm("1", "x"), http.MethodPost); code != http.StatusConflict || !strings.Contains(body, "配號紀錄檔的路徑過長") {
		t.Errorf("set start = %d %s", code, body)
	}
	if _, err := os.Stat(state); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("state dir after the refusals: %v", err)
	}

	longID := strings.Repeat("p", 40)
	base := t.TempDir()
	pad := 210 - len(base) - len("/"+serialsDirName) - 1
	if pad < 1 {
		t.Skipf("temp dir %s is too long for the mixed case", base)
	}
	mixed := filepath.Join(base, strings.Repeat("m", pad))
	both := newApp("nrfutil", e.runner.run, true, "ready")
	both.setProjects([]project{
		{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: e.spec},
		{id: longID, name: "長名稱", side: []sideRule{textRule}, identity: e.spec},
	}, nil)
	both.attachSerials(mixed, nil, io.Discard)
	t.Cleanup(func() {
		if both.serials != nil && both.serials.store != nil {
			_ = both.serials.store.close()
		}
	})
	projects := both.currentSnapshot().Projects
	if s := projects[0].Serials; s == nil || s.Problem != "" {
		t.Errorf("short id = %+v", s)
	}
	if s := projects[1].Serials; s == nil || !strings.Contains(s.Problem, "配號紀錄檔的路徑過長") {
		t.Errorf("long id = %+v", s)
	}
	recorder = httptest.NewRecorder()
	both.handleFlash(recorder, projectFlashRequest(t, longID, "L", "shared.hex", identityShared("L")))
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "配號紀錄檔的路徑過長") {
		t.Errorf("long id flash = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestIdentitySerialEventsSerialized(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1))
	sp := e.sp()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i >= 2 {
				for range 20 {
					_ = e.app.currentSnapshot()
					_, _ = sp.current()
				}
				return
			}
			side := []string{"L", "R"}[i]
			for range 20 {
				var serial uint64
				if _, err := sp.apply(true, func(l serialLedger) (serialLedger, error) {
					out, n, err := l.begin(side, sp.limit, "x", serialTestNow)
					serial = n
					return out, err
				}); err != nil {
					t.Error(err)
					return
				}
				if _, err := sp.apply(false, func(l serialLedger) (serialLedger, error) { return l.succeed(side, serial, serialTestNow) }); err != nil {
					t.Error(err)
					return
				}
				_ = e.app.currentSnapshot()
			}
		}()
	}
	wg.Wait()
	l := e.ledger()
	if serialMustJSON(t, l) != serialMustJSON(t, e.diskLedger()) || serialNext(t, l, "L") != 21 || serialNext(t, l, "R") != 21 || len(l.Pending) != 0 {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}

	var failing atomic.Bool
	failing.Store(true)
	failSerialRenames(t, &failing)
	before := serialMustJSON(t, e.ledger())
	if _, err := sp.apply(true, func(l serialLedger) (serialLedger, error) {
		out, _, err := l.begin("L", sp.limit, "x", serialTestNow)
		return out, err
	}); err == nil {
		t.Fatal("save did not fail")
	}
	if got := serialMustJSON(t, e.ledger()); got != before {
		t.Errorf("memory after a failed save = %s, want %s", got, before)
	}
}

// identityNearLimitLedger writes the canonical encoding directly: building a
// ledger of this size through events and re-encoding it takes most of a race
// run.
func identityNearLimitLedger(t *testing.T, size int) []byte {
	t.Helper()
	l, _ := identityPendingFlashed(t, serialWithStart(t, 1), "R", "讀回未完成")
	stamp := serialTime(serialTestNow)
	l.Done = map[uint64]serialDone{1000000: {L: &stamp}}
	data, err := encodeSerialLedger(l)
	if err != nil {
		t.Fatal(err)
	}
	entry := func(n int) string {
		b, err := json.Marshal(map[string]serialDone{strconv.Itoa(n): {L: &stamp}})
		if err != nil {
			t.Fatal(err)
		}
		return string(b[1 : len(b)-1])
	}
	one := entry(1000000)
	value := strings.TrimPrefix(one, `"1000000"`)
	at := bytes.Index(data, []byte(one))
	count := 1 + (size-len(data)+len(one))/(len(one)+1)
	out := make([]byte, 0, len(data)+count*(len(one)+1))
	out = append(out, data[:at]...)
	for i := range count {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, '"')
		out = strconv.AppendInt(out, int64(1000000+i), 10)
		out = append(out, '"')
		out = append(out, value...)
	}
	out = append(out, data[at+len(one):]...)
	if len(out) < size || len(out) > maxSerialLedgerBytes {
		t.Fatalf("ledger takes %d bytes, want %d to %d", len(out), size, maxSerialLedgerBytes)
	}
	return out
}

// Once an unconfirmed has grown the ledger past the room a begin needs, the
// same side's retry is refused before any flash and nothing is lost; the
// near-limit hint must already be showing by then.
func TestIdentityNearLimitRefusesRetryAfterHint(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a ledger near 16 MiB; skipped with -short")
	}
	e := newIdentityEnv(t, false)
	if err := os.WriteFile(e.path(), identityNearLimitLedger(t, maxSerialLedgerBytes-serialLedgerReserve+1024), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := e.sp()
	sp.mu.Lock()
	sp.loaded = false
	sp.mu.Unlock()
	if _, problem := sp.current(); problem != "" {
		t.Fatal(problem)
	}
	if s := e.app.currentSnapshot().Projects[0].Serials; !strings.Contains(s.FileWarning, "配號紀錄檔接近大小上限") {
		t.Fatalf("summary = %+v", s)
	}
	before := e.disk()

	last, _ := e.flashDone("R")
	if last.Success || !strings.Contains(last.Message, "配號紀錄檔已接近大小上限，無法再記下新的一筆，未燒錄") {
		t.Fatalf("retry = %+v", last)
	}
	if e.programs() != 0 || !bytes.Equal(e.disk(), before) {
		t.Error("flashed or changed the ledger")
	}
}

func TestClassifyChip(t *testing.T) {
	spec := mustDemoSpec(t)
	limit := spec.serialMax()
	record := func(serial uint64, side string) []byte {
		_, r, err := spec.buildRecord(serial, side)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	rework := func(l serialLedger, old uint64) serialLedger {
		l, _, err := l.startRework(old, serialTestLimit)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	base := serialWithStart(t, 1)
	otherPending, _ := serialBegin(t, base, "R")
	doneL, _ := serialFlash(t, base, "L")
	doneLPendingR, _ := serialBegin(t, doneL, "R")
	wide := identityWideSerialSpec(t, 8, serialEncodingUintBE)
	_, overLimit, err := wide.buildRecord(wide.serialMax(), "L")
	if err != nil {
		t.Fatal(err)
	}
	putIdentityUint(overLimit[1:9], wide.serialMax()+1, false)
	c := wide.checksum
	putIdentityUint(overLimit[c.offset:c.offset+c.length], uint64(c.crc.compute(overLimit[c.coverOffset:c.coverOffset+c.coverLength])), c.little)

	cases := []struct {
		name    string
		spec    *identitySpec
		ledger  serialLedger
		chip    []byte
		kind    chipKind
		serial  uint64
		blocked string
	}{
		{"serial above the limit", wide, base, overLimit, 0, 0, "板子上的裝置識別紀錄無法判定側別或流水號，未燒錄"},
		{"step 1 rework old", spec, rework(base, 50), record(50, "L"), kindReworkBoard, 50, ""},
		{"step 1 before the reserve that would refuse it", spec, rework(doneL, 1), record(1, "L"), kindReworkBoard, 1, ""},
		{"step 3 linked void", spec, identityReworkLinkedLedger(t), record(1, "L"), kindReworkBoard, 1, ""},
		{"step 4 another board", spec, rework(base, 50), record(7, "L"), 0, 0, "重工進行中（舊號 50、新號 1），這片板子上是流水號 7，請放上重工的板子，或先取消重工"},
		{"step 7 before step 8", spec, doneLPendingR, record(1, "L"), kindReflash, 1, ""},
		{"step 8 next", spec, otherPending, record(1, "L"), kindNextSame, 1, ""},
		{"step 9", spec, otherPending, record(9, "L"), kindAdopt, 9, ""},
		{"step 9 held on this side", spec, serialReserve(t, base, "L", 9), record(9, "L"), kindAdopt, 9, ""},
		{"step 9 held on the other side", spec, serialReserve(t, base, "R", 9), record(9, "L"), kindAdopt, 9, ""},
	}
	for _, tc := range cases {
		d := classifyChip(tc.spec, tc.ledger, "L", limit, tc.chip, nil)
		if d.blocked != tc.blocked || (tc.blocked == "" && (d.kind != tc.kind || d.serial != tc.serial)) {
			t.Errorf("%s: got %+v", tc.name, d)
		}
	}
	if d := classifyChip(spec, base, "L", limit, nil, errChipUnreadable); !d.assigns() || d.kind != kindUnreadable {
		t.Errorf("unreadable: %+v", d)
	}
}

func TestReworkLinked(t *testing.T) {
	l := identityReworkLinkedLedger(t)
	if !l.reworkLinked(1) {
		t.Error("the cancelled rework's new serial is not linked to the old one")
	}
	if l.reworkLinked(2) || l.reworkLinked(3) {
		t.Error("a serial that is not void is linked")
	}
	again, err := l.cancelRework(serialTestNow)
	if err != nil {
		t.Fatal(err)
	}
	again, _, err = again.startRework(1, serialTestLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !again.reworkLinked(50) {
		t.Error("starting from the new serial does not reach the old one")
	}
}

// Three pairs done, then a rework of 2 that got serial 4 whose L flash ran
// without a confirmed result, then cancelled: 4 is void, 2 is still in use.
func identityCancelledNewLedger(t *testing.T) serialLedger {
	t.Helper()
	l, serial, err := serialPairs(t, serialWithStart(t, 1), 3).startRework(2, serialTestLimit)
	if err != nil || serial != 4 {
		t.Fatalf("startRework(2) = %d, %v; want 4", serial, err)
	}
	l, _ = serialBegin(t, l, "L")
	if l, err = l.unconfirmed("L", 4, "flash failed"); err != nil {
		t.Fatal(err)
	}
	if l, err = l.cancelRework(serialTestNow); err != nil {
		t.Fatal(err)
	}
	if !l.voided(4) || l.voided(2) {
		t.Fatalf("ledger = %s", serialMustJSON(t, l))
	}
	return serialRoundTrip(t, l)
}

// A rework of 2 to 4 done on R and cancelled with L pending, so 2 and 4 are
// void; with reworkAgain, 4 is then reworked to 5, done on R and cancelled.
func identityCancelledAfterOneSide(t *testing.T, reworkAgain bool) serialLedger {
	t.Helper()
	cancelAfterR := func(l serialLedger, old, want uint64) serialLedger {
		t.Helper()
		l, serial, err := l.startRework(old, serialTestLimit)
		if err != nil || serial != want {
			t.Fatalf("startRework(%d) = %d, %v; want %d", old, serial, err, want)
		}
		l, _ = serialFlash(t, l, "R")
		l, _ = serialBegin(t, l, "L")
		if l, err = l.cancelRework(serialTestNow); err != nil {
			t.Fatal(err)
		}
		return serialRoundTrip(t, l)
	}
	l := cancelAfterR(serialPairs(t, serialWithStart(t, 1), 3), 2, 4)
	if reworkAgain {
		l = cancelAfterR(l, 4, 5)
	}
	return l
}

func TestReworkLinkedThroughSourceOld(t *testing.T) {
	l, serial, err := identityCancelledNewLedger(t).startRework(2, serialTestLimit)
	if err != nil || serial != 5 {
		t.Fatalf("startRework(2) = %d, %v; want 5", serial, err)
	}
	if !l.reworkLinked(4) {
		t.Error("the cancelled new serial 4 is not linked to the rework of its source old 2")
	}

	// 11 was renumbered 12 on both sides, then a rework of 12 to 13 was
	// cancelled after an unconfirmed L flash. A rework of 11 must not reach 13
	// through the live 12.
	if l, _, err = serialPairs(t, serialWithStart(t, 1), 11).startRework(11, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	l, _ = serialFlash(t, l, "L")
	l, _ = serialFlash(t, l, "R")
	if l, _, err = l.startRework(12, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	l, _ = serialBegin(t, l, "L")
	if l, err = l.cancelRework(serialTestNow); err != nil {
		t.Fatal(err)
	}
	if l, _, err = l.startRework(11, serialTestLimit); err != nil {
		t.Fatal(err)
	}
	if v := l.Void[13]; v.From == nil || *v.From != 12 || l.voided(12) || l.Rework.Old != 11 {
		t.Fatalf("ledger = %s", serialMustJSON(t, l))
	}
	if l.reworkLinked(12) || l.reworkLinked(13) {
		t.Error("a rework of 11 reached past the live serial 12")
	}
}

// restart stands for a process killed at the moment atKill was copied: the
// ledger file goes back to that copy and a new app opens the same state
// directory, with the board as the killed run's nrfutil left it.
func (e *identityEnv) restart(atKill []byte) *identityEnv {
	e.t.Helper()
	if err := e.app.serials.store.close(); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.path(), atKill, 0o600); err != nil {
		e.t.Fatal(err)
	}
	next := newIdentityEnvIn(e.t, false, e.state)
	next.chip.set(e.chip.bytes())
	return next
}

func (e *identityEnv) statePending() []serialPendingView {
	e.t.Helper()
	recorder := httptest.NewRecorder()
	e.app.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		e.t.Fatal(err)
	}
	for _, p := range state.Projects {
		if p.ID == identityTestID && p.Serials != nil {
			return p.Serials.Pending
		}
	}
	e.t.Fatalf("state has no serials for %s: %s", identityTestID, recorder.Body.String())
	return nil
}

// killedDuringProgram flashes side and copies the ledger file while the
// program step runs, then restarts from that copy.
func killedDuringProgram(e *identityEnv, side string) *identityEnv {
	e.t.Helper()
	var atKill []byte
	e.runner.onProgram = func() { atKill = e.disk() }
	e.flashDone(side)
	if atKill == nil {
		e.t.Fatal("program step never ran")
	}
	return e.restart(atKill)
}

func TestIdentityKilledDuringProgramStaysFlashed(t *testing.T) {
	first := newIdentityEnv(t, false)
	first.seed(serialWithStart(t, 1021))
	e := killedDuringProgram(first, "L")
	h := e.handler()

	if got := e.statePending(); len(got) != 1 || got[0].Serial != 1021 || !got[0].Flashed || got[0].Reason != serialStartedReason {
		t.Errorf("state pending = %+v, want L 1021 flashed with the started reason", got)
	}
	if asked := askAbandon(t, h, "L"); asked.Serial != 1021 || !asked.Flashed {
		t.Errorf("abandon question = %+v, want 1021 flashed", asked)
	}
	code, asked, body := serialStartCall(t, h, startForm("1000", ""), http.MethodPost)
	if code != http.StatusOK || asked.Status != "confirm" ||
		!slices.Equal(asked.Confirm.Pending, []serialStartPending{{Side: "L", Serial: 1021, Flashed: true, MayReissue: true}}) {
		t.Errorf("start question = %d %s", code, body)
	}

	shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
	e.runner.lists = []string{eraseTestJLink, zeroDevices}
	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "找不到 J-Link") || !strings.HasSuffix(last.Message, "（流水號 1021 保留給 L 側）") {
		t.Errorf("retry failing before the program step = %+v", last)
	}
	if p, ok := e.diskLedger().Pending["L"]; !ok || p.Serial != 1021 || !p.Flashed {
		t.Errorf("pending after the retry = %+v, %v; want 1021 kept and flashed", p, ok)
	}
	if e.programs() != 0 {
		t.Errorf("programs = %d", e.programs())
	}
}

func TestIdentityKilledDuringReworkProgramStaysFlashed(t *testing.T) {
	first, h := reworkEnv(t)
	startReworkConfirmed(t, h, 2)
	first.chip.set(first.record(2, "L"))
	e := killedDuringProgram(first, "L")

	asked := askReworkCancel(t, e.handler())
	if asked.New != 4 || !slices.Equal(asked.Pending, []serialActionPending{{Side: "L", Flashed: true}}) || !asked.VoidsNew {
		t.Errorf("rework cancel question = %+v, want L of 4 flashed", asked)
	}
}

func countSerialSaves(t *testing.T, fail int32) *atomic.Int32 {
	t.Helper()
	var saves atomic.Int32
	renameSerialLedger = func(temp, path string) error {
		if saves.Add(1) == fail {
			return errors.New("interrupted")
		}
		return replaceSerialLedger(temp, path)
	}
	t.Cleanup(func() { renameSerialLedger = replaceSerialLedger })
	return &saves
}

func TestIdentityMarkSaveFailureStopsBeforeProgram(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	saves := countSerialSaves(t, 2)

	last, _ := e.flashDone("L")
	if last.Success || !strings.HasPrefix(last.Message, "配號紀錄寫不進磁碟，未燒錄：") || !strings.HasSuffix(last.Message, "（流水號 1021 沒有使用）") {
		t.Fatalf("last event = %+v", last)
	}
	if e.programs() != 0 || saves.Load() != 3 {
		t.Errorf("programs = %d, saves = %d; want 0 and begin, mark, abort", e.programs(), saves.Load())
	}
	if l := e.diskLedger(); len(l.Pending) != 0 || serialNext(t, l, "L") != 1021 {
		t.Errorf("ledger = %s", serialMustJSON(t, l))
	}
}

func TestIdentityCloseDuringMarkSaveStopsBeforeProgram(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	var saves atomic.Int32
	renameSerialLedger = func(temp, path string) error {
		if saves.Add(1) == 2 {
			e.app.haltNewWrites()
		}
		return replaceSerialLedger(temp, path)
	}
	t.Cleanup(func() { renameSerialLedger = replaceSerialLedger })

	last, _ := e.flashDone("L")
	if last.Success || last.Message != closeNoWriteMessage+"（流水號 1021 保留給 L 側）" {
		t.Fatalf("last event = %+v", last)
	}
	if e.programs() != 0 {
		t.Errorf("programs = %d, want none after the close", e.programs())
	}
	if p, ok := e.diskLedger().Pending["L"]; !ok || p.Serial != 1021 || !p.Flashed {
		t.Errorf("pending = %+v, %v; want 1021 kept as marked", p, ok)
	}
}

func TestIdentityMarkSavedOnceAcrossProbeRetries(t *testing.T) {
	shortenOpenRetry(t, 2*time.Second, 2*time.Second, 10*time.Millisecond)
	e := newIdentityEnv(t, false)
	e.seed(serialWithStart(t, 1021))
	e.runner.programs = []programStep{openFailure("Cannot connect to the probe/programmer"), {}}
	saves := countSerialSaves(t, 0)

	last, _ := e.flashDone("L")
	if !last.Success || last.Message != "L 側燒錄成功，流水號 1021" {
		t.Fatalf("last event = %+v", last)
	}
	if e.programs() != 2 || saves.Load() != 3 {
		t.Errorf("programs = %d, saves = %d; want 2 and begin, mark, succeed", e.programs(), saves.Load())
	}
}

func TestIdentityReflashLeavesOtherPendingUnmarked(t *testing.T) {
	e := newIdentityEnv(t, false)
	l, _ := serialFlash(t, serialWithStart(t, 1015), "L")
	l, serial := serialBegin(t, l, "L")
	e.seed(l)
	e.chip.set(e.record(1015, "L"))
	e.runner.programs = []programStep{{output: "Programming\nError: fake\n", err: errFakeProgram}}

	last, _ := e.flashDone("L")
	if last.Success || !strings.HasPrefix(last.Message, "燒錄失敗：") || !strings.Contains(last.Message, "晶片上的流水號 1015 未記為完成") {
		t.Fatalf("last event = %+v", last)
	}
	if p, ok := e.diskLedger().Pending["L"]; !ok || p.Serial != serial || p.Flashed || e.programs() != 1 {
		t.Errorf("pending = %+v, %v, programs = %d; want %d unmarked after one program step", p, ok, e.programs(), serial)
	}
}

func TestIdentityKilledBeforeProgramStaysUnflashed(t *testing.T) {
	shortenJLinkSettle(t, 5*time.Second, 5*time.Millisecond)
	first := newIdentityEnv(t, false)
	first.seed(serialWithStart(t, 1021))
	first.runner.lists = []string{eraseTestJLink, noJLinkListing}
	var atKill []byte
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			first.runner.mu.Lock()
			waiting := first.runner.listN >= 3
			first.runner.mu.Unlock()
			if waiting {
				atKill = first.disk()
				first.app.abortOperations()
				return
			}
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	first.flashDone("L")
	close(stop)
	<-done
	if atKill == nil || first.programs() != 0 {
		t.Fatalf("copied %q, programs = %d", atKill, first.programs())
	}
	e := first.restart(atKill)
	h := e.handler()

	if got := e.statePending(); len(got) != 1 || got[0].Serial != 1021 || got[0].Flashed {
		t.Errorf("state pending = %+v, want L 1021 not flashed", got)
	}
	if asked := askAbandon(t, h, "L"); asked.Serial != 1021 || asked.Flashed {
		t.Errorf("abandon question = %+v, want 1021 not flashed", asked)
	}
	code, asked, body := serialStartCall(t, h, startForm("1000", ""), http.MethodPost)
	if code != http.StatusOK || asked.Status != "confirm" ||
		!slices.Equal(asked.Confirm.Pending, []serialStartPending{{Side: "L", Serial: 1021, MayReissue: true}}) {
		t.Errorf("start question = %d %s", code, body)
	}

	shortenJLinkSettle(t, 30*time.Millisecond, 5*time.Millisecond)
	e.runner.lists = []string{eraseTestJLink, zeroDevices}
	last, _ := e.flashDone("L")
	if last.Success || !strings.Contains(last.Message, "找不到 J-Link") || !strings.HasSuffix(last.Message, "（流水號 1021 沒有使用）") {
		t.Errorf("retry failing before the program step = %+v", last)
	}
	if l := e.diskLedger(); len(l.Pending) != 0 || serialNext(t, l, "L") != 1021 {
		t.Errorf("ledger after the retry = %s, want no pending", serialMustJSON(t, l))
	}
}
