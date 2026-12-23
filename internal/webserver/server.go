// Package webserver serves the management UI: one HTTPS (or plain HTTP)
// listener plus, with TLS, an HTTP listener that redirects to it. Ports can be
// changed while running.
package webserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Status describes the running listeners.
type Status struct {
	TLS       bool   `json:"tls"`
	HTTPSPort int    `json:"port"`      // the UI port (HTTPS when TLS)
	HTTPPort  int    `json:"http_port"` // 0 = redirect disabled
	Redirect  bool   `json:"redirecting"`
	Error     string `json:"redirect_error,omitempty"`
}

type Server struct {
	handler http.Handler
	cert    *tls.Certificate // nil = plain HTTP
	host    string

	mu       sync.Mutex
	main     *http.Server
	redirect *http.Server
	port     int
	httpPort int
	httpErr  string
}

// New prepares a server on host; cert nil means plain HTTP without redirect.
func New(host string, cert *tls.Certificate, handler http.Handler) *Server {
	return &Server{host: host, cert: cert, handler: handler}
}

// Start opens the UI listener (fatal on failure) and the redirect listener
// (a failure there is only recorded in the status).
func (s *Server) Start(port, httpPort int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ln, err := s.listen(port)
	if err != nil {
		return err
	}
	s.main, s.port = s.serveMain(ln), ln.Addr().(*net.TCPAddr).Port
	s.setRedirect(httpPort)
	return nil
}

// Apply switches ports. The new UI port is opened before the old one is
// closed, so a failure leaves everything as it was.
func (s *Server) Apply(port, httpPort int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if port != s.port {
		// the redirect may be holding the port the UI moves to
		if s.redirect != nil && port == s.httpPort {
			s.stopRedirect()
		}
		ln, err := s.listen(port)
		if err != nil {
			s.setRedirect(s.httpPort)
			return fmt.Errorf("无法监听端口 %d: %w", port, err)
		}
		old := s.main
		s.main, s.port = s.serveMain(ln), port
		s.stopRedirect() // it points at the old port
		go shutdown(old) // lets the request doing the change finish
	}
	s.setRedirect(httpPort)
	return nil
}

func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{TLS: s.cert != nil, HTTPSPort: s.port, HTTPPort: s.httpPort, Redirect: s.redirect != nil, Error: s.httpErr}
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopRedirect()
	shutdown(s.main)
}

func (s *Server) listen(port int) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort(s.host, strconv.Itoa(port)))
}

func (s *Server) serveMain(ln net.Listener) *http.Server {
	hs := &http.Server{Handler: s.handler, ReadHeaderTimeout: 10 * time.Second}
	if s.cert != nil {
		hs.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*s.cert}}
		go func() { _ = hs.ServeTLS(ln, "", "") }()
	} else {
		go func() { _ = hs.Serve(ln) }()
	}
	return hs
}

func (s *Server) setRedirect(httpPort int) {
	if s.redirect != nil && httpPort == s.httpPort {
		return
	}
	s.stopRedirect()
	s.httpPort, s.httpErr = httpPort, ""
	if s.cert == nil || httpPort == 0 || httpPort == s.port {
		return
	}
	ln, err := s.listen(httpPort)
	if err != nil {
		s.httpErr = err.Error()
		return
	}
	hs := &http.Server{Handler: Redirect(s.port), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second}
	s.redirect = hs
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.mu.Lock()
			s.httpErr = err.Error()
			s.mu.Unlock()
		}
	}()
}

func (s *Server) stopRedirect() {
	if s.redirect != nil {
		_ = s.redirect.Close()
		s.redirect = nil
	}
}

func shutdown(hs *http.Server) {
	if hs == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := hs.Shutdown(ctx); err != nil { // log streams never end by themselves
		_ = hs.Close()
	}
}

// Redirect sends every request to the same host on the HTTPS port.
func Redirect(httpsPort int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		} else if len(host) > 1 && host[0] == '[' && host[len(host)-1] == ']' {
			host = host[1 : len(host)-1]
		}
		if host == "" {
			http.Error(w, "缺少 Host", http.StatusBadRequest)
			return
		}
		target := net.JoinHostPort(host, strconv.Itoa(httpsPort))
		if httpsPort == 443 {
			target = target[:len(target)-len(":443")]
		}
		http.Redirect(w, r, "https://"+target+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	})
}
