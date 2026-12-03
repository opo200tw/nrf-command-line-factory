package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func pairingCall(t *testing.T, handler http.Handler, ctx context.Context, method, query string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:17832/api/serial-pairing"+query, nil).WithContext(ctx)
	request.Host = "127.0.0.1:17832"
	request.Header.Set(sessionTokenHeader, "token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func pairingGet(t *testing.T, handler http.Handler, query string) *httptest.ResponseRecorder {
	t.Helper()
	return pairingCall(t, handler, context.Background(), http.MethodGet, query)
}

func (e *identityEnv) pairingTemps() []string {
	e.t.Helper()
	var left []string
	for _, dir := range []string{filepath.Join(e.state, serialsDirName), os.TempDir()} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			e.t.Fatal(err)
		}
		for _, entry := range entries {
			if serialTempRe.MatchString(entry.Name()) || strings.HasSuffix(entry.Name(), ".csv") {
				left = append(left, filepath.Join(dir, entry.Name()))
			}
		}
	}
	return left
}

func pairingSeam(t *testing.T, write func(l serialLedger, w io.Writer, from, to, limit uint64) error) {
	t.Helper()
	writePairingSpool = write
	t.Cleanup(func() { writePairingSpool = serialLedger.writePairingCSV })
}

func TestSerialPairingEndpointJSON(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(pairingTestLedger(t))
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	before := e.disk()

	got := pairingGet(t, handler, "?project="+identityTestID+"&from=12&to=19")
	want := `{"from":12,"to":19,` +
		`"summary":{"paired":2,"onlyL":2,"onlyR":2,"missing":0,"void":2,"unfinished":0},` +
		`"exceptions":[` +
		`{"from":12,"to":12,"status":"onlyR"},` +
		`{"from":13,"to":13,"status":"void","replacements":[30]},` +
		`{"from":14,"to":14,"status":"paired","chip":"L"},` +
		`{"from":15,"to":15,"status":"onlyL","chip":"L"},` +
		`{"from":16,"to":16,"status":"paired","chip":"LR"},` +
		`{"from":17,"to":17,"status":"onlyL","otherSideUnfinished":true},` +
		`{"from":18,"to":18,"status":"onlyR","otherSideUnfinished":true},` +
		`{"from":19,"to":19,"status":"void"}],` +
		`"notes":["同一個流水號的同一側不會配出第二次，所以配號紀錄內沒有重複：這是配號時擋下的，不是事後偵測的；實體上的重複程式看不到。",` +
		`"重燒已完成的板子不改配號紀錄，所以成對核對與匯出看不到重燒，只有記錄檔有。"]}` + "\n"
	if got.Code != http.StatusOK || got.Body.String() != want || got.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("explicit range = %d %s\nwant\n%s", got.Code, got.Body.String(), want)
	}
	if got = pairingGet(t, handler, "?project="+identityTestID+"&from=12&to=19&format=json"); got.Body.String() != want {
		t.Errorf("format=json = %d %s", got.Code, got.Body.String())
	}

	report, err := json.Marshal(pairingMust(t, e.ledger(), 10, 30))
	if err != nil {
		t.Fatal(err)
	}
	want = strings.TrimSuffix(string(report), "}") + `,"default":{"from":10,"to":30,"top":30,"truncated":false}}` + "\n"
	if got = pairingGet(t, handler, "?project="+identityTestID); got.Code != http.StatusOK || got.Body.String() != want {
		t.Errorf("default range = %d %s\nwant\n%s", got.Code, got.Body.String(), want)
	}
	if !bytes.Equal(e.disk(), before) {
		t.Error("a query changed the ledger file")
	}
}

