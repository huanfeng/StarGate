// Package core inspects and updates the Xray binary and geodata files.
// Downloads are verified (sha256 where the publisher provides it) and
// installed atomically, so a failed update never leaves a broken install.
package core

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"stargate/internal/procattr"
)

type File struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
}

type Status struct {
	XrayPath    string `json:"xray_path"`
	XrayVersion string `json:"xray_version"`
	Managed     bool   `json:"managed"` // installed under StarGate's versioned layout (updatable)
	Geo         []File `json:"geo"`
}

var GeoFiles = []string{"geoip.dat", "geosite.dat"}

// Version runs `xray version` and returns e.g. "26.11.9".
func Version(bin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "version")
	procattr.Set(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		return "", errors.New("无法识别 Xray 版本")
	}
	return f[1], nil
}

func GetStatus(bin, assetDir string) Status {
	st := Status{XrayPath: bin}
	st.XrayVersion, _ = Version(bin)
	_, st.Managed = managedRoot(bin)
	for _, f := range GeoFiles {
		fi, err := os.Stat(filepath.Join(assetDir, f))
		if err != nil {
			st.Geo = append(st.Geo, File{Name: f, Missing: true})
			continue
		}
		st.Geo = append(st.Geo, File{Name: f, Size: fi.Size(), Modified: fi.ModTime().Format(time.RFC3339)})
	}
	return st
}

// Progress reports download progress (total is -1 when unknown).
type Progress func(stage string, n, total int64)

func noProgress(string, int64, int64) {}

var stallTimeout = 20 * time.Second

func download(ctx context.Context, cl *http.Client, url string, max int64) ([]byte, error) {
	return downloadP(ctx, cl, url, max, "", noProgress)
}

func downloadP(ctx context.Context, cl *http.Client, url string, max int64, stage string, pr Progress) ([]byte, error) {
	// A dead source must not eat the whole job: give up when nothing arrives.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stall := time.AfterFunc(stallTimeout, cancel)
	defer stall.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "stargate")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("下载 %s: HTTP %d", filepath.Base(url), resp.StatusCode)
	}
	if resp.ContentLength > max {
		return nil, fmt.Errorf("%s 过大", filepath.Base(url))
	}
	var buf bytes.Buffer
	chunk := make([]byte, 64<<10)
	last := time.Time{}
	for {
		n, err := resp.Body.Read(chunk)
		if n > 0 {
			stall.Reset(stallTimeout)
		}
		buf.Write(chunk[:n])
		if int64(buf.Len()) > max {
			return nil, fmt.Errorf("%s 过大", filepath.Base(url))
		}
		if time.Since(last) > 200*time.Millisecond {
			pr(stage, int64(buf.Len()), resp.ContentLength)
			last = time.Now()
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	pr(stage, int64(buf.Len()), int64(buf.Len()))
	return buf.Bytes(), nil
}

// sha256From extracts the first 64-hex digest from a checksum file
// ("<hex>  file" or Xray's .dgst "SHA2-256= <hex>").
func sha256From(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(strings.ToUpper(line), "SHA") && !strings.Contains(strings.ToUpper(line), "SHA2-256") && !strings.Contains(line, "  ") {
			continue // other algorithms in .dgst
		}
		for _, f := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '=' || r == '\t' }) {
			if len(f) == 64 {
				if _, err := hex.DecodeString(f); err == nil {
					return strings.ToLower(f)
				}
			}
		}
	}
	return ""
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".stargate-new"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Meta records where an installed geodata file came from.
type Meta struct {
	Version string `json:"version,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Source  string `json:"source,omitempty"`
	Updated string `json:"updated,omitempty"`
}

const metaFile = ".stargate-meta.json"

func readMeta(dir string) map[string]Meta {
	m := map[string]Meta{}
	if b, err := os.ReadFile(filepath.Join(dir, metaFile)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func writeMeta(dir, name string, v Meta) {
	m := readMeta(dir)
	m[name] = v
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = writeAtomic(filepath.Join(dir, metaFile), b, 0o644)
}

var tagRe = regexp.MustCompile(`/releases/download/([^/]+)/`)

// LatestTag resolves a GitHub ".../releases/latest/download/<asset>" URL to
// its release tag by reading the redirect (no API rate limits). Returns ""
// when the URL is not a GitHub latest-download link or does not redirect.
func LatestTag(ctx context.Context, cl *http.Client, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	c := *cl
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "stargate")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if m := tagRe.FindStringSubmatch(resp.Header.Get("Location")); m != nil {
		return m[1], nil
	}
	return "", nil
}

// GeoRemote is the result of checking a geodata file for updates.
type GeoRemote struct {
	Version string `json:"version,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Update  bool   `json:"update"`
	Note    string `json:"note,omitempty"`
}

