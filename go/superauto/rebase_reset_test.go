package superauto

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// resetRepo is a run repository with a task worktree on task-t1 at the
// accepted head, for taskRebaseResetScript.
type resetRepo struct {
	t              *testing.T
	ws, wt, rel    string
	accepted, base string
}

func newResetRepo(t *testing.T) *resetRepo {
	t.Helper()
	needBash(t)
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "a", "GIT_AUTHOR_EMAIL": "a@b", "GIT_COMMITTER_NAME": "a", "GIT_COMMITTER_EMAIL": "a@b"} {
		t.Setenv(k, v)
	}
	r := &resetRepo{t: t, ws: t.TempDir(), rel: ".worktrees/s1--task-t1"}
	r.git(r.ws, "init", "-q", "-b", "integ")
	r.base = r.commit(r.ws, "calc.txt", "one\n")
	r.wt = filepath.Join(r.ws, r.rel)
	r.mark()
	r.accepted = r.commit(r.wt, "calc.txt", "ONE\n")
	return r
}

// resetMark is the run's mark of the fixture's task worktree.
const resetMark = "run1/t1"

// mark cuts and marks the task worktree as TaskPrepare's edge does.
func (r *resetRepo) mark() {
	r.t.Helper()
	if out, err := r.replayMark(); err != nil {
		r.t.Fatalf("cutting and marking the task worktree: %v: %s", err, out)
	}
}

// remove runs Close's removal of the task worktree.
func (r *resetRepo) remove() (string, error) {
	cmd := exec.Command("bash", "-c", taskWorktreeRemoveScript, "task-worktree-rm", r.rel, r.ws, resetMark)
	cmd.Dir = r.ws
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *resetRepo) git(dir string, args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *resetRepo) commit(dir, file, body string) string {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git(dir, "add", file)
	r.git(dir, "commit", "-q", "-m", file)
	return r.git(dir, "rev-parse", "HEAD")
}

// reset runs the script in dir, for the task worktree wt (relative to the
// workspace), and returns its exit code and output.
func (r *resetRepo) reset(dir, wt string, env ...string) (int, string) {
	r.t.Helper()
	cmd := exec.Command("bash", "-c", taskRebaseResetScript, "rebase-reset", wt, r.ws, "task-t1", r.accepted)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	} else if err != nil {
		r.t.Fatal(err)
	}
	return 0, string(out)
}

