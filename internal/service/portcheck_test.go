package service

import (
	"net"
	"strings"
	"testing"
)

func TestPortUsesAndConflicts(t *testing.T) {
	cfg := []byte(`{"inbounds":[
	  {"tag":"api","listen":"127.0.0.1","port":10085,"protocol":"dokodemo-door"},
	  {"tag":"in-x","listen":"127.0.0.1","port":7893,"protocol":"mixed"},
	  {"tag":"tun-in","port":0,"protocol":"tun"},
	  {"tag":"dns-in","port":15353,"protocol":"dokodemo-door"}]}`)
	uses := portUses(cfg, nil)
	if len(uses) != 2 || uses[1].Port != 7893 {
		t.Fatalf("uses: %+v", uses)
	}

	// occupy a port, then expect a conflict for it (and none once it is skipped)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("cannot listen")
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	busy := []portUse{{What: "代理入站「测试」", Addr: "127.0.0.1", Port: port}}
	cs := findConflicts(busy, nil, 0)
	if len(cs) != 1 || cs[0].Port != port {
		t.Fatalf("conflict not found: %+v", cs)
	}
	if got := findConflicts(busy, map[int]bool{port: true}, 0); len(got) != 0 {
		t.Fatalf("own ports must be skipped: %+v", got)
	}
	if msg := conflictError(cs).Error(); !strings.Contains(msg, "代理入站「测试」") || !strings.Contains(msg, "占用") {
		t.Fatalf("message: %s", msg)
	}
}
