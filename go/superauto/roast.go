package superauto

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// super-roast as a sub-definition (lane A §3 rows S2 roast-design and S4
// roast-code both call it; dossier D3 §State table is the step list).
//
// One Def serves both modes: the mode is a field of RoastInput, so the states
// branch on it through a Cases table over the RoastMode Enum and render shows
// both branches. Marker types carry a Roast prefix because every
// sub-definition of this package shares one Go namespace and state names derive
// from marker type names.
//
// D3 step -> state:
//
//	S0  Pre-flight          RoastPreFlight
//	S1  Assemble args       PR: RoastAssembleText, RoastAssembler, then
//	                        RoastReadinessFacts (design: straight to it);
//	                        RoastAssembleArgs (4 -> RoastHandAssemble),
//	                        then RoastRunFacts (prompt placeholders)
//	S2  Rung select         merged: the rung (Workflow tool / manual fan-out /
//	                        inline) is not a state of this graph: every agent
//	                        instruction is a subagent spawn
//	S3  Triage + core scouts RoastTriage, RoastCoreScouts
//	S4  Extra scouts        RoastExtraLanes, RoastExtraScouts, RoastRawFindings (pooling)
//	S5  Dedupe              RoastDedupe (exhausted -> RoastDedupeFallback)
//	S6  Caps + judges       RoastJudgeItems, RoastWriteFindings, RoastJudges (panel child: judgePanelChild)
//	S7  Route + coverage    RoastRouteCoverage
//	S8  Reporter            RoastReporterInputs, RoastReporter (exhausted -> RoastFallbackReport)
//	S9  Enforce             RoastEnforce (renders the report markdown from the typed result)
//	S10 Write               RoastWriteReport (the engine writes the report file),
//	                        RoastLedgerMerge (the round exit: merges the round's
//	                        confirmed findings into the ledger)
//	S11 Handoff             merged: the handoff is the terminal reached through
//	                        RoastVerdictRoute; it returns the report and
//	                        findings refs as RoastResult and does nothing else
//
// Drift recorded in lane A §6 (D3 §11) and the choice made here:
//   - "of 3": the reporter template hard-codes the iteration cap 3, while
//     super-auto's code-loop cap is 3 + redesign cycles. The cap here is not a
//     constant: it is the caller's cap, carried in RoastInput.Cap
//     and copied to RoastPlan.Cap; the iteration cap and loop termination belong to the
//     caller (D3 invariant 16).
//   - "mode: PR" vs "pr": the mode value is lowercase "pr" everywhere
//     (ModePR), the form assemble-args accepts.
//   - the scout-count range ("6-13 PR") is documentation drift and carries no
//     state; the lane lists come from the assembled args.
//   - the node-unavailable recipe cannot converge: RoastHandAssemble gets one
//     attempt and its exhausted edge is the degraded terminal.

// Path of the file the assemble-args script writes for one round: every
// prompt, the rosters and the review readiness are read back from it.
// roastFindingsDir is the round's findings directory, beside the round's args
// and report: RoastWriteFindings writes one f<id>.json per judged finding
// there and RoastJudges reads them back.
const roastFindingsDir = "{slug}-roast-{mode}-{round}/findings"

// roastWriteFindingsScript writes one findings/<id>.json per line of stdin
// ("<id>\t<json>"), each through a temp file and a rename, then removes every
// other f*.json of the directory, so it holds exactly the files of the last
// write and a second run of the round leaves no stale finding for RoastJudges
// to glob. The lines reach it as the command's Stdin, journaled with the
// effect, so the payload is bound by neither argv nor the environment. The same
// input writes the same files, so it is idempotent. The script has no brace
// pair that reads as a {placeholder}.
const roastWriteFindingsScript = `d=$1; mkdir -p "$d" || exit 1
keep=" "
while IFS=$'\t' read -r id body; do
  [ -n "$id" ] || continue
  printf '%s\n' "$body" > "$d/.$id.json.tmp" && mv "$d/.$id.json.tmp" "$d/$id.json" || exit 1
  keep="$keep$id.json "
done
for f in "$d"/f*.json; do
  [ -e "$f" ] || continue
  case "$keep" in *" ${f##*/} "*) ;; *) rm -f "$f" || exit 1 ;; esac
done`

// roastFindingsRecheckScript exits 0 when the directory's f*.json files are
// exactly the ids of the tab-separated lines on stdin (what
// roastWriteFindingsScript leaves); otherwise it prints why. It writes
// nothing.
const roastFindingsRecheckScript = `d=$1; want=" "
while IFS=$'\t' read -r id body; do [ -n "$id" ] && want="$want$id.json "; done
have=" "
for f in "$d"/f*.json; do [ -e "$f" ] && have="$have${f##*/} "; done
for x in $want; do case "$have" in *" $x "*) ;; *) echo "missing $x"; exit 1 ;; esac; done
for x in $have; do case "$want" in *" $x "*) ;; *) echo "unexpected $x"; exit 1 ;; esac; done`

// roastReportRecheckScript exits 0 when the report files ($1 markdown, $2
// JSON, $3 view) are byte-equal to the payload on stdin, split as
// roastWriteReportScript splits it (the JSON line, the view line, then the
// markdown); otherwise it prints which differs. It writes nothing.
const roastReportRecheckScript = `t=$(mktemp -d) || { echo "no scratch"; exit 1; }
trap 'rm -rf "$t"' EXIT
{ IFS= read -r js; printf '%s\n' "$js" > "$t/j"; IFS= read -r vw; printf '%s\n' "$vw" > "$t/v"; cat > "$t/m"; }
cmp -s "$t/j" "$2" || { echo "report JSON differs"; exit 1; }
cmp -s "$t/v" "$3" || { echo "report view differs"; exit 1; }
cmp -s "$t/m" "$1" || { echo "report markdown differs"; exit 1; }`

// roastWriteReportScript writes the round's report, each file through a temp
// file and a rename, so a reader never sees half of one; the same input writes
// the same files, so it is idempotent. Stdin is the typed result's JSON line
// ($2, RoastReportJSONPath: the fix loop reads the verdict, the keys and the
// tagged findings from it, never from the markdown), the view's JSON line ($3,
// RoastReportViewPath), then the markdown ($1), written in that order; then
// the run's report views are marked ($4 format-marker.mjs, $5 the run's
// records). A marker that is not set leaves the run on Markdown reads, so it
// fails nothing.
const roastWriteReportScript = `p=$1; mkdir -p "$(dirname "$p")" || exit 1
IFS= read -r js && printf '%s\n' "$js" > "$2.tmp" && mv "$2.tmp" "$2" || exit 1
IFS= read -r vw && printf '%s\n' "$vw" > "$3.tmp" && mv "$3.tmp" "$3" || exit 1
cat > "$p.tmp" && mv "$p.tmp" "$p" || exit 1
node "$4" reports --records "$5" >&2 || echo "report views not marked" >&2`

const roastArgsPath = "{slug}-roast-{mode}-{round}-args.json"

// roastAssembleDir is the round's assembly OUT_DIR: the engine reads the
// selection from this fixed place in the run tree; the assembler returns only
// the outcome, never this location.
const roastAssembleDir = PlanWorkspacePath + "/assembled/roast-code-{runTag}-r{round}"

// roastAssemblerSections is the roast-code digest section list bound to
// [SECTIONS] in skills/super-code/assembler-prompt.md.
const roastAssemblerSections = "diffstat: the contents of diffstat.txt\n" +
	"generated-input provenance: the complete contents of generated-input-provenance.md, verbatim; selected product/input diffstat excludes only the listed immutable historical payloads, whose captured report/archive references and saved hashes remain available\n" +
	"slice index: one line per file under slices/, with its added and removed line counts\n" +
	"stated-intent spec paths: the paths in SPEC_PATHS, one per line; paths only, never read or quote the specs"

// roastBoundedCause is the assembler cause that names a provenance-only
// failure of review input selection, which permits a bounded direct review.
const roastBoundedCause = "review input selection: provenance unavailable; captured source available"

// otherFamilyLostQualifier marks a scouts=both round whose other family ran
// none or only some of its lanes: the round's findings are one family's where
// it asked for two. The run's journal and status hold the reason and fix.
const otherFamilyLostQualifier = "other family unavailable"

// Finding severities the deduper suggests (the 6.8 SEV list).
var roastSeverities = []string{"Blocking", "Should-fix", "Nit", "FYI"}

// roastKinds is the scout finding kinds of the 6.8 scout schema.
var roastKinds = []string{"GAP", "UNVERIFIED-ASSUMPTION", "ISSUE"}

// roastVerdicts is the seat verdicts of the 6.8 VERDICT schema.
var roastVerdicts = []string{"CONFIRM", "REJECT", "UNVERIFIED"}

// ---------------------------------------------------------------- data

// RoastLane is one scout lane (a core lane or a triage-activated one).
type RoastLane struct {
	Name string `json:"name"`
	Core bool   `json:"core"`
	// Domain is the name after "domain:" of a triage-activated domain lens, ""
	// for every other lane. It is the template's {{DOMAIN}}.
	Domain string `json:"domain,omitempty"`
	// ReviewFixes is supplied only to the scoped amendment regression lens.
	ReviewFixes *RoastScoutReview `json:"reviewFixes,omitempty"`
	// Other runs the lane on the run's other model family (scouts=both); the
	// lane's prompt is the same as its home run's.
	Other bool `json:"other,omitempty"`
}

// otherKeySuffix marks the other family's run of a lane in its fan-out's keys.
const otherKeySuffix = "@other"

// laneKey is a lane's key in its scout fan-out: the lane name for the home
// run, the name with "@other" for the other family's run of the same lane.
func laneKey(l RoastLane) string {
	if l.Other {
		return l.Name + otherKeySuffix
	}
	return l.Name
}

// withOtherFamily is lanes followed by each lane again on the other family
// when the run asked for both (Options.Scouts); otherwise lanes as they are.
func withOtherFamily(lanes []RoastLane, scouts ScoutFamilies) []RoastLane {
	if scouts != ScoutsBoth {
		return lanes
	}
	out := slices.Clone(lanes)
	for _, l := range lanes {
		l.Other = true
		out = append(out, l)
	}
	return out
}

type RoastScoutReview struct {
	Items []RoastScoutFix `json:"items"`
}

type RoastScoutFix struct {
	ID    string `json:"id"`
	Claim string `json:"claim"`
}

// UnmarshalJSON accepts a lane as a bare string (the config roster's form: the
// 6.8 args JSON's config.coreLanes and config.coreLenses lists) or as an
// object. Triage no longer sends lanes as objects.
func (l *RoastLane) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		*l = RoastLane{Name: name, Domain: domainOf(name)}
		return nil
	}
	type plain RoastLane
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*l = RoastLane(p)
	if l.Domain == "" {
		l.Domain = domainOf(l.Name)
	}
	return nil
}

const domainPrefix = "domain:"

// domainOf is the domain of a "domain:<name>" lane name, "" for any other.
func domainOf(name string) string {
	d, _ := strings.CutPrefix(name, domainPrefix)
	if d == name {
		return ""
	}
	return d
}

// scoutDomainTemplatePointer is the one prompt every "domain:<name>" lens
// shares; its literal {{DOMAIN}} is filled from the lane's Domain.
const scoutDomainTemplatePointer = "/prompts/scoutDomainTemplate"

// RoastSeat is one judge seat; the three seats of a panel carry distinct
// prompts (D3 invariant 5). Finding is the finding under judgment, filled by
// the panel's roster with the blind finding: judges rate blind, and it never
// carries suggestedSeverity, previouslyRejected or lanes (invariant 4).
type RoastSeat struct {
	Name       string            `json:"name"`
	Finding    RoastBlindFinding `json:"finding"`
	Mode       RoastMode         `json:"mode"`
	PriorVotes []RoastSeatVote   `json:"priorVotes,omitempty"`
}

// RoastScoutFinding is one finding as a scout returns it: the "Required
// structured output" of the 6.8 scout prompts (FINDING_PROPS in
// super-roast-workflow.md). It has no id, because the raw pool numbers
// findings, and no severity, because scouts never rate: the deduper
// suggests a severity, then the seats and the reporter rate it.
type RoastScoutKind string

type RoastScoutFinding struct {
	Claim    string `json:"claim" maxlen:"2500" description:"The specific problem in one sentence, scoped to exactly what the evidence supports."`
	Location string `json:"location" maxlen:"2300" description:"Where the finding is for the reader (file:line in PR mode; section/quote or absent in design mode)."`
	// Paths are the repository files the finding is about (sw-tagk): the
	// location is for the reader, the paths for every decision about where
	// the finding is (review excludes, scope work). None for a finding on no
	// file.
	Paths []form.Of[form.RepoPath] `json:"paths,omitempty" description:"Repository-relative path of every file the finding is about, without line numbers; omit when the finding is on no file."`
	// Lines are the line ranges the finding cites in its files (a design
	// scout's spec lines): what the amend matcher reads (sw-xjwn).
	Lines              []FindingLines `json:"lines,omitempty" description:"1-based inclusive line ranges cited in those files; omit when the finding cites no particular lines."`
	Category           string         `json:"category" maxlen:"1000" description:"The lane or lens name for this scout dispatch."`
	External           bool           `json:"external" description:"True if the claim depends on an external fact a judge must research; false if verifiable from the artifact or repo alone."`
	Evidence           string         `json:"evidence" maxlen:"8100" description:"The diff/file or spec quote, cited URL and quote, or reasoning chain that backs the claim."`
	Kind               RoastScoutKind `json:"kind,omitempty" maxlen:"1000" description:"Finding kind: ISSUE for every PR-mode finding; GAP or UNVERIFIED-ASSUMPTION (or omitted) in design mode."`
	Spike              string         `json:"spike,omitempty" maxlen:"2000" description:"Optional Question / Cheapest test / Kill criteria when the finding rests on a load-bearing, high-uncertainty external assumption."`
	PreviouslyRejected bool           `json:"previouslyRejected,omitempty" description:"True if the prior report rejected the same lead; omit otherwise."`
	// ChangedSincePrior describes the cited text, not the claim's novelty or importance.
	ChangedSincePrior *bool           `json:"changedSincePrior,omitempty" description:"For a late-round lead, true if the cited text changed since the prior round, false if unchanged; omit when unknown."`
	FailedFix         *RoastFailedFix `json:"failedFix,omitempty" description:"Present when current evidence shows an attempted fix regressed or left a previously confirmed defect in place; omit otherwise."`
}

// RoastFailedFix marks evidence that a previously confirmed defect survived an
// attempted fix. ID names the requested fix in a scoped regression review.
type RoastFailedFix struct {
	ID string `json:"id,omitempty" maxlen:"1000" description:"Exact matching ID from reviewFixes.items in a scoped regression lens; empty outside that lens."`
}

// RoastRawFinding is one pooled scout finding: its raw id is its position in
// the pool (the integer id the deduper's groups refer to), and its category
// is the lane that found it, never a model-reported string.
type RoastRawFinding struct {
	ID int `json:"id"`
	RoastScoutFinding
	// Family is the harness of the scout that found it (wf.HarnessOf).
	Family string `json:"family,omitempty"`
}

// RoastDedupeGroups is the dedupe agent's answer, the 6.8 GROUPS contract
// (dedupe-prompt.md "Output contract"): groups of raw finding ids. The
// deduper never rewrites a finding; mergeGroups assembles each merged
// finding from its members, so no claim, location or evidence is lost.
type RoastDedupeGroups struct {
	Groups  []RoastDedupeGroup `json:"groups" description:"One entry per distinct retained finding; empty array when late-round policy excludes every raw lead."`
	Dropped []RoastDedupeDrop  `json:"dropped,omitempty" description:"Raw finding IDs excluded by the late-round materiality policy; each ID appears once and in no group."`
	Notes   string             `json:"notes,omitempty" maxlen:"4100" description:"Optional free prose; nothing reads it."`
}

// RoastDedupeDrop assigns a reason to a raw finding excluded by the late-round bar.
type RoastDedupeDrop struct {
	ID       *int    `json:"id" description:"Raw integer finding ID excluded by the late-round bar."`
	Reason   string  `json:"reason" maxlen:"1000" description:"Concrete reason the finding falls below the late-round materiality bar."`
	LedgerID *string `json:"ledgerId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000" description:"Optional prior ledger candidate ID when this excluded lead matches a prior candidate."`
}

// RoastDedupeGroup is one group: its raw ids, the severity the deduper
// suggests (it routes verification depth; judges never see it), its rank
// (1 = most important), an optional shared claim, and an optional ledger match.
type RoastDedupeGroup struct {
	IDs               []int         `json:"ids" description:"Raw integer finding IDs belonging to this group (at least one)."`
	SuggestedSeverity RoastSeverity `json:"suggestedSeverity" maxlen:"1000" description:"Suggested severity used to route verification depth; judges do not see it."`
	Rank              int           `json:"rank" description:"Importance rank, 1 = most important (Blocking/Should-fix groups before Nit/FYI)."`
	MergedClaim       string        `json:"mergedClaim,omitempty" maxlen:"1300" description:"Optional one-sentence shared root claim when members word the claim differently."`
	LedgerID          *string       `json:"ledgerId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000" description:"Optional prior ledger candidate ID when this group describes the same underlying defect."`
}

// RoastLedgerCandidate is an unresolved ledger entry on a file in the raw pool.
type RoastLedgerCandidate struct {
	ID     string `json:"id"`
	Anchor string `json:"anchor"`
	Claim  string `json:"claim"`
}

type RoastIdentityPair struct {
	Key     string               `json:"key"`
	Current RoastBlindFinding    `json:"current"`
	Prior   RoastLedgerCandidate `json:"prior"`
}

type RoastIdentityAnswer string

const (
	sameDefectYes       RoastIdentityAnswer = "yes"
	sameDefectNo        RoastIdentityAnswer = "no"
	sameDefectUncertain RoastIdentityAnswer = "uncertain"
)

type RoastIdentityVote struct {
	SameDefect RoastIdentityAnswer `json:"sameDefect" maxlen:"1000" description:"Whether the current finding and prior ledger entry describe the same underlying defect."`
}

