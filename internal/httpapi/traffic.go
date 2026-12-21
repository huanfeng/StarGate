package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"stargate/internal/store"
)

type trafficItem struct {
	Tag  string `json:"tag"`
	Name string `json:"name"`
	Sub  string `json:"sub,omitempty"` // node: subscription name
	Kind string `json:"kind"`          // node | direct
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

type trafficDay struct {
	Date       string `json:"date"`
	ProxyUp    int64  `json:"proxy_up"`
	ProxyDown  int64  `json:"proxy_down"`
	DirectUp   int64  `json:"direct_up"`
	DirectDown int64  `json:"direct_down"`
}

// GET /api/traffic?days=N (0 = all time): persistent per-node totals.
func (s *Server) traffic(w http.ResponseWriter, r *http.Request) (any, error) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days < 0 || days > 400 {
		days = 0
	}
	total, list, reset := s.Svc.Traffic.Query(days, time.Now())
	names, subs := map[string]string{}, map[string]string{}
	s.St.View(func(d *store.Data) {
		for id, l := range d.NodeLabels() {
			names["node-"+id], subs["node-"+id] = l.Short(), l.Tag
		}
	})
	items := []trafficItem{}
	for tag, v := range total {
		it := trafficItem{Tag: tag, Up: v.Up, Down: v.Down}
		if tag == "direct" {
			it.Kind, it.Name = "direct", "直连"
		} else {
			it.Kind, it.Name, it.Sub = "node", names[tag], subs[tag]
			if it.Name == "" {
				it.Name = "(已删除的节点)"
			}
		}
		items = append(items, it)
	}
	daily := []trafficDay{}
	for _, d := range list {
		x := trafficDay{Date: d.Date}
		for tag, v := range d.Tags {
			if tag == "direct" {
				x.DirectUp, x.DirectDown = v.Up, v.Down
			} else if strings.HasPrefix(tag, "node-") {
				x.ProxyUp += v.Up
				x.ProxyDown += v.Down
			}
		}
		daily = append(daily, x)
	}
	return map[string]any{"days": days, "items": items, "daily": daily, "reset": reset}, nil
}

// POST /api/traffic/reset {"tag": "node-xxx" | "all"}: clears the totals.
func (s *Server) resetTraffic(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Tag string `json:"tag"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Tag != "all" && in.Tag != "direct" && !strings.HasPrefix(in.Tag, "node-") {
		return nil, bad("tag 应为 all、direct 或 node-<id>")
	}
	now := time.Now()
	s.Svc.Traffic.Reset(in.Tag, now)
	if err := s.Svc.Traffic.Save(now); err != nil {
		return nil, err
	}
	return nil, nil
}
