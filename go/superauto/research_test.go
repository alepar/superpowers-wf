package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// ---- Pure contract and dossier tests ----

func TestParseResearchModeAndCaps(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]ResearchMode{"": ResearchModeRoast, "off": ResearchModeOff, "triage": ResearchModeTriage, " roast ": ResearchModeRoast, "hybrid": ResearchModeHybrid} {
		if got, err := ParseResearchMode(in); err != nil || got != want {
			t.Errorf("ParseResearchMode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseResearchMode("deep"); err == nil {
		t.Error("ParseResearchMode(deep) accepted")
	}
	if _, err := parseCap(SpikeCapParam, "7", DefaultSpikeCap, maxSpikeCap); err == nil {
		t.Error("spike-cap 7 accepted")
	}

	var off preflightInfo
	applyResearch(&off, "off", "3", "1", "demo")
	if off.ResearchMode != "" || off.ResearchDossierPath != "" || off.ResearchCap != 0 {
		t.Errorf("off must leave research fields empty: %+v", off)
	}
	on := preflightInfo{WorktreePath: ".worktrees/super-auto/demo"}
	applyResearch(&on, "hybrid", "", "", "demo")
	if on.ResearchMode != "hybrid" || on.ResearchCap != 5 || on.SpikeCap != 2 || on.TriageItemCap != 4 || on.TriageSpikeCap != 1 {
		t.Errorf("hybrid defaults: %+v", on)
	}
	if on.ResearchDossierPath != ".worktrees/super-auto/demo/docs/superpowers/specs/demo/research-dossier.md" {
		t.Errorf("dossier path = %q", on.ResearchDossierPath)
	}
	if items, spikes := triageCaps(ResearchModeTriage, 5, 2); items != 5 || spikes != 2 {
		t.Errorf("triage caps = %d/%d", items, spikes)
	}
	if items, spikes := triageCaps(ResearchModeRoast, 5, 2); items != 0 || spikes != 0 {
		t.Errorf("roast arm must not triage: %d/%d", items, spikes)
	}
	if got := roastSpikeBudget(on, 1); got != 1 {
		t.Errorf("hybrid roast budget after 1 triage spike = %d, want 1", got)
	}
	if got := roastSpikeBudget(preflightInfo{ResearchMode: "roast", SpikeCap: 2}, 1); got != 1 {
		t.Errorf("roast arm budget after 1 round-1 spike = %d, want 1", got)
	}
	if got := roastSpikeBudget(preflightInfo{ResearchMode: "triage", SpikeCap: 2}, 0); got != 0 {
		t.Errorf("triage arm roast budget = %d, want 0", got)
	}
}

func TestCheckResearchItemsEnforcesCapsAndFields(t *testing.T) {
	t.Parallel()
	spike := exampleResearchItem()
	spike.ID, spike.Kind, spike.Trigger = "R2", ResearchSpike, TriggerRuntimeSpike
	cases := []struct {
		name           string
		items          []ResearchItem
		items_, spikes int
		want           string
	}{
		{"nil", nil, 5, 2, "items is required"},
		{"empty ok", []ResearchItem{}, 5, 2, ""},
		{"over item cap", []ResearchItem{exampleResearchItem(), spike}, 1, 2, "cap is 1"},
		{"over spike cap", []ResearchItem{exampleResearchItem(), spike}, 5, 0, "spikes, the cap is 0"},
		{"vague", []ResearchItem{{ID: "R1", Kind: ResearchDocsVerify, Trigger: TriggerDomainPriorArt, Question: "best practices?"}}, 5, 2, "cheapestCheck is required"},
		{"bad trigger", []ResearchItem{{ID: "R1", Kind: ResearchDocsVerify, Trigger: "curiosity", Question: "q", CheapestCheck: "c", KillCriteria: "k"}}, 5, 2, "trigger must be"},
		{"duplicate", []ResearchItem{exampleResearchItem(), exampleResearchItem()}, 5, 2, "duplicate id"},
	}
	for _, tc := range cases {
		err := checkResearchItems(tc.items, tc.items_, tc.spikes)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: unexpected error %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: error %v, want containing %q", tc.name, err, tc.want)
		}
	}
}

