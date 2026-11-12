package superauto

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"

	"github.com/alepar/superpowers-wf/go/evals/evalenv"
)

func findState(t *testing.T, v wf.DefView, name string) wf.StateView {
	t.Helper()
	for _, s := range v.States {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("%s has no state %s", v.Name, name)
	return wf.StateView{}
}

func TestCodeLintsAndRenders(t *testing.T) {
	d := Code().Def()
	if d.Name() != "super-code" {
		t.Fatalf("def name %q, want super-code", d.Name())
	}
	if ps := d.Lint(); len(ps) != 0 {
		t.Fatalf("lint problems: %v", ps)
	}
	out := d.Render()
	for _, want := range []string{"Round", "RoundEnd", "max visits", "holds: merge"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
	if d.Mermaid() == "" {
		t.Error("empty mermaid export")
	}
	var terms []string
	for _, s := range wf.Inspect(d).States {
		if s.Kind == "terminal" {
			terms = append(terms, s.Name)
		}
	}
	slices.Sort(terms)
	want := []string{"CodeBlocked", "CodeBudget", "CodeDrained", "CodeOutage", "CodeStalled"}
	if !slices.Equal(terms, want) {
		t.Errorf("terminals %v, want %v", terms, want)
	}
}

// laneA4 are the 15 row names of lane A §4 (Workflow path vs fallback).
var laneA4 = []string{
	"Mechanism selection",
	"Pre-flight, permission probe, script copy",
	"Round loop, stopReason, no-progress bound",
	"Concurrency window, hot-file cap",
	"Single-flight merge, merge priority",
	"Result schemas, typed null semantics",
	"INVALID→retry once→BLOCKED; RESOLVE once",
	"Merge evidence fail-closed",
	"Ledger line formats, Recovery records",
	"Edge adds, oversized split routing",
	"Background edge audit",
	"Ready scoping, epic closure, already-merged, cleanup",
	"Write fence, no `git stash`, blocker-bead shape",
	"Relaunch/backoff, keepalive, slowness watch, run-profile, friction, marker clear",
	"All super-auto routing in §3",
}

func TestCodeObligationsCovered(t *testing.T) {
	if len(laneA4) != 15 {
		t.Fatalf("test lists %d rows, lane A §4 has 15", len(laneA4))
	}
	for _, k := range laneA4 {
		if strings.TrimSpace(codeObligations[k]) == "" {
			t.Errorf("obligation %q has no entry", k)
		}
	}
	for k := range codeObligations {
		if !slices.Contains(laneA4, k) {
			t.Errorf("entry %q is not a lane A §4 row", k)
		}
	}
}

func TestCodeEffectsKeyed(t *testing.T) {
	n := 0
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			for _, e := range s.Edges {
				for _, ef := range e.Effects {
					if !strings.HasPrefix(ef, "bd.") && !strings.HasPrefix(ef, "git.") {
						continue
					}
					n++
					_, key, ok := strings.Cut(ef, " key=")
					if !ok || key == "" || key == "?" || key == "non-idempotent" {
						t.Errorf("%s: effect %q has no idempotency key", s.Path, ef)
					}
				}
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(Code().Def()))
	walk(wf.Inspect(taskChild().Def()))
	if n < 5 {
		t.Errorf("found %d bd/git effects, want at least 5 (merge x2, close x2, create)", n)
	}
}

func TestCodeTaskLoop(t *testing.T) {
	round := findState(t, wf.Inspect(Code().Def()), "Round")
	if round.Kind != "map" || round.Child != "task" || round.ItemWrites {
		t.Errorf("Round = kind %s child %s itemWrites %v", round.Kind, round.Child, round.ItemWrites)
	}
	cd := taskChild().Def()
	if ps := cd.Lint(); len(ps) != 0 {
		t.Errorf("task child lint: %v", ps)
	}
	child := wf.Inspect(cd)
	for _, name := range []string{"Implement", "Review", "Fix", "Rebase", "Merge", "Close", "Blocker", "Triage"} {
		findState(t, child, name)
	}
	if m := findState(t, child, "Merge"); !slices.Contains(m.Locks, "merge") {
		t.Errorf("Merge locks = %v, want merge", m.Locks)
	}
	rv := findState(t, child, "Review")
	if rv.Retry == nil || rv.Retry.MaxConst != 2 {
		t.Errorf("Review retry = %+v, want max 2", rv.Retry)
	}
	if !slices.Contains(child.Enums["review-verdict"], "INVALID") {
		t.Errorf("review-verdict values %v lack INVALID", child.Enums["review-verdict"])
	}
	if tr := findState(t, child, "Triage"); tr.MaxVisits != "1" {
		t.Errorf("Triage max visits %q, want 1 (RESOLVE once)", tr.MaxVisits)
	}
}

func TestReduceRound(t *testing.T) {
	inst := func(st TaskStatus, cl wf.OutcomeClass) wf.Instance[TaskResult] {
		return wf.Instance[TaskResult]{Result: TaskResult{Status: st}, Class: cl}
	}
	res := func(m map[string]wf.Instance[TaskResult]) wf.MapResult[string, TaskResult] {
		return wf.MapResult[string, TaskResult]{Items: m}
	}
	stopped := wf.Instance[TaskResult]{BudgetStopped: true}
	rows := []struct {
		name     string
		in       wf.MapResult[string, TaskResult]
		eligible bool
		nulls    int // consecutive null-swallowing no-progress rounds so far
		want     codeRound
	}{
		{"merged and blocked", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskMergedStatus, wf.Accepted), "b": inst(TaskBlockedStatus, wf.Accepted)}), false, 0, roundProgress},
		{"already merged", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskAlreadyMergedStatus, wf.Accepted)}), false, 0, roundProgress},
		{"empty and eligible", res(nil), true, 0, roundDrained},
		{"empty and not eligible", res(nil), false, 0, roundBlocked},
		{"all blocked or quarantined", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskBlockedStatus, wf.Accepted), "b": inst(TaskQuarantinedStatus, wf.Accepted)}), false, 0, roundBlocked},
		{"settled without status", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Unavailable)}), false, 0, roundNullRetry},
		{"blocked plus statusless", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskBlockedStatus, wf.Accepted), "b": inst("", wf.Unavailable)}), false, 0, roundNullRetry},
		{"refused child with a merged sibling", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskMergedStatus, wf.Accepted), "b": inst("", wf.Refused)}), false, 0, roundProgress},
		{"refused only", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Refused)}), false, 0, roundBlocked},
		{"refused plus blocked", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Refused), "b": inst(TaskBlockedStatus, wf.Accepted)}), false, 0, roundBlocked},
		{"refused plus statusless", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Refused), "b": inst("", wf.Unavailable)}), false, 0, roundNullRetry},
		{"budget-stopped beats merged", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskMergedStatus, wf.Accepted), "b": stopped}), false, 0, roundBudget},
		{"budget-stopped alone", res(map[string]wf.Instance[TaskResult]{"a": stopped}), false, 0, roundBudget},
		// The 6.8 bounded null-retry: a no-progress round that swallowed a null
		// retries while fewer than two such rounds came before it.
		{"null round 1 retries", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Unavailable)}), false, 0, roundNullRetry},
		{"null round 2 retries", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Unavailable)}), false, 1, roundNullRetry},
		{"null round 3, all null: outage", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Unavailable)}), false, 2, roundNullOutage},
		{"null round 3, majority null: outage", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Unavailable), "b": inst("", wf.Blocked), "c": inst("lease-expired", wf.Accepted)}), false, 2, roundNullOutage},
		{"null round 3, half null: stalled", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Unavailable), "b": inst("lease-expired", wf.Accepted)}), false, 2, roundNoProgress},
		{"null round 4 stops too", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Unavailable)}), false, 5, roundNullOutage},
		{"halted child (Blocked class, no status) is a null", res(map[string]wf.Instance[TaskResult]{"a": inst("", wf.Blocked)}), false, 0, roundNullRetry},
		{"unavailable with a blocked status is a null", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskBlockedStatus, wf.Unavailable)}), false, 0, roundNullRetry},
		{"blocked status with Blocked class is a settled task", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskBlockedStatus, wf.Blocked)}), false, 0, roundBlocked},
		{"no null, no progress: stalled at once", res(map[string]wf.Instance[TaskResult]{"a": inst("lease-expired", wf.Accepted)}), false, 0, roundNoProgress},
		{"no null stalls even after null rounds", res(map[string]wf.Instance[TaskResult]{"a": inst("lease-expired", wf.Accepted)}), false, 1, roundNoProgress},
		{"progress beats nulls and count", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskMergedStatus, wf.Accepted), "b": inst("", wf.Unavailable)}), false, 2, roundProgress},
		{"nonempty ignores eligible", res(map[string]wf.Instance[TaskResult]{"a": inst(TaskBlockedStatus, wf.Accepted)}), true, 0, roundBlocked},
	}
	seen := map[codeRound]bool{}
	for _, r := range rows {
		if got := reduceRound(r.in, r.eligible, r.nulls); got != r.want {
			t.Errorf("%s: reduceRound = %q, want %q", r.name, got, r.want)
		}
		seen[r.want] = true
	}
	for _, r := range codeRounds {
		if !seen[r] {
			t.Errorf("no row produces %q", r)
		}
	}
}

