package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func identityTestData(seed byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = seed + byte(i)
	}
	return out
}

func TestIdentityRangeHasData(t *testing.T) {
	img := mustParseHex(t, hexRecord(0x00, 0x1000, identityTestData(1, 16))+
		hexRecord(0x00, 0x2000, identityTestData(2, 4))+hexEOF())
	cases := []struct {
		name string
		addr uint32
		n    int
		want bool
	}{
		{"before all data", 0x0800, 0x100, false},
		{"after all data", 0x3000, 20, false},
		{"between segments", 0x1800, 0x100, false},
		{"ends at segment start", 0x0FF0, 0x10, false},
		{"starts at segment end", 0x1010, 0x10, false},
		{"overlaps segment head", 0x0FF8, 0x10, true},
		{"overlaps segment tail", 0x100F, 0x10, true},
		{"exactly the segment", 0x1000, 16, true},
		{"inside a segment", 0x1004, 2, true},
		{"segment inside the range", 0x1F00, 0x200, true},
		{"spans both segments", 0x1000, 0x1004, true},
		{"zero length at a segment start", 0x1000, 0, false},
		{"zero length inside a segment", 0x1004, 0, false},
		{"top of address space", 0xFFFFFFF0, 0x10, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := identityRangeHasData(img, c.addr, c.n); got != c.want {
				t.Fatalf("identityRangeHasData(0x%08X, %d) = %v, want %v", c.addr, c.n, got, c.want)
			}
		})
	}
}

func checkMergedIdentityImage(t *testing.T, head, tail string, addr uint32, record []byte, inserted string) {
	t.Helper()
	shared := []byte(head + tail)
	before := bytes.Clone(shared)
	got, err := mergeIdentityRecord(shared, addr, record)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !bytes.Equal(shared, before) {
		t.Fatal("merge modified the caller's shared file bytes")
	}
	if want := head + inserted + tail; string(got) != want {
		t.Fatalf("merged image:\n%q\nwant:\n%q", got, want)
	}

	original := mustParseHex(t, head+tail)
	merged := mustParseHex(t, string(got))
	for _, seg := range original.segments {
		if b, ok := merged.read(uint32(seg.addr), len(seg.data)); !ok || !bytes.Equal(b, seg.data) {
			t.Fatalf("shared data at 0x%08X = %X, %v; want %X", seg.addr, b, ok, seg.data)
		}
	}
	if b, ok := merged.read(addr, len(record)); !ok || !bytes.Equal(b, record) {
		t.Fatalf("record at 0x%08X = %X, %v; want %X", addr, b, ok, record)
	}
}

func TestMergeIdentityRecord(t *testing.T) {
	demo := identityTestData(0xA0, 20)
	app := identityTestData(0x10, 32)
	cases := []struct {
		name   string
		head   string
		tail   string
		addr   uint32
		record []byte
		want   string
	}{
		{
			name:   "hand-computed reference lines",
			head:   hexRecord(0x00, 0x1000, app),
			tail:   hexEOF(),
			addr:   0x000FE000,
			record: demo[:4],
			want:   ":02000004000FEB\n:04E00000A0A1A2A396\n",
		},
		{
			name:   "after all data",
			head:   hexRecord(0x00, 0x1000, app[:16]) + hexRecord(0x00, 0x1010, app[16:]),
			tail:   hexEOF(),
			addr:   0x000FE000,
			record: demo,
			want:   hexLinear(0x000F) + hexRecord(0x00, 0xE000, demo[:16]) + hexRecord(0x00, 0xE010, demo[16:]),
		},
		{
			name:   "before all data",
			head:   hexLinear(0x0002) + hexRecord(0x00, 0x0000, app),
			tail:   hexEOF(),
			addr:   0x00000100,
			record: demo[:8],
			want:   hexLinear(0x0000) + hexRecord(0x00, 0x0100, demo[:8]),
		},
		{
			name: "between two segments",
			head: hexRecord(0x00, 0x1000, app[:16]) + hexLinear(0x000F) +
				hexRecord(0x00, 0xF000, app[16:]),
			tail:   hexEOF(),
			addr:   0x000FE000,
			record: demo,
			want:   hexLinear(0x000F) + hexRecord(0x00, 0xE000, demo[:16]) + hexRecord(0x00, 0xE010, demo[16:]),
		},
		{
			name:   "crosses a 64 KiB boundary",
			head:   hexRecord(0x00, 0x1000, app),
			tail:   hexEOF(),
			addr:   0x000FFFF8,
			record: demo,
			want: hexLinear(0x000F) + hexRecord(0x00, 0xFFF8, demo[:8]) +
				hexLinear(0x0010) + hexRecord(0x00, 0x0000, demo[8:]),
		},
		{
			name:   "top of address space",
			head:   hexRecord(0x00, 0x1000, app[:4]),
			tail:   hexEOF(),
			addr:   0xFFFFFFF0,
			record: demo[:16],
			want:   hexLinear(0xFFFF) + hexRecord(0x00, 0xFFF0, demo[:16]),
		},
		{
			name:   "adjacent to existing data",
			head:   hexRecord(0x00, 0x1000, app),
			tail:   hexEOF(),
			addr:   0x00001020,
			record: demo[:4],
			want:   hexLinear(0x0000) + hexRecord(0x00, 0x1020, demo[:4]),
		},
		{
			name: "start address records stay in place",
			head: hexRecord(0x00, 0x1000, app) + hexRecord(0x03, 0, []byte{0, 0, 0x10, 0}) +
				hexRecord(0x05, 0, []byte{0, 0, 0x10, 0x01}),
			tail:   hexEOF(),
			addr:   0x000FE000,
			record: demo[:4],
			want:   hexLinear(0x000F) + hexRecord(0x00, 0xE000, demo[:4]),
		},
		{
			name:   "shared file ends on a nonzero segment base",
			head:   hexSegmentBase(0x1000) + hexRecord(0x00, 0x0000, app),
			tail:   hexEOF(),
			addr:   0x00000200,
			record: demo[:4],
			want:   hexLinear(0x0000) + hexRecord(0x00, 0x0200, demo[:4]),
		},
		{
			name:   "CRLF line endings",
			head:   strings.ReplaceAll(hexRecord(0x00, 0x1000, app), "\n", "\r\n"),
			tail:   ":00000001FF\r\n",
			addr:   0x000FE000,
			record: demo[:4],
			want:   strings.ReplaceAll(hexLinear(0x000F)+hexRecord(0x00, 0xE000, demo[:4]), "\n", "\r\n"),
		},
		{
			name:   "mixed CRLF and LF",
			head:   hexRecord(0x00, 0x1000, app[:16]) + strings.ReplaceAll(hexRecord(0x00, 0x1010, app[16:]), "\n", "\r\n"),
			tail:   ":00000001FF\n",
			addr:   0x000FE000,
			record: demo[:4],
			want:   strings.ReplaceAll(hexLinear(0x000F)+hexRecord(0x00, 0xE000, demo[:4]), "\n", "\r\n"),
		},
		{
			name:   "lowercase end record",
			head:   hexRecord(0x00, 0x1000, app),
			tail:   ":00000001ff\n",
			addr:   0x000FE000,
			record: demo[:4],
			want:   hexLinear(0x000F) + hexRecord(0x00, 0xE000, demo[:4]),
		},
		{
			name:   "whitespace before the end record",
			head:   hexRecord(0x00, 0x1000, app),
			tail:   "  \t:00000001FF\n",
			addr:   0x000FE000,
			record: demo[:4],
			want:   hexLinear(0x000F) + hexRecord(0x00, 0xE000, demo[:4]),
		},
		{
			name:   "end record without a trailing newline",
			head:   hexRecord(0x00, 0x1000, app),
			tail:   ":00000001FF",
			addr:   0x000FE000,
			record: demo[:4],
			want:   hexLinear(0x000F) + hexRecord(0x00, 0xE000, demo[:4]),
		},
		{
			name:   "blank lines after the end record",
			head:   hexRecord(0x00, 0x1000, app),
			tail:   ":00000001FF\n\n  \n",
			addr:   0x000FE000,
			record: demo[:4],
			want:   hexLinear(0x000F) + hexRecord(0x00, 0xE000, demo[:4]),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkMergedIdentityImage(t, c.head, c.tail, c.addr, c.record, c.want)
		})
	}
}

