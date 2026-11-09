package superauto

import (
	"fmt"
	"sync"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Script is the contract of one Superpowers script (or one mode of it): its
// argv prefix plus the closed set of exit codes it documents.
//
// Owns: the argv prefix, the documented exit-code set and the source citation
// of one script mode, declared once; call sites never restate exit codes.
// Does not: invoke anything (shell.Run builds the invocation, the executor
// runs it) or interpret stdout.
// Extend by: one var per new script or mode, plus its row in allScripts.
type Script[E ~int] struct {
	Name   string   // script name, e.g. "step-back-check"
	Mode   string   // mode flag or subcommand, "" for the plain form
	Source string   // "superpowers@34fd607:skills/<skill>/scripts/<name>"
	Exit   string   // name of the exit type; also the registered Enum name
	Argv   []string // fixed prefix; "{skillsRoot}" is bound from the skillsRoot run param
	Usage  string   // argument shape Invoke appends after Argv
	Codes  []E      // every exit code the script documents for this mode
	Always bool     // true when the script always exits 0 (single-valued Enum)
}

// Call is a command state bound to a Script; route it only through Route.
//
// Owns: the command state and the exit Enum its Route must cover.
// Does not: allow a hand-written exit switch; the only router is Route.
// Extend by: nothing; a new script is a Script var, not a Call variant.
type Call[S any, E ~int] struct {
	Cmd   *wf.Command[S]
	exits wf.Enum[E]
}

// enumCache holds the exit Enums registered per Def, keyed by exit type name,
// so scripts sharing an exit type (the run-marker modes, say) register one
// Enum per Def. It is package state only because wf.Def has no lookup hook.
var enumCache = struct {
	sync.Mutex
	m map[*wf.Def]map[string]any
}{m: map[*wf.Def]map[string]any{}}

func exitEnum[E ~int](d *wf.Def, s Script[E]) wf.Enum[E] {
	enumCache.Lock()
	defer enumCache.Unlock()
	byName := enumCache.m[d]
	if byName == nil {
		byName = map[string]any{}
		enumCache.m[d] = byName
	}
	if e, ok := byName[s.Exit].(wf.Enum[E]); ok {
		return e
	}
	e := wf.NewEnum(d, s.Exit, s.Codes...)
	byName[s.Exit] = e
	return e
}

// Invoke declares a command state running s with args appended to s.Argv, and
// registers s's exit Enum on d (once per Def and exit type). Once a state has
// bound {workdir} (P5) the script runs in the integration worktree; InvokeBase
// is the explicit base-checkout form.
func Invoke[S any, E ~int](d *wf.Def, s Script[E], args ...string) Call[S, E] {
	argv := append(append([]string{}, s.Argv...), args...)
	return Call[S, E]{Cmd: shell.Command[S](d, shell.Run(argv...)), exits: exitEnum(d, s)}
}

// InvokeBase is Invoke for an explicit base-checkout operation: the script runs
// in the workspace root, not in the run's integration worktree.
func InvokeBase[S any, E ~int](d *wf.Def, s Script[E], args ...string) Call[S, E] {
	c := Invoke[S, E](d, s, args...)
	c.Cmd.In(".")
	return c
}

// To declares an edge from the call's state.
func (c Call[S, E]) To(target wf.State, label string) wf.Edge[S] { return c.Cmd.To(target, label) }

// Route installs an exhaustive Cases table over the script's exit Enum; lint
// checks that every documented code has a case.
func (c Call[S, E]) Route(cases ...wf.Case[S, E]) {
	c.Cmd.RouteCases(wf.Cases[S, wf.RunResult, E](wf.ExitAs[E], c.exits, cases...))
}

func exitName(code int, names map[int]string) string {
	if n, ok := names[code]; ok {
		return n
	}
	return fmt.Sprintf("exit-%d", code)
}

const (
	design = "superpowers@34fd607:skills/super-design/scripts/"
	auto   = "superpowers@34fd607:skills/super-auto/scripts/"
	code   = "superpowers@34fd607:skills/super-code/scripts/"
	roast  = "superpowers@34fd607:skills/super-roast/scripts/"
)

func argv(skill, script string, mode ...string) []string {
	return append([]string{"bash", "{skillsRoot}/" + skill + "/scripts/" + script}, mode...)
}

// ---------------------------------------------------------------- super-design

// StepBackExit is step-back-check's exit set.
type StepBackExit int

// StepBackExit values.
const (
	StepBackOK       StepBackExit = 0
	StepBackBadInput StepBackExit = 2
	StepBackRejected StepBackExit = 3
)

func (e StepBackExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "rejected"})
}

// StepBackCheck validates one step-back record. Header line 36: "Exit 0 ok, 3
// rejected, 2 bad input". Lane A §3 row: S5.1.
var StepBackCheck = Script[StepBackExit]{
	Name: "step-back-check", Source: design + "step-back-check", Exit: "StepBackExit",
	Argv:  argv("super-design", "step-back-check"),
	Usage: "--step-back FILE --keys KEYS_FILE [--ledger LEDGER_FILE]",
	Codes: []StepBackExit{StepBackOK, StepBackBadInput, StepBackRejected},
}

