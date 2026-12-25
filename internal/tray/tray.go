//go:build windows || linux

// Package tray is the desktop (client mode) system-tray icon: status at a
// glance plus the few actions needed day to day (start/stop, system proxy,
// proxy mode, exit selection, open the web UI). Everything else is done in
// the web UI.
package tray

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"

	"stargate/internal/httpapi"
	"stargate/internal/store"
)

var (
	//go:embed icons/on.ico
	iconOn []byte
	//go:embed icons/off.ico
	iconOff []byte
	//go:embed icons/warn.ico
	iconWarn []byte
	//go:embed icons/local.ico
	iconLocal []byte
	//go:embed icons/tun.ico
	iconTun []byte
)

// App is the in-process API the tray drives (implemented by httpapi.Server).
type App interface {
	Snapshot() httpapi.Snapshot
	SetEnabled(on bool) error
	SetProxyMode(mode string) error
	SelectOutbound(target string) error
	AutoLoginURL(base string) string
	SetTun(on bool) error
	Relaunch() error
	RestartService() error
	CheckUpdate() (string, error)
	ApplyUpdate() error
}

type Options struct {
	App            App
	SetSystemProxy func(mode string) error
	// Quit is called when the user picks "退出" (stop the proxy, exit).
	Quit func()
}

// Run shows the tray icon and blocks until Stop is called or the user exits.
func Run(o Options) {
	t := &tray{o: o, stop: make(chan struct{})}
	systray.Run(t.ready, func() {})
}

// Stop removes the tray icon (Run returns).
func Stop() { systray.Quit() }

var modes = []struct{ key, label string }{
	{store.ModeRule, "规则分流(绕过大陆)"},
	{store.ModeGFW, "GFW 列表"},
	{store.ModeGlobal, "全局代理"},
	{store.ModeDirect, "全部直连"},
}

var sysModes = []struct{ key, label string }{
	{"set", "自动设置系统代理"},
	{"clear", "清除系统代理"},
	{"keep", "不改变系统代理"},
}

type tray struct {
	o    Options
	stop chan struct{}

	mu       sync.Mutex
	lastErr  string
	icon     string
	status   *systray.MenuItem
	speed    *systray.MenuItem
	toggle   *systray.MenuItem
	sysMenu  *systray.MenuItem
	modeMenu *systray.MenuItem
	restart  *systray.MenuItem
	sysItems []*systray.MenuItem
	modeItem []*systray.MenuItem
	exitMenu *systray.MenuItem
	exitGen  chan struct{}
	exitSig  string
	exitItem map[string]*systray.MenuItem
	autoItem *systray.MenuItem
	tunItem  *systray.MenuItem
	elevItem *systray.MenuItem
	refresh  chan struct{}
	lastTap  time.Time
	updItem  *systray.MenuItem
	newVer   string // set once a check found a newer version
	lastOpen time.Time
}

// tapped handles a left click on the icon: a single click only refreshes the
// status (shown in the hover tooltip and the right-click menu) and does
// nothing visible; a double click opens the management page. Repeated opens
// are debounced.
func (t *tray) tapped() {
	now := time.Now()
	t.mu.Lock()
	double := !t.lastTap.IsZero() && now.Sub(t.lastTap) <= doubleClickInterval()
	if double {
		t.lastTap = time.Time{}
	} else {
		t.lastTap = now
	}
	t.mu.Unlock()
	if double {
		t.openUI()
		return
	}
	t.kick()
}

