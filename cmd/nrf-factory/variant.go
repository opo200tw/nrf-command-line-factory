package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// subsystem is set to guiSubsystem by -ldflags "-X main.subsystem=gui" for the
// Windows build linked with -H windowsgui; every other build keeps the default.
var subsystem = "console"

const guiSubsystem = "gui"

const (
	guiNoBrowserMessage   = "找不到 Chrome 或 Edge，無法開啟 nRF Factory 視窗"
	guiWindowFailedPrefix = "無法開啟 nRF Factory 視窗："
	guiStaleWindowNotice  = "請先關閉舊的 nRF Factory 視窗後再啟動"
	guiNoBrowserWarning   = "警告：GUI 版加上 -no-browser 時沒有視窗可以停止程式，只能結束行程"
	guiStopHint           = "關閉 nRF Factory 視窗即可停止"
	guiUseConsoleBuild    = "命令列用途請改用主控台版"
)

func guiBuild() bool {
	return subsystem == guiSubsystem
}

var (
	fatalDialog = showFatalDialog
	exitProcess = os.Exit
)

// fatal reports a startup failure and exits. A GUI build has no console, so
// without the dialog the operator would see the program simply not start.
// notices go only into the dialog: a console build has already printed them,
// and the unconfirmed-flash markers behind them are gone once scanned.
func fatal(stderr io.Writer, code int, message string, notices ...string) {
	fmt.Fprintln(stderr, message)
	if guiBuild() {
		fatalDialog(strings.Join(append([]string{message}, notices...), "\n"))
	}
	exitProcess(code)
}

// flagErrorExit returns the exit code flag.ExitOnError would use; the flag
// package has already printed the error and the usage to stderr.
func flagErrorExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if guiBuild() {
		fatalDialog(err.Error() + "\n" + guiUseConsoleBuild)
	}
	return 2
}
