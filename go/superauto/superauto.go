package superauto

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/gh"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The top-level super-auto definition (superpowers@34fd607, release 6.8; lane A
// §3 rows P0-P6, S1-S8, S5.x; invariants §3.1).
//
// Definition composes the five sub-definitions as Subs and owns what is not
// inside one of them: pre-flight, resume discovery, the workspace, the run.md
// phase boundaries, the code-roast fix loop's routing and counters, the report
// and the closed stop set. super-design (S1, S2, S2a) and the finish (S7) are
// whole Subs; the design roast skip (skipPlanRoast, S2a) is honoured inside
// super-design, so the top level only passes Options through.
//
// Lane A id -> state, in flow order (laneAStates is the checked copy):
//
//	P0   PreflightTracker    bd answers; fail -> StopHard
//	P1   PreflightCapability Workflow tool vs ordinary subagents; neither -> StopHard
//	P2   SkillVersion        gh plugin.json vs the loaded skill; stale -> StaleGate (restart or follow the cache)
//	P3   ResumeDiscovery     git worktrees; one run -> a resume edge per Phase, none -> Flags, two or more -> StopAsk
//	P4   Flags               run options resolved once, no question
//	P5   Workspace           git.WorktreeAdd keyed effect, git.MergeBase observation
//	P6   WriteRunMD          the one state that creates run.md, in the 6.8 line format (runmd.go)
//	     CreateRunMD         run-marker register script, git.Commit keyed effect
//	S1/S2/S2a Design         Sub over super-design (owns the design roast and its skip)
//	S3   Code                Sub over super-code; ReportCollect and CodeLanded follow it; a retained collection gap (collectionGaps) blocks re-entry
//	S4   RoastCode           Sub over super-roast, ModePR; round counter on the edge in
//	S5.0 ConvergedTest       report-verdict; converged, [fix-regression], or not
//	S5.1 StepBack            StepKeys, StepLedger, StepBackAgent, then step-back-check (StepBack)
//	S5.2 CapThrashTest       MaxVisits(2+redesignCycles.code); round cap at roastCodeRound >= 3+redesignCycles.code; thrash; collection gap; local vs redesign; every path to a re-entry crosses it
//	S5.3 ScopeFilter         ScopeAgent writes the filter, scope-dispositions validates, PunchProject projects
//	S5.4 FileFixBeads        bd.UpdateStatus + bd.Create (I3 triple); FixWire then adds bd.DepAdd (blocked-by reasons) by bead id
//	S5.5 ReenterCode         Sub over super-code again, fresh InvocationID; every exit collects "as S3" (ReportCollect)
//	S5.D RedesignCode        Sub over the redesign cycle, LoopCode; budget two; past the specs commit nothing aborts (RedesignUnfiled exits forward)
//	S5.R RegressionPass      one re-entry for [fix-regression] findings, no re-roast; blocked by a retained collection gap
//	S5.G FinalSHAGate        base drift: git.Merge keyed, bounded ConflictAgent
//	S6   Report              ReportSweep, SweepFix, ReportDraft, then report-status (Report); ReportStalled
//	S6a  ReportInputs        the latest code-roast report the drafter reads, or none when no roast ran (skip flag or never reached)
//	S7   Finish              Sub over the phase-7 finish (its merge gate stays reserved)
//	S8   Done                terminal
//
// Run-state artifacts. run.md does not exist before P6, so P0-P5 read and
// write no run-state artifact (P3 finds an earlier run through git and a
// line read of its phase and epic, not through a declared artifact). From P6 on every state
// declares what it reads (wf.Consumes) and writes (wf.NewArtifact on the state
// that produces it, including the Subs, whose results carry refs); the last
// state of each phase produces the RunMD artifact, so each phase boundary has
// the record resume needs.
//
// Placeholders such as {slug}, {epic}, {base}, {integrationWorktree} are
// run-state values the executor binds from run.md; the definition never reads
// them.

// laneAStates maps every lane A §3 state id to the state of Definition that
// implements it (S1, S2 and S2a are owned by the super-design Sub).
var laneAStates = map[string]string{
	"P0":   "PreflightTracker",
	"P1":   "PreflightCapability",
	"P2":   "SkillVersion",
	"P3":   "ResumeDiscovery",
	"P4":   "Flags",
	"P5":   "Workspace",
	"P6":   "WriteRunMD",
	"P6a":  "CreateRunMD",
	"S1":   "Design",
	"S2":   "Design",
	"S2a":  "Design",
	"S3":   "Code",
	"S4":   "RoastCode",
	"S5.0": "ConvergedTest",
	"S5.1": "StepBack",
	"S5.2": "CapThrashTest",
	"S5.3": "ScopeFilter",
	"S5.4": "FileFixBeads",
	"S5.5": "ReenterCode",
	"S5.D": "RedesignCode",
	"S5.R": "RegressionPass",
	"S5.G": "FinalSHAGate",
	"S6":   "Report",
	"S6a":  "ReportInputs",
	"S7":   "Finish",
	"S8":   "Done",
}

// stopSet is the closed set of terminal states (invariant 1): a run ends in
// exactly these and nowhere else.
var stopSet = []string{
	"Done", "StopHard", "StopRestart", "StopAsk",
	"StopDesignReview", "StopCappedBlocking", "StopDesign", "StopStalled",
}

// Counter names declared on this Def. redesignCycles.design lives on the
// super-design Def; roastDesignRound is declared on both (see RedesignCode).
const (
	roastCodeRoundName        = "roastCodeRound"
	redesignCyclesCodeName    = "redesignCycles.code"
	topWorktreePath           = ".worktrees/super-auto/{slug}"
	topKeysPath               = RunDirPath + "/keys-{round}.txt"
	topSkillBranchPrefix      = "super-auto/"
	topRoastCodeExitConverged = "converged"
	// topFixDepReason is the `blocked-by <id>: consumes ...` line every fix-bead
	// dependency edge records (invariant 5).
	topFixDepReason = "blocked-by %s: consumes %s"
	// topGateTitle is the title of the bead whose closing releases the final-SHA
	// tasks; topSweepPrefix starts the title of the integration sweep bead.
	topGateTitle   = "Gate: fix loop exited"
	topSweepPrefix = "Integration sweep:"
)

// scopeLineRE is one in-scope decision of scope-dispositions' round mode:
// `scopeFilter-round-N: [SEV] <location> in-scope — <reason>`. The key holds
// spaces, so it is the shortest text before the disposition word.
var scopeLineRE = regexp.MustCompile(`^scopeFilter-round-\d+: (\[[^\]]+\] .+?) in-scope — (.*)$`)

// parseScopeLines reads the in-scope decisions out of the round-mode output
// (written per round to ScopeOutPath). Punch-list, cluster-dropped and
// aggregate lines are not findings to file and are skipped.
func parseScopeLines(out string) []topPunchItem {
	var items []topPunchItem
	for _, line := range strings.Split(out, "\n") {
		m := scopeLineRE.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		key := m[1]
		_, loc, _ := strings.Cut(key, "] ")
		items = append(items, topPunchItem{Key: key, Title: key, Description: m[2], Location: loc})
	}
	return items
}

// punchKeyRE is one line of the punch-list file, `[SEV] <location>`.
var punchKeyRE = regexp.MustCompile(`^\[[^\]]+\] \S.*$`)

// parsePunchList reads the deferred keys out of the punch-list file: the stdout
// of `scope-dispositions --project RUN_MD --roast-keys`, one key per line.
func parsePunchList(out string) []string {
	var keys []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); punchKeyRE.MatchString(line) {
			keys = append(keys, line)
		}
	}
	return keys
}

// fixTitle is the title a round's fix bead is filed under.
func fixTitle(round int, it topPunchItem) string {
	return fmt.Sprintf("fix-code-%d: %s", round, it.Title)
}

// beadIDByExactTitle is the id of the first bead titled exactly title: a fix
// title ends in a location, so one can be a prefix of another.
func beadIDByExactTitle(beads []bd.Issue, title string) string {
	for _, b := range beads {
		if b.Title == title {
			return b.ID
		}
	}
	return ""
}

// beadIDByTitle is the id of the first bead whose title starts with prefix.
func beadIDByTitle(beads []bd.Issue, prefix string) string {
	for _, b := range beads {
		if strings.HasPrefix(b.Title, prefix) {
			return b.ID
		}
	}
	return ""
}

type (
	topCapability string
	topSkill      string
	topStale      string
	topResume     string
	topVerdict    string
	topCap        string
	topRedesign   string

	// topResumeRecord is ResumeDiscovery's output: the route, and what the
	// states a resume edge skips would have bound. A resume at a later phase
	// skips Workspace and Design, so this record binds {workdir} and
	// {integrationWorktree} to the existing worktree and {epicId} to the epic
	// recorded in run.md; none and many bind nothing.
	topResumeRecord struct {
		Key      topResume `json:"resume"`
		Workdir  string    `json:"workdir"`
		Worktree string    `json:"integrationWorktree"`
		EpicID   string    `json:"epicId"`
	}

	// topScopeFilter aliases ScopeFilter, which Definition's state marker of
	// the same name shadows inside the function body.
	topScopeFilter = ScopeFilter
	// topKeysFile is the finding-keys file report-verdict --keys prints.
	topKeysFile struct {
		Path string `json:"path"`
	}
	// topStepOut is the step-back agent's decision.
	topStepOut struct {
		Decision string `json:"decision"` // "local" or "redesign"
		Thrash   bool   `json:"thrash"`   // last-good breach or recurrence with no progress
		Trigger  bool   `json:"trigger"`  // a forced-redesign trigger
	}
	topFilterOut struct {
		Path string `json:"path"`
	}
	topConflictOut struct {
		Resolved bool `json:"resolved"`
	}
	topSweepFixOut struct {
		Fixed        bool         `json:"fixed,omitempty"` // legacy wire field; never authorizes edits or routing
		Groups       []sweepCause `json:"groups"`
		Tests        []sweepTest  `json:"tests"`
		InvocationID string       `json:"invocationId,omitempty"`
	}
	topDraftOut struct {
		Path string `json:"path"`
		// Tip is the run branch HEAD the report describes; it binds {tip}.
		Tip string `json:"tip"`
	}
	// topPunchItem is one in-scope finding of the projected punch list.
	topPunchItem struct {
		Key         string `json:"key"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Location    string `json:"location"`
	}
	// topFixBeads is FileFixBeads' output: the findings to file and the sweep
	// bead they block.
	topFixBeads struct {
		Items   []topPunchItem `json:"items"`
		SweepID string         `json:"sweepId"`
		// Deferred is the number of deferred keys the punch-list file holds.
		Deferred int `json:"deferred"`
	}
	// topReportInputs is ReportInputs' output: the code-roast report the
	// drafter reads, or the literal "none: no code roast ran".
	topReportInputs struct {
		LastRoastReport string `json:"lastRoastReport"`
	}
	// topDrift is FinalSHAGate's output: whether the base moved, its tip and
	// the gate bead the exit closes.
	topDrift struct {
		Drifted  bool   `json:"drifted"`
		BaseTip  string `json:"baseTip"`
		GateBead string `json:"gateBead"`
	}
)

// absorbOutcome is what AbsorbChecked found on the base-moved edge.
type absorbOutcome string

const (
	absorbApplied absorbOutcome = "applied"      // every effect applied: the base is absorbed
	absorbMerge   absorbOutcome = "merge-failed" // only the absorb git.Merge failed: one conflict agent redoes it
	absorbStalled absorbOutcome = "gate-failed"  // another effect failed or was skipped (the gate close): nothing can move
)

// absorbOf classifies the outcome of the base-moved edge's effects (the gate
// close, when the epic has one, then the absorb git.Merge). A failed gate close
// skips the merge after it, so any failure other than the merge's own stalls.
func absorbOf(r wf.EdgeResult) absorbOutcome {
	if !r.Failed() {
		return absorbApplied
	}
	if r.Skipped > 0 {
		return absorbStalled
	}
	for _, e := range r.Effects {
		switch {
		case e.Outcome == "failed" && e.Adapter == "git" && e.Op == "merge":
		case e.Outcome == "failed" || e.Outcome == "unavailable":
			return absorbStalled
		}
	}
	return absorbMerge
}

const (
	capWorkflow  topCapability = "workflow"
	capSubagents topCapability = "subagents"
	capNone      topCapability = "none"

	skillCurrent topSkill = "current"
	skillStale   topSkill = "stale"
	skillUnknown topSkill = "unknown"

	staleRestart topStale = "restart"
	staleFollow  topStale = "follow-cache"

	resumeNone topResume = "none"
	resumeMany topResume = "many"
	// resumeUnrecorded: run.md records a phase past design but no epic, so
	// phase 1 never got that far (D1): stop, never resume over an empty epic.
	resumeUnrecorded topResume = "unrecorded"

	verdictConverged  topVerdict = "converged"
	verdictRegression topVerdict = "converged-with-regression"
	verdictOpen       topVerdict = "not-converged"
	verdictBad        topVerdict = "bad-report"

	capThrash   topCap = "thrash"
	capLocal    topCap = "local"
	capRedesign topCap = "redesign"
	// capGapBlocked: a retained collection gap blocks re-entry (lane A S3).
	capGapBlocked topCap = "collection-gap"

	redesignTake  topRedesign = "redesign"
	redesignLocal topRedesign = "local"
)

// topNext routes a state with one successor through a declared case table, so
// the edge and its effects are data the walk can read.
func topNext[S, X any](e wf.Edge[S]) wf.CaseTable[S, X] {
	return wf.CasesOpen[S, X](func(X) bool { return true }).Otherwise(e)
}

// topLedgerPath is the code loop's findings ledger, {loop} fixed to code.
var topLedgerPath = strings.ReplaceAll(FindingsLedgerPath, "{loop}", "code")

// topLedgerScript rebuilds the code loop's findings ledger. findings-ledger
// takes one --report flag per round and needs a readable overrides file, which
// argv alone cannot say, so it runs through bash -c like the design loop's.
var topLedgerScript = withArgv(FindingsLedgerScript,
	"bash", "-c", `: >> "$4"; bash "$1" --loop code --out "$2" $3 --overrides "$4"`, "ledger",
	"{skillsRoot}/super-design/scripts/findings-ledger", topLedgerPath, "{reports}", RunDirPath+"/findings-overrides.md")

// topPunchScript writes the punch-list file: the stdout of the projection with
// --roast-keys, which 6.8 names `…-roast-pr-N-punch-list.txt`. The last command's
// exit is the script's, so the projection's Exit table still holds.
var topPunchScript = withArgv(ScopeDispositionsProject,
	"bash", "-c", `bash "$1" --project "$2" --roast-keys > "$3"`, "punch",
	"{skillsRoot}/super-auto/scripts/scope-dispositions", RunMDPath, PunchListPath)

// topScopeScript runs the round-mode call, keeps its stdout at ScopeOutPath
// (the `scopeFilter-round-N:` lines the fix beads are filed from) and echoes it;
// the exit is the script's.
var topScopeScript = withArgv(ScopeDispositions,
	"bash", "-c", `bash "$1" --round "$2" --findings "$3" --filter "$4" --step-back "$5" > "$6"; rc=$?; cat "$6"; exit $rc`, "scope",
	"{skillsRoot}/super-auto/scripts/scope-dispositions", "{round}", topKeysPath, ScopeFilterPath, StepBackPath, ScopeOutPath)

// inlinePromptStates are the agent states, keyed by qualified state, that carry
// an inline PromptText because the 6.8 skills have no prompt file for them; the
// value says why. Every other agent state names a skills prompt file.
var inlinePromptStates = map[string]string{
	// roast.go
	"super-roast/RoastAssembler": "a pointer to the generated assembly brief whose procedure is super-code/assembler-prompt.md",
}

// capOf is CapThrashTest's branch: thrash first, then a retained collection
// gap (re-entry blocked, lane A S3), then a redesign while the budget is
// below two, else local.
func capOf(out topStepOut, collectionGaps, redesignCycles int) topCap {
	switch {
	case out.Thrash:
		return capThrash
	case reentryBlocked(collectionGaps):
		return capGapBlocked
	case (out.Decision == "redesign" || out.Trigger) && redesignCycles < 2:
		return capRedesign
	}
	return capLocal
}

// reentryBlocked reports whether a retained collection gap blocks a further
// super-code launch (re-entry or the regression pass).
func reentryBlocked(collectionGaps int) bool { return collectionGaps > 0 }

// onceLeft reports whether a once-per-scope allowance is unused: the scoped
// counter n (zeroed when its scope counter rises) has not risen yet.
func onceLeft(n int) bool { return n < 1 }

// oncePerScope routes value v to again while the scoped counter n has not
// risen since its scope counter last rose, else to spent. again carries
// n.Inc(), so the guard reads exactly the counter its own edge raises and the
// walk shows both candidates and the Inc.
func oncePerScope[S any, V comparable](v V, n wf.Counter, again, spent wf.Edge[S]) wf.Case[S, V] {
	again = again.With(n.Inc())
	return wf.OnRoute(v, func(c wf.Ctx) wf.Edge[S] {
		if onceLeft(c.Count(n)) {
			return again
		}
		return spent
	}, again, spent)
}

// freshStepOut is the part of the step-back record CapThrashTest may act on.
// OutputOf is the latest accepted record of the run, not of this round, so
// the round's own counters decide: a record step-back-check accepted this
// round counts in full; a record written this round but rejected twice or
// never validated contributes Trigger and Thrash only; no record this round
// (the agent failed twice) contributes nothing.
func freshStepOut(out topStepOut, writtenThisRound, validThisRound int) topStepOut {
	switch {
	case validThisRound > 0:
		return out
	case writtenThisRound > 0:
		return topStepOut{Trigger: out.Trigger, Thrash: out.Thrash}
	}
	return topStepOut{}
}

// reportSuite delegates execution to the unified suite producer. Repair policy
// belongs to the persisted report-phase state machine below.
var reportSuite = SuiteFlags{OnRed: SuiteFixOnce}

// topSetField is the keyed run.md write of one single-valued field, replaced,
// never appended (the loop-exit marker is written this way, invariant 7).
func topSetField(field, value string) wf.Effect {
	return setRunField(wf.KeyOf("run-field", "{slug}", field, value), field, value)
}

// phaseNeedsEpic reports whether a resume at p reads the root epic: every
// phase after the design does (super-design files the epic and re-enters on
// its own at design and roast-design).
func phaseNeedsEpic(p Phase) bool { return p != PhaseDesign && p != PhaseRoastDesign }

// regressionItem is one confirmed finding the report tags [fix-regression]:
// the key is its first item line, the text the line with its continuations.
type regressionItem struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

// regressionTag marks a confirmed finding as a regression of the run.
const regressionTag = "[fix-regression]"

// regressionItemsOf decodes report-verdict --complete's occurrences and keeps
// the confirmed findings that carry [fix-regression]. A non-zero exit or a
// result that is not that JSON is an unreadable report.
func regressionItemsOf(r wf.RunResult) ([]regressionItem, error) {
	if r.Exit != 0 {
		return nil, fmt.Errorf("report-verdict --complete exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	var doc struct {
		Occurrences []struct {
			Section string `json:"section"`
			Key     string `json:"key"`
			Text    string `json:"text"`
		} `json:"occurrences"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
		return nil, fmt.Errorf("report-verdict --complete output: %w", err)
	}
	var out []regressionItem
	for _, o := range doc.Occurrences {
		if strings.HasPrefix(strings.ToLower(o.Section), "confirmed findings") && strings.Contains(o.Text, regressionTag) {
			out = append(out, regressionItem{Key: o.Key, Text: o.Text})
		}
	}
	return out, nil
}

