// Package httpapi serves the JSON API and the embedded SPA.
package httpapi

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"stargate/internal/notify"
	"strconv"
	"strings"
	"sync"
	"time"

	"stargate/internal/auth"
	"stargate/internal/compile/xray"
	"stargate/internal/doctor"
	"stargate/internal/gateway"
	"stargate/internal/selfupdate"
	"stargate/internal/service"
	"stargate/internal/store"
	"stargate/internal/version"
)

//go:embed all:static
var webAssets embed.FS

const cookieName = "stargate_session"

type Server struct {
	St        *store.Store
	Svc       *service.Service
	GW        *gateway.Gateway
	Sessions  *auth.Sessions
	Limiter   *auth.Limiter
	AllowWeak bool
	Web       WebControl // nil = ports cannot be changed here
	Secure    bool       // set Secure on cookies (when served over HTTPS)

	routes []string // registered patterns (for /api/spec)

	refreshMu sync.Mutex
	updateMu  sync.Mutex
	jobs      jobs
	sched     scheduler
	auto      autoTokens
	curMu     sync.Mutex
	cur       map[string]curNode
	// Desktop marks the desktop client: no account, long-lived persistent
	// sessions, and the login page tells the user to re-enter from the tray.
	Desktop bool
	// Elevate relaunches the process with administrator rights (desktop client).
	Elevate func() error
	// Restart starts the (updated) program again and exits (desktop client).
	Restart func() error
	release *selfupdate.Release // last check, guarded by curMu
}

func New(st *store.Store, svc *service.Service, gw *gateway.Gateway, allowWeak bool) *Server {
	return &Server{St: st, Svc: svc, GW: gw, Sessions: auth.NewSessions(7 * 24 * time.Hour),
		Limiter: auth.NewLimiter(8, 10*time.Minute), AllowWeak: allowWeak}
}

// Lifetimes of a password login: default, and with "stay signed in".
const (
	shortSession    = 12 * time.Hour
	rememberSession = 30 * 24 * time.Hour
)

type apiErr struct {
	code int
	msg  string
}

func (e apiErr) Error() string  { return e.msg }
func bad(msg string) error      { return apiErr{http.StatusBadRequest, msg} }
func conflict(msg string) error { return apiErr{http.StatusConflict, msg} }
func notFound(msg string) error { return apiErr{http.StatusNotFound, msg} }

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

