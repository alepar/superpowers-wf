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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// placeholderRe is the shape the engine binds ({name}); the apply script holds
// awk braces, which are not placeholders.
var placeholderRe = regexp.MustCompile(`\{([A-Za-z][A-Za-z0-9_.-]*)\}`)

func designView(t *testing.T) wf.DefView {
	t.Helper()
	return wf.Inspect(Design().Def())
}

func designState(t *testing.T, name string) wf.StateView {
	t.Helper()
	for _, s := range designView(t).States {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no state %s", name)
	return wf.StateView{}
}

func TestDesignLintsAndRenders(t *testing.T) {
	d := Design().Def()
	if d.Name() != "super-design" || strings.HasPrefix(d.Name(), "stub-") {
		t.Fatalf("def name %q, want super-design", d.Name())
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Fatalf("lint problems: %v", ps)
	}
	out := d.Render()
	for _, want := range []string{"TopSplit", "DesignRoast", "DesignCappedBlocking", "policy-answerable"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
	n := 0
	for _, s := range designView(t).States {
		if s.Kind == "terminal" {
			n++
		}
	}
	if n != len(DesignOutcomes) {
		t.Errorf("%d terminals, want %d", n, len(DesignOutcomes))
	}
}

func TestDesignStatesNamed(t *testing.T) {
	have := map[string]bool{}
	for _, s := range designView(t).States {
		have[s.Name] = true
	}
	required := []string{"LAUNCH", "ROOT_BRAINSTORM", "KEY_ABS", "DECOMPOSE", "PROMO_REVIEW", "APPLY_PROMO",
		"TOP_SPLIT", "DESCEND", "COVERAGE_R(N)", "SWEEP", "ROAST_R(N)", "STEP1", "FIX", "AMEND",
		"ROAST_EXIT", "GRAPH_PASS", "DESIGN_READY/HANDOFF", "S1", "S2", "S2a"}
	if len(required) != 20 {
		t.Fatalf("test lists %d rows, want 17 D2 rows + S1, S2, S2a", len(required))
	}
	for _, k := range required {
		v, ok := designStates[k]
		if !ok || v == "" {
			t.Errorf("row %q missing from designStates", k)
			continue
		}
		if !strings.HasPrefix(v, "merged: ") && !have[v] {
			t.Errorf("row %q maps to %q, which is not a state of the definition", k, v)
		}
	}
	for k, v := range designStates {
		if !strings.HasPrefix(v, "merged: ") && !have[v] {
			t.Errorf("designStates[%q] = %q is not a state", k, v)
		}
	}
}

func TestDesignRoastIsSub(t *testing.T) {
	s := designState(t, "DesignRoast")
	if s.Kind != "sub" || s.Child != "super-roast" {
		t.Errorf("DesignRoast kind %q child %q, want sub over super-roast", s.Kind, s.Child)
	}
	a := designState(t, "Amend")
	if a.Kind != "sub" || a.Child != "redesign-cycle" {
		t.Errorf("Amend kind %q child %q, want sub over redesign-cycle", a.Kind, a.Child)
	}
}

// reaches reports whether dst is reachable from src through declared edges.
func reaches(states []wf.StateView, src, dst string) bool {
	next := map[string][]string{}
	for _, s := range states {
		for _, e := range s.Edges {
			next[s.Name] = append(next[s.Name], e.To)
		}
	}
	seen := map[string]bool{src: true}
	q := []string{src}
	for len(q) > 0 {
		n := q[0]
		q = q[1:]
		if n == dst {
			return true
		}
		for _, m := range next[n] {
			if !seen[m] {
				seen[m] = true
				q = append(q, m)
			}
		}
	}
	return false
}

func TestFindingsRouteIntoRedesign(t *testing.T) {
	s := designState(t, "DesignRoast")
	label, ok := s.Exits["RoastNotConverged"]
	if !ok {
		t.Fatalf("DesignRoast has no not-converged exit: %v", s.Exits)
	}
	var target string
	for _, e := range s.Edges {
		if e.Label == label {
			target = e.To
		}
	}
	if target == "" || target == "RoastExit" {
		t.Fatalf("not-converged exit goes to %q, want the Step 1 path", target)
	}
	if !reaches(designView(t).States, target, "Amend") {
		t.Errorf("no edge path from %s to Amend", target)
	}
	// Applied amendments count their scoped roast; aborted amendments go local.
	am := designState(t, "Amend")
	for _, e := range am.Edges {
		if e.Label == am.Exits["RedesignApplied"] && e.To != "AmendRounds" {
			t.Errorf("applied exit goes to %s", e.To)
		}
		if e.Label == am.Exits["RedesignAborted"] && e.To != "DesignFixItems" {
			t.Errorf("aborted exit goes to %s", e.To)
		}
	}
}

func TestDesignCap(t *testing.T) {
	// The depth schedule ends the roast loop (designRoastCap); the visit cap
	// is a backstop past the deepest schedule.
	if got, want := designState(t, "DesignRoast").MaxVisits, strconv.Itoa(maxFixRounds+1); got != want {
		t.Errorf("DesignRoast max visits %q, want the backstop %s", got, want)
	}
	if got := designState(t, "Coverage").MaxVisits; got != "2" {
		t.Errorf("Coverage max visits %q, want 2", got)
	}
	// The capped path ends in the capped-blocking terminal only through the gate.
	for _, s := range designView(t).States {
		for _, e := range s.Edges {
			if e.To == "DesignCappedBlocking" && s.Name != "CappedGate" {
				t.Errorf("%s reaches DesignCappedBlocking without the gate", s.Name)
			}
		}
	}
	var rules []string
	for _, p := range designView(t).Policy {
		rules = append(rules, p.Gate+"/"+p.Answer+"/"+p.When)
	}
	joined := strings.Join(rules, " ")
	for _, want := range []string{"TopSplit/apply/Autonomous=true", "CappedGate/proceed/Autonomous=true"} {
		if !strings.Contains(joined, want) {
			t.Errorf("policy lacks %s: %v", want, rules)
		}
	}
}

func TestDesignSkipAndReviewGuards(t *testing.T) {
	var skip, review bool
	for _, e := range designState(t, "RoastOffer").Edges {
		if e.To == "GraphPass" && strings.Contains(e.When, "SkipPlanRoast=true") {
			skip = true
		}
	}
	for _, e := range designState(t, "ScopeAdmission").Edges {
		if e.To == "DesignReview" && strings.Contains(e.When, "PlanOneShot=true") && strings.Contains(e.When, "not Autonomous=true") {
			review = true
		}
	}
	if !skip || !review {
		t.Errorf("skip guard %v, review guard %v", skip, review)
	}
}

// ---------------------------------------------------------------- engine tests

// skillsRootFor writes the prompt files the design and redesign agents read
// under a temp skills root and returns it.
func skillsRootFor(t *testing.T) string {
	t.Helper()
	root := fixtureAssets(t)
	for _, f := range []string{"scope-reason", "root-brainstorm", "decompose", "descend", "key-abstractions", "promotion-reviewer", "coverage-reviewer", "coverage-canon", "coverage-union", "coverage-apply", "coverage-disposition", "design-fix", "step-back", "graph-pass", "graph-repair", "tracker-repair", "amend"} {
		p := filepath.Join(root, "super-design", f+"-prompt.md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("prompt "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fakeRoastRound is the single agent state of fakeRoast.
type fakeRoastRound struct{}

// fakeRoast stands in for super-roast: one agent whose submitted RoastResult
// picks the terminal and is the child's result. The real roast runs in its own
// task's tests.
func fakeRoast() wf.Child[RoastInput, RoastResult] {
	d := wf.New("super-roast")
	verdicts := roastOutcomes(d)
	round := wf.NewAgent[fakeRoastRound, RoastResult](d)
	conv := wf.NewTerminal[RoastConverged](d, wf.Success)
	notConv := wf.NewTerminal[RoastNotConverged](d, wf.Success)
	capped := wf.NewTerminal[RoastCapped](d, wf.Stopped)
	degraded := wf.NewTerminal[RoastDegraded](d, wf.Stopped)
	round.Spec(wf.PromptText("fake roast round"), wf.Retry[fakeRoastRound](wf.Const(1), round.To(degraded, "dead")))
	round.RouteCases(wf.Cases[fakeRoastRound, RoastResult](func(o RoastResult) RoastVerdict { return o.Verdict }, verdicts,
		wf.On(Converged, round.To(conv, "converged")), wf.On(NotConverged, round.To(notConv, "not converged")),
		wf.On(Capped, round.To(capped, "capped")), wf.On(Degraded, round.To(degraded, "degraded"))))
	out := func(c wf.Ctx) RoastResult {
		r := wf.OutputOf(c, round)
		in := wf.InputOf[RoastInput](c)
		if r.Report.Path != "" && r.ReviewedHead == "" {
			r.ReviewedHead = in.Head
		}
		if in.Mode == ModePR && in.Cycle != nil && r.Verdict == Converged && r.RoundFindings == nil {
			r.RoundFindings = []RoundFinding{}
		}
		return r
	}
	for _, t := range []wf.State{conv, notConv, capped, degraded} {
		switch t := t.(type) {
		case *wf.Terminal[RoastConverged]:
			wf.Yield(t, out)
		case *wf.Terminal[RoastNotConverged]:
			wf.Yield(t, out)
		case *wf.Terminal[RoastCapped]:
			wf.Yield(t, out)
		case *wf.Terminal[RoastDegraded]:
			wf.Yield(t, out)
		}
	}
	return wf.Typed[RoastInput, RoastResult](d)
}

func roastRound(v RoastVerdict, blocking int, report string) wftest.Step {
	return wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: v, Blocking: blocking, Report: wf.Ref[RoastReport]{Path: report}})
}

func designWorld(leaves ...bd.Issue) *wftest.World {
	w := newGateWorld()
	wftest.Set(w, bd.ListByLabel("sp:e1"), append([]bd.Issue{}, leaves...))
	// The read-only scripts whose stdout the reviewers' and the judge's prompts hold.
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		argv, _ := json.Marshal(d.Args["argv"])
		if d.Adapter == "shell" && strings.Contains(string(argv), `"scope-tree"`) {
			rows := []map[string]any{}
			rootFound := false
			for _, leaf := range leaves {
				if leaf.ID == "e1" {
					rootFound = true
				}
				row := map[string]any{"id": leaf.ID, "parent": leaf.Parent, "issue_type": leaf.Type, "status": leaf.Status, "title": leaf.Title, "labels": leaf.Labels, "metadata": map[string]any{"sp_size": map[string]any{"files": []string{leaf.ID + ".go"}}}}
				if leaf.ID != "e1" && leaf.Parent == "" {
					row["parent"] = "e1"
				}
				rows = append(rows, row)
			}
			if !rootFound {
				rows = append(rows, map[string]any{"id": "e1", "issue_type": "epic", "status": "open"})
			}
			raw, _ := json.Marshal(rows)
			out, _ := json.Marshal(shell.Result{Stdout: string(raw)})
			return out, true
		}
		return designScriptReads(d)
	})
	return w
}

// designScriptReads answers the read-only scripts whose stdout the reviewers'
// and the judge's prompts hold.
func designScriptReads(d wf.ObservationDesc) (json.RawMessage, bool) {
	if d.Adapter == "git" && d.Op == "rev_parse" {
		return json.RawMessage(`"headsha"`), true
	}
	if d.Adapter != "shell" || d.Op != "run" {
		return nil, false
	}
	argv, _ := json.Marshal(d.Args["argv"])
	if out, ok := soundGateRead(d); ok {
		return out, true
	}
	if strings.Contains(string(argv), `"findings"`) || strings.Contains(string(argv), `"finding-decisions"`) {
		out, _ := json.Marshal(shell.Result{}) // no ledger yet: the empty ledger
		return out, true
	}
	if strings.Contains(string(argv), `"amend-diff"`) || strings.Contains(string(argv), `"design-reports"`) || strings.Contains(string(argv), `"spec"`) {
		return redesignLedgerReads(d)
	}
	if strings.Contains(string(argv), `"freeze-read"`) { // the freeze's read-back: nothing pending
		out, _ := json.Marshal(shell.Result{Stdout: `{"tree":[{"id":"e1","issue_type":"epic","status":"open"}],"children":{}}`})
		return out, true
	}
	if strings.Contains(string(argv), "scope-tree") {
		out, _ := json.Marshal(shell.Result{Stdout: `[{"id":"e1","issue_type":"epic","status":"open"}]`})
		return out, true
	}
	if strings.Contains(string(argv), `"level-ancestors"`) { // every parent is in the labelled tree
		out, _ := json.Marshal(shell.Result{Stdout: "[]"})
		return out, true
	}
	if strings.Contains(string(argv), `"scope-decisions"`) { // the identity line, no history yet
		var a []string
		_ = json.Unmarshal(argv, &a)
		out, _ := json.Marshal(shell.Result{Stdout: a[len(a)-1] + "\n"})
		return out, true
	}
	if strings.Contains(string(argv), `"scope-history"`) || strings.Contains(string(argv), `"scope-usage"`) || strings.Contains(string(argv), `"kept-brief-declined"`) || strings.Contains(string(argv), `"brief-gates"`) || strings.Contains(string(argv), `"fix-plan"`) || strings.Contains(string(argv), `"cursor-excluded"`) {
		out, _ := json.Marshal(shell.Result{})
		return out, true
	}
	if strings.Contains(string(argv), ".report.json") {
		b, _ := json.Marshal(roastResult("Blocking", nil, roastFinding("Blocking", "spec.md:1")))
		out, _ := json.Marshal(shell.Result{Stdout: string(b)})
		return out, true
	}
	if strings.Contains(string(argv), `"cat"`) {
		out, _ := json.Marshal(shell.Result{Stdout: "root spec baseline"})
		return out, true
	}
	if strings.Contains(string(argv), "local-cursor") {
		out, _ := json.Marshal(shell.Result{Stdout: "next: none · depth: 0 · count: 1 · tripwire: none\n"})
		return out, true
	}
	for _, name := range []string{"coverage-inputs", "coverage-precheck", "graph-shape"} {
		if strings.Contains(string(argv), name) {
			out, _ := json.Marshal(shell.Result{Stdout: "stdout of " + name + "\n"})
			return out, true
		}
	}
	return nil, false
}

// The coverage steps' typed results: one requirement mapped by both reviewers, no findings.
var (
	coverageCanonSample  = CoverageCanonResult{Requirements: []CoverageRequirement{{ID: "R1", Text: "the outcome", Source: "human", SourceRef: "run goal"}}}
	coverageReviewSample = CoverageReviewResult{Requirements: []CoverageMapping{{ID: "R1", Tasks: []string{"t1"}}}, Findings: []CoverageFinding{}, NeedsSpec: []string{}}
	coverageUnionSample  = CoverageUnionResult{Valid: 2, Findings: []CoverageFinding{}}
)

// designThroughCoverage scripts a root run from the brainstorm to the end of a
// one-round coverage loop that changed nothing.
func designThroughCoverage() []wftest.Step {
	return []wftest.Step{
		wftest.SubmitAt("RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}}),
		wftest.SubmitAt("KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"}),
		wftest.SubmitAt("Decompose", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", promoOut{Status: promoComplete, Rows: []promoRow{}}),
		wftest.SubmitAt("CoverageCanon", coverageCanonSample),
		wftest.SubmitAt("CoverageReview", coverageReviewSample),
		wftest.SubmitAt("CoverageReview2", coverageReviewSample),
		wftest.SubmitAt("CoverageUnion", coverageUnionSample),
		wftest.SubmitAt("CoverageApply", coverageApplied{}),
	}
}

// designHarness runs super-design as a child of a one-state parent, as the top
// level does, mapping each design outcome to a terminal of the same name.
func designHarness(handedIn string, configure ...func(DesignInput) DesignInput) *wf.Def {
	d := wf.New("design-harness")
	opts := wf.Options[Options](d)
	sub := wf.NewSub[harnessRun](d, buildDesign(fakeRoast()), func(c wf.Ctx) DesignInput {
		in := DesignInput{Goal: "demo goal", EpicID: handedIn, Options: wf.OptionsOf(c, opts), IntegrationWorktree: "/wt"}
		if len(configure) != 0 {
			return configure[0](in)
		}
		return in
	})
	ready := wf.NewTerminal[DesignReady](d, wf.Success)
	review := wf.NewTerminal[DesignReview](d, wf.Success)
	capped := wf.NewTerminal[DesignCappedBlocking](d, wf.Stopped)
	stopped := wf.NewTerminal[DesignStopped](d, wf.Stopped)
	sub.Exits(
		wf.OnExit[DesignReady](sub.To(ready, "ready")),
		wf.OnExit[DesignReview](sub.To(review, "design review")),
		wf.OnExit[DesignCappedBlocking](sub.To(capped, "capped")),
		wf.OnExit[DesignStopped](sub.To(stopped, "stopped")),
	)
	return d
}

func runDesign(t *testing.T, o Options, w *wftest.World, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	return runDesignFrom(t, "", o, w, steps...)
}

func runDesignFrom(t *testing.T, handedIn string, o Options, w *wftest.World, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	return runDesignWithParams(t, handedIn, o, w, nil, steps...)
}

func runDesignWithParams(t *testing.T, handedIn string, o Options, w *wftest.World, overrides map[string]string, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt", "runTag": "demo-tag"}
	for k, v := range overrides {
		params[k] = v
	}
	return wftest.New(designHarness(handedIn), wftest.WithOptions(o), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params),
		wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
}

// visitsOf counts the arrivals at a state of the design child.
func visitsOf(tr *wftest.Trace, state string) int {
	n := 0
	for _, s := range tr.Route() {
		if s == "super-design/"+state {
			n++
		}
	}
	return n
}

func autoAnswered(t *testing.T, tr *wftest.Trace) []string {
	t.Helper()
	var out []string
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalAutoAnswered {
			var d wf.AutoAnsweredData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			out = append(out, d.Answer)
		}
	}
	return out
}

func TestDesignHandsOffReady(t *testing.T) {
	steps := append(designThroughCoverage(),
		roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", stepBackLocal()),
		proposeStep(), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(Converged, 0, "/records/demo-roast-design-2.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}),
	)
	w := designWorld(bd.Issue{ID: "l1"})
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)

	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}
	if n := visitsOf(tr, "DesignRoast"); n != 2 {
		t.Errorf("DesignRoast entered %d times, want 2 (not converged, then converged)", n)
	}
	for _, s := range []string{"Launch", "LaunchRoot"} {
		want := 1
		if s == "LaunchRoot" {
			want = 0
		}
		if n := visitsOf(tr, s); n != want {
			t.Errorf("%s entered %d times, want %d: a fresh run reads no root epic", s, n, want)
		}
	}
	if got := autoAnswered(t, tr); len(got) != 1 || got[0] != string(splitApply) {
		t.Errorf("auto-answered gates %v, want [apply] (the top split; the cap gate was never reached)", got)
	}
	// The ledger was rebuilt from the one report of round 1, as a --report flag
	// on stdin (S3a: never shell text).
	var ledgerStdin string
	for _, e := range wftest.Applied(w) {
		if argv := argvString(e); strings.Contains(argv, "--loop design") {
			ledgerStdin, _ = e.Args["stdin"].(string)
		}
	}
	if !strings.Contains(ledgerStdin, "--report 1=demo-roast-design-1.md") {
		t.Errorf("ledger stdin %q lacks round 1's report", ledgerStdin)
	}
	if res := designResultOf(t, tr); res.Outcome != DesignReadyOutcome || res.EpicID != "e1" {
		t.Errorf("design result %+v, want outcome ready with the epic id Decompose reported", res)
	}
	for _, e := range wftest.Applied(w) {
		if a := argvString(e); placeholderRe.MatchString(a) {
			t.Errorf("applied command carries an unbound placeholder: %q", a)
		}
	}
	// Every bead past the root epic is filed under it, with its sp: root label.
	filed := 0
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "bd" || e.Op != "create" {
			continue
		}
		b, _ := json.Marshal(e.Args["issue"])
		var is struct{ Title, Type, Parent, RootLabel string }
		_ = json.Unmarshal(b, &is)
		if is.Type == "epic" {
			continue
		}
		filed++
		if is.Parent != "e1" || is.RootLabel != "sp:e1" {
			t.Errorf("bead %q filed with parent %q root label %q, want e1 and sp:e1", is.Title, is.Parent, is.RootLabel)
		}
	}
	// The Decompose and Fix agents file their beads themselves (bd, per their
	// prompts), so the engine files none past the epic with one leaf and no sweep.
	if filed != 0 {
		t.Errorf("%d beads filed by the engine past the root epic, want 0", filed)
	}
	// The keys step runs before the ledger and writes the file step-back-check reads.
	assertOrder(t, tr.Route(), "ReportsArg", "StepKeys", "StepLedger", "Step1", "StepCheck")
}

