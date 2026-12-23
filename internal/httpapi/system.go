package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"stargate/internal/elevate"
	"stargate/internal/sysproxy"
	"strconv"
	"strings"
	"sync"
	"time"

	"stargate/internal/compile/xray"
	"stargate/internal/core"
	"stargate/internal/probe"
	"stargate/internal/service"
	"stargate/internal/socks"
	"stargate/internal/store"
	"stargate/internal/version"
)

// ---- settings ----

type settingsView struct {
	ProxyMode     string   `json:"proxy_mode"`
	DNS           string   `json:"dns"`
	RemoteDNS     string   `json:"remote_dns"`
	DNSHijack     bool     `json:"dns_hijack"`
	TProxyPort    int      `json:"tproxy_port"`
	BlockAds      bool     `json:"block_ads"`
	BlockQUIC     bool     `json:"block_quic"`
	ProxyUDP      bool     `json:"proxy_udp"`
	XrayBin       string   `json:"xray_bin"`
	AssetDir      string   `json:"asset_dir"`
	ExtraBypass   []string `json:"extra_bypass"`
	TestURL       string   `json:"test_url"`
	SpeedURL      string   `json:"speed_url"`
	IPv6Mode      string   `json:"ipv6_mode"`
	IPv6RA        bool     `json:"ipv6_ra"`
	Interface     string   `json:"interface"`
	DetectedIface string   `json:"detected_interface,omitempty"`
	LANPrefixes6  []string `json:"lan_prefixes6,omitempty"`
	LogLevel      string   `json:"log_level"`
	GeoBase       string   `json:"geo_base"`
	XrayBase      string   `json:"xray_base"`
	RunMode       string   `json:"run_mode"`
	ClientOnly    bool     `json:"client_only"` // platform has no gateway mode (Windows)
	SystemProxy   string   `json:"system_proxy"`
	SysBypass     string   `json:"sys_proxy_bypass"`
	SysLoopback   bool     `json:"sys_proxy_loopback"`
	SysLAN        bool     `json:"sys_proxy_lan"`
	SysLoopbackL  string   `json:"sys_proxy_loopback_list"`
	SysLANL       string   `json:"sys_proxy_lan_list"`
	SysInbound    string   `json:"sys_proxy_inbound"`
	AlwaysAdmin   bool     `json:"always_admin"`
	Tun           bool     `json:"tun"`
	TunIPv6       bool     `json:"tun_ipv6"`
	TunStrict     bool     `json:"tun_strict"`
	NoAccessLog   bool     `json:"no_access_log"`
	Elevated      bool     `json:"elevated"`
	SysProxyOK    bool     `json:"system_proxy_supported"`
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var v settingsView
	s.St.View(func(d *store.Data) {
		x := d.Settings
		v = settingsView{ProxyMode: x.ProxyMode, DNS: x.DNS, RemoteDNS: x.RemoteDNS, DNSHijack: x.DNSHijack,
			TProxyPort: x.TProxyPort, BlockAds: x.BlockAds, BlockQUIC: x.BlockQUIC, ProxyUDP: x.ProxyUDP,
			XrayBin: x.XrayBin, AssetDir: x.AssetDir, ExtraBypass: x.ExtraBypass,
			TestURL: x.TestURL, SpeedURL: x.SpeedURL, IPv6Mode: x.IPv6Mode, IPv6RA: x.IPv6RA, Interface: x.Interface, LogLevel: x.LogLevel, GeoBase: x.GeoBase, XrayBase: x.XrayBase,
			RunMode: x.RunMode, ClientOnly: store.ClientOnly, SystemProxy: x.SystemProxy, SysProxyOK: sysproxy.Supported(),
			SysBypass: x.SysProxyBypass, SysLoopback: !x.SysProxyNoLoopback, SysLAN: !x.SysProxyNoLAN,
			SysLoopbackL: sysproxy.LoopbackBypass, SysLANL: sysproxy.LANBypass, AlwaysAdmin: x.AlwaysAdmin,
			Tun: x.Tun, TunIPv6: x.TunIPv6, TunStrict: x.TunStrictOn(), NoAccessLog: x.NoAccessLog, Elevated: elevate.IsElevated()}
		if v.ExtraBypass == nil {
			v.ExtraBypass = []string{}
		}
	})
	s.St.View(func(d *store.Data) {
		if ib := d.ProxyInbound(); ib != nil {
			v.SysInbound = ib.ID
		}
	})
	v.DetectedIface = service.NetInfo.DefaultIface()
	iface := v.Interface
	if iface == "" {
		iface = v.DetectedIface
	}
	v.LANPrefixes6 = service.NetInfo.Prefixes(iface)
	return v, nil
}

