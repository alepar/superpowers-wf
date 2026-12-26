package superauto

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Auto-research prototypes (design-research param). The shared foundation:
// typed research contracts, deterministic dossier compile/merge, and spike
// isolation in detached worktrees. Arms:
//
//   - off:    no research; the design graph runs exactly as before.
//   - triage: ResearchTriage -> ResearchGraph -> DossierCompile -> Design, and
//     a dossier-aware DesignRoast (no counter-spikes).
//   - roast:  DesignRoast scouts and judge seats verify external premises and
//     may run bounded counter-spikes; DossierMerge records what they found.
//   - hybrid: triage (macro items only, tighter caps) plus roast counter-spikes
//     on the remaining spike budget; DossierMerge combines both.

const (
	DesignResearchParam = "design-research"
	ResearchCapParam    = "research-cap"
	SpikeCapParam       = "spike-cap"

	DefaultResearchCap = 5
	DefaultSpikeCap    = 2
	maxResearchCap     = 12
	maxSpikeCap        = 6
	// hybridTriageItemCap bounds the macro-only triage gate of the hybrid arm.
	hybridTriageItemCap = 4

	ResearchDossierJSONPath = "research/dossier.json"
	ResearchDossierMDPath   = "research/dossier.md"
	researchDossierFile     = "research-dossier.md"
)

type ResearchMode string

const (
	ResearchModeOff    ResearchMode = "off"
	ResearchModeTriage ResearchMode = "triage"
	ResearchModeRoast  ResearchMode = "roast"
	ResearchModeHybrid ResearchMode = "hybrid"
)

// ParseResearchMode reads a design-research value; "" defaults to roast.
func ParseResearchMode(s string) (ResearchMode, error) {
	switch v := ResearchMode(strings.TrimSpace(s)); v {
	case "", ResearchModeRoast:
		return ResearchModeRoast, nil
	case ResearchModeOff, ResearchModeTriage, ResearchModeHybrid:
		return v, nil
	default:
		return "", fmt.Errorf("%s %q: want off, triage, roast or hybrid", DesignResearchParam, s)
	}
}

func (m ResearchMode) triages() bool { return m == ResearchModeTriage || m == ResearchModeHybrid }

// roastResearchMode is the research mode passed to DesignRoast ("" when off).
func (m ResearchMode) roastResearchMode() string {
	if m == ResearchModeOff {
		return ""
	}
	return string(m)
}

func parseCap(name, s string, def, max int) (int, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > max {
		return 0, fmt.Errorf("%s %q: want an integer from 0 to %d", name, s, max)
	}
	return n, nil
}

var (
	designResearchParamSpec = wf.ParamSpec{Name: DesignResearchParam, Value: string(ResearchModeRoast), Source: "auto-research arm for design: roast (default: roast verifies and counter-spikes), off, triage (pre-design research) or hybrid (both)"}
	researchCapParamSpec    = wf.ParamSpec{Name: ResearchCapParam, Value: strconv.Itoa(DefaultResearchCap), Source: "max research items per run (design-research arms only)"}
	spikeCapParamSpec       = wf.ParamSpec{Name: SpikeCapParam, Value: strconv.Itoa(DefaultSpikeCap), Source: "max runnable spikes per run, triage and roast together (design-research arms only)"}
)

func researchParamSpecs() []wf.ParamSpec {
	return []wf.ParamSpec{designResearchParamSpec, researchCapParamSpec, spikeCapParamSpec}
}

func researchPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: DesignResearchParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseResearchMode(c.Params[DesignResearchParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass design-research=off|triage|roast|hybrid"}
		}
		if _, err := parseCap(ResearchCapParam, c.Params[ResearchCapParam], DefaultResearchCap, maxResearchCap); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: fmt.Sprintf("pass research-cap=0..%d", maxResearchCap)}
		}
		if _, err := parseCap(SpikeCapParam, c.Params[SpikeCapParam], DefaultSpikeCap, maxSpikeCap); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: fmt.Sprintf("pass spike-cap=0..%d", maxSpikeCap)}
		}
		return nil
	}}
}

// applyResearch fills the research fields of preflightInfo. Off leaves them
// all empty so the baseline's preflight output is unchanged.
func applyResearch(pf *preflightInfo, modeRaw, capRaw, spikeRaw, slug string) {
	mode, err := ParseResearchMode(modeRaw)
	if err != nil || mode == ResearchModeOff {
		return
	}
	rc, err := parseCap(ResearchCapParam, capRaw, DefaultResearchCap, maxResearchCap)
	if err != nil {
		rc = DefaultResearchCap
	}
	sc, err := parseCap(SpikeCapParam, spikeRaw, DefaultSpikeCap, maxSpikeCap)
	if err != nil {
		sc = DefaultSpikeCap
	}
	pf.ResearchMode = string(mode)
	pf.ResearchCap = rc
	pf.SpikeCap = sc
	pf.TriageItemCap, pf.TriageSpikeCap = triageCaps(mode, rc, sc)
	pf.ResearchDossierPath = path.Join(pf.WorktreePath, researchDossierRel(slug))
}

func researchDossierRel(slug string) string {
	return path.Join("docs/superpowers/specs", slug, researchDossierFile)
}

// triageCaps are the item and spike caps of the pre-design gate.
func triageCaps(mode ResearchMode, itemCap, spikeCap int) (items, spikes int) {
	if !mode.triages() {
		return 0, 0
	}
	items, spikes = itemCap, spikeCap
	if mode == ResearchModeHybrid {
		items = min(items, hybridTriageItemCap)
		// Leave one spike for roast counter-spikes when the budget allows two or more.
		if spikes >= 2 {
			spikes--
		}
	}
	return items, spikes
}

// ---- Typed research contracts ----

type ResearchKind string

const (
	ResearchAlternatives ResearchKind = "alternatives"
	ResearchDocsVerify   ResearchKind = "docs-verify"
	ResearchSpike        ResearchKind = "spike"
)

type ResearchTrigger string

const (
	TriggerExternalChoice   ResearchTrigger = "external-choice"
	TriggerExternalContract ResearchTrigger = "external-contract"
	TriggerRuntimeSpike     ResearchTrigger = "runtime-spike"
	TriggerDomainPriorArt   ResearchTrigger = "domain-prior-art"
)

type ResearchStatus string

