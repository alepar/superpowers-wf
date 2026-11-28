package superauto

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type (
	ScopeGradeDesign      struct{}
	ScopeApplyDesign      struct{}
	ScopeGradeFirstReview struct{}
	ScopeApplyReview      struct{}
	ScopeGradeFix         struct{}
	ScopeApplyFix         struct{}
	ScopeGradeRegression  struct{}
	ScopeApplyRegression  struct{}
	ScopeGradeSweep       struct{}
	ScopeApplySweep       struct{}
)

type topScopeDecision struct {
	Input    ScopeGradeInput `json:"scopeDecisionInput"`
	Output   scopeGateOutput `json:"scopeDecisionOutput"`
	Approved bool            `json:"scopeDecisionApproved"`
	Redirect bool            `json:"scopeDecisionRedirect"`
}

func topScopeGate[G, A any](d *wf.Def, child wf.Child[scopeGateInput, scopeGateOutput], capture func(wf.Ctx) ScopeGradeInput, readers ...wf.Reader) (*wf.Sub[G, scopeGateInput, scopeGateOutput], *wf.Compute[A, topScopeDecision]) {
	return topScopeGateMode[G, A](d, child, false, capture, readers...)
}

// topScopeAdvisoryGate grades a landed candidate: a redirect proceeds with
// the grader's asks recorded as open work (sw-cl86).
func topScopeAdvisoryGate[G, A any](d *wf.Def, child wf.Child[scopeGateInput, scopeGateOutput], capture func(wf.Ctx) ScopeGradeInput, readers ...wf.Reader) (*wf.Sub[G, scopeGateInput, scopeGateOutput], *wf.Compute[A, topScopeDecision]) {
	return topScopeGateMode[G, A](d, child, true, capture, readers...)
}

func topScopeGateMode[G, A any](d *wf.Def, child wf.Child[scopeGateInput, scopeGateOutput], advisory bool, capture func(wf.Ctx) ScopeGradeInput, readers ...wf.Reader) (*wf.Sub[G, scopeGateInput, scopeGateOutput], *wf.Compute[A, topScopeDecision]) {
	d.Param("records")
	gate := wf.NewSub[G](d, child, func(c wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: capture(c), Advisory: advisory}
	}).Observes(readers...)
	accepted, current := scopeGradeBaselineObservation(), topScopeSpecRead()
	apply := wf.NewCompute[A](d, func(c wf.Ctx) (topScopeDecision, error) {
		request, out := capture(c), wf.ChildResult(c, gate)
		matches := scopeGateMatches(request, out.Receipt)
		if matches && (out.Receipt.Route == "proceed" || out.Receipt.Route == "redirect") {
			if err := checkScopeGateRelease(c, request, out, accepted, current); err != nil {
				matches = false
				out.Reason = err.Error()
			}
		}
		approved := out.Receipt.Route == "proceed" && matches
		redirect := out.Receipt.Route == "redirect" && matches && out.Receipt.Partition != nil
		if out.Reason == "" && !approved {
			if redirect {
				out.Reason = "scope decision requires a bounded correction before release"
			} else {
				out.Reason = "scope decision did not authorize the current candidate"
			}
		}
		return topScopeDecision{Input: request, Output: out, Approved: approved, Redirect: redirect}, nil
	})
	apply.Observes(readers...).Observes(accepted, current)
	wf.NewArtifact[RunMD](apply, "run.md", inRecords(RunMDPath))
	gate.Exits(
		wf.OnExit[ScopeGradeProceed](gate.To(apply, "revalidate scope receipt at the original edge")),
		wf.OnExit[ScopeGradeRedirect](gate.To(apply, "check the proposed scope correction")),
		wf.OnExit[ScopeGradeStop](gate.To(apply, "retain the scope decision for hand-back")),
	)
	gate.Retry(wf.Attempts(1, gate.To(apply, "scope grader unavailable")).
		OnClass(wf.Unavailable, gate.To(apply, "scope input unavailable")).
		OnClass(wf.Blocked, gate.To(apply, "scope grader blocked")))
	return gate, apply
}

func topScopeDigest(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func topScopeRequest(c wf.Ctx, head wf.Observation[string], request, checkpoint string) ScopeGradeInput {
	tip, err := wf.Observed(c, head)
	out := ScopeGradeInput{Checkpoint: checkpoint, PersonRequest: request, Head: tip}
	if err != nil || tip == "" {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultIntegrationHead)
	}
	return out
}