func TestCheckResearchFindingEvidenceRules(t *testing.T) {
	t.Parallel()
	ok := exampleResearchFinding()
	if err := checkResearchFinding(ok, false); err != nil {
		t.Fatalf("valid finding refused: %v", err)
	}
	noCite := ok
	noCite.Citations = nil
	if err := checkResearchFinding(noCite, false); err == nil || !strings.Contains(err.Error(), "citation") {
		t.Errorf("verified finding without citations: %v", err)
	}
	incon := ResearchFinding{ID: "R1", Kind: ResearchSpike, Status: ResearchInconclusive, Conclusion: "probe could not run"}
	if err := checkResearchFinding(incon, false); err != nil {
		t.Errorf("inconclusive spike needs no evidence: %v", err)
	}
	spike := ok
	spike.Kind = ResearchSpike
	if err := checkResearchFinding(spike, true); err == nil || !strings.Contains(err.Error(), "spikeCommand") {
		t.Errorf("spike without command: %v", err)
	}
	spike.SpikeCommand = "go run ./probe"
	if err := checkResearchFinding(spike, false); err == nil || !strings.Contains(err.Error(), "SPIKE_LOG_PATH") {
		t.Errorf("spike without observed log: %v", err)
	}
	if err := checkResearchFinding(spike, true); err != nil {
		t.Errorf("spike with command and log refused: %v", err)
	}
	// A judge seat may record docs-verify research but a spike only with budget.
	if err := checkSeatResearch(spike, RoastSeat{Name: "ground", ResearchMode: "roast"}); err == nil {
		t.Error("seat without spike budget accepted a spike")
	}
	if err := checkSeatResearch(spike, RoastSeat{Name: "ground", ResearchMode: "roast", SpikeAllowed: true}); err != nil {
		t.Errorf("seat with budget refused spike: %v", err)
	}
	if err := checkSeatResearch(ok, RoastSeat{Name: "ground"}); err == nil {
		t.Error("seat outside a research run accepted research")
	}
}

func TestDossierCompileAndMergeAreDeterministic(t *testing.T) {
	t.Parallel()
	items := []ResearchItem{exampleResearchItem(), {ID: "R2", Kind: ResearchSpike, Trigger: TriggerRuntimeSpike, Question: "Does reconnect replay?", CheapestCheck: "probe", KillCriteria: "duplicates"}, {ID: "R3", Kind: ResearchAlternatives, Trigger: TriggerExternalChoice, Question: "Which lib?", CheapestCheck: "docs", KillCriteria: "none fit"}}
	doc, _ := json.Marshal(exampleResearchFinding())
	res := wf.GraphResult{
		Completed: []wf.SettledNode{{ID: "R1", Template: "research-doc", Result: doc}},
		Failed:    []wf.SettledNode{{ID: "R2", Template: "research-spike", Class: wf.Blocked}},
		// R3 was dropped: it must still appear as inconclusive.
	}
	d := compileDossier(items, res)
	if len(d.Items) != 3 || d.Items[0].ID != "R1" || d.Items[1].ID != "R2" || d.Items[2].ID != "R3" {
		t.Fatalf("compiled items = %+v", d.Items)
	}
	if d.Items[1].Status != ResearchInconclusive || d.Items[1].Kind != ResearchSpike || d.Items[1].Limitations == "" {
		t.Errorf("failed spike must become inconclusive with limitations: %+v", d.Items[1])
	}
	if d.Items[2].Status != ResearchInconclusive || d.Items[2].Question != "Which lib?" {
		t.Errorf("dropped item must become inconclusive: %+v", d.Items[2])
	}
	a, b := dossierOut(d, 3), dossierOut(d, 3)
	if a.DossierJSON != b.DossierJSON || a.DossierMD != b.DossierMD {
		t.Error("dossier rendering is not deterministic")
	}
	if !strings.Contains(a.DossierMD, "## [R1] docs-verify — verified (triage)") || a.Count != 3 {
		t.Errorf("rendered dossier:\n%s", a.DossierMD)
	}

	roast := []ResearchFinding{{ID: "R1", Kind: ResearchSpike, Status: ResearchRefuted, Conclusion: "replay duplicates input", SpikeCommand: "probe"}}
	m := mergeDossier(d, roast)
	if m.SourceStage != "merged" || len(m.Items) != 4 || m.Items[3].ID != "R4" || m.Items[3].Source != "roast" {
		t.Errorf("merged = %+v", m)
	}
	if only := mergeDossier(ResearchDossier{}, roast); only.SourceStage != "roast" || only.Items[0].ID != "R1" {
		t.Errorf("roast-only merge = %+v", only)
	}
	if out := dossierOut(m, 1); out.Spikes != 1 || out.Added != 1 {
		t.Errorf("merge out spikes=%d added=%d", out.Spikes, out.Added)
	}
}

