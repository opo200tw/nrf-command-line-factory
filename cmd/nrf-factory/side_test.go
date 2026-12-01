package main

import "testing"

func sideTestImage(t *testing.T, data []byte) *hexImage {
	t.Helper()
	return mustParseHex(t, hexRecord(0x00, 0x1000, data)+hexEOF())
}

var (
	textRule  = sideRule{kind: sideRuleText, left: []byte("SIDE=L"), right: []byte("SIDE=R")}
	bytesRule = sideRule{kind: sideRuleBytes, address: 0x1000, left: []byte{0x4C}, right: []byte{0x52}}
)

func TestDetectSideSingleRule(t *testing.T) {
	cases := []struct {
		name   string
		rule   sideRule
		data   string
		status string
		side   string
	}{
		{"text L", textRule, "xxSIDE=Lxx", sideStatusDetected, "L"},
		{"text R", textRule, "SIDE=R", sideStatusDetected, "R"},
		{"text none", textRule, "SIDE=X", sideStatusUnknown, ""},
		{"text both", textRule, "SIDE=L SIDE=R", sideStatusConflict, ""},
		{"bytes L", bytesRule, "Lzz", sideStatusDetected, "L"},
		{"bytes R", bytesRule, "Rzz", sideStatusDetected, "R"},
		{"bytes none", bytesRule, "zLR", sideStatusUnknown, ""},
		{"bytes both", sideRule{kind: sideRuleBytes, address: 0x1000, left: []byte{0x41}, right: []byte{0x41, 0x42}}, "AB", sideStatusConflict, ""},
		{"bytes unmapped", sideRule{kind: sideRuleBytes, address: 0x2000, left: []byte{0x4C}, right: []byte{0x52}}, "L", sideStatusUnknown, ""},
	}
	for _, c := range cases {
		status, side := detectSide(sideTestImage(t, []byte(c.data)), []sideRule{c.rule})
		if status != c.status || side != c.side {
			t.Errorf("%s: got %s/%q, want %s/%q", c.name, status, side, c.status, c.side)
		}
	}
}

func TestDetectSideMultipleRules(t *testing.T) {
	rules := []sideRule{textRule, bytesRule}
	cases := []struct {
		name   string
		data   string
		status string
		side   string
	}{
		{"agree", "L SIDE=L", sideStatusDetected, "L"},
		{"one abstains", "z SIDE=R", sideStatusDetected, "R"},
		{"disagree", "R SIDE=L", sideStatusConflict, ""},
		{"all abstain", "z nothing", sideStatusUnknown, ""},
	}
	for _, c := range cases {
		status, side := detectSide(sideTestImage(t, []byte(c.data)), rules)
		if status != c.status || side != c.side {
			t.Errorf("%s: got %s/%q, want %s/%q", c.name, status, side, c.status, c.side)
		}
	}
}
