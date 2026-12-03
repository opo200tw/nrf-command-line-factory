package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

const fakeLauncherConfigEnv = "NRF_FACTORY_FAKE_LAUNCHER"

// fakeLauncherSource imitates the nrfutil launcher 1.4.0 against NRFUTIL_HOME:
// a fake package file holds the version it installs, and bin/ holds one file
// per installed component whose content is the version it reports.
const fakeLauncherSource = `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type answer struct {
	Output string ` + "`json:\"output\"`" + `
	Exit   int    ` + "`json:\"exit\"`" + `
}

type config struct {
	Log         string            ` + "`json:\"log\"`" + `
	Preamble    []string          ` + "`json:\"preamble\"`" + `
	DelayMs     map[string]int    ` + "`json:\"delayMs\"`" + `
	Fail        map[string]bool   ` + "`json:\"fail\"`" + `
	Block       map[string]bool   ` + "`json:\"block\"`" + `
	StartedFile map[string]string ` + "`json:\"startedFile\"`" + `
	MakeDirs    map[string]string ` + "`json:\"makeDirs\"`" + `
	WaitFile    map[string]string ` + "`json:\"waitFile\"`" + `
	SkipInstall bool              ` + "`json:\"skipInstall\"`" + `
	Answers     map[string]answer ` + "`json:\"answers\"`" + `
}

type call struct {
	Args         []string ` + "`json:\"args\"`" + `
	Home         string   ` + "`json:\"home\"`" + `
	Bootstrap    string   ` + "`json:\"bootstrap\"`" + `
	BootstrapSet bool     ` + "`json:\"bootstrapSet\"`" + `
	Pid          int      ` + "`json:\"pid\"`" + `
}

func step(args []string) string {
	switch strings.Join(args, " ") {
	case "--version":
		return "version"
	case "device --version":
		return "device-version"
	}
	if len(args) == 3 && args[0] == "install" && args[1] == "--tarball" {
		return "install"
	}
	return "other"
}

func behave(cfg config, name string) {
	if path := cfg.StartedFile[name]; path != "" {
		_ = os.WriteFile(path, nil, 0o600)
	}
	if path := cfg.MakeDirs[name]; path != "" {
		_ = os.MkdirAll(filepath.Join(path, "keep"), 0o700)
	}
	if ms := cfg.DelayMs[name]; ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	if path := cfg.WaitFile[name]; path != "" {
		for deadline := time.Now().Add(10 * time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(path); err == nil {
				break
			}
		}
	}
	if cfg.Block[name] {
		time.Sleep(time.Hour)
	}
	if cfg.Fail[name] {
		fmt.Println("fake launcher: " + name + " failed")
		os.Exit(1)
	}
}

func firstLine(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0]), nil
}

func main() {
	var cfg config
	if path := os.Getenv("` + fakeLauncherConfigEnv + `"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &cfg)
		}
	}
	args := os.Args[1:]
	home := os.Getenv("NRFUTIL_HOME")
	bootstrap, bootstrapSet := os.LookupEnv("NRFUTIL_BOOTSTRAP_TARBALL_PATH")
	if cfg.Log != "" {
		if f, err := os.OpenFile(cfg.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			line, _ := json.Marshal(call{Args: args, Home: home, Bootstrap: bootstrap, BootstrapSet: bootstrapSet, Pid: os.Getpid()})
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	if home == "" {
		fmt.Println("fake launcher: NRFUTIL_HOME is not set")
		os.Exit(5)
	}
	bin := filepath.Join(home, "bin")
	core := filepath.Join(bin, "core-version")
	if _, err := os.Stat(core); err != nil {
		behave(cfg, "bootstrap")
		if bootstrap == "" {
			fmt.Println("fake launcher: would fetch the latest nRF Util core from the network")
			os.Exit(4)
		}
		_ = os.MkdirAll(filepath.Join(home, "bootstrap"), 0o700)
		version, err := firstLine(bootstrap)
		if err != nil {
			fmt.Println("Error: Failed to extract bootstrap tarball")
			os.Exit(1)
		}
		_ = os.MkdirAll(bin, 0o700)
		_ = os.WriteFile(core, []byte(version+"\n"), 0o600)
	}
	name := step(args)
	behave(cfg, name)
	switch name {
	case "version":
		for _, line := range cfg.Preamble {
			fmt.Println(line)
		}
		version, _ := firstLine(core)
		fmt.Printf("nrfutil %s (fake 2026-04-21)\ncommit-hash: fake\n", version)
	case "device-version":
		for _, line := range cfg.Preamble {
			fmt.Println(line)
		}
		version, err := firstLine(filepath.Join(bin, "device-version"))
		if err != nil {
			fmt.Println("Error: nrfutil command \x60device\x60 not found.")
			fmt.Println("fake launcher: install it first")
			os.Exit(1)
		}
		fmt.Printf("nrfutil-device %s (fake 2026-06-30)\ncommit-hash: fake\n", version)
	case "install":
		version, err := firstLine(args[2])
		if err != nil {
			fmt.Println("fake launcher: cannot read the tarball")
			os.Exit(1)
		}
		if cfg.SkipInstall {
			return
		}
		_ = os.WriteFile(filepath.Join(bin, "device-version"), []byte(version+"\n"), 0o600)
	default:
		joined, best := strings.Join(args, " "), ""
		for key := range cfg.Answers {
			if (joined == key || strings.HasPrefix(joined, key+" ")) && len(key) > len(best) {
				best = key
			}
		}
		if best == "" {
			os.Exit(2)
		}
		fmt.Print(cfg.Answers[best].Output)
		os.Exit(cfg.Answers[best].Exit)
	}
}
`

