package gateway

import (
	"net"
	"os"
	"strings"
)

// DefaultInterface returns the interface of the IPv4 default route
// (from /proc/net/route), or "".
func DefaultInterface() string {
	b, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) > 2 && f[1] == "00000000" && f[2] != "00000000" {
			return f[0]
		}
	}
	return ""
}

// GlobalIPv6 returns the global unicast IPv6 networks (address + prefix) of
// an interface, excluding ULA (fc00::/7) which is bypassed anyway.
func GlobalIPv6(iface string) []*net.IPNet {
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return nil
	}
	addrs, _ := ifi.Addrs()
	var out []*net.IPNet
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() != nil || !n.IP.IsGlobalUnicast() || n.IP[0]&0xfe == 0xfc {
			continue
		}
		out = append(out, n)
	}
	return out
}

// LANPrefixes6 returns the IPv6 prefixes of the interface as CIDRs (the LAN
// itself must not be intercepted). Prefixes longer than /64 are widened to
// /64 (SLAAC networks).
func LANPrefixes6(iface string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range GlobalIPv6(iface) {
		ones, _ := n.Mask.Size()
		if ones > 64 || ones == 0 {
			ones = 64
		}
		p := &net.IPNet{IP: n.IP.Mask(net.CIDRMask(ones, 128)), Mask: net.CIDRMask(ones, 128)}
		if s := p.String(); !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
