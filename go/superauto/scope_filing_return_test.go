package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// r8-pi-dsv41 seq 8272 (sw-lwhe): the amendment-filing grader, asked to place
// every operation ID and finding ID, named each item and each of its finding
// IDs in the item's bucket. A review entry's own ';' and ", " make finding
// IDs that look like joined names.
var r8FilingItems = []struct{ title, covers string }{
	{"film: draw the five placeholder scenes", "[Blocking] internal/film/film.go:54; internal/film/scenes.go:13"},
	{"film: one glyph set from the Look", "[Should-fix] main.go:100; internal/film/film.go:31"},
	{"terminal: one session owns the teardown", "[Nit] internal/terminal/session.go:434, [Should-fix] internal/terminal/session.go:184"},
	{"terminal: validate the probed size", "[Should-fix] internal/player/player.go:118-121 (`make([]Cell, w*h)`); probe: internal/terminal/raw_linux.go:74-78"},
}

func r8FilingPlan() BeadPlan {
	var plan BeadPlan
	for _, item := range r8FilingItems {
		plan.Items = append(plan.Items, WorkItem{Title: item.title, Parent: "e1",
			Description: "Deliver " + item.title + " | files: x.go | covers: " + item.covers})
	}
	return plan
}

// r8FilingPartition is 8272's partition over request: the glyph item and its
// finding replaced, everything else kept, items and findings both named.
func r8FilingPartition(request ScopeGradeInput) *ScopeGradePartition {
	p := &ScopeGradePartition{Replacement: "film: take the glyph set from --ascii only", DirectCheck: "--ascii alone selects the ASCII ramp."}
	for i, work := range request.Next {
		names := append([]string{work.ID}, work.FindingIDs...)
		if i == 1 {
			p.Replaced = append(p.Replaced, names...)
		} else {
			p.Kept = append(p.Kept, names...)
		}
	}
	return p
}

func TestAmendFilingPartitionResolvesFindingIDs(t *testing.T) {
	t.Parallel()
	frozen := amendSpecFixture()
	frozen.Plan = r8FilingPlan()
	request := amendFilingRequest("Make the film.", RedesignInput{EpicID: "e1"}, frozen, AmendDraft{}, "head", frozen.Plan)
	// A key keeps its own ", " (sw-zz6w); two keys split before ", [".
	if got := request.Next[3].FindingIDs; !slices.Equal(got, []string{r8FilingItems[3].covers}) {
		t.Fatalf("a key holding ', ' was split: %q", got)
	}
	if got := request.Next[2].FindingIDs; len(got) != 2 || got[1] != "[Should-fix] internal/terminal/session.go:184" {
		t.Fatalf("two keys were not split: %q", got)
	}
	receipt := ScopeGradeReceipt{CandidateID: "c1", Route: "redirect", Partition: r8FilingPartition(request)}
	k, err := correctAmendFiling(amendFileCorrection{}, request, receipt)
	if err != nil {
		t.Fatalf("8272's partition is not applied: %v", err)
	}
	if len(k.Narrowed) != 1 || k.Narrowed[request.Next[1].ID].DirectCheck == "" || len(k.Deferred) != 0 {
		t.Fatalf("correction = %+v", k)
	}
	// A finding placed apart from the item that carries it is no placement
	// of that item.
	split := *receipt.Partition
	split.Kept = slices.DeleteFunc(slices.Clone(split.Kept), func(id string) bool { return id == request.Next[2].FindingIDs[1] })
	split.Replaced = append(slices.Clone(split.Replaced), request.Next[2].FindingIDs[1])
	if _, err := correctAmendFiling(amendFileCorrection{}, request, ScopeGradeReceipt{CandidateID: "c1", Route: "redirect", Partition: &split}); err == nil ||
		!strings.Contains(err.Error(), "both kept and replaced") {
		t.Fatalf("an item placed in two buckets was applied: %v", err)
	}
	// A name no item carries is not resolved; nor are two names joined by ';'.
	for _, name := range []string{"F9", request.Next[0].ID + "; " + request.Next[2].ID} {
		bad := *receipt.Partition
		bad.Kept = append(slices.Clone(bad.Kept), name)
		if _, err := correctAmendFiling(amendFileCorrection{}, request, ScopeGradeReceipt{CandidateID: "c1", Route: "redirect", Partition: &bad}); err == nil {
			t.Fatalf("partition naming %q was applied", name)
		}
	}
}

