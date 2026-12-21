// Package notify delivers StarGate's global notifications (Feishu bots and generic
// webhooks): events are graded, filtered per user choice, throttled, and kept
// in a persistent queue that is retried with backoff until the network is back.
package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"stargate/internal/socks"
	"stargate/internal/store"
)

// Def describes one event type.
type Def struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Desc     string `json:"desc"`
	Group    string `json:"group"`
	Level    string `json:"level"`              // default level
	Default  bool   `json:"default"`            // on by default
	Throttle int    `json:"throttle,omitempty"` // minimum seconds, 0 = global setting
}

// Catalog lists every event StarGate can send.
var Catalog = []Def{
	{"service.start", "服务启动", "StarGate 启动(含正常重启、机器重启后启动)", "服务", "info", true, 0},
	{"service.abnormal", "异常重启", "上次未正常退出:进程崩溃、被强杀或机器断电/死机后启动", "服务", "error", true, 0},
	{"service.stop", "服务停止", "StarGate 正常退出", "服务", "info", false, 0},
	{"xray.crash", "Xray 崩溃", "Xray 进程意外退出(会自动重启)", "服务", "error", true, 0},
	{"proxy.error", "代理启动/应用失败", "启动或重载配置失败,含端口被占用", "服务", "error", true, 0},
	{"port.conflict", "端口冲突", "运行中发现其它程序占用了 StarGate 的端口", "服务", "warn", true, 0},
	{"node.down", "节点不可用", "当前出口(单节点)连续检测失败", "节点", "warn", true, 0},
	{"node.recovered", "节点恢复", "当前出口节点恢复可用", "节点", "info", true, 0},
	{"failover.switch", "节点组转移", "节点组切换了实际使用的节点", "节点", "warn", true, 0},
	{"failover.alldown", "节点组全部不可用", "节点组内所有节点都检测失败", "节点", "error", true, 0},
	{"sub.failed", "订阅更新失败", "订阅拉取或解析失败", "订阅", "warn", true, 0},
	{"sub.expiring", "订阅将到期/流量将用尽", "7 天内到期,或已用流量超过 90%", "订阅", "warn", true, 86400},
	{"auth.blocked", "登录被封禁", "同一来源多次登录失败而被暂时封禁", "安全", "warn", true, 0},
}

func def(t string) *Def {
	for i := range Catalog {
		if Catalog[i].Type == t {
			return &Catalog[i]
		}
	}
	return nil
}

var levels = map[string]int{"info": 0, "warn": 1, "error": 2}

func levelOK(l string) string {
	if _, ok := levels[l]; ok {
		return l
	}
	return "info"
}

// Event is what the rest of StarGate emits.
type Event struct {
	Type  string         `json:"type"`
	Key   string         `json:"key,omitempty"` // subject, for throttling (node ID, group ID, ...)
	Title string         `json:"title,omitempty"`
	Msg   string         `json:"message"`
	Level string         `json:"level,omitempty"` // empty = the event's configured level
	Time  time.Time      `json:"time"`
	Data  map[string]any `json:"data,omitempty"`
}

// Item is one pending delivery.
type Item struct {
	ID      string    `json:"id"`
	Channel string    `json:"channel"`
	Name    string    `json:"channel_name"`
	Event   Event     `json:"event"`
	Level   string    `json:"level"`
	Count   int       `json:"count,omitempty"` // occurrences merged by throttling
	Tries   int       `json:"tries"`
	Next    time.Time `json:"next"`
	Created time.Time `json:"created"`
	LastErr string    `json:"last_error,omitempty"`
}

// Record is one history line.
type Record struct {
	Time    time.Time `json:"time"`
	Channel string    `json:"channel"`
	Type    string    `json:"type"`
	Level   string    `json:"level"`
	Title   string    `json:"title"`
	Result  string    `json:"result"` // sent|failed|dropped
	Error   string    `json:"error,omitempty"`
	Tries   int       `json:"tries,omitempty"`
	Delayed bool      `json:"delayed,omitempty"`
}

type persisted struct {
	Queue   []*Item  `json:"queue"`
	History []Record `json:"history"`
}

type throttle struct {
	last       time.Time
	suppressed int
}

