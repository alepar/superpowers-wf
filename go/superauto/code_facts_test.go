package superauto

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCodeLatestTaskFacts(t *testing.T) {
	t.Parallel()
	first := wf.MapResult[string, TaskResult]{Items: map[string]wf.Instance[TaskResult]{
		"actual-retry":    {Class: wf.Unavailable},
		"actual-complete": {Result: TaskResult{Status: TaskMergedStatus}},
		"actual-blocked":  {Result: TaskResult{Status: TaskBlockedStatus}},
		"actual-parked":   {Result: TaskResult{Status: TaskQuarantinedStatus}},
	}}
	out := tallyRound(codeRoundOut{}, first, roundProgress)
	out = tallyRound(out, wf.MapResult[string, TaskResult]{Items: map[string]wf.Instance[TaskResult]{"actual-retry": {Result: TaskResult{Status: TaskAlreadyMergedStatus}}}}, roundProgress)
	if out.Closed != 2 || out.Blocked != 2 || out.Deferred != 0 {
		t.Fatalf("latest counts = %+v; retry success must replace pending", out)
	}
	b, _ := json.Marshal(out)
	var facts struct {
		Completed    []string `json:"completed"`
		Escalated    []string `json:"escalated"`
		PendingRetry []string `json:"pendingRetry"`
		Parked       []string `json:"parked"`
	}
	json.Unmarshal(b, &facts)
	if !slices.Equal(facts.Completed, []string{"actual-complete", "actual-retry"}) || !slices.Equal(facts.Escalated, []string{"actual-blocked"}) || len(facts.PendingRetry) != 0 || !slices.Equal(facts.Parked, []string{"actual-parked"}) {
		t.Fatalf("missing unique actual IDs: %s", b)
	}
}

func TestCodeOuterBucketsDoNotClobber(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "run.md")
	original := "phase: code\ncodeBuckets:\n  completed: actual-one\n  escalated: blocked\n  pendingRetry: retry\n  parked: parked\n  stalled: false\n  review: not-run\n  sweep: not-run: engine sweep follows\n  slowness: retained\\value\n  worktreesKept: /unknown\n  processes: unknown\n"
	os.WriteFile(p, []byte(original), 0600)
	writeBuckets(t, dir, p, "absent", "true", "absent", "absent")
	b, _ := os.ReadFile(p)
	if string(b) != original {
		t.Fatalf("outer writer clobbered child truth:\n%s", b)
	}
}

func applyCodeSnapshot(t *testing.T, dir, ledger string, r CodeResult) {
	t.Helper()
	s := snapshotCode(r)
	cmd := exec.Command("bash", "-c", codeSnapshotScript, "snapshot", filepath.Join(dir, "run.md"), s.SnapshotKey, ledger, filepath.Join(dir, "missing-kept"), "", progressLedgerTool(t), filepath.Join(dir, FormatPath), realRunRecord(t))
	cmd.Stdin = strings.NewReader(snapshotStdin(s))
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("snapshot: %v\n%s", err, b)
	}
	if err := matchRunState(t, s, dir, readProgressLedger(t, ledger, filepath.Join(dir, FormatPath))); err != nil {
		t.Fatal(err)
	}
}

// readEvidenceFile returns the evidence blob the snapshot writer left beside
// the progress ledger.
func readEvidenceFile(t *testing.T, ledger string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(ledger), evidenceFile))
	if err != nil {
		t.Fatalf("evidence file: %v", err)
	}
	return strings.TrimSpace(string(b))
}

func TestCodeSnapshotLargeEvidence(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ledger := filepath.Join(dir, "progress.md")
	paths := make([]string, 1800)
	for i := range paths {
		paths[i] = fmt.Sprintf("artifacts/%04d/%s", i, strings.Repeat("x", 80))
	}
	// A suite command with a very long argument list: the complete measurement
	// travels on stdin, never through argv.
	command := "go test " + strings.Join(paths, " ")
	result := CodeResult{Outcome: CodeBlockedOutcome, ReviewVerdict: "not-run", Sweep: "MEASUREMENT INVALID", Measurement: &SuiteMeasurement{Command: command, Status: "invalid", Exit: 1, Tip: "t1", DurationMs: 88}}
	applyCodeSnapshot(t, dir, ledger, result)
	proof := readEvidenceFile(t, ledger)
	raw, err := hex.DecodeString(proof)
	if err != nil {
		t.Fatal(err)
	}
	var measured SuiteMeasurement
	if err := json.Unmarshal(raw, &measured); err != nil {
		t.Fatal(err)
	}
	if measured.Command != command || measured.Tip != "t1" || measured.DurationMs != 88 {
		t.Fatal("evidence file truncated or changed producer facts")
	}
	for _, path := range []string{filepath.Join(dir, "run.md"), ledger} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		line := string(data)
		if strings.Contains(line, proof[:64]) || len(line) > 2000 {
			t.Fatalf("%s carries the evidence blob (%d bytes)", path, len(line))
		}
		if !strings.Contains(line, "evidence: "+evidenceFile) {
			t.Fatalf("%s lacks the evidence pointer: %s", path, line)
		}
		if !strings.Contains(line, "MEASUREMENT INVALID") {
			t.Fatalf("%s lost unsuccessful status", path)
		}
	}
}

