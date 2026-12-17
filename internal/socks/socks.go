// Package socks is a minimal SOCKS5 CONNECT client (no auth) used to reach
// the network through Xray's local inbounds.
package socks

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

// Dial connects to addr ("host:port") through the SOCKS5 proxy at proxy.
func Dial(ctx context.Context, proxy, addr string) (net.Conn, error) {
	host, ps, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(ps)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("invalid port in %q", addr)
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	if err := handshake(c, host, port); err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

func handshake(c net.Conn, host string, port int) error {
	_, err := request(c, 1, host, port)
	return err
}

// request performs the greeting and one SOCKS5 command (1 = CONNECT,
// 3 = UDP ASSOCIATE) and returns the bound address from the reply.
func request(c net.Conn, cmd byte, host string, port int) (*net.UDPAddr, error) {
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		return nil, err
	}
	var resp [2]byte
	if _, err := io.ReadFull(c, resp[:]); err != nil {
		return nil, err
	}
	if resp[0] != 5 || resp[1] != 0 {
		return nil, errors.New("socks5: no acceptable auth method")
	}
	req, err := appendAddr([]byte{5, cmd, 0}, host, port)
	if err != nil {
		return nil, err
	}
	if _, err := c.Write(req); err != nil {
		return nil, err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		return nil, err
	}
	if hdr[1] != 0 {
		return nil, fmt.Errorf("socks5: request failed (code %d)", hdr[1])
	}
	var ip net.IP
	switch hdr[3] {
	case 1, 4:
		n := 4
		if hdr[3] == 4 {
			n = 16
		}
		ip = make(net.IP, n)
		if _, err := io.ReadFull(c, ip); err != nil {
			return nil, err
		}
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(c, make([]byte, int(l[0]))); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("socks5: bad reply")
	}
	var p [2]byte
	if _, err := io.ReadFull(c, p[:]); err != nil {
		return nil, err
	}
	return &net.UDPAddr{IP: ip, Port: int(binary.BigEndian.Uint16(p[:]))}, nil
}

func appendAddr(b []byte, host string, port int) ([]byte, error) {
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		b = append(append(b, 1), ip.To4()...)
	} else if ip != nil {
		b = append(append(b, 4), ip.To16()...)
	} else {
		if len(host) > 255 {
			return nil, errors.New("socks5: host too long")
		}
		b = append(append(b, 3, byte(len(host))), host...)
	}
	return binary.BigEndian.AppendUint16(b, uint16(port)), nil
}

// UDPExchange sends one UDP datagram to target ("ip:port") through the
// SOCKS5 proxy (UDP ASSOCIATE) and waits for the first reply. It returns
// the reply payload and the round-trip time of the datagram.
func UDPExchange(ctx context.Context, proxy, target string, payload []byte) ([]byte, time.Duration, error) {
	host, ps, err := net.SplitHostPort(target)
	if err != nil {
		return nil, 0, err
	}
	port, _ := strconv.Atoi(ps)
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, 0, err
	}
	defer c.Close() // closing the control connection ends the association
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	bnd, err := request(c, 3, "0.0.0.0", 0)
	if err != nil {
		return nil, 0, err
	}
	relay := bnd
	if relay.IP == nil || relay.IP.IsUnspecified() {
		ph, _, _ := net.SplitHostPort(proxy)
		relay = &net.UDPAddr{IP: net.ParseIP(ph), Port: bnd.Port}
	}
	u, err := net.DialUDP("udp", nil, relay)
	if err != nil {
		return nil, 0, err
	}
	defer u.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = u.SetDeadline(dl)
	}
	pkt, err := appendAddr([]byte{0, 0, 0}, host, port)
	if err != nil {
		return nil, 0, err
	}
	pkt = append(pkt, payload...)
	start := time.Now()
	if _, err := u.Write(pkt); err != nil {
		return nil, 0, err
	}
	buf := make([]byte, 65535)
	n, err := u.Read(buf)
	if err != nil {
		return nil, 0, err
	}
	rtt := time.Since(start)
	b := buf[:n]
	if len(b) < 4 || b[2] != 0 {
		return nil, 0, errors.New("socks5: bad udp reply")
	}
	off := 4
	switch b[3] {
	case 1:
		off += 4
	case 4:
		off += 16
	case 3:
		if len(b) < 5 {
			return nil, 0, errors.New("socks5: bad udp reply")
		}
		off += 1 + int(b[4])
	}
	off += 2
	if off > len(b) {
		return nil, 0, errors.New("socks5: short udp reply")
	}
	return b[off:], rtt, nil
}

// HTTPClient returns an HTTP client whose connections go through proxy.
// Proxy environment variables are ignored on purpose.
func HTTPClient(proxy string, timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return Dial(ctx, proxy, addr)
		},
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   true,
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

// DirectClient is an HTTP client that ignores proxy environment variables.
func DirectClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil, ForceAttemptHTTP2: true, DisableKeepAlives: true}, Timeout: timeout}
}
