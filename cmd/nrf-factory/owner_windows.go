//go:build windows

package main

import "os"

// The upload directory sits in the account's own %TEMP%, whose ACL admits only that account.
func ownedByCurrentUser(os.FileInfo) bool {
	return true
}
