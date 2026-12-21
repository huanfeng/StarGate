// Package probe tests nodes: TCP connect time, ICMP ping, real delay of an
// HTTP request through the node, UDP round trip (a DNS query relayed by the
// node) and download speed. Proxy-based tests run through a temporary Xray.
package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"stargate/internal/compile/xray"
	"stargate/internal/node"
	"stargate/internal/procattr"
	"stargate/internal/socks"
)

// Test kinds.
const (
	KindTCP   = "tcp"   // TCP connect to the server port
	KindICMP  = "icmp"  // ICMP echo to the server address
	KindReal  = "real"  // HTTP request to Config.URL through the node
	KindUDP   = "udp"   // DNS query to Config.UDPTarget relayed through the node
	KindSpeed = "speed" // download Config.SpeedURL through the node
)

// Kinds lists all test kinds.
var Kinds = []string{KindTCP, KindICMP, KindReal, KindUDP, KindSpeed}

// Result is a latency in ms (>0), a speed in bytes/s, or an error message.
type Result struct {
	Ms  int    `json:"ms,omitempty"`
	Bps int64  `json:"bps,omitempty"`
	Err string `json:"error,omitempty"`
}

// Value is the number stored for the result (bytes/s for speed, else ms).
func (r Result) Value() int64 {
	if r.Bps > 0 {
		return r.Bps
	}
	return int64(r.Ms)
}

const concurrency = 16

// TCP measures TCP connect time to each node's server.
func TCP(ctx context.Context, nodes []*node.Node) map[string]Result {
	return collect(func(on func(string, Result)) { parallel(nodes, concurrency, tcpOne(ctx), on) })
}

func tcpOne(ctx context.Context) func(*node.Node) Result {
	return func(n *node.Node) Result {
		if n.Protocol == "hysteria2" {
			return Result{Err: "不适用(UDP 协议)"}
		}
		start := time.Now()
		d := net.Dialer{Timeout: 4 * time.Second}
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(n.Address, strconv.Itoa(n.Port)))
		if err != nil {
			return Result{Err: shortErr(err)}
		}
		c.Close()
		return Result{Ms: int(time.Since(start).Milliseconds()) + 1}
	}
}

func collect(run func(on func(string, Result))) map[string]Result {
	out := map[string]Result{}
	var mu sync.Mutex
	run(func(id string, r Result) { mu.Lock(); out[id] = r; mu.Unlock() })
	return out
}

func parallel(nodes []*node.Node, workers int, f func(*node.Node) Result, on func(string, Result)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)
	for _, n := range nodes {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			on(n.ID, f(n))
		}()
	}
	wg.Wait()
}

// Config locates Xray and the test targets.
type Config struct {
	Bin       string
	AssetDir  string
	WorkDir   string
	URL       string        // real-delay URL
	Timeout   time.Duration // per request (real/udp)
	SpeedURL  string
	SpeedTime time.Duration // measuring window of the speed test
	UDPTarget string        // DNS server for the UDP test, default 8.8.8.8:53
}

// Run executes one kind of test for nodes and reports each result through
// on as soon as it is known (on may be called concurrently).
func Run(ctx context.Context, kind string, cfg Config, nodes []*node.Node, on func(id string, r Result)) error {
	if cfg.Timeout == 0 {
		cfg.Timeout = 8 * time.Second
	}
	if cfg.SpeedTime == 0 {
		cfg.SpeedTime = 8 * time.Second
	}
	if cfg.UDPTarget == "" {
		cfg.UDPTarget = "8.8.8.8:53"
	}
	switch kind {
	case KindTCP:
		parallel(nodes, concurrency, tcpOne(ctx), on)
		return nil
	case KindICMP:
		parallel(nodes, concurrency, func(n *node.Node) Result { return Ping(ctx, n.Address, 3, 2*time.Second) }, on)
		return nil
	case KindReal, KindUDP, KindSpeed:
	default:
		return fmt.Errorf("未知的测试类型 %q", kind)
	}
	return viaXray(ctx, cfg, nodes, on, func(n *node.Node, proxy string) Result {
		switch kind {
		case KindReal:
			return get(ctx, proxy, cfg.URL, cfg.Timeout)
		case KindUDP:
			return udpDNS(ctx, proxy, cfg.UDPTarget, cfg.Timeout)
		default:
			return speed(ctx, proxy, cfg.SpeedURL, cfg.SpeedTime)
		}
	}, map[string]int{KindSpeed: 1}[kind])
}

// Real measures the time of one HTTP GET to cfg.URL through each node.
func Real(ctx context.Context, cfg Config, nodes []*node.Node) (map[string]Result, error) {
	var err error
	res := collect(func(on func(string, Result)) { err = Run(ctx, KindReal, cfg, nodes, on) })
	return res, err
}

