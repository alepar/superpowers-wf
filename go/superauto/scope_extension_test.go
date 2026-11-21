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
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestScopeStandaloneStatusCarriesBudget(t *testing.T) {
	dir := t.TempDir()
	history := filepath.Join(dir, "history.jsonl")
	data := `{"id":"scope-initial","record":{"epics":10,"depth":3,"files":80}}
{"id":"scope/1","record":{"answer":"extend","dimension":"files","value":100}}`
	if err := os.WriteFile(history, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	status := filepath.Join(dir, "status.json")
	if out, err := exec.Command("bash", "-c", designStatusScript, "status", status, "e1", "ready", "", "", history).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile(status)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Scope scopeBudget `json:"scope"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Scope.Initial != (scopeLimits{10, 3, 80}) || doc.Scope.Limits != (scopeLimits{10, 3, 100}) || len(doc.Scope.Decisions) != 1 {
		t.Fatalf("standalone scope lost: %s", b)
	}
}

func TestScopeSuccessorOwnsNewBudgetHistory(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		run            string
		initial, value int
	}{{"predecessor", 10, 20}, {"successor", 30, 40}} {
		var path string
		for _, effect := range []wf.Effect{
			scopeBudgetRecordEffect("scope-initial", "scope-initial", scopeLimits{tc.initial, 3, 80}),
			scopeBudgetRecordEffect("scope-1", "scope/1", scopeDecision{Answer: "extend", Dimension: "epics", Value: tc.value}),
		} {
			e := effect.(wf.ExternalEffect)
			args := argvOf(e)
			for i, a := range args {
				args[i] = strings.NewReplacer("{records}", dir, "{run}", tc.run).Replace(a)
			}
			path = strings.TrimPrefix(args[4], "\x1ewf.path:")
			args[4] = path
			e.Args["argv"], e.Args["dir"] = args, dir
			raw, err := shell.Runtime(shell.Config{}).Apply(dir, e)
			if err != nil {
				t.Fatal(err)
			}
			var result shell.Result
			if err := json.Unmarshal(raw, &result); err != nil || result.Exit != 0 {
				t.Fatalf("write: %s %v", raw, err)
			}
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		budget, err := readScopeBudget(string(raw), scopeLimits{tc.initial, 3, 80})
		if err != nil || budget.Limits.Epics != tc.value {
			t.Fatalf("%s budget %+v: %v", tc.run, budget, err)
		}
	}
}

func flatScopeWorld(t *testing.T, files int) *wftest.World { return flatScopeWorldGrowing(t, files, 0) }
func flatScopeWorldGrowing(t *testing.T, files, finalFiles int) *wftest.World {
	t.Helper()
	w := designWorld()
	wftest.Stdout(w, `{"Tokens":1234,"Started":"2026-11-17T00:00:00Z","Now":"2026-11-17T00:02:00Z"}`, "bash", "-c", scopeUsageScript)
	rawTree := func() string {
		names := []string{}
		for i := 0; i < files; i++ {
			names = append(names, fmt.Sprintf("file%d.go", i))
		}
		size, _ := json.Marshal(map[string]any{"files": names})
		return fmt.Sprintf(`[{"id":"e1","issue_type":"epic","status":"open"},{"id":"t1","parent":"e1","issue_type":"task","status":"open","metadata":{"sp_size":%s}}]`, size)

	}
	history := ""
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.Contains(argvString(e), "scope-record") {
			v, err := base64.StdEncoding.DecodeString(fmt.Sprint(e.Args["stdin"]))
			if err != nil {
				t.Fatal(err)
			}
			history += string(v) + "\n"
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		argv, _ := json.Marshal(d.Args["argv"])
		text := ""
		switch {
		case strings.Contains(string(argv), `"scope-tree"`):
			text = rawTree()
		case strings.Contains(string(argv), `"scope-history"`):
			text = history
		case strings.Contains(string(argv), `"scope-usage"`):
			text = `{"Tokens":1234,"Started":"2026-11-17T00:00:00Z","Now":"2026-11-17T00:02:00Z"}`
		default:
			if finalFiles > 0 && strings.Contains(string(argv), "graph-shape") {
				files = finalFiles
			}
			return designScriptReads(d)
		}
		out, _ := json.Marshal(shell.Result{Stdout: text})
		return out, true
	})
	return w
}

func TestScopeFlatTreeWaitsForPersonInEveryMode(t *testing.T) {
	for _, autonomous := range []bool{false, true} {
		steps := append([]wftest.Step{}, designThroughCoverage()[:4]...)
		if !autonomous {
			steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
		}
		steps = append(steps, wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The goal needs 81 file scopes.", Proposed: 100}))
		tr := runDesign(t, Options{Autonomous: autonomous}, flatScopeWorld(t, 81), steps...)
		if visitsOf(tr, "ScopeExtension") != 1 || visitsOf(tr, "CoverageRound") != 0 || tr.Terminal() != "" {
			t.Fatalf("autonomous=%v route %v", autonomous, tr.Route())
		}
		for _, answer := range autoAnswered(t, tr) {
			if answer == "extend" || answer == "freeze" || answer == "stop" {
				t.Fatalf("automatic scope answer %s", answer)
			}
		}
	}
}

func TestScopeFreezeAndExtendContinueCoverage(t *testing.T) {
	for _, answer := range []string{"extend", "freeze"} {
		steps := append([]wftest.Step{}, designThroughCoverage()[:4]...)
		steps = append(steps, wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The goal needs 81 file scopes.", Proposed: 100}), wftest.AnswerAt("ScopeExtension", answer))
		tr := runDesign(t, Options{Autonomous: true}, flatScopeWorld(t, 81), steps...)
		if visitsOf(tr, "ScopeExtension") != 1 || visitsOf(tr, "CoverageRound") != 1 || tr.Terminal() != "" {
			for _, r := range tr.Journal() {
				if r.Kind == wf.JournalRefused {
					t.Log(string(r.Data))
				}
			}
			t.Fatalf("%s route %v", answer, tr.Route())
		}
	}
}

func TestScopeFinalPassCatchesGrowthAfterCoverage(t *testing.T) {
	steps := append(designThroughCoverage(), wftest.SubmitAt("GraphJudge", graphProposal{}), wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The final tree now declares 81 files.", Proposed: 90}))
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, flatScopeWorldGrowing(t, 80, 81), steps...)
	if visitsOf(tr, "ScopeExtension") != 1 || tr.Terminal() != "" {
		t.Fatalf("final growth bypassed budget: %v", tr.Route())
	}
}

func TestScopeStopEndsWithoutCoverage(t *testing.T) {
	steps := append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The goal needs 81 file scopes.", Proposed: 100}), wftest.AnswerAt("ScopeExtension", "stop"))
	tr := runDesign(t, Options{Autonomous: true}, flatScopeWorld(t, 81), steps...)
	if tr.Terminal() == "" || visitsOf(tr, "CoverageRound") != 0 || visitsOf(tr, "ScopeExtension") != 1 {
		t.Fatalf("stop did not end at the person gate: %v", tr.Route())
	}
}

func TestScopeMissingDeclarationRefusesAdmission(t *testing.T) {
	w := flatScopeWorld(t, 1)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			args, _ := json.Marshal(d.Args["argv"])
			if strings.Contains(string(args), `"scope-tree"`) {
				b, _ := json.Marshal(shell.Result{Stdout: `[{"id":"e1","issue_type":"epic","status":"open"},{"id":"t1","parent":"e1","issue_type":"task","status":"open"}]`})
				return b, true
			}
			return next(d)
		}
	})
	tr := runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()[:4]...)
	if visitsOf(tr, "CoverageRound") != 0 || visitsOf(tr, "Descend") != 0 || visitsOf(tr, "ScopeAdmission") == 0 {
		t.Fatalf("undeclared work admitted: %v", tr.Route())
	}
	// Not admitted and not stopped: the missing declaration goes to the size
	// repair, which is handed the leaf by id.
	found := false
	for _, r := range tr.Journal() {
		if r.State == "ScopeAdmission" && strings.Contains(string(r.Data), `"missingSize":["t1"]`) {
			found = true
		}
	}
	if !found || visitsOf(tr, "ScopeSizeRepair") != 1 || tr.Terminal() != "" {
		t.Fatalf("missing declaration did not reach the size repair (found %v, terminal %q): %v", found, tr.Terminal(), tr.Route())
	}
}

func TestScopeAcceptedExtensionSurvivesRestart(t *testing.T) {
	steps := append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "Need 81 files.", Proposed: 90}), wftest.CrashAt(wf.JournalGateAnswered), wftest.AnswerAt("ScopeExtension", "extend"), wftest.Resume())
	tr := runDesign(t, Options{Autonomous: true}, flatScopeWorld(t, 81), steps...)
	if visitsOf(tr, "ScopeExtension") != 1 || visitsOf(tr, "CoverageRound") != 1 {
		t.Fatalf("restart lost accepted budget: %v", tr.Route())
	}
}

func TestScopePersonNumberAndRejectedMinimum(t *testing.T) {
	d := designHarness("")
	w := flatScopeWorld(t, 81)
	h := newHarness(t, d, skillsRootFor(t), w)
	params := map[string]string{"slug": "demo", "records": "/records", "workdir": "/wt", measurementExecutableParam: "/super", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
	run, err := h.e.Run(d, params, Options{Autonomous: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		state string
		out   any
	}{
		{"RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}}},
		{"KeyAbs", keyAbsOut{Section: "## Key abstractions\nNo new abstractions."}},
		{"Decompose", designPlan{EpicID: "e1"}},
		{"PromoReview", promoOut{Status: promoComplete, Rows: []promoRow{}}},
		{"ScopeReason", scopeProposal{Reason: "The tree needs 81 file scopes.", Proposed: 100}},
	} {
		result, _ := submitAt(t, h, run, step.state, step.out)
		if result.Class != wf.Accepted {
			t.Fatalf("%s: %+v", step.state, result)
		}
	}
	ins := h.next(run)
	if len(ins) != 1 || !strings.HasSuffix(ins[0].State, "ScopeExtension") {
		t.Fatalf("gate: %+v", ins)
	}
	gate := ins[0]
	n := 80
	answer := wf.GateAnswer{Gate: gate.State, Child: gate.Child, Visit: gate.Visit, Value: "extend", IntValue: &n}
	if err := h.e.AnswerVisit(run, answer); err == nil {
		t.Fatal("accepted number below observed81")
	}
	still := h.next(run)
	if len(still) != 1 || still[0].State != gate.State || still[0].Visit != gate.Visit {
		t.Fatalf("invalid answer left gate: %+v", still)
	}
	n = 85
	if err := h.e.AnswerVisit(run, answer); err != nil {
		t.Fatal(err)
	}
	ins = h.next(run)
	if len(ins) != 1 || !strings.HasSuffix(ins[0].State, "CoverageCanon") {
		t.Fatalf("custom number did not resume same run: %+v", ins)
	}
	found := false
	for _, effect := range wftest.Applied(w) {
		if effect.KeyID() != "design-scope/scope-1" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(fmt.Sprint(effect.Args["stdin"]))
		if err != nil {
			t.Fatal(err)
		}
		var row struct {
			Record scopeDecision `json:"record"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		if row.Record.Value != 85 {
			t.Fatalf("recorded proposal rather than person number: %s", raw)
		}
		found = true
	}
	if !found {
		t.Fatal("person extension not recorded")
	}
}

