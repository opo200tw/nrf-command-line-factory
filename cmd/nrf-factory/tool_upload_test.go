package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func decodeAPIError(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return body["error"]
}

func assertToolUntouched(t *testing.T, application *app, tempDir string, probeCalls *atomic.Int32) {
	t.Helper()
	if got := probeCalls.Load(); got != 0 {
		t.Errorf("preflight probe ran %d time(s) for a rejected upload", got)
	}
	if command := application.currentCommand(); command != "nrfutil" {
		t.Errorf("command changed to %q by a rejected upload", command)
	}
	if application.isBusy() {
		t.Error("still busy after the rejected upload returned")
	}
	saved, err := filepath.Glob(filepath.Join(tempDir, "nrf-factory-tool-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 0 {
		t.Errorf("rejected upload was written to disk: %v", saved)
	}
}

func TestToolUploadWithoutFileField(t *testing.T) {
	tempDir := isolateTemp(t)
	var probeCalls atomic.Int32
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{ready: true}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("note", "no file attached"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/tool", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())

	recorder := httptest.NewRecorder()
	application.handleTool(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	if got, want := decodeAPIError(t, recorder), "請選擇 nrfutil 執行檔"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	assertToolUntouched(t, application, tempDir, &probeCalls)
}

// preambleReader streams multipart preamble lines without ever holding the
// body in memory, so the upload cap can be exceeded cheaply under -race.
// Lines stay short because mime/multipart fails on lines over its 4 KiB buffer.
type preambleReader struct {
	remaining int64
	consumed  int64
}

var preambleLine = []byte(strings.Repeat("x", 1023) + "\n")

func (r *preambleReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	offset := r.consumed % int64(len(preambleLine))
	var filled int64
	for filled < n {
		filled += int64(copy(p[filled:n], preambleLine[offset:]))
		offset = 0
	}
	r.consumed += n
	r.remaining -= n
	return int(n), nil
}

func TestToolUploadOverSizeLimit(t *testing.T) {
	tempDir := isolateTemp(t)
	var probeCalls atomic.Int32
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{ready: true}
	}

	offered := int64(toolUploadBytes + 4<<20)
	body := &preambleReader{remaining: offered}
	request := httptest.NewRequest(http.MethodPost, "/api/tool", body)
	request.Header.Set("Content-Type", "multipart/form-data; boundary=fake-boundary")

	recorder := httptest.NewRecorder()
	application.handleTool(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	if got, want := decodeAPIError(t, recorder), "上傳失敗或檔案過大"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	// Proves the 400 came from the size cap rather than an early parse error.
	if body.consumed < toolUploadBytes || body.consumed >= offered {
		t.Errorf("handler read %d bytes, want the cap (%d) reached but not the whole %d-byte body", body.consumed, toolUploadBytes, offered)
	}
	assertToolUntouched(t, application, tempDir, &probeCalls)
}
