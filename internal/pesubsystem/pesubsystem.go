// Package pesubsystem reads the subsystem field of a PE executable, so the
// release check and the program's own GUI-build detection read the same field.
package pesubsystem

import (
	"debug/pe"
	"errors"
)

func Read(path string) (uint16, error) {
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
		return 0, errors.New("no optional header")
	}
}