// argvString joins the argv of an applied shell command, or returns "".
// runFieldArgv is a run.md field write's argv in runFieldScript's shape
// (field, value, path): a text field, whose value rides stdin
// (runFieldTextScript), is shown with its value in argv, so a test reads
// both the same way.
func runFieldArgv(e wf.ExternalEffect) []string {
	raw, err := json.Marshal(e.Args["argv"])
	if err != nil || e.Adapter != "shell" {
		return nil
	}
	var argv []string
	_ = json.Unmarshal(raw, &argv)
	if len(argv) == 6 && argv[2] == runFieldTextScript {
		stdin, _ := e.Args["stdin"].(string)
		return []string{argv[0], argv[1], runFieldScript, argv[3], argv[4], stdin, argv[5]}
	}
	return argv
}

func argvString(e wf.ExternalEffect) string {
	if e.Adapter != "shell" {
		return ""
	}
	argv := runFieldArgv(e)
	// The run.md writer scripts are fixed text; the argv after them is the data.
	a := strings.Join(argv, " ")
	a = strings.ReplaceAll(a, runFieldScript, "<run-field-script>")
	a = strings.ReplaceAll(a, runPhaseScript, "<run-phase-script>")
	a = strings.ReplaceAll(a, runBucketsScript, "<run-buckets-script>")
	a = strings.ReplaceAll(a, treeDumpScript, "<tree-dump-script>")
	a = strings.ReplaceAll(a, progressLaunchScript, "<progress-launch-script>")
	return strings.ReplaceAll(a, runMDCreateScript, "<run-md-script>")
}

