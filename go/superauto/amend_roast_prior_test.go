package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// amendRoastRecording is B3 resumed on the wf-amend fix (rewound at died,
// adopted): the AmendRoast child's recorded input (seq 3028), its
// assemble-args argv (3040) and result (3042).
type amendRoastRecording struct {
	Source  string `json:"source"`
	Records []struct {
		Seq  int `json:"Seq"`
		Data struct {
			Input *struct {
				Round int                 `json:"round"`
				Prior wf.Ref[RoastReport] `json:"prior"`
			} `json:"Input"`
			Argv   []json.RawMessage `json:"argv"`
			Output *struct {
				Exit   int
				Stderr string
			} `json:"Output"`
		} `json:"Data"`
	} `json:"records"`
}

func spawnedAmendRoastInputs(t *testing.T, tr *wftest.Trace) []string {
	t.Helper()
	var inputs []string
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalChildSpawned {
			continue
		}
		if b, _ := json.Marshal(r.Data); strings.Contains(string(b), `"source":"amend-roast"`) {
			inputs = append(inputs, string(b))
		}
	}
	return inputs
}

// The amend roast numbers its round after the caller's (Round+1) but was given
// no prior report, so from iteration 2 on assemble-args refused it (exit 2)
// and every amend roast degraded before judging (spw-ftp, B3 fork seq 3042).
// The first amend roast's prior is the caller's last design report, round
// Round; the recorded failure is reproduced against the real script.
func TestAmendRoastRecordedPrior(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/replay/fanout2-b3-amend-roast.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec amendRoastRecording
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	var round int
	for _, r := range rec.Records {
		switch {
		case r.Data.Input != nil:
			round = r.Data.Input.Round
			if r.Data.Input.Prior.Path != "" {
				t.Fatalf("fixture prior %q", r.Data.Input.Prior.Path)
			}
		case r.Data.Output != nil:
			if r.Data.Output.Exit != 2 || !strings.Contains(r.Data.Output.Stderr, "needs --prior-report") {
				t.Fatalf("fixture result %+v", r.Data.Output)
			}
		}
	}
	if round != 3 {
		t.Fatalf("fixture round %d", round)
	}

	// The real contract: round 3 with an empty prior is refused; with the
	// previous round's report it is not refused for the prior.
	script, err := filepath.Abs("../../skills/super-roast/scripts/assemble-args")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	prior := filepath.Join(dir, "demo-roast-design-2.md")
	if err := os.WriteFile(prior, []byte("# Roast report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		prior   string
		refused bool
	}{{"", true}, {prior, false}} {
		cmd := exec.Command("bash", script, "--quiet", "--mode", "design", "--inputs", "spec.md", "--iteration", "3",
			"--out", filepath.Join(dir, "args.json"), "--prior-report", tc.prior)
		cmd.Dir = dir
		out, _ := cmd.CombinedOutput()
		if got := strings.Contains(string(out), "needs --prior-report") || strings.Contains(string(out), "prior report not found"); got != tc.refused {
			t.Errorf("prior %q: refused for the prior %v, want %v: %s", tc.prior, got, tc.refused, out)
		}
	}

	// The cycle at the recorded numbering (Round 2, amend round 3) hands the
	// roast the round-2 report.
	w := redesignWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	inputs := spawnedAmendRoastInputs(t, tr)
	if len(inputs) != 1 {
		t.Fatalf("amend roasts spawned %d; route %v", len(inputs), tr.Route())
	}
	if !strings.Contains(inputs[0], `"round":3`) || !strings.Contains(inputs[0], "records/demo-roast-design-2.md") {
		t.Errorf("amend roast input lacks round 3 with the round-2 prior: %s", inputs[0])
	}
}

// A reportless scout still consumes its slot and uses an earlier report
// when the most recent round supplied no report.
func TestReportlessScopedAmendConsumesOneRound(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	withDesignReports(w, func() []string { return []string{"demo-roast-design-1.md"} })
	result := RoastResult{Verdict: Degraded, Findings: wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-3-findings.json"}}
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood), wftest.SubmitAt("fakeRoastRound", result))
	inputs := spawnedAmendRoastInputs(t, tr)
	if len(inputs) != 1 || !strings.Contains(inputs[0], `"round":3`) || !strings.Contains(inputs[0], "demo-roast-design-1.md") {
		t.Fatalf("amend did not number and scope a reportless roast: %v; route %v", inputs, tr.Route())
	}
	applied := amendResult(t, tr)
	if applied.AmendRounds != 1 || applied.Base != headH1 || applied.Head != headH2 {
		t.Errorf("reportless amend should count one roast and expose the landed range: %+v", applied)
	}
}

