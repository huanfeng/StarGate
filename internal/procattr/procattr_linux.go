package procattr

import (
	"os"
	"os/exec"
	"syscall"
)

// Set configures cmd before Start: the child gets SIGKILL when StarGate dies.
func Set(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} }

// Track is called after Start (no-op on Linux).
func Track(cmd *exec.Cmd) {}

// Terminate asks the process to exit (SIGTERM).
func Terminate(p *os.Process) { _ = p.Signal(syscall.SIGTERM) }
