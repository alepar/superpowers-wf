package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type designGraphScope struct {
	VerifyBaseline bool
	Enabled        func(wf.Ctx) bool
	PersonRequest  func(wf.Ctx) string
	Worktree       string
	AllowScope     func(wf.Ctx, gateTree) error
	ValidatePlan   func(wf.Ctx, designGraphPlan, gateTree) error
	Baseline       func(wf.Ctx) []ScopeGradeBaseline
	Reads          []wf.Reader
	SpecTree       *wf.Observation[shell.Result]
}

func (s designGraphScope) request(c wf.Ctx) string {
	if s.PersonRequest == nil {
		return ""
	}
	return s.PersonRequest(c)
}

func designGraphBeads(tree gateTree) map[string]gateBead {
	beads := make(map[string]gateBead, len(tree.Beads))
	for _, b := range tree.Beads {
		beads[b.ID] = b
	}
	return beads
}

func (s designGraphScope) enabled(c wf.Ctx) bool {
	return s.Enabled != nil && s.Enabled(c)
}

// designGraphOp is the exact proposed tracker operation. The write payload
// stays with the caller. Only its operation and behavior inventory is graded.
type designGraphOp struct {
	Kind       string           `json:"kind" maxlen:"2000"`
	ID         string           `json:"id" maxlen:"2000"`
	Parent     string           `json:"parent,omitempty" maxlen:"2000"`
	Endpoint   string           `json:"endpoint,omitempty" maxlen:"2000"`
	Artifact   string           `json:"artifact,omitempty" maxlen:"2000"`
	FindingIDs []string         `json:"findingIds,omitempty" maxlen:"2000"`
	Needs      []string         `json:"needs,omitempty" maxlen:"2000"`
	Behavior   string           `json:"behavior" maxlen:"2000"`
	Acceptance string           `json:"acceptance,omitempty" maxlen:"2000"`
	Item       *designGraphTask `json:"item,omitempty"`
	Obligation *Obligation      `json:"obligation,omitempty"`
}

type designGraphTask struct {
	Title       string                      `json:"title" maxlen:"2000"`
	Description string                      `json:"description" maxlen:"2000"`
	Size        *TaskSize                   `json:"size"`
	Owns        []string                    `json:"owns,omitempty" maxlen:"2000"`
	Consumes    []string                    `json:"consumes,omitempty" maxlen:"2000"`
	Replaces    designGraphStubReplacements `json:"replaces,omitempty"`
	SeamClass   string                      `json:"seamClass,omitempty" maxlen:"2000"`
	Obligation  *Obligation                 `json:"obligation,omitempty"`
}

// Each stub declaration includes the concrete test paths that verify it.
type designGraphStubReplacements []StubReplacement

// Stub declarations use the task wire format and the decoder below validates
// its required members. The value stays one opaque schema node: typed, its
// nested lists (operations, replaces, tests) exceed the engine fuzz sampler's
// expansion bound, which has no maxItems to bound them (sw-tydx; the one
// allowlisted untyped output in TestNoAgentOutputIsUntyped).
func (r designGraphStubReplacements) MarshalJSON() ([]byte, error) {
	return json.Marshal([]StubReplacement(r))
}

func (r *designGraphStubReplacements) UnmarshalJSON(raw []byte) error {
	var replacements []StubReplacement
	if err := json.Unmarshal(raw, &replacements); err != nil {
		return err
	}
	for _, replacement := range replacements {
		if strings.TrimSpace(replacement.Stub) == "" || len(replacement.Tests) == 0 ||
			slices.ContainsFunc(replacement.Tests, func(test string) bool { return strings.TrimSpace(test) == "" }) {
			return fmt.Errorf("a scoped stub replacement needs the stub and its concrete test paths")
		}
	}
	*r = replacements
	return nil
}

type designScopedSpecEdit struct {
	Path         string   `json:"path"`
	BeforeSHA256 string   `json:"beforeSha256"`
	Replacement  string   `json:"replacement"`
	Behavior     string   `json:"behavior"`
	FindingIDs   []string `json:"findingIds"`
}

// The workflow treats each full spec proposal as one wire value. Its typed
// decoder and proposal check validate the path, bytes and finding bindings.
// It stays one opaque schema node for the reason designGraphStubReplacements
// does (the engine fuzz sampler's expansion bound, sw-tydx).
func (edit designScopedSpecEdit) MarshalJSON() ([]byte, error) {
	type wireEdit designScopedSpecEdit
	return json.Marshal(wireEdit(edit))
}

type designGraphPlan struct {
	SpecEdits     []designScopedSpecEdit `json:"specEdits,omitempty"`
	RecordBinding string                 `json:"recordBinding,omitempty" maxlen:"2000"`
	Ops           []designGraphOp        `json:"operations"`
	Drop          []string               `json:"drop,omitempty" maxlen:"2000"`
	Parent        string                 `json:"parent,omitempty" maxlen:"2000"`
	Unavailable   string                 `json:"unavailable,omitempty" maxlen:"2000"`
}

type designGraphCapture struct {
	Root   string          `json:"root"`
	Input  ScopeGradeInput `json:"input"`
	Before trackerBaseline `json:"before"`
	Plan   designGraphPlan `json:"plan"`
	Fault  string          `json:"fault,omitempty"`
}

const scopeGraphHandback = "Keep the tracker graph closed and hand back the unapproved work."

type ScopeGraphPrepare[S any] struct{}
type ScopeGraphGrade[S any] struct{}
type ScopeGraphApply[S any] struct{}
type ScopeGraphReadBack[S any] struct{}
type ScopeGraphRedirected[S any] struct{}

// ScopeGraphVerdict[S] reads the grader's stop on a writer's proposal.
type ScopeGraphVerdict[S any] struct{}

// scopeGraphStopEdge is the grade's stop exit: to the verdict when the writer
// has an agent to send back to, else the hand-back.
func scopeGraphStopEdge[S any](grade *wf.Sub[ScopeGraphGrade[S], scopeGateInput, scopeGateOutput], verdict, stop wf.State) wf.Edge[ScopeGraphGrade[S]] {
	if verdict == stop {
		return grade.To(stop, "scope grade did not release the tracker proposal").Ends(scopeGraphHandback)
	}
	return grade.To(verdict, "scope grade stopped: read the verdict")
}

// ScopeGraphHeld[S] names, on a stop after the approved writes started, the
// tasks they created and the operations they attempted (sw-cl86).
type ScopeGraphHeld[S any] struct{}

// scopeAmendmentHold classifies an unfiled amendment in Code: whether scope
// held it, and the hand-back note naming what it filed.
type scopeAmendmentHold struct {
	Held bool   `json:"scopeAmendmentHeld"`
	Note string `json:"scopeAmendmentNote"`
}

// amendUnfiledOut is what an unfiled amendment left in Design, and its note.
type amendUnfiledOut struct {
	State string `json:"amendUnfiledState"`
	Note  string `json:"amendUnfiledNote"`
}

// scopeHeldNote is a hold's hand-back note, written to run.md's scopeGrade.
type scopeHeldNote struct {
	Note string `json:"scopeHeldNote"`
}