const (
	ResearchVerified     ResearchStatus = "verified"
	ResearchRefuted      ResearchStatus = "refuted"
	ResearchInconclusive ResearchStatus = "inconclusive"
)

var (
	researchKinds    = []ResearchKind{ResearchAlternatives, ResearchDocsVerify, ResearchSpike}
	researchTriggers = []ResearchTrigger{TriggerExternalChoice, TriggerExternalContract, TriggerRuntimeSpike, TriggerDomainPriorArt}
	researchStatuses = []ResearchStatus{ResearchVerified, ResearchRefuted, ResearchInconclusive}
	researchIDRE     = regexp.MustCompile(`^R[1-9][0-9]*$`)
)

type ResearchItem struct {
	ID            string          `json:"id" pattern:"^R[1-9][0-9]*$" description:"R1, R2, ... unique within the triage."`
	Kind          ResearchKind    `json:"kind" maxlen:"32" description:"alternatives, docs-verify or spike."`
	Trigger       ResearchTrigger `json:"trigger" maxlen:"32" description:"external-choice, external-contract, runtime-spike or domain-prior-art."`
	Question      string          `json:"question" maxlen:"600" description:"The one question this item answers."`
	Hypothesis    string          `json:"hypothesis,omitempty" maxlen:"600" description:"What you expect the answer to be, if anything."`
	CheapestCheck string          `json:"cheapestCheck" maxlen:"800" description:"The cheapest check that answers it: a primary doc or source to read, or a minimal spike plan."`
	KillCriteria  string          `json:"killCriteria" maxlen:"600" description:"The observation that refutes the hypothesis or forces a different design."`
	ScopePaths    []string        `json:"scopePaths,omitempty" maxlen:"400" description:"Optional repository files that give the worker context."`
}

type ResearchTriageOut struct {
	Items     []ResearchItem `json:"items" description:"Load-bearing research items; [] when the goal can be designed from the repository alone."`
	Rationale string         `json:"rationale" maxlen:"2000" description:"Why these items (or none) are needed."`
}

type ResearchCitation struct {
	Source string `json:"source" maxlen:"600" description:"URL, repository file:line, or the command that was run."`
	Quote  string `json:"quote" maxlen:"1200" description:"Verbatim excerpt or observed output line."`
}

type ResearchFinding struct {
	ID                 string             `json:"id" pattern:"^R[1-9][0-9]*$" description:"The research item ID this finding answers."`
	Kind               ResearchKind       `json:"kind" maxlen:"32" description:"alternatives, docs-verify or spike."`
	Status             ResearchStatus     `json:"status" maxlen:"32" description:"verified, refuted or inconclusive."`
	Question           string             `json:"question,omitempty" maxlen:"600" description:"The question answered (copied from the item)."`
	Conclusion         string             `json:"conclusion" maxlen:"1500" description:"What was established."`
	DesignImplications []string           `json:"designImplications" maxlen:"800" description:"Concrete constraints for the spec and task DAG; required unless inconclusive."`
	Alternatives       []string           `json:"alternatives,omitempty" maxlen:"600" description:"Options compared (kind alternatives)."`
	Citations          []ResearchCitation `json:"citations" description:"Evidence; at least one for verified or refuted."`
	SpikeCommand       string             `json:"spikeCommand,omitempty" maxlen:"1000" description:"The exact probe command (kind spike)."`
	SpikeArtifact      string             `json:"spikeArtifact,omitempty" maxlen:"1000" description:"Path of the captured spike log."`
	Limitations        string             `json:"limitations,omitempty" maxlen:"800" description:"What the evidence does not cover."`
	Source             string             `json:"source,omitempty" maxlen:"32" description:"Stage that produced the finding: triage or roast (set by the workflow)."`
}

type ResearchDossier struct {
	Version     int               `json:"version"`
	SourceStage string            `json:"sourceStage"`
	Items       []ResearchFinding `json:"items"`
	SkippedWhy  string            `json:"skippedWhy,omitempty"`
}

func checkResearchItems(items []ResearchItem, itemCap, spikeCap int) error {
	if items == nil {
		return fmt.Errorf("items is required (use [] when no research is needed)")
	}
	if len(items) > itemCap {
		return fmt.Errorf("items has %d entries, the cap is %d: keep only the load-bearing ones", len(items), itemCap)
	}
	spikes := 0
	seen := map[string]bool{}
	for i, it := range items {
		switch {
		case !researchIDRE.MatchString(it.ID):
			return fmt.Errorf("item %d: id %q must look like R1", i, it.ID)
		case seen[it.ID]:
			return fmt.Errorf("item %d: duplicate id %q", i, it.ID)
		case !containsKind(it.Kind):
			return fmt.Errorf("item %s: kind must be alternatives, docs-verify or spike", it.ID)
		case !containsTrigger(it.Trigger):
			return fmt.Errorf("item %s: trigger must be external-choice, external-contract, runtime-spike or domain-prior-art", it.ID)
		case strings.TrimSpace(it.Question) == "":
			return fmt.Errorf("item %s: question is required", it.ID)
		case strings.TrimSpace(it.CheapestCheck) == "":
			return fmt.Errorf("item %s: cheapestCheck is required", it.ID)
		case strings.TrimSpace(it.KillCriteria) == "":
			return fmt.Errorf("item %s: killCriteria is required", it.ID)
		}
		seen[it.ID] = true
		if it.Kind == ResearchSpike {
			spikes++
		}
	}
	if spikes > spikeCap {
		return fmt.Errorf("items request %d spikes, the cap is %d: keep only the load-bearing spikes", spikes, spikeCap)
	}
	return nil
}

// checkResearchFinding validates a worker or seat finding. spikeLogPresent is
// the observed state of the spike log (ignored unless kind is spike).
func checkResearchFinding(f ResearchFinding, spikeLogPresent bool) error {
	switch {
	case !researchIDRE.MatchString(f.ID):
		return fmt.Errorf("id %q must look like R1", f.ID)
	case !containsKind(f.Kind):
		return fmt.Errorf("kind must be alternatives, docs-verify or spike")
	case !containsStatus(f.Status):
		return fmt.Errorf("status must be verified, refuted or inconclusive")
	case strings.TrimSpace(f.Conclusion) == "":
		return fmt.Errorf("conclusion is required")
	}
	if f.Status == ResearchInconclusive {
		return nil
	}
	if len(f.DesignImplications) == 0 {
		return fmt.Errorf("designImplications is required unless status is inconclusive")
	}
	if len(f.Citations) == 0 {
		return fmt.Errorf("a %s finding needs at least one citation", f.Status)
	}
	for i, c := range f.Citations {
		if strings.TrimSpace(c.Source) == "" || strings.TrimSpace(c.Quote) == "" {
			return fmt.Errorf("citation %d needs both source and quote", i)
		}
	}
	if f.Kind == ResearchSpike {
		if strings.TrimSpace(f.SpikeCommand) == "" {
			return fmt.Errorf("a %s spike needs spikeCommand", f.Status)
		}
		if !spikeLogPresent {
			return fmt.Errorf("a %s spike needs its captured output written to SPIKE_LOG_PATH", f.Status)
		}
	}
	return nil
}

