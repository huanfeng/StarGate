package tray

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"stargate/internal/elevate"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runName = "StarGate"

func openBrowser(url string) error {
	// Not explorer.exe: it mishandles URLs with a query string (opens a
	// folder window instead).
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

var pGetDoubleClickTime = syscall.NewLazyDLL("user32.dll").NewProc("GetDoubleClickTime")

// doubleClickInterval is the system's double-click time.
func doubleClickInterval() time.Duration {
	if ms, _, _ := pGetDoubleClickTime.Call(); ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return 500 * time.Millisecond
}

func autostartSupported() bool { return true }

const taskName = "StarGate"

func taskExists() bool {
	cmd := exec.Command("schtasks", "/query", "/tn", taskName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run() == nil
}

func autostartEnabled() bool {
	if taskExists() {
		return true
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runName)
	return err == nil
}

func deleteRunKey() {
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(runName)
		k.Close()
	}
}

func setAutostart(on bool) error {
	if !on {
		deleteRunKey()
		if taskExists() {
			cmd := exec.Command("schtasks", "/delete", "/tn", taskName, "/f")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("删除计划任务失败(需要管理员权限): %w", err)
			}
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if elevate.IsElevated() {
		if err := createLogonTask(exe); err == nil {
			deleteRunKey()
			return nil
		}
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(runName, `"`+exe+`" client`)
}

// PromoteAutostart turns a plain autostart entry into a highest-privilege
// logon task (no UAC prompt at login). Needs an elevated process.
func PromoteAutostart() {
	if !elevate.IsElevated() || taskExists() {
		return
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	_, _, err = k.GetStringValue(runName)
	k.Close()
	if err != nil {
		return
	}
	_ = setAutostart(true)
}

// createLogonTask registers StarGate to start at logon with the highest
// privileges, without the default battery / 72 hour limits of schtasks.
func createLogonTask(exe string) error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	esc := func(v string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		return b.String()
	}
	doc := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>` + esc(u.Username) + `</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="A"><UserId>` + esc(u.Username) + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="A"><Exec><Command>` + esc(exe) + `</Command><Arguments>client</Arguments></Exec></Actions>
</Task>`
	u16 := utf16.Encode([]rune(doc))
	buf := []byte{0xFF, 0xFE}
	for _, c := range u16 {
		buf = append(buf, byte(c), byte(c>>8))
	}
	f, err := os.CreateTemp("", "stargate-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(buf); err != nil {
		f.Close()
		return err
	}
	f.Close()
	cmd := exec.Command("schtasks", "/create", "/tn", taskName, "/xml", f.Name(), "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}