// validDNS accepts "223.5.5.5", "1.2.3.4:53", "localhost" and
// tcp:// https:// (+local) URLs with a host.
func validDNS(v string) bool {
	if v == "localhost" {
		return true
	}
	if strings.Contains(v, "://") {
		u, err := url.Parse(v)
		if err != nil || u.Hostname() == "" {
			return false
		}
		switch u.Scheme {
		case "tcp", "tcp+local", "https", "https+local", "quic+local":
			return true
		}
		return false
	}
	if net.ParseIP(v) != nil {
		return true
	}
	h, _, err := net.SplitHostPort(v)
	return err == nil && net.ParseIP(h) != nil
}

// dnsAddrProblem rejects literal DNS addresses that can never answer
// (multicast, unspecified, reserved): usually a typo like 225.5.5.5 for
// 223.5.5.5.
func dnsAddrProblem(v string) string {
	host := v
	if strings.Contains(v, "://") {
		if u, err := url.Parse(v); err == nil {
			host = u.Hostname()
		}
	} else if h, _, err := net.SplitHostPort(v); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	if ip.IsMulticast() || ip.IsUnspecified() || ip.Equal(net.IPv4bcast) || (ip.To4() != nil && ip.To4()[0] >= 240) {
		return host + " 不是可用的单播地址,请确认是否输错(AliDNS 是 223.5.5.5,DNSPod 是 119.29.29.29)"
	}
	return ""
}

