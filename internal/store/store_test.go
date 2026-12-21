package store

import (
	"testing"

	"stargate/internal/node"
)

func TestMergeSubscription(t *testing.T) {
	s := &Store{}
	a, _ := node.ParseLink("trojan://pw@a.example.com:443#A")
	b, _ := node.ParseLink("trojan://pw@b.example.com:443#B")
	s.MergeSubscription("s1", []*node.Node{a, b})
	s.D.Settings.ActiveNode = a.ID
	a2, _ := node.ParseLink("trojan://pw@a.example.com:443#A-renamed")
	c, _ := node.ParseLink("trojan://pw@c.example.com:443#C")
	added, stale := s.MergeSubscription("s1", []*node.Node{a2, c})
	if added != 1 || stale != 1 || len(s.D.Nodes) != 3 {
		t.Fatalf("added=%d stale=%d total=%d", added, stale, len(s.D.Nodes))
	}
	if s.Node(a.ID).Name != "A-renamed" || s.Node(a.ID).Stale || !s.Node(b.ID).Stale {
		t.Fatal("merge semantics")
	}
}
