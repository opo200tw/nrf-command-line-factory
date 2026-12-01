package main

import (
	"bytes"
	"io"
)

const (
	sideStatusDisabled = "disabled"
	sideStatusInvalid  = "invalid"
	sideStatusDetected = "detected"
	sideStatusUnknown  = "unknown"
	sideStatusConflict = "conflict"
)

const (
	sideRuleBytes = "bytes"
	sideRuleText  = "text"
)

type sideRule struct {
	kind    string
	address uint32
	left    []byte
	right   []byte
}

type sideResult struct {
	Status  string `json:"status"`
	Side    string `json:"side"`
	Message string `json:"message"`
}

func (rule sideRule) matches(img *hexImage, want []byte) bool {
	if rule.kind == sideRuleText {
		return img.contains(want)
	}
	got, ok := img.read(rule.address, len(want))
	return ok && bytes.Equal(got, want)
}

func detectSide(img *hexImage, rules []sideRule) (string, string) {
	vote := ""
	for _, rule := range rules {
		left := rule.matches(img, rule.left)
		right := rule.matches(img, rule.right)
		var side string
		switch {
		case left && right:
			return sideStatusConflict, ""
		case left:
			side = "L"
		case right:
			side = "R"
		default:
			continue
		}
		if vote != "" && vote != side {
			return sideStatusConflict, ""
		}
		vote = side
	}
	if vote == "" {
		return sideStatusUnknown, ""
	}
	return sideStatusDetected, vote
}

func inspectSide(firmware io.Reader, rules []sideRule) sideResult {
	if len(rules) == 0 {
		return sideResult{Status: sideStatusDisabled}
	}
	img, err := parseIntelHex(firmware)
	if err != nil {
		return sideResult{Status: sideStatusInvalid, Message: "韌體不是有效的 Intel HEX"}
	}
	status, side := detectSide(img, rules)
	switch status {
	case sideStatusDetected:
		return sideResult{Status: status, Side: side, Message: "韌體判定為 " + side + " 側"}
	case sideStatusConflict:
		return sideResult{Status: status, Message: "無法判定韌體側別：規則結果互相矛盾"}
	default:
		return sideResult{Status: status, Message: "韌體內容不符合此專案的側別規則"}
	}
}
