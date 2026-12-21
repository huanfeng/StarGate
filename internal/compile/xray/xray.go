// Package xray compiles StarGate state (settings, nodes, groups, rules, devices)
// into an Xray-core JSON config.
package xray

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"stargate/internal/node"
	"stargate/internal/store"
)

// OutboundMark is set on every Xray outbound socket so that locally generated
// proxy traffic can be excluded from interception.
const OutboundMark = 255

// Inbound tags (also used by the API for stats).
const (
	TagTProxy = "tproxy-in"
	TagDNSIn  = "dns-in"
	TagMixed  = "mixed-in"
	TagHelper = "helper-in"
	TagTun    = "tun-in"
	TagAPI    = "api"
	TagDNS    = "dns-internal"
)

type m = map[string]any

// Input is everything the compiler needs.
type Input struct {
	Settings store.Settings
	Nodes    []*node.Node
	Rules    []*store.Rule
	Groups   []*store.Group
	Devices  []*store.Device
	Inbounds []*store.Inbound
}

// FromData snapshots the store data into an Input (call under the store lock).
func FromData(d *store.Data) Input {
	return Input{Settings: d.Settings, Nodes: d.Nodes, Rules: d.Rules, Groups: d.Groups, Devices: d.Devices, Inbounds: d.Inbounds}
}

// ErrNoSelection means no node/group is selected (and the mode needs one).
var ErrNoSelection = errors.New("尚未选择全局节点或节点组")

// NodeTag is the outbound tag of a node.
func NodeTag(id string) string { return "node-" + id }

// InboundTag is the tag of a local proxy inbound (the first listen address).
func InboundTag(id string) string { return "in-" + id }

// InboundTags are the tags of all Xray inbounds of one local proxy inbound:
// one per listen address (Xray listens on a single address per inbound).
func InboundTags(ib *store.Inbound) []string {
	n := len(ib.Addrs())
	tags := make([]string, n)
	for i := range tags {
		tags[i] = InboundTag(ib.ID)
		if i > 0 {
			tags[i] += "~" + strconv.Itoa(i)
		}
	}
	return tags
}

// BaseInboundID maps an inbound tag ("in-<id>" or "in-<id>~2") to <id>; ""
// when it is not a local proxy inbound.
func BaseInboundID(tag string) string {
	id, ok := strings.CutPrefix(tag, "in-")
	if !ok {
		return ""
	}
	id, _, _ = strings.Cut(id, "~")
	return id
}

// GroupTag is the balancer tag of a group.
func GroupTag(id string) string { return "group-" + id }

type compiler struct {
	in         Input
	nodes      map[string]*node.Node
	outbounds  []any
	added      map[string]bool
	balancers  []any
	balAdded   map[string]bool
	observe    []string
	probes     map[string]int // node ID -> loopback probe port
	probeOrder []string
	fo         []FailoverGroup
	anyMember  string // Xray refuses to start balancers without an observatory
	// guardDNS: the WFP "dns" leak guard can be enabled (the domestic DNS is
	// reached over HTTPS, not port 53).
	guardDNS bool
}

// ProbePrefix tags the loopback SOCKS inbounds StarGate uses to health-check the
// members of failover groups (one per node, routed to that node only).
const ProbePrefix = "probe-"

// FailoverMember is one node of a failover group, with the loopback port
// that reaches it alone.
type FailoverMember struct {
	NodeID    string
	OutTag    string
	ProbePort int
}

// FailoverGroup describes a compiled failover balancer; Members are in priority order.
type FailoverGroup struct {
	ID      string
	Name    string
	Tag     string // balancer tag
	Check   store.FailoverCheck
	Members []FailoverMember
}

// Info is what the compiler learned that the runtime needs.
type Info struct{ Failover []FailoverGroup }

// Build renders the full config.
func Build(in Input) ([]byte, error) {
	b, _, err := BuildInfo(in)
	return b, err
}

