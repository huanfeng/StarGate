// Package engine supervises the Xray-core child process.
package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"stargate/internal/procattr"
	"strconv"
	"sync"
	"time"
)

type Xray struct {
	Bin      string
	Config   string
	AssetDir string
	Log      io.Writer
	// OnExit is called when Xray stops without being asked to.
	OnExit func(err error, ran time.Duration)

	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

// Test validates a config with `xray run -test`.
func (x *Xray) Test() error {
	cmd := exec.Command(x.Bin, "run", "-test", "-c", x.Config)
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+x.AssetDir)
	procattr.Set(cmd) // no console window flash on Windows
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("xray config test failed: %w\n%s", err, out)
	}
	return nil
}

// PID is the process ID of the running Xray (0 when it is not running).
func (x *Xray) PID() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cmd != nil && x.cmd.Process != nil {
		select {
		case <-x.done:
			return 0
		default:
			return x.cmd.Process.Pid
		}
	}
	return 0
}

// Supervise runs Xray until ctx is cancelled, restarting it with exponential
// backoff (1s..30s; reset after 60s of stable running).
func (x *Xray) Supervise(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := x.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if x.OnExit != nil {
			x.OnExit(err, time.Since(start))
		}
		fmt.Fprintf(x.Log, "[stargate] xray exited (%v), restarting in %s\n", err, backoff)
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (x *Xray) runOnce(ctx context.Context) error {
	cmd := exec.Command(x.Bin, "run", "-c", x.Config)
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+x.AssetDir)
	cmd.Stdout, cmd.Stderr = x.Log, x.Log
	procattr.Set(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	procattr.Track(cmd)
	done := make(chan struct{})
	x.mu.Lock()
	x.cmd, x.done = cmd, done
	x.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
			procattr.Terminate(cmd.Process)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
			}
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	return err
}

// WaitListening blocks until something is bound to the TCP port, or timeout.
// It probes by trying to bind instead of connecting: connecting to a
// dokodemo-door TPROXY listener would make Xray dial its own address.
func WaitListening(port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		l, err := net.Listen("tcp4", ":"+strconv.Itoa(port))
		if err != nil {
			return nil // address in use => Xray is bound
		}
		l.Close()
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("xray did not bind port %d within %s", port, timeout)
}

// WaitDial blocks until a TCP connection to addr succeeds, or timeout. Used
// for normal (non-TPROXY) listeners such as the local SOCKS helper; unlike
// WaitListening it also works on Windows, where binding a wildcard address
// does not conflict with a loopback listener.
func WaitDial(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	step := min(max(timeout, 100*time.Millisecond), 500*time.Millisecond)
	for {
		c, err := net.DialTimeout("tcp", addr, step)
		if err == nil {
			c.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("xray did not listen on %s within %s", addr, timeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
