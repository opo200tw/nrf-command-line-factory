package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const fakeSHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func writeConfigFile(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, configFileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func absTestPath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(t.TempDir(), name)
}

func TestStationConfigDirHonoursOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(configDirEnv, dir)
	got, err := stationConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, configFileName); got != want {
		t.Errorf("stationConfigPath = %q, want %q", got, want)
	}

	t.Setenv(configDirEnv, "")
	got, err = stationConfigDir()
	if err != nil {
		t.Skipf("no user config dir on this host: %v", err)
	}
	if filepath.Base(got) != "nrf-factory" {
		t.Errorf("stationConfigDir = %q, want a nrf-factory folder under the user config dir", got)
	}
}

func TestStationConfigRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "nrf-factory")
	path := filepath.Join(dir, configFileName)
	pin := pinnedNRFUtil{Path: absTestPath(t, nrfutilBinaryName()), SHA256: fakeSHA256}
	if err := saveStationConfig(path, stationConfig{NRFUtil: &pin}); err != nil {
		t.Fatal(err)
	}
	got, err := loadStationConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.NRFUtil == nil || *got.NRFUtil != pin {
		t.Fatalf("loaded %+v, want %+v", got.NRFUtil, pin)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != configFileName {
		names := []string{}
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Errorf("config dir holds %q, want only %s (no temporary file left behind)", names, configFileName)
	}

	if runtime.GOOS != "windows" {
		for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != want {
				t.Errorf("%s mode = %v, want %v", p, got, want)
			}
		}
	}
}

