package service

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"stargate/internal/compile/xray"
	"stargate/internal/notify"
	"stargate/internal/probe"
	"stargate/internal/procattr"
	"stargate/internal/store"
)

// Failover keeps one preferred member of every failover group in use.
//
// The compiled balancer is only a switch (`xray api bo` pins it to one
// outbound); this manager health-checks the members through per-node loopback
// SOCKS inbounds and moves the pin, so switching needs no Xray restart.

// FOMember is the live state of one group member (priority order).
type FOMember struct {
	NodeID string `json:"node_id"`
	Name   string `json:"name"`
	Known  bool   `json:"known"` // at least one check ran
	OK     bool   `json:"ok"`
	Ms     int    `json:"ms,omitempty"`
	Err    string `json:"error,omitempty"`
	At     int64  `json:"at,omitempty"` // unix ms of the last check
}

// FOState is the live state of a failover group.
type FOState struct {
	GroupID string              `json:"group_id"`
	Name    string              `json:"name"`
	Current string              `json:"current"` // node ID the balancer is pinned to
	Fails   int                 `json:"fails"`   // consecutive failures of the current node
	Since   int64               `json:"since"`   // unix ms of the last switch
	Down    bool                `json:"down"`    // no member answered
	Check   store.FailoverCheck `json:"check"`
	Members []FOMember          `json:"members"`
}

// FOEvent is one switch.
type FOEvent struct {
	Time    int64  `json:"t"`
	GroupID string `json:"group_id"`
	Group   string `json:"group"`
	From    string `json:"from"`
	To      string `json:"to"`
	Reason  string `json:"reason"`
}

type foGroup struct {
	m       *failover
	cfg     xray.FailoverGroup
	mu      sync.Mutex
	state   FOState
	cur     int
	fails   int
	up      map[int]int // consecutive successes of preferred members (failback)
	last    time.Time   // last switch
	nudge   chan struct{}
	alerted bool
}

type failover struct {
	s      *Service
	cancel context.CancelFunc
	wg     sync.WaitGroup
	groups []*foGroup
	api    int
	bin    string
}

const foMaxEvents = 100

// startFailover launches the managers for the compiled failover groups.
func (s *Service) startFailover(info *xray.Info, set store.Settings) {
	s.stopFailover()
	if info == nil || len(info.Failover) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &failover{s: s, cancel: cancel, api: set.APIPort, bin: set.XrayBin}
	names := map[string]string{}
	s.st.View(func(d *store.Data) {
		for id, l := range d.NodeLabels() {
			names[id] = l.String() // unique, with the subscription: same-named nodes are told apart in logs
		}
	})
	for _, g := range info.Failover {
		fg := &foGroup{m: f, cfg: g, up: map[int]int{}, nudge: make(chan struct{}, 1)}
		fg.state = FOState{GroupID: g.ID, Name: g.Name, Check: g.Check}
		for _, mem := range g.Members {
			fg.state.Members = append(fg.state.Members, FOMember{NodeID: mem.NodeID, Name: names[mem.NodeID]})
		}
		fg.state.Current = g.Members[0].NodeID
		f.groups = append(f.groups, fg)
		f.wg.Add(1)
		go func() { defer f.wg.Done(); fg.run(ctx) }()
	}
	s.foMu.Lock()
	s.fo = f
	s.foMu.Unlock()
}

func (s *Service) stopFailover() {
	s.foMu.Lock()
	f := s.fo
	s.fo = nil
	s.foMu.Unlock()
	if f != nil {
		f.cancel()
		f.wg.Wait()
	}
}

func (s *Service) foGet() *failover {
	s.foMu.Lock()
	defer s.foMu.Unlock()
	return s.fo
}

// FailoverStatus returns the live state of the failover groups in use.
func (s *Service) FailoverStatus() []FOState {
	f := s.foGet()
	if f == nil {
		return nil
	}
	out := make([]FOState, 0, len(f.groups))
	for _, g := range f.groups {
		g.mu.Lock()
		st := g.state
		st.Members = append([]FOMember(nil), g.state.Members...)
		g.mu.Unlock()
		out = append(out, st)
	}
	return out
}