func containsKind(k ResearchKind) bool {
	for _, v := range researchKinds {
		if v == k {
			return true
		}
	}
	return false
}

func containsTrigger(t ResearchTrigger) bool {
	for _, v := range researchTriggers {
		if v == t {
			return true
		}
	}
	return false
}

func containsStatus(s ResearchStatus) bool {
	for _, v := range researchStatuses {
		if v == s {
			return true
		}
	}
	return false
}

func exampleResearchItem() ResearchItem {
	return ResearchItem{ID: "R1", Kind: ResearchDocsVerify, Trigger: TriggerExternalContract,
		Question: "Does the CLI accept --foo?", CheapestCheck: "Read the CLI reference for --foo.", KillCriteria: "The reference does not list --foo."}
}

func exampleResearchFinding() ResearchFinding {
	return ResearchFinding{ID: "R1", Kind: ResearchDocsVerify, Status: ResearchVerified,
		Conclusion: "The CLI accepts --foo.", DesignImplications: []string{"Pass --foo when launching."},
		Citations: []ResearchCitation{{Source: "https://example.com/cli#foo", Quote: "--foo enables foo"}}}
}

// ---- Dossier compile, merge and rendering (pure) ----

type researchDossierOut struct {
	Dossier     ResearchDossier `json:"dossier"`
	DossierJSON string          `json:"dossierJson"`
	DossierMD   string          `json:"dossierMd"`
	Count       int             `json:"count"`
	Spikes      int             `json:"spikes"`
	// Added counts items this stage added (DossierMerge: roast findings).
	Added int `json:"added"`
	// HasRefuted is true when DossierMerge added at least one refuted roast finding.
	HasRefuted bool `json:"hasRefuted,omitempty"`
	// RefutedSummary is a markdown block of newly refuted roast findings for DesignRefine.
	RefutedSummary string `json:"refutedSummary,omitempty"`
	// Route carries the DesignRoast exit for DossierMerge ("exit" or "gate").
	Route string `json:"route,omitempty"`
}

func summarizeRefutedResearch(items []ResearchFinding) (bool, string) {
	var b strings.Builder
	n := 0
	for _, f := range items {
		if f.Status != ResearchRefuted {
			continue
		}
		if n == 0 {
			b.WriteString("## Refuted research assumptions (must be resolved in spec.md and design-plan.json)\n")
		}
		n++
		fmt.Fprintf(&b, "\n- **[%s] (%s, refuted)**: %s\n", f.ID, f.Kind, oneLine(f.Question))
		fmt.Fprintf(&b, "  - Conclusion: %s\n", oneLine(f.Conclusion))
		for _, imp := range f.DesignImplications {
			fmt.Fprintf(&b, "  - Implication: %s\n", oneLine(imp))
		}
	}
	return n > 0, b.String()
}

func researchIDNum(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "R"))
	return n
}

func sortFindings(fs []ResearchFinding) {
	sort.SliceStable(fs, func(i, j int) bool { return researchIDNum(fs[i].ID) < researchIDNum(fs[j].ID) })
}

// compileDossier builds the triage dossier from the research graph result.
// A node that settled without a usable finding becomes an inconclusive item
// carrying the failure, so a dead worker never aborts the design run.
func compileDossier(items []ResearchItem, res wf.GraphResult) ResearchDossier {
	byID := map[string]ResearchFinding{}
	collect := func(n wf.SettledNode, failed bool) {
		f, err := wf.DecodeNodeResult[ResearchFinding](n)
		if err != nil || f.ID == "" {
			f = ResearchFinding{ID: n.ID, Status: ResearchInconclusive, Conclusion: "research worker produced no finding"}
			if err != nil {
				f.Limitations = truncateTail("decode: "+err.Error(), 700)
			} else if failed {
				f.Limitations = fmt.Sprintf("worker ended %v", n.Class)
			}
		}
		f.ID = n.ID
		byID[n.ID] = f
	}
	for _, n := range res.Completed {
		collect(n, false)
	}
	for _, n := range res.Failed {
		collect(n, true)
	}
	out := ResearchDossier{Version: 1, SourceStage: "triage"}
	for _, it := range items {
		f, ok := byID[it.ID]
		if !ok {
			f = ResearchFinding{ID: it.ID, Status: ResearchInconclusive, Conclusion: "research item did not run", Limitations: "dropped before it settled"}
		}
		if f.Kind == "" {
			f.Kind = it.Kind
		}
		if f.Question == "" {
			f.Question = it.Question
		}
		if f.Source == "" {
			f.Source = "triage"
		}
		out.Items = append(out.Items, f)
	}
	sortFindings(out.Items)
	return out
}

// mergeDossier appends roast findings to the triage dossier, renumbering them
// after the triage IDs so every item ID stays unique.
func mergeDossier(triage ResearchDossier, roast []ResearchFinding) ResearchDossier {
	out := ResearchDossier{Version: 1, Items: append([]ResearchFinding(nil), triage.Items...)}
	next := 0
	for _, f := range out.Items {
		next = max(next, researchIDNum(f.ID))
	}
	for _, f := range roast {
		next++
		f.ID = "R" + strconv.Itoa(next)
		f.Source = "roast"
		out.Items = append(out.Items, f)
	}
	switch {
	case len(triage.Items) > 0 && len(roast) > 0:
		out.SourceStage = "merged"
	case len(roast) > 0:
		out.SourceStage = "roast"
	default:
		out.SourceStage = "triage"
	}
	return out
}

func countSpikes(fs []ResearchFinding) int {
	n := 0
	for _, f := range fs {
		if f.Kind == ResearchSpike && strings.TrimSpace(f.SpikeCommand) != "" {
			n++
		}
	}
	return n
}

