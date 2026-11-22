package superauto

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// LocalDesignInput admits one cursor-selected level. The root labels the whole
// tree; LocalEpicID alone owns the children filed during this pass. A fresh Sub
// instance owns all local outputs and retry budgets on every admission.
type LocalDesignInput struct {
	TreeRootID          string        `json:"treeRootId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	LocalEpicID         string        `json:"localEpicId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	LocalSpecPath       string        `json:"localSpecPath" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	LocalDepth          int           `json:"localDepth"`
	Goal                string        `json:"goal"`
	RootSpec            wf.Ref[Spec]  `json:"rootSpec"`
	AncestorSpecs       []string      `json:"ancestorSpecs"`
	SiblingSpecs        []string      `json:"siblingSpecs"`
	Run                 wf.Ref[RunMD] `json:"run"`
	Options             Options       `json:"options"`
	IntegrationWorktree string        `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
}

type LocalDesignResult struct {
	EpicID   string       `json:"localEpicId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Spec     wf.Ref[Spec] `json:"spec"`
	Complete bool         `json:"complete"`
}

type LocalDesignComplete struct{}
type LocalDesignStopped struct{}

// LocalDesignUnfinished ends a level whose spec, abstractions or decomposition
// agent spent its attempts or, in an autonomous run, reported blocked
// (LocalAgentBlocked): nothing of the level can be built on, but nothing
// in the environment failed. The parent sets the level aside in an autonomous
// run (DescendSpent) and stops for the person in an attended one.
type LocalDesignUnfinished struct{}

// LocalAgentBlocked tells what a Blocked failure at one of the level's three
// agents (LocalBrainstorm, LocalKeyAbs, LocalDecompose) was: the agent's own
// blocked report, or a write on the agent's edge that did not land. The
// class is shared with the edge's git commit, sync and dump.
type LocalAgentBlocked struct{}

// The routes out of LocalAgentBlocked.
const (
	localBlockedFault      = "write-fault"
	localBlockedUnfinished = "unfinished"
	localBlockedAttended   = "attended"
)

// Cursor selection and scope admission stay in the parent. This is the typed
// boundary the tripwire policy can gate before entering the local S1 Sub.
type localDesignSelection struct {
	Status   descendStatus    `json:"status"`
	Next     string           `json:"next"`
	Tripwire bool             `json:"tripwire"`
	Depth    int              `json:"depth"`
	Count    int              `json:"count"`
	Local    LocalDesignInput `json:"local"`
}

// Keep the cursor as the durable traversal owner, then read the selected bead's
// payload and the complete root-scoped tree for ancestry/sibling references.
const localCursorScript = `set -e
line=$(DESCEND_CURSOR_EXCLUDE="${3:-}" bash "$1" "$2")
printf '%s\n' "$line"
next=$(printf '%s\n' "$line" | awk '{print $2}')
if [ "$next" != none ]; then
 bd show "$next" --json
fi`