// TestRoundEndUnavailableBacksOffThenOutage pins that the bd reads of RootState
// and RoundEnd share ReadyProbe's backoff-then-outage policy and declare the
// observation they read.
func TestRoundEndUnavailableBacksOffThenOutage(t *testing.T) {
	v := wf.Inspect(Code().Def())
	probe := findState(t, v, "ReadyProbe")
	if probe.Retry == nil || len(probe.Retry.Backoff["unavailable"]) != 3 {
		t.Fatalf("ReadyProbe retry %+v: want the 3-step unavailable backoff", probe.Retry)
	}
	requireCheckedSnapshot(t, v, "OutageSnapshot", "CodeOutage")
	for name, obs := range map[string]string{"RootState": "bd.show", "RoundEnd": "bd.epic_close_eligible"} {
		s := findState(t, v, name)
		if len(s.Observes) != 1 || !strings.HasPrefix(s.Observes[0], obs) {
			t.Errorf("%s observes %v, want one %s", name, s.Observes, obs)
		}
		if s.Retry == nil {
			t.Fatalf("%s has no retry policy", name)
		}
		if !slices.Equal(s.Retry.Backoff["unavailable"], probe.Retry.Backoff["unavailable"]) {
			t.Errorf("%s backoff %v, want ReadyProbe's %v", name, s.Retry.Backoff["unavailable"], probe.Retry.Backoff["unavailable"])
		}
		label := s.Retry.ByClass["unavailable"]
		found := false
		for _, e := range s.Edges {
			if e.Label == label {
				found = true
				if e.To != "OutageSnapshot" {
					t.Errorf("%s unavailable edge %q -> %s, want OutageSnapshot", name, label, e.To)
				}
			}
		}
		if !found {
			t.Errorf("%s has no edge labelled %q", name, label)
		}
	}
}

// ---------------------------------------------------------------- engine tests

// Harness terminals: one per super-code exit, so a test reads the exit from the
// run's terminal.
type (
	harnessRun     struct{}
	harnessDrained struct{}
	harnessBudget  struct{}
	harnessOutage  struct{}
	harnessBlocked struct{}
	harnessStalled struct{}
)

// codeHarness runs Code() as a Sub of a one-state parent, the way super-auto
// does: the parent supplies the CodeInput.
func codeHarness(deferSweep bool) *wf.Def { return codeHarnessOwner(deferSweep, "caller") }

func codeHarnessOwner(deferSweep bool, owner string) *wf.Def {
	h := wf.New("code-harness")
	epic, worktree, tag, ledger := h.Param("epic"), h.Param("worktree"), h.Param("runTag"), h.Param("ledger")
	h.Param(SkillsRootParam)
	h.Param("slug")
	h.Param("integrationWorktree")
	sub := wf.NewSub[harnessRun](h, Code(), func(c wf.Ctx) CodeInput {
		return CodeInput{EpicID: c.Param(epic), WorktreePath: c.Param(worktree), RunTag: c.Param(tag), LedgerPath: c.Param(ledger), DeferSweep: deferSweep, RootAcceptance: owner}
	})
	end := func(s wf.State) wf.State { return s }
	d := wf.NewTerminal[harnessDrained](h, wf.Success)
	b := wf.NewTerminal[harnessBudget](h, wf.Stopped)
	o := wf.NewTerminal[harnessOutage](h, wf.Stopped)
	bl := wf.NewTerminal[harnessBlocked](h, wf.Stopped)
	st := wf.NewTerminal[harnessStalled](h, wf.Stalled)
	sub.Exits(
		wf.OnExit[CodeDrained](sub.To(end(d), "drained")),
		wf.OnExit[CodeBudget](sub.To(end(b), "budget")),
		wf.OnExit[CodeOutage](sub.To(end(o), "outage")),
		wf.OnExit[CodeBlocked](sub.To(end(bl), "blocked")),
		wf.OnExit[CodeStalled](sub.To(end(st), "stalled")),
	)
	return h
}