// regressionBead is the fix-regression bead of one tagged finding, built from
// concrete values (the declared candidate carries the template).
func regressionBead(epic string, round int, it regressionItem) wf.Effect {
	title := fmt.Sprintf("fix-regression-%d: %s", round, it.Key)
	return bd.Create(bd.IssueKey("sp:"+epic, title), designIssueIn(epic, title, it.Text, "sp:"+epic))
}

// topVerdictOf reduces report-verdict's result to the verdict the fix loop
// routes on. The script prints `verdict: <verdict>`; `[converged]` and
// `[fix-regression]` are qualifiers on that line. A non-zero exit is a bad
// report, never a clean one (invariant 14).
func topVerdictOf(r wf.RunResult) topVerdict {
	switch {
	case r.Exit != 0:
		return verdictBad
	case strings.Contains(r.Stdout, "[converged]") && strings.Contains(r.Stdout, "[fix-regression]"):
		return verdictRegression
	case strings.Contains(r.Stdout, "[converged]"):
		return verdictConverged
	}
	return verdictOpen
}

// Definition is the top-level super-auto workflow.
//
// Owns: pre-flight, resume discovery, flags, the workspace and run.md, the
// composition of the design, code, roast, redesign and finish Subs, the
// code-roast fix loop (converged test, step-back, cap and thrash test, scope
// filter, fix beads, re-entry, regression pass, final-SHA gate), the report,
// the closed stop set, the autonomy policy and the roastCodeRound and
// redesignCycles.code counters.
// Does not: contain the design, the code coordinator or the finish (Subs),
// answer the finish menu (reserved, human-owned), or run anything.
// Extend by: a new phase is a Phase value, states and an edge into it; a new
// stop is a terminal marker added to stopSet.
func Definition() *wf.Def {
	// The sub-definition constructors share names with state markers below;
	// call them first.
	return buildDefinition(Design(), Code(), Roast(), Redesign(), Finish())
}

