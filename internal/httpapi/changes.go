package httpapi

import (
	"encoding/json"
	"net/http"
	"reflect"

	"stargate/internal/node"
	"stargate/internal/store"
)

// Configuration changes are saved immediately but applied on demand: the
// running proxy keeps its configuration until the admin presses "apply"
// (quick actions such as mode/node switching apply at once).

type nodeConf struct {
	Name     string
	Protocol string
	Address  string
	Port     int
	Params   map[string]string
}

func nodeConfs(ns []*node.Node) map[string]nodeConf {
	out := make(map[string]nodeConf, len(ns))
	for _, n := range ns {
		out[n.ID] = nodeConf{n.Name, n.Protocol, n.Address, n.Port, n.Params}
	}
	return out
}

func jsonEq(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// changedSections names the areas that differ between two data snapshots.
func changedSections(old, cur *store.Data) []string {
	var out []string
	so, sc := old.Settings, cur.Settings
	if so.ActiveNode != sc.ActiveNode {
		out = append(out, "当前节点")
	}
	if so.ProxyMode != sc.ProxyMode {
		out = append(out, "代理模式")
	}
	for _, x := range []*store.Settings{&so, &sc} { // fields that do not affect the running proxy
		x.ActiveNode, x.ProxyMode, x.Enabled = "", "", false
		x.WebListen, x.WebHTTPPort = "", nil // applied by their own endpoint
		x.TestURL, x.SpeedURL, x.GeoBase, x.XrayBase = "", "", "", ""
	}
	if !reflect.DeepEqual(so, sc) {
		out = append(out, "设置")
	}
	if !reflect.DeepEqual(nodeConfs(old.Nodes), nodeConfs(cur.Nodes)) {
		out = append(out, "节点")
	}
	if !jsonEq(old.Groups, cur.Groups) {
		out = append(out, "节点组")
	}
	if !jsonEq(old.Rules, cur.Rules) {
		out = append(out, "分流规则")
	}
	if !jsonEq(old.Devices, cur.Devices) {
		out = append(out, "访问控制")
	}
	if !jsonEq(old.Inbounds, cur.Inbounds) {
		out = append(out, "代理入站")
	}
	return out
}

func (s *Server) changes(w http.ResponseWriter, r *http.Request) (any, error) {
	out := map[string]any{"running": s.Svc.Running(), "pending": false, "sections": []string{}}
	if !s.Svc.Pending() {
		return out, nil
	}
	out["pending"] = true
	if old := s.Svc.Applied(); old != nil {
		s.St.View(func(d *store.Data) { out["sections"] = changedSections(old, d) })
	}
	return out, nil
}

func (s *Server) apply(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Svc.Running() {
		return map[string]any{"applied": false}, nil
	}
	out := s.reload()
	if e, ok := out["reload_error"]; ok {
		return nil, bad("应用失败,原配置继续运行: " + e.(string))
	}
	return out, nil
}

// revert restores the configuration that is currently running. Test results,
// subscriptions and nodes added since then are kept.
func (s *Server) revert(w http.ResponseWriter, r *http.Request) (any, error) {
	old := s.Svc.Applied()
	if old == nil {
		return nil, bad("代理未运行,没有可撤销的更改")
	}
	err := s.St.Update(func(d *store.Data) error {
		enabled := d.Settings.Enabled
		d.Settings = old.Settings
		d.Settings.Enabled = enabled
		d.Groups, d.Rules, d.Devices, d.Inbounds = old.Groups, old.Rules, old.Devices, old.Inbounds
		have := map[string]*node.Node{}
		for _, n := range d.Nodes {
			have[n.ID] = n
		}
		for _, o := range old.Nodes {
			if n := have[o.ID]; n != nil {
				n.Name, n.Protocol, n.Address, n.Port, n.Params = o.Name, o.Protocol, o.Address, o.Port, o.Params
			} else {
				d.Nodes = append(d.Nodes, o)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"pending": s.Svc.Pending()}, nil
}
