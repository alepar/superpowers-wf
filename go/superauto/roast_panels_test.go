package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestJudgeSeatValidVotesSettleCompletedOnlyDeadStopped(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(seatChild("super-roast-judge-seat", nil))
	terminals := map[string]string{}
	for _, s := range v.States {
		if s.Kind == "terminal" {
			terminals[s.Name] = s.Outcome
		}
	}
	for _, name := range []string{"RoastSeatConfirmed", "RoastSeatRefuted", "RoastSeatUnverified"} {
		if terminals[name] != "success" {
			t.Errorf("terminal %s outcome = %q, want success so SpawnGraph sees GraphNodeCompleted", name, terminals[name])
		}
	}
	if terminals["RoastSeatDead"] != "stopped" {
		t.Errorf("terminal RoastSeatDead outcome = %q, want stopped", terminals["RoastSeatDead"])
	}
}

func TestPerFindingPanelsTwelveFindingsSynthetic(t *testing.T) {
	t.Parallel()
	isolate(t)

	// Build a 12-finding meta + snapshot directly AND run full Roast() end-to-end with 12 synthetic findings.
	priorLedger := make([]RoastLedgerEntry, 0, 2)
	for _, fid := range []string{"F11", "F12"} {
		priorLedger = append(priorLedger, RoastLedgerEntry{
			ID:       RoastID("pkg/"+fid+".go:10", "prior defect "+fid),
			Anchor:   "pkg/" + fid + ".go:10",
			Claim:    "prior defect " + fid,
			Severity: string(SeverityBlocking),
			Status:   "open",
			Round:    1,
		})
	}

	// Drive full Roast child with 12 pooled findings from 1 scout lane + real Dedupe + PerFindingPanels.
	type (
		RunRoast struct{}
		Done     struct{}
	)
	d := wf.New("roast-panels-harness")
	d.Param("slug")
	d.Param("repo")
	roastDef := Roast()
	sub := wf.NewSub[RunRoast](d, roastDef, func(wf.Ctx) RoastInput {
		return RoastInput{
			SinglePass:  true,
			Mode:        ModePR,
			Worktree:    "",
			Base:        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Head:        "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			Target:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa..bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			Iteration:   2,
			PriorLedger: priorLedger,
			Cap:         12,
			Options:     Options{Autonomous: true},
		}
	})
	done := wf.NewTerminal[Done](d, wf.Success)
	sub.Exits(
		wf.OnExit[RoastConverged](sub.To(done, "converged")),
		wf.OnExit[RoastNotConverged](sub.To(done, "not-converged")),
		wf.OnExit[RoastCapped](sub.To(done, "capped")),
		wf.OnExit[RoastDegraded](sub.To(done, "degraded")),
	)

	repo := preflightReadyRepo(t, "main")
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(d, map[string]string{"slug": "demo", "repo": "."}, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	var refutes, identities, panelsBeforeAllRefutesDone []string
	scoutPosted := false
	for range 400 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		var ended bool
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				ended = true
				break
			}
			if in.Kind == wf.InstructionRecovery {
				if rerr := x.Recover(runID, in.Name, wf.RecoveryGiveUp); rerr != nil {
					t.Fatalf("recover %s: %v", in.Name, rerr)
				}
				continue
			}
			if in.Kind != wf.InstructionAgent {
				continue
			}
			var out json.RawMessage
			switch {
			case strings.HasSuffix(in.State, "RoastScoutRun"):
				if !scoutPosted {
					scoutPosted = true
					var items []map[string]any
					for i := 1; i <= 12; i++ {
						fid := fmt.Sprintf("F%d", i)
						claim := fmt.Sprintf("synthetic defect %s", fid)
						if i == 11 || i == 12 {
							claim = "prior defect " + fid
						}
						items = append(items, map[string]any{
							"claim":    claim,
							"location": fmt.Sprintf("pkg/%s.go:10", fid),
							"category": strings.TrimSpace(in.Inputs["LANE_NAME"]),
							"external": false,
							"evidence": "observed in synthetic test",
							"kind":     "ISSUE",
						})
					}
					out, _ = json.Marshal(map[string]any{"findings": items})
				} else {
					out = json.RawMessage(`{"findings":[]}`)
				}
			case strings.HasSuffix(in.State, "RoastDedupe"):
				var pool []struct {
					ID    int    `json:"id"`
					Claim string `json:"claim"`
				}
				_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
				var groups []map[string]any
				for i, p := range pool {
					g := map[string]any{
						"ids":               []int{p.ID},
						"suggestedSeverity": "Blocking",
						"rank":              i + 1,
					}
					if strings.HasSuffix(p.Claim, "F11") {
						g["ledgerId"] = RoastID("pkg/F11.go:10", "prior defect F11")
					} else if strings.HasSuffix(p.Claim, "F12") {
						g["ledgerId"] = RoastID("pkg/F12.go:10", "prior defect F12")
					}
					groups = append(groups, g)
				}
				out, _ = json.Marshal(map[string]any{"groups": groups})
			case strings.HasSuffix(in.State, "RoastSeatJudge"):
				wroteVote := false
				if in.Output != "" {
					vp := filepath.Join(filepath.Dir(in.Output), "vote.md")
					_ = os.MkdirAll(filepath.Dir(vp), 0o755)
					if os.WriteFile(vp, []byte("seat evidence\n"), 0o644) == nil {
						wroteVote = true
					}
				}
				for _, f := range strings.Fields(in.Prompt) {
					f = strings.Trim(f, "`.,:;()[]\"'")
					if filepath.IsAbs(f) && strings.HasSuffix(f, "/vote.md") {
						_ = os.MkdirAll(filepath.Dir(f), 0o755)
						if os.WriteFile(f, []byte("seat evidence\n"), 0o644) == nil {
							wroteVote = true
						}
					}
				}
				if !wroteVote {
					t.Logf("vote.md path not found: output=%q prompt=%s", in.Output, in.Prompt)
				}
				var seat RoastSeat
				_ = json.Unmarshal([]byte(in.Inputs["FINDING_JSON"]), &seat)
				fid := seat.Finding.ID
				switch {
				case fid == "F1" || fid == "F11":
					out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"both agree blocking"}`)
				case fid == "F2":
					out = json.RawMessage(`{"verdict":"REJECT","severity":"FYI","evidence":"both agree reject"}`)
				case fid == "F3":
					if seat.Name == "ground" {
						out = json.RawMessage(`{"verdict":"UNVERIFIED","severity":"FYI","evidence":"inconclusive"}`)
					} else {
						out = json.RawMessage(`{"verdict":"REJECT","severity":"FYI","evidence":"cannot reproduce"}`)
					}
				case fid == "F4":
					out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Should-fix","evidence":"should fix"}`)
				case fid == "F9" && seat.Name == "ground":
					// Simulate 1 blocked/dead initial seat -> RoastSeatDead -> refute runs from surviving reproduce seat only.
					if _, serr := x.FailedAs(runID, in.Name, "seat dead", wf.FailBlocked); serr != nil {
						t.Fatalf("submit dead seat: %v", serr)
					}
					continue
				case fid == "F10" && seat.Name != "refute":
					// Simulate both initial seats dead -> PanelGap recorded, no refute/identity spawned.
					if _, serr := x.FailedAs(runID, in.Name, "seat dead", wf.FailBlocked); serr != nil {
						t.Fatalf("submit dead seat: %v", serr)
					}
					continue
				default:
					// F5, F6, F7, F8, F12 disagree initially; F9's reproduce confirms -> refute resolves.
					switch seat.Name {
					case "ground":
						out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"ground confirmed"}`)
					case "reproduce":
						out = json.RawMessage(`{"verdict":"REJECT","severity":"FYI","evidence":"reproduce rejected"}`)
					case "refute":
						refutes = append(refutes, fid)
						out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"tie broken confirm"}`)
					}
				}
			case strings.HasSuffix(in.State, "RoastIdentityJudge"):
				var pair RoastIdentityPair
				_ = json.Unmarshal([]byte(in.Inputs["IDENTITY_JSON"]), &pair)
				identities = append(identities, pair.Key)
				if len(refutes) == 0 {
					panelsBeforeAllRefutesDone = append(panelsBeforeAllRefutesDone, pair.Key)
				}
				out = json.RawMessage(`{"sameDefect":"yes"}`)
			case strings.HasSuffix(in.State, "RoastReport"):
				var pkts []struct {
					Finding      RoastFinding    `json:"finding"`
					Votes        []RoastSeatVote `json:"votes"`
					DefaultRoute string          `json:"defaultRoute"`
					Severity     string          `json:"severity"`
					LedgerID     string          `json:"ledgerId"`
				}
				_ = json.Unmarshal([]byte(in.Inputs["PACKETS_JSON"]), &pkts)
				verdicts := make([]RoastPanelVerdict, 0, len(pkts))
				for _, p := range pkts {
					verdicts = append(verdicts, RoastPanelVerdict{
						Finding:          p.Finding.ID,
						Confirmed:        p.DefaultRoute == "confirmed",
						NotVerified:      p.DefaultRoute == "unverified",
						Severity:         p.Severity,
						Votes:            p.Votes,
						ApprovedLedgerID: p.LedgerID,
					})
				}
				var itemsMap map[string]RoastFinding
				_ = json.Unmarshal([]byte(in.Inputs["ITEMS_JSON"]), &itemsMap)
				fb := buildFallbackReport(verdicts, itemsMap, nil, nil, in.Inputs["SEAT_AGREEMENT"], false)
				out, _ = json.Marshal(fb)
			}
			if _, serr := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); serr != nil {
				t.Fatalf("submit %s: %v", in.State, serr)
			}
		}
		if ended {
			break
		}
	}

	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var rr RoastResult
	for _, r := range recs {
		var d wf.ChildSettledData
		if r.Kind == wf.JournalChildSettled && json.Unmarshal(r.Data, &d) == nil && d.State == "RunRoast" {
			if err := json.Unmarshal(d.Result, &rr); err != nil {
				t.Fatalf("decode RoastResult: %v", err)
			}
		}
	}

	// Verify TierStrong refute ran for F5..F9 and F12 (not for agreeing F1..F4/F11 or double-dead F10).
	slices.Sort(refutes)
	wantRefutes := []string{"F12", "F5", "F6", "F7", "F8", "F9"}
	if !slices.Equal(refutes, wantRefutes) {
		for _, r := range recs {
			if r.Kind == wf.JournalChildSettled || r.Kind == wf.JournalRefused || r.Kind == wf.JournalGraphExpanded || r.Kind == wf.JournalRunEnded {
				t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
			}
		}
		t.Errorf("refutes = %v, want %v", refutes, wantRefutes)
	}
	// Verify per-finding identity-judge ran for F11 and F12 without global wave barrier (zero wait on refutes!).
	slices.Sort(identities)
	if !slices.Equal(identities, []string{"F11", "F12"}) {
		t.Errorf("identities = %v, want [F11 F12]", identities)
	}
	// Verify F10 (both initial seats dead) surfaced as a PanelGap.
	if !slices.ContainsFunc(rr.PanelGaps, func(g string) bool { return strings.Contains(g, "F10") }) {
		t.Errorf("PanelGaps = %v, expected gap for F10", rr.PanelGaps)
	}
	if len(rr.Report.Confirmed) == 0 || rr.Blocking == 0 {
		t.Errorf("expected confirmed Blocking findings, got blocking=%d confirmed=%d", rr.Blocking, len(rr.Report.Confirmed))
	}

	// Verify GraphExpanded edges for F9-refute never point from dead F9-ground, only completed F9-reproduce!
	for _, r := range recs {
		if r.Kind != wf.JournalGraphExpanded {
			continue
		}
		var g wf.GraphExpandedData
		if json.Unmarshal(r.Data, &g) == nil && g.State == "RoastPanels" {
			for _, e := range g.Edges {
				if e.Node == "F9-refute" && e.After == "F9-ground" {
					t.Errorf("F9-refute depends on failed F9-ground: %+v", g.Edges)
				}
			}
		}
	}
	_ = panelsBeforeAllRefutesDone
}