// BuildInfo renders the full config and the runtime information (failover groups).
func BuildInfo(in Input) ([]byte, *Info, error) {
	c := &compiler{in: in, nodes: map[string]*node.Node{}, added: map[string]bool{}, balAdded: map[string]bool{}, probes: map[string]int{}}
	for _, n := range in.Nodes {
		c.nodes[n.ID] = n
	}
	s := in.Settings
	s.Normalize()
	if s.IsClient() {
		s.DNSHijack = false // no transparent interception on a desktop client
	}
	tun := s.TunOn()
	if tun && s.TunStrictOn() {
		s.DNS, c.guardDNS = tunDomesticDNS(s.DNS)
	}
	c.in.Settings = s

	// The proxy target must resolve first so that it becomes the first outbound.
	proxy, err := c.proxyTarget()
	if err != nil {
		return nil, nil, err
	}
	directSock := m{"mark": OutboundMark}
	if ds := directStrategy(s); ds != "" {
		directSock["domainStrategy"] = ds
	} else if c.guardDNS {
		// The WFP DNS guard also blocks the OS resolver used for direct
		// connections, so resolve through Xray's own (DoH) DNS instead.
		directSock["domainStrategy"] = guardStrategy(s)
	}
	c.outbounds = append(c.outbounds,
		m{"tag": "direct", "protocol": "freedom", "streamSettings": m{"sockopt": directSock}},
		m{"tag": "block", "protocol": "blackhole"},
	)
	if s.DNSHijack || tun {
		c.outbounds = append(c.outbounds, m{"tag": "dns-out", "protocol": "dns",
			"streamSettings": m{"sockopt": m{"mark": OutboundMark}}})
	}
	rules, err := c.rules(proxy)
	if err != nil {
		return nil, nil, err
	}
	// Probe inbounds reach one node each; they come right after the API rule.
	if len(c.probeOrder) > 0 {
		var pr []any
		for _, id := range c.probeOrder {
			pr = append(pr, rule(target{"outboundTag": NodeTag(id)}, "inboundTag", []string{ProbePrefix + id}))
		}
		rules = append(rules[:1], append(pr, rules[1:]...)...)
	}
	routing := m{"domainStrategy": "IPIfNonMatch", "rules": rules}
	if len(c.balancers) > 0 {
		routing["balancers"] = c.balancers
	}
	logCfg := m{"loglevel": s.LogLevel}
	if s.NoAccessLog {
		logCfg["access"] = "none"
	}
	cfg := m{
		"log":      logCfg,
		"dns":      c.dns(),
		"inbounds": append(c.inbounds(), c.probeInbounds()...),
		// Xray's API object; the "api" inbound is routed to it.
		"api":   m{"tag": TagAPI, "services": []string{"StatsService", "RoutingService"}},
		"stats": m{},
		"policy": m{"system": m{"statsOutboundUplink": true, "statsOutboundDownlink": true,
			"statsInboundUplink": true, "statsInboundDownlink": true}},
		"outbounds": c.outbounds,
		"routing":   routing,
	}
	if len(c.observe) == 0 && c.anyMember != "" {
		c.observe = []string{c.anyMember} // required by Xray as soon as there is any balancer
	}
	if len(c.observe) > 0 {
		cfg["observatory"] = m{"subjectSelector": c.observe, "probeURL": s.TestURL,
			"probeInterval": "1m", "enableConcurrency": true}
	}
	if s.IsClient() {
		stripMark(c.outbounds) // SO_MARK only serves the gateway's loop avoidance and needs root
	}
	if c.guardDNS {
		useXrayDNS(c.outbounds, guardStrategy(s))
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	return b, &Info{Failover: c.fo}, err
}

// guardStrategy: without IPv6 in the TUN an AAAA answer would just hang.
func guardStrategy(s store.Settings) string {
	if s.TunIPv6 {
		return "UseIP"
	}
	return "UseIPv4"
}

// useXrayDNS makes every outbound resolve its target (e.g. a node's domain)
// through Xray's own DNS: the WFP DNS guard blocks the OS resolver.
func useXrayDNS(outbounds []any, strategy string) {
	for _, o := range outbounds {
		ob, _ := o.(m)
		switch ob["protocol"] {
		case "blackhole", "dns", "loopback":
			continue
		}
		ss, _ := ob["streamSettings"].(m)
		if ss == nil {
			ss = m{}
			ob["streamSettings"] = ss
		}
		so, _ := ss["sockopt"].(m)
		if so == nil {
			so = m{}
			ss["sockopt"] = so
		}
		if _, ok := so["domainStrategy"]; !ok {
			so["domainStrategy"] = strategy
		}
	}
}

// stripMark removes the fwmark socket option from every outbound.
func stripMark(outbounds []any) {
	for _, o := range outbounds {
		ob, _ := o.(m)
		ss, _ := ob["streamSettings"].(m)
		if so, ok := ss["sockopt"].(m); ok {
			delete(so, "mark")
			if len(so) == 0 {
				delete(ss, "sockopt")
			}
		}
	}
}

// target is a routing destination: exactly one of outboundTag / balancerTag.
type target m

// proxyTarget resolves the active node or group. In direct mode without a
// selection, "proxy" degrades to direct so the gateway still works.
func (c *compiler) proxyTarget() (target, error) {
	act := c.in.Settings.ActiveNode
	if act == "" {
		if c.in.Settings.ProxyMode == store.ModeDirect {
			return target{"outboundTag": "direct"}, nil
		}
		return nil, ErrNoSelection
	}
	if gid, ok := strings.CutPrefix(act, "group:"); ok {
		return c.group(gid)
	}
	return c.node(act)
}

func (c *compiler) resolve(t string, proxy target) (target, error) {
	switch {
	case t == store.TargetProxy:
		return proxy, nil
	case t == store.TargetDirect:
		return target{"outboundTag": "direct"}, nil
	case t == store.TargetBlock:
		return target{"outboundTag": "block"}, nil
	case strings.HasPrefix(t, "node:"):
		return c.node(strings.TrimPrefix(t, "node:"))
	case strings.HasPrefix(t, "group:"):
		return c.group(strings.TrimPrefix(t, "group:"))
	}
	return nil, fmt.Errorf("未知的出口 %q", t)
}

func (c *compiler) node(id string) (target, error) {
	n := c.nodes[id]
	if n == nil {
		return nil, fmt.Errorf("节点 %s 不存在", id)
	}
	tag := NodeTag(id)
	if !c.added[tag] {
		ob, err := Outbound(n, tag)
		if err != nil {
			return nil, fmt.Errorf("节点 %q: %w", n.Name, err)
		}
		c.outbounds = append(c.outbounds, ob)
		c.added[tag] = true
	}
	return target{"outboundTag": tag}, nil
}

// GroupMembers returns the node IDs of a group: explicit members first, then
// filter matches, skipping stale nodes and duplicates.
func GroupMembers(g *store.Group, nodes []*node.Node) ([]string, error) {
	var re *regexp.Regexp
	if strings.TrimSpace(g.Filter) != "" {
		var err error
		if re, err = regexp.Compile(g.Filter); err != nil {
			return nil, fmt.Errorf("节点组 %q 的过滤表达式无效: %w", g.Name, err)
		}
	}
	byID := map[string]*node.Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	seen := map[string]bool{}
	var out []string
	for _, id := range g.Nodes {
		if n := byID[id]; n != nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if re != nil {
		for _, n := range nodes {
			if !n.Stale && !seen[n.ID] && re.MatchString(n.Name) {
				seen[n.ID] = true
				out = append(out, n.ID)
			}
		}
	}
	return out, nil
}

func (c *compiler) group(id string) (target, error) {
	var g *store.Group
	for _, x := range c.in.Groups {
		if x.ID == id {
			g = x
		}
	}
	if g == nil {
		return nil, fmt.Errorf("节点组 %s 不存在", id)
	}
	tag := GroupTag(id)
	if c.balAdded[tag] {
		return target{"balancerTag": tag}, nil
	}
	ids, err := GroupMembers(g, c.in.Nodes)
	if err != nil {
		return nil, err
	}
	var tags, okIDs []string
	for _, nid := range ids {
		t, err := c.node(nid)
		if err != nil {
			continue // an unusable member must not take the whole group down
		}
		tags = append(tags, t["outboundTag"].(string))
		okIDs = append(okIDs, nid)
	}
	if len(tags) == 0 {
		return nil, fmt.Errorf("节点组 %q 没有可用节点", g.Name)
	}
	strategy := g.Strategy
	switch strategy {
	case "leastPing":
		c.observe = append(c.observe, tags...)
	case "random", "roundRobin":
	case "failover":
		// The balancer is only a switch: StarGate health-checks the members and
		// pins the balancer to the best one (`xray api bo`), no restart needed.
		strategy = "random"
		fg := FailoverGroup{ID: g.ID, Name: g.Name, Tag: tag}
		if g.Check != nil {
			fg.Check = *g.Check
		}
		fg.Check = fg.Check.Norm(c.in.Settings.TestURL)
		for i, nid := range okIDs {
			fg.Members = append(fg.Members, FailoverMember{NodeID: nid, OutTag: tags[i], ProbePort: c.probePort(nid)})
		}
		c.fo = append(c.fo, fg)
	default:
		strategy = "leastPing"
		c.observe = append(c.observe, tags...)
	}
	if c.anyMember == "" {
		c.anyMember = tags[0]
	}
	c.balancers = append(c.balancers, m{"tag": tag, "selector": tags,
		"strategy": m{"type": strategy}, "fallbackTag": tags[0]})
	c.balAdded[tag] = true
	return target{"balancerTag": tag}, nil
}

// probePort gives each node a stable loopback port (ProbePort + order of
// first use), so the rendered config is identical between renders.
func (c *compiler) probePort(nodeID string) int {
	if p, ok := c.probes[nodeID]; ok {
		return p
	}
	p := c.in.Settings.ProbePort + len(c.probeOrder)
	c.probes[nodeID] = p
	c.probeOrder = append(c.probeOrder, nodeID)
	return p
}

func (c *compiler) probeInbounds() []any {
	var out []any
	for _, id := range c.probeOrder {
		out = append(out, m{"tag": ProbePrefix + id, "listen": "127.0.0.1", "port": c.probes[id],
			"protocol": "socks", "settings": m{"auth": "noauth", "udp": false}})
	}
	return out
}

func rule(t target, kv ...any) m {
	r := m{"type": "field"}
	for k, v := range t {
		r[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		r[kv[i].(string)] = kv[i+1]
	}
	return r
}

var (
	direct = target{"outboundTag": "direct"}
	block  = target{"outboundTag": "block"}
)

func (c *compiler) rules(proxy target) ([]any, error) {
	s := c.in.Settings
	r := []any{
		rule(target{"outboundTag": TagAPI}, "inboundTag", []string{TagAPI}),
	}
	if s.DNSHijack {
		r = append(r, rule(target{"outboundTag": "dns-out"}, "inboundTag", []string{TagDNSIn}))
	}
	if s.TunOn() {
		// Everything the OS sends to port 53 through the TUN is answered by
		// Xray's DNS (split domestic/remote), so lookups are not polluted.
		r = append(r, rule(target{"outboundTag": "dns-out"}, "inboundTag", []string{TagTun}, "port", "53"))
	}
	// DNS module traffic: the domestic server goes direct, the rest via proxy.
	if ips := dnsServerIPs(s.DNS); len(ips) > 0 {
		r = append(r, rule(direct, "inboundTag", []string{TagDNS}, "ip", ips))
	}
	r = append(r, rule(direct, "inboundTag", []string{TagDNS}, "ip", []string{"geoip:private"}))
	r = append(r, rule(proxy, "inboundTag", []string{TagDNS}))
	r = append(r, rule(proxy, "inboundTag", []string{TagHelper}))
	// Local proxy inbounds with a fixed exit. Split ones get a private copy of
	// the routing tail whose "proxy" is the inbound's own node/group; the
	// others send everything to the exit.
	for _, ib := range c.in.Inbounds {
		if !ib.Enabled || ib.Target == "" {
			continue
		}
		t, err := c.resolve(ib.Target, proxy)
		if err != nil {
			return nil, fmt.Errorf("代理入站 %q: %w", ib.Name, err)
		}
		tag := InboundTags(ib)
		if ib.Split && ib.Target != store.TargetDirect && ib.Target != store.TargetBlock {
			tail, err := c.tail(t)
			if err != nil {
				return nil, err
			}
			for _, x := range tail {
				x.(m)["inboundTag"] = tag
			}
			r = append(r, tail...)
			continue
		}
		r = append(r, rule(t, "inboundTag", tag))
	}
	tail, err := c.tail(proxy)
	if err != nil {
		return nil, err
	}
	return append(r, tail...), nil
}

// tail is the part of the routing table shared by every entrance: device
// control, blocking, user rules, private bypass and the proxy-mode rules.
func (c *compiler) tail(proxy target) ([]any, error) {
	s := c.in.Settings
	var r []any
	for _, d := range c.in.Devices {
		if !d.Enabled {
			continue
		}
		src := []string{d.Addr}
		switch d.Mode {
		case "block":
			r = append(r, rule(block, "source", src))
		case "global":
			r = append(r, rule(proxy, "source", src))
		case "direct":
			r = append(r, rule(direct, "source", src))
		}
	}
	if s.BlockQUIC {
		r = append(r, rule(block, "network", "udp", "port", "443"))
	}
	if s.BlockAds {
		r = append(r, rule(block, "domain", []string{"geosite:category-ads-all"}))
	}
	for _, ur := range c.in.Rules {
		if !ur.Enabled {
			continue
		}
		t, err := c.resolve(ur.Target, proxy)
		if err != nil {
			return nil, fmt.Errorf("规则 %q: %w", ur.Name, err)
		}
		x, err := userRule(ur, t)
		if err != nil {
			return nil, err
		}
		r = append(r, x)
	}

	r = append(r,
		rule(direct, "ip", []string{"geoip:private"}),
		rule(direct, "domain", []string{"geosite:private"}),
	)
	switch s.ProxyMode {
	case store.ModeGFW:
		r = append(r,
			rule(proxy, "domain", []string{"geosite:gfw", "geosite:greatfire"}),
			rule(proxy, "ip", []string{"geoip:telegram"}),
			rule(direct, "network", "tcp,udp"))
	case store.ModeGlobal:
		r = append(r, rule(proxy, "network", "tcp,udp"))
	case store.ModeDirect:
		r = append(r, rule(direct, "network", "tcp,udp"))
	default: // rule: bypass mainland China
		r = append(r,
			// geosite:cn deliberately lists some Google hosts (www/fonts.gstatic.com,
			// fonts.googleapis.com, google-analytics.com, ...) that have mainland
			// mirrors, but those are unreliable or blocked: Google always goes via proxy.
			rule(proxy, "domain", []string{"geosite:google"}),
			rule(direct, "domain", []string{"geosite:cn"}),
			rule(proxy, "domain", []string{"geosite:geolocation-!cn"}),
			rule(direct, "ip", []string{"geoip:cn"}),
			// The catch-all must be an IP rule, not a "network" rule: a network
			// rule already matches in Xray's first pass and would stop
			// IPIfNonMatch from ever resolving the domain, sending every domain
			// missing from geosite:cn (CDN-hosted Chinese sites) through the
			// proxy. Unresolvable domains fall back to the first outbound (the
			// proxy).
			rule(proxy, "ip", []string{"0.0.0.0/0", "::/0"}))
	}
	return r, nil
}

func userRule(ur *store.Rule, t target) (m, error) {
	x := rule(t)
	n := 0
	if len(ur.Domains) > 0 {
		x["domain"] = ur.Domains
		n++
	}
	if len(ur.IPs) > 0 {
		x["ip"] = ur.IPs
		n++
	}
	if ur.Ports != "" {
		x["port"] = ur.Ports
		n++
	}
	if ur.Network != "" {
		x["network"] = ur.Network
		n++
	}
	if len(ur.Protocol) > 0 {
		x["protocol"] = ur.Protocol
		n++
	}
	if len(ur.Sources) > 0 {
		x["source"] = ur.Sources
		n++
	}
	if len(ur.Process) > 0 {
		x["process"] = ur.Process
		n++
	}
	if n == 0 {
		return nil, fmt.Errorf("规则 %q 没有任何匹配条件", ur.Name)
	}
	return x, nil
}

// dnsServerIPs extracts literal IPs from a DNS server spec so its traffic can
// be routed direct ("223.5.5.5", "tcp://1.2.3.4:53", "https://1.2.3.4/dns-query").
// tunDomesticDNS returns the domestic DNS to use with the strict TUN leak guard:
// resolvers known to speak DoH on their IP are upgraded to it; an https://
// address is kept. ok=false means the resolver is plain port 53, so the "dns"
// guard must stay off or Xray could not resolve anything.
func tunDomesticDNS(spec string) (string, bool) {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "https://") || strings.HasPrefix(spec, "https+local://") {
		return spec, true
	}
	host := spec
	if h, p, err := net.SplitHostPort(spec); err == nil && p == "53" {
		host = h
	}
	switch host {
	case "223.5.5.5", "223.6.6.6": // AliDNS
		return "https://" + host + "/dns-query", true
	case "1.12.12.12", "120.53.53.53": // DNSPod
		return "https://" + host + "/dns-query", true
	}
	return spec, false
}

func dnsServerIPs(spec string) []string {
	host := spec
	if strings.Contains(spec, "://") {
		if u, err := url.Parse(spec); err == nil {
			host = u.Hostname()
		}
	} else if h, _, err := net.SplitHostPort(spec); err == nil {
		host = h
	}
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}
	}
	return nil
}

