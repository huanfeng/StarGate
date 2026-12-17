package xray

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"pgm/internal/node"
	"pgm/internal/store"
)

func mustNode(t *testing.T, link string) *node.Node {
	t.Helper()
	n, err := node.ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func compile(t *testing.T, in Input) map[string]any {
	t.Helper()
	b, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func single(t *testing.T, link string, mut func(*store.Settings)) (Input, *node.Node) {
	n := mustNode(t, link)
	s := store.Defaults()
	s.ActiveNode = n.ID
	if mut != nil {
		mut(&s)
	}
	return Input{Settings: s, Nodes: []*node.Node{n}}, n
}

func routingRules(c map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range c["routing"].(map[string]any)["rules"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

func outbounds(c map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, o := range c["outbounds"].([]any) {
		x := o.(map[string]any)
		out[x["tag"].(string)] = x
	}
	return out
}

func last(rs []map[string]any) map[string]any { return rs[len(rs)-1] }

func TestBuildReality(t *testing.T) {
	in, n := single(t, "vless://uuid@h.example.com:443?type=tcp&security=reality&sni=www.example.org&pbk=PUB&sid=ab&fp=chrome&flow=xtls-rprx-vision#R", nil)
	c := compile(t, in)
	first := c["outbounds"].([]any)[0].(map[string]any)
	if first["tag"] != NodeTag(n.ID) {
		t.Fatal("active node should be the first outbound")
	}
	ss := first["streamSettings"].(map[string]any)
	if ss["security"] != "reality" || ss["sockopt"].(map[string]any)["mark"].(float64) != OutboundMark {
		t.Fatalf("%v", ss)
	}
	in0 := c["inbounds"].([]any)[0].(map[string]any)
	if in0["settings"].(map[string]any)["network"] != "tcp,udp" {
		t.Fatal("udp should be on by default")
	}
	// The catch-all must be an IP rule: a "network" rule would match in
	// Xray's first pass and prevent IPIfNonMatch from resolving domains
	// (CDN-hosted Chinese sites missing from geosite:cn would then be proxied).
	if fin := last(routingRules(c)); fin["outboundTag"] != NodeTag(n.ID) || fin["network"] != nil || fin["ip"] == nil {
		t.Fatalf("rule mode must end with an IP catch-all to the proxy: %v", fin)
	}
}

func TestModes(t *testing.T) {
	for mode, want := range map[string]string{store.ModeRule: "node", store.ModeGlobal: "node", store.ModeGFW: "direct", store.ModeDirect: "direct"} {
		in, n := single(t, "trojan://pw@t.example.com:443#T", func(s *store.Settings) { s.ProxyMode = mode })
		fin := last(routingRules(compile(t, in)))
		got := fin["outboundTag"]
		if (want == "node" && got != NodeTag(n.ID)) || (want == "direct" && got != "direct") {
			t.Fatalf("mode %s: final rule %v", mode, fin)
		}
	}
	// direct mode works without any node
	s := store.Defaults()
	s.ProxyMode = store.ModeDirect
	compile(t, Input{Settings: s})
	s.ProxyMode = store.ModeRule
	if _, err := Build(Input{Settings: s}); err == nil {
		t.Fatal("rule mode without node must fail")
	}
}

func TestAllowInsecureDropped(t *testing.T) {
	in, n := single(t, "trojan://pw@t.example.com:443?allowInsecure=1#T", nil)
	b, _ := Build(in)
	if strings.Contains(string(b), "allowInsecure") {
		t.Fatal("allowInsecure was removed from Xray and must not be emitted")
	}
	if !n.NeedsPin() {
		t.Fatal("node should be flagged")
	}
	in, _ = single(t, "trojan://pw@t.example.com:443?pcs="+strings.Repeat("ab", 32)+"#T", nil)
	b, _ = Build(in)
	if !strings.Contains(string(b), "pinnedPeerCertSha256") {
		t.Fatal("pcs must map to pinnedPeerCertSha256")
	}
}

func TestGroupsRulesDevices(t *testing.T) {
	a := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	b := mustNode(t, "trojan://pw@hk2.example.com:443#HK-2")
	jp := mustNode(t, "trojan://pw@jp.example.com:443#JP-1")
	s := store.Defaults()
	s.ActiveNode = "group:g1"
	s.DNSHijack = true
	s.BlockQUIC = true
	in := Input{
		Inbounds: []*store.Inbound{
			{ID: "m", Name: "lan", Enabled: true, Protocol: "mixed", Port: 7890, User: "u", Pass: "p"},
			{ID: "j", Name: "jp", Enabled: true, Protocol: "http", Port: 7891, Target: "node:" + jp.ID},
			{ID: "off", Name: "off", Enabled: false, Protocol: "socks", Port: 7892},
		},
		Settings: s,
		Nodes:    []*node.Node{a, b, jp},
		Groups:   []*store.Group{{ID: "g1", Name: "HK", Filter: "^HK", Strategy: "leastPing"}},
		Rules: []*store.Rule{
			{ID: "r1", Name: "openai", Enabled: true, Domains: []string{"geosite:openai"}, Target: "node:" + jp.ID},
			{ID: "r2", Name: "bt", Enabled: true, Protocol: []string{"bittorrent"}, Target: "direct"},
			{ID: "r3", Name: "off", Enabled: false, Domains: []string{"x.com"}, Target: "block"},
		},
		Devices: []*store.Device{
			{ID: "d1", Addr: "192.168.1.50", Mode: "global", Enabled: true},
			{ID: "d2", Addr: "192.168.1.60", Mode: "block", Enabled: true},
		},
	}
	c := compile(t, in)
	obs := outbounds(c)
	for _, n := range []*node.Node{a, b, jp} {
		if obs[NodeTag(n.ID)] == nil {
			t.Fatalf("missing outbound for %s", n.Name)
		}
	}
	if obs["dns-out"] == nil {
		t.Fatal("dns hijack needs dns-out")
	}
	bal := c["routing"].(map[string]any)["balancers"].([]any)[0].(map[string]any)
	if len(bal["selector"].([]any)) != 2 || bal["tag"] != GroupTag("g1") {
		t.Fatalf("balancer: %v", bal)
	}
	if c["observatory"] == nil {
		t.Fatal("leastPing needs observatory")
	}
	rs := routingRules(c)
	var sawOpenAI, sawGlobal, sawBlock, sawDisabled, sawQUIC bool
	for _, r := range rs {
		if d, ok := r["domain"].([]any); ok && d[0] == "geosite:openai" {
			sawOpenAI = r["outboundTag"] == NodeTag(jp.ID)
		}
		if d, ok := r["domain"].([]any); ok && d[0] == "x.com" {
			sawDisabled = true
		}
		if src, ok := r["source"].([]any); ok {
			switch src[0] {
			case "192.168.1.50":
				sawGlobal = r["balancerTag"] == GroupTag("g1")
			case "192.168.1.60":
				sawBlock = r["outboundTag"] == "block"
			}
		}
		if r["network"] == "udp" && r["port"] == "443" {
			sawQUIC = true
		}
	}
	if !sawOpenAI || !sawGlobal || !sawBlock || sawDisabled || !sawQUIC {
		t.Fatalf("openai=%v global=%v block=%v disabled=%v quic=%v", sawOpenAI, sawGlobal, sawBlock, sawDisabled, sawQUIC)
	}
	if fin := last(rs); fin["balancerTag"] != GroupTag("g1") {
		t.Fatalf("catch-all must use the group balancer: %v", fin)
	}
	ins := map[string]map[string]any{}
	for _, x := range c["inbounds"].([]any) {
		ins[x.(map[string]any)["tag"].(string)] = x.(map[string]any)
	}
	if mixed := ins[InboundTag("m")]; mixed == nil || mixed["settings"].(map[string]any)["auth"] != "password" {
		t.Fatalf("mixed inbound: %v", mixed)
	}
	if ins[InboundTag("j")]["protocol"] != "http" || ins[InboundTag("off")] != nil {
		t.Fatalf("inbounds: %v", ins)
	}
	sawJP := false
	for _, x := range rs {
		if fmt.Sprint(x["inboundTag"]) == "["+InboundTag("j")+"]" && x["outboundTag"] == NodeTag(jp.ID) {
			sawJP = true
		}
	}
	if !sawJP {
		t.Fatal("inbound with a fixed node needs its routing rule")
	}
}

func TestGroupErrors(t *testing.T) {
	a := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode = "group:g1"
	_, err := Build(Input{Settings: s, Nodes: []*node.Node{a}, Groups: []*store.Group{{ID: "g1", Name: "none", Filter: "^US"}}})
	if err == nil {
		t.Fatal("empty group must fail")
	}
	_, err = Build(Input{Settings: s, Nodes: []*node.Node{a}, Groups: []*store.Group{{ID: "g1", Name: "bad", Filter: "("}}})
	if err == nil {
		t.Fatal("bad regex must fail")
	}
}

func TestDNSServerIPs(t *testing.T) {
	cases := map[string]string{"223.5.5.5": "223.5.5.5", "tcp://1.2.3.4:53": "1.2.3.4", "https://1.1.1.1/dns-query": "1.1.1.1", "localhost": "", "1.2.3.4:5353": "1.2.3.4"}
	for in, want := range cases {
		got := dnsServerIPs(in)
		if (want == "" && len(got) != 0) || (want != "" && (len(got) != 1 || got[0] != want)) {
			t.Fatalf("%s -> %v", in, got)
		}
	}
}

func TestBuildProbe(t *testing.T) {
	a := mustNode(t, "trojan://pw@a.example.com:443#A")
	bad := &node.Node{ID: "x", Protocol: "tuic", Address: "b", Port: 1, Params: map[string]string{}}
	b, errs := BuildProbe([]*node.Node{a, bad}, []int{20001, 20002})
	if errs["x"] == nil || !strings.Contains(string(b), "20001") || strings.Contains(string(b), "20002") {
		t.Fatalf("errs=%v\n%s", errs, b)
	}
}

func TestIPv6Modes(t *testing.T) {
	n := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode = n.ID
	c := compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	dns := c["dns"].(map[string]any)
	if dns["queryStrategy"] != "UseIP" {
		t.Fatal(dns)
	}
	found := false
	for _, sv := range dns["servers"].([]any) {
		if o, ok := sv.(map[string]any); ok && o["address"] == s.RemoteDNS && o["queryStrategy"] == "UseIPv4" {
			found = true
		}
	}
	if !found {
		t.Fatalf("remote DNS must be IPv4-only: %v", dns["servers"])
	}
	if c["inbounds"].([]any)[0].(map[string]any)["listen"] != "0.0.0.0" {
		t.Fatal("ipv4 mode listens on 0.0.0.0")
	}
	s.IPv6Mode = "tproxy"
	c = compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	if c["inbounds"].([]any)[0].(map[string]any)["listen"] != "::" {
		t.Fatal("tproxy mode must listen dual-stack")
	}
	s.IPv6Mode = "off"
	c = compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	for _, sv := range c["dns"].(map[string]any)["servers"].([]any) {
		if o, ok := sv.(map[string]any); ok && o["queryStrategy"] != nil {
			t.Fatal("off mode must not filter AAAA")
		}
	}
}

func TestClientMode(t *testing.T) {
	n := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode, s.RunMode, s.DNSHijack = n.ID, store.RunClient, true
	ib := &store.Inbound{ID: "local", Enabled: true, Protocol: "mixed", Listen: "127.0.0.1", Port: 10809}
	c := compile(t, Input{Settings: s, Nodes: []*node.Node{n}, Inbounds: []*store.Inbound{ib}})
	tags := map[string]bool{}
	for _, x := range c["inbounds"].([]any) {
		tags[x.(map[string]any)["tag"].(string)] = true
	}
	if tags[TagTProxy] || tags[TagDNSIn] || !tags[TagHelper] || !tags[InboundTag("local")] {
		t.Fatalf("client inbounds: %v", tags)
	}
	if b, _ := json.Marshal(c["outbounds"]); strings.Contains(string(b), `"mark"`) {
		t.Fatal("client mode must not set SO_MARK")
	}
	for _, x := range c["outbounds"].([]any) {
		o := x.(map[string]any)
		if o["tag"] == "dns-out" {
			t.Fatal("client mode has no DNS hijack outbound")
		}
		ss, _ := o["streamSettings"].(map[string]any)
		if so, _ := ss["sockopt"].(map[string]any); o["tag"] == "direct" && so["domainStrategy"] != nil {
			t.Fatal("client direct uses the OS resolver")
		}
	}
}

func TestTunAndAccessLog(t *testing.T) {
	n := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode, s.RunMode, s.Tun, s.NoAccessLog = n.ID, store.RunClient, true, true
	c := compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	if c["log"].(map[string]any)["access"] != "none" {
		t.Fatal("access log must be disabled")
	}
	var tun map[string]any
	for _, x := range c["inbounds"].([]any) {
		if o := x.(map[string]any); o["tag"] == TagTun {
			tun = o
		}
	}
	if tun == nil || tun["protocol"] != "tun" {
		t.Fatal("tun inbound missing")
	}
	set := tun["settings"].(map[string]any)
	if set["autoOutboundsInterface"] != "auto" || set["autoSystemWfpBlockLeak"] == nil || len(set["autoSystemRoutingTable"].([]any)) != 1 {
		t.Fatalf("tun settings: %v", set)
	}
	foundDNS := false
	for _, r := range c["routing"].(map[string]any)["rules"].([]any) {
		o := r.(map[string]any)
		if o["outboundTag"] == "dns-out" && o["port"] == "53" {
			foundDNS = true
		}
	}
	if !foundDNS {
		t.Fatal("tun DNS rule missing")
	}
	// gateway mode never gets a TUN inbound
	s.RunMode = store.RunGateway
	c = compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	for _, x := range c["inbounds"].([]any) {
		if x.(map[string]any)["tag"] == TagTun {
			t.Fatal("tun in gateway mode")
		}
	}
	// strict + plain domestic DNS: AliDNS is upgraded to DoH and the dns guard stays on
	s.RunMode, s.TunStrict, s.TunIPv6 = store.RunClient, nil, false
	c = compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	b, _ := json.Marshal(c)
	if !strings.Contains(string(b), `"https://223.5.5.5/dns-query"`) || !strings.Contains(string(b), `"dns"`) {
		t.Fatal("strict TUN must use DoH for AliDNS and keep the dns guard")
	}
	// strict + unknown plain resolver: no dns guard (it would break Xray's own lookups)
	s.DNS = "192.168.1.2"
	c = compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	for _, x := range c["inbounds"].([]any) {
		if o := x.(map[string]any); o["tag"] == TagTun {
			g := o["settings"].(map[string]any)["autoSystemWfpBlockLeak"].([]any)
			if len(g) != 1 || g[0] != "misconfigtun" {
				t.Fatalf("guard for plain DNS: %v", g)
			}
		}
	}
	s.DNS = "223.5.5.5"
	// IPv6 + non-strict
	s.RunMode, s.TunIPv6 = store.RunClient, true
	off := false
	s.TunStrict = &off
	c = compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	for _, x := range c["inbounds"].([]any) {
		if o := x.(map[string]any); o["tag"] == TagTun {
			st := o["settings"].(map[string]any)
			if len(st["autoSystemRoutingTable"].([]any)) != 2 || st["autoSystemWfpBlockLeak"] != nil {
				t.Fatalf("ipv6/non-strict tun: %v", st)
			}
		}
	}
}

func TestGoogleProxiedBeforeCN(t *testing.T) {
	n := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode = n.ID
	c := compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	googleAt, cnAt := -1, -1
	for i, r := range c["routing"].(map[string]any)["rules"].([]any) {
		o := r.(map[string]any)
		d, _ := o["domain"].([]any)
		for _, x := range d {
			if x == "geosite:google" && o["outboundTag"] == "node-"+n.ID {
				googleAt = i
			}
			if x == "geosite:cn" && o["outboundTag"] == "direct" {
				cnAt = i
			}
		}
	}
	if googleAt < 0 || cnAt < 0 || googleAt > cnAt {
		t.Fatalf("google rule must come before geosite:cn: google=%d cn=%d", googleAt, cnAt)
	}
	first := c["dns"].(map[string]any)["servers"].([]any)[0].(map[string]any)
	if first["address"] != s.RemoteDNS || first["domains"].([]any)[0] != "geosite:google" {
		t.Fatalf("google must resolve via the remote DNS first: %v", first)
	}
	// global mode has no per-domain split, so no Google special-casing
	s.ProxyMode = store.ModeGlobal
	b, _ := json.Marshal(compile(t, Input{Settings: s, Nodes: []*node.Node{n}})["routing"])
	if strings.Contains(string(b), "geosite:google") {
		t.Fatal("global mode must not carry the google rule")
	}
}

func TestTunGuardDirectUsesXrayDNS(t *testing.T) {
	n := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode, s.RunMode, s.Tun, s.DNS = n.ID, store.RunClient, true, "223.5.5.5"
	c := compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	for _, o := range c["outbounds"].([]any) {
		ob := o.(map[string]any)
		if ob["tag"] == "direct" {
			sock := ob["streamSettings"].(map[string]any)["sockopt"].(map[string]any)
			if sock["domainStrategy"] != "UseIPv4" {
				t.Fatalf("direct must resolve via xray DNS under the dns guard: %v", sock)
			}
			return
		}
	}
	t.Fatal("no direct outbound")
}

// Domains missing from geosite:cn (CDN-hosted Chinese sites) must still be
// resolved by the domestic DNS first, accepted only when the answer is a
// mainland IP.
func TestDomesticDNSFirstWithExpectedIPs(t *testing.T) {
	n := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode, s.ProxyMode = n.ID, store.ModeRule
	c := compile(t, Input{Settings: s, Nodes: []*node.Node{n}})
	servers := c["dns"].(map[string]any)["servers"].([]any)
	for i, sv := range servers {
		o, ok := sv.(map[string]any)
		if !ok || o["expectedIPs"] == nil {
			continue
		}
		if o["address"] != s.DNS || o["domains"] != nil {
			t.Fatalf("expectedIPs server must be the domestic DNS for all domains: %v", o)
		}
		if next, _ := servers[i+1].(map[string]any); next != nil && next["address"] != s.RemoteDNS {
			t.Fatalf("remote DNS must follow: %v", servers[i+1])
		}
		return
	}
	t.Fatalf("no domestic DNS server with expectedIPs: %v", servers)
}

// A rule that sends domains direct must also make them resolve through the
// domestic/LAN DNS (internal names are unknown to the remote DNS).
func TestDirectRuleDomainsUseDomesticDNS(t *testing.T) {
	n := mustNode(t, "trojan://pw@hk1.example.com:443#HK-1")
	s := store.Defaults()
	s.ActiveNode, s.ProxyMode, s.DNS = n.ID, store.ModeRule, "192.168.1.1"
	rules := []*store.Rule{
		{ID: "a", Name: "intranet", Enabled: true, Domains: []string{"domain:home.example.com", "full:nas.lan"}, Target: "direct"},
		{ID: "b", Name: "off", Enabled: false, Domains: []string{"domain:disabled.example"}, Target: "direct"},
		{ID: "c", Name: "proxy", Enabled: true, Domains: []string{"domain:proxied.example"}, Target: "proxy"},
	}
	c := compile(t, Input{Settings: s, Nodes: []*node.Node{n}, Rules: rules})
	first := c["dns"].(map[string]any)["servers"].([]any)[0].(map[string]any)
	doms, _ := first["domains"].([]any)
	if first["address"] != "192.168.1.1" || len(doms) != 2 || doms[0] != "domain:home.example.com" || doms[1] != "full:nas.lan" {
		t.Fatalf("first DNS server: %v", first)
	}
}