// scopeGraphHeldNote is the hand-back of a writer stopped after its approved
// writes began: the created tasks found in the tree and every other
// operation it attempted.
func scopeGraphHeldNote(plan designGraphPlan, tree gateTree, readErr error) string {
	present := map[string]bool{}
	for _, bead := range tree.Beads {
		present[bead.ID] = true
	}
	var created, attempted []string
	for _, op := range plan.Ops {
		switch {
		case op.Kind == "create-task" && present[op.ID]:
			created = append(created, op.ID)
		default:
			attempted = append(attempted, graphOperationID(op))
		}
	}
	for _, edit := range plan.SpecEdits {
		attempted = append(attempted, "edit-spec:"+edit.Path)
	}
	note := "The approved tracker delta stopped after its writes began."
	if readErr != nil {
		note += " The tree could not be read back."
	}
	if len(created) > 0 {
		note += " Created: " + strings.Join(created, ", ") + "."
	}
	if len(attempted) > 0 {
		note += " Attempted, check the tree: " + strings.Join(attempted, ", ") + "."
	}
	return note
}

type designGraphRedirect struct {
	Prior   designGraphPlan   `json:"prior"`
	Receipt ScopeGradeReceipt `json:"receipt"`
	// SettledAt is the writer's settled-redirect count when this redirect
	// was taken: the redirect awaits a revision while the count is unchanged.
	SettledAt int `json:"settledAt,omitempty"`
}

func checkGraphRedirect(previous designGraphRedirect, next designGraphPlan) error {
	if previous.Receipt.Partition == nil {
		return fmt.Errorf("scope redirect has no safe partition")
	}
	partition := previous.Receipt.Partition
	byID := func(plan designGraphPlan) map[string]string {
		index := map[string]string{}
		for _, op := range plan.Ops {
			index[graphOperationID(op)] = designGraphDigest(op)
		}
		for _, edit := range plan.SpecEdits {
			index["edit-spec:"+edit.Path] = designGraphDigest(edit)
		}
		for _, id := range plan.Drop {
			index["drop-task:"+id] = plan.Parent
		}
		return index
	}
	// A replacement is a mechanism, not one operation: a task with its edges
	// is several. The revision is graded again, so its size is the grader's
	// to judge (sw-tu03); this check holds only the partition's form.
	original, revised := byID(previous.Prior), byID(next)
	kept := 0
	for id, payload := range revised {
		if slices.Contains(partition.Kept, id) {
			if original[id] != payload {
				return fmt.Errorf("scope redirect changed kept operation %s", id)
			}
			kept++
			continue
		}
		if slices.Contains(partition.Deferred, id) || original[id] == payload {
			return fmt.Errorf("scope redirect retained unauthorized operation %s", id)
		}
	}
	for _, id := range partition.Kept {
		if _, operation := original[id]; operation && revised[id] == "" {
			return fmt.Errorf("scope redirect dropped kept operation %s", id)
		}
	}
	if kept == len(original) || maps.Equal(original, revised) {
		return fmt.Errorf("scope redirect made no effective repair change")
	}
	return nil
}

type scopeGraphWriter[S any] struct {
	Prepare  *wf.Compute[ScopeGraphPrepare[S], designGraphCapture]
	Done     *wf.Compute[ScopeGraphReadBack[S], bool]
	Redirect *wf.Compute[ScopeGraphRedirected[S], designGraphRedirect]
	settled  wf.Counter
	// What the spent state's keep reads (sw-tu03): the grade, and the grades
	// offered and settled (by a write or a keep).
	grade                            *wf.Sub[ScopeGraphGrade[S], scopeGateInput, scopeGateOutput]
	redirects, graded, gradedSettled wf.Counter
	// What the writer's submission check reads (sw-65vl).
	tree     wf.Observation[shell.Result]
	scope    designGraphScope
	baseline func(wf.Ctx) trackerBaseline
	require  func(wf.Ctx) bool
	gate     func(gateTree) []gateFinding
}

// projectGraphPlan is tree with plan applied, as the writes would leave it:
// what the graph gate reads after the writes, known before them.
func projectGraphPlan(tree gateTree, p designGraphPlan) gateTree {
	out := tree
	out.Beads = slices.Clone(tree.Beads)
	at := func(id string) int { return slices.IndexFunc(out.Beads, func(b gateBead) bool { return b.ID == id }) }
	for _, op := range p.Ops {
		i := at(op.ID)
		switch op.Kind {
		case "create-task", "update-task":
			if op.Item == nil {
				continue
			}
			var blockers []string
			if i >= 0 {
				blockers = out.Beads[i].Blocks
			}
			bead := proposedGraphTask(op, blockers)
			bead.Needs = op.Needs
			if i >= 0 {
				bead.Labels, bead.Status = out.Beads[i].Labels, out.Beads[i].Status
				out.Beads[i] = bead
			} else {
				out.Beads = append(out.Beads, bead)
			}
		case "add-dependency":
			if i >= 0 && !slices.Contains(out.Beads[i].Blocks, op.Endpoint) {
				out.Beads[i].Blocks = append(slices.Clone(out.Beads[i].Blocks), op.Endpoint)
			}
		case "remove-dependency":
			if i >= 0 {
				out.Beads[i].Blocks = slices.DeleteFunc(slices.Clone(out.Beads[i].Blocks), func(id string) bool { return id == op.Endpoint })
			}
		case "close-task", "supersede-task":
			if i >= 0 {
				out.Beads[i].Status = "closed"
				if op.Kind == "supersede-task" {
					out.Beads[i].SupersededBy = op.Endpoint
				}
			}
		}
	}
	for _, id := range p.Drop {
		if i := at(id); i >= 0 {
			out.Beads[i].Status = "closed"
		}
	}
	return out
}

// scopeGraphPlanRefusal is what the writer's Prepare and read-back would
// find in a plan against the current tree, at submission: the tracker
// changed since the baseline, the plan's tree-dependent faults, the scope's
// own rules, and the graph-gate lines the writes would add (sw-65vl). The
// late checks stay as the backstop: the tree can change after submission.
func scopeGraphPlanRefusal[S any](w scopeGraphWriter[S], p designGraphPlan, tree gateTree, c wf.Ctx) error {
	if p.Unavailable != "" || len(p.Ops)+len(p.SpecEdits)+len(p.Drop) == 0 {
		return nil // the form check and the proposer's own hand-back own it
	}
	if before := w.baseline(c); before.Proposal {
		if err := graphAuditBefore(before, tree); err != nil {
			return fmt.Errorf("%v: the tracker changed since this step read it; restore any direct tracker writes and propose operations only", err)
		}
	}
	if err := designGraphCheckPlan(p, tree, w.require != nil && w.require(c)); err != nil {
		return err
	}
	if w.scope.ValidatePlan != nil {
		if err := w.scope.ValidatePlan(c, p, tree); err != nil {
			return err
		}
	}
	gate := w.gate
	if gate == nil {
		return nil // a writer without a gate leaves an intermediate tree (a step-back)
	}
	present := map[string]bool{}
	for _, line := range gateLinesOf(gate(tree)) {
		present[line] = true
	}
	var added []string
	for _, line := range gateLinesOf(gate(projectGraphPlan(tree, p))) {
		if !present[line] {
			added = append(added, line)
		}
	}
	if len(added) != 0 {
		return fmt.Errorf("the proposed operations would leave the task tree failing the graph gate. %s", gateRefusalText(added))
	}
	return nil
}