func (c *compiler) dns() m {
	s := c.in.Settings
	domestic, remote := s.DNS, s.RemoteDNS
	var servers []any
	switch s.ProxyMode {
	case store.ModeDirect:
		servers = []any{domestic}
	case store.ModeGFW:
		servers = []any{
			m{"address": remote, "domains": []string{"geosite:gfw", "geosite:greatfire"}, "skipFallback": true},
			domestic,
		}
	default:
		servers = []any{
			// Google hosts that geosite:cn lists must not be resolved by the
			// domestic DNS (polluted/CN-mirror answers): ask the remote DNS first.
			m{"address": remote, "domains": []string{"geosite:google"}, "skipFallback": true},
			m{"address": domestic, "domains": []string{"geosite:cn", "geosite:private"}, "skipFallback": true},
			// Everything else: ask the domestic DNS first and accept the answer
			// only if it is a mainland IP. Domains missing from geosite:cn
			// (CDN-hosted Chinese sites) then still go direct; foreign or
			// polluted answers fall through to the remote DNS.
			m{"address": domestic, "expectedIPs": []string{"geoip:cn", "geoip:private"}},
			remote,
			domestic,
		}
	}
	// Domains of user rules that go direct are resolved by the domestic /
	// LAN DNS (so internal names work), ahead of everything else.
	if s.ProxyMode != store.ModeDirect {
		var dd []string
		for _, ur := range c.in.Rules {
			if ur.Enabled && ur.Target == store.TargetDirect {
				dd = append(dd, ur.Domains...)
			}
		}
		if len(dd) > 0 {
			servers = append([]any{m{"address": domestic, "domains": dd, "skipFallback": true}}, servers...)
		}
	}
	if c.in.Settings.IPv6Mode != "off" {
		// Proxied domains resolve to IPv4 only: with a side gateway, client
		// IPv6 usually bypasses StarGate, so an AAAA answer would leak the
		// connection past the proxy. Domestic answers keep AAAA.
		for i, sv := range servers {
			if o, ok := sv.(m); ok && o["address"] == remote {
				o["queryStrategy"] = "UseIPv4"
				servers[i] = o
			} else if sv == remote {
				servers[i] = m{"address": remote, "queryStrategy": "UseIPv4"}
			}
		}
	}
	return m{"tag": TagDNS, "queryStrategy": "UseIP", "servers": servers}
}

