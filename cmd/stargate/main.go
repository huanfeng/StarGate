// Command stargate is the Proxy Gateway Manager (phase 1: CLI + core).
package main

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"stargate/internal/auth"
	"stargate/internal/compile/xray"
	"stargate/internal/elevate"
	"stargate/internal/engine"
	"stargate/internal/gateway"
	"stargate/internal/httpapi"
	"stargate/internal/node"
	"stargate/internal/selfupdate"
	"stargate/internal/service"
	"stargate/internal/store"
	"stargate/internal/sub"
	"stargate/internal/version"
)

const usage = `stargate - Proxy Gateway Manager (Xray)

用法: stargate [-data FILE] <命令>

  serve                    启动 Web 管理服务(守护进程模式,systemd 使用)
  client                   桌面客户端: Web 管理服务 + 托盘图标(Windows 默认)
  user set <用户名>        设置管理员用户名与密码(密码取自 $STARGATE_NEW_PASSWORD 或标准输入)
  reset-password           生成随机强密码并打印(只显示一次)
  version                  显示版本
  guide                    打印使用说明(也可 GET /api/guide、/api/spec、/api/diagnose)
  run                      前台运行: 启动 xray,就绪后加载拦截规则,退出时清理
  status                   显示状态
  node import <链接...>    导入分享链接
  node list                列出节点
  node use <ID前缀>        选择全局节点
  sub add <名称> <URL>     添加订阅
  sub list                 列出订阅
  sub update [名称]        更新订阅(默认全部)
  set <key> <value>        修改设置: dns remote_dns proxy_mode dns_hijack block_quic
                           tproxy_port xray_bin asset_dir block_ads proxy_udp
  config xray|nft          打印生成的 xray.json / nft 脚本
  config check             用 xray -test 与 nft -c 预检
  rules apply              仅加载规则(调试/原型,不启动 xray)
  rules clear              清除 StarGate 的 nft/路由规则(不依赖其他组件)

数据文件默认 $STARGATE_DATA 或 ` + "%s" + `
`

func main() {
	args := os.Args[1:]
	dataPath := os.Getenv("STARGATE_DATA")
	if dataPath == "" {
		dataPath = store.DefaultDataPath()
	}
	if len(args) >= 2 && args[0] == "-data" {
		dataPath, args = args[1], args[2:]
	}
	// "--after PID": started by an elevated relaunch; wait for the old
	// process to release the port and the state file first.
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--after" {
			if pid, err := strconv.ParseUint(args[i+1], 10, 32); err == nil {
				elevate.WaitExit(uint32(pid), 20*time.Second)
			}
			args = append(args[:i:i], args[i+2:]...)
			break
		}
	}
	if len(args) == 0 && runtime.GOOS == "windows" {
		args = []string{"client"} // double-clicked
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "help" {
		fmt.Printf(usage, store.DefaultDataPath())
		return
	}
	// Run by stargate-update.service; must not open (or write) the state file.
	if args[0] == "apply-update" && len(args) == 2 {
		if err := selfupdate.ApplyStaged(args[1], selfupdate.ServiceExe); err != nil {
			fmt.Fprintln(os.Stderr, "错误:", err)
			os.Exit(1)
		}
		return
	}
	if err := dispatch(dataPath, args); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		fatalDialog(err)
		os.Exit(1)
	}
}