func TestAmendRoastResumeAfterReportlessChild(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		t.Run(strconv.FormatBool(fail), func(t *testing.T) {
			w := redesignWorld()
			listings := 0
			withDesignReportsResult(w, func() shell.Result {
				listings++
				if fail && listings > 1 {
					return shell.Result{Exit: 1, Stderr: "unlistable records"}
				}
				return shell.Result{Stdout: "1.md\n"}
			})
			result := RoastResult{Verdict: Degraded, Findings: wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-3-findings.json"}}
			tr := runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood),
				wftest.SubmitAt("fakeRoastRound", result), wftest.CrashAt(wf.JournalChildSettled), wftest.Resume())
			want := "RedesignApplied"
			if fail {
				want = "RedesignUnfiled"
			}
			if tr.Terminal() != want || len(spawnedAmendRoastInputs(t, tr)) != 1 {
				t.Fatalf("want %s and exactly one spawn; route %v", want, tr.Route())
			}
		})
	}
}

// The scoped child input and outcome changed. A journal that used the
// earlier roast definition must keep that definition pinned through resume.
func TestAmendRoastOldJournalRequiresPinnedDefinition(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/replay/amend-roast-midflight-f501735b.json")
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Records []wf.JournalRecord
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	j := wf.MemJournal()
	run := old.Records[0].Run
	unlock, err := j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range old.Records {
		if err := j.Append(r); err != nil {
			unlock()
			t.Fatal(err)
		}
	}
	unlock()
	d := redesignHarness()
	e := wf.NewEngine(j, wf.NewAdapters(), wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootFor(t), Defs: []*wf.Def{d}, Adopt: true})
	if _, err := e.Next(run, ""); err == nil || !strings.Contains(err.Error(), "definition hash differs") ||
		!strings.Contains(err.Error(), "AmendRoast") {
		t.Fatalf("expected the engine to require the old pinned definition, got %v", err)
	}
}

// The mark comes from the settling roast's own result alone.
func TestAmendRoastSettledMark(t *testing.T) {
	t.Parallel()
	findings := func(round int) wf.Ref[FindingsLedger] {
		return wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-" + strconv.Itoa(round) + "-findings.json"}
	}
	for _, tc := range []struct {
		name      string
		result    RoastResult
		ok        bool
		wantRound int
		wantPath  string
	}{
		{"report", RoastResult{Report: wf.Ref[RoastReport]{Path: "/records/demo-roast-design-2.md"}, Findings: findings(2)}, true, 2, "/records/demo-roast-design-2.md"},
		{"reportless round 3", RoastResult{Verdict: Degraded, Findings: findings(3)}, true, 2, "{records}/{slug}-roast-design-2.md"},
		// A route-back-numbered run left no round-4 report: the mark is the
		// highest report that exists below the attempted round.
		{"reportless round 5 over a gap", RoastResult{Verdict: Degraded, Findings: findings(5)}, true, 2, "{records}/{slug}-roast-design-2.md"},
		{"reportless round 1", RoastResult{Verdict: Degraded, Findings: findings(1)}, true, 0, ""},
		{"names no round", RoastResult{Verdict: Degraded}, false, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := designReportRounds("1.md\n2.md\n4-step-back.md\n3.report.json\n04.md\nside-roast-design-4.md\n")
			m, ok, err := amendRoastSettledMark(tc.result, func() (map[int]bool, error) { return listing, nil })
			if err != nil {
				t.Fatal(err)
			}
			if ok != tc.ok || m.Round != tc.wantRound || (m.Report.Path != tc.wantPath && m.Report.Path != wf.PathTemplate(tc.wantPath)) {
				t.Errorf("mark %+v ok %v, want round %d %q ok %v", m, ok, tc.wantRound, tc.wantPath, tc.ok)
			}
		})
	}
}

// withDesignReports answers the Settled state's report listing with names,
// as the script prints them (the remainder after the slug's prefix).
func withDesignReports(w *wftest.World, names func() []string) {
	withDesignReportsResult(w, func() shell.Result {
		var out []string
		for _, n := range names() {
			out = append(out, strings.TrimPrefix(n, "demo-roast-design-"))
		}
		return shell.Result{Stdout: strings.Join(out, "\n")}
	})
}