func topScopeHandback(decision topScopeDecision) string {
	reason := decision.Output.Reason
	if reason == "" {
		reason = "scope approval unavailable"
	}
	ids := append([]string(nil), decision.Input.UnresolvedIDs...)
	for _, work := range decision.Input.Next {
		ids = append(ids, work.ID)
	}
	for _, mechanism := range decision.Input.Mechanisms {
		ids = append(ids, mechanism.FailureIDs...)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return fmt.Sprintf("Scope grading at %s, head %s. %s. Remaining IDs: %s",
		decision.Input.Checkpoint, decision.Input.Head, strings.Join(strings.Fields(reason), " "), strings.Join(ids, ", "))
}

// The graph's typed owned artifacts and declared files are projected separately.
// Stable content and all endpoints bind the receipt without entering the packet.
func topScopeDesign(c wf.Ctx, treeRead wf.Observation[shell.Result], members wf.Observation[shell.Result], epic string, out ScopeGradeInput) ScopeGradeInput {
	tree, err := readGateTree(c, treeRead)
	if err != nil || tree.Root != epic || epic == "" {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultDesignGraph)
		return out
	}
	membership, err := wf.Observed(c, members)
	var lost struct {
		Root string `json:"root"`
		Lost []struct {
			ID string `json:"id"`
		} `json:"lost"`
	}
	if err != nil || membership.Exit != 0 || json.Unmarshal([]byte(membership.Stdout), &lost) != nil || lost.Root != epic {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultMembership)
	}
	for _, missing := range lost.Lost {
		out.UnresolvedIDs = append(out.UnresolvedIDs, missing.ID)
	}
	fingerprints := map[string]string{}
	parents := map[string]bool{}
	for _, bead := range tree.Beads {
		fingerprints[bead.ID] = bead.content
		if bead.open() {
			parents[bead.Parent] = true
		}
	}
	for _, bead := range tree.Beads {
		if bead.ID == epic || !bead.open() || parents[bead.ID] || !bead.task() || structuralKind(bead) != "" {
			continue
		}
		if bead.Status != "open" {
			// This is the unstarted roster, even on phase-Code recovery.
			continue
		}
		projectTopDesignTask(&out, bead)
	}
	out.Binding = topScopeDigest(struct {
		Epic string
		Rows map[string]string
	}{epic, fingerprints})
	slices.SortFunc(out.Current.Plan, func(a, b ScopeGradeWork) int { return strings.Compare(a.ID, b.ID) })
	out.Next = slices.Clone(out.Current.Plan)
	for _, item := range out.Current.Plan {
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{ID: item.ID, TaskIDs: []string{item.ID}})
	}
	return out
}

// projectTopDesignTask accepts the task's explicit delivery and check records.
// Other operative prose is projected as described behavior, so the grader
// sees it (r21-terra: a task summary line ahead of the records was held as
// an unprojected delivery and stopped the design).
func projectTopDesignTask(out *ScopeGradeInput, bead gateBead) {
	var row struct {
		Description        string `json:"description"`
		Acceptance         string `json:"acceptance"`
		AcceptanceCriteria string `json:"acceptance_criteria"`
	}
	if err := json.Unmarshal([]byte(bead.content), &row); err != nil {
		out.UnresolvedIDs = append(out.UnresolvedIDs, bead.ID+":delivery")
		return
	}
	add := func(kind string, index int, operation, behavior, check string, paths []string) {
		work := ScopeGradeWork{ID: fmt.Sprintf("%s:%s:%d", bead.ID, kind, index+1),
			TaskID: bead.ID, Operation: operation, Behavior: behavior, Owner: bead.ID,
			Paths: paths, BlockedBy: bead.Blocks, Expected: check}
		if check != "" {
			work.CheckStatus = "unverified"
		}
		out.Current.Plan = append(out.Current.Plan, work)
	}
	delivery, checks, prose := 0, 0, 0
	rationaleLevel := 0
	for _, raw := range strings.Split(row.Description, "\n") {
		line := strings.TrimSpace(raw)
		if prefix, name, ok := strings.Cut(line, " "); ok && strings.HasPrefix(prefix, "#") && strings.Trim(prefix, "#") == "" {
			level := len(prefix)
			if rationaleLevel == 0 || level <= rationaleLevel {
				rationaleLevel = 0
				if strings.EqualFold(strings.TrimSpace(name), "Rationale") {
					rationaleLevel = level
				}
			}
		}
		if line == "" || rationaleLevel > 0 {
			continue
		}
		if behavior, ok := strings.CutPrefix(line, "Deliverable: "); ok && strings.TrimSpace(behavior) != "" {
			add("deliverable", delivery, "deliver declared behavior", behavior, "", nil)
			delivery++
			continue
		}
		if check, ok := strings.CutPrefix(line, "- [ ] "); ok && strings.TrimSpace(check) != "" {
			add("check", checks, "demonstrate acceptance criterion", "", check, nil)
			checks++
			continue
		}
		if topDesignTaskRecord(line, bead) {
			continue
		}
		add("prose", prose, "deliver described behavior", line, "", nil)
		prose++
	}
	if bead.Size == nil || checks != bead.Size.Criteria {
		out.UnresolvedIDs = append(out.UnresolvedIDs, bead.ID+":acceptance")
	}
	acceptance := row.AcceptanceCriteria
	if acceptance == "" {
		acceptance = row.Acceptance
	}
	if strings.TrimSpace(acceptance) != "" {
		add("acceptance", 0, "demonstrate declared acceptance", "", acceptance, nil)
	}
	for i, owned := range bead.Owns {
		add("output", i, "deliver owned artifact", owned, "", nil)
	}
	for i, consumed := range bead.Consumes {
		add("consume", i, "consume declared artifact", consumed, "", nil)
	}
	for i, replacement := range bead.Replaces {
		add("stub", i, "replace declared stub", replacement.Stub, "", replacement.Tests)
	}
	if bead.Size != nil {
		for i, file := range bead.Size.Files {
			add("path", i, "change declared path", "", "", []string{file})
		}
		for i, name := range bead.Size.Interfaces {
			add("interface", i, "deliver declared interface", name, "", nil)
		}
	}
	if delivery+prose == 0 && len(bead.Owns) == 0 && (bead.Size == nil || len(bead.Size.Files) == 0) {
		out.UnresolvedIDs = append(out.UnresolvedIDs, bead.ID)
	}
}

