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
	"sync"
	"sync/atomic"
	"testing"
)

// gateWriter blocks the first Write whose bytes contain marker until release is
// closed, holding a handler between releasing busy and returning.
type gateWriter struct {
	*httptest.ResponseRecorder
	marker  []byte
	blocked chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGateWriter(marker string) *gateWriter {
	return &gateWriter{
		ResponseRecorder: httptest.NewRecorder(),
		marker:           []byte(marker),
		blocked:          make(chan struct{}),
		release:          make(chan struct{}),
	}
}

func (g *gateWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, g.marker) {
		hit := false
		g.once.Do(func() { hit = true })
		if hit {
			close(g.blocked)
			<-g.release
		}
	}
	return g.ResponseRecorder.Write(p)
}

func stateBusy(t *testing.T, application *app) bool {
	t.Helper()
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	return state.Busy
}

// Issue 44: a handler that has already released busy must not clear it again
// on return, or a later operation that took busy in the meantime loses it.
func TestFinishedHandlerDoesNotReleaseLaterOperation(t *testing.T) {
	cases := []struct {
		name    string
		marker  string
		handler func(application *app) http.HandlerFunc
		request func() *http.Request
	}{
		{
			name:    "flash",
			marker:  `"done":true`,
			handler: func(application *app) http.HandlerFunc { return application.handleFlash },
			request: func() *http.Request { return flashRequest(t, "L", "first.hex", ":00000001FF\n") },
		},
		{
			name:    "tool",
			marker:  `"toolReady"`,
			handler: func(application *app) http.HandlerFunc { return application.handleTool },
			request: func() *http.Request { return toolRequest(t, "nrfutil", fakeToolBinary()) },
		},
		{
			name:    "install-device",
			marker:  `"done":true`,
			handler: func(application *app) http.HandlerFunc { return application.handleInstallDevice },
			request: func() *http.Request { return httptest.NewRequest(http.MethodPost, "/api/install-device", nil) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateTemp(t)
			var blockNext atomic.Bool
			var blockingCalls atomic.Int32
			programStarted := make(chan struct{})
			releaseProgram := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(releaseProgram) }) }
			t.Cleanup(release)

			runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
				if len(args) > 1 && args[1] == "list" {
					_, _ = io.WriteString(output, oneJLink)
					return nil
				}
				if len(args) > 1 && args[1] == "program" && blockNext.Load() && blockingCalls.Add(1) == 1 {
					close(programStarted)
					<-releaseProgram
				}
				return nil
			}
			application := newApp("nrfutil", runner, true, "ready")
			application.devMode = true
			application.probe = func(string) toolStatus {
				return toolStatus{ready: true, deviceReady: true, message: "ready"}
			}

			gate := newGateWriter(tc.marker)
			var gateOnce sync.Once
			openGate := func() { gateOnce.Do(func() { close(gate.release) }) }
			t.Cleanup(openGate)
			firstHandler, firstRequest := tc.handler(application), tc.request()
			firstDone := make(chan struct{})
			go func() {
				firstHandler(gate, firstRequest)
				close(firstDone)
			}()
			waitFor(t, gate.blocked, "first request to write its final response")

			blockNext.Store(true)
			secondRecorder := httptest.NewRecorder()
			secondRequest := flashRequest(t, "R", "second.hex", ":00000001FF\n")
			secondDone := make(chan struct{})
			go func() {
				application.handleFlash(secondRecorder, secondRequest)
				close(secondDone)
			}()
			waitFor(t, programStarted, "second flash to reach program")

			openGate()
			waitFor(t, firstDone, "first handler to return")

			third := httptest.NewRecorder()
			application.handleFlash(third, flashRequest(t, "L", "third.hex", ":00000001FF\n"))
			if third.Code != http.StatusConflict {
				t.Errorf("third flash: status = %d, want %d, body = %s", third.Code, http.StatusConflict, third.Body.String())
			}
			if !stateBusy(t, application) {
				t.Errorf("/api/state busy = false while the second flash is still programming")
			}

			release()
			waitFor(t, secondDone, "second flash to return")
			if stateBusy(t, application) {
				t.Errorf("/api/state busy = true after the second flash returned")
			}
			events := decodeEvents(t, secondRecorder.Body.Bytes())
			if last := events[len(events)-1]; !last.Done || !last.Success {
				t.Errorf("second flash last event = %+v", last)
			}
		})
	}
}

func TestStaleReleaseKeepsLaterHolder(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	first, ok := application.beginFlash()
	if !ok {
		t.Fatal("could not take busy")
	}
	application.clearBusy(first)
	second, ok := application.beginFlash()
	if !ok {
		t.Fatal("could not take busy after release")
	}

	application.clearBusy(first)
	application.finishProjectFlash(first, "", "L", false)
	if !application.isBusy() {
		t.Fatal("a stale release freed the later holder")
	}
	if _, ok := application.beginFlash(); ok {
		t.Fatal("busy was taken twice")
	}

	application.clearBusy(second)
	if application.isBusy() {
		t.Fatal("the current holder could not release busy")
	}
	application.clearBusy(second)
	if application.isBusy() {
		t.Fatal("a repeated release set busy")
	}
}

// Every busy-taking handler keeps its deferred release, so a panic after busy
// is taken cannot wedge the app.
func TestHandlerPanicReleasesBusy(t *testing.T) {
	boom := errors.New("boom")
	panicRunner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		if len(args) > 1 && args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		panic(boom)
	}
	var probedTool string
	cases := []struct {
		name  string
		call  func(application *app)
		after func(t *testing.T)
	}{
		{"flash", func(application *app) {
			application.handleFlash(httptest.NewRecorder(), flashRequest(t, "L", "app.hex", ":00000001FF\n"))
		}, nil},
		{"tool", func(application *app) {
			application.probe = func(path string) toolStatus {
				probedTool = path
				panic(boom)
			}
			application.handleTool(httptest.NewRecorder(), toolRequest(t, "nrfutil", fakeToolBinary()))
		}, func(t *testing.T) {
			if probedTool == "" {
				t.Fatal("probe never ran")
			}
			if _, err := os.Lstat(probedTool); !os.IsNotExist(err) {
				t.Errorf("unadopted upload %q still exists, Lstat err = %v", probedTool, err)
			}
		}},
		{"install-device", func(application *app) {
			application.handleInstallDevice(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/install-device", nil))
		}, nil},
		{"detect", func(application *app) {
			application.run = func(context.Context, string, []string, io.Writer) error { panic(boom) }
			application.handleDetect(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/detect", nil))
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateTemp(t)
			application := newApp("nrfutil", panicRunner, true, "ready")
			application.devMode = true
			func() {
				defer func() {
					if recovered := recover(); recovered != boom {
						t.Fatalf("recovered %v, want the injected panic", recovered)
					}
				}()
				tc.call(application)
			}()
			if application.isBusy() {
				t.Fatal("busy still held after the handler panicked")
			}
			if tc.after != nil {
				tc.after(t)
			}
		})
	}
}
