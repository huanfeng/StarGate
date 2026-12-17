//go:build !windows

package main

import "os/exec"

func isAddrInUse(error) bool { return false }

func openURL(url string) error { return exec.Command("xdg-open", url).Start() }

func fatalDialog(error) {}
