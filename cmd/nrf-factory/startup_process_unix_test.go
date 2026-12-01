//go:build !windows

package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type exitedApp struct {
	code   int
	stdout string
	stderr string
}

func runAppToExit(t *testing.T, env []string, limit time.Duration, args ...string) (*exec.Cmd, <-chan exitedApp) {
	t.Helper()
	cmd := exec.Command(buildApp(t), args...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(appTestEnv(t), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout := &syncBuffer{}
	stderr := &syncBuffer{}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })

	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	result := make(chan exitedApp, 1)
	go func() {
		var err error
		select {
		case err = <-waited:
		case <-time.After(limit):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-waited
			result <- exitedApp{code: -1, stdout: stdout.String(), stderr: stderr.String()}
			return
		}
		code := 0
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else if err != nil {
			code = -2
		}
		result <- exitedApp{code: code, stdout: stdout.String(), stderr: stderr.String()}
	}()
	return cmd, result
}

// appTestEnv is the environment for a launched app: the test's own, with the
// station config and the state directory pointed at empty per-test
// directories so the developer's real config, logs and markers are never read
// or written. Later entries override it.
func appTestEnv(t *testing.T) []string {
	t.Helper()
	return append(os.Environ(), configDirEnv+"="+t.TempDir(), "NRF_FACTORY_STATE_DIR="+t.TempDir())
}