// AmendExit is amend-check's exit set.
type AmendExit int

// AmendExit values.
const (
	AmendOK       AmendExit = 0
	AmendBadInput AmendExit = 2
	AmendRejected AmendExit = 3
)

func (e AmendExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "rejected"})
}

// AmendCheck validates one amend record. Header line 55: "Exit 0 ok, 3
// rejected, 2 bad input; a git failure is exit 2, never a reject". Lane A §3
// row: S5.D.
var AmendCheck = Script[AmendExit]{
	Name: "amend-check", Source: design + "amend-check", Exit: "AmendExit",
	Argv:  argv("super-design", "amend-check"),
	Usage: "--loop code|design --amend FILE --ledger FILE --specs SPEC... [--base REV]",
	Codes: []AmendExit{AmendOK, AmendBadInput, AmendRejected},
}

// AmendFileBeadsExit is amend-file-beads's exit set.
type AmendFileBeadsExit int

// AmendFileBeadsExit values.
const (
	AmendFileBeadsOK       AmendFileBeadsExit = 0
	AmendFileBeadsBadInput AmendFileBeadsExit = 2
	AmendFileBeadsNoJQ     AmendFileBeadsExit = 4
)

func (e AmendFileBeadsExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 4: "jq-unavailable"})
}

// AmendFileBeads parses an amend record's work: items into the BeadPlan JSON
// the redesign cycle files. Read-only; the engine files the beads. Header:
// "Exit 0 ok, 2 bad input (missing or unreadable file, a work: item with an
// empty title), 4 jq unavailable". It is this fork's own script, not a 6.8 one.
var AmendFileBeads = Script[AmendFileBeadsExit]{
	Name: "amend-file-beads", Source: "superpowers-wf:skills/super-design/scripts/amend-file-beads", Exit: "AmendFileBeadsExit",
	Argv:  argv("super-design", "amend-file-beads"),
	Usage: "--amend FILE",
	Codes: []AmendFileBeadsExit{AmendFileBeadsOK, AmendFileBeadsBadInput, AmendFileBeadsNoJQ},
}

// LedgerExit is findings-ledger's exit set.
type LedgerExit int

// LedgerExit values.
const (
	LedgerOK       LedgerExit = 0
	LedgerBadInput LedgerExit = 2
)

func (e LedgerExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input"})
}

// FindingsLedgerScript rebuilds the findings ledger. Header lines 117-119: "Exit 0
// on success; 2 on bad input", with the offending input named on stderr so
// the loop can drop it and retry. Lane A §3 row: S5.1.
var FindingsLedgerScript = Script[LedgerExit]{
	Name: "findings-ledger", Source: design + "findings-ledger", Exit: "LedgerExit",
	Argv:  argv("super-design", "findings-ledger"),
	Usage: "--loop code|design --out LEDGER --report ROUND=PATH... [--final-review ROUND=FILE...] [--punch-list FILE] [--overrides FILE]",
	Codes: []LedgerExit{LedgerOK, LedgerBadInput},
}

// DesignExit is the exit set of the super-design helpers that need neither jq
// nor git: 0 ok, 2 bad input.
type DesignExit int

// DesignExit values.
const (
	DesignOK       DesignExit = 0
	DesignBadInput DesignExit = 2
)

func (e DesignExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input"})
}

// DesignJQExit is the exit set of the super-design helpers that read bd JSON
// through jq: 0 ok, 2 bad input, 4 jq unavailable.
type DesignJQExit int

// DesignJQExit values.
const (
	DesignJQOK          DesignJQExit = 0
	DesignJQBadInput    DesignJQExit = 2
	DesignJQUnavailable DesignJQExit = 4
)

func (e DesignJQExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 4: "jq-unavailable"})
}

// RequirementsTally unions the coverage reviewers' requirements blocks.
// Header line 16: "Exit 0 ok, 2 bad input". Used by super-design's coverage
// loop (dossier D3).
var RequirementsTally = Script[DesignExit]{
	Name: "requirements-tally", Source: design + "requirements-tally", Exit: "DesignExit",
	Argv:  argv("super-design", "requirements-tally"),
	Usage: "CANONICAL_FILE REVIEW_FILE...",
	Codes: []DesignExit{DesignOK, DesignBadInput},
}

// CoverageDivergence compares two coverage rounds. Header line 14: "Exit 0
// ok, 2 bad input". Used by super-design's coverage loop (dossier D3).
var CoverageDivergence = Script[DesignExit]{
	Name: "coverage-divergence", Source: design + "coverage-divergence", Exit: "DesignExit",
	Argv:  argv("super-design", "coverage-divergence"),
	Usage: "PREV_FINDINGS_FILE THIS_FINDINGS_FILE",
	Codes: []DesignExit{DesignOK, DesignBadInput},
}

