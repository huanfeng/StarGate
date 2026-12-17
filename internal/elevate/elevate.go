// Package elevate handles administrator rights (needed for the TUN adapter).
package elevate

import "errors"

var ErrUnsupported = errors.New("当前系统不支持自动提权")
