package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFlashWhileBusyReportsBusy(t *testing.T) {
	isolateTemp(t)
	runner := func(context.Context, string, []string, io.Writer) error {
		t.Error("nrfutil ran while busy")
		return nil
	}
	application := newApp("nrfutil", runner, true, "ready")
	gen, ok := application.beginFlash()
	if !ok {
		t.Fatal("could not start flash")
	}
	defer application.clearBusy(gen)

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, flashRequest(t, "L", "app.hex", ":00000001FF\n"))

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	if got, want := decodeAPIError(t, recorder), "已有燒錄工作進行中"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}