// filingReturnRun runs a scoped design amendment whose filed plan is r8's and
// whose filing grade redirects with partition(request.Next). Grades at the
// other checkpoints proceed. It returns the trace, the candidates graded at
// the filing checkpoint in order and the keys of the effects applied.
func filingReturnRun(t *testing.T, redirects int, partition func(ScopeGradeInput) *ScopeGradePartition) (*wftest.Trace, []string, []string) {
	t.Helper()
	tr, graded, applied, _ := filingRunWith(t, redirects, partition, nil)
	return tr, graded, applied
}

// filingRunWith is filingReturnRun over the tasks an earlier attempt of the
// cycle filed, prior: the label lists them and the epic's tree reads them
// (their assignee, when set, as claimed). It also returns the world.
func filingRunWith(t *testing.T, redirects int, partition func(ScopeGradeInput) *ScopeGradePartition, prior []map[string]any) (*wftest.Trace, []string, []string, *wftest.World) {
	t.Helper()
	const original = "Make the film."
	baseline := checkerBaselineSpec(original)
	candidate := frozenAmendCandidateOut{Digest: strings.Repeat("a", 64), Record: strings.Repeat("b", 64), Parent: amendLastGood, Base: baseline,
		Diff:  "diff --git a/root-design.md b/root-design.md\nindex 1111111..2222222 100644\n@@ -2 +2 @@\n-Parse one input.\n+Parse two inputs.\n",
		Blobs: map[string][]byte{"1111111": []byte("## Behavior\nParse one input.\n"), "2222222": []byte("## Behavior\nParse two inputs.\n")}}
	// The checked plan names the same items; the filed plan's first item
	// changed since, so the filing is graded at its own checkpoint.
	candidate.Plan = r8FilingPlan()
	filedPlan := r8FilingPlan()
	filedPlan.Items[0].Description = "Deliver the five scenes" + strings.TrimPrefix(filedPlan.Items[0].Description, "Deliver "+r8FilingItems[0].title)
	request := amendFilingRequest(original, RedesignInput{EpicID: "e1"}, candidate, AmendDraft{}, amendSecondLastGood, filedPlan)
	published := false
	var graded, applied []string
	var filed []bd.Issue
	for _, b := range prior {
		filed = append(filed, bd.Issue{ID: b["id"].(string), Title: b["title"].(string), Parent: b["parent"].(string),
			Description: b["description"].(string), Status: bd.Status(b["status"].(string))})
	}
	const label = "sp:redesign-design-1"
	redirected := map[string]bool{}
	w := redesignWorld()
	mockScopeBaseline(t, w, amendLastGood, original, baseline)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == label {
				raw, _ := json.Marshal(filed)
				return raw, true
			}
			if prior != nil {
				if out, ok := gateRead(d, prior...); ok {
					return out, true
				}
				// The epic's own label lists the earlier attempt's tasks too.
				if d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:e1" {
					epic := []bd.Issue{{ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "e1.3", Type: "epic", Parent: "e1"}, {ID: "old", Parent: "e1.2"}}
					raw, _ := json.Marshal(append(epic, filed...))
					return raw, true
				}
			}
			if published && d.Adapter == "git" && d.Op == "head" {
				return json.RawMessage(`"` + amendSecondLastGood + `"`), true
			}
			raw, _ := json.Marshal(d.Args["argv"])
			var argv []string
			if d.Adapter != "shell" || json.Unmarshal(raw, &argv) != nil || len(argv) == 0 {
				return next(d)
			}
			var stdout string
			switch {
			case argv[0] == "cat" && strings.HasSuffix(argv[len(argv)-1], "/amend-design-1-scope/current.json"):
				raw, _ := json.Marshal(candidate)
				stdout = string(raw)
			case len(argv) > 6 && argv[3] == "scope-grade-read":
				head, route := amendLastGood, "proceed"
				var p *ScopeGradePartition
				count := len(redirected)
				if published {
					head = amendSecondLastGood
				}
				if argv[6] == "amendment-filing" {
					if !slices.Contains(graded, argv[5]) {
						graded = append(graded, argv[5])
					}
					// The first filing grades redirect over the plan as filed.
					if slices.Index(graded, argv[5]) < redirects {
						route, p = "redirect", partition(request)
						redirected[argv[5]] = true
						count = len(redirected)
					}
				}
				r, _ := json.Marshal(scopeGateOutput{BaselineIdentity: scopeBaselineFixtureIdentity(original, baseline),
					Receipt: ScopeGradeReceipt{CandidateID: argv[5], Head: head, Checkpoint: argv[6], Route: route, Partition: p}})
				stdout = string(rune('0'+count)) + "\n" + string(r)
			case published && isArgvRead(d, topScopeSpecScript):
				stdout = amendSecondLastGood + "\n" + baseline
			case published && len(argv) > 3 && argv[3] == "check-amend-publication":
				raw, _ := json.Marshal(frozenAmendPublicationOut{Digest: candidate.Digest, Record: candidate.Record, Head: amendSecondLastGood,
					Message: "redesign design-1: amend specs\n\nEffect-Key: redesign/design/1/specs/" + amendLastGood})
				stdout = string(raw)
			default:
				return next(d)
			}
			out, _ := json.Marshal(shell.Result{Stdout: stdout})
			return out, true
		}
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		applied = append(applied, e.KeyID())
		raw, _ := json.Marshal(e.Args["argv"])
		var argv []string
		if json.Unmarshal(raw, &argv) == nil && len(argv) > 3 && argv[3] == "publish-frozen-amend" {
			published = true
		}
		if e.Adapter == "bd" && e.Op == "create" && strings.HasPrefix(e.KeyID(), "bd/"+label+"/") {
			raw, _ := json.Marshal(e.Args["issue"])
			var issue bd.Issue
			_ = json.Unmarshal(raw, &issue)
			issue.ID = fmt.Sprintf("%s.amend%d", issue.Parent, len(filed)+1)
			filed = append(filed, issue)
			applied = append(applied, "create "+issue.Description)
		}
	})
	draft := AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}}
	tr := redesignSimAt(t, w, planOut(t, filedPlan), Options{}, skillsRootFor(t), original).
		Run(wftest.SubmitAt("Started", draft), roastRound(Converged, 0, "r.md"))
	return tr, graded, applied, w
}