func TestMergeIdentityRecordRejects(t *testing.T) {
	app := identityTestData(0x10, 32)
	shared := hexRecord(0x00, 0x1000, app) + hexEOF()
	cases := []struct {
		name         string
		shared       string
		addr         uint32
		record       []byte
		notShared    bool
		wantContains string
	}{
		{name: "record overlaps the data tail", shared: shared, addr: 0x1018, record: identityTestData(0xA0, 20), notShared: true},
		{name: "record overlaps the data head", shared: shared, addr: 0x0FF0, record: identityTestData(0xA0, 20), notShared: true},
		{name: "record exactly covers the data", shared: shared, addr: 0x1000, record: identityTestData(0xA0, 32), notShared: true},
		{name: "data inside the record range", shared: shared, addr: 0x0F00, record: identityTestData(0xA0, 0x200), notShared: true},
		{
			name:   "shared file already carries a record",
			shared: hexRecord(0x00, 0x1000, app) + hexLinear(0x000F) + hexRecord(0x00, 0xE000, identityTestData(0xA0, 20)) + hexEOF(),
			addr:   0x000FE000, record: identityTestData(0xA0, 20), notShared: true,
		},
		{name: "missing end record", shared: hexRecord(0x00, 0x1000, app), addr: 0x000FE000, record: identityTestData(0xA0, 4), wantContains: "missing end-of-file record"},
		{name: "bad line checksum", shared: ":0410000001020304E0\n" + hexEOF(), addr: 0x000FE000, record: identityTestData(0xA0, 4), wantContains: "checksum mismatch"},
		{name: "not hex at all", shared: "not a hex file\n", addr: 0x000FE000, record: identityTestData(0xA0, 4), wantContains: "missing ':'"},
		{name: "empty file", shared: "", addr: 0x000FE000, record: identityTestData(0xA0, 4), wantContains: "missing end-of-file record"},
		{name: "empty record", shared: shared, addr: 0x000FE000, record: nil, wantContains: "空的"},
		{name: "record past the 32-bit address space", shared: shared, addr: 0xFFFFFFF0, record: identityTestData(0xA0, 20), wantContains: "32 位元"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := mergeIdentityRecord([]byte(c.shared), c.addr, c.record)
			if err == nil {
				t.Fatalf("merge succeeded: %q", got)
			}
			if got != nil {
				t.Fatalf("merge returned output with error: %q", got)
			}
			if c.notShared != errors.Is(err, errIdentityNotSharedFile) {
				t.Fatalf("err = %v, errors.Is(errIdentityNotSharedFile) = %v, want %v", err, errors.Is(err, errIdentityNotSharedFile), c.notShared)
			}
			if c.wantContains != "" && !strings.Contains(err.Error(), c.wantContains) {
				t.Fatalf("err = %v, want it to contain %q", err, c.wantContains)
			}
		})
	}
}
