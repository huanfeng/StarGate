package service

import (
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Conn is one connection Xray accepted, parsed from its access log. Xray has
// no live "active connections" API: this is a history of accepted connections
// (no duration or byte counts).
type Conn struct {
	ID      int64  `json:"id"`
	Time    int64  `json:"t"` // unix ms
	Src     string `json:"src"`
	Network string `json:"net"` // tcp | udp
	Host    string `json:"host"`
	Port    int    `json:"port"`
	In      string `json:"in"`  // inbound tag
	Out     string `json:"out"` // outbound tag
	Rule    bool   `json:"rule"`
	Proc    string `json:"proc,omitempty"` // client mode: owning process (Windows)
	// Tag of the matched routing rule is not logged by Xray; Rule tells whether
	// a rule matched ("->") or the default route was used (">>").
}

// connRe matches e.g.
//
//	2026/12/16 15:36:38.169500 from tcp:127.0.0.1:37494 accepted tcp:localhost:19003 [in-local -> block]
//	2026/12/16 15:36:38.169500 from 127.0.0.1:37490 accepted http://localhost:19002/ [in-local >> direct]
var connRe = regexp.MustCompile(`^(\d{4}/\d\d/\d\d \d\d:\d\d:\d\d(?:\.\d+)?) from (\S+) accepted (\S+) \[(\S+) (>>|->) (\S+)\]`)

// ParseConn parses one access-log line.
func ParseConn(line string) (Conn, bool) {
	m := connRe.FindStringSubmatch(line)
	if m == nil {
		return Conn{}, false
	}
	c := Conn{In: m[4], Rule: m[5] == "->", Out: m[6], Network: "tcp"}
	layout := "2006/01/02 15:04:05"
	if strings.Contains(m[1], ".") {
		layout = "2006/01/02 15:04:05.000000"
	}
	if t, err := time.ParseInLocation(layout, m[1], time.Local); err == nil {
		c.Time = t.UnixMilli()
	}
	src := m[2]
	if n, rest, ok := strings.Cut(src, ":"); ok && (n == "tcp" || n == "udp") {
		src = rest
	}
	c.Src = src
	dst := m[3]
	switch {
	case strings.HasPrefix(dst, "tcp:"), strings.HasPrefix(dst, "udp:"):
		c.Network, dst = dst[:3], dst[4:]
	case strings.HasPrefix(dst, "http://"), strings.HasPrefix(dst, "https://"):
		port := "80"
		if strings.HasPrefix(dst, "https://") {
			port = "443"
		}
		hp := strings.TrimPrefix(strings.TrimPrefix(dst, "http://"), "https://")
		if i := strings.IndexByte(hp, '/'); i >= 0 {
			hp = hp[:i]
		}
		if !strings.Contains(hp, ":") || strings.HasPrefix(hp, "[") && strings.HasSuffix(hp, "]") {
			hp = net.JoinHostPort(strings.Trim(hp, "[]"), port)
		}
		dst = hp
	}
	host, ps, err := net.SplitHostPort(dst)
	if err != nil {
		c.Host = dst
	} else {
		c.Host = host
		c.Port, _ = strconv.Atoi(ps)
	}
	return c, true
}

// ConnLog keeps the most recent connections in memory (never persisted).
type ConnLog struct {
	mu    sync.Mutex
	items []Conn
	next  int64
	max   int
}

func NewConnLog(max int) *ConnLog { return &ConnLog{max: max, next: 1} }

// Feed consumes a log line; it reports whether the line was a connection record.
func (c *ConnLog) Feed(line string) bool {
	cn, ok := ParseConn(line)
	if !ok {
		return false
	}
	if cn.In != "helper-in" && cn.In != "api" && !strings.HasPrefix(cn.In, "probe-") {
		cn.Proc = lookupProcess(cn.Network, cn.Src)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cn.ID = c.next
	c.next++
	c.items = append(c.items, cn)
	if len(c.items) > c.max {
		c.items = append([]Conn(nil), c.items[len(c.items)-c.max:]...)
	}
	return true
}

// Since returns the connections with ID > since (oldest first) and the last ID.
func (c *ConnLog) Since(since int64, limit int) ([]Conn, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := c.next - 1
	i := 0
	for i < len(c.items) && c.items[i].ID <= since {
		i++
	}
	out := c.items[i:]
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return append([]Conn(nil), out...), last
}

func (c *ConnLog) Clear() {
	c.mu.Lock()
	c.items = nil
	c.mu.Unlock()
}
