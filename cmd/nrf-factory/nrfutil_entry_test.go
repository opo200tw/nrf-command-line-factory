package main

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestStateDirIsAbsolute(t *testing.T) {
	chdirForTest(t, t.TempDir())
	t.Setenv("NRF_FACTORY_STATE_DIR", filepath.Join("relative", "state"))
	dir, err := stateDir()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(dir) || filepath.Base(dir) != "state" {
		t.Errorf("stateDir = %q, want an absolute path ending in the given one", dir)
	}
}

func TestPackageHashesMissing(t *testing.T) {
	for _, tc := range []struct {
		launcher, core, device string
		want                   bool
	}{
		{"", "", "", false},
		{"l", "c", "d", false},
		{"l", "", "d", true},
		{"l", "c", "", true},
		{"l", "", "", true},
	} {
		if got := packageHashesMissing(tc.launcher, tc.core, tc.device); got != tc.want {
			t.Errorf("packageHashesMissing(%q, %q, %q) = %v, want %v", tc.launcher, tc.core, tc.device, got, tc.want)
		}
	}
}

func TestLinePrefixWriterPrefixesEveryLine(t *testing.T) {
	var out bytes.Buffer
	w := linePrefixWriter{"[INFO] ", &out}
	_, _ = w.Write([]byte("one\ntwo\n"))
	if got, want := out.String(), "[INFO] one\n[INFO] two\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDevVersionNotice(t *testing.T) {
	want := pinnedNRFUtilVersions()
	pinned := toolStatus{coreVersion: "nrfutil " + want.core + " (x)", deviceVersion: "nrfutil-device " + want.device + " (x)"}
	if got := devVersionNotice(pinned); got != "" {
		t.Errorf("pinned versions: notice %q, want none", got)
	}
	if got := devVersionNotice(toolStatus{}); got != "" {
		t.Errorf("no version: notice %q, want none", got)
	}
	other := toolStatus{coreVersion: "nrfutil 9.0.0", deviceVersion: "nrfutil-device 2.8.0"}
	if got := devVersionNotice(other); got != "開發者模式不比對 nRF Util 版本：實際為 core 9.0.0、device 2.8.0，固定版本為 "+want.label() {
		t.Errorf("notice = %q", got)
	}
}
