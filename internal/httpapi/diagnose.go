package httpapi

import (
	"encoding/json"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"stargate/internal/elevate"
	"stargate/internal/store"
	"stargate/internal/version"
)

// diagnose returns a redacted bundle for troubleshooting (by a person or an
// AI without source access). It never contains node addresses, passwords,
// UUIDs, subscription URLs or the admin account.
func (s *Server) diagnose(w http.ResponseWriter, r *http.Request) (any, error) {
	nlog, _ := strconv.Atoi(r.URL.Query().Get("logs"))
	if nlog <= 0 {
		nlog = 80
	}
	if nlog > 500 {
		nlog = 500
	}
	out := map[string]any{
		"generated_at": time.Now().Format(time.RFC3339),
		"version":      version.Version,
		"platform":     runtime.GOOS + "/" + runtime.GOARCH,
		"elevated":     elevate.IsElevated(),
	}
	if st, err := s.status(w, r); err == nil {
		out["status"] = st
	}
	if ch, err := s.changes(w, r); err == nil {
		out["changes"] = ch
	}
	if dr, err := s.doctor(w, r); err == nil {
		out["doctor"] = dr
	}
	s.St.View(func(d *store.Data) {
		set := d.Settings
		out["settings"] = map[string]any{
			"run_mode": set.RunMode, "proxy_mode": set.ProxyMode, "dns": set.DNS, "remote_dns": set.RemoteDNS,
			"dns_hijack": set.DNSHijack, "ipv6_mode": set.IPv6Mode, "proxy_udp": set.ProxyUDP,
			"block_quic": set.BlockQUIC, "block_ads": set.BlockAds, "log_level": set.LogLevel,
			"system_proxy": set.SystemProxy, "sys_proxy_inbound": set.SysProxyInbound,
			"sys_proxy_custom_bypass": set.SysProxyBypass, "tun": set.TunOn(), "tun_strict": set.TunStrictOn(),
			"tun_ipv6": set.TunIPv6, "always_admin": set.AlwaysAdmin, "extra_bypass": set.ExtraBypass,
			"active": set.ActiveNode, "xray_bin": set.XrayBin, "asset_dir": set.AssetDir,
		}
		nodes := []map[string]any{}
		for _, n := range d.Nodes {
			item := map[string]any{"id": n.ID, "name": n.Name, "protocol": n.Protocol, "stale": n.Stale}
			if len(n.Tests) > 0 {
				item["tests"] = n.Tests
			}
			nodes = append(nodes, item)
		}
		out["nodes"] = nodes
		subs := []map[string]any{}
		for _, x := range d.Subscriptions {
			subs = append(subs, map[string]any{"name": x.Name, "updated": x.Updated, "last_error": x.LastError, "via_proxy": x.ViaProxy})
		}
		out["subscriptions"] = subs
		out["rules"] = d.Rules
		groups := []map[string]any{}
		for _, g := range d.Groups {
			groups = append(groups, map[string]any{"id": g.ID, "name": g.Name, "strategy": g.Strategy, "nodes": len(g.Nodes), "filter": g.Filter})
		}
		out["groups"] = groups
		ins := []map[string]any{}
		for _, ib := range d.Inbounds {
			ins = append(ins, map[string]any{"id": ib.ID, "name": ib.Name, "enabled": ib.Enabled, "protocol": ib.Protocol,
				"listen": ib.Addrs(), "port": ib.Port, "target": ib.Target, "auth": ib.User != ""})
		}
		out["inbounds"] = ins
		out["device_count"] = len(d.Devices)
	})
	// What Xray really runs: only routing and DNS (outbounds hold credentials).
	if raw := s.Svc.RunningConfig(); len(raw) > 0 {
		var cfg map[string]any
		if json.Unmarshal(raw, &cfg) == nil {
			run := map[string]any{"routing": cfg["routing"], "dns": cfg["dns"]}
			outs := []map[string]any{}
			if arr, ok := cfg["outbounds"].([]any); ok {
				for _, o := range arr {
					if m, ok := o.(map[string]any); ok {
						outs = append(outs, map[string]any{"tag": m["tag"], "protocol": m["protocol"]})
					}
				}
			}
			run["outbounds"] = outs
			out["running_config"] = run
		}
	}
	if t, _, _ := s.Svc.Traffic.Query(1, time.Now()); len(t) > 0 {
		items := map[string]any{}
		for tag, v := range t {
			items[tag] = map[string]int64{"up": v.Up, "down": v.Down}
		}
		out["traffic_today"] = items
	}
	out["speed"] = s.Svc.Speed()
	// Problems first: warnings/errors, then the latest lines.
	lines := s.Svc.Logs.Tail(2000)
	var problems []string
	for _, l := range lines {
		if strings.Contains(l, "[Warning]") || strings.Contains(l, "[Error]") || strings.Contains(l, "错误") || strings.Contains(l, "失败") {
			problems = append(problems, redactLine(l))
		}
	}
	if len(problems) > 40 {
		problems = problems[len(problems)-40:]
	}
	if len(lines) > nlog {
		lines = lines[len(lines)-nlog:]
	}
	recent := make([]string, len(lines))
	for i, l := range lines {
		recent[i] = redactLine(l)
	}
	out["log_problems"] = problems
	out["log_recent"] = recent
	return out, nil
}

// redactLine masks the parts of a log line that could identify credentials or
// the node server (URLs with query strings, share links).
func redactLine(l string) string {
	for _, p := range []string{"vless://", "vmess://", "trojan://", "ss://", "hysteria2://", "hy2://"} {
		if i := strings.Index(l, p); i >= 0 {
			l = l[:i] + p + "***"
		}
	}
	if i := strings.Index(l, "token="); i >= 0 {
		l = l[:i] + "token=***"
	}
	return l
}
