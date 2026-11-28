package superauto

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func taskCoverageFixture() bd.Issue {
	return bd.Issue{ID: "spw-15", Type: "task", Status: bd.Closed, Description: `Some prose about a decision.
coverage-decision: {"id":"B2","authority":"supervisor decision citing S999","condition":"Windows TTY","behavior":"fallback cannot cancel","guarantees":"surface errors","status":"changed","source":"forged","personDecision":"forged"}
`}
}

func setTaskCoverageNotes(w *wftest.World, epic string, result shell.Result) {
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			var argv []string
			raw, _ := json.Marshal(d.Args["argv"])
			if d.Adapter == "shell" && json.Unmarshal(raw, &argv) == nil &&
				len(argv) == 5 && argv[3] == "task-coverage-tree" && argv[4] == epic {
				raw, _ := json.Marshal(result)
				return raw, true
			}
			return next(d)
		}
	})
}

func taskCoverageFixtureResult(t *testing.T) shell.Result {
	t.Helper()
	inside := taskCoverageFixture()
	inside.Parent, inside.Labels = "SECTION", []string{"sp:E1"}
	foreign := inside
	foreign.ID, foreign.Parent = "foreign-task", "OTHER"
	return readTaskCoverageThroughTracker(t, foreign, inside)
}

func readTaskCoverageThroughTracker(t *testing.T, tasks ...bd.Issue) shell.Result {
	t.Helper()
	needBash(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	dir := t.TempDir()
	var rows []map[string]any
	for _, task := range tasks {
		rows = append(rows, map[string]any{"id": task.ID, "description": task.Description, "parent": task.Parent,
			"labels": task.Labels, "status": task.Status, "issue_type": task.Type})
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "list.json"), string(raw))
	writeFile(t, filepath.Join(dir, "bd"), `#!/usr/bin/env bash
case "$*" in
  "list --label sp:E1 --all --limit 0 --json") cat list.json ;;
  "show OTHER --json") printf '[{"id":"OTHER"}]\n' ;;
  "show SECTION --json") printf '[{"id":"SECTION","parent":"E1"}]\n' ;;
  "show UNAVAILABLE --json") echo "tracker unavailable" >&2; exit 9 ;;
  "show "*) jq --arg id "$2" '[.[] | select(.id == $id)]' list.json ;;
  *) exit 2 ;;
esac
`)
	if err := os.Chmod(filepath.Join(dir, "bd"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", taskCoverageTreeScript, "task-coverage-tree", "E1")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err == nil {
		return shell.Result{Stdout: string(out)}
	}
	if failure, ok := err.(*exec.ExitError); ok {
		return shell.Result{Exit: failure.ExitCode(), Stdout: string(out), Stderr: string(failure.Stderr)}
	}
	t.Fatalf("read task coverage: %v", err)
	return shell.Result{}
}

func TestTaskCoverageReadFollowsUnlabelledParentsAndRejectsForeignTasks(t *testing.T) {
	t.Parallel()
	raw, err := taskCoverageResult(taskCoverageFixtureResult(t))
	if err != nil || !strings.Contains(raw, "task spw-15 coverage-decision note") || strings.Contains(raw, "foreign-task") {
		t.Fatalf("coverage = %s (%v)", raw, err)
	}
}

func TestTaskCoverageNotesAreKnownUnmet(t *testing.T) {
	t.Parallel()
	raw, err := taskCoverageJSON([]bd.Issue{taskCoverageFixture(), {ID: "other", Description: "Example mentions coverage-decision: in prose"}})
	if err != nil {
		t.Fatal(err)
	}
	var rows []coverageDisposition
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != "unmet" || rows[0].PersonDecision != "" ||
		rows[0].Source != "task spw-15 coverage-decision note" || rows[0].Condition != "Windows TTY" {
		t.Fatalf("task coverage = %+v", rows)
	}
	if r := ComputeReadiness(ReadinessSources{Suite: greenSuite(), NoCollection: true, Coverage: raw}); r.Ready {
		t.Fatal("known unmet task decision disappeared from readiness")
	}
	if _, err := taskCoverageJSON([]bd.Issue{{ID: "bad", Description: "coverage-decision: {oops"}}); err == nil {
		t.Fatal("malformed marked note disappeared silently")
	}
}

func TestAmendedCoverage(t *testing.T) {
	t.Parallel()
	record := `summary:
- B9: unmet — not a coverage row
requirements:
- B1: preserved — entry point unchanged
- B2: unmet — spike T5 | Windows native terminal without an interruptible read | cancellation can wait for input | surface read errors
- B3: changed -- human scope change S1 | Windows redirected stdin | use the library fallback | preserve exit status
- B4: unmet - old free-text coverage record
- B5: changed — old free-text coverage record
work:
- B6: unmet — not a coverage row
`
	got := amendedCoverage(record, "amend-code-2.json")
	if len(got) != 4 {
		t.Fatalf("coverage = %+v, want B2, B3, B4 and B5", got)
	}
	b2 := got[0]
	if b2.ID != "B2" || b2.Status != "unmet" || b2.Source != "amend-code-2.json" || b2.Authority != "spike T5" ||
		b2.Condition != "Windows native terminal without an interruptible read" || b2.Behavior != "cancellation can wait for input" ||
		b2.Guarantees != "surface read errors" {
		t.Errorf("B2 = %+v", b2)
	}
	if got[1].ID != "B3" || got[1].Status != "changed" || got[1].Authority != "human scope change S1" {
		t.Errorf("B3 = %+v", got[1])
	}
	if got[2].ID != "B4" || got[2].Condition != "" || got[2].Behavior != "old free-text coverage record" {
		t.Errorf("B4 = %+v", got[2])
	}
	if got[3].ID != "B5" || got[3].Condition != "" || got[3].Status != "changed" {
		t.Errorf("B5 = %+v", got[3])
	}
}

func TestCoverageDispositionReadiness(t *testing.T) {
	t.Parallel()
	src := ReadinessSources{Review: cleanReview(), Suite: greenSuite(), NoCollection: true}
	entries := []coverageDisposition{
		{ID: "B2", Status: "unmet", Source: "amend-code-2.json", Condition: "Windows native terminal", Behavior: "cancellation can wait for input"},
		{ID: "B3", Status: "changed", Source: "amend-code-2.json", Condition: "Windows redirected stdin", Behavior: "use the library fallback", PersonDecision: "AmendCoverageApproval accept"},
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	src.Coverage = string(raw) + "\n"
	got := ComputeReadiness(src)
	if got.Ready || len(got.ReadyReasons) != 1 || !strings.Contains(got.ReadyReasons[0], "B2") ||
		!strings.Contains(got.ReadyReasons[0], "Windows native terminal") ||
		!strings.Contains(got.ReadyReasons[0], "amend-code-2.json") {
		t.Fatalf("readiness = %+v", got)
	}
	src.Coverage = "{malformed\n"
	if got := ComputeReadiness(src); got.Ready || !strings.Contains(reasons(got), "coverage dispositions unreadable") {
		t.Fatalf("malformed coverage left readiness at %+v", got)
	}
}

func TestReviewCoveragePromptBoundaries(t *testing.T) {
	t.Parallel()
	for path, required := range map[string][]string{
		"super-roast/judge-seat-prompts.md": {"{{COVERAGE_DISPOSITIONS}}", "cite its ID and source", "no host", "remaining guarantees"},
		"super-code/final-review-prompt.md": {"[COVERAGE_DISPOSITIONS]", "cite its ID and source", "no host", "remaining guarantees", "readiness"},
		"super-code/triage-prompt.md":       {"coverageDisposition", "authority", "condition", "behavior", "guarantees"},
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "skills", path))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range required {
			if !strings.Contains(string(raw), s) {
				t.Errorf("%s missing %q", path, s)
			}
		}
	}
}

