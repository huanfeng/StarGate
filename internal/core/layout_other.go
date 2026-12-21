//go:build !windows

package core

import (
	"os"
	"path/filepath"
)

const exeName = "xray"

const unmanagedMsg = "Xray 不是由 StarGate 安装的(路径不是 .../current/xray),请手动更新"

// managedRoot returns /opt/stargate/xray for /opt/stargate/xray/current/xray.
func managedRoot(bin string) (string, bool) {
	dir := filepath.Dir(bin)
	if filepath.Base(dir) != "current" || filepath.Base(bin) != exeName {
		return "", false
	}
	return filepath.Dir(dir), true
}

// activate moves the staged version to <root>/<ver> and atomically
// repoints the "current" symlink.
func activate(root, bin, staging, ver string) error {
	dst := filepath.Join(root, ver)
	os.RemoveAll(dst)
	if err := os.Rename(staging, dst); err != nil {
		return err
	}
	link := filepath.Join(root, "current")
	tmp := link + ".stargate-new"
	os.Remove(tmp)
	if err := os.Symlink(ver, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}
