package gateway

import (
	"os"
	"testing"
)

// TestDumpScript writes sample scripts for `nft -c` validation outside Go
// (set STARGATE_NFT_DUMP to a directory).
func TestDumpScript(t *testing.T) {
	dir := os.Getenv("STARGATE_NFT_DUMP")
	if dir == "" {
		t.Skip()
	}
	os.WriteFile(dir+"/full.nft", []byte(NFTScript(Plan{TProxyPort: 12345, Mark: 1, UDP: true, DNSPort: 15353,
		DirectSources: []string{"192.168.1.9"}, Whitelist: true, ProxySources: []string{"192.168.1.50", "192.168.1.64/28"},
		Bypass: []string{"203.0.113.0/24"}})), 0o644)
	os.WriteFile(dir+"/v6.nft", []byte(NFTScript(Plan{TProxyPort: 12345, Mark: 1, UDP: true, DNSPort: 15353, IPv6: true,
		Bypass: []string{"203.0.113.0/24", "2001:db8:1::/48"}, Bypass6: []string{"240e:1:2:3::/64"},
		DirectSources: []string{"192.168.1.9"}, DirectSources6: []string{"240e:1:2:3::9"}, Whitelist: true,
		ProxySources6: []string{"240e:1:2:3::50"}})), 0o644)
	os.WriteFile(dir+"/min.nft", []byte(NFTScript(Plan{TProxyPort: 12345, Mark: 1})), 0o644)
}