func TestSpikeAllowanceTakesTopRankedSpikes(t *testing.T) {
	t.Parallel()
	judged := []RoastFinding{
		{ID: "F1"},
		{ID: "F2", RoastScoutFinding: RoastScoutFinding{Spike: "Question: a"}},
		{ID: "F3", RoastScoutFinding: RoastScoutFinding{Spike: "Question: b"}},
		{ID: "F4", RoastScoutFinding: RoastScoutFinding{Spike: "Question: c"}},
	}
	got := spikeAllowance(judged, 2)
	if !got["F2"] || !got["F3"] || got["F4"] || got["F1"] {
		t.Errorf("allowance = %v", got)
	}
	if len(spikeAllowance(judged, 0)) != 0 {
		t.Error("zero budget allowed a spike")
	}
	if spikeSeat(RoastPlan{Mode: ModeDesign, SingleJudge: true}) != "ground" || spikeSeat(RoastPlan{Mode: ModeDesign}) != "reproduce" {
		t.Error("spike seat selection")
	}
}

func TestAttachResearchDossierPointsWorkersNextToSpec(t *testing.T) {
	t.Parallel()
	sp := form.MustParse[form.RepoPath]("docs/superpowers/specs/demo/demo-design.md")
	plan := DesignPlan{SpecPath: &sp, Summary: "s", Tasks: []TaskSpec{{ID: "T1", Title: "t", Goal: "g", Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("a.go")}}}}
	spec := buildInitialTaskGraph(plan, "demo", ".worktrees/super-auto/demo", "super-auto/demo", strings.Repeat("a", 40), "go test ./...", "")
	attachResearchDossier(&spec, plan, false)
	if in := spec.Nodes[0].Input.(TaskWorkerInput); in.ResearchDossier != "" {
		t.Errorf("off run attached dossier %q", in.ResearchDossier)
	}
	attachResearchDossier(&spec, plan, true)
	if in := spec.Nodes[0].Input.(TaskWorkerInput); in.ResearchDossier != "docs/superpowers/specs/demo/research-dossier.md" {
		t.Errorf("dossier = %q", in.ResearchDossier)
	}
	if got := researchDossierInWorktree(".worktrees/super-auto/demo-task-t1", "docs/superpowers/specs/demo/research-dossier.md"); got != ".worktrees/super-auto/demo-task-t1/docs/superpowers/specs/demo/research-dossier.md" {
		t.Errorf("in worktree = %q", got)
	}
}

// ---- Engine-driven routing tests (SuperDesign) ----

type researchRun struct {
	t        *testing.T
	repo     string
	x        wf.Executor
	run      wf.RunID
	records  string
	visits   map[string]int
	prompts  map[string][]string
	inputs   map[string][]map[string]string
	handlers map[string]func(in wf.Instruction) (json.RawMessage, bool)
}

const researchSpecRel = "docs/superpowers/specs/research-demo/spec.md"

func newResearchRun(t *testing.T, mode string, extra map[string]string) *researchRun {
	t.Helper()
	repo := preflightReadyRepo(t, "main")
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	d := SuperDesign()
	stateDir := filepath.Join(t.TempDir(), "state")
	runDir := func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) }
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs: []*wf.Def{d}, Assets: skillsRootDir(t), Harness: "claude", Workspace: repo, RunDir: runDir,
	})
	params := map[string]string{
		"slug": "research-demo", "base": "main", "repo": ".", "goal": "Add a --quiet flag.",
		"design-mode": "autonomous", "design-roast": "standard", DesignResearchParam: mode,
	}
	for k, v := range extra {
		params[k] = v
	}
	run, err := x.Run(d, params, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return &researchRun{t: t, repo: repo, x: x, run: run, records: filepath.Join(runDir(run), "records"),
		visits: map[string]int{}, prompts: map[string][]string{}, inputs: map[string][]map[string]string{},
		handlers: map[string]func(in wf.Instruction) (json.RawMessage, bool){}}
}

func (r *researchRun) worktree() string {
	return filepath.Join(r.repo, ".worktrees", "super-auto", "research-demo")
}

func stateKey(state string) string {
	if i := strings.LastIndex(state, "/"); i >= 0 {
		return state[i+1:]
	}
	return state
}