// CoveragePrecheck computes the coverage loop's mechanical findings. Header
// line 23: "Exit 0 ok, 2 bad input, 4 jq unavailable". Dossier D3.
var CoveragePrecheck = Script[DesignJQExit]{
	Name: "coverage-precheck", Source: design + "coverage-precheck", Exit: "DesignJQExit",
	Argv:  argv("super-design", "coverage-precheck"),
	Usage: "[--from DUMP_FILE] ROOT_EPIC_ID LEDGER_FILE",
	Codes: []DesignJQExit{DesignJQOK, DesignJQBadInput, DesignJQUnavailable},
}

// CoverageInputs assembles the coverage reviewer's inputs. Header line 22:
// "Exit 0 ok, 2 bad input, 4 jq unavailable". Dossier D3.
var CoverageInputs = Script[DesignJQExit]{
	Name: "coverage-inputs", Source: design + "coverage-inputs", Exit: "DesignJQExit",
	Argv:  argv("super-design", "coverage-inputs"),
	Usage: "[--from DUMP_FILE] ROOT_EPIC_ID ROOT_SPEC [SUBEPIC_SPEC...]",
	Codes: []DesignJQExit{DesignJQOK, DesignJQBadInput, DesignJQUnavailable},
}

// GraphShape reports the settled tree's parallelism. Header line 24: "Exit 0
// ok, 2 bad input, 4 jq unavailable". Dossier D3.
var GraphShape = Script[DesignJQExit]{
	Name: "graph-shape", Source: design + "graph-shape", Exit: "DesignJQExit",
	Argv:  argv("super-design", "graph-shape"),
	Usage: "[--from DUMP_FILE] ROOT_EPIC_ID",
	Codes: []DesignJQExit{DesignJQOK, DesignJQBadInput, DesignJQUnavailable},
}

// ---------------------------------------------------------------- super-auto

// ScopeExit is scope-dispositions' round-mode exit set.
type ScopeExit int

// ScopeExit values.
const (
	ScopeOK            ScopeExit = 0
	ScopeBadInput      ScopeExit = 2
	ScopeJQUnavailable ScopeExit = 4
)

func (e ScopeExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 4: "jq-unavailable"})
}

// ScopeDispositions computes one round's scope dispositions. Header line 18:
// "Exit 0 ok, 2 bad input, 4 jq unavailable". Lane A §3 row: S5.3.
var ScopeDispositions = Script[ScopeExit]{
	Name: "scope-dispositions", Source: auto + "scope-dispositions", Exit: "ScopeExit",
	Argv:  argv("super-auto", "scope-dispositions"),
	Usage: "--round N --findings KEYS_FILE --filter FILTER_JSON [--step-back FILE]",
	Codes: []ScopeExit{ScopeOK, ScopeBadInput, ScopeJQUnavailable},
}

// ScopeProjectExit is the exit set of scope-dispositions' --project and
// --keys modes. The header documents only the round mode (ScopeExit); this set
// is read from the Node projection: line 24 (Node unavailable, 4), line 34/46
// (bad input, 2) and line 191 (evidence gaps, 3). The brief assigned these
// modes ScopeExit; that would leave exit 3 unroutable.
type ScopeProjectExit int

// ScopeProjectExit values.
const (
	ScopeProjected              ScopeProjectExit = 0
	ScopeProjectBadInput        ScopeProjectExit = 2
	ScopeProjectGaps            ScopeProjectExit = 3
	ScopeProjectNodeUnavailable ScopeProjectExit = 4
)

func (e ScopeProjectExit) String() string {
	return exitName(int(e), map[int]string{0: "projected", 2: "bad-input", 3: "gaps", 4: "node-unavailable"})
}

// ScopeDispositionsProject projects the continuity view from run.md. Lane A
// §3 row: S5.3.
var ScopeDispositionsProject = Script[ScopeProjectExit]{
	Name: "scope-dispositions", Mode: "--project", Source: auto + "scope-dispositions", Exit: "ScopeProjectExit",
	Argv:  argv("super-auto", "scope-dispositions", "--project"),
	Usage: "RUN_MD [--roast-keys] [--external JSON]",
	Codes: []ScopeProjectExit{ScopeProjected, ScopeProjectBadInput, ScopeProjectGaps, ScopeProjectNodeUnavailable},
}

// ScopeDispositionsKeys prints the projected finding keys. Lane A §3 row: S5.3
// (the punch list comes from --project ... --roast-keys).
var ScopeDispositionsKeys = Script[ScopeProjectExit]{
	Name: "scope-dispositions", Mode: "--keys", Source: auto + "scope-dispositions", Exit: "ScopeProjectExit",
	Argv:  argv("super-auto", "scope-dispositions", "--project"),
	Usage: "RUN_MD --keys [--external JSON]",
	Codes: []ScopeProjectExit{ScopeProjected, ScopeProjectBadInput, ScopeProjectGaps, ScopeProjectNodeUnavailable},
}