func assertOrder(t *testing.T, route []string, states ...string) {
	t.Helper()
	at := 0
	for _, s := range states {
		i := slices.Index(route[at:], "super-design/"+s)
		if i < 0 {
			t.Errorf("route lacks %s after %v: %v", s, route[:at], route)
			return
		}
		at += i + 1
	}
}

func TestDesignSkipPlanRoast(t *testing.T) {
	steps := append(designThroughCoverage(), wftest.SubmitAt("GraphJudge", graphProposal{}))
	w := designWorld()
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)

	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}
	if n := visitsOf(tr, "DesignRoast"); n != 0 {
		t.Errorf("DesignRoast entered %d times, want 0 under skipPlanRoast", n)
	}
	var phase string
	for _, e := range wftest.Applied(w) {
		if a := argvString(e); strings.Contains(a, "<run-phase-script> run-field phase ") {
			phase = a
		}
	}
	if !strings.Contains(phase, "run-field phase roast-design (skipped) ") {
		t.Errorf("phase write %q lacks the skipped token", phase)
	}
	if n := visitsOf(tr, "Sweep"); n != 1 {
		t.Errorf("Sweep entered %d times, want 1", n)
	}
}

func TestDesignHandedInRoot(t *testing.T) {
	root := func(status bd.Status) *wftest.World {
		w := designWorld()
		wftest.Set(w, bd.Show("e1"), bd.Issue{ID: "e1", Status: status})
		return w
	}
	open := runDesignFrom(t, "e1", Options{}, root(bd.Open), wftest.SubmitAt("RootBrainstorm", brainstormOut{}))
	if visitsOf(open, "LaunchRoot") != 1 || visitsOf(open, "KeyAbs") != 1 {
		t.Errorf("an open handed-in root: route %v, want LaunchRoot then on to KeyAbs", open.Route())
	}
	closed := runDesignFrom(t, "e1", Options{}, root(bd.Closed), wftest.Resume())
	if got := closed.Terminal(); got != "DesignStopped" || visitsOf(closed, "RootBrainstorm") != 0 {
		t.Errorf("a closed handed-in root: terminal %q route %v, want DesignStopped before the brainstorm", got, closed.Route())
	}
}

func TestDesignCoverageRoundTwo(t *testing.T) {
	steps := designThroughCoverage()
	steps = append(steps[:len(steps)-1],
		wftest.SubmitAt("CoverageApply", coverageApplied{TreeChanged: true}),
		wftest.SubmitAt("CoverageCanon", coverageCanonSample),
		wftest.SubmitAt("CoverageReview", coverageReviewSample),
		wftest.SubmitAt("CoverageReview2", coverageReviewSample),
		wftest.SubmitAt("CoverageUnion", coverageUnionSample),
		wftest.SubmitAt("CoverageApply", coverageApplied{}),
		wftest.SubmitAt("GraphJudge", graphProposal{}))
	w := designWorld()
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)
	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}
	var diverge []string
	for _, e := range wftest.Applied(w) {
		if a := argvString(e); strings.Contains(a, "coverage-divergence") {
			diverge = append(diverge, a[strings.Index(a, "coverage-divergence"):])
		}
	}
	want := []string{
		"coverage-divergence /records/coverage-findings-round-1.md /records/coverage-findings-round-1.md",
		"coverage-divergence /records/coverage-findings-round-1.md /records/coverage-findings-round-2.md",
	}
	if !slices.Equal(diverge, want) {
		t.Errorf("divergence runs %q, want %q", diverge, want)
	}
	if n := visitsOf(tr, "Coverage"); n != 2 {
		t.Errorf("Coverage entered %d times, want 2 rounds", n)
	}
}

