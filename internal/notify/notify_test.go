package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"stargate/internal/store"
)

type hook struct {
	mu   sync.Mutex
	got  []map[string]any
	hdrs []http.Header
	fail bool
	srv  *httptest.Server
}

func newHook() *hook {
	h := &hook{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.fail {
			w.WriteHeader(503)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		h.got = append(h.got, m)
		h.hdrs = append(h.hdrs, r.Header)
		w.Write([]byte(`{"code":0}`))
	}))
	return h
}

func (h *hook) n() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.got) }

func mgr(t *testing.T, cfg store.Notify) (*Manager, *store.Notify) {
	t.Helper()
	c := cfg
	c.Norm()
	return New(t.TempDir(), "box", func() store.Notify { return c }, func() string { return "" }), &c
}

func TestThrottleMergesAndRelays(t *testing.T) {
	h := newHook()
	defer h.srv.Close()
	m, _ := mgr(t, store.Notify{Enabled: true, Channel: []*store.NotifyChannel{{ID: "a", Name: "a", Type: "webhook", URL: h.srv.URL, Enabled: true}}})
	now := time.Now()
	for i := 0; i < 5; i++ {
		m.Emit(Event{Type: "node.down", Key: "n1", Msg: "x", Time: now.Add(time.Duration(i) * time.Second)})
	}
	m.Emit(Event{Type: "node.down", Key: "n2", Msg: "y", Time: now}) // other subject: not throttled
	m.Emit(Event{Type: "node.down", Key: "n1", Msg: "z", Time: now.Add(6 * time.Minute)})
	m.flush(context.Background())
	if h.n() != 3 {
		t.Fatalf("want 3 deliveries, got %d", h.n())
	}
	if c := h.got[2]["count"].(float64); c != 5 {
		t.Fatalf("merged count: %v", c)
	}
}

func TestRetryUntilNetworkReturns(t *testing.T) {
	h := newHook()
	defer h.srv.Close()
	m, _ := mgr(t, store.Notify{Enabled: true, Channel: []*store.NotifyChannel{{ID: "a", Name: "a", Type: "webhook", URL: h.srv.URL, Enabled: true}}})
	h.fail = true
	m.Emit(Event{Type: "xray.crash", Msg: "boom", Time: time.Now().Add(-5 * time.Minute)})
	m.flush(context.Background())
	st := m.Status()
	if len(st.Queue) != 1 || st.Queue[0].Tries != 1 || st.Queue[0].LastErr == "" {
		t.Fatalf("should stay queued: %+v", st.Queue)
	}
	m.flush(context.Background()) // backoff not elapsed: no attempt
	if m.Status().Queue[0].Tries != 1 {
		t.Fatal("retried before backoff")
	}
	h.mu.Lock()
	h.fail = false
	h.mu.Unlock()
	m.mu.Lock()
	m.p.Queue[0].Next = time.Now().Add(-time.Second)
	m.mu.Unlock()
	m.flush(context.Background())
	st = m.Status()
	if len(st.Queue) != 0 || h.n() != 1 || !st.History[0].Delayed || st.History[0].Result != "sent" {
		t.Fatalf("not delivered: %+v %d", st, h.n())
	}
	if h.got[0]["delayed"] != true {
		t.Fatal("payload should be marked delayed")
	}
}

func TestQueueSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	c := store.Notify{Enabled: true, Channel: []*store.NotifyChannel{{ID: "a", Name: "a", Type: "webhook", URL: "http://127.0.0.1:1", Enabled: true}}}
	c.Norm()
	cfg := func() store.Notify { return c }
	m := New(dir, "box", cfg, func() string { return "" })
	m.Emit(Event{Type: "xray.crash", Msg: "boom"})
	m2 := New(dir, "box", cfg, func() string { return "" })
	if len(m2.Status().Queue) != 1 {
		t.Fatal("queue lost")
	}
}

