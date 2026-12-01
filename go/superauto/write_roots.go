package superauto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// WriteRootsCheck is the write-roots preflight check: every place a run writes
// routinely, outside the worktree itself, must be writable by this process.
// An unattended Codex coordinator runs with approvals off in a workspace-write
// sandbox that its children inherit, so a routine write outside the sandbox's
// roots would fail mid-run; this check fails it before the run starts.
//
// Owns: resolving the targets (the workspace's own git dir, which a linked
// worktree keeps in the main checkout; the bd store, by `bd where`; GOCACHE and
// GOMODCACHE, by `go env`, when the repo tracks Go code; TMPDIR) and probing
// each with a temporary file in its nearest existing directory, which is
// removed. It creates no directory. An unwritable Go cache is a warning
// (wf.Refusal.Warn), never a refusal: a populated read-only cache builds.
// Does not: probe the common dir's object store and worktrees/ (GitWritableCheck
// does), or read any sandbox configuration: the probe is the only evidence.
// Extend by: another routine write target is one more entry in writeTargets.
func WriteRootsCheck() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "write-roots", Run: func(c wf.PreflightContext) *wf.Refusal {
		var bad, soft []string
		for _, t := range writeTargets(c.Workspace) {
			if err := probeWritable(t.path); err != nil {
				if t.soft {
					soft = append(soft, t.kind+" "+t.path)
				} else {
					bad = append(bad, t.kind+" "+t.path)
				}
			}
		}
		switch {
		case len(bad) > 0:
			return &wf.Refusal{
				Cause: "not writable here, and the run writes them routinely: " + strings.Join(bad, "; "),
				Remedy: "grant write access to each path in your harness sandbox " +
					"(Codex: --add-dir <path> or sandbox_workspace_write.writable_roots; " +
					"Antigravity/sandboxed harnesses where .git or external dirs are mounted read-only: " +
					"run outside the read-only .git sandbox or allow writes to those paths), " +
					"or point TMPDIR inside writable roots, then start the run again",
			}
		case len(soft) > 0:
			// A populated read-only cache builds offline: a build that does need
			// to write it fails visibly in the child, where the fix loop sees it.
			return &wf.Refusal{Warn: true,
				Cause: "not writable here, so a build that must fill them will fail: " + strings.Join(soft, "; "),
				Remedy: "grant write access to each path in your harness sandbox " +
					"(Codex: --add-dir <path>; Antigravity/sandboxed harnesses: allow writes to those cache paths), " +
					"or point GOCACHE and GOMODCACHE inside writable roots",
			}
		}
		return nil
	}}
}

// writeTarget is one routine write target; a soft one (a Go cache) warns
// instead of refusing.
type writeTarget struct {
	kind, path string
	soft       bool
}

// writeTargets resolves the routine write targets of a run in workspace.
// A target that cannot be resolved (no bd, no go) is left out.
func writeTargets(workspace string) []writeTarget {
	var out []writeTarget
	if d, err := probeGit(workspace, "", "rev-parse", "--absolute-git-dir"); err == nil {
		out = append(out, writeTarget{kind: "git dir", path: d})
	}
	if path, err := exec.LookPath("bd"); err == nil {
		cmd := exec.Command(path, "where")
		cmd.Dir = workspace
		if raw, err := cmd.Output(); err == nil {
			// The store bd resolves (a redirect, a symlinked .beads), named by
			// its real path.
			if store := strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0]); filepath.IsAbs(store) {
				if canon, err := filepath.EvalSymlinks(store); err == nil {
					store = canon
				}
				out = append(out, writeTarget{kind: "bd store", path: store})
			}
		}
	}
	if path, err := exec.LookPath("go"); err == nil && tracksGo(workspace) {
		cmd := exec.Command(path, "env", "GOCACHE", "GOMODCACHE")
		cmd.Dir = workspace
		if raw, err := cmd.Output(); err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			for i, k := range []string{"GOCACHE", "GOMODCACHE"} {
				if i < len(lines) && filepath.IsAbs(strings.TrimSpace(lines[i])) {
					out = append(out, writeTarget{kind: k, path: strings.TrimSpace(lines[i]), soft: true})
				}
			}
		}
	}
	return append(out, writeTarget{kind: "TMPDIR", path: os.TempDir()})
}

// tracksGo reports whether the repo at workspace tracks a go.mod or go.work.
func tracksGo(workspace string) bool {
	files, err := probeGit(workspace, "", "ls-files", "--", "*go.mod", "*go.work")
	return err == nil && files != ""
}

// probeWritable creates and removes a temporary file in path's nearest
// existing directory. It walks up only through components that do not exist:
// an existing non-directory, or a path it cannot stat, is unwritable.
func probeWritable(path string) error {
	d := path
	for {
		st, err := os.Stat(d)
		if err == nil {
			if !st.IsDir() {
				return fmt.Errorf("%s is not a directory", d)
			}
			break
		}
		if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(d)
		if parent == d {
			return fmt.Errorf("no existing directory above %s", path)
		}
		d = parent
	}
	f, err := os.CreateTemp(d, ".write-roots-")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}
