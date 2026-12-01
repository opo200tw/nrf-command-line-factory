package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	fakeOneJLink  = `{"type":"info","data":{"devices":[{"serialNumber":"FAKE-JLINK-0001","traits":{"jlink":true}}]}}` + "\n"
	fakeTwoJLinks = `{"type":"info","data":{"devices":[{"serialNumber":"FAKE-JLINK-000B","traits":{"jlink":true}},{"serialNumber":"FAKE-JLINK-000A","traits":{"jlink":true}}]}}` + "\n"
)

func TestFlashEndpointReportsJLinkCountErrors(t *testing.T) {
	cases := []struct {
		name        string
		list        string
		wantMessage string
		wantSettle  bool
	}{
		{"no J-Link", zeroDevices, "燒錄失敗：找不到 J-Link", true},
		{"several J-Links", fakeTwoJLinks, "燒錄失敗：找到多個 J-Link，請只保留一個：FAKE-JLINK-000A, FAKE-JLINK-000B", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateTemp(t)
			shortenJLinkSettle(t, 100*time.Millisecond, 10*time.Millisecond)
			runner := &scriptedListRunner{lists: []string{tc.list}}
			application := newApp("nrfutil", runner.run, true, "ready")
			application.projects[0].leftCount, application.projects[0].rightCount = 4, 7

			recorder := httptest.NewRecorder()
			application.handleFlash(recorder, flashRequest(t, "L", "app.hex", ":00000001FF\n"))

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			events := decodeEvents(t, recorder.Body.Bytes())
			last := events[len(events)-1]
			if last.Level != "error" || !last.Done || last.Success {
				t.Fatalf("last event = %+v", last)
			}
			if last.Message != tc.wantMessage {
				t.Errorf("message = %q, want %q", last.Message, tc.wantMessage)
			}
			if last.State == nil || last.State.LeftCount != 4 || last.State.RightCount != 7 || last.State.Busy {
				t.Errorf("state = %+v, want counts 4/7 unchanged and not busy", last.State)
			}
			if application.isBusy() {
				t.Error("still busy after the handler returned")
			}
			if got := runner.programN.Load(); got != 0 {
				t.Errorf("program calls = %d, want 0", got)
			}
			settled := false
			for _, event := range events {
				if strings.Contains(event.Message, settleNotice) {
					settled = true
				}
			}
			if settled != tc.wantSettle {
				t.Errorf("settle notice streamed = %v, want %v", settled, tc.wantSettle)
			}
		})
	}
}
