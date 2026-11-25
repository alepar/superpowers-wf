package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// r17-terra, journal seq 2649. Keep the accepted legacy verdict intact so the
// contrast exercises the Triage protocol rather than parsing its prose.
const r17LegacyEscalation = `{"verdict":"ESCALATE","detail":"Decide which guarantee takes priority if terminal output permanently stalls: bounded exit, or confirmed restoration of the cursor and alternate screen. The requested clean exit and restoration on q or Ctrl-C and the five-minute runtime are original requirements; the design additionally requires bounded exit even on a stalled write. A terminal that cannot accept output cannot receive restoration sequences, and the selected tcell interface exposes synchronous output and cleanup, so the two guarantees cannot both be assured in that condition. Please define the failure behavior for that case so implementation and review can proceed."}`

func TestTriageRequirementConflictRoutesBeforeRefixAndPark(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		detail       string
		conflict     any
		wantConflict bool
	}{
		{name: "legacy", detail: r17LegacyEscalation},
		{
			name:   "ordinary missing capability",
			detail: `{"verdict":"ESCALATE","detail":"B1 and R12 apply on a responsive terminal. Both can be met, but the CLI producer is missing."}`,
		},
		{
			name:   "same condition incompatible",
			detail: r17LegacyEscalation,
			conflict: map[string]any{
				"requirements": []map[string]string{
					{"ref": "B3", "guarantee": "Restore the cursor and alternate screen before returning"},
					{"ref": "R12", "guarantee": "Return on time even when output never accepts bytes"},
				},
				"condition":             "Terminal output permanently stalls",
				"directCheck":           "A terminal that accepts no bytes cannot receive restoration sequences. Output and cleanup in the selected interface both write synchronously to it.",
				"supportedCondition":    "Terminal output accepts restoration writes",
				"exceptionalLimitation": "A permanently stalled output cannot guarantee confirmed display restoration before exit",
				"finishProducers":       []map[string]string{{"check": "build", "task": "t2"}, {"check": "smoke", "task": "t2"}},
			},
			wantConflict: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var verdict map[string]any
			if err := json.Unmarshal([]byte(tc.detail), &verdict); err != nil {
				t.Fatal(err)
			}
			if tc.conflict != nil {
				verdict["requirementConflict"] = tc.conflict
			}
			world := newGateWorld()
			tracker := newTracker(world, trackedBead{ID: "t1"}, trackedBead{ID: "t2"}, trackedBead{ID: "t3", BlockedBy: "t2"})
			tracker.liveTree, tracker.blockersHold = true, true
			blocked := script(exhaust(2, wftest.SubmitAt("Implement", codeImplOut{})),
				wftest.SubmitAt("Triage", verdict))
			steps := script(taskScript(headH1), blocked)
			if !tc.wantConflict {
				for range RefixRoundCap {
					steps = append(steps, blocked...)
				}
				steps = append(steps, finishScript()...)
			}
			trace := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}),
				wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)),
				wftest.WithWorld(withNoLedger(world)), wftest.WithTB(t)).Run(steps...)
			var parked int
			for _, effect := range wftest.Applied(world) {
				if strings.HasPrefix(effect.KeyID(), "park/") {
					parked++
				}
			}
			if tc.wantConflict {
				if len(tracker.refixed) != 0 || parked != 0 || routeVisits(trace, "ResolveRequirementConflict") != 1 {
					t.Errorf("want one conflict resolution without re-fix or parking: refixed=%v, parked=%d, route=%v",
						tracker.refixed, parked, trace.Route())
				}
			} else if len(tracker.refixed) != RefixRoundCap || parked != 2 || routeVisits(trace, "ResolveRequirementConflict") != 0 {
				t.Errorf("want ordinary re-fix and parking: refixed=%v, parked=%d, route=%v",
					tracker.refixed, parked, trace.Route())
			}
		})
	}
}