// write puts body at rel in the task worktree, creating its directory.
func (r *resetRepo) write(rel, body string) {
	r.t.Helper()
	p := filepath.Join(r.wt, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// holds reports a failure unless rel in the task worktree holds body.
func (r *resetRepo) holds(rel, body string) {
	r.t.Helper()
	if b, err := os.ReadFile(filepath.Join(r.wt, rel)); err != nil || string(b) != body {
		r.t.Errorf("%s holds %q (%v), want %q untouched", rel, b, err, body)
	}
}

// inProgress reports a failure unless the operation file op (rebase-merge,
// MERGE_HEAD) is still in the task worktree's git directory.
func (r *resetRepo) inProgress(op string) {
	r.t.Helper()
	gd := r.git(r.wt, "rev-parse", "--absolute-git-dir")
	if _, err := os.Stat(filepath.Join(gd, op)); err != nil {
		r.t.Errorf("%s was ended", op)
	}
}

// conflictingRebase starts a rebase of the checked-out branch onto integ that
// conflicts on calc.txt.
func (r *resetRepo) conflictingRebase() {
	r.t.Helper()
	r.commit(r.ws, "calc.txt", "uno\n")
	if out, err := exec.Command("git", "-C", r.wt, "rebase", "integ").CombinedOutput(); err == nil {
		r.t.Fatalf("the rebase did not conflict: %s", out)
	}
}

// atAccepted reports a failure unless task-t1 is checked out at the accepted
// head, clean, with no operation in progress.
func (r *resetRepo) atAccepted(name string) {
	r.t.Helper()
	if got, br := r.git(r.wt, "rev-parse", "HEAD"), r.git(r.wt, "symbolic-ref", "--short", "HEAD"); got != r.accepted || br != "task-t1" {
		r.t.Errorf("%s: worktree at %s on %s, want %s on task-t1", name, got, br, r.accepted)
	}
	if st := r.git(r.wt, "status", "--porcelain", "--untracked-files=no"); st != "" {
		r.t.Errorf("%s: not clean:\n%s", name, st)
	}
}

// Only the clean task branch at the accepted head passes, and the check writes
// nothing: an untracked file stays.
func TestRebaseResetPassesOnlyTheCleanBranchAtTheHead(t *testing.T) {
	r := newResetRepo(t)
	r.write("scratch.txt", "the agent's scratch\n")
	// A timestamp-only change would make a plain git status rewrite the index.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.wt, "calc.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(r.git(r.wt, "rev-parse", "--absolute-git-dir"), "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	code, out := r.reset(r.wt, r.rel)
	if after, _ := os.ReadFile(index); !bytes.Equal(after, before) {
		t.Error("the check rewrote the worktree's index")
	}
	if code != 0 || !strings.Contains(out, "at the accepted head, clean") {
		t.Fatalf("exit %d: %s", code, out)
	}
	r.atAccepted("clean branch at the head")
	r.holds("scratch.txt", "the agent's scratch\n")
}

// RebaseReset, the check before a pass's first Rebase attempt: anything but
// the clean task branch at the accepted head is refused with nothing changed
// (refs, HEAD, files): exit 1 with the cause and the observed state on
// stderr, and the task goes to the Blocker.
func TestRebaseResetRefusesAndChangesNothing(t *testing.T) {
	cases := []struct {
		name  string
		setup func(r *resetRepo) (dir, wt string)
		check func(r *resetRepo)
		cause string
	}{
		{"commits after the accepted head (the review's reproduction: a person's add and commit)", func(r *resetRepo) (string, string) {
			r.write("person.txt", "a person's work\n")
			r.git(r.wt, "add", "person.txt")
			r.git(r.wt, "commit", "-q", "-m", "a person's commit")
			return r.wt, r.rel
		}, func(r *resetRepo) {
			r.holds("person.txt", "a person's work\n")
			if s := r.git(r.wt, "log", "-1", "--format=%s", "task-t1"); s != "a person's commit" {
				r.t.Errorf("task-t1 no longer holds the person's commit: %q", s)
			}
		}, "a person's commit"},
		{"another branch with a tracked edit", func(r *resetRepo) (string, string) {
			r.git(r.wt, "switch", "-q", "-c", "mine")
			r.write("calc.txt", "my edit\n")
			return r.wt, r.rel
		}, func(r *resetRepo) {
			r.holds("calc.txt", "my edit\n")
			if br := r.git(r.wt, "symbolic-ref", "--short", "HEAD"); br != "mine" {
				r.t.Errorf("switched to %s", br)
			}
		}, "not task-t1"},
		{"an ordinary subdirectory of the main checkout", func(r *resetRepo) (string, string) {
			sub := filepath.Join(r.ws, "sub")
			if err := os.MkdirAll(sub, 0o755); err != nil {
				r.t.Fatal(err)
			}
			return sub, "sub"
		}, func(r *resetRepo) {
			if br := r.git(r.ws, "symbolic-ref", "--short", "HEAD"); br != "integ" {
				r.t.Errorf("the main checkout moved to %s", br)
			}
		}, "not the task worktree"},
		{"uncommitted tracked edits", func(r *resetRepo) (string, string) {
			r.write("calc.txt", "person's edit\n")
			return r.wt, r.rel
		}, func(r *resetRepo) { r.holds("calc.txt", "person's edit\n") }, "tracked or staged changes"},
		{"a staged new file (review reproduction 3)", func(r *resetRepo) (string, string) {
			r.commit(r.wt, "later.txt", "later\n")
			r.write("new.txt", "staged addition\n")
			r.git(r.wt, "add", "new.txt")
			return r.wt, r.rel
		}, func(r *resetRepo) {
			r.holds("new.txt", "staged addition\n")
			if st := r.git(r.wt, "status", "--porcelain", "new.txt"); st != "A  new.txt" {
				r.t.Errorf("new.txt is no longer staged: %q", st)
			}
		}, "tracked or staged changes"},
		{"a merge in progress", func(r *resetRepo) (string, string) {
			r.commit(r.ws, "calc.txt", "uno\n")
			if out, err := exec.Command("git", "-C", r.wt, "merge", "integ").CombinedOutput(); err == nil {
				r.t.Fatalf("the merge did not conflict: %s", out)
			}
			return r.wt, r.rel
		}, func(r *resetRepo) { r.inProgress("MERGE_HEAD") }, "MERGE_HEAD"},
		{"a rebase of another branch", func(r *resetRepo) (string, string) {
			r.git(r.wt, "switch", "-q", "-c", "other")
			r.conflictingRebase()
			return r.wt, r.rel
		}, func(r *resetRepo) { r.inProgress("rebase-merge") }, "rebase-merge"},
		{"incomplete rebase metadata", func(r *resetRepo) (string, string) {
			gd := r.git(r.wt, "rev-parse", "--absolute-git-dir")
			if err := os.MkdirAll(filepath.Join(gd, "rebase-merge"), 0o755); err != nil {
				r.t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gd, "rebase-merge", "head-name"), []byte("refs/heads/task-t1\n"), 0o644); err != nil {
				r.t.Fatal(err)
			}
			return r.wt, r.rel
		}, func(r *resetRepo) { r.inProgress("rebase-merge") }, "rebase-merge"},
		{"a person's rebase of the task branch with a staged resolution", func(r *resetRepo) (string, string) {
			r.conflictingRebase()
			r.write("calc.txt", "a person's resolution\n")
			r.git(r.wt, "add", "calc.txt")
			return r.wt, r.rel
		}, func(r *resetRepo) {
			r.inProgress("rebase-merge")
			if got := r.git(r.wt, "show", ":calc.txt"); got != "a person's resolution" {
				r.t.Errorf("the staged resolution is %q", got)
			}
		}, "rebase-merge"},
		{"the run's own rebase left in progress", func(r *resetRepo) (string, string) {
			r.conflictingRebase()
			return r.wt, r.rel
		}, func(r *resetRepo) { r.inProgress("rebase-merge") }, "rebase-merge"},
		{"an ignored file during a rebase (review reproduction 2)", func(r *resetRepo) (string, string) {
			// The task's tip tracks data; the rebase base deleted it and
			// ignores it; a person then made a new data with its own notes.
			r.commit(r.wt, "data", "the task's data\n")
			if err := os.WriteFile(filepath.Join(r.ws, ".gitignore"), []byte("data\n"), 0o644); err != nil {
				r.t.Fatal(err)
			}
			r.git(r.ws, "add", ".gitignore")
			r.git(r.ws, "commit", "-q", "-m", "ignore data")
			r.conflictingRebase()
			r.write("data", "unique content\n")
			return r.wt, r.rel
		}, func(r *resetRepo) {
			r.inProgress("rebase-merge")
			r.holds("data", "unique content\n")
		}, "rebase-merge"},
		{"an untracked file where the head tracks one", func(r *resetRepo) (string, string) {
			r.git(r.wt, "rm", "-q", "calc.txt")
			r.git(r.wt, "commit", "-q", "-m", "drop calc")
			r.write("calc.txt", "unique notes\n")
			return r.wt, r.rel
		}, func(r *resetRepo) { r.holds("calc.txt", "unique notes\n") }, "not the accepted head"},
		{"an untracked file whose name porcelain quotes (review reproduction 1)", func(r *resetRepo) (string, string) {
			r.git(r.wt, "reset", "-q", "--hard", r.base)
			r.accepted = r.commit(r.wt, "my notes", "in the head\n")
			r.git(r.wt, "rm", "-q", "my notes")
			r.git(r.wt, "commit", "-q", "-m", "drop my notes")
			r.write("my notes", "a person's notes\n")
			return r.wt, r.rel
		}, func(r *resetRepo) { r.holds("my notes", "a person's notes\n") }, "not the accepted head"},
		{"an untracked file where the head has a directory", func(r *resetRepo) (string, string) {
			r.git(r.wt, "reset", "-q", "--hard", r.base)
			r.write("dir/x.txt", "in the head\n")
			r.git(r.wt, "add", "dir/x.txt")
			r.git(r.wt, "commit", "-q", "-m", "dir")
			r.accepted = r.git(r.wt, "rev-parse", "HEAD")
			r.git(r.wt, "rm", "-q", "-r", "dir")
			r.git(r.wt, "commit", "-q", "-m", "drop dir")
			r.write("dir", "a file now\n")
			return r.wt, r.rel
		}, func(r *resetRepo) { r.holds("dir", "a file now\n") }, "not the accepted head"},
		{"an ignored file where the head tracks one", func(r *resetRepo) (string, string) {
			r.git(r.wt, "rm", "-q", "calc.txt")
			r.write(".gitignore", "calc.txt\n")
			r.git(r.wt, "add", ".gitignore")
			r.git(r.wt, "commit", "-q", "-m", "ignore calc")
			r.write("calc.txt", "local cache\n")
			return r.wt, r.rel
		}, func(r *resetRepo) { r.holds("calc.txt", "local cache\n") }, "not the accepted head"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newResetRepo(t)
			r.t = t
			dir, wt := c.setup(r)
			refs := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)")
			headBefore := r.git(r.wt, "rev-parse", "HEAD")
			code, out := r.reset(dir, wt)
			if code == 0 || !strings.Contains(out, "rebase-reset: ") || !strings.Contains(out, c.cause) || !strings.Contains(out, "nothing was changed") {
				t.Fatalf("exit %d, want a refusal naming %q: %s", code, c.cause, out)
			}
			if after := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)"); after != refs {
				t.Errorf("refs changed:\n%s\n->\n%s", refs, after)
			}
			if h := r.git(r.wt, "rev-parse", "HEAD"); h != headBefore {
				t.Errorf("HEAD moved: %s -> %s", headBefore, h)
			}
			c.check(r)
		})
	}
}

