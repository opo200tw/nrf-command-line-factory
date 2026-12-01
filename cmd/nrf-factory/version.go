package main

import (
	"io"
	"regexp"
)

const (
	versionStatusDisabled = "disabled"
	versionStatusInvalid  = "invalid"
	versionStatusDetected = "detected"
	versionStatusUnknown  = "unknown"
	versionStatusConflict = "conflict"
)

const (
	// Bounds the regexp work on an untrusted 16 MiB image.
	versionMatchesPerSegment = 16
	versionMaxLength         = 32
)

type inspectResult struct {
	sideResult
	VersionStatus string `json:"versionStatus"`
	Version       string `json:"version"`
}

func detectVersion(img *hexImage, patterns []*regexp.Regexp) (string, string) {
	found := ""
	for _, data := range img.segmentData() {
		for _, pattern := range patterns {
			for _, match := range pattern.FindAllSubmatch(data, versionMatchesPerSegment) {
				if len(match) < 2 || !validVersion(match[1]) {
					continue
				}
				if found != "" && found != string(match[1]) {
					return versionStatusConflict, ""
				}
				found = string(match[1])
			}
		}
	}
	if found == "" {
		return versionStatusUnknown, ""
	}
	return versionStatusDetected, found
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
		result.VersionStatus, result.Version = detectVersion(img, target.version)
	}
	return result
}
