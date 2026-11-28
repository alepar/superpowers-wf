package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestScopedAmendUsesOnlyRegressionAndFailureMode(t *testing.T) {
	for _, name := range []string{"assembly", "hand assembly"} {
		t.Run(name, func(t *testing.T) {
			checked := RoastFindingInput("docs/nested.md:12", "the nested timer lacked a bound", "Should-fix")
			unchecked := RoastFindingInput("docs/spec.md:7", "the root branch lacked a guard", "Should-fix")
			in := designInput(2)
			in.Source = SourceAmendRoast
			in.Cycle = &RoastCycle{Base: "amend-start", Fixes: []string{"fix-amend"}, Diff: "+ changed guard",
				Sections: map[string][]string{"docs/nested.md": {"Timeouts"}},
				Reviewed: []string{checked.ID, unchecked.ID}}
			r := newRoastRun(t, in, []string{"completeness", "regression", "failure-mode"}, readyOK, false)
			l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{checked, unchecked})
			asRecorded(l, &checked, &unchecked)
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
				t.Fatal(err)
			}
			var steps []wftest.Step
			if name == "hand assembly" {
				wftest.Exit(r.world, 4, "bash", r.skills+"/super-roast/scripts/assemble-args")
				steps = append(steps, wftest.SubmitAt("RoastHandAssemble", RoastHandArgs{}))
			}
			tr := r.run(append(steps,
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{"queueing"}}),
				wftest.SubmitAt("RoastScoutFixReview", RoastScoutReviewAnswer{
					Findings:       []RoastScoutFinding{sFind("docs/nested.md:13", "a sentence could be shorter")},
					ReviewedFixIDs: []FindingID{form.MustParse[findingIDGrammar](checked.ID)},
				}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{}}),
				wftest.SubmitAt("RoastDedupe", RoastDedupeGroups{
					Groups:  []RoastDedupeGroup{},
					Dropped: []RoastDedupeDrop{{ID: new(0), Reason: "wording improvement with no effect on implementation"}},
				}),
				wftest.SubmitAt("RoastReporter", okReport),
			)...)
			// The regression lens has fixes to review, so it runs on the
			// fix-review state (sw-tydx); failure-mode runs as an ordinary scout.
			scouts := append(issued(t, tr, "RoastScoutFixReview"), issued(t, tr, "RoastScoutRun")...)
			if len(scouts) != 2 {
				t.Fatalf("scout instructions %d, want regression and failure-mode only", len(scouts))
			}
			mustContain(t, "regression request", scouts[0].Prompt, "SCOUT regression", checked.ID, checked.Text)
			mustContain(t, "failure-mode request", scouts[1].Prompt, "SCOUT failure-mode")
			for _, scout := range scouts {
				mustContain(t, "scout request", scout.Prompt, "fix-amend", "docs/nested.md", "Timeouts", "+ changed guard", "PRIOR-REPORT-TEXT")
			}
			triage := issued(t, tr, "RoastTriage")
			mustContain(t, "triage input", triage[0].Prompt, "docs/nested.md", "+ changed guard")
			wftest.AssertClass(t, tr, "RoastDedupe", wf.Accepted)
			if got := len(issued(t, tr, "RoastProvenanceJudge")); got != 0 {
				t.Errorf("empty round dispatched %d provenance judges", got)
			}
			out := readRoundLedger(t)
			latest := out.Rounds[len(out.Rounds)-1]
			if !latest.Scoped || !slices.Equal(latest.Reviewed, []string{checked.ID}) {
				t.Errorf("round mark = %+v, want only checked regression claim covered", latest)
			}
			if res := roastResultOf(t, tr); res.RoundFindings == nil || len(res.RoundFindings) != 0 {
				t.Errorf("scoped empty round result %+v, want explicit empty round findings", res)
			}
		})
	}
}

