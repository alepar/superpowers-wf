package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func repairDiagnosis(regression bool) topSweepFixOut {
	name, key := "TestParser", "parser"
	if regression {
		name, key = "TestOther", "other"
	}
	return topSweepFixOut{Groups: []sweepCause{{Key: key, Title: "repair " + key, Description: "Fix within approved spec", Tests: []string{name}, Evidence: []string{"suite.log:1; baseline.log:2; task-base.log:3"}, InScope: true, Attribution: "run"}}, Tests: []sweepTest{{ID: name, Status: "fail", Evidence: "suite.log:1"}, {ID: "TestOther", Status: "pass", Evidence: "suite.log:2"}}}
}

// The world simulates only external boundaries. Production state closures,
// Code inputs, keyed bead effects and the collection routes all execute.
func repairWorld(t *testing.T, r *topRun, statuses ...string) *sweepRepairRecord {
	t.Helper()
	return repairWorldWithWriteFailure(t, r, sweepWriteFailure{}, statuses...)
}

// One configuration scripts both the producer exit and durable publication.
// OnApply runs before World selects its scripted exit, so publishing every
// intended stdin there would incorrectly replace durable data on failure.
type sweepWriteFailure struct {
	producer string
	at       int
	receipt  *wf.RunResult
}

func repairWorldWithWriteFailure(t *testing.T, r *topRun, failure sweepWriteFailure, statuses ...string) *sweepRepairRecord {
	t.Helper()
	if failure.producer != "" {
		script := sweepRecordScript
		if failure.producer == "suite-receipt" {
			script = suiteReceiptScript
		}
		wftest.ExitOnce(r.world, 1, "bash", "-c", script, failure.producer)
		for i := 1; i < failure.at; i++ {
			wftest.ExitOnce(r.world, 0, "bash", "-c", script, failure.producer)
		}
	}
	record := new(sweepRepairRecord)
	invalidDir := t.TempDir()
	invalidPath := filepath.Join(invalidDir, rec(RunMDPath))
	if err := os.MkdirAll(filepath.Dir(invalidPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(invalidPath, []byte("phase: report\ncodeBuckets:\n  sweep: old green\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// ExitOnce rules are matched newest first, so enqueue the observed suite
	// receipts in reverse order. Revalidation commands are unaffected.
	for i := len(statuses) - 1; i >= 0; i-- {
		exit := 0
		if statuses[i] == "fail" {
			exit = 1
		}
		if statuses[i] == "unavailable" {
			exit = 124
		}
		wftest.ExitOnce(r.world, exit, "bash", "-c", suiteScript, "suite")
	}
	visits := 0
	snapshotted := false // the report inputs are computed: the draft, then the final pair check, follow
	receipt := failure.receipt
	producerVisits := 0
	created := []bd.Issue{}
	wftest.OnApply(r.world, func(e wf.ExternalEffect) {
		if r.onApply != nil {
			r.onApply(e)
		}
		if hook := rInvalidFiles.get(r.world); hook != nil {
			hook(e)
		}
		if e.Adapter == "bd" && e.Op == "create" {
			raw, _ := json.Marshal(e.Args["issue"])
			var issue bd.Issue
			_ = json.Unmarshal(raw, &issue)
			if strings.HasPrefix(issue.Title, "sweep-") {
				issue.ID = fmt.Sprintf("F%d", len(created)+1)
				created = append(created, issue)
			}
		}
		var argv []string
		b, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(b, &argv)
		if len(argv) > 5 && (argv[3] == "sweep-facts" && argv[5] == "INVALID measurement" || argv[3] == "run-field" && argv[4] == "sweepFix" && argv[5] == "INVALID post-draft product pair; report blocked") {
			argv = inDir(invalidDir, argv)
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Dir = invalidDir
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("invalid facts writer: %v %s", err, b)
			}
		}
		if len(argv) > 3 && argv[3] == "suite" {
			visits++
		}
		if e.Adapter == "wf" && e.Op == "status_snapshot" { // the engine's own effect (F4)
			snapshotted = true
		}
		if len(argv) > 3 && argv[3] == failure.producer {
			producerVisits++
			if producerVisits == failure.at {
				return // atomic replacement failed: retain the prior durable object
			}
		}
		if len(argv) > 4 && argv[3] == "suite-receipt" {
			payload, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
			receipt = new(wf.RunResult)
			_ = json.Unmarshal(payload, receipt)
			// The world plays the suite script, the measurer: it prints the
			// measurement of this visit as the last line of its stdout.
			if hook := rReceipts.get(r.world); hook != nil {
				*receipt = hook(*receipt)
			} else if visits > 0 {
				m := worldMeasurement(statuses, visits, worldCommand(r))
				line, _ := json.Marshal(m)
				receipt.Stdout += "\n" + suiteMeasurementPrefix + string(line) + "\n"
			}
		}
		if len(argv) > 4 && argv[3] == "sweep-record" {
			*record = sweepRepairRecord{}
			payload, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
			if err := json.Unmarshal(payload, record); err != nil {
				t.Error(err)
			}
		}
	})
	gateOnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if hook := rInvalidReads.get(r.world); hook != nil {
			if raw, ok := hook(d); ok {
				return raw, true
			}
		}
		if d.Adapter == "bd" && d.Op == "list" && len(created) > 0 {
			issues := append([]bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}, created...)
			raw, _ := json.Marshal(issues)
			return raw, true
		}
		b, _ := json.Marshal(d.Args)
		if strings.Contains(string(b), "report-invalid-facts") {
			data, err := os.ReadFile(invalidPath)
			result := shell.Result{Stdout: string(data)}
			if err != nil {
				result.Exit = 1
			}
			raw, _ := json.Marshal(result)
			return raw, true
		}
		if d.Adapter != "shell" {
			return nil, false
		}
		if strings.Contains(string(b), "suite-receipt.json") {
			if receipt == nil {
				raw, _ := json.Marshal(shell.Result{Exit: 1})
				return raw, true
			}
			raw, _ := json.Marshal(receipt)
			result, _ := json.Marshal(shell.Result{Stdout: string(raw)})
			return result, true
		}
		if strings.Contains(string(b), "read-sweep-repair") {
			raw, _ := json.Marshal(record)
			result, _ := json.Marshal(shell.Result{Stdout: string(raw)})
			return result, true
		}
		if !strings.Contains(string(b), "suite-identity") {
			return nil, false
		}
		// The identity observed now is the one the last run measured, unless the
		// test moves it: after the first record, before a diagnosis is filed
		// (rejectDiagnosisProof), or after the report inputs, before the final
		// pair check (rejectFinalProof).
		identity := worldIdentity(min(max(visits, 1), len(statuses)))
		if r.rejectDiagnosisProof && len(record.Measurements) > 0 && record.Pending == "" || r.rejectFinalProof && snapshotted {
			identity.Client.Revision = "moved"
		}
		raw, _ := json.Marshal(identity)
		result, _ := json.Marshal(shell.Result{Stdout: string(raw)})
		return result, true
	})
	return record
}

func worldCommand(r *topRun) string {
	for _, name := range []string{SuiteParam, "sweepCommand", "test-command"} {
		if r.params[name] != "" {
			return r.params[name]
		}
	}
	return ""
}

// worldIdentity is the identity the world reports for the n-th suite visit.
// rawReceipt undoes portableReceipt's root digests for the roots ids name:
// a test that replays a record's receipt as the suite receipt file stands it
// in for the suite command's own, raw result.
func rawReceipt(run wf.RunResult, ids ...SuiteIdentity) *wf.RunResult {
	for _, id := range ids {
		for _, root := range []string{id.Client.Root, id.ArtifactDirectory, id.Engine.Root, id.EngineTarget} {
			if root != "" {
				run.Stdout = strings.ReplaceAll(run.Stdout, portableRoot(root), root)
			}
		}
	}
	return &run
}

func worldIdentity(n int) SuiteIdentity {
	return SuiteIdentity{Available: true, Client: SuiteRepository{Root: "/client", Revision: fmt.Sprintf("commit%d", n), Clean: true}, ArtifactDirectory: "/client/docs/superpowers/runs/demo"}
}

// worldMeasurement is what the suite script prints at its n-th visit with the
// scripted status: pass and fail measure one identity; invalid moved it;
// unavailable could not run.
func worldMeasurement(statuses []string, n int, command string) SuiteMeasurement {
	i := min(max(n-1, 0), len(statuses)-1)
	identity := worldIdentity(i + 1)
	m := SuiteMeasurement{Status: statuses[i], Exit: 1, Command: command, Before: identity, After: identity, DurationMs: 1234, Tip: identity.Client.Revision}
	switch statuses[i] {
	case "pass":
		m.Exit = 0
	case "invalid":
		m.After.Client.Revision = "moved"
	case "unavailable":
		m.Exit = 124
	}
	return m
}