func (t *tray) ready() {
	t.refresh = make(chan struct{}, 1)
	systray.SetIcon(iconOff)
	systray.SetTitle("StarGate")
	systray.SetTooltip("StarGate")
	systray.SetOnTapped(t.tapped)

	t.status = systray.AddMenuItem("StarGate", "")
	t.status.Disable()
	t.speed = systray.AddMenuItem("速度: -", "")
	t.speed.Disable()
	systray.AddSeparator()
	// Service group: start/stop/restart and what needs the service itself
	// (TUN), kept apart from the configuration choices below.
	t.toggle = systray.AddMenuItem("启动服务", "启动/停止代理服务(Xray)")
	on(t.toggle, func() {
		s := t.o.App.Snapshot()
		t.do(func() error { return t.o.App.SetEnabled(!s.Status.Running) })
	})
	t.restart = systray.AddMenuItem("重启服务", "停止后重新启动代理服务,用于排查问题")
	on(t.restart, func() { t.do(t.o.App.RestartService) })
	t.tunItem = systray.AddMenuItemCheckbox("TUN 模式", "接管本机所有流量(需要管理员权限)", false)
	on(t.tunItem, func() {
		s := t.o.App.Snapshot()
		t.do(func() error { return t.o.App.SetTun(!s.Tun) })
	})
	t.elevItem = systray.AddMenuItem("以管理员身份重新启动", "TUN 模式需要管理员权限")
	on(t.elevItem, func() { t.do(t.o.App.Relaunch) })
	t.elevItem.Hide()
	systray.AddSeparator()

	// Configuration group.
	t.sysMenu = systray.AddMenuItem("系统代理", "")
	sys := t.sysMenu
	for _, m := range sysModes {
		it := sys.AddSubMenuItemCheckbox(m.label, "", false)
		key := m.key
		on(it, func() { t.do(func() error { return t.o.SetSystemProxy(key) }) })
		t.sysItems = append(t.sysItems, it)
	}
	t.modeMenu = systray.AddMenuItem("代理模式", "")
	mode := t.modeMenu
	for _, m := range modes {
		it := mode.AddSubMenuItemCheckbox(m.label, "", false)
		key := m.key
		on(it, func() { t.do(func() error { return t.o.App.SetProxyMode(key) }) })
		t.modeItem = append(t.modeItem, it)
	}
	t.exitMenu = systray.AddMenuItem("出口节点", "")
	systray.AddSeparator()
	open := systray.AddMenuItem("打开管理界面", "")
	on(open, t.openUI)
	t.updItem = systray.AddMenuItem("检查更新", "检查 StarGate 新版本")
	on(t.updItem, t.checkOrApply)
	if autostartSupported() {
		t.autoItem = systray.AddMenuItemCheckbox("开机自启", "登录 Windows 后自动启动 StarGate", autostartEnabled())
		on(t.autoItem, func() {
			want := !autostartEnabled()
			if err := setAutostart(want); err != nil {
				t.setErr(err)
			}
			t.kick()
		})
	}
	systray.AddSeparator()
	quit := systray.AddMenuItem("退出", "停止代理并退出 StarGate")
	on(quit, func() {
		if t.o.Quit != nil {
			t.o.Quit()
		}
		systray.Quit()
	})

	t.update()
	go func() {
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
			case <-t.refresh:
			case <-t.stop:
				return
			}
			t.update()
		}
	}()
}

// on runs fn for every click of item (until the process exits).
func on(item *systray.MenuItem, fn func()) {
	go func() {
		for range item.ClickedCh {
			fn()
		}
	}()
}

func (t *tray) kick() {
	select {
	case t.refresh <- struct{}{}:
	default:
	}
}

// do runs an action in the background and refreshes the menu afterwards.
func (t *tray) do(fn func() error) {
	go func() {
		t.setErr(fn())
		t.kick()
	}()
}

func (t *tray) setErr(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		t.lastErr = err.Error()
	} else {
		t.lastErr = ""
	}
}

// checkOrApply first looks for a newer version; a second click installs it.
func (t *tray) checkOrApply() {
	t.mu.Lock()
	ver := t.newVer
	t.mu.Unlock()
	t.updItem.Disable()
	defer t.updItem.Enable()
	if ver != "" {
		t.updItem.SetTitle("正在更新到 " + ver + "…")
		err := t.o.App.ApplyUpdate()
		if err != nil {
			t.updItem.SetTitle("更新到 " + ver + " 并重启")
		}
		t.setErr(err)
		t.kick()
		return
	}
	t.updItem.SetTitle("正在检查更新…")
	ver, err := t.o.App.CheckUpdate()
	t.setErr(err)
	switch {
	case err != nil:
		t.updItem.SetTitle("检查更新")
	case ver == "":
		t.updItem.SetTitle("已是最新版本(点击重新检查)")
	default:
		t.mu.Lock()
		t.newVer = ver
		t.mu.Unlock()
		t.updItem.SetTitle("更新到 " + ver + " 并重启")
	}
	t.kick()
}

