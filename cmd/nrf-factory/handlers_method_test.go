package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestHandlersRejectWrongMethod(t *testing.T) {
	isolateTemp(t)
	var runnerCalls, probeCalls atomic.Int32
	application := newApp("nrfutil", func(context.Context, string, []string, io.Writer) error {
		runnerCalls.Add(1)
		return nil
	}, true, "ready")
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{}
	}
	application.projects[0].leftCount, application.projects[0].rightCount = 2, 3
	handler := application.routes()

	post := []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch}
	get := []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch}
	cases := []struct {
		path    string
		allow   string
		methods []string
		jsonErr bool
	}{
		{"/api/state", http.MethodGet, get, true},
		{"/api/reset", http.MethodPost, post, true},
		{"/api/flash", http.MethodPost, post, true},
		{"/api/inspect", http.MethodPost, post, true},
		{"/api/tool", http.MethodPost, post, true},
		{"/api/detect", http.MethodPost, post, true},
		{"/", http.MethodGet, get, false},
	}
	for _, tc := range cases {
		for _, method := range tc.methods {
			t.Run(method+" "+tc.path, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, httptest.NewRequest(method, tc.path, nil))

				if recorder.Code != http.StatusMethodNotAllowed {
					t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusMethodNotAllowed, recorder.Body.String())
				}
				if got := recorder.Header().Values("Allow"); len(got) != 1 || got[0] != tc.allow {
					t.Errorf("Allow = %v, want [%s]", got, tc.allow)
				}
				if !tc.jsonErr {
					return
				}
				var body map[string]string
				if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode %q: %v", recorder.Body.String(), err)
				}
				if body["error"] != "method not allowed" {
					t.Errorf("error = %q, want %q", body["error"], "method not allowed")
				}
			})
		}
	}

	if got := runnerCalls.Load(); got != 0 {
		t.Errorf("nrfutil ran %d time(s) for rejected methods", got)
	}
	if got := probeCalls.Load(); got != 0 {
		t.Errorf("preflight probe ran %d time(s) for rejected methods", got)
	}
	state := application.currentSnapshot()
	if state.Busy || state.LeftCount != 2 || state.RightCount != 3 {
		t.Errorf("state = %+v, want idle with counts 2/3 untouched", state)
	}
}

func TestInstallDeviceRouteIsGone(t *testing.T) {
	var runnerCalls atomic.Int32
	application := newApp("nrfutil", func(context.Context, string, []string, io.Writer) error {
		runnerCalls.Add(1)
		return nil
	}, true, "ready")
	handler := application.routes()
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, "/api/install-device", nil))
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s /api/install-device = %d, want 404", method, recorder.Code)
		}
	}
	if got := runnerCalls.Load(); got != 0 {
		t.Errorf("nrfutil ran %d time(s)", got)
	}
}