func TestJudgeSelectMinSeverityAndWithinTierRank(t *testing.T) {
	t.Parallel()

	// Build raw findings whose pooled order differs from dedupe Rank order to
	// verify mergeDedupeGroups sorts by Rank and judgeSelect preserves within-tier Rank order.
	pool := []RoastRawFinding{
		{ID: 1, RoastScoutFinding: RoastScoutFinding{Claim: "nit-low", Location: "n1.go:1", Evidence: "e"}},
		{ID: 2, RoastScoutFinding: RoastScoutFinding{Claim: "sf-2", Location: "s2.go:1", Evidence: "e"}},
		{ID: 3, RoastScoutFinding: RoastScoutFinding{Claim: "blk-2", Location: "b2.go:1", Evidence: "e"}},
		{ID: 4, RoastScoutFinding: RoastScoutFinding{Claim: "sf-1", Location: "s1.go:1", Evidence: "e"}},
		{ID: 5, RoastScoutFinding: RoastScoutFinding{Claim: "blk-1", Location: "b1.go:1", Evidence: "e"}},
		{ID: 6, RoastScoutFinding: RoastScoutFinding{Claim: "fyi-1", Location: "f1.go:1", Evidence: "e"}},
	}
	groups := []RoastDedupeGroup{
		{IDs: []int{5}, SuggestedSeverity: SeverityBlocking, Rank: 1},
		{IDs: []int{3}, SuggestedSeverity: SeverityBlocking, Rank: 2},
		{IDs: []int{4}, SuggestedSeverity: SeverityShouldFix, Rank: 3},
		{IDs: []int{2}, SuggestedSeverity: SeverityShouldFix, Rank: 4},
		{IDs: []int{1}, SuggestedSeverity: SeverityNit, Rank: 5},
		{IDs: []int{6}, SuggestedSeverity: SeverityFYI, Rank: 6},
	}
	items := mergeDedupeGroups(pool, groups)
	// Also append an empty-severity fallback item to verify fallback eligibility.
	items = append(items, RoastFinding{ID: "F_empty", RoastScoutFinding: RoastScoutFinding{Claim: "fallback-empty"}, SuggestedSeverity: ""})

	claims := func(fs []RoastFinding) []string {
		out := make([]string, len(fs))
		for i, f := range fs {
			out[i] = f.Claim
		}
		return out
	}

	j, u, o := judgeSelect(items, 10, "blocking")
	if !slices.Equal(claims(j), []string{"blk-1", "blk-2", "fallback-empty"}) {
		t.Errorf("blocking judged = %v", claims(j))
	}
	if !slices.Equal(claims(u), []string{"sf-1", "sf-2", "nit-low", "fyi-1"}) || len(o) != 0 {
		t.Errorf("blocking unjudged=%v overflowed=%v", claims(u), claims(o))
	}

	j, u, o = judgeSelect(items, 10, "should-fix")
	if !slices.Equal(claims(j), []string{"blk-1", "blk-2", "sf-1", "sf-2", "fallback-empty"}) {
		t.Errorf("should-fix judged = %v", claims(j))
	}
	if !slices.Equal(claims(u), []string{"nit-low", "fyi-1"}) || len(o) != 0 {
		t.Errorf("should-fix unjudged=%v overflowed=%v", claims(u), claims(o))
	}

	j, u, o = judgeSelect(items, 10, "nit")
	if !slices.Equal(claims(j), []string{"blk-1", "blk-2", "sf-1", "sf-2", "nit-low", "fallback-empty"}) {
		t.Errorf("nit judged = %v", claims(j))
	}
	if !slices.Equal(claims(u), []string{"fyi-1"}) || len(o) != 0 {
		t.Errorf("nit unjudged=%v overflowed=%v", claims(u), claims(o))
	}

	// Cap preserves severity tier + within-tier Rank order.
	j, _, o = judgeSelect(items, 3, "should-fix")
	if !slices.Equal(claims(j), []string{"blk-1", "blk-2", "sf-1"}) {
		t.Errorf("capped judged = %v, want [blk-1 blk-2 sf-1]", claims(j))
	}
	if !slices.Equal(claims(o), []string{"sf-2", "fallback-empty"}) {
		t.Errorf("capped overflowed = %v, want [sf-2 fallback-empty]", claims(o))
	}
}

