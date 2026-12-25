//go:build !windows && !linux

package tray

import (
	"errors"

	"stargate/internal/httpapi"
)

type App interface {
	Snapshot() httpapi.Snapshot
	SetEnabled(on bool) error
	SetProxyMode(mode string) error
	SelectOutbound(target string) error
	AutoLoginURL(base string) string
	SetTun(on bool) error
	Relaunch() error
	CheckUpdate() (string, error)
	ApplyUpdate() error
}

type Options struct {
	App            App
	SetSystemProxy func(mode string) error
	Quit           func()
}

var ErrUnsupported = errors.New("当前系统不支持托盘")

// Run blocks forever on unsupported systems (the web UI still works).
func Run(o Options) { select {} }
func Stop()         {}

// PromoteAutostart is a no-op here.
func PromoteAutostart() {}