func TestSerialPairingEndpointDefaultRange(t *testing.T) {
	e := newIdentityEnv(t, false)
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	query := "?project=" + identityTestID

	for _, c := range []struct {
		name   string
		seed   func() serialLedger
		code   int
		want   string
		format string
	}{
		{"no start serial", nil, http.StatusOK, `{"noDefault":{"reason":"startUnset","message":"尚未設定起始流水號，沒有預設範圍；請輸入要核對的範圍"}}` + "\n", ""},
		{"no start serial, csv", nil, http.StatusConflict, `{"error":"尚未設定起始流水號，沒有預設範圍；請輸入要核對的範圍"}` + "\n", "csv"},
		{"nothing handed out", func() serialLedger { return serialWithStart(t, 7) }, http.StatusOK,
			`{"noDefault":{"reason":"nothingHandedOut","message":"起始流水號以上還沒有本工站配出的流水號，沒有預設範圍；請輸入要核對的範圍"}}` + "\n", ""},
		{"nothing handed out, csv", func() serialLedger { return serialWithStart(t, 7) }, http.StatusConflict,
			`{"error":"起始流水號以上還沒有本工站配出的流水號，沒有預設範圍；請輸入要核對的範圍"}` + "\n", "csv"},
	} {
		if c.seed != nil {
			e.seed(c.seed())
		}
		q := query
		if c.format != "" {
			q += "&format=" + c.format
		}
		if got := pairingGet(t, handler, q); got.Code != c.code || got.Body.String() != c.want {
			t.Errorf("%s = %d %s", c.name, got.Code, got.Body.String())
		}
	}

	if got := pairingGet(t, handler, query+"&from=1&to=3"); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"summary":{"paired":0,"onlyL":0,"onlyR":0,"missing":3`) {
		t.Errorf("explicit range without a default = %d %s", got.Code, got.Body.String())
	}

	l := pairingPairsLedger(t, 2)
	at := serialTime(serialTestNow)
	l.Done[2_000_000] = serialDone{R: &at}
	e.seed(serialRoundTrip(t, l))
	got := pairingGet(t, handler, query)
	var body struct {
		From    uint64          `json:"from"`
		To      uint64          `json:"to"`
		Default *pairingDefault `json:"default"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := pairingDefault{From: 1, To: maxPairingSpan, Top: 2_000_000, Truncated: true}
	if got.Code != http.StatusOK || body.From != 1 || body.To != maxPairingSpan || body.Default == nil || *body.Default != want {
		t.Errorf("truncated default = %d %s", got.Code, got.Body.String())
	}
}

func TestSerialPairingEndpointRefusals(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(pairingTestLedger(t))
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	before := e.disk()
	p := "project=" + identityTestID

	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:17832/api/serial-pairing?"+p, nil)
	request.Host = "127.0.0.1:17832"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "連線金鑰不符") {
		t.Errorf("without the session token = %d %s", recorder.Code, recorder.Body.String())
	}
	if got := pairingCall(t, handler, context.Background(), http.MethodPost, "?"+p); got.Code != http.StatusForbidden {
		t.Errorf("POST without Origin = %d %s", got.Code, got.Body.String())
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		got := httptest.NewRecorder()
		e.app.routes().ServeHTTP(got, httptest.NewRequest(method, "/api/serial-pairing?"+p, nil))
		if got.Code != http.StatusMethodNotAllowed || got.Header().Get("Allow") != http.MethodGet || !strings.Contains(got.Body.String(), "method not allowed") {
			t.Errorf("%s = %d %v %s", method, got.Code, got.Header(), got.Body.String())
		}
	}

	for _, c := range []struct {
		name  string
		query string
		code  int
		want  string
	}{
		{"only from", p + "&from=1", http.StatusBadRequest, "範圍要同時給起與迄"},
		{"only to", p + "&to=1", http.StatusBadRequest, "範圍要同時給起與迄"},
		{"empty from", p + "&from=&to=3", http.StatusBadRequest, "參數 from 必須是 0 以上的十進位整數"},
		{"letters", p + "&from=1&to=abc", http.StatusBadRequest, "參數 to 必須是 0 以上的十進位整數"},
		{"negative", p + "&from=-1&to=3", http.StatusBadRequest, "參數 from 必須是 0 以上的十進位整數"},
		{"plus sign", p + "&from=%2B1&to=3", http.StatusBadRequest, "參數 from 必須是 0 以上的十進位整數"},
		{"exponent", p + "&from=1&to=1e3", http.StatusBadRequest, "參數 to 必須是 0 以上的十進位整數"},
		{"hexadecimal", p + "&from=0x1&to=3", http.StatusBadRequest, "參數 from 必須是 0 以上的十進位整數"},
		{"space", p + "&from=%201&to=3", http.StatusBadRequest, "參數 from 必須是 0 以上的十進位整數"},
		{"past uint64", p + "&from=1&to=18446744073709551616", http.StatusBadRequest, "參數 to 必須是 0 以上的十進位整數"},
		{"from twice", p + "&from=1&from=1&to=3", http.StatusBadRequest, "參數 from 重複"},
		{"to twice", p + "&from=1&to=3&to=3", http.StatusBadRequest, "參數 to 重複"},
		{"project twice", p + "&" + p, http.StatusBadRequest, "參數 project 重複"},
		{"format twice", p + "&format=csv&format=csv", http.StatusBadRequest, "參數 format 重複"},
		{"malformed query", p + "&from=%zz&to=3", http.StatusBadRequest, "請求格式錯誤"},
		{"unknown format", p + "&format=xlsx", http.StatusBadRequest, "參數 format 只接受 json 或 csv"},
		{"upper-case format", p + "&format=CSV", http.StatusBadRequest, "參數 format 只接受 json 或 csv"},
		{"reversed", p + "&from=20&to=10", http.StatusBadRequest, "範圍的起大於迄"},
		{"past the limit", p + "&from=1&to=16777216", http.StatusBadRequest, "範圍超出流水號上限 16777215"},
		{"too wide", p + "&from=0&to=1000000", http.StatusBadRequest, "範圍超過 1000000 個流水號，請縮小範圍"},
		{"too wide, csv", p + "&from=0&to=1000000&format=csv", http.StatusBadRequest, "範圍超過 1000000 個流水號，請縮小範圍"},
		{"unknown project", "project=nope", http.StatusBadRequest, "未知的專案"},
		{"no project with two projects", "", http.StatusBadRequest, "請指定專案"},
		{"no identity", "project=plain", http.StatusBadRequest, "此專案沒有裝置識別設定，沒有成對核對"},
	} {
		got := pairingGet(t, handler, "?"+c.query)
		if got.Code != c.code || !strings.Contains(got.Body.String(), `"error":"`+c.want) {
			t.Errorf("%s = %d %s", c.name, got.Code, got.Body.String())
		}
	}
	if got := pairingGet(t, handler, "?"+p+"&from=1&to=1000000"); got.Code != http.StatusOK {
		t.Errorf("widest allowed range = %d %s", got.Code, got.Body.String())
	}
	if !bytes.Equal(e.disk(), before) {
		t.Error("a refused query changed the ledger file")
	}

	if err := os.WriteFile(e.path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := e.sp()
	sp.mu.Lock()
	sp.loaded = false
	sp.mu.Unlock()
	for _, format := range []string{"json", "csv"} {
		if got := pairingGet(t, handler, "?"+p+"&from=1&to=3&format="+format); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "配號紀錄檔無法使用") {
			t.Errorf("unusable ledger, %s = %d %s", format, got.Code, got.Body.String())
		}
	}
	if left := e.pairingTemps(); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestSerialPairingEndpointCSV(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(pairingTestLedger(t))
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	before := e.disk()
	sp := e.sp()

	var free bool
	pairingSeam(t, func(l serialLedger, w io.Writer, from, to, limit uint64) error {
		if sp.mu.TryLock() {
			free = true
			sp.mu.Unlock()
		}
		return l.writePairingCSV(w, from, to, limit)
	})

	for _, c := range []struct {
		query    string
		from, to uint64
	}{
		{"&from=9&to=31", 9, 31},
		{"", 10, 30},
	} {
		got := pairingGet(t, handler, "?project="+identityTestID+"&format=csv"+c.query)
		var want bytes.Buffer
		if err := e.ledger().writePairingCSV(&want, c.from, c.to, e.spec.serialMax()); err != nil {
			t.Fatal(err)
		}
		h := got.Header()
		if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), want.Bytes()) {
			t.Errorf("%d-%d = %d\n%s\nwant\n%s", c.from, c.to, got.Code, got.Body.Bytes(), want.Bytes())
		}
		if !bytes.HasPrefix(got.Body.Bytes(), []byte(pairingCSVBOM+"流水號,")) || bytes.Contains(got.Body.Bytes(), []byte("\r")) {
			t.Errorf("%d-%d does not start with the byte order mark or has CR", c.from, c.to)
		}
		wantDisposition := `attachment; filename="pairing-demo-earbud-` + strconv.FormatUint(c.from, 10) + "-" + strconv.FormatUint(c.to, 10) + `.csv"`
		if h.Get("Content-Type") != "text/csv; charset=utf-8" || h.Get("Content-Length") != strconv.Itoa(got.Body.Len()) ||
			h.Get("Content-Disposition") != wantDisposition || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%d-%d headers = %v", c.from, c.to, h)
		}
	}
	if !free {
		t.Error("the project lock was held while the CSV was written")
	}
	if !bytes.Equal(e.disk(), before) {
		t.Error("a CSV download changed the ledger file")
	}
	if left := e.pairingTemps(); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestSerialPairingFilename(t *testing.T) {
	for id, want := range map[string]string{
		"demo-earbud":  "pairing-demo-earbud-1-2.csv",
		"v1.2_x":       "pairing-v1.2_x-1-2.csv",
		"a b/é\"x;\r\n": "pairing-a_b___x___-1-2.csv",
	} {
		if got := pairingFilename(id, 1, 2); got != want {
			t.Errorf("%q = %q, want %q", id, got, want)
		}
	}
}