// gitWrapper puts a git on PATH that, the first time its arguments hold
// trigger, first runs the shell snippet before (with $REAL the real git), so
// a concurrent write lands at a fixed point of the script. It returns the
// environment to run the script with.
func gitWrapper(t *testing.T, trigger, before string) []string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	mark := filepath.Join(t.TempDir(), "fired")
	script := "#!/bin/sh\nREAL=" + real + "\ncase \" $* \" in *\" " + trigger + " \"*) if [ ! -e " + mark + " ]; then : > " + mark + "; " + before + "; fi ;; esac\nexec \"$REAL\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
}

// A commit made in the worktree while the check runs is never lost: the check
// moves nothing, so the commit stays on task-t1 and the check refuses or the
// next one does.
func TestRebaseResetLosesNoConcurrentCommit(t *testing.T) {
	r := newResetRepo(t)
	code, out := r.reset(r.wt, r.rel, gitWrapper(t, "status", `"$REAL" commit -q --allow-empty -m concurrent`)...)
	tip := r.git(r.wt, "rev-parse", "task-t1")
	if r.git(r.wt, "log", "-1", "--format=%s", tip) != "concurrent" {
		t.Fatalf("the concurrent commit is not on task-t1 (exit %d: %s)", code, out)
	}
	if code == 0 {
		t.Fatalf("the check passed with task-t1 past the accepted head: %s", out)
	}
	if !strings.Contains(out, "concurrent") {
		t.Errorf("the refusal does not name the concurrent commit: %s", out)
	}
}