func TestCoverageRoundTwoPreservesRecordedSources(t *testing.T) {
	human := CoverageRequirement{ID: "R1", Text: "timeout preserves the permitted floor", Source: "human", SourceRef: "B4"}
	draft := CoverageRequirement{ID: "R2", Text: "paired outcomes ledger", Source: "design", SourceRef: "Draft evidence"}
	canon := func(draft CoverageRequirement, newRows ...CoverageRequirement) CoverageCanonResult {
		return CoverageCanonResult{Requirements: append([]CoverageRequirement{human, draft}, newRows...)}
	}
	omitted := draft
	omitted.Source, omitted.SourceRef = "", ""
	relabeled := draft
	relabeled.Source, relabeled.SourceRef = "human", "B4"
	newUnsourced := CoverageRequirement{ID: "R3", Text: "classifier"}
	newSourced := newUnsourced
	newSourced.Source, newSourced.SourceRef = "design", "Research"
	review := CoverageReviewResult{
		Requirements: []CoverageMapping{
			{ID: "R1", Tasks: []string{"t1"}}, {ID: "R2", Tasks: []string{"t1"}},
			{ID: "R-new", Text: "classifier", Source: "design", SourceRef: "Research", Tasks: []string{}},
		},
		Findings: []CoverageFinding{}, NeedsSpec: []string{},
	}

	steps := append(designThroughCoverage()[:4],
		wftest.SubmitAt("CoverageCanon", canon(draft)),
		wftest.SubmitAt("CoverageReview", review),
		wftest.SubmitAt("CoverageReview2", review),
		wftest.SubmitAt("CoverageUnion", coverageUnionSample),
		wftest.SubmitAt("CoverageApply", coverageApplied{TreeChanged: true}),
		wftest.ValidateAt("CoverageCanon", canon(omitted)),
		wftest.ValidateAt("CoverageCanon", canon(relabeled)),
		wftest.ValidateAt("CoverageCanon", canon(draft, newUnsourced)),
		wftest.ValidateAt("CoverageCanon", canon(draft, newSourced)),
	)
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true, RequireObligation: true}, designWorld(), steps...)
	validations := tr.Validations()
	if len(validations) != 4 {
		t.Fatalf("got %d round-two validations, want 4; route %v", len(validations), tr.Route())
	}
	for i, want := range []string{"retain its recorded source", "retain its recorded source", "R3 needs source and sourceRef"} {
		got := validations[i].Result
		if got.Class != wf.Refused || !strings.Contains(strings.Join(got.Refusal, " "), want) {
			t.Errorf("validation %d: %+v, want refusal containing %q", i+1, got, want)
		}
	}
	if got := validations[3].Result; got.Class == wf.Refused {
		t.Errorf("copy of recorded provenance plus sourced proposal: %+v, want accepted", got)
	}
}

func TestCoverageRoundTwoCanReadTheCanonAfterReviewStops(t *testing.T) {
	steps := append(designThroughCoverage()[:4],
		wftest.SubmitAt("CoverageCanon", coverageCanonSample),
		failAt("CoverageReview", wf.FailBlocked, "reviewer unavailable"),
		wftest.ValidateAt("CoverageCanon", coverageCanonSample),
	)
	w := designWorld()
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true, RequireObligation: true}, w, steps...)
	if len(tr.Validations()) != 1 || tr.Validations()[0].Result.Class == wf.Refused {
		t.Fatalf("round-two canonical copy could not be validated after review stopped; route %v", tr.Route())
	}
	for _, effect := range wftest.Applied(w) {
		if strings.Contains(argvString(effect), "coverage-file /records/coverage-round-1-requirements.md") {
			return
		}
	}
	t.Fatal("the accepted first-round canon must be written before the reviewers, so round two can read it")
}

// designResultOf reads the DesignResult the design child ended with.
func designResultOf(t *testing.T, tr *wftest.Trace) DesignResult {
	t.Helper()
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalChildSettled {
			continue
		}
		var d wf.ChildSettledData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.State != "harnessRun" {
			continue
		}
		var res DesignResult
		if err := tr.DecodeValue(d.Result, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	t.Fatal("the design child never ended")
	return DesignResult{}
}

// stubScan returns the func literals of file that can only return nothing: a
// body that is one return of nil and empty composite literals.
func stubScan(t *testing.T, file string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	ast.Inspect(f, func(n ast.Node) bool {
		fl, ok := n.(*ast.FuncLit)
		if !ok || len(fl.Body.List) != 1 {
			return true
		}
		ret, ok := fl.Body.List[0].(*ast.ReturnStmt)
		if !ok {
			return true
		}
		stub := true
		for _, r := range ret.Results {
			switch x := r.(type) {
			case *ast.Ident:
				stub = stub && x.Name == "nil"
			case *ast.CompositeLit:
				stub = stub && len(x.Elts) == 0
			default:
				stub = false
			}
		}
		if stub {
			found = append(found, fset.Position(fl.Pos()).String())
		}
		return true
	})
	return found
}

func TestNoStubYieldInDesign(t *testing.T) {
	if stubs := stubScan(t, "design.go"); len(stubs) != 0 {
		t.Errorf("stub yields or always-nil checks in design.go: %v", stubs)
	}
}

// Every file the coverage tally and divergence scripts read is rendered once
// from typed results. The canon file precedes the reviewers. The remaining
// records are written on the union's edge before the tally runs.
func TestCoverageInputsProduced(t *testing.T) {
	steps := append(designThroughCoverage(), wftest.SubmitAt("GraphJudge", graphProposal{}))
	w := designWorld()
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)
	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}
	run := "/records/"
	canon, r1, r2, findings := run+"coverage-round-1-requirements.md", run+"coverage-round-1-review-1.md",
		run+"coverage-round-1-review-2.md", run+"coverage-findings-round-1.md"
	issued := firstIssued(t, tr)
	for _, state := range []string{"CoverageCanon", "CoverageReview", "CoverageReview2", "CoverageUnion"} {
		in, ok := issued[state]
		if !ok {
			t.Errorf("%s was never issued; route %v", state, tr.Route())
			continue
		}
		for _, path := range []string{canon, r1, r2, findings} {
			if strings.Contains(in.Prompt, path) && state != "CoverageCanon" {
				t.Errorf("%s instruction names %s, a file the workflow renders", state, path)
			}
		}
	}
	assertOrder(t, tr.Route(), "CoveragePre", "CoverageCanon", "CoverageReview", "CoverageReview2", "CoverageUnion", "CoverageTally", "CoverageDiverge", "CoverageApply")
	var tally, diverge string
	var rendered []string
	for _, e := range wftest.Applied(w) {
		a := argvString(e)
		switch {
		case strings.Contains(a, "requirements-tally"):
			tally = a
		case strings.Contains(a, "coverage-divergence"):
			diverge = a
		case strings.Contains(a, "coverage-file"):
			rendered = append(rendered, a)
		}
	}
	for _, path := range []string{canon, r1, r2, findings} {
		n := 0
		for _, a := range rendered {
			if strings.HasSuffix(a, "coverage-file "+path) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s rendered %d times, want once; effects %q", path, n, rendered)
		}
	}
	if !strings.HasSuffix(tally, "requirements-tally "+canon+" "+r1+" "+r2) {
		t.Errorf("tally argv %q does not read the rendered files", tally)
	}
	if !strings.HasSuffix(diverge, "coverage-divergence "+findings+" "+findings) {
		t.Errorf("divergence argv %q does not read the rendered findings file", diverge)
	}
	produced := map[string]string{}
	for _, s := range designView(t).States {
		for _, a := range s.Produces {
			produced[a] = s.Name
		}
	}
	for a, want := range map[string]string{"coverage-requirements": "CoverageCanon", "coverage-review-1": "CoverageReview",
		"coverage-review-2": "CoverageReview2", "coverage-findings": "CoverageUnion"} {
		if produced[a] != want {
			t.Errorf("artifact %s produced by %q, want %s", a, produced[a], want)
		}
	}
}

