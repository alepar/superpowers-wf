package superauto

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// An accepted standalone review drains with the root open: the root closes
// only at the finish menu's merge or pr, through the root gate's checked close
// edge.
func TestStandaloneCodeAcceptedRootClose(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(SuperCode())
	code := findDef(t, v, "super-code")
	gate := findState(t, code, "StandaloneAcceptance")
	eligible := invCaseEdge(t, gate, "accepted")
	if eligible.To != "DrainedSnapshot" || slices.ContainsFunc(eligible.Effects, func(e string) bool { return strings.HasPrefix(e, "bd.close ") }) {
		t.Fatalf("accepted edge closes the root before the menu: %+v", eligible)
	}
	root := findState(t, findDef(t, v, "finish"), "RootAcceptance")
	i := slices.IndexFunc(root.Edges, func(e wf.EdgeView) bool { return e.Label == "close-root" })
	if i < 0 || !hasEffectHead(root.Edges[i].Effects, "bd.close key=close-root/{epic}") {
		t.Fatalf("finish/RootAcceptance has no root-closing close-root edge: %+v", root.Edges)
	}
	closeEdge := root.Edges[i]
	if closeEdge.Optional || blockedRoute(root) != "FinishStalled" {
		t.Fatalf("a failed root close does not stall the finish: edge %+v, blocked route %q", closeEdge, blockedRoute(root))
	}
}

func TestStandaloneCodeEntryOwnsAcceptance(t *testing.T) {
	t.Parallel()
	d := wf.New("capture-code")
	type Capture struct{}
	s := wf.NewTerminal[CodeDrained](d, wf.Success)
	wf.Yield(s, func(c wf.Ctx) CodeResult { return CodeResult{Outcome: CodeDrainedOutcome} })
	child := wf.Typed[CodeInput, CodeResult](d)
	w := newGateWorld()
	noLedgerYet(w, "/records", "/wt", "client1")
	stubRunMD(w)
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
	assetsRoot := skillsRootDir(t)
	params := harnessParams(t)
	params["repo"] = "."
	params["goal"] = "implement E1"
	params["tools"] = "native"
	params["planOneShot"] = "false"
	params["skipPlanRoast"] = "false"
	params["skipCodeRoast"] = "false"
	params["autonomous"] = "true"
	tr := wftest.New(buildSuperCode(child, Finish()), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(wftest.Resume())
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalChildSpawned {
			continue
		}
		var spawned wf.ChildSpawnedData
		if err := json.Unmarshal(r.Data, &spawned); err != nil {
			t.Fatal(err)
		}
		var in CodeInput
		if err := tr.DecodeValue(spawned.Input, &in); err != nil {
			t.Fatal(err)
		}
		if in.RootAcceptance != "super-code" || in.DeferSweep {
			t.Fatalf("standalone input: %+v", in)
		}
		return
	}
	t.Fatalf("Code never spawned: %v", tr.Route())
}

func TestCallerCodeNeverClosesRoot(t *testing.T) {
	t.Parallel()
	for _, deferred := range []bool{false, true} {
		for _, verdict := range []string{"ready", "not ready (caller repairs)"} {
			t.Run(fmt.Sprint(deferred)+"/"+verdict, func(t *testing.T) {
				w := newGateWorld()
				newTracker(w)
				steps := []wftest.Step{}
				if !deferred {
					steps = append(steps,
						wftest.ValidateAt("Sweep", codeSweepOut{Tip: headH1[:39], Line: "measured sweep"}),
						wftest.ValidateAt("Sweep", codeSweepOut{Tip: headH1, Line: "measured sweep",
							Measurement: &SuiteMeasurement{Tip: headH1[:39]}}),
						wftest.SubmitAt("Sweep", codeSweepOut{Tip: headH1, Line: "measured sweep"}))
				}
				steps = append(steps, wftest.SubmitAt("FinalRev", cleanReview()))
				tr := wftest.New(codeHarness(deferred), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
				if tr.Terminal() != "harnessDrained" {
					t.Fatalf("caller result lost: %v", tr.Route())
				}
				if !deferred {
					got := refusals(t, tr, "Sweep")
					if len(got) != 2 || !strings.Contains(got[0], "tip") || !strings.Contains(got[1], "measurement") {
						t.Errorf("Sweep refusals %q, want the truncated tip and agent-supplied measurement refused", got)
					}
				}
				for _, e := range wftest.Applied(w) {
					if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
						t.Fatalf("caller Code closed root: %+v", e)
					}
				}
			})
		}
	}
}

