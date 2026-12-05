//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// copyFakeNRFUtil gives each test its own copy, resolved to its real path.
func copyFakeNRFUtil(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(buildFakeNRFUtil(t))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "nrfutil")
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func skipProcessTestIfShort(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and runs the real binary; skipped with -short")
	}
}

func TestSetAndUnsetNRFUtilProcess(t *testing.T) {
	release := newFakeRelease(t)
	tool := release.standalone()
	link := filepath.Join(t.TempDir(), "nrfutil-link")
	if err := os.Symlink(tool, link); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(t.TempDir(), "cfg")
	env := release.env(configDirEnv+"="+configDir, "NRFUTIL_HOME="+t.TempDir(), "NRFUTIL_BOOTSTRAP_TARBALL_PATH="+filepath.Join(t.TempDir(), "external.tar.gz"))
	sum, err := hashFile(tool)
	if err != nil {
		t.Fatal(err)
	}

	_, result := runBinaryToExit(t, release.binary, env, 30*time.Second, "-set-nrfutil", link)
	got := <-result
	if got.code != 0 {
		t.Fatalf("-set-nrfutil exit code = %d; stdout:\n%s\nstderr:\n%s", got.code, got.stdout, got.stderr)
	}
	want := ignoredNRFUtilHome + "\n" +
		nrfutilInstallStartPrefix + pinnedNRFUtilVersions().label() + "（" + nrfutilReasonFirstInstall + "）\n" +
		nrfutilInstallResultPrefix + "完成\n" +
		nrfutilInstalledNotice() + "\n" +
		"已設定 nrfutil：" + tool + "\nSHA-256：" + sum + "\n版本：nrfutil " + testedCoreVersion + " (fake 2026-04-21)\n"
	if got.stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", got.stdout, want)
	}
	if _, err := os.Stat(release.marker()); err != nil {
		t.Errorf("-set-nrfutil did not finish the install: %v", err)
	}
	release.assertEveryCallDedicated()
	configPath := filepath.Join(configDir, configFileName)
	config, err := loadStationConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if config.NRFUtil == nil || config.NRFUtil.Path != tool || config.NRFUtil.SHA256 != sum {
		t.Fatalf("config pin = %+v, want the link target %q", config.NRFUtil, tool)
	}
	for path, mode := range map[string]os.FileMode{configDir: 0o700, configPath: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s mode = %v, want %v", path, info.Mode().Perm(), mode)
		}
	}

	_, result = runAppToExit(t, env, 20*time.Second, "-unset-nrfutil")
	got = <-result
	if got.code != 0 || got.stdout != "已清除設定的 nrfutil\n" {
		t.Errorf("-unset-nrfutil = %d %q, stderr %q", got.code, got.stdout, got.stderr)
	}
	if config, err := loadStationConfig(configPath); err != nil || config.NRFUtil != nil {
		t.Errorf("after -unset-nrfutil: %+v, %v", config.NRFUtil, err)
	}

	_, result = runAppToExit(t, env, 20*time.Second, "-unset-nrfutil")
	got = <-result
	if got.code != 0 || got.stdout != "沒有設定 nrfutil，不需清除\n" {
		t.Errorf("second -unset-nrfutil = %d %q, stderr %q", got.code, got.stdout, got.stderr)
	}
}

func TestSetNRFUtilProcessFailuresWriteNothing(t *testing.T) {
	skipProcessTestIfShort(t)
	scriptDir := t.TempDir()
	script := filepath.Join(scriptDir, "nrfutil")
	writeScript(t, script, `echo "nrfutil 9.9.9-fake"`+"\n")
	cases := []struct {
		name     string
		args     []string
		wantCode int
		want     string
	}{
		{"shell script", []string{"-set-nrfutil", script}, 1, "未設定 nrfutil：不是 nrfutil 執行檔"},
		{"missing file", []string{"-set-nrfutil", filepath.Join(scriptDir, "absent")}, 1, "未設定 nrfutil：找不到檔案：" + filepath.Join(scriptDir, "absent") + "\n"},
		{"empty path", []string{"-set-nrfutil="}, 1, "未設定 nrfutil：請提供 nrfutil 的路徑"},
		{"with -check", []string{"-check", "-set-nrfutil", script}, 2, "用法錯誤：-check、-set-nrfutil 不能同時使用"},
		{"with -version", []string{"-version", "-set-nrfutil", script}, 2, "用法錯誤：-version、-set-nrfutil 不能同時使用"},
		{"unset with -check", []string{"-unset-nrfutil", "-check"}, 2, "用法錯誤：-check、-unset-nrfutil 不能同時使用"},
		{"set and unset", []string{"-unset-nrfutil", "-set-nrfutil", script}, 2, "用法錯誤：-set-nrfutil、-unset-nrfutil 不能同時使用"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configDir := filepath.Join(t.TempDir(), "cfg")
			_, result := runAppToExit(t, []string{configDirEnv + "=" + configDir, "TMPDIR=" + t.TempDir()}, 20*time.Second, tc.args...)
			got := <-result
			if got.code != tc.wantCode {
				t.Errorf("exit code = %d, want %d; stdout:\n%s\nstderr:\n%s", got.code, tc.wantCode, got.stdout, got.stderr)
			}
			if !strings.HasPrefix(got.stderr, tc.want) || got.stdout != "" {
				t.Errorf("stdout %q, stderr %q; want stderr starting with %q", got.stdout, got.stderr, tc.want)
			}
			if _, err := os.Stat(configDir); err == nil {
				t.Error("the config dir was created")
			}
		})
	}
}

