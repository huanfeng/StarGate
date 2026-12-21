package httpapi

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"stargate/internal/compile/xray"
	"stargate/internal/service"
	"stargate/internal/store"
)

// ---- groups ----

type groupView struct {
	*store.Group
	Members  []nodeView       `json:"members"`
	Active   bool             `json:"active"`
	Selected string           `json:"selected,omitempty"` // node ID currently chosen by the balancer
	Error    string           `json:"error,omitempty"`
	Failover *service.FOState `json:"failover,omitempty"` // live state while the group is in use
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []groupView{}
	var active string
	s.St.View(func(d *store.Data) {
		active = d.Settings.ActiveNode
		for _, g := range d.Groups {
			gc := *g
			v := groupView{Group: &gc, Members: []nodeView{}, Active: active == "group:"+g.ID}
			ids, err := xray.GroupMembers(g, d.Nodes)
			if err != nil {
				v.Error = err.Error()
			}
			for _, id := range ids {
				if n := d.Node(id); n != nil {
					v.Members = append(v.Members, toView(n, active))
				}
			}
			out = append(out, v)
		}
	})
	// The balancer only exists when the group is in use by the running config.
	if s.Svc.Running() {
		for i := range out {
			if out[i].Strategy == "failover" {
				continue
			}
			if tags, err := s.Svc.BalancerSelects(xray.GroupTag(out[i].ID)); err == nil && len(tags) > 0 {
				out[i].Selected = strings.TrimPrefix(tags[0], "node-")
			}
		}
		for _, st := range s.Svc.FailoverStatus() {
			for i := range out {
				if out[i].ID == st.GroupID {
					st := st
					out[i].Failover, out[i].Selected = &st, st.Current
				}
			}
		}
	}
	return out, nil
}

func validStrategy(s string) bool {
	return s == "leastPing" || s == "failover" || s == "random" || s == "roundRobin"
}

func (s *Server) saveGroup(w http.ResponseWriter, r *http.Request) (any, error) {
	var in store.Group
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, bad("请填写名称")
	}
	if in.Strategy == "" {
		in.Strategy = "leastPing"
	}
	if !validStrategy(in.Strategy) {
		return nil, bad("未知的策略")
	}
	if in.Strategy != "failover" {
		in.Check = nil
	} else if in.Check != nil {
		if in.Check.URL != "" {
			if u, err := url.Parse(in.Check.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, bad("检测地址必须是 http(s) URL")
			}
		}
		in.Check.URL = strings.TrimSpace(in.Check.URL)
	}
	if _, err := regexp.Compile(in.Filter); err != nil {
		return nil, bad("过滤表达式无效: " + err.Error())
	}
	if len(in.Nodes) == 0 && strings.TrimSpace(in.Filter) == "" {
		return nil, bad("请选择节点或填写过滤表达式")
	}
	id := r.PathValue("id")
	out, err := s.mutate(func(d *store.Data) error {
		for _, nid := range in.Nodes {
			if d.Node(nid) == nil {
				return bad("节点不存在: " + nid)
			}
		}
		if id == "" {
			in.ID = newID()
			d.Groups = append(d.Groups, &in)
			return nil
		}
		g := d.Group(id)
		if g == nil {
			return notFound("节点组不存在")
		}
		in.ID = id
		*g = in
		return nil
	})
	if err != nil {
		return nil, err
	}
	out["id"] = in.ID
	return out, nil
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	return s.mutate(func(d *store.Data) error {
		if d.Settings.ActiveNode == "group:"+id {
			return conflict("该节点组正在使用,请先选择其他节点")
		}
		for _, rl := range d.Rules {
			if rl.Target == "group:"+id {
				return conflict("规则「" + rl.Name + "」正在使用该节点组")
			}
		}
		for _, ib := range d.Inbounds {
			if ib.Target == "group:"+id {
				return conflict("代理入站「" + ib.Name + "」正在使用该节点组")
			}
		}
		for i, g := range d.Groups {
			if g.ID == id {
				d.Groups = append(d.Groups[:i], d.Groups[i+1:]...)
				return nil
			}
		}
		return notFound("节点组不存在")
	})
}

func (s *Server) selectGroup(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	return s.mutateApply(func(d *store.Data) error {
		if d.Group(id) == nil {
			return notFound("节点组不存在")
		}
		d.Settings.ActiveNode = "group:" + id
		return nil
	})
}

// ---- rules ----

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []*store.Rule{}
	s.St.View(func(d *store.Data) {
		for _, x := range d.Rules {
			c := *x
			out = append(out, &c)
		}
	})
	return out, nil
}

var portRe = regexp.MustCompile(`^\d{1,5}(-\d{1,5})?(,\d{1,5}(-\d{1,5})?)*$`)

func cleanList(in []string) []string {
	var out []string
	for _, v := range in {
		for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == ',' || r == ' ' }) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func validTarget(d *store.Data, t string) error {
	switch {
	case t == store.TargetProxy || t == store.TargetDirect || t == store.TargetBlock:
		return nil
	case strings.HasPrefix(t, "node:"):
		if d.Node(strings.TrimPrefix(t, "node:")) == nil {
			return fmt.Errorf("出口节点不存在")
		}
		return nil
	case strings.HasPrefix(t, "group:"):
		if d.Group(strings.TrimPrefix(t, "group:")) == nil {
			return fmt.Errorf("出口节点组不存在")
		}
		return nil
	}
	return fmt.Errorf("未知的出口 %q", t)
}