// RoastFinding is one finding after dedupe, assembled from its group's raw
// members as the 6.8 mergeGroup does. ID is the engine's key for the
// finding's panel: "f" and its 1-based position in rank order.
type RoastFinding struct {
	RequireObligation  bool                     `json:"requireObligation,omitempty"`
	ID                 string                   `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	LedgerID           string                   `json:"ledgerId,omitempty"` // proposal from dedupe
	Claim              string                   `json:"claim"`
	Location           string                   `json:"location"`
	Paths              []form.Of[form.RepoPath] `json:"paths,omitempty"` // its members' paths, unioned
	Lines              []FindingLines           `json:"lines,omitempty"` // its members' line ranges
	Category           string                   `json:"category"`
	Lanes              []string                 `json:"lanes"`
	External           bool                     `json:"external"`
	Evidence           string                   `json:"evidence"`
	Kind               string                   `json:"kind,omitempty"`
	Spike              string                   `json:"spike,omitempty"`
	PreviouslyRejected bool                     `json:"previouslyRejected,omitempty"`
	SuggestedSeverity  string                   `json:"suggestedSeverity,omitempty"`
	FailedFixIDs       []string                 `json:"failedFixIds,omitempty"`
	// Families are the model families whose scouts raised the finding's
	// members; two of them is cross-family agreement, never a severity rule.
	Families          []string `json:"families,omitempty"`
	allocatedLedgerID string   // assigned after identity votes, at ledger merge
}

// RoastBlindFinding is a finding as a judge seat sees it (6.8 blind()):
// claim and evidence, without suggestedSeverity, previouslyRejected or
// lanes, so none of them anchors a verdict (invariant 4).
type RoastBlindFinding struct {
	RequireObligation bool   `json:"requireObligation,omitempty"`
	ID                string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Claim             string `json:"claim"`
	Location          string `json:"location"`
	Category          string `json:"category"`
	External          bool   `json:"external"`
	Evidence          string `json:"evidence"`
	Kind              string `json:"kind,omitempty"`
	Spike             string `json:"spike,omitempty"`
	// Families are the model families that raised it: a judge sees which
	// family found a finding (scouts=both), never its lanes or severity.
	Families []string `json:"families,omitempty"`
}

// blind is the finding a seat judges.
func (f RoastFinding) blind() RoastBlindFinding {
	return RoastBlindFinding{RequireObligation: f.RequireObligation, ID: f.ID, Claim: f.Claim, Location: f.Location, Category: f.Category,
		External: f.External, Evidence: f.Evidence, Kind: f.Kind, Spike: f.Spike, Families: f.Families}
}

// RoastScoutResult is one scout lane's raw findings. The prompt does not ask
// for the lane; the Yields set it.
type RoastScoutResult struct {
	Lane     string              `json:"lane,omitempty" maxlen:"1000"`
	Findings []RoastScoutFinding `json:"findings"`
	Reviewed []string            `json:"reviewed,omitempty" maxlen:"1000"`
	// Family and Unavailable are the Yields' too, never the scout's: the
	// harness the lane's accepted output came from, and that the other
	// family could not run it.
	Family      string `json:"family,omitempty" maxlen:"1000"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

// RoastTriageResult is the triage agent's answer, in the shape the output
// contract of triage-prompt.md prescribes: PR-mode conditional lanes in
// Lanes, design-mode domain labels in Domains. Both are required; the
// prompt leaves the other one empty.
type RoastTriageResult struct {
	Lanes   []string `json:"lanes" maxlen:"1000" description:"PR-mode conditional lanes to activate; empty array in design mode or scoped amendment."`
	Domains []string `json:"domains" maxlen:"1000" description:"Design-mode domain labels (1 to 3, most relevant first); empty array in PR mode, generic design, or scoped amendment."`
	Notes   string   `json:"notes,omitempty" maxlen:"3500" description:"Optional free prose; nothing reads it."`
}

// activated is the extra lanes the triage answer asks for: each named lane,
// then each domain label as a "domain:<label>" lane, which runs through the
// shared domain template. "none" (the prompt's answer for a generic design)
// and an empty label activate nothing, and a label that already carries the
// prefix is not prefixed twice. A lane is listed once.
func (r RoastTriageResult) activated() []RoastLane {
	out := []RoastLane{}
	seen := map[string]bool{}
	add := func(l RoastLane) {
		if !seen[l.Name] {
			seen[l.Name] = true
			out = append(out, l)
		}
	}
	for _, n := range r.Lanes {
		add(RoastLane{Name: n, Domain: domainOf(n)})
	}
	for _, d := range r.Domains {
		d = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(d), domainPrefix))
		if d == "" || d == "none" {
			continue
		}
		add(RoastLane{Name: domainPrefix + d, Domain: d})
	}
	return out
}

// RoastPlan is the pre-flight result: the resolved mode, the SHAs the review
// covers and the facts the assemble-args call and the roster read bind.
type RoastPlan struct {
	Mode RoastMode `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
	// Route is Mode crossed with the input's readiness source, computed only
	// in pre-flight: the assembly (pr-run) or the range read (pr-standalone).
	Route RoastRoute `json:"route"`
	Base  string     `json:"base"`
	Head  string     `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	// CapturedBase and CapturedHead are Base and Head under names no run param or
	// input field shadows ({base} is the base branch param, {head} the input's
	// ref): dispatch-text wants the captured commit ids.
	CapturedBase string `json:"capturedBase" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	CapturedHead string `json:"capturedHead" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Cap          int    `json:"cap"`       // the caller's iteration cap
	RosterKey    string `json:"rosterKey"` // coreLanes (PR) or coreLenses (design): the key under /config
	InputsText   string `json:"inputsText" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	// Dir is the placeholder default of {dir} until the assembler names its
	// output directory: the readiness read binds it on every path, including
	// the ones where no assembler ran.
	Dir         string      `json:"dir"`
	Cycle       *RoastCycle `json:"cycle,omitempty"`
	ScopedAmend bool        `json:"scopedAmend,omitempty"`
}

// RoastRoute is the pre-flight's branch: how the round's readiness is gathered.
type RoastRoute string

// The roast routes.
const (
	RouteDesign       RoastRoute = "design"
	RoutePRRun        RoastRoute = "pr-run"
	RoutePRStandalone RoastRoute = "pr-standalone"
)

// roastRouteOf is the one place the route is decided.
func roastRouteOf(mode RoastMode, src ReadinessSource) RoastRoute {
	switch {
	case mode == ModeDesign:
		return RouteDesign
	case src.orRunBacked() == ReadinessStandalone:
		return RoutePRStandalone
	}
	return RoutePRRun
}

// roastTouched is RoastStandaloneRange's result: the paths the captured range
// touches, or why they could not be read. The compute never returns an error.
type roastTouched struct {
	Read  bool     `json:"read"` // false: the compute never ran or its read was unavailable
	Paths []string `json:"paths"`
	Err   string   `json:"err"`
}

// RoastStandaloneRange is the compute that lists the captured range's touched
// paths for a standalone PR round.
type RoastStandaloneRange struct{}

// assemblyFailed reports whether the assembler relayed a failed assembly: a
// nonzero exit or a cause, except the bounded-provenance cause, which is a
// usable bounded result. readinessOf derives the same split.
func assemblyFailed(r RoastAssembled) bool {
	return !strings.HasPrefix(r.Cause, roastBoundedCause) && (r.Exit != 0 || r.Cause != "")
}

// RoastAssembled is the mechanical assembler agent's relay of dispatch-text's
// assembly: the size script's exit code and fits line,
// and a cause when a step could not finish.
type RoastAssembled struct {
	Exit  int    `json:"exit" description:"Exit code of the last assembled-size run, or 2 when review-inputs failed."`
	Fits  string `json:"fits" maxlen:"1000" description:"The fits line from the last assembled-size run verbatim, or unavailable when review-inputs failed."`
	Cause string `json:"cause" maxlen:"1300" description:"Empty on success; otherwise the failed operation and evidence gap, prefixed with 'review input selection:' on review-inputs failure."`
}

// RoastSelection is the part of the assembler's review-inputs.json that decides
// readiness.
type RoastSelection struct {
	Status string   `json:"status"`
	Base   string   `json:"base"`
	Head   string   `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Gaps   []string `json:"gaps"`
}

// RoastReadinessOut is the assemble-args stdin document. It carries the
// review readiness and the opt-in cycle when present.
type RoastReadinessOut struct {
	ReadinessJSON string `json:"readinessJson"`
}

// RoastHandArgs acknowledges hand assembly (assemble-args exit 4). The next
// state reads the known args file; its location is not an agent result.
type RoastHandArgs struct{}

// RoastFacts are the prompt placeholders the assembled args and the plan
// supply. Their JSON names are the {{NAME}} tokens of the scout and reporter
// prompts, which the Engine binds by name from the computed output.
type RoastFacts struct {
	TaskCoverage string `json:"taskCoverageDispositions,omitempty"`
	Iteration    string `json:"ITERATION"`
	Inputs       string `json:"INPUTS"`
	Profile      string `json:"PROFILE"`
	PriorReport  string `json:"PRIOR_REPORT"`
	PunchListed  string `json:"PUNCH_LISTED"`
	// Unlanded is the reporter's {{UNLANDED}}: the caller's record of findings
	// whose fix was filed but never landed, one key per line (spw-dcs).
	Unlanded string `json:"UNLANDED"`
	// ReviewSections is the design scouts' {{REVIEW_SECTIONS}}: the whole spec,
	// or only the delta sections of a delta amend roast.
	ReviewSections string      `json:"REVIEW_SECTIONS"`
	CoreScouts     []RoastLane `json:"coreScouts"`
	AmendScope     string      `json:"AMEND_SCOPE"`
	// Scouts are the lane or lens names this round's assembled args hold a
	// prompt for, and DomainTemplate says whether it holds the shared domain
	// template (assemble-args omits it in PR mode and the regression prompt in
	// round 1): the triage check gates the activated lanes against them.
	Scouts         []string `json:"scoutPrompts"`
	DomainTemplate bool     `json:"domainTemplate"`
}

// Keep ancestry-checked snapshots separate from older label-only snapshots.
const roastTaskCoveragePath = "epic-task-coverage-{run}-{mode}-{round}.txt"

// roastPromptSet is the part of the assembled args' prompts object that names
// which scout prompts the round has.
type roastPromptSet struct {
	Scouts         map[string]json.RawMessage `json:"scouts"`
	DomainTemplate *string                    `json:"scoutDomainTemplate"`
}

// RoastDeduped is the deduped findings the panels judge.
type RoastDeduped struct {
	Findings []RoastFinding `json:"findings"`
	// Files is the findings as the writer takes them: one line per finding,
	// "<rank key>\t<compact JSON>\n", in finding order. RoastJudgeItems fills it.
	Files string `json:"findingFiles"`
	// Unjudged retains Nit/FYI candidates without dispatching a judge.
	Unjudged []RoastFinding `json:"unjudged,omitempty"`
	// Overflowed are the severe candidates the round's judge cap left
	// unjudged (roast policy rule 2): never nits, they stay open (the round
	// does not converge, the ledger merge holds them).
	Overflowed []RoastFinding `json:"overflowed,omitempty"`
	// Known counts the groups the ledger judge filter dropped before the judges.
	Known    int `json:"known,omitempty"`
	BelowBar int `json:"belowBar,omitempty"`
	// DroppedIDs retain the identities of leads excluded by the late-round bar
	// so the ledger does not treat their absence as verification.
	DroppedIDs []string `json:"droppedIds,omitempty"`
	// Synthesized are the ledger ids of findings no deduper suggestion backs:
	// synthesized for a raw finding the deduper left out, or every finding
	// of the fallback. Their Nit is no panel evidence (the drift rule).
	Synthesized []string `json:"synthesized,omitempty"`
}

// findingFiles renders the writer's input for fs. json.Marshal never emits a
// raw tab or newline, so a line holds one finding.
func findingFiles(fs []RoastFinding) (string, error) {
	var b strings.Builder
	for i, f := range fs {
		j, err := json.Marshal(f)
		if err != nil {
			return "", err
		}
		b.WriteString(findingKey(i) + "\t" + string(j) + "\n")
	}
	return b.String(), nil
}

func findingKey(rank int) string { return fmt.Sprintf("f%09d", rank+1) }

// RoastSeatVote is one seat's judgment, the 6.8 VERDICT contract
// (judge-seat-prompts.md "Output contract"): the seat's RoastSeatAnswer plus
// the seat's name and its vote.md, which the seat's Yields set. A REJECT or
// UNVERIFIED vote carries severity FYI.
type RoastSeatVote struct {
	Obligation  *Obligation    `json:"obligation,omitempty"`
	Seat        string         `json:"seat,omitempty"`
	Verdict     string         `json:"verdict"`
	Severity    string         `json:"severity"`
	Evidence    string         `json:"evidence"`
	PreExisting bool           `json:"preExisting,omitempty"`
	Doc         wf.Ref[string] `json:"doc,omitzero"`
}

// answer is the part of v its seat's agent returned.
func (v RoastSeatVote) answer() RoastSeatAnswer {
	return RoastSeatAnswer{Obligation: v.Obligation, Verdict: RoastSeatVerdict(v.Verdict), Severity: RoastSeverity(v.Severity), Evidence: v.Evidence, PreExisting: v.PreExisting}
}

// RoastSeatAnswer is what a judge seat's agent returns. Evidence is a short
// summary; the full evidence (a reproduce seat's command and its output, or
// its worked scenario) is in the seat's vote.md artifact, so long prose stays
// out of the JSON (sw-kjlr).
type RoastSeatVerdict string

type RoastSeatAnswer struct {
	Obligation  *Obligation      `json:"obligation,omitempty" description:"Optional obligation evidence for a reproduce CONFIRM in an obligation-enabled run."`
	Verdict     RoastSeatVerdict `json:"verdict" maxlen:"1000" description:"Seat judgment on whether the finding is real and material."`
	Severity    RoastSeverity    `json:"severity" maxlen:"1000" description:"Severity judgment for CONFIRM; set to FYI for REJECT or UNVERIFIED."`
	Evidence    string           `json:"evidence" maxlen:"1500" description:"Short summary leading with the deciding fact and key citation; full detail goes in vote.md."`
	PreExisting bool             `json:"preExisting,omitempty" description:"True when the defect was already present on the base branch (PR mode)."`
}

// RoastPanelVerdict carries agreement or the refute tiebreak decision.
// A full panel needs two decisive votes; must-fix severity needs two confirming
// must-fix votes. LostSeat preserves coverage loss even if the majority settles.
type RoastPanelVerdict struct {
	Finding     string          `json:"finding"`
	Severity    string          `json:"severity"`
	Confirmed   bool            `json:"confirmed"`
	NotVerified bool            `json:"notVerified"`
	LostSeat    bool            `json:"lostSeat,omitempty"`
	Votes       []RoastSeatVote `json:"votes"`
}

// RoastCoverage is the engine's route-and-coverage computation (S7).
type RoastCoverage struct {
	Qualifiers        []string `json:"qualifiers"`  // e.g. "low coverage", "converged"
	Blocking          int      `json:"blocking"`    // confirmed Blocking findings
	PanelCapped       bool     `json:"panelCapped"` // a panel cap left findings unjudged
	ReadinessComplete bool     `json:"readinessComplete"`
	LowCoverage       bool     `json:"lowCoverage"`
	// OtherFamilyLost is the scout lanes the other model family could not
	// run (scouts=both): its CLI missing, signed out or not launchable.
	OtherFamilyLost int `json:"otherFamilyLost,omitempty"`
	// AbsentFindings is the panels none of whose seats answered (roast
	// policy rule 4): recorded, never a coverage loss.
	AbsentFindings int `json:"absentFindings,omitempty"`
	// LostSeats is the panels that decided without a seat (or had none).
	LostSeats          int  `json:"lostSeats,omitempty"`
	Converged          bool `json:"converged"`
	NotVerifiedCount   int  `json:"notVerifiedCount"`
	ConfirmedFindings  int  `json:"confirmedFindings"`
	RejectedFindings   int  `json:"rejectedFindings"`
	OverflowedFindings int  `json:"overflowedFindings"`
	UnjudgedFindings   int  `json:"unjudgedFindings"`
	OpenConfirmed      int  `json:"openConfirmed"` // confirmed findings neither applied nor deferred (openConfirmed)
	// RoundConfirmed is this round's confirmed findings in the reviewed scope
	// (keptReportFindings): a round that confirms none is clean.
	RoundConfirmed int `json:"roundConfirmed"`
	Known          int `json:"known,omitempty"`    // groups the ledger judge filter dropped before the judges
	BelowBar       int `json:"belowBar,omitempty"` // raw leads that dedupe excluded under the late-round bar
	// ReadinessGap says why readiness is incomplete (empty when complete); the
	// report header carries it, so a degraded round never reads as silent.
	ReadinessGap string               `json:"readinessGap,omitempty"`
	Provenance   []RoastProvenanceRow `json:"provenance,omitempty"`
	ReviewGaps   []string             `json:"reviewGaps,omitempty"`
}

type RoastProvenanceItem struct {
	Group    string            `json:"group"`
	Finding  RoastBlindFinding `json:"finding"`
	Severity string            `json:"severity"`
	Votes    []RoastSeatVote   `json:"votes"`
}

type RoastProvenanceRequest struct {
	Head  string                `json:"provenanceHead"`
	Cycle *RoastCycle           `json:"cycle,omitempty"`
	Items []RoastProvenanceItem `json:"items"`
}

type RoastProvenanceRow struct {
	Group      string            `json:"group,omitempty" maxlen:"1000" description:"Exact group ID from the provenance request."`
	Provenance FindingProvenance `json:"provenance,omitempty" maxlen:"1000" description:"How this cycle's changes relate to the confirmed defect: 'regression' (landed fix brought back defective behavior), 'introduced-or-modified-this-cycle' (landed fix changed the mechanism), or 'earlier' (already present before this cycle)."`
	Evidence   string            `json:"evidence,omitempty" maxlen:"2700" description:"Short citation (fix commit, blame, or before-and-after comparison) backing the attribution."`
}

type RoastProvenanceResult struct {
	Rows []RoastProvenanceRow `json:"rows" description:"One attribution row per group that the available evidence can attribute; omit unattributable groups."`
}

// RoastReadiness is the caller's source-readiness evidence, as
// assemble-args relays it under reviewReadiness.
type RoastReadiness struct {
	Coverage   string `json:"coverage"`
	Provenance string `json:"provenance"`
	Basis      string `json:"basis"`
}

// ready reports whether the evidence is affirmative: complete coverage with
// available provenance and a nonempty basis naming the source evidence.
func (r RoastReadiness) ready() bool {
	return r.Coverage == "complete" && r.Provenance == "available" && strings.TrimSpace(r.Basis) != ""
}

