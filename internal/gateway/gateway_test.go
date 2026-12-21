package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNFTScript(t *testing.T) {
	s := NFTScript(Plan{TProxyPort: 12345, Mark: 1, Table: 100, UDP: true, Bypass: []string{"203.0.113.0/24"}})
	for _, want := range []string{"delete table inet stargate", "203.0.113.0/24", "tproxy ip to :12345", "fib daddr type local return"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(s, "flush ruleset") {
		t.Fatal("must never flush the whole ruleset")
	}
	if strings.Contains(NFTScript(Plan{TProxyPort: 1, Mark: 1}), "udp tproxy") {
		t.Fatal("udp off must not tproxy udp")
	}
}

func TestNFTScriptAccessControl(t *testing.T) {
	s := NFTScript(Plan{TProxyPort: 12345, Mark: 1, UDP: true, DNSPort: 15353,
		DirectSources: []string{"192.168.1.9"}, Whitelist: true, ProxySources: []string{"192.168.1.50", "192.168.1.64/28"}})
	order := []string{"ip saddr @direct_src return", "ip saddr != @proxy_src return",
		"meta l4proto udp th dport 53 tproxy ip to :15353", "fib daddr type local return", "tproxy ip to :12345"}
	last := -1
	for _, want := range order {
		i := strings.Index(s, want)
		if i < 0 || i < last {
			t.Fatalf("%q missing or out of order in:\n%s", want, s)
		}
		last = i
	}
	if !strings.Contains(s, "192.168.1.64/28") {
		t.Fatal("proxy sources missing")
	}
	// empty sets must not render an empty elements list (nft syntax error)
	if strings.Contains(NFTScript(Plan{TProxyPort: 1, Mark: 1}), "elements = {  }") {
		t.Fatal("empty set rendered with elements")
	}
	if strings.Contains(NFTScript(Plan{TProxyPort: 1, Mark: 1}), "proxy_src return") {
		t.Fatal("whitelist off must not filter on proxy_src")
	}
}

func TestNFTScriptIPv6(t *testing.T) {
	p := Plan{TProxyPort: 12345, Mark: 1, UDP: true, DNSPort: 15353, IPv6: true,
		Bypass: []string{"203.0.113.0/24", "2001:db8:1::/48"}, Bypass6: []string{"240e:1:2:3::/64"},
		DirectSources: []string{"192.168.1.9"}, DirectSources6: []string{"240e:1:2:3::9"}, Whitelist: true}
	s := NFTScript(p)
	for _, want := range []string{"set bypass_v6", "240e:1:2:3::/64", "2001:db8:1::/48", "fe80::/10",
		"ip6 saddr @direct_src6 return", "ip6 saddr != @proxy_src6 return", "tproxy ip6 to :15353",
		"ip6 daddr @bypass_v6 return", "meta nfproto ipv6 meta l4proto udp tproxy ip6 to :12345", "icmpv6 type nd-redirect drop"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "meta nfproto != ipv4 return") {
		t.Fatal("ipv6 must not be skipped")
	}
	if v4 := NFTScript(Plan{TProxyPort: 1, Mark: 1, Bypass: []string{"2001:db8:1::/48"}}); strings.Contains(v4, "2001:db8:1::/48") {
		t.Fatal("v6 bypass must not go into the v4 set")
	}
}

func TestApplyIPv6Sysctls(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"net/ipv4/ip_forward", "net/ipv4/conf/all/send_redirects", "net/ipv4/conf/default/send_redirects",
		"net/ipv6/conf/eth0/accept_ra", "net/ipv6/conf/all/forwarding"} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(k)), 0o755)
		os.WriteFile(filepath.Join(dir, k), []byte("1"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "net/ipv6/conf/all/forwarding"), []byte("0"), 0o644)
	var cmds []string
	g := &Gateway{SysctlDir: dir, Run: func(_ string, name string, args ...string) (string, error) {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		return "", nil
	}}
	p := Plan{TProxyPort: 1, Mark: 1, Table: 100, IPv6: true, Interface: "eth0", StateDir: t.TempDir()}
	if err := g.Apply(p); err != nil {
		t.Fatal(err)
	}
	rd := func(k string) string { b, _ := os.ReadFile(filepath.Join(dir, k)); return string(b) }
	if rd("net/ipv6/conf/eth0/accept_ra") != "2" || rd("net/ipv6/conf/all/forwarding") != "1" {
		t.Fatal("ipv6 sysctls not set")
	}
	if !strings.Contains(strings.Join(cmds, "\n"), "ip -6 route replace local ::/0 dev lo table 100") {
		t.Fatalf("%v", cmds)
	}
	if err := g.Clear(p); err != nil {
		t.Fatal(err)
	}
	if rd("net/ipv6/conf/eth0/accept_ra") != "1" || rd("net/ipv6/conf/all/forwarding") != "0" {
		t.Fatal("ipv6 sysctls not restored")
	}
}