func TestUnsetNRFUtilFalseCountsAsNotGiven(t *testing.T) {
	skipProcessTestIfShort(t)
	configDir := filepath.Join(t.TempDir(), "cfg")
	_, result := runAppToExit(t, []string{configDirEnv + "=" + configDir, "TMPDIR=" + t.TempDir()}, 20*time.Second, "-unset-nrfutil=false", "-version")
	got := <-result
	if got.code != 0 || !strings.HasPrefix(got.stdout, "nRF Factory ") || got.stderr != "" {
		t.Errorf("-unset-nrfutil=false -version = %d, stdout %q, stderr %q; want the version", got.code, got.stdout, got.stderr)
	}
	if _, err := os.Stat(configDir); err == nil {
		t.Error("the config dir was created")
	}
}

// markerNRFUtil writes a fake nrfutil script that records every call in its
// marker file and answers enough for preflight and detect to pass.
func markerNRFUtil(t *testing.T) (script, marker string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(dir, "ran")
	script = filepath.Join(dir, "nrfutil")
	writeScript(t, script, `echo "$*" >> "`+marker+`"
case "$1 $2" in
  "--version "*) echo "nrfutil 8.0.0" ;;
  "device --version")
    if [ "$3" = "--json" ]; then
      echo '{"expectedVersion":{"version":"JLink_V9.24a"},"dependencies":[{"name":"JlinkARM","version":"JLink_V9.24a"}]}'
    else
      echo "nrfutil-device 2.8.0"
    fi ;;
  "device list") echo '{"type":"info","data":{"devices":[{"serialNumber":"FAKE0001","traits":{"jlink":true}}]}}' ;;
  "device device-info") echo "Error: Failed to configure Coresight (LOW_VOLTAGE)" >&2; exit 1 ;;
  *) exit 2 ;;
esac
`)
	return script, marker
}

// fakeJLinkPath returns a PATH value whose first entry holds a fake JLinkExe,
// so preflight never reaches a J-Link install on the host.
func fakeJLinkPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeScript(t, filepath.Join(dir, "JLinkExe"), "exit 0\n")
	return dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

type servingApp struct {
	base   string
	token  string
	stdout *syncBuffer
	cmd    *exec.Cmd
}

func serveApp(t *testing.T, env []string, args ...string) servingApp {
	t.Helper()
	return serveBinary(t, buildApp(t), env, args...)
}