// scopeGraphPlanCheck is the writer's tree-observing submission check, so
// the agent gets what Prepare and the read-back would find and repairs it in
// its turn (sw-65vl). good must project to goodOps.
func scopeGraphPlanCheck[S, O any](w scopeGraphWriter[S], plan func(O, wf.Ctx) designGraphPlan, good O, goodOps []designGraphOp) []wf.Check[O] {
	// Scope grading is fixed when the definition is built (every Enabled
	// ignores its context): an unscoped agent writes the tracker itself, and
	// its own checks judge that.
	if w.scope.Enabled == nil || !w.scope.Enabled(nil) {
		return nil
	}
	tree, err := parseGateDump([]byte(graphCheckGoodTree))
	if err != nil {
		panic(err)
	}
	refusal := designGraphCheckPlan(designGraphPlan{Ops: goodOps}, tree, false)
	return []wf.Check[O]{wf.Checkf("scoped-graph-plan", func(o O, c wf.Ctx) error {
		tree, err := readGateTree(c, w.tree)
		if err != nil {
			return nil // an unreadable tree is Prepare's to report, not the agent's
		}
		return scopeGraphPlanRefusal(w, plan(o, c), tree, c)
	}).Observes(w.tree).
		Accepts(good, wf.ExampleObserved(w.tree, shell.Result{Exit: 1, Stderr: "tree unavailable"})).
		Refuses(good, refusal.Error(), wf.ExampleObserved(w.tree, shell.Result{Stdout: graphCheckGoodTree}))}
}

// scopeGraphRedirectCheck refuses, at submission, a redirected proposal that
// does not follow the grader's partition, naming what it needs, so the agent
// revises it instead of the writer quarantining it and stopping the design
// (sw-cl86; guidance, not containment). ScopeGraphPrepare keeps the same
// check as its backstop.
func scopeGraphRedirectCheck[S, O any](w scopeGraphWriter[S], plan func(O, wf.Ctx) designGraphPlan, good O, goodOps []designGraphOp) []wf.Check[O] {
	if w.Redirect == nil {
		return nil
	}
	refuse := func(redirect designGraphRedirect, p designGraphPlan) error {
		if err := checkGraphRedirect(redirect, p); err != nil {
			return fmt.Errorf("%v: keep each kept operation exactly as proposed, revise only the replaced operations within the scope redirect's replacement and direct check, and leave the deferred ones out", err)
		}
		return nil
	}
	// The example redirect replaces the example's own operation, which the
	// unrevised proposal then retains.
	example := designGraphRedirect{Prior: designGraphPlan{Ops: goodOps}, Receipt: ScopeGradeReceipt{Route: "redirect", Partition: &ScopeGradePartition{
		Replaced: []string{graphOperationID(goodOps[0])}, Replacement: "narrow the operation", DirectCheck: "check the narrowed operation"}}}
	refusal := refuse(example, designGraphPlan{Ops: goodOps})
	return append(scopeGraphPlanCheck(w, plan, good, goodOps), wf.Checkf("scope-redirect-followed", func(o O, c wf.Ctx) error {
		redirect := wf.ComputedOf(c, w.Redirect)
		if redirect.Receipt.Partition == nil || redirect.SettledAt != c.Count(w.settled) {
			return nil
		}
		return refuse(redirect, plan(o, c))
	}).Accepts(good, wf.ExampleComputedOf(w.Redirect, designGraphRedirect{})).
		Refuses(good, refusal.Error(), wf.ExampleComputedOf(w.Redirect, example)))
}

func designGraphDigest(v any) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func designGraphID(id string) bool {
	return coverageScopeIdentityRE.MatchString(id) && !strings.Contains(id, "/")
}

func graphOperationID(op designGraphOp) string {
	id := op.Kind + ":" + op.ID
	if op.Endpoint != "" {
		id += ":" + op.Endpoint
	}
	return id
}

type scopeGraphProjection struct {
	Tree  gateTree
	Specs scopeDesignSpecTree
}

func proposedGraphTask(op designGraphOp, blockers []string) gateBead {
	item := op.Item
	content, _ := json.Marshal(struct {
		Description string `json:"description"`
		Acceptance  string `json:"acceptance"`
	}{item.Description, op.Acceptance})
	return gateBead{ID: op.ID, Parent: op.Parent, Type: "task", Status: "open",
		Title: item.Title, Blocks: blockers, Owns: item.Owns, Consumes: item.Consumes,
		Replaces: []StubReplacement(item.Replaces), Size: item.Size, content: string(content)}
}

func scopeGraphTaskDetails(bead gateBead) ([]ScopeGradeTaskDetail, []string) {
	var projection ScopeGradeInput
	projectTopDesignTask(&projection, bead)
	var details []ScopeGradeTaskDetail
	for _, part := range projection.Current.Plan {
		details = append(details, ScopeGradeTaskDetail{
			Operation: part.Operation, Behavior: part.Behavior, Check: part.Expected, Paths: part.Paths,
		})
	}
	return details, projection.UnresolvedIDs
}

func graphScopeBinding(baseline trackerBaseline, p designGraphPlan) string {
	return designGraphDigest(struct {
		Before trackerBaseline
		Plan   designGraphPlan
	}{baseline, p})
}

func graphScopeRequest(name, request, head string, baseline trackerBaseline, p designGraphPlan, projections ...scopeGraphProjection) ScopeGradeInput {
	out := ScopeGradeInput{Checkpoint: name, Head: head, PersonRequest: request, Binding: graphScopeBinding(baseline, p)}
	var evidence scopeGraphProjection
	if len(projections) != 0 {
		evidence = projections[0]
	}
	add := func(op designGraphOp) {
		id := graphOperationID(op)
		work := ScopeGradeWork{ID: id, TaskID: op.ID, Operation: op.Kind,
			Owner: op.Parent, Expected: op.Acceptance, CheckStatus: "unverified", FindingIDs: op.FindingIDs}
		if op.Item != nil {
			blockers := slices.Clone(baseline.Tasks[op.ID])
			for _, edge := range p.Ops {
				if edge.ID != op.ID {
					continue
				}
				if edge.Kind == "add-dependency" {
					blockers = append(blockers, edge.Endpoint)
				} else if edge.Kind == "remove-dependency" {
					blockers = slices.DeleteFunc(blockers, func(endpoint string) bool { return endpoint == edge.Endpoint })
				}
			}
			proposed, unresolved := scopeGraphTaskDetails(proposedGraphTask(op, blockers))
			out.UnresolvedIDs = append(out.UnresolvedIDs, unresolved...)
			work.TaskContract = &ScopeGradeTaskContract{Proposed: proposed}
			if op.Item.Size != nil {
				work.Paths = slices.Clone(op.Item.Size.Files)
				for _, root := range op.Item.Size.Imports {
					work.Paths = append(work.Paths, root.String())
				}
			}
			if op.Kind == "update-task" {
				bead, found := designGraphBeads(evidence.Tree)[op.ID]
				if !found {
					out.UnresolvedIDs = append(out.UnresolvedIDs, id+":before")
				} else {
					work.TaskContract.PreviousOwner = bead.Parent
					prior, unresolved := scopeGraphTaskDetails(bead)
					work.TaskContract.Before = prior
					out.UnresolvedIDs = append(out.UnresolvedIDs, unresolved...)
				}
			}
		}
		if op.Endpoint != "" {
			work.Behavior = op.Artifact
			work.BlockedBy = []string{op.Endpoint}
			for _, dependency := range p.Ops {
				if dependency.Kind == "create-task" && dependency.ID == op.Endpoint {
					work.BlockedBy = append(work.BlockedBy, graphOperationID(dependency))
				}
			}
		}
		out.Next = append(out.Next, work)
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}, FailureIDs: op.FindingIDs})
	}
	for _, op := range p.Ops {
		add(op)
	}
	for _, edit := range p.SpecEdits {
		id := "edit-spec:" + edit.Path
		hunk, err := scopeDesignSpecDiff(head, edit, evidence.Specs)
		var fault scopeSpecFault
		if errors.As(err, &fault) {
			out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultPrefix+fault.Error())
			continue
		}
		if err != nil {
			out.UnresolvedIDs = append(out.UnresolvedIDs, id)
			continue
		}
		out.Current.Diff = append(out.Current.Diff, hunk)
		out.Next = append(out.Next, ScopeGradeWork{ID: id, Operation: "edit-spec",
			FindingIDs: edit.FindingIDs, Paths: []string{edit.Path}, CheckStatus: "unverified"})
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id},
			HunkIDs: []string{hunk.ID}, FailureIDs: edit.FindingIDs})
	}
	for _, id := range p.Drop {
		add(designGraphOp{Kind: "close-task", ID: id, Parent: p.Parent})
	}
	return out
}