func TestCallerCodeFactoriesRetainAcceptance(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := regressionRun(t, r, twoFindings(), append([]wftest.Step{wftest.SubmitAt("fakeCodeRun", drainedCodeResult())}, reportSteps()...)...)
	seen := map[string]bool{}
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalChildSpawned {
			continue
		}
		var child wf.ChildSpawnedData
		if err := json.Unmarshal(rec.Data, &child); err != nil {
			t.Fatal(err)
		}
		if child.Def != "super-code" {
			continue
		}
		var in CodeInput
		if err := tr.DecodeValue(child.Input, &in); err != nil {
			t.Fatal(err)
		}
		if in.RootAcceptance != "caller" {
			t.Fatalf("superauto input: %+v", in)
		}
		seen[in.InvocationID] = true
	}
	if !seen["code"] || !seen["regression"] {
		t.Fatalf("missing caller paths: %v; route %v", seen, tr.Route())
	}
}

func TestStandaloneCodeHistoricalRootKeepsMissingEvidence(t *testing.T) {
	t.Parallel()
	tr, w := standaloneScenario(t, "historical-root", true)
	if !routeHas(tr, "CodeDrained") || !routeHas(tr, "ReportEntry") || !atMenu(tr) {
		t.Fatalf("historical root did not end at the finish menu: terminal %q route %v", tr.Terminal(), tr.Route())
	}
	seen := false
	for _, r := range records(tr, wf.JournalChildSettled) {
		var out wf.ChildSettledData
		if err := json.Unmarshal(r.Data, &out); err != nil {
			t.Fatal(err)
		}
		seen = true
		var result CodeResult
		if err := tr.DecodeValue(out.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.ReviewVerdict != "not-run" || result.ReviewArg != "none" || result.Review.Path != "" {
			t.Fatalf("manufactured historical evidence: %+v", result)
		}
	}
	if !seen {
		t.Fatal("missing historical Code result")
	}
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "close" {
			t.Fatalf("historical root reclosed: %+v", e)
		}
	}
}

func standaloneEntryParams(t *testing.T) map[string]string {
	params := harnessParams(t)
	params["repo"] = "."
	params["goal"] = "implement E1"
	params["tools"] = "native"
	params["planOneShot"] = "false"
	params["skipPlanRoast"] = "false"
	params["skipCodeRoast"] = "false"
	params["autonomous"] = "true"
	return params
}

func TestCallerCodeRepairFactoryRetainsAcceptance(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport2)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "", bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	steps := append([]wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 1, topReport1), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(), wftest.SubmitAt("fakeCodeRun", drainedCodeResult()), roastRound(Converged, 0, topReport2)}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	found := false
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalChildSpawned {
			continue
		}
		var child wf.ChildSpawnedData
		if err := json.Unmarshal(rec.Data, &child); err != nil {
			t.Fatal(err)
		}
		if child.Def != "super-code" {
			continue
		}
		var in CodeInput
		if err := tr.DecodeValue(child.Input, &in); err != nil {
			t.Fatal(err)
		}
		if in.RootAcceptance != "caller" {
			t.Fatalf("superauto repair input: %+v", in)
		}
		found = found || in.InvocationID == "reenter-1"
	}
	if !found {
		t.Fatalf("repair never spawned: %v", tr.Route())
	}
}

// These engine scenarios retain actual recorded-command and observation
// boundaries; the suite producer fixtures separately exercise real Git pairs.
type standaloneSnapshotScenario struct {
	pause    bool
	damage   string
	files    codeSnapshotFiles
	producer *SuiteMeasurement // what the suite printed into its receipt; nil when it printed none
}