// withDesignReportsResult answers the report listing with result.
func withDesignReportsResult(w *wftest.World, result func() shell.Result) {
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"design-reports"`) {
				b, _ := json.Marshal(result())
				return b, true
			}
			return next(d)
		}
	})
}

// designReportsObservation is the listing as bound in the harness.
func designReportsObservation() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", designReportsScript, "design-reports", "/records", "demo").In("/wt"))
}

// The real listing script names only this slug's design reports.
func TestDesignReportsScriptListsOnlyReports(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, f := range []string{"demo-roast-design-1.md", "demo-roast-design-3.md", "demo-roast-design-2-step-back.md", "demo-roast-design-2-findings.json", "demo-roast-design-4.report.json", "other-roast-design-2.md", "demo-roast-code-2.md",
		// Another slug sharing the prefix, and a non-canonical round.
		"demo-roast-design-side-roast-design-2.md", "demo-roast-design-02.md", "demo-roast-design-05.md"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		dir  string
		want map[int]bool
	}{{dir, map[int]bool{1: true, 3: true}}} {
		out, err := exec.Command("bash", "-c", designReportsScript, "design-reports", tc.dir, "demo").Output()
		if err != nil {
			t.Fatal(err)
		}
		got := designReportRounds(string(out))
		if len(got) != len(tc.want) || !got[1] && tc.want[1] || !got[3] && tc.want[3] {
			t.Errorf("%s: rounds %v, want %v (listing %q)", tc.dir, got, tc.want, out)
		}
		if strings.Contains(string(out), "/") {
			t.Errorf("listing carries paths, not basenames: %q", out)
		}
	}
	// A missing or unlistable records directory is a failed scan, not an
	// empty one.
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	for _, d := range []string{filepath.Join(dir, "missing"), locked} {
		out, err := exec.Command("bash", "-c", designReportsScript, "design-reports", d, "demo").Output()
		if err == nil || len(out) != 0 {
			t.Errorf("%s: listing succeeded (%q), want a non-zero exit", d, out)
		}
	}
}

// A code step-back can amend design before any design roast was run.
func TestCodeAmendWithSkippedDesignRoastUsesScopedFirstRound(t *testing.T) {
	redesignHarnessRounds = 0
	defer func() { redesignHarnessRounds = 2 }()
	w := redesignWorld()
	root := skillsRootFor(t)
	wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-code-1.json").In("/wt")), planOut(t, BeadPlan{}))
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
	tr := wftest.New(redesignHarness(LoopCode), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithOptions(Options{SkipPlanRoast: true}), wftest.WithWorld(w), wftest.WithTB(t)).
		Run(amendDraft(AmendWritten, amendLastGood), roastRound(Degraded, 0, ""))
	inputs := spawnedAmendRoastInputs(t, tr)
	if len(inputs) != 1 {
		t.Fatalf("want one scoped amend roast, got %v; route %v", inputs, tr.Route())
	}
	if !strings.Contains(inputs[0], `"round":1`) || !strings.Contains(inputs[0], `"cycle":`) ||
		!strings.Contains(inputs[0], `"prior":{"Hash":"","Path":""}`) || !strings.Contains(inputs[0], "No prior design roast report") {
		t.Fatalf("code amend at design round zero spawned without scoped first-round evidence: %s", inputs[0])
	}
}

// Use Git patches to verify the amendment observation preserves every changed
// spec and reads the selected revisions even if the worktree has other edits.
func TestAmendDiffScopesRootAndNestedSpecs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(file, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root := amendFixturePath
	nested := "docs/superpowers/specs/demo/demo--store-design.md"
	rootSpec := "# Root\n\n## Transition\n\nold transition\n"
	nestedSpec := "# Store\n\n## Backpressure\n\nold queue behavior\n"
	git("init", "-q")
	git("config", "user.email", "test@example.test")
	git("config", "user.name", "test")
	write(root, rootSpec)
	write(nested, nestedSpec)
	git("add", ".")
	git("commit", "-qm", "before")
	base := git("rev-parse", "HEAD")
	write(root, strings.Replace(rootSpec, "old transition", "new transition", 1))
	write(nested, strings.Replace(nestedSpec, "old queue behavior", "new queue behavior", 1))
	git("commit", "-qam", "amend")
	tip := git("rev-parse", "HEAD")
	write(nested, "# Uncommitted\n")
	pathspec := "docs/superpowers/specs/demo/*-design.md"
	cmd := exec.Command("bash", "-c", amendDiffScript, "amend-diff", base, tip, pathspec)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("amend diff: %v: %s", err, out)
	}
	got, err := amendSpecChanges(string(out), NewLedger(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wantDiff := git("diff", "--no-renames", "--no-color", "--no-ext-diff", "--no-textconv", base, tip, "--", pathspec)
	if got.Base != base || got.Head != tip || !slices.Equal(got.Fixes, []string{tip}) || strings.TrimSpace(got.Diff) != wantDiff {
		t.Errorf("amend evidence did not retain the bare Git range: %+v", got)
	}
	if len(got.Sections) != 2 || !slices.Equal(got.Sections[root], []string{"Transition"}) ||
		!slices.Equal(got.Sections[nested], []string{"Backpressure"}) {
		t.Errorf("amend scope mapped the wrong file headings: %v", got.Sections)
	}
}