// Removing Code reentry, the I3 filing triple, or collection must break this.
func TestReportSweepReviewedRepair(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	record := repairWorld(t, r, "fail", "pass")
	wftest.Stdout(r.world, "FAIL TestParser; PASS TestOther; literal {not_a_workflow_binding}", "bash", "-c", suiteScript, "suite")
	diagnosis := repairDiagnosis(false)
	duplicate := diagnosis.Groups[0]
	duplicate.Tests = []string{"TestParserAlias"}
	diagnosis.Groups = append(diagnosis.Groups, duplicate, sweepCause{Key: "old", Title: "old", Description: "pre-run", Tests: []string{"TestOld"}, Evidence: []string{"baseline.log"}, InScope: true, Attribution: "pre-run"})
	diagnosis.Tests = append(diagnosis.Tests, sweepTest{ID: "TestParserAlias", Status: "fail", Evidence: "suite.log:3"}, sweepTest{ID: "TestOld", Status: "fail", Evidence: "baseline.log"})
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", diagnosis), codeDrained())
	route := tr.Route()
	issuedDiagnosis := issued(t, tr, "SweepFix")
	if len(issuedDiagnosis) != 1 || !strings.Contains(issuedDiagnosis[0].Prompt, "FAIL TestParser; PASS TestOther; literal {not_a_workflow_binding}") {
		t.Fatal("diagnosis did not receive the recorded suite output")
	}
	if count(route, "ReportSweep") != 2 || count(route, "SweepRepairCode") != 1 || count(route, "SweepRepairCollect") != 1 || !slices.Contains(route, "ReportRender") {
		t.Fatalf("route %v", route)
	}
	// Each measurement is the one the suite printed into its own receipt: tip
	// and duration travel with it.
	if len(record.Receipts) != 2 || record.Measurements[0].Before.Client.Revision != "commit1" || record.Measurements[1].Before.Client.Revision != "commit2" ||
		record.Measurements[0].Tip != "commit1" || record.Measurements[1].Tip != "commit2" || record.Measurements[1].DurationMs != 1234 {
		t.Fatalf("lost measurement history from the receipts: %+v", record)
	}
	for i, receipt := range record.Receipts {
		if got, err := ParseSuiteReceipt(receipt); err != nil || got != record.Measurements[i] {
			t.Fatalf("receipt %d parses to %+v (%v), want the recorded measurement %+v", i, got, err, record.Measurements[i])
		}
	}
	if len(record.Measurements) != 2 || len(record.Invocations) != 1 || record.Pending != "" || record.Measurements[1].Before.Client.Revision != "commit2" {
		t.Fatalf("record %+v", record)
	}
	issues, _ := regressionEffects(r)
	if len(issues) != 1 || issues[0].Parent != "E1" || !issues[0].NoInheritLabels || !slices.Contains(issues[0].Labels, "sp:E1") || !strings.Contains(issues[0].Description, "TestParserAlias") || strings.Contains(issues[0].Description, "TestOld") {
		t.Fatalf("issues %+v", issues)
	}
	reopened := false
	intent := false
	finalRepairFact := ""
	for _, effect := range wftest.Applied(r.world) {
		var argv []string
		raw, _ := json.Marshal(effect.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if len(argv) > 5 && argv[3] == "run-field" && argv[4] == "sweepFix" {
			finalRepairFact = argv[5]
		}
		if effect.Adapter == "bd" && effect.Op == "update_status" {
			reopened = true
		}
		if strings.Contains(argvString(effect), sweepCollectionIntentScript) {
			intent = true
		}
	}
	if !strings.Contains(finalRepairFact, "initial failures=3") || !strings.Contains(finalRepairFact, "beads=F1") {
		t.Fatalf("missing measured initial failures or actual bead IDs: %q", finalRepairFact)
	}
	if !strings.Contains(finalRepairFact, "final suite pass @ commit2") {
		t.Fatalf("stale repair facts: %q", finalRepairFact)
	}
	if !reopened || !intent {
		t.Fatalf("reopened=%v intent=%v", reopened, intent)
	}
	for _, event := range tr.Journal() {
		if event.Kind != wf.JournalChildSpawned {
			continue
		}
		var data wf.ChildSpawnedData
		if json.Unmarshal(event.Data, &data) != nil || data.State != "SweepRepairCode" {
			continue
		}
		var input CodeInput
		_ = json.Unmarshal(data.Input, &input)
		if !input.DeferSweep || input.RootAcceptance != "caller" || input.InvocationID != "sweep-repair-1" || input.WorktreePath != topWT || input.RunTag != "t1" {
			t.Errorf("Code input %+v", input)
		}
	}
}

func TestReportSweepRegressionBound(t *testing.T) {
	t.Parallel()
	for _, last := range []string{"pass", "fail"} {
		t.Run(last, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorld(t, r, "fail", "fail", last)
			regression := repairDiagnosis(true)
			regression.Tests = regression.Tests[:1]
			tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), codeDrained(), wftest.SubmitAt("SweepFix", regression), codeDrained())
			if count(tr.Route(), "ReportSweep") != 3 || count(tr.Route(), "SweepRepairCode") != 2 || count(tr.Route(), "SweepFix") != 2 {
				t.Fatalf("route %v", tr.Route())
			}
			if last == "fail" {
				reportedNotReady(t, tr, r.world, "third red")
			}
			if last == "pass" && !slices.Contains(tr.Route(), "ReportRender") {
				t.Fatalf("third green did not report: %v", tr.Route())
			}
			if len(record.Measurements) != 3 || !slices.Equal(record.Invocations, []string{"sweep-repair-1", "sweep-repair-2"}) {
				t.Fatalf("record %+v", record)
			}
			issues, _ := regressionEffects(r)
			if len(issues) != 2 || !strings.Contains(issues[1].Title, "Repair sweep regressions") || !strings.Contains(issues[1].Description, "TestOther") {
				t.Fatalf("issues %+v", issues)
			}
		})
	}
	t.Run("remaining initial failure grants no repair", func(t *testing.T) {
		r := newTopRun(t)
		repairWorld(t, r, "fail", "fail")
		tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), codeDrained(), wftest.SubmitAt("SweepFix", repairDiagnosis(false)))
		if count(tr.Route(), "SweepRepairCode") != 1 || count(tr.Route(), "ReportSweep") != 2 {
			t.Fatalf("route %v", tr.Route())
		}
		reportedNotReady(t, tr, r.world, "remaining initial failure")
	})
}

func TestScopedReportSweepRegressionGradesEveryOperationInCombinedBead(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "fail", "fail", "pass")
	initial := repairDiagnosis(false)
	initial.Groups[0].Work = "Return the parser error."
	initial.Groups[0].Paths = []string{"parser.go"}
	initial.Tests = append(initial.Tests, sweepTest{ID: "TestTimeout", Status: "pass", Evidence: "initial.log:3"})

	goal := r.params["goal"]
	spec := checkerBaselineSpec(goal)
	baselineIdentity := scopeBaselineFixtureIdentity(goal, spec)
	mockScopeBaseline(t, r.world, "tip1", goal, spec)
	graded := 0
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if isArgvRead(d, topReviewPatchScript) {
				return marshalCheckerExample(shell.Result{Stdout: emptyScopePatch}), true
			}
			if args := scopedGradeRead(d); args != nil {
				graded++
				checkpoint := "before-report-sweep-filing"
				if graded == 1 {
					checkpoint = "pre-code"
				}
				receipt := scopeGateOutput{BaselineIdentity: baselineIdentity, Receipt: ScopeGradeReceipt{
					CandidateID: args[5], Head: "tip1", Checkpoint: checkpoint, Route: "proceed",
				}}
				return marshalCheckerExample(shell.Result{Stdout: "0\n" + string(marshalCheckerExample(receipt))}), true
			}
			if raw, ok := checkerScopeObservation(d); ok {
				return raw, true
			}
			return next(d)
		}
	})
	const (
		flushWork   = "Flush the buffered reply before returning."
		timeoutWork = "Return the timeout error to the caller."
	)
	regression := topSweepFixOut{
		Tests: []sweepTest{
			{ID: "TestOther", Status: "fail", Evidence: "sweep.log:1"},
			{ID: "TestTimeout", Status: "fail", Evidence: "sweep.log:2"},
		},
		Groups: []sweepCause{
			{Key: "flush", Title: "Fix reply flush", Description: "The reply disappears.", Work: flushWork,
				Paths: []string{"reply.go"}, Tests: []string{"TestOther"}, Evidence: []string{"sweep.log:1"}, InScope: true, Attribution: "run"},
			{Key: "timeout", Title: "Fix timeout error", Description: "The caller sees success.", Work: timeoutWork,
				Paths: []string{"timeout.go", "request.go"}, Tests: []string{"TestTimeout"}, Evidence: []string{"sweep.log:2"}, InScope: true, Attribution: "run"},
		},
	}
	stalled := drainedCodeResult()
	stalled.Outcome = CodeStalledOutcome
	def := buildDefinition(fakeDesign(), fakeCode(), fakeRoast(), fakeRedesign(), Finish(), false, true)
	tr := wftest.New(def, wftest.WithOptions(Options{Autonomous: true, SkipCodeRoast: true}),
		wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t)).
		Run(designDone(), wftest.SubmitAt("fakeCodeRun", stalled),
			wftest.SubmitAt("SweepFix", initial), codeDrained(), wftest.SubmitAt("SweepFix", regression))
	var request ScopeGradeInput
	for _, event := range tr.Journal() {
		if event.Kind != wf.JournalChildSpawned {
			continue
		}
		var data wf.ChildSpawnedData
		if err := json.Unmarshal(event.Data, &data); err != nil || data.State != "ScopeGradeSweep" {
			continue
		}
		var input scopeGateInput
		if err := json.Unmarshal(data.Input, &input); err != nil {
			t.Fatal(err)
		}
		request = input.Request
	}
	if len(request.UnresolvedIDs) != 0 || len(request.Next) != 2 {
		t.Fatalf("scope request lost the individual regression operations: next=%+v unresolved=%v, route=%v", request.Next, request.UnresolvedIDs, tr.Route())
	}
	for i, want := range []struct {
		id, behavior, test string
		paths              []string
	}{
		{"sweep:flush", flushWork, "TestOther", []string{"reply.go"}},
		{"sweep:timeout", timeoutWork, "TestTimeout", []string{"timeout.go", "request.go"}},
	} {
		got := request.Next[i]
		if got.ID != want.id || got.Behavior != want.behavior || !slices.Equal(got.Paths, want.paths) || !slices.Equal(got.FindingIDs, []string{want.test}) {
			t.Errorf("scope request operation %d = %+v, want %+v", i, got, want)
		}
	}
	issues, _ := regressionEffects(r)
	if len(issues) != 2 || issues[1].Title != "sweep-sweep-repair-2/regression: Repair sweep regressions" ||
		count(tr.Route(), "SweepRepairCode") != 2 {
		t.Fatalf("expected one executable regression bead and its Code invocation, got %+v, route=%v", issues, tr.Route())
	}
	for _, work := range request.Next {
		if operation := work.Behavior + "\nAllowed paths: " + strings.Join(work.Paths, ", "); !strings.Contains(issues[1].Description, operation) {
			t.Errorf("approved operation %q missing from filed bead %q", operation, issues[1].Description)
		}
	}
}

