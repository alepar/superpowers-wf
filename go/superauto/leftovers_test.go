package superauto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func leftovers(t *testing.T, repo, wt, branch, base, prev string) {
	t.Helper()
	cmd := exec.Command("bash", "-c", taskLeftoversScript, "task-leftovers", wt, branch, base, prev, repo)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("task-leftovers: %v\n%s", err, out)
	}
}

// Section C3: a task worktree and branch left by a predecessor run are not
// trusted. The worktree is removed; a branch with commits not in the task base
// is kept under the prev ref, one without is deleted; the cut that follows
// starts from the current tip.
func TestTaskLeftoversAreSetAside(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	gitT(t, repo, "commit", "-q", "--allow-empty", "-m", "base")
	base := gitT(t, repo, "rev-parse", "HEAD")

	// A branch with its own commit, checked out in a dirty worktree.
	wt := filepath.Join(repo, ".worktrees", "t1")
	gitT(t, repo, "worktree", "add", "-q", "-b", "task-t1", wt, base)
	gitT(t, wt, "commit", "-q", "--allow-empty", "-m", "earlier work")
	work := gitT(t, wt, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(wt, "partial.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	leftovers(t, repo, wt, "task-t1", base, "task-t1-prev-r2")
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("the leftover worktree %s survives", wt)
	}
	if got := gitT(t, repo, "rev-parse", "task-t1-prev-r2"); got != work {
		t.Errorf("prev ref = %s, want the earlier work %s", got, work)
	}
	if out := gitT(t, repo, "branch", "--list", "task-t1"); out != "" {
		t.Errorf("task-t1 survives: %q", out)
	}

	// A branch with nothing beyond the base is deleted, keeping no prev ref.
	gitT(t, repo, "branch", "task-t2", base)
	leftovers(t, repo, filepath.Join(repo, ".worktrees", "t2"), "task-t2", base, "task-t2-prev-r2")
	if out := gitT(t, repo, "branch", "--list", "task-t2*"); out != "" {
		t.Errorf("a branch with no work of its own left %q", out)
	}

	// No branch: nothing to do.
	leftovers(t, repo, filepath.Join(repo, ".worktrees", "t3"), "task-t3", base, "task-t3-prev-r2")

	// A second set-aside never overwrites the first prev ref.
	gitT(t, repo, "branch", "task-t1", base)
	gitT(t, repo, "branch", "-f", "task-t1", work)
	leftovers(t, repo, wt, "task-t1", base, "task-t1-prev-r2")
	if got := gitT(t, repo, "rev-parse", "task-t1-prev-r2-2"); got != work {
		t.Errorf("second prev ref = %s, want %s next to the first", got, work)
	}

	// A branch checked out somewhere other than the task worktree is refused.
	other := filepath.Join(repo, ".worktrees", "elsewhere")
	gitT(t, repo, "worktree", "add", "-q", "-b", "task-t4", other, base)
	cmd := exec.Command("bash", "-c", taskLeftoversScript, "task-leftovers", filepath.Join(repo, ".worktrees", "t4"), "task-t4", base, "task-t4-prev-r2", repo)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "checked out at") {
		t.Errorf("a branch checked out elsewhere was not refused: %v %s", err, out)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("the other worktree was removed: %v", err)
	}
	// A worktree at the task path on another branch is the task's leftover
	// too: removed, so the cut can take the path.
	t5 := filepath.Join(repo, ".worktrees", "t5")
	gitT(t, repo, "worktree", "add", "-q", "-b", "stray", t5, base)
	gitT(t, repo, "branch", "task-t5", base)
	leftovers(t, repo, t5, "task-t5", base, "task-t5-prev-r2")
	if _, err := os.Stat(t5); !os.IsNotExist(err) {
		t.Errorf("a stray worktree at the task path survives")
	}
}

// The effect runs in the integration worktree, never the task worktree (which
// does not exist yet for a fresh task), and before the worktree is cut.
func TestTaskLeftoversRunsBeforeTheCutInTheWorkspace(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(taskScript(headH1)...)
	var order []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "shell" && strings.Contains(argvString(e), "task-leftovers") {
			if dir, _ := e.Args["dir"].(string); dir == "" || strings.Contains(dir, "--task-") {
				t.Errorf("task-leftovers ran in %q, want the integration worktree", dir)
			}
			order = append(order, "leftovers")
		}
		if e.Adapter == "git" && e.Op == "worktree_add" && strings.Contains(fmt.Sprint(e.Args["branch"]), "task-t1") {
			order = append(order, "cut")
		}
	}
	if strings.Join(order, ",") != "leftovers,cut" {
		t.Errorf("effects %v, want task-leftovers then the worktree cut", order)
	}
}