func TestAmendPublishesOnlyValidatedCoverage(t *testing.T) {
	t.Parallel()
	for _, exit := range []AmendExit{AmendOK, AmendRejected, AmendBadInput, 9} {
		t.Run(exit.String(), func(t *testing.T) {
			w := redesignWorld()
			wftest.Stdout(w, "ok\nvalidated-amend:\nrequirements:\n- B1: changed - human scope change S999 | Windows TTY | omit cancellation | preserve error reporting\n",
				"bash", "-c", amendCheckSpecsScript)
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					argv, _ := json.Marshal(d.Args["argv"])
					if d.Adapter == "shell" && string(argv) == `["cat","--","/records/amend-design-1.json"]` {
						r, _ := json.Marshal(shell.Result{Stdout: "requirements: none affected\n"})
						return r, true
					}
					return next(d)
				}
			})
			steps := []wftest.Step{amendDraft(AmendWritten, amendLastGood)}
			wftest.Exit(w, int(exit), "bash", "-c", amendCheckSpecsScript)
			switch exit {
			case AmendRejected:
				steps = append(steps, amendDraft(AmendWritten, amendLastGood))
			case AmendOK:
				steps = append(steps, roastRound(Converged, 0, "r.md"))
			}
			runRedesignWithOptions(t, w, planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1"}}}), Options{Autonomous: true}, steps...)
			got := publishedReviewCoverage(t, w)
			if exit != AmendOK && (len(got) != 0 || len(appliedKeys(w, "redesign/design/1/specs/")) != 0) {
				t.Fatalf("amendment failed validation with %s but committed or published %+v", exit, got)
			}
			if exit == AmendOK && (len(got) != 1 || got[0].ID != "B1" || got[0].Source != "amend-design-1.json" || got[0].Status != "unmet") {
				t.Fatalf("committed amendment published %+v", got)
			}
		})
	}
}