func (t *tray) openUI() {
	t.mu.Lock()
	if time.Since(t.lastOpen) < 2*time.Second {
		t.mu.Unlock()
		return
	}
	t.lastOpen = time.Now()
	t.mu.Unlock()
	s := t.o.App.Snapshot()
	if err := openBrowser(t.o.App.AutoLoginURL(s.WebURL)); err != nil {
		t.setErr(fmt.Errorf("无法打开浏览器: %w", err))
		t.kick()
	}
}

func modeLabel(k string) string {
	for _, m := range modes {
		if m.key == k {
			return m.label
		}
	}
	return k
}

func check(it *systray.MenuItem, v bool) {
	if v {
		it.Check()
	} else {
		it.Uncheck()
	}
}

func (t *tray) update() {
	s := t.o.App.Snapshot()
	t.mu.Lock()
	errMsg := t.lastErr
	t.mu.Unlock()
	if errMsg == "" && s.Status.LastError != "" && !s.Status.Running && s.Enabled {
		errMsg = s.Status.LastError
	}

	// Icon colour = how traffic reaches the proxy:
	// grey stopped · purple TUN · blue system proxy · green local port only · red error.
	state := "已停止"
	icon := "off"
	via := ""
	if s.Status.Running {
		state = "运行中"
		var parts []string
		if s.Status.Tun {
			parts = append(parts, "TUN")
		}
		if s.Status.SystemProxy == "on" {
			parts = append(parts, "系统代理")
		}
		switch {
		case s.Status.Tun:
			icon = "tun"
		case s.Status.SystemProxy == "on":
			icon = "on"
		default:
			icon = "local"
			parts = append(parts, "仅本机端口")
		}
		via = strings.Join(parts, " + ")
	}
	warn := ""
	if len(s.Status.Warnings) > 0 {
		warn = s.Status.Warnings[0]
	}
	if errMsg != "" || warn != "" {
		icon = "warn"
	}
	if icon != t.icon {
		switch icon {
		case "on":
			systray.SetIcon(iconOn)
		case "tun":
			systray.SetIcon(iconTun)
		case "local":
			systray.SetIcon(iconLocal)
		case "warn":
			systray.SetIcon(iconWarn)
		default:
			systray.SetIcon(iconOff)
		}
		t.icon = icon
	}
	exit := s.ActiveNam
	if exit == "" {
		exit = "未选择"
	} else if s.ActiveVia != "" {
		exit += " → " + s.ActiveVia // the node a group is really using
	}
	// System proxy, mode and exit show their current value in their own menu
	// titles below, so the status line only says whether the service runs.
	line := state
	if errMsg != "" {
		line = "错误: " + firstLine(errMsg)
	} else if warn != "" {
		line = "警告: " + warn
	}
	t.status.SetTitle(truncate(line, 60))
	// Tooltip (Windows keeps ~127 characters): most useful lines first.
	tip := "StarGate " + state + " · " + exit
	speedLine, tipSpeed := "速度: -", ""
	if s.Status.Running {
		sp := s.Speed
		speedLine = fmt.Sprintf("速度  代理 ↑%s ↓%s · 直连 ↑%s ↓%s", rate(sp.ProxyUp), rate(sp.ProxyDown), rate(sp.DirectUp), rate(sp.DirectDown))
		tipSpeed = fmt.Sprintf("\n代理 ↑%s ↓%s\n直连 ↑%s ↓%s", rate(sp.ProxyUp), rate(sp.ProxyDown), rate(sp.DirectUp), rate(sp.DirectDown))
	}
	tip += tipSpeed + "\n" + modeLabel(s.ProxyMode)
	if via != "" {
		tip += " · " + via
	}
	t.speed.SetTitle(speedLine)
	systray.SetTooltip(truncate(tip, 126))
	if s.Status.Running {
		t.toggle.SetTitle("停止服务")
	} else {
		t.toggle.SetTitle("启动服务")
	}
	for i, m := range sysModes {
		check(t.sysItems[i], s.SysProxy == m.key)
	}
	for i, m := range modes {
		check(t.modeItem[i], s.ProxyMode == m.key)
	}
	if t.autoItem != nil {
		check(t.autoItem, autostartEnabled())
	}
	check(t.tunItem, s.Tun)
	if s.Elevated || s.Tun {
		t.tunItem.Enable()
		t.tunItem.SetTooltip("接管本机所有流量")
	} else {
		t.tunItem.Disable() // needs administrator rights: use the item below
		t.tunItem.SetTooltip("需要管理员权限:请先选择「以管理员身份重新启动」")
	}
	if s.CanElevate && !s.Elevated {
		t.elevItem.Show()
	} else {
		t.elevItem.Hide()
	}
	t.syncExits(s)
	t.exitMenu.SetTitle(truncate("出口: "+exit, 44))
	t.modeMenu.SetTitle("代理模式: " + modeLabel(s.ProxyMode))
	t.sysMenu.SetTitle("系统代理: " + sysProxyText(s))
}

