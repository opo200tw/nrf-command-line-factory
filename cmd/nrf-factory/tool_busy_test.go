package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// /api/tool holds the busy lock only while it validates the upload. The
// snapshot it returns describes the app after that work, so it must not report
// busy=true for a server that is idle by the time the client reads it.
func TestToolUploadResponseIsNotBusy(t *testing.T) {
	isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus {
		return toolStatus{ready: true, deviceReady: true, message: "工具就緒"}
	}

	recorder := httptest.NewRecorder()
	application.handleTool(recorder, toolRequest(t, "nrfutil", fakeToolBinary()))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Busy {
		t.Errorf("response reports busy=true, but the server is idle once it returns (isBusy() = %v)", application.isBusy())
	}
	if application.isBusy() {
		t.Fatal("still busy after the handler returned")
	}
}