func TestCodeRealProgressLedger(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// The production layout: the run's marker is {records}/format.json, the
	// ledger {records}/sdd/{epic}-plan/progress.md (ledger-digest reads a
	// ledger with no marker beside it from its view).
	ledger := filepath.Join(dir, "sdd", "E1-plan", "progress.md")
	if err := os.MkdirAll(filepath.Dir(ledger), 0o755); err != nil {
		t.Fatal(err)
	}
	before := "Task 16 (actual-complete): minor (deferred): retained reviewer text\nRecovery: exact existing evidence\n"
	os.WriteFile(ledger, []byte(before), 0600)
	r := CodeResult{Outcome: CodeBudgetOutcome, Counts: CodeLedger{Completed: []string{"actual-complete"}, PendingRetry: []string{"actual-retry"}}, ReviewVerdict: "not-run", Sweep: "not-run: engine sweep follows"}
	applyCodeSnapshot(t, dir, ledger, r)
	b, _ := os.ReadFile(ledger)
	for _, v := range []string{before, "Task 16 (actual-complete): complete", "Task 17 (actual-retry): pending retry", "Merge: actual-complete — complete", "Sweep: not-run: engine sweep follows"} {
		if !strings.Contains(string(b), v) {
			t.Fatalf("missing %q in %s", v, b)
		}
	}
	first := string(b)
	applyCodeSnapshot(t, dir, ledger, r)
	b, _ = os.ReadFile(ledger)
	if string(b) != first {
		t.Fatalf("replay changed ledger:\n%s", b)
	}
	r.Counts.Completed = []string{"actual-complete", "actual-retry"}
	r.Counts.PendingRetry = nil
	applyCodeSnapshot(t, dir, ledger, r)
	b, _ = os.ReadFile(ledger)
	if strings.Count(string(b), "Task 17 (actual-retry):") != 1 || !strings.Contains(string(b), "Task 17 (actual-retry): complete") {
		t.Fatalf("retry renumbered or duplicated: %s", b)
	}
	cmd := exec.Command("bash", filepath.Join(realRoot(t), "super-code", "scripts", "ledger-digest"), ledger)
	digest, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("digest: %v %s", err, digest)
	}
	if !strings.Contains(string(digest), "Task 17 (actual-retry): complete") || !strings.Contains(string(digest), "Recovery: exact existing evidence") {
		t.Fatalf("substantive digest: %s", digest)
	}
}

func TestCodeBucketsPreserveCleanupAndIdentity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "run.md")
	ledger := filepath.Join(dir, "progress.md")
	retained := "  slowness: unknown\\value & literal\n  worktreesKept: /retained space, branch\n  processes: unknown: /tmp/.git\n"
	os.WriteFile(p, []byte("phase: code\ncodeBuckets:\n  review: ready\n"+retained+"branch: retained\n"), 0600)
	m := &SuiteMeasurement{Before: SuiteIdentity{Client: SuiteRepository{Root: "/client root", Revision: "measured-client", Clean: true}, Engine: SuiteRepository{Root: "/engine root", Revision: "measured-engine", Clean: true}, EngineTarget: "/engine root/module", Available: true}, Status: "pass", Exit: 0}
	m.After = m.Before
	m.Tip, m.DurationMs = "measured-client", 31
	r := CodeResult{Outcome: CodeDrainedOutcome, Counts: CodeLedger{Completed: []string{"actual-id"}}, ReviewVerdict: "not-run", Sweep: "1 passed, 0 failed, 0 errors @ measured-client", Measurement: m}
	applyCodeSnapshot(t, dir, ledger, r)
	b, _ := os.ReadFile(p)
	for _, v := range []string{retained, "phase: code", "branch: retained", "  review: not-run"} {
		if !strings.Contains(string(b), v) {
			t.Fatalf("lost %q: %s", v, b)
		}
	}
	if strings.Count(string(b), "codeBuckets:") != 1 {
		t.Fatalf("duplicate buckets: %s", b)
	}
	if !strings.Contains(string(b), "  sweep: "+r.Sweep+" — evidence: "+evidenceFile) {
		t.Fatalf("sweep summary/stamp changed: %s", b)
	}
	// Decode the actual durable facts, rather than an in-memory round trip.
	raw, err := hex.DecodeString(readEvidenceFile(t, ledger))
	if err != nil {
		t.Fatal(err)
	}
	var persisted SuiteMeasurement
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{p} {
		if !reflect.DeepEqual(&persisted, m) {
			t.Fatalf("%s identity changed: %+v", path, persisted)
		}
	}
	r.Sweep = "not-run: engine sweep follows"
	r.Measurement = nil
	applyCodeSnapshot(t, dir, ledger, r)
	b, _ = os.ReadFile(p)
	if !strings.Contains(string(b), retained) || !strings.Contains(string(b), "sweep: not-run: engine sweep follows") {
		t.Fatalf("stale invocation or lost unknown: %s", b)
	}
}

func TestCodeProgressUsesPlanOrdinal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ledger := filepath.Join(dir, "progress.md")
	plan := filepath.Join(dir, "E1-plan.md")
	os.WriteFile(plan, []byte("## Task 16: Actual task\n\nBead: actual-id\n"), 0600)
	s := snapshotCode(CodeResult{Counts: CodeLedger{Completed: []string{"actual-id"}}, ReviewVerdict: "not-run", Sweep: "not-run"})
	cmd := exec.Command("bash", "-c", codeSnapshotScript, "snapshot", filepath.Join(dir, "run.md"), s.SnapshotKey, ledger, "absent", plan, progressLedgerTool(t), filepath.Join(dir, FormatPath), realRunRecord(t))
	cmd.Stdin = strings.NewReader(snapshotStdin(s))
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write: %v %s", err, b)
	}
	b, _ := os.ReadFile(ledger)
	if !strings.Contains(string(b), "Task 16 (actual-id): complete") {
		t.Fatalf("did not reuse plan ordinal: %s", b)
	}
}

