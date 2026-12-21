package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"stargate/internal/notify"
	"strings"
	"time"

	"stargate/internal/node"
	"stargate/internal/socks"
	"stargate/internal/store"
	"stargate/internal/sub"
)

type subView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	URL       string `json:"url"` // shown in full: this is a personal, authenticated console
	UserAgent string `json:"user_agent"`
	Updated   string `json:"updated"`
	LastError string `json:"last_error"`
	NodeCount int    `json:"node_count"`
	Exclude   string `json:"exclude"`
	ViaProxy  bool   `json:"via_proxy"`
	Upload    int64  `json:"upload"`
	Download  int64  `json:"download"`
	Total     int64  `json:"total"`
	Expire    int64  `json:"expire"`
}

func (s *Server) listSubs(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []subView{}
	s.St.View(func(d *store.Data) {
		for _, x := range d.Subscriptions {
			host := ""
			if u, err := url.Parse(x.URL); err == nil {
				host = u.Host
			}
			c := 0
			for _, n := range d.Nodes {
				if n.SubscriptionID == x.ID && !n.Stale {
					c++
				}
			}
			out = append(out, subView{x.ID, x.Name, host, x.URL, x.UserAgent, x.Updated, x.LastError, c,
				x.Exclude, x.ViaProxy, x.Upload, x.Download, x.Total, x.Expire})
		}
	})
	return out, nil
}

type subForm struct {
	Name      string `json:"name"`
	URL       string `json:"url"` // empty on update = keep the current one
	UserAgent string `json:"user_agent"`
	Exclude   string `json:"exclude"`
	ViaProxy  bool   `json:"via_proxy"`
}

func (f *subForm) check(requireURL bool) error {
	f.Name, f.URL, f.UserAgent = strings.TrimSpace(f.Name), strings.TrimSpace(f.URL), strings.TrimSpace(f.UserAgent)
	if f.URL != "" || requireURL {
		u, err := url.Parse(f.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return bad("订阅地址必须是 http(s) 链接")
		}
	}
	if _, err := regexp.Compile(f.Exclude); err != nil {
		return bad("过滤表达式无效: " + err.Error())
	}
	return nil
}

func (s *Server) addSub(w http.ResponseWriter, r *http.Request) (any, error) {
	var in subForm
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := in.check(true); err != nil {
		return nil, err
	}
	name := in.Name
	if name == "" {
		u, _ := url.Parse(in.URL)
		name = u.Host
	}
	x := &store.Subscription{ID: newID(), Name: name, URL: in.URL, UserAgent: in.UserAgent, Exclude: in.Exclude, ViaProxy: in.ViaProxy}
	_ = s.St.Update(func(d *store.Data) error { d.Subscriptions = append(d.Subscriptions, x); return nil })
	return map[string]string{"id": x.ID}, nil
}

func (s *Server) updateSub(w http.ResponseWriter, r *http.Request) (any, error) {
	var in subForm
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := in.check(false); err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	err := s.St.Update(func(d *store.Data) error {
		for _, x := range d.Subscriptions {
			if x.ID == id {
				if in.Name != "" {
					x.Name = in.Name
				}
				if in.URL != "" {
					x.URL = in.URL
				}
				x.UserAgent, x.Exclude, x.ViaProxy = in.UserAgent, in.Exclude, in.ViaProxy
				return nil
			}
		}
		return notFound("订阅不存在")
	})
	return nil, err
}

func (s *Server) deleteSub(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	return s.mutate(func(d *store.Data) error {
		idx := -1
		for i, x := range d.Subscriptions {
			if x.ID == id {
				idx = i
			}
		}
		if idx < 0 {
			return notFound("订阅不存在")
		}
		for _, n := range d.Nodes {
			if n.SubscriptionID == id {
				if refs := nodeRefs(d, n.ID); len(refs) > 0 {
					return conflict(fmt.Sprintf("订阅中的节点「%s」正在被使用(%s),请先切换", n.Name, strings.Join(refs, "、")))
				}
			}
		}
		d.Subscriptions = append(d.Subscriptions[:idx], d.Subscriptions[idx+1:]...)
		kept := d.Nodes[:0]
		for _, n := range d.Nodes {
			if n.SubscriptionID != id {
				kept = append(kept, n)
			}
		}
		d.Nodes = kept
		return nil
	})
}

func (s *Server) refreshSubs(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.RefreshSubs(r.Context(), r.PathValue("id"))
}

// RefreshSubs fetches and merges subscriptions (all when only == ""), then
// reloads the proxy. Shared by the HTTP handler and the auto-refresh loop.
func (s *Server) RefreshSubs(ctx context.Context, only string) (map[string]any, error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	var subs []store.Subscription
	s.St.View(func(d *store.Data) {
		for _, x := range d.Subscriptions {
			if only == "" || x.ID == only {
				subs = append(subs, *x)
			}
		}
	})
	if len(subs) == 0 {
		return nil, notFound("没有可更新的订阅")
	}
	// Apply refreshed nodes right away only when the admin has no unapplied
	// edits of their own; otherwise leave everything for their "apply".
	wasPending := s.Svc.Pending()
	results := []map[string]any{}
	for _, x := range subs {
		var client *http.Client
		var err error
		if x.ViaProxy {
			if s.Svc.Running() {
				client = socks.HTTPClient(s.Svc.HelperAddr(), 45*time.Second)
			} else {
				err = errors.New("设置了经代理更新,但透明代理未启用")
			}
		}
		var body []byte
		var info *sub.Info
		if err == nil {
			fctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			body, info, err = sub.FetchInfo(fctx, x.URL, x.UserAgent, client)
			cancel()
		}
		res := map[string]any{"id": x.ID, "name": x.Name}
		var added, stale, removed, dropped int
		var nodes []*node.Node
		var skipped []string
		if err == nil {
			nodes, skipped = sub.Parse(body)
			nodes, dropped, err = sub.Filter(nodes, x.Exclude)
			if err == nil && len(nodes) == 0 {
				err = errors.New("订阅中没有可用节点(已保留旧节点)")
			}
		}
		_ = s.St.Update(func(d *store.Data) error {
			for _, y := range d.Subscriptions {
				if y.ID != x.ID {
					continue
				}
				if err != nil {
					y.LastError = err.Error()
					return nil
				}
				added, stale = d.MergeSubscription(y.ID, nodes)
				removed = d.PruneStale(y.ID)
				y.Updated, y.LastError = time.Now().Format(time.RFC3339), ""
				if info != nil {
					y.Upload, y.Download, y.Total, y.Expire = info.Upload, info.Download, info.Total, info.Expire
				}
			}
			return nil
		})
		if err != nil {
			res["error"] = err.Error()
			s.Svc.Notify.Emit(notify.Event{Type: "sub.failed", Key: x.ID, Title: "订阅更新失败: " + x.Name,
				Msg: "订阅「" + x.Name + "」更新失败: " + err.Error()})
		} else {
			res["total"], res["added"], res["stale"], res["removed"], res["skipped"], res["filtered"] =
				len(nodes), added, stale-removed, removed, len(skipped), dropped
		}
		results = append(results, res)
	}
	out := map[string]any{}
	if wasPending {
		out["pending"] = s.Svc.Pending()
	} else {
		out = s.reload()
	}
	out["results"] = results
	return out, nil
}
