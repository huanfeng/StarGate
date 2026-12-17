package probe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"syscall"
	"time"
)

// Ping sends count ICMP echo requests to host and returns the average RTT of
// the replies. It uses a raw socket (needs CAP_NET_RAW) and falls back to an
// unprivileged ICMP datagram socket (net.ipv4.ping_group_range).
func Ping(ctx context.Context, host string, count int, timeout time.Duration) Result {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return Result{Err: "域名解析失败"}
	}
	dst := ips[0]
	conn, raw, err := icmpConn()
	if err != nil {
		return Result{Err: "无法发送 ICMP: " + shortErr(err)}
	}
	defer conn.Close()
	var idb [2]byte
	rand.Read(idb[:])
	id := binary.BigEndian.Uint16(idb[:])
	var total time.Duration
	got := 0
	for seq := 1; seq <= count; seq++ {
		if ctx.Err() != nil {
			break
		}
		msg := echoRequest(id, uint16(seq))
		var addr net.Addr = &net.IPAddr{IP: dst}
		if !raw {
			addr = &net.UDPAddr{IP: dst}
		}
		start := time.Now()
		if _, err := conn.WriteTo(msg, addr); err != nil {
			return Result{Err: shortErr(err)}
		}
		deadline := start.Add(timeout)
		_ = conn.SetReadDeadline(deadline)
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				break // timeout: lost
			}
			if !sameIP(from, dst) || n < 8 || buf[0] != 0 {
				continue // not an echo reply from our target
			}
			// Raw sockets see every reply on the host: match our ID. Datagram
			// sockets get the ID rewritten by the kernel, but only see their own.
			if raw && binary.BigEndian.Uint16(buf[4:6]) != id {
				continue
			}
			if binary.BigEndian.Uint16(buf[6:8]) != uint16(seq) {
				continue
			}
			total += time.Since(start)
			got++
			break
		}
	}
	if got == 0 {
		return Result{Err: "超时(无响应)"}
	}
	ms := int((total / time.Duration(got)).Milliseconds()) + 1
	r := Result{Ms: ms}
	return r
}

func sameIP(a net.Addr, ip net.IP) bool {
	switch v := a.(type) {
	case *net.IPAddr:
		return v.IP.Equal(ip)
	case *net.UDPAddr:
		return v.IP.Equal(ip)
	}
	return false
}

func icmpConn() (net.PacketConn, bool, error) {
	if c, err := net.ListenPacket("ip4:icmp", "0.0.0.0"); err == nil {
		return c, true, nil
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, syscall.IPPROTO_ICMP)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{}); err != nil {
		syscall.Close(fd)
		return nil, false, err
	}
	f := os.NewFile(uintptr(fd), "icmp")
	defer f.Close()
	c, err := net.FilePacketConn(f)
	if err != nil {
		return nil, false, errors.New("icmp socket: " + err.Error())
	}
	return c, false, nil
}