func TestRequirementConflictCanonicalPairBudget(t *testing.T) {
	t.Parallel()
	spec := "## Requirement baseline\n### Requirements\n- B1 · Timing\n- B3 · Restoration\n"
	coverage := "R12 [design: B1] Timing under load\nR4 [human: B3] Restore display\n"
	refs := conflictAuthorities(spec, coverage, "")
	pair, err := refs.pair([]conflictGuarantee{{Ref: "R12"}, {Ref: "B3"}})
	if err != nil {
		t.Fatal(err)
	}
	if pair != [2]conflictAuthority{{ID: "B1", Source: "human"}, {ID: "B3", Source: "human"}} {
		t.Fatalf("canonical pair %+v", pair)
	}
	refreshed := conflictAuthorities(spec, "R99 [design: B3] Recover display\n", "")
	reversed, err := refreshed.pair([]conflictGuarantee{{Ref: "R99"}, {Ref: "B1"}})
	if err != nil {
		t.Fatal(err)
	}
	if reversed != pair || conflictIdentity("epic", reversed, "") != conflictIdentity("epic", pair, "") {
		t.Fatalf("reversed and refreshed alias changed conflict: pair %v, refreshed %v", pair, reversed)
	}
	if _, err := refs.pair([]conflictGuarantee{{Ref: "R12"}, {Ref: "B1"}}); err == nil {
		t.Fatal("two aliases of one canonical requirement were admitted")
	}
}

