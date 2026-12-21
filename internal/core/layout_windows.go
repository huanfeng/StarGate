package core

import (
	"os"
	"path/filepath"
)

const exeName = "xray.exe"

const unmanagedMsg = "Xray 不是由 StarGate 安装的(目录中没有 .stargate-managed 标记),请手动更新或把 Xray 路径改为 StarGate 默认目录"

const marker = ".stargate-managed"

// managedRoot: StarGate manages the directory of xray.exe when it carries the
// marker file, or when xray.exe does not exist yet (first install).
func managedRoot(bin string) (string, bool) {
	dir := filepath.Dir(bin)
	if filepath.Base(bin) != exeName {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
		return dir, true
	}
	if _, err := os.Stat(bin); os.IsNotExist(err) {
		return dir, true
	}
	return "", false
}

// activate replaces xray.exe. A running executable cannot be overwritten on
// Windows but it can be renamed, so the old one is moved aside first (and
// deleted when no longer in use).
func activate(root, bin, staging, ver string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	old := bin + ".old"
	os.Remove(old)
	if _, err := os.Stat(bin); err == nil {
		if err := os.Rename(bin, old); err != nil {
			return err
		}
	}
	if err := os.Rename(filepath.Join(staging, exeName), bin); err != nil {
		_ = os.Rename(old, bin)
		return err
	}
	os.Remove(old) // fails while the old Xray still runs; cleaned up next time
	return os.WriteFile(filepath.Join(root, marker), []byte("managed by StarGate\n"), 0o644)
}
