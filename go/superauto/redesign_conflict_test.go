package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// conflictAmendmentFixture drives a real Redesign child with simulated Git and
// tracker adapters. The caller retains control of current HEAD across rounds.
type conflictAmendmentFixture struct {
	ID, Base, Head, Before, After string
	Plan                          BeadPlan
	Committed                     bool
	filed                         []bd.Issue
}

func (f *conflictAmendmentFixture) label() string {
	return "sp:redesign-requirement-conflict-" + f.ID
}

func (f *conflictAmendmentFixture) patch() string {
	return strings.ReplaceAll(diffOf(f.Before, f.After), "s.md", amendFixturePath)
}

func (f *conflictAmendmentFixture) observe(o wf.ObservationDesc) (json.RawMessage, bool) {
	switch {
	case o.Adapter == "shell" && strings.Contains(fmt.Sprint(o.Args["argv"]), "amend-diff"):
		raw, _ := json.Marshal(shell.Result{Stdout: amendDiffFixture(f.Base, f.Head, f.patch(), f.After)})
		return raw, true
	case o.Adapter == "shell" && strings.Contains(fmt.Sprint(o.Args["argv"]), "amend-file-beads"):
		plan, _ := json.Marshal(f.Plan)
		raw, _ := json.Marshal(shell.Result{Stdout: string(plan)})
		return raw, true
	case o.Adapter == "bd" && o.Op == "list" && o.Args["label"] == f.label():
		raw, _ := json.Marshal(f.filed)
		return raw, true
	default:
		return nil, false
	}
}

func (f *conflictAmendmentFixture) apply(e wf.ExternalEffect) {
	if e.Adapter == "git" && e.Op == "commit" && strings.HasSuffix(e.KeyID(), "/"+f.ID+"/specs") {
		f.Committed = true
	}
	if e.Adapter == "bd" && e.Op == "create" && strings.HasPrefix(e.KeyID(), "bd/"+f.label()+"/") {
		p, _ := json.Marshal(e.Args["issue"])
		var issue bd.Issue
		_ = json.Unmarshal(p, &issue)
		issue.ID = fmt.Sprintf("%s.amend%d", issue.Parent, len(f.filed)+1)
		f.filed = append(f.filed, issue)
	}
}

func (f *conflictAmendmentFixture) draft() wftest.Step {
	return wftest.SubmitAt("Started", AmendDraft{
		Status: AmendWritten, LastGood: f.Base, Amend: AmendRecord{Loop: LoopRequirementConflict, Cycle: 1},
	})
}

func (f *conflictAmendmentFixture) receipt(scope ConflictAmendment, checked string, outcomes map[string]string) FixVerificationReceipt {
	evidence, _ := json.Marshal(conflictVerificationEvidence{
		Check: checked, SupportedCondition: scope.SupportedCondition, Outcomes: outcomes,
		ExceptionalTrigger: scope.Condition, ExceptionalLimitation: scope.ExceptionalLimitation,
	})
	return FixVerificationReceipt{
		FixVerificationKey: FixVerificationKey{ID: f.ID, ClaimSeq: 1, AttemptSeq: 1, Tip: f.Head},
		Disposition:        FixVerified, Evidence: string(evidence),
	}
}

func (f *conflictAmendmentFixture) verification(scope ConflictAmendment, checked string, outcomes map[string]string) wftest.Step {
	return wftest.SubmitAt("ReviewFixes", FixVerificationResult{Receipts: []FixVerificationReceipt{f.receipt(scope, checked, outcomes)}})
}