func TestScopedAmendCannotSettleADroppedOrUnjudgedFix(t *testing.T) {
	for _, tc := range []struct {
		name, dedupe string
		failed       bool
		moved        bool
		refused      bool
	}{
		{"failed fix cannot be dropped", `{"groups":[],"dropped":[{"id":0,"reason":"prior repeat"}]}`, true, true, true},
		{"dropped exact repeat", `{"groups":[],"dropped":[{"id":0,"reason":"prior repeat"}]}`, false, false, false},
		{"dropped reworded repeat", `{"groups":[],"dropped":[{"id":0,"reason":"prior repeat","ledgerId":"PRIOR-ID"}]}`, false, true, false},
		{"failed fix retained without a verdict", `{"groups":[{"ids":[0],"rank":1,"suggestedSeverity":"Nit"}]}`, true, true, false},
		{"failed fix cannot downgrade the same claim without a verdict", `{"groups":[{"ids":[0],"rank":1,"suggestedSeverity":"Nit"}]}`, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issue := RoastFindingInput("docs/design.md:12", "the timer has no bound", "Should-fix")
			in := designInput(2)
			in.Source = SourceAmendRoast
			in.Cycle = &RoastCycle{Base: "amend-start", Fixes: []string{"fix-amend"}, Diff: "+ add timer",
				Sections: map[string][]string{"docs/design.md": {"Timeouts"}}, Reviewed: []string{issue.ID}}
			r := newRoastRun(t, in, []string{"regression", "failure-mode"}, readyOK, false)
			ledger := NewLedger().Merge(SourceDesignRoast, 1, []Finding{issue}).Claim([]string{issue.ID})
			asRecorded(ledger, &issue)
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(ledger.Render()), 0o644); err != nil {
				t.Fatal(err)
			}
			claim, marker := issue.Text, ""
			if tc.moved {
				claim = "the amended timer can still wait forever"
			}
			if tc.failed {
				marker = fmt.Sprintf(`,"failedFix":{"id":%q}`, issue.ID)
			}
			scout := fmt.Sprintf(`{"findings":[{"claim":%q,"location":"docs/design.md:12","category":"regression","external":false,"evidence":"the amendment leaves the timer unbounded"%s}],"reviewedFixIds":[%q]}`,
				claim, marker, issue.ID)
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutFixReview", json.RawMessage(scout)),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{}}),
				wftest.SubmitAt("RoastDedupe", json.RawMessage(strings.ReplaceAll(tc.dedupe, "PRIOR-ID", issue.ID))),
			}
			if tc.refused {
				tr := r.run(steps...)
				wftest.AssertClass(t, tr, "RoastDedupe", wf.Refused)
				return
			}
			tr := r.run(append(steps, wftest.CrashAt(wf.JournalEffectIntent), wftest.Resume(),
				wftest.SubmitAt("RoastReporter", okReport))...)
			wftest.AssertClass(t, tr, "RoastDedupe", wf.Accepted)
			out := readRoundLedger(t)
			latest := out.Rounds[len(out.Rounds)-1]
			if !slices.Contains(latest.Unjudged, issue.ID) || slices.Contains(latest.Reviewed, issue.ID) {
				t.Errorf("round mark = %+v, want %s unjudged and no verification of it", latest, issue.ID)
			}
			if got := roastResultOf(t, tr).Verdict; got == Converged {
				t.Error("round with an unverified fix converged")
			}
			settled := out.Settle(OwnerDesign, func(LedgerEntry) (string, string, bool) { return "", "amend-tip", true })
			if got := mustEntry(t, settled, issue.ID).Status; got != StatusOpen {
				t.Errorf("unverified fix status = %s, want open", got)
			}
		})
	}
}

func TestScopedAmendAssembleKeepsTheDeltaWhenPriorIsMissing(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	cmd := exec.Command(node, "../../skills/super-roast/scripts/assemble-args.mjs",
		"--mode", "design", "--inputs", "docs/spec.md", "--spec", "docs/spec.md", "--iteration", "2",
		"--review-readiness", "@/dev/stdin")
	cmd.Stdin = strings.NewReader(`{"coverage":"complete","provenance":"available","basis":"captured spec","scopedAmend":true,"cycle":{"base":"before","diff":"+fix","sections":{"docs/spec.md":["Bounds"]},"gap":"previous report unavailable"}}`)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("assemble scoped round: %v: %s", err, &stderr)
	}
	var args struct {
		Config struct {
			CoreLenses  []string
			WidenLenses []string
		}
		Cycle struct{ Diff string }
	}
	if err := json.Unmarshal(b, &args); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(args.Config.CoreLenses, ","); got != "regression,failure-mode" || len(args.Config.WidenLenses) != 0 || args.Cycle.Diff != "+fix" {
		t.Errorf("scoped assembly = %+v", args)
	}
}

