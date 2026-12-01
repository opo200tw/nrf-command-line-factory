//go:build windows

package main

import (
	"debug/pe"
	"os"
	"syscall"
	"unsafe"

	"nrf-factory/internal/pesubsystem"
)

const (
	mbIconError     = 0x00000010
	mbTopmost       = 0x00040000
	mbSetForeground = 0x00010000
	stdErrorHandle  = ^uint32(11) // STD_ERROR_HANDLE, (DWORD)-12
)

var kernel32DLL = syscall.NewLazyDLL("kernel32.dll")

// Captured at package init, before redirectCrashOutput may point the handle
// at the run log.
var stderrRedirected = stderrToFileOrPipe()

func detectGUIBuild() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	subsystem, err := pesubsystem.Read(exe)
	return err == nil && subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
}

// A console handle and NUL are both FILE_TYPE_CHAR, so only a disk file or a
// pipe counts as a script collecting the error output.
func stderrToFileOrPipe() bool {
	h, err := syscall.GetStdHandle(syscall.STD_ERROR_HANDLE)
	if err != nil || h == 0 || h == syscall.InvalidHandle {
		return false
	}
	kind, err := syscall.GetFileType(h)
	return err == nil && (kind == syscall.FILE_TYPE_DISK || kind == syscall.FILE_TYPE_PIPE)
}

func inSession0() bool {
	var session uint32
	r, _, _ := kernel32DLL.NewProc("ProcessIdToSessionId").Call(uintptr(os.Getpid()), uintptr(unsafe.Pointer(&session)))
	return r != 0 && session == 0
}

// In session 0 nobody can close the dialog.
func canShowDialog() bool {
	return !stderrRedirected && !inSession0()
}

// redirectCrashOutput sends the runtime's panic output, which goes to
// STD_ERROR_HANDLE and is lost in a GUI build, into the run log. os.Stderr
// keeps the original handle, so ordinary output is not written twice.
func redirectCrashOutput(logs runLogging) {
	if stderrRedirected || logs.handle == 0 {
		return
	}
	_, _, _ = kernel32DLL.NewProc("SetStdHandle").Call(uintptr(stdErrorHandle), logs.handle)
}

// user32 is loaded here, not at package level, so the console build never
// loads it.
func showFatalDialog(message string) {
	text, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return
	}
	title, err := syscall.UTF16PtrFromString("nRF Factory")
	if err != nil {
		return
	}
	messageBox := syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")
	_, _, _ = messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbIconError|mbTopmost|mbSetForeground)
}