func (s *Server) json(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := h(w, r)
		if err != nil {
			code := http.StatusInternalServerError
			var ae apiErr
			if errors.As(err, &ae) {
				code = ae.code
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return bad("请求格式错误")
	}
	return nil
}

// Handler builds the full router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes = nil
	api := func(pattern string, h handler) {
		s.routes = append(s.routes, pattern)
		mux.Handle(pattern, s.guard(s.json(h)))
	}
	open := func(pattern string, h http.Handler) {
		s.routes = append(s.routes, pattern)
		mux.Handle(pattern, h)
	}

	open("POST /api/auth/login", s.csrf(s.json(s.login)))
	open("GET /healthz", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	open("GET /api/auth/auto", http.HandlerFunc(s.autoLogin))
	open("GET /api/auth/info", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"desktop": s.Desktop, "version": version.Version})
	}))
	open("GET /api/guide", http.HandlerFunc(s.guide))
	open("GET /api/spec", http.HandlerFunc(s.spec))
	api("GET /api/diagnose", s.diagnose)
	api("POST /api/auth/logout", s.logout)
	api("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var u string
		s.St.View(func(d *store.Data) { u = d.Auth.Username })
		return map[string]any{"username": u, "allow_weak": s.AllowWeak}, nil
	})
	api("PUT /api/auth/account", s.changeAccount)

	api("GET /api/status", s.status)
	api("POST /api/proxy/enable", s.setEnabled(true))
	api("POST /api/proxy/disable", s.setEnabled(false))
	api("POST /api/proxy/restart", func(http.ResponseWriter, *http.Request) (any, error) {
		_ = s.Svc.Stop()
		if err := s.Svc.Start(); err != nil {
			return nil, err
		}
		return nil, nil
	})
	api("PUT /api/mode", s.setMode)
	api("PUT /api/system-proxy", s.setSystemProxy)
	api("GET /api/changes", s.changes)
	api("POST /api/apply", s.apply)
	api("POST /api/revert", s.revert)

	api("GET /api/nodes", s.listNodes)
	api("POST /api/nodes", s.createNode)
	api("POST /api/nodes/import", s.importNodes)
	api("POST /api/nodes/test", s.testNodes)
	api("GET /api/nodes/test", s.testStatus)
	api("POST /api/nodes/test/cancel", s.testCancel)
	api("POST /api/nodes/delete", s.deleteNodes)
	api("GET /api/nodes/{id}", s.getNode)
	api("PUT /api/nodes/{id}", s.updateNode)
	api("DELETE /api/nodes/{id}", s.deleteNode)
	api("POST /api/nodes/{id}/select", s.selectNode)
	api("GET /api/nodes/{id}/link", s.nodeLink)
	api("POST /api/nodes/{id}/pin", s.fetchPin)

	api("GET /api/groups", s.listGroups)
	api("POST /api/groups", s.saveGroup)
	api("PUT /api/groups/{id}", s.saveGroup)
	api("DELETE /api/groups/{id}", s.deleteGroup)
	api("POST /api/groups/{id}/select", s.selectGroup)
	api("POST /api/service/restart", func(w http.ResponseWriter, r *http.Request) (any, error) { return nil, s.RestartService() })
	api("GET /api/netaddrs", s.netAddrs)
	api("GET /api/notify", s.getNotify)
	api("PUT /api/notify", s.putNotify)
	api("GET /api/notify/status", s.notifyStatus)
	api("POST /api/notify/test", s.testNotify)
	api("POST /api/notify/clear", s.clearNotifyQueue)
	api("GET /api/failover", s.failoverEvents)
	api("POST /api/groups/{id}/check", s.failoverCheck)
	api("POST /api/groups/{id}/switch", s.failoverSwitch)

	api("GET /api/rules", s.listRules)
	api("PUT /api/rules", s.putRules)
	api("GET /api/inbounds", s.listInbounds)
	api("PUT /api/inbounds", s.putInbounds)
	api("GET /api/schedules", s.listSchedules)
	api("PUT /api/schedules/{name}", s.putSchedule)
	api("POST /api/schedules/{name}/run", s.runSchedule)
	api("GET /api/devices", s.listDevices)
	api("PUT /api/devices", s.putDevices)

	api("GET /api/subscriptions", s.listSubs)
	api("POST /api/subscriptions", s.addSub)
	api("PUT /api/subscriptions/{id}", s.updateSub)
	api("DELETE /api/subscriptions/{id}", s.deleteSub)
	api("POST /api/subscriptions/refresh", s.refreshSubs)
	api("POST /api/subscriptions/{id}/refresh", s.refreshSubs)

	api("GET /api/web", s.getWeb)
	api("PUT /api/web", s.putWeb)
	api("GET /api/settings", s.getSettings)
	api("PUT /api/settings", s.putSettings)
	api("GET /api/stats", s.stats)
	api("GET /api/traffic", s.traffic)
	api("POST /api/traffic/reset", s.resetTraffic)
	api("GET /api/check", s.listChecks)
	api("POST /api/check", s.connectivity)
	api("GET /api/update", s.updateStatus)
	api("POST /api/update/check", s.updateCheck)
	api("POST /api/update/apply", s.updateApply)
	api("GET /api/core", s.coreStatus)
	api("POST /api/core/check", s.checkCore)
	api("POST /api/core/update", s.updateCore)
	api("GET /api/core/categories", s.geoCategories)
	api("GET /api/backup", s.backup)
	api("POST /api/restore", s.restore)
	api("GET /api/doctor", s.doctor)
	api("GET /api/logs", s.logs)
	api("DELETE /api/logs", s.clearLogs)
	api("GET /api/connections", s.listConns)
	api("DELETE /api/connections", s.clearConns)
	api("PUT /api/tun", s.setTun)
	api("POST /api/system/elevate", s.elevate)
	open("GET /api/logs/stream", s.guard(http.HandlerFunc(s.logStream)))
	mux.Handle("/", s.spa())
	return secureHeaders(mux)
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// csrf: state-changing requests must carry a custom header (not sendable
// cross-origin without a CORS preflight, which we never grant).
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-StarGate") != "1" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "缺少 CSRF 头"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) guard(next http.Handler) http.Handler {
	return s.csrf(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || !s.Sessions.Valid(c.Value) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "未登录"})
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) spa() http.Handler {
	sub, _ := fs.Sub(webAssets, "static")
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(sub, p); err == nil {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		r.URL.Path = "/"
		files.ServeHTTP(w, r)
	})
}