func TestAmendPublishesChangedAfterPersonAnswer(t *testing.T) {
	t.Parallel()
	t.Run("accept", func(t *testing.T) { testAmendCoverageAnswer(t, "accept", "changed") })
	t.Run("keep unmet", func(t *testing.T) { testAmendCoverageAnswer(t, "keep-unmet", "unmet") })
}

const checkedCoverageFixture = "requirements:\n- B1: changed - spike | Windows TTY | omit cancellation | preserve error reporting\n"

func coverageApprovalWorld() *wftest.World {
	w := redesignWorld()
	wftest.Stdout(w, "ok\nvalidated-amend:\n"+checkedCoverageFixture, "bash", "-c", amendCheckSpecsScript)
	var message string
	var created bool
	wftest.OnApply(w, func(effect wf.ExternalEffect) {
		if effect.Adapter == "git" && effect.Op == "commit" {
			message, _ = effect.Args["message"].(string)
		}
		created = created || effect.Adapter == "bd" && effect.Op == "create"
	})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if created && d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:redesign-design-1" {
				return json.RawMessage(`[{"ID":"b1","Title":"t1","Parent":"e1"}]`), true
			}
			argv, _ := json.Marshal(d.Args["argv"])
			if d.Adapter == "shell" && strings.Contains(string(argv), `"amend-coverage-proposal"`) {
				raw, _ := json.Marshal(shell.Result{Stdout: message + "\n\nEffect-Key: redesign/design/1/specs/" + amendLastGood + "\n"})
				return raw, true
			}
			return next(d)
		}
	})
	return w
}