func TestStationConfigUppercaseHashIsNormalised(t *testing.T) {
	path := absTestPath(t, nrfutilBinaryName())
	raw, _ := json.Marshal(map[string]any{"nrfutil": map[string]string{"path": path, "sha256": strings.ToUpper(fakeSHA256)}})
	config, err := loadStationConfig(writeConfigFile(t, t.TempDir(), string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if config.NRFUtil.SHA256 != fakeSHA256 {
		t.Errorf("sha256 = %q, want lower case %q", config.NRFUtil.SHA256, fakeSHA256)
	}
}

func TestStationConfigMissingFileIsNoPin(t *testing.T) {
	config, err := loadStationConfig(filepath.Join(t.TempDir(), configFileName))
	if err != nil || config.NRFUtil != nil {
		t.Fatalf("loadStationConfig(missing) = %+v, %v; want no pin and no error", config, err)
	}
}

func TestStationConfigIgnoresUnknownFields(t *testing.T) {
	path := absTestPath(t, nrfutilBinaryName())
	raw, _ := json.Marshal(map[string]any{
		"future":  []int{1, 2},
		"nrfutil": map[string]any{"path": path, "sha256": fakeSHA256, "note": "x"},
	})
	config, err := loadStationConfig(writeConfigFile(t, t.TempDir(), string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if config.NRFUtil == nil || config.NRFUtil.Path != path {
		t.Fatalf("pin = %+v, want path %q", config.NRFUtil, path)
	}

	config, err = loadStationConfig(writeConfigFile(t, t.TempDir(), `{"future": true}`))
	if err != nil || config.NRFUtil != nil {
		t.Fatalf("no nrfutil entry = %+v, %v; want no pin", config.NRFUtil, err)
	}
}

func TestPinAndUnpinKeepUnknownTopLevelFields(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	oldPath, _ := json.Marshal(absTestPath(t, nrfutilBinaryName()))
	configPath := writeConfigFile(t, t.TempDir(), `{"station":{"name":"line-9","slots":[1,2]},"nrfutil":{"path":`+string(oldPath)+`,"sha256":"`+fakeSHA256+`","note":"dropped"},"future":true}`)
	want := map[string]string{
		"station": `{"name":"line-9","slots":[1,2]}`,
		"future":  `true`,
	}
	topLevel := func(t *testing.T) map[string]json.RawMessage {
		t.Helper()
		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		for key, value := range want {
			var compact bytes.Buffer
			if err := json.Compact(&compact, fields[key]); err != nil || compact.String() != value {
				t.Errorf("%s = %s, want %s", key, fields[key], value)
			}
		}
		return fields
	}

	var calls atomic.Int32
	result, err := pinNRFUtil(tool, configPath, toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, "nrfutil 9.9.9"))
	if err != nil {
		t.Fatal(err)
	}
	fields := topLevel(t)
	var pin map[string]string
	if err := json.Unmarshal(fields[nrfutilConfigKey], &pin); err != nil {
		t.Fatal(err)
	}
	if len(pin) != 2 || pin["path"] != result.path || pin["sha256"] != result.sha256 {
		t.Errorf("nrfutil entry = %q, want only the new path and hash", pin)
	}

	removed, err := unpinNRFUtil(configPath)
	if err != nil || !removed {
		t.Fatalf("unpin = %v, %v; want true, nil", removed, err)
	}
	fields = topLevel(t)
	if _, ok := fields[nrfutilConfigKey]; ok || len(fields) != len(want) {
		t.Errorf("after unpin the config holds %d entries (nrfutil present %v), want only %d unknown ones", len(fields), ok, len(want))
	}
}

func TestStationConfigRejectsBrokenFiles(t *testing.T) {
	abs := absTestPath(t, nrfutilBinaryName())
	quoted, _ := json.Marshal(abs)
	pin := func(path, sum string) string {
		return `{"nrfutil":{"path":` + path + `,"sha256":"` + sum + `"}}`
	}
	cases := map[string]string{
		"empty":              "",
		"not json":           "nrfutil = here",
		"truncated":          `{"nrfutil":{"path":`,
		"array":              `[]`,
		"null":               `null`,
		"trailing data":      `{} {}`,
		"nrfutil wrong type": `{"nrfutil":"` + fakeSHA256 + `"}`,
		"nrfutil null":       `{"nrfutil":null}`,
		"nrfutil array":      `{"nrfutil":[]}`,
		"nrfutil number":     `{"nrfutil":0}`,
		"nrfutil false":      `{"nrfutil":false}`,
		"path with NUL":      pin(string(quoted[:len(quoted)-1])+`\u0000x"`, fakeSHA256),
		"path wrong type":    `{"nrfutil":{"path":42,"sha256":"` + fakeSHA256 + `"}}`,
		"relative path":      pin(`"nrfutil"`, fakeSHA256),
		"empty path":         pin(`""`, fakeSHA256),
		"short hash":         pin(string(quoted), fakeSHA256[:63]),
		"non-hex hash":       pin(string(quoted), "g"+fakeSHA256[1:]),
		"missing hash":       `{"nrfutil":{"path":` + string(quoted) + `}}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := loadStationConfig(writeConfigFile(t, t.TempDir(), content))
			if !errors.Is(err, errConfigInvalid) {
				t.Fatalf("loadStationConfig(%q) error = %v, want errConfigInvalid", content, err)
			}
		})
	}
}

func TestStationConfigSizeLimit(t *testing.T) {
	path := absTestPath(t, nrfutilBinaryName())
	quoted, _ := json.Marshal(path)
	body := `{"nrfutil":{"path":` + string(quoted) + `,"sha256":"` + fakeSHA256 + `"}}`
	atLimit := body + strings.Repeat(" ", configFileLimit-len(body))
	if _, err := loadStationConfig(writeConfigFile(t, t.TempDir(), atLimit)); err != nil {
		t.Errorf("a config of exactly %d bytes was rejected: %v", configFileLimit, err)
	}
	if _, err := loadStationConfig(writeConfigFile(t, t.TempDir(), atLimit+" ")); !errors.Is(err, errConfigInvalid) {
		t.Errorf("a config over %d bytes error = %v, want errConfigInvalid", configFileLimit, err)
	}
}

func TestSaveStationConfigFailureLeavesNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, configFileName)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveStationConfig(path, stationConfig{}); err == nil {
		t.Fatal("saving over a non-empty directory succeeded")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("config dir holds %d entries after a failed save, want only the original", len(entries))
	}
}

// writeFakeToolFile writes a file that passes the executable header check for
// this OS. It is never executed: the tests inject the probe.
func writeFakeToolFile(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, nrfutilBinaryName())
	if err := os.WriteFile(path, []byte(fakeToolBinary()), 0o755); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func fakeNRFUtilProbe(calls *atomic.Int32, coreVersion string) func(string) toolStatus {
	return func(path string) toolStatus {
		calls.Add(1)
		return toolStatus{path: path, coreVersion: coreVersion, message: "probe"}
	}
}

func TestPinNRFUtilWritesPathHashAndVersion(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	configPath := filepath.Join(t.TempDir(), "nrf-factory", configFileName)
	var calls atomic.Int32

	result, err := pinNRFUtil(tool, configPath, toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, "nrfutil 9.9.9-fake"))
	if err != nil {
		t.Fatal(err)
	}
	sum, err := hashFile(tool)
	if err != nil {
		t.Fatal(err)
	}
	if result.path != tool || result.sha256 != sum || result.version != "nrfutil 9.9.9-fake" {
		t.Errorf("result = %+v, want path %q, sha256 %q", result, tool, sum)
	}
	if calls.Load() != 1 {
		t.Errorf("probe ran %d times, want 1", calls.Load())
	}
	config, err := loadStationConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if config.NRFUtil == nil || config.NRFUtil.Path != tool || config.NRFUtil.SHA256 != sum {
		t.Errorf("config pin = %+v", config.NRFUtil)
	}
}

func TestPinNRFUtilAcceptsReleaseVersionLine(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	configPath := filepath.Join(t.TempDir(), "nrf-factory", configFileName)
	var calls atomic.Int32

	result, err := pinNRFUtil(tool, configPath, toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, "nrfutil 8.2.0 (c910332 2026-04-21)"))
	if err != nil {
		t.Fatal(err)
	}
	if result.version != "nrfutil 8.2.0 (c910332 2026-04-21)" {
		t.Errorf("version = %q, want the whole version line", result.version)
	}
}

func TestPinNRFUtilResolvesSymlinks(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	link := filepath.Join(t.TempDir(), "nrfutil-link")
	symlinkOrSkip(t, tool, link)
	configPath := filepath.Join(t.TempDir(), configFileName)
	var calls atomic.Int32

	result, err := pinNRFUtil(link, configPath, toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, "nrfutil 9.9.9-fake"))
	if err != nil {
		t.Fatal(err)
	}
	if result.path != tool {
		t.Errorf("pinned path = %q, want the link target %q", result.path, tool)
	}
	config, err := loadStationConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if config.NRFUtil.Path != tool {
		t.Errorf("config path = %q, want %q", config.NRFUtil.Path, tool)
	}
}

func TestPinNRFUtilRejectsWithoutWriting(t *testing.T) {
	toolDir := t.TempDir()
	tool := writeFakeToolFile(t, toolDir)
	script := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho nrfutil 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	relative := filepath.Join("relative", nrfutilBinaryName())
	workDir := t.TempDir()
	writeFakeToolFile(t, mkdirAll(t, filepath.Join(workDir, "relative")))
	chdirForTest(t, workDir)

	cases := []struct {
		name        string
		arg         string
		coreVersion string
		wantProbe   bool
	}{
		{"empty", "", "nrfutil 9.9.9", false},
		{"missing", filepath.Join(toolDir, "absent"), "nrfutil 9.9.9", false},
		{"relative", relative, "nrfutil 9.9.9", false},
		{"directory", toolDir, "nrfutil 9.9.9", false},
		{"not an executable", script, "nrfutil 9.9.9", false},
		{"does not run", tool, "", true},
		{"not nrfutil", tool, "some-other-tool 1.0", true},
		{"nrfutil notice without a version", tool, "A new version of nrfutil is available", true},
		{"device version line", tool, "nrfutil-device 2.19.4", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "nrf-factory", configFileName)
			var calls atomic.Int32
			_, err := pinNRFUtil(tc.arg, configPath, toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, tc.coreVersion))
			if err == nil {
				t.Fatal("pinNRFUtil succeeded")
			}
			if got := calls.Load() > 0; got != tc.wantProbe {
				t.Errorf("probe ran = %v, want %v", got, tc.wantProbe)
			}
			if _, err := os.Stat(filepath.Dir(configPath)); err == nil {
				t.Errorf("config dir was created after a failed pin")
			}
		})
	}
}

func TestPinNRFUtilMissingFileNamesOnlyThePath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent", nrfutilBinaryName())
	var calls atomic.Int32
	_, err := pinNRFUtil(missing, filepath.Join(t.TempDir(), configFileName), toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, "nrfutil 9.9.9"))
	if err == nil || err.Error() != "找不到檔案："+missing {
		t.Fatalf("pinNRFUtil(missing) error = %v, want %q", err, "找不到檔案："+missing)
	}
	if got := pinStatError("/opt/fake\n未設定 nrfutil：偽造的一行", fs.ErrNotExist).Error(); got != "找不到檔案：/opt/fake 未設定 nrfutil：偽造的一行" {
		t.Errorf("pinStatError(path with a newline) = %q, want it on one line", got)
	}
}

func TestPinStatErrorKeepsOtherReasons(t *testing.T) {
	err := pinStatError("/opt/fake/nrfutil", fs.ErrPermission)
	if err.Error() != "無法讀取檔案："+fs.ErrPermission.Error() {
		t.Errorf("pinStatError(permission) = %q", err)
	}
}

func TestPinNRFUtilRejectsRelativeSymlink(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	workDir := t.TempDir()
	symlinkOrSkip(t, tool, filepath.Join(workDir, "nrfutil-link"))
	chdirForTest(t, workDir)
	configPath := filepath.Join(t.TempDir(), "nrf-factory", configFileName)
	var calls atomic.Int32

	_, err := pinNRFUtil("nrfutil-link", configPath, toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, "nrfutil 9.9.9"))
	if err == nil || !strings.HasPrefix(err.Error(), "請提供絕對路徑") {
		t.Fatalf("pinNRFUtil(relative link) error = %v, want 請提供絕對路徑", err)
	}
	if calls.Load() != 0 {
		t.Errorf("probe ran %d times for a relative path", calls.Load())
	}
	if _, err := os.Stat(filepath.Dir(configPath)); err == nil {
		t.Error("config dir was created after a failed pin")
	}
}

func TestPinNRFUtilRejectsFileChangedDuringProbe(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	configPath := filepath.Join(t.TempDir(), "nrf-factory", configFileName)
	_, err := pinNRFUtil(tool, configPath, toolMagics(runtime.GOOS), func(path string) toolStatus {
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.WriteString("changed")
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			t.Fatal(err)
		}
		return toolStatus{path: path, coreVersion: "nrfutil 9.9.9"}
	})
	if err == nil || !strings.HasPrefix(err.Error(), "檔案在檢查期間被更動") {
		t.Fatalf("pinNRFUtil error = %v, want 檔案在檢查期間被更動", err)
	}
	if _, err := os.Stat(filepath.Dir(configPath)); err == nil {
		t.Error("config dir was created after a failed pin")
	}
}

func TestPinNRFUtilRejectsProbeOfAnotherFile(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	configPath := filepath.Join(t.TempDir(), "nrf-factory", configFileName)
	_, err := pinNRFUtil(tool, configPath, toolMagics(runtime.GOOS), func(path string) toolStatus {
		return toolStatus{path: path + ".exe", coreVersion: "nrfutil 9.9.9"}
	})
	if err == nil || !strings.HasPrefix(err.Error(), "實際執行的檔案與要設定的檔案不同") {
		t.Fatalf("pinNRFUtil error = %v, want 實際執行的檔案與要設定的檔案不同", err)
	}
	if _, err := os.Stat(filepath.Dir(configPath)); err == nil {
		t.Error("config dir was created after a failed pin")
	}
}

func TestCheckPinPath(t *testing.T) {
	abs := func(name string) string { return filepath.Join(t.TempDir(), name) }
	cases := []struct {
		goos string
		path string
		want error
	}{
		{"windows", abs("nrfutil.exe"), nil},
		{"windows", abs("NRFUTIL.EXE"), nil},
		{"windows", abs("nrfutil"), errPinPathNotExe},
		{"windows", abs("nrfutil.com"), errPinPathNotExe},
		{"windows", abs("nrfutil.exe.bat"), errPinPathNotExe},
		{"darwin", abs("nrfutil"), nil},
		{"linux", abs("nrfutil"), nil},
		{"darwin", "nrfutil", errPinPathRelative},
		{"windows", "nrfutil.exe", errPinPathRelative},
		{"darwin", abs("nrf\x00util"), errPinPathInvalid},
		{"windows", abs("nrfutil.exe") + "\x00", errPinPathInvalid},
	}
	for _, tc := range cases {
		if err := checkPinPath(tc.goos, tc.path); !errors.Is(err, tc.want) {
			t.Errorf("checkPinPath(%s, %q) = %v, want %v", tc.goos, tc.path, err, tc.want)
		}
	}
}

func TestConfigDirOverrideMustBeAbsolute(t *testing.T) {
	t.Setenv(configDirEnv, filepath.Join("relative", "cfg"))
	if path, err := stationConfigPath(); err == nil {
		t.Fatalf("stationConfigPath = %q, want an error for a relative %s", path, configDirEnv)
	}

	newResolveFixture(t, true, false, false)
	t.Setenv(configDirEnv, filepath.Join("relative", "cfg"))
	choice := resolveStationNRFUtil(false)
	if choice.source != toolSourceBundled || choice.block != "" {
		t.Fatalf("choice = %+v, want bundled as if nothing were pinned", choice)
	}
	if len(choice.warnings) != 1 || !strings.HasPrefix(choice.warnings[0], configDirUnavailableText) || !strings.Contains(choice.warnings[0], configDirEnv) {
		t.Errorf("warnings = %q, want %q naming %s", choice.warnings, configDirUnavailableText, configDirEnv)
	}

	workDir := t.TempDir()
	chdirForTest(t, workDir)
	for _, set := range []bool{true, false} {
		var stdout, stderr strings.Builder
		if code := runPinCommand(set, writeFakeToolFile(t, t.TempDir()), &stdout, &stderr); code != 1 {
			t.Errorf("runPinCommand(set=%v) exit code = %d, want 1", set, code)
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), configDirEnv) {
			t.Errorf("runPinCommand(set=%v) stdout %q, stderr %q", set, stdout.String(), stderr.String())
		}
	}
	if _, err := os.Stat(filepath.Join(workDir, "relative")); err == nil {
		t.Error("a relative config dir was created under the working directory")
	}
}

func TestSaveStationConfigKeepsExistingDirMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory modes are not enforced on Windows")
	}
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveStationConfig(filepath.Join(dir, configFileName), stationConfig{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Errorf("existing dir mode = %v after save, want it left at 0755", got)
	}
}

func TestPinNRFUtilRepairsBrokenConfig(t *testing.T) {
	tool := writeFakeToolFile(t, t.TempDir())
	configPath := writeConfigFile(t, t.TempDir(), "{broken")
	var calls atomic.Int32
	if _, err := pinNRFUtil(tool, configPath, toolMagics(runtime.GOOS), fakeNRFUtilProbe(&calls, "nrfutil 9.9.9")); err != nil {
		t.Fatal(err)
	}
	if config, err := loadStationConfig(configPath); err != nil || config.NRFUtil == nil {
		t.Fatalf("after re-pin: %+v, %v", config, err)
	}
}

func mkdirAll(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUnpinNRFUtil(t *testing.T) {
	t.Run("no config", func(t *testing.T) {
		configPath := filepath.Join(t.TempDir(), "nrf-factory", configFileName)
		removed, err := unpinNRFUtil(configPath)
		if err != nil || removed {
			t.Fatalf("unpin = %v, %v; want false, nil", removed, err)
		}
		if _, err := os.Stat(filepath.Dir(configPath)); err == nil {
			t.Error("unpin created the config dir")
		}
	})
	t.Run("pinned", func(t *testing.T) {
		configPath := filepath.Join(t.TempDir(), configFileName)
		pin := pinnedNRFUtil{Path: absTestPath(t, nrfutilBinaryName()), SHA256: fakeSHA256}
		if err := saveStationConfig(configPath, stationConfig{NRFUtil: &pin}); err != nil {
			t.Fatal(err)
		}
		removed, err := unpinNRFUtil(configPath)
		if err != nil || !removed {
			t.Fatalf("unpin = %v, %v; want true, nil", removed, err)
		}
		if config, err := loadStationConfig(configPath); err != nil || config.NRFUtil != nil {
			t.Errorf("after unpin: %+v, %v; want no pin", config, err)
		}
		removed, err = unpinNRFUtil(configPath)
		if err != nil || removed {
			t.Errorf("second unpin = %v, %v; want false, nil", removed, err)
		}
	})
	t.Run("broken", func(t *testing.T) {
		configPath := writeConfigFile(t, t.TempDir(), "not json")
		removed, err := unpinNRFUtil(configPath)
		if err != nil || !removed {
			t.Fatalf("unpin = %v, %v; want true, nil", removed, err)
		}
		if _, err := loadStationConfig(configPath); err != nil {
			t.Errorf("config still broken after unpin: %v", err)
		}
	})
}

func TestRunPinCommandUnsetWithoutConfig(t *testing.T) {
	t.Setenv(configDirEnv, filepath.Join(t.TempDir(), "cfg"))
	var stdout, stderr strings.Builder
	if code := runPinCommand(false, "", &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr.String())
	}
	if stdout.String() != "沒有設定 nrfutil，不需清除\n" {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestRunPinCommandSetFailureExitsNonZero(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	t.Setenv(configDirEnv, dir)
	var stdout, stderr strings.Builder
	if code := runPinCommand(true, filepath.Join(t.TempDir(), "absent"), &stdout, &stderr); code == 0 {
		t.Fatal("exit code 0 for a missing file")
	}
	if !strings.HasPrefix(stderr.String(), "未設定 nrfutil：") || stdout.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("config dir was created after a failed -set-nrfutil")
	}
}

func TestEarlyExitConflict(t *testing.T) {
	cases := []struct {
		given []string
		ok    bool
	}{
		{nil, true},
		{[]string{"check"}, true},
		{[]string{"version", "check"}, true},
		{[]string{"set-nrfutil"}, true},
		{[]string{"unset-nrfutil"}, true},
		{[]string{"set-nrfutil", "dev"}, true},
		{[]string{"set-nrfutil", "check"}, false},
		{[]string{"set-nrfutil", "version"}, false},
		{[]string{"unset-nrfutil", "check"}, false},
		{[]string{"unset-nrfutil", "version"}, false},
		{[]string{"set-nrfutil", "unset-nrfutil"}, false},
	}
	for _, tc := range cases {
		given := map[string]bool{}
		for _, name := range tc.given {
			given[name] = true
		}
		err := earlyExitConflict(given)
		if (err == nil) != tc.ok {
			t.Errorf("earlyExitConflict(%v) = %v, want ok %v", tc.given, err, tc.ok)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "用法錯誤：") {
			t.Errorf("error %q does not start with 用法錯誤：", err)
		}
	}
	if err := earlyExitConflict(map[string]bool{"unset-nrfutil": false, "check": true}); err != nil {
		t.Errorf("-unset-nrfutil=false with -check = %v, want no conflict", err)
	}
}

// pinnedConfig pins tool in a fresh config and returns the config path.
func pinnedConfig(t *testing.T, tool string) string {
	t.Helper()
	sum, err := hashFile(tool)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), configFileName)
	if err := saveStationConfig(configPath, stationConfig{NRFUtil: &pinnedNRFUtil{Path: tool, SHA256: sum}}); err != nil {
		t.Fatal(err)
	}
	return configPath
}

// resolveFixture sets up a bundled copy (when bundled), a pinned tool, an
// NRFUTIL_PATH value and an nrfutil on PATH, all with fake contents.
type resolveFixture struct {
	bundled string
	pinned  string
	env     string
}

func newResolveFixture(t *testing.T, bundled, envSet, onPath bool) resolveFixture {
	t.Helper()
	var f resolveFixture
	root := t.TempDir()
	setExecutableForTest(t, filepath.Join(root, "dist", "nrf-factory"))
	if bundled {
		f.bundled = writeBundledNRFUtil(t, filepath.Join(root, "dist"))
	}
	f.pinned = writeFakeToolFile(t, t.TempDir())
	t.Setenv("NRFUTIL_PATH", "")
	if envSet {
		f.env = absTestPath(t, nrfutilBinaryName())
		t.Setenv("NRFUTIL_PATH", f.env)
	}
	pathDir := t.TempDir()
	if onPath {
		writeFakeToolFile(t, pathDir)
	}
	t.Setenv("PATH", pathDir)
	return f
}

func TestResolveNRFUtilProductionOrder(t *testing.T) {
	t.Run("pin beats bundled", func(t *testing.T) {
		f := newResolveFixture(t, true, false, true)
		choice := resolveNRFUtil(false, pinnedConfig(t, f.pinned))
		if choice.command != f.pinned || choice.source != toolSourcePinned || choice.block != "" || len(choice.warnings) != 0 {
			t.Fatalf("choice = %+v, want the pinned tool", choice)
		}
	})
	t.Run("bundled without pin", func(t *testing.T) {
		f := newResolveFixture(t, true, false, true)
		choice := resolveNRFUtil(false, noConfigPath(t))
		assertResolvesTo(t, choice.command, f.bundled)
		if choice.source != toolSourceBundled || len(choice.warnings) != 0 {
			t.Fatalf("choice = %+v", choice)
		}
	})
	t.Run("PATH is never adopted", func(t *testing.T) {
		newResolveFixture(t, false, false, true)
		choice := resolveNRFUtil(false, noConfigPath(t))
		if choice.command != "" || choice.source != "" || choice.block != nrfutilUnavailableText {
			t.Fatalf("choice = %+v, want no tool and block %q", choice, nrfutilUnavailableText)
		}
		if len(choice.warnings) != 1 || choice.warnings[0] != pathNotAdoptedText {
			t.Errorf("warnings = %q; want only %q", choice.warnings, pathNotAdoptedText)
		}
	})
	t.Run("nothing anywhere", func(t *testing.T) {
		newResolveFixture(t, false, false, false)
		choice := resolveNRFUtil(false, noConfigPath(t))
		if choice.command != "" || len(choice.warnings) != 0 || choice.block != nrfutilUnavailableText {
			t.Fatalf("choice = %+v, want only block %q", choice, nrfutilUnavailableText)
		}
	})
	t.Run("missing pin falls back to bundled with a notice", func(t *testing.T) {
		f := newResolveFixture(t, true, false, false)
		configPath := pinnedConfig(t, f.pinned)
		if err := os.Remove(f.pinned); err != nil {
			t.Fatal(err)
		}
		choice := resolveNRFUtil(false, configPath)
		assertResolvesTo(t, choice.command, f.bundled)
		if choice.source != toolSourceBundled || len(choice.warnings) != 1 || choice.warnings[0] != pinnedMissingText {
			t.Fatalf("choice = %+v, want bundled with %q", choice, pinnedMissingText)
		}
	})
	t.Run("missing pin without bundled is not found", func(t *testing.T) {
		f := newResolveFixture(t, false, false, true)
		configPath := pinnedConfig(t, f.pinned)
		if err := os.Remove(f.pinned); err != nil {
			t.Fatal(err)
		}
		choice := resolveNRFUtil(false, configPath)
		if choice.command != "" || choice.block != nrfutilUnavailableText {
			t.Fatalf("choice = %+v, want block %q", choice, nrfutilUnavailableText)
		}
		if len(choice.warnings) != 2 || choice.warnings[0] != pinnedMissingBlockText || choice.warnings[1] != pathNotAdoptedText {
			t.Errorf("warnings = %q, want [%q %q]", choice.warnings, pinnedMissingBlockText, pathNotAdoptedText)
		}
	})
	t.Run("missing pin with nothing else names the pin", func(t *testing.T) {
		f := newResolveFixture(t, false, false, false)
		configPath := pinnedConfig(t, f.pinned)
		if err := os.Remove(f.pinned); err != nil {
			t.Fatal(err)
		}
		choice := resolveNRFUtil(false, configPath)
		if choice.command != "" || choice.block != nrfutilUnavailableText || choice.rejectedText() != "" {
			t.Fatalf("choice = %+v, want block %q", choice, nrfutilUnavailableText)
		}
		if len(choice.warnings) != 1 || choice.warnings[0] != pinnedMissingBlockText {
			t.Errorf("warnings = %q, want [%q]", choice.warnings, pinnedMissingBlockText)
		}
	})
}

func TestResolveNRFUtilFailsClosed(t *testing.T) {
	cases := []struct {
		name    string
		dev     bool
		envSet  bool
		corrupt func(t *testing.T, f resolveFixture) string
		want    string
	}{
		{"hash mismatch", false, false, tamperPin, nrfutilReplacedText},
		{"hash mismatch in dev mode", true, false, tamperPin, nrfutilReplacedText},
		{"pin replaced by a directory", false, false, func(t *testing.T, f resolveFixture) string {
			configPath := pinnedConfig(t, f.pinned)
			if err := os.Remove(f.pinned); err != nil {
				t.Fatal(err)
			}
			mkdirAll(t, f.pinned)
			return configPath
		}, nrfutilReplacedText},
		{"broken config", false, false, func(t *testing.T, _ resolveFixture) string {
			return writeConfigFile(t, t.TempDir(), "{")
		}, nrfutilConfigInvalidText},
		{"broken config in dev mode", true, false, func(t *testing.T, _ resolveFixture) string {
			return writeConfigFile(t, t.TempDir(), `{"nrfutil":{"path":"relative","sha256":"`+fakeSHA256+`"}}`)
		}, nrfutilConfigInvalidText},
		{"ignored NRFUTIL_PATH does not bypass the block", false, true, tamperPin, nrfutilReplacedText},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newResolveFixture(t, true, tc.envSet, true)
			choice := resolveNRFUtil(tc.dev, tc.corrupt(t, f))
			if choice.block != tc.want || choice.command != "" || choice.source != "" {
				t.Fatalf("choice = %+v, want block %q with no command", choice, tc.want)
			}
			wantPath, wantText := "", ""
			if tc.want == nrfutilReplacedText {
				wantPath = f.pinned
				wantText = "nrfutil 來源：釘選（設定檔），未採用：" + f.pinned
			}
			if choice.rejectedPath != wantPath || choice.rejectedText() != wantText {
				t.Errorf("rejectedPath = %q, text %q; want %q, text %q", choice.rejectedPath, choice.rejectedText(), wantPath, wantText)
			}
		})
	}
}

func tamperPin(t *testing.T, f resolveFixture) string {
	t.Helper()
	configPath := pinnedConfig(t, f.pinned)
	data, err := os.ReadFile(f.pinned)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(f.pinned, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return configPath
}

func setBundledSHA256ForTest(t *testing.T, sum string) {
	t.Helper()
	previous := bundledNRFUtilSHA256
	bundledNRFUtilSHA256 = sum
	t.Cleanup(func() { bundledNRFUtilSHA256 = previous })
}

func assertBundledRejected(t *testing.T, choice nrfutilChoice, bundled string) {
	t.Helper()
	if choice.block != nrfutilReplacedText || choice.command != "" || choice.source != "" {
		t.Fatalf("choice = %+v, want block %q with no command", choice, nrfutilReplacedText)
	}
	assertResolvesTo(t, choice.rejectedPath, bundled)
	if want := "nrfutil 來源：內附（3rd/），未採用：" + choice.rejectedPath; choice.rejectedText() != want {
		t.Errorf("rejectedText = %q, want %q", choice.rejectedText(), want)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(bundled)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("rejected bundled copy mode = %v, want it left untouched", info.Mode().Perm())
		}
	}
}

func TestResolveNRFUtilBundledHash(t *testing.T) {
	t.Run("matching hash adopts the bundled copy", func(t *testing.T) {
		f := newResolveFixture(t, true, false, true)
		sum, err := hashFile(f.bundled)
		if err != nil {
			t.Fatal(err)
		}
		setBundledSHA256ForTest(t, sum)
		choice := resolveNRFUtil(false, noConfigPath(t))
		info := assertResolvesTo(t, choice.command, f.bundled)
		if choice.source != toolSourceBundled || choice.block != "" || len(choice.warnings) != 0 {
			t.Fatalf("choice = %+v, want the bundled copy", choice)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
			t.Errorf("adopted bundled copy mode = %v, want it made executable", info.Mode().Perm())
		}
	})
	t.Run("unreadable bundled copy blocks", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("os.Chmod cannot make a file unreadable on Windows")
		}
		if os.Geteuid() == 0 {
			t.Skip("root can read a mode 000 file")
		}
		f := newResolveFixture(t, true, false, true)
		sum, err := hashFile(f.bundled)
		if err != nil {
			t.Fatal(err)
		}
		setBundledSHA256ForTest(t, sum)
		if err := os.Chmod(f.bundled, 0); err != nil {
			t.Fatal(err)
		}
		choice := resolveNRFUtil(false, noConfigPath(t))
		if choice.block != nrfutilReplacedText || choice.command != "" || choice.source != "" {
			t.Fatalf("choice = %+v, want block %q with no command", choice, nrfutilReplacedText)
		}
		info := assertResolvesTo(t, choice.rejectedPath, f.bundled)
		if choice.rejectedSource != toolSourceBundled {
			t.Errorf("rejectedSource = %q, want %q", choice.rejectedSource, toolSourceBundled)
		}
		if info.Mode().Perm() != 0 {
			t.Errorf("rejected bundled copy mode = %v, want it left untouched", info.Mode().Perm())
		}
	})
	for _, dev := range []bool{false, true} {
		name := "mismatch blocks without PATH fallback"
		if dev {
			name += " in dev mode"
		}
		t.Run(name, func(t *testing.T) {
			f := newResolveFixture(t, true, false, true)
			setBundledSHA256ForTest(t, fakeSHA256)
			choice := resolveNRFUtil(dev, noConfigPath(t))
			if len(choice.warnings) != 0 {
				t.Errorf("dev=%v: warnings = %q, want none", dev, choice.warnings)
			}
			assertBundledRejected(t, choice, f.bundled)
		})
	}
	t.Run("empty expected hash adopts unchecked", func(t *testing.T) {
		f := newResolveFixture(t, true, false, false)
		setBundledSHA256ForTest(t, "")
		choice := resolveNRFUtil(false, noConfigPath(t))
		assertResolvesTo(t, choice.command, f.bundled)
		if choice.source != toolSourceBundled || choice.block != "" {
			t.Fatalf("choice = %+v, want the bundled copy", choice)
		}
	})
	t.Run("missing pin with a mismatched bundled copy blocks", func(t *testing.T) {
		f := newResolveFixture(t, true, false, true)
		configPath := pinnedConfig(t, f.pinned)
		if err := os.Remove(f.pinned); err != nil {
			t.Fatal(err)
		}
		setBundledSHA256ForTest(t, fakeSHA256)
		choice := resolveNRFUtil(false, configPath)
		if len(choice.warnings) != 1 || choice.warnings[0] != pinnedMissingBlockText {
			t.Errorf("warnings = %q, want [%q]", choice.warnings, pinnedMissingBlockText)
		}
		assertBundledRejected(t, choice, f.bundled)
	})
	t.Run("valid pin wins over a mismatched bundled copy", func(t *testing.T) {
		f := newResolveFixture(t, true, false, true)
		setBundledSHA256ForTest(t, fakeSHA256)
		choice := resolveNRFUtil(false, pinnedConfig(t, f.pinned))
		if choice.command != f.pinned || choice.source != toolSourcePinned || choice.block != "" || len(choice.warnings) != 0 {
			t.Fatalf("choice = %+v, want the pinned tool", choice)
		}
	})
}

func TestResolveNRFUtilDevModeOrder(t *testing.T) {
	t.Run("NRFUTIL_PATH beats pin and a broken config", func(t *testing.T) {
		f := newResolveFixture(t, true, true, true)
		for _, configPath := range []string{pinnedConfig(t, f.pinned), writeConfigFile(t, t.TempDir(), "{")} {
			choice := resolveNRFUtil(true, configPath)
			if choice.command != f.env || choice.source != toolSourceEnv || choice.block != "" {
				t.Fatalf("choice = %+v, want NRFUTIL_PATH", choice)
			}
		}
	})
	t.Run("pin beats bundled", func(t *testing.T) {
		f := newResolveFixture(t, true, false, true)
		choice := resolveNRFUtil(true, pinnedConfig(t, f.pinned))
		if choice.command != f.pinned || choice.source != toolSourcePinned {
			t.Fatalf("choice = %+v, want the pinned tool", choice)
		}
	})
	t.Run("bundled beats PATH", func(t *testing.T) {
		f := newResolveFixture(t, true, false, true)
		choice := resolveNRFUtil(true, noConfigPath(t))
		assertResolvesTo(t, choice.command, f.bundled)
		if choice.source != toolSourceBundled {
			t.Fatalf("choice = %+v", choice)
		}
	})
	t.Run("PATH last", func(t *testing.T) {
		newResolveFixture(t, false, false, true)
		choice := resolveNRFUtil(true, noConfigPath(t))
		if choice.command != "nrfutil" || choice.source != toolSourcePath || len(choice.warnings) != 0 || choice.block != "" {
			t.Fatalf("choice = %+v, want PATH", choice)
		}
	})
	t.Run("missing pin falls back to PATH with a notice", func(t *testing.T) {
		f := newResolveFixture(t, false, false, true)
		configPath := pinnedConfig(t, f.pinned)
		if err := os.Remove(f.pinned); err != nil {
			t.Fatal(err)
		}
		choice := resolveNRFUtil(true, configPath)
		if choice.command != "nrfutil" || choice.source != toolSourcePath || choice.block != "" {
			t.Fatalf("choice = %+v, want PATH", choice)
		}
		if len(choice.warnings) != 1 || choice.warnings[0] != pinnedMissingPathText {
			t.Errorf("warnings = %q; want only %q", choice.warnings, pinnedMissingPathText)
		}
	})
	t.Run("nothing anywhere keeps the upload path open", func(t *testing.T) {
		newResolveFixture(t, false, false, false)
		choice := resolveNRFUtil(true, noConfigPath(t))
		if choice.command != "nrfutil" || choice.source != toolSourcePath || choice.block != "" {
			t.Fatalf("choice = %+v, want PATH lookup without a block", choice)
		}
	})
}

func TestResolveStationNRFUtilWithoutConfigDir(t *testing.T) {
	f := newResolveFixture(t, true, false, false)
	for _, name := range []string{configDirEnv, "HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, "")
	}
	if _, err := stationConfigPath(); err == nil {
		t.Skip("this platform still finds a user config dir")
	}
	choice := resolveStationNRFUtil(false)
	assertResolvesTo(t, choice.command, f.bundled)
	if choice.source != toolSourceBundled || choice.block != "" {
		t.Fatalf("choice = %+v, want bundled as if nothing were pinned", choice)
	}
	if len(choice.warnings) != 1 || !strings.HasPrefix(choice.warnings[0], configDirUnavailableText) || len(choice.warnings[0]) == len(configDirUnavailableText) {
		t.Errorf("warnings = %q, want %q followed by the reason", choice.warnings, configDirUnavailableText)
	}

	var out strings.Builder
	application := startupApp(choice, func(string) toolStatus { return toolStatus{ready: true} }, &out)
	if !strings.Contains(out.String(), choice.warnings[0]+"\n") {
		t.Errorf("console = %q, want the config dir warning", out.String())
	}
	if state := application.currentSnapshot(); len(state.ToolWarnings) != 1 || state.ToolWarnings[0] != choice.warnings[0] {
		t.Errorf("toolWarnings = %q, want the config dir warning on the page", state.ToolWarnings)
	}
}

func TestStartupAppBlockedRunsNothing(t *testing.T) {
	var probes atomic.Int32
	var out strings.Builder
	application := startupApp(nrfutilChoice{block: nrfutilReplacedText, warnings: []string{ignoredNRFUtilPath}}, func(string) toolStatus {
		probes.Add(1)
		return toolStatus{ready: true}
	}, &out)

	if probes.Load() != 0 {
		t.Errorf("probe ran %d times while blocked", probes.Load())
	}
	if !strings.Contains(out.String(), nrfutilReplacedText+"\n") {
		t.Errorf("console = %q, want the block message", out.String())
	}
	state := application.currentSnapshot()
	if !state.ToolBlocked || state.ToolReady || state.ToolMissing || state.ToolMessage != nrfutilReplacedText || state.Command != "" || state.ToolSource != "" {
		t.Errorf("state = %+v", state)
	}
	if len(state.ToolWarnings) != 1 {
		t.Errorf("toolWarnings = %q", state.ToolWarnings)
	}
}

func TestStartupAppWithoutToolProbesNothing(t *testing.T) {
	var probes atomic.Int32
	var out strings.Builder
	application := startupApp(nrfutilChoice{block: nrfutilUnavailableText, warnings: []string{pathNotAdoptedText}}, func(string) toolStatus {
		probes.Add(1)
		return toolStatus{ready: true}
	}, &out)
	if probes.Load() != 0 {
		t.Errorf("probe ran %d times without a tool", probes.Load())
	}
	if out.String() != pathNotAdoptedText+"\n"+nrfutilUnavailableText+"\n" {
		t.Errorf("console = %q", out.String())
	}
	state := application.currentSnapshot()
	if !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilUnavailableText || state.Command != "" {
		t.Errorf("state = %+v", state)
	}
	if len(state.ToolWarnings) != 1 || state.ToolWarnings[0] != pathNotAdoptedText {
		t.Errorf("toolWarnings = %q, want the PATH notice on the page", state.ToolWarnings)
	}
}

func TestStartupAppBlockedPinLogsRejectedPath(t *testing.T) {
	choice := nrfutilChoice{block: nrfutilReplacedText, rejectedPath: "/opt/fake/nrfutil", rejectedSource: toolSourcePinned}
	application := startupApp(choice, nil, io.Discard)
	want := "工具檢查：nrfutil 來源：釘選（設定檔），未採用：/opt/fake/nrfutil；J-Link 軟體：未檢查（nrfutil 或 device 命令未就緒）；狀態：" + nrfutilReplacedText
	if got := application.toolCheckLine("工具檢查："); got != want {
		t.Errorf("toolCheckLine = %q, want %q", got, want)
	}
	if got := startupApp(nrfutilChoice{block: nrfutilConfigInvalidText}, nil, io.Discard).toolCheckLine("工具檢查："); strings.Contains(got, "未採用") {
		t.Errorf("toolCheckLine for an unreadable config = %q, want no rejected source", got)
	}
	state := application.currentSnapshot()
	if state.ToolMessage != nrfutilReplacedText || strings.Contains(state.ToolMessage, "/opt/fake/nrfutil") || state.ToolSource != "" {
		t.Errorf("state = %+v; the page must not carry the path", state)
	}
}

func TestRejectedTextKeepsAPathWithANewlineOnOneLine(t *testing.T) {
	choice := nrfutilChoice{block: nrfutilReplacedText, rejectedPath: "/opt/fake\n[PASS] nrfutil：偽造的一行", rejectedSource: toolSourcePinned}
	if got := choice.rejectedText(); strings.ContainsAny(got, "\r\n") || got != "nrfutil 來源：釘選（設定檔），未採用：/opt/fake [PASS] nrfutil：偽造的一行" {
		t.Errorf("rejectedText = %q, want it on one line", got)
	}
}

func TestStartupAppReportsSource(t *testing.T) {
	application := startupApp(nrfutilChoice{command: "/opt/fake/nrfutil", source: toolSourcePinned}, func(string) toolStatus {
		return toolStatus{ready: true, deviceReady: true, message: "ok", path: "/opt/fake/nrfutil"}
	}, io.Discard)
	state := application.currentSnapshot()
	if state.ToolSource != toolSourcePinned || !state.ToolReady || state.ToolBlocked {
		t.Errorf("state = %+v", state)
	}
}

func TestBlockedToolRefusesEveryNRFUtilEndpoint(t *testing.T) {
	for _, block := range []string{nrfutilReplacedText, nrfutilConfigInvalidText, nrfutilUnavailableText} {
		t.Run(block, func(t *testing.T) {
			var runs, probes atomic.Int32
			application := startupApp(nrfutilChoice{block: block}, nil, io.Discard)
			application.run = func(context.Context, string, []string, io.Writer) error {
				runs.Add(1)
				return nil
			}
			application.probe = func(string) toolStatus {
				probes.Add(1)
				return toolStatus{ready: true}
			}
			var runLog bytes.Buffer
			application.runLog = &runLog
			application.inflightDir = filepath.Join(t.TempDir(), inflightDirName)

			for _, tc := range []struct {
				name    string
				handler http.HandlerFunc
				request *http.Request
			}{
				{"flash", application.handleFlash, flashRequest(t, "L", "app.hex", ":00000001FF\n")},
				{"detect", application.handleDetect, httptest.NewRequest(http.MethodPost, "/api/detect", nil)},
				{"install-device", application.handleInstallDevice, httptest.NewRequest(http.MethodPost, "/api/install-device", nil)},
			} {
				recorder := httptest.NewRecorder()
				tc.handler(recorder, tc.request)
				if recorder.Code != http.StatusConflict {
					t.Errorf("%s: status = %d, want 409", tc.name, recorder.Code)
				}
				if got := decodeAPIError(t, recorder); got != block {
					t.Errorf("%s: error = %q, want %q", tc.name, got, block)
				}
			}
			if runs.Load() != 0 || probes.Load() != 0 {
				t.Errorf("nrfutil ran %d times and was probed %d times while blocked", runs.Load(), probes.Load())
			}
			if application.isBusy() {
				t.Error("a refused request left the app busy")
			}
			if runLog.Len() != 0 {
				t.Errorf("a refused request wrote to the run log:\n%s", runLog.String())
			}
			if _, err := os.Stat(application.inflightDir); err == nil {
				t.Error("a refused request wrote an unconfirmed-flash marker")
			}
		})
	}
}

func TestDevUploadClearsTheBlock(t *testing.T) {
	isolateTemp(t)
	application := startupApp(nrfutilChoice{block: nrfutilConfigInvalidText}, nil, io.Discard)
	application.devMode = true
	application.probe = func(path string) toolStatus {
		return toolStatus{ready: true, deviceReady: true, message: "ok", path: path}
	}
	recorder := httptest.NewRecorder()
	application.handleTool(recorder, toolRequest(t, "nrfutil", fakeToolBinary()))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	state := application.currentSnapshot()
	if state.ToolBlocked || !state.ToolReady || state.ToolSource != toolSourceUpload {
		t.Fatalf("state = %+v, want the upload adopted and the block cleared", state)
	}
	if application.toolBlockMessage() != "" {
		t.Error("the block message survived the upload")
	}
}

func TestDevUploadDropsTheRejectedPinFromTheLog(t *testing.T) {
	isolateTemp(t)
	choice := nrfutilChoice{block: nrfutilReplacedText, rejectedPath: "/opt/fake/nrfutil", rejectedSource: toolSourcePinned}
	application := startupApp(choice, nil, io.Discard)
	application.devMode = true
	application.probe = func(path string) toolStatus {
		return toolStatus{ready: true, deviceReady: true, message: "ok", path: path}
	}
	var runLog bytes.Buffer
	application.runLog = &runLog
	recorder := httptest.NewRecorder()
	application.handleTool(recorder, toolRequest(t, "nrfutil", fakeToolBinary()))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	line := runLog.String()
	if !strings.HasPrefix(line, "工具檢查（更新）：nrfutil 來源：上傳；") || strings.Contains(line, "未採用") {
		t.Errorf("run log = %q, want the update line without the rejected pin", line)
	}
}
