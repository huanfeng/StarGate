package node

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Protocols lists the protocols StarGate can compile, in UI order.
var Protocols = []string{"vless", "vmess", "trojan", "ss", "hysteria2", "socks", "http"}

// Transports and Securities accepted in Params["type"] / Params["security"].
var (
	Transports = []string{"tcp", "ws", "grpc", "httpupgrade", "xhttp"}
	Securities = []string{"none", "tls", "reality"}
)

// SSMethods are the shadowsocks ciphers supported by Xray.
var SSMethods = []string{"aes-128-gcm", "aes-256-gcm", "chacha20-poly1305", "chacha20-ietf-poly1305",
	"xchacha20-poly1305", "xchacha20-ietf-poly1305", "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm",
	"2022-blake3-chacha20-poly1305", "none", "plain"}

// parseHysteria2 handles hysteria2://auth@host:port/?sni=&obfs=salamander&obfs-password=&pinSHA256=&insecure=1#name
func parseHysteria2(link string) (*Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		port = 443
	}
	q := u.Query()
	auth := u.User.String() // "user:pass" form is also used by some panels
	if a, err := url.PathUnescape(auth); err == nil {
		auth = a
	}
	if q.Get("auth") != "" {
		auth = q.Get("auth")
	}
	p := map[string]string{"password": auth, "security": "tls", "type": "hysteria"}
	copyQ := map[string]string{"sni": "sni", "peer": "sni", "alpn": "alpn", "insecure": "allowInsecure",
		"obfs": "obfs", "obfs-password": "obfsPassword", "pinSHA256": "pcs", "pcs": "pcs", "up": "up", "down": "down"}
	for from, to := range copyQ {
		if v := q.Get(from); v != "" {
			p[to] = v
		}
	}
	if p["obfs"] != "" && p["obfs"] != "salamander" {
		return nil, fmt.Errorf("%w: hysteria2 obfs %q", ErrUnsupported, p["obfs"])
	}
	if p["pcs"] != "" {
		p["pcs"] = normalizeFingerprint(p["pcs"])
	}
	return &Node{Name: u.Fragment, Protocol: "hysteria2", Address: u.Hostname(), Port: port, Params: p}, nil
}

// parseSocksHTTP handles socks://base64(user:pass)@host:port, socks5://user:pass@host:port, http(s)://user:pass@host:port.
func parseSocksHTTP(link, proto string) (*Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	port, _ := strconv.Atoi(u.Port())
	p := map[string]string{"type": "tcp"}
	if u.User != nil {
		user := u.User.Username()
		pass, hasPass := u.User.Password()
		if !hasPass { // v2rayN style: base64(user:pass)
			if dec, err := b64(user); err == nil && strings.Contains(string(dec), ":") {
				user, pass, _ = strings.Cut(string(dec), ":")
			}
		}
		p["user"], p["password"] = user, pass
	}
	if strings.EqualFold(u.Scheme, "https") {
		p["security"] = "tls"
		p["sni"] = u.Hostname()
	}
	return &Node{Name: u.Fragment, Protocol: proto, Address: u.Hostname(), Port: port, Params: p}, nil
}

// normalizeFingerprint turns "AB:CD:.." / base64 / hex into lowercase hex.
func normalizeFingerprint(s string) string {
	s = strings.TrimSpace(s)
	h := strings.ToLower(strings.ReplaceAll(s, ":", ""))
	if regexp.MustCompile(`^[0-9a-f]{64}(,[0-9a-f]{64})*$`).MatchString(h) {
		return h
	}
	if b, err := b64(s); err == nil && len(b) == 32 {
		return fmt.Sprintf("%x", b)
	}
	return h
}

// NormalizeFingerprint is exported for the API (manual entry).
func NormalizeFingerprint(s string) string { return normalizeFingerprint(s) }

