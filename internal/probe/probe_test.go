package probe

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"stargate/internal/node"
)

func TestTCP(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := l.Addr().(*net.TCPAddr).Port
	up := &node.Node{ID: "up", Address: "127.0.0.1", Port: port}
	l2, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := &node.Node{ID: "dead", Address: "127.0.0.1", Port: l2.Addr().(*net.TCPAddr).Port}
	l2.Close()
	r := TCP(context.Background(), []*node.Node{up, dead})
	if r["up"].Ms <= 0 || r["dead"].Err == "" {
		t.Fatalf("%+v", r)
	}
}

// TestE2EReal needs STARGATE_XRAY_BIN: a SOCKS server node and an unreachable node.
func TestE2EReal(t *testing.T) {
	bin := os.Getenv("STARGATE_XRAY_BIN")
	if bin == "" {
		t.Skip("STARGATE_XRAY_BIN not set")
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer target.Close()
	// A tiny SOCKS5 "server": run xray with a socks inbound and freedom allowing loopback.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	sp := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	cfg := fmt.Sprintf(`{"inbounds":[{"port":%d,"listen":"127.0.0.1","protocol":"socks","settings":{"auth":"noauth"}}],"outbounds":[{"protocol":"freedom","settings":{"finalRules":[{"action":"allow","ip":["127.0.0.0/8"]}]}}]}`, sp)
	os.WriteFile(dir+"/s.json", []byte(cfg), 0o600)
	srv := startCmd(t, bin, dir+"/s.json")
	defer srv()
	time.Sleep(500 * time.Millisecond)

	good, _ := node.ParseLink("socks5://127.0.0.1:" + strconv.Itoa(sp) + "#good")
	bad, _ := node.ParseLink("socks5://127.0.0.1:1#bad")
	unsupported := &node.Node{ID: "u", Name: "u", Protocol: "tuic", Address: "x", Port: 1, Params: map[string]string{}}
	res, err := Real(context.Background(), Config{Bin: bin, WorkDir: dir, URL: target.URL, Timeout: 3 * time.Second},
		[]*node.Node{good, bad, unsupported})
	if err != nil {
		t.Fatal(err)
	}
	if res[good.ID].Ms <= 0 || res[bad.ID].Err == "" || res["u"].Err == "" {
		t.Fatalf("%+v", res)
	}
	// the temp config must be cleaned up
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
	_ = io.Discard
}

func TestShortErr(t *testing.T) {
	cases := map[string]string{
		`Get "https://x": read tcp 1->2: read: connection reset by peer`: "连接被重置",
		"dial tcp: lookup x: no such host":                               "域名解析失败",
		"EOF":                                                            "连接被关闭",
	}
	for in, want := range cases {
		if got := shortErr(fmt.Errorf("%s", in)); got != want {
			t.Fatalf("%q -> %q", in, got)
		}
	}
}

func TestDNSAndChecksum(t *testing.T) {
	q := dnsQuery("www.google.com")
	if len(q) != 12+16+4 || q[2] != 1 {
		t.Fatalf("%x", q)
	}
	r := append([]byte{}, q...)
	r[2] |= 0x80
	if !dnsReplyOK(q, r) || dnsReplyOK(q, q) {
		t.Fatal("reply check")
	}
	m := echoRequest(1, 2)
	if checksum(m) != 0 {
		t.Fatal("checksum of a checksummed message must be 0")
	}
}

func TestDNSDirect(t *testing.T) {
	pc, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer pc.Close()
	go func() {
		buf := make([]byte, 512)
		n, a, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		buf[2] |= 0x80
		pc.WriteTo(buf[:n], a)
	}()
	if r := DNSDirect(context.Background(), pc.LocalAddr().String(), "x.com", 2*time.Second); r.Ms <= 0 {
		t.Fatalf("%+v", r)
	}
}

// TestE2EUDPAndSpeed runs the UDP and speed tests through a real Xray SOCKS node.
func TestE2EUDPAndSpeed(t *testing.T) {
	bin := os.Getenv("STARGATE_XRAY_BIN")
	if bin == "" {
		t.Skip("STARGATE_XRAY_BIN not set")
	}
	// UDP "DNS server"
	pc, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer pc.Close()
	go func() {
		buf := make([]byte, 512)
		for {
			n, a, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			buf[2] |= 0x80
			pc.WriteTo(buf[:n], a)
		}
	}()
	payload := make([]byte, 4<<20)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(payload) }))
	defer target.Close()
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	sp := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	cfg := fmt.Sprintf(`{"inbounds":[{"port":%d,"listen":"127.0.0.1","protocol":"socks","settings":{"auth":"noauth","udp":true,"ip":"127.0.0.1"}}],"outbounds":[{"protocol":"freedom","settings":{"finalRules":[{"action":"allow","ip":["127.0.0.0/8"]}]}}]}`, sp)
	os.WriteFile(dir+"/s.json", []byte(cfg), 0o600)
	srv := startCmd(t, bin, dir+"/s.json")
	defer srv()
	time.Sleep(500 * time.Millisecond)
	good, _ := node.ParseLink("socks5://127.0.0.1:" + strconv.Itoa(sp) + "#good")
	bad, _ := node.ParseLink("socks5://127.0.0.1:1#bad")
	c := Config{Bin: bin, WorkDir: dir, Timeout: 3 * time.Second, UDPTarget: pc.LocalAddr().String(),
		SpeedURL: target.URL, SpeedTime: 2 * time.Second}
	var got map[string]Result
	var err error
	got = collect(func(on func(string, Result)) {
		err = Run(context.Background(), KindUDP, c, []*node.Node{good, bad}, on)
	})
	if err != nil || got[good.ID].Ms <= 0 || got[bad.ID].Err == "" {
		t.Fatalf("udp: %+v %v", got, err)
	}
	got = collect(func(on func(string, Result)) {
		err = Run(context.Background(), KindSpeed, c, []*node.Node{good, bad}, on)
	})
	if err != nil || got[good.ID].Bps <= 0 || got[bad.ID].Err == "" {
		t.Fatalf("speed: %+v %v", got, err)
	}
	t.Logf("udp %dms, speed %d B/s", got[good.ID].Ms, got[good.ID].Bps)
}

func TestPingLoopback(t *testing.T) {
	r := Ping(context.Background(), "127.0.0.1", 2, time.Second)
	if r.Err != "" && !strings.Contains(r.Err, "无法发送") {
		t.Fatalf("%+v", r)
	}
	t.Logf("%+v", r)
}
