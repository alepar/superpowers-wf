package superauto

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	MaxTaskNodes                 = 20
	MaxTaskDepth                 = 20 // TaskGraph inserts T-land after each T, doubling chain depth to <= 2*MaxTaskDepth.
	maxRequirementChecklistItems = 40
)

var reqIDRE = regexp.MustCompile(`^R[1-9][0-9]*$`)

func cleanRequirementChecklist(items []RequirementItem) []RequirementItem {
	var out []RequirementItem
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		id := strings.ToUpper(strings.TrimSpace(item.ID))
		text := oneLine(item.Text)
		if id == "" || text == "" {
			continue
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, RequirementItem{ID: id, Text: text})
		}
	}
	return out
}

func cleanStringList(items []string) []string {
	var out []string
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		s := oneLine(raw)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if !seen[key] {
			seen[key] = true
			out = append(out, s)
		}
	}
	return out
}

func formatRequirementChecklist(items []RequirementItem) string {
	cleaned := cleanRequirementChecklist(items)
	if len(cleaned) == 0 {
		return ""
	}
	var b strings.Builder
	for i, item := range cleaned {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s: %s", item.ID, item.Text)
	}
	return b.String()
}

// diffRequirementChecklist returns items from prior whose ID is absent from next.
// Clarifying or rewording Text while preserving ID is not a dropped requirement.
func diffRequirementChecklist(prior, next []RequirementItem) []RequirementItem {
	if len(prior) == 0 {
		return nil
	}
	present := make(map[string]bool, len(next))
	for _, item := range next {
		if id := strings.ToUpper(strings.TrimSpace(item.ID)); id != "" {
			present[id] = true
		}
	}
	var dropped []RequirementItem
	seen := make(map[string]bool, len(prior))
	for _, item := range prior {
		id := strings.ToUpper(strings.TrimSpace(item.ID))
		text := oneLine(item.Text)
		if id == "" || present[id] || seen[id] {
			continue
		}
		seen[id] = true
		dropped = append(dropped, RequirementItem{ID: id, Text: text})
	}
	return dropped
}

// designPlanCheck returns the inline wf.Checkf for Design and DesignRefine.
// Validates:
//   - If RequirementConflict != nil: conflict fields are valid.
//   - Else: non-empty valid relative SpecPath, non-empty Summary,
//     1 <= len(Tasks) <= 20, unique task IDs, non-empty Title/Goal/Paths,
//     acyclic After edges referencing declared task IDs.
func designPlanCheck() wf.Check[DesignPlan] {
	spec := form.MustParse[form.RepoPath]("docs/superpowers/specs/demo/demo-design.md")
	validExample := DesignPlan{
		SpecPath: &spec,
		Summary:  "Implement demo module and tests.",
		Tasks: []TaskSpec{{
			ID:    "T1",
			Title: "Implement core",
			Goal:  "Add core implementation and unit tests.",
			Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("core.go")},
		}},
	}
	return wf.Checkf("design-plan-schema", func(p DesignPlan, _ wf.Ctx) error {
		return checkDesignPlan(p)
	}).
		Accepts(validExample).
		Refuses(DesignPlan{}, "specPath is required")
}

// designTrimRequiresStagedSpec reports whether a DesignTrimResult removes any
// task from prior or marks any mechanism/item as "removed" in decisions.
func designTrimRequiresStagedSpec(r DesignTrimResult, prior DesignPlan) bool {
	for _, dec := range r.Decisions {
		if dec.Action == "removed" {
			return true
		}
	}
	if len(prior.Tasks) == 0 {
		return false
	}
	present := make(map[string]bool, len(r.Plan.Tasks))
	for _, task := range r.Plan.Tasks {
		present[task.ID] = true
	}
	for _, task := range prior.Tasks {
		if !present[task.ID] {
			return true
		}
	}
	return len(r.Plan.Tasks) != len(prior.Tasks)
}

func observeDesignTrimSpec() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run(
		"bash", "-c",
		`if [ -s "$1" ]; then printf present; else printf absent; fi`,
		"check-design-trim-spec",
		inRecords(DesignTrimSpecPath),
	).In("."))
}

