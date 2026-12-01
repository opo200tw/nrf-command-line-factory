package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func fakeToolBinary() string {
	return string(toolMagics(runtime.GOOS)[0]) + "fake-binary"
}

func assertStoredToolPath(t *testing.T, tempDir, path string) {
	t.Helper()
	dir := filepath.Dir(path)
	if filepath.Dir(dir) != tempDir || !strings.HasPrefix(filepath.Base(dir), "nrf-factory-tool-") {
		t.Errorf("tool %q is not inside an nrf-factory-tool-* directory under %q", path, tempDir)
	}
	base := filepath.Base(path)
	if !strings.HasPrefix(base, "nrfutil-") || filepath.Ext(base) != toolExt(runtime.GOOS) {
		t.Errorf("tool file name %q, want nrfutil-*%s", base, toolExt(runtime.GOOS))
	}
}

func uploadTool(t *testing.T, application *app, content string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	application.handleTool(recorder, toolRequest(t, "nrfutil", content))
	return recorder
}

func decodeState(t *testing.T, recorder *httptest.ResponseRecorder) snapshot {
	t.Helper()
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return state
}

func TestToolMagicRules(t *testing.T) {
	elf := "\x7fELF\x02\x01"
	machO64BE := "\xfe\xed\xfa\xcf\x00"
	machO64LE := "\xcf\xfa\xed\xfe\x00"
	universal := "\xca\xfe\xba\xbe\x00"
	pe := "MZ\x90\x00"
	script := "#!/bin/sh\necho nrfutil\n"
	batch := "@echo off\r\n"

	tests := []struct {
		goos    string
		content string
		want    bool
	}{
		{"windows", pe, true},
		{"windows", elf, false},
		{"windows", machO64LE, false},
		{"windows", batch, false},
		{"windows", "MZ", false},
		{"darwin", machO64BE, false},
		{"darwin", machO64LE, true},
		{"darwin", universal, true},
		{"darwin", "\xfe\xed\xfa\xce\x00", false},
		{"darwin", elf, false},
		{"darwin", pe, false},
		{"darwin", script, false},
		{"darwin", "\xcf\xfa\xed", false},
		{"linux", elf, true},
		{"linux", machO64LE, false},
		{"linux", pe, false},
		{"linux", script, false},
		{"linux", "\x7fEL", false},
		{"freebsd", elf, true},
		{"freebsd", "", false},
	}
	for _, tt := range tests {
		if got := hasToolMagic([]byte(tt.content), toolMagics(tt.goos)); got != tt.want {
			t.Errorf("%s: hasToolMagic(%q) = %v, want %v", tt.goos, tt.content, got, tt.want)
		}
	}
	if toolExt("windows") != ".exe" || toolExt("darwin") != "" {
		t.Errorf("toolExt: windows = %q, darwin = %q", toolExt("windows"), toolExt("darwin"))
	}
}

