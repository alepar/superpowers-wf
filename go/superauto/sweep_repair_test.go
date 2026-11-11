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
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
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
			script = sweepReceiptScript
		}
		wftest.ExitOnce(r.world, 1, "bash", "-c", script, failure.producer)
		for i := 1; i < failure.at; i++ {
			wftest.ExitOnce(r.world, 0, "bash", "-c", script, failure.producer)
		}
	}
	record := new(sweepRepairRecord)
	invalidDir := t.TempDir()
	invalidPath := filepath.Join(invalidDir, demoPath(RunMDPath))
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
	receipt := failure.receipt
	producerVisits := 0
	wftest.Set(r.world, shell.Observe(shell.Run("cat", demoPath(RunDirPath)+"/suite-receipt.json").In(topWT)), shell.Result{Stdout: `{"Exit":0}`})
	created := []bd.Issue{}
	wftest.OnApply(r.world, func(e wf.ExternalEffect) {
		if hook := rInvalidFiles[r.world]; hook != nil {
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
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Dir = invalidDir
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("invalid facts writer: %v %s", err, b)
			}
		}
		if len(argv) > 3 && argv[3] == "suite" {
			visits++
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
		}
		if len(argv) > 4 && argv[3] == "sweep-record" {
			*record = sweepRepairRecord{}
			payload, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
			if err := json.Unmarshal(payload, record); err != nil {
				t.Error(err)
			}
		}
	})
	wftest.OnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if hook := rInvalidReads[r.world]; hook != nil {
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
		if !strings.Contains(string(b), "sweep-check.json") && !strings.Contains(string(b), "__suite-measurement") {
			return nil, false
		}
		i := visits - 1
		if i < 0 {
			i = 0
		}
		if i >= len(statuses) {
			i = len(statuses) - 1
		}
		identity := SuiteIdentity{Available: true, Client: SuiteRepository{Root: "/client", Revision: fmt.Sprintf("commit%d", i+1), Clean: true}, ArtifactDirectory: "/client/docs/superpowers/runs/demo"}
		status := statuses[i]
		exit := 1
		if status == "pass" {
			exit = 0
		}
		command := r.params[SuiteParam]
		if command == "" {
			command = r.params["sweepCommand"]
		}
		if command == "" {
			command = r.params["test-command"]
		}
		measurement := SuiteMeasurement{Status: status, Exit: exit, Command: command, Before: identity, After: identity}
		check := SuiteMeasurementCheck{Measurement: &measurement, MeasurementRef: "/client/docs/superpowers/runs/demo/suite-measurement.json", Revalidation: &SuiteRevalidation{Current: identity, Valid: status == "pass" || status == "fail"}}

		if r.rejectDiagnosisProof && len(record.Measurements) > 0 && record.Pending == "" {
			check.Revalidation.Valid = false
		}
		if r.rejectFinalProof && strings.Contains(string(b), "--observe") {
			check.Revalidation.Valid = false
		}
		raw, _ := json.Marshal(check)
		result, _ := json.Marshal(shell.Result{Stdout: string(raw)})
		return result, true
	})
	return record
}

// Removing Code reentry, the I3 filing triple, or collection must break this.
func TestReportSweepReviewedRepair(t *testing.T) {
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
	if count(route, "ReportSweep") != 2 || count(route, "SweepRepairCode") != 1 || count(route, "SweepRepairCollect") != 1 || !slices.Contains(route, "ReportDraft") {
		t.Fatalf("route %v", route)
	}
	if len(record.Checks) != 2 || record.Checks[0].MeasurementRef != "/client/docs/superpowers/runs/demo/suite-measurement.json" || record.Checks[0].Measurement.Before.Client.Revision != "commit1" || record.Checks[1].Measurement.Before.Client.Revision != "commit2" || !record.LatestCheck.Revalidation.Valid {
		t.Fatalf("lost authoritative proof history: %+v", record)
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
			if last == "fail" && tr.Terminal() != "StopStalled" {
				t.Fatalf("third red did not stall: %v", tr.Route())
			}
			if last == "pass" && !slices.Contains(tr.Route(), "ReportDraft") {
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
		if tr.Terminal() != "StopStalled" || count(tr.Route(), "SweepRepairCode") != 1 || count(tr.Route(), "ReportSweep") != 2 {
			t.Fatalf("route %v", tr.Route())
		}
	})
}