func dispatch(dataPath string, args []string) error {
	st, err := store.Open(dataPath)
	if err != nil {
		return err
	}
	switch args[0] {
	case "node":
		return cmdNode(st, args[1:])
	case "sub":
		return cmdSub(st, args[1:])
	case "set":
		if len(args) != 3 {
			return fmt.Errorf("用法: stargate set <key> <value>")
		}
		if err := setSetting(&st.D.Settings, args[1], args[2]); err != nil {
			return err
		}
		return st.Save()
	case "config":
		return cmdConfig(st, args[1:])
	case "rules":
		if len(args) == 2 && args[1] == "clear" {
			return gateway.New().Clear(plan(st))
		}
		if len(args) == 2 && args[1] == "apply" { // 原型/调试: 不启动 xray,仅加载规则
			return gateway.New().Apply(plan(st))
		}
	case "status":
		return cmdStatus(st)
	case "run":
		return cmdRun(st)
	case "serve":
		return cmdServe(st, dataPath)
	case "client":
		return cmdClient(st)
	case "version":
		fmt.Println(version.Version)
		return nil
	case "guide":
		fmt.Print(httpapi.Guide())
		return nil
	case "user":
		if len(args) == 3 && args[1] == "set" {
			pw := os.Getenv("STARGATE_NEW_PASSWORD")
			if pw == "" {
				fmt.Fprint(os.Stderr, "新密码: ")
				line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				pw = strings.TrimRight(line, "\r\n")
			}
			if err := auth.SetCredentials(st, args[2], pw, allowWeak()); err != nil {
				return err
			}
			dropSessions(dataPath)
			fmt.Println("已更新管理员账号")
			return nil
		}
	case "reset-password":
		pw := auth.RandomPassword()
		user := st.D.Auth.Username
		if user == "" {
			user = "admin"
		}
		if err := auth.SetCredentials(st, user, pw, true); err != nil {
			return err
		}
		dropSessions(dataPath)
		fmt.Printf("用户名: %s\n新密码: %s\n", user, pw)
		return nil
	}
	fmt.Printf(usage, store.DefaultDataPath())
	return fmt.Errorf("未知命令: %s", strings.Join(args, " "))
}

func plan(st *store.Store) gateway.Plan { return service.PlanFor(&st.D) }

func setSetting(s *store.Settings, k, v string) error {
	b := v == "1" || v == "true" || v == "on"
	switch k {
	case "web_listen": // 管理界面(网关模式为 HTTPS),重启服务后生效
		if _, _, err := net.SplitHostPort(v); err != nil {
			return fmt.Errorf("应为 地址:端口: %s", v)
		}
		s.WebListen = v
	case "web_http_port": // 0 = 关闭 HTTP 跳转
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 65535 {
			return fmt.Errorf("端口无效: %s", v)
		}
		s.WebHTTPPort = &n
	case "dns":
		s.DNS = v
	case "xray_bin":
		s.XrayBin = v
	case "runtime_dir":
		s.RuntimeDir = v
	case "asset_dir":
		s.AssetDir = v
	case "block_ads":
		s.BlockAds = b
	case "proxy_udp":
		s.ProxyUDP = b
	case "tproxy_port":
		_, err := fmt.Sscanf(v, "%d", &s.TProxyPort)
		return err
	case "proxy_mode":
		switch v {
		case store.ModeRule, store.ModeGFW, store.ModeGlobal, store.ModeDirect:
			s.ProxyMode = v
		default:
			return fmt.Errorf("proxy_mode 可选: rule gfwlist global direct")
		}
	case "remote_dns":
		s.RemoteDNS = v
	case "dns_hijack":
		s.DNSHijack = b
	case "block_quic":
		s.BlockQUIC = b
	default:
		return fmt.Errorf("未知设置项 %q", k)
	}
	return nil
}

