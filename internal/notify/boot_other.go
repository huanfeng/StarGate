//go:build !linux && !windows

package notify

import "time"

func bootTime() time.Time { return time.Time{} }
