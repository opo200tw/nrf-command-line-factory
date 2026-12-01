// Command pesubsystem checks the PE subsystem of Windows executables, so the
// release build's linker flags are verified on the artefacts make dist wrote.
//
// Usage: go run ./tools/pesubsystem <path>=gui|console ...
package main

import (
	"debug/pe"
	"fmt"
	"os"
	"strings"
)

var subsystems = map[string]uint16{
	"gui":     pe.IMAGE_SUBSYSTEM_WINDOWS_GUI,
	"console": pe.IMAGE_SUBSYSTEM_WINDOWS_CUI,
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: pesubsystem <path>=gui|console ...")
		os.Exit(2)
	}
	failed := false
	for _, arg := range os.Args[1:] {
		path, kind, ok := strings.Cut(arg, "=")
		want, known := subsystems[kind]
		if !ok || !known {
			fmt.Fprintf(os.Stderr, "bad argument %q, want <path>=gui|console\n", arg)
			os.Exit(2)
		}
		got, err := subsystem(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", path, err)
			failed = true
			continue
		}
		if got != want {
			fmt.Fprintf(os.Stderr, "FAIL %s: subsystem %d, want %d (%s)\n", path, got, want, kind)
			failed = true
			continue
		}
		fmt.Printf("ok   %s: subsystem %d (%s)\n", path, got, kind)
	}
	if failed {
		os.Exit(1)
	}
}

func subsystem(path string) (uint16, error) {
	f, err := pe.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	switch header := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return header.Subsystem, nil
	case *pe.OptionalHeader32:
		return header.Subsystem, nil
	default:
		return 0, fmt.Errorf("no optional header")
	}
}