func TestDesignHintsAndPromptFiles(t *testing.T) {
	files := map[string]string{
		"RootBrainstorm": "root-brainstorm-prompt.md", "Decompose": "decompose-prompt.md", "Descend": "descend-prompt.md",
		"KeyAbs": "key-abstractions-prompt.md", "PromoReview": "promotion-reviewer-prompt.md",
		"CoverageCanon": "coverage-canon-prompt.md", "CoverageUnion": "coverage-union-prompt.md", "CoverageApply": "coverage-apply-prompt.md", "Fix": "design-fix-prompt.md",
		"CoverageReview": "coverage-reviewer-prompt.md", "CoverageReview2": "coverage-reviewer-prompt.md", "Step1": "step-back-prompt.md", "GraphJudge": "graph-pass-prompt.md",
	}
	for _, s := range designView(t).States {
		switch s.Kind {
		case "agent":
			wantTier := "tier=strong"
			if s.Name == "ScopeReason" {
				wantTier = "tier=light"
			}
			if s.Dispatch != wantTier {
				t.Errorf("%s dispatch %q, want %s", s.Name, s.Dispatch, wantTier)
			}
			if f, ok := files[s.Name]; ok && s.Prompt != "{assets}/super-design/"+f {
				t.Errorf("%s prompt %q, want the skills-root file %s", s.Name, s.Prompt, f)
			}
		case "command":
			if s.Dispatch != "" {
				t.Errorf("command %s carries dispatch hints %q", s.Name, s.Dispatch)
			}
		}
	}
}

func TestDesignSweepBead(t *testing.T) {
	sweepIssue := bd.Issue{ID: "s1", Title: "Integration sweep: demo"}
	// run returns the sweep titles the engine created and the dependency pairs
	// (dependent, blocker) it added. A created sweep shows up in the next list.
	run := func(preexisting bool, leaves ...bd.Issue) (created []string, deps [][2]string) {
		w := designWorld(leaves...)
		list := append([]bd.Issue{}, leaves...)
		if preexisting {
			list = append(list, sweepIssue)
		}
		wftest.Set(w, bd.ListByLabel("sp:e1"), list)
		// The hooks run under the world's lock, so they only flip a flag.
		filed := false
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			if e.Adapter == "bd" && e.Op == "create" {
				raw, _ := json.Marshal(e.Args["issue"])
				filed = filed || strings.Contains(string(raw), `"Title":"Integration sweep:`)
			}
		})
		gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if !filed || d.Adapter != "bd" || d.Op != "list" {
				return designScriptReads(d)
			}
			b, _ := json.Marshal(append(list, sweepIssue))
			return b, true
		})
		tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w,
			append(designThroughCoverage(), wftest.SubmitAt("GraphJudge", graphProposal{}))...)
		if got := tr.Terminal(); got != "DesignReady" {
			t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
		}
		for _, e := range wftest.Applied(w) {
			if e.Adapter != "bd" {
				continue
			}
			switch e.Op {
			case "create":
				b, _ := json.Marshal(e.Args["issue"])
				var is struct{ Title, Description string }
				_ = json.Unmarshal(b, &is)
				if strings.HasPrefix(is.Title, "Integration sweep:") {
					created = append(created, is.Title)
					if is.Description == "" {
						t.Errorf("sweep bead %q has no description", is.Title)
					}
				}
			case "dep_add":
				dep, _ := e.Args["dependent"].(string)
				blk, _ := e.Args["blocker"].(string)
				deps = append(deps, [2]string{dep, blk})
				if reason, _ := e.Args["reason"].(string); reason != "blocked-by "+blk+": consumes all leaves (integration sweep)" {
					t.Errorf("sweep dep reason %q does not name its blocker %q", reason, blk)
				}
			}
		}
		return created, deps
	}
	wantDeps := [][2]string{{"s1", "l1"}, {"s1", "l2"}}
	two := []bd.Issue{{ID: "l1"}, {ID: "l2"}}
	created, deps := run(false, two...)
	if !slices.Equal(created, []string{"Integration sweep: demo"}) || !slices.Equal(deps, wantDeps) {
		t.Errorf("two leaves, no sweep: created %q deps %v, want the one sweep blocked on both leaves", created, deps)
	}
	created, deps = run(true, two...)
	if len(created) != 0 || !slices.Equal(deps, wantDeps) {
		t.Errorf("two leaves, sweep already filed: created %q deps %v, want it adopted (none created) and wired", created, deps)
	}
	// The epic and the sweep itself are not leaves.
	created, deps = run(true, bd.Issue{ID: "l1"}, bd.Issue{ID: "e1", Type: "epic"})
	if len(created) != 0 || len(deps) != 0 {
		t.Errorf("one leaf plus the epic and a sweep: created %q deps %v, want no sweep work", created, deps)
	}
	created, deps = run(false, bd.Issue{ID: "l1"})
	if len(created) != 0 || len(deps) != 0 {
		t.Errorf("one leaf: created %q deps %v, want no sweep", created, deps)
	}
	// E1 (hermes-ds rung 3c): the sweep was promoted, its one-child copy
	// demoted and closed. Only the open tasks outside the sweep are leaves:
	// not the sweep's closed descendant, not another closed bead, not a
	// blocker bead.
	created, deps = run(true, bd.Issue{ID: "l1"}, bd.Issue{ID: "l2"},
		bd.Issue{ID: "s1.1", Parent: "s1", Status: bd.Closed},
		bd.Issue{ID: "l3", Status: bd.Closed},
		bd.Issue{ID: "b1", Labels: []string{labelBlocker}},
		bd.Issue{ID: "b2", Labels: []string{kindLabel(kindBlocker)}},
		bd.Issue{ID: "v1", Labels: []string{kindLabel(kindVerifyElsewhere)}})
	if len(created) != 0 || !slices.Equal(deps, wantDeps) {
		t.Errorf("after a demoted sweep copy: created %q deps %v, want only the open leaves %v", created, deps, wantDeps)
	}
}

// TestKeyAbsEdgeAppliesTheSection: the KeyAbs edge inserts the returned section
// into the spec before the commit, so the commit carries it.
func TestKeyAbsEdgeAppliesTheSection(t *testing.T) {
	tr := runDesign(t, Options{Autonomous: true}, designWorld(), designThroughCoverage()[:3]...)
	var ops []string
	var apply wf.EffectData
	for _, r := range records(tr, wf.JournalEffectIntent) {
		var d wf.EffectIntentData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		e := d.Effect
		if strings.Contains(e.Key, "key-abstractions-apply") {
			apply = e
		}
		if len(ops) < 2 && (strings.Contains(e.Key, "key-abstractions") || e.Op == "create") {
			ops = append(ops, e.Adapter+"."+e.Op+":"+e.Key)
		}
	}
	if len(ops) < 2 || !strings.HasPrefix(ops[0], "shell.run:") || !strings.Contains(ops[0], "key-abstractions-apply") ||
		!strings.HasPrefix(ops[1], "git.commit:") {
		t.Fatalf("first KeyAbs effects %v, want shell.run key-abstractions-apply then git.commit", ops)
	}
	// The section is the agent's text: it rides stdin, never argv (S3a).
	argv, _ := json.Marshal(apply.Args["argv"])
	if stdin, _ := apply.Args["stdin"].(string); !strings.Contains(stdin, "No new abstractions; extends demo.") || strings.Contains(string(argv), "No new abstractions") {
		t.Errorf("apply argv %s, stdin %q: want the section text on stdin only", argv, apply.Args["stdin"])
	}
}