// StatusExit is report-status' ordinary and --stalled exit set.
type StatusExit int

// StatusExit values.
const (
	StatusOK       StatusExit = 0
	StatusBadInput StatusExit = 2
)

func (e StatusExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input"})
}

// ReportStatus prints the report.md status line. Header line 63: "Ordinary
// status: exit 0 ok, 2 bad input". Lane A §3 row: S6.
var ReportStatus = Script[StatusExit]{
	Name: "report-status", Source: auto + "report-status", Exit: "StatusExit",
	Argv:  argv("super-auto", "report-status"),
	Usage: "RUN_MD [--tip SHA]",
	Codes: []StatusExit{StatusOK, StatusBadInput},
}

// ReportStatusStalled prints the stalled status line; PHASE is one of the
// stallable phases. Same exits as the ordinary mode (header line 63, usage
// check at line 578). Lane A §3 row: S6 (nothing can move) and S7 (suite
// fails at finish).
var ReportStatusStalled = Script[StatusExit]{
	Name: "report-status", Mode: "--stalled", Source: auto + "report-status", Exit: "StatusExit",
	Argv:  argv("super-auto", "report-status"),
	Usage: "RUN_MD [--tip SHA] --stalled PHASE",
	Codes: []StatusExit{StatusOK, StatusBadInput},
}

// CollectExit is report-status --collect's exit set.
type CollectExit int

// CollectExit values.
const (
	CollectPreserved       CollectExit = 0
	CollectBadInput        CollectExit = 2
	CollectGaps            CollectExit = 3
	CollectNodeUnavailable CollectExit = 4
)

func (e CollectExit) String() string {
	return exitName(int(e), map[int]string{0: "preserved", 2: "bad-input", 3: "gaps", 4: "node-unavailable"})
}

// ReportStatusCollect writes the settled review-collection bundle. Header
// lines 65-66: "exit 0 preserved, 3 evidence gaps, 2 bad input, 4 Node
// unavailable". Lane A §3 row: S3.
var ReportStatusCollect = Script[CollectExit]{
	Name: "report-status", Mode: "--collect", Source: auto + "report-status", Exit: "CollectExit",
	Argv:  argv("super-auto", "report-status", "--collect"),
	Usage: "RUN_MD [--invocation ID --workspace DIR --review FILE|none --verdict TEXT [--required FILE]... [--recover-null]]",
	Codes: []CollectExit{CollectPreserved, CollectBadInput, CollectGaps, CollectNodeUnavailable},
}

// AcceptanceExit is report-status --acceptance's exit set. The header does not
// list it; it is read from the code: line 72 (Node unavailable, 4), line 77
// (usage, 2) and line 408 (eligible 0, otherwise 3). A failed stdout write
// sets 1 (line 411), an environment fault outside the contract.
type AcceptanceExit int

// AcceptanceExit values.
const (
	AcceptanceEligible        AcceptanceExit = 0
	AcceptanceBadInput        AcceptanceExit = 2
	AcceptanceNotEligible     AcceptanceExit = 3
	AcceptanceNodeUnavailable AcceptanceExit = 4
)

func (e AcceptanceExit) String() string {
	return exitName(int(e), map[int]string{0: "eligible", 2: "bad-input", 3: "not-eligible", 4: "node-unavailable"})
}

// ReportStatusAcceptance is the read-only root-close gate; stdout is JSON with
// an eligible flag. The brief assumed CollectExit; the codes differ (3 means
// not eligible, not evidence gaps), so it has its own type. Lane A §3 row: S7.
var ReportStatusAcceptance = Script[AcceptanceExit]{
	Name: "report-status", Mode: "--acceptance", Source: auto + "report-status", Exit: "AcceptanceExit",
	Argv:  argv("super-auto", "report-status", "--acceptance"),
	Usage: "RUN_MD [--tree FULL_GIT_TREE]",
	Codes: []AcceptanceExit{AcceptanceEligible, AcceptanceBadInput, AcceptanceNotEligible, AcceptanceNodeUnavailable},
}

// ---------------------------------------------------------------- super-code

// VerdictExit is report-verdict's default-mode exit set.
type VerdictExit int

// VerdictExit values.
const (
	VerdictOK       VerdictExit = 0
	VerdictBadInput VerdictExit = 2
)

func (e VerdictExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input"})
}

// ReportVerdict reduces a report to its verdict lines. Header lines 38-39:
// "Exits 0 on any readable file; 2 on a missing or unreadable file or a wrong
// argument count" (an unknown format is stdout verdict: unknown, not an exit
// code). Lane A §3 row: S5.0.
var ReportVerdict = Script[VerdictExit]{
	Name: "report-verdict", Source: code + "report-verdict", Exit: "VerdictExit",
	Argv:  argv("super-code", "report-verdict"),
	Usage: "FILE",
	Codes: []VerdictExit{VerdictOK, VerdictBadInput},
}

