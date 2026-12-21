package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"stargate/internal/compile/xray"
	"stargate/internal/store"
)

type connView struct {
	ID      int64  `json:"id"`
	Time    int64  `json:"t"`
	Src     string `json:"src"`
	Network string `json:"net"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	In      string `json:"in"`
	Out     string `json:"out"`
	Kind    string `json:"kind"` // node | direct | block | dns | other
	Rule    bool   `json:"rule"` // a routing rule matched (false = default route)
	Proc    string `json:"proc,omitempty"`
	Self    bool   `json:"self"` // StarGate's own traffic (checks, tests)
}

// listConns returns the connections after ?since= (incremental polling).
func (s *Server) listConns(w http.ResponseWriter, r *http.Request) (any, error) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 3000 {
		limit = 1000
	}
	items, last := s.Svc.Conns.Since(since, limit)
	inNames := map[string]string{xray.TagTProxy: "透明代理", xray.TagDNSIn: "DNS 劫持", xray.TagHelper: "StarGate 内部", xray.TagAPI: "StarGate 内部", xray.TagTun: "TUN"}
	outNames := map[string]string{"direct": "直连", "block": "阻断", "dns-out": "DNS"}
	var enabled bool
	s.St.View(func(d *store.Data) {
		enabled = !d.Settings.NoAccessLog
		for _, ib := range d.Inbounds {
			for _, t := range xray.InboundTags(ib) {
				inNames[t] = ib.Name
			}
		}
		for id, l := range nodeLabels(d) {
			outNames[xray.NodeTag(id)] = l
		}
	})
	name := func(m map[string]string, tag string) string {
		if v, ok := m[tag]; ok {
			return v
		}
		return tag
	}
	out := make([]connView, 0, len(items))
	for _, c := range items {
		kind := "other"
		switch {
		case strings.HasPrefix(c.Out, "node-"):
			kind = "node"
		case c.Out == "direct":
			kind = "direct"
		case c.Out == "block":
			kind = "block"
		case c.Out == "dns-out":
			kind = "dns"
		}
		out = append(out, connView{ID: c.ID, Time: c.Time, Src: c.Src, Network: c.Network, Host: c.Host, Port: c.Port,
			In: name(inNames, c.In), Out: name(outNames, c.Out), Kind: kind, Rule: c.Rule, Proc: c.Proc, Self: c.In == xray.TagHelper || c.In == xray.TagAPI || strings.HasPrefix(c.In, xray.ProbePrefix)})
	}
	return map[string]any{"enabled": enabled, "running": s.Svc.Running(), "items": out, "last": last}, nil
}

func (s *Server) clearConns(w http.ResponseWriter, r *http.Request) (any, error) {
	s.Svc.Conns.Clear()
	return nil, nil
}

func (s *Server) clearLogs(w http.ResponseWriter, r *http.Request) (any, error) {
	s.Svc.Logs.Clear()
	return nil, nil
}

// setTun switches the TUN adapter (quick action, applied immediately).
func (s *Server) setTun(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.SetTun(in.Enabled)
}

// SetTun is the in-process variant used by the tray.
func (s *Server) SetTun(on bool) error {
	if err := s.Svc.SetTun(on); err != nil {
		return bad(err.Error())
	}
	out := s.reload()
	if e, ok := out["reload_error"].(string); ok {
		return bad(e)
	}
	return nil
}

// Elevate restarts StarGate with administrator rights (set by the desktop client).
func (s *Server) elevate(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Elevate == nil {
		return nil, bad("当前运行方式不支持提权重启")
	}
	if err := s.Elevate(); err != nil {
		return nil, bad("提权失败: " + err.Error())
	}
	return map[string]bool{"restarting": true}, nil
}
