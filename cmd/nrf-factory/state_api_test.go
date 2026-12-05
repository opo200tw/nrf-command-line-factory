package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStateReportsOperationTimeouts(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var fields map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if got, ok := fields["flashTimeoutSeconds"].(float64); !ok || got != float64(flashTimeout/time.Second) {
		t.Fatalf("flashTimeoutSeconds = %v in %s", fields["flashTimeoutSeconds"], recorder.Body.String())
	}
	if _, ok := fields["installTimeoutSeconds"]; ok {
		t.Fatalf("installTimeoutSeconds is still reported: %s", recorder.Body.String())
	}
	if fields["toolMessage"] != "ready" {
		t.Fatalf("snapshot fields must stay at the top level: %s", recorder.Body.String())
	}
}