func TestReportSweepInvalidMeasurement(t *testing.T) {
	for _, status := range []string{"invalid", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			repairWorld(t, r, status)
			tr := sweepRun(t, r, nil)
			if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "SweepFix") || slices.Contains(tr.Route(), "ReportDraft") {
				t.Fatalf("invalid measurement repaired or reported: %v", tr.Route())
			}
		})
	}
}

func TestReportSweepInvalidMeasurementPersistenceFailure(t *testing.T) {
	for _, status := range []string{"invalid", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorldWithWriteFailure(t, r, sweepWriteFailure{producer: "sweep-record", at: 1}, status)
			record.InitialFailures = 1
			before, _ := json.Marshal(record)
			tr := sweepRun(t, r, nil)
			assertSweepWriteFailed(t, tr, "SweepMeasurementRead")
			noUnchecked(t, tr)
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
			consumed := false
			for _, event := range records(tr, wf.JournalTransition) {
				var transition wf.TransitionData
				if event.State == "SweepStalledChecked" && json.Unmarshal(event.Data, &transition) == nil && transition.To == "ReportStalled" {
					consumed = true
				}
			}
			if !consumed {
				t.Error("invalid-measurement persistence failure was not consumed")
			}
			if tr.Terminal() != "StopStalled" || !routeHas(tr, "ReportStalled") || routeHas(tr, "SweepFix") || routeHas(tr, "ReportDraft") || routeHas(tr, "SweepRepairCode") {
				t.Errorf("failed invalid-measurement persistence did not stop reporting stalled: %v", tr.Route())
			}
		})
	}
}

func TestReportSweepRepairReplay(t *testing.T) {
	r := newTopRun(t)
	record := repairWorld(t, r, "fail")
	record.Pending = "sweep-repair-1"
	record.Invocations = []string{"sweep-repair-1"}
	tr := sweepRun(t, r, nil)
	if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "SweepFix") || slices.Contains(tr.Route(), "SweepRepairCode") {
		t.Fatalf("pending invocation replayed: %v", tr.Route())
	}
	if issues, _ := regressionEffects(r); len(issues) != 0 {
		t.Fatalf("refiled across pending collection: %+v", issues)
	}
}

func TestRepairGroupsRequirePositiveRegressionEvidence(t *testing.T) {
	record := sweepRepairRecord{Measurements: []SuiteMeasurement{{}}, Invocations: []string{"sweep-repair-1"}, Diagnoses: []topSweepFixOut{repairDiagnosis(false)}}
	diagnosis := repairDiagnosis(false)
	if got := repairGroups(record, diagnosis); len(got) != 0 {
		t.Fatalf("initial failure is not regression: %+v", got)
	}
	diagnosis = repairDiagnosis(true)
	diagnosis.Tests = diagnosis.Tests[:1]
	if got := repairGroups(record, diagnosis); len(got) != 1 || got[0].Key != "regression" {
		t.Fatalf("positive regression missing: %+v", got)
	}
	record.Invocations = append(record.Invocations, "sweep-repair-2")
	if got := repairGroups(record, diagnosis); len(got) != 0 {
		t.Fatalf("third repair authorized: %+v", got)
	}
}

func TestSweepFactsPreserveBuckets(t *testing.T) {
	evalenv.Isolate(t)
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
	record := sweepRepairRecord{Measurements: []SuiteMeasurement{{}}, Invocations: []string{"sweep-repair-1"}, Diagnoses: []topSweepFixOut{repairDiagnosis(false)}}
	record.Diagnoses[0].Tests = append(record.Diagnoses[0].Tests, sweepTest{ID: "TestOther", Status: "fail", Evidence: "same-suite.log:3"})
	diagnosis := repairDiagnosis(true)
	diagnosis.Tests = diagnosis.Tests[:1]
	if groups := repairGroups(record, diagnosis); len(groups) != 0 {
		t.Fatalf("ambiguous initial status authorized regression: %+v", groups)
	}
}

