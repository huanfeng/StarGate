package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Download sources. A custom base from the settings is tried first, then
// GitHub, then public mirrors. Mirrors are run by strangers: an Xray archive
// from any of them is only accepted when it matches a digest obtained from
// GitHub itself or pinned below.
var (
	officialXray = "https://github.com/XTLS/Xray-core/releases/latest/download"
	officialGeo  = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download"
	xrayAPI      = "https://api.github.com/repos/XTLS/Xray-core/releases/latest"
	xrayMirrors  = []string{"https://gh-proxy.com/" + officialXray, "https://ghproxy.net/" + officialXray}
	geoMirrors   = []string{"https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release",
		"https://gh-proxy.com/" + officialGeo, "https://ghproxy.net/" + officialGeo}
)

// PinnedXray is the tested release a fresh install gets. scripts/install.sh
// carries the same values (checked by a test); run the e2e tests before
// changing them.
var PinnedXray = "26.12.22"

var pinnedSHA256 = map[string]string{
	"Xray-linux-64.zip":          "70d9c5eaee8950b117c1a00ee118ae1e65d3bfd4217c7447a4b37b0cb9d7d34e",
	"Xray-linux-arm64-v8a.zip":   "8285bb6947cd549abdee391ec022860bdf1230a410b4fc57bd2ecbedbe9c4bd6",
	"Xray-windows-64.zip":        "911102b2e68f91e38c44a54081657c25c586a1f4119a809b68e24c2e382a369d",
	"Xray-windows-arm64-v8a.zip": "7617ed02a0cbe8c1257d042b3adc0ce480df148fbd60dce72259341e606811db",
}

const latestPath = "/releases/latest/download"

func sources(base, official string, mirrors []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range append([]string{strings.TrimRight(base, "/"), official}, mirrors...) {
		if s != "" && !seen[s] {
			seen[s], out = true, append(out, s)
		}
	}
	return out
}

// tagged turns ".../releases/latest/download" into the download prefix of one
// release. ok is false for a base without that layout.
func tagged(base, version string) (string, bool) {
	if !strings.Contains(base, latestPath) {
		return base, false
	}
	return strings.Replace(base, latestPath, "/releases/download/v"+version, 1), true
}

func host(u string) string {
	if p, err := url.Parse(u); err == nil && p.Host != "" {
		return p.Host
	}
	return u
}

// officialRelease returns the latest Xray version and the digest of asset as
// published by GitHub (API first, then the .dgst on github.com).
func officialRelease(ctx context.Context, cl *http.Client, asset string) (string, string, error) {
	b, apiErr := download(ctx, cl, xrayAPI, 4<<20)
	if apiErr == nil {
		var rel struct {
			Tag    string `json:"tag_name"`
			Assets []struct {
				Name   string `json:"name"`
				Digest string `json:"digest"`
			} `json:"assets"`
		}
		if apiErr = json.Unmarshal(b, &rel); apiErr == nil {
			for _, a := range rel.Assets {
				if d, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && a.Name == asset && len(d) == 64 {
					return strings.TrimPrefix(rel.Tag, "v"), strings.ToLower(d), nil
				}
			}
			apiErr = errors.New("API 未返回校验值")
		}
	}
	tag, err := LatestTag(ctx, cl, officialXray+"/"+asset)
	if err != nil || tag == "" {
		return "", "", fmt.Errorf("无法从 GitHub 获取版本: %w", errors.Join(apiErr, err))
	}
	ver := strings.TrimPrefix(tag, "v")
	base, _ := tagged(officialXray, ver)
	dgst, err := download(ctx, cl, base+"/"+asset+".dgst", 64<<10)
	if err != nil {
		return "", "", fmt.Errorf("无法从 GitHub 获取校验值: %w", errors.Join(apiErr, err))
	}
	want := sha256From(string(dgst))
	if want == "" {
		return "", "", errors.New("GitHub 的校验文件无法识别")
	}
	return ver, want, nil
}

// newer reports whether version a is newer than b ("26.12.22").
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		var n, k int
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			k, _ = strconv.Atoi(y[i])
		}
		if n != k {
			return n > k
		}
	}
	return false
}