// Manager owns the queue and the delivery loop.
type Manager struct {
	Host  string // shown in messages
	cfg   func() store.Notify
	proxy func() string // StarGate's own SOCKS address while running, "" otherwise
	path  string

	mu    sync.Mutex
	p     persisted
	thr   map[string]*throttle
	wake  chan struct{}
	seq   int
	state string // lifecycle file
}

const (
	maxQueue   = 200
	maxHistory = 100
)

// New creates a manager keeping its files in dir.
func New(dir, host string, cfg func() store.Notify, proxy func() string) *Manager {
	m := &Manager{Host: host, cfg: cfg, proxy: proxy, path: filepath.Join(dir, "notify.json"),
		thr: map[string]*throttle{}, wake: make(chan struct{}, 1), state: filepath.Join(dir, "lifecycle.json")}
	if b, err := os.ReadFile(m.path); err == nil {
		_ = json.Unmarshal(b, &m.p)
	}
	return m
}

func (m *Manager) saveLocked() {
	b, err := json.Marshal(m.p)
	if err != nil {
		return
	}
	tmp := m.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, m.path)
	}
}

func (m *Manager) hist(r Record) {
	m.p.History = append(m.p.History, r)
	if len(m.p.History) > maxHistory {
		m.p.History = append([]Record(nil), m.p.History[len(m.p.History)-maxHistory:]...)
	}
}

// Emit reports an event: it is dropped when notifications or this event are
// off, merged when throttled, and otherwise queued for every channel that
// accepts its level. It never blocks on the network.
func (m *Manager) Emit(e Event) {
	d := def(e.Type)
	if d == nil {
		return
	}
	c := m.cfg()
	if !c.Enabled {
		return
	}
	on, level := d.Default, d.Level
	if o, ok := c.Events[e.Type]; ok {
		on = o.Enabled
		if o.Level != "" {
			level = o.Level
		}
	}
	if !on {
		return
	}
	if e.Level != "" {
		level = e.Level
	}
	level = levelOK(level)
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if e.Title == "" {
		e.Title = d.Name
	}
	win := time.Duration(c.Throttle) * time.Second
	if d.Throttle > 0 {
		win = time.Duration(d.Throttle) * time.Second
	}
	key := e.Type + "|" + e.Key
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.thr[key]
	if t == nil {
		t = &throttle{}
		m.thr[key] = t
	}
	if !t.last.IsZero() && e.Time.Sub(t.last) < win {
		t.suppressed++
		return
	}
	count := t.suppressed + 1
	t.last, t.suppressed = e.Time, 0
	for _, ch := range c.Channel {
		if !ch.Enabled || levels[level] < levels[levelOK(ch.MinLevel)] {
			continue
		}
		m.seq++
		m.p.Queue = append(m.p.Queue, &Item{ID: strconv.FormatInt(e.Time.UnixNano(), 36) + "-" + strconv.Itoa(m.seq),
			Channel: ch.ID, Name: ch.Name, Event: e, Level: level, Count: count, Next: time.Now(), Created: e.Time})
	}
	if len(m.p.Queue) > maxQueue {
		drop := len(m.p.Queue) - maxQueue
		for _, it := range m.p.Queue[:drop] {
			m.hist(Record{Time: time.Now(), Channel: it.Name, Type: it.Event.Type, Level: it.Level, Title: it.Event.Title, Result: "dropped", Error: "队列已满", Tries: it.Tries})
		}
		m.p.Queue = append([]*Item(nil), m.p.Queue[drop:]...)
	}
	m.saveLocked()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func backoff(tries int) time.Duration {
	d := 30 * time.Second << min(tries, 5)
	return min(d, 10*time.Minute)
}

// Run delivers the queue until ctx is done.
func (m *Manager) Run(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		m.flush(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-m.wake:
		}
	}
}