// versionedTrimSpecPath derives a unique sibling repo-relative spec path for
// trimVisit (e.g. "docs/specs/design.md" -> "docs/specs/design-trim-1.md"),
// stripping any prior "-trim-<N>" suffix so repeated passes do not nest.
func versionedTrimSpecPath(priorSpec string, trimVisit int) string {
	dir := path.Dir(priorSpec)
	base := path.Base(priorSpec)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if idx := strings.LastIndex(stem, "-trim-"); idx > 0 {
		suffix := stem[idx+len("-trim-"):]
		allDigits := len(suffix) > 0
		for i := 0; i < len(suffix); i++ {
			if suffix[i] < '0' || suffix[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			stem = stem[:idx]
		}
	}
	name := fmt.Sprintf("%s-trim-%d%s", stem, trimVisit, ext)
	if dir == "." || dir == "" {
		return name
	}
	return path.Join(dir, name)
}

// designTrimCheck validates DesignTrimResult: valid resulting DesignPlan bound
// to either the prior spec path (no removals) or DesignTrimPrep's unique
// versioned TrimSpecPath (required whenever any task or mechanism is removed),
// at least one per-item decision, and a non-empty staged spec at TRIM_SPEC_PATH
// whenever the versioned path is selected or any item is removed.
func designTrimCheck[S any](prepState *wf.Compute[S, designTrimPrepOut]) wf.Check[DesignTrimResult] {
	spec := form.MustParse[form.RepoPath]("docs/superpowers/specs/demo/demo-design.md")
	validPlan := DesignPlan{
		SpecPath: &spec,
		Summary:  "Implement demo module and tests.",
		Tasks: []TaskSpec{{
			ID:    "T1",
			Title: "Implement core",
			Goal:  "Add core implementation and unit tests.",
			Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("core.go")},
		}},
	}
	validExample := DesignTrimResult{
		Plan: validPlan,
		Decisions: []DesignTrimDecision{{
			Item:        "T1",
			Requirement: "Goal: implement demo module",
			Action:      "kept",
			Reason:      "Removing T1 leaves the requested demo module unimplemented.",
		}},
	}
	stagedObs := observeDesignTrimSpec()
	return wf.Checkf("design-trim-schema", func(r DesignTrimResult, c wf.Ctx) error {
		if r.Plan.RequirementConflict != nil {
			return fmt.Errorf("plan: requirementConflict is not allowed in design trim; record disagreements instead")
		}
		if err := checkDesignPlan(r.Plan); err != nil {
			return fmt.Errorf("plan: %w", err)
		}
		if len(r.Decisions) == 0 {
			return fmt.Errorf("decisions must contain at least one checked item")
		}
		for i, dec := range r.Decisions {
			if strings.TrimSpace(dec.Item) == "" {
				return fmt.Errorf("decision[%d]: item is required", i)
			}
			if strings.TrimSpace(dec.Requirement) == "" {
				return fmt.Errorf("decision[%d]: requirement is required", i)
			}
			if dec.Action != "removed" && dec.Action != "kept" {
				return fmt.Errorf("decision[%d]: action must be removed or kept", i)
			}
			if strings.TrimSpace(dec.Reason) == "" {
				return fmt.Errorf("decision[%d]: reason is required", i)
			}
		}
		var prior DesignPlan
		var priorSpec, versionedSpec string
		if prepState != nil && c != nil {
			prep := wf.ComputedOf(c, prepState)
			prior = prep.PriorPlan
			priorSpec = prep.SpecPath
			versionedSpec = prep.TrimSpecPath
		}
		if dropped := diffRequirementChecklist(prior.RequirementChecklist, r.Plan.RequirementChecklist); len(dropped) > 0 {
			hasDisagreementNote := false
			for _, d := range r.Disagreements {
				if strings.TrimSpace(d) != "" {
					hasDisagreementNote = true
					break
				}
			}
			if !hasDisagreementNote {
				labels := make([]string, len(dropped))
				for i, d := range dropped {
					labels[i] = d.ID + ": " + d.Text
				}
				return fmt.Errorf("plan.requirementChecklist dropped %d prior requirement(s) (%s) without noting why in disagreements; preserve prior requirement IDs or record an explicit note in disagreements",
					len(dropped), strings.Join(labels, "; "))
			}
		}
		requiresRemoval := designTrimRequiresStagedSpec(r, prior)
		gotSpec := r.Plan.SpecPathString()
		if priorSpec != "" {
			if requiresRemoval {
				if gotSpec != versionedSpec {
					return fmt.Errorf("plan.specPath %q must equal versioned trim spec path %q when removing items", gotSpec, versionedSpec)
				}
			} else if gotSpec != priorSpec && gotSpec != versionedSpec {
				return fmt.Errorf("plan.specPath %q must match prior spec path %q or versioned trim spec path %q", gotSpec, priorSpec, versionedSpec)
			}
		}
		needsStaged := requiresRemoval || (versionedSpec != "" && gotSpec == versionedSpec)
		if needsStaged {
			if c == nil {
				return fmt.Errorf("revised spec requires a non-empty file written to TRIM_SPEC_PATH")
			}
			res, err := wf.Observed(c, stagedObs)
			if err != nil {
				return fmt.Errorf("check staged spec at TRIM_SPEC_PATH: %w", err)
			}
			if res.Exit != 0 || strings.TrimSpace(res.Stdout) != "present" {
				return fmt.Errorf("revised spec requires a non-empty file written to TRIM_SPEC_PATH")
			}
		}
		return nil
	}).
		Observes(stagedObs).
		Accepts(validExample, wf.ExampleObserved(stagedObs, shell.Result{Exit: 0, Stdout: "absent"})).
		Refuses(DesignTrimResult{Plan: validPlan}, "decisions must contain at least one checked item")
}