// CheckGeo compares the local file with the checksum/tag of the first source
// that answers.
func CheckGeo(ctx context.Context, cl *http.Client, base, assetDir, name string) (GeoRemote, error) {
	local := Geo(assetDir, name)
	var errs []error
	for _, src := range sources(base, officialGeo, geoMirrors) {
		var r GeoRemote
		tag, _ := LatestTag(ctx, cl, src+"/"+name)
		r.Version = tag
		sum, err := download(ctx, cl, src+"/"+name+".sha256sum", 4096)
		if err == nil {
			r.SHA256 = sha256From(string(sum))
		}
		switch {
		case r.SHA256 != "":
			r.Update = r.SHA256 != local.SHA256
		case tag != "":
			r.Update = tag != local.Version
			r.Note = "源未提供校验文件,按版本号比较"
		default:
			if err == nil {
				err = errors.New("返回的不是校验文件")
			}
			errs = append(errs, fmt.Errorf("%s: %w", host(src), err))
			continue
		}
		if local.Missing {
			r.Update = true
		}
		return r, nil
	}
	return GeoRemote{}, fmt.Errorf("无法获取远程信息: %w", errors.Join(errs...))
}

// fetchGeo downloads one geodata file from a single source and checks it.
func fetchGeo(ctx context.Context, cl *http.Client, src, name string, pr Progress) (data []byte, sum string, notes []string, err error) {
	data, err = downloadP(ctx, cl, src+"/"+name, 256<<20, "下载 "+name+"("+host(src)+")", pr)
	if err != nil {
		return nil, "", nil, err
	}
	pr("校验", 0, -1)
	h := sha256.Sum256(data)
	sum = hex.EncodeToString(h[:])
	if b, err := download(ctx, cl, src+"/"+name+".sha256sum", 4096); err == nil {
		if want := sha256From(string(b)); want == "" || want != sum {
			return nil, "", nil, errors.New("sha256 校验失败")
		}
		notes = append(notes, "sha256 校验通过")
	} else {
		notes = append(notes, "源未提供校验文件")
	}
	cats, err := checkGeo(name, data)
	if err != nil {
		return nil, "", nil, fmt.Errorf("内容检查未通过: %w", err)
	}
	return data, sum, append(notes, fmt.Sprintf("包含 %d 个分类", len(cats)), "来源 "+host(src)), nil
}

// UpdateGeoFile downloads one geodata file, verifies its sha256 (when the
// mirror provides one) and its content (required categories), then calls
// verify with a staging asset dir containing the new file plus the other
// current files (e.g. to run "xray -test" with the live configuration).
// Only after all checks pass is the file atomically installed.
func UpdateGeoFile(ctx context.Context, cl *http.Client, base, assetDir, name string, verify func(stagedDir string) error, pr Progress) ([]string, error) {
	if pr == nil {
		pr = noProgress
	}
	var (
		data      []byte
		got, from string
		tag       string
		notes     []string
		errs      []error
	)
	for _, src := range sources(base, officialGeo, geoMirrors) {
		d, sum, n, err := fetchGeo(ctx, cl, src, name, pr)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", host(src), err))
			if ctx.Err() != nil {
				break
			}
			continue
		}
		data, got, notes, from = d, sum, n, src
		tag, _ = LatestTag(ctx, cl, src+"/"+name)
		break
	}
	if data == nil {
		return nil, fmt.Errorf("%s 下载失败: %w", name, errors.Join(errs...))
	}
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		return nil, err
	}
	if verify != nil {
		pr("用当前配置验证", 0, -1)
		staging, err := os.MkdirTemp(assetDir, ".staging-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(staging)
		if err := os.WriteFile(filepath.Join(staging, name), data, 0o644); err != nil {
			return nil, err
		}
		for _, f := range GeoFiles {
			if f != name {
				if abs, err := filepath.Abs(filepath.Join(assetDir, f)); err == nil {
					if os.Symlink(abs, filepath.Join(staging, f)) != nil {
						// Windows: symlinks need privileges; copy instead
						if b, err := os.ReadFile(abs); err == nil {
							_ = os.WriteFile(filepath.Join(staging, f), b, 0o644)
						}
					}
				}
			}
		}
		if err := verify(staging); err != nil {
			return nil, fmt.Errorf("新的 %s 无法用于当前配置: %w", name, err)
		}
		notes = append(notes, "当前配置验证通过")
	}
	pr("安装", 0, -1)
	if err := writeAtomic(filepath.Join(assetDir, name), data, 0o644); err != nil {
		return nil, err
	}
	writeMeta(assetDir, name, Meta{Version: tag, SHA256: got, Source: from, Updated: time.Now().Format(time.RFC3339)})
	return notes, nil
}

