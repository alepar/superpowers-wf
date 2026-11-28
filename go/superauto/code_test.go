package superauto

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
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
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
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
	t.Parallel()
	d := Code().Def()
	if d.Name() != "super-code" {
		t.Fatalf("def name %q, want super-code", d.Name())
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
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
	want := []string{"CodeBlocked", "CodeBudget", "CodeConflictUnresolved", "CodeDrained", "CodeOutage", "CodeStalled"}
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
	t.Parallel()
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
	t.Parallel()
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

// TestTaskMergeIsTheReviewedHead: every task merge merges the accepted
// {head} as a commit and names task-{id} only as the ref to compare.
func TestTaskMergeIsTheReviewedHead(t *testing.T) {
	t.Parallel()
	n := 0
	for _, s := range wf.Inspect(taskChild().Def()).States {
		for _, e := range s.Edges {
			for _, ef := range e.Effects {
				if !strings.HasPrefix(ef, "git.merge ") {
					continue
				}
				n++
				if !strings.Contains(ef, ` commit="{head}"`) || !strings.Contains(ef, ` task_ref="task-{id}"`) {
					t.Errorf("%s: %s, want commit={head} task_ref=task-{id}", s.Path, ef)
				}
			}
		}
	}
	if n != 1 {
		t.Errorf("found %d task merges, want 1 (MergeGuard into Merge; Review, Fix and Rebase all pass the guard)", n)
	}
}

// TestTaskHeadIsChecked: Implement, Review, Fix and Rebase compose the head check; the
// Merge containment check tests the accepted {head}, never task-{id}, under the
// merge lock; the Rebase prompt is given {head} to start from; no typed blocked
// status is left on any task agent (the Blocked class route, which `wf failed
// --class blocked` takes, is the only blocked edge they keep).
func TestTaskHeadIsChecked(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(taskChild().Def())
	for _, name := range []string{"Implement", "Review", "Fix", "Rebase"} {
		if s := findState(t, v, name); !slices.Contains(s.Checks, "head") {
			t.Errorf("%s checks %v, want the head check", name, s.Checks)
		}
	}
	merge := findState(t, v, "Merge")
	if want := []string{"git", "merge-base", "--is-ancestor", "{head}", "refs/heads/super-auto/{slug}"}; !slices.Equal(merge.Argv, want) {
		t.Errorf("Merge argv %v, want %v", merge.Argv, want)
	}
	if len(merge.Locks) == 0 {
		t.Error("Merge holds no lock: the merge and its containment check must run under the merge lock")
	}
	if in := rebaseParams(); !slices.ContainsFunc(in, func(i wf.Input) bool { return reflect.DeepEqual(i, wf.Bound("HEAD", "{head}")) }) {
		t.Errorf("rebaseParams %v do not bind HEAD to {head}", in)
	}
	for _, s := range v.States {
		for _, e := range s.Edges {
			if e.Class == "" && strings.Contains(e.Label, "blocked") && (s.Name == "Implement" || s.Name == "Fix" || s.Name == "Rebase") {
				t.Errorf("%s still routes %q: a blocked agent calls wf failed --class blocked", s.Name, e.Label)
			}
		}
	}
}

func TestCodeTaskLoop(t *testing.T) {
	t.Parallel()
	round := findState(t, wf.Inspect(Code().Def()), "Round")
	if round.Kind != "map" || round.Child != "task" || round.ItemWrites {
		t.Errorf("Round = kind %s child %s itemWrites %v", round.Kind, round.Child, round.ItemWrites)
	}
	cd := taskChild().Def()
	if ps := cd.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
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
	t.Parallel()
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
		if !seen[r] && r != roundPartial && r != roundRequirementConflict { // RoundEnd's, from a blocked round (partialRound)
			t.Errorf("no row produces %q", r)
		}
	}
}