// cleanup runs the script as RebaseCleanup does: with the cause file as $5
// and the blocked cause on stdin. It returns the exit code, the output and
// the cause file's path.
func (r *resetRepo) cleanup(dir, wt, cause string) (int, string, string) {
	r.t.Helper()
	file := filepath.Join(r.t.TempDir(), "records", "task-t1-rebase-blocked.txt")
	cmd := exec.Command("bash", "-c", taskRebaseResetScript, "rebase-reset", wt, r.ws, "task-t1", r.accepted, file, resetMark)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(cause)
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out), file
	} else if err != nil {
		r.t.Fatal(err)
	}
	return 0, string(out), file
}

// RebaseCleanup repairs what a failed attempt left in the task worktree: it
// ends an operation in progress, keeps commits the accepted head lacks under
// a task-t1-prev-rebase branch, and puts task-t1 back at the accepted head,
// clean. Nothing outside the task's own refs moves, and an untracked file
// stays.
func TestRebaseCleanupRepairsTheTaskWorktree(t *testing.T) {
	cases := []struct {
		name  string
		setup func(r *resetRepo)
		kept  []string // subjects of the commits kept under task-t1-prev-rebase, -2, ...
		did   string
	}{
		{"already clean at the accepted head", func(r *resetRepo) {}, nil, ""},
		{"the attempt's rebase left in progress", func(r *resetRepo) { r.conflictingRebase() }, nil, "ended a rebase in progress"},
		{"a rebase left in progress with a staged resolution", func(r *resetRepo) {
			r.conflictingRebase()
			r.write("calc.txt", "half a resolution\n")
			r.git(r.wt, "add", "calc.txt")
		}, nil, "ended a rebase in progress"},
		{"incomplete rebase metadata", func(r *resetRepo) {
			gd := r.git(r.wt, "rev-parse", "--absolute-git-dir")
			if err := os.MkdirAll(filepath.Join(gd, "rebase-merge"), 0o755); err != nil {
				r.t.Fatal(err)
			}
		}, nil, "ended a rebase in progress"},
		{"a merge in progress", func(r *resetRepo) {
			r.commit(r.ws, "calc.txt", "uno\n")
			if out, err := exec.Command("git", "-C", r.wt, "merge", "integ").CombinedOutput(); err == nil {
				r.t.Fatalf("the merge did not conflict: %s", out)
			}
		}, nil, "ended a merge in progress"},
		{"a finished rebase the attempt did not report", func(r *resetRepo) {
			r.commit(r.ws, "other.txt", "moved on\n")
			r.git(r.wt, "rebase", "-q", "integ")
		}, []string{"calc.txt"}, "kept "},
		{"a commit after the accepted head and a tracked edit", func(r *resetRepo) {
			r.commit(r.wt, "later.txt", "later\n")
			r.write("calc.txt", "an unfinished edit\n")
		}, []string{"later.txt"}, "put task-t1 back at the accepted head"},
		{"uncommitted tracked and staged changes", func(r *resetRepo) {
			r.write("calc.txt", "an unfinished edit\n")
			r.write("new.txt", "staged\n")
			r.git(r.wt, "add", "new.txt")
		}, nil, "put task-t1 back at the accepted head"},
		{"a detached HEAD holding a commit", func(r *resetRepo) {
			r.git(r.wt, "checkout", "-q", "--detach")
			r.commit(r.wt, "detached.txt", "made detached\n")
		}, []string{"detached.txt"}, "kept "},
		{"another branch checked out", func(r *resetRepo) { r.git(r.wt, "switch", "-q", "-c", "mine") }, nil, "put task-t1 back at the accepted head"},
		{"an earlier kept tip takes the next free name", func(r *resetRepo) {
			r.git(r.ws, "branch", "task-t1-prev-rebase", r.base)
			r.commit(r.wt, "later.txt", "later\n")
		}, []string{"calc.txt", "later.txt"}, "as task-t1-prev-rebase-2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newResetRepo(t)
			r.t = t
			r.write("scratch.txt", "the agent's scratch\n")
			c.setup(r)
			integ := r.git(r.ws, "rev-parse", "integ")
			code, out, _ := r.cleanup(r.wt, r.rel, "")
			if code != 0 || !strings.Contains(out, "at the accepted head, clean") || !strings.Contains(out, c.did) {
				t.Fatalf("exit %d, want a pass that says %q: %s", code, c.did, out)
			}
			if (c.did == "") != !strings.Contains(out, "repaired:") {
				t.Errorf("output %q: repaired is named only when something was", out)
			}
			r.atAccepted(c.name)
			gd := r.git(r.wt, "rev-parse", "--absolute-git-dir")
			for _, op := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD"} {
				if fileExists(filepath.Join(gd, op)) {
					t.Errorf("%s is still in progress", op)
				}
			}
			r.holds("scratch.txt", "the agent's scratch\n")
			if got := r.git(r.ws, "rev-parse", "integ"); got != integ {
				t.Errorf("the integration branch moved: %s -> %s", integ, got)
			}
			var kept []string
			for _, ref := range strings.Fields(r.git(r.ws, "for-each-ref", "--format=%(refname:short)", "refs/heads/task-t1-prev-*")) {
				kept = append(kept, r.git(r.ws, "log", "-1", "--format=%s", ref))
			}
			if !slices.Equal(kept, c.kept) {
				t.Errorf("kept commits %q, want %q", kept, c.kept)
			}
			// A second cleanup finds nothing to repair and keeps nothing twice.
			if code, out, _ := r.cleanup(r.wt, r.rel, ""); code != 0 || strings.Contains(out, "repaired:") {
				t.Errorf("second cleanup: exit %d: %s", code, out)
			}
		})
	}
}

