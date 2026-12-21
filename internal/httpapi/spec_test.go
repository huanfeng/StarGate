package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"stargate/internal/node"
	"stargate/internal/store"
)

// Every registered route must be documented, and every documented route must
// exist: the self-describing spec may not drift from the server.
func TestEveryRouteIsDocumented(t *testing.T) {
	_, s := login(t)
	s.Handler()
	reg := map[string]bool{}
	for _, p := range s.routes {
		reg[p] = true
		d, ok := routeDocs[p]
		if !ok || d.Summary == "" || d.Effect == "" {
			t.Errorf("route %q has no documentation in routeDocs", p)
		}
	}
	for p := range routeDocs {
		if !reg[p] {
			t.Errorf("routeDocs documents %q which is not registered", p)
		}
	}
}

func TestSpecGuideAndDiagnose(t *testing.T) {
	a, s := login(t)
	// Public: no session needed.
	for _, p := range []string{"/api/guide", "/api/spec"} {
		resp, err := client().Get(a.base + p)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, err, resp)
		}
		resp.Body.Close()
	}
	if !strings.Contains(Guide(), "X-StarGate") {
		t.Fatal("guide must explain the auth header")
	}
	spec := a.ok("GET", "/api/spec", nil).(map[string]any)
	if len(spec["endpoints"].([]any)) < 50 {
		t.Fatalf("spec too small: %d", len(spec["endpoints"].([]any)))
	}

	// The diagnostic bundle must never leak credentials.
	n, _ := node.ParseLink("trojan://SECRETPW123@secret-host.example.net:443#HK")
	s.St.Update(func(d *store.Data) error {
		d.Nodes = append(d.Nodes, n)
		d.Subscriptions = append(d.Subscriptions, &store.Subscription{ID: "s1", Name: "sub", URL: "https://secret-sub.example.org/get?token=SUBTOKEN999"})
		d.Inbounds = append(d.Inbounds, &store.Inbound{ID: "i9", Name: "lan", Enabled: true, Protocol: "mixed", Listen: "0.0.0.0", Port: 18999, User: "u", Pass: "INBOUNDPASS777"})
		return nil
	})
	s.Svc.Logs.Write([]byte("[Warning] trouble vless://UUID-LEAK@secret-host.example.net:443?x=1\n"))
	raw, _ := json.Marshal(a.ok("GET", "/api/diagnose", nil))
	for _, secret := range []string{"SECRETPW123", "secret-host.example.net", "SUBTOKEN999", "secret-sub.example.org", "INBOUNDPASS777", "UUID-LEAK"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("diagnose leaked %q", secret)
		}
	}
	if !strings.Contains(string(raw), `"log_problems"`) {
		t.Fatal("diagnose should include log problems")
	}
}