func topDesignTaskRecord(line string, bead gateBead) bool {
	// A fix bead's bookkeeping is provenance, not work: the ledger entry
	// trailer, the not-landed line and the covered finding key (r3-sol
	// rewind9: the entry trailer was graded alone and its unit stopped).
	if reEntryLine.MatchString(line) || strings.HasPrefix(line, unlandedLinePrefix) || strings.HasPrefix(line, "Covers: ") {
		return true
	}
	heading := strings.TrimSpace(strings.TrimLeft(line, "#"))
	switch strings.ToLower(strings.TrimSuffix(heading, ":")) {
	case "acceptance", "acceptance criteria", "deliverables":
		return true
	}
	for _, metadata := range []struct {
		prefix string
		items  []string
	}{{"owns: ", bead.Owns}, {"consumes: ", bead.Consumes}} {
		if value, ok := strings.CutPrefix(line, metadata.prefix); ok {
			return len(metadata.items) > 0 && value == strings.Join(metadata.items, ", ")
		}
	}
	if reason, ok := strings.CutPrefix(line, "blocked-by "); ok {
		endpoint, artifact, ok := strings.Cut(reason, ": consumes ")
		return ok && slices.Contains(bead.Blocks, endpoint) && strings.TrimSpace(artifact) != ""
	}
	return false
}

func scopeTopHead() wf.Observation[string] { return git.Head("{integrationWorktree}") }

func topScopeObservationText(result shell.Result) (string, error) {
	if result.Output == "" {
		return result.Stdout, nil
	}
	data, err := os.ReadFile(result.Output)
	return string(data), err
}

// topScopeProposal builds a stable repair inventory from the same typed items
// the writer uses. The full writer payload binds the receipt outside the
// grader packet.
func topScopeProposal(out ScopeGradeInput, payload any, items []ScopeGradeWork) ScopeGradeInput {
	out.Binding = topScopeDigest(payload)
	out.Next = items
	for _, item := range items {
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{
			ID: item.ID, TaskIDs: []string{item.ID}, FailureIDs: item.FindingIDs,
		})
	}
	return out
}

func topScopeFixWork(out ScopeGradeInput, epic string, round int, batch topFixBeads) ScopeGradeInput {
	var items []ScopeGradeWork
	for _, item := range batch.Items {
		id := topScopeFixID(item)
		work := ScopeGradeWork{ID: id, Operation: "address product finding", Owner: epic,
			FindingIDs: []string{id}, CheckStatus: "unverified"}
		if path, _, ok := strings.Cut(item.Location, ":"); ok && path != "" {
			work.Paths = []string{path}
		}
		if item.ScopeWork != nil {
			work.Operation = item.ScopeWork.Operation
			work.Behavior = item.ScopeWork.Behavior
			work.Paths = item.ScopeWork.Paths
			work.Actual = item.ScopeWork.Actual
			work.Expected = item.ScopeWork.Expected
			work.CheckStatus = item.ScopeWork.CheckStatus
			work.BlockedBy = item.ScopeWork.BlockedBy
			if len(item.ScopeWork.FindingIDs) != 0 {
				work.FindingIDs = item.ScopeWork.FindingIDs
			}
		}
		if work.Expected == "" {
			out.UnresolvedIDs = append(out.UnresolvedIDs, id)
		}
		items = append(items, work)
	}
	return topScopeProposal(out, struct {
		Epic  string
		Round int
		Batch topFixBeads
	}{epic, round, batch}, items)
}

