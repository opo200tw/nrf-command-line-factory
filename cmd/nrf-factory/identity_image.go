package main

import (
	"bytes"
	"errors"
	"fmt"
)

var errIdentityNotSharedFile = errors.New("此專案只接受共用檔：韌體檔在裝置識別紀錄的位址範圍內已有資料")

func identityRangeHasData(img *hexImage, addr uint32, n int) bool {
	if n <= 0 {
		return false
	}
	start := uint64(addr)
	end := start + uint64(n)
	for _, seg := range img.segments {
		if seg.addr < end && seg.end() > start {
			return true
		}
	}
	return false
}

func mergeIdentityRecord(shared []byte, addr uint32, record []byte) ([]byte, error) {
	if len(record) == 0 {
		return nil, errors.New("裝置識別紀錄是空的")
	}
	if uint64(addr)+uint64(len(record)) > 1<<32 {
		return nil, fmt.Errorf("裝置識別紀錄超出 32 位元位址範圍（0x%08X 起 %d 個位元組）", addr, len(record))
	}
	original, err := parseIntelHex(bytes.NewReader(shared))
	if err != nil {
		return nil, fmt.Errorf("韌體不是有效的 Intel HEX：%w", err)
	}
	if identityRangeHasData(original, addr, len(record)) {
		return nil, errIdentityNotSharedFile
	}

	eol := []byte("\n")
	if bytes.Contains(shared, []byte("\r\n")) {
		eol = []byte("\r\n")
	}
	inserted := identityHexRecords(addr, record, eol)
	at := identityEOFOffset(shared)
	merged := make([]byte, 0, len(shared)+len(inserted))
	merged = append(merged, shared[:at]...)
	merged = append(merged, inserted...)
	merged = append(merged, shared[at:]...)

	if err := identityCheckMerged(original, merged, addr, record); err != nil {
		return nil, err
	}
	return merged, nil
}

// parseIntelHex accepts only blank lines after the end-of-file record, so on a
// file it accepted the last non-blank line is that record.
func identityEOFOffset(shared []byte) int {
	at := 0
	for off := 0; off < len(shared); {
		next := bytes.IndexByte(shared[off:], '\n')
		lineEnd := len(shared)
		if next >= 0 {
			lineEnd = off + next + 1
		}
		if len(bytes.TrimSpace(shared[off:lineEnd])) > 0 {
			at = off
		}
		off = lineEnd
	}
	return at
}

// The upper address is always restated because the shared file's last
// extended segment or linear address record still applies at the insertion
// point.
func identityHexRecords(addr uint32, record []byte, eol []byte) []byte {
	var out []byte
	cur := uint64(addr)
	rest := record
	upper := -1
	for len(rest) > 0 {
		if u := int(cur >> 16); u != upper {
			upper = u
			out = identityAppendHexLine(out, 0x04, 0, []byte{byte(u >> 8), byte(u)}, eol)
		}
		n := min(len(rest), 16, int(0x10000-(cur&0xFFFF)))
		out = identityAppendHexLine(out, 0x00, uint16(cur), rest[:n], eol)
		cur += uint64(n)
		rest = rest[n:]
	}
	return out
}

func identityAppendHexLine(out []byte, kind byte, offset uint16, data []byte, eol []byte) []byte {
	raw := append([]byte{byte(len(data)), byte(offset >> 8), byte(offset), kind}, data...)
	var sum byte
	for _, b := range raw {
		sum += b
	}
	raw = append(raw, -sum)
	out = append(out, ':')
	out = fmt.Appendf(out, "%X", raw)
	return append(out, eol...)
}

func identityCheckMerged(original *hexImage, merged []byte, addr uint32, record []byte) error {
	img, err := parseIntelHex(bytes.NewReader(merged))
	if err != nil {
		return fmt.Errorf("暫存映像不是有效的 Intel HEX：%w", err)
	}
	total := 0
	for _, seg := range original.segments {
		got, ok := img.read(uint32(seg.addr), len(seg.data))
		if !ok || !bytes.Equal(got, seg.data) {
			return fmt.Errorf("暫存映像在 0x%08X 的共用檔資料與原檔不同", seg.addr)
		}
		total += len(seg.data)
	}
	if got, ok := img.read(addr, len(record)); !ok || !bytes.Equal(got, record) {
		return fmt.Errorf("暫存映像在 0x%08X 讀不到裝置識別紀錄", addr)
	}
	mergedTotal := 0
	for _, seg := range img.segments {
		mergedTotal += len(seg.data)
	}
	if mergedTotal != total+len(record) {
		return fmt.Errorf("暫存映像的資料量 %d 不等於共用檔 %d 加紀錄 %d", mergedTotal, total, len(record))
	}
	return nil
}