// VerdictKeysExit is report-verdict --keys' exit set.
type VerdictKeysExit int

// VerdictKeysExit values.
const (
	VerdictKeysOK       VerdictKeysExit = 0
	VerdictKeysBadInput VerdictKeysExit = 2
	VerdictKeysNoKeys   VerdictKeysExit = 3
)

func (e VerdictKeysExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "no-keys"})
}

// ReportVerdictKeys prints the report's finding keys. Header lines 38-39: "3
// for --keys on a kind that has no keys". The brief shared one VerdictExit
// with the default mode; the default mode never exits 3, so that would force
// an unreachable case on every ReportVerdict route. Lane A §3 row: S5.1 (keys
// files).
var ReportVerdictKeys = Script[VerdictKeysExit]{
	Name: "report-verdict", Mode: "--keys", Source: code + "report-verdict", Exit: "VerdictKeysExit",
	Argv:  argv("super-code", "report-verdict", "--keys"),
	Usage: "FILE",
	Codes: []VerdictKeysExit{VerdictKeysOK, VerdictKeysBadInput, VerdictKeysNoKeys},
}

// VerdictCompleteExit is the exit set of report-verdict --complete and
// --repair-check: 0 accepted, 2 usage or I/O, 4 grammar failure (for
// --repair-check, the repair is rejected).
type VerdictCompleteExit int

// VerdictCompleteExit values.
const (
	VerdictCompleteOK       VerdictCompleteExit = 0
	VerdictCompleteBadInput VerdictCompleteExit = 2
	VerdictCompleteGrammar  VerdictCompleteExit = 4
)

func (e VerdictCompleteExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 4: "grammar"})
}

// ReportVerdictComplete extracts every occurrence as JSON. Header lines 50-52:
// "Exits 0 on success; 4 when the file was read but fails the grammar ...; 2
// for usage errors".
var ReportVerdictComplete = Script[VerdictCompleteExit]{
	Name: "report-verdict", Mode: "--complete", Source: code + "report-verdict", Exit: "VerdictCompleteExit",
	Argv:  argv("super-code", "report-verdict", "--complete"),
	Usage: "--source IMMUTABLE_SOURCE_ID FILE",
	Codes: []VerdictCompleteExit{VerdictCompleteOK, VerdictCompleteBadInput, VerdictCompleteGrammar},
}

// ReportVerdictRepairCheck accepts a list-marker-only repair of a report.
// Header lines 60-61: "Exits 0 to accept; 4 to reject ...; 2 for a usage or
// I/O error". Lane A §3 row: S4 (write report with at most one repair).
var ReportVerdictRepairCheck = Script[VerdictCompleteExit]{
	Name: "report-verdict", Mode: "--repair-check", Source: code + "report-verdict", Exit: "VerdictCompleteExit",
	Argv:  argv("super-code", "report-verdict", "--repair-check"),
	Usage: "ORIGINAL REPAIR",
	Codes: []VerdictCompleteExit{VerdictCompleteOK, VerdictCompleteBadInput, VerdictCompleteGrammar},
}

// DispatchExit is dispatch-text's exit set.
type DispatchExit int

// DispatchExit values.
const (
	DispatchOK              DispatchExit = 0
	DispatchBadInput        DispatchExit = 2
	DispatchNoCoordinator   DispatchExit = 3
	DispatchNodeUnavailable DispatchExit = 4
)

func (e DispatchExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "no-coordinator", 4: "node-unavailable"})
}

// DispatchTextAssemble runs dispatch-text's assemble kind: the caller passes
// --ledger and the kind itself ("assemble --consumer roast-code|... --instance
// I ..."). Header line 5: "0 ok, 2 bad input, 3 coordinator.js could not be
// loaded, 4 node unavailable". Lane A §3 row: S4.
var DispatchTextAssemble = Script[DispatchExit]{
	Name: "dispatch-text", Mode: "assemble", Source: code + "dispatch-text", Exit: "DispatchExit",
	Argv:  argv("super-code", "dispatch-text"),
	Usage: "--ledger LEDGER [--stdout | --out FILE] assemble --consumer final-review|roast-code|history|assess --instance I [--threshold N] [--base SHA] [--head SHA] [--spec P1,P2]",
	Codes: []DispatchExit{DispatchOK, DispatchBadInput, DispatchNoCoordinator, DispatchNodeUnavailable},
}

// PreflightExit is context-preflight's exit set: always 0.
type PreflightExit int

// PreflightOK is the only exit.
const PreflightOK PreflightExit = 0

func (e PreflightExit) String() string { return exitName(int(e), map[int]string{0: "ok"}) }

// ContextPreflight reports each role's context window; warn-only. Header line
// 13: "Exit codes: always 0".
var ContextPreflight = Script[PreflightExit]{
	Name: "context-preflight", Source: code + "context-preflight", Exit: "PreflightExit",
	Argv:  argv("super-code", "context-preflight"),
	Usage: "[--harness claude|codex] [--json]",
	Codes: []PreflightExit{PreflightOK}, Always: true,
}

