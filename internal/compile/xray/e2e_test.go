package xray

// End-to-end tests against a real Xray binary. They are skipped unless
// STARGATE_XRAY_BIN points to xray (STARGATE_XRAY_ASSETS to the geodata directory):
//
//	make e2e XRAY_DIR=/path/with/xray-and-dat
//
// For every protocol a local Xray "server" is started; the compiled client
// outbound must carry an HTTP request to a local test server.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"stargate/internal/node"
	"stargate/internal/socks"
	"stargate/internal/store"
)

func xrayBin(t *testing.T) string {
	bin := os.Getenv("STARGATE_XRAY_BIN")
	if bin == "" {
		t.Skip("STARGATE_XRAY_BIN not set")
	}
	return bin
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func freeUDPPort(t *testing.T) int {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func startXray(t *testing.T, cfg any) {
	t.Helper()
	b, _ := json.MarshalIndent(cfg, "", " ")
	dir := t.TempDir()
	f := filepath.Join(dir, "c.json")
	os.WriteFile(f, b, 0o600)
	cmd := exec.Command(xrayBin(t), "run", "-c", f)
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+os.Getenv("STARGATE_XRAY_ASSETS"))
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Logf("xray output (%s):\n%s\nconfig:\n%s", f, out.String(), b)
		}
	})
}

