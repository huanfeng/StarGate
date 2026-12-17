package httpapi

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"pgm/internal/store"
)

func (s *Server) listInbounds(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []*store.Inbound{}
	s.St.View(func(d *store.Data) { out = append(out, d.Inbounds...) })
	return out, nil
}

// systemPorts are ports PGM itself uses (cannot be taken by an inbound).
func systemPorts(set store.Settings) map[int]string {
	p := map[int]string{set.APIPort: "Xray API", set.HelperPort: "PGM 内部代理", set.TProxyPort: "TPROXY"}
	if set.DNSHijack {
		p[set.DNSPort] = "DNS 劫持"
	}
	if _, ps, err := net.SplitHostPort(set.WebListen); err == nil {
		if n, _ := strconv.Atoi(ps); n > 0 {
			p[n] = "Web 管理界面"
		}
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
		if x.Listen == "" {
			x.Listen = "0.0.0.0"
		}
		if net.ParseIP(x.Listen) == nil {
			return bad(fmt.Sprintf("「%s」监听地址必须是 IP(如 0.0.0.0 或 127.0.0.1)", x.Name))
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