func TestConflictAmendCheckRequiresOneOwnedEditedSection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const spec = "demo-design.md"
	const before = "# Design\n\n## Output\n\nWait for restoration.\n\n## Unchanged behavior\n\nKeep responsive behavior.\n"
	writeFile(t, filepath.Join(dir, spec), before)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", spec)
	gitIn(t, dir, "commit", "-q", "-m", "accepted spec")
	writeFile(t, filepath.Join(dir, spec), strings.Replace(before, "Wait for restoration.", "Record permanent output stalls.", 1))
	writeFile(t, filepath.Join(dir, "open.tsv"), "conflict-123\n")
	script, err := filepath.Abs("../../skills/super-design/scripts/amend-check")
	if err != nil {
		t.Fatal(err)
	}
	owner := `{"id":"conflict-123","kind":"owner","spec":"demo-design.md","section":"Output"}`
	task := func(covers string) string {
		return `{"id":"W1","title":"task","description":"details","files":["file"],"blockedBy":[],"covers":[` + covers + `]}`
	}
	for _, tc := range []struct {
		name, owners, work string
		want               int
	}{
		{"spec-only", owner, "", 0},
		{"unrelated-owner", owner + `,{"id":"F01","kind":"local"}`, "", 3},
		{"no edited owner", `{"id":"conflict-123","kind":"owner","spec":"demo-design.md","section":"Unchanged behavior"}`, "", 3},
		{"disputed", `{"id":"conflict-123","kind":"disputed","reason":"avoid the question"}`, "", 3},
		{"unrelated-covers", owner, task(`"F01"`), 3},
		{"duplicate-covers", owner, task(`"conflict-123","conflict-123"`), 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, filepath.Join(dir, "amend.md"), `{"v":1,"owners":[`+tc.owners+`],"amended":[{"spec":"demo-design.md","section":"Output"},{"spec":"demo-design.md","section":"Unchanged behavior"}],"work":[`+tc.work+`],"supersedes":[]}`)
			out, status := shellIn(t, dir, "bash", script, "--loop", "requirement-conflict", "--amend", "amend.md", "--ledger", "missing.md", "--open", "open.tsv", "--conflict", "conflict-123", "--specs", spec)
			if status != tc.want {
				t.Fatalf("exit %d, want %d: %s", status, tc.want, out)
			}
		})
	}
}