func TestScopeSixEpicsWithLimitFourShowsFacts(t *testing.T) {
	w := flatScopeWorld(t, 1)
	rows := []map[string]any{{"id": "e1", "issue_type": "epic", "status": "open"}}
	for i := 0; i < 5; i++ {
		rows = append(rows, map[string]any{"id": fmt.Sprintf("e1.%d", i), "parent": "e1", "issue_type": "epic", "status": "open"})
	}
	raw, _ := json.Marshal(rows)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			args, _ := json.Marshal(d.Args["argv"])
			if strings.Contains(string(args), `"scope-tree"`) {
				b, _ := json.Marshal(shell.Result{Stdout: string(raw)})
				return b, true
			}
			return next(d)
		}
	})
	steps := append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "Six epics separate the required responsibilities.", Proposed: 6}))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{"scope-epics": "4"}, steps...)
	if visitsOf(tr, "ScopeExtension") != 1 || visitsOf(tr, "CoverageRound") != 0 {
		t.Fatal(tr.Route())
	}
	found := false
	for _, e := range wftest.Applied(w) {
		if e.KeyID() == "scope-checkpoint/1" {
			b, _ := base64.StdEncoding.DecodeString(fmt.Sprint(e.Args["stdin"]))
			var cp scopeCheckpoint
			if err := json.Unmarshal(b, &cp); err != nil {
				t.Fatal(err)
			}
			if cp.Counts.Epics != 6 || cp.Budget.Limits.Epics != 4 || cp.Dimension != "epics" || cp.Tokens != 1234 || cp.ElapsedSeconds != 120 {
				t.Fatalf("checkpoint %+v", cp)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("no presented checkpoint")
	}
}

func TestScopeExtensionAdmitsPendingLocalDesign(t *testing.T) {
	w := flatScopeWorld(t, 1)
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "e1", Type: "epic", Status: bd.Open}, {ID: "local", Parent: "e1", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}}})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			args, _ := json.Marshal(d.Args["argv"])
			text := ""
			switch {
			case strings.Contains(string(args), `"scope-tree"`):
				text = `[{"id":"e1","issue_type":"epic","status":"open"},{"id":"local","parent":"e1","issue_type":"epic","status":"open","labels":["sp:needs-design"],"metadata":{"sp_size":{"files":["a.go"]}}}]`
			case strings.Contains(string(args), `"local-cursor"`):
				text = "next: local · depth: 1 · count: 2 · tripwire: none\n[{\"id\":\"local\",\"description\":\"local goal\"}]"
			default:
				return next(d)
			}
			b, _ := json.Marshal(shell.Result{Stdout: text})
			return b, true
		}
	})
	steps := append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The pending responsibility needs its design pass.", Proposed: 2}), wftest.AnswerAt("ScopeExtension", "extend"))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{"scope-epics": "1"}, steps...)
	if visitsOf(tr, "Descend") != 1 || visitsOf(tr, "ScopeExtension") != 1 || tr.Terminal() != "" {
		t.Fatal(tr.Route())
	}
}

