// Package service ties the engine (Xray) and the gateway (nft/routing) together
// and exposes start/stop/reload with consistent ordering:
//
//	start: xray up -> wait for listener -> load rules
//	stop : remove rules -> xray down
//	reload (config change): validate new config first; only then swap xray.
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"stargate/internal/compile/xray"
	"stargate/internal/elevate"
	"stargate/internal/engine"
	"stargate/internal/gateway"
	"stargate/internal/notify"
	"stargate/internal/procattr"
	"stargate/internal/ra"
	"stargate/internal/store"
)

type Status struct {
	Running   bool      `json:"running"`
	Warnings  []string  `json:"warnings,omitempty"` // e.g. a port another program also listens on
	Rules     bool      `json:"rules_loaded"`
	Listening bool      `json:"xray_listening"`
	StartedAt time.Time `json:"started_at,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	Mode      string    `json:"run_mode"`
	Elevated  bool      `json:"elevated"`
	Tun       bool      `json:"tun"` // TUN adapter is part of the running configuration
	// SystemProxy (client mode): "on" (points at StarGate), "off", "other"
	// (another proxy is configured) or "unsupported".
	SystemProxy string `json:"system_proxy,omitempty"`
	ProxyAddr   string `json:"proxy_addr,omitempty"` // local proxy used for the OS setting
}

type Service struct {
	st      *store.Store
	gw      *gateway.Gateway
	Logs    *LogBuf
	Conns   *ConnLog
	Traffic *Traffic
	Notify  *notify.Manager

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	done    chan struct{}
	started time.Time
	lastErr string
	cfg     []byte // currently running xray config
	plan0   gateway.Plan
	applied *store.Data // data snapshot of the running configuration

	xr       *engine.Xray // the supervised Xray (for its PID)
	warnings []string     // port conflicts found while running
	ownPorts map[int]bool // ports of the running config (Restart clears cfg, not this)
	portAt   time.Time
	exitW    exitWatch
	foMu     sync.Mutex
	fo       *failover
	foEvents []FOEvent

	raCancel context.CancelFunc
	raDone   chan struct{}
	raKey    string

	gwUsed bool   // nft/routing rules were applied by this process
	sysSet string // OS proxy server this process set ("" = none)
	sysKey string // server + bypass list last applied

	speed    Speed
	sampleAt time.Time
}

func New(st *store.Store, gw *gateway.Gateway, logs *LogBuf) *Service {
	s := &Service{st: st, gw: gw, Logs: logs, Conns: NewConnLog(3000),
		Traffic: NewTraffic(filepath.Join(filepath.Dir(st.Path()), "traffic.json"))}
	logs.SetSink(s.Conns.Feed)
	host, _ := os.Hostname()
	s.Notify = notify.New(filepath.Dir(st.Path()), host,
		func() (n store.Notify) { st.View(func(d *store.Data) { n = d.Notify }); return },
		func() string {
			if s.Running() {
				return s.HelperAddr()
			}
			return ""
		})
	return s
}

func (s *Service) plan() gateway.Plan {
	var p gateway.Plan
	s.st.View(func(d *store.Data) { p = PlanFor(d) })
	return p
}

// PlanFor derives the kernel plan from the stored data.
func PlanFor(d *store.Data) gateway.Plan {
	set := d.Settings
	p := gateway.Plan{TProxyPort: set.TProxyPort, Mark: set.Mark, Table: set.Table, UDP: set.ProxyUDP,
		Bypass: set.ExtraBypass, StateDir: set.RuntimeDir, Whitelist: set.DefaultDeviceMode == "direct"}
	if set.DNSHijack {
		p.DNSPort = set.DNSPort
	}
	var direct, proxy []string
	for _, dev := range d.Devices {
		if !dev.Enabled {
			continue
		}
		if dev.Mode == "direct" {
			direct = append(direct, dev.Addr)
		} else {
			proxy = append(proxy, dev.Addr)
		}
	}
	p.DirectSources, p.DirectSources6 = gateway.SplitFamilies(direct)
	p.ProxySources, p.ProxySources6 = gateway.SplitFamilies(proxy)
	if set.IPv6Mode == "tproxy" {
		p.IPv6 = true
		p.Interface = LANInterface(set)
		p.Bypass6 = NetInfo.Prefixes(p.Interface)
	}
	return p
}

// LANInterface is the configured LAN interface or the default-route one.
func LANInterface(set store.Settings) string {
	if set.Interface != "" {
		return set.Interface
	}
	return NetInfo.DefaultIface()
}

// NetInfo reads host network facts (replaceable in tests).
var NetInfo = struct {
	DefaultIface func() string
	Prefixes     func(iface string) []string
}{gateway.DefaultInterface, gateway.LANPrefixes6}

func (s *Service) settings() (d store.Settings) {
	s.st.View(func(x *store.Data) { d = x.Settings })
	return
}

// render builds the xray config for the current settings and active node.
func (s *Service) render() ([]byte, *xray.Info, store.Settings, error) {
	var set store.Settings
	var cfg []byte
	var info *xray.Info
	var err error
	s.st.View(func(d *store.Data) {
		set = d.Settings
		cfg, info, err = xray.BuildInfo(xray.FromData(d))
	})
	return cfg, info, set, err
}

func (s *Service) fail(err error) error {
	s.lastErr = err.Error()
	s.Notify.Emit(notify.Event{Type: "proxy.error", Key: err.Error(), Msg: err.Error()})
	s.Logs.Logf("错误: " + err.Error())
	return err
}

// stageConfig writes cfg to a temp file in the runtime dir and validates it with xray.
func (s *Service) stageConfig(cfg []byte, set store.Settings) (*engine.Xray, string, error) {
	if _, err := os.Stat(set.XrayBin); err != nil {
		return nil, "", fmt.Errorf("未找到 Xray(%s),请先在「组件更新」中安装", set.XrayBin)
	}
	if err := os.MkdirAll(set.RuntimeDir, 0o750); err != nil {
		return nil, "", err
	}
	next := filepath.Join(set.RuntimeDir, "xray.next.json")
	if err := os.WriteFile(next, cfg, 0o600); err != nil {
		return nil, "", err
	}
	x := &engine.Xray{Bin: set.XrayBin, Config: next, AssetDir: set.AssetDir, Log: s.Logs}
	x.OnExit = func(err error, ran time.Duration) {
		s.Notify.Emit(notify.Event{Type: "xray.crash", Msg: fmt.Sprintf("Xray 意外退出(运行了 %s): %v。StarGate 会自动重启它。", ran.Round(time.Second), err)})
	}
	if err := x.Test(); err != nil {
		return nil, "", err
	}
	return x, filepath.Join(set.RuntimeDir, "xray.json"), nil
}

// Validate runs `xray -test` on cfg without touching the running instance.
// It takes no locks (callers may hold the store lock). Skipped when the Xray
// binary is missing (e.g. unit tests, before installation).
func (s *Service) Validate(cfg []byte, set store.Settings) error {
	if _, err := os.Stat(set.XrayBin); err != nil {
		return nil
	}
	dir := set.RuntimeDir
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "xray.check-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(cfg); err != nil {
		f.Close()
		return err
	}
	f.Close()
	x := &engine.Xray{Bin: set.XrayBin, Config: f.Name(), AssetDir: set.AssetDir}
	return x.Test()
}

// Start brings up xray and then loads the interception rules.
func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	return s.startLocked()
}

func (s *Service) startLocked() error {
	cfg, info, set, err := s.render()
	if err != nil {
		return s.fail(err)
	}
	if err := checkTun(set); err != nil {
		return s.fail(err)
	}
	x, final, err := s.stageConfig(cfg, set)
	if err != nil {
		return s.fail(err)
	}
	// Nothing of ours is listening yet: any listener on our ports is foreign.
	var uses []portUse
	s.st.View(func(d *store.Data) { uses = portUses(cfg, d) })
	if cs := findConflicts(uses, nil, 0); len(cs) > 0 {
		return s.fail(conflictError(cs))
	}
	if err := os.Rename(x.Config, final); err != nil {
		return s.fail(err)
	}
	x.Config = final
	client := set.IsClient()
	if !client {
		if err := s.gw.Check(s.plan()); err != nil {
			return s.fail(fmt.Errorf("nft 规则预检失败: %w", err))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { x.Supervise(ctx); close(done) }()
	if err := waitReady(set, 20*time.Second); err != nil {
		cancel()
		<-done
		return s.fail(err)
	}
	if !client {
		s.gwUsed = true
		if err := s.gw.Apply(s.plan()); err != nil {
			cancel()
			<-done
			_ = s.gw.Clear(s.plan())
			s.gwUsed = false
			return s.fail(err)
		}
	}
	s.cancel, s.done, s.cfg, s.xr, s.ownPorts = cancel, done, cfg, x, portSet(uses)
	s.markApplied()
	s.running, s.started, s.lastErr = true, time.Now(), ""
	if client {
		s.Logs.Logf("代理已启动(客户端模式)")
	} else {
		s.Logs.Logf("透明代理已启用")
	}
	s.syncSysProxy()
	s.startFailover(info, set)
	return nil
}

// waitReady waits until Xray accepts connections: the TPROXY port in
// gateway mode, the local SOCKS helper in client mode.
func waitReady(set store.Settings, timeout time.Duration) error {
	if set.IsClient() {
		return engine.WaitDial("127.0.0.1:"+strconv.Itoa(set.HelperPort), timeout)
	}
	return engine.WaitListening(set.TProxyPort, timeout)
}

// Stop removes the rules first (so clients fall back to plain forwarding), then stops xray.
func (s *Service) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopLocked()
}

func (s *Service) stopLocked() error {
	s.stopRA() // withdraw the IPv6 default route before removing the rules
	var err error
	if s.gwUsed || !s.settings().IsClient() {
		err = s.gw.Clear(s.plan())
		s.gwUsed = false
	}
	s.stopFailover()
	s.xr, s.warnings, s.ownPorts = nil, nil, nil
	s.restoreSysProxy() // before Xray goes away, so apps never point at a dead port
	if s.running {
		s.account(time.Now()) // do not lose what ran since the last sample
		s.Traffic.Forget()
	}
	if s.cancel != nil {
		s.cancel()
		<-s.done
		s.cancel, s.done = nil, nil
	}
	if s.running {
		s.Logs.Logf("代理已停止")
	}
	s.running, s.cfg, s.applied = false, nil, nil
	return err
}

// markApplied records what is now running (caller holds s.mu).
func (s *Service) markApplied() {
	var set store.Settings
	s.st.View(func(d *store.Data) {
		s.applied = d.Clone()
		s.plan0 = PlanFor(d)
		set = d.Settings
	})
	s.syncRA(set, s.plan0)
}

// syncRA starts, restarts or stops the IPv6 router advertiser to match the
// applied settings (caller holds s.mu).
func (s *Service) syncRA(set store.Settings, p gateway.Plan) {
	key := ""
	var rdnss []net.IP
	if p.IPv6 && set.IPv6RA && p.Interface != "" {
		if set.DNSHijack { // announce StarGate as DNS server too, so v6 DNS is hijacked
			for _, n := range gateway.GlobalIPv6(p.Interface) {
				rdnss = append(rdnss, n.IP)
				break
			}
		}
		key = fmt.Sprint(p.Interface, rdnss)
	}
	if key == s.raKey {
		return
	}
	s.stopRA()
	s.raKey = key
	if key == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	adv := &ra.Advertiser{Iface: p.Interface, RDNSS: rdnss, Log: func(m string) { s.Logs.Logf(m) }}
	go func() {
		defer close(done)
		if err := adv.Run(ctx); err != nil {
			s.Logs.Logf("IPv6 路由宣告失败: " + err.Error())
		}
	}()
	s.raCancel, s.raDone = cancel, done
}

func (s *Service) stopRA() {
	if s.raCancel != nil {
		s.raCancel()
		<-s.raDone
		s.raCancel, s.raDone = nil, nil
	}
	s.raKey = ""
}

// Maintain follows host network changes while the proxy runs: when the LAN's
// IPv6 prefixes change (e.g. a new prefix from the ISP), the kernel plan is
// re-applied without restarting Xray. Blocks until ctx is done.
func (s *Service) Maintain(ctx context.Context) {
	go s.sampleLoop(ctx)
	tick := time.NewTicker(2 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.mu.Lock()
		if s.running && s.applied != nil && !s.applied.Settings.IsClient() {
			p := PlanFor(s.applied)
			if !reflect.DeepEqual(p, s.plan0) {
				if err := s.gw.Apply(p); err != nil {
					s.Logs.Logf("更新网络规则失败: " + err.Error())
				} else {
					s.plan0 = p
					s.Logs.Logf(fmt.Sprintf("局域网 IPv6 前缀变化,已更新放行网段: %v", p.Bypass6))
				}
			}
		}
		s.mu.Unlock()
	}
}

// Pending reports whether the stored configuration differs from the running
// one (only meaningful while the proxy runs; otherwise everything is applied
// on the next start).
func (s *Service) Pending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return false
	}
	cfg, _, set, err := s.render()
	if err != nil || !bytes.Equal(cfg, s.cfg) {
		return true
	}
	if set.IsClient() {
		return false
	}
	return !reflect.DeepEqual(s.plan(), s.plan0)
}

// RunningConfig returns the Xray configuration currently running (nil when
// stopped). It contains node credentials: callers must redact it.
func (s *Service) RunningConfig() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.cfg...)
}

// Applied returns a copy of the data the running configuration was built
// from, or nil when the proxy is not running.
func (s *Service) Applied() *store.Data {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applied == nil {
		return nil
	}
	return s.applied.Clone()
}

// Reload re-renders the config; when it changed and the proxy is running, it
// validates the new config first and then swaps xray (rules stay loaded, so
// clients are briefly dropped rather than leaked direct). Returns whether a restart happened.
func (s *Service) Reload() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return false, nil
	}
	cfg, info, set, err := s.render()
	if err != nil {
		return false, s.fail(err)
	}
	if err := checkTun(set); err != nil {
		return false, s.fail(err)
	}
	if s.applied != nil && s.applied.Settings.IsClient() != set.IsClient() {
		// Switching between gateway and client mode: full stop/start.
		if err := s.stopLocked(); err != nil {
			s.Logs.Logf("清理规则失败: " + err.Error())
		}
		return true, s.startLocked()
	}
	client := set.IsClient()
	if bytes.Equal(cfg, s.cfg) {
		if client {
			s.markApplied()
			s.syncSysProxy()
			return false, nil
		}
		// Xray is unchanged, but kernel-only settings (whitelist, devices,
		// bypass) may have changed: re-apply the idempotent nft plan.
		if err := s.gw.Apply(s.plan()); err != nil {
			return false, s.fail(err)
		}
		s.markApplied()
		return false, nil
	}
	x, final, err := s.stageConfig(cfg, set) // validated before touching the running instance
	if err != nil {
		return false, s.fail(fmt.Errorf("新配置未通过校验,保持原配置运行: %w", err))
	}
	// New ports must be free (the ones the running Xray holds are ours).
	var newUses []portUse
	s.st.View(func(d *store.Data) { newUses = portUses(cfg, d) })
	if cs := findConflicts(newUses, s.ownPorts, 0); len(cs) > 0 {
		return false, s.fail(fmt.Errorf("新配置未应用,保持原配置运行: %w", conflictError(cs)))
	}
	s.stopFailover()
	s.cancel()
	<-s.done
	if err := os.Rename(x.Config, final); err != nil {
		return false, s.fail(err)
	}
	x.Config = final
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { x.Supervise(ctx); close(done) }()
	s.cancel, s.done, s.cfg, s.xr, s.ownPorts = cancel, done, cfg, x, portSet(newUses)
	if err := waitReady(set, 20*time.Second); err != nil {
		return true, s.fail(err)
	}
	if !client {
		if err := s.gw.Apply(s.plan()); err != nil { // idempotent; picks up changed bypass/ports
			return true, s.fail(err)
		}
	}
	s.markApplied()
	s.syncSysProxy()
	s.startFailover(info, set)
	s.lastErr = ""
	s.Logs.Logf("配置已重新加载")
	return true, nil
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.settings()
	st := Status{Warnings: append([]string(nil), s.warnings...), Running: s.running, StartedAt: s.started, LastError: s.lastErr, Mode: set.RunMode, Elevated: elevate.IsElevated()}
	if s.applied != nil {
		st.Tun = s.applied.Settings.TunOn()
	}
	if set.IsClient() {
		st.Listening = s.running && engine.WaitDial("127.0.0.1:"+strconv.Itoa(set.HelperPort), 100*time.Millisecond) == nil
		st.SystemProxy, st.ProxyAddr = s.sysProxyState()
	} else {
		st.Rules = s.gw.Active()
		st.Listening = engine.WaitListening(set.TProxyPort, 50*time.Millisecond) == nil
	}
	return st
}

func (s *Service) xrayPID() int {
	if s.xr == nil {
		return 0
	}
	return s.xr.PID()
}

// Restart forces an Xray restart even if the config is unchanged (e.g. after
// geodata or binary updates). No-op when the proxy is not running.
func (s *Service) Restart() error {
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	if !running {
		return nil
	}
	s.mu.Lock()
	s.cfg = nil // makes Reload treat the config as changed
	s.mu.Unlock()
	_, err := s.Reload()
	return err
}

// Running reports whether the transparent proxy is up.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// HelperAddr is the local SOCKS inbound that always goes through the proxy.
func (s *Service) HelperAddr() string {
	return "127.0.0.1:" + strconv.Itoa(s.settings().HelperPort)
}

// Stat is one traffic counter pair.
type Stat struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// Stats queries Xray's StatsService; keys are "inbound>>>tag" / "outbound>>>tag".
func (s *Service) Stats() (map[string]*Stat, error) {
	if !s.Running() {
		return map[string]*Stat{}, nil
	}
	return s.statsRaw()
}

// statsRaw queries Xray without checking s.running (usable while s.mu is held).
func (s *Service) statsRaw() (map[string]*Stat, error) {
	set := s.settings()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, set.XrayBin, "api", "statsquery", "--server=127.0.0.1:"+strconv.Itoa(set.APIPort))
	procattr.Set(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("查询统计失败: %w", err)
	}
	return ParseStats(out)
}

// ParseStats parses `xray api statsquery` JSON output.
func ParseStats(out []byte) (map[string]*Stat, error) {
	var raw struct {
		Stat []struct {
			Name  string `json:"name"`
			Value int64  `json:"value"`
		} `json:"stat"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	res := map[string]*Stat{}
	for _, x := range raw.Stat {
		parts := strings.Split(x.Name, ">>>")
		if len(parts) != 4 || parts[2] != "traffic" {
			continue
		}
		key := parts[0] + ">>>" + parts[1]
		st := res[key]
		if st == nil {
			st = &Stat{}
			res[key] = st
		}
		if parts[3] == "uplink" {
			st.Up = x.Value
		} else {
			st.Down = x.Value
		}
	}
	return res, nil
}

// BalancerSelects returns the outbound tags a balancer currently selects,
// best first (parsed from `xray api bi` text output).
func (s *Service) BalancerSelects(tag string) ([]string, error) {
	if !s.Running() {
		return nil, errors.New("代理未运行")
	}
	set := s.settings()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, set.XrayBin, "api", "bi", "--server=127.0.0.1:"+strconv.Itoa(set.APIPort), tag)
	procattr.Set(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("查询节点组状态失败: %s", strings.TrimSpace(string(out)))
	}
	return ParseSelects(string(out)), nil
}

// ParseSelects extracts the tags listed under "Selects:".
func ParseSelects(out string) []string {
	var tags []string
	in := false
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "- ") {
			in = strings.HasPrefix(t, "- Selects")
			continue
		}
		if !in {
			continue
		}
		if f := strings.Fields(t); len(f) >= 2 {
			tags = append(tags, f[1])
		}
	}
	return tags
}

// Shutdown is called on process exit: it always removes the rules.
func (s *Service) Shutdown() { _ = s.Stop() }