// ---- auth ----

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) (any, error) {
	ip := clientIP(r)
	if s.Limiter.Blocked(ip) {
		s.Svc.Notify.Emit(notify.Event{Type: "auth.blocked", Key: ip, Msg: "来自 " + ip + " 的登录失败次数过多,已被暂时封禁。"})
		return nil, apiErr{http.StatusTooManyRequests, "登录失败次数过多,请稍后再试"}
	}
	var in struct {
		Username, Password string
		Remember           bool
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	var a store.Auth
	s.St.View(func(d *store.Data) { a = d.Auth })
	okUser := in.Username == a.Username
	okPass := auth.Verify(a, in.Password) // always verify to keep timing uniform
	if !okUser || !okPass {
		s.Limiter.Fail(ip)
		s.Svc.Logs.Logf("登录失败: 来自 " + ip)
		return nil, apiErr{http.StatusUnauthorized, "用户名或密码错误"}
	}
	s.Limiter.Reset(ip)
	// Without "stay signed in" the cookie ends with the browser session.
	ttl, maxAge := shortSession, 0
	if in.Remember {
		ttl, maxAge = rememberSession, int(rememberSession/time.Second)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.Sessions.NewTTL(ttl), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: s.Secure, MaxAge: maxAge})
	return map[string]string{"username": a.Username}, nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.Sessions.Delete(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	return nil, nil
}

func (s *Server) changeAccount(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		CurrentPassword string `json:"current_password"`
		Username        string `json:"username"`
		NewPassword     string `json:"new_password"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	var a store.Auth
	s.St.View(func(d *store.Data) { a = d.Auth })
	if !auth.Verify(a, in.CurrentPassword) {
		return nil, apiErr{http.StatusForbidden, "当前密码错误"}
	}
	user := strings.TrimSpace(in.Username)
	if user == "" {
		user = a.Username
	}
	pw := in.NewPassword
	if pw == "" {
		return nil, bad("请输入新密码")
	}
	if err := auth.SetCredentials(s.St, user, pw, s.AllowWeak); err != nil {
		return nil, bad(err.Error())
	}
	s.Sessions.Clear() // all sessions end; the client must log in again
	return nil, nil
}

// ---- status / proxy ----

func (s *Server) status(w http.ResponseWriter, r *http.Request) (any, error) {
	st := s.Svc.Status()
	var out = map[string]any{"version": version.Version, "service": st}
	s.St.View(func(d *store.Data) {
		set := d.Settings
		out["enabled"] = set.Enabled
		out["node_count"] = len(d.Nodes)
		out["sub_count"] = len(d.Subscriptions)
		out["group_count"] = len(d.Groups)
		out["rule_count"] = len(d.Rules)
		out["device_count"] = len(d.Devices)
		out["tproxy_port"] = set.TProxyPort
		out["proxy_mode"] = set.ProxyMode
		out["dns_hijack"] = set.DNSHijack
		out["run_mode"] = set.RunMode
		out["system_proxy_mode"] = set.SystemProxy
		out["tun"] = set.Tun
		ports := []int{}
		for _, ib := range d.Inbounds {
			if ib.Enabled {
				ports = append(ports, ib.Port)
			}
		}
		out["inbound_ports"] = ports
		if ib := d.ProxyInbound(); ib != nil {
			out["sys_proxy_inbound"] = map[string]string{"id": ib.ID, "name": ib.Name, "addr": service.LocalProxyAddr(d)}
		}
		out["default_device_mode"] = set.DefaultDeviceMode
		if gid, ok := strings.CutPrefix(set.ActiveNode, "group:"); ok {
			if g := d.Group(gid); g != nil {
				out["active_group"] = map[string]string{"id": g.ID, "name": g.Name, "strategy": g.Strategy}
			}
		} else if n := d.Node(set.ActiveNode); n != nil {
			out["active_node"] = toView(n, set.ActiveNode)
		}
	})
	// A group exit: also report the node it is really using right now.
	if ag, ok := out["active_group"].(map[string]string); ok {
		if id := s.groupCurrent(ag["id"]); id != "" {
			s.St.View(func(d *store.Data) {
				if d.Node(id) != nil {
					ag["current_id"], ag["current"] = id, nodeLabels(d)[id]
				}
			})
		}
	}
	return out, nil
}

func (s *Server) setEnabled(on bool) handler {
	return func(w http.ResponseWriter, r *http.Request) (any, error) {
		if on {
			if err := s.Svc.Start(); err != nil {
				return nil, err
			}
		} else if err := s.Svc.Stop(); err != nil {
			return nil, err
		}
		_ = s.St.Update(func(d *store.Data) error { d.Settings.Enabled = on; return nil })
		return nil, nil
	}
}

// ---- shared helpers ----

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func cloneData(d *store.Data) *store.Data { return d.Clone() }

// compileErr reports whether d fails to compile for a reason other than
// "nothing selected yet"; with check it also runs `xray -test` (catches
// unknown geosite/geoip names and anything else Xray rejects).
func (s *Server) compileErr(d *store.Data, check bool) error {
	cfg, err := xray.Build(xray.FromData(d))
	if errors.Is(err, xray.ErrNoSelection) {
		return nil
	}
	if err != nil || !check {
		return err
	}
	if err := s.Svc.Validate(cfg, d.Settings); err != nil {
		return fmt.Errorf("Xray 校验未通过: %s", xrayErrLine(err.Error()))
	}
	return nil
}

// xrayErrLine condenses an `xray -test` failure chain
// ("main: ... > infra/conf: ... > common/geodata: illegal domain rule: x > EOF")
// into its informative parts.
func xrayErrLine(msg string) string {
	for _, line := range strings.Split(msg, "\n") {
		i := strings.Index(line, "Failed to start:")
		if i < 0 {
			continue
		}
		var keep []string
		for _, seg := range strings.Split(line[i+len("Failed to start:"):], " > ") {
			seg = strings.TrimSpace(seg)
			if seg == "" || seg == "EOF" || strings.HasPrefix(seg, "main:") || strings.Contains(seg, "failed to build") {
				continue
			}
			if j := strings.Index(seg, ": "); j > 0 && strings.Contains(seg[:j], "/") {
				seg = seg[j+2:] // drop the Go package prefix
			}
			keep = append(keep, seg)
		}
		if len(keep) > 0 {
			return strings.Join(keep, "; ")
		}
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// mutate applies fn to a copy of the data and commits it only if the result
// still compiles (unless the stored data was already broken), then reloads
// the running proxy. The reply carries "restarted" or "reload_error".
func (s *Server) mutate(fn func(d *store.Data) error) (map[string]any, error) {
	if err := s.save(fn); err != nil {
		return nil, err
	}
	return map[string]any{"pending": s.Svc.Pending()}, nil
}

// mutateApply saves like mutate and applies the whole stored configuration
// immediately (quick actions: mode switch, node/group selection).
//
// Quick actions must not silently push unrelated staged changes: when other
// changes are already waiting, the action is only saved and the usual
// "pending changes" confirmation applies to everything together.
func (s *Server) mutateApply(fn func(d *store.Data) error) (map[string]any, error) {
	waiting := s.Svc.Pending()
	if err := s.save(fn); err != nil {
		return nil, err
	}
	if waiting {
		return map[string]any{"pending": true, "held": true, "applied": s.Svc.Running()}, nil
	}
	return s.reload(), nil
}

func (s *Server) save(fn func(d *store.Data) error) error {
	return s.St.Update(func(d *store.Data) error {
		c := cloneData(d)
		if err := fn(c); err != nil {
			return err
		}
		if err := s.compileErr(c, true); err != nil && s.compileErr(d, true) == nil {
			return bad("修改未保存: " + err.Error())
		}
		*d = *c
		return nil
	})
}

func (s *Server) reload() map[string]any {
	restarted, err := s.Svc.Reload()
	out := map[string]any{"restarted": restarted, "applied": s.Svc.Running()}
	if err != nil {
		out["reload_error"] = err.Error()
		out["pending"] = true
	}
	return out
}

func (s *Server) setMode(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	switch in.Mode {
	case store.ModeRule, store.ModeGFW, store.ModeGlobal, store.ModeDirect:
	default:
		return nil, bad("未知的代理模式")
	}
	// Staged like other configuration: saved now, applied from the pending-changes bar.
	// (The tray's mode switch is a separate quick action.)
	return s.mutate(func(d *store.Data) error { d.Settings.ProxyMode = in.Mode; return nil })
}

// ---- doctor / logs ----

func (s *Server) doctor(w http.ResponseWriter, r *http.Request) (any, error) {
	var set store.Settings
	var has bool
	var p gateway.Plan
	s.St.View(func(d *store.Data) {
		set = d.Settings
		has = set.ActiveNode != "" && (d.Node(set.ActiveNode) != nil || strings.HasPrefix(set.ActiveNode, "group:"))
		p = service.PlanFor(d)
	})
	return doctor.Run(set, has, s.GW, p), nil
}

func (s *Server) logs(w http.ResponseWriter, r *http.Request) (any, error) {
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 {
		n = 300
	}
	return map[string]any{"lines": s.Svc.Logs.Tail(n)}, nil
}

func (s *Server) logStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.Svc.Logs.Subscribe()
	defer cancel()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	fmt.Fprint(w, ": ok\n\n")
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case line := <-ch:
			b, _ := json.Marshal(line)
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// UseDesktopSessions switches to the desktop client behaviour: sessions last
// 30 days and survive restarts of the process (stored next to the state file).
func (s *Server) UseDesktopSessions(dir string) {
	s.Desktop = true
	s.Sessions.SetTTL(30 * 24 * time.Hour)
	s.Sessions.Persist(filepath.Join(dir, "sessions.json"))
}