func TestLevelsAndSwitches(t *testing.T) {
	h := newHook()
	defer h.srv.Close()
	m, c := mgr(t, store.Notify{Enabled: true, Channel: []*store.NotifyChannel{
		{ID: "all", Name: "all", Type: "webhook", URL: h.srv.URL, Enabled: true},
		{ID: "err", Name: "err", Type: "webhook", URL: h.srv.URL, Enabled: true, MinLevel: "error"},
		{ID: "off", Name: "off", Type: "webhook", URL: h.srv.URL, Enabled: false}}})
	c.Events["node.recovered"] = store.NotifyEvent{Enabled: false}
	c.Events["node.down"] = store.NotifyEvent{Enabled: true, Level: "error"}
	m.Emit(Event{Type: "node.recovered", Msg: "r"})                  // switched off
	m.Emit(Event{Type: "port.conflict", Key: "k", Msg: "warn only"}) // warn: only channel "all"
	m.Emit(Event{Type: "node.down", Key: "k", Msg: "now error"})     // raised to error: both channels
	if q := m.Status().Queue; len(q) != 3 {
		t.Fatalf("queue %d", len(q))
	}
	c.Enabled = false
	m.Emit(Event{Type: "xray.crash", Msg: "ignored"})
	if len(m.Status().Queue) != 3 {
		t.Fatal("global switch ignored")
	}
}

func TestPermanentErrorIsNotRetried(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":19021,"msg":"sign match fail"}`))
	}))
	defer srv.Close()
	m, _ := mgr(t, store.Notify{Enabled: true, Channel: []*store.NotifyChannel{{ID: "a", Name: "a", Type: "feishu", URL: srv.URL, Enabled: true}}})
	m.Emit(Event{Type: "xray.crash", Msg: "boom"})
	m.flush(context.Background())
	st := m.Status()
	if len(st.Queue) != 0 || st.History[0].Result != "failed" || !strings.Contains(st.History[0].Error, "sign") {
		t.Fatalf("%+v", st)
	}
}

func TestSignatures(t *testing.T) {
	// cross-checked against python hmac(key="1599360473\ndemo", msg="") base64
	if got := FeishuSign("demo", 1599360473); got != "l1N0gAcBjdwBvGm1xMjOF0XSyaLRpR7tuO5dHfhAYc8=" {
		t.Fatalf("feishu sign: %s", got)
	}
	a, b := WebhookSign("s", "1", []byte("x")), WebhookSign("s", "2", []byte("x"))
	if a == b || len(a) != 64 {
		t.Fatal("webhook sign")
	}
}

func TestWebhookSignedHeaders(t *testing.T) {
	h := newHook()
	defer h.srv.Close()
	m, _ := mgr(t, store.Notify{Enabled: true})
	ch := &store.NotifyChannel{ID: "a", Type: "webhook", URL: h.srv.URL, Secret: "k", Enabled: true}
	if err := m.TestChannel(context.Background(), ch); err != nil {
		t.Fatal(err)
	}
	if h.hdrs[0].Get("X-StarGate-Signature") == "" || h.got[0]["host"] != "box" {
		t.Fatalf("%v %v", h.hdrs, h.got)
	}
}

func TestBootClassifiesPreviousRun(t *testing.T) {
	h := newHook()
	defer h.srv.Close()
	m, _ := mgr(t, store.Notify{Enabled: true, Channel: []*store.NotifyChannel{{ID: "a", Name: "a", Type: "webhook", URL: h.srv.URL, Enabled: true}}})
	title := func() string { q := m.Status().Queue; return q[len(q)-1].Event.Title }
	m.Boot(time.Now())
	if q := m.Status().Queue; len(q) != 1 || q[0].Event.Type != "service.start" {
		t.Fatalf("first boot: %+v", q)
	}
	// previous run never stopped cleanly and the machine did not reboot: crash
	m.Boot(time.Now())
	if m.Status().Queue[1].Event.Type != "service.abnormal" || !strings.Contains(title(), "异常") {
		t.Fatalf("crash: %+v", m.Status().Queue[1])
	}
	// a clean shutdown followed by a start is a plain restart
	m.writeLife(life{Start: time.Now().Add(-time.Hour).Unix(), Stop: time.Now().Add(-time.Minute).Unix()})
	m.Boot(time.Now().Add(10 * time.Minute)) // later than the throttle window of the first start
	if q := m.Status().Queue; q[len(q)-1].Event.Type != "service.start" {
		t.Fatalf("restart: %+v", q[len(q)-1])
	}
	if _, err := os.Stat(m.state); err != nil {
		t.Fatal(err)
	}
}