// skillsRootDir writes the six code prompts into a temp skills root.
func skillsRootDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range []string{"implementer-prompt.md", "task-reviewer-prompt.md", "triage-prompt.md", "sweep-prompt.md", "final-review-prompt.md", "rebase-prompt.md"} {
		p := filepath.Join(root, "super-code", f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("# "+f+"\nWork the task in the inputs below.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func harnessParams(t *testing.T) map[string]string {
	// Shell effects are scripted by wftest; bind the executable dependency explicitly.
	return map[string]string{measurementExecutableParam: "/fixture/super", "epic": "E1", "worktree": "/wt", "runTag": "tag1", "ledger": "run.md#codeBuckets", "records": "/records", SkillsRootParam: skillsRootDir(t),
		"slug": "s1", "integrationWorktree": ".worktrees/super-auto/s1", SuiteParam: "go test ./...", "base": "main"}
}

var codeReady = wf.Observe[[]TaskItem]("bd", "ready", map[string]any{"epic": "E1"})

// codeSnapshotFiles retains bytes produced by actual snapshot scripts in canned
// worlds. Keys include the declared working directory: reading another tree or
// a file with no preceding write cannot acquire valid snapshot evidence.
type codeSnapshotFiles map[string][]byte

func snapshotFixturePath(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

func (files codeSnapshotFiles) apply(e wf.ExternalEffect) {
	if e.Adapter != "shell" || e.Op != "run" {
		return
	}
	var argv []string
	raw, _ := json.Marshal(e.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if len(argv) != 9 || argv[0] != "bash" || argv[1] != "-c" || argv[2] != codeSnapshotScript || argv[3] != "code-snapshot" {
		return
	}
	dir, err := os.MkdirTemp("", "code-snapshot-files-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	original := slices.Clone(argv)
	workingDir, _ := e.Args["dir"].(string)
	for _, slot := range []struct {
		index int
		name  string
	}{{4, "run.md"}, {6, "progress.md"}, {7, "kept.txt"}, {8, "plan.md"}} {
		argv[slot.index] = filepath.Join(dir, slot.name)
		if data, ok := files[snapshotFixturePath(workingDir, original[slot.index])]; ok {
			if err := os.WriteFile(argv[slot.index], data, 0600); err != nil {
				panic(err)
			}
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	stdin, _ := e.Args["stdin"].(string)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("snapshot fixture writer: %v: %s", err, out))
	}
	for _, index := range []int{4, 6} {
		data, err := os.ReadFile(argv[index])
		if err != nil {
			panic(err)
		}
		files[snapshotFixturePath(workingDir, original[index])] = data
	}
}

// reviewStampPath returns the path argument of a review-stamp observation.
func reviewStampPath(argv []string) (string, bool) {
	if len(argv) == 5 && argv[3] == "review-stamp" {
		return argv[4], true
	}
	return "", false
}

// stampRead answers a review-stamp observation as the real script does for a
// file that does not exist yet: the resolved path on the first line.
func stampRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	path, ok := reviewStampPath(argv)
	if !ok {
		return nil, false
	}
	raw, _ = json.Marshal(wf.RunResult{Stdout: path + "\n"})
	return raw, true
}

func (files codeSnapshotFiles) read(d wf.ObservationDesc) (json.RawMessage, bool) {
	if d.Adapter != "shell" || d.Op != "run" {
		return nil, false
	}
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if len(argv) != 2 || argv[0] != "cat" {
		return nil, false
	}
	dir, _ := d.Args["dir"].(string)
	data, ok := files[snapshotFixturePath(dir, argv[1])]
	if !ok {
		return nil, false
	}
	raw, _ = json.Marshal(wf.RunResult{Stdout: string(data)})
	return raw, true
}

// tracker is a stateful fake of bd for the code sub-definition: ready lists the
// open beads whose blockers are closed, close-eligible lists the epic once
// nothing is open, and applying bd.close closes a bead.
type tracker struct {
	beads  []trackedBead
	closed map[string]bool
	files  codeSnapshotFiles
}

type trackedBead struct {
	ID        string
	BlockedBy string
}

func newTracker(w *wftest.World, beads ...trackedBead) *tracker {
	tr := &tracker{beads: beads, closed: map[string]bool{}, files: make(codeSnapshotFiles)}
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), "tip0")
	for _, b := range beads {
		wftest.Set(w, bd.Show(b.ID), bd.Issue{ID: b.ID, Title: "Task " + b.ID, Description: "Body of " + b.ID, Status: bd.Open})
	}
	wftest.OnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if raw, ok := tr.files.read(d); ok {
			return raw, true
		}
		if raw, ok := stampRead(d); ok {
			return raw, true
		}
		switch {
		case d.Adapter == "bd" && d.Op == "ready":
			ready := []TaskItem{}
			for _, b := range tr.beads {
				if !tr.closed[b.ID] && (b.BlockedBy == "" || tr.closed[b.BlockedBy]) {
					ready = append(ready, TaskItem{ID: b.ID})
				}
			}
			raw, _ := json.Marshal(ready)
			return raw, true
		case d.Adapter == "bd" && d.Op == "epic_close_eligible":
			ids := []string{}
			if len(tr.closed) == len(tr.beads) {
				ids = append(ids, "E1")
			}
			raw, _ := json.Marshal(ids)
			return raw, true
		}
		return nil, false
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		tr.files.apply(e)
		if e.Adapter == "bd" && e.Op == "close" {
			tr.closed[e.Args["id"].(string)] = true
		}
	})
	return tr
}

// taskScript is the scripted answers of one task that implements, passes review
// and merges.
func taskScript(head string) []wftest.Step {
	return []wftest.Step{
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: head}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: head}),
	}
}

func finishScript() []wftest.Step {
	return []wftest.Step{
		wftest.SubmitAt("Sweep", codeSweepOut{Tip: "h1", Line: "sweep @ h1"}),
		wftest.SubmitAt("FinalRev", cleanReview()),
	}
}

// records returns the journal records of kind k.
func records(tr *wftest.Trace, k wf.JournalKind) []wf.JournalRecord {
	var out []wf.JournalRecord
	for _, r := range tr.Journal() {
		if r.Kind == k {
			out = append(out, r)
		}
	}
	return out
}