// The cleanup repairs only the registered task worktree of the run: anywhere
// else it refuses and changes nothing, as the first-entry check does.
func TestRebaseCleanupRefusesOutsideTheTaskWorktree(t *testing.T) {
	r := newResetRepo(t)
	sub := filepath.Join(r.ws, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	r.commit(r.wt, "later.txt", "later\n")
	refs := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)")
	code, out, _ := r.cleanup(sub, "sub", "")
	if code == 0 || !strings.Contains(out, "not the task worktree") || !strings.Contains(out, "nothing was changed") {
		t.Fatalf("exit %d, want a refusal: %s", code, out)
	}
	if after := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)"); after != refs {
		t.Errorf("refs changed:\n%s\n->\n%s", refs, after)
	}
	if br := r.git(r.ws, "symbolic-ref", "--short", "HEAD"); br != "integ" {
		t.Errorf("the main checkout moved to %s", br)
	}
}

// The cleanup keeps a blocked Rebase's cause for the Blocker, and clears it
// when the attempt failed without one.
func TestRebaseCleanupKeepsTheBlockedCause(t *testing.T) {
	r := newResetRepo(t)
	code, out, file := r.cleanup(r.wt, r.rel, "BLOCKED_CONFLICT: calc.txt: both sides rewrite line one\nneeds: which side wins")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "BLOCKED_CONFLICT: calc.txt: both sides rewrite line one\nneeds: which side wins\n" {
		t.Errorf("cause file holds %q (%v)", b, err)
	}
	cmd := exec.Command("bash", "-c", taskRebaseResetScript, "rebase-reset", r.rel, r.ws, "task-t1", r.accepted, file, resetMark)
	cmd.Dir = r.wt
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cleanup without a cause: %v: %s", err, out)
	}
	if fileExists(file) {
		t.Error("the cause of an earlier blocked attempt was left for a failed one")
	}
}

// replaceTaskWorktree moves the task worktree away and registers a different
// worktree, on branch other, at the task path: the path is a registered
// worktree of the run repository, but not the one the run cut.
func (r *resetRepo) replaceTaskWorktree() {
	r.t.Helper()
	moved := filepath.Join(r.ws, ".worktrees/moved")
	r.git(r.ws, "worktree", "move", r.wt, moved)
	r.git(moved, "checkout", "-q", "--detach") // task-t1 is free to be checked out elsewhere
	r.git(r.ws, "worktree", "add", "-q", "-b", "other", r.wt, r.base)
}

