package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const testedCoreVersion = "8.2.0"

var errNRFUtilLockHeld = errors.New("nRF Util install lock is held by another process")

const (
	nrfutilHomeDirName         = "nrfutil-home"
	nrfutilLockName            = "install.lock"
	nrfutilReadySuffix         = ".ready"
	nrfutilAbsentBootstrapName = "bootstrap-never-created.tar.gz"
)

// Launcher 1.4.0 on macOS arm64 and on the GitHub-hosted Windows x64 runner
// (2026-12-03): "device --version" without the device command exits 1 and its
// first line starts with this text.
const nrfutilDeviceMissingText = "Error: nrfutil command `device` not found."

const (
	nrfutilInstallDeadline = 3 * time.Minute
	// The first run of a freshly unpacked executable can be held by an
	// antivirus scan, so verification gets more than probeTimeout.
	nrfutilVerifyTimeout = 30 * time.Second
	nrfutilLockPoll      = 500 * time.Millisecond
	// A force-killed nrfutil can keep files of the version directory open on
	// Windows for a moment after it is gone.
	nrfutilRemoveAttempts = 10
	nrfutilRemoveDelay    = 300 * time.Millisecond
	// Windows 11 VM with Defender real-time protection (2026-12-05, issue 138):
	// a freshly unpacked nrfutil-device.exe stayed locked up to 9.0 s before
	// its first run and up to 6.6 s after it, and one install failed after
	// more than 10 s. Attempts walk the whole directory and their own time
	// varies, so the limit is a duration.
	nrfutilSyncWait  = 60 * time.Second
	nrfutilSyncDelay = 250 * time.Millisecond
)

const (
	nrfutilStateDirUnavailableText = "無法取得 nRF Util 安裝目錄："
	nrfutilPackageMissingText      = "找不到內附的 nRF Util 套件檔，請放上完整的 release 資料夾"
	nrfutilPackageReplacedText     = "內附的 nRF Util 套件檔已被更換（雜湊不符），請重新解壓同一版的 release zip"
	nrfutilLockTimeoutText         = "另一個 nRF Factory 正在安裝 nRF Util，請稍候重新啟動程式"
	nrfutilWaitingText             = "另一個 nRF Factory 正在檢查或安裝 nRF Util，等待它完成…"
	nrfutilFlashActiveText         = "另一個 nRF Factory 正在燒錄或剛被結束，暫不安裝 nRF Util；請等燒錄結束後重新啟動"
	nrfutilDirInUseText            = "nRF Util 安裝目錄仍在使用中（可能有上一次沒有結束的 nrfutil），請稍候再重新啟動程式"
	nrfutilInstallFailedText       = "nRF Util 安裝失敗，請重新啟動程式；仍然如此請聯絡工程人員"
	nrfutilBuildIncompleteText     = "這個版本的建置缺少內附套件檔的雜湊，無法安裝 nRF Util，請聯絡工程人員"
	nrfutilCheckingText            = "正在檢查 nRF Util…"
	nrfutilInstallingText          = "正在安裝 nRF Util…"
	nrfutilHomeLabel               = "nRF Util 安裝目錄："
	nrfutilInstallAbortedText      = "nRF Util 安裝已中止，下次啟動會重新安裝"
	nrfutilCheckAbortedText        = "nRF Util 檢查已中止"
	nrfutilPackageRejectedPrefix   = "nRF Util 套件檔未採用："
	nrfutilInstallStartPrefix      = "安裝 nRF Util 開始："
	nrfutilInstallResultPrefix     = "安裝 nRF Util 結果："
)

const (
	nrfutilReasonFirstInstall   = "首次安裝"
	nrfutilReasonIncomplete     = "上次安裝未完成"
	nrfutilReasonDamaged        = "版本不符或目錄損壞"
	nrfutilReasonPackageChanged = "套件檔已更換"
)

type nrfutilVersions struct {
	core, device string
}

func pinnedNRFUtilVersions() nrfutilVersions {
	return nrfutilVersions{core: testedCoreVersion, device: testedDeviceVersion}
}

func (v nrfutilVersions) dirName() string {
	return "core-" + v.core + "-device-" + v.device
}

func (v nrfutilVersions) label() string {
	return "core " + v.core + "、device " + v.device
}