// sysProxyText describes the OS proxy state for the menu title.
func sysProxyText(s httpapi.Snapshot) string {
	switch s.Status.SystemProxy {
	case "on":
		return "已开启"
	case "other":
		return "使用其他代理"
	}
	switch s.SysProxy {
	case "set":
		if s.Status.Running {
			return "自动设置(未生效)"
		}
		return "自动设置(启动后开启)"
	case "clear":
		return "已清除"
	}
	return "不改变"
}

// syncExits rebuilds the exit submenu when the node/group list changed and
// updates the check marks.
func (t *tray) syncExits(s httpapi.Snapshot) {
	var sig strings.Builder
	for _, o := range s.Outbounds {
		sig.WriteString(o.Target + "\x00" + o.Name + "\x00")
	}
	fmt.Fprint(&sig, s.MoreNodes)
	if sig.String() != t.exitSig {
		for _, it := range t.exitItem {
			it.Remove()
		}
		if t.exitGen != nil {
			close(t.exitGen)
		}
		t.exitGen = make(chan struct{})
		t.exitItem = map[string]*systray.MenuItem{}
		for i, o := range s.Outbounds {
			name := o.Name
			if o.Group {
				name = "[组] " + name
			} else if i > 0 && s.Outbounds[i-1].Group {
				sep := t.exitMenu.AddSubMenuItem("────────────", "")
				sep.Disable()
				t.exitItem["\x00sep"] = sep
			}
			it := t.exitMenu.AddSubMenuItemCheckbox(truncate(name, 48), "", false)
			target := o.Target
			gen := t.exitGen
			go func() {
				for {
					select {
					case <-it.ClickedCh:
						t.do(func() error { return t.o.App.SelectOutbound(target) })
					case <-gen:
						return
					}
				}
			}()
			t.exitItem[target] = it
		}
		if s.MoreNodes > 0 {
			more := t.exitMenu.AddSubMenuItem(fmt.Sprintf("其余 %d 个节点请在管理界面选择…", s.MoreNodes), "")
			gen := t.exitGen
			go func() {
				for {
					select {
					case <-more.ClickedCh:
						t.openUI()
					case <-gen:
						return
					}
				}
			}()
			t.exitItem["\x00more"] = more
		}
		if len(s.Outbounds) == 0 {
			empty := t.exitMenu.AddSubMenuItem("暂无节点,请在管理界面导入", "")
			empty.Disable()
			t.exitItem["\x00empty"] = empty
		}
		t.exitSig = sig.String()
	}
	for _, o := range s.Outbounds {
		if it := t.exitItem[o.Target]; it != nil {
			check(it, o.Target == s.Active)
		}
	}
}

// rate formats bytes per second ("1.2 MB/s").
func rate(b float64) string {
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	i := 0
	for b >= 1024 && i < len(units)-1 {
		b /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", b, units[i])
	}
	return fmt.Sprintf("%.1f %s", b, units[i])
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
