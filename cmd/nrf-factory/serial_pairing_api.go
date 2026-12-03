package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
)

const (
	pairingNoStart   = "startUnset"
	pairingNoHandout = "nothingHandedOut"
)

var pairingFilenameUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

var writePairingSpool = serialLedger.writePairingCSV

type pairingNoDefault struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type pairingResponse struct {
	*pairingReport
	Default   *pairingDefault   `json:"default,omitempty"`
	NoDefault *pairingNoDefault `json:"noDefault,omitempty"`
}

type contextWriter struct {
	ctx context.Context
	w   io.Writer
}

func (c contextWriter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.w.Write(p)
}

func pairingRangeMessage(err error, limit uint64) string {
	switch {
	case errors.Is(err, errPairingRangeReversed):
		return "範圍的起大於迄"
	case errors.Is(err, errSerialOutOfRange):
		return fmt.Sprintf("範圍超出流水號上限 %d", serialLimit(limit))
	case errors.Is(err, errPairingRangeTooWide):
		return fmt.Sprintf("範圍超過 %d 個流水號，請縮小範圍", maxPairingSpan)
	}
	return "範圍不正確：" + err.Error()
}

func pairingNoDefaultFor(err error) *pairingNoDefault {
	if errors.Is(err, errSerialStartUnset) {
		return &pairingNoDefault{Reason: pairingNoStart, Message: "尚未設定起始流水號，沒有預設範圍；請輸入要核對的範圍"}
	}
	return &pairingNoDefault{Reason: pairingNoHandout, Message: "起始流水號以上還沒有本工站配出的流水號，沒有預設範圍；請輸入要核對的範圍"}
}

func pairingFilename(projectID string, from, to uint64) string {
	return fmt.Sprintf("pairing-%s-%d-%d.csv", pairingFilenameUnsafe.ReplaceAllString(projectID, "_"), from, to)
}

// Read-only: busy is not taken, so the check runs during a flash. The ledger
// is a copy-on-write value (every event clones before it changes anything),
// so the copy taken under the project lock stays as it was while the report
// and the CSV are built outside the lock.
func (a *app) handleSerialPairing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	for _, key := range []string{"project", "from", "to", "format"} {
		if len(query[key]) > 1 {
			writeError(w, http.StatusBadRequest, "參數 "+key+" 重複")
			return
		}
	}
	target, problem := a.lookupProject(query.Get("project"))
	if problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	if target.identity == nil {
		writeError(w, http.StatusBadRequest, "此專案沒有裝置識別設定，沒有成對核對")
		return
	}
	format := query.Get("format")
	if format != "" && format != "json" && format != "csv" {
		writeError(w, http.StatusBadRequest, "參數 format 只接受 json 或 csv")
		return
	}
	given := query.Has("from")
	if given != query.Has("to") {
		writeError(w, http.StatusBadRequest, "範圍要同時給起與迄")
		return
	}
	var from, to uint64
	if given {
		for _, p := range []struct {
			key string
			n   *uint64
		}{{"from", &from}, {"to", &to}} {
			n, err := strconv.ParseUint(query.Get(p.key), 10, 64)
			if err != nil {
				writeError(w, http.StatusBadRequest, "參數 "+p.key+" 必須是 0 以上的十進位整數")
				return
			}
			*p.n = n
		}
	}
	sp := a.serialProject(target.id)
	if sp == nil {
		writeError(w, http.StatusConflict, "配號紀錄沒有開啟，無法成對核對")
		return
	}
	l, problem := sp.current()
	if problem != "" {
		writeError(w, http.StatusConflict, problem)
		return
	}
	var def *pairingDefault
	if !given {
		d, ok, err := l.pairingDefaultRange(sp.limit)
		if err != nil || !ok {
			none := pairingNoDefaultFor(err)
			if format == "csv" {
				writeError(w, http.StatusConflict, none.Message)
				return
			}
			writeJSON(w, http.StatusOK, pairingResponse{NoDefault: none})
			return
		}
		def, from, to = &d, d.From, d.To
	}
	if err := checkPairingRange(from, to, sp.limit); err != nil {
		writeError(w, http.StatusBadRequest, pairingRangeMessage(err, sp.limit))
		return
	}
	if format == "csv" {
		sendPairingCSV(w, r.Context(), sp.store.dir, sp.id, l, from, to, sp.limit)
		return
	}
	report := l.pairingSpan(from, to)
	writeJSON(w, http.StatusOK, pairingResponse{pairingReport: &report, Default: def})
}

// The whole CSV is written to a file before the first byte is sent, so the
// response carries a Content-Length and a client can tell a cut download from
// a finished one; a million rows is about 90 MB, too much to hold in memory.
// The file takes the ledger temporary name, so a file left by a killed process
// is swept when the next process opens the directory, and the Windows path
// length check already covers it.
func sendPairingCSV(w http.ResponseWriter, ctx context.Context, dir, projectID string, l serialLedger, from, to, limit uint64) {
	file, err := os.CreateTemp(dir, "."+projectID+serialLedgerExt+".*.tmp")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "無法產生成對核對的 CSV："+err.Error())
		return
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	if err := writePairingSpool(l, contextWriter{ctx, file}, from, to, limit); err != nil {
		writeError(w, http.StatusInternalServerError, "無法產生成對核對的 CSV："+err.Error())
		return
	}
	size, err := file.Seek(0, io.SeekCurrent)
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "無法產生成對核對的 CSV："+err.Error())
		return
	}
	header := w.Header()
	header.Set("Content-Type", "text/csv; charset=utf-8")
	header.Set("Content-Length", strconv.FormatInt(size, 10))
	header.Set("Content-Disposition", `attachment; filename="`+pairingFilename(projectID, from, to)+`"`)
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, file)
}