// roastEvidence is everything the round's readiness derives from. A PR round
// reads its own assembler result and selection file; a design round reads the
// spec's git state. Nothing here is carried from a prior round.
type roastEvidence struct {
	Mode RoastMode
	// PR: the captured SHAs, whether the assembler ran, what it relayed and
	// the review-inputs.json it wrote (SelectionErr when unreadable).
	Base, Head   string
	AssemblerRan bool
	// AssemblerDead: the assembler was dispatched but relayed nothing.
	AssemblerDead bool
	Assembled     RoastAssembled
	Selection     RoastSelection
	SelectionErr  error
	// Design: the spec path, the settled tree's SHA and the dirty paths of
	// the worktree (GitErr when either git read was unavailable).
	Target     string
	TreeSHA    string
	DirtyPaths []string
	GitErr     error
	// Standalone PR: no assembler ran; the range's touched paths, or the git
	// error that kept them from being read.
	Standalone bool
	Touched    []string
	TouchedErr string
}

// readinessOf derives one round's review readiness (6.8 super-auto table row
// 4 for a PR round, super-design Review readiness for a design round). The
// default is unknown: only affirmative evidence of this round says otherwise.
func readinessOf(e roastEvidence) RoastReadiness {
	if e.Mode == ModeDesign {
		return designReadiness(e)
	}
	if e.Standalone {
		return standaloneReadiness(e)
	}
	unavailable := func(cause string) RoastReadiness {
		return RoastReadiness{Coverage: "unknown", Provenance: "unavailable", Basis: "assembler: unavailable — " + cause}
	}
	switch {
	case e.AssemblerDead:
		return unavailable("the assembler relayed no assembly (refused, dead or abandoned)")
	case !e.AssemblerRan:
		return unavailable("the assembly did not run")
	case strings.HasPrefix(e.Assembled.Cause, roastBoundedCause):
		return RoastReadiness{Coverage: "bounded", Provenance: "unavailable", Basis: e.Assembled.Cause}
	case e.Assembled.Exit != 0 || e.Assembled.Cause != "":
		cause := e.Assembled.Cause
		if cause == "" {
			cause = fmt.Sprintf("assembler exit %d", e.Assembled.Exit)
		}
		return unavailable(cause)
	case e.SelectionErr != nil:
		return unavailable("review-inputs.json unreadable: " + e.SelectionErr.Error())
	}
	sel, file := e.Selection, "review-inputs.json"
	switch {
	case sel.Status != "complete":
		return unavailable(fmt.Sprintf("%s: status %q", file, sel.Status))
	case len(sel.Gaps) > 0:
		return unavailable(fmt.Sprintf("%s: %d gaps", file, len(sel.Gaps)))
	case e.Base == "" || e.Head == "" || sel.Base != e.Base || sel.Head != e.Head:
		return unavailable(fmt.Sprintf("%s: covers %s..%s, not the captured %s..%s", file, sel.Base, sel.Head, e.Base, e.Head))
	}
	return RoastReadiness{Coverage: "complete", Provenance: "available",
		Basis: fmt.Sprintf("%s: status complete, no gaps, captured %s..%s", file, e.Base, e.Head)}
}

// standaloneReadiness is a PR round no run produced: the range is reviewable in
// full once its touched paths are scoped by reviewPathspec (run records and
// evidence never reach this set). 6.8 left readiness to the caller; the binary
// is the caller.
func standaloneReadiness(e roastEvidence) RoastReadiness {
	rng := fmt.Sprintf("standalone pr %s..%s", e.Base, e.Head)
	if e.TouchedErr != "" {
		return RoastReadiness{Coverage: "unknown", Provenance: "unavailable", Basis: rng + ": git diff failed: " + e.TouchedErr}
	}
	return RoastReadiness{Coverage: "complete", Provenance: "available", Basis: rng + ": no run records in range"}
}

func designReadiness(e roastEvidence) RoastReadiness {
	unknown := func(why string) RoastReadiness {
		return RoastReadiness{Coverage: "unknown", Provenance: "unknown", Basis: why}
	}
	if e.GitErr != nil {
		return unknown("the spec's git state could not be read: " + e.GitErr.Error())
	}
	var dirty []string
	for _, p := range e.DirtyPaths {
		if p == e.Target || strings.HasPrefix(p, strings.TrimSuffix(e.Target, "/")+"/") {
			dirty = append(dirty, p)
		}
	}
	switch {
	case e.TreeSHA == "":
		return unknown("the settled tree has no head commit")
	case len(dirty) > 0:
		return unknown("the spec has uncommitted changes: " + strings.Join(dirty, ", "))
	}
	return RoastReadiness{Coverage: "complete", Provenance: "available",
		Basis: fmt.Sprintf("settled tree @%s: %s", e.TreeSHA, e.Target)}
}

// RoastReporterIn are the reporter-prompt placeholders the engine renders from
// the round's coverage and panel results. INDEPENDENCE is kept literal: the
// args JSON already rendered the template line, and the one sentence that
// quotes the token is meant to keep it.
type RoastReporterIn struct {
	PacketsJSON   string `json:"PACKETS_JSON"`
	CoverageJSON  string `json:"COVERAGE_JSON"`
	CoverageLine  string `json:"COVERAGE_LINE"`
	SeatAgreement string `json:"SEAT_AGREEMENT"`
	Independence  string `json:"INDEPENDENCE"`
}

// RoastEnforced is the round's report after the engine computed the verdict
// (S9): the verdict, the report's path and the markdown rendered from the
// reporter's typed result with the engine's own qualifiers and header lines.
// RoastWriteReport writes it at Path; no agent writes the report file.
type RoastEnforced struct {
	Verdict        RoastVerdict `json:"verdict"`
	Path           string       `json:"path"`
	ReportMarkdown string       `json:"reportMarkdown"`
	ReportPayload  string       `json:"reportPayload"` // the typed result as one JSON line, the view (ReportView) as one, then the markdown
	// Confirmed is the round's kept confirmed findings as the report carries
	// them; a degraded round (no reporter) carries the panel's confirmations.
	Confirmed []ReportFinding `json:"confirmed,omitempty"`
}

// roastConverged preserves the iterative two-round minimum. A standalone
// single-pass review can converge on round 1, and never on a degraded, panel-capped, readiness-incomplete or
// Blocking round, nor when a stage was lost (low coverage). A confirmed
// finding still open holds the loop open only while the round confirms
// findings of its own: a clean round (it confirms none) converges whatever
// the round number, and the earlier findings it leaves open go to the
// loop's ledger exit, which fixes or parks them (fix-loop-depth §8: a clean
// round is never a cap stall). roastVerdict tests this before the cap.
func roastConverged(in RoastInput, degraded bool, cov RoastCoverage) bool {
	return (in.SinglePass || in.Iteration >= 2) && !degraded && !cov.PanelCapped && cov.ReadinessComplete &&
		cov.Blocking == 0 && (cov.OpenConfirmed == 0 || cov.RoundConfirmed == 0) && !cov.LowCoverage
}

// roastVerdict is the round's verdict: degraded when a pipeline stage's
// fallback produced the report, converged by the qualifier rule, capped when
// the caller's cap is reached without converging, else not-converged.
func roastVerdict(in RoastInput, degraded bool, cov RoastCoverage) RoastVerdict {
	switch {
	case degraded:
		return Degraded
	case roastConverged(in, degraded, cov):
		return Converged
	case in.Cap > 0 && in.Iteration >= in.Cap:
		return Capped
	}
	return NotConverged
}

// ---------------------------------------------------------------- marker types

// States of the super-roast definition.
type (
	RoastPreFlight            struct{} // S0
	RoastAssembler            struct{} // S1, PR: the mechanical assembler agent
	RoastReadinessFacts       struct{} // S1, the round's review readiness
	RoastStandaloneReadiness  struct{} // S1, standalone PR: readiness from the range
	RoastAssembleArgs         struct{} // S1
	RoastHandAssemble         struct{} // S1, assemble-args exit 4
	RoastRunFacts             struct{} // S1, prompt placeholders from the args
	RoastTriage               struct{} // S3
	RoastCoreScouts           struct{} // S3
	RoastExtraLanes           struct{} // S4, the activated lanes (none after a dead triage)
	RoastExtraScouts          struct{} // S4
	RoastRawFindings          struct{} // S4, pools both fan-outs for dedupe
	RoastDedupeCandidates     struct{} // S5, shortlists ledger entries for dedupe
	RoastDedupe               struct{} // S5
	RoastDedupeFallback       struct{} // S5, dedupe dead twice
	RoastJudgeItems           struct{} // S6, the findings the panels judge
	RoastWriteFindings        struct{} // S6, writes one findings file per judged finding
	RoastWriteFindingsRecheck struct{} // S6, re-checks the files when the writer is uncertain (sw-y1sf)
	RoastJudges               struct{} // S6
	RoastIdentityPairs        struct{} // S6, confirmed severe findings with proposed links
	RoastIdentityJudges       struct{} // S6, independently compare proposed identities
	RoastProvenanceItems      struct{} // S6, confirmed panel groups with frozen cycle evidence
	RoastProvenanceJudge      struct{} // S6, attest behavior against the cycle
	RoastRouteCoverage        struct{} // S7
	RoastReporterInputs       struct{} // S8, reporter placeholders
	RoastReporter             struct{} // S8
	RoastFallbackReport       struct{} // S8, reporter dead twice
	RoastEnforce              struct{} // S9
	RoastWriteReport          struct{} // S10
	RoastWriteReportRecheck   struct{} // S10, re-checks the files when the writer is uncertain (sw-y1sf)
	RoastLedgerMerge          struct{} // S10, the round exit ledger merge
	RoastVerdictRoute         struct{} // S11, merged
)

// States of the scout, panel and seat child definitions.
type (
	RoastScoutFamily         struct{}
	RoastScoutRun            struct{}
	RoastScoutRunOther       struct{}
	RoastScoutFixReview      struct{}
	RoastScoutFixReviewOther struct{}
	RoastScoutDone           struct{}
	RoastScoutDead           struct{}
	RoastScoutUnavailable    struct{}
	RoastPanelRoster         struct{}
	RoastPanelSeats          struct{}
	RoastPanelDecision       struct{}
	RoastPanelRefuteRoster   struct{}
	RoastPanelRefute         struct{}
	RoastPanelSettled        struct{}
	RoastPanelLost           struct{}
	RoastSeatJudge           struct{}
	RoastSeatConfirmed       struct{}
	RoastSeatRefuted         struct{}
	RoastSeatUnverified      struct{}
	RoastSeatDead            struct{}
	RoastIdentityJudge       struct{}
	RoastIdentitySettled     struct{}
	RoastIdentityLost        struct{}
)

// ---------------------------------------------------------------- prompt tables

// roastScoutRefs is every scout prompt the args JSON can hold: one pointer per
// PR lane and design lens (names shared by both modes appear once).
func roastScoutRefs() []string {
	var refs []string
	seen := map[string]bool{}
	for _, n := range append(slices.Clone(PRLanes), DesignLenses...) {
		if !seen[n] {
			seen[n] = true
			refs = append(refs, RoastArgsRef(ScoutPointer(n)))
		}
	}
	return append(refs, RoastArgsRef(scoutDomainTemplatePointer))
}

// roastKnownLane reports whether name has a scout prompt: a row, or the shared
// domain template for a non-empty "domain:<name>".
func roastKnownLane(name string) bool {
	if strings.HasPrefix(name, domainPrefix) {
		return len(name) > len(domainPrefix)
	}
	return slices.Contains(PRLanes, name) || slices.Contains(DesignLenses, name)
}

// roastSeatRefs is the three judge-seat prompts of the args JSON.
func roastSeatRefs() []string {
	refs := make([]string, len(JudgeSeats))
	for i, s := range JudgeSeats {
		refs[i] = RoastArgsRef(SeatPointer(s))
	}
	return refs
}

func laneRef(l RoastLane) string {
	if strings.HasPrefix(l.Name, domainPrefix) {
		return RoastArgsRef(scoutDomainTemplatePointer)
	}
	return RoastArgsRef(ScoutPointer(l.Name))
}
func seatRef(s RoastSeat) string { return RoastArgsRef(SeatPointer(s.Name)) }

// checkDedupeGroups is the dedupe answer's rule: at least one group when
// there are raw findings, every group names a raw ID and a severity, and
// explicit ledger IDs are unique. Merge drops invalid or repeated raw IDs
// and preserves the unclaimed raw findings.
func checkDedupeGroups(gs []RoastDedupeGroup, nRaw int) error {
	if len(gs) == 0 && nRaw > 0 {
		return fmt.Errorf("dedupe returned no groups for %d raw findings", nRaw)
	}
	referenced := map[string]bool{}
	for i, g := range gs {
		switch {
		case len(g.IDs) == 0:
			return fmt.Errorf("group %d has no ids", i)
		case !slices.Contains(roastSeverities, string(g.SuggestedSeverity)):
			return fmt.Errorf("group %d: suggestedSeverity %q is not one of %v", i, g.SuggestedSeverity, roastSeverities)
		}
		if g.LedgerID != nil {
			id := *g.LedgerID
			if id == "" || referenced[id] {
				return fmt.Errorf("group %d: ledgerId %q must be nonempty and used by only one group", i, id)
			}
			referenced[id] = true
		}
	}
	return nil
}

// checkDedupeAnswer allows explicit drops only when the late-round bar applies.
func checkDedupeAnswer(answer RoastDedupeGroups, raw []RoastRawFinding, late bool) error {
	if len(answer.Dropped) == 0 {
		return checkDedupeGroups(answer.Groups, len(raw))
	}
	if !late {
		return fmt.Errorf("dedupe may drop raw findings only in a late round")
	}
	dropped := make(map[int]bool, len(answer.Dropped))
	for _, drop := range answer.Dropped {
		if drop.ID == nil {
			return fmt.Errorf("dedupe drop needs an integer id")
		}
		id := *drop.ID
		switch {
		case id < 0 || id >= len(raw):
			return fmt.Errorf("dedupe drop id %d is not a raw finding", id)
		case raw[id].FailedFix != nil:
			return fmt.Errorf("dedupe cannot drop raw finding %d: it reports a failed fix", id)
		case dropped[id]:
			return fmt.Errorf("dedupe repeats drop id %d", id)
		case strings.TrimSpace(drop.Reason) == "":
			return fmt.Errorf("dedupe drop id %d needs a reason", id)
		}
		dropped[id] = true
	}
	for _, group := range answer.Groups {
		for _, id := range group.IDs {
			if dropped[id] {
				return fmt.Errorf("dedupe id %d is both grouped and dropped", id)
			}
		}
	}
	return checkDedupeGroups(answer.Groups, len(raw)-len(dropped))
}

// checkDedupeLedger checks explicit links against the dispatched shortlist.
// A retained explicit link may not share an identity with another retained
// group, even when that group derives the ID from its anchor and claim.
func checkDedupeLedger(groups []RoastDedupeGroup, raw []RoastRawFinding, candidates []RoastLedgerCandidate) error {
	hasLinks := false
	for i, g := range groups {
		if g.LedgerID == nil {
			continue
		}
		hasLinks = true
		if !slices.ContainsFunc(candidates, func(c RoastLedgerCandidate) bool { return c.ID == *g.LedgerID }) {
			return fmt.Errorf("group %d: ledgerId %q is not a candidate", i, *g.LedgerID)
		}
	}
	if !hasLinks {
		return nil
	}
	retained, _ := retainedDedupeGroups(groups, len(raw))
	seen := map[string]bool{}
	for _, g := range retained {
		f := mergeGroup(raw, g)
		linked := g.LedgerID != nil
		id := roastLedgerID(f.LedgerID, f.Location, f.Claim)
		if priorLinked, exists := seen[id]; exists && (priorLinked || linked) {
			return fmt.Errorf("ledgerId %q identifies more than one group", id)
		}
		seen[id] = linked
	}
	return nil
}

// checkSeatVote is the seat's rule, the 6.8 VERDICT schema: a verdict, a
// severity and evidence, all required.
func checkSeatVote(v RoastSeatAnswer) error {
	switch {
	case !slices.Contains(roastVerdicts, string(v.Verdict)):
		return fmt.Errorf("verdict %q is not one of %v", v.Verdict, roastVerdicts)
	case !slices.Contains(roastSeverities, string(v.Severity)):
		return fmt.Errorf("severity %q is not one of %v", v.Severity, roastSeverities)
	case strings.TrimSpace(v.Evidence) == "":
		return fmt.Errorf("vote has no evidence")
	}
	return nil
}

// checkScoutFindings is the scouts' findings-schema rule: every finding has a
// claim, a location and evidence, and a kind, when given, is a 6.8 kind.
// Severity is not a scout field.
func checkScoutFindings(fs []RoastScoutFinding) error {
	for i, f := range fs {
		switch {
		case strings.TrimSpace(f.Claim) == "":
			return fmt.Errorf("finding %d has no claim", i)
		case strings.TrimSpace(f.Location) == "":
			return fmt.Errorf("finding %d has no location", i)
		case strings.TrimSpace(f.Evidence) == "":
			return fmt.Errorf("finding %d has no evidence", i)
		case f.Kind != "" && !slices.Contains(roastKinds, string(f.Kind)):
			return fmt.Errorf("finding %d: kind %q is not one of %v", i, f.Kind, roastKinds)
		}
	}
	return nil
}

// ---------------------------------------------------------------- children

