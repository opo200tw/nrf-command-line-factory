package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	fakeCoreAnswer = `if [ "$1" = "--version" ]; then
  echo "nrfutil 0.0.0-fake"
  exit 0
fi
`
	fakeDeviceAnswer = `if [ "$1" = "device" ] && [ "$2" = "--version" ] && [ "$3" = "--json" ]; then
  echo '{"dependencies":[{"expectedVersion":{"version":"JLink_V1.23a"},"name":"JlinkARM","version":"JLink_V1.23a"}]}'
  exit 0
fi
if [ "$1" = "device" ] && [ "$2" = "--version" ]; then
  echo "nrfutil-device 0.0.0-fake"
  exit 0
fi
`
)

// isolatePreflight points PATH and the J-Link install globs at empty temp dirs
// so no real nrfutil or JLinkExe on the host can be found or executed.
func isolatePreflight(t *testing.T) (jlinkRoot string) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	jlinkRoot = t.TempDir()
	previous := jLinkSearchGlobs
	jLinkSearchGlobs = []string{filepath.Join(jlinkRoot, "JLink*", "JLinkExe")}
	t.Cleanup(func() { jLinkSearchGlobs = previous })
	return jlinkRoot
}

func writeFakeNRFUtil(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nrfutil")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPreflightWithoutNRFUtil(t *testing.T) {
	isolatePreflight(t)
	status := preflight(passthroughNRFUtilEnv(), "nrfutil")
	if status.ready || status.deviceVersion != "" {
		t.Errorf("status = %+v, want neither ready nor a device version", status)
	}
	if want := "找不到 nrfutil"; status.message != want {
		t.Errorf("message = %q, want %q", status.message, want)
	}
}

func TestPreflightWithFakeNRFUtil(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake nrfutil is a /bin/sh script, which Windows cannot execute")
	}
	cases := []struct {
		name              string
		body              string
		installJLink      bool
		wantReady         bool
		wantDeviceVersion bool
		wantMessage       string
		wantContains      []string
	}{
		{
			name:        "nrfutil fails to run",
			body:        "",
			wantMessage: nrfutilCannotRunText,
		},
		{
			name:        "device command not installed",
			body:        fakeCoreAnswer,
			wantMessage: "缺少 nrfutil device 命令",
		},
		{
			name:              "J-Link not installed",
			body:              fakeCoreAnswer + fakeDeviceAnswer,
			wantDeviceVersion: true,
			wantContains:      []string{"找不到 SEGGER J-Link", "V1.23a"},
		},
		{
			name:              "ready",
			body:              fakeCoreAnswer + fakeDeviceAnswer,
			installJLink:      true,
			wantReady:         true,
			wantDeviceVersion: true,
			wantMessage:       "nrfutil 0.0.0-fake · nrfutil-device 0.0.0-fake · SEGGER J-Link V1.23a OK",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jlinkRoot := isolatePreflight(t)
			if tc.installJLink {
				dir := filepath.Join(jlinkRoot, "JLink_V123")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "JLinkExe"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			status := preflight(passthroughNRFUtilEnv(), writeFakeNRFUtil(t, tc.body))

			if status.ready != tc.wantReady || (status.deviceVersion != "") != tc.wantDeviceVersion {
				t.Errorf("ready = %v, device version = %q; want %v, a device version %v (message %q)",
					status.ready, status.deviceVersion, tc.wantReady, tc.wantDeviceVersion, status.message)
			}
			if tc.wantMessage != "" && status.message != tc.wantMessage {
				t.Errorf("message = %q, want %q", status.message, tc.wantMessage)
			}
			for _, part := range tc.wantContains {
				if !strings.Contains(status.message, part) {
					t.Errorf("message %q does not contain %q", status.message, part)
				}
			}
		})
	}
}
