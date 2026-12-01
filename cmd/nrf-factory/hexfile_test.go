package main

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func hexRecord(kind byte, offset uint16, data []byte) string {
	raw := append([]byte{byte(len(data)), byte(offset >> 8), byte(offset), kind}, data...)
	var sum byte
	for _, b := range raw {
		sum += b
	}
	raw = append(raw, -sum)
	return fmt.Sprintf(":%X\n", raw)
}

func hexEOF() string {
	return hexRecord(0x01, 0, nil)
}

func hexLinear(upper uint16) string {
	return hexRecord(0x04, 0, []byte{byte(upper >> 8), byte(upper)})
}

func hexSegmentBase(segment uint16) string {
	return hexRecord(0x02, 0, []byte{byte(segment >> 8), byte(segment)})
}

func mustParseHex(t *testing.T, text string) *hexImage {
	t.Helper()
	img, err := parseIntelHex(strings.NewReader(text))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return img
}

func TestParseIntelHexBasic(t *testing.T) {
	text := hexRecord(0x00, 0x0100, []byte{1, 2, 3, 4}) + "\n  \r\n" + hexRecord(0x03, 0, []byte{0, 0, 0, 0}) +
		hexRecord(0x05, 0, []byte{0, 0, 0, 0}) + hexEOF() + " \r\n\n"
	img := mustParseHex(t, text)
	if len(img.segments) != 1 || img.segments[0].addr != 0x100 || !bytes.Equal(img.segments[0].data, []byte{1, 2, 3, 4}) {
		t.Fatalf("segments = %+v", img.segments)
	}
	if got, ok := img.read(0x101, 2); !ok || !bytes.Equal(got, []byte{2, 3}) {
		t.Fatalf("read = %v, %v", got, ok)
	}
	if _, ok := img.read(0x0FF, 2); ok {
		t.Fatal("read before segment succeeded")
	}
	if _, ok := img.read(0x103, 2); ok {
		t.Fatal("read past segment end succeeded")
	}
}

func TestParseIntelHexRejects(t *testing.T) {
	good := hexRecord(0x00, 0, []byte{0xAA})
	badChecksum := good[:len(good)-3] + "00\n"
	left := hexRecord(0x00, 0x0000, []byte("SIDE=L")) + hexEOF()
	right := hexRecord(0x00, 0x0000, []byte("SIDE=R")) + hexEOF()
	cases := map[string]struct{ text, want string }{
		"checksum":        {badChecksum + hexEOF(), "checksum mismatch"},
		"no end":          {good, "missing end-of-file"},
		"unknown type":    {good + hexRecord(0x06, 0, nil) + hexEOF(), "unknown record type"},
		"no colon":        {strings.TrimPrefix(good, ":") + hexEOF(), "missing ':'"},
		"byte count":      {":0200000001FD\n" + hexEOF(), "byte count mismatch"},
		"no data":         {hexLinear(0x1000) + hexEOF(), "no data records"},
		"empty":           {"", "missing end-of-file"},
		"bad digits":      {":0G00000000\n" + hexEOF(), "invalid hex digits"},
		"long line":       {good + ":" + strings.Repeat("00", hexMaxLineBytes) + "\n" + hexEOF(), "line 2: line longer than"},
		"crosses 64 KiB":  {hexLinear(0x0001) + hexRecord(0x00, 0xFFFF, []byte{1, 2}) + hexEOF(), "crosses a 64 KiB boundary"},
		"crosses top":     {hexLinear(0xFFFF) + hexRecord(0x00, 0xFFFF, []byte{1, 2}) + hexEOF(), "crosses a 64 KiB boundary"},
		"after end":       {good + hexEOF() + "garbage after end\n", "content after end-of-file"},
		"concatenated":    {left + right, "content after end-of-file"},
		"overlap":         {hexRecord(0x00, 0x0000, []byte{1, 2, 3, 4}) + hexRecord(0x00, 0x0002, []byte{5}) + hexEOF(), "overlaps"},
		"overlap earlier": {hexRecord(0x00, 0x0010, []byte{1, 2}) + hexRecord(0x00, 0x0000, []byte{3}) + hexRecord(0x00, 0x0011, []byte{4}) + hexEOF(), "overlaps"},
		"same address":    {hexRecord(0x00, 0x0000, []byte{1}) + hexRecord(0x00, 0x0000, []byte{1}) + hexEOF(), "overlaps"},
		"end with data":   {good + hexRecord(0x01, 0, []byte{0}), "end-of-file record carries data"},
		"segment short":   {hexRecord(0x02, 0, []byte{0x10}) + good + hexEOF(), "bad extended segment address"},
		"linear long":     {hexRecord(0x04, 0, []byte{0, 1, 0}) + good + hexEOF(), "bad extended linear address"},
		"segment offset":  {hexRecord(0x02, 0x0010, []byte{0x10, 0x00}) + good + hexEOF(), "nonzero address field"},
		"linear offset":   {hexRecord(0x04, 0x0100, []byte{0x00, 0x01}) + good + hexEOF(), "nonzero address field"},
		"start 03 short":  {good + hexRecord(0x03, 0, []byte{0, 0}) + hexEOF(), "bad start address record"},
		"start 05 long":   {good + hexRecord(0x05, 0, []byte{0, 0, 0, 0, 0}) + hexEOF(), "bad start address record"},
	}
	for name, c := range cases {
		if _, err := parseIntelHex(strings.NewReader(c.text)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, c.want)
		}
	}
}

