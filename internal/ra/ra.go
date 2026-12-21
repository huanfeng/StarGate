// Package ra announces this host as an IPv6 default router on one LAN
// interface: Router Advertisements (RFC 4861) with "high" router preference
// (RFC 4191) and no prefix information, so clients keep the addresses the
// main router hands out but send their IPv6 traffic through StarGate. Stopping
// sends a final advertisement with lifetime 0 so clients drop the route.
package ra

import (
	"encoding/binary"
	"net"
	"time"
)

// Message builds a Router Advertisement (ICMPv6 type 134). The checksum is
// left zero: the kernel fills it in for raw ICMPv6 sockets.
func Message(mac net.HardwareAddr, lifetime time.Duration, rdnss []net.IP, rdnssLife time.Duration) []byte {
	b := make([]byte, 16)
	b[0] = 134  // Router Advertisement
	b[4] = 64   // cur hop limit
	b[5] = 0x08 // M=0 O=0, router preference = high (01) in bits 4-3
	binary.BigEndian.PutUint16(b[6:], uint16(lifetime/time.Second))
	// reachable time and retrans timer: 0 = unspecified
	if len(mac) == 6 {
		b = append(b, 1, 1) // source link-layer address, length 1 (8 bytes)
		b = append(b, mac...)
	}
	var addrs []net.IP
	for _, ip := range rdnss {
		if ip.To16() != nil && ip.To4() == nil {
			addrs = append(addrs, ip.To16())
		}
	}
	if len(addrs) > 0 { // RFC 8106 RDNSS
		opt := []byte{25, byte(1 + 2*len(addrs)), 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(opt[4:], uint32(rdnssLife/time.Second))
		for _, ip := range addrs {
			opt = append(opt, ip...)
		}
		b = append(b, opt...)
	}
	return b
}

// Advertiser periodically sends RAs and answers Router Solicitations.
type Advertiser struct {
	Iface    string
	Lifetime time.Duration // router lifetime announced (default 180s)
	Interval time.Duration // between unsolicited RAs (default 30s)
	RDNSS    []net.IP      // optional DNS servers to announce
	Log      func(string)
}

func (a *Advertiser) defaults() {
	if a.Lifetime == 0 {
		a.Lifetime = 180 * time.Second
	}
	if a.Interval == 0 {
		a.Interval = 30 * time.Second
	}
	if a.Log == nil {
		a.Log = func(string) {}
	}
}
