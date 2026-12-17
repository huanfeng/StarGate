package node

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseVless(t *testing.T) {
	n, err := ParseLink("vless://11111111-2222-3333-4444-555555555555@example.com:443?type=ws&security=tls&sni=example.com&path=%2Fws&host=example.com#HK-1")
	if err != nil {
		t.Fatal(err)
	}
	if n.Protocol != "vless" || n.Address != "example.com" || n.Port != 443 || n.Name != "HK-1" ||
		n.Params["type"] != "ws" || n.Params["path"] != "/ws" || n.Params["id"] == "" {
		t.Fatalf("%+v", n)
	}
}

func TestParseVmess(t *testing.T) {
	j := `{"v":"2","ps":"JP","add":"jp.example.com","port":"8443","id":"abc","aid":"0","net":"grpc","path":"svc","tls":"tls","sni":"jp.example.com"}`
	n, err := ParseLink("vmess://" + base64.StdEncoding.EncodeToString([]byte(j)))
	if err != nil {
		t.Fatal(err)
	}
	if n.Port != 8443 || n.Params["type"] != "grpc" || n.Params["serviceName"] != "svc" || n.Params["security"] != "tls" {
		t.Fatalf("%+v", n)
	}
}

func TestParseTrojanAndSS(t *testing.T) {
	n, err := ParseLink("trojan://p%40ss@t.example.com:443?sni=t.example.com#T")
	if err != nil || n.Params["password"] != "p@ss" || n.Params["security"] != "tls" {
		t.Fatalf("%v %+v", err, n)
	}
	cred := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secret"))
	n, err = ParseLink("ss://" + cred + "@s.example.com:8388#S")
	if err != nil || n.Params["method"] != "aes-256-gcm" || n.Params["password"] != "secret" || n.Port != 8388 {
		t.Fatalf("%v %+v", err, n)
	}
	legacy := base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pw@1.2.3.4:1000"))
	n, err = ParseLink("ss://" + legacy + "#L")
	if err != nil || n.Address != "1.2.3.4" || n.Params["password"] != "pw" {
		t.Fatalf("%v %+v", err, n)
	}
	if _, err := ParseLink("ss://" + cred + "@s.example.com:8388?plugin=obfs-local#S"); err == nil {
		t.Fatal("plugin should be unsupported")
	}
	if _, err := ParseLink("tuic://x@y:1"); err == nil {
		t.Fatal("tuic should be unsupported")
	}
}

func TestStableKeyIgnoresName(t *testing.T) {
	a, _ := ParseLink("trojan://pw@h.example.com:443#A")
	b, _ := ParseLink("trojan://pw@h.example.com:443#B")
	if a.ID != b.ID {
		t.Fatal("rename must keep the ID")
	}
}

func TestParseNewProtocols(t *testing.T) {
	n, err := ParseLink("hysteria2://p%40w@hy.example.com:8443/?sni=hy.example.com&obfs=salamander&obfs-password=ob&insecure=1&pinSHA256=AB:" + strings.Repeat("CD:", 30) + "EF#HY")
	if err != nil {
		t.Fatal(err)
	}
	if n.Protocol != "hysteria2" || n.Params["password"] != "p@w" || n.Params["obfsPassword"] != "ob" || len(n.Params["pcs"]) != 64 || n.Name != "HY" {
		t.Fatalf("%+v", n)
	}
	if _, err := ParseLink("hy2://pw@h.example.com:443?obfs=other#x"); err == nil {
		t.Fatal("unknown obfs must be rejected")
	}
	cred := base64.StdEncoding.EncodeToString([]byte("u:p"))
	n, err = ParseLink("socks://" + cred + "@1.2.3.4:1080#S")
	if err != nil || n.Protocol != "socks" || n.Params["user"] != "u" || n.Params["password"] != "p" {
		t.Fatalf("%v %+v", err, n)
	}
	n, err = ParseLink("http://u:p@1.2.3.4:3128#H")
	if err != nil || n.Protocol != "http" || n.Params["password"] != "p" {
		t.Fatalf("%v %+v", err, n)
	}
}

func TestLinkRoundTrip(t *testing.T) {
	links := []string{
		"vless://11111111-2222-3333-4444-555555555555@example.com:443?type=ws&security=tls&sni=example.com&path=%2Fws&host=example.com#HK 1",
		"vless://uuid@r.example.com:443?type=tcp&security=reality&sni=www.example.org&pbk=PUB&sid=ab&fp=chrome&flow=xtls-rprx-vision#R",
		"trojan://p%40ss@t.example.com:443?sni=t.example.com#T",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secret")) + "@s.example.com:8388#S",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"JP","add":"jp.example.com","port":"8443","id":"abc","aid":"0","net":"grpc","path":"svc","tls":"tls","sni":"jp.example.com"}`)),
		"hysteria2://pw@hy.example.com:8443/?sni=hy.example.com&obfs=salamander&obfs-password=ob#HY",
		"socks://u:p@1.2.3.4:1080#S5",
		"http://u:p@1.2.3.4:3128#H",
	}
	for _, l := range links {
		a, err := ParseLink(l)
		if err != nil {
			t.Fatalf("%s: %v", l, err)
		}
		if err := a.Validate(); err != nil {
			t.Fatalf("%s: validate: %v", l, err)
		}
		b, err := ParseLink(a.Link())
		if err != nil {
			t.Fatalf("re-parse %s: %v", a.Link(), err)
		}
		if a.ID != b.ID || a.Name != b.Name || a.Protocol != b.Protocol {
			t.Fatalf("round trip changed node:\n%s\n%s\n%+v\n%+v", l, a.Link(), a, b)
		}
		for k, v := range a.Params {
			if b.Params[k] != v {
				t.Fatalf("%s: param %s %q -> %q", l, k, v, b.Params[k])
			}
		}
	}
}
