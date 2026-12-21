package store

import (
	"os"
	"path/filepath"
)

// ClientOnly: Windows has no transparent-proxy support, StarGate is a client there.
const ClientOnly = true

// DefaultRunMode is the run mode of a fresh installation.
const DefaultRunMode = RunClient

// AppDir is %LOCALAPPDATA%\StarGate (binaries, geodata, runtime files).
func AppDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, "StarGate")
}

// DefaultDataPath is the state file location.
func DefaultDataPath() string {
	base, err := os.UserConfigDir() // %APPDATA%
	if err != nil {
		base = AppDir()
	}
	return filepath.Join(base, "StarGate", "state.json")
}

func platformDefaults(s *Settings) {
	dir := AppDir()
	s.XrayBin = filepath.Join(dir, "xray", "xray.exe")
	s.AssetDir = filepath.Join(dir, "xray")
	s.RuntimeDir = filepath.Join(dir, "run")
	s.WebListen = "127.0.0.1:18080"
}