type fakeLauncherAnswer struct {
	Output string `json:"output"`
	Exit   int    `json:"exit"`
}

// Answers are matched against the joined arguments by the longest key that is
// the whole argument list or a prefix of it ending at an argument boundary.
type fakeLauncherConfig struct {
	Log         string                        `json:"log"`
	Preamble    []string                      `json:"preamble,omitempty"`
	DelayMs     map[string]int                `json:"delayMs,omitempty"`
	Fail        map[string]bool               `json:"fail,omitempty"`
	Block       map[string]bool               `json:"block,omitempty"`
	StartedFile map[string]string             `json:"startedFile,omitempty"`
	MakeDirs    map[string]string             `json:"makeDirs,omitempty"`
	WaitFile    map[string]string             `json:"waitFile,omitempty"`
	SkipInstall bool                          `json:"skipInstall,omitempty"`
	Answers     map[string]fakeLauncherAnswer `json:"answers,omitempty"`
}

// stationAnswers lets an installed fake launcher pass the tool check and
// -check against one fake J-Link whose target does not answer.
func stationAnswers() map[string]fakeLauncherAnswer {
	return map[string]fakeLauncherAnswer{
		"device --version --json": {Output: `{"expectedVersion":{"version":"JLink_V9.24a"},"dependencies":[{"name":"JlinkARM","version":"JLink_V9.24a"}]}` + "\n"},
		"device list":             {Output: `{"type":"info","data":{"devices":[{"serialNumber":"FAKE0001","traits":{"jlink":true}}]}}` + "\n"},
		"device device-info":      {Output: "Error: Failed to configure Coresight (LOW_VOLTAGE)\n", Exit: 1},
	}
}

type fakeLauncherCall struct {
	Args         []string `json:"args"`
	Home         string   `json:"home"`
	Bootstrap    string   `json:"bootstrap"`
	BootstrapSet bool     `json:"bootstrapSet"`
	Pid          int      `json:"pid"`
}

var (
	buildLauncherOnce sync.Once
	builtLauncherPath string
	buildLauncherErr  error
)

func buildFakeLauncher(t *testing.T) string {
	t.Helper()
	buildLauncherOnce.Do(func() {
		dir, err := os.MkdirTemp("", "nrf-factory-fake-launcher-")
		if err != nil {
			buildLauncherErr = err
			return
		}
		source := filepath.Join(dir, "launcher.go")
		if err := os.WriteFile(source, []byte(fakeLauncherSource), 0o600); err != nil {
			buildLauncherErr = err
			return
		}
		name := "nrfutil"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		builtLauncherPath = filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", builtLauncherPath, source)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			buildLauncherErr = errors.New("go build fake launcher: " + err.Error() + "\n" + string(out))
		}
	})
	if buildLauncherErr != nil {
		t.Fatal(buildLauncherErr)
	}
	return builtLauncherPath
}

func writeFakeLauncherConfig(t *testing.T, path string, config fakeLauncherConfig) {
	t.Helper()
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFakeLauncherCalls(t *testing.T, path string) []fakeLauncherCall {
	t.Helper()
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var calls []fakeLauncherCall
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var c fakeLauncherCall
		if err := json.Unmarshal(scanner.Bytes(), &c); err != nil {
			t.Fatalf("call log line %q: %v", scanner.Text(), err)
		}
		calls = append(calls, c)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return calls
}