func checkDesignPlan(p DesignPlan) error {
	if p.RequirementConflict != nil {
		return p.RequirementConflict.check()
	}
	if p.SpecPath == nil || p.SpecPath.IsZero() {
		return fmt.Errorf("specPath is required")
	}
	if strings.TrimSpace(p.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if len(p.RequirementChecklist) > maxRequirementChecklistItems {
		return fmt.Errorf("requirementChecklist has %d items, max is %d", len(p.RequirementChecklist), maxRequirementChecklistItems)
	}
	seenReqID := make(map[string]bool, len(p.RequirementChecklist))
	for i, req := range p.RequirementChecklist {
		id := strings.TrimSpace(req.ID)
		if !reqIDRE.MatchString(id) {
			return fmt.Errorf("requirementChecklist[%d]: id %q must match R1, R2, ...", i, req.ID)
		}
		if seenReqID[id] {
			return fmt.Errorf("requirementChecklist[%d]: duplicate requirement id %q", i, id)
		}
		seenReqID[id] = true
		if strings.TrimSpace(req.Text) == "" {
			return fmt.Errorf("requirementChecklist[%d] (%s): text cannot be blank", i, id)
		}
	}
	if len(p.Tasks) == 0 {
		return fmt.Errorf("tasks must contain 1 to %d items unless requirementConflict is set", MaxTaskNodes)
	}
	if len(p.Tasks) > MaxTaskNodes {
		return fmt.Errorf("tasks has %d items, max is %d", len(p.Tasks), MaxTaskNodes)
	}
	byID := make(map[string]int, len(p.Tasks))
	for i, task := range p.Tasks {
		id := strings.TrimSpace(task.ID)
		if id == "" {
			return fmt.Errorf("task %d: id is required", i)
		}
		if strings.HasSuffix(strings.ToLower(id), "-land") {
			return fmt.Errorf("task %q cannot end with \"-land\" (reserved for serialized landing nodes)", task.ID)
		}
		if _, dup := byID[task.ID]; dup {
			return fmt.Errorf("duplicate task id %q", task.ID)
		}
		byID[task.ID] = i
		if strings.TrimSpace(task.Title) == "" {
			return fmt.Errorf("task %q: title is required", task.ID)
		}
		if strings.TrimSpace(task.Goal) == "" {
			return fmt.Errorf("task %q: goal is required", task.ID)
		}
		if len(task.Paths) == 0 {
			return fmt.Errorf("task %q: at least one repo-relative path is required", task.ID)
		}
		for j, path := range task.Paths {
			if path.IsZero() {
				return fmt.Errorf("task %q path %d is empty", task.ID, j)
			}
		}
		if err := checkTaskEffort(task.Effort); err != nil {
			return fmt.Errorf("task %q: %w", task.ID, err)
		}
	}
	if cid := strings.TrimSpace(p.ContractTaskID); cid != "" {
		idx, ok := byID[cid]
		if !ok {
			return fmt.Errorf("contractTaskId %q does not match any declared task id", cid)
		}
		if len(p.Tasks[idx].After) > 0 {
			return fmt.Errorf("contractTaskId %q must have no After dependencies (wave-0 root)", cid)
		}
	}
	// Verify After edges reference declared IDs and are acyclic.
	adj := make(map[string][]string, len(p.Tasks))
	inDeg := make(map[string]int, len(p.Tasks))
	for _, task := range p.Tasks {
		seenDep := map[string]bool{}
		for _, dep := range task.After {
			if dep == task.ID {
				return fmt.Errorf("task %q cannot depend on itself", task.ID)
			}
			if _, ok := byID[dep]; !ok {
				return fmt.Errorf("task %q depends on unknown task %q", task.ID, dep)
			}
			if !seenDep[dep] {
				seenDep[dep] = true
				adj[dep] = append(adj[dep], task.ID)
				inDeg[task.ID]++
			}
		}
	}
	depth := make(map[string]int, len(p.Tasks))
	var queue []string
	for _, task := range p.Tasks {
		if inDeg[task.ID] == 0 {
			depth[task.ID] = 1
			queue = append(queue, task.ID)
		}
	}
	visited := 0
	maxDepth := 0
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		visited++
		if depth[u] > maxDepth {
			maxDepth = depth[u]
		}
		for _, v := range adj[u] {
			if depth[u]+1 > depth[v] {
				depth[v] = depth[u] + 1
			}
			inDeg[v]--
			if inDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if visited != len(p.Tasks) {
		return fmt.Errorf("task After dependencies contain a cycle")
	}
	if maxDepth > MaxTaskDepth {
		return fmt.Errorf("task chain depth %d exceeds max %d", maxDepth, MaxTaskDepth)
	}
	return nil
}

// formatDesignFindings renders confirmed design roast findings as plain text for DesignRefine.
func formatDesignFindings(r RoastResult) string {
	var b strings.Builder
	for i, f := range r.Report.Confirmed {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "- [%s] %s — %s\n  Evidence: %s", f.Severity, f.Location, f.Claim, f.Evidence)
	}
	if b.Len() == 0 {
		return "none"
	}
	return b.String()
}

const (
	designGateQuestion      = "Review the presented design brief (design-gate-<N>.md). Approve to proceed, revise (to include feedback, write design-feedback-<N>.md in the same records directory as the presented brief before answering revise), or abort?"
	atomicWriteRecordScript = `set -euo pipefail
mkdir -p "$(dirname "$1")"
cat > "$1.tmp" && mv "$1.tmp" "$1"`
)

type designExitOut struct {
	Interactive bool   `json:"interactive"`
	Visit       int    `json:"visit"`
	SpecPath    string `json:"specPath"`
	Brief       string `json:"brief,omitempty"`
}

type designFeedbackOut struct {
	Feedback string `json:"feedback,omitempty"`
}

type designStepBackAdvice struct {
	Diagnosis           string               `json:"diagnosis" description:"Root architectural, scope, or structural cause behind the design roast findings."`
	Guidance            string               `json:"guidance" description:"Concrete structural guidance for revising the spec and task DAG without oscillating or over-engineering."`
	RequirementConflict *RequirementConflict `json:"requirementConflict,omitempty" description:"Set only when the findings stem from an irreducible requirement contradiction."`
}

func designStepBackCheck() wf.Check[designStepBackAdvice] {
	return wf.Checkf("design-step-back-schema", func(a designStepBackAdvice, _ wf.Ctx) error {
		if a.RequirementConflict != nil {
			return a.RequirementConflict.check()
		}
		if strings.TrimSpace(a.Diagnosis) == "" {
			return fmt.Errorf("diagnosis is required unless requirementConflict is set")
		}
		if strings.TrimSpace(a.Guidance) == "" {
			return fmt.Errorf("guidance is required unless requirementConflict is set")
		}
		return nil
	}).
		Accepts(designStepBackAdvice{
			Diagnosis: "Two sections define incompatible config parsing contracts.",
			Guidance:  "Consolidate config parsing in T1 and delete the duplicate adapter.",
		}).
		Refuses(designStepBackAdvice{}, "diagnosis is required unless requirementConflict is set")
}

func newDesignStepBackAgent[S any](d *wf.Def) *wf.Agent[S, designStepBackAdvice] {
	return wf.NewAgent[S, designStepBackAdvice](d).
		Dispatch(wf.ModelTier(wf.TierStrong), wf.NoMCP()).
		Labels("roast", "roast-design")
}

type designRoastGateOut struct {
	Actionable bool       `json:"actionable"`
	StepBack   bool       `json:"stepBack,omitempty"`
	Round      int        `json:"round"`
	SpecPath   string     `json:"specPath"`
	PriorPlan  DesignPlan `json:"priorPlan"`
	Report     string     `json:"report"`
}

func buildDesignRoastGate(r RoastResult, hasRefuted bool, refutedSummary string, plan DesignPlan, round int, enableStepBack bool, stepBackCount int) designRoastGateOut {
	report := r.ReportMarkdown
	if refutedSummary != "" {
		if strings.TrimSpace(report) != "" {
			report += "\n\n" + refutedSummary
		} else {
			report = refutedSummary
		}
	}
	actionable := r.Blocking > 0 || r.ShouldFix > 0 || hasRefuted
	return designRoastGateOut{
		Actionable: actionable,
		StepBack:   actionable && enableStepBack && stepBackCount < round,
		Round:      round,
		SpecPath:   plan.SpecPathString(),
		PriorPlan:  plan,
		Report:     report,
	}
}

type designRefinePrepOut struct {
	SpecPath          string     `json:"specPath"`
	PriorPlan         DesignPlan `json:"priorPlan"`
	Findings          string     `json:"findings,omitempty"`
	Feedback          string     `json:"feedback,omitempty"`
	StepBackDiagnosis string     `json:"stepBackDiagnosis,omitempty"`
	StepBackGuidance  string     `json:"stepBackGuidance,omitempty"`
	SnapshotRecord    string     `json:"snapshotRecord,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._-]*$|^$"`
	SnapshotSpecRel   string     `json:"snapshotSpecRel,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$|^$"`
	SnapshotRound     int        `json:"snapshotRound"`
}

func renderDesignGateBrief(p DesignPlan, worktree string, visit int, disagreements ...string) string {
	var b strings.Builder
	b.WriteString("# Design Gate Brief\n\n")
	if sp := p.SpecPathString(); sp != "" {
		if worktree != "" && !strings.HasPrefix(sp, "/") && !strings.HasPrefix(sp, worktree+"/") {
			sp = path.Join(worktree, sp)
		}
		fmt.Fprintf(&b, "- Spec: `%s`\n", sp)
	}
	if s := strings.TrimSpace(p.Summary); s != "" {
		fmt.Fprintf(&b, "- Summary: %s\n", oneLine(s))
	}
	if cid := strings.TrimSpace(p.ContractTaskID); cid != "" {
		fmt.Fprintf(&b, "- Contract skeleton task: `%s`\n", cid)
	}
	fmt.Fprintf(&b, "- Feedback file for `revise`: `design-feedback-%d.md` (in this same records directory)\n", visit)
	if reqs := cleanRequirementChecklist(p.RequirementChecklist); len(reqs) > 0 {
		b.WriteString("\n## Requirements\n\n")
		for _, req := range reqs {
			fmt.Fprintf(&b, "- %s: %s\n", req.ID, req.Text)
		}
	}
	b.WriteString("\n## Tasks\n\n")
	if len(p.Tasks) == 0 {
		b.WriteString("- (none)\n")
	} else {
		for _, t := range p.Tasks {
			paths := make([]string, len(t.Paths))
			for i, rp := range t.Paths {
				paths[i] = rp.String()
			}
			after := "none"
			if len(t.After) > 0 {
				after = strings.Join(t.After, ", ")
			}
			fmt.Fprintf(&b, "- `%s`: %s (after: %s; paths: %s)\n", t.ID, oneLine(t.Title), after, strings.Join(paths, ", "))
		}
	}
	if len(disagreements) > 0 {
		b.WriteString("\n## Trim Disagreements\n\n")
		for _, d := range disagreements {
			if s := strings.TrimSpace(d); s != "" {
				fmt.Fprintf(&b, "- %s\n", oneLine(s))
			}
		}
	}
	return b.String()
}

func writeDesignGateBriefEffect() wf.Effect {
	return shell.Effect(
		wf.KeyWith("design-gate-brief", wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{visit}")),
		shell.RunWith("bash", "-c", atomicWriteRecordScript, "design-gate-brief", effectRecordPath(DesignGateBriefPath)).WithStdinTemplate(wf.Template("{brief}")),
	)
}

func observeDesignFeedback() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", `if [ -f "$1" ]; then cat "$1"; fi`, "read-design-feedback", inRecords(DesignFeedbackPath)).In("."))
}

func readDesignFeedback(c wf.Ctx, feedbackObs wf.Observation[shell.Result]) (designFeedbackOut, error) {
	res, err := wf.Observed(c, feedbackObs)
	if err != nil {
		return designFeedbackOut{}, err
	}
	if res.Exit != 0 {
		return designFeedbackOut{}, fmt.Errorf("read design feedback failed (exit %d): %s", res.Exit, strings.TrimSpace(res.Stderr))
	}
	return designFeedbackOut{Feedback: strings.TrimSpace(res.Stdout)}, nil
}

type designTrimPrepOut struct {
	SpecPath        string     `json:"specPath"`
	TrimSpecPath    string     `json:"trimSpecPath"`
	PriorPlan       DesignPlan `json:"priorPlan"`
	AfterRefine     bool       `json:"afterRefine,omitempty"`
	TargetTrimCount int        `json:"targetTrimCount"`
	TrimVisit       int        `json:"trimVisit"`
}

type designTrimPromoteOut struct {
	TrimSpecTarget string `json:"trimSpecTarget" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	TrimVisit      int    `json:"trimVisit"`
	PromoteSpec    bool   `json:"promoteSpec"`
}

func buildDesignTrimPromote(prep designTrimPrepOut, res DesignTrimResult, stagedPresent bool) (designTrimPromoteOut, error) {
	requiresRemoval := designTrimRequiresStagedSpec(res, prep.PriorPlan)
	gotSpec := res.Plan.SpecPathString()
	promote := gotSpec == prep.TrimSpecPath
	if requiresRemoval && !promote {
		return designTrimPromoteOut{}, fmt.Errorf("design trim plan.specPath %q must equal versioned path %q when removing items", gotSpec, prep.TrimSpecPath)
	}
	if !promote && gotSpec != prep.SpecPath {
		return designTrimPromoteOut{}, fmt.Errorf("design trim plan.specPath %q does not match prior %q or versioned %q", gotSpec, prep.SpecPath, prep.TrimSpecPath)
	}
	if promote && !stagedPresent {
		return designTrimPromoteOut{}, fmt.Errorf("revised spec requires a non-empty file written to TRIM_SPEC_PATH")
	}
	target, err := form.Parse[form.RepoPath](prep.TrimSpecPath)
	if err != nil {
		return designTrimPromoteOut{}, fmt.Errorf("invalid versioned trim spec path %q: %w", prep.TrimSpecPath, err)
	}
	return designTrimPromoteOut{
		TrimSpecTarget: target.String(),
		TrimVisit:      prep.TrimVisit,
		PromoteSpec:    promote,
	}, nil
}

func buildDesignTrimPrep(plan DesignPlan, afterRefine bool, appliedCount, trimVisit int) designTrimPrepOut {
	priorSpec := plan.SpecPathString()
	return designTrimPrepOut{
		SpecPath:        priorSpec,
		TrimSpecPath:    versionedTrimSpecPath(priorSpec, trimVisit),
		PriorPlan:       plan,
		AfterRefine:     afterRefine,
		TargetTrimCount: appliedCount + 1,
		TrimVisit:       trimVisit,
	}
}

const copyTrimSpecScript = `set -euo pipefail
cand="$1"
wt="$2"
spec_rel="$3"
dest="$wt/$spec_rel"
owner="$cand.owner"

if [ ! -s "$cand" ]; then
  echo "missing or empty staged spec at $cand" >&2
  exit 1
fi

py_id='import os, sys; st = os.lstat(sys.argv[1]); print(str(st.st_dev) + ":" + str(st.st_ino))'

in_git=0
cand_blob=""
if git -C "$wt" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  in_git=1
  cand_blob="$(git -C "$wt" hash-object "$cand")"
else
  cand_blob="$(sha256sum "$cand" | cut -d' ' -f1)"
fi

idx_blob=""
head_exists=0
head_blob=""
if [ "$in_git" = "1" ]; then
  if git -C "$wt" cat-file -e "HEAD:$spec_rel" 2>/dev/null; then
    head_exists=1
    head_blob="$(git -C "$wt" rev-parse "HEAD:$spec_rel" 2>/dev/null || true)"
  fi
  idx_line="$(git -C "$wt" ls-files --stage -- ":(literal)$spec_rel" 2>/dev/null | head -n 1 || true)"
  if [ -n "$idx_line" ]; then
    set -- $idx_line
    idx_blob="$2"
  fi
fi

if [ -f "$owner" ]; then
  read -r owner_blob owner_id < "$owner" || true
  if [ "$owner_blob" != "$cand_blob" ] || [ -z "$owner_id" ]; then
    echo "ownership marker mismatch for $spec_rel" >&2
    exit 1
  fi
  if [ -n "$idx_blob" ] && [ "$idx_blob" != "$cand_blob" ]; then
    echo "versioned trim spec $spec_rel has different staged content in index" >&2
    exit 1
  fi
  if [ "$head_exists" = "1" ] && [ "$head_blob" != "$cand_blob" ]; then
    echo "versioned trim spec $spec_rel already belongs to HEAD with different content" >&2
    exit 1
  fi
  if [ -e "$dest" ] || [ -L "$dest" ]; then
    if [ -f "$dest" ] && [ ! -L "$dest" ] && [ "$(python3 -c "$py_id" "$dest")" = "$owner_id" ] && cmp -s "$cand" "$dest"; then
      exit 0
    fi
    echo "versioned trim spec $spec_rel exists and is not owned by this attempt" >&2
    exit 1
  fi
else
  if [ -e "$dest" ] || [ -L "$dest" ]; then
    echo "versioned trim spec $spec_rel already exists" >&2
    exit 1
  fi
  if [ "$head_exists" = "1" ]; then
    echo "versioned trim spec $spec_rel already belongs to HEAD" >&2
    exit 1
  fi
  if [ -n "$idx_blob" ]; then
    echo "versioned trim spec $spec_rel already has an index entry" >&2
    exit 1
  fi
fi

mkdir -p "$(dirname "$dest")"
tmp="$dest.tmp.$$"
own_tmp="$owner.tmp.$$"
trap 'rm -f "$tmp" "$own_tmp"' EXIT
cp "$cand" "$tmp"
tmp_id="$(python3 -c "$py_id" "$tmp")"
printf '%s %s\n' "$cand_blob" "$tmp_id" > "$own_tmp"
mv "$own_tmp" "$owner"
if ! python3 -c 'import os, sys; os.link(sys.argv[1], sys.argv[2])' "$tmp" "$dest" 2>/dev/null; then
  rm -f "$owner"
  echo "versioned trim spec $spec_rel appeared concurrently or is a directory" >&2
  exit 1
fi`

const cleanupTrimSpecScript = `set -euo pipefail
cand="$1"
wt="$2"
spec_rel="$3"
owner="$cand.owner"

if [ ! -s "$cand" ] || [ ! -f "$owner" ]; then
  exit 0
fi

py_id='import os, sys; st = os.lstat(sys.argv[1]); print(str(st.st_dev) + ":" + str(st.st_ino))'

dest="$wt/$spec_rel"
in_git=0
cand_blob=""
if git -C "$wt" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  in_git=1
  cand_blob="$(git -C "$wt" hash-object "$cand")"
else
  cand_blob="$(sha256sum "$cand" | cut -d' ' -f1)"
fi

read -r owner_blob owner_id < "$owner" || true
if [ "$owner_blob" != "$cand_blob" ] || [ -z "$owner_id" ]; then
  exit 0
fi

dest_owned=0
if [ -e "$dest" ] || [ -L "$dest" ]; then
  if [ -f "$dest" ] && [ ! -L "$dest" ] && [ "$(python3 -c "$py_id" "$dest")" = "$owner_id" ] && cmp -s "$cand" "$dest"; then
    dest_owned=1
  else
    # Destination is not the file we linked; leave both destination and index untouched.
    rm -f "$owner"
    exit 0
  fi
fi

if [ "$in_git" = "1" ]; then
  if git -C "$wt" cat-file -e "HEAD:$spec_rel" 2>/dev/null; then
    exit 0
  fi
  idx_line="$(git -C "$wt" ls-files --stage -- ":(literal)$spec_rel" 2>/dev/null | head -n 1 || true)"
  idx_blob=""
  if [ -n "$idx_line" ]; then
    set -- $idx_line
    idx_blob="$2"
  fi
  if [ -n "$idx_blob" ] && [ "$idx_blob" = "$cand_blob" ]; then
    git -C "$wt" rm -q -f --cached -- ":(literal)$spec_rel"
  fi
fi

if [ "$dest_owned" = "1" ]; then
  rm -f "$dest"
fi
rm -f "$owner"`

func copyTrimSpecEffect() wf.Effect {
	return shell.Effect(
		wf.KeyWith("design-trim-copy", wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{trimVisit}")),
		shell.RunWith(
			"bash", "-c", copyTrimSpecScript, "design-trim-copy",
			effectRecordPath(DesignTrimSpecPath),
			wf.PathText("{integrationWorktree}"),
			wf.Template("{trimSpecTarget}"),
		),
	)
}

func commitTrimSpecEffect() wf.Effect {
	return git.Commit(
		wf.KeyWith("design-trim-commit", wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{trimVisit}")),
		"{integrationWorktree}",
		"docs: trim design spec",
		"{trimSpecTarget}",
	).
		WithTemplateArg(wf.Template("{integrationWorktree}"), "worktree").
		WithTemplateArg(wf.Template("{trimSpecTarget}"), "paths", "0")
}

func cleanupTrimSpecEffect() wf.Effect {
	return shell.Effect(
		wf.KeyWith("design-trim-cleanup", wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{trimVisit}")),
		shell.RunWith(
			"bash", "-c", cleanupTrimSpecScript, "design-trim-cleanup",
			effectRecordPath(DesignTrimSpecPath),
			wf.PathText("{integrationWorktree}"),
			wf.Template("{trimSpecTarget}"),
		),
	)
}

const snapshotDesignSpecScript = `set -euo pipefail
wt="$1"
spec_rel="$2"
dst="$3"
src="$wt/$spec_rel"
mkdir -p "$(dirname "$dst")"
if [ -f "$src" ]; then
  cp "$src" "$dst.tmp" && mv "$dst.tmp" "$dst"
fi`

func snapshotDesignSpecEffect() wf.Effect {
	return shell.Effect(
		wf.KeyWith("design-spec-snapshot", wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{snapshotRound}")),
		shell.RunWith(
			"bash", "-c", snapshotDesignSpecScript, "design-spec-snapshot",
			wf.PathText("{integrationWorktree}"),
			wf.Template("{snapshotSpecRel}"),
			effectRecordPath(DesignSpecSnapshotPath),
		),
	)
}

func designSpecSnapshotRecord(round int) string {
	return "design-spec-r" + itoa(round) + ".md"
}

func buildDesignRefinePrep(
	plan DesignPlan,
	findings string,
	reviseCount int,
	feedback string,
	roastRound int,
	maxRoastRounds int,
	stepBackValid bool,
	stepBack designStepBackAdvice,
) designRefinePrepOut {
	if roastRound < 1 {
		roastRound = 1
	}
	out := designRefinePrepOut{
		SpecPath:      plan.SpecPathString(),
		PriorPlan:     plan,
		SnapshotRound: roastRound,
	}
	if reviseCount > 0 {
		out.Feedback = feedback
		return out
	}
	out.Findings = findings
	if stepBackValid && stepBack.RequirementConflict == nil {
		out.StepBackDiagnosis = strings.TrimSpace(stepBack.Diagnosis)
		out.StepBackGuidance = strings.TrimSpace(stepBack.Guidance)
	}
	if roastRound < maxRoastRounds {
		if target, err := form.Parse[form.RepoPath](plan.SpecPathString()); err == nil {
			out.SnapshotRecord = designSpecSnapshotRecord(roastRound)
			out.SnapshotSpecRel = target.String()
		}
	}
	return out
}
