package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"stargate/internal/auth"
	"stargate/internal/elevate"
	"stargate/internal/gateway"
	"stargate/internal/httpapi"
	"stargate/internal/service"
	"stargate/internal/store"
	"stargate/internal/tray"
	"stargate/internal/version"
)

// cmdClient runs StarGate as a desktop client (v2rayN-like): the web UI on
// loopback plus a tray icon. The proxy uses local SOCKS/HTTP inbounds and
// the OS proxy setting instead of TPROXY.
func cmdClient(st *store.Store) error {
	logw := clientLog(st)
	if !store.ClientOnly && !st.D.Settings.IsClient() {
		fmt.Fprintln(logw, "[stargate] 提示: 当前为网关模式;桌面使用请在设置中切换为客户端模式")
	}
	if st.D.Settings.AlwaysAdmin && elevate.Supported() && os.Getenv("STARGATE_LISTEN") == "" {
		if elevate.IsElevated() {
			go tray.PromoteAutostart()
		} else if exe, err := os.Executable(); err == nil {
			if err := elevate.Relaunch(exe, fmt.Sprintf("client --after %d", os.Getpid())); err == nil {
				return nil // the elevated copy takes over
			}
			fmt.Fprintln(logw, "[stargate] 已设置「总是以管理员身份运行」,但提权被取消,本次以普通权限运行")
		}
	}
	listen := st.D.Settings.ClientListen()
	if v := os.Getenv("STARGATE_LISTEN"); v != "" {
		listen = v
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		// Most likely another StarGate instance: bring its UI up and leave.
		if errors.Is(err, syscall.EADDRINUSE) || isAddrInUse(err) {
			_ = openURL("http://" + loopback(listen))
			return nil
		}
		return err
	}
	gen, err := auth.Ensure(st, os.Getenv("STARGATE_ADMIN_USER"), os.Getenv("STARGATE_ADMIN_PASSWORD"), allowWeak())
	if err != nil {
		return fmt.Errorf("初始化管理员失败: %w", err)
	}
	if gen != "" {
		fmt.Fprintf(logw, "[stargate] 已创建管理员账号 %q,初始密码(仅显示一次): %s\n[stargate] 托盘菜单「打开管理界面」可免密登录\n", st.D.Auth.Username, gen)
	}
	logs := service.NewLogBuf(2000)
	logs.Tee(logw)
	gw := gateway.New()
	svc := service.New(st, gw, logs)
	srv := httpapi.New(st, svc, gw, allowWeak())
	srv.UseDesktopSessions(filepath.Dir(st.Path()))
	if elevate.Supported() {
		srv.Elevate = func() error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			if err := elevate.Relaunch(exe, fmt.Sprintf("client --after %d", os.Getpid())); err != nil {
				return err
			}
			go func() { time.Sleep(300 * time.Millisecond); tray.Stop() }() // the elevated copy takes over
			return nil
		}
	}
	if exe, err := os.Executable(); err == nil {
		_ = os.Remove(exe + ".old") // left by a previous update
		srv.Restart = func() error {
			cmd := exec.Command(exe, "client", "--after", fmt.Sprint(os.Getpid()))
			if err := cmd.Start(); err != nil {
				return err
			}
			go func() { time.Sleep(time.Second); tray.Stop() }() // the new copy takes over
			return nil
		}
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		if err := hs.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(logw, "[stargate] Web 服务异常退出:", err)
			tray.Stop()
		}
	}()
	go srv.AutoRefresh(ctx)
	go svc.Maintain(ctx)
	svc.Notify.Boot(time.Now())
	go svc.Notify.Run(ctx)
	defer svc.Notify.Shutdown()
	fmt.Fprintf(logw, "[stargate] 客户端模式启动,管理界面 http://%s (版本 %s)\n", loopback(listen), version.Version)

	if st.D.Settings.Enabled {
		go func() {
			if err := svc.Start(); err != nil {
				fmt.Fprintln(logw, "[stargate] 自动启动代理失败:", err)
			}
		}()
	} else {
		svc.CleanupSysProxy()
	}
	go func() { <-ctx.Done(); tray.Stop() }()
	tray.Run(tray.Options{App: srv, SetSystemProxy: svc.SetSystemProxy})

	svc.Shutdown() // restores the system proxy, stops Xray
	shut, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return hs.Shutdown(shut)
}

// clientLog returns where client-mode messages go: stderr plus a log file
// next to the data file (a GUI process on Windows has no console).
func clientLog(st *store.Store) io.Writer {
	dir := filepath.Dir(st.Path())
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return os.Stderr
	}
	path := filepath.Join(dir, "stargate.log")
	if fi, err := os.Stat(path); err == nil && fi.Size() > 4<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return os.Stderr
	}
	return io.MultiWriter(f, os.Stderr) // file first: stderr may be invalid in a GUI process
}

func loopback(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
