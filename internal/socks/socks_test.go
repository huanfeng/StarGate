package socks

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

// fakeProxy accepts one SOCKS5 client, records the requested target and
// replies with the given status code.
func fakeProxy(t *testing.T, status byte) (addr string, got chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var g [3]byte
		io.ReadFull(c, g[:])
		c.Write([]byte{5, 0})
		var h [4]byte
		io.ReadFull(c, h[:])
		target := ""
		switch h[3] {
		case 1:
			var ip [4]byte
			io.ReadFull(c, ip[:])
			target = net.IP(ip[:]).String()
		case 3:
			var l [1]byte
			io.ReadFull(c, l[:])
			b := make([]byte, l[0])
			io.ReadFull(c, b)
			target = string(b)
		}
		var p [2]byte
		io.ReadFull(c, p[:])
		got <- target
		c.Write([]byte{5, status, 0, 1, 0, 0, 0, 0, 0, 0})
	}()
	return ln.Addr().String(), got
}

func TestDialDomainAndIP(t *testing.T) {
	for _, host := range []string{"example.com", "203.0.113.7"} {
		addr, got := fakeProxy(t, 0)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		c, err := Dial(ctx, addr, net.JoinHostPort(host, "443"))
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		c.Close()
		if g := <-got; g != host {
			t.Fatalf("proxy saw %q, want %q", g, host)
		}
	}
}

func TestDialErrors(t *testing.T) {
	addr, _ := fakeProxy(t, 5) // connection refused
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := Dial(ctx, addr, "example.com:80"); err == nil {
		t.Fatal("a failed SOCKS reply must be an error")
	}
	for _, bad := range []string{"example.com", "example.com:0", "example.com:99999", "example.com:x"} {
		if _, err := Dial(ctx, addr, bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