func (m *Manager) channel(id string) *store.NotifyChannel {
	for _, c := range m.cfg().Channel {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (m *Manager) flush(ctx context.Context) {
	now := time.Now()
	m.mu.Lock()
	due := make([]*Item, 0, len(m.p.Queue))
	for _, it := range m.p.Queue {
		if !it.Next.After(now) {
			due = append(due, it)
		}
	}
	m.mu.Unlock()
	blocked := map[string]bool{} // a channel that just failed is left alone until the next round
	maxAge := time.Duration(m.cfg().MaxAge) * time.Hour
	for _, it := range due {
		if ctx.Err() != nil {
			return
		}
		if blocked[it.Channel] {
			continue
		}
		ch := m.channel(it.Channel)
		var err error
		permanent := false
		switch {
		case ch == nil || !ch.Enabled:
			err, permanent = errors.New("通道已删除或停用"), true
		case !m.cfg().Enabled:
			err, permanent = errors.New("通知已关闭"), true
		default:
			err = m.send(ctx, ch, it)
			var pe permErr
			permanent = errors.As(err, &pe)
		}
		m.mu.Lock()
		it.Tries++
		switch {
		case err == nil:
			m.remove(it)
			m.hist(Record{Time: time.Now(), Channel: it.Name, Type: it.Event.Type, Level: it.Level, Title: it.Event.Title,
				Result: "sent", Tries: it.Tries, Delayed: time.Since(it.Created) > time.Minute})
		case permanent || time.Since(it.Created) > maxAge:
			m.remove(it)
			why := err.Error()
			if !permanent {
				why = "超过保留时间仍未送达: " + why
			}
			m.hist(Record{Time: time.Now(), Channel: it.Name, Type: it.Event.Type, Level: it.Level, Title: it.Event.Title,
				Result: "failed", Error: why, Tries: it.Tries})
		default:
			it.LastErr, it.Next = err.Error(), time.Now().Add(backoff(it.Tries-1))
			blocked[it.Channel] = true
		}
		m.saveLocked()
		m.mu.Unlock()
		if err == nil {
			select { // stay under the bots' rate limits
			case <-ctx.Done():
				return
			case <-time.After(400 * time.Millisecond):
			}
		}
	}
}

func (m *Manager) remove(it *Item) {
	q := m.p.Queue[:0]
	for _, x := range m.p.Queue {
		if x != it {
			q = append(q, x)
		}
	}
	m.p.Queue = q
}

// permErr marks a failure that retrying cannot fix (bad URL, bad secret...).
type permErr struct{ error }

func (e permErr) Unwrap() error { return e.error }

// Test sends a message right away (not queued) and returns what went wrong.
func (m *Manager) Test(ctx context.Context, id string) error {
	ch := m.channel(id)
	if ch == nil {
		return errors.New("通道不存在")
	}
	e := Event{Type: "test", Title: "StarGate 测试通知", Msg: "收到这条消息说明通道配置正确。", Time: time.Now()}
	return m.send(ctx, ch, &Item{Event: e, Level: "info", Count: 1, Created: e.Time})
}

// TestChannel sends to an unsaved channel definition.
func (m *Manager) TestChannel(ctx context.Context, ch *store.NotifyChannel) error {
	e := Event{Type: "test", Title: "StarGate 测试通知", Msg: "收到这条消息说明通道配置正确。", Time: time.Now()}
	return m.send(ctx, ch, &Item{Event: e, Level: "info", Count: 1, Created: e.Time})
}

func (m *Manager) client(ch *store.NotifyChannel) (*http.Client, error) {
	if ch.ViaProxy {
		p := m.proxy()
		if p == "" {
			return nil, errors.New("StarGate 代理未运行,无法经代理发送")
		}
		return socks.HTTPClient(p, 20*time.Second), nil
	}
	return socks.DirectClient(20 * time.Second), nil
}

var levelTitle = map[string]string{"info": "信息", "warn": "警告", "error": "错误"}

// text is the human-readable body shared by all channel types.
func (m *Manager) text(it *Item) string {
	var b strings.Builder
	b.WriteString(it.Event.Msg)
	if it.Count > 1 {
		fmt.Fprintf(&b, "\n(节流期间共发生 %d 次)", it.Count)
	}
	fmt.Fprintf(&b, "\n主机: %s", m.Host)
	fmt.Fprintf(&b, "\n时间: %s", it.Event.Time.Format("2006-01-02 15:04:05"))
	if time.Since(it.Event.Time) > time.Minute {
		b.WriteString("(补发)")
	}
	return b.String()
}

func (m *Manager) send(ctx context.Context, ch *store.NotifyChannel, it *Item) error {
	if !strings.HasPrefix(ch.URL, "http://") && !strings.HasPrefix(ch.URL, "https://") {
		return permErr{errors.New("通道地址必须以 http:// 或 https:// 开头")}
	}
	cl, err := m.client(ch)
	if err != nil {
		return err
	}
	var body []byte
	hdr := http.Header{"Content-Type": {"application/json"}}
	now := time.Now()
	switch ch.Type {
	case "feishu":
		body = feishuBody(ch.Secret, now, it, m.text(it))
	default:
		body, _ = json.Marshal(map[string]any{"event": it.Event.Type, "level": it.Level, "title": it.Event.Title,
			"message": it.Event.Msg, "key": it.Event.Key, "time": it.Event.Time.Format(time.RFC3339), "host": m.Host,
			"count": max(it.Count, 1), "delayed": time.Since(it.Event.Time) > time.Minute, "data": it.Event.Data})
		if ch.Secret != "" {
			ts := strconv.FormatInt(now.Unix(), 10)
			hdr.Set("X-StarGate-Timestamp", ts)
			hdr.Set("X-StarGate-Signature", WebhookSign(ch.Secret, ts, body))
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, strings.NewReader(string(body)))
	if err != nil {
		return permErr{err}
	}
	req.Header = hdr
	resp, err := cl.Do(req)
	if err != nil {
		return shortNetErr(err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return permErr{fmt.Errorf("HTTP %d: %s", resp.StatusCode, trim(string(rb)))}
	}
	if ch.Type == "feishu" {
		var r struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			SC   int    `json:"StatusCode"`
			SM   string `json:"StatusMessage"`
		}
		if json.Unmarshal(rb, &r) == nil && (r.Code != 0 || r.SC != 0) {
			msg := r.Msg + r.SM
			if r.Code == 11232 { // frequency limit: try again later
				return errors.New("飞书限流: " + msg)
			}
			return permErr{fmt.Errorf("飞书拒绝(%d): %s", r.Code+r.SC, msg)}
		}
	}
	return nil
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func shortNetErr(err error) error {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && len(s) > 120 {
		s = s[i+2:]
	}
	return errors.New(s)
}

// WebhookSign is hex(HMAC-SHA256(secret, timestamp + "." + body)).
func WebhookSign(secret, ts string, body []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(ts + "."))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// FeishuSign implements the custom-bot signature: HMAC-SHA256 keyed with
// "timestamp\nsecret" over an empty message, base64 encoded.
func FeishuSign(secret string, ts int64) string {
	h := hmac.New(sha256.New, []byte(strconv.FormatInt(ts, 10)+"\n"+secret))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

var feishuColor = map[string]string{"info": "blue", "warn": "orange", "error": "red"}

func feishuBody(secret string, now time.Time, it *Item, text string) []byte {
	m := map[string]any{
		"msg_type": "interactive",
		"card": map[string]any{
			"header": map[string]any{
				"title":    map[string]any{"tag": "plain_text", "content": "[" + levelTitle[it.Level] + "] " + it.Event.Title},
				"template": feishuColor[it.Level],
			},
			"elements": []any{map[string]any{"tag": "div", "text": map[string]any{"tag": "plain_text", "content": text}}},
		},
	}
	if secret != "" {
		m["timestamp"] = strconv.FormatInt(now.Unix(), 10)
		m["sign"] = FeishuSign(secret, now.Unix())
	}
	b, _ := json.Marshal(m)
	return b
}

// Status is what the API shows.
type Status struct {
	Queue   []Item   `json:"queue"`
	History []Record `json:"history"` // newest first
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{Queue: []Item{}, History: []Record{}}
	for _, it := range m.p.Queue {
		st.Queue = append(st.Queue, *it)
	}
	for i := len(m.p.History) - 1; i >= 0; i-- {
		st.History = append(st.History, m.p.History[i])
	}
	sort.SliceStable(st.Queue, func(i, j int) bool { return st.Queue[i].Created.Before(st.Queue[j].Created) })
	return st
}

// ClearQueue drops everything still waiting.
func (m *Manager) ClearQueue() {
	m.mu.Lock()
	m.p.Queue = nil
	m.saveLocked()
	m.mu.Unlock()
}
