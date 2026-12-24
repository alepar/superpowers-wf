package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/prompttmpl"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestRoastTemplatesLintCleanAndHaveNoSharedBlocks(t *testing.T) {
	t.Parallel()

	// All 4 top-level definitions must pass Def.Lint() with zero findings.
	for _, reg := range Registrations() {
		if findings := reg.Def.Lint(); len(findings) > 0 {
			t.Errorf("%s Def.Lint() returned %d finding(s): %v", reg.Def.Name(), len(findings), findings)
		}
	}

	root := skillsRootDir(t)
	sources := map[string]string{}
	for _, rel := range []string{
		"scratch.tmpl.md",
		"super-roast/explore-prompt.tmpl.md",
		"super-roast/scout-prompt.tmpl.md",
		"super-roast/judge-seat-common.tmpl.md",
		"super-roast/judge-seat-prompts.tmpl.md",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if strings.Contains(string(raw), "{{#"+"shared}}") || strings.Contains(string(raw), "{{/"+"shared}}") {
			t.Errorf("%s still contains removed shared block marker", rel)
		}
		sources[rel] = string(raw)
	}

	set, problems := prompttmpl.Parse(sources)
	if len(problems) > 0 {
		t.Fatalf("prompttmpl.Parse problems: %v", problems)
	}

	// Verify all scout and judge seat sections type-check and render cleanly.
	checkSection := func(file, section string, schema prompttmpl.Schema, sample map[string]json.RawMessage) {
		t.Helper()
		prog, probs := set.Check(prompttmpl.Entry{File: file, Section: section}, schema)
		if len(probs) > 0 {
			t.Fatalf("%s#%s check problems: %v", file, section, probs)
		}
		res, err := prog.Render(sample, prompttmpl.Target{})
		if err != nil {
			t.Fatalf("%s#%s Render: %v", file, section, err)
		}
		var n int
		for _, p := range res.Parts {
			n += len(p.Text)
		}
		if n < 500 {
			t.Errorf("%s#%s rendered prompt too small (%d bytes), want >= 500 bytes", file, section, n)
		}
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
	scoutSample := map[string]json.RawMessage{
		"LANE_NAME":      json.RawMessage(`"correctness"`),
		"LANE_FOCUS":     json.RawMessage(`"focus"`),
		"LANE_CHECKLIST": json.RawMessage(`"checklist"`),
		"ROUND":          json.RawMessage(`1`),
		"LATE_ROUND":     json.RawMessage(`false`),
		"FORKED":         json.RawMessage(`false`),
		"SCRATCH":        json.RawMessage(`"/tmp/scratch"`),
	}
	checkSection("super-roast/scout-prompt.tmpl.md", "pr", scoutSchema, scoutSample)
	checkSection("super-roast/scout-prompt.tmpl.md", "design", scoutSchema, scoutSample)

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
	judgeSample := map[string]json.RawMessage{
		"FINDING_JSON": json.RawMessage(`{"name":"ground","round":1,"mode":"pr","finding":{"id":"F1","claim":"c","location":"a.go:1","category":"correctness","external":false,"evidence":"ev"}}`),
		"INPUTS":       json.RawMessage(`"mode: pr"`),
		"FORKED":       json.RawMessage(`false`),
		"SCRATCH":      json.RawMessage(`"/tmp/scratch"`),
	}
	for _, section := range []string{
		"pr-reproduce", "pr-reproduce-or-ground", "pr-refute", "pr-ground",
		"design-reproduce", "design-refute", "design-ground",
	} {
		checkSection("super-roast/judge-seat-prompts.tmpl.md", section, judgeSchema, judgeSample)
	}
}