// pinForProcessTest writes a station config pinning tool and returns its
// directory, for NRF_FACTORY_CONFIG_DIR. Writing it directly skips the
// -set-nrfutil header check, which a shell script cannot pass.
func pinForProcessTest(t *testing.T, tool string) string {
	t.Helper()
	sum, err := hashFile(tool)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := saveStationConfig(filepath.Join(dir, configFileName), stationConfig{NRFUtil: &pinnedNRFUtil{Path: tool, SHA256: sum}}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestPortInUseFailsBeforePreflight(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	addr := held.Addr().String()

	fakeDir := t.TempDir()
	marker := filepath.Join(fakeDir, "nrfutil-ran")
	script := filepath.Join(fakeDir, "nrfutil")
	writeScript(t, script, `echo "$*" >> "`+marker+`"
case "$1 $2" in
  "--version "*) echo "nrfutil 0.0.0-fake" ;;
  "device --version") echo "nrfutil-device 0.0.0-fake" ;;
  *) exit 2 ;;
esac
`)
	// A regressed binary runs preflight, which would otherwise find and run the host's JLinkExe.
	writeScript(t, filepath.Join(fakeDir, "JLinkExe"), "exit 0\n")

	_, result := runAppToExit(t, []string{
		"NRFUTIL_PATH=" + script,
		"PATH=" + fakeDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TMPDIR=" + t.TempDir(),
	}, 20*time.Second, "-dev", "-no-browser", "-addr", addr)
	got := <-result

	if got.code != 1 {
		t.Errorf("exit code = %d, want 1; stdout:\n%s\nstderr:\n%s", got.code, got.stdout, got.stderr)
	}
	want, _ := listenErrorMessage(addr, syscall.EADDRINUSE)
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr does not carry the port-in-use message %q:\n%s", want, got.stderr)
	}
	if calls, err := os.ReadFile(marker); err == nil {
		t.Errorf("nrfutil ran before the port-in-use error (preflight was not skipped); calls:\n%s", calls)
	}
}

// The console build must keep flag.ExitOnError's output and exit codes.
func TestFlagErrorsKeepTheFlagPackageBehaviour(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
	binary := buildApp(t)
	cases := []struct {
		arg       string
		wantCode  int
		wantStart string
	}{
		{"-h", 0, "Usage of " + binary + ":\n"},
		{"-nosuch", 2, "flag provided but not defined: -nosuch\nUsage of " + binary + ":\n"},
	}
	for _, tc := range cases {
		t.Run(tc.arg, func(t *testing.T) {
			_, result := runAppToExit(t, nil, 20*time.Second, tc.arg)
			got := <-result
			if got.code != tc.wantCode {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", got.code, tc.wantCode, got.stderr)
			}
			if !strings.HasPrefix(got.stderr, tc.wantStart) || !strings.Contains(got.stderr, "  -no-browser\n") {
				t.Errorf("stderr does not start with %q and list the flags:\n%s", tc.wantStart, got.stderr)
			}
			if got.stdout != "" {
				t.Errorf("stdout = %q, want empty", got.stdout)
			}
		})
	}
}

func TestStartupWritesTheURLToTheRunLog(t *testing.T) {
	app := startApp(t, "1")
	logs := filepath.Join(app.stateDir, "logs")
	want := "nRF Factory: " + app.base + "/#token=" + app.token

	var content []byte
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		entries, _ := os.ReadDir(logs)
		if len(entries) == 1 {
			content, _ = os.ReadFile(filepath.Join(logs, entries[0].Name()))
			if strings.Contains(string(content), want) {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no single run log in %s carries %q; entries %v, content:\n%s", logs, want, entries, content)
		}
	}

	toolLine := "工具檢查：nrfutil 來源：NRFUTIL_PATH；nrfutil：" + filepath.Join(app.fakeDir, "nrfutil") +
		" · nrfutil 0.0.0-fake；nrfutil device：nrfutil-device 0.0.0-fake；J-Link 軟體："
	if !strings.Contains(string(content), toolLine) {
		t.Errorf("run log lacks %q:\n%s", toolLine, content)
	}
	if strings.Count(string(content), "工具檢查") != 1 {
		t.Errorf("run log has %d tool check lines, want 1:\n%s", strings.Count(string(content), "工具檢查"), content)
	}
	if console := app.console.String(); strings.Contains(console, "工具檢查") {
		t.Errorf("console carries the tool check line:\n%s", console)
	}

	app.ctrlC()
	if code := app.waitExit(10 * time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0; console:\n%s", code, app.console.String())
	}
}

func TestCheckModeDoesNotServeOrOpenBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
	const deviceList = `"device list") echo '{"type":"info","data":{"devices":[{"serialNumber":"FAKE0001","traits":{"jlink":true}}]}}' ;;
  "device device-info") [ "$3 $4 $5" = "--serial-number FAKE0001 " ] || exit 3 ;;`
	cases := []struct {
		name     string
		device   string
		wantCode int
		want     []string
	}{
		{
			name: "all pass",
			device: `"device --version")
    if [ "$3" = "--json" ]; then
      echo '{"expectedVersion":{"version":"JLink_V9.24a"},"dependencies":[{"name":"JlinkARM","version":"JLink_V9.24a"}]}'
    else
      echo "nrfutil-device 2.8.0"
    fi ;;`,
			wantCode: 0,
			want: []string{
				"[INFO] 開發者模式：非生產設定",
				"[INFO] nrfutil 來源：NRFUTIL_PATH",
				"[PASS] nrfutil：{script} · nrfutil 8.0.0",
				"[PASS] nrfutil device：nrfutil-device 2.8.0",
				"[PASS] J-Link 軟體：V9.24a",
				"[INFO] J-Link 建議版本：V9.24a",
				"[PASS] J-Link：FAKE0001",
				"[PASS] J-Link 可連線，目標有回應",
				"檢查通過",
			},
		},
		{
			name:     "device command missing",
			device:   `"device --version") exit 1 ;;`,
			wantCode: 1,
			want: []string{
				"[INFO] 開發者模式：非生產設定",
				"[INFO] nrfutil 來源：NRFUTIL_PATH",
				"[PASS] nrfutil：{script} · nrfutil 8.0.0",
				"[FAIL] nrfutil device：缺少 nrfutil device command；請執行 nrfutil install device=" + testedDeviceVersion,
				"[FAIL] J-Link 軟體：無法檢查（nrfutil 未就緒）",
				"[FAIL] J-Link：無法檢查（nrfutil 未就緒）",
				"檢查未通過",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := probe.Addr().String()
			probe.Close()

			binDir := t.TempDir()
			browserMarker := filepath.Join(binDir, "browser-opened")
			profileDir := filepath.Join(t.TempDir(), "profile")
			script := filepath.Join(binDir, "nrfutil")
			writeScript(t, script, `case "$1 $2" in
  "--version "*) echo "nrfutil 8.0.0" ;;
  `+tc.device+`
  `+deviceList+`
  *) echo "fake nrfutil: unexpected $*" >&2; exit 2 ;;
esac
`)
			writeScript(t, filepath.Join(binDir, "JLinkExe"), "exit 0\n")
			for _, opener := range []string{"open", "xdg-open"} {
				writeScript(t, filepath.Join(binDir, opener), `echo "$*" >> "`+browserMarker+`"`+"\n")
			}

			cmd, result := runAppToExit(t, []string{
				"NRFUTIL_PATH=" + script,
				"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
				// appProfileDir creates this on every path that may start a browser.
				"NRF_FACTORY_PROFILE=" + profileDir,
				"TMPDIR=" + t.TempDir(),
			}, 20*time.Second, "-dev", "-check", "-addr", addr)

			listening := func() bool {
				conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
				if err != nil {
					return false
				}
				conn.Close()
				return true
			}
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			var got exitedApp
		wait:
			for {
				select {
				case got = <-result:
					break wait
				case <-ticker.C:
					if listening() {
						t.Errorf("during -check: %s accepted a connection; -check must not serve", addr)
						_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
						got = <-result
						break wait
					}
				}
			}
			if listening() {
				t.Errorf("after -check: %s accepted a connection", addr)
			}

			if got.code != tc.wantCode {
				t.Errorf("exit code = %d, want %d; stdout:\n%s\nstderr:\n%s", got.code, tc.wantCode, got.stdout, got.stderr)
			}
			want := strings.ReplaceAll(strings.Join(tc.want, "\n")+"\n", "{script}", script)
			if got.stdout != want {
				t.Errorf("stdout:\n%s\nwant:\n%s", got.stdout, want)
			}
			if _, err := os.Stat(profileDir); err == nil {
				t.Errorf("browser profile %s was created; -check reached the browser launch path", profileDir)
			}
			if opened, err := os.ReadFile(browserMarker); err == nil {
				t.Errorf("a browser was opened during -check: %s", opened)
			}
		})
	}
}

