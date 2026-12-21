package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"stargate/internal/socks"
)

// UDPThrough relays a DNS query to target through the SOCKS proxy (tests UDP
// forwarding of the proxy chain).
func UDPThrough(ctx context.Context, proxy, target string, timeout time.Duration) Result {
	return udpDNS(ctx, proxy, target, timeout)
}

// DNSDirect sends a DNS query for name to server ("ip" or "ip:port") over UDP.
func DNSDirect(ctx context.Context, server, name string, timeout time.Duration) Result {
	if _, _, err := net.SplitHostPort(server); err != nil {
		server = net.JoinHostPort(server, "53")
	}
	c, err := net.DialTimeout("udp", server, timeout)
	if err != nil {
		return Result{Err: shortErr(err)}
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(timeout))
	q := dnsQuery(name)
	start := time.Now()
	if _, err := c.Write(q); err != nil {
		return Result{Err: shortErr(err)}
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		return Result{Err: shortErr(err)}
	}
	if !dnsReplyOK(q, buf[:n]) {
		return Result{Err: "DNS 应答无效"}
	}
	if rc := buf[3] & 0x0f; rc != 0 {
		return Result{Err: "DNS 返回错误码 " + strconv.Itoa(int(rc))}
	}
	return Result{Ms: int(time.Since(start).Milliseconds()) + 1}
}

// Trace fetches Cloudflare's trace endpoint (through proxy when proxy != "")
// and returns the exit IP and its country code.
func Trace(ctx context.Context, proxy string, timeout time.Duration) (Result, string) {
	cl := socks.DirectClient(timeout)
	if proxy != "" {
		cl = socks.HTTPClient(proxy, timeout)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.cloudflare.com/cdn-cgi/trace", nil)
	if err != nil {
		return Result{Err: err.Error()}, ""
	}
	start := time.Now()
	resp, err := cl.Do(req)
	if err != nil {
		return Result{Err: shortErr(err)}, ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	ms := int(time.Since(start).Milliseconds()) + 1
	var ip, loc string
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "ip="); ok {
			ip = v
		}
		if v, ok := strings.CutPrefix(line, "loc="); ok {
			loc = v
		}
	}
	if ip == "" {
		return Result{Err: "无法识别出口 IP"}, ""
	}
	if loc != "" {
		ip += " · " + loc
	}
	return Result{Ms: ms}, ip
}

// HTTPCheck GETs url (through proxy when proxy != "") and returns the
// latency and status code; status >= 500 counts as failure.
func HTTPCheck(ctx context.Context, proxy, url string, timeout time.Duration) (Result, int) {
	cl := socks.DirectClient(timeout)
	if proxy != "" {
		cl = socks.HTTPClient(proxy, timeout)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Result{Err: err.Error()}, 0
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) stargate-check")
	start := time.Now()
	resp, err := cl.Do(req)
	if err != nil {
		return Result{Err: shortErr(err)}, 0
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		return Result{Err: "HTTP " + strconv.Itoa(resp.StatusCode)}, resp.StatusCode
	}
	return Result{Ms: int(time.Since(start).Milliseconds()) + 1}, resp.StatusCode
}