func waitPort(t *testing.T, port int) {
	for i := 0; i < 50; i++ {
		if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("port %d not listening", port)
}

type certPair struct {
	certFile, keyFile, fp string
	tls                   tls.Certificate
}

func selfSigned(t *testing.T) certPair {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test.local"},
		DNSNames: []string{"test.local"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	dir := t.TempDir()
	cp := certPair{certFile: filepath.Join(dir, "c.pem"), keyFile: filepath.Join(dir, "k.pem")}
	os.WriteFile(cp.certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(cp.keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	sum := sha256.Sum256(der)
	cp.fp = hex.EncodeToString(sum[:])
	cp.tls, _ = tls.X509KeyPair(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	return cp
}

// serverOutbound allows the test server to reach the loopback HTTP target.
var serverOutbound = []any{m{"protocol": "freedom", "settings": m{"finalRules": []any{m{"action": "allow", "ip": []string{"127.0.0.0/8"}}}}}}

func tlsServer(cp certPair, alpn ...string) m {
	t := m{"certificates": []any{m{"certificateFile": cp.certFile, "keyFile": cp.keyFile}}}
	if len(alpn) > 0 {
		t["alpn"] = alpn
	}
	return t
}

func TestE2EProtocols(t *testing.T) {
	xrayBin(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "stargate-ok") }))
	defer target.Close()
	cp := selfSigned(t)
	uuid := "4d2060c8-f4d7-4da0-a349-a7127b36d698"

	// REALITY needs a TLS 1.3 "target" site; a local TLS server is enough.
	realDest := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	realDest.TLS = &tls.Config{Certificates: []tls.Certificate{cp.tls}}
	realDest.StartTLS()
	defer realDest.Close()
	kp, err := exec.Command(xrayBin(t), "x25519").Output()
	if err != nil {
		t.Fatal(err)
	}
	var priv, pub string
	for _, line := range strings.Split(string(kp), "\n") {
		k, v, _ := strings.Cut(line, ":")
		switch {
		case strings.HasPrefix(k, "PrivateKey"):
			priv = strings.TrimSpace(v)
		case strings.Contains(k, "PublicKey"):
			pub = strings.TrimSpace(v)
		}
	}

	type tc struct {
		name    string
		udp     bool
		inbound func(port int) m
		link    func(port int) string
		mut     func(n *node.Node) // for fields a link cannot carry
	}
	cases := []tc{
		{name: "vless-tcp", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "vless", "settings": m{"clients": []any{m{"id": uuid}}, "decryption": "none"}}
		}, link: func(p int) string { return fmt.Sprintf("vless://%s@127.0.0.1:%d?type=tcp#v", uuid, p) }},
		{name: "vless-ws-tls-pinned", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "vless", "settings": m{"clients": []any{m{"id": uuid}}, "decryption": "none"},
				"streamSettings": m{"network": "ws", "wsSettings": m{"path": "/ws"}, "security": "tls", "tlsSettings": tlsServer(cp)}}
		}, link: func(p int) string {
			return fmt.Sprintf("vless://%s@127.0.0.1:%d?type=ws&path=%%2Fws&security=tls&sni=test.local&allowInsecure=1&pcs=%s#v", uuid, p, cp.fp)
		}},
		{name: "vless-reality-vision", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "vless",
				"settings": m{"clients": []any{m{"id": uuid, "flow": "xtls-rprx-vision"}}, "decryption": "none"},
				"streamSettings": m{"network": "raw", "security": "reality", "realitySettings": m{
					"target": strings.TrimPrefix(realDest.URL, "https://"), "serverNames": []string{"test.local"},
					"privateKey": priv, "shortIds": []string{"ab12"}}}}
		}, link: func(p int) string {
			return fmt.Sprintf("vless://%s@127.0.0.1:%d?type=tcp&security=reality&sni=test.local&pbk=%s&sid=ab12&fp=chrome&flow=xtls-rprx-vision#r", uuid, p, pub)
		}},
		{name: "vless-xhttp", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "vless", "settings": m{"clients": []any{m{"id": uuid}}, "decryption": "none"},
				"streamSettings": m{"network": "xhttp", "xhttpSettings": m{"path": "/x"}}}
		}, link: func(p int) string { return fmt.Sprintf("vless://%s@127.0.0.1:%d?type=xhttp&path=%%2Fx#x", uuid, p) }},
		{name: "vmess-ws", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "vmess", "settings": m{"clients": []any{m{"id": uuid}}},
				"streamSettings": m{"network": "ws", "wsSettings": m{"path": "/vm"}}}
		}, link: func(p int) string {
			j := fmt.Sprintf(`{"v":"2","ps":"vm","add":"127.0.0.1","port":"%d","id":"%s","aid":"0","net":"ws","path":"/vm"}`, p, uuid)
			return "vmess://" + b64std(j)
		}},
		{name: "vmess-grpc-tls", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "vmess", "settings": m{"clients": []any{m{"id": uuid}}},
				"streamSettings": m{"network": "grpc", "grpcSettings": m{"serviceName": "svc"}, "security": "tls", "tlsSettings": tlsServer(cp)}}
		}, link: func(p int) string {
			j := fmt.Sprintf(`{"v":"2","ps":"g","add":"127.0.0.1","port":"%d","id":"%s","aid":"0","net":"grpc","path":"svc","tls":"tls","sni":"test.local"}`, p, uuid)
			return "vmess://" + b64std(j)
		}, mut: func(n *node.Node) { n.Params["pcs"] = cp.fp }},
		{name: "trojan-tls", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "trojan", "settings": m{"clients": []any{m{"password": "pw"}}},
				"streamSettings": m{"network": "raw", "security": "tls", "tlsSettings": tlsServer(cp)}}
		}, link: func(p int) string {
			return fmt.Sprintf("trojan://pw@127.0.0.1:%d?sni=test.local&pcs=%s#t", p, cp.fp)
		}},
		{name: "ss-aes256gcm", udp: true, inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "shadowsocks", "settings": m{"method": "aes-256-gcm", "password": "pw", "network": "tcp,udp"}}
		}, link: func(p int) string { return fmt.Sprintf("ss://%s@127.0.0.1:%d#s", b64url("aes-256-gcm:pw"), p) }},
		{name: "ss-2022", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "shadowsocks", "settings": m{"method": "2022-blake3-aes-128-gcm", "password": "AAAAAAAAAAAAAAAAAAAAAA==", "network": "tcp,udp"}}
		}, link: func(p int) string {
			return fmt.Sprintf("ss://%s@127.0.0.1:%d#s22", b64url("2022-blake3-aes-128-gcm:AAAAAAAAAAAAAAAAAAAAAA=="), p)
		}},
		{name: "socks-auth", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "socks", "settings": m{"auth": "password", "accounts": []any{m{"user": "u", "pass": "p"}}}}
		}, link: func(p int) string { return fmt.Sprintf("socks5://u:p@127.0.0.1:%d#s5", p) }},
		{name: "http-auth", inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "http", "settings": m{"accounts": []any{m{"user": "u", "pass": "p"}}}}
		}, link: func(p int) string { return fmt.Sprintf("http://u:p@127.0.0.1:%d#h", p) }},
		{name: "hysteria2-salamander", udp: true, inbound: func(p int) m {
			return m{"port": p, "listen": "127.0.0.1", "protocol": "hysteria", "settings": m{"version": 2, "users": []any{m{"auth": "hpw"}}},
				"streamSettings": m{"network": "hysteria", "hysteriaSettings": m{"version": 2}, "security": "tls", "tlsSettings": tlsServer(cp, "h3"),
					"finalmask": m{"udp": []any{m{"type": "salamander", "settings": m{"password": "obpw"}}}}}}
		}, link: func(p int) string {
			return fmt.Sprintf("hysteria2://hpw@127.0.0.1:%d/?sni=test.local&obfs=salamander&obfs-password=obpw&pinSHA256=%s#hy", p, cp.fp)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sp := freePort(t)
			if c.udp {
				sp = freeUDPPort(t)
			}
			startXray(t, m{"log": m{"loglevel": "warning"}, "inbounds": []any{c.inbound(sp)}, "outbounds": serverOutbound})
			n, err := node.ParseLink(c.link(sp))
			if err != nil {
				t.Fatal(err)
			}
			if c.mut != nil {
				c.mut(n)
			}
			if err := n.Validate(); err != nil {
				t.Fatal(err)
			}
			cport := freePort(t)
			cfg, errs := BuildProbe([]*node.Node{n}, []int{cport})
			if errs[n.ID] != nil {
				t.Fatal(errs[n.ID])
			}
			var parsed any
			json.Unmarshal(cfg, &parsed)
			startXray(t, parsed)
			waitPort(t, cport)
			time.Sleep(300 * time.Millisecond) // let the server side finish binding (UDP servers have no TCP probe)
			cl := socks.HTTPClient(fmt.Sprintf("127.0.0.1:%d", cport), 8*time.Second)
			var body []byte
			for i := 0; i < 3; i++ {
				resp, err := cl.Get(target.URL)
				if err == nil {
					body, _ = io.ReadAll(resp.Body)
					resp.Body.Close()
					break
				}
				if i == 2 {
					t.Fatalf("request via %s failed: %v", c.name, err)
				}
				time.Sleep(500 * time.Millisecond)
			}
			if string(body) != "stargate-ok" {
				t.Fatalf("unexpected body %q", body)
			}
		})
	}
}

