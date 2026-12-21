//go:build !windows

package store

// ClientOnly is false on Linux: both gateway and client modes work.
const ClientOnly = false

// DefaultRunMode is the run mode of a fresh installation.
const DefaultRunMode = RunGateway

// DefaultDataPath is the state file location.
func DefaultDataPath() string { return "/var/lib/stargate/state.json" }

func platformDefaults(s *Settings) {}