func TestCodeFailedSnapshotCannotClaimDrained(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w)
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Closed})
	wftest.Exit(w, 1, "bash", "-c", codeSnapshotScript)
	tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(wftest.Resume())
	if tr.Terminal() == "harnessDrained" {
		t.Fatalf("failed snapshot claimed drained: %v", tr.Route())
	}
}

func TestCodeSnapshotsAllTerminalPaths(t *testing.T) {
	t.Parallel()
	view := wf.Inspect(Code().Def())
	for _, c := range []struct {
		snapshot, terminal string
		outcome            CodeOutcome
	}{
		{"DrainedSnapshot", "CodeDrained", CodeDrainedOutcome}, {"BudgetSnapshot", "CodeBudget", CodeBudgetOutcome},
		{"OutageSnapshot", "CodeOutage", CodeOutageOutcome}, {"BlockedSnapshot", "CodeBlocked", CodeBlockedOutcome}, {"StalledSnapshot", "CodeStalled", CodeStalledOutcome},
	} {
		t.Run(c.terminal, func(t *testing.T) {
			s := findState(t, view, c.snapshot)
			if len(s.Edges) != 1 || !slices.ContainsFunc(s.Edges[0].Effects, func(e string) bool { return strings.HasPrefix(e, "shell.run key=code-snapshot/") }) {
				t.Fatalf("terminal snapshot missing: %+v", s)
			}
			check := findState(t, view, s.Edges[0].To)
			if !slices.ContainsFunc(check.Edges, func(e wf.EdgeView) bool { return e.Label == "snapshot persisted" && e.To == c.terminal }) {
				t.Fatalf("unchecked terminal snapshot: %+v", check)
			}
			dir := t.TempDir()
			r := CodeResult{Outcome: c.outcome, ReviewVerdict: "not-run", Sweep: "not-run: engine sweep follows"}
			applyCodeSnapshot(t, dir, filepath.Join(dir, "progress.md"), r)
			b, _ := os.ReadFile(filepath.Join(dir, "run.md"))
			for _, v := range []string{"  completed: \n", "  escalated: \n", "  pendingRetry: \n", "  parked: \n", "  review: not-run\n", "  sweep: not-run: engine sweep follows\n"} {
				if !strings.Contains(string(b), v) {
					t.Fatalf("incomplete no-task snapshot, missing %q: %s", v, b)
				}
			}
		})
	}
	for _, code := range []int{0, 2, 4} {
		t.Run(fmt.Sprint("no-round-", code), func(t *testing.T) {
			w := newGateWorld()
			tracker := newTracker(w)
			roundSnapshotFiles(t, w, tracker, "")
			wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Closed})
			assetsRoot := skillsRootDir(t)
			params := harnessParams(t)
			wftest.Exit(w, code, "bash", filepath.Join(assetsRoot, "super-code", "scripts", "close-in-tree-epics"))
			tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(wftest.Resume())
			want := map[int]string{0: "harnessDrained", 2: "harnessBlocked", 4: "harnessOutage"}[code]
			if tr.Terminal() != want {
				t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
			}
			found := false
			for _, e := range wftest.Applied(w) {
				raw, _ := json.Marshal(e.Args)
				if strings.Contains(string(raw), "code-snapshot") {
					found = true
				}
			}
			if !found {
				t.Fatal("no-round terminal did not persist a snapshot")
			}
		})
	}
}

func TestCodeFinalReviewUsesRealLedger(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	w := newGateWorld()
	tracker := newTracker(w, trackedBead{ID: "t1"})
	roundSnapshotFiles(t, w, tracker, "", dir)
	tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(taskScript(headH1), wftest.SubmitAt("FinalRev", cleanReview()))...)
	writes := 0
	for _, effect := range wftest.Applied(w) {
		if strings.Contains(argvString(effect), "code-snapshot") {
			writes++
		}
	}
	if tr.Terminal() != "harnessDrained" || writes < 3 {
		t.Fatalf("terminal=%s writes=%d route=%v", tr.Terminal(), writes, tr.Route())
	}
	ledger := "/records/sdd/E1-plan/progress.md"
	b, err := os.ReadFile(filepath.Join(dir, ledger))
	if err != nil || !strings.Contains(string(b), "Task 1 (t1): complete") {
		t.Fatalf("real ledger: %v %s", err, b)
	}
	reviewed := false
	preReview := false
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalEffectIntent && r.State == "ReviewSnapshot" {
			var data wf.EffectIntentData
			json.Unmarshal(r.Data, &data)
			raw, _ := json.Marshal(data.Effect.Args)
			preReview = strings.Contains(string(raw), "review: not-run") && strings.Contains(string(raw), "not-run: engine sweep follows")
		}
		if r.Kind == wf.JournalInstructionIssued && r.State == "FinalRev" {
			instruction := issuedAt(t, r)
			reviewed = true
			if !preReview || !strings.Contains(instruction.Prompt, ledger) || strings.Contains(instruction.Prompt, `LEDGER: run.md#codeBuckets`) {
				t.Fatalf("FinalRev missing actual persisted progress: %s", instruction.Prompt)
			}
		}
	}
	if !reviewed {
		t.Fatal("FinalRev not dispatched")
	}
	digest, err := exec.Command("bash", filepath.Join(realRoot(t), "super-code", "scripts", "ledger-digest"), filepath.Join(dir, ledger)).CombinedOutput()
	if err != nil || !strings.Contains(string(digest), "Task 1 (t1): complete") {
		t.Fatalf("real produced ledger rejected: %v %s", err, digest)
	}
}