func dossierOut(d ResearchDossier, added int) researchDossierOut {
	raw, _ := json.MarshalIndent(d, "", "  ")
	return researchDossierOut{
		Dossier:     d,
		DossierJSON: string(raw) + "\n",
		DossierMD:   renderDossierMD(d),
		Count:       len(d.Items),
		Spikes:      countSpikes(d.Items),
		Added:       added,
	}
}

// renderDossierMD is the deterministic human and agent view of a dossier.
func renderDossierMD(d ResearchDossier) string {
	var b strings.Builder
	b.WriteString("# Research dossier\n\n")
	fmt.Fprintf(&b, "Source stage: %s. Items: %d. Cite items as [R1], [R2], ...\n", d.SourceStage, len(d.Items))
	if d.SkippedWhy != "" {
		fmt.Fprintf(&b, "\nSkipped: %s\n", oneLine(d.SkippedWhy))
	}
	for _, f := range d.Items {
		fmt.Fprintf(&b, "\n## [%s] %s — %s", f.ID, f.Kind, f.Status)
		if f.Source != "" {
			fmt.Fprintf(&b, " (%s)", f.Source)
		}
		b.WriteString("\n\n")
		if q := strings.TrimSpace(f.Question); q != "" {
			fmt.Fprintf(&b, "Question: %s\n\n", oneLine(q))
		}
		fmt.Fprintf(&b, "Conclusion: %s\n", strings.TrimSpace(f.Conclusion))
		if len(f.DesignImplications) > 0 {
			b.WriteString("\nDesign implications:\n")
			for _, s := range f.DesignImplications {
				fmt.Fprintf(&b, "- %s\n", oneLine(s))
			}
		}
		if len(f.Alternatives) > 0 {
			b.WriteString("\nAlternatives compared:\n")
			for _, s := range f.Alternatives {
				fmt.Fprintf(&b, "- %s\n", oneLine(s))
			}
		}
		if len(f.Citations) > 0 {
			b.WriteString("\nEvidence:\n")
			for _, c := range f.Citations {
				fmt.Fprintf(&b, "- %s: \"%s\"\n", oneLine(c.Source), oneLine(c.Quote))
			}
		}
		if f.SpikeCommand != "" {
			fmt.Fprintf(&b, "\nSpike command: `%s`\n", oneLine(f.SpikeCommand))
		}
		if f.SpikeArtifact != "" {
			fmt.Fprintf(&b, "Spike log: %s\n", oneLine(f.SpikeArtifact))
		}
		if l := strings.TrimSpace(f.Limitations); l != "" {
			fmt.Fprintf(&b, "\nLimitations: %s\n", oneLine(l))
		}
	}
	return b.String()
}

// renderDossierIndex is the compact dossier view the roast scouts and seats
// get: settled items they should not re-research without a specific flaw.
func renderDossierIndex(d *ResearchDossier) string {
	if d == nil || len(d.Items) == 0 {
		return ""
	}
	var b strings.Builder
	for _, f := range d.Items {
		fmt.Fprintf(&b, "- [%s] %s, %s: %s\n", f.ID, f.Kind, f.Status, oneLine(truncateTail(f.Conclusion, 300)))
	}
	return b.String()
}

// ---- Research graph (SpawnGraph spec) ----

// ResearchWorkerInput is the input of the research-doc and research-spike
// graph templates.
type ResearchWorkerInput struct {
	Item       ResearchItem `json:"item"`
	Slug       string       `json:"slug"`
	BaseCommit string       `json:"baseCommit" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	Goal       string       `json:"goal,omitempty"`
}

func researchTemplateFor(k ResearchKind) string {
	if k == ResearchSpike {
		return "research-spike"
	}
	return "research-doc"
}

func buildResearchGraph(items []ResearchItem, slug, baseCommit, goal string) wf.GraphSpec {
	nodes := make([]wf.NodeSpec, 0, len(items))
	for _, it := range items {
		nodes = append(nodes, wf.NodeSpec{
			ID:       it.ID,
			Template: researchTemplateFor(it.Kind),
			Tier:     wf.TierStandard,
			Input:    ResearchWorkerInput{Item: it, Slug: slug, BaseCommit: baseCommit, Goal: goal},
		})
	}
	return wf.GraphSpec{Nodes: nodes}
}

// researchWorkerPrep is what a research worker's prompt and effects bind.
type researchWorkerPrep struct {
	ItemID        string `json:"itemId" pattern:"^R[1-9][0-9]*$"`
	Kind          string `json:"kind"`
	Trigger       string `json:"trigger"`
	Question      string `json:"question"`
	Hypothesis    string `json:"hypothesis,omitempty"`
	CheapestCheck string `json:"cheapestCheck"`
	KillCriteria  string `json:"killCriteria"`
	ScopePaths    string `json:"scopePaths,omitempty"`
	Goal          string `json:"goal,omitempty"`
	SpikeWorktree string `json:"spikeWorktree,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$|^$"`
	BaseCommit    string `json:"baseCommit,omitempty" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$|^$"`
}

func prepResearchWorker(in ResearchWorkerInput) researchWorkerPrep {
	p := researchWorkerPrep{
		ItemID:        in.Item.ID,
		Kind:          string(in.Item.Kind),
		Trigger:       string(in.Item.Trigger),
		Question:      in.Item.Question,
		Hypothesis:    in.Item.Hypothesis,
		CheapestCheck: in.Item.CheapestCheck,
		KillCriteria:  in.Item.KillCriteria,
		ScopePaths:    strings.Join(in.Item.ScopePaths, "\n"),
		Goal:          in.Goal,
	}
	if in.Item.Kind == ResearchSpike {
		p.SpikeWorktree = spikeWorktreePath(in.Slug, in.Item.ID)
		p.BaseCommit = in.BaseCommit
	}
	return p
}

// spikeWorktreePath is the detached spike worktree inside the repository's
// writable .worktrees/ root. It never creates a branch.
func spikeWorktreePath(slug, itemID string) string {
	return path.Join(".worktrees/super-auto", slug+"-spike-"+strings.ToLower(itemID))
}