// directStrategy picks how direct connections resolve domains: IPv4 only,
// unless IPv6 is proxied too (then prefer IPv4, fall back to IPv6).
func directStrategy(s store.Settings) string {
	if s.IsClient() {
		return "" // desktop: the OS resolver and its address preference (AsIs)
	}
	if s.IPv6Mode == "tproxy" {
		return "UseIPv4v6"
	}
	return "UseIPv4"
}

// listenAll is the wildcard address for the gateway's inbounds.
func listenAll(s store.Settings) string {
	if s.IPv6Mode == "tproxy" {
		return "::"
	}
	return "0.0.0.0"
}

func (c *compiler) inbounds() []any {
	s := c.in.Settings
	network := "tcp"
	if s.ProxyUDP {
		network = "tcp,udp"
	}
	sniff := m{"enabled": true, "destOverride": []string{"http", "tls", "quic"}}
	var in []any
	if !s.IsClient() {
		in = append(in, m{"tag": TagTProxy, "port": s.TProxyPort, "listen": listenAll(s), "protocol": "dokodemo-door",
			"settings":       m{"network": network, "followRedirect": true},
			"streamSettings": m{"sockopt": m{"tproxy": "tproxy"}},
			"sniffing":       sniff})
	}
	in = append(in,
		m{"tag": TagAPI, "port": s.APIPort, "listen": "127.0.0.1", "protocol": "dokodemo-door",
			"settings": m{"address": "127.0.0.1"}},
		m{"tag": TagHelper, "port": s.HelperPort, "listen": "127.0.0.1", "protocol": "socks",
			"settings": m{"auth": "noauth", "udp": true, "ip": "127.0.0.1"}, "sniffing": sniff},
	)
	if s.DNSHijack {
		in = append(in, m{"tag": TagDNSIn, "port": s.DNSPort, "listen": listenAll(s), "protocol": "dokodemo-door",
			"settings":       m{"network": "tcp,udp", "followRedirect": true},
			"streamSettings": m{"sockopt": m{"tproxy": "tproxy"}}})
	}
	for _, ib := range c.in.Inbounds {
		if !ib.Enabled {
			continue
		}
		in = append(in, LocalInbounds(ib, sniff)...)
	}
	if s.TunOn() {
		in = append(in, tunInbound(s, sniff, c.guardDNS))
	}
	return in
}