func TestSweepRepairCollectionIntent(t *testing.T) {
	evalenv.Isolate(t)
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
	r := newTopRun(t)
	repairWorld(t, r, "pass")
	suiteExit(r.world, 124)
	tr := sweepRun(t, r, nil)
	if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "ReportDraft") || slices.Contains(tr.Route(), "SweepFix") {
		t.Fatalf("timeout inherited prior green: %v", tr.Route())
	}
}

func TestReportSweepRejectsStaleProof(t *testing.T) {
	for _, status := range []string{"pass", "fail"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			if status == "fail" {
				suiteExit(r.world, 1)
			}
			wftest.OnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				data, _ := json.Marshal(d.Args)
				if strings.Contains(string(data), "read-sweep-repair") {
					b, _ := json.Marshal(shell.Result{Stdout: "{}"})
					return b, true
				}
				if !strings.Contains(string(data), "sweep-check.json") {
					return nil, false
				}
				envelope := map[string]any{"measurement": map[string]any{"status": status, "exit": 0, "command": "go test ./..."}, "measurementRef": "/client/run/suite-measurement.json", "revalidation": map[string]any{"valid": false, "reason": "engine-only advance or dirty/retargeted input"}}
				raw, _ := json.Marshal(envelope)
				b, _ := json.Marshal(shell.Result{Stdout: string(raw)})
				return b, true
			})
			tr := sweepRun(t, r, nil)
			if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "SweepFix") || slices.Contains(tr.Route(), "ReportDraft") {
				t.Fatalf("stale proof allowed work: %v", tr.Route())
			}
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
	first := newTopRun(t)
	saved := repairWorld(t, first, "pass")
	initial := sweepRun(t, first, nil)
	if !slices.Contains(initial.Route(), "ReportDraft") {
		t.Fatalf("initial route %v", initial.Route())
	}
	resumed := newTopRun(t)
	record := repairWorldWithWriteFailure(t, resumed, sweepWriteFailure{receipt: &saved.Receipts[0]}, "pass")
	*record = *saved
	wftest.Set(resumed.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
	wftest.Set(resumed.world, demoLineRead("phase"), shell.Result{Stdout: "report\n"})
	wftest.Set(resumed.world, demoLineRead("epic"), shell.Result{Stdout: "E1\n"})
	resumed.params["epic"] = "E1"
	resumed.params["invocationId"] = "code-1"
	tr := resumed.run(t, Options{Autonomous: true, SkipCodeRoast: true}, wftest.Resume())
	if count(tr.Route(), "ReportSweep") != 0 || !slices.Contains(tr.Route(), "SweepMeasurement") || !slices.Contains(tr.Route(), "ReportDraft") || len(record.Measurements) != 1 {
		t.Fatalf("final green not freshly revalidated on resume: %v record %+v", tr.Route(), record)
	}
}

func TestReportSweepResumeRejectsUnacceptedGreen(t *testing.T) {
	first := newTopRun(t)
	saved := repairWorld(t, first, "pass")
	sweepRun(t, first, nil)
	resumed := newTopRun(t)
	record := repairWorld(t, resumed, "pass")
	*record = sweepRepairRecord{Measurements: saved.Measurements}
	suiteExit(resumed.world, 1) // The previous measurement never supplied this failed receipt.
	wftest.Set(resumed.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
	wftest.Set(resumed.world, demoLineRead("phase"), shell.Result{Stdout: "report\n"})
	wftest.Set(resumed.world, demoLineRead("epic"), shell.Result{Stdout: "E1\n"})
	resumed.params["epic"] = "E1"
	resumed.params["invocationId"] = "code-1"
	tr := resumed.run(t, Options{Autonomous: true, SkipCodeRoast: true}, wftest.Resume())
	if tr.Terminal() != "StopStalled" || count(tr.Route(), "ReportSweep") != 1 || slices.Contains(tr.Route(), "ReportDraft") {
		t.Fatalf("unaccepted green inherited on resume: %v", tr.Route())
	}
}

func TestReportSweepRevalidatesBeforeReport(t *testing.T) {
	r := newTopRun(t)
	repairWorld(t, r, "pass")
	r.rejectFinalProof = true
	tr := sweepRun(t, r, nil, wftest.SubmitAt("ReportDraft", topDraftOut{Path: demoPath(ReportPath), Tip: "tip1"}))
	if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "Report") || slices.Contains(tr.Route(), "Finish") {
		t.Fatalf("stale post-draft pair became successful report: %v", tr.Route())
	}
}