// MarkerExit is the exit set of run-marker register, clear and prune: always 0.
type MarkerExit int

// MarkerOK is the only exit.
const MarkerOK MarkerExit = 0

func (e MarkerExit) String() string { return exitName(int(e), map[int]string{0: "ok"}) }

// RunMarkerRegister registers the session's run marker. Header line 23:
// "register/clear/prune always 0". Lane A §3 row: P6, S3.
var RunMarkerRegister = Script[MarkerExit]{
	Name: "run-marker", Mode: "register", Source: code + "run-marker", Exit: "MarkerExit",
	Argv:  argv("super-code", "run-marker", "register"),
	Usage: "--skill super-auto|super-code --worktree DIR [--harness claude|codex] [--run-md PATH] [--ledger PATH] [--epic ID] [--run-tag TAG] [--session ID]",
	Codes: []MarkerExit{MarkerOK}, Always: true,
}

// RunMarkerClear clears the session's run marker. Header line 23. Lane A §3
// row: S7.
var RunMarkerClear = Script[MarkerExit]{
	Name: "run-marker", Mode: "clear", Source: code + "run-marker", Exit: "MarkerExit",
	Argv:  argv("super-code", "run-marker", "clear"),
	Usage: "[--session ID] [--worktree DIR]",
	Codes: []MarkerExit{MarkerOK}, Always: true,
}

// RunMarkerPrune drops stale markers. Header line 23.
var RunMarkerPrune = Script[MarkerExit]{
	Name: "run-marker", Mode: "prune", Source: code + "run-marker", Exit: "MarkerExit",
	Argv:  argv("super-code", "run-marker", "prune"),
	Codes: []MarkerExit{MarkerOK}, Always: true,
}

// MarkerGetExit is run-marker get's exit set.
type MarkerGetExit int

// MarkerGetExit values.
const (
	MarkerHit      MarkerGetExit = 0
	MarkerMiss     MarkerGetExit = 1
	MarkerBadUsage MarkerGetExit = 2
)

func (e MarkerGetExit) String() string {
	return exitName(int(e), map[int]string{0: "hit", 1: "miss", 2: "bad-usage"})
}

// RunMarkerGet reads the marker. Header lines 23-24: "get 0 = hit ... 1 =
// nothing, 2 = bad usage".
var RunMarkerGet = Script[MarkerGetExit]{
	Name: "run-marker", Mode: "get", Source: code + "run-marker", Exit: "MarkerGetExit",
	Argv:  argv("super-code", "run-marker", "get"),
	Usage: "SESSION_ID [--cwd DIR] [--subagent] [--own-only]",
	Codes: []MarkerGetExit{MarkerHit, MarkerMiss, MarkerBadUsage},
}

// DigestExit is ledger-digest's exit set.
type DigestExit int

// DigestExit values.
const (
	DigestOK       DigestExit = 0
	DigestBadInput DigestExit = 2
)

func (e DigestExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input"})
}

// LedgerDigest reduces progress.md to the lines the coordinator parses. Header
// lines 27-28: missing or unreadable ledgers are observations that exit 0;
// "exits 2 on a bad argument".
var LedgerDigest = Script[DigestExit]{
	Name: "ledger-digest", Source: code + "ledger-digest", Exit: "DigestExit",
	Argv:  argv("super-code", "ledger-digest"),
	Usage: "[--recovery-line N] LEDGER_PATH",
	Codes: []DigestExit{DigestOK, DigestBadInput},
}

// RunDigestExit is run-digest's exit set.
type RunDigestExit int

// RunDigestExit values.
const (
	RunDigestOK       RunDigestExit = 0
	RunDigestBadInput RunDigestExit = 2
)

func (e RunDigestExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input"})
}

// RunDigest prints the run block re-read after compaction; run-marker get's
// output goes to its stdin. Header line 14: "Exit 0 always, except 2 for a
// bad or missing --part/--budget".
var RunDigest = Script[RunDigestExit]{
	Name: "run-digest", Source: code + "run-digest", Exit: "RunDigestExit",
	Argv:  argv("super-code", "run-digest"),
	Usage: "--part card|state|all --budget CHARS",
	Codes: []RunDigestExit{RunDigestOK, RunDigestBadInput},
}

// MergedExit is already-merged's exit set; whether the task landed is stdout
// (true or false), not an exit code.
type MergedExit int

// MergedExit values.
const (
	MergedOK       MergedExit = 0
	MergedBadInput MergedExit = 2
)

func (e MergedExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input"})
}

// AlreadyMerged asks whether a task already landed. Header lines 17-18:
// "Prints true or false and exits 0 either way ... Exits 2 on a bad argument
// or an unknown INTEGRATION_BRANCH".
var AlreadyMerged = Script[MergedExit]{
	Name: "already-merged", Source: code + "already-merged", Exit: "MergedExit",
	Argv:  argv("super-code", "already-merged"),
	Usage: "INTEGRATION_BRANCH REF",
	Codes: []MergedExit{MergedOK, MergedBadInput},
}