func TestRequirementConflictAmendsOnceAndRedispatchesVerifiedBriefs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		verified bool
		attended bool
	}{
		{name: "verified", verified: true},
		{name: "missing positive receipt"},
		{name: "attended direction", attended: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world := newGateWorld()
			tracker := newTracker(world, trackedBead{ID: "t1"}, trackedBead{ID: "t2"}, trackedBead{ID: "t3", BlockedBy: "t2"})
			tracker.liveTree = true
			params := harnessParams(t)
			const spec = "## Requirement baseline\n### Requirements\n- B1 · Scheduled exit\n- B3 · Restore terminal\n"
			const canon = "R12 [design: B1] Scheduled exit in a permanent stall\n"
			tracker.extraRead = func(desc wf.ObservationDesc) (json.RawMessage, bool) {
				var result shell.Result
				switch {
				case isArgvRead(desc, conflictSourcesScript):
					result.Stdout = strings.Join([]string{headH1, spec, canon, "", "", ""}, "\x00")
				case isArgvRead(desc, gateTreeScript):
					result.Stdout = `{"root":"E1","os":"linux","arch":"amd64","network":"available","tree":[{"id":"E1","issue_type":"epic","status":"open"},{"id":"t2","issue_type":"task","status":"open","parent":"E1"},{"id":"t3","issue_type":"task","status":"open","parent":"E1","dependencies":[{"type":"blocks","depends_on_id":"t2"}]}]}`
				default:
					return nil, false
				}
				raw, _ := json.Marshal(result)
				return raw, true
			}
			read := requirementConflict{Requirements: []conflictGuarantee{
				{Ref: "B3", Guarantee: "restore display before returning"}, {Ref: "R12", Guarantee: "return on time"}},
				Condition: "permanent stall", DirectCheck: "restoration requires writes to the output that accepts zero bytes",
				SupportedCondition: "responsive output", ExceptionalLimitation: "display restoration may be unconfirmed if output never returns",
				FinishProducers: []conflictFinishProducer{{Check: "build", Task: "t2"}, {Check: "smoke", Task: "t2"}}, AffectedTasks: []string{"t3"}}
			steps := script(taskScript(headH1), exhaust(2, wftest.SubmitAt("Implement", codeImplOut{})),
				wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate, RequirementConflict: &read}))
			if tc.attended {
				steps = append(steps, wftest.AnswerAt("RequirementConflictDecision", string(conflictDirection)))
			} else {
				steps = append(steps, wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Applied, Base: headH1, Head: headH2, ConflictVerified: tc.verified}))
			}
			if tc.verified {
				steps = append(steps, wftest.SubmitAt("RederiveConflictTasks", conflictBriefs{Revision: headH2,
					Tasks: []conflictTaskBrief{{Task: "t2", Description: "Apply the accepted ordinary-conditions reading"},
						{Task: "t3", Description: "Exercise the verified guarantees through the CLI", WaitsFor: []string{"t2"}}},
				}))
				steps = append(steps, taskScript(headH2)...)
				steps = append(steps, taskScript(headH3)...)
				steps = append(steps, finishScript()...)
			}
			trace := wftest.New(codeHarnessChild(false, "caller", buildCodeWithRedesign(false, fakeRedesign())),
				wftest.WithOptions(Options{Autonomous: !tc.attended}), wftest.WithAssets(skillsRootDir(t)),
				wftest.WithParams(params), wftest.WithWorld(withNoLedger(world)), wftest.WithTB(t)).Run(steps...)
			if tc.attended {
				if trace.Terminal() != "harnessBlocked" || routeVisits(trace, "RecordRequirementConflictDirection") != 1 || routeVisits(trace, "AmendRequirementConflict") != 0 {
					t.Fatalf("the reserved direction answer released an amendment: route %v", trace.Route())
				}
				return
			}
			if routeVisits(trace, "AmendRequirementConflict") != 1 || routeVisits(trace, "RefixPlan") != 0 || routeVisits(trace, "ParkTasks") != 0 {
				t.Fatalf("want one amendment ahead of ordinary repair, route %v", trace.Route())
			}
			if tc.verified {
				if trace.Terminal() != "harnessDrained" || routeVisits(trace, "ConflictTasksRewired") != 1 || !tracker.closed["t2"] || !tracker.closed["t3"] {
					t.Fatalf("verified briefs not rewired and landed, route %v", trace.Route())
				}
				var rewrites []string
				for _, effect := range wftest.Applied(world) {
					if strings.HasPrefix(effect.KeyID(), "requirement-conflict-brief/") {
						rewrites = append(rewrites, effect.KeyID()[strings.LastIndex(effect.KeyID(), "/")+1:])
					}
				}
				if !slices.Equal(rewrites, []string{"t2", "t3"}) {
					t.Fatalf("want same two tracker IDs rewritten, saw %v", rewrites)
				}
			} else if trace.Terminal() != "harnessBlocked" || routeVisits(trace, "RederiveConflictTasks") != 0 || tracker.closed["t2"] || tracker.closed["t3"] {
				t.Fatalf("unverified amendment released work: terminal %q, route %v", trace.Terminal(), trace.Route())
			}
		})
	}
}

