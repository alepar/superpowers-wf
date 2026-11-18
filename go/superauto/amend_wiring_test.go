package superauto

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func depPairs(ds []beadDep) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.WorkID+"<"+d.BlockerID)
	}
	return out
}

// Review of spw-yqz, blocking 1: L already waits on O; W names L as parent and
// supersedes O. The repoint L<W and the extension W<L would form a cycle, and
// bd refuses the second edge after applying the first. The repoint carries a
// real consumption and wins; the extension is left out and journaled.
func TestAmendExtensionYieldsToRepointCycle(t *testing.T) {
	gt := linuxTree(gb("L", blockedOn("O")), gb("O"), gb("W"))
	w := beadWiring{Supersedes: []beadReplacement{{Old: "O", Replacement: "W"}}}
	got := completeWiring(gt, w, []beadDep{{Work: "w", Blocker: "l", WorkID: "W", BlockerID: "L"}})
	if pairs := depPairs(got.Deps); !slices.Equal(pairs, []string{"L<W"}) {
		t.Fatalf("deps %v, want only the repoint L<W", pairs)
	}
	if len(got.Repairs) != 1 {
		t.Errorf("dropped extension not journaled: %v", got.Repairs)
	}
}

// Repoints see the edges this wiring proposes, not only the pre-write tree.
func TestRepointSeesProposedEdges(t *testing.T) {
	gt := linuxTree(gb("L", blockedOn("O")), gb("O"), gb("W"))
	sup := []beadReplacement{{Old: "O", Replacement: "W"}}
	if got := repointDependents(gt, sup, []beadDep{{WorkID: "W", BlockerID: "L"}}); len(got) != 0 {
		t.Fatalf("repointed %v into a cycle with a proposed edge", depPairs(got))
	}
	if got := repointDependents(gt, sup, nil); !slices.Equal(depPairs(got), []string{"L<W"}) {
		t.Fatalf("repoint without proposed edges: %v", depPairs(got))
	}
}

// Extension edges: a self-edge (the work adopted as the leaf) is never
// proposed, and two extensions that would cycle keep only the first.
func TestAmendExtensionGuards(t *testing.T) {
	gt := linuxTree(gb("L"), gb("W"))
	kept, dropped := acyclicDeps(gt, nil, []beadDep{{WorkID: "L", BlockerID: "L"}, {WorkID: "W", BlockerID: "L"}, {WorkID: "L", BlockerID: "W"}})
	if !slices.Equal(depPairs(kept), []string{"W<L"}) || len(dropped) != 2 {
		t.Fatalf("kept %v dropped %v", depPairs(kept), depPairs(dropped))
	}
	plan := BeadPlan{Items: []WorkItem{{Title: "w", Parent: "e1"}}, Extends: []beadExtension{{Work: "w", Leaf: "L"}}}
	in := RedesignInput{Loop: LoopDesign, Cycle: 1, EpicID: "e1"}
	deps, _, err := extensionDeps(plan, []bd.Issue{{ID: "L", Title: "w", Parent: "e1"}}, []bd.Issue{{ID: "L", Type: "task", Parent: "e1"}}, in)
	if err != nil {
		t.Fatal(err)
	}
	// The self-edge reaches completeWiring, which drops and journals it.
	got := completeWiring(linuxTree(gb("L")), beadWiring{}, deps)
	if len(got.Deps) != 0 || len(got.Repairs) != 1 || !strings.Contains(got.Repairs[0], "adopted as the leaf itself") {
		t.Fatalf("work adopted as its own leaf: deps %v repairs %v", depPairs(got.Deps), got.Repairs)
	}
}