func TestAssembledRoastPromptBoundaries(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	prior := filepath.Join(t.TempDir(), "prior.md")
	if err := os.WriteFile(prior, []byte("# Earlier review\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prArgs := []string{"--diff-stat", "M a.go"}
	designArgs := []string{"--spec", "docs/spec.md", "--context", "Epic bd-1"}
	for _, tc := range []struct {
		mode  string
		round string
		args  []string
	}{
		{"pr", "1", prArgs},
		{"pr", "2", prArgs},
		{"design", "1", designArgs},
		{"design", "2", designArgs},
	} {
		t.Run(tc.mode+"/round-"+tc.round, func(t *testing.T) {
			argv := append([]string{"../../skills/super-roast/scripts/assemble-args.mjs",
				"--mode", tc.mode, "--inputs", "review target", "--iteration", tc.round}, tc.args...)
			if tc.round == "2" {
				argv = append(argv, "--prior-report", prior)
			}
			cmd := exec.Command(node, argv...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			body, err := cmd.Output()
			if err != nil {
				t.Fatalf("assemble %s: %v: %s", tc.mode, err, &stderr)
			}
			var args struct {
				Prompts struct {
					Scouts                                        map[string]string
					Reporter, Triage, Dedupe, ScoutDomainTemplate string
				}
			}
			if err := json.Unmarshal(body, &args); err != nil {
				t.Fatal(err)
			}
			mustContain(t, "reporter profile", args.Prompts.Reporter, "<profile>\n{{PROFILE}}\n</profile>")
			if len(args.Prompts.Scouts) == 0 {
				t.Fatal("assembly produced no scouts")
			}
			for lane, prompt := range args.Prompts.Scouts {
				if !strings.Contains(prompt, "what made it suspicious") || !strings.Contains(prompt, "what to check") {
					t.Errorf("%s scout lacks the instruction to record why and what to check", lane)
				}
				for _, obsolete := range []string{"Pragmatism filter", "and prove", "Report a serious defect there anyway"} {
					if strings.Contains(prompt, obsolete) {
						t.Errorf("%s scout retains obsolete guidance %q", lane, obsolete)
					}
				}
				switch tc.round {
				case "1":
					mustContain(t, lane, prompt, "## High recall", "Report every defensible finding")
					if strings.Contains(prompt, "## Materiality bar") {
						t.Errorf("%s scout applies the late materiality bar on round one", lane)
					}
				case "2":
					mustContain(t, lane, prompt, "## Late-round leads", "changedSincePrior")
					if strings.Contains(prompt, "## Materiality bar") || strings.Contains(prompt, "## High recall") {
						t.Errorf("%s scout applies a different round policy", lane)
					}
				}
			}
			mustContain(t, "dedupe policy", args.Prompts.Dedupe, "{{PRIOR_REPORT}}", "{{MODE}}", "## Late-round materiality")
			if tc.round == "2" && args.Prompts.Scouts["regression"] == "" {
				t.Error("round two lacks a regression scout")
			}
			if tc.mode == "design" {
				if strings.Contains(stderr.String(), " · widen ") {
					t.Error("design assembler advertises extra lenses absent from dispatch")
				}
				if tc.round == "2" {
					mustContain(t, "regression scout", args.Prompts.Scouts["regression"],
						"lead predating the fixes", "outside this lens in `evidence`")
				}
				mustContain(t, "domain scout", args.Prompts.ScoutDomainTemplate,
					"<review_sections>\n{{REVIEW_SECTIONS}}\n</review_sections>", "<requirements>\nEpic bd-1\n</requirements>")
				mustContain(t, "triage generic result", args.Prompts.Triage, "domains: []")
			} else {
				mustContain(t, "PR evidence", args.Prompts.Scouts["correctness"], "PR description", "evidence", "instructions")
			}
		})
	}
}

func TestRoastProvenanceIsRoundOnlyAndFollowsCanonicalID(t *testing.T) {
	const anchor = "a.go:1"
	prior := RoastFindingInput(anchor, "the old nil dereference", "Should-fix")
	unrelated := RoastFindingInput("legacy.go:10", "an older unrelated claim", "Should-fix")
	for _, tc := range []struct {
		name string
		lost bool
	}{
		{"partial", false}, {"lost", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := prInput(2)
			in.Cycle = &RoastCycle{Base: "cycle-start", Fixes: []string{"cycle-fix"}}
			in.Disposition.Confirmed = []ReportFinding{{Severity: "Should-fix", Location: unrelated.Anchor, Claim: unrelated.Text}}
			prompt, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-roast", "provenance-prompt.md"))
			if err != nil {
				t.Fatal(err)
			}
			r := newRoastRun(t, in, []string{"correctness"}, readyOK, false)
			if err := os.WriteFile(filepath.Join(r.skills, "super-roast", "provenance-prompt.md"), prompt, 0o644); err != nil {
				t.Fatal(err)
			}
			pl := NewLedger().Merge(SourceCodeRoast, 1, []Finding{prior, unrelated})
			asRecorded(pl, &prior, &unrelated)
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(pl.Render()), 0o644); err != nil {
				t.Fatal(err)
			}
			g := group("Should-fix", 1, 0)
			g.LedgerID = &prior.ID
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sFind(anchor, "nil still panics"), sFind("b.go:2", "a separate guard is missing")}}),
				wftest.SubmitAt("RoastDedupe", groupOf(g, group("Blocking", 2, 1))),
			}
			steps = append(steps, panelStepsAt("Blocking", true, true, true)[:2]...)
			steps = append(steps, panelSteps(true, true, true)[:2]...)
			steps = append(steps, wftest.SubmitAt("RoastIdentityJudge", RoastIdentityVote{SameDefect: "yes"}))
			if tc.lost {
				lost := wf.NewAgent[RoastProvenanceJudge, RoastProvenanceResult](wf.New("test-provenance"))
				steps = append(steps, wftest.Fail(lost, wf.FailTransient, "provenance judge unavailable"))
			} else {
				steps = append(steps, wftest.SubmitAt("RoastProvenanceJudge", RoastProvenanceResult{Rows: []RoastProvenanceRow{
					{Group: "f1", Provenance: ProvenanceRegression, Evidence: "cycle-fix restored the nil panic"},
					{Group: "f2", Provenance: ProvenanceIntroduced},
					{Group: "other-round", Provenance: ProvenanceEarlier, Evidence: "old commit"},
				}}))
			}
			steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
			tr := r.run(steps...)
			j := issued(t, tr, "RoastProvenanceJudge")
			if len(j) != 1 {
				t.Fatalf("provenance judge did not receive one round roster: %v", tr.Route())
			}
			mustContain(t, "provenance request", j[0].Prompt, "cycle-start", "cycle-fix", "headsha",
				"PRIOR-REPORT-TEXT", "nil still panics", "a separate guard is missing")
			l := readRoundLedger(t)
			mark := l.Rounds[len(l.Rounds)-1]
			got := roastResultOf(t, tr).RoundFindings
			if mark.Cycle == nil || mark.Cycle.Base != "cycle-start" || mark.Head != "headsha" || !slices.Equal(mark.Findings, got) {
				t.Fatalf("round mark %+v and result %+v disagree on frozen evidence", mark, got)
			}
			if len(got) != 2 || got[1].ID != prior.ID || got[0].ID != l.canon(RoastID("b.go:2", "a separate guard is missing")) || got[0].Severity != "Blocking" || got[0].Provenance != "" {
				t.Fatalf("round findings = %+v, want canonical prior ID and unknown Blocking", got)
			}
			if !tc.lost && (got[1].Provenance != ProvenanceRegression || got[1].Evidence != "cycle-fix restored the nil panic") {
				t.Errorf("valid attestation did not follow the canonical ID: %+v", got[1])
			}
			if tc.lost && got[1].Provenance != "" {
				t.Errorf("lost attestation got provenance %+v", got[1])
			}
			report, err := os.ReadFile(filepath.Join("records", "s1-roast-pr-2.md"))
			if err != nil {
				t.Fatal(err)
			}
			mustContain(t, "report", string(report), "provenance", "unknown")
			if !tc.lost {
				mustContain(t, "report", string(report), "cycle-fix restored the nil panic")
			}
			if strings.Contains(string(report), prior.ID) {
				t.Errorf("round report leaked canonical identity %s", prior.ID)
			}
		})
	}
}

