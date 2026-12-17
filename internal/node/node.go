// Package node defines the proxy node model and share-link parsing.
package node

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Node is one proxy server. Params holds protocol/transport/security fields in
// a flat, share-link-like vocabulary (see compile/xray for the mapping).
type Node struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Protocol       string            `json:"protocol"` // vless|vmess|trojan|ss|hysteria2|socks|http
	Address        string            `json:"address"`
	Port           int               `json:"port"`
	Params         map[string]string `json:"params"`
	SubscriptionID string            `json:"subscription_id,omitempty"`
	Stale          bool              `json:"stale,omitempty"`
	// Deprecated: kept to read old state files; migrated into Tests["tcp"].
	LatencyMs  int    `json:"latency_ms,omitempty"`
	LatencyErr string `json:"latency_error,omitempty"`
	// Tests holds the last result of each test kind (tcp|icmp|real|udp|speed).
	Tests map[string]TestResult `json:"tests,omitempty"`
}

// TestResult is the outcome of one node test. Value is milliseconds for
// latency tests and bytes/second for the speed test; Err is set on failure.
type TestResult struct {
	Value int64  `json:"value,omitempty"`
	Err   string `json:"error,omitempty"`
	At    int64  `json:"at,omitempty"` // unix seconds
}

// SetTest records a test result.
func (n *Node) SetTest(kind string, r TestResult) {
	if n.Tests == nil {
		n.Tests = map[string]TestResult{}
	}
	n.Tests[kind] = r
}

// MigrateLatency moves the legacy latency fields into Tests.
func (n *Node) MigrateLatency() {
	if n.LatencyMs != 0 || n.LatencyErr != "" {
		if _, ok := n.Tests["tcp"]; !ok {
			r := TestResult{Value: int64(n.LatencyMs), Err: n.LatencyErr}
			if r.Value < 0 {
				r.Value = 0
			}
			n.SetTest("tcp", r)
		}
		n.LatencyMs, n.LatencyErr = 0, ""
	}
}

// StableKey identifies a node across subscription refreshes.
func (n *Node) StableKey() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%d|%s|%s|%s|%s|%s", n.Protocol, strings.ToLower(n.Address), n.Port,
		n.Params["id"], n.Params["password"], n.Params["type"], n.Params["path"], n.Params["sni"])
	return hex.EncodeToString(h.Sum(nil))[:16]
}

var ErrUnsupported = errors.New("unsupported link")

// ParseLink parses a vless/vmess/trojan/ss/hysteria2/socks/http share link.
func ParseLink(link string) (*Node, error) {
	link = strings.TrimSpace(link)
	i := strings.Index(link, "://")
	if i < 0 {
		return nil, ErrUnsupported
	}
	var (
		n   *Node
		err error
	)
	switch strings.ToLower(link[:i]) {
	case "vless":
		n, err = parseURLStyle(link, "vless")
	case "trojan":
		n, err = parseURLStyle(link, "trojan")
	case "vmess":
		n, err = parseVmess(link[i+3:])
	case "ss":
		n, err = parseSS(link)
	case "hysteria2", "hy2":
		n, err = parseHysteria2(link)
	case "socks", "socks5":
		n, err = parseSocksHTTP(link, "socks")
	case "http", "https":
		n, err = parseSocksHTTP(link, "http")
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, link[:i])
	}
	if err != nil {
		return nil, err
	}
	if n.Address == "" || n.Port <= 0 || n.Port > 65535 {
		return nil, errors.New("invalid address or port")
	}
	if n.Name == "" {
		n.Name = net.JoinHostPort(n.Address, strconv.Itoa(n.Port))
	}
	n.ID = n.StableKey()
	return n, nil
}

func parseURLStyle(link, proto string) (*Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	port, _ := strconv.Atoi(u.Port())
	p := map[string]string{}
	for k, v := range u.Query() {
		if len(v) > 0 {
			p[k] = v[0]
		}
	}
	secret := u.User.Username()
	if proto == "vless" {
		p["id"] = secret
		if p["encryption"] == "" {
			p["encryption"] = "none"
		}
	} else {
		pw, _ := url.PathUnescape(secret)
		p["password"] = pw
		if p["security"] == "" {
			p["security"] = "tls"
		}
	}
	if p["type"] == "" {
		p["type"] = "tcp"
	}
	return &Node{Name: u.Fragment, Protocol: proto, Address: u.Hostname(), Port: port, Params: p}, nil
}

func parseVmess(body string) (*Node, error) {
	raw, err := b64(body)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	str := func(k string) string {
		switch v := m[k].(type) {
		case string:
			return v
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
		return ""
	}
	port, _ := strconv.Atoi(str("port"))
	p := map[string]string{"id": str("id"), "aid": str("aid"), "scy": str("scy"), "type": str("net"),
		"path": str("path"), "host": str("host"), "sni": str("sni"), "alpn": str("alpn"), "fp": str("fp"),
		"headerType": str("type")}
	if p["type"] == "" {
		p["type"] = "tcp"
	}
	if str("tls") == "tls" {
		p["security"] = "tls"
	}
	if p["scy"] == "" {
		p["scy"] = "auto"
	}
	if p["type"] == "grpc" {
		p["serviceName"] = p["path"]
	}
	return &Node{Name: str("ps"), Protocol: "vmess", Address: str("add"), Port: port, Params: p}, nil
}

func parseSS(link string) (*Node, error) {
	rest := link[len("ss://"):]
	name := ""
	if i := strings.Index(rest, "#"); i >= 0 {
		name, _ = url.PathUnescape(rest[i+1:])
		rest = rest[:i]
	}
	query := ""
	if i := strings.Index(rest, "?"); i >= 0 {
		query = rest[i+1:]
		rest = rest[:i]
	}
	rest = strings.TrimSuffix(rest, "/")
	var method, pass, host string
	if at := strings.LastIndex(rest, "@"); at >= 0 { // SIP002
		cred := rest[:at]
		host = rest[at+1:]
		if dec, err := b64(cred); err == nil && strings.Contains(string(dec), ":") {
			cred = string(dec)
		} else if u, err := url.PathUnescape(cred); err == nil {
			cred = u
		}
		method, pass, _ = strings.Cut(cred, ":")
	} else { // legacy: base64(method:pass@host:port)
		dec, err := b64(rest)
		if err != nil {
			return nil, err
		}
		s := string(dec)
		at := strings.LastIndex(s, "@")
		if at < 0 {
			return nil, errors.New("bad ss link")
		}
		method, pass, _ = strings.Cut(s[:at], ":")
		host = s[at+1:]
	}
	h, ps, err := net.SplitHostPort(host)
	if err != nil {
		return nil, err
	}
	port, _ := strconv.Atoi(ps)
	if q, _ := url.ParseQuery(query); q.Get("plugin") != "" {
		return nil, fmt.Errorf("%w: ss plugin", ErrUnsupported)
	}
	return &Node{Name: name, Protocol: "ss", Address: h, Port: port,
		Params: map[string]string{"method": method, "password": pass, "type": "tcp"}}, nil
}

func b64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}

// DecodeBase64 is exported for subscription parsing.
func DecodeBase64(s string) ([]byte, error) { return b64(s) }
