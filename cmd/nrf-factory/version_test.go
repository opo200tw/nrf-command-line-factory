package main

import (
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		status, version := detectVersion(sideTestImage(t, []byte(c.data)), []*regexp.Regexp{fwverPattern}, new(atomic.Bool))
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
		status, version := detectVersion(sideTestImage(t, []byte(c.data)), patterns, new(atomic.Bool))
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
		status, version := detectVersion(sideTestImage(t, []byte(c.data)), []*regexp.Regexp{loosePattern}, new(atomic.Bool))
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
	if status, version := detectVersion(split, []*regexp.Regexp{fwverPattern}, new(atomic.Bool)); status != versionStatusUnknown || version != "" {
		t.Fatalf("split: got %s/%q, want unknown", status, version)
	}

	joined := mustParseHex(t, hexRecord(0x00, 0x1000, []byte("FWVER=1.2"))+hexRecord(0x00, 0x1009, []byte(".3"))+hexEOF())
	if status, version := detectVersion(joined, []*regexp.Regexp{fwverPattern}, new(atomic.Bool)); status != versionStatusDetected || version != "1.2.3" {
		t.Fatalf("contiguous: got %s/%q, want detected 1.2.3", status, version)
	}
}

func TestDetectVersionMatchLimitPerSegment(t *testing.T) {
	same := strings.Repeat("FWVER=1.2.3;", versionMatchesPerSegment)
	patterns := []*regexp.Regexp{fwverPattern}

	beyond := sideTestImage(t, []byte(same+"FWVER=9.9.9;"))
	if status, version := detectVersion(beyond, patterns, new(atomic.Bool)); status != versionStatusDetected || version != "1.2.3" {
		t.Fatalf("match beyond the limit: got %s/%q, want detected 1.2.3", status, version)
	}

	within := sideTestImage(t, []byte(strings.Repeat("FWVER=1.2.3;", versionMatchesPerSegment-1)+"FWVER=9.9.9;"))
	if status, _ := detectVersion(within, patterns, new(atomic.Bool)); status != versionStatusConflict {
		t.Fatalf("last match within the limit: got %s, want conflict", status)
	}

	otherSegment := mustParseHex(t, hexRecord(0x00, 0x1000, []byte(same+"FWVER=9.9.9;"))+hexRecord(0x00, 0x3000, []byte("FWVER=9.9.9;"))+hexEOF())
	if status, _ := detectVersion(otherSegment, patterns, new(atomic.Bool)); status != versionStatusConflict {
		t.Fatalf("limit is per segment: got %s, want conflict", status)
	}
}

func contiguousImage(t *testing.T, data []byte) *hexImage {
	t.Helper()
	var text strings.Builder
	for offset := 0; offset < len(data); offset += 16 {
		text.WriteString(hexRecord(0x00, uint16(0x1000+offset), data[offset:min(offset+16, len(data))]))
	}
	text.WriteString(hexEOF())
	img := mustParseHex(t, text.String())
	if len(img.segments) != 1 {
		t.Fatalf("segments = %d, want 1", len(img.segments))
	}
	return img
}

func TestDetectVersionInvalidMatchesDoNotUseQuota(t *testing.T) {
	invalid := strings.Repeat("FWVER=bad one;", versionMatchesPerSegment+4)
	img := contiguousImage(t, []byte(invalid+"FWVER=1.2.3;"))
	if status, version := detectVersion(img, []*regexp.Regexp{loosePattern}, new(atomic.Bool)); status != versionStatusDetected || version != "1.2.3" {
		t.Fatalf("got %s/%q, want detected 1.2.3", status, version)
	}
}