func TestScopeLateDescentUsesSecondCoverageRound(t *testing.T) {
	w := designWorld()
	pending, introduced := false, false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.Contains(argvString(e), "--remove-label") {
			pending = false
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if d.Adapter == "bd" && d.Op == "list" {
			rows := []bd.Issue{{ID: "e1", Type: "epic", Status: bd.Open}}
			if pending {
				rows = append(rows, bd.Issue{ID: "local", Parent: "e1", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}})
			}
			b, _ := json.Marshal(rows)
			return b, true
		}
		args, _ := json.Marshal(d.Args["argv"])
		if strings.Contains(string(args), "graph-shape") && !introduced {
			pending, introduced = true, true
		}
		if strings.Contains(string(args), `"local-cursor"`) && pending {
			b, _ := json.Marshal(shell.Result{Stdout: "next: local · depth: 1 · count: 2 · tripwire: none\n[{\"id\":\"local\",\"description\":\"late responsibility\"}]"})
			return b, true
		}
		return designScriptReads(d)
	})
	steps := append(designThroughCoverage(), wftest.SubmitAt("GraphJudge", graphProposal{}),
		wftest.SubmitAt("LocalBrainstorm", brainstormOut{Spec: Spec{Goal: "late responsibility"}}),
		wftest.SubmitAt("LocalKeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions."}),
		wftest.SubmitAt("LocalDecompose", designPlan{EpicID: "local"}),
		wftest.SubmitAt("LocalPromoReview", promoOut{Status: promoComplete, Rows: []promoRow{}}))
	steps = append(steps, designThroughCoverage()[4:]...)
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)
	if visitsOf(tr, "Descend") != 1 || visitsOf(tr, "CoverageRound") != 2 || tr.Terminal() != "" {
		t.Fatalf("late descent skipped validation: %v", tr.Route())
	}
	found := false
	for _, effect := range wftest.Applied(w) {
		args, _ := json.Marshal(effect.Args)
		if strings.Contains(string(args), "coverage-round-2-requirements.md") {
			found = true
		}
	}
	if !found {
		t.Fatal("remaining coverage pass reused round-one artifact identities")
	}
}