func TestReportSweepInvalidMeasurement(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"invalid", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			repairWorld(t, r, status)
			tr := sweepRun(t, r, nil)
			if slices.Contains(tr.Route(), "SweepFix") {
				t.Fatalf("invalid measurement repaired: %v", tr.Route())
			}
			reportedNotReady(t, tr, r.world, "invalid measurement")
		})
	}
}

func TestReportSweepInvalidMeasurementPersistenceFailure(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"invalid", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorldWithWriteFailure(t, r, sweepWriteFailure{producer: "sweep-record", at: 1}, status)
			record.InitialFailures = 1
			before, _ := json.Marshal(record)
			tr := sweepRun(t, r, nil)
			assertSweepWriteFailed(t, tr, "SweepMeasurementRead")
			noFailurePassed(t, tr)
			after, _ := json.Marshal(record)
			if string(after) != string(before) {
				t.Errorf("failed invalid-measurement replacement changed durable record: %s -> %s", before, after)
			}
			for _, effect := range wftest.Applied(r.world) {
				if strings.Contains(argvString(effect), "sweep-facts") {
					t.Error("run facts applied after failed invalid-measurement record write")
				}
			}
			if appliedWrites(r.world, "sweepFix") {
				t.Error("claimed invalid-measurement facts after failed record write")
			}
			// The failed write stops SweepMeasurementRead's edge, and its Blocked
			// route consumes the failure: the next transition out of
			// SweepMeasurementRead after the failed result goes to ReportStalled.
			consumed, failed := false, false
		journal:
			for _, event := range tr.Journal() {
				switch event.Kind {
				case wf.JournalEffectResult:
					var result wf.EffectResultData
					if event.State == "SweepMeasurementRead" && json.Unmarshal(event.Data, &result) == nil && !result.OK && result.Outcome == "failed" {
						failed = true
					}
				case wf.JournalTransition:
					var transition wf.TransitionData
					if failed && event.State == "SweepMeasurementRead" && json.Unmarshal(event.Data, &transition) == nil {
						consumed = transition.To == "ReportStalled"
						break journal
					}
				}
			}
			if !consumed {
				t.Error("invalid-measurement persistence failure was not consumed")
			}
			if tr.Terminal() != "StopStalled" || !routeHas(tr, "ReportStalled") || routeHas(tr, "SweepFix") || routeHas(tr, "ReportRender") || routeHas(tr, "SweepRepairCode") {
				t.Errorf("failed invalid-measurement persistence did not stop reporting stalled: %v", tr.Route())
			}
		})
	}
}

func TestReportSweepRepairReplay(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	record := repairWorld(t, r, "fail")
	record.Pending = "sweep-repair-1"
	record.Invocations = []string{"sweep-repair-1"}
	tr := sweepRun(t, r, nil)
	if slices.Contains(tr.Route(), "SweepFix") || slices.Contains(tr.Route(), "SweepRepairCode") {
		t.Fatalf("pending invocation replayed: %v", tr.Route())
	}
	reportedNotReady(t, tr, r.world, "pending invocation")
	if issues, _ := regressionEffects(r); len(issues) != 0 {
		t.Fatalf("refiled across pending collection: %+v", issues)
	}
}

func TestRepairGroupsRequirePositiveRegressionEvidence(t *testing.T) {
	t.Parallel()
	record := sweepRepairRecord{Measurements: []SuiteMeasurement{{}}, Invocations: []string{"sweep-repair-1"}, Diagnoses: []topSweepFixOut{repairDiagnosis(false)}}
	diagnosis := repairDiagnosis(false)
	if got := repairGroups(record, diagnosis); len(got) != 0 {
		t.Fatalf("initial failure is not regression: %+v", got)
	}
	diagnosis = repairDiagnosis(true)
	diagnosis.Tests = diagnosis.Tests[:1]
	if got := repairGroups(record, diagnosis); len(got) != 1 || !slices.Equal(got[0].Tests, []string{"TestOther"}) {
		t.Fatalf("positive regression missing: %+v", got)
	}
	record.Invocations = append(record.Invocations, "sweep-repair-2")
	if got := repairGroups(record, diagnosis); len(got) != 0 {
		t.Fatalf("third repair authorized: %+v", got)
	}
}

func TestSweepFactsPreserveBuckets(t *testing.T) {
	t.Parallel()
	isolate(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "run.md")
	before := "phase: report\ncodeBuckets:\n  closed: T1\n  parked: T2\n  sweep: old green\n  worktreesKept: ours\ncleanup:\n  retained: peer\n"
	if err := os.WriteFile(path, []byte(before), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", sweepFactsScript, "sweep-facts", path, "FAIL unified suite @ commit2")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got, _ := os.ReadFile(path)
	want := "phase: report\ncodeBuckets:\n  sweep: FAIL unified suite @ commit2\n  closed: T1\n  parked: T2\n  worktreesKept: ours\ncleanup:\n  retained: peer\n"
	if string(got) != want {
		t.Fatalf("bucket facts changed:\n%s", got)
	}
}

func TestRepairGroupsRejectConflictingTestIdentity(t *testing.T) {
	t.Parallel()
	record := sweepRepairRecord{Measurements: []SuiteMeasurement{{}}, Invocations: []string{"sweep-repair-1"}, Diagnoses: []topSweepFixOut{repairDiagnosis(false)}}
	record.Diagnoses[0].Tests = append(record.Diagnoses[0].Tests, sweepTest{ID: "TestOther", Status: "fail", Evidence: "same-suite.log:3"})
	diagnosis := repairDiagnosis(true)
	diagnosis.Tests = diagnosis.Tests[:1]
	if groups := repairGroups(record, diagnosis); len(groups) != 0 {
		t.Fatalf("ambiguous initial status authorized regression: %+v", groups)
	}
}

func TestSweepRepairCollectionIntent(t *testing.T) {
	t.Parallel()
	isolate(t)
	dir := t.TempDir()
	run := filepath.Join(dir, "run.md")
	workspace := filepath.Join(dir, "plan")
	helper, err := filepath.Abs("../../skills/super-auto/scripts/collection-records.cjs")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(run, []byte("phase: report\n"), 0644); err != nil {
		t.Fatal(err)
	}
	invoke := func(id string) int {
		cmd := exec.Command("node", "-e", sweepCollectionIntentScript, run, id, workspace, helper)
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode()
		}
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return 0
	}
	if code := invoke("sweep-repair-1"); code != 0 {
		t.Fatalf("intent exit %d", code)
	}
	first, _ := os.ReadFile(run)
	if code := invoke("sweep-repair-1"); code != 0 {
		t.Fatalf("same intent replay exit %d", code)
	}
	second, _ := os.ReadFile(run)
	if string(first) != string(second) {
		t.Fatal("replay duplicated intent")
	}
	if code := invoke("sweep-repair-2"); code != 3 {
		t.Fatalf("pending collection allowed next invocation: %d", code)
	}
	if !strings.Contains(string(second), `"settled":false`) || !strings.Contains(string(second), `"workspace":"`+workspace+`"`) {
		t.Fatalf("intent missing facts: %s", second)
	}
	collect := exec.Command("bash", filepath.Join(filepath.Dir(helper), "report-status"), "--collect", run, "--invocation", "sweep-repair-1", "--workspace", workspace, "--review", "none", "--verdict", "no work landed")
	if out, err := collect.CombinedOutput(); err != nil {
		t.Fatalf("settle intent: %v: %s", err, out)
	}
	if code := invoke("sweep-repair-2"); code != 0 {
		t.Fatalf("settled complete collection blocked next invocation: %d", code)
	}

}

func TestReportSweepRejectsGreenAfterUnavailableReceipt(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "pass")
	suiteExit(r.world, 124)
	tr := sweepRun(t, r, nil)
	if slices.Contains(tr.Route(), "SweepFix") {
		t.Fatalf("timeout repaired: %v", tr.Route())
	}
	reportedNotReady(t, tr, r.world, "timeout after a prior green")
}

func TestReportSweepRejectsStaleProof(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"pass", "fail"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			repairWorld(t, r, status)
			// The receipt measured commit1; the checkout now reads as another tree.
			rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				data, _ := json.Marshal(d.Args)
				if !strings.Contains(string(data), "suite-identity") {
					return nil, false
				}
				identity := worldIdentity(1)
				identity.Client.Revision = "elsewhere"
				raw, _ := json.Marshal(identity)
				b, _ := json.Marshal(shell.Result{Stdout: string(raw)})
				return b, true
			})
			t.Cleanup(func() { rInvalidReads.del(r.world) })
			tr := sweepRun(t, r, nil)
			if slices.Contains(tr.Route(), "SweepFix") {
				t.Fatalf("stale proof allowed repair: %v", tr.Route())
			}
			reportedNotReady(t, tr, r.world, "stale proof")
			invalid := false
			for _, effect := range wftest.Applied(r.world) {
				if strings.Contains(argvString(effect), "sweep-facts") && strings.Contains(argvString(effect), "INVALID measurement") {
					invalid = true
				}
			}
			if !invalid {
				t.Fatal("stale measurement did not replace sweep facts with INVALID")
			}
		})
	}
}

