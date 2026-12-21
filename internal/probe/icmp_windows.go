package probe

import (
	"context"
	"net"
	"syscall"
	"time"
	"unsafe"
)

var (
	iphlpapi         = syscall.NewLazyDLL("iphlpapi.dll")
	procIcmpCreate   = iphlpapi.NewProc("IcmpCreateFile")
	procIcmpClose    = iphlpapi.NewProc("IcmpCloseHandle")
	procIcmpSendEcho = iphlpapi.NewProc("IcmpSendEcho")
)

// Ping uses the Windows ICMP API (no administrator rights needed).
func Ping(ctx context.Context, host string, count int, timeout time.Duration) Result {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return Result{Err: "域名解析失败"}
	}
	ip4 := ips[0].To4()
	h, _, _ := procIcmpCreate.Call()
	if h == 0 || h == ^uintptr(0) {
		return Result{Err: "无法发送 ICMP"}
	}
	defer procIcmpClose.Call(h)
	addr := uint32(ip4[0]) | uint32(ip4[1])<<8 | uint32(ip4[2])<<16 | uint32(ip4[3])<<24
	data := []byte("stargate-ping-stargate-ping-stargate-ping-stargate-p")
	reply := make([]byte, 28+len(data)+8+64)
	var total time.Duration
	got := 0
	for i := 0; i < count && ctx.Err() == nil; i++ {
		n, _, _ := procIcmpSendEcho.Call(h, uintptr(addr), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0,
			uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), uintptr(timeout/time.Millisecond))
		if n == 0 {
			continue
		}
		// ICMP_ECHO_REPLY: Address uint32, Status uint32, RoundTripTime uint32
		status := *(*uint32)(unsafe.Pointer(&reply[4]))
		rtt := *(*uint32)(unsafe.Pointer(&reply[8]))
		if status == 0 {
			total += time.Duration(rtt) * time.Millisecond
			got++
		}
	}
	if got == 0 {
		return Result{Err: "超时(无响应)"}
	}
	return Result{Ms: int((total / time.Duration(got)).Milliseconds()) + 1}
}