// drive answers every agent instruction until the run ends; handlers keyed by
// the bare state name override the defaults. A handler returning ok=false has
// already settled the instruction itself (for example by failing it).
func (r *researchRun) drive() wf.Instruction {
	t := r.t
	t.Helper()
	t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
	for range 256 {
		ins, err := r.x.Next(r.run, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				return in
			}
			if in.Kind == wf.InstructionRecovery {
				if err := r.x.(*wf.Engine).Recover(r.run, in.Name, wf.RecoveryGiveUp); err != nil {
					t.Fatalf("recover %s: %v", in.State, err)
				}
				continue
			}
			if in.Kind != wf.InstructionAgent {
				t.Fatalf("unexpected instruction kind=%v state=%s brief=%s", in.Kind, in.State, in.Brief)
			}
			key := stateKey(in.State)
			r.visits[key]++
			r.prompts[key] = append(r.prompts[key], in.Prompt)
			r.inputs[key] = append(r.inputs[key], in.Inputs)
			var out json.RawMessage
			if h, ok := r.handlers[key]; ok {
				var submit bool
				if out, submit = h(in); !submit {
					continue
				}
			} else {
				out = r.defaultAnswer(in, key, t1)
			}
			sub, err := r.x.Submit(r.run, wf.Submission{Token: in.Token, Output: out})
			if err != nil || len(sub.Refusal) > 0 {
				t.Fatalf("submit %s: err=%v refusal=%v", in.State, err, sub.Refusal)
			}
		}
	}
	t.Fatal("run did not end")
	return wf.Instruction{}
}

func writeVoteDocs(in wf.Instruction) {
	for _, f := range strings.Fields(in.Prompt) {
		f = strings.Trim(f, "`.,:;()[]\"'")
		if filepath.IsAbs(f) && strings.HasSuffix(f, "/vote.md") {
			_ = os.MkdirAll(filepath.Dir(f), 0o755)
			_ = os.WriteFile(f, []byte("## Command\nprobe\n## Output\nok\n"), 0o644)
		}
	}
}

func (r *researchRun) defaultAnswer(in wf.Instruction, key string, t1 TaskSpec) json.RawMessage {
	t := r.t
	switch key {
	case "Design", "DesignRefine":
		return trimPlanJSON(t, researchSpecRel, strings.ToLower(key), []TaskSpec{t1})
	case "DesignStepBack":
		out, _ := json.Marshal(designStepBackAdvice{Diagnosis: "root cause", Guidance: "update spec"})
		return out
	case "DesignTrim":
		return passThroughDesignTrim(t, in)
	case "ResearchTriage":
		out, _ := json.Marshal(ResearchTriageOut{Items: []ResearchItem{}, Rationale: "Repository-local change."})
		return out
	case "RoastExplore":
		out, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"spec.md"}})
		return out
	case "RoastScoutRun", "RoastScoutRunOther":
		out, _ := json.Marshal(RoastScoutAnswer{Findings: []RoastScoutFinding{}})
		return out
	case "RoastDedupe":
		var pool []struct {
			ID int `json:"id"`
		}
		_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
		groups := []RoastDedupeGroup{}
		for i, p := range pool {
			groups = append(groups, RoastDedupeGroup{IDs: []int{p.ID}, SuggestedSeverity: SeverityShouldFix, Rank: i + 1})
		}
		out, _ := json.Marshal(RoastDedupeGroups{Groups: groups})
		return out
	case "RoastSeatJudge":
		writeVoteDocs(in)
		out, _ := json.Marshal(RoastSeatAnswer{Verdict: "REJECT", Severity: SeverityFYI, Evidence: "premise holds"})
		return out
	case "RoastReport":
		out, _ := json.Marshal(RoastReportResult{Verdict: RoastHeadlineVerdict("clean"), Qualifiers: []string{}, Confirmed: []ReportFinding{}, Rejected: []string{"F1"}, Nits: []string{}, Escalations: []string{}, SeatAgreement: "1/1"})
		return out
	}
	t.Fatalf("no answer for agent state %s", in.State)
	return nil
}

func (r *researchRun) fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (r *researchRun) gitClean(dir string) bool {
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	return err == nil && strings.TrimSpace(string(out)) == ""
}

func (r *researchRun) spikeDirs() []string {
	m, _ := filepath.Glob(filepath.Join(r.repo, ".worktrees", "super-auto", "*-spike-*"))
	out, _ := exec.Command("git", "-C", r.repo, "worktree", "list", "--porcelain").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "-spike-") {
			m = append(m, line)
		}
	}
	return m
}

func (r *researchRun) readDossier() ResearchDossier {
	r.t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.records, ResearchDossierJSONPath))
	if err != nil {
		r.t.Fatalf("read dossier.json: %v", err)
	}
	var d ResearchDossier
	if err := json.Unmarshal(raw, &d); err != nil {
		r.t.Fatal(err)
	}
	return d
}

