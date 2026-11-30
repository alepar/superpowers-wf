package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestFinishContractGatesAndOutsideNonIdempotent(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(Finish().Def())
	var reserved []string
	var pushOutsideNonIdem, prOutsideNonIdem bool
	for _, s := range v.States {
		if s.Kind == "gate" {
			if s.Reservation != "reserved" {
				t.Errorf("gate %s reservation = %q, want reserved", s.Name, s.Reservation)
			}
			reserved = append(reserved, s.Name)
		}
		for _, e := range s.Edges {
			for _, eff := range e.Effects {
				if strings.Contains(eff, "push") && strings.Contains(eff, "outside the run") && strings.Contains(eff, "non-idempotent") {
					pushOutsideNonIdem = true
				}
				if strings.Contains(eff, "finish-pr") && strings.Contains(eff, "outside the run") && strings.Contains(eff, "non-idempotent") {
					prOutsideNonIdem = true
				}
			}
		}
	}
	slices.Sort(reserved)
	if !slices.Equal(reserved, []string{"ConfirmDiscard", "Menu"}) {
		t.Errorf("reserved gates = %v, want [ConfirmDiscard Menu]", reserved)
	}
	if !pushOutsideNonIdem || !prOutsideNonIdem {
		t.Errorf("outside+nonIdempotent flags: push=%v pr=%v, want both true", pushOutsideNonIdem, prOutsideNonIdem)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func runFinishHarness(t *testing.T, ready bool, beadID, coord, handoff string, steps ...wftest.Step) (FinishResult, wf.Outcome, []wf.JournalRecord) {
	t.Helper()
	type (
		FinishState struct{}
		Done        struct{}
	)
	d := wf.New("finish-overhaul-harness")
	d.Param("worktree").Path(wf.WorkspaceRelative)
	d.Param("records").Path(wf.WorkspaceRelative)
	d.Param("slug")
	d.Param("base")
	d.Param(CoordinatorParam)
	d.Param(CoordinatorSourceParam)
	d.Param(HandoffParam)

	facts := baseGreenFacts()
	facts.BeadOrEpicID = beadID
	if !ready {
		facts.SuiteGreen = false
		facts.SuiteError = "exit 1"
	}
	assessment := ComputeAssessment(facts)
	doc := RenderReport(facts, assessment)

	finishDef := Finish()
	sub := wf.NewSub[FinishState](d, finishDef, func(wf.Ctx) FinishInput {
		return FinishInput{
			Assessment:   doc.Assessment,
			ReportPath:   filepath.Join("/records", ReportPath),
			HandoffMsg:   doc.HandoffMsg,
			Branch:       facts.Branch,
			BaseBranch:   facts.BaseBranch,
			BeadOrEpicID: beadID,
			WorktreePath: facts.Worktree,
			Tip:          facts.TipSHA,
			Options:      Options{},
		}
	})
	done := wf.NewTerminal[Done](d, wf.Success)
	done.PartialWhen(func(wf.Ctx) bool { return !doc.Assessment.Ready })
	sub.Exits(
		wf.OnExit[FinishDone](sub.To(done, "done")),
		wf.OnExit[FinishStalled](sub.To(done, "stalled")),
	)

	ws := t.TempDir()
	wtAbs := filepath.Join(ws, facts.Worktree)
	w := finishTestWorld()
	wftest.Set(w, git.RevParse(wtAbs, "refs/heads/"+facts.Branch), facts.TipSHA)
	wftest.Set(w, git.Status(wtAbs), git.StatusResult{Clean: true})
	wftest.Set(w, fsx.Exists(wtAbs), false)
	assets := skillsRootDir(t)
	wftest.Stdout(w, "handed off\n", "bash")
	params := finishTestParams(t)
	params[CoordinatorParam] = coord
	params[HandoffParam] = handoff

	sim := wftest.New(d,
		wftest.WithAssets(assets),
		wftest.WithWorkspace(ws),
		wftest.WithParams(params),
		wftest.WithWorld(w))
	tr := sim.Run(steps...)
	recs := tr.Journal()
	var outcome wf.Outcome
	var res FinishResult
	for _, r := range recs {
		if r.Kind == wf.JournalRunEnded {
			var ed wf.RunEndedData
			if json.Unmarshal(r.Data, &ed) == nil {
				outcome = ed.Outcome
			}
		}
		if r.Kind == wf.JournalChildSettled {
			var cs wf.ChildSettledData
			if json.Unmarshal(r.Data, &cs) == nil && len(cs.Result) > 0 {
				_ = tr.DecodeValue(cs.Result, &res)
			}
		}
	}
	return res, outcome, recs
}

func TestFinishHandoffStdinSHA256AndConditionalBDClose(t *testing.T) {
	t.Parallel()

	t.Run("auto_handoff_sends_exact_immutable_msg_and_never_closes_bead", func(t *testing.T) {
		facts := baseGreenFacts()
		facts.BeadOrEpicID = "bd-42"
		doc := RenderReport(facts, ComputeAssessment(facts))
		wantHash := sha256Hex(doc.HandoffMsg)

		type (
			FinishState struct{}
			Done        struct{}
		)
		d := wf.New("finish-overhaul-auto-harness")
		d.Param("worktree").Path(wf.WorkspaceRelative)
		d.Param("records").Path(wf.WorkspaceRelative)
		d.Param("slug")
		d.Param("base")
		d.Param(CoordinatorParam)
		d.Param(CoordinatorSourceParam)
		d.Param(HandoffParam)

		sub := wf.NewSub[FinishState](d, Finish(), func(wf.Ctx) FinishInput {
			return FinishInput{
				Assessment:   doc.Assessment,
				ReportPath:   filepath.Join("/records", ReportPath),
				HandoffMsg:   doc.HandoffMsg,
				Branch:       facts.Branch,
				BaseBranch:   facts.BaseBranch,
				BeadOrEpicID: "bd-42",
				WorktreePath: facts.Worktree,
				Tip:          facts.TipSHA,
				Options:      Options{},
			}
		})
		done := wf.NewTerminal[Done](d, wf.Success)
		sub.Exits(
			wf.OnExit[FinishDone](sub.To(done, "done")),
			wf.OnExit[FinishStalled](sub.To(done, "stalled")),
		)

		ws := t.TempDir()
		wtAbs := filepath.Join(ws, facts.Worktree)
		assets := skillsRootDir(t)
		w := finishTestWorld()
		wftest.Set(w, git.RevParse(wtAbs, "refs/heads/"+facts.Branch), facts.TipSHA)
		wftest.Set(w, git.Status(wtAbs), git.StatusResult{Clean: true})
		wftest.Set(w, fsx.Exists(wtAbs), false)
		wftest.Stdout(w, "handed off\n", "bash", filepath.Join(assets, "super-auto/scripts/handoff"))
		wftest.Stdout(w, "", "bash", filepath.Join(assets, "super-code/scripts/stop-run-processes"))

		reg := wf.NewAdapters()
		if err := reg.Register(w); err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(t.TempDir(), "state")
		x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
			Defs:      []*wf.Def{d},
			Assets:    assets,
			Harness:   "claude",
			Workspace: ws,
			RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
		})
		params := finishTestParams(t)
		params[CoordinatorParam] = "seat-coord"
		params[HandoffParam] = "echo handed"
		runID, err := x.Run(d, params, Options{})
		if err != nil {
			t.Fatalf("start auto handoff run: %v", err)
		}
		var outcome wf.Outcome
		for range 32 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) > 0 && ins[0].Kind == wf.InstructionEnded {
				outcome = ins[0].Outcome
				break
			}
		}
		recs, err := wf.ReadJournal(stateDir, runID)
		if err != nil {
			t.Fatalf("read journal: %v", err)
		}
		if outcome != wf.Success {
			for _, r := range recs {
				t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
			}
			t.Fatalf("outcome = %s, want Success", outcome)
		}
		var seenHandoffHash string
		var sawBDClose bool
		for _, r := range recs {
			if r.Kind == wf.JournalEffectIntent {
				var ei wf.EffectIntentData
				if json.Unmarshal(r.Data, &ei) == nil {
					if ei.Effect.Adapter == "bd" && ei.Effect.Op == "close" {
						sawBDClose = true
					}
					if s, ok := ei.Effect.Args["stdin"].(string); ok && strings.Contains(string(r.Data), "handoff") {
						seenHandoffHash = sha256Hex(s)
					}
				}
			}
		}
		if seenHandoffHash != wantHash {
			t.Errorf("HandOff stdin SHA-256 = %q, want immutable ReportDocument.HandoffMsg %q", seenHandoffHash, wantHash)
		}
		if sawBDClose {
			t.Error("automatic handoff must NOT emit bd.Close")
		}
	})

	t.Run("human_merge_when_ready_and_bead_id_emits_bd_close", func(t *testing.T) {
		_, outcome, recs := runFinishHarness(t, true, "bd-42", "", "", wftest.AnswerAt("finish/Menu", "merge"))
		if outcome != wf.Success {
			for _, r := range recs {
				t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
			}
			t.Fatalf("outcome = %s, want Success", outcome)
		}
		sawBDClose := false
		for _, r := range recs {
			if r.Kind == wf.JournalEffectIntent {
				var ei wf.EffectIntentData
				if json.Unmarshal(r.Data, &ei) == nil && ei.Effect.Adapter == "bd" && ei.Effect.Op == "close" {
					sawBDClose = true
				}
			}
		}
		if !sawBDClose {
			for _, r := range recs {
				t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
			}
			t.Error("expected optional bd.Close effect when Ready=true && BeadOrEpicID!=empty && humanAccepted")
		}
	})

	t.Run("human_merge_when_partial_skips_bd_close_and_ends_partial", func(t *testing.T) {
		_, outcome, recs := runFinishHarness(t, false, "bd-42", "", "", wftest.AnswerAt("finish/Menu", "merge"))
		if outcome != wf.Partial {
			t.Fatalf("outcome = %s, want Partial", outcome)
		}
		for _, r := range recs {
			if r.Kind == wf.JournalEffectIntent {
				var ei wf.EffectIntentData
				if json.Unmarshal(r.Data, &ei) == nil && ei.Effect.Adapter == "bd" && ei.Effect.Op == "close" {
					t.Error("bd.Close must NOT be emitted when Assessment.Ready == false")
				}
			}
		}
	})
}
