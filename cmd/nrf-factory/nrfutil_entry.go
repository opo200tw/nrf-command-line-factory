package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

func nrfutilInstalledNotice() string {
	return "本次已安裝 nRF Util（" + pinnedNRFUtilVersions().label() + "）"
}

func nrfutilHomePath() (string, error) {
	state, err := stateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(state, nrfutilHomeDirName, pinnedNRFUtilVersions().dirName()), nil
}

// claimNRFUtilHome is the only writer of the process environment, and runs
// only in production. Every nrfutil run sets NRFUTIL_HOME itself; this is the
// fallback for a run that a later change forgets to route through
// nrfutilCommand. It returns the warning to show when an external value was
// overridden.
func claimNRFUtilHome() string {
	external := os.Getenv("NRFUTIL_HOME")
	home, err := nrfutilHomePath()
	if err != nil {
		_ = os.Unsetenv("NRFUTIL_HOME")
	} else {
		_ = os.Setenv("NRFUTIL_HOME", home)
	}
	if external != "" && external != home {
		return ignoredNRFUtilHome
	}
	return ""
}

func stationFlashActive() func() bool {
	dir := ""
	if state, err := stateDir(); err == nil {
		dir = filepath.Join(state, inflightDirName)
	}
	return func() bool { return inflightActive(dir, time.Now()) }
}

// packageHashesMissing catches a release build whose package hashes did not
// reach the linker: an empty hash means "development build, accept unchecked".
func packageHashesMissing(launcherSHA256, coreSHA256, deviceSHA256 string) bool {
	return launcherSHA256 != "" && (coreSHA256 == "" || deviceSHA256 == "")
}

func stationInstallOptions(command string, flashActive func() bool, log io.Writer) nrfutilInstallOptions {
	return defaultNRFUtilInstallOptions(command, bundledCorePackageSHA256, bundledDevicePackageSHA256, flashActive, log)
}

func ensureStationNRFUtil(ctx context.Context, o nrfutilInstallOptions) nrfutilInstallResult {
	if packageHashesMissing(bundledNRFUtilSHA256, o.corePackageSHA256, o.devicePackageSHA256) {
		o.logf("%s", nrfutilBuildIncompleteText)
		return nrfutilFailed(nrfutilFailBuildIncomplete, nrfutilBuildIncompleteText)
	}
	return ensureNRFUtilInstalled(ctx, o)
}

// untilStopSignal runs an install that any stop request cancels at once:
// half an install is recovered on the next start, so a stop never waits.
func untilStopSignal(run func(context.Context) nrfutilInstallResult) nrfutilInstallResult {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, shutdownSignals()...)
	defer signal.Stop(sig)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-sig:
			cancel()
		case <-ctx.Done():
		}
	}()
	return run(ctx)
}

type linePrefixWriter struct {
	prefix string
	out    io.Writer
}

func (w linePrefixWriter) Write(p []byte) (int, error) {
	for _, line := range strings.SplitAfter(string(p), "\n") {
		if line != "" {
			_, _ = io.WriteString(w.out, w.prefix+line)
		}
	}
	return len(p), nil
}

type traceLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

// installTraceLevel colours the page's trace: only a finished install is a
// success, and every other result line is a failure, timeout or abort.
func installTraceLevel(line string) (string, bool) {
	switch {
	case strings.HasPrefix(line, nrfutilWaitingText), strings.HasPrefix(line, nrfutilInstallStartPrefix):
		return "info", true
	case line == nrfutilInstallResultPrefix+"完成":
		return "success", true
	case strings.HasPrefix(line, nrfutilInstallResultPrefix):
		return "error", true
	}
	return "", false
}

// installTraceWriter sends the waiting, start and result lines to the page's
// trace; every line also goes to the console and the run log.
type installTraceWriter struct {
	a   *app
	out io.Writer
}

func (w installTraceWriter) Write(p []byte) (int, error) {
	_, _ = w.out.Write(p)
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if level, ok := installTraceLevel(line); ok {
			w.a.mu.Lock()
			w.a.installTrace = append(w.a.installTrace, traceLine{Level: level, Message: line})
			w.a.mu.Unlock()
		}
	}
	return len(p), nil
}

// startNRFUtilInstall runs the install flow in the background so the window
// opens at once; until it ends every nrfutil handler is refused.
func (a *app) startNRFUtilInstall(o nrfutilInstallOptions) {
	// No deadline here: ensure applies its own, and one here would also cut
	// short the J-Link check that follows a long install.
	ctx, cancel := context.WithCancel(a.opCtx)
	done := make(chan struct{})
	o.onInstallStart = func() {
		a.mu.Lock()
		a.installBlock = nrfutilInstallingText
		a.mu.Unlock()
	}
	a.mu.Lock()
	a.installCancel, a.installDone = cancel, done
	a.mu.Unlock()
	go func() {
		defer close(done)
		defer cancel()
		a.finishNRFUtilInstall(ctx, ensureStationNRFUtil(ctx, o))
	}()
}