func nrfutilVersionMismatchText(actual, want nrfutilVersions) string {
	return "nRF Util 版本不符（" + actual.label() + "；應為 " + want.label() + "），請聯絡工程人員"
}

// nrfutilTargetTriple has no unsupported-platform branch: a platform without
// released packages simply finds no file of that name.
func nrfutilTargetTriple(goos, goarch string) string {
	arch := goarch
	switch goarch {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	}
	switch goos {
	case "windows":
		return arch + "-pc-windows-msvc"
	case "darwin":
		return arch + "-apple-darwin"
	case "linux":
		// Not checked against any Nordic file name: releases ship only Windows
		// and macOS, and this name only lets tests run the flow on Linux CI.
		return arch + "-unknown-linux-gnu"
	}
	return arch + "-unknown-" + goos
}

func nrfutilPackageNames(v nrfutilVersions) (core, device string) {
	triple := nrfutilTargetTriple(runtime.GOOS, runtime.GOARCH)
	return "nrfutil-" + triple + "-" + v.core + ".tar.gz", "nrfutil-device-" + triple + "-" + v.device + ".tar.gz"
}

type nrfutilPackageState int

const (
	nrfutilPackageMissing nrfutilPackageState = iota
	nrfutilPackageOK
	nrfutilPackageRejected
)

type nrfutilPackage struct {
	path   string
	state  nrfutilPackageState
	sha256 string
}

type nrfutilPackages struct {
	core, device nrfutilPackage
}

func (p nrfutilPackages) bothOK() bool {
	return p.core.state == nrfutilPackageOK && p.device.state == nrfutilPackageOK
}

func (p nrfutilPackages) anyMissing() bool {
	return p.core.state == nrfutilPackageMissing || p.device.state == nrfutilPackageMissing
}

func (p nrfutilPackages) rejectedPaths() []string {
	var paths []string
	for _, pkg := range []nrfutilPackage{p.core, p.device} {
		if pkg.state == nrfutilPackageRejected {
			paths = append(paths, pkg.path)
		}
	}
	return paths
}

// findNRFUtilPackages takes both files from the first directory that holds
// either of them, so the two packages always come from the same 3rd. An empty
// expected hash marks a development build: the file is used unchecked, but its
// hash is still recorded so a replaced package triggers a reinstall.
func findNRFUtilPackages(dirs []string, v nrfutilVersions, coreSHA256, deviceSHA256 string) nrfutilPackages {
	coreName, deviceName := nrfutilPackageNames(v)
	for _, dir := range dirs {
		corePath, devicePath := filepath.Join(dir, coreName), filepath.Join(dir, deviceName)
		if !pathExists(corePath) && !pathExists(devicePath) {
			continue
		}
		return nrfutilPackages{core: checkNRFUtilPackage(corePath, coreSHA256), device: checkNRFUtilPackage(devicePath, deviceSHA256)}
	}
	return nrfutilPackages{}
}

func checkNRFUtilPackage(path, want string) nrfutilPackage {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nrfutilPackage{path: path}
	}
	rejected := nrfutilPackage{path: path, state: nrfutilPackageRejected}
	if err != nil {
		return rejected
	}
	if !info.Mode().IsRegular() {
		return nrfutilPackage{path: path}
	}
	sum, err := hashFile(path)
	if err != nil || (want != "" && sum != want) {
		return rejected
	}
	return nrfutilPackage{path: path, state: nrfutilPackageOK, sha256: sum}
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

type nrfutilReadyMarker struct {
	Core                string `json:"core"`
	Device              string `json:"device"`
	CorePackageSHA256   string `json:"corePackageSHA256"`
	DevicePackageSHA256 string `json:"devicePackageSHA256"`
}

func readReadyMarker(path string) (nrfutilReadyMarker, error) {
	var marker nrfutilReadyMarker
	data, err := os.ReadFile(path)
	if err != nil {
		return marker, err
	}
	err = json.Unmarshal(data, &marker)
	return marker, err
}

func (m nrfutilReadyMarker) versionsMatch(v nrfutilVersions) bool {
	return m.Core == v.core && m.Device == v.device
}

// matches compares hashes only for packages found this time, so an installed
// station that no longer has its 3rd stays ready.
func (m nrfutilReadyMarker) matches(v nrfutilVersions, p nrfutilPackages) bool {
	if !m.versionsMatch(v) {
		return false
	}
	if p.core.state == nrfutilPackageOK && m.CorePackageSHA256 != p.core.sha256 {
		return false
	}
	if p.device.state == nrfutilPackageOK && m.DevicePackageSHA256 != p.device.sha256 {
		return false
	}
	return true
}