func issuedAt(t *testing.T, r wf.JournalRecord) wf.InstructionIssuedData {
	t.Helper()
	var d wf.InstructionIssuedData
	if err := json.Unmarshal(r.Data, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCodeDrainedScripted(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := append(taskScript("h1"), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)

	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	// The task went Implement, Review, Merge, Close; the second round saw an
	// empty ready set and went to Finish.
	var applied []string
	for _, e := range wftest.Applied(w) {
		applied = append(applied, e.Adapter+"."+e.Op)
	}
	for _, want := range []string{"git.merge", "bd.close"} {
		if !slices.Contains(applied, want) {
			t.Errorf("applied effects %v lack %s", applied, want)
		}
	}
	for _, e := range wftest.Applied(w) {
		switch {
		case e.Adapter == "bd" && e.Op == "close":
			if e.Args["id"] != "t1" || e.Args["reason"] != "merged" {
				t.Errorf("bd.close args %v, want id t1 reason merged", e.Args)
			}
		case e.Adapter == "git" && e.Op == "merge":
			if e.Args["worktree"] != "/wt" && e.Args["dir"] != "/wt" {
				t.Errorf("git.merge args %v do not carry the worktree /wt", e.Args)
			}
		}
	}

	// Data flow: the implementer's prompt carries the bead body read by
	// TaskBrief; its hints are the table's; the review prompt is the skills
	// file resolved against skillsRoot.
	byState := map[string]wf.InstructionIssuedData{}
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if _, ok := byState[r.State]; !ok {
			byState[r.State] = issuedAt(t, r)
		}
	}
	impl := byState["Implement"]
	if !strings.Contains(impl.Prompt, "Body of t1") {
		t.Errorf("Implement prompt lacks the bead body:\n%s", impl.Prompt)
	}
	if impl.Dispatch.Model != "sonnet" || impl.Dispatch.Effort != "" {
		t.Errorf("Implement dispatch %+v, want model sonnet and no effort hint", impl.Dispatch)
	}
	if !strings.Contains(byState["Review"].Prompt, "task-reviewer-prompt.md") {
		t.Errorf("Review prompt is not task-reviewer-prompt.md:\n%s", byState["Review"].Prompt)
	}
	if fr := byState["FinalRev"]; fr.Dispatch.Model != "opus" || fr.Dispatch.Effort != "high" || !strings.Contains(fr.Prompt, "sweep @ h1") {
		t.Errorf("FinalRev dispatch %+v prompt %q: want opus/high and the sweep line", fr.Dispatch, fr.Prompt)
	}

	// The Code result carries the facts, the ledger ref and the review.
	var res CodeResult
	for _, r := range records(tr, wf.JournalChildSettled) {
		var d wf.ChildSettledData
		if json.Unmarshal(r.Data, &d) == nil && d.State == "harnessRun" {
			if err := json.Unmarshal(d.Result, &res); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := CodeResult{
		Outcome: CodeDrainedOutcome, Ledger: wf.Ref[CodeLedger]{Path: "run.md#codeBuckets"},
		Counts: CodeLedger{Closed: 1, StopReason: "drained", Completed: []string{"t1"}, Escalated: []string{}, PendingRetry: []string{}, Parked: []string{}}, Review: wf.Ref[FinalReview]{Path: "/records/sdd/E1-plan/final-review-.md"}, ReviewVerdict: "ready", ReviewArg: "/records/sdd/E1-plan/final-review-.md", EpicID: "E1", Sweep: "sweep @ h1",
	}
	// The typed review travels with the result; Readiness has not run for a caller.
	if res.ReviewResult == nil || res.ReviewResult.Ready || len(res.ReviewResult.Findings) != 0 {
		t.Errorf("review result %+v, want the agent's clean review without a computed ready", res.ReviewResult)
	}
	res.ReviewResult = nil
	if !reflect.DeepEqual(res, want) {
		t.Errorf("code result %+v, want %+v", res, want)
	}
}

func TestCodeNeverIssuesBlockedTaskEarly(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "A"}, trackedBead{ID: "B", BlockedBy: "A"})
	steps := append(append(taskScript("hA"), taskScript("hB")...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)

	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	var closeA int64
	for _, r := range records(tr, wf.JournalEffectIntent) {
		var d wf.EffectIntentData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.Effect.Adapter == "bd" && d.Effect.Op == "close" && d.Effect.Args["id"] == "A" {
			closeA = r.Seq
		}
	}
	if closeA == 0 {
		t.Fatal("A's bd.close was never journaled")
	}
	var closeAResult int64
	for _, r := range records(tr, wf.JournalEffectResult) {
		var d wf.EffectResultData
		if err := json.Unmarshal(r.Data, &d); err == nil && d.Intent == closeA {
			closeAResult = r.Seq
		}
	}
	if closeAResult == 0 {
		t.Fatalf("A's bd.close intent %d has no result", closeA)
	}
	firstB := int64(0)
	for _, r := range tr.Journal() {
		if strings.Contains(r.Instance, "[B]") && firstB == 0 {
			firstB = r.Seq
		}
		if r.Kind == wf.JournalInstructionIssued && strings.Contains(r.Instance, "[B]") && r.Seq < closeAResult {
			t.Errorf("B's instruction (seq %d) was issued before A's close result (seq %d)", r.Seq, closeAResult)
		}
	}
	if firstB == 0 || firstB < closeAResult {
		t.Errorf("B's instance first appears at seq %d, before A's close result at %d", firstB, closeAResult)
	}
}

// codeNullWorld serves one ready task that never lands. The scripted implementer
// answers with a status no case handles, so the task's child halts: a settled
// child with no status, the swallowed null of the 6.8 rule.
func codeNullWorld() *wftest.World {
	w := wftest.NewWorld()
	files := make(codeSnapshotFiles)
	wftest.OnApply(w, files.apply)
	wftest.OnRead(w, files.read)
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), "tip0")
	wftest.Set(w, bd.Show("t1"), bd.Issue{ID: "t1", Status: bd.Open})
	wftest.Set(w, codeReady, []TaskItem{{ID: "t1"}})
	wftest.Set(w, bd.CloseEligible("E1"), []string{})
	return w
}

// TestStatuslessImplementerSpendsRetryNotNull pins that an implementer answer
// outside the status Enum is Refused and spends Implement's retry budget (the
// task does not halt as a statusless null): two refusals file the blocker and
// triage escalates it to a blocked task. The engine can no longer produce a
// null from a bad agent answer; TestScenarioNullRetryThenNoProgressStalls
// drives the null rounds from a failed source read.
func TestStatuslessImplementerSpendsRetryNotNull(t *testing.T) {
	w := codeNullWorld()
	bad := wftest.SubmitAt("Implement", codeImplOut{})
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(
		bad, bad, wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))

	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	refused := 0
	for _, r := range records(tr, wf.JournalRefused) {
		if strings.HasSuffix(r.State, "Implement") {
			refused++
		}
	}
	if refused != 2 {
		t.Errorf("%d Implement refusals journaled, want 2 (the retry budget)", refused)
	}
}

func TestNoProgressWithoutNullStallsAtOnce(t *testing.T) {
	settled := wf.MapResult[string, TaskResult]{Items: map[string]wf.Instance[TaskResult]{
		"a": {Result: TaskResult{Status: "lease-expired"}, Class: wf.Accepted},
	}}
	for nulls := range 5 {
		if got := reduceRound(settled, false, nulls); got != roundNoProgress {
			t.Errorf("no progress, no null, nullRounds=%d: %q, want %q", nulls, got, roundNoProgress)
		}
	}
	// Verification succeeds before the stalled snapshot; no round retries it.
	v := wf.Inspect(Code().Def())
	requireRoundSnapshotRoute(t, v, "no progress", "stalled snapshot persisted", "StalledSnapshot")
	requireCheckedSnapshot(t, v, "StalledSnapshot", "CodeStalled")
	if slices.ContainsFunc(v.States, func(s wf.StateView) bool { return s.Name == "NoProgress" }) {
		t.Error("super-code still has a NoProgress state")
	}
}

// TestScenarioNullRetryThenNoProgressStalls drives the 6.8 bounded null-retry on
// the engine: two tasks block every round, and the Map's last requery of bd
// ready fails, so each round settles both and swallows one null. Rounds 1 and
// 2 retry (nullRounds 0 and 1); round 3, with the retries spent and nulls not a
// majority, has made no progress and stalls.
func TestScenarioNullRetryThenNoProgressStalls(t *testing.T) {
	w := wftest.NewWorld()
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), "tip0")
	for _, id := range []string{"t1", "t2"} {
		wftest.Set(w, bd.Show(id), bd.Issue{ID: id, Title: "Task " + id, Status: bd.Open})
	}
	wftest.Set(w, bd.CloseEligible("E1"), []string{})
	// A round reads bd ready once, then again after each of its two tasks
	// settles; the third read of every round fails (no value in the world).
	reads := 0
	files := make(codeSnapshotFiles)
	wftest.OnApply(w, files.apply)
	wftest.OnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if raw, ok := files.read(d); ok {
			return raw, true
		}
		if d.Adapter != "bd" || d.Op != "ready" {
			return nil, false
		}
		if reads++; reads%3 == 0 {
			return nil, false
		}
		return json.RawMessage(`[{"id":"t1"},{"id":"t2"}]`), true
	})
	var steps []wftest.Step
	for range 3 * 2 {
		steps = append(steps,
			wftest.SubmitAt("Implement", codeImplOut{Status: implBlocked, Reason: "cannot build"}),
			wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	}
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)

	if tr.Terminal() != "harnessStalled" {
		t.Fatalf("terminal %q, want harnessStalled (route %v)", tr.Terminal(), tr.Route())
	}
	var ends, checked []string
	for _, r := range records(tr, wf.JournalTransition) {
		var d wf.TransitionData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(r.State, "RoundEnd") {
			ends = append(ends, d.To+fmt.Sprint(d.Incs))
		}
		if strings.HasSuffix(r.State, "RoundSnapshotWritten") {
			checked = append(checked, d.To)
		}
	}
	want := []string{"RoundSnapshotWritten[nullRounds]", "RoundSnapshotWritten[nullRounds]", "RoundSnapshotWritten[]"}
	if !slices.Equal(ends, want) {
		t.Errorf("RoundEnd took %v, want %v (two null retries, then the no-progress stall)", ends, want)
	}
	if !slices.Equal(checked, []string{"CloseReady", "CloseReady", "StalledSnapshot"}) {
		t.Errorf("verified snapshots took %v, want two null retries then StalledSnapshot", checked)
	}
	if reads != 9 {
		t.Errorf("bd ready read %d times, want 9 (three per round)", reads)
	}
}