// ignoredNRFUtilPathEnv puts a working fake nrfutil and JLinkExe on PATH, pins
// that nrfutil in the station config (production mode does not adopt PATH),
// and points NRFUTIL_PATH at a second script that only records that it ran.
func ignoredNRFUtilPathEnv(t *testing.T) (env []string, onPath, envMarker string) {
	t.Helper()
	binDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	onPath = filepath.Join(binDir, "nrfutil")
	writeScript(t, onPath, `case "$1 $2" in
  "--version "*) echo "nrfutil 8.0.0" ;;
  "device --version")
    if [ "$3" = "--json" ]; then
      echo '{"expectedVersion":{"version":"JLink_V9.24a"},"dependencies":[{"name":"JlinkARM","version":"JLink_V9.24a"}]}'
    else
      echo "nrfutil-device 2.8.0"
    fi ;;
  "device list") echo '{"type":"info","data":{"devices":[{"serialNumber":"FAKE0001","traits":{"jlink":true}}]}}' ;;
  "device device-info") echo "Error: Failed to configure Coresight (LOW_VOLTAGE)" >&2; exit 1 ;;
  *) echo "fake nrfutil: unexpected $*" >&2; exit 2 ;;
esac
`)
	writeScript(t, filepath.Join(binDir, "JLinkExe"), "exit 0\n")
	envDir := t.TempDir()
	envMarker = filepath.Join(envDir, "env-nrfutil-ran")
	envScript := filepath.Join(envDir, "nrfutil")
	writeScript(t, envScript, `echo "$*" >> "`+envMarker+`"
exit 2
`)
	env = []string{
		configDirEnv + "=" + pinForProcessTest(t, onPath),
		"NRFUTIL_PATH=" + envScript,
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"NRF_FACTORY_PROFILE=" + filepath.Join(t.TempDir(), "profile"),
		"TMPDIR=" + t.TempDir(),
	}
	return env, onPath, envMarker
}