// standaloneWorld is the world and params of a standalone super-code run with
// the given defect: the actual recorded-command and observation boundaries the
// scenarios below drive.
func standaloneWorld(t *testing.T, defect string, snapshots ...*standaloneSnapshotScenario) (*wftest.World, map[string]string, string) {
	t.Helper()
	id := SuiteIdentity{Available: true, Client: SuiteRepository{Root: "/client", Revision: "client1", Clean: true}, Engine: SuiteRepository{Root: "/engine", Revision: "engine1", Clean: true}, EngineTarget: "/engine/api", ArtifactDirectory: "/client/docs/superpowers/runs/s1"}
	m := SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Status: "pass", Exit: 0, Tip: "client1", DurationMs: 4200}
	if defect == "suite-command" {
		m.Command = "echo unrelated"
	}
	if defect == "suite-unavailable" {
		m.Status = "unavailable"
	}
	if defect == "suite-invalid" {
		m.Status = "invalid"
	}
	if defect == "suite-failed" || defect == "suite-exit" {
		m.Status = "fail"
		m.Exit = 1
	}
	// The receipt is the suite step's own result: its stdout ends in the
	// measurement line the script printed. No measurement file exists anywhere.
	receipt := wf.RunResult{Exit: m.Exit, Stdout: "ok  all packages\n" + measurementLine(t, m)}
	producer := &m
	if defect == "suite-missing" {
		receipt = wf.RunResult{Stdout: "ok  all packages, but the script printed no measurement\n"}
		producer = nil
	}
	receiptRaw, _ := json.Marshal(receipt)
	w := newGateWorld()
	noLedgerYet(w, "/records", "/wt", "client1")
	wftest.Set(w, bd.ListByLabel("sp:E1"), []bd.Issue{})
	files := make(codeSnapshotFiles)
	var snapshot *standaloneSnapshotScenario
	if len(snapshots) > 0 {
		snapshot = snapshots[0]
		snapshot.files = files
		snapshot.producer = producer
		if snapshot.damage == "effect" {
			facts := CodeResult{Outcome: CodeOutcome("review"), ReviewVerdict: "not-run", Sweep: codeSweepFacts(SuiteEvidence{Measurement: producer, Current: id}).Line, Measurement: producer}
			wftest.Exit(w, 1, "bash", "-c", codeSnapshotScript, "code-snapshot", "/records/run.md", snapshotCode(facts).SnapshotKey)
		}
	}
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		files.apply(e)
		if snapshot == nil || snapshot.damage == "" {
			return
		}
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		stdin, _ := e.Args["stdin"].(string)
		if len(argv) != 11 || argv[2] != codeSnapshotScript || strings.Contains(stdin, "sweep: not-run") {
			return
		}
		dir, _ := e.Args["dir"].(string)
		// The progress records are what the snapshot check reads.
		path := snapshotFixturePath(dir, filepath.Join(filepath.Dir(argv[6]), progressSidecarName))
		switch snapshot.damage {
		case "missing":
			delete(files, path)
		case "stale":
			files[path] = []byte(`{"v":1,"kind":"sweep","value":"stale"}` + "\n")
		}
	})
	// The report step wrote report.md into a clean worktree: what the finish step needs to open its menu.
	wftest.Set(w, fsx.Exists("/records/"+ReportPath), true)
	if defect == "suite-exit" || defect == "suite-exit-green" {
		suiteExit(w, 1)
	}
	stamps, frontier, checks := 0, 0, 0
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if raw, ok := files.read(d); ok {
			return raw, true
		}
		if argv, _ := json.Marshal(d.Args["argv"]); strings.Contains(string(argv), `"findings-ledger"`) ||
			strings.Contains(string(argv), `"task-coverage-tree"`) {
			return refixDefaultRead(d) // the standalone fixture has neither a ledger nor task coverage notes
		}
		var value any
		switch {
		case d.Adapter == "bd" && d.Op == "show":
			value = bd.Issue{ID: "E1", Status: bd.Open}
			if defect == "historical-root" {
				value = bd.Issue{ID: "E1", Status: bd.Closed}
			}
		case d.Adapter == "bd" && d.Op == "ready":
			value = []TaskItem{}
		case d.Adapter == "bd" && d.Op == "epic_close_eligible":
			frontier++
			if defect == "frontier" && frontier > 1 {
				value = []string{}
			} else {
				value = []string{"E1"}
			}
		case d.Adapter == "git":
			value = "base"
		case d.Adapter == "shell":
			raw, _ := json.Marshal(d.Args["argv"])
			argv := string(raw)
			result := wf.RunResult{}
			switch {
			case strings.Contains(argv, "suite-receipt.json"):
				result.Stdout = string(receiptRaw)
			case strings.Contains(argv, "suite-identity"):
				// The first observation (the review source) sees the measured tree; later
				// ones (acceptance) see whatever the defect did to it.
				checks++
				current := id
				if checks > 1 {
					switch defect {
					case "suite-stale", "review-stale":
						current.Client.Revision = "client2"
					case "engine-changed", "resume-engine-changed":
						current.Engine.Revision = "engine2"
					case "client-dirty":
						current.Client.Clean = false
					case "engine-dirty":
						current.Engine.Clean = false
					case "retarget":
						current.EngineTarget = "/other/api"
					}
				}
				encoded, _ := json.Marshal(current)
				result.Stdout = string(encoded)
				if defect == "bridge-malformed" && checks > 1 {
					result.Stdout = "not json"
				}
				if defect == "bridge-error" && checks > 1 {
					result.Exit = 1
				}
			case strings.Contains(argv, FinishBuildPath) && defect == "finish-build-red":
				result.Stdout = "build-command exit 1\n\nmain.go:1: undefined: Player"
			case strings.Contains(argv, ParkedPath) && defect == "parked-work":
				result.Stdout = `[{"id":"t2","title":"Scaffold","kind":"task-redesign","step":"ParkTasks","reason":"needs redesign","parked":true,"prior":"open"}]`
			case strings.Contains(argv, "epic-tree-beads"):
				// The report lists the epic's tree; this scenario has no beads under it.
				result.Stdout = "[]"
			case strings.Contains(argv, "review-stamp"):
				stamps++
				stampArgv := []string{}
				rawArgv, _ := json.Marshal(d.Args["argv"])
				_ = json.Unmarshal(rawArgv, &stampArgv)
				stampPath, _ := reviewStampPath(stampArgv)
				result.Stdout = stampPath + "\nold"
				if stamps > 1 && defect != "review-not-written" {
					result.Stdout = stampPath + "\nnew"
				}
				if defect == "review-missing" && stamps > 1 {
					result.Stdout = ""
				}
			}
			value = result
		default:
			return nil, false
		}
		raw, _ := json.Marshal(value)
		return raw, true
	})
	assetsRoot := skillsRootDir(t)
	params := standaloneEntryParams(t)
	params["skillVersion"] = "6.8"
	return w, params, assetsRoot
}

