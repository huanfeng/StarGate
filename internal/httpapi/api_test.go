package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"stargate/internal/node"
	"stargate/internal/store"
)

type apiClient struct {
	t    *testing.T
	base string
	c    *http.Client
}

func login(t *testing.T) (*apiClient, *Server) {
	ts, s := setup(t, false)
	c := client()
	if r, _ := do(t, c, "POST", ts.URL+"/api/auth/login", map[string]string{"username": "tester", "password": "Str0ng-Passw0rd"}, true); r.StatusCode != 200 {
		t.Fatal("login")
	}
	return &apiClient{t, ts.URL, c}, s
}

// call returns status and decoded JSON (object or array as any).
func (a *apiClient) call(method, path string, body any) (int, any) {
	a.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, a.base+path, rd)
	req.Header.Set("X-StarGate", "1")
	resp, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (a *apiClient) ok(method, path string, body any) any {
	a.t.Helper()
	code, out := a.call(method, path, body)
	if code != 200 {
		a.t.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

func TestNodeCRUDAndRefs(t *testing.T) {
	a, s := login(t)
	form := map[string]any{"name": "manual", "protocol": "vless", "address": "v.example.com", "port": 443,
		"params": map[string]string{"id": "4d2060c8-f4d7-4da0-a349-a7127b36d698", "type": "ws", "path": "/ws", "security": "tls", "sni": "v.example.com"}}
	id := a.ok("POST", "/api/nodes", form).(map[string]any)["id"].(string)
	if code, _ := a.call("POST", "/api/nodes", form); code != 409 {
		t.Fatal("duplicate node must conflict")
	}
	bad := map[string]any{"name": "x", "protocol": "vless", "address": "v.example.com", "port": 443, "params": map[string]string{}}
	if code, _ := a.call("POST", "/api/nodes", bad); code != 400 {
		t.Fatal("missing uuid must be rejected")
	}
	got := a.ok("GET", "/api/nodes/"+id, nil).(map[string]any)
	if got["params"].(map[string]any)["path"] != "/ws" {
		t.Fatalf("%v", got)
	}
	form["name"] = "renamed"
	a.ok("PUT", "/api/nodes/"+id, form)
	link := a.ok("GET", "/api/nodes/"+id+"/link", nil).(map[string]any)["link"].(string)
	if len(link) < 10 || link[:8] != "vless://" {
		t.Fatal(link)
	}
	a.ok("POST", "/api/nodes/"+id+"/select", nil)
	if code, _ := a.call("DELETE", "/api/nodes/"+id, nil); code != 409 {
		t.Fatal("active node must not be deletable")
	}
	// rules referencing the node also block deletion
	a.ok("POST", "/api/nodes/import", map[string]string{"text": "trojan://pw@b.example.com:443#B"})
	var bID string
	s.St.View(func(d *store.Data) { bID = d.Nodes[1].ID })
	a.ok("PUT", "/api/rules", []map[string]any{{"name": "to-b", "enabled": true, "domains": []string{"domain:b.com"}, "target": "node:" + bID}})
	if code, _ := a.call("DELETE", "/api/nodes/"+bID, nil); code != 409 {
		t.Fatal("rule-referenced node must not be deletable")
	}
	res := a.ok("POST", "/api/nodes/delete", map[string]any{"ids": []string{id, bID}}).(map[string]any)
	if res["deleted"].(float64) != 0 || res["kept"].(float64) != 2 {
		t.Fatalf("%v", res)
	}
}

func TestRulesValidation(t *testing.T) {
	a, _ := login(t)
	cases := []map[string]any{
		{"name": "", "enabled": true, "domains": []string{"a.com"}, "target": "proxy"},
		{"name": "x", "enabled": true, "target": "proxy"},
		{"name": "x", "enabled": true, "ips": []string{"300.1.1.1"}, "target": "proxy"},
		{"name": "x", "enabled": true, "ports": "70000", "target": "proxy"},
		{"name": "x", "enabled": true, "domains": []string{"regexp:("}, "target": "proxy"},
		{"name": "x", "enabled": true, "domains": []string{"a.com"}, "target": "node:missing"},
		{"name": "x", "enabled": true, "protocol": []string{"ssh"}, "target": "direct"},
	}
	for i, c := range cases {
		if code, out := a.call("PUT", "/api/rules", []map[string]any{c}); code != 400 {
			t.Fatalf("case %d accepted: %d %v", i, code, out)
		}
	}
	a.ok("PUT", "/api/rules", []map[string]any{
		{"name": "ok", "enabled": true, "domains": []string{"geosite:openai\nkeyword:abc, domain:x.com"}, "ips": []string{"geoip:telegram", "1.2.3.0/24"}, "ports": "443,8000-9000", "target": "proxy"},
		{"name": "bt", "enabled": true, "protocol": []string{"bittorrent"}, "target": "direct"},
	})
	rules := a.ok("GET", "/api/rules", nil).([]any)
	if len(rules) != 2 || len(rules[0].(map[string]any)["domains"].([]any)) != 3 {
		t.Fatalf("%v", rules)
	}
}

func TestGroupsAndMutateGuard(t *testing.T) {
	a, s := login(t)
	a.ok("POST", "/api/nodes/import", map[string]string{"text": "trojan://pw@hk1.example.com:443#HK-1\ntrojan://pw@hk2.example.com:443#HK-2"})
	g := a.ok("POST", "/api/groups", map[string]any{"name": "HK", "filter": "^HK", "strategy": "leastPing"}).(map[string]any)
	gid := g["id"].(string)
	groups := a.ok("GET", "/api/groups", nil).([]any)
	if len(groups[0].(map[string]any)["members"].([]any)) != 2 {
		t.Fatalf("%v", groups)
	}
	a.ok("POST", "/api/groups/"+gid+"/select", nil)
	var act string
	s.St.View(func(d *store.Data) { act = d.Settings.ActiveNode })
	if act != "group:"+gid {
		t.Fatal(act)
	}
	// A filter that matches nothing would break the active config: refused.
	if code, _ := a.call("PUT", "/api/groups/"+gid, map[string]any{"name": "HK", "filter": "^US", "strategy": "leastPing"}); code != 400 {
		t.Fatal("edit that breaks the running config must be refused")
	}
	if code, _ := a.call("DELETE", "/api/groups/"+gid, nil); code != 409 {
		t.Fatal("active group must not be deletable")
	}
	a.ok("PUT", "/api/mode", map[string]string{"mode": "global"})
	if code, _ := a.call("PUT", "/api/mode", map[string]string{"mode": "bogus"}); code != 400 {
		t.Fatal("bad mode")
	}
}

func TestDevicesAndSettings(t *testing.T) {
	a, s := login(t)
	if code, _ := a.call("PUT", "/api/devices", map[string]any{"default_mode": "proxy", "devices": []map[string]any{{"name": "x", "addr": "not-an-ip", "mode": "direct", "enabled": true}}}); code != 400 {
		t.Fatal("invalid device address must be rejected")
	}
	a.ok("PUT", "/api/devices", map[string]any{"default_mode": "direct", "devices": []map[string]any{
		{"name": "tv", "addr": "192.168.1.50", "mode": "global", "enabled": true},
		{"name": "nas", "addr": "192.168.1.0/30", "mode": "direct", "enabled": true}}})
	s.St.View(func(d *store.Data) {
		if len(d.Devices) != 2 || d.Settings.DefaultDeviceMode != "direct" || d.Devices[0].ID == "" {
			t.Fatalf("%+v", d.Devices)
		}
	})
	cur := a.ok("GET", "/api/settings", nil).(map[string]any)
	ib := func(port int, user, pass, target string) []map[string]any {
		return []map[string]any{{"name": "lan", "enabled": true, "protocol": "mixed", "listen": "0.0.0.0", "port": port, "user": user, "pass": pass, "target": target}}
	}
	if code, _ := a.call("PUT", "/api/inbounds", ib(12345, "", "", "")); code != 400 { // same as TPROXY
		t.Fatal("port conflict must be rejected")
	}
	if code, _ := a.call("PUT", "/api/inbounds", ib(7890, "u", "", "")); code != 400 {
		t.Fatal("user without password must be rejected")
	}
	if code, _ := a.call("PUT", "/api/inbounds", ib(7890, "", "", "node:nope")); code != 400 {
		t.Fatal("unknown target must be rejected")
	}
	two := append(ib(7890, "u", "p", ""), map[string]any{"name": "direct", "enabled": true, "protocol": "socks", "port": 7890, "target": "direct"})
	if code, _ := a.call("PUT", "/api/inbounds", two); code != 400 {
		t.Fatal("duplicate port must be rejected")
	}
	two[1]["port"] = 7891
	a.ok("PUT", "/api/inbounds", two)
	s.St.View(func(d *store.Data) {
		if len(d.Inbounds) != 2 || d.Inbounds[0].ID == "" || d.Inbounds[1].Target != "direct" {
			t.Fatalf("%+v", d.Inbounds)
		}
	})
	cur["remote_dns"] = "ftp://x"
	if code, _ := a.call("PUT", "/api/settings", cur); code != 400 {
		t.Fatal("bad dns must be rejected")
	}
	cur["remote_dns"] = "https://1.1.1.1/dns-query"
	cur["dns"] = "225.5.5.5" // multicast: a typo for 223.5.5.5
	if code, _ := a.call("PUT", "/api/settings", cur); code != 400 {
		t.Fatal("multicast dns must be rejected")
	}
	cur["dns"] = "223.5.5.5"
	cur["dns_hijack"] = true
	a.ok("PUT", "/api/settings", cur)
	s.St.View(func(d *store.Data) {
		if !d.Settings.DNSHijack {
			t.Fatalf("%+v", d.Settings)
		}
	})
}

func TestBackupRestore(t *testing.T) {
	a, s := login(t)
	a.ok("POST", "/api/nodes/import", map[string]string{"text": "trojan://pw@hk1.example.com:443#HK-1"})
	a.ok("PUT", "/api/rules", []map[string]any{{"name": "bt", "enabled": true, "protocol": []string{"bittorrent"}, "target": "direct"}})
	backup := a.ok("GET", "/api/backup", nil).(map[string]any)
	if _, has := backup["auth"]; has {
		t.Fatal("backup must not contain the admin account")
	}
	// wipe, then restore
	_ = s.St.Update(func(d *store.Data) error { d.Nodes, d.Rules = nil, nil; d.Settings.XrayBin = "/local/xray"; return nil })
	backup["settings"].(map[string]any)["xray_bin"] = "/other/host/xray"
	a.ok("POST", "/api/restore", backup)
	s.St.View(func(d *store.Data) {
		if len(d.Nodes) != 1 || len(d.Rules) != 1 || d.Settings.XrayBin != "/local/xray" || d.Auth.Username != "tester" {
			t.Fatalf("restore: nodes=%d rules=%d bin=%s", len(d.Nodes), len(d.Rules), d.Settings.XrayBin)
		}
	})
	if code, _ := a.call("POST", "/api/restore", map[string]any{"foo": 1}); code != 400 {
		t.Fatal("non-backup must be rejected")
	}
}

func TestXrayErrLine(t *testing.T) {
	in := "xray config test failed: exit status 23\nFailed to start: main: failed to load config files: [g.json] > infra/conf: failed to build routing configuration > infra/conf: invalid field rule > common/geodata: illegal domain rule: geosite:doesnotexist > common/geodata: failed to check code DOESNOTEXIST from geosite.dat > EOF"
	got := xrayErrLine(in)
	if got != "invalid field rule; illegal domain rule: geosite:doesnotexist; failed to check code DOESNOTEXIST from geosite.dat" {
		t.Fatal(got)
	}
}

func TestChangedSections(t *testing.T) {
	old := &store.Data{Settings: store.Defaults()}
	cur := old.Clone()
	if s := changedSections(old, cur); len(s) != 0 {
		t.Fatalf("%v", s)
	}
	cur.Settings.TestURL = "https://example.com/x" // does not affect the proxy
	cur.Settings.ActiveNode = "x"
	cur.Rules = append(cur.Rules, &store.Rule{ID: "r", Name: "r", Target: "direct"})
	s := changedSections(old, cur)
	if strings.Join(s, ",") != "当前节点,分流规则" {
		t.Fatalf("%v", s)
	}
}

func TestJobs(t *testing.T) {
	var j jobs
	block := make(chan struct{})
	if _, err := j.start("k", "任务", 2, time.Minute, func(ctx context.Context, p *progress) (string, error) {
		p.step()
		<-block
		return "done", nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := j.start("k", "任务", 2, time.Minute, nil); err == nil {
		t.Fatal("second start must conflict")
	}
	close(block)
	for i := 0; i < 100 && j.get("k").Running; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if g := j.get("k"); g.Running || g.Msg != "done" || g.Done != 1 {
		t.Fatalf("%+v", g)
	}
}

func TestSchedules(t *testing.T) {
	a, s := login(t)
	list := a.ok("GET", "/api/schedules", nil).([]any)
	if len(list) != 3 {
		t.Fatalf("%v", list)
	}
	if code, _ := a.call("PUT", "/api/schedules/geo", map[string]any{"enabled": true, "kind": "daily", "at": "25:00"}); code != 400 {
		t.Fatal("bad time must be rejected")
	}
	a.ok("PUT", "/api/schedules/geo", map[string]any{"enabled": true, "kind": "weekly", "at": "03:30", "weekday": 1})
	if code, _ := a.call("PUT", "/api/schedules/nope", map[string]any{}); code != 404 {
		t.Fatal("unknown task")
	}
	s.St.View(func(d *store.Data) {
		if sc := d.Schedule("geo"); !sc.Enabled || sc.At != "03:30" || sc.Weekday != 1 {
			t.Fatalf("%+v", sc)
		}
	})
	if n := s.nextRun("geo"); n.IsZero() || n.Weekday() != time.Monday {
		t.Fatalf("next %v", n)
	}
}

func TestNodeLabelsAreUnique(t *testing.T) {
	d := &store.Data{
		Subscriptions: []*store.Subscription{{ID: "a", Name: "SS"}, {ID: "b", Name: "VMess"}},
		Nodes: []*node.Node{
			{ID: "1", Name: "HK", SubscriptionID: "a", Address: "1.1.1.1", Port: 443},
			{ID: "2", Name: "HK", SubscriptionID: "b", Address: "2.2.2.2", Port: 443},
			{ID: "3", Name: "HK", SubscriptionID: "b", Address: "::1", Port: 443},
			{ID: "4", Name: "JP", Address: "j.example.com", Port: 443},
		},
	}
	l := nodeLabels(d)
	if l["1"] != "[SS] HK" || l["4"] != "[手动] JP" {
		t.Fatalf("labels: %v", l)
	}
	if l["2"] == l["3"] || l["2"] != "[VMess] HK · 2.2.2.2:443" || l["3"] != "[VMess] HK · [::1]:443" {
		t.Fatalf("same name in one subscription must be told apart: %v", l)
	}
}
