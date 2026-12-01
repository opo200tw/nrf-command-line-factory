//go:build !windows

package main

func detectGUIBuild() bool { return false }

func canShowDialog() bool { return false }

func redirectCrashOutput(runLogging) {}

func showFatalDialog(string) {}