// scoutChild is the Map template of one scout lane. A scout that dies is
// counted (its terminal is RoastScoutDead) and the fan-out continues
// (AllSettled); scouts are report-only and write nothing (invariant 1). The
// lane's prompt is the args JSON's own, picked by the lane name.
//
// A lane runs on the coordinator's family (RoastScoutRun) or, for a lane
// marked Other (scouts=both), on the run's other family (RoastScoutRunOther):
// two agent states, because a family is a per-state dispatch hint, in one
// fan-out, so both families' scouts run at once. An other-family run whose
// harness is unavailable settles RoastScoutUnavailable, never on the home
// family.
func scoutChild(name string) wf.Child[RoastLane, RoastScoutResult] {
	d := wf.New(name)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	registerAgentStringEnum[RoastScoutKind](d, "roast-scout-kind", append(slices.Clone(roastKinds), "")...).
		Describe("ISSUE", "PR-mode finding.").
		Describe("GAP", "Design-mode finding: unaddressed by the spec.").
		Describe("UNVERIFIED-ASSUMPTION", "Design-mode finding: the design leans on something unverified.").
		Describe("", "Omit for an ordinary design-mode finding that is neither a gap nor an unverified assumption.")
	// A lane that carries reviewFixes (the scoped amendment's regression
	// lens) runs on a fix-review state, whose answer alone has
	// reviewedFixIds; every other scout's answer has no such field, so it
	// cannot fill it (sw-tydx).
	pick := wf.NewCompute[RoastScoutFamily](d, func(c wf.Ctx) (roastScoutPick, error) {
		l := wf.InputOf[RoastLane](c)
		return roastScoutPick{Other: l.Other, Review: l.ReviewFixes != nil}, nil
	})
	run := wf.NewAgent[RoastScoutRun, RoastScoutAnswer](d)
	other := wf.NewAgent[RoastScoutRunOther, RoastScoutAnswer](d)
	review := wf.NewAgent[RoastScoutFixReview, RoastScoutReviewAnswer](d)
	reviewOther := wf.NewAgent[RoastScoutFixReviewOther, RoastScoutReviewAnswer](d)
	done := wf.NewTerminal[RoastScoutDone](d, wf.Success)
	dead := wf.NewTerminal[RoastScoutDead](d, wf.Stopped)
	unavailable := wf.NewTerminal[RoastScoutUnavailable](d, wf.Stopped)
	home, away := pick.To(run, "home family"), pick.To(other, "other family")
	reviewHome, reviewAway := pick.To(review, "home family, fixes to review"), pick.To(reviewOther, "other family, fixes to review")
	pick.Route(func(o roastScoutPick, _ wf.Ctx) wf.Edge[RoastScoutFamily] {
		switch {
		case o.Review && o.Other:
			return reviewAway
		case o.Review:
			return reviewHome
		case o.Other:
			return away
		}
		return home
	}, home, away, reviewHome, reviewAway)
	run.Dispatch(wf.ModelTier(wf.TierStrong))
	other.Dispatch(wf.OnFamily(wf.FamilyOther), wf.ModelTier(wf.TierStrong))
	review.Dispatch(wf.ModelTier(wf.TierStrong))
	reviewOther.Dispatch(wf.OnFamily(wf.FamilyOther), wf.ModelTier(wf.TierStrong))
	run.Spec(scoutPrompt(d, "RoastScoutRun"), wf.Attempts(1, run.To(dead, "scout dead: counted, lane lost")).
		OnClass(wf.Blocked, run.To(dead, "scout blocked: counted, lane lost")), scoutFindingsCheck())
	other.Spec(scoutPrompt(d, "RoastScoutRunOther"), wf.Attempts(1, other.To(dead, "other-family scout dead: counted, lane lost")).
		OnClass(wf.Blocked, other.To(dead, "other-family scout blocked: counted, lane lost")).
		OnClass(wf.Unavailable, other.To(unavailable, "other family unavailable: counted, lane lost")), scoutFindingsCheck())
	review.Spec(scoutPrompt(d, "RoastScoutFixReview"), wf.Attempts(1, review.To(dead, "fix-review scout dead: counted, lane lost")).
		OnClass(wf.Blocked, review.To(dead, "fix-review scout blocked: counted, lane lost")), scoutReviewChecks()...)
	reviewOther.Spec(scoutPrompt(d, "RoastScoutFixReviewOther"), wf.Attempts(1, reviewOther.To(dead, "other-family fix-review scout dead: counted, lane lost")).
		OnClass(wf.Blocked, reviewOther.To(dead, "other-family fix-review scout blocked: counted, lane lost")).
		OnClass(wf.Unavailable, reviewOther.To(unavailable, "other family unavailable: counted, lane lost")), scoutReviewChecks()...)
	run.Then(run.To(done, "findings returned"))
	other.Then(other.To(done, "other-family findings returned"))
	review.Then(review.To(done, "findings and reviewed fixes returned"))
	reviewOther.Then(reviewOther.To(done, "other-family findings and reviewed fixes returned"))
	// The family tag is the harness the accepted output came from (claude,
	// codex, ...), from the engine's hand-out record, never the scout's word.
	wf.Yield(done, func(c wf.Ctx) RoastScoutResult {
		l := wf.InputOf[RoastLane](c)
		var res RoastScoutResult
		var family string
		switch {
		case l.ReviewFixes != nil && l.Other:
			res, family = wf.OutputOf(c, reviewOther).result(), wf.HarnessOf(c, reviewOther)
		case l.ReviewFixes != nil:
			res, family = wf.OutputOf(c, review).result(), wf.HarnessOf(c, review)
		case l.Other:
			res, family = wf.OutputOf(c, other).result(), wf.HarnessOf(c, other)
		default:
			res, family = wf.OutputOf(c, run).result(), wf.HarnessOf(c, run)
		}
		res.Lane, res.Family, res.Unavailable = l.Name, family, false
		return res
	})
	wf.Yield(dead, func(c wf.Ctx) RoastScoutResult {
		return RoastScoutResult{Lane: wf.InputOf[RoastLane](c).Name}
	})
	wf.Yield(unavailable, func(c wf.Ctx) RoastScoutResult {
		return RoastScoutResult{Lane: wf.InputOf[RoastLane](c).Name, Unavailable: true}
	})
	return wf.Typed[RoastLane, RoastScoutResult](d)
}

// roastScoutPick is where a lane's scout runs: its family, and whether it
// has fixes to review.
type roastScoutPick struct {
	Other  bool `json:"other"`
	Review bool `json:"review"`
}

// UnmarshalJSON also reads the pick a journal recorded before sw-tydx, a bare
// bool (the family), as a pick with no fixes to review.
func (p *roastScoutPick) UnmarshalJSON(raw []byte) error {
	var other bool
	if json.Unmarshal(raw, &other) == nil {
		*p = roastScoutPick{Other: other}
		return nil
	}
	type wire roastScoutPick
	var w wire
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	*p = roastScoutPick(w)
	return nil
}

// RoastScoutAnswer is an ordinary scout's answer: its findings only.
type RoastScoutAnswer struct {
	Findings []RoastScoutFinding `json:"findings" description:"Raw findings raised by this scout lane (empty array when none)."`
}

func (a RoastScoutAnswer) result() RoastScoutResult { return RoastScoutResult{Findings: a.Findings} }

// RoastScoutReviewAnswer is the fix-review scout's answer: its findings and
// the IDs of the requested fixes it checked, each one of its request's.
type RoastScoutReviewAnswer struct {
	Findings       []RoastScoutFinding `json:"findings" description:"Raw findings raised by this fix-review scout lane (empty array when none)."`
	ReviewedFixIDs []FindingID         `json:"reviewedFixIds" description:"Exact IDs from reviewFixes.items whose named claims were checked against the amendment, whether the fix held or regressed; omit any unchecked ID."`
}

func (a RoastScoutReviewAnswer) result() RoastScoutResult {
	r := RoastScoutResult{Findings: a.Findings, Reviewed: []string{}}
	for _, id := range a.ReviewedFixIDs {
		r.Reviewed = append(r.Reviewed, id.String())
	}
	return r
}

// scoutPrompt is a scout state's prompt: the lane's own, with the state's
// scratch dir.
func scoutPrompt(d *wf.Def, state string) wf.Prompt {
	return tieredPromptFor(stateOf(d, state), laneRef, roastScoutRefs(), wf.ChildInput(), runBriefInput(briefScout))
}

// scoutFindingsCheck is the findings check every scout state runs.
func scoutFindingsCheck() wf.Check[RoastScoutAnswer] {
	return wf.Checkf("findings-schema", func(r RoastScoutAnswer, _ wf.Ctx) error { return checkScoutFindings(r.Findings) }).
		Accepts(RoastScoutAnswer{Findings: []RoastScoutFinding{{Claim: "missing guard", Location: "worker.go:12", Evidence: "nil reaches dereference"}}}).
		Refuses(RoastScoutAnswer{Findings: []RoastScoutFinding{{}}}, "finding 0 has no claim")
}

// scoutReviewChecks are the fix-review scout's checks: its findings, and its
// reviewed fix IDs against the request.
func scoutReviewChecks() []wf.Check[RoastScoutReviewAnswer] {
	_ = findingGrammars
	f1 := form.MustParse[findingIDGrammar]("F1")
	return []wf.Check[RoastScoutReviewAnswer]{
		wf.Checkf("findings-schema", func(r RoastScoutReviewAnswer, _ wf.Ctx) error { return checkScoutFindings(r.Findings) }).
			Accepts(RoastScoutReviewAnswer{Findings: []RoastScoutFinding{{Claim: "missing guard", Location: "worker.go:12", Evidence: "nil reaches dereference"}}, ReviewedFixIDs: []FindingID{}}).
			Refuses(RoastScoutReviewAnswer{Findings: []RoastScoutFinding{{}}, ReviewedFixIDs: []FindingID{}}, "finding 0 has no claim"),
		wf.Checkf("reviewed-fixes", func(r RoastScoutReviewAnswer, c wf.Ctx) error {
			return checkScoutReview(r.result(), wf.InputOf[RoastLane](c).ReviewFixes)
		}).Accepts(RoastScoutReviewAnswer{Findings: []RoastScoutFinding{}, ReviewedFixIDs: []FindingID{}}).
			Refuses(RoastScoutReviewAnswer{Findings: []RoastScoutFinding{}, ReviewedFixIDs: []FindingID{f1}}, `reviewed fix "F1" was not requested`),
	}
}

// seatChild is the Map template of one judge seat. A seat that confirms ends
// in a Success terminal. A dead
// seat gets one retry (D3 invariant 9) before its terminal. The seat's prompt
// is the args JSON's own for its name, and the finding under judgment is the
// prompt's {{FINDING_JSON}}.
func seatChild() wf.Child[RoastSeat, RoastSeatVote] {
	d := wf.New("super-roast-judge-seat")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	registerAgentStringEnum[RoastSeatVerdict](d, "roast-seat-verdict", roastVerdicts...).
		Describe("CONFIRM", "The finding is real and material.").
		Describe("REJECT", "The finding is not real or not material; set severity to FYI.").
		Describe("UNVERIFIED", "The evidence is inconclusive, including when reproduce cannot build or run a fair case or complete a worked design scenario; set severity to FYI.")
	registerAgentStringEnum[RoastSeverity](d, "roast-severity", roastSeverities...).
		Describe("Blocking", "If unaddressed, the change or design is likely to be wrong, lose data, or fail its core purpose; must fix before proceeding.").
		Describe("Should-fix", "Significant risk or rework; address before or soon after merge.").
		Describe("Nit", "Real but low-impact.").
		Describe("FYI", "Context or observation, no action required (also used with REJECT or UNVERIFIED seat verdicts).")
	judge := wf.NewAgent[RoastSeatJudge, RoastSeatAnswer](d)
	// The seat's full evidence: long prose stays out of the vote's JSON.
	voteDoc := wf.NewArtifact[string](judge, "vote.md")
	confirmed := wf.NewTerminal[RoastSeatConfirmed](d, wf.Success)
	refuted := wf.NewTerminal[RoastSeatRefuted](d, wf.Stopped)
	unverified := wf.NewTerminal[RoastSeatUnverified](d, wf.Stopped)
	dead := wf.NewTerminal[RoastSeatDead](d, wf.Stopped)
	toConfirmed := judge.To(confirmed, "confirm")
	toRefuted := judge.To(refuted, "refute").Ends("seat refuted the finding; the yielded REJECT vote carries its evidence")
	toUnverified := judge.To(unverified, "unverified")
	judge.Dispatch(wf.ModelTier(wf.TierStandard))
	judge.Spec(tieredPromptFor(stateOf(d, "RoastSeatJudge")+"-{mode}-{round}-{finding.id}-{name}", seatRef, roastSeatRefs(), wf.As("FINDING_JSON", wf.ChildInput()), coveragePromptInput(), runBriefInput(briefJudge),
		wf.Bound(taskCoverageInput, inRecords(roastTaskCoveragePath))),
		wf.Attempts(2, judge.To(dead, "seat dead twice: judge lost")).
			OnClass(wf.Blocked, judge.To(dead, "seat blocked: judge lost")),
		wf.Checkf("vote-schema", func(v RoastSeatAnswer, _ wf.Ctx) error { return checkSeatVote(v) }).
			Accepts(RoastSeatAnswer{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "nil reaches dereference"}).
			Refuses(RoastSeatAnswer{Verdict: "CONFIRM", Severity: "Blocking"}, "vote has no evidence"))
	judge.Route(func(v RoastSeatAnswer, _ wf.Ctx) wf.Edge[RoastSeatJudge] {
		switch v.Verdict {
		case "CONFIRM":
			return toConfirmed
		case "UNVERIFIED":
			return toUnverified
		}
		return toRefuted
	}, toConfirmed, toRefuted, toUnverified)
	vote := func(c wf.Ctx) RoastSeatVote {
		a := wf.OutputOf(c, judge)
		return RoastSeatVote{Obligation: a.Obligation, Seat: wf.InputOf[RoastSeat](c).Name, Verdict: string(a.Verdict),
			Severity: string(a.Severity), Evidence: a.Evidence, PreExisting: a.PreExisting, Doc: wf.RefOf(c, voteDoc)}
	}
	wf.Yield(confirmed, vote)
	wf.Yield(refuted, vote)
	wf.Yield(unverified, vote)
	wf.Yield(dead, func(c wf.Ctx) RoastSeatVote { return RoastSeatVote{Seat: wf.InputOf[RoastSeat](c).Name} })
	return wf.Typed[RoastSeat, RoastSeatVote](d)
}

// judgePanelChild runs ground/reproduce independently, then refute only if
// their verdict and must-fix classification do not agree. Nit/FYI stay unjudged.
func judgePanelChild() wf.Child[fsx.File, RoastPanelVerdict] {
	d := wf.New("super-roast-judge-panel")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	findingFile := fsx.ReadJSON[RoastFinding](inRecords(roastFindingsDir)+"/{name}", "")
	modeArg := fsx.ReadJSON[RoastMode](inRecords(roastArgsPath), "/mode")
	roster := wf.NewCompute[RoastPanelRoster](d, func(c wf.Ctx) ([]RoastSeat, error) {
		f, err := wf.Observed(c, findingFile)
		if err != nil {
			return nil, err
		}
		mode, err := wf.Observed(c, modeArg)
		if err != nil {
			return nil, err
		}
		return []RoastSeat{{Name: "ground", Finding: f.blind(), Mode: mode}, {Name: "reproduce", Finding: f.blind(), Mode: mode}}, nil
	})
	roster.Observes(findingFile, modeArg)
	seats := wf.NewMap[RoastPanelSeats, RoastSeat, string, RoastSeatVote](d,
		wf.FromCompute(roster, func(s []RoastSeat) []RoastSeat { return s }), func(s RoastSeat) string { return s.Name }, seatChild())
	initialVotes := func(c wf.Ctx) []RoastSeatVote { return seatVotes(wf.Joined(c, seats)) }
	decision := wf.NewCompute[RoastPanelDecision](d, func(c wf.Ctx) (string, error) {
		votes := initialVotes(c)
		if roastVotesAgree(votes) {
			return "settled", nil
		}
		return "refute", nil
	})
	refuteRoster := wf.NewCompute[RoastPanelRefuteRoster](d, func(c wf.Ctx) ([]RoastSeat, error) {
		s := wf.ComputedOf(c, roster)[0]
		s.Name = "refute"
		s.PriorVotes = initialVotes(c)
		return []RoastSeat{s}, nil
	})
	refute := wf.NewMap[RoastPanelRefute, RoastSeat, string, RoastSeatVote](d,
		wf.FromCompute(refuteRoster, func(s []RoastSeat) []RoastSeat { return s }), func(s RoastSeat) string { return s.Name }, seatChild())
	done := wf.NewTerminal[RoastPanelSettled](d, wf.Success)
	lost := wf.NewTerminal[RoastPanelLost](d, wf.Stopped)
	roster.Retry(wf.Attempts(1, roster.To(lost, "finding file unreadable: panel lost")).OnClass(wf.Unavailable, roster.To(lost, "finding file unavailable: panel lost")))
	roster.ThenTo(seats, "initial independent seats")
	seats.OnSiblingFailure(wf.ContinueSiblings).Join(wf.AllSettled(), seats.To(decision, "initial seats settled"), seats.To(decision, "initial seat lost"))
	tie, settled := decision.To(refuteRoster, "disagreement or missing decision: refute"), decision.To(done, "initial agreement")
	decision.Route(func(next string, _ wf.Ctx) wf.Edge[RoastPanelDecision] {
		if next == "refute" {
			return tie
		}
		return settled
	}, tie, settled)
	refuteRoster.ThenTo(refute, "one fresh refute seat")
	refute.OnSiblingFailure(wf.ContinueSiblings).Join(wf.AllSettled(), refute.To(done, "tiebreak settled"), refute.To(done, "tiebreak lost"))
	wf.Yield(done, func(c wf.Ctx) RoastPanelVerdict {
		votes := append(initialVotes(c), seatVotes(wf.Joined(c, refute))...)
		expected := 2
		if wf.ComputedOf(c, decision) == "refute" {
			expected++
		}
		return panelVerdict(wf.ComputedOf(c, roster)[0].Finding.ID, votes, expected)
	})
	wf.Yield(lost, func(wf.Ctx) RoastPanelVerdict { return RoastPanelVerdict{NotVerified: true} })
	return wf.Typed[fsx.File, RoastPanelVerdict](d)
}

// identityChild checks only the proposed link after the ordinary panel finishes.
func identityChild() wf.Child[RoastIdentityPair, RoastIdentityVote] {
	d := wf.New("super-roast-identity")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	answers := wf.NewEnum(d, "same-defect", sameDefectYes, sameDefectNo, sameDefectUncertain).
		Describe(sameDefectYes, "The evidence supports that the current finding and prior ledger entry describe the same underlying defect.").
		Describe(sameDefectNo, "The claims describe different defects.").
		Describe(sameDefectUncertain, "The evidence leaves the identity unresolved.")
	judge := wf.NewAgent[RoastIdentityJudge, RoastIdentityVote](d)
	settled := wf.NewTerminal[RoastIdentitySettled](d, wf.Success)
	lost := wf.NewTerminal[RoastIdentityLost](d, wf.Stopped)
	judge.Dispatch(wf.ModelTier(wf.TierStandard))
	judge.Spec(tieredPromptFile(stateOf(d, "RoastIdentityJudge")+"-{mode}-{round}-{key}",
		SkillPrompt("super-roast/identity-judge-prompt.md"), wf.As("IDENTITY_JSON", wf.ChildInput())),
		wf.Attempts(1, judge.To(lost, "identity judge lost: separate finding")).
			OnClass(wf.Blocked, judge.To(lost, "identity judge blocked: separate finding")))
	toSettled := judge.To(settled, "identity vote returned")
	judge.RouteCases(wf.Cases(func(v RoastIdentityVote) RoastIdentityAnswer { return v.SameDefect }, answers,
		wf.On(sameDefectYes, toSettled), wf.On(sameDefectNo, toSettled), wf.On(sameDefectUncertain, toSettled)))
	wf.Yield(settled, func(c wf.Ctx) RoastIdentityVote { return wf.OutputOf(c, judge) })
	wf.Yield(lost, func(wf.Ctx) RoastIdentityVote { return RoastIdentityVote{SameDefect: sameDefectUncertain} })
	return wf.Typed[RoastIdentityPair, RoastIdentityVote](d)
}

