package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// fakeNRFUtilSource is a compiled stand-in for nrfutil: -set-nrfutil checks the
// executable header, which a shell script cannot pass.
const fakeNRFUtilSource = `package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	switch args := strings.Join(os.Args[1:], " "); {
	case args == "--version":
		fmt.Println("nrfutil 9.9.9-fake")
	case strings.HasPrefix(args, "device --version"):
		fmt.Println("nrfutil-device 9.9.9-fake")
	default:
		os.Exit(2)
	}
}
`

var (
	buildFakeOnce sync.Once
	builtFakePath string
	buildFakeErr  error
)

func buildFakeNRFUtil(t *testing.T) string {
	t.Helper()
	buildFakeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "nrf-factory-fake-nrfutil-")
		if err != nil {
			buildFakeErr = err
			return
		}
		source := filepath.Join(dir, "fake.go")
		if err := os.WriteFile(source, []byte(fakeNRFUtilSource), 0o600); err != nil {
			buildFakeErr = err
			return
		}
		name := "nrfutil"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		builtFakePath = filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", builtFakePath, source)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			buildFakeErr = errors.New("go build fake nrfutil: " + err.Error() + "\n" + string(out))
		}
	})
	if buildFakeErr != nil {
		t.Fatal(buildFakeErr)
	}
	return builtFakePath
}

func TestBuildFakeNRFUtilReportsFakeVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the fake nrfutil; skipped with -short")
	}
	tool := buildFakeNRFUtil(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--version"}, "nrfutil 9.9.9-fake\n"},
		{[]string{"device", "--version"}, "nrfutil-device 9.9.9-fake\n"},
	} {
		out, err := exec.Command(tool, tc.args...).Output()
		if err != nil {
			t.Fatalf("%s %q: %v", tool, tc.args, err)
		}
		if string(out) != tc.want {
			t.Errorf("%q output = %q, want %q", tc.args, out, tc.want)
		}
	}
}
