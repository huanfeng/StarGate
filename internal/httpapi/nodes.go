package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"stargate/internal/node"
	"stargate/internal/probe"
	"stargate/internal/store"
	"stargate/internal/sub"
)

type nodeView struct {
	ID             string                     `json:"id"`
	Name           string                     `json:"name"`
	Protocol       string                     `json:"protocol"`
	Address        string                     `json:"address"`
	Port           int                        `json:"port"`
	Transport      string                     `json:"transport"`
	Security       string                     `json:"security"`
	SubscriptionID string                     `json:"subscription_id,omitempty"`
	Stale          bool                       `json:"stale,omitempty"`
	Tests          map[string]node.TestResult `json:"tests"`
	Active         bool                       `json:"active"`
	NeedsPin       bool                       `json:"needs_pin,omitempty"`
}

func toView(n *node.Node, active string) nodeView {
	sec := n.Params["security"]
	if sec == "" {
		sec = "none"
	}
	tr := n.Params["type"]
	if n.Protocol == "hysteria2" {
		tr = "quic"
	}
	if n.Tests == nil {
		n.Tests = map[string]node.TestResult{}
	}
	return nodeView{ID: n.ID, Name: n.Name, Protocol: n.Protocol, Address: n.Address, Port: n.Port, Transport: tr,
		Security: sec, SubscriptionID: n.SubscriptionID, Stale: n.Stale, Tests: n.Tests,
		Active: n.ID == active, NeedsPin: n.NeedsPin()}
}

func (s *Server) listNodes(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []nodeView{}
	s.St.View(func(d *store.Data) {
		for _, n := range d.Nodes {
			out = append(out, toView(n, d.Settings.ActiveNode))
		}
	})
	return out, nil
}

// nodeForm is the editable representation of a node (includes secrets; the
// API is admin-only and the edit form needs them).
type nodeForm struct {
	ID       string            `json:"id,omitempty"`
	Name     string            `json:"name"`
	Protocol string            `json:"protocol"`
	Address  string            `json:"address"`
	Port     int               `json:"port"`
	Params   map[string]string `json:"params"`
	SubID    string            `json:"subscription_id,omitempty"`
}

func (f *nodeForm) toNode() (*node.Node, error) {
	n := &node.Node{Name: strings.TrimSpace(f.Name), Protocol: f.Protocol, Address: strings.TrimSpace(f.Address), Port: f.Port, Params: map[string]string{}}
	for k, v := range f.Params {
		if v = strings.TrimSpace(v); v != "" {
			n.Params[k] = v
		}
	}
	if n.Params["pcs"] != "" {
		n.Params["pcs"] = node.NormalizeFingerprint(n.Params["pcs"])
	}
	if err := n.Validate(); err != nil {
		return nil, bad(err.Error())
	}
	if n.Name == "" {
		n.Name = net.JoinHostPort(n.Address, strconv.Itoa(n.Port))
	}
	return n, nil
}

func (s *Server) getNode(w http.ResponseWriter, r *http.Request) (any, error) {
	var out *nodeForm
	s.St.View(func(d *store.Data) {
		if n := d.Node(r.PathValue("id")); n != nil {
			out = &nodeForm{ID: n.ID, Name: n.Name, Protocol: n.Protocol, Address: n.Address, Port: n.Port, Params: n.Params, SubID: n.SubscriptionID}
		}
	})
	if out == nil {
		return nil, notFound("节点不存在")
	}
	return out, nil
}