func standaloneScenario(t *testing.T, defect string, entry bool, snapshots ...*standaloneSnapshotScenario) (*wftest.Trace, *wftest.World) {
	t.Helper()
	w, params, assetsRoot := standaloneWorld(t, defect, snapshots...)
	var snapshot *standaloneSnapshotScenario
	if len(snapshots) > 0 {
		snapshot = snapshots[0]
	}
	def := SuperCode()
	invocation := "code"
	if !entry {
		def = codeHarnessOwner(defect == "suite-deferred", "")
		params["workdir"] = "/wt"
		invocation = ""
	}
	if defect == "unsupported-owner" {
		def = codeHarnessOwner(false, "unsupported")
		invocation = ""
	}
	_ = invocation
	review := cleanReview()
	if defect == "review-not-ready" || defect == "review-must-fix" {
		// An unresolved Blocking finding: Readiness says not ready, whatever the agent notes say.
		review.Notes = "ready"
		review.Findings = []ReviewFinding{{Severity: SeverityBlocking, Path: repoPath("a.go"), Title: "broken", Detail: "d"}}
	}
	noReview := strings.HasPrefix(defect, "suite-") && defect != "suite-stale"
	noReview = noReview || defect == "unsupported-owner" || defect == "historical-root"
	steps := []wftest.Step{wftest.Resume()}
	if !noReview && (snapshot == nil || !snapshot.pause && snapshot.damage == "") {
		steps = []wftest.Step{wftest.SubmitAt("FinalRev", review)}
	}
	if strings.HasPrefix(defect, "resume-") {
		steps = []wftest.Step{wftest.CrashAt(wf.JournalInstructionIssued), wftest.Resume(), wftest.SubmitAt("FinalRev", review)}
	}
	if entry && len(snapshots) == 0 && (defect == "" || defect == "historical-root" || defect == "resume-unchanged" || defect == "review-not-ready" || defect == "review-must-fix") {
		// A drained run is reported and handed to the finish step. A not-ready review
		// first asks fix round or menu: the scenario answers menu. The finish step
		// then stops at its reserved menu.
		if defect == "review-not-ready" || defect == "review-must-fix" {
			steps = append(steps, wftest.AnswerAt("FixGate", "menu"))
			// The review's finding is in the ledger (FinalRev's merge): Finish's
			// ledger exit escalates it, and the human keeps and files it.
			steps = append(steps, wftest.AnswerAt("finish/FindingDecision", string(findingKeepAndFile)))
		}
	}
	tr := wftest.New(def, wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	return tr, w
}

func TestStandaloneCodeAcceptedRootStaysOpenRuntime(t *testing.T) {
	t.Parallel()
	for _, entry := range []bool{true, false} {
		for _, defect := range []string{"", "resume-unchanged"} {
			tr, w := standaloneScenario(t, defect, entry)
			// The entry's drained exit goes on to the report step and stops at the finish menu; the harness ends drained.
			if entry && !atMenu(tr) || !entry && tr.Terminal() != "harnessDrained" || !entry && routeHas(tr, "ReportEntry") {
				t.Fatalf("accepted root did not drain: terminal %q route %v", tr.Terminal(), tr.Route())
			}
			count := 0
			for _, e := range wftest.Applied(w) {
				if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
					count++
				}
			}
			// Acceptance is the human's: no root close before the finish menu.
			if count != 0 {
				t.Fatalf("root closes=%d before the finish menu, want none", count)
			}
			id := SuiteIdentity{Available: true, Client: SuiteRepository{Root: "/client", Revision: "client1", Clean: true}, Engine: SuiteRepository{Root: "/engine", Revision: "engine1", Clean: true}, EngineTarget: "/engine/api", ArtifactDirectory: "/client/docs/superpowers/runs/s1"}
			measurement := &SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Status: "pass", Exit: 0, Tip: "client1", DurationMs: 4200}
			const sweepLine = "client1 — PASS — command: go test ./..."
			settled := false
			for _, rec := range records(tr, wf.JournalChildSettled) {
				var child wf.ChildSettledData
				if err := json.Unmarshal(rec.Data, &child); err != nil {
					t.Fatal(err)
				}
				var result CodeResult
				if err := tr.DecodeValue(child.Result, &result); err != nil {
					t.Fatal(err)
				}
				settled = true
				if result.Sweep != sweepLine || !reflect.DeepEqual(result.Measurement, measurement) {
					t.Errorf("standalone result lost measured evidence: %+v", result)
				}
			}
			if !settled {
				t.Error("missing settled standalone Code result")
			}
			snapshot := ""
			for _, e := range wftest.Applied(w) {
				var args struct {
					Argv []string `json:"argv"`
				}
				raw, _ := json.Marshal(e.Args)
				if err := json.Unmarshal(raw, &args); err != nil {
					t.Fatal(err)
				}
				if len(args.Argv) > 5 && args.Argv[2] == codeSnapshotScript {
					snapshot, _ = e.Args["stdin"].(string)
				}
			}
			if !strings.Contains(snapshot, "  sweep: "+sweepLine+" — evidence: "+evidenceFile) {
				t.Errorf("drained snapshot lost measured sweep: %q", snapshot)
			}
		}
	}
}

