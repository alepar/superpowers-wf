package tinycalc_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The offline tier of the entries besides superauto (TestOfflineSuperAuto runs
// that one): superdesign, then supercode on the epic it filed in the same
// worktree, then superroast of the branch they built, each a run of its own
// in one fixture repo, answered by the tinycalc oracle. The params are the
// ones `./super run` derives, spelled out: the engine derives nothing (the
// CLI does, see cmd/super).

// entryParams are the params shared by the three runs: slug tinycalc keeps
// every run on the integration worktree the oracle knows.
func entryParams(kv ...string) map[string]string {
	p := map[string]string{"slug": "tinycalc", "runTag": "t1", "tools": "subagents",
		"repo": ".", "base": "main",
		// Finish's upstream-feedback hook reads these two.
		"skillVersion": "6.8", "upstream-repo": "offline/none"}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i]] = kv[i+1]
	}
	return p
}

// settled is the result of the child Sub state settled in r.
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

func TestOfflineEntries(t *testing.T) {
	root := skillsRoot(t)
	table := oracle.TinyCalc(tinycalc.Expectation)
	dir := fixtureRepo(t)
	state := func(entry string) string { return filepath.Join(dir, ".workflow", entry) }

	design := driveDef(t, table, dir, state(superauto.EntrySuperDesign), superauto.SuperDesign(), root,
		entryParams("goal", tinycalc.Idea()))
	ended(t, design, "Ready")
	var dr superauto.DesignResult
	settled(t, design, "Design", &dr)
	if dr.EpicID == "" {
		t.Fatal("superdesign settled with no epic id")
	}

	code := driveDef(t, table, dir, state(superauto.EntrySuperCode), superauto.SuperCode(), root,
		entryParams("epic", dr.EpicID, "goal", "Execute epic "+dr.EpicID, superauto.SuiteParam, "go test ./..."))
	ended(t, code, "Drained")
	var cr superauto.CodeResult
	settled(t, code, "Code", &cr)
	if cr.Outcome != superauto.CodeDrainedOutcome {
		t.Errorf("supercode outcome %q, want %q", cr.Outcome, superauto.CodeDrainedOutcome)
	}

	// The roast reviews the code alone: super-auto/tinycalc also holds the
	// design and run records, which a standalone round cannot vouch for.
	target := codeOnlyRange(t, dir, "super-auto/tinycalc")
	roast := driveDef(t, table, dir, state(superauto.EntrySuperRoast), superauto.SuperRoast(), root,
		entryParams("slug", "tinycalc-roast", "mode", "pr", "target", target))
	ended(t, roast, "Converged", "NotConverged")
	var rr superauto.RoastResult
	settled(t, roast, "Roast", &rr)
	// A standalone PR round derives readiness from the range's diff (the fixture
	// range holds no run records): readiness is complete, so the only thing
	// between this round and Converged is that it is round 1 (invariant 10).
	if cov := roastCoverage(t, roast); !cov.ReadinessComplete {
		t.Errorf("superroast pr readiness incomplete: %+v", cov)
	}
	if rr.Report.Path == "" {
		t.Error("superroast settled with no report")
	}
}

// roastCoverage is the RoastRouteCoverage result the roast child computed in r.
func roastCoverage(t *testing.T, r evalRun) superauto.RoastCoverage {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		var d struct{ Output superauto.RoastCoverage }
		if rec.Kind == wf.JournalAccepted && rec.State == "RoastRouteCoverage" && json.Unmarshal(rec.Data, &d) == nil {
			return d.Output
		}
	}
	t.Fatalf("no RoastRouteCoverage result in %s", r.run)
	return superauto.RoastCoverage{}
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
