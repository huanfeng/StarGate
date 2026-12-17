//go:build !windows

package elevate

import (
	"os"
	"syscall"
	"time"
)

func IsElevated() bool { return os.Geteuid() == 0 }

func Relaunch(exe, args string) error { return ErrUnsupported }

// WaitExit polls until pid is gone.
func WaitExit(pid uint32, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if syscall.Kill(int(pid), 0) != nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func Supported() bool { return false }