func TestReportSweepRevalidatesBeforeRepair(t *testing.T) {
	r := newTopRun(t)
	repairWorld(t, r, "fail")
	r.rejectDiagnosisProof = true
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)))
	if tr.Terminal() != "StopStalled" || count(tr.Route(), "SweepRepairRevalidate") != 1 || slices.Contains(tr.Route(), "SweepRepairCode") {
		t.Fatalf("stale diagnosis launched Code: %v", tr.Route())
	}
	if issues, _ := regressionEffects(r); len(issues) != 0 {
		t.Fatalf("stale diagnosis filed speculative work: %+v", issues)
	}
}

func TestReportSweepRepairCollectionFailure(t *testing.T) {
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
	evalenv.Isolate(t)
	path := filepath.Join(t.TempDir(), "receipt.json")
	literal := `{"Exit":1,"Stdout":"FAIL literal {not_a_workflow_binding}","Stderr":"diagnostic"}`
	cmd := exec.Command("bash", "-c", sweepReceiptScript, "suite-receipt", path)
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
	for _, damage := range []string{"", "sweep-effect", "fix-effect", "missing-sweep", "missing-fix", "stale-sweep", "stale-fix", "unreadable"} {
		t.Run(damage, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorld(t, r, "pass")
			r.rejectFinalProof = true
			dir := t.TempDir()
			path := filepath.Join(dir, demoPath(RunMDPath))
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("phase: report\ncodeBuckets:\n  sweep: old green\n"), 0600); err != nil {
				t.Fatal(err)
			}
			// repairWorld owns the suite/repair boundary; its optional narrow file
			// boundary models only post-draft invalidation writes and reads.
			rInvalidFiles[r.world] = func(e wf.ExternalEffect) {
				var argv []string
				raw, _ := json.Marshal(e.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				if len(argv) < 4 {
					return
				}
				if !(argv[3] == "sweep-facts" && argv[len(argv)-1] == "INVALID measurement") && !(argv[3] == "run-field" && len(argv) > 5 && argv[4] == "sweepFix" && argv[5] == "INVALID post-draft product pair; report blocked") {
					return
				}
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
			}
			rInvalidReads[r.world] = func(d wf.ObservationDesc) (json.RawMessage, bool) {
				var argv []string
				raw, _ := json.Marshal(d.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				if len(argv) != 5 || argv[0] != "bash" || argv[3] != "report-invalid-facts" {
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
						result.Stdout = string(data)
					}
				}
				raw, _ = json.Marshal(result)
				return raw, true
			}
			t.Cleanup(func() { delete(rInvalidFiles, r.world); delete(rInvalidReads, r.world) })
			if damage == "sweep-effect" {
				wftest.Exit(r.world, 1, "bash", "-c", sweepFactsScript, "sweep-facts", demoPath(RunMDPath), "INVALID measurement")
			}
			if damage == "fix-effect" {
				wftest.Exit(r.world, 1, "bash", "-c", runFieldScript, "run-field", "sweepFix", "INVALID post-draft product pair; report blocked")
			}
			tr := sweepRun(t, r, nil, wftest.SubmitAt("ReportDraft", topDraftOut{Path: demoPath(ReportPath), Tip: "tip1"}))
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

var rInvalidFiles = map[*wftest.World]func(wf.ExternalEffect){}
var rInvalidReads = map[*wftest.World]func(wf.ObservationDesc) (json.RawMessage, bool){}

// Executes the producer's real shell effect: an oversized argv payload must
// fail here, while dropped streams, changed identity or replay corruption must
// fail the durable-byte comparison.
func TestSweepReceiptVerboseEffects(t *testing.T) {
	evalenv.Isolate(t)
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
			effect := tc.effect.(wf.ExternalEffect)
			argv := append([]string(nil), effect.Args["argv"].([]string)...)
			for i := range argv {
				argv[i] = strings.ReplaceAll(argv[i], RunDirPath, runDir)
			}
			effect.Args["argv"], effect.Args["dir"] = argv, dir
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
					for _, unsafe := range []string{"SweepFix", "ReportDraft", "SweepRepairCode"} {
						if routeHas(tr, unsafe) {
							t.Errorf("failed %s reached %s: %v", producer, unsafe, tr.Route())
						}
					}
					if producer == "suite-receipt" && routeHas(tr, "SweepMeasurement") {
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
					noUnchecked(t, tr)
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
			rInvalidFiles[r.world] = func(e wf.ExternalEffect) {
				if strings.Contains(argvString(e), "sweep-record") {
					writes++
					if writes == scenario.at {
						before, _ = json.Marshal(record)
					}
				}
			}
			t.Cleanup(func() { delete(rInvalidFiles, r.world) })
			steps := []wftest.Step{wftest.SubmitAt("SweepFix", scenario.diagnosis)}
			if scenario.at == 4 {
				steps = append(steps, codeDrained())
			}
			tr := sweepRun(t, r, nil, steps...)
			assertSweepWriteFailed(t, tr, scenario.state)
			noUnchecked(t, tr)
			after, _ := json.Marshal(record)
			if before == nil || string(before) != string(after) {
				t.Errorf("failed replacement changed durable repair state: %s -> %s", before, after)
			}
			if tr.Terminal() != "StopStalled" || routeHas(tr, "ReportDraft") || count(tr.Route(), "SweepPrepare") != 1 || count(tr.Route(), "ReportSweep") != 1 {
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
	for _, status := range []string{"pass", "fail"} {
		t.Run(status, func(t *testing.T) {
			r := newTopRun(t)
			record := repairWorld(t, r, status)
			wftest.Exit(r.world, 1, "bash", "-c", sweepFactsScript, "sweep-facts")
			tr := sweepRun(t, r, nil)
			assertSweepWriteFailed(t, tr, "SweepMeasurementRead")
			noUnchecked(t, tr)
			if tr.Terminal() != "StopStalled" || routeHas(tr, "SweepFix") || routeHas(tr, "ReportDraft") || routeHas(tr, "SweepRepairCode") {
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
// measurement command/observation boundaries against actual linked Git inputs.
func TestPhaseOneFinalPairAcceptance(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(root, ".superpowers/bin")
	if err = os.MkdirAll(scratch, 0755); err != nil {
		t.Fatal(err)
	}
	binDir, err := os.MkdirTemp(scratch, "phase one-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(binDir) })
	binary := filepath.Join(binDir, "super")
	build := exec.Command("go", "build", "-o", binary, "./cmd/super")
	build.Dir = filepath.Join(root, "go")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("measurement binary: %v %s", err, out)
	}
	for _, checkpoint := range []string{"resume", "post-draft"} {
		for _, mutation := range []string{"unchanged", "engine-commit", "retarget", "client-dirty", "engine-dirty", "artifact-successor", "product-remeasure"} {
			t.Run(checkpoint+"/"+mutation, func(t *testing.T) {
				client, engine := linkedSuiteRepo(t)
				client.write(scriptRunDir+"/run.md", "phase: report\ncodeBuckets:\n  sweep: old green\n")
				command := "printf 'run\\n' >> '" + client.log + "'; true"
				var checks []SuiteMeasurementCheck
				var worlds []*wftest.World
				suiteRuns := 0
				mutate := func() {
					switch mutation {
					case "engine-commit":
						engine.commit("other.go", "package other\n")
					case "client-dirty":
						client.write("a.go", "package dirty\n")
					case "engine-dirty":
						engine.write("a.go", "package dirty\n")
					case "artifact-successor":
						client.commit(scriptRunDir+"/review-context.md", "generated\n")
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
					r.params[measurementExecutableParam] = binary
					r.params[SuiteParam] = command
					repairWorld(t, r, "pass")
					// Only structural argv and working directories change at this external
					// boundary; scripts and actual configured executable are production ones.
					execute := func(argv []string) shell.Result {
						t.Helper()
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
					rInvalidFiles[r.world] = func(e wf.ExternalEffect) {
						var argv []string
						b, _ := json.Marshal(e.Args["argv"])
						_ = json.Unmarshal(b, &argv)
						if len(argv) > 3 && argv[3] == "suite" {
							result := execute(argv)
							if result.Exit != suiteExitSkipped {
								suiteRuns++
							}
						}
						if len(argv) > 1 && argv[1] == "__suite-measurement" {
							execute(argv)
						}
						if len(argv) > 5 && (argv[3] == "sweep-facts" && argv[5] == "INVALID measurement" || argv[3] == "run-field" && argv[4] == "sweepFix" && strings.HasPrefix(argv[5], "INVALID post-draft")) {
							execute(argv)
						}
					}
					rInvalidReads[r.world] = func(d wf.ObservationDesc) (json.RawMessage, bool) {
						var argv []string
						b, _ := json.Marshal(d.Args["argv"])
						_ = json.Unmarshal(b, &argv)
						if d.Adapter != "shell" {
							return nil, false
						}
						var result shell.Result
						switch {
						case len(argv) > 1 && argv[1] == "__suite-measurement":
							if checkpoint == "post-draft" && len(argv) > 2 && argv[2] == "--observe" && len(checks) == 1 {
								mutate()
							}
							result = execute(argv)
						case len(argv) == 2 && argv[0] == "cat" && strings.HasSuffix(argv[1], "sweep-check.json"):
							result = execute(argv)
						case len(argv) > 3 && argv[3] == "report-invalid-facts":
							result = execute(argv)
						default:
							return nil, false
						}
						if strings.Contains(strings.Join(argv, " "), "__suite-measurement") || strings.HasSuffix(argv[len(argv)-1], "sweep-check.json") {
							var check SuiteMeasurementCheck
							if err := json.Unmarshal([]byte(result.Stdout), &check); err != nil || check.Error != "" || check.Measurement == nil || check.Revalidation == nil || check.MeasurementRef != filepath.Join(client.dir, scriptRunDir, "suite-measurement.json") {
								t.Fatalf("real measurement envelope: %+v %v", check, err)
							}
							if check.Measurement.Status != "pass" || check.Measurement.Exit != 0 {
								t.Fatalf("lost actual green measurement: %+v", check)
							}
							checks = append(checks, check)
						}
						raw, _ := json.Marshal(result)
						return raw, true
					}
					// Configure command results before World executes callbacks (its mutex
					// is held in OnApply). Initial measurement runs; Finish reuses.
					wftest.ExitOnce(r.world, suiteExitSkipped, "bash", "-c", suiteScript, "suite")
					wftest.ExitOnce(r.world, 0, "bash", "-c", suiteScript, "suite")
					t.Cleanup(func() { delete(rInvalidFiles, r.world); delete(rInvalidReads, r.world) })
				}
				first := newTopRun(t)
				attach(first)
				var saved *wftest.Trace
				if checkpoint == "post-draft" {
					saved = sweepRun(t, first, nil, wftest.SubmitAt("ReportDraft", topDraftOut{Path: demoPath(ReportPath), Tip: "tip1"}))
				} else {
					saved = sweepRun(t, first, nil)
				}
				if !slices.Contains(saved.Route(), "ReportDraft") || len(checks) < 1 || !checks[0].Revalidation.Valid {
					t.Fatalf("initial measured green missing: %v %+v", saved.Route(), checks)
				}
				original := *checks[0].Measurement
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
				var tr *wftest.Trace
				if checkpoint == "resume" {
					mutate()
					resumed := newTopRun(t)
					attach(resumed)
					// Install persisted facts, then restore the real boundary hooks (the
					// repairWorld callback consults these hooks before scripted fallbacks).
					copyRecord := repairWorldWithWriteFailure(t, resumed, sweepWriteFailure{receipt: &record.Receipts[0]}, "pass")
					*copyRecord = record
					wftest.ExitOnce(resumed.world, suiteExitSkipped, "bash", "-c", suiteScript, "suite")
					wftest.Set(resumed.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
					wftest.Set(resumed.world, demoLineRead("phase"), shell.Result{Stdout: "report\n"})
					wftest.Set(resumed.world, demoLineRead("epic"), shell.Result{Stdout: "E1\n"})
					resumed.params["epic"] = "E1"
					resumed.params["invocationId"] = "code-1"
					steps := []wftest.Step{wftest.Resume()}
					if mutation == "unchanged" || mutation == "artifact-successor" {
						steps = append(steps, wftest.SubmitAt("ReportDraft", topDraftOut{Path: demoPath(ReportPath), Tip: "tip1"}))
					}
					tr = resumed.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
				} else {
					tr = saved
				}
				latest := checks[len(checks)-1]
				target, err := filepath.EvalSymlinks(filepath.Join(client.dir, "go/.engine"))
				if err != nil {
					t.Fatal(err)
				}
				actualEngine := &scriptRepo{t: t, dir: target}
				current := latest.Revalidation.Current
				if current.Client.Root != client.dir || current.Client.Revision != client.git("rev-parse", "HEAD") || current.EngineTarget != target || current.Engine.Root != target || current.Engine.Revision != actualEngine.git("rev-parse", "HEAD") || current.Client.Clean != (mutation != "client-dirty") || current.Engine.Clean != (mutation != "engine-dirty") {
					t.Fatalf("fresh journaled proof lost actual mutated pair: %+v", current)
				}
				valid := mutation == "unchanged" || mutation == "artifact-successor"
				if latest.Revalidation.Valid != valid {
					t.Fatalf("%s proof %+v", mutation, latest)
				}
				if valid {
					if !slices.Contains(tr.Route(), "Report") || suiteRuns != 1 {
						t.Fatalf("valid reuse reran suite or lost report: %d %v", suiteRuns, tr.Route())
					}
					if mutation == "artifact-successor" {
						p := latest.Revalidation
						client.git("merge-base", "--is-ancestor", original.Before.Client.Revision, "HEAD")
						for _, path := range p.ChangedPaths {
							if !strings.HasPrefix(path, scriptRunDir+"/") {
								t.Fatalf("product path laundered into artifact proof: %s", path)
							}
						}
						if !p.ArtifactOnly || p.MeasuredClient != original.Before.Client.Revision || !slices.Contains(p.ChangedPaths, scriptRunDir+"/review-context.md") || strings.Join(p.ChangedPaths, "\n") != client.git("diff", "--no-renames", "--name-only", original.Before.Client.Revision, "HEAD", "--") || latest.Measurement.Before.Client.Revision != original.Before.Client.Revision || p.Current.Engine != original.Before.Engine || p.Current.EngineTarget != original.Before.EngineTarget || !p.Current.Client.Clean || !p.Current.Engine.Clean {
							t.Fatalf("artifact successor lost exact measured pair/proof: %+v", latest)
						}
					}
				} else {
					if tr.Terminal() != "StopStalled" || slices.Contains(tr.Route(), "Report") || slices.Contains(tr.Route(), "Finish") {
						t.Fatalf("changed actual pair accepted: %v", tr.Route())
					}
					for _, w := range worlds {
						for _, e := range wftest.Applied(w) {
							if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
								t.Fatal("invalid pair closed root")
							}
						}
					}
					checked := "SweepStalledChecked"
					if checkpoint == "post-draft" {
						checked = "ReportPairInvalidChecked"
					}
					if !slices.Contains(tr.Route(), checked) {
						t.Fatalf("invalidation not checked: %v", tr.Route())
					}
					raw, err := os.ReadFile(filepath.Join(client.dir, scriptRunDir, "run.md"))
					if err != nil || !strings.Contains(string(raw), "INVALID measurement") {
						t.Fatalf("invalid facts not durable: %s %v", raw, err)
					}
					if mutation == "product-remeasure" {
						// Start an actual fresh report measurement after rejection. The old
						// green cache must not skip the changed product input.
						recovered := newTopRun(t)
						attach(recovered)
						recovery := sweepRun(t, recovered, nil, wftest.SubmitAt("ReportDraft", topDraftOut{Path: demoPath(ReportPath), Tip: "tip1"}))
						fresh := checks[len(checks)-1]
						if !codeGreenMeasurement(fresh) || fresh.Measurement.Before.Client.Revision == original.Before.Client.Revision || suiteRuns != 2 || !slices.Contains(recovery.Route(), "Report") {
							t.Fatalf("fresh measurement did not recover report: %+v %v runs=%d", fresh, recovery.Route(), suiteRuns)
						}
					}
				}
			})
		}
	}
}