// 8272's partition now applies: the glyph item is filed narrowed, after one
// regrade, and the cycle goes on to wiring with no scope hold.
func TestAmendFilingR8PartitionFiles(t *testing.T) {
	t.Parallel()
	tr, graded, applied := filingReturnRun(t, 1, r8FilingPartition)
	route := tr.Route()
	if countRoute(route, "redesign-cycle/AmendScopeFileRedirect") != 1 || countRoute(route, "redesign-cycle/RedesignUnfiled") != 0 ||
		len(graded) != 2 || len(tr.Returns()) != 0 {
		t.Fatalf("graded %v, returns %+v, route %v", graded, tr.Returns(), route)
	}
	if !strings.Contains(strings.Join(applied, "\n"), "scope correction: film: take the glyph set") || tr.Terminal() != "RedesignApplied" {
		t.Fatalf("the glyph item was not filed narrowed: %v", applied)
	}
}

// A partition that still cannot be applied is returned to the grader once
// with the reason and the item IDs; the regrade is a new candidate. When that
// cannot be applied either, the run proceeds with the candidate as it
// stands, files it, and records the grader's asks as open: no scope hold.
func TestAmendFilingUnusablePartitionReturnsThenProceeds(t *testing.T) {
	t.Parallel()
	conflicting := func(request ScopeGradeInput) *ScopeGradePartition {
		p := r8FilingPartition(request)
		moved := request.Next[2].FindingIDs[1]
		p.Kept = slices.DeleteFunc(p.Kept, func(id string) bool { return id == moved })
		p.Replaced = append(p.Replaced, moved)
		return p
	}
	tr, graded, applied := filingReturnRun(t, 2, conflicting)
	var returned []string
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalAccepted && strings.HasSuffix(rec.State, "scopeGradePrepare") && strings.Contains(string(rec.Data), `"returned":`) {
			returned = append(returned, string(rec.Data))
		}
	}
	if len(returned) != 1 || !strings.Contains(returned[0], "both kept and replaced") || !strings.Contains(returned[0], amendWorkID(r8FilingItems[2].title)) {
		t.Fatalf("want one regrade whose packets carry the reason and the item IDs; got %d: %.400s", len(returned), returned)
	}
	if countRoute(tr.Route(), "redesign-cycle/AmendScopeFiling") != 2 {
		t.Fatalf("the partition was not returned to the grader once: %v", tr.Route())
	}
	route := tr.Route()
	if len(graded) != 2 || graded[0] == graded[1] {
		t.Fatalf("the return did not regrade a new candidate: %v", graded)
	}
	if countRoute(route, "redesign-cycle/AmendScopeFileRedirect") != 2 || countRoute(route, "redesign-cycle/RedesignUnfiled") != 0 ||
		countRoute(route, "redesign-cycle/AmendScopeFileApply") != 1 {
		t.Fatalf("the cycle did not proceed with the candidate: %v", route)
	}
	all := strings.Join(applied, "\n")
	if !strings.Contains(all, "scope-grade-unapplied/"+graded[1]) || strings.Contains(all, "scope correction: film: take the glyph set") ||
		strings.Count(all, "create Deliver") != len(r8FilingItems) || tr.Terminal() != "RedesignApplied" {
		t.Fatalf("want the candidate filed unnarrowed and the asks recorded open: %v", applied)
	}
}

