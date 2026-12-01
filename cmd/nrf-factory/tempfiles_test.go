package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRemoveStaleFirmware(t *testing.T) {
	now := time.Now()
	const age = time.Hour
	old := now.Add(-2 * age)
	fresh := now.Add(-age / 2)

	writeFile := func(t *testing.T, path string, mtime time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(":00000001FF\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name string
		// setup creates entries in dir and returns the paths that must
		// still exist and the paths that must be gone afterwards.
		setup       func(t *testing.T, dir string) (kept, removed []string)
		missingDir  bool
		subdir      string
		wantRemoved int
	}{
		{
			name: "old matching files are removed",
			setup: func(t *testing.T, dir string) ([]string, []string) {
				a := filepath.Join(dir, "nrf-factory-123.hex")
				b := filepath.Join(dir, "nrf-factory-456.hex")
				writeFile(t, a, old)
				writeFile(t, b, old)
				return nil, []string{a, b}
			},
			wantRemoved: 2,
		},
		{
			name: "fresh matching file is kept",
			setup: func(t *testing.T, dir string) ([]string, []string) {
				p := filepath.Join(dir, "nrf-factory-789.hex")
				writeFile(t, p, fresh)
				return []string{p}, nil
			},
			wantRemoved: 0,
		},
		{
			name: "old files with other names are kept",
			setup: func(t *testing.T, dir string) ([]string, []string) {
				var kept []string
				for _, name := range []string{"other.hex", "nrf-factory-nrfutil", "nrf-factory-x.txt"} {
					p := filepath.Join(dir, name)
					writeFile(t, p, old)
					kept = append(kept, p)
				}
				return kept, nil
			},
			wantRemoved: 0,
		},
		{
			name: "old matching directory is kept",
			setup: func(t *testing.T, dir string) ([]string, []string) {
				p := filepath.Join(dir, "nrf-factory-dir.hex")
				if err := os.Mkdir(p, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
				return []string{p}, nil
			},
			wantRemoved: 0,
		},
		{
			name: "old matching symlink and its target are kept",
			setup: func(t *testing.T, dir string) ([]string, []string) {
				target := filepath.Join(t.TempDir(), "target.hex")
				writeFile(t, target, old)
				link := filepath.Join(dir, "nrf-factory-link.hex")
				if err := os.Symlink(target, link); err != nil {
					t.Skipf("cannot create symlink: %v", err)
				}
				return []string{link, target}, nil
			},
			wantRemoved: 0,
		},
		{
			name:        "missing directory returns zero",
			missingDir:  true,
			wantRemoved: 0,
		},
		{
			// A temp path can contain glob metacharacters, e.g. a Windows
			// user name with brackets.
			name:   "directory name with glob metacharacters",
			subdir: "user[1]",
			setup: func(t *testing.T, dir string) ([]string, []string) {
				p := filepath.Join(dir, "nrf-factory-123.hex")
				writeFile(t, p, old)
				return nil, []string{p}
			},
			wantRemoved: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.subdir != "" {
				dir = filepath.Join(dir, tt.subdir)
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			var kept, removed []string
			if tt.missingDir {
				dir = filepath.Join(dir, "does-not-exist")
			} else {
				kept, removed = tt.setup(t, dir)
			}

			if got := removeStaleFirmware(dir, age, now); got != tt.wantRemoved {
				t.Errorf("removeStaleFirmware() = %d, want %d", got, tt.wantRemoved)
			}
			for _, p := range kept {
				if _, err := os.Lstat(p); err != nil {
					t.Errorf("%s should be kept: %v", filepath.Base(p), err)
				}
			}
			for _, p := range removed {
				if _, err := os.Lstat(p); !os.IsNotExist(err) {
					t.Errorf("%s should be removed, Lstat err = %v", filepath.Base(p), err)
				}
			}
		})
	}
}