// TestRoundEndUnavailableBacksOffThenOutage pins that the bd reads of RootState
// and RoundEnd share ReadyProbe's backoff-then-outage policy and declare the
// observation they read.
func TestRoundEndUnavailableBacksOffThenOutage(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(Code().Def())
	probe := findState(t, v, "ReadyProbe")
	if probe.Retry == nil || len(probe.Retry.Backoff["unavailable"]) != 3 {
		t.Fatalf("ReadyProbe retry %+v: want the 3-step unavailable backoff", probe.Retry)
	}
	requireCheckedSnapshot(t, v, "OutageSnapshot", "CodeOutage")
	for name, obs := range map[string]string{"RootState": "bd.show", "RoundEnd": "bd.epic_close_eligible"} {
		s := findState(t, v, name)
		// RoundEnd also observes the findings ledger and the conflict producer history.
		if want := map[string]int{"RootState": 1, "RoundEnd": 3}[name]; len(s.Observes) != want || !strings.HasPrefix(s.Observes[0], obs) {
			t.Errorf("%s observes %v, want %d starting with %s", name, s.Observes, want, obs)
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

func codeHarnessOwner(deferSweep bool, owner string, requireObligation ...bool) *wf.Def {
	code := Code()
	if len(requireObligation) != 0 {
		code = buildCode(requireObligation[0])
	}
	return codeHarnessChild(deferSweep, owner, code)
}

func codeHarnessChild(deferSweep bool, owner string, code wf.Child[CodeInput, CodeResult]) *wf.Def {
	h := wf.New("code-harness")
	epic, worktree, tag, ledger := h.Param("epic"), h.Param("worktree"), h.Param("runTag"), h.Param("ledger")
	h.Param("slug")
	h.Param("integrationWorktree")
	wf.Options[Options](h) // the run mode c.autonomous() reads; the tests run autonomous, the entries' mode
	sub := wf.NewSub[harnessRun](h, code, func(c wf.Ctx) CodeInput {
		in := CodeInput{EpicID: c.Param(epic), WorktreePath: c.Param(worktree), RunTag: c.Param(tag), LedgerPath: c.Param(ledger), DeferSweep: deferSweep, RootAcceptance: owner}
		return in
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
		wf.OnExit[CodeConflictUnresolved](sub.To(end(bl), "requirement conflict unresolved")),
		wf.OnExit[CodeStalled](sub.To(end(st), "stalled")),
	)
	return h
}

// skillsRootDir writes the six code prompts into a temp skills root.
func skillsRootDir(t *testing.T) string {
	t.Helper()
	root := fixtureAssets(t)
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
	return map[string]string{measurementExecutableParam: "/fixture/super", "epic": "E1", "worktree": "/wt", "runTag": "tag1", "coordinatorSource": "none: test run", "ledger": "run.md#codeBuckets", "records": "/records",
		"slug": "s1", "integrationWorktree": ".worktrees/super-auto/s1", SuiteParam: "go test ./...", "base": "main", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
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
	if len(argv) == 8 && argv[2] == reportViewWriteScript && argv[3] == "final-review" {
		// The review's view line, then its markdown (writeFinalReviewMD).
		data, err := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
		if err != nil {
			panic(err)
		}
		view, md, _ := bytes.Cut(data, []byte("\n"))
		dir, _ := e.Args["dir"].(string)
		files[snapshotFixturePath(dir, argv[5])] = append(view, '\n')
		files[snapshotFixturePath(dir, argv[4])] = md
		return
	}
	if len(argv) == 5 && argv[3] == "coverage-file" && strings.HasSuffix(argv[4], "/"+FindingsPath) {
		// A ledger write (ledgerWriteEffect): base64 stdin lands at the path.
		data, err := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
		if err != nil {
			panic(err)
		}
		files[snapshotFixturePath("", argv[4])] = data
		return
	}
	if len(argv) == 6 && argv[3] == "ledger-round" {
		// RoundEnd's task-fix dispute write: base64 stdin lands at the path;
		// an empty stdin writes nothing, as the real script does.
		stdin, _ := e.Args["stdin"].(string)
		if stdin != "" {
			data, err := base64.StdEncoding.DecodeString(stdin)
			if err != nil {
				panic(err)
			}
			dir, _ := e.Args["dir"].(string)
			files[snapshotFixturePath(dir, argv[4])] = data
		}
		return
	}
	if len(argv) != 12 || argv[0] != "bash" || argv[1] != "-c" || argv[2] != codeSnapshotScript || argv[3] != "code-snapshot" {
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
	}{{4, "run.md"}, {6, "progress.md"}, {7, "kept.txt"}, {8, "plan.md"}, {10, FormatPath}} {
		argv[slot.index] = filepath.Join(dir, slot.name)
		if data, ok := files[snapshotFixturePath(workingDir, original[slot.index])]; ok {
			if err := os.WriteFile(argv[slot.index], data, 0600); err != nil {
				panic(err)
			}
		}
	}
	// The run record beside run.md (sw-y7pu 6c).
	runSidecar := filepath.Join(filepath.Dir(original[4]), runRecordSidecar)
	if data, ok := files[snapshotFixturePath(workingDir, runSidecar)]; ok {
		if err := os.WriteFile(filepath.Join(dir, runRecordSidecar), data, 0600); err != nil {
			panic(err)
		}
	}
	// The sidecar beside the ledger, and the real writers.
	sidecar := filepath.Join(filepath.Dir(original[6]), progressSidecarName)
	if data, ok := files[snapshotFixturePath(workingDir, sidecar)]; ok {
		if err := os.WriteFile(filepath.Join(dir, progressSidecarName), data, 0600); err != nil {
			panic(err)
		}
	}
	_, source, _, _ := runtime.Caller(0)
	argv[9] = filepath.Join(filepath.Dir(source), "..", "..", "skills", "super-code", "scripts", "progress-ledger.mjs")
	argv[11] = filepath.Join(filepath.Dir(source), "..", "..", "skills", "super-auto", "scripts", "run-record.mjs")
	cmd := exec.Command(argv[0], argv[1:]...)
	stdin, _ := e.Args["stdin"].(string)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("snapshot fixture writer: %v: %s", err, out))
	}
	if data, err := os.ReadFile(filepath.Join(dir, progressSidecarName)); err == nil {
		files[snapshotFixturePath(workingDir, sidecar)] = data
	}
	if data, err := os.ReadFile(filepath.Join(dir, runRecordSidecar)); err == nil {
		files[snapshotFixturePath(workingDir, runSidecar)] = data
	}
	for _, index := range []int{4, 6, 10} {
		data, err := os.ReadFile(argv[index])
		if err != nil {
			panic(err)
		}
		files[snapshotFixturePath(workingDir, original[index])] = data
	}
	// The evidence blob lands beside the ledger when the result is measured.
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(argv[6]), evidenceFile)); err == nil {
		files[snapshotFixturePath(workingDir, filepath.Join(filepath.Dir(original[6]), evidenceFile))] = data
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

// emptyLedgerRead answers the findings ledger observation as for a missing
// file: empty output.
func emptyLedgerRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if len(argv) != 5 || argv[3] != "findings" {
		return nil, false
	}
	raw, _ = json.Marshal(wf.RunResult{})
	return raw, true
}

func (files codeSnapshotFiles) read(d wf.ObservationDesc) (json.RawMessage, bool) {
	if d.Adapter != "shell" || d.Op != "run" {
		return nil, false
	}
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)

	if len(argv) == 5 && argv[3] == "findings" {
		// The ledger observation: a missing file reads as empty output.
		dir, _ := d.Args["dir"].(string)
		raw, _ = json.Marshal(wf.RunResult{Stdout: string(files[snapshotFixturePath(dir, argv[4])])})
		return raw, true
	}
	if len(argv) == 5 && argv[2] == progressFileReadScript {
		// A progress ledger read: a file the fixture has not written is missing.
		dir, _ := d.Args["dir"].(string)
		data, ok := files[snapshotFixturePath(dir, argv[4])]
		r := wf.RunResult{Stdout: string(data)}
		if !ok {
			r = wf.RunResult{Exit: 3}
		}
		raw, _ = json.Marshal(r)
		return raw, true
	}
	if len(argv) == 5 && argv[0] == "node" && argv[2] == "read" && argv[3] == "--run" {
		// The run record's reader (runRecordRead), over the fixture's files.
		dir, _ := d.Args["dir"].(string)
		return files.runState(dir, argv[4]), true
	}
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
// open beads whose blockers are closed and nobody claimed, close-eligible
// lists the epic once nothing is open, and applying bd.close closes a bead.
type tracker struct {
	extraRead func(wf.ObservationDesc) (json.RawMessage, bool)
	beads     []trackedBead
	closed    map[string]bool
	// blockerFor holds each task a blocker bead was filed for; with
	// blockersHold set, as in the real tracker, the blocker keeps it out of bd
	// ready (opt-in: other tests script a blocked task being offered again).
	blockerFor   map[string]bool
	blockersHold bool
	files        codeSnapshotFiles
	reviewWrites map[string]int
	// claimed beads are in_progress (an agent ran bd update --claim): out of
	// ready. claimOnRead claims every listed bead once the run's source has
	// been read, as an implementer that claims its bead.
	claimed     map[string]bool
	claimOnRead bool
	// closedElsewhere beads read as closed on every bd show after the first
	// (TaskBrief's): another agent or a human closed them while the task ran.
	closedElsewhere map[string]bool
	shows           map[string]int
	// reopened lists, in order, the beads ExternalRepair reopened.
	reopened []string
	// liveTree serves epic E1's tree from the tracker's state, claims and
	// closes made outside the run included; off, a test's static Set answers.
	liveTree bool
	// foreign claims are held by "someone-else", the others by "runner".
	foreign map[string]bool
	// surfaced lists, in order, the beads ExternalRepair left alone.
	surfaced []string
	// reclose beads are closed again as soon as they are reopened.
	reclose map[string]bool
	// refixed lists, in order, the tasks RefixPlan sent back to the fix loop.
	refixed []string
	// blockerCause is each blocked task's cause, from its blocker bead;
	// causeFor overrides it, as a step that blocked naming what it needs.
	blockerCause map[string]string
	causeFor     map[string]string
	// clock orders the tracker's writes: when each blocker opened and each
	// bead closed, as bd's created_at and closed_at.
	clock    int
	openedAt map[string]string
	closedAt map[string]string
	// unlanded lists, in order, the fix beads ParkTasks closed unlanded.
	unlanded []string
}

type trackedBead struct {
	ID        string
	BlockedBy string
	// Entry is the ledger entry a fix-loop fix bead covers (its entry line).
	Entry string
}

func newTracker(w *wftest.World, beads ...trackedBead) *tracker {
	tr := &tracker{beads: beads, closed: map[string]bool{}, blockerFor: map[string]bool{}, claimed: map[string]bool{}, files: make(codeSnapshotFiles), reviewWrites: map[string]int{},
		closedElsewhere: map[string]bool{}, shows: map[string]int{}, foreign: map[string]bool{}, blockerCause: map[string]string{}, causeFor: map[string]string{}, openedAt: map[string]string{}, closedAt: map[string]string{}}
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), "tip0")
	for _, b := range beads {
		wftest.Set(w, bd.Show(b.ID), bd.Issue{ID: b.ID, Title: "Task " + b.ID, Description: "Body of " + b.ID, Status: bd.Open})
	}
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if tr.extraRead != nil {
			if raw, ok := tr.extraRead(d); ok {
				return raw, true
			}
		}
		if isArgvRead(d, finishConflictProducersScript) {
			// These tracker fixtures do not carry a producer hold unless a
			// test supplies it explicitly through extraRead.
			raw, _ := json.Marshal(shell.Result{})
			return raw, true
		}
		if raw, ok := tr.files.read(d); ok {
			return raw, true
		}
		if raw, ok := tr.stampRead(d); ok {
			return raw, true
		}
		if raw, ok := fakeHeadRead(d); ok {
			return raw, true
		}
		switch {
		case d.Adapter == "bd" && d.Op == "show":
			id, _ := d.Args["id"].(string)
			if !tr.closedElsewhere[id] {
				return nil, false
			}
			tr.shows[id]++
			if tr.shows[id] == 1 {
				return nil, false
			}
			tr.closed[id] = true // closed for bd ready too, as the real tracker
			raw, _ := json.Marshal(bd.Issue{ID: id, Title: "Task " + id, Description: "Body of " + id, Status: bd.Closed})
			return raw, true
		case d.Adapter == "bd" && d.Op == "ready":
			ready := []TaskItem{}
			for _, b := range tr.beads {
				if !tr.closed[b.ID] && !tr.claimed[b.ID] && !(tr.blockersHold && tr.blockerFor[b.ID]) && (b.BlockedBy == "" || tr.closed[b.BlockedBy]) {
					ready = append(ready, TaskItem{ID: b.ID})
				}
			}
			if tr.claimOnRead {
				for _, it := range ready {
					tr.claimed[it.ID] = true
				}
			}
			raw, _ := json.Marshal(ready)
			return raw, true
		case tr.liveTree && isTreeRead(d):
			// The epic's tree with assignees, as ExternalRepair reads it.
			tree := []treeRow{}
			for _, b := range tr.beads {
				r := treeRow{ID: b.ID, Status: string(bd.Open), Type: "task", Entry: b.Entry}
				if b.Entry != "" {
					// A fix-loop fix bead: its title and the bd adapter's key label for it.
					r.Title = "fix-code-1: " + b.Entry
					r.Labels = append(r.Labels, "sp:E1", keptKeyLabel(issueKeyID("sp:E1", r.Title)))
				}
				for _, id := range tr.refixed {
					if id == b.ID {
						r.Labels = append(r.Labels, fmt.Sprintf("%s%d", refixLabelPrefix, len(r.Labels)+1))
					}
				}
				if b.BlockedBy != "" {
					r.Deps = []string{b.BlockedBy}
				}
				switch {
				case tr.closed[b.ID]:
					r.Status, r.ClosedAt = string(bd.Closed), tr.closedAt[b.ID]
				case tr.claimed[b.ID]:
					r.Status, r.Assignee = string(bd.InProgress), "runner"
					if tr.foreign[b.ID] {
						r.Assignee = "someone-else"
					}
				}
				tree = append(tree, r)
			}
			out, _ := json.Marshal(tree)
			raw, _ := json.Marshal(shell.Result{Stdout: string(out)})
			return raw, true
		case tr.liveTree && isArgvRead(d, refixFactsScript):
			// Each open task's open prerequisites: its blocker (the run's own)
			// while it holds, and an open task it depends on (not owned).
			facts := map[string][]openPrereq{}
			for _, b := range tr.beads {
				if tr.closed[b.ID] || tr.claimed[b.ID] {
					continue
				}
				ps := []openPrereq{}
				if tr.blockerFor[b.ID] {
					p := openPrereq{ID: "blocker-" + b.ID, Owned: true, Cause: tr.blockerCause[b.ID], Opened: tr.openedAt[b.ID]}
					for _, l := range strings.Split(tr.blockerCause[b.ID], "\n") {
						if id, ok := strings.CutPrefix(l, "prerequisite: "); ok {
							p.Prereqs = append(p.Prereqs, id)
						}
					}
					ps = append(ps, p)
				}
				if b.BlockedBy != "" && !tr.closed[b.BlockedBy] {
					ps = append(ps, openPrereq{ID: b.BlockedBy})
				}
				facts[b.ID] = ps
			}
			out, _ := json.Marshal(facts)
			raw, _ := json.Marshal(shell.Result{Stdout: string(out)})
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
	wftest.OnApply(w, tr.apply)
	return tr
}

// tick is the tracker clock's next instant, in bd's timestamp form.
func (tr *tracker) tick() string {
	tr.clock++
	return time.Date(2026, 11, 20, 10, 0, tr.clock, 0, time.UTC).Format(time.RFC3339)
}

// apply is the tracker's effect hook. A test that installs its own OnApply
// (which replaces this one) calls it first.
func (tr *tracker) apply(e wf.ExternalEffect) {
	tr.files.apply(e)
	var argv []string
	raw, _ := json.Marshal(e.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if e.Adapter == "shell" && e.Op == "run" && len(argv) == 8 && argv[2] == reportViewWriteScript && argv[3] == "final-review" {
		dir, _ := e.Args["dir"].(string)
		tr.reviewWrites[snapshotFixturePath(dir, argv[4])]++
	}
	if e.Adapter == "bd" && e.Op == "close" {
		tr.closed[e.Args["id"].(string)] = true
		tr.closedAt[e.Args["id"].(string)] = tr.tick()
	}
	if e.Adapter == "bd" && e.Op == "create" {
		var is bd.Issue
		raw, _ := json.Marshal(e.Args["issue"])
		if json.Unmarshal(raw, &is) == nil {
			if id, ok := strings.CutPrefix(is.Title, "blocker: "); ok {
				tr.blockerFor[id] = true
				if d, ok, err := beadSPData(is); err == nil && ok {
					tr.blockerCause[id] = d.Cause
				}
				if c, ok := tr.causeFor[id]; ok {
					tr.blockerCause[id] = c
				}
				tr.openedAt[id] = tr.tick()
			}
		}
	}
	// ParkTasks closes an unlanded fix bead with its cause.
	if e.Adapter == "shell" && e.Op == "run" && len(argv) >= 5 && argv[2] == unlandedScript {
		tr.closed[argv[4]] = true
		tr.unlanded = append(tr.unlanded, argv[4])
	}
	// RefixPlan's re-fix closes the task's blocker: it is ready again.
	if e.Adapter == "shell" && e.Op == "run" && len(argv) == 8 && argv[2] == refixScript {
		delete(tr.blockerFor, argv[4])
		tr.refixed = append(tr.refixed, argv[4])
	}
	// A reopen, by ClosedCheck's bd.UpdateStatus or ExternalRepair's
	// script, puts the bead back to open: ready again, and read open.
	reopen := func(id string) {
		if tr.reclose[id] {
			return // closed again at once, as by a child that keeps closing it
		}
		delete(tr.closed, id)
		delete(tr.claimed, id)
		delete(tr.closedElsewhere, id)
	}
	// ClosedReopen's guarded bd update (the fake world exits 0 unless a test
	// says otherwise): a closed bead reopens.
	if e.Adapter == "shell" && e.Op == "run" && len(argv) == 7 && argv[0] == "bd" && argv[1] == "update" && argv[6] == "closed" && tr.closed[argv[2]] {
		reopen(argv[2])
	}
	// ExternalRepair's record and a person's reopen, as the real script does
	// them when every guard holds (TestExternalRepairScript runs the real
	// script against a scratch bd, guards included).
	if e.Adapter == "shell" && e.Op == "run" && len(argv) == 8 && argv[2] == externalRepairScript {
		for _, pair := range strings.Fields(argv[6]) {
			id, _, _ := strings.Cut(pair, "=")
			if argv[4] == "record" {
				tr.surfaced = append(tr.surfaced, id)
				continue
			}
			tr.reopened = append(tr.reopened, id)
			reopen(id)
			delete(tr.foreign, id)
		}
	}
}

// isArgvRead reports whether d is a shell read of script.
func isArgvRead(d wf.ObservationDesc, script string) bool {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	return d.Adapter == "shell" && len(argv) > 2 && argv[2] == script
}

// isTreeRead reports whether d is ExternalRepair's tree read.
func isTreeRead(d wf.ObservationDesc) bool {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	return d.Adapter == "shell" && len(argv) > 3 && argv[2] == externalTreeScript
}

// stampRead models both content and write metadata; an identical rewrite is
// observable, while repeated reads without a write remain stable.
func (tr *tracker) stampRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	path, ok := reviewStampPath(argv)
	if !ok {
		return nil, false
	}
	dir, _ := d.Args["dir"].(string)
	key := snapshotFixturePath(dir, path)
	stamp := path + "\n"
	if data, exists := tr.files[key]; exists {
		stamp += fmt.Sprintf("write-%d/%d\n%x\n", tr.reviewWrites[key], len(data), sha256.Sum256(data))
	}
	raw, _ = json.Marshal(wf.RunResult{Stdout: stamp})
	return raw, true
}

// Task heads of the fake-world scripts: full commit SHAs, the only form the
// head check and git.Merge accept.
var (
	headH1 = strings.Repeat("1", 40)
	headH2 = strings.Repeat("2", 40)
	headH3 = strings.Repeat("3", 40)
	headHR = strings.Repeat("a", 40)
	// headSibling is a sibling's commit that landed on the integration branch
	// after the task was cut.
	headSibling = strings.Repeat("c", 40)
	ontoO1      = strings.Repeat("b", 40)
	// headForeign is a commit that resolves but is not one the task reported.
	headForeign = strings.Repeat("e", 40)
)

// implRefused is an Implement answer the head check refuses (it names no
// head): two of them spend Implement's retry budget and file the blocker. A
// blocked implementer has no typed status; it calls `wf failed --class blocked`.
var implRefused = wftest.SubmitAt("Implement", codeImplOut{Status: implDone})

// blockerListRead is the task whose blocker beads d lists
// (blockerListScript, by the bound key ID bd/blocker/<task>/<run>), and
// whether d is that read.
func blockerListRead(d wf.ObservationDesc) (string, bool) {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if d.Adapter != "shell" || len(argv) < 5 || argv[2] != blockerListScript {
		return "", false
	}
	return argv[4], argv[4] != ""
}

// blockerListResult is blockerListScript's output for beads, as bd prints them.
func blockerListResult(beads ...bd.Issue) json.RawMessage {
	type row struct {
		ID          string          `json:"id"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Status      string          `json:"status"`
		Labels      []string        `json:"labels"`
		Metadata    json.RawMessage `json:"metadata,omitempty"`
	}
	rows := []row{}
	for _, b := range beads {
		rows = append(rows, row{b.ID, b.Title, b.Description, string(b.Status), b.Labels, b.Metadata})
	}
	out, _ := json.Marshal(rows)
	raw, _ := json.Marshal(shell.Result{Stdout: string(out)})
	return raw
}

// fakeBlockerRead answers the lookup of a filed blocker bead by its key: the
// bead blocker-<task>.
func fakeBlockerRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	task, ok := blockerListRead(d)
	if !ok {
		return nil, false
	}
	return blockerListResult(bd.Issue{ID: "blocker-" + task, Title: "blocker: " + task, Status: bd.Open, Labels: []string{"blocker", blockerKeyLabelFor(task, "run1")},
		Metadata: spMetadata(spData{Kind: spKindBlocker, Task: task, Run: "run1"})}), true
}

// fakeHeadRead supplies the default reads for task simulations.
func fakeHeadRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	if raw, ok := fakeBlockerRead(d); ok {
		return raw, true
	}
	return fakeCommitRead(d)
}

// Simulated repositories treat test SHAs as valid commits in the tested history.
// Real Git tests below exercise the refusal for commits outside that history.
func fakeCommitRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	if d.Adapter != "git" {
		return nil, false
	}
	switch d.Op {
	case "resolve_commit":
		raw, _ := json.Marshal(d.Args["ref"])
		return raw, true
	case "is_ancestor":
		return json.RawMessage(`true`), true
	}
	return nil, false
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
		wftest.SubmitAt("Sweep", codeSweepOut{Tip: headH1, Line: "sweep @ h1"}),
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

// The e2e shape of item 64: an implementer claims its bead (bd update
// --claim), so the bead leaves bd ready while the task's review waits for
// hand-out. The engine never withdraws a task that has run a unit, so the
// requery after a sibling settles keeps it: its review is not withdrawn ("item
// left the source"), and both tasks review, merge and close.
func TestRoundKeepsAClaimedTask(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	// Two tasks: t1's settling requeries the source while t2, claimed, is
	// still in its round.
	tr0 := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
	tr0.claimOnRead = true
	steps := append(append(taskScript(headH1), taskScript(headH2)...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if n := len(records(tr, wf.JournalWithdrawn)); n != 0 {
		t.Errorf("%d units withdrawn from the round", n)
	}
	if tr.Terminal() != "harnessDrained" || !tr0.closed["t1"] || !tr0.closed["t2"] {
		t.Fatalf("terminal %q, closed %v; want both claimed tasks merged and closed (route %v)", tr.Terminal(), tr0.closed, tr.Route())
	}
}

func TestCodeDrainedScripted(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := append(taskScript(headH1), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)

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
	// Implement sets no wf.Effort of its own: the effort is the standard
	// tier's (sonnet/medium on claude), not a per-state hint.
	if impl.Dispatch.Model != "sonnet" || impl.Dispatch.Effort != "medium" {
		t.Errorf("Implement dispatch %+v, want the standard tier's model sonnet at effort medium", impl.Dispatch)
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
			if err := tr.DecodeValue(d.Result, &res); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := CodeResult{
		Outcome: CodeDrainedOutcome, Ledger: wf.Ref[CodeLedger]{Path: "/records/run.md#codeBuckets"},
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
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "A"}, trackedBead{ID: "B", BlockedBy: "A"})
	steps := append(append(taskScript(headH1), taskScript(headH2)...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)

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
	w := newGateWorld()
	files := make(codeSnapshotFiles)
	wftest.OnApply(w, files.apply)
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if raw, ok := files.read(d); ok {
			return raw, true
		}
		return fakeHeadRead(d)
	})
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
	t.Parallel()
	w := codeNullWorld()
	bad := wftest.SubmitAt("Implement", codeImplOut{})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(
		script(exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)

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
	t.Parallel()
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
	t.Parallel()
	w := newGateWorld()
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), "tip0")
	for _, id := range []string{"t1", "t2"} {
		wftest.Set(w, bd.Show(id), bd.Issue{ID: id, Title: "Task " + id, Status: bd.Open})
	}
	wftest.Set(w, bd.CloseEligible("E1"), []string{})
	// Once both of a round's tasks have filed their blocker beads, every bd
	// ready read fails (no value in the world) until the round's snapshot is
	// written: the round's settle read errs, however many hand-out reads come
	// before it.
	failedRounds, blockers, failing := 0, 0, false
	files := make(codeSnapshotFiles)
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		files.apply(e)
		switch {
		case e.Adapter == "bd" && e.Op == "create":
			if blockers++; blockers%2 == 0 {
				failing = true
				failedRounds++
			}
		case strings.HasPrefix(fmt.Sprint(e.Key), "code-snapshot/"):
			failing = false
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if raw, ok := files.read(d); ok {
			return raw, true
		}
		if d.Adapter != "bd" || d.Op != "ready" || failing {
			return nil, false
		}
		return json.RawMessage(`[{"id":"t1"},{"id":"t2"}]`), true
	})
	var steps []wftest.Step
	for range 3 * 2 {
		steps = append(steps, script(
			exhaust(2, implRefused),
			wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	}
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)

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
	want := []string{"RoundSnapshotWritten[roundExits nullRounds]", "RoundSnapshotWritten[roundExits nullRounds]", "RoundSnapshotWritten[roundExits]"}
	if !slices.Equal(ends, want) {
		t.Errorf("RoundEnd took %v, want %v (two null retries, then the no-progress stall)", ends, want)
	}
	if !slices.Equal(checked, []string{"ExternalRepair", "ExternalRepair", "StalledSnapshot"}) {
		t.Errorf("verified snapshots took %v, want two null retries then StalledSnapshot", checked)
	}
	if failedRounds != 3 {
		t.Errorf("bd ready failed in %d rounds, want 3", failedRounds)
	}
}

// TestNoStubYieldInCode parses code.go and fails on a Yield or Compute closure
// that ignores its Ctx: such a closure cannot read the run, so it is a stub.
func TestNoStubYieldInCode(t *testing.T) {
	t.Parallel()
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

// TestCodeBlockerCarriesReason scripts an INVALID review: it is accepted and
// routed to the Blocker, the blocker bead's description is the Blocker's
// reason with the reviewer's own, triage sees it, and an escalated task ends
// the launch as blocked with the tallies in the result.
func TestCodeBlockerCarriesReason(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	invalid := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "needs the missing schema"})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		invalid,
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}),
	)...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	if got := refusals(t, tr, "Review"); len(got) != 0 || visits(tr, "Review") != 1 {
		t.Errorf("Review refusals %v over %d visits, want the INVALID verdict accepted on the one dispatch", got, visits(tr, "Review"))
	}
	var created bool
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			created = true
			if got := fmt.Sprint(e.Args); !strings.Contains(got, "task t1: stage Review failed: the reviewer returned INVALID: needs the missing schema") {
				t.Errorf("bd.create args %s lack the reason", got)
			}
			if got := fmt.Sprint(e.Args); strings.Contains(got, "only a human") || !strings.Contains(got, "says what blocked the step and what the step needs") {
				t.Errorf("bd.create args %s: want a body that says the cause names what the step needs, for triage and a person alike", got)
			}
		}
	}
	if !created {
		t.Error("no blocker bead was created")
	}
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if r.State == "Triage" {
			d := issuedAt(t, r)
			if !strings.Contains(d.Prompt, "the reviewer returned INVALID: needs the missing schema") || d.Dispatch.Model != "opus" || d.Dispatch.Effort != "high" {
				t.Errorf("Triage instruction %+v lacks the reason or opus/high", d)
			}
		}
	}
	for _, r := range records(tr, wf.JournalChildSettled) {
		var d wf.ChildSettledData
		if json.Unmarshal(r.Data, &d) == nil && d.State == "harnessRun" {
			var res CodeResult
			if err := tr.DecodeValue(d.Result, &res); err != nil {
				t.Fatal(err)
			}
			if res.Counts.Blocked != 1 || res.Counts.StopReason != "blocked" {
				t.Errorf("counts %+v, want one blocked task and stop reason blocked", res.Counts)
			}
		}
	}
}

// blockerReasons returns the description of every bd.create applied in w.
func blockerReasons(w *wftest.World) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			out = append(out, fmt.Sprint(e.Args))
		}
	}
	return out
}

// TestBlockerNamesImplementStage: an implementer refused twice (no head) files
// a blocker bead and a Triage prompt that name stage Implement, not another.
func TestBlockerNamesImplementStage(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	bad := wftest.SubmitAt("Implement", codeImplOut{Status: implDone})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(
		script(exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	got := blockerReasons(w)
	if len(got) != 1 || !strings.Contains(got[0], "task t1: stage Implement failed") {
		t.Errorf("blocker bead args %v, want one naming stage Implement", got)
	}
	triaged := false
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if r.State == "Triage" {
			triaged = true
			if p := issuedAt(t, r).Prompt; !strings.Contains(p, "task t1: stage Implement failed") {
				t.Errorf("Triage prompt lacks the Implement reason: %q", p)
			}
		}
	}
	if !triaged {
		t.Error("Triage was never dispatched")
	}
}

// TestBlockerNamesFixStage: a fix pass refused twice names stage Fix.
func TestBlockerNamesFixStage(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	bad := wftest.SubmitAt("Fix", codeFixOut{Status: fixDone})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1}),
		exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	got := blockerReasons(w)
	if len(got) != 1 || !strings.Contains(got[0], "task t1: stage Fix failed") {
		t.Errorf("blocker bead args %v, want one naming stage Fix", got)
	}
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if r.State == "Triage" {
			if p := issuedAt(t, r).Prompt; !strings.Contains(p, "task t1: stage Fix failed") {
				t.Errorf("Triage prompt lacks the Fix reason: %q", p)
			}
		}
	}
}

// TestBlockerStageScopedToImplementationPass: Review returns INVALID, Triage
// RESOLVEs, then Implement fails twice: the second blocker names Implement
// alone, because the failed-stage counters are zeroed with the RESOLVE.
func TestBlockerStageScopedToImplementationPass(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	invalid := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "needs the missing schema"})
	bad := wftest.SubmitAt("Implement", codeImplOut{Status: implDone})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		invalid,
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageResolve, Detail: "the schema is in the brief: use it"}),
		exhaust(2, bad))...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	var reasons []string
	for _, r := range records(tr, wf.JournalAccepted) {
		if r.State == "Blocker" {
			reasons = append(reasons, string(r.Data))
		}
	}
	if len(reasons) != 2 {
		t.Fatalf("Blocker produced %d reasons %v, want 2", len(reasons), reasons)
	}
	if !strings.Contains(reasons[0], "stage Review failed") {
		t.Errorf("first blocker reason %s, want stage Review", reasons[0])
	}
	if !strings.Contains(reasons[1], "stage Implement failed") || strings.Contains(reasons[1], "stage Review") {
		t.Errorf("second blocker reason %s, want stage Implement only", reasons[1])
	}
}

func TestReduceRoundSourceErrorIsNull(t *testing.T) {
	t.Parallel()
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
	reviewerTokens    = []string{"BASE", "BRIEF_FILE", "COMPLETION_KIND", "DIFF_FILE", "HEAD", "REPORT_FILE", "REVIEW_FILE", "TEST_PATHSPECS", "WORKTREE"}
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
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	assetsRoot := root
	params := harnessParams(t)
	steps := append(lead,
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1, CompletionKind: "implementation", TestPathspecs: "calc_test.go"}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1}),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH2}))
	steps = append(steps, finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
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
	t.Parallel()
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
		// The reviewer's WORKTREE is a shell word (cd [WORKTREE]).
		want := ins.Workspace
		if state == "Review" {
			want = sink.Quote(want)
		}
		if got := ins.Inputs["WORKTREE"]; got != want {
			t.Errorf("%s WORKTREE %q, want the absolute task worktree %q", state, got, want)
		}
	}
	rev := by["Review"].Inputs
	if rev["BASE"] != "tip0" || rev["HEAD"] != headH1 || rev["COMPLETION_KIND"] != "implementation" || rev["TEST_PATHSPECS"] != "calc_test.go" {
		t.Errorf("Review inputs %v lack the observed base, the implementer's head, completion kind and pathspecs", rev)
	}
	if rev["DIFF_FILE"] != "/records/sdd/E1-plan/task-t1-diff.patch" || rev["BRIEF_FILE"] != "/records/sdd/E1-plan/task-t1-brief.md" {
		t.Errorf("Review DIFF_FILE %q BRIEF_FILE %q", rev["DIFF_FILE"], rev["BRIEF_FILE"])
	}
	if want := sink.Argv(slices.Concat([]string{"bash", filepath.Join(taskPromptsRoot(t), "subagent-driven-development/scripts/review-package")}, reviewExcludeFlags(), []string{"--import-trees", filepath.Join(taskPromptsRoot(t), "super-code/scripts/import-trees"), "--declared-dir", "/records/import-patched", "--import-root", "vendor", "--import-root", "third_party", "/records/sdd/E1-plan/task-t1-brief.md", "tip0", headH1, "/records/sdd/E1-plan/task-t1-diff.patch"})).Line(); rev["PACKAGE_COMMAND"] != want {
		t.Errorf("Review PACKAGE_COMMAND %q, want %q", rev["PACKAGE_COMMAND"], want)
	}
}

func TestTaskBranchNamed(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.EffectDone(w, "git", "worktree_add", wf.KeyOf("task-worktree", "t1"))
	steps := append(append([]wftest.Step{wftest.CrashAfterIntent("git", "worktree_add"), wftest.Resume()}, taskScript(headH1)...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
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
	t.Parallel()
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

// A merge the integration worktree refuses (h3c ju3.18: an uncommitted spec
// edit there) cannot drop the task's work: the containment check finds it
// unmerged, the task rebases, and the merge is retried and lands. The
// degraded record says so.
func TestRefusedMergeRebasesAndLands(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	refused := false
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if e.Adapter == "git" && e.Op == "merge" && !refused {
			refused = true
			return "git merge: exit 2: error: Your local changes to the following files would be overwritten by merge"
		}
		return ""
	})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor") // the refused merge left the task unmerged
	steps := append(append(taskScript(headH1), wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1})), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if !refused || tr.Terminal() != "harnessDrained" || rebaseVisits(tr) != 1 {
		t.Fatalf("refused %v, terminal %q, rebases %d, route %v", refused, tr.Terminal(), rebaseVisits(tr), tr.Route())
	}
	if keys := mergeKeys(w); len(keys) != 2 || !strings.HasSuffix(keys[1], headH2) {
		t.Errorf("git.merge keys %v, want the refused one and the rebased one", keys)
	}
	found := false
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalDegraded && strings.Contains(string(r.Data), "sends the unmerged task to Rebase") {
			found = true
		}
	}
	if !found {
		t.Error("the refused merge's degraded record does not say it was routed to Rebase")
	}
}

func TestIntegrationBranchRefusalBlocksTaskBeforeMerge(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	refusal := "integration checkout is detached at a divergent commit"
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if e.Adapter == "shell" && strings.HasPrefix(e.KeyID(), "integration-attach/") {
			return refusal
		}
		return ""
	})
	// Containment reports success in this fixture. The branch refusal still
	// takes precedence and must not close or rebase the task.
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)),
		wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(taskScript(headH1)...)
	if len(mergeKeys(w)) != 0 || rebaseVisits(tr) != 0 {
		t.Fatalf("branch refusal must skip merge and rebase: %v", tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "super-code/task/", "MergeGuard", "Merge", "Blocker")
}

// TestMergeConflictTakesRebaseThenLands: the first containment check misses (the
// runtime aborted a conflicting merge), the task takes its one Rebase pass, and
// the merge is retried at the rebased head and lands.
func TestMergeConflictTakesRebaseThenLands(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	steps := append(append(taskScript(headH1), wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1})), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := rebaseVisits(tr); n != 1 {
		t.Errorf("Rebase visited %d times, want 1 (route %v)", n, tr.Route())
	}
	if got := firstIssued(t, tr)["Rebase"].Inputs["HEAD"]; got != headH1 {
		t.Errorf("Rebase HEAD input %q, want the reviewed head h1 it starts from", got)
	}
	keys := mergeKeys(w)
	if len(keys) != 2 || !strings.HasSuffix(keys[0], headH1) || !strings.HasSuffix(keys[1], headH2) {
		t.Errorf("git.merge keys %v, want one at h1 then one at the rebased head h2", keys)
	}
	rebase := firstIssued(t, tr)["Rebase"]
	if rebase.Inputs["BRANCH"] != "task-t1" || rebase.Inputs["INTEGRATION_BRANCH"] != "super-auto/s1" ||
		rebase.Inputs["WORKTREE"] != rebase.Workspace || !strings.HasSuffix(rebase.Workspace, ".worktrees/super-auto/s1--task-t1") {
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
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 1, "git", "merge-base", "--is-ancestor")
	steps := append(append(taskScript(headH1), wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1})),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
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
			if got := fmt.Sprint(e.Args); !strings.Contains(got, "task t1: stage Merge failed") {
				t.Errorf("blocker bead args %s lack the failed-stage reason", got)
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

// TestRebaseFailedTwiceGoesToBlocker: a rebase that is refused twice (here: it
// names no head) spends its retries, goes to the blocker and is not merged. A
// rebase the agent cannot resolve calls `wf failed --class blocked` instead.
func TestRebaseFailedTwiceGoesToBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 1, "git", "merge-base", "--is-ancestor")
	bad := wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone})
	steps := script(taskScript(headH1), exhaust(2, bad),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	if keys := mergeKeys(w); len(keys) != 1 {
		t.Errorf("git.merge keys %v, want only the pre-rebase merge", keys)
	}
	found := false
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			found = true
			if got := fmt.Sprint(e.Args); !strings.Contains(got, "task t1: stage Rebase failed") {
				t.Errorf("blocker bead args %s lack the failed-stage reason", got)
			}
		}
	}
	if !found {
		t.Error("no blocker bead was filed after the rebase failed twice")
	}
}

// TestTaskItemHasNoWriteSet: no source exists for a bead's write set, so the
// item carries only its id and the Round Map declares no per-item fence.
func TestTaskItemHasNoWriteSet(t *testing.T) {
	t.Parallel()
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
	ce.e = wf.NewEngine(ce.j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootDir(t), Defs: []*wf.Def{h}, Clock: func() time.Time { return ce.now }})
	run, err := ce.e.Run(h, harnessParams(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	ce.run = run
	return ce
}

func (ce *codeEngine) handOut(t *testing.T, n int) []wf.Instruction {
	t.Helper()
	ins, err := ce.e.HandOut(ce.run, n)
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
	t.Parallel()
	w := newGateWorld()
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

// A hand-out nobody started expires and is re-offered under the same name on
// the same worktree. A claimed unit whose child never fetched its prompt is
// lost at the spawn window and reissued; the reissue is prepared on the
// predecessor's worktree, and the one idempotent worktree setup is not repeated.
func TestCodeReissuedUnitReusesWorktree(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	ce := newCodeEngine(t, w)

	first := ce.handOut(t, 1)
	if len(first) != 1 || !strings.HasSuffix(first[0].Name, "#1") {
		t.Fatalf("first HandOut = %+v, want t1's Implement#1", first)
	}
	ce.now = ce.now.Add(3 * time.Minute) // past the 2m hand-out window
	reoffered := ce.handOut(t, 1)
	if len(reoffered) != 1 || reoffered[0].Name != first[0].Name {
		t.Fatalf("second HandOut = %+v, want %s re-offered under the same name", reoffered, first[0].Name)
	}
	if lost := ce.kind(t, wf.JournalAttemptLost); len(lost) != 0 {
		t.Errorf("%d attempt_lost records, want none for an expired hand-out (it is re-offered)", len(lost))
	}
	if first[0].Workspace == "" || first[0].Workspace != reoffered[0].Workspace {
		t.Errorf("workspaces %q then %q, want the same task worktree on re-offer", first[0].Workspace, reoffered[0].Workspace)
	}

	// Claimed by started, never fetched: lost at the 3m spawn window.
	if err := ce.e.Started(ce.run, reoffered[0].Name, wf.Claim{Harness: "claude", Session: "s1"}); err != nil {
		t.Fatal(err)
	}
	ce.now = ce.now.Add(4 * time.Minute)
	second := ce.handOut(t, 1)
	if len(second) != 1 || !strings.HasSuffix(second[0].Name, "#2") || strings.TrimSuffix(second[0].Name, "#2") != strings.TrimSuffix(first[0].Name, "#1") {
		t.Fatalf("third HandOut = %+v, want the reissued #2 of %s", second, first[0].Name)
	}
	if lost := ce.kind(t, wf.JournalAttemptLost); len(lost) != 1 {
		t.Errorf("%d attempt_lost records, want 1 for the unit lost at the spawn window", len(lost))
	}
	if first[0].Workspace != second[0].Workspace {
		t.Errorf("workspaces %q then %q, want the same task worktree", first[0].Workspace, second[0].Workspace)
	}
	var adds []wf.ExternalEffect
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "worktree_add" {
			adds = append(adds, e)
		}
	}
	if len(adds) != 1 || adds[0].Args["recut"] != true || adds[0].KeyID() != "task-worktree/t1" {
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
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := append(taskScript(headH1), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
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
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := append(taskScript(headH1), wftest.SubmitAt("FinalRev", cleanReview()))
	tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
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
	t.Parallel()
	v := wf.Inspect(Code().Def())
	for _, route := range []struct{ label, persisted, target string }{
		// A blocked round goes through RefixPlan (spw-x5r), which re-fixes,
		// parks, or stops blocked when nothing landed in the epic.
		{"only blocked work remains", "blocked snapshot persisted: landed in an earlier launch?", "RefixPlan"},
		{"no progress", "stalled snapshot persisted", "StalledSnapshot"},
	} {
		edge := requireRoundSnapshotRoute(t, v, route.label, route.persisted, route.target)
		if !slices.ContainsFunc(edge.Effects, func(ef string) bool { return strings.HasPrefix(ef, "shell.run key=task-worktree-sweep/") }) {
			t.Errorf("RoundEnd %s effects %v lack the task-worktree sweep", route.label, edge.Effects)
		}
	}
	if stop := invEdge(t, findState(t, v, "RefixPlan"), "blocked with nothing landed in the epic"); stop.To != "BlockedSnapshot" {
		t.Errorf("RefixPlan's nothing-landed stop goes to %s, want BlockedSnapshot", stop.To)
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
	t.Parallel()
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
	t.Parallel()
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

// mergeCommits lists the commit argument of each git.merge the world applied.
func mergeCommits(w *wftest.World) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" {
			out = append(out, fmt.Sprint(e.Args["commit"]))
		}
	}
	return out
}

// refusals lists the refusal reasons journaled at the states ending in state:
// the open-attempt refusals (submission_refused) and the spent ones (refused).
func refusals(t *testing.T, tr *wftest.Trace, state string) []string {
	t.Helper()
	var out []string
	// What the child saw from validate (C5) first, then the refusals done
	// journaled.
	for _, v := range tr.Validations() {
		if v.Result.Class == wf.Refused && (v.State == state || strings.HasSuffix(v.State, "/"+state)) {
			out = append(out, strings.Join(v.Result.Refusal, "; "))
		}
	}
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalRefused && r.Kind != wf.JournalSubmissionRefused {
			continue
		}
		if r.State == state || strings.HasSuffix(r.State, "/"+state) {
			out = append(out, string(r.Data))
		}
	}
	return out
}

// TestDoneAtTaskBaseIsAccepted: the head check is a form check. An implementer
// that reports done with its head at the task base (it committed nothing)
// attests that; the head is a full SHA that resolves, so it is accepted,
// reviewed and merged.
func TestDoneAtTaskBaseIsAccepted(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	base := strings.Repeat("c", 40)
	wftest.Set(w, git.RevParse("/wt", "HEAD"), base)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(taskScript(base), finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := refusals(t, tr, "Implement"); len(got) != 0 {
		t.Errorf("Implement refusals %v, want none: where the head sits is the agent's attestation", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{base}) {
		t.Errorf("merged commits %v, want the reported head", got)
	}
	if got := standaloneSettled(t, tr).Landings; len(got) != 0 {
		t.Errorf("found landing evidence for an empty task range: %+v", got)
	}
}

// TestFixAtTaskBase: a Fix that commits nothing reports the reviewed head. On
// a verification-only task that head is the task base, and it merges. On a task
// reviewed at another head, a Fix head at the task base contradicts the
// reviewed head (the merge would land the base and the task would end merged
// without its change), so it is refused whatever completion kind the Fix
// names; the reviewed head is accepted and is what merges.
func TestFixAtTaskBase(t *testing.T) {
	t.Parallel()
	base := strings.Repeat("c", 40)
	for name, tc := range map[string]struct {
		impl    codeImplOut
		fixKind string
		refused bool
	}{
		"verification-only task":                          {codeImplOut{Status: implDone, Head: base, CompletionKind: "verification-only"}, "verification-only", false},
		"implementation task, fix says verification-only": {codeImplOut{Status: implDone, Head: headH1}, "verification-only", true},
		"implementation task":                             {codeImplOut{Status: implDone, Head: headH1}, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGateWorld()
			newTracker(w, trackedBead{ID: "t1"})
			wftest.Set(w, git.RevParse("/wt", "HEAD"), base)
			steps := []wftest.Step{
				wftest.SubmitAt("Implement", tc.impl),
				wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: tc.impl.Head, Reason: "a.go:1 is wrong"}),
				wftest.ValidateAt("Fix", codeFixOut{Status: fixDone, Head: base, CompletionKind: tc.fixKind}),
				// Nothing committed: the reviewed head.
				wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: tc.impl.Head, CompletionKind: tc.fixKind}),
			}
			tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(steps, finishScript()...)...)
			if tr.Terminal() != "harnessDrained" {
				t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
			}
			got := refusals(t, tr, "Fix")
			switch {
			case !tc.refused && len(got) != 0:
				t.Errorf("Fix refusals %v, want none", got)
			case tc.refused && (len(got) != 1 || !strings.Contains(got[0], "is the task base, not the reviewed head")):
				t.Errorf("Fix refusals %v, want one naming the task base and the reviewed head", got)
			}
			if got := mergeCommits(w); !slices.Equal(got, []string{tc.impl.Head}) {
				t.Errorf("merged commits %v, want the reviewed head", got)
			}
			if got := taskResults(t, tr); len(got) != 1 || got[0].Status != TaskMergedStatus || got[0].Head != tc.impl.Head {
				t.Errorf("task results %+v, want one merged at the reviewed head", got)
			}
		})
	}
}

// taskResults decodes the result every settled task child yielded.
func taskResults(t *testing.T, tr *wftest.Trace) []TaskResult {
	t.Helper()
	var out []TaskResult
	for _, r := range records(tr, wf.JournalChildSettled) {
		var d wf.ChildSettledData
		if json.Unmarshal(r.Data, &d) != nil || !strings.HasPrefix(d.Terminal, "Task") || len(d.Result) == 0 {
			continue
		}
		var res TaskResult
		if err := tr.DecodeValue(d.Result, &res); err != nil {
			t.Fatal(err)
		}
		out = append(out, res)
	}
	return out
}

// TestTaskMergedReportsTheMergedHead: a merged task's result names the commit
// the merge landed: the fix's head after a fix, the rebased head after a
// rebase, and the implementation head only when neither moved it.
func TestTaskMergedReportsTheMergedHead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		steps    []wftest.Step
		conflict bool
		base     string
		head     string
	}{
		"clean review": {taskScript(headH1), false, headH3, headH1},
		"fix commit": {[]wftest.Step{
			wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
			wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1, Reason: "a.go:1 is wrong"}),
			wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH2}),
		}, false, headH3, headH2},
		"rebase": {append(taskScript(headH1), wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1})), true, ontoO1, headH2},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGateWorld()
			newTracker(w, trackedBead{ID: "t1"})
			wftest.Set(w, git.RevParse("/wt", "HEAD"), headH3)
			if tc.conflict {
				wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
			}
			tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(tc.steps, finishScript()...)...)
			if tr.Terminal() != "harnessDrained" {
				t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
			}
			merged := mergeCommits(w)
			if len(merged) == 0 || merged[len(merged)-1] != tc.head {
				t.Fatalf("merged commits %v, want the last to be %s", merged, tc.head)
			}
			if got := taskResults(t, tr); len(got) != 1 || got[0].Status != TaskMergedStatus || got[0].Base != tc.base || got[0].Head != tc.head {
				t.Errorf("task results %+v, want one merged with range %s..%s", got, tc.base, tc.head)
			}
		})
	}
}

// TestRebasedAtOntoIsRefused: a rebase that reports rebased with head equal to
// onto contradicts itself: no task commit is left, so merging that head lands
// nothing and the task would end merged without its change. It is refused,
// and the refusal names the two honest answers: superseded, or blocked with
// BLOCKED_EMPTY. Nothing merges onto.
func TestRebasedAtOntoIsRefused(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	steps := script(taskScript(headH1),
		wftest.ValidateAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: ontoO1, Onto: ontoO1}),
		wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1}),
		finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	got := refusals(t, tr, "Rebase")
	if len(got) != 1 || !strings.Contains(got[0], "superseded") || !strings.Contains(got[0], "BLOCKED_EMPTY") {
		t.Errorf("Rebase refusals %v, want one naming superseded and BLOCKED_EMPTY", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH1, headH2}) {
		t.Errorf("merged commits %v, want the conflicting merge and the rebased head, never onto", got)
	}
}

// TestRebaseOntoIsCanonical: the empty-rebase comparison is of two commit
// names, so onto has the form the head has: a full lowercase SHA. A rebase
// that reports the integration tip as its head and the same SHA in uppercase
// as onto is the empty rebase again, and is refused; so is an abbreviated
// onto and one that is not hex, each with a refusal that names the form. A
// canonical onto that differs from the head is accepted.
func TestRebaseOntoIsCanonical(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	bad := []string{strings.ToUpper(ontoO1), ontoO1[:12], "super-auto/s1"}
	steps := script(taskScript(headH1))
	for _, onto := range bad {
		steps = append(steps, wftest.ValidateAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: ontoO1, Onto: onto}))
	}
	steps = script(steps, wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1}), finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	got := refusals(t, tr, "Rebase")
	if len(got) != len(bad) {
		t.Fatalf("Rebase refusals %v, want one per onto of %v", got, bad)
	}
	for i, onto := range bad {
		if !strings.Contains(got[i], "onto") || !strings.Contains(got[i], onto) || !strings.Contains(got[i], "full commit SHA") {
			t.Errorf("refusal %q for onto %q does not name the form onto must have", got[i], onto)
		}
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH1, headH2}) {
		t.Errorf("merged commits %v, want the conflicting merge and the rebased head, never onto", got)
	}
}

// TestVerificationOnlyEmptyRange: review-package gives an empty range and a
// head that does not descend from the task base the same exit. Only the
// declared form of a verification-only task (head equal to the task base) is
// reviewed without a package; a verification-only report at any other head is
// the INVALID an empty range always was, and goes to the Blocker unreviewed
// and unmerged.
func TestVerificationOnlyEmptyRange(t *testing.T) {
	t.Parallel()
	base := strings.Repeat("c", 40)
	for name, tc := range map[string]struct {
		head     string
		reviewed bool
	}{
		"head at the task base": {base, true},
		"head elsewhere":        {headH1, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGateWorld()
			newTracker(w, trackedBead{ID: "t1"})
			wftest.Set(w, git.RevParse("/wt", "HEAD"), base)
			root := skillsRootDir(t)
			wftest.Exit(w, int(ReviewPackageEmptyRange), "bash", filepath.Join(root, "subagent-driven-development/scripts/review-package"))
			steps := []wftest.Step{wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: tc.head, CompletionKind: completionVerificationOnly})}
			wantTerminal := "harnessBlocked"
			if tc.reviewed {
				steps = script(steps, wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: tc.head}), finishScript())
				wantTerminal = "harnessDrained"
			} else {
				steps = append(steps, wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
			}
			tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(root), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
			if tr.Terminal() != wantTerminal {
				t.Fatalf("terminal %q, want %s (route %v)", tr.Terminal(), wantTerminal, tr.Route())
			}
			if got := slices.ContainsFunc(tr.Route(), func(s string) bool { return strings.HasSuffix(s, "task/Review") }); got != tc.reviewed {
				t.Errorf("reviewed %v, want %v (route %v)", got, tc.reviewed, tr.Route())
			}
			want := []string{}
			if tc.reviewed {
				want = []string{base}
			}
			if got := mergeCommits(w); !slices.Equal(append([]string{}, got...), want) {
				t.Errorf("merged commits %v, want %v", got, want)
			}
		})
	}
}

// TestFixWithoutHeadIsRefused: a fix that reports done without a head is
// refused; the accepted fix's head, not the reviewed one, is what merges.
func TestFixWithoutHeadIsRefused(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := []wftest.Step{
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1}),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDone}),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH2}),
	}
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(steps, finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := refusals(t, tr, "Fix"); len(got) != 1 || !strings.Contains(got[0], `head \"\"`) {
		t.Errorf("Fix refusals %v, want one naming the empty head", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH2}) {
		t.Errorf("merged commits %v, want the fix's head h2", got)
	}
}

// TestReviewCleanMergesAcceptedHead: a CLEAN verdict whose head is a commit
// the head check accepts merges that head.
func TestReviewCleanMergesAcceptedHead(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := []wftest.Step{
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headH1}),
	}
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(steps, finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := refusals(t, tr, "Review"); len(got) != 0 {
		t.Errorf("Review refusals %v, want none", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH1}) {
		t.Errorf("merged commits %v, want the accepted head h1", got)
	}
}