func TestCodeLegacyBucketsPreserveUnknownCleanup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "run.md")
	retained := "  slowness: retained\\value\n  worktreesKept: /unknown\n  processes: unknown\n"
	os.WriteFile(p, []byte("phase: code\ncodeBuckets:\n  stalled: false\n  review: none\n"+retained), 0600)
	writeBuckets(t, dir, p, "absent", "true", "absent", "absent")
	b, _ := os.ReadFile(p)
	for _, v := range strings.Split(strings.TrimSpace(retained), "\n") {
		if !strings.Contains(string(b), strings.TrimSpace(v)) {
			t.Fatalf("lost unresolved cleanup %q: %s", v, b)
		}
	}
}

func TestCodeOutageRetainsJustSettledTaskIDs(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tracker := newTracker(w, trackedBead{ID: "t1"})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), ontoO1)
	roundSnapshotFiles(t, w, tracker, "")
	wftest.Unavailable(w, bd.CloseEligible("E1"))
	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		if tracker.closed["t1"] {
			now = now.Add(5 * time.Minute)
		}
		return now
	}
	steps := append(taskScript(headH1), wftest.Resume(), wftest.Resume(), wftest.Resume(), wftest.Resume())
	tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithClock(clock), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessOutage" {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	var result CodeResult
	for _, r := range records(tr, wf.JournalChildSettled) {
		var data wf.ChildSettledData
		json.Unmarshal(r.Data, &data)
		if data.State == "harnessRun" {
			json.Unmarshal(data.Result, &result)
		}
	}
	if !slices.Equal(result.Counts.Completed, []string{"t1"}) {
		t.Fatalf("outage lost just-settled Map result: %+v", result)
	}
	want := []TaskLanding{{ID: "t1", Base: ontoO1, Head: headH1}}
	if !slices.Equal(result.Landings, want) {
		t.Fatalf("outage landings %+v, want %+v", result.Landings, want)
	}
}

func TestCodeProgressReplayRetainsEarlierInvocationTasks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ledger := filepath.Join(dir, "progress.md")
	r := CodeResult{Counts: CodeLedger{Completed: []string{"earlier-task"}}, ReviewVerdict: "ready", Sweep: "old sweep"}
	applyCodeSnapshot(t, dir, ledger, r)
	r = CodeResult{ReviewVerdict: "not-run", Sweep: "not-run: engine sweep follows"}
	applyCodeSnapshot(t, dir, ledger, r)
	b, _ := os.ReadFile(ledger)
	if !strings.Contains(string(b), "Task 1 (earlier-task): complete") || strings.Count(string(b), "Task 1 (earlier-task):") != 1 {
		t.Fatalf("new no-task invocation erased history: %s", b)
	}
}

func TestCodeProgressWorkspaceDoesNotDirtyProduct(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := func(argv ...string) string {
		t.Helper()
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", argv, err, b)
		}
		return string(b)
	}
	run("git", "init", "-q")
	os.WriteFile(filepath.Join(dir, "product"), []byte("product\n"), 0600)
	run("git", "add", "product")
	run("git", "-c", "user.name=fixture", "-c", "user.email=fixture@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	ledger := filepath.Join(t.TempDir(), "records/sdd/E1-plan/progress.md") // outside the product tree
	run("node", progressLedgerTool(t), "launch", "--ledger", ledger, "--format", filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(ledger))), FormatPath),
		"--set", "mechanism", "ordinary-subagents", "--set", "epic", "E1", "--set", "branch", "integration", "--set", "integrationWorktree", "/worktree", "--set", "runTag", "tag", "--set", "invocationId", "inv", "--set", "mergeCheck", "none")
	if status := run("git", "status", "--porcelain"); status != "" {
		t.Fatalf("progress workspace dirtied product: %s", status)
	}
	os.WriteFile(filepath.Join(dir, "product"), []byte("changed product\n"), 0600)
	if status := run("git", "status", "--porcelain"); !strings.Contains(status, "product") {
		t.Fatalf("product change was hidden: %s", status)
	}
}

