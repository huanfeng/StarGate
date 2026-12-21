package sysproxy

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const keyPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

var (
	wininet           = windows.NewLazySystemDLL("wininet.dll")
	internetSetOption = wininet.NewProc("InternetSetOptionW")
)

const (
	optSettingsChanged = 39
	optRefresh         = 37
)

func notify() {
	internetSetOption.Call(0, optSettingsChanged, 0, 0)
	internetSetOption.Call(0, optRefresh, 0, 0)
}

// Set enables the per-user proxy "host:port" (HTTP/HTTPS through StarGate's
// mixed/http inbound) with the given bypass list.
func Set(server, bypass string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("ProxyServer", server); err != nil {
		return err
	}
	if err := k.SetStringValue("ProxyOverride", bypass); err != nil {
		return err
	}
	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return err
	}
	notify()
	return nil
}

// Clear disables the per-user proxy.
func Clear() error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetDWordValue("ProxyEnable", 0); err != nil {
		return err
	}
	notify()
	return nil
}

// Get reads the current per-user proxy setting.
func Get() (State, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.QUERY_VALUE)
	if err != nil {
		return State{}, err
	}
	defer k.Close()
	en, _, _ := k.GetIntegerValue("ProxyEnable")
	srv, _, _ := k.GetStringValue("ProxyServer")
	return State{Enabled: en == 1, Server: srv}, nil
}

// Supported reports whether Set/Clear work on this system.
func Supported() bool { return true }