// absent is a panel none of whose seats answered (each retried once and
// lost): recorded unjudged, it holds nothing up. It is read from the
// verdict's own fields, so the recorded result type is unchanged (adoption).
func (v RoastPanelVerdict) absent() bool { return v.NotVerified && v.LostSeat && len(v.Votes) == 0 }

// panelVerdict decides a panel on the seats that answered (roast policy
// rule 4, vision 2026-11-20): a seat that failed or was lost was retried once
// and is absent. With every seat answering the verdict's quorum is two; with
// a seat lost it is the seats that answered, at most two; with none answering
// the panel is absent. A must-fix confirmation needs two votes whatever was
// lost. LostSeat records the loss either way.
func panelVerdict(id string, votes []RoastSeatVote, expected int) RoastPanelVerdict {
	lost := len(votes) < expected
	if len(votes) == 0 {
		return RoastPanelVerdict{Finding: id, NotVerified: true, LostSeat: lost, Votes: []RoastSeatVote{}}
	}
	quorum := 2
	if lost {
		quorum = min(2, len(votes))
	}
	out := roastPanelVerdict(id, votes, quorum)
	out.LostSeat = lost
	// Only the verdict's quorum drops: a must-fix confirmation still needs two
	// must-fix votes (reporter-prompt.md's quorum, guard-audit F6). With fewer,
	// the finding stays not verified, and open.
	if out.Confirmed && quorum < 2 && slices.ContainsFunc(votes, func(v RoastSeatVote) bool { return v.Verdict == "CONFIRM" && mustFixSeverity(v.Severity) }) {
		out.Confirmed, out.NotVerified, out.Severity = false, true, ""
	}
	return out
}

// judgeSelect is the round's judged candidates (roast policy rules 1 and 2,
// vision 2026-11-20): Blocking, Should-fix and unrated candidates may take a
// panel, Nit and FYI never do (unjudged); at most cap of them are judged,
// Blocking first, then Should-fix, then unrated, each in rank order.
// overflowed are the judgeable ones the cap left out: never nits.
func judgeSelect(fs []RoastFinding, cap int) (judged, unjudged, overflowed []RoastFinding) {
	rank := map[string]int{"Blocking": 0, "Should-fix": 1, "": 2}
	var candidates []RoastFinding
	for _, f := range fs {
		if _, ok := rank[f.SuggestedSeverity]; ok {
			candidates = append(candidates, f)
		} else {
			unjudged = append(unjudged, f)
		}
	}
	slices.SortStableFunc(candidates, func(a, b RoastFinding) int { return rank[a.SuggestedSeverity] - rank[b.SuggestedSeverity] })
	if len(candidates) > cap {
		overflowed = append(overflowed, candidates[cap:]...)
		candidates = candidates[:cap]
	}
	return append([]RoastFinding{}, candidates...), unjudged, overflowed
}

func mustFixSeverity(severity string) bool { return severity == "Blocking" || severity == "Should-fix" }

func roastVotesAgree(votes []RoastSeatVote) bool {
	return len(votes) == 2 && (votes[0].Verdict == "CONFIRM" || votes[0].Verdict == "REJECT") &&
		votes[0].Verdict == votes[1].Verdict && mustFixSeverity(votes[0].Severity) == mustFixSeverity(votes[1].Severity)
}

func roastPanelVerdict(id string, votes []RoastSeatVote, quorum int) RoastPanelVerdict {
	out := RoastPanelVerdict{Finding: id, Votes: votes, NotVerified: true}
	if countVerdict(votes, "CONFIRM") >= quorum {
		out.Confirmed, out.NotVerified = true, false
		// A must-fix classification needs the same quorum as confirmation.
		confirming := []RoastSeatVote{}
		severe := 0
		for _, v := range votes {
			if v.Verdict == "CONFIRM" {
				confirming = append(confirming, v)
				if mustFixSeverity(v.Severity) {
					severe++
				}
			}
		}
		if severe < quorum {
			confirming = slices.DeleteFunc(confirming, func(v RoastSeatVote) bool { return mustFixSeverity(v.Severity) })
		}
		out.Severity = confirmedSeverity(confirming)
	} else if countVerdict(votes, "REJECT") >= quorum {
		out.NotVerified = false
	}
	return out
}

// countVerdict is the number of votes with verdict v.
func countVerdict(votes []RoastSeatVote, v string) int {
	n := 0
	for _, vote := range votes {
		if vote.Verdict == v {
			n++
		}
	}
	return n
}

// confirmedSeverity is the severest severity a confirming seat gave, empty
// when no seat confirmed: seats rate on their own, and the deduper's
// suggestion never reaches the tally.
func confirmedSeverity(votes []RoastSeatVote) string {
	best := len(roastSeverities)
	for _, v := range votes {
		if i := slices.Index(roastSeverities, v.Severity); v.Verdict == "CONFIRM" && i >= 0 && i < best {
			best = i
		}
	}
	if best == len(roastSeverities) {
		return ""
	}
	return roastSeverities[best]
}

// seatVotes lists the votes of the seats that answered, in seat order. A seat
// that died or was budget-stopped has no vote.
func seatVotes(j wf.MapResult[string, RoastSeatVote]) []RoastSeatVote {
	votes := []RoastSeatVote{}
	for _, name := range []string{"ground", "reproduce", "refute"} {
		in, ok := j.Items[name]
		if ok && !in.BudgetStopped && in.Class != wf.Unavailable && in.Terminal != reflect.TypeFor[RoastSeatDead]().Name() && checkSeatVote(in.Result.answer()) == nil {
			votes = append(votes, in.Result)
		}
	}
	return votes
}

// seatVotesLost reports whether a seat's vote was lost: unavailable or stopped
// on the run budget.
func seatVotesLost(j wf.MapResult[string, RoastSeatVote]) bool {
	for _, in := range j.Items {
		if in.Class == wf.Unavailable || in.BudgetStopped {
			return true
		}
	}
	return false
}

// tallyJudges counts one judge fan-out's panel verdicts into cov. A
// budget-stopped judge instance is not verified, never rejected. A confirmed
// Blocking finding counts toward Blocking.
func tallyJudges(cov *RoastCoverage, j wf.MapResult[string, RoastPanelVerdict]) {
	// A lost seat is recorded on its verdict, and a panel with no seat left
	// is absent: neither is a coverage loss (roast policy rule 4: a lost seat
	// never holds up the round).
	for _, in := range j.Items {
		if in.Result.LostSeat {
			cov.LostSeats++
		}
		switch {
		case in.BudgetStopped || in.Class == wf.Unavailable:
			cov.NotVerifiedCount++
		case in.Result.absent():
			cov.AbsentFindings++
		case in.Result.Confirmed:
			cov.ConfirmedFindings++
			if in.Result.Severity == "Blocking" {
				cov.Blocking++
			}
		case in.Result.NotVerified:
			cov.NotVerifiedCount++
		default:
			cov.RejectedFindings++
		}
	}
}

// pooledFindings appends the findings of one scout fan-out, in key order. A
// finding's id is its position in the pool, its category is the lane and its
// family the family the lane ran on.
func pooledFindings(out []RoastRawFinding, j wf.MapResult[string, RoastScoutResult]) []RoastRawFinding {
	for _, k := range slices.Sorted(maps.Keys(j.Items)) {
		r := j.Items[k].Result
		lane := strings.TrimSuffix(k, otherKeySuffix)
		for _, f := range r.Findings {
			f.Category = lane
			out = append(out, RoastRawFinding{ID: len(out), RoastScoutFinding: f, Family: r.Family})
		}
	}
	return out
}

// otherFamilyLost is the lanes of a scout fan-out the other family could not run.
func otherFamilyLost(j wf.MapResult[string, RoastScoutResult]) int {
	n := 0
	for _, it := range j.Items {
		if it.Result.Unavailable {
			n++
		}
	}
	return n
}

// mergeGroups assembles the deduped findings from the deduper's groups, as
// the 6.8 engine does: an id out of range or already claimed by an earlier
// group is dropped, a group left with no id is dropped, and a raw finding no
// group claims is kept as a Nit ranked after every group, so a merge slip
// never drops a finding. The result is in rank order, numbered f1, f2, ...
func mergeGroups(raw []RoastRawFinding, groups []RoastDedupeGroup) []RoastFinding {
	fs, _ := mergeGroupsSynth(raw, groups, nil)
	return fs
}

// retainedDedupeGroups applies the same raw ID ownership in merge and validation.
func retainedDedupeGroups(groups []RoastDedupeGroup, nRaw int) ([]RoastDedupeGroup, []bool) {
	claimed := make([]bool, nRaw)
	var kept []RoastDedupeGroup
	for _, g := range groups {
		var ids []int
		for _, i := range g.IDs {
			if i >= 0 && i < nRaw && !claimed[i] {
				claimed[i] = true
				ids = append(ids, i)
			}
		}
		if len(ids) > 0 {
			g.IDs = ids
			kept = append(kept, g)
		}
	}
	return kept, claimed
}

// mergeGroupsSynth is mergeGroups and the ledger ids of the findings it
// synthesized (at Nit) for raw findings the deduper left out: no panel
// evidence that they are Nits (the drift rule never downgrades on them).
func mergeGroupsSynth(raw []RoastRawFinding, groups []RoastDedupeGroup, dropped []RoastDedupeDrop) ([]RoastFinding, []string) {
	kept, claimed := retainedDedupeGroups(groups, len(raw))
	for _, drop := range dropped {
		claimed[*drop.ID] = true
	}
	maxRank := 0
	for _, g := range kept {
		maxRank = max(maxRank, g.Rank)
	}
	var synth []string
	for i := range raw {
		if !claimed[i] {
			maxRank++
			kept = append(kept, RoastDedupeGroup{IDs: []int{i}, SuggestedSeverity: "Nit", Rank: maxRank})
			synth = append(synth, RoastID(raw[i].Location, raw[i].Claim))
		}
	}
	slices.SortStableFunc(kept, func(a, b RoastDedupeGroup) int { return cmp.Compare(a.Rank, b.Rank) })
	out := make([]RoastFinding, len(kept))
	for n, g := range kept {
		out[n] = mergeGroup(raw, g)
		out[n].ID = "f" + strconv.Itoa(n+1)
	}
	return out, synth
}