func TestCodeSweepReportStatusCompatibility(t *testing.T) {
	t.Parallel()
	for _, marker := range []string{"FAIL", "DEFERRED", "INVALID", "UNAVAILABLE"} {
		t.Run(marker, func(t *testing.T) {
			dir := t.TempDir()
			run := filepath.Join(dir, "run.md")
			if err := os.WriteFile(run, []byte("flags: skipPlanRoast=false skipCodeRoast=false\nphase: report\n"), 0600); err != nil {
				t.Fatal(err)
			}
			identity := SuiteIdentity{Client: SuiteRepository{Root: "/client/" + marker + "-fixture", Revision: "3f9c2e1", Clean: true}, Engine: SuiteRepository{Root: "/engine/" + marker + "-fixture", Revision: "abc1234", Clean: true}, EngineTarget: "/engine/" + marker + "-fixture/module", Available: true, ArtifactDirectory: dir}
			m := &SuiteMeasurement{Before: identity, After: identity, Status: "pass", Exit: 0, Command: "suite"}
			r := CodeResult{Outcome: CodeDrainedOutcome, ReviewVerdict: "ready", Sweep: "3f9c2e1 — 1 passed, 0 failed, 0 errors, 0 skipped; failing: none; command: suite @ 3f9c2e1", Measurement: m}
			applyCodeSnapshot(t, dir, filepath.Join(dir, "progress.md"), r)
			cmd := exec.Command("bash", filepath.Join(realRoot(t), "super-auto", "scripts", "report-status"), run, "--tip", "3f9c2e1")
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != "status: clean\n" {
				t.Errorf("identity-only marker degraded production report-status: %v\n%s", err, out)
			}
			// The identity is carried whole in the evidence file the sweep scalar points to.
			data, err := os.ReadFile(run)
			if err != nil {
				t.Fatal(err)
			}
			raw, derr := hex.DecodeString(readEvidenceFile(t, filepath.Join(dir, "progress.md")))
			var kept SuiteMeasurement
			if derr != nil || json.Unmarshal(raw, &kept) != nil || !reflect.DeepEqual(&kept, m) || !strings.Contains(string(data), "evidence: "+evidenceFile) {
				t.Errorf("identity not retained whole in the evidence file: %v %s", derr, data)
			}
		})
	}
}