func TestKeyAbsAnswerWithoutHeadingRefused(t *testing.T) {
	tr := runDesign(t, Options{}, designWorld(),
		wftest.SubmitAt("RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}}),
		wftest.SubmitAt("KeyAbs", keyAbsOut{Section: "abstractions: none"}))
	wftest.AssertClass(t, tr, "KeyAbs", wf.Refused)
}

// TestKeyAbsApplyScript runs the apply script on temp files.
func TestKeyAbsApplyScript(t *testing.T) {
	needBash(t)
	apply := func(spec, section string) (string, error) {
		path := filepath.Join(t.TempDir(), "spec.md")
		if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", "-c", keyAbsApplyScript, "key-abs-apply", path)
		cmd.Stdin = strings.NewReader(section)
		_, err := cmd.CombinedOutput()
		b, _ := os.ReadFile(path)
		return string(b), err
	}
	const sec = "## Key abstractions\n\n- X: owns y.\n"
	got, err := apply("## Goal\n\ng\n\n## Post-Implementation Notes\n\nn\n", sec)
	want := "## Goal\n\ng\n\n## Key abstractions\n\n- X: owns y.\n\n## Post-Implementation Notes\n\nn\n"
	if err != nil || got != want {
		t.Errorf("(a) err %v spec:\n%q\nwant:\n%q", err, got, want)
	}
	got, err = apply("## Goal\n\ng\n", sec)
	want = "## Goal\n\ng\n\n## Key abstractions\n\n- X: owns y."
	if err != nil || strings.TrimRight(got, "\n") != want {
		t.Errorf("(b) err %v spec:\n%q\nwant:\n%q", err, got, want)
	}
	again, err := apply(got, sec)
	if err != nil || again != got {
		t.Errorf("(c) rerun err %v changed the spec:\n%q\n->\n%q", err, got, again)
	}
	hostile := "## Key abstractions\n\n$HOME %s \\n back\\slash\n"
	got, err = apply("## Goal\n", hostile)
	if err != nil || !strings.Contains(got, "\n## Key abstractions\n\n$HOME %s \\n back\\slash\n") ||
		strings.HasSuffix(got, "\n\n") {
		t.Errorf("(d) err %v spec %q: section not kept verbatim", err, got)
	}
	const orig = "## Goal\n\ng\n"
	got, err = apply(orig, "no heading here\n")
	if err == nil || got != orig {
		t.Errorf("(e) err %v spec %q, want refusal and the spec untouched", err, got)
	}
}

// A degraded design roast's result confirms nothing because the reporter
// failed: its keys are unreadable, and the round never reaches Step 1 with
// empty keys.
func TestDesignDegradedRoastKeysAreUnreadable(t *testing.T) {
	steps := append(designThroughCoverage(), roastRound(Degraded, 0, "/records/demo-roast-design-1.md"))
	w := designWorld(bd.Issue{ID: "l1"})
	b, _ := json.Marshal(roastResult("Should-fix", []string{RoastDegradedQualifier}))
	degraded, _ := json.Marshal(shell.Result{Stdout: string(b)})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), ".report.json") {
			return degraded, true
		}
		return designScriptReads(d)
	})
	// The autonomous run records the round as a gap and takes the roast exit
	// (TestDegradedDesignRoastRoundIsAGap); it never reaches Step 1.
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if visitsOf(tr, "StepKeys") == 0 || visitsOf(tr, "Step1") != 0 || visitsOf(tr, "StepKeysSpent") != 1 {
		t.Errorf("a degraded design roast was read as empty keys: terminal %q route %v", tr.Terminal(), tr.Route())
	}
}

// promoIssuesSteps scripts a root run to its first promotion review, which
// says ISSUES with the given findings.
func promoIssuesSteps() []wftest.Step {
	return []wftest.Step{
		wftest.SubmitAt("RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}}),
		wftest.SubmitAt("KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"}),
		wftest.SubmitAt("Decompose", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"t1 lacks a spec"}}),
	}
}

func TestDesignPromoIssuesRepairThenPromotion(t *testing.T) {
	steps := append(promoIssuesSteps(),
		wftest.SubmitAt("PromoRepair", designPlan{EpicID: "e1", Items: []WorkItem{{Title: "t1", Size: leafSizeForTest()}}}),
		wftest.SubmitAt("PromoReview", promoOut{Status: promoComplete, Rows: promotionRowsForTest([]string{"c1"})}),
	)
	steps = append(steps, designThroughCoverage()[4:]...)
	steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))
	w := designWorld(bd.Issue{ID: "l1"})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, map[string]any{"id": "c1", "parent": "e1", "issue_type": "task", "title": "t1", "metadata": map[string]any{metaSize: leafSizeForTest()}})
		}
		return designScriptReads(d)
	})
	steps[2] = wftest.SubmitAt("Decompose", designPlan{EpicID: "e1", Items: []WorkItem{{Title: "t1", Size: leafSizeForTest()}}})
	steps[3] = wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Rows: leafRowsForTest("c1"), Issues: []string{"t1 lacks a spec"}})
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)

	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}
	if n := visitsOf(tr, "PromoRepair"); n != 1 {
		t.Errorf("PromoRepair entered %d times, want 1", n)
	}
	assertOrder(t, tr.Route(), "PromoReview", "PromoRepair", "PromoReview", "ApplyPromo")
	// The repair edge dumps the tree before the fresh review: the dump the second
	// review reads is written after the repair, not the one from the decompose.
	var dumps []string
	for _, e := range wftest.Applied(w) {
		if strings.Contains(argvString(e), "<tree-dump-script>") {
			dumps = append(dumps, fmt.Sprint(e.Key))
		}
	}
	repairAt, initialAt := -1, -1
	for i, k := range dumps {
		if strings.Contains(k, "tree-dump/promo-repair/") && repairAt < 0 {
			repairAt = i
		}
		if strings.HasPrefix(k, "tree-dump/promo/") && initialAt < 0 {
			initialAt = i
		}
	}
	if initialAt < 0 || repairAt <= initialAt {
		t.Errorf("tree dumps %v: want the repair's dump after the decompose's", dumps)
	}
	for _, e := range designState(t, "PromoRepair").Edges {
		if e.To == "PromoRepair" {
			t.Errorf("PromoRepair has a self-edge: %+v", e)
		}
	}
	for _, e := range designState(t, "PromoReview").Edges {
		if e.To == "PromoReview" {
			t.Errorf("PromoReview has a self-edge: %+v", e)
		}
	}
}

// An off-spec promotion status (upper-case ISSUES, empty) matches no enum case:
// the engine refuses it and the review retries; it never reaches ApplyPromo.
func TestDesignPromoOffSpecStatusRefusedNotApplied(t *testing.T) {
	for _, bad := range []promoStatus{"ISSUES", ""} {
		steps := script(
			wftest.SubmitAt("RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}}),
			wftest.SubmitAt("KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"}),
			wftest.SubmitAt("Decompose", designPlan{EpicID: "e1"}),
			exhaust(2, wftest.SubmitAt("PromoReview", promoOut{Status: bad, Issues: []string{"x"}})),
		)
		tr := runDesign(t, Options{Autonomous: true}, designWorld(), steps...)
		if n := visitsOf(tr, "ApplyPromo"); n != 0 {
			t.Errorf("status %q: ApplyPromo entered %d times, want 0; route %v", bad, n, tr.Route())
		}
		if n := visitsOf(tr, "PromoRepair"); n != 0 {
			t.Errorf("status %q: PromoRepair entered %d times, want 0", bad, n)
		}
		if n := tr.RetriesSpent(); n < 1 {
			t.Errorf("status %q: %d refusals spent, want the off-spec status refused", bad, n)
		}
		// The retries run out at PromoReviewSpent: the autonomous run goes on
		// with nothing promoted (design_spent_test.go).
		if got := tr.Terminal(); got == "DesignStopped" || visitsOf(tr, "PromoReviewSpent") != 1 {
			t.Errorf("status %q: terminal %q, want the spent review routed on after the retries run out; route %v", bad, got, tr.Route())
		}
	}
}

// The promotion loop follows the run's depth (fix-loop-depth §4): FixRounds
// fix rounds, the cycle's third a forced step-back, then the open findings
// are parked and the last review's verdicts applied. It never stops design.
func TestPromotionLoopFollowsTheDepthSchedule(t *testing.T) {
	for _, tc := range []struct {
		depth string
		want  []string // the fix rounds, in order
	}{
		{"quick", []string{"PromoRepair", "PromoRepair"}},
		{"standard", []string{"PromoRepair", "PromoRepair", "PromoStepBack", "PromoRepair", "PromoRepair"}},
		{"deep", []string{"PromoRepair", "PromoRepair", "PromoStepBack", "PromoRepair", "PromoRepair", "PromoStepBack", "PromoRepair", "PromoRepair"}},
		{"3", []string{"PromoRepair", "PromoRepair", "PromoStepBack", "PromoRepair", "PromoRepair", "PromoStepBack", "PromoRepair", "PromoRepair", "PromoStepBack", "PromoRepair", "PromoRepair"}},
		{"0", []string{"PromoRepair", "PromoRepair"}},
	} {
		t.Run(tc.depth, func(t *testing.T) {
			steps := promoIssuesSteps()
			for i, state := range tc.want {
				steps = append(steps, wftest.SubmitAt(state, designPlan{EpicID: "e1"}),
					wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{fmt.Sprintf("finding of review %d", i+2)}}))
			}
			tr := runDesignWithParams(t, "", Options{Autonomous: true}, designWorld(), map[string]string{DepthParam: tc.depth}, steps...)
			var fixes []string
			for _, st := range tr.Route() {
				if st == "super-design/PromoRepair" || st == "super-design/PromoStepBack" {
					fixes = append(fixes, strings.TrimPrefix(st, "super-design/"))
				}
			}
			if !slices.Equal(fixes, tc.want) {
				t.Errorf("fix rounds %v, want %v", fixes, tc.want)
			}
			route := tr.Route()
			park := slices.Index(route, "super-design/PromoStopWrite")
			if tr.Terminal() == "DesignStopped" || park < 0 || visitsOf(tr, "PromoReview") != len(tc.want)+1 ||
				!slices.Contains(route[park:], "super-design/ApplyPromo") {
				t.Errorf("terminal %q: the last review's ISSUES were not parked on to ApplyPromo: %v", tr.Terminal(), route)
			}
		})
	}
}

