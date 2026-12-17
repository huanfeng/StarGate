package probe

import (
	"os/exec"
	"testing"
)

func startCmd(t *testing.T, bin, cfg string) func() {
	cmd := exec.Command(bin, "run", "-c", cfg)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return func() { cmd.Process.Kill(); cmd.Wait() }
}
