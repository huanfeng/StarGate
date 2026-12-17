package sysproxy

import (
	"strings"
	"testing"
)

func TestBypassGroups(t *testing.T) {
	// A custom list adds to the built-in groups: loopback must stay excluded.
	got := Bypass(true, true, "*.corp.example.com;*.local.example.net")
	for _, want := range []string{"localhost", "127.*", "192.168.*", "<local>", "*.corp.example.com", "*.local.example.net"} {
		if !strings.Contains(";"+got+";", ";"+want+";") {
			t.Fatalf("%q missing in %q", want, got)
		}
	}
	if got := Bypass(false, false, ""); got != "" {
		t.Fatalf("all groups off: %q", got)
	}
	if got := Bypass(false, true, ";x;"); strings.Contains(got, "127.") || !strings.HasSuffix(got, ";x") {
		t.Fatal(got)
	}
}
