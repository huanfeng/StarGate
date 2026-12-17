//go:build !linux && !windows

package procattr

import (
	"os"
	"os/exec"
)

func Set(cmd *exec.Cmd)   {}
func Track(cmd *exec.Cmd) {}

func Terminate(p *os.Process) { _ = p.Kill() }
