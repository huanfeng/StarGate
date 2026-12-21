package service

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"stargate/internal/notify"
	"stargate/internal/probe"
	"stargate/internal/store"
)

const (
	exitCheckEvery = 45 * time.Second
	exitFailLimit  = 3
)

// exitWatch watches a single-node exit: node groups have their own failover.
type exitWatch struct {
	busy  atomic.Bool
	at    time.Time
	node  string
	fails int
	down  bool
}

// watchExit probes the active single-node exit through StarGate's own proxy and
// raises node.down after a few consecutive failures (node.recovered after).
func (s *Service) watchExit(now time.Time) {
	w := &s.exitW
	if now.Sub(w.at) < exitCheckEvery || !w.busy.CompareAndSwap(false, true) {
		return
	}
	w.at = now
	go func() {
		defer w.busy.Store(false)
		var active, url, label string
		var mode string
		s.st.View(func(d *store.Data) {
			active, url, mode = d.Settings.ActiveNode, d.Settings.TestURL, d.Settings.ProxyMode
			if l, ok := d.NodeLabels()[active]; ok {
				label = l.String()
			}
		})
		if active == "" || strings.HasPrefix(active, "group:") || mode == store.ModeDirect {
			w.node, w.fails, w.down = "", 0, false
			return
		}
		if w.node != active {
			w.node, w.fails, w.down = active, 0, false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		r := probe.Through(ctx, s.HelperAddr(), url, 8*time.Second)
		if r.Err == "" {
			w.fails = 0
			if w.down {
				w.down = false
				s.Logs.Logf("节点恢复: " + label)
				s.Notify.Emit(notify.Event{Type: "node.recovered", Key: active, Title: "节点恢复: " + label,
					Msg: fmt.Sprintf("当前出口节点 %s 已恢复可用(%d ms)。", label, r.Ms)})
			}
			return
		}
		w.fails++
		if w.fails >= exitFailLimit && !w.down {
			w.down = true
			s.Logs.Logf(fmt.Sprintf("节点不可用: %s (%s)", label, r.Err))
			s.Notify.Emit(notify.Event{Type: "node.down", Key: active, Title: "节点不可用: " + label,
				Msg: fmt.Sprintf("当前出口节点 %s 连续 %d 次检测失败: %s", label, w.fails, r.Err)})
		}
	}()
}
