package service

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"stargate/internal/notify"
	"strconv"
	"strings"
	"time"

	"stargate/internal/store"
)

// Port conflicts.
//
// Two programs can listen on the same port without any error: on Windows a
// wildcard bind (0.0.0.0:7893) does not conflict with a loopback listener
// (127.0.0.1:7893), and the more specific one receives the connections. So an
// inbound of StarGate can start "successfully" while another proxy (v2rayN, ...)
// quietly takes its traffic. These checks make that visible: before Xray
// starts or reloads, and while it runs.

type portUse struct {
	What string // "代理入站「本机代理」"
	Addr string // listen address ("" = all)
	Port int
}

// Conflict is a port that something else listens on.
type Conflict struct {
	Port int
	What string
	By   string // "v2rayN.exe (PID 123)"; empty when the owner is unknown
}

func (c Conflict) String() string {
	by := "其他程序"
	if c.By != "" {
		by = c.By
	}
	return fmt.Sprintf("端口 %d(%s)已被 %s 占用", c.Port, c.What, by)
}

// portUses lists the TCP listeners of an Xray config, with readable names.
func portUses(cfg []byte, d *store.Data) []portUse {
	var c struct {
		Inbounds []struct {
			Tag      string `json:"tag"`
			Listen   string `json:"listen"`
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
			Settings struct {
				Network string `json:"network"`
			} `json:"settings"`
		} `json:"inbounds"`
	}
	if json.Unmarshal(cfg, &c) != nil {
		return nil
	}
	names := map[string]string{"api": "内部 API", "helper-in": "StarGate 内部代理", "tproxy-in": "透明代理", "dns-in": "DNS 劫持"}
	if d != nil {
		for _, ib := range d.Inbounds {
			names["in-"+ib.ID] = "代理入站「" + ib.Name + "」"
		}
	}
	var out []portUse
	for _, in := range c.Inbounds {
		if in.Port == 0 || in.Protocol == "tun" {
			continue
		}
		if in.Tag == "dns-in" { // UDP (and TCP) DNS: only the TCP side is checked
			continue
		}
		what := names[in.Tag]
		if strings.HasPrefix(in.Tag, "in-") {
			what = names["in-"+xrayBase(in.Tag)]
		}
		if what == "" {
			what = in.Tag
		}
		out = append(out, portUse{What: what, Addr: in.Listen, Port: in.Port})
	}
	return out
}

// findConflicts reports the ports of cfg that another process already
// listens on. skip holds ports StarGate's own running Xray holds (a reload);
// ownPID is that Xray (0 when none).
func findConflicts(uses []portUse, skip map[int]bool, ownPID int) []Conflict {
	var out []Conflict
	for _, u := range uses {
		if skip[u.Port] {
			continue
		}
		owners := foreignListeners(u.Port, ownPID)
		if len(owners) > 0 {
			out = append(out, Conflict{Port: u.Port, What: u.What, By: strings.Join(owners, "、")})
			continue
		}
		if ownPID != 0 {
			continue // only the owner table is reliable while Xray itself is up
		}
		addr := net.JoinHostPort(u.Addr, strconv.Itoa(u.Port))
		if l, err := net.Listen("tcp", addr); err != nil {
			out = append(out, Conflict{Port: u.Port, What: u.What})
		} else {
			l.Close()
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func conflictError(cs []Conflict) error {
	var parts []string
	for _, c := range cs {
		parts = append(parts, c.String())
	}
	return fmt.Errorf("%s。请关闭占用的程序,或在「代理入站」里修改端口", strings.Join(parts, ";"))
}

// ports returns the set of ports of the given uses.
func portSet(uses []portUse) map[int]bool {
	m := map[int]bool{}
	for _, u := range uses {
		m[u.Port] = true
	}
	return m
}

// watchPorts re-checks the running Xray's ports now and then and keeps the
// result for Status().Warnings; it logs when the set of conflicts changes.
func (s *Service) watchPorts(now time.Time) {
	if now.Sub(s.portAt) < 20*time.Second {
		return
	}
	s.portAt = now
	s.mu.Lock()
	cfg, pid, running := s.cfg, s.xrayPID(), s.running
	applied := s.applied
	s.mu.Unlock()
	var cs []Conflict
	if running && pid != 0 {
		cs = findConflicts(portUses(cfg, applied), nil, pid)
	}
	var warn []string
	for _, c := range cs {
		warn = append(warn, c.String()+",它收到了本该进入 StarGate 的连接")
	}
	s.mu.Lock()
	changed := strings.Join(warn, "\n") != strings.Join(s.warnings, "\n")
	s.warnings = warn
	s.mu.Unlock()
	if changed {
		for _, w := range warn {
			s.Logs.Logf("警告: " + w)
			s.Notify.Emit(notify.Event{Type: "port.conflict", Key: w, Msg: w})
		}
		if len(warn) == 0 {
			s.Logs.Logf("端口冲突已消除")
		}
	}
}

// xrayBase strips the "in-" prefix and the per-address suffix of an inbound tag.
func xrayBase(tag string) string {
	id, _ := strings.CutPrefix(tag, "in-")
	id, _, _ = strings.Cut(id, "~")
	return id
}
