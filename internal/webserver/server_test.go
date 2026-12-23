package webserver

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestRedirectTarget(t *testing.T) {
	for _, c := range []struct {
		host string
		port int
		want string
	}{
		{"192.168.1.2", 443, "https://192.168.1.2/a?b=1"},
		{"192.168.1.2:80", 8443, "https://192.168.1.2:8443/a?b=1"},
		{"[fd00::2]", 443, "https://[fd00::2]/a?b=1"},
		{"gw.example.com:8000", 443, "https://gw.example.com/a?b=1"},
	} {
		r := httptest.NewRequest("GET", "/a?b=1", nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		Redirect(c.port).ServeHTTP(w, r)
		if got := w.Header().Get("Location"); got != c.want {
			t.Errorf("%s: %s, want %s", c.host, got, c.want)
		}
	}
}

func TestServeRedirectAndMove(t *testing.T) {
	cert, fp, err := SelfSigned(t.TempDir(), LocalIPs(), time.Now())
	if err != nil || fp == "" {
		t.Fatal(err)
	}
	s := New("127.0.0.1", &cert, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	port, httpPort := freePort(t), freePort(t)
	if err := s.Start(port, httpPort); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
	get := func(url string) string {
		res, err := client.Get(url)
		if err != nil {
			return err.Error()
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	at := func(scheme string, p int) string { return scheme + "://" + net.JoinHostPort("127.0.0.1", itoa(p)) }
	if got := get(at("http", httpPort)); got != "ok" {
		t.Fatalf("redirect: %s", got)
	}
	// a busy port leaves the old listeners in place
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if err := s.Apply(busy.Addr().(*net.TCPAddr).Port, httpPort); err == nil {
		t.Fatal("expected a busy-port error")
	}
	if got := get(at("http", httpPort)); got != "ok" {
		t.Fatalf("after failed change: %s", got)
	}
	next := freePort(t)
	if err := s.Apply(next, httpPort); err != nil {
		t.Fatal(err)
	}
	if got := get(at("http", httpPort)); got != "ok" || s.Status().HTTPSPort != next {
		t.Fatalf("after move: %s %+v", got, s.Status())
	}
	// a busy redirect port is reported, not fatal
	if err := s.Apply(next, busy.Addr().(*net.TCPAddr).Port); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Redirect || st.Error == "" {
		t.Fatalf("%+v", st)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
