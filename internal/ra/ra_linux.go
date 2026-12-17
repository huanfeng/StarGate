package ra

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

// Run advertises until ctx is done, then withdraws the route (lifetime 0).
func (a *Advertiser) Run(ctx context.Context) error {
	a.defaults()
	ifi, err := net.InterfaceByName(a.Iface)
	if err != nil {
		return err
	}
	ll, err := linkLocal(ifi)
	if err != nil {
		return err
	}
	fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.IPPROTO_ICMPV6)
	if err != nil {
		return fmt.Errorf("创建 ICMPv6 套接字失败: %w", err)
	}
	defer syscall.Close(fd)
	for _, o := range [][2]int{{syscall.IPV6_MULTICAST_HOPS, 255}, {syscall.IPV6_UNICAST_HOPS, 255},
		{syscall.IPV6_MULTICAST_IF, ifi.Index}, {syscall.IPV6_MULTICAST_LOOP, 0}} {
		if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, o[0], o[1]); err != nil {
			return err
		}
	}
	sa := &syscall.SockaddrInet6{ZoneId: uint32(ifi.Index)}
	copy(sa.Addr[:], ll)
	if err := syscall.Bind(fd, sa); err != nil {
		return fmt.Errorf("绑定 %s 失败: %w", ll, err)
	}
	// join all-routers to receive Router Solicitations
	mreq := syscall.IPv6Mreq{Interface: uint32(ifi.Index)}
	copy(mreq.Multiaddr[:], net.ParseIP("ff02::2"))
	_ = syscall.SetsockoptIPv6Mreq(fd, syscall.IPPROTO_IPV6, syscall.IPV6_JOIN_GROUP, &mreq)
	tv := syscall.NsecToTimeval(int64(time.Second))
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)

	dst := &syscall.SockaddrInet6{ZoneId: uint32(ifi.Index)}
	copy(dst.Addr[:], net.ParseIP("ff02::1"))
	send := func(life time.Duration) error {
		return syscall.Sendto(fd, Message(ifi.HardwareAddr, life, a.RDNSS, 3*a.Interval), 0, dst)
	}
	if err := send(a.Lifetime); err != nil {
		return fmt.Errorf("发送 RA 失败: %w", err)
	}
	a.Log(fmt.Sprintf("IPv6 路由宣告已启动(%s,优先级高,生存期 %s)", a.Iface, a.Lifetime))
	solicited := make(chan struct{}, 1)
	go func() { // reader: wake the sender on Router Solicitation
		buf := make([]byte, 1500)
		for ctx.Err() == nil {
			n, _, err := syscall.Recvfrom(fd, buf, 0)
			if err != nil {
				if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
					continue
				}
				return
			}
			if n > 0 && buf[0] == 133 {
				select {
				case solicited <- struct{}{}:
				default:
				}
			}
		}
	}()
	tick := time.NewTicker(a.Interval)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			for i := 0; i < 3; i++ { // withdraw; repeated in case of loss
				_ = send(0)
				time.Sleep(200 * time.Millisecond)
			}
			a.Log("IPv6 路由宣告已撤回")
			return nil
		case <-tick.C:
		case <-solicited:
			if time.Since(last) < 3*time.Second { // RFC 4861 MIN_DELAY_BETWEEN_RAS
				continue
			}
		}
		last = time.Now()
		if err := send(a.Lifetime); err != nil {
			a.Log("发送 RA 失败: " + err.Error())
		}
	}
}

func linkLocal(ifi *net.Interface) (net.IP, error) {
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil, err
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsLinkLocalUnicast() && n.IP.To4() == nil {
			return n.IP, nil
		}
	}
	return nil, fmt.Errorf("%s 没有 IPv6 链路本地地址", ifi.Name)
}