func readLocalSelection(stdout string, in DesignInput, root string, rootSpec wf.Ref[Spec], tree []bd.Issue) (localDesignSelection, error) {
	line, payload, _ := strings.Cut(stdout, "\n")
	var next, tripwire string
	o := localDesignSelection{}
	if n, err := fmt.Sscanf(line, "next: %s · depth: %d · count: %d · tripwire: %s", &next, &o.Depth, &o.Count, &tripwire); err != nil || n != 4 {
		return o, fmt.Errorf("invalid descent cursor output %q", line)
	}
	o.Tripwire = tripwire == "fire"
	if tripwire != "none" && tripwire != "fire" {
		return o, fmt.Errorf("invalid tripwire %q", tripwire)
	}
	if next == "none" {
		o.Status = descendDone
		return o, nil
	}
	var selected []struct {
		ID          string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(payload), &selected); err != nil {
		return o, err
	}
	if len(selected) != 1 || selected[0].ID != next || o.Depth < 1 {
		return o, fmt.Errorf("invalid selected local epic %q", next)
	}
	o.Status, o.Next = descendMore, next
	specFor := func(id string) string {
		if id == root {
			return rootSpec.Path
		}
		return filepath.Join(filepath.Dir(rootSpec.Path), id+"-design.md")
	}
	local := LocalDesignInput{TreeRootID: root, LocalEpicID: next, LocalSpecPath: specFor(next), LocalDepth: o.Depth,
		Goal: selected[0].Description, RootSpec: rootSpec, Run: in.Run, Options: in.Options, IntegrationWorktree: in.IntegrationWorktree}
	byID := map[string]bd.Issue{}
	for _, x := range tree {
		byID[x.ID] = x
	}
	issue, ok := byID[next]
	if !ok || next == root || issue.Type != "epic" || issue.Status == bd.Closed ||
		!containsLabel(issue.Labels, "sp:"+root) || !containsLabel(issue.Labels, "sp:needs-design") {
		return o, fmt.Errorf("ineligible selected local epic %q", next)
	}
	parent := issue.Parent
	seen := map[string]bool{next: true}
	for parent != "" {
		if seen[parent] {
			return o, fmt.Errorf("cycle in local ancestry at %s", parent)
		}
		seen[parent] = true
		local.AncestorSpecs = append([]string{specFor(parent)}, local.AncestorSpecs...)
		if parent == root {
			break
		}
		parent = byID[parent].Parent
	}
	if parent != root {
		return o, fmt.Errorf("local epic %q is not descended from root %q", next, root)
	}
	for _, x := range tree {
		if x.ID != next && x.Parent == byID[next].Parent && x.Type == "epic" && !containsLabel(x.Labels, "sp:needs-design") {
			local.SiblingSpecs = append(local.SiblingSpecs, specFor(x.ID))
		}
	}
	o.Local = local
	return o, nil
}

func containsLabel(labels []string, want string) bool {
	for _, x := range labels {
		if x == want {
			return true
		}
	}
	return false
}

// localAbsSyncScript replaces just this spec's digest entry in the tree root.
// It preserves all other root text and digests, and fails before completion if
// the abstraction section cannot be read or the tracker write fails.
const localAbsSyncScript = `set -e
grep -q '^## Key abstractions' "$1"
section=$(awk '/^## Key abstractions/ { section=1; next } /^## / { if(section) exit } section && /^ *Digest:/ { digest=1; next } digest && /^ *` + "```" + `/ { exit } digest { print }' "$1")
old=$(bd show "$2" --json | jq -er '.[0].description')
updated=$(OLD="$old" SECTION="$section" ID="$3" awk 'BEGIN {
 n=split(ENVIRON["OLD"],a,"\n"); start="<!-- key-abstractions digest: begin -->"; stop="<!-- key-abstractions digest: end -->"
 localStart="<!-- local-key-abstractions: " ENVIRON["ID"] " begin -->"; localStop="<!-- local-key-abstractions: " ENVIRON["ID"] " end -->"
 hasBlock=0; for(i=1;i<=n;i++) if(a[i]==start) hasBlock=1
 entry=localStart "\n" ENVIRON["SECTION"] "\n" localStop
 skip=0; inserted=0
 for(i=1;i<=n;i++) {
  if(a[i]==localStart) skip=1
  if(a[i]==localStop) { skip=0; continue }
  if(skip) continue
  if(a[i]==stop) print entry
  print a[i]
  if(!hasBlock && a[i]=="## Global Constraints") { print start; print entry; print stop; inserted=1 }
 }
 if(!hasBlock && !inserted) { print ""; print "## Global Constraints"; print start; print entry; print stop }
}')
printf '%s' "$updated" | bd update "$2" --body-file -`

func localDesign() wf.Child[LocalDesignInput, LocalDesignResult] {
	return buildLocalDesign(graphGate)
}