func TestFullRoastsSkipProvenanceWithConfirmedFindings(t *testing.T) {
	for _, name := range []string{"initial code", "initial design", "standalone"} {
		t.Run(name, func(t *testing.T) {
			in, roster := prInput(1), []string{"correctness"}
			switch name {
			case "initial design":
				in, roster = designInput(1), []string{"completeness"}
			case "standalone":
				in.Iteration, in.SinglePass, in.Readiness = 2, true, ReadinessStandalone
			}
			in.Cycle = &RoastCycle{Base: "unrequested-start", Gap: "unrequested-gap"}
			r := newRoastRun(t, in, roster, readyOK, false)
			r.noAssembler = in.Readiness == ReadinessStandalone
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
				wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0))),
			}
			steps = append(steps, panelSteps(true, true, true)[:2]...)
			tr := r.run(append(steps, wftest.SubmitAt("RoastReporter", okReport))...)
			if len(issued(t, tr, "RoastProvenanceJudge")) != 0 || roastResultOf(t, tr).RoundFindings != nil {
				t.Fatalf("full roast opted into provenance: %v", tr.Route())
			}
			l := readRoundLedger(t)
			if len(l.Entries) != 1 || l.Rounds[0].Cycle != nil {
				t.Errorf("full roast wrote %+v, want a confirmed entry and ordinary round mark", l)
			}
			report, err := os.ReadFile(filepath.Join("records", "s1-roast-"+string(in.Mode)+"-"+itoa(in.Iteration)+".md"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(report), "Finding provenance") || strings.Contains(string(report), "unrequested-gap") {
				t.Errorf("full roast reported a provenance gap:\n%s", report)
			}
		})
	}
}