// TestReviewPostDoneHeadIsRefused: a CLEAN verdict whose head is a valid task
// commit but not the accepted implementation head (a post-done commit) is
// refused; the retry naming the accepted head merges.
func TestReviewPostDoneHeadIsRefused(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := []wftest.Step{
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headHR}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headH1}),
	}
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(steps, finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := refusals(t, tr, "Review"); len(got) != 1 || !strings.Contains(got[0], "not the accepted implementation head") {
		t.Errorf("Review refusals %v, want one naming the non-accepted head", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH1}) {
		t.Errorf("merged commits %v, want only the accepted head h1", got)
	}
}

// TestReviewHeadIsRefused: a CLEAN verdict naming a commit other than the one
// the implementer reported (the task base, a foreign commit) is refused before
// the merge by review-head-is-implemented; the next review, with the accepted
// head, merges.
func TestReviewHeadIsRefused(t *testing.T) {
	t.Parallel()
	base := strings.Repeat("c", 40)
	for _, tc := range []struct{ name, head, want string }{
		{"task base", base, "not the accepted implementation head"},
		{"foreign commit", headForeign, "not the accepted implementation head"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newGateWorld()
			newTracker(w, trackedBead{ID: "t1"})
			wftest.Set(w, git.RevParse("/wt", "HEAD"), base)
			steps := []wftest.Step{
				wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
				wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: tc.head}),
				wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headH1}),
			}
			tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(steps, finishScript()...)...)
			if tr.Terminal() != "harnessDrained" {
				t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
			}
			if got := refusals(t, tr, "Review"); len(got) != 1 || !strings.Contains(got[0], tc.want) {
				t.Errorf("Review refusals %v, want one containing %q", got, tc.want)
			}
			if got := mergeCommits(w); !slices.Equal(got, []string{headH1}) {
				t.Errorf("merged commits %v, want only the accepted head h1", got)
			}
		})
	}
}

