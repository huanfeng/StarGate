package core

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain keeps every test offline: no test may reach GitHub or a mirror.
func TestMain(m *testing.M) {
	dead := "http://127.0.0.1:1"
	officialXray, officialGeo, xrayAPI = dead+latestPath, dead+latestPath, dead+"/api"
	xrayMirrors, geoMirrors = nil, nil
	os.Exit(m.Run())
}

func TestSha256From(t *testing.T) {
	h := strings.Repeat("ab", 32)
	cases := map[string]string{
		h + "  geoip.dat\n":                            h,
		"MD5= 0123\nSHA1= 1234\nSHA2-256= " + h + "\n": h,
		"garbage": "",
	}
	for in, want := range cases {
		if got := sha256From(in); got != want {
			t.Fatalf("%q -> %q", in, got)
		}
	}
}

// mkGeo encodes a geoip/geosite-like protobuf list: code -> n entries.
func mkGeo(cats map[string]int) []byte {
	var out []byte
	field := func(b []byte, f int, v []byte) []byte {
		b = binary.AppendUvarint(b, uint64(f<<3|2))
		b = binary.AppendUvarint(b, uint64(len(v)))
		return append(b, v...)
	}
	for code, n := range cats {
		var e []byte
		e = field(e, 1, []byte(strings.ToUpper(code)))
		for i := 0; i < n; i++ {
			e = field(e, 2, []byte{0x08, 0x02, 0x12, 0x03, 'a', '.', 'b'})
		}
		e = append(e, 0x18, 0x01) // a varint field to be skipped
		out = field(out, 1, e)
	}
	return out
}

func TestParseGeo(t *testing.T) {
	cats, err := ParseGeo(mkGeo(map[string]int{"cn": 3, "gfw": 2}))
	if err != nil || cats["cn"] != 3 || cats["gfw"] != 2 {
		t.Fatalf("%v %v", cats, err)
	}
	if _, err := ParseGeo([]byte("garbage-garbage")); err == nil {
		t.Fatal("garbage must fail")
	}
	if _, err := checkGeo("geosite.dat", mkGeo(map[string]int{"cn": 1})); err == nil {
		t.Fatal("missing gfw/private must fail")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "geosite.dat"), mkGeo(map[string]int{"cn": 3, "gfw": 2, "private": 1}), 0o644)
	d := Geo(dir, "geosite.dat")
	if d.Err != "" || d.Categories != 3 || len(d.Key) != 3 || d.SHA256 == "" {
		t.Fatalf("%+v", d)
	}
}

func TestLatestTag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/XTLS/Xray-core/releases/download/v26.12.1/Xray-linux-64.zip", http.StatusFound)
	}))
	defer srv.Close()
	tag, err := LatestTag(context.Background(), srv.Client(), srv.URL+"/x")
	if err != nil || tag != "v26.12.1" {
		t.Fatalf("%q %v", tag, err)
	}
}

func TestUpdateGeo(t *testing.T) {
	data := mkGeo(map[string]int{"cn": 3, "gfw": 2, "private": 1})
	sum := sha256.Sum256(data)
	bad := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, ".sha256sum"):
			if bad {
				fmt.Fprintf(w, "%s  x\n", strings.Repeat("00", 32))
				return
			}
			fmt.Fprintf(w, "%s  x\n", hex.EncodeToString(sum[:]))
		default:
			w.Write(data)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	if _, err := UpdateGeo(context.Background(), srv.Client(), srv.URL, dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "geosite.dat")); !bytes.Equal(b, data) {
		t.Fatal("geosite not installed")
	}
	if m := readMeta(dir)["geosite.dat"]; m.SHA256 == "" {
		t.Fatal("meta not written")
	}
	// a verify hook rejecting the staged file must keep the old one
	os.WriteFile(filepath.Join(dir, "geoip.dat"), []byte("old"), 0o644)
	_, err := UpdateGeoFile(context.Background(), srv.Client(), srv.URL, dir, "geoip.dat", func(staged string) error {
		if _, err := os.Stat(filepath.Join(staged, "geosite.dat")); err != nil {
			t.Error("other file missing in staging dir")
		}
		return fmt.Errorf("rejected")
	}, nil)
	if err == nil {
		t.Fatal("verify failure must fail")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "geoip.dat")); string(b) != "old" {
		t.Fatal("rejected update must not replace the file")
	}
	bad = true
	os.WriteFile(filepath.Join(dir, "geoip.dat"), []byte("old"), 0o644)
	if _, err := UpdateGeo(context.Background(), srv.Client(), srv.URL, dir); err == nil {
		t.Fatal("checksum mismatch must fail")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "geoip.dat")); string(b) != "old" {
		t.Fatal("failed update must not replace files")
	}
}

// TestUpdateXray uses a fake "xray" shell script inside the zip.
func TestUpdateXray(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	asset, err := XrayAsset()
	if err != nil {
		t.Skip(err)
	}
	mk := func(ver string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		f, _ := zw.Create("xray")
		fmt.Fprintf(f, "#!/bin/sh\necho \"Xray %s (fake)\"\n", ver)
		zw.Close()
		return buf.Bytes()
	}
	z := mk("99.1.0")
	sum := sha256.Sum256(z)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + asset:
			w.Write(z)
		case "/" + asset + ".dgst":
			fmt.Fprintf(w, "MD5= 00\nSHA2-256= %s\n", hex.EncodeToString(sum[:]))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "1.0.0"), 0o755)
	os.WriteFile(filepath.Join(root, "1.0.0", "xray"), []byte("#!/bin/sh\necho 'Xray 1.0.0 (old)'\n"), 0o755)
	os.Symlink("1.0.0", filepath.Join(root, "current"))
	bin := filepath.Join(root, "current", "xray")
	ver, err := UpdateXray(context.Background(), srv.Client(), srv.URL, bin)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := Version(bin); ver != "99.1.0" || v != "99.1.0" {
		t.Fatalf("ver=%s current=%s", ver, v)
	}
	if _, err := UpdateXray(context.Background(), srv.Client(), srv.URL, "/usr/bin/xray"); err == nil {
		t.Fatal("unmanaged path must be refused")
	}
}
