package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

const (
	guiNoBrowserMessage   = "找不到 Chrome 或 Edge，無法開啟 nRF Factory 視窗"
	guiWindowFailedPrefix = "無法開啟 nRF Factory 視窗："
	guiStaleWindowNotice  = "請先關閉舊的 nRF Factory 視窗後再啟動"
	guiNoBrowserWarning   = "警告：GUI 版加上 -no-browser 時沒有視窗可以停止程式，只能結束行程"
	guiStopHint           = "關閉 nRF Factory 視窗即可停止"
	guiUseConsoleBuild    = "命令列用途請改用主控台版"
	maxDialogNotices      = 5
)

// The program reads its own PE header instead of trusting a link flag, so the
// field make check-subsystem verifies is the one the program acts on.
var guiBuild = sync.OnceValue(detectGUIBuild)

var (
	fatalDialog   = showFatalDialog
	dialogAllowed = canShowDialog
	exitProcess   = os.Exit
)

func showDialog(message string) {
	if guiBuild() && dialogAllowed() {
		fatalDialog(message)
	}
}

// fatal reports a startup failure and exits. A GUI build has no console, so
// without the dialog the operator would see the program simply not start.
// notices go only into the dialog: a console build has already printed them,
// and the unconfirmed-flash markers behind them are gone once scanned.
func fatal(stderr io.Writer, code int, message string, notices ...string) {
	fmt.Fprintln(stderr, message)
	showDialog(strings.Join(append([]string{message}, dialogNotices(notices)...), "\n"))
	exitProcess(code)
}

func dialogNotices(notices []string) []string {
	if len(notices) <= maxDialogNotices {
		return notices
	}
	shown := append([]string(nil), notices[:maxDialogNotices]...)
	return append(shown, fmt.Sprintf("另有 %d 則，詳見記錄檔", len(notices)-maxDialogNotices))
}

func commandLineDialog(message string) {
	showDialog(message + "\n" + guiUseConsoleBuild)
}

// flagErrorExit returns the exit code flag.ExitOnError would use; the flag
// package has already printed the error and the usage to stderr.
func flagErrorExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	commandLineDialog(err.Error())
	return 2
}

type fatalFunc func(code int, message string, notices ...string)

// serveWindow runs from opening the app window to the stop decision. fail
// must not return in production; the return values serve tests.
func serveWindow(a *app, gui bool, launch func() (*browserSession, string), stop func(*browserSession) int, fail fatalFunc) int {
	session, problem := launch()
	if problem != "" {
		a.failWindow(fail, problem)
		return 1
	}
	code := stop(session)
	if code == 0 && closedBeforePageLoad(gui, session, a) {
		a.failWindow(fail, guiStaleWindowNotice)
		return 1
	}
	return code
}

// failWindow ends the startup install before fail exits the process, which
// does not wait for it: an nrfutil left running would keep writing the
// version directory after the program is gone.
func (a *app) failWindow(fail fatalFunc, message string) {
	a.abortNRFUtilInstall(abortGrace)
	a.mu.Lock()
	notices := append([]string(nil), a.notices...)
	a.mu.Unlock()
	fail(1, message, notices...)
}