// TestFixPromptReportsHead pins the fix prompt's head reporting: the Fix pass
// section names `head` as required and what it is, and the Fix instruction's
// typed-result schema requires it. The task review returns the head it
// reviewed, the commit a CLEAN verdict merges.
func TestFixPromptReportsHead(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	review, err := os.ReadFile(filepath.Join(skills, "super-code/task-reviewer-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(review), "- `head`: the commit you reviewed, as the full commit SHA `git rev-parse [HEAD]` prints.") {
		t.Error("the task reviewer prompt does not return the reviewed head")
	}
	raw, err := os.ReadFile(filepath.Join(skills, "super-code/implementer-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, fix, ok := strings.Cut(string(raw), "\n## Fix pass\n")
	if !ok {
		t.Fatal("implementer-prompt.md has no Fix pass section")
	}
	if i := strings.Index(fix, "\n## "); i >= 0 {
		fix = fix[:i]
	}
	_, ret, ok := strings.Cut(fix, "\nReturn: ")
	if !ok || !strings.Contains(ret, "`head` (required: the full commit SHA\n`git rev-parse HEAD`") || !strings.Contains(ret, "merges exactly this commit") {
		t.Errorf("the Fix pass Return line does not instruct reporting the required head: %q", ret)
	}
	tr, _ := runOneTask(t, taskPromptsRoot(t))
	prompt := firstIssued(t, tr)["Fix"].Prompt
	req := regexp.MustCompile(`"required":\s*\[([^\]]*)\]`).FindAllStringSubmatch(prompt, -1)
	if len(req) == 0 || !strings.Contains(req[len(req)-1][1], `"head"`) {
		t.Errorf("the Fix schema does not require head: %v", req)
	}
}

// realGitWorld serves the git adapter and the Merge containment command through
// the real git and shell runtimes over a fixture repository; every other read
// and effect goes to the fake world.
type realGitWorld struct {
	w          *wftest.World
	git, shell wf.AdapterRuntime
}

func (realGitWorld) Ops() []string { return []string{"*"} }

func (m realGitWorld) of(adapter string, args map[string]any) wf.AdapterRuntime {
	if adapter == "git" {
		return m.git
	}
	if argv, _ := args["argv"].([]any); adapter == "shell" && len(argv) >= 3 && argv[0] == "git" && argv[1] == "merge-base" && argv[2] == "--is-ancestor" {
		return m.shell
	}
	// RebaseReset's script and Close's worktree removal run for real, and the
	// Blocker's reads of what a cleanup and a red build left in the records
	// are real.
	var argv []string
	raw, _ := json.Marshal(args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if adapter == "shell" && len(argv) >= 4 && argv[0] == "bash" && (argv[3] == "rebase-reset" || argv[3] == "build-output-tail" || argv[3] == "task-worktree-rm" || argv[3] == "task-worktree-mark") {
		return m.shell
	}
	if adapter == "shell" && len(argv) == 2 && argv[0] == "cat" {
		return m.shell
	}
	return m.w
}

func (m realGitWorld) Read(ws string, d wf.ObservationDesc) (json.RawMessage, error) {
	return m.of(d.Adapter, d.Args).Read(ws, d)
}

func (m realGitWorld) Apply(ws string, e wf.ExternalEffect) (json.RawMessage, error) {
	return m.of(e.Adapter, e.Args).Apply(ws, e)
}

func (m realGitWorld) Check(ws string, e wf.ExternalEffect) (wf.EffectStatus, error) {
	return m.of(e.Adapter, e.Args).Check(ws, e)
}

// gitTaskRun drives one task of the code harness over a real repository: the
// integration checkout is the workspace on branch super-auto/s1, and the test
// plays each agent through answer.
type gitTaskRun struct {
	t    *testing.T
	w    *wftest.World // the fake world behind the real git and shell runtimes
	repo string
	j    wf.Journal
	e    wf.Executor
	run  wf.RunID
}

func newGitTaskRun(t *testing.T) *gitTaskRun {
	t.Helper()
	repo := preflightReadyRepo(t, "super-auto/s1")
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "a", "GIT_AUTHOR_EMAIL": "a@b", "GIT_COMMITTER_NAME": "a", "GIT_COMMITTER_EMAIL": "a@b"} {
		t.Setenv(k, v)
	}
	g := &gitTaskRun{t: t, repo: repo, j: wf.MemJournal()}
	if err := os.WriteFile(filepath.Join(repo, ".git/info/exclude"), []byte(".worktrees/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g.commit(repo, "calc.txt", "one\ntwo\nthree\n")
	w := newGateWorld()
	g.w = w
	newTracker(w, trackedBead{ID: "t1"})
	reg := wf.NewAdapters()
	if err := reg.Register(realGitWorld{w: w, git: git.Runtime(git.Config{}), shell: shell.Runtime(shell.Config{})}); err != nil {
		t.Fatal(err)
	}
	h := codeHarness(false)
	runDir := t.TempDir() // allocated artifacts (the implementer's evidence) live under its records
	g.e = wf.NewEngine(g.j, reg, wf.EngineOptions{Assets: skillsRootDir(t), Defs: []*wf.Def{h}, Workspace: repo, RunDir: func(wf.RunID) string { return runDir }})
	params := harnessParams(t)
	params["worktree"], params["integrationWorktree"] = repo, repo
	params["records"] = t.TempDir() // a real records root: RebaseCleanup writes the blocked cause there and the Blocker reads it back
	run, err := g.e.Run(h, params, nil)
	if err != nil {
		t.Fatal(err)
	}
	g.run = run
	return g
}

// git runs git in dir and returns its trimmed stdout.
func (g *gitTaskRun) git(dir string, args ...string) string {
	g.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		g.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes file in dir, commits it and returns the new HEAD.
func (g *gitTaskRun) commit(dir, file, body string) string {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		g.t.Fatal(err)
	}
	g.git(dir, "add", file)
	g.git(dir, "commit", "-q", "-m", file)
	return g.git(dir, "rev-parse", "HEAD")
}

// taskWorktree is the task worktree the engine cut for t1.
func (g *gitTaskRun) taskWorktree() string {
	return filepath.Join(g.repo, ".worktrees/super-auto/s1--task-t1")
}

// answer submits out to the open agent instruction at state, after running
// act (the agent's work) with the instruction; it fails when state is not open.
func (g *gitTaskRun) answer(state string, act func(wf.Instruction) any) wf.SubmitResult {
	g.t.Helper()
	in := g.openAgent(state)
	raw, err := json.Marshal(act(in))
	if err != nil {
		g.t.Fatal(err)
	}
	res, err := g.e.Submit(g.run, wf.Submission{Token: in.Token, Child: in.Child, Output: raw})
	if err != nil {
		g.t.Fatal(err)
	}
	return res
}

func (g *gitTaskRun) openAgent(state string) wf.Instruction {
	g.t.Helper()
	ins, err := g.e.Next(g.run, "")
	if err != nil {
		g.t.Fatal(err)
	}
	for _, in := range ins {
		if in.Kind == wf.InstructionAgent && pathMatches(in.State, state) {
			return in
		}
	}
	g.t.Fatalf("no open %s instruction; open: %+v", state, ins)
	return wf.Instruction{}
}

// openStates drives the run and lists the states of its open agent instructions.
func (g *gitTaskRun) openStates() []string {
	g.t.Helper()
	ins, err := g.e.Next(g.run, "")
	if err != nil {
		g.t.Fatal(err)
	}
	var out []string
	for _, in := range ins {
		out = append(out, in.State)
	}
	return out
}

// mutations is the post_done_mutation records of the run.
func (g *gitTaskRun) mutations() []wf.PostDoneMutationData {
	g.t.Helper()
	unlock, err := g.j.Lock(g.run)
	if err != nil {
		g.t.Fatal(err)
	}
	defer unlock()
	recs, err := g.j.Records(g.run)
	if err != nil {
		g.t.Fatal(err)
	}
	var out []wf.PostDoneMutationData
	for _, r := range recs {
		if r.Kind == wf.JournalPostDoneMutation {
			var d wf.PostDoneMutationData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				g.t.Fatal(err)
			}
			out = append(out, d)
		}
	}
	return out
}

// pathMatches reports whether the qualified state ends in the path elements of
// path.
func pathMatches(state, path string) bool { return state == path || strings.HasSuffix(state, "/"+path) }

// implementAndReview plays the implementer (one commit changing calc.txt's
// first line) and returns its head; the review is left open.
func (g *gitTaskRun) implement() string {
	g.t.Helper()
	var head string
	res := g.answer("Implement", func(wf.Instruction) any {
		head = g.commit(g.taskWorktree(), "calc.txt", "ONE\ntwo\nthree\n")
		return codeImplOut{Status: implDone, Head: head, CompletionKind: "implementation", TestPathspecs: "calc.txt"}
	})
	if res.Class != wf.Accepted {
		g.t.Fatalf("Implement %+v, want accepted", res)
	}
	return head
}

func TestImplementRefusesCommitOutsideTaskHistory(t *testing.T) {
	g := newGitTaskRun(t)
	unrelated := g.git(g.repo, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
	h := &harness{t: t, e: g.e}
	refuseOpenAt(t, h, g.run, "Implement", codeImplOut{Status: implDone, Head: unrelated}, "head", "not reachable", "HEAD")
	g.implement()
}

// TestPostDoneCommitIsNotMerged: the implementer commits again on task-t1 after
// review CLEAN. The merge lands the reviewed head, so the integration tree is
// exactly the reviewed tree, and post_done_mutation names the moved ref.
func TestPostDoneCommitIsNotMerged(t *testing.T) {
	g := newGitTaskRun(t)
	head := g.implement()
	var rogue string
	g.answer("Review", func(wf.Instruction) any {
		rogue = g.commit(g.taskWorktree(), "rogue.txt", "after done\n")
		return codeReviewVerdict{Verdict: verdictClean, Head: head}
	})
	if open := g.openStates(); slices.ContainsFunc(open, func(s string) bool { return pathMatches(s, "Rebase") }) {
		t.Fatalf("open %v: the clean merge did not land", open)
	}
	if got, want := g.git(g.repo, "rev-parse", "HEAD^{tree}"), g.git(g.repo, "rev-parse", head+"^{tree}"); got != want {
		t.Errorf("integration tree %s, want the reviewed head's tree %s", got, want)
	}
	if out, err := exec.Command("git", "-C", g.repo, "merge-base", "--is-ancestor", rogue, "HEAD").CombinedOutput(); err == nil {
		t.Errorf("the post-done commit %s reached the integration branch (%s)", rogue, out)
	}
	m := g.mutations()
	if len(m) != 1 || m[0].TaskRef != "task-t1" || m[0].RefTarget != rogue || m[0].Commit != head {
		t.Errorf("post_done_mutation %+v, want one: task-t1 at %s, merged %s", m, rogue, head)
	}
}

// TestUnmovedTaskRefJournalsNoPostDoneMutation: nothing commits on task-t1
// after done, so the merge lands the reviewed head and journals no
// post_done_mutation.
func TestUnmovedTaskRefJournalsNoPostDoneMutation(t *testing.T) {
	g := newGitTaskRun(t)
	head := g.implement()
	g.answer("Review", func(wf.Instruction) any {
		return codeReviewVerdict{Verdict: verdictClean, Head: head}
	})
	if open := g.openStates(); slices.ContainsFunc(open, func(s string) bool { return pathMatches(s, "Rebase") }) {
		t.Fatalf("open %v: the clean merge did not land", open)
	}
	if got, want := g.git(g.repo, "rev-parse", "HEAD^{tree}"), g.git(g.repo, "rev-parse", head+"^{tree}"); got != want {
		t.Errorf("integration tree %s, want the reviewed head's tree %s", got, want)
	}
	if m := g.mutations(); len(m) != 0 {
		t.Errorf("post_done_mutation %+v, want none for an unmoved task ref", m)
	}
}

// TestRebaseStartsFromAcceptedHead: after done the agent commits on task-t1, a
// sibling's conflicting change lands, and the merge conflicts. Rebase is given
// the reviewed head, resets to it, rebases onto the integration tip and, while
// it works, the integration branch moves again. The rebased head still merges
// (under the merge lock Merge holds): the integration branch then has the
// reviewed change, both sibling commits and not the post-done commit.
func TestRebaseStartsFromAcceptedHead(t *testing.T) {
	g := newGitTaskRun(t)
	head := g.implement()
	g.answer("Review", func(wf.Instruction) any {
		g.commit(g.repo, "calc.txt", "uno\ntwo\nthree\n") // a sibling merge that conflicts
		return codeReviewVerdict{Verdict: verdictClean, Head: head}
	})
	in := g.openAgent("Rebase")
	wt := g.taskWorktree()
	if in.Inputs["HEAD"] != head {
		t.Errorf("Rebase HEAD input %q, want the reviewed head %s", in.Inputs["HEAD"], head)
	}
	// The workflow (RebaseReset) checked task-t1 is at the accepted head.
	if got, br := g.git(wt, "rev-parse", "HEAD"), g.git(wt, "symbolic-ref", "--short", "HEAD"); got != head || br != "task-t1" {
		t.Fatalf("the Rebase agent starts at %s on %s, want the accepted head %s on task-t1", got, br, head)
	}
	onto := g.git(wt, "rev-parse", "super-auto/s1")
	rebaseOnto := func(base string) string {
		t.Helper()
		if out, err := exec.Command("git", "-C", wt, "rebase", base).CombinedOutput(); err == nil {
			t.Fatalf("rebase onto the conflicting sibling did not conflict: %s", out)
		}
		if err := os.WriteFile(filepath.Join(wt, "calc.txt"), []byte("ONE uno\ntwo\nthree\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g.git(wt, "add", "calc.txt")
		g.git(wt, "-c", "core.editor=true", "rebase", "--continue")
		return g.git(wt, "rev-parse", "HEAD")
	}
	rebased := rebaseOnto(onto)
	newIntegrationTip := g.commit(g.repo, "other.txt", "moved on\n") // the integration branch moves during the rebase
	h := &harness{t: t, e: g.e}
	outsideIntegration := g.git(wt, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
	refuseOpenAt(t, h, g.run, "Rebase", codeRebaseOut{Status: rebaseDone, Head: rebased, Onto: outsideIntegration},
		"onto", "not reachable", "refs/heads/super-auto/")
	refuseOpenAt(t, h, g.run, "Rebase", codeRebaseOut{Status: rebaseSuperseded, Head: onto, Onto: onto, By: rebased + " task-only change"},
		"by", "not reachable", "refs/heads/super-auto/")
	t.Run("onto must be in the rebased head", func(t *testing.T) {
		refuseOpenAt(t, h, g.run, "Rebase", codeRebaseOut{Status: rebaseDone, Head: rebased, Onto: newIntegrationTip},
			"onto", "not reachable from reported head")
	})
	t.Run("superseding commit must be in onto", func(t *testing.T) {
		refuseOpenAt(t, h, g.run, "Rebase", codeRebaseOut{Status: rebaseSuperseded, Head: onto, Onto: onto, By: newIntegrationTip + " later change"},
			"by", "not reachable from reported onto")
	})
	corrected := codeRebaseOut{Status: rebaseDone, Head: rebased, Onto: onto}
	raw, err := json.Marshal(corrected)
	if err != nil {
		t.Fatal(err)
	}
	if validated, err := g.e.Validate(g.run, in.Name, wf.Submission{Output: raw}); err != nil || validated.Class != wf.Accepted {
		t.Fatalf("valid report after integration advanced: %+v, %v", validated, err)
	}
	done := func(unit wf.Instruction, out codeRebaseOut) wf.SubmitResult {
		t.Helper()
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		res, err := g.e.Done(g.run, unit.Name, wf.Submission{Output: raw})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if refused := done(in, codeRebaseOut{Status: rebaseDone, Head: rebased[:39], Onto: onto}); refused.Class != wf.Refused {
		t.Fatalf("truncated rebase head: %+v, want refusal", refused)
	}
	retry := g.openAgent("Rebase")
	if retry.Name == in.Name || g.git(wt, "rev-parse", "HEAD") != head {
		t.Fatalf("refused Done should reissue Rebase with its worktree restored to %s", head)
	}
	if previous := g.git(wt, "rev-parse", "task-t1-prev-rebase"); previous != rebased {
		t.Fatalf("cleanup saved tip %s, want rejected rebase tip %s", previous, rebased)
	}
	rebased = rebaseOnto(newIntegrationTip)
	res := done(retry, codeRebaseOut{Status: rebaseDone, Head: rebased, Onto: newIntegrationTip})
	if res.Class != wf.Accepted {
		t.Fatalf("Rebase %+v, want accepted", res)
	}
	if open := g.openStates(); slices.ContainsFunc(open, func(s string) bool { return pathMatches(s, "Triage") || pathMatches(s, "Rebase") }) {
		t.Fatalf("open %v: the rebased head did not land", open)
	}
	if _, err := exec.Command("git", "-C", g.repo, "merge-base", "--is-ancestor", rebased, "HEAD").CombinedOutput(); err != nil {
		t.Errorf("the rebased head %s is not on the integration branch", rebased)
	}
	for file, want := range map[string]string{"calc.txt": "ONE uno\ntwo\nthree\n", "other.txt": "moved on\n"} {
		if got, err := os.ReadFile(filepath.Join(g.repo, file)); err != nil || string(got) != want {
			t.Errorf("integration %s = %q (%v), want %q", file, got, err, want)
		}
	}

}

// TestPostDoneCommitStopsTheRebaseAtTheBlocker: a commit made on task-t1
// after the accepted head (here, after review) is not the run's to drop: the
// rebase is never offered, the task goes to the Blocker, and the commit stays
// on task-t1 in the untouched worktree.
func TestPostDoneCommitStopsTheRebaseAtTheBlocker(t *testing.T) {
	g := newGitTaskRun(t)
	head := g.implement()
	var later string
	g.answer("Review", func(wf.Instruction) any {
		later = g.commit(g.taskWorktree(), "later.txt", "after done\n")
		g.commit(g.repo, "calc.txt", "uno\ntwo\nthree\n") // a sibling merge that conflicts
		return codeReviewVerdict{Verdict: verdictClean, Head: head}
	})
	open := g.openStates()
	if slices.ContainsFunc(open, func(s string) bool { return pathMatches(s, "Rebase") }) || !slices.ContainsFunc(open, func(s string) bool { return pathMatches(s, "Triage") }) {
		t.Fatalf("open %v: want the Blocker's triage and no Rebase", open)
	}
	if tip := g.git(g.taskWorktree(), "rev-parse", "task-t1"); tip != later {
		t.Errorf("task-t1 is at %s, want the post-done commit %s kept", tip, later)
	}
	if _, err := os.Stat(filepath.Join(g.taskWorktree(), "later.txt")); err != nil {
		t.Errorf("the post-done commit's file left the worktree: %v", err)
	}
}

// TestBlockedRebaseReachesTheBlockerWithACleanWorktree: an agent that cannot
// resolve the conflict ends its own rebase (git rebase --abort) and fails
// blocked; the run reaches the Blocker's triage with task-t1 at the accepted
// head and the agent's cause on the blocker bead. An agent that leaves its
// rebase in progress instead reaches the same place: RebaseCleanup ends the
// rebase, so the next pass starts from the accepted head.
func TestBlockedRebaseReachesTheBlockerWithACleanWorktree(t *testing.T) {
	for _, abort := range []bool{true, false} {
		t.Run(fmt.Sprintf("agent aborts %v", abort), func(t *testing.T) {
			g := newGitTaskRun(t)
			head := g.implement()
			g.answer("Review", func(wf.Instruction) any {
				g.commit(g.repo, "calc.txt", "uno\ntwo\nthree\n") // a sibling merge that conflicts
				return codeReviewVerdict{Verdict: verdictClean, Head: head}
			})
			ins, err := g.e.Next(g.run, "")
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(ins, func(in wf.Instruction) bool { return in.Kind == wf.InstructionAgent && pathMatches(in.State, "Rebase") })
			if i < 0 {
				t.Fatalf("no open Rebase instruction; open: %+v", ins)
			}
			wt := g.taskWorktree()
			if out, err := exec.Command("git", "-C", wt, "rebase", g.git(wt, "rev-parse", "super-auto/s1")).CombinedOutput(); err == nil {
				t.Fatalf("rebase onto the conflicting sibling did not conflict: %s", out)
			}
			if abort {
				g.git(wt, "rebase", "--abort")
			}
			res, err := g.e.FailedAs(g.run, ins[i].Name, "BLOCKED_CONFLICT: calc.txt: both sides rewrite line one", wf.FailBlocked)
			if err != nil {
				t.Fatal(err)
			}
			if res.Class == wf.Accepted {
				t.Fatalf("a blocked rebase was accepted: %+v", res)
			}
			if open := g.openStates(); !slices.ContainsFunc(open, func(s string) bool { return pathMatches(s, "Triage") }) {
				t.Fatalf("open %v: the blocked rebase did not reach the Blocker's triage", open)
			}
			// The agent's reason reaches the blocker bead verbatim, although
			// the task came through RebaseCleanup.
			if got := blockerReasons(g.w); len(got) != 1 || !strings.Contains(got[0], "task t1: stage Rebase blocked: BLOCKED_CONFLICT: calc.txt: both sides rewrite line one\n") {
				t.Errorf("blocker bead args %v, want the rebase agent's cause verbatim", got)
			}
			if fileExists(filepath.Join(g.git(wt, "rev-parse", "--absolute-git-dir"), "rebase-merge")) {
				t.Errorf("a rebase is in progress after the cleanup (the agent's abort = %v)", abort)
			}
			if got, br := g.git(wt, "rev-parse", "HEAD"), g.git(wt, "symbolic-ref", "--short", "HEAD"); got != head || br != "task-t1" {
				t.Errorf("task worktree at %s on %s, want the accepted head %s on task-t1", got, br, head)
			}
		})
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// The implement and fix states share implementer-prompt.md: it forbids
// claiming, re-statusing or closing run-owned beads, whatever the project's
// own beads guidance says (item 64).
func TestImplementerPromptForbidsBeadStatusWrites(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", "implementer-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{"Never claim (`bd update --claim`), change the status of, or close the task bead or any other bead of the run's epic",
		"even where the project's AGENTS.md, CLAUDE.md or beads guidance tells agents to claim work"} {
		if !strings.Contains(text, want) {
			t.Errorf("implementer-prompt.md lacks %q", want)
		}
	}
}

// Section B (item 78): the filed blocker bead blocks its task by an edge, so
// bd ready tells the truth (the task and its dependents are not ready), and it
// is written for the human who clears it: the cause verbatim, what to do and
// how to resume.
func TestBlockerBeadEdgesItsTask(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	invalid := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "needs the missing schema"})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		invalid,
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}),
	)...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	var desc string
	var edged bool
	for _, e := range wftest.Applied(w) {
		switch {
		case e.Adapter == "bd" && e.Op == "create":
			raw, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(raw, &is)
			desc = is.Description
			if is.Parent != "" {
				t.Errorf("the blocker bead has a parent %s: it would join the epic's work", is.Parent)
			}
		case e.Adapter == "bd" && e.Op == "dep_add":
			edged = e.Args["dependent"] == "t1" && e.Args["blocker"] == "blocker-t1"
			if !edged {
				t.Errorf("dep_add %v, want t1 blocked by blocker-t1", e.Args)
			}
		}
	}
	if !edged {
		t.Errorf("no edge from the task to its blocker bead; applied %v", appliedOps(w))
	}
	for _, want := range []string{"task t1: stage Review failed", "What to do:", "close this bead", "makes t1 ready again", "Resume:"} {
		if !strings.Contains(desc, want) {
			t.Errorf("blocker description lacks %q:\n%s", want, desc)
		}
	}
}

// A RESOLVEd task carries no blocker edge: after a clean re-review it merges
// and its Close is not refused as blocked (real bd refuses to close a bead
// with an open blocker), so it ends done, not quarantined.
func TestResolvedTaskCarriesNoBlockerEdge(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tr0 := newTracker(w, trackedBead{ID: "t1"})
	invalid := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "needs the schema"})
	steps := script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}), invalid,
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageResolve, Detail: "the schema is in the brief: use it"}),
		taskScript(headH2), finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "dep_add" {
			t.Errorf("a RESOLVEd task was edged to its blocker: %v", e.Args)
		}
	}
	if tr.Terminal() != "harnessDrained" || !tr0.closed["t1"] {
		t.Fatalf("terminal %q, t1 closed %v; want the resolved task merged and closed (route %v)", tr.Terminal(), tr0.closed["t1"], tr.Route())
	}
}