// TestNoStubYieldInCode parses code.go and fails on a Yield or Compute closure
// that ignores its Ctx: such a closure cannot read the run, so it is a stub.
func TestNoStubYieldInCode(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "code.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	callee := func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		}
		if sel, ok := e.(*ast.SelectorExpr); ok {
			return sel.Sel.Name
		}
		return ""
	}
	checked := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || (callee(call.Fun) != "Yield" && callee(call.Fun) != "NewCompute") {
			return true
		}
		for _, arg := range call.Args {
			fn, ok := arg.(*ast.FuncLit)
			if !ok {
				continue
			}
			checked++
			for _, p := range fn.Type.Params.List {
				if sel, ok := p.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Ctx" && (len(p.Names) == 0 || p.Names[0].Name == "_") {
					t.Errorf("%s: a %s closure ignores its Ctx", fset.Position(fn.Pos()), callee(call.Fun))
				}
			}
		}
		return true
	})
	if checked < 4 {
		t.Errorf("checked %d Yield/NewCompute closures, want at least 4 (RootState, RoundEnd, Finish, TaskBrief, Close, Blocker)", checked)
	}
}

// TestCodeBlockerCarriesReason scripts a blocked implementation: the blocker
// bead's description is the implementer's reason, triage sees it, and an
// escalated task ends the launch as blocked with the tallies in the result.
func TestCodeBlockerCarriesReason(t *testing.T) {
	w := codeNullWorld()
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(
		wftest.SubmitAt("Implement", codeImplOut{Status: implBlocked, Reason: "needs the missing schema"}),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}),
	)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	var created bool
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			created = true
			if got := fmt.Sprint(e.Args); !strings.Contains(got, "needs the missing schema") {
				t.Errorf("bd.create args %s lack the reason", got)
			}
		}
	}
	if !created {
		t.Error("no blocker bead was created")
	}
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if r.State == "Triage" {
			d := issuedAt(t, r)
			if !strings.Contains(d.Prompt, "needs the missing schema") || d.Dispatch.Model != "opus" || d.Dispatch.Effort != "high" {
				t.Errorf("Triage instruction %+v lacks the reason or opus/high", d)
			}
		}
	}
	for _, r := range records(tr, wf.JournalChildSettled) {
		var d wf.ChildSettledData
		if json.Unmarshal(r.Data, &d) == nil && d.State == "harnessRun" {
			var res CodeResult
			if err := json.Unmarshal(d.Result, &res); err != nil {
				t.Fatal(err)
			}
			if res.Counts.Blocked != 1 || res.Counts.StopReason != "blocked" {
				t.Errorf("counts %+v, want one blocked task and stop reason blocked", res.Counts)
			}
		}
	}
}

func TestReduceRoundSourceErrorIsNull(t *testing.T) {
	failed := wf.MapResult[string, TaskResult]{SourceError: "bd: unavailable"}
	blocked := wf.MapResult[string, TaskResult]{
		Items:       map[string]wf.Instance[TaskResult]{"a": {Result: TaskResult{Status: TaskBlockedStatus}, Class: wf.Accepted}},
		SourceError: "bd: unavailable",
	}
	for _, eligible := range []bool{false, true} {
		for name, j := range map[string]wf.MapResult[string, TaskResult]{"empty": failed, "blocked sibling": blocked} {
			for nulls, want := range []codeRound{roundNullRetry, roundNullRetry, roundNullOutage} {
				if got := reduceRound(j, eligible, nulls); got != want {
					t.Errorf("%s eligible=%v nulls=%d: reduceRound = %q, want %q", name, eligible, nulls, got, want)
				}
			}
		}
	}
}

// The bracket parameters of super-code's implementer-prompt.md (also the Fix
// prompt) and task-reviewer-prompt.md.
var (
	implementerTokens = []string{"BASE", "BRANCH", "BRIEF_FILE", "INTEGRATION_BRANCH", "REPORT_FILE", "REVIEW_FILE", "TASK_ID", "WORKSPACE_SETUP", "WORKTREE"}
	reviewerTokens    = []string{"BASE", "BRIEF_FILE", "COMPLETION_KIND", "DIFF_FILE", "HEAD", "PLAN_FILE", "REPORT_FILE", "REVIEW_FILE", "SDD_SCRIPTS", "TEST_PATHSPECS", "WORKTREE"}
)

// taskPromptsRoot is a skills root for the task prompts: the real 6.8 skills
// when the real-root tier resolves one (go/internal/testroot), else stubs that name every parameter
// the real prompts use.
func taskPromptsRoot(t *testing.T) string {
	if root, ok := tryRealRoot(t); ok {
		return root
	}
	root := skillsRootDir(t)
	for f, toks := range map[string][]string{"implementer-prompt.md": implementerTokens, "task-reviewer-prompt.md": reviewerTokens} {
		var b strings.Builder
		b.WriteString("# " + f + "\n")
		for _, tok := range toks {
			b.WriteString("- [" + tok + "]\n")
		}
		if err := os.WriteFile(filepath.Join(root, "super-code", f), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// runOneTask drives one task that is implemented, sent back for one fix, and
// merged, over a fake world; extra steps lead the script.
func runOneTask(t *testing.T, root string, lead ...wftest.Step) (*wftest.Trace, *wftest.World) {
	t.Helper()
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	params := harnessParams(t)
	params[SkillsRootParam] = root
	steps := append(lead,
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: "h1", CompletionKind: "implementation", TestPathspecs: "calc_test.go"}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: "h1"}),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDone}))
	steps = append(steps, finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	return tr, w
}

// firstIssued is the first instruction issued at each state, keyed by the
// state's name without its definition path.
func firstIssued(t *testing.T, tr *wftest.Trace) map[string]wf.InstructionIssuedData {
	by := map[string]wf.InstructionIssuedData{}
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		name := r.State[strings.LastIndex(r.State, "/")+1:]
		if _, ok := by[name]; !ok {
			by[name] = issuedAt(t, r)
		}
	}
	return by
}