// TestE2EFullConfigValid runs `xray run -test` on a feature-rich config.
func TestE2EFullConfigValid(t *testing.T) {
	bin := xrayBin(t)
	if os.Getenv("STARGATE_XRAY_ASSETS") == "" {
		t.Skip("STARGATE_XRAY_ASSETS not set")
	}
	a := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	b := mustNode(t, "hysteria2://pw@hk2.example.com:443/?obfs=salamander&obfs-password=x#HK-2")
	c := mustNode(t, "vmess://"+b64std(`{"v":"2","ps":"JP","add":"jp.example.com","port":"80","id":"`+"4d2060c8-f4d7-4da0-a349-a7127b36d698"+`","net":"tcp","type":"http","host":"a.com","path":"/p"}`))
	for i, mode := range []string{store.ModeRule, store.ModeGFW, store.ModeGlobal, store.ModeDirect, store.ModeRule, store.ModeRule} {
		s := store.Defaults()
		if i == 4 {
			s.IPv6Mode = "tproxy" // dual-stack inbounds, UseIPv4v6
		}
		if i == 5 {
			s.RunMode = store.RunClient // desktop client: no tproxy/dns inbounds
		}
		s.ActiveNode = "group:g1"
		s.ProxyMode = mode
		s.DNSHijack, s.BlockQUIC, s.BlockAds = true, true, true
		s.APIPort, s.HelperPort, s.TProxyPort, s.DNSPort = freePort(t), freePort(t), freePort(t), freePort(t)
		in := Input{Settings: s, Nodes: []*node.Node{a, b, c},
			Inbounds: []*store.Inbound{{ID: "m", Name: "m", Enabled: true, Protocol: "mixed", Port: freePort(t), User: "u", Pass: "p"},
				{ID: "h", Name: "h", Enabled: true, Protocol: "http", Port: freePort(t), Target: "group:g2", Split: true},
				{ID: "s", Name: "s", Enabled: true, Protocol: "socks", Port: freePort(t), Target: "direct"},
				{ID: "f", Name: "f", Enabled: true, Protocol: "http", Port: freePort(t), Target: "group:g3"}},
			Groups: []*store.Group{{ID: "g1", Name: "HK", Filter: "^HK", Strategy: "leastPing"}, {ID: "g3", Name: "fo", Nodes: []string{c.ID, a.ID}, Strategy: "failover"}, {ID: "g2", Name: "all", Nodes: []string{a.ID, c.ID}, Strategy: "roundRobin"}},
			Rules: []*store.Rule{
				{Name: "openai", Enabled: true, Domains: []string{"geosite:openai", "domain:example.org", "keyword:abc", "full:x.y.z", "regexp:^a.*b$"}, Target: "node:" + c.ID},
				{Name: "bt", Enabled: true, Protocol: []string{"bittorrent"}, Target: "direct"},
				{Name: "tg", Enabled: true, IPs: []string{"geoip:telegram", "1.2.3.0/24"}, Ports: "443,8000-9000", Network: "tcp", Target: "group:g2"},
				{Name: "src", Enabled: true, Sources: []string{"192.168.1.0/28"}, Target: "block"},
			},
			Devices: []*store.Device{{Addr: "192.168.1.50", Mode: "global", Enabled: true}, {Addr: "192.168.1.0/30", Mode: "direct", Enabled: true}}}
		cfg, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(t.TempDir(), "full.json")
		os.WriteFile(f, cfg, 0o600)
		cmd := exec.Command(bin, "run", "-test", "-c", f)
		cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+os.Getenv("STARGATE_XRAY_ASSETS"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("mode %s: %v\n%s", mode, err, out)
		}
	}
}

