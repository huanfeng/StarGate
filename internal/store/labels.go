package store

import (
	"net"
	"strconv"
)

// NodeLabel is how a node is shown to people: the subscription it belongs to,
// its name and, only when that is still ambiguous, its address.
type NodeLabel struct {
	Tag  string // subscription name, "手动" for manual nodes (when subscriptions exist), else ""
	Name string
	Addr string // host:port, set only when Tag+Name is shared by several nodes
}

// String renders the plain-text form: "[tag] name · addr".
func (l NodeLabel) String() string {
	s := l.Name
	if l.Tag != "" {
		s = "[" + l.Tag + "] " + s
	}
	if l.Addr != "" {
		s += " · " + l.Addr
	}
	return s
}

// Short is the name part (with the address when needed), without the tag.
func (l NodeLabel) Short() string {
	if l.Addr != "" {
		return l.Name + " · " + l.Addr
	}
	return l.Name
}

// NodeLabels gives every node a display label that is unique across the
// config. The web UI builds the same labels for its selectors.
func (d *Data) NodeLabels() map[string]NodeLabel {
	subs := map[string]string{}
	for _, x := range d.Subscriptions {
		subs[x.ID] = x.Name
	}
	tag := func(sub string) string {
		switch {
		case sub != "":
			if t := subs[sub]; t != "" {
				return t
			}
			return "订阅"
		case len(subs) > 0:
			return "手动"
		}
		return ""
	}
	count := map[[2]string]int{}
	for _, n := range d.Nodes {
		count[[2]string{tag(n.SubscriptionID), n.Name}]++
	}
	out := make(map[string]NodeLabel, len(d.Nodes))
	for _, n := range d.Nodes {
		l := NodeLabel{Tag: tag(n.SubscriptionID), Name: n.Name}
		if count[[2]string{l.Tag, l.Name}] > 1 {
			l.Addr = net.JoinHostPort(n.Address, strconv.Itoa(n.Port))
		}
		out[n.ID] = l
	}
	return out
}
