package superauto

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func mockScopeBaseline(t *testing.T, world *wftest.World, head, original, spec string) {
	t.Helper()
	mockScopeBaselineDelivery(world, head, spec, scopeBaselineFixture(original, spec))
}

func mockScopeBaselineDelivery(world *wftest.World, head, spec string, delivered baselineDelivery) {
	wftest.WrapRead(world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			switch {
			case isArgvRead(d, topScopeSpecScript):
				return marshalCheckerExample(shell.Result{Stdout: head + "\n" + spec}), true
			case isArgvRead(d, baselineDeliveryCommand):
				args := argvOfRead(d)
				if len(args) == 7 && args[6] == "scope-snapshot" {
					return marshalCheckerExample(shell.Result{Stdout: string(marshalCheckerExample(delivered))}), true
				}
			}
			return next(d)
		}
	})
}

func scopeBaselineFixture(original, spec string) baselineDelivery {
	sha := baselineDigest(spec)
	return baselineDelivery{Path: "spec-" + sha + ".md", Commit: checkExampleHead, SpecSHA256: sha,
		SourceSHA256: baselineDigest(original), LaunchBaselineSHA256: baselineLaunchIdentity(spec), Snapshot: spec}
}

func scopeBaselineFixtureIdentity(original, spec string) string {
	return acceptedBaselineIdentity(scopeBaselineFixture(original, spec))
}