func validHTTPURL(v string) bool {
	u, err := url.Parse(v)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var in settingsView
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.DNS, in.RemoteDNS = strings.TrimSpace(in.DNS), strings.TrimSpace(in.RemoteDNS)
	switch in.ProxyMode {
	case store.ModeRule, store.ModeGFW, store.ModeGlobal, store.ModeDirect:
	default:
		return nil, bad("未知的代理模式")
	}
	if !validDNS(in.DNS) {
		return nil, bad("国内 DNS 格式无效(例: 223.5.5.5 或 https://223.5.5.5/dns-query)")
	}
	if !validDNS(in.RemoteDNS) {
		return nil, bad("远程 DNS 格式无效(例: https://1.1.1.1/dns-query 或 tcp://8.8.8.8)")
	}
	for _, v := range []string{in.DNS, in.RemoteDNS} {
		if msg := dnsAddrProblem(v); msg != "" {
			return nil, bad("DNS 地址无效: " + msg)
		}
	}
	if in.TProxyPort < 1024 || in.TProxyPort > 65535 {
		return nil, bad("TPROXY 端口应在 1024-65535")
	}
	if in.XrayBin == "" || in.AssetDir == "" {
		return nil, bad("Xray 路径与 geodata 目录不能为空")
	}
	switch in.LogLevel {
	case "debug", "info", "warning", "error", "none":
	default:
		return nil, bad("日志级别无效")
	}
	if in.SpeedURL == "" {
		in.SpeedURL = store.DefaultSpeedURL
	}
	switch in.IPv6Mode {
	case "ipv4", "tproxy", "off":
	case "":
		in.IPv6Mode = "ipv4"
	default:
		return nil, bad("未知的 IPv6 模式")
	}
	in.Interface = strings.TrimSpace(in.Interface)
	if in.Interface != "" {
		if _, err := net.InterfaceByName(in.Interface); err != nil {
			return nil, bad("网卡不存在: " + in.Interface)
		}
	}
	if !validHTTPURL(in.TestURL) || !validHTTPURL(in.SpeedURL) || !validHTTPURL(in.GeoBase) || !validHTTPURL(in.XrayBase) {
		return nil, bad("测速地址与下载地址必须是 http(s) 链接")
	}
	switch in.RunMode {
	case store.RunGateway:
		if store.ClientOnly {
			return nil, bad("当前系统只支持客户端模式")
		}
	case store.RunClient:
	case "":
		in.RunMode = store.DefaultRunMode
	default:
		return nil, bad("未知的运行模式")
	}
	switch in.SystemProxy {
	case "set", "clear", "keep":
	case "":
		in.SystemProxy = "set"
	default:
		return nil, bad("未知的系统代理模式")
	}
	if in.Tun && in.RunMode != store.RunClient {
		return nil, bad("TUN 模式只在客户端模式下可用")
	}
	for _, c := range in.ExtraBypass {
		if _, _, err := net.ParseCIDR(c); err != nil {
			return nil, bad(fmt.Sprintf("无效的 CIDR: %s", c))
		}
	}
	return s.mutate(func(d *store.Data) error {
		x := &d.Settings
		ports := map[int]string{x.APIPort: "API", x.HelperPort: "内部代理", x.DNSPort: "DNS 劫持", in.TProxyPort: "TPROXY"}
		if len(ports) != 4 {
			return bad("TPROXY 端口与内部端口冲突")
		}
		for _, ib := range d.Inbounds {
			if what, ok := ports[ib.Port]; ok && ib.Enabled {
				return bad("代理入站「" + ib.Name + "」的端口与 " + what + " 端口冲突")
			}
		}
		x.ProxyMode, x.DNS, x.RemoteDNS, x.DNSHijack = in.ProxyMode, in.DNS, in.RemoteDNS, in.DNSHijack
		x.TProxyPort, x.BlockAds, x.BlockQUIC, x.ProxyUDP = in.TProxyPort, in.BlockAds, in.BlockQUIC, in.ProxyUDP
		x.XrayBin, x.AssetDir, x.ExtraBypass = in.XrayBin, in.AssetDir, in.ExtraBypass
		x.SpeedURL = in.SpeedURL
		x.RunMode, x.SystemProxy = in.RunMode, in.SystemProxy
		x.Tun, x.TunIPv6, x.NoAccessLog = in.Tun, in.TunIPv6, in.NoAccessLog
		strict := in.TunStrict
		if strict {
			x.TunStrict = nil
		} else {
			x.TunStrict = &strict
		}
		x.SysProxyNoLoopback, x.SysProxyNoLAN, x.AlwaysAdmin = !in.SysLoopback, !in.SysLAN, in.AlwaysAdmin
		if in.SysInbound != "" {
			x.SysProxyInbound = in.SysInbound
		}
		x.SysProxyBypass = strings.Trim(strings.Join(strings.Fields(strings.ReplaceAll(in.SysBypass, "\n", ";")), ""), ";")
		d.Migrate() // client mode needs a local proxy inbound
		if x.IsClient() {
			ok := false
			for _, ib := range d.Inbounds {
				ok = ok || ib.ID == x.SysProxyInbound && ib.ProxyCapable()
			}
			if !ok {
				return bad("系统代理入口必须是一个启用的「SOCKS5 + HTTP」或「HTTP」入站")
			}
		}
		x.IPv6Mode, x.IPv6RA, x.Interface = in.IPv6Mode, in.IPv6RA, in.Interface
		x.TestURL, x.LogLevel, x.GeoBase, x.XrayBase = in.TestURL, in.LogLevel, strings.TrimRight(in.GeoBase, "/"), strings.TrimRight(in.XrayBase, "/")
		return nil
	})
}

// ---- stats ----

