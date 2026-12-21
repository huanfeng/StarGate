package service

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Traffic keeps persistent per-outbound traffic totals in daily buckets
// (kept for a year), so usage can be viewed per period and reset.
type Traffic struct {
	mu    sync.Mutex
	path  string
	days  map[string]map[string]*Stat // "2006-01-02" -> outbound tag -> bytes
	reset string                      // RFC3339 time of the last full reset
	dirty bool
	last  map[string]Stat // last absolute Xray counters
}

const trafficKeepDays = 400

type trafficFile struct {
	Days  map[string]map[string]*Stat `json:"days"`
	Reset string                      `json:"reset,omitempty"`
}

// NewTraffic loads (or starts) the accounting file at path.
func NewTraffic(path string) *Traffic {
	t := &Traffic{path: path, days: map[string]map[string]*Stat{}, last: map[string]Stat{}}
	if b, err := os.ReadFile(path); err == nil {
		var f trafficFile
		if json.Unmarshal(b, &f) == nil && f.Days != nil {
			t.days, t.reset = f.Days, f.Reset
		}
	}
	return t
}

// Add accumulates the growth of the absolute counters in cur (outbound tag ->
// counters of the running Xray) since the previous call. A counter that went
// backwards means Xray restarted: its whole value is new traffic.
func (t *Traffic) Add(cur map[string]Stat, now time.Time) map[string]Stat {
	t.mu.Lock()
	defer t.mu.Unlock()
	delta := map[string]Stat{}
	day := now.Format("2006-01-02")
	for tag, c := range cur {
		p := t.last[tag]
		d := Stat{Up: c.Up - p.Up, Down: c.Down - p.Down}
		if d.Up < 0 || d.Down < 0 {
			d = c
		}
		t.last[tag] = c
		if d.Up == 0 && d.Down == 0 {
			continue
		}
		delta[tag] = d
		b := t.days[day]
		if b == nil {
			b = map[string]*Stat{}
			t.days[day] = b
		}
		s := b[tag]
		if s == nil {
			s = &Stat{}
			b[tag] = s
		}
		s.Up += d.Up
		s.Down += d.Down
		t.dirty = true
	}
	return delta
}

// Forget drops the remembered counters (Xray stopped).
func (t *Traffic) Forget() {
	t.mu.Lock()
	t.last = map[string]Stat{}
	t.mu.Unlock()
}

// TrafficDay is one day's totals of every outbound.
type TrafficDay struct {
	Date string          `json:"date"`
	Tags map[string]Stat `json:"tags"`
}

// Query returns, for the last `days` days (0 = everything), the totals per
// outbound tag and the per-day breakdown (oldest first).
func (t *Traffic) Query(days int, now time.Time) (map[string]Stat, []TrafficDay, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	from := ""
	if days > 0 {
		from = now.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	}
	total := map[string]Stat{}
	var list []TrafficDay
	keys := make([]string, 0, len(t.days))
	for d := range t.days {
		keys = append(keys, d)
	}
	sort.Strings(keys)
	for _, d := range keys {
		if d < from {
			continue
		}
		day := TrafficDay{Date: d, Tags: map[string]Stat{}}
		for tag, s := range t.days[d] {
			day.Tags[tag] = *s
			x := total[tag]
			x.Up += s.Up
			x.Down += s.Down
			total[tag] = x
		}
		list = append(list, day)
	}
	return total, list, t.reset
}

// Reset clears one outbound ("node-xxx") or everything ("" or "all").
func (t *Traffic) Reset(tag string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tag == "" || tag == "all" {
		t.days = map[string]map[string]*Stat{}
		t.reset = now.Format(time.RFC3339)
	} else {
		for d, b := range t.days {
			delete(b, tag)
			if len(b) == 0 {
				delete(t.days, d)
			}
		}
	}
	t.dirty = true
}

// Save writes the file when something changed (and prunes old days).
func (t *Traffic) Save(now time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.dirty {
		return nil
	}
	cut := now.AddDate(0, 0, -trafficKeepDays).Format("2006-01-02")
	for d := range t.days {
		if d < cut {
			delete(t.days, d)
		}
	}
	b, err := json.Marshal(trafficFile{Days: t.days, Reset: t.reset})
	if err != nil {
		return err
	}
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, t.path); err != nil {
		return err
	}
	t.dirty = false
	return nil
}

// Speed is the current throughput in bytes per second.
type Speed struct {
	ProxyUp, ProxyDown, DirectUp, DirectDown float64
}

// outboundCounters keeps the traffic of real outbounds (nodes, direct) only.
func outboundCounters(all map[string]*Stat) map[string]Stat {
	out := map[string]Stat{}
	for k, v := range all {
		tag, ok := strings.CutPrefix(k, "outbound>>>")
		if !ok {
			continue
		}
		if tag == "direct" || strings.HasPrefix(tag, "node-") {
			out[tag] = *v
		}
	}
	return out
}

// sampleOnce reads Xray's counters, adds them to the accounting and updates
// the live speed.
func (s *Service) sampleOnce(now time.Time) {
	delta := s.account(now)
	if delta == nil {
		return
	}
	s.mu.Lock()
	dt := now.Sub(s.sampleAt).Seconds()
	if !s.sampleAt.IsZero() && dt > 0 {
		var sp Speed
		for tag, d := range delta {
			if tag == "direct" {
				sp.DirectUp, sp.DirectDown = float64(d.Up)/dt, float64(d.Down)/dt
			} else {
				sp.ProxyUp += float64(d.Up) / dt
				sp.ProxyDown += float64(d.Down) / dt
			}
		}
		s.speed = sp
	}
	s.sampleAt = now
	s.mu.Unlock()
}

// account adds Xray's current counters to the accounting without touching
// s.mu (safe to call while it is held); nil when Xray cannot be queried.
func (s *Service) account(now time.Time) map[string]Stat {
	raw, err := s.statsRaw()
	if err != nil || raw == nil {
		return nil
	}
	return s.Traffic.Add(outboundCounters(raw), now)
}

// Speed returns the throughput measured by the last two samples.
func (s *Service) Speed() Speed {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return Speed{}
	}
	return s.speed
}

// sampleLoop samples every few seconds while Xray runs and persists the
// totals; it saves once more on exit.
func (s *Service) sampleLoop(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	lastSave := time.Now()
	for {
		select {
		case <-ctx.Done():
			_ = s.Traffic.Save(time.Now())
			return
		case now := <-tick.C:
			if s.Running() {
				s.sampleOnce(now)
				s.watchPorts(now)
				s.watchExit(now)
			} else {
				s.Traffic.Forget()
				s.mu.Lock()
				s.speed, s.sampleAt = Speed{}, time.Time{}
				s.mu.Unlock()
			}
			if now.Sub(lastSave) >= 30*time.Second {
				_ = s.Traffic.Save(now)
				lastSave = now
			}
		}
	}
}
