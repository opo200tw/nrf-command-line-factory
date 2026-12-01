package main

import (
	"bytes"
	"fmt"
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
		hexRecord(0x05, 0, []byte{0, 0, 0, 0}) + hexEOF() + "garbage after end\n"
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
	cases := map[string]string{
		"checksum":     badChecksum + hexEOF(),
		"no end":       good,
		"unknown type": good + hexRecord(0x06, 0, nil) + hexEOF(),
		"no colon":     strings.TrimPrefix(good, ":") + hexEOF(),
		"byte count":   ":0200000001FD\n" + hexEOF(),
		"no data":      hexLinear(0x1000) + hexEOF(),
		"empty":        "",
		"bad digits":   ":0G00000000\n" + hexEOF(),
		"long line":    ":" + strings.Repeat("00", hexMaxLineBytes) + "\n" + hexEOF(),
		"beyond 32bit": hexLinear(0xFFFF) + hexRecord(0x00, 0xFFFF, []byte{1, 2}) + hexEOF(),
	}
	for name, text := range cases {
		if _, err := parseIntelHex(strings.NewReader(text)); err == nil {
			t.Errorf("%s: parse succeeded", name)
		}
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

func TestParseIntelHexOverlapLaterWins(t *testing.T) {
	text := hexRecord(0x00, 0x0000, []byte{1, 2, 3, 4}) + hexRecord(0x00, 0x0002, []byte{0xA, 0xB, 0xC}) +
		hexRecord(0x00, 0x0000, []byte{0xF}) + hexEOF()
	img := mustParseHex(t, text)
	if len(img.segments) != 1 || !bytes.Equal(img.segments[0].data, []byte{0xF, 2, 0xA, 0xB, 0xC}) {
		t.Fatalf("segments = %+v", img.segments)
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
	chunk := bytes.Repeat([]byte{0x5A}, 0x100-1)
	total := 0
	for upper := uint16(0); total <= hexMaxDataBytes; upper++ {
		b.WriteString(hexLinear(upper))
		for offset := 0; offset+len(chunk) <= 0x10000 && total <= hexMaxDataBytes; offset += 0x100 {
			b.WriteString(hexRecord(0x00, uint16(offset), chunk))
			total += len(chunk)
		}
	}
	b.WriteString(hexEOF())
	if _, err := parseIntelHex(strings.NewReader(b.String())); err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Fatalf("err = %v, want data limit error", err)
	}
}
