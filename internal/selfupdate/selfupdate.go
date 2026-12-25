// Package selfupdate replaces the StarGate binary with a published release.
// Updates are always started by the user. The download may come from a
// mirror, but its digest only ever comes from GitHub.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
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
	"path"
	"runtime"
	"strings"
	"time"

	"stargate/internal/core"
	"stargate/internal/procattr"
)

const repo = "huanfeng/StarGate"

// Overridden by tests.
var (
	apiURL  = "https://api.github.com/repos/" + repo + "/releases/latest"
	webBase = "https://github.com/" + repo + "/releases"
	mirrors = []string{"", "https://gh-proxy.com/", "https://ghproxy.net/"}
)

const maxSize = 128 << 20

// Release is the latest published version.
type Release struct {
	Version string `json:"version"`
	Notes   string `json:"notes,omitempty"`
	URL     string `json:"url"`
	digests map[string]string
}

// AssetName is the release file for this system.
func AssetName(version string) (string, error) {
	switch {
	case runtime.GOOS == "windows" && runtime.GOARCH == "amd64":
		return "stargate-" + version + "-windows-x86_64.zip", nil
	case runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64"):
		return "stargate-" + version + "-linux-" + runtime.GOARCH + ".tar.gz", nil
	}
	return "", fmt.Errorf("没有适用于 %s/%s 的发布包", runtime.GOOS, runtime.GOARCH)
}

// Latest asks GitHub for the newest release (API, then SHA256SUMS on
// github.com when the API is unavailable or rate limited).
func Latest(ctx context.Context, cl *http.Client) (Release, error) {
	b, apiErr := core.Download(ctx, cl, apiURL, 4<<20, "", nil)
	if apiErr == nil {
		var r struct {
			Tag    string `json:"tag_name"`
			Body   string `json:"body"`
			Assets []struct {
				Name   string `json:"name"`
				Digest string `json:"digest"`
			} `json:"assets"`
		}
		if apiErr = json.Unmarshal(b, &r); apiErr == nil && r.Tag != "" {
			v := strings.TrimPrefix(r.Tag, "v")
			rel := Release{Version: v, Notes: r.Body, URL: webBase + "/tag/" + r.Tag, digests: map[string]string{}}
			for _, a := range r.Assets {
				if d, ok := strings.CutPrefix(a.Digest, "sha256:"); ok {
					rel.digests[a.Name] = strings.ToLower(d)
				}
			}
			return rel, nil
		}
	}
	tag, err := core.LatestTag(ctx, cl, webBase+"/latest/download/get.sh")
	if err != nil || tag == "" {
		return Release{}, fmt.Errorf("无法从 GitHub 获取版本信息: %w", errors.Join(apiErr, err))
	}
	sums, err := core.Download(ctx, cl, webBase+"/download/"+tag+"/SHA256SUMS", 64<<10, "", nil)
	if err != nil {
		return Release{}, fmt.Errorf("无法从 GitHub 获取校验值: %w", errors.Join(apiErr, err))
	}
	rel := Release{Version: strings.TrimPrefix(tag, "v"), URL: webBase + "/tag/" + tag, digests: map[string]string{}}
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			rel.digests[f[1]] = strings.ToLower(f[0])
		}
	}
	return rel, nil
}

// HasUpdate reports whether rel is newer than the running version
// ("0.2.3-dev+abc" counts as 0.2.3).
func HasUpdate(rel Release, current string) bool {
	current, _, _ = strings.Cut(current, "-")
	return core.Newer(rel.Version, current)
}

// Fetch downloads and verifies the release and returns the new binary.
func Fetch(ctx context.Context, cl *http.Client, rel Release, pr core.Progress) ([]byte, error) {
	name, err := AssetName(rel.Version)
	if err != nil {
		return nil, err
	}
	want := rel.digests[name]
	if len(want) != 64 {
		return nil, fmt.Errorf("发布信息中没有 %s 的校验值", name)
	}
	var errs []error
	for _, prefix := range mirrors {
		u := prefix + webBase + "/download/v" + rel.Version + "/" + name
		data, err := core.Download(ctx, cl, u, maxSize, "下载 StarGate "+rel.Version, pr)
		if err == nil {
			if h := sha256.Sum256(data); hex.EncodeToString(h[:]) != want {
				err = errors.New("sha256 校验失败")
			}
		}
		if err == nil {
			return extract(name, data)
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("下载失败: %w", errors.Join(errs...))
}

func extract(name string, data []byte) ([]byte, error) {
	read := func(r io.Reader) ([]byte, error) { return io.ReadAll(io.LimitReader(r, maxSize)) }
	if strings.HasSuffix(name, ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if f.Name == "stargate.exe" {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return read(rc)
			}
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if path.Base(h.Name) == "stargate" && path.Base(path.Dir(h.Name)) == "bin" {
				return read(tr)
			}
		}
	}
	return nil, errors.New("压缩包中没有 stargate 程序")
}

// Install replaces exe with bin once bin proves it runs and reports version.
// The previous program is kept as exe.old (a running .exe can be renamed but
// not overwritten on Windows).
func Install(exe string, bin []byte, version string) error {
	next := exe + ".new"
	if runtime.GOOS == "windows" {
		next = exe + ".new.exe"
	}
	if err := os.WriteFile(next, bin, 0o755); err != nil {
		return fmt.Errorf("无法写入新版本(目录是否可写?): %w", err)
	}
	defer os.Remove(next)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, next, "version")
	procattr.Set(cmd)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("新版本无法运行: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != version {
		return fmt.Errorf("新版本自报版本为 %q,与 %s 不符", got, version)
	}
	_ = os.Remove(exe + ".old")
	if err := os.Rename(exe, exe+".old"); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		_ = os.Rename(exe+".old", exe)
		return err
	}
	return nil
}

// Rollback puts exe.old back.
func Rollback(exe string) error {
	_ = os.Remove(exe)
	return os.Rename(exe+".old", exe)
}