func buildDefinition(designChild wf.Child[DesignInput, DesignResult], codeChild wf.Child[CodeInput, CodeResult],
	roastChild wf.Child[RoastInput, RoastResult], redesignChild wf.Child[RedesignInput, RedesignResult],
	finishChild wf.Child[FinishInput, FinishResult]) *wf.Def {
	d := wf.New("superauto").Version(1)
	opts := wf.Options[Options](d)
	slug := d.Param("slug")
	goal := d.Param("goal")
	runTag := d.Param("runTag")
	tools := d.Param("tools")
	loaded := d.Param("skillVersion")
	// skillsRoot is bound by the run and resolves every skills-relative script
	// argv and prompt path; it is read only through those references.
	d.Param(SkillsRootParam)
	// Run params the caller passes: the repository, the base branch the run is
	// cut from, the plugin the skill version is read from, the upstream repo
	// feedback is filed against and the project's test commands (the sweep at
	// the report, the suite at the finish; `go test ./...` in tinycalc).
	d.Param("repo")
	base := d.Param("base")
	d.Param("pluginRepo")
	d.Param("pluginRef")
	d.Param("upstream-repo")
	suiteCommand := d.Param(SuiteParam).Alias("sweepCommand", "test-command")
	d.Param(measurementExecutableParam)
	d.RunKey(slug)

	roastCodeRound := d.Counter(roastCodeRoundName)
	redesignCyclesCode := d.Counter(redesignCyclesCodeName)
	// The code loop's amend design roasts spend the design cap (lane A S5.D).
	// super-design counts the design phase in its own instance, which runs once
	// per run: no edge from the fix loop or later re-enters Design, so the two
	// counters cannot diverge within a run.
	roastDesignRound := d.Counter("roastDesignRound")
	// collectionGaps rises on each ReportCollect gap edge; CapThrashTest and
	// ConvergedTest read it to block a re-entry (run.md keeps the marker).
	collectionGaps := d.Counter("collectionGaps")
	// stepBackRecords rises on each step-back record written (the edge into
	// StepBack). It stays run-wide: it feeds the
	// one-bad-invocation-repair-per-run MaxVisits caps.
	stepBackRecords := d.Counter("stepBackRecords")
	// Per-round step-back counters, zeroed when roastCodeRound rises on the
	// round-entry edge: the one re-dispatch, the records written and the records
	// step-back-check accepted this round.
	stepBackRedispatches := d.Counter("stepBackRedispatches", wf.ScopedTo(roastCodeRound))
	stepBackWritten := d.Counter("stepBackWritten", wf.ScopedTo(roastCodeRound))
	stepBackValid := d.Counter("stepBackValid", wf.ScopedTo(roastCodeRound))

	trackerOK := wf.NewEnum(d, "tracker-ok", true, false)
	capabilities := wf.NewEnum(d, "capability", capWorkflow, capSubagents, capNone)
	skills := wf.NewEnum(d, "skill-state", skillCurrent, skillStale, skillUnknown)
	stales := wf.NewEnum(d, "stale-answer", staleRestart, staleFollow)
	resumeKeys := []topResume{resumeNone, resumeMany, resumeUnrecorded}
	for _, ph := range Phases {
		resumeKeys = append(resumeKeys, topResume("resume:"+string(ph)))
	}
	resumes := wf.NewEnum(d, "resume-key", resumeKeys...)
	landed := wf.NewEnum(d, "code-landed", true, false)
	verdicts := wf.NewEnum(d, "converged-verdict", verdictConverged, verdictRegression, verdictOpen, verdictBad)
	caps := wf.NewEnum(d, "cap-branch", capThrash, capLocal, capRedesign, capGapBlocked)
	redesigns := wf.NewEnum(d, "redesign-answer", redesignTake, redesignLocal)

	haveWork := wf.NewEnum(d, "in-scope-work", true, false)
	drifts := wf.NewEnum(d, "base-drift", true, false)
	absorbs := wf.NewEnum(d, "base-absorb", absorbApplied, absorbMerge, absorbStalled)
	resolvedE := wf.NewEnum(d, "conflict-resolved", true, false)

	// Marker types are local so the state names (Design, Code, Finish, ...) do
	// not collide with the package-level identifiers of the sub-definitions.
	type (
		PreflightTracker      struct{}
		PreflightCapability   struct{}
		SkillVersion          struct{}
		StaleGate             struct{}
		ResumeDiscovery       struct{}
		Flags                 struct{}
		Workspace             struct{}
		WriteRunMD            struct{}
		CreateRunMD           struct{}
		Design                struct{}
		Code                  struct{}
		ReportCollect         struct{}
		CodeLanded            struct{}
		RoastCode             struct{}
		RoundArg              struct{}
		ConvergedTest         struct{}
		RegressionItems       struct{}
		StepKeys              struct{}
		StepLedger            struct{}
		StepBackAgent         struct{}
		StepBack              struct{}
		CapThrashTest         struct{}
		RedesignGate          struct{}
		ScopeAgent            struct{}
		ScopeFilter           struct{}
		PunchProject          struct{}
		PunchItems            struct{}
		FileFixBeads          struct{}
		FixWire               struct{}
		ReenterCode           struct{}
		RedesignCode          struct{}
		RegressionPass        struct{}
		FinalSHAGate          struct{}
		ConflictAgent         struct{}
		ReportSweep           struct{}
		SweepFix              struct{}
		SweepMeasurement      struct{}
		SweepPrepare          struct{}
		SweepMeasurementRead  struct{}
		SweepDiagnosis        struct{}
		SweepRepairRevalidate struct{}
		SweepRepairFiled      struct{}
		SweepRepairBeads      struct{}
		SweepRepairRecorded   struct{}
		ReportMeasurementGate struct{}
		SweepRepairIntent     struct{}
		SweepRepairCode       struct{}
		SweepRepairCollect    struct{}
		SweepRepairSettled    struct{}
		ReportInputs          struct{}
		ReportDraft           struct{}
		Report                struct{}
		ReportStalled         struct{}
		Finish                struct{}
		Done                  struct{}
		StopHard              struct{}
		StopRestart           struct{}
		StopAsk               struct{}
		StopDesignReview      struct{}
		StopCappedBlocking    struct{}
		StopDesign            struct{}
		StopStalled           struct{}
	)

	// Artifacts the state closures read; assigned once the producing states
	// exist.
	var (
		specArt                                                 wf.Artifact[Spec]
		epicArt                                                 wf.Artifact[EpicRecord]
		baseArt                                                 wf.Artifact[BaseRecord]
		wtArt                                                   wf.Artifact[WorktreeRecord]
		reportArt                                               wf.Artifact[RoastReport]
		ledgerArt                                               wf.Artifact[FindingsLedger]
		punchArt                                                wf.Artifact[PunchList]
		finalReportArt                                          wf.Artifact[FinalReport]
		rmCreate, rmDesign, rmLanded, rmRoast, rmFix, rmReenter wf.Artifact[RunMD]
		rmGate, rmConflict, rmReport, rmFinish                  wf.Artifact[RunMD]
		design                                                  *wf.Sub[Design, DesignInput, DesignResult]
		code                                                    *wf.Sub[Code, CodeInput, CodeResult]
		reenter                                                 *wf.Sub[ReenterCode, CodeInput, CodeResult]
		regression                                              *wf.Sub[RegressionPass, CodeInput, CodeResult]
		roastCode                                               *wf.Sub[RoastCode, RoastInput, RoastResult]
		redesignCode                                            *wf.Sub[RedesignCode, RedesignInput, RedesignResult]
		stepAgent                                               *wf.Agent[StepBackAgent, topStepOut]
		latestCode                                              func(c wf.Ctx) CodeOutcome
		_/* keeps the var block aligned when an artifact is added */ struct{}
	)

	// ------------------------------------------------ P0-P6: pre-flight
	// P0. `bd --version` and `bd list --limit 1`; either failing is a hard stop.
	// The probe is declared as the state's DoneWhen so the walk shows what it
	// reads; the compute reads it through Observed.
	trackerProbe := bd.Ready("")
	tracker := wf.NewCompute[PreflightTracker, bool](d, func(c wf.Ctx) (bool, error) {
		_, err := wf.Observed(c, trackerProbe)
		return err == nil, nil
	})
	wf.DoneWhen(tracker, trackerProbe, "bd answers a read-only query: the tracker is installed and initialised")

	// P1. The harness inventory arrives as the `tools` parameter: Workflow tool
	// preferred, ordinary subagents otherwise, neither stops.
	capability := wf.NewCompute[PreflightCapability, topCapability](d, func(c wf.Ctx) (topCapability, error) {
		switch c.Param(tools) {
		case "workflow":
			return capWorkflow, nil
		case "subagents":
			return capSubagents, nil
		}
		return capNone, nil
	})

	// P2. plugin.json at the plugin ref against the loaded skill version.
	pluginProbe := gh.PluginJSON("{pluginRepo}", "{pluginRef}")
	skill := wf.NewCompute[SkillVersion, topSkill](d, func(c wf.Ctx) (topSkill, error) {
		p, err := wf.Observed(c, pluginProbe)
		switch {
		case err != nil:
			return skillUnknown, nil
		case p.Version != c.Param(loaded):
			return skillStale, nil
		}
		return skillCurrent, nil
	})
	wf.DoneWhen(skill, pluginProbe, "plugin.json at the plugin ref names the version of the loaded skill")
	stale := wf.NewGate[StaleGate, topStale](d,
		"The plugin cache is newer than the loaded skill: restart on the update, or follow the cached skill source by absolute path?",
		stales, wf.PolicyAnswerable)

	// P3. One super-auto/* worktree -> resume at its recorded phase; none -> P4;
	// two or more -> ask.
	runWorktrees := git.WorktreeList("{repo}")
	// run.md is read as the 6.8 line format, from the integration worktree by
	// its path: {workdir} is unbound at P3.
	resumePhase, resumeEpic := readRunField("phase"), readRunField("epic")
	resume := wf.NewCompute[ResumeDiscovery, topResumeRecord](d, func(c wf.Ctx) (topResumeRecord, error) {
		many := topResumeRecord{Key: resumeMany}
		wts, err := wf.Observed(c, runWorktrees)
		if err != nil {
			return many, err
		}
		runs, ours := 0, false
		for _, w := range wts {
			if strings.HasPrefix(w.Branch, topSkillBranchPrefix) {
				runs++
				ours = ours || w.Branch == topSkillBranchPrefix+c.Param(slug)
			}
		}
		switch {
		case runs == 0:
			return topResumeRecord{Key: resumeNone}, nil
		case runs > 1 || !ours:
			// Another slug's run is in flight: not ours to resume or to cut beside.
			return many, nil
		}
		ph, err := wf.Observed(c, resumePhase)
		if err != nil {
			return many, err
		}
		if ph.Exit != 0 {
			return many, fmt.Errorf("reading the phase of %s exited %d: %s", RunMDPath, ph.Exit, strings.TrimSpace(ph.Stderr))
		}
		token, ok := parsePhase(ph.Stdout)
		if !ok {
			// capped-blocking, or a token run-state.md does not define: stop and ask.
			return many, nil
		}
		ep, err := wf.Observed(c, resumeEpic)
		if err != nil {
			return many, err
		}
		if ep.Exit != 0 {
			return many, fmt.Errorf("reading the epic of %s exited %d: %s", RunMDPath, ep.Exit, strings.TrimSpace(ep.Stderr))
		}
		epic := strings.TrimSpace(ep.Stdout)
		if epic == "" && phaseNeedsEpic(token) {
			return topResumeRecord{Key: resumeUnrecorded}, nil
		}
		tree := strings.ReplaceAll(topWorktreePath, "{slug}", c.Param(slug))
		return topResumeRecord{Key: topResume("resume:" + string(token)), Workdir: tree, Worktree: tree,
			EpicID: epic}, nil
	})
	wf.DoneWhen(resume, runWorktrees, "no super-auto/* worktree is listed: a fresh run, nothing to resume")

	// P4. Stated flags, defaults otherwise, no question.
	flags := wf.NewCompute[Flags, Options](d, func(c wf.Ctx) (Options, error) {
		return wf.OptionsOf(c, opts), nil
	})

	// P5. The integration worktree and the base commit.
	baseProbe := git.MergeBase("{repo}", "{base}", "HEAD")
	workspace := wf.NewCompute[Workspace, BaseRecord](d, func(c wf.Ctx) (BaseRecord, error) {
		mb, err := wf.Observed(c, baseProbe)
		return BaseRecord{Branch: c.Param(base), Commit: mb,
			Worktree: strings.ReplaceAll(topWorktreePath, "{slug}", c.Param(slug)),
			Workdir:  strings.ReplaceAll(topWorktreePath, "{slug}", c.Param(slug))}, err
	})
	wf.DoneWhen(workspace, git.WorktreeList("{repo}"), "the integration worktree is already listed on its super-auto/ branch")

	// A resume at a later phase skips Workspace and Design: the worktree and the
	// epic then come from ResumeDiscovery's record, not from their outputs.
	worktreeOf := func(c wf.Ctx) string {
		if w := wf.ComputedOf(c, workspace).Worktree; w != "" {
			return w
		}
		return wf.ComputedOf(c, resume).Worktree
	}
	epicOf := func(c wf.Ctx) string {
		if e := wf.ChildResult(c, design).EpicID; e != "" {
			return e
		}
		return wf.ComputedOf(c, resume).EpicID
	}

	// P6. Create run.md in the real line format (a re-run leaves a live file
	// alone), register the run marker, then commit run.md (phase: design).
	// Every value is argv; the flags come from the Flags computed output, the
	// rest from run params.
	writeRunMD := shell.Command[WriteRunMD](d, shell.Run("bash", "-c", runMDCreateScript, "run-md", RunMDPath, "{slug}",
		"{planOneShot}", "{skipPlanRoast}", "{skipCodeRoast}", "{autonomous}", "{tools}", "{runTag}",
		"{skillsRoot}/super-code/scripts/context-preflight", "{goal}", "{base}"))
	wrote := wf.NewEnum(d, "run-md-written", true, false)
	createRunMD := Invoke[CreateRunMD](d, RunMarkerRegister,
		"--skill", "super-auto", "--worktree", "{workspace}/{integrationWorktree}", "--run-md", "{workspace}/{integrationWorktree}/"+RunMDPath, "--run-tag", "{runTag}")

	// ------------------------------------------------ S1-S3: design, code
	design = wf.NewSub[Design](d, designChild, func(c wf.Ctx) DesignInput {
		return DesignInput{Goal: c.Param(goal), Run: wf.RefOf(c, rmCreate), Options: wf.OptionsOf(c, opts),
			IntegrationWorktree: worktreeOf(c)}
	})
	codeInput := func(invocation func(c wf.Ctx) string) func(c wf.Ctx) CodeInput {
		return func(c wf.Ctx) CodeInput {
			return CodeInput{
				EpicID:         epicOf(c),
				Epic:           wf.RefOf(c, epicArt),
				WorktreePath:   worktreeOf(c),
				Worktree:       wf.RefOf(c, wtArt),
				RunTag:         c.Param(runTag),
				LedgerPath:     strings.ReplaceAll(CodeLedgerPath, "{slug}", c.Param(slug)),
				ProgressPath:   strings.ReplaceAll(ProgressLedgerPath, "{epic}", epicOf(c)),
				InvocationID:   invocation(c),
				DeferSweep:     true,
				RootAcceptance: "caller",
				Options:        wf.OptionsOf(c, opts),
			}
		}
	}
	code = wf.NewSub[Code](d, codeChild, codeInput(func(wf.Ctx) string { return "code" }))
	collect := Invoke[ReportCollect](d, ReportStatusCollect,
		RunMDPath, "--invocation", "{invocationId}", "--workspace", "{workspace}/{integrationWorktree}/"+PlanWorkspacePath, "--review", "{reviewArg}", "--verdict", "{reviewVerdict}")
	// latestCode is the outcome of whichever super-code invocation ran last.
	latestCode = func(c wf.Ctx) CodeOutcome {
		for _, o := range []CodeOutcome{
			wf.ChildResult(c, regression).Outcome, wf.ChildResult(c, reenter).Outcome, wf.ChildResult(c, code).Outcome,
		} {
			if o != "" {
				return o
			}
		}
		return CodeStalledOutcome
	}
	codeLanded := wf.NewCompute[CodeLanded, bool](d, func(c wf.Ctx) (bool, error) {
		return latestCode(c) == CodeDrainedOutcome, nil
	})

	// ------------------------------------------------ S4: code roast
	roastHead := git.Head("{integrationWorktree}")
	roastCode = wf.NewSub[RoastCode](d, roastChild, func(c wf.Ctx) RoastInput {
		// An unavailable head leaves Head empty: the Sub's declared retry route
		// takes over before the closure runs (the Engine reads declared
		// observations first).
		head, _ := wf.Observed(c, roastHead)
		return RoastInput{
			Mode:      ModePR,
			Target:    wf.RefOf(c, specArt),
			Head:      head,
			EpicID:    epicOf(c),
			Cap:       3 + c.Count(redesignCyclesCode),
			Iteration: c.Count(roastCodeRound),
			Prior:     wf.ChildResult(c, roastCode).Report,
			PunchList: wf.RefOf(c, punchArt),
			Run:       wf.RefOf(c, rmLanded),
			Options:   wf.OptionsOf(c, opts),
		}
	})

	// ------------------------------------------------ S5: the fix loop
	// RoundArg names the round that just ended as the scripts' arguments: the
	// round, the latest report and one --report flag per round so far. Its
	// computed output binds {round}, {mode}, {reportPath} and {reports} for
	// every state of the fix loop.
	var roundArg *wf.Compute[RoundArg, reportsOut]
	roundArg = wf.NewCompute[RoundArg, reportsOut](d, func(c wf.Ctx) (reportsOut, error) {
		round := c.Count(roastCodeRound)
		path := wf.ChildResult(c, roastCode).Report.Path
		out := reportsOut{Round: round, Mode: string(ModePR), ReportPath: path}
		prefix := fmt.Sprintf("%d=", round)
		for _, p := range wf.ComputedOf(c, roundArg).Pairs {
			if !strings.HasPrefix(p, prefix) {
				out.Pairs = append(out.Pairs, p)
			}
		}
		if path != "" {
			out.Pairs = append(out.Pairs, prefix+path)
		}
		flags := make([]string, len(out.Pairs))
		for i, p := range out.Pairs {
			flags[i] = "--report " + p
		}
		out.Reports = strings.Join(flags, " ")
		return out, nil
	})
	converged := Invoke[ConvergedTest](d, ReportVerdict, "{reportPath}")
	regressionScan := shell.Observe(shell.Run(append(append([]string{}, ReportVerdictComplete.Argv...),
		"--source", "roast-code/round-{round}", "{reportPath}")...).In("{workdir}"))
	// RegressionItems reads the tagged findings of the round's report; the
	// regression beads cannot be built before the report is read.
	regItems := wf.NewCompute[RegressionItems, []regressionItem](d, func(c wf.Ctx) ([]regressionItem, error) {
		r, err := wf.Observed(c, regressionScan)
		if err != nil {
			return nil, err
		}
		return regressionItemsOf(r)
	})
	keys := Invoke[StepKeys](d, designKeysScript)
	ledger := Invoke[StepLedger](d, topLedgerScript)
	stepAgent = wf.NewAgent[StepBackAgent, topStepOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	stepBack := Invoke[StepBack](d, StepBackCheck,
		"--step-back", StepBackPath, "--keys", topKeysPath, "--ledger", topLedgerPath)
	capTest := wf.NewCompute[CapThrashTest, topCap](d, func(c wf.Ctx) (topCap, error) {
		return capOf(freshStepOut(wf.OutputOf(c, stepAgent), c.Count(stepBackWritten), c.Count(stepBackValid)), c.Count(collectionGaps), c.Count(redesignCyclesCode)), nil
	})
	redesignGate := wf.NewGate[RedesignGate, topRedesign](d,
		"The step-back recommends a redesign cycle: take it, or fix locally?", redesigns, wf.PolicyAnswerable)
	scopeAgent := wf.NewAgent[ScopeAgent, topFilterOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	scope := Invoke[ScopeFilter](d, topScopeScript)
	punch := Invoke[PunchProject](d, topPunchScript)
	// The epic's beads: the integration sweep the fix beads block and the gate
	// bead the loop exit closes are found here by title.
	gateBeads := bd.ListByLabel("sp:{epicId}")
	scopeOut := shell.Observe(shell.Run("cat", ScopeOutPath).In("{workdir}"))
	punchFile := shell.Observe(shell.Run("cat", PunchListPath).In("{workdir}"))
	// PunchItems reads the round's in-scope decisions and the punch-list file;
	// FileFixBeads routes on them (a route closure sees earlier states' outputs,
	// not its own). An in-scope key that is also deferred was routed deferred.
	punchRead := wf.NewCompute[PunchItems, topFixBeads](d, func(c wf.Ctx) (topFixBeads, error) {
		scoped, err := wf.Observed(c, scopeOut)
		if err != nil {
			return topFixBeads{}, err
		}
		punched, err := wf.Observed(c, punchFile)
		if err != nil {
			return topFixBeads{}, err
		}
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return topFixBeads{}, err
		}
		deferred := parsePunchList(punched.Stdout)
		var items []topPunchItem
		for _, it := range parseScopeLines(scoped.Stdout) {
			if !slices.Contains(deferred, it.Key) {
				items = append(items, it)
			}
		}
		return topFixBeads{Items: items, SweepID: beadIDByTitle(beads, topSweepPrefix), Deferred: len(deferred)}, nil
	})
	// FixWire adds the dependency edges once the fix beads exist: bd.DepAdd takes
	// bead ids, and a bead has its id only after bd.Create.
	fixWire := wf.NewCompute[FixWire, topFixBeads](d, func(c wf.Ctx) (topFixBeads, error) {
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return topFixBeads{}, err
		}
		return topFixBeads{SweepID: beadIDByTitle(beads, topSweepPrefix)}, nil
	})
	fixBeads := wf.NewCompute[FileFixBeads, bool](d, func(c wf.Ctx) (bool, error) {
		return len(wf.ComputedOf(c, punchRead).Items) > 0, nil
	})
	reenter = wf.NewSub[ReenterCode](d, codeChild, codeInput(func(c wf.Ctx) string {
		return fmt.Sprintf("reenter-%d", c.Count(roastCodeRound))
	}))
	redesignCode = wf.NewSub[RedesignCode](d, redesignChild, func(c wf.Ctx) RedesignInput {
		return RedesignInput{
			Loop:                LoopCode,
			Cycle:               c.Count(redesignCyclesCode),
			EpicID:              epicOf(c),
			IntegrationWorktree: worktreeOf(c),
			Spec:                wf.RefOf(c, specArt),
			Findings:            wf.RefOf(c, ledgerArt),
			Run:                 wf.RefOf(c, rmFix),
			Options:             wf.OptionsOf(c, opts),
		}
	})
	regression = wf.NewSub[RegressionPass](d, codeChild, codeInput(func(wf.Ctx) string { return "regression" }))

	// S5.G. Base drift: the final SHA is gated on the base not having moved.
	drift := wf.NewCompute[FinalSHAGate, topDrift](d, func(c wf.Ctx) (topDrift, error) {
		mb, err := wf.Observed(c, git.MergeBase("{integrationWorktree}", "{base}", "HEAD"))
		if err != nil {
			return topDrift{}, err
		}
		tip, err := wf.Observed(c, git.RevParse("{integrationWorktree}", "{base}"))
		if err != nil {
			return topDrift{}, err
		}
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return topDrift{}, err
		}
		return topDrift{Drifted: mb != tip, BaseTip: tip, GateBead: beadIDByTitle(beads, topGateTitle)}, nil
	})
	conflict := wf.NewAgent[ConflictAgent, topConflictOut](d).Dispatch(wf.ModelTier(wf.TierStandard))

	// ------------------------------------------------ S6: report
	sweep := SuiteStep[ReportSweep](d, reportSuite)
	sweepFix := wf.NewAgent[SweepFix, topSweepFixOut](d).Dispatch(wf.ModelTier(wf.TierStandard))
	// A run that skips the code roast (or stalls before it) has no report and
	// never bound {mode} or {round}; the drafter's input is computed here.
	reportInputs := wf.NewCompute[ReportInputs, topReportInputs](d, func(c wf.Ctx) (topReportInputs, error) {
		// The round counter rises on the edge into RoastCode even when the skip
		// guard routes around it, so the roast's own result says whether one ran.
		path := wf.ChildResult(c, roastCode).Report.Path
		if path == "" {
			return topReportInputs{LastRoastReport: "none: no code roast ran"}, nil
		}
		return topReportInputs{LastRoastReport: path}, nil
	})
	draft := wf.NewAgent[ReportDraft, topDraftOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	report := Invoke[Report](d, ReportStatus, RunMDPath, "--tip", "{tip}")
	stalled := Invoke[ReportStalled](d, ReportStatusStalled, RunMDPath, "--stalled", "report")
	// The command boundary invokes the producer and retains its proof. Pure
	// computes below read only declared observations and journaled results.
	executable := measurementExecutable
	recordFile := shell.Observe(shell.Run("bash", "-c", readSweepRepairScript, "read-sweep-repair", RunDirPath+"/sweep-repair.json").In("{workdir}"))
	prepareValue := func(c wf.Ctx) (sweepPreparation, error) {
		result, err := wf.Observed(c, recordFile)
		if err != nil {
			return sweepPreparation{}, err
		}
		var record sweepRepairRecord
		if err = json.Unmarshal([]byte(result.Stdout), &record); err != nil {
			return sweepPreparation{}, err
		}
		return sweepPreparation{Record: record, Attempt: len(record.Measurements) + 1, Reuse: record.FinalGreen && len(record.Measurements) > 0 && record.Measurements[len(record.Measurements)-1].Status == "pass"}, nil
	}
	sweepPrepare := wf.NewCompute[SweepPrepare, sweepPreparation](d, prepareValue)
	sweepPrepare.Observes(recordFile)
	sweepPrepare.Retry(wf.Retry[SweepPrepare](wf.Const(1), sweepPrepare.To(stalled.Cmd, "repair state unreadable")).OnClass(wf.Unavailable, sweepPrepare.To(stalled.Cmd, "repair state unavailable")))
	sweepMeasure := shell.Command[SweepMeasurement](d, shell.Run(executable, "__suite-measurement", RunDirPath)).Key("report-measurement", "{run}", "{sweepAttempt}").Idempotent()
	measurementFile := shell.Observe(shell.Run("cat", RunDirPath+"/sweep-check.json").In("{workdir}"))
	receiptFile := shell.Observe(shell.Run("cat", RunDirPath+"/suite-receipt.json").In("{workdir}"))
	measurementValue := func(c wf.Ctx) (sweepMeasurementCheck, error) {
		result, err := wf.Observed(c, measurementFile)
		if err != nil {
			return sweepMeasurementCheck{}, err
		}
		check, err := decodeSweepMeasurement(result)
		if err != nil {
			return check, err
		}
		receipt, err := wf.Observed(c, receiptFile)
		if err != nil {
			return check, err
		}
		if err = json.Unmarshal([]byte(receipt.Stdout), &check.Receipt); err != nil {
			return check, err
		}
		prep := wf.ComputedOf(c, sweepPrepare)
		if !prep.Reuse {
			check.Usable = check.Usable && check.Receipt.Exit == check.Measurement.Exit && check.Receipt.Exit != 124 && check.Receipt.Exit != 125 && check.Receipt.Exit != 126 && check.Receipt.Exit != 127
		}
		check.Record = prep.Record
		check.Record.LatestCheck = check.Source
		if prep.Reuse {
			if len(check.Record.Measurements) == 0 || check.Measurement != check.Record.Measurements[len(check.Record.Measurements)-1] {
				check.Usable = false
			}
		} else {
			check.Record.Measurements = append(check.Record.Measurements, check.Measurement)
			check.Record.Checks = append(check.Record.Checks, check.Source)
			check.Record.Receipts = append(check.Record.Receipts, check.Receipt)
		}
		return check, nil
	}
	sweepRead := wf.NewCompute[SweepMeasurementRead, sweepMeasurementCheck](d, measurementValue)
	sweepRead.Observes(measurementFile, receiptFile)
	sweepRead.Retry(wf.Retry[SweepMeasurementRead](wf.Const(1), sweepRead.To(stalled.Cmd, "measurement unreadable")).OnClass(wf.Unavailable, sweepRead.To(stalled.Cmd, "measurement unavailable")))
	repairRevalidate := shell.Command[SweepRepairRevalidate](d, shell.Run(executable, "__suite-measurement", RunDirPath)).Key("repair-measurement", "{run}", "{sweepAttempt}").Idempotent()
	diagnosisValue := func(c wf.Ctx) (topSweepFixOut, error) {
		result, err := wf.Observed(c, measurementFile)
		if err != nil {
			return topSweepFixOut{}, err
		}
		check, err := decodeSweepMeasurement(result)
		if err != nil {
			return topSweepFixOut{}, err
		}
		prior := wf.ComputedOf(c, sweepRead)
		if !check.Usable || check.Measurement != prior.Measurement {
			return topSweepFixOut{}, nil
		}
		out := wf.OutputOf(c, sweepFix)
		out.InvocationID = repairInvocation(prior.Record)
		return out, nil
	}
	diagnosis := wf.NewCompute[SweepDiagnosis, topSweepFixOut](d, diagnosisValue)
	diagnosis.Observes(measurementFile)
	diagnosis.Retry(wf.Retry[SweepDiagnosis](wf.Const(1), diagnosis.To(stalled.Cmd, "repair evidence unreadable")).OnClass(wf.Unavailable, diagnosis.To(stalled.Cmd, "repair evidence unavailable")))
	repairBeadsValue := func(c wf.Ctx) (sweepRepairRecord, error) {
		prior := wf.ComputedOf(c, sweepRead).Record
		out := wf.ComputedOf(c, diagnosis)
		record := diagnosedRepairRecord(prior, out)
		record.Pending = repairInvocation(prior)
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return record, err
		}
		for _, group := range repairGroups(prior, out) {
			title := "sweep-" + record.Pending + "/" + group.Key + ": " + group.Title
			id := beadIDByExactTitle(beads, title)
			if id == "" {
				return record, fmt.Errorf("filed sweep bead unresolved: %s", title)
			}
			record.BeadIDs = append(record.BeadIDs, id)
		}
		return record, nil
	}
	repairBeads := wf.NewCompute[SweepRepairBeads, sweepRepairRecord](d, repairBeadsValue)
	repairBeads.Observes(gateBeads)
	repairBeads.Retry(wf.Retry[SweepRepairBeads](wf.Const(1), repairBeads.To(stalled.Cmd, "filed repair bead IDs unavailable")).OnClass(wf.Unavailable, repairBeads.To(stalled.Cmd, "repair tracker unavailable")))
	repairCode := wf.NewSub[SweepRepairCode](d, codeChild, codeInput(func(c wf.Ctx) string { return repairInvocation(wf.ComputedOf(c, sweepRead).Record) }))
	repairCollect := Invoke[SweepRepairCollect](d, ReportStatusCollect, RunMDPath, "--invocation", "{invocationId}", "--workspace", "{workspace}/{integrationWorktree}/"+PlanWorkspacePath, "--review", "{reviewArg}", "--verdict", "{reviewVerdict}")
	repairIntent := shell.Command[SweepRepairIntent](d, shell.Run("node", "-e", sweepCollectionIntentScript, RunMDPath, "{invocationId}", "{workspace}/{integrationWorktree}/"+PlanWorkspacePath, "{skillsRoot}/super-auto/scripts/collection-records.cjs")).Key("sweep-intent", "{run}", "{invocationId}").Idempotent()
	settledValue := func(c wf.Ctx) (sweepRepairRecord, error) {
		record := wf.ComputedOf(c, repairBeads)
		record.Invocations = append(record.Invocations, record.Pending)
		record.Pending = ""
		return record, nil
	}
	repairSettled := wf.NewCompute[SweepRepairSettled, sweepRepairRecord](d, settledValue)
	// Drafting may add run artifacts, but may not silently change either tested
	// product input before the successful report. The fresh shared observation
	// journals its proof without mutating the captured measurement.
	reportPairObservation := ObserveSuiteMeasurement(executable, "{workdir}", RunDirPath)
	reportPair := wf.NewCompute[ReportMeasurementGate, bool](d, func(c wf.Ctx) (bool, error) {
		result, err := wf.Observed(c, reportPairObservation)
		if err != nil {
			return false, err
		}
		check, err := decodeSweepMeasurement(result)
		if err != nil {
			return false, err
		}
		return check.Usable && check.Measurement.Status == "pass" && check.Measurement.Exit == 0 && check.Measurement == wf.ComputedOf(c, sweepRead).Measurement, nil
	})
	reportPair.Observes(reportPairObservation)
	reportPair.Retry(wf.Retry[ReportMeasurementGate](wf.Const(1), reportPair.To(stalled.Cmd, "report pair unreadable")).OnClass(wf.Unavailable, reportPair.To(stalled.Cmd, "report pair unavailable")))
	type ReportPairInvalidChecked struct{}
	invalidFacts := shell.Observe(shell.Run("bash", "-c", `cat "$1"`, "report-invalid-facts", RunMDPath).In("{workdir}"))
	invalidChecked := wf.NewCompute[ReportPairInvalidChecked, edgeChecked](d, func(c wf.Ctx) (edgeChecked, error) {
		if outcome := wf.EdgeOutcome(c); outcome.Failed() {
			return edgeChecked{}, fmt.Errorf("persist report invalidation: %s", edgeError(outcome))
		}
		actual, err := wf.Observed(c, invalidFacts)
		if err != nil {
			return edgeChecked{}, err
		}
		if actual.Exit != 0 {
			return edgeChecked{}, fmt.Errorf("persist report invalidation: readback unavailable")
		}
		buckets, sweeps, fixes := 0, 0, 0
		inside := false
		for _, line := range strings.Split(actual.Stdout, "\n") {
			if line == "codeBuckets:" {
				buckets++
				inside = true
				continue
			}
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				inside = false
			}
			if inside && strings.HasPrefix(line, "  sweep:") {
				if line != "  sweep: INVALID measurement" {
					return edgeChecked{}, fmt.Errorf("persist report invalidation: stale sweep")
				}
				sweeps++
			}
			if strings.HasPrefix(line, "sweepFix:") {
				if line != "sweepFix: INVALID post-draft product pair; report blocked" {
					return edgeChecked{}, fmt.Errorf("persist report invalidation: stale sweepFix")
				}
				fixes++
			}
		}
		if buckets != 1 || sweeps != 1 || fixes != 1 {
			return edgeChecked{}, fmt.Errorf("persist report invalidation: missing or duplicate facts")
		}
		return edgeChecked{}, nil
	})
	invalidChecked.Observes(invalidFacts)
	wf.ChecksEdge(invalidChecked)
	invalidDone := invalidChecked.To(stalled.Cmd, "report invalidation persisted")
	invalidChecked.Route(func(edgeChecked, wf.Ctx) wf.Edge[ReportPairInvalidChecked] { return invalidDone }, invalidDone)
	reportPairValid := wf.NewEnum(d, "report-pair-valid", true, false)
	reportPair.RouteCases(wf.Cases[ReportMeasurementGate, bool](func(valid bool) bool { return valid }, reportPairValid,
		wf.On(true, reportPair.To(report.Cmd, "final report pair revalidated")),
		wf.On(false, reportPair.To(invalidChecked, "post-draft product pair changed").With(sweepFacts(SuiteMeasurement{Status: "invalid"}), topSetField("sweepFix", "INVALID post-draft product pair; report blocked"))),
	))

	// ------------------------------------------------ S7, S8 and the stop set
	finish := wf.NewSub[Finish](d, finishChild, func(c wf.Ctx) FinishInput {
		return FinishInput{
			Report:       wf.RefOf(c, finalReportArt),
			Branch:       topSkillBranchPrefix + c.Param(slug),
			BaseBranch:   c.Param(base),
			Base:         wf.RefOf(c, baseArt),
			EpicID:       epicOf(c),
			WorktreePath: worktreeOf(c),
			Worktree:     wf.RefOf(c, wtArt),
			Outermost:    true,
			Phase:        PhaseReport,
			Tip:          wf.OutputOf(c, draft).Tip,
			Options:      wf.OptionsOf(c, opts),
		}
	})
	done := wf.NewTerminal[Done](d, wf.Success)
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)
	stopRestart := wf.NewTerminal[StopRestart](d, wf.Stopped)
	stopAsk := wf.NewTerminal[StopAsk](d, wf.Stopped)
	stopDesignReview := wf.NewTerminal[StopDesignReview](d, wf.Stopped)
	stopCapped := wf.NewTerminal[StopCappedBlocking](d, wf.Stopped)
	stopDesign := wf.NewTerminal[StopDesign](d, wf.Stopped)
	stopStalled := wf.NewTerminal[StopStalled](d, wf.Stalled)
	invalidChecked.Retry(wf.Retry[ReportPairInvalidChecked](wf.Const(1), invalidChecked.To(stopStalled, "report invalidation verification failed")).OnClass(wf.Unavailable, invalidChecked.To(stopStalled, "report invalidation readback unavailable")))

	// ------------------------------------------------ artifacts
	// run.md is rewritten at each phase boundary, by the last state of the phase.
	runMD := func(s wf.State) wf.Artifact[RunMD] { return wf.NewArtifact[RunMD](s, "run.md", RunMDPath) }
	baseArt = wf.NewArtifact[BaseRecord](workspace, "base", BaseRecordPath)
	wtArt = wf.NewArtifact[WorktreeRecord](workspace, "integration-worktree", WorktreeRecordPath)
	rmCreate = runMD(createRunMD.Cmd)
	specArt = wf.NewArtifact[Spec](design, "spec", SpecPath)
	epicArt = wf.NewArtifact[EpicRecord](design, "epic", EpicRecordPath)
	rmDesign = runMD(design)
	codeLedgerArt := wf.NewArtifact[CodeLedger](code, "codeBuckets", CodeLedgerPath)
	reviewArt := wf.NewArtifact[FinalReview](code, "final-review", FinalReviewPath)
	rmLanded = runMD(codeLanded)
	reportArt = wf.NewArtifact[RoastReport](roastCode, "roast-report", RoastReportPath)
	roastFindingsArt := wf.NewArtifact[FindingsLedger](roastCode, "roast-findings", topLedgerPath+"#roast")
	rmRoast = runMD(roastCode)
	rmFix = runMD(converged.Cmd)
	keysArt := wf.NewArtifact[topKeysFile](keys.Cmd, "finding-keys", topKeysPath)
	ledgerArt = wf.NewArtifact[FindingsLedger](ledger.Cmd, "findings-ledger", topLedgerPath)
	stepArt := wf.NewArtifact[StepBackRecord](stepAgent, "step-back", StepBackPath)
	filterArt := wf.NewArtifact[topScopeFilter](scopeAgent, "scope-filter", ScopeFilterPath)
	punchArt = wf.NewArtifact[PunchList](punch.Cmd, "punch-list", PunchListPath)
	amendArt := wf.NewArtifact[AmendRecord](redesignCode, "amend", AmendPath)
	reenterLedgerArt := wf.NewArtifact[CodeLedger](reenter, "codeBuckets", CodeLedgerPath)
	rmReenter = runMD(reenter)
	regressionLedgerArt := wf.NewArtifact[CodeLedger](regression, "codeBuckets", CodeLedgerPath)
	rmGate = runMD(drift)
	rmConflict = runMD(conflict)
	finalReportArt = wf.NewArtifact[FinalReport](draft, "report", ReportPath)
	rmReport = runMD(report.Cmd)
	cleanupArt := wf.NewArtifact[CleanupFacts](finish, "cleanup-facts", CleanupFactsPath)
	rmFinish = runMD(finish)

	// What each state reads. P0-P5 read nothing (see the header comment).
	wf.Consumes(createRunMD.Cmd, baseArt, wtArt)
	wf.Consumes(design, rmCreate)
	wf.Consumes(code, rmDesign, epicArt, wtArt)
	wf.Consumes(collect.Cmd, codeLedgerArt, reviewArt, rmDesign)
	wf.Consumes(codeLanded, codeLedgerArt)
	wf.Consumes(roastCode, rmLanded, specArt, punchArt)
	wf.Consumes(roundArg, reportArt, rmRoast)
	wf.Consumes(converged.Cmd, reportArt, rmRoast)
	wf.Consumes(keys.Cmd, reportArt)
	wf.Consumes(ledger.Cmd, reportArt, keysArt, roastFindingsArt)
	wf.Consumes(stepAgent, ledgerArt)
	wf.Consumes(stepBack.Cmd, ledgerArt, stepArt, keysArt)
	wf.Consumes(capTest, stepArt)
	wf.Consumes(redesignGate, stepArt)
	wf.Consumes(redesignCode, ledgerArt, specArt, rmFix)
	wf.Consumes(scopeAgent, ledgerArt, keysArt)
	wf.Consumes(scope.Cmd, keysArt, filterArt)
	wf.Consumes(punch.Cmd, filterArt, rmFix)
	wf.Consumes(punchRead, punchArt, epicArt)
	wf.Consumes(fixBeads, punchArt, epicArt)
	wf.Consumes(fixWire, epicArt)
	wf.Consumes(reenter, epicArt, wtArt, punchArt, amendArt)
	wf.Consumes(regression, epicArt, wtArt, reportArt)
	wf.Consumes(drift, baseArt, wtArt, rmFix)
	wf.Consumes(conflict, baseArt, wtArt)
	wf.Consumes(sweep, codeLedgerArt, reenterLedgerArt, regressionLedgerArt)
	suiteMeasurementArt := wf.NewArtifact[SuiteMeasurement](sweep, "suite-measurement", RunDirPath+"/suite-measurement.json")
	sweepRepairArt := wf.NewArtifact[sweepRepairRecord](sweepRead, "sweep-repair", RunDirPath+"/sweep-repair.json")
	wf.Consumes(sweepFix, codeLedgerArt, suiteMeasurementArt, sweepRepairArt)
	wf.Consumes(sweepPrepare, codeLedgerArt, sweepRepairArt)
	proofArt := wf.NewArtifact[SuiteRevalidation](sweepMeasure, "suite-revalidation", RunDirPath+"/suite-revalidation.json")
	repairProofArt := wf.NewArtifact[SuiteRevalidation](repairRevalidate, "suite-revalidation", RunDirPath+"/suite-revalidation.json")
	receiptArt := wf.NewArtifact[wf.RunResult](sweep, "suite-receipt", RunDirPath+"/suite-receipt.json")
	wf.Consumes(sweepRead, proofArt, suiteMeasurementArt, receiptArt)
	wf.Consumes(diagnosis, suiteMeasurementArt, repairProofArt, sweepRepairArt)
	wf.Consumes(repairIntent, sweepRepairArt)
	runMD(repairIntent)
	wf.NewArtifact[sweepRepairRecord](repairSettled, "sweep-repair", RunDirPath+"/sweep-repair.json")
	wf.Consumes(repairSettled, sweepRepairArt)

	wf.Consumes(repairCode, epicArt, wtArt)
	repairLedgerArt := wf.NewArtifact[CodeLedger](repairCode, "codeBuckets", CodeLedgerPath)
	repairReviewArt := wf.NewArtifact[FinalReview](repairCode, "final-review", FinalReviewPath)
	wf.Consumes(repairCollect.Cmd, repairLedgerArt, repairReviewArt)
	wf.Consumes(draft, codeLedgerArt, reviewArt, repairLedgerArt, repairReviewArt, suiteMeasurementArt, sweepRepairArt)
	wf.Consumes(reportPair, finalReportArt, suiteMeasurementArt, sweepRepairArt)
	wf.Consumes(report.Cmd, finalReportArt, rmGate, rmConflict)
	wf.Consumes(stalled.Cmd, rmGate, rmConflict)
	wf.Consumes(finish, finalReportArt, baseArt, wtArt, rmReport)
	wf.Consumes(done, cleanupArt, rmFinish, rmReenter)

	// Every Compute that reads an Observation declares it and its unavailable
	// route. The pre-flight and workspace reads stop hard (the world is not
	// readable); the fix-loop reads stop for a restart, which resumes at the
	// recorded phase. CodeLanded reads no Observation (it folds the latest
	// super-code outcome), so it declares neither.
	tracker.Observes(trackerProbe)
	tracker.Retry(wf.Retry[PreflightTracker](wf.Const(1), tracker.To(stopHard, "PreflightTracker failed x1")).
		OnClass(wf.Unavailable, tracker.To(stopHard, "tracker read unavailable: stop (hard)")))
	skill.Observes(pluginProbe)
	skill.Retry(wf.Retry[SkillVersion](wf.Const(1), skill.To(stopHard, "SkillVersion failed x1")).
		OnClass(wf.Unavailable, skill.To(stopHard, "plugin.json read unavailable: stop (hard)")))
	resume.Observes(runWorktrees, resumePhase, resumeEpic)
	resume.Retry(wf.Retry[ResumeDiscovery](wf.Const(1), resume.To(stopHard, "ResumeDiscovery failed x1")).
		OnClass(wf.Unavailable, resume.To(stopHard, "worktree list unavailable: stop (hard)")))
	workspace.Observes(baseProbe)
	workspace.Retry(wf.Retry[Workspace](wf.Const(1), workspace.To(stopHard, "Workspace failed x1")).
		OnClass(wf.Unavailable, workspace.To(stopHard, "base read unavailable: stop (hard)")))
	punchRead.Observes(scopeOut, punchFile, gateBeads)
	punchRead.Retry(wf.Retry[PunchItems](wf.Const(1), punchRead.To(stopRestart, "PunchItems failed x1")).
		OnClass(wf.Unavailable, punchRead.To(stopRestart, "punch list unreadable: restart")))
	fixWire.Observes(gateBeads)
	fixWire.Retry(wf.Retry[FixWire](wf.Const(1), fixWire.To(stopRestart, "FixWire failed x1")).
		OnClass(wf.Unavailable, fixWire.To(stopRestart, "fix beads unreadable: restart")))
	roastCode.Observes(roastHead)
	roastCode.Retry(wf.Retry[RoastCode](wf.Const(1), roastCode.To(stopHard, "RoastCode failed x1")).
		OnClass(wf.Unavailable, roastCode.To(stopHard, "branch head unreadable: stop (hard)")))
	drift.Observes(git.MergeBase("{integrationWorktree}", "{base}", "HEAD"), git.RevParse("{integrationWorktree}", "{base}"), gateBeads)
	drift.Retry(wf.Retry[FinalSHAGate](wf.Const(1), drift.To(stopRestart, "FinalSHAGate failed x1")).
		OnClass(wf.Unavailable, drift.To(stopRestart, "base drift read unavailable: restart")))

	// ------------------------------------------------ edges: P0-P6
	tracker.RouteCases(wf.Cases[PreflightTracker, bool](func(ok bool) bool { return ok }, trackerOK,
		wf.On(true, tracker.To(capability, "bd --version and bd list succeed")),
		wf.On(false, tracker.To(stopHard, "tracker unavailable: stop (hard)")),
	))

	capability.RouteCases(wf.Cases[PreflightCapability, topCapability](func(k topCapability) topCapability { return k }, capabilities,
		wf.On(capWorkflow, capability.To(skill, "Workflow tool loaded: codeMechanism=claude-workflow")),
		wf.On(capSubagents, capability.To(skill, "ordinary subagents (subagents): fallback edges for S3, S4, S5")),
		wf.On(capNone, capability.To(stopHard, "neither capability: stop (hard)")),
	))

	skill.RouteCases(wf.Cases[SkillVersion, topSkill](func(k topSkill) topSkill { return k }, skills,
		wf.On(skillCurrent, skill.To(resume, "loaded skill matches plugin.json")),
		wf.On(skillUnknown, skill.To(resume, "lookup failed: warn, continue degraded")),
		wf.On(skillStale, skill.To(stale, "stale: restart or follow the cache")),
	))
	stale.Answers(
		wf.On(staleRestart, stale.To(stopRestart, "restart on the updated plugin")),
		wf.On(staleFollow, stale.To(resume, "follow the cached skill source (skillSource: written at P6)")),
	)

	resumeTargets := map[Phase]struct {
		to    wf.State
		label string
	}{
		PhaseDesign:      {design, "resume at design: super-design re-enters at step 1 (not idempotent)"},
		PhaseRoastDesign: {design, "resume at roast-design: super-design replays its recorded roast state"},
		PhaseCode:        {code, "resume at code: a closed epic skips to S4"},
		PhaseRoastCode:   {roastCode, "resume at roast-code: any roastCodeExit means no further rounds"},
		PhaseFixLoop:     {roundArg, "resume at fix-loop: recorded step-back and scope-filter decisions are replayed"},
		PhaseReport:      {sweepPrepare, "resume at report"},
		PhaseFinish:      {finish, "resume at finish: verifies the merge, does not re-test the gate"},
		PhaseDone:        {done, "resume at done"},
	}
	resumeCases := []wf.Case[ResumeDiscovery, topResume]{
		wf.On(resumeNone, resume.To(flags, "no run found: a fresh run")),
		wf.On(resumeMany, resume.To(stopAsk, "two or more runs: stop and ask")),
		wf.On(resumeUnrecorded, resume.To(stopAsk, "run.md records no epic past design: stop and ask")),
	}
	for _, ph := range Phases {
		t := resumeTargets[ph]
		resumeCases = append(resumeCases, wf.On(topResume("resume:"+string(ph)), resume.To(t.to, t.label)))
	}
	resume.RouteCases(wf.Cases[ResumeDiscovery, topResumeRecord](func(r topResumeRecord) topResume { return r.Key }, resumes, resumeCases...))

	flags.RouteCases(topNext[Flags, Options](flags.To(workspace, "flags resolved")))

	// A failed external effect on these edges would falsify the state they enter:
	// the run branch has no worktree, run.md was never committed. Each goes
	// through an edge check (edgecheck.go) that stops the run (hard).
	worktreeChk := edgeCheck[WorktreeChecked](d, writeRunMD, stopHard)
	runMDChk := edgeCheck[RunMDChecked](d, design, stopHard)
	workspace.RouteCases(topNext[Workspace, BaseRecord](workspace.To(worktreeChk, "worktree cut, base observed").With(
		git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"))))

	writeRunMD.RouteCases(wf.Cases[WriteRunMD, wf.RunResult](func(r wf.RunResult) bool { return r.Exit == 0 }, wrote,
		wf.On(true, writeRunMD.To(createRunMD.Cmd, "run.md written (phase: design)")),
		wf.On(false, writeRunMD.To(stopHard, "run.md not written: stop (hard)")),
	))

	createRunMD.Route(wf.On(MarkerOK, createRunMD.To(runMDChk, "run.md committed (phase: design)").With(
		git.Commit(wf.KeyOf("run-md", "{slug}"), "{integrationWorktree}", "{slug}: run.md", RunMDPath))))

	// ------------------------------------------------ edges: S1/S2/S2a, S3
	design.Exits(
		// The epic is known once the design is ready: written before the phase,
		// so a run.md at phase code always names it (resume reads both).
		wf.OnExit[DesignReady](design.To(code, "design ready").With(topSetField("epic", "{epicId}"), setPhase(string(PhaseCode)))),
		wf.OnExit[DesignReview](design.To(stopDesignReview, "plan one-shot: design-review pending")),
		wf.OnExit[DesignCappedBlocking](design.To(stopCapped, "design roast capped with Blocking findings")),
		wf.OnExit[DesignStopped](design.To(stopDesign, "super-design stopped")),
	)

	// Budget and outage stops relaunch the coordinator (lane A S3); the relaunch
	// count is the visit bound.
	code.Exits(
		wf.OnExit[CodeDrained](code.To(collect.Cmd, "drained").With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](code.To(code, "budget stop: relaunch")),
		wf.OnExit[CodeOutage](code.To(code, "outage stop: relaunch")),
		wf.OnExit[CodeBlocked](code.To(collect.Cmd, "blocked: collect with the stalled status").With(setCodeBuckets(true))),
		wf.OnExit[CodeStalled](code.To(collect.Cmd, "stalled: collect with the stalled status").With(setCodeBuckets(true))),
	)
	// Arrivals 1..3 launch super-code (the first launch and two relaunches); the
	// fourth takes the over edge.
	wf.MaxVisits(wf.Const(3), code.To(collect.Cmd, "relaunch bound spent: collect with the stalled status").With(setCodeBuckets(true)))

	// Collection exit 3 retains the gap; exit 4 degrades the same way. Both rise
	// collectionGaps, which CapThrashTest and ConvergedTest read to block
	// re-entry. Exit 2 is a wrong call, fixed once, then a hard stop.
	collect.Route(
		wf.On(CollectPreserved, collect.To(codeLanded, "review collection preserved")),
		wf.On(CollectBadInput, collect.To(collect.Cmd, "bad invocation: fix the call and re-run")),
		wf.On(CollectGaps, collect.To(codeLanded, "evidence gaps: retained; CapThrashTest and ConvergedTest block re-entry").With(collectionGaps.Inc())),
		wf.On(CollectNodeUnavailable, collect.To(codeLanded, "node unavailable: gap recorded").With(collectionGaps.Inc())),
	)
	// Once per run, growing with rounds: cap = 2 + roastCodeRound arrivals in the
	// run. One arrival per launch (a relaunch or a round), so one wrong call per
	// run is repaired; the arrival past the cap stops hard.
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(roastCodeRound)), collect.To(stopHard, "collection call never repaired"))

	// The round counter rises on the edge into RoastCode (monotone, never reset).
	codeLanded.RouteCases(wf.Cases[CodeLanded, bool](func(ok bool) bool { return ok }, landed,
		wf.On(true, codeLanded.To(roastCode, "code landed: roast round").With(setPhase(string(PhaseRoastCode)), roastCodeRound.Inc())),
		wf.On(false, codeLanded.To(sweepPrepare, "code did not land: nothing to review, report the stalled status").With(setPhase(string(PhaseReport)))),
	))

	// ------------------------------------------------ edges: S4, S5.0
	// skipCodeRoast routes around the Sub to the final-SHA gate; the executor
	// evaluates the guard before launching the child.
	roastCode.To(drift, "skipCodeRoast: route around the code roast").
		When(wf.Field(opts, func(o *Options) *bool { return &o.SkipCodeRoast }).Is(true))
	roastCode.Exits(
		wf.OnExit[RoastConverged](roastCode.To(roundArg, "converged: confirm with report-verdict").With(setPhase(string(PhaseFixLoop)))),
		wf.OnExit[RoastNotConverged](roastCode.To(roundArg, "findings: report-verdict").With(setPhase(string(PhaseFixLoop)))),
		wf.OnExit[RoastCapped](roastCode.To(roundArg, "roast cap: report-verdict").With(setPhase(string(PhaseFixLoop)))),
		wf.OnExit[RoastDegraded](roastCode.To(roundArg, "degraded round: report-verdict").With(setPhase(string(PhaseFixLoop)))),
	)

	roundArg.RouteCases(topNext[RoundArg, reportsOut](roundArg.To(converged.Cmd, "round named, report path and flags bound")))

	// The loop-exit marker is written first, on the edge that exits (invariant 7).
	// The regression pass is a re-entry (S5.R): a retained collection gap sends
	// it to the final-SHA gate, the fix-regression bead still filed.
	// A fix-regression bead that failed to file leaves the regression pass with
	// nothing to fix: the run stops for a restart, as for the fix beads below.
	regFiledChk := edgeCheck[RegressionFiled](d, regression, stopRestart)
	regBlockedFiledChk := edgeCheck[RegressionBlockedFiled](d, drift, stopRestart)
	toRegression := regItems.To(regFiledChk, "converged with [fix-regression]: file only those")
	regressionBlocked := regItems.To(regBlockedFiledChk, "converged with [fix-regression], collection gap retained: re-entry blocked")
	// The declared candidates keep the template bead for render and hash; the
	// closure returns the same edges with one concrete bead per tagged finding.
	regressionBead0 := bd.Create(bd.IssueKey("sp:{epicId}", "fix-regression-{round}: {finding.title}"),
		designIssueIn("{epicId}", "fix-regression-{round}: {finding.title}", "{finding.description}", "sp:{epicId}"))
	regItems.Observes(regressionScan)
	regItems.Retry(wf.Retry[RegressionItems](wf.Const(1), regItems.To(drift, "unreadable report: the findings cannot be filed, degrade").
		With(topSetField("roastCodeExit", "degraded-regression"))))
	regItems.Route(func(items []regressionItem, c wf.Ctx) wf.Edge[RegressionItems] {
		epic, round := epicOf(c), c.Count(roastCodeRound)
		effs := make([]wf.Effect, len(items))
		for i, it := range items {
			effs[i] = regressionBead(epic, round, it)
		}
		if reentryBlocked(c.Count(collectionGaps)) {
			return regressionBlocked.With(effs...)
		}
		return toRegression.With(effs...)
	}, toRegression.With(regressionBead0), regressionBlocked.With(regressionBead0))
	converged.Cmd.RouteCases(wf.Cases[ConvergedTest, wf.RunResult](topVerdictOf, verdicts,
		wf.On(verdictConverged, converged.To(drift, "converged, no regressions: roastCodeExit written").
			With(topSetField("roastCodeExit", topRoastCodeExitConverged))),
		wf.On(verdictRegression, converged.To(regItems, "converged with [fix-regression]: read the tagged findings").
			With(topSetField("roastCodeExit", topRoastCodeExitConverged))),
		wf.On(verdictOpen, converged.To(keys.Cmd, "not converged: step back")),
		wf.On(verdictBad, converged.To(drift, "unreadable report: unknown inspection is never clean").
			With(topSetField("roastCodeExit", "degraded"))),
	))

	// ------------------------------------------------ edges: S5.1
	// Each script's wrong call is fixed once, then the round degrades to the
	// final-SHA gate with the exit recorded. The caps below count visits over
	// the whole run (never reset), so the allowance grows with roastCodeRound
	// (cap = round + k) and an earlier round's repair uses up a later one's.
	degrade := func(from string) wf.Effect { return topSetField("roastCodeExit", "degraded-"+from) }
	keys.Route(
		wf.On(VerdictKeysOK, keys.To(ledger.Cmd, "keys file written")),
		wf.On(VerdictKeysBadInput, keys.To(keys.Cmd, "bad invocation: fix the call and re-run")),
		wf.On(VerdictKeysNoKeys, keys.To(drift, "report kind has no keys: degrade").With(degrade("keys"))),
	)
	// Once per run, growing with rounds: one arrival per round, so cap = roastCodeRound + 1
	// leaves one repair of a wrong call per run; the arrival past it degrades.
	wf.MaxVisits(wf.Count(roastCodeRound).Plus(wf.Const(1)), keys.To(drift, "keys call never repaired: degrade").With(degrade("keys")))

	// findings-ledger exit 2: drop the named input and retry once, else degrade.
	ledger.Route(
		wf.On(LedgerOK, ledger.To(stepAgent, "ledger rebuilt")),
		wf.On(LedgerBadInput, ledger.To(ledger.Cmd, "bad input: drop the named report and retry")),
	)
	// Once per run, growing with rounds: one arrival per round, so cap = roastCodeRound + 1
	// leaves one repair of a wrong call per run; the arrival past it degrades.
	wf.MaxVisits(wf.Count(roastCodeRound).Plus(wf.Const(1)), ledger.To(stepAgent, "ledger degraded: step-back without it"))

	stepAgent.Spec(tieredPromptFile(SkillPrompt("super-design/step-back-prompt.md"), ledgerArt, stepArt,
		wf.Bound("MODE", "code"),
		wf.Bound("ARTIFACT", inWorktree(SpecPath)+", branch "+topSkillBranchPrefix+"{slug} against base {base} (review with git diff {base}...) and epic {epicId}"),
		wf.Bound("LEDGER_PATH", inWorktree(topLedgerPath)), wf.Bound("KEYS_FILE", inWorktree(topKeysPath)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("ROOT_TOPIC", "{slug}"), wf.Bound("N", "{round}"),
		wf.Bound("ABS_PATH", inWorktree("{reportPath}")),
		wf.Bound("Each earlier round's step-back file", "none — first round; from round 2, the earlier rounds' *-step-back.md files in "+inWorktree(RunDirPath))),
		wf.Retry[StepBackAgent](wf.Const(2), stepAgent.To(capTest, "step-back failed twice: cap and thrash test (no record: local)")))
	stepAgent.RouteCases(topNext[StepBackAgent, topStepOut](stepAgent.To(stepBack.Cmd, "step-back written").With(stepBackRecords.Inc(), stepBackWritten.Inc())))

	// step-back-check 0 -> the cap and thrash test; 3 -> one re-dispatch per round
	// (oncePerScope over stepBackRedispatches/roastCodeRound); 2 -> fix the call. Rejected twice: the cap test
	// decides a forced redesign by trigger, else the round is local.
	redispatch := stepBack.To(stepAgent, "rejected: one re-dispatch")
	rejectedTwice := stepBack.To(capTest, "rejected twice: forced redesign only on a trigger, else local")
	stepBack.Route(
		wf.On(StepBackOK, stepBack.To(capTest, "record valid").With(stepBackValid.Inc())),
		oncePerScope(StepBackRejected, stepBackRedispatches, redispatch, rejectedTwice),
		wf.On(StepBackBadInput, stepBack.To(stepBack.Cmd, "bad invocation: fix the call and re-run")),
	)
	// Every record written (a round's first or its re-dispatch) is one arrival,
	// so arrivals = records + repairs and cap = stepBackRecords + 1 leaves one
	// bad-invocation repair per run; the arrival past it goes to the cap and
	// thrash test.
	wf.MaxVisits(wf.Count(stepBackRecords).Plus(wf.Const(1)),
		stepBack.To(capTest, "step-back call never repaired: cap and thrash test"))

	// ------------------------------------------------ edges: S5.2
	// One arrival per round (every path to a re-entry crosses CapThrashTest once),
	// so arrival k is round k. Lane A exits when roastCodeRound >= 3 +
	// redesignCycles.code: with cap 2 + redesignCycles.code, arrivals 1 and 2 enter
	// and arrival 3 (round 3, no redesign) takes the cap edge, so no fourth roast
	// round runs; each redesign cycle adds one round. Thrash exits; redesign needs
	// a recommendation and a budget below two.
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(redesignCyclesCode)),
		capTest.To(drift, "round cap reached: roastCodeRound >= 3 + redesignCycles.code").With(
			topSetField("roastCodeExit", "capped"), topSetField("roastCodeCapped", "capped-round-{round} · {reportPath}")))
	capTest.RouteCases(wf.Cases[CapThrashTest, topCap](func(k topCap) topCap { return k }, caps,
		wf.On(capThrash, capTest.To(drift, "thrash: no further round").With(topSetField("roastCodeExit", "thrash"))),
		wf.On(capLocal, capTest.To(scopeAgent, "local fix")),
		wf.On(capRedesign, capTest.To(redesignGate, "redesign recommended, budget left")),
		wf.On(capGapBlocked, capTest.To(drift, "collection gap retained: re-entry blocked, the loop exits").With(topSetField("roastCodeExit", "collection-gap"))),
	))
	redesignGate.Answers(
		wf.On(redesignTake, redesignGate.To(redesignCode, "redesign cycle").With(redesignCyclesCode.Inc(),
			treeDumpEffect(wf.KeyOf("tree-dump", "amend-code", "{epicId}", "{round}"), "{epicId}"))),
		wf.On(redesignLocal, redesignGate.To(scopeAgent, "declined: local fix, parked")),
	)

	// ------------------------------------------------ edges: S5.3, S5.4
	scopeAgent.Spec(tieredPromptFile(SkillPrompt("super-auto/scope-filter-prompt.md"),
		wf.As("GOAL_AND_SCOPE", specArt), wf.As("CONFIRMED_FINDINGS", keysArt), wf.As("CLUSTERS", ledgerArt), filterArt),
		wf.Retry[ScopeAgent](wf.Const(2), scopeAgent.To(drift, "scope filter failed twice: no routes, a gap").With(degrade("scope"))))
	scopeAgent.RouteCases(topNext[ScopeAgent, topFilterOut](scopeAgent.To(scope.Cmd, "filter JSON written")))

	// Exit 4 (jq unavailable) leaves no routes: a gap, and the loop exits.
	scope.Route(
		wf.On(ScopeOK, scope.To(punch.Cmd, "dispositions validated")),
		wf.On(ScopeBadInput, scope.To(scope.Cmd, "bad invocation: fix the call and re-run")),
		wf.On(ScopeJQUnavailable, scope.To(drift, "jq unavailable: no routes, a gap").With(degrade("scope-jq"))),
	)
	// Once per run, growing with rounds: one arrival per round, so cap = roastCodeRound + 1
	// leaves one repair of a wrong call per run; the arrival past it degrades.
	wf.MaxVisits(wf.Count(roastCodeRound).Plus(wf.Const(1)), scope.To(drift, "scope call never repaired: no routes, a gap").With(degrade("scope")))

	punch.Route(
		wf.On(ScopeProjected, punch.To(punchRead, "punch list projected")),
		wf.On(ScopeProjectGaps, punch.To(punchRead, "evidence gaps: retained")),
		wf.On(ScopeProjectBadInput, punch.To(drift, "projection bad input: no routes, a gap").With(degrade("punch"))),
		wf.On(ScopeProjectNodeUnavailable, punch.To(drift, "node unavailable: no routes, a gap").With(degrade("punch-node"))),
	)

	// Fix beads: reopen the epic, file each in-scope finding with the I3 triple
	// and a Covers: line, and block the sweep on it with a `blocked-by <id>:
	// consumes ...` reason. The declared candidate carries the template effects
	// (render, hash and invariant 5 read them); the route closure returns the same
	// edge with one concrete effect set per finding, which is what runs.
	// A failed filing means the fix loop re-enters over beads that do not exist:
	// the run stops for a restart.
	fixFiledChk := edgeCheck[FixFiled](d, fixWire, stopRestart)
	fixBase := fixBeads.To(fixFiledChk, "fix beads filed")
	fixDeclared := fixBase.With(
		bd.UpdateStatus(wf.KeyOf("fix", "reopen", "{epicId}", "{round}"), "{epicId}", bd.Open),
		bd.Create(bd.IssueKey("sp:{epicId}", "fix-code-{round}: {finding.title}"),
			designIssueIn("{epicId}", "fix-code-{round}: {finding.title}", "{finding.description}\nCovers: {finding.key}", "sp:{epicId}")))
	fixWiredChk := edgeCheck[FixWired](d, reenter, stopRestart)
	wireBase := fixWire.To(fixWiredChk, "fix beads wired to the sweep")
	wireDeclared := wireBase.With(
		bd.DepAdd(wf.KeyOf("fix", "dep", "{round}", "{finding.key}"),
			"{sweep.id}", "{fix.id}", fmt.Sprintf(topFixDepReason, "{fix.id}", "{finding.location}")))
	noWork := fixBeads.To(drift, "no in-scope work: the loop exits").With(topSetField("roastCodeExit", "no-in-scope"))
	punchRead.RouteCases(topNext[PunchItems, topFixBeads](punchRead.To(fixBeads, "punch list and beads read")))
	fixBeads.RouteCases(wf.Cases[FileFixBeads, bool](func(b bool) bool { return b }, haveWork,
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FileFixBeads] {
			out := wf.ComputedOf(c, punchRead)
			round, epic := c.Count(roastCodeRound), epicOf(c)
			effs := []wf.Effect{bd.UpdateStatus(wf.KeyOf("fix", "reopen", epic, fmt.Sprint(round)), epic, bd.Open)}
			for _, it := range out.Items {
				title := fixTitle(round, it)
				effs = append(effs, bd.Create(bd.IssueKey("sp:"+epic, title),
					designIssueIn(epic, title, it.Description+"\nCovers: "+it.Key, "sp:"+epic)))
			}
			return fixBase.With(effs...)
		}, fixDeclared),
		wf.On(false, noWork),
	))
	// Each fix bead blocks the sweep: dependent the sweep, blocker the fix, both
	// ids read from the epic's beads now that the fixes exist. No sweep bead, or
	// a fix not found: no edge for it.
	fixWire.RouteCases(wf.CasesOpen[FixWire, topFixBeads](func(topFixBeads) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FixWire] {
			beads, err := wf.Observed(c, gateBeads)
			if err != nil {
				return wireBase
			}
			round, sweepID := c.Count(roastCodeRound), beadIDByTitle(beads, topSweepPrefix)
			var effs []wf.Effect
			for _, it := range wf.ComputedOf(c, punchRead).Items {
				fixID := beadIDByExactTitle(beads, fixTitle(round, it))
				if sweepID == "" || fixID == "" {
					continue
				}
				effs = append(effs, bd.DepAdd(wf.KeyOf("fix", "dep", fmt.Sprint(round), it.Key), sweepID, fixID,
					fmt.Sprintf(topFixDepReason, fixID, it.Location)))
			}
			return wireBase.With(effs...)
		}, wireDeclared)).Otherwise(wireBase))

	// ------------------------------------------------ edges: S5.5, S5.D, S5.R
	reenter.Exits(
		wf.OnExit[CodeDrained](reenter.To(collect.Cmd, "drained: collect the review, then the next roast round").With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](reenter.To(reenter, "budget stop: relaunch")),
		wf.OnExit[CodeOutage](reenter.To(reenter, "outage stop: relaunch")),
		wf.OnExit[CodeBlocked](reenter.To(collect.Cmd, "blocked: collect with the stalled status").With(setCodeBuckets(true))),
		wf.OnExit[CodeStalled](reenter.To(collect.Cmd, "stalled: collect with the stalled status").With(setCodeBuckets(true))),
	)
	// Once per run, growing with rounds: cap = 2 + roastCodeRound arrivals in the
	// run. One arrival per round plus the relaunches: two relaunches per run, as
	// S3 (arrivals 1..cap relaunch; the next collects with the stalled status).
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(roastCodeRound)), reenter.To(collect.Cmd, "relaunch bound spent: collect with the stalled status").With(setCodeBuckets(true)))

	redesignCode.Exits(
		wf.OnExit[RedesignApplied](redesignCode.To(reenter, "amend applied: re-enter code").With(roastDesignRound.Inc())),
		wf.OnExit[RedesignAborted](redesignCode.To(scopeAgent, "aborted: local fix")),
		wf.OnExit[RedesignThrash](redesignCode.To(drift, "thrash: the loop exits").With(topSetField("roastCodeExit", "thrash"))),
		wf.OnExit[RedesignUnfiled](redesignCode.To(drift, "specs committed, beads not filed: the loop exits, redesign recorded").With(topSetField("roastCodeExit", "redesign-unfiled"))),
	)
	// Arrivals 1 and 2 are the two redesign cycles; the third parks as a local fix
	// (CapThrashTest's redesignCycles < 2 keeps this edge a backstop).
	wf.MaxVisits(wf.Const(2), redesignCode.To(scopeAgent, "redesign budget spent: park, local fix"))

	regression.Exits(
		wf.OnExit[CodeDrained](regression.To(drift, "regression pass done").With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](regression.To(regression, "budget stop: relaunch")),
		wf.OnExit[CodeOutage](regression.To(regression, "outage stop: relaunch")),
		wf.OnExit[CodeBlocked](regression.To(drift, "blocked: reported at the gate").With(setCodeBuckets(true))),
		wf.OnExit[CodeStalled](regression.To(drift, "stalled: reported at the gate").With(setCodeBuckets(true))),
	)
	// Arrivals 1..3 launch the regression pass (the launch and two relaunches).
	wf.MaxVisits(wf.Const(3), regression.To(drift, "relaunch bound spent"))

	// ------------------------------------------------ edges: S5.G
	// Closing the "Gate: fix loop exited" bead, when the epic has one, releases the
	// final-SHA tasks. A moved base is absorbed with git merge (never a rebase) and
	// bounded conflict-agent attempts.
	// Nothing files the gate bead, so the close runs only when the epic has one:
	// a close with an empty id fails, and Skip would drop the edge's other effects.
	// The declared candidates carry the close for render and hash.
	closeGate := bd.Close(wf.KeyOf("gate", "fix-loop-exited", "{slug}"), "{gateBead}", topGateTitle)
	// A failed gate close or phase write: nothing can move (stalled). On the
	// moved path AbsorbChecked reads the edge's outcome: a failed gate close
	// stalls, a failed absorb merge goes to the bounded conflict agent, and a clean
	// absorb goes straight to the sweep.
	gateChk := edgeCheck[GateChecked](d, sweepPrepare, stalled.Cmd)
	absorbChk := wf.NewCompute[AbsorbChecked, absorbOutcome](d, func(c wf.Ctx) (absorbOutcome, error) {
		return absorbOf(wf.EdgeOutcome(c)), nil
	})
	wf.ChecksEdge(absorbChk)
	toSweep := drift.To(gateChk, "base unmoved")
	toConflict := drift.To(absorbChk, "base moved: absorb it")
	reportPhase := setPhase(string(PhaseReport))
	absorb := git.Merge(wf.KeyOf("base-absorb", "{slug}", "{baseTip}"), "{integrationWorktree}", "{base}", true)
	gateClose := func(c wf.Ctx) []wf.Effect {
		beads, err := wf.Observed(c, gateBeads)
		if err != nil || beadIDByTitle(beads, topGateTitle) == "" {
			return nil
		}
		return []wf.Effect{closeGate}
	}
	drift.RouteCases(wf.Cases[FinalSHAGate, topDrift](func(o topDrift) bool { return o.Drifted }, drifts,
		wf.OnRoute(false, func(c wf.Ctx) wf.Edge[FinalSHAGate] {
			return toSweep.With(append(gateClose(c), reportPhase)...)
		}, toSweep.With(closeGate, reportPhase)),
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FinalSHAGate] {
			return toConflict.With(append(gateClose(c), absorb)...)
		}, toConflict.With(closeGate, absorb)),
	))
	absorbed := []wf.Effect{topSetField("baseAbsorbed", "{baseTip}"), setPhase(string(PhaseReport))}
	absorbChk.RouteCases(wf.Cases[AbsorbChecked, absorbOutcome](func(o absorbOutcome) absorbOutcome { return o }, absorbs,
		wf.On(absorbApplied, absorbChk.To(sweepPrepare, EdgeAppliedLabel).With(absorbed...)),
		wf.On(absorbStalled, absorbChk.To(stalled.Cmd, "the gate close failed: nothing can move")),
		wf.On(absorbMerge, absorbChk.To(conflict, "the absorb merge failed: bounded conflict agent")),
	))
	// The agent is dispatched only when the keyed git.Merge failed; the runtime
	// aborted it and left no conflict markers, so the agent redoes the merge.
	conflict.Spec(wf.PromptFile(SkillPrompt("super-auto/conflict-agent-prompt.md"), baseArt, wf.Bound("BASE", "{base}"),
		wf.Bound("WORKTREE", "{workspace}/{integrationWorktree}"), wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath))),
		wf.Retry[ConflictAgent](wf.Const(2), conflict.To(stalled.Cmd, "conflicts unresolved: nothing can move")),
		wf.Checkf("merge-resolved", func(o topConflictOut, _ wf.Ctx) error {
			if !o.Resolved {
				return fmt.Errorf("resolved:false: merge aborted; retry from the clean worktree, preserving the prior submitted/abort evidence in the run journal")
			}
			return nil
		}))
	// False is a refused attempt: the engine journals its output and consumes
	// the same retry budget as malformed output. Only true reaches this table.
	// The false row is a defensive, effect-free fallback, never a success path.
	conflict.RouteCases(wf.Cases[ConflictAgent, topConflictOut, bool](func(o topConflictOut) bool { return o.Resolved }, resolvedE,
		wf.On(true, conflict.To(sweepPrepare, "base absorbed").With(absorbed...)),
		wf.On(false, conflict.To(stalled.Cmd, "conflict agent aborted the merge: nothing can move")),
	))

	// ------------------------------------------------ edges: S6
	// No raw exit code authorizes repair or a green report. Timeout and
	// unavailable receipts still visit the producer boundary and fail closed.
	prepareRun := sweepPrepare.To(sweep, "suite measurement budget available")
	prepareStop := sweepPrepare.To(stalled.Cmd, "pending collection or suite budget exhausted")
	prepareReuse := sweepPrepare.To(sweepMeasure, "freshly revalidate prior final green measurement")
	sweepPrepare.RouteCases(wf.CasesOpen[SweepPrepare, sweepPreparation](func(sweepPreparation) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepPrepare] {
		prep, _ := prepareValue(c)
		if prep.Record.Pending != "" || len(prep.Record.Invocations) > 2 {
			return prepareStop
		}
		if prep.Reuse {
			return prepareReuse
		}
		if prep.Attempt > 3 {
			return prepareStop
		}
		return prepareRun
	}, prepareRun, prepareStop, prepareReuse)).Otherwise(prepareStop))
	// This single-edge Route transports typed command data, never routing
	// policy. Command outputs are not supported by wf.Out; the downstream pure
	// Cases compute checks this receipt against authoritative producer evidence.
	// Declared effect shapes expose the dynamic producers to graph audits;
	// runtime payloads still come from the actual receipt and measured record.
	receiptChecked := edgeCheck[SweepReceiptChecked](d, sweepMeasure, stalled.Cmd)
	suiteReceiptEdge := sweep.To(receiptChecked, "validate measured pair")
	sweep.Route(func(receipt wf.RunResult, c wf.Ctx) wf.Edge[ReportSweep] {
		return suiteReceiptEdge.With(persistSuiteReceipt(receipt))
	}, suiteReceiptEdge.With(persistSuiteReceipt(wf.RunResult{})))

	sweepMeasure.RouteCases(wf.CasesOpen[SweepMeasurement, wf.RunResult](func(r wf.RunResult) bool { return r.Exit == 0 }, wf.On(true, sweepMeasure.To(sweepRead, "measurement proof retained"))).Otherwise(sweepMeasure.To(stalled.Cmd, "measurement cannot be validated")))
	reportChecked := edgeCheck[SweepReportChecked](d, reportInputs, stalled.Cmd)
	fixChecked := edgeCheck[SweepFixChecked](d, sweepFix, stalled.Cmd)
	stalledChecked := edgeCheck[SweepStalledChecked](d, stalled.Cmd, stalled.Cmd)
	sweepGreen := sweepRead.To(reportChecked, "green measured pair revalidated")
	sweepRed := sweepRead.To(fixChecked, "valid failing pair: diagnose without edits")
	sweepInvalid := sweepRead.To(stalledChecked, "invalid, stale or exhausted measurement")
	sweepRead.RouteCases(wf.CasesOpen[SweepMeasurementRead, sweepMeasurementCheck](func(sweepMeasurementCheck) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepMeasurementRead] {
		check, _ := measurementValue(c)
		check.Record.FinalGreen = false
		facts := []wf.Effect{persistSweepRepair(check.Record), sweepFacts(check.Measurement), topSetField("sweepFix", sweepRepairSummary(check.Record, check.Measurement))}
		if !check.Usable || check.Measurement.Command != c.Param(suiteCommand) || check.Record.Pending != "" {
			status := "invalid"
			if check.Measurement.Status == "unavailable" || check.Receipt.Exit == 124 || check.Receipt.Exit == 125 || check.Receipt.Exit == 126 || check.Receipt.Exit == 127 {
				status = "unavailable"
			}
			return sweepInvalid.With(persistSweepRepair(check.Record), sweepFacts(SuiteMeasurement{Status: status}), topSetField("sweepFix", "INVALID or unavailable measurement; repair/report blocked"))
		}
		if len(check.Record.Measurements) > 1 && !wf.ComputedOf(c, sweepPrepare).Reuse {
			previous := check.Record.Measurements[len(check.Record.Measurements)-2]
			if previous.Before == check.Measurement.Before {
				return sweepInvalid.With(persistSweepRepair(check.Record), sweepFacts(SuiteMeasurement{Status: "invalid"}), topSetField("sweepFix", "INVALID unchanged post-repair identity"))
			}
		}
		if check.Measurement.Status == "pass" {
			check.Record.FinalGreen = true
			facts[0] = persistSweepRepair(check.Record)
			return sweepGreen.With(facts...)
		}
		if check.Measurement.Status == "fail" && len(check.Record.Measurements) <= 2 && len(check.Record.Invocations) < 2 && c.Count(collectionGaps) == 0 {
			return sweepRed.With(facts...)
		}
		return sweepInvalid.With(facts...)
	}, sweepGreen.With(persistSweepRepair(sweepRepairRecord{}), sweepFacts(SuiteMeasurement{}), topSetField("sweepFix", "")),
		sweepRed.With(persistSweepRepair(sweepRepairRecord{}), sweepFacts(SuiteMeasurement{}), topSetField("sweepFix", "")),
		sweepInvalid.With(persistSweepRepair(sweepRepairRecord{}), sweepFacts(SuiteMeasurement{}), topSetField("sweepFix", "")))).Otherwise(sweepInvalid))
	sweepFix.Spec(wf.PromptFile(SkillPrompt("super-auto/sweep-fix-prompt.md"), codeLedgerArt, wf.Out(sweepRead), wf.Bound("SUITE_COMMAND", "{suite-command}"), wf.Bound("WORKTREE", "{workspace}/{integrationWorktree}"), wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)), wf.Bound("MEASUREMENT", inWorktree(RunDirPath+"/suite-measurement.json"))), wf.Retry[SweepFix](wf.Const(2), sweepFix.To(stalled.Cmd, "diagnosis unavailable")))
	sweepFix.RouteCases(topNext[SweepFix, topSweepFixOut](sweepFix.To(repairRevalidate, "diagnosis only; revalidate before filing")))
	repairRevalidate.RouteCases(wf.CasesOpen[SweepRepairRevalidate, wf.RunResult](func(r wf.RunResult) bool { return r.Exit == 0 }, wf.On(true, repairRevalidate.To(diagnosis, "diagnosis pair revalidated"))).Otherwise(repairRevalidate.To(stalled.Cmd, "diagnosis changed measured inputs")))
	filedCheck := edgeCheck[SweepRepairFiled](d, repairBeads, stalled.Cmd)
	wf.Consumes(filedCheck, sweepRepairArt)
	fileRepair := diagnosis.To(filedCheck, "cause-grouped sweep repairs filed")
	noRepair := diagnosis.To(stalledChecked, "no eligible repair or regression")
	fileDeclared := fileRepair.With(bd.UpdateStatus(wf.KeyOf("sweep-reopen", "{epicId}", "{invocationId}"), "{epicId}", bd.Open), bd.Create(bd.IssueKey("sp:{epicId}", "sweep-{invocationId}: {finding.title}"), designIssueIn("{epicId}", "sweep-{invocationId}: {finding.title}", "{finding.description}", "sp:{epicId}")))
	diagnosis.RouteCases(wf.CasesOpen[SweepDiagnosis, topSweepFixOut](func(topSweepFixOut) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepDiagnosis] {
		out, _ := diagnosisValue(c)
		check := wf.ComputedOf(c, sweepRead)
		groups := repairGroups(check.Record, out)
		if !check.Usable || c.Count(collectionGaps) > 0 || len(groups) == 0 {
			record := diagnosedRepairRecord(check.Record, out)
			return noRepair.With(persistSweepRepair(record), topSetField("sweepFix", "no eligible repair; diagnosis retained in sweep-repair.json"))
		}
		record := diagnosedRepairRecord(check.Record, out)
		invocation := repairInvocation(record)
		record.Pending = invocation
		effects := []wf.Effect{persistSweepRepair(record), topSetField("sweepFix", invocation+" · reviewed repair pending"), bd.UpdateStatus(wf.KeyOf("sweep-reopen", epicOf(c), invocation), epicOf(c), bd.Open)}
		for _, group := range groups {
			title := "sweep-" + invocation + "/" + group.Key + ": " + group.Title
			body := group.Description + "\nScope fence: approved spec only; preserve Goal.\nTests: " + strings.Join(group.Tests, ", ") + "\nEvidence: " + strings.Join(group.Evidence, ", ") + "\nCovers: " + group.Key
			effects = append(effects, bd.Create(bd.IssueKey("sp:"+epicOf(c), title), designIssueIn(epicOf(c), title, body, "sp:"+epicOf(c))))
		}
		return fileRepair.With(effects...)
	}, fileDeclared, noRepair.With(persistSweepRepair(sweepRepairRecord{}), topSetField("sweepFix", "")))).Otherwise(noRepair))
	repairRecorded := edgeCheck[SweepRepairRecorded](d, repairIntent, stalled.Cmd)
	wf.Consumes(repairRecorded, sweepRepairArt)
	wf.Consumes(repairBeads, epicArt, sweepRepairArt)
	recorded := repairBeads.To(repairRecorded, "actual sweep bead IDs recorded")
	repairBeads.RouteCases(wf.CasesOpen[SweepRepairBeads, sweepRepairRecord](func(sweepRepairRecord) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepRepairBeads] {
		record, _ := repairBeadsValue(c)
		return recorded.With(persistSweepRepair(record), topSetField("sweepFix", fmt.Sprintf("initial failures=%d; beads=%s; %s pending", record.InitialFailures, strings.Join(record.BeadIDs, ","), record.Pending)))
	}, recorded)).Otherwise(recorded))
	repairIntent.RouteCases(wf.CasesOpen[SweepRepairIntent, wf.RunResult](func(r wf.RunResult) bool { return r.Exit == 0 }, wf.On(true, repairIntent.To(repairCode, "collection intent retained"))).Otherwise(repairIntent.To(stalled.Cmd, "unsettled collection blocks invocation")))
	repairCode.Exits(
		wf.OnExit[CodeDrained](repairCode.To(repairCollect.Cmd, "reviewed sweep repair settled").With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](repairCode.To(repairCollect.Cmd, "repair budget stop: collect").With(setCodeBuckets(true))),
		wf.OnExit[CodeOutage](repairCode.To(repairCollect.Cmd, "repair outage: collect").With(setCodeBuckets(true))),
		wf.OnExit[CodeBlocked](repairCode.To(repairCollect.Cmd, "repair blocked: collect").With(setCodeBuckets(true))),
		wf.OnExit[CodeStalled](repairCode.To(repairCollect.Cmd, "repair stalled: collect").With(setCodeBuckets(true))),
	)
	repairCollect.Route(wf.On(CollectPreserved, repairCollect.To(repairSettled, "review collection complete")), wf.On(CollectBadInput, repairCollect.To(stalled.Cmd, "invalid repair collection")), wf.On(CollectGaps, repairCollect.To(stalled.Cmd, "repair collection gaps block further invocation")), wf.On(CollectNodeUnavailable, repairCollect.To(stalled.Cmd, "repair collection unavailable")))
	settledChecked := edgeCheck[SweepSettledChecked](d, sweepPrepare, stalled.Cmd)
	repairResweep := repairSettled.To(settledChecked, "remeasure unified suite after settled repair")
	repairSettled.RouteCases(wf.CasesOpen[SweepRepairSettled, sweepRepairRecord](func(sweepRepairRecord) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepRepairSettled] {
		record, _ := settledValue(c)
		return repairResweep.With(persistSweepRepair(record), topSetField("sweepFix", record.Invocations[len(record.Invocations)-1]+" · collected; remeasurement required"))
	}, repairResweep.With(persistSweepRepair(sweepRepairRecord{}), topSetField("sweepFix", "")))).Otherwise(repairResweep))

	toDraft := reportInputs.To(draft, "report inputs computed")
	reportInputs.RouteCases(topNext[ReportInputs, topReportInputs](toDraft))
	draft.Spec(tieredPromptFile(SkillPrompt("super-auto/report-prompt.md"), codeLedgerArt, reviewArt, wf.Bound("ROAST_REPORT", "{lastRoastReport}"), wf.As("STATUS_BLOCK", finalReportArt)),
		wf.Retry[ReportDraft](wf.Const(2), draft.To(stalled.Cmd, "drafter failed twice: nothing can move")))
	draft.RouteCases(topNext[ReportDraft, topDraftOut](draft.To(reportPair, "report drafted: freshly validate measured pair")))

	// The status line is computed, never composed (invariant 18). The edge into
	// Finish writes no phase: the Finish child's first state is gate I2, which
	// reads phase == report, so `phase: finish` must come after it (invariant 3).
	report.Route(
		wf.On(StatusOK, report.To(finish, "status line spliced; gate I2 holds")),
		wf.On(StatusBadInput, report.To(report.Cmd, "bad invocation: fix the call and re-run")),
	)
	// Arrival 1 computes the status, arrival 2 is the one repaired call; the third
	// stalls.
	wf.MaxVisits(wf.Const(2), report.To(stalled.Cmd, "status call never repaired: nothing can move"))
	stalled.Route(
		wf.On(StatusOK, stalled.To(stopStalled, "stalled status written")),
		wf.On(StatusBadInput, stalled.To(stopStalled, "stalled status call failed: stop stalled")),
	)

	// ------------------------------------------------ edges: S7, S8
	finish.Exits(
		wf.OnExit[FinishMerged](finish.To(done, "merged").With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishPR](finish.To(done, "pull request opened").With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishKept](finish.To(done, "kept").With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishDiscarded](finish.To(done, "discarded").With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishStalled](finish.To(stopStalled, "suite failed at finish: --stalled finish")),
	)

	// ------------------------------------------------ autonomy policy
	// One answer per policy-answerable gate declared here. The finish menu (the
	// merge into base) is reserved inside Finish() and has no rule (invariant 4).
	auto := wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true)
	d.SetPolicy(wf.Policy(
		wf.PolicyAnswer(stale, staleFollow, auto).Park("plugin cache newer than the loaded skill; following the cached skill source"),
		wf.PolicyAnswer(redesignGate, redesignTake, auto).Park("step-back recommended a redesign cycle; taken without asking"),
	))

	return d
}
