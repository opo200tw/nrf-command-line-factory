package main

import (
	"io"
	"regexp"
	"time"
)

const (
	versionStatusDisabled = "disabled"
	versionStatusInvalid  = "invalid"
	versionStatusDetected = "detected"
	versionStatusUnknown  = "unknown"
	versionStatusConflict = "conflict"
)

const (
	versionMatchesPerSegment  = 16
	versionExaminedPerSegment = 256
	versionMaxLength          = 32
	// Go's regexp cannot be cancelled, so a timed-out match keeps running in the
	// background until it finishes; this caps how many can pile up.
	versionMaxConcurrent = 2
)

var (
	versionDetectTimeout = 2 * time.Second
	versionDetector      = detectVersion
	versionSlots         = make(chan struct{}, versionMaxConcurrent)
)

type inspectResult struct {
	sideResult
	VersionStatus string `json:"versionStatus"`
	Version       string `json:"version"`
}

func detectVersion(img *hexImage, patterns []*regexp.Regexp) (string, string) {
	found := ""
	for _, seg := range img.segments {
		for _, pattern := range patterns {
			valid := 0
			for _, loc := range pattern.FindAllSubmatchIndex(seg.data, versionExaminedPerSegment) {
				if valid == versionMatchesPerSegment {
					break
				}
				if len(loc) < 4 || loc[2] < 0 {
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
func detectVersionBounded(img *hexImage, patterns []*regexp.Regexp) (string, string) {
	detect := versionDetector
	timeout := versionDetectTimeout
	select {
	case versionSlots <- struct{}{}:
	default:
		return versionStatusUnknown, ""
	}
	type outcome struct{ status, version string }
	done := make(chan outcome, 1)
	go func() {
		status, version := detect(img, patterns)
		<-versionSlots
		done <- outcome{status, version}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-done:
		return result.status, result.version
	case <-timer.C:
		return versionStatusUnknown, ""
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

func inspectFirmware(firmware io.Reader, target project) inspectResult {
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
		result.VersionStatus, result.Version = detectVersionBounded(img, target.version)
	}
	return result
}
