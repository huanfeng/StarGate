package service

import (
	"testing"

	"stargate/internal/store"
)

func TestParseStats(t *testing.T) {
	out := []byte(`{"stat":[{"name":"outbound>>>node-a>>>traffic>>>uplink","value":10},{"name":"outbound>>>node-a>>>traffic>>>downlink","value":20},{"name":"inbound>>>tproxy-in>>>traffic>>>uplink"},{"name":"user>>>x>>>online","value":1}]}`)
	st, err := ParseStats(out)
	if err != nil {
		t.Fatal(err)
	}
	if a := st["outbound>>>node-a"]; a == nil || a.Up != 10 || a.Down != 20 {
		t.Fatalf("%+v", st)
	}
	if st["inbound>>>tproxy-in"] == nil || len(st) != 2 {
		t.Fatalf("%+v", st)
	}
}

func TestParseSelects(t *testing.T) {
	out := "  - Selecting Override:\n    1                 \n  - Selects:\n    1   node-a        \n    2   node-b\n"
	got := ParseSelects(out)
	if len(got) != 2 || got[0] != "node-a" || got[1] != "node-b" {
		t.Fatalf("%v", got)
	}
}

func TestPlanFor(t *testing.T) {
	d := &store.Data{Settings: store.Defaults()}
	d.Settings.DNSHijack = true
	d.Settings.DefaultDeviceMode = "direct"
	d.Devices = []*store.Device{
		{Addr: "192.168.1.9", Mode: "direct", Enabled: true},
		{Addr: "192.168.1.50", Mode: "global", Enabled: true},
		{Addr: "192.168.1.51", Mode: "proxy", Enabled: false},
	}
	p := PlanFor(d)
	if p.DNSPort != d.Settings.DNSPort || !p.Whitelist || len(p.DirectSources) != 1 || len(p.ProxySources) != 1 {
		t.Fatalf("%+v", p)
	}
}