func writeReadyMarker(path string, marker nrfutilReadyMarker) error {
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tempPath)
		}
	}()
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	committed = true
	return nil
}

// The zero value is rejected: an env left unset by a failed check must not run
// nrfutil, and only developer mode deliberately passes the environment through.
type nrfutilEnv struct {
	home, bootstrap string
	passthrough     bool
}

var errNRFUtilEnvInvalid = errors.New("nrfutil environment was not set up by the install flow")

func passthroughNRFUtilEnv() nrfutilEnv {
	return nrfutilEnv{passthrough: true}
}

// newNRFUtilEnv never leaves the bootstrap variable empty: without a verified
// core package it points at a path the program never creates, so a launcher
// that finds no core fails instead of fetching the latest one from the network.
func newNRFUtilEnv(root, home string, core nrfutilPackage) (nrfutilEnv, error) {
	if core.state == nrfutilPackageOK {
		return nrfutilEnv{home: home, bootstrap: core.path}, nil
	}
	absent := filepath.Join(root, nrfutilAbsentBootstrapName)
	if err := os.RemoveAll(absent); err != nil {
		return nrfutilEnv{}, err
	}
	return nrfutilEnv{home: home, bootstrap: absent}, nil
}

func nrfutilEnviron(base []string, env nrfutilEnv) ([]string, error) {
	if env.passthrough {
		if env.home != "" || env.bootstrap != "" {
			return nil, errNRFUtilEnvInvalid
		}
		return base, nil
	}
	if env.home == "" || env.bootstrap == "" {
		return nil, errNRFUtilEnvInvalid
	}
	environ := make([]string, 0, len(base)+2)
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if envKeyEqual(key, "NRFUTIL_HOME") || envKeyEqual(key, "NRFUTIL_BOOTSTRAP_TARBALL_PATH") {
			continue
		}
		environ = append(environ, entry)
	}
	return append(environ, "NRFUTIL_HOME="+env.home, "NRFUTIL_BOOTSTRAP_TARBALL_PATH="+env.bootstrap), nil
}

func envKeyEqual(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func nrfutilCommand(ctx context.Context, command string, base []string, env nrfutilEnv, args ...string) (*exec.Cmd, error) {
	environ, err := nrfutilEnviron(base, env)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = environ
	isolateCommand(cmd)
	cmd.Cancel = func() error { return killCommandTree(cmd) }
	cmd.WaitDelay = probeWaitDelay
	return cmd, nil
}

type nrfutilRun struct {
	args     []string
	output   string
	err      error
	ctxErr   error
	exitCode int
}

func (r nrfutilRun) describe() string {
	text := "nrfutil " + strings.Join(r.args, " ") + "："
	switch {
	case r.ctxErr != nil:
		text += r.ctxErr.Error()
	case r.err != nil:
		text += r.err.Error()
	default:
		text += "結束碼 0"
	}
	if output := strings.TrimSpace(r.output); output != "" {
		text += "；輸出：" + output
	}
	return logSafe(text)
}

func runNRFUtil(ctx context.Context, timeout time.Duration, command string, base []string, env nrfutilEnv, args ...string) nrfutilRun {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd, err := nrfutilCommand(ctx, command, base, env, args...)
	if err != nil {
		return nrfutilRun{args: args, err: err}
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err = cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		killExitedCommandTree(cmd)
		if ctx.Err() == nil {
			err = nil
		}
	}
	run := nrfutilRun{args: args, output: output.String(), err: err, ctxErr: ctx.Err()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		run.exitCode = exitErr.ExitCode()
	}
	return run
}

type nrfutilVersionClass int

const (
	nrfutilVersionCannotRun nrfutilVersionClass = iota
	nrfutilVersionMatch
	nrfutilVersionMismatch
	nrfutilDeviceMissing
)

type nrfutilVersionResult struct {
	class   nrfutilVersionClass
	line    string
	version string
}

// nrfutilVersionToken takes the whole word after the name, so 8.2.0-rc1 or
// 8.2.01 never compares equal to 8.2.0.
func nrfutilVersionToken(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	return fields[1]
}

// hasLineWithPrefix accepts notices before the line, as the version parsing
// does: missing that case would classify the station as "cannot run", which
// never reinstalls, while a false match costs only one reinstall.
func hasLineWithPrefix(output, prefix string) bool {
	for _, line := range strings.FieldsFunc(output, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			return true
		}
	}
	return false
}

