package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The standalone super-design entry (SuperDesign, the definition cmd/super
// starts) never ends a design that proceeded past a gap as a success: its
// Ready terminal is partial when the promotion ledgers hold a `[gap]`, as it
// is when findings are parked. The promotion-ledgers read is answered from
// the entries the run itself applied.
func TestStandaloneDesignWithAGapEndsPartial(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		review  wftest.Step
		outcome wf.Outcome
		gaps    int
	}{
		"blocked promotion review": {failAt("PromoReview", wf.FailBlocked, "the tree dump is gone"), wf.Partial, 1},
		"clean":                    {wftest.SubmitAt("PromoReview", promoOut{Status: promoComplete, Rows: []promoRow{}}), wf.Success, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := designWorld(bd.Issue{ID: "l1"})
			stubRunMD(w)
			wftest.Set(w, bd.Ready(""), []bd.Issue{})
			wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
			// The entries as the run applies them (the read hook runs under
			// the world's lock, so it cannot list the applied effects itself).
			var entries []string
			wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
				if strings.HasPrefix(fmt.Sprint(e.Key), "gate-ledger/") {
					argv := argvOf(e)
					body, _ := base64.StdEncoding.DecodeString(argv[len(argv)-1])
					entries = append(entries, argv[len(argv)-2]+"\n"+string(body))
				}
				return ""
			})
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if b, _ := json.Marshal(d.Args); strings.Contains(string(b), `"promo-ledgers"`) {
						v, _ := json.Marshal(shell.Result{Stdout: "== " + promoLedgerPath + "\n" + strings.Join(entries, "\n")})
						return v, true
					}
					return next(d)
				}
			})
			params := entryParamsFor(t)
			params["goal"] = ""
			steps := append(append(designThroughCoverage()[:2], tc.review), designThroughCoverage()[3:]...)
			tr := wftest.New(SuperDesign(), wftest.WithOptions(Options{Autonomous: true, SkipPlanRoast: true}), wftest.WithAssets(skillsRootDir(t)),
				wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))...)
			if tr.Terminal() != "Ready" || len(gateLedgerEntries(w)) != tc.gaps {
				t.Fatalf("terminal %q with %d gate entries, want Ready with %d: %v", tr.Terminal(), len(gateLedgerEntries(w)), tc.gaps, tr.Route())
			}
			if got := runEndedOutcome(t, tr); got != tc.outcome {
				t.Errorf("run_ended outcome = %s, want %s", got, tc.outcome)
			}
		})
	}
}
