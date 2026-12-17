package sub

import (
	"encoding/base64"
	"testing"
)

func TestParseBase64Subscription(t *testing.T) {
	body := "trojan://pw@a.example.com:443#A\nbogus://x\ntrojan://pw@a.example.com:443#dup\ntrojan://pw2@b.example.com:443#B\n"
	nodes, skipped := Parse([]byte(base64.StdEncoding.EncodeToString([]byte(body))))
	if len(nodes) != 2 || len(skipped) != 1 {
		t.Fatalf("nodes=%d skipped=%d", len(nodes), len(skipped))
	}
	nodes, _ = Parse([]byte(body))
	if len(nodes) != 2 {
		t.Fatal("plain body")
	}
}

func TestUserinfoAndFilter(t *testing.T) {
	in, ok := ParseUserinfo("upload=1024; download=2048; total=1.073741824E10; expire=1798761600")
	if !ok || in.Upload != 1024 || in.Download != 2048 || in.Total != 10737418240 || in.Expire != 1798761600 {
		t.Fatalf("%+v %v", in, ok)
	}
	if _, ok := ParseUserinfo(""); ok {
		t.Fatal("empty header")
	}
	nodes, _ := Parse([]byte("trojan://pw@a.example.com:443#HK-1\ntrojan://pw@b.example.com:443#剩余流量:10G\ntrojan://pw@c.example.com:443#过期时间"))
	kept, dropped, err := Filter(nodes, "剩余|过期")
	if err != nil || len(kept) != 1 || dropped != 2 || kept[0].Name != "HK-1" {
		t.Fatalf("%v %d %d", err, len(kept), dropped)
	}
	if _, _, err := Filter(nodes, "("); err == nil {
		t.Fatal("bad regex")
	}
}