func requireSuccess(t *testing.T, end wf.Instruction) {
	t.Helper()
	if end.State != "Done" || end.Outcome != wf.Success {
		t.Fatalf("ended state=%s outcome=%s cause=%s", end.State, end.Outcome, end.Cause)
	}
}

// TestResearchOffKeepsBaselinePath: design-research=off never visits a
// research state, gives no agent a dossier path, and writes no dossier.
func TestResearchOffKeepsBaselinePath(t *testing.T) {
	t.Parallel()
	r := newResearchRun(t, "off", nil)
	requireSuccess(t, r.drive())
	if r.visits["ResearchTriage"] != 0 {
		t.Error("off visited ResearchTriage")
	}
	for state, ins := range r.inputs {
		for _, in := range ins {
			if _, ok := in["RESEARCH_DOSSIER_PATH"]; ok {
				t.Errorf("off gave %s a RESEARCH_DOSSIER_PATH", state)
			}
			if _, ok := in["RESEARCH_MODE"]; ok {
				t.Errorf("off gave %s a RESEARCH_MODE", state)
			}
		}
	}
	if r.fileExists(filepath.Join(r.records, ResearchDossierJSONPath)) {
		t.Error("off wrote a dossier")
	}
	if r.visits["RoastScoutRun"] == 0 {
		t.Error("off skipped the design roast")
	}
}

// TestResearchTriageEmptyItemsBypass (N1): items: [] goes straight to Design
// with no workers, no spikes and no dossier written or committed.
func TestResearchTriageEmptyItemsBypass(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"triage", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := newResearchRun(t, mode, nil)
			requireSuccess(t, r.drive())
			if r.visits["ResearchTriage"] != 1 {
				t.Errorf("triage visits = %d", r.visits["ResearchTriage"])
			}
			if r.visits["ResearchDocWorker"]+r.visits["SpikeWorker"] != 0 {
				t.Error("empty triage dispatched research workers")
			}
			if r.fileExists(filepath.Join(r.records, ResearchDossierJSONPath)) || r.fileExists(filepath.Join(r.worktree(), researchDossierRel("research-demo"))) {
				t.Error("empty triage wrote a dossier")
			}
			if !r.gitClean(r.worktree()) || len(r.spikeDirs()) != 0 {
				t.Error("integration worktree dirty or spike dirs left")
			}
		})
	}
}

func triageWith(items ...ResearchItem) func(wf.Instruction) (json.RawMessage, bool) {
	return func(wf.Instruction) (json.RawMessage, bool) {
		out, _ := json.Marshal(ResearchTriageOut{Items: items, Rationale: "External contracts."})
		return out, true
	}
}

func spikeItem(id string) ResearchItem {
	return ResearchItem{ID: id, Kind: ResearchSpike, Trigger: TriggerRuntimeSpike, Question: "Does the flag parse?", CheapestCheck: "run a probe", KillCriteria: "parse error"}
}

func absIn(repo, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(repo, p)
}