func TestDetectVersionExaminedLimitPerSegment(t *testing.T) {
	if versionExaminedPerSegment != 32 {
		t.Fatalf("versionExaminedPerSegment = %d, want 32", versionExaminedPerSegment)
	}
	patterns := []*regexp.Regexp{loosePattern}
	within := contiguousImage(t, []byte(strings.Repeat("FWVER=;", versionExaminedPerSegment-1)+"FWVER=1.2.3;"))
	if status, version := detectVersion(within, patterns, new(atomic.Bool)); status != versionStatusDetected || version != "1.2.3" {
		t.Fatalf("last examined match: got %s/%q, want detected 1.2.3", status, version)
	}
	beyond := contiguousImage(t, []byte(strings.Repeat("FWVER=;", versionExaminedPerSegment)+"FWVER=1.2.3;"))
	if status, version := detectVersion(beyond, patterns, new(atomic.Bool)); status != versionStatusUnknown || version != "" {
		t.Fatalf("match beyond the examined limit: got %s/%q, want unknown", status, version)
	}
}

// waitVersionSlotsIdle returns once every background match has released its
// slot, which is also after its detector returned.
func waitVersionSlotsIdle() {
	for i := 0; i < cap(versionSlots); i++ {
		versionSlots <- struct{}{}
	}
	for i := 0; i < cap(versionSlots); i++ {
		<-versionSlots
	}
}

// stallVersionDetector makes every version match block until the test ends,
// so a timeout is reached without depending on machine speed.
func stallVersionDetector(t *testing.T, timeout time.Duration) *atomic.Int32 {
	t.Helper()
	release := make(chan struct{})
	calls := new(atomic.Int32)
	oldDetector, oldTimeout := versionDetector, versionDetectTimeout
	versionDetector = func(*hexImage, []*regexp.Regexp, *atomic.Bool) (string, string) {
		calls.Add(1)
		<-release
		return versionStatusDetected, "9.9.9"
	}
	versionDetectTimeout = timeout
	t.Cleanup(func() {
		close(release)
		waitVersionSlotsIdle()
		versionDetector, versionDetectTimeout = oldDetector, oldTimeout
	})
	return calls
}

func TestDetectVersionBoundedTimesOut(t *testing.T) {
	calls := stallVersionDetector(t, 10*time.Millisecond)
	img := sideTestImage(t, []byte("SIDE=R FWVER=1.2.3"))
	stalled := new(atomic.Bool)
	if status, version := detectVersionBounded(img, project{name: "逾時", version: []*regexp.Regexp{fwverPattern}}, stalled, os.Stdout); status != versionStatusTimeout || version != "" {
		t.Fatalf("got %s/%q, want timeout", status, version)
	}
	if calls.Load() != 1 {
		t.Fatalf("detector calls = %d, want 1", calls.Load())
	}
	if !stalled.Load() {
		t.Fatal("a timeout must trip the project's breaker")
	}

	target := project{side: []sideRule{textRule}, version: []*regexp.Regexp{fwverPattern}}
	got := inspectFirmware(strings.NewReader(sideHex("SIDE=R FWVER=1.2.3")), target, new(atomic.Bool), os.Stdout)
	want := inspectResult{sideResult{Status: sideStatusDetected, Side: "R", Message: "韌體判定為 R 側"}, versionStatusTimeout, ""}
	if got != want {
		t.Fatalf("inspect = %+v, want %+v", got, want)
	}
}

func TestDetectVersionAbortStopsAfterCurrentSearch(t *testing.T) {
	release := make(chan struct{})
	searches := new(atomic.Int32)
	oldSearch, oldTimeout := versionSearch, versionDetectTimeout
	versionSearch = func(pattern *regexp.Regexp, b []byte, n int) [][]int {
		if searches.Add(1) == 1 {
			<-release
		}
		return pattern.FindAllSubmatchIndex(b, n)
	}
	versionDetectTimeout = 10 * time.Millisecond
	t.Cleanup(func() { versionSearch, versionDetectTimeout = oldSearch, oldTimeout })

	img := mustParseHex(t, hexRecord(0x00, 0x1000, []byte("FWVER=1.2.3"))+hexRecord(0x00, 0x3000, []byte("APPV:1.2.3"))+hexEOF())
	if len(img.segments) != 2 {
		t.Fatalf("segments = %d, want 2", len(img.segments))
	}
	target := project{name: "中止", version: []*regexp.Regexp{fwverPattern, altVerPattern}}
	if status, _ := detectVersionBounded(img, target, new(atomic.Bool), os.Stdout); status != versionStatusTimeout {
		t.Fatalf("status = %s, want timeout", status)
	}
	close(release)
	waitVersionSlotsIdle()
	if got := searches.Load(); got != 1 {
		t.Fatalf("searches after the timeout = %d, want 1 (no further pattern or segment)", got)
	}
}