type failAfterWriter struct {
	w    io.Writer
	left int
}

func (f *failAfterWriter) Write(p []byte) (int, error) {
	if len(p) > f.left {
		n, _ := f.w.Write(p[:f.left])
		f.left = 0
		return n, errors.New("disk full")
	}
	f.left -= len(p)
	return f.w.Write(p)
}

type cancelAfterWriter struct {
	w      io.Writer
	cancel context.CancelFunc
	writes int
}

func (c *cancelAfterWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if err == nil {
		c.writes++
		c.cancel()
	}
	return n, err
}

func TestSerialPairingCSVFailuresLeaveNothing(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(pairingTestLedger(t))
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")
	query := "?project=" + identityTestID + "&format=csv&from=1&to=5000"

	refused := func(name string, got *httptest.ResponseRecorder) {
		t.Helper()
		if got.Code != http.StatusInternalServerError || !strings.Contains(got.Body.String(), "無法產生成對核對的 CSV") ||
			bytes.Contains(got.Body.Bytes(), []byte(pairingCSVBOM)) || got.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s = %d %v %s", name, got.Code, got.Header(), got.Body.String())
		}
		if left := e.pairingTemps(); len(left) != 0 {
			t.Errorf("%s left %v", name, left)
		}
	}

	pairingSeam(t, func(l serialLedger, w io.Writer, from, to, limit uint64) error {
		return l.writePairingCSV(&failAfterWriter{w: w, left: 10_000}, from, to, limit)
	})
	refused("write failure", pairingGet(t, handler, query))

	ctx, cancel := context.WithCancel(context.Background())
	var spy *cancelAfterWriter
	pairingSeam(t, func(l serialLedger, w io.Writer, from, to, limit uint64) error {
		spy = &cancelAfterWriter{w: w, cancel: cancel}
		return l.writePairingCSV(spy, from, to, limit)
	})
	refused("cancelled while writing", pairingCall(t, handler, ctx, http.MethodGet, query))
	if spy == nil || spy.writes != 1 {
		t.Errorf("writes after the cancel: %+v", spy)
	}

	writePairingSpool = serialLedger.writePairingCSV
	refused("cancelled before writing", pairingCall(t, handler, ctx, http.MethodGet, query))

	if runtime.GOOS != "windows" {
		dir := filepath.Join(e.state, serialsDirName)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		refused("temporary file not created", pairingGet(t, handler, query))
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got := pairingGet(t, handler, query); got.Code != http.StatusOK {
		t.Errorf("after the failures = %d %s", got.Code, got.Body.String())
	}
}