func TestNarrowLateRoundLanesAndCombinedScout(t *testing.T) {
	t.Parallel()

	// Round 1 keeps all core PR lanes.
	r1 := narrowLateRoundLanes(ModePR, 1, nil)
	if len(r1) < 9 {
		t.Fatalf("round 1 PR lanes = %d, want >= 9", len(r1))
	}

	// Quick mode combines all lanes into 1 scout item carrying every lane name/checklist.
	combined := combinedRoastLane(r1)
	if combined.Name != "all-lanes" {
		t.Errorf("combined.Name = %q, want all-lanes", combined.Name)
	}
	for _, s := range r1 {
		if !strings.Contains(combined.Focus, s.Name) || !strings.Contains(combined.Checklist, "### "+s.Name) {
			t.Errorf("combined lane missing %q", s.Name)
		}
	}

	// Deep mode round 2+ narrows to prior finding lanes + regression + correctness + concurrency-async.
	r2Empty := narrowLateRoundLanes(ModePR, 2, nil)
	var namesEmpty []string
	for _, s := range r2Empty {
		namesEmpty = append(namesEmpty, s.Name)
	}
	wantEmpty := []string{"regression", "correctness", "concurrency-async"}
	if !slices.Equal(namesEmpty, wantEmpty) {
		t.Errorf("r2 (no prior findings) = %v, want %v", namesEmpty, wantEmpty)
	}

	r2WithPrior := narrowLateRoundLanes(ModePR, 2, []string{"security", "text-formats"})
	var namesPrior []string
	for _, s := range r2WithPrior {
		namesPrior = append(namesPrior, s.Name)
	}
	wantPrior := []string{"regression", "correctness", "security", "concurrency-async", "text-formats"}
	if !slices.Equal(namesPrior, wantPrior) {
		t.Errorf("r2 (with prior findings) = %v, want %v", namesPrior, wantPrior)
	}
	if len(r2WithPrior) >= len(activeRoastLanes(ModePR, 2)) {
		t.Errorf("r2 did not narrow lanes: got %d vs full %d", len(r2WithPrior), len(activeRoastLanes(ModePR, 2)))
	}
}