func TestDetectVersionBoundedBreakerSkipsLaterCalls(t *testing.T) {
	calls := stallVersionDetector(t, 10*time.Millisecond)
	img := sideTestImage(t, []byte("FWVER=1.2.3"))
	target := project{name: "慢", version: []*regexp.Regexp{fwverPattern}}
	stalled := new(atomic.Bool)
	if status, _ := detectVersionBounded(img, target, stalled, os.Stdout); status != versionStatusTimeout {
		t.Fatalf("first: status = %s, want timeout", status)
	}
	for i := 0; i < 3; i++ {
		if status, version := detectVersionBounded(img, target, stalled, os.Stdout); status != versionStatusTimeout || version != "" {
			t.Fatalf("call %d: got %s/%q, want timeout", i, status, version)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("detector calls = %d, want 1", calls.Load())
	}
}

func TestDetectVersionBoundedSkipsWhenSlotsFull(t *testing.T) {
	calls := stallVersionDetector(t, time.Hour)
	for i := 0; i < cap(versionSlots); i++ {
		versionSlots <- struct{}{}
	}
	img := sideTestImage(t, []byte("FWVER=1.2.3"))
	stalled := new(atomic.Bool)
	status, version := detectVersionBounded(img, project{name: "忙碌", version: []*regexp.Regexp{fwverPattern}}, stalled, os.Stdout)
	for i := 0; i < cap(versionSlots); i++ {
		<-versionSlots
	}
	if status != versionStatusUnknown || version != "" {
		t.Fatalf("got %s/%q, want unknown", status, version)
	}
	if calls.Load() != 0 {
		t.Fatalf("detector ran %d times with no free slot", calls.Load())
	}
	if stalled.Load() {
		t.Fatal("a skipped match must not trip the breaker")
	}
}

func TestDetectVersionBoundedRecoversPanic(t *testing.T) {
	oldDetector := versionDetector
	versionDetector = func(*hexImage, []*regexp.Regexp, *atomic.Bool) (string, string) {
		panic("boom")
	}
	t.Cleanup(func() { versionDetector = oldDetector })

	img := sideTestImage(t, []byte("FWVER=1.2.3"))
	stalled := new(atomic.Bool)
	for i := 0; i < cap(versionSlots)+2; i++ {
		if status, version := detectVersionBounded(img, project{name: "崩潰", version: []*regexp.Regexp{fwverPattern}}, stalled, os.Stdout); status != versionStatusUnknown || version != "" {
			t.Fatalf("call %d: got %s/%q, want unknown", i, status, version)
		}
	}
	if len(versionSlots) != 0 {
		t.Fatalf("slots in use after panics = %d", len(versionSlots))
	}
	if stalled.Load() {
		t.Fatal("a panic must not trip the breaker")
	}
}

func TestDetectVersionBoundedReturnsResult(t *testing.T) {
	img := sideTestImage(t, []byte("FWVER=1.2.3"))
	for i := 0; i < cap(versionSlots)+2; i++ {
		if status, version := detectVersionBounded(img, project{version: []*regexp.Regexp{fwverPattern}}, new(atomic.Bool), os.Stdout); status != versionStatusDetected || version != "1.2.3" {
			t.Fatalf("call %d: got %s/%q, want detected 1.2.3", i, status, version)
		}
	}
}
