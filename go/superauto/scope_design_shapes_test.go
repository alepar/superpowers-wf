package superauto

import (
	"strings"
	"testing"
)

// The design phase's typed hand-offs, one synthetic fixture per result shape
// a scoped writer can legally submit (sw-v8ao). Each shape states where it
// goes: refused at submission (the writer corrects it), graded (offers),
// applied with no grade (empty), or scope quarantine. Only a tree-dependent
// fault the submission could not see may still reach quarantine.
//
// Merge shapes (several reviewers narrowing the same or different tasks) are
// covered by TestScopeGradeMergesDistinctReplacementsPerUnit and
// TestScopeRedirectAllowsOneRevisionPerReplacementGroup; the real tracker
// calls by TestScopeGraphEffectsAgainstRealBd.
func TestScopeDesignHandOffShapes(t *testing.T) {
	t.Parallel()
	const specPath = "docs/superpowers/specs/demo/demo-design.md"
	const spec = "## Goal\n\nPlay the film.\n\n## Decisions and alternatives\n\n- Use monochrome styles when NO_COLOR is set.\n\n## Rationale\n\nTerminals vary.\n"
	tree := mustGateTree(`{"root":"e1","tree":[
		{"id":"e1","title":"root","status":"open","issue_type":"epic"},
		{"id":"e1.1","title":"playback","status":"open","issue_type":"task","parent":"e1","metadata":{"sp_size":{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}},
		 "description":"Deliverable: Play the film.\nAcceptance:\n- [ ] Run the film."},
		{"id":"e1.2","title":"input","status":"open","issue_type":"task","parent":"e1","metadata":{"sp_size":{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}},
		 "description":"Deliverable: Quit on q.\nAcceptance:\n- [ ] Press q."},
		{"id":"e1.4","title":"legacy","status":"open","issue_type":"task","parent":"e1","description":"Old prose."}
	]}`)
	specs := scopeDesignSpecTree{Head: checkExampleHead, Specs: map[string][]byte{specPath: []byte(spec)}}
	edit := func(replacement string) designScopedSpecEdit {
		return designScopedSpecEdit{Path: specPath, BeforeSHA256: baselineDigest(spec), Replacement: replacement,
			Behavior: "dumb terminals play in monochrome", FindingIDs: []string{"0000000000a1"}}
	}
	obligation := &Obligation{Requirement: "B1", Failure: "dumb terminal shows escapes", DirectCheck: "run with TERM=dumb"}
	task := func(o *Obligation) *designGraphTask {
		return &designGraphTask{Title: "Dumb terminal path", Description: "Deliverable: Play on TERM=dumb.\nAcceptance:\n- [ ] Run with TERM=dumb.",
			Size: leafSizeForTest(), Obligation: o}
	}
	create := func(o *Obligation) designGraphOp {
		return designGraphOp{Kind: "create-task", ID: "e1.3", Parent: "e1", Behavior: "Play on TERM=dumb.", FindingIDs: []string{"0000000000a1"}, Item: task(o)}
	}
	update := designGraphOp{Kind: "update-task", ID: "e1.1", Parent: "e1", Behavior: "Tighten playback.", Item: task(nil)}
	dependOn := func(endpoint string, o *Obligation) designGraphOp {
		return designGraphOp{Kind: "add-dependency", ID: "e1.2", Endpoint: endpoint, Artifact: "terminal backend", Behavior: "Input waits for the backend.", Obligation: o}
	}
	for _, tc := range []struct {
		name    string
		plan    designGraphPlan
		require bool
		want    string // "refused", "empty", "offers" or "quarantine"
	}{
		{"none", designGraphPlan{}, true, "empty"},
		// r21-terra: one spec edit in a section whose heading the projection
		// vocabulary did not know, and no tracker operations.
		{"spec only, author-chosen heading", designGraphPlan{SpecEdits: []designScopedSpecEdit{edit(strings.Replace(spec,
			"is set.", "is set or TERM=dumb.", 1))}}, true, "offers"},
		{"spec only, rationale section edited", designGraphPlan{SpecEdits: []designScopedSpecEdit{edit(strings.Replace(spec,
			"Terminals vary.", "Terminals vary widely.", 1))}}, true, "offers"},
		{"spec only, rationale mixed into a contract line", designGraphPlan{SpecEdits: []designScopedSpecEdit{edit(strings.Replace(spec,
			"is set.", "is set, because dumb terminals lack color.", 1))}}, true, "refused"},
		{"spec only, no byte change", designGraphPlan{SpecEdits: []designScopedSpecEdit{edit(spec)}}, true, "refused"},
		{"spec only, stale before hash", designGraphPlan{SpecEdits: []designScopedSpecEdit{func() designScopedSpecEdit {
			e := edit(spec + "\nMore.\n")
			e.BeforeSHA256 = baselineDigest("other")
			return e
		}()}}, true, "refused"},
		{"tracker only, create with obligation", designGraphPlan{Ops: []designGraphOp{create(obligation)}}, true, "offers"},
		{"tracker only, create without obligation", designGraphPlan{Ops: []designGraphOp{create(nil)}}, true, "refused"},
		{"tracker only, create without obligation, not required", designGraphPlan{Ops: []designGraphOp{create(nil)}}, false, "offers"},
		// sw-2pax: an update of an existing task carries no obligation.
		{"tracker only, update without obligation", designGraphPlan{Ops: []designGraphOp{update}}, true, "offers"},
		{"tracker only, update with no size", designGraphPlan{Ops: []designGraphOp{func() designGraphOp {
			u := update
			u.Item = &designGraphTask{Title: "t", Description: "d"}
			return u
		}()}}, true, "refused"},
		{"both, spec edit and update", designGraphPlan{SpecEdits: []designScopedSpecEdit{edit(strings.Replace(spec,
			"is set.", "is set or TERM=dumb.", 1))}, Ops: []designGraphOp{update}}, true, "offers"},
		{"mix, create, update and a dependency on the created task", designGraphPlan{Ops: []designGraphOp{
			create(obligation), update, dependOn("e1.3", obligation)}}, true, "offers"},
		{"mix, dependency without artifact", designGraphPlan{Ops: []designGraphOp{func() designGraphOp {
			d := dependOn("e1.1", obligation)
			d.Artifact = ""
			return d
		}()}}, true, "refused"},
		{"mix, repeated operation", designGraphPlan{Ops: []designGraphOp{update, update}}, true, "refused"},
		{"step-back drop", designGraphPlan{Drop: []string{"e1.2"}, Parent: "e1"}, true, "offers"},
		{"drop without a parent", designGraphPlan{Drop: []string{"e1.2"}}, true, "refused"},
		// Tree-dependent: the submission cannot see the tree, prepare can.
		{"update of a task missing from the tree", designGraphPlan{Ops: []designGraphOp{func() designGraphOp {
			u := update
			u.ID = "e1.9"
			return u
		}()}}, true, "quarantine"},
		// An existing task whose description has no Deliverable and Acceptance
		// lines has no prior contract to grade the update against.
		{"update of a task with no projectable prior contract", designGraphPlan{Ops: []designGraphOp{func() designGraphOp {
			u := update
			u.ID = "e1.4"
			return u
		}()}}, true, "quarantine"},
		{"dependency on a task missing from the tree", designGraphPlan{Ops: []designGraphOp{dependOn("e1.9", obligation)}}, true, "quarantine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scopeDesignShapeRoute(tc.plan, tree, specs, tc.require)
			if got != tc.want {
				t.Fatalf("shape routed to %s, want %s", got, tc.want)
			}
		})
	}
}

// scopeDesignShapeRoute is where a plan goes: the submission checks
// (designGraphCheckForm and, for spec edits, the committed-spec projection
// that designFixSpecCheck runs), then ScopeGraphPrepare's own route.
func scopeDesignShapeRoute(p designGraphPlan, tree gateTree, specs scopeDesignSpecTree, require bool) string {
	if designGraphCheckForm(p, require) != nil {
		return "refused"
	}
	for _, edit := range p.SpecEdits {
		if _, err := scopeDesignSpecDiff(specs.Head, edit, specs); err != nil {
			return "refused"
		}
	}
	if designGraphCheckPlan(p, tree, require) != nil {
		return "quarantine"
	}
	in := graphScopeRequest("probe", "Play the film.", specs.Head, scopedTrackerBaseline(tree), p, scopeGraphProjection{Tree: tree, Specs: specs})
	switch {
	case len(in.UnresolvedIDs) != 0:
		return "quarantine"
	case len(in.Next) == 0:
		return "empty"
	}
	if _, err := packScopeGrade(in); err != nil {
		return "quarantine"
	}
	return "offers"
}