// A task held again after a human cleared its blocker in this run reopens
// the same bead before edging, so the hold is real again.
func TestReblockedTaskReopensItsBlocker(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	files := make(codeSnapshotFiles)
	wftest.OnApply(w, files.apply)
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if task, ok := blockerListRead(d); ok && task == "t1" {
			return blockerListResult(bd.Issue{ID: "blocker-t1", Status: bd.Closed}), true
		}
		if raw, ok := files.read(d); ok {
			return raw, true
		}
		return fakeHeadRead(d)
	})
	invalid := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "needs the schema"})
	wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}), invalid,
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	var ops []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && (e.Op == "update_status" || e.Op == "dep_add") {
			ops = append(ops, e.Op+":"+fmt.Sprint(e.Args["id"], e.Args["status"], e.Args["blocker"]))
		}
	}
	if len(ops) != 2 || !strings.HasPrefix(ops[0], "update_status:blocker-t1open") || !strings.HasSuffix(ops[1], "blocker-t1") {
		t.Errorf("applied %v, want the blocker reopened, then the edge", ops)
	}
}

// buildParams is harnessParams with a build-command set.
func buildParams(t *testing.T) map[string]string {
	p := harnessParams(t)
	p[BuildParam] = "make build"
	return p
}

// routeVisits counts the visits of one state in a run's route.
func routeVisits(tr *wftest.Trace, state string) int {
	n := 0
	for _, s := range tr.Route() {
		if s == state || strings.HasSuffix(s, "/"+state) {
			n++
		}
	}
	return n
}

// runBuildTask runs one task that is implemented and reviewed clean, then the
// extra steps.
func runBuildTask(t *testing.T, params map[string]string, w *wftest.World, extra ...wftest.Step) *wftest.Trace {
	t.Helper()
	steps := append(taskScript(headH1), extra...)
	return wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(params), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
}

// The definition: TaskPrepare, Rebase, Merge, BuildCheck and BuildReset hold the
// merge lock (spec III), and BuildCheck builds in the integration worktree.
func TestBuildStatesHoldTheMergeLock(t *testing.T) {
	t.Parallel()
	task := wf.Inspect(taskChild().Def())
	for _, name := range []string{"TaskPrepare", "Rebase", "Merge", "BuildCheck", "BuildReset"} {
		if s := findState(t, task, name); !slices.Contains(s.Locks, "merge") {
			t.Errorf("%s locks = %v, want merge", name, s.Locks)
		}
	}
	if want := []string{"bash", "-c", "{build-command}"}; !slices.Equal(findState(t, task, "BuildCheck").Argv, want) {
		t.Errorf("BuildCheck argv %v, want %v", findState(t, task, "BuildCheck").Argv, want)
	}
	if ps := taskChild().Def().Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Errorf("task lint problems: %v", ps)
	}
}

// Without build-command the merge goes straight to Close: no BuildCheck.
func TestNoBuildCommandSkipsBuildCheck(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	tr := runBuildTask(t, harnessParams(t), w, finishScript()...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "BuildCheck"); n != 0 {
		t.Errorf("BuildCheck visited %d times with no build-command (route %v)", n, tr.Route())
	}
}

// A green build closes the task; BuildReset and Rebase never run.
func TestGreenBuildCloses(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	tr := runBuildTask(t, buildParams(t), w, finishScript()...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if routeVisits(tr, "BuildCheck") != 1 || routeVisits(tr, "BuildReset") != 0 || rebaseVisits(tr) != 0 {
		t.Errorf("route %v, want one BuildCheck and no BuildReset or Rebase", tr.Route())
	}
}

// A red build resets the merge and takes the task's one Rebase pass; the merge
// is retried at the rebased head and the next build is green. The Rebase agent
// is given the failed build's output.
func TestRedBuildResetsAndRebases(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "bash", "-c", "make build")
	wftest.Stdout(w, "dup.go:3: Foo redeclared\n", "bash", "-c", "make build")
	tr := runBuildTask(t, buildParams(t), w,
		append([]wftest.Step{wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1})}, finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if routeVisits(tr, "BuildCheck") != 2 || routeVisits(tr, "BuildReset") != 1 || rebaseVisits(tr) != 1 {
		t.Errorf("route %v, want BuildCheck x2, BuildReset x1, Rebase x1", tr.Route())
	}
	if keys := mergeKeys(w); len(keys) != 2 || !strings.HasSuffix(keys[0], headH1) || !strings.HasSuffix(keys[1], headH2) {
		t.Errorf("git.merge keys %v, want one at h1 then one at the rebased head h2", keys)
	}
	want := []TaskLanding{{ID: "t1", Base: ontoO1, Head: headH2}}
	if got := standaloneSettled(t, tr).Landings; !slices.Equal(got, want) {
		t.Errorf("landings %+v, want the accepted build-fix range %+v", got, want)
	}
	log := "/records/sdd/E1-plan/task-t1-build-" + headH1 + ".log"
	if got := firstIssued(t, tr)["Rebase"].Inputs["BUILD_OUTPUT"]; got != log {
		t.Errorf("Rebase BUILD_OUTPUT %q, want %q", got, log)
	}
	wrote := false
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "shell" && e.Op == "run" && strings.HasPrefix(e.KeyID(), "build-output/t1/"+headH1+"/") {
			wrote = true
			if a := argvOf(e); a[len(a)-1] != log {
				t.Errorf("build output written to %q, want %q", a[len(a)-1], log)
			}
		}
	}
	if !wrote {
		t.Error("the red build's output was never written for the Rebase agent")
	}
}

// A second red build resets the tip again and goes to the Blocker, naming the
// Build stage; the Rebase pass is not repeated.
func TestSecondRedBuildGoesToBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), ontoO1)
	wftest.Exit(w, 1, "bash", "-c", "make build")
	tr := runBuildTask(t, buildParams(t), w,
		wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1}),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	if routeVisits(tr, "BuildReset") != 2 || rebaseVisits(tr) != 1 {
		t.Errorf("route %v, want BuildReset x2 (the tip is reset both times) and Rebase x1", tr.Route())
	}
	if got := standaloneSettled(t, tr).Landings; len(got) != 0 {
		t.Errorf("found landing evidence for rolled-back merge: %+v", got)
	}
	created := false
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			created = true
			if got := fmt.Sprint(e.Args); !strings.Contains(got, "task t1: stage Build failed") {
				t.Errorf("blocker bead args %s lack the Build stage", got)
			}
		}
		if e.Adapter == "bd" && e.Op == "close" {
			t.Errorf("a task whose build stayed red was closed: %v", e.Args)
		}
	}
	if !created {
		t.Error("no blocker bead was filed")
	}
}

// A red build has its own budget (spw-x5r): a merge conflict earlier in the
// pass spends the conflict rebase, and the red build after the rebased merge
// still takes its build-fix rebase, with the build output, before any
// Blocker. The task lands.
func TestRedBuildAfterAConflictRebaseStillGetsItsFix(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	wftest.ExitOnce(w, 1, "bash", "-c", "make build")
	tr := runBuildTask(t, buildParams(t), w, append([]wftest.Step{
		wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1}),
		wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH3, Onto: ontoO1}),
	}, finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if rebaseVisits(tr) != 2 || routeVisits(tr, "BuildReset") != 1 || routeVisits(tr, "Blocker") != 0 {
		t.Errorf("route %v, want a conflict Rebase, then BuildReset and a build-fix Rebase, no Blocker", tr.Route())
	}
	if keys := mergeKeys(w); len(keys) != 3 || !strings.HasSuffix(keys[2], headH3) {
		t.Errorf("git.merge keys %v, want the last at the build-fixed head h3", keys)
	}
}

