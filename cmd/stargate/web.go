package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"stargate/internal/httpapi"
	"stargate/internal/store"
	"stargate/internal/version"
	"stargate/internal/webserver"
)

func sessionsPath(dataPath string) string {
	return filepath.Join(filepath.Dir(dataPath), "sessions.json")
}

// dropSessions signs everyone out after the password changed from the CLI
// (takes effect when the service is restarted).
func dropSessions(dataPath string) { _ = os.Remove(sessionsPath(dataPath)) }

// startWeb serves the management UI. A gateway uses HTTPS with a self-signed
// certificate and redirects HTTP to it; STARGATE_TLS=0 keeps plain HTTP
// (development, or behind a TLS-terminating proxy).
func startWeb(st *store.Store, srv *httpapi.Server, dataPath string) (*webserver.Server, error) {
	set := st.D.Settings
	listen := set.WebListen
	if set.IsClient() {
		listen = set.ClientListen()
	}
	env := os.Getenv("STARGATE_LISTEN")
	if env != "" {
		listen = env
	}
	host, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("监听地址无效 %q: %w", listen, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil, fmt.Errorf("监听端口无效 %q", portText)
	}
	dir := filepath.Dir(dataPath)
	srv.Sessions.Persist(sessionsPath(dataPath))

	var cert *tls.Certificate
	scheme := "http"
	if !set.IsClient() && os.Getenv("STARGATE_TLS") != "0" {
		c, fingerprint, err := webserver.SelfSigned(filepath.Join(dir, "tls"), webserver.LocalIPs(), time.Now())
		if err != nil {
			return nil, fmt.Errorf("生成管理界面证书: %w", err)
		}
		cert, scheme, srv.Secure = &c, "https", true
		fmt.Fprintf(os.Stderr, "[stargate] 使用自签名证书,浏览器首次访问会提示不受信任。SHA-256 指纹: %s\n", fingerprint)
	}
	web := webserver.New(host, cert, srv.Handler())
	httpPort := set.HTTPPort()
	if err := web.Start(port, httpPort); err != nil {
		if env != "" || port == 8080 {
			return nil, err
		}
		// do not lock the admin out because another service owns the port
		fmt.Fprintf(os.Stderr, "[stargate] 无法监听 %s: %v;临时改用 8080\n", listen, err)
		port = 8080
		if err := web.Start(port, httpPort); err != nil {
			return nil, err
		}
	}
	if env == "" { // an address fixed by the environment is not editable in the UI
		srv.Web = web
	}
	status := web.Status()
	fmt.Fprintf(os.Stderr, "[stargate] Web 管理界面: %s://%s (版本 %s)\n", scheme, net.JoinHostPort(host, strconv.Itoa(port)), version.Version)
	if status.Error != "" {
		fmt.Fprintf(os.Stderr, "[stargate] HTTP 跳转未启用(端口 %d): %s\n", httpPort, status.Error)
	}
	return web, nil
}
