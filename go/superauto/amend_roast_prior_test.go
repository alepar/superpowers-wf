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
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, "last-good"), roastRound(Converged, 0, "r.md"))
	inputs := spawnedAmendRoastInputs(t, tr)
	if len(inputs) != 1 {
		t.Fatalf("amend roasts spawned %d; route %v", len(inputs), tr.Route())
	}
	if !strings.Contains(inputs[0], `"round":3`) || !strings.Contains(inputs[0], "records/demo-roast-design-2.md") {
		t.Errorf("amend roast input lacks round 3 with the round-2 prior: %s", inputs[0])
	}
}

// The next amend roast follows the last emitted amend report (any verdict),
// else the caller's round; assemble-args takes a prior exactly at round >= 2.
func TestAmendRoastNext(t *testing.T) {
	r3 := wf.Ref[RoastReport]{Path: "/records/demo-roast-design-3.md"}
	for _, tc := range []struct {
		name      string
		mark      amendRoastMark
		round     int
		wantRound int
		wantPrior string
	}{
		{"first amend roast", amendRoastMark{}, 2, 3, "{records}/{slug}-roast-design-2.md"},
		{"after an emitted report", amendRoastMark{Report: r3, Round: 3}, 2, 4, r3.Path},
		{"no caller round", amendRoastMark{}, 0, 1, ""},
		{"degraded with a report at caller round 0", amendRoastMark{Report: wf.Ref[RoastReport]{Path: "r1.md"}, Round: 1}, 0, 2, "r1.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			round, prior := amendRoastNext(tc.mark, tc.round)
			if round != tc.wantRound || (prior.Path != tc.wantPrior && prior.Path != wf.PathTemplate(tc.wantPrior)) {
				t.Errorf("round %d prior %q, want %d %q", round, prior.Path, tc.wantRound, tc.wantPrior)
			}
		})
	}
}

// Re-review 2, blocking 1: a degraded roast may still emit a report, and a
// reportless one must not lose the last. Over route-backs at caller round 0:
// a degraded roast with a report is the next round's prior; a reportless
// degraded roast after a reported one leaves that report as prior and its
// round free. assemble-args' rule (prior exactly at round >= 2, the prior
// never the round's own report) holds for every spawned roast.
func TestAmendRoastRouteBackTracksEmittedReports(t *testing.T) {
	redesignHarnessRounds = 0
	defer func() { redesignHarnessRounds = 2 }()
	// As the real roast does, every result names its round's findings path.
	report := func(v RoastVerdict, round int, path string) wftest.Step {
		findings := wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-" + strconv.Itoa(round) + "-findings.json"}
		return wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: v, Report: wf.Ref[RoastReport]{Path: path}, Findings: findings})
	}
	for _, tc := range []struct {
		name   string
		roasts []wftest.Step
		want   []string // round:prior per spawned amend roast
	}{
		{"degraded with a report", []wftest.Step{report(Degraded, 1, "/records/demo-roast-design-1.md"), report(Converged, 2, "/records/demo-roast-design-2.md")},
			[]string{"1:", "2:/records/demo-roast-design-1.md"}},
		{"reportless degraded after a report", []wftest.Step{report(NotConverged, 1, "/records/demo-roast-design-1.md"), report(Degraded, 2, ""), report(Converged, 2, "/records/demo-roast-design-2.md")},
			[]string{"1:", "2:/records/demo-roast-design-1.md", "2:/records/demo-roast-design-1.md"}},
		// Re-review 5: the mark recorded after roast 1 is trustworthy, so a
		// failed listing at the reportless roast 2 keeps it instead of holding.
		{"failed listing keeps a recorded mark", []wftest.Step{report(NotConverged, 1, "/records/demo-roast-design-1.md"), report(Degraded, 2, ""), report(Converged, 2, "/records/demo-roast-design-2.md")},
			[]string{"1:", "2:/records/demo-roast-design-1.md", "2:/records/demo-roast-design-1.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
			l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
			w := site2World(t, &l, diffOf(strings.Replace(site2Spec, "data text", "old data", 1), site2Spec))
			// The fake roast writes no files: list the reports its results name.
			withDesignReports(w, func() []string { return []string{"demo-roast-design-1.md"} })
			if strings.HasPrefix(tc.name, "failed listing") {
				withDesignReportsResult(w, func() shell.Result { return shell.Result{Exit: 1} })
			}
			var steps []wftest.Step
			for _, r := range tc.roasts {
				steps = append(steps, claimedDraft("last-good", f.ID), r)
			}
			tr := runRedesign(t, w, planOut(t, BeadPlan{}), steps...)
			var got []string
			for _, j := range tr.Journal() {
				if j.Kind != wf.JournalChildSpawned || j.State != "AmendRoast" {
					continue
				}
				var spawn struct {
					Input RoastInput `json:"input"`
				}
				if err := tr.DecodeValue(j.Data, &spawn); err != nil {
					t.Fatal(err)
				}
				prior := spawn.Input.Prior.Path
				if (spawn.Input.Iteration >= 2) != (prior != "") {
					t.Errorf("round %d with prior %q: assemble-args refuses it", spawn.Input.Iteration, prior)
				}
				got = append(got, strconv.Itoa(spawn.Input.Iteration)+":"+prior)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("amend roasts %v, want %v; route %v", got, tc.want, tr.Route())
			}
		})
	}
}