func TestParseIntelHexLineLengthLimit(t *testing.T) {
	// One byte under the limit still fits, so the limit is what rejects the
	// longer line, not the record contents.
	pad := strings.Repeat(" ", hexMaxLineBytes-1-len(strings.TrimSuffix(hexRecord(0x00, 0, []byte{0xAA}), "\n")))
	fits := strings.TrimSuffix(hexRecord(0x00, 0, []byte{0xAA}), "\n") + pad + "\n" + hexEOF()
	mustParseHex(t, fits)
	tooLong := strings.TrimSuffix(hexRecord(0x00, 0, []byte{0xAA}), "\n") + pad + " \n" + hexEOF()
	if _, err := parseIntelHex(strings.NewReader(tooLong)); err == nil || !strings.Contains(err.Error(), "line longer than") {
		t.Fatalf("err = %v, want line length error", err)
	}
}

func TestParseIntelHexSegmentLimit(t *testing.T) {
	var b strings.Builder
	for i := 0; i <= hexMaxSegments; i++ {
		b.WriteString(hexLinear(uint16(i >> 8)))
		b.WriteString(hexRecord(0x00, uint16(i&0xFF)<<8, []byte{1}))
	}
	b.WriteString(hexEOF())
	if _, err := parseIntelHex(strings.NewReader(b.String())); err == nil || !strings.Contains(err.Error(), "non-contiguous segments") {
		t.Fatalf("err = %v, want segment limit error", err)
	}
}

func TestParseIntelHexSegmentLimitExact(t *testing.T) {
	var b strings.Builder
	for i := 0; i < hexMaxSegments; i++ {
		b.WriteString(hexLinear(uint16(i >> 8)))
		b.WriteString(hexRecord(0x00, uint16(i&0xFF)<<8, []byte{1}))
	}
	b.WriteString(hexEOF())
	img := mustParseHex(t, b.String())
	if len(img.segments) != hexMaxSegments {
		t.Fatalf("got %d segments, want %d", len(img.segments), hexMaxSegments)
	}
}

type segmentSpan struct {
	addr uint64
	size int
}

func segmentSpans(img *hexImage) []segmentSpan {
	spans := make([]segmentSpan, 0, len(img.segments))
	for _, s := range img.segments {
		spans = append(spans, segmentSpan{s.addr, len(s.data)})
	}
	return spans
}

func TestParseIntelHexAcceptsValidForms(t *testing.T) {
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	cases := map[string]struct {
		text string
		want []segmentSpan
	}{
		"crlf": {
			crlf(hexRecord(0x00, 0x0010, []byte{1, 2}) + hexEOF()),
			[]segmentSpan{{0x10, 2}},
		},
		"no final newline": {
			hexRecord(0x00, 0x0010, []byte{1, 2}) + strings.TrimSuffix(hexEOF(), "\n"),
			[]segmentSpan{{0x10, 2}},
		},
		"empty data record": {
			hexRecord(0x00, 0x0010, []byte{1, 2}) + hexRecord(0x00, 0x0040, nil) + hexRecord(0x00, 0x0012, []byte{3}) + hexEOF(),
			[]segmentSpan{{0x10, 3}},
		},
		"segment and linear interleaved": {
			hexLinear(0x0001) + hexRecord(0x00, 0x0010, []byte{1}) +
				hexSegmentBase(0x2000) + hexRecord(0x00, 0x0020, []byte{2, 2}) +
				hexLinear(0x0003) + hexRecord(0x00, 0x0030, []byte{3, 3, 3}) + hexEOF(),
			[]segmentSpan{{0x00010010, 1}, {0x00020020, 2}, {0x00030030, 3}},
		},
		"lowercase digits": {
			strings.ToLower(hexLinear(0x00AB) + hexRecord(0x00, 0xCDE0, []byte{0xEF, 0xFA}) + hexEOF()),
			[]segmentSpan{{0x00ABCDE0, 2}},
		},
		"ends at 64 KiB boundary": {
			hexLinear(0x0001) + hexRecord(0x00, 0xFFFC, []byte{1, 2, 3, 4}) + hexEOF(),
			[]segmentSpan{{0x0001FFFC, 4}},
		},
		"top of address space": {
			hexLinear(0xFFFF) + hexRecord(0x00, 0xFFF0, bytes.Repeat([]byte{0xA5}, 16)) + hexEOF(),
			[]segmentSpan{{0xFFFFFFF0, 16}},
		},
	}
	for name, c := range cases {
		img, err := parseIntelHex(strings.NewReader(c.text))
		if err != nil {
			t.Errorf("%s: parse: %v", name, err)
			continue
		}
		if got := segmentSpans(img); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: segments = %+v, want %+v", name, got, c.want)
		}
	}
	img := mustParseHex(t, hexLinear(0xFFFF)+hexRecord(0x00, 0xFFF0, bytes.Repeat([]byte{0xA5}, 16))+hexEOF())
	if got, ok := img.read(0xFFFFFFF0, 16); !ok || len(got) != 16 {
		t.Fatalf("read at top of address space = %v, %v", got, ok)
	}
}

