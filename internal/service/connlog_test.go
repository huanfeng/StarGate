package service

import "testing"

func TestParseConn(t *testing.T) {
	cases := []struct {
		line string
		want Conn
	}{
		{"2026/12/16 15:36:38.169500 from 127.0.0.1:37490 accepted http://localhost:19002/ [in-local >> direct]",
			Conn{Src: "127.0.0.1:37490", Network: "tcp", Host: "localhost", Port: 19002, In: "in-local", Out: "direct"}},
		{"2026/12/16 15:36:38.180793 from tcp:127.0.0.1:37494 accepted tcp:localhost:19003 [in-local -> block]",
			Conn{Src: "127.0.0.1:37494", Network: "tcp", Host: "localhost", Port: 19003, In: "in-local", Out: "block", Rule: true}},
		{"2026/12/16 15:36:38 from udp:192.168.1.7:5353 accepted udp:[2001:db8::1]:443 [tproxy-in >> node-ab12]",
			Conn{Src: "192.168.1.7:5353", Network: "udp", Host: "2001:db8::1", Port: 443, In: "tproxy-in", Out: "node-ab12"}},
		{"2026/12/16 15:36:38.1 from 10.0.0.2:1 accepted https://example.com/x [in-a -> node-x] email: u@x",
			Conn{Src: "10.0.0.2:1", Network: "tcp", Host: "example.com", Port: 443, In: "in-a", Out: "node-x", Rule: true}},
	}
	for _, c := range cases {
		got, ok := ParseConn(c.line)
		if !ok {
			t.Fatalf("not parsed: %s", c.line)
		}
		got.Time = 0
		if got != c.want {
			t.Errorf("got %+v want %+v", got, c.want)
		}
	}
	for _, l := range []string{"", "2026/12/16 15:36:38 [Info] app/dispatcher: default route", "[stargate] x"} {
		if _, ok := ParseConn(l); ok {
			t.Errorf("should not parse %q", l)
		}
	}
}

func TestConnLogAndSink(t *testing.T) {
	logs := NewLogBuf(10)
	c := NewConnLog(3)
	logs.SetSink(c.Feed)
	logs.Write([]byte("2026/12/16 15:36:38 from 1.1.1.1:1 accepted tcp:a.com:443 [i >> direct]\r\n[Warning] other line\n"))
	if got := logs.Tail(10); len(got) != 1 || got[0] != "[Warning] other line" {
		t.Fatalf("log lines: %q", got)
	}
	for i := 0; i < 4; i++ {
		c.Feed("2026/12/16 15:36:38 from 1.1.1.1:1 accepted tcp:b.com:443 [i >> direct]")
	}
	items, last := c.Since(0, 0)
	if len(items) != 3 || last != 5 || items[0].ID != 3 {
		t.Fatalf("ring: %d items last=%d first=%d", len(items), last, items[0].ID)
	}
	if more, _ := c.Since(4, 0); len(more) != 1 || more[0].ID != 5 {
		t.Fatal("since")
	}
}
