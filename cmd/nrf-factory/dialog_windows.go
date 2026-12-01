//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

const (
	mbIconError     = 0x00000010
	mbSetForeground = 0x00010000
)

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
	_, _, _ = messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbIconError|mbSetForeground)
}