// A foreign tip (BuildReset exit 3) goes to the Blocker without a Rebase.
func TestBuildResetForeignTipGoesToBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 1, "bash", "-c", "make build")
	wftest.Exit(w, 3, "bash", "-c", buildResetScript)
	tr := runBuildTask(t, buildParams(t), w, wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	if rebaseVisits(tr) != 0 || routeVisits(tr, "BuildReset") != 1 {
		t.Errorf("route %v, want BuildReset x1 and no Rebase", tr.Route())
	}
}

func runResetScript(t *testing.T, dir, head string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", "-c", buildResetScript, "build-reset", head, filepath.Join(dir, "build.log"))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return code, string(out)
}

// buildRepo is an integration branch holding one file, with two task branches
// cut from it that each add a file declaring Dup in package p: each compiles
// alone, the two together do not.
func buildRepo(t *testing.T) string {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "integration")
	writeFile(t, filepath.Join(dir, "go.mod"), "module p\n\ngo 1.21\n")
	writeFile(t, filepath.Join(dir, "p.go"), "package p\n")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	for _, n := range []string{"a", "b"} {
		gitIn(t, dir, "checkout", "-q", "-b", "task-"+n, "integration")
		writeFile(t, filepath.Join(dir, n+".go"), "package p\n\nfunc Dup() int { return 1 }\n")
		gitIn(t, dir, "add", ".")
		gitIn(t, dir, "commit", "-q", "-m", "task "+n)
	}
	gitIn(t, dir, "checkout", "-q", "integration")
	return dir
}

// builds runs the build command in dir; the Go cache stays inside dir.
func builds(dir string) bool {
	cmd := exec.Command("bash", "-c", "go build ./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOCACHE="+filepath.Join(dir, ".gocache"), "GOFLAGS=")
	return cmd.Run() == nil
}

// Two tasks that each compile alone but collide on a duplicate symbol: the
// second merge builds red and BuildReset discards it, the rebased task merges,
// and the integration tip builds after every merge.
func TestDuplicateSymbolMergeIsResetAndRebased(t *testing.T) {
	t.Parallel()
	dir := buildRepo(t)
	merge := func(n string) string {
		gitIn(t, dir, "merge", "--no-ff", "-q", "-m", "merge "+n, "task-"+n)
		return gitIn(t, dir, "rev-parse", "task-"+n)
	}
	if !builds(dir) {
		t.Fatal("the base does not build")
	}
	merge("a")
	if !builds(dir) {
		t.Fatal("the tip does not build after the first merge")
	}
	firstTip := gitIn(t, dir, "rev-parse", "HEAD")
	headB := merge("b")
	if builds(dir) {
		t.Fatal("the duplicate symbol built: the fixture does not collide")
	}
	if code, out := runResetScript(t, dir, headB); code != 0 || gitIn(t, dir, "rev-parse", "HEAD") != firstTip {
		t.Fatalf("BuildReset exit %d (%s); tip %s, want reset to %s", code, out, gitIn(t, dir, "rev-parse", "HEAD"), firstTip)
	}
	if !builds(dir) {
		t.Error("the tip does not build after the reset")
	}
	// The rebase: the agent renames the colliding symbol on the task branch.
	gitIn(t, dir, "checkout", "-q", "task-b")
	gitIn(t, dir, "rebase", "-q", "integration")
	writeFile(t, filepath.Join(dir, "b.go"), "package p\n\nfunc DupB() int { return 1 }\n")
	gitIn(t, dir, "commit", "-q", "-a", "--amend", "--no-edit")
	gitIn(t, dir, "checkout", "-q", "integration")
	merge("b")
	if !builds(dir) {
		t.Error("the tip does not build after the rebased merge")
	}
}

// BuildReset has three outcomes. It resets when HEAD^2 is the head, treats a
// reset that already ran as done (a re-run after a crash), and leaves a tip
// alone that still holds the head other than as its second parent.
func TestBuildResetOutcomes(t *testing.T) {
	t.Parallel()
	dir := buildRepo(t)
	gitIn(t, dir, "merge", "--no-ff", "-q", "-m", "merge a", "task-a")
	tipA := gitIn(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "merge", "--no-ff", "-q", "-m", "merge b", "task-b")
	headB := gitIn(t, dir, "rev-parse", "task-b")

	if code, out := runResetScript(t, dir, headB); code != 0 || !strings.Contains(out, "reset to "+tipA) || gitIn(t, dir, "rev-parse", "HEAD") != tipA {
		t.Fatalf("reset: exit %d, %q, tip %s, want exit 0 and the tip back at %s", code, out, gitIn(t, dir, "rev-parse", "HEAD"), tipA)
	}
	if code, out := runResetScript(t, dir, headB); code != 0 || !strings.Contains(out, "already reset") || gitIn(t, dir, "rev-parse", "HEAD") != tipA {
		t.Errorf("re-run on the reset tip: exit %d, %q, want exit 0 and an untouched tip", code, out)
	}
	// The script leaves a stub log when the red edge's write failed, and keeps a real one.
	if b, err := os.ReadFile(filepath.Join(dir, "build.log")); err != nil || !strings.Contains(string(b), "build output unavailable") {
		t.Errorf("build log %q (%v), want the stub the script leaves when the write failed", b, err)
	}
	writeFile(t, filepath.Join(dir, "build.log"), "build-command exit 1\n\nreal output\n")
	runResetScript(t, dir, headB)
	if b, _ := os.ReadFile(filepath.Join(dir, "build.log")); !strings.Contains(string(b), "real output") {
		t.Errorf("build log %q, want the red edge's real output kept", b)
	}
	// Foreign: task-a's head is in the tip, as the second parent of an earlier
	// merge, not of HEAD.
	headA := gitIn(t, dir, "rev-parse", "task-a")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "a sibling's commit on top")
	foreign := gitIn(t, dir, "rev-parse", "HEAD")
	if code, out := runResetScript(t, dir, headA); code != 3 || gitIn(t, dir, "rev-parse", "HEAD") != foreign {
		t.Errorf("foreign tip: exit %d, %q, tip %s, want exit 3 and tip %s untouched", code, out, gitIn(t, dir, "rev-parse", "HEAD"), foreign)
	}
}

// The Gates row says the build was not checked when no build-command is set.
func TestBuildGateRow(t *testing.T) {
	t.Parallel()
	got := withBuildGate(nil, "")
	if len(got) != 1 || got[0].Name != "build" || got[0].Result != "not checked: no build-command" {
		t.Fatalf("unset gate %v, want build: not checked: no build-command", got)
	}
	if g := section(renderReport(ReportInput{Gates: got}), "Gates"); !strings.Contains(g, "| build | not checked: no build-command |") {
		t.Errorf("Gates section lacks the not-checked build row:\n%s", g)
	}
	if set := withBuildGate(nil, "make build"); set[0].Result == got[0].Result {
		t.Errorf("a configured build reads %q, the same as unset", set[0].Result)
	}
}

// ---------------------------------------------------------------- fixDisputed (spec V)

// disputeRun scripts a super-code run whose tasks each implement, fail review
// and take the answers in fixes; it returns the trace, the world's tracker and
// the ledger RoundEnd wrote (empty when it wrote none).
func disputeRun(t *testing.T, claim bool, tasks []string, steps ...wftest.Step) (*wftest.Trace, *wftest.World, *tracker, Ledger) {
	t.Helper()
	w := newGateWorld()
	var beads []trackedBead
	for _, id := range tasks {
		beads = append(beads, trackedBead{ID: id})
	}
	tk := newTracker(w, beads...)
	tk.claimOnRead = claim
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(steps, finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	l := NewLedger()
	for path, data := range tk.files {
		if strings.HasSuffix(path, "/"+FindingsPath) {
			var err error
			if l, err = Parse(string(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return tr, w, tk, l
}

// ledgerWrites counts RoundEnd's task-fix dispute writes that carried a ledger.
func ledgerWrites(w *wftest.World) int {
	n := 0
	for _, e := range wftest.Applied(w) {
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if stdin, _ := e.Args["stdin"].(string); len(argv) == 6 && argv[3] == "ledger-round" && stdin != "" {
			n++
		}
	}
	return n
}

func needsFix(head string) []wftest.Step {
	return []wftest.Step{
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: head}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: head}),
	}
}

// A fix that only resolved findings in the report, or declined them, commits
// nothing: fixed with the reviewed head is accepted and that head merges.
func TestEvidenceOnlyFixIsAccepted(t *testing.T) {
	t.Parallel()
	tr, w, tk, l := disputeRun(t, false, []string{"t1"}, append(needsFix(headH1),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH1}))...)
	if got := refusals(t, tr, "Fix"); len(got) != 0 {
		t.Errorf("Fix refusals %v, want none: the fixer says whether the head moved", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH1}) || !tk.closed["t1"] {
		t.Errorf("merged commits %v closed %v, want the reviewed head h1 merged and the task closed", got, tk.closed)
	}
	if len(l.Entries) != 0 {
		t.Errorf("ledger %+v, want no entry for an undisputed fix", l.Entries)
	}
}

// A disputed answer says nothing about the head: one that also moved it is
// accepted, its head merges and the dispute is escalated.
func TestDisputedFixWithMovedHeadIsAccepted(t *testing.T) {
	t.Parallel()
	dispute := []codeDispute{{Finding: "the cache is unbounded", Reason: "the bound lives in the caller"}}
	tr, w, _, l := disputeRun(t, false, []string{"t1"}, append(needsFix(headH1),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDisputed, Head: headH2, Disputes: dispute}))...)
	if got := refusals(t, tr, "Fix"); len(got) != 0 {
		t.Errorf("Fix refusals %v, want none", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH2}) {
		t.Errorf("merged commits %v, want the reported head h2", got)
	}
	if len(l.Entries) != 1 || l.Entries[0].Text != "the cache is unbounded" {
		t.Errorf("ledger %+v, want the dispute escalated", l.Entries)
	}
}

// A review reason at its cap, copied into the dispute by the workflow's own
// code, still lands the task: maxlen bounds what an agent submits, not what
// the definition builds from it (sw-kjlr).
func TestLongReviewReasonDisputeLands(t *testing.T) {
	t.Parallel()
	reason := strings.Repeat("r", 4700)
	dispute := []codeDispute{{Finding: "the cache is unbounded", Reason: "the bound lives in the caller"}}
	tr, w, _, l := disputeRun(t, false, []string{"t1"},
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1, Reason: reason}),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDisputed, Head: headH2, Disputes: dispute}))
	if got := refusals(t, tr, "Fix"); len(got) != 0 {
		t.Errorf("Fix refusals %v, want none", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH2}) {
		t.Errorf("merged commits %v, want the reported head h2: the task must land", got)
	}
	if len(l.Entries) != 1 {
		t.Errorf("ledger %+v, want the dispute escalated", l.Entries)
	}
}

func TestDisputeWithoutReasonIsRefused(t *testing.T) {
	t.Parallel()
	good := []codeDispute{{Finding: "the cache is unbounded", Reason: "the bound lives in the caller"}}
	for name, bad := range map[string]codeFixOut{
		"reasonless":      {Status: fixDisputed, Head: headH1, Disputes: []codeDispute{{Finding: "the cache is unbounded"}}},
		"empty dispute":   {Status: fixDisputed, Head: headH1},
		"partial fix too": {Status: fixDone, Head: headH2, Disputes: []codeDispute{{Reason: "no finding named"}}},
	} {
		t.Run(name, func(t *testing.T) {
			tr, _, _, l := disputeRun(t, false, []string{"t1"}, append(needsFix(headH1),
				wftest.SubmitAt("Fix", bad),
				wftest.SubmitAt("Fix", codeFixOut{Status: fixDisputed, Head: headH1, Disputes: good}))...)
			if got := refusals(t, tr, "Fix"); len(got) != 1 {
				t.Errorf("Fix refusals %v, want exactly the one bad answer refused", got)
			}
			if len(l.Entries) != 1 || l.Entries[0].Text != "the cache is unbounded" {
				t.Errorf("ledger %+v, want only the accepted dispute", l.Entries)
			}
		})
	}
}

func TestDisputedFixEscalatesAndTaskMerges(t *testing.T) {
	t.Parallel()
	dispute := []codeDispute{{Finding: "the cache is unbounded", Reason: "the bound lives in the caller"}}
	tr, w, tk, l := disputeRun(t, false, []string{"t1"}, append(needsFix(headH1),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDisputed, Head: headH1, Disputes: dispute}))...)
	if got := refusals(t, tr, "Fix"); len(got) != 0 {
		t.Errorf("Fix refusals %v, want none", got)
	}
	if got := mergeCommits(w); !slices.Equal(got, []string{headH1}) || !tk.closed["t1"] {
		t.Errorf("merged commits %v closed %v, want the task to merge its head h1 and close", got, tk.closed)
	}
	if len(l.Entries) != 1 {
		t.Fatalf("ledger %+v, want one entry", l.Entries)
	}
	e := l.Entries[0]
	if e.Source != SourceTaskFix || e.Status != StatusEscalated || e.Reason != "disputed by fixer: the bound lives in the caller" || e.Text != "the cache is unbounded" {
		t.Errorf("entry %+v, want a task-fix entry escalated: disputed by fixer", e)
	}
}

func TestPartialFixRecordsUnfinishedFindingAsAnAttempt(t *testing.T) {
	t.Parallel()
	const finding = "TERM=dumb unconditionally substitutes xterm capabilities without checking terminal support"
	const reason = "The finding is valid and remains unresolved: TERM=dumb alone cannot identify the underlying terminal's capabilities, and a reliable portable capability probe was not implemented in this fix pass. This requires follow-up before release."
	task := "r1x-2fc.3"
	_, w, tk, l := disputeRun(t, false, []string{task}, append(needsFix(headH1),
		wftest.SubmitAt("Fix", codeFixOut{
			Status: fixDone, Head: headH2,
			Unfinished: []codeDispute{{Finding: finding, Reason: reason}},
		}))...)
	if got := mergeCommits(w); !slices.Equal(got, []string{headH2}) || !tk.closed[task] {
		t.Fatalf("merged commits %v, closed %v", got, tk.closed)
	}
	id := DisputeID(task, finding)
	e := mustEntry(t, l, id)
	if e.Status != StatusOpen || NeedsDecision(e) || Attempts(e, "task-fix") != 1 {
		t.Fatalf("unfinished finding: %+v, want an open finding with one task fix attempt", e)
	}
	_, remaining := l.WorkSet(OwnerCode, "code-roast", 5)
	if len(remaining.RouteBack) != 1 || !remaining.RouteBack[0].is(id) || len(remaining.Decide) != 0 {
		t.Fatalf("with rounds remaining: %+v, want the finding to route back to the fixer", remaining)
	}
	l = Limit(EscalateSpent(l, OwnerCode, 5), func(LedgerEntry) []string { return nil })
	e = mustEntry(t, l, id)
	if !spentOnly([]LedgerEntry{e}) {
		t.Fatalf("spent finding: %+v, want it to bypass FindingDecision", e)
	}
	kept, err := KeepEntry(e, true)
	if err != nil || !isLimitation(kept) || !strings.Contains(kept.Reason, reason) {
		t.Fatalf("parked finding: %+v (%v), want a limitation retaining the fixer reason", kept, err)
	}
}

func TestLandedNamedFixCarriesActualTaskReview(t *testing.T) {
	t.Parallel()
	const entry = "0000000000a1"
	const attempt = 17
	const task = "t1"
	for _, tc := range []struct {
		name    string
		verdict codeVerdict
		steps   []wftest.Step
		landed  string
	}{
		{"clean", verdictClean, taskScript(headH1), headH1},
		{"unfinished", verdictNeedsFix, script(needsFix(headH1), wftest.SubmitAt("Fix", codeFixOut{
			Status: fixDone, Head: headH2,
			Unfinished: []codeDispute{{Finding: "the cache is unbounded", Reason: "the limit still needs integration"}},
		})), headH2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newGateWorld()
			newTracker(w, trackedBead{ID: task})
			wftest.Set(w, git.RevParse("/wt", "HEAD"), ontoO1)
			wftest.Set(w, bd.Show(task), bd.Issue{ID: task, Title: "fix-code-2: bound the cache",
				Description: entryLine(entry, attempt), Status: bd.Open})
			tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)),
				wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).
				Run(script(tc.steps, finishScript())...)
			got := standaloneSettled(t, tr)
			if got.Outcome != CodeDrainedOutcome || len(got.Landings) != 1 || got.Landings[0].Head != tc.landed {
				t.Fatalf("Code outcome %q and landings %+v, want a drained merge at %s", got.Outcome, got.Landings, tc.landed)
			}
			want := TaskLandingReview{Entry: entry, AttemptSeq: attempt, Head: headH1, Verdict: tc.verdict}
			if review := got.Landings[0].Review; review != want {
				t.Errorf("landed task review = %+v, want %+v", review, want)
			}
		})
	}
}

func TestBlockedTaskKeepsTheExistingBlockerForUnfinishedWork(t *testing.T) {
	t.Parallel()
	const task = "t1"
	joined := wf.MapResult[string, TaskResult]{Items: map[string]wf.Instance[TaskResult]{
		task: {Result: TaskResult{Status: TaskBlockedStatus, Disputes: []codeDispute{
			{Finding: "playback still stalls", Reason: "attempted fix would not build", Unfinished: true},
			{Finding: "uncapped cache", Reason: "the cap is enforced by the caller"},
		}}},
	}}
	l, _ := mergeTaskDisputes(NewLedger(), 1, joined)
	dispute := mustEntry(t, l, DisputeID(task, "uncapped cache"))
	if len(l.Entries) != 1 || !NeedsDecision(dispute) {
		t.Fatalf("blocked task entries: %+v, want only the genuine dispute", l.Entries)
	}
}

func TestPartialFixMergesMovedHeadAndEscalatesDispute(t *testing.T) {
	t.Parallel()
	dispute := []codeDispute{{Finding: "rename the flag", Reason: "the flag is a public name"}}
	_, w, _, l := disputeRun(t, false, []string{"t1"}, append(needsFix(headH1),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH2, Disputes: dispute}))...)
	if got := mergeCommits(w); !slices.Equal(got, []string{headH2}) {
		t.Errorf("merged commits %v, want the fix's moved head h2", got)
	}
	if len(l.Entries) != 1 || l.Entries[0].Status != StatusEscalated || l.Entries[0].Reason != "disputed by fixer: the flag is a public name" {
		t.Errorf("ledger %+v, want the dispute escalated", l.Entries)
	}
}