// No edge out of AmendScopeFileRedirect counts as a scope hold, so none
// reaches scopeGradeStopped: only the grader's own stop (nothing in scope)
// does, from AmendScopeFiling (sw-lwhe, sw-cl86).
func TestAmendFilingRedirectNeverHoldsScope(t *testing.T) {
	t.Parallel()
	redesign := findDef(t, findDef(t, topView(t), "super-design"), "redesign-cycle")
	s := findState(t, redesign, "AmendScopeFileRedirect")
	targets := map[string]bool{}
	for _, e := range s.Edges {
		targets[e.To] = true
		for _, eff := range e.Effects {
			if strings.Contains(eff, "amendScopeHeld") {
				t.Errorf("edge %q -> %s raises amendScopeHeld", e.Label, e.To)
			}
		}
	}
	if !targets["AmendScopeFiling"] || !targets["BeadsFiled"] {
		t.Fatalf("AmendScopeFileRedirect lacks its return or its proceed edge: %+v", s.Edges)
	}
	held := false
	for _, e := range findState(t, redesign, "AmendScopeFiling").Edges {
		held = held || slices.ContainsFunc(e.Effects, func(eff string) bool { return strings.Contains(eff, "amendScopeHeld") })
	}
	if !held {
		t.Fatal("the grader's own stop no longer holds the amendment")
	}
}

// The report shows an unapplied redirect's asks from its own record, not
// the redirect's deferrals as if they had been applied (sw-lwhe).
func TestScopeOpenLinesSkipUnappliedRedirect(t *testing.T) {
	t.Parallel()
	p := &ScopeGradePartition{Deferred: []string{"w2"}, Deferrals: []ScopeGradeDeferral{{ID: "w2", Prerequisite: "w1", Reason: "r", Reentry: "e"}}}
	redirect, _ := json.Marshal(scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: "c1", Checkpoint: "amendment-filing", Route: "redirect", Partition: p}})
	unapplied, _ := json.Marshal(scopeGateOutput{Reason: scopeGradeUnappliedReason, Receipt: ScopeGradeReceipt{CandidateID: "c1", Checkpoint: "amendment-filing",
		Route: "proceed", Open: scopeGradeBudgetOpen(p, "the partition could not be applied after its return (x)")}})
	lines, err := scopeOpenLines(string(redirect) + "\n" + string(unapplied) + "\n")
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(lines, "\n")
	if strings.Contains(all, "deferred by the scope grade") || !strings.Contains(all, "proceeds undeferred") {
		t.Fatalf("open lines = %q", lines)
	}
}

// covers: splits as amend-check reads it: keys before each ", [", else IDs
// on commas (sw-zz6w).
func TestAmendCoversKeys(t *testing.T) {
	t.Parallel()
	for covers, want := range map[string][]string{
		"[Should-fix] a.go:1 (make([]Cell, w*h)); b.go:2": {"[Should-fix] a.go:1 (make([]Cell, w*h)); b.go:2"},
		"[Nit] a.go:1, [Should-fix] b.go:2, c.go:3":       {"[Nit] a.go:1", "[Should-fix] b.go:2, c.go:3"},
		"F1, F2,F3":    {"F1", "F2", "F3"},
		"conflict-123": {"conflict-123"},
		" ":            nil,
	} {
		if got := amendCoversKeys(covers); !slices.Equal(got, want) {
			t.Errorf("amendCoversKeys(%q) = %q, want %q", covers, got, want)
		}
	}
}