func TestRequirementConflictBudgetSurvivesNewRevisionAndParaphrase(t *testing.T) {
	t.Parallel()
	const spec = "## Requirement baseline\n### Requirements\n- B1 · Scheduled exit\n- B3 · Restore terminal\n"
	report := reportedRequirementConflict{TaskID: "t2", requirementConflict: requirementConflict{
		Requirements: []conflictGuarantee{{Ref: "R12", Guarantee: "finish on time"}, {Ref: "B3", Guarantee: "restore the display"}},
		Condition:    "permanent output stall", DirectCheck: "zero bytes accepted", FinishProducers: []conflictFinishProducer{{Check: "smoke", Task: "t2"}}}}
	input := func(rev, canon, history string) shell.Result {
		return shell.Result{Stdout: strings.Join([]string{rev, spec, canon, "", history, ""}, "\x00")}
	}
	decision, err := resolveConflictDecision("E1", []reportedRequirementConflict{report}, input(headH1, "R12 [design: B1] Time\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	decision.Head, decision.Disposition = headH2, "verified"
	raw, err := json.Marshal(map[string]any{"id": decision.Amendment.ID + "-settled", "record": decision})
	if err != nil {
		t.Fatal(err)
	}
	report.TaskID = "t2-successor"
	report.Condition = "output never becomes writable"
	report.Requirements = []conflictGuarantee{{Ref: "R53", Guarantee: "restore before quitting"}, {Ref: "B1", Guarantee: "honor deadline"}}
	_, err = resolveConflictDecision("E1", []reportedRequirementConflict{report}, input(headH3, "R53 [human: B3] Terminal recovery\n", string(raw)))
	if err == nil || !strings.Contains(err.Error(), "already spent") {
		t.Fatalf("refreshed attestation got a second amendment: %v", err)
	}
}

func TestRequirementConflictWiresExistingFinishRepairs(t *testing.T) {
	t.Parallel()
	const epic = "E1"
	check := func(id, title string) gateBead {
		return gateBead{ID: id, Parent: epic, Status: "open", Title: title, Labels: []string{keptKeyLabel(issueKeyID("sp:"+epic, title))}}
	}
	tree := gateTree{Root: epic, Beads: []gateBead{
		check("build-repair", finishBuildTitle+" (1)"), check("smoke-repair", finishSmokeTitle+" (2)"),
		{ID: "manual", Parent: epic, Status: "open", Title: finishSmokeTitle + " (2)"},
	}}
	decision := conflictDecision{Epic: epic, Amendment: ConflictAmendment{ID: "rc-1"}, Reports: []reportedRequirementConflict{
		{TaskID: "cli", requirementConflict: requirementConflict{FinishProducers: []conflictFinishProducer{{Check: "build", Task: "cli"}, {Check: "smoke", Task: "cli"}}}},
	}}
	effects := conflictRepairDependencies(tree, decision)
	if len(effects) != 2 || effects[0].(wf.ExternalEffect).KeyID() != "requirement-conflict-finish-producer/rc-1/build-repair/cli" ||
		effects[1].(wf.ExternalEffect).KeyID() != "requirement-conflict-finish-producer/rc-1/smoke-repair/cli" {
		t.Fatalf("want the two original repairs and no new tasks: %v", effects)
	}
}

func TestRequirementConflictFinishNeedsReachableProducerCommit(t *testing.T) {
	t.Parallel()
	repo := preflightReadyRepo(t, "integration")
	git := &gitTaskRun{t: t}
	git.git(repo, "switch", "-q", "-c", "candidate")
	git.git(repo, "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "CLI producer")
	producer := git.git(repo, "rev-parse", "HEAD")
	git.git(repo, "switch", "-q", "integration")
	records := t.TempDir()
	history := filepath.Join(records, conflictHistoryPath)
	landings := filepath.Join(records, conflictLandingsPath)
	write := func(path string, record any) {
		raw, err := json.Marshal(map[string]any{"id": "fixture-record", "record": record})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(history, conflictDecision{Epic: "E1", Amendment: ConflictAmendment{ID: "rc-fixture"}, Reports: []reportedRequirementConflict{{
		TaskID: "cli", requirementConflict: requirementConflict{FinishProducers: []conflictFinishProducer{{Check: "build", Task: "cli"}, {Check: "smoke", Task: "cli"}}},
	}}})
	waiting := func(want string) {
		t.Helper()
		cmd := exec.Command("bash", "-c", finishConflictProducersScript, "finish-conflict-producers", history, landings, "E1")
		cmd.Dir = repo
		got, err := cmd.CombinedOutput()
		if err != nil || string(got) != want {
			t.Fatalf("finish prerequisites: stdout %q, want %q, error %v", got, want, err)
		}
	}
	waiting("build\tcli\nsmoke\tcli\n")
	write(landings, conflictLanding{Task: "cli", Head: producer})
	waiting("build\tcli\nsmoke\tcli\n")
	git.git(repo, "merge", "-q", "--ff-only", "candidate")
	waiting("")
}

func TestRequirementConflictHoldSurvivesFreshCodeInvocation(t *testing.T) {
	t.Parallel()
	world := newGateWorld()
	tracker := newTracker(world, trackedBead{ID: "t2"}, trackedBead{ID: "t3", BlockedBy: "t2"})
	hold := conflictDecision{
		Epic: "E1", Base: headH1, Disposition: "started",
		Amendment: ConflictAmendment{ID: "rc-pending", CanonicalRefs: []string{"B1", "B3"}, AffectedTasks: []string{"t2", "t3"}},
	}
	raw, err := json.Marshal(map[string]any{"id": "rc-pending-started", "record": hold})
	if err != nil {
		t.Fatal(err)
	}
	tracker.extraRead = func(d wf.ObservationDesc) (json.RawMessage, bool) {
		var argv []string
		a, _ := json.Marshal(d.Args["argv"])
		_ = json.Unmarshal(a, &argv)
		if !slices.Contains(argv, "requirement-conflicts") {
			return nil, false
		}
		result, _ := json.Marshal(shell.Result{Stdout: string(raw) + "\n"})
		return result, true
	}
	trace := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}),
		wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)),
		wftest.WithWorld(withNoLedger(world)), wftest.WithTB(t)).Run(wftest.Resume())
	if trace.Terminal() != "harnessBlocked" || routeHas(trace, "ReadyProbe") || routeHas(trace, "Implement") {
		t.Fatalf("fresh code launched work with pending verification: terminal %q, route %v", trace.Terminal(), trace.Route())
	}
}

