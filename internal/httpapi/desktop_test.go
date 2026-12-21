package httpapi

import (
	"testing"
	"time"

	"stargate/internal/node"
	"stargate/internal/service"
	"stargate/internal/store"
)

func TestAutoLogin(t *testing.T) {
	ts, s := setup(t, false)
	c := client()
	u := s.AutoLoginURL(ts.URL)
	if r, _ := do(t, c, "GET", u, nil, false); r.StatusCode != 200 { // redirected to the SPA
		t.Fatalf("auto login: %d", r.StatusCode)
	}
	if r, _ := do(t, c, "GET", ts.URL+"/api/status", nil, false); r.StatusCode != 200 {
		t.Fatalf("session after auto login: %d", r.StatusCode)
	}
	// single use
	c2 := client()
	do(t, c2, "GET", u, nil, false)
	if r, _ := do(t, c2, "GET", ts.URL+"/api/status", nil, false); r.StatusCode != 401 {
		t.Fatal("token must be single-use")
	}
	c3 := client()
	do(t, c3, "GET", ts.URL+"/api/auth/auto?t=bogus", nil, false)
	if r, _ := do(t, c3, "GET", ts.URL+"/api/status", nil, false); r.StatusCode != 401 {
		t.Fatal("bogus token accepted")
	}
}

