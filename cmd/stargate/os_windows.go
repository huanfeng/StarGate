package main

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func isAddrInUse(err error) bool { return errors.Is(err, windows.WSAEADDRINUSE) }

func openURL(url string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

// fatalDialog shows startup errors: a windowsgui binary has no console.
func fatalDialog(err error) {
	title, _ := windows.UTF16PtrFromString("StarGate")
	msg, _ := windows.UTF16PtrFromString(err.Error())
	windows.MessageBox(0, msg, title, windows.MB_OK|windows.MB_ICONERROR)
}