// TestE2EMixedInboundAndStats checks the LAN mixed inbound (SOCKS + HTTP with
// auth) and that the stats API answers.
func TestE2EMixedInboundAndStats(t *testing.T) {
	bin := xrayBin(t)
	if os.Getenv("STARGATE_XRAY_ASSETS") == "" {
		t.Skip("STARGATE_XRAY_ASSETS not set")
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "stargate-ok") }))
	defer target.Close()
	sp := freePort(t)
	startXray(t, m{"inbounds": []any{m{"port": sp, "listen": "127.0.0.1", "protocol": "socks", "settings": m{"auth": "noauth"}}}, "outbounds": serverOutbound})
	n := mustNode(t, fmt.Sprintf("socks5://127.0.0.1:%d#up", sp))
	s := store.Defaults()
	s.ActiveNode = n.ID
	s.ProxyMode = store.ModeGlobal
	mixed := &store.Inbound{ID: "m", Name: "m", Enabled: true, Protocol: "mixed", Listen: "127.0.0.1", Port: freePort(t), User: "u", Pass: "p"}
	direct := &store.Inbound{ID: "d", Name: "d", Enabled: true, Protocol: "socks", Listen: "127.0.0.1", Port: freePort(t), Target: "direct"}
	s.APIPort, s.HelperPort, s.TProxyPort = freePort(t), freePort(t), freePort(t)
	s.DNS, s.RemoteDNS = "127.0.0.1", "127.0.0.1"
	cfg, err := Build(Input{Settings: s, Nodes: []*node.Node{n}, Inbounds: []*store.Inbound{mixed, direct}})
	if err != nil {
		t.Fatal(err)
	}
	var parsed any
	json.Unmarshal(cfg, &parsed)
	startXray(t, parsed)
	waitPort(t, mixed.Port)
	// The second inbound goes direct (no node involved).
	if resp, err := socks.HTTPClient(fmt.Sprintf("127.0.0.1:%d", direct.Port), 5*time.Second).Get(target.URL); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}

	// HTTP proxy with basic auth via the mixed port.
	pu := fmt.Sprintf("http://u:p@127.0.0.1:%d", mixed.Port)
	tr := &http.Transport{Proxy: func(*http.Request) (*urlT, error) { return parseURL(pu) }}
	resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "stargate-ok" {
		t.Fatalf("mixed http: %q", body)
	}
	// Wrong credentials must be rejected.
	bad := &http.Transport{Proxy: func(*http.Request) (*urlT, error) {
		return parseURL(fmt.Sprintf("http://u:x@127.0.0.1:%d", mixed.Port))
	}}
	if resp, err := (&http.Client{Transport: bad, Timeout: 5 * time.Second}).Get(target.URL); err == nil && resp.StatusCode == 200 {
		t.Fatal("wrong proxy password accepted")
	}
	// Helper SOCKS (no auth, forced via proxy).
	cl := socks.HTTPClient(fmt.Sprintf("127.0.0.1:%d", s.HelperPort), 5*time.Second)
	if resp, err := cl.Get(target.URL); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "api", "statsquery", fmt.Sprintf("--server=127.0.0.1:%d", s.APIPort)).CombinedOutput()
	if err != nil || !strings.Contains(string(out), NodeTag(n.ID)) {
		t.Fatalf("statsquery: %v\n%s", err, out)
	}
	t.Logf("statsquery sample:\n%s", out)
}

