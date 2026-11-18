package superauto

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
	r.git(r.ws, "worktree", "add", "-q", "-b", "task-t1", r.wt, r.base)
	r.accepted = r.commit(r.wt, "calc.txt", "ONE\n")
	return r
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

// Anything but the clean task branch at the accepted head is refused with
// nothing changed (refs, HEAD, files): exit 1 with the cause and the observed
// state on stderr, and the task goes to the Blocker for a person.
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