func topScopeObservedFix(obligation *Obligation, location string) *ScopeGradeWork {
	if obligation == nil || obligation.Failure == "" || obligation.DirectCheck == "" {
		return nil
	}
	path, _, ok := strings.Cut(location, ":")
	if !ok {
		path = location
	}
	var paths []string
	if path != "" {
		paths = []string{path}
	}
	return &ScopeGradeWork{Operation: "repair observed behavior", Paths: paths,
		Actual: obligation.Failure, Expected: obligation.DirectCheck, CheckStatus: "unverified"}
}

type fixScopeGate struct {
	Child   wf.Child[scopeGateInput, scopeGateOutput]
	Graph   designGraphScope
	Head    wf.Observation[string]
	Spec    wf.Observation[shell.Result]
	Patch   wf.Observation[shell.Result]
	Stop    wf.State
	Stopped wf.Counter
	Pending wf.Counter
	// Record is the run's scope replacement record, which a new filing joins.
	Record wf.Observation[shell.Result]
	// Producer is the agent the fix batch is sent back to on an out-of-scope
	// verdict (sw-65vl); nil sends nothing back.
	Producer wf.State
}

type (
	ScopeRetainDesign  struct{}
	ScopeCorrectDesign struct{}
	ScopeCheckDesign   struct{}
)

