package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type life struct {
	Start int64 `json:"start"`
	Stop  int64 `json:"stop,omitempty"` // 0 = never stopped cleanly
}

// Boot records this start and announces how the previous run ended: a clean
// stop or a crash, and whether the machine rebooted in between.
func (m *Manager) Boot(now time.Time) {
	var prev life
	had := false
	if b, err := os.ReadFile(m.state); err == nil && json.Unmarshal(b, &prev) == nil && prev.Start > 0 {
		had = true
	}
	m.writeLife(life{Start: now.Unix()})
	boot := bootTime()
	rebooted := had && !boot.IsZero() && boot.Unix() > prev.Start && boot.Before(now)
	switch {
	case !had:
		m.Emit(Event{Type: "service.start", Msg: "StarGate 已启动。", Time: now})
	case prev.Stop == 0 && rebooted:
		m.Emit(Event{Type: "service.abnormal", Title: "机器异常重启后服务启动", Time: now,
			Msg: fmt.Sprintf("上次运行(自 %s)没有正常退出,且机器在此期间重启过:可能是断电、死机或强制重启。", ts(prev.Start))})
	case prev.Stop == 0:
		m.Emit(Event{Type: "service.abnormal", Title: "服务异常重启", Time: now,
			Msg: fmt.Sprintf("上次运行(自 %s)没有正常退出,机器没有重启:StarGate 进程崩溃或被强制结束。", ts(prev.Start))})
	case rebooted:
		m.Emit(Event{Type: "service.start", Title: "机器重启后服务启动", Time: now, Msg: "机器已重启,StarGate 已随之启动。"})
	default:
		m.Emit(Event{Type: "service.start", Title: "服务已重启", Time: now,
			Msg: fmt.Sprintf("StarGate 已重新启动(上次于 %s 正常退出)。", ts(prev.Stop))})
	}
}

// Shutdown marks a clean exit.
func (m *Manager) Shutdown() {
	var cur life
	if b, err := os.ReadFile(m.state); err == nil {
		_ = json.Unmarshal(b, &cur)
	}
	cur.Stop = time.Now().Unix()
	m.writeLife(cur)
	m.Emit(Event{Type: "service.stop", Msg: "StarGate 正常退出。"})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	m.flush(ctx) // best effort; whatever fails stays queued for the next start
}

func ts(u int64) string { return time.Unix(u, 0).Format("2006-01-02 15:04:05") }

func (m *Manager) writeLife(l life) {
	b, _ := json.Marshal(l)
	_ = os.WriteFile(m.state, b, 0o600)
}
