package store

// Notify is the global notification setup: channels (Feishu / webhook), which
// events fire and at which level, and the throttling window.
type Notify struct {
	Enabled bool             `json:"enabled"`
	Channel []*NotifyChannel `json:"channels"`
	// Events overrides the defaults per event type (missing = default).
	Events map[string]NotifyEvent `json:"events,omitempty"`
	// Throttle is the minimum seconds between two notifications of the same
	// event+subject; what was held back is summed up in the next one.
	Throttle int `json:"throttle,omitempty"`
	// MaxAge is how many hours an undelivered notification is kept for retry.
	MaxAge int `json:"max_age,omitempty"`
}

type NotifyEvent struct {
	Enabled bool   `json:"enabled"`
	Level   string `json:"level,omitempty"` // info|warn|error; empty = default
}

type NotifyChannel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"` // feishu|webhook
	URL     string `json:"url"`
	Secret  string `json:"secret,omitempty"` // feishu: sign key; webhook: HMAC-SHA256 key (X-StarGate-Signature)
	Enabled bool   `json:"enabled"`
	// MinLevel drops events below this level for this channel.
	MinLevel string `json:"min_level,omitempty"`
	// ViaProxy sends through StarGate's own proxy (for hooks reachable only that way).
	ViaProxy bool `json:"via_proxy,omitempty"`
}

func (n *Notify) Norm() {
	if n.Throttle <= 0 {
		n.Throttle = 300
	}
	if n.MaxAge <= 0 {
		n.MaxAge = 24
	}
	if n.Events == nil {
		n.Events = map[string]NotifyEvent{}
	}
	for _, c := range n.Channel {
		if c.MinLevel == "" {
			c.MinLevel = "info"
		}
	}
}
