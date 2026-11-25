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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// An unresolvable tracker identity goes to BeadsFiledRepair once (guard-audit
// ruling 8: no person hold). The unit returns its identity edits as data and
// the engine applies them to the plan as first parsed, so nothing else in
// the record can change with them (review round 1, finding 4): the record's
// bytes are checked unchanged, and a record edited all the same is not what
// gets filed. A supersedes line the unit gives up validates cleanly, so it
// is recorded as a gap by comparing what the record asked for with what was
// filed (finding 3). The work is never lost and the cycle never stalls.
func TestAmendIdentityRepairAppliesStructuredEditsOnly(t *testing.T) {
	t.Parallel()
	held := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d | parent: missing | covers: k1", Parent: "missing"}},
		Supersedes: []beadReplacement{{Old: "foreign", Replacement: "t1"}}}
	none := identityRepairOut{Parents: []identityParent{}, DropSupersedes: []string{}}
	for _, tc := range []struct {
		name    string
		edits   identityRepairOut
		reread  *BeadPlan // what the record parses as after the unit ran, when it changed it
		dropped []string  // what the ledger's gap entry says; none when the repair resolved everything
	}{
		{name: "parent set, supersedes given up", edits: identityRepairOut{Parents: []identityParent{{Title: "t1", Parent: "e1"}}, DropSupersedes: []string{"foreign"}},
			dropped: []string{"supersedes foreign: line dropped by the identity repair"}},
		{name: "nothing repaired", edits: none,
			dropped: []string{`work "t1": parent missing is not an epic in e1; filed under e1`, "supersedes foreign: not a descendant of e1; line dropped"}},
		{name: "edit names no work item", edits: identityRepairOut{Parents: []identityParent{{Title: "ghost", Parent: "e1"}}, DropSupersedes: []string{"foreign"}},
			dropped: []string{`work "t1": parent missing is not an epic in e1; filed under e1`, "supersedes foreign: line dropped by the identity repair"}},
		// The unit edited the record against its instructions (its checksum
		// could not be compared here): the work row it removed is filed all
		// the same, from the plan as first parsed.
		{name: "record rewritten", edits: identityRepairOut{Parents: []identityParent{{Title: "t1", Parent: "e1"}}, DropSupersedes: []string{"foreign"}},
			reread: &BeadPlan{}, dropped: []string{"supersedes foreign: line dropped by the identity repair"}},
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
					if reads > 1 && tc.reread != nil {
						plan = *tc.reread
					}
					b, _ := json.Marshal(planOut(t, plan))
					return b, true
				}
				return redesignLedgerReads(d)
			})
			steps := []wftest.Step{amendDraft(AmendWritten, amendLastGood), wftest.SubmitAt("BeadsFiledRepair", tc.edits), roastRound(Converged, 0, "r.md")}
			params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
			tr := wftest.New(redesignHarness(), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
			if tr.Terminal() != "RedesignApplied" || countRoute(tr.Route(), "redesign-cycle/BeadsFiledHold") != 0 || countRoute(tr.Route(), "redesign-cycle/BeadsFiledRepair") != 1 {
				t.Fatalf("terminal %q; want RedesignApplied through one BeadsFiledRepair and no hold; route %v", tr.Terminal(), tr.Route())
			}
			var last beadFiling
			for _, r := range tr.Journal() {
				if r.State == "BeadsFiled" && r.Kind == wf.JournalAccepted {
					var d struct{ Output beadFiling }
					_ = json.Unmarshal(r.Data, &d)
					last = d.Output
				}
			}
			if len(last.Plan.Items) != 1 || last.Plan.Items[0].Title != "t1" || workParent(last.Plan.Items[0], RedesignInput{EpicID: "e1"}) != "e1" || len(last.Plan.Supersedes) != 0 || last.Hold != "" {
				t.Errorf("filed plan %+v, want t1 kept under e1 with no supersedes line and no hold", last.Plan)
			}
			for _, e := range wftest.Applied(w) {
				if e.Op == "supersede" {
					t.Errorf("a supersede was applied: %v", e.Args)
				}
			}
			entries := gateLedgerEntries(w)
			if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] BeadsFiled could not act:") {
				t.Fatalf("gate ledger %q, want one gap entry", entries)
			}
			for _, want := range tc.dropped {
				if !strings.Contains(entries[0], want) {
					t.Errorf("gap entry %q lacks %q", entries[0], want)
				}
			}
		})
	}
}

// The unit's hand-back is refused in place while the amend record's bytes
// differ from the record that was filed from (an edit to owners: or
// amended:, which the parsed plan does not show), and accepted once the
// record is restored.
func TestAmendIdentityRepairRefusesAChangedRecord(t *testing.T) {
	t.Parallel()
	root := skillsRootFor(t)
	w := redesignWorld()
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{})
	wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.md").In("/wt")),
		planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1", Parent: "missing"}}}))
	sum, unreadable := "abc", false
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if argv, _ := json.Marshal(d.Args["argv"]); strings.Contains(string(argv), `"amend-record-sum"`) {
			b, _ := json.Marshal(shell.Result{Stdout: sum + "\n"})
			if unreadable {
				b, _ = json.Marshal(shell.Result{Exit: 1, Stderr: "sha256sum: /records/amend-design-1.md: Permission denied\n"})
			}
			return b, true
		}
		return redesignLedgerReads(d)
	})
	d := redesignHarness()
	h := newHarness(t, d, root, w)
	run, err := h.e.Run(d, map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	acceptAt(t, h, run, "Started", AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}})
	edits := identityRepairOut{Parents: []identityParent{{Title: "t1", Parent: "e1"}}, DropSupersedes: []string{}, Summary: "t1 belongs under the root"}
	sum = "def" // the unit also rewrote the record
	first := refuseOpenAt(t, h, run, "BeadsFiledRepair", edits, "amend-record-unchanged", "the amend record changed (checksum def, was abc)")
	// Post-cap review, finding 3: a checksum that cannot be read is not a
	// pass. The hand-back is refused, saying what failed and that the record
	// could not be verified.
	unreadable = true
	refuseOpenAt(t, h, run, "BeadsFiledRepair", edits, "amend-record-unchanged", "the amend record's checksum could not be read", "Permission denied", "could not be verified unchanged")
	sum, unreadable = "abc", false
	if got := acceptAt(t, h, run, "BeadsFiledRepair", edits); got.Token != first.Token {
		t.Errorf("accepted on token %q, want the refused attempt's %q", got.Token, first.Token)
	}
}

// Re-review 2, should-fix 2: coverage is read with amend-check's own covers:
// delimiter (whitespace before the pipe, any whitespace after it, last match
// wins), so a parent: moved past it changes the keys and is refused.
func TestAmendIdentityEditUsesAmendCheckCovers(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