// An adopted run has no depth param: it reads as standard.
func TestPromotionLoopWithoutADepthIsStandard(t *testing.T) {
	steps := promoIssuesSteps()
	for _, state := range []string{"PromoRepair", "PromoRepair", "PromoStepBack"} {
		steps = append(steps, wftest.SubmitAt(state, designPlan{EpicID: "e1"}), wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"x"}}))
	}
	tr := runDesign(t, Options{Autonomous: true}, designWorld(), steps...)
	if visitsOf(tr, "PromoStepBack") != 1 || visitsOf(tr, "PromoRepair") < 3 {
		t.Errorf("no depth did not run the standard schedule: %v", tr.Route())
	}
}

// The visit caps are backstops past the deepest schedule, and they park.
func TestPromotionAndLocalReviewsCapsParkPastTheDeepestSchedule(t *testing.T) {
	if got, want := designState(t, "PromoReview").MaxVisits, fmt.Sprint(maxFixRounds+1); got != want {
		t.Errorf("PromoReview max visits %q, want %s", got, want)
	}
	var local wf.StateView
	for _, s := range wf.Inspect(localDesign().Def()).States {
		if s.Name == "LocalPromoReview" {
			local = s
		}
	}
	if local.MaxVisits != fmt.Sprint(maxFixRounds+1) {
		t.Errorf("LocalPromoReview max visits %q, want %d", local.MaxVisits, maxFixRounds+1)
	}
	for _, e := range designState(t, "PromoStopWrite").Edges {
		if e.Label == promoIssuesParkedLabel && e.To != "ApplyPromo" {
			t.Errorf("PromoStopWrite parks to %s, want ApplyPromo", e.To)
		}
	}
}

// Every ISSUES review that a fix round handles, and the parked one, is
// written to the promotion ledger with its disposition.
func TestPromotionLedgerRecordsEveryReview(t *testing.T) {
	needBash(t)
	steps := promoIssuesSteps()
	for _, state := range []string{"PromoRepair", "PromoRepair"} {
		steps = append(steps, wftest.SubmitAt(state, designPlan{EpicID: "e1"}), wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"t1 lacks a spec", "t2 has\nno AC"}}))
	}
	w := designWorld()
	var ledger []wf.ExternalEffect
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "promo-ledger/") {
			ledger = append(ledger, e)
		}
	})
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: "quick"}, steps...)
	if len(ledger) != 3 {
		t.Fatalf("%d ledger writes, want 3 (two repairs and the park): %v", len(ledger), tr.Route())
	}
	path := filepath.Join(t.TempDir(), "records", promoLedgerPath)
	for _, e := range append(ledger, ledger[0]) { // a re-applied entry appends nothing
		argv := argvStrings(e.Args["argv"])
		argv[4] = path
		if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
	b, _ := os.ReadFile(path)
	want := "## Review 1: repaired\n- [open] t1 lacks a spec\n<!-- end: ## Review 1: repaired -->\n\n" +
		"## Review 2: repaired\n- [open] t1 lacks a spec\n- [open] t2 has no AC\n<!-- end: ## Review 2: repaired -->\n\n" +
		"## Review 3: parked\n- [parked] t1 lacks a spec\n- [parked] t2 has no AC\n<!-- end: ## Review 3: parked -->\n\n"
	if string(b) != want {
		t.Errorf("ledger:\n%s\nwant:\n%s", b, want)
	}
	// Review round 1: an entry cut short after its heading (an interrupted
	// write) is not done. Replaying the park over a ledger holding only its
	// heading appends the whole entry with its findings.
	cut := filepath.Join(t.TempDir(), promoLedgerPath)
	if err := os.WriteFile(cut, []byte("## Review 3: parked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	argv := argvStrings(ledger[2].Args["argv"])
	argv[4] = cut
	if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
	if b, _ := os.ReadFile(cut); !strings.Contains(string(b), "- [parked] t2 has no AC\n<!-- end: ## Review 3: parked -->") {
		t.Errorf("an interrupted entry was trusted on its heading alone:\n%s", b)
	}
}

func argvStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return slices.Clone(x)
	case []any:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = fmt.Sprint(e)
		}
		return out
	}
	return nil
}

// A5: the graph judge's added edges are applied by the pass (no human), each
// with its blocked-by reason, and the tree is gated again before the design
// is ready.
func TestDesignGraphPassAppliesJudgeEdges(t *testing.T) {
	steps := append(designThroughCoverage(),
		roastRound(Converged, 0, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Proposed: 1, Adds: []graphEdge{{Dependent: "e1.2", Blocker: "e1.1", Artifact: "Api"}}}),
	)
	steps[3] = wftest.SubmitAt("PromoReview", promoOut{Status: promoComplete, Rows: leafRowsForTest("e1.1", "e1.2")})
	w := designWorld(bd.Issue{ID: "l1"})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, dumpBead("e1.1", "api", meta(metaOwns, "Api")), dumpBead("e1.2", "client", meta(metaConsumes, "Api"), blocks("e1.1")))
		}
		return designScriptReads(d)
	})
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}
	var deps []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "dep_add" && strings.HasPrefix(fmt.Sprint(e.Key), "graph-pass/") {
			deps = append(deps, fmt.Sprint(e.Args["dependent"], " <- ", e.Args["blocker"], ": ", e.Args["reason"]))
		}
	}
	if !slices.Equal(deps, []string{"e1.2 <- e1.1: blocked-by e1.1: consumes Api"}) {
		t.Fatalf("graph pass edges %v", deps)
	}
	if visitsOf(tr, "GraphPassGated") != 1 {
		t.Errorf("route %v does not gate the tree after the pass", tr.Route())
	}
}

// E2 (hermes-ds rung 3c): the tracker refused a SweepWire edge and the
// definition's blocked route ended the design. The refusal now goes to the
// tracker repair, given the refused write, and SweepWire runs again on the
// repaired tree, applying its edges again (bd dep add is idempotent), and the
// design goes on to DesignReady.
func TestSweepWireRefusedWriteIsRepaired(t *testing.T) {
	leaves := []bd.Issue{{ID: "l1"}, {ID: "l2"}, {ID: "s1", Title: "Integration sweep: demo"}}
	w := designWorld(leaves...)
	wftest.Set(w, bd.ListByLabel("sp:e1"), leaves)
	refused := false
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if e.Adapter == "bd" && e.Op == "dep_add" && fmt.Sprint(e.Key) == "design/sweep-dep/l2" && !refused {
			refused = true
			return "bd dep add s1 l2: exit 1: Error: s1 cannot be blocked by its descendant l2"
		}
		return ""
	})
	steps := append(designThroughCoverage(),
		wftest.SubmitAt("SweepWireTrackerRepair", gateRepairOut{Summary: "demoted the promoted sweep; its copy was closed"}),
		wftest.SubmitAt("GraphJudge", graphProposal{}))
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)
	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}
	assertOrder(t, tr.Route(), "SweepWire", "SweepWireTrackerRepair", "SweepWire", "SweepGated")
	var prompt string
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalInstructionIssued && strings.HasSuffix(r.State, "SweepWireTrackerRepair") {
			prompt = string(r.Data)
		}
	}
	if !strings.Contains(prompt, "cannot be blocked by its descendant") {
		t.Errorf("the repair's prompt does not carry the refused write: %s", prompt)
	}
	applied := map[string]int{}
	for _, e := range wftest.Applied(w) {
		if e.Op == "dep_add" {
			applied[fmt.Sprint(e.Key)]++
		}
	}
	if applied["design/sweep-dep/l1"] != 2 || applied["design/sweep-dep/l2"] != 2 {
		t.Errorf("sweep edges applied %v, want both before and after the repair", applied)
	}
}