func TestTaskPromptsGetEveryBracketParameter(t *testing.T) {
	tr, _ := runOneTask(t, taskPromptsRoot(t))
	by := firstIssued(t, tr)
	left := regexp.MustCompile(`\[[A-Z_]+\]`)
	for state, toks := range map[string][]string{"Implement": implementerTokens, "Fix": implementerTokens, "Review": reviewerTokens} {
		ins, ok := by[state]
		if !ok {
			t.Fatalf("no %s instruction issued", state)
		}
		for _, tok := range left.FindAllString(ins.Prompt, -1) {
			if slices.Contains(toks, strings.Trim(tok, "[]")) {
				t.Errorf("%s prompt still holds the parameter %s", state, tok)
			}
		}
		for _, tok := range toks {
			if ins.Inputs[tok] == "" && tok != "COMPLETION_KIND" && tok != "TEST_PATHSPECS" {
				t.Errorf("%s has no %s input", state, tok)
			}
		}
		if !strings.HasSuffix(ins.Workspace, ".worktrees/super-auto/s1--task-t1") {
			t.Errorf("%s workspace %q, want the task worktree", state, ins.Workspace)
		}
		if got := ins.Inputs["WORKTREE"]; !strings.HasSuffix(got, "/"+ins.Workspace) {
			t.Errorf("%s WORKTREE %q, want the absolute task worktree %q", state, got, ins.Workspace)
		}
	}
	rev := by["Review"].Inputs
	if rev["BASE"] != "tip0" || rev["HEAD"] != "h1" || rev["COMPLETION_KIND"] != "implementation" || rev["TEST_PATHSPECS"] != "calc_test.go" {
		t.Errorf("Review inputs %v lack the observed base, the implementer's head, completion kind and pathspecs", rev)
	}
	if rev["DIFF_FILE"] != "/records/sdd/E1-plan/task-t1-diff.patch" || rev["PLAN_FILE"] != rev["BRIEF_FILE"] {
		t.Errorf("Review DIFF_FILE %q PLAN_FILE %q BRIEF_FILE %q", rev["DIFF_FILE"], rev["PLAN_FILE"], rev["BRIEF_FILE"])
	}
}

func TestTaskBranchNamed(t *testing.T) {
	tr, w := runOneTask(t, taskPromptsRoot(t))
	impl := firstIssued(t, tr)["Implement"]
	if impl.Inputs["BRANCH"] != "task-t1" || impl.Inputs["INTEGRATION_BRANCH"] != "super-auto/s1" || impl.Inputs["TASK_ID"] != "t1" {
		t.Errorf("Implement inputs %v, want branch task-t1 cut from super-auto/s1", impl.Inputs)
	}
	var adds []wf.ExternalEffect
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "worktree_add" {
			adds = append(adds, e)
		}
	}
	if len(adds) != 1 || adds[0].Args["branch"] != "task-t1" || adds[0].Args["base"] != "tip0" || adds[0].Args["path"] != ".worktrees/super-auto/s1--task-t1" || adds[0].Args["recut"] != true {
		t.Errorf("git.worktree_add effects %v, want one re-cutting task-t1 at the task worktree", adds)
	}
}

// The task worktree is cut from the tip TaskPrepare captured, not from the
// moving integration branch name: a sibling merge between the capture and the
// cut would otherwise put someone else's commits into the task's BASE..HEAD
// diff. The fake world captures tip0, so a cut from the branch name fails here
// and BASE must be the very tip the worktree was cut from.
func TestTaskWorktreeCutFromCapturedTip(t *testing.T) {
	tr, w := runOneTask(t, taskPromptsRoot(t))
	var base any
	n := 0
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "worktree_add" {
			base, n = e.Args["base"], n+1
		}
	}
	if n != 1 || base != "tip0" || base == "super-auto/s1" {
		t.Errorf("worktree_add base %v (%d adds), want the captured tip tip0, never the integration branch name", base, n)
	}
	if got := firstIssued(t, tr)["Implement"].Inputs["BASE"]; got != base {
		t.Errorf("Implement BASE %q differs from the worktree cut base %v", got, base)
	}
}

func TestPrepareIdempotentOnRetry(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.EffectDone(w, "git", "worktree_add", wf.KeyOf("task-worktree", "t1"))
	steps := append(append([]wftest.Step{wftest.CrashAfterIntent("git", "worktree_add"), wftest.Resume()}, taskScript("h1")...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	intents := 0
	for _, r := range records(tr, wf.JournalEffectIntent) {
		if strings.Contains(string(r.Data), "worktree_add") {
			intents++
		}
	}
	if intents != 1 {
		t.Errorf("%d worktree_add intents, want 1", intents)
	}
	for _, e := range wftest.Applied(w) {
		if e.Op == "worktree_add" {
			t.Errorf("worktree_add was applied after the crash: the keyed check found it done")
		}
	}
}

func TestMergeCheckRunsInIntegrationWorktree(t *testing.T) {
	tr, _ := runOneTask(t, taskPromptsRoot(t))
	found := false
	for _, r := range records(tr, wf.JournalEffectIntent) {
		var d wf.EffectIntentData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(r.State, "/Merge") || r.State == "Merge" {
			found = true
			if dir := d.Effect.Args["dir"]; dir != ".worktrees/super-auto/s1" {
				t.Errorf("Merge command dir %v, want the integration worktree, not the task worktree", dir)
			}
		}
	}
	if !found {
		t.Error("no Merge command was journaled")
	}
}

// rebaseVisits counts the Rebase issues of a run.
func rebaseVisits(tr *wftest.Trace) int {
	n := 0
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if strings.HasSuffix(r.State, "/Rebase") || r.State == "Rebase" {
			n++
		}
	}
	return n
}

// mergeKeys lists the key ids of the git.merge effects the world applied.
func mergeKeys(w *wftest.World) []string {
	var keys []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" {
			keys = append(keys, e.KeyID())
		}
	}
	return keys
}

// TestMergeConflictTakesRebaseThenLands: the first containment check misses (the
// runtime aborted a conflicting merge), the task takes its one Rebase pass, and
// the merge is retried at the rebased head and lands.
func TestMergeConflictTakesRebaseThenLands(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	steps := append(append(taskScript("h1"), wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: "h2"})), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := rebaseVisits(tr); n != 1 {
		t.Errorf("Rebase visited %d times, want 1 (route %v)", n, tr.Route())
	}
	keys := mergeKeys(w)
	if len(keys) != 2 || !strings.HasSuffix(keys[0], "h1") || !strings.HasSuffix(keys[1], "h2") {
		t.Errorf("git.merge keys %v, want one at h1 then one at the rebased head h2", keys)
	}
	rebase := firstIssued(t, tr)["Rebase"]
	if rebase.Inputs["BRANCH"] != "task-t1" || rebase.Inputs["INTEGRATION_BRANCH"] != "super-auto/s1" ||
		!strings.HasSuffix(rebase.Inputs["WORKTREE"], "/"+rebase.Workspace) || !strings.HasSuffix(rebase.Workspace, ".worktrees/super-auto/s1--task-t1") {
		t.Errorf("Rebase inputs %v in %q, want task-t1 onto super-auto/s1 in the task worktree", rebase.Inputs, rebase.Workspace)
	}
	if strings.Contains(rebase.Prompt, "[BRANCH]") || strings.Contains(rebase.Prompt, "[INTEGRATION_BRANCH]") || strings.Contains(rebase.Prompt, "[WORKTREE]") {
		t.Errorf("Rebase prompt still holds a bracket parameter: %q", rebase.Prompt)
	}
	closed := false
	for _, e := range wftest.Applied(w) {
		closed = closed || (e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "t1")
	}
	if !closed {
		t.Error("t1 was never closed after the rebased merge landed")
	}
}

// TestSecondConflictGoesToBlocker: a merge that still misses after the one
// rebase is not rebased again; the task files its blocker.
func TestSecondConflictGoesToBlocker(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 1, "git", "merge-base", "--is-ancestor")
	steps := append(append(taskScript("h1"), wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: "h2"})),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	if n := rebaseVisits(tr); n != 1 {
		t.Errorf("Rebase visited %d times, want exactly 1 (route %v)", n, tr.Route())
	}
	if keys := mergeKeys(w); len(keys) != 2 {
		t.Errorf("git.merge keys %v, want one before and one after the rebase", keys)
	}
	created := false
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			created = true
			if got := fmt.Sprint(e.Args); !strings.Contains(got, "merge did not land") {
				t.Errorf("blocker bead args %s lack the merge-did-not-land reason", got)
			}
		}
		if e.Adapter == "bd" && e.Op == "close" {
			t.Errorf("a task that never landed was closed: %v", e.Args)
		}
	}
	if !created {
		t.Error("no blocker bead was filed")
	}
}

