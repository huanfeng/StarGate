//go:build !windows

package service

func lookupProcess(network, src string) string { return "" }