func TestRequirementConflictRewireRemovesObsoletePrerequisiteAndReplacesProducer(t *testing.T) {
	t.Parallel()
	var proposal conflictBriefs
	data := `{"revision":"` + headH2 + `","tasks":[
		{"task":"old","replacement":"new","description":"Deliver the CLI on the verified reading"},
		{"task":"test","description":"Invoke the amended CLI","waitsFor":["new"],"removePrerequisites":["obsolete"]}
	]}`
	if err := json.Unmarshal([]byte(data), &proposal); err != nil {
		t.Fatal(err)
	}
	tree := gateTree{Root: "E1", Beads: []gateBead{
		{ID: "old", Parent: "E1", Type: "task", Status: "open"},
		{ID: "new", Parent: "E1", Type: "task", Status: "open"},
		{ID: "obsolete", Parent: "E1", Type: "task", Status: "open"},
		{ID: "test", Parent: "E1", Type: "task", Status: "open", Blocks: []string{"old", "obsolete"}},
	}}
	d := conflictDecision{
		Head:      headH2,
		Amendment: ConflictAmendment{ID: "rc-1", AffectedTasks: []string{"old", "test"}},
		Reports: []reportedRequirementConflict{{TaskID: "test", requirementConflict: requirementConflict{
			FinishProducers: []conflictFinishProducer{{Check: "smoke", Task: "old"}},
		}}},
	}
	if err := checkConflictBriefs(proposal, d, tree); err != nil {
		t.Fatal(err)
	}
	updated := followConflictReplacements(d, proposal)
	if got := updated.Reports[0].FinishProducers[0].Task; got != "new" || d.Reports[0].FinishProducers[0].Task != "old" {
		t.Fatalf("producer lineage did not move to the successor: %s", got)
	}
	effects := conflictTaskBriefEffects(d.Amendment.ID, proposal.Revision, proposal)
	var keys []string
	for _, effect := range effects {
		keys = append(keys, effect.(wf.ExternalEffect).KeyID())
	}
	for _, key := range []string{"requirement-conflict-replace/rc-1/old/new", "requirement-conflict-drop-dependency/rc-1/test/obsolete", "requirement-conflict-brief/rc-1/new"} {
		if !slices.Contains(keys, key) {
			t.Errorf("missing effect %s among %v", key, keys)
		}
	}
}