// Addresses of the TUN adapter: it owns the gateway prefix and the system
// resolver is pointed at the DNS address inside it.
const (
	TunName     = "stargate-tun"
	TunGateway4 = "198.18.0.1/30"
	TunDNS4     = "198.18.0.2"
	TunGateway6 = "fdfe:dcba:9876::1/126"
	TunDNS6     = "fdfe:dcba:9876::2"
)

// tunInbound renders Xray's native TUN inbound: routes, loop avoidance (outbounds
// bound to the physical interface) and, on Windows, leak protection.
func tunInbound(s store.Settings, sniff m, guardDNS bool) m {
	gw := []string{TunGateway4}
	routes := []string{"0.0.0.0/0"}
	dns := []string{TunDNS4}
	if s.TunIPv6 {
		gw = append(gw, TunGateway6)
		routes = append(routes, "::/0")
		dns = append(dns, TunDNS6)
	}
	set := m{"name": TunName, "mtu": 1500, "gateway": gw, "dns": dns,
		"autoSystemRoutingTable": routes, "autoOutboundsInterface": "auto"}
	if s.TunStrictOn() {
		// The "dns" guard blocks every port-53 packet that bypasses the TUN,
		// including Xray's own queries to the domestic DNS: only usable when
		// that resolver is queried over HTTPS.
		guard := []string{"misconfigtun"}
		if guardDNS {
			guard = []string{"dns", "misconfigtun"}
		}
		set["autoSystemWfpBlockLeak"] = guard
	}
	return m{"tag": TagTun, "protocol": "tun", "settings": set, "sniffing": sniff}
}