// AlreadyMergedLanded lists the landed task branches. Header lines 19-24, same
// exits.
var AlreadyMergedLanded = Script[MergedExit]{
	Name: "already-merged", Mode: "--landed", Source: code + "already-merged", Exit: "MergedExit",
	Argv:  argv("super-code", "already-merged", "--landed"),
	Usage: "INTEGRATION_BRANCH [--since BASE]",
	Codes: []MergedExit{MergedOK, MergedBadInput},
}

// StopExit is stop-run-processes' exit set.
type StopExit int

// StopExit values.
const (
	StopOK       StopExit = 0
	StopBadInput StopExit = 2
	StopSurvived StopExit = 3
	StopUnknown  StopExit = 4
)

func (e StopExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "survived", 4: "unknown"})
}

// StopRunProcesses stops (or with --check only lists) a run's processes.
// Header lines 19-25: 3 when anything survived, was kept or (--check) matched;
// 4 when discovery or termination could not be verified, which takes
// precedence over 3; 2 on bad input.
var StopRunProcesses = Script[StopExit]{
	Name: "stop-run-processes", Source: code + "stop-run-processes", Exit: "StopExit",
	Argv:  argv("super-code", "stop-run-processes"),
	Usage: "[--check] ROOT [ROOT...]",
	Codes: []StopExit{StopOK, StopBadInput, StopSurvived, StopUnknown},
}

// RemoveExit is remove-task-worktree's exit set.
type RemoveExit int

// RemoveExit values.
const (
	RemoveDone       RemoveExit = 0
	RemoveBadInput   RemoveExit = 2
	RemoveKept       RemoveExit = 3
	RemoveUnverified RemoveExit = 4
)

func (e RemoveExit) String() string {
	return exitName(int(e), map[int]string{0: "done", 2: "bad-input", 3: "kept", 4: "unverified"})
}

// RemoveTaskWorktree removes a finished task's worktree and branch. Header
// line 24: "Exit 0 verified done, 2 bad input, 3 something was kept, 4 process
// inspection unverified".
var RemoveTaskWorktree = Script[RemoveExit]{
	Name: "remove-task-worktree", Source: code + "remove-task-worktree", Exit: "RemoveExit",
	Argv:  argv("super-code", "remove-task-worktree"),
	Usage: "[--keep-branch] [--tmp DIR] WORKTREE BRANCH INTEGRATION_BRANCH",
	Codes: []RemoveExit{RemoveDone, RemoveBadInput, RemoveKept, RemoveUnverified},
}

// TreeExit is the exit set of the epic-tree readers: 0 ok, 2 bad input or
// unknown epic, 4 jq unavailable.
type TreeExit int

// TreeExit values.
const (
	TreeOK            TreeExit = 0
	TreeBadInput      TreeExit = 2
	TreeJQUnavailable TreeExit = 4
)

func (e TreeExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 4: "jq-unavailable"})
}

// ReadyInTree lists ready work in one epic's tree. Header line 17.
var ReadyInTree = Script[TreeExit]{
	Name: "ready-in-tree", Source: code + "ready-in-tree", Exit: "TreeExit",
	Argv:  argv("super-code", "ready-in-tree"),
	Usage: "EPIC_ID",
	Codes: []TreeExit{TreeOK, TreeBadInput, TreeJQUnavailable},
}

// CloseInTreeEpics closes every close-eligible epic in one tree. Header lines
// 12-13.
var CloseInTreeEpics = Script[TreeExit]{
	Name: "close-in-tree-epics", Source: code + "close-in-tree-epics", Exit: "TreeExit",
	Argv:  argv("super-code", "close-in-tree-epics"),
	Usage: "EPIC_ID [--exclude-root]",
	Codes: []TreeExit{TreeOK, TreeBadInput, TreeJQUnavailable},
}

// TreeDeps reports per-bead dependency facts for an epic's open leaves. Header
// line 16.
var TreeDeps = Script[TreeExit]{
	Name: "tree-deps", Source: code + "tree-deps", Exit: "TreeExit",
	Argv:  argv("super-code", "tree-deps"),
	Usage: "EPIC_ID",
	Codes: []TreeExit{TreeOK, TreeBadInput, TreeJQUnavailable},
}

// ReviewBeadExit is review-bead's exit set.
type ReviewBeadExit int

// ReviewBeadExit values.
const (
	ReviewBeadOK            ReviewBeadExit = 0
	ReviewBeadBadInput      ReviewBeadExit = 2
	ReviewBeadCreateRefused ReviewBeadExit = 3
	ReviewBeadJQUnavailable ReviewBeadExit = 4
)

func (e ReviewBeadExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "create-refused", 4: "jq-unavailable"})
}