// failedFinding is the inconclusive finding a dead or blocked worker yields.
func failedFinding(p researchWorkerPrep, why string) ResearchFinding {
	return ResearchFinding{
		ID:          p.ItemID,
		Kind:        ResearchKind(p.Kind),
		Status:      ResearchInconclusive,
		Question:    p.Question,
		Conclusion:  "research worker did not finish",
		Limitations: why,
	}
}

func spikeLogRecord(itemTemplate string) string {
	return "research/spikes/" + itemTemplate + ".log"
}

func observeSpikeLog() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run(
		"bash", "-c",
		`if [ -s "$1" ]; then printf present; else printf absent; fi`,
		"check-spike-log",
		inRecords(spikeLogRecord("{itemId}")),
	).In("."))
}

const spikeWorktreeAddScript = `set -euo pipefail
wt="$1"
base="$2"
if git worktree list --porcelain | grep -qx "worktree $(pwd)/$wt"; then
  exit 0
fi
rm -rf -- "$wt"
mkdir -p "$(dirname "$wt")"
git worktree add --detach -- "$wt" "$base"
python3 -c '` + linkWorktreeNodeModulesPy + `' "$wt"`

// spikeWorktreeRemoveScript always exits 0: cleanup is best effort and must
// never strand the run; run-arm hygiene checks verify the result.
const spikeWorktreeRemoveScript = `wt="$1"
if [ -e "$wt" ] || git worktree list --porcelain | grep -qx "worktree $(pwd)/$wt"; then
  git worktree remove --force -- "$wt" >/dev/null 2>&1 || rm -rf -- "$wt"
fi
git worktree prune >/dev/null 2>&1 || true
exit 0`

func spikeWorktreeAddEffect() wf.Effect {
	return shell.Effect(
		wf.KeyWith("spike-wt-add", wf.Template("{itemId}")),
		shell.RunWith("bash", "-c", spikeWorktreeAddScript, "spike-wt-add", wf.PathText("{spikeWorktree}"), wf.Template("{baseCommit}")),
	)
}

func spikeWorktreeRemoveEffect(stage string) wf.Effect {
	return shell.Effect(
		wf.KeyWith("spike-wt-remove-"+stage, wf.Template("{itemId}")),
		shell.RunWith("bash", "-c", spikeWorktreeRemoveScript, "spike-wt-remove", wf.PathText("{spikeWorktree}")),
	)
}

func researchWorkerPrompt(state, section string, prep wf.State, extra ...wf.Input) wf.Prompt {
	inputs := []wf.Input{
		wf.Label("ITEM_ID", wf.OutField(prep, "itemId")),
		wf.Label("KIND", wf.OutField(prep, "kind")),
		wf.Label("TRIGGER", wf.OutField(prep, "trigger")),
		wf.Untrusted("QUESTION", wf.OutField(prep, "question")),
		wf.OptionalInput(wf.Untrusted("HYPOTHESIS", wf.OutField(prep, "hypothesis"))),
		wf.Untrusted("CHEAPEST_CHECK", wf.OutField(prep, "cheapestCheck")),
		wf.Untrusted("KILL_CRITERIA", wf.OutField(prep, "killCriteria")),
		wf.OptionalInput(wf.Untrusted("SCOPE_PATHS", wf.OutField(prep, "scopePaths"))),
		wf.OptionalInput(wf.Untrusted("GOAL", wf.OutField(prep, "goal"))),
	}
	return tieredPromptTemplate(state, SkillPrompt("super-design/research-prompt.tmpl.md"), append(inputs, extra...)...).Section(section)
}

func researchFindingIDCheck(prep func(wf.Ctx) (researchWorkerPrep, bool), logObs *wf.Observation[shell.Result]) wf.Check[ResearchFinding] {
	ck := wf.Checkf("research-finding", func(f ResearchFinding, c wf.Ctx) error {
		if c != nil {
			if p, ok := prep(c); ok {
				if f.ID != p.ItemID {
					return fmt.Errorf("id %q must equal ITEM_ID %q", f.ID, p.ItemID)
				}
				if string(f.Kind) != p.Kind {
					return fmt.Errorf("kind %q must equal KIND %q", f.Kind, p.Kind)
				}
			}
		}
		present := false
		if logObs != nil && c != nil && f.Kind == ResearchSpike && f.Status != ResearchInconclusive {
			res, err := wf.Observed(c, *logObs)
			present = err == nil && res.Exit == 0 && strings.TrimSpace(res.Stdout) == "present"
		}
		return checkResearchFinding(f, present)
	})
	if logObs != nil {
		ck = ck.Observes(*logObs)
	}
	return ck.Accepts(exampleResearchFinding()).
		Refuses(ResearchFinding{ID: "R1", Kind: ResearchDocsVerify, Status: ResearchVerified, Conclusion: "x", DesignImplications: []string{"y"}}, "a verified finding needs at least one citation")
}

// researchDocChild is the "research-doc" graph template: one read-only
// alternatives or docs-verify question answered with citations.
func researchDocChild(forkUpstream wf.State) *wf.Def {
	type (
		ResearchDocPrep   struct{}
		ResearchDocWorker struct{}
		ResearchDocDone   struct{}
		ResearchDocFailed struct{}
	)
	d := wf.New("research-doc")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	prep := wf.NewCompute[ResearchDocPrep](d, func(c wf.Ctx) (researchWorkerPrep, error) {
		return prepResearchWorker(wf.InputOf[ResearchWorkerInput](c)), nil
	})
	docOpts := []wf.DispatchOption{wf.ModelTier(wf.TierStandard), wf.Network()}
	if forkUpstream != nil {
		docOpts = append(docOpts, wf.ForkFrom(forkUpstream))
	}
	worker := wf.NewAgent[ResearchDocWorker, ResearchFinding](d).Dispatch(docOpts...).Labels("research")
	done := wf.NewTerminal[ResearchDocDone](d, wf.Success)
	failed := wf.NewTerminal[ResearchDocFailed](d, wf.Stopped)

	prep.Retry(wf.Attempts(1, prep.To(failed, "research prepare failed")))
	prep.ThenTo(worker, "research item ready")
	worker.Spec(
		researchWorkerPrompt(stateOf(d, "ResearchDocWorker")+"-{itemId}", "doc", prep, wf.Forked()),
		wf.Attempts(1, worker.To(failed, "research worker exhausted")).
			OnClass(wf.Blocked, worker.To(failed, "research worker blocked")).
			OnClass(wf.Unavailable, worker.To(failed, "research worker unavailable")),
		researchFindingIDCheck(func(c wf.Ctx) (researchWorkerPrep, bool) {
			p := wf.ComputedOf(c, prep)
			return p, p.ItemID != ""
		}, nil),
	)
	worker.ThenTo(done, "finding submitted")

	wf.Yield(done, func(c wf.Ctx) ResearchFinding { return wf.OutputOf(c, worker) })
	wf.Yield(failed, func(c wf.Ctx) ResearchFinding {
		return failedFinding(prepResearchWorker(wf.InputOf[ResearchWorkerInput](c)), "research worker failed or was blocked")
	})
	return wf.Typed[ResearchWorkerInput, ResearchFinding](d).Def()
}