// LocalInbounds renders a user-defined SOCKS/HTTP/mixed inbound: one Xray
// inbound per listen address.
func LocalInbounds(ib *store.Inbound, sniff m) []any {
	var out []any
	for i, addr := range ib.Addrs() {
		in := localInbound(ib, sniff)
		in["listen"] = addr
		in["tag"] = InboundTags(ib)[i]
		out = append(out, in)
	}
	return out
}

func localInbound(ib *store.Inbound, sniff m) m {
	set := m{}
	auth := ib.User != ""
	switch ib.Protocol {
	case "http":
		if auth {
			set["accounts"] = []any{m{"user": ib.User, "pass": ib.Pass}}
		}
	default: // socks, mixed
		set["auth"], set["udp"] = "noauth", true
		if auth {
			set["auth"] = "password"
			set["accounts"] = []any{m{"user": ib.User, "pass": ib.Pass}}
		}
	}
	proto := ib.Protocol
	if proto == "" {
		proto = "mixed"
	}
	return m{"port": ib.Port, "protocol": proto, "settings": set, "sniffing": sniff}
}

// BuildProbe renders a config with one local SOCKS inbound per node (127.0.0.1:ports[i])
// routed to that node, used for real-latency tests. Nodes that fail to
// compile are returned in errs and get no inbound.
func BuildProbe(nodes []*node.Node, ports []int) ([]byte, map[string]error) {
	errs := map[string]error{}
	var ins, outs, rules []any
	for i, n := range nodes {
		tag := NodeTag(n.ID)
		ob, err := Outbound(n, tag)
		if err != nil {
			errs[n.ID] = err
			continue
		}
		inTag := "in-" + strconv.Itoa(i)
		ins = append(ins, m{"tag": inTag, "port": ports[i], "listen": "127.0.0.1", "protocol": "socks",
			"settings": m{"auth": "noauth", "udp": true, "ip": "127.0.0.1"}})
		outs = append(outs, ob)
		rules = append(rules, rule(target{"outboundTag": tag}, "inboundTag", []string{inTag}))
	}
	outs = append(outs, m{"tag": "block", "protocol": "blackhole"})
	cfg := m{"log": m{"loglevel": "error"}, "inbounds": ins, "outbounds": outs,
		"routing": m{"rules": rules}}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return b, errs
}

