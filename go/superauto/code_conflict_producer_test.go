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

// r17-terra seq 4248–4582: the review fix .9 reported the same conflict
// again at Triage and was parked. Its historical brief bundled terminal
// lifecycle and a runnable root CLI. The derived fixture splits the CLI
// into a successor task (.13) to distinguish producer evidence from the
// reporter's accepted landing. The original finish leg at seq 4588–4597
// had a green build and a red smoke because the root CLI was absent.
const r17SecondEscalation = "Decide how playback should behave if terminal output remains permanently stalled: whether to prioritize timely exit with terminal display restoration potentially unconfirmed, or wait for restoration and risk missing the deadline. The requirements call for both timely exit and restored cursor and alternate screen, but restoring those display states itself requires output to the same terminal, which cannot be guaranteed to complete while that output remains blocked. The current tcell and plain backends use synchronous writes, and the attempted fix did not establish a design satisfying both guarantees. This tradeoff affects the stated user requirements and needs an explicit choice rather than silently weakening either one."

const (
	r17ProducerEpic = "ev56504d-yjw"
	r17Reporter     = "ev56504d-yjw.9"
	r17CLIProducer  = "ev56504d-yjw.13"
)

func r17SplitProducerDecision() conflictDecision {
	const condition = "terminal output remains permanently stalled"
	const supported = "terminal output accepts restoration writes"
	const limitation = "When output permanently accepts zero bytes, restoration cannot be confirmed."
	tasks := []string{r17Reporter, r17CLIProducer}
	return conflictDecision{Epic: r17ProducerEpic, Disposition: "verified",
		Amendment: ConflictAmendment{
			ID: "rc-r17", CanonicalRefs: []string{"B9", "B11"}, AffectedTasks: tasks,
			Condition: condition, SupportedCondition: supported, ExceptionalLimitation: limitation,
			AcceptedReading: "Meet the playback deadline and restore the terminal under responsive output.",
			Rationale:       "Restoration must write to the same terminal.", Evidence: r17SecondEscalation,
		},
		Reports: []reportedRequirementConflict{{TaskID: r17Reporter, requirementConflict: requirementConflict{
			Requirements: []conflictGuarantee{{Ref: "B9", Guarantee: "timely exit"}, {Ref: "B11", Guarantee: "restored cursor and alternate screen"}},
			Condition:    condition, DirectCheck: r17SecondEscalation, AffectedTasks: tasks,
			SupportedCondition: supported, ExceptionalLimitation: limitation,
			FinishProducers: []conflictFinishProducer{{Check: "smoke", Task: r17CLIProducer}},
		}}},
	}
}

