package probe

import (
	"crypto/rand"
	"encoding/binary"
	"strings"
)

// dnsQuery builds a minimal recursive A query for name.
func dnsQuery(name string) []byte {
	var id [2]byte
	rand.Read(id[:])
	b := []byte{id[0], id[1], 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		b = append(b, byte(len(l)))
		b = append(b, l...)
	}
	b = append(b, 0)
	b = binary.BigEndian.AppendUint16(b, 1) // A
	b = binary.BigEndian.AppendUint16(b, 1) // IN
	return b
}

// dnsReplyOK checks the reply matches the query ID and is a response.
func dnsReplyOK(q, r []byte) bool {
	return len(r) >= 12 && r[0] == q[0] && r[1] == q[1] && r[2]&0x80 != 0
}
