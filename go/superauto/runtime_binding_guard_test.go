package superauto

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestRuntimeEffectBindings(t *testing.T) {
	t.Parallel()
	t.Run("sweep tracker fields", func(t *testing.T) {
		w := designWorld(bd.Issue{ID: "l1"}, bd.Issue{ID: "l2"})
		runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, designThroughCoverage()...)

		effect := oneBindingEffect(t, w, "bd/sp:")
		raw, err := json.Marshal(effect.Args["issue"])
		if err != nil {
			t.Fatal(err)
		}
		var issue bd.Issue
		if err := json.Unmarshal(raw, &issue); err != nil {
			t.Fatal(err)
		}
		const title = "Integration sweep: demo"
		if want := "bd/sp:e1/" + title; effect.KeyID() != want {
			t.Errorf("sweep key %q, want %q", effect.KeyID(), want)
		}
		if issue.Title != title || issue.Parent != "e1" || issue.RootLabel != "sp:e1" || !slices.Equal(issue.Labels, []string{"sp:e1", kindLabel(kindSweep)}) {
			t.Errorf("applied sweep issue %#v has incorrect title, epic, or labels", issue)
		}
	})

	t.Run("redesign cycle and graph gate", func(t *testing.T) {
		w, plan := r2SolWorld(t)
		steps := append([]wftest.Step{amendDraft(AmendWritten, amendLastGood)},
			exhaust(2, wftest.SubmitAt("RedesignGateRepair", gateRepairOut{Summary: "the Clock owner is outside this change"}))...)
		steps = append(steps, roastRound(Converged, 0, "r.md"))
		runRedesign(t, w, planOut(t, plan), steps...)

		work := oneBindingEffect(t, w, "ledger-work/")
		if want := "ledger-work/amend-design-1/0"; work.KeyID() != want {
			t.Errorf("amend work key %q, want %q", work.KeyID(), want)
		}

		gap := oneBindingEffect(t, w, "gate-ledger/")
		if got := gap.Args["dir"]; got != "/wt" {
			t.Errorf("graph gate ledger working directory = %q, want /wt", got)
		}
		if want := "gate-ledger/amend-design-1/RedesignGateSpent/1"; gap.KeyID() != want {
			t.Errorf("gate key %q, want %q", gap.KeyID(), want)
		}
		argv := argvOf(gap)
		want := []string{"promo-ledger", "/records/" + promoLedgerPath, "## Graph gate at RedesignGateSpent (amend-design-1, 1): " + gateGap}
		// The shell script and encoded finding are data. Compare the authored arguments.
		if len(argv) != 7 || !slices.Equal(argv[3:6], want) {
			t.Errorf("gate ledger arguments do not contain the expected command, path, and heading %q", want)
		}
	})

	t.Run("scope repair preserves literal size data", func(t *testing.T) {
		w := missingSizeWorld(t)
		size := TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{"{workdir}"}, OpenQuestions: []string{}}
		repair := scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "t1", Size: size}}}
		runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:3], wftest.SubmitAt("ScopeSizeRepair", repair))...)

		effect := oneBindingEffect(t, w, "scope-size/")
		raw, err := json.Marshal(size)
		if err != nil {
			t.Fatal(err)
		}
		if want := "scope-size/t1/" + string(raw); effect.KeyID() != want {
			t.Errorf("scope repair key %q, want %q", effect.KeyID(), want)
		}
		argv := argvOf(effect)
		want := []string{"scope-size", "t1", "e1"}
		if len(argv) != 6 || !slices.Equal(argv[3:], want) || effect.Args["dir"] != "/wt" {
			t.Errorf("scope repair should pass %q in /wt, got dir %q", want, effect.Args["dir"])
		}
		if got := effect.Args["stdin"]; got != string(raw) {
			t.Errorf("scope repair payload %q, want literal size %s", got, raw)
		}
	})
}

func oneBindingEffect(t *testing.T, w *wftest.World, prefix string) wf.ExternalEffect {
	t.Helper()
	effects := appliedKeys(w, prefix)
	if len(effects) != 1 {
		t.Fatalf("applied %d effects with key prefix %q, want 1", len(effects), prefix)
	}
	return effects[0]
}