// FailoverEvents returns the recent switches, newest first.
func (s *Service) FailoverEvents() []FOEvent {
	s.foMu.Lock()
	defer s.foMu.Unlock()
	out := make([]FOEvent, len(s.foEvents))
	for i, e := range s.foEvents {
		out[len(out)-1-i] = e
	}
	return out
}

func (s *Service) addFOEvent(e FOEvent) {
	s.foMu.Lock()
	s.foEvents = append(s.foEvents, e)
	if len(s.foEvents) > foMaxEvents {
		s.foEvents = append([]FOEvent(nil), s.foEvents[len(s.foEvents)-foMaxEvents:]...)
	}
	s.foMu.Unlock()
	s.Logs.Logf(fmt.Sprintf("故障转移[%s]: %s -> %s(%s)", e.Group, e.From, e.To, e.Reason))
	s.Notify.Emit(notify.Event{Type: "failover.switch", Key: e.GroupID, Title: "节点组转移: " + e.Group,
		Msg:  fmt.Sprintf("节点组「%s」已从 %s 切换到 %s。原因: %s", e.Group, e.From, e.To, e.Reason),
		Data: map[string]any{"group": e.Group, "from": e.From, "to": e.To, "reason": e.Reason}})
}

// FailoverCheck triggers an immediate round of checks.
func (s *Service) FailoverCheck(groupID string) error {
	g := s.foGroup(groupID)
	if g == nil {
		return errors.New("该节点组没有在运行的故障转移")
	}
	select {
	case g.nudge <- struct{}{}:
	default:
	}
	return nil
}

// FailoverSwitch pins a group to a member by hand.
func (s *Service) FailoverSwitch(groupID, nodeID string) error {
	g := s.foGroup(groupID)
	if g == nil {
		return errors.New("该节点组没有在运行的故障转移")
	}
	for i, m := range g.cfg.Members {
		if m.NodeID == nodeID {
			return g.switchTo(context.Background(), i, "手动切换")
		}
	}
	return errors.New("节点不在该组中")
}

func (s *Service) foGroup(id string) *foGroup {
	if f := s.foGet(); f != nil {
		for _, g := range f.groups {
			if g.cfg.ID == id {
				return g
			}
		}
	}
	return nil
}