// TestResearchTriageGraphCompilesDossierAndCleansSpikes: one doc item and
// one spike that succeeds; the spike worktree exists while the worker runs
// and is gone afterwards; the dossier is written, committed, and handed to
// Design and DesignTrim.
func TestResearchTriageGraphCompilesDossierAndCleansSpikes(t *testing.T) {
	t.Parallel()
	r := newResearchRun(t, "triage", nil)
	r.handlers["ResearchTriage"] = triageWith(exampleResearchItem(), spikeItem("R2"))
	r.handlers["ResearchDocWorker"] = func(wf.Instruction) (json.RawMessage, bool) {
		out, _ := json.Marshal(exampleResearchFinding())
		return out, true
	}
	sawWorktree := false
	r.handlers["SpikeWorker"] = func(in wf.Instruction) (json.RawMessage, bool) {
		wt := absIn(r.repo, in.Inputs["SPIKE_WORKTREE"])
		if _, err := os.Stat(filepath.Join(wt, ".git")); err == nil {
			sawWorktree = true
		}
		log := absIn(r.repo, in.Inputs["SPIKE_LOG_PATH"])
		_ = os.MkdirAll(filepath.Dir(log), 0o755)
		_ = os.WriteFile(log, []byte("$ go run ./probe\nok\n"), 0o644)
		f := ResearchFinding{ID: "R2", Kind: ResearchSpike, Status: ResearchVerified, Conclusion: "flag parses",
			DesignImplications: []string{"keep flag parsing in main"}, SpikeCommand: "go run ./probe", SpikeArtifact: log,
			Citations: []ResearchCitation{{Source: "go run ./probe", Quote: "ok"}}}
		out, _ := json.Marshal(f)
		return out, true
	}
	requireSuccess(t, r.drive())
	if !sawWorktree {
		t.Error("spike worker ran without its detached worktree")
	}
	if dirs := r.spikeDirs(); len(dirs) != 0 {
		t.Errorf("spike worktree left behind: %v", dirs)
	}
	d := r.readDossier()
	if d.SourceStage != "triage" || len(d.Items) != 2 || d.Items[1].Status != ResearchVerified {
		t.Errorf("dossier = %+v", d)
	}
	committed := filepath.Join(r.worktree(), researchDossierRel("research-demo"))
	if !r.fileExists(committed) || !r.gitClean(r.worktree()) {
		t.Error("dossier not committed cleanly in the integration worktree")
	}
	for _, state := range []string{"Design", "DesignTrim"} {
		if len(r.inputs[state]) == 0 || r.inputs[state][0]["RESEARCH_DOSSIER_PATH"] == "" {
			t.Errorf("%s did not receive RESEARCH_DOSSIER_PATH", state)
		}
	}
	if !strings.Contains(r.prompts["DesignTrim"][0], "load-bearing") {
		t.Error("DesignTrim prompt lacks the dossier guidance")
	}
	if !strings.Contains(r.prompts["RoastScoutRun"][0], "Settled research items") {
		t.Error("triage arm roast is not dossier-aware")
	}
	if strings.Contains(strings.Join(r.prompts["RoastSeatJudge"], "\n"), "counter-spike budget") {
		t.Error("triage arm gave a judge a counter-spike budget")
	}
}

// TestResearchSpikeCleanupOnWorkerFailure: a spike worker that fails still
// removes its worktree, and the item becomes inconclusive; the design run
// continues.
func TestResearchSpikeCleanupOnWorkerFailure(t *testing.T) {
	t.Parallel()
	r := newResearchRun(t, "triage", nil)
	r.handlers["ResearchTriage"] = triageWith(spikeItem("R1"))
	sawWorktree := false
	r.handlers["SpikeWorker"] = func(in wf.Instruction) (json.RawMessage, bool) {
		if _, err := os.Stat(filepath.Join(absIn(r.repo, in.Inputs["SPIKE_WORKTREE"]), ".git")); err == nil {
			sawWorktree = true
		}
		// Leave junk in the spike worktree, then fail.
		_ = os.WriteFile(filepath.Join(absIn(r.repo, in.Inputs["SPIKE_WORKTREE"]), "probe.go"), []byte("package main\n"), 0o644)
		if _, err := r.x.(*wf.Engine).FailedAs(r.run, in.Name, "probe crashed", wf.FailBlocked); err != nil {
			t.Fatalf("FailedAs: %v", err)
		}
		return nil, false
	}
	requireSuccess(t, r.drive())
	if !sawWorktree {
		t.Error("spike worker ran without its detached worktree")
	}
	if dirs := r.spikeDirs(); len(dirs) != 0 {
		t.Errorf("spike worktree left behind after failure: %v", dirs)
	}
	d := r.readDossier()
	if len(d.Items) != 1 || d.Items[0].Status != ResearchInconclusive || d.Items[0].Limitations == "" {
		t.Errorf("failed spike dossier = %+v", d.Items)
	}
	if r.visits["Design"] != 1 {
		t.Error("design did not run after a failed spike")
	}
	if !r.gitClean(r.worktree()) {
		t.Error("integration worktree dirty")
	}
}

// TestResearchTriageCapRefused: more spikes than the cap are refused and the
// retry route sends the run on to Design without research.
func TestResearchTriageCapRefused(t *testing.T) {
	t.Parallel()
	r := newResearchRun(t, "triage", map[string]string{SpikeCapParam: "1"})
	refused := false
	r.handlers["ResearchTriage"] = func(in wf.Instruction) (json.RawMessage, bool) {
		out, _ := json.Marshal(ResearchTriageOut{Items: []ResearchItem{spikeItem("R1"), spikeItem("R2")}, Rationale: "two spikes"})
		sub, err := r.x.Submit(r.run, wf.Submission{Token: in.Token, Output: out})
		if err != nil {
			t.Fatal(err)
		}
		refused = len(sub.Refusal) > 0 && strings.Contains(strings.Join(sub.Refusal, " "), "cap is 1")
		return nil, false
	}
	requireSuccess(t, r.drive())
	if !refused {
		t.Error("triage over the spike cap was not refused")
	}
	if r.visits["SpikeWorker"] != 0 || r.visits["Design"] != 1 {
		t.Errorf("visits = %v", r.visits)
	}
}

