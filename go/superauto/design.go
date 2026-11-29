package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// super-design as a sub-definition (lane A §3 rows S1 design and S2
// roast-design, S2a skipped; dossier D2 §State table). Replaces the sw-95n.19
// stub in place: Design, DesignInput, DesignResult, the outcome Enum and the
// four terminal markers keep the names contracts.go gives them.
//
// This Def is the ROOT run of super-design. A nested run (handed a spec rather
// than a goal) has no coverage, roast, parallelism pass or hand-off (D2 §1), so
// Descend uses an acyclic local S1 Sub. The durable cursor re-queries pending
// epics, admitting a fresh child instance for every selected level.
//
// D2 state -> state of this Def, in flow order (designStates is the checked copy):
//
//	LAUNCH         Launch, LaunchRoot  handed-in root? closable-root check
//	ROOT_BRAINSTORM RootBrainstorm   brainstorming, baseline
//	KEY_ABS        KeyAbs            obsolete state retained for adoption
//	DECOMPOSE      Decompose         children, flag triple, reason lines
//	PROMO_REVIEW   PromoReview       promotion reviewer, ISSUES loop
//	APPLY_PROMO    ApplyPromo        promote, metadata, sp:needs-design
//	TOP_SPLIT      TopSplit          policy-answerable gate
//	DESCEND        Descend           nested brainstorm + recursion
//	COVERAGE_R(N)  CoverageRound ... CoverageApply   two rounds
//	SWEEP          Sweep             integration sweep bead
//	(ROAST_OFFER)  RoastOffer        skipPlanRoast -> S2a token
//	ROAST_R(N)     DesignRoast       Sub over super-roast, ModeDesign
//	STEP1          ReportsArg, StepKeys, StepLedger, Step1, StepCheck, StepBranch
//	FIX            Fix               local fix, re-roast
//	AMEND          Amend             Sub over the redesign cycle, LoopDesign
//	ROAST_EXIT     RoastExit, CappedGate
//	GRAPH_PASS     GraphPass, GraphJudge
//	DESIGN_READY   DesignReadyState  one-shot stop or ready
//
// Counters. roastDesignRound and redesignCycles.design are declared here
// because super-design owns the design loop and writes them to run.md
// (invariant 6); they are only ever Inc()ed on the round and cycle edges.
// roastDesignRound also rises for the amend design roast of each applied
// redesign cycle (the Amend exit edge), since the cycle's own instance is
// fresh per entry. The top level owns roastCodeRound and redesignCycles.code.

// designStates maps every D2 state-table row and lane A S1, S2, S2a to a state
// name of Design(), or to "merged: <why>" when the step is not a state.
var designStates = map[string]string{
	"LAUNCH":               "Launch",
	"LAUNCH_ROOT":          "LaunchRoot",
	"ROOT_BRAINSTORM":      "RootBrainstorm",
	"KEY_ABS":              "KeyAbs",
	"DECOMPOSE":            "Decompose",
	"PROMO_REVIEW":         "PromoReview",
	"APPLY_PROMO":          "ApplyPromo",
	"TOP_SPLIT":            "TopSplit",
	"DESCEND":              "Descend",
	"COVERAGE_R(N)":        "Coverage",
	"SWEEP":                "Sweep",
	"ROAST_R(N)":           "DesignRoast",
	"STEP1":                "Step1",
	"FIX":                  "Fix",
	"AMEND":                "Amend",
	"ROAST_EXIT":           "RoastExit",
	"GRAPH_PASS":           "GraphPass",
	"DESIGN_READY/HANDOFF": "DesignReadyState",
	"ROAST_OFFER":          "RoastOffer",
	"S1":                   "RootBrainstorm",
	"S2":                   "DesignRoast",
	"S2a":                  "RoastOffer",
	// Pieces of a D2 row that are not states of their own:
	"tripwire":         "ScopeExtension",
	"hand-off":         "merged: the hand-off belongs to super-auto (D2 §0 'the hand-off is super-auto's'); DesignReadyState only picks the terminal",
	"coverage-amend":   "merged: the amend coverage round sits outside the two-round cap and runs inside the redesign cycle (redesign.go)",
	"capped-blocking":  "CappedGate",
	"S5.1 breach test": "merged: the thrash/lastGood breach test is part of Step1's output; StepBranch only routes it",
}

// Counter names declared on the Def. redesignCyclesDesignName uses the dotted
// run.md field name the lane A table uses.
const redesignCyclesDesignName = "redesignCycles.design"

// Paths of the coverage and graph-pass records (D2 §2).
const (
	coverageLedgerPath   = "coverage-ledger.md"
	coverageReviewPath   = "coverage-round-{round}-review-%d.md" // %d: the reviewer, 1 or 2
	coverageCanonPath    = "coverage-round-{round}-requirements.md"
	coverageFindingsPath = "coverage-findings-round-{round}.md"
)

// The design loop's run-state paths: the shared templates with {loop} and
// {mode} fixed to design, so every remaining placeholder is one the Def binds.
var (
	designLedgerPath    = strings.ReplaceAll(FindingsLedgerPath, "{loop}", "design")
	designStepBackPath  = strings.ReplaceAll(StepBackPath, "{mode}", "design")
	designOverridesPath = designLedgerPath + ".overrides"
)

// ledgerCallScript runs findings-ledger for loop: $1 the script, $2 the
// ledger, $3 the overrides file, $4 the records directory; the round's --report flags arrive on stdin
// (the reports value) and are split into words, never globbed or evaluated
// (reference workflow S3a: a value is never shell text).
// An optional fifth argument names the unlanded-keys file (the code loop's),
// a sixth the parked-tasks record and a seventh the typed ledger. A run
// adopted after its last keys file was written has no unlanded file: then
// unlandedFromParked derives it from every fix bead still parked, since a
// parked fix is never proven landed.
func ledgerCallScript(loop string) string {
	return `read -r -a reports || true
for ((i=1; i<${#reports[@]}; i+=2)); do
 pair=${reports[i]}
 reports[i]="${pair%%=*}=$4/${pair#*=}"
done
unlanded=()
if [ -n "${5:-}" ]; then
 # A run that wrote the one-key-per-line file before the JSON one: read it.
 if [ ! -f "$5" ] && [ -f "${5%.json}.txt" ]; then set -- "$1" "$2" "$3" "$4" "${5%.json}.txt" "${@:6}"; fi
 if [ ! -f "$5" ] && [ -f "${6:-}" ]; then
  node -e '` + unlandedFromParked + `' "$6" "${7:-}" > "$5" || { rm -f "$5"; exit 1; }
 fi
 if [ -f "$5" ]; then unlanded=(--unlanded "$5"); fi
fi
: >> "$3"; bash "$1" --loop ` + loop + ` --out "$2" "${reports[@]}" "${unlanded[@]}" --overrides "$3"`
}

// unlandedFromParked (node, argv: parked.json, findings.json) prints a JSON
// array of the keys (the fix-unlanded-keys file) of each record still parked (parked: true) whose bead is a fix
// or kept bead, from the bead's record (data) kept with it: one filed for a
// ledger entry gives its entry's keys from the typed ledger, any other its
// covers. A record parked before the bead had one is read from its title,
// read-only: a punch-item fix ("fix-code-N: <key>") gives its key; a
// route-back or kept fix ("fix-code-N: [aS] <entry> [SEV] <anchor>",
// "ledger-kept: [kS] <entry> ...") gives its entry's keys. A parked record
// that cannot be decoded fails the call: an unread parked fix is not proven
// landed.
const unlandedFromParked = `const fs = require("node:fs");
const [parkedPath, ledgerPath] = process.argv.slice(1);
const recs = JSON.parse(fs.readFileSync(parkedPath, "utf8"));
if (!Array.isArray(recs)) throw new Error("parked record is not a list");
let entries = [];
try { entries = JSON.parse(fs.readFileSync(ledgerPath, "utf8")).entries || []; } catch (e) {}
const keys = new Set();
const entryKeys = ref => { const e = entries.find(x => x.id === ref); for (const k of (e && e.keys) || []) keys.add(k); };
for (const r of recs) {
  if (!r || r.parked !== true) continue;
  if (r.data !== undefined) {
    const d = r.data;
    if (!d || typeof d !== "object" || d.v !== 1) throw new Error("parked record " + r.id + " has an unreadable data record");
    if (d.kind !== "` + spKindFix + `" && d.kind !== "` + spKindKept + `") continue;
    if (d.entry && typeof d.entry.ref === "string") entryKeys(d.entry.ref);
    else for (const k of d.covers || []) keys.add(k);
    continue;
  }
  if (typeof r.title !== "string") continue;
  const m = /^(?:fix-code-[0-9]+|ledger-kept): (.*)$/.exec(r.title);
  if (!m) continue;
  const ref = /^\[[ak][0-9]+\] ([0-9a-f]{12}) \[/.exec(m[1]);
  if (!ref) { keys.add(m[1]); continue; }
  entryKeys(ref[1]);
}
console.log(JSON.stringify([...keys]));`

// The step script below runs through bash -c because its argv cannot say what
// the plain script does not: findings-ledger takes one --report flag per round
// and needs a readable overrides file, which the Fix agent writes only when it
// dissolves a finding.
var (
	designLedgerScript = withArgv(FindingsLedgerScript,
		"bash", "-c", ledgerCallScript("design"), "ledger",
		"{assets}/super-design/scripts/findings-ledger", inRecords(designLedgerPath), inRecords(designOverridesPath), inRecords(""))
)

func withArgv[E ~int](s Script[E], argv ...string) Script[E] {
	s.Argv = argv
	return s
}

// ---------------------------------------------------------------- data

// keyAbsHeading opens the section the designer returns and the spec holds.
const keyAbsHeading = "## Key abstractions"

func legacyKeyAbsCheck() wf.Check[keyAbsOut] {
	return wf.Checkf("section-heading", func(o keyAbsOut, _ wf.Ctx) error {
		if !strings.HasPrefix(strings.TrimSpace(o.Section), keyAbsHeading) {
			return fmt.Errorf("the answer does not start with the %q heading", keyAbsHeading)
		}
		return nil
	}).Accepts(keyAbsOut{Section: keyAbsHeading}).Refuses(keyAbsOut{}, "missing key abstractions heading")
}

// Old journals can still be live at these agents. The incoming candidate
// keeps the state declared for the engine's structural lint; fresh routes never select it.
const legacyKeyAbsEntry = "only an adopted run can be live at the retired key-abstractions agent"

