package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"stargate/internal/auth"
	"stargate/internal/gateway"
	"stargate/internal/service"
	"stargate/internal/store"
)

func setup(t *testing.T, weak bool) (*httptest.Server, *Server) {
	t.Helper()
	st, _ := store.Open(filepath.Join(t.TempDir(), "s.json"))
	if _, err := auth.Ensure(st, "tester", "Str0ng-Passw0rd", false); err != nil {
		t.Fatal(err)
	}
	gw := gateway.New()
	s := New(st, service.New(st, gw, service.NewLogBuf(100)), gw, weak)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s
}

func do(t *testing.T, c *http.Client, method, url string, body any, csrf bool) (*http.Response, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, url, rd)
	if csrf {
		req.Header.Set("X-StarGate", "1")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func client() *http.Client {
	jar := &cookieJar{m: map[string][]*http.Cookie{}}
	return &http.Client{Jar: jar}
}

type cookieJar struct{ m map[string][]*http.Cookie }

func (j *cookieJar) SetCookies(u *url.URL, c []*http.Cookie) { j.m[u.Host] = append(j.m[u.Host], c...) }
func (j *cookieJar) Cookies(u *url.URL) []*http.Cookie       { return j.m[u.Host] }

func TestAuthFlow(t *testing.T) {
	ts, _ := setup(t, false)
	c := client()
	if r, _ := do(t, c, "GET", ts.URL+"/api/status", nil, false); r.StatusCode != 401 {
		t.Fatalf("unauth status = %d", r.StatusCode)
	}
	if r, _ := do(t, c, "POST", ts.URL+"/api/auth/login", map[string]string{"username": "tester", "password": "Str0ng-Passw0rd"}, false); r.StatusCode != 403 {
		t.Fatalf("login without csrf header = %d", r.StatusCode)
	}
	if r, _ := do(t, c, "POST", ts.URL+"/api/auth/login", map[string]string{"username": "tester", "password": "nope"}, true); r.StatusCode != 401 {
		t.Fatal("bad password")
	}
	if r, _ := do(t, c, "POST", ts.URL+"/api/auth/login", map[string]string{"username": "tester", "password": "Str0ng-Passw0rd"}, true); r.StatusCode != 200 {
		t.Fatal("login")
	}
	if r, _ := do(t, c, "GET", ts.URL+"/api/status", nil, false); r.StatusCode != 200 {
		t.Fatal("status after login")
	}
	if r, _ := do(t, c, "POST", ts.URL+"/api/nodes/import", map[string]string{"text": "trojan://pw@a.example.com:443#A"}, false); r.StatusCode != 403 {
		t.Fatal("mutation requires csrf header")
	}
	_, out := do(t, c, "POST", ts.URL+"/api/nodes/import", map[string]string{"text": "trojan://pw@a.example.com:443#A\nbogus://x"}, true)
	if out["added"].(float64) != 1 {
		t.Fatalf("%v", out)
	}
	// weak new password rejected in strict mode
	if r, _ := do(t, c, "PUT", ts.URL+"/api/auth/account", map[string]string{"current_password": "Str0ng-Passw0rd", "new_password": "abc"}, true); r.StatusCode != 400 {
		t.Fatalf("weak password status %d", r.StatusCode)
	}
	if r, _ := do(t, c, "PUT", ts.URL+"/api/auth/account", map[string]string{"current_password": "Str0ng-Passw0rd", "username": "bob", "new_password": "An0ther-Strong-Pw"}, true); r.StatusCode != 200 {
		t.Fatal("account change")
	}
	if r, _ := do(t, c, "GET", ts.URL+"/api/status", nil, false); r.StatusCode != 401 {
		t.Fatal("sessions must end after credential change")
	}
}

func TestNodesDoNotLeakSecrets(t *testing.T) {
	ts, _ := setup(t, false)
	c := client()
	do(t, c, "POST", ts.URL+"/api/auth/login", map[string]string{"username": "tester", "password": "Str0ng-Passw0rd"}, true)
	do(t, c, "POST", ts.URL+"/api/nodes/import", map[string]string{"text": "trojan://SECRETPW@a.example.com:443#A"}, true)
	req, _ := http.NewRequest("GET", ts.URL+"/api/nodes", nil)
	resp, _ := c.Do(req)
	var buf bytes.Buffer
	buf.ReadFrom(resp.Body)
	if bytes.Contains(buf.Bytes(), []byte("SECRETPW")) {
		t.Fatal("node credentials leaked through API")
	}
}
