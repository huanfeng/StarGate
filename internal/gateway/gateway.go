// Package gateway manages StarGate-owned kernel networking state: the nftables
// table, policy routing and a few sysctls. It never touches other rules and
// does not depend on the proxy engine.
package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const TableName = "stargate"

var defaultBypass = []string{
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/3",
}

// defaultBypass6 are IPv6 destinations never intercepted (loopback, mapped,
// documentation, ULA, link-local, multicast). The LAN's global prefixes are
// added at runtime (Plan.Bypass6).
var defaultBypass6 = []string{
	"::/128", "::1/128", "::ffff:0:0/96", "100::/64", "2001:db8::/32", "fc00::/7", "fe80::/10", "ff00::/8",
}

// Plan is the desired kernel state.
type Plan struct {
	TProxyPort int
	Mark       int
	Table      int
	UDP        bool
	Bypass     []string // extra destination CIDRs never intercepted
	StateDir   string   // where original sysctl values are saved
	// DNSPort > 0 enables DNS hijack: port-53 traffic that reaches the
	// gateway (including queries addressed to the gateway itself) is sent to
	// Xray's DNS inbound on this port.
	DNSPort int
	// DirectSources are client IPs/CIDRs that are never intercepted.
	DirectSources []string
	// Whitelist: only ProxySources are intercepted; everyone else is
	// forwarded normally.
	Whitelist    bool
	ProxySources []string

	// IPv6 enables IPv6 transparent proxying (the *6 fields apply).
	IPv6           bool
	Bypass6        []string // extra IPv6 destinations never intercepted (incl. LAN prefixes)
	DirectSources6 []string
	ProxySources6  []string
	// Interface is the LAN interface; with IPv6 its accept_ra is set to 2 so
	// the host keeps its own SLAAC/default route while forwarding.
	Interface string
}

func setDef(b *strings.Builder, name, typ string, elems []string) {
	fmt.Fprintf(b, "\tset %s {\n\t\ttype %s\n\t\tflags interval\n\t\tauto-merge\n", name, typ)
	if len(elems) > 0 {
		fmt.Fprintf(b, "\t\telements = { %s }\n", strings.Join(elems, ", "))
	}
	b.WriteString("\t}\n")
}

// SplitFamilies separates IPv4 and IPv6 addresses/CIDRs.
func SplitFamilies(list []string) (v4, v6 []string) {
	for _, x := range list {
		if strings.Contains(x, ":") {
			v6 = append(v6, x)
		} else {
			v4 = append(v4, x)
		}
	}
	return
}