// UpdateGeo updates all geodata files (each verified before installing).
func UpdateGeo(ctx context.Context, cl *http.Client, base, assetDir string) ([]string, error) {
	var notes []string
	for _, f := range GeoFiles {
		n, err := UpdateGeoFile(ctx, cl, base, assetDir, f, nil, nil)
		if err != nil {
			return notes, err
		}
		notes = append(notes, f+": "+strings.Join(n, ", "))
	}
	return notes, nil
}

// XrayAsset is the release asset name for this machine.
func XrayAsset() (string, error) {
	osName := runtime.GOOS
	if osName != "linux" && osName != "windows" {
		return "", fmt.Errorf("不支持的系统 %s", osName)
	}
	switch runtime.GOARCH {
	case "amd64":
		return "Xray-" + osName + "-64.zip", nil
	case "arm64":
		return "Xray-" + osName + "-arm64-v8a.zip", nil
	}
	return "", fmt.Errorf("不支持的架构 %s", runtime.GOARCH)
}

// UpdateXray downloads the latest release, verifies its .dgst sha256,
// installs it as <root>/<version>/xray and atomically repoints "current".
// It returns the new version (or the current one when already up to date).
func UpdateXray(ctx context.Context, cl *http.Client, base, bin string) (string, error) {
	return UpdateXrayP(ctx, cl, base, bin, nil, nil)
}

// XrayRemote is the latest release found on the mirror.
type XrayRemote struct {
	Version string `json:"version,omitempty"`
	Update  bool   `json:"update"`
	Note    string `json:"note,omitempty"`
}

// CheckXray reports the latest release. A fresh install reports PinnedXray,
// which is what UpdateXray would install.
func CheckXray(ctx context.Context, cl *http.Client, base, bin string) (XrayRemote, error) {
	asset, err := XrayAsset()
	if err != nil {
		return XrayRemote{}, err
	}
	cur, curErr := Version(bin)
	if curErr != nil {
		return XrayRemote{Version: PinnedXray, Update: true}, nil
	}
	if v, _, err := officialRelease(ctx, cl, asset); err == nil {
		return XrayRemote{Version: v, Update: v != cur}, nil
	}
	var errs []error
	for _, src := range sources(base, officialXray, xrayMirrors) {
		tag, err := LatestTag(ctx, cl, src+"/"+asset)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", host(src), err))
			continue
		}
		if tag != "" {
			v := strings.TrimPrefix(tag, "v")
			return XrayRemote{Version: v, Update: v != cur}, nil
		}
	}
	if len(errs) > 0 {
		return XrayRemote{}, fmt.Errorf("无法获取最新版本: %w", errors.Join(errs...))
	}
	return XrayRemote{Update: true, Note: "源不提供版本号,更新时会下载后比较"}, nil
}

