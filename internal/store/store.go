// Package store persists StarGate state. Phase 1 uses a single JSON file with atomic
// writes; the Store API is small so it can be swapped for SQLite later.
package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"stargate/internal/node"
)

type Subscription struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	UserAgent string `json:"user_agent,omitempty"`
	Updated   string `json:"updated,omitempty"`
	LastError string `json:"last_error,omitempty"`
	// Exclude drops nodes whose name matches this regular expression
	// (e.g. "过期|剩余|官网" to remove info entries).
	Exclude string `json:"exclude,omitempty"`
	// ViaProxy fetches the subscription through the running proxy.
	ViaProxy bool `json:"via_proxy,omitempty"`
	// Upload/Download/Total/Expire come from the Subscription-Userinfo header.
	Upload   int64 `json:"upload,omitempty"`
	Download int64 `json:"download,omitempty"`
	Total    int64 `json:"total,omitempty"`
	Expire   int64 `json:"expire,omitempty"` // unix seconds
}

// Outbound targets used by rules, devices and the proxy mode.
const (
	TargetProxy  = "proxy"  // the active node or group
	TargetDirect = "direct" // freedom
	TargetBlock  = "block"  // blackhole
	// "node:<id>" and "group:<id>" select a specific node or balancer group.
)

// Rule is one custom routing rule. Every non-empty matcher must match
// (Xray semantics); entries inside one matcher are OR-ed.
type Rule struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Domains  []string `json:"domains,omitempty"`  // geosite:xx, domain:, full:, keyword:, regexp:, or plain
	IPs      []string `json:"ips,omitempty"`      // CIDR, IP or geoip:xx
	Ports    string   `json:"ports,omitempty"`    // "443", "1000-2000,8080"
	Network  string   `json:"network,omitempty"`  // "", "tcp", "udp"
	Protocol []string `json:"protocol,omitempty"` // sniffed: http, tls, quic, bittorrent
	Sources  []string `json:"sources,omitempty"`  // client IP/CIDR
	Process  []string `json:"process,omitempty"`  // client mode: process names, e.g. "chrome.exe"
	Target   string   `json:"target"`
}

// Group is a set of nodes used as one exit. Nodes is ordered: for the
// "failover" strategy the order is the priority (first = preferred).
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Nodes lists node IDs explicitly, in order; Filter (regex on node name)
	// appends matching nodes dynamically, so it keeps working across sub refreshes.
	Nodes  []string `json:"nodes,omitempty"`
	Filter string   `json:"filter,omitempty"`
	// Strategy: leastPing (lowest latency), failover (priority order, switch
	// when the current node is down), roundRobin / random (load balancing).
	Strategy string `json:"strategy"`
	// Check configures the health check of a failover group.
	Check *FailoverCheck `json:"check,omitempty"`
}

// FailoverCheck is the health-check policy of a failover group. Zero values
// mean the defaults (see Norm).
type FailoverCheck struct {
	URL        string `json:"url,omitempty"`      // fetched through the node; default Settings.TestURL
	Interval   int    `json:"interval,omitempty"` // seconds between checks of the current node (30)
	Timeout    int    `json:"timeout,omitempty"`  // seconds per check (8)
	Fails      int    `json:"fails,omitempty"`    // consecutive failures before switching (3)
	NoFailback bool   `json:"no_failback,omitempty"`
	Cooldown   int    `json:"cooldown,omitempty"` // seconds before switching back to a preferred node (300)
}

// Norm fills defaults and clamps the values.
func (c FailoverCheck) Norm(testURL string) FailoverCheck {
	if c.URL == "" {
		c.URL = testURL
	}
	if c.URL == "" {
		c.URL = "https://www.gstatic.com/generate_204"
	}
	clamp := func(v, def, lo, hi int) int {
		if v == 0 {
			return def
		}
		return min(max(v, lo), hi)
	}
	c.Interval = clamp(c.Interval, 30, 5, 3600)
	c.Timeout = clamp(c.Timeout, 8, 2, 60)
	c.Fails = clamp(c.Fails, 3, 1, 20)
	c.Cooldown = clamp(c.Cooldown, 300, 0, 86400)
	return c
}

// Device is an access-control entry for LAN clients.
type Device struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Addr    string `json:"addr"` // IPv4 or CIDR
	Mode    string `json:"mode"` // proxy (follow rules) | direct | global | block
	Enabled bool   `json:"enabled"`
}