// buildLocalDesign builds the local child over the given graph-gate rules
// (a mutation test lifts no-progress).
// Production passes graphGate; the rules are not part of the definition's
// hash, so only the 2b descent mutation test passes anything else.
func buildLocalDesign(gate func(gateTree) []gateFinding) wf.Child[LocalDesignInput, LocalDesignResult] {
	d := wf.New("design-local-s1")
	limitsOf := declareLeafSizeParams(d)
	type LocalLeafSizeLimits struct{}
	sizeLimits := wf.NewCompute[LocalLeafSizeLimits](d, func(c wf.Ctx) (sizeLimitsOutput, error) { l, err := limitsOf(c); return sizeLimitsValue(l), err })
	promotionEnums(d)
	repairRound := d.Counter("localRepairRound")
	depthP := d.Param(DepthParam)
	type (
		LocalBrainstorm     struct{}
		LocalKeyAbs         struct{}
		LocalDecompose      struct{}
		LocalPromoReview    struct{}
		LocalRepair         struct{}
		LocalStepBack       struct{}
		LocalPromoPark      struct{}
		LocalPromoRoundOpen struct{}
		LocalPromote        struct{}
		LocalClear          struct{}
	)
	brainstorm := wf.NewAgent[LocalBrainstorm, brainstormOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	sizeLimits.ThenTo(brainstorm, "leaf limits resolved")
	spec := wf.NewArtifact[Spec](brainstorm, "local-spec", "{localSpecPath}")
	keyabs := wf.NewAgent[LocalKeyAbs, keyAbsOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	decompose := wf.NewAgent[LocalDecompose, designPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	promo := wf.NewAgent[LocalPromoReview, promoOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	promoTree := shell.Observe(shell.Run("bash", "-c", localPromotionTreeScript, "graph-gate-tree", "{treeRootId}", "{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}", "{localEpicId}").In("{workdir}"))
	promote := wf.NewCompute[LocalPromote](d, func(c wf.Ctx) (applyOut, error) {
		tree, err := readGateTree(c, promoTree)
		if err != nil {
			return applyOut{}, err
		}
		limits, err := limitsOf(c)
		if err != nil {
			return applyOut{}, err
		}
		review := wf.OutputOf(c, promo)
		o, err := admittedPromotionDecision(review, tree, wf.InputOf[LocalDesignInput](c).LocalEpicID, limits, wf.InputOf[LocalDesignInput](c).Options.RequireObligation)
		if err != nil {
			return applyOut{}, err
		}
		return o, nil
	})
	promote.Observes(promoTree)
	clear := wf.NewCompute[LocalClear](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[LocalDesignComplete](d, wf.Success)
	stopped := wf.NewTerminal[LocalDesignStopped](d, wf.Stopped)
	// A failed (or unavailable) edge effect, or a blocked step with no route of
	// its own, stops the local design.
	d.OnFailure(wf.Blocked, stopped)
	// As at the root: no gate of this level stops it on a refusal. The gap is
	// recorded in the level's promotion ledger.
	localGateRoute := newGateRoute(d, "{localEpicId}", localPromoLedgerPath, "localGateLedgerEntries", stopped)
	localGateRoute.RequireObligation = func(c wf.Ctx) bool { return wf.InputOf[LocalDesignInput](c).Options.RequireObligation }
	localGateRoute.runtimeIdentity = func(c wf.Ctx) (level, instance string) {
		return wf.InputOf[LocalDesignInput](c).LocalEpicID, ""
	}
	wf.Consumes(done, spec)
	wf.Yield(done, func(c wf.Ctx) LocalDesignResult {
		return LocalDesignResult{EpicID: wf.InputOf[LocalDesignInput](c).LocalEpicID, Spec: wf.RefOf(c, spec), Complete: true}
	})
	wf.Yield(stopped, func(c wf.Ctx) LocalDesignResult {
		return LocalDesignResult{EpicID: wf.InputOf[LocalDesignInput](c).LocalEpicID}
	})
	unfinished := wf.NewTerminal[LocalDesignUnfinished](d, wf.Stopped)
	wf.Yield(unfinished, func(c wf.Ctx) LocalDesignResult {
		return LocalDesignResult{EpicID: wf.InputOf[LocalDesignInput](c).LocalEpicID}
	})
	// A Blocked failure at one of the level's three agents. A write on the
	// agent's own edge that did not land (effectFault, either engine wording)
	// is the environment's: the level stops and nothing is recorded. The
	// agent's own blocked report leaves the level unfinished, as its spent
	// attempts do, and the parent sets it aside in an autonomous run; with a
	// person present the level stops as it did.
	agentBlocked := wf.NewCompute[LocalAgentBlocked](d, func(c wf.Ctx) (string, error) {
		switch {
		case effectFault(c) != "":
			return localBlockedFault, nil
		case wf.InputOf[LocalDesignInput](c).Options.Autonomous:
			return localBlockedUnfinished, nil
		}
		return localBlockedAttended, nil
	})
	agentBlocked.RouteCases(wf.Cases(func(r string) string { return r }, wf.NewEnum(d, "local-agent-blocked", localBlockedFault, localBlockedUnfinished, localBlockedAttended),
		wf.On(localBlockedFault, agentBlocked.To(stopped, "a local design agent's edge: "+effectFaultLabel).Ends(endsEnvironment)),
		wf.On(localBlockedUnfinished, agentBlocked.To(unfinished, "a local design agent reported blocked: the level is unfinished")),
		wf.On(localBlockedAttended, agentBlocked.To(stopped, "a local design agent reported blocked and a person is present: stop for the person").Ends(wf.Stopped, endsHuman))))
	const agentBlockedLabel = "blocked, or a write on its edge did not land"
	// A promotion review that cannot be had promotes nothing, as at the root.
	promoSpent := newStepSpent[LocalPromoReviewSpent](d, "LocalPromoReview", localGateRoute,
		func(c wf.Ctx) bool { return wf.InputOf[LocalDesignInput](c).Options.Autonomous }, handBackSpent, func(c wf.Ctx) string {
			return "the children of " + wf.InputOf[LocalDesignInput](c).LocalEpicID + " were not reviewed for promotion, so none was promoted and the level goes on as decomposed"
		})
	brainstorm.Spec(tieredPromptFile(stateOf(d, "LocalBrainstorm"), SkillPrompt("super-design/descend-prompt.md"), wf.ChildInput(), wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("REPO_ROOT", "{workdir}"), networkInput), wf.Attempts(2, brainstorm.To(unfinished, "local brainstorm failed")).
		OnClass(wf.Blocked, brainstorm.To(agentBlocked, "local brainstorm "+agentBlockedLabel)))
	brainstorm.Then(brainstorm.To(keyabs, "local spec committed").With(git.Commit(wf.KeyOf("local-spec", "{localEpicId}"), "{integrationWorktree}", "{localEpicId}: local design", "{localSpecPath}")))
	keyabs.Spec(tieredPromptFile(stateOf(d, "LocalKeyAbs"), SkillPrompt("super-design/key-abstractions-prompt.md"), wf.ChildInput(), spec,
		wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("DISTILLATE_PATH", "{assets}/super-design/design-distillate.md"), wf.Bound("REPO_ROOT", "{workdir}"), wf.Bound("KEY_ABSTRACTIONS_SO_FAR", "Read rootSpec, ancestorSpecs and siblingSpecs from the local input; ancestors are the frame."), wf.Bound("spec name", "{localEpicId}")), wf.Attempts(2, keyabs.To(unfinished, "local abstractions failed")).
		OnClass(wf.Blocked, keyabs.To(agentBlocked, "local abstractions "+agentBlockedLabel)), wf.Checkf("section-heading", func(o keyAbsOut, _ wf.Ctx) error {
		if !strings.HasPrefix(strings.TrimSpace(o.Section), keyAbsHeading) {
			return fmt.Errorf("missing key abstractions heading")
		}
		return nil
	}).Accepts(keyAbsOut{Section: keyAbsHeading + "\nA single responsibility."}).Refuses(keyAbsOut{}, "missing key abstractions heading"))
	type LocalDecomposeBaseline struct{}
	decomposeBaseline := trackerBaselineOf[LocalDecomposeBaseline](d, func(c wf.Ctx) string {
		in := wf.InputOf[LocalDesignInput](c)
		if !in.Options.RequireObligation {
			return ""
		}
		return in.TreeRootID
	}, "{treeRootId}")
	decomposeBaseline.ThenTo(decompose, "local decomposition baseline read")
	decomposeBaseline.Retry(wf.Attempts(1, decomposeBaseline.To(stopped, "cannot read the local tree before decomposition")))
	absEffects := []wf.Effect{
		shell.Effect(wf.KeyOf("local-abs-apply", "{localEpicId}"), shell.Run("bash", "-c", keyAbsApplyScript, "apply", "{localSpecPath}").WithStdin("{keyAbstractions}").In("{workdir}")),
		git.Commit(wf.KeyOf("local-abs-commit", "{localEpicId}"), "{integrationWorktree}", "{localEpicId}: key abstractions", "{localSpecPath}"),
		shell.Effect(wf.KeyOf("local-abs-sync", "{localEpicId}"), shell.Run("bash", "-c", localAbsSyncScript, "sync", "{localSpecPath}", "{treeRootId}", "{localEpicId}").In("{workdir}")),
	}
	absNext := keyabs.To(decompose, "local abstractions applied synced and committed").With(absEffects...)
	absMode := keyabs.To(decomposeBaseline, "local abstractions applied before tracker baseline").With(absEffects...)
	keyabs.Route(func(_ keyAbsOut, c wf.Ctx) wf.Edge[LocalKeyAbs] {
		if wf.InputOf[LocalDesignInput](c).Options.RequireObligation {
			return absMode
		}
		return absNext
	}, absNext, absMode)
	inputs := func() []wf.Input {
		return []wf.Input{wf.ChildInput(), spec, leafFilesInput, leafCriteriaInput, leafInterfacesInput, wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("ROOT_EPIC_TITLE", "{localEpicId}"), wf.Bound("GRAPH_SHAPE_SCRIPT", "{assets}/super-design/scripts/graph-shape"), wf.Bound("EDGE_RULES_PATH", "{assets}/super-design/edge-rules.md"), networkInput, environmentInput}
	}
	// The graph gate over the whole tree (graphgate.go): a local level is
	// where a promoted task re-decomposes into a copy of itself (hermes-ds 2b).
	localGate := graphGateCheckWith(gate, func(designPlan) string { return "{treeRootId}" }, func(p designPlan, _ wf.Ctx) []WorkItem { return p.Items }, admittedDecomposeExample(), trackerAdmission(
		func(p designPlan) ([]WorkItem, []graphEdge) { return p.Items, p.Edges },
		func(c wf.Ctx) bool { return wf.InputOf[LocalDesignInput](c).Options.RequireObligation },
		func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, decomposeBaseline) },
		func(_ designPlan, c wf.Ctx) string { return wf.InputOf[LocalDesignInput](c).LocalEpicID }))
	decompose.Spec(tieredPromptFile(stateOf(d, "LocalDecompose"), SkillPrompt("super-design/decompose-prompt.md"), inputs()...), wf.Attempts(2, decompose.To(unfinished, "local decomposition failed")).
		OnClass(wf.Blocked, decompose.To(agentBlocked, "local decomposition "+agentBlockedLabel)), decompositionSizeCheck(func(designPlan) string { return "{treeRootId}" }, "{localEpicId}"), localGate)
	localTreePath := inRecords("{localEpicId}-tree.json")
	dump := func(key wf.Key) wf.Effect {
		return shell.Effect(key, shell.RunWith("bash", "-c", treeDumpScript, "local-tree-dump", wf.Template("sp:{treeRootId}"), wf.PathText(localTreePath)).InTemplate(wf.Template("{workdir}")))
	}
	treeNext := decompose.To(promo, "local tree filed").With(dump(wf.KeyWith("local-tree", wf.Template("{localEpicId}"), "initial")))
	localIssue := designIssueIn("{localEpicId}", "{work.title}", "{work.description}", "sp:{treeRootId}")
	localIssue.RootLabel = "sp:{treeRootId}"
	decompose.Route(func(designPlan, wf.Ctx) wf.Edge[LocalDecompose] { return treeNext }, treeNext.With(bd.Create(bd.IssueKey("sp:{treeRootId}", "{work.title}"), localIssue)))
	promo.Spec(tieredPromptFile(stateOf(d, "LocalPromoReview"), SkillPrompt("super-design/promotion-reviewer-prompt.md"), wf.ChildInput(), spec, leafFilesInput, leafCriteriaInput, leafInterfacesInput,
		wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("spec name", "{localEpicId}"), wf.Bound("for each child task", "Read "+localTreePath+"; judge only direct children of {localEpicId}, with their dependency ids"), wf.Bound("chain of ## Goal sections", "Read ancestorSpecs and rootSpec in the local input"), wf.Bound("specs of already-designed siblings", "Read siblingSpecs in the local input")), spentRetry(promo.To, promoSpent.State(), "local promotion review failed", "local promotion review blocked: nothing is promoted, the gap recorded"), promotionStatusCheck, promotionGateCheckWithLimits("{treeRootId}", limitsOf, "{localEpicId}"))

	// As at the root: a fix round's edge out dumps the tree; its review was
	// written into this level's promotion ledger on the way in
	// (LocalPromoRoundOpen); repairs and step-backs share the round counter.
	fixRound := func(disposition string) (func(o designPlan, c wf.Ctx) []wf.Effect, []wf.Effect) {
		return func(o designPlan, c wf.Ctx) []wf.Effect {
			local := wf.InputOf[LocalDesignInput](c).LocalEpicID
			var effs []wf.Effect
			if disposition == ledgerSteppedBak {
				effs = stepBackEffects(local, local, c.Count(repairRound)+1, o)
			}
			return append(effs, dump(wf.KeyOf("local-tree-repair", local, fmt.Sprint(c.Count(repairRound)))))
		}, append(stepBackDeclared(disposition, "{localEpicId}", "{localEpicId}"), dump(wf.KeyOf("local-tree-repair", "{localEpicId}", "{round}")))
	}
	// Exhaustion parks, as at the root: the last review's open findings go to
	// the ledger and its verdicts are applied.
	park := wf.NewCompute[LocalPromoPark](d, func(c wf.Ctx) (promoStopOut, error) {
		return promoStopOut{Issues: wf.OutputOf(c, promo).requiredIssues(wf.InputOf[LocalDesignInput](c).Options.RequireObligation)}, nil
	})
	// As at the root: the review is recorded in this level's ledger on the
	// way into the fix round, so the first repair has the ledger it reads.
	requiresLocalObligation := func(c wf.Ctx) bool { return wf.InputOf[LocalDesignInput](c).Options.RequireObligation }
	open := wf.NewCompute[LocalPromoRoundOpen](d, func(c wf.Ctx) (promoRoundOut, error) {
		o := promoRoundOut{Issues: wf.OutputOf(c, promo).requiredIssues(requiresLocalObligation(c)), StepBack: fixDepthOf(c, depthP).Step(c.Count(repairRound)) == fixStepBack}
		if requiresLocalObligation(c) {
			t, err := readGateTree(c, promoTree)
			if err != nil {
				return promoRoundOut{}, err
			}
			o.Baseline = snapshotTracker(t)
		}
		return o, nil
	}).Observes(promoTree)
	open.Retry(wf.Attempts(1, open.To(stopped, "local promotion repair baseline unavailable")).OnClass(wf.Unavailable, open.To(stopped, "local promotion repair baseline unavailable")))
	localRepairGate := graphGateCheckWith(gate, func(designPlan) string { return "{treeRootId}" }, nil, admittedDecomposeExample(), trackerAdmission(
		func(p designPlan) ([]WorkItem, []graphEdge) { return p.Items, p.Edges }, requiresLocalObligation,
		func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, open).Baseline },
		func(_ designPlan, c wf.Ctx) string { return wf.InputOf[LocalDesignInput](c).LocalEpicID }))
	// As at the root: a fix round that is refused twice or blocked returns
	// its gate lines to the next round, or parks with the gap recorded.
	repairSpent := gateSpentState[LocalRepairSpent](gate, d, "{treeRootId}", localGateRoute.withBack(open, func(c wf.Ctx) bool {
		return fixDepthOf(c, depthP).Step(c.Count(repairRound)+1) != fixPark
	}, repairRound.Inc()), park, "LocalRepairSpent", func(c wf.Ctx, t gateTree) error {
		if !requiresLocalObligation(c) {
			return nil
		}
		return checkTrackerAdmission(wf.ComputedOf(c, open).Baseline, t, wf.InputOf[LocalDesignInput](c).LocalEpicID, nil, nil)
	})
	repairDump, repairDeclared := fixRound(ledgerRepaired)
	repair := repairState[LocalRepair](d, "LocalRepair", promo, repairSpent, repairRound, inputs(),
		"Repair only the preceding promotion review ISSUES. Adopt all existing local children by title and spec; never duplicate or create a sweep."+promoLedgerRead(localPromoLedgerPath)+gateLinesRead,
		"local repair failed", "local issues repaired: fresh review", repairDump, repairDeclared,
		decompositionSizeCheck(func(designPlan) string { return "{treeRootId}" }, "{localEpicId}"), localRepairGate)
	stepBackDump, stepBackDeclared := fixRound(ledgerSteppedBak)
	stepBack := repairState[LocalStepBack](d, "LocalStepBack", promo, repairSpent, repairRound, inputs(),
		promoStepBackMode("{localEpicId}", localPromoLedgerPath),
		"local step-back failed", "local step-back: fresh review", stepBackDump, stepBackDeclared,
		decompositionSizeCheck(func(designPlan) string { return "{treeRootId}" }, "{localEpicId}"), localRepairGate)
	parked := park.To(promote, "local "+promoIssuesParkedLabel)
	park.Route(func(o promoStopOut, c wf.Ctx) wf.Edge[LocalPromoPark] {
		return parked.With(promoLedgerEffect(wf.InputOf[LocalDesignInput](c).LocalEpicID, localPromoLedgerPath, c.Count(repairRound)+1, ledgerParked, o.Issues))
	}, parked.With(promoLedgerDeclared("{localEpicId}", localPromoLedgerPath)))
	openRepair := open.To(repair, "ISSUES: repair before fresh review")
	openStepBack := open.To(stepBack, "ISSUES at the cycle's step-back round: regenerate the decomposition")
	open.Route(func(o promoRoundOut, c wf.Ctx) wf.Edge[LocalPromoRoundOpen] {
		local := wf.InputOf[LocalDesignInput](c).LocalEpicID
		if o.StepBack {
			return openStepBack.With(promoLedgerEffect(local, localPromoLedgerPath, c.Count(repairRound)+1, ledgerSteppedBak, o.Issues))
		}
		return openRepair.With(promoLedgerEffect(local, localPromoLedgerPath, c.Count(repairRound)+1, ledgerRepaired, o.Issues))
	}, openRepair.With(promoLedgerDeclared("{localEpicId}", localPromoLedgerPath)), openStepBack.With(promoLedgerDeclared("{localEpicId}", localPromoLedgerPath)))
	wf.MaxVisits(wf.Const(maxFixRounds), open.To(park, "local "+promoIssuesParkedLabel))
	toOpen := promo.To(open, "ISSUES: record the review in the promotion ledger, then the fix round")
	toPark := promo.To(park, "local "+promoIssuesParkedLabel)
	onward := promo.To(promote, "local verdicts complete")
	addAdvisory := func(edge wf.Edge[LocalPromoReview], o promoOut, c wf.Ctx) wf.Edge[LocalPromoReview] {
		if rows := o.advisoryIssues(wf.InputOf[LocalDesignInput](c).Options.RequireObligation); len(rows) != 0 {
			return edge.With(promoLedgerEffect(wf.InputOf[LocalDesignInput](c).LocalEpicID, localPromoLedgerPath, c.Count(repairRound)+1, "advisory", rows))
		}
		return edge
	}
	promo.Route(func(o promoOut, c wf.Ctx) wf.Edge[LocalPromoReview] {
		if o.Status == promoComplete || len(o.requiredIssues(wf.InputOf[LocalDesignInput](c).Options.RequireObligation)) == 0 && wf.InputOf[LocalDesignInput](c).Options.RequireObligation {
			return addAdvisory(onward, o, c)
		}
		if fixDepthOf(c, depthP).Step(c.Count(repairRound)) == fixPark {
			return addAdvisory(toPark, o, c)
		}
		return addAdvisory(toOpen, o, c)
	}, onward, toOpen, toPark,
		onward.With(promoLedgerDeclared("{localEpicId}", localPromoLedgerPath)),
		toOpen.With(promoLedgerDeclared("{localEpicId}", localPromoLedgerPath)),
		toPark.With(promoLedgerDeclared("{localEpicId}", localPromoLedgerPath)))

	// Backstops far past any depth's schedule; they park too.
	wf.MaxVisits(wf.Const(maxFixRounds), repair.To(park, "local "+promoIssuesParkedLabel))
	wf.MaxVisits(wf.Const(MaxFixDepthCycles), stepBack.To(park, "local "+promoIssuesParkedLabel))
	wf.MaxVisits(wf.Const(maxFixRounds+1), promo.To(park, "local "+promoIssuesParkedLabel))
	promoteChecked := graphGateRouted[LocalPromoteGated, LocalPromoteGateRepair, LocalPromoteGateSpent](gate, d, "{treeRootId}", clear, localGateRoute.withBack(open, func(c wf.Ctx) bool {
		return fixDepthOf(c, depthP).Step(c.Count(repairRound)) != fixPark
	}))
	promoSpent.goesOn(clear, "local promotion review unavailable: nothing promoted, the gap recorded in the level's ledger", nil)
	promote.Retry(wf.Attempts(1, promote.To(stopped, "local promotions not applied")).
		OnClass(wf.Blocked, promote.To(trackerRepairRouted[LocalPromoteTrackerRefused, LocalPromoteTrackerRepair, LocalPromoteTrackerSpent](d, "{treeRootId}", promote, promoteChecked, localGateRoute), TrackerRefusedLabel)))
	clear.Retry(wf.Attempts(1, clear.To(stopped, "local marker not cleared")).
		OnClass(wf.Blocked, clear.To(trackerRepair[LocalClearTrackerRefused, LocalClearTrackerRepair](d, "{treeRootId}", clear, stopped), TrackerRefusedLabel)))
	promoteBase := promote.To(promoteChecked, "local promotions applied")
	promotion := func(id string, depth, order int) wf.Effect {
		return shell.Effect(wf.KeyWith("local-promote", wf.Template("{localEpicId}"), id), shell.Run("bd", "update", id, "-t", "epic", "--set-metadata", fmt.Sprintf("sp_depth=%d", depth), "--set-metadata", fmt.Sprintf("sp_order=%d", order), "--add-label", "sp:needs-design").InTemplate(wf.Template("{workdir}")))
	}
	promote.Route(func(o applyOut, c wf.Ctx) wf.Edge[LocalPromote] {
		effects := sizeCorrectionEffects(o)
		for i, id := range o.Promoted {
			effects = append(effects, promotion(id, wf.InputOf[LocalDesignInput](c).LocalDepth+1, i+1))
		}
		if len(o.Withheld) > 0 {
			effects = append(effects, promoWithheldEffect(wf.InputOf[LocalDesignInput](c).LocalEpicID, localPromoLedgerPath, c.Count(repairRound)+1, o.Withheld))
		}
		return promoteBase.With(effects...)
	}, promoteBase.With(bd.SetMetadata(wf.KeyOf("promotion-size", "{id}", "{size}"), "{id}", map[string]string{metaSize: "{size}"}), promotion("{id}", 2, 1)),
		promoteBase.With(bd.SetMetadata(wf.KeyOf("promotion-size", "{id}", "{size}"), "{id}", map[string]string{metaSize: "{size}"}), promotion("{id}", 2, 1), promoWithheldDeclared("{localEpicId}", localPromoLedgerPath)))
	clear.Then(clear.To(done, "clear completed local marker last").With(shell.Effect(wf.KeyOf("local-designed", "{localEpicId}"), shell.Run("bd", "update", "{localEpicId}", "--remove-label", "sp:needs-design").In("{workdir}"))))
	return wf.Typed[LocalDesignInput, LocalDesignResult](d)
}