// researchSpikeChild is the "research-spike" graph template:
// SpikePrepare -> (detached worktree add) -> SpikeWorker -> (worktree remove,
// on success and on every failure route) -> SpikeCleanup -> done.
func researchSpikeChild() *wf.Def {
	type (
		SpikePrepare struct{}
		SpikeWorker  struct{}
		SpikeCleanup struct{}
		SpikeDone    struct{}
	)
	d := wf.New("research-spike")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	prep := wf.NewCompute[SpikePrepare](d, func(c wf.Ctx) (researchWorkerPrep, error) {
		p := prepResearchWorker(wf.InputOf[ResearchWorkerInput](c))
		if !isCommitID(p.BaseCommit) {
			return p, fmt.Errorf("spike %s has no base commit", p.ItemID)
		}
		return p, nil
	})
	worker := wf.NewAgent[SpikeWorker, ResearchFinding](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Writable(), wf.Shell()).Labels("research")
	cleanup := wf.NewCompute[SpikeCleanup](d, func(c wf.Ctx) (ResearchFinding, error) {
		p := prepResearchWorker(wf.InputOf[ResearchWorkerInput](c))
		if f := wf.OutputOf(c, worker); f.ID != "" {
			return f, nil
		}
		return failedFinding(p, "spike worker failed or was blocked; its worktree was removed"), nil
	})
	done := wf.NewTerminal[SpikeDone](d, wf.Success)

	prep.Retry(wf.Attempts(1, prep.To(cleanup, "spike prepare failed").With(spikeWorktreeRemoveEffect("prepare"))))
	prep.Then(prep.To(worker, "spike worktree ready").With(spikeWorktreeAddEffect()))

	logObs := observeSpikeLog()
	worker.Spec(
		researchWorkerPrompt(stateOf(d, "SpikeWorker")+"-{itemId}", "spike", prep,
			wf.BoundPath("SPIKE_WORKTREE", "{spikeWorktree}"),
			wf.BoundPath("SPIKE_LOG_PATH", inRecords(spikeLogRecord("{itemId}"))),
		),
		wf.Attempts(1, worker.To(cleanup, "spike worker exhausted: remove worktree").With(spikeWorktreeRemoveEffect("exhausted"))).
			OnClass(wf.Blocked, worker.To(cleanup, "spike worker blocked: remove worktree").With(spikeWorktreeRemoveEffect("blocked"))).
			OnClass(wf.Unavailable, worker.To(cleanup, "spike worker unavailable: remove worktree").With(spikeWorktreeRemoveEffect("unavailable"))),
		researchFindingIDCheck(func(c wf.Ctx) (researchWorkerPrep, bool) {
			p := wf.ComputedOf(c, prep)
			return p, p.ItemID != ""
		}, &logObs),
	)
	worker.Then(worker.To(cleanup, "spike finding submitted: remove worktree").With(spikeWorktreeRemoveEffect("done")))
	cleanup.ThenTo(done, "spike settled")

	wf.Yield(done, func(c wf.Ctx) ResearchFinding { return wf.ComputedOf(c, cleanup) })
	return wf.Typed[ResearchWorkerInput, ResearchFinding](d).Def()
}

// ---- Dossier effects ----

