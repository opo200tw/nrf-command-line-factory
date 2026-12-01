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
	want := map[string]float64{
		"flashTimeoutSeconds":   float64(flashTimeout / time.Second),
		"installTimeoutSeconds": float64(installTimeout / time.Second),
	}
	for key, value := range want {
		if got, ok := fields[key].(float64); !ok || got != value {
			t.Fatalf("%s = %v, want %v in %s", key, fields[key], value, recorder.Body.String())
		}
	}
	if fields["toolMessage"] != "ready" {
		t.Fatalf("snapshot fields must stay at the top level: %s", recorder.Body.String())
	}
}
