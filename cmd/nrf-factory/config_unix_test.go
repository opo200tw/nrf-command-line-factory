//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
}

// chmodForTest restores the mode in cleanup so t.TempDir can remove the tree.
func chmodForTest(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

func TestUnreadableConfigIsBrokenNotMissing(t *testing.T) {
	skipIfRoot(t)
	f := newResolveFixture(t, true, false, true)
	configPath := pinnedConfig(t, f.pinned)
	chmodForTest(t, configPath, 0)

	if _, err := loadStationConfig(configPath); !errors.Is(err, errConfigInvalid) {
		t.Fatalf("loadStationConfig(mode 000) error = %v, want errConfigInvalid", err)
	}
	for _, dev := range []bool{false, true} {
		choice := resolveNRFUtil(dev, configPath)
		if choice.block != nrfutilConfigInvalidText || choice.command != "" {
			t.Errorf("dev=%v: choice = %+v, want block %q", dev, choice, nrfutilConfigInvalidText)
		}
	}
}

func TestPinnedFileThatCannotBeCheckedFailsClosed(t *testing.T) {
	skipIfRoot(t)
	cases := []struct {
		name    string
		corrupt func(t *testing.T, pinned string) string
	}{
		{"pinned file unreadable", func(t *testing.T, pinned string) string {
			configPath := pinnedConfig(t, pinned)
			chmodForTest(t, pinned, 0)
			return configPath
		}},
		{"parent dir not searchable", func(t *testing.T, pinned string) string {
			configPath := pinnedConfig(t, pinned)
			chmodForTest(t, filepath.Dir(pinned), 0)
			return configPath
		}},
		{"a path element is a regular file", func(t *testing.T, pinned string) string {
			sum, err := hashFile(pinned)
			if err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(t.TempDir(), configFileName)
			pin := pinnedNRFUtil{Path: filepath.Join(pinned, nrfutilBinaryName()), SHA256: sum}
			if err := saveStationConfig(configPath, stationConfig{NRFUtil: &pin}); err != nil {
				t.Fatal(err)
			}
			return configPath
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, dev := range []bool{false, true} {
				f := newResolveFixture(t, true, false, true)
				choice := resolveNRFUtil(dev, tc.corrupt(t, f.pinned))
				if choice.block != nrfutilReplacedText || choice.command != "" || len(choice.warnings) != 0 {
					t.Errorf("dev=%v: choice = %+v, want block %q and no fallback", dev, choice, nrfutilReplacedText)
				}
			}
		})
	}
}