type statItem struct {
	Tag  string `json:"tag"`
	Name string `json:"name"`
	Sub  string `json:"sub,omitempty"` // node: subscription name
	Kind string `json:"kind"`          // node | direct | block | dns | inbound
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) (any, error) {
	raw, err := s.Svc.Stats()
	if err != nil {
		return nil, err
	}
	names, subs := map[string]string{}, map[string]string{}
	inNames := map[string]string{xray.TagTProxy: "透明代理", xray.TagDNSIn: "DNS 劫持", xray.TagHelper: "StarGate 内部"}
	s.St.View(func(d *store.Data) {
		for id, l := range d.NodeLabels() {
			names[xray.NodeTag(id)], subs[xray.NodeTag(id)] = l.Short(), l.Tag
		}
		for _, ib := range d.Inbounds {
			for _, t := range xray.InboundTags(ib) {
				inNames[t] = "入站 " + ib.Name
			}
		}
	})
	outs, ins := []statItem{}, []statItem{}
	var proxy, direct statItem
	for key, v := range raw {
		dir, tag, _ := strings.Cut(key, ">>>")
		if dir == "inbound" {
			if tag == xray.TagAPI {
				continue
			}
			ins = append(ins, statItem{Tag: tag, Name: inNames[tag], Kind: "inbound", Up: v.Up, Down: v.Down})
			continue
		}
		it := statItem{Tag: tag, Up: v.Up, Down: v.Down}
		switch {
		case strings.HasPrefix(tag, "node-"):
			it.Kind, it.Name, it.Sub = "node", names[tag], subs[tag]
			if it.Name == "" {
				it.Name = "(已删除的节点)"
			}
			proxy.Up += v.Up
			proxy.Down += v.Down
		case tag == "direct":
			it.Kind, it.Name = "direct", "直连"
			direct.Up, direct.Down = v.Up, v.Down
		case tag == "block":
			it.Kind, it.Name = "block", "阻断"
		default:
			it.Kind, it.Name = "dns", "DNS"
		}
		outs = append(outs, it)
	}
	// Equal traffic (e.g. all zero) must keep a stable order: input comes from a map.
	sort.Slice(outs, func(i, j int) bool {
		a, b := outs[i], outs[j]
		if ta, tb := a.Up+a.Down, b.Up+b.Down; ta != tb {
			return ta > tb
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Tag < b.Tag
	})
	sort.Slice(ins, func(i, j int) bool { return ins[i].Tag < ins[j].Tag })
	return map[string]any{"running": s.Svc.Running(), "time": time.Now().UnixMilli(),
		"proxy":     map[string]int64{"up": proxy.Up, "down": proxy.Down},
		"direct":    map[string]int64{"up": direct.Up, "down": direct.Down},
		"outbounds": outs, "inbounds": ins}, nil
}

// ---- connectivity ----

type checkItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Group  string `json:"group"` // 直连 | 代理
	Via    string `json:"via"`   // proxy | direct
	Method string `json:"method"`
}

type checkResult struct {
	ID     string `json:"id"`
	Ms     int    `json:"ms,omitempty"`
	Err    string `json:"error,omitempty"`
	Detail string `json:"detail,omitempty"`
}

const udpCheckTarget = "8.8.8.8:53"

func (s *Server) checkItems() []checkItem {
	var dns string
	s.St.View(func(d *store.Data) { dns = d.Settings.DNS })
	return []checkItem{
		{"dns-direct", "国内 DNS", "直连", "direct", "网关向国内 DNS " + dns + " 发送 UDP 查询 www.baidu.com,检查解析服务是否可用"},
		{"baidu", "百度", "直连", "direct", "网关直连访问 https://www.baidu.com,检查本地网络与国内出口"},
		{"taobao", "淘宝", "直连", "direct", "网关直连访问 https://www.taobao.com"},
		{"ip-direct", "直连出口 IP", "直连", "direct", "直连访问 Cloudflare trace,显示运营商出口 IP 与地区"},
		{"google", "Google", "代理", "proxy", "经当前节点/节点组访问 https://www.google.com/generate_204(期望 HTTP 204)"},
		{"youtube", "YouTube", "代理", "proxy", "经当前节点/节点组访问 https://www.youtube.com"},
		{"github", "GitHub", "代理", "proxy", "经当前节点/节点组访问 https://github.com"},
		{"udp", "UDP 转发", "代理", "proxy", "经当前节点向 " + udpCheckTarget + " 发送 UDP DNS 查询,检查节点是否支持 UDP(游戏/语音/QUIC 依赖)"},
		{"ip-proxy", "代理出口 IP", "代理", "proxy", "经当前节点访问 Cloudflare trace,显示节点出口 IP 与地区"},
	}
}