// Re-review, should-fix 4: with caller Round 0 (a code-phase amendment after a
// skipped design roast), a no-op amend routes back without a roast. The next,
// judged, amend roast is still round 1 and takes no prior; numbering by
// route-backs made it round 2 with an empty prior, which assemble-args refuses.
func TestAmendRoastNumbersJudgedRoastsOnly(t *testing.T) {
	redesignHarnessRounds = 0
	defer func() { redesignHarnessRounds = 2 }()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	diffs := 0
	w := site2WorldDiff(t, &l, func() string {
		diffs++
		if diffs == 1 {
			return "" // the first amend changed nothing
		}
		return diffOf(strings.Replace(site2Spec, "data text", "old data", 1), site2Spec)
	})
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), claimedDraft("last-good", f.ID), claimedDraft("last-good", f.ID), roastRound(Converged, 0, "r.md"))
	if routeVisits(tr, "redesign-cycle/Started") < 2 {
		t.Fatalf("no route-back after the no-op amend: %v", tr.Route())
	}
	inputs := spawnedAmendRoastInputs(t, tr)
	if len(inputs) != 1 {
		t.Fatalf("amend roasts spawned %d; route %v", len(inputs), tr.Route())
	}
	if !strings.Contains(inputs[0], `"round":1`) || !strings.Contains(inputs[0], `"prior":{"Hash":"","Path":""}`) {
		t.Errorf("the first judged amend roast is not round 1 without a prior: %s", inputs[0])
	}
}

