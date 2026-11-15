package superauto

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// knownUnsound is the soundness findings (wf LintSound, converge plan A) the
// served definitions still have, keyed by the finding's site: its rule, the
// definition and state it is in, and for an edge its label. Each is a defect
// listed for its owner, not accepted: TestSoundnessLint fails on any finding
// not here and on any entry here that no longer fires.
var knownUnsound = map[string]string{
	`cycle-no-measure finish/FindingDecision`:     "the ledger decision loop is bounded by the ledger budget a route closure counts; no MaxVisits or Measure says so",
	`cycle-no-measure super-code/CloseReady`:      "super-code's round loop ends when the ready set drains or a round makes no progress, counted in closures; no declared measure",
	`cycle-no-measure superauto/ReportSweep`:      "the sweep repair loop is bounded by the suite and collection budgets read in closures; no declared measure",
	`cycle-no-measure supercode/FixGateCheck`:     "the fix-gate loop is bounded by FixRoundCap and the ledger budget, counted in closures; no declared measure",
	`cycle-no-measure redesign-cycle/AmendItems`:  "the redesign amend loop is bounded by the redesign cycle cap and the ledger budget, counted in closures; no declared measure",
	`cycle-no-measure super-design/CoverageScope`: "the coverage scope-request loop is bounded by the coverage round count in closures; no declared measure",
	`cycle-no-measure super-design/DesignRoast`:   "the design roast loop: its MaxVisits over edge hands the loop to RoastExit, whose ledger exit can route back through Fix; bounded only by the ledger budget a route closure counts",
	`cycle-no-measure superauto/CodeRouteBack`:    "the code-roast route-back loop is bounded by the ledger budget counted in closures; no declared measure",
	`cycle-no-measure task/Rebase`:                "a task's rebase/merge/build-reset loop is bounded only by its conflict and build retries in closures; no declared measure",
}

// soundSite is a finding's site: the rule, the last definition/state of its
// path (a child linted under several parents is one site) and the edge, by
// label and target.
var soundSite = regexp.MustCompile(`^lint: ([a-z-]+) (?:[^ ]+/)?([^ /]+/[^ /]+) (edge "(?:[^"\\]|\\.)*" -> [^ ]+)?`)

func soundFindings(defs ...*wf.Def) map[string]string {
	out := map[string]string{}
	for _, d := range defs {
		for _, p := range d.LintSound() {
			m := soundSite.FindStringSubmatch(p.Line())
			if m == nil {
				out[p.Line()] = p.Line()
				continue
			}
			out[strings.TrimSpace(m[1]+" "+m[2]+" "+m[3])] = p.Line()
		}
	}
	return out
}

// TestSoundnessLint (converge plan A1-A3, C): every served entry is linted
// for stops with no reason, loops nothing can repair and cycles with no
// measure.
func TestSoundnessLint(t *testing.T) {
	found := soundFindings(Definition(), SuperDesign(), SuperCode(), SuperRoast())
	var sites []string
	for s := range found {
		sites = append(sites, s)
	}
	slices.Sort(sites)
	for _, s := range sites {
		if _, ok := knownUnsound[s]; !ok {
			t.Errorf("%s", found[s])
		}
	}
	for s, why := range knownUnsound {
		if _, ok := found[s]; !ok {
			t.Errorf("known finding %q (%s) no longer fires: remove it", s, why)
		}
	}
}

// D2 folded into A1: a graph gate whose refusal goes straight to a stop is an
// unmarked stop, and graphGateState's refusal, which enters its repair, is not.
func TestSoundnessLintCatchesAGateWiredToAStop(t *testing.T) {
	d := wf.New("lint-probe-stop")
	g := wf.NewCompute[lintGated, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	sound, refused := g.To(done, GraphGateSoundLabel), g.To(stop, GraphGateRefusedLabel)
	g.Route(func(ok bool, _ wf.Ctx) wf.Edge[lintGated] {
		if ok {
			return sound
		}
		return refused
	}, sound, refused)
	found := soundFindings(d)
	if _, ok := found[`stop-unmarked lint-probe-stop/lintGated edge "`+GraphGateRefusedLabel+`" -> lintStop`]; !ok || len(found) != 1 {
		t.Fatalf("findings %v, want the gate's refusal into lintStop", found)
	}

	d2 := wf.New("lint-probe-gated")
	write := wf.NewCompute[lintWrite, bool](d2, func(wf.Ctx) (bool, error) { return true, nil })
	done2 := wf.NewTerminal[lintDone](d2, wf.Success)
	stop2 := wf.NewTerminal[lintStop](d2, wf.Stopped)
	to := write.To(graphGateState[lintGated, lintRepair](d2, "{epicId}", done2, stop2), "filed")
	write.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to }, to)
	if found := soundFindings(d2); len(found) != 0 {
		t.Fatalf("findings %v, want none: graphGateState's refusal enters its repair", found)
	}
}

// knownUnrepaired is the tree writers whose refused tracker write still ends
// the run (Ends(endsTrackerUnrepaired)) rather than going to a repair: a
// known gap from graph-gate plan E2, kept here so it is tracked. The test
// fails when a site is added or removed without updating it.
var knownUnrepaired = []string{
	"finish/LedgerDecide", "finish/LedgerKeep", "finish/RootAcceptance",
	"redesign-cycle/LedgerDecide", "redesign-cycle/LedgerKeep",
	"super-design/LedgerDecide", "super-design/LedgerKeep",
	"superauto/FileFixBeads", "superauto/FinalSHAGate", "superauto/FixWire", "superauto/LedgerDecide",
	"superauto/LedgerKeep", "superauto/RegressionItems", "superauto/SweepDiagnosis",
	"supercode/FileFixBeads", "supercode/FixWire", "supercode/LedgerDecide", "supercode/LedgerKeep",
}

func TestKnownUnrepairedTrackerWrites(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range []*wf.Def{Definition(), SuperDesign(), SuperCode(), SuperRoast()} {
		walkDefs(wf.Inspect(d), func(v wf.DefView) {
			for _, s := range v.States {
				for _, e := range s.Edges {
					if e.Ends == endsTrackerUnrepaired {
						seen[v.Name+"/"+s.Name] = true
					}
				}
			}
		})
	}
	var got []string
	for k := range seen {
		got = append(got, k)
	}
	slices.Sort(got)
	want := slices.Clone(knownUnrepaired)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("unrepaired tracker writers\n got %v\nwant %v", got, want)
	}
}
