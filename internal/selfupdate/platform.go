package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Gateway layout (scripts/install.sh).
const (
	ServiceExe  = "/usr/local/bin/stargate"
	UpdaterUnit = "stargate-update.service"
	unitPath    = "/etc/systemd/system/" + UpdaterUnit
)

// Mode says how this installation is updated.
type Mode int

const (
	Unsupported Mode = iota
	Service          // Linux gateway: the updater unit swaps and restarts
	Desktop          // swap the program and start it again
)

// Detect returns the update mode, or why updating from the app is not possible.
func Detect(exe string, desktop bool) (Mode, string) {
	if _, err := AssetName("0"); err != nil {
		return Unsupported, err.Error()
	}
	if strings.Contains(strings.ToLower(filepath.ToSlash(exe)), "/scoop/apps/") {
		return Unsupported, "由 scoop 安装,请执行 scoop update stargate"
	}
	if desktop {
		return Desktop, ""
	}
	if runtime.GOOS == "linux" && exe == ServiceExe {
		if _, err := os.Stat(unitPath); err != nil {
			return Unsupported, "缺少更新服务,请先用 get.sh 升级一次"
		}
		return Service, ""
	}
	return Unsupported, "当前运行方式不支持在线更新"
}

// Result is what the updater unit reports back to the web UI.
type Result struct {
	Version string `json:"version"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Time    int64  `json:"time"`
}

const (
	stagedName  = "stargate"
	versionName = "version"
	resultName  = "result.json"
)

// Dir is the staging directory inside the data directory.
func Dir(dataDir string) string { return filepath.Join(dataDir, "update") }

// LastResult reads the outcome of the last service update.
func LastResult(dataDir string) *Result {
	b, err := os.ReadFile(filepath.Join(Dir(dataDir), resultName))
	if err != nil {
		return nil
	}
	var r Result
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

// Trigger stages the verified binary and starts the updater unit, which runs
// outside the service sandbox (the service cannot write /usr/local/bin).
func Trigger(dataDir string, bin []byte, version string) error {
	dir := Dir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, resultName))
	if err := os.WriteFile(filepath.Join(dir, stagedName), bin, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, versionName), []byte(version), 0o600); err != nil {
		return err
	}
	if out, err := exec.Command("systemctl", "start", "--no-block", UpdaterUnit).CombinedOutput(); err != nil {
		return fmt.Errorf("无法启动更新服务: %v %s", err, out)
	}
	return nil
}

// systemctl is replaced by tests.
var (
	systemctl = func(args ...string) (string, error) {
		out, err := exec.Command("systemctl", args...).Output()
		return strings.TrimSpace(string(out)), err
	}
	settle = 10 * time.Second
)

// healthy restarts the service and checks it stays up in one process.
func healthy() error {
	if _, err := systemctl("restart", "stargate.service"); err != nil {
		return fmt.Errorf("重启失败: %w", err)
	}
	time.Sleep(settle / 2)
	pid, _ := systemctl("show", "-p", "MainPID", "--value", "stargate.service")
	time.Sleep(settle / 2)
	now, _ := systemctl("show", "-p", "MainPID", "--value", "stargate.service")
	state, _ := systemctl("is-active", "stargate.service")
	if state != "active" || pid == "0" || pid != now {
		return errors.New("新版本启动后没有保持运行")
	}
	return nil
}

// ApplyStaged is run by the updater unit: install the staged binary over exe,
// restart, and roll back when the new version does not stay up.
func ApplyStaged(dataDir, exe string) error {
	dir := Dir(dataDir)
	bin, err := os.ReadFile(filepath.Join(dir, stagedName))
	if err != nil {
		return err
	}
	v, err := os.ReadFile(filepath.Join(dir, versionName))
	if err != nil {
		return err
	}
	res := Result{Version: strings.TrimSpace(string(v))}
	defer os.Remove(filepath.Join(dir, stagedName))
	err = Install(exe, bin, res.Version)
	if err == nil {
		if err = healthy(); err != nil {
			if rb := Rollback(exe); rb != nil {
				err = fmt.Errorf("%w;回滚失败: %v", err, rb)
			} else {
				_, _ = systemctl("restart", "stargate.service")
				err = fmt.Errorf("%w,已回滚到旧版本", err)
			}
		}
	}
	res.OK, res.Time = err == nil, time.Now().Unix()
	if err != nil {
		res.Error = err.Error()
	}
	b, _ := json.Marshal(res)
	_ = os.WriteFile(filepath.Join(dir, resultName), b, 0o600)
	return err
}