func writeDossierRecordsEffects(stage string) []wf.Effect {
	return []wf.Effect{
		shell.Effect(
			wf.KeyWith("research-dossier-json-"+stage, wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{count}")),
			shell.RunWith("bash", "-c", atomicWriteRecordScript, "research-dossier-json", effectRecordPath(ResearchDossierJSONPath)).WithStdinTemplate(wf.Template("{dossierJson}")),
		),
		shell.Effect(
			wf.KeyWith("research-dossier-md-"+stage, wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{count}")),
			shell.RunWith("bash", "-c", atomicWriteRecordScript, "research-dossier-md", effectRecordPath(ResearchDossierMDPath)).WithStdinTemplate(wf.Template("{dossierMd}")),
		),
	}
}

const commitDossierScript = `set -euo pipefail
git -C "$1" add -f -- "$2"
if ! git -C "$1" diff --cached --quiet -- "$2"; then
  git -C "$1" commit -m "docs: research dossier" -- "$2"
fi`

// commitDossierEffects writes the rendered dossier next to the spec in the
// integration worktree and commits it (with -f so repos that .gitignore
// docs/superpowers still record it on the run branch), so standalone
// super-code runs and task workers can reuse it.
func commitDossierEffects(stage string) []wf.Effect {
	return []wf.Effect{
		shell.Effect(
			wf.KeyWith("research-dossier-spec-"+stage, wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{count}")),
			shell.RunWith("bash", "-c", atomicWriteRecordScript, "research-dossier-spec", wf.PathText("{integrationWorktree}/docs/superpowers/specs/{slug}/"+researchDossierFile)).WithStdinTemplate(wf.Template("{dossierMd}")),
		),
		shell.Effect(
			wf.KeyWith("research-dossier-commit-"+stage, wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{count}")),
			shell.RunWith(
				"bash", "-c", commitDossierScript, "research-dossier-commit",
				wf.PathText("{integrationWorktree}"),
				wf.Template("docs/superpowers/specs/{slug}/"+researchDossierFile),
			),
		),
	}
}

func dossierEffects(stage string) []wf.Effect {
	return append(writeDossierRecordsEffects(stage), commitDossierEffects(stage)...)
}

// ---- Triage check ----

func researchTriageCheck[S any](preflight *wf.Compute[S, preflightInfo]) wf.Check[ResearchTriageOut] {
	return wf.Checkf("research-triage", func(o ResearchTriageOut, c wf.Ctx) error {
		items, spikes := DefaultResearchCap, DefaultSpikeCap
		if c != nil && preflight != nil {
			if pf := wf.ComputedOf(c, preflight); pf.ResearchMode != "" {
				items, spikes = pf.TriageItemCap, pf.TriageSpikeCap
			}
		}
		if strings.TrimSpace(o.Rationale) == "" {
			return fmt.Errorf("rationale is required")
		}
		return checkResearchItems(o.Items, items, spikes)
	}).
		Accepts(ResearchTriageOut{Items: []ResearchItem{}, Rationale: "Repository-local change."}).
		Accepts(ResearchTriageOut{Items: []ResearchItem{exampleResearchItem()}, Rationale: "External CLI contract."}).
		Refuses(ResearchTriageOut{Rationale: "none"}, "items is required (use [] when no research is needed)")
}

// roastSpikeBudget is the counter-spike budget left for DesignRoast.
func roastSpikeBudget(pf preflightInfo, usedSpikes int) int {
	switch ResearchMode(pf.ResearchMode) {
	case ResearchModeRoast, ResearchModeHybrid:
		return max(pf.SpikeCap-usedSpikes, 0)
	default:
		return 0
	}
}

// ---- Roast research hooks (P-C / P-D) ----

// spikeAllowance marks the top-ranked judged findings that carry a structured
// spike, up to the counter-spike budget. judged is already ranked.
func spikeAllowance(judged []RoastFinding, budget int) map[string]bool {
	out := map[string]bool{}
	for _, f := range judged {
		if len(out) >= budget {
			break
		}
		if strings.TrimSpace(f.Spike) != "" {
			out[f.ID] = true
		}
	}
	return out
}

// spikeSeat is the seat that may run a counter-spike: the single judge when
// the panel has one seat, otherwise the reproduce seat.
func spikeSeat(plan RoastPlan) string {
	if plan.SingleJudge {
		return singleJudgeSeat(plan.Mode)
	}
	return "reproduce"
}

// checkSeatResearch validates a judge seat's research finding. The seat's
// captured command and output live in its vote.md artifact, which the engine
// requires, so a spike here needs its command but no separate log.
func checkSeatResearch(f ResearchFinding, seat RoastSeat) error {
	if seat.Name != "" && seat.ResearchMode == "" {
		return fmt.Errorf("research is only accepted in a design research run; omit it")
	}
	if f.Kind == ResearchSpike && seat.Name != "" && !seat.SpikeAllowed {
		return fmt.Errorf("this seat has no counter-spike budget: report the premise as docs-verify or inconclusive instead of spike")
	}
	return checkResearchFinding(f, true)
}

// collectSeatResearch gathers the research findings judge seats recorded,
// in finding order, with spike artifacts pointing at the seat's vote.md.
func collectSeatResearch(verdicts []RoastPanelVerdict, items map[string]RoastFinding) []ResearchFinding {
	var out []ResearchFinding
	for _, v := range verdicts {
		for _, vote := range v.Votes {
			if vote.Research == nil {
				continue
			}
			f := *vote.Research
			if f.Kind == ResearchSpike && f.SpikeArtifact == "" {
				f.SpikeArtifact = vote.Doc.Path
			}
			if f.Question == "" {
				f.Question = "Roast finding " + v.Finding + " (" + vote.Seat + " seat)"
				if item, ok := items[v.Finding]; ok && item.Claim != "" {
					f.Question = item.Claim
				}
			}
			out = append(out, f)
		}
	}
	return out
}

// ---- Parent wiring (shared by SuperDesign and SuperAuto) ----

// Research stage names. They are package-level so both entries name their
// research states identically.
type (
	ResearchTriage      struct{}
	ResearchGraph       struct{}
	DossierCompile      struct{}
	DesignRoastResearch struct{}
	DossierMerge        struct{}
)

type researchStages struct {
	triage  *wf.Agent[ResearchTriage, ResearchTriageOut]
	graph   *wf.SpawnGraph[ResearchGraph]
	compile *wf.Compute[DossierCompile, researchDossierOut]
}

// addResearchTriage declares the pre-design gate: ResearchTriage ->
// (items == [] -> design | ResearchGraph -> DossierCompile -> design). Every
// failure routes to design without research: research never blocks a design.
func addResearchTriage[PF any](d *wf.Def, preflight *wf.Compute[PF, preflightInfo], goalP, nfrP, slugP wf.Param, design wf.State) researchStages {
	triage := wf.NewAgent[ResearchTriage, ResearchTriageOut](d).Dispatch(wf.ModelTier(wf.TierStrong)).Labels("design", "research")
	graph := wf.NewSpawnGraph[ResearchGraph](d, func(c wf.Ctx) (wf.GraphSpec, error) {
		pf := wf.ComputedOf(c, preflight)
		return buildResearchGraph(wf.OutputOf(c, triage).Items, c.Param(slugP), pf.BaseCommit, strings.TrimSpace(c.Param(goalP))), nil
	}).
		Template("research-doc", researchDocChild(triage)).
		Template("research-spike", researchSpikeChild()).
		Bounds(wf.GraphBounds{MaxNodes: maxResearchCap + 2, MaxDepth: 2, MaxExpandRounds: 2}).
		Parallel(4).
		OnSiblingFailure(wf.ContinueSiblings).
		Labels("design", "research")
	compile := wf.NewCompute[DossierCompile](d, func(c wf.Ctx) (researchDossierOut, error) {
		dossier := compileDossier(wf.OutputOf(c, triage).Items, wf.GraphJoined(c, graph))
		return dossierOut(dossier, len(dossier.Items)), nil
	})

	triage.Spec(
		tieredPromptTemplate(
			stateOf(d, "ResearchTriage"),
			SkillPrompt("super-design/research-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("WORKSPACE", "{integrationWorktree}"),
			wf.As("ITEM_CAP", wf.OutField(preflight, "triageItemCap")),
			wf.As("SPIKE_CAP", wf.OutField(preflight, "triageSpikeCap")),
		).Section("triage"),
		wf.Attempts(1, triage.To(design, "research triage exhausted: design without research")).
			OnClass(wf.Blocked, triage.To(design, "research triage blocked: design without research")).
			OnClass(wf.Unavailable, triage.To(design, "research triage unavailable: design without research")),
		researchTriageCheck(preflight),
	)
	tNone := triage.To(design, "no research needed")
	tGraph := triage.To(graph, "research items")
	triage.Route(func(o ResearchTriageOut, _ wf.Ctx) wf.Edge[ResearchTriage] {
		if len(o.Items) == 0 {
			return tNone
		}
		return tGraph
	}, tNone, tGraph)

	graph.Join(wf.AllSettled(), graph.To(compile, "research settled"), graph.To(compile, "research partial"))
	graph.Retry(wf.Attempts(1, graph.To(design, "research graph failed: design without research")).
		OnClass(wf.Blocked, graph.To(design, "research graph blocked: design without research")).
		OnClass(wf.Unavailable, graph.To(design, "research graph unavailable: design without research")))

	cWrite := compile.To(design, "research dossier written").With(dossierEffects("triage")...)
	cEmpty := compile.To(design, "research dossier empty")
	compile.Route(func(o researchDossierOut, _ wf.Ctx) wf.Edge[DossierCompile] {
		if o.Count > 0 {
			return cWrite
		}
		return cEmpty
	}, cWrite, cEmpty)
	compile.Retry(wf.Attempts(1, compile.To(design, "research dossier failed: design without research")).
		OnClass(wf.Blocked, compile.To(design, "research dossier blocked: design without research")).
		OnClass(wf.Unavailable, compile.To(design, "research dossier unavailable: design without research")))

	return researchStages{triage: triage, graph: graph, compile: compile}
}

// researchRoastInput adds the research fields to a design roast input.
func researchRoastInput(in RoastInput, pf preflightInfo, triage researchDossierOut) RoastInput {
	mode := ResearchMode(pf.ResearchMode)
	in.ResearchMode = mode.roastResearchMode()
	if len(triage.Dossier.Items) > 0 {
		dossier := triage.Dossier
		in.ResearchDossier = &dossier
	}
	in.ResearchDossierPath = pf.ResearchDossierPath
	in.SpikeCap = roastSpikeBudget(pf, triage.Spikes)
	return in
}

// addResearchRoast declares the research arms' design roast and DossierMerge:
// DesignRoastResearch -> DossierMerge -> (exit | gate), writing and committing
// the merged dossier only when the roast added findings.
func addResearchRoast[PF any](d *wf.Def, roastChild wf.Child[RoastInput, RoastResult], preflight *wf.Compute[PF, preflightInfo], stages researchStages, designRoastRound wf.Counter, base func(wf.Ctx) RoastInput, exit, gate wf.State) (*wf.Sub[DesignRoastResearch, RoastInput, RoastResult], *wf.Compute[DossierMerge, researchDossierOut]) {
	var merge *wf.Compute[DossierMerge, researchDossierOut]
	priorDossier := func(c wf.Ctx) researchDossierOut {
		if c.Count(designRoastRound) > 0 {
			if prev := wf.ComputedOf(c, merge); prev.Dossier.Version > 0 {
				return prev
			}
		}
		return wf.ComputedOf(c, stages.compile)
	}
	roast := wf.NewSub[DesignRoastResearch](d, roastChild, func(c wf.Ctx) RoastInput {
		return researchRoastInput(base(c), wf.ComputedOf(c, preflight), priorDossier(c))
	}).Labels("roast", "roast-design")
	merge = wf.NewCompute[DossierMerge](d, func(c wf.Ctx) (researchDossierOut, error) {
		r := wf.ChildResult(c, roast)
		out := dossierOut(mergeDossier(priorDossier(c).Dossier, r.Research), len(r.Research))
		if len(r.Research) > 0 {
			newItems := out.Dossier.Items[len(out.Dossier.Items)-len(r.Research):]
			out.HasRefuted, out.RefutedSummary = summarizeRefutedResearch(newItems)
		}
		out.Route = "gate"
		if !out.HasRefuted && (r.Verdict == Converged || r.Verdict == Degraded) {
			out.Route = "exit"
		}
		return out, nil
	})
	roast.Exits(
		wf.OnExit[RoastConverged](roast.To(merge, "design roast converged: merge research")),
		wf.OnExit[RoastDegraded](roast.To(merge, "design roast degraded: merge research")),
		wf.OnExit[RoastNotConverged](roast.To(merge, "design roast findings: merge research")),
		wf.OnExit[RoastCapped](roast.To(merge, "design roast capped: merge research")),
	)
	exitWrite := merge.To(exit, "roast research merged: check design gate").With(dossierEffects("merge")...)
	exitPlain := merge.To(exit, "no roast research: check design gate")
	gateWrite := merge.To(gate, "roast research merged: check blocking findings").With(dossierEffects("merge")...)
	gatePlain := merge.To(gate, "no roast research: check blocking findings")
	merge.Route(func(o researchDossierOut, _ wf.Ctx) wf.Edge[DossierMerge] {
		switch {
		case o.Route == "exit" && o.Added > 0:
			return exitWrite
		case o.Route == "exit":
			return exitPlain
		case o.Added > 0:
			return gateWrite
		default:
			return gatePlain
		}
	}, exitWrite, exitPlain, gateWrite, gatePlain)
	merge.Retry(wf.Attempts(1, merge.To(gate, "dossier merge failed: check blocking findings")).
		OnClass(wf.Blocked, merge.To(gate, "dossier merge blocked: check blocking findings")).
		OnClass(wf.Unavailable, merge.To(gate, "dossier merge unavailable: check blocking findings")))
	return roast, merge
}

// researchDossierInput is the optional dossier path for Design, DesignTrim
// and DesignRefine (absent when design-research is off).
func researchDossierInput(preflight wf.State) wf.Input {
	return wf.OptionalInput(wf.Untrusted("RESEARCH_DOSSIER_PATH", wf.OutField(preflight, "researchDossierPath")))
}

// attachResearchDossier points every initial task worker at the research
// dossier committed next to the spec. Workers read it only if it exists.
func attachResearchDossier(spec *wf.GraphSpec, plan DesignPlan, enabled bool) {
	sp := plan.SpecPathString()
	if !enabled || sp == "" {
		return
	}
	rel := path.Join(path.Dir(sp), researchDossierFile)
	for i := range spec.Nodes {
		if in, ok := spec.Nodes[i].Input.(TaskWorkerInput); ok {
			in.ResearchDossier = rel
			spec.Nodes[i].Input = in
		}
	}
}

func researchDossierInWorktree(worktree, rel string) string {
	if rel == "" {
		return ""
	}
	return path.Join(worktree, strings.TrimPrefix(rel, "./"))
}
