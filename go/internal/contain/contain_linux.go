//go:build linux

package contain

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// prSetChildSubreaper is prctl's PR_SET_CHILD_SUBREAPER.
const prSetChildSubreaper = 36

// run starts cmd as a child subreaper and reaps every child until none is
// left: the leader's exit is the result; at the leader's exit or the
// deadline, whichever comes first, the remaining descendants are stopped.
func run(cmd *exec.Cmd, limit time.Duration) (code int, timedOut bool, err error) {
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0); e != 0 {
		return 0, false, os.NewSyscallError("prctl", e)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return 0, false, err
	}
	leader := cmd.Process.Pid
	deadline := time.Now().Add(limit)
	var stopping time.Time
	leaderDone := false
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
		if errors.Is(err, syscall.ECHILD) {
			return code, timedOut, nil
		}
		if err != nil && !errors.Is(err, syscall.EINTR) {
			return 0, false, os.NewSyscallError("wait4", err)
		}
		if pid == leader {
			leaderDone = true
			code = exitCode(ws)
		}
		if pid > 0 {
			continue
		}
		now := time.Now()
		if stopping.IsZero() && (leaderDone || now.After(deadline)) {
			stopping, timedOut = now, !leaderDone
		}
		if !stopping.IsZero() {
			sig := syscall.SIGTERM
			if now.Sub(stopping) >= grace {
				sig = syscall.SIGKILL
			}
			for _, p := range descendants(os.Getpid()) {
				_ = syscall.Kill(p, sig)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// exitCode is a wait status as a shell reports it: the exit, or 128 plus the
// signal that ended the process.
func exitCode(ws syscall.WaitStatus) int {
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ws.ExitStatus()
}

// descendants lists every live process under root, from /proc's parent links.
func descendants(root int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// The fields after the command name: state, then the parent.
		i := strings.LastIndexByte(string(stat), ')')
		if i < 0 {
			continue
		}
		fields := strings.Fields(string(stat[i+1:]))
		if len(fields) < 2 {
			continue
		}
		if ppid, err := strconv.Atoi(fields[1]); err == nil {
			children[ppid] = append(children[ppid], pid)
		}
	}
	var out []int
	queue := []int{root}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for _, c := range children[p] {
			out = append(out, c)
			queue = append(queue, c)
		}
	}
	return out
}