// TestRebaseBlockedFilesItsReason: a rebase the agent cannot resolve goes to the
// blocker with the agent's reason and is not merged.
func TestRebaseBlockedFilesItsReason(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 1, "git", "merge-base", "--is-ancestor")
	steps := append(taskScript("h1"),
		wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseBlocked, Reason: "calc.go conflicts in intent"}),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	if keys := mergeKeys(w); len(keys) != 1 {
		t.Errorf("git.merge keys %v, want only the pre-rebase merge", keys)
	}
	found := false
	for _, e := range wftest.Applied(w) {
		found = found || (e.Adapter == "bd" && e.Op == "create" && strings.Contains(fmt.Sprint(e.Args), "calc.go conflicts in intent"))
	}
	if !found {
		t.Error("the blocker bead lacks the rebase agent's reason")
	}
}

// TestTaskItemHasNoWriteSet: no source exists for a bead's write set, so the
// item carries only its id and the Round Map declares no per-item fence.
func TestTaskItemHasNoWriteSet(t *testing.T) {
	b, err := json.Marshal(TaskItem{ID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"id":"t1"}` {
		t.Errorf("TaskItem encodes as %s, want only its id", b)
	}
	if round := findState(t, wf.Inspect(Code().Def()), "Round"); round.ItemWrites {
		t.Error("Round declares a per-item write fence with no write set to feed it")
	}
}

// codeEngine drives the code harness on a bare Engine over w, with a clock the
// test advances, for the paged verbs (HandOut) a script cannot reach.
type codeEngine struct {
	e   wf.Executor
	j   wf.Journal
	now time.Time
	run wf.RunID
}

func newCodeEngine(t *testing.T, w *wftest.World) *codeEngine {
	t.Helper()
	ce := &codeEngine{j: wf.MemJournal(), now: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)}
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	h := codeHarness(false)
	ce.e = wf.NewEngine(ce.j, reg, wf.EngineOptions{Defs: []*wf.Def{h}, Clock: func() time.Time { return ce.now }})
	run, err := ce.e.Run(h, harnessParams(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	ce.run = run
	return ce
}

func (ce *codeEngine) handOut(t *testing.T, slots int) []wf.Instruction {
	t.Helper()
	ins, err := ce.e.HandOut(ce.run, slots)
	if err != nil {
		t.Fatal(err)
	}
	return ins
}

func (ce *codeEngine) kind(t *testing.T, k wf.JournalKind) []wf.JournalRecord {
	t.Helper()
	unlock, err := ce.j.Lock(ce.run)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	recs, err := ce.j.Records(ce.run)
	if err != nil {
		t.Fatal(err)
	}
	var out []wf.JournalRecord
	for _, r := range recs {
		if r.Kind == k {
			out = append(out, r)
		}
	}
	return out
}

// The round is a ready-set Map: a bead that becomes ready mid-round is handed
// out, and one closed elsewhere before it started is withdrawn.
func TestCodeRoundPicksUpAndWithdraws(t *testing.T) {
	w := wftest.NewWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
	ce := newCodeEngine(t, w)

	first := ce.handOut(t, 1)
	if len(first) != 1 || !strings.Contains(first[0].Child, "t1") || first[0].Kind != wf.InstructionAgent {
		t.Fatalf("first HandOut = %+v, want t1's first agent unit", first)
	}

	tk.closed["t2"] = true
	tk.beads = append(tk.beads, trackedBead{ID: "t3"})
	wftest.Set(w, bd.Show("t3"), bd.Issue{ID: "t3", Title: "Task t3", Description: "Body of t3", Status: bd.Open})
	second := ce.handOut(t, 1)
	if len(second) != 1 || !strings.Contains(second[0].Child, "t3") || second[0].Kind != wf.InstructionAgent {
		t.Fatalf("second HandOut = %+v, want t3's first agent unit", second)
	}
	wd := ce.kind(t, wf.JournalWithdrawn)
	if len(wd) != 1 {
		t.Fatalf("%d withdrawn records, want 1 (t2)", len(wd))
	}
	var d wf.WithdrawnData
	if err := json.Unmarshal(wd[0].Data, &d); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Name, "t2") || d.Reason != "item left the source" {
		t.Errorf("withdrawn = %+v, want t2's unit, reason %q", d, "item left the source")
	}
}

// A hand-out nobody started expires and the unit is reissued; the reissue is
// prepared on the predecessor's worktree, and the one idempotent worktree
// setup is not repeated.
func TestCodeReissuedUnitReusesWorktree(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	ce := newCodeEngine(t, w)

	first := ce.handOut(t, 1)
	if len(first) != 1 || !strings.HasSuffix(first[0].Name, "#1") {
		t.Fatalf("first HandOut = %+v, want t1's Implement#1", first)
	}
	ce.now = ce.now.Add(3 * time.Minute) // past the 2m hand-out window
	second := ce.handOut(t, 1)
	if len(second) != 1 || !strings.HasSuffix(second[0].Name, "#2") || strings.TrimSuffix(second[0].Name, "#2") != strings.TrimSuffix(first[0].Name, "#1") {
		t.Fatalf("second HandOut = %+v, want the reissued #2 of %s", second, first[0].Name)
	}
	if lost := ce.kind(t, wf.JournalAttemptLost); len(lost) != 1 {
		t.Errorf("%d attempt_lost records, want 1 for the expired hand-out", len(lost))
	}
	if first[0].Workspace == "" || first[0].Workspace != second[0].Workspace {
		t.Errorf("workspaces %q then %q, want the same task worktree", first[0].Workspace, second[0].Workspace)
	}
	var adds []wf.ExternalEffect
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "worktree_add" {
			adds = append(adds, e)
		}
	}
	if len(adds) != 1 || adds[0].Args["recut"] != true || adds[0].Key != wf.KeyOf("task-worktree", "t1") {
		t.Errorf("git.worktree_add effects %v, want one re-cutting setup keyed task-worktree/t1", adds)
	}
}

// sweepArgv lists the argvs of the task-worktree sweep effects a run applied,
// with the script text elided so the data after it is what is asserted on.
func sweepArgv(w *wftest.World) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "shell" && strings.Contains(argvString(e), "task-sweep") {
			out = append(out, strings.ReplaceAll(argvString(e), taskSweepScript, "<task-sweep-script>"))
		}
	}
	return out
}

// TestFinishSweepsTaskWorktrees: a drained launch reaches Finish and sweeps
// this run's task worktrees once, through remove-task-worktree, scoped to the
// run's own task prefix and never to .worktrees/super-auto as a whole.
func TestFinishSweepsTaskWorktrees(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := append(taskScript("h1"), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	got := sweepArgv(w)
	if len(got) != 1 {
		t.Fatalf("task-worktree sweep applied %d times (%q), want once", len(got), got)
	}
	for _, want := range []string{"<task-sweep-script> task-sweep", " s1 super-auto/s1 ", "/super-code/scripts/remove-task-worktree", "/records/sdd/E1-plan/worktrees-kept-"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("sweep argv %q lacks %q", got[0], want)
		}
	}
	if strings.Contains(got[0], "{") {
		t.Errorf("sweep argv carries an unbound placeholder: %q", got[0])
	}
}

// TestFinishSweepDeferredStillSweeps: the caller's DeferSweep skips the test
// sweep, not the worktree sweep.
func TestFinishSweepDeferredStillSweeps(t *testing.T) {
	w := wftest.NewWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := append(taskScript("h1"), wftest.SubmitAt("FinalRev", cleanReview()))
	tr := wftest.New(codeHarness(true), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := sweepArgv(w); len(got) != 1 {
		t.Errorf("deferred-sweep run applied the task-worktree sweep %d times (%q), want once", len(got), got)
	}
}

// TestBlockedAndStalledStopsSweepTaskWorktrees: the stops that skip Finish
// carry the same keyed sweep on the edge into the terminal, since a blocked
// task's worktree is exactly what is left behind.
func TestBlockedAndStalledStopsSweepTaskWorktrees(t *testing.T) {
	v := wf.Inspect(Code().Def())
	for _, route := range []struct{ label, persisted, target string }{
		{"only blocked work remains", "blocked snapshot persisted", "BlockedSnapshot"},
		{"no progress", "stalled snapshot persisted", "StalledSnapshot"},
	} {
		edge := requireRoundSnapshotRoute(t, v, route.label, route.persisted, route.target)
		if !slices.ContainsFunc(edge.Effects, func(ef string) bool { return strings.HasPrefix(ef, "shell.run key=task-worktree-sweep/") }) {
			t.Errorf("RoundEnd %s effects %v lack the task-worktree sweep", route.label, edge.Effects)
		}
	}
}

// sweepRepo builds a repository with the integration branch checked out in its
// integration worktree and returns the workspace root, the integration
// worktree and a runner for the sweep script. remove-task-worktree is a stub
// that records its argv and prints a scripted line per worktree.
func sweepRepo(t *testing.T) (ws, integ string, sweep func(slug string) (kept string, out string, err error)) {
	t.Helper()
	needBash(t)
	ws = t.TempDir()
	home := t.TempDir()
	evalenv.Apply(t, home)
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@t")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@t")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git(ws, "init", "-q", "-b", "main", "main")
	main := filepath.Join(ws, "main")
	git(main, "commit", "-q", "--allow-empty", "-m", "init")
	integ = filepath.Join(ws, ".worktrees/super-auto/s1")
	git(main, "worktree", "add", "-q", "-b", "super-auto/s1", integ)
	add := func(path, branch string) {
		git(main, "worktree", "add", "-q", "-b", branch, filepath.Join(ws, path), "super-auto/s1")
	}
	add(".worktrees/super-auto/s1--task-a", "task-a")    // this run's, scripted removed
	add(".worktrees/super-auto/s1--task-b", "task-b")    // this run's, scripted kept
	add(".worktrees/super-auto/s10--task-c", "task-c")   // another run whose slug shares a prefix
	add(".worktrees/super-auto/other--task-d", "task-d") // another run
	git(main, "branch", "task-merged", "super-auto/s1")  // merged, no worktree: deleted
	git(main, "branch", "task-ahead", "super-auto/s1")
	git(ws, "-C", filepath.Join(ws, ".worktrees/super-auto/s1--task-b"), "commit", "-q", "--allow-empty", "-m", "ahead")

	stub := filepath.Join(ws, "remove-task-worktree")
	script := `echo "$@" >> "$(dirname "$0")/calls.txt"
case "$2" in
  task-a) echo "removed: $1"; echo "deleted: $2" ;;
  task-b) echo "kept: $1 — $2 is not merged into $3"; exit 3 ;;
