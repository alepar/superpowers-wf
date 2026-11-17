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
line=$(bash "$1" "$2")
printf '%s\n' "$line"
next=$(printf '%s\n' "$line" | awk '{print $2}')
if [ "$next" != none ]; then
 bd show "$next" --json
fi`

// descendDepthCap is the deepest sp_depth a promotion may reach (plan E3).
// hermes-ds 2b descended five levels with no progress; the deepest real tree
// so far is three. A promotion past it is declined: the bead stays a task and
// the decision is recorded as degraded in the design scope history.
const descendDepthCap = 4

// depthCapRecord is the design scope record of promotions declined at the cap.
type depthCapRecord struct {
	Degraded bool     `json:"degraded"`
	Cause    string   `json:"cause"`
	Epic     string   `json:"epic" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Declined []string `json:"declined"`
}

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
bd update "$2" --description "$updated"`

func localDesign() wf.Child[LocalDesignInput, LocalDesignResult] {
	return buildLocalDesign(graphGate, descendDepthCap)
}

// buildLocalDesign builds the local child over the given graph-gate rules
// and descent depth cap (a mutation test lifts both).
// Production passes graphGate; the rules are not part of the definition's
// hash, so only the 2b descent mutation test passes anything else.
func buildLocalDesign(gate func(gateTree) []gateFinding, depthCap int) wf.Child[LocalDesignInput, LocalDesignResult] {
	d := wf.New("design-local-s1")
	limitsOf := declareLeafSizeParams(d)
	type LocalLeafSizeLimits struct{}
	sizeLimits := wf.NewCompute[LocalLeafSizeLimits, sizeLimitsOutput](d, func(c wf.Ctx) (sizeLimitsOutput, error) { l, err := limitsOf(c); return sizeLimitsValue(l), err })
	promotionEnums(d)
	repairRound := d.Counter("localRepairRound")
	type (
		LocalBrainstorm  struct{}
		LocalKeyAbs      struct{}
		LocalDecompose   struct{}
		LocalPromoReview struct{}
		LocalRepair      struct{}
		LocalPromote     struct{}
		LocalClear       struct{}
	)
	brainstorm := wf.NewAgent[LocalBrainstorm, brainstormOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	sizeLimits.Then(sizeLimits.To(brainstorm, "leaf limits resolved"))
	spec := wf.NewArtifact[Spec](brainstorm, "local-spec", "{localSpecPath}")
	keyabs := wf.NewAgent[LocalKeyAbs, keyAbsOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	decompose := wf.NewAgent[LocalDecompose, designPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	promo := wf.NewAgent[LocalPromoReview, promoOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	promoTree := shell.Observe(shell.Run("bash", "-c", localPromotionTreeScript, "graph-gate-tree", "{treeRootId}", "{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}", "{localEpicId}").In("{workdir}"))
	promote := wf.NewCompute[LocalPromote, applyOut](d, func(c wf.Ctx) (applyOut, error) {
		tree, err := readGateTree(c, promoTree)
		if err != nil {
			return applyOut{}, err
		}
		limits, err := limitsOf(c)
		if err != nil {
			return applyOut{}, err
		}
		o, err := sizedPromotionDecision(wf.OutputOf(c, promo), tree, wf.InputOf[LocalDesignInput](c).LocalEpicID, limits)
		if err != nil {
			return applyOut{}, err
		}
		if wf.InputOf[LocalDesignInput](c).LocalDepth+1 > depthCap {
			o.Capped = o.Promoted
			o.Promoted = nil
			return o, nil
		}
		return o, nil
	})
	promote.Observes(promoTree)
	clear := wf.NewCompute[LocalClear, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[LocalDesignComplete](d, wf.Success)
	stopped := wf.NewTerminal[LocalDesignStopped](d, wf.Stopped)
	// A failed (or unavailable) edge effect, or a blocked step with no route of
	// its own, stops the local design.
	d.OnFailure(wf.Blocked, stopped)
	wf.Consumes(done, spec)
	wf.Yield(done, func(c wf.Ctx) LocalDesignResult {
		return LocalDesignResult{EpicID: wf.InputOf[LocalDesignInput](c).LocalEpicID, Spec: wf.RefOf(c, spec), Complete: true}
	})
	wf.Yield(stopped, func(c wf.Ctx) LocalDesignResult {
		return LocalDesignResult{EpicID: wf.InputOf[LocalDesignInput](c).LocalEpicID}
	})
	brainstorm.Spec(tieredPromptFile(stateOf(d, "LocalBrainstorm"), SkillPrompt("super-design/descend-prompt.md"), wf.ChildInput(), wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("REPO_ROOT", "{workdir}"), networkInput), wf.Retry[LocalBrainstorm](wf.Const(2), brainstorm.To(stopped, "local brainstorm failed")))
	brainNext := brainstorm.To(keyabs, "local spec committed").With(git.Commit(wf.KeyOf("local-spec", "{localEpicId}"), "{integrationWorktree}", "{localEpicId}: local design", "{localSpecPath}"))
	brainstorm.Then(brainNext)
	keyabs.Spec(tieredPromptFile(stateOf(d, "LocalKeyAbs"), SkillPrompt("super-design/key-abstractions-prompt.md"), wf.ChildInput(), spec,
		wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("DISTILLATE_PATH", "{assets}/super-design/design-distillate.md"), wf.Bound("REPO_ROOT", "{workdir}"), wf.Bound("KEY_ABSTRACTIONS_SO_FAR", "Read rootSpec, ancestorSpecs and siblingSpecs from the local input; ancestors are the frame."), wf.Bound("spec name", "{localEpicId}")), wf.Retry[LocalKeyAbs](wf.Const(2), keyabs.To(stopped, "local abstractions failed")), wf.Checkf("section-heading", func(o keyAbsOut, _ wf.Ctx) error {
		if !strings.HasPrefix(strings.TrimSpace(o.Section), keyAbsHeading) {
			return fmt.Errorf("missing key abstractions heading")
		}
		return nil
	}).Accepts(keyAbsOut{Section: keyAbsHeading + "\nA single responsibility."}).Refuses(keyAbsOut{}, "missing key abstractions heading"))
	absNext := keyabs.To(decompose, "local abstractions applied synced and committed").With(
		shell.Effect(wf.KeyOf("local-abs-apply", "{localEpicId}"), shell.Run("bash", "-c", keyAbsApplyScript, "apply", "{localSpecPath}").WithStdin("{keyAbstractions}").In("{workdir}")),
		git.Commit(wf.KeyOf("local-abs-commit", "{localEpicId}"), "{integrationWorktree}", "{localEpicId}: key abstractions", "{localSpecPath}"),
		shell.Effect(wf.KeyOf("local-abs-sync", "{localEpicId}"), shell.Run("bash", "-c", localAbsSyncScript, "sync", "{localSpecPath}", "{treeRootId}", "{localEpicId}").In("{workdir}")))
	keyabs.Then(absNext)
	inputs := func() []wf.Input {
		return []wf.Input{wf.ChildInput(), spec, leafFilesInput, leafCriteriaInput, leafInterfacesInput, wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("ROOT_EPIC_TITLE", "{localEpicId}"), wf.Bound("GRAPH_SHAPE_SCRIPT", "{assets}/super-design/scripts/graph-shape"), wf.Bound("EDGE_RULES_PATH", "{assets}/super-design/edge-rules.md"), networkInput, environmentInput}
	}
	// The graph gate over the whole tree (graphgate.go): a local level is
	// where a promoted task re-decomposes into a copy of itself (hermes-ds 2b).
	localGate := graphGateCheckWith(gate, func(designPlan) string { return "{treeRootId}" }, func(p designPlan, _ wf.Ctx) []WorkItem { return p.Items }, designPlan{EpicID: "example-root"})
	decompose.Spec(tieredPromptFile(stateOf(d, "LocalDecompose"), SkillPrompt("super-design/decompose-prompt.md"), inputs()...), wf.Retry[LocalDecompose](wf.Const(2), decompose.To(stopped, "local decomposition failed")), decompositionSizeCheck(func(designPlan) string { return "{treeRootId}" }, "{localEpicId}"), localGate)
	localTreePath := inRecords("{localEpicId}-tree.json")
	dump := func(key wf.Key) wf.Effect {
		return shell.Effect(key, shell.Run("bash", "-c", treeDumpScript, "local-tree-dump", "sp:{treeRootId}", localTreePath).In("{workdir}"))
	}
	treeNext := decompose.To(promo, "local tree filed").With(dump(wf.KeyOf("local-tree", "{localEpicId}", "initial")))
	localIssue := designIssueIn("{localEpicId}", "{work.title}", "{work.description}", "sp:{treeRootId}")
	localIssue.RootLabel = "sp:{treeRootId}"
	decompose.Route(func(designPlan, wf.Ctx) wf.Edge[LocalDecompose] { return treeNext }, treeNext.With(bd.Create(bd.IssueKey("sp:{treeRootId}", "{work.title}"), localIssue)))
	promo.Spec(tieredPromptFile(stateOf(d, "LocalPromoReview"), SkillPrompt("super-design/promotion-reviewer-prompt.md"), wf.ChildInput(), spec, leafFilesInput, leafCriteriaInput, leafInterfacesInput,
		wf.Bound("SPEC_FILE_PATH", inWorktree("{localSpecPath}")), wf.Bound("spec name", "{localEpicId}"), wf.Bound("for each child task", "Read "+localTreePath+"; judge only direct children of {localEpicId}, with their dependency ids"), wf.Bound("chain of ## Goal sections", "Read ancestorSpecs and rootSpec in the local input"), wf.Bound("specs of already-designed siblings", "Read siblingSpecs in the local input")), wf.Retry[LocalPromoReview](wf.Const(2), promo.To(stopped, "local promotion review failed")), promotionGateCheckWithLimits("{treeRootId}", limitsOf, "{localEpicId}"))
	statuses := wf.NewEnum(d, "local-promo-status", promoComplete, promoIssues)
	repair := repairState[LocalRepair](d, "LocalRepair", promo, stopped, repairRound, inputs(),
		"Repair only the preceding promotion review ISSUES. Adopt all existing local children by title and spec; never duplicate or create a sweep.",
		"local repair failed", "local issues repaired: fresh review",
		func(c wf.Ctx) wf.Effect {
			return dump(wf.KeyOf("local-tree-repair", wf.InputOf[LocalDesignInput](c).LocalEpicID, fmt.Sprint(c.Count(repairRound))))
		}, dump(wf.KeyOf("local-tree-repair", "{localEpicId}", "{round}")), decompositionSizeCheck(func(designPlan) string { return "{treeRootId}" }, "{localEpicId}"), localGate)
	promo.RouteCases(wf.Cases[LocalPromoReview, promoOut](func(o promoOut) promoStatus { return o.Status }, statuses, wf.On(promoComplete, promo.To(promote, "local verdicts complete")), wf.On(promoIssues, promo.To(repair, "ISSUES: repair before fresh review"))))
	// Two repairs follow reviews 1 and 2; the third review's ISSUES takes the over
	// edge straight to the stop, as at the root: no repair goes unreviewed.
	wf.MaxVisits(wf.Const(2), repair.To(stopped, "local ISSUES not fixed after three reviews"))
	wf.MaxVisits(wf.Const(3), promo.To(stopped, "local ISSUES not fixed after three reviews"))
	promoteChecked := graphGateStateWith[LocalPromoteGated, LocalPromoteGateRepair](gate, d, "{treeRootId}", clear, stopped)
	promote.Retry(wf.Retry[LocalPromote](wf.Const(1), promote.To(stopped, "local promotions not applied")).
		OnClass(wf.Blocked, promote.To(trackerRepair[LocalPromoteTrackerRefused, LocalPromoteTrackerRepair](d, "{treeRootId}", promote, stopped), TrackerRefusedLabel)))
	clear.Retry(wf.Retry[LocalClear](wf.Const(1), clear.To(stopped, "local marker not cleared")).
		OnClass(wf.Blocked, clear.To(trackerRepair[LocalClearTrackerRefused, LocalClearTrackerRepair](d, "{treeRootId}", clear, stopped), TrackerRefusedLabel)))
	promoteBase := promote.To(promoteChecked, "local promotions applied")
	promotion := func(id string, depth, order int) wf.Effect {
		return shell.Effect(wf.KeyOf("local-promote", "{localEpicId}", id), shell.Run("bd", "update", id, "-t", "epic", "--set-metadata", fmt.Sprintf("sp_depth=%d", depth), "--set-metadata", fmt.Sprintf("sp_order=%d", order), "--add-label", "sp:needs-design").In("{workdir}"))
	}
	capRecord := func(epic string, capped []string) wf.Effect {
		return scopeRecordEffect("depth-cap-"+epic, "depth-cap/"+epic, depthCapRecord{Degraded: true,
			Cause: fmt.Sprintf("descent depth cap %d: promotions declined, kept as tasks", depthCap), Epic: epic, Declined: capped})
	}
	promote.Route(func(o applyOut, c wf.Ctx) wf.Edge[LocalPromote] {
		effects := sizeCorrectionEffects(o)
		for i, id := range o.Promoted {
			effects = append(effects, promotion(id, wf.InputOf[LocalDesignInput](c).LocalDepth+1, i+1))
		}
		if len(o.Capped) > 0 {
			effects = append(effects, capRecord(wf.InputOf[LocalDesignInput](c).LocalEpicID, o.Capped))
		}
		return promoteBase.With(effects...)
	}, promoteBase.With(bd.SetMetadata(wf.KeyOf("promotion-size", "{id}", "{size}"), "{id}", map[string]string{metaSize: "{size}"}), promotion("{id}", 2, 1)), promoteBase.With(capRecord("{localEpicId}", nil)))
	clearNext := clear.To(done, "clear completed local marker last").With(shell.Effect(wf.KeyOf("local-designed", "{localEpicId}"), shell.Run("bd", "update", "{localEpicId}", "--remove-label", "sp:needs-design").In("{workdir}")))
	clear.Then(clearNext)
	return wf.Typed[LocalDesignInput, LocalDesignResult](d)
}