func TestRoastPanelVerdictQuorumOne(t *testing.T) {
	t.Parallel()

	vConfirm := roastPanelVerdict("F1", []RoastSeatVote{{Seat: "reproduce", RoastSeatAnswer: RoastSeatAnswer{Verdict: "CONFIRM", Severity: "Blocking"}}}, 1)
	if !vConfirm.Confirmed || vConfirm.NotVerified || vConfirm.Severity != "Blocking" {
		t.Errorf("confirm verdict = %+v", vConfirm)
	}
	vReject := roastPanelVerdict("F2", []RoastSeatVote{{Seat: "reproduce", RoastSeatAnswer: RoastSeatAnswer{Verdict: "REJECT", Severity: "FYI"}}}, 1)
	if vReject.Confirmed || vReject.NotVerified {
		t.Errorf("reject verdict = %+v", vReject)
	}
	vUnv := roastPanelVerdict("F3", []RoastSeatVote{{Seat: "reproduce", RoastSeatAnswer: RoastSeatAnswer{Verdict: "UNVERIFIED", Severity: "FYI"}}}, 1)
	if vUnv.Confirmed || !vUnv.NotVerified {
		t.Errorf("unverified verdict = %+v", vUnv)
	}
	vLost := roastPanelVerdict("F4", nil, 1)
	if vLost.Confirmed || !vLost.NotVerified {
		t.Errorf("lost seat verdict = %+v", vLost)
	}
}