// classifyNRFUtilVersion treats a timeout as "cannot run", never as missing:
// reinstalling on a timeout would make a slow station reinstall on every start.
func classifyNRFUtilVersion(run nrfutilRun, pattern *regexp.Regexp, want string, device bool) nrfutilVersionResult {
	if run.ctxErr != nil {
		return nrfutilVersionResult{}
	}
	if run.err != nil {
		if device && run.exitCode > 0 && hasLineWithPrefix(run.output, nrfutilDeviceMissingText) {
			return nrfutilVersionResult{class: nrfutilDeviceMissing}
		}
		return nrfutilVersionResult{}
	}
	line, ok := findVersionLine(run.output, pattern)
	if !ok {
		return nrfutilVersionResult{}
	}
	version := nrfutilVersionToken(line)
	class := nrfutilVersionMismatch
	if version == want {
		class = nrfutilVersionMatch
	}
	return nrfutilVersionResult{class: class, line: line, version: version}
}

type nrfutilInstallFailure int

const (
	nrfutilNoFailure nrfutilInstallFailure = iota
	nrfutilFailStateDir
	nrfutilFailPackageMissing
	nrfutilFailPackageReplaced
	nrfutilFailLockTimeout
	nrfutilFailFlashActive
	nrfutilFailDirInUse
	nrfutilFailCannotRun
	nrfutilFailInstall
	nrfutilFailVersionMismatch
	nrfutilFailAborted
	nrfutilFailBuildIncomplete
)

type nrfutilInstallResult struct {
	ready          bool
	installed      bool
	installStarted bool
	failure        nrfutilInstallFailure
	message        string
	rejectedPaths  []string
	home           string
	coreVersion    string
	deviceVersion  string
	env            nrfutilEnv
}

func (r nrfutilInstallResult) versionMismatch() bool {
	return r.failure == nrfutilFailVersionMismatch
}

func nrfutilFailed(failure nrfutilInstallFailure, message string) nrfutilInstallResult {
	return nrfutilInstallResult{failure: failure, message: message}
}

type nrfutilInstallOptions struct {
	command             string
	baseEnv             []string
	stateDir            func() (string, error)
	packageDirs         []string
	corePackageSHA256   string
	devicePackageSHA256 string
	versions            nrfutilVersions
	// flashActive reports a flash in progress, or one just killed, in any
	// instance; an existing version directory is not deleted under it.
	flashActive    func() bool
	log            io.Writer
	onWait         func()
	onInstallStart func()
	deadline       time.Duration
	probeTimeout   time.Duration
	verifyTimeout  time.Duration
	lockPoll       time.Duration
	removeAll      func(string) error
	syncTree       func(string) error
	removeAttempts int
	removeDelay    time.Duration
	syncWait       time.Duration
	syncDelay      time.Duration
}

func defaultNRFUtilInstallOptions(command string, corePackageSHA256, devicePackageSHA256 string, flashActive func() bool, log io.Writer) nrfutilInstallOptions {
	return nrfutilInstallOptions{
		command:             command,
		baseEnv:             os.Environ(),
		stateDir:            stateDir,
		packageDirs:         bundledNRFUtilDirs(),
		corePackageSHA256:   corePackageSHA256,
		devicePackageSHA256: devicePackageSHA256,
		versions:            pinnedNRFUtilVersions(),
		flashActive:         flashActive,
		log:                 log,
		deadline:            nrfutilInstallDeadline,
		probeTimeout:        probeTimeout,
		verifyTimeout:       nrfutilVerifyTimeout,
		lockPoll:            nrfutilLockPoll,
		removeAll:           os.RemoveAll,
		syncTree:            syncNRFUtilTree,
		removeAttempts:      nrfutilRemoveAttempts,
		removeDelay:         nrfutilRemoveDelay,
		syncWait:            nrfutilSyncWait,
		syncDelay:           nrfutilSyncDelay,
	}
}

func (o nrfutilInstallOptions) logf(format string, args ...any) {
	if o.log != nil {
		fmt.Fprintf(o.log, format+"\n", args...)
	}
}