// viaXray starts a temporary Xray with one local SOCKS inbound per node and
// runs test for each node (workers 0 = default concurrency).
func viaXray(ctx context.Context, cfg Config, nodes []*node.Node, on func(string, Result),
	test func(n *node.Node, proxy string) Result, workers int) error {
	if len(nodes) == 0 {
		return nil
	}
	if workers == 0 {
		workers = concurrency
	}
	ports, err := freePorts(len(nodes))
	if err != nil {
		return err
	}
	conf, errs := xray.BuildProbe(nodes, ports)
	if err := os.MkdirAll(cfg.WorkDir, 0o750); err != nil {
		return err
	}
	var rnd [4]byte
	rand.Read(rnd[:])
	file := filepath.Join(cfg.WorkDir, "probe-"+hex.EncodeToString(rnd[:])+".json")
	if err := os.WriteFile(file, conf, 0o600); err != nil {
		return err
	}
	defer os.Remove(file)

	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(pctx, cfg.Bin, "run", "-c", file)
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+cfg.AssetDir)
	procattr.Set(cmd)
	var out limitedBuf
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return err
	}
	procattr.Track(cmd)
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	defer func() { cancel(); <-exited }()

	idx := map[string]int{}
	var testable []*node.Node
	for i, n := range nodes {
		idx[n.ID] = i
		if errs[n.ID] == nil {
			testable = append(testable, n)
		}
	}
	for id, e := range errs {
		on(id, Result{Err: e.Error()})
	}
	if len(testable) == 0 {
		return nil
	}
	if err := waitPort(ports[idx[testable[len(testable)-1].ID]], 8*time.Second, exited); err != nil {
		return fmt.Errorf("测速进程启动失败: %v %s", err, out.String())
	}
	parallel(testable, workers, func(n *node.Node) Result {
		if ctx.Err() != nil {
			return Result{Err: "已取消"}
		}
		return test(n, "127.0.0.1:"+strconv.Itoa(ports[idx[n.ID]]))
	}, on)
	return nil
}

// udpDNS relays a DNS query for www.google.com through the proxy and
// returns the round-trip time of the datagram.
func udpDNS(ctx context.Context, proxy, target string, timeout time.Duration) Result {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	q := dnsQuery("www.google.com")
	reply, rtt, err := socks.UDPExchange(c, proxy, target, q)
	if err != nil {
		return Result{Err: shortErr(err)}
	}
	if !dnsReplyOK(q, reply) {
		return Result{Err: "DNS 应答无效"}
	}
	return Result{Ms: int(rtt.Milliseconds()) + 1}
}

// speed downloads from u through the proxy for at most window and returns
// the average throughput.
func speed(ctx context.Context, proxy, u string, window time.Duration) Result {
	c, cancel := context.WithTimeout(ctx, window+12*time.Second)
	defer cancel()
	cl := socks.HTTPClient(proxy, 0)
	req, err := http.NewRequestWithContext(c, http.MethodGet, u, nil)
	if err != nil {
		return Result{Err: err.Error()}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 stargate-speedtest")
	resp, err := cl.Do(req)
	if err != nil {
		return Result{Err: shortErr(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Result{Err: "HTTP " + strconv.Itoa(resp.StatusCode)}
	}
	start := time.Now()
	deadline := start.Add(window)
	buf := make([]byte, 64<<10)
	var total int64
	for time.Now().Before(deadline) {
		n, err := resp.Body.Read(buf)
		total += int64(n)
		if err != nil {
			if err != io.EOF && total == 0 {
				return Result{Err: shortErr(err)}
			}
			break
		}
	}
	el := time.Since(start)
	if total == 0 {
		return Result{Err: "没有收到数据"}
	}
	if el < time.Millisecond {
		el = time.Millisecond
	}
	return Result{Bps: int64(float64(total) / el.Seconds())}
}

func get(ctx context.Context, proxy, url string, timeout time.Duration) Result {
	cl := socks.HTTPClient(proxy, timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Result{Err: err.Error()}
	}
	start := time.Now()
	resp, err := cl.Do(req)
	if err != nil {
		return Result{Err: shortErr(err)}
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		return Result{Err: "HTTP " + strconv.Itoa(resp.StatusCode)}
	}
	return Result{Ms: int(time.Since(start).Milliseconds()) + 1}
}

// Through fetches url through an existing SOCKS proxy (e.g. the helper inbound).
func Through(ctx context.Context, proxy, url string, timeout time.Duration) Result {
	return get(ctx, proxy, url, timeout)
}

// Direct fetches url without any proxy.
func Direct(ctx context.Context, url string, timeout time.Duration) Result {
	cl := socks.DirectClient(timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Result{Err: err.Error()}
	}
	start := time.Now()
	resp, err := cl.Do(req)
	if err != nil {
		return Result{Err: shortErr(err)}
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	return Result{Ms: int(time.Since(start).Milliseconds()) + 1}
}

func freePorts(n int) ([]int, error) {
	var ls []net.Listener
	defer func() {
		for _, l := range ls {
			l.Close()
		}
	}()
	ports := make([]int, n)
	for i := range ports {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		ls = append(ls, l)
		ports[i] = l.Addr().(*net.TCPAddr).Port
	}
	return ports, nil
}

func waitPort(port int, timeout time.Duration, exited <-chan struct{}) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return errors.New("xray 已退出")
		default:
		}
		if c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 200*time.Millisecond); err == nil {
			c.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("等待端口超时")
}

func shortErr(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "超时"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection reset"):
		return "连接被重置"
	case strings.Contains(msg, "connection refused"):
		return "连接被拒绝"
	case errors.Is(err, io.EOF) || strings.HasSuffix(msg, "EOF"):
		return "连接被关闭"
	case strings.Contains(msg, "no such host"):
		return "域名解析失败"
	case strings.Contains(msg, "network is unreachable"), strings.Contains(msg, "no route to host"):
		return "网络不可达"
	case strings.Contains(msg, "certificate"):
		return "证书校验失败"
	}
	if len(msg) > 80 {
		msg = msg[:80]
	}
	return msg
}

type limitedBuf struct {
	mu sync.Mutex
	b  []byte
}

func (l *limitedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.b) < 4096 {
		l.b = append(l.b, p...)
	}
	return len(p), nil
}

func (l *limitedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.b)
}
