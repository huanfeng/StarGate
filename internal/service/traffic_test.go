package service

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficAccounting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traffic.json")
	tr := NewTraffic(path)
	d1 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	d2 := d1.AddDate(0, 0, 1)

	tr.Add(map[string]Stat{"node-a": {Up: 100, Down: 1000}, "direct": {Up: 5, Down: 50}}, d1)
	if d := tr.Add(map[string]Stat{"node-a": {Up: 150, Down: 1500}}, d1); d["node-a"] != (Stat{50, 500}) {
		t.Fatalf("delta = %v", d)
	}
	// Xray restarted: the counter went back, its whole value is new traffic.
	tr.Add(map[string]Stat{"node-a": {Up: 10, Down: 20}}, d2)

	total, days, _ := tr.Query(0, d2)
	if total["node-a"] != (Stat{160, 1520}) || total["direct"] != (Stat{5, 50}) || len(days) != 2 {
		t.Fatalf("total %v days %v", total, days)
	}
	if total, _, _ := tr.Query(1, d2); total["node-a"] != (Stat{10, 20}) {
		t.Fatalf("1-day period: %v", total)
	}

	if err := tr.Save(d2); err != nil {
		t.Fatal(err)
	}
	again := NewTraffic(path) // persisted
	if total, _, _ := again.Query(0, d2); total["node-a"] != (Stat{160, 1520}) {
		t.Fatalf("reload: %v", total)
	}

	tr.Reset("node-a", d2)
	if total, _, _ := tr.Query(0, d2); total["node-a"].Down != 0 || total["direct"].Down != 50 {
		t.Fatalf("single reset: %v", total)
	}
	tr.Reset("all", d2)
	if total, days, reset := tr.Query(0, d2); len(total) != 0 || len(days) != 0 || reset == "" {
		t.Fatal("full reset")
	}
}
