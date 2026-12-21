package httpapi

import "stargate/internal/store"

// nodeLabels maps node IDs to their unique plain-text display names
// ("[subscription] name", plus the address when still ambiguous).
func nodeLabels(d *store.Data) map[string]string {
	out := map[string]string{}
	for id, l := range d.NodeLabels() {
		out[id] = l.String()
	}
	return out
}