func roastSpikeScout(in wf.Instruction) (json.RawMessage, bool) {
	out, _ := json.Marshal(RoastScoutAnswer{Findings: []RoastScoutFinding{{
		Claim: "The spec assumes --quiet is accepted by the CLI parser", Location: "spec.md: Flags",
		Category: "feasibility", External: true, Evidence: "No doc or probe cited.",
		Kind: "UNVERIFIED-ASSUMPTION", Spike: "Question: does the parser accept --quiet? / Cheapest test: run it / Kill criteria: error",
	}}})
	return out, true
}

func seatWithResearch(t *testing.T) func(wf.Instruction) (json.RawMessage, bool) {
	return func(in wf.Instruction) (json.RawMessage, bool) {
		writeVoteDocs(in)
		ans := RoastSeatAnswer{Verdict: "REJECT", Severity: SeverityFYI, Evidence: "probe shows the parser accepts --quiet"}
		if strings.Contains(in.Prompt, "counter-spike budget") {
			ans.Research = &ResearchFinding{ID: "R1", Kind: ResearchSpike, Status: ResearchVerified, Conclusion: "parser accepts --quiet",
				DesignImplications: []string{"no custom parsing needed"}, SpikeCommand: "go run ./probe --quiet",
				Citations: []ResearchCitation{{Source: "go run ./probe --quiet", Quote: "ok"}}}
		}
		out, _ := json.Marshal(ans)
		return out, true
	}
}

// TestResearchRoastArmRecordsCounterSpike (P-C): no triage; the scout raises
// an unverified assumption with a spike, the single judge seat gets the
// counter-spike budget, and DossierMerge writes and commits a roast dossier.
func TestResearchRoastArmRecordsCounterSpike(t *testing.T) {
	t.Parallel()
	r := newResearchRun(t, "roast", nil)
	r.handlers["RoastScoutRun"] = roastSpikeScout
	r.handlers["RoastSeatJudge"] = seatWithResearch(t)
	requireSuccess(t, r.drive())
	if r.visits["ResearchTriage"] != 0 {
		t.Error("roast arm ran triage")
	}
	if !strings.Contains(r.prompts["RoastScoutRun"][0], "UNVERIFIED-ASSUMPTION") || !strings.Contains(r.prompts["RoastScoutRun"][0], "Research mode") {
		t.Error("roast arm scout prompt lacks research guidance")
	}
	if !strings.Contains(strings.Join(r.prompts["RoastSeatJudge"], "\n"), "counter-spike budget") {
		t.Error("judge seat got no counter-spike budget")
	}
	d := r.readDossier()
	// Two scout lanes raise the claim and dedupe keeps two groups here; the
	// spike cap of 2 lets both judged findings counter-spike.
	if d.SourceStage != "roast" || len(d.Items) != 2 || d.Items[0].Kind != ResearchSpike || d.Items[0].Source != "roast" || d.Items[0].SpikeArtifact == "" || !strings.Contains(d.Items[0].Question, "--quiet") {
		t.Errorf("roast dossier = %+v", d)
	}
	if !r.fileExists(filepath.Join(r.worktree(), researchDossierRel("research-demo"))) || !r.gitClean(r.worktree()) {
		t.Error("roast dossier not committed cleanly")
	}
}

// TestResearchHybridMergesTriageAndRoast (P-D): a triage doc item plus a
// roast counter-spike merge into one dossier with renumbered IDs; the roast
// spike budget is what the triage left.
func TestResearchHybridMergesTriageAndRoast(t *testing.T) {
	t.Parallel()
	r := newResearchRun(t, "hybrid", nil)
	r.handlers["ResearchTriage"] = triageWith(exampleResearchItem())
	r.handlers["ResearchDocWorker"] = func(wf.Instruction) (json.RawMessage, bool) {
		out, _ := json.Marshal(exampleResearchFinding())
		return out, true
	}
	r.handlers["RoastScoutRun"] = roastSpikeScout
	r.handlers["RoastSeatJudge"] = seatWithResearch(t)
	requireSuccess(t, r.drive())
	if !strings.Contains(r.prompts["RoastScoutRun"][0], "Settled research items") {
		t.Error("hybrid roast scouts did not get the triage dossier")
	}
	d := r.readDossier()
	if d.SourceStage != "merged" || len(d.Items) != 3 || d.Items[0].Source != "triage" || d.Items[1].ID != "R2" || d.Items[1].Source != "roast" || d.Items[2].ID != "R3" {
		t.Errorf("merged dossier = %+v", d)
	}
	if !r.gitClean(r.worktree()) || len(r.spikeDirs()) != 0 {
		t.Error("worktree dirty or spike dirs left")
	}
}