func validIPOrCIDR(v string) bool {
	if net.ParseIP(v) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(v)
	return err == nil
}

func normalizeRule(d *store.Data, x *store.Rule) error {
	x.Name = strings.TrimSpace(x.Name)
	if x.Name == "" {
		return bad("规则需要名称")
	}
	x.Domains, x.IPs, x.Sources, x.Protocol = cleanList(x.Domains), cleanList(x.IPs), cleanList(x.Sources), cleanList(x.Protocol)
	x.Process = cleanList(x.Process)
	if len(x.Process) > 0 && !d.Settings.IsClient() {
		return bad(fmt.Sprintf("规则「%s」:按应用(进程)分流只在客户端模式可用", x.Name))
	}
	x.Ports = strings.ReplaceAll(strings.TrimSpace(x.Ports), " ", "")
	if x.Ports != "" {
		if !portRe.MatchString(x.Ports) {
			return bad(fmt.Sprintf("规则「%s」端口格式无效(例: 443 或 1000-2000,8080)", x.Name))
		}
		for _, p := range strings.FieldsFunc(x.Ports, func(r rune) bool { return r == ',' || r == '-' }) {
			if n, _ := strconv.Atoi(p); n < 1 || n > 65535 {
				return bad(fmt.Sprintf("规则「%s」端口超出范围", x.Name))
			}
		}
	}
	for _, ip := range x.IPs {
		if !strings.HasPrefix(ip, "geoip:") && !validIPOrCIDR(ip) {
			return bad(fmt.Sprintf("规则「%s」IP 无效: %s", x.Name, ip))
		}
	}
	for _, ip := range x.Sources {
		if !validIPOrCIDR(ip) {
			return bad(fmt.Sprintf("规则「%s」来源地址无效: %s", x.Name, ip))
		}
	}
	for _, dm := range x.Domains {
		if strings.HasPrefix(dm, "regexp:") {
			if _, err := regexp.Compile(strings.TrimPrefix(dm, "regexp:")); err != nil {
				return bad(fmt.Sprintf("规则「%s」正则无效: %s", x.Name, dm))
			}
		}
	}
	for _, p := range x.Protocol {
		if p != "http" && p != "tls" && p != "quic" && p != "bittorrent" {
			return bad(fmt.Sprintf("规则「%s」协议只能是 http/tls/quic/bittorrent", x.Name))
		}
	}
	if x.Network != "" && x.Network != "tcp" && x.Network != "udp" {
		return bad("网络类型只能是 tcp 或 udp")
	}
	if len(x.Domains)+len(x.IPs)+len(x.Sources)+len(x.Protocol)+len(x.Process) == 0 && x.Ports == "" && x.Network == "" {
		return bad(fmt.Sprintf("规则「%s」至少需要一个匹配条件", x.Name))
	}
	if err := validTarget(d, x.Target); err != nil {
		return bad(fmt.Sprintf("规则「%s」: %v", x.Name, err))
	}
	if x.ID == "" {
		x.ID = newID()
	}
	return nil
}

// putRules replaces the whole ordered rule list.
func (s *Server) putRules(w http.ResponseWriter, r *http.Request) (any, error) {
	var in []*store.Rule
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.mutate(func(d *store.Data) error {
		for _, x := range in {
			if err := normalizeRule(d, x); err != nil {
				return err
			}
		}
		d.Rules = in
		return nil
	})
}

// ---- devices ----

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []*store.Device{}
	s.St.View(func(d *store.Data) {
		for _, x := range d.Devices {
			c := *x
			out = append(out, &c)
		}
	})
	return out, nil
}

func (s *Server) putDevices(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Devices     []*store.Device `json:"devices"`
		DefaultMode string          `json:"default_mode"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.DefaultMode != "proxy" && in.DefaultMode != "direct" {
		return nil, bad("默认模式只能是 proxy 或 direct")
	}
	seen := map[string]bool{}
	for _, x := range in.Devices {
		x.Name, x.Addr = strings.TrimSpace(x.Name), strings.TrimSpace(x.Addr)
		if !validIPOrCIDR(x.Addr) {
			return nil, bad("设备地址需为 IP 或网段(IPv4/IPv6): " + x.Addr)
		}
		switch x.Mode {
		case "proxy", "direct", "global", "block":
		default:
			return nil, bad("未知的设备模式: " + x.Mode)
		}
		if seen[x.Addr] {
			return nil, bad("设备地址重复: " + x.Addr)
		}
		seen[x.Addr] = true
		if x.ID == "" {
			x.ID = newID()
		}
	}
	return s.mutate(func(d *store.Data) error {
		d.Devices = in.Devices
		d.Settings.DefaultDeviceMode = in.DefaultMode
		return nil
	})
}

func validCIDR4(v string) bool {
	ip, _, err := net.ParseCIDR(v)
	return err == nil && ip.To4() != nil
}

// ---- failover ----

func (s *Server) failoverEvents(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"events": s.Svc.FailoverEvents(), "groups": s.Svc.FailoverStatus()}, nil
}

func (s *Server) failoverCheck(w http.ResponseWriter, r *http.Request) (any, error) {
	return nil, s.Svc.FailoverCheck(r.PathValue("id"))
}

func (s *Server) failoverSwitch(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Node string `json:"node"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Svc.FailoverSwitch(r.PathValue("id"), in.Node)
}
