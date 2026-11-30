package tinycalc_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
)

func entryParams(kv ...string) map[string]string {
	p := map[string]string{
		"slug":         "tinycalc",
		"runTag":       "t1",
		"tools":        "subagents",
		"repo":         ".",
		"base":         "main",
		"skillVersion": "6.8",
	}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i]] = kv[i+1]
	}
	return p
}

// settled reads the output of a child Sub state settled in r.
func settled(t *testing.T, r evalRun, state string, into any) {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		var d wf.ChildSettledData
		if rec.Kind == wf.JournalChildSettled && json.Unmarshal(rec.Data, &d) == nil && d.State == state {
			if err := wf.DecodeRunValue(recs, filepath.Join(r.stateDir, "runs", string(r.run)), d.Result, into); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no %s child settled in %s", state, r.run)
}

// accepted reads the accepted JSON output of a state in r.
func accepted(t *testing.T, r evalRun, state string, into any) {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		var d struct{ Output json.RawMessage }
		if rec.Kind == wf.JournalAccepted && rec.State == state && json.Unmarshal(rec.Data, &d) == nil {
			if err := json.Unmarshal(d.Output, into); err != nil {
				t.Fatalf("decode %s output: %v (%s)", state, err, d.Output)
			}
			return
		}
	}
	t.Fatalf("no accepted output for %s in %s", state, r.run)
}

func ended(t *testing.T, r evalRun, terminals ...string) {
	t.Helper()
	if r.err != nil {
		logTail(t, r.stateDir, r.run)
		t.Fatalf("driving %s: %v", r.run, r.err)
	}
	for _, want := range terminals {
		if r.status.Terminal == want {
			return
		}
	}
	logTail(t, r.stateDir, r.run)
	t.Fatalf("%s ended at %s (%s), want one of %v", r.run, r.status.Terminal, r.status.Outcome, terminals)
}

// TestOfflineEntries exercises the standalone superdesign, supercode, and
// superroast entries in the collapsed workflow on the scripted tinycalc fixture.
func TestOfflineEntries(t *testing.T) {
	t.Parallel()
	runs := claudeEntryRuns(t)

	design := runs[superauto.EntrySuperDesign]
	ended(t, design, "Done")
	var dp superauto.DesignPlan
	accepted(t, design, "Design", &dp)
	if dp.SpecPathString() == "" || len(dp.Tasks) == 0 {
		t.Errorf("superdesign DesignPlan missing spec or tasks: %+v", dp)
	}

	code := runs[superauto.EntrySuperCode]
	ended(t, code, "Done")
	var doc superauto.ReportDocument
	accepted(t, code, "Assess", &doc)
	if !doc.Assessment.Ready || doc.Assessment.Outcome != wf.Success {
		t.Errorf("supercode assessment not ready/success: %+v", doc.Assessment)
	}

	roast := runs[superauto.EntrySuperRoast]
	ended(t, roast, "Done")
	var rr superauto.RoastResult
	settled(t, roast, "RoastRun", &rr)
	if rr.ReportMarkdown == "" && rr.Verdict == "" {
		t.Errorf("superroast settled with empty result: %+v", rr)
	}
}

// codeOnlyRange makes branch review/code: main plus the Go files of branch as
// one commit, built with plumbing in a scratch index so the fixture's worktree
// and HEAD stay as they are. It returns the main..review/code range.
func codeOnlyRange(t *testing.T, dir, branch string) string {
	t.Helper()
	git := func(env []string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	idx := []string{"GIT_INDEX_FILE=" + filepath.Join(t.TempDir(), "index")}
	git(idx, "read-tree", "main")
	for _, f := range []string{"calc.go", "calc_test.go"} {
		git(idx, "update-index", "--add", "--cacheinfo", "100644,"+git(nil, "rev-parse", branch+":"+f)+","+f)
	}
	commit := git([]string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"},
		"commit-tree", git(idx, "write-tree"), "-p", "main", "-m", "tinycalc code")
	git(nil, "branch", "review/code", commit)
	return "main..review/code"
}
