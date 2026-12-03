package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	readChipTestSerial  = "123456789"
	readChipTestAddress = uint32(0x1000)
	readChipTestOK      = `{"devices":[{"memoryData":[{"startAddress":"0x1000","values":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]}],"name":"memory-read","serialNumber":"000123456789"}]}`
)

var readChipTestBytes = []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

type fakeChipRead struct {
	t        *testing.T
	output   string
	err      error
	block    bool
	args     [][]string
	deadline time.Duration
	started  chan struct{}
}

func (f *fakeChipRead) run(ctx context.Context, _ string, args []string, output io.Writer) error {
	f.args = append(f.args, args)
	deadline, ok := ctx.Deadline()
	if !ok {
		f.t.Error("device read ran without a deadline")
	}
	f.deadline = time.Until(deadline)
	_, _ = io.WriteString(output, f.output)
	if f.block {
		if f.started != nil {
			close(f.started)
		}
		<-ctx.Done()
		return errors.New("signal: killed")
	}
	return f.err
}

func readChipWith(t *testing.T, ctx context.Context, f *fakeChipRead, serial string, length int) ([]byte, error) {
	t.Helper()
	f.t = t
	return readChipBytes(ctx, f.run, "nrfutil", serial, readChipTestAddress, length)
}

func TestReadChipBytesSuccess(t *testing.T) {
	for _, serial := range []string{"123456789", "000123456789", "0123456789"} {
		f := &fakeChipRead{output: readChipTestOK + "\n"}
		got, err := readChipWith(t, context.Background(), f, serial, len(readChipTestBytes))
		if err != nil {
			t.Fatalf("serial %q: err = %v", serial, err)
		}
		if !bytes.Equal(got, readChipTestBytes) {
			t.Fatalf("serial %q: got %v, want %v", serial, got, readChipTestBytes)
		}
	}
}

func TestReadChipBytesArgs(t *testing.T) {
	f := &fakeChipRead{output: readChipTestOK}
	if _, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{
		"device", "read",
		"--serial-number", readChipTestSerial,
		"--address", "0x1000",
		"--bytes", "16",
		"--width", "8",
		"--json", "--skip-overhead",
	}}
	if !reflect.DeepEqual(f.args, want) {
		t.Fatalf("args = %v, want %v", f.args, want)
	}
	if f.deadline <= 0 || f.deadline > chipReadTimeout {
		t.Fatalf("deadline in %v, want within %v", f.deadline, chipReadTimeout)
	}
}

func TestReadChipBytesDataAfterOtherLines(t *testing.T) {
	output := "warning: something\n{\"type\":\"task_begin\"}\n\n" + readChipTestOK + "\n"
	f := &fakeChipRead{output: output}
	got, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, readChipTestBytes) {
		t.Fatalf("got %v, want %v", got, readChipTestBytes)
	}

	for _, extra := range []string{`{"devices":[]}`, readChipTestOK} {
		f := &fakeChipRead{output: output + extra + "\n"}
		got, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16)
		if !errors.Is(err, errChipUnreadable) || got != nil {
			t.Fatalf("second devices line %s: got (%v, %v), want errChipUnreadable", extra, got, err)
		}
	}
}

func TestReadChipBytesSerialMissingOrZero(t *testing.T) {
	for _, serial := range []string{"", "0", "000000000000"} {
		f := &fakeChipRead{output: readChipTestOK}
		_, err := readChipWith(t, context.Background(), f, serial, 16)
		if !errors.Is(err, errChipUnreadable) {
			t.Fatalf("requested serial %q: err = %v, want errChipUnreadable", serial, err)
		}
		if len(f.args) != 0 {
			t.Fatalf("requested serial %q: ran nrfutil %d times, want 0", serial, len(f.args))
		}
	}

	noSerial := `{"devices":[{"memoryData":[{"startAddress":"0x1000","values":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]}],"name":"memory-read"}]}`
	for _, output := range []string{
		noSerial,
		strings.Replace(readChipTestOK, "000123456789", "", 1),
		strings.Replace(readChipTestOK, "000123456789", "000000000000", 1),
	} {
		f := &fakeChipRead{output: output}
		_, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16)
		if !errors.Is(err, errChipUnreadable) {
			t.Fatalf("output %s: err = %v, want errChipUnreadable", output, err)
		}
	}
}