// xrayArchive picks what to install and returns the verified zip. A nil zip
// with a version means that version is already installed.
func xrayArchive(ctx context.Context, cl *http.Client, base, asset, cur string, pr Progress) ([]byte, string, error) {
	base = strings.TrimRight(base, "/")
	custom := base != "" && base != officialXray
	// A custom base that is not a release layout can only serve "its latest",
	// with its own checksum: setting it is the user's decision to trust it.
	trustBase := func() ([]byte, string, error) {
		data, err := downloadP(ctx, cl, base+"/"+asset, 128<<20, "下载 "+asset+"("+host(base)+")", pr)
		if err != nil {
			return nil, "", err
		}
		dgst, err := download(ctx, cl, base+"/"+asset+".dgst", 64<<10)
		if err != nil {
			return nil, "", fmt.Errorf("无法获取校验文件: %w", err)
		}
		h := sha256.Sum256(data)
		if want := sha256From(string(dgst)); want == "" || want != hex.EncodeToString(h[:]) {
			return nil, "", errors.New("Xray 压缩包 sha256 校验失败")
		}
		return data, "", nil
	}
	var version, want string
	if cur == "" {
		if custom && !strings.Contains(base, latestPath) {
			return trustBase()
		}
		version, want = PinnedXray, pinnedSHA256[asset]
	} else {
		v, d, err := officialRelease(ctx, cl, asset)
		switch {
		case err == nil && v == cur:
			return nil, cur, nil
		case err == nil:
			version, want = v, d
		case custom:
			return trustBase()
		case newer(PinnedXray, cur):
			version, want = PinnedXray, pinnedSHA256[asset]
		default:
			return nil, "", fmt.Errorf("%w。为安全起见不使用加速站提供的校验值;可在下载地址中填写你信任的镜像后重试", err)
		}
	}
	var errs []error
	for _, src := range sources(base, officialXray, xrayMirrors) {
		u, _ := tagged(src, version)
		data, err := downloadP(ctx, cl, u+"/"+asset, 128<<20, "下载 Xray "+version+"("+host(src)+")", pr)
		if err == nil {
			if h := sha256.Sum256(data); hex.EncodeToString(h[:]) != want {
				err = errors.New("sha256 校验失败")
			}
		}
		if err == nil {
			return data, "", nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", host(src), err))
		if ctx.Err() != nil {
			break
		}
	}
	return nil, "", fmt.Errorf("Xray %s 下载失败: %w", version, errors.Join(errs...))
}

// UpdateXrayP is UpdateXray with progress reporting and a verify hook that
// receives the new binary before it is activated (e.g. to "-test" the
// live configuration with it).
func UpdateXrayP(ctx context.Context, cl *http.Client, base, bin string, verify func(newBin string) error, pr Progress) (string, error) {
	if pr == nil {
		pr = noProgress
	}
	root, ok := managedRoot(bin)
	if !ok {
		return "", errors.New(unmanagedMsg)
	}
	asset, err := XrayAsset()
	if err != nil {
		return "", err
	}
	cur, _ := Version(bin)
	zipData, same, err := xrayArchive(ctx, cl, base, asset, cur, pr)
	if err != nil {
		return "", err
	}
	if zipData == nil {
		return same, nil
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return "", err
	}
	var exe []byte
	for _, f := range zr.File {
		if f.Name == exeName {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			exe, err = io.ReadAll(io.LimitReader(rc, 256<<20))
			rc.Close()
			if err != nil {
				return "", err
			}
		}
	}
	if len(exe) == 0 {
		return "", errors.New("压缩包中没有 " + exeName)
	}
	staging := filepath.Join(root, ".staging")
	os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	newBin := filepath.Join(staging, exeName)
	if err := os.WriteFile(newBin, exe, 0o755); err != nil {
		return "", err
	}
	ver, err := Version(newBin)
	if err != nil {
		return "", fmt.Errorf("新版本无法运行: %w", err)
	}
	extractMissingGeo(zr, root) // fresh installs get the bundled geodata
	if cur, _ := Version(bin); cur == ver {
		return ver, nil
	}
	if verify != nil {
		pr("用当前配置验证", 0, -1)
		if err := verify(newBin); err != nil {
			return "", fmt.Errorf("新版本 %s 无法加载当前配置: %w", ver, err)
		}
	}
	pr("安装", 0, -1)
	if err := activate(root, bin, staging, ver); err != nil {
		return "", err
	}
	return ver, nil
}

// extractMissingGeo writes geoip.dat/geosite.dat (and wintun.dll on Windows) from the release zip into
// dir when they do not exist yet.
func extractMissingGeo(zr *zip.Reader, dir string) {
	for _, f := range zr.File {
		if f.Name != "geoip.dat" && f.Name != "geosite.dat" && !(f.Name == "wintun.dll" && runtime.GOOS == "windows") {
			continue
		}
		dst := filepath.Join(dir, f.Name)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(rc, 256<<20))
		rc.Close()
		if err == nil {
			_ = writeAtomic(dst, data, 0o644)
		}
	}
}

// Download fetches url (at most max bytes) with progress and stall protection.
func Download(ctx context.Context, cl *http.Client, url string, max int64, stage string, pr Progress) ([]byte, error) {
	if pr == nil {
		pr = noProgress
	}
	return downloadP(ctx, cl, url, max, stage, pr)
}

// Newer reports whether version a is newer than b ("0.2.10" > "0.2.9").
func Newer(a, b string) bool { return newer(a, b) }