func TestScopeUsageFailureStillWaitsForPerson(t *testing.T) {
	w := flatScopeWorld(t, 81)
	wftest.Exit(w, 1, "bash", "-c", scopeUsageScript)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			args, _ := json.Marshal(d.Args["argv"])
			if strings.Contains(string(args), `"scope-usage"`) {
				b, _ := json.Marshal(shell.Result{})
				return b, true
			}
			return next(d)
		}
	})
	steps := append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The tree needs 81 files; usage is unavailable.", Proposed: 90}))
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if visitsOf(tr, "ScopeExtension") != 1 || tr.Terminal() != "" {
		t.Fatalf("usage failure bypassed person gate: %v", tr.Route())
	}
	for _, e := range wftest.Applied(w) {
		if e.KeyID() != "scope-checkpoint/1" {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(fmt.Sprint(e.Args["stdin"]))
		if err != nil {
			t.Fatal(err)
		}
		var cp scopeCheckpoint
		if err := json.Unmarshal(b, &cp); err != nil {
			t.Fatal(err)
		}
		if cp.UsageUnavailable == "" || cp.Tokens != 0 || cp.ElapsedSeconds != 0 {
			t.Fatalf("invented available usage: %+v", cp)
		}
		return
	}
	t.Fatal("no checkpoint presented")
}

