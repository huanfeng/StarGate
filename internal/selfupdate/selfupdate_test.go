package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func script(version string) []byte { return []byte("#!/bin/sh\necho " + version + "\n") }

func archive(name string, bin []byte) []byte {
	var buf bytes.Buffer
	if strings.HasSuffix(name, ".zip") {
		zw := zip.NewWriter(&buf)
		f, _ := zw.Create("stargate.exe")
		f.Write(bin)
		zw.Close()
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "stargate-x/bin/stargate", Mode: 0o755, Size: int64(len(bin))})
	tw.Write(bin)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestLatestAndFetch(t *testing.T) {
	name, err := AssetName("9.0.0")
	if err != nil {
		t.Skip(err)
	}
	pkg := archive(name, script("9.0.0"))
	sum := sha256.Sum256(pkg)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api":
			fmt.Fprintf(w, `{"tag_name":"v9.0.0","body":"notes","assets":[{"name":%q,"digest":"sha256:%s"}]}`, name, hex.EncodeToString(sum[:]))
		case strings.HasPrefix(r.URL.Path, "/bad/"):
			w.Write([]byte("<html>not it</html>"))
		case r.URL.Path == "/r/download/v9.0.0/"+name:
			w.Write(pkg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oa, ow, om := apiURL, webBase, mirrors
	defer func() { apiURL, webBase, mirrors = oa, ow, om }()
	apiURL, webBase = srv.URL+"/api", srv.URL+"/r"
	mirrors = []string{srv.URL + "/bad/", ""} // the tampering mirror is skipped

	rel, err := Latest(context.Background(), srv.Client())
	if err != nil || rel.Version != "9.0.0" || rel.Notes != "notes" {
		t.Fatalf("%+v %v", rel, err)
	}
	if !HasUpdate(rel, "0.2.3-dev+abc") || HasUpdate(rel, "9.0.0") {
		t.Fatal("HasUpdate")
	}
	bin, err := Fetch(context.Background(), srv.Client(), rel, nil)
	if err != nil || !bytes.Equal(bin, script("9.0.0")) {
		t.Fatalf("%q %v", bin, err)
	}
	mirrors = mirrors[:1]
	if _, err := Fetch(context.Background(), srv.Client(), rel, nil); err == nil {
		t.Fatal("unverified download accepted")
	}
}

func TestInstallAndApplyStaged(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses shell scripts")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "stargate")
	os.WriteFile(exe, script("1.0.0"), 0o755)
	read := func() string { b, _ := os.ReadFile(exe); return string(b) }
	if err := Install(exe, script("2.0.1"), "2.0.0"); err == nil {
		t.Fatal("version mismatch accepted")
	}
	if read() != string(script("1.0.0")) {
		t.Fatal("rejected update changed the program")
	}

	oc, os0 := systemctl, settle
	defer func() { systemctl, settle = oc, os0 }()
	settle = 0
	state := "failed"
	systemctl = func(args ...string) (string, error) {
		switch args[0] {
		case "is-active":
			return state, nil
		case "show":
			return "42", nil
		}
		return "", nil
	}
	stage := func() {
		os.MkdirAll(Dir(dir), 0o700)
		os.WriteFile(filepath.Join(Dir(dir), stagedName), script("2.0.0"), 0o755)
		os.WriteFile(filepath.Join(Dir(dir), versionName), []byte("2.0.0"), 0o600)
	}
	stage()
	if err := ApplyStaged(dir, exe); err == nil || read() != string(script("1.0.0")) {
		t.Fatalf("must roll back: %v", err)
	}
	if r := LastResult(dir); r == nil || r.OK || r.Error == "" {
		t.Fatalf("%+v", r)
	}
	state = "active"
	stage()
	if err := ApplyStaged(dir, exe); err != nil || read() != string(script("2.0.0")) {
		t.Fatal(err)
	}
	if r := LastResult(dir); r == nil || !r.OK {
		t.Fatalf("%+v", r)
	}
}

func TestDetect(t *testing.T) {
	if m, why := Detect(`/home/u/scoop/apps/stargate/current/stargate.exe`, true); m != Unsupported || !strings.Contains(why, "scoop") {
		t.Fatal(m, why)
	}
}
