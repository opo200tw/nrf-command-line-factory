//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func exitedPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func TestProfileInUse(t *testing.T) {
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	self := strconv.Itoa(os.Getpid())

	cases := []struct {
		name string
		link string
		file string
		want bool
	}{
		{name: "live local process", link: host + "-" + self, want: true},
		{name: "exited process", link: host + "-" + strconv.Itoa(exitedPid(t))},
		{name: "other host", link: host + "-other-" + self},
		{name: "no separator", link: "garbage"},
		{name: "non-numeric pid", link: host + "-abc"},
		{name: "no lock"},
		{name: "regular file", file: host + "-" + self},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			lock := filepath.Join(dir, "SingletonLock")
			if tc.link != "" {
				if err := os.Symlink(tc.link, lock); err != nil {
					t.Fatal(err)
				}
			}
			if tc.file != "" {
				if err := os.WriteFile(lock, []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := profileInUse(dir); got != tc.want {
				t.Fatalf("profileInUse = %v, want %v", got, tc.want)
			}
		})
	}
}
