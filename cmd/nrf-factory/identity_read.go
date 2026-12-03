package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// One read took 0.15 to 0.28 s (measured 2026-12-03, macOS, nRF54L15, nrfutil-device 2.19.4).
var chipReadTimeout = 10 * time.Second

var errChipUnreadable = errors.New("讀不到晶片記憶體")

type chipReadError struct {
	detail string
	cause  error
}

func (e *chipReadError) Error() string {
	return errChipUnreadable.Error() + ": " + checkConnectDetail(e.detail)
}

func (e *chipReadError) Unwrap() []error {
	if e.cause == nil {
		return []error{errChipUnreadable}
	}
	return []error{errChipUnreadable, e.cause}
}

func chipUnreadable(cause error, format string, args ...any) error {
	return &chipReadError{detail: fmt.Sprintf(format, args...), cause: cause}
}

type chipReadOutput struct {
	Devices *[]struct {
		MemoryData []struct {
			StartAddress string            `json:"startAddress"`
			Values       []json.RawMessage `json:"values"`
		} `json:"memoryData"`
		SerialNumber string `json:"serialNumber"`
	} `json:"devices"`
}

func readChipBytes(ctx context.Context, run commandRunner, command, serial string, address uint32, length int) ([]byte, error) {
	if length <= 0 {
		return nil, chipUnreadable(nil, "位元組數 %d 無效", length)
	}
	if strings.TrimLeft(serial, "0") == "" {
		return nil, chipUnreadable(nil, "J-Link 序號 %q 無效", serial)
	}
	readCtx, cancel := context.WithTimeout(ctx, chipReadTimeout)
	defer cancel()
	args := []string{
		"device", "read",
		"--serial-number", serial,
		"--address", fmt.Sprintf("0x%X", address),
		"--bytes", strconv.Itoa(length),
		"--width", "8",
		"--json", "--skip-overhead",
	}
	var output bytes.Buffer
	if err := run(readCtx, command, args, &output); err != nil {
		if ctxErr := readCtx.Err(); ctxErr != nil {
			return nil, chipUnreadable(ctxErr, "nrfutil device read: %v", ctxErr)
		}
		return nil, chipUnreadable(err, "nrfutil device read: %v: %s", err, output.String())
	}
	return parseChipRead(output.Bytes(), serial, address, length)
}

func parseChipRead(output []byte, serial string, address uint32, length int) ([]byte, error) {
	var data chipReadOutput
	found := 0
	for _, line := range bytes.Split(output, []byte("\n")) {
		var candidate chipReadOutput
		if json.Unmarshal(bytes.TrimSpace(line), &candidate) == nil && candidate.Devices != nil {
			data = candidate
			found++
		}
	}
	if found != 1 {
		return nil, chipUnreadable(nil, "輸出有 %d 行資料: %s", found, output)
	}
	devices := *data.Devices
	if len(devices) != 1 {
		return nil, chipUnreadable(nil, "輸出有 %d 個裝置", len(devices))
	}
	device := devices[0]
	got := strings.TrimLeft(device.SerialNumber, "0")
	if got == "" || got != strings.TrimLeft(serial, "0") {
		return nil, chipUnreadable(nil, "輸出的 J-Link 序號 %q 不是 %q", device.SerialNumber, serial)
	}
	if len(device.MemoryData) != 1 {
		return nil, chipUnreadable(nil, "輸出有 %d 段記憶體資料", len(device.MemoryData))
	}
	memory := device.MemoryData[0]
	hex, ok := strings.CutPrefix(memory.StartAddress, "0x")
	if !ok {
		hex, ok = strings.CutPrefix(memory.StartAddress, "0X")
	}
	start, err := strconv.ParseUint(hex, 16, 32)
	if !ok || err != nil || uint32(start) != address {
		return nil, chipUnreadable(nil, "輸出的起始位址 %q 不是 0x%X", memory.StartAddress, address)
	}
	if len(memory.Values) != length {
		return nil, chipUnreadable(nil, "輸出有 %d 個位元組，要求 %d", len(memory.Values), length)
	}
	result := make([]byte, length)
	for i, value := range memory.Values {
		b, err := strconv.ParseUint(string(value), 10, 8)
		if err != nil {
			return nil, chipUnreadable(nil, "輸出第 %d 個值 %q 不是位元組", i, value)
		}
		result[i] = byte(b)
	}
	return result, nil
}