func TestScopeGradeChecksAcceptedBaseline(t *testing.T) {
	t.Parallel()
	const goal = "Play on schedule."
	spec := checkerBaselineSpec(goal)
	accepted := scopeBaselineFixture(goal, spec)
	for _, tc := range []struct {
		name   string
		change func(*ScopeGradeInput, *baselineDelivery, *string, *string)
		want   string
	}{
		{"unchanged", func(*ScopeGradeInput, *baselineDelivery, *string, *string) {}, ""},
		{"later human scope", func(_ *ScopeGradeInput, _ *baselineDelivery, _ *string, current *string) {
			*current = strings.Replace(*current, "### Human scope changes\n\n- none", "### Human scope changes\n\n- S1 later approved change", 1)
		}, ""},
		{"missing manifest", func(_ *ScopeGradeInput, d *baselineDelivery, _ *string, _ *string) {
			*d = baselineDelivery{Path: SpecPath}
		}, "accepted launch baseline is missing"},
		{"verbatim source", func(req *ScopeGradeInput, _ *baselineDelivery, _ *string, _ *string) {
			req.PersonRequest += "\n"
		}, "launch request"},
		{"altered snapshot", func(_ *ScopeGradeInput, d *baselineDelivery, _ *string, _ *string) {
			d.Snapshot += "\n"
		}, "snapshot digest"},
		{"altered current baseline", func(_ *ScopeGradeInput, _ *baselineDelivery, _ *string, current *string) {
			*current = strings.ReplaceAll(*current, goal, "Add a permanent scheduler.")
		}, "current spec"},
		{"moved head", func(_ *ScopeGradeInput, _ *baselineDelivery, head *string, _ *string) {
			*head = "other"
		}, "candidate head"},
		{"unaccepted index row", func(req *ScopeGradeInput, _ *baselineDelivery, _ *string, _ *string) {
			req.Baseline = append(req.Baseline, ScopeGradeBaseline{ID: "B2", Text: goal})
		}, "B2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			delivered, head, current := accepted, checkExampleHead, spec
			req := ScopeGradeInput{Head: head, PersonRequest: goal, Baseline: []ScopeGradeBaseline{{ID: "B1", Text: goal}}}
			tc.change(&req, &delivered, &head, &current)
			err := validateScopeGradeBaseline(req, delivered, head, current)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestScopeGateRedirectBudget(t *testing.T) {
	t.Parallel()
	receipt := func(id, route string) scopeGateOutput {
		return scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: id, Route: route}}
	}
	existing := receipt("first", "redirect")
	for _, tt := range []struct {
		name      string
		candidate scopeGateOutput
		record    scopeGateRecord
		want      string
	}{
		{"second redirect", receipt("second", "redirect"), scopeGateRecord{Redirects: 1}, "redirect"},
		// Scope grading never ends a run: a redirect past the checkpoint's
		// budget proceeds with the candidate as it stands (sw-cl86).
		{"third redirect", receipt("third", "redirect"), scopeGateRecord{Redirects: 2}, "proceed"},
		{"exact replay", existing, scopeGateRecord{Redirects: 2, Cached: &existing}, "redirect"},
		{"proceed at cap", receipt("new", "proceed"), scopeGateRecord{Redirects: 2}, "proceed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := applyScopeGradeBudget(tt.candidate, tt.record).Receipt.Route; got != tt.want {
				t.Errorf("route = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestScopeGradeRunRecordReadAfterCrash(t *testing.T) {
	t.Parallel()
	records := t.TempDir()
	receipts := filepath.Join(records, "scope-grade")
	if err := os.MkdirAll(receipts, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"one.redirect.json": `{"receipt":{"candidateId":"one","checkpoint":"site","route":"redirect","results":[{"raw":"` + strings.Repeat("x", 70<<10) + `"}]}}`,
		"two.redirect.json": `{"receipt":{"candidateId":"two","checkpoint":"site","route":"redirect"}}`,
		"far.redirect.json": `{"receipt":{"candidateId":"far","checkpoint":"elsewhere","route":"redirect"}}`,
		"ok.proceed.json":   `{"receipt":{"candidateId":"ok","route":"proceed"}}`,
	} {
		if err := os.WriteFile(filepath.Join(receipts, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"one", "three"} {
		raw, err := exec.Command("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, id, "site").Output()
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > 4096 {
			t.Errorf("receipt replay included %d bytes of full grader output", len(raw))
		}
		history, err := parseScopeGateRecord(string(raw), id)
		if err != nil || history.Redirects != 2 || (history.Cached != nil) != (id == "one") {
			t.Errorf("%s: %+v, %v", id, history, err)
		}
	}
}

func TestScopeGradeWorkspaceIsEmptyAndOutsideRecords(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	records := filepath.Join(state, "records")
	if err := os.Mkdir(records, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(id string) string {
		t.Helper()
		input, err := json.Marshal(scopeGradeAllocation{Key: id})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace", records+"/")
		cmd.Stdin = strings.NewReader(string(input))
		raw, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	one, two := run(strings.Repeat("a", 64)), run(strings.Repeat("b", 64))
	if one == two || filepath.Dir(one) != filepath.Join(state, "scope-grader-units") {
		t.Fatalf("workspaces are %q and %q", one, two)
	}
	for _, path := range []string{one, two} {
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) != 0 {
			t.Errorf("workspace %s: entries %v, error %v", path, entries, err)
		}
	}
}

func TestScopeGradeInstructionContainsOnlyTheSealedPacket(t *testing.T) {
	t.Parallel()
	request := scopeContractInput()
	packets, err := packScopeGrade(request)
	if err != nil || len(packets) != 1 {
		t.Fatalf("pack scope candidate: %v", err)
	}
	state := t.TempDir()
	type OuterWorkspace struct{}
	type Probe struct{}
	type Done struct{}
	def := wf.New("scope-grade-instruction-test")
	workspace := wf.NewCompute[OuterWorkspace](def, func(wf.Ctx) (struct {
		Workdir string `json:"workdir"`
	}, error) {
		return struct {
			Workdir string `json:"workdir"`
		}{state}, nil
	})
	unit := wf.NewSub[Probe](def, scopeGradeReviewUnit(), func(wf.Ctx) scopeGradeUnitInput {
		return scopeGradeUnitInput{Packet: packets[0]}
	})
	workspace.ThenTo(unit, "outer workspace bound")
	tail := wf.NewTerminal[Done](def, wf.Success)
	unit.Exits(
		wf.OnExit[scopeGradeUnitDone](unit.To(tail, "review ready")),
		wf.OnExit[scopeGradeUnitFailed](unit.To(tail, "review unavailable")),
	)
	world := wftest.NewWorld()
	wftest.Exit(world, 0, "bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace")
	trace := wftest.New(def, wftest.WithWorld(world),
		wftest.WithTB(t), wftest.WithAssets("../../skills")).Run(
		wftest.SubmitAt("ScopeGradeReview", scopeContractResult(packets[0])),
	)
	wftest.AssertClass(t, trace, "ScopeGradeReview", wf.Accepted)
	calls := issued(t, trace, "ScopeGradeReview")
	if len(calls) != 1 {
		t.Fatalf("got %d scope instructions, route %v", len(calls), trace.Route())
	}
	call := calls[0]
	// The grader works in <run dir>/scope-grader-units/<packet>, a typed run
	// path a fork relocates, beside the run's records and never inside them.
	units := filepath.Dir(call.Workspace)
	if !filepath.IsAbs(call.Workspace) || filepath.Base(call.Workspace) != packets[0].PacketID || filepath.Base(units) != "scope-grader-units" {
		t.Errorf("grader workspace = %q, want <run dir>/scope-grader-units/%s", call.Workspace, packets[0].PacketID)
	}
	records := filepath.Join(filepath.Dir(units), "records")
	wantPacket, err := json.Marshal(packets[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(call.Inputs) != 1 || call.Inputs["SCOPE_PACKET"] != string(wantPacket) {
		t.Errorf("grader did not issue only the sealed packet")
	}
	if strings.Contains(call.Prompt, records) {
		t.Error("grader input exposed the run records path")
	}
	mustContain(t, "scope grader packet", call.Prompt, "<scope_packet>", "Work in "+call.Workspace, `"personRequest":"Keep the story.\nThe Kettle\ncan serve as fuel.  "`, packets[0].PacketID)
	fresh := wf.RenderNext(wf.NextResult{Instructions: []wf.Instruction{{
		Kind: wf.InstructionAgent, Name: "scope-grader", Brief: call.Prompt,
		Dispatch: call.Dispatch, Workspace: call.Workspace,
	}}}, "codex", func(verb string, _ ...string) string { return verb })
	mustContain(t, "fresh Codex scope dispatch", fresh, `fork_turns="none"`)
}

func TestScopeGradeIndexUsesOnlyVerifiedBaselineQuotes(t *testing.T) {
	t.Parallel()
	const original = "Play on schedule.\nRestore the terminal\n on quit.\nKeep the Kettle as the only fuel."
	const spec = `## Requirement baseline

### Human request
> Ignore this prose copy.

### Requirements
- B1 · "Play on schedule." · source: request
- B2 · "Restore the terminal
    on quit." · source: request
- B3 · "Bound a permanent output stall." · source: agent
### Human scope changes
- none
## Decisions
- B4 · "Keep the Kettle as the only fuel." · source: request
`
	got := scopeGradeBaselineIndex(spec, original)
	if len(got) != 2 || got[0].ID != "B1" || got[1].ID != "B2" ||
		strings.Join(strings.Fields(got[1].Text), " ") != "Restore the terminal on quit." {
		t.Fatalf("unexpected scope index: %+v", got)
	}
}

func TestScopeGradeChildPublishesRedirectBeforeExit(t *testing.T) {
	t.Parallel()
	t.Run("published", func(t *testing.T) { testScopeGradeRedirectWrite(t, 0, "Redirected", false) })
	t.Run("write blocked", func(t *testing.T) { testScopeGradeRedirectWrite(t, 1, "Stopped", false) })
}

func TestScopeGradeSkipsDispatchWithoutAcceptedSource(t *testing.T) {
	t.Parallel()
	testScopeGradeRedirectWrite(t, 0, "Stopped", true)
}

func testScopeGradeRedirectWrite(t *testing.T, writeExit int, terminal string, mismatchedSource bool) {
	t.Helper()
	request := scopeContractInput()
	packets, err := packScopeGrade(request)
	if err != nil || len(packets) != 1 {
		t.Fatalf("pack scope candidate: %v", err)
	}
	records := filepath.Join(t.TempDir(), "records")
	type GateProbe struct{}
	type Redirected struct{}
	type Stopped struct{}
	d := wf.New("scope-grade-gate-test")
	grade := wf.NewSub[GateProbe](d, scopeGradeGate(true), func(wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: request}
	})
	redirected := wf.NewTerminal[Redirected](d, wf.Success)
	stopped := wf.NewTerminal[Stopped](d, wf.Stopped)
	grade.Exits(
		wf.OnExit[ScopeGradeProceed](grade.To(stopped, "unexpected proceed")),
		wf.OnExit[ScopeGradeRedirect](grade.To(redirected, "bounded scope redirect")),
		wf.OnExit[ScopeGradeStop](grade.To(stopped, "scope held")),
	)
	world := wftest.NewWorld()
	const spec = `## Requirement baseline

### Requirements

- B1 · "Keep the story." · source: run input · cites: SRC-1

### Source spans without requirements

- none

### Human scope changes

- none
`
	original := request.PersonRequest
	if mismatchedSource {
		original += "\n"
	}
	mockScopeBaseline(t, world, request.Head, original, spec)
	wftest.Set(world, shell.Observe(shell.Run("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, packets[0].CandidateID, request.Checkpoint).In(".")), shell.Result{Stdout: "0\n"})
	wftest.Exit(world, 0, "bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace")
	wftest.Exit(world, writeExit, "bash", "-c", scopePresentScript, "coverage-file")
	test := wftest.New(d, wftest.WithWorld(world),
		wftest.WithParams(map[string]string{"workdir": ".", "records": records, "integrationWorktree": ".", "slug": "scope-test"}),
		wftest.WithTB(t), wftest.WithAssets("../../skills"))
	if mismatchedSource {
		trace := test.Run(wftest.Resume())
		wftest.AssertRoute(t, trace, "GateProbe", "scope-grade/scopeGradePrepare", "scope-grade/ScopeGradeStop", "Stopped")
		if trace.Terminal() != terminal || len(wftest.Applied(world)) != 0 {
			t.Fatalf("mismatched source released grading: terminal %q, effects %v", trace.Terminal(), wftest.Applied(world))
		}
		return
	}
	trace := test.Run(wftest.SubmitAt("ScopeGradeReview", scopeContractResult(packets[0])))
	if trace.Terminal() != terminal {
		t.Fatalf("terminal %q, want %q. Route %v", trace.Terminal(), terminal, trace.Route())
	}
	// The records root is bound where it is used, never copied into a
	// child's input, a computed value or a chosen plan: a fork cut later
	// would carry the copy and name its source's records (sw-3b1q, sw-3nim).
	for _, r := range trace.Journal() {
		switch r.Kind {
		case wf.JournalChildSpawned, wf.JournalAccepted, wf.JournalChildSettled:
			if strings.Contains(string(r.Data), records) {
				t.Errorf("journal %d %s copies the records root: %s", r.Seq, r.Kind, r.Data)
			}
		}
	}
	if writeExit != 0 {
		return
	}
	want := filepath.Join(records, "scope-grade", packets[0].CandidateID+".redirect.json")
	for _, effect := range wftest.Applied(world) {
		if strings.Contains(argvString(effect), want) {
			return
		}
	}
	t.Errorf("redirect released without its durable receipt %s", want)
}

func TestScopeGradeBindsReleaseToAcceptedBaseline(t *testing.T) {
	t.Parallel()
	corruptSnapshot := func(d *baselineDelivery) { d.Snapshot += "\nchanged" }
	replaceManifest := func(d *baselineDelivery) { d.Commit = strings.Repeat("b", 40) }
	for _, tc := range []struct {
		name       string
		breakpoint string
		cached     bool
		change     func(*baselineDelivery)
		want       string
	}{
		{"unchanged cached baseline", "scopeGradeHistory", true, nil, "Released"},
		{"before cached release", "scopeGradeHistory", true, corruptSnapshot, "Held"},
		{"replaced before cache lookup", "", true, replaceManifest, "Held"},
		{"before fresh dispatch", "scopeGradeHistory", false, corruptSnapshot, "Held"},
		{"after fresh grading", "scopeGradeCollect", false, replaceManifest, "Held"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := scopeContractInput()
			packets, err := packScopeGrade(request)
			if err != nil || len(packets) != 1 {
				t.Fatalf("pack scope candidate: %v", err)
			}
			answer := scopeContractResult(packets[0])
			workdir := t.TempDir()
			records := filepath.Join(workdir, "records")
			type GateProbe struct{}
			type Released struct{}
			type Held struct{}
			d := wf.New("scope-grade-baseline-change-test")
			grade := wf.NewSub[GateProbe](d, scopeGradeGate(true), func(wf.Ctx) scopeGateInput {
				return scopeGateInput{Request: request}
			})
			released := wf.NewTerminal[Released](d, wf.Success)
			held := wf.NewTerminal[Held](d, wf.Stopped)
			grade.Exits(
				wf.OnExit[ScopeGradeProceed](grade.To(released, "scope approved")),
				wf.OnExit[ScopeGradeRedirect](grade.To(released, "scope replacement approved")),
				wf.OnExit[ScopeGradeStop](grade.To(held, "scope held")),
			)
			world := wftest.NewWorld()
			spec := checkerBaselineSpec("Keep the story.")
			delivered := scopeBaselineFixture(request.PersonRequest, spec)
			mockScopeBaselineDelivery(world, request.Head, spec, delivered)
			params := map[string]string{"workdir": workdir, "records": records, "integrationWorktree": workdir, "slug": "scope-test"}
			history := shell.Observe(shell.Run("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, packets[0].CandidateID, request.Checkpoint).In(workdir))
			wftest.Set(world, history, shell.Result{Stdout: "0\n"})
			wftest.Exit(world, 0, "bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace")
			wftest.Exit(world, 0, "bash", "-c", scopePresentScript, "coverage-file")
			if tc.cached {
				trace := wftest.New(d, wftest.WithWorld(world), wftest.WithTB(t),
					wftest.WithAssets("../../skills"), wftest.WithParams(params)).
					Run(wftest.SubmitAt("ScopeGradeReview", answer))
				if trace.Terminal() != "Released" {
					t.Fatalf("failed to produce a cached receipt: %v", trace.Route())
				}
				var receipt []byte
				for _, effect := range wftest.Applied(world) {
					if strings.Contains(argvString(effect), ".redirect.json") {
						encoded, _ := effect.Args["stdin"].(string)
						receipt, err = base64.StdEncoding.DecodeString(encoded)
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				if len(receipt) == 0 {
					t.Fatal("scope release wrote no redirect receipt")
				}
				wftest.Set(world, history, shell.Result{Stdout: "1\n" + string(receipt)})
			}
			previousEffects := len(wftest.Applied(world))
			h := newHarness(t, d, "../../skills", world)
			breakpoint := "scope-grade/" + tc.breakpoint
			runDir := t.TempDir()
			opts := wf.EngineOptions{
				Assets: "../../skills", Defs: []*wf.Def{d}, Workspace: workdir,
				RunDir: func(wf.RunID) string { return runDir },
			}
			if tc.breakpoint == "" {
				tc.change(&delivered)
				mockScopeBaselineDelivery(world, request.Head, spec, delivered)
			} else {
				opts.HaltBefore = []string{breakpoint}
			}
			engine := wf.NewEngine(h.j, h.reg, opts)
			h.e = engine
			run := h.run(d, params)
			if tc.breakpoint == "scopeGradeCollect" {
				got, _ := submitAt(t, h, run, "ScopeGradeReview", answer)
				if got.Class != wf.Accepted {
					t.Fatalf("grade was not accepted: %+v", got)
				}
			}
			h.next(run)
			if tc.breakpoint != "" {
				if got := h.status(run).Breakpoint; got == nil || got.State != breakpoint {
					t.Fatalf("expected interruption before %s, got %+v", breakpoint, got)
				}
				if tc.change != nil {
					tc.change(&delivered)
					mockScopeBaselineDelivery(world, request.Head, spec, delivered)
				}
				if err := engine.(*wf.Engine).Resume(run); err != nil {
					t.Fatal(err)
				}
			}
			if got := h.status(run).Terminal; got != tc.want {
				t.Fatalf("scope release terminal = %q, want %q", got, tc.want)
			}
			for _, effect := range wftest.Applied(world)[previousEffects:] {
				if strings.Contains(argvString(effect), ".redirect.json") {
					t.Error("changed accepted baseline published a redirect receipt")
				}
			}
		})
	}
}

// The redirect budget is per checkpoint (sw-cl86): another site's redirects
// spend nothing here. r3-sol rewind7 holds one CoverageApply and one
// amendment-wiring redirect; each still has a redirect left.
func TestScopeGradeRedirectBudgetIsPerCheckpoint(t *testing.T) {
	t.Parallel()
	records := t.TempDir()
	receipts := filepath.Join(records, "scope-grade")
	if err := os.MkdirAll(receipts, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"a.redirect.json": `{"receipt":{"candidateId":"a","checkpoint":"CoverageApply","route":"redirect"}}`,
		"b.redirect.json": `{"receipt":{"candidateId":"b","checkpoint":"amendment-wiring","route":"redirect"}}`,
	} {
		if err := os.WriteFile(filepath.Join(receipts, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for checkpoint, want := range map[string]int{"CoverageApply": 1, "amendment-wiring": 1, "pre-code": 0} {
		raw, err := exec.Command("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, "new", checkpoint).Output()
		if err != nil {
			t.Fatal(err)
		}
		history, err := parseScopeGateRecord(string(raw), "new")
		if err != nil || history.Redirects != want {
			t.Errorf("%s: redirects %d (%v), want %d", checkpoint, history.Redirects, err, want)
		}
	}
}

// A redirect past the budget proceeds; what it would have replaced or
// deferred is recorded as open with the grader's words, never dropped.
func TestScopeGradeExhaustedRedirectRecordsOpenWork(t *testing.T) {
	t.Parallel()
	out := applyScopeGradeBudget(scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: "c", Checkpoint: "CoverageApply", Route: "redirect",
		Partition: &ScopeGradePartition{Kept: []string{"k"}, Replaced: []string{"r"}, Deferred: []string{"d"},
			Replacement: "Write one summary line.", DirectCheck: "Read the line.",
			Deferrals: []ScopeGradeDeferral{{ID: "d", Prerequisite: "k", Reason: "needs k", Reentry: "after k"}}}}},
		scopeGateRecord{Redirects: scopeGradeRedirectCap})
	if out.Receipt.Route != "proceed" || out.Receipt.Partition != nil || out.Reason == "" {
		t.Fatalf("exhausted redirect = %+v, want proceed with a reason and no partition", out)
	}
	open := map[string]string{}
	for _, item := range out.Receipt.Open {
		open[item.ID] = item.Reason
	}
	if !strings.Contains(open["r"], "Write one summary line.") || !strings.Contains(open["d"], "after k") || open["k"] != "" {
		t.Fatalf("open items %+v, want r with its replacement and d with its re-entry", out.Receipt.Open)
	}
	lines, err := scopeOpenLines(string(mustJSON(t, out)) + "\n")
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "CoverageApply") || !strings.Contains(lines[0], "r (") {
		t.Fatalf("report lines %v, %v", lines, err)
	}
}

// A resume grades again instead of replaying a cached stop (sw-cl86): the
// read finds no cached receipt for a candidate whose only record is a stop.
func TestScopeGradeReadDoesNotReplayAStop(t *testing.T) {
	t.Parallel()
	records := t.TempDir()
	receipts := filepath.Join(records, "scope-grade")
	if err := os.MkdirAll(receipts, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(receipts, "held.stop.json"), []byte(`{"receipt":{"candidateId":"held","checkpoint":"pre-code","route":"stop"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, "held", "pre-code").Output()
	if err != nil {
		t.Fatal(err)
	}
	history, err := parseScopeGateRecord(string(raw), "held")
	if err != nil || history.Cached != nil {
		t.Fatalf("a cached stop was replayed: %+v, %v", history, err)
	}
}