// mergeGroup is one merged finding from its members (6.8 mergeGroup). The
// ids are valid indexes into raw.
func mergeGroup(raw []RoastRawFinding, g RoastDedupeGroup) RoastFinding {
	ms := make([]RoastRawFinding, len(g.IDs))
	for i, id := range g.IDs {
		ms[i] = raw[id]
	}
	uniq := func(get func(RoastRawFinding) string) []string {
		var out []string
		for _, m := range ms {
			if v := get(m); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	f := RoastFinding{
		FailedFixIDs: uniq(func(m RoastRawFinding) string {
			if m.FailedFix == nil {
				return ""
			}
			return cmp.Or(m.FailedFix.ID, RoastID(m.Location, m.Claim))
		}),
		Claim:             cmp.Or(g.MergedClaim, ms[0].Claim),
		Location:          strings.Join(uniq(func(m RoastRawFinding) string { return m.Location }), "; "),
		Paths:             unionPaths(ms),
		Lines:             unionLines(ms),
		Category:          ms[0].Category,
		Lanes:             uniq(func(m RoastRawFinding) string { return m.Category }),
		Families:          uniq(func(m RoastRawFinding) string { return m.Family }),
		Evidence:          ms[0].Evidence,
		Spike:             strings.Join(uniq(func(m RoastRawFinding) string { return m.Spike }), "\n"),
		SuggestedSeverity: string(g.SuggestedSeverity),
	}
	if g.LedgerID != nil {
		f.LedgerID = *g.LedgerID
	}
	if kinds := uniq(func(m RoastRawFinding) string { return string(m.Kind) }); len(kinds) > 0 {
		f.Kind = kinds[0]
	}
	if len(ms) > 1 {
		parts := make([]string, len(ms))
		for i, m := range ms {
			parts[i] = "[" + m.Location + "] " + m.Evidence
		}
		f.Evidence = strings.Join(parts, "\n---\n")
	}
	for _, m := range ms {
		f.External = f.External || m.External
		f.PreviouslyRejected = f.PreviouslyRejected || m.PreviouslyRejected
	}
	return f
}

// roastPacketRoute is the engine's mechanical placement of one judged finding.
func roastPacketRoute(v RoastPanelVerdict) string {
	switch {
	case v.Confirmed:
		return "confirmed"
	case v.NotVerified:
		return "unverified"
	}
	return "rejected"
}

// roastSeatAgreement is the engine-rendered seat-agreement header line: one
// confirm/answered ratio per settled finding, empty when none settled.
func roastSeatAgreement(items []RoastFinding, j wf.MapResult[string, RoastPanelVerdict]) string {
	var parts []string
	for i, f := range items {
		v := j.Items[findingKey(i)].Result
		if len(v.Votes) < 2 || v.NotVerified {
			continue
		}
		n := 0
		for _, vote := range v.Votes {
			if vote.Verdict == "CONFIRM" {
				n++
			}
		}
		parts = append(parts, fmt.Sprintf("%s %d/%d", f.ID, n, len(v.Votes)))
	}
	if len(parts) == 0 {
		return ""
	}
	return "seat agreement: " + strings.Join(parts, ", ")
}

// ---------------------------------------------------------------- definition

// Roast is the super-roast sub-definition (lane A S2, S4): scouts, critics and
// a judge fan-out with conditional refute tiebreaks, dedupe and reporter retried once, a
// fallback report, the converged qualifier and the report the engine renders from
// the reporter's typed result and writes. Its terminals carry the verdict; the report and findings
// artifacts leave through RoastResult.
//
// Every prompt is read from the round's assembled args JSON through a prompt
// reference, and every agent carries the model hint of the 6.8
// assemble-args config.models (triage sonnet, scout opus, dedupe fable, judge
// sonnet, reporter fable; the two mechanical agents haiku).
func Roast() wf.Child[RoastInput, RoastResult] {
	d := wf.New("super-roast")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	registerAgentStringEnum[RoastSeverity](d, "roast-severity", roastSeverities...).
		Describe("Blocking", "If unaddressed, the change or design is likely to be wrong, lose data, or fail its core purpose; must fix before proceeding.").
		Describe("Should-fix", "Significant risk or rework; address before or soon after merge.").
		Describe("Nit", "Real but low-impact.").
		Describe("FYI", "Context or observation, no action required.")
	registerAgentStringEnum[RoastHeadlineVerdict](d, "roast-headline-verdict", roastReportVerdicts...).
		Describe("Blocking", "Highest confirmed severity is Blocking.").
		Describe("Should-fix", "Highest confirmed severity is Should-fix.").
		Describe("Nit", "Highest confirmed severity is Nit.").
		Describe("FYI", "Highest confirmed severity is FYI.").
		Describe("clean", "No findings were confirmed.")
	verdicts := roastOutcomes(d)
	routes := wf.NewEnum(d, "roast-route", RouteDesign, RoutePRRun, RoutePRStandalone)
	lowCoverage := d.Counter("lowCoverage")             // any stage loss => [low coverage]
	reporterFallbacks := d.Counter("reporterFallbacks") // reporter dead twice => degraded
	triageLost := d.Counter("triageLost")               // triage dead: its output is never read
	assembled := d.Counter("assembled")                 // the PR assembler relayed a usable assembly
	assemblyFailedRelay := d.Counter("assemblyFailed")  // the PR assembler relayed a failed assembly
	assemblerDead := d.Counter("assemblerDead")         // the PR assembler relayed nothing: refused, dead or abandoned
	assemblerLost := d.Counter("assemblerLost")         // the PR assembly failed: readiness unavailable
	argsBadInput := d.Counter("argsBadInput")           // assemble-args exit 2: degraded on its inputs

	// States are declared in graph order (the first is the start state), then
	// wired.
	pre := wf.NewCompute[RoastPreFlight](d, func(c wf.Ctx) (RoastPlan, error) {
		in := wf.InputOf[RoastInput](c)
		switch in.Source {
		case SourceDesignRoast, SourceAmendRoast, SourceCodeRoast:
		default:
			return RoastPlan{}, fmt.Errorf("roast input has no roast ledger source (%q): the caller must name design-roast, amend-roast or code-roast", in.Source)
		}
		head, err := wf.Observed(c, git.RevParse("{integrationWorktree}", in.Head))
		if err != nil {
			return RoastPlan{}, err
		}
		// The merge-base read is the declared one: it names the base param and the
		// input's head, not the SHA the first read resolved it to. The base is the
		// run's base branch: a repo needs no origin for its range.
		base, err := wf.Observed(c, git.MergeBase("{integrationWorktree}", "{base}", in.Head))
		if err != nil {
			return RoastPlan{}, err
		}
		plan := RoastPlan{Mode: in.Mode, Base: base, Head: head, CapturedBase: base, CapturedHead: head, Cap: in.Cap,
			RosterKey: "coreLanes", InputsText: head + " vs " + base, Dir: ".",
			Route: roastRouteOf(in.Mode, in.Readiness)}
		if roastCycleEnabled(in) {
			plan.Cycle, plan.ScopedAmend = in.Cycle, in.Source == SourceAmendRoast
		}
		if in.Mode == ModeDesign {
			root, err := wf.ResolvePath(c, wf.PathTemplate("{integrationWorktree}"))
			if err != nil {
				return RoastPlan{}, err
			}
			target := in.Target.Path
			if !filepath.IsAbs(target) {
				target = filepath.Join(root, target)
			}
			relative, err := filepath.Rel(root, target)
			if err != nil {
				return RoastPlan{}, err
			}
			plan.RosterKey, plan.InputsText = "coreLenses", filepath.ToSlash(relative)
		}
		return plan, nil
	})
	pre.Observes(git.RevParse("{integrationWorktree}", "{head}"), git.MergeBase("{integrationWorktree}", "{base}", "{head}"))
	// One argv serves both modes and every round: assemble-args ignores the
	// PR source flags in design mode and --spec in PR mode, and an empty
	// --prior-report is the same as none (round 1).
	// Readiness and any frozen cycle evidence are JSON text on stdin.
	assemble := InvokeStdin[RoastAssembleArgs](d, AssembleArgs, "{readinessJson}", append([]string{
		"--mode", "{mode}", "--inputs", "{inputsText}", "--iteration", "{round}", "--out", inRecords(roastArgsPath),
		"--spec", "{target.path}", "--repo", ".", "--base", "{capturedBase}", "--head", "{capturedHead}",
		"--prior-report", "{prior.path}", "--review-readiness", "@/dev/stdin",
		"--harness", "{harness}", "--resolved-models", "{resolvedModels}"}, slices.Concat(reviewExcludeFlags(), reviewImportFlags())...)...)
	// S1, PR: the round's own assembly of the captured base..head (6.8
	// super-auto table row 4); the readiness is derived from its result.
	assembler := wf.NewAgent[RoastAssembler, RoastAssembled](d)
	selection := fsx.ReadJSON[RoastSelection](inRecords(roastAssembleDir)+"/review-inputs.json", "")
	treeHead, treeStatus := git.Head("{integrationWorktree}"), git.Status("{integrationWorktree}")
	// Standalone PR: the files the captured range touches. A failed read is
	// data for readinessOf, never an error of the compute.
	// The captured pair is the merge base and the head, both full commit
	// names; the names arrive as git has them (-z), never split on spaces
	// (sw-tagk).
	rangeDiff := git.DiffNames("{integrationWorktree}", "{capturedBase}", "{capturedHead}", reviewPathspec()...)
	standaloneRange := wf.NewCompute[RoastStandaloneRange](d, func(c wf.Ctx) (roastTouched, error) {
		names, err := wf.Observed(c, rangeDiff)
		if err != nil {
			return roastTouched{Read: true, Err: err.Error()}, nil
		}
		paths := []string{}
		for _, name := range names {
			paths = append(paths, name.String())
		}
		return roastTouched{Read: true, Paths: paths}, nil
	})
	standaloneRange.Observes(rangeDiff)
	// The standalone route's readiness is its own state so that it observes
	// nothing: RoastReadinessFacts reads the assembler's selection file under
	// the plan workspace, which a standalone round (empty {epic}) does not have.
	standaloneReady := wf.NewCompute[RoastStandaloneReadiness](d, func(c wf.Ctx) (RoastReadinessOut, error) {
		plan := wf.ComputedOf(c, pre)
		t := wf.ComputedOf(c, standaloneRange)
		ev := roastEvidence{Mode: plan.Mode, Base: plan.Base, Head: plan.Head, Standalone: true, Touched: t.Paths, TouchedErr: t.Err}
		if !t.Read { // the declared route was taken: the read was unavailable
			ev.TouchedErr = "range read unavailable"
		}
		return roastAssembleContext(plan, readinessOf(ev))
	})
	readiness := wf.NewCompute[RoastReadinessFacts](d, func(c wf.Ctx) (RoastReadinessOut, error) {
		plan := wf.ComputedOf(c, pre)
		ev := roastEvidence{Mode: plan.Mode, Base: plan.Base, Head: plan.Head, Target: wf.InputOf[RoastInput](c).Target.Path}
		if plan.Mode == ModeDesign {
			ev.Target = plan.InputsText // git status paths and display names are worktree-relative
			sha, headErr := wf.Observed(c, treeHead)
			st, statusErr := wf.Observed(c, treeStatus)
			ev.TreeSHA, ev.DirtyPaths, ev.GitErr = sha, st.Paths, errors.Join(headErr, statusErr)
		} else {
			// A failed relay keeps its exit and cause for the basis; only a
			// usable assembly has a selection to read.
			ev.AssemblerDead = c.Count(assemblerDead) > 0
			ev.AssemblerRan = c.Count(assembled) > 0 || c.Count(assemblyFailedRelay) > 0
			if ev.AssemblerRan {
				ev.Assembled = wf.OutputOf(c, assembler)
			}
			if c.Count(assembled) > 0 {
				ev.Selection, ev.SelectionErr = wf.Observed(c, selection)
			}
		}
		return roastAssembleContext(plan, readinessOf(ev))
	})
	readiness.Observes(selection, treeHead, treeStatus)
	hand := wf.NewAgent[RoastHandAssemble, RoastHandArgs](d)
	profile, priorReport, punchListed := fsx.ReadJSON[string](inRecords(roastArgsPath), "/profile"),
		fsx.ReadJSON[string](inRecords(roastArgsPath), "/priorReport"), fsx.ReadJSON[string](inRecords(roastArgsPath), "/punchListed")
	promptSet := fsx.ReadJSON[roastPromptSet](inRecords(roastArgsPath), "/prompts")
	coreRoster := fsx.ReadJSON[[]RoastLane](inRecords(roastArgsPath), "/config/{rosterKey}")
	scopeLedger := ledgerObservation()
	taskCoverage := taskCoverageRead("{epic}")
	facts := wf.NewCompute[RoastRunFacts](d, func(c wf.Ctx) (RoastFacts, error) {
		in, plan := wf.InputOf[RoastInput](c), wf.ComputedOf(c, pre)
		f := RoastFacts{Iteration: strconv.Itoa(in.Iteration), Inputs: plan.InputsText, ReviewSections: reviewSections(deltaOf(in)),
			Unlanded: strings.Join(in.Disposition.Unlanded, "\n")}
		if in.Mode == ModePR && in.EpicID != "" {
			notes, err := wf.Observed(c, taskCoverage)
			if err != nil {
				return RoastFacts{}, err
			}
			f.TaskCoverage = taskCoveragePrompt(notes)
		}
		var err error
		if plan.ScopedAmend {
			f.AmendScope = amendScope(plan)
			f.ReviewSections = f.AmendScope
			regression := RoastLane{Name: "regression", ReviewFixes: &RoastScoutReview{Items: []RoastScoutFix{}}}
			if len(plan.Cycle.Reviewed) > 0 {
				l, err := observedLedger(c, scopeLedger)
				if err != nil {
					return RoastFacts{}, err
				}
				for _, id := range plan.Cycle.Reviewed {
					if e, ok := l.Entry(id); ok {
						regression.ReviewFixes.Items = append(regression.ReviewFixes.Items, RoastScoutFix{ID: e.ID, Claim: e.Text})
					}
				}
			}
			f.CoreScouts = []RoastLane{regression, {Name: "failure-mode"}}
		} else if f.CoreScouts, err = wf.Observed(c, coreRoster); err != nil {
			return RoastFacts{}, err
		}
		f.CoreScouts = withOtherFamily(f.CoreScouts, in.Options.Scouts)
		if f.Profile, err = wf.Observed(c, profile); err != nil {
			return RoastFacts{}, err
		}
		if p := strings.TrimSpace(wf.InputOf[RoastInput](c).Profile); p != "" {
			f.Profile = p // supplied: the reporter judges against the caller's profile
		}
		if f.PriorReport, err = wf.Observed(c, priorReport); err != nil {
			return RoastFacts{}, err
		}
		if f.PunchListed, err = wf.Observed(c, punchListed); err != nil {
			return RoastFacts{}, err
		}
		set, err := wf.Observed(c, promptSet)
		if err != nil {
			return RoastFacts{}, err
		}
		for name := range set.Scouts {
			f.Scouts = append(f.Scouts, name)
		}
		slices.Sort(f.Scouts)
		f.DomainTemplate = set.DomainTemplate != nil
		return f, nil
	})
	facts.Observes(profile, priorReport, punchListed, promptSet, taskCoverage, coreRoster, scopeLedger)
	triage := wf.NewAgent[RoastTriage, RoastTriageResult](d)
	core := wf.NewMap[RoastCoreScouts, RoastLane, string, RoastScoutResult](d,
		wf.FromCompute(facts, func(f RoastFacts) []RoastLane { return f.CoreScouts }),
		laneKey, scoutChild("super-roast-core-scout"))
	extraLanes := wf.NewCompute[RoastExtraLanes](d, func(c wf.Ctx) ([]RoastLane, error) {
		if wf.ComputedOf(c, pre).ScopedAmend || c.Count(triageLost) > 0 {
			return []RoastLane{}, nil // the triage-dead route: core lanes only
		}
		return withOtherFamily(wf.OutputOf(c, triage).activated(), wf.InputOf[RoastInput](c).Options.Scouts), nil
	})
	extra := wf.NewMap[RoastExtraScouts, RoastLane, string, RoastScoutResult](d,
		wf.FromCompute(extraLanes, func(l []RoastLane) []RoastLane { return l }),
		laneKey, scoutChild("super-roast-extra-scout"))
	raw := wf.NewCompute[RoastRawFindings](d, func(c wf.Ctx) ([]RoastRawFinding, error) {
		pooled := pooledFindings([]RoastRawFinding{}, wf.Joined(c, core))
		return pooledFindings(pooled, wf.Joined(c, extra)), nil
	})
	dedupeLedger := ledgerObservation()
	candidates := wf.NewCompute[RoastDedupeCandidates](d, func(c wf.Ctx) ([]RoastLedgerCandidate, error) {
		l, err := observedLedger(c, dedupeLedger)
		if err != nil {
			return nil, err
		}
		return roastDedupeCandidates(wf.ComputedOf(c, raw), l), nil
	})
	candidates.Observes(dedupeLedger)
	dedupe := wf.NewAgent[RoastDedupe, RoastDedupeGroups](d)
	dedupeFallback := wf.NewCompute[RoastDedupeFallback](d, func(c wf.Ctx) (RoastDeduped, error) {
		// No stage suggested a severity, so it stays empty. The "dedupe-failed"
		// round already sets lowCoverage, so it never converges.
		pool := wf.ComputedOf(c, raw)
		fs := make([]RoastFinding, len(pool))
		for i := range pool {
			fs[i] = mergeGroup(pool, RoastDedupeGroup{IDs: []int{i}})
			fs[i].ID = "f" + strconv.Itoa(i+1)
		}
		return RoastDeduped{Findings: fs}, nil
	})
	// The judge filter's two reads: the findings ledger (a missing file is the
	// empty ledger) and, for a delta roast, the spec the groups' Locations
	// resolve against.
	filterLedger := ledgerObservation()
	filterSpec := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "spec", "{target.path}").In("{integrationWorktree}"))
	judgeCapP := d.Param("judge-cap") // JudgeCapParam
	judgeItems := wf.NewCompute[RoastJudgeItems](d, func(c wf.Ctx) (RoastDeduped, error) {
		out := wf.ComputedOf(c, dedupeFallback)
		out.Synthesized = nil
		for _, f := range out.Findings { // the fallback: no deduper suggestion
			out.Synthesized = append(out.Synthesized, f.freshLedgerID())
		}
		if g := wf.OutputOf(c, dedupe); len(g.Groups) > 0 || len(g.Dropped) > 0 {
			pool := wf.ComputedOf(c, raw)
			fs, synth := mergeGroupsSynth(pool, g.Groups, g.Dropped)
			out = RoastDeduped{Findings: fs, Synthesized: synth, BelowBar: len(g.Dropped), DroppedIDs: droppedRoastIDs(pool, g.Dropped)}
		}
		in := wf.InputOf[RoastInput](c)
		lr, err := wf.Observed(c, filterLedger)
		if err != nil {
			return RoastDeduped{}, err
		}
		ledger, err := Parse(lr.Stdout)
		if err != nil {
			return RoastDeduped{}, err
		}
		var spec string
		if in.Mode == ModeDesign && len(in.Delta) > 0 {
			sr, err := wf.Observed(c, filterSpec)
			if err != nil {
				return RoastDeduped{}, err
			}
			spec = sr.Stdout
		}
		out.Findings, out.Known = judgeFilter(out.Findings, ledger, spec, deltaOf(in))
		judged, unjudged, overflowed := judgeSelect(out.Findings, judgeCapValue(c.Param(judgeCapP)))
		out.Findings, out.Unjudged, out.Overflowed = judged, append(out.Unjudged, unjudged...), overflowed
		out.Files, err = findingFiles(out.Findings)
		for index := range out.Findings {
			out.Findings[index].RequireObligation = in.Options.RequireObligation
		}

		return out, err
	})
	judgeItems.Observes(filterLedger, filterSpec)
	writer := shell.Command[RoastWriteFindings](d,
		shell.Run("bash", "-c", roastWriteFindingsScript, "roast-write-findings", inRecords(roastFindingsDir)).WithStdin("{findingFiles}")).
		Key("roast-write-findings", "{slug}", "{mode}", "{round}").Idempotent()
	judges := wf.NewMap[RoastJudges, fsx.File, string, RoastPanelVerdict](d,
		wf.FromObservation(fsx.Glob(inRecords(roastFindingsDir), "f*.json")).
			Project("judge-name", func(f fsx.File) fsx.File { return fsx.File{Name: f.Name} }),
		func(f fsx.File) string { return strings.TrimSuffix(f.Name, ".json") }, judgePanelChild())
	identityPairs := wf.NewCompute[RoastIdentityPairs](d, func(c wf.Ctx) ([]RoastIdentityPair, error) {
		items, panels := wf.ComputedOf(c, judgeItems).Findings, wf.Joined(c, judges)
		shortlist := wf.ComputedOf(c, candidates)
		pairs := []RoastIdentityPair{}
		for i, f := range items {
			key := findingKey(i)
			if f.LedgerID == "" || !identityEligible(panels.Items[key]) {
				continue
			}
			if j := slices.IndexFunc(shortlist, func(p RoastLedgerCandidate) bool { return p.ID == f.LedgerID }); j >= 0 {
				pairs = append(pairs, RoastIdentityPair{Key: key, Current: f.blind(), Prior: shortlist[j]})
			}
		}
		return pairs, nil
	})
	identityJudges := wf.NewMap[RoastIdentityJudges, RoastIdentityPair, string, RoastIdentityVote](d,
		wf.FromCompute(identityPairs, func(p []RoastIdentityPair) []RoastIdentityPair { return p }),
		func(p RoastIdentityPair) string { return p.Key }, identityChild())
	provenanceItems := wf.NewCompute[RoastProvenanceItems](d, func(c wf.Ctx) (RoastProvenanceRequest, error) {
		plan := wf.ComputedOf(c, pre)
		req := RoastProvenanceRequest{Head: plan.Head, Cycle: plan.Cycle, Items: []RoastProvenanceItem{}}
		if plan.Cycle != nil {
			req.Items = roundProvenanceItems(wf.ComputedOf(c, judgeItems).Findings, wf.Joined(c, judges))
		}
		return req, nil
	})
	provenanceJudge := wf.NewAgent[RoastProvenanceJudge, RoastProvenanceResult](d)
	readinessArg := fsx.ReadJSON[RoastReadiness](inRecords(roastArgsPath), "/reviewReadiness")
	exitLedger := ledgerObservation()
	coverage := wf.NewCompute[RoastRouteCoverage](d, func(c wf.Ctx) (RoastCoverage, error) {
		cov := RoastCoverage{LowCoverage: c.Count(lowCoverage) > 0,
			OtherFamilyLost: otherFamilyLost(wf.Joined(c, core)) + otherFamilyLost(wf.Joined(c, extra))}
		// Absent evidence is unknown, never ready: only affirmative readiness
		// in the round's args counts.
		switch r, err := wf.Observed(c, readinessArg); {
		case errors.Is(err, wf.ErrUnavailable):
			return RoastCoverage{}, err
		case err == nil:
			if cov.ReadinessComplete = r.ready(); !cov.ReadinessComplete {
				cov.ReadinessGap = fmt.Sprintf("coverage %s, provenance %s; basis: %s", orNotSupplied(r.Coverage), orNotSupplied(r.Provenance), orNotSupplied(r.Basis))
			}
		default:
			cov.ReadinessGap = "no review readiness in the round's args: " + err.Error()
		}
		tallyJudges(&cov, wf.Joined(c, judges))
		cov.UnjudgedFindings = len(wf.ComputedOf(c, judgeItems).Unjudged)
		// A severe candidate the cap left unjudged keeps the round from
		// converging (57049267 review round 1).
		cov.OverflowedFindings = len(wf.ComputedOf(c, judgeItems).Overflowed)
		cov.PanelCapped = cov.PanelCapped || cov.OverflowedFindings > 0
		in := wf.InputOf[RoastInput](c)
		items, panels := wf.ComputedOf(c, judgeItems), wf.Joined(c, judges)
		cov.Known, cov.BelowBar = items.Known, items.BelowBar
		disposition := in.Disposition
		if len(disposition.DeferredIDs) != 0 {
			// Use the same identity allocation as the ledger writer. An
			// unverified read cannot authorize hiding a confirmation.
			if l, err := observedLedger(c, exitLedger); err == nil {
				items = allocateRoastLedgerIDs(l, items, panels, wf.Joined(c, identityJudges))
			} else {
				disposition.DeferredIDs = nil
			}
		}
		round := judgedConfirmed(items.Findings, panels)
		if in.Options.RequireObligation {
			round = admittedReportFindings(round)
			cov.Blocking = 0
			for _, f := range round {
				if f.Severity == SeverityBlocking {
					cov.Blocking++
				}
			}
		}
		cov.RoundConfirmed = len(keptReportFindings(round))
		cov.OpenConfirmed = len(openConfirmed(round, disposition))
		cov.LowCoverage = cov.LowCoverage || cov.NotVerifiedCount > 0 // a lost judge or seat is a lost stage
		if plan := wf.ComputedOf(c, pre); plan.Cycle != nil {
			req := wf.ComputedOf(c, provenanceItems)
			if len(req.Items) > 0 {
				res := wf.OutputOf(c, provenanceJudge)
				cov.Provenance, cov.ReviewGaps = checkedProvenance(req.Items, res.Rows)
			}
			if gap := plan.Cycle.Gap; gap != "" {
				cov.ReviewGaps = append(cov.ReviewGaps, gap)
			}
			if plan.ScopedAmend {
				// Unjudged IDs and the scout's reviewed IDs are compared as the
				// entries they name; an unreadable ledger verifies nothing.
				l, err := observedLedger(c, exitLedger)
				if err != nil || len(scopedReviewed(wf.Joined(c, core), unjudgedRoastIDs(items, panels), l)) < len(plan.Cycle.Reviewed) {
					cov.ReviewGaps = append(cov.ReviewGaps, "scoped review did not verify every requested fix")
				}
				if wf.ComputedOf(c, facts).PriorReport == "" && plan.Cycle.Gap == "" {
					cov.ReviewGaps = append(cov.ReviewGaps, "previous amendment report unavailable")
				}
			}
			cov.LowCoverage = cov.LowCoverage || len(cov.ReviewGaps) > 0
		}
		cov.Converged = roastConverged(in, c.Count(reporterFallbacks) > 0, cov)
		if cov.LowCoverage {
			cov.Qualifiers = append(cov.Qualifiers, "low coverage")
		}
		if cov.OtherFamilyLost > 0 {
			cov.Qualifiers = append(cov.Qualifiers, otherFamilyLostQualifier)
		}
		if !cov.ReadinessComplete {
			cov.Qualifiers = append(cov.Qualifiers, "review readiness incomplete")
		}
		if in.Options.RequireObligation && cov.OpenConfirmed == 0 {
			cov.Qualifiers = append(cov.Qualifiers, noAdmittedWorkQualifier)
		}
		if in.Options.RequireObligation && cov.PanelCapped {
			cov.Qualifiers = append(cov.Qualifiers, "panel capped")
		}
		if cov.Converged {
			cov.Qualifiers = append(cov.Qualifiers, "converged")
		}
		return cov, nil
	})
	coverage.Observes(readinessArg, exitLedger)
	reporterIn := wf.NewCompute[RoastReporterInputs](d, func(c wf.Ctx) (RoastReporterIn, error) {
		cov, deduped, j := wf.ComputedOf(c, coverage), wf.ComputedOf(c, judgeItems), wf.Joined(c, judges)
		items := deduped.Findings
		covJSON, err := json.Marshal(cov)
		if err != nil {
			return RoastReporterIn{}, err
		}
		type packet struct {
			Finding      RoastFinding        `json:"finding"`
			Votes        []RoastSeatVote     `json:"votes"`
			Tier         string              `json:"tier"`
			Valid        int                 `json:"valid"`
			Severity     string              `json:"severity,omitempty"`
			DefaultRoute string              `json:"defaultRoute"`
			Provenance   *RoastProvenanceRow `json:"provenance,omitempty"`
		}
		attestations := map[string]*RoastProvenanceRow{}
		for _, row := range cov.Provenance {
			attestations[row.Group] = &row
		}
		packets := []packet{}
		for i, f := range items {
			in := j.Items[findingKey(i)]
			v := in.Result
			if in.BudgetStopped || in.Class == wf.Unavailable || v.Finding == "" {
				v.NotVerified = true
			}
			if v.Votes == nil {
				v.Votes = []RoastSeatVote{}
			}
			f.LedgerID = ""
			packets = append(packets, packet{f, v.Votes, "panel", len(v.Votes), v.Severity, roastPacketRoute(v), attestations[f.ID]})
		}
		for _, f := range deduped.Unjudged {
			f.LedgerID = ""
			packets = append(packets, packet{f, []RoastSeatVote{}, "unjudged", 0, "", "unjudged", nil})
		}
		for _, f := range deduped.Overflowed {
			f.LedgerID = ""
			packets = append(packets, packet{f, []RoastSeatVote{}, "overflow", 0, f.SuggestedSeverity, "overflow", nil})
		}
		pj, err := json.Marshal(packets)
		if err != nil {
			return RoastReporterIn{}, err
		}
		line := fmt.Sprintf("coverage: %d confirmed, %d rejected, %d not verified", cov.ConfirmedFindings, cov.RejectedFindings, cov.NotVerifiedCount)
		if cov.Known > 0 {
			line += fmt.Sprintf(", %d known", cov.Known)
		}
		if cov.BelowBar > 0 {
			line += fmt.Sprintf(", %d below late-round bar", cov.BelowBar)
		}
		if len(cov.Qualifiers) > 0 {
			line += " [" + strings.Join(cov.Qualifiers, "] [") + "]"
		}
		return RoastReporterIn{PacketsJSON: string(pj), CoverageJSON: string(covJSON), CoverageLine: line,
			SeatAgreement: roastSeatAgreement(items, j), Independence: "{{INDEPENDENCE}}"}, nil
	})
	reporter := wf.NewAgent[RoastReporter, RoastReportResult](d)
	fallback := wf.NewCompute[RoastFallbackReport](d, func(c wf.Ctx) (RoastReportResult, error) {
		cov := wf.ComputedOf(c, coverage)
		verdict := RoastHeadlineVerdict("clean")
		switch {
		case cov.Blocking > 0:
			verdict = "Blocking"
		case cov.ConfirmedFindings > 0:
			verdict = "Should-fix"
		}
		return RoastReportResult{Verdict: verdict, Qualifiers: []string{}, Confirmed: []ReportFinding{}, Rejected: []string{}, Nits: []string{},
			Escalations:   []string{fmt.Sprintf("the reporter failed twice: %d confirmed findings are in the round's findings file, not in this report", cov.ConfirmedFindings)},
			SeatAgreement: "unavailable"}, nil
	})
	var report wf.Artifact[RoastReport]
	enforce := wf.NewCompute[RoastEnforce](d, func(c wf.Ctx) (RoastEnforced, error) {
		degraded := c.Count(reporterFallbacks) > 0
		in := wf.InputOf[RoastInput](c)
		plan := wf.ComputedOf(c, pre)
		cov := wf.ComputedOf(c, coverage)
		path := wf.RefOf(c, report).Path
		// The reporter's judgment is its verdict, findings and lists; the
		// qualifiers and header lines are the engine's own facts.
		rep := wf.OutputOf(c, reporter)
		if degraded {
			rep = wf.ComputedOf(c, fallback)
		}
		rep.Qualifiers = cov.Qualifiers
		rep.BelowBar = cov.BelowBar
		rep.ObligationMode = in.Options.RequireObligation
		ji, panels := wf.ComputedOf(c, judgeItems), wf.Joined(c, judges)
		if cov.BelowBar > 0 {
			rep = retainSettledReportFindings(rep, ji.Findings, panels)
		}
		// The paths a confirmed row is about come from its panel's finding,
		// never from the reporter (sw-tagk).
		attachReportPaths(rep.Confirmed, judgedConfirmed(ji.Findings, panels))
		if in.Options.RequireObligation {
			// Only the panel can attach the evidence. Resolve the reporter's
			// row against a unique finding before publishing it.
			if l, err := observedLedger(c, exitLedger); err == nil {
				ji = allocateRoastLedgerIDs(l, ji, panels, wf.Joined(c, identityJudges))
			}
			attachReportObligations(rep.Confirmed, judgedConfirmed(ji.Findings, panels))
		}
		if degraded {
			// The coverage qualifiers predate the fallback: a degraded round
			// never converges, and its result is marked so no consumer reads
			// its empty findings as clean.
			rep.Qualifiers = append(slices.DeleteFunc(slices.Clone(cov.Qualifiers), func(q string) bool { return q == "converged" }), RoastDegradedQualifier)
		}
		hdr := wf.ComputedOf(c, reporterIn)
		if hdr.SeatAgreement != "" {
			rep.SeatAgreement = hdr.SeatAgreement
		}
		rf := wf.ComputedOf(c, facts)
		// The source follows the param, never the reporter's output.
		rep.ProfileSource = ProfileInferred
		if p := strings.TrimSpace(in.Profile); p != "" {
			rep.Profile, rep.ProfileSource = p, ProfileSupplied
		} else if strings.TrimSpace(rep.Profile) == "" {
			// The reporter left it empty: show the observed profile, as before.
			rep.Profile = rf.Profile
		}
		md, view := roastReportDoc(rep, RoastReportHeader{Mode: string(plan.Mode), Iteration: rf.Iteration, Inputs: rf.Inputs,
			Profile: rep.Profile, ProfileSource: rep.ProfileSource, Coverage: hdr.CoverageLine, Readiness: cov.ReadinessGap})
		if s, ok := roundProvenanceSection(cov, wf.ComputedOf(c, provenanceItems).Items); ok {
			var b strings.Builder
			s.write(&b)
			md += b.String()
			view.Sections = append(view.Sections, viewSections([]viewList{s})...)
		}
		// The typed result the loop reads carries what the markdown shows: the
		// kept findings only.
		rep.Confirmed = keptReportFindings(rep.Confirmed)
		// The result's lists are required, so an empty one is [] and never null.
		for _, l := range []*[]string{&rep.Qualifiers, &rep.Rejected, &rep.Nits, &rep.Escalations} {
			if *l == nil {
				*l = []string{}
			}
		}
		if rep.Confirmed == nil {
			rep.Confirmed = []ReportFinding{}
		}
		js, err := json.Marshal(rep)
		if err != nil {
			return RoastEnforced{}, err
		}
		confirmed := rep.Confirmed
		if degraded {
			confirmed = keptReportFindings(judgedConfirmed(wf.ComputedOf(c, judgeItems).Findings, wf.Joined(c, judges)))
		}
		return RoastEnforced{Verdict: roastVerdict(in, degraded, cov), Path: wf.PathTemplate(path), ReportMarkdown: md,
			ReportPayload: string(js) + "\n" + viewJSON(view) + "\n" + md, Confirmed: confirmed}, nil
	})
	enforce.Observes(exitLedger)
	writeReport := shell.Command[RoastWriteReport](d,
		shell.Run("bash", "-c", roastWriteReportScript, "roast-write-report", inRecords(RoastReportPath), inRecords(RoastReportJSONPath), inRecords(RoastReportViewPath),
			formatMarkerAsset, inRecords("")).WithStdin("{reportPayload}")).
		Key("roast-write-report", "{slug}", "{mode}", "{round}").Idempotent()
	// The round exit: the one place a roast round's confirmed findings merge
	// into the ledger. The caller only names the Source.
	ledgerMerge := wf.NewCompute[RoastLedgerMerge](d, func(c wf.Ctx) (Ledger, error) {
		in := wf.InputOf[RoastInput](c)
		lr, err := wf.Observed(c, exitLedger)
		if err != nil {
			return Ledger{}, err
		}
		l, err := Parse(lr.Stdout)
		if err != nil {
			return Ledger{}, err
		}
		joined := wf.Joined(c, judges)
		ji := allocateRoastLedgerIDs(l, wf.ComputedOf(c, judgeItems), joined, wf.Joined(c, identityJudges))
		judged := judgedConfirmed(ji.Findings, joined)
		unjudged := unjudgedRoastIDs(ji, joined)
		for i, f := range ji.Findings {
			if panel, ok := settledRoastPanel(joined, i); ok && panel.Confirmed {
				// A panel can confirm a failed fix even when the group's
				// canonical ID differs from the fix the scout checked.
				for _, id := range f.FailedFixIDs {
					if id != f.resolvedLedgerID() {
						unjudged = append(unjudged, id)
					}
				}
			}
		}
		// Outside obligation mode the legacy cap policy holds overflow open.
		for _, f := range ji.Overflowed {
			if !in.Options.RequireObligation {
				judged = append(judged, ReportFinding{Location: f.Location, Paths: f.Paths, Lines: f.Lines, Claim: f.Claim, Severity: RoastSeverity(f.SuggestedSeverity), ledgerID: f.resolvedLedgerID()})
			}
		}
		l.requireObligation = in.Options.RequireObligation
		merged := roastLedgerMerge(l, in.Source, in.Iteration, judged, wf.ComputedOf(c, enforce).Confirmed, unjudged...)
		if plan := wf.ComputedOf(c, pre); plan.Cycle != nil {
			merged = merged.WithRoastRound(plan.Cycle, plan.Head,
				canonicalRoundProvenance(ji.Findings, wf.ComputedOf(c, provenanceItems).Items, wf.ComputedOf(c, coverage).Provenance),
				plan.ScopedAmend, scopedReviewed(wf.Joined(c, core), unjudged, merged))
		}
		// A Should-fix re-reported at Nit or FYI counts as Nit (vision's
		// drift rule): it took no judge seat, so it is recorded here.
		return merged.DowngradeToNit(downgradeIDs(ji.Unjudged, ji.Synthesized, judged), in.Source, in.Iteration), nil
	})
	ledgerMerge.Observes(exitLedger)
	route := wf.NewCompute[RoastVerdictRoute](d, func(c wf.Ctx) (RoastVerdict, error) {
		return wf.ComputedOf(c, enforce).Verdict, nil
	})
	converged := wf.NewTerminal[RoastConverged](d, wf.Success)
	notConverged := wf.NewTerminal[RoastNotConverged](d, wf.Success).Intent("The review successfully produced a report of unresolved findings; success does not mean convergence.")
	capped := wf.NewTerminal[RoastCapped](d, wf.Stopped)
	degraded := wf.NewTerminal[RoastDegraded](d, wf.Stopped)

	// Artifacts: the round's report (rendered from the reporter's typed result
	// and written by the engine) and the findings with panel votes.
	report = wf.NewArtifact[RoastReport](writeReport, "roast-report", inRecords(RoastReportPath))
	findings := wf.NewArtifact[FindingsLedger](coverage, "roast-findings", inRecords("{slug}-roast-{mode}-{round}-findings.json"))
	wf.Export(d, report)
	wf.Export(d, findings)
	wf.Consumes(enforce, findings)

	// S0: mode branch. Both modes continue to assemble-args; the mode reaches
	// the engine as --mode and decides its lanes and prompts.
	pre.Retry(wf.Attempts(1, pre.To(degraded, "RoastPreFlight failed x1")).
		OnClass(wf.Unavailable, pre.To(degraded, "pre-flight read unavailable: degraded")))
	pre.RouteCases(wf.Cases(func(p RoastPlan) RoastRoute { return p.Route }, routes,
		wf.On(RouteDesign, pre.To(readiness, "design: spec review lanes")),
		wf.On(RoutePRRun, pre.To(assembler, "pr: diff review lanes, base..head")),
		wf.On(RoutePRStandalone, pre.To(standaloneRange, "pr, no run: readiness from the range's git diff"))))
	standaloneRange.Retry(wf.Attempts(1, standaloneRange.To(standaloneReady, "range read failed x1: readiness unavailable")).
		OnClass(wf.Unavailable, standaloneRange.To(standaloneReady, "range read unavailable: readiness unavailable")))
	standaloneRange.RouteCases(topNext[RoastStandaloneRange, roastTouched](standaloneRange.To(standaloneReady, "range read")))

	// S1, readiness: PR assembles the captured range first; every failure
	// there leaves the round's readiness unavailable and the round goes on.
	assembler.Dispatch(wf.ModelTier(wf.TierLight))
	assembler.Spec(tieredPromptFile(stateOf(d, "RoastAssembler"), SkillPrompt("super-code/assembler-prompt.md"),
		wf.ChildInput(), wf.Out(pre),
		wf.Bound("CONSUMER", "roast-code"),
		wf.Bound("INSTANCE", "r{round}"),
		wf.Bound("OUT_DIR", inRecords(roastAssembleDir)),
		wf.Bound("WORKTREE", "{integrationWorktree}"),
		wf.Bound("BASE", "{capturedBase}"),
		wf.Bound("HEAD", "{capturedHead}"),
		wf.Bound("SECTIONS", roastAssemblerSections),
		wf.Bound("CLUSTERS", "no"),
		wf.Bound("THRESHOLD", "80000"),
		wf.Bound("ASSEMBLED_SIZE", "bash {assets}/super-code/scripts/assembled-size"),
		wf.Bound("REVIEW_INPUTS", "bash {assets}/super-code/scripts/review-inputs --worktree {integrationWorktree} --base {capturedBase} --head {capturedHead} --out-dir "+inRecords(roastAssembleDir)+" --exclude-trees "+strings.Join(ScopeSummaryRoots, ",")+" --import-trees {assets}/super-code/scripts/import-trees"),
		wf.Bound("LEDGER", inRecords(ProgressLedgerPath)),
		wf.Bound("WORKSPACE", inRecords(PlanWorkspacePath)),
		wf.Bound("SPEC_PATHS", "{target.path}")),
		wf.Attempts(1, assembler.To(readiness, "assembler dead: readiness unavailable").With(assemblerDead.Inc(), assemblerLost.Inc())).
			OnClass(wf.Blocked, assembler.To(readiness, "assembler blocked: readiness unavailable").With(assemblerDead.Inc(), assemblerLost.Inc())),
		wf.Checkf("assembly-result", func(r RoastAssembled, _ wf.Ctx) error {
			if r.Fits == "" {
				return fmt.Errorf("the assembly result names no fits outcome")
			}
			return nil
		}).Accepts(RoastAssembled{Fits: "yes"}).Refuses(RoastAssembled{}, "the assembly result names no fits outcome"))
	assembledNext := assembler.To(readiness, "assembly relayed").With(assembled.Inc())
	failedNext := assembler.To(readiness, "assembly failed: readiness unavailable").With(assemblyFailedRelay.Inc(), assemblerLost.Inc())
	assembler.Route(func(r RoastAssembled, _ wf.Ctx) wf.Edge[RoastAssembler] {
		if assemblyFailed(r) {
			return failedNext
		}
		return assembledNext
	}, assembledNext, failedNext)
	readiness.Retry(wf.Attempts(1, readiness.To(degraded, "RoastReadinessFacts failed x1")))
	standaloneReady.Retry(wf.Attempts(1, standaloneReady.To(degraded, "RoastStandaloneReadiness failed x1")))
	standaloneReady.ThenTo(assemble.Cmd, "review readiness derived")
	readiness.ThenTo(assemble.Cmd, "review readiness derived")

	// S1: 0 -> triage; 2 bad input and 3 prompt-file drift -> degraded; 4 node
	// unavailable -> hand assembly (the recipe cannot converge: one attempt).
	assemble.Route(
		wf.On(AssembleArgsOK, assemble.To(facts, "args assembled")),
		wf.On(AssembleArgsBadInput, assemble.To(degraded, "degraded: bad input to assemble-args").Ends(endsDegraded).With(argsBadInput.Inc())),
		wf.On(AssembleArgsPromptDrift, assemble.To(degraded, "degraded: prompt-file drift").Ends(endsDegraded)),
		wf.On(AssembleArgsNodeUnavailable, assemble.To(hand, "node unavailable: hand assembly")))
	hand.Dispatch(wf.ModelTier(wf.TierLight))
	hand.Spec(tieredPromptFile(stateOf(d, "RoastHandAssemble"), SkillPrompt("super-roast/hand-assemble-prompt.md"), wf.ChildInput(), wf.Out(pre), wf.Out(readiness),
		wf.Bound("ARGS_PATH", inRecords(roastArgsPath)), wf.Bound("ROAST_SKILL_DIR", "{assets}/super-roast")),
		wf.Attempts(1, hand.To(degraded, "degraded: hand assembly failed")).
			OnClass(wf.Blocked, hand.To(degraded, "hand assembly blocked: degraded")))
	hand.ThenTo(facts, "args assembled by hand")
	facts.Retry(wf.Attempts(1, facts.To(degraded, "RoastRunFacts failed x1")).
		OnClass(wf.Blocked, facts.To(degraded, "task coverage snapshot not written: degraded")).
		OnClass(wf.Unavailable, facts.To(degraded, "args unreadable: degraded")))
	factsNext := facts.To(triage, "prompt facts read")
	withTaskCoverage := func(text string) wf.Edge[RoastRunFacts] {
		return factsNext.With(coverageFileEffect(wf.KeyWith("task-coverage", wf.Template("{run}"), wf.Template("{mode}"), wf.Template("{round}")),
			inRecords(roastTaskCoveragePath), text+"\n"))
	}
	facts.Route(func(f RoastFacts, _ wf.Ctx) wf.Edge[RoastRunFacts] {
		if f.TaskCoverage == "" {
			return factsNext
		}
		return withTaskCoverage(f.TaskCoverage)
	}, factsNext, withTaskCoverage("[]"))

	// S3: triage (sonnet) and the core scouts (opus) do not depend on each
	// other and may run in parallel; triage is declared first
	// because only S4 needs its output. A dead triage means core scouts only and
	// a low-coverage qualifier.
	triage.Dispatch(wf.ModelTier(wf.TierStandard))
	triage.Spec(tieredPromptFile(stateOf(d, "RoastTriage"), RoastArgsRef("/prompts/triage")),
		wf.Attempts(1, triage.To(core, "triage dead: core lanes only, low coverage").With(lowCoverage.Inc(), triageLost.Inc())).
			OnClass(wf.Blocked, triage.To(core, "triage blocked: core lanes only, low coverage").With(lowCoverage.Inc(), triageLost.Inc())),
		RoastTriageResultCheck,
		wf.Checkf("triage-lanes", func(r RoastTriageResult, c wf.Ctx) error {
			round := wf.ComputedOf(c, facts)
			for _, l := range r.activated() {
				switch {
				case !roastKnownLane(l.Name):
					return fmt.Errorf("activated lane %q has no scout prompt", l.Name)
				case l.Domain != "" && !round.DomainTemplate:
					return fmt.Errorf("activated lane %q: this round's args have no domain template (PR mode)", l.Name)
				case l.Domain == "" && !slices.Contains(round.Scouts, l.Name):
					return fmt.Errorf("activated lane %q: this round's args hold no prompt for it", l.Name)
				}
			}
			return nil
		}).Accepts(RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}, wf.ExampleComputedOf(facts, RoastFacts{Scouts: []string{"security"}})).
			Refuses(RoastTriageResult{Lanes: []string{}, Domains: []string{"queueing"}}, `activated lane "domain:queueing": this round's args have no domain template (PR mode)`, wf.ExampleComputedOf(facts, RoastFacts{Scouts: []string{"security"}})))
	triage.ThenTo(core, "lanes activated")
	core.OnSiblingFailure(wf.ContinueSiblings).
		Join(wf.AllSettled(), core.To(extraLanes, "core scouts settled"),
			core.To(extraLanes, "a core scout died: low coverage").With(lowCoverage.Inc()))
	extraLanes.ThenTo(extra, "extra lanes chosen")

	// S4: the activated lanes (empty after a dead triage, whose output is
	// never read: RoastExtraLanes yields none and the map settles at once). An unknown lane is
	// logged by the executor, not routed. Both fan-outs are then pooled.
	extra.OnSiblingFailure(wf.ContinueSiblings).
		Join(wf.AllSettled(), extra.To(raw, "extra scouts settled"),
			extra.To(raw, "an extra scout died: low coverage").With(lowCoverage.Inc()))
	raw.ThenTo(candidates, "findings pooled")
	candidates.Retry(wf.Attempts(1, candidates.To(dedupeFallback, "ledger shortlist failed: raw findings, not-verified").With(lowCoverage.Inc())).
		OnClass(wf.Unavailable, candidates.To(dedupeFallback, "ledger shortlist unavailable: raw findings, not-verified").With(lowCoverage.Inc())))
	candidates.ThenTo(dedupe, "prior findings shortlisted")

	// S5: dedupe retried once; dead twice -> every raw finding goes on as
	// dedupe-failed (not-verified), skipping nothing silently (invariant 7).
	dedupe.Dispatch(wf.ModelTier(wf.TierTop))
	dedupe.Spec(tieredPromptFile(stateOf(d, "RoastDedupe"), RoastArgsRef("/prompts/dedupe"),
		wf.As("FINDINGS_JSON", wf.Out(raw)), wf.As("LEDGER_CANDIDATES_JSON", wf.Out(candidates)),
		wf.Bound("MODE", "{mode}"), wf.Bound("PRIOR_REPORT", "{PRIOR_REPORT}"),
		wf.Bound("PRIOR_PATH", "{prior.path}"), wf.Bound("AMEND_SCOPE", "{AMEND_SCOPE}")),
		wf.Attempts(2, dedupe.To(dedupeFallback, "dedupe-failed: raw findings, not-verified").With(lowCoverage.Inc())).
			OnClass(wf.Blocked, dedupe.To(dedupeFallback, "dedupe blocked: raw findings, not-verified").With(lowCoverage.Inc())),
		RoastDedupeGroupsCheck,
		wf.Checkf("groups-nonempty", func(o RoastDedupeGroups, c wf.Ctx) error {
			late := len(o.Dropped) > 0 && (wf.InputOf[RoastInput](c).Prior.Path != "" || wf.ComputedOf(c, pre).ScopedAmend)
			return checkDedupeAnswer(o, wf.ComputedOf(c, raw), late)
		}).Accepts(RoastDedupeGroups{Groups: []RoastDedupeGroup{}}, wf.ExampleComputedOf(raw, []RoastRawFinding{})).
			Refuses(RoastDedupeGroups{Groups: []RoastDedupeGroup{}}, "dedupe returned no groups for 1 raw findings", wf.ExampleComputedOf(raw, []RoastRawFinding{{ID: 0, RoastScoutFinding: RoastScoutFinding{Claim: "missing guard", Location: "worker.go:12", Evidence: "nil reaches dereference"}}})),
		wf.Checkf("ledger-candidate", func(o RoastDedupeGroups, c wf.Ctx) error {
			shortlist := wf.ComputedOf(c, candidates)
			for _, drop := range o.Dropped {
				if drop.LedgerID != nil && !slices.ContainsFunc(shortlist, func(p RoastLedgerCandidate) bool { return p.ID == *drop.LedgerID }) {
					return fmt.Errorf("drop ledgerId %q is not a candidate", *drop.LedgerID)
				}
			}
			return checkDedupeLedger(o.Groups, wf.ComputedOf(c, raw), shortlist)
		}).Accepts(RoastDedupeGroups{Groups: []RoastDedupeGroup{{IDs: []int{0}, Rank: 1, SuggestedSeverity: "Blocking", LedgerID: new("aaaaaaaaaaaa")}}},
			wf.ExampleComputedOf(raw, []RoastRawFinding{{ID: 0, RoastScoutFinding: RoastScoutFinding{Location: "worker.go:12", Claim: "a guard is missing"}}}),
			wf.ExampleComputedOf(candidates, []RoastLedgerCandidate{{ID: "aaaaaaaaaaaa", Anchor: "worker.go:12", Claim: "missing guard"}})).
			Refuses(RoastDedupeGroups{Groups: []RoastDedupeGroup{{IDs: []int{0}, Rank: 1, SuggestedSeverity: "Blocking", LedgerID: new("aaaaaaaaaaaa")}}},
				`group 0: ledgerId "aaaaaaaaaaaa" is not a candidate`, wf.ExampleComputedOf(raw, []RoastRawFinding{}),
				wf.ExampleComputedOf(candidates, []RoastLedgerCandidate{})))
	dedupe.ThenTo(judgeItems, "findings deduped")
	dedupeFallback.ThenTo(judgeItems, "raw findings stand in for the groups")
	judgeItems.Retry(wf.Attempts(1, judgeItems.To(degraded, "RoastJudgeItems failed x1")))
	judgeItems.ThenTo(writer, "findings to judge")
	// A writer that cannot run (twice, or Blocked: not applied and not
	// re-issued) degrades like a nonzero exit.
	// sw-y1sf: when the engine cannot say whether the writer ran, a typed read
	// decides: the round's f*.json files are exactly the ids it was given.
	// Otherwise the round is degraded with the cause (a partial set would
	// judge fewer findings without saying so).
	findingsRead := shell.Observe(shell.Run("bash", "-c", roastFindingsRecheckScript, "roast-findings-recheck", inRecords(roastFindingsDir)).WithStdin("{findingFiles}"))
	findingsRecheck := wf.NewCompute[RoastWriteFindingsRecheck](d, func(c wf.Ctx) (uncertainRecheck, error) {
		return recheckOf(c, findingsRead, "findings write uncertain")
	}).Observes(findingsRead)
	writer.Retry(wf.Attempts(2, writer.To(degraded, "findings writer failed twice: degraded")).
		OnClass(wf.Blocked, writer.To(degraded, "findings writer blocked: degraded")).
		OnClass(wf.Uncertain, writer.To(findingsRecheck, "findings writer uncertain: re-check the files")))
	routeRecheck(findingsRecheck, judges, degraded, "re-check: the findings files are the given set", "re-check: the findings files are not the given set", endsDegraded)
	writer.RouteCases(wf.CasesOpen(func(r wf.RunResult) int { return r.Exit },
		wf.On(0, writer.To(judges, "findings files written")),
	).Otherwise(writer.To(degraded, "findings files not written: degraded").Ends(endsDegraded)))

	// S6: one panel per severe finding file, without a cap. Nit/FYI remain
	// explicitly unjudged. The panels come from the files RoastWriteFindings
	// wrote, so a coordinator that dies after the writer loses no judge. A lost
	// panel is not-verified and lowers coverage.
	judges.Requery().OnSiblingFailure(wf.ContinueSiblings).
		Join(wf.AllSettled(), judges.To(identityPairs, "panels settled"),
			judges.To(identityPairs, "a panel was lost: not-verified, low coverage").With(lowCoverage.Inc()))
	identityPairs.ThenTo(identityJudges, "confirmed findings with a proposed ledger match")
	identityJudges.OnSiblingFailure(wf.ContinueSiblings).Join(wf.AllSettled(),
		identityJudges.To(provenanceItems, "identity checks settled"),
		identityJudges.To(provenanceItems, "identity check lost: separate finding"))
	provenanceItems.RouteCases(wf.CasesOpen(func(req RoastProvenanceRequest) bool { return len(req.Items) > 0 },
		wf.On(true, provenanceItems.To(provenanceJudge, "confirmed groups need provenance")),
	).Otherwise(provenanceItems.To(coverage, "no provenance requested")))
	provenanceJudge.Dispatch(wf.ModelTier(wf.TierStandard))
	provenanceJudge.Spec(tieredPromptFile(stateOf(d, "RoastProvenanceJudge"), SkillPrompt("super-roast/provenance-prompt.md"),
		wf.As("PROVENANCE_REQUEST", wf.Out(provenanceItems)), wf.Bound("PRIOR_REPORT", "{PRIOR_REPORT}"),
		wf.Bound("WORKTREE", "{integrationWorktree}")),
		wf.Attempts(1, provenanceJudge.To(coverage, "provenance judge exhausted: retain unknown findings")).
			OnClass(wf.Blocked, provenanceJudge.To(coverage, "provenance judge blocked: retain unknown findings")).
			OnClass(wf.Unavailable, provenanceJudge.To(coverage, "provenance judge unavailable: retain unknown findings")))
	provenanceJudge.ThenTo(coverage, "provenance returned")

	// S7: qualifiers and the converged rule (roastConverged).
	coverage.Retry(wf.Attempts(1, coverage.To(degraded, "RoastRouteCoverage failed x1")).
		OnClass(wf.Unavailable, coverage.To(degraded, "args unreadable: degraded")))
	coverage.ThenTo(reporterIn, "coverage computed")

	// S8: the reporter's placeholders, then the reporter retried once; dead
	// twice -> the engine's fallback report. The reporter returns one typed
	// JSON object; it writes no file.
	reporterIn.ThenTo(reporter, "reporter inputs rendered")
	reporter.Dispatch(wf.ModelTier(wf.TierTop))
	reporter.Spec(tieredPromptFile(stateOf(d, "RoastReporter"), RoastArgsRef("/prompts/reporter")),
		wf.Attempts(2, reporter.To(fallback, "reporter dead twice: fallback report").With(reporterFallbacks.Inc())).
			OnClass(wf.Blocked, reporter.To(fallback, "reporter blocked: fallback report").With(reporterFallbacks.Inc())),
		RoastReportResultCheck)
	reporter.ThenTo(enforce, "report returned")
	fallback.ThenTo(enforce, "fallback report")

	// S9: render the report from the typed result.
	enforce.ThenTo(writeReport, "report rendered")
	enforce.Retry(wf.Attempts(1, enforce.To(degraded, "report rendering unavailable")).OnClass(wf.Unavailable, enforce.To(degraded, "report evidence unavailable")))

	// S10: the engine writes the rendered report; a write that fails leaves no
	// report to hand off.
	// sw-y1sf: when the engine cannot say whether the report writer ran, a
	// typed read decides: the report's JSON, view and markdown files are
	// byte-equal to the payload it was given. Otherwise the round is degraded
	// with the cause (the ledger merge must not read another report).
	reportRead := shell.Observe(shell.Run("bash", "-c", roastReportRecheckScript, "roast-report-recheck", inRecords(RoastReportPath), inRecords(RoastReportJSONPath), inRecords(RoastReportViewPath)).WithStdin("{reportPayload}"))
	reportRecheck := wf.NewCompute[RoastWriteReportRecheck](d, func(c wf.Ctx) (uncertainRecheck, error) {
		return recheckOf(c, reportRead, "report write uncertain")
	}).Observes(reportRead)
	writeReport.Retry(wf.Attempts(2, writeReport.To(degraded, "report writer failed twice: degraded")).
		OnClass(wf.Blocked, writeReport.To(degraded, "report writer blocked: degraded")).
		OnClass(wf.Uncertain, writeReport.To(reportRecheck, "report writer uncertain: re-check the files")))
	routeRecheck(reportRecheck, ledgerMerge, degraded, "re-check: the report files are the payload", "re-check: the report files are not the payload", endsDegraded)
	writeReport.RouteCases(wf.CasesOpen(func(r wf.RunResult) int { return r.Exit },
		wf.On(0, writeReport.To(ledgerMerge, "report written")),
	).Otherwise(writeReport.To(degraded, "report not written: degraded").Ends(endsDegraded)))

	// S10, round exit: the ledger is read, merged and written once per (source,
	// round) on the edge to the verdict route. A merge that cannot read the
	// ledger leaves it unwritten and the round degraded.
	ledgerMerge.Retry(wf.Attempts(1, ledgerMerge.To(degraded, "RoastLedgerMerge failed x1")).
		OnClass(wf.Unavailable, ledgerMerge.To(degraded, "ledger unreadable: degraded")).
		OnClass(wf.Blocked, ledgerMerge.To(degraded, "roast ledger not written: degraded")))
	mergeBase := ledgerMerge.To(route, "ledger merged")
	ledgerMerge.Route(func(l Ledger, c wf.Ctx) wf.Edge[RoastLedgerMerge] {
		in := wf.InputOf[RoastInput](c)
		return mergeBase.With(ledgerWriteEffect(ledgerWriteKey(string(in.Source), strconv.Itoa(in.Iteration)), l))
	}, mergeBase.With(ledgerWriteEffect(ledgerWriteKey("{source}", "{round}"), NewLedger())))

	// S11: the verdict picks the terminal.
	wf.RouteValue(route, verdicts,
		wf.On(Converged, route.To(converged, "converged")),
		wf.On(NotConverged, route.To(notConverged, "not converged")),
		wf.On(Capped, route.To(capped, "capped").Ends(endsCap)),
		wf.On(Degraded, route.To(degraded, "degraded").Ends(endsDegraded)))

	yield := func(v RoastVerdict) func(wf.Ctx) RoastResult {
		return func(c wf.Ctx) RoastResult {
			disp := wf.InputOf[RoastInput](c).Disposition.merge(FindingDisposition{Confirmed: wf.ComputedOf(c, enforce).Confirmed})
			disp.NoAdmittedWork = v != Degraded && wf.InputOf[RoastInput](c).Options.RequireObligation && wf.ComputedOf(c, coverage).OpenConfirmed == 0
			res := RoastResult{Verdict: v, Blocking: wf.ComputedOf(c, coverage).Blocking, Findings: wf.RefOf(c, findings), Disposition: disp}
			// RefOf binds the declared path whether or not the writer ran; only
			// a successful write reaches the verdict route, so a round that
			// degraded before it names no report.
			if wf.ComputedOf(c, route) != "" {
				res.Report = wf.RefOf(c, report)
				res.ReviewedHead = wf.ComputedOf(c, pre).CapturedHead
				if rounds := wf.ComputedOf(c, ledgerMerge).Rounds; len(rounds) > 0 {
					last := rounds[len(rounds)-1]
					if last.Cycle != nil {
						res.RoundFindings = append([]RoundFinding{}, last.Findings...)
					}
				}
			}
			return res
		}
	}
	wf.Yield(converged, yield(Converged))
	wf.Yield(notConverged, yield(NotConverged))
	wf.Yield(capped, yield(Capped))
	// Reached from any failing step, before or after the report write: the
	// report ref is empty unless the write succeeded.
	wf.Yield(degraded, func(c wf.Ctx) RoastResult {
		res := yield(Degraded)(c)
		// Only a round that degraded on its inputs (assemble-args exit 2) is
		// pinned on unverifiable review inputs; a later failure of a round
		// that went on with unavailable readiness is an ordinary degraded one.
		if c.Count(argsBadInput) > 0 {
			res.ReviewInputsUnavailable = unavailableCause(wf.ComputedOf(c, readiness).ReadinessJSON)
		}
		return res
	})
	return wf.Typed[RoastInput, RoastResult](d)
}

// unavailableCause is the cause of a round's unavailable readiness provenance
// as one line, without readinessOf's "assembler: unavailable — " prefix; ""
// when the readiness was available or never derived.
func unavailableCause(readinessJSON string) string {
	var r RoastReadiness
	if json.Unmarshal([]byte(readinessJSON), &r) != nil || r.Provenance != "unavailable" {
		return ""
	}
	return strings.Join(strings.Fields(strings.TrimPrefix(r.Basis, "assembler: unavailable — ")), " ")
}