func (s *Server) listChecks(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"items": s.checkItems(), "running": s.Svc.Running()}, nil
}

var checkURLs = map[string]string{
	"baidu": "https://www.baidu.com/", "taobao": "https://www.taobao.com/",
	"google": "https://www.google.com/generate_204", "youtube": "https://www.youtube.com/", "github": "https://github.com/",
}

func (s *Server) runCheck(ctx context.Context, it checkItem) checkResult {
	out := checkResult{ID: it.ID}
	proxy := ""
	if it.Via == "proxy" {
		if !s.Svc.Running() {
			out.Err = "透明代理未启用"
			return out
		}
		proxy = s.Svc.HelperAddr()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var res probe.Result
	switch it.ID {
	case "dns-direct":
		var dns string
		s.St.View(func(d *store.Data) { dns = d.Settings.DNS })
		if strings.Contains(dns, "://") || dns == "localhost" {
			out.Err = "该 DNS 格式不支持 UDP 检测"
			return out
		}
		res = probe.DNSDirect(ctx, dns, "www.baidu.com", 4*time.Second)
	case "udp":
		res = probe.UDPThrough(ctx, proxy, udpCheckTarget, 6*time.Second)
	case "ip-direct", "ip-proxy":
		res, out.Detail = probe.Trace(ctx, proxy, 8*time.Second)
	default:
		var code int
		res, code = probe.HTTPCheck(ctx, proxy, checkURLs[it.ID], 8*time.Second)
		if code > 0 {
			out.Detail = "HTTP " + strconv.Itoa(code)
		}
	}
	out.Ms, out.Err = res.Ms, res.Err
	return out
}

// connectivity runs one check ({"id": ...}) or all of them (empty body).
// Proxy checks go through StarGate's helper inbound, which always uses the
// active node/group; direct checks run from the gateway itself.
func (s *Server) connectivity(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	_ = decode(r, &in)
	items := s.checkItems()
	if in.ID != "" {
		for _, it := range items {
			if it.ID == in.ID {
				return s.runCheck(r.Context(), it), nil
			}
		}
		return nil, notFound("未知的检测项")
	}
	out := make([]checkResult, len(items))
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func() { defer wg.Done(); out[i] = s.runCheck(r.Context(), it) }()
	}
	wg.Wait()
	return out, nil
}

// ---- core / geodata ----

func (s *Server) coreStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	var set store.Settings
	s.St.View(func(d *store.Data) { set = d.Settings })
	st := core.GetStatus(set.XrayBin, set.AssetDir)
	geo := []core.GeoDetail{}
	for _, f := range core.GeoFiles {
		geo = append(geo, core.Geo(set.AssetDir, f))
	}
	jobs := map[string]*Job{}
	for _, c := range coreComponents {
		if j := s.jobs.get("core:" + c); j != nil {
			jobs[c] = j
		}
	}
	return map[string]any{"xray": map[string]any{"path": st.XrayPath, "version": st.XrayVersion, "managed": st.Managed},
		"geo": geo, "jobs": jobs, "running": s.Svc.Running(), "stargate_version": version.Version,
		"geo_base": set.GeoBase, "xray_base": set.XrayBase, "asset_dir": set.AssetDir}, nil
}

var coreComponents = []string{"xray", "geoip.dat", "geosite.dat"}

func validComponent(c string) bool {
	for _, x := range coreComponents {
		if x == c {
			return true
		}
	}
	return false
}

