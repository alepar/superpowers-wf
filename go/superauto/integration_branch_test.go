package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestIntegrationDetachBeforeMergeAndFinish(t *testing.T) {
	t.Parallel()
	const branch = "super-auto/demo"
	const ref = "refs/heads/" + branch
	repo := gitRepo(t, "main")
	gitT(t, repo, "config", "user.name", "Test")
	gitT(t, repo, "config", "user.email", "test@example.com")
	wt := filepath.Join(t.TempDir(), "integration")
	task := filepath.Join(t.TempDir(), "task")
	gitT(t, repo, "worktree", "add", "-b", branch, wt, "HEAD")
	gitT(t, repo, "worktree", "add", "-b", "task-K1", task, "HEAD")
	gitT(t, task, "commit", "--allow-empty", "-m", "task change")
	taskHead := gitT(t, task, "rev-parse", "HEAD")
	firstTip := gitT(t, wt, "rev-parse", "HEAD")
	gitT(t, wt, "switch", "--detach", firstTip)

	attach := func() (string, error) {
		cmd := exec.Command("bash", "-c", integrationAttachScript, "integration-attach", branch)
		cmd.Dir = wt
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := attach()
	if err != nil || !strings.Contains(out, "reattached integration checkout to "+ref+" at "+firstTip) {
		t.Fatalf("reattach at the branch tip: %v, %s", err, out)
	}
	rt := git.Runtime(git.Config{})
	merge := integrationMerge(wf.KeyOf("merge", "K1", taskHead), wt, taskHead, "task-K1", branch)
	if _, err := rt.Apply(repo, merge); err != nil {
		t.Fatal(err)
	}
	tip := gitT(t, wt, "rev-parse", "HEAD")
	if onBranch := gitT(t, wt, "rev-parse", ref); onBranch != tip || tip == firstTip {
		t.Fatalf("detached replay did not advance the configured branch: HEAD=%s branch=%s", tip, onBranch)
	}
	gitT(t, wt, "merge-base", "--is-ancestor", taskHead, ref)
	gitT(t, wt, "merge-base", "--is-ancestor", tip, ref)

	gitT(t, wt, "switch", "--detach", tip)
	gitT(t, wt, "commit", "--allow-empty", "-m", "detached work")
	diverged := gitT(t, wt, "rev-parse", "HEAD")
	out, err = attach()
	if err == nil || !strings.Contains(out, diverged) || !strings.Contains(out, tip) {
		t.Fatalf("divergent detach must report both tips: %v, %s", err, out)
	}
	if _, err := rt.Apply(repo, merge); err == nil {
		t.Fatal("native merge accepted the detached checkout")
	}
	if got := gitT(t, wt, "rev-parse", "HEAD", ref); got != diverged+"\n"+tip {
		t.Fatalf("divergent refusal moved the checkout or branch: %q", got)
	}

	// Exercise the real Finish route with the outcomes from this checkout.
	// The Finish fixture calls its reported SHA abc123; it deliberately fakes
	// the unrelated report, suite receipts, and coordinator delivery.
	for _, tc := range []struct {
		name, sha, terminal string
		send                bool
	}{
		{"reattached merge", tip, "finishHHandedOff", true},
		{"divergent detach", diverged, "finishHStalled", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := gitT(t, wt, "rev-parse", ref)
			if observed == tc.sha {
				observed = "abc123"
			}
			assets := skillsRootDir(t)
			params := finishParams(t)
			params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
			w := finishWorld(assets)
			wftest.Set(w, git.RevParse("/wt", ref), observed)
			tr := runFinish(t, w, params, assets, false, wftest.Resume())
			_, msg, _ := handoffApplied(w)
			if tr.Terminal() != tc.terminal || (msg != "") != tc.send {
				t.Fatalf("Finish terminal=%q handoff=%q; route %v", tr.Terminal(), msg, tr.Route())
			}
		})
	}
}

func TestIntegrationReattachRefusesAConcurrentDetachedCommit(t *testing.T) {
	t.Parallel()
	const branch = "super-auto/demo"
	repo := gitRepo(t, "main")
	gitT(t, repo, "branch", branch, "HEAD")
	tip := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "switch", "--detach", tip)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	wrapper := filepath.Join(bin, "git")
	writeFile(t, wrapper, `#!/bin/bash
set -eu
case "$1" in
switch|update-ref)
  "$REAL_GIT" -c user.name=Concurrent -c user.email=concurrent@example.com commit --allow-empty -m concurrent >/dev/null
  ;;
esac
exec "$REAL_GIT" "$@"
`)
	if err := os.Chmod(wrapper, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", integrationAttachScript, "integration-attach", branch)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "REAL_GIT="+realGit)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("reattachment raced a detached commit but reported success: %s", out)
	}
	if head := gitT(t, repo, "rev-parse", "HEAD"); head == tip || gitT(t, repo, "rev-parse", "refs/heads/"+branch) != tip {
		t.Fatalf("refusal did not preserve the detached commit and original branch: HEAD=%s, original=%s, %s", head, tip, out)
	}
}
