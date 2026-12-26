package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/prompttmpl"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestForkFromTopologyAndMinimalFindingPayload(t *testing.T) {
	t.Parallel()

	def := Definition()
	if errs := def.Lint(); len(errs) > 0 {
		t.Fatalf("Definition().Lint() errors: %v", errs)
	}

	forkFromByPath := map[string]string{}
	var walk func(prefix string, v wf.DefView)
	walk = func(prefix string, v wf.DefView) {
		for _, s := range v.States {
			p := s.Name
			if prefix != "" {
				p = prefix + "/" + s.Name
			}
			if s.Dispatch != "" {
				for _, tok := range strings.Fields(s.Dispatch) {
					if v, ok := strings.CutPrefix(tok, "fork-from="); ok {
						forkFromByPath[p] = v
					}
				}
			}
		}
		for _, c := range v.Children {
			p := c.Name
			if prefix != "" {
				p = prefix + "/" + c.Name
			}
			walk(p, c)
		}
	}
	walk("", wf.Inspect(def))

	wantFork := map[string]string{
		"super-roast/super-roast-scout/RoastScoutRun":                                           "RoastExplore",
		"super-roast/super-roast-judge-seat/RoastSeatJudge":                                     "RoastExplore",
		"super-roast/super-roast-judge-seat-pr/RoastSeatJudge":                                  "RoastJudgeExplore",
		"super-roast/super-roast-judge-cluster/super-roast-judge-seat-clustered/RoastSeatJudge": "RoastJudgeFileExplore",
		"research-doc/ResearchDocWorker":                                                        "ResearchTriage",
		"task-worker-forked/TaskWorker":                                                         "SpecExplore",
	}
	for path, want := range wantFork {
		if got := forkFromByPath[path]; got != want {
			t.Errorf("ForkFrom(%s) = %q, want %q (all=%v)", path, got, want, forkFromByPath)
		}
	}
	// Non-forking states must not carry ForkFrom (including RoastJudgeFileExplore,
	// which runs as a fresh persisted 1-turn prewarm to avoid persisted middle-hop misses).
	for _, noFork := range []string{
		"super-roast/super-roast-scout/RoastScoutRunOther",
		"super-roast/RoastDedupe",
		"super-roast/RoastJudgeExplore",
		"super-roast/super-roast-judge-cluster/RoastJudgeFileExplore",
		"super-roast/super-roast-identity/RoastIdentityJudge",
		"super-roast/super-roast-judge-cluster/super-roast-identity/RoastIdentityJudge",
		"research-spike/SpikeWorker",
		"task-worker/TaskWorker",
		"task-worker/TaskRecover",
		"task-worker-forked/TaskRecover",
		"land-task/RebaseFix",
		"product-critique/ProductCritique",
		"ProductCritiqueVerify",
		"SpecOracle",
		"spec-oracle-eval/SpecOracleAdjudicate",
		"test-diff-audit/TestDiffAudit",
		"decline-judge/DeclineJudgeRun",
		"SpecExplore",
		"DesignStepBack",
	} {
		if got := forkFromByPath[noFork]; got != "" {
			t.Errorf("state %s unexpectedly declares ForkFrom=%q", noFork, got)
		}
	}
	// Verify RoastReportBuild is deterministic compute (zero LLM report tokens).
	var foundReportBuildKind string
	var walkKind func(v wf.DefView)
	walkKind = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Name == "RoastReportBuild" {
				foundReportBuildKind = s.Kind
			}
			if s.Name == "RoastReport" {
				t.Errorf("obsolete RoastReport agent state still present")
			}
		}
		for _, c := range v.Children {
			walkKind(c)
		}
	}
	walkKind(wf.Inspect(def))
	if foundReportBuildKind != "compute" {
		t.Errorf("RoastReportBuild kind = %q, want compute", foundReportBuildKind)
	}
	// Verify compact RoastDedupeFinding strips multi-KB evidence/spike blobs.
	compactRaw, err := json.Marshal(compactDedupeFindings([]RoastRawFinding{{
		ID: 1,
		RoastScoutFinding: RoastScoutFinding{
			Claim: "c", Location: "a.go:1", Category: "correctness", Evidence: "HUGE_EVIDENCE_BLOB", Spike: "SPIKE_BLOB",
		},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"HUGE_EVIDENCE_BLOB", "SPIKE_BLOB", `"evidence"`, `"spike"`} {
		if strings.Contains(string(compactRaw), forbidden) {
			t.Errorf("compactDedupeFindings unexpectedly contains %q: %s", forbidden, compactRaw)
		}
	}
	if got := judgeSeatTemplate(ModeDesign); got != "judge-seat" {
		t.Errorf("judgeSeatTemplate(ModeDesign) = %q, want judge-seat", got)
	}
	if got := judgeSeatTemplate(ModePR); got != "judge-seat-pr" {
		t.Errorf("judgeSeatTemplate(ModePR) = %q, want judge-seat-pr", got)
	}

	// Verify RoastSeatFindingPayload excludes duplicated run-level fields.
	raw, err := json.Marshal(RoastSeatFindingPayload{
		Name:    "ground",
		Round:   1,
		Mode:    ModeDesign,
		Finding: RoastBlindFinding{ID: "F1", Claim: "c", Location: "spec.md:1", Category: "yagni", Evidence: "ev"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"inputsText", "goal", "nfr", "researchMode", "researchDossierPath", "researchIndex"} {
		if strings.Contains(string(raw), `"`+forbidden+`"`) {
			t.Errorf("RoastSeatFindingPayload unexpectedly contains %q: %s", forbidden, raw)
		}
	}
}

func TestForkedTemplatesOmitRedundantContextWhenForkedAndKeepFullFallback(t *testing.T) {
	t.Parallel()

	root := skillsRootDir(t)
	sources := map[string]string{}
	for _, rel := range []string{
		"scratch.tmpl.md",
		"super-roast/explore-prompt.tmpl.md",
		"super-roast/scout-prompt.tmpl.md",
		"super-roast/judge-seat-common.tmpl.md",
		"super-roast/judge-seat-prompts.tmpl.md",
		"super-design/research-prompt.tmpl.md",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sources[rel] = string(raw)
	}
	set, probs := prompttmpl.Parse(sources)
	if len(probs) > 0 {
		t.Fatalf("parse problems: %v", probs)
	}

	render := func(file, section string, schema prompttmpl.Schema, vals map[string]json.RawMessage) string {
		t.Helper()
		prog, probs := set.Check(prompttmpl.Entry{File: file, Section: section}, schema)
		if len(probs) > 0 {
			t.Fatalf("%s#%s check problems: %v", file, section, probs)
		}
		res, err := prog.Render(vals, prompttmpl.Target{})
		if err != nil {
			t.Fatalf("%s#%s render: %v", file, section, err)
		}
		var b strings.Builder
		for _, p := range res.Parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}

	scoutSchema := prompttmpl.Schema{Inputs: map[string]prompttmpl.Field{
		"LANE_NAME":             {Type: &prompttmpl.Type{Kind: prompttmpl.Label}},
		"LANE_FOCUS":            {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}},
		"LANE_CHECKLIST":        {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}},
		"ROUND":                 {Type: &prompttmpl.Type{Kind: prompttmpl.JSON}},
		"LATE_ROUND":            {Type: &prompttmpl.Type{Kind: prompttmpl.Flag}},
		"TARGET":                {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"BASE_SHA":              {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"HEAD_SHA":              {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"DIFF_EXCLUDES":         {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"SPEC_PATH":             {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"PRIOR_REPORT":          {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"GOAL":                  {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"NFR":                   {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"RESEARCH_MODE":         {Type: &prompttmpl.Type{Kind: prompttmpl.Label}, Optional: true},
		"RESEARCH_DOSSIER_PATH": {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"RESEARCH_INDEX":        {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"DELTA_MODE":            {Type: &prompttmpl.Type{Kind: prompttmpl.Flag}, Optional: true},
		"PRIOR_FINDINGS":        {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"PREBUNDLE":             {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"PREBUNDLE_TRUNCATED":   {Type: &prompttmpl.Type{Kind: prompttmpl.Flag}, Optional: true},
		"OMITTED_FILES":         {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"FORKED":                {Type: &prompttmpl.Type{Kind: prompttmpl.Flag}},
		"SCRATCH":               {Type: &prompttmpl.Type{Kind: prompttmpl.Path}},
	}}
	scoutVals := map[string]json.RawMessage{
		"LANE_NAME":      json.RawMessage(`"yagni"`),
		"LANE_FOCUS":     json.RawMessage(`"avoid over-engineering"`),
		"LANE_CHECKLIST": json.RawMessage(`"check complexity"`),
		"ROUND":          json.RawMessage(`1`),
		"LATE_ROUND":     json.RawMessage(`false`),
		"SPEC_PATH":      json.RawMessage(`"docs/spec.md"`),
		"GOAL":           json.RawMessage(`"UNIQUE_GOAL_SENTINEL"`),
		"NFR":            json.RawMessage(`"UNIQUE_NFR_SENTINEL"`),
		"SCRATCH":        json.RawMessage(`"/tmp/scratch"`),
	}
	scoutVals["FORKED"] = json.RawMessage(`false`)
	freshScout := render("super-roast/scout-prompt.tmpl.md", "design", scoutSchema, scoutVals)
	if !strings.Contains(freshScout, "UNIQUE_GOAL_SENTINEL") || !strings.Contains(freshScout, "UNIQUE_NFR_SENTINEL") {
		t.Error("fresh scout prompt missing GOAL or NFR")
	}
	scoutVals["FORKED"] = json.RawMessage(`true`)
	forkedScout := render("super-roast/scout-prompt.tmpl.md", "design", scoutSchema, scoutVals)
	if strings.Contains(forkedScout, "UNIQUE_GOAL_SENTINEL") || strings.Contains(forkedScout, "UNIQUE_NFR_SENTINEL") {
		t.Error("forked scout prompt must omit redundant GOAL/NFR")
	}
	if !strings.Contains(forkedScout, "Forked context") {
		t.Error("forked scout prompt missing Forked context guidance")
	}

	judgeSchema := prompttmpl.Schema{Inputs: map[string]prompttmpl.Field{
		"FINDING_JSON":          {Type: &prompttmpl.Type{Kind: prompttmpl.JSON}},
		"INPUTS":                {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}},
		"GOAL":                  {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"NFR":                   {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"RESEARCH_MODE":         {Type: &prompttmpl.Type{Kind: prompttmpl.Label}, Optional: true},
		"RESEARCH_DOSSIER_PATH": {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"RESEARCH_INDEX":        {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"SPIKE_ALLOWED":         {Type: &prompttmpl.Type{Kind: prompttmpl.Flag}, Optional: true},
		"FORKED":                {Type: &prompttmpl.Type{Kind: prompttmpl.Flag}},
		"SCRATCH":               {Type: &prompttmpl.Type{Kind: prompttmpl.Path}},
	}}
	judgeVals := map[string]json.RawMessage{
		"FINDING_JSON": json.RawMessage(`{"name":"ground","round":1,"mode":"design","finding":{"id":"F1","claim":"c","location":"s:1","category":"yagni","external":false,"evidence":"ev"}}`),
		"INPUTS":       json.RawMessage(`"UNIQUE_INPUTS_SENTINEL"`),
		"GOAL":         json.RawMessage(`"UNIQUE_GOAL_SENTINEL"`),
		"NFR":          json.RawMessage(`"UNIQUE_NFR_SENTINEL"`),
		"SCRATCH":      json.RawMessage(`"/tmp/scratch"`),
	}
	judgeVals["FORKED"] = json.RawMessage(`false`)
	freshJudge := render("super-roast/judge-seat-prompts.tmpl.md", "design-ground", judgeSchema, judgeVals)
	if !strings.Contains(freshJudge, "UNIQUE_GOAL_SENTINEL") || !strings.Contains(freshJudge, "UNIQUE_INPUTS_SENTINEL") {
		t.Error("fresh judge prompt missing GOAL or INPUTS")
	}
	judgeVals["FORKED"] = json.RawMessage(`true`)
	forkedJudge := render("super-roast/judge-seat-prompts.tmpl.md", "design-ground", judgeSchema, judgeVals)
	if strings.Contains(forkedJudge, "UNIQUE_GOAL_SENTINEL") || strings.Contains(forkedJudge, "UNIQUE_INPUTS_SENTINEL") || strings.Contains(forkedJudge, "UNIQUE_NFR_SENTINEL") {
		t.Error("forked judge prompt must omit redundant GOAL/INPUTS/NFR")
	}
	if !strings.Contains(forkedJudge, "Forked context") {
		t.Error("forked judge prompt missing Forked context guidance")
	}

	// Verify #1: explore prompts require line-numbered reads (nl -ba) and forked scouts reuse them.
	if !strings.Contains(sources["super-roast/explore-prompt.tmpl.md"], "nl -ba") {
		t.Error("explore-prompt.tmpl.md must instruct line-numbered reads (nl -ba)")
	}
	if !strings.Contains(sources["super-roast/explore-prompt.tmpl.md"], "{{#section pr-judge}}") {
		t.Error("explore-prompt.tmpl.md missing compact pr-judge section")
	}
	if !strings.Contains(forkedScout, "line numbers directly") {
		t.Error("forked scout prompt must instruct reusing line numbers directly from history")
	}
	if !strings.Contains(sources["super-roast/scout-prompt.tmpl.md"], "at most 2") {
		t.Error("design scout prompt must cap new external web searches")
	}
	if !strings.Contains(sources["super-roast/scout-prompt.tmpl.md"], "rg --files --hidden") {
		t.Error("scout prompt must ban unfiltered rg --files --hidden")
	}
}

func TestPRScoutConsolidationNineToFive(t *testing.T) {
	t.Parallel()

	core := activeRoastLanes(ModePR, 1)
	bundled := bundlePRScoutLanes(core)
	gotNames := make([]string, len(bundled))
	for i, s := range bundled {
		gotNames[i] = s.Name
	}
	wantNames := []string{
		"correctness-premortem",
		"concurrency-perf",
		"security-formats",
		"design-guarantees",
		"testing",
	}
	if strings.Join(gotNames, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("bundled round-1 PR scouts = %v, want %v", gotNames, wantNames)
	}

	// Every one of the 9 core lanes (including base-guarantees) must remain covered verbatim.
	allText := make(map[string]string, len(bundled))
	for _, s := range bundled {
		allText[s.Name] = s.Focus + "\n" + s.Checklist
	}
	for _, lane := range []struct {
		bundle string
		needle string
	}{
		{"correctness-premortem", "### correctness"},
		{"correctness-premortem", "### premortem"},
		{"concurrency-perf", "### concurrency-async"},
		{"concurrency-perf", "### hot-path-perf"},
		{"security-formats", "### security"},
		{"security-formats", "### text-formats"},
		{"design-guarantees", "### simplicity-design"},
		{"design-guarantees", "### base-guarantees"},
		{"design-guarantees", "Start from the base revision"},
		{"testing", "Risky production paths missing tests"},
	} {
		if !strings.Contains(allText[lane.bundle], lane.needle) {
			t.Errorf("bundle %q missing %q", lane.bundle, lane.needle)
		}
	}

	// Round 2 narrowing recognizes bundle names as well as individual lane names.
	r2 := bundlePRScoutLanes(narrowLateRoundLanes(ModePR, 2, []string{"security-formats"}))
	r2Names := make([]string, len(r2))
	for i, s := range r2 {
		r2Names[i] = s.Name
	}
	wantR2 := []string{"regression", "correctness", "concurrency-async", "security-formats"}
	if strings.Join(r2Names, ",") != strings.Join(wantR2, ",") {
		t.Errorf("round-2 bundled PR scouts = %v, want %v", r2Names, wantR2)
	}
}