// The cleanup repairs only the worktree the run cut for the task. A different
// worktree registered at the task path (the task's was moved away) carries no
// mark, so it gets the strict check and no repair: the cleanup refuses, and
// its branch, refs and uncommitted edit stay.
func TestRebaseCleanupRefusesAReplacedWorktree(t *testing.T) {
	r := newResetRepo(t)
	r.replaceTaskWorktree()
	r.write("calc.txt", "a person's edit\n")
	refs := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)")
	code, out, _ := r.cleanup(r.wt, r.rel, "")
	if code == 0 || !strings.Contains(out, "not task-t1") || !strings.Contains(out, "nothing was changed") || strings.Contains(out, "repaired:") {
		t.Errorf("exit %d, want the strict check's refusal and no repair: %s", code, out)
	}
	r.holds("calc.txt", "a person's edit\n")
	if br := r.git(r.wt, "symbolic-ref", "--short", "HEAD"); br != "other" {
		t.Errorf("the replacement worktree was switched to %s", br)
	}
	if after := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)"); after != refs {
		t.Errorf("refs changed:\n%s\n->\n%s", refs, after)
	}
}

// Close's removal leaves a worktree that is not the one the run cut, even a
// clean one git would remove.
func TestTaskWorktreeRemoveLeavesAReplacedWorktree(t *testing.T) {
	r := newResetRepo(t)
	r.replaceTaskWorktree()
	out, err := r.remove()
	if err != nil {
		t.Fatalf("the removal failed: %v: %s", err, out)
	}
	if !fileExists(r.wt) || !strings.Contains(out, "kept ") {
		t.Errorf("the replacement worktree was removed, or not reported kept: %s", out)
	}
}

// A rebase that stopped after replaying a commit holds that commit only on
// its detached HEAD: ending the rebase would lose it. The cleanup keeps it
// under a prev branch first.
func TestRebaseCleanupKeepsCommitsOfARebaseInProgress(t *testing.T) {
	r := newResetRepo(t)
	// The task: first.txt, then the calc.txt change that will conflict.
	r.git(r.wt, "reset", "-q", "--hard", r.base)
	r.commit(r.wt, "first.txt", "replays cleanly\n")
	r.accepted = r.commit(r.wt, "calc.txt", "ONE\n")
	r.conflictingRebase()
	replayed := r.git(r.wt, "rev-parse", "HEAD")
	if replayed == r.git(r.ws, "rev-parse", "integ") || r.git(r.wt, "log", "-1", "--format=%s", replayed) != "first.txt" {
		t.Fatalf("the rebase did not stop after replaying first.txt: HEAD %s", replayed)
	}
	code, out, _ := r.cleanup(r.wt, r.rel, "")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	r.atAccepted("after the cleanup")
	if got := r.git(r.ws, "for-each-ref", "--contains", replayed, "--format=%(refname:short)", "refs/heads/task-t1-prev-*"); got != "task-t1-prev-rebase" {
		t.Errorf("the replayed commit %s is on %q, want task-t1-prev-rebase: %s", replayed, got, out)
	}
}

// A rebase that stopped on its first commit replayed nothing: its detached
// HEAD is the integration tip, which the cleanup does not keep a branch for.
func TestRebaseCleanupKeepsNoBranchForTheIntegrationTip(t *testing.T) {
	r := newResetRepo(t)
	r.conflictingRebase()
	if code, out, _ := r.cleanup(r.wt, r.rel, ""); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got := r.git(r.ws, "for-each-ref", "--format=%(refname:short)", "refs/heads/task-t1-prev-*"); got != "" {
		t.Errorf("kept %q for a rebase that replayed nothing", got)
	}
}