// designGraphCheckForm is the tree-independent half of designGraphCheckPlan:
// what a writer's own submission can be refused for and correct (spw-du2a).
// It runs as a submission check on every scoped graph writer and again, as the
// backstop, when ScopeGraphPrepare captures the proposal.
func designGraphCheckForm(p designGraphPlan, require bool) error {
	if p.Unavailable != "" {
		return fmt.Errorf("%s", p.Unavailable)
	}
	seen := make(map[string]bool)
	for _, op := range p.Ops {
		id := graphOperationID(op)
		if !designGraphID(op.ID) || seen[id] || strings.TrimSpace(op.Behavior) == "" {
			return fmt.Errorf("invalid or repeated proposed tracker operation %s: each needs a valid task id, a nonblank behavior, and no repeat", id)
		}
		seen[id] = true
		switch op.Kind {
		case "create-task", "update-task":
			if !designGraphID(op.Parent) || op.Item == nil || strings.TrimSpace(op.Item.Title) == "" || strings.TrimSpace(op.Item.Description) == "" {
				return fmt.Errorf("invalid typed task payload for %s: give parent, item.title and item.description", op.ID)
			}
			if op.Item.Size == nil {
				return fmt.Errorf("invalid typed task payload for %s: item.size is required", op.ID)
			}
			if err := validateTaskSize(*op.Item.Size); err != nil {
				return fmt.Errorf("invalid typed task payload for %s: %v", op.ID, err)
			}
			if !validSeamClass(op.Item.SeamClass) {
				return fmt.Errorf("invalid typed task payload for %s: seamClass is P, V, N or empty", op.ID)
			}
			if require && op.Kind == "create-task" && !op.Item.Obligation.complete() {
				return fmt.Errorf("invalid typed task payload for %s: a created task needs a complete item.obligation", op.ID)
			}
			if op.Endpoint != "" {
				return fmt.Errorf("declare task dependencies as exact endpoint operations: %s", op.ID)
			}
		case "add-dependency", "remove-dependency", "supersede-task":
			if !designGraphID(op.Endpoint) || op.ID == op.Endpoint {
				return fmt.Errorf("invalid %s endpoints: %s -> %s", op.Kind, op.ID, op.Endpoint)
			}
			if op.Kind == "add-dependency" && (strings.TrimSpace(op.Artifact) == "" || (require && !op.Obligation.complete())) {
				return fmt.Errorf("invalid add-dependency %s -> %s: it needs the consumed artifact and, when obligations are required, a complete obligation", op.ID, op.Endpoint)
			}
		case "close-task":
		default:
			return fmt.Errorf("unknown tracker operation %s: use create-task, update-task, add-dependency, remove-dependency, supersede-task or close-task", op.Kind)
		}
	}
	specs := make(map[string]bool)
	for _, edit := range p.SpecEdits {
		decoded, err := hex.DecodeString(edit.BeforeSHA256)
		if err != nil || len(decoded) != sha256.Size || !strings.HasPrefix(edit.Path, "docs/superpowers/specs/") ||
			path.Clean(edit.Path) != edit.Path || !strings.HasSuffix(edit.Path, ".md") ||
			strings.ContainsAny(edit.Path, ":\x00\n\r") || specs[edit.Path] || len(edit.FindingIDs) == 0 ||
			strings.TrimSpace(edit.Behavior) == "" || edit.Replacement == "" {
			return fmt.Errorf("unbound or invalid scoped spec edit %q: one edit per spec path under docs/superpowers/specs/, with the committed file's beforeSha256, the full replacement, a behavior and its findingIds", edit.Path)
		}
		specs[edit.Path] = true
	}
	drops := make(map[string]bool)
	for _, id := range p.Drop {
		if !designGraphID(id) || p.Parent == "" || drops[id] {
			return fmt.Errorf("invalid step-back child %s", id)
		}
		drops[id] = true
	}
	return nil
}

func designGraphCheckPlan(p designGraphPlan, tree gateTree, require bool) error {
	if err := designGraphCheckForm(p, require); err != nil {
		return err
	}
	beads := designGraphBeads(tree)
	for _, op := range p.Ops {
		if op.Kind != "create-task" {
			continue
		}
		if _, exists := beads[op.ID]; exists || op.ID == tree.Root {
			return fmt.Errorf("new task %s already exists", op.ID)
		}
		beads[op.ID] = gateBead{ID: op.ID, Parent: op.Parent, Status: "open", Type: "task"}
	}
	for _, op := range p.Ops {
		b, exists := beads[op.ID]
		if !exists || op.ID == tree.Root || (!b.open() && op.Kind != "remove-dependency") || (p.Parent != "" && b.Parent != p.Parent) {
			return fmt.Errorf("proposed %s is outside the available repair scope: %s", op.Kind, op.ID)
		}
		switch op.Kind {
		case "create-task", "update-task":
			parent, present := beads[op.Parent]
			if op.Parent != tree.Root && (!present || !parent.open() || !parent.epic()) {
				return fmt.Errorf("invalid typed task payload for %s: parent %s is not an open epic in this tree", op.ID, op.Parent)
			}
			if op.Kind == "update-task" && (b.Status != "open" || b.claimed()) {
				return fmt.Errorf("cannot update started task %s", op.ID)
			}
		case "add-dependency", "remove-dependency", "supersede-task":
			target, exists := beads[op.Endpoint]
			if !exists || (!target.open() && op.Kind != "remove-dependency") {
				return fmt.Errorf("invalid %s endpoints or obligation: %s -> %s", op.Kind, op.ID, op.Endpoint)
			}
		case "close-task":
			if b.Status != "open" || b.claimed() || b.Parent != op.Parent {
				return fmt.Errorf("cannot close started task %s", b.ID)
			}
		}
	}
	for _, id := range p.Drop {
		b, exists := beads[id]
		if !exists || id == tree.Root || b.Parent != p.Parent {
			return fmt.Errorf("invalid step-back child %s", id)
		}
	}
	return nil
}

func designGraphMetadata(op designGraphOp) string {
	it := op.Item
	metadata := map[string]any{metaSize: it.Size, metaOwns: it.Owns, metaConsumes: it.Consumes, metaReplaces: it.Replaces, metaNeeds: op.Needs}
	if it.SeamClass != "" {
		metadata[metaSeamClass] = it.SeamClass
	}
	raw, _ := json.Marshal(metadata)
	return string(raw)
}

