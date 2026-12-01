//go:build !windows

package main

func detectGUIBuild() bool { return false }

func dialogEnvironment() (stderrValid, session0 bool) { return false, false }

func redirectCrashOutput(runLogging) {}

func showFatalDialog(string) {}