func TestConflictAmendmentUsesFocusedVerificationAndNeverRoutesBack(t *testing.T) {
	t.Parallel()
	verifierPrompt, err := os.ReadFile("../../skills/super-auto/review-fixes-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		checkExit int
		receipt   string
		want      string
	}{
		{"verified", 0, FixVerified, "conflictVerifiedMarker"},
		{"verified-scoped", 0, FixVerified, "conflictVerifiedMarker"},
		{"verified-scoped-with-work", 0, FixVerified, "conflictVerifiedMarker"},
		// An approved narrow-redirect at the wiring checkpoint is applied in
		// place and regraded, never a stop (sw-9mpv).
		{"narrowed-wiring-scoped-with-work", 0, FixVerified, "conflictVerifiedMarker"},
		{"stale-postcommit-scoped-with-work", 0, FixVerified, "conflictUnresolvedMarker"},
		{"stopped-scoped", 0, "", "conflictUnresolvedMarker"},
		{"verified-with-work", 0, FixVerified, "conflictVerifiedMarker"},
		{"regressed-with-work", 0, FixRegressed, "conflictUnresolvedMarker"},
		{"wire-refused-with-work", 0, FixVerified, "conflictUnresolvedMarker"},
		{"invalid-graph-with-work", 0, FixVerified, "conflictUnresolvedMarker"},
		{"exception-only", 0, "exception-only", "conflictUnresolvedMarker"},
		{"wrong-condition", 0, "wrong-condition", "conflictUnresolvedMarker"},
		{"missing-limitation", 0, "missing-limitation", "conflictUnresolvedMarker"},
		{"rejected", int(AmendRejected), "", "conflictUnresolvedMarker"},
		{"invalid-check-invocation", int(AmendBadInput), "", "conflictUnresolvedMarker"},
		{"regressed", 0, FixRegressed, "conflictUnresolvedMarker"},
		{"stale", 0, "stale", "conflictUnresolvedMarker"},
		{"missing", 0, "missing", "conflictUnresolvedMarker"},
		{"unsubstantiated", 0, "unsubstantiated", "conflictUnresolvedMarker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := wf.New("requirement-conflict-amendment-test")
			bind := wf.NewCompute[redesignBind, finishBound](d, func(wf.Ctx) (finishBound, error) { return finishBound{Workdir: "/wt"}, nil })
			input := RedesignInput{Loop: LoopRequirementConflict, Cycle: 1, EpicID: "e1", IntegrationWorktree: "/wt",
				Conflict: &ConflictAmendment{ID: "conflict-123", CanonicalRefs: []string{"B1", "B2"},
					AcceptedReading: "Both guarantees apply to writable output.", Rationale: "Preserve ordinary behavior.",
					Condition: "permanent stall", SupportedCondition: "writable output",
					ExceptionalLimitation: "A terminal that never accepts bytes cannot guarantee restoration before exit or the deadline.",
					Evidence:              "A permanently stalled output accepts zero bytes.", AffectedTasks: []string{"e1.9"}}}
			const original = "With writable output, finish before the deadline and restore the terminal."
			scoped := strings.Contains(tc.name, "-scoped")
			stalePostcommit := tc.name == "stale-postcommit-scoped-with-work"
			sub := wf.NewSub[redesignRun](d, buildRedesign(fakeRoast(), scoped), func(wf.Ctx) RedesignInput { return input })
			type conflictReadResult struct{}
			type conflictVerifiedMarker struct{}
			type conflictUnresolvedMarker struct{}
			read := wf.NewCompute[conflictReadResult](d, func(c wf.Ctx) (bool, error) {
				result := wf.ChildResult(c, sub)
				if result.ConflictVerified && (result.Outcome != Applied || result.Base != amendLastGood || result.Head != amendSecondLastGood || result.Amend.Path != "/records/amend-requirement-conflict-conflict-123.json") {
					t.Errorf("verified result = %+v", result)
				}
				if (result.Outcome == ScopeUnfiled) != (tc.name == "stopped-scoped" || stalePostcommit) {
					t.Errorf("unexpected amendment scope hand-back: %+v", result)
				}
				return result.ConflictVerified, nil
			})
			verified := wf.NewTerminal[conflictVerifiedMarker](d, wf.Success)
			unresolved := wf.NewTerminal[conflictUnresolvedMarker](d, wf.Stopped)
			bind.ThenTo(sub, "bound")
			sub.Exits(
				wf.OnExit[RedesignApplied](sub.To(read, "read success")),
				wf.OnExit[RedesignAborted](sub.To(read, "read abort")),
				wf.OnExit[RedesignThrash](sub.To(read, "read breach")),
				wf.OnExit[RedesignUnfiled](sub.To(read, "read incomplete")),
			)
			wf.RouteValue(read, wf.NewEnum(d, "verified", true, false),
				wf.On(true, read.To(verified, "verified")), wf.On(false, read.To(unresolved, "unresolved")))

			w := redesignWorld()
			amendCheckRule(w, tc.checkExit)
			root := skillsRootFor(t)
			writeFile(t, filepath.Join(root, "super-auto/review-fixes-prompt.md"), string(verifierPrompt))
			withWork := strings.HasSuffix(tc.name, "-with-work")
			plan := BeadPlan{}
			if withWork {
				const producer = "Implement output restoration"
				restore := &Obligation{Requirement: "B2", Failure: "Responsive terminal was not restored.", DirectCheck: "Exit a session on an accepting terminal."}
				deadline := &Obligation{Requirement: "B1", Failure: "The exit exceeded the deadline.", DirectCheck: "Time an exit on an accepting terminal."}
				plan.Items = []WorkItem{
					{Title: producer, Parent: "e1", Description: "Restore writable output before exit.", Obligation: restore},
					{Title: "Complete bounded exit", Parent: "e1", Description: "Consume restoration in the bounded exit.", Obligation: deadline,
						BlockedBy: []string{producer}, EdgeObligations: []WorkDependency{{Blocker: producer, Obligation: restore}}},
				}
				if scoped {
					plan.Items[0].Description += " | files: output.go | covers: conflict-123"
					plan.Items[1].Description += " | files: exit.go | covers: conflict-123"
				}
			}
			if tc.name == "wire-refused-with-work" {
				wftest.FailApply(w, "bd", "dep_add", "tracker refused the dependency")
			}
			fixture := conflictAmendmentFixture{
				ID: input.Conflict.ID, Base: amendLastGood, Head: amendSecondLastGood, Plan: plan,
				Before: "# Spec\n\n## Output\n\nRequire restoration.\n",
				After: "# Spec\n\n## Output\n\nUnder writable output, restore before exit and make the deadline.\n" +
					input.Conflict.ExceptionalLimitation + "\n",
			}
			var receiptRecorded, wireAttempted, approvedWiring bool
			narrowWiring := tc.name == "narrowed-wiring-scoped-with-work"
			var redirectedWiring string
			var wiringNotes []string
			candidate := frozenAmendCandidateOut{
				Digest: strings.Repeat("a", 64), Record: strings.Repeat("b", 64), Parent: fixture.Base, Plan: plan,
				Diff: fmt.Sprintf("diff --git a/%s b/%s\nindex 1111111..2222222 100644\n@@ -5 +5,2 @@\n-Require restoration.\n+Under writable output, restore before exit and make the deadline.\n+%s\n",
					amendFixturePath, amendFixturePath, input.Conflict.ExceptionalLimitation),
				Blobs: map[string][]byte{"1111111": []byte(fixture.Before), "2222222": []byte(fixture.After)},
			}
			var candidateReceipt scopeGateOutput
			if scoped {
				candidate.Base = checkerBaselineSpec(original)
				request := frozenAmendScopeRequest(original, input, candidate, AmendDraft{})
				packets, err := packScopeGrade(request)
				if err != nil {
					t.Fatal(err)
				}
				route := "proceed"
				if tc.name == "stopped-scoped" {
					route = "stop"
				}
				candidateReceipt = scopeGateOutput{BaselineIdentity: scopeBaselineFixtureIdentity(original, candidate.Base), Receipt: ScopeGradeReceipt{
					CandidateID: packets[0].CandidateID, Head: request.Head, Checkpoint: request.Checkpoint, Route: route}}
			}
			wftest.OnApply(w, func(e wf.ExternalEffect) {
				fixture.apply(e)
				if scoped && e.Adapter == "git" && e.Op == "commit" {
					t.Errorf("scope-graded requirement conflict used the legacy live commit")
				}
				if scoped && strings.HasPrefix(e.KeyID(), "amend-scope-publish/amend-requirement-conflict-") {
					fixture.Committed = true
				}
				if strings.HasSuffix(e.KeyID(), "/verification") {
					receiptRecorded = true
				}
				wireAttempted = wireAttempted || (e.Adapter == "bd" && e.Op == "dep_add")
				if raw, _ := json.Marshal(e.Args["argv"]); strings.Contains(string(raw), `"amend-wire-note"`) {
					var argv []string
					_ = json.Unmarshal(raw, &argv)
					wiringNotes = append(wiringNotes, argv[4]+": "+argv[5])
				}
				if e.Adapter == "bd" && (e.Op == "create" || e.Op == "update_status" || e.Op == "dep_add") && (!receiptRecorded || tc.receipt != FixVerified) {
					t.Errorf("tracker effect %s appeared before a positive receipt", e.KeyID())
				}
			})
			gateOnRead(w, func(o wf.ObservationDesc) (json.RawMessage, bool) {
				if scoped && o.Adapter == "shell" {
					raw, _ := json.Marshal(o.Args["argv"])
					var argv []string
					_ = json.Unmarshal(raw, &argv)
					var stdout string
					switch {
					case len(argv) == 3 && argv[0] == "cat" && strings.HasSuffix(argv[2], "/amend-requirement-conflict-conflict-123-scope/current.json"):
						data, _ := json.Marshal(candidate)
						stdout = string(data)
					case len(argv) > 5 && argv[3] == "scope-grade-read":
						receipt := candidateReceipt
						if withWork && fixture.Committed {
							approvedWiring = true
							receipt = scopeGateOutput{BaselineIdentity: scopeBaselineFixtureIdentity(original, candidate.Base), Receipt: ScopeGradeReceipt{
								CandidateID: argv[5], Head: fixture.Head, Checkpoint: "amendment-wiring", Route: "proceed",
							}}
							if narrowWiring && (redirectedWiring == "" || redirectedWiring == argv[5]) {
								redirectedWiring = argv[5]
								receipt.Receipt.Route = "redirect"
								receipt.Receipt.Partition = &ScopeGradePartition{
									Replaced:    []string{amendWireID("Add dependency", "e1.amend2", "e1.amend1")},
									Replacement: "Consume restoration only on the accepting-terminal exit path.",
									DirectCheck: "Exit a session on an accepting terminal and observe restoration first.",
								}
							}
						}
						data, _ := json.Marshal(receipt)
						count := "0"
						if redirectedWiring != "" {
							count = "1"
						}
						stdout = count + "\n" + string(data)
					case len(argv) > 3 && argv[3] == "check-amend-publication":
						data, _ := json.Marshal(frozenAmendPublicationOut{
							Digest: candidate.Digest, Record: candidate.Record, Head: fixture.Head,
							Message: "Resolve requirement conflict conflict-123\n\nEffect-Key: redesign-conflict/e1/conflict-123/specs"})
						stdout = string(data)
					}
					if stdout != "" {
						data, _ := json.Marshal(shell.Result{Stdout: stdout})
						return data, true
					}
				}
				if tc.name == "invalid-graph-with-work" && wireAttempted && gateReadArgs(o) != nil {
					return gateRead(o,
						dumpBead("e1.1", "replaced output", func(b map[string]any) {
							b["status"] = "closed"
							b["dependencies"] = []any{map[string]any{"depends_on_id": "e1.2", "type": "supersedes"}}
						}),
						dumpBead("e1.2", "new output"),
						dumpBead("e1.amend1", "restoration", blocks("e1.1")))
				}
				if o.Adapter == "git" && (o.Op == "head" || o.Op == "rev_parse") {
					if (o.Op == "head" || o.Args["ref"] == "HEAD") && fixture.Committed {
						return json.RawMessage(fmt.Sprintf("%q", fixture.Head)), true
					}
					return json.RawMessage(fmt.Sprintf("%q", fixture.Base)), true
				}
				if raw, ok := fixture.observe(o); ok {
					return raw, true
				}
				return redesignLedgerReads(o)
			})
			params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
			if scoped {
				params["goal"] = original
				mockScopeBaseline(t, w, fixture.Base, original, candidate.Base)
				wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
					return func(o wf.ObservationDesc) (json.RawMessage, bool) {
						if fixture.Committed && (!stalePostcommit || len(fixture.filed) == 0) && isArgvRead(o, topScopeSpecScript) {
							return marshalCheckerExample(shell.Result{Stdout: fixture.Head + "\n" + candidate.Base}), true
						}
						return next(o)
					}
				})
			}
			sim := wftest.New(d, wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t))
			steps := []wftest.Step{fixture.draft()}
			if tc.receipt != "" {
				receipt := fixture.receipt(*input.Conflict, "Worked case: accepting output writes the restoration before the deadline.",
					map[string]string{"B1": "With writable output, the path completes before the deadline.",
						"B2": "With writable output, the cursor and display restore before exit."})
				if tc.receipt == FixRegressed {
					receipt.Disposition = FixRegressed
				}
				if tc.receipt == "stale" {
					receipt.Disposition = FixVerified
					receipt.Tip = amendLastGood
				}
				if tc.receipt == "exception-only" {
					receipt.Disposition = FixVerified
					receipt.Evidence = `{"check":"Worked case: a permanent stall accepts no bytes.","outcomes":{"B1":"Deadline reported unavailable under permanent stall.","B2":"Restoration cannot run under permanent stall."}}`
				}
				if tc.receipt == "wrong-condition" || tc.receipt == "missing-limitation" {
					scope := *input.Conflict
					if tc.receipt == "wrong-condition" {
						scope.SupportedCondition = scope.Condition
					} else {
						scope.ExceptionalLimitation = ""
					}
					receipt = fixture.receipt(scope, "A case was examined.", map[string]string{"B1": "Deadline met.", "B2": "Display restored."})
				}
				if tc.receipt == "unsubstantiated" {
					receipt.Disposition = FixVerified
					receipt.Evidence = "The new spec looks fine."
				}
				output := FixVerificationResult{Receipts: []FixVerificationReceipt{receipt}}
				if tc.receipt == "missing" {
					output = FixVerificationResult{}
				}
				steps = append(steps, wftest.SubmitAt("ReviewFixes", output))
				if tc.receipt == "stale" || tc.receipt == "missing" {
					steps = append(steps, wftest.SubmitAt("ReviewFixes", output))
				}
			}
			tr := sim.Run(steps...)
			if withWork {
				wantWrites := tc.receipt == FixVerified
				wantWiring := wantWrites && !stalePostcommit
				if (len(fixture.filed) != 0) != wantWrites || (wantWrites && len(fixture.filed) != len(plan.Items)) || wireAttempted != wantWiring {
					t.Errorf("filed work = %v, wiring attempted = %v, disposition = %s", fixture.filed, wireAttempted, tc.receipt)
				}
			}
			if scoped && withWork && approvedWiring != !stalePostcommit {
				t.Errorf("postcommit scope receipt was consulted=%v with stale baseline HEAD=%v", approvedWiring, stalePostcommit)
			}
			if scoped && (countRoute(tr.Route(), "redesign-cycle/AmendScopeFreeze") != 1 || fixture.Committed != (tc.receipt == FixVerified)) {
				t.Fatalf("scoped conflict crossed the wrong publication boundary: %v", tr.Route())
			}
			if tr.Terminal() != tc.want {
				t.Fatalf("terminal %q, want %s: %v", tr.Terminal(), tc.want, tr.Route())
			}
			if narrowWiring {
				want := "e1.amend2: Scope correction (amendment wiring): Consume restoration only on the accepting-terminal exit path.\n" +
					"Direct check: Exit a session on an accepting terminal and observe restoration first."
				if countRoute(tr.Route(), "redesign-cycle/AmendScopeWireRedirect") != 1 || countRoute(tr.Route(), "redesign-cycle/AmendScopeWiring") != 2 ||
					!slices.Equal(wiringNotes, []string{want}) {
					t.Fatalf("narrowed wiring: notes %q, route %v", wiringNotes, tr.Route())
				}
			}
			if countRoute(tr.Route(), "redesign-cycle/Started") != 1 || countRoute(tr.Route(), "redesign-cycle/AmendRoast") != 0 || countRoute(tr.Route(), "redesign-cycle/AmendRouteBack") != 0 {
				t.Fatalf("amendment spent another attempt or touched ordinary review: %v", tr.Route())
			}
			for _, j := range tr.Journal() {
				if j.Kind != wf.JournalInstructionIssued || j.State != "ReviewFixes" {
					continue
				}
				var dispatch struct{ Inputs map[string]string }
				if err := json.Unmarshal(j.Data, &dispatch); err != nil {
					t.Fatal(err)
				}
				var req FixVerificationInput
				for _, value := range dispatch.Inputs {
					_ = json.Unmarshal([]byte(value), &req)
					if len(req.Items) == 1 {
						break
					}
				}
				if len(req.Items) != 1 || req.CycleBase != amendLastGood || req.CycleTip != amendSecondLastGood || req.CycleDiff != fixture.patch() {
					t.Fatalf("verification request = %+v", req)
				}
				item := req.Items[0]
				if item.Site != "requirement-conflict" || item.ID != "conflict-123" || !strings.Contains(item.Claim, "permanent stall") ||
					!strings.Contains(item.Claim, `"supportedCondition":"writable output"`) || !strings.Contains(item.Claim, input.Conflict.ExceptionalLimitation) ||
					!strings.Contains(item.Claim, "B1") || !strings.Contains(item.Claim, "B2") || !strings.Contains(item.Claim, "/records/demo-roast-design-4.md") {
					t.Fatalf("verification item = %+v", item)
				}
			}
			var open bool
			for _, e := range wftest.Applied(w) {
				if item := e.KeyID(); strings.Contains(item, "amend-open") {
					open = strings.Contains(item, "conflict-123")
				}
				if strings.Contains(e.KeyID(), "ledger") {
					t.Errorf("conflict touched the review ledger: %s", e.KeyID())
				}
			}
			if !open {
				t.Error("conflict open-set effect was not keyed by conflict")
			}
		})
	}
}
