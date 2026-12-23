package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"stargate/internal/compile/xray"
	"stargate/internal/service"
	"stargate/internal/store"
)

// This file holds the in-process API used by the desktop tray (client mode)
// and the endpoints only meaningful on a desktop.

// Outbound is one selectable exit (node or group) shown in the tray.
type Outbound struct {
	Target string // node ID or "group:<id>"
	Name   string
	Group  bool
}

// Snapshot is the state the tray renders.
type Snapshot struct {
	Status      service.Status
	Enabled     bool
	ProxyMode   string
	SysProxy    string // setting: set | clear | keep
	Active      string // ActiveNode
	ActiveGroup string // group ID when the exit is a group
	ActiveVia   string // label of the node that group currently uses
	ActiveNam   string
	Outbounds   []Outbound
	MoreNodes   int // nodes not listed (tray menus stay short)
	WebURL      string
	Tun         bool // setting
	Elevated    bool
	CanElevate  bool
	Speed       service.Speed
}

// TrayNodeLimit caps the nodes listed in the tray menu.
const TrayNodeLimit = 40

func (s *Server) Snapshot() Snapshot {
	snap := Snapshot{Status: s.Svc.Status(), Speed: s.Svc.Speed()}
	snap.Elevated, snap.CanElevate = snap.Status.Elevated, s.Elevate != nil
	s.St.View(func(d *store.Data) {
		set := d.Settings
		labels := nodeLabels(d)
		snap.Tun = set.Tun
		snap.Enabled, snap.ProxyMode, snap.SysProxy, snap.Active = set.Enabled, set.ProxyMode, set.SystemProxy, set.ActiveNode
		for _, g := range d.Groups {
			snap.Outbounds = append(snap.Outbounds, Outbound{Target: "group:" + g.ID, Name: g.Name, Group: true})
			if "group:"+g.ID == set.ActiveNode {
				snap.ActiveNam = g.Name
			}
		}
		n := 0
		for _, nd := range d.Nodes {
			if nd.ID == set.ActiveNode {
				snap.ActiveNam = labels[nd.ID]
			}
			if nd.Stale {
				continue
			}
			if n >= TrayNodeLimit && nd.ID != set.ActiveNode {
				snap.MoreNodes++
				continue
			}
			n++
			snap.Outbounds = append(snap.Outbounds, Outbound{Target: nd.ID, Name: labels[nd.ID]})
		}
		snap.WebURL = "http://" + loopbackHost(set.ClientListen())
		if gid, ok := strings.CutPrefix(set.ActiveNode, "group:"); ok {
			snap.ActiveGroup = gid
		}
	})
	// A group exit shows the node it is really using right now.
	if snap.ActiveGroup != "" {
		if id := s.groupCurrent(snap.ActiveGroup); id != "" {
			s.St.View(func(d *store.Data) { snap.ActiveVia = nodeLabels(d)[id] })
		}
	}
	return snap
}

// loopbackHost turns a listen address into one the local browser can open.
func loopbackHost(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// Relaunch restarts StarGate elevated (tray: "以管理员身份重新启动").
func (s *Server) Relaunch() error {
	if s.Elevate == nil {
		return errors.New("不支持提权重启")
	}
	return s.Elevate()
}

// SetEnabled starts or stops the proxy and remembers the choice.
func (s *Server) SetEnabled(on bool) error {
	_, err := s.setEnabled(on)(nil, nil)
	return err
}

// RestartService stops and starts the proxy service from scratch (Xray, TUN,
// system proxy), applying the stored configuration. For troubleshooting.
func (s *Server) RestartService() error {
	if err := s.Svc.Stop(); err != nil {
		return err
	}
	if err := s.Svc.Start(); err != nil {
		return err
	}
	return s.St.Update(func(d *store.Data) error { d.Settings.Enabled = true; return nil })
}

// SetProxyMode switches rule/gfwlist/global/direct immediately.
func (s *Server) SetProxyMode(mode string) error {
	switch mode {
	case store.ModeRule, store.ModeGFW, store.ModeGlobal, store.ModeDirect:
	default:
		return errors.New("未知的代理模式")
	}
	return s.quick(func(d *store.Data) error { d.Settings.ProxyMode = mode; return nil })
}

// SelectOutbound selects a node ID or "group:<id>" immediately.
func (s *Server) SelectOutbound(target string) error {
	return s.quick(func(d *store.Data) error {
		if gid, ok := strings.CutPrefix(target, "group:"); ok {
			if d.Group(gid) == nil {
				return notFound("节点组不存在")
			}
		} else if d.Node(target) == nil {
			return notFound("节点不存在")
		}
		d.Settings.ActiveNode = target
		return nil
	})
}

func (s *Server) quick(fn func(d *store.Data) error) error {
	out, err := s.mutateApply(fn)
	if err != nil {
		return err
	}
	if e, ok := out["reload_error"].(string); ok {
		return errors.New(e)
	}
	return nil
}

func (s *Server) setSystemProxy(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Mode    string `json:"mode"`
		Inbound string `json:"inbound"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.Svc.SetSystemProxyInbound(in.Mode, in.Inbound); err != nil {
		return nil, bad(err.Error())
	}
	return nil, nil
}

// ---- one-time auto login (tray "open management UI") ----

type autoTokens struct {
	mu sync.Mutex
	m  map[string]time.Time
}

// AutoLoginURL returns a URL that logs the local browser in once (valid for
// one minute, single use, loopback clients only).
func (s *Server) AutoLoginURL(base string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	t := hex.EncodeToString(b)
	s.auto.mu.Lock()
	if s.auto.m == nil {
		s.auto.m = map[string]time.Time{}
	}
	now := time.Now()
	for k, exp := range s.auto.m {
		if now.After(exp) {
			delete(s.auto.m, k)
		}
	}
	s.auto.m[t] = now.Add(time.Minute)
	s.auto.mu.Unlock()
	return base + "/api/auth/auto?t=" + t
}

func (s *Server) autoLogin(w http.ResponseWriter, r *http.Request) {
	t := r.URL.Query().Get("t")
	s.auto.mu.Lock()
	exp, ok := s.auto.m[t]
	delete(s.auto.m, t)
	s.auto.mu.Unlock()
	ip := net.ParseIP(clientIP(r))
	if !ok || t == "" || time.Now().After(exp) || ip == nil || !ip.IsLoopback() {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.Sessions.New(), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.Secure, MaxAge: int(s.Sessions.TTL() / time.Second)})
	http.Redirect(w, r, "/", http.StatusFound)
}

// groupCurrent returns the node a group is using right now: the pinned member
// of a failover group, or the balancer's pick for the other strategies
// (cached for a few seconds: it costs an Xray API call).
func (s *Server) groupCurrent(gid string) string {
	for _, st := range s.Svc.FailoverStatus() {
		if st.GroupID == gid {
			return st.Current
		}
	}
	if !s.Svc.Running() {
		return ""
	}
	s.curMu.Lock()
	defer s.curMu.Unlock()
	if c, ok := s.cur[gid]; ok && time.Since(c.at) < 8*time.Second {
		return c.node
	}
	node := ""
	if tags, err := s.Svc.BalancerSelects(xray.GroupTag(gid)); err == nil && len(tags) > 0 {
		node = strings.TrimPrefix(tags[0], "node-")
	}
	if s.cur == nil {
		s.cur = map[string]curNode{}
	}
	s.cur[gid] = curNode{node, time.Now()}
	return node
}

type curNode struct {
	node string
	at   time.Time
}