func TestReportSweepResumeRevalidatesFinalGreen(t *testing.T) {
	t.Parallel()
	first := newTopRun(t)
	saved := repairWorld(t, first, "pass")
	initial := sweepRun(t, first, nil)
	if !slices.Contains(initial.Route(), "ReportRender") {
		t.Fatalf("initial route %v", initial.Route())
	}
	resumed := newTopRun(t)
	// A successor's code entry empties the carried record on its edge into Code.
	// This test fails that reset, so the record survives and the sweep can only
	// re-read its final green, revalidated against the identity observed now.
	record := repairWorldWithWriteFailure(t, resumed, sweepWriteFailure{producer: "sweep-record", at: 1, receipt: rawReceipt(saved.Receipts[0], worldIdentity(1))}, "pass")
	*record = *saved
	wftest.Set(resumed.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
	wftest.Set(resumed.world, demoLineRead(resumed, "phase"), shell.Result{Stdout: "report\n"})
	wftest.Set(resumed.world, demoLineRead(resumed, "epic"), shell.Result{Stdout: "E1\n"})
	wftest.Set(resumed.world, demoLineRead(resumed, "roastCodeExit"), shell.Result{Stdout: "converged\n"})
	resumed.params["epic"] = "E1"
	resumed.params["invocationId"] = "code-1"
	tr := resumed.run(t, Options{Autonomous: true, SkipCodeRoast: true}, codeDrained())
	if count(tr.Route(), "ReportSweep") != 0 || !slices.Contains(tr.Route(), "SweepMeasurementRead") || !slices.Contains(tr.Route(), "ReportRender") || len(record.Measurements) != 1 {
		t.Fatalf("final green not re-read from the receipt on resume: %v record %+v", tr.Route(), record)
	}
}

func TestReportSweepResumeRejectsUnacceptedGreen(t *testing.T) {
	t.Parallel()
	first := newTopRun(t)
	saved := repairWorld(t, first, "pass")
	sweepRun(t, first, nil)
	resumed := newTopRun(t)
	// The successor's reset of the record fails, so the carried record is read.
	record := repairWorldWithWriteFailure(t, resumed, sweepWriteFailure{producer: "sweep-record", at: 1}, "pass")
	*record = sweepRepairRecord{Measurements: saved.Measurements}
	suiteExit(resumed.world, 1) // The previous measurement never supplied this failed receipt.
	wftest.Set(resumed.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
	wftest.Set(resumed.world, demoLineRead(resumed, "phase"), shell.Result{Stdout: "report\n"})
	wftest.Set(resumed.world, demoLineRead(resumed, "epic"), shell.Result{Stdout: "E1\n"})
	wftest.Set(resumed.world, demoLineRead(resumed, "roastCodeExit"), shell.Result{Stdout: "converged\n"})
	resumed.params["epic"] = "E1"
	resumed.params["invocationId"] = "code-1"
	tr := resumed.run(t, Options{Autonomous: true, SkipCodeRoast: true}, codeDrained())
	if count(tr.Route(), "ReportSweep") != 1 {
		t.Fatalf("unaccepted green: route %v", tr.Route())
	}
	reportedNotReady(t, tr, resumed.world, "unaccepted green on resume")
}

// A successor entering at finish carries its predecessor's sweep record, whose
// final green names the predecessor's records directory. The suite identity
// includes that directory, so the carried receipt is never usable in the
// successor: kept, it stalls the report on a green tree. The code entry's
// edge empties the record, so the successor's report measures again and is accepted.
func TestSuccessorRemeasuresInItsOwnRecordsDir(t *testing.T) {
	t.Parallel()
	first := newTopRun(t)
	saved := repairWorld(t, first, "pass")
	if !slices.Contains(sweepRun(t, first, nil).Route(), "ReportRender") {
		t.Fatal("predecessor did not reach its report")
	}
	ownDir := worldIdentity(1).ArtifactDirectory
	predDir := strings.TrimSuffix(ownDir, "/demo") + "/pred"
	pred := *saved
	pred.Receipts = []wf.RunResult{saved.Receipts[0]}
	// The record holds portable roots: the predecessor's records dir is its
	// digest.
	pred.Receipts[0].Stdout = strings.ReplaceAll(pred.Receipts[0].Stdout, portableRoot(ownDir), portableRoot(predDir))
	m := saved.Measurements[0]
	m.Before.ArtifactDirectory, m.After.ArtifactDirectory = portableRoot(predDir), portableRoot(predDir)
	pred.Measurements = []SuiteMeasurement{m}
	if got, err := ParseSuiteReceipt(pred.Receipts[0]); err != nil || got != m {
		t.Fatalf("predecessor receipt %+v (%v), want %+v", got, err, m)
	}
	var lastWorld *wftest.World
	successor := func(failure sweepWriteFailure) (*wftest.Trace, *sweepRepairRecord) {
		r := newTopRun(t)
		lastWorld = r.world
		predIdentity := worldIdentity(1)
		predIdentity.ArtifactDirectory = predDir
		receipt := *rawReceipt(pred.Receipts[0], predIdentity)
		failure.receipt = &receipt
		record := repairWorldWithWriteFailure(t, r, failure, "pass")
		*record = pred
		wftest.Set(r.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
		wftest.Set(r.world, demoLineRead(r, "phase"), shell.Result{Stdout: "done\n"})
		wftest.Set(r.world, demoLineRead(r, "epic"), shell.Result{Stdout: "E1\n"})
		wftest.Set(r.world, demoLineRead(r, "roastCodeExit"), shell.Result{Stdout: "converged\n"})
		r.params["epic"] = "E1"
		r.params["invocationId"] = "code-1"
		return r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, codeDrained()), record
	}
	// The carried record (its reset failed): the receipt is unusable and the
	// report stalls without measuring.
	tr, _ := successor(sweepWriteFailure{producer: "sweep-record", at: 1})
	if count(tr.Route(), "ReportSweep") != 0 || !slices.Contains(tr.Route(), "SweepMeasurementRead") {
		t.Fatalf("carried predecessor receipt not read, or measured: %v", tr.Route())
	}
	reportedNotReady(t, tr, lastWorld, "carried predecessor receipt")
	// The emptied record: the successor measures once in its own records dir
	// and its report is accepted.
	tr, record := successor(sweepWriteFailure{})
	route := tr.Route()
	if i := slices.Index(route, "ResumeDiscovery"); i < 0 || i+1 >= len(route) || route[i+1] != "Code" || count(route, "ReportSweep") != 1 || !slices.Contains(route, "ReportRender") || !slices.Contains(route, "Report") {
		t.Fatalf("successor did not re-measure and report: %v", route)
	}
	if len(record.Measurements) != 1 || record.Measurements[0].Before.ArtifactDirectory != portableRoot(ownDir) || !record.FinalGreen {
		t.Fatalf("successor record %+v, want one green measurement in %s", record, ownDir)
	}
}

// A successor that finds no worktree takes the fresh path (ResumeDiscovery
// none), but its records still carry the predecessor's sweep record, whose
// final green names the predecessor's records directory. Kept, it stalls the
// fresh run's report on a green tree. The fresh path removes the carried
// record on its edge into Flags, so the report measures again and is accepted.
func TestSuccessorFreshRemeasuresInItsOwnRecordsDir(t *testing.T) {
	t.Parallel()
	needBash(t)
	// The removal script: a carried record is removed, and with none (a fresh
	// run with no predecessor) it does nothing and succeeds.
	dir := t.TempDir()
	file := filepath.Join(dir, "sweep-repair.json")
	if err := os.WriteFile(file, []byte(`{"finalGreen":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if out, err := exec.Command("bash", "-c", sweepRecordResetScript, "sweep-reset", dir).CombinedOutput(); err != nil {
			t.Fatalf("reset script: %v\n%s", err, out)
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatalf("carried record not removed: %v", err)
		}
	}

	first := newTopRun(t)
	saved := repairWorld(t, first, "pass")
	if !slices.Contains(sweepRun(t, first, nil).Route(), "ReportRender") {
		t.Fatal("predecessor did not reach its report")
	}
	ownDir := worldIdentity(1).ArtifactDirectory
	predDir := strings.TrimSuffix(ownDir, "/demo") + "/pred"
	pred := *saved
	pred.Receipts = []wf.RunResult{saved.Receipts[0]}
	// The record holds portable roots: the predecessor's records dir is its
	// digest.
	pred.Receipts[0].Stdout = strings.ReplaceAll(pred.Receipts[0].Stdout, portableRoot(ownDir), portableRoot(predDir))
	m := saved.Measurements[0]
	m.Before.ArtifactDirectory, m.After.ArtifactDirectory = portableRoot(predDir), portableRoot(predDir)
	pred.Measurements = []SuiteMeasurement{m}
	if got, err := ParseSuiteReceipt(pred.Receipts[0]); err != nil || got != m {
		t.Fatalf("predecessor receipt %+v (%v), want %+v", got, err, m)
	}
	// No worktree is listed (newTopRun's world): ResumeDiscovery finds none.
	var lastWorld *wftest.World
	successor := func(resetFails bool) (*wftest.Trace, *sweepRepairRecord) {
		r := newTopRun(t)
		lastWorld = r.world
		predIdentity := worldIdentity(1)
		predIdentity.ArtifactDirectory = predDir
		receipt := *rawReceipt(pred.Receipts[0], predIdentity)
		record := repairWorldWithWriteFailure(t, r, sweepWriteFailure{receipt: &receipt}, "pass")
		*record = pred
		if resetFails {
			wftest.ExitOnce(r.world, 1, "bash", "-c", sweepRecordResetScript, "sweep-reset")
		} else {
			// The world plays the removal: the carried record is gone, which
			// reads as the empty record.
			rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
				if strings.Contains(argvString(e), "sweep-reset") {
					*record = sweepRepairRecord{}
				}
			})
			t.Cleanup(func() { rInvalidFiles.del(r.world) })
		}
		return sweepRun(t, r, nil), record
	}
	// The carried record (its removal failed): the receipt is unusable and the
	// report stalls without measuring.
	tr, _ := successor(true)
	if count(tr.Route(), "ReportSweep") != 0 || !slices.Contains(tr.Route(), "SweepMeasurementRead") {
		t.Fatalf("carried predecessor receipt not read, or measured: %v", tr.Route())
	}
	reportedNotReady(t, tr, lastWorld, "carried predecessor receipt")
	// The removed record: the fresh run measures once in its own records dir
	// and its report is accepted.
	tr, record := successor(false)
	route := tr.Route()
	if count(route, "ReportSweep") != 1 || !slices.Contains(route, "ReportRender") || !slices.Contains(route, "Report") {
		t.Fatalf("fresh successor did not re-measure and report: %v", route)
	}
	assertRouteOrderIn(t, route, "", "ResumeDiscovery", "Flags", "Design", "ReportSweep")
	if len(record.Measurements) != 1 || record.Measurements[0].Before.ArtifactDirectory != portableRoot(ownDir) || !record.FinalGreen {
		t.Fatalf("fresh successor record %+v, want one green measurement in %s", record, ownDir)
	}
}

func TestReportSweepRevalidatesBeforeReport(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "pass")
	r.rejectFinalProof = true
	tr := sweepRun(t, r, nil)
	if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "Report") || slices.Contains(tr.Route(), "Finish") {
		t.Fatalf("stale post-draft pair became successful report: %v", tr.Route())
	}
}

func TestReportSweepRevalidatesBeforeRepair(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "fail")
	r.rejectDiagnosisProof = true
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)))
	if count(tr.Route(), "SweepDiagnosis") != 1 || slices.Contains(tr.Route(), "SweepRepairCode") {
		t.Fatalf("stale diagnosis launched Code: %v", tr.Route())
	}
	reportedNotReady(t, tr, r.world, "stale diagnosis")
	if issues, _ := regressionEffects(r); len(issues) != 0 {
		t.Fatalf("stale diagnosis filed speculative work: %+v", issues)
	}
}

func TestReportSweepRepairCollectionFailure(t *testing.T) {
	t.Parallel()
	for _, code := range []int{3, 4} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorld(t, r, "fail")
			prefix := []string{"bash", r.skills + "/super-auto/scripts/report-status", "--collect"}
			wftest.Exit(r.world, code, prefix...)
			wftest.ExitOnce(r.world, 0, prefix...)
			tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), codeDrained())
			if tr.Terminal() != "StopStalled" || count(tr.Route(), "ReportSweep") != 1 || count(tr.Route(), "SweepRepairCode") != 1 || record.Pending != "sweep-repair-1" || len(record.Invocations) != 0 {
				t.Fatalf("unsettled collection authorized more work: %v record %+v", tr.Route(), record)
			}
		})
	}
}

func TestSweepReceiptTransport(t *testing.T) {
	t.Parallel()
	isolate(t)
	path := filepath.Join(t.TempDir(), "receipt.json")
	literal := `{"Exit":1,"Stdout":"FAIL literal {not_a_workflow_binding}","Stderr":"diagnostic"}`
	cmd := exec.Command("bash", "-c", suiteReceiptScript, "suite-receipt", path)
	cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte(literal)))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("receipt transport: %v: %s", err, out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != literal {
		t.Fatalf("receipt data changed: %s", raw)
	}
}

// Missing invalidation facts must block at their producing edge, even when
// the shell reports success. Reads come from actual writer output, never argv.
func TestReportPairInvalidFactsChecked(t *testing.T) {
	t.Parallel()
	for _, damage := range []string{"", "sweep-effect", "fix-effect", "missing-sweep", "missing-fix", "stale-sweep", "stale-fix", "unreadable"} {
		t.Run(damage, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorld(t, r, "pass")
			r.rejectFinalProof = true
			dir := t.TempDir()
			path := filepath.Join(dir, rec(RunMDPath))
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("phase: report\ncodeBuckets:\n  sweep: old green\n"), 0600); err != nil {
				t.Fatal(err)
			}
			// repairWorld owns the suite/repair boundary; its optional narrow file
			// boundary models only post-draft invalidation writes and reads.
			rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
				var argv []string
				raw, _ := json.Marshal(e.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				if len(argv) < 4 {
					return
				}
				if !(argv[3] == "sweep-facts" && len(argv) > 5 && argv[5] == "INVALID measurement") && !(argv[3] == "run-field" && len(argv) > 5 && argv[4] == "sweepFix" && argv[5] == "INVALID post-draft product pair; report blocked") {
					return
				}
				argv = inDir(dir, argv)
				cmd := exec.Command(argv[0], argv[1:]...)
				cmd.Dir = dir
				if b, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("invalidation writer: %v %s", err, b)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				text := string(data)
				if damage == "missing-sweep" {
					text = strings.ReplaceAll(text, "  sweep: INVALID measurement\n", "")
				}
				if damage == "stale-sweep" {
					text = strings.ReplaceAll(text, "INVALID measurement", "old green")
				}
				if damage == "missing-fix" {
					text = strings.ReplaceAll(text, "sweepFix: INVALID post-draft product pair; report blocked\n", "")
				}
				if damage == "stale-fix" {
					text = strings.ReplaceAll(text, "sweepFix: INVALID post-draft product pair; report blocked", "sweepFix: old repair")
				}
				if err := os.WriteFile(path, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			})
			rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				var argv []string
				raw, _ := json.Marshal(d.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				// The run record's reader (runRecordRead): this run.md has no
				// record, so it reads as the legacy text.
				if len(argv) != 5 || argv[0] != "node" || argv[2] != "read" {
					return nil, false
				}
				result := shell.Result{}
				if damage == "unreadable" {
					result.Exit = 1
				} else {
					data, err := os.ReadFile(path)
					if err != nil {
						result.Exit = 1
					} else {
						state, _ := json.Marshal(map[string]any{"marker": false, "legacy": string(data)})
						result.Stdout = string(state)
					}
				}
				raw, _ = json.Marshal(result)
				return raw, true
			})
			t.Cleanup(func() { rInvalidFiles.del(r.world); rInvalidReads.del(r.world) })
			if damage == "sweep-effect" {
				wftest.Exit(r.world, 1, "bash", "-c", sweepFactsScript, "sweep-facts", rec(RunMDPath), "INVALID measurement")
			}
			if damage == "fix-effect" {
				wftest.Exit(r.world, 1, "bash", "-c", runFieldScript, "run-field", "sweepFix", "INVALID post-draft product pair; report blocked")
			}
			tr := sweepRun(t, r, nil)
			route := tr.Route()
			if !slices.Contains(route, "ReportMeasurementGate") {
				t.Fatalf("post-draft producer missing: %v", route)
			}
			if !slices.Contains(route, "ReportPairInvalidChecked") {
				t.Errorf("invalidation edge not verified: %v", route)
			}
			if damage == "" {
				if tr.Terminal() != "StopStalled" || !slices.Contains(route, "ReportStalled") {
					t.Errorf("verified invalidation must stall: %v", route)
				}
			} else if slices.Contains(route, "ReportStalled") {
				t.Errorf("unverified facts reached status command: %v", route)
			}
			if damage != "" && len(records(tr, wf.JournalRefused)) == 0 {
				t.Errorf("verification failure not observable: %v", route)
			}
			if damage == "sweep-effect" {
				for _, effect := range wftest.Applied(r.world) {
					if strings.Contains(argvString(effect), "run-field") && strings.Contains(argvString(effect), "INVALID post-draft product pair; report blocked") {
						t.Error("second invalidation write was not skipped")
					}
				}
			}

			for _, unsafe := range []string{"Report", "Finish", "SweepRepairCode", "RootAcceptance"} {
				if slices.Contains(route, unsafe) {
					t.Errorf("invalid pair reached %s: %v", unsafe, route)
				}
			}
			if count(route, "ReportSweep") != 1 {
				t.Errorf("invalid pair remeasured: %v", route)
			}
			if len(record.Measurements) != 1 || record.Measurements[0].Status != "pass" || record.Measurements[0].Before.Client.Revision != "commit1" {
				t.Errorf("original measurement replaced: %+v", record)
			}
		})
	}
}

// rReceipts lets a test replace the scripted suite result with the real one;
// rInvalidFiles and rInvalidReads hook a world's applies and reads. Parallel
// tests share them, each under its own world, so access is locked.
var (
	rReceipts     = worldHooks[func(wf.RunResult) wf.RunResult]{}
	rInvalidFiles = worldHooks[func(wf.ExternalEffect)]{}
	rInvalidReads = worldHooks[func(wf.ObservationDesc) (json.RawMessage, bool)]{}
)

// worldHooks is a per-world hook table safe for parallel tests.
type worldHooks[F any] struct {
	mu sync.Mutex
	m  map[*wftest.World]F
}

func (h *worldHooks[F]) get(w *wftest.World) F {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.m[w]
}

func (h *worldHooks[F]) set(w *wftest.World, f F) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.m == nil {
		h.m = map[*wftest.World]F{}
	}
	h.m[w] = f
}

func (h *worldHooks[F]) del(w *wftest.World) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.m, w)
}

// Executes the producer's real shell effect: an oversized argv payload must
// fail here, while dropped streams, changed identity or replay corruption must
// fail the durable-byte comparison.
func TestSweepReceiptVerboseEffects(t *testing.T) {
	t.Parallel()
	isolate(t)
	receipt := wf.RunResult{Exit: 1, Stdout: strings.Repeat("o", 65536), Stderr: strings.Repeat("e", 65536)}
	record := sweepRepairRecord{Receipts: []wf.RunResult{receipt}, Measurements: []SuiteMeasurement{{Status: "fail", Command: "bash scripts/test-suite"}}, Invocations: []string{"sweep-repair-1"}}
	two := sweepRepairRecord{Receipts: []wf.RunResult{{Stdout: receipt.Stdout}, {Stdout: receipt.Stdout}}}
	for _, tc := range []struct {
		name, file string
		effect     wf.Effect
		payload    any
	}{
		{"suite", "suite-receipt.json", persistSuiteReceipt(receipt), receipt},
		{"record", "sweep-repair.json", persistSweepRepair(record), record},
		{"two-receipts", "sweep-repair.json", persistSweepRepair(two), two},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			runDir := filepath.Join(dir, "run")
			if err := os.MkdirAll(runDir, 0755); err != nil {
				t.Fatal(err)
			}
			// Bind authoring templates through the engine before exercising the
			// shell runtime directly, just as production effect dispatch does.
			d := wf.New("receipt-effect")
			d.Param("records")
			d.Param("workdir")
			type prepare struct{}
			type done struct{}
			start := wf.NewCompute[prepare, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
			end := wf.NewTerminal[done](d, wf.Success)
			edge := start.To(end, "persist").With(tc.effect)
			start.Route(func(bool, wf.Ctx) wf.Edge[prepare] { return edge }, edge)
			world := wftest.NewWorld()
			wftest.New(d, wftest.WithWorld(world), wftest.WithWorkspace(dir), wftest.WithParams(map[string]string{"records": runDir, "workdir": dir}), wftest.WithTB(t)).Run(wftest.Resume())
			applied := wftest.Applied(world)
			if len(applied) != 1 {
				t.Fatalf("receipt effect was not dispatched: %v", applied)
			}
			effect := applied[0]
			runtime := shell.Runtime(shell.Config{})
			want, _ := json.Marshal(tc.payload)
			key := effect.KeyID()
			for replay := 0; replay < 2; replay++ {
				status, err := runtime.Check(dir, effect)
				if err != nil || status != wf.EffectNotDone || key == "" || effect.KeyID() != key {
					t.Fatalf("keyed replay: %v %v key=%q", status, err, key)
				}
				raw, err := runtime.Apply(dir, effect)
				if err != nil {
					t.Fatalf("persist replay %d: %v", replay, err)
				}
				var result wf.RunResult
				if err := json.Unmarshal(raw, &result); err != nil || result.Exit != 0 {
					t.Fatalf("persist result: %s %v", raw, err)
				}
				got, err := os.ReadFile(filepath.Join(runDir, tc.file))
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != string(want) {
					t.Fatalf("durable payload changed: got %d bytes, want %d", len(got), len(want))
				}
			}
			// An unavailable artifact directory must remain an observable failure.
			path := filepath.Join(runDir, tc.file)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(runDir); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(runDir, []byte("blocked"), 0600); err != nil {
				t.Fatal(err)
			}
			raw, err := runtime.Apply(dir, effect)
			if err != nil {
				t.Fatal(err)
			}
			var result wf.RunResult
			if err := json.Unmarshal(raw, &result); err != nil || result.Exit == 0 {
				t.Fatalf("write failure hidden: %s %v", raw, err)
			}
		})
	}
}

// Removing the producer outcome checks must allow these failed writes to
// reach validation, drafting, diagnosis or reprepare and fail this regression.
func TestReportSweepPersistenceFailure(t *testing.T) {
	t.Parallel()
	for _, producer := range []string{"suite-receipt", "sweep-record"} {
		for _, status := range []string{"pass", "fail"} {
			for _, prior := range []string{"missing", "stale matching exit"} {
				t.Run(producer+"/"+status+"/"+prior, func(t *testing.T) {
					r := newTopRun(t)
					failure := sweepWriteFailure{producer: producer, at: 1}
					if prior != "missing" {
						exit := 0
						if status == "fail" {
							exit = 1
						}
						failure.receipt = &wf.RunResult{Exit: exit, Stdout: "old receipt"}
					}
					record := repairWorldWithWriteFailure(t, r, failure, status)
					before, _ := json.Marshal(record)
					tr := sweepRun(t, r, nil)
					for _, unsafe := range []string{"SweepFix", "ReportRender", "SweepRepairCode"} {
						if routeHas(tr, unsafe) {
							t.Errorf("failed %s reached %s: %v", producer, unsafe, tr.Route())
						}
					}
					if producer == "suite-receipt" && routeHas(tr, "SweepMeasurementRead") {
						t.Errorf("failed receipt reached validation: %v", tr.Route())
					}
					if tr.Terminal() != "StopStalled" || !routeHas(tr, "ReportStalled") {
						t.Errorf("failed persistence did not stop stalled: %v", tr.Route())
					}
					state := "ReportSweep"
					if producer == "sweep-record" {
						state = "SweepMeasurementRead"
						after, _ := json.Marshal(record)
						if string(after) != string(before) {
							t.Errorf("failed record replacement changed durable record: %s -> %s", before, after)
						}
						for _, e := range wftest.Applied(r.world) {
							if strings.Contains(argvString(e), "sweep-facts") {
								t.Error("run facts applied after failed record write")
							}
						}
					} else {
						raw, err := r.world.Read("", wf.ObservationDesc{Adapter: "shell", Args: map[string]any{"argv": []string{"cat", "suite-receipt.json"}}})
						var result shell.Result
						if err != nil || json.Unmarshal(raw, &result) != nil {
							t.Fatalf("durable receipt read: %s %v", raw, err)
						}
						if prior == "missing" && (result.Exit != 1 || result.Stdout != "") {
							t.Errorf("failed fresh write published receipt: %+v", result)
						}
						if prior != "missing" && !strings.Contains(result.Stdout, "old receipt") {
							t.Errorf("failed replacement lost prior receipt: %+v", result)
						}
					}
					assertSweepWriteFailed(t, tr, state)
					noFailurePassed(t, tr)
				})
			}
		}
	}
}

func assertSweepWriteFailed(t *testing.T, tr *wftest.Trace, state string) {
	t.Helper()
	for _, event := range records(tr, wf.JournalEffectResult) {
		var result wf.EffectResultData
		if event.State == state && json.Unmarshal(event.Data, &result) == nil && !result.OK && result.Outcome == "failed" {
			return
		}
	}
	t.Errorf("no actual failed producer result in %s", state)
}

func TestReportSweepSettlementPersistenceFailure(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name, state string
		at          int
		diagnosis   topSweepFixOut
	}{
		{"diagnosis retained", "SweepDiagnosis", 2, topSweepFixOut{}},
		{"settlement before reprepare", "SweepRepairSettled", 4, repairDiagnosis(false)},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorldWithWriteFailure(t, r, sweepWriteFailure{producer: "sweep-record", at: scenario.at}, "fail", "pass")
			writes := 0
			var before []byte
			rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
				if strings.Contains(argvString(e), "sweep-record") {
					writes++
					if writes == scenario.at {
						before, _ = json.Marshal(record)
					}
				}
			})
			t.Cleanup(func() { rInvalidFiles.del(r.world) })
			steps := []wftest.Step{wftest.SubmitAt("SweepFix", scenario.diagnosis)}
			if scenario.at == 4 {
				steps = append(steps, codeDrained())
			}
			tr := sweepRun(t, r, nil, steps...)
			assertSweepWriteFailed(t, tr, scenario.state)
			noFailurePassed(t, tr)
			after, _ := json.Marshal(record)
			if before == nil || string(before) != string(after) {
				t.Errorf("failed replacement changed durable repair state: %s -> %s", before, after)
			}
			if tr.Terminal() != "StopStalled" || routeHas(tr, "ReportRender") || count(tr.Route(), "SweepPrepare") != 1 || count(tr.Route(), "ReportSweep") != 1 {
				t.Errorf("failed persistence continued instead of stalled: %v", tr.Route())
			}
			if scenario.at == 4 && (record.Pending != "sweep-repair-1" || len(record.Invocations) != 0) {
				t.Errorf("failed settlement changed replay bounds: %+v", record)
			}
			if scenario.at == 2 {
				if routeHas(tr, "SweepRepairCode") || len(record.Diagnoses) != 0 {
					t.Errorf("unretained diagnosis enabled repair or was published: %+v %v", record, tr.Route())
				}
				for _, e := range wftest.Applied(r.world) {
					if strings.Contains(argvString(e), "diagnosis retained in sweep-repair.json") {
						t.Error("claimed diagnosis retained after failed write")
					}
				}
			}
		})
	}
}

func TestSweepFactsFailureStopsContinuation(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"pass", "fail"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorld(t, r, status)
			wftest.Exit(r.world, 1, "bash", "-c", sweepFactsScript, "sweep-facts")
			tr := sweepRun(t, r, nil)
			assertSweepWriteFailed(t, tr, "SweepMeasurementRead")
			noFailurePassed(t, tr)
			if tr.Terminal() != "StopStalled" || routeHas(tr, "SweepFix") || routeHas(tr, "ReportRender") || routeHas(tr, "SweepRepairCode") {
				t.Errorf("failed run facts enabled continuation: %v", tr.Route())
			}
			if len(record.Measurements) != 1 || record.Measurements[0].Status != status {
				t.Errorf("actual persisted measurement lost after later fact failure: %+v", record)
			}
			if appliedWrites(r.world, "sweepFix") {
				t.Error("run-field effect applied after failed sweep facts")
			}
		})
	}
}

// Keep unrelated tracker/agent boundaries in topRun, but execute the suite and
// identity boundaries against actual linked Git inputs: the receipt carries the
// real suite output, and every identity observation is a real capture.
func TestPhaseOneFinalPairAcceptance(t *testing.T) {
	t.Parallel()
	for _, checkpoint := range []string{"resume", "post-draft"} {
		for _, mutation := range []string{"unchanged", "engine-commit", "retarget", "client-dirty", "engine-dirty", "client-commit", "product-remeasure"} {
			t.Run(checkpoint+"/"+mutation, func(t *testing.T) {
				client, engine := linkedSuiteRepo(t)
				// The run records root is outside the checkout; the harness binds
				// {records} to /records, which the real commands see as this directory.
				recordsDir := t.TempDir()
				runFile := filepath.Join(recordsDir, RunMDPath)
				if err := os.MkdirAll(filepath.Dir(runFile), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(runFile, []byte("phase: report\ncodeBuckets:\n  sweep: old green\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				command := "printf 'run\\n' >> '" + client.log + "'; true"
				var worlds []*wftest.World
				var lastSuite wf.RunResult
				var lastIdentity string
				suiteRuns, snapshotted, mutated := 0, false, false
				mutate := func() {
					mutated = true
					switch mutation {
					case "engine-commit":
						engine.commit("other.go", "package other\n")
					case "client-dirty":
						client.write("a.go", "package dirty\n")
					case "engine-dirty":
						engine.write("a.go", "package dirty\n")
					case "client-commit":
						client.commit("docs/generated/review-context.md", "generated\n")
					case "product-remeasure":
						client.commit("other.go", "package other\n")
					case "retarget":
						other := filepath.Join(t.TempDir(), "equal revision engine")
						engine.git("clone", "-q", engine.dir, other)
						if err := os.Remove(filepath.Join(client.dir, "go/.engine")); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(other, filepath.Join(client.dir, "go/.engine")); err != nil {
							t.Fatal(err)
						}
					}
				}
				attach := func(r *topRun) {
					worlds = append(worlds, r.world)
					r.params[SuiteParam] = command
					repairWorld(t, r, "pass")
					// Only structural argv and working directories change at this external
					// boundary; scripts are the production ones.
					execute := func(argv []string) shell.Result {
						t.Helper()
						argv = slices.Clone(argv)
						for i := range argv {
							if p, ok := typedAssetPath(argv[i]); ok {
								argv[i] = p
								continue
							}
							if argv[i] == "/records" || strings.HasPrefix(argv[i], "/records/") {
								argv[i] = recordsDir + strings.TrimPrefix(argv[i], "/records")
							}
						}
						cmd := exec.Command(argv[0], argv[1:]...)
						cmd.Dir = client.dir
						var stdout, stderr strings.Builder
						cmd.Stdout = &stdout
						cmd.Stderr = &stderr
						result := shell.Result{}
						if err := cmd.Run(); err != nil {
							if e, ok := err.(*exec.ExitError); ok {
								result.Exit = e.ExitCode()
							} else {
								t.Fatal(err)
							}
						}
						result.Stdout = stdout.String()
						result.Stderr = stderr.String()
						if result.Exit != 0 && result.Exit != suiteExitSkipped {
							t.Fatalf("external boundary %v: %+v", argv, result)
						}
						return result
					}
					rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
						var argv []string
						b, _ := json.Marshal(e.Args["argv"])
						_ = json.Unmarshal(b, &argv)
						if len(argv) > 3 && argv[3] == "suite" {
							lastSuite = execute(argv)
							if lastSuite.Exit != suiteExitSkipped {
								suiteRuns++
							}
						}
						if e.Adapter == "wf" && e.Op == "status_snapshot" { // the engine's own effect (F4)
							snapshotted = true
						}
						if len(argv) > 5 && (argv[3] == "sweep-facts" && strings.HasPrefix(argv[5], "INVALID measurement") || argv[3] == "run-field" && argv[4] == "sweepFix" && strings.HasPrefix(argv[5], "INVALID post-draft")) || len(argv) > 3 && argv[3] == "sweep-dirty-facts" {
							execute(argv)
						}
					})
					// The receipt effect is the world's: the real file is what a later
					// suite step's skip reads.
					rReceipts.set(r.world, func(wf.RunResult) wf.RunResult {
						b, _ := json.Marshal(lastSuite)
						if err := os.WriteFile(filepath.Join(recordsDir, "suite-receipt.json"), b, 0o644); err != nil {
							t.Fatal(err)
						}
						return lastSuite
					})
					rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
						var argv []string
						b, _ := json.Marshal(d.Args["argv"])
						_ = json.Unmarshal(b, &argv)
						if d.Adapter != "shell" {
							return nil, false
						}
						var result shell.Result
						switch {
						case len(argv) > 3 && argv[3] == "suite-identity":
							if checkpoint == "post-draft" && snapshotted && !mutated {
								mutate()
							}
							result = execute(argv)
							lastIdentity = result.Stdout
						case len(argv) > 3 && argv[3] == "report-invalid-facts":
							result = execute(argv)
						default:
							return nil, false
						}
						raw, _ := json.Marshal(result)
						return raw, true
					})
					t.Cleanup(func() { rInvalidFiles.del(r.world); rInvalidReads.del(r.world); rReceipts.del(r.world) })
				}
				first := newTopRun(t)
				attach(first)
				var saved *wftest.Trace
				if checkpoint == "post-draft" {
					saved = sweepRun(t, first, nil)
				} else {
					saved = sweepRun(t, first, nil)
				}
				original, err := ParseSuiteReceipt(lastSuite)
				if err != nil || original.Status != "pass" || original.Exit != 0 || original.Tip != client.git("rev-parse", "HEAD") && mutation != "client-commit" && mutation != "product-remeasure" && checkpoint != "post-draft" {
					t.Fatalf("the suite did not print its green measurement: %+v %v\n%s", original, err, lastSuite.Stdout)
				}
				if !slices.Contains(saved.Route(), "ReportRender") && checkpoint == "resume" {
					t.Fatalf("initial measured green missing: %v", saved.Route())
				}
				// Retain the actual production repair record and receipt across top-level
				// resume, as the existing report fixture does.
				var record sweepRepairRecord
				for _, e := range wftest.Applied(first.world) {
					var argv []string
					b, _ := json.Marshal(e.Args["argv"])
					_ = json.Unmarshal(b, &argv)
					if len(argv) > 3 && argv[3] == "sweep-record" {
						payload, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
						if err := json.Unmarshal(payload, &record); err != nil {
							t.Fatal(err)
						}
					}
				}
				// The receipt file the suite wrote: raw, unlike the record's copy.
				firstReceipt := wf.RunResult(lastSuite)
				var tr *wftest.Trace
				if checkpoint == "resume" {
					mutate()
					resumed := newTopRun(t)
					attach(resumed)
					// Install persisted facts, then restore the real boundary hooks (the
					// repairWorld callback consults these hooks before scripted fallbacks).
					// The successor's reset of the record fails (SuccessorFinishReset), so
					// the carried final green is what the sweep revalidates.
					copyRecord := repairWorldWithWriteFailure(t, resumed, sweepWriteFailure{producer: "sweep-record", at: 1, receipt: &firstReceipt}, "pass")
					*copyRecord = record
					wftest.Set(resumed.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
					wftest.Set(resumed.world, demoLineRead(resumed, "phase"), shell.Result{Stdout: "report\n"})
					wftest.Set(resumed.world, demoLineRead(resumed, "epic"), shell.Result{Stdout: "E1\n"})
					wftest.Set(resumed.world, demoLineRead(resumed, "roastCodeExit"), shell.Result{Stdout: "converged\n"})
					resumed.params["epic"] = "E1"
					resumed.params["invocationId"] = "code-1"
					tr = resumed.run(t, Options{Autonomous: true, SkipCodeRoast: true}, codeDrained())
				} else {
					tr = saved
				}
				target, err := filepath.EvalSymlinks(filepath.Join(client.dir, "go/.engine"))
				if err != nil {
					t.Fatal(err)
				}
				actualEngine := &scriptRepo{t: t, dir: target}
				var current SuiteIdentity
				if err := json.Unmarshal([]byte(lastIdentity), &current); err != nil {
					t.Fatalf("identity observation: %v: %s", err, lastIdentity)
				}
				if current.Client.Root != client.dir || current.Client.Revision != client.git("rev-parse", "HEAD") || current.EngineTarget != target || current.Engine.Root != target || current.Engine.Revision != actualEngine.git("rev-parse", "HEAD") || current.Client.Clean != (mutation != "client-dirty") || current.Engine.Clean != (mutation != "engine-dirty") {
					t.Fatalf("fresh observation lost actual mutated pair: %+v", current)
				}
				receiptJSON, _ := json.Marshal(wf.RunResult(lastSuite))
				if checkpoint == "resume" {
					receiptJSON, _ = json.Marshal(record.Receipts[0])
				}
				// The sweep's read: a carried record's receipt is portable, and
				// the read compares it with the portable identity now.
				latest := decodeSweepReceipt(shell.Result{Stdout: string(receiptJSON)}, shell.Result{Stdout: lastIdentity}).Source
				valid := mutation == "unchanged"
				if latest.Green() != valid {
					t.Fatalf("%s evidence green=%v, want %v: %+v", mutation, latest.Green(), valid, latest)
				}
				if valid {
					if !slices.Contains(tr.Route(), "Report") || suiteRuns != 1 {
						t.Fatalf("valid reuse reran suite or lost report: %d %v", suiteRuns, tr.Route())
					}
				} else if checkpoint == "post-draft" {
					// The tree moved under the drafted report: still a stall.
					if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "Report") || slices.Contains(tr.Route(), "Finish") {
						t.Fatalf("changed actual pair accepted: %v", tr.Route())
					}
				} else {
					// Changed before the draft: the report says not ready and the run
					// goes on to the finish menu (fix-loop-depth §8).
					if tr.Terminal() == "StopStalled" || !slices.Contains(tr.Route(), "ReportRender") {
						t.Fatalf("changed pair before the draft: not reported, or stalled: %v", tr.Route())
					}
				}
				if !valid {
					for _, w := range worlds {
						for _, e := range wftest.Applied(w) {
							if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
								t.Fatal("invalid pair closed root")
							}
						}
					}
					// Before the draft, the invalid edge out of SweepMeasurementRead
					// writes the invalidation (a failed write stops that edge); after
					// it, ReportPairInvalidChecked reads the invalidation back.
					if checkpoint == "post-draft" {
						if !slices.Contains(tr.Route(), "ReportPairInvalidChecked") {
							t.Fatalf("invalidation not checked: %v", tr.Route())
						}
					} else if i := slices.Index(tr.Route(), "SweepMeasurementRead"); i < 0 || i+1 >= len(tr.Route()) || tr.Route()[i+1] != "ReportStatusSnapshot" {
						t.Fatalf("invalidation not recorded on the way to the not-ready report: %v", tr.Route())
					}
					raw, err := os.ReadFile(runFile)
					if err != nil || !strings.Contains(string(raw), "INVALID measurement") {
						t.Fatalf("invalid facts not durable: %s %v", raw, err)
					}
					// Before the draft, a dirty client tree is named by its path.
					if mutation == "client-dirty" && checkpoint != "post-draft" && !strings.Contains(string(raw), "INVALID measurement — client tree dirty, 1 path: a.go") {
						t.Fatalf("invalid facts do not name the dirty path: %s", raw)
					}
					if mutation == "product-remeasure" {
						// Start an actual fresh report measurement after rejection: the new
						// product input is measured again, not inherited.
						// (The rejected run now goes on to Finish, whose verify runs the
						// suite too, so count only what the recovery adds.)
						recovered := newTopRun(t)
						attach(recovered)
						before := suiteRuns
						recovery := sweepRun(t, recovered, nil)
						fresh, err := ParseSuiteReceipt(lastSuite)
						if err != nil || fresh.Status != "pass" || fresh.Tip == original.Tip || suiteRuns <= before || !slices.Contains(recovery.Route(), "Report") {
							t.Fatalf("fresh measurement did not recover report: %+v %v runs=%d %v", fresh, err, suiteRuns, recovery.Route())
						}
					}
				}
			})
		}
	}
}

// sweepDirtyWorld is a records directory holding run.md with the invalid facts
// and a receipt whose measurement's before identity is client.
func sweepDirtyWorld(t *testing.T, client SuiteRepository) (records, runmd string) {
	t.Helper()
	records = t.TempDir()
	runmd = filepath.Join(records, "run.md")
	if err := os.WriteFile(runmd, []byte("phase: report\ncodeBuckets:\n  sweep: INVALID measurement\nsweepFix: INVALID or unavailable measurement; repair/report blocked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := SuiteMeasurement{Before: SuiteIdentity{Client: client, Engine: SuiteRepository{Clean: true}}, After: SuiteIdentity{Client: client, Engine: SuiteRepository{Clean: true}}, Status: "invalid"}
	line, _ := json.Marshal(m)
	receipt, _ := json.Marshal(wf.RunResult{Stdout: "ok\nsuite-measurement: " + string(line) + "\n"})
	if err := os.WriteFile(filepath.Join(records, "suite-receipt.json"), receipt, 0o644); err != nil {
		t.Fatal(err)
	}
	return records, runmd
}

// runSweepDirtyFacts runs the production writer in a clean git checkout (the
// identity now is clean, so only the receipt names dirt).
func runSweepDirtyFacts(t *testing.T, records, runmd string) string {
	t.Helper()
	repo := newScriptRepo(t)
	cmd := exec.Command("bash", "-c", sweepDirtyFactsScript, "sweep-dirty-facts", records, runmd, "INVALID measurement", "INVALID or unavailable measurement; repair/report blocked")
	cmd.Dir = repo.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sweep-dirty-facts: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(runmd)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The writer takes the dirty paths from the receipt on disk, so a file name
// with a literal {name} in it is named as it is (workflow binding would have
// substituted or refused it), and nothing but record paths and fixed text is
// in its argv.
func TestSweepDirtyFactsLiteralBraces(t *testing.T) {
	t.Parallel()
	records, runmd := sweepDirtyWorld(t, SuiteRepository{Dirty: ".beads/{slug}-f00\n.beads/{run}", DirtyCount: 3})
	got := runSweepDirtyFacts(t, records, runmd)
	note := "client tree dirty, 3 paths: .beads/{slug}-f00, .beads/{run}, … (+1 more)"
	want := "phase: report\ncodeBuckets:\n  sweep: INVALID measurement — " + note + "\nsweepFix: INVALID or unavailable measurement; repair/report blocked; " + note + "\n"
	if got != want {
		t.Errorf("run.md:\n%s\nwant:\n%s", got, want)
	}
	ids := []SuiteIdentity{{Client: SuiteRepository{Dirty: ".beads/{slug}-f00", DirtyCount: 1}}}
	effects := sweepDirtyFacts("INVALID measurement", "fix", ids...)
	if len(effects) != 1 {
		t.Fatalf("effects %v", effects)
	}
	b, _ := json.Marshal(effects[0])
	if strings.Contains(string(b), "f00") {
		t.Errorf("a dirty path reached the effect's argv or key: %s", b)
	}
	if sweepDirtyFacts("INVALID measurement", "fix", SuiteIdentity{Client: SuiteRepository{Clean: true}}) != nil {
		t.Error("a clean identity wrote dirty facts")
	}
	// Another dirty list is another key.
	other, _ := json.Marshal(sweepDirtyFacts("INVALID measurement", "fix", SuiteIdentity{Client: SuiteRepository{Dirty: "g", DirtyCount: 1}})[0])
	if string(other) == string(b) {
		t.Error("two dirty lists share a key")
	}
}

// The rendered note is bounded in bytes with a truncation marker, however long
// the paths the identity names.
func TestSweepDirtyFactsByteBound(t *testing.T) {
	t.Parallel()
	var paths []string
	for i := range 10 {
		paths = append(paths, fmt.Sprintf(`"%s/f%02d"`, strings.Repeat(`\320\272\320\260`, 100), i))
	}
	records, runmd := sweepDirtyWorld(t, SuiteRepository{Dirty: strings.Join(paths, "\n"), DirtyCount: 40})
	got := runSweepDirtyFacts(t, records, runmd)
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "tree dirty") {
			_, note, _ := strings.Cut(line, "client tree dirty")
			if len(note) > sweepDirtyNoteCap || !strings.Contains(line, " more, truncated)") || !strings.Contains(line, paths[0]) {
				t.Errorf("unbounded or unmarked note (%d bytes): %.300s", len(note), line)
			}
		}
	}
	if !strings.Contains(got, "40 paths") {
		t.Errorf("count lost:\n%.500s", got)
	}
}

// A run.md with no dirt anywhere is left as it is.
func TestSweepDirtyFactsCleanNoop(t *testing.T) {
	t.Parallel()
	records, runmd := sweepDirtyWorld(t, SuiteRepository{Clean: true})
	before, _ := os.ReadFile(runmd)
	if got := runSweepDirtyFacts(t, records, runmd); got != string(before) {
		t.Errorf("clean run.md changed:\n%s", got)
	}
}

// The invalid edge over a dirty tree applies the writer that names its paths,
// and no path, braces and all, is in any applied effect.
func TestReportSweepInvalidAppliesDirtyFacts(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "pass")
	rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		data, _ := json.Marshal(d.Args)
		if !strings.Contains(string(data), "suite-identity") {
			return nil, false
		}
		identity := worldIdentity(1)
		identity.Client.Clean = false
		identity.Client.Dirty = ".beads/{slug}-f00"
		identity.Client.DirtyCount = 1
		raw, _ := json.Marshal(identity)
		b, _ := json.Marshal(shell.Result{Stdout: string(raw)})
		return b, true
	})
	t.Cleanup(func() { rInvalidReads.del(r.world) })
	tr := sweepRun(t, r, nil)
	// A dirty tree is an invalid measurement: reported not ready, never a
	// stall (fix-loop-depth §8).
	reportedNotReady(t, tr, r.world, "dirty tree")
	writes := 0
	for _, effect := range wftest.Applied(r.world) {
		b, _ := json.Marshal(effect)
		if strings.Contains(string(b), "f00") {
			t.Errorf("a dirty path reached an effect: %s", b)
		}
		if argv := runFieldArgv(effect); len(argv) > 3 && argv[3] == "sweep-dirty-facts" {
			writes++
			if got := effect.Args["dir"]; got != topWT {
				t.Errorf("sweep dirty facts working directory = %q, want %s", got, topWT)
			}
			if len(argv) != 9 || argv[4] != "/records" || argv[5] != "/records/"+RunMDPath {
				t.Errorf("sweep dirty facts arguments = %q, want the bound records and run.md paths", argv[3:])
			}
		}
	}
	if writes != 1 {
		t.Errorf("sweep-dirty-facts applied %d times, want 1", writes)
	}
}

// The journaled sweep read of a real report sweep is relocatable when the
// suite's stream was cut: its full-output path is a run-relative reference,
// or dropped from the computed copy when it lies outside the run directory
// (here, under /state, the source state root of the check). The world's
// checkout is /client; the harness's {records} is a plain parameter, so it is
// not a source root here.
func TestReportSweepReadJournalRelocatable(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"pass", "fail"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			repairWorld(t, r, status)
			rReceipts.set(r.world, func(receipt wf.RunResult) wf.RunResult {
				m := worldMeasurement([]string{status}, 1, worldCommand(r))
				line, _ := json.Marshal(m)
				receipt.Stdout += "\n--- FAIL: TestX\n    /client/x_test.go:17: boom\n" + suiteMeasurementPrefix + string(line) + "\n"
				receipt.Output = "/state/runs/r/results/suite.full"
				return receipt
			})
			t.Cleanup(func() { rReceipts.del(r.world) })
			tr := sweepRun(t, r, nil)
			roots := wf.PathRoots{Workspace: "/client", State: "/state"}
			start := wf.JournalRecord{Roots: &roots, Seq: 0, Kind: wf.JournalRunStarted, Run: "r", Data: json.RawMessage(`{}`)}
			checked := 0
			for _, rec := range tr.Journal() {
				if rec.Kind != wf.JournalAccepted || (rec.State != "SweepMeasurementRead" && rec.State != "SweepPrepare" && rec.State != "SweepDiagnosis" && rec.State != "SweepRepairBeads") {
					continue
				}
				checked++
				if err := wf.CheckJournalRelocation([]wf.JournalRecord{start, rec}, wf.PathRoots{}); err != nil {
					t.Errorf("%s@%d is not relocatable: %v", rec.State, rec.Seq, err)
				}
			}
			if checked == 0 {
				t.Fatalf("no sweep read journaled: %v", tr.Route())
			}
		})
	}
}

// reportedNotReady checks fix-loop-depth §8 for a run whose work is done but
// whose sweep did not prove it green: no stall, the report renders, the last
// sweep fact it carries is not green (the status line says not ready), and
// the root epic is never closed.
func reportedNotReady(t *testing.T, tr *wftest.Trace, w *wftest.World, what string) {
	t.Helper()
	reportedNotReadyThrough(t, tr, w, what, "ReportRender")
}

// reportedNotReadyThrough is reportedNotReady for a run checked only as far
// as state through.
func reportedNotReadyThrough(t *testing.T, tr *wftest.Trace, w *wftest.World, what, through string) {
	t.Helper()
	if tr.Terminal() == "StopStalled" || slices.Contains(tr.Route(), "ReportStalled") {
		t.Fatalf("%s: a run whose work is done stalled: %v", what, tr.Route())
	}
	if !slices.Contains(tr.Route(), through) {
		t.Fatalf("%s: never reached %s: %v", what, through, tr.Route())
	}
	last := ""
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "sweep-facts/") {
			last = e.KeyID()
		}
		if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
			t.Errorf("%s: the root closed", what)
		}
	}
	if last == "" || strings.Contains(last, " passed, 0 failed") {
		t.Errorf("%s: last sweep fact %q, want one that is not green", what, last)
	}
}