esac
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	sweep = func(slug string) (string, string, error) {
		keptFile := filepath.Join(integ, "records/sdd/E1-plan/worktrees-kept-i1.txt")
		cmd := exec.Command("bash", "-c", taskSweepScript, "task-sweep", ws, slug, "super-auto/"+slug, stub, "records/sdd/E1-plan/worktrees-kept-i1.txt")
		cmd.Dir = integ
		out, err := cmd.CombinedOutput()
		kept, _ := os.ReadFile(keptFile)
		return string(kept), string(out), err
	}
	return ws, integ, sweep
}

// TestTaskSweepScriptSelectsThisRunsWorktrees: only worktrees under this run's
// slug prefix reach remove-task-worktree (default mode: worktree, branch,
// integration branch); its kept: facts land in the kept file; merged task
// branches without a worktree are deleted and unmerged ones left alone.
func TestTaskSweepScriptSelectsThisRunsWorktrees(t *testing.T) {
	ws, integ, sweep := sweepRepo(t)
	kept, out, err := sweep("s1")
	if err != nil {
		t.Fatalf("sweep script: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(filepath.Join(ws, "calls.txt"))
	wantCalls := fmt.Sprintf("%s/.worktrees/super-auto/s1--task-a task-a super-auto/s1\n%s/.worktrees/super-auto/s1--task-b task-b super-auto/s1\n", ws, ws)
	if string(calls) != wantCalls {
		t.Errorf("remove-task-worktree calls:\n%s\nwant (this run's two task worktrees only, not the integration worktree or other slugs):\n%s", calls, wantCalls)
	}
	wantKept := fmt.Sprintf("%s/.worktrees/super-auto/s1--task-b — task-b is not merged into super-auto/s1\n", ws)
	if kept != wantKept {
		t.Errorf("kept file %q, want %q", kept, wantKept)
	}
	branches, _ := exec.Command("git", "-C", integ, "branch", "--list", "task-*").Output()
	for _, b := range []string{"task-merged"} {
		if strings.Contains(string(branches), b) {
			t.Errorf("merged branch %s without a worktree survived:\n%s", b, branches)
		}
	}
	if !strings.Contains(string(branches), "task-b") || !strings.Contains(string(branches), "task-d") {
		t.Errorf("branches that must stay were deleted:\n%s", branches)
	}
	// A second sweep truncates the kept file rather than appending to it.
	if kept2, out, err := sweep("s1"); err != nil || kept2 != wantKept {
		t.Errorf("second sweep kept %q err %v (%s), want the same single entry", kept2, err, out)
	}
}

// TestTaskSweepScriptRecordsUnverifiedAndFailsOnBadInput: exit 4 is recorded as
// kept without failing the effect; exit 2 fails it.
func TestTaskSweepScriptRecordsUnverifiedAndFailsOnBadInput(t *testing.T) {
	ws, _, sweep := sweepRepo(t)
	stub := filepath.Join(ws, "remove-task-worktree")
	for _, tc := range []struct {
		body, kept string
		fail       bool
	}{
		{"exit 4", ws + "/.worktrees/super-auto/s1--task-a — process inspection unverified\n" + ws + "/.worktrees/super-auto/s1--task-b — process inspection unverified\n", false},
		{"echo bad >&2; exit 2", "", true},
	} {
		if err := os.WriteFile(stub, []byte(tc.body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		kept, out, err := sweep("s1")
		if (err != nil) != tc.fail {
			t.Errorf("%q: script error %v (%s), want failure=%v", tc.body, err, out, tc.fail)
		}
		if kept != tc.kept {
			t.Errorf("%q: kept file %q, want %q", tc.body, kept, tc.kept)
		}
	}
}
