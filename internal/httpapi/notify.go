package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"stargate/internal/notify"
	"stargate/internal/store"
)

func (s *Server) getNotify(w http.ResponseWriter, r *http.Request) (any, error) {
	var n store.Notify
	s.St.View(func(d *store.Data) { n = d.Notify })
	n.Norm()
	if n.Channel == nil {
		n.Channel = []*store.NotifyChannel{}
	}
	return map[string]any{"config": n, "catalog": notify.Catalog, "status": s.Svc.Notify.Status()}, nil
}

func (s *Server) notifyStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.Svc.Notify.Status(), nil
}

func checkChannel(c *store.NotifyChannel) error {
	c.Name, c.URL, c.Secret = strings.TrimSpace(c.Name), strings.TrimSpace(c.URL), strings.TrimSpace(c.Secret)
	if c.Type != "feishu" && c.Type != "webhook" {
		return bad("通道类型只能是 feishu 或 webhook")
	}
	if !strings.HasPrefix(c.URL, "http://") && !strings.HasPrefix(c.URL, "https://") {
		return bad("通道地址必须以 http:// 或 https:// 开头")
	}
	switch c.MinLevel {
	case "", "info", "warn", "error":
	default:
		return bad("最低级别只能是 info、warn、error")
	}
	if c.Name == "" {
		c.Name = map[string]string{"feishu": "飞书", "webhook": "Webhook"}[c.Type]
	}
	return nil
}

func (s *Server) putNotify(w http.ResponseWriter, r *http.Request) (any, error) {
	var in store.Notify
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, c := range in.Channel {
		if err := checkChannel(c); err != nil {
			return nil, err
		}
		if c.ID == "" || seen[c.ID] {
			c.ID = newID()
		}
		seen[c.ID] = true
	}
	for t, e := range in.Events {
		if !validEvent(t) {
			return nil, bad("未知的事件类型: " + t)
		}
		switch e.Level {
		case "", "info", "warn", "error":
		default:
			return nil, bad("事件级别只能是 info、warn、error")
		}
	}
	in.Throttle = min(max(in.Throttle, 0), 86400)
	in.MaxAge = min(max(in.MaxAge, 0), 24*14)
	in.Norm()
	if err := s.St.Update(func(d *store.Data) error { d.Notify = in; return nil }); err != nil {
		return nil, err
	}
	return s.getNotify(w, r)
}

func validEvent(t string) bool {
	for _, d := range notify.Catalog {
		if d.Type == t {
			return true
		}
	}
	return false
}

// testNotify sends a message to a saved channel (by id) or to an unsaved
// definition from the edit dialog.
func (s *Server) testNotify(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		ID      string               `json:"id"`
		Channel *store.NotifyChannel `json:"channel"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var err error
	if in.Channel != nil {
		if err = checkChannel(in.Channel); err != nil {
			return nil, err
		}
		err = s.Svc.Notify.TestChannel(ctx, in.Channel)
	} else {
		err = s.Svc.Notify.Test(ctx, in.ID)
	}
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) clearNotifyQueue(w http.ResponseWriter, r *http.Request) (any, error) {
	s.Svc.Notify.ClearQueue()
	return s.Svc.Notify.Status(), nil
}
