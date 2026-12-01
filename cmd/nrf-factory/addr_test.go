package main

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func TestIsAddrInUseDetectsSecondListen(t *testing.T) {
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	addr := first.Addr().String()
	second, err := net.Listen("tcp", addr)
	if err == nil {
		second.Close()
		t.Fatalf("second listen on %s succeeded", addr)
	}
	if !isAddrInUse(err) {
		t.Fatalf("isAddrInUse(%v) = false, want true", err)
	}

	msg, ok := listenErrorMessage(addr, err)
	if !ok {
		t.Fatalf("listenErrorMessage(%q, %v) ok = false", addr, err)
	}
	for _, want := range []string{addr, "已被使用", "-addr"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
}

func TestIsAddrInUseRejectsUnrelatedErrors(t *testing.T) {
	_, parseErr := net.Listen("tcp", "not-an-address")
	if parseErr == nil {
		t.Fatal("listen on malformed address succeeded")
	}
	for _, err := range []error{errors.New("boom"), parseErr} {
		if isAddrInUse(err) {
			t.Errorf("isAddrInUse(%v) = true, want false", err)
		}
		if msg, ok := listenErrorMessage("127.0.0.1:1", err); ok || msg != "" {
			t.Errorf("listenErrorMessage(%v) = %q, %v; want \"\", false", err, msg, ok)
		}
	}
}