// Outbound renders one node as an Xray outbound with the given tag.
func Outbound(n *node.Node, tag string) (m, error) {
	p := n.Params
	o := m{"tag": tag}
	switch n.Protocol {
	case "vless":
		user := m{"id": p["id"], "encryption": orDefault(p["encryption"], "none")}
		if p["flow"] != "" {
			user["flow"] = p["flow"]
		}
		o["protocol"] = "vless"
		o["settings"] = m{"vnext": []any{m{"address": n.Address, "port": n.Port, "users": []any{user}}}}
	case "vmess":
		aid, _ := strconv.Atoi(p["aid"])
		o["protocol"] = "vmess"
		o["settings"] = m{"vnext": []any{m{"address": n.Address, "port": n.Port, "users": []any{
			m{"id": p["id"], "alterId": aid, "security": orDefault(p["scy"], "auto")}}}}}
	case "trojan":
		o["protocol"] = "trojan"
		o["settings"] = m{"servers": []any{m{"address": n.Address, "port": n.Port, "password": p["password"]}}}
	case "ss":
		o["protocol"] = "shadowsocks"
		o["settings"] = m{"servers": []any{m{"address": n.Address, "port": n.Port, "method": p["method"], "password": p["password"]}}}
	case "socks", "http":
		srv := m{"address": n.Address, "port": n.Port}
		if p["user"] != "" || p["password"] != "" {
			srv["users"] = []any{m{"user": p["user"], "pass": p["password"]}}
		}
		o["protocol"] = n.Protocol
		o["settings"] = m{"servers": []any{srv}}
	case "hysteria2":
		o["protocol"] = "hysteria"
		o["settings"] = m{"version": 2, "address": n.Address, "port": n.Port}
		ss := m{"network": "hysteria", "hysteriaSettings": m{"version": 2, "auth": p["password"]},
			"sockopt": m{"mark": OutboundMark}}
		ss["security"], ss["tlsSettings"] = "tls", tlsSettings(n)
		if p["obfs"] == "salamander" {
			ss["finalmask"] = m{"udp": []any{m{"type": "salamander", "settings": m{"password": p["obfsPassword"]}}}}
		} else if p["obfs"] != "" {
			return nil, fmt.Errorf("不支持的混淆 %q", p["obfs"])
		}
		o["streamSettings"] = ss
		return o, nil
	default:
		return nil, fmt.Errorf("不支持的协议 %q", n.Protocol)
	}
	ss, err := stream(n)
	if err != nil {
		return nil, err
	}
	o["streamSettings"] = ss
	return o, nil
}