// These boundaries execute the actual writer and read actual files. Removing a
// producer guard or trusting exit zero instead of durable facts breaks the cases.
func roundSnapshotFiles(t *testing.T, w *wftest.World, tracker *tracker, damage string, existingDir ...string) string {
	t.Helper()
	dir := t.TempDir()
	if len(existingDir) > 0 {
		dir = existingDir[0]
	}
	// mixed-null: once a round's two tasks have filed their blocker beads,
	// bd ready fails until the round's snapshot is written, so each round's
	// settle read errs however many hand-out reads precede it.
	blockers, failing := 0, false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Adapter == "bd" && e.Op == "close" {
			tracker.closed[e.Args["id"].(string)] = true
		}
		if e.Adapter == "bd" && e.Op == "create" {
			if blockers++; blockers%2 == 0 {
				failing = true
			}
		}
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if len(argv) < 4 || argv[3] != "code-snapshot" {
			return
		}
		failing = false
		for i := range argv {
			if p, ok := typedAssetPath(argv[i]); ok {
				argv[i] = p
				continue
			}
			argv[i] = strings.Replace(argv[i], "/records/", dir+"/records/", 1) // {records} is bound to /records
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		stdin, _ := e.Args["stdin"].(string)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("snapshot writer: %v %s", err, b)
		}
		path := filepath.Join(dir, "records/run.md")
		stale := "codeBuckets:\n  completed: stale\nSweep: stale [code-sweep]\n"
		// A run that keeps the record: the check reads run.json (sw-y7pu 6c).
		if _, err := os.Stat(filepath.Join(dir, "records", runRecordSidecar)); err == nil {
			path = filepath.Join(dir, "records", runRecordSidecar)
			stale = `{"v":1,"title":{"skill":"s","slug":"s"},"fields":[],"codeBuckets":{"completed":["stale"],"escalated":[],"pendingRetry":[],"parked":[],"stalled":false,"review":"x","sweep":"stale","worktreesKept":[],"externalChange":null},"approvals":[]}` + "\n"
		}
		if strings.HasPrefix(damage, "ledger-") {
			// The progress records are what the check reads now.
			path = filepath.Join(dir, "records/sdd/E1-plan", progressSidecarName)
			stale = `{"v":1,"kind":"sweep","value":"stale"}` + "\n"
		}
		switch strings.TrimPrefix(damage, "ledger-") {
		case "missing":
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		case "stale":
			if err := os.WriteFile(path, []byte(stale), 0600); err != nil {
				t.Fatal(err)
			}
		case "malformed":
			if err := os.WriteFile(path, []byte("not a snapshot\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if raw, ok := fakeHeadRead(d); ok {
			return raw, true
		}
		if d.Adapter == "bd" && d.Op == "ready" {
			if damage == "mixed-null" && failing {
				return nil, false
			}
			items := []TaskItem{}
			for _, b := range tracker.beads {
				if !tracker.closed[b.ID] && (b.BlockedBy == "" || tracker.closed[b.BlockedBy]) {
					items = append(items, TaskItem{ID: b.ID})
				}
			}
			raw, _ := json.Marshal(items)
			return raw, true
		}
		if d.Adapter == "bd" && d.Op == "epic_close_eligible" {
			ids := []string{}
			if len(tracker.closed) == len(tracker.beads) {
				ids = append(ids, "E1")
			}
			raw, _ := json.Marshal(ids)
			return raw, true
		}
		if d.Adapter != "shell" {
			return nil, false
		}
		var argv []string
		raw, _ := json.Marshal(d.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if raw, ok := stampRead(d); ok {
			return raw, true
		}
		if raw, ok := emptyLedgerRead(d); ok {
			return raw, true
		}
		if len(argv) == 5 && argv[2] == progressFileReadScript {
			// A progress ledger read: the writer's real files, missing as exit 3.
			result := shell.Result{}
			if damage == "ledger-unreadable" {
				result.Exit = 1
			} else if data, err := os.ReadFile(filepath.Join(dir, argv[4])); err != nil {
				result.Exit = 3
			} else {
				result.Stdout = string(data)
			}
			raw, _ = json.Marshal(result)
			return raw, true
		}
		if len(argv) == 5 && argv[0] == "node" && argv[2] == "read" && argv[4] == "/records/run.md" {
			// The run record's reader, run for real over the fixture's files.
			result := shell.Result{}
			if damage == "unreadable" {
				result.Exit = 1
			} else {
				cmd := exec.Command("node", realRunRecord(t), "read", "--run", filepath.Join(dir, argv[4]))
				var out, errb strings.Builder
				cmd.Stdout, cmd.Stderr = &out, &errb
				if err := cmd.Run(); err != nil {
					result.Exit = 1
					if x, ok := err.(*exec.ExitError); ok {
						result.Exit = x.ExitCode()
					}
				}
				result.Stdout, result.Stderr = out.String(), errb.String()
			}
			raw, _ = json.Marshal(result)
			return raw, true
		}
		if len(argv) != 2 || argv[0] != "cat" || argv[1] != "/records/run.md" {
			return nil, false
		}
		result := shell.Result{}
		if damage == "unreadable" || damage == "ledger-unreadable" && argv[1] != "/records/run.md" {
			result.Exit = 1
		} else {
			data, err := os.ReadFile(filepath.Join(dir, argv[1]))
			if err != nil {
				result.Exit = 1
			} else {
				result.Stdout = string(data)
			}
		}
		raw, _ = json.Marshal(result)
		return raw, true
	})
	return dir
}

func TestCodeRoundSnapshotProducingEdges(t *testing.T) {
	t.Parallel()
	view := wf.Inspect(Code().Def())
	ends := findState(t, view, "RoundEnd")
	producers := 0
	for _, edge := range ends.Edges {
		if !slices.ContainsFunc(edge.Effects, func(e string) bool { return strings.HasPrefix(e, "shell.run key=code-snapshot/") }) {
			continue
		}
		producers++
		check := findState(t, view, edge.To)
		// The edge is Optional only because its target reads the files back
		// and fails on a write that did not land.
		if !edge.Optional || len(check.Observes) == 0 {
			t.Errorf("%s accepts unchecked producing snapshot at %s", edge.Label, edge.To)
		}
	}
	if producers != len(codeRounds) { // one per RoundEnd route
		t.Fatalf("got %d producers", producers)
	}
	for _, scenario := range []string{"progress", "drained", "blocked", "null-outage", "no-progress"} {
		t.Run(scenario, func(t *testing.T) {
			w := newGateWorld()
			var steps []wftest.Step
			var tracker *tracker
			switch scenario {
			case "progress":
				tracker = newTracker(w, trackedBead{ID: "t1"})
				steps = append(taskScript(headH1), wftest.SubmitAt("FinalRev", cleanReview()))
			case "drained":
				tracker = newTracker(w)
				steps = []wftest.Step{wftest.SubmitAt("FinalRev", cleanReview())}
			case "blocked":
				tracker = newTracker(w, trackedBead{ID: "t1", BlockedBy: "missing"})
			case "no-progress":
				tracker = newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
				for range 6 {
					steps = append(steps, script(exhaust(2, implRefused), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
				}
			case "null-outage":
				tracker = newTracker(w)
				wftest.Unavailable(w, codeReady)
			}
			damage := ""
			if scenario == "no-progress" {
				damage = "mixed-null"
			}
			dir := roundSnapshotFiles(t, w, tracker, damage)
			if len(steps) == 0 {
				steps = []wftest.Step{wftest.Resume()}
			}
			tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
			want := map[string]string{"progress": "harnessDrained", "drained": "harnessDrained", "blocked": "harnessBlocked", "null-outage": "harnessOutage", "no-progress": "harnessStalled"}[scenario]
			if tr.Terminal() != want {
				t.Fatalf("terminal=%s route=%v", tr.Terminal(), tr.Route())
			}
			ledger, err := os.ReadFile(filepath.Join(dir, "records/sdd/E1-plan/progress.md"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(ledger), "Sweep: not-run: engine sweep follows [code-sweep]") != 1 {
				t.Fatalf("missing managed sweep: %s", ledger)
			}
			if scenario == "progress" && !strings.Contains(string(ledger), "Task 1 (t1): complete [code-state]") {
				t.Fatalf("lost settled task: %s", ledger)
			}
			if scenario == "null-outage" && count(snapshotRoute(tr), "RoundEnd") != 3 {
				t.Fatalf("null retry bound: %v", tr.Route())
			}
		})
	}
	t.Run("budget", func(t *testing.T) {
		w := newGateWorld()
		tracker := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
		dir := roundSnapshotFiles(t, w, tracker, "")
		d := codeHarness(true)
		journal := wf.MemJournal()
		adapters := wf.NewAdapters()
		if err := adapters.Register(w); err != nil {
			t.Fatal(err)
		}
		engine := wf.NewEngine(journal, adapters, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootDir(t), Defs: []*wf.Def{d}, Harness: "claude", RunBudget: wf.RunBudget{Turns: 1}})
		run, err := engine.Run(d, harnessParams(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		instructions, err := engine.Next(run, "")
		if err != nil || len(instructions) != 1 {
			t.Fatalf("budget instructions: %v %v", instructions, err)
		}
		data, _ := json.Marshal(codeImplOut{Status: implDone, Head: headH1})
		if _, err := engine.Submit(run, wf.Submission{Token: instructions[0].Token, Output: data}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.Next(run, ""); err != nil {
			t.Fatal(err)
		}
		status, err := engine.Status(run)
		if err != nil || status.Terminal != "harnessBudget" {
			t.Fatalf("budget result: %+v %v", status, err)
		}
		unlock, err := journal.Lock(run)
		if err != nil {
			t.Fatal(err)
		}
		records, err := journal.Records(run)
		unlock()
		if err != nil {
			t.Fatal(err)
		}
		checked := false
		for _, record := range records {
			if record.Kind == wf.JournalTransition && strings.HasSuffix(record.State, "RoundSnapshotWritten") {
				checked = true
			}
		}
		if !checked {
			t.Fatal("budget snapshot bypassed producer check")
		}
		ledger, err := os.ReadFile(filepath.Join(dir, "records/sdd/E1-plan/progress.md"))
		if err != nil || !strings.Contains(string(ledger), "pending retry [code-state]") {
			t.Fatalf("budget lost unsettled task facts: %s %v", ledger, err)
		}
	})

}

func TestCodeRoundSnapshotRejectsUnpersistedFacts(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"drained", "progress", "blocked"} {
		for _, damage := range []string{"effect-failed", "missing", "stale", "malformed", "unreadable", "ledger-missing", "ledger-stale", "ledger-malformed", "ledger-unreadable"} {
			t.Run(scenario+"/"+damage, func(t *testing.T) {
				w := newGateWorld()
				tracker := newTracker(w)
				steps := []wftest.Step{wftest.Resume()}
				if scenario == "progress" {
					tracker = newTracker(w, trackedBead{ID: "t1"})
					steps = taskScript(headH1)
				}
				if scenario == "blocked" {
					tracker = newTracker(w, trackedBead{ID: "t1", BlockedBy: "missing"})
				}
				roundSnapshotFiles(t, w, tracker, damage)
				if damage == "effect-failed" {
					wftest.Exit(w, 1, "bash", "-c", codeSnapshotScript)
				}
				tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
				route := snapshotRoute(tr)
				if len(records(tr, wf.JournalRefused)) == 0 {
					t.Errorf("missing verification failure journal: %v", route)
				}
				if !slices.Contains(route, "RoundEnd") {
					t.Fatalf("producer not exercised: %v", route)
				}
				for _, unsafe := range []string{"Finish", "FinalRev", "DrainedSnapshot", "BlockedSnapshot", "StalledSnapshot", "OutageSnapshot", "BudgetSnapshot", "CodeDrained", "CloseReady"} {
					if unsafe == "CloseReady" {
						if count(route, unsafe) > 1 {
							t.Errorf("failed snapshot reentered round: %v", route)
						}
					} else if slices.Contains(route, unsafe) {
						t.Errorf("%s continued to %s: %v", damage, unsafe, route)
					}
				}
				if tr.Terminal() == "harnessDrained" {
					t.Fatalf("claimed persisted success: %v", route)
				}
			})
		}
	}
}

func snapshotRoute(tr *wftest.Trace) []string {
	route := tr.Route()
	for i, s := range route {
		route[i] = strings.TrimPrefix(s, "super-code/")
	}
	return route
}

func TestCodeSnapshotSemanticRecords(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ledger := filepath.Join(dir, "progress.md")
	result := CodeResult{Counts: CodeLedger{Completed: []string{"actual"}, Escalated: []string{"blocked"}, PendingRetry: []string{"retry"}, Parked: []string{"parked"}}, ReviewVerdict: "not-run", Sweep: "not-run: engine sweep follows"}
	applyCodeSnapshot(t, dir, ledger, result)
	run, _ := os.ReadFile(filepath.Join(dir, "run.md"))
	progress, _ := os.ReadFile(ledger)
	records := readProgressLedger(t, ledger, filepath.Join(dir, FormatPath))
	snap := snapshotCode(result)
	if err := matchCodeSnapshot(snap, string(run), records); err != nil {
		t.Fatal(err)
	}
	// The records, not the view, are what the check reads now.
	for name, drop := range map[string]func(ProgressRecord) bool{
		"task":  func(r ProgressRecord) bool { return r.Kind == "task" && r.Task == "actual" },
		"merge": func(r ProgressRecord) bool { return r.Kind == "merge" },
		"sweep": func(r ProgressRecord) bool { return r.Kind == "sweep" },
	} {
		stale := records
		stale.Records = slices.DeleteFunc(slices.Clone(records.Records), drop)
		if err := matchCodeSnapshot(snap, string(run), stale); err == nil {
			t.Errorf("accepted records without their %s", name)
		}
	}
	for _, change := range []struct{ old, new string }{
		{"  completed: actual", "  completed: other"}, {"  escalated: blocked", "  escalated:"}, {"  pendingRetry: retry", "  pendingRetry:"}, {"  parked: parked", "  parked:"}, {"  stalled: false", "  stalled: true"}, {"  review: not-run", "  review: ready"}, {"  sweep: not-run: engine sweep follows", "  sweep: green"},
	} {
		if err := matchCodeSnapshot(snap, strings.ReplaceAll(string(run), change.old, change.new), records); err == nil {
			t.Errorf("accepted stale %s", change.old)
		}
	}
	for _, change := range []struct{ old, new string }{
		{"Task 1 (actual): complete [code-state]", ""}, {"complete [code-state]", "pending retry [code-state]"}, {"Merge: actual — complete [code-merge]", ""}, {"Task 2 (blocked): BLOCKED [code-state]", "Task x (blocked): BLOCKED [code-state]"}, {"Sweep: not-run: engine sweep follows [code-sweep]", ""},
	} {
		// A ledger written before the records is checked by its lines.
		if err := matchCodeSnapshot(snap, string(run), progressLedger{Legacy: strings.ReplaceAll(string(progress), change.old, change.new)}); err == nil {
			t.Errorf("accepted missing/stale %s", change.old)
		}
	}
}

// A failed ledger replacement must not leave new evidence beside sweep lines
// that describe the previous measurement.
func TestCodeSnapshotEvidenceWrittenAfterLedger(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ledger := filepath.Join(dir, "progress.md")
	evidencePath := filepath.Join(dir, evidenceFile)
	os.WriteFile(evidencePath, []byte("old-evidence"), 0600)
	// The ledger cannot be replaced: a directory stands at its path.
	if err := os.Mkdir(ledger, 0o755); err != nil {
		t.Fatal(err)
	}
	s := snapshotCode(CodeResult{Outcome: CodeBlockedOutcome, ReviewVerdict: "not-run", Sweep: "MEASUREMENT INVALID", Measurement: &SuiteMeasurement{Command: "suite", Status: "invalid", Exit: 1}})
	cmd := exec.Command("bash", "-c", codeSnapshotScript, "snapshot", filepath.Join(dir, "run.md"), s.SnapshotKey, ledger, filepath.Join(dir, "missing-kept"), "", progressLedgerTool(t), filepath.Join(dir, FormatPath), realRunRecord(t))
	cmd.Stdin = strings.NewReader(snapshotStdin(s))
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("snapshot succeeded despite failing ledger rename:\n%s", b)
	}
	if got := readEvidenceFile(t, ledger); got != "old-evidence" {
		t.Fatalf("evidence replaced before the ledger: %q", got)
	}
	left, _ := filepath.Glob(filepath.Join(dir, evidenceFile+".*"))
	if len(left) != 0 {
		t.Fatalf("staged evidence left behind: %v", left)
	}
}

// A successor chain (or a re-entry) launches Code again: codeBuckets.completed
// keeps the earlier launches' ids before the new ones, the other bucket lines
// are the latest launch's, and the snapshot check still accepts the block.
func TestCodeSnapshotCompletedAccumulates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ledger := filepath.Join(dir, "progress.md")
	first := CodeResult{Counts: CodeLedger{Completed: []string{"E1.1", "E1.2"}, Escalated: []string{"E1.3"}}, ReviewVerdict: "not-run", Sweep: "not-run: engine sweep follows"}
	applyCodeSnapshot(t, dir, ledger, first)
	second := CodeResult{Counts: CodeLedger{Completed: []string{"E1.3"}}, ReviewVerdict: "ready", Sweep: "not-run: engine sweep follows"}
	applyCodeSnapshot(t, dir, ledger, second)
	run, _ := os.ReadFile(filepath.Join(dir, "run.md"))
	if !strings.Contains(string(run), "  completed: E1.1, E1.2, E1.3\n") || strings.Contains(string(run), "  escalated: E1.3") || !strings.Contains(string(run), "  review: ready") {
		t.Errorf("run.md block:\n%s", run)
	}
	progress := readProgressLedger(t, ledger, filepath.Join(dir, FormatPath))
	if err := matchCodeSnapshot(snapshotCode(second), string(run), progress); err != nil {
		t.Errorf("the accumulated block fails the snapshot check: %v", err)
	}
	if err := matchCodeSnapshot(snapshotCode(CodeResult{Counts: CodeLedger{Completed: []string{"E1.9"}}, ReviewVerdict: "ready", Sweep: "not-run: engine sweep follows"}), string(run), progress); err == nil {
		t.Error("a completed id the block lacks was accepted")
	}
	// A third launch escalates a reopened E1.2: it leaves completed.
	third := CodeResult{Counts: CodeLedger{Escalated: []string{"E1.2"}}, ReviewVerdict: "not-ready", Sweep: "not-run: engine sweep follows"}
	applyCodeSnapshot(t, dir, ledger, third)
	run, _ = os.ReadFile(filepath.Join(dir, "run.md"))
	if !strings.Contains(string(run), "  completed: E1.1, E1.3\n") || !strings.Contains(string(run), "  escalated: E1.2\n") {
		t.Errorf("run.md block after a reopened task escalated:\n%s", run)
	}
}

// snapshotStdin is the code-snapshot effect's stdin for s.
func snapshotStdin(s codeSnapshot) string {
	return s.Snapshot + "\x00" + s.ProgressInput + "\x00" + s.Buckets + "\x00" + s.Evidence
}

// matchRunState checks the run's state in dir holds s, as the snapshot's
// readback does: the record when format.json marks it, else run.md's text.
func matchRunState(t *testing.T, s codeSnapshot, dir string, progress progressLedger) error {
	t.Helper()
	out, err := exec.Command("node", realRunRecord(t), "read", "--run", filepath.Join(dir, "run.md")).Output()
	if err != nil {
		t.Fatalf("run-record read: %v", err)
	}
	st, err := decodeRunState(shell.Result{Stdout: string(out)})
	if err != nil {
		t.Fatal(err)
	}
	if st.Marker {
		if err := matchRecordBuckets(s, st.Record.CodeBuckets); err != nil {
			return err
		}
		return matchProgress(s, progress)
	}
	return matchCodeSnapshot(s, st.Legacy, progress)
}
