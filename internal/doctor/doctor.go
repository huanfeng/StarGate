// Package doctor runs read-only environment and runtime checks.
package doctor

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"stargate/internal/engine"
	"stargate/internal/gateway"
	"stargate/internal/procattr"
	"stargate/internal/store"
	"stargate/internal/sysproxy"
)

type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail"`
}

func Run(set store.Settings, activeNode bool, gw *gateway.Gateway, plan gateway.Plan) []Check {
	var out []Check
	add := func(name, status, detail string) { out = append(out, Check{name, status, detail}) }

	client := set.IsClient()
	if client {
		add("运行模式", "ok", "客户端模式(本机代理端口 + 系统代理,不拦截局域网流量)")
	}
	if client {
		// no forwarding / nft / IPv6 interception on a desktop client
	} else if b, err := os.ReadFile("/proc/sys/net/ipv4/ip_forward"); err != nil {
		add("IPv4 转发", "warn", err.Error())
	} else if strings.TrimSpace(string(b)) == "1" {
		add("IPv4 转发", "ok", "已开启")
	} else {
		add("IPv4 转发", "warn", "未开启(启用透明代理时 StarGate 会自动开启)")
	}

	if !client {
		ipv6Checks(set, plan, add)
	}

	if client {
	} else if v, err := exec.Command("nft", "--version").Output(); err != nil {
		add("nftables", "fail", "未找到 nft 命令")
	} else {
		add("nftables", "ok", strings.TrimSpace(string(v)))
		if err := gw.Check(plan); err != nil {
			add("nft 规则语法/内核支持", "fail", firstLine(err.Error()))
		} else {
			add("nft 规则语法/内核支持", "ok", "TPROXY 规则可被内核接受")
		}
	}

	if _, err := os.Stat(set.XrayBin); err != nil {
		add("Xray 程序", "fail", "未找到 "+set.XrayBin)
	} else if v, err := xrayVersion(set.XrayBin); err != nil {
		add("Xray 程序", "fail", "无法执行: "+err.Error())
	} else {
		add("Xray 程序", "ok", firstLine(string(v)))
	}

	for _, f := range []string{"geoip.dat", "geosite.dat"} {
		if fi, err := os.Stat(filepath.Join(set.AssetDir, f)); err != nil {
			add(f, "fail", "缺失(分流规则需要): "+filepath.Join(set.AssetDir, f))
		} else {
			add(f, "ok", fmt.Sprintf("%.1f MB, 更新于 %s", float64(fi.Size())/1e6, fi.ModTime().Format("2006-01-02")))
		}
	}

	if activeNode {
		add("全局节点", "ok", "已选择")
	} else {
		add("全局节点", "fail", "尚未选择")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", net.JoinHostPort(set.DNS, "53"))
	}}
	if _, err := r.LookupHost(ctx, "example.com"); err != nil {
		add("DNS ("+set.DNS+")", "warn", "解析 example.com 失败: "+firstLine(err.Error()))
	} else {
		add("DNS ("+set.DNS+")", "ok", "解析正常")
	}

	if client {
		clientChecks(set, add)
		return out
	}
	if gw.Active() {
		add("拦截规则", "ok", "已加载")
	} else {
		add("拦截规则", "warn", "未加载(透明代理未启用)")
	}
	if engine.WaitListening(set.TProxyPort, 50*time.Millisecond) == nil {
		add("Xray 监听", "ok", fmt.Sprintf("端口 %d", set.TProxyPort))
	} else {
		add("Xray 监听", "warn", fmt.Sprintf("端口 %d 未监听", set.TProxyPort))
	}
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// ipv6Checks explains how IPv6 traffic is handled on this LAN.
func ipv6Checks(set store.Settings, plan gateway.Plan, add func(name, status, detail string)) {
	iface := set.Interface
	if iface == "" {
		iface = gateway.DefaultInterface()
	}
	v6 := gateway.GlobalIPv6(iface)
	switch set.IPv6Mode {
	case "tproxy":
		if len(v6) == 0 {
			add("IPv6", "warn", "已开启 IPv6 透明代理,但网卡 "+iface+" 没有公网 IPv6 地址")
			return
		}
		if set.IPv6RA {
			add("IPv6", "ok", fmt.Sprintf("IPv6 透明代理,本机在 %s 上宣告为 IPv6 默认路由器;放行本地前缀 %v", iface, plan.Bypass6))
		} else {
			add("IPv6", "warn", "IPv6 透明代理已开启,但未开启路由宣告:需在主路由上把客户端的 IPv6 网关指向本机,否则 IPv6 流量不经过 StarGate")
		}
	case "off":
		if len(v6) > 0 {
			add("IPv6", "warn", "局域网有 IPv6 但未做任何处理:客户端可能通过 IPv6 直接访问被代理的网站")
		} else {
			add("IPv6", "ok", "局域网没有公网 IPv6")
		}
	default:
		if len(v6) > 0 {
			add("IPv6", "ok", "仅代理 IPv4:代理域名不返回 IPv6 地址(需客户端使用本机或经本机的 DNS);国内网站可继续走 IPv6 直连")
		} else {
			add("IPv6", "ok", "局域网没有公网 IPv6")
		}
	}
}

func xrayVersion(bin string) ([]byte, error) {
	cmd := exec.Command(bin, "version")
	procattr.Set(cmd)
	return cmd.Output()
}

func clientChecks(set store.Settings, add func(name, status, detail string)) {
	helper := "127.0.0.1:" + strconv.Itoa(set.HelperPort)
	if engine.WaitDial(helper, 100*time.Millisecond) == nil {
		add("Xray 运行", "ok", "内部代理 "+helper+" 可连接")
	} else {
		add("Xray 运行", "warn", "未运行(代理未启动)")
	}
	if !sysproxy.Supported() {
		add("系统代理", "warn", "当前系统不支持自动设置,请在应用中手动配置代理")
		return
	}
	st, err := sysproxy.Get()
	switch {
	case err != nil:
		add("系统代理", "warn", err.Error())
	case !st.Enabled:
		add("系统代理", "warn", "未启用")
	default:
		add("系统代理", "ok", "已指向 "+st.Server)
	}
}