func designGraphMetadataUpdates(op designGraphOp) []string {
	var updates []string
	if op.Item.SeamClass == "" {
		updates = append(updates, "--unset-metadata", metaSeamClass)
	}
	metadata := map[string]json.RawMessage{}
	_ = json.Unmarshal([]byte(designGraphMetadata(op)), &metadata)
	for _, field := range sortedKeys(metadata) {
		updates = append(updates, "--set-metadata", field+"="+string(metadata[field]))
	}
	return updates
}

// The create uses a fixed ID so edges can bind to both existing and new task
// endpoints before grading. A duplicate ID is refused and must be checked
// against the frozen approved payload on read-back. bd refuses --id together
// with --parent, so the parent is attached by a separate update; a replay
// after either step completes the other.
const scopeGraphCreateScript = `set -euo pipefail
if ! bd show "$1" --json >/dev/null 2>&1; then
  bd create --id "$1" --labels "$3" --type task \
    --title="$4" --description="$5" --acceptance="$6" --metadata="$7" >/dev/null
fi
parent=$(bd show "$1" --json | jq -r 'if type == "array" then .[0] else . end | .parent // ""')
[ "$parent" = "$2" ] || bd update "$1" --parent "$2" >/dev/null`

const scopeGraphRemoveDepScript = `set -euo pipefail
row=$(bd show "$1" --json | jq -ce 'if type == "array" then .[0] else . end')
printf '%s' "$row" | jq -e --arg b "$2" 'any(.dependencies[]?; (.id // .depends_on_id) == $b and (.dependency_type // .type) == "blocks")' >/dev/null || exit 0
bd dep remove "$1" "$2"`

func designGraphOpEffect(root, receipt string, op designGraphOp) wf.Effect {
	key := wf.KeyOf("scope-graph", receipt, graphOperationID(op))
	switch op.Kind {
	case "create-task":
		return shell.Effect(key, shell.Run("bash", "-c", scopeGraphCreateScript, "scope-graph-create", op.ID, op.Parent, "sp:"+root,
			op.Item.Title, op.Item.Description, op.Acceptance, designGraphMetadata(op)).InTemplate(wf.Template("{workdir}")))
	case "update-task":
		command := append([]string{"bd", "update", op.ID, "--if-status", "open", "--if-assignee", "", "--title=" + op.Item.Title,
			"--description=" + op.Item.Description, "--parent=" + op.Parent, "--acceptance=" + op.Acceptance}, designGraphMetadataUpdates(op)...)
		return shell.Effect(key, shell.Run(command...).InTemplate(wf.Template("{workdir}")))
	case "add-dependency":
		return bd.DepAdd(key, op.ID, op.Endpoint, scopeGraphDependencyReason(op))
	case "remove-dependency":
		return shell.Effect(key, shell.Run("bash", "-c", scopeGraphRemoveDepScript, "scope-graph-unlink", op.ID, op.Endpoint).InTemplate(wf.Template("{workdir}")))
	case "close-task":
		return shell.Effect(key, shell.Run("bash", "-c", stepBackCloseScript, "scope-graph-close", op.ID, op.Parent).InTemplate(wf.Template("{workdir}")))
	case "supersede-task":
		return bd.Supersede(key, op.ID, op.Endpoint)
	}
	panic("invalid checked tracker operation " + op.Kind)
}

// The exact old blob and proposed bytes are checked before writing the worktree.
// Replaying a completed edit at the original parent verifies the same bytes.
const scopeDesignSpecEditScript = `set -euo pipefail
file=$1 head=$2 old=$3 new=$4
[ "$(git rev-parse HEAD)" = "$head" ]
root=$(pwd -P)
[ "$(realpath "$file")" = "$root/$file" ] && [ -f "$file" ]
hash() { sha256sum | cut -d ' ' -f1; }
[ "$(git show "HEAD:$file" | hash)" = "$old" ]
current=$(hash < "$file")
[ "$current" != "$new" ] || exit 0
[ "$current" = "$old" ]
tmp=$(mktemp -- "${file}.XXXXXX")
trap 'rm -f -- "$tmp"' EXIT
base64 -d > "$tmp"
[ "$(hash < "$tmp")" = "$new" ]
chmod --reference="$file" "$tmp"
[ "$(hash < "$file")" = "$old" ]
mv -f -- "$tmp" "$file"
[ "$(hash < "$file")" = "$new" ]`

func scopeDesignSpecEditEffect(head, receipt string, edit designScopedSpecEdit) wf.Effect {
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(edit.Replacement)))
	return shell.Effect(wf.KeyOf("scope-design-spec", receipt, edit.Path),
		shell.Run("bash", "-c", scopeDesignSpecEditScript, "scope-design-spec-edit", edit.Path, head, edit.BeforeSHA256, sum).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(edit.Replacement))).InTemplate(wf.Template("{integrationWorktree}")))
}

// Commit only the checked blobs from the approved design fix. A private index
// leaves unrelated staged changes out of the commit. A replay verifies the
// exact resulting tree before it reconciles any approved staged paths.
const scopeDesignSpecCommitScript = `set -euo pipefail
parent=$1 branch=$2 message=$3
[ "$(git symbolic-ref -q HEAD)" = "$branch" ]
tip=$(git rev-parse "$branch")
index=$(mktemp)
rm -f -- "$index"
trap 'rm -f -- "$index"' EXIT
private_git() { GIT_INDEX_FILE="$index" git "$@"; }
export GIT_LITERAL_PATHSPECS=1
private_git read-tree "$parent"
root=$(pwd -P)
paths=()
while IFS= read -r -d '' expected && IFS= read -r -d '' file; do
  [ "$(realpath -- "$file")" = "$root/$file" ] && [ -f "$file" ]
  entry=$(git ls-tree "$parent" -- "$file")
  mode=${entry%% *}
  case "$mode" in 100644|100755) ;; *) exit 1;; esac
  blob=$(git hash-object -w --no-filters -- "$file")
  check=$(git cat-file blob "$blob" | sha256sum | cut -d ' ' -f 1)
  [ "$check" = "$expected" ]
  private_git update-index --cacheinfo "$mode" "$blob" "$file"
  paths+=("$file")
done
[ ${#paths[@]} -gt 0 ]
tree=$(private_git write-tree)
if [ "$tip" = "$parent" ]; then
  git diff --quiet --cached "$parent" -- "${paths[@]}"
  if [ "$tree" = "$(git show -s --format=%T "$parent")" ]; then
    exit 0
  fi
  tip=$(git commit-tree "$tree" -p "$parent" -m "$message")
  git update-ref -m "$message" "$branch" "$tip" "$parent"
else
  [ "$(git rev-parse "$tip^")" = "$parent" ]
  [ "$(git show -s --format=%T "$tip")" = "$tree" ]
  [ "$(git log -1 --format=%s "$tip")" = "$message" ]
fi
[ "$(git symbolic-ref -q HEAD)" = "$branch" ]
[ "$(git rev-parse HEAD)" = "$tip" ]
git diff --quiet --cached "$tip" -- "${paths[@]}" && exit 0
git diff --quiet --cached "$parent" -- "${paths[@]}"
git reset -q "$tip" -- "${paths[@]}"`