// Validate checks a manually created/edited node.
func (n *Node) Validate() error {
	if n.Address == "" || strings.ContainsAny(n.Address, " /?#@") {
		return errors.New("服务器地址无效")
	}
	if n.Port <= 0 || n.Port > 65535 {
		return errors.New("端口应在 1-65535")
	}
	p := n.Params
	if p == nil {
		return errors.New("缺少参数")
	}
	switch n.Protocol {
	case "vless", "vmess":
		if p["id"] == "" {
			return errors.New("请填写 UUID")
		}
	case "trojan", "hysteria2":
		if p["password"] == "" {
			return errors.New("请填写密码")
		}
	case "ss":
		if p["password"] == "" && p["method"] != "none" && p["method"] != "plain" {
			return errors.New("请填写密码")
		}
		ok := false
		for _, m := range SSMethods {
			ok = ok || m == p["method"]
		}
		if !ok {
			return fmt.Errorf("不支持的加密方式 %q", p["method"])
		}
	case "socks", "http":
	default:
		return fmt.Errorf("不支持的协议 %q", n.Protocol)
	}
	if n.Protocol != "hysteria2" {
		t := p["type"]
		if t == "" {
			t = "tcp"
		}
		if t == "splithttp" {
			t = "xhttp"
		}
		if !contains(Transports, t) {
			return fmt.Errorf("不支持的传输方式 %q", t)
		}
	}
	if s := p["security"]; s != "" && !contains(Securities, s) {
		return fmt.Errorf("不支持的安全类型 %q", s)
	}
	if p["security"] == "reality" && p["pbk"] == "" {
		return errors.New("REALITY 需要公钥(pbk)")
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Link renders a standard share link for the node.
func (n *Node) Link() string {
	p := n.Params
	host := net.JoinHostPort(n.Address, strconv.Itoa(n.Port))
	frag := ""
	if n.Name != "" {
		frag = "#" + url.PathEscape(n.Name)
	}
	query := func(skip ...string) string {
		q := url.Values{}
		keys := make([]string, 0, len(p))
		for k := range p {
			keys = append(keys, k)
		}
		sort.Strings(keys)
	next:
		for _, k := range keys {
			if p[k] == "" {
				continue
			}
			for _, s := range skip {
				if k == s {
					continue next
				}
			}
			q.Set(k, p[k])
		}
		if len(q) == 0 {
			return ""
		}
		return "?" + q.Encode()
	}
	switch n.Protocol {
	case "vless":
		return "vless://" + url.PathEscape(p["id"]) + "@" + host + query("id") + frag
	case "trojan":
		return "trojan://" + url.PathEscape(p["password"]) + "@" + host + query("password") + frag
	case "vmess":
		v := map[string]string{"v": "2", "ps": n.Name, "add": n.Address, "port": strconv.Itoa(n.Port), "id": p["id"],
			"aid": orZero(p["aid"]), "scy": p["scy"], "net": p["type"], "type": p["headerType"], "host": p["host"],
			"path": p["path"], "tls": p["security"], "sni": p["sni"], "alpn": p["alpn"], "fp": p["fp"]}
		if p["type"] == "grpc" {
			v["path"] = p["serviceName"]
		}
		if v["tls"] == "none" {
			v["tls"] = ""
		}
		b, _ := json.Marshal(v)
		return "vmess://" + base64.StdEncoding.EncodeToString(b)
	case "ss":
		cred := base64.RawURLEncoding.EncodeToString([]byte(p["method"] + ":" + p["password"]))
		return "ss://" + cred + "@" + host + frag
	case "hysteria2":
		q := url.Values{}
		for from, to := range map[string]string{"sni": "sni", "alpn": "alpn", "obfs": "obfs", "obfsPassword": "obfs-password", "pcs": "pinSHA256"} {
			if p[from] != "" {
				q.Set(to, p[from])
			}
		}
		qs := ""
		if len(q) > 0 {
			qs = "?" + q.Encode()
		}
		return "hysteria2://" + url.PathEscape(p["password"]) + "@" + host + "/" + qs + frag
	case "socks", "http":
		scheme := n.Protocol
		if n.Protocol == "http" && p["security"] == "tls" {
			scheme = "https"
		}
		cred := ""
		if p["user"] != "" || p["password"] != "" {
			cred = url.UserPassword(p["user"], p["password"]).String() + "@"
		}
		return scheme + "://" + cred + host + frag
	}
	return ""
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// NeedsPin reports nodes that asked to skip certificate verification but
// carry no pinned fingerprint: current Xray removed allowInsecure, so such a
// node only works if the server certificate is publicly valid.
func (n *Node) NeedsPin() bool {
	v := n.Params["allowInsecure"]
	return (v == "1" || v == "true") && n.Params["pcs"] == "" && n.Params["security"] == "tls"
}