func TestR17ReentryFinishWaitsForDerivedCLIProducer(t *testing.T) {
	t.Parallel()
	decision := r17SplitProducerDecision()
	epic := decision.Epic
	repo := preflightReadyRepo(t, "integration")
	commit := func(message string) string {
		git := &gitTaskRun{t: t}
		git.git(repo, "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", message)
		return git.git(repo, "rev-parse", "HEAD")
	}
	decision.Head = commit("verified r17 amendment")
	git := &gitTaskRun{t: t}
	rawHistory, err := json.Marshal(struct {
		ID     string           `json:"id"`
		Record conflictDecision `json:"record"`
	}{ID: decision.Amendment.ID + "-settled", Record: decision})
	if err != nil {
		t.Fatal(err)
	}
	records := t.TempDir()
	history, landings := filepath.Join(records, conflictHistoryPath), filepath.Join(records, conflictLandingsPath)
	accepted := func(id, head string) []wf.Effect {
		t.Helper()
		effects, err := conflictLandingEffects(string(rawHistory), epic, wf.MapResult[string, TaskResult]{
			Items: map[string]wf.Instance[TaskResult]{id: {Class: wf.Accepted, Result: TaskResult{Status: TaskMergedStatus, Head: head}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return effects
	}

	observation := finishConflictProducers()
	d := wf.New("r17-finish-reentry")
	type (
		start  struct{}
		report struct{}
		finish struct{}
		repair struct{}
	)
	begin := wf.NewCompute[start, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	var reds wf.Counter
	redCount := -1
	next := wf.NewCompute[report, bool](d, func(c wf.Ctx) (bool, error) {
		redCount = c.Count(reds)
		return true, nil
	})
	next.Then(next.To(wf.NewTerminal[finish](d, wf.Partial), "report the finish checks"))
	round := wf.NewTerminal[repair](d, wf.Success)
	gate, counter := wireFinishBuild(d, d.Param(BuildParam), next, round, finishProducerReadiness{
		observes: []wf.Reader{observation},
		waiting: func(c wf.Ctx, check string) ([]string, error) {
			read, err := wf.Observed(c, observation)
			if err != nil {
				return nil, err
			}
			return waitingConflictProducers(read, check)
		},
	})
	reds = counter
	begin.Then(begin.To(gate, "finish checks after reentry"))
	run := func(smokeError string) (*wftest.Trace, []string) {
		t.Helper()
		cmd := exec.Command("bash", "-c", finishConflictProducersScript, "finish-conflict-producers", history, landings, epic)
		cmd.Dir = repo
		waiting, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("producer observation: %v: %s", err, waiting)
		}
		w := wftest.NewWorld()
		gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if !isArgvRead(d, finishConflictProducersScript) {
				return nil, false
			}
			raw, _ := json.Marshal(shell.Result{Stdout: string(waiting)})
			return raw, true
		})
		wftest.Exit(w, 1, smokeArgv...)
		wftest.Stdout(w, "smoke: go run . --duration\n"+smokeError+"\n", smokeArgv...)
		params := map[string]string{BuildParam: "go build ./...", "epic": epic, "integrationWorktree": repo, "recordsRoot": records, "invocationId": "r17", measurementExecutableParam: "/fixture/super"}
		tr := wftest.New(d, wftest.WithWorld(w), wftest.WithParams(params), wftest.WithTB(t)).Run(wftest.Resume())
		var beads []string
		for _, e := range wftest.Applied(w) {
			if e.Adapter == "bd" && e.Op == "create" {
				beads = append(beads, e.KeyID())
			}
		}
		return tr, beads
	}

	missingCLI := "no Go files in " + repo
	tr, beads := run(missingCLI)
	if tr.Terminal() != "repair" || routeVisits(tr, "FinishBuild") != 1 || routeVisits(tr, "FinishSmoke") != 1 || len(beads) != 1 {
		t.Fatalf("legacy reentry ran a green build and filed a smoke repair for missing CLI; route %v, repairs %v", tr.Route(), beads)
	}
	if err := os.WriteFile(history, append(rawHistory, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if effects := accepted(r17Reporter, commit("terminal lifecycle")); len(effects) != 0 {
		t.Errorf("reporter landing produced a finish receipt: %v", effects)
	}
	tr, beads = run(missingCLI)
	if tr.Terminal() != "finish" || routeVisits(tr, "FinishBuild") != 1 || routeVisits(tr, "FinishSmoke") != 0 || len(beads) != 0 || redCount != 0 {
		t.Fatalf("reporter landing alone must leave smoke waiting and build independent; route %v, repairs %v, reds %d", tr.Route(), beads, redCount)
	}

	writeFile(t, filepath.Join(repo, "main.go"), `package main

import "fmt"

func main() { fmt.Println("04:59") }
`)
	git.git(repo, "add", "main.go")
	producerHead := commit("runnable CLI successor")
	effects := accepted(r17CLIProducer, producerHead)
	if len(effects) != 1 {
		t.Fatalf("want one accepted producer receipt, got %v", effects)
	}
	effect := effects[0].(wf.ExternalEffect)
	cmd := exec.Command("bash", "-c", scopeRecordScript, "requirement-conflict-record", landings, epic+"-"+r17CLIProducer+"-"+producerHead)
	cmd.Stdin = strings.NewReader(effect.Args["stdin"].(string))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write producer receipt: %v: %s", err, out)
	}
	tr, beads = run("expected duration 05:00, got 04:59")
	if tr.Terminal() != "repair" || routeVisits(tr, "FinishSmoke") != 1 || len(beads) != 1 || !strings.HasSuffix(beads[0], "/Integration smoke red before finish (1)") {
		t.Fatalf("a genuine failure after producer landing should file the first repair; route %v, repairs %v", tr.Route(), beads)
	}
}

func TestConflictFinishRepairDependsOnActualProducer(t *testing.T) {
	t.Parallel()
	decision := r17SplitProducerDecision()
	const repair, title = "ev56504d-yjw.11", "Integration smoke red before finish (1)"
	tree := gateTree{Root: decision.Epic, Beads: []gateBead{{ID: repair, Parent: decision.Epic, Status: "open", Title: title,
		Labels: []string{keptKeyLabel(issueKeyID("sp:"+decision.Epic, title))}}}}
	effects := conflictRepairDependencies(tree, decision)
	const want = "requirement-conflict-finish-producer/rc-r17/ev56504d-yjw.11/ev56504d-yjw.13"
	if len(effects) != 1 || effects[0].(wf.ExternalEffect).KeyID() != want {
		t.Fatalf("want the existing smoke repair wired to the CLI successor, got %v", effects)
	}
}

func TestInterimConflictFinishCheckFailsClosedWithoutProducerIdentity(t *testing.T) {
	t.Parallel()
	const epic = "ev56504d-yjw"
	history := filepath.Join(t.TempDir(), conflictHistoryPath)
	const old = `{"id":"rc-old-settled","record":{"epic":"ev56504d-yjw","amendment":{"id":"rc-old"},"reports":[{"taskID":"ev56504d-yjw.9","finishChecks":["smoke"]}]}}`
	if !json.Valid([]byte(old)) {
		t.Fatal("invalid interim fixture")
	}
	if err := os.WriteFile(history, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", finishConflictProducersScript, "finish-conflict-producers", history, history+".no-landings", epic)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("producer observation: %v: %s", err, out)
	}
	read := shell.Result{Stdout: string(out)}
	if pending, err := waitingConflictProducers(read, "smoke"); len(pending) != 0 || err == nil {
		t.Errorf("smoke producer identity must be unverified without inferring reporter, got %v, %v", pending, err)
	}
	if pending, err := waitingConflictProducers(read, "build"); len(pending) != 0 || err != nil {
		t.Errorf("unrelated build must remain independent, got %v, %v", pending, err)
	}
}

// Exercise the production Code caller of the amendment and finish graphs in
// one invocation. The fixture adapters retain the durable records written by
// Code so Finish can read the same proof that released the task work.
func TestR17ConflictCodeReentryThroughVerifiedCLIRepair(t *testing.T) {
	t.Parallel()
	seed := r17SplitProducerDecision()
	report := seed.Reports[0]
	const spec = "# Design\n\n## Requirement baseline\n### Requirements\n- B9 · Timely exit\n- B11 · Restore the display\n"
	pair, err := conflictAuthorities(spec, "", "").pair(report.Requirements)
	if err != nil {
		t.Fatal(err)
	}
	scope := seed.Amendment
	scope.ID = conflictIdentity(seed.Epic, pair, "")
	fixture := &conflictAmendmentFixture{ID: scope.ID, Base: headH1, Head: headH2, Before: spec,
		After: spec + "\n## Output handling\n\n" + scope.AcceptedReading + " " + scope.ExceptionalLimitation + "\n"}
	world := newGateWorld()
	tracker := newTracker(world, trackedBead{ID: r17Reporter}, trackedBead{ID: r17CLIProducer, BlockedBy: r17Reporter})
	tracker.liveTree = true
	wftest.Set(world, bd.Show(seed.Epic), bd.Issue{ID: seed.Epic, Status: bd.Open})
	amendCheckRule(world, 0)
	wftest.ExitOnce(world, 1, smokeArgv...)
	var history []byte
	var cliLanded bool
	wftest.OnApply(world, func(e wf.ExternalEffect) {
		tracker.apply(e)
		fixture.apply(e)
		if e.Adapter != "shell" || !strings.HasPrefix(e.KeyID(), "requirement-conflict-record/") {
			return
		}
		raw, err := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Record json.RawMessage
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatal(err)
		}
		var landing conflictLanding
		if err := json.Unmarshal(envelope.Record, &landing); err != nil {
			t.Fatal(err)
		}
		if landing.Task != "" {
			if landing.Task != r17CLIProducer || landing.Head != headH3 {
				t.Errorf("unexpected finish producer proof %+v", landing)
			}
			cliLanded = landing.Task == r17CLIProducer
		} else {
			history = append(history, raw...)
			history = append(history, '\n')
		}
	})
	tracker.extraRead = func(o wf.ObservationDesc) (json.RawMessage, bool) {
		var result shell.Result
		switch {
		case isArgvRead(o, conflictSourcesScript):
			result.Stdout = strings.Join([]string{headH1, spec, "", "", string(history), ""}, "\x00")
		case isArgvRead(o, gateTreeScript):
			result.Stdout = `{"root":"ev56504d-yjw","os":"linux","arch":"amd64","network":"available","tree":[{"id":"ev56504d-yjw","issue_type":"epic","status":"open"},{"id":"ev56504d-yjw.9","issue_type":"task","status":"open","parent":"ev56504d-yjw"},{"id":"ev56504d-yjw.13","issue_type":"task","status":"open","parent":"ev56504d-yjw","dependencies":[{"type":"blocks","depends_on_id":"ev56504d-yjw.9"}]}]}`
		case isArgvRead(o, finishConflictProducersScript):
			if !cliLanded {
				result.Stdout = "smoke\t" + r17CLIProducer + "\n"
			}
		case isArgvRead(o, conflictHistoryReadScript):
			result.Stdout = string(history)
		case o.Adapter == "bd" && o.Op == "epic_close_eligible":
			if tracker.closed[r17Reporter] && tracker.closed[r17CLIProducer] {
				raw, _ := json.Marshal([]string{seed.Epic})
				return raw, true
			}
			return json.RawMessage("[]"), true
		case o.Adapter == "git" && (o.Op == "head" || o.Op == "rev_parse") && (o.Args["ref"] == nil || o.Args["ref"] == "HEAD"):
			tip := headH1
			if fixture.Committed {
				tip = headH2
			}
			raw, _ := json.Marshal(tip)
			return raw, true
		case o.Adapter == "git" && o.Op == "rev_parse":
			raw, _ := json.Marshal(o.Args["ref"])
			return raw, true
		default:
			if raw, ok := fixture.observe(o); ok {
				return raw, true
			}
			return redesignLedgerReads(o)
		}
		raw, _ := json.Marshal(result)
		return raw, true
	}
	params := buildParams(t)
	params["epic"] = seed.Epic
	params["workdir"] = params["worktree"]
	params[BuildParam] = "go build ./..."
	steps := script(exhaust(2, wftest.SubmitAt("Implement", codeImplOut{})),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate, Detail: r17SecondEscalation, RequirementConflict: &report.requirementConflict}),
		fixture.draft(), fixture.verification(scope, "Worked case: terminal restoration accepts output before the deadline", map[string]string{
			"B9": "The playback deadline was met.", "B11": "Cursor and screen restoration finished before exit.",
		}),
		wftest.SubmitAt("RederiveConflictTasks", conflictBriefs{Revision: fixture.Head, Tasks: []conflictTaskBrief{
			{Task: r17Reporter, Description: "Implement the verified terminal lifecycle."},
			{Task: r17CLIProducer, Description: "Produce the CLI that exposes the verified lifecycle."},
		}}),
		taskScript(headH2), taskScript(headH3), finishScript())
	tr := wftest.New(codeHarnessChild(false, "caller", Code()), wftest.WithAssets(skillsRootFor(t)),
		wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(params), wftest.WithWorld(withNoLedger(world)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" || !cliLanded || routeVisits(tr, "Started") != 1 || routeVisits(tr, "ReviewFixes") != 1 ||
		routeVisits(tr, "ConflictTasksRewired") != 1 || routeVisits(tr, "RefixPlan") != 0 || routeVisits(tr, "ParkTasks") != 0 ||
		routeVisits(tr, "FinishBuild") != 2 || routeVisits(tr, "FinishSmoke") != 2 {
		for _, j := range tr.Journal() {
			if (j.State == "RoundEnd" || j.State == "TaskDone" || j.State == "ConflictTasksRewired" || j.State == "FinishSmokeGate") &&
				(j.Kind == wf.JournalObserved || j.Kind == wf.JournalAccepted || j.Kind == wf.JournalRunEnded) {
				t.Logf("%d %s: %s", j.Seq, j.State, j.Data)
			}
		}
		t.Fatalf("want verified Code reentry to land both tasks and repair one red smoke, route %v, cliLanded %v, history %s", tr.Route(), cliLanded, history)
	}
	var repairs []string
	for _, effect := range wftest.Applied(world) {
		if effect.Adapter == "bd" && effect.Op == "create" && strings.Contains(effect.KeyID(), finishSmokeTitle) {
			repairs = append(repairs, effect.KeyID())
		}
	}
	if len(repairs) != 1 || !strings.HasSuffix(repairs[0], "/Integration smoke red before finish (1)") {
		t.Fatalf("want one smoke repair after verified producer landing, got %v", repairs)
	}
}