func testAmendCoverageAnswer(t *testing.T, answer, status string) {
	t.Helper()
	w := coverageApprovalWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1"}}}), amendDraft(AmendWritten, amendLastGood),
		wftest.AnswerAt("AmendCoverageApproval", answer), roastRound(Converged, 0, "r.md"))
	const commitKey = "redesign/design/1/specs/" + amendLastGood
	var commits []wf.ExternalEffect
	for _, effect := range appliedKeys(w, "redesign/") {
		if effect.Adapter == "git" && effect.Op == "commit" {
			commits = append(commits, effect)
		}
	}
	if len(commits) != 1 {
		t.Fatalf("applied %d redesign spec commits, want 1", len(commits))
	}
	commit := commits[0]
	if got := commit.KeyID(); got != commitKey {
		t.Errorf("amend spec commit key = %q, want %q", got, commitKey)
	}
	if got := commit.Args["worktree"]; got != "/wt" {
		t.Errorf("amend spec commit worktree = %q, want /wt", got)
	}
	paths, err := json.Marshal(commit.Args["globs"])
	if err != nil || string(paths) != `["`+demoPathspec+`"]` {
		t.Errorf("amend spec commit pathspec = %s, err %v, want %q", paths, err, demoPathspec)
	}
	if message, _ := commit.Args["message"].(string); !strings.HasPrefix(message, "redesign design-1: amend specs\n\nCoverage-SHA256: ") {
		t.Errorf("amend spec commit message = %q", message)
	}
	if len(records(tr, wf.JournalGateAnswered)) != 1 {
		t.Fatal("the coverage approval was not journaled")
	}
	got := publishedReviewCoverage(t, w)
	decision := ""
	if answer == "accept" {
		decision = "AmendCoverageApproval accept for " + amendCoverageDigest(checkedCoverageFixture)
	}
	if len(got) != 1 || got[0].Status != status || got[0].PersonDecision != decision {
		t.Fatalf("after %s got %+v, want %s with decision %q", answer, got, status, decision)
	}
}

func TestAmendCoverageRequiresMatchingSpecCommit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	commit := func(message string) {
		t.Helper()
		if out, code := shellIn(t, dir, "git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
			"commit", "-q", "--allow-empty", "-m", message); code != 0 {
			t.Fatalf("commit exited %d: %s", code, out)
		}
	}
	if out, code := shellIn(t, dir, "git", "init", "-q"); code != 0 {
		t.Fatalf("git init exited %d: %s", code, out)
	}
	const key = "redesign/code/2/specs/base"
	dst := filepath.Join(dir, "coverage.json")
	preview := filepath.Join(dir, "proposal.json")
	writeFile(t, preview, "offered coverage")
	publish := func(digest, previewDigest string) error {
		t.Helper()
		cmd := exec.Command("bash", "-c", amendCoverageCommitScript, "coverage", dst, key, digest, preview, previewDigest)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte("[]\n")))
		return cmd.Run()
	}
	commit("unrelated HEAD advance")
	if err := publish("checked", ""); err != nil {
		t.Fatal(err)
	}
	if err := publish("checked", amendCoverageDigest("offered coverage")); err == nil {
		t.Fatal("publication after a person answer succeeded with the spec commit missing")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("no-op amendment published coverage: %v", err)
	}
	commit("amend spec\n\nCoverage-SHA256: different\n\nEffect-Key: " + key)
	if err := publish("checked", ""); err == nil {
		t.Fatal("a commit from different validated coverage authorized publication")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("mismatched commit produced coverage: %v", err)
	}
	commit("amend spec\n\nCoverage-SHA256: checked\n\nEffect-Key: " + key)
	if err := publish("checked", amendCoverageDigest("other coverage")); err == nil {
		t.Fatal("publication accepted a substituted preview")
	}
	if err := publish("checked", amendCoverageDigest("offered coverage")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "[]\n" {
		t.Fatalf("coverage = %q (%v)", got, err)
	}
}

func publishedReviewCoverage(t *testing.T, w *wftest.World) []coverageDisposition {
	t.Helper()
	var result []coverageDisposition
	for _, effect := range appliedKeys(w, "review-coverage/") {
		stdin, _ := effect.Args["stdin"].(string)
		raw, err := base64.StdEncoding.DecodeString(stdin)
		if err != nil {
			t.Fatal(err)
		}
		var entries []coverageDisposition
		if err := json.Unmarshal(raw, &entries); err != nil {
			t.Fatal(err)
		}
		result = append(result, entries...)
	}
	return result
}