func topScopeDesignCorrection(d *wf.Def, prior *wf.Compute[ScopeApplyDesign, topScopeDecision], scope designGraphScope, epic func(wf.Ctx) string, regrade, stop wf.State, require func(wf.Ctx) bool) wf.State {
	const root = "{epicId}"
	baseline := scopedTrackerBaselineOf[ScopeRetainDesign](d, epic, root, scope)
	propose := wf.NewAgent[ScopeCorrectDesign, designGraphPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	validate := wf.NewCompute[ScopeCheckDesign](d, func(c wf.Ctx) (designGraphPlan, error) {
		decision := wf.ComputedOf(c, prior)
		p := wf.OutputOf(c, propose)
		if p.Unavailable != "" {
			// The proposer's own hand-back takes the fallback (sw-vm74).
			return designGraphPlan{}, errors.New(p.Unavailable)
		}
		if err := validateTopDesignCorrection(decision, p); err != nil {
			return designGraphPlan{}, wf.RejectOf(propose, err.Error()) // sw-65vl
		}
		return p, nil
	})
	validate.Retry(wf.Attempts(1, validate.To(stop, "no admissible scope correction")).
		OnClass(wf.Unavailable, validate.To(stop, "scope correction evidence unavailable")))
	// A scope redirect of the correction itself returns it to the proposer,
	// which revises it within the partition (sw-cl86).
	// The graph gate does not fail the correction's read-back: its findings
	// on the applied correction go to ScopeCorrectionGate below (sw-7f5b).
	writer := buildScopeGraphWriter[ScopeCorrectDesign](d, "pre-code-correction", root, scope, stop,
		func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, baseline) },
		func(c wf.Ctx) designGraphPlan { return wf.ComputedOf(c, validate) },
		nil, require, propose, nil)
	gate := scopeCorrectionGate(d, root)
	// The read-back does not gate the correction (ScopeCorrectionGate does,
	// after the writes); the submission check gates the projected tree.
	writer.gate = graphGate
	unavailable := func(p designGraphPlan, _ wf.Ctx) designGraphPlan {
		p.Unavailable = "" // the proposer's own hand-back, not a form fault
		return p
	}
	propose.Spec(tieredPromptFile(stateOf(d, "ScopeCorrectDesign"), SkillPrompt("super-auto/scope-correction-prompt.md"), wf.Out(prior), wf.Bound("ROOT_EPIC_ID", root),
		wf.As("SCOPE_REDIRECT", wf.Out(writer.Redirect)), wf.As("CORRECTION_GATE_FINDINGS", wf.Out(gate))),
		wf.Attempts(1, propose.To(stop, "design correction unavailable")).OnClass(wf.Blocked, propose.To(stop, "design correction blocked")),
		slices.Concat(scopeGraphFormCheck(true, unavailable, require,
			designGraphPlan{Ops: scopeGraphExampleGood}, designGraphPlan{Ops: scopeGraphExampleBad}, scopeGraphExampleRefusal),
			// The correction must stay inside the grade's partition; a proposal
			// that does not is refused with what it needs, not stopped at the
			// validation step (sw-cl86).
			[]wf.Check[designGraphPlan]{wf.Checkf("scope-correction-partition", func(p designGraphPlan, c wf.Ctx) error {
				if p.Unavailable != "" {
					return nil
				}
				return correctionRefusal(wf.ComputedOf(c, prior), p)
			}).Accepts(designGraphPlan{Unavailable: "the task roles cannot be preserved in a bounded delta"}).
				Refuses(designGraphPlan{Ops: scopeGraphExampleGood}, correctionRefusal(correctionExample, designGraphPlan{Ops: scopeGraphExampleGood}).Error(),
					wf.ExampleComputedOf(prior, correctionExample))},
			scopeGraphRedirectCheck(writer, unavailable, designGraphPlan{Ops: scopeGraphExampleGood}, scopeGraphExampleGood))...)
	baseline.ThenTo(propose, "capture the graph before asking for a read-only correction")
	baseline.Retry(wf.Attempts(1, baseline.To(stop, "scope correction tracker unavailable")).
		OnClass(wf.Unavailable, baseline.To(stop, "scope correction tracker unavailable")))
	propose.ThenTo(validate, "check that correction preserves kept work")
	validate.ThenTo(writer.Prepare, "prepare exact scoped graph correction")
	writer.Done.ThenTo(gate, "gate the tree the applied correction left")
	wf.Measure(writer.Done, "A committed scope redirect consumes the shared two-redirect budget before regrading the design.")
	// A sound tree is regraded. Graph findings on the applied correction go
	// back to the corrector once, from a fresh baseline; findings that
	// survive the round are recorded as gaps in the root's promotion ledger,
	// which Code's fix rounds and the report read, and the design is
	// regraded. Only a tree with no ready task left hands back (sw-7f5b).
	repairs := d.Counter("scopeCorrectionGateRepairs")
	ledger := newGateRoute(d, "root", promoLedgerPath, "scopeCorrectionGateEntries", stop)
	sound := gate.To(regrade, "corrected tree sound: regrade the design")
	repair := gate.To(baseline, "graph findings on the applied correction: one repair round").With(repairs.Inc())
	open := gate.To(regrade, "graph findings survive the repair round: record them open and regrade")
	unusable := gate.To(stop, "the corrected tree has no ready task: hand back").Ends(scopeGraphHandback)
	gate.Route(func(o scopeCorrectionGateOut, c wf.Ctx) wf.Edge[ScopeCorrectionGate] {
		switch {
		case len(o.Lines) == 0:
			return sound
		case !o.Ready:
			return unusable
		case c.Count(repairs) < 1:
			return repair
		default:
			return open.With(gateLedgerEffect(ledger.at(c), "ScopeCorrectionGate", fmt.Sprint(c.Count(ledger.Entries)+1), gateGap,
				gateSpentOut{Lines: o.Lines, Cause: "the scope correction's repair round left these graph findings"}), ledger.Entries.Inc())
		}
	}, sound, repair, unusable, open.With(gateLedgerDeclared(ledger, "ScopeCorrectionGate", gateGap), ledger.Entries.Inc()))
	gate.Retry(wf.Attempts(1, gate.To(stop, "corrected tree unreadable for the gate").Ends(endsEnvironment)).
		OnClass(wf.Blocked, gate.To(stop, "graph findings could not be recorded: make the run's records dir writable, then resume").Ends(endsEnvironment)))
	return baseline
}

// ScopeCorrectionGate gates the tree an applied design correction left.
type ScopeCorrectionGate struct{}

type scopeCorrectionGateOut struct {
	Lines []string `json:"correctionGateLines"`
	Ready bool     `json:"correctionGateReady"`
}

func scopeCorrectionGate(d *wf.Def, root string) *wf.Compute[ScopeCorrectionGate, scopeCorrectionGateOut] {
	tree, ready := gateTreeObs(root), bd.Ready(root)
	return wf.NewCompute[ScopeCorrectionGate](d, func(c wf.Ctx) (scopeCorrectionGateOut, error) {
		t, err := readGateTree(c, tree)
		if err != nil {
			return scopeCorrectionGateOut{}, err
		}
		out := scopeCorrectionGateOut{Lines: gateLinesOf(graphGate(t)), Ready: true}
		if len(out.Lines) != 0 {
			issues, err := wf.Observed(c, ready)
			out.Ready = err != nil || len(issues) > 0 // an unreadable ready list is not "none ready"
		}
		return out, nil
	}).Observes(tree, ready)
}

// correctionExample replaces the one proposed operation of task t1.
var correctionExample = topScopeDecision{Redirect: true, Input: ScopeGradeInput{Next: []ScopeGradeWork{{ID: "t1:delivery:1", TaskID: "t1"}}},
	Output: scopeGateOutput{Receipt: ScopeGradeReceipt{Route: "redirect", Partition: &ScopeGradePartition{Replaced: []string{"t1:delivery:1"}}}}}

