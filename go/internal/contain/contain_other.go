//go:build !linux

package contain

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// run starts cmd in its own process group and stops the group at the
// leader's exit or the deadline: a descendant that left the group (a new
// session) is not reached here.
func run(cmd *exec.Cmd, limit time.Duration) (code int, timedOut bool, err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return 0, false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-done:
	case <-time.After(limit):
		timedOut = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case werr = <-done:
		case <-time.After(grace):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			werr = <-done
		}
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	time.Sleep(100 * time.Millisecond)
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	var ee *exec.ExitError
	if werr != nil && !errors.As(werr, &ee) {
		return 0, false, werr
	}
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), timedOut, nil
	}
	return cmd.ProcessState.ExitCode(), timedOut, nil
}
