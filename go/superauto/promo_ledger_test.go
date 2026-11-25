package superauto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// ledgerBeforeRepair checks that the first fix round's promotion ledger entry
// was written before the fix round was dispatched (round-1119 r1-terra: the
// first repair was told to read a ledger nobody had written, and the run
// stopped), and that the entry, applied to a real file, holds the review's
// findings.
func ledgerBeforeRepair(t *testing.T, tr *wftest.Trace, w *wftest.World, repairState, issue string) {
	t.Helper()
	written, dispatched := -1, -1
	for i, r := range tr.Journal() {
		if written < 0 && strings.Contains(string(r.Data), `promo-ledger/`) {
			written = i
		}
		if dispatched < 0 && r.Kind == wf.JournalInstructionIssued && (r.State == repairState || strings.HasSuffix(r.State, "/"+repairState)) {
			dispatched = i
		}
	}
	if written < 0 || dispatched < 0 || written > dispatched {
		t.Fatalf("ledger written at %d, %s dispatched at %d: the ledger must exist before the first repair (route %v)", written, repairState, dispatched, tr.Route())
	}
	i := slices.IndexFunc(wftest.Applied(w), func(e wf.ExternalEffect) bool { return strings.HasPrefix(fmt.Sprint(e.Key), "promo-ledger/") })
	if i < 0 {
		t.Fatal("no promotion ledger write was applied")
	}
	effect := wftest.Applied(w)[i]
	if got := effect.Args["dir"]; got != "/wt" {
		t.Errorf("promotion ledger working directory = %q, want /wt", got)
	}
	argv := argvStrings(effect.Args["argv"])
	path := filepath.Join(t.TempDir(), "records", promoLedgerPath)
	argv[4] = path
	if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "## Review 1: repaired\n- [open] "+issue+"\n") {
		t.Errorf("the ledger the first repair reads: %q (%v)", b, err)
	}
}

// A first-round root promotion review with issues reaches PromoRepair with
// the ledger already holding its findings.
func TestFirstPromotionRepairHasItsLedger(t *testing.T) {
	t.Parallel()
	needBash(t)
	w := designWorld()
	tr := runDesign(t, Options{Autonomous: true}, w, promoIssuesSteps()...)
	if visitsOf(tr, "PromoRepair") != 1 {
		t.Fatalf("the review did not reach the repair: %v", tr.Route())
	}
	ledgerBeforeRepair(t, tr, w, "PromoRepair", "t1 lacks a spec")
}

// The same at a local level: the first LocalRepair has its level's ledger.
func TestFirstLocalPromotionRepairHasItsLedger(t *testing.T) {
	t.Parallel()
	needBash(t)
	w := newGateWorld()
	steps := append(localDesignSteps()[:2], wftest.SubmitAt("LocalPromoReview", promoOut{Status: promoIssues, Issues: []string{"child.1 lacks a criterion"}}))
	tr := runLocalDesign(t, w, steps...)
	ledgerBeforeRepair(t, tr, w, "LocalRepair", "child.1 lacks a criterion")
}