func TestTrayAPI(t *testing.T) {
	_, s := setup(t, false)
	n, _ := node.ParseLink("trojan://pw@hk1.example.com:443#HK-1")
	s.St.Update(func(d *store.Data) error {
		d.Nodes = append(d.Nodes, n)
		d.Groups = append(d.Groups, &store.Group{ID: "g1", Name: "HK", Filter: "HK", Strategy: "leastPing"})
		return nil
	})
	if err := s.SelectOutbound("group:g1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectOutbound("nope"); err == nil {
		t.Fatal("unknown node accepted")
	}
	if err := s.SetProxyMode(store.ModeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProxyMode("bad"); err == nil {
		t.Fatal("bad mode accepted")
	}
	snap := s.Snapshot()
	if snap.Active != "group:g1" || snap.ActiveNam != "HK" || snap.ProxyMode != store.ModeGlobal || len(snap.Outbounds) != 2 || !snap.Outbounds[0].Group {
		t.Fatalf("snapshot: %+v", snap)
	}
	if snap.WebURL != "http://127.0.0.1:8080" {
		t.Fatal(snap.WebURL)
	}
}

func TestClientModeSettings(t *testing.T) {
	a, s := login(t)
	set := a.ok("GET", "/api/settings", nil).(map[string]any)
	if set["run_mode"] != "gateway" || set["client_only"] != false {
		t.Fatal(set)
	}
	set["run_mode"] = "client"
	a.ok("PUT", "/api/settings", set)
	var d *store.Data
	s.St.View(func(x *store.Data) { d = x.Clone() })
	if !d.Settings.IsClient() || d.ProxyInbound() == nil || d.ProxyInbound().Listen != "127.0.0.1" {
		t.Fatalf("client mode must add a loopback mixed inbound: %+v", d.Inbounds)
	}
	// The OS proxy points at the first enabled mixed/http inbound: the last one stays.
	if code, _ := a.call("PUT", "/api/inbounds", []map[string]any{}); code != 400 {
		t.Fatalf("client mode accepted a list without a proxy inbound: %d", code)
	}
	if code, _ := a.call("PUT", "/api/inbounds", []map[string]any{{"name": "s", "enabled": true, "protocol": "socks", "listen": "127.0.0.1", "port": 7001}}); code != 400 {
		t.Fatal("a socks-only list cannot serve the system proxy")
	}
	if st := a.ok("GET", "/api/status", nil).(map[string]any); st["sys_proxy_inbound"] == nil {
		t.Fatal("status must name the inbound the system proxy uses")
	}
	// Choose another entrance for the system proxy; the chosen one is protected.
	a.ok("PUT", "/api/inbounds", []map[string]any{
		{"id": "local", "name": "本机代理", "enabled": true, "protocol": "mixed", "listen": "127.0.0.1", "port": 10809},
		{"id": "second", "name": "第二个", "enabled": true, "protocol": "http", "listen": "127.0.0.1", "port": 10810}})
	a.ok("PUT", "/api/system-proxy", map[string]string{"mode": "keep", "inbound": "second"})
	if st := a.ok("GET", "/api/status", nil).(map[string]any); st["sys_proxy_inbound"].(map[string]any)["id"] != "second" {
		t.Fatal("system proxy inbound not switched", st["sys_proxy_inbound"])
	}
	if code, _ := a.call("PUT", "/api/system-proxy", map[string]string{"mode": "keep", "inbound": "nope"}); code != 400 {
		t.Fatal("unknown inbound accepted")
	}
	if code, _ := a.call("PUT", "/api/inbounds", []map[string]any{
		{"id": "local", "name": "本机代理", "enabled": true, "protocol": "mixed", "listen": "127.0.0.1", "port": 10809}}); code != 400 {
		t.Fatal("deleting the system proxy entrance must be refused")
	}
	a.ok("PUT", "/api/system-proxy", map[string]string{"mode": "keep", "inbound": "local"})
	a.ok("PUT", "/api/inbounds", []map[string]any{
		{"id": "local", "name": "本机代理", "enabled": true, "protocol": "mixed", "listen": "127.0.0.1", "port": 10809}})
	set["run_mode"] = "bogus"
	if code, _ := a.call("PUT", "/api/settings", set); code != 400 {
		t.Fatal("bad run mode accepted")
	}
	if code, _ := a.call("PUT", "/api/system-proxy", map[string]string{"mode": "x"}); code != 400 {
		t.Fatal("bad system proxy mode accepted")
	}
	a.ok("PUT", "/api/system-proxy", map[string]string{"mode": "keep"})
	st := a.ok("GET", "/api/status", nil).(map[string]any)
	if st["run_mode"] != "client" || st["system_proxy_mode"] != "keep" {
		t.Fatal(st)
	}
	if st["service"].(map[string]any)["system_proxy"] != "unsupported" {
		t.Fatal(st["service"])
	}
}

func TestConnectionsAndLogsAPI(t *testing.T) {
	a, s := login(t)
	n, _ := node.ParseLink("trojan://pw@hk1.example.com:443#HK-1")
	s.St.Update(func(d *store.Data) error { d.Nodes = append(d.Nodes, n); return nil })
	s.Svc.Logs.Write([]byte("2026/12/16 15:36:38.169500 from tcp:10.0.0.2:5000 accepted tcp:www.google.com:443 [tun-in -> node-" + n.ID + "]\n" +
		"2026/12/16 15:36:39.000000 from 127.0.0.1:6000 accepted tcp:a.com:80 [helper-in >> direct]\n[Warning] hello\n"))
	d := a.ok("GET", "/api/connections", nil).(map[string]any)
	items := d["items"].([]any)
	if len(items) != 2 || d["enabled"] != true || d["last"].(float64) != 2 {
		t.Fatalf("connections: %v", d)
	}
	c0 := items[0].(map[string]any)
	if c0["out"] != "HK-1" || c0["kind"] != "node" || c0["in"] != "TUN" || c0["host"] != "www.google.com" || c0["rule"] != true {
		t.Fatalf("conn view: %v", c0)
	}
	if items[1].(map[string]any)["self"] != true {
		t.Fatal("helper traffic must be flagged as StarGate-internal")
	}
	if more := a.ok("GET", "/api/connections?since=1", nil).(map[string]any)["items"].([]any); len(more) != 1 {
		t.Fatal("since")
	}
	// the access lines never reach the text log
	lg := a.ok("GET", "/api/logs", nil).(map[string]any)["lines"].([]any)
	if len(lg) != 1 || lg[0] != "[Warning] hello" {
		t.Fatalf("logs: %v", lg)
	}
	a.ok("DELETE", "/api/connections", nil)
	a.ok("DELETE", "/api/logs", nil)
	if d := a.ok("GET", "/api/connections", nil).(map[string]any); len(d["items"].([]any)) != 0 {
		t.Fatal("clear")
	}
	if lg := a.ok("GET", "/api/logs", nil).(map[string]any)["lines"]; lg != nil && len(lg.([]any)) != 0 {
		t.Fatal("clear logs")
	}
}

func TestTunSettingsAndElevation(t *testing.T) {
	a, _ := login(t)
	set := a.ok("GET", "/api/settings", nil).(map[string]any)
	if set["tun"] != false || set["tun_strict"] != true || set["no_access_log"] != false {
		t.Fatal(set)
	}
	set["tun"] = true // gateway mode: not allowed
	if code, _ := a.call("PUT", "/api/settings", set); code != 400 {
		t.Fatal("tun accepted in gateway mode")
	}
	set["run_mode"], set["tun_strict"], set["no_access_log"] = "client", false, true
	a.ok("PUT", "/api/settings", set)
	got := a.ok("GET", "/api/settings", nil).(map[string]any)
	if got["tun"] != true || got["tun_strict"] != false || got["no_access_log"] != true {
		t.Fatal(got)
	}
	if code, _ := a.call("POST", "/api/system/elevate", nil); code != 400 {
		t.Fatal("elevate without handler must fail")
	}
}

func TestTrafficAPI(t *testing.T) {
	a, s := login(t)
	now := time.Now()
	s.Svc.Traffic.Add(map[string]service.Stat{"node-abc": {Up: 10, Down: 20}, "direct": {Up: 1, Down: 2}}, now)
	d := a.ok("GET", "/api/traffic?days=7", nil).(map[string]any)
	items := d["items"].([]any)
	if len(items) != 2 || len(d["daily"].([]any)) != 1 {
		t.Fatalf("traffic: %v", d)
	}
	if code, _ := a.call("POST", "/api/traffic/reset", map[string]string{"tag": "bogus"}); code != 400 {
		t.Fatal("bad tag accepted")
	}
	a.ok("POST", "/api/traffic/reset", map[string]string{"tag": "node-abc"})
	d = a.ok("GET", "/api/traffic", nil).(map[string]any)
	if len(d["items"].([]any)) != 1 {
		t.Fatalf("after node reset: %v", d)
	}
	a.ok("POST", "/api/traffic/reset", map[string]string{"tag": "all"})
	if d = a.ok("GET", "/api/traffic", nil).(map[string]any); len(d["items"].([]any)) != 0 || d["reset"] == "" {
		t.Fatalf("after full reset: %v", d)
	}
}