type (
	// designPlan is the Decompose agent's output: the bead list to file.
	designPlan struct {
		Operations []designGraphOp `json:"operations,omitempty"`
		Advisory   []string        `json:"advisory,omitempty" maxlen:"1900"`
		Epic       EpicRecord      `json:"epic"`
		EpicID     string          `json:"epicId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000"`
		Items      []WorkItem      `json:"items"`
		Edges      []graphEdge     `json:"edges,omitempty"`
		// Drop is a step-back's children of the level that its new
		// decomposition drops. The step-back never closes them itself: the
		// engine records the plan, then closes each one only while it is
		// unstarted (stepBackEffects).
		Drop []string `json:"drop,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"2000"`
	}
	// brainstormOut is the root brainstorm: the committed spec.
	brainstormOut struct {
		Spec                 Spec   `json:"spec"`
		BaselineCommit       string `json:"baselineCommit,omitempty" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$" maxlen:"2000"`
		BaselineSpecSHA256   string `json:"baselineSpecSHA256,omitempty" pattern:"^[a-f0-9]{64}$" maxlen:"2000"`
		BaselineLaunchSHA256 string `json:"baselineLaunchSHA256,omitempty" pattern:"^[a-f0-9]{64}$" maxlen:"2000"`
	}
	// keyAbsOut keeps the result shape recorded by the retired agents.
	keyAbsOut struct {
		Section string `json:"keyAbstractions" maxlen:"33000"`
	}
	// promoOut records one checked verdict for each direct child.
	promoOut struct {
		Status  promoStatus        `json:"status" maxlen:"1000"`
		Rows    []promoRow         `json:"rows"`
		Issues  []string           `json:"issues,omitempty" maxlen:"3100"`
		Demands []taskReviewDemand `json:"demands,omitempty"`
	}
	// applyOut is what ApplyPromo hands TopSplit to present.
	applyOut struct {
		Corrections []sizeCorrection `json:"corrections,omitempty"`
		Split       bool             `json:"split"`
		Promoted    []string         `json:"promoted" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		// Withheld are a parked review's promotions the graph gate would
		// refuse: left unchanged, their findings parked (parkedPromotionDecision).
		Withheld []promoWithheld `json:"withheld,omitempty"`
	}
	// descendOut is one pass of the descent cursor; Next names the epic the
	// re-query found when Status is more.
	descendOut struct {
		Status descendStatus `json:"status"`
		Next   string        `json:"next"`
	}
	// roundOut is the coverage round about to run and the round whose findings
	// the divergence check compares it with (round 1 compares with itself).
	roundOut struct {
		Round     int `json:"round"`
		PrevRound int `json:"prevRound"`
	}
	// coverageBriefOut is the coverage reviewers' read-only script output: the
	// BASELINE text (coverage-inputs prints the goals and the task tree too)
	// and the PRECHECK lines.
	coverageBriefOut struct {
		Baseline string `json:"baseline"`
		Precheck string `json:"precheck"`
	}
	// graphBriefOut is graph-shape's output for the graph judge.
	graphBriefOut struct {
		GraphShape string `json:"graphShape"`
	}
	// coverageRecord marks the coverage round's files: the canonical list, the
	// two reviews and the findings file, rendered by the definition from the
	// steps' typed results (coverage_render.go) for the tally and divergence scripts.
	coverageRecord struct{}
	// offerOut is the roast offer's decision; SkippedToken is the phase token
	// written when the roast is skipped.
	offerOut struct {
		Skip         bool   `json:"skip"`
		SkippedToken string `json:"skippedToken" pattern:"^[a-z][a-z0-9-]*( \\(skipped\\))?$"`
	}
	// reportsOut is the argument set of the ledger and keys scripts for the
	// round that just ended: one --report flag per round so far, the latest
	// report and the round.
	reportsOut struct {
		Pairs      []string `json:"pairs"` // ROUND=records-relative filename, accumulated across rounds
		Reports    string   `json:"reports" pattern:"^(--report [A-Za-z0-9_./@+:=-]+( --report [A-Za-z0-9_./@+:=-]+)*)?$"`
		ReportPath string   `json:"reportPath" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
		// ReportJSONPath is the typed result beside the report the loop reads.
		ReportJSONPath string `json:"reportJsonPath"`
		Round          int    `json:"round"`
		Mode           string `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
		// RoundKind tells the step-back whether the depth schedule forces
		// this round's step-back (design loop only; empty elsewhere).
		RoundKind string `json:"roundKind,omitempty"`
	}
	// coverageApplied is the verified-and-applied findings.
	coverageApplied struct {
		Operations   []designGraphOp            `json:"operations,omitempty"`
		Dispositions []scopeCoverageDisposition `json:"dispositions,omitempty"`
		TreeChanged  bool                       `json:"treeChanged"`
		Items        []WorkItem                 `json:"items,omitempty"`
		Edges        []graphEdge                `json:"edges,omitempty"`
		Degraded     bool                       `json:"degraded"` // fewer than two valid reviews: advisory, parked when unattended
		Requests     []coverageScopeRequest     `json:"requests,omitempty"`
	}
	// graphProposal is the parallelism-pass judge's verified proposal. Adds
	// are the missing blocker edges it found (graph-gate A5): the pass applies
	// them, since an added blocker only makes the order stricter, and its
	// check refuses one the gate would refuse (a cycle, a producer after its
	// consumer) before any is applied.
	graphProposal struct {
		Baseline trackerBaseline `json:"baseline,omitzero"`
		Applied  int             `json:"applied"`
		Proposed int             `json:"proposed"`
		Adds     []graphEdge     `json:"adds,omitempty"`
	}
	// graphEdge is one blocker edge: Dependent waits on Blocker, which
	// produces Artifact.
	graphEdge struct {
		Obligation *Obligation `json:"obligation,omitempty"`
		Dependent  string      `json:"dependent" maxlen:"1000"`
		Blocker    string      `json:"blocker" maxlen:"1000"`
		Artifact   string      `json:"artifact" maxlen:"1000"`
	}
	// fixOut is the local fix pass. Applied and Deferred name ledger entries
	// by stable ID or legacy finding key. The next roast receives the recorded
	// finding keys for those entries.
	fixOut struct {
		SpecEdits  []designScopedSpecEdit `json:"specEdits,omitempty"`
		Operations []designGraphOp        `json:"operations,omitempty"`
		Items      []WorkItem             `json:"items,omitempty"`
		Edges      []graphEdge            `json:"edges,omitempty"`
		Fixed      bool                   `json:"fixed"`
		Applied    []string               `json:"applied,omitempty" maxlen:"5000"`
		Deferred   []string               `json:"deferred,omitempty" maxlen:"2000"`
		// The ledger (spec I2, writer 3): Claimed names the work-item entry ids
		// the pass fixed in the spec, HandOff the ones it filed as fix tasks
		// (each task's description carries `entry: <id>`), Deferrals the ones
		// it set aside with a classed reason.
		Claimed   []string      `json:"claimed,omitempty" maxlen:"1000"`
		HandOff   []fixHandOff  `json:"handoff,omitempty"`
		Deferrals []fixDeferral `json:"deferrals,omitempty"`
	}
	// fixHandOff is a design entry filed as code fix work: the bead the fixer
	// filed for it.
	fixHandOff struct {
		Entry string `json:"entry" maxlen:"1000"`
		Bead  string `json:"bead" maxlen:"1000"`
	}
	// fixDeferral is a design entry the fixer set aside, with a reason in one of
	// the three classes.
	fixDeferral struct {
		Entry  string `json:"entry" maxlen:"1000"`
		Reason string `json:"reason" maxlen:"1000"`
	}
	// stepBackOut is Step 1's decision after the breach test.
	stepBackOut struct {
		Decision string `json:"decision"` // "local" or "redesign"
		Thrash   bool   `json:"thrash"`   // breach test: lastGood breach or recurrence with no progress
	}
)

// designFixLedger is writer 3: the spec fixer's claims, hand-offs and classed
// deferrals, each through the Ledger's transitions. An id that is not an open
// design entry is ignored; a deferral the parser refuses leaves the entry
// open, and one that narrows a baseline row escalates it.
func designFixLedger(l Ledger, o fixOut) Ledger {
	l = l.Claim(o.Claimed)
	for _, h := range o.HandOff {
		if e, ok := l.Entry(h.Entry); ok {
			if ho, err := Handoff(e, h.Bead); err == nil {
				l = l.Update(ho)
			}
		}
	}
	for _, df := range o.Deferrals {
		if e, ok := l.Entry(df.Entry); ok && e.Owner == OwnerDesign {
			if next, err := Defer(e, df.Reason); err == nil || next.Status != e.Status {
				l = l.Update(next)
			}
		}
	}
	return l
}

// settlement keeps design deferrals by ledger identity: each applied or
// deferred value is a finding ID (fixAgainstPlan refuses anything else). An
// applied entry settles the report keys only it holds, so it cannot settle a
// different entry that owns the same key.
func (f fixOut) settlement(l Ledger) FindingDisposition {
	owners := designFixKeyOwners(l)
	keys := func(values []string) []string {
		var out []string
		for _, value := range values {
			if entry, ok := l.Entry(strings.TrimSpace(value)); ok {
				for _, key := range entry.Keys {
					if len(owners[strings.TrimSpace(key)]) == 1 {
						out = append(out, key)
					}
				}
			}
		}
		return out
	}
	var deferred []string
	// Both of an entry's names: a later round's finding carries its ID when
	// dedupe matched it, or its fingerprint when it was hashed fresh.
	names := func(e LedgerEntry) []string {
		if e.Fingerprint != "" {
			return []string{e.ID, e.Fingerprint}
		}
		return []string{e.ID}
	}
	for _, ref := range f.Deferred {
		id := strings.TrimSpace(ref)
		if e, ok := l.Entry(id); ok {
			deferred = append(deferred, names(e)...)
		}
	}
	return FindingDisposition{Applied: keys(f.Applied), DeferredIDs: deferred}
}

// stepBackOutOf is the part of the step-back result Step 1's branch acts on.
// Thrash is recurrence with no progress, both computed by findings-ledger and
// read from the ledger's own `triggers:` line (t), never from the seat's
// `triggers` list: the seat decides local or redesign, not the breach test.
func stepBackOutOf(r StepBackResult, t ledgerTriggers) stepBackOut {
	return stepBackOut{Decision: string(r.Decision), Thrash: t.thrash()}
}

// ledgerTriggers are the mechanical triggers findings-ledger wrote on the
// `triggers:` line of a round's Markdown ledger. Round is the round they
// were read in, counted from 1: the zero value is "not read". Its JSON name
// is not `round`: an output's field names bind the edge templates, and
// {round} is the fix loop's.
type ledgerTriggers struct {
	Round      int  `json:"triggersRound"`
	NoProgress bool `json:"noProgress"`
	Recurrence bool `json:"recurrence"`
}

// thrash is the breach test: recurrence with no progress.
func (t ledgerTriggers) thrash() bool { return t.NoProgress && t.Recurrence }

// in is t when it was read in round, else no trigger. ComputedOf is not
// scoped to a round: a round that did not read its ledger's triggers (the
// code loop goes on without a ledger it could not rebuild or read; an adopted
// run journaled past the read) must not act on an earlier round's.
func (t ledgerTriggers) in(round int) ledgerTriggers {
	if t.Round != round {
		return ledgerTriggers{}
	}
	return t
}

// ledgerTriggersScript prints the `triggers:` line of the Markdown ledger $1.
// A missing file or a ledger without the line exits non-zero.
const ledgerTriggersScript = `grep -m1 '^triggers:' -- "$1"`

// ledgerTriggersRead reads the `triggers:` line findings-ledger wrote to the
// Markdown ledger at path (a records-relative name).
func ledgerTriggersRead(path string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", ledgerTriggersScript, "ledger-triggers", inRecords(path)))
}

// observedLedgerTriggers are the mechanical triggers of the ledger o reads,
// stamped with round. A ledger that cannot be read, or has no `triggers:`
// line, is an error: never "no triggers".
func observedLedgerTriggers(c wf.Ctx, o wf.Observation[shell.Result], round int) (ledgerTriggers, error) {
	r, err := wf.Observed(c, o)
	if err != nil {
		return ledgerTriggers{}, err
	}
	line := strings.TrimSpace(r.Stdout)
	if r.Exit != 0 || !strings.HasPrefix(line, "triggers:") {
		return ledgerTriggers{}, fmt.Errorf("the findings ledger's triggers: line is unreadable (exit %d): %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	names := ledgerTriggerNames(line)
	return ledgerTriggers{Round: round, NoProgress: slices.Contains(names, "no-progress"), Recurrence: slices.Contains(names, "recurrence")}, nil
}

// ledgerTriggerNames are the trigger names of a ledger `triggers:` line:
// `triggers: none`, or `<name>(<evidence>)` items separated by `, `. A name is
// the text before its `(`; evidence parentheses nest and may hold commas
// (findings-ledger's Output section).
func ledgerTriggerNames(line string) []string {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "triggers:"))
	if strings.EqualFold(s, "none") {
		return nil
	}
	lower := func(b byte) bool { return b >= 'a' && b <= 'z' }
	var names []string
	for i := 0; i < len(s); {
		if !lower(s[i]) {
			i++
			continue
		}
		j := i
		for j < len(s) && (lower(s[j]) || s[j] == '-') {
			j++
		}
		if name := s[i:j]; !slices.Contains(names, name) {
			names = append(names, name)
		}
		if i = j; i < len(s) && s[i] == '(' {
			for depth := 0; i < len(s); i++ {
				if s[i] == '(' {
					depth++
				} else if s[i] == ')' {
					if depth--; depth == 0 {
						i++
						break
					}
				}
			}
		}
	}
	return names
}

// freshStepBack is the part of Step 1's record StepBranch may act on:
// OutputOf is the latest accepted record of the run, so a record this round's
// step-back-check did not accept (rejected twice, or never repaired) keeps its
// breach-test Thrash but loses its Decision, and the branch decides local.
func freshStepBack(out stepBackOut, validThisRound int) stepBackOut {
	if validThisRound > 0 {
		return out
	}
	return stepBackOut{Thrash: out.Thrash}
}

type promoStatus string

// The promotion review settle states.
const (
	promoComplete promoStatus = "complete"
	promoIssues   promoStatus = "issues"
)

type descendStatus string

// The descent cursor states.
const (
	descendMore   descendStatus = "more"   // an eligible sp:needs-design epic remains
	descendDone   descendStatus = "done"   // none eligible: the tree is settled
	descendFrozen descendStatus = "frozen" // tripwire stop: sp:frozen-promotion
)

type splitAnswer string

// The top-split gate answers.
const (
	splitApply   splitAnswer = "apply"
	splitDecline splitAnswer = "decline"
)

type stepBranchKind string

// The Step 1 branches (D2 STEP1 exits).
const (
	branchProductDone stepBranchKind = "product-done"
	branchLocal       stepBranchKind = "local"
	branchRedesign    stepBranchKind = "redesign"
	branchThrash      stepBranchKind = "thrash"
)

type roastExitKind string

// How the design roast loop ended.
const (
	exitClear  roastExitKind = "clear"  // converged, or capped with no Blocking left
	exitCapped roastExitKind = "capped" // cap reached with Blocking findings
	exitThrash roastExitKind = "thrash" // the redesign cycle ended in a thrash
)

// roastRoundOut is RoastExitRound's output: the round the fix loop is in, as
// the run already binds {round} (the last roast round ReportsArg named, else
// the last coverage round), or the next roast round when the run has
// journaled none.
type roastRoundOut struct {
	Round int `json:"round"`
}

type cappedAnswer string

// The capped-blocking decision: an autonomous run parks and proceeds; an
// attended run asks the person, who may stop.
const (
	cappedStop    cappedAnswer = "stop"
	cappedProceed cappedAnswer = "proceed"
)

// setPhase is the keyed run.md write of a phase token: a single-valued field,
// replaced, never appended (D2 §2 "single-valued fields are replaced"). It
// also writes the models line from the current segment's resolved models (the
// {resolvedModels} binding), so run.md names the models the run is using as of
// its latest phase, a resume with a new --model-map included.
func setPhase(token string) wf.Effect {
	return shell.Effect(wf.KeyWith("run-phase", wf.Template("{slug}"), token),
		shell.RunWith("bash", "-c", runPhaseScript, "run-field", "phase", token, effectRecordPath(RunMDPath), runRecordScript).WithStdinTemplate(wf.Template("{resolvedModels}")).InTemplate(wf.Template("{workdir}")))
}

// sweepTitlePrefix starts the title of the Integration sweep bead.
const sweepTitlePrefix = "Integration sweep:"

// sweepWireOut is the sweep bead and the leaves it must be blocked on.
type sweepWireOut struct {
	SweepID string   `json:"sweepId"`
	Leaves  []string `json:"leaves"`
}

// sweepLeaves are the open task beads the sweep integrates (plan E1): not an
// epic, not closed, not the sweep or anything under it, and not a blocker or
// verify-elsewhere bead, which live off the tree. Blocking the sweep on its
// own descendant is refused by the tracker (hermes-ds rung 3c).
func sweepLeaves(all []bd.Issue) []bd.Issue {
	parent := map[string]string{}
	sweeps := map[string]bool{}
	for _, is := range all {
		parent[is.ID] = is.Parent
		if isSweep(is) {
			sweeps[is.ID] = true
		}
	}
	underSweep := func(id string) bool {
		seen := map[string]bool{}
		for cur := parent[id]; cur != "" && !seen[cur]; cur = parent[cur] {
			if sweeps[cur] {
				return true
			}
			seen[cur] = true
		}
		return false
	}
	var out []bd.Issue
	for _, is := range all {
		if is.Type == "epic" || is.Status == bd.Closed || sweeps[is.ID] || underSweep(is.ID) {
			continue
		}
		// Fix beads are work the sweep integrates; the other structural
		// kinds (a blocker, a verify-elsewhere follow-up) are not.
		if k := issueKind(is); k != "" && k != kindFix {
			continue
		}
		out = append(out, is)
	}
	return out
}

// issueKind is structuralKind for a tracker issue.
func issueKind(is bd.Issue) string {
	return structuralKind(gateBead{Title: is.Title, Labels: is.Labels})
}

// isSweep reports whether is is the integration sweep bead: by its kind
// label, or by the title every sweep is filed with.
func isSweep(is bd.Issue) bool { return issueKind(is) == kindSweep }

func sweepDepReason(leaf string) string {
	return "blocked-by " + leaf + ": consumes all leaves (integration sweep)"
}

// designIssue is the bead shape every design-time bead is filed with: the I3
// flag triple (Parent, NoInheritLabels, RootLabel) typed, not prompted.
func designIssue(title, desc string, labels ...string) bd.Issue {
	return designIssueIn("{epic}", title, desc, labels...)
}

// designIssueIn is designIssue under the root epic that the placeholder epic
// binds: super-design binds the epic Decompose reported as {epicId}.
func designIssueIn(epic, title, desc string, labels ...string) bd.Issue {
	return bd.Issue{Title: title, Description: desc, Labels: labels,
		Parent: epic, NoInheritLabels: true, RootLabel: "sp:" + epic}
}

// Design is the super-design sub-definition (lane A S1, S2).
//
// Owns: the root design run: spec, decomposition,
// promotions, the top-split gate, coverage (two rounds), the design roast with
// its fix / step-back / redesign loop, the parallelism pass and the design
// outcome.
// Does not: hand off to super-code (the top level does), repeat root-only
// phases in local S1, or touch the code loop's counters.
// Extend by: a new design phase is a state and an edge; a new outcome is a
// DesignOutcome value, a terminal and an OnExit in the parent.
func Design() wf.Child[DesignInput, DesignResult] { return buildDesign(Roast()) }

// buildDesign builds super-design over roastChild, the super-roast definition its
// design roast and its redesign cycles run; Design passes the real one.
func buildDesign(roastChild wf.Child[RoastInput, RoastResult], scopeMode ...bool) wf.Child[DesignInput, DesignResult] {
	d := wf.New("super-design")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	registerStepBackEnums(d)
	registerCoverageEnums(d)
	wf.NewEnum(d, "coverage-scope-request-kind", coverageRequestOrphan, coverageRequestGap)
	scopeEnabled, scopeRequest := scopeRequestFor(d, scopeMode)
	limitsOf := declareLeafSizeParams(d)
	type LeafSizeLimits struct{}
	sizeLimits := wf.NewCompute[LeafSizeLimits](d, func(c wf.Ctx) (sizeLimitsOutput, error) { l, err := limitsOf(c); return sizeLimitsValue(l), err })
	opts := wf.Options[Options](d)
	autonomous := wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true)
	planOneShot := wf.Field(opts, func(o *Options) *bool { return &o.PlanOneShot }).Is(true)
	skipPlanRoast := wf.Field(opts, func(o *Options) *bool { return &o.SkipPlanRoast }).Is(true)

	handedIn := wf.NewEnum(d, "handed-in-root", true, false)
	closable := wf.NewEnum(d, "root-closable", true, false)

	promotionEnums(d)
	splits := wf.NewEnum(d, "split-answer", splitApply, splitDecline)
	wf.NewEnum(d, "descend-status", descendMore, descendDone, descendFrozen)
	branches := wf.NewEnum(d, "step-branch", branchLocal, branchRedesign, branchThrash, branchProductDone)
	exits := wf.NewEnum(d, "roast-exit", exitClear, exitCapped, exitThrash)
	cappeds := wf.NewEnum(d, "capped-answer", cappedStop, cappedProceed)
	sweeps := wf.NewEnum(d, "sweep-needed", true, false)

	roastDesignRound := d.Counter("roastDesignRound")
	// redesignsApplied rises only on the amend edge of an applied redesign; the
	// roast input's disposition reset keys on it (roastDesignRound also rises on
	// fix edges).
	redesignsApplied := d.Counter("redesignsApplied")
	promoRepairRound := d.Counter("promoRepairRound")
	redesignCyclesDesign := d.Counter(redesignCyclesDesignName)
	// extensionRound counted the extension round the depth schedule replaced;
	// it stays declared so a run journaled before the schedule adopts, and
	// that run's fix rounds are read back from it (legacyFixRounds).
	extensionRound := d.Counter("extensionRound")
	// designFixRound counts the design loop's fix rounds done: it rises on
	// every edge back into the roast after a fix (a local fix or an applied
	// redesign), so the depth schedule reads the round about to run as
	// designFixRound + 1 (fix-loop-depth §4).
	depthP := d.Param(DepthParam)
	// designDepth is the depth with the design roast's round budget: at most
	// design-rounds roast rounds, so one fewer fix rounds (roast policy rule
	// 3). It decides when the schedule is spent; the step-backs keep their
	// places in the schedule.
	roundsP := d.Param("design-rounds") // DesignRoundsParam
	designDepth := func(c wf.Ctx) FixDepth {
		dd := fixDepthOf(c, depthP)
		dd.Limit, dd.Limited = designRoundsValue(c.Param(roundsP))-1, true
		return dd
	}
	designFixRound := d.Counter("designFixRound")
	// designStepBackCycle is the cycle of the latest step-back taken (0 for
	// none): the redesign edge raises it to that cycle, so a cycle that took
	// none banks nothing (StepBackAllowed).
	designStepBackCycle := d.Counter("designStepBackCycle")
	// designScheduleTracked rises on the first edge into the roast: a run
	// journaled before the schedule was adopted past it never raised it, and
	// its fix rounds are read from its old counters until its first fix edge
	// journals them into designFixRound (scheduleBackfill).
	designScheduleTracked := d.Counter("designScheduleTracked")
	// fixPlanned rises with every fix plan proposed; fixImpassedAt is raised
	// to it on the impasse edge, so the effective plan Fix is held to is the
	// impasse's when fixImpassedAt == fixPlanned (an impasse ran after the
	// latest proposal), else the latest proposal.
	fixPlanned := d.Counter("fixPlanned")
	fixImpassedAt := d.Counter("fixImpassedAt")
	legacy := func(c wf.Ctx) bool {
		return c.Count(designScheduleTracked) == 0 && c.Count(roastDesignRound) > 0
	}
	legacyRead := func(c wf.Ctx) (done, lastCycle int) {
		return legacySchedule(c.Count(roastDesignRound), c.Count(redesignsApplied), c.Count(extensionRound), c.Count(redesignCyclesDesign))
	}
	// schedule is the loop's fix rounds done and the cycle of its latest
	// step-back, an adopted run's backfilled from its old counters
	// (legacySchedule, which counts a redesign still in flight).
	schedule := func(c wf.Ctx) (done, lastCycle int) {
		done, lastCycle = c.Count(designFixRound), c.Count(designStepBackCycle)
		if legacy(c) {
			ld, lc := legacyRead(c)
			done += ld
			lastCycle = max(lastCycle, lc)
		}
		return done, lastCycle
	}
	// scheduleBackfill journals an adopted run's backfill on its first fix
	// edge (a local fix's, or an applied or aborted redesign's return):
	// designFixRound and designStepBackCycle take the values schedule read,
	// and the run is tracked from then on.
	scheduleBackfill := func(c wf.Ctx) []wf.Effect {
		if !legacy(c) {
			return nil
		}
		ld, lc := legacyRead(c)
		var effs []wf.Effect
		for range ld {
			effs = append(effs, designFixRound.Inc())
		}
		for range max(0, lc-c.Count(designStepBackCycle)) {
			effs = append(effs, designStepBackCycle.Inc())
		}
		return append(effs, designScheduleTracked.Inc())
	}
	scheduleStep := func(c wf.Ctx) fixStep {
		done, _ := schedule(c)
		return designDepth(c).Step(done)
	}
	coverageRound := d.Counter("coverageRound")
	coverageFinished := d.Counter("coverageFinished")
	scopeDecisions := d.Counter("scopeDecisions")
	scopeFreezePass := d.Counter("scopeFreezePass")
	scopeFlat := d.Counter("scopeFlat")
	scopeFinal := d.Counter("scopeFinal")
	scopeFinalInvalidated := d.Counter("scopeFinalInvalidated")
	scopeEpics := d.Param("scope-epics")
	scopeDepth := d.Param("scope-depth")
	scopeFiles := d.Param("scope-files")
	scopeIndex := d.Counter("coverageScopeIndex", wf.ScopedTo(coverageRound))
	scopeChanges := d.Counter("coverageScopeChanges", wf.ScopedTo(coverageRound))
	// stepBackRecords rises on each step-back record written; it stays run-wide
	// (it feeds the one-repair-per-run MaxVisits cap). The per-round counters are
	// zeroed when roastDesignRound rises: the one re-dispatch and the records
	// step-back-check accepted this round.
	stepBackRecords := d.Counter("stepBackRecords")
	stepBackRedispatches := d.Counter("stepBackRedispatches", wf.ScopedTo(roastDesignRound))
	stepBackValid := d.Counter("stepBackValid", wf.ScopedTo(roastDesignRound))
	// A round with nothing open above Nit writes its record without the
	// seat (step_skip.go): stepBackSkipped counts that edge and
	// stepBackAgentWrites the seat's, so roundStepBack reads the round's own.
	stepBackSkipped := d.Counter("stepBackSkipped", wf.ScopedTo(roastDesignRound))
	stepBackAgentWrites := d.Counter("stepBackAgentWrites", wf.ScopedTo(roastDesignRound))

	// Marker types are local so the state names (Launch, Fix, Sweep, ...) do
	// not collide with package-level identifiers of the other sub-definitions.
	type (
		Launch                struct{}
		LaunchRoot            struct{}
		PrepareBaselineSource struct{}
		RootBrainstorm        struct{}
		KeyAbs                struct{}
		Decompose             struct{}
		PromoReview           struct{}
		PromoRepair           struct{}
		PromoStepBack         struct{}
		PromoStopWrite        struct{}
		PromoRoundOpen        struct{}
		ApplyPromo            struct{}
		TopSplit              struct{}
		Descend               struct{}
		DescendCursor         struct{}
		ScopeStart            struct{}
		ScopeAdmission        struct{}
		ScopeSizeRepair       struct{}
		ScopeRepairFailed     struct{}
		ScopeBriefPark        struct{}
		ScopeBriefHold        struct{}
		ScopeBriefClose       struct{}
		ScopeSizeGated        struct{}
		ScopeSizeGateRepair   struct{}
		ScopeSizeHold         struct{}
		ScopeSizeDefault      struct{}
		ScopeUsage            struct{}
		ScopeMeasured         struct{}
		ScopeReason           struct{}
		ScopeExtension        struct{}
		ScopeExtended         struct{}
		ScopeFrozen           struct{}
		// ScopeFreezeChecked reads the tree back after the freeze's script
		// and records what it converted and what it could not.
		ScopeFreezeChecked struct{}
		// RoastExitRound names the fix loop\'s round on the way to RoastExit.
		RoastExitRound         struct{}
		CoverageRound          struct{}
		Coverage               struct{}
		CoveragePre            struct{}
		CoverageBrief          struct{}
		CoverageCanon          struct{}
		CoverageReview         struct{}
		CoverageReview2        struct{}
		CoverageUnion          struct{}
		CoverageTally          struct{}
		CoverageDiverge        struct{}
		CoverageApply          struct{}
		CoverageScope          struct{}
		CoverageOrphan         struct{}
		CoverageGap            struct{}
		CoverageApplyDecision  struct{}
		CoverageRetainDecision struct{}
		CoverageParkDecision   struct{}
		CoverageStopDecision   struct{}
		CoverageDisposition    struct{}
		CoverageSettled        struct{}
		CoverageRequestChecked struct{}
		Sweep                  struct{}
		SweepWire              struct{}
		RoastOffer             struct{}
		DesignRoast            struct{}
		ReportsArg             struct{}
		StepKeys               struct{}
		StepLedger             struct{}
		StepTriggers           struct{}
		StepSelect             struct{}
		Step1                  struct{}
		Step1File              struct{}
		StepCheck              struct{}
		StepBranch             struct{}
		Fix                    struct{}
		FixPropose             struct{}
		FixCrossCheck          struct{}
		FixConflicts           struct{}
		FixImpasse             struct{}
		ConflictStepBack       struct{}
		ConflictStepCheck      struct{}
		ConflictBranch         struct{}
		DesignFixItems         struct{}
		DesignFixClaims        struct{}
		Amend                  struct{}
		RoastExit              struct{}
		CappedGate             struct{}
		GraphPass              struct{}
		GraphBrief             struct{}
		GraphJudge             struct{}
		GraphPassApply         struct{}
		DesignReadyState       struct{}
	)

	// ------------------------------------------------ states, in flow order
	// S1. LAUNCH: a handed-in root must be closable by this run.
	// A fresh run has no root epic yet (Decompose files it), so Launch reads no
	// observation: only a handed-in root (DesignInput.EpicID) goes on to
	// LaunchRoot to check it is closable by this run.
	launch := wf.NewCompute[Launch](d, func(c wf.Ctx) (bool, error) {
		return wf.InputOf[DesignInput](c).EpicID != "", nil
	})
	sizeLimits.ThenTo(launch, "leaf limits resolved")
	launchRoot := wf.NewCompute[LaunchRoot](d, func(c wf.Ctx) (bool, error) {
		root, err := wf.Observed(c, bd.Show("{epic}"))
		if err != nil {
			return false, err
		}
		return root.Status != bd.Closed, nil
	})
	launchRoot.Observes(bd.Show("{epic}"))
	// The agents run on opus (the 6.8 design hints); the script states are
	// Commands and carry no model.
	brainstorm := wf.NewAgent[RootBrainstorm, brainstormOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	source := wf.NewCompute[PrepareBaselineSource](d, func(c wf.Ctx) (baselineSourceInput, error) {
		return prepareBaselineSource(wf.InputOf[DesignInput](c))
	})
	spec := wf.NewArtifact[Spec](brainstorm, "spec", SpecPath)
	keyabs := wf.NewAgent[KeyAbs, keyAbsOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	decompose := wf.NewAgent[Decompose, designPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	epic := wf.NewArtifact[EpicRecord](decompose, "epic", inRecords(EpicRecordPath))
	// epicIDOf is the root epic's id: the one Decompose reported, else the
	// handed-in one.
	epicIDOf := func(c wf.Ctx) string {
		if id := wf.OutputOf(c, decompose).EpicID; id != "" {
			return id
		}
		return wf.InputOf[DesignInput](c).EpicID
	}
	promo := wf.NewAgent[PromoReview, promoOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	// Reasoning for the record; the repair reads the issues (sw-kjlr).
	wf.NewArtifact[string](promo, "notes.md").Optional()
	promoTree := gateTreeObs("{epicId}")
	apply := wf.NewCompute[ApplyPromo](d, func(c wf.Ctx) (applyOut, error) {
		o := wf.OutputOf(c, promo)
		tree, err := readGateTree(c, promoTree)
		if err != nil {
			return applyOut{}, err
		}
		limits, err := limitsOf(c)
		if err != nil {
			return applyOut{}, err
		}
		return admittedPromotionDecision(o, tree, tree.Root, limits, wf.InputOf[DesignInput](c).Options.RequireObligation)
	})
	apply.Observes(promoTree)
	split := wf.NewGate[TopSplit, splitAnswer](d,
		"Apply the top split (promoted children become epics to descend into), or keep the root flat?", splits, wf.PolicyAnswerable)
	cursorRead := shell.Observe(shell.Run("bash", "-c", localCursorScript, "local-cursor", "{assets}/super-design/scripts/descend-cursor", "{epicId}", inRecords(cursorExcludedPath)).In("{workdir}"))
	cursorTree := bd.ListByLabel("sp:{epicId}")
	// bd.Issue deliberately omits dependency rows and metadata. Preserve the
	// complete scoped graph as well, so edge-only human edits count on resume.
	scopeRawTree := shell.Observe(shell.Run("bash", "-c", `set -euo pipefail; bd list --label "sp:$1" --all --json --limit 0 | jq -Sc 'sort_by(.id)'`, "scope-tree", "{epicId}").In("{workdir}"))
	readRawTree := func(c wf.Ctx) (string, error) {
		r, err := wf.Observed(c, scopeRawTree)
		if err != nil {
			return "", err
		}
		if r.Exit != 0 {
			return "", fmt.Errorf("scope tree snapshot: exit %d: %s", r.Exit, r.Stderr)
		}
		return r.Stdout, nil
	}
	cursor := wf.NewCompute[DescendCursor](d, func(c wf.Ctx) (localDesignSelection, error) {
		out, err := wf.Observed(c, cursorRead)
		if err != nil {
			return localDesignSelection{}, err
		}
		tree, err := wf.Observed(c, cursorTree)
		if err != nil {
			return localDesignSelection{}, err
		}
		return readLocalSelection(out.Stdout, wf.InputOf[DesignInput](c), epicIDOf(c), wf.RefOf(c, spec), tree)
	}).Observes(cursorRead, cursorTree)
	descend := wf.NewSub[Descend](d, localDesign(scopeMode...), func(c wf.Ctx) LocalDesignInput { return wf.ComputedOf(c, cursor).Local })
	scopeStart := wf.NewCompute[ScopeStart](d, func(c wf.Ctx) (scopeLimits, error) {
		return parseScopeLimits(c.Param(scopeEpics), c.Param(scopeDepth), c.Param(scopeFiles))
	})
	scopeHistory := shell.Observe(shell.Run("bash", "-c", scopeHistoryReadScript, "scope-history", inRecords(scopeBudgetHistoryPath)).In("{workdir}"))
	briefGates := shell.Observe(shell.Run("bash", "-c", briefGatesScript, "brief-gates", "{epicId}").In("{workdir}"))
	briefDeclined := shell.Observe(shell.Run("bash", "-c", scopeHistoryReadScript, "kept-brief-declined", inRecords(keptBriefDeclinedPath)).In("{workdir}"))
	// The beads this run's descent excluded (CursorSetAside): the scope facts
	// skip what the cursor skips.
	cursorExcluded := shell.Observe(shell.Run("bash", "-c", scopeHistoryReadScript, "cursor-excluded", inRecords(cursorExcludedPath)).In("{workdir}"))
	admission := wf.NewCompute[ScopeAdmission](d, func(c wf.Ctx) (scopeCheckpoint, error) {
		initial, err := parseScopeLimits(c.Param(scopeEpics), c.Param(scopeDepth), c.Param(scopeFiles))
		if err != nil {
			return scopeCheckpoint{}, err
		}
		history, err := wf.Observed(c, scopeHistory)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if history.Exit != 0 {
			return scopeCheckpoint{}, fmt.Errorf("scope history unavailable: %s", history.Stderr)
		}
		budget, err := readScopeBudget(history.Stdout, initial)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		raw, err := readRawTree(c)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		// A bead the cursor excluded is not under this run's root (or could
		// not be made usable): it is not counted, walked or held to the
		// freeze. The checkpoint keeps the snapshot as read.
		excluded, err := wf.Observed(c, cursorExcluded)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if excluded.Exit != 0 {
			return scopeCheckpoint{}, fmt.Errorf("cursor exclusion list unavailable: %s", excluded.Stderr)
		}
		scoped, err := scopeTreeWithout(raw, cursorExcludedIDs(excluded.Stdout))
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if budget.Frozen {
			baseline, freezeErr := frozenScopeBaseline(history.Stdout)
			if freezeErr != nil {
				return scopeCheckpoint{}, freezeErr
			}
			if freezeErr = checkFrozenScope(baseline, scoped); freezeErr != nil {
				return scopeCheckpoint{}, freezeErr
			}
		}
		facts, err := collectScopeFacts(epicIDOf(c), scoped)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		declined, err := wf.Observed(c, briefDeclined)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if declined.Exit != 0 {
			return scopeCheckpoint{}, fmt.Errorf("kept brief record unavailable: %s", declined.Stderr)
		}
		if err := splitDeclinedBriefs(&facts, declined.Stdout); err != nil {
			return scopeCheckpoint{}, err
		}
		gates, err := wf.Observed(c, briefGates)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if gates.Exit != 0 {
			return scopeCheckpoint{}, fmt.Errorf("brief gates unavailable: %s", gates.Stderr)
		}
		if facts.GateOpen, err = staleBriefGates(scoped, gates.Stdout); err != nil {
			return scopeCheckpoint{}, err
		}
		if len(facts.MissingSize) > 0 || len(facts.MalformedSize) > 0 || len(facts.BriefNeeded) > 0 || len(facts.Unbriefable) > 0 || len(facts.GateOpen) > 0 {
			// Data, not an error: retrying the same tree cannot change it, and
			// ScopeSizeRepair declares the sizes (Codex baseline 2026-11-17).
			return scopeCheckpoint{scopeFacts: facts, RawTree: raw, Budget: budget, Selection: wf.ComputedOf(c, cursor)}, nil
		}
		o := scopeCheckpoint{scopeFacts: facts, RawTree: raw, Budget: budget, Checkpoint: c.Count(scopeDecisions) + 1, Selection: wf.ComputedOf(c, cursor)}
		if !budget.Frozen {
			o.Dimension = scopeExceeded(facts.Counts, budget.Limits)
		}
		return o, nil
	}).Observes(scopeRawTree, scopeHistory, briefDeclined, briefGates, cursorExcluded)
	// The engine writes this run's status to the checkpoint's usage file on
	// the success edge (wf.StatusSnapshot, F4), only when a person needs a
	// budget checkpoint. The step stays the detached Command it was, now
	// running only true, so recorded runs adopt with its shape unchanged. A
	// run adopted mid-step can write the file twice (the old detached writer,
	// then this edge); the later, more current status stands (accepted, F4).
	scopeUsage := shell.Command[ScopeUsage](d, shell.Run("true").In("{workdir}")).
		Key("scope-usage", "{run}", "{checkpoint}").Idempotent().Detached(5 * time.Minute)
	scopeUsageRead := shell.Observe(shell.Run("bash", "-c", scopeHistoryReadScript, "scope-usage", inRecords(scopeUsagePath)).In("{workdir}"))
	measured := wf.NewCompute[ScopeMeasured](d, func(c wf.Ctx) (scopeCheckpoint, error) {
		usage, usageErr := wf.Observed(c, scopeUsageRead)
		if usageErr == nil && usage.Exit != 0 {
			usageErr = fmt.Errorf("scope usage read exited %d", usage.Exit)
		}
		return scopeUsageOf(wf.ComputedOf(c, admission), usage.Stdout, usageErr), nil
	}).Observes(scopeUsageRead)
	checkpointArt := wf.NewArtifact[scopeCheckpoint](measured, "design-scope-checkpoint", inRecords(scopeCheckpointPath))
	scopeReason := wf.NewAgent[ScopeReason, scopeProposal](d).Dispatch(wf.ModelTier(wf.TierLight))
	proposalArt := wf.NewArtifact[scopeProposal](scopeReason, "design-scope-proposal", inRecords("design-scope-proposal.json"))
	scopeAnswers := wf.NewEnum(d, "scope-extension-answer", extendScope, freezeScope, stopScope)
	scopeGate := wf.NewGate[ScopeExtension, scopeExtensionAnswer](d, scopeExtensionQuestion, scopeAnswers, wf.Reserved).Presents(checkpointArt, proposalArt)
	scopeGate.IntValue(extendScope, 1, int(^uint(0)>>1), func(c wf.Ctx) int { return wf.OutputOf(c, scopeReason).Proposed }).IntMinimum(extendScope, "scope-progress-v1", func(c wf.Ctx) int { return wf.ComputedOf(c, admission).minimum() })
	extended := wf.NewCompute[ScopeExtended](d, func(c wf.Ctx) (scopeDecision, error) {
		o := wf.ComputedOf(c, admission)
		n, ok := scopeGate.AnswerValue(c)
		if !ok || n < o.minimum() {
			return scopeDecision{}, fmt.Errorf("accepted scope extension has no valid integer")
		}
		return scopeDecision{RawTree: o.RawTree, Before: o.Budget.Limits, Answer: "extend", Dimension: o.Dimension, Value: n, Reason: wf.OutputOf(c, scopeReason).Reason, Counts: o.Counts}, nil
	})
	frozen := wf.NewCompute[ScopeFrozen](d, func(wf.Ctx) (bool, error) { return true, nil })

	// CoverageRound names the round about to run (entered once per round) so
	// the round's paths and the divergence input bind.
	covRound := wf.NewCompute[CoverageRound](d, func(c wf.Ctx) (roundOut, error) {
		round := c.Count(coverageRound) + 1
		return roundOut{Round: round, PrevRound: max(round-1, 1)}, nil
	})
	covInputs := Invoke[Coverage](d, CoverageInputs, "{epicId}", SpecPath)
	covPre := Invoke[CoveragePre](d, CoveragePrecheck, "{epicId}", inRecords(coverageLedgerPath))
	// coverage-precheck is a pure read (it prints findings, writes nothing):
	// a crash re-runs it instead of leaving it for a settlement (sw-llwv).
	covPre.Cmd.Key("coverage-precheck", "{epicId}", "{round}").Idempotent()
	// The reviewers' prompts hold the scripts' stdout; a Command's stdout is not
	// a value a later state reads, so a Compute observes the same read-only
	// scripts and projects each stdout to a named field.
	covInputsOut := shell.Observe(shell.Run(append(slices.Clone(CoverageInputs.Argv), "{epicId}", SpecPath)...).In("{workdir}"))
	covPreOut := shell.Observe(shell.Run(append(slices.Clone(CoveragePrecheck.Argv), "{epicId}", inRecords(coverageLedgerPath))...).In("{workdir}"))
	covBrief := wf.NewCompute[CoverageBrief](d, func(c wf.Ctx) (coverageBriefOut, error) {
		in, err := wf.Observed(c, covInputsOut)
		if err != nil {
			return coverageBriefOut{}, err
		}
		pre, err := wf.Observed(c, covPreOut)
		return coverageBriefOut{Baseline: in.Stdout, Precheck: pre.Stdout}, err
	}).Observes(covInputsOut, covPreOut)
	covCanon := wf.NewAgent[CoverageCanon, CoverageCanonResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	covReview := wf.NewAgent[CoverageReview, CoverageReviewResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	covReview2 := wf.NewAgent[CoverageReview2, CoverageReviewResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	covUnion := wf.NewAgent[CoverageUnion, CoverageUnionResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	review1Path, review2Path := fmt.Sprintf(coverageReviewPath, 1), fmt.Sprintf(coverageReviewPath, 2)
	canonArt := wf.NewArtifact[coverageRecord](covCanon, "coverage-requirements", inRecords(coverageCanonPath))
	review1Art := wf.NewArtifact[coverageRecord](covReview, "coverage-review-1", inRecords(review1Path))
	review2Art := wf.NewArtifact[coverageRecord](covReview2, "coverage-review-2", inRecords(review2Path))
	findingsArt := wf.NewArtifact[coverageRecord](covUnion, "coverage-findings", inRecords(coverageFindingsPath))
	covTally := Invoke[CoverageTally](d, RequirementsTally, inRecords(coverageCanonPath), inRecords(review1Path), inRecords(review2Path))
	covDiverge := Invoke[CoverageDiverge](d, CoverageDivergence,
		strings.ReplaceAll(inRecords(coverageFindingsPath), "{round}", "{prevRound}"), inRecords(coverageFindingsPath))
	covApply := wf.NewAgent[CoverageApply, coverageApplied](d).Dispatch(wf.ModelTier(wf.TierStrong))
	scopeSpec := shell.Observe(shell.Run("cat", SpecPath).In("{workdir}"))
	readScopeSnapshot := func(c wf.Ctx) (string, error) {
		tree, err := wf.Observed(c, cursorTree)
		if err != nil {
			return "", err
		}
		text, err := wf.Observed(c, scopeSpec)
		if err != nil {
			return "", err
		}
		if text.Exit != 0 {
			return "", fmt.Errorf("scope spec snapshot: exit %d", text.Exit)
		}
		raw, err := readRawTree(c)
		if err != nil {
			return "", err
		}
		return coverageInputSnapshot(tree, raw, text.Stdout), nil
	}
	covScope := wf.NewCompute[CoverageScope](d, func(c wf.Ctx) (coverageScopeSelection, error) {
		o, err := selectCoverageScope(wf.OutputOf(c, covApply).Requests, c.Count(coverageRound)+1, c.Count(scopeIndex))
		if err != nil || o.Done {
			return o, err
		}
		o.InputSnapshot, err = readScopeSnapshot(c)
		return o, err
	}).Observes(cursorTree, scopeSpec, scopeRawTree)
	// Each request is decided once: every way back from CoverageDisposition
	// raises coverageScopeIndex, and selectCoverageScope is Done at the end of
	// the round's requests (converge A3).
	wf.Measure(covScope, "the round's unique verified scope requests minus coverageScopeIndex: every CoverageDisposition edge back raises the index, and selectCoverageScope returns Done past the last request")
	scopeArt := wf.NewArtifact[coverageScopeSelection](covScope, "coverage-scope-request", inRecords("coverage-scope-request.json"))
	orphanAnswers := wf.NewEnum(d, "coverage-orphan-answer", scopeApply, scopeRetain)
	gapAnswers := wf.NewEnum(d, "coverage-gap-answer", scopePark, scopeStop)
	orphanGate := wf.NewGate[CoverageOrphan, coverageScopeAnswer](d, "Read the verified ORPHAN request and reviewer proposal. Apply the proposed fix (deletion included), or retain after supplying the missing goal justification through the spec/bead editing surface. Make human-selected edits before answering retain. No agent infers a human choice.", orphanAnswers, wf.PolicyAnswerable).Presents(scopeArt)
	gapGate := wf.NewGate[CoverageGap, coverageScopeAnswer](d, "Read the exact unmet baseline row and evidence. No safe production task exists. Park acknowledges the unmet requirement; stop pauses for human scope amendment. Never rewrite the requirement baseline as a repair.", gapAnswers, wf.PolicyAnswerable).Presents(scopeArt)
	decision := func(answer coverageScopeAnswer) func(wf.Ctx) (coverageScopeDisposition, error) {
		return func(c wf.Ctx) (coverageScopeDisposition, error) {
			before := wf.ComputedOf(c, covScope)
			after, err := readScopeSnapshot(c)
			return coverageScopeDisposition{coverageScopeSelection: before, Decision: string(answer), HumanChanged: before.InputSnapshot != after}, err
		}
	}
	applyDecision := wf.NewCompute[CoverageApplyDecision](d, decision(scopeApply)).Observes(cursorTree, scopeSpec, scopeRawTree)
	retainDecision := wf.NewCompute[CoverageRetainDecision](d, decision(scopeRetain)).Observes(cursorTree, scopeSpec, scopeRawTree)
	parkDecision := wf.NewCompute[CoverageParkDecision](d, decision(scopePark)).Observes(cursorTree, scopeSpec, scopeRawTree)
	stopDecision := wf.NewCompute[CoverageStopDecision](d, decision(scopeStop)).Observes(cursorTree, scopeSpec, scopeRawTree)
	covDisposition := wf.NewAgent[CoverageDisposition, coverageApplied](d).Dispatch(wf.ModelTier(wf.TierStrong))
	covSettled := wf.NewCompute[CoverageSettled](d, func(c wf.Ctx) (coverageApplied, error) {
		o := wf.OutputOf(c, covApply)
		o.TreeChanged = o.TreeChanged || c.Count(scopeChanges) > 0
		if scopeEnabled {
			o.TreeChanged = len(o.Operations) > 0 || c.Count(scopeChanges) > 0
		}
		o.Degraded = wf.OutputOf(c, covUnion).Valid < 2
		return o, nil
	})

	sweep := wf.NewCompute[Sweep](d, func(c wf.Ctx) (bool, error) {
		all, err := wf.Observed(c, bd.ListByLabel("sp:{epicId}"))
		return len(sweepLeaves(all)) >= 2, err
	})
	sweep.Observes(bd.ListByLabel("sp:{epicId}"))
	// SweepWire reads the tree after the sweep bead exists (the agent filed one in
	// Decompose, or the Sweep edge just did) and blocks it on every leaf: an
	// effect's result is not in bind scope, so the ids come from this observation.
	sweepWire := wf.NewCompute[SweepWire](d, func(c wf.Ctx) (sweepWireOut, error) {
		all, err := wf.Observed(c, bd.ListByLabel("sp:{epicId}"))
		if err != nil {
			return sweepWireOut{}, err
		}
		out := sweepWireOut{}
		for _, is := range all {
			if isSweep(is) && is.Status != bd.Closed {
				out.SweepID = is.ID
			}
		}
		if out.SweepID == "" {
			return out, fmt.Errorf("no %q bead under the epic yet", sweepTitlePrefix)
		}
		for _, is := range sweepLeaves(all) {
			out.Leaves = append(out.Leaves, is.ID)
		}
		return out, nil
	})
	sweepWire.Observes(bd.ListByLabel("sp:{epicId}"))
	offer := wf.NewCompute[RoastOffer](d, func(c wf.Ctx) (offerOut, error) {
		if wf.OptionsOf(c, opts).SkipPlanRoast {
			return offerOut{Skip: true, SkippedToken: string(PhaseRoastDesign) + " (skipped)"}, nil
		}
		return offerOut{}, nil
	})

	// S2. The design roast: a Sub over super-roast. The cap is the budget on
	// DesignRoast's visits.
	var designRoast *wf.Sub[DesignRoast, RoastInput, RoastResult]
	var fixClaims *wf.Compute[DesignFixClaims, Ledger]
	var fix *wf.Agent[Fix, fixOut] // the local fix pass, defined below; its settled keys feed the next round
	designRoast = wf.NewSub[DesignRoast](d, roastChild, func(c wf.Ctx) RoastInput {
		in := wf.InputOf[DesignInput](c)
		// A successor numbers its rounds after the carried ones (RoundBase,
		// spw-666), so no round file of the chain is reused; its first
		// round's prior is the carried round's report.
		prior := wf.ChildResult(c, designRoast).Report
		if prior.Path == "" && in.CarriedReport != "" {
			prior = wf.Ref[RoastReport]{Path: in.CarriedReport}
		}
		ledger := wf.ComputedOf(c, fixClaims)
		disposition := wf.ChildResult(c, designRoast).Disposition.resetForRedesign(c.Count(redesignsApplied))
		// Older journaled design rounds carried locations only. Upgrade
		// spellings that still identify one ledger entry and keep the rest open.
		disposition.DeferredIDs = dedupeKeys(disposition.DeferredIDs, (fixOut{Deferred: disposition.Deferred}).settlement(ledger).DeferredIDs)
		disposition.Deferred = nil
		return RoastInput{
			Mode:      ModeDesign,
			Source:    SourceDesignRoast,
			Head:      "HEAD", // pre-flight resolves it; a design roast has no PR head
			Target:    wf.RefOf(c, spec),
			Iteration: in.RoundBase + c.Count(roastDesignRound),
			Cap:       designRoastCap(in.RoundBase+c.Count(roastDesignRound), designDepth(c), func() int { done, _ := schedule(c); return done }()),
			EpicID:    epicIDOf(c),
			Prior:     prior,
			Run:       in.Run,
			Options:   in.Options,
			// The earlier rounds' record plus the latest fix pass's settled
			// keys; re-merging an older pass's keys is a no-op.
			Disposition: disposition.merge(wf.OutputOf(c, fix).settlement(ledger)),
		}
	})

	// The round just ended, as the scripts' arguments: the reports of every
	// round so far (the ledger is rebuilt from all of them), the latest report
	// whose keys step-back-check reads, and the round the paths carry.
	reportFilename := regexp.MustCompile(`^[A-Za-z0-9_.@+:=-]+$`)
	var reportsArg *wf.Compute[ReportsArg, reportsOut]
	reportsArg = wf.NewCompute[ReportsArg](d, func(c wf.Ctx) (reportsOut, error) {
		round := wf.InputOf[DesignInput](c).RoundBase + c.Count(roastDesignRound)
		path := wf.ChildResult(c, designRoast).Report.Path
		filename := filepath.Base(path)
		if !reportFilename.MatchString(filename) {
			path = ""
		}
		out := reportsOut{Round: round, Mode: "design", ReportPath: wf.PathTemplate(path), ReportJSONPath: wf.PathTemplate(roastReportJSONPathOf(path)),
			RoundKind: roundKindOrdinary}
		if done, last := schedule(c); fixDepthOf(c, depthP).StepBackForced(done, last) {
			out.RoundKind = roundKindForced
		}
		prefix := fmt.Sprintf("%d=", round)
		for _, p := range wf.ComputedOf(c, reportsArg).Pairs {
			if !strings.HasPrefix(p, prefix) {
				out.Pairs = append(out.Pairs, p)
			}
		}
		if path != "" {
			out.Pairs = append(out.Pairs, prefix+filename)
		}
		flags := make([]string, len(out.Pairs))
		for i, p := range out.Pairs {
			flags[i] = "--report " + p
		}
		out.Reports = strings.Join(flags, " ")
		return out, nil
	})
	// The round's keys are read from the roast report's typed result, never from
	// the rendered markdown.
	roastJSON := shell.Observe(shell.Run("cat", inRecords(strings.ReplaceAll(RoastReportJSONPath, "{mode}", "design"))))
	stepDoneLedger := ledgerObservation()
	keysCall := wf.NewCompute[StepKeys](d, func(c wf.Ctx) (topKeysOut, error) {
		r, err := wf.Observed(c, roastJSON)
		if err != nil || r.Exit != 0 {
			return topKeysOut{}, nil
		}
		rep, err := parseRoastReportJSON(r.Stdout)
		if err != nil || roastDegraded(rep) {
			return topKeysOut{}, nil
		}
		if wf.InputOf[DesignInput](c).Options.RequireObligation {
			l, err := observedLedger(c, stepDoneLedger)
			if err != nil {
				return topKeysOut{}, nil
			}
			rep = admittedRoastReport(rep, l)
		}
		items := roundList(wf.InputOf[DesignInput](c).RoundBase+c.Count(roastDesignRound), rep)
		return topKeysOut{Text: roundListText(items), Readable: true, Items: items}, nil
	}).Observes(roastJSON, stepDoneLedger)
	ledgerCall := InvokeStdin[StepLedger](d, designLedgerScript, "{reports}")
	ledger := wf.NewArtifact[FindingsLedger](ledgerCall.Cmd, "ledger", inRecords(designLedgerPath))
	step1 := wf.NewAgent[Step1, StepBackResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	stepBack := wf.NewArtifact[StepBackRecord](step1, "step-back", inRecords(designStepBackPath))
	stepCheck := Invoke[StepCheck](d, StepBackCheck,
		"--step-back", inRecords(designStepBackPath), "--ledger", inRecords(designLedgerPath))
	// StepTriggers reads the mechanical triggers off the ledger the round just
	// rebuilt, before the step-back seat runs: the breach test is the ledger's.
	triggersRead := ledgerTriggersRead(designLedgerPath)
	triggers := wf.NewCompute[StepTriggers](d, func(c wf.Ctx) (ledgerTriggers, error) {
		return observedLedgerTriggers(c, triggersRead, c.Count(roastDesignRound)+1)
	}).Observes(triggersRead)
	// StepSelect: a round with no live Blocking or Should-fix design
	// entry skips the seat (step_skip.go); a round with one dispatches it.
	selectLedger := ledgerObservation()
	stepSelect := wf.NewCompute[StepSelect](d, func(c wf.Ctx) (stepSelection, error) {
		in := wf.InputOf[DesignInput](c)
		round := in.RoundBase + c.Count(roastDesignRound)
		r, err := wf.Observed(c, roastJSON)
		if err != nil || r.Exit != 0 {
			return stepSelection{Round: round, Skip: stepSkipNone}, nil
		}
		rep, err := parseRoastReportJSON(r.Stdout)
		if err != nil || roastDegraded(rep) {
			return stepSelection{Round: round, Skip: stepSkipNone}, nil
		}
		l, err := knownLedger(c, selectLedger)
		if err != nil {
			return stepSelection{}, err
		}
		if l != nil {
			l.requireObligation = in.Options.RequireObligation
		}
		return selectStepBack(round, reportAboveNit(rep), l, OwnerDesign), nil
	}).Observes(roastJSON, selectLedger)
	stepDoneHead := git.Head("{integrationWorktree}")
	designDone := func(c wf.Ctx, result StepBackResult) bool {
		return wf.InputOf[DesignInput](c).Options.RequireObligation && observedProductDone(c, result, stepDoneLedger, scopeSpec, stepDoneHead, OwnerDesign)
	}
	branch := wf.NewCompute[StepBranch](d, func(c wf.Ctx) (stepBranchKind, error) {
		if c.Count(stepBackValid) == c.Count(stepBackRecords) && c.Count(stepBackValid) > 0 && designDone(c, roundStepBack(c, step1, stepBackSkipped, stepBackAgentWrites)) {
			return branchProductDone, nil
		}
		out := freshStepBack(stepBackOutOf(roundStepBack(c, step1, stepBackSkipped, stepBackAgentWrites), wf.ComputedOf(c, triggers).in(c.Count(roastDesignRound)+1)), c.Count(stepBackValid))
		switch {
		case out.Thrash:
			return branchThrash, nil
		case out.Decision == "redesign" && func() bool { done, last := schedule(c); return fixDepthOf(c, depthP).StepBackAllowed(done, last) }():
			return branchRedesign, nil
		}
		return branchLocal, nil
	}).Observes(stepDoneLedger, stepDoneHead, scopeSpec)
	fix = wf.NewAgent[Fix, fixOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	// Propose, cross-check, then apply (fix-loop-depth §2; crosscheck.go):
	// every fix round, the ledger exit's route-backs included, plans first.
	propose := wf.NewAgent[FixPropose, fixPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	// The checks read the design ledger by path.
	planLedger := ledgerObservation()
	crossCheck := wf.NewAgent[FixCrossCheck, crossCheckOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	conflictRoutes := wf.NewEnum(d, "fix-conflicts", conflictApply, conflictStepBack, conflictImpasse)
	var impasse *wf.Compute[FixImpasse, fixImpasseOut]
	conflicts := wf.NewCompute[FixConflicts](d, func(c wf.Ctx) (conflictRoute, error) {
		cur := wf.OutputOf(c, crossCheck).Conflicts
		if len(cur) == 0 {
			return conflictApply, nil
		}
		// A qualifying repeat is an impasse before any step-back is
		// considered (7da97693 review): the impasse escalates it and sets
		// the round's other conflicts aside.
		prev := wf.ComputedOf(c, impasse)
		if done, last := schedule(c); len(impasseRepeats(cur, prev.Refused, prev.Round, done+1, last > 0)) > 0 {
			return conflictImpasse, nil
		}
		// An early step-back counts as the cycle's (designStepBackCycle), so
		// it is taken only while the cycle has one left and scope is not
		// frozen; otherwise the conflict is an impasse.
		if done, last := schedule(c); fixDepthOf(c, depthP).StepBackAllowed(done, last) && c.Count(scopeFreezePass) == 0 {
			return conflictStepBack, nil
		}
		return conflictImpasse, nil
	})
	impasseLedger := ledgerObservation()
	impasse = wf.NewCompute[FixImpasse](d, func(c wf.Ctx) (fixImpasseOut, error) {
		lr, err := wf.Observed(c, impasseLedger)
		if err != nil {
			return fixImpasseOut{}, err
		}
		l, err := Parse(lr.Stdout)
		if err != nil {
			return fixImpasseOut{}, err
		}
		// Only the same refusal, repeated in consecutive fix rounds after a
		// step-back, is an impasse (fix-loop-depth §5, as the code loop); the
		// rest is set aside for the round.
		cur := wf.OutputOf(c, crossCheck).Conflicts
		prev := wf.ComputedOf(c, impasse)
		done, last := schedule(c)
		esc, aside := impasseSplit(cur, prev.Refused, prev.Round, done+1, last > 0)
		l, plan := fixImpasse(l, wf.OutputOf(c, propose), esc)
		return fixImpasseOut{Ledger: l, Plan: dropFixes(plan, aside), Round: done + 1, Refused: cur}, nil
	}).Observes(impasseLedger)
	conflictSB := wf.NewAgent[ConflictStepBack, StepBackResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	conflictCheck := Invoke[ConflictStepCheck](d, StepBackCheck,
		"--step-back", inRecords(designStepBackPath), "--ledger", inRecords(designLedgerPath))
	conflictBranch := wf.NewCompute[ConflictBranch](d, func(c wf.Ctx) (stepBranchKind, error) {
		r := wf.OutputOf(c, conflictSB)
		if designDone(c, r) {
			return branchProductDone, nil
		}
		if r.Decision == "redesign" {
			return branchRedesign, nil
		}
		return branchLocal, nil
	}).Observes(stepDoneLedger, stepDoneHead, scopeSpec)

	// The redesign cycle (S5.D): the same Def the code loop uses, run with
	// LoopDesign. Cycle is the number of cycles started, counted on the edge in.
	amend := wf.NewSub[Amend](d, buildRedesign(roastChild, scopeMode...), func(c wf.Ctx) RedesignInput {
		in := wf.InputOf[DesignInput](c)
		return RedesignInput{
			Loop:                LoopDesign,
			Cycle:               c.Count(redesignCyclesDesign),
			Round:               in.RoundBase + c.Count(roastDesignRound),
			RoundBase:           in.RoundBase,
			EpicID:              epicIDOf(c),
			Spec:                wf.RefOf(c, spec),
			Findings:            wf.RefOf(c, ledger),
			Run:                 in.Run,
			Options:             in.Options,
			IntegrationWorktree: in.IntegrationWorktree,
		}
	})

	exit := wf.NewCompute[RoastExit](d, func(c wf.Ctx) (roastExitKind, error) {
		// The redesign's result outlives its round: a thrash is this exit's
		// cause only until a later roast round is capped. The capped round is
		// the spent schedule, which parks in every mode and asks nobody.
		switch {
		case wf.ChildResult(c, amend).Outcome == Thrash && wf.ChildResult(c, designRoast).Verdict != Capped:
			return exitThrash, nil
		case wf.ChildResult(c, designRoast).Verdict == Converged, wf.ChildResult(c, designRoast).Blocking == 0:
			return exitClear, nil
		}
		return exitCapped, nil
	})
	// RoastExitRound stands on every way from the roast to RoastExit, and so
	// on every way into the fix steps that does not pass ReportsArg (the
	// roast's converged, capped and visit-cap edges). It stores the {round}
	// those steps bind, so each of them has a producer behind it on every
	// path: the engine's adoption check requires that of a run adopted onto a
	// changed definition before its first round (spw-v3z). For a run that
	// has a round it repeats the value already bound.
	exitRound := wf.NewCompute[RoastExitRound](d, func(c wf.Ctx) (roastRoundOut, error) {
		if r := wf.ComputedOf(c, reportsArg); r.Mode != "" {
			return roastRoundOut{Round: r.Round}, nil
		}
		if r := wf.ComputedOf(c, covRound); r.Round > 0 {
			return roastRoundOut{Round: r.Round}, nil
		}
		return roastRoundOut{Round: wf.InputOf[DesignInput](c).RoundBase + c.Count(roastDesignRound)}, nil
	})
	exitRound.ThenTo(exit, "round named: the roast exit")
	capped := wf.NewGate[CappedGate, cappedAnswer](d,
		"The design roast loop is thrashing (another round cannot help): stop for review, or park and proceed?", cappeds, wf.PolicyAnswerable)

	graph := Invoke[GraphPass](d, GraphShape, "{epicId}")
	graphShapeOut := shell.Observe(shell.Run(append(slices.Clone(GraphShape.Argv), "{epicId}")...).In("{workdir}"))
	graphBrief := wf.NewCompute[GraphBrief](d, func(c wf.Ctx) (graphBriefOut, error) {
		r, err := wf.Observed(c, graphShapeOut)
		return graphBriefOut{GraphShape: r.Stdout}, err
	}).Observes(graphShapeOut)
	judge := wf.NewAgent[GraphJudge, graphProposal](d).Dispatch(wf.ModelTier(wf.TierStrong))
	ready := wf.NewCompute[DesignReadyState](d, func(c wf.Ctx) (bool, error) {
		o := wf.OptionsOf(c, opts)
		return o.PlanOneShot && !o.Autonomous, nil
	})

	// Terminals.
	tReady := wf.NewTerminal[DesignReady](d, wf.Success)
	tReview := wf.NewTerminal[DesignReview](d, wf.Success)
	tCapped := wf.NewTerminal[DesignCappedBlocking](d, wf.Stopped)
	tStopped := wf.NewTerminal[DesignStopped](d, wf.Stopped)
	baselineStopped := wf.NewTerminal[DesignBaselineStopped](d, wf.Stopped)
	// auto reports an autonomous run: a spent step's Spent state goes on only
	// then (design_spent.go).
	auto := func(c wf.Ctx) bool { return wf.OptionsOf(c, opts).Autonomous }
	// A failed (or unavailable) edge effect, or a blocked step with no route of
	// its own, stops the design.
	d.OnFailure(wf.Blocked, tStopped)
	// No design gate ends the run on a refusal (design owner's ruling on eval
	// run r2-sol): a repair that cannot make the tree sound returns its gate
	// lines to the level's fix round, or records them as a gap in the root's
	// promotion ledger and the design proceeds.
	rootGate := newGateRoute(d, "root", promoLedgerPath, "gateLedgerEntries", tStopped)
	rootGate.RequireObligation = func(c wf.Ctx) bool { return wf.InputOf[DesignInput](c).Options.RequireObligation }
	designScope := designGraphScope{
		VerifyBaseline: scopeEnabled,
		Enabled:        func(c wf.Ctx) bool { return scopeEnabled },
		PersonRequest:  func(c wf.Ctx) string { return scopeRequest(c) },
		Worktree:       "{integrationWorktree}",
		Reads:          []wf.Reader{scopeSpec},
		Baseline: func(c wf.Ctx) []ScopeGradeBaseline {
			raw, err := wf.Observed(c, scopeSpec)
			if err != nil || raw.Exit != 0 {
				return nil
			}
			return scopeGradeBaselineIndex(raw.Stdout, scopeRequest(c))
		},
		ValidatePlan: func(c wf.Ctx, p designGraphPlan, current gateTree) error {
			if c.Count(scopeFreezePass) == 0 && c.Count(scopeFlat) == 0 {
				return nil
			}
			beads := designGraphBeads(current)
			for _, op := range p.Ops {
				if op.Kind == "create-task" || op.Kind == "update-task" &&
					(op.Parent != beads[op.ID].Parent ||
						structuralKind(beads[op.ID]) != structuralKind(gateBead{Title: op.Item.Title, Labels: beads[op.ID].Labels})) {
					return fmt.Errorf("frozen decomposition cannot add, move or relabel material task %s", op.ID)
				}
			}
			return nil
		},
		AllowScope: func(c wf.Ctx, tree gateTree) error {
			return cursorHoldRefusal(tree, c.Count(scopeFreezePass) > 0 || c.Count(scopeFlat) > 0)
		},
	}
	rootGate.Scope = designScope
	routeGates(d, rootGate) // the ledger exit's gates too
	for _, t := range []wf.State{tReady, tReview, tCapped} {
		wf.Consumes(t, spec, epic, ledger)
	}
	result := func(o DesignOutcome) func(wf.Ctx) DesignResult {
		return func(c wf.Ctx) DesignResult {
			r := DesignResult{Outcome: o, EpicID: epicIDOf(c),
				Spec: wf.RefOf(c, spec), Epic: wf.RefOf(c, epic), Ledger: wf.RefOf(c, ledger)}

			return r
		}
	}
	wf.Yield(tReady, result(DesignReadyOutcome))
	wf.Yield(tReview, result(DesignReviewOutcome))
	wf.Yield(tCapped, result(DesignCappedBlockingOutcome))
	// Stopped is reached before the spec, the epic or any ledger may exist: the
	// refs are then empty.
	wf.Yield(tStopped, result(DesignStoppedOutcome))
	wf.Yield(baselineStopped, result(DesignStoppedOutcome))

	// Site 1 of the findings contract (spec I3): the Design -> Code exit, on the
	// done route before the graph pass. The spec fixer is its fixer, handed the
	// design work items; its budget is the design roast's, 3 +
	// redesignCycles.design. DesignFixItems writes the open design entries as
	// work items before an own-round fix; DesignFixClaims records the fixer's
	// claims, hand-offs and classed deferrals (writer 3) before the re-roast.
	designBeads := bd.ListByLabel("sp:{epicId}")
	requireDesignObligation := func(c wf.Ctx) bool { return wf.InputOf[DesignInput](c).Options.RequireObligation }
	designExit := ledgerExit(d, LedgerExitInputs{
		RequireObligation: requireDesignObligation,
		Owner:             OwnerDesign,
		Site:              func(wf.Ctx) string { return "design" },
		FixBatch: func(c wf.Ctx, _ Ledger) *ledgerFixBatch {
			if c.Count(redesignsApplied) > 0 {
				return &ledgerFixBatch{Closed: true}
			}
			return nil
		},
		// A route-back is worth an attempt only while the depth schedule has a
		// fix round left: every spec-fixer dispatch is then followed by a
		// judging round. With the rounds spent the exit parks.
		Budget: func(c wf.Ctx) int {
			if scheduleStep(c) == fixPark {
				return 0
			}
			return maxFixRounds
		},
		// With the schedule spent the open design findings are parked, never
		// offered to FindingDecision (fix-loop-depth §5, user ruling 2026-11-18).
		Spent: func(c wf.Ctx) (int, bool) {
			return wf.InputOf[DesignInput](c).RoundBase + c.Count(roastDesignRound), scheduleStep(c) == fixPark
		},
		Fixer: propose, Onward: graph.Cmd, Restart: tStopped,
		// Budget's ceiling: every fixer dispatch is a fix round of the schedule.
		FixerVisits: ptr(wf.Const(maxFixRounds)),
		EpicBeads:   designBeads, Head: git.RevParse("{integrationWorktree}", "HEAD"),
		Epic: epicIDOf, Autonomous: autonomous,
		Parked: func(c wf.Ctx) bool { return wf.OptionsOf(c, opts).Autonomous },
	})
	designLedger := ledgerObservation()
	fixItems := wf.NewCompute[DesignFixItems](d, func(c wf.Ctx) (string, error) {
		lr, err := wf.Observed(c, designLedger)
		if err != nil {
			return "", err
		}
		l, err := Parse(lr.Stdout)
		if err != nil {
			return "", err
		}
		l.requireObligation = requireDesignObligation(c)
		return WorkItems(l.OpenSet(OwnerDesign)), nil
	})
	fixItems.Observes(designLedger)
	fixItems.Retry(wf.Attempts(1, fixItems.To(tStopped, "DesignFixItems failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, fixItems.To(tStopped, "ledger unavailable: stop")))
	fixItemsBase := fixItems.To(propose, "work items written")
	fixItems.Route(func(items string, _ wf.Ctx) wf.Edge[DesignFixItems] {
		return fixItemsBase.With(coverageFileEffect(wf.KeyWith("ledger-work", "design-fix", wf.Template("{round}")), inRecords(LedgerWorkItemsPath), items))
	}, fixItemsBase.With(coverageFileEffect(wf.KeyWith("ledger-work", "design-fix", wf.Template("{round}")), inRecords(LedgerWorkItemsPath), "{items}")))
	fixClaims = wf.NewCompute[DesignFixClaims](d, func(c wf.Ctx) (Ledger, error) {
		lr, err := wf.Observed(c, designLedger)
		if err != nil {
			return Ledger{}, err
		}
		l, err := Parse(lr.Stdout)
		if err != nil {
			return Ledger{}, err
		}
		return designFixLedger(l, wf.OutputOf(c, fix)), nil
	})
	fixClaims.Observes(designLedger)
	fixClaims.Retry(wf.Attempts(1, fixClaims.To(tStopped, "DesignFixClaims failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, fixClaims.To(tStopped, "ledger unavailable: stop")).
		// The edge it takes writes the ledger, not the tracker: its declared
		// candidate files the fix beads only for render and hash
		// (declaredOnlyWriters), so a failure here is the ledger file's.
		OnClass(wf.Blocked, fixClaims.To(tStopped, "ledger write failed: make the run's records dir writable, then resume").Ends(endsEnvironment)))

	// ------------------------------------------------ S1: spec and tree
	// LaunchRoot reads bd: an unavailable read stops the run (the tracker is
	// unreachable) after the ReadyProbe backoff.
	launchRoot.Retry(wf.Attempts(3, launchRoot.To(tStopped, "LaunchRoot failed x3")).
		OnClassBackoff(wf.Unavailable, launchRoot.To(tStopped, "bd show unavailable after backoff: stop"),
			30*time.Second, time.Minute, 2*time.Minute))
	wf.RouteValue(launch, handedIn,
		wf.On(true, launch.To(launchRoot, "handed-in root: check it is closable")),
		wf.On(false, launch.To(source, "fresh run: prepare the frozen launch goal")),
	)
	wf.RouteValue(launchRoot, closable,
		wf.On(true, launchRoot.To(source, "root closable: prepare the frozen launch goal")),
		wf.On(false, launchRoot.To(tStopped, "handed-in root is not closable by this run: stop").Ends(endsBadInput)),
	)

	writeSource := source.To(brainstorm, "frozen launch source prepared")
	source.Route(func(_ baselineSourceInput, c wf.Ctx) wf.Edge[PrepareBaselineSource] {
		goal := wf.InputOf[DesignInput](c).Goal
		return writeSource.With(writeBaselineSource(base64.StdEncoding.EncodeToString([]byte(goal))))
	}, writeSource.With(writeBaselineSource("{encodedSource}")))
	source.Retry(wf.Attempts(1, source.To(baselineStopped, "PrepareBaselineSource: launch text must be UTF-8 and at most 262144 bytes; see the actual input size in the journal").Ends(baselineStopReason)).
		OnClass(wf.Blocked, source.To(baselineStopped, "PrepareBaselineSource: could not publish records/baseline-source-v1/<source-sha256>.txt; see the exact path in the journal").Ends(baselineStopReason)))

	brainstorm.Spec(tieredPromptFile(stateOf(d, "RootBrainstorm"), SkillPrompt("super-design/root-brainstorm-prompt.md"), spec,
		wf.As("BASELINE_INPUT", wf.Out(source)), wf.Bound("BASELINE_RECORDS", inRecords("baseline-source-v1")),
		wf.ShellBound("SUPER", measurementExecutable), // [SUPER] baseline-source-v1 ...
		wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)), wf.Bound("REPO_ROOT", "{workspace}/{integrationWorktree}"), networkInput),
		wf.Attempts(2, brainstorm.To(baselineStopped, "baseline submission attempts exhausted: see the RootBrainstorm journal diagnostic and records/baseline-source-v1").Ends(baselineStopReason)).NoRecovery().
			OnClass(wf.Unavailable, brainstorm.To(baselineStopped, "baseline source or spec could not be read: see the RootBrainstorm journal diagnostic and records/baseline-source-v1").Ends(baselineStopReason)).
			OnClass(wf.Blocked, brainstorm.To(baselineStopped, "could not deliver the checked baseline spec: see the RootBrainstorm journal diagnostic and records/baseline-source-v1").Ends(baselineStopReason)),
		baselineSourceCheck())
	keyabs.Spec(tieredPromptFile(stateOf(d, "KeyAbs"), SkillPrompt("super-design/key-abstractions-prompt.md")),
		wf.Attempts(2, keyabs.To(tStopped, "key abstractions failed twice")),
		legacyKeyAbsCheck())

	// A failed commit or bd call on a design edge stops the edge, and the
	// definition's Blocked default stops the design rather than letting the next
	// state work over a tree that is not there.
	type DecomposeBaseline struct{}
	decomposeBaseline := trackerBaselineOf[DecomposeBaseline](d, func(c wf.Ctx) string {
		in := wf.InputOf[DesignInput](c)
		if !in.Options.RequireObligation {
			return ""
		}
		return in.EpicID
	}, "{epic}")
	decomposeBaseline.ThenTo(decompose, "decomposition baseline read")
	decomposeBaseline.Retry(wf.Attempts(1, decomposeBaseline.To(tStopped, "cannot read the existing tree before decomposition")))
	// The title is the slug (bd caps titles at 500 characters). Decompose
	// labels the resulting epic and reports its ID for subsequent states.
	createRoot := bd.Create(bd.IssueKey("design-root", "{slug}"), bd.Issue{Title: "{slug}", Description: "{goal}", Type: "epic"})
	existingRoot := func(c wf.Ctx) bool {
		in := wf.InputOf[DesignInput](c)
		return in.Options.RequireObligation && in.EpicID != ""
	}
	fresh := brainstorm.To(decompose, "spec committed: decompose").With(createRoot)
	freshExisting := brainstorm.To(decomposeBaseline, "spec committed: read the existing root").With(createRoot)
	legacyEntry := brainstorm.To(keyabs, "spec committed").Unreachable(legacyKeyAbsEntry)
	type VerifyBaselineDelivery struct{}
	delivery := baselineDeliveryObservation()
	verifyBaseline := wf.NewCompute[VerifyBaselineDelivery](d, func(c wf.Ctx) (bool, error) {
		return checkedBaselineDelivery(c, wf.OutputOf(c, brainstorm), delivery)
	}).Observes(delivery)
	verifyBaseline.Retry(wf.Attempts(1, verifyBaseline.To(baselineStopped, "VerifyBaselineDelivery: checked spec or identity missing or changed; see records/baseline-source-v1/accepted.json and journal").Ends(baselineStopReason)).
		OnClass(wf.Unavailable, verifyBaseline.To(baselineStopped, "VerifyBaselineDelivery: cannot read records/baseline-source-v1/accepted.json and its named spec").Ends(baselineStopReason)))
	verified := verifyBaseline.To(decompose, "checked snapshot verified: decompose")
	verifiedExisting := verifyBaseline.To(decomposeBaseline, "checked snapshot verified: read the existing root")
	verifyBaseline.Route(func(_ bool, c wf.Ctx) wf.Edge[VerifyBaselineDelivery] {
		if existingRoot(c) {
			return verifiedExisting
		}
		return verified
	}, verified, verifiedExisting)
	rootTitle := wf.Template("{slug}")
	rootDescription := wf.Template("{baselineRootDescription}")
	createBoundedRoot := bd.Create(wf.KeyWith("bd", "design-root", rootTitle), bd.Issue{
		Title: rootTitle.Raw(), Description: rootDescription.Raw(), Type: "epic",
	}).WithTemplateArg(rootTitle, "issue", "Title").WithTemplateArg(rootDescription, "issue", "Description")
	frozenSpec := brainstorm.To(verifyBaseline, "checked spec committed: freeze it and file the root").With(freezeBaselineSpec(), createBoundedRoot)
	brainstorm.Route(func(out brainstormOut, c wf.Ctx) wf.Edge[RootBrainstorm] {
		if out.BaselineCommit != "" {
			return frozenSpec
		}
		if existingRoot(c) {
			return freshExisting
		}
		return fresh
	}, fresh, freshExisting, legacyEntry, frozenSpec)

	afterLegacy := keyabs.To(decompose, "retired key abstractions: decompose").Unreachable(legacyKeyAbsEntry).With(createRoot)
	afterLegacyExisting := keyabs.To(decomposeBaseline, "retired key abstractions: read the existing root").Unreachable(legacyKeyAbsEntry).With(createRoot)
	keyabs.Route(func(_ keyAbsOut, c wf.Ctx) wf.Edge[KeyAbs] {
		if existingRoot(c) {
			return afterLegacyExisting
		}
		return afterLegacy
	}, afterLegacy, afterLegacyExisting)

	// DECOMPOSE: every bead carries the flag triple (invariant 2); every
	// blocking edge carries its blocked-by reason line (invariant 3).
	decomposeInputs := []wf.Input{wf.As("DESIGN_PARAMETERS", wf.Out(source)),
		leafFilesInput, leafCriteriaInput, leafInterfacesInput,
		wf.ObservedAs("SPEC_FILE_PATH", delivery, func(result shell.Result) (string, error) {
			checked, err := parseBaselineDelivery(result)
			return checked.Path, err
		}), wf.Bound("ROOT_EPIC_TITLE", "{slug}"),
		wf.ShellBound("GRAPH_SHAPE_SCRIPT", "{assets}/super-design/scripts/graph-shape"), // bash [GRAPH_SHAPE_SCRIPT] ...
		wf.Bound("EDGE_RULES_PATH", "{assets}/super-design/edge-rules.md"), networkInput, environmentInput, scopeGraderInput(scopeEnabled)}
	decompose.Spec(tieredPromptFile(stateOf(d, "Decompose"), SkillPrompt("super-design/decompose-prompt.md"), decomposeInputs...),
		wf.Attempts(2, decompose.To(tStopped, "decomposition failed twice")).
			OnClass(wf.Unavailable, decompose.To(baselineStopped, "Decompose: checked spec unavailable; see records/baseline-source-v1/accepted.json").Ends(baselineStopReason)).
			OnClass(wf.Blocked, decompose.To(baselineStopped, "Decompose: could not read checked spec or file the tree; see the journal").Ends(baselineStopReason)),
		// The graph gate reads the filed tree back (graphgate.go): the
		// ownership closure, the order of producers and consumers, the
		// environment's needs, and that the typed items match their beads.
		// Every later {epicId} binds the reported id (or the handed-in root):
		// an empty one is refused here, where the agent can still answer it,
		// not left to halt the first edge that binds it (fuzz, wf-sim-driver).
		wf.Checkf("decompose-epic-id", func(p designPlan, c wf.Ctx) error {
			if strings.TrimSpace(p.EpicID) == "" {
				return fmt.Errorf("epicId is empty: report the id of the root epic (the one you filed, or the handed-in root) and resubmit")
			}
			return nil
		}).Accepts(designPlan{EpicID: "example-root"}).Refuses(designPlan{}, "epicId is empty: report the id of the root epic (the one you filed, or the handed-in root) and resubmit"),
		// The epic is the reported one: an empty id is refused above, and the
		// gate reads nothing for it (a "{epicId}" fallback would halt the run
		// binding it, before any check could refuse the answer).
		decompositionSizeCheck(func(p designPlan) string { return strings.TrimSpace(p.EpicID) }),
		graphGateCheck(func(p designPlan) string { return strings.TrimSpace(p.EpicID) }, func(p designPlan, _ wf.Ctx) []WorkItem { return p.Items }, admittedDecomposeExample(),
			trackerAdmission(
				func(p designPlan) ([]WorkItem, []graphEdge) { return p.Items, p.Edges },
				func(c wf.Ctx) bool { return wf.InputOf[DesignInput](c).Options.RequireObligation },
				func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, decomposeBaseline) },
				func(p designPlan, _ wf.Ctx) string { return p.EpicID })))
	// The agent files the tree through bd (the prompt says how), so the edge that
	// runs carries no per-item effects. The declared candidate keeps the typed
	// per-bead shape for render, hash and the invariants: a Route closure's
	// identity is the underlying edge, so the base edge matches it.
	promoDump := treeDumpEffect(wf.KeyOf("tree-dump", "promo", "{epicId}"), "{epicId}")
	decomposeBase := decompose.To(promo, "tree filed").With(promoDump)
	decomposeDeclared := decomposeBase.With(
		bd.Create(bd.IssueKey("sp:{epicId}", "{work.title}"), designIssueIn("{epicId}", "{work.title}", "{work.description}", "sp:{epicId}")),
		bd.DepAdd(wf.KeyOf("design", "dep", "{work.title}", "{blocker.title}"),
			"{work.id}", "{blocker.id}", "blocked-by {blocker.id}: consumes {work.consumes}"))
	// The tree is filed: the first fix loop starts, so run.md records the
	// run's depth here.
	decompose.Route(func(_ designPlan, c wf.Ctx) wf.Edge[Decompose] { return decomposeBase.With(depthRecord(c, depthP)) },
		decomposeDeclared.With(setRunField(wf.KeyOf("run-depth", "{slug}"), "depth", "{depthRecord}")))

	// PROMO_REVIEW: ISSUES are fixed and re-reviewed; promotion happens only
	// when the verdicts settle complete (D2 §3 gates). A review that cannot
	// be had (blocked, or failed twice) promotes nothing: an autonomous run
	// records the gap and goes on with the tree as decomposed.
	promoSpent := newStepSpent[PromoReviewSpent](d, "PromoReview", rootGate, auto, handBackSpent, func(wf.Ctx) string {
		return "the root's children were not reviewed for promotion, so none was promoted and the tree goes on as decomposed"
	})
	promo.Spec(tieredPromptFile(stateOf(d, "PromoReview"), SkillPrompt("super-design/promotion-reviewer-prompt.md"), wf.ChildInput(), spec, leafFilesInput, leafCriteriaInput, leafInterfacesInput,
		wf.Bound("spec name", "{slug}-design"), wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)),
		wf.Bound("for each child task", "the children of {epicId} in "+inRecords(treeDumpPath)),
		wf.Bound("chain of ## Goal sections", "the root spec's ## Goal: this level is the root"),
		wf.Bound("specs of already-designed siblings", "none — this is the first child")),
		spentRetry(promo.To, promoSpent.State(), "promotion review failed twice", "promotion review blocked: nothing is promoted, the gap recorded"), promotionStatusCheck, promotionGateCheckWithLimits("{epicId}", limitsOf))
	// The repair's check reads its own previous output, so the variable is
	// declared before the state it holds.
	// PromoStopWrite parks a review's findings (below).
	promoStop := wf.NewCompute[PromoStopWrite](d, func(c wf.Ctx) (promoStopOut, error) {
		return promoStopOut{Issues: wf.OutputOf(c, promo).requiredIssues(wf.InputOf[DesignInput](c).Options.RequireObligation)}, nil
	})
	// A fix round's edge out dumps the tree (repairs and step-backs share the
	// round counter: a step-back is its cycle's third fix round); its review
	// was written into the promotion ledger on the way in (PromoRoundOpen).
	// A step-back's edge first records its plan and closes the children it
	// dropped, guarded (stepBackEffects); a repair closes nothing.
	fixRound := func(disposition string) (func(o designPlan, c wf.Ctx) []wf.Effect, []wf.Effect) {
		return func(o designPlan, c wf.Ctx) []wf.Effect {
			var effs []wf.Effect
			if disposition == ledgerSteppedBak {
				effs = stepBackEffects("root", epicIDOf(c), c.Count(promoRepairRound)+1, o)
			}
			epic := epicIDOf(c)
			return append(effs, treeDumpEffect(wf.KeyOf("tree-dump", "promo-repair", epic, fmt.Sprint(c.Count(promoRepairRound))), epic))
		}, append(stepBackDeclared(disposition, "root", "{epicId}"), treeDumpEffect(wf.KeyOf("tree-dump", "promo-repair", "{epicId}", "{round}"), "{epicId}"))
	}
	// The gate reads the whole tree, so a repair that reports only the
	// beads it changed is checked over every bead; its own items must
	// match their beads.
	var promoOpen *wf.Compute[PromoRoundOpen, promoRoundOut]
	repairBaseline := func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, promoOpen).Baseline }
	fixChecks := func() []wf.Check[designPlan] {
		return []wf.Check[designPlan]{decompositionSizeCheckMode(boundEpic[designPlan], designScope),
			graphGateCheckWithMode(graphGate, boundEpic[designPlan], admittedDecomposeExample(), designScope,
				trackerAdmission(
					func(p designPlan) ([]WorkItem, []graphEdge) { return p.Items, p.Edges }, requireDesignObligation,
					repairBaseline, func(_ designPlan, c wf.Ctx) string { return epicIDOf(c) }))}
	}
	// PromoRoundOpen records the review in the promotion ledger on its way
	// into the fix round, so the round always has the ledger it is told to
	// read, its own review's findings included (round-1119 r1-terra: the
	// first repair found no ledger and the run stopped).
	promoOpen = wf.NewCompute[PromoRoundOpen](d, func(c wf.Ctx) (promoRoundOut, error) {
		o := promoRoundOut{Issues: wf.OutputOf(c, promo).requiredIssues(requireDesignObligation(c)), StepBack: fixDepthOf(c, depthP).Step(c.Count(promoRepairRound)) == fixStepBack}
		if requireDesignObligation(c) || designScope.enabled(c) {
			t, err := readGateTree(c, promoTree)
			if err != nil {
				return promoRoundOut{}, err
			}
			if designScope.enabled(c) {
				o.Baseline = scopedTrackerBaseline(t)
			} else {
				o.Baseline = snapshotTracker(t)
			}
		}
		return o, nil
	}).Observes(promoTree)
	promoOpen.Retry(wf.Attempts(1, promoOpen.To(tStopped, "promotion repair baseline unavailable")).OnClass(wf.Unavailable, promoOpen.To(tStopped, "promotion repair baseline unavailable")))
	// A fix round whose writer is refused twice or reports blocked has spent
	// its round: PromoRepairSpent returns the gate lines the tree still
	// raises to the next round, or, with the rounds spent, records them as a
	// gap and parks the review's findings (PromoStopWrite), as exhaustion does.
	promoRoute := rootGate.withBack(promoOpen, func(c wf.Ctx) bool {
		return fixDepthOf(c, depthP).Step(c.Count(promoRepairRound)+1) != fixPark
	}, promoRepairRound.Inc()).withKeep()
	promoScope := newDesignPlanScope("{epicId}", designScope, tStopped, repairBaseline, epicIDOf, graphGate, requireDesignObligation)
	promoScope.Keep = promoRoute.Keep
	repairSpent := gateSpentState[PromoRepairSpent](graphGate, d, "{epicId}", promoRoute, promoStop, "PromoRepairSpent", func(c wf.Ctx, t gateTree) error {
		if !requireDesignObligation(c) {
			return nil
		}
		return checkTrackerAdmission(repairBaseline(c), t, epicIDOf(c), nil, nil)
	})
	var promoRepair *wf.Agent[PromoRepair, designPlan]
	repairDump, repairDeclared := fixRound(ledgerRepaired)
	promoRepair = repairState[PromoRepair](d, "PromoRepair", promo, repairSpent, promoRepairRound, decomposeInputs,
		promoScope,
		"Repair only the preceding promotion review ISSUES. Adopt all existing children of the root by title and spec; never duplicate a child or create a second sweep."+promoLedgerRead(promoLedgerPath)+gateLinesRead,
		"promotion repair failed twice", "promotion issues repaired: fresh review", repairDump, repairDeclared, fixChecks()...)
	// The forced step-back (fix-loop-depth §3, vision Q1): Decompose runs
	// again in step-back mode with the ledger and the original input, and the
	// level's tree is regenerated, not repaired.
	stepBackDump, stepBackDeclared := fixRound(ledgerSteppedBak)
	promoStepBack := repairState[PromoStepBack](d, "PromoStepBack", promo, repairSpent, promoRepairRound, decomposeInputs,
		promoScope,
		promoStepBackMode("the root", promoLedgerPath),
		"promotion step-back failed twice", "promotion step-back: fresh review", stepBackDump, stepBackDeclared, fixChecks()...)
	toApply := promo.To(apply, "verdicts settled")
	openRepair := promoOpen.To(promoRepair, "ISSUES: repair before fresh review")
	openStepBack := promoOpen.To(promoStepBack, "ISSUES at the cycle's step-back round: regenerate the decomposition")
	promoOpen.Route(func(o promoRoundOut, c wf.Ctx) wf.Edge[PromoRoundOpen] {
		if o.StepBack {
			return openStepBack.With(promoLedgerEffect("root", promoLedgerPath, c.Count(promoRepairRound)+1, ledgerSteppedBak, o.Issues))
		}
		return openRepair.With(promoLedgerEffect("root", promoLedgerPath, c.Count(promoRepairRound)+1, ledgerRepaired, o.Issues))
	}, openRepair.With(promoLedgerDeclared("root", promoLedgerPath)), openStepBack.With(promoLedgerDeclared("root", promoLedgerPath)))
	wf.MaxVisits(wf.Const(maxFixRounds), promoOpen.To(promoStop, promoIssuesParkedLabel))
	toOpen := promo.To(promoOpen, "ISSUES: record the review in the promotion ledger, then the fix round")
	toPark := promo.To(promoStop, promoIssuesParkedLabel)
	// The status is a typed enum: the case table below has no Otherwise, so an
	// off-spec value (ISSUES, empty, unknown) is refused by the engine and the
	// review retries; it never routes to ApplyPromo. The cases only validate the
	// status; the Route closure, which also sees the output's findings, picks the
	// edge (OutputOf is not this round's output inside a case route).
	onward := toApply
	addAdvisory := func(edge wf.Edge[PromoReview], o promoOut, c wf.Ctx) wf.Edge[PromoReview] {
		if rows := o.advisoryIssues(wf.InputOf[DesignInput](c).Options.RequireObligation); len(rows) != 0 {
			return edge.With(promoLedgerEffect("root", promoLedgerPath, c.Count(promoRepairRound)+1, "advisory", rows))
		}
		return edge
	}
	promo.Route(func(o promoOut, c wf.Ctx) wf.Edge[PromoReview] {
		if o.Status == promoComplete || len(o.requiredIssues(wf.InputOf[DesignInput](c).Options.RequireObligation)) == 0 && wf.InputOf[DesignInput](c).Options.RequireObligation {
			return addAdvisory(onward, o, c)
		}
		if fixDepthOf(c, depthP).Step(c.Count(promoRepairRound)) == fixPark {
			return addAdvisory(toPark, o, c)
		}
		return addAdvisory(toOpen, o, c)
	}, onward, toOpen, toPark,
		onward.With(promoLedgerDeclared("root", promoLedgerPath)),
		toOpen.With(promoLedgerDeclared("root", promoLedgerPath)),
		toPark.With(promoLedgerDeclared("root", promoLedgerPath)))

	// Exhaustion never stops the run (fix-loop-depth §5): PromoStopWrite
	// parks the last review's open findings in the ledger and the settled
	// verdicts are applied; the coverage check and the roasts see the parked
	// findings there. The visit caps are backstops far past any depth's
	// schedule, and they park too.
	parked := promoStop.To(apply, promoIssuesParkedLabel)
	promoStop.Route(func(o promoStopOut, c wf.Ctx) wf.Edge[PromoStopWrite] {
		return parked.With(promoLedgerEffect("root", promoLedgerPath, c.Count(promoRepairRound)+1, ledgerParked, o.Issues))
	}, parked.With(promoLedgerDeclared("root", promoLedgerPath)))
	wf.MaxVisits(wf.Const(maxFixRounds), promoRepair.To(promoStop, promoIssuesParkedLabel))
	wf.MaxVisits(wf.Const(MaxFixDepthCycles), promoStepBack.To(promoStop, promoIssuesParkedLabel))
	wf.MaxVisits(wf.Const(maxFixRounds+1), promo.To(promoStop, promoIssuesParkedLabel))

	// APPLY_PROMO: each promotion is `bd update <id> -t epic` plus the depth,
	// order and needs-design markers. bd has no typed update beyond status, so
	// these are keyed shell effects (idempotent: the same values are written).
	// The declared candidate keeps the template promotion for render and hash; the
	// route closure returns the same edge with one concrete promotion per child
	// the reviewer promoted (depth 1: the children of the root, in review order).
	// A gate refusal its repair cannot clear goes back to the level's fix
	// round with the gate lines, while the depth schedule has one left.
	applyChk := graphGateRouted[PromoGated, PromoGateRepair, PromoGateSpent](graphGate, d, "{epicId}", split, rootGate.withBack(promoOpen, func(c wf.Ctx) bool {
		return fixDepthOf(c, depthP).Step(c.Count(promoRepairRound)) != fixPark
	}))
	// The tree is the one the decomposition's own gate passed: with nothing
	// promoted it goes on to the top split, not through the promotion gate
	// (whose returns lead to a repair that reads a review).
	promoSpent.goesOn(split, "promotion review unavailable: nothing promoted, the gap recorded in the design ledger", nil)
	applyBase := apply.To(applyChk, "promotions applied")
	applyDeclared := applyBase.With(
		bd.SetMetadata(wf.KeyOf("promotion-size", "{id}", "{size}"), "{id}", map[string]string{metaSize: "{size}"}),
		shell.Effect(wf.KeyOf("promote", "{id}"), shell.Run("bd", "update", "{id}", "-t", "epic",
			"--set-metadata", "sp_depth={depth}", "--set-metadata", "sp_order={order}", "--add-label", "sp:needs-design").In(".")))
	apply.Retry(wf.Attempts(1, apply.To(tStopped, "promotions not applied")).
		OnClass(wf.Blocked, apply.To(trackerRepairRouted[ApplyPromoTrackerRefused, ApplyPromoTrackerRepair, ApplyPromoTrackerSpent](d, "{epicId}", apply, applyChk, rootGate), TrackerRefusedLabel)))
	apply.Route(func(o applyOut, c wf.Ctx) wf.Edge[ApplyPromo] {
		effs := sizeCorrectionEffects(o)
		for i, id := range o.Promoted {
			effs = append(effs, shell.Effect(wf.KeyOf("promote", id), shell.Run("bd", "update", id, "-t", "epic",
				"--set-metadata", "sp_depth=1", "--set-metadata", fmt.Sprintf("sp_order=%d", i+1), "--add-label", "sp:needs-design").In(".")))
		}
		if len(o.Withheld) > 0 {
			effs = append(effs, promoWithheldEffect("root", promoLedgerPath, c.Count(promoRepairRound)+1, o.Withheld))
		}
		return applyBase.With(effs...)
	}, applyDeclared, applyDeclared.With(promoWithheldDeclared("root", promoLedgerPath)))

	// TOP_SPLIT: asked in Mode A; applied in Mode B and when autonomous (a
	// recorded default, parked). Declining keeps the root flat, so there is
	// nothing to descend into.
	split.Answers(
		wf.On(splitApply, split.To(scopeStart, "apply the top split")),
		wf.On(splitDecline, split.To(scopeStart, "root kept flat: check scope").With(scopeFlat.Inc())),
	)
	d.SetPolicy(wf.Policy(
		wf.PolicyAnswer(orphanGate, scopeApply, autonomous).Park("verified ORPHAN: apply reviewer proposal; qualified request in design-scope-decisions.jsonl"),
		wf.PolicyAnswer(gapGate, scopePark, autonomous).Park("requirement unmet: exact baseline row in design-scope-decisions.jsonl"),
		wf.PolicyAnswer(split, splitApply, autonomous).Park("top split applied without asking"),
		wf.PolicyAnswer(split, splitApply, planOneShot),
		// Only a person stops a design at the CappedGate: an autonomous run
		// proceeds, and an attended run is asked. No rule answers stop.
		wf.PolicyAnswer(capped, cappedProceed, autonomous).Park("design roast thrashing; proceeding"),
		designExit.Policy,
	))

	// Every tree, including a flat or settled tree, passes the budget before
	// descent or coverage. A person owns every increase; no local hard cap
	// silently cancels an approved extension.
	cursorRecovery := wireCursorRecovery(d, cursor, cursorRead, limitsOf, func(c wf.Ctx) bool { return c.Count(scopeFreezePass) > 0 }, tStopped, rootGate)
	cursor.Retry(wf.Attempts(2, cursor.To(cursorRecovery, "descent cursor inconsistent: repair")).
		OnClass(wf.Blocked, cursor.To(cursorRecovery, "descent cursor blocked: repair")).
		OnClass(wf.Unavailable, cursor.To(cursorRecovery, "descent cursor unavailable: repair")))
	wf.Measure(cursor, "remaining finite work within the person-owned scope budget; any budget increase crosses Reserved ScopeExtension, and the graph gate refuses no-progress decomposition")
	cursor.ThenTo(admission, "check scope before descent or coverage")
	admit := admission.To(descend, "scope admitted: selected local S1")
	admitCoverage := admission.To(covRound, "scope admitted: tree settled")
	admitSweep := admission.To(sweep, "scope admitted: two coverage rounds spent")
	admitFinalReady := admission.To(tReady, "final scope admitted: design ready").Optional().When(wf.Not(planOneShot.And(wf.Not(autonomous))))
	admitFinalReview := admission.To(tReview, "final scope admitted: design review").When(planOneShot.And(wf.Not(autonomous)))
	admitFrozen := admission.To(frozen, "decomposition frozen: preserve current tree")
	fire := admission.To(scopeUsage, "scope budget exceeded: collect usage")
	writeCheckpoint := func(o scopeCheckpoint) wf.Effect {
		b, _ := json.Marshal(o)
		return shell.Effect(wf.KeyOf("scope-checkpoint", fmt.Sprint(o.Checkpoint)), shell.RunWith("bash", "-c", scopePresentScript, "checkpoint", effectRecordPath(scopeCheckpointPath)).WithStdin(base64.StdEncoding.EncodeToString(b)).InTemplate(wf.Template("{workdir}")))
	}
	startNext := scopeStart.To(cursor, "initial scope limits recorded")
	scopeStart.Route(func(o scopeLimits, _ wf.Ctx) wf.Edge[ScopeStart] {
		return startNext.With(scopeBudgetRecordEffect("scope-initial", "scope-initial", o))
	}, startNext.With(scopeBudgetRecordEffect("scope-initial", "scope-initial", scopeLimits{})))
	scopeStart.Retry(wf.Attempts(1, scopeStart.To(tStopped, "invalid scope limits")))
	// A leaf without a readable sp_size is a repair, never a stop and never a
	// person's hold (guard-audit ruling 8): ScopeSizeRepair declares each
	// size, the run writes them (over an unreadable value too), the graph
	// gate checks the tree and admission runs again. When two repairs leave
	// sizes missing, or the repair fails, ScopeSizeDefault writes a default
	// marked undeclared on each such leaf, records it as a gap, and
	// admission runs again.
	sizeAnswers := wf.NewEnum(d, "scope-size-hold-answer", scopeSizeRetry, scopeSizeStop)
	sizeHold := wf.NewGate[ScopeSizeHold, scopeSizeHoldAnswer](d, scopeSizeHoldQuestion, sizeAnswers, wf.Reserved)
	sizeRepair := wf.NewAgent[ScopeSizeRepair, scopeSizeRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	// ScopeRepairFailed names the kept beads the failed repair was asked to
	// brief: admission's briefNeeded.
	repairFailed := wf.NewCompute[ScopeRepairFailed](d, func(c wf.Ctx) (keptBriefFailed, error) {
		return keptBriefFailed{IDs: slices.Clone(wf.ComputedOf(c, admission).BriefNeeded)}, nil
	})
	sizeGated := graphGateRouted[ScopeSizeGated, ScopeSizeGateRepair, ScopeSizeGateSpent](graphGate, d, "{epicId}", admission, rootGate)
	// A person's retry re-checks the tree first: the sizes may already be
	// written, and a graph refusal still standing must not be admitted past.
	// ScopeSizeDefault: every leaf admission still cannot count gets the
	// default size.
	sizeDefault := wf.NewCompute[ScopeSizeDefault](d, func(c wf.Ctx) (scopeSizeDefaultOut, error) {
		return scopeSizeDefaultOut{IDs: sizeNeeded(wf.ComputedOf(c, admission).scopeFacts)}, nil
	})
	sizeDefaults := d.Counter("scopeSizeDefaults")
	defaulted := sizeDefault.To(sizeGated, "default sizes written, marked undeclared, and recorded as a gap: check the tree")
	sizeDefault.Route(func(o scopeSizeDefaultOut, c wf.Ctx) wf.Edge[ScopeSizeDefault] {
		pass := fmt.Sprint(c.Count(sizeDefaults) + 1)
		effs := []wf.Effect{sizeDefaults.Inc()}
		for _, id := range o.IDs {
			effs = append(effs, scopeSizeDefault(id, epicIDOf(c), pass))
		}
		if len(o.IDs) > 0 {
			effs = append(effs, gateLedgerEffect(rootGate, "ScopeSizeDefault", fmt.Sprint(c.Count(rootGate.Entries)+1), gateGap,
				gateSpentOut{Cause: "no step could declare a size for " + strings.Join(o.IDs, ", ") + "; each was given the default size and marked sp_size_undeclared"}), rootGate.Entries.Inc())
		}
		return defaulted.With(effs...)
	}, defaulted.With(sizeDefaults.Inc(), scopeSizeDefault("{id}", "{epicId}", "{pass}"), gateLedgerDeclared(rootGate, "ScopeSizeDefault", gateGap), rootGate.Entries.Inc()))
	sizeDefault.Retry(wf.Attempts(1, sizeDefault.To(tStopped, "default sizes not written").Ends(endsEnvironment)).
		OnClass(wf.Blocked, sizeDefault.To(tStopped, "the tracker or the design ledger refused the default sizes: repair bd or the run's records dir, then resume").Ends(endsEnvironment)))
	wf.Measure(sizeDefault, "leaves whose sp_size admission cannot count: each visit writes the default on every one of them, and a written default is counted")
	sizeHold.Answers(wf.On(scopeSizeRetry, sizeHold.To(sizeGated, "sizes declared by a person: check the tree, then admit again")),
		wf.On(scopeSizeStop, sizeHold.To(tStopped, "person stopped on undeclared leaf sizes").Ends(wf.Stopped, endsHuman)))
	sizeRepair.Spec(tieredPromptFile(stateOf(d, "ScopeSizeRepair"), SkillPrompt("super-design/size-repair-prompt.md"),
		wf.As("SCOPE_FACTS", wf.Out(admission)), wf.Bound("ROOT_EPIC_ID", "{epicId}")),
		wf.Attempts(2, sizeRepair.To(repairFailed, "size repair failed twice: record unbriefed kept beads")).
			OnClass(wf.Blocked, sizeRepair.To(repairFailed, "size repair blocked: record unbriefed kept beads")),
		scopeSizeRepairCheck(admission))
	sizesDeclared := sizeRepair.To(sizeGated, "leaf sizes declared: check the tree")
	sizeRepair.Route(func(o scopeSizeRepairOut, c wf.Ctx) wf.Edge[ScopeSizeRepair] {
		return sizesDeclared.With(append(scopeSizeEffects(o, sizeNeeded(wf.ComputedOf(c, admission).scopeFacts), epicIDOf(c)), keptBriefEffects(o, epicIDOf(c), wf.ComputedOf(c, admission).RawTree)...)...)
	}, sizesDeclared.With(scopeSizeWrite("{id}", "{epicId}", "{size}"), keptBriefWrite(keptBrief{ID: "{id}", Description: "{brief}"}, "{epicId}", briefAdmitted{}), keptBriefDecline("{id}", "{reason}")))
	// A failed repair leaves its missing sizes to ScopeSizeDefault; a kept
	// bead it was asked to brief is recorded unbriefed, so admission does not
	// offer it to the repair again.
	failedHold := repairFailed.To(sizeDefault, "size repair failed with sizes missing: write the default size")
	failedOn := repairFailed.To(sizeGated, "size repair failed on kept briefs only: check the tree")
	repairFailed.Route(func(o keptBriefFailed, c wf.Ctx) wf.Edge[ScopeRepairFailed] {
		effs := keptBriefFailedEffects(o.IDs)
		if len(sizeNeeded(wf.ComputedOf(c, admission).scopeFacts)) > 0 {
			return failedHold.With(effs...)
		}
		return failedOn.With(effs...)
	}, failedHold.With(keptBriefDecline("{id}", "{reason}")), failedOn.With(keptBriefDecline("{id}", "{reason}")))
	repairFailed.Retry(wf.Attempts(1, repairFailed.To(tStopped, "unbriefed kept beads not recorded").Ends(endsEnvironment)).
		OnClass(wf.Blocked, repairFailed.To(tStopped, "unbriefed kept beads could not be recorded: make the run's records dir writable, then resume").Ends(endsEnvironment)))
	toSizeRepair := admission.To(sizeRepair, "leaves without a readable sp_size or kept beads without a brief: declare them")
	wf.MaxVisits(wf.Const(2), sizeRepair.To(sizeDefault, "leaf sizes still missing after two repairs: write the default size"))
	// No route holds for a person over a size now; the edge keeps the gate in
	// the definition for a run adopted while held there.
	toSizeHold := admission.To(sizeHold, "leaf sizes present but unreadable: hold for a person").Unreachable(legacyHoldReason)
	// A kept bead the repair could not brief is set aside, not held, in every
	// mode (guard-audit ruling 8): the run parks it (bd status deferred, kept
	// under the epic, listed in the report) and carries on. A person who
	// briefs it later lifts the park.
	// The park re-reads the tree: a bead a person briefed or changed since
	// admission (an attended run's hold can be long) is not parked, and
	// admission takes it up again.
	briefPark := wf.NewCompute[ScopeBriefPark](d, func(c wf.Ctx) (keptBriefParkOut, error) {
		raw, err := readRawTree(c)
		if err != nil {
			return keptBriefParkOut{}, err
		}
		a := wf.ComputedOf(c, admission)
		return guardedBriefParks(a.Unbriefable, a.RawTree, raw), nil
	}).Observes(scopeRawTree)
	briefAnswers := wf.NewEnum(d, "scope-brief-hold-answer", keptBriefDone, keptBriefSetAside)
	briefHold := wf.NewGate[ScopeBriefHold, keptBriefHoldAnswer](d, keptBriefHoldQuestion, briefAnswers, wf.Reserved)
	briefHold.Answers(wf.On(keptBriefDone, briefHold.To(sizeGated, "kept findings briefed by a person: check the tree, then admit again")),
		wf.On(keptBriefSetAside, briefHold.To(briefPark, "person set the kept findings aside: park them")))
	briefParked := briefPark.To(sizeGated, "unbriefable kept findings parked: check the tree")
	briefPark.Route(func(o keptBriefParkOut, c wf.Ctx) wf.Edge[ScopeBriefPark] {
		return briefParked.With(keptBriefParkEffects(o.Parks, wf.ComputedOf(c, admission).RawTree)...)
	}, briefParked.With(keptBriefParkEffect("{id}", "{reason}", briefAdmitted{})))
	briefPark.Retry(wf.Attempts(1, briefPark.To(tStopped, "kept findings could not be parked: the task tree is unreadable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, briefPark.To(tStopped, "parking the kept findings failed: repair bd, then resume").Ends(endsEnvironment)))
	wf.Measure(briefPark, "open unclaimed kept beads still carrying the needs-brief label: each visit parks every unbriefable one (deferred, never offered again), and the repair is offered each kept bead once")
	// A bead without the label whose brief gate is still open (a write
	// interrupted before its last step, or a person's brief) gets the gate
	// closed here.
	briefClose := wf.NewCompute[ScopeBriefClose](d, func(c wf.Ctx) (keptBriefCloseOut, error) {
		a := wf.ComputedOf(c, admission)
		return keptBriefCloseOut{Ends: keptBriefFinishOf(a.GateOpen, a.RawTree), Tree: treeDigest(a.RawTree)}, nil
	})
	gatesClosed := briefClose.To(sizeGated, "brief gates of briefed kept beads closed: check the tree")
	briefClose.Route(func(o keptBriefCloseOut, c wf.Ctx) wf.Edge[ScopeBriefClose] {
		var effs []wf.Effect
		for _, e := range o.Ends {
			effs = append(effs, keptBriefFinish(e.ID, epicIDOf(c), e.Finished, e.Size, o.Tree))
		}
		return gatesClosed.With(effs...)
	}, gatesClosed.With(keptBriefFinish("{id}", "{epicId}", true, "{size}", "{tree}")))
	briefClose.Retry(wf.Attempts(1, briefClose.To(tStopped, "brief gates could not be closed").Ends(endsEnvironment)).
		OnClass(wf.Blocked, briefClose.To(tStopped, "closing the brief gates failed: repair bd, then resume").Ends(endsEnvironment)))
	wf.Measure(briefClose, "open brief gates of kept beads without the needs-brief label: each visit closes every one, and a closed gate is not listed again")
	toBriefClose := admission.To(briefClose, "briefed kept beads with an open brief gate: close the gates")
	toBriefPark := admission.To(briefPark, "kept findings the repair could not brief: park them")
	toBriefHold := admission.To(briefHold, "kept findings the repair could not brief: ask the person").Unreachable(legacyHoldReason)
	// An autonomous run does not wait at the scope gate (guard-audit, settled
	// by vision 3): admission records the gate's freeze answer itself and goes
	// on with the tree as designed. The gate stays Reserved for a person: the
	// engine refuses a policy rule on a reserved gate, and extend's integer
	// answer on any other.
	policyFreeze := admission.To(frozen, "scope budget exceeded, autonomous: freeze recorded without asking").When(autonomous)
	admission.Route(func(o scopeCheckpoint, c wf.Ctx) wf.Edge[ScopeAdmission] {
		if len(o.GateOpen) > 0 {
			return toBriefClose
		}
		if len(sizeNeeded(o.scopeFacts)) > 0 || len(o.BriefNeeded) > 0 {
			return toSizeRepair
		}
		if len(o.Unbriefable) > 0 {
			return toBriefPark
		}
		if o.Dimension != "" {
			if wf.OptionsOf(c, opts).Autonomous {
				return policyFreeze.With(scopeBudgetRecordEffect(fmt.Sprintf("scope-%d", o.Checkpoint), fmt.Sprintf("scope/%d", o.Checkpoint), policyFreezeDecision(o)), scopeDecisions.Inc())
			}
			return fire
		}
		if c.Count(scopeFinal) > c.Count(scopeFinalInvalidated) && (o.Budget.Frozen || o.Selection.Status != descendMore || c.Count(scopeFlat) > 0) {
			if wf.OptionsOf(c, opts).PlanOneShot && !wf.OptionsOf(c, opts).Autonomous {
				return admitFinalReview
			}
			return admitFinalReady
		}
		if o.Budget.Frozen {
			return admitFrozen
		}
		if o.Selection.Status == descendMore && c.Count(scopeFlat) == 0 {
			if c.Count(scopeFinal) > c.Count(scopeFinalInvalidated) {
				return admit.With(scopeFinalInvalidated.Inc())
			}
			return admit
		}
		if c.Count(coverageFinished) >= 2 {
			return admitSweep
		}
		return admitCoverage
	}, admit, admit.With(scopeFinalInvalidated.Inc()), admitCoverage, admitSweep, admitFrozen, admitFinalReady, admitFinalReview, fire, toSizeRepair, toSizeHold, toBriefPark, toBriefHold, toBriefClose, policyFreeze.With(scopeBudgetRecordEffect("scope-{checkpoint}", "scope/{checkpoint}", scopeDecision{}), scopeDecisions.Inc()))
	admission.Retry(wf.Attempts(2, admission.To(tStopped, "scope facts or declarations unavailable")))
	scopeUsage.Retry(wf.Attempts(1, scopeUsage.To(measured, "scope usage unavailable")).
		OnClass(wf.Blocked, scopeUsage.To(measured, "scope usage blocked: disclose unavailable")).
		// sw-y1sf: the engine cannot say whether the usage step ran (it runs
		// true; the snapshot is the success edge's). Take the success edge's
		// effect; Measured's reader records "run token/time snapshot
		// unavailable" when the file is missing.
		OnClass(wf.Uncertain, scopeUsage.To(measured, "scope usage step uncertain: snapshot written").With(wf.StatusSnapshot(wf.KeyOf("scope-usage", "{run}", "{checkpoint}"), inRecords(scopeUsagePath), false))))
	scopeUsage.RouteCases(wf.CasesOpen(func(r wf.RunResult) bool { return r.Exit == 0 }, wf.On(true, scopeUsage.To(measured, "scope usage captured").With(wf.StatusSnapshot(wf.KeyOf("scope-usage", "{run}", "{checkpoint}"), inRecords(scopeUsagePath), false)))).Otherwise(scopeUsage.To(measured, "scope usage failed: disclose unavailable")))
	measuredNext := measured.To(scopeReason, "scope checkpoint ready: explain extension")
	measured.Route(func(o scopeCheckpoint, _ wf.Ctx) wf.Edge[ScopeMeasured] { return measuredNext.With(writeCheckpoint(o)) }, measuredNext.With(writeCheckpoint(scopeCheckpoint{})))
	measured.Retry(wf.Attempts(1, measured.To(tStopped, "scope checkpoint could not be presented").Ends(endsEnvironment)))
	scopeReason.Spec(tieredPromptFile(stateOf(d, "ScopeReason"), SkillPrompt("super-design/scope-reason-prompt.md"), wf.As("scope", wf.Out(measured)), wf.ChildInput(), spec), wf.Attempts(2, scopeReason.To(tStopped, "scope proposal unavailable")),
		wf.Checkf("scope-proposal", func(o scopeProposal, c wf.Ctx) error {
			return validateScopeProposal(o, wf.ComputedOf(c, admission).minimum())
		}).Accepts(scopeProposal{Reason: "The scope requires this budget.", Proposed: 100}).Refuses(scopeProposal{}, "reason and proposal required"))
	proposalEdge := scopeReason.To(scopeGate, "person decides scope")
	writeProposal := func(o scopeProposal) wf.Effect {
		b, _ := json.Marshal(o)
		return shell.Effect(wf.KeyWith("scope-proposal", wf.Template("{checkpoint}")), shell.RunWith("bash", "-c", scopePresentScript, "scope-proposal", effectRecordPath("design-scope-proposal.json")).WithStdin(base64.StdEncoding.EncodeToString(b)).InTemplate(wf.Template("{workdir}")))
	}
	scopeReason.Route(func(o scopeProposal, _ wf.Ctx) wf.Edge[ScopeReason] { return proposalEdge.With(writeProposal(o)) }, proposalEdge.With(writeProposal(scopeProposal{})))
	scopeRecord := func(c wf.Ctx, answer scopeExtensionAnswer) wf.Effect {
		o := wf.ComputedOf(c, admission)
		n := 0
		record := scopeDecision{RawTree: o.RawTree, Before: o.Budget.Limits, Answer: string(answer), Dimension: o.Dimension, Value: n, Reason: wf.OutputOf(c, scopeReason).Reason, Counts: o.Counts, Degraded: answer == freezeScope}
		return scopeBudgetRecordEffect(fmt.Sprintf("scope-%d", o.Checkpoint), fmt.Sprintf("scope/%d", o.Checkpoint), record)
	}
	extendEdge := scopeGate.To(extended, "person extended budget: read accepted number")
	freezeEdge := scopeGate.To(frozen, "person froze decomposition: continue with current tree")
	stopEdge := scopeGate.To(tStopped, "person stopped scope expansion").Ends(wf.Stopped, endsHuman)
	scopeGate.Answers(
		wf.On(extendScope, extendEdge),
		wf.OnRoute(freezeScope, func(c wf.Ctx) wf.Edge[ScopeExtension] {
			return freezeEdge.With(scopeRecord(c, freezeScope), scopeDecisions.Inc())
		}, freezeEdge.With(scopeBudgetRecordEffect("scope-{checkpoint}", "scope/{checkpoint}", scopeDecision{}), scopeDecisions.Inc())),
		wf.OnRoute(stopScope, func(c wf.Ctx) wf.Edge[ScopeExtension] {
			return stopEdge.With(scopeRecord(c, stopScope), scopeDecisions.Inc())
		}, stopEdge.With(scopeBudgetRecordEffect("scope-{checkpoint}", "scope/{checkpoint}", scopeDecision{}), scopeDecisions.Inc())),
	)
	extendedNext := extended.To(cursor, "extension recorded: re-read tree")
	extended.Route(func(o scopeDecision, c wf.Ctx) wf.Edge[ScopeExtended] {
		checkpoint := wf.ComputedOf(c, admission).Checkpoint
		return extendedNext.With(scopeBudgetRecordEffect(fmt.Sprintf("scope-%d", checkpoint), fmt.Sprintf("scope/%d", checkpoint), o), scopeDecisions.Inc())
	}, extendedNext.With(scopeBudgetRecordEffect("scope-{checkpoint}", "scope/{checkpoint}", scopeDecision{}), scopeDecisions.Inc()))
	extended.Retry(wf.Attempts(1, extended.To(tStopped, "accepted scope extension unavailable")))

	frozen.Retry(wf.Attempts(1, frozen.To(tStopped, "scope freeze failed").Ends(endsEnvironment)).OnClass(wf.Blocked, frozen.To(tStopped, "scope freeze could not be persisted").Ends(endsEnvironment)))
	// The freeze's script is an edge effect, so nothing of it is in scope:
	// ScopeFreezeChecked reads the tree back and records, in the scope
	// history, what was converted and what was not (the report's line is made
	// from that record, not from a count taken before the freeze). A pending
	// epic the freeze should have converted and did not is a gap in the
	// design ledger: the code phase builds no epic, so the run is not ready.
	// The read-back asks bd for each pending epic's children as the freeze's
	// script does, so the two judge the same child set. A read that fails or
	// does not decode is an error (the retry, then the environment stop),
	// never a clean outcome.
	freezeRead := shell.Observe(shell.Run("bash", "-c", freezeReadScript, "freeze-read", "{epicId}").In("{workdir}"))
	freezeChecked := wf.NewCompute[ScopeFreezeChecked](d, func(c wf.Ctx) (scopeFreezeOut, error) {
		r, err := wf.Observed(c, freezeRead)
		if err != nil {
			return scopeFreezeOut{}, err
		}
		if r.Exit != 0 {
			return scopeFreezeOut{}, fmt.Errorf("scope freeze read-back: exit %d: %s", r.Exit, r.Stderr)
		}
		o, err := freezeOutcome(epicIDOf(c), r.Stdout)
		if err != nil {
			return scopeFreezeOut{}, err
		}
		o.Pass = c.Count(scopeFreezePass)
		return o, nil
	}).Observes(freezeRead)
	freezeEffect := func(pass, unmark string) wf.Effect {
		return shell.Effect(wf.KeyWith("scope-freeze", wf.Template("{epicId}"), pass), shell.RunWith("bash", "-c", freezePromotionsScript, "freeze", wf.Template("{epicId}"), unmark).InTemplate(wf.Template("{workdir}")))
	}
	toChecked := frozen.To(freezeChecked, "pending childless promotions frozen: read the tree back")
	frozen.Route(func(_ bool, c wf.Ctx) wf.Edge[ScopeFrozen] {
		unmark := strings.Join(frozenMarkerRemovals(epicIDOf(c), wf.ComputedOf(c, admission).RawTree), " ")
		return toChecked.With(freezeEffect(fmt.Sprint(c.Count(scopeFreezePass)+1), unmark), scopeFreezePass.Inc())
	}, toChecked.With(freezeEffect("{pass}", "{unmark}"), scopeFreezePass.Inc()))
	frozenFinal := freezeChecked.To(cursor, "frozen final scope: recheck current tree")
	frozenNext := freezeChecked.To(covRound, "freeze read back: continue coverage")
	freezeChecked.Route(func(o scopeFreezeOut, c wf.Ctx) wf.Edge[ScopeFreezeChecked] {
		effs := []wf.Effect{scopeBudgetRecordEffect(fmt.Sprintf("scope-freeze-%d", o.Pass), fmt.Sprintf("freeze/%d", o.Pass), o)}
		if len(o.Failed) > 0 {
			effs = append(effs, gateLedgerEffect(rootGate, "ScopeFreezeChecked", fmt.Sprint(c.Count(rootGate.Entries)+1), gateGap,
				gateSpentOut{Cause: "the scope freeze did not turn these pending epics back into tasks: " + strings.Join(o.Failed, ", ") + ". Each is still an epic marked sp:needs-design with no open child; the code phase builds no epic, so its work is not scheduled"}), rootGate.Entries.Inc())
		}
		if c.Count(scopeFinal) > c.Count(scopeFinalInvalidated) {
			return frozenFinal.With(effs...)
		}
		return frozenNext.With(effs...)
	}, frozenNext.With(scopeBudgetRecordEffect("scope-freeze-{pass}", "freeze/{pass}", scopeFreezeOut{})), frozenFinal.With(scopeBudgetRecordEffect("scope-freeze-{pass}", "freeze/{pass}", scopeFreezeOut{})),
		frozenNext.With(scopeBudgetRecordEffect("scope-freeze-{pass}", "freeze/{pass}", scopeFreezeOut{}), gateLedgerDeclared(rootGate, "ScopeFreezeChecked", gateGap), rootGate.Entries.Inc()),
		frozenFinal.With(scopeBudgetRecordEffect("scope-freeze-{pass}", "freeze/{pass}", scopeFreezeOut{}), gateLedgerDeclared(rootGate, "ScopeFreezeChecked", gateGap), rootGate.Entries.Inc()))
	freezeChecked.Retry(wf.Attempts(1, freezeChecked.To(tStopped, "the task tree could not be read back after the scope freeze: repair the tracker read, then resume").Ends(endsEnvironment)).
		OnClass(wf.Blocked, freezeChecked.To(tStopped, "the scope freeze's outcome could not be recorded: make the run's records dir writable, then resume").Ends(endsEnvironment)))

	// A level whose spec or decomposition agent reported
	// blocked or spent its attempts is set aside in an autonomous run: its id
	// goes into the run's exclusion list, which the cursor reads (as
	// CursorSetAside's does), the gap into the design ledger, and the descent
	// goes on. Nothing is written to the level's own bead. Its spec path is
	// put back as HEAD has it and whatever its agent left there uncommitted
	// is kept in the records (levelSpecQuarantine). The children its
	// decomposition agent had already filed are parked (levelChildrenLeft):
	// the code phase reads its work from bd ready, which would offer them
	// from a decomposition nobody finished or reviewed.
	selectedLocal := func(c wf.Ctx) string { return wf.ComputedOf(c, cursor).Local.LocalEpicID }
	// The labelled tree does not list a parent that lost the root's label;
	// levelAncestors reads those from bd, so a child epic without the label
	// does not hide the beads under it.
	levelAncestors := shell.Observe(shell.Run("bash", "-c", levelAncestorsScript, "level-ancestors", "{epicId}").In("{workdir}"))
	descendSpent := newStepSpentParking[DescendSpent](d, "Descend", rootGate, auto, "an agent of the level's local design reported blocked or spent its attempts", func(c wf.Ctx) (string, []string, error) {
		raw, err := readRawTree(c)
		if err != nil {
			return "", nil, err
		}
		anc, err := wf.Observed(c, levelAncestors)
		if err != nil {
			return "", nil, err
		}
		if anc.Exit != 0 {
			return "", nil, fmt.Errorf("the parents of the task tree: exit %d: %s", anc.Exit, anc.Stderr)
		}
		left, err := levelChildrenLeft(raw, anc.Stdout, selectedLocal(c))
		if err != nil {
			return "", nil, err
		}
		return selectedLocal(c) + " has no finished local design: it stays an epic marked sp:needs-design and is excluded from this run's descent; a spec it left uncommitted is kept in the run's records as " + unfinishedSpecPath(selectedLocal(c)) + ", out of the specs; " + left.String(), left.Park, nil
	})
	descendSpent.s.Observes(scopeRawTree, levelAncestors)
	descendSpent.park = func(c wf.Ctx, id string) wf.Effect { return levelChildPark(id, selectedLocal(c)) }
	cursorExclude := func(id string) wf.Effect {
		return shell.Effect(wf.KeyOf("cursor-exclude", id), shell.RunWith("bash", "-c", cursorExcludeScript, "cursor-exclude", effectRecordPath(cursorExcludedPath), id).InTemplate(wf.Template("{workdir}")))
	}
	descendSpent.goesOn(cursor, "local design unfinished: the level is excluded from this run's descent, its filed children parked, the gap recorded",
		func(c wf.Ctx) []wf.Effect {
			local := wf.ComputedOf(c, cursor).Local
			return []wf.Effect{cursorExclude(local.LocalEpicID), levelSpecQuarantine(local.LocalEpicID, local.LocalSpecPath)}
		}, cursorExclude("{id}"), levelSpecQuarantine("{id}", "{localSpecPath}"), levelChildPark("{id}", "{level}"))
	wf.Measure(descendSpent.State(), "open beads marked sp:needs-design that the cursor still selects: each visit excludes the selected one, and the cursor skips an excluded bead")
	descend.Exits(
		wf.OnExit[LocalDesignComplete](descend.To(cursor, "local complete: cursor re-query")),
		wf.OnExit[LocalDesignStopped](descend.To(tStopped, "local S1 incomplete: retain marker")),
		wf.OnExit[LocalDesignUnfinished](descend.To(descendSpent.State(), "local S1 unfinished: set the level aside")),
	)

	// ------------------------------------------------ coverage: two rounds
	// Round 2 runs only if round 1 changed the tree; there is never a round 3,
	// even when findings widen (D2 §4). A missing jq (exit 4) stops the run:
	// every later script needs it. A script that refuses its input (exit 2)
	// spends the round, as a seat that cannot be had does.
	// A coverage step that cannot be had (a seat blocked or failed twice, a
	// script that refuses its input) spends the round: an autonomous run
	// records the gap and re-reads the tree (design_spent.go).
	covSpentCanon := coverageSpent[CoverageCanonSpent](d, "CoverageCanon", handBackSpent, rootGate, auto, cursor, coverageFinished, coverageRound)
	covSpentReview := coverageSpent[CoverageReviewSpent](d, "CoverageReview", handBackSpent, rootGate, auto, cursor, coverageFinished, coverageRound)
	covSpentReview2 := coverageSpent[CoverageReview2Spent](d, "CoverageReview2", handBackSpent, rootGate, auto, cursor, coverageFinished, coverageRound)
	covSpentUnion := coverageSpent[CoverageUnionSpent](d, "CoverageUnion", handBackSpent, rootGate, auto, cursor, coverageFinished, coverageRound)
	type CoverageApplyBaseline struct{}
	var covApplyBaseline *wf.Compute[CoverageApplyBaseline, trackerBaseline]
	covSpentApply := coverageSpent[CoverageApplySpent](d, "CoverageApply", handBackSpent, rootGate, func(c wf.Ctx) bool { return auto(c) && !designScope.enabled(c) }, cursor, coverageFinished, coverageRound,
		trackerSpentAudit{Observe: promoTree, Active: requireDesignObligation,
			Baseline: func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, covApplyBaseline) }})
	covSpentScript := coverageSpent[CoverageScriptSpent](d, "the coverage round's scripts",
		"one of coverage-inputs, coverage-precheck, requirements-tally and coverage-divergence refused its input (exit 2)", rootGate, auto, cursor, coverageFinished, coverageRound)
	covRound.ThenTo(covInputs.Cmd, "coverage round named")
	covInputs.Route(
		wf.On(DesignJQOK, covInputs.To(covPre.Cmd, "inputs assembled")),
		wf.On(DesignJQBadInput, covInputs.To(covSpentScript, "coverage-inputs: bad input")),
		wf.On(DesignJQUnavailable, covInputs.To(tStopped, "coverage-inputs: jq not found on PATH: install jq, then resume").Ends(endsEnvironment)),
	)
	// Arrivals 1 and 2 are the two coverage rounds; a third arrival goes to the
	// sweep (covApply's coverageRound < 1 guard keeps this edge a backstop).
	wf.MaxVisits(wf.Const(2), covInputs.To(sweep, "two coverage rounds spent: no round 3"))
	covPre.Route(
		wf.On(DesignJQOK, covPre.To(covBrief, "mechanical findings computed")),
		wf.On(DesignJQBadInput, covPre.To(covSpentScript, "coverage-precheck: bad input")),
		wf.On(DesignJQUnavailable, covPre.To(tStopped, "coverage-precheck: jq not found on PATH: install jq, then resume").Ends(endsEnvironment)),
	)
	// sw-y1sf: coverage-precheck is a pure read whose stdout nothing consumes
	// (CoverageBrief observes the same script), so when the engine cannot say
	// whether it ran, the round goes on to CoverageBrief. A Retry is needed to
	// carry the class route; its one attempt keeps today's end for a failed
	// apply (the definition's Blocked default, tStopped).
	covPre.Cmd.Retry(wf.Attempts(1, covPre.To(tStopped, "coverage-precheck failed to run")).
		OnClass(wf.Uncertain, covPre.To(covBrief, "coverage-precheck uncertain: a pure read, CoverageBrief reads the script itself")))
	covBrief.ThenTo(covCanon, "reviewer inputs read")
	covBrief.Retry(wf.Attempts(1, covBrief.To(tStopped, "coverage inputs unreadable")))
	// The orchestrator's steps of the 6.8 coverage round are states here: the
	// canonical list before dispatch, two reviewers that each write their review,
	// and the union that writes the findings file the divergence check reads.
	canonCheck := coverageCanonResultCheck(func(r CoverageCanonResult, c wf.Ctx) error {
		var previous CoverageCanonResult
		if c.Count(coverageRound) > 0 {
			previous = wf.OutputOf(c, covCanon)
		}
		return checkCoverageCanonReuse(r, previous, requireDesignObligation(c))
	})
	reviewCheck := coverageReviewResultCheck(true)
	covCanon.Spec(tieredPromptFile(stateOf(d, "CoverageCanon"), SkillPrompt("super-design/coverage-canon-prompt.md"),
		wf.ChildInput(), spec, wf.Bound("ROUND", "{round}"),
		wf.Bound("ROUND1_REQUIREMENTS_FILE", strings.ReplaceAll(inRecords(coverageCanonPath), "{round}", "1")),
		wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath))),
		spentRetry(covCanon.To, covSpentCanon, "canonical requirement list failed twice", "canonical requirement list blocked: the round is spent"), canonCheck)
	canonFile := func(r CoverageCanonResult) wf.Effect {
		return coverageFileEffect(wf.KeyWith("coverage-file", "canon", wf.Template("{round}")), canonArt.Path(), renderCoverageCanon(r))
	}
	covCanonNext := covCanon.To(covReview, "canonical list written: dispatch reviewer 1").Optional()
	coverageDump := func(epic, round string) wf.Effect {
		return treeDumpEffect(wf.KeyOf("tree-dump", "coverage", epic, round), epic)
	}
	covCanon.Route(func(r CoverageCanonResult, c wf.Ctx) wf.Edge[CoverageCanon] {
		round := strconv.Itoa(c.Count(coverageRound) + 1)
		return covCanonNext.With(canonFile(r), coverageDump(epicIDOf(c), round))
	}, covCanonNext.With(canonFile(CoverageCanonResult{}), coverageDump("{epicId}", "{round}")))
	reviewerInputs := func() []wf.Input {
		return []wf.Input{wf.ChildInput(), spec,
			wf.Bound("ROOT_GOAL_SHORT", "{slug}"), wf.Bound("BASELINE", "{baseline}"),
			// coverage-inputs prints the goals and the task tree inside the BASELINE text.
			wf.Bound("GOALS", "the Goals block of the BASELINE text above"), wf.Bound("TASK_TREE", "the task-tree block of the BASELINE text above"),
			wf.Bound("PRECHECK", "{precheck}"),
			wf.Bound("CHANGED_TASKS", "none in round 1; from round 2, the tasks the earlier round changed, listed in "+inRecords(coverageLedgerPath)),
			wf.Bound("COVERAGE_LEDGER", inRecords(coverageLedgerPath)), wf.Bound("PARKED_PROMOTION_FINDINGS", parkedPromotionFindings),
			wf.Bound("APPENDED_SPECS", "none"),
			wf.Out(covCanon)}
	}
	covReview.Spec(tieredPromptFile(stateOf(d, "CoverageReview"), SkillPrompt("super-design/coverage-reviewer-prompt.md"), reviewerInputs()...),
		spentRetry(covReview.To, covSpentReview, "coverage review failed twice", "coverage review blocked: the round is spent"), reviewCheck)
	covReview.ThenTo(covReview2, "reviewer 1 returned: dispatch reviewer 2")
	covReview2.Spec(tieredPromptFile(stateOf(d, "CoverageReview2"), SkillPrompt("super-design/coverage-reviewer-prompt.md"), reviewerInputs()...),
		spentRetry(covReview2.To, covSpentReview2, "coverage review failed twice", "coverage review blocked: the round is spent"), reviewCheck)
	covReview2.ThenTo(covUnion, "reviewer 2 returned")
	covUnion.Spec(tieredPromptFile(stateOf(d, "CoverageUnion"), SkillPrompt("super-design/coverage-union-prompt.md"),
		wf.ChildInput(), spec, wf.Bound("ROUND", "{round}"),
		wf.Out(covCanon), wf.Out(covReview), wf.Out(covReview2), wf.Bound("PRECHECK", "{precheck}")),
		spentRetry(covUnion.To, covSpentUnion, "coverage union failed twice", "coverage union blocked: the round is spent"), CoverageUnionResultCheck)
	// The canon file precedes the reviewers so a later round can reuse it even
	// if the review stops here. The remaining files are rendered after the union.
	covUnionNext := covUnion.To(covTally.Cmd, "two reviews unioned (a degraded round is advisory)")
	renderRound := func(canon CoverageCanonResult, r1, r2 CoverageReviewResult, u CoverageUnionResult) []wf.Effect {
		return []wf.Effect{
			coverageFileEffect(wf.KeyWith("coverage-file", "review-1", wf.Template("{round}")), review1Art.Path(), renderCoverageReview(r1)),
			coverageFileEffect(wf.KeyWith("coverage-file", "review-2", wf.Template("{round}")), review2Art.Path(), renderCoverageReview(r2)),
			coverageFileEffect(wf.KeyWith("coverage-file", "findings", wf.Template("{round}")), findingsArt.Path(), renderCoverageUnion(u, canon, r1, r2)),
		}
	}
	covUnion.Route(func(u CoverageUnionResult, c wf.Ctx) wf.Edge[CoverageUnion] {
		return covUnionNext.With(renderRound(wf.OutputOf(c, covCanon), wf.OutputOf(c, covReview), wf.OutputOf(c, covReview2), u)...)
	}, covUnionNext.With(renderRound(CoverageCanonResult{}, CoverageReviewResult{}, CoverageReviewResult{}, CoverageUnionResult{})...))
	wf.Consumes(covTally.Cmd, canonArt, review1Art, review2Art)
	wf.Consumes(covDiverge.Cmd, findingsArt)
	wf.Consumes(covApply, findingsArt)
	covTally.Route(
		wf.On(DesignOK, covTally.To(covDiverge.Cmd, "requirements tallied")),
		wf.On(DesignBadInput, covTally.To(covSpentScript, "requirements-tally: bad input")),
	)
	rootForAdmission := func(c wf.Ctx) string {
		if !requireDesignObligation(c) {
			return ""
		}
		return epicIDOf(c)
	}
	type CoverageDispositionBaseline struct{}
	covApplyBaseline = scopedTrackerBaselineOf[CoverageApplyBaseline](d, rootForAdmission, "{epicId}", designScope)
	covDispositionBaseline := scopedTrackerBaselineOf[CoverageDispositionBaseline](d, rootForAdmission, "{epicId}", designScope)
	covApplyScope := buildScopeGraphWriter[CoverageApply](d, "CoverageApply", "{epicId}", designScope, tStopped,
		func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, covApplyBaseline) },
		func(c wf.Ctx) designGraphPlan { return scopeCoveragePlan(wf.OutputOf(c, covApply), false) },
		graphGate, requireDesignObligation, covApply, nil)
	dispositionPlan := func(o coverageApplied, c wf.Ctx) designGraphPlan {
		decision := wf.ComputedOf(c, covScope)
		apply := wf.ComputedOf(c, applyDecision)
		retain := wf.ComputedOf(c, retainDecision)
		p := scopeCoveragePlan(o, retain.Identity == decision.Identity && retain.HumanChanged)
		if len(o.Operations) != 0 && (apply.Identity != decision.Identity || apply.Decision != string(scopeApply)) {
			p.Unavailable = "coverage scope answer does not authorize a tracker change"
		}
		return p
	}
	covDispositionScope := buildScopeGraphWriter[CoverageDisposition](d, "CoverageDisposition", "{epicId}", designScope, tStopped,
		func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, covDispositionBaseline) },
		func(c wf.Ctx) designGraphPlan { return dispositionPlan(wf.OutputOf(c, covDisposition), c) },
		graphGate, requireDesignObligation, covDisposition, nil)
	covApplyBaseline.ThenTo(covApply, "coverage write baseline read")
	covDispositionBaseline.ThenTo(covDisposition, "disposition write baseline read")
	covApplyBaseline.Retry(wf.Attempts(1, covApplyBaseline.To(tStopped, "coverage tree baseline unavailable")))
	covDispositionBaseline.Retry(wf.Attempts(1, covDispositionBaseline.To(tStopped, "disposition tree baseline unavailable")))
	coverageAdmission := func(baseline func(wf.Ctx) trackerBaseline) wf.Check[coverageApplied] {
		return graphGateCheckWithMode(graphGate, boundEpic[coverageApplied], coverageApplied{}, designScope, trackerAdmission(
			func(o coverageApplied) ([]WorkItem, []graphEdge) { return o.Items, o.Edges }, requireDesignObligation,
			baseline, func(coverageApplied, wf.Ctx) string { return "" }))
	}
	covDiverge.Route(
		wf.On(DesignOK, covDiverge.To(covApplyBaseline, "divergence computed")),
		wf.On(DesignBadInput, covDiverge.To(covSpentScript, "coverage-divergence: bad input")),
	)
	covApply.Spec(tieredPromptFile(stateOf(d, "CoverageApply"), SkillPrompt("super-design/coverage-apply-prompt.md"), scopeGraderInput(scopeEnabled), wf.As("decompositionFrozen", wf.Out(frozen)), wf.ChildInput(), spec, wf.Out(covCanon), wf.As("SCOPE_REDIRECT", wf.Out(covApplyScope.Redirect)),
		wf.Bound("ROUND", "{round}"), wf.Bound("FINDINGS_FILE", inRecords(coverageFindingsPath)),
		wf.Bound("COVERAGE_LEDGER", inRecords(coverageLedgerPath)), wf.Bound("ROOT_EPIC_ID", "{epicId}"),
		wf.Bound("DUMP_PATH", inRecords(treeDumpPath)), wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)),
		wf.Bound("EDGE_RULES_PATH", "{assets}/super-design/edge-rules.md")),
		spentRetry(covApply.To, covSpentApply, "coverage apply failed twice", "coverage apply blocked: the round is spent"),
		append([]wf.Check[coverageApplied]{coverageAdmission(func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, covApplyBaseline) }), coverageScopeRequestsCheck(coverageRound), cursorHoldCheck(func(c wf.Ctx) bool { return c.Count(scopeFreezePass) > 0 || c.Count(scopeFlat) > 0 }, coverageApplied{}), frozenScopeCheck(scopeRawTree, coverageApplied{})},
			slices.Concat(coverageScopedShapeCheck(scopeEnabled), scopeGraphFormCheck(scopeEnabled,
				func(o coverageApplied, _ wf.Ctx) designGraphPlan { return scopeCoveragePlan(o, false) }, requireDesignObligation,
				coverageApplied{Operations: scopeGraphExampleGood}, coverageApplied{Operations: scopeGraphExampleBad}, scopeGraphExampleRefusal),
				scopeGraphRedirectCheck(covApplyScope, func(o coverageApplied, _ wf.Ctx) designGraphPlan { return scopeCoveragePlan(o, false) },
					coverageApplied{Operations: scopeGraphExampleGood}, scopeGraphExampleGood))...)...)
	covGrade := covApply.To(covApplyScope.Prepare, "scope-grade proposed coverage operations")
	covLegacy := covApply.To(covScope, "ordinary fixes verified: process scope requests")
	covApply.Route(func(_ coverageApplied, c wf.Ctx) wf.Edge[CoverageApply] {
		if designScope.enabled(c) {
			return covGrade
		}
		return covLegacy
	}, covGrade, covLegacy)
	coverDone := covApplyScope.Done.To(covScope, "approved coverage operations verified: process scope requests")
	covApplyScope.Done.Route(func(_ bool, c wf.Ctx) wf.Edge[ScopeGraphReadBack[CoverageApply]] {
		return coverDone.With(scopeCoverageLedgerEffects(c.Count(coverageRound)+1, wf.OutputOf(c, covApply))...)
	}, coverDone.With(scopeCoverageLedgerDeclared()))
	scopeDone := covScope.To(covSettled, "scope requests disposed")
	requestChecked := wf.NewCompute[CoverageRequestChecked](d, func(c wf.Ctx) (bool, error) { return wf.EdgeOutcome(c).Failed(), nil })
	requestToOrphan := requestChecked.To(orphanGate, "verified ORPHAN request presented")
	requestToGap := requestChecked.To(gapGate, "verified unsafe GAP request presented")
	requestToStop := requestChecked.To(tStopped, "scope request could not be written: make the run's records dir writable, then resume").Ends(endsEnvironment)
	requestChecked.Route(func(failed bool, c wf.Ctx) wf.Edge[CoverageRequestChecked] {
		if failed {
			return requestToStop
		}
		if wf.ComputedOf(c, covScope).Request.Kind == "ORPHAN" {
			return requestToOrphan
		}
		return requestToGap
	}, requestToOrphan, requestToGap, requestToStop)
	scopeOrphan := covScope.To(requestChecked, "verified ORPHAN requires scope decision").Optional()
	scopeGap := covScope.To(requestChecked, "unsafe baseline GAP requires scope decision").Optional()
	writeRequest := func(o coverageScopeSelection) wf.Effect {
		b, _ := json.Marshal(o)
		return shell.Effect(wf.KeyOf("scope-request", o.Identity), shell.RunWith("bash", "-c", scopePresentScript, "request", wf.PathText(scopeArt.Path())).WithStdin(base64.StdEncoding.EncodeToString(b)).InTemplate(wf.Template("{workdir}")))
	}
	covScope.Route(func(o coverageScopeSelection, _ wf.Ctx) wf.Edge[CoverageScope] {
		if o.Done {
			return scopeDone
		}
		if o.Request.Kind == "ORPHAN" {
			return scopeOrphan.With(writeRequest(o))
		}
		return scopeGap.With(writeRequest(o))
	}, scopeDone, scopeOrphan.With(writeRequest(coverageScopeSelection{})), scopeGap.With(writeRequest(coverageScopeSelection{})))
	covScope.Retry(wf.Attempts(1, covScope.To(tStopped, "invalid verified scope request")))
	orphanGate.Answers(wf.On(scopeApply, orphanGate.To(applyDecision, "apply proposed ORPHAN fix")), wf.On(scopeRetain, orphanGate.To(retainDecision, "retain with human justification")))
	gapGate.Answers(wf.On(scopePark, gapGate.To(parkDecision, "park exact unmet row")), wf.On(scopeStop, gapGate.To(stopDecision, "stop for human scope amendment")))
	// Each finite answer becomes a typed, durable disposition before an agent
	// may apply it. The agent re-reads inputs; it never supplies the choice.
	applyDecision.Retry(wf.Attempts(2, applyDecision.To(tStopped, "cannot re-read ORPHAN inputs")))
	retainDecision.Retry(wf.Attempts(2, retainDecision.To(tStopped, "cannot re-read retained task")))
	parkDecision.Retry(wf.Attempts(2, parkDecision.To(tStopped, "cannot re-read unmet row")))
	stopDecision.Retry(wf.Attempts(2, stopDecision.To(tStopped, "cannot re-read stopped row")))
	aNext := applyDecision.To(covDispositionBaseline, "apply answer recorded")
	applyDecision.Route(func(o coverageScopeDisposition, _ wf.Ctx) wf.Edge[CoverageApplyDecision] {
		return aNext.With(scopeRecordEffect(o.Identity, o.Identity, o))
	}, aNext.With(scopeRecordEffect("{scopeIdentity}", "{scopeIdentity}", coverageScopeDisposition{})))
	rNext := retainDecision.To(covDispositionBaseline, "retain answer recorded")
	retainDecision.Route(func(o coverageScopeDisposition, _ wf.Ctx) wf.Edge[CoverageRetainDecision] {
		return rNext.With(scopeRecordEffect(o.Identity, o.Identity, o))
	}, rNext.With(scopeRecordEffect("{scopeIdentity}", "{scopeIdentity}", coverageScopeDisposition{})))
	pNext := parkDecision.To(covDispositionBaseline, "park answer recorded")
	parkDecision.Route(func(o coverageScopeDisposition, _ wf.Ctx) wf.Edge[CoverageParkDecision] {
		return pNext.With(scopeRecordEffect(o.Identity, o.Identity, o))
	}, pNext.With(scopeRecordEffect("{scopeIdentity}", "{scopeIdentity}", coverageScopeDisposition{})))
	sNext := stopDecision.To(covDispositionBaseline, "stop answer recorded")
	stopDecision.Route(func(o coverageScopeDisposition, _ wf.Ctx) wf.Edge[CoverageStopDecision] {
		return sNext.With(scopeRecordEffect(o.Identity, o.Identity, o))
	}, sNext.With(scopeRecordEffect("{scopeIdentity}", "{scopeIdentity}", coverageScopeDisposition{})))
	// The disposition agent is handed its decision, read by the workflow when
	// the prompt is issued (wf.ObservedAs, journaled at issue): the request's
	// last recorded answer, valid for its kind (renderScopeDecision). It runs
	// no read of its own, and a run adopted at CoverageDisposition reads it at
	// its first render.
	// A disposition that cannot be had leaves its request as it stands: an
	// autonomous run records the gap and takes the next request.
	dispositionSpent := newStepSpentParking[CoverageDispositionSpent](d, "CoverageDisposition", rootGate, func(c wf.Ctx) bool { return auto(c) && !designScope.enabled(c) }, handBackSpent, func(c wf.Ctx) (string, []string, error) {
		if err := (trackerSpentAudit{Observe: promoTree, Active: requireDesignObligation,
			Baseline: func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, covDispositionBaseline) }}).check(c); err != nil {
			return "", nil, err
		}
		return "the decision recorded for scope request " + wf.ComputedOf(c, covScope).Identity + " was not applied to the task tree or the coverage ledger", nil, nil
	})
	dispositionSpent.s.Observes(promoTree)
	dispositionSpent.goesOn(covScope, "disposition unavailable, the gap recorded: next request",
		func(wf.Ctx) []wf.Effect { return []wf.Effect{scopeIndex.Inc()} }, scopeIndex.Inc())
	decisionRead := shell.Observe(shell.Run("bash", "-c", scopeDecisionReadScript, "scope-decisions", inRecords(designScopeHistoryPath), "{scopeIdentity}").In("{workdir}"))
	covDisposition.Spec(tieredPromptFile(stateOf(d, "CoverageDisposition"), SkillPrompt("super-design/coverage-disposition-prompt.md"), scopeGraderInput(scopeEnabled), wf.As("decompositionFrozen", wf.Out(frozen)), wf.ChildInput(), spec, wf.Out(covUnion), wf.As("SCOPE_REDIRECT", wf.Out(covDispositionScope.Redirect)),
		wf.ObservedAs("SCOPE_DECISION", decisionRead, renderScopeDecision), wf.Bound("REQUEST_FILE", scopeArt.Path()),
		wf.Bound("COVERAGE_LEDGER", inRecords(coverageLedgerPath)), wf.Bound("ROOT_EPIC_ID", "{epicId}"), wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)),
		wf.Bound("EDGE_RULES_PATH", "{assets}/super-design/edge-rules.md")), spentRetry(covDisposition.To, dispositionSpent.State(), "coverage disposition failed twice", "coverage disposition blocked: the request is left as it stands"),
		append([]wf.Check[coverageApplied]{coverageAdmission(func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, covDispositionBaseline) }), cursorHoldCheck(func(c wf.Ctx) bool { return c.Count(scopeFreezePass) > 0 || c.Count(scopeFlat) > 0 }, coverageApplied{}), frozenScopeCheck(scopeRawTree, coverageApplied{})},
			slices.Concat(coverageScopedShapeCheck(scopeEnabled), scopeGraphFormCheck(scopeEnabled,
				// Lenient on an applied disposition with no operations: whether a
				// retained human change adopts it is read at prepare.
				func(o coverageApplied, _ wf.Ctx) designGraphPlan { return scopeCoveragePlan(o, true) }, requireDesignObligation,
				coverageApplied{Operations: scopeGraphExampleGood}, coverageApplied{Operations: scopeGraphExampleBad}, scopeGraphExampleRefusal),
				scopeGraphRedirectCheck(covDispositionScope, dispositionPlan, coverageApplied{Operations: scopeGraphExampleGood}, scopeGraphExampleGood),
				// The scope answer must authorize the operations, at submission
				// rather than at the writer's Prepare (sw-65vl).
				[]wf.Check[coverageApplied]{wf.Checkf("disposition-authorized", func(o coverageApplied, c wf.Ctx) error {
					if p := dispositionPlan(o, c); len(o.Operations) != 0 && p.Unavailable != "" {
						return fmt.Errorf("%s: return the disposition without operations, or apply only what the recorded scope answer authorizes", p.Unavailable)
					}
					return nil
				}).Accepts(coverageApplied{}).
					Refuses(coverageApplied{Operations: scopeGraphExampleGood}, "coverage scope answer does not authorize a tracker change: return the disposition without operations, or apply only what the recorded scope answer authorizes")})...)...)
	moreScope := covDisposition.To(covScope, "disposition applied: next request")
	stopScope := covDisposition.To(tStopped, "human scope amendment required").Ends(endsHuman)
	routeDisposition := func(o coverageApplied, c wf.Ctx) (stop, changed bool) {
		current := wf.ComputedOf(c, covScope)
		stopped := wf.ComputedOf(c, stopDecision)
		if stopped.Identity == current.Identity && stopped.Decision == string(scopeStop) {
			return true, false
		}
		humanChanged := false
		for _, decision := range []coverageScopeDisposition{wf.ComputedOf(c, applyDecision), wf.ComputedOf(c, retainDecision), wf.ComputedOf(c, parkDecision)} {
			if decision.Identity == current.Identity {
				humanChanged = decision.HumanChanged
			}
		}
		if designScope.enabled(c) {
			return false, len(o.Operations) > 0 || humanChanged
		}
		return false, o.TreeChanged || humanChanged
	}
	dispositionGrade := covDisposition.To(covDispositionScope.Prepare, "scope-grade proposed disposition operations")
	covDisposition.Route(func(o coverageApplied, c wf.Ctx) wf.Edge[CoverageDisposition] {
		stop, changed := routeDisposition(o, c)
		if designScope.enabled(c) {
			return dispositionGrade
		}
		if stop {
			return stopScope
		}
		if changed {
			return moreScope.With(scopeIndex.Inc(), scopeChanges.Inc())
		}
		return moreScope.With(scopeIndex.Inc())
	}, moreScope.With(scopeIndex.Inc()), moreScope.With(scopeIndex.Inc(), scopeChanges.Inc()), stopScope, dispositionGrade)
	dispositionDone := covDispositionScope.Done.To(covScope, "approved disposition operations verified: next request").With(scopeIndex.Inc())
	dispositionStop := covDispositionScope.Done.To(tStopped, "human scope amendment required: scoped disposition recorded").Ends(endsHuman)
	covDispositionScope.Done.Route(func(_ bool, c wf.Ctx) wf.Edge[ScopeGraphReadBack[CoverageDisposition]] {
		o := wf.OutputOf(c, covDisposition)
		effects := scopeCoverageLedgerEffects(c.Count(coverageRound)+1, o)
		stop, changed := routeDisposition(o, c)
		if stop {
			return dispositionStop.With(effects...)
		}
		if changed {
			effects = append(effects, scopeChanges.Inc())
		}
		return dispositionDone.With(effects...)
	}, dispositionDone.With(scopeCoverageLedgerDeclared()), dispositionDone.With(scopeCoverageLedgerDeclared(), scopeChanges.Inc()), dispositionStop.With(scopeCoverageLedgerDeclared()))
	nextRound := covSettled.To(cursor, "round 1 changed the tree: descend before round 2").With(coverageFinished.Inc(), coverageRound.Inc())
	lastChanged := covSettled.To(cursor, "round 2 changed the tree: descend without round 3").With(coverageFinished.Inc())
	// A later final-scope pass can discover new decomposition even after a
	// stable round. Reserve fresh artifact and decision identities for its
	// remaining coverage pass, just as the changed-tree route does.
	covDone := covSettled.To(sweep, "coverage settled").With(coverageFinished.Inc(), coverageRound.Inc())
	// A degraded round (fewer than two valid reviews) leaves a note the
	// report lists as untested scope (degradedCoverageLines).
	degradedNote := func(c wf.Ctx) wf.Effect {
		round := strconv.Itoa(c.Count(coverageRound) + 1)
		return coverageFileEffect(wf.KeyWith("coverage-degraded", wf.Template("{epicId}"), round), inRecords(coverageDegradedPath("{epicId}", round)), coverageDegradedNote(epicIDOf(c), round))
	}
	degradedDeclared := coverageFileEffect(wf.KeyOf("coverage-degraded", "{epicId}", "{round}"), inRecords(coverageDegradedPath("{epicId}", "{round}")), "{note}")
	covSettled.Route(func(o coverageApplied, c wf.Ctx) wf.Edge[CoverageSettled] {
		e := covDone
		if o.TreeChanged {
			e = lastChanged
			if c.Count(coverageRound) < 1 {
				e = nextRound
			}
		}
		if o.Degraded {
			return e.With(degradedNote(c))
		}
		return e
	}, nextRound, lastChanged, covDone, nextRound.With(degradedDeclared), lastChanged.With(degradedDeclared), covDone.With(degradedDeclared))

	// SWEEP: one Integration sweep: bead, blocked by every leaf, with the fixed
	// reason token (invariants 3 and 15). With fewer than two leaves there is
	// nothing to integrate.
	// The agent may have filed the sweep in Decompose (adopt it, never a second);
	// the edge creates one only when none exists. SweepWire then blocks it on
	// every leaf with their real ids.
	sweepBase := sweep.To(sweepWire, "sweep bead ensured")
	sweepCreate := func(slug string) wf.Effect {
		title := sweepTitlePrefix + " " + slug
		return bd.Create(bd.IssueKey("sp:{epicId}", title),
			designIssueIn("{epicId}", title, "Run the integrated checks across all leaves.", "sp:{epicId}", kindLabel(kindSweep)))
	}
	sweepDeclared := sweepBase.With(sweepCreate("{slug}"))
	wf.RouteValue(sweep, sweeps,
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[Sweep] {
			all, err := wf.Observed(c, bd.ListByLabel("sp:{epicId}"))
			if err == nil && slices.ContainsFunc(all, func(i bd.Issue) bool { return isSweep(i) && i.Status != bd.Closed }) {
				return sweepBase
			}
			return sweepDeclared
		}, sweepDeclared),
		wf.On(false, sweep.To(offer, "fewer than two leaves: no sweep")),
	)
	wireChk := graphGateRouted[SweepGated, SweepGateRepair, SweepGateSpent](graphGate, d, "{epicId}", offer, rootGate)
	// Sweep reads bd: an unavailable read stops the run (the tracker is
	// unreachable) after the ReadyProbe backoff. A write the tracker refuses
	// is repaired; when it keeps refusing, the design goes on without it.
	sweep.Retry(wf.Attempts(3, sweep.To(tStopped, "Sweep failed x3")).
		OnClassBackoff(wf.Unavailable, sweep.To(tStopped, "bd list unavailable after backoff: stop"),
			30*time.Second, time.Minute, 2*time.Minute).
		OnClass(wf.Blocked, sweep.To(trackerRepairRouted[SweepTrackerRefused, SweepTrackerRepair, SweepTrackerSpent](d, "{epicId}", sweep, offer, rootGate), TrackerRefusedLabel)))
	sweepWire.Retry(wf.Attempts(3, sweepWire.To(tStopped, "SweepWire failed x3: the sweep bead is not in the tree")).
		OnClassBackoff(wf.Unavailable, sweepWire.To(tStopped, "bd list unavailable after backoff: stop"),
			30*time.Second, time.Minute, 2*time.Minute).
		// A refused edge (hermes-ds rung 3c: the sweep blocked on its own
		// descendant) is repaired, not fatal (plan E2); when the tracker keeps
		// refusing, the edge is left out and the gap recorded.
		OnClass(wf.Blocked, sweepWire.To(trackerRepairRouted[SweepWireTrackerRefused, SweepWireTrackerRepair, SweepWireTrackerSpent](d, "{epicId}", sweepWire, wireChk, rootGate), TrackerRefusedLabel)))
	wireBase := sweepWire.To(wireChk, "sweep blocked on every leaf")
	wireDeclared := wireBase.With(
		bd.DepAddBatch(wf.KeyOf("design", "sweep-dep", "{sweep.id}"), "{sweep.id}", []bd.Blocker{{ID: "{leaf.id}", Reason: sweepDepReason("{leaf.id}")}}))
	sweepWire.Route(func(o sweepWireOut, _ wf.Ctx) wf.Edge[SweepWire] {
		if len(o.Leaves) == 0 {
			return wireBase
		}
		blockers := make([]bd.Blocker, len(o.Leaves))
		for i, id := range o.Leaves {
			blockers[i] = bd.Blocker{ID: id, Reason: sweepDepReason(id)}
		}
		return wireBase.With(bd.DepAddBatch(wf.KeyOf("design", "sweep-dep", o.SweepID), o.SweepID, blockers))
	}, wireDeclared)

	// ------------------------------------------------ S2 / S2a: the design roast
	// skipPlanRoast pre-decides the offer (D2 ROAST_R declined): the skipped
	// token is written (S2a) and the roast loop is bypassed.
	toRoast := offer.To(designRoast, "roast the design").Optional().With(
		setPhase(string(PhaseRoastDesign)), roastDesignRound.Inc(), designScheduleTracked.Inc()).When(wf.Not(skipPlanRoast))
	toSkip := offer.To(graph.Cmd, "skipPlanRoast: write the skipped token (S2a)").Optional().With(
		setPhase("{skippedToken}")).When(skipPlanRoast)
	offer.Route(func(o offerOut, _ wf.Ctx) wf.Edge[RoastOffer] {
		if o.Skip {
			return toSkip
		}
		return toRoast
	}, toSkip, toRoast)

	// The depth schedule ends the loop (designRoastCap: the round after the
	// last fix round is the roast's capped round); this visit cap is a backstop
	// past any depth, and its over edge hands the loop to RoastExit too.
	wf.MaxVisits(wf.Const(maxFixRounds+1), designRoast.To(exitRound, "cap reached"))
	designRoast.Exits(
		wf.OnExit[RoastConverged](designRoast.To(exitRound, "converged")),
		wf.OnExit[RoastNotConverged](designRoast.To(reportsArg, "findings: Step 1")),
		wf.OnExit[RoastCapped](designRoast.To(exitRound, "roast cap")),
		wf.OnExit[RoastDegraded](designRoast.To(reportsArg, "degraded round: Step 1")),
	)

	// ------------------------------------------------ Step 1
	// Round order (D2 §3): converged test, then Step 1, then thrash/cap, then the
	// branch. The ledger is rebuilt first; the step-back record must pass
	// step-back-check before anything acts on it (invariant 8).
	keysReady := reportsArg.To(keysCall, "round named, reports joined")
	coverageOnly := reportsArg.To(exitRound, "no admitted roast work: record the coverage limit")
	reportsArg.Route(func(_ reportsOut, c wf.Ctx) wf.Edge[ReportsArg] {
		if requireDesignObligation(c) && wf.ChildResult(c, designRoast).Disposition.NoAdmittedWork {
			return coverageOnly
		}
		return keysReady
	}, keysReady, coverageOnly)
	keysWritten := keysCall.To(ledgerCall.Cmd, "report keys written")
	// A round whose report is unreadable or degraded judged nothing: it is
	// never read as empty keys. An autonomous run records the gap and takes
	// the roast exit, where the ledger's open findings are routed as after
	// any round.
	roundOf := func(c wf.Ctx) int { return wf.InputOf[DesignInput](c).RoundBase + c.Count(roastDesignRound) }
	keysSpent := newStepSpent[StepKeysSpent](d, "StepKeys", rootGate, auto, "the roast report's result is unreadable or degraded", func(c wf.Ctx) string {
		return fmt.Sprintf("design roast round %d judged nothing the design can act on, so the design goes on unjudged by it", roundOf(c))
	})
	keysSpent.goesOn(exitRound, "roast round unreadable or degraded, the gap recorded: the roast exit", nil)
	keysUnreadable := keysCall.To(keysSpent.State(), "the roast report result is unreadable or degraded")
	keysCall.Retry(wf.Attempts(1, keysUnreadable))
	keysFile := func(text string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("keys-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(topKeysPath), text)
	}
	keysCall.Route(func(o topKeysOut, _ wf.Ctx) wf.Edge[StepKeys] {
		if !o.Readable {
			return keysUnreadable
		}
		return keysWritten.With(keysFile(o.Text))
	}, keysWritten.With(keysFile("")), keysUnreadable)
	ledgerCall.Route(
		wf.On(LedgerOK, ledgerCall.To(triggers, "ledger rebuilt").Optional().With(
			treeDumpEffect(wf.KeyWith("tree-dump", "step1", wf.Template("{epicId}"), wf.Template("{round}")), "{epicId}"))),
		wf.On(LedgerBadInput, ledgerCall.To(ledgerCall.Cmd, "bad input: drop the named report and retry")),
	)
	// A ledger whose triggers: line cannot be read stops the loop, as the
	// design loop's other ledger reads do: never read as "no triggers".
	triggers.Retry(wf.Attempts(1, triggers.To(tStopped, "StepTriggers failed x1: ledger triggers unreadable")).
		OnClass(wf.Unavailable, triggers.To(tStopped, "ledger unavailable: stop")))
	triggers.ThenTo(stepSelect, "ledger triggers read")
	// One arrival per design round, so cap = roastDesignRound + 1 leaves one
	// repair of a bad input per run (growing with rounds, as the code loop's
	// StepLedger); the arrival past it stops.
	wf.MaxVisits(wf.Count(roastDesignRound).Plus(wf.Const(1)), ledgerCall.To(tStopped, "ledger input never repaired"))
	// A step-back that cannot be had leaves the round without a record: an
	// autonomous run goes on to the branch, which decides local. The entry is
	// a gap like every Spent entry: the round ran without its step-back.
	step1Spent := newStepSpent[Step1Spent](d, "Step1", rootGate, auto, handBackSpent, func(c wf.Ctx) string {
		return fmt.Sprintf("round %d has no step-back record, so the round goes on as a local fix without one", roundOf(c))
	})
	step1Spent.goesOn(branch, "step-back unavailable: branch decides (local without a record)", nil)
	step1.Spec(tieredPromptFile(stateOf(d, "Step1"), SkillPrompt("super-design/step-back-prompt.md"), wf.ChildInput(), ledger,
		wf.Bound("MODE", "design"), wf.Bound("ROUND_KIND", "{roundKind}"), wf.Bound("CONFLICTS_PATH", "none"), wf.Bound("ARTIFACT", inWorktree(SpecPath)+" and the task-tree dump "+inRecords(treeDumpPath)),
		wf.Bound("LEDGER_PATH", inRecords(designLedgerPath)), wf.Bound("KEYS_FILE", inRecords(topKeysPath)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("ROOT_TOPIC", "{slug}"), wf.Bound("N", "{round}"),
		wf.Bound("ABS_PATH", "{reportPath}"), // already absolute: a {records} path
		wf.Bound("Each earlier round's step-back file", "none — first round; from round 2, the earlier rounds' *-step-back.md files in "+inRecords(""))),
		spentRetry(step1.To, step1Spent.State(), "step-back failed twice", "step-back blocked: local without a record"), StepBackResultCheck, stepBackIDsCheck(keysCall))
	// The record file is rendered from the typed result; step-back-check holds
	// it to the round's keys and ledger.
	wf.Consumes(stepCheck.Cmd, stepBack)
	// The file rides Step1File's edge, not the agent's: a failed write goes to
	// the branch (local without a record), where the agent's own Blocked route
	// stops the design.
	step1Filed := wf.NewCompute[Step1File](d, func(c wf.Ctx) (StepBackResult, error) {
		return roundStepBack(c, step1, stepBackSkipped, stepBackAgentWrites), nil
	})
	step1.Then(step1.To(step1Filed, "step-back returned").With(stepBackAgentWrites.Inc()))
	// A skipped round's record takes the seat's path (Step1File, then
	// step-back-check), so the branch and the depth schedule read it as a
	// dispatched local.
	stepDispatch := stepSelect.To(step1, "step-back dispatched")
	stepSkipped := stepSelect.To(step1Filed, "nothing open above Nit: local without a dispatch").With(stepBackSkipped.Inc())
	routeStepSelect(stepSelect, stepSkipReasons(d), stepDispatch, stepSkipped)
	// An unreadable ledger never skips: the seat is dispatched, as before.
	stepSelect.Retry(wf.Attempts(1, stepSelect.To(step1, "ledger unreadable: step-back dispatched")).
		OnClass(wf.Unavailable, stepSelect.To(step1, "ledger unavailable: step-back dispatched")))
	step1Filed.Retry(wf.Attempts(1, step1Filed.To(branch, "step-back file failed x1: local without a record")).
		OnClass(wf.Blocked, step1Filed.To(branch, "step-back file not written: local without a record")))
	step1Next := step1Filed.To(stepCheck.Cmd, "step-back written").With(stepBackRecords.Inc())
	step1File := func(r StepBackResult) wf.Effect {
		return coverageFileEffect(wf.KeyWith("step-back-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designStepBackPath), renderStepBack(r))
	}
	step1Filed.Route(func(r StepBackResult, _ wf.Ctx) wf.Edge[Step1File] { return step1Next.With(step1File(r)) }, step1Next.With(step1File(StepBackResult{})))

	// step-back-check: 0 -> branch; 3 -> one re-dispatch per round reached
	// (oncePerScope over stepBackRedispatches/roastDesignRound), else the branch decides (local without a record); 2 ->
	// fix the call and re-run, once per run. Every record written is one arrival,
	// so arrivals = records + repairs and cap = stepBackRecords + 1; a call still
	// wrong past it reaches the branch too.
	redispatch := stepCheck.To(step1, "rejected: one re-dispatch")
	rejectedTwice := stepCheck.To(branch, "rejected twice: branch decides (local without a record)")
	stepCheck.Route(
		wf.On(StepBackOK, stepCheck.To(branch, "record valid").With(stepBackValid.Inc())),
		oncePerScope(StepBackRejected, stepBackRedispatches, redispatch, rejectedTwice),
		wf.On(StepBackBadInput, stepCheck.To(stepCheck.Cmd, "bad invocation: fix the call and re-run")),
	)
	wf.MaxVisits(wf.Count(stepBackRecords).Plus(wf.Const(1)),
		stepCheck.To(branch, "step-back call never repaired: branch decides (local without a record)"))

	// Branch: local -> Fix; redesign inside -> Amend (budget: two cycles, never
	// reset); thrash -> RoastExit. The cycle is counted on the edge in.
	redesignEdge := branch.To(amend, "redesign inside").Optional().With(redesignCyclesDesign.Inc(), treeDumpEffect(wf.KeyOf("tree-dump", "amend-design", "{epicId}", "{round}"), "{epicId}"))
	frozenFixEdge := branch.To(fixItems, "scope frozen: correct existing work and escalate decomposition")
	localEdge := branch.To(fixItems, "local")
	branch.Retry(wf.Attempts(1, localEdge).OnClass(wf.Unavailable, localEdge))
	wf.RouteValue(branch, branches,
		// A forced step-back answered local was the cycle's step-back
		// (7da97693 review): designStepBackCycle rises to it, so a later
		// repeated refusal can be an impasse. An ordinary round's local answer
		// spends nothing.
		wf.OnRoute(branchLocal, func(c wf.Ctx) wf.Edge[StepBranch] {
			// Only a validated record is a step-back taken (4d4ff9ba
			// post-cap): a rejected or unwritten one spends nothing.
			done, last := schedule(c)
			if c.Count(stepBackValid) == 0 || !fixDepthOf(c, depthP).StepBackForced(done, last) {
				return localEdge
			}
			var incs []wf.Effect
			for range max(0, cycleOf(done+1)-c.Count(designStepBackCycle)) {
				incs = append(incs, designStepBackCycle.Inc())
			}
			return localEdge.With(incs...)
		}, localEdge, localEdge.With(designStepBackCycle.Inc())),
		wf.OnRoute(branchRedesign, func(c wf.Ctx) wf.Edge[StepBranch] {
			if c.Count(scopeFreezePass) > 0 {
				return frozenFixEdge
			}
			// The step-back is this cycle's: designStepBackCycle rises to it.
			done, _ := schedule(c)
			var incs []wf.Effect
			for range max(0, cycleOf(done+1)-c.Count(designStepBackCycle)) {
				incs = append(incs, designStepBackCycle.Inc())
			}
			return redesignEdge.With(incs...)
		}, redesignEdge, redesignEdge.With(designStepBackCycle.Inc()), frozenFixEdge),
		wf.On(branchThrash, branch.To(exit, "thrash")),
		wf.On(branchProductDone, branch.To(exit, "accepted design demonstrated").Optional().With(setRunField(wf.KeyOf("product-done", "design", "{round}"), "productDone", "design acceptance recorded in the step-back receipt"))),
	)

	// A fix round whose proposer or fixer cannot hand back has spent its
	// round (design_spent.go): no claim is recorded (the fixer's last accepted
	// output is an earlier round's), the round is counted and the design
	// re-roasts. While the depth schedule has a fix round left its fixer has
	// the work again; once the rounds are spent the re-roast is the capped
	// round and the ledger exit parks the open findings. Either way the entry
	// is a gap: a fix round was lost.
	fixLost := func(what string) func(wf.Ctx) string {
		return func(c wf.Ctx) string {
			done, _ := schedule(c)
			return fmt.Sprintf("fix round %d %s; the round's open design findings stay open for the next round or the ledger exit", done+1, what)
		}
	}
	proposeSpent := newStepSpent[FixProposeSpent](d, "FixPropose", rootGate, auto, handBackSpent, fixLost("has no plan, so it applied no fix"))
	type DesignFixBaseline struct{}
	type DesignFixScopePrepare struct{}
	type DesignFixScopeGrade struct{}
	type DesignFixScopeVerify struct{}
	type DesignFixScopeRedirect struct{}
	type DesignFixSpecCommit struct{}
	fixBaseline := scopedTrackerBaselineOf[DesignFixBaseline](d, rootForAdmission, "{epicId}", designScope)
	effectiveFix := func(c wf.Ctx) fixPlan {
		p := wf.OutputOf(c, propose)
		if p.Fixes != nil && c.Count(fixImpassedAt) == c.Count(fixPlanned) {
			return wf.ComputedOf(c, impasse).Plan
		}
		return p
	}
	fixHead := git.RevParse("{integrationWorktree}", "HEAD")
	d.Param("records")
	var fixRedirect *wf.Compute[DesignFixScopeRedirect, localFixScopeRedirect]
	activeFixRedirect := func(c wf.Ctx) localFixScopeRedirect {
		if fixRedirect != nil {
			note := wf.ComputedOf(c, fixRedirect)
			if note.Round == c.Count(designFixRound) {
				return note
			}
		}
		return localFixScopeRedirect{}
	}
	fixGradeInput := func(c wf.Ctx) (ScopeGradeInput, error) {
		tip, err := wf.Observed(c, fixHead)
		if err != nil {
			return ScopeGradeInput{}, err
		}
		plan := effectiveFix(c)
		if _, err := checkLocalFixScopeRedirect(activeFixRedirect(c), plan); err != nil {
			return ScopeGradeInput{}, err
		}
		input := ScopeGradeInput{Checkpoint: "design-local-fix", Head: tip, PersonRequest: designScope.request(c),
			Binding: designGraphDigest(plan), Baseline: designScope.Baseline(c)}
		if plan.Fixes == nil {
			input.UnresolvedIDs = []string{scopeFaultFixPlan}
		}
		for _, item := range plan.Fixes {
			input.Next = append(input.Next, ScopeGradeWork{ID: item.Entry, TaskID: item.Entry, Operation: "repair-design",
				Behavior: item.Change, FindingIDs: []string{item.Entry}, Paths: item.Files, CheckStatus: "unverified"})
			input.Mechanisms = append(input.Mechanisms, ScopeGradeMechanism{ID: item.Entry, TaskIDs: []string{item.Entry}, FailureIDs: []string{item.Entry}})
		}
		return input, nil
	}
	fixPrepare := wf.NewCompute[DesignFixScopePrepare](d, func(c wf.Ctx) (designFixGradeCapture, error) {
		// A proposal that breaks the scope redirect's partition is the
		// proposer's to revise: FixPropose's own check skips the partition
		// when the ledger is unreadable at submission, so it returns here
		// once (sw-ea3j). A plan the impasse narrowed is not the proposer's
		// fault and fails as before.
		if _, err := checkLocalFixScopeRedirect(activeFixRedirect(c), wf.OutputOf(c, propose)); err != nil {
			return designFixGradeCapture{}, wf.RejectOf(propose, err.Error())
		}
		req, err := fixGradeInput(c)
		return designFixGradeCapture{Request: req}, err
	}).Observes(fixHead, scopeSpec)
	fixGrade := wf.NewSub[DesignFixScopeGrade](d, scopeGradeGate(scopeEnabled), func(c wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: wf.ComputedOf(c, fixPrepare).Request}
	})
	type DesignFixScopeVerdict struct{}
	fixVerdict := wf.NewCompute[DesignFixScopeVerdict](d, func(c wf.Ctx) (scopeGateOutput, error) { return wf.ChildResult(c, fixGrade), nil })
	fixPrepare.ThenTo(fixGrade, "scope-grade the effective design fix plan")
	fixPrepare.Retry(wf.Attempts(1, fixPrepare.To(tStopped, "effective local plan unavailable for scope grading")))
	fixAccepted, fixCurrent := scopeGradeBaselineObservation(), topScopeSpecRead()
	fixVerify := wf.NewCompute[DesignFixScopeVerify](d, func(c wf.Ctx) (bool, error) {
		in, err := fixGradeInput(c)
		if err != nil || !scopeGateMatches(in, wf.ChildResult(c, fixGrade).Receipt) {
			return false, fmt.Errorf("effective design fix plan or HEAD changed after its scope grade")
		}
		if scopeEnabled {
			if err := checkScopeGateRelease(c, in, wf.ChildResult(c, fixGrade), fixAccepted, fixCurrent); err != nil {
				return false, err
			}
		}
		return true, nil
	}).Observes(fixHead, scopeSpec)
	if scopeEnabled {
		fixVerify.Observes(fixAccepted, fixCurrent)
	}
	fixVerify.ThenTo(fix, "exact approved plan: prepare the fixes")
	fixVerify.Retry(wf.Attempts(1, fixVerify.To(tStopped, "effective plan does not match the scope approval")))
	fixRedirect = wf.NewCompute[DesignFixScopeRedirect](d, func(c wf.Ctx) (localFixScopeRedirect, error) {
		return localFixScopeRedirect{Prior: effectiveFix(c), Partition: wf.ChildResult(c, fixGrade).Receipt.Partition,
			Round: c.Count(designFixRound)}, nil
	})
	fixRedirect.ThenTo(propose, "revise and cross-check the bounded design fix plan")
	wf.MaxVisits(wf.Const(scopeGradeRedirectCap), fixRedirect.To(tStopped, "design fix scope redirect budget spent"))
	fixGrade.Exits(
		wf.OnExit[ScopeGradeProceed](fixGrade.To(fixVerify, "scope-approved design fix plan")),
		wf.OnExit[ScopeGradeRedirect](fixGrade.To(fixRedirect, "return the bounded design fix partition")),
		wf.OnExit[ScopeGradeStop](fixGrade.To(fixVerdict, "scope grade stopped: read the verdict")),
	)
	// An out-of-scope verdict returns the plan to its proposer once with the
	// grader's gaps, then hands back (sw-65vl).
	fixHandBack := fixVerdict.To(tStopped, "scope grader did not release the local design fix plan").Ends(scopeGraphHandback)
	fixBack := fixVerdict.SendBack(propose, "nothing in the design fix plan is in scope: revise it", scopeVerdictReasons, wf.Const(1), fixHandBack)
	fixVerdict.Route(func(o scopeGateOutput, _ wf.Ctx) wf.Edge[DesignFixScopeVerdict] {
		if scopeVerdictStop(o) {
			return fixBack
		}
		return fixHandBack
	}, fixBack, fixHandBack)
	scopeLocalFix := fixBaseline.To(fixPrepare, "hold all design fixes for the scope grading checkpoint")
	legacyLocalFix := fixBaseline.To(fix, "fix write baseline read")
	fixBaseline.Route(func(_ trackerBaseline, c wf.Ctx) wf.Edge[DesignFixBaseline] {
		if designScope.enabled(c) {
			return scopeLocalFix
		}
		return legacyLocalFix
	}, scopeLocalFix, legacyLocalFix)
	fixGraphScope := designScope
	if scopeEnabled {
		committedSpecs := readScopeDesignSpecTree()
		fixGraphScope.SpecTree = &committedSpecs
		fixGraphScope.Reads = append(fixGraphScope.Reads, committedSpecs)
	}
	fixGraphScope.ValidatePlan = func(c wf.Ctx, p designGraphPlan, tree gateTree) error {
		if err := designScope.ValidatePlan(c, p, tree); err != nil {
			return err
		}
		o := wf.OutputOf(c, fix)
		plan := effectiveFix(c)
		for _, edit := range p.SpecEdits {
			for _, id := range edit.FindingIDs {
				if !slices.ContainsFunc(plan.Fixes, func(f plannedFix) bool {
					return id == f.Entry && slices.Contains(f.Files, edit.Path)
				}) {
					return fmt.Errorf("spec edit %s is outside the approved fix plan for %s", edit.Path, id)
				}
			}
		}
		return designFixSettlementsCheck(o, p)
	}
	fixWriter := buildScopeGraphWriter[Fix](d, "DesignFixOperations", "{epicId}", fixGraphScope, tStopped,
		func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, fixBaseline) },
		func(c wf.Ctx) designGraphPlan { return designFixGraphPlan(wf.OutputOf(c, fix)) },
		graphGate, requireDesignObligation, fix, nil)
	var fixScopedChecks []wf.Check[fixOut]
	if scopeEnabled {
		fixScopedChecks = append(scopeGraphFormCheck(true, func(o fixOut, _ wf.Ctx) designGraphPlan { return designFixGraphPlan(o) },
			requireDesignObligation, fixOut{Operations: scopeGraphExampleGood}, fixOut{Operations: scopeGraphExampleBad}, scopeGraphExampleRefusal),
			designFixSpecCheck(fixHead, *fixGraphScope.SpecTree))
		fixScopedChecks = append(fixScopedChecks, scopeGraphRedirectCheck(fixWriter, func(o fixOut, _ wf.Ctx) designGraphPlan { return designFixGraphPlan(o) },
			fixOut{Operations: scopeGraphExampleGood}, scopeGraphExampleGood)...)
	}
	fixBaseline.Retry(wf.Attempts(1, fixBaseline.To(tStopped, "fix write baseline unavailable")))
	fixAudit := trackerSpentAudit{Observe: promoTree, Active: requireDesignObligation, Baseline: func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, fixBaseline) }}
	fixSpent := newStepSpentParking[FixSpent](d, "Fix", rootGate, func(c wf.Ctx) bool { return auto(c) && !designScope.enabled(c) }, handBackSpent, func(c wf.Ctx) (string, []string, error) {
		if err := fixAudit.check(c); err != nil {
			return "", nil, err
		}
		return fixLost("handed back no fix the run can record")(c), nil, nil
	})
	fixSpent.s.Observes(promoTree)
	spentRound := func(c wf.Ctx) []wf.Effect {
		return append(scheduleBackfill(c), roastDesignRound.Inc(), designFixRound.Inc())
	}
	proposeSpent.goesOn(designRoast, "fix round spent without a plan: re-roast", spentRound, roastDesignRound.Inc(), designFixRound.Inc())
	// What the fixer left in the specs is committed, as an accepted fix's
	// edits are.
	fixSpecs := git.Commit(wf.KeyWith("design-fix-specs", wf.Template("{slug}"), wf.Template("{round}")), "{integrationWorktree}", "{slug}: design fix, round {round}", SpecDirPath).
		WithTemplateArg(wf.Template("{integrationWorktree}"), "worktree").
		WithTemplateArg(wf.Template("{slug}: design fix, round {round}"), "message").
		WithTemplateArg(wf.Template(SpecDirPath), "paths", "0")
	fixSpent.goesOn(designRoast, "fix round spent without a hand-back: commit what it left, re-roast",
		func(c wf.Ctx) []wf.Effect { return append([]wf.Effect{fixSpecs}, spentRound(c)...) }, fixSpecs, roastDesignRound.Inc(), designFixRound.Inc())
	for _, s := range []wf.State{proposeSpent.State(), fixSpent.State()} {
		wf.Measure(s, "the depth schedule's fix rounds minus designFixRound: the edge to the re-roast raises the counter, and with the rounds spent the roast is capped and the loop leaves by the ledger exit")
	}

	// FIX: one task per finding or cluster (flag triple, sweep edge), then a
	// re-roast; the round counter rises on the edge back into the roast.
	fix.Spec(tieredPromptFile(stateOf(d, "Fix"), SkillPrompt("super-design/design-fix-prompt.md"), runBriefInput(briefFixer), scopeGraderInput(scopeEnabled), wf.As("decompositionFrozen", wf.Out(frozen)), wf.ChildInput(), ledger,
		wf.Bound("OVERRIDES_PATH", inRecords(designOverridesPath)), wf.Bound("STEP_BACK_PATH", inRecords(designStepBackPath)),
		wf.Bound("REPORT_PATHS", "{reports}"), wf.Bound("RECORDS_PATH", inRecords("")), wf.Bound("ROOT_EPIC_ID", "{epicId}"),
		wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)), wf.Bound("LEDGER_WORK_ITEMS", inRecords(LedgerWorkItemsPath)), wf.Bound("PLAN_PATH", inRecords(designFixPlanPath)),
		// The gate lines an earlier repair could not clear reach the fix
		// round as work, through the ledger they were recorded in.
		wf.Bound("GATE_GAPS_PATH", inRecords(promoLedgerPath)), wf.As("SCOPE_REDIRECT", wf.Out(fixWriter.Redirect))),
		spentRetry(fix.To, fixSpent.State(), "fix failed twice", "fix blocked: the round is spent"), append([]wf.Check[fixOut]{graphGateCheckWithMode(graphGate, boundEpic[fixOut], fixOut{}, designScope,
			trackerAdmission(func(o fixOut) ([]WorkItem, []graphEdge) { return o.Items, o.Edges },
				requireDesignObligation, func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, fixBaseline) }, func(fixOut, wf.Ctx) string { return "" })),
			frozenScopeCheck(scopeRawTree, fixOut{}),
			wf.Checkf("fix-follows-plan", func(o fixOut, c wf.Ctx) error {
				// Only a run adopted mid-fix from before the proposal step has
				// no plan to hold the pass to: it never recorded a proposal (a
				// recorded one always holds a fixes array, empty or not).
				p := effectiveFix(c)
				if p.Fixes == nil {
					return nil
				}
				l, err := observedLedger(c, planLedger)
				if err != nil {
					return fmt.Errorf("%w: the design ledger could not be read: %v; this is not your result's fault; tell your coordinator", wf.ErrUnavailable, err)
				}
				return fixAgainstPlan(o, p, l)
			}).Observes(planLedger).
				Accepts(fixOut{Fixed: true, Claimed: []string{"0000000000a1"}},
					wf.ExampleOutputOf(propose, fixPlan{Fixes: []plannedFix{{Entry: "0000000000a1", Change: "c", Files: []string{}}}}),
					wf.ExampleComputedOf(impasse, fixImpasseOut{Plan: fixPlan{Fixes: []plannedFix{{Entry: "0000000000a1", Change: "c", Files: []string{}}}}}),
					wf.ExampleObserved(planLedger, shell.Result{Stdout: ""})).
				Refuses(fixOut{Fixed: true, Claimed: []string{"0000000000b2"}},
					"the fix pass went outside the cross-checked plan ("+designFixPlanPath+"): claimed 0000000000b2; settle only the plan's entries, and leave a work item the plan does not hold unsettled",
					wf.ExampleOutputOf(propose, fixPlan{Fixes: []plannedFix{}}),
					wf.ExampleComputedOf(impasse, fixImpasseOut{Plan: fixPlan{Fixes: []plannedFix{}}}),
					wf.ExampleObserved(planLedger, shell.Result{Stdout: ""}))}, fixScopedChecks...)...)

	// PROPOSE: the plan, written to the records on the way to the cross-check;
	// the proposer changes nothing.
	propose.Spec(tieredPromptFile(stateOf(d, "FixPropose"), SkillPrompt("super-design/fix-propose-prompt.md"), runBriefInput(briefFixer), wf.ChildInput(),
		wf.Bound("LEDGER_WORK_ITEMS", inRecords(LedgerWorkItemsPath)), wf.Bound("LEDGER_PATH", inRecords(designLedgerPath)),
		wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)), wf.Bound("STEP_BACK_PATH", inRecords(designStepBackPath)),
		wf.Bound("REPORT_PATHS", "{reports}"), wf.Bound("RECORDS_PATH", inRecords("")), wf.As("SCOPE_REDIRECT", wf.Out(fixRedirect))),
		spentRetry(propose.To, proposeSpent.State(), "fix proposal failed twice", "fix proposal blocked: the round is spent"),
		wf.Checkf("fix-plan", func(p fixPlan, c wf.Ctx) error {
			if err := checkFixPlan(p); err != nil {
				return err
			}
			l, err := observedLedger(c, planLedger)
			if err != nil {
				return nil // an unreadable ledger is not the proposer's to fix; the structural check stands
			}
			l.requireObligation = requireDesignObligation(c)
			skipped, err := checkLocalFixScopeRedirect(activeFixRedirect(c), p)
			if err != nil {
				return err
			}
			if len(skipped) > 0 {
				l.Entries = slices.DeleteFunc(l.Entries, func(entry LedgerEntry) bool { return skipped[entry.ID] })
			}
			return planCoverage(p, l)
		}).Observes(planLedger).
			Accepts(fixPlan{Fixes: []plannedFix{}}, wf.ExampleObserved(planLedger, shell.Result{Stdout: ""})).
			Refuses(fixPlan{Fixes: []plannedFix{{Entry: "0000000000a1"}}}, "fix for 0000000000a1 states no change", wf.ExampleObserved(planLedger, shell.Result{Stdout: ""})))
	planFile := func(p fixPlan) wf.Effect {
		b, _ := json.Marshal(p)
		return coverageFileEffect(wf.KeyWith("fix-plan", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designFixPlanPath), string(b))
	}
	planDeclared := coverageFileEffect(wf.KeyWith("fix-plan", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designFixPlanPath), "{plan}")
	proposed := propose.To(crossCheck, "plan written: cross-check it").With(fixPlanned.Inc())
	propose.Route(func(p fixPlan, _ wf.Ctx) wf.Edge[FixPropose] { return proposed.With(planFile(p)) }, proposed.With(planDeclared))

	// CROSS-CHECK: a fresh reviewer reads the plan and the ledger by path. A
	// cross-check that fails is recorded as unavailable and the plan applies;
	// it never stops the run.
	unavailableNote := coverageFileEffect(wf.KeyWith("fix-cross-check-off", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designCrossCheckOffPath),
		"- [degraded] a design fix round's plan cross-check was unavailable, so that round's plan was applied unchecked\n")
	crossCheck.Spec(tieredPromptFile(stateOf(d, "FixCrossCheck"), SkillPrompt("super-design/fix-cross-check-prompt.md"), wf.ChildInput(),
		wf.Bound("PLAN_PATH", inRecords(designFixPlanPath)), wf.Bound("LEDGER_PATH", inRecords(designLedgerPath)),
		wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)), wf.Bound("PREVIOUS_REFUSALS_PATH", inRecords(designFixRefusalsPath))),
		wf.Attempts(2, crossCheck.To(fixBaseline, "cross-check failed twice: unavailable, apply the plan").With(unavailableNote)).
			OnClass(wf.Blocked, crossCheck.To(fixBaseline, "cross-check blocked: unavailable, apply the plan").With(unavailableNote)),
		wf.Checkf("cross-check", func(o crossCheckOut, c wf.Ctx) error {
			if err := checkCrossCheck(o, wf.OutputOf(c, propose)); err != nil {
				return err
			}
			l, err := observedLedger(c, planLedger)
			if err != nil {
				return nil
			}
			return conflictsAgainst(o, l)
		}).Observes(planLedger).
			Accepts(crossCheckOut{Conflicts: []planConflict{}}, wf.ExampleOutputOf(propose, fixPlan{Fixes: []plannedFix{}}), wf.ExampleObserved(planLedger, shell.Result{Stdout: ""})).
			Refuses(crossCheckOut{Conflicts: []planConflict{{Fix: "x", Reopens: "y", Reason: "z"}}}, `conflict 1 names fix "x", which the plan does not hold`, wf.ExampleOutputOf(propose, fixPlan{Fixes: []plannedFix{}}), wf.ExampleObserved(planLedger, shell.Result{Stdout: ""})))
	crossCheck.ThenTo(conflicts, "plan cross-checked")

	// No conflict applies the plan; a conflict is an early step-back while the
	// cycle has one, else an impasse.
	conflictsFile := func(c wf.Ctx) wf.Effect {
		return coverageFileEffect(wf.KeyWith("fix-conflicts", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designFixConflictsPath), renderConflicts(wf.OutputOf(c, crossCheck).Conflicts))
	}
	toConflictSB := conflicts.To(conflictSB, "conflicts: an early step-back (the cycle's)")
	wf.RouteValue(conflicts, conflictRoutes,
		wf.On(conflictApply, conflicts.To(fixBaseline, "no conflicts: apply the plan")),
		wf.OnRoute(conflictStepBack, func(c wf.Ctx) wf.Edge[FixConflicts] { return toConflictSB.With(conflictsFile(c)) },
			toConflictSB.With(coverageFileEffect(wf.KeyWith("fix-conflicts", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designFixConflictsPath), "{conflicts}"))),
		wf.On(conflictImpasse, conflicts.To(impasse, "conflicts with no step-back left: an impasse")))

	// IMPASSE: the conflicting fixes leave the plan and their findings are
	// escalated "conflicts with <entry>: <reason>" for a decision at the
	// ledger exit (set aside in an autonomous run); the rest applies.
	impasseBase := impasse.To(fixBaseline, "impasse: conflicting fixes escalated, the rest applies")
	impasse.Retry(wf.Attempts(1, impasse.To(tStopped, "FixImpasse failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, impasse.To(tStopped, "ledger unavailable: stop")).
		OnClass(wf.Blocked, impasse.To(tStopped, "ledger or plan write failed: make the run's records dir writable, then resume").Ends(endsEnvironment)))
	impasse.Route(func(o fixImpasseOut, c wf.Ctx) wf.Edge[FixImpasse] {
		effs := []wf.Effect{ledgerWriteEffect(wf.KeyWith("ledger", "fix-impasse", wf.Template("{round}"), strconv.Itoa(o.Ledger.Seq)), o.Ledger), planFile(o.Plan),
			coverageFileEffect(wf.KeyWith("fix-refusals", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designFixRefusalsPath), renderRefusals(o.Round, o.Refused))}
		for range max(0, c.Count(fixPlanned)-c.Count(fixImpassedAt)) {
			effs = append(effs, fixImpassedAt.Inc())
		}
		return impasseBase.With(effs...)
	}, impasseBase.With(ledgerWriteEffect(wf.KeyWith("ledger", "fix-impasse", wf.Template("{round}"), wf.Template("{seq}")), NewLedger()), planDeclared,
		coverageFileEffect(wf.KeyWith("fix-refusals", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designFixRefusalsPath), "{refusals}"), fixImpassedAt.Inc()))

	// THE EARLY STEP-BACK: the step-back prompt with the conflicts; a valid
	// redesign is the cycle's step-back (the Amend edge raises
	// designStepBackCycle), anything else an impasse.
	// A blocked conflict step-back is an impasse, as one that failed twice
	// is; a failed write of its record is the environment's and stops.
	conflictBlocked := wf.NewCompute[ConflictStepBackBlocked](d, func(c wf.Ctx) (bool, error) { return effectFault(c) != "", nil })
	conflictBlocked.RouteCases(wf.Cases(func(b bool) bool { return b }, wf.NewEnum(d, "conflict-step-back-fault", true, false),
		wf.On(false, conflictBlocked.To(impasse, "conflict step-back blocked: an impasse")),
		wf.On(true, conflictBlocked.To(tStopped, "ConflictStepBack: "+effectFaultLabel).Ends(endsEnvironment))))
	conflictSB.Spec(tieredPromptFile(stateOf(d, "ConflictStepBack"), SkillPrompt("super-design/step-back-prompt.md"), wf.ChildInput(), ledger,
		wf.Bound("MODE", "design"), wf.Bound("ROUND_KIND", roundKindForced), wf.Bound("CONFLICTS_PATH", inRecords(designFixConflictsPath)),
		wf.Bound("ARTIFACT", inWorktree(SpecPath)+" and the task-tree dump "+inRecords(treeDumpPath)),
		wf.Bound("LEDGER_PATH", inRecords(designLedgerPath)), wf.Bound("KEYS_FILE", inRecords(topKeysPath)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("ROOT_TOPIC", "{slug}"), wf.Bound("N", "{round}"),
		wf.Bound("ABS_PATH", "{reportPath}"),
		wf.Bound("Each earlier round's step-back file", "this round's in "+inRecords(designStepBackPath)+"; the earlier rounds' *-step-back.md files in "+inRecords(""))),
		wf.Attempts(2, conflictSB.To(impasse, "conflict step-back failed twice: an impasse")).
			OnClass(wf.Blocked, conflictSB.To(conflictBlocked, "conflict step-back blocked, or its record not written")), StepBackResultCheck, stepBackIDsCheck(keysCall))
	conflictWritten := conflictSB.To(conflictCheck.Cmd, "conflict step-back written")
	conflictSB.Route(func(r StepBackResult, _ wf.Ctx) wf.Edge[ConflictStepBack] {
		return conflictWritten.With(coverageFileEffect(wf.KeyWith("conflict-step-back-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designStepBackPath), renderStepBack(r)))
	}, conflictWritten.With(coverageFileEffect(wf.KeyWith("conflict-step-back-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(designStepBackPath), "{record}")))
	conflictCheck.Route(
		wf.On(StepBackOK, conflictCheck.To(conflictBranch, "conflict step-back valid")),
		wf.On(StepBackRejected, conflictCheck.To(impasse, "conflict step-back rejected: an impasse")),
		wf.On(StepBackBadInput, conflictCheck.To(impasse, "conflict step-back check bad invocation: an impasse")),
	)
	wf.Measure(conflictBranch, "N - designStepBackCycle: ConflictBranch reaches Amend only through FixConflicts' step-back route, taken while StepBackAllowed (the cycle of the round about to run is above designStepBackCycle and at most N), and that edge raises designStepBackCycle to it")
	conflictLocal := conflictBranch.To(impasse, "no design change: an impasse")
	conflictBranch.Retry(wf.Attempts(1, conflictLocal).OnClass(wf.Unavailable, conflictLocal))
	conflictRedesign := conflictBranch.To(amend, "redesign: the cycle's step-back").Optional().With(redesignCyclesDesign.Inc(),
		treeDumpEffect(wf.KeyOf("tree-dump", "amend-design", "{epicId}", "{round}"), "{epicId}"))
	conflictBranch.RouteCases(wf.Cases(func(b stepBranchKind) stepBranchKind { return b }, wf.NewEnum(d, "conflict-redesign", branchRedesign, branchLocal, branchProductDone),
		wf.On(branchProductDone, conflictBranch.To(exit, "accepted design demonstrated during conflict review")),
		wf.OnRoute(branchRedesign, func(c wf.Ctx) wf.Edge[ConflictBranch] {
			done, _ := schedule(c)
			var incs []wf.Effect
			for range max(0, cycleOf(done+1)-c.Count(designStepBackCycle)) {
				incs = append(incs, designStepBackCycle.Inc())
			}
			return conflictRedesign.With(incs...)
		}, conflictRedesign, conflictRedesign.With(designStepBackCycle.Inc())),
		// A step-back that found no design change still was the cycle's:
		// designStepBackCycle rises to it (as the code loop).
		wf.OnRoute(branchLocal, func(c wf.Ctx) wf.Edge[ConflictBranch] {
			done, _ := schedule(c)
			var incs []wf.Effect
			for range max(0, cycleOf(done+1)-c.Count(designStepBackCycle)) {
				incs = append(incs, designStepBackCycle.Inc())
			}
			return conflictLocal.With(incs...)
		}, conflictLocal, conflictLocal.With(designStepBackCycle.Inc()))))
	// The agent files the fix tasks itself (the prompt says so; fixOut carries no
	// finding data to expand). DesignFixClaims records its claims in the ledger
	// on the edge into the re-roast, which raises the round. The declared
	// candidate keeps the typed per-finding bead for render and hash.
	// The fix amends specs inline in the integration worktree (prompt step 3):
	// commit them on the way out, so no later merge meets them uncommitted
	// (h3c: eleven inline spec fixes were never committed and were lost). A
	// round that edited no spec commits nothing.
	fixNext := fix.To(fixClaims, "fixed: record the claims").With(fixSpecs)
	fixScopeOperations := fix.To(fixWriter.Prepare, "scope-grade the exact tracker fix delta")
	fix.Route(func(_ fixOut, c wf.Ctx) wf.Edge[Fix] {
		if designScope.enabled(c) {
			return fixScopeOperations
		}
		return fixNext
	}, fixScopeOperations, fixNext)
	fixCommit := wf.NewCompute[DesignFixSpecCommit](d, func(c wf.Ctx) (string, error) {
		tip, err := wf.Observed(c, fixHead)
		capture := wf.ComputedOf(c, fixWriter.Prepare)
		if err != nil || tip != capture.Input.Head {
			return "", fmt.Errorf("approved design fix head changed before spec commit")
		}
		return tip, nil
	}).Observes(fixHead)
	fixWriter.Done.ThenTo(fixCommit, "approved design operations verified")
	fixCommit.Retry(wf.Attempts(1, fixCommit.To(tStopped, "approved design spec commit unavailable")).
		OnClass(wf.Blocked, fixCommit.To(tStopped, "approved design spec commit failed")))
	claimsAfterScope := fixCommit.To(fixClaims, "approved design fixes committed: record the claims")
	fixCommit.Route(func(head string, c wf.Ctx) wf.Edge[DesignFixSpecCommit] {
		edits := wf.ComputedOf(c, fixWriter.Prepare).Plan.SpecEdits
		if len(edits) == 0 {
			return claimsAfterScope
		}
		return claimsAfterScope.With(scopeDesignSpecCommitEffect(head, edits))
	}, claimsAfterScope, claimsAfterScope.With(scopeDesignSpecCommitEffect("reviewed-head", nil)))
	claimsBase := fixClaims.To(designRoast, "fixed: re-roast")
	fixClaims.Route(func(l Ledger, c wf.Ctx) wf.Edge[DesignFixClaims] {
		return claimsBase.With(append(scheduleBackfill(c), ledgerWriteEffect(wf.KeyWith("ledger", "design-fix", wf.Template("{round}"), strconv.Itoa(l.Seq)), l), roastDesignRound.Inc(), designFixRound.Inc())...)
	}, claimsBase.With(
		bd.Create(wf.KeyWith("bd", wf.Template("sp:{epicId}"), wf.Template("fix-design-{round}: {finding.title}")),
			designIssueIn("{epicId}", "fix-design-{round}: {finding.title}", "{finding.description}", "sp:{epicId}")),
		ledgerWriteEffect(wf.KeyWith("ledger", "design-fix", wf.Template("{round}"), wf.Template("{seq}")), NewLedger()), roastDesignRound.Inc(), designFixRound.Inc()))

	// An applied amendment has already used its scoped review and fix batch.
	// Count its dispatched roast and settle the closed design loop.
	amendRounds := wf.NewCompute[AmendRounds](d, func(c wf.Ctx) (int, error) { return wf.ChildResult(c, amend).AmendRounds, nil })
	type AmendUnfiledState struct{}
	amendUnfiled := wf.NewCompute[AmendUnfiledState](d, func(c wf.Ctx) (amendUnfiledOut, error) {
		r := wf.ChildResult(c, amend)
		switch {
		case r.Uncommitted != "":
			return amendUnfiledOut{State: r.Uncommitted}, nil
		case len(r.Filed) > 0:
			return amendUnfiledOut{State: "filed", Note: "Amendment stopped after filing " + strings.Join(r.Filed, ", ") + "; epic " + r.Reopened +
				" reopened for them; their wiring was not written"}, nil
		}
		return amendUnfiledOut{}, nil
	})
	settleAmend := amendRounds.To(designExit.Check, "amend applied: settle the design ledger")
	settleAmendDeclared := settleAmend.With(roastDesignRound.Inc(), redesignsApplied.Inc(), designFixRound.Inc())
	amendRounds.Route(func(rounds int, c wf.Ctx) wf.Edge[AmendRounds] {
		return settleAmend.With(amendRoundIncs(roastDesignRound, rounds,
			append(scheduleBackfill(c), redesignsApplied.Inc(), designFixRound.Inc())...)...)
	}, settleAmendDeclared)
	amend.Exits(
		wf.OnExit[RedesignApplied](amend.To(amendRounds, "amend applied: count its rounds")),
		wf.OnExit[RedesignAborted](amend.To(fixItems, "amend aborted: local fix")),
		wf.OnExit[RedesignThrash](amend.To(exit, "thrash")),
		wf.OnExit[RedesignUnfiled](amend.To(amendUnfiled, "amendment ended unfiled: say what it left")),
	)
	// The hand-back says what the amendment left: committed specs with work
	// unfiled, or nothing committed because scope grading stopped it (sw-cl86).
	// The hand-back names the tasks the cycle had already filed and the
	// epic it reopened, and never claims nothing was filed when something
	// was (sw-cl86).
	unfiledSome := amendUnfiled.To(tStopped, "specs committed, tasks filed but the cycle did not finish: stop, the hand-back names them (resume replays specs-committed)")
	amendUnfiled.RouteCases(wf.Cases(func(o amendUnfiledOut) string { return o.State }, wf.NewEnum(d, "amend-unfiled-state", "", "filed", "restored", "quarantined"),
		wf.On("", amendUnfiled.To(tStopped, "specs committed, beads not filed: stop (resume replays specs-committed)")),
		wf.OnRoute("filed", func(c wf.Ctx) wf.Edge[AmendUnfiledState] {
			return unfiledSome.With(setRunField(wf.KeyOf("amend-unfiled", "{slug}", "{round}"), "amendUnfiled", wf.ComputedOf(c, amendUnfiled).Note))
		}, unfiledSome.With(setRunField(wf.KeyOf("amend-unfiled", "{slug}", "{round}"), "amendUnfiled", "{amendUnfiled}"))),
		wf.On("restored", amendUnfiled.To(tStopped, "scope grading stopped the amendment before its specs commit: draft restored, nothing committed or filed")),
		wf.On("quarantined", amendUnfiled.To(tStopped, "scope grading stopped the amendment and its draft could not be restored: nothing committed or filed, draft quarantined")),
	))
	// The branch takes a redesign only while the depth schedule allows one
	// (StepBackAllowed: at most N); the visit cap is a backstop past any depth.
	wf.MaxVisits(wf.Const(MaxFixDepthCycles), amend.To(fixItems, "redesign budget spent: park, local fix"))

	// ------------------------------------------------ ROAST_EXIT
	// clear and capped -> the ledger exit. Exhaustion never stops the run
	// (fix-loop-depth §5): with the depth schedule spent, the exit parks every
	// open design finding ("fix budget spent (round N)") in every mode, and
	// report.md and the finish menu show them. thrash -> the CappedGate
	// (another round cannot help): autonomous parks and proceeds; otherwise
	// the person is asked and may stop the run. The gate's stop answer is the
	// only way to DesignCappedBlocking, and no policy rule gives it.
	parkSpent := exit.To(designExit.Check, "fix budget spent: the ledger exit parks the open findings")
	thrashGate := exit.To(capped, "thrash: no further round").Optional()
	wf.RouteValue(exit, exits,
		wf.On(exitClear, exit.To(designExit.Check, "clear: the ledger exit")),
		wf.On(exitCapped, parkSpent),
		wf.On(exitThrash, thrashGate),
	)
	capped.Answers(
		wf.On(cappedStop, capped.To(tCapped, "capped-blocking: stop").Ends(wf.Stopped, endsCap)),
		wf.On(cappedProceed, capped.To(designExit.Check, "park and proceed: the ledger exit")),
	)

	// ------------------------------------------------ GRAPH_PASS and DESIGN_READY
	// graph-shape feeds the parallelism judge; the pass is advisory, so a
	// script failure skips it rather than stopping the design. Safe changes are
	// applied (Mode B / autonomous) and recorded as the `graph-pass:` line.
	graph.Route(
		wf.On(DesignJQOK, graph.To(graphBrief, "shape computed")),
		wf.On(DesignJQBadInput, graph.To(ready, "graph-shape failed: pass skipped")),
		wf.On(DesignJQUnavailable, graph.To(ready, "jq unavailable: pass skipped")),
	)
	graphBrief.Then(graphBrief.To(judge, "shape read").Optional().With(treeDumpEffect(wf.KeyOf("tree-dump", "graph", "{epicId}"), "{epicId}")))
	graphBrief.Retry(wf.Attempts(1, graphBrief.To(ready, "graph-shape unreadable: pass skipped")))
	// The judge's added edges are applied by GraphPassApply, then the tree is
	// gated again. The adds ride the apply step's edge, not the judge's: a
	// failed add stops the design (the default Blocked route), where the
	// judge's own Blocked route would skip the pass.
	passApply := wf.NewCompute[GraphPassApply](d, func(c wf.Ctx) (graphProposal, error) {
		o := wf.OutputOf(c, judge)
		if wf.InputOf[DesignInput](c).Options.RequireObligation {
			o.Adds = slices.DeleteFunc(slices.Clone(o.Adds), func(e graphEdge) bool { return !e.Obligation.complete() })
			o.Applied = len(o.Adds)
		}
		if designScope.enabled(c) {
			tree, err := readGateTree(c, gateTreeObs("{epicId}"))
			if err != nil {
				return graphProposal{}, err
			}
			o.Baseline = scopedTrackerBaseline(tree)
		}
		return o, nil
	}).Observes(gateTreeObs("{epicId}"))
	judge.ThenTo(passApply, "graph pass proposed")
	judgeChk := graphGateRouted[GraphPassGated, GraphPassGateRepair, GraphPassGateSpent](graphGate, d, "{epicId}", ready, rootGate)
	applyNext := passApply.To(judgeChk, "graph pass recorded")
	// A scope redirect returns the proposal to the judge, which revises it
	// within the partition; the revised edges are graded again (sw-cl86).
	graphScopePass := buildScopeGraphWriter[GraphPassApply](d, "GraphPassApply", "{epicId}", designScope, tStopped,
		func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, passApply).Baseline },
		func(c wf.Ctx) designGraphPlan { return graphPassPlan(wf.ComputedOf(c, passApply), false) }, graphGate, requireDesignObligation, judge, nil)
	judge.Spec(tieredPromptFile(stateOf(d, "GraphJudge"), SkillPrompt("super-design/graph-pass-prompt.md"), wf.ChildInput(), spec,
		wf.Bound("ROOT_TOPIC", "{slug}"), wf.Bound("GRAPH_SHAPE_OUTPUT", "{graphShape}"),
		wf.Bound("DUMP_PATH", inRecords(treeDumpPath)),
		wf.Bound("EDGE_RULES_PATH", "{assets}/super-design/edge-rules.md"), wf.As("SCOPE_REDIRECT", wf.Out(graphScopePass.Redirect))),
		wf.Attempts(2, judge.To(ready, "graph judge failed: pass skipped")).
			OnClass(wf.Blocked, judge.To(ready, "graph judge blocked: pass skipped")),
		append([]wf.Check[graphProposal]{graphEdgesCheck("{epicId}"), frozenScopeCheck(scopeRawTree, graphProposal{})},
			slices.Concat(scopeGraphFormCheck(scopeEnabled, func(o graphProposal, c wf.Ctx) designGraphPlan { return graphPassPlan(o, requireDesignObligation(c)) }, nil,
				graphProposal{Adds: []graphEdge{{Dependent: "spw-example.2", Blocker: "spw-example.1", Artifact: "api"}}},
				graphProposal{Adds: []graphEdge{{Dependent: "spw-example.2", Blocker: "spw-example.1"}}},
				"invalid add-dependency spw-example.2 -> spw-example.1: it needs the consumed artifact and, when obligations are required, a complete obligation"),
				scopeGraphRedirectCheck(graphScopePass, func(o graphProposal, c wf.Ctx) designGraphPlan {
					return graphPassPlan(o, wf.InputOf[DesignInput](c).Options.RequireObligation)
				},
					graphPassExampleGood, graphPassPlan(graphPassExampleGood, false).Ops))...)...)
	graphPassGraded := passApply.To(graphScopePass.Prepare, "scope-grade proposed graph dependencies")
	graphScopePass.Done.ThenTo(judgeChk, "approved graph pass dependencies verified")
	passApply.Retry(wf.Attempts(1, passApply.To(tStopped, "graph pass not recorded")).
		OnClass(wf.Blocked, passApply.To(trackerRepairRouted[GraphPassTrackerRefused, GraphPassTrackerRepair, GraphPassTrackerSpent](d, "{epicId}", passApply, judgeChk, rootGate), TrackerRefusedLabel)))
	addEdge := func(e graphEdge) wf.Effect {
		return bd.DepAdd(wf.KeyOf("graph-pass", "dep", e.Dependent, e.Blocker), e.Dependent, e.Blocker,
			"blocked-by "+e.Blocker+": consumes "+e.Artifact)
	}
	passApply.Route(func(o graphProposal, c wf.Ctx) wf.Edge[GraphPassApply] {
		if designScope.enabled(c) {
			return graphPassGraded
		}
		effs := make([]wf.Effect, len(o.Adds))
		for i, e := range o.Adds {
			effs[i] = addEdge(e)
		}
		return applyNext.With(effs...)
	}, graphPassGraded, applyNext.With(addEdge(graphEdge{Dependent: "{add.dependent}", Blocker: "{add.blocker}", Artifact: "{add.artifact}"})))

	// DESIGN_READY: planOneShot and not autonomous stops for design review
	// Recheck the complete tree after coverage, roast fixes and graph edits.
	// The same admission Compute owns all limits, including this final pass.
	ready.Then(ready.To(cursor, "check final scope before design exit").With(scopeFinal.Inc()))

	return wf.Typed[DesignInput, DesignResult](d)
}

// promoIssuesParkedLabel is the label of the edge a promotion review's
// ISSUES takes once the depth's fix rounds are spent: the findings are parked
// in the promotion ledger and the review's verdicts applied.
const promoIssuesParkedLabel = "promotion ISSUES parked after the depth's fix rounds: apply the settled verdicts"

// promoStepBackMode is the REPAIR_MODE of a forced step-back round at a
// design level (fix-loop-depth §3, vision Q1).
func promoStepBackMode(level, ledger string) string {
	return "STEP-BACK: this round regenerates the decomposition of " + level + "; it does not patch it." + promoLedgerRead(ledger) +
		" Then read the original input again (the goal and the spec). Find the decomposition decision the recurring findings trace back to, replace it with one true to the original input, and refile this level's children for the new decomposition: adopt a child it keeps by title and spec and file the new ones. Never close a child yourself: list every child the new decomposition drops, by id, in the result's `drop`. The engine records that plan and closes a dropped child only while it is unstarted; a claimed or started child, or one with started, merged or claimed work below it, is kept whatever the plan says, so the new decomposition must still hold together with it. Append exactly one line to the ledger: 'step-back: redesign — <the decision changed and what replaced it>'. If the ledger shows no design-level cause, repair the findings as an ordinary round instead, drop nothing, and append 'step-back: local — <the ledger's recurrence pattern that shows it>'."
}

// promoStopOut is PromoStopWrite's output: the parked review's open findings.
// promoRoundOut is PromoRoundOpen's output: the review's findings and
// whether the depth schedule makes this fix round a step-back.
type promoRoundOut struct {
	Baseline trackerBaseline `json:"baseline,omitzero"`
	Issues   []string        `json:"issues"`
	StepBack bool            `json:"stepBack"`
}

type promoStopOut struct {
	Issues []string `json:"issues"`
}

// The step-back's ROUND_KIND (reportsOut.RoundKind).
const (
	roundKindOrdinary = "ordinary round"
	roundKindForced   = "forced step-back round"
)

// designRoastCap is the design roast's Cap for the round at iteration: that
// round itself once the depth schedule's fix rounds are spent (done of them),
// so a round that does not converge there returns Capped and the loop parks;
// 0 (no cap) while a fix round is left. Convergence is judged first.
func designRoastCap(iteration int, depth FixDepth, done int) int {
	if depth.Step(done) == fixPark {
		return iteration
	}
	return 0
}

// graphPassPlan is the graph pass's proposal: one add-dependency per added
// edge. Under required obligations the apply drops an edge without one, so
// the judge's submission is checked on the edges that remain.
var graphPassExampleGood = graphProposal{Adds: []graphEdge{{Dependent: "spw-example.2", Blocker: "spw-example.1", Artifact: "api",
	Obligation: &Obligation{Requirement: "R1", Failure: "the consumer runs first", DirectCheck: "run the consumer after the producer"}}}}

func graphPassPlan(o graphProposal, requireObligation bool) designGraphPlan {
	var p designGraphPlan
	for _, e := range o.Adds {
		if requireObligation && !e.Obligation.complete() {
			continue
		}
		p.Ops = append(p.Ops, designGraphOp{Kind: "add-dependency", ID: e.Dependent, Endpoint: e.Blocker, Artifact: e.Artifact,
			Behavior: "Wait for the task that produces " + e.Artifact + ".", Obligation: e.Obligation})
	}
	return p
}

func scopeCoveragePlan(o coverageApplied, adoptedHumanChange bool) designGraphPlan {
	p := designGraphPlan{Ops: o.Operations, RecordBinding: designGraphDigest(o)}
	if err := validateScopeCoverageDispositions(o, adoptedHumanChange); err != nil {
		p.Unavailable = err.Error()
		return p
	}
	if coverageLegacyWrite(o) {
		p.Unavailable = "coverage returned a legacy writer result without the exact tracker proposal"
	}
	return p
}

// coverageLegacyWrite reports a coverage result in the ordinary writer's
// shape: legacy items or edges, or a changed tree with no proposed operations.
func coverageLegacyWrite(o coverageApplied) bool {
	return len(o.Items) != 0 || len(o.Edges) != 0 || (o.TreeChanged && len(o.Operations) == 0)
}

// coverageScopedShapeCheck refuses, at submission, a scope-graded coverage
// result in the ordinary writer's shape, so the live agent restores any
// direct writes and resubmits its proposal (the read-back audit would
// otherwise quarantine the round).
func coverageScopedShapeCheck(enabled bool) []wf.Check[coverageApplied] {
	if !enabled {
		return nil
	}
	const refusal = "scope grading is on: this lane proposes and does not write. If you already changed a bead or the spec in this attempt, restore each to the text and links you found, then return each intended tracker write in operations, leave items and edges empty and treeChanged false, and record ledger lines as dispositions"
	return []wf.Check[coverageApplied]{wf.Checkf("coverage-scoped-proposal", func(o coverageApplied, _ wf.Ctx) error {
		if coverageLegacyWrite(o) {
			return fmt.Errorf("%s", refusal)
		}
		return nil
	}).Accepts(coverageApplied{}).
		Accepts(coverageApplied{Operations: []designGraphOp{{Kind: "add-dependency", ID: "spw-example.2", Endpoint: "spw-example.1", Artifact: "api", Behavior: "orders the consumer after its producer"}}}).
		Refuses(coverageApplied{TreeChanged: true}, refusal)}
}

type scopeCoverageDisposition struct {
	Kind        string `json:"kind" maxlen:"2000"`
	Subject     string `json:"subject" maxlen:"2000"`
	Disposition string `json:"disposition" maxlen:"2000"`
	Evidence    string `json:"evidence" maxlen:"2000"`
}

func validateScopeCoverageDispositions(o coverageApplied, adoptedHumanChange bool) error {
	seen := make(map[string]bool)
	for _, entry := range o.Dispositions {
		key := entry.Kind + ":" + entry.Subject
		switch entry.Disposition {
		case "applied":
			if len(o.Operations) == 0 && !adoptedHumanChange {
				return fmt.Errorf("scoped coverage disposition %q claims application without proposed work", key)
			}
		case "rejected", "escalated", "degraded":
		default:
			return fmt.Errorf("unknown scoped coverage disposition %q", entry.Disposition)
		}
		if !designGraphID(entry.Kind) || strings.TrimSpace(entry.Subject) == "" ||
			strings.TrimSpace(entry.Evidence) == "" || strings.ContainsRune(entry.Subject+entry.Evidence, 0) || seen[key] {
			return fmt.Errorf("invalid or repeated scoped coverage disposition %q", key)
		}
		seen[key] = true
	}
	return nil
}

const scopeCoverageLedgerScript = `set -euo pipefail
path=$1 id=$2
mkdir -p -- "$(dirname -- "$path")"
touch -- "$path"
if grep -qF -- "$id · " "$path"; then exit 0; fi
tmp=$(mktemp -- "${path}.XXXXXX")
trap 'rm -f -- "$tmp"' EXIT
{ cat -- "$path"; base64 -d; } > "$tmp"
chmod 644 "$tmp"
mv -f -- "$tmp" "$path"`

func scopeCoverageLedgerEffect(id, line string) wf.Effect {
	return shell.Effect(wf.KeyOf("scope-coverage-ledger", id),
		shell.RunWith("bash", "-c", scopeCoverageLedgerScript, "scope-coverage-ledger", effectRecordPath(coverageLedgerPath), id).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(line))).InTemplate(wf.Template("{workdir}")))
}

func scopeCoverageLedgerEffects(round int, o coverageApplied) []wf.Effect {
	var effects []wf.Effect
	for _, entry := range o.Dispositions {
		id := "C" + designGraphDigest([]string{fmt.Sprint(round), entry.Kind, entry.Subject, entry.Disposition})[:12]
		// The subject and the evidence are lineFields: no value adds a line or
		// a ` · ` field, so the id grep finds only the line it wrote.
		line := fmt.Sprintf("%s · r%d · %s · %s · %s — treeChanged=%t %s\n", id, round, entry.Kind, lineField(entry.Subject),
			entry.Disposition, len(o.Operations) > 0, lineField(entry.Evidence))
		effects = append(effects, scopeCoverageLedgerEffect(id, line))
	}
	return effects
}

func scopeCoverageLedgerDeclared() wf.Effect {
	return scopeCoverageLedgerEffect("{coverage.disposition}", "{coverage.line}")
}

type designFixGradeCapture struct {
	Request ScopeGradeInput `json:"designFixScopeRequest"`
}

type localFixScopeRedirect struct {
	Prior     fixPlan              `json:"prior"`
	Partition *ScopeGradePartition `json:"partition,omitempty"`
	Round     int                  `json:"round"`
}

func checkLocalFixScopeRedirect(note localFixScopeRedirect, plan fixPlan) (map[string]bool, error) {
	if note.Partition == nil {
		return nil, nil
	}
	prior := make(map[string]plannedFix, len(note.Prior.Fixes))
	for _, fix := range note.Prior.Fixes {
		prior[fix.Entry] = fix
	}
	current := make(map[string]plannedFix, len(plan.Fixes))
	for _, fix := range plan.Fixes {
		current[fix.Entry] = fix
	}
	equal := func(a, b plannedFix) bool {
		return a.Entry == b.Entry && a.Change == b.Change && slices.Equal(a.Files, b.Files)
	}
	for _, id := range note.Partition.Kept {
		if a, ok := prior[id]; !ok || !equal(a, current[id]) {
			return nil, fmt.Errorf("scope redirect changed or dropped kept local design fix %s", id)
		}
	}
	skipped := make(map[string]bool)
	for _, id := range note.Partition.Deferred {
		if _, present := current[id]; present {
			return nil, fmt.Errorf("scope redirect reintroduced deferred design finding %s", id)
		}
		skipped[id] = true
	}
	// Every replaced fix may be revised: a replacement is a mechanism, and
	// the revision is graded again (sw-tu03).
	for _, id := range note.Partition.Replaced {
		if fix, present := current[id]; present {
			if equal(prior[id], fix) {
				return nil, fmt.Errorf("scope redirect retained the unrevised local design fix %s", id)
			}
		} else {
			skipped[id] = true
		}
	}
	return skipped, nil
}

// scopeUsageOf is the checkpoint with its usage read: the snapshot's numbers,
// or "run token/time snapshot unavailable" when the file could not be read,
// as a missing snapshot is (sw-y1sf: ScopeUsage's Uncertain route rests on it).
func scopeUsageOf(o scopeCheckpoint, stdout string, readErr error) scopeCheckpoint {
	if readErr != nil {
		o.UsageUnavailable = "run token/time snapshot unavailable"
		return o
	}
	o.usage(stdout)
	return o
}