const (
	ModeRule   = "rule"    // bypass mainland China
	ModeGFW    = "gfwlist" // only GFW-listed domains via proxy
	ModeGlobal = "global"  // everything via proxy
	ModeDirect = "direct"  // nothing via proxy (rules still apply)
)

type Settings struct {
	Interface  string `json:"interface"`   // LAN interface, informational/doctor
	TProxyPort int    `json:"tproxy_port"` // dokodemo-door port
	Mark       int    `json:"mark"`        // fwmark for TPROXY
	Table      int    `json:"table"`       // policy routing table
	DNS        string `json:"dns"`         // domestic/direct DNS (SmartDNS / router / 223.5.5.5)
	ActiveNode string `json:"active_node"` // node ID or "group:<id>"
	BlockAds   bool   `json:"block_ads"`   // geosite:category-ads-all -> block
	Enabled    bool   `json:"enabled"`     // transparent proxy switch
	XrayBin    string `json:"xray_bin"`    // path to xray
	AssetDir   string `json:"asset_dir"`   // geoip.dat / geosite.dat directory
	RuntimeDir string `json:"runtime_dir"` // generated configs
	ProxyUDP   bool   `json:"proxy_udp"`   // TPROXY UDP as well
	WebListen  string `json:"web_listen"`
	// WebHTTPPort redirects to the HTTPS UI in gateway mode (nil = 80, 0 = off).
	WebHTTPPort *int     `json:"web_http_port,omitempty"`
	ExtraBypass []string `json:"extra_bypass,omitempty"` // additional CIDRs never intercepted
	// SubRefreshHours is the automatic subscription refresh interval; 0 = off.
	SubRefreshHours int `json:"sub_refresh_hours,omitempty"`

	ProxyMode string `json:"proxy_mode,omitempty"` // rule | gfwlist | global | direct
	// RemoteDNS resolves proxied domains through the proxy (anti-pollution),
	// e.g. "https://1.1.1.1/dns-query", "tcp://8.8.8.8" or "8.8.8.8".
	RemoteDNS string `json:"remote_dns,omitempty"`
	// DNSHijack redirects LAN clients' DNS queries (port 53) that pass the
	// gateway, and queries sent to the gateway itself, into Xray's DNS.
	DNSHijack bool `json:"dns_hijack,omitempty"`
	DNSPort   int  `json:"dns_port,omitempty"` // internal dokodemo port for hijacked DNS
	BlockQUIC bool `json:"block_quic,omitempty"`
	// DefaultDeviceMode applies to clients without a Device entry:
	// "proxy" (follow rules) or "direct" (whitelist mode).
	DefaultDeviceMode string `json:"default_device_mode,omitempty"`

	// LAN proxy inbound (SOCKS5 + HTTP on one "mixed" port); 0 = off.
	MixedPort   int    `json:"mixed_port,omitempty"`
	MixedListen string `json:"mixed_listen,omitempty"`
	MixedUser   string `json:"mixed_user,omitempty"`
	MixedPass   string `json:"mixed_pass,omitempty"`

	// IPv6Mode: "ipv4" (default: IPv6 is not intercepted; proxied domains get
	// no AAAA from StarGate's DNS so clients use IPv4 for them), "tproxy" (IPv6
	// transparent proxy for traffic routed to StarGate) or "off" (no filtering).
	IPv6Mode string `json:"ipv6_mode,omitempty"`
	// IPv6RA makes StarGate announce itself as the IPv6 default router on the
	// LAN (tproxy mode), so clients route IPv6 through it.
	IPv6RA bool `json:"ipv6_ra,omitempty"`

	// Internal ports bound on 127.0.0.1.
	APIPort    int `json:"api_port,omitempty"`    // Xray API (stats, balancer info)
	ProbePort  int `json:"probe_port,omitempty"`  // first of the loopback ports used to health-check failover members
	HelperPort int `json:"helper_port,omitempty"` // SOCKS5 used by StarGate itself (forced via proxy)

	TestURL  string `json:"test_url,omitempty"`  // URL for real-latency tests
	SpeedURL string `json:"speed_url,omitempty"` // download URL for node speed tests
	LogLevel string `json:"log_level,omitempty"` // xray log level
	// RunMode: "gateway" (transparent proxy side gateway, Linux) or "client"
	// (desktop: local SOCKS/HTTP inbounds + system proxy, like v2rayN).
	RunMode string `json:"run_mode,omitempty"`
	// SystemProxy (client mode): "set" (point the OS proxy at StarGate while
	// running, restore on stop), "clear" (remove it) or "keep" (leave alone).
	SystemProxy string `json:"system_proxy,omitempty"`
	// SysProxyBypass holds the user's OWN extra OS proxy exceptions
	// ("a;b;*.c"). They are added to the built-in groups below, never replace
	// them.
	SysProxyBypass string `json:"sys_proxy_bypass,omitempty"`
	// Built-in exception groups (on by default): loopback / private LAN.
	SysProxyNoLoopback bool `json:"sys_proxy_no_loopback,omitempty"`
	SysProxyNoLAN      bool `json:"sys_proxy_no_lan,omitempty"`
	// SysProxyInbound is the ID of the inbound the OS proxy points at.
	SysProxyInbound string `json:"sys_proxy_inbound,omitempty"`
	// AlwaysAdmin (Windows client): always run elevated, so TUN can be
	// toggled at any time.
	AlwaysAdmin bool `json:"always_admin,omitempty"`
	// NoAccessLog turns off Xray's access log (no connection list).
	NoAccessLog bool `json:"no_access_log,omitempty"`
	// Tun (client mode): capture all traffic of the machine through an Xray
	// TUN adapter, in addition to the local proxy ports. Needs admin rights.
	Tun     bool `json:"tun,omitempty"`
	TunIPv6 bool `json:"tun_ipv6,omitempty"` // also route IPv6 into the TUN
	// TunStrict (Windows, default on): block DNS/traffic leaking around the
	// TUN with WFP filters; nil = default.
	TunStrict *bool `json:"tun_strict,omitempty"`
	// GeoBase / XrayBase override the download prefixes (mirrors).
	GeoBase  string `json:"geo_base,omitempty"`
	XrayBase string `json:"xray_base,omitempty"`
}