// ensureNRFUtilInstalled installs at most once per call, so a station whose
// install keeps failing does not reinstall in a loop.
func ensureNRFUtilInstalled(ctx context.Context, o nrfutilInstallOptions) nrfutilInstallResult {
	result := o.ensure(ctx)
	if !result.ready && errors.Is(ctx.Err(), context.Canceled) {
		home := result.home
		message := nrfutilCheckAbortedText
		if result.installStarted {
			message = nrfutilInstallAbortedText
		}
		result = nrfutilFailed(nrfutilFailAborted, message)
		result.home = home
	}
	return result
}

func (o nrfutilInstallOptions) ensure(parent context.Context) nrfutilInstallResult {
	ctx, cancel := context.WithTimeout(parent, o.deadline)
	defer cancel()
	if o.flashActive == nil {
		o.logf("nRF Util 確認與安裝流程缺少燒錄中的判斷，不執行")
		return nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
	}
	state, err := o.stateDir()
	if err == nil {
		state, err = filepath.Abs(state)
	}
	root := filepath.Join(state, nrfutilHomeDirName)
	if err == nil {
		err = makePrivateDir(root)
	}
	if err != nil {
		o.logf("%s", logSafe(nrfutilStateDirUnavailableText+err.Error()))
		return nrfutilFailed(nrfutilFailStateDir, nrfutilStateDirUnavailableText+err.Error())
	}
	lock, result := o.lock(ctx, root)
	if lock != nil {
		result = o.checkAndInstall(ctx, root)
		unlockNRFUtilHome(lock)
	}
	result.home = filepath.Join(root, o.versions.dirName())
	return result
}

func (o nrfutilInstallOptions) lock(ctx context.Context, root string) (*os.File, nrfutilInstallResult) {
	path := filepath.Join(root, nrfutilLockName)
	waited := false
	for {
		file, err := tryLockNRFUtilHome(path)
		if err == nil {
			return file, nrfutilInstallResult{}
		}
		if !errors.Is(err, errNRFUtilLockHeld) {
			o.logf("%s", logSafe("nRF Util 安裝目錄的鎖無法取得："+err.Error()))
			return nil, nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
		}
		if !waited {
			waited = true
			o.logf("%s", nrfutilWaitingText)
			if o.onWait != nil {
				o.onWait()
			}
		}
		select {
		case <-ctx.Done():
			return nil, nrfutilFailed(nrfutilFailLockTimeout, nrfutilLockTimeoutText)
		case <-time.After(o.lockPoll):
		}
	}
}

// checkAndInstall runs with the lock held and always decides from the files on
// disk, so a process that waited for another one picks up its finished install
// or takes over its failed one.
func (o nrfutilInstallOptions) checkAndInstall(ctx context.Context, root string) nrfutilInstallResult {
	packages := findNRFUtilPackages(o.packageDirs, o.versions, o.corePackageSHA256, o.devicePackageSHA256)
	if rejected := packages.rejectedPaths(); len(rejected) > 0 {
		for _, path := range rejected {
			o.logf("%s", nrfutilPackageRejectedPrefix+logSafe(path))
		}
		result := nrfutilFailed(nrfutilFailPackageReplaced, nrfutilPackageReplacedText)
		result.rejectedPaths = rejected
		return result
	}
	home := filepath.Join(root, o.versions.dirName())
	markerPath := home + nrfutilReadySuffix
	env, err := newNRFUtilEnv(root, home, packages.core)
	if err != nil {
		o.logf("%s", logSafe("無法清除 nRF Util 的 bootstrap 路徑："+err.Error()))
		return nrfutilFailed(nrfutilFailDirInUse, nrfutilDirInUseText)
	}

	marker, markerErr := readReadyMarker(markerPath)
	homeExists := dirExists(home)
	var reason string
	switch {
	case markerErr == nil && !homeExists:
		_ = os.Remove(markerPath)
		reason = nrfutilReasonFirstInstall
	case markerErr == nil && marker.matches(o.versions, packages):
		result, reinstall := o.confirm(ctx, env)
		if !reinstall {
			if result.ready && packages.anyMissing() {
				o.logf("找不到內附的 nRF Util 套件檔，沿用已安裝的 nRF Util（%s）", o.versions.label())
			}
			return result
		}
		reason = nrfutilReasonDamaged
	case markerErr == nil && marker.versionsMatch(o.versions):
		reason = nrfutilReasonPackageChanged
	case errors.Is(markerErr, fs.ErrNotExist) && !homeExists:
		reason = nrfutilReasonFirstInstall
	default:
		reason = nrfutilReasonIncomplete
	}

	if !packages.bothOK() {
		return nrfutilFailed(nrfutilFailPackageMissing, nrfutilPackageMissingText)
	}
	if homeExists && o.flashActive() {
		return nrfutilFailed(nrfutilFailFlashActive, nrfutilFlashActiveText)
	}
	o.logf("%s%s（%s）", nrfutilInstallStartPrefix, o.versions.label(), reason)
	if o.onInstallStart != nil {
		o.onInstallStart()
	}
	result := o.install(ctx, home, markerPath, env, packages)
	switch {
	case result.ready:
		o.logf("%s完成", nrfutilInstallResultPrefix)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		result = nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
		o.logf("%s逾時", nrfutilInstallResultPrefix)
	case ctx.Err() != nil:
		o.logf("%s已中止", nrfutilInstallResultPrefix)
	default:
		o.logf("%s失敗：%s", nrfutilInstallResultPrefix, result.message)
	}
	result.installStarted = true
	return result
}

