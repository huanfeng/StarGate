// Package sysproxy points the operating system's proxy settings at StarGate
// (client mode). Only Windows is implemented; elsewhere it reports
// ErrUnsupported.
package sysproxy

import (
	"errors"
	"strings"
)

var ErrUnsupported = errors.New("当前系统不支持自动设置系统代理")

// Built-in exception groups (addresses that must never go through the proxy).
const (
	LoopbackBypass = "localhost;127.*;[::1];<local>"
	LANBypass      = "10.*;172.16.*;172.17.*;172.18.*;172.19.*;172.20.*;172.21.*;172.22.*;172.23.*;172.24.*;172.25.*;172.26.*;172.27.*;172.28.*;172.29.*;172.30.*;172.31.*;192.168.*;169.254.*"
)

// Bypass assembles the OS exception list: the enabled built-in groups plus
// the user's own entries.
func Bypass(loopback, lan bool, custom string) string {
	var parts []string
	if loopback {
		parts = append(parts, LoopbackBypass)
	}
	if lan {
		parts = append(parts, LANBypass)
	}
	if c := strings.Trim(custom, "; "); c != "" {
		parts = append(parts, c)
	}
	return strings.Join(parts, ";")
}

// State is the current OS proxy configuration.
type State struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server,omitempty"`
}