// A task worktree that was never marked (cut before the mark existed: a run
// adopted or rewound onto this definition) gets the strict check RebaseReset
// makes and no repair: the cleanup passes it only when it is already the clean
// task branch at the accepted head, and otherwise refuses with the cause,
// touching nothing. A worktree marked for another run or another task is
// refused outright, clean or not. Close's removal keeps both.
func TestUnmarkedTaskWorktreeIsLeftAlone(t *testing.T) {
	cases := []struct {
		name  string
		mark  string // the mark file's content; "" removes the file
		setup func(r *resetRepo)
		check func(r *resetRepo)
		cause string // "" when the cleanup passes
	}{
		{"never marked, clean at the accepted head", "", func(r *resetRepo) {}, func(r *resetRepo) {}, ""},
		{"never marked, a tracked edit", "", func(r *resetRepo) { r.write("calc.txt", "an unfinished edit\n") },
			func(r *resetRepo) { r.holds("calc.txt", "an unfinished edit\n") }, "tracked or staged changes"},
		{"never marked, a rebase in progress", "", func(r *resetRepo) { r.conflictingRebase() },
			func(r *resetRepo) { r.inProgress("rebase-merge") }, "rebase-merge"},
		{"never marked, a tip past the accepted head", "", func(r *resetRepo) { r.commit(r.wt, "later.txt", "later\n") },
			func(r *resetRepo) { r.holds("later.txt", "later\n") }, "not the accepted head"},
		{"never marked, another branch checked out", "", func(r *resetRepo) { r.git(r.wt, "switch", "-q", "-c", "mine") },
			func(r *resetRepo) {
				if br := r.git(r.wt, "symbolic-ref", "--short", "HEAD"); br != "mine" {
					r.t.Errorf("switched to %s", br)
				}
			}, "not task-t1"},
		{"marked for another run, clean", "run0/t1\n", func(r *resetRepo) {}, func(r *resetRepo) {}, "not the worktree this run cut"},
		{"marked for another task, clean", "run1/t2\n", func(r *resetRepo) {}, func(r *resetRepo) {}, "not the worktree this run cut"},
		{"marked for another run, a tracked edit", "run0/t1\n", func(r *resetRepo) { r.write("calc.txt", "an unfinished edit\n") },
			func(r *resetRepo) { r.holds("calc.txt", "an unfinished edit\n") }, "not the worktree this run cut"},
		{"an empty mark, clean", "\n", func(r *resetRepo) {}, func(r *resetRepo) {}, "not the worktree this run cut"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newResetRepo(t)
			r.t = t
			markFile := filepath.Join(r.git(r.wt, "rev-parse", "--absolute-git-dir"), taskWorktreeMarkFile)
			if err := os.Remove(markFile); err != nil {
				t.Fatal(err)
			}
			if c.mark != "" {
				if err := os.WriteFile(markFile, []byte(c.mark), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			c.setup(r)
			refs := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)")
			head := r.git(r.wt, "rev-parse", "HEAD")
			code, out, file := r.cleanup(r.wt, r.rel, "BLOCKED_CONFLICT: calc.txt")
			if strings.Contains(out, "repaired:") {
				t.Errorf("the cleanup repaired a worktree that is not marked as the run's: %s", out)
			}
			if after := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)"); after != refs {
				t.Errorf("refs changed:\n%s\n->\n%s", refs, after)
			}
			if h := r.git(r.wt, "rev-parse", "HEAD"); h != head {
				t.Errorf("HEAD moved: %s -> %s", head, h)
			}
			c.check(r)
			b, _ := os.ReadFile(file)
			if c.cause == "" {
				if code != 0 || !strings.Contains(out, "at the accepted head, clean") {
					t.Errorf("exit %d, want the strict check to pass: %s", code, out)
				}
				r.atAccepted(c.name)
				if string(b) != "BLOCKED_CONFLICT: calc.txt\n" {
					t.Errorf("cause file holds %q, want the agent's cause alone", b)
				}
			} else {
				if code == 0 || !strings.Contains(out, c.cause) || !strings.Contains(out, "nothing was changed") {
					t.Errorf("exit %d, want a refusal naming %q: %s", code, c.cause, out)
				}
				if !strings.HasPrefix(string(b), "BLOCKED_CONFLICT: calc.txt\n") || !strings.Contains(string(b), c.cause) {
					t.Errorf("cause file holds %q, want the agent's cause and then the refusal", b)
				}
			}
			if out, err := r.remove(); err != nil || !fileExists(r.wt) || !strings.Contains(out, "kept ") {
				t.Errorf("the removal did not keep the worktree (%v): %s", err, out)
			}
		})
	}
}

// The mark goes only into the git directory of the worktree the script itself
// cut: never the main checkout's, never a worktree marked for another task,
// never the run's own on another branch, and never onto a plain directory.
func TestTaskWorktreeMarkRefusesWhatTheEdgeDidNotCut(t *testing.T) {
	r := newResetRepo(t)
	if err := os.MkdirAll(filepath.Join(r.ws, ".worktrees/plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	refs := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)")
	for name, tc := range map[string]struct{ wt, br, mark string }{
		"the main checkout":               {".", "integ", "run9/t9"},
		"marked for another task":         {r.rel, "task-t1", "run9/t9"},
		"the run's own on another branch": {r.rel, "task-t2", resetMark},
		"a plain directory":               {".worktrees/plain", "task-t9", "run9/t9"},
	} {
		cmd := exec.Command("bash", "-c", taskWorktreeMarkScript, "task-worktree-mark", tc.wt, r.ws, tc.br, r.base, tc.mark)
		cmd.Dir = r.ws
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "nothing was cut or marked") {
			t.Errorf("%s: not refused (%v): %s", name, err, out)
		}
	}
	if after := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)"); after != refs {
		t.Errorf("refs changed:\n%s\n->\n%s", refs, after)
	}
	if fileExists(filepath.Join(r.ws, ".git", taskWorktreeMarkFile)) {
		t.Error("the main checkout's git directory was marked")
	}
	if b, _ := os.ReadFile(filepath.Join(r.git(r.wt, "rev-parse", "--absolute-git-dir"), taskWorktreeMarkFile)); string(b) != resetMark+"\n" {
		t.Errorf("the task worktree's mark is %q, want %q", b, resetMark)
	}
}