// Re-review, blocking 1: a labelled subepic E holding L moved out of the run
// is still in the candidate list; the walk must reach the root before E
// counts. A parent cycle through an epic never reaches it.
func TestNearestEpicProvesTheWholeChain(t *testing.T) {
	for _, tc := range []struct {
		name string
		tree []bd.Issue
		want string
		ok   bool
	}{
		{"in the run", []bd.Issue{{ID: "E", Type: "epic", Parent: "e1"}, {ID: "L", Type: "task", Parent: "E"}}, "E", true},
		{"subepic moved out", []bd.Issue{{ID: "E", Type: "epic", Parent: "other"}, {ID: "L", Type: "task", Parent: "E"}}, "", false},
		{"cycle through an epic", []bd.Issue{{ID: "E", Type: "epic", Parent: "M"}, {ID: "M", Type: "task", Parent: "E"}, {ID: "L", Type: "task", Parent: "E"}}, "", false},
		{"under the root", []bd.Issue{{ID: "L", Type: "task", Parent: "e1"}}, "e1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			byID := map[string]bd.Issue{}
			for _, b := range tc.tree {
				byID[b.ID] = b
			}
			if got, ok := nearestEpic(byID, byID["L"].Parent, "e1"); got != tc.want || ok != tc.ok {
				t.Errorf("nearestEpic = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
			plan := BeadPlan{Items: []WorkItem{{Title: "w", Parent: "e1"}}, Extends: []beadExtension{{Work: "w", Leaf: "L"}}}
			deps, drifted, err := extensionDeps(plan, []bd.Issue{{ID: "W", Title: "w", Parent: "e1"}}, tc.tree, RedesignInput{Loop: LoopDesign, Cycle: 1, EpicID: "e1"})
			if err != nil || (len(deps) == 1) != tc.ok || (len(drifted) == 1) == tc.ok {
				t.Errorf("deps %v drifted %v err %v", depPairs(deps), drifted, err)
			}
		})
	}
}

// Review of spw-yqz, blocking 2: the leaf moved outside the run between
// BeadsFiled and BeadsWire. No cross-tree dependency is written; the drop is
// journaled. A leaf that moved within the run keeps its edge.
func TestAmendExtensionLeafDrift(t *testing.T) {
	plan := BeadPlan{Items: []WorkItem{{Title: "w", Parent: "e1"}}, Extends: []beadExtension{{Work: "w", Leaf: "L", LeafTitle: "leaf"}}}
	in := RedesignInput{Loop: LoopDesign, Cycle: 1, EpicID: "e1"}
	filed := []bd.Issue{{ID: "W", Title: "w", Parent: "e1"}}
	for _, tc := range []struct {
		name string
		tree []bd.Issue
		want []string
	}{
		{"still in place", []bd.Issue{{ID: "L", Type: "task", Parent: "e1"}}, []string{"W<L"}},
		{"moved under another epic of the run", []bd.Issue{{ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "L", Type: "task", Parent: "e1.2"}}, []string{"W<L"}},
		{"moved to another tree", []bd.Issue{{ID: "L", Type: "task", Parent: "other"}}, nil},
		{"gone", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, drifted, err := extensionDeps(plan, filed, tc.tree, in)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(depPairs(deps), tc.want) || (tc.want == nil) != (len(drifted) == 1) {
				t.Errorf("deps %v drifted %v, want %v", depPairs(deps), drifted, tc.want)
			}
		})
	}
}