// NFTScript renders the atomic nft script for the plan.
func NFTScript(p Plan) string {
	var b strings.Builder
	b4, b6 := SplitFamilies(p.Bypass)
	fmt.Fprintf(&b, "add table inet %s\ndelete table inet %s\n", TableName, TableName)
	fmt.Fprintf(&b, "table inet %s {\n", TableName)
	setDef(&b, "bypass_v4", "ipv4_addr", append(append([]string{}, defaultBypass...), b4...))
	setDef(&b, "direct_src", "ipv4_addr", p.DirectSources)
	setDef(&b, "proxy_src", "ipv4_addr", p.ProxySources)
	fams := []string{"ip"}
	if p.IPv6 {
		fams = append(fams, "ip6")
		setDef(&b, "bypass_v6", "ipv6_addr", append(append(append([]string{}, defaultBypass6...), b6...), p.Bypass6...))
		setDef(&b, "direct_src6", "ipv6_addr", p.DirectSources6)
		setDef(&b, "proxy_src6", "ipv6_addr", p.ProxySources6)
	}
	sfx := map[string]string{"ip": "", "ip6": "6"}
	b.WriteString("\tchain prerouting {\n\t\ttype filter hook prerouting priority mangle; policy accept;\n")
	if !p.IPv6 {
		b.WriteString("\t\tmeta nfproto != ipv4 return\n")
	}
	for _, f := range fams {
		fmt.Fprintf(&b, "\t\t%s saddr @direct_src%s return\n", f, sfx[f])
	}
	if p.Whitelist {
		for _, f := range fams {
			fmt.Fprintf(&b, "\t\t%s saddr != @proxy_src%s return\n", f, sfx[f])
		}
	}
	nf := map[string]string{"ip": "ipv4", "ip6": "ipv6"}
	if p.DNSPort > 0 {
		for _, f := range fams {
			for _, pr := range []string{"udp", "tcp"} {
				fmt.Fprintf(&b, "\t\tmeta nfproto %s meta l4proto %s th dport 53 tproxy %s to :%d meta mark set %d accept\n", nf[f], pr, f, p.DNSPort, p.Mark)
			}
		}
	}
	b.WriteString("\t\tfib daddr type local return\n")
	b.WriteString("\t\tip daddr @bypass_v4 return\n")
	if p.IPv6 {
		b.WriteString("\t\tip6 daddr @bypass_v6 return\n")
	}
	protos := []string{"tcp"}
	if p.UDP {
		protos = append(protos, "udp")
	}
	for _, pr := range protos {
		fmt.Fprintf(&b, "\t\tmeta l4proto %s socket transparent 1 meta mark set %d accept\n", pr, p.Mark)
	}
	for _, f := range fams {
		for _, pr := range protos {
			fmt.Fprintf(&b, "\t\tmeta nfproto %s meta l4proto %s tproxy %s to :%d meta mark set %d accept\n", nf[f], pr, f, p.TProxyPort, p.Mark)
		}
	}
	b.WriteString("\t}\n")
	if p.IPv6 {
		// Forwarded IPv6 that bypasses the proxy leaves on the same LAN link:
		// do not tell clients to skip the gateway (ICMPv6 redirect).
		b.WriteString("\tchain output {\n\t\ttype filter hook output priority filter; policy accept;\n")
		b.WriteString("\t\ticmpv6 type nd-redirect drop\n\t}\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// Runner executes external commands; replaceable in tests.
type Runner func(stdin string, name string, args ...string) (string, error)

func ExecRunner(stdin string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

type Gateway struct {
	Run       Runner
	SysctlDir string // "/proc/sys" by default
}

func New() *Gateway { return &Gateway{Run: ExecRunner, SysctlDir: "/proc/sys"} }

// Check validates the script with `nft -c`.
func (g *Gateway) Check(p Plan) error {
	_, err := g.Run(NFTScript(p), "nft", "-c", "-f", "-")
	return err
}

// Apply loads nft rules atomically, then policy routing, then sysctls.
func (g *Gateway) Apply(p Plan) error {
	if err := g.saveAndSetSysctls(p.StateDir, sysctlsFor(p)); err != nil {
		return err
	}
	if err := g.setRouting(p); err != nil {
		return err
	}
	if _, err := g.Run(NFTScript(p), "nft", "-f", "-"); err != nil {
		return err
	}
	return nil
}

func (g *Gateway) setRouting(p Plan) error {
	g.delRules(p)
	mark, table := strconv.Itoa(p.Mark), strconv.Itoa(p.Table)
	if _, err := g.Run("", "ip", "rule", "add", "fwmark", mark, "lookup", table); err != nil {
		return err
	}
	if _, err := g.Run("", "ip", "route", "replace", "local", "0.0.0.0/0", "dev", "lo", "table", table); err != nil {
		return err
	}
	if !p.IPv6 {
		return nil
	}
	if _, err := g.Run("", "ip", "-6", "rule", "add", "fwmark", mark, "lookup", table); err != nil {
		return err
	}
	_, err := g.Run("", "ip", "-6", "route", "replace", "local", "::/0", "dev", "lo", "table", table)
	return err
}

// delRules removes StarGate's policy rules of both families (IPv6 too, so turning
// IPv6 off cleans up).
func (g *Gateway) delRules(p Plan) {
	for _, fam := range [][]string{{"ip"}, {"ip", "-6"}} {
		for i := 0; i < 8; i++ { // remove duplicates left by crashes
			args := append(append([]string{}, fam[1:]...), "rule", "del", "fwmark", strconv.Itoa(p.Mark), "lookup", strconv.Itoa(p.Table))
			if _, err := g.Run("", "ip", args...); err != nil {
				break
			}
		}
	}
	g.Run("", "ip", "-6", "route", "flush", "table", strconv.Itoa(p.Table))
}

// Clear removes only StarGate-owned resources and restores sysctls. Safe to call repeatedly.
func (g *Gateway) Clear(p Plan) error {
	var errs []string
	if out, err := g.Run("", "nft", "list", "table", "inet", TableName); err == nil || !strings.Contains(out, "No such file") {
		if err == nil {
			if _, err := g.Run("", "nft", "delete", "table", "inet", TableName); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	g.delRules(p)
	g.Run("", "ip", "route", "flush", "table", strconv.Itoa(p.Table))
	if err := g.restoreSysctls(p.StateDir); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// Active reports whether the StarGate nft table is loaded.
func (g *Gateway) Active() bool {
	_, err := g.Run("", "nft", "list", "table", "inet", TableName)
	return err == nil
}

type sysctl struct{ key, val string }

// sysctlsFor lists the sysctls StarGate needs, in order: forwarding on and ICMP
// redirects off (same-LAN forwarding). For IPv6, accept_ra=2 must be set on
// the LAN interface before forwarding, or the host drops its own RA-learned
// default route.
func sysctlsFor(p Plan) []sysctl {
	out := []sysctl{
		{"net/ipv4/ip_forward", "1"},
		{"net/ipv4/conf/all/send_redirects", "0"},
		{"net/ipv4/conf/default/send_redirects", "0"},
	}
	if p.IPv6 {
		if p.Interface != "" {
			out = append(out, sysctl{"net/ipv6/conf/" + p.Interface + "/accept_ra", "2"})
		}
		out = append(out, sysctl{"net/ipv6/conf/all/forwarding", "1"})
	}
	return out
}

func (g *Gateway) saveAndSetSysctls(stateDir string, want []sysctl) error {
	file := filepath.Join(stateDir, "sysctl-orig.json")
	orig := map[string]string{}
	if b, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(b, &orig) // keep the first-ever originals across re-applies
	}
	changed := false
	for _, sc := range want {
		k, v := sc.key, sc.val
		path := filepath.Join(g.SysctlDir, k)
		cur, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if _, ok := orig[k]; !ok {
			orig[k] = strings.TrimSpace(string(cur))
			changed = true
		}
		if strings.TrimSpace(string(cur)) != v {
			if err := os.WriteFile(path, []byte(v), 0o644); err != nil {
				return err
			}
		}
	}
	if changed {
		if err := os.MkdirAll(stateDir, 0o750); err != nil {
			return err
		}
		b, _ := json.Marshal(orig)
		return os.WriteFile(file, b, 0o600)
	}
	return nil
}

func (g *Gateway) restoreSysctls(stateDir string) error {
	file := filepath.Join(stateDir, "sysctl-orig.json")
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var orig map[string]string
	if err := json.Unmarshal(b, &orig); err != nil {
		return err
	}
	// Restore IPv6 forwarding before accept_ra (reverse of setting order).
	keys := make([]string, 0, len(orig))
	for k := range orig {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return strings.HasSuffix(keys[i], "/forwarding") })
	for _, k := range keys {
		// ip_forward is left on: other services on the host may depend on it.
		if k == "net/ipv4/ip_forward" {
			continue
		}
		_ = os.WriteFile(filepath.Join(g.SysctlDir, k), []byte(orig[k]), 0o644)
	}
	return os.Remove(file)
}