// replayMark runs the edge's mark effect again, as a resumed run does when
// the effect was pending.
func (r *resetRepo) replayMark() (string, error) {
	cmd := exec.Command("bash", "-c", taskWorktreeMarkScript, "task-worktree-mark", r.rel, r.ws, "task-t1", r.base, resetMark)
	cmd.Dir = r.ws
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// markOf is the mark in the git directory of the worktree at the task path,
// "" when there is none.
func (r *resetRepo) markOf() string {
	b, _ := os.ReadFile(filepath.Join(r.git(r.wt, "rev-parse", "--absolute-git-dir"), taskWorktreeMarkFile))
	return string(b)
}

// replaceOnTaskBranch moves the task worktree away and registers another one
// at the task path with the task branch checked out, carrying mark ("" for
// none) and an uncommitted tracked edit.
func (r *resetRepo) replaceOnTaskBranch(mark string) {
	r.t.Helper()
	moved := filepath.Join(r.ws, ".worktrees/moved")
	r.git(r.ws, "worktree", "move", r.wt, moved)
	r.git(moved, "checkout", "-q", "--detach")
	r.git(r.ws, "worktree", "add", "-q", r.wt, "task-t1")
	if mark != "" {
		if err := os.WriteFile(filepath.Join(r.git(r.wt, "rev-parse", "--absolute-git-dir"), taskWorktreeMarkFile), []byte(mark), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.write("calc.txt", "a person's edit\n")
}

// The mark effect replayed on a resumed run never takes over a registration
// that is someone else's. The task's worktree was moved away and another one
// registered at its path, on the task branch, with a foreign mark and an
// uncommitted edit: the replay leaves the foreign mark, so the cleanup keeps
// refusing and the edit stays.
func TestReplayedMarkLeavesAForeignMark(t *testing.T) {
	r := newResetRepo(t)
	r.replaceOnTaskBranch("run0/t1\n")
	if code, out, _ := r.cleanup(r.wt, r.rel, ""); code == 0 {
		t.Fatalf("the cleanup accepted a worktree marked for another run: %s", out)
	}
	out, err := r.replayMark()
	if err == nil {
		t.Errorf("the replayed mark succeeded on a registration with a foreign mark: %s", out)
	}
	if got := r.markOf(); got != "run0/t1\n" {
		t.Errorf("the foreign mark was rewritten to %q", got)
	}
	code, out, _ := r.cleanup(r.wt, r.rel, "")
	if code == 0 || !strings.Contains(out, "not the worktree this run cut") {
		t.Errorf("after the replayed mark the cleanup exit %d, want it still refused: %s", code, out)
	}
	r.holds("calc.txt", "a person's edit\n")
}

// The mark effect replayed on the worktree the run cut and marked is a no-op
// success.
func TestReplayedMarkOnTheRunsOwnWorktreeIsANoOp(t *testing.T) {
	r := newResetRepo(t)
	r.write("calc.txt", "work in progress\n")
	refs := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)")
	if out, err := r.replayMark(); err != nil {
		t.Fatalf("the replayed mark failed on the run's own worktree: %v: %s", err, out)
	}
	if got := r.markOf(); got != resetMark+"\n" {
		t.Errorf("the mark is %q, want %q", got, resetMark)
	}
	r.holds("calc.txt", "work in progress\n")
	if after := r.git(r.ws, "for-each-ref", "--format=%(refname) %(objectname)"); after != refs {
		t.Errorf("refs changed:\n%s\n->\n%s", refs, after)
	}
}

// The mark effect replayed on an unmarked worktree the run did not cut (it
// sits at the task path on the task branch) refuses and marks nothing: the
// worktree stays never-marked, and the cleanup gives it the strict check only.
func TestReplayedMarkRefusesAnUnmarkedWorktreeItDidNotCut(t *testing.T) {
	r := newResetRepo(t)
	r.replaceOnTaskBranch("")
	out, err := r.replayMark()
	if err == nil {
		t.Errorf("the replayed mark succeeded on a worktree the run did not cut: %s", out)
	}
	if got := r.markOf(); got != "" {
		t.Errorf("the worktree was marked %q", got)
	}
	code, out, _ := r.cleanup(r.wt, r.rel, "")
	if code == 0 || !strings.Contains(out, "tracked or staged changes") || strings.Contains(out, "repaired:") {
		t.Errorf("cleanup exit %d, want the strict check's refusal and no repair: %s", code, out)
	}
	r.holds("calc.txt", "a person's edit\n")
}