func scopeDesignSpecCommitEffect(head string, edits []designScopedSpecEdit) wf.Effect {
	var manifest strings.Builder
	for _, edit := range edits {
		fmt.Fprintf(&manifest, "%s\x00%s\x00", scopeGradeDigest([]byte(edit.Replacement)), edit.Path)
	}
	return shell.Effect(wf.KeyWith("scope-design-fix-specs", wf.Template("{slug}"), wf.Template("{round}"), head),
		shell.RunWith("bash", "-c", scopeDesignSpecCommitScript, "scope-design-spec-commit", head,
			wf.Template("refs/heads/"+topSkillBranchPrefix+"{slug}"), wf.Template("{slug}: design fix, round {round}")).
			WithStdin(manifest.String()).InTemplate(wf.Template("{integrationWorktree}")))
}

func scopeGraphDependencyReason(op designGraphOp) string {
	return "blocked-by " + op.Endpoint + ": consumes " + op.Artifact
}

func scopeGraphAppendReason(description, reason string) string {
	if slices.ContainsFunc(strings.Split(description, "\n"), func(line string) bool {
		return strings.TrimSpace(line) == strings.TrimSpace(reason)
	}) {
		return description
	}
	if description == "" {
		return reason
	}
	return strings.TrimRight(description, "\n") + "\n" + reason
}

var designGraphOpKinds = []string{"create-task", "update-task", "add-dependency", "remove-dependency", "supersede-task", "close-task"}

func designGraphEffects(root, receipt string, plan designGraphPlan) []wf.Effect {
	var effects []wf.Effect
	for _, kind := range designGraphOpKinds {
		for _, op := range plan.Ops {
			if op.Kind == kind {
				effects = append(effects, designGraphOpEffect(root, receipt, op))
			}
		}
	}
	for _, id := range plan.Drop {
		effects = append(effects, designGraphOpEffect(root, receipt, designGraphOp{Kind: "close-task", ID: id, Parent: plan.Parent}))
	}
	return effects
}

func designGraphDeclared(root string) []wf.Effect {
	var out []wf.Effect
	for _, kind := range designGraphOpKinds {
		out = append(out, designGraphOpEffect(root, "{receipt}", designGraphOp{Kind: kind, ID: "{op.id}", Parent: "{op.parent}",
			Endpoint: "{op.endpoint}", Artifact: "{op.artifact}", Acceptance: "{op.acceptance}", Item: &designGraphTask{Title: "{op.title}", Description: "{op.description}"}}))
	}
	return out
}

func graphAuditBefore(before trackerBaseline, tree gateTree) error {
	// A difference in the tracker identifies what changed, but carries no
	// evidence about who made it. Keep unapproved changes in place for hand-back.
	for _, bead := range tree.Beads {
		old, present := before.Tasks[bead.ID]
		if !present {
			return fmt.Errorf("unexpected tracker task %s needs hand-back", bead.ID)
		}
		for _, blocker := range old {
			if !slices.Contains(bead.Blocks, blocker) {
				return fmt.Errorf("unexpected dependency removal %s -> %s needs hand-back", bead.ID, blocker)
			}
		}
		for _, blocker := range bead.Blocks {
			if !slices.Contains(old, blocker) {
				return fmt.Errorf("unexpected dependency addition %s -> %s needs hand-back", bead.ID, blocker)
			}
		}
	}
	prints := tree.prints()
	for _, id := range sortedKeys(before.Prints) {
		if prints[id] != before.Prints[id] {
			return fmt.Errorf("unexpected tracker content change at %s needs hand-back", id)
		}
	}
	return nil
}

func graphBeadWithoutDependencies(b gateBead) string {
	var row map[string]json.RawMessage
	_ = json.Unmarshal([]byte(b.content), &row)
	delete(row, "dependencies")
	delete(row, "description")
	b.content = ""
	b.Blocks = nil
	return designGraphDigest(struct {
		Bead gateBead
		Row  map[string]json.RawMessage
	}{b, row})
}

func scopeGraphDescription(b gateBead) string {
	var row struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal([]byte(b.content), &row)
	return row.Description
}

func (b gateBead) claimed() bool {
	var v struct {
		Assignee string `json:"assignee"`
	}
	_ = json.Unmarshal([]byte(b.content), &v)
	return v.Assignee != ""
}