func cmdNode(st *store.Store, a []string) error {
	if len(a) == 0 {
		return fmt.Errorf("node import|list|use")
	}
	switch a[0] {
	case "import":
		added := 0
		for _, l := range a[1:] {
			n, err := node.ParseLink(l)
			if err != nil {
				fmt.Fprintln(os.Stderr, "跳过:", err)
				continue
			}
			if st.Node(n.ID) == nil {
				st.D.Nodes = append(st.D.Nodes, n)
				added++
			}
		}
		fmt.Printf("导入 %d 个节点\n", added)
		return st.Save()
	case "list":
		for _, n := range st.D.Nodes {
			mark := " "
			if n.ID == st.D.Settings.ActiveNode {
				mark = "*"
			}
			stale := ""
			if n.Stale {
				stale = " [失效]"
			}
			fmt.Printf("%s %s  %-6s %s:%d  %s%s\n", mark, n.ID, n.Protocol, n.Address, n.Port, n.Name, stale)
		}
		return nil
	case "use":
		if len(a) != 2 {
			return fmt.Errorf("node use <ID前缀>")
		}
		var hit *node.Node
		for _, n := range st.D.Nodes {
			if strings.HasPrefix(n.ID, a[1]) {
				if hit != nil {
					return fmt.Errorf("前缀 %q 不唯一", a[1])
				}
				hit = n
			}
		}
		if hit == nil {
			return fmt.Errorf("未找到节点 %q", a[1])
		}
		st.D.Settings.ActiveNode = hit.ID
		fmt.Println("全局节点:", hit.Name)
		return st.Save()
	}
	return fmt.Errorf("未知 node 子命令 %q", a[0])
}