// TestDesignRoastResearchInputsOnlyForResearchArms checks the RoastInput a
// research arm builds versus off.
func TestDesignRoastResearchInputsOnlyForResearchArms(t *testing.T) {
	t.Parallel()
	base := RoastInput{Mode: ModeDesign}
	pf := preflightInfo{ResearchMode: "hybrid", SpikeCap: 2, ResearchDossierPath: "x/research-dossier.md"}
	triage := dossierOut(ResearchDossier{Version: 1, SourceStage: "triage", Items: []ResearchFinding{exampleResearchFinding()}}, 1)
	in := researchRoastInput(base, pf, triage)
	if in.ResearchMode != "hybrid" || in.ResearchDossier == nil || in.SpikeCap != 2 || in.ResearchDossierPath == "" {
		t.Errorf("hybrid roast input = %+v", in)
	}
	if got := renderDossierIndex(in.ResearchDossier); !strings.Contains(got, "[R1] docs-verify, verified") {
		t.Errorf("index = %q", got)
	}
}

// TestRoastRefutedResearchForcesDesignRefine verifies that a refuted research
// verdict from DesignRoastResearch forces DesignRefine even when the roast
// panel reported zero Blocking findings, passes the refuted summary into
// DESIGN_FINDINGS, and commits research-dossier.md even when docs/superpowers
// is in .gitignore.
func TestRoastRefutedResearchForcesDesignRefine(t *testing.T) {
	t.Parallel()
	r := newResearchRun(t, "roast", nil)
	// Ignore docs/superpowers in .gitignore to exercise the git add -f path.
	if err := os.WriteFile(filepath.Join(r.repo, ".gitignore"), []byte("docs/superpowers\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "-q", "-m", "ignore specs dir"}} {
		if out, err := exec.Command("git", append([]string{"-C", r.repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	r.handlers["RoastScoutRun"] = roastSpikeScout
	r.handlers["RoastDedupe"] = func(in wf.Instruction) (json.RawMessage, bool) {
		var pool []struct {
			ID int `json:"id"`
		}
		_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
		groups := []RoastDedupeGroup{}
		for i, p := range pool {
			groups = append(groups, RoastDedupeGroup{IDs: []int{p.ID}, SuggestedSeverity: SeverityShouldFix, Rank: i + 1})
		}
		out, _ := json.Marshal(RoastDedupeGroups{Groups: groups})
		return out, true
	}
	r.handlers["RoastSeatJudge"] = func(in wf.Instruction) (json.RawMessage, bool) {
		writeVoteDocs(in)
		// Reject the finding itself (0 Blocking, 0 Should-fix) so only the refuted research verdict triggers DesignStepBack -> DesignRefine.
		ans := RoastSeatAnswer{Verdict: "REJECT", Severity: SeverityFYI, Evidence: "flag rejected by probe"}
		if strings.Contains(in.Prompt, "counter-spike budget") {
			ans.Research = &ResearchFinding{
				ID:                 "R1",
				Kind:               ResearchSpike,
				Status:             ResearchRefuted,
				Conclusion:         "tool --quiet does not exist",
				DesignImplications: []string{"remove --quiet from spec"},
				Citations:          []ResearchCitation{{Source: "tool --help", Quote: "unknown flag: --quiet"}},
				SpikeCommand:       "tool --quiet",
			}
		}
		out, _ := json.Marshal(ans)
		return out, true
	}
	requireSuccess(t, r.drive())
	if len(r.prompts["DesignRefine"]) == 0 {
		t.Fatalf("expected DesignRefine to run when roast research is refuted; visits=%v", r.visits)
	}
	if !strings.Contains(r.prompts["DesignRefine"][0], "Refuted research assumptions") || !strings.Contains(r.prompts["DesignRefine"][0], "tool --quiet does not exist") {
		t.Errorf("DesignRefine prompt missing refuted research summary:\n%s", r.prompts["DesignRefine"][0])
	}
	if !r.fileExists(filepath.Join(r.worktree(), researchDossierRel("research-demo"))) || !r.gitClean(r.worktree()) {
		t.Error("roast dossier not committed cleanly despite .gitignore")
	}
}
