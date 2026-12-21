package main

import "golang.org/x/sys/windows"

// Declare DPI awareness before any window (the tray) is created; otherwise
// Windows bitmap-stretches the tray menu on scaled displays and it looks blurry.
func init() {
	user32 := windows.NewLazySystemDLL("user32.dll")
	const perMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	if p := user32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		if r, _, _ := p.Call(perMonitorV2); r != 0 {
			return
		}
	}
	// Older Windows 10 / 8.1 fallbacks.
	if p := windows.NewLazySystemDLL("shcore.dll").NewProc("SetProcessDpiAwareness"); p.Find() == nil {
		if r, _, _ := p.Call(2); r == 0 {
			return
		}
	}
	if p := user32.NewProc("SetProcessDPIAware"); p.Find() == nil {
		p.Call()
	}
}
