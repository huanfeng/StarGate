package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSourcesAndTagged(t *testing.T) {
	got := sources("c/", "o", []string{"m", "o"})
	if strings.Join(got, ",") != "c,o,m" {
		t.Fatal(got)
	}
	u, ok := tagged("https://p/https://github.com/a/b/releases/latest/download", "1.2.3")
	if !ok || u != "https://p/https://github.com/a/b/releases/download/v1.2.3" {
		t.Fatal(u)
	}
	if !newer("26.12.22", "26.11.9") || newer("26.11.9", "26.11.9") || newer("26.9.1", "26.11.9") {
		t.Fatal("newer")
	}
}

// A mirror serving a web page or a tampered file is skipped; only content that
// matches the trusted digest is accepted.
func TestXrayMirrorFallbackVerified(t *testing.T) {
	good := []byte("the real archive")
	sum := sha256.Sum256(good)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/junk/"):
			w.Write([]byte("<html>welcome</html>"))
		case r.URL.Path == "/good/releases/download/v"+PinnedXray+"/a.zip":
			w.Write(good)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldM, oldS := xrayMirrors, pinnedSHA256
	defer func() { xrayMirrors, pinnedSHA256 = oldM, oldS }()
	xrayMirrors = []string{srv.URL + "/junk" + latestPath, srv.URL + "/good" + latestPath}
	pinnedSHA256 = map[string]string{"a.zip": hex.EncodeToString(sum[:])}
	data, _, err := xrayArchive(context.Background(), srv.Client(), officialXray, "a.zip", "", noProgress)
	if err != nil || string(data) != string(good) {
		t.Fatalf("%q %v", data, err)
	}
	xrayMirrors = xrayMirrors[:1]
	if _, _, err := xrayArchive(context.Background(), srv.Client(), officialXray, "a.zip", "", noProgress); err == nil {
		t.Fatal("unverified content must be refused")
	}
	// installed version newer than the pinned one and GitHub unreachable:
	// refuse instead of trusting a mirror.
	if _, _, err := xrayArchive(context.Background(), srv.Client(), officialXray, "a.zip", "99.0.0", noProgress); err == nil {
		t.Fatal("must refuse")
	}
}

func TestInstallScriptPinsSameXray(t *testing.T) {
	b, err := os.ReadFile("../../scripts/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"XRAY_VERSION=" + PinnedXray,
		fmt.Sprintf("XSHA=%s", pinnedSHA256["Xray-linux-64.zip"]),
		fmt.Sprintf("XSHA=%s", pinnedSHA256["Xray-linux-arm64-v8a.zip"]),
	} {
		if !strings.Contains(s, want) {
			t.Errorf("install.sh lacks %s", want)
		}
	}
}