func graphBeadFactsForTaskUpdate(b gateBead) string {
	var row map[string]json.RawMessage
	_ = json.Unmarshal([]byte(b.content), &row)
	for _, key := range []string{"dependencies", "title", "description", "acceptance", "acceptance_criteria", "parent"} {
		delete(row, key)
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(row["metadata"], &meta)
	for _, key := range []string{metaSize, metaOwns, metaConsumes, metaReplaces, metaNeeds, metaSeamClass} {
		delete(meta, key)
	}
	delete(row, "metadata")
	if len(meta) > 0 {
		raw, _ := json.Marshal(meta)
		row["metadata"] = raw
	}
	return designGraphDigest(row)
}

func verifyDesignGraphWrite(before trackerBaseline, tree gateTree, p designGraphPlan) error {
	beads := designGraphBeads(tree)
	allowed := make(map[string]string)
	expected := make(map[string][]string, len(before.Tasks))
	descriptions := maps.Clone(before.Descriptions)
	if descriptions == nil {
		descriptions = make(map[string]string)
	}
	for _, op := range p.Ops {
		if op.Kind == "create-task" || op.Kind == "update-task" {
			descriptions[op.ID] = op.Item.Description
		}
	}
	for _, op := range p.Ops {
		if op.Kind == "add-dependency" {
			descriptions[op.ID] = scopeGraphAppendReason(descriptions[op.ID], scopeGraphDependencyReason(op))
		}
	}
	for id, edges := range before.Tasks {
		expected[id] = slices.Clone(edges)
	}
	for _, op := range p.Ops {
		b, exists := beads[op.ID]
		if !exists {
			return fmt.Errorf("proposed %s at %s is missing on tracker read-back", op.Kind, op.ID)
		}
		if current := allowed[op.ID]; current == "" || current == "dependency" {
			switch op.Kind {
			case "add-dependency", "remove-dependency":
				allowed[op.ID] = "dependency"
			default:
				allowed[op.ID] = op.Kind
			}
		}
		switch op.Kind {
		case "create-task", "update-task":
			var v struct {
				Acceptance         string `json:"acceptance"`
				AcceptanceCriteria string `json:"acceptance_criteria"`
			}
			_ = json.Unmarshal([]byte(b.content), &v)
			acceptance := v.AcceptanceCriteria
			if acceptance == "" {
				acceptance = v.Acceptance
			}
			if b.Parent != op.Parent || b.Title != op.Item.Title ||
				acceptance != op.Acceptance || designGraphDigest(b.Size) != designGraphDigest(op.Item.Size) ||
				!slices.Equal(b.Owns, op.Item.Owns) || !slices.Equal(b.Consumes, op.Item.Consumes) || !slices.Equal(b.Needs, op.Needs) ||
				designGraphDigest(b.Replaces) != designGraphDigest(op.Item.Replaces) || b.seamClass != op.Item.SeamClass {
				return fmt.Errorf("tracker task %s differs from the approved payload", b.ID)
			}
			if op.Kind == "create-task" {
				expected[op.ID] = nil
			}
		case "add-dependency":
			if !slices.Contains(expected[op.ID], op.Endpoint) {
				expected[op.ID] = append(expected[op.ID], op.Endpoint)
			}
		case "remove-dependency":
			expected[op.ID] = slices.DeleteFunc(expected[op.ID], func(id string) bool { return id == op.Endpoint })
		case "close-task":
			if b.open() {
				return fmt.Errorf("approved close could not be completed for %s", b.ID)
			}
		case "supersede-task":
			if b.open() || b.SupersededBy != op.Endpoint {
				return fmt.Errorf("approved supersede could not be completed for %s", b.ID)
			}
		}
	}
	for _, id := range p.Drop {
		allowed[id] = "drop-task"
	}
	for id, bead := range beads {
		edges, known := expected[id]
		if !known || !slices.Equal(sorted(edges), sorted(bead.Blocks)) {
			return fmt.Errorf("unapproved task or dependency at %s", id)
		}
	}
	for id, print := range tree.prints() {
		bead := beads[id]
		matches := true
		switch allowed[id] {
		case "":
			matches = before.Prints[id] == print
		case "dependency":
			matches = before.Facts[id] == graphBeadWithoutDependencies(bead)
		case "update-task":
			matches = before.Protected[id] == graphBeadFactsForTaskUpdate(bead)
		}
		if allowed[id] == "dependency" || allowed[id] == "update-task" || allowed[id] == "create-task" {
			matches = matches && descriptions[id] == scopeGraphDescription(bead)
		}
		if !matches {
			return fmt.Errorf("unapproved tracker content change at %s", id)
		}
	}
	for id := range before.Prints {
		if _, present := beads[id]; !present {
			return fmt.Errorf("tracker task %s disappeared", id)
		}
	}
	return nil
}

func buildScopeGraphWriter[S any](d *wf.Def, name, epic string, scope designGraphScope, stop wf.State,
	baseline func(wf.Ctx) trackerBaseline, plan func(wf.Ctx) designGraphPlan, gate func(gateTree) []gateFinding,
	require func(wf.Ctx) bool, redirect, spent wf.State) scopeGraphWriter[S] {
	obs, head := gateTreeObs(epic), git.RevParse(scope.Worktree, "HEAD")
	d.Param("records")
	redirects, settled := d.Counter(name+"ScopeRedirects"), d.Counter(name+"ScopeRedirectsSettled")
	graded, gradedSettled := d.Counter(name+"ScopeGrades"), d.Counter(name+"ScopeGradesSettled")
	var redirected *wf.Compute[ScopeGraphRedirected[S], designGraphRedirect]
	// A fault in the agent's own proposal returns it to the agent with the
	// reason (sw-65vl); faults of the tree or the baseline stay quarantines.
	reject := func(reason string) error {
		if redirect != nil {
			return wf.RejectOf(redirect, reason)
		}
		return wf.Reject(reason)
	}
	prepare := wf.NewCompute[ScopeGraphPrepare[S]](d, func(c wf.Ctx) (designGraphCapture, error) {
		tree, err := readGateTree(c, obs)
		if err != nil {
			return designGraphCapture{}, err
		}
		before, p := baseline(c), plan(c)
		if p.Unavailable != "" {
			return designGraphCapture{}, reject(p.Unavailable)
		}
		if redirected != nil && c.Count(redirects) > c.Count(settled) {
			if err := checkGraphRedirect(wf.ComputedOf(c, redirected), p); err != nil {
				return designGraphCapture{}, reject(err.Error())
			}
		}
		if !before.Proposal {
			return designGraphCapture{Fault: "tracker baseline is unavailable"}, nil
		}
		if err := graphAuditBefore(before, tree); err != nil {
			return designGraphCapture{Fault: err.Error()}, nil
		}
		if err := designGraphCheckPlan(p, tree, require != nil && require(c)); err != nil {
			return designGraphCapture{}, reject(err.Error())
		}
		if scope.ValidatePlan != nil {
			if err := scope.ValidatePlan(c, p, tree); err != nil {
				return designGraphCapture{}, reject(err.Error())
			}
		}
		revision, err := wf.Observed(c, head)
		if err != nil || revision == "" {
			return designGraphCapture{}, fmt.Errorf("cannot read graph repair head: %w", err)
		}
		projection := scopeGraphProjection{Tree: tree}
		if len(p.SpecEdits) != 0 && scope.SpecTree != nil {
			projection.Specs = observeScopeDesignSpecTree(c, *scope.SpecTree)
		}
		i := graphScopeRequest(name, scope.request(c), revision, before, p, projection)
		if scope.Baseline != nil {
			i.Baseline = scope.Baseline(c)
		}
		return designGraphCapture{Root: tree.Root, Before: before, Plan: p, Input: i}, nil
	}).Observes(append([]wf.Reader{obs, head}, scope.Reads...)...)
	grade := wf.NewSub[ScopeGraphGrade[S]](d, scopeGradeGate(scope.VerifyBaseline), func(c wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: wf.ComputedOf(c, prepare).Input}
	})
	accepted, current := scopeGradeBaselineObservation(), topScopeSpecRead()
	apply := wf.NewCompute[ScopeGraphApply[S]](d, func(c wf.Ctx) (bool, error) {
		capture := wf.ComputedOf(c, prepare)
		tree, err := readGateTree(c, obs)
		if err != nil {
			return false, err
		}
		tip, err := wf.Observed(c, head)
		if err != nil {
			return false, err
		}
		decision := wf.ChildResult(c, grade)
		receipt := decision.Receipt
		if capture.Input.Head != tip || !maps.Equal(tree.prints(), capture.Before.Prints) ||
			(len(capture.Input.Next) != 0 && (!scopeGateMatches(capture.Input, receipt) || receipt.Route != "proceed")) ||
			capture.Input.Binding != graphScopeBinding(capture.Before, plan(c)) {
			return false, fmt.Errorf("tracker proposal or checkout changed after scope capture at %s", name)
		}
		if scope.VerifyBaseline && len(capture.Input.Next) != 0 {
			if err := checkScopeGateRelease(c, capture.Input, decision, accepted, current); err != nil {
				return false, err
			}
		}
		return true, nil
	}).Observes(obs, head)
	if scope.VerifyBaseline {
		apply.Observes(accepted, current)
	}
	readBack := wf.NewCompute[ScopeGraphReadBack[S]](d, func(c wf.Ctx) (bool, error) {
		if wf.EdgeOutcome(c).Failed() {
			return false, fmt.Errorf("tracker rejected an approved scope operation at %s", name)
		}
		tree, err := readGateTree(c, obs)
		if err != nil {
			return false, err
		}
		capture := wf.ComputedOf(c, prepare)
		if err := verifyDesignGraphWrite(capture.Before, tree, capture.Plan); err != nil {
			return false, err
		}
		if gate != nil {
			if lines := gateLinesOf(gate(tree)); len(lines) != 0 {
				return false, fmt.Errorf("%s", gateRefusalText(lines))
			}
		}
		if scope.AllowScope != nil {
			if err := scope.AllowScope(c, tree); err != nil {
				return false, err
			}
		}
		return true, nil
	}).Observes(obs)
	offers := prepare.To(grade, "grade the exact proposed tracker delta").With(graded.Inc())
	empty := prepare.To(apply, "no material tracker delta")
	unsafe := prepare.To(stop, "scope quarantine: tracker proposal could not be validated").Ends(scopeGraphHandback)
	prepare.Route(func(o designGraphCapture, _ wf.Ctx) wf.Edge[ScopeGraphPrepare[S]] {
		switch {
		case o.Fault != "" || slices.ContainsFunc(o.Input.UnresolvedIDs, scopeGradeCandidateFault):
			// Unprojected items are recorded as ungraded by the gate; only a
			// proposal that could not be read or validated is quarantined.
			return unsafe
		case len(o.Input.Next) == 0:
			return empty
		default:
			return offers
		}
	}, unsafe, empty, offers)
	redirectTarget := stop
	if redirect != nil {
		redirected = wf.NewCompute[ScopeGraphRedirected[S]](d, func(c wf.Ctx) (designGraphRedirect, error) {
			return designGraphRedirect{Prior: wf.ComputedOf(c, prepare).Plan, Receipt: wf.ChildResult(c, grade).Receipt, SettledAt: c.Count(settled)}, nil
		})
		redirected.Then(redirected.To(redirect, "propose the bounded replacement and retain approved work").With(redirects.Inc()))
		// With a spent state to route it, a spent budget is a refused
		// revision: the kept operations are written, the rest recorded open
		// (sw-tu03).
		if spent != nil {
			wf.MaxVisits(wf.Const(scopeGradeRedirectCap), redirected.To(spent, "scope redirect budget spent: write the kept operations, record the rest open"))
		} else {
			wf.MaxVisits(wf.Const(scopeGradeRedirectCap), redirected.To(stop, "scope redirect budget spent"))
		}
		redirectTarget = redirected
	}
	// An out-of-scope verdict returns the proposal to its agent once with the
	// grader's gaps, then hands back (sw-65vl).
	verdictTarget := wf.State(stop)
	if redirect != nil {
		verdict := wf.NewCompute[ScopeGraphVerdict[S]](d, func(c wf.Ctx) (scopeGateOutput, error) { return wf.ChildResult(c, grade), nil })
		handBack := verdict.To(stop, "scope grade did not release the tracker proposal").Ends(scopeGraphHandback)
		back := verdict.SendBack(redirect, "nothing in the tracker proposal is in scope: revise it",
			scopeVerdictReasons, wf.Const(1), handBack)
		verdict.Route(func(o scopeGateOutput, _ wf.Ctx) wf.Edge[ScopeGraphVerdict[S]] {
			if scopeVerdictStop(o) {
				return back
			}
			return handBack
		}, back, handBack)
		verdictTarget = verdict
	}
	redirectEdge := grade.To(redirectTarget, "scope returned the tracker proposal for narrowing")
	if redirect == nil {
		redirectEdge = redirectEdge.Ends(scopeGraphHandback)
	}
	grade.Exits(
		wf.OnExit[ScopeGradeProceed](grade.To(apply, "scope approved the exact tracker delta")),
		wf.OnExit[ScopeGradeRedirect](redirectEdge),
		wf.OnExit[ScopeGradeStop](scopeGraphStopEdge(grade, verdictTarget, stop)),
	)
	write := apply.To(readBack, "apply and re-read only the approved tracker delta")
	apply.Route(func(_ bool, c wf.Ctx) wf.Edge[ScopeGraphApply[S]] {
		capture := wf.ComputedOf(c, prepare)
		decision := wf.ChildResult(c, grade)
		receipt := decision.Receipt.CandidateID
		var effects []wf.Effect
		for _, edit := range capture.Plan.SpecEdits {
			effects = append(effects, scopeDesignSpecEditEffect(capture.Input.Head, receipt, edit))
		}
		effects = append(effects, designGraphEffects(capture.Root, receipt, capture.Plan)...)
		for range max(0, c.Count(redirects)-c.Count(settled)) {
			effects = append(effects, settled.Inc())
		}
		for range max(0, c.Count(graded)-c.Count(gradedSettled)) {
			effects = append(effects, gradedSettled.Inc())
		}
		return write.With(effects...)
	}, write.With(append([]wf.Effect{scopeDesignSpecEditEffect("{head}", "{receipt}", designScopedSpecEdit{Path: "{spec.path}"})}, append(designGraphDeclared(epic), settled.Inc(), gradedSettled.Inc())...)...))
	held := wf.NewCompute[ScopeGraphHeld[S]](d, func(c wf.Ctx) (scopeHeldNote, error) {
		tree, err := readGateTree(c, obs)
		return scopeHeldNote{Note: scopeGraphHeldNote(wf.ComputedOf(c, prepare).Plan, tree, err)}, nil
	}).Observes(obs)
	heldStop := held.To(stop, "approved tracker writes stopped: name what was written").Ends(scopeGraphHandback)
	held.Route(func(o scopeHeldNote, _ wf.Ctx) wf.Edge[ScopeGraphHeld[S]] {
		return heldStop.With(setRunField(wf.KeyOf("scope-graph-held", "{slug}", name), "scopeGrade", o.Note))
	}, heldStop.With(setRunField(wf.KeyOf("scope-graph-held", "{slug}", name), "scopeGrade", "{scopeGrade}")))
	unnoted := held.To(stop, "approved tracker writes stopped: the note could not be written").Ends(scopeGraphHandback)
	held.Retry(wf.Attempts(1, unnoted).OnClass(wf.Unavailable, unnoted).
		OnClass(wf.Blocked, held.To(stop, "approved tracker writes stopped: the note write was blocked").Ends(scopeGraphHandback)))
	for _, retry := range []func(){
		func() { prepare.Retry(wf.Attempts(1, prepare.To(stop, "scope capture unavailable"))) },
		func() {
			apply.Retry(wf.Attempts(1, apply.To(stop, "scope receipt or tracker no longer matches")).OnClass(wf.Blocked, apply.To(held, "scope tracker write failed").Ends(scopeGraphHandback)))
		},
		func() {
			readBack.Retry(wf.Attempts(1, readBack.To(held, "tracker read-back failed: scope quarantine").Ends(scopeGraphHandback)).
				OnClass(wf.Blocked, readBack.To(held, "approved tracker continuation was blocked").Ends(scopeGraphHandback)))
		},
	} {
		retry()
	}
	return scopeGraphWriter[S]{Prepare: prepare, Done: readBack, Redirect: redirected, settled: settled,
		grade: grade, redirects: redirects, graded: graded, gradedSettled: gradedSettled,
		tree: obs, scope: scope, baseline: baseline, require: require, gate: gate}
}