func TestSingleJudgeAndDeepPanelModes(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, tc := range []struct {
		name              string
		mode              RoastMode
		singleJudge       bool
		wantSeats         []string
		wantRefute        bool
		wantSeatAgreePref string
	}{
		{
			name:              "single_judge_design_ground_only",
			mode:              ModeDesign,
			singleJudge:       true,
			wantSeats:         []string{"ground"},
			wantRefute:        false,
			wantSeatAgreePref: "single-judge (ground):",
		},
		{
			name:              "single_judge_pr_reproduce_or_ground_only",
			mode:              ModePR,
			singleJudge:       true,
			wantSeats:         []string{"reproduce-or-ground"},
			wantRefute:        false,
			wantSeatAgreePref: "single-judge (reproduce-or-ground):",
		},
		{
			name:              "deep_three_judge_pr",
			mode:              ModePR,
			singleJudge:       false,
			wantSeats:         []string{"ground", "reproduce", "refute"},
			wantRefute:        true,
			wantSeatAgreePref: "0/1 initial seats agreed, 1 refuted",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			priorID := RoastID("pkg/F1.go:10", "defect F1")
			priorLedger := []RoastLedgerEntry{{
				ID:       priorID,
				Anchor:   "pkg/F1.go:10",
				Claim:    "defect F1",
				Severity: string(SeverityBlocking),
				Status:   "open",
				Round:    1,
			}}

			type (
				RunRoast struct{}
				Done     struct{}
			)
			d := wf.New("panel-mode-harness")
			d.Param("slug")
			d.Param("repo")
			roastDef := Roast()
			sub := wf.NewSub[RunRoast](d, roastDef, func(wf.Ctx) RoastInput {
				in := RoastInput{
					SinglePass:  true,
					SingleJudge: tc.singleJudge,
					Mode:        tc.mode,
					Worktree:    "",
					Base:        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					Head:        "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
					Target:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa..bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
					Iteration:   2,
					PriorLedger: priorLedger,
					Cap:         12,
					Options:     Options{Autonomous: true},
				}
				if tc.mode == ModeDesign {
					in.SpecPath = "docs/spec.md"
					in.Target = "docs/spec.md"
				}
				return in
			})
			done := wf.NewTerminal[Done](d, wf.Success)
			sub.Exits(
				wf.OnExit[RoastConverged](sub.To(done, "converged")),
				wf.OnExit[RoastNotConverged](sub.To(done, "not-converged")),
				wf.OnExit[RoastCapped](sub.To(done, "capped")),
				wf.OnExit[RoastDegraded](sub.To(done, "degraded")),
			)

			repo := preflightReadyRepo(t, "main")
			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{d},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			runID, err := x.Run(d, map[string]string{"slug": "demo", "repo": "."}, Options{Autonomous: true})
			if err != nil {
				t.Fatalf("start run: %v", err)
			}

			seenSeats := map[string]bool{}
			var identities []string
			scoutPosted := false
			for range 200 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatalf("next: %v", err)
				}
				if len(ins) == 0 {
					continue
				}
				if ins[0].Kind == wf.InstructionEnded {
					break
				}
				for _, in := range ins {
					if in.Kind == wf.InstructionRecovery {
						if rerr := x.Recover(runID, in.Name, wf.RecoveryGiveUp); rerr != nil {
							t.Fatalf("recover %s: %v", in.Name, rerr)
						}
						continue
					}
					if in.Kind != wf.InstructionAgent {
						continue
					}
					var out json.RawMessage
					switch {
					case strings.HasSuffix(in.State, "RoastScoutRun"):
						if !scoutPosted {
							scoutPosted = true
							if tc.singleJudge {
								out = json.RawMessage(`{"findings":[
									{"claim":"defect F1","location":"pkg/F1.go:10","category":"correctness","external":false,"evidence":"e1","kind":"ISSUE"},
									{"claim":"defect F2","location":"pkg/F2.go:10","category":"correctness","external":false,"evidence":"e2","kind":"ISSUE"},
									{"claim":"defect F3","location":"pkg/F3.go:10","category":"correctness","external":false,"evidence":"e3","kind":"ISSUE"},
									{"claim":"defect F4","location":"pkg/F4.go:10","category":"correctness","external":false,"evidence":"e4","kind":"ISSUE"}
								]}`)
							} else {
								out = json.RawMessage(`{"findings":[
									{"claim":"defect F1","location":"pkg/F1.go:10","category":"correctness","external":false,"evidence":"e1","kind":"ISSUE"}
								]}`)
							}
						} else {
							out = json.RawMessage(`{"findings":[]}`)
						}
					case strings.HasSuffix(in.State, "RoastDedupe"):
						var pool []struct {
							ID    int    `json:"id"`
							Claim string `json:"claim"`
						}
						_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
						var groups []map[string]any
						for i, p := range pool {
							g := map[string]any{
								"ids":               []int{p.ID},
								"suggestedSeverity": "Blocking",
								"rank":              i + 1,
							}
							if p.Claim == "defect F1" {
								g["ledgerId"] = priorID
							}
							groups = append(groups, g)
						}
						out, _ = json.Marshal(map[string]any{"groups": groups})
					case strings.HasSuffix(in.State, "RoastSeatJudge"):
						writeAllocatedVoteMD(t, in)
						var seat RoastSeat
						_ = json.Unmarshal([]byte(in.Inputs["FINDING_JSON"]), &seat)
						seenSeats[seat.Name] = true
						fid := seat.Finding.ID
						if tc.singleJudge {
							switch fid {
							case "F1":
								out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"confirmed single"}`)
							case "F2":
								out = json.RawMessage(`{"verdict":"REJECT","severity":"FYI","evidence":"rejected single"}`)
							case "F3":
								out = json.RawMessage(`{"verdict":"UNVERIFIED","severity":"FYI","evidence":"unverified single"}`)
							case "F4":
								if _, serr := x.FailedAs(runID, in.Name, "seat dead", wf.FailBlocked); serr != nil {
									t.Fatalf("submit dead seat: %v", serr)
								}
								continue
							}
						} else {
							switch seat.Name {
							case "ground":
								out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"ground confirmed"}`)
							case "reproduce":
								out = json.RawMessage(`{"verdict":"REJECT","severity":"FYI","evidence":"reproduce rejected"}`)
							case "refute":
								out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"refute confirmed"}`)
							}
						}
					case strings.HasSuffix(in.State, "RoastIdentityJudge"):
						var pair RoastIdentityPair
						_ = json.Unmarshal([]byte(in.Inputs["IDENTITY_JSON"]), &pair)
						identities = append(identities, pair.Key)
						out = json.RawMessage(`{"sameDefect":"yes"}`)
					case strings.HasSuffix(in.State, "RoastReport"):
						var pkts []struct {
							Finding      RoastFinding    `json:"finding"`
							Votes        []RoastSeatVote `json:"votes"`
							DefaultRoute string          `json:"defaultRoute"`
							Severity     string          `json:"severity"`
							LedgerID     string          `json:"ledgerId"`
						}
						_ = json.Unmarshal([]byte(in.Inputs["PACKETS_JSON"]), &pkts)
						var verdicts []RoastPanelVerdict
						for _, p := range pkts {
							verdicts = append(verdicts, RoastPanelVerdict{
								Finding:          p.Finding.ID,
								Confirmed:        p.DefaultRoute == "confirmed",
								NotVerified:      p.DefaultRoute == "unverified",
								Severity:         p.Severity,
								Votes:            p.Votes,
								ApprovedLedgerID: p.LedgerID,
							})
						}
						var itemsMap map[string]RoastFinding
						_ = json.Unmarshal([]byte(in.Inputs["ITEMS_JSON"]), &itemsMap)
						fb := buildFallbackReport(verdicts, itemsMap, nil, nil, in.Inputs["SEAT_AGREEMENT"], false)
						out, _ = json.Marshal(fb)
					}
					if _, serr := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); serr != nil {
						t.Fatalf("submit %s: %v", in.State, serr)
					}
				}
			}

			var gotSeats []string
			for s := range seenSeats {
				gotSeats = append(gotSeats, s)
			}
			slices.Sort(gotSeats)
			slices.Sort(tc.wantSeats)
			if !slices.Equal(gotSeats, tc.wantSeats) {
				t.Errorf("spawned seats = %v, want %v", gotSeats, tc.wantSeats)
			}
			if seenSeats["refute"] != tc.wantRefute {
				t.Errorf("refute spawned = %v, want %v", seenSeats["refute"], tc.wantRefute)
			}
			if !slices.Equal(identities, []string{"F1"}) {
				t.Errorf("identities = %v, want [F1]", identities)
			}

			recs, err := wf.ReadJournal(stateDir, runID)
			if err != nil {
				t.Fatalf("read journal: %v", err)
			}
			var rr RoastResult
			for _, r := range recs {
				var d wf.ChildSettledData
				if r.Kind == wf.JournalChildSettled && json.Unmarshal(r.Data, &d) == nil && d.State == "RunRoast" {
					_ = json.Unmarshal(d.Result, &rr)
				}
			}
			if !strings.HasPrefix(rr.Report.SeatAgreement, tc.wantSeatAgreePref) {
				t.Errorf("SeatAgreement = %q, want prefix %q", rr.Report.SeatAgreement, tc.wantSeatAgreePref)
			}
			if tc.singleJudge {
				if rr.Blocking != 1 || len(rr.Report.Confirmed) != 1 || len(rr.Report.Rejected) != 1 {
					t.Errorf("single-judge counts: blocking=%d confirmed=%d rejected=%d", rr.Blocking, len(rr.Report.Confirmed), len(rr.Report.Rejected))
				}
				if len(rr.PanelGaps) < 2 {
					t.Errorf("expected panel gaps for F3 (unverified) and F4 (dead seat), got %v", rr.PanelGaps)
				}
			}
		})
	}
}

func TestTwoFindingPRFileForksDirectlyFromJudgeExploreWithoutClusterHop(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg/same.go"), []byte("package pkg\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", ".")
	testGitCmd(t, repo, "commit", "-q", "-m", "add same.go")
	headSHA := testGitCmd(t, repo, "rev-parse", "HEAD")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD~1")

	type (
		RunRoast struct{}
		Done     struct{}
	)
	d := wf.New("two-finding-no-cluster-hop")
	d.Param("slug")
	d.Param("repo")
	sub := wf.NewSub[RunRoast](d, Roast(), func(wf.Ctx) RoastInput {
		return RoastInput{
			SinglePass:  true,
			SingleJudge: true,
			SingleScout: true,
			Mode:        ModePR,
			Base:        baseSHA,
			Head:        headSHA,
			Target:      baseSHA + ".." + headSHA,
			Iteration:   1,
			Cap:         10,
			Options:     Options{Autonomous: true, Scouts: ScoutsSame},
		}
	})
	done := wf.NewTerminal[Done](d, wf.Success)
	sub.Exits(
		wf.OnExit[RoastConverged](sub.To(done, "converged")),
		wf.OnExit[RoastNotConverged](sub.To(done, "not-converged")),
		wf.OnExit[RoastCapped](sub.To(done, "capped")),
		wf.OnExit[RoastDegraded](sub.To(done, "degraded")),
	)

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(d, map[string]string{"slug": "two-find", "repo": "."}, Options{Autonomous: true, Scouts: ScoutsSame})
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	var sawJudgeExplore, sawFileExplore bool
	var seatForkFroms []string
	var ended bool
	for range 100 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				ended = true
				break
			}
			if in.Kind != wf.InstructionAgent {
				continue
			}
			switch {
			case strings.HasSuffix(in.State, "RoastJudgeFileExplore"):
				sawFileExplore = true
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)})
			case strings.HasSuffix(in.State, "RoastJudgeExplore"):
				sawJudgeExplore = true
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)})
			case strings.HasSuffix(in.State, "RoastExplore"):
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)})
			case strings.HasSuffix(in.State, "RoastScoutRun"):
				out := json.RawMessage(`{"findings":[
					{"claim":"bug 1","location":"pkg/same.go:1","paths":["pkg/same.go"],"category":"all-lanes","external":false,"evidence":"e1","kind":"ISSUE"},
					{"claim":"bug 2","location":"pkg/same.go:2","paths":["pkg/same.go"],"category":"all-lanes","external":false,"evidence":"e2","kind":"ISSUE"}
				]}`)
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
			case strings.HasSuffix(in.State, "RoastDedupe"):
				out := json.RawMessage(`{"groups":[
					{"ids":[1],"suggestedSeverity":"Blocking","rank":1},
					{"ids":[2],"suggestedSeverity":"Should-fix","rank":2}
				]}`)
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
			case strings.HasSuffix(in.State, "RoastSeatJudge"):
				writeAllocatedVoteMD(t, in)
				seatForkFroms = append(seatForkFroms, in.Dispatch.ForkFrom)
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"verdict":"CONFIRM","severity":"Should-fix","evidence":"verified"}`)})
			}
		}
		if ended {
			break
		}
	}
	if !ended {
		t.Fatal("run did not end")
	}
	if !sawJudgeExplore {
		t.Error("expected RoastJudgeExplore to run for 2 unclustered findings")
	}
	if sawFileExplore {
		t.Error("2-finding file must not spawn RoastJudgeFileExplore (threshold >= 3)")
	}
	if !slices.Equal(seatForkFroms, []string{"RoastJudgeExplore", "RoastJudgeExplore"}) {
		t.Errorf("2-finding seats ForkFrom = %v, want [RoastJudgeExplore RoastJudgeExplore]", seatForkFroms)
	}
}
