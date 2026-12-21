// Package sub fetches and parses subscriptions.
package sub

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"stargate/internal/node"
)

// Parse turns a subscription body (plain or base64 list of share links) into nodes.
// Unsupported entries are reported in skipped and do not fail the whole parse.
func Parse(body []byte) (nodes []*node.Node, skipped []string) {
	text := strings.TrimSpace(string(body))
	if !strings.Contains(text, "://") {
		if dec, err := node.DecodeBase64(text); err == nil {
			text = string(dec)
		}
	}
	seen := map[string]bool{}
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n, err := node.ParseLink(line)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%v", err))
			continue
		}
		if seen[n.ID] {
			continue
		}
		seen[n.ID] = true
		nodes = append(nodes, n)
	}
	return
}

// DefaultUserAgent makes most providers return a plain/base64 link list.
const DefaultUserAgent = "v2rayN/7.10.0"

// Info is the traffic/expiry data from the Subscription-Userinfo header.
type Info struct {
	Upload, Download, Total, Expire int64
}

// ParseUserinfo parses "upload=1; download=2; total=3; expire=4".
func ParseUserinfo(h string) (Info, bool) {
	var in Info
	found := false
	for _, part := range strings.Split(h, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			in.Upload, found = int64(n), true
		case "download":
			in.Download, found = int64(n), true
		case "total":
			in.Total, found = int64(n), true
		case "expire":
			in.Expire, found = int64(n), true
		}
	}
	return in, found
}

// Fetch downloads a subscription. client may be nil (direct, ignoring proxy env).
func Fetch(ctx context.Context, url, userAgent string, client *http.Client) ([]byte, error) {
	body, _, err := FetchInfo(ctx, url, userAgent, client)
	return body, err
}

// FetchInfo is Fetch plus the parsed Subscription-Userinfo header (if any).
func FetchInfo(ctx context.Context, url, userAgent string, client *http.Client) ([]byte, *Info, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("获取订阅失败: %w", redact(err, url))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, nil, fmt.Errorf("获取订阅失败: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("获取订阅失败: %w", redact(err, url))
	}
	var info *Info
	if in, ok := ParseUserinfo(resp.Header.Get("Subscription-Userinfo")); ok {
		info = &in
	}
	return body, info, nil
}

// Filter drops nodes whose name matches the exclude regular expression.
func Filter(nodes []*node.Node, exclude string) ([]*node.Node, int, error) {
	if strings.TrimSpace(exclude) == "" {
		return nodes, 0, nil
	}
	re, err := regexp.Compile(exclude)
	if err != nil {
		return nil, 0, fmt.Errorf("过滤表达式无效: %w", err)
	}
	out := nodes[:0:0]
	dropped := 0
	for _, n := range nodes {
		if re.MatchString(n.Name) {
			dropped++
			continue
		}
		out = append(out, n)
	}
	return out, dropped, nil
}

// redact removes the subscription URL (it may contain a token) from error text.
func redact(err error, url string) error {
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), url, "<url>"))
}