// Re-review 3, blocking: a run recorded before AmendRoastSettled existed is
// adopted with an amend roast in flight. The journal (testdata/replay/
// amend-roast-midflight-f501735b.json, recorded on f501735b) has caller round
// 0, amend roast 1 with report 1, a route-back, and roast 2 spawned with
// prior report 1. After adoption Settled's first visit has no history, so the
// mark must come from the settling child itself: with report 2 the next roast
// is round 3 with prior report 2; reportless, round 2 again with prior report
// 1, never its own report and never round 2 without a prior.
//
// Re-review 4: the gap journal (amend-roast-gap-4b2016fa.json, recorded on
// 4b2016fa, which numbered amend roasts by route-backs) has caller round 1, a
// no-op first amend that wrote no round-2 report, a route-back and roast 3 in
// flight with prior report 1. Reportless, the mark is the highest report that
// exists below round 3, report 1, never an invented report 2.
func TestAmendRoastSettledAfterMidRoastAdoption(t *testing.T) {
	for _, tc := range []struct {
		name               string
		fixture            string
		rounds             int
		result             RoastResult
		wantRound, wantPri string
		reports            []string
		listing            string // "", "failed" (exit 1) or "unavailable"
	}{
		// Re-review 5: right after adoption no mark is trustworthy, so a
		// failed or unavailable listing holds for a person instead of
		// reissuing round 1 over report 1.
		{"failed listing stops forward", "amend-roast-midflight-f501735b.json", 0, RoastResult{Verdict: Degraded, Findings: wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-2-findings.json"}}, "", "", nil, "failed"},
		{"unavailable listing stops forward", "amend-roast-midflight-f501735b.json", 0, RoastResult{Verdict: Degraded, Findings: wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-2-findings.json"}}, "", "", nil, "unavailable"},
		{"gap: reportless roast 3 after a no-op amend", "amend-roast-gap-4b2016fa.json", 1,
			RoastResult{Verdict: Degraded, Findings: wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-3-findings.json"}}, `"round":2`, "demo-roast-design-1.md", []string{"demo-roast-design-1.md"}, ""},
		{"in-flight roast emits report 2", "amend-roast-midflight-f501735b.json", 0, RoastResult{Verdict: NotConverged, Report: wf.Ref[RoastReport]{Path: "/records/demo-roast-design-2.md"}}, `"round":3`, "demo-roast-design-2.md", []string{"demo-roast-design-1.md", "demo-roast-design-2.md"}, ""},
		// The real roast binds its findings ref to the round's path on every
		// exit, a reportless degraded one included.
		{"in-flight roast degrades without a report", "amend-roast-midflight-f501735b.json", 0, RoastResult{Verdict: Degraded, Findings: wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-2-findings.json"}}, `"round":2`, "demo-roast-design-1.md", []string{"demo-roast-design-1.md"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/replay/" + tc.fixture)
			if err != nil {
				t.Fatal(err)
			}
			var old struct {
				Finding string
				Ledger  string
				Records []wf.JournalRecord
			}
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			redesignHarnessRounds = tc.rounds
			defer func() { redesignHarnessRounds = 2 }()
			l, err := Parse(old.Ledger)
			if err != nil {
				t.Fatal(err)
			}
			root := skillsRootFor(t)
			w := site2World(t, &l, diffOf(strings.Replace(site2Spec, "data text", "old data", 1), site2Spec))
			wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.md").In("/wt")), planOut(t, BeadPlan{}))
			switch tc.listing {
			case "failed":
				withDesignReportsResult(w, func() shell.Result {
					return shell.Result{Exit: 1, Stderr: "design-reports: the records directory is missing or unlistable"}
				})
			case "unavailable":
				wftest.Unavailable(w, designReportsObservation())
			default:
				withDesignReports(w, func() []string { return tc.reports })
			}
			j := wf.MemJournal()
			run := old.Records[0].Run
			unlock, err := j.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range old.Records {
				if err := j.Append(r); err != nil {
					t.Fatal(err)
				}
			}
			unlock()
			reg := wf.NewAdapters()
			if err := reg.Register(w); err != nil {
				t.Fatal(err)
			}
			d := redesignHarness()
			e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: root, Defs: []*wf.Def{d}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
			roasts := 0
			held := false
			for step := 0; step < 30 && roasts < 2 && !held; step++ {
				ins, err := e.Next(run, "")
				if err != nil {
					t.Fatalf("next: %v", err)
				}
				if len(ins) == 0 {
					t.Fatalf("nothing to do; status %+v", ins)
				}
				for _, in := range ins {
					var out any
					switch {
					case strings.HasSuffix(in.State, "fakeRoastRound"):
						roasts++
						if roasts == 2 {
							continue // the roast after the route-back: inspect its input
						}
						out = tc.result
					case in.Kind == wf.InstructionEnded && strings.HasSuffix(in.State, "RedesignUnfiled"):
						// No mark to fall back on: the cycle stops forward on
						// the unreadable records directory, never guessing a round.
						held = true
						continue
					case strings.HasSuffix(in.State, "Started"):
						out = AmendDraft{Status: AmendWritten, LastGood: "last-good", Claimed: []string{old.Finding}, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}}
					default:
						t.Fatalf("unexpected instruction %s %s", in.Kind, in.State)
					}
					b, _ := json.Marshal(out)
					if _, err := e.Submit(run, wf.Submission{Token: in.Token, Child: in.Child, Output: b}); err != nil {
						t.Fatalf("submit %s: %v", in.State, err)
					}
				}
			}
			unlock, err = j.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			recs, err := j.Records(run)
			unlock()
			if err != nil {
				t.Fatal(err)
			}
			adopted := false
			var spawns []string
			for _, r := range recs {
				if r.Kind == wf.JournalMigrated {
					adopted = true
				}
				if r.Kind == wf.JournalChildSpawned && r.State == "AmendRoast" {
					spawns = append(spawns, string(r.Data))
				}
			}
			before := 0
			for _, r := range old.Records {
				if r.Kind == wf.JournalChildSpawned && r.State == "AmendRoast" {
					before++
				}
			}
			if tc.listing != "" {
				if !adopted || !held || len(spawns) != before {
					t.Fatalf("adopted %v held %v, amend roasts spawned %d (recorded %d): a failed listing with no trustworthy mark must stop forward as unfiled, never guess a round", adopted, held, len(spawns), before)
				}
				return
			}
			if !adopted || len(spawns) != before+1 {
				t.Fatalf("adopted %v, amend roasts spawned %d, want the recorded %d plus one", adopted, len(spawns), before)
			}
			last := spawns[len(spawns)-1]
			if !strings.Contains(last, tc.wantRound) || !strings.Contains(last, tc.wantPri) || strings.Contains(last, "demo-roast-design-2.md") != strings.Contains(tc.wantPri, "design-2") {
				t.Errorf("roast after the adopted one: want %s with prior %s; got %s", tc.wantRound, tc.wantPri, last[:min(len(last), 600)])
			}
		})
	}
}

// The mark comes from the settling roast's own result alone.
func TestAmendRoastSettledMark(t *testing.T) {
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
