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
	// Real firmware has a handful of segments; without a cap one request could
	// inflate memory use with many tiny non-contiguous records.
	hexMaxSegments = 4096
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
	scanner.Buffer(make([]byte, 0, hexMaxLineBytes), hexMaxLineBytes)

	var segments []hexSegment
	var base uint64
	total := 0
	ended := false
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if ended {
			return nil, fmt.Errorf("line %d: content after end-of-file record", lineNo)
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
			if offset+uint64(len(data)) > 0x10000 {
				return nil, fmt.Errorf("line %d: record crosses a 64 KiB boundary", lineNo)
			}
			addr := base + offset
			total += len(data)
			if total > hexMaxDataBytes {
				return nil, errors.New("data exceeds 16 MiB")
			}
			if len(data) == 0 {
				break
			}
			if n := len(segments); n > 0 && segments[n-1].end() == addr {
				segments[n-1].data = append(segments[n-1].data, data...)
				break
			}
			if len(segments) >= hexMaxSegments {
				return nil, fmt.Errorf("line %d: more than %d non-contiguous segments", lineNo, hexMaxSegments)
			}
			segments = append(segments, hexSegment{addr: addr, data: append([]byte(nil), data...)})
		case 0x01:
			if len(data) != 0 {
				return nil, fmt.Errorf("line %d: end-of-file record carries data", lineNo)
			}
			ended = true
		case 0x02:
			if len(data) != 2 {
				return nil, fmt.Errorf("line %d: bad extended segment address", lineNo)
			}
			if offset != 0 {
				return nil, fmt.Errorf("line %d: extended address record with nonzero address field", lineNo)
			}
			base = (uint64(data[0])<<8 | uint64(data[1])) << 4
		case 0x04:
			if len(data) != 2 {
				return nil, fmt.Errorf("line %d: bad extended linear address", lineNo)
			}
			if offset != 0 {
				return nil, fmt.Errorf("line %d: extended address record with nonzero address field", lineNo)
			}
			base = (uint64(data[0])<<8 | uint64(data[1])) << 16
		case 0x03, 0x05:
			if len(data) != 4 {
				return nil, fmt.Errorf("line %d: bad start address record", lineNo)
			}
		default:
			return nil, fmt.Errorf("line %d: unknown record type %02X", lineNo, raw[3])
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("line %d: line longer than %d bytes", lineNo+1, hexMaxLineBytes)
		}
		return nil, err
	}
	if !ended {
		return nil, errors.New("missing end-of-file record")
	}
	if len(segments) == 0 {
		return nil, errors.New("no data records")
	}
	return sortHexSegments(segments)
}

func sortHexSegments(segments []hexSegment) (*hexImage, error) {
	sort.Slice(segments, func(i, j int) bool { return segments[i].addr < segments[j].addr })
	merged := segments[:1]
	for _, s := range segments[1:] {
		last := &merged[len(merged)-1]
		switch {
		case s.addr < last.end():
			return nil, fmt.Errorf("data overlaps at address 0x%08X", s.addr)
		case s.addr == last.end():
			last.data = append(last.data, s.data...)
		default:
			merged = append(merged, s)
		}
	}
	return &hexImage{segments: merged}, nil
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

func (img *hexImage) contains(pattern []byte) bool {
	for _, seg := range img.segments {
		if bytes.Contains(seg.data, pattern) {
			return true
		}
	}
	return false
}