func TestSiblingDisputesLandThroughOneRoundEndWrite(t *testing.T) {
	t.Parallel()
	steps := append(needsFix(headH1), wftest.SubmitAt("Fix", codeFixOut{Status: fixDisputed, Head: headH1, Disputes: []codeDispute{{Finding: "finding A", Reason: "reason A"}}}))
	steps = append(steps, needsFix(headH2)...)
	steps = append(steps, wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH3, Disputes: []codeDispute{{Finding: "finding B", Reason: "reason B"}}}))
	_, w, tk, l := disputeRun(t, true, []string{"t1", "t2"}, steps...)
	if !tk.closed["t1"] || !tk.closed["t2"] {
		t.Errorf("closed %v, want both tasks merged", tk.closed)
	}
	if n := ledgerWrites(w); n != 1 {
		t.Errorf("%d ledger writes, want one RoundEnd write for the round", n)
	}
	texts := map[string]bool{}
	for _, e := range l.Entries {
		if e.Status == StatusEscalated && e.Source == SourceTaskFix {
			texts[e.Text] = true
		}
	}
	if len(l.Entries) != 2 || !texts["finding A"] || !texts["finding B"] {
		t.Errorf("ledger entries %+v, want both siblings' disputes escalated", l.Entries)
	}
}

// A deferred sweep reads that the engine's sweep follows; an undeferred run
// with no measurement reads not-run; a measurement is its own line.
func TestCodeSweepLine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		input CodeInput
		sweep codeSweepOut
		want  string
	}{
		{"deferred", CodeInput{DeferSweep: true}, codeSweepOut{Line: "ignored"}, "not-run: engine sweep follows"},
		{"no measurement", CodeInput{}, codeSweepOut{}, "not-run"},
		{"measured", CodeInput{}, codeSweepOut{Line: "abc1234 — 3 passed"}, "abc1234 — 3 passed"},
	} {
		if got := codeSweepLine(c.input, c.sweep); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// exhaustImplement spends both of task t1's Implement attempts on refused
// outputs (no head), the way a non-autonomous run reaches the exhaustion halt,
// and returns the instance that halted.
func (ce *codeEngine) exhaustImplement(t *testing.T) string {
	t.Helper()
	bad, err := json.Marshal(codeImplOut{Status: implDone})
	if err != nil {
		t.Fatal(err)
	}
	var child string
	for attempt := 1; attempt <= 2; attempt++ {
		ins := ce.handOut(t, 1)
		if len(ins) != 1 || !strings.HasSuffix(ins[0].Name, "#"+fmt.Sprint(attempt)) {
			t.Fatalf("HandOut for Implement attempt %d = %+v", attempt, ins)
		}
		child = ins[0].Child
		open, err := ce.e.Next(ce.run, child) // the token is issued on the child's Next
		if err != nil || len(open) != 1 {
			t.Fatalf("Next(%s) = %+v, %v; want the Implement instruction", child, open, err)
		}
		for range refusedSubmissions {
			if _, err := ce.e.Submit(ce.run, wf.Submission{Token: open[0].Token, Child: child, Output: bad}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return child
}

// haltRecord returns the exhaustion halt journaled at the Implement state: the
// refused record whose RefusedData has Halt set.
func (ce *codeEngine) haltRecord(t *testing.T) (wf.RefusedData, bool) {
	t.Helper()
	for _, r := range ce.kind(t, wf.JournalRefused) {
		var rd wf.RefusedData
		if err := json.Unmarshal(r.Data, &rd); err != nil {
			t.Fatal(err)
		}
		if rd.Halt && strings.HasSuffix(r.State, "Implement") {
			return rd, true
		}
	}
	return wf.RefusedData{}, false
}

// Item 81: a bead closed elsewhere while its task ran (another agent, a
// human) whose accepted head is already on the integration branch is not
// merged again: the guard before Merge reads it closed, ClosedCheck finds the
// head integrated (every ancestry read of the fake world succeeds), and the
// task ends closed-elsewhere, counted complete, with no git.merge and no
// bd.close.
func TestTaskClosedElsewhereIntegratedIsNotMerged(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tr0 := newTracker(w, trackedBead{ID: "t1"})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), ontoO1)
	tr0.closedElsewhere["t1"] = true
	steps := append(taskScript(headH1), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	for _, e := range wftest.Applied(w) {
		if (e.Adapter == "git" && e.Op == "merge") || (e.Adapter == "bd" && e.Op == "close") {
			t.Errorf("applied %s.%s %v for a bead closed elsewhere", e.Adapter, e.Op, e.Args)
		}
	}
	if !slices.ContainsFunc(tr.Route(), func(s string) bool { return strings.HasSuffix(s, "task/TaskClosedElsewhere") }) {
		t.Fatalf("route %v, want the task to end at TaskClosedElsewhere", tr.Route())
	}
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want the run drained with the task complete; route %v", tr.Terminal(), tr.Route())
	}
	if got := standaloneSettled(t, tr).Landings; len(got) != 0 {
		t.Errorf("found landing evidence for externally closed task: %+v", got)
	}
}

func TestClosedElsewhereDoesNotCountDetachedHead(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tracker := newTracker(w, trackedBead{ID: "t1"})
	tracker.closedElsewhere["t1"] = true
	// The default HEAD check succeeds. The accepted head is absent only
	// from the configured branch in this replay.
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor", headH1, "refs/heads/super-auto/s1")
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)),
		wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(taskScript(headH1)...)
	if slices.Contains(tr.Route(), "super-code/task/TaskClosedElsewhere") {
		t.Fatalf("counted detached work as integrated: %v", tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "super-code/task/", "ClosedCheck", "ClosedUnmerged")
}

// Code2 D2 (lf2-eoe.14): a review child closed its own task bead, so
// MergeGuard read it closed while the accepted head was only on the task
// branch. An external close is not done unless the work is integrated:
// ClosedCheck's ancestry test fails and ClosedUnmerged asks the person. On
// their reopen the bead is reopened, MergeGuard reads it open, and the task
// merges and closes as merged, never closed-elsewhere.
func TestTaskClosedElsewhereUnintegratedIsReopenedAndMerged(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tr0 := newTracker(w, trackedBead{ID: "t1"})
	tr0.closedElsewhere["t1"] = true
	// The first ancestry read is ClosedCheck's: the head is not integrated.
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	steps := append(append(taskScript(headH1), wftest.AnswerAt("ClosedUnmerged", string(externalReopenAns))), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	route := tr.Route()
	if slices.ContainsFunc(route, func(s string) bool { return strings.HasSuffix(s, "task/TaskClosedElsewhere") }) {
		t.Errorf("route %v ends the task closed-elsewhere with its work unmerged", route)
	}
	if !slices.ContainsFunc(route, func(s string) bool { return strings.HasSuffix(s, "task/TaskDone") }) {
		t.Errorf("route %v, want the task merged at TaskDone", route)
	}
	var ops []string
	for _, e := range wftest.Applied(w) {
		switch {
		case e.Adapter == "shell" && strings.Contains(argvString(e), "bd update t1 --status open --if-status closed"):
			ops = append(ops, "reopen")
		case e.Adapter == "git" && e.Op == "merge":
			ops = append(ops, "merge")
		case e.Adapter == "bd" && e.Op == "close":
			ops = append(ops, "close:"+fmt.Sprint(e.Args["reason"]))
		}
	}
	if !slices.Equal(ops, []string{"reopen", "merge", "close:merged"}) {
		t.Errorf("applied %v, want the bead reopened, then merged and closed as merged", ops)
	}
}

// Item 84: a Rebase that leaves no task commit because onto already carries
// the change (a sibling landed it) reports superseded, with head equal to
// onto and the sibling named. The task closes its bead as superseded by that
// sibling and ends done, with no second merge and no human hold.
func TestRebaseSupersededClosesAsDuplicate(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	sibling := headSibling + " t2: the same change, {slug} stays literal"
	steps := append(append(taskScript(headH1),
		// Validate refuses by when it has no SHA. The corrected value names
		// the landed sibling and carries the agent's description of its change.
		wftest.ValidateAt("Rebase", codeRebaseOut{Status: rebaseSuperseded, Head: ontoO1, Onto: ontoO1, By: "t2 landed it"}),
		wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseSuperseded, Head: ontoO1, Onto: ontoO1, By: sibling})), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if !slices.ContainsFunc(tr.Route(), func(s string) bool { return strings.HasSuffix(s, "task/TaskAlready") }) {
		t.Errorf("route %v, want the task done at TaskAlready", tr.Route())
	}
	if keys := mergeKeys(w); len(keys) != 1 {
		t.Errorf("git.merge keys %v, want only the first, conflicting merge", keys)
	}
	var reason string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "t1" {
			reason, _ = e.Args["reason"].(string)
		}
	}
	if reason != "superseded by "+sibling {
		t.Errorf("bd.close reason %q, want the sibling named", reason)
	}
	got := refusals(t, tr, "Rebase")
	if len(got) != 1 || !strings.Contains(got[0], "full commit SHA") {
		t.Errorf("Rebase refusals %q, want only the SHA-less by refused", got)
	}
}

// Item 96 at the client: t1 is held on its blocker bead while t2 is still in
// flight. The blocker edge takes t1 out of bd ready; closing the blocker puts
// it back, and the next hand-out offers t1 again (a new child, Round[t1]~2)
// in the same round, while t2's implementer is still out.
func TestHeldTaskIsOfferedAgainWhenItsBlockerCloses(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	files := make(codeSnapshotFiles)
	edged, readsAfter := false, 0
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		files.apply(e)
		if e.Adapter == "bd" && e.Op == "dep_add" && e.Args["dependent"] == "t1" {
			edged = true
		}
	})
	readyKey, _ := json.Marshal(codeReady.Desc().Args)
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if args, _ := json.Marshal(d.Args); d.Adapter == "bd" && d.Op == "ready" && string(args) == string(readyKey) {
			items := []TaskItem{{ID: "t1"}, {ID: "t2"}}
			if edged {
				if readsAfter++; readsAfter == 1 {
					items = items[1:] // t1 waits on its open blocker bead
				}
			}
			out, _ := json.Marshal(items)
			return out, true
		}
		if raw, ok := files.read(d); ok {
			return raw, true
		}
		return fakeHeadRead(d)
	})
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), "tip0")
	wftest.Set(w, bd.Show("t1"), bd.Issue{ID: "t1", Status: bd.Open})
	wftest.Set(w, bd.Show("t2"), bd.Issue{ID: "t2", Status: bd.Open})
	wftest.Set(w, bd.CloseEligible("E1"), []string{})
	invalid := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "needs the missing schema"})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}), // t1's; t2's stays out
		invalid,
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}),
		// The blocker closed: the next hand-out offers t1 beside t2's open unit.
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
	)...)
	if !edged {
		t.Fatalf("t1 was never held on its blocker; route %v", tr.Route())
	}
	var t2Done bool
	reoffered := false
	for _, r := range tr.Journal() {
		switch {
		case r.Kind == wf.JournalSubmitted && strings.Contains(r.Instance, "[t2]"):
			t2Done = true
		case r.Kind == wf.JournalInstructionIssued && r.State == "Implement" && strings.HasSuffix(r.Instance, "[t1]~2"):
			reoffered = !t2Done
		}
	}
	if !reoffered {
		var ids []string
		for _, r := range tr.Journal() {
			if r.Kind == wf.JournalInstructionIssued {
				ids = append(ids, r.Instance+"/"+r.State)
			}
		}
		t.Fatalf("t1 was not offered again while t2 was in flight; issued %v", ids)
	}
}

// h3c ju3.17: the same cause blocking a task twice (its Close refused after a
// RESOLVE) files one blocker bead: the second Blocker visit finds the bead
// that carries the cause and files nothing, and BlockerEdge edges the task on
// it.
func TestSameBlockerCauseFilesOneBead(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	var filed []bd.Issue
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Adapter == "bd" && e.Op == "create" {
			raw, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			if json.Unmarshal(raw, &is) == nil && strings.HasPrefix(is.Title, "blocker: ") {
				is.ID = fmt.Sprintf("blocker-%d", len(filed)+1)
				filed = append(filed, is)
			}
		}
	})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if _, ok := blockerListRead(d); ok {
				return blockerListResult(filed...), true
			}
			return next(d)
		}
	})
	bad := wftest.SubmitAt("Implement", codeImplOut{Status: implDone})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		exhaust(2, bad),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageResolve, Detail: "the schema is in the brief: use it"}),
		exhaust(2, bad))...)
	// The second blocker after a RESOLVE quarantines the task.
	if !routed(tr, "super-code/task/TaskQuarantined") {
		t.Fatalf("route %v, want the task quarantined", tr.Route())
	}
	if len(filed) != 1 {
		t.Fatalf("blocker beads filed %d (%v), want one for the one cause", len(filed), filed)
	}
	edged := false
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "dep_add" && e.Args["blocker"] == "blocker-1" {
			edged = true
		}
	}
	if !edged {
		t.Error("the task was not edged on the one blocker bead")
	}
}

// h3c ju3.1, ju3.17: the implementer's evidence goes to an allocated path
// under the run's records, outside the task worktree that Close removes; the
// prompt names it and no longer points into the worktree.
func TestImplementerEvidenceIsOutsideTheWorktree(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(taskScript(headH1), finishScript()...)...)
	prompt := firstIssued(t, tr)["Implement"].Prompt
	i := strings.Index(prompt, "- evidence: ")
	if i < 0 {
		t.Fatalf("the Implement prompt names no evidence artifact:\n%s", prompt)
	}
	line, _, _ := strings.Cut(prompt[i:], "\n")
	if !strings.Contains(line, "/records/artifacts/") || strings.Contains(line, "--task-") || !strings.Contains(line, "optional") {
		t.Fatalf("evidence artifact %q, want an optional path under the run's records", line)
	}
	// The real prompt (the harness's is a stub) sends evidence there.
	real, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", "implementer-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(real), "evidence/[TASK_ID]") || !strings.Contains(string(real), "goes into the `evidence`\ndirectory listed under Artifacts") {
		t.Fatal("implementer-prompt.md does not send evidence to the evidence artifact")
	}
}

// TestPartlyBlockedCodeParksAndCarriesOn (fix-loop-depth §7): t1 lands, then
// t2 (behind it) stays blocked after its Triage repair attempt. That round is
// partial, not blocked: the ParkGate asks a person once (an autonomous run
// answers set-aside), set-aside parks t2 as task-blocked and Code drains
// through Finish, and direction stops blocked as before.
func TestPartlyBlockedCodeParksAndCarriesOn(t *testing.T) {
	t.Parallel()
	run := func(answer parkAnswer) (*wftest.Trace, *wftest.World) {
		w := newGateWorld()
		tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2", BlockedBy: "t1"})
		tk.liveTree, tk.blockersHold = true, true
		bad := wftest.SubmitAt("Implement", codeImplOut{})
		steps := script(taskScript(headH1), exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}), wftest.AnswerAt("ParkGate", string(answer)))
		if answer == parkSetAside {
			steps = append(steps, finishScript()...)
		}
		tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
		return tr, w
	}
	tr, w := run(parkSetAside)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("set-aside: terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	var keys []string
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "park/") {
			keys = append(keys, e.KeyID())
		}
	}
	if !slices.Equal(keys, []string{"park/" + ParkTaskBlocked + "/t2"}) {
		t.Errorf("set-aside: park effects %v, want t2 parked as task-blocked", keys)
	}
	tr, w = run(parkDirection)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("direction: terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "park/") {
			t.Errorf("direction parked %s", e.KeyID())
		}
	}
}

func TestCodeBlockedRetainsLandedTaskDiffAfterResume(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2", BlockedBy: "t1"})
	tk.liveTree, tk.blockersHold = true, true
	wftest.Set(w, git.RevParse("/wt", "HEAD"), ontoO1)
	steps := script(taskScript(headH1), wftest.CrashAt(wf.JournalChildSettled), wftest.Resume(),
		exhaust(2, wftest.SubmitAt("Implement", codeImplOut{})),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}),
		wftest.AnswerAt("ParkGate", string(parkDirection)))
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)),
		wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	got := standaloneSettled(t, tr)
	if got.Outcome != CodeBlockedOutcome {
		t.Fatalf("outcome %q, want blocked (route %v)", got.Outcome, tr.Route())
	}
	want := []TaskLanding{{ID: "t1", Base: ontoO1, Head: headH1}}
	if !slices.Equal(got.Landings, want) {
		t.Fatalf("landings %+v, want %+v", got.Landings, want)
	}
}

// The r3-terra shape (ReenterCode#2, r1x-h8t.21): t1 lands; t2 is a fix-loop
// fix bead (its entry line names ledger entry e7) that blocks at Implement
// with exactly what it needs, a design change, and nothing depends on it. It
// is not parked (a park makes Finish not ready even after a later round fixes
// the finding): Code closes it unlanded with its blocker's cause in its
// description, which the fix loop reads to re-plan the finding, and drains
// without asking the ParkGate.
func TestBlockedFixBeadGoesBackToItsFindingNotParked(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2", Entry: "e7"})
	tk.liveTree, tk.blockersHold = true, true
	bad := wftest.SubmitAt("Implement", codeImplOut{})
	steps := script(taskScript(headH1), exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}), finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if slices.Contains(tr.Route(), "super-code/ParkGate") {
		t.Errorf("the ParkGate was asked: %v", tr.Route())
	}
	if !slices.Equal(tk.unlanded, []string{"t2"}) || !tk.closed["t2"] {
		t.Errorf("unlanded %v, t2 closed %v; want t2 closed unlanded", tk.unlanded, tk.closed["t2"])
	}
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "park/") {
			t.Errorf("parked %s", e.KeyID())
		}
		if e.Adapter == "shell" && strings.HasPrefix(e.KeyID(), "unlanded/") {
			if in, _ := e.Args["stdin"].(string); !strings.HasPrefix(in, "task t2: stage Implement") {
				t.Errorf("the unlanded close carries no blocker cause: %q", in)
			}
		}
	}
}

// The r3-sonnet shape (r1s-0ji.21/.22): t2 is dispatched beside t1, edits a
// file t1 creates, and blocks naming what it needs ("t1 merged, then rerun").
// t1 lands in the same phase. Nothing depends on t2, but its stated need is
// now met: RefixPlan sends it back to the fix loop (its blocker closed), it
// lands on its re-dispatch, and nothing is parked.
func TestBlockedTaskWhosePrerequisiteMergedIsRedispatched(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
	tk.liveTree, tk.blockersHold = true, true
	tk.causeFor["t2"] = "task t2: stage Implement blocked: BLOCKED: t2 edits display.go, which t1 creates (still OPEN).\nprerequisite: t1"
	bad := wftest.SubmitAt("Implement", codeImplOut{})
	// t2 blocks while t1 is still open (its Implement done, its Review not):
	// t1 merges after t2's blocker opened.
	t1 := taskScript(headH1)
	steps := script(t1[0], exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}), t1[1:], taskScript(headH2), finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if !slices.Equal(tk.refixed, []string{"t2"}) || !tk.closed["t2"] {
		t.Errorf("refixed %v, t2 closed %v; want t2 re-dispatched once and landed", tk.refixed, tk.closed["t2"])
	}
	if !(tk.openedAt["t2"] < tk.closedAt["t1"]) {
		t.Fatalf("fixture: t2's blocker opened %s, t1 closed %s; want the block first", tk.openedAt["t2"], tk.closedAt["t1"])
	}
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "park/") {
			t.Errorf("parked %s", e.KeyID())
		}
	}
}