// An unreadable size (malformed text, false, an empty file path) is data.
// Admission lists it with its raw value and sends it to the size repair,
// whose declared size the run writes over it (guard-audit ruling 8: not a
// person's hold); it never retries into DesignStopped.
func TestScopeMalformedSizeGoesToTheSizeRepair(t *testing.T) {
	for _, raw := range []string{`"{not json"`, `false`, `{"files":[""]}`} {
		w := flatScopeWorld(t, 1)
		tree := `[{"id":"e1","issue_type":"epic","status":"open"},{"id":"t1","parent":"e1","issue_type":"task","status":"open","metadata":{"sp_size":` + raw + `}}]`
		wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
			return func(d wf.ObservationDesc) (json.RawMessage, bool) {
				args, _ := json.Marshal(d.Args["argv"])
				if strings.Contains(string(args), `"scope-tree"`) {
					b, _ := json.Marshal(shell.Result{Stdout: tree})
					return b, true
				}
				return next(d)
			}
		})
		var written []string
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			if id, _, ok := scopeSizeWritten(e); ok {
				written = append(written, id)
				tree = strings.Replace(tree, `"sp_size":`+raw, `"sp_size":{"files":["t1.go"],"criteria":1,"interfaces":[],"open_questions":[]}`, 1)
			}
		})
		repair := scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "t1", Size: TaskSize{Files: []string{"t1.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}}}
		tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeSizeRepair", repair))...)
		found := false
		for _, r := range tr.Journal() {
			if r.State == "ScopeAdmission" && strings.Contains(string(r.Data), `"malformedSize":[{"id":"t1","raw":`) {
				found = true
			}
		}
		if !found || visitsOf(tr, "ScopeSizeHold") != 0 || visitsOf(tr, "ScopeSizeRepair") != 1 || !slices.Equal(written, []string{"t1"}) || tr.Terminal() == "DesignStopped" || visitsOf(tr, "CoverageRound") == 0 {
			t.Errorf("sp_size %s: found %v, written %v, terminal %q: %v", raw, found, written, tr.Terminal(), tr.Route())
		}
	}
}
