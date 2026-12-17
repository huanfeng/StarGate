package ra

import (
	"net"
	"testing"
	"time"
)

func TestMessage(t *testing.T) {
	mac, _ := net.ParseMAC("02:00:00:00:00:01")
	m := Message(mac, 180*time.Second, []net.IP{net.ParseIP("fd00::1"), net.ParseIP("1.2.3.4")}, 90*time.Second)
	if m[0] != 134 || m[5] != 0x08 || m[6] != 0 || m[7] != 180 {
		t.Fatalf("header %x", m[:16])
	}
	if m[16] != 1 || m[17] != 1 || net.HardwareAddr(m[18:24]).String() != mac.String() {
		t.Fatalf("slla %x", m[16:24])
	}
	if m[24] != 25 || m[25] != 3 || len(m) != 24+8+16 { // v4 address ignored
		t.Fatalf("rdnss %x", m[24:])
	}
	if w := Message(mac, 0, nil, 0); w[6] != 0 || w[7] != 0 {
		t.Fatal("withdraw must have lifetime 0")
	}
}
