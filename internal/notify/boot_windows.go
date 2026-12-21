package notify

import (
	"syscall"
	"time"
)

func bootTime() time.Time {
	p := syscall.NewLazyDLL("kernel32.dll").NewProc("GetTickCount64")
	ms, _, _ := p.Call()
	if ms == 0 {
		return time.Time{}
	}
	return time.Now().Add(-time.Duration(ms) * time.Millisecond)
}
