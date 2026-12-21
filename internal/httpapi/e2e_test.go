package httpapi

import (
	"os"
	"strings"
	"testing"

	"stargate/internal/store"
)

// TestE2ERuleValidatedByXray: an unknown geosite must be rejected before it
// is saved (needs STARGATE_XRAY_BIN / STARGATE_XRAY_ASSETS).
func TestE2ERuleValidatedByXray(t *testing.T) {
	bin, assets := os.Getenv("STARGATE_XRAY_BIN"), os.Getenv("STARGATE_XRAY_ASSETS")
	if bin == "" || assets == "" {
		t.Skip("STARGATE_XRAY_BIN / STARGATE_XRAY_ASSETS not set")
	}
	a, s := login(t)
	_ = s.St.Update(func(d *store.Data) error {
		d.Settings.XrayBin, d.Settings.AssetDir, d.Settings.RuntimeDir = bin, assets, t.TempDir()
		return nil
	})
	a.ok("POST", "/api/nodes/import", map[string]string{"text": "trojan://pw@hk1.example.com:443#HK-1"})
	var id string
	s.St.View(func(d *store.Data) { id = d.Nodes[0].ID })
	a.ok("POST", "/api/nodes/"+id+"/select", nil)
	code, out := a.call("PUT", "/api/rules", []map[string]any{{"name": "typo", "enabled": true, "domains": []string{"geosite:netflixx"}, "target": "proxy"}})
	if code != 400 || !strings.Contains(out.(map[string]any)["error"].(string), "netflixx") {
		t.Fatalf("%d %v", code, out)
	}
	s.St.View(func(d *store.Data) {
		if len(d.Rules) != 0 {
			t.Fatal("invalid rule must not be saved")
		}
	})
	a.ok("PUT", "/api/rules", []map[string]any{{"name": "ok", "enabled": true, "domains": []string{"geosite:netflix"}, "target": "proxy"}})
}