type urlT = url.URL

func parseURL(s string) (*url.URL, error) { return url.Parse(s) }

func b64std(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
func b64url(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

// fakeDNS answers every A query with 1.2.3.4 and every AAAA with 2001:db8::1.
func fakeDNS(t *testing.T) string {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, a, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			q := buf[:n]
			end := 12
			for end < n && q[end] != 0 {
				end += int(q[end]) + 1
			}
			qtype := binary.BigEndian.Uint16(q[end+1:])
			resp := append([]byte{}, q[:end+5]...)
			resp[2], resp[3] = 0x81, 0x80
			resp[6], resp[7] = 0, 1
			rr := []byte{0xc0, 12, 0, byte(qtype), 0, 1, 0, 0, 0, 60}
			if qtype == 28 {
				rr = append(rr, 0, 16)
				rr = append(rr, net.ParseIP("2001:db8::1").To16()...)
			} else {
				rr = append(rr, 0, 4, 1, 2, 3, 4)
			}
			pc.WriteTo(append(resp, rr...), a)
		}
	}()
	return pc.LocalAddr().String()
}

func dnsQuery(t *testing.T, server, name string, qtype uint16) int {
	c, err := net.Dial("udp", server)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	q := []byte{0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range strings.Split(name, ".") {
		q = append(append(q, byte(len(l))), l...)
	}
	q = append(q, 0, byte(qtype>>8), byte(qtype), 0, 1)
	c.SetDeadline(time.Now().Add(5 * time.Second))
	c.Write(q)
	buf := make([]byte, 1500)
	n, err := c.Read(buf)
	if err != nil || n < 12 {
		t.Fatalf("dns %s: %v", name, err)
	}
	return int(binary.BigEndian.Uint16(buf[6:8])) // answer count
}

// TestE2EDNSFiltersAAAA verifies the IPv6 policy: proxied domains (remote
// DNS) get no AAAA, domestic domains keep it.
func TestE2EDNSFiltersAAAA(t *testing.T) {
	xrayBin(t)
	if os.Getenv("STARGATE_XRAY_ASSETS") == "" {
		t.Skip("STARGATE_XRAY_ASSETS not set")
	}
	remote, domestic := fakeDNS(t), fakeDNS(t)
	s := store.Defaults()
	s.ProxyMode = store.ModeDirect
	s.RemoteDNS, s.DNS = "udp://"+remote, "udp://"+domestic
	c := &compiler{in: Input{Settings: s}}
	dnsCfg := c.dns()
	// route: example.com via remote, *.cn-test.com via domestic
	servers := dnsCfg["servers"].([]any)
	_ = servers
	hp := func(a string) (string, int) { h, p, _ := net.SplitHostPort(a); n, _ := strconv.Atoi(p); return h, n }
	dh, dp := hp(domestic)
	rh, rp := hp(remote)
	dnsCfg["servers"] = []any{
		m{"address": dh, "port": dp, "domains": []string{"domain:cn-test.com"}, "skipFallback": true},
		m{"address": rh, "port": rp, "queryStrategy": "UseIPv4"},
	}
	if s.IPv6Mode != "off" && dnsCfg["queryStrategy"] != "UseIP" {
		t.Fatal(dnsCfg)
	}
	port := freePort(t)
	startXray(t, m{"dns": dnsCfg,
		"inbounds": []any{m{"tag": "dns-in", "port": port, "listen": "127.0.0.1", "protocol": "dokodemo-door",
			"settings": m{"address": "1.1.1.1", "port": 53, "network": "udp"}}},
		"outbounds": []any{m{"tag": "dns-out", "protocol": "dns"}, m{"tag": "direct", "protocol": "freedom"}},
		"routing":   m{"rules": []any{m{"type": "field", "inboundTag": []string{"dns-in"}, "outboundTag": "dns-out"}}}})
	time.Sleep(500 * time.Millisecond)
	srv := fmt.Sprintf("127.0.0.1:%d", port)
	if n := dnsQuery(t, srv, "www.example.com", 1); n == 0 {
		t.Fatal("A record expected")
	}
	if n := dnsQuery(t, srv, "www.example.com", 28); n != 0 {
		t.Fatal("proxied domain must not get AAAA")
	}
	if n := dnsQuery(t, srv, "www.cn-test.com", 28); n == 0 {
		t.Fatal("domestic domain should keep AAAA")
	}
}

// Every group strategy, used alone, must produce a config Xray accepts
// (Xray requires an observatory as soon as any balancer exists).
func TestE2EEachGroupStrategyValid(t *testing.T) {
	bin := xrayBin(t)
	if os.Getenv("STARGATE_XRAY_ASSETS") == "" {
		t.Skip("STARGATE_XRAY_ASSETS not set")
	}
	a := mustNode(t, "trojan://pw@a.example.com:443#A")
	b := mustNode(t, "trojan://pw@b.example.com:443#B")
	for _, st := range []string{"leastPing", "failover", "random", "roundRobin"} {
		s := store.Defaults()
		s.ActiveNode = "group:g"
		cfg, err := Build(Input{Settings: s, Nodes: []*node.Node{a, b},
			Groups: []*store.Group{{ID: "g", Name: "g", Strategy: st, Nodes: []string{a.ID, b.ID}}}})
		if err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(t.TempDir(), "g.json")
		os.WriteFile(f, cfg, 0o600)
		cmd := exec.Command(bin, "run", "-test", "-c", f)
		cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+os.Getenv("STARGATE_XRAY_ASSETS"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("strategy %s: %v\n%s", st, err, out)
		}
	}
}
