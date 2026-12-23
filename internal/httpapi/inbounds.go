package httpapi

import (
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"stargate/internal/store"
)

func (s *Server) listInbounds(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []*store.Inbound{}
	s.St.View(func(d *store.Data) { out = append(out, d.Inbounds...) })
	return out, nil
}

const webPortName, httpPortName = "Web 管理界面", "HTTP 跳转"

// systemPorts are ports StarGate itself uses (cannot be taken by an inbound).
func systemPorts(set store.Settings) map[int]string {
	p := map[int]string{set.APIPort: "Xray API", set.HelperPort: "StarGate 内部代理", set.TProxyPort: "TPROXY"}
	if set.DNSHijack {
		p[set.DNSPort] = "DNS 劫持"
	}
	if _, ps, err := net.SplitHostPort(set.WebListen); err == nil {
		if n, _ := strconv.Atoi(ps); n > 0 {
			p[n] = webPortName
		}
	}
	if n := set.HTTPPort(); n > 0 && !set.IsClient() {
		p[n] = httpPortName
	}
	return p
}

// checkInbounds validates a full inbound list against the data it will live in.
func checkInbounds(d *store.Data, list []*store.Inbound) error {
	used := systemPorts(d.Settings)
	names := map[string]bool{}
	for _, x := range list {
		x.Name, x.Listen, x.User = strings.TrimSpace(x.Name), strings.TrimSpace(x.Listen), strings.TrimSpace(x.User)
		if x.Name == "" {
			x.Name = x.Protocol + " " + strconv.Itoa(x.Port)
		}
		if names[x.Name] {
			return bad("入站名称重复: " + x.Name)
		}
		names[x.Name] = true
		switch x.Protocol {
		case "mixed", "socks", "http":
		default:
			return bad("未知的入站协议: " + x.Protocol)
		}
		if err := normalizeListens(x); err != nil {
			return err
		}
		if x.Port < 1 || x.Port > 65535 {
			return bad(fmt.Sprintf("「%s」端口应在 1-65535", x.Name))
		}
		if x.User != "" && x.Pass == "" {
			return bad(fmt.Sprintf("「%s」设置了用户名时必须设置密码", x.Name))
		}
		if x.User == "" {
			x.Pass = ""
		}
		if x.Target != "" {
			if err := validTarget(d, x.Target); err != nil {
				return bad(fmt.Sprintf("「%s」: %s", x.Name, err.Error()))
			}
		}
		if !x.Enabled {
			continue
		}
		if what, ok := used[x.Port]; ok {
			return bad(fmt.Sprintf("「%s」的端口 %d 与 %s 冲突", x.Name, x.Port, what))
		}
		used[x.Port] = "入站「" + x.Name + "」"
	}
	return nil
}

func (s *Server) putInbounds(w http.ResponseWriter, r *http.Request) (any, error) {
	var in []*store.Inbound
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.mutate(func(d *store.Data) error {
		for _, x := range in {
			if x.ID == "" {
				x.ID = newID()
			}
		}
		if err := checkInbounds(d, in); err != nil {
			return err
		}
		if sid := d.Settings.SysProxyInbound; d.Settings.IsClient() && sid != "" {
			var found *store.Inbound
			for _, x := range in {
				if x.ID == sid {
					found = x
				}
			}
			if found == nil || !found.ProxyCapable() {
				return bad("这个入站是系统代理的入口,不能删除、停用或改成 SOCKS5:请先在「系统代理」处改选其他入口")
			}
		}
		d.Inbounds = in
		return nil
	})
}

// normalizeListens cleans x.Listens (falling back to the legacy single Listen,
// then to loopback) and keeps x.Listen = the first address.
func normalizeListens(x *store.Inbound) error {
	var list []string
	seen := map[string]bool{}
	add := func(a string) error {
		a = strings.TrimSpace(a)
		if a == "" {
			return nil
		}
		ip := net.ParseIP(a)
		if ip == nil {
			return bad(fmt.Sprintf("「%s」监听地址必须是 IP(如 127.0.0.1、192.168.1.30)", x.Name))
		}
		a = ip.String()
		if !seen[a] {
			seen[a] = true
			list = append(list, a)
		}
		return nil
	}
	for _, a := range x.Listens {
		if err := add(a); err != nil {
			return err
		}
	}
	if len(list) == 0 {
		if err := add(x.Listen); err != nil {
			return err
		}
	}
	if len(list) == 0 {
		list = []string{"127.0.0.1"}
	}
	// a wildcard already covers every specific address of its family
	for _, w := range list {
		ip := net.ParseIP(w)
		if !ip.IsUnspecified() {
			continue
		}
		for _, o := range list {
			oip := net.ParseIP(o)
			if o != w && (oip.To4() != nil) == (ip.To4() != nil) {
				return bad(fmt.Sprintf("「%s」已监听全部地址 %s,不能再同时选择具体地址 %s", x.Name, w, o))
			}
		}
	}
	x.Listens, x.Listen = list, list[0]
	return nil
}

type netAddr struct {
	Addr  string `json:"addr"`
	Iface string `json:"iface"`
	Kind  string `json:"kind"` // loopback | lan | other
}

// netAddrs lists the machine's usable IP addresses (for choosing the listen
// addresses of an inbound).
func (s *Server) netAddrs(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []netAddr{}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.IsLinkLocalUnicast() || ipn.IP.IsLinkLocalMulticast() {
				continue
			}
			kind := "other"
			switch {
			case ipn.IP.IsLoopback():
				kind = "loopback"
			case ipn.IP.IsPrivate():
				kind = "lan"
			}
			out = append(out, netAddr{Addr: ipn.IP.String(), Iface: ifc.Name, Kind: kind})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		rank := map[string]int{"loopback": 0, "lan": 1, "other": 2}
		if out[i].Kind != out[j].Kind {
			return rank[out[i].Kind] < rank[out[j].Kind]
		}
		return out[i].Addr < out[j].Addr
	})
	return map[string]any{"addrs": out}, nil
}