// scopeGraphFormCheck refuses, at submission, a scoped writer's proposal
// that ScopeGraphPrepare would otherwise quarantine for its form, so the live
// agent gets a refusal it can correct instead of a parked design (spw-du2a;
// guidance, not containment). Prepare keeps designGraphCheckPlan as the
// backstop for faults that depend on the tree.
func scopeGraphFormCheck[O any](enabled bool, plan func(O, wf.Ctx) designGraphPlan, require func(wf.Ctx) bool, good, bad O, refusal string) []wf.Check[O] {
	if !enabled {
		return nil
	}
	return []wf.Check[O]{wf.Checkf("scoped-graph-form", func(o O, c wf.Ctx) error {
		return designGraphCheckForm(plan(o, c), require != nil && require(c))
	}).Accepts(good).Refuses(bad, refusal)}
}

// scopeGraphExampleOps are a valid and an invalid proposal for check examples.
var (
	scopeGraphExampleGood = []designGraphOp{{Kind: "add-dependency", ID: "spw-example.2", Endpoint: "spw-example.1",
		Artifact: "api", Behavior: "orders the consumer after its producer",
		Obligation: &Obligation{Requirement: "R1", Failure: "the consumer runs first", DirectCheck: "run the consumer after the producer"}}}
	scopeGraphExampleBad     = []designGraphOp{{Kind: "create-task", ID: "spw-example.3", Parent: "spw-example", Behavior: "adds a task"}}
	scopeGraphExampleRefusal = "invalid typed task payload for spw-example.3: give parent, item.title and item.description"
)
