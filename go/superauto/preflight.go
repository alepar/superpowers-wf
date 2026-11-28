package superauto

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// GitWritableCheck is the git-writable preflight check: the run's repo must
// accept the writes a task worktree needs.
//
// Owns: the real-operation .git write probe: a probe object written, a
// throwaway ref to it created and deleted, then a file created and removed
// under <common-dir>/worktrees/.
// Does not: check permission bits, run `git worktree add`, or word the fix;
// the remedy is wf.GitWritableRemedy, shared with the bootstrap notes.
// Extend by: nothing; another host fact is another wf.PreflightCheck.
func GitWritableCheck() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "git-writable", Run: func(c wf.PreflightContext) *wf.Refusal {
		if err := probeGitWritable(c.Workspace); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: wf.GitWritableRemedy(c.Harness)}
		}
		return nil
	}}
}

// probeGit runs git in dir with hooks disabled, returning stdout, and on
// failure an error carrying git's own message. stdin, when non-empty, is fed
// to git.
func probeGit(dir, stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// probeSeq keeps probe ref names unique within one process.
var probeSeq atomic.Int64

// probeGitWritable runs the probe in workspace. Every created thing is removed
// before it returns, whether or not a later step failed. It needs no HEAD (an
// unborn repo passes): the ref points at a probe blob it writes itself. The
// probe blob has fixed content, so repeated probes leave at most one loose
// object, which gc prunes once nothing points at it.
func probeGitWritable(workspace string) (err error) {
	common, err := probeGit(workspace, "", "rev-parse", "--git-common-dir")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(workspace, common)
	}

	obj, err := probeGit(workspace, "superpowers git-writable probe\n", "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	ref := fmt.Sprintf("refs/superpowers/probe-%d-%d-%d", os.Getpid(), time.Now().UnixNano(), probeSeq.Add(1))
	if _, err := probeGit(workspace, "", "update-ref", ref, obj); err != nil {
		return err
	}
	defer func() {
		if _, derr := probeGit(workspace, "", "update-ref", "-d", ref); derr != nil {
			err = errors.Join(err, derr)
		}
	}()
	return probeWorktreesDir(filepath.Join(common, "worktrees"))
}

// probeWorktreesDir creates and removes a uniquely named file in dir, making
// dir first when it is missing. Concurrent probes share dir: one that finds it
// gone mid-probe makes it again, and a probe removes dir only when it made dir
// itself and dir is empty again; an existing or non-empty dir is never removed.
func probeWorktreesDir(dir string) error {
	for attempt := 0; ; attempt++ {
		made := false
		if err := os.Mkdir(dir, 0o755); err == nil {
			made = true
		} else if !os.IsExist(err) {
			return err
		}
		f, err := os.CreateTemp(dir, "probe-")
		if err != nil {
			if os.IsNotExist(err) && attempt < 3 {
				continue // another probe removed dir between our Mkdir and CreateTemp
			}
			return err
		}
		name := f.Name()
		cerr := f.Close()
		if rerr := os.Remove(name); rerr != nil {
			cerr = errors.Join(cerr, rerr)
		}
		if made {
			// Fails harmlessly when another probe's file or a real worktree
			// entry is there now; that dir is then left in place.
			if rerr := os.Remove(dir); rerr != nil && !os.IsNotExist(rerr) && !errors.Is(rerr, syscall.ENOTEMPTY) && !errors.Is(rerr, syscall.EEXIST) {
				cerr = errors.Join(cerr, rerr)
			}
		}
		return cerr
	}
}

// GitAuthorityCheck is the git-authority preflight check: the entries whose
// agents commit (superauto, supercode, superdesign) refuse a repo whose
// committed base lacks the present and current managed git-authority section.
//
// Owns: reading AGENTS.md (and CLAUDE.md when it carries its own bd block) at
// the committed run base, Params["base"], through `git show`, never the working
// tree, since task and integration worktrees are cut from that ref; judging them
// with the gitAuthority section functions; and the two remedies: install when the
// section is absent or stale, commit when the working tree already holds a
// current section the base lacks (or the base has no commit yet).
// Does not: write or stage any instruction file, or word the section (see
// gitauthority.go).
// Extend by: a new carrying file is a rule in GitAuthorityFiles, nothing here.
func GitAuthorityCheck() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "git-authority", Run: func(c wf.PreflightContext) *wf.Refusal {
		install := ".superpowers/bin/super install --into " + c.Workspace
		commit := "commit the .superpowers/bin/super install output"
		base := c.Params["base"]
		if base == "" {
			base = "HEAD"
		}
		if _, err := probeGit(c.Workspace, "", "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
			return &wf.Refusal{Cause: fmt.Sprintf("the run base %q has no commit, so the git authority section cannot be read from it", base), Remedy: commit}
		}
		show := func(file string) string {
			out, err := probeGit(c.Workspace, "", "show", base+":"+file)
			if err != nil {
				return ""
			}
			return out
		}
		work := func(file string) string {
			b, _ := os.ReadFile(filepath.Join(c.Workspace, file))
			return string(b)
		}
		for _, file := range GitAuthorityFiles(show("CLAUDE.md")) {
			if GitAuthorityCurrent(show(file)) {
				continue
			}
			cause := fmt.Sprintf("%s at %s has no current %q section", file, base, GitAuthoritySectionName)
			if GitAuthorityCurrent(work(file)) {
				return &wf.Refusal{Cause: cause + " (the working tree has it, uncommitted)", Remedy: commit}
			}
			if GitAuthorityPresent(show(file)) {
				cause = fmt.Sprintf("%s at %s holds a stale %q section", file, base, GitAuthoritySectionName)
			}
			return &wf.Refusal{Cause: cause, Remedy: install}
		}
		return nil
	}}
}

// WorkspaceTopLevelCheck refuses a run whose workspace is not the top level of
// its git worktree (sw-tagk). Git names every path from the top level, while
// the workflow writes and reads its specs, records and pathspecs relative to
// the workspace: started from a subdirectory the two disagree, and checks
// that compare them would pass on paths they never matched.
//
// Owns: the comparison of the workspace with `git rev-parse --show-toplevel`,
// both with symlinks resolved.
// Does not: change directory for the person or the run.
func WorkspaceTopLevelCheck() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "workspace-top-level", Run: func(c wf.PreflightContext) *wf.Refusal {
		top, err := probeGit(c.Workspace, "", "rev-parse", "--show-toplevel")
		if err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "run super from inside a git worktree"}
		}
		ws, werr := filepath.EvalSymlinks(c.Workspace)
		tl, terr := filepath.EvalSymlinks(top)
		if werr != nil || terr != nil || ws != tl {
			return &wf.Refusal{Cause: fmt.Sprintf("the workspace %s is not the top level of its git worktree (%s)", c.Workspace, top),
				Remedy: "run super from the worktree's top level, or pass --workspace " + top}
		}
		return nil
	}}
}