func TestProductCritiqueParamAndPromptModes(t *testing.T) {
	t.Parallel()

	// Parsing & defaults.
	if cfg, err := ParseProductCritique(""); err != nil || cfg.Depth != DepthStandard || cfg.MaxRounds != 2 || cfg.Off {
		t.Errorf("ParseProductCritique(\"\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseProductCritique("off"); err != nil || cfg.Depth != DepthOff || cfg.MaxRounds != 0 || !cfg.Off {
		t.Errorf("ParseProductCritique(off) = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseProductCritique("quick"); err != nil || cfg.Depth != DepthQuick || cfg.MaxRounds != 1 || cfg.Off {
		t.Errorf("ParseProductCritique(quick) = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseProductCritique("standard"); err != nil || cfg.Depth != DepthStandard || cfg.MaxRounds != 2 || cfg.Off {
		t.Errorf("ParseProductCritique(standard) = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseProductCritique("deep"); err != nil || cfg.Depth != DepthDeep || cfg.MaxRounds != 2 || cfg.Off {
		t.Errorf("ParseProductCritique(deep) = (%+v, %v)", cfg, err)
	}
	if _, err := ParseProductCritique("turbo"); err == nil {
		t.Error("ParseProductCritique(turbo) expected error, got nil")
	}

	// Default resolution & --param depth inheritance on superauto and supercode.
	repo := preflightReadyRepo(t, "main")
	regs := map[string]*wf.Registration{}
	for _, r := range Registrations() {
		reg := r
		regs[reg.Def.Name()] = &reg
	}
	pAuto := map[string]string{"goal": "demo", "suite-command": "true", "skillVersion": "0.1.0"}
	if err := regs[EntrySuperAuto].ResolveRunParams(pAuto, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("superauto ResolveRunParams: %v", err)
	}
	if pAuto[ProductCritiqueParam] != string(DepthStandard) {
		t.Errorf("superauto default product-critique = %q, want standard", pAuto[ProductCritiqueParam])
	}
	pInherit := map[string]string{"goal": "demo", "suite-command": "true", "skillVersion": "0.1.0", DepthParam: string(DepthDeep)}
	if err := regs[EntrySuperAuto].ResolveRunParams(pInherit, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("superauto ResolveRunParams inherit: %v", err)
	}
	if pInherit[ProductCritiqueParam] != string(DepthDeep) {
		t.Errorf("superauto inherited product-critique = %q, want deep", pInherit[ProductCritiqueParam])
	}
	pOverride := map[string]string{"epic": "e1", "suite-command": "true", "skillVersion": "0.1.0", DepthParam: string(DepthDeep), ProductCritiqueParam: string(DepthOff)}
	if err := regs[EntrySuperCode].ResolveRunParams(pOverride, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("supercode ResolveRunParams override: %v", err)
	}
	if pOverride[ProductCritiqueParam] != string(DepthOff) {
		t.Errorf("supercode explicit product-critique = %q, want off", pOverride[ProductCritiqueParam])
	}

	// Prompt rendering branches cleanly on CRITIQUE_MODE (quick / standard / deep).
	root := skillsRootDir(t)
	sources := map[string]string{}
	for _, rel := range []string{"scratch.tmpl.md", "super-code/product-critique-prompt.tmpl.md"} {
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
	schema := prompttmpl.Schema{Inputs: map[string]prompttmpl.Field{
		"ROUND":                   {Type: &prompttmpl.Type{Kind: prompttmpl.Label}},
		"CRITIQUE_MODE":           {Type: &prompttmpl.Type{Kind: prompttmpl.Enum, Values: []string{"quick", "standard", "deep"}}},
		"GOAL":                    {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}},
		"NFR":                     {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"REQUIREMENT_CHECKLIST":   {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"WORKTREE":                {Type: &prompttmpl.Type{Kind: prompttmpl.Path}},
		"BRANCH":                  {Type: &prompttmpl.Type{Kind: prompttmpl.Branch}},
		"SPEC_PATH":               {Type: &prompttmpl.Type{Kind: prompttmpl.Path}},
		"SUITE_COMMAND":           {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}},
		"BUILD_COMMAND":           {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"PRIOR_SUMMARY":           {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"PRIOR_DEFECTS":           {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"PRIOR_POLISH_SUMMARY":    {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"SCENARIO_REPLAY_RESULTS": {Type: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}, Optional: true},
		"lastRefusal":             {Type: &prompttmpl.Type{Kind: prompttmpl.List, Elem: &prompttmpl.Type{Kind: prompttmpl.UntrustedText}}, Optional: true},
		"MODEL_CLASS":             {Type: &prompttmpl.Type{Kind: prompttmpl.Enum, Values: []string{"compact", "standard"}}},
		"FORKED":                  {Type: &prompttmpl.Type{Kind: prompttmpl.Flag}},
		"SCRATCH":                 {Type: &prompttmpl.Type{Kind: prompttmpl.Path}},
	}}
	prog, probs := set.Check(prompttmpl.Entry{File: "super-code/product-critique-prompt.tmpl.md"}, schema)
	if len(probs) > 0 {
		t.Fatalf("check problems: %v", probs)
	}
	for mode, wantSubstr := range map[string]string{
		"quick":    "Mode: quick (single-pass human UX critique)",
		"standard": "Mode: standard (blinded first-time user walkthrough)",
		"deep":     `Mode: deep (blinded first-time user + "Show, Don't Tell" artifact-first critique)`,
	} {
		vals := map[string]json.RawMessage{
			"ROUND":         json.RawMessage(`"1"`),
			"CRITIQUE_MODE": json.RawMessage(`"` + mode + `"`),
			"GOAL":          json.RawMessage(`"Build a CLI"`),
			"WORKTREE":      json.RawMessage(`".worktrees/super-auto/demo"`),
			"BRANCH":        json.RawMessage(`"super-auto/demo"`),
			"SPEC_PATH":     json.RawMessage(`"docs/spec.md"`),
			"SUITE_COMMAND": json.RawMessage(`"go test ./..."`),
			"MODEL_CLASS":   json.RawMessage(`"standard"`),
			"FORKED":        json.RawMessage(`false`),
			"SCRATCH":       json.RawMessage(`"/tmp/scratch"`),
		}
		res, err := prog.Render(vals, prompttmpl.Target{})
		if err != nil {
			t.Fatalf("render mode=%s: %v", mode, err)
		}
		var b strings.Builder
		for _, p := range res.Parts {
			b.WriteString(p.Text)
		}
		rendered := b.String()
		if !strings.Contains(rendered, wantSubstr) {
			t.Errorf("mode=%s rendered prompt missing %q", mode, wantSubstr)
		}
	}

	// Regression: a Round-1 verifier retry-fork sets FORKED=true without PRIOR_POLISH_SUMMARY.
	// It MUST stay in initial-walkthrough mode and MUST NOT claim Round 1 critique/polish already landed.
	r1RetryRes, err := prog.Render(map[string]json.RawMessage{
		"ROUND":         json.RawMessage(`"1"`),
		"CRITIQUE_MODE": json.RawMessage(`"standard"`),
		"GOAL":          json.RawMessage(`"Build a CLI"`),
		"WORKTREE":      json.RawMessage(`".worktrees/super-auto/demo"`),
		"BRANCH":        json.RawMessage(`"super-auto/demo"`),
		"SPEC_PATH":     json.RawMessage(`"docs/spec.md"`),
		"SUITE_COMMAND": json.RawMessage(`"go test ./..."`),
		"MODEL_CLASS":   json.RawMessage(`"standard"`),
		"FORKED":        json.RawMessage(`true`),
		"SCRATCH":       json.RawMessage(`"/tmp/scratch"`),
	}, prompttmpl.Target{})
	if err != nil {
		t.Fatalf("render Round-1 retry-fork: %v", err)
	}
	var r1Retry strings.Builder
	for _, p := range r1RetryRes.Parts {
		r1Retry.WriteString(p.Text)
	}
	r1Text := r1Retry.String()
	if strings.Contains(r1Text, "Independent post-polish verification") || strings.Contains(r1Text, "Round 1 defects to verify") {
		t.Errorf("Round-1 retry-fork (FORKED=true, no PRIOR_POLISH_SUMMARY) falsely entered post-polish verification mode:\n%s", r1Text)
	}
	for _, want := range []string{"## Context", "- Round: `1`", "### Goal and quality bar", "Build a CLI", "Mode: standard (blinded first-time user walkthrough)"} {
		if !strings.Contains(r1Text, want) {
			t.Errorf("Round-1 retry-fork missing %q in:\n%s", want, r1Text)
		}
	}

	// Post-polish Round 2 (fresh non-author verifier with PRIOR_POLISH_SUMMARY + SCENARIO_REPLAY_RESULTS)
	// renders independent verifier framing and deterministic scenario replay results.
	r2DeltaRes, err := prog.Render(map[string]json.RawMessage{
		"ROUND":                   json.RawMessage(`"2"`),
		"CRITIQUE_MODE":           json.RawMessage(`"standard"`),
		"GOAL":                    json.RawMessage(`"Build a CLI"`),
		"WORKTREE":                json.RawMessage(`".worktrees/super-auto/demo"`),
		"BRANCH":                  json.RawMessage(`"super-auto/demo"`),
		"SPEC_PATH":               json.RawMessage(`"docs/spec.md"`),
		"SUITE_COMMAND":           json.RawMessage(`"go test ./..."`),
		"PRIOR_SUMMARY":           json.RawMessage(`"Round 1 found bad exit code"`),
		"PRIOR_DEFECTS":           json.RawMessage(`"1. [Blocking] exit code 0 on invalid flag"`),
		"PRIOR_POLISH_SUMMARY":    json.RawMessage(`"Fixed CLI exit code on invalid flag"`),
		"SCENARIO_REPLAY_RESULTS": json.RawMessage(`"- [S1] PASS (exit 0)"`),
		"MODEL_CLASS":             json.RawMessage(`"standard"`),
		"FORKED":                  json.RawMessage(`false`),
		"SCRATCH":                 json.RawMessage(`"/tmp/scratch"`),
	}, prompttmpl.Target{})
	if err != nil {
		t.Fatalf("render Round-2 post-polish verification: %v", err)
	}
	var r2Delta strings.Builder
	for _, p := range r2DeltaRes.Parts {
		r2Delta.WriteString(p.Text)
	}
	r2Text := r2Delta.String()
	for _, want := range []string{
		"## Independent post-polish verification",
		"fresh, independent verifier context",
		"1. [Blocking] exit code 0 on invalid flag",
		"Fixed CLI exit code on invalid flag",
		"- [S1] PASS (exit 0)",
	} {
		if !strings.Contains(r2Text, want) {
			t.Errorf("Round-2 post-polish verification missing %q", want)
		}
	}
}

func TestFixTasksChainsSplitComponentChunksAndKeepsDisjointParallel(t *testing.T) {
	t.Parallel()

	pHub := form.MustParse[form.RepoPath]("hub.go")
	pOther := form.MustParse[form.RepoPath]("other.go")

	// 11 findings on hub.go (3 chained chunks: 5, 5, 1) + 1 disjoint finding on other.go (parallel).
	var findings []ReportFinding
	for i := range 11 {
		findings = append(findings, ReportFinding{
			Severity: SeverityBlocking,
			Location: fmt.Sprintf("hub.go:%d", i+1),
			Paths:    []form.Of[form.RepoPath]{pHub},
			Claim:    fmt.Sprintf("hub defect %d", i+1),
			Evidence: "ev",
		})
	}
	findings = append(findings, ReportFinding{
		Severity: SeverityShouldFix,
		Location: "other.go:10",
		Paths:    []form.Of[form.RepoPath]{pOther},
		Claim:    "disjoint defect",
		Evidence: "ev",
	})

	const baseSHA = "1111111111111111111111111111111111111111"
	spec := groupFindingsIntoFixTasks(findings, 1, "", "demo", "docs/spec.md", ".worktrees/super-auto/demo", "super-auto/demo", baseSHA, "true", "")

	if len(spec.Nodes) != 4 {
		t.Fatalf("nodes = %d, want 4 (3 chained hub chunks + 1 disjoint)", len(spec.Nodes))
	}
	wantEdges := []wf.EdgeSpec{
		{After: "fix-r1-1", Node: "fix-r1-2"},
		{After: "fix-r1-2", Node: "fix-r1-3"},
	}
	if !slices.Equal(spec.Edges, wantEdges) {
		t.Fatalf("spec.Edges = %+v, want %+v", spec.Edges, wantEdges)
	}

	// Verify onTaskNodeSettled rewires fix-r1-2 behind fix-r1-1-land while leaving disjoint fix-r1-4 independent.
	rawRes, err := json.Marshal(TaskWorkerResult{
		TaskID:            "fix-r1-1",
		Status:            TaskWorkerCompletedStatus,
		Head:              "2222222222222222222222222222222222222222",
		Worktree:          ".worktrees/super-auto/demo-task-fix-r1-1",
		Branch:            "super-auto/demo-task-fix-r1-1",
		IntegrationTree:   ".worktrees/super-auto/demo",
		IntegrationBranch: "super-auto/demo",
		SuiteCommand:      "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := wf.GraphSnapshot{
		Nodes: map[string]wf.GraphNodeView{
			"fix-r1-1": {ID: "fix-r1-1", Template: "task-worker", Status: wf.GraphNodeCompleted},
			"fix-r1-2": {ID: "fix-r1-2", Template: "task-worker", Status: wf.GraphNodePending},
			"fix-r1-3": {ID: "fix-r1-3", Template: "task-worker", Status: wf.GraphNodePending},
			"fix-r1-4": {ID: "fix-r1-4", Template: "task-worker", Status: wf.GraphNodePending},
		},
		Edges: spec.Edges,
	}
	delta, err := onTaskNodeSettled(snap, wf.SettledNode{
		ID:       "fix-r1-1",
		Template: "task-worker",
		Class:    wf.Accepted,
		Result:   rawRes,
	})
	if err != nil {
		t.Fatalf("onTaskNodeSettled: %v", err)
	}
	wantDeltaEdges := []wf.EdgeSpec{
		{After: "fix-r1-1", Node: "fix-r1-1-land"},
		{After: "fix-r1-1-land", Node: "fix-r1-2"},
	}
	if !slices.Equal(delta.Edges, wantDeltaEdges) {
		t.Fatalf("onTaskNodeSettled delta.Edges = %+v, want %+v", delta.Edges, wantDeltaEdges)
	}

	// Verify FixTasks GraphBounds.MaxDepth accommodates chained chunks up to MaxJudgeCap.
	for _, s := range wf.Inspect(Definition()).States {
		if s.Name == "FixTasks" {
			if s.Bounds == nil || s.Bounds.MaxDepth < 2*MaxJudgeCap {
				t.Errorf("FixTasks Bounds = %+v, want MaxDepth >= %d", s.Bounds, 2*MaxJudgeCap)
			}
		}
	}
}
