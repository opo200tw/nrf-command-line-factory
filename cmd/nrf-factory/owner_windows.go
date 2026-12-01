//go:build windows

package main

import "os"

// No owner check on Windows: this relies on %TEMP% being under the account's own
// profile. If %TEMP% points at a shared directory, this protection does not hold.
func ownedByCurrentUser(os.FileInfo) bool {
	return true
}
