package main

import (
	"regexp"
	"strings"
	"testing"
)

var (
	fwverPattern  = regexp.MustCompile(`FWVER=([0-9]+\.[0-9]+\.[0-9]+)`)
	loosePattern  = regexp.MustCompile(`FWVER=([^;]*);`)
	altVerPattern = regexp.MustCompile(`APPV:([0-9.]+)`)
)

func TestDetectVersionSinglePattern(t *testing.T) {
	cases := []struct {
		name    string
		data    string
		status  string
		version string
	}{
		{"detected", "..FWVER=1.2.3..", versionStatusDetected, "1.2.3"},
		{"repeated same", "FWVER=1.2.3 FWVER=1.2.3", versionStatusDetected, "1.2.3"},
		{"unknown", "no marker here", versionStatusUnknown, ""},
		{"conflict", "FWVER=1.2.3 FWVER=1.2.4", versionStatusConflict, ""},
	}
	for _, c := range cases {
		status, version := detectVersion(sideTestImage(t, []byte(c.data)), []*regexp.Regexp{fwverPattern})
		if status != c.status || version != c.version {
			t.Errorf("%s: got %s/%q, want %s/%q", c.name, status, version, c.status, c.version)
		}
	}
}

func TestDetectVersionMultiplePatterns(t *testing.T) {
	patterns := []*regexp.Regexp{fwverPattern, altVerPattern}
	cases := []struct {
		name    string
		data    string
		status  string
		version string
	}{
		{"both agree", "FWVER=1.2.3 APPV:1.2.3", versionStatusDetected, "1.2.3"},
		{"second only", "APPV:4.5.6", versionStatusDetected, "4.5.6"},
		{"disagree", "FWVER=1.2.3 APPV:4.5.6", versionStatusConflict, ""},
		{"none", "nothing", versionStatusUnknown, ""},
	}
	for _, c := range cases {
		status, version := detectVersion(sideTestImage(t, []byte(c.data)), patterns)
		if status != c.status || version != c.version {
			t.Errorf("%s: got %s/%q, want %s/%q", c.name, status, version, c.status, c.version)
		}
	}
}

func TestDetectVersionDropsInvalidCaptures(t *testing.T) {
	cases := []struct {
		name    string
		data    string
		status  string
		version string
	}{
		{"space", "FWVER=1.2 3;", versionStatusUnknown, ""},
		{"control", "FWVER=1.2\x013;", versionStatusUnknown, ""},
		{"delete", "FWVER=1.2\x7f;", versionStatusUnknown, ""},
		{"high byte", "FWVER=1.2\xff;", versionStatusUnknown, ""},
		{"empty", "FWVER=;", versionStatusUnknown, ""},
		{"too long", "FWVER=" + strings.Repeat("9", 33) + ";", versionStatusUnknown, ""},
		{"max length", "FWVER=" + strings.Repeat("9", 32) + ";", versionStatusDetected, strings.Repeat("9", 32)},
		{"invalid ignored beside valid", "FWVER=bad one;FWVER=1.2.3;", versionStatusDetected, "1.2.3"},
	}
	for _, c := range cases {
		status, version := detectVersion(sideTestImage(t, []byte(c.data)), []*regexp.Regexp{loosePattern})
		if status != c.status || version != c.version {
			t.Errorf("%s: got %s/%q, want %s/%q", c.name, status, version, c.status, c.version)
		}
	}
}

func TestDetectVersionDoesNotJoinSegments(t *testing.T) {
	split := mustParseHex(t, hexRecord(0x00, 0x1000, []byte("FWVER=1.2"))+hexRecord(0x00, 0x2000, []byte(".3"))+hexEOF())
	if len(split.segments) != 2 {
		t.Fatalf("segments = %d, want 2", len(split.segments))
	}
	if status, version := detectVersion(split, []*regexp.Regexp{fwverPattern}); status != versionStatusUnknown || version != "" {
		t.Fatalf("split: got %s/%q, want unknown", status, version)
	}

	joined := mustParseHex(t, hexRecord(0x00, 0x1000, []byte("FWVER=1.2"))+hexRecord(0x00, 0x1009, []byte(".3"))+hexEOF())
	if status, version := detectVersion(joined, []*regexp.Regexp{fwverPattern}); status != versionStatusDetected || version != "1.2.3" {
		t.Fatalf("contiguous: got %s/%q, want detected 1.2.3", status, version)
	}
}

func TestDetectVersionMatchLimitPerSegment(t *testing.T) {
	same := strings.Repeat("FWVER=1.2.3;", versionMatchesPerSegment)
	patterns := []*regexp.Regexp{fwverPattern}

	beyond := sideTestImage(t, []byte(same+"FWVER=9.9.9;"))
	if status, version := detectVersion(beyond, patterns); status != versionStatusDetected || version != "1.2.3" {
		t.Fatalf("match beyond the limit: got %s/%q, want detected 1.2.3", status, version)
	}

	within := sideTestImage(t, []byte(strings.Repeat("FWVER=1.2.3;", versionMatchesPerSegment-1)+"FWVER=9.9.9;"))
	if status, _ := detectVersion(within, patterns); status != versionStatusConflict {
		t.Fatalf("last match within the limit: got %s, want conflict", status)
	}

	otherSegment := mustParseHex(t, hexRecord(0x00, 0x1000, []byte(same+"FWVER=9.9.9;"))+hexRecord(0x00, 0x3000, []byte("FWVER=9.9.9;"))+hexEOF())
	if status, _ := detectVersion(otherSegment, patterns); status != versionStatusConflict {
		t.Fatalf("limit is per segment: got %s, want conflict", status)
	}
}