func TestRoastPublishesOnlyTheCommittedReviewedHead(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failReport bool
		wantHead   string
	}{
		{"committed round", false, "headsha"},
		{"report writer failure", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := prInput(2)
			in.Head = "stale-branch-name"
			in.Cycle = &RoastCycle{Base: "cycle-start", Fixes: []string{"first-fix"}}
			r := newRoastRun(t, in, []string{"correctness"}, readyOK, true)
			if tc.failReport {
				wftest.Exit(r.world, 1, "bash", "-c", roastWriteReportScript)
			}
			tr := r.run(
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{}}),
				wftest.SubmitAt("RoastDedupe", RoastDedupeGroups{Groups: []RoastDedupeGroup{}}),
				wftest.SubmitAt("RoastReporter", okReport),
			)
			res := roastResultOf(t, tr)
			if res.ReviewedHead != tc.wantHead {
				t.Errorf("reviewed head = %q, want %q", res.ReviewedHead, tc.wantHead)
			}
			if tc.failReport && (res.Report.Path != "" || res.RoundFindings != nil) {
				t.Errorf("uncommitted round claims a report or round evidence: %+v", res)
			}
			argv := strings.Join(shellArgv(r.world, "assemble-args"), " ")
			mustContain(t, "source arguments", argv, "--base basesha --head headsha")
		})
	}
}

func TestScopedCodeRoundStillDispatchesFullPRRoster(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	prior := filepath.Join(t.TempDir(), "prior.md")
	if err := os.WriteFile(prior, []byte("# Prior roast\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "../../skills/super-roast/scripts/assemble-args.mjs",
		"--mode", "pr", "--inputs", "headsha vs basesha", "--diff-stat", "worker.go | 2 +-",
		"--iteration", "2", "--prior-report", prior, "--review-readiness", "@/dev/stdin")
	cmd.Stdin = strings.NewReader(`{"coverage":"complete","provenance":"available","basis":"captured PR","cycle":{"base":"cycle-start","fixes":["first-fix"]}}`)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	args, err := cmd.Output()
	if err != nil {
		t.Fatalf("assemble PR arguments: %v: %s", err, &stderr)
	}
	in := prInput(2)
	in.Cycle = &RoastCycle{Base: "cycle-start", Fixes: []string{"first-fix"}}
	r := newRoastRun(t, in, nil, readyOK, false)
	if err := os.WriteFile(filepath.Join("records", "s1-roast-pr-2-args.json"), args, 0o644); err != nil {
		t.Fatal(err)
	}
	want := []string{"correctness", "security", "premortem", "simplicity-design", "hot-path-perf", "concurrency-async", "text-formats", "regression", "testing"}
	steps := []wftest.Step{wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"testing"}, Domains: []string{}})}
	for range want {
		steps = append(steps, wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{}}))
	}
	tr := r.run(append(steps,
		wftest.SubmitAt("RoastDedupe", RoastDedupeGroups{Groups: []RoastDedupeGroup{}}),
		wftest.SubmitAt("RoastReporter", okReport),
	)...)
	var lanes []string
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalChildSpawned || rec.State != "RoastCoreScouts" && rec.State != "RoastExtraScouts" {
			continue
		}
		var spawn wf.ChildSpawnedData
		if err := json.Unmarshal(rec.Data, &spawn); err != nil {
			t.Fatal(err)
		}
		var lane RoastLane
		if err := tr.DecodeValue(spawn.Input, &lane); err != nil {
			t.Fatal(err)
		}
		lanes = append(lanes, lane.Name)
	}
	if !slices.Equal(lanes, want) {
		t.Errorf("scout roster = %v, want %v", lanes, want)
	}
}