func correctionRefusal(decision topScopeDecision, plan designGraphPlan) error {
	if err := validateTopDesignCorrection(decision, plan); err != nil {
		return fmt.Errorf("%v: replace only the partition's replaced tasks, with at most one new task, keep every kept operation and leave graph endpoints unchanged", err)
	}
	return nil
}

func validateTopDesignCorrection(decision topScopeDecision, plan designGraphPlan) error {
	partition := decision.Output.Receipt.Partition
	if partition == nil || len(partition.Replaced) == 0 || len(plan.Ops) == 0 && len(plan.Drop) == 0 {
		return fmt.Errorf("scope correction does not structurally replace proposed work")
	}
	replace, kept := map[string]bool{}, map[string][]ScopeGradeWork{}
	blockers := map[string][]string{}
	for _, work := range decision.Input.Next {
		blockers[work.TaskID] = work.BlockedBy
		if slices.Contains(partition.Replaced, work.ID) {
			replace[work.TaskID] = true
		}
		if slices.Contains(partition.Kept, work.ID) {
			kept[work.TaskID] = append(kept[work.TaskID], work)
		}
	}
	newTasks := 0
	for _, op := range plan.Ops {
		switch op.Kind {
		case "create-task":
			newTasks++
			if newTasks > 1 {
				return fmt.Errorf("scope correction would create more than one replacement task")
			}
		case "update-task":
			if !replace[op.ID] || op.Item == nil || op.Item.Size == nil {
				return fmt.Errorf("scope correction would update a task outside its partition: %s", op.ID)
			}
			var projected ScopeGradeInput
			projectTopDesignTask(&projected, proposedGraphTask(op, blockers[op.ID]))
			if len(projected.UnresolvedIDs) != 0 {
				return fmt.Errorf("scope correction would leave unprojected task evidence: %v", projected.UnresolvedIDs)
			}
			unmatched := projected.Current.Plan
			for _, work := range kept[op.ID] {
				i := slices.IndexFunc(unmatched, func(part ScopeGradeWork) bool {
					return part.Operation == work.Operation && part.Behavior == work.Behavior &&
						part.Expected == work.Expected && slices.Equal(part.Paths, work.Paths)
				})
				if i < 0 {
					return fmt.Errorf("scope correction loses kept operation %s", work.ID)
				}
				unmatched = slices.Delete(unmatched, i, i+1)
			}
		default:
			return fmt.Errorf("scope correction cannot safely modify existing graph endpoints: %s", op.ID)
		}
	}
	for _, id := range plan.Drop {
		if !replace[id] || len(kept[id]) != 0 {
			return fmt.Errorf("scope correction would drop a task outside its partition: %s", id)
		}
	}
	return nil
}

type ScopeReviseFix struct{}

type fixScopeRevision struct {
	Original string      `json:"scopeOriginal"`
	Batch    topFixBeads `json:"scopeBatch"`
}

// topScopeFixID is the ID the scope grader is shown for a fix item: its
// ledger entry's ID, else its round item ID. Never its prose key (sw-nnj7):
// an item with neither (none is built so) gets an opaque digest.
func topScopeFixID(item topPunchItem) string {
	switch {
	case item.Entry != "":
		return item.Entry
	case item.Item != "":
		return item.Item
	}
	return "fix-item:" + scopeGradeDigest([]byte(item.Key))[:12]
}