func TestToolUploadRejectsNonExecutable(t *testing.T) {
	for name, content := range map[string]string{
		"script":         "#!/bin/sh\necho nrfutil\n",
		"shorter than 4": string(toolMagics(runtime.GOOS)[0][:2]),
		"empty":          "",
	} {
		t.Run(name, func(t *testing.T) {
			tempDir := isolateTemp(t)
			var probeCalls atomic.Int32
			application := newApp("nrfutil", nil, false, "找不到 nrfutil")
			application.devMode = true
			application.probe = func(string) toolStatus {
				probeCalls.Add(1)
				return toolStatus{ready: true}
			}

			recorder := uploadTool(t, application, content)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
			if got, want := decodeAPIError(t, recorder), "不是 nrfutil 執行檔"; got != want {
				t.Errorf("error = %q, want %q", got, want)
			}
			assertToolUntouched(t, application, tempDir, &probeCalls)
			stateRecorder := httptest.NewRecorder()
			application.handleState(stateRecorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
			if command := decodeState(t, stateRecorder).Command; command != "nrfutil" {
				t.Errorf("state command = %q after a rejected upload", command)
			}
		})
	}
}

func TestToolUploadReplacesPreviousUpload(t *testing.T) {
	tempDir := isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus { return toolStatus{ready: true} }

	first := uploadTool(t, application, fakeToolBinary())
	if first.Code != http.StatusOK {
		t.Fatalf("first upload: status = %d, body = %s", first.Code, first.Body.String())
	}
	firstPath := decodeState(t, first).Command
	second := uploadTool(t, application, fakeToolBinary())
	if second.Code != http.StatusOK {
		t.Fatalf("second upload: status = %d, body = %s", second.Code, second.Body.String())
	}
	secondPath := decodeState(t, second).Command

	assertStoredToolPath(t, tempDir, firstPath)
	assertStoredToolPath(t, tempDir, secondPath)
	if firstPath == secondPath {
		t.Fatalf("both uploads were stored at %q", firstPath)
	}
	if filepath.Dir(firstPath) != filepath.Dir(secondPath) {
		t.Errorf("uploads landed in different directories: %q and %q", firstPath, secondPath)
	}
	if _, err := os.Lstat(firstPath); !os.IsNotExist(err) {
		t.Errorf("previous upload %q still exists, Lstat err = %v", firstPath, err)
	}
	if _, err := os.Lstat(secondPath); err != nil {
		t.Errorf("current upload is missing: %v", err)
	}
}

func TestToolUploadKeepsNonUploadedCommand(t *testing.T) {
	tempDir := isolateTemp(t)
	configured := filepath.Join(t.TempDir(), "nrfutil")
	if err := os.WriteFile(configured, []byte(fakeToolBinary()), 0o700); err != nil {
		t.Fatal(err)
	}
	application := newApp(configured, nil, true, "ready")
	application.devMode = true
	application.probe = func(string) toolStatus { return toolStatus{ready: true} }

	recorder := uploadTool(t, application, fakeToolBinary())
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	assertStoredToolPath(t, tempDir, decodeState(t, recorder).Command)
	if _, err := os.Stat(configured); err != nil {
		t.Errorf("the previously configured tool was removed: %v", err)
	}
}

func TestToolUploadLeavesLegacySymlinkAlone(t *testing.T) {
	tempDir := isolateTemp(t)
	target := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(target, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tempDir, "nrf-factory-nrfutil"+toolExt(runtime.GOOS))
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus { return toolStatus{ready: true} }

	recorder := uploadTool(t, application, fakeToolBinary())
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("legacy symlink was touched: info = %v, err = %v", info, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep me" {
		t.Errorf("symlink target changed: %q, %v", data, err)
	}
}

func TestRemoveLegacyToolCopies(t *testing.T) {
	dir := t.TempDir()
	legacy := []string{"nrf-factory-nrfutil", "nrf-factory-nrfutil.exe"}
	for _, name := range legacy {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(dir, "nrf-factory-nrfutil.bak")
	if err := os.WriteFile(other, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	toolDir := filepath.Join(dir, "nrf-factory-tool-123")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}

	if got := removeLegacyToolCopies(dir); got != len(legacy) {
		t.Errorf("removeLegacyToolCopies() = %d, want %d", got, len(legacy))
	}
	for _, name := range legacy {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed, Lstat err = %v", name, err)
		}
	}
	for _, path := range []string{other, toolDir} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s should be kept: %v", filepath.Base(path), err)
		}
	}

	linkDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(target, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "nrf-factory-nrfutil")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if got := removeLegacyToolCopies(linkDir); got != 0 {
		t.Errorf("removeLegacyToolCopies() with a symlink = %d, want 0", got)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("legacy symlink was touched: info = %v, err = %v", info, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep me" {
		t.Errorf("symlink target changed: %q, %v", data, err)
	}
}

func TestToolUploadRecoversDeletedToolDir(t *testing.T) {
	tempDir := isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus { return toolStatus{ready: true} }

	first := uploadTool(t, application, fakeToolBinary())
	if first.Code != http.StatusOK {
		t.Fatalf("first upload: status = %d, body = %s", first.Code, first.Body.String())
	}
	firstPath := decodeState(t, first).Command
	if err := os.RemoveAll(filepath.Dir(firstPath)); err != nil {
		t.Fatal(err)
	}

	second := uploadTool(t, application, fakeToolBinary())
	if second.Code != http.StatusOK {
		t.Fatalf("second upload: status = %d, body = %s", second.Code, second.Body.String())
	}
	secondPath := decodeState(t, second).Command
	assertStoredToolPath(t, tempDir, secondPath)
	if filepath.Dir(secondPath) == filepath.Dir(firstPath) {
		t.Errorf("second upload reused the deleted directory %q", filepath.Dir(firstPath))
	}
	if _, err := os.Lstat(firstPath); !os.IsNotExist(err) {
		t.Errorf("previous upload %q exists again, Lstat err = %v", firstPath, err)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{secondPath, filepath.Dir(secondPath)} {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o700 {
				t.Errorf("%s permissions = %o, want 700", p, got)
			}
		}
	}
	application.removeToolDir()
	if _, err := os.Lstat(filepath.Dir(secondPath)); !os.IsNotExist(err) {
		t.Errorf("recovered tool directory still exists after removeToolDir, Lstat err = %v", err)
	}
}

func TestVerifyToolFile(t *testing.T) {
	dir := t.TempDir()
	content := []byte(fakeToolBinary())
	sum := sha256.Sum256(content)
	path := filepath.Join(dir, "nrfutil")
	if err := os.WriteFile(path, content, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := verifyToolFile(path, sum); err != nil {
		t.Errorf("matching file: %v", err)
	}
	if err := verifyToolFile(path, sha256.Sum256([]byte("other"))); err == nil {
		t.Error("hash mismatch was accepted")
	}
	if err := verifyToolFile(filepath.Join(dir, "missing"), sum); err == nil {
		t.Error("missing file was accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if err := verifyToolFile(link, sum); err == nil {
		t.Error("symlink was accepted")
	}
}

func TestRemoveToolDir(t *testing.T) {
	isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus { return toolStatus{ready: true} }

	recorder := uploadTool(t, application, fakeToolBinary())
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	dir := filepath.Dir(decodeState(t, recorder).Command)

	application.removeToolDir()

	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("tool directory %q still exists, Lstat err = %v", dir, err)
	}
	application.removeToolDir()
}