func TestParseIntelHexCoalescesContiguousRecords(t *testing.T) {
	const records = hexMaxSegments * 2
	var b strings.Builder
	for i := 0; i < records; i++ {
		offset := i * 4
		if offset%0x10000 == 0 {
			b.WriteString(hexLinear(uint16(offset >> 16)))
		}
		b.WriteString(hexRecord(0x00, uint16(offset), []byte{byte(i), 1, 2, 3}))
	}
	b.WriteString(hexEOF())
	img := mustParseHex(t, b.String())
	if len(img.segments) != 1 || len(img.segments[0].data) != records*4 {
		t.Fatalf("got %d segments, want 1 of %d bytes", len(img.segments), records*4)
	}
}

func TestParseIntelHexExtendedAddresses(t *testing.T) {
	text := hexLinear(0x0002) + hexRecord(0x00, 0x0010, []byte{0x11}) +
		hexSegmentBase(0x1000) + hexRecord(0x00, 0x0020, []byte{0x22}) + hexEOF()
	img := mustParseHex(t, text)
	if got, ok := img.read(0x00020010, 1); !ok || got[0] != 0x11 {
		t.Fatalf("linear read = %v, %v", got, ok)
	}
	if got, ok := img.read(0x00010020, 1); !ok || got[0] != 0x22 {
		t.Fatalf("segment read = %v, %v", got, ok)
	}
	if len(img.segments) != 2 || img.segments[0].addr != 0x00010020 {
		t.Fatalf("segments not sorted: %+v", img.segments)
	}
}

func TestParseIntelHexMergesAdjacent(t *testing.T) {
	text := hexRecord(0x00, 0x0004, []byte{5, 6, 7, 8}) + hexRecord(0x00, 0x0000, []byte{1, 2, 3, 4}) +
		hexRecord(0x00, 0x0020, []byte{9}) + hexEOF()
	img := mustParseHex(t, text)
	if len(img.segments) != 2 {
		t.Fatalf("segments = %+v", img.segments)
	}
	if got, ok := img.read(0x0002, 4); !ok || !bytes.Equal(got, []byte{3, 4, 5, 6}) {
		t.Fatalf("read across merged records = %v, %v", got, ok)
	}
}

func TestHexImageReadAcrossGap(t *testing.T) {
	text := hexRecord(0x00, 0x0000, []byte{1, 2}) + hexRecord(0x00, 0x0003, []byte{4, 5}) + hexEOF()
	img := mustParseHex(t, text)
	if _, ok := img.read(0x0001, 3); ok {
		t.Fatal("read across a gap succeeded")
	}
	if _, ok := img.read(0x0001, 0); ok {
		t.Fatal("zero-length read succeeded")
	}
}

func TestHexImageContains(t *testing.T) {
	text := hexRecord(0x00, 0x0000, []byte("ABCD")) + hexRecord(0x00, 0x0010, []byte("EFGH")) + hexEOF()
	img := mustParseHex(t, text)
	if !img.contains([]byte("BCD")) || !img.contains([]byte("EFGH")) {
		t.Fatal("pattern inside a segment not found")
	}
	if img.contains([]byte("DE")) {
		t.Fatal("pattern spanning a gap found")
	}
	if img.contains([]byte("XYZ")) {
		t.Fatal("absent pattern found")
	}
}

func TestParseIntelHexDataLimit(t *testing.T) {
	var b strings.Builder
	chunk := bytes.Repeat([]byte{0x5A}, 0x80)
	total := 0
	for upper := uint16(0); total <= hexMaxDataBytes; upper++ {
		b.WriteString(hexLinear(upper))
		for offset := 0; offset+len(chunk) <= 0x10000 && total <= hexMaxDataBytes; offset += len(chunk) {
			b.WriteString(hexRecord(0x00, uint16(offset), chunk))
			total += len(chunk)
		}
	}
	b.WriteString(hexEOF())
	if _, err := parseIntelHex(strings.NewReader(b.String())); err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Fatalf("err = %v, want data limit error", err)
	}
}
