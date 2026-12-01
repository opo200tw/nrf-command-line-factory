package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const raceWait = 10 * time.Second

type operationWave struct {
	entered chan string
	release chan struct{}
}

// operationGate holds whichever operation reaches nrfutil (or the tool probe)
// first in a wave until the test has collected every competing response.
type operationGate struct {
	mu          sync.Mutex
	wave        *operationWave
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
}

func (g *operationGate) newWave() *operationWave {
	wave := &operationWave{entered: make(chan string, 8), release: make(chan struct{})}
	g.mu.Lock()
	g.wave = wave
	g.mu.Unlock()
	return wave
}

func (g *operationGate) enter(kind string) {
	g.mu.Lock()
	wave := g.wave
	g.mu.Unlock()

	n := g.inFlight.Add(1)
	for {
		highest := g.maxInFlight.Load()
		if n <= highest || g.maxInFlight.CompareAndSwap(highest, n) {
			break
		}
	}
	select {
	case wave.entered <- kind:
	default:
	}
	<-wave.release
	g.inFlight.Add(-1)
}

type raceResult struct {
	kind     string
	side     string
	recorder *httptest.ResponseRecorder
}

type raceRequest struct {
	kind    string
	side    string
	request *http.Request
}

func receiveWithin[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(raceWait):
		t.Fatalf("timed out after %v waiting for %s", raceWait, what)
		panic("unreachable")
	}
}

func TestConcurrentOperationsAreMutuallyExclusive(t *testing.T) {
	isolateTemp(t)
	gate := &operationGate{}
	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		switch {
		case len(args) > 1 && args[1] == "list":
			_, _ = io.WriteString(output, fakeOneJLink)
			return nil
		case len(args) > 1 && args[1] == "program":
			gate.enter("flash")
			return nil
		case len(args) == 2 && args[0] == "install":
			gate.enter("install")
			return nil
		}
		return errors.New("unexpected command")
	}
	application := newApp("nrfutil", runner, true, "ready")
	application.devMode = true
	application.probe = func(string) toolStatus {
		gate.enter("tool")
		return toolStatus{ready: true, deviceReady: true, message: "fake ready"}
	}
	handler := application.routes()

	mixed := func() []raceRequest {
		return []raceRequest{
			{"flash", "L", flashRequest(t, "L", "left.hex", ":00000001FF\n")},
			{"flash", "R", flashRequest(t, "R", "right.hex", ":00000001FF\n")},
			{"tool", "", toolRequest(t, "nrfutil", fakeToolBinary())},
			{"install", "", httptest.NewRequest(http.MethodPost, "/api/install-device", nil)},
			{"reset", "", httptest.NewRequest(http.MethodPost, "/api/reset", nil)},
			{"reset", "", httptest.NewRequest(http.MethodPost, "/api/reset", nil)},
		}
	}
	// Only flashes can hold busy here, so these waves guarantee flash winners.
	flashOnly := func() []raceRequest {
		return []raceRequest{
			{"flash", "L", flashRequest(t, "L", "left.hex", ":00000001FF\n")},
			{"flash", "R", flashRequest(t, "R", "right.hex", ":00000001FF\n")},
			{"flash", "L", flashRequest(t, "L", "left2.hex", ":00000001FF\n")},
			{"reset", "", httptest.NewRequest(http.MethodPost, "/api/reset", nil)},
		}
	}

	var wantLeft, wantRight, flashWins, conflicts int
	for waveIndex := 0; waveIndex < 30; waveIndex++ {
		requests := mixed()
		if waveIndex%3 == 2 {
			requests = flashOnly()
		}
		wave := gate.newWave()
		results := make(chan raceResult, len(requests))
		start := make(chan struct{})
		for _, req := range requests {
			go func() {
				<-start
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, req.request)
				results <- raceResult{kind: req.kind, side: req.side, recorder: recorder}
			}()
		}
		close(start)

		holder := receiveWithin(t, wave.entered, fmt.Sprintf("wave %d: an operation to start", waveIndex))
		resetSucceeded := false
		for i := 0; i < len(requests)-1; i++ {
			result := receiveWithin(t, results, fmt.Sprintf("wave %d: competing response %d", waveIndex, i))
			code := result.recorder.Code
			switch {
			case result.kind == "reset" && code == http.StatusOK:
				resetSucceeded = true
			case code == http.StatusConflict:
				conflicts++
			default:
				t.Fatalf("wave %d: %s while %s held busy: status = %d, body = %s",
					waveIndex, result.kind, holder, code, result.recorder.Body.String())
			}
		}
		close(wave.release)
		won := receiveWithin(t, results, fmt.Sprintf("wave %d: the holder's response", waveIndex))

		if won.kind != holder || won.recorder.Code != http.StatusOK {
			t.Fatalf("wave %d: last response %s status %d, want holder %s with 200, body = %s",
				waveIndex, won.kind, won.recorder.Code, holder, won.recorder.Body.String())
		}
		// A reset can only succeed before the holder took busy, so it never
		// erases this wave's flash.
		if resetSucceeded {
			wantLeft, wantRight = 0, 0
		}
		if won.kind == "flash" {
			events := decodeEvents(t, won.recorder.Body.Bytes())
			if last := events[len(events)-1]; !last.Success {
				t.Fatalf("wave %d: flash holder failed: %+v", waveIndex, last)
			}
			flashWins++
			if won.side == "L" {
				wantLeft++
			} else {
				wantRight++
			}
		}
		if application.isBusy() {
			t.Fatalf("wave %d: still busy after every request returned", waveIndex)
		}
	}

	if got := gate.maxInFlight.Load(); got != 1 {
		t.Errorf("max operations in flight = %d, want 1", got)
	}
	if flashWins == 0 || conflicts == 0 {
		t.Errorf("flash wins = %d, conflicts = %d; want both above zero", flashWins, conflicts)
	}
	state := application.currentSnapshot()
	if state.Busy || state.LeftCount != wantLeft || state.RightCount != wantRight {
		t.Errorf("state = %+v, want idle with counts %d/%d (successful flashes since the last successful reset)", state, wantLeft, wantRight)
	}
}
