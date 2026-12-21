package service

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"stargate/internal/elevate"
	"strconv"

	"stargate/internal/store"
	"stargate/internal/sysproxy"
)

// LocalProxyAddr is the address the OS proxy should point at: the first
// enabled mixed/http inbound, reached via loopback.
func LocalProxyAddr(d *store.Data) string {
	ib := d.ProxyInbound()
	if ib == nil {
		return ""
	}
	// Loopback if the inbound listens there (or everywhere); else its first address.
	host := ""
	for _, a := range ib.Addrs() {
		ip := net.ParseIP(a)
		switch {
		case ip == nil:
		case ip.IsLoopback() || ip.IsUnspecified():
			host = "127.0.0.1"
		case host == "":
			host = a
		}
		if host == "127.0.0.1" {
			break
		}
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, strconv.Itoa(ib.Port))
}

// syncSysProxy applies the SystemProxy setting of the running client
// configuration (caller holds s.mu).
func (s *Service) syncSysProxy() {
	if !sysproxy.Supported() || s.applied == nil || !s.applied.Settings.IsClient() {
		return
	}
	addr := LocalProxyAddr(s.applied)
	switch s.applied.Settings.SystemProxy {
	case "set":
		if addr == "" {
			s.Logs.Logf("未设置系统代理: 没有启用的 mixed/HTTP 代理入站")
			s.restoreSysProxy()
			return
		}
		set := s.applied.Settings
		bypass := sysproxy.Bypass(!set.SysProxyNoLoopback, !set.SysProxyNoLAN, set.SysProxyBypass)
		key := addr + "|" + bypass
		if key == s.sysKey {
			return
		}
		if err := sysproxy.Set(addr, bypass); err != nil {
			s.Logs.Logf("设置系统代理失败: " + err.Error())
			return
		}
		s.sysSet, s.sysKey = addr, key
		s.Logs.Logf("系统代理已指向 " + addr)
	case "clear":
		s.sysSet, s.sysKey = "", ""
		if st, err := sysproxy.Get(); err == nil && st.Enabled {
			if err := sysproxy.Clear(); err != nil {
				s.Logs.Logf("清除系统代理失败: " + err.Error())
			} else {
				s.Logs.Logf("系统代理已清除")
			}
		}
	default: // keep: undo only what StarGate itself set
		s.restoreSysProxy()
	}
}

// restoreSysProxy clears the OS proxy if this process set it.
func (s *Service) restoreSysProxy() {
	if s.sysSet == "" {
		return
	}
	if st, err := sysproxy.Get(); err == nil && st.Enabled && st.Server == s.sysSet {
		if err := sysproxy.Clear(); err != nil {
			s.Logs.Logf("恢复系统代理失败: " + err.Error())
		} else {
			s.Logs.Logf("系统代理已恢复为直连")
		}
	}
	s.sysSet, s.sysKey = "", ""
}

func (s *Service) sysProxyState() (string, string) {
	var addr string
	s.st.View(func(d *store.Data) { addr = LocalProxyAddr(d) })
	if !sysproxy.Supported() {
		return "unsupported", addr
	}
	st, err := sysproxy.Get()
	switch {
	case err != nil || !st.Enabled:
		return "off", addr
	case st.Server == addr:
		return "on", addr
	}
	return "other", addr
}

// CleanupSysProxy is called at startup when the proxy is not started
// automatically: a previous crash may have left the OS proxy pointing at
// StarGate's (now dead) port, which would break all browsing.
func (s *Service) CleanupSysProxy() {
	if !sysproxy.Supported() {
		return
	}
	var addr string
	var client bool
	s.st.View(func(d *store.Data) { addr, client = LocalProxyAddr(d), d.Settings.IsClient() })
	if st, err := sysproxy.Get(); client && err == nil && st.Enabled && addr != "" && st.Server == addr {
		_ = sysproxy.Clear()
		s.Logs.Logf("已清除上次遗留的系统代理设置")
	}
}

// SetSystemProxy changes the SystemProxy setting and applies it right away
// (a quick action, like switching the proxy mode).
var errBadSysProxy = errors.New("system_proxy 可选: set clear keep")

func (s *Service) SetSystemProxy(mode string) error { return s.SetSystemProxyInbound(mode, "") }

// SetSystemProxyInbound also selects the inbound the OS proxy points at
// (inbound "" keeps the current choice).
func (s *Service) SetSystemProxyInbound(mode, inbound string) error {
	switch mode {
	case "set", "clear", "keep":
	default:
		return errBadSysProxy
	}
	if err := s.st.Update(func(d *store.Data) error {
		if inbound != "" {
			ok := false
			for _, ib := range d.Inbounds {
				if ib.ID == inbound && ib.ProxyCapable() {
					ok = true
				}
			}
			if !ok {
				return errors.New("所选入站不存在或不是启用的「SOCKS5 + HTTP」/「HTTP」入站")
			}
			d.Settings.SysProxyInbound = inbound
		}
		d.Settings.SystemProxy = mode
		return nil
	}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applied != nil {
		s.applied.Settings.SystemProxy = mode
		if inbound != "" {
			s.applied.Settings.SysProxyInbound = inbound
		}
		s.syncSysProxy()
	} else if mode == "clear" && sysproxy.Supported() {
		_ = sysproxy.Clear()
	}
	return nil
}

// checkTun verifies the prerequisites of TUN mode before Xray is started.
func checkTun(set store.Settings) error {
	if !set.TunOn() {
		return nil
	}
	if !elevate.IsElevated() {
		return errors.New("TUN 模式需要管理员权限:请在界面或托盘菜单中选择「以管理员身份重新启动」")
	}
	if runtime.GOOS == "windows" {
		dll := filepath.Join(filepath.Dir(set.XrayBin), "wintun.dll")
		if _, err := os.Stat(dll); err != nil {
			return errors.New("缺少 wintun.dll(TUN 驱动),请在「组件更新」中重新安装 Xray")
		}
	}
	return nil
}

// SetTun switches the TUN adapter on or off and applies it right away.
func (s *Service) SetTun(on bool) error {
	if on && !elevate.IsElevated() {
		return errNeedAdmin
	}
	return s.st.Update(func(d *store.Data) error {
		if on && !d.Settings.IsClient() {
			return errors.New("TUN 模式只在客户端模式下可用")
		}
		d.Settings.Tun = on
		return nil
	})
}

var errNeedAdmin = errors.New("TUN 模式需要管理员权限:请先「以管理员身份重新启动」")
