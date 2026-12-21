//go:build !windows

package service

// foreignListeners: the owner table is only read on Windows; elsewhere a
// conflict shows up as a failed bind (checked before Xray starts).
func foreignListeners(port int, ownPID int) []string { return nil }