func (s *Server) createNode(w http.ResponseWriter, r *http.Request) (any, error) {
	var in nodeForm
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	n, err := in.toNode()
	if err != nil {
		return nil, err
	}
	n.ID = n.StableKey()
	err = s.St.Update(func(d *store.Data) error {
		if d.Node(n.ID) != nil {
			return conflict("相同的节点已存在")
		}
		d.Nodes = append(d.Nodes, n)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": n.ID}, nil
}

// updateNode keeps the node ID so groups/rules/selection stay valid. Edits to
// subscription nodes are overwritten by the next refresh (the UI warns).
func (s *Server) updateNode(w http.ResponseWriter, r *http.Request) (any, error) {
	var in nodeForm
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	n, err := in.toNode()
	if err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	return s.mutate(func(d *store.Data) error {
		old := d.Node(id)
		if old == nil {
			return notFound("节点不存在")
		}
		old.Name, old.Protocol, old.Address, old.Port, old.Params = n.Name, n.Protocol, n.Address, n.Port, n.Params
		old.Tests = nil
		return nil
	})
}

func (s *Server) importNodes(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	nodes, skipped := sub.Parse([]byte(in.Text))
	if len(nodes) == 0 {
		msg := "没有识别到可用的节点链接"
		if len(skipped) > 0 {
			msg += ": " + skipped[0]
		}
		return nil, bad(msg)
	}
	added := 0
	_ = s.St.Update(func(d *store.Data) error {
		for _, n := range nodes {
			if d.Node(n.ID) == nil {
				d.Nodes = append(d.Nodes, n)
				added++
			}
		}
		return nil
	})
	return map[string]any{"added": added, "duplicate": len(nodes) - added, "skipped": len(skipped), "skipped_reasons": firstN(skipped, 5)}, nil
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	if s == nil {
		return []string{}
	}
	return s
}

// nodeRefs describes what references a node (blocks deletion).
func nodeRefs(d *store.Data, id string) []string {
	var refs []string
	if d.Settings.ActiveNode == id {
		refs = append(refs, "当前全局节点")
	}
	for _, g := range d.Groups {
		for _, m := range g.Nodes {
			if m == id {
				refs = append(refs, "节点组「"+g.Name+"」")
			}
		}
	}
	for _, rl := range d.Rules {
		if rl.Target == "node:"+id {
			refs = append(refs, "规则「"+rl.Name+"」")
		}
	}
	for _, ib := range d.Inbounds {
		if ib.Target == "node:"+id {
			refs = append(refs, "代理入站「"+ib.Name+"」")
		}
	}
	return refs
}

func (s *Server) deleteNode(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	err := s.St.Update(func(d *store.Data) error {
		if refs := nodeRefs(d, id); len(refs) > 0 {
			return conflict("该节点正在被使用: " + strings.Join(refs, "、"))
		}
		for i, n := range d.Nodes {
			if n.ID == id {
				d.Nodes = append(d.Nodes[:i], d.Nodes[i+1:]...)
				return nil
			}
		}
		return notFound("节点不存在")
	})
	return nil, err
}

func (s *Server) deleteNodes(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, id := range in.IDs {
		want[id] = true
	}
	deleted, kept := 0, 0
	_ = s.St.Update(func(d *store.Data) error {
		out := d.Nodes[:0]
		for _, n := range d.Nodes {
			if want[n.ID] {
				if len(nodeRefs(d, n.ID)) == 0 {
					deleted++
					continue
				}
				kept++
			}
			out = append(out, n)
		}
		d.Nodes = out
		return nil
	})
	return map[string]int{"deleted": deleted, "kept": kept}, nil
}

func (s *Server) selectNode(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	return s.mutateApply(func(d *store.Data) error {
		if d.Node(id) == nil {
			return notFound("节点不存在")
		}
		d.Settings.ActiveNode = id
		return nil
	})
}

func (s *Server) nodeLink(w http.ResponseWriter, r *http.Request) (any, error) {
	var link string
	s.St.View(func(d *store.Data) {
		if n := d.Node(r.PathValue("id")); n != nil {
			link = n.Link()
		}
	})
	if link == "" {
		return nil, notFound("节点不存在")
	}
	return map[string]string{"link": link}, nil
}

// fetchPin connects to a TLS (TCP) node and returns the SHA-256 of its leaf
// certificate, to be confirmed by the admin and stored as "pcs".
func (s *Server) fetchPin(w http.ResponseWriter, r *http.Request) (any, error) {
	var n *node.Node
	s.St.View(func(d *store.Data) {
		if x := d.Node(r.PathValue("id")); x != nil {
			c := *x
			n = &c
		}
	})
	if n == nil {
		return nil, notFound("节点不存在")
	}
	if n.Protocol == "hysteria2" {
		return nil, bad("hysteria2 使用 QUIC,无法自动获取证书指纹,请向服务商索取 pinSHA256")
	}
	if n.Params["security"] != "tls" {
		return nil, bad("该节点未使用 TLS")
	}
	sni := n.Params["sni"]
	if sni == "" {
		sni = n.Params["host"]
	}
	if sni == "" {
		sni = n.Address
	}
	d := &net.Dialer{Timeout: 6 * time.Second}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	raw, err := d.DialContext(ctx, "tcp", net.JoinHostPort(n.Address, strconv.Itoa(n.Port)))
	if err != nil {
		return nil, bad("连接失败: " + err.Error())
	}
	defer raw.Close()
	// Verification is skipped on purpose: we only read the certificate so the
	// admin can pin it; nothing is sent over this connection.
	tc := tls.Client(raw, &tls.Config{ServerName: sni, InsecureSkipVerify: true}) //nolint:gosec
	_ = tc.SetDeadline(time.Now().Add(8 * time.Second))
	if err := tc.Handshake(); err != nil {
		return nil, bad("TLS 握手失败: " + err.Error())
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil, bad("服务器未提供证书")
	}
	sum := sha256.Sum256(certs[0].Raw)
	return map[string]string{"pcs": hex.EncodeToString(sum[:]), "subject": certs[0].Subject.String(),
		"issuer": certs[0].Issuer.String(), "not_after": certs[0].NotAfter.Format(time.RFC3339)}, nil
}

// testNodes starts a background test of one kind (see probe.Kinds) for the
// given nodes (empty = all non-stale). Results are stored on the nodes as
// they arrive; the UI polls GET /api/nodes/test and the node list.
func (s *Server) testNodes(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Kind string   `json:"kind"`
		IDs  []string `json:"ids"`
	}
	_ = decode(r, &in) // empty body = defaults
	if in.Kind == "" {
		in.Kind = probe.KindTCP
	}
	label, ok := testLabels[in.Kind]
	if !ok {
		return nil, bad("未知的测试类型")
	}
	want := map[string]bool{}
	for _, id := range in.IDs {
		want[id] = true
	}
	var nodes []*node.Node
	var set store.Settings
	s.St.View(func(d *store.Data) {
		set = d.Settings
		for _, n := range d.Nodes {
			if (len(want) == 0 && !n.Stale) || want[n.ID] {
				c := *n
				nodes = append(nodes, &c)
			}
		}
	})
	if len(nodes) == 0 {
		return nil, bad("没有可测试的节点")
	}
	if in.Kind != probe.KindTCP && in.Kind != probe.KindICMP {
		if _, err := os.Stat(set.XrayBin); err != nil {
			return nil, bad("未找到 Xray,无法进行该测试")
		}
	}
	timeout := 3 * time.Minute
	if in.Kind == probe.KindSpeed {
		timeout = time.Duration(len(nodes))*25*time.Second + time.Minute
	}
	cfg := probe.Config{Bin: set.XrayBin, AssetDir: set.AssetDir, WorkDir: set.RuntimeDir, URL: set.TestURL,
		Timeout: 8 * time.Second, SpeedURL: set.SpeedURL, SpeedTime: 8 * time.Second}
	return s.jobs.start("nodetest", label, len(nodes), timeout, func(ctx context.Context, p *progress) (string, error) {
		// Clear the previous results of this kind so the UI shows progress.
		s.St.Mutate(func(d *store.Data) {
			for _, n := range nodes {
				if x := d.Node(n.ID); x != nil {
					delete(x.Tests, in.Kind)
				}
			}
		})
		var ok atomic.Int32
		err := probe.Run(ctx, in.Kind, cfg, nodes, func(id string, res probe.Result) {
			tr := node.TestResult{Value: res.Value(), Err: res.Err, At: time.Now().Unix()}
			if res.Err == "" {
				ok.Add(1)
			}
			s.St.Mutate(func(d *store.Data) {
				if x := d.Node(id); x != nil {
					x.SetTest(in.Kind, tr)
				}
			})
			p.step()
		})
		_ = s.St.Save()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d 个成功,%d 个失败", ok.Load(), len(nodes)-int(ok.Load())), nil
	})
}

var testLabels = map[string]string{
	probe.KindTCP:   "TCP 延迟测试",
	probe.KindICMP:  "ICMP Ping",
	probe.KindReal:  "真连接延迟测试",
	probe.KindUDP:   "UDP 延迟测试",
	probe.KindSpeed: "下载速度测试",
}

func (s *Server) testStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	if j := s.jobs.get("nodetest"); j != nil {
		return j, nil
	}
	return map[string]any{"running": false}, nil
}

func (s *Server) testCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	s.jobs.cancel("nodetest")
	return nil, nil
}
