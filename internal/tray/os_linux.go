package tray

import (
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// PromoteAutostart is a Windows-only refinement.
func PromoteAutostart() {}

func doubleClickInterval() time.Duration { return 500 * time.Millisecond }

func openBrowser(url string) error { return exec.Command("xdg-open", url).Start() }

func autostartFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "autostart", "stargate.desktop")
}

func autostartSupported() bool { return autostartFile() != "" }

func autostartEnabled() bool {
	_, err := os.Stat(autostartFile())
	return err == nil
}

func setAutostart(on bool) error {
	f := autostartFile()
	if !on {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, []byte("[Desktop Entry]\nType=Application\nName=StarGate\nExec=\""+exe+"\" client\nX-GNOME-Autostart-enabled=true\n"), 0o644)
}