// downloadClient goes through the proxy when it is running (GitHub is often
// unreachable directly), otherwise direct.
func (s *Server) downloadClient(timeout time.Duration) (*http.Client, string) {
	if s.Svc.Running() {
		return socks.HTTPClient(s.Svc.HelperAddr(), timeout), "经代理"
	}
	return socks.DirectClient(timeout), "直连"
}

// checkCore looks up the latest version of one component on its mirror.
func (s *Server) checkCore(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Component string `json:"component"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !validComponent(in.Component) {
		return nil, bad("未知的组件")
	}
	var set store.Settings
	s.St.View(func(d *store.Data) { set = d.Settings })
	cl, via := s.downloadClient(20 * time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if in.Component == "xray" {
		res, err := core.CheckXray(ctx, cl, set.XrayBase, set.XrayBin)
		if err != nil {
			return nil, fmt.Errorf("检查失败(%s): %w", via, err)
		}
		return map[string]any{"remote": res, "via": via}, nil
	}
	res, err := core.CheckGeo(ctx, cl, set.GeoBase, set.AssetDir, in.Component)
	if err != nil {
		return nil, fmt.Errorf("检查失败(%s): %w", via, err)
	}
	return map[string]any{"remote": res, "via": via}, nil
}

// verifyWith runs "xray -test" on the current configuration using another
// binary and/or asset dir (skipped when nothing is selected yet).
func (s *Server) verifyWith(bin, assetDir string) error {
	var set store.Settings
	var cfg []byte
	var err error
	s.St.View(func(d *store.Data) {
		set = d.Settings
		cfg, err = xray.Build(xray.FromData(d))
	})
	if errors.Is(err, xray.ErrNoSelection) {
		return nil
	}
	if err != nil {
		return err
	}
	if bin != "" {
		set.XrayBin = bin
	}
	if assetDir != "" {
		set.AssetDir = assetDir
	}
	if err := s.Svc.Validate(cfg, set); err != nil {
		return errors.New(xrayErrLine(err.Error()))
	}
	return nil
}

// updateCore starts a background update of one component; progress is
// reported in GET /api/core "jobs".
func (s *Server) updateCore(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Component string `json:"component"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !validComponent(in.Component) {
		return nil, bad("未知的组件")
	}
	return s.startCoreJob(in.Component)
}

// startCoreJob downloads, verifies and installs one component in the background.
func (s *Server) startCoreJob(component string) (Job, error) {
	var set store.Settings
	s.St.View(func(d *store.Data) { set = d.Settings })
	label := "更新 " + component
	if component == "xray" {
		label = "更新 Xray 内核"
	}
	return s.jobs.start("core:"+component, label, 0, 15*time.Minute, func(ctx context.Context, p *progress) (string, error) {
		s.updateMu.Lock() // one install at a time (they share the asset dir / restart)
		defer s.updateMu.Unlock()
		cl, via := s.downloadClient(12 * time.Minute)
		pr := func(stage string, n, total int64) {
			p.set(func(j *Job) { j.Stage, j.Bytes, j.Size = stage, n, total })
		}
		var msg string
		if component == "xray" {
			old, _ := core.Version(set.XrayBin)
			ver, err := core.UpdateXrayP(ctx, cl, set.XrayBase, set.XrayBin, func(bin string) error { return s.verifyWith(bin, "") }, pr)
			if err != nil {
				return "", fmt.Errorf("%s(%s)", err.Error(), via)
			}
			if ver == old {
				return "已是最新版本 " + ver, nil
			}
			msg = fmt.Sprintf("已从 %s 更新到 %s(%s)", old, ver, via)
		} else {
			notes, err := core.UpdateGeoFile(ctx, cl, set.GeoBase, set.AssetDir, component,
				func(dir string) error { return s.verifyWith("", dir) }, pr)
			if err != nil {
				return "", fmt.Errorf("%s(%s)", err.Error(), via)
			}
			msg = "已更新(" + via + "):" + strings.Join(notes, ",")
		}
		s.Svc.Logs.Logf(component + " " + msg)
		if s.Svc.Running() {
			pr("重启 Xray", 0, -1)
			if err := s.Svc.Restart(); err != nil {
				return msg, fmt.Errorf("已安装,但重启 Xray 失败: %w", err)
			}
			msg += ",Xray 已重启"
		}
		return msg, nil
	})
}

