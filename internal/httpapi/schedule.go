package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"stargate/internal/notify"
	"strconv"
	"strings"
	"sync"
	"time"

	"stargate/internal/core"
	"stargate/internal/store"
)

var taskNames = map[string]string{store.TaskSubs: "订阅更新", store.TaskGeo: "规则数据更新", store.TaskXray: "Xray 内核更新"}

type scheduler struct {
	mu      sync.Mutex
	started time.Time
	running map[string]bool
}

// AutoRefresh runs scheduled tasks (subscriptions, geodata, Xray) until ctx
// is done. Schedules are re-read every minute, so UI changes apply at once.
func (s *Server) AutoRefresh(ctx context.Context) {
	s.sched.mu.Lock()
	s.sched.started = time.Now()
	s.sched.mu.Unlock()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.checkSubExpiry()
		for name := range taskNames {
			if next := s.nextRun(name); !next.IsZero() && !time.Now().Before(next) {
				s.runTask(ctx, name)
			}
		}
	}
}

func (s *Server) nextRun(name string) time.Time {
	var sc store.Schedule
	var last time.Time
	s.St.View(func(d *store.Data) {
		sc = d.Schedule(name)
		if t := d.Tasks[name]; t != nil && t.LastRun > 0 {
			last = time.Unix(t.LastRun, 0)
		}
	})
	s.sched.mu.Lock()
	since := s.sched.started
	s.sched.mu.Unlock()
	if since.IsZero() {
		since = time.Now()
	}
	if name == store.TaskSubs && last.IsZero() {
		// never ran under the scheduler: start from the newest subscription update
		s.St.View(func(d *store.Data) {
			for _, x := range d.Subscriptions {
				if t, err := time.Parse(time.RFC3339, x.Updated); err == nil && t.After(last) {
					last = t
				}
			}
		})
	}
	return sc.Next(last, since)
}

// runTask runs one task synchronously and records its result.
func (s *Server) runTask(ctx context.Context, name string) {
	s.sched.mu.Lock()
	if s.sched.running == nil {
		s.sched.running = map[string]bool{}
	}
	if s.sched.running[name] {
		s.sched.mu.Unlock()
		return
	}
	s.sched.running[name] = true
	s.sched.mu.Unlock()
	defer func() {
		s.sched.mu.Lock()
		delete(s.sched.running, name)
		s.sched.mu.Unlock()
	}()
	s.Svc.Logs.Logf("[stargate] 定时任务开始: " + taskNames[name])
	msg, err := s.task(ctx, name)
	st := &store.TaskState{LastRun: time.Now().Unix(), OK: err == nil, Message: msg}
	if err != nil {
		st.Message = err.Error()
	}
	s.Svc.Logs.Logf("[stargate] 定时任务" + map[bool]string{true: "完成", false: "失败"}[st.OK] + ": " + taskNames[name] + " - " + st.Message)
	_ = s.St.Update(func(d *store.Data) error {
		if d.Tasks == nil {
			d.Tasks = map[string]*store.TaskState{}
		}
		d.Tasks[name] = st
		return nil
	})
}

func (s *Server) task(ctx context.Context, name string) (string, error) {
	switch name {
	case store.TaskSubs:
		var n int
		s.St.View(func(d *store.Data) { n = len(d.Subscriptions) })
		if n == 0 {
			return "没有订阅", nil
		}
		out, err := s.RefreshSubs(ctx, "")
		if err != nil {
			return "", err
		}
		var parts []string
		failed := 0
		for _, r := range out["results"].([]map[string]any) {
			if e, ok := r["error"]; ok {
				failed++
				parts = append(parts, fmt.Sprintf("%v 失败: %v", r["name"], e))
			} else {
				parts = append(parts, fmt.Sprintf("%v: %v 个节点,新增 %v", r["name"], r["total"], r["added"]))
			}
		}
		msg := strings.Join(parts, ";")
		if failed > 0 {
			return "", fmt.Errorf("%s", msg)
		}
		return msg, nil
	case store.TaskGeo, store.TaskXray:
		var set store.Settings
		s.St.View(func(d *store.Data) { set = d.Settings })
		cl, _ := s.downloadClient(30 * time.Second)
		comps := core.GeoFiles
		if name == store.TaskXray {
			comps = []string{"xray"}
		}
		var parts []string
		for _, c := range comps {
			cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
			update := true
			if c == "xray" {
				if _, ok := installRootOK(set.XrayBin); !ok {
					cancel()
					return "", fmt.Errorf("Xray 不是由 StarGate 安装的,无法自动更新")
				}
				r, err := core.CheckXray(cctx, cl, set.XrayBase, set.XrayBin)
				update = err != nil || r.Update
			} else {
				r, err := core.CheckGeo(cctx, cl, set.GeoBase, set.AssetDir, c)
				update = err != nil || r.Update
			}
			cancel()
			if !update {
				parts = append(parts, c+" 已是最新")
				continue
			}
			if _, err := s.startCoreJob(c); err != nil {
				return "", err
			}
			j := s.waitJob(ctx, "core:"+c)
			if j == nil {
				continue
			}
			if j.Err != "" {
				return strings.Join(append(parts, c+" 失败: "+j.Err), ";"), fmt.Errorf("%s 更新失败: %s", c, j.Err)
			}
			parts = append(parts, c+" "+j.Msg)
		}
		return strings.Join(parts, ";"), nil
	}
	return "", fmt.Errorf("未知任务")
}