func (o nrfutilInstallOptions) confirm(ctx context.Context, env nrfutilEnv) (nrfutilInstallResult, bool) {
	coreRun := runNRFUtil(ctx, o.probeTimeout, o.command, o.baseEnv, env, "--version")
	core := classifyNRFUtilVersion(coreRun, coreVersionLine, o.versions.core, false)
	switch core.class {
	case nrfutilVersionMismatch:
		o.logf("%s", logSafe("nRF Util 版本不符，將重新安裝："+core.line))
		return nrfutilInstallResult{}, true
	case nrfutilVersionMatch:
	default:
		o.logf("%s", coreRun.describe())
		return nrfutilFailed(nrfutilFailCannotRun, nrfutilCannotRunText), false
	}
	deviceRun := runNRFUtil(ctx, o.probeTimeout, o.command, o.baseEnv, env, "device", "--version")
	device := classifyNRFUtilVersion(deviceRun, deviceVersionLine, o.versions.device, true)
	switch device.class {
	case nrfutilVersionMatch:
		return nrfutilInstallResult{ready: true, home: env.home, coreVersion: core.line, deviceVersion: device.line, env: env}, false
	case nrfutilVersionMismatch, nrfutilDeviceMissing:
		o.logf("%s", deviceRun.describe())
		return nrfutilInstallResult{}, true
	}
	o.logf("%s", deviceRun.describe())
	return nrfutilFailed(nrfutilFailCannotRun, nrfutilCannotRunText), false
}