func reviseTopScopeFix(decision topScopeDecision, batch topFixBeads) (topFixBeads, error) {
	p := decision.Output.Receipt.Partition
	if !decision.Redirect || p == nil || len(p.Replaced) == 0 {
		return topFixBeads{}, fmt.Errorf("no approved bounded correction for current batch")
	}
	var kept []topPunchItem
	var previous []*scopeRepairReplacement
	sourceKeys := map[string]string{}
	var paths, originals []string
	var location string
	tentative := map[string]int{}
	for _, item := range batch.Items {
		id := topScopeFixID(item)
		findingIDs := []string{id}
		if item.ScopeWork != nil && len(item.ScopeWork.FindingIDs) != 0 {
			findingIDs = item.ScopeWork.FindingIDs
		}
		switch topScopeRepairAllocation(decision, id, findingIDs) {
		case "keep":
			kept = append(kept, item)
		case "replace":
			if item.ScopeWork == nil || len(item.ScopeWork.Paths) == 0 {
				return topFixBeads{}, fmt.Errorf("replacement has no verified path fence for %s", id)
			}
			if item.ScopeWork.Operation == "bounded scope correction" && item.ScopeWork.Behavior == p.Replacement && item.ScopeWork.Expected == p.DirectCheck {
				return topFixBeads{}, fmt.Errorf("scope correction repeats the same operation and direct check")
			}
			if location == "" {
				location = item.Location
			}
			previous = append(previous, item.ScopeRepair)
			sourceKeys[id] = item.Key
			paths = append(paths, item.ScopeWork.Paths...)
			originals = append(originals, findingIDs...)
			if item.Entry != "" && item.Seq > batch.At && batch.RouteSeq == 0 {
				tentative[item.Entry] = item.Seq
			}
		case "defer":
			previous = append(previous, item.ScopeRepair)
			sourceKeys[id] = item.Key
			if item.Entry != "" && item.Seq > batch.At && batch.RouteSeq == 0 {
				tentative[item.Entry] = item.Seq
			}
		default:
			return topFixBeads{}, fmt.Errorf("fix %s does not have a scope partition", id)
		}
	}
	if len(originals) == 0 {
		return topFixBeads{}, fmt.Errorf("replacement did not account for original work")
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	slices.Sort(originals)
	originals = slices.Compact(originals)
	id := "scope-fix:" + topScopeDigest(decision.Output.Receipt.CandidateID)[:16]
	body := p.Replacement + "\nProduct failures for direct verification: " + strings.Join(originals, ", ") +
		"\nDirect check on the accepted result: " + p.DirectCheck + "\nAllowed paths: " + strings.Join(paths, ", ")
	kept = append(kept, topPunchItem{Key: id, Title: id + " bounded scope correction", Description: body, Location: location,
		ScopeWork: &ScopeGradeWork{Operation: "bounded scope correction", Behavior: p.Replacement, Paths: paths,
			FindingIDs: originals, Expected: p.DirectCheck, CheckStatus: "unverified"},
		ScopeRepair: scopeRepairRoster(decision, id, previous, sourceKeys)})
	batch.Items = kept
	if batch.Ledger != nil && len(tentative) != 0 {
		ledger := batch.Ledger.copied()
		for i, entry := range ledger.Entries {
			seq := tentative[entry.ID]
			if seq == 0 {
				continue
			}
			entry.History = slices.DeleteFunc(slices.Clone(entry.History), func(event LedgerEvent) bool {
				return event.Seq == seq && event.Event == EventAttempt
			})
			ledger.Entries[i] = entry
		}
		batch.Ledger = &ledger
	}
	return batch, nil
}

type (
	ScopeReviseRegression struct{}
	ScopeReviseSweep      struct{}
)

type topRepairRevision[T any] struct {
	Original string `json:"scopeOriginal"`
	Batch    T      `json:"scopeBatch"`
}

func topScopeRepairAllocation(decision topScopeDecision, id string, findingIDs []string) string {
	partition := decision.Output.Receipt.Partition
	if !decision.Redirect || partition == nil {
		return ""
	}
	classify := func(id string) string {
		switch {
		case slices.Contains(partition.Kept, id):
			return "keep"
		case slices.Contains(partition.Replaced, id):
			return "replace"
		case slices.Contains(partition.Deferred, id):
			return "defer"
		default:
			return ""
		}
	}
	class := classify(id)
	for _, finding := range findingIDs {
		if classify(finding) != class {
			return ""
		}
	}
	return class
}

func topScopeReplacement(decision topScopeDecision, paths, ids []string, operation string) (ScopeGradeWork, error) {
	if !decision.Redirect || len(paths) == 0 || len(ids) == 0 {
		return ScopeGradeWork{}, fmt.Errorf("no bounded replacement with direct check and exact path fence")
	}
	p := decision.Output.Receipt.Partition
	if p == nil || p.DirectCheck == "" || p.Replacement == "" {
		return ScopeGradeWork{}, fmt.Errorf("no bounded replacement with direct check and exact path fence")
	}
	paths, ids = slices.Clone(paths), slices.Clone(ids)
	slices.Sort(paths)
	slices.Sort(ids)
	return ScopeGradeWork{ID: "scope-correction:" + topScopeDigest(decision.Output.Receipt.CandidateID)[:16],
		Operation: operation, Behavior: p.Replacement, Expected: p.DirectCheck,
		Paths: slices.Compact(paths), FindingIDs: slices.Compact(ids), CheckStatus: "unverified"}, nil
}

func topScopeRegressionWork(item regressionItem, epic string) ScopeGradeWork {
	if item.Work == nil {
		return ScopeGradeWork{}
	}
	work := *item.Work
	if work.ID == "" {
		work.ID = "regression:" + topScopeDigest(item.Key)[:16]
	}
	if len(work.FindingIDs) == 0 {
		work.FindingIDs = []string{work.ID}
	}
	work.Owner = epic
	return work
}

func reviseTopScopeRegression(decision topScopeDecision, items []regressionItem, epic string) ([]regressionItem, error) {
	var kept []regressionItem
	var previous []*scopeRepairReplacement
	sourceKeys := map[string]string{}
	var paths, ids []string
	for _, item := range items {
		work := topScopeRegressionWork(item, epic)
		switch topScopeRepairAllocation(decision, work.ID, work.FindingIDs) {
		case "keep":
			kept = append(kept, item)
		case "replace":
			previous = append(previous, item.ScopeRepair)
			sourceKeys[work.ID] = item.Key
			paths = append(paths, work.Paths...)
			ids = append(ids, work.FindingIDs...)
		case "defer":
			previous = append(previous, item.ScopeRepair)
			sourceKeys[work.ID] = item.Key
		default:
			return nil, fmt.Errorf("no complete scope partition for regression %s", work.ID)
		}
	}
	work, err := topScopeReplacement(decision, paths, ids, "correct the scoped regression")
	if err != nil {
		return nil, err
	}
	body := work.Behavior + "\nDirect check at accepted head: " + work.Expected + "\nAllowed paths: " +
		strings.Join(work.Paths, ", ") + "\nOriginal regressions: " + strings.Join(work.FindingIDs, ", ")
	return append(kept, regressionItem{Key: work.ID, Text: body, Work: &work,
		ScopeRepair: scopeRepairRoster(decision, work.ID, previous, sourceKeys)}), nil
}

func topScopeSweepWork(group sweepCause, epic string) ScopeGradeWork {
	id := "sweep:" + group.Key
	joined := strings.Join(group.Tests, ", ")
	expected := "pass: " + joined
	if group.ScopeRepair != nil {
		id = group.ScopeRepair.ID
		expected = group.ScopeRepair.Check
	}
	return ScopeGradeWork{ID: id, TaskID: id, Operation: "repair measured failure", Owner: epic,
		Actual: "failed: " + joined, Expected: expected, Behavior: group.Work, Paths: group.Paths,
		FindingIDs: group.Tests, BlockedBy: group.BlockedBy, CheckStatus: "fail"}
}

func reviseTopScopeSweep(decision topScopeDecision, prior sweepRepairRecord, diagnosis topSweepFixOut, epic string) (topSweepFixOut, error) {
	var kept []sweepCause
	var previous []*scopeRepairReplacement
	sourceKeys := map[string]string{}
	var paths, ids, evidence []string
	for _, group := range repairGroups(prior, diagnosis) {
		work := topScopeSweepWork(group, epic)
		switch topScopeRepairAllocation(decision, work.ID, work.FindingIDs) {
		case "keep":
			kept = append(kept, group)
		case "replace":
			previous = append(previous, group.ScopeRepair)
			sourceKeys[work.ID] = group.Key
			paths = append(paths, work.Paths...)
			ids = append(ids, work.FindingIDs...)
			evidence = append(evidence, group.Evidence...)
		case "defer":
			previous = append(previous, group.ScopeRepair)
			sourceKeys[work.ID] = group.Key
		default:
			return topSweepFixOut{}, fmt.Errorf("no complete scope partition for sweep cause %s", work.ID)
		}
	}
	work, err := topScopeReplacement(decision, paths, ids, "correct the measured failure within scope")
	if err != nil {
		return topSweepFixOut{}, err
	}
	body := work.Behavior + "\nDirect check at accepted head: " + work.Expected + "\nAllowed paths: " + strings.Join(work.Paths, ", ")
	diagnosis.Groups = append(kept, sweepCause{Key: work.ID, Title: "Bounded scope correction", Description: body,
		Work: work.Behavior, Paths: work.Paths, Tests: work.FindingIDs, Evidence: evidence, InScope: true, Attribution: "run",
		ScopeRepair: scopeRepairRoster(decision, work.ID, previous, sourceKeys)})
	return diagnosis, nil
}

const topScopeSpecScript = `set -euo pipefail
head=$(git rev-parse --verify HEAD)
printf '%s\n' "$head"
git show "$head:$1"`

func topScopeSpecRead() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", topScopeSpecScript, "scope-accepted-spec", SpecPath).In("{integrationWorktree}"))
}

func topScopeSpecIndex(c wf.Ctx, specRead wf.Observation[shell.Result], input ScopeGradeInput) ScopeGradeInput {
	result, err := wf.Observed(c, specRead)
	if err != nil || result.Exit != 0 {
		return input
	}
	text, err := topScopeObservationText(result)
	if err != nil {
		return input
	}
	head, spec, ok := strings.Cut(text, "\n")
	if ok && input.Head == head {
		input.Baseline = scopeGradeBaselineIndex(spec, input.PersonRequest)
	}
	return input
}