// ReviewBead splits a task at implementation-done (split TASK_ID) or undoes
// the split (reopen TASK_ID...). Header line 16.
var ReviewBead = Script[ReviewBeadExit]{
	Name: "review-bead", Source: code + "review-bead", Exit: "ReviewBeadExit",
	Argv:  argv("super-code", "review-bead"),
	Usage: "split TASK_ID | reopen TASK_ID...",
	Codes: []ReviewBeadExit{ReviewBeadOK, ReviewBeadBadInput, ReviewBeadCreateRefused, ReviewBeadJQUnavailable},
}

// SplitExit is split-oversized's exit set.
type SplitExit int

// SplitExit values.
const (
	SplitDone          SplitExit = 0
	SplitBadInput      SplitExit = 2
	SplitRefused       SplitExit = 3
	SplitJQUnavailable SplitExit = 4
	SplitFilingFailed  SplitExit = 5
)

func (e SplitExit) String() string {
	return exitName(int(e), map[int]string{0: "split", 2: "bad-input", 3: "refused", 4: "jq-unavailable", 5: "filing-failed"})
}

// SplitOversized files the split of one oversized task. Header lines 18-20.
var SplitOversized = Script[SplitExit]{
	Name: "split-oversized", Source: code + "split-oversized", Exit: "SplitExit",
	Argv:  argv("super-code", "split-oversized"),
	Usage: "PROPOSAL_JSON",
	Codes: []SplitExit{SplitDone, SplitBadInput, SplitRefused, SplitJQUnavailable, SplitFilingFailed},
}

// ---------------------------------------------------------------- super-roast

// AssembleArgsExit is assemble-args' exit set.
type AssembleArgsExit int

// AssembleArgsExit values.
const (
	AssembleArgsOK              AssembleArgsExit = 0
	AssembleArgsBadInput        AssembleArgsExit = 2
	AssembleArgsPromptDrift     AssembleArgsExit = 3
	AssembleArgsNodeUnavailable AssembleArgsExit = 4
)

func (e AssembleArgsExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "prompt-drift", 4: "node-unavailable"})
}

// AssembleArgs builds super-roast's engine args. Header line 4: "Exit codes: 0
// ok, 2 bad input, 3 prompt-file drift, 4 node unavailable".
var AssembleArgs = Script[AssembleArgsExit]{
	Name: "assemble-args", Source: roast + "assemble-args", Exit: "AssembleArgsExit",
	Argv:  argv("super-roast", "assemble-args"),
	Usage: "--mode pr|design --inputs INPUTS [--iteration N] [--prior-report PATH] ...",
	Codes: []AssembleArgsExit{AssembleArgsOK, AssembleArgsBadInput, AssembleArgsPromptDrift, AssembleArgsNodeUnavailable},
}

// scriptInfo is the type-erased view of a Script that allScripts returns.
type scriptInfo struct {
	name, mode, source, exit string
	argv                     []string
	usage                    string
	codes                    []int
	always                   bool
}

func info[E ~int](s Script[E]) scriptInfo {
	var codes []int
	for _, c := range s.Codes {
		codes = append(codes, int(c))
	}
	return scriptInfo{s.Name, s.Mode, s.Source, s.Exit, s.Argv, s.Usage, codes, s.Always}
}

// allScripts lists every contract declared above; TestRegistryComplete fails
// when a Script var is missing from it.
func allScripts() []scriptInfo {
	return []scriptInfo{
		info(StepBackCheck), info(AmendCheck), info(AmendFileBeads), info(FindingsLedgerScript),
		info(RequirementsTally), info(CoverageDivergence), info(CoveragePrecheck),
		info(CoverageInputs), info(GraphShape),
		info(ScopeDispositions), info(ScopeDispositionsProject), info(ScopeDispositionsKeys),
		info(ReportStatus), info(ReportStatusStalled), info(ReportStatusCollect), info(ReportStatusAcceptance),
		info(ReportVerdict), info(ReportVerdictKeys), info(ReportVerdictComplete), info(ReportVerdictRepairCheck),
		info(DispatchTextAssemble), info(ContextPreflight),
		info(RunMarkerRegister), info(RunMarkerClear), info(RunMarkerPrune), info(RunMarkerGet),
		info(LedgerDigest), info(RunDigest), info(AlreadyMerged), info(AlreadyMergedLanded),
		info(StopRunProcesses), info(RemoveTaskWorktree),
		info(ReadyInTree), info(CloseInTreeEpics), info(TreeDeps), info(ReviewBead), info(SplitOversized),
		info(AssembleArgs),
	}
}

// ScriptContract is the exported, type-erased view of one Script, for the eval
// contract test (allScripts is unexported).
type ScriptContract struct {
	Name, Mode string
	Argv       []string
	Usage      string
	Codes      []int
	Always     bool
}

// ScriptContracts lists every declared script contract.
func ScriptContracts() []ScriptContract {
	var out []ScriptContract
	for _, s := range allScripts() {
		out = append(out, ScriptContract{s.name, s.mode, s.argv, s.usage, s.codes, s.always})
	}
	return out
}