func serveBinary(t *testing.T, binary string, env []string, args ...string) servingApp {
	t.Helper()
	cmd := exec.Command(binary, args...)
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
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	for deadline := time.Now().Add(20 * time.Second); ; {
		for _, line := range strings.Split(stdout.String(), "\n") {
			if rest, ok := strings.CutPrefix(line, "nRF Factory: "); ok {
				base, token := splitPrintedURL(t, strings.TrimSpace(rest))
				return servingApp{base: base, token: token, stdout: stdout, cmd: cmd}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("app did not print its URL; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s servingApp) state(t *testing.T) snapshot {
	t.Helper()
	response, err := getWithToken(s.base, s.token, "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var state snapshot
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func (s servingApp) post(t *testing.T, path string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, s.base+path, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", s.base)
	request.Header.Set(sessionTokenHeader, s.token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var apiErr struct {
		Error string `json:"error"`
	}
	body, _ := io.ReadAll(response.Body)
	_ = json.Unmarshal(body, &apiErr)
	return response.StatusCode, apiErr.Error
}

func TestProductionStartsWithPinnedNRFUtilAndRefusesItOnceChanged(t *testing.T) {
	release := newFakeRelease(t)
	script := release.standalone()
	env := release.env(configDirEnv + "=" + pinForProcessTest(t, script))

	first := serveBinary(t, release.binary, env, "-no-browser", "-addr", "127.0.0.1:0")
	state := first.readyState(t)
	if state.ToolSource != toolSourcePinned || state.ToolBlocked || state.Command != script || !state.ToolReady {
		t.Fatalf("pinned start: state = %+v", state)
	}
	release.assertEveryCallDedicated()
	if release.callsStartingWith("device device-info") != 0 {
		t.Errorf("a normal start ran device-info; calls: %+v", readFakeLauncherCalls(t, release.calls))
	}

	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-2] ^= 1
	if err := os.WriteFile(script, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(release.calls); err != nil {
		t.Fatal(err)
	}
	marker := release.calls

	second := serveBinary(t, release.binary, env, "-no-browser", "-addr", "127.0.0.1:0")
	if !strings.Contains(second.stdout.String(), nrfutilReplacedText+"\n") {
		t.Errorf("console does not report the mismatch:\n%s", second.stdout.String())
	}
	state = second.state(t)
	if !state.ToolBlocked || state.ToolReady || state.ToolMissing || state.ToolMessage != nrfutilReplacedText || state.Command != "" || state.ToolSource != "" {
		t.Errorf("changed pin: state = %+v", state)
	}
	for _, path := range []string{"/api/flash", "/api/detect"} {
		code, message := second.post(t, path)
		if code != http.StatusConflict || message != nrfutilReplacedText {
			t.Errorf("POST %s = %d %q, want 409 %q", path, code, message, nrfutilReplacedText)
		}
	}
	if calls, err := os.ReadFile(marker); err == nil {
		t.Errorf("the changed nrfutil ran; calls:\n%s", calls)
	}
}

func TestCheckModeFailsClosedOnPinProblems(t *testing.T) {
	skipProcessTestIfShort(t)
	cases := []struct {
		name     string
		config   func(t *testing.T, script string) string
		want     string
		rejected func(script string) []string
	}{
		{"hash mismatch", func(t *testing.T, script string) string {
			dir := pinForProcessTest(t, script)
			file, err := os.OpenFile(script, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, err = file.WriteString("# changed\n")
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				t.Fatal(err)
			}
			return dir
		}, nrfutilReplacedText, func(script string) []string {
			return []string{"[INFO] nrfutil 來源：釘選（設定檔），未採用：" + script}
		}},
		{"broken config", func(t *testing.T, _ string) string {
			dir := t.TempDir()
			writeConfigFile(t, dir, `{"nrfutil":{"path":"nrfutil","sha256":"x"}}`)
			return dir
		}, nrfutilConfigInvalidText, func(string) []string { return nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script, marker := markerNRFUtil(t)
			_, result := runAppToExit(t, []string{
				configDirEnv + "=" + tc.config(t, script),
				"PATH=" + filepath.Dir(script) + string(os.PathListSeparator) + fakeJLinkPath(t),
				"TMPDIR=" + t.TempDir(),
			}, 20*time.Second, "-check")
			got := <-result
			if got.code != 1 {
				t.Errorf("exit code = %d, want 1; stdout:\n%s\nstderr:\n%s", got.code, got.stdout, got.stderr)
			}
			want := strings.Join(append(tc.rejected(script),
				"[FAIL] nrfutil："+tc.want,
				"[FAIL] nrfutil device：無法檢查（nrfutil 未就緒）",
				"[FAIL] J-Link 軟體：無法檢查（nrfutil 未就緒）",
				"[FAIL] J-Link：無法檢查（nrfutil 未就緒）",
				"檢查未通過",
			), "\n") + "\n"
			if got.stdout != want {
				t.Errorf("stdout:\n%s\nwant:\n%s", got.stdout, want)
			}
			if calls, err := os.ReadFile(marker); err == nil {
				t.Errorf("an nrfutil ran during a fail-closed -check; calls:\n%s", calls)
			}
		})
	}
}

func TestCheckModeDoesNotAdoptPathInProduction(t *testing.T) {
	skipProcessTestIfShort(t)
	script, marker := markerNRFUtil(t)
	_, result := runAppToExit(t, []string{
		"PATH=" + filepath.Dir(script) + string(os.PathListSeparator) + fakeJLinkPath(t),
		"TMPDIR=" + t.TempDir(),
	}, 20*time.Second, "-check")
	got := <-result
	if got.code != 1 {
		t.Errorf("exit code = %d, want 1; stdout:\n%s\nstderr:\n%s", got.code, got.stdout, got.stderr)
	}
	want := strings.Join([]string{
		"[INFO] " + pathNotAdoptedText,
		"[FAIL] nrfutil：" + nrfutilUnavailableText,
		"[FAIL] nrfutil device：無法檢查（nrfutil 未就緒）",
		"[FAIL] J-Link 軟體：無法檢查（nrfutil 未就緒）",
		"[FAIL] J-Link：無法檢查（nrfutil 未就緒）",
		"檢查未通過",
	}, "\n") + "\n"
	if got.stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", got.stdout, want)
	}
	if calls, err := os.ReadFile(marker); err == nil {
		t.Errorf("the PATH nrfutil ran in production; calls:\n%s", calls)
	}
}

func TestCheckModeWarnsWithoutConfigDir(t *testing.T) {
	skipProcessTestIfShort(t)
	_, result := runAppToExit(t, []string{
		configDirEnv + "=",
		"HOME=",
		"XDG_CONFIG_HOME=",
		"PATH=" + fakeJLinkPath(t),
		"TMPDIR=" + t.TempDir(),
	}, 20*time.Second, "-check")
	got := <-result
	first, _, _ := strings.Cut(got.stdout, "\n")
	if !strings.HasPrefix(first, "[INFO] "+configDirUnavailableText) || len(first) == len("[INFO] "+configDirUnavailableText) {
		t.Errorf("first line = %q, want %q followed by the reason; stdout:\n%s\nstderr:\n%s", first, configDirUnavailableText, got.stdout, got.stderr)
	}
}

func TestCheckModeReportsPinnedSource(t *testing.T) {
	release := newFakeRelease(t)
	script := release.standalone()
	env := release.env(configDirEnv + "=" + pinForProcessTest(t, script))
	for _, run := range []struct {
		name      string
		installed bool
	}{{"first", true}, {"already installed", false}} {
		_, result := runBinaryToExit(t, release.binary, env, 20*time.Second, "-check")
		got := <-result
		if got.code != 0 {
			t.Errorf("%s: exit code = %d, want 0; stdout:\n%s\nstderr:\n%s", run.name, got.code, got.stdout, got.stderr)
		}
		want := "[INFO] nrfutil 來源：釘選（設定檔）\n"
		if run.installed {
			want += "[INFO] " + nrfutilInstallStartPrefix + pinnedNRFUtilVersions().label() + "（" + nrfutilReasonFirstInstall + "）\n" +
				"[INFO] " + nrfutilInstallResultPrefix + "完成\n"
		}
		want += "[INFO] " + nrfutilHomeLabel + release.home() + "\n"
		if run.installed {
			want += "[INFO] " + nrfutilInstalledNotice() + "\n"
		}
		want += "[PASS] nrfutil：" + script + " · nrfutil " + testedCoreVersion + " (fake 2026-04-21)\n"
		if !strings.HasPrefix(got.stdout, want) {
			t.Errorf("%s: stdout:\n%s\nwant it to start with:\n%s", run.name, got.stdout, want)
		}
	}
	release.assertEveryCallDedicated()
}

// In production with nothing pinned or bundled, every nrfutil endpoint answers
// 409 and neither the nrfutil on PATH nor the ignored NRFUTIL_PATH one runs.
func TestProductionHandlersNeverRunPathNRFUtil(t *testing.T) {
	for _, withMissingPin := range []bool{false, true} {
		t.Run(map[bool]string{false: "nothing pinned", true: "pinned file missing"}[withMissingPin], func(t *testing.T) {
			isolatePreflight(t)
			script, marker := markerNRFUtil(t)
			envTool, envMarker := markerNRFUtil(t)
			t.Setenv("PATH", filepath.Dir(script))
			t.Setenv("NRFUTIL_PATH", envTool)
			setExecutableForTest(t, filepath.Join(t.TempDir(), "dist", "nrf-factory"))
			isolateTemp(t)
			configPath := noConfigPath(t)
			if withMissingPin {
				pinned, _ := markerNRFUtil(t)
				configPath = pinnedConfig(t, pinned)
				if err := os.Remove(pinned); err != nil {
					t.Fatal(err)
				}
			}

			application := startupApp(resolveNRFUtil(false, configPath), preflightWith(nrfutilEnv{}), io.Discard)
			state := application.currentSnapshot()
			if !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilUnavailableText || state.Command != "" {
				t.Fatalf("state = %+v, want blocked with %q", state, nrfutilUnavailableText)
			}
			if !slices.Contains(state.ToolWarnings, pathNotAdoptedText) || slices.Contains(state.ToolWarnings, pinnedMissingBlockText) != withMissingPin {
				t.Errorf("toolWarnings = %q, want %q on the page", state.ToolWarnings, pathNotAdoptedText)
			}
			for _, tc := range []struct {
				name    string
				handler http.HandlerFunc
				request *http.Request
			}{
				{"flash", application.handleFlash, flashRequest(t, "L", "app.hex", ":00000001FF\n")},
				{"detect", application.handleDetect, httptest.NewRequest(http.MethodPost, "/api/detect", nil)},
			} {
				recorder := httptest.NewRecorder()
				tc.handler(recorder, tc.request.WithContext(context.Background()))
				if recorder.Code != http.StatusConflict {
					t.Errorf("%s: status = %d, want 409", tc.name, recorder.Code)
				}
				if got := decodeAPIError(t, recorder); got != nrfutilUnavailableText {
					t.Errorf("%s: error = %q, want %q", tc.name, got, nrfutilUnavailableText)
				}
			}
			if calls, err := os.ReadFile(marker); err == nil {
				t.Errorf("the PATH nrfutil ran in production; calls:\n%s", calls)
			}
			if calls, err := os.ReadFile(envMarker); err == nil {
				t.Errorf("the ignored NRFUTIL_PATH nrfutil ran in production; calls:\n%s", calls)
			}
		})
	}
}

// A changed pin must stop everything: neither the pin, the bundled copy nor
// the one on PATH may run, at startup or through any handler.
func TestChangedPinRunsNoCandidate(t *testing.T) {
	for _, dev := range []bool{false, true} {
		t.Run(map[bool]string{false: "production", true: "developer mode"}[dev], func(t *testing.T) {
			isolatePreflight(t)
			isolateTemp(t)
			t.Setenv("NRFUTIL_PATH", "")
			markerDir := t.TempDir()
			candidate := func(path, name string) {
				t.Helper()
				mkdirAll(t, filepath.Dir(path))
				writeScript(t, path, `echo "$*" >> "`+filepath.Join(markerDir, name)+`"`+"\n")
			}
			root := t.TempDir()
			setExecutableForTest(t, filepath.Join(root, "dist", "nrf-factory"))
			candidate(filepath.Join(root, "dist", "3rd", "nrfutil"), "bundled")
			pathDir := t.TempDir()
			candidate(filepath.Join(pathDir, "nrfutil"), "path")
			t.Setenv("PATH", pathDir)
			pinDir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			pinned := filepath.Join(pinDir, "nrfutil")
			candidate(pinned, "pinned")
			configPath := filepath.Join(pinForProcessTest(t, pinned), configFileName)
			file, err := os.OpenFile(pinned, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString("# changed\n"); err != nil {
				t.Fatal(err)
			}
			file.Close()

			application := startupApp(resolveNRFUtil(dev, configPath), preflightWith(passthroughNRFUtilEnv()), io.Discard)
			application.devMode = dev
			if !application.currentSnapshot().ToolBlocked {
				t.Fatalf("state = %+v, want blocked", application.currentSnapshot())
			}
			for _, tc := range []struct {
				handler http.HandlerFunc
				request *http.Request
			}{
				{application.handleFlash, flashRequest(t, "L", "app.hex", ":00000001FF\n")},
				{application.handleDetect, httptest.NewRequest(http.MethodPost, "/api/detect", nil)},
			} {
				recorder := httptest.NewRecorder()
				tc.handler(recorder, tc.request)
				if recorder.Code != http.StatusConflict {
					t.Errorf("%s = %d, want 409", tc.request.URL.Path, recorder.Code)
				}
			}
			entries, err := os.ReadDir(markerDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				calls, _ := os.ReadFile(filepath.Join(markerDir, entry.Name()))
				t.Errorf("the %s nrfutil ran; calls:\n%s", entry.Name(), calls)
			}
		})
	}
}
