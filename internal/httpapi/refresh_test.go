package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"stargate/internal/store"
)

func TestRefreshSubsMergesNodes(t *testing.T) {
	_, s := setup(t, false)
	body := "trojan://pw@a.example.com:443#A\ntrojan://pw@b.example.com:443#B"
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
	defer feed.Close()
	_ = s.St.Update(func(d *store.Data) error {
		d.Subscriptions = append(d.Subscriptions, &store.Subscription{ID: "s1", Name: "t", URL: feed.URL})
		return nil
	})

	out, err := s.RefreshSubs(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := out["results"].([]map[string]any)[0]["added"]; got != 2 {
		t.Fatalf("first refresh added = %v", got)
	}

	// B disappears upstream and nothing references it: it is pruned.
	body = "trojan://pw@a.example.com:443#A"
	out, err = s.RefreshSubs(context.Background(), "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got := out["results"].([]map[string]any)[0]["removed"]; got != 1 {
		t.Fatalf("second refresh removed = %v", got)
	}
	s.St.View(func(d *store.Data) {
		if len(d.Nodes) != 1 {
			t.Fatalf("nodes = %d, want 1", len(d.Nodes))
		}
	})

	// A referenced node that disappears is kept (marked stale).
	var aID string
	s.St.View(func(d *store.Data) { aID = d.Nodes[0].ID })
	_ = s.St.Update(func(d *store.Data) error { d.Settings.ActiveNode = aID; return nil })
	body = "trojan://pw@c.example.com:443#C"
	out, _ = s.RefreshSubs(context.Background(), "s1")
	if got := out["results"].([]map[string]any)[0]["stale"]; got != 1 {
		t.Fatalf("referenced stale = %v (%v)", got, out)
	}
	s.St.View(func(d *store.Data) {
		if d.Node(aID) == nil || !d.Node(aID).Stale || len(d.Nodes) != 2 {
			t.Fatalf("active node must be kept as stale")
		}
	})

	// An empty feed keeps old nodes and records the error.
	body = "bogus://x"
	out, _ = s.RefreshSubs(context.Background(), "s1")
	if out["results"].([]map[string]any)[0]["error"] == nil {
		t.Fatal("expected error for feed without usable nodes")
	}
	s.St.View(func(d *store.Data) {
		if d.Subscriptions[0].LastError == "" || len(d.Nodes) != 2 {
			t.Fatalf("last_error=%q nodes=%d", d.Subscriptions[0].LastError, len(d.Nodes))
		}
	})

	if _, err := s.RefreshSubs(context.Background(), "nope"); err == nil {
		t.Fatal("unknown subscription id must error")
	}
}