func TestReadChipBytesUnreadable(t *testing.T) {
	exit1 := &exec.ExitError{}
	device := func(memory string) string {
		return `{"devices":[{"memoryData":[` + memory + `],"name":"memory-read","serialNumber":"000123456789"}]}`
	}
	values16 := `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]`
	memory := func(start, values string) string {
		return `{"startAddress":"` + start + `","values":` + values + `}`
	}
	cases := []struct {
		name   string
		output string
		err    error
	}{
		{"exit code", readChipTestOK, exit1},
		{"exit code with no output", "", exit1},
		{"empty output", "", nil},
		{"not json", "Error: something went wrong\n", nil},
		{"no devices", `{"type":"task_end","result":"success"}`, nil},
		{"null devices", `{"devices":null}`, nil},
		{"zero devices", `{"devices":[]}`, nil},
		{"two devices", `{"devices":[{"memoryData":[` + memory("0x1000", values16) + `],"serialNumber":"000123456789"},{"memoryData":[` + memory("0x1000", values16) + `],"serialNumber":"000123456780"}]}`, nil},
		{"serial mismatch", strings.Replace(readChipTestOK, "000123456789", "000123456780", 1), nil},
		{"no memory data", device(""), nil},
		{"two memory data", device(memory("0x1000", values16) + "," + memory("0x1010", values16)), nil},
		{"start address mismatch", device(memory("0x1010", values16)), nil},
		{"start address without prefix", device(memory("1000", values16)), nil},
		{"start address not hex", device(memory("0xZZ", values16)), nil},
		{"start address too large", device(memory("0x100001000", values16)), nil},
		{"too few values", device(memory("0x1000", `[1,2,3]`)), nil},
		{"too many values", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17]`)), nil},
		{"value above 255", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,256]`)), nil},
		{"negative value", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,-1]`)), nil},
		{"fractional value", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,1.5]`)), nil},
		{"exponent value", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,1e1]`)), nil},
		{"string value", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,"16"]`)), nil},
		{"null value", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,null]`)), nil},
		{"value with decimal point", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,1.0]`)), nil},
		{"value with zero exponent", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,1e0]`)), nil},
		{"negative zero", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,-0]`)), nil},
		{"leading zero", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,01]`)), nil},
		{"very long number", device(memory("0x1000", `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,`+strings.Repeat("9", 400)+`]`)), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeChipRead{output: tc.output, err: tc.err}
			got, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16)
			if !errors.Is(err, errChipUnreadable) {
				t.Fatalf("err = %v, want errChipUnreadable", err)
			}
			if got != nil {
				t.Fatalf("got %v, want nil", got)
			}
			if strings.ContainsAny(err.Error(), "\r\n") {
				t.Fatalf("error message has a line break: %q", err.Error())
			}
		})
	}
}

func TestReadChipBytesKeepsCause(t *testing.T) {
	exit1 := &exec.ExitError{}
	f := &fakeChipRead{output: "Error: probe\nsecond line\n", err: exit1}
	_, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16)
	if !errors.Is(err, errChipUnreadable) || !errors.Is(err, exit1) {
		t.Fatalf("err = %v, want errChipUnreadable wrapping the run error", err)
	}
	if strings.ContainsAny(err.Error(), "\r\n") || !strings.Contains(err.Error(), "Error: probe second line") {
		t.Fatalf("err message = %q", err.Error())
	}
}

func TestReadChipBytesTruncatesOutput(t *testing.T) {
	f := &fakeChipRead{output: strings.Repeat("x", 10*checkConnectDetailMaxRunes), err: &exec.ExitError{}}
	_, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16)
	if !errors.Is(err, errChipUnreadable) {
		t.Fatalf("err = %v, want errChipUnreadable", err)
	}
	if n := len([]rune(err.Error())); n > checkConnectDetailMaxRunes+len([]rune(errChipUnreadable.Error()))+3 {
		t.Fatalf("error message is %d runes long", n)
	}
}

func TestReadChipBytesInvalidLength(t *testing.T) {
	f := &fakeChipRead{output: readChipTestOK}
	_, err := readChipWith(t, context.Background(), f, readChipTestSerial, 0)
	if !errors.Is(err, errChipUnreadable) {
		t.Fatalf("err = %v, want errChipUnreadable", err)
	}
	if len(f.args) != 0 {
		t.Fatalf("ran nrfutil %d times, want 0", len(f.args))
	}
}

func TestReadChipBytesTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	f := &fakeChipRead{output: readChipTestOK, block: true}
	_, err := readChipWith(t, ctx, f, readChipTestSerial, 16)
	if !errors.Is(err, errChipUnreadable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want errChipUnreadable and context.DeadlineExceeded", err)
	}
}

func TestReadChipBytesOwnTimeout(t *testing.T) {
	prev := chipReadTimeout
	chipReadTimeout = 50 * time.Millisecond
	t.Cleanup(func() { chipReadTimeout = prev })
	f := &fakeChipRead{output: readChipTestOK, block: true}
	_, err := readChipWith(t, context.Background(), f, readChipTestSerial, 16)
	if !errors.Is(err, errChipUnreadable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want errChipUnreadable and context.DeadlineExceeded", err)
	}
}

func TestReadChipBytesCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fakeChipRead{output: readChipTestOK, block: true, started: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := readChipWith(t, ctx, f, readChipTestSerial, 16)
		done <- err
	}()
	<-f.started
	cancel()
	err := <-done
	if !errors.Is(err, errChipUnreadable) {
		t.Fatalf("err = %v, want errChipUnreadable", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