// override pins the balancer to an outbound tag.
func (f *failover) override(parent context.Context, tag, outbound string) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.bin, "api", "bo", "--server=127.0.0.1:"+strconv.Itoa(f.api), "-b", tag, outbound)
	procattr.Set(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("切换失败: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (g *foGroup) pin(ctx context.Context, i int) error {
	var err error
	for try := 0; try < 5; try++ { // the API port may need a moment after start
		if err = g.m.override(ctx, g.cfg.Tag, g.cfg.Members[i].OutTag); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return err
}

func (g *foGroup) name(i int) string { return g.state.Members[i].Name }

func (g *foGroup) switchTo(ctx context.Context, i int, reason string) error {
	if err := g.pin(ctx, i); err != nil {
		return err
	}
	g.mu.Lock()
	from := g.state.Members[g.cur].Name
	changed := i != g.cur
	g.cur, g.fails, g.up, g.last = i, 0, map[int]int{}, time.Now()
	g.state.Current, g.state.Fails, g.state.Since, g.state.Down = g.cfg.Members[i].NodeID, 0, g.last.UnixMilli(), false
	to := g.state.Members[i].Name
	g.alerted = false
	g.mu.Unlock()
	if changed {
		g.m.s.addFOEvent(FOEvent{Time: time.Now().UnixMilli(), GroupID: g.cfg.ID, Group: g.cfg.Name, From: from, To: to, Reason: reason})
	}
	return nil
}

// check probes the given members concurrently and records the results.
func (g *foGroup) check(ctx context.Context, idx []int) map[int]bool {
	res := map[int]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	timeout := time.Duration(g.cfg.Check.Timeout) * time.Second
	for _, i := range idx {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := probe.Through(ctx, "127.0.0.1:"+strconv.Itoa(g.cfg.Members[i].ProbePort), g.cfg.Check.URL, timeout)
			if ctx.Err() != nil {
				return
			}
			g.mu.Lock()
			m := &g.state.Members[i]
			m.Known, m.OK, m.Ms, m.Err, m.At = true, r.Err == "", r.Ms, r.Err, time.Now().UnixMilli()
			g.mu.Unlock()
			mu.Lock()
			res[i] = r.Err == ""
			mu.Unlock()
		}()
	}
	wg.Wait()
	return res
}

func (g *foGroup) all(except int) []int {
	var out []int
	for i := range g.cfg.Members {
		if i != except {
			out = append(out, i)
		}
	}
	return out
}

func (g *foGroup) run(ctx context.Context) {
	// Start pinned to the preferred member, then verify.
	if err := g.pin(ctx, 0); err != nil {
		g.m.s.Logs.Logf(fmt.Sprintf("故障转移[%s]: %v", g.cfg.Name, err))
	}
	res := g.check(ctx, g.all(-1))
	if ctx.Err() != nil {
		return
	}
	if !res[0] {
		for i := 1; i < len(g.cfg.Members); i++ {
			if res[i] {
				_ = g.switchTo(ctx, i, "启动检测:优先节点不可用")
				break
			}
		}
	}
	every := time.Duration(g.cfg.Check.Interval) * time.Second
	for tick := 1; ; tick++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		case <-g.nudge:
		}
		g.step(ctx, tick)
	}
}

func (g *foGroup) step(ctx context.Context, tick int) {
	c := g.cfg.Check
	g.mu.Lock()
	cur := g.cur
	g.mu.Unlock()
	idx := []int{cur}
	failback := !c.NoFailback
	if failback {
		for i := 0; i < cur; i++ {
			idx = append(idx, i)
		}
	}
	if tick%4 == 0 { // refresh the status of the idle members now and then
		idx = g.all(-1)
	}
	res := g.check(ctx, idx)
	if ctx.Err() != nil {
		return
	}
	g.mu.Lock()
	if ok, ran := res[cur]; ran {
		if ok {
			g.fails = 0
		} else {
			g.fails++
		}
		g.state.Fails = g.fails
	}
	fails := g.fails
	var back = -1
	if failback {
		for i := 0; i < cur; i++ {
			ok, ran := res[i]
			if !ran {
				continue
			}
			if ok {
				g.up[i]++
			} else {
				g.up[i] = 0
			}
			if back < 0 && g.up[i] >= max(c.Fails, 2) && time.Since(g.last) >= time.Duration(c.Cooldown)*time.Second {
				back = i
			}
		}
	}
	g.mu.Unlock()
	if back >= 0 && fails == 0 {
		_ = g.switchTo(ctx, back, "优先节点已恢复")
		return
	}
	if fails < c.Fails {
		return
	}
	// The current node is down: take the first healthy member in priority order.
	others := g.check(ctx, g.all(cur))
	if ctx.Err() != nil {
		return
	}
	for i := range g.cfg.Members {
		if i != cur && others[i] {
			_ = g.switchTo(ctx, i, fmt.Sprintf("连续 %d 次检测失败", fails))
			return
		}
	}
	g.mu.Lock()
	g.state.Down = true
	first := !g.alerted
	g.alerted = true
	g.mu.Unlock()
	if first {
		g.m.s.Logs.Logf(fmt.Sprintf("故障转移[%s]: 所有节点均不可用,保持当前节点", g.cfg.Name))
		g.m.s.Notify.Emit(notify.Event{Type: "failover.alldown", Key: g.cfg.ID, Title: "节点组全部不可用: " + g.cfg.Name,
			Msg: fmt.Sprintf("节点组「%s」内所有节点都检测失败,保持当前节点。", g.cfg.Name)})
	}
}
