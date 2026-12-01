package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

const (
	hexMaxDataBytes = 16 << 20
	// The longest valid record (255 data bytes) is 521 characters.
	hexMaxLineBytes = 1024
	hexAddressLimit = 1 << 32
)

type hexSegment struct {
	addr uint64
	data []byte
}

func (s hexSegment) end() uint64 {
	return s.addr + uint64(len(s.data))
}

type hexImage struct {
	segments []hexSegment
}

func parseIntelHex(r io.Reader) (*hexImage, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 4096), hexMaxLineBytes)

	var records []hexSegment
	var base uint64
	total := 0
	ended := false
	lineNo := 0
	for !ended && scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if line[0] != ':' {
			return nil, fmt.Errorf("line %d: missing ':'", lineNo)
		}
		raw, err := hex.DecodeString(line[1:])
		if err != nil {
			return nil, fmt.Errorf("line %d: invalid hex digits", lineNo)
		}
		if len(raw) < 5 || len(raw) != int(raw[0])+5 {
			return nil, fmt.Errorf("line %d: byte count mismatch", lineNo)
		}
		var sum byte
		for _, b := range raw {
			sum += b
		}
		if sum != 0 {
			return nil, fmt.Errorf("line %d: checksum mismatch", lineNo)
		}
		offset := uint64(raw[1])<<8 | uint64(raw[2])
		data := raw[4 : len(raw)-1]
		switch raw[3] {
		case 0x00:
			addr := base + offset
			if addr+uint64(len(data)) > hexAddressLimit {
				return nil, fmt.Errorf("line %d: address beyond 32 bits", lineNo)
			}
			total += len(data)
			if total > hexMaxDataBytes {
				return nil, errors.New("data exceeds 16 MiB")
			}
			if len(data) > 0 {
				records = append(records, hexSegment{addr: addr, data: data})
			}
		case 0x01:
			ended = true
		case 0x02:
			if len(data) != 2 {
				return nil, fmt.Errorf("line %d: bad extended segment address", lineNo)
			}
			base = (uint64(data[0])<<8 | uint64(data[1])) << 4
		case 0x04:
			if len(data) != 2 {
				return nil, fmt.Errorf("line %d: bad extended linear address", lineNo)
			}
			base = (uint64(data[0])<<8 | uint64(data[1])) << 16
		case 0x03, 0x05:
		default:
			return nil, fmt.Errorf("line %d: unknown record type %02X", lineNo, raw[3])
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !ended {
		return nil, errors.New("missing end-of-file record")
	}
	if len(records) == 0 {
		return nil, errors.New("no data records")
	}
	return &hexImage{segments: mergeHexRecords(records)}, nil
}

// Records are copied in file order so that on overlap the later one wins.
func mergeHexRecords(records []hexSegment) []hexSegment {
	spans := append([]hexSegment(nil), records...)
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].addr < spans[j].addr })

	type span struct{ start, end uint64 }
	var merged []span
	for _, s := range spans {
		if n := len(merged); n > 0 && s.addr <= merged[n-1].end {
			if s.end() > merged[n-1].end {
				merged[n-1].end = s.end()
			}
			continue
		}
		merged = append(merged, span{start: s.addr, end: s.end()})
	}

	segments := make([]hexSegment, len(merged))
	for i, m := range merged {
		segments[i] = hexSegment{addr: m.start, data: make([]byte, m.end-m.start)}
	}
	for _, rec := range records {
		i := sort.Search(len(segments), func(i int) bool { return segments[i].end() > rec.addr })
		copy(segments[i].data[rec.addr-segments[i].addr:], rec.data)
	}
	return segments
}

func (img *hexImage) read(addr uint32, n int) ([]byte, bool) {
	if n <= 0 {
		return nil, false
	}
	start := uint64(addr)
	end := start + uint64(n)
	i := sort.Search(len(img.segments), func(i int) bool { return img.segments[i].end() > start })
	if i == len(img.segments) {
		return nil, false
	}
	seg := img.segments[i]
	if start < seg.addr || end > seg.end() {
		return nil, false
	}
	return append([]byte(nil), seg.data[start-seg.addr:end-seg.addr]...), true
}

func (img *hexImage) segmentData() [][]byte {
	data := make([][]byte, len(img.segments))
	for i, seg := range img.segments {
		data[i] = seg.data
	}
	return data
}

func (img *hexImage) contains(pattern []byte) bool {
	for _, seg := range img.segments {
		if bytes.Contains(seg.data, pattern) {
			return true
		}
	}
	return false
}