// Auth is the single admin account. Only a salted PBKDF2 hash is stored.
type Auth struct {
	Username string `json:"username"`
	Hash     string `json:"hash"` // base64 PBKDF2-SHA256
	Salt     string `json:"salt"`
	Iter     int    `json:"iter"`
}

// Inbound is a local proxy service (SOCKS5 / HTTP / both on one port) offered
// to other devices or applications. Target picks the exit: "" follows the
// routing rules like the transparent proxy, otherwise proxy|direct|node:<id>|group:<id>.
type Inbound struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Protocol string `json:"protocol"` // mixed | socks | http
	Listen   string `json:"listen"`   // primary address (= Listens[0])
	// Listens are all addresses the inbound listens on (default: loopback
	// only, because inbounds usually have no authentication).
	Listens []string `json:"listens,omitempty"`
	Port    int      `json:"port"`
	User    string   `json:"user,omitempty"`
	Pass    string   `json:"pass,omitempty"`
	Target  string   `json:"target,omitempty"`
	// Split applies the routing rules (LAN/CN direct, ad block, custom rules)
	// to this inbound too, with "proxy" meaning Target. Only for proxy exits.
	Split bool `json:"split,omitempty"`
}

// Addrs returns the addresses the inbound listens on (never empty).
func (ib *Inbound) Addrs() []string {
	if len(ib.Listens) > 0 {
		return ib.Listens
	}
	if ib.Listen != "" {
		return []string{ib.Listen}
	}
	return []string{"127.0.0.1"}
}

// Schedule describes when a periodic task runs.
type Schedule struct {
	Enabled bool   `json:"enabled"`
	Kind    string `json:"kind"`              // interval | daily | weekly
	Hours   int    `json:"hours,omitempty"`   // interval
	At      string `json:"at,omitempty"`      // "HH:MM" for daily/weekly
	Weekday int    `json:"weekday,omitempty"` // 0 = Sunday, weekly
}