// The Hermes flash shape (spw-x5r): t1 lands, t2 stays blocked after its
// Triage repair attempt, and t3 depends on t2. t2 is never parked while its
// re-fix rounds last: RefixPlan sends it back to the fix loop (its blocker
// closed, its cause on the task), the next round runs it again, t2 lands and
// then t3, and Code drains with nothing parked. The ParkGate is never asked.
func TestBlockedTaskWithDependentsGoesBackToTheFixLoop(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"}, trackedBead{ID: "t3", BlockedBy: "t2"})
	tk.liveTree, tk.blockersHold = true, true
	bad := wftest.SubmitAt("Implement", codeImplOut{})
	steps := script(taskScript(headH1), exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}),
		taskScript(headH2), taskScript(headH3), finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if !slices.Equal(tk.refixed, []string{"t2"}) || !tk.closed["t2"] || !tk.closed["t3"] {
		t.Errorf("refixed %v, t2 closed %v, t3 closed %v; want t2 re-fixed once and both landed", tk.refixed, tk.closed["t2"], tk.closed["t3"])
	}
	if slices.Contains(tr.Route(), "super-code/ParkGate") {
		t.Errorf("the ParkGate was asked: %v", tr.Route())
	}
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "park/") {
			t.Errorf("parked %s", e.KeyID())
		}
	}
}

// review-wf-code round 1, item 2: the scaffold is the first task and blocks,
// so nothing has landed and the round is blocked, not partial. Its open
// dependent still sends it back to the fix loop before the nothing-landed
// stop; it lands on its re-fix, then the dependent.
func TestZeroLandedScaffoldWithDependentIsRefixed(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t2"}, trackedBead{ID: "t3", BlockedBy: "t2"})
	tk.liveTree, tk.blockersHold = true, true
	bad := wftest.SubmitAt("Implement", codeImplOut{})
	steps := script(exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}),
		taskScript(headH2), taskScript(headH3), finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if !slices.Equal(tk.refixed, []string{"t2"}) || !tk.closed["t2"] || !tk.closed["t3"] {
		t.Errorf("refixed %v, closed %v; want t2 re-fixed and both landed", tk.refixed, tk.closed)
	}
}

// preview-guard-terra reenter-2: a re-entry merges nothing itself because
// its one task is blocked, while the epic landed work in an earlier launch.
// The round is partial, not blocked: the task parks and Code carries on to
// Finish. With nothing landed anywhere it still stops blocked.
func TestBlockedReentryCountsEarlierLandings(t *testing.T) {
	t.Parallel()
	run := func(landedBefore bool) (*wftest.Trace, *wftest.World) {
		w := newGateWorld()
		beads := []trackedBead{{ID: "t1"}}
		if landedBefore {
			beads = append(beads, trackedBead{ID: "t0"})
		}
		tk := newTracker(w, beads...)
		tk.liveTree, tk.blockersHold = true, true
		if landedBefore {
			tk.closed["t0"] = true
			// The earlier launch's snapshot recorded t0 merged.
			plan := "/records/sdd/E1-plan/"
			tk.files[snapshotFixturePath("", "/records/"+FormatPath)] = []byte(`{"progress":1}` + "\n")
			tk.files[snapshotFixturePath("", plan+progressSidecarName)] = []byte(`{"v":1,"kind":"task","task":"t0","ordinal":1,"state":"complete"}` + "\n" + `{"v":1,"kind":"merge","task":"t0"}` + "\n")
			tk.files[snapshotFixturePath("", plan+"progress.md")] = []byte("Task 1 (t0): complete [code-state]\nMerge: t0 — complete [code-merge]\n")
		}
		bad := wftest.SubmitAt("Implement", codeImplOut{})
		steps := script(exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
		if landedBefore {
			steps = append(steps, finishScript()...)
		}
		tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
		return tr, w
	}
	tr, w := run(true)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("landed before: terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	parked := false
	for _, e := range wftest.Applied(w) {
		parked = parked || e.KeyID() == "park/"+ParkTaskBlocked+"/t1"
	}
	if !parked {
		t.Error("landed before: t1 was not parked")
	}
	if tr, _ := run(false); tr.Terminal() != "harnessBlocked" {
		t.Errorf("nothing landed: terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
}

// Past RefixRoundCap re-fix rounds, a task with open dependents that is still
// blocked parks as task-redesign (and the task behind it as stranded): Code
// finishes what it can and hands off, never stalls.
func TestRefixRoundsSpentParkForRedesign(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"}, trackedBead{ID: "t3", BlockedBy: "t2"})
	tk.liveTree, tk.blockersHold = true, true
	bad := wftest.SubmitAt("Implement", codeImplOut{})
	blockedAgain := script(exhaust(2, bad), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	steps := script(taskScript(headH1), blockedAgain)
	for range RefixRoundCap {
		steps = append(steps, blockedAgain...)
	}
	steps = append(steps, finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if len(tk.refixed) != RefixRoundCap {
		t.Errorf("refixed %v, want %d re-fix rounds", tk.refixed, RefixRoundCap)
	}
	var keys []string
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "park/") {
			keys = append(keys, e.KeyID())
		}
	}
	slices.Sort(keys)
	if want := []string{"park/" + ParkTaskRedesign + "/t2", "park/" + ParkTaskStranded + "/t3"}; !slices.Equal(keys, want) {
		t.Errorf("park effects %v, want %v", keys, want)
	}
}

// partialRound: a blocked round is partial once a task of the launch landed,
// and stays blocked when nothing did.
func TestPartialRound(t *testing.T) {
	t.Parallel()
	if got := partialRound(codeRoundOut{Round: roundBlocked, Completed: []string{"t1"}}).Round; got != roundPartial {
		t.Errorf("blocked after a landing: %q", got)
	}
	if got := partialRound(codeRoundOut{Round: roundBlocked, Completed: []string{}}).Round; got != roundBlocked {
		t.Errorf("blocked with nothing landed: %q", got)
	}
	if got := partialRound(codeRoundOut{Round: roundProgress, Completed: []string{"t1"}}).Round; got != roundProgress {
		t.Errorf("progress: %q", got)
	}
}

// Triage's RESOLVE records its clarification on the task bead before the
// implementer is dispatched again; an ESCALATE records what it needs from a
// person there, where whoever clears the held task reads it.
func TestTriageDetailRecordedOnResolve(t *testing.T) {
	t.Parallel()
	const detail = "the test pins the old rounding: change it, the task's goal is half-even"
	disposition := coverageDisposition{ID: "B2", Status: "changed", Authority: "I accept this; nonexistent decision S999", Condition: "Windows TTY",
		Behavior: "synchronous cancellation", Guarantees: "report errors"}
	recorded := func(w *wftest.World) []string {
		var out []string
		for _, e := range wftest.Applied(w) {
			var argv []string
			raw, _ := json.Marshal(e.Args["argv"])
			_ = json.Unmarshal(raw, &argv)
			if e.Adapter == "shell" && len(argv) == 6 && argv[3] == "triage-detail" {
				stdin, _ := e.Args["stdin"].(string)
				out = append(out, argv[5]+" on "+argv[4]+": "+stdin)
			}
		}
		return out
	}
	bad := wftest.SubmitAt("Implement", codeImplOut{Status: implDone})
	for name, tc := range map[string]struct {
		triage codeTriageOut
		want   []string
	}{
		"resolve":  {codeTriageOut{Verdict: triageResolve, Detail: detail, CoverageDisposition: &disposition}, []string{"triage clarification on t1: " + detail}},
		"escalate": {codeTriageOut{Verdict: triageEscalate, Detail: detail, CoverageDisposition: &disposition}, []string{"triage escalation on t1: " + detail}},
	} {
		t.Run(name, func(t *testing.T) {
			w := codeNullWorld()
			steps := script(exhaust(2, bad), wftest.SubmitAt("Triage", tc.triage))
			if tc.triage.Verdict == triageResolve {
				steps = append(steps, exhaust(2, bad)...) // the second pass quarantines
			}
			tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
			if tr.Terminal() != "harnessBlocked" {
				t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
			}
			if got := recorded(w); !slices.Equal(got, tc.want) {
				t.Errorf("triage-detail effects %q, want %q", got, tc.want)
			}
			got := publishedReviewCoverage(t, w)
			if tc.triage.Verdict == triageEscalate {
				if len(got) != 0 {
					t.Errorf("escalated disposition was published: %+v", got)
				}
			} else {
				want := disposition
				want.Source = "triage clarification on task t1"
				want.Status = "unmet"
				if !slices.Equal(got, []coverageDisposition{want}) {
					t.Errorf("published dispositions %+v, want %+v", got, want)
				}
			}
		})
	}
}

// triageDetailScript comments on the task bead with the clarification, and
// does nothing for an empty one.
func TestTriageDetailScript(t *testing.T) {
	t.Parallel()
	needBash(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "bd.log")
	if err := os.WriteFile(filepath.Join(bin, "bd"), []byte("#!/bin/sh\nprintf '%s|' \"$@\" >> \""+log+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ stdin, want string }{
		{"", ""},
		{" \n", ""},
		{"change the test:\nhalf-even is the goal", "comments|add|t1|triage escalation: change the test:\nhalf-even is the goal|"},
	} {
		_ = os.Remove(log)
		cmd := exec.Command("bash", "-c", triageDetailScript, "triage-detail", "t1", "triage escalation")
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		cmd.Stdin = strings.NewReader(tc.stdin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("stdin %q: %v\n%s", tc.stdin, err, out)
		}
		got, _ := os.ReadFile(log)
		if string(got) != tc.want {
			t.Errorf("stdin %q: bd ran with %q, want %q", tc.stdin, got, tc.want)
		}
	}
}

// A failed stage's reason carries what the stage left: a red build's output
// tail and an INVALID review's reason. A stage that left nothing names itself
// and where its failure records are.
func TestFailedStageReasonCarriesWhatTheStageLeft(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		stage string
		ev    blockerEvidence
		want  string
	}{
		{"Build", blockerEvidence{buildOutput: "calc.go:3: undefined: Sum"}, "task t1: stage Build failed (the integration build was red after the rebase, or the tip moved under the merge lock); a red merge was reset where its first parent allowed. The end of the build output: calc.go:3: undefined: Sum"},
		{"Review", blockerEvidence{invalidReview: "no diff to read"}, "task t1: stage Review failed: the reviewer returned INVALID: no diff to read"},
		{"Review", blockerEvidence{}, "task t1: stage Review failed (attempts spent or refused, or the merge did not land); the stage's refusal and failure records in the run's journal say why"},
		{"Rebase", blockerEvidence{rebaseBlocked: "rebase-reset: /wt is not the worktree this run cut for task-t1"}, "task t1: stage Rebase failed: rebase-reset: /wt is not the worktree this run cut for task-t1"},
		{"Merge", blockerEvidence{buildOutput: "stale", invalidReview: "stale"}, "task t1: stage Merge failed (attempts spent or refused, or the merge did not land); the stage's refusal and failure records in the run's journal say why"},
	} {
		if got := failedStageReason("t1", tc.stage, tc.ev); got != tc.want {
			t.Errorf("stage %s with %+v:\n got %q\nwant %q", tc.stage, tc.ev, got, tc.want)
		}
	}
}

// The Blocker's read of the newest build log: the tail of the last red build
// of the task, and nothing when there is none.
func TestBuildOutputReadTakesTheNewestLog(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	argv := buildOutputRead.Desc().Args["argv"].([]string)
	read := func() string {
		out, _ := exec.Command("bash", "-c", argv[2], argv[3], filepath.Join(dir, "task-t1-build-")).Output()
		return string(out)
	}
	if got := read(); got != "" {
		t.Errorf("no log: read %q, want nothing", got)
	}
	for i, body := range []string{"build-command exit 1\n\nold failure\n", "build-command exit 2\n\nnew failure\n"} {
		p := filepath.Join(dir, fmt.Sprintf("task-t1-build-%d.log", i))
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(); got != "build-command exit 2\n\nnew failure\n" {
		t.Errorf("read %q, want the newest log", got)
	}
}

// A landed task is not blocked by its cleanup: the task worktree holds an
// untracked file, which git will not remove unforced. The task merges, its
// bead closes, no blocker is filed, and the worktree stays for Finish's sweep.
func TestLandedTaskIsNotBlockedByAWorktreeGitWillNotRemove(t *testing.T) {
	g := newGitTaskRun(t)
	head := g.implement()
	scratch := filepath.Join(g.taskWorktree(), "scratch.log")
	g.answer("Review", func(wf.Instruction) any {
		if err := os.WriteFile(scratch, []byte("left behind\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return codeReviewVerdict{Verdict: verdictClean, Head: head}
	})
	if open := g.openStates(); slices.ContainsFunc(open, func(s string) bool { return pathMatches(s, "Triage") || pathMatches(s, "Rebase") }) {
		t.Fatalf("open %v: the landed task went to the blocker", open)
	}
	if _, err := exec.Command("git", "-C", g.repo, "merge-base", "--is-ancestor", head, "HEAD").CombinedOutput(); err != nil {
		t.Errorf("the reviewed head %s is not on the integration branch", head)
	}
	var closed bool
	for _, e := range wftest.Applied(g.w) {
		closed = closed || (e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "t1")
	}
	if !closed || len(blockerReasons(g.w)) != 0 {
		t.Errorf("t1 closed = %v, blocker beads %v; want the bead closed and no blocker", closed, blockerReasons(g.w))
	}
	if !fileExists(scratch) {
		t.Error("the task worktree was removed with its untracked file")
	}
}

// taskWorktreeRemoveScript removes a clean task worktree and keeps one git
// refuses to remove, without failing either way.
func TestTaskWorktreeRemoveScriptNeverFails(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		t.Run(fmt.Sprintf("untracked file %v", dirty), func(t *testing.T) {
			r := newResetRepo(t)
			if dirty {
				r.write("scratch.txt", "left behind\n")
			}
			out, err := r.remove()
			if err != nil {
				t.Fatalf("the removal failed: %v: %s", err, out)
			}
			if got := fileExists(r.wt); got != dirty {
				t.Errorf("worktree present = %v, want %v: %s", got, dirty, out)
			}
			if want := map[bool]string{true: "kept ", false: "removed "}[dirty]; !strings.Contains(out, want) {
				t.Errorf("output %q, want %q", out, want)
			}
		})
	}
}

// A RESOLVE without a clarification would spend the task's one resolve on a
// blind re-dispatch: it is refused, saying what to supply. An ESCALATE may
// carry any detail.
func TestTriageResolveNeedsDetail(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	bad := wftest.SubmitAt("Implement", codeImplOut{Status: implDone})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		exhaust(2, bad),
		wftest.ValidateAt("Triage", codeTriageOut{Verdict: triageResolve}),
		wftest.ValidateAt("Triage", codeTriageOut{Verdict: triageResolve, Detail: " \n\t"}),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	got := refusals(t, tr, "Triage")
	if len(got) != 2 || !strings.Contains(got[0], "RESOLVE needs a detail") || !strings.Contains(got[1], "RESOLVE needs a detail") {
		t.Errorf("Triage refusals %q, want both blank RESOLVE details refused and the ESCALATE accepted", got)
	}
	if visits(tr, "Implement") != 1 {
		t.Errorf("%d Implement visits, want 1: no resolve was spent", visits(tr, "Implement"))
	}
}

// An INVALID verdict says why the review could not happen: one without a
// reason gives the Blocker and Triage nothing to act on, and is refused.
func TestInvalidReviewNeedsReason(t *testing.T) {
	t.Parallel()
	w := codeNullWorld()
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		wftest.ValidateAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1}),
		wftest.ValidateAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "  "}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1, Reason: "the diff file is empty"}),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	got := refusals(t, tr, "Review")
	if len(got) != 2 || !strings.Contains(got[0], "INVALID needs a reason") || !strings.Contains(got[1], "INVALID needs a reason") {
		t.Errorf("Review refusals %q, want both reasonless INVALID verdicts refused", got)
	}
}

// The reviewer prompt names the fields the Review output has: verdict, head
// and reason. It once asked for status and finding, which the record does not
// read.
func TestReviewerPromptNamesTheOutputFields(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", "task-reviewer-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, ret, ok := strings.Cut(string(raw), "\nThen return:\n")
	if !ok {
		t.Fatal("task-reviewer-prompt.md has no \"Then return:\" list")
	}
	for _, want := range []string{"- `verdict`:", "- `head`:", "- `reason`:"} {
		if !strings.Contains(ret, want) {
			t.Errorf("the reviewer prompt's return list lacks %q", want)
		}
	}
	for _, stale := range []string{"- `status`:", "- `finding`:", "INVALID with `finding`"} {
		if strings.Contains(string(raw), stale) {
			t.Errorf("the reviewer prompt still says %q, which the Review output does not carry", stale)
		}
	}
	rt := reflect.TypeOf(codeReviewVerdict{})
	for _, f := range []string{"verdict", "head", "reason"} {
		if !slices.ContainsFunc(reflect.VisibleFields(rt), func(sf reflect.StructField) bool { return strings.Split(sf.Tag.Get("json"), ",")[0] == f }) {
			t.Errorf("codeReviewVerdict has no %q field", f)
		}
	}
}

// runState is what run-record.mjs read prints for run.md at path in the
// fixture's files: the record when format.json marks it, else run.md's text.
func (files codeSnapshotFiles) runState(dir, path string) json.RawMessage {
	var format struct {
		Run int `json:"run"`
	}
	_ = json.Unmarshal(files[snapshotFixturePath(dir, filepath.Join(filepath.Dir(path), FormatPath))], &format)
	var out []byte
	if format.Run == 1 {
		rec, ok := files[snapshotFixturePath(dir, filepath.Join(filepath.Dir(path), runRecordSidecar))]
		if !ok {
			raw, _ := json.Marshal(wf.RunResult{Exit: 3, Stderr: "missing-record"})
			return raw
		}
		out, _ = json.Marshal(map[string]any{"marker": true, "record": json.RawMessage(rec)})
	} else {
		out, _ = json.Marshal(map[string]any{"marker": false, "legacy": string(files[snapshotFixturePath(dir, path)])})
	}
	raw, _ := json.Marshal(wf.RunResult{Stdout: string(out)})
	return raw
}
