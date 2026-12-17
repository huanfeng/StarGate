//go:build !linux && !windows

package probe

import (
	"context"
	"time"
)

func Ping(ctx context.Context, host string, count int, timeout time.Duration) Result {
	return Result{Err: "当前系统不支持 ICMP 测试"}
}