func TestCheckModeIgnoresNRFUtilPathWithoutDev(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
	env, onPath, envMarker := ignoredNRFUtilPathEnv(t)

	_, result := runAppToExit(t, env, 20*time.Second, "-check")
	got := <-result

	if got.code != 0 {
		t.Errorf("exit code = %d, want 0; stdout:\n%s\nstderr:\n%s", got.code, got.stdout, got.stderr)
	}
	want := strings.Join([]string{
		"[INFO] 已忽略 NRFUTIL_PATH（需 -dev）",
		"[INFO] nrfutil 來源：釘選（設定檔）",
		"[PASS] nrfutil：" + onPath + " · nrfutil 8.0.0",
		"[PASS] nrfutil device：nrfutil-device 2.8.0",
		"[PASS] J-Link 軟體：V9.24a",
		"[INFO] J-Link 建議版本：V9.24a",
		"[PASS] J-Link：FAKE0001",
		"[INFO] J-Link 可連線，但目標沒有回應（沒接板子、板子沒上電，或 J-Link 正被其他程式使用時會這樣）",
		"檢查通過",
	}, "\n") + "\n"
	if got.stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", got.stdout, want)
	}
	if calls, err := os.ReadFile(envMarker); err == nil {
		t.Errorf("the NRFUTIL_PATH nrfutil ran without -dev; calls:\n%s", calls)
	}
}

func TestServerWithoutDevIgnoresNRFUtilPathAndRefusesToolUpload(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
	env, _, envMarker := ignoredNRFUtilPathEnv(t)

	cmd := exec.Command(buildApp(t), "-no-browser", "-addr", "127.0.0.1:0")
	cmd.Dir = t.TempDir()
	cmd.Env = append(appTestEnv(t), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout := &syncBuffer{}
	stderr := &syncBuffer{}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})

	var printed string
	for deadline := time.Now().Add(20 * time.Second); printed == ""; {
		for _, line := range strings.Split(stdout.String(), "\n") {
			if rest, ok := strings.CutPrefix(line, "nRF Factory: "); ok {
				printed = strings.TrimSpace(rest)
			}
		}
		if printed == "" {
			if time.Now().After(deadline) {
				t.Fatalf("app did not print its URL; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	base, token := splitPrintedURL(t, printed)

	if !strings.Contains(stdout.String(), ignoredNRFUtilPath+"\n") {
		t.Errorf("stdout does not report the ignored NRFUTIL_PATH:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), devModeNotice) {
		t.Errorf("stdout announces developer mode without -dev:\n%s", stdout.String())
	}

	response, err := getWithToken(base, token, "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	var state snapshot
	err = json.NewDecoder(response.Body).Decode(&state)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if state.DevMode {
		t.Error("devMode = true without -dev")
	}
	if len(state.ToolWarnings) != 1 || state.ToolWarnings[0] != ignoredNRFUtilPath {
		t.Errorf("toolWarnings = %q, want [%q]", state.ToolWarnings, ignoredNRFUtilPath)
	}

	request, err := http.NewRequest(http.MethodPost, base+"/api/tool", strings.NewReader("not a real nrfutil"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", base)
	request.Header.Set(sessionTokenHeader, token)
	request.Header.Set("Content-Type", "application/octet-stream")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var apiErr struct {
		Error string `json:"error"`
	}
	err = json.NewDecoder(response.Body).Decode(&apiErr)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusForbidden || apiErr.Error != toolUploadDevOnlyText {
		t.Errorf("POST /api/tool = %d %q, want %d %q", response.StatusCode, apiErr.Error, http.StatusForbidden, toolUploadDevOnlyText)
	}

	if calls, err := os.ReadFile(envMarker); err == nil {
		t.Errorf("the NRFUTIL_PATH nrfutil ran without -dev; calls:\n%s", calls)
	}
}
