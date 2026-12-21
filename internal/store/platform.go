package store

// Run modes.
const (
	RunGateway = "gateway"
	RunClient  = "client"
)

// IsClient reports whether StarGate runs as a desktop client (no TPROXY/nft).
func (s Settings) IsClient() bool { return s.RunMode == RunClient }

// TunOn reports whether the TUN adapter is part of the configuration.
func (s Settings) TunOn() bool { return s.Tun && s.IsClient() }

// TunStrictOn is the effective strict-leak-protection setting.
func (s Settings) TunStrictOn() bool { return s.TunStrict == nil || *s.TunStrict }

// ProxyCapable reports whether ib can serve as the OS proxy (HTTP capable).
func (ib *Inbound) ProxyCapable() bool {
	return ib.Enabled && (ib.Protocol == "mixed" || ib.Protocol == "http" || ib.Protocol == "")
}

// ProxyInbound returns the inbound the OS proxy points at: the one chosen in
// Settings.SysProxyInbound, else (older data) the first usable one, or nil.
func (d *Data) ProxyInbound() *Inbound {
	for _, ib := range d.Inbounds {
		if d.Settings.SysProxyInbound != "" && ib.ID == d.Settings.SysProxyInbound && ib.ProxyCapable() {
			return ib
		}
	}
	for _, ib := range d.Inbounds {
		if ib.ProxyCapable() {
			return ib
		}
	}
	return nil
}