// Acceptance (fix-loop-depth): the Opus baseline (2026-11-17, bl-opus seq
// 105-156) reviewed its promotion three times, each with a different finding,
// and stopped DesignStopped. Fed the recorded reviews, the loop parks the
// third review's finding and design runs on to the coverage check: at depth
// quick (the old two repairs) it parks there, and at the default standard
// depth the third review takes the cycle's step-back instead.
func TestPromotionLoopRunsOnPastTheOpusBaseline(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "replay", "bl-opus-promo.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var reviews []promoOut
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r promoOut
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		reviews = append(reviews, r)
	}
	if len(reviews) != 3 || reviews[2].Status != promoIssues || slices.Equal(reviews[1].Issues, reviews[2].Issues) {
		t.Fatalf("recorded reviews %+v", reviews)
	}
	steps := designThroughCoverage()[:3]
	steps = append(steps, wftest.SubmitAt("PromoReview", reviews[0]), wftest.SubmitAt("PromoRepair", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", reviews[1]), wftest.SubmitAt("PromoRepair", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", reviews[2]))
	w := designWorld()
	var parked []string
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "promo-ledger/root/3") {
			parked = argvStrings(e.Args["argv"])
		}
	})
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: "quick"}, append(steps, designThroughCoverage()[4:]...)...)
	route := tr.Route()
	park := slices.Index(route, "super-design/PromoStopWrite")
	if tr.Terminal() == "DesignStopped" || park < 0 || !slices.Contains(route[park:], "super-design/ApplyPromo") || !slices.Contains(route[park:], "super-design/CoverageRound") {
		t.Fatalf("terminal %q: the baseline's third review did not park on to coverage: %v", tr.Terminal(), route)
	}
	if len(parked) < 7 || parked[5] != "## Review 3: parked" {
		t.Errorf("the third review's ledger entry: %v", parked)
	}

	standard := runDesign(t, Options{Autonomous: true}, designWorld(), steps...)
	if standard.Terminal() == "DesignStopped" || visitsOf(standard, "PromoStepBack") != 1 || visitsOf(standard, "PromoStopWrite") != 0 {
		t.Errorf("standard depth: terminal %q, route %v", standard.Terminal(), standard.Route())
	}
}

// Review round 1, item 3: a parked ISSUES review's promotions never passed the
// graph-gate-promotion check (it lets ISSUES through to repair). Applied at
// exhaustion, the check's own ISSUES example, a one-file task promoted, is
// withheld: the bead stays a task with no size correction, and the gate's
// no-progress finding is parked. The same rows in a COMPLETE review still
// promote (the check refuses that answer before it gets here).
func TestParkedReviewPromotionsAreRevalidated(t *testing.T) {
	tree, err := parseGateDump([]byte(strings.ReplaceAll(promotionExampleTree, "Worker", "worker.go")))
	if err != nil {
		t.Fatal(err)
	}
	rows := []promoRow{{ID: "example-task", Verdict: promoPromote, Test: promoSize, Reason: "multiple subsystems", Size: &TaskSize{Files: []string{"worker.go"}, Criteria: 13, Interfaces: []string{}, OpenQuestions: []string{}}}}
	parked, err := parkedPromotionDecision(promoOut{Status: promoIssues, Rows: rows, Issues: []string{"repair the single-file decomposition before promotion"}}, tree, tree.Root, defaultLeafSizeLimits())
	if err != nil {
		t.Fatal(err)
	}
	if len(parked.Promoted) != 0 || len(parked.Corrections) != 0 || len(parked.Withheld) != 1 || parked.Withheld[0].ID != "example-task" ||
		!strings.Contains(strings.Join(parked.Withheld[0].Findings, "\n"), "no-progress") {
		t.Fatalf("parked ISSUES review applied %+v", parked)
	}
	complete, err := parkedPromotionDecision(promoOut{Status: promoComplete, Rows: rows}, tree, tree.Root, defaultLeafSizeLimits())
	if err != nil || len(complete.Promoted) != 1 || len(complete.Withheld) != 0 {
		t.Fatalf("a COMPLETE review's decision changed: %+v %v", complete, err)
	}
	e := promoWithheldEffect("root", promoLedgerPath, 3, parked.Withheld).(wf.ExternalEffect)
	if argv := argvStrings(e.Args["argv"]); len(argv) < 6 || argv[5] != "## Review 3: promotions withheld" {
		t.Errorf("withheld ledger entry argv %v", argv)
	}
}

// Review round 1, item 2: parked findings are carried forward. A unique
// finding parked at the root and one parked at a local level are written by
// the real ledger effects, read back by the report's promotion-ledgers read,
// and both appear in report.md's Needs your decision; the coverage reviewers
// are handed the promotion ledgers.
func TestParkedPromotionFindingsReachCoverageAndTheReport(t *testing.T) {
	needBash(t)
	records := t.TempDir()
	run := func(file string, e wf.Effect) {
		argv := argvStrings(e.(wf.ExternalEffect).Args["argv"])
		argv[4] = filepath.Join(records, file)
		if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", argv, err, out)
		}
	}
	run(promoLedgerPath, promoLedgerEffect("root", promoLedgerPath, 6, ledgerParked, []string{"UNIQ-ROOT the sweep owns no file"}))
	run("e1.2-"+promoLedgerPath, promoLedgerEffect("e1.2", localPromoLedgerPath, 3, ledgerParked, []string{"UNIQ-LOCAL e1.2.1 lacks a criterion"}))
	run("e1.2-"+promoLedgerPath, promoLedgerEffect("e1.2", localPromoLedgerPath, 1, ledgerRepaired, []string{"UNIQ-REPAIRED fixed later"}))
	out, err := exec.Command("bash", "-c", promoLedgersScript, "promo-ledgers", records+"/").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	lines := parkedPromotionLines(string(out))
	report := composeReport(ReportInput{StatusLine: "status", Escalations: lines})
	for _, want := range []string{"(" + promoLedgerPath + "): UNIQ-ROOT the sweep owns no file", "(e1.2-" + promoLedgerPath + "): UNIQ-LOCAL e1.2.1 lacks a criterion"} {
		if !strings.Contains(report, want) {
			t.Errorf("report.md lacks %q:\n%s\nledgers:\n%s", want, report, out)
		}
	}
	if strings.Contains(report, "UNIQ-REPAIRED") {
		t.Errorf("a repaired (not parked) finding reached the report:\n%s", report)
	}

	tr := runDesign(t, Options{Autonomous: true}, designWorld(), designThroughCoverage()[:6]...)
	found := false
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalInstructionIssued && r.State == "CoverageReview" {
			var x wf.InstructionIssuedData
			_ = json.Unmarshal(r.Data, &x)
			found = strings.Contains(x.Prompt, promoLedgerPath) || strings.Contains(fmt.Sprint(x.Inputs), promoLedgerPath)
		}
	}
	if !found {
		t.Errorf("the coverage reviewer was not handed the promotion ledgers: %v", tr.Route())
	}
}

// Review round 1, item 1: a step-back names the children it drops; it never
// closes one. Its edge records the plan before any close, then closes each
// dropped child through the guarded script, in that order. An application
// interrupted after the plan record resumes the same plan: the record and
// each close are applied once.
func TestStepBackRecordsItsPlanBeforeAnyCloseAndResumes(t *testing.T) {
	steps := promoIssuesSteps()
	for _, state := range []string{"PromoRepair", "PromoRepair"} {
		steps = append(steps, wftest.SubmitAt(state, designPlan{EpicID: "e1"}), wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"x"}}))
	}
	steps = append(steps, wftest.SubmitAt("PromoStepBack", designPlan{EpicID: "e1", Drop: []string{"e1.1", "e1.2"}}),
		wftest.CrashAt(wf.JournalEffectResult), wftest.Resume())
	w := designWorld()
	applied := map[string]int{}
	var order []string
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		k := fmt.Sprint(e.Key)
		for _, p := range []string{"stepback-plan/", "stepback-close/", "tree-dump/promo-repair/e1/2", "promo-ledger/root/3"} {
			if strings.HasPrefix(k, p) {
				applied[k]++
				order = append(order, k)
			}
		}
	})
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if visitsOf(tr, "PromoStepBack") != 1 {
		t.Fatalf("no step-back: %v", tr.Route())
	}
	// The round's review is recorded in the promotion ledger on the way in
	// (PromoRoundOpen), once and before the round; the round's own edge
	// out then records its plan before any close.
	if len(order) == 0 || order[0] != "promo-ledger/root/3" || applied["promo-ledger/root/3"] != 1 {
		t.Errorf("the review's ledger entry is not first and once: %v", order)
	}
	order = slices.DeleteFunc(order, func(k string) bool { return k == "promo-ledger/root/3" })
	want := []string{"stepback-plan/root/3", "stepback-close/root/3/e1.1", "stepback-close/root/3/e1.2"}
	for i, k := range want {
		if applied[k] != 1 {
			t.Errorf("%s applied %d times, want once (order %v)", k, applied[k], order)
		}
		if i < len(order) && !strings.HasPrefix(order[i], k) {
			t.Errorf("effect %d is %s, want %s first: the plan, then the closes (order %v)", i, order[i], k, order)
		}
	}
}