// waitJob blocks until a job finishes (or ctx ends).
func (s *Server) waitJob(ctx context.Context, key string) *Job {
	for {
		j := s.jobs.get(key)
		if j == nil || !j.Running {
			return j
		}
		select {
		case <-ctx.Done():
			return j
		case <-time.After(time.Second):
		}
	}
}

func (s *Server) geoCategories(w http.ResponseWriter, r *http.Request) (any, error) {
	name := r.URL.Query().Get("file")
	if name != "geoip.dat" && name != "geosite.dat" {
		return nil, bad("未知的文件")
	}
	var dir string
	s.St.View(func(d *store.Data) { dir = d.Settings.AssetDir })
	cats, err := core.GeoCategories(dir, name)
	if err != nil {
		return nil, bad("读取失败: " + err.Error())
	}
	return cats, nil
}

// ---- backup / restore ----

type backupFile struct {
	Format        string                     `json:"stargate_backup"`
	Legacy        string                     `json:"pgm_backup,omitempty"` // backups made before the rename
	Version       string                     `json:"version"`
	Created       string                     `json:"created"`
	Settings      store.Settings             `json:"settings"`
	Nodes         json.RawMessage            `json:"nodes"`
	Subscriptions []*store.Subscription      `json:"subscriptions"`
	Rules         []*store.Rule              `json:"rules"`
	Groups        []*store.Group             `json:"groups"`
	Devices       []*store.Device            `json:"devices"`
	Inbounds      []*store.Inbound           `json:"inbounds,omitempty"`
	Schedules     map[string]*store.Schedule `json:"schedules,omitempty"`
}

// backup exports everything except the admin account. It contains node
// credentials and subscription tokens; the UI says so.
func (s *Server) backup(w http.ResponseWriter, r *http.Request) (any, error) {
	var b backupFile
	s.St.View(func(d *store.Data) {
		nodes, _ := json.Marshal(d.Nodes)
		b = backupFile{Format: "1", Version: version.Version, Created: time.Now().Format(time.RFC3339), Settings: d.Settings,
			Nodes: nodes, Subscriptions: d.Subscriptions, Rules: d.Rules, Groups: d.Groups, Devices: d.Devices,
			Inbounds: d.Inbounds, Schedules: d.Schedules}
	})
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="stargate-backup-%s.json"`, time.Now().Format("20060102-150405")))
	return b, nil
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request) (any, error) {
	var b backupFile
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if b.Format != "1" && b.Legacy != "1" {
		return nil, bad("不是 StarGate 备份文件")
	}
	var d store.Data
	if err := json.Unmarshal(b.Nodes, &d.Nodes); err != nil {
		return nil, bad("备份中的节点数据无效")
	}
	return s.mutate(func(cur *store.Data) error {
		set := b.Settings
		// Machine-local values stay as they are on this host.
		local := cur.Settings
		set.XrayBin, set.AssetDir, set.RuntimeDir, set.WebListen = local.XrayBin, local.AssetDir, local.RuntimeDir, local.WebListen
		set.WebHTTPPort = local.WebHTTPPort
		set.Mark, set.Table, set.Interface, set.Enabled = local.Mark, local.Table, local.Interface, local.Enabled
		set.Normalize()
		cur.Settings = set
		cur.Nodes, cur.Subscriptions, cur.Rules, cur.Groups, cur.Devices = d.Nodes, b.Subscriptions, b.Rules, b.Groups, b.Devices
		cur.Inbounds = b.Inbounds
		if b.Schedules != nil {
			cur.Schedules = b.Schedules
		}
		cur.Migrate() // backups of older versions carry mixed_port / sub_refresh_hours
		return nil
	})
}
