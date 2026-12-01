package main

import (
	"fmt"
	"io"
	"regexp"
	"sync/atomic"
	"time"
)

const (
	versionStatusDisabled = "disabled"
	versionStatusInvalid  = "invalid"
	versionStatusDetected = "detected"
	versionStatusUnknown  = "unknown"
	versionStatusConflict = "conflict"
	versionStatusTimeout  = "timeout"
)

const (
	versionMatchesPerSegment  = 16
	versionExaminedPerSegment = 32
	versionMaxLength          = 32
	// Go's regexp cannot be cancelled, so a timed-out match keeps running in the
	// background until its current search ends; this caps how many can pile up.
	versionMaxConcurrent = 2
)

var (
	versionDetectTimeout = 2 * time.Second
	versionDetector      = detectVersion
	versionSearch        = (*regexp.Regexp).FindAllSubmatchIndex
	versionSlots         = make(chan struct{}, versionMaxConcurrent)
)

type inspectResult struct {
	sideResult
	VersionStatus string `json:"versionStatus"`
	Version       string `json:"version"`
}

func detectVersion(img *hexImage, patterns []*regexp.Regexp, abort *atomic.Bool) (string, string) {
	found := ""
	for _, seg := range img.segments {
		for _, pattern := range patterns {
			if abort.Load() {
				return versionStatusUnknown, ""
			}
			valid := 0
			for _, loc := range versionSearch(pattern, seg.data, versionExaminedPerSegment) {
				if valid == versionMatchesPerSegment {
					break
				}
				if loc[2] < 0 {
					continue
				}
				capture := seg.data[loc[2]:loc[3]]
				if !validVersion(capture) {
					continue
				}
				valid++
				if found != "" && found != string(capture) {
					return versionStatusConflict, ""
				}
				found = string(capture)
			}
		}
	}
	if found == "" {
		return versionStatusUnknown, ""
	}
	return versionStatusDetected, found
}

// detectVersionBounded never makes the caller wait longer than
// versionDetectTimeout: the version is display-only and must not hold up a flash.
func detectVersionBounded(img *hexImage, target project, stalled *atomic.Bool, console io.Writer) (string, string) {
	if stalled.Load() {
		return versionStatusTimeout, ""
	}
	detect := versionDetector
	timeout := versionDetectTimeout
	select {
	case versionSlots <- struct{}{}:
	default:
		fmt.Fprintln(console, "版本判定忙碌中，這次略過")
		return versionStatusUnknown, ""
	}
	type outcome struct{ status, version string }
	done := make(chan outcome, 1)
	abort := new(atomic.Bool)
	go func() {
		result := outcome{versionStatusUnknown, ""}
		// The slot is freed before the result is sent so a caller that got its
		// answer can start the next match at once.
		defer func() {
			if p := recover(); p != nil {
				fmt.Fprintf(console, "版本判定發生錯誤，視為讀不到版本：%v\n", p)
			}
			<-versionSlots
			done <- result
		}()
		result.status, result.version = detect(img, target.version, abort)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-done:
		return result.status, result.version
	case <-timer.C:
		// Both cases can be ready at once; a finished match must not trip the
		// breaker.
		select {
		case result := <-done:
			return result.status, result.version
		default:
		}
		abort.Store(true)
		if stalled.CompareAndSwap(false, true) {
			fmt.Fprintf(console, "專案 %s 的版本樣式過慢，已停止判定版本；重新啟動程式後恢復\n", target.name)
		}
		return versionStatusTimeout, ""
	}
}

func validVersion(b []byte) bool {
	if len(b) < 1 || len(b) > versionMaxLength {
		return false
	}
	for _, c := range b {
		if c < 0x21 || c > 0x7E {
			return false
		}
	}
	return true
}

func inspectFirmware(firmware io.Reader, target project, versionStalled *atomic.Bool, console io.Writer) inspectResult {
	result := inspectResult{sideResult: sideResult{Status: sideStatusDisabled}, VersionStatus: versionStatusDisabled}
	if len(target.side) == 0 && len(target.version) == 0 {
		return result
	}
	img, err := parseIntelHex(firmware)
	if err != nil {
		if len(target.side) > 0 {
			result.sideResult = sideResult{Status: sideStatusInvalid, Message: "韌體不是有效的 Intel HEX"}
		}
		if len(target.version) > 0 {
			result.VersionStatus = versionStatusInvalid
		}
		return result
	}
	if len(target.side) > 0 {
		result.sideResult = sideResultFor(img, target.side)
	}
	if len(target.version) > 0 {
		result.VersionStatus, result.Version = detectVersionBounded(img, target, versionStalled, console)
	}
	return result
}