func cmdSub(st *store.Store, a []string) error {
	if len(a) == 0 {
		return fmt.Errorf("sub add|list|update")
	}
	switch a[0] {
	case "add":
		if len(a) != 3 {
			return fmt.Errorf("sub add <名称> <URL>")
		}
		st.D.Subscriptions = append(st.D.Subscriptions, &store.Subscription{ID: a[1], Name: a[1], URL: a[2]})
		return st.Save()
	case "list":
		for _, s := range st.D.Subscriptions {
			fmt.Printf("%s  更新于 %s  %s\n", s.Name, s.Updated, s.LastError) // URL 含令牌,不输出
		}
		return nil
	case "update":
		for _, s := range st.D.Subscriptions {
			if len(a) > 1 && a[1] != s.Name {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			body, err := sub.Fetch(ctx, s.URL, s.UserAgent, nil)
			cancel()
			if err != nil {
				s.LastError = err.Error()
				fmt.Printf("%s: 失败: %v\n", s.Name, err)
				continue
			}
			nodes, skipped := sub.Parse(body)
			if len(nodes) == 0 {
				s.LastError = "订阅中没有可用节点"
				fmt.Printf("%s: %s(保留旧节点)\n", s.Name, s.LastError)
				continue
			}
			added, stale := st.MergeSubscription(s.ID, nodes)
			s.Updated, s.LastError = time.Now().Format(time.RFC3339), ""
			fmt.Printf("%s: 共 %d 个节点, 新增 %d, 失效 %d, 跳过 %d\n", s.Name, len(nodes), added, stale, len(skipped))
		}
		return st.Save()
	}
	return fmt.Errorf("未知 sub 子命令 %q", a[0])
}

func cmdConfig(st *store.Store, a []string) error {
	if len(a) == 0 {
		return fmt.Errorf("config xray|nft|check")
	}
	switch a[0] {
	case "xray":
		b, err := xray.Build(xray.FromData(&st.D))
		if err != nil {
			return err
		}
		fmt.Println(string(b)) // 注意: 含节点凭据
		return nil
	case "nft":
		fmt.Print(gateway.NFTScript(plan(st)))
		return nil
	case "check":
		if err := gateway.New().Check(plan(st)); err != nil {
			return fmt.Errorf("nft: %w", err)
		}
		fmt.Println("nft 脚本通过")
		x, cleanup, err := writeXray(st)
		if err != nil {
			return err
		}
		defer cleanup()
		if err := x.Test(); err != nil {
			return err
		}
		fmt.Println("xray 配置通过")
		return nil
	}
	return fmt.Errorf("未知 config 子命令 %q", a[0])
}

// writeXray renders the config into the runtime dir (0600, it holds credentials).
func writeXray(st *store.Store) (*engine.Xray, func(), error) {
	s := st.D.Settings
	b, err := xray.Build(xray.FromData(&st.D))
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(s.RuntimeDir, 0o750); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(s.RuntimeDir, "xray.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, nil, err
	}
	return &engine.Xray{Bin: s.XrayBin, Config: path, AssetDir: s.AssetDir, Log: os.Stderr}, func() {}, nil
}

func cmdStatus(st *store.Store) error {
	s := st.D.Settings
	n := st.Node(s.ActiveNode)
	name := "(未选择)"
	if n != nil {
		name = n.Name
	}
	fmt.Printf("全局节点: %s\n节点数: %d  订阅数: %d\n", name, len(st.D.Nodes), len(st.D.Subscriptions))
	fmt.Printf("nft 规则已加载: %v\n", gateway.New().Active())
	if err := engine.WaitListening(s.TProxyPort, 200*time.Millisecond); err == nil {
		fmt.Printf("Xray TPROXY 端口 %d: 监听中\n", s.TProxyPort)
	} else {
		fmt.Printf("Xray TPROXY 端口 %d: 未监听\n", s.TProxyPort)
	}
	return nil
}

func cmdRun(st *store.Store) error {
	s := st.D.Settings
	x, _, err := writeXray(st)
	if err != nil {
		return err
	}
	if err := x.Test(); err != nil {
		return err
	}
	gw := gateway.New()
	if err := gw.Check(plan(st)); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() { x.Supervise(ctx); close(done) }()

	// 开机默认不拦截,等 Xray 就绪后才加载规则
	if err := engine.WaitListening(s.TProxyPort, 20*time.Second); err != nil {
		stop()
		<-done
		return err
	}
	if err := gw.Apply(plan(st)); err != nil {
		stop()
		<-done
		_ = gw.Clear(plan(st))
		return err
	}
	fmt.Fprintln(os.Stderr, "[stargate] 透明代理已启用")
	<-ctx.Done()
	fmt.Fprintln(os.Stderr, "[stargate] 正在停止: 先移除规则,再停 Xray")
	err = gw.Clear(plan(st))
	<-done
	return err
}

func allowWeak() bool { return os.Getenv("STARGATE_ALLOW_WEAK_PASSWORD") == "1" }

// cmdServe runs the web UI and, if it was enabled before, the transparent proxy.
// Rules are always removed on exit; they are re-created on the next start.
func cmdServe(st *store.Store, dataPath string) error {
	weak := allowWeak()
	gen, err := auth.Ensure(st, os.Getenv("STARGATE_ADMIN_USER"), os.Getenv("STARGATE_ADMIN_PASSWORD"), weak)
	if err != nil {
		return fmt.Errorf("初始化管理员失败: %w", err)
	}
	if gen != "" {
		fmt.Fprintf(os.Stderr, "[stargate] 已创建管理员账号 %q,初始密码(仅显示一次): %s\n", st.D.Auth.Username, gen)
	}
	if weak {
		fmt.Fprintln(os.Stderr, "[stargate] 警告: STARGATE_ALLOW_WEAK_PASSWORD=1,允许弱密码,仅限开发环境")
	}
	logs := service.NewLogBuf(2000)
	gw := gateway.New()
	svc := service.New(st, gw, logs)
	srv := httpapi.New(st, svc, gw, weak)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	web, err := startWeb(st, srv, dataPath)
	if err != nil {
		return err
	}
	go srv.AutoRefresh(ctx)
	go svc.Maintain(ctx)
	svc.Notify.Boot(time.Now())
	go svc.Notify.Run(ctx)
	defer svc.Notify.Shutdown()

	if st.D.Settings.Enabled {
		go func() {
			if err := svc.Start(); err != nil {
				fmt.Fprintln(os.Stderr, "[stargate] 自动启用透明代理失败:", err)
			}
		}()
	}
	<-ctx.Done()
	svc.Shutdown()
	web.Close()
	return nil
}
