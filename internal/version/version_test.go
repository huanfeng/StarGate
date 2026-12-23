package version

import (
	"os"
	"strings"
	"testing"
)

func TestBaseMatchesVersionFile(t *testing.T) {
	b, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(b)); got != Base {
		t.Fatalf("VERSION is %s, version.Base is %s: change both", got, Base)
	}
}