func (a *app) finishNRFUtilInstall(ctx context.Context, result nrfutilInstallResult) {
	if !result.ready {
		a.mu.Lock()
		a.installBlock = result.message
		line := a.toolCheckLog("工具檢查：")
		a.mu.Unlock()
		fmt.Fprintln(a.console, result.message)
		fmt.Fprintln(a.runLog, line)
		return
	}
	status := preflightInstalled(ctx, a.currentCommand(), result)
	if ctx.Err() != nil {
		// A cancelled J-Link check reads as a missing J-Link version; the
		// stop, not the station, is the reason it ended.
		a.mu.Lock()
		a.installBlock = nrfutilCheckAbortedText
		a.mu.Unlock()
		fmt.Fprintln(a.console, nrfutilCheckAbortedText)
		return
	}
	a.mu.Lock()
	a.env = result.env
	a.setToolStatus(status)
	a.installBlock = ""
	line := a.toolCheckLog("工具檢查：")
	a.mu.Unlock()
	fmt.Fprintln(a.runLog, line)
}

// abortNRFUtilInstall never waits for the install to finish: half an install
// is redone on the next start, so a stop only waits for nrfutil to exit.
func (a *app) abortNRFUtilInstall(limit time.Duration) {
	a.mu.Lock()
	cancel, done := a.installCancel, a.installDone
	a.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}
	cancel()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		log.Print("nRF Util 安裝未在期限內結束")
	}
}

// startupInstallApp is production startup with an nrfutil to adopt: the tool
// check waits for the install flow, which main starts once stop signals are
// handled.
func startupInstallApp(choice nrfutilChoice, out io.Writer) *app {
	for _, line := range choice.warnings {
		fmt.Fprintln(out, line)
	}
	application := newApp(choice.command, nil, false, "")
	application.toolSource = choice.source
	application.installBlock = nrfutilCheckingText
	application.toolWarnings = choice.warnings
	return application
}

func devVersionNotice(status toolStatus) string {
	if status.coreVersion == "" {
		return ""
	}
	want := pinnedNRFUtilVersions()
	actual := nrfutilVersions{core: nrfutilVersionToken(status.coreVersion), device: nrfutilVersionToken(status.deviceVersion)}
	if actual.core == want.core && (status.deviceVersion == "" || actual.device == want.device) {
		return ""
	}
	if actual.device == "" {
		actual.device = "未知"
	}
	return "開發者模式不比對 nRF Util 版本：實際為 " + actual.label() + "，固定版本為 " + want.label()
}

func runStationCheck(dev bool, homeWarning string, out io.Writer) bool {
	if dev {
		fmt.Fprintln(out, "[INFO] "+devModeNotice)
	}
	choice := resolveStationNRFUtil(dev)
	if homeWarning != "" {
		choice.warnings = append(choice.warnings, homeWarning)
	}
	for _, line := range choice.warnings {
		fmt.Fprintln(out, "[INFO] "+line)
	}
	if choice.block == "" && choice.source != "" {
		fmt.Fprintln(out, "[INFO] nrfutil 來源："+sourceLabel(choice.source))
	}
	if text := choice.rejectedText(); text != "" {
		fmt.Fprintln(out, "[INFO] "+text)
	}
	inflightDir := ""
	if dir, err := stateDir(); err == nil {
		inflightDir = filepath.Join(dir, inflightDirName)
	}
	if dev || choice.block != "" {
		env := nrfutilEnv{}
		if dev {
			env = passthroughNRFUtilEnv()
		}
		probe := choiceProbe(choice, preflightWith(env))
		if dev {
			devProbe := probe
			probe = func(command string) toolStatus {
				status := devProbe(command)
				if notice := devVersionNotice(status); notice != "" {
					fmt.Fprintln(out, "[INFO] "+notice)
				}
				return status
			}
		}
		return runCheck(choice.command, probe, suggestedJLinkVersionWith(env), nrfutilRunner(env), inflightDir, out)
	}
	opts := stationInstallOptions(choice.command, func() bool { return inflightActive(inflightDir, time.Now()) }, linePrefixWriter{"[INFO] ", out})
	result := untilStopSignal(func(ctx context.Context) nrfutilInstallResult { return ensureStationNRFUtil(ctx, opts) })
	return reportStationCheck(choice.command, result, inflightDir, out)
}

func reportStationCheck(command string, result nrfutilInstallResult, inflightDir string, out io.Writer) bool {
	if result.home != "" {
		fmt.Fprintln(out, "[INFO] "+nrfutilHomeLabel+result.home)
	}
	if result.failure == nrfutilFailAborted {
		fmt.Fprintln(out, result.message)
		return false
	}
	if result.installed {
		fmt.Fprintln(out, "[INFO] "+nrfutilInstalledNotice())
	}
	probe := func(string) toolStatus { return toolStatus{message: result.message} }
	if result.ready {
		probe = func(command string) toolStatus { return preflightInstalled(context.Background(), command, result) }
	}
	return runCheck(command, probe, suggestedJLinkVersionWith(result.env), nrfutilRunner(result.env), inflightDir, out)
}