// TaskState is the outcome of the last run of a scheduled task.
type TaskState struct {
	LastRun int64  `json:"last_run,omitempty"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// Scheduled task names.
const (
	TaskSubs = "subs"
	TaskGeo  = "geo"
	TaskXray = "xray"
)

type Data struct {
	Auth          Auth                  `json:"auth"`
	Settings      Settings              `json:"settings"`
	Nodes         []*node.Node          `json:"nodes"`
	Subscriptions []*Subscription       `json:"subscriptions"`
	Rules         []*Rule               `json:"rules"`
	Groups        []*Group              `json:"groups"`
	Devices       []*Device             `json:"devices"`
	Inbounds      []*Inbound            `json:"inbounds"`
	Schedules     map[string]*Schedule  `json:"schedules,omitempty"`
	Tasks         map[string]*TaskState `json:"tasks,omitempty"`
	Notify        Notify                `json:"notify"`
}

const (
	DefaultGeoBase  = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download"
	DefaultXrayBase = "https://github.com/XTLS/Xray-core/releases/latest/download"
	DefaultSpeedURL = "https://speed.cloudflare.com/__down?bytes=50000000"
)

// migrate converts settings of older versions.
func (d *Data) Migrate() {
	set := &d.Settings
	if set.RunMode == RunClient && len(d.Inbounds) == 0 {
		// A desktop client needs a local proxy port for the system proxy.
		d.Inbounds = append(d.Inbounds, &Inbound{ID: "local", Name: "本机代理", Enabled: true, Protocol: "mixed",
			Listen: "127.0.0.1", Port: 10809})
	}
	if set.MixedPort > 0 && len(d.Inbounds) == 0 {
		d.Inbounds = append(d.Inbounds, &Inbound{ID: "mixed", Name: "局域网代理", Enabled: true, Protocol: "mixed",
			Listen: set.MixedListen, Port: set.MixedPort, User: set.MixedUser, Pass: set.MixedPass})
	}
	set.MixedPort, set.MixedUser, set.MixedPass = 0, "", ""
	if set.RunMode == RunClient && set.SysProxyInbound == "" {
		if ib := d.ProxyInbound(); ib != nil {
			set.SysProxyInbound = ib.ID
		}
	}
	if d.Schedules == nil {
		d.Schedules = map[string]*Schedule{}
	}
	if set.SubRefreshHours > 0 && d.Schedules[TaskSubs] == nil {
		d.Schedules[TaskSubs] = &Schedule{Enabled: true, Kind: "interval", Hours: set.SubRefreshHours}
	}
	set.SubRefreshHours = 0
}

// Schedule returns the schedule of a task (disabled default when unset).
func (d *Data) Schedule(name string) Schedule {
	if s := d.Schedules[name]; s != nil {
		return *s
	}
	return Schedule{Kind: "daily", At: "04:00"}
}

// Clone returns a deep copy (via JSON; all fields are serialisable).
func (d *Data) Clone() *Data {
	b, _ := json.Marshal(d)
	var c Data
	_ = json.Unmarshal(b, &c)
	return &c
}

// DefaultWebListen is the gateway's HTTPS management address.
const DefaultWebListen = "0.0.0.0:443"

// ClientListen is the plain-HTTP address of the UI in client mode, which does
// not use the gateway's HTTPS default.
func (s *Settings) ClientListen() string {
	if s.WebListen == DefaultWebListen {
		return "0.0.0.0:8080"
	}
	return s.WebListen
}

// HTTPPort is the redirect port of the management UI (0 = disabled).
func (s *Settings) HTTPPort() int {
	if s.WebHTTPPort == nil {
		return 80
	}
	return *s.WebHTTPPort
}

// migrateWeb moves installs still on the old plain-HTTP default to HTTPS 443.
// WebHTTPPort marks migrated data, so a later choice of 8080 is kept.
func (s *Settings) migrateWeb() {
	if s.RunMode != RunGateway || s.WebHTTPPort != nil {
		return
	}
	if s.WebListen == "0.0.0.0:8080" {
		s.WebListen = DefaultWebListen
	}
	port := 80
	s.WebHTTPPort = &port
}

func Defaults() Settings {
	s := Settings{TProxyPort: 12345, Mark: 1, Table: 100, DNS: "223.5.5.5", XrayBin: "/opt/stargate/xray/current/xray",
		AssetDir: "/opt/stargate/xray", RuntimeDir: "/run/stargate", WebListen: DefaultWebListen, ProxyUDP: true, BlockAds: false}
	platformDefaults(&s)
	s.Normalize()
	return s
}

// Normalize fills settings added in later versions with their defaults.
func (s *Settings) Normalize() {
	def := func(p *string, v string) {
		if strings.TrimSpace(*p) == "" {
			*p = v
		}
	}
	defInt := func(p *int, v int) {
		if *p == 0 {
			*p = v
		}
	}
	def(&s.RunMode, DefaultRunMode)
	if !ClientOnly && s.RunMode != RunClient {
		s.RunMode = RunGateway
	}
	if ClientOnly {
		s.RunMode = RunClient
	}
	def(&s.SystemProxy, "set")
	def(&s.ProxyMode, ModeRule)
	def(&s.IPv6Mode, "ipv4")
	def(&s.RemoteDNS, "https://1.1.1.1/dns-query")
	def(&s.DefaultDeviceMode, "proxy")
	def(&s.MixedListen, "127.0.0.1")
	def(&s.TestURL, "https://www.gstatic.com/generate_204")
	def(&s.SpeedURL, DefaultSpeedURL)
	def(&s.LogLevel, "warning")
	def(&s.GeoBase, DefaultGeoBase)
	def(&s.XrayBase, DefaultXrayBase)
	defInt(&s.DNSPort, 15353)
	defInt(&s.APIPort, 10085)
	defInt(&s.HelperPort, 10808)
	defInt(&s.ProbePort, 10900)
}

type Store struct {
	mu   sync.Mutex
	path string
	D    Data
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, D: Data{Settings: Defaults()}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		s.D.Migrate()
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.D); err != nil {
		return nil, err
	}
	s.D.Settings.Normalize()
	s.D.Settings.migrateWeb()
	s.D.Notify.Norm()
	for _, n := range s.D.Nodes {
		n.MigrateLatency()
	}
	s.D.Migrate()
	return s, nil
}

func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

// View runs fn with a consistent read lock on the data.
func (s *Store) View(fn func(d *Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.D)
}

// Update runs fn under the lock and persists the result if fn returns nil.
func (s *Store) Update(fn func(d *Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.D); err != nil {
		return err
	}
	return s.saveLocked()
}

// Mutate changes the data in memory only; call Save later to persist (used
// for frequent, low-value updates such as streaming test results).
func (s *Store) Mutate(fn func(d *Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.D)
}

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(s.D, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Path is the state file location.
func (s *Store) Path() string { return s.path }

func (s *Store) Node(id string) *node.Node { return s.D.Node(id) }

func (d *Data) Node(id string) *node.Node {
	for _, n := range d.Nodes {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func (d *Data) Group(id string) *Group {
	for _, g := range d.Groups {
		if g.ID == id {
			return g
		}
	}
	return nil
}

// ReferencedNodes returns node IDs used directly by the active selection,
// groups or rules. Nodes matched only by a group filter are not included:
// they are picked dynamically and may disappear.
func (d *Data) ReferencedNodes() map[string]bool {
	ref := map[string]bool{d.Settings.ActiveNode: true}
	for _, g := range d.Groups {
		for _, id := range g.Nodes {
			ref[id] = true
		}
	}
	for _, r := range d.Rules {
		if id, ok := strings.CutPrefix(r.Target, "node:"); ok {
			ref[id] = true
		}
	}
	for _, in := range d.Inbounds {
		if id, ok := strings.CutPrefix(in.Target, "node:"); ok {
			ref[id] = true
		}
	}
	return ref
}

// MergeSubscription aligns fetched nodes with existing ones by ID (stable key):
// existing nodes keep their ID/latency, missing ones are marked Stale, new
// ones are appended.
func (s *Store) MergeSubscription(subID string, fetched []*node.Node) (added, stale int) {
	return s.D.MergeSubscription(subID, fetched)
}

func (d *Data) MergeSubscription(subID string, fetched []*node.Node) (added, stale int) {
	have := map[string]*node.Node{}
	for _, n := range d.Nodes {
		if n.SubscriptionID == subID {
			have[n.ID] = n
			n.Stale = true
		}
	}
	for _, f := range fetched {
		if old, ok := have[f.ID]; ok {
			old.Name, old.Params, old.Stale = f.Name, f.Params, false
			continue
		}
		if d.Node(f.ID) != nil { // same server already present (manual or other sub)
			continue
		}
		f.SubscriptionID = subID
		d.Nodes = append(d.Nodes, f)
		added++
	}
	for _, n := range have {
		if n.Stale {
			stale++
		}
	}
	return
}

// PruneStale deletes stale nodes of a subscription that nothing references.
// Referenced stale nodes are kept (and shown as stale) so the running config
// never loses its outbound silently.
func (d *Data) PruneStale(subID string) (removed int) {
	ref := d.ReferencedNodes()
	out := d.Nodes[:0]
	for _, n := range d.Nodes {
		if n.SubscriptionID == subID && n.Stale && !ref[n.ID] {
			removed++
			continue
		}
		out = append(out, n)
	}
	d.Nodes = out
	return
}
