//go:build !windows

package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestUploadedToolIsPrivate(t *testing.T) {
	isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus { return toolStatus{ready: true} }

	recorder := uploadTool(t, application, fakeToolBinary())
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	path := decodeState(t, recorder).Command
	for _, p := range []string{path, filepath.Dir(path)} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("%s permissions = %o, want 700", p, got)
		}
		if !ownedByCurrentUser(info) {
			t.Errorf("%s is not owned by the current user", p)
		}
	}
}