func installRootOK(bin string) (string, bool) {
	st := core.GetStatus(bin, "")
	return bin, st.Managed
}

type scheduleView struct {
	Name     string           `json:"name"`
	Label    string           `json:"label"`
	Schedule store.Schedule   `json:"schedule"`
	State    *store.TaskState `json:"state,omitempty"`
	Next     int64            `json:"next,omitempty"`
	Running  bool             `json:"running"`
}

func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) (any, error) {
	out := []scheduleView{}
	for _, name := range []string{store.TaskSubs, store.TaskGeo, store.TaskXray} {
		v := scheduleView{Name: name, Label: taskNames[name]}
		s.St.View(func(d *store.Data) {
			v.Schedule = d.Schedule(name)
			if t := d.Tasks[name]; t != nil {
				c := *t
				v.State = &c
			}
		})
		if n := s.nextRun(name); !n.IsZero() {
			v.Next = n.Unix()
		}
		s.sched.mu.Lock()
		v.Running = s.sched.running[name]
		s.sched.mu.Unlock()
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) putSchedule(w http.ResponseWriter, r *http.Request) (any, error) {
	name := r.PathValue("name")
	if taskNames[name] == "" {
		return nil, notFound("未知任务")
	}
	var in store.Schedule
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil && in.Enabled {
		return nil, bad(err.Error())
	}
	err := s.St.Update(func(d *store.Data) error {
		if d.Schedules == nil {
			d.Schedules = map[string]*store.Schedule{}
		}
		d.Schedules[name] = &in
		return nil
	})
	return nil, err
}

func (s *Server) runSchedule(w http.ResponseWriter, r *http.Request) (any, error) {
	name := r.PathValue("name")
	if taskNames[name] == "" {
		return nil, notFound("未知任务")
	}
	go s.runTask(context.Background(), name)
	return nil, nil
}

// checkSubExpiry raises sub.expiring for subscriptions that end within a week
// or have used 90% of their traffic (the event's own throttle makes it daily).
func (s *Server) checkSubExpiry() {
	type warn struct{ id, name, why string }
	var ws []warn
	s.St.View(func(d *store.Data) {
		for _, x := range d.Subscriptions {
			if x.Expire > 0 {
				if left := time.Until(time.Unix(x.Expire, 0)); left < 7*24*time.Hour {
					why := "将在 " + time.Unix(x.Expire, 0).Format("2006-01-02") + " 到期"
					if left <= 0 {
						why = "已于 " + time.Unix(x.Expire, 0).Format("2006-01-02") + " 到期"
					}
					ws = append(ws, warn{x.ID + "/expire", x.Name, why})
				}
			}
			if x.Total > 0 && float64(x.Upload+x.Download) >= 0.9*float64(x.Total) {
				ws = append(ws, warn{x.ID + "/quota", x.Name, "流量已用 " + strconv.Itoa(int(100*float64(x.Upload+x.Download)/float64(x.Total))) + "%"})
			}
		}
	})
	for _, w := range ws {
		s.Svc.Notify.Emit(notify.Event{Type: "sub.expiring", Key: w.id, Title: "订阅提醒: " + w.name, Msg: "订阅「" + w.name + "」" + w.why + "。"})
	}
}