func (o nrfutilInstallOptions) install(ctx context.Context, home, markerPath string, env nrfutilEnv, packages nrfutilPackages) nrfutilInstallResult {
	for _, path := range []string{markerPath, home} {
		if err := o.removeWithRetry(ctx, path); err != nil {
			o.logf("%s", logSafe("無法刪除 "+path+"："+err.Error()))
			return nrfutilFailed(nrfutilFailDirInUse, nrfutilDirInUseText)
		}
	}
	if err := makePrivateDir(home); err != nil {
		o.logf("%s", logSafe("無法建立 "+home+"："+err.Error()))
		return nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
	}
	for _, args := range [][]string{{"--version"}, {"install", "--tarball", packages.device.path}} {
		run := runNRFUtil(ctx, 0, o.command, o.baseEnv, env, args...)
		if run.err != nil || run.ctxErr != nil {
			o.logf("%s", run.describe())
			return nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
		}
	}
	coreRun := runNRFUtil(ctx, o.verifyTimeout, o.command, o.baseEnv, env, "--version")
	deviceRun := runNRFUtil(ctx, o.verifyTimeout, o.command, o.baseEnv, env, "device", "--version")
	core := classifyNRFUtilVersion(coreRun, coreVersionLine, o.versions.core, false)
	device := classifyNRFUtilVersion(deviceRun, deviceVersionLine, o.versions.device, true)
	for _, check := range []struct {
		run   nrfutilRun
		class nrfutilVersionClass
	}{{coreRun, core.class}, {deviceRun, device.class}} {
		switch check.class {
		case nrfutilVersionCannotRun:
			o.logf("%s", check.run.describe())
			return nrfutilFailed(nrfutilFailCannotRun, nrfutilCannotRunText)
		case nrfutilDeviceMissing:
			o.logf("%s", check.run.describe())
			return nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
		}
	}
	if core.class != nrfutilVersionMatch || device.class != nrfutilVersionMatch {
		return nrfutilFailed(nrfutilFailVersionMismatch, nrfutilVersionMismatchText(nrfutilVersions{core: core.version, device: device.version}, o.versions))
	}
	// A marker on disk over executables that never reached it reads as "cannot run" on every later start and never reinstalls.
	syncTries := 0
	var syncLastErr error
	syncStart := time.Now()
	syncCtx, cancelSync := context.WithTimeout(ctx, o.syncWait)
	syncErr := retryNRFUtil(syncCtx, math.MaxInt, o.syncDelay, func() error {
		err := o.syncTree(home)
		syncTries++
		if err != nil {
			syncLastErr = err
		}
		return err
	})
	cancelSync()
	syncElapsed := time.Since(syncStart).Seconds()
	if syncErr != nil {
		o.logf("%s", logSafe(fmt.Sprintf("無法把 %s 同步到磁碟：%s（嘗試 %d 次，共 %.1f 秒）", home, syncErr.Error(), syncTries, syncElapsed)))
		return nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
	}
	if syncTries > 1 {
		o.logf("%s", logSafe(fmt.Sprintf("nRF Util 版本目錄的磁碟同步在第 %d 次嘗試成功（共 %.1f 秒）；最後一次被擋：%s", syncTries, syncElapsed, syncLastErr.Error())))
	}
	if ctx.Err() != nil {
		return nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
	}
	marker := nrfutilReadyMarker{Core: o.versions.core, Device: o.versions.device, CorePackageSHA256: packages.core.sha256, DevicePackageSHA256: packages.device.sha256}
	if err := writeReadyMarker(markerPath, marker); err != nil {
		o.logf("%s", logSafe("無法寫入完成標記："+err.Error()))
		return nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
	}
	return nrfutilInstallResult{ready: true, installed: true, home: home, coreVersion: core.line, deviceVersion: device.line, env: env}
}

func (o nrfutilInstallOptions) removeWithRetry(ctx context.Context, path string) error {
	return retryNRFUtil(ctx, o.removeAttempts, o.removeDelay, func() error { return o.removeAll(path) })
}

func retryNRFUtil(ctx context.Context, attempts int, delay time.Duration, try func() error) error {
	for attempt := 1; ; attempt++ {
		err := try()
		if err == nil || attempt >= attempts {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
	}
}

func syncNRFUtilTree(root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			return syncNRFUtilDir(path)
		case d.Type().IsRegular():
			return syncNRFUtilFile(path)
		}
		return nil
	})
}

// Windows cannot flush a directory handle, so only Unix reports the error.
func syncNRFUtilDir(path string) error {
	err := syncOpenedFile(path, os.O_RDONLY)
	if runtime.GOOS == "windows" {
		return nil
	}
	return err
}

// Unix opens read-only because installed executables can lack the write bit.
// Windows flushes only through a handle with write access, and installed files
// can be read-only, so the read-only attribute is lifted for the flush and put back.
func syncNRFUtilFile(path string) error {
	if runtime.GOOS != "windows" {
		return syncOpenedFile(path, os.O_RDONLY)
	}
	err := syncOpenedFile(path, os.O_RDWR)
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	info, statErr := os.Stat(path)
	if statErr != nil || info.Mode().Perm()&0o200 != 0 {
		return err
	}
	mode := info.Mode().Perm()
	if err := os.Chmod(path, mode|0o200); err != nil {
		return err
	}
	syncErr := syncOpenedFile(path, os.O_RDWR)
	return errors.Join(syncErr, os.Chmod(path, mode))
}

func syncOpenedFile(path string, flag int) error {
	file, err := os.OpenFile(path, flag, 0)
	if err != nil {
		return err
	}
	err = file.Sync()
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// makePrivateDir restricts only directories it creates; one someone else made
// is left as is, as for the config directory.
func makePrivateDir(dir string) error {
	if dirExists(dir) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Chmod(dir, 0o700)
	}
	return nil
}
