package elevate

import (
	"time"

	"golang.org/x/sys/windows"
)

// IsElevated reports whether the process runs with an elevated (admin) token.
func IsElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// Relaunch starts exe elevated (UAC prompt) with args; the caller should exit
// afterwards. It fails with an error when the user declines the prompt.
func Relaunch(exe, args string) error {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	params, _ := windows.UTF16PtrFromString(args)
	return windows.ShellExecute(0, verb, file, params, nil, windows.SW_HIDE)
}

// WaitExit blocks until the process pid exits (or timeout).
func WaitExit(pid uint32, timeout time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
}

// Supported reports whether Relaunch works here.
func Supported() bool { return true }