func TestSerialPairingDuringFlashAndLedgerSnapshot(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(pairingTestLedger(t))
	handler := serverHandler(e.app, "127.0.0.1:17832", "token")

	gen, ok := e.app.beginFlash()
	if !ok {
		t.Fatal("could not take busy")
	}
	for _, format := range []string{"json", "csv"} {
		if got := pairingGet(t, handler, "?project="+identityTestID+"&format="+format); got.Code != http.StatusOK {
			t.Errorf("%s while busy = %d %s", format, got.Code, got.Body.String())
		}
	}
	if !e.app.currentSnapshot().Busy {
		t.Error("a query released busy")
	}
	e.app.clearBusy(gen)

	sp := e.sp()
	snapshot, problem := sp.current()
	if problem != "" {
		t.Fatal(problem)
	}
	want := snapshot.clone()
	for _, event := range []func(serialLedger) (serialLedger, error){
		func(l serialLedger) (serialLedger, error) { return l.succeed("L", 20, serialTestNow) },
		func(l serialLedger) (serialLedger, error) { return l.adoptSucceed("R", 21, serialTestNow) },
		func(l serialLedger) (serialLedger, error) { return l.abandonPending("R", serialTestNow) },
		func(l serialLedger) (serialLedger, error) { return l.cancelRework(serialTestNow) },
	} {
		if _, err := sp.apply(false, event); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(snapshot, want) {
		t.Error("events changed a ledger copy taken before them")
	}
	if reflect.DeepEqual(e.ledger(), want) {
		t.Error("the events did not change the ledger")
	}
}

type spoolProbe struct {
	dir    string
	header http.Header
	size   int64
	heap   uint64
	spool  bool
}

func (s *spoolProbe) Header() http.Header { return s.header }
func (s *spoolProbe) WriteHeader(int)     {}
func (s *spoolProbe) Write(p []byte) (int, error) {
	if s.size == 0 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		s.heap = m.HeapAlloc
		entries, _ := os.ReadDir(s.dir)
		for _, entry := range entries {
			if !serialTempRe.MatchString(entry.Name()) {
				continue
			}
			if info, err := os.Stat(filepath.Join(s.dir, entry.Name())); err == nil && strconv.FormatInt(info.Size(), 10) == s.header.Get("Content-Length") {
				s.spool = true
			}
		}
	}
	s.size += int64(len(p))
	return len(p), nil
}

// The live heap is measured once the CSV is complete and before it is sent:
// a CSV kept in memory would add its whole size there.
func TestSerialPairingCSVSpoolsToFile(t *testing.T) {
	e := newIdentityEnv(t, false)
	e.seed(pairingPairsLedger(t, 50_000))
	request := httptest.NewRequest(http.MethodGet, "/api/serial-pairing?project="+identityTestID+"&format=csv&from=1&to=60000", nil)
	probe := &spoolProbe{dir: filepath.Join(e.state, serialsDirName), header: http.Header{}}
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	base := m.HeapAlloc
	started := time.Now()
	e.app.routes().ServeHTTP(probe, request)
	if !probe.spool || strconv.FormatInt(probe.size, 10) != probe.header.Get("Content-Length") {
		t.Fatalf("spooled %v, sent %d, Content-Length %q", probe.spool, probe.size, probe.header.Get("Content-Length"))
	}
	t.Logf("CSV %d bytes in %v; live heap before sending %+d bytes against the start", probe.size, time.Since(started), int64(probe.heap)-int64(base))
}