// Review of spw-yqz, should-fix 3: BeadsFiledHold's retry skips amend-check,
// so the retried record may change only identities. Repairing the parent
// files the work; dropping the work row (and with it the only coverage of an
// open finding) holds again instead of reaching AmendDelta with no work.
func TestAmendHoldRetryAcceptsOnlyIdentityEdits(t *testing.T) {
	held := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d | parent: missing | covers: k1", Parent: "missing"}}}
	for _, tc := range []struct {
		name     string
		retried  BeadPlan
		terminal string
		holds    int
		badParse bool
	}{
		// Re-review, should-fix 2: a retried record that does not parse holds
		// again on the held baseline instead of exhausting into unfiled.
		{name: "retry does not parse", terminal: "RedesignUnfiled", holds: 2, badParse: true},
		{"parent repaired", BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d | parent: e1 | covers: k1", Parent: "e1"}}}, "RedesignApplied", 1, false},
		{"work row dropped", BeadPlan{}, "RedesignUnfiled", 2, false},
		{"coverage edited", BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d | parent: e1 | covers: other", Parent: "e1"}}}, "RedesignUnfiled", 2, false},
		// amend-check reads the whole tail after covers: as keys ("k1 | parent: e1").
		{"parent moved after covers", BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d | covers: k1 | parent: e1", Parent: "e1"}}}, "RedesignUnfiled", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := skillsRootFor(t)
			w := redesignWorld()
			wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{})
			reads := 0
			gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), "amend-file-beads") {
					reads++
					plan := held
					if reads > 1 {
						plan = tc.retried
					}
					if reads > 1 && tc.badParse {
						b, _ := json.Marshal(shell.Result{Exit: int(AmendFileBeadsBadInput), Stderr: "amend-file-beads: work item 1 has an empty title\n"})
						return b, true
					}
					b, _ := json.Marshal(planOut(t, plan))
					return b, true
				}
				return redesignLedgerReads(d)
			})
			steps := []wftest.Step{amendDraft(AmendWritten, "last-good"), wftest.AnswerAt("redesign-cycle/BeadsFiledHold", string(beadsFiledRetry))}
			if tc.holds > 1 {
				steps = append(steps, wftest.AnswerAt("redesign-cycle/BeadsFiledHold", string(beadsFiledStop)))
			} else {
				steps = append(steps, roastRound(Converged, 0, "r.md"))
			}
			params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
			tr := wftest.New(redesignHarness(), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
			if tr.Terminal() != tc.terminal || countRoute(tr.Route(), "redesign-cycle/BeadsFiledHold") != tc.holds {
				t.Fatalf("terminal %q, holds %d; want %s after %d; route %v", tr.Terminal(), countRoute(tr.Route(), "redesign-cycle/BeadsFiledHold"), tc.terminal, tc.holds, tr.Route())
			}
			if slices.Contains(tr.Route(), "redesign-cycle/AmendDelta") && tc.holds > 1 {
				t.Errorf("a record that lost its work reached AmendDelta: %v", tr.Route())
			}
		})
	}
}

// Re-review 2, should-fix 2: coverage is read with amend-check's own covers:
// delimiter (whitespace before the pipe, any whitespace after it, last match
// wins), so a parent: moved past it changes the keys and is refused.
func TestAmendIdentityEditUsesAmendCheckCovers(t *testing.T) {
	item := func(desc string) BeadPlan {
		return BeadPlan{Items: []WorkItem{{Title: "t1", Description: desc}}}
	}
	for _, tc := range []struct {
		name, held, retried string
		refused             bool
	}{
		{"reviewer bypass", "parent: missing | d |covers: [S] K", "d |covers: [S] K | parent: ROOT", true},
		{"zero-space delimiter, parent before", "parent: missing | d |covers: [S] K", "parent: e1 | d |covers: [S] K", false},
		{"tab delimiter, parent before", "parent: missing | d\t|\tcovers: [S] K", "parent: e1 | d\t|\tcovers: [S] K", false},
		{"tab delimiter, parent after", "parent: missing | d\t|\tcovers: [S] K", "d\t|\tcovers: [S] K | parent: e1", true},
		{"key text changed", "parent: missing | d | covers: [S] K", "parent: e1 | d | covers: [S] K2", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := identityOnlyEdit(item(tc.held), item(tc.retried)) != ""; got != tc.refused {
				t.Errorf("refused %v, want %v", got, tc.refused)
			}
		})
	}
}

// The Go delimiter is amend-check's, character for character.
func TestAmendCoversDelimiterMatchesAmendCheck(t *testing.T) {
	b, err := os.ReadFile("../../skills/super-design/scripts/amend-check")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`function work\([^)]*\) \{\n[^\n]*\n\s*while \(match\(rest, /([^/]+)/\)\)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("amend-check work() covers: match not found; update this guard with the script")
	}
	if string(m[1]) != amendCoversDelimiter.String() {
		t.Errorf("amend-check covers: delimiter %q, Go %q", m[1], amendCoversDelimiter.String())
	}
}