func TestStandaloneCodeRejectsIncompleteEvidence(t *testing.T) {
	t.Parallel()
	for _, defect := range []string{"review-missing", "review-not-written", "review-stale", "suite-command", "suite-missing", "suite-unavailable", "suite-invalid", "suite-failed", "suite-exit", "suite-stale", "engine-changed", "resume-engine-changed", "client-dirty", "engine-dirty", "retarget", "bridge-malformed", "bridge-error", "frontier", "suite-deferred", "unsupported-owner"} {
		t.Run(defect, func(t *testing.T) {
			tr, w := standaloneScenario(t, defect, defect != "suite-deferred" && defect != "unsupported-owner")
			if tr.Terminal() != "Blocked" && tr.Terminal() != "harnessBlocked" {
				t.Fatalf("incomplete evidence succeeded: %v", tr.Route())
			}
			for _, e := range wftest.Applied(w) {
				if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
					t.Fatalf("incomplete evidence closed root: %+v", e)
				}
			}
		})
	}
}

func TestStandaloneCodeAcceptanceUsesRealPairEvidence(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"unchanged", "unlinked", "run-dir-commit", "engine-commit", "client-commit", "engine-dirty", "client-dirty", "retarget", "not-ready"} {
		t.Run(mutation, func(t *testing.T) {
			var client, engine *scriptRepo
			if mutation == "unlinked" {
				client = newScriptRepo(t)
			} else {
				client, engine = linkedSuiteRepo(t)
			}
			client.commit("E1-plan.md", "# Plan\n")
			workspaceScript, err := filepath.Abs("../../skills/subagent-driven-development/scripts/sdd-workspace")
			if err != nil {
				t.Fatal(err)
			}
			initialize := exec.Command("bash", workspaceScript, "E1-plan.md")
			initialize.Dir = client.dir
			if out, err := initialize.CombinedOutput(); err != nil {
				t.Fatalf("workspace initialization: %v: %s", err, out)
			}
			if rc, out := client.suite(SuiteFlags{}, "true"); rc != 0 {
				t.Fatalf("suite %d: %s", rc, out)
			}
			check := client.evidence()
			if !check.Green() {
				t.Fatalf("initial evidence %+v", check)
			}
			path := filepath.Join(client.dir, ".superpowers/sdd/E1-plan/final-review-code.md")
			prevStamp := exec.Command("bash", "-c", codeReviewStampScript, "stamp", path)
			prevStamp.Dir = client.dir
			prevOut, err := prevStamp.Output()
			if err != nil {
				t.Fatal(err)
			}
			previous := string(prevOut)
			source := codeReviewSource{Valid: true, Identity: check.Current, Path: path, Previous: previous}
			verdict := "ready"
			if mutation == "not-ready" {
				verdict = "not ready (missing requirement)"
			}
			client.write(strings.TrimPrefix(path, client.dir+"/"), "## Verdict\n"+verdict+"\n## Must fix before landing\n- none\n## Untested scope\n- none\n## Deferred OK\n- none\n")
			switch mutation {
			case "run-dir-commit":
				// No successor rule: records live outside the tree, so this is a new tree.
				client.commit(scriptRunDir+"/review-context.md", "generated artifact\n")
			case "engine-commit":
				engine.commit("other.go", "package other\n")
			case "client-commit":
				client.commit("other.go", "package other\n")
			case "engine-dirty":
				engine.write("a.go", "package changed\n")
			case "client-dirty":
				client.write("a.go", "package changed\n")
			case "retarget":
				other := &scriptRepo{t: t, dir: filepath.Join(t.TempDir(), "clone")}
				engine.git("clone", "-q", engine.dir, other.dir)
				if err := os.Remove(filepath.Join(client.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other.dir, filepath.Join(client.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
			}
			latest := client.evidence()
			stampCommand := exec.Command("bash", "-c", codeReviewStampScript, "stamp", path)
			stampCommand.Dir = client.dir
			stamp, err := stampCommand.Output()
			if err != nil {
				t.Fatal(err)
			}
			review := cleanReview()
			if mutation == "not-ready" {
				review.Findings = []ReviewFinding{{Severity: SeverityBlocking, Path: repoPath("a.go"), Title: "missing requirement", Detail: "d"}}
			}
			computed := ComputeReadiness(ReadinessSources{Review: review, Suite: SuiteGreenFrom(latest), NoCollection: true})
			got := acceptStandaloneCode(source, computed, latest, wf.RunResult{Stdout: string(stamp)})
			want := mutation == "unchanged" || mutation == "unlinked"
			if got != want {
				t.Fatalf("accepted=%v want %v; evidence %+v", got, want, latest)
			}
		})
	}
}

func TestStandaloneMeasurementFactsPersistBeforeRouting(t *testing.T) {
	t.Parallel()
	for _, defect := range []string{"suite-failed", "suite-exit", "suite-exit-green", "suite-invalid", "suite-unavailable", "suite-missing"} {
		t.Run(defect, func(t *testing.T) {
			snapshot := &standaloneSnapshotScenario{}
			tr, w := standaloneScenario(t, defect, true, snapshot)
			if tr.Terminal() != "Blocked" {
				t.Fatalf("terminal=%s route=%v", tr.Terminal(), tr.Route())
			}
			found := false
			for _, record := range records(tr, wf.JournalChildSettled) {
				var child wf.ChildSettledData
				_ = json.Unmarshal(record.Data, &child)
				var result CodeResult
				_ = tr.DecodeValue(child.Result, &result)
				if result.EpicID != "E1" {
					continue
				}
				found = true
				if !reflect.DeepEqual(result.Measurement, snapshot.producer) {
					t.Errorf("lost producer facts: result=%+v producer=%+v", result, snapshot.producer)
				}
				if result.ReviewVerdict != "not-run" || result.Sweep == "not-run" {
					t.Errorf("untruthful terminal: %+v", result)
				}
			}
			if !found {
				t.Error("missing Code result")
			}
			assertStandaloneSnapshotEvidence(t, snapshot)
			for _, effect := range wftest.Applied(w) {
				if effect.Adapter == "bd" && effect.Op == "close" && effect.Args["id"] == "E1" {
					t.Error("unsuccessful suite closed root")
				}
			}
		})
	}
}

func assertStandaloneSnapshotEvidence(t *testing.T, snapshot *standaloneSnapshotScenario) {
	t.Helper()
	encoded, _ := json.Marshal(snapshot.producer)
	run, ledger := false, false
	var evidence []byte
	for path, data := range snapshot.files {
		if strings.HasSuffix(path, "/"+evidenceFile) {
			evidence = data
		}
	}
	if snapshot.producer == nil {
		if evidence != nil {
			t.Errorf("evidence file invented producer facts: %s", evidence)
		}
	} else if strings.TrimSpace(string(evidence)) != hex.EncodeToString(encoded) {
		t.Errorf("evidence file lost structured producer facts: %s", evidence)
	}
	for path, data := range snapshot.files {
		if !strings.HasSuffix(path, "/run.md") && !strings.HasSuffix(path, "/progress.md") {
			continue
		}
		if strings.Contains(string(data), "evidence-hex") || strings.Contains(string(data), hex.EncodeToString(encoded)) {
			t.Errorf("%s carries the evidence blob: %s", path, data)
		}
		if snapshot.producer != nil && !strings.Contains(string(data), "evidence: "+evidenceFile) {
			t.Errorf("%s lacks the evidence pointer: %s", path, data)
		}
		if strings.HasSuffix(path, "/run.md") {
			run = true
			if !strings.Contains(string(data), "review: not-run") {
				t.Errorf("stale review in %s", data)
			}
		} else {
			ledger = true
		}
	}
	if !run || !ledger {
		t.Errorf("missing durable files: run=%t ledger=%t", run, ledger)
	}
}

func TestStandaloneFinalReviewSeesMeasuredSnapshot(t *testing.T) {
	t.Parallel()
	for _, entry := range []bool{false, true} {
		t.Run(fmt.Sprint(entry), func(t *testing.T) {
			// The ready set is empty: this is also the no-task standalone route.
			snapshot := &standaloneSnapshotScenario{pause: true}
			tr, _ := standaloneScenario(t, "", entry, snapshot)
			issued := false
			for _, record := range records(tr, wf.JournalInstructionIssued) {
				if record.State == "FinalRev" {
					issued = true
					if !strings.Contains(issuedAt(t, record).Prompt, "/records/sdd/E1-plan/progress.md") {
						t.Error("review lacks real progress path")
					}
				}
			}
			if !issued {
				t.Fatalf("review not dispatched: %v", tr.Route())
			}
			// Resume pauses at the review instruction, before submission or terminal
			// writes, so these are exactly the writer's files at review entry.
			assertStandaloneSnapshotEvidence(t, snapshot)
		})
	}
}

func TestStandaloneFinalReviewRejectsBrokenMeasuredSnapshot(t *testing.T) {
	t.Parallel()
	for _, damage := range []string{"missing", "stale", "effect"} {
		t.Run(damage, func(t *testing.T) {
			tr, w := standaloneScenario(t, "", true, &standaloneSnapshotScenario{damage: damage})
			if tr.Terminal() != "Outage" {
				t.Errorf("terminal=%s route=%v", tr.Terminal(), tr.Route())
			}
			for _, record := range records(tr, wf.JournalInstructionIssued) {
				if record.State == "FinalRev" {
					t.Error("review dispatched with broken measured snapshot")
				}
			}
			for _, effect := range wftest.Applied(w) {
				if effect.Adapter == "bd" && effect.Op == "close" && effect.Args["id"] == "E1" {
					t.Error("broken snapshot closed root")
				}
			}
		})
	}
}

// standaloneSettled is the CodeResult the standalone Code child settled with.
func standaloneSettled(t *testing.T, tr *wftest.Trace) CodeResult {
	t.Helper()
	for _, rec := range records(tr, wf.JournalChildSettled) {
		var child wf.ChildSettledData
		if err := json.Unmarshal(rec.Data, &child); err != nil {
			t.Fatal(err)
		}
		var result CodeResult
		if err := tr.DecodeValue(child.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.EpicID == "E1" {
			return result
		}
	}
	t.Fatalf("no settled standalone Code result: %v", tr.Route())
	return CodeResult{}
}

func appliedSnapshot(t *testing.T, w *wftest.World) string {
	t.Helper()
	snapshot := ""
	for _, e := range wftest.Applied(w) {
		raw, _ := json.Marshal(e.Args)
		var args struct {
			Argv []string `json:"argv"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			t.Fatal(err)
		}
		if len(args.Argv) > 5 && args.Argv[2] == codeSnapshotScript {
			snapshot, _ = e.Args["stdin"].(string)
		}
	}
	return snapshot
}

// D4 row: valid provenance, readiness not ready -> CodeDrained, ready false,
// reasons and open findings in CodeResult, epic left open.
func TestStandaloneNotReadyDrainsWithReadiness(t *testing.T) {
	t.Parallel()
	for _, defect := range []string{"review-not-ready", "review-must-fix"} {
		t.Run(defect, func(t *testing.T) {
			tr, w := standaloneScenario(t, defect, true)
			if !routeHas(tr, "CodeDrained") || !routeHas(tr, "FixGate") || routeHas(tr, "Blocked") || !atMenu(tr) {
				t.Fatalf("a review finding did not end at the finish menu: terminal %q route %v", tr.Terminal(), tr.Route())
			}
			for _, e := range wftest.Applied(w) {
				if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
					t.Fatalf("not-ready run closed the epic: %+v", e)
				}
			}
			result := standaloneSettled(t, tr)
			if result.Outcome != CodeDrainedOutcome || result.ReviewResult == nil {
				t.Fatalf("drained result lost the review: %+v", result)
			}
			r := result.ReviewResult
			if r.Ready || len(r.ReadyReasons) == 0 || !strings.Contains(strings.Join(r.ReadyReasons, ";"), "broken") {
				t.Errorf("readiness reasons: %+v", r)
			}
			if len(r.Findings) != 1 || r.Findings[0].Title != "broken" {
				t.Errorf("open findings: %+v", r.Findings)
			}
			if r.Acceptance.State != AcceptancePending {
				t.Errorf("standalone readiness was computed without a finish menu: %+v", r.Acceptance)
			}
			want := verdictText(*r)
			if !strings.HasPrefix(want, "not ready (") || result.ReviewVerdict != want {
				t.Errorf("ReviewVerdict=%q want %q", result.ReviewVerdict, want)
			}
			if got := appliedSnapshot(t, w); !strings.Contains(got, "  review: "+want+"\n") {
				t.Errorf("snapshot review line %q lacks %q", got, want)
			}
		})
	}
}

// A ready standalone drain reports the computed verdict, not the archive's.
func TestStandaloneReadyDrainCarriesReadiness(t *testing.T) {
	t.Parallel()
	tr, w := standaloneScenario(t, "", true)
	result := standaloneSettled(t, tr)
	if result.ReviewResult == nil || !result.ReviewResult.Ready || result.ReviewVerdict != "ready" {
		t.Fatalf("ready drain: %+v", result)
	}
	if result.ReviewResult.Acceptance.State != AcceptancePending {
		t.Errorf("acceptance: %+v", result.ReviewResult.Acceptance)
	}
	if got := appliedSnapshot(t, w); !strings.Contains(got, "  review: ready\n") {
		t.Errorf("snapshot: %q", got)
	}
}

// Stale suite evidence: the exit is evidence, not a verdict, and the snapshot
// still carries the computed not-ready verdict and its reason.
func TestStandaloneStaleSuiteVerdictIsComputedReadiness(t *testing.T) {
	t.Parallel()
	tr, w := standaloneScenario(t, "suite-stale", true)
	if tr.Terminal() != "Blocked" {
		t.Fatalf("stale suite: %v", tr.Route())
	}
	result := standaloneSettled(t, tr)
	if result.ReviewResult == nil || result.ReviewResult.Ready {
		t.Fatalf("stale suite computed ready: %+v", result)
	}
	if !strings.HasPrefix(result.ReviewVerdict, "not ready (") || !strings.Contains(result.ReviewVerdict, "suite") || result.ReviewVerdict != verdictText(*result.ReviewResult) {
		t.Errorf("ReviewVerdict=%q", result.ReviewVerdict)
	}
	if got := appliedSnapshot(t, w); !strings.Contains(got, "  review: "+result.ReviewVerdict+"\n") {
		t.Errorf("snapshot: %q", got)
	}
}

// D4 row: valid provenance, ready, epic not close-eligible -> CodeBlocked.
func TestStandaloneReadyButNotCloseEligibleBlocks(t *testing.T) {
	t.Parallel()
	tr, w := standaloneScenario(t, "frontier", true)
	if tr.Terminal() != "Blocked" {
		t.Fatalf("not close-eligible: %v", tr.Route())
	}
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
			t.Fatalf("closed a non-eligible epic: %+v", e)
		}
	}
}

// Spec Test 6 / D4 criterion: StandaloneAcceptance's only verdict case
// (not-ready) never targets a blocked state; the evidence and unavailable
// routes are the only edges into it, excluded by name.
func TestStandaloneAcceptanceExitTable(t *testing.T) {
	t.Parallel()
	pinClaudeHarness(t)
	code := findDef(t, wf.Inspect(SuperCode()), "super-code")
	gate := findState(t, code, "StandaloneAcceptance")
	rows := map[string]struct{ to, label string }{
		"accepted":                    {"DrainedSnapshot", "eligible: root closes at the finish menu's merge or pr"},
		"not-ready":                   {"DrainedSnapshot", "review not ready: findings go to the finish menu, epic left open"},
		"evidence":                    {"BlockedSnapshot", "standalone review provenance invalid"},
		"evidence-not-close-eligible": {"BlockedSnapshot", "epic not close-eligible after a ready review"},
	}
	if len(gate.Cases.Cases) != len(rows) {
		t.Fatalf("cases %v", gate.Cases.Cases)
	}
	for value, want := range rows {
		e := invCaseEdge(t, gate, value)
		if e.To != want.to || e.Label != want.label {
			t.Errorf("%s -> %s %q, want %s %q", value, e.To, e.Label, want.to, want.label)
		}
	}
	allowed := map[string]bool{
		"standalone review provenance invalid":         true,
		"epic not close-eligible after a ready review": true,
		"standalone acceptance unavailable":            true,
	}
	for _, e := range gate.Edges {
		if e.To == "BlockedSnapshot" && !allowed[e.Label] {
			t.Errorf("verdict-keyed edge %q targets Blocked", e.Label)
		}
		if strings.Contains(e.Label, "incomplete") {
			t.Errorf("deleted route survives: %q", e.Label)
		}
	}
	if !slices.ContainsFunc(gate.Edges, func(e wf.EdgeView) bool {
		return e.Label == "standalone acceptance unavailable" && e.To == "BlockedSnapshot"
	}) {
		t.Errorf("unavailable retry lost: %v", edgeLabels(gate))
	}
}

// spw-x5r review round 2, item 1: standalone acceptance computes readiness
// from the same facts as the super-auto parent: a red finish build, or a
// parked work task, is not ready, whatever the review says.
func TestStandaloneReadinessSeesFinishBuildAndParkedWork(t *testing.T) {
	t.Parallel()
	for defect, reason := range map[string]string{"finish-build-red": "red on the integration branch", "parked-work": "work task parked: t2"} {
		t.Run(defect, func(t *testing.T) {
			tr, _ := standaloneScenario(t, defect, true)
			var got *FinalReview
			for _, r := range tr.Journal() {
				if r.Kind != wf.JournalAccepted || !strings.HasSuffix(r.Instance+"/"+r.State, "StandaloneAcceptance") {
					continue
				}
				var acc struct{ Output codeAcceptance }
				if json.Unmarshal(r.Data, &acc) == nil && acc.Output.Review != nil {
					got = acc.Output.Review
				}
			}
			if got == nil {
				t.Fatalf("StandaloneAcceptance never computed a review (route %v)", tr.Route())
			}
			if got.Ready || !strings.Contains(strings.Join(got.ReadyReasons, ";"), reason) {
				t.Errorf("ready %v reasons %q, want not ready naming %q", got.Ready, got.ReadyReasons, reason)
			}
		})
	}
}