func tlsSettings(n *node.Node) m {
	p := n.Params
	t := m{"serverName": orDefault(p["sni"], orDefault(p["host"], n.Address))}
	if p["fp"] != "" {
		t["fingerprint"] = p["fp"]
	}
	if p["alpn"] != "" {
		t["alpn"] = strings.Split(p["alpn"], ",")
	}
	// allowInsecure was removed from Xray; certificate pinning replaces it.
	if p["pcs"] != "" {
		t["pinnedPeerCertSha256"] = p["pcs"]
	}
	if p["vcn"] != "" {
		t["verifyPeerCertByName"] = p["vcn"]
	}
	return t
}

func stream(n *node.Node) (m, error) {
	p := n.Params
	network := orDefault(p["type"], "tcp")
	ss := m{"sockopt": m{"mark": OutboundMark}}
	switch network {
	case "tcp", "raw":
		ss["network"] = "raw"
		if p["headerType"] == "http" {
			req := m{"path": []string{orDefault(p["path"], "/")}}
			if p["host"] != "" {
				req["headers"] = m{"Host": strings.Split(p["host"], ",")}
			}
			ss["rawSettings"] = m{"header": m{"type": "http", "request": req}}
		}
	case "ws":
		ss["network"] = "ws"
		w := m{"path": orDefault(p["path"], "/")}
		if p["host"] != "" {
			w["host"] = p["host"]
		}
		ss["wsSettings"] = w
	case "grpc":
		ss["network"] = "grpc"
		g := m{"serviceName": p["serviceName"]}
		if p["mode"] == "multi" {
			g["multiMode"] = true
		}
		ss["grpcSettings"] = g
	case "httpupgrade":
		ss["network"] = "httpupgrade"
		ss["httpupgradeSettings"] = m{"path": orDefault(p["path"], "/"), "host": p["host"]}
	case "xhttp", "splithttp":
		ss["network"] = "xhttp"
		x := m{"path": orDefault(p["path"], "/"), "host": p["host"]}
		if p["mode"] != "" {
			x["mode"] = p["mode"]
		}
		ss["xhttpSettings"] = x
	default:
		return nil, fmt.Errorf("不支持的传输方式 %q", network)
	}
	switch p["security"] {
	case "tls":
		ss["security"] = "tls"
		ss["tlsSettings"] = tlsSettings(n)
	case "reality":
		ss["security"] = "reality"
		ss["realitySettings"] = m{"serverName": orDefault(p["sni"], n.Address), "fingerprint": orDefault(p["fp"], "chrome"),
			"publicKey": p["pbk"], "shortId": p["sid"], "spiderX": p["spx"]}
	case "", "none":
	default:
		return nil, fmt.Errorf("不支持的安全类型 %q", p["security"])
	}
	return ss, nil
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}
