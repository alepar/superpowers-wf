package superauto

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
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
//	P3   ResumeDiscovery     git worktrees; one run -> its successor entry (design, code or report; successorEntry), none -> Flags, unreadable -> StopAsk
//	P4   Flags               run options resolved once, no question
//	P5   Workspace           git.WorktreeAdd keyed effect, git.MergeBase observation
//	P6   WriteRunMD          the one state that creates run.md, in the 6.8 line format (runmd.go)
//	     CreateRunMD         run-marker register script, git.Commit keyed effect
//	S1/S2/S2a Design         Sub over super-design (owns the design roast and its skip)
//	S3   Code                Sub over super-code; ReportCollect and CodeLanded follow it; a retained collection gap (collectionGaps) blocks re-entry
//	S4   RoastCode           Sub over super-roast, ModePR; round counter on the edge in
//	S5.0 ConvergedTest       reads the roast report's typed result; converged, [fix-regression], or not
//	S5.1 StepBack            StepKeys, StepLedger, StepBackAgent, then step-back-check (StepBack)
//	S5.2 CapThrashTest       MaxVisits(2+redesignCycles.code); round cap at roastCodeRound >= 3+redesignCycles.code; thrash; collection gap; local vs redesign; every path to a re-entry crosses it
//	S5.3 ScopeFilter         ScopeAgent returns the filter, ScopeFilter computes the dispositions in Go, PunchProject projects
//	S5.4 FileFixBeads        bd.UpdateStatus + bd.Create (I3 triple); FixWire then adds bd.DepAdd (blocked-by reasons) by bead id
//	S5.5 ReenterCode         Sub over super-code again, fresh InvocationID; every exit collects "as S3" (ReportCollect)
//	S5.D AmendDesign        Sub over the redesign cycle, LoopCode; budget two; past the specs commit nothing aborts (RedesignUnfiled exits forward)
//	S5.R RegressionPass      one re-entry for [fix-regression] findings, no re-roast; blocked by a retained collection gap
//	S5.G FinalSHAGate        base drift: git.Merge keyed, bounded ConflictAgent
//	S6   Report              ReportSweep, SweepFix, ReportHead and ReportRender (report.md), then report-status (Report); ReportStalled
//	S6a  ReportStatusSnapshot, ReportInputs        the latest code-roast report the report points at, or none when no roast ran (skip flag or never reached)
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
	"S5.D": "AmendDesign",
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
	"BaseConflictHandback",
}

// Counter names declared on this Def. redesignCycles.design lives on the
// super-design Def; roastDesignRound is declared on both (see AmendDesign).
const (
	roastCodeRoundName        = "roastCodeRound"
	redesignCyclesCodeName    = "redesignCycles.code"
	topWorktreePath           = ".worktrees/super-auto/{slug}"
	topKeysPath               = "keys-{round}.txt"
	topSkillBranchPrefix      = "super-auto/"
	topRoastCodeExitConverged = "converged"
	// topRoastCodeExitReentryBlocked: a re-entry after a roast round did not
	// drain; the loop ended there (spw-033).
	topRoastCodeExitReentryBlocked = "reentry-blocked"
	// topFixDepReason is the `blocked-by <id>: consumes ...` line every fix-bead
	// dependency edge records (invariant 5).
	topFixDepReason = "blocked-by %s: consumes %s"
	// topGateTitle is the title of the bead whose closing releases the final-SHA
	// tasks; topSweepPrefix starts the title of the integration sweep bead.
	topGateTitle = "Gate: fix loop exited"
	// topFixTitleFormat titles a code-roast fix bead: the round and the
	// finding's title (its key).
	topFixTitleFormat = "fix-code-%d: %s"
	topSweepPrefix    = "Integration sweep:"
)

// punchKeyRE is a punch-list key, `[SEV] <location>` on one line.
var punchKeyRE = regexp.MustCompile(`^\[[^\]]+\] \S[^\x00-\x1f\x7f\x{2028}\x{2029}]*$`)

// parsePunchList reads the deferred keys out of the punch-list file: the JSON
// array `scope-dispositions --project RUN_MD --roast-keys` prints. Every key
// is checked against the key grammar, and a file holding one that is not a
// key is refused whole, never split or skipped (sw-xjwn slice 5c). A file a
// run wrote before (one key per line, legacyPunchListPath) is read once by
// its old rule: the lines that are keys.
func parsePunchList(out string) ([]string, error) {
	trimmed := strings.TrimSpace(out)
	var keys []string
	// A key line starts "[" and a severity word: any other "[" start is the
	// JSON array, which must decode.
	if len(trimmed) > 1 && trimmed[0] == '[' && !unicode.IsLetter(rune(trimmed[1])) {
		if err := json.Unmarshal([]byte(trimmed), &keys); err != nil {
			return nil, fmt.Errorf("punch list: %w", err)
		}
		for i, k := range keys {
			if !punchKeyRE.MatchString(k) {
				return nil, fmt.Errorf("punch list: entry %d %q is not a [SEV] <location> key", i, k)
			}
		}
		return keys, nil
	}
	keys = nil
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); punchKeyRE.MatchString(line) {
			keys = append(keys, line)
		}
	}
	return keys, nil
}

// legacyPunchListPath is the punch-list file a run wrote before it was JSON.
func legacyPunchListPath(p string) string { return strings.TrimSuffix(p, ".json") + ".txt" }

// punchReadScript prints the punch-list file $1, or the legacy one $2 when a
// run wrote only that (a held run's journaled write); neither: nothing.
const punchReadScript = `if [ -f "$1" ]; then cat "$1"; elif [ -f "$2" ]; then cat "$2"; fi`

// punchFileRead is the read of the punch-list file at path.
func punchFileRead(path string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", punchReadScript, "punch-read", path, legacyPunchListPath(path)))
}

// landingEvidence is what codeFixSettlement may count as a landed fix: the
// code ledger (its entries and attempts), the epic's beads, and the tasks the
// progress ledger records as merged ("Merge: <id> — complete [code-merge]":
// merged, already merged or superseded onto the integration branch, or closed
// elsewhere with the head integrated; one file across every launch of the run).
// A read that failed is no evidence.
type landingEvidence struct {
	Ledger   Ledger
	Beads    []bd.Issue
	BeadsOK  bool
	Merged   map[string]bool
	LedgerOK bool
}

// codeFixSettlement is what the code fix passes settled, recomputed every
// round from durable evidence (spw-dcs). A fix is applied only with positive
// evidence that it landed: every bead of its latest fix is closed and
// recorded merged. Anything less (a parked, open or cancelled bead, no bead
// found, an unreadable tracker) leaves its keys Unlanded: the finding stays
// open, whatever a later round's panel finds.
//
//   - Each code entry of the ledger with a fix filed after its latest
//     confirmation is judged by that latest fix's beads (latestFix): this
//     covers the round's punch items, route-back items and adopted open beads
//     alike, and corrects an earlier round's record (an adopted run's Applied
//     is taken back when its fix did not land, a bead or not in view).
//   - A round item no entry judged (an older run without the ledger) is judged
//     by the bead titled as round fixRound filed it.
//
// The punch list's keys are deferred (the punch list is the deferral record).
func codeFixSettlement(fb topFixBeads, latest CodeOutcome, ev landingEvidence, fixRound int) FindingDisposition {
	d := FindingDisposition{Deferred: fb.DeferredKeys}
	if latest != CodeDrainedOutcome {
		return d
	}
	landed := func(bs []bd.Issue) bool { return ev.BeadsOK && fixBeadsLanded(bs, ev.Merged) }
	settle := func(ok bool, keys ...string) {
		for _, k := range keys {
			if ok && !slices.Contains(d.Applied, k) {
				d.Applied = append(d.Applied, k)
			} else if !ok && !slices.Contains(d.Unlanded, k) {
				d.Unlanded = append(d.Unlanded, k)
			}
		}
	}
	judged := map[string]bool{}
	if ev.LedgerOK && ev.BeadsOK {
		byID := entryBeads(ev.Beads)
		for _, e := range ev.Ledger.Entries {
			if e.Owner != OwnerCode {
				continue
			}
			if bs, filed := latestFix(e, byID[e.Ref()]); filed {
				judged[e.ID] = true
				settle(landed(bs) && (!needsFixVerification(e) || verifiedFixTip(e) != ""), e.Keys...)
			}
		}
	}
	for _, it := range fb.Items {
		if it.Entry != "" && judged[it.Entry] {
			continue
		}
		var bs []bd.Issue
		for _, b := range ev.Beads {
			if it.Entry == "" && b.Title == fmt.Sprintf(topFixTitleFormat, fixRound, it.Title) ||
				it.Entry != "" && filedUnder(b, it.entryRef(), it.Seq) {
				bs = append(bs, b)
			}
		}
		settle(landed(bs), it.Key)
	}
	// A key judged both ways (two entries holding it) is not proven landed.
	d.Applied = slices.DeleteFunc(d.Applied, func(k string) bool { return slices.Contains(d.Unlanded, k) })
	return d
}

// fixBeadsLanded is the landing evidence for one fix: it has beads, and every
// one is closed, recorded merged in the progress ledger, and not marked
// closed unlanded (fix-replan's unlandedBead).
func fixBeadsLanded(bs []bd.Issue, merged map[string]bool) bool {
	if len(bs) == 0 {
		return false
	}
	for _, b := range bs {
		if b.Status != bd.Closed || !merged[b.ID] || unlandedBead(b) {
			return false
		}
	}
	return true
}

// latestFixLanded is codeFixSettlement's landing rule for one entry: its
// latest fix (latestFix) was filed and all of its beads landed. The bead is
// the latest fix's last.
func latestFixLanded(e LedgerEntry, beads []bd.Issue, merged map[string]bool) (string, bool) {
	if judgment, upheld := upheldDispute(e); upheld {
		latest := max(lastAttemptSeq(e, "code-roast"), keptSeq(e))
		if unlanded, _ := unlandedDispute(e); unlanded.Seq > latest || latest <= judgment.Seq {
			return "", false
		}
	}
	bs, filed := latestFix(e, entryBeads(beads)[e.Ref()])
	if !filed || !fixBeadsLanded(bs, merged) {
		return "", false
	}
	return bs[len(bs)-1].ID, true
}

// latestFix is the beads of the entry's latest fix: its last attempt, kept or
// hand-off event after its latest confirmation, in ledger history order, and
// the qualifying beads filed under it (an attempt or kept event's Seq, or the
// hand-off's recorded bead). filed is false when the entry has no such event;
// a filed fix with no bead in view is not landed. Every bead must land.
func latestFix(e LedgerEntry, bs []entryBead) (beads []bd.Issue, filed bool) {
	last := 0
	for _, ev := range e.History {
		if confirmation(ev.Event) {
			last = ev.Seq
		}
	}
	var fix *LedgerEvent
	for i, ev := range e.History {
		if ev.Seq > last && (ev.Event == EventAttempt || ev.Event == EventKept || ev.Event == EventHandedOff) {
			fix = &e.History[i]
		}
	}
	if fix == nil {
		return nil, false
	}
	for _, b := range bs {
		if !qualifies(e, b) {
			continue
		}
		if fix.Event == EventHandedOff && b.Seq == 0 || fix.Event != EventHandedOff && b.Seq == fix.Seq {
			beads = append(beads, b.Issue)
		}
	}
	return beads, true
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
		Worktree string    `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
		EpicID   string    `json:"epicId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		// RoundBase is the highest code-roast round the carried records
		// already hold (a predecessor's reports): this run numbers its rounds
		// after it, so no round file, scope record or fix-bead title of the
		// chain is reused. 0 for a run with no predecessor.
		RoundBase int `json:"roundBase"`
		// CarriedReport is the carried round RoundBase's report: the prior
		// report of this run's first round.
		CarriedReport string `json:"carriedReport,omitempty"`
		// DesignRoundBase and CarriedDesignReport are the same for the design
		// roast ({slug}-roast-design-<N>.md, spw-666): a successor that
		// re-enters design numbers its design rounds after the carried ones.
		DesignRoundBase     int    `json:"designRoundBase"`
		CarriedDesignReport string `json:"carriedDesignReport,omitempty"`
	}

	// topScopeFilter aliases ScopeFilter, which Definition's state marker of
	// the same name shadows inside the function body.
	topScopeFilter = ScopeFilter
	// topKeysFile is the finding-keys file the round's confirmed findings
	// are written to.
	topKeysFile struct {
		Path string `json:"path"`
	}
	// topKeysOut is StepKeys' output: the keys file text, read from the roast
	// report's typed result. Readable is false when that result is missing or
	// fails its check.
	topKeysOut struct {
		Text     string `json:"text"`
		Readable bool   `json:"readable"`
		// Items is the round's list as recorded when the keys file was
		// written: each confirmed finding's round item ID and key. The
		// step-back and the scope filter name findings by these IDs, and a
		// reference resolves by membership here (sw-nnj7).
		Items []roundListItem `json:"items,omitempty"`
	}
	// topScopeOut is ScopeFilter's output: the round's dispositions and the
	// two files rendered from them.
	topScopeOut struct {
		Out    ScopeOut `json:"out"`
		Lines  string   `json:"lines"`  // the scopeFilter-round-N: lines (ScopeOutPath)
		Record string   `json:"record"` // the round's JSON record (ScopeFilterPath)
		// Ledger is the ledger after the rows' settlement (writer 5: narrowing
		// rows escalated, ambiguous keys recorded); nil when nothing changed.
		Ledger *Ledger `json:"ledger,omitempty"`
	}
	// topStepOut is the step-back agent's decision.
	topStepOut struct {
		Decision string `json:"decision"` // "local" or "redesign"
		Thrash   bool   `json:"thrash"`   // last-good breach or recurrence with no progress
		Trigger  bool   `json:"trigger"`  // a forced-redesign trigger
	}
	topConflictOut struct {
		Resolved *bool  `json:"resolved"`
		Reason   string `json:"reason,omitempty" maxlen:"2000"`
	}
	sweepFixSubmission struct {
		Fixed        bool                   `json:"fixed,omitempty"`
		Groups       []sweepCauseSubmission `json:"groups"`
		Tests        []sweepTest            `json:"tests"`
		InvocationID string                 `json:"invocationId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"2000"`
	}
	topSweepFixOut struct {
		Fixed        bool         `json:"fixed,omitempty"` // legacy wire field; never authorizes edits or routing
		Groups       []sweepCause `json:"groups"`
		Tests        []sweepTest  `json:"tests"`
		InvocationID string       `json:"invocationId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	}
	// topReportHead is ReportHead's output: the run branch HEAD the report
	// describes. Tip binds {tip} for ChangeFacts, report-status --tip and
	// FinishInput.Tip.
	// topReportHead is ReportHead's output: the review pair, resolved once
	// (sw-tagk). Tip is the run branch's HEAD and ReportBase the merge base
	// of the base branch and that HEAD, both as git printed them; every diff
	// and commit list of the report reads this pair, never a branch name, so
	// a base that moves later changes nothing the report says. The diff read
	// (git.DiffNames) refuses either one that is not a full commit name.
	topReportHead struct {
		Tip        string `json:"tip" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
		ReportBase string `json:"reportBase" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	}
	// topReportOut is ReportRender's output: report.md and the handback, both
	// rendered from typed results.
	topReportOut struct {
		Report   string `json:"report-text"`
		Handback string `json:"handback"`
		// Status is the report-status line the report shows: a finish
		// terminal ends partial when it reads not ready (RunOutcomeOf).
		Status string `json:"status,omitempty"`
	}
	// topPunchItem is one in-scope finding of the projected punch list.
	topPunchItem struct {
		Key         string `json:"key"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Location    string `json:"location"`
		// Paths are the entry's files (sw-tagk); the scope work reads them,
		// never the location.
		Paths []form.Of[form.RepoPath] `json:"paths,omitempty"`
		// Entry is the ledger entry the item fixes (the caller resolves it; FixLoop
		// never hashes an item), Seq the ledger event its bead is filed under (an
		// attempt): the bead's description carries `entry: <id> seq: <seq>`.
		Entry string `json:"entry,omitempty"`
		// Ref is the entry's name on its bead (LedgerEntry.Ref), when it
		// differs from Entry; an item recorded before sw-nnj7 has none, and its
		// Entry is that name.
		Ref string `json:"ref,omitempty"`
		// Item is the finding's round item ID when the item came from the
		// round's list (a scope row): the ID the scope grader is shown for an
		// item with no ledger entry (sw-nnj7).
		Item        string                  `json:"item,omitempty"`
		Seq         int                     `json:"seq,omitempty"`
		ScopeWork   *ScopeGradeWork         `json:"scopeWork,omitempty"`
		ScopeRepair *scopeRepairReplacement `json:"scopeRepair,omitempty"`
	}
	// topFixBeads is FileFixBeads' output: the findings to file and the sweep
	// bead they block.
	topFixBeads struct {
		Items   []topPunchItem `json:"items"`
		SweepID string         `json:"sweepId"`
		// Deferred is the number of deferred keys the punch-list file holds;
		// DeferredKeys are those keys (the deferral record).
		Deferred     int      `json:"deferred"`
		DeferredKeys []string `json:"deferredKeys,omitempty"`
		// The ledger hooks (FixLoopInputs.LedgerSite): At is the ledger Seq the
		// state observed (the later of PunchItems and LedgerItems is the round's
		// list), Ledger the ledger the filing edge writes (the own round's
		// attempts), OpenWork the route-back entries whose bead is still open
		// (not refiled, but work).
		At       int     `json:"at,omitempty"`
		Ledger   *Ledger `json:"ledger,omitempty"`
		OpenWork int     `json:"openWork,omitempty"`
		// RouteSeq is the latest attempt Seq of a route-back's entries, open
		// beads included: the re-entry's invocation id.
		RouteSeq int `json:"routeSeq,omitempty"`
	}
	// topReportInputs is ReportInputs' output: the code-roast report the
	// report points at (the newest round that wrote one), or a "none: ..."
	// literal when no round wrote one.
	topReportInputs struct {
		LastRoastReport string `json:"lastRoastReport"`
		// LastRoundUnwritten says a code roast ran but its last round wrote no
		// report (it degraded before the write).
		LastRoundUnwritten bool `json:"lastRoundUnwritten"`
		// RoastResultPath is the typed result beside LastRoastReport
		// (roastReportJSONPathOf), empty when no roast ran; ReportRender
		// reads it to fill ReportInput.Roasts.
		RoastResultPath string `json:"roastResultPath" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
		// ContextGaps lists the review-class units whose wf status --json
		// context mode is not fresh, or says why that could not be checked.
		ContextGaps string `json:"contextGaps"`
		// ContextSnapshot says {records}/status.json was read, so it holds
		// the review-contexts gate row.
		ContextSnapshot bool `json:"contextSnapshot"`
		// Friction is the snapshot's degraded records, one report line each
		// (frictionLines); empty when there are none or no snapshot was read.
		Friction []string `json:"friction,omitempty"`
		// Readiness is the final review after Readiness: the run's ready,
		// readyReasons and acceptance, computed from facts and never read
		// from the agent.
		Readiness FinalReview `json:"readiness"`
	}
	// topDrift is FinalSHAGate's output: whether the base moved, its tip and
	// the gate bead the exit closes.
	topDrift struct {
		Drifted  bool   `json:"drifted"`
		BaseTip  string `json:"baseTip" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
		GateBead string `json:"gateBead"`
	}
)

// AbsorbChecked reads the outcome of the Optional base-moved edge: its gate
// close and its absorb merge fail different ways, so it routes on
// wf.EdgeOutcome itself.
type AbsorbChecked struct{}

// absorbAppliedLabel labels AbsorbChecked's edge when the close and the merge applied.
const absorbAppliedLabel = "edge effects applied"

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
	// The successor entries (successorEntry): design from the start, code over
	// the epic, or the report and finish once Code drained.
	resumeDesign      topResume = "resume:design"
	resumeRoastDesign topResume = "resume:roast-design"
	resumeCode        topResume = "resume:code"

	verdictConverged  topVerdict = "converged"
	verdictRegression topVerdict = "converged-with-regression"
	verdictOpen       topVerdict = "not-converged"
	verdictBad        topVerdict = "bad-report"
	// verdictUnavailable: the round degraded because its review inputs could
	// not be verified; the cause is recorded, never a bare degraded.
	verdictUnavailable topVerdict = "review-inputs-unavailable"

	capThrash      topCap = "thrash"
	capProductDone topCap = "product-done"
	capLocal       topCap = "local"
	capRedesign    topCap = "redesign"
	// capGapBlocked: a retained collection gap blocks re-entry (lane A S3).
	capGapBlocked topCap = "collection-gap"
	// capSpent: the depth schedule's fix rounds are spent; the loop exits and
	// its open findings are parked (fix-loop-depth §5).
	capSpent topCap = "spent"
	// capShouldFixDone: no Blocking after the Should-fix round (vision's rule:
	// after the first code-roast round that raises no Blocking, Should-fix
	// findings get one more fix round, then the loop proceeds); the loop
	// exits as with a spent schedule.
	capShouldFixDone topCap = "should-fix-round-used"
	// capLocalRouteBack: a local answer to a route-back's forced step-back
	// files the route-back items (review round 1 of fix-loop-depth 5a).
	capLocalRouteBack topCap = "local-route-back"
	// capLocalForced: a forced step-back answered local was the cycle's
	// step-back (7da97693 review): its edge raises codeStepBackCycle.
	capLocalForced topCap = "local-forced"

	redesignTake  topRedesign = "redesign"
	redesignLocal topRedesign = "local"
)

// topNext routes a state with one successor through a declared case table, so
// the edge and its effects are data the walk can read.
func topNext[S, X any](e wf.Edge[S]) wf.CaseTable[S, X] {
	return wf.CasesOpen[S, X](func(X) bool { return true }).Otherwise(e)
}

// reportGates are the Gates rows ReportRender shows, each with the records
// file its writer wrote: the suite row (when the suite was measured) is held
// by the suite receipt, the review-contexts row by the status snapshot when
// it was read.
func reportGates(records, suiteStatus string, inputs topReportInputs) []ReportGate {
	var gates []ReportGate
	if suiteStatus != "" {
		gates = append(gates, ReportGate{Name: "suite", Result: suiteStatus, File: resolveRecords(records, SuiteReceiptPath)})
	}
	contexts := ReportGate{Name: "review contexts", Result: inputs.ContextGaps}
	if inputs.ContextSnapshot {
		contexts.File = records + "/" + statusFileName
	}
	return append(gates, contexts)
}

// withFinalReviewGate adds the final review row: the verdict of the Code run
// that ran last (rs latest first; the first with a verdict), with its failing
// checks named. A drained Code whose review is not ready is never silent in
// report.md (bl-sonnet: "not ready (Blocking finding unresolved ...)" and a
// failing go test drained as success).
func withFinalReviewGate(gates []ReportGate, rs ...CodeResult) []ReportGate {
	for _, r := range rs {
		if r.ReviewVerdict == "" {
			continue
		}
		res := r.ReviewVerdict
		if r.ReviewResult != nil {
			var failing []string
			for _, ch := range r.ReviewResult.Checks {
				if ch.Result == "fail" {
					failing = append(failing, ch.Name)
				}
			}
			if len(failing) > 0 {
				res += "; failing checks: " + strings.Join(failing, "; ")
			}
		}
		return append(gates, ReportGate{Name: "final review", Result: res})
	}
	return gates
}

// withBuildGate adds the build row: the integration branch is built after every
// merge only when build-command is set.
func withBuildGate(gates []ReportGate, buildCommand string) []ReportGate {
	if buildCommand == "" {
		return append(gates, ReportGate{Name: "build", Result: "not checked: no build-command"})
	}
	return append(gates, ReportGate{Name: "build", Result: "checked after every merge"})
}

// topLedgerPath is the code loop's findings ledger, {loop} fixed to code.
var topLedgerPath = strings.ReplaceAll(FindingsLedgerPath, "{loop}", "code")

// topLedgerScript rebuilds the code loop's findings ledger. findings-ledger
// takes one --report flag per round and needs a readable overrides file, which
// argv alone cannot say, so it runs through bash -c like the design loop's.
var topLedgerScript = withArgv(FindingsLedgerScript,
	"bash", "-c", ledgerCallScript("code"), "ledger",
	"{assets}/super-design/scripts/findings-ledger", inRecords(topLedgerPath), inRecords("findings-overrides.md"), inRecords(""), inRecords(topUnlandedPath), inRecords(ParkedPath), inRecords(FindingsPath))

// topUnlandedPath holds the keys whose fix bead was filed but never closed
// (FindingDisposition.Unlanded), written with the keys file each round: the
// ledger keeps them open (fix not landed) rather than resolved (spw-dcs).
//
// It is a JSON array of keys (sw-xjwn slice 5c); findings-ledger --unlanded
// checks each against the key grammar and refuses the file on a bad one. A
// run that wrote the one-key-per-line file before reads it once
// (ledgerCallScript passes it when the JSON one is absent).
const topUnlandedPath = "fix-unlanded-keys.json"

// topPunchScript writes the punch-list file: the stdout of the projection with
// --roast-keys, a JSON array of keys, named `…-roast-pr-N-punch-list.json`. The last command's
// exit is the script's, so the projection's Exit table still holds.
var topPunchScript = withArgv(ScopeDispositionsProject,
	"bash", "-c", `bash "$1" --project "$2" --roast-keys > "$3"`, "punch",
	"{assets}/super-auto/scripts/scope-dispositions", inRecords(RunMDPath), inRecords(PunchListPath))

// inlinePromptStates are the agent states, keyed by qualified state, that carry
// an inline PromptText because the 6.8 skills have no prompt file for them; the
// value says why. Every other agent state names a skills prompt file.
var inlinePromptStates = map[string]string{}

// stepOutOf ages out the seat's output before applying this round's ledger
// triggers, which stand even if the seat fails to return a record.
func stepOutOf(r StepBackResult, t ledgerTriggers, written, valid int) topStepOut {
	out := freshStepOut(topStepOut{Decision: string(r.Decision), Trigger: len(r.Triggers) > 0}, written, valid)
	out.Thrash = t.thrash()
	out.Trigger = out.Trigger || t.NoProgress || t.Recurrence
	return out
}

// capOf is CapThrashTest's branch once a fix round is left in the depth
// schedule (a spent schedule is capSpent, tested first): thrash first, then a
// retained collection gap (re-entry blocked, lane A S3), then a redesign
// while the schedule allows this round's cycle a step-back
// (FixDepth.StepBackAllowed: one per cycle, none in the finishing rounds),
// else local. The route follows the step-back decision, not the mechanical
// trigger: a trigger reaches the step-back agent, which decides.
func capOf(out topStepOut, collectionGaps int, stepBackAllowed bool) topCap {
	switch {
	case out.Thrash:
		return capThrash
	case reentryBlocked(collectionGaps):
		return capGapBlocked
	case out.Decision == "redesign" && stepBackAllowed:
		return capRedesign
	}
	return capLocal
}

// codeScheduleOf is the code loop's fix rounds done and the cycle of its
// latest step-back, from its counters: roastRounds roast rounds ran, the
// latest step-back journaled at stepBackCycle (0 for none), and redesigns
// redesign cycles taken. Redesigns taken before stepBackCycle was journaled
// (an adopted run's) are read as cycle 1's step-back, whatever their number:
// the counters cannot say which cycle they fell in (the old cap allowed two
// in rounds 1 and 2), and the reading must not move as rounds pass (review
// rounds 1 and 2). Reading them early can only give a later cycle a
// step-back it may already have used, which adds no rounds and is still one
// per cycle; reading them late suppresses a forced step-back.
func codeScheduleOf(roastRounds, stepBackCycle, redesigns int) (done, lastCycle int) {
	done = max(0, roastRounds-1)
	lastCycle = stepBackCycle
	if lastCycle == 0 && redesigns > 0 {
		lastCycle = 1
	}
	return done, lastCycle
}

// reentryBlocked reports whether a retained collection gap blocks a further
// super-code launch (re-entry or the regression pass).
func reentryBlocked(collectionGaps int) bool { return collectionGaps > 0 }

// codeExitBudget is the site-3 route-back budget: every route-back is a fix
// round of the depth schedule, so the budget is the deepest schedule's
// (maxFixRounds) while the schedule has a fix round left, and 0
// (escalate-only) when the loop may not run another round: a retained
// collection gap (S3), a thrash ("no further round"), or the schedule spent
// (its open findings are then parked by the exit's Spent, never offered for a
// decision).
func codeExitBudget(collectionGaps int, thrash, spent bool) int {
	if reentryBlocked(collectionGaps) || thrash || spent {
		return 0
	}
	return maxFixRounds
}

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
	return setRunField(wf.KeyWith("run-field", wf.Template("{slug}"), field, value), field, value)
}

// phaseNeedsEpic reports whether a resume at p reads the root epic: every
// phase after the design does (super-design files the epic and re-enters on
// its own at design and roast-design).
func phaseNeedsEpic(p Phase) bool { return p != PhaseDesign && p != PhaseRoastDesign }

// regressionItem is one confirmed finding the report tags [fix-regression]:
// the key is its first item line, the text the line with its continuations.
type regressionItem struct {
	Key         string                  `json:"key"`
	Text        string                  `json:"text"`
	Work        *ScopeGradeWork         `json:"scopeWork,omitempty"`
	ScopeRepair *scopeRepairReplacement `json:"scopeRepair,omitempty"`
}

// regressionTag marks a confirmed finding as a regression of the run.
const regressionTag = "[fix-regression]"

// regressionBead is the fix-regression bead of one tagged finding, built from
// concrete values (the declared candidate carries the template).
func regressionBead(epic string, round int, it regressionItem) wf.Effect {
	title := fmt.Sprintf("fix-regression-%d: %s", round, it.Key)
	return bd.Create(bd.IssueKey("sp:"+epic, title), designIssueIn(epic, title, it.Text, "sp:"+epic))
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
	redesign := buildRedesign(Roast(), true)
	return buildDefinition(buildDesign(Roast(), true), buildCodeWithRedesign(true, redesign, true), Roast(), redesign, Finish(), true, true).
		Migrations(superautoMigrations...)
}

// superautoMigrations carry runs started on an older released definition onto
// this one when no state moved. Each entry says why the shapes that differ are
// compatible; the engine applies a declared migration without its own shape
// comparison, so the reasoning here is the whole check.
var superautoMigrations = []wf.Migration{
	// Fork a3f49e36 (engine v0.4.4) to 134cb027 (sw-hlkn). The changes are
	// additive struct fields only: scope grading's child output gained
	// Ungraded (sw-ubmj), and the roast scouts' input gained Other and their
	// output Family and Unavailable (sw-pp7j). A record written before them
	// decodes to the zero values (nothing ungraded, no other family, Family
	// "", available), which is the scouts=same behaviour those runs had.
	// Retargeted for sw-9mpv, which adds AmendScopeWireRedirect and moves the
	// amendment wiring grade's redirect exit onto it: no existing state's
	// input or output changed, and a run held before that exit never took it.
	// Retargeted again for sw-cl86, and declared from a41c045d (fork 86d8932e
	// and 930840ff), which r3-sol-reliability-retry1 rewind8 runs on. The
	// changes add states and edges and additive fields only: scope-grade's
	// input gains Advisory, its candidate the checkpoint its budget is read
	// for, its receipt Open; the redesign result gains Uncommitted; a graph
	// writer's redirect SettledAt; a filed scope replacement its checkpoint
	// and receipt. A record written before them decodes to the zero values:
	// not advisory, nothing open, committed, settled at zero. A run held
	// inside the scope-grade child between prepare and history reads its
	// budget for the empty checkpoint, which counts no redirects: it gains
	// budget, never loses it. ScopeRegressionSettled, a pass-through compute,
	// is removed; no run is held at it.
	// Retargeted for sw-cl86 (B), and declared from 96c6517f (fork 41ef3e64):
	// the scope grader's result gains OutOfScope and a grader unit's output
	// Open, both additive (a record written before them decodes to a stop
	// that is not out of scope, which is a form fault the unit re-asks, and
	// to nothing open), and the grader prompt changes.
	// Retargeted for sw-7f5b, and declared from d1c9f0c5 (fork 3b07c826),
	// which r3-sol rewind10 runs on: the design correction gains
	// ScopeCorrectionGate after its read-back, which no longer refuses on
	// graph-gate lines, and the corrector one input; no existing state's
	// input or output changed.
	{FromHash: "sha256:9b6a6ce4b300c27c", ToHash: "sha256:808cb8203e01b11f"},
	{FromHash: "sha256:a41c045d022de4bb", ToHash: "sha256:808cb8203e01b11f"},
	{FromHash: "sha256:96c6517f31d10623", ToHash: "sha256:808cb8203e01b11f"},
	{FromHash: "sha256:d1c9f0c5ef8b8e0b", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-cl86 (C), and declared from 5da45a96 (fork 04014607):
	// writer holds gain ScopeGraphHeld and ScopeFixHold, the redesign result
	// Filed and Reopened, a unit result nothing new; additive fields and new
	// states only, and a cached stop receipt is no longer replayed.
	{FromHash: "sha256:5da45a96f75e0a63", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-65vl, and declared from 4148ad2e (sw-cl86 C): the
	// scoped writers' agents gain submission checks; no state's input or
	// output changed.
	{FromHash: "sha256:4148ad2e17dcf821", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for the route-back revision (sw-cl86), and declared from
	// e14734c4 (fork 89564ba7): the amendment filing gains Revisions, an
	// additive field, and a revision-note effect.
	{FromHash: "sha256:e14734c4c2143c6e", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-65vl's remainder (engine v0.4.7), and declared from
	// ef62d83b (fork 8069aa5a): out-of-scope verdicts gain send-back states
	// (ScopeGraphVerdict, DesignFixScopeVerdict, AmendScopeVerdict) and edges;
	// no existing state's input or output changed.
	{FromHash: "sha256:ef62d83b295e75ae", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-a564, and declared from 1c877667 (fork 282d8d17): the
	// options gain RunBrief (additive, off by default), CreateRunMD a second
	// edge into Design that writes the brief, and the implementer, reviewer,
	// fixer and roast prompts a RUN_BRIEF input; no state's output changed.
	{FromHash: "sha256:1c877667d5c70898", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-lwhe, and declared from dde61e50 (fork d1cb901c to
	// f57cf7c9): the amendment filing's redirect correction gains Return,
	// ReturnOf, Unapplied and Why, and the scope grade input Returned, all
	// additive (a record written before them decodes to nothing returned or
	// unapplied, which is the behaviour those runs had); AmendScopeFileRedirect
	// gains a return edge to AmendScopeFiling and a proceed edge to BeadsFiled
	// that records the grader's asks as open, its stop edge no longer counts
	// as a scope hold, and the grader prompt gains the return paragraph.
	{FromHash: "sha256:dde61e50712c5813", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-esqo, and declared from d6568522 (fork 6c25ec86 to
	// eb03b186): ReviewExcludes gains vendor/** and third_party/**, the scope
	// patch read leaves the excluded trees out by pathspec and frames the
	// summarized roots' numstat after the patch, and the scope-grader and
	// final-review prompts name them. No state's input or output type changed;
	// a scope-grade input built before this from a patch that held a vendored
	// tree keeps its per-file hunks. The patch read's argv and framing change
	// together, so a run resumed at a state that reads it reads it anew.
	{FromHash: "sha256:d6568522a4c628a1", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for the text-formats scout lane, and declared from f5045485
	// (fork 0fbf3818): the roast gains a seventh PR core lane (text-formats)
	// and its scout prompt, the completeness lens and the judge seats gain a
	// paragraph each. Only prompt assets and the lane table change; no state's
	// input or output type changed. A round already assembled keeps its six
	// core lanes; the next assembled round runs seven.
	{FromHash: "sha256:f504548596cc769e", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-nnj7 (finding identity), and declared from 3f4545c8
	// (fork e6d9786a) and 68b83877 (fork eea1b54e, which r21-terra rewind5
	// runs on and which adopted by shape until now). The ledger mints F<n> for
	// a new entry and keeps the content hash as its fingerprint (additive; an
	// entry recorded before has none and its hex ID still resolves, by ID and
	// by fingerprint alike). The step-back and the scope filter name findings
	// by round item IDs: cluster members, dissolves and remains, and a filter
	// entry's id (its key field is gone); the keys compute records the round's
	// list (Items, additive). A step-back output recorded before decodes (its
	// keys become references that name no finding), so a run resumed after
	// one reads no clusters from it; a scope-filter output recorded before
	// resolves no entry, so its rows default in-scope (unrouted), the rule for
	// an unrouted key; a run resumed at the step-back or scope agent of a round
	// whose list was recorded before is asked again and, with no list, its
	// references are refused until the attempt bound's fallback. amend-check
	// reads the open set only (the code loop now writes one too) and refuses a
	// prose key; punch items gain Ref and Item (additive).
	{FromHash: "sha256:3f4545c83719c735", ToHash: "sha256:808cb8203e01b11f"},
	{FromHash: "sha256:68b838773f3376b2", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-tydx (typed agent outputs), and declared from 6c0fea4e
	// (fork c98ec4dd). The scope grader's answer is a typed ScopeGradeResult
	// (it was raw JSON): the same JSON, read by the same strict decoder, so a
	// recorded answer decodes as it did, and attributions take a class from a
	// closed vocabulary shown in the schema. A scout's answer is
	// RoastScoutAnswer (its findings; the Yields set lane, family and
	// availability, as before); a lane with reviewFixes runs on the new
	// RoastScoutFixReview(Other) states, whose answer lists reviewedFixIds as
	// finding IDs. A recorded scout answer decodes, its old "reviewed" list
	// is dropped, so a held amendment round re-checks its fixes. The scout
	// family pick computes a struct; a recorded bool decodes as that family
	// with no fixes to review.
	{FromHash: "sha256:6c0fea4e969864e0", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-d3yv and sw-n892, and declared from e3b47e0c (fork
	// d7d4ffe1, engine v0.4.16): a task size gains Imports (an optional list
	// of import roots, each counted as one file) and the implementer's output
	// an optional Patched list, recorded under the run records on Implement.
	// The scope patch read runs the import-trees script, frames its report
	// where the summarized roots' numstat was and appends the patched files'
	// diffs; the review package, assemble-args and review-inputs take the
	// same script. Additive fields only: a record written before them
	// decodes to no imports and no declared patches. The patch read's argv
	// and framing change together, so a run resumed at a state that reads it
	// reads it anew.
	{FromHash: "sha256:e3b47e0c90db7d2d", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-tu03, and declared from 33d066fb (fork 22ed36e6). A
	// scoped repair's revision is no longer held to one operation per
	// replacement (it is graded again), and a repair refused or blocked after
	// a redirect no longer stops the design: its spent state writes the
	// operations the grade kept, when they are a valid graph on their own,
	// records the rest open, and takes its ordinary route; it stops only when
	// the grade kept nothing. New: ScopeKeptReadBack[<spent>] per routed spent
	// state, the writers' ScopeGrades counters, and the redirect budget's edge
	// to the spent state. A held run at a spent state, or with a redirect
	// awaiting its revision, resumes on the new routes; counters it never had
	// start at zero, so a grade taken before this pin reads as settled.
	{FromHash: "sha256:33d066fb6499c6fc", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-jamz, and declared from d2c9e0f4 (fork sw-tu03). The
	// promotion reviewer's prompt declares size.imports (an import root
	// counts as one file; never ask for the files under it), and its check
	// refuses a corrected size that lists files under a task's persisted
	// import root. A held review resumed on this pin is re-issued with the
	// new prompt; a review already accepted is not re-checked.
	{FromHash: "sha256:d2c9e0f4a6a370a9", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-tagk (parsing slice 4b), and declared from 58c37dc9
	// (fork 5d5cd467). The engine pin moves v0.4.17 -> v0.4.19: a bound key
	// part's "/" is escaped (a held run finds its earlier effects by their
	// legacy spelling), and the blocker key is now four parts so its ID is
	// spelt as before. The report records its review pair once (ReportHead
	// gains reportBase, the merge base of {base} and HEAD) and diffs and
	// logs that pair; report and roast list changed files with git.DiffNames
	// (-z). The pr target is parsed as a revision range; the set-aside and
	// amend scripts read pathspecs literally or as top-level globs; the fork
	// uses the engine's RepoPath and CommitID. A held run past ReportHead but
	// before ReportRender has no reportBase: rewind it to ReportHead, a
	// --changed state.
	// Retargeted for sw-y7pu (parsing slice 6a), declared from 7761b090
	// (fork e821fbf4): report-status and report-verdict read their phase
	// and Status tokens from the generated vocabulary, so the script assets
	// and the definition hash move. No state's input, output, edge or prompt
	// changed, and the accepted token sets are the same.
	{FromHash: "sha256:58c37dc993ae86df", ToHash: "sha256:808cb8203e01b11f"},
	{FromHash: "sha256:7761b090fbd4bcc8", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-xjwn slice 5a, and declared from 8c0a55fb (fork
	// b3b5c583). The amend record is JSON (amend-<loop>-<K>.json): owners,
	// amended, work items with W<n> ids, files, blockedBy as work ids and
	// covers as item ids, supersedes by work id, and requirements as typed
	// rows. amend-check and amend-file-beads read its fields; the filing plan
	// gains a work list that scope grading reads; coverage proposals are the
	// record's requirements as JSON (a proposal committed before is read as
	// text). A redesign cycle held before its amend record was checked
	// re-runs Amend Mode (no JSON record: restore and re-run); one held past
	// that has a line record on disk and is rewound to its Started.
	{FromHash: "sha256:8c0a55fb642557f8", ToHash: "sha256:808cb8203e01b11f"},
	// Retargeted for sw-y7pu (parsing slice 6b1), declared from 90fffcc9
	// (fork ff8d79c8): the code snapshot and the launch write the progress
	// ledger's records (progress.jsonl, then progress.md rendered from them,
	// then the records/format.json marker) through progress-ledger.mjs, and
	// every progress read takes the marker, the records and the view. The
	// snapshot's output gains Progress and ProgressInput, additive: a record
	// written before them decodes to none. A held run's journaled effects
	// still write the view alone, so it has no marker and its reads take the
	// view as before; its next new snapshot converts that view once.
	{FromHash: "sha256:90fffcc973fee3ed", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y7pu slice 6b2a: the ordinary path's coordinator writes its ledger as
	// typed records through progress-ledger.mjs (progress-kinds.mjs renders each
	// line), the merge agent returns typed facts and writes no line, and
	// ledger-digest reads a marked run's records. Assets only: no state's types
	// change. A held run's ledger has no marker and stays on the text path.
	{FromHash: "sha256:d53b3a8ea781cccb", ToHash: "sha256:808cb8203e01b11f"},
	// sw-vje9: coordinator-workflow.md step 2 writes the Context line through
	// progress-ledger.mjs note, so a fresh ordinary run starts on the records
	// path. Assets only.
	{FromHash: "sha256:5496107c3ff15079", ToHash: "sha256:808cb8203e01b11f"},
	// sw-xjwn slice 5b: the run's data about a bead it files is the bead's
	// record (metadata sp_data), written with the create: fix beads (covers,
	// entry), kept beads (entry, built by keptCreateScript's jq) and blockers
	// (task, run, cause), and a not-landed cause merged into it. Every reader
	// takes the record first, and a bead without one (filed before) is read
	// from its prefix lines, read-only; unlandedScript gives such a bead a
	// record from them, never editing its description. A held run's journaled
	// effects filed beads without records, which its reads take that way.
	// Blockers are found through the task's blocks edge and the blocker
	// label by record (run_blockers) instead of key label text; the blocker
	// scripts take the run id as an argument of its own; a held run's
	// journaled effect carries its own script and argv, so it runs as it
	// was journaled. parked.json entries gain data, additive. codeBriefOut
	// gains entry, additive: a brief journaled before it reads the entry
	// line.
	{FromHash: "sha256:2d6933dc76c252e7", ToHash: "sha256:808cb8203e01b11f"},
	// sw-xjwn slice 5c1: the punch list and fix-unlanded-keys are JSON
	// arrays (punch-list.json, fix-unlanded-keys.json), every key checked
	// against the key grammar and the file refused on a bad one; a held run's
	// .txt is read once (punchReadScript, ledgerCallScript). externalChange
	// is external-change.json beside run.md, with run.md's line rendered from
	// it; a run.md line without the record is read once into it. A
	// final-review finding's path is a typed RepoPath: every recorded
	// path decodes (a journal scan found none it refuses).
	{FromHash: "sha256:56cc719bb725e495", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y7pu slice 6b2b moves no recorded state: the ordinary path's
	// coordinator writes Finish's Sweep, Metrics and Final review lines as
	// typed progress records (kinds sweep-result, metrics and final-review,
	// rendered to the same lines), and dispatch-text writes its review source
	// binding as a recovery record through progress-ledger.mjs. The engine
	// reads the new kinds by name and acts on none of them. A held text-path
	// ledger stays on its text path.
	{FromHash: "sha256:b85be9d712615b2b", ToHash: "sha256:808cb8203e01b11f"},
	// sw-xbfx moves no recorded state: the implementer prompt and the
	// ordinary path's workspace setup drop the check that the toolchain
	// resolves inside the task worktree, keeping only the hazard (a project
	// that installs its own code into an environment must have its tests
	// import this worktree's copy). Prompt text only; no state's input or
	// output changed.
	{FromHash: "sha256:ec89ac48427ee808", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y7pu slice 6c1: run.md's writers go through the run record's one
	// writer (super-auto/scripts/run-record.mjs): run.json beside run.md is
	// the source, run.md its rendering, format.json's "run" the marker. A
	// run.md without the marker (every held run) stays on the text path: the
	// writer exits 7 and each script applies its old text edit; the Go
	// readers read the legacy text the same way (first line wins). The writer
	// path rides the end of each script's argv (runRecordArg strips it), so a
	// held run's journaled effect of an old argv runs as it was journaled.
	// codeSnapshot and codeRoundOut gain buckets, additive: one journaled
	// before reads as "" and the snapshot script takes the text path. Code's
	// readback, the report-invalidation readback and the scope hold read the
	// state through the record's reader; worktreesKept joins by equality on
	// both paths. New shape: run.json (a new record, no journaled typed
	// output changes).
	{FromHash: "sha256:82f27d5e266e3225", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y7pu slice 6d moves no recorded state: the final review and each
	// roast report gain a reader view (<report>.view.json) written before the
	// markdown from the same sections, and the run's format.json gains
	// "reports": 1 once every rendered report has its view. RoastEnforced's
	// ReportPayload carries the view as one more JSON line (its shape is
	// unchanged). A held run that adopts this keeps its earlier reports'
	// markdown and is never marked, so its readers keep reading the markdown.
	{FromHash: "sha256:6d8542d2e0b7db3d", ToHash: "sha256:808cb8203e01b11f"},
	// sw-5bbi changes prompt and marker assets and adds a partial base-merge
	// handback. An accepted resolved:true has the same wire form and route.
	// An explicit false now carries a reason; older false submissions were
	// refused and still have their recorded attempt disposition.
	{FromHash: "sha256:9edd98991aa45f43", ToHash: "sha256:808cb8203e01b11f"},
	// sw-kxdv: declare closed string enums in agent result schemas. Held
	// results still decode with the same JSON fields and values. The three
	// identity verdicts take the same settlement edge as before.
	{FromHash: "sha256:64e387a2e5159135", ToHash: "sha256:808cb8203e01b11f"},
	// sw-bk47 moves no recorded state: report-verdict, findings-ledger,
	// split-oversized, already-merged and remove-task-worktree feed grep -q a
	// here-string or a process substitution instead of a pipe, so under
	// pipefail a match never fails on the writer's SIGPIPE. Their outputs are
	// unchanged.
	{FromHash: "sha256:346d28664872fba3", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y7pu slice 6c2a: report-status reads its facts through the run
	// record (run-record.mjs facts): run.json for a run that keeps one, and
	// run-legacy-facts.awk, the one reader of run.md text, for a run written
	// before it. A field written twice in such a run.md now takes its FIRST
	// line in report-status too (its awk took the last): a held run whose
	// run.md repeats a field can read a different status. List buckets are
	// counted item by item. No journaled shape changes.
	{FromHash: "sha256:a983f8a1d1bb6b95", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y7pu slice 6c2b: the approval records (review-collection and
	// finding-*) of a run that keeps the run record are read from run.json
	// (collection-records.cjs approvalRecords) by report-status, the sweep
	// collection intent, scope-dispositions and dispatch-text review-inputs;
	// a run written before it reads run.md's approvals block as before. No
	// journaled shape changes.
	{FromHash: "sha256:3be8ee0721483f89", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y7pu slice 6c3: run.json types roastCodeExit {kind, detail},
	// roastCodeCapped {round, report, keys, stopped} and the buckets' review
	// {verdict, text} and sweep {status, passed, failed, errors, sha, text};
	// the writer parses the text the engine writes once, through
	// run-legacy-facts.awk, and report-status reads the typed facts. run.md's
	// bytes are unchanged. run.json goes to version 2: a version 1 record is
	// typed as it is read and saved as version 2 on its next write. No
	// journaled shape changes.
	{FromHash: "sha256:4b4a37657c33886f", ToHash: "sha256:808cb8203e01b11f"},
	// sw-qexo: stop-run-processes treats a zombie as gone, waits for KILL to
	// take effect instead of a fixed interval, and with --run-start excuses a
	// privileged process that started before the run; remove-task-worktree
	// passes --run-start through. No journaled shape changes.
	{FromHash: "sha256:ff28ca5bd9981a10", ToHash: "sha256:808cb8203e01b11f"},
	// sw-y1sf: an Uncertain route for each idempotent command (engine
	// v0.4.25): the report snapshots, scope usage and coverage-precheck go on;
	// the scope grader allocation, the sweep intent and the roast writers
	// re-check the world in a typed state; the suite step is not measured. A
	// Retry now carries the class route on coverage-precheck and the scope
	// grader allocation. No journaled shape changes.
	{FromHash: "sha256:19f616a0200955aa", ToHash: "sha256:808cb8203e01b11f"},
	// sw-0owe: a step-back round with nothing open above Nit writes the plain
	// local record without dispatching the seat (StepSelect, a new compute
	// before the seat in the code and design loops). A run held at any
	// existing state goes on unchanged. No journaled shape changes.
	{FromHash: "sha256:baa32a6398f1ac29", ToHash: "sha256:808cb8203e01b11f"},
	// sw-0kn7: stop-run-processes also excuses a privileged process that
	// started during the run under a parent of another user with no run
	// ancestor (an ssh login). No journaled shape changes.
	{FromHash: "sha256:a404164d3777ff0d", ToHash: "sha256:808cb8203e01b11f"},
	// sw-478p: an undecidable effect takes the state's Blocked route
	// (OnFailureAs(Uncertain, Blocked)). New edges only; no journaled shape changes.
	{FromHash: "sha256:640cf05676606c53", ToHash: "sha256:808cb8203e01b11f"},
	// sw-0owe: the forced step-back reads new guidance and future submissions
	// require target. Accepted outputs decode without it, and no route or
	// record reader depends on target or the optional local alternative.
	{FromHash: "sha256:6ab70c492cd96c0e", ToHash: "sha256:808cb8203e01b11f"},
	// sw-50q / sw-pmvy: SweepWire batches its bd dependency edges via
	// bd.DepAddBatch and report-status / sweep intent scripts pass
	// {predecessor} to collection-records.cjs instead of reading the run
	// journal. No journaled shape changes.
	{FromHash: "sha256:53cf7d726f98976a", ToHash: "sha256:808cb8203e01b11f"},
	// sw-m0jk step 1: RoastAssembler binds super-code/assembler-prompt.md and
	// standalone review-inputs directly, removing RoastAssembleText. No
	// journaled output or record shape changes; only runs parked at the
	// removed RoastAssembleText command cannot resume directly.
	{FromHash: "sha256:6a29cbafa0ac48db", ToHash: "sha256:808cb8203e01b11f"},
	// sw-m0jk step 2: retired JS/ordinary-subagents coordinator, its scripts,
	// legacy marker path, and ordinary progress-ledger kinds. No Go state,
	// output, or record shape changes; only bound asset text and vocabulary
	// files changed. Held ordinary-path runs cannot resume after this.
	{FromHash: "sha256:51e4ff47e26e9583", ToHash: "sha256:808cb8203e01b11f"},
}

type regressionScopeRevision topRepairRevision[[]regressionItem]
type sweepScopeRevision topRepairRevision[topSweepFixOut]

func buildDefinition(designChild wf.Child[DesignInput, DesignResult], codeChild wf.Child[CodeInput, CodeResult],
	roastChild wf.Child[RoastInput, RoastResult], redesignChild wf.Child[RedesignInput, RedesignResult],
	finishChild wf.Child[FinishInput, FinishResult], obligationMode ...bool) *wf.Def {
	requireObligation := len(obligationMode) != 0 && obligationMode[0]
	scopeEnabled := len(obligationMode) > 1 && obligationMode[1]
	graphObligation := func(wf.Ctx) bool { return requireObligation }
	d := wf.New("superauto").Version(1).Assets(buildAssets()).Describe(describeDevelopment)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	registerStepBackEnums(d)
	wf.NewEnum(d, "scope-filter-disposition", scopeDispositions...)
	wf.Typed[EntryInput, EntryResult](d)
	opts := wf.Options[Options](d)
	goal := d.Param("goal")
	var gradeChild wf.Child[scopeGateInput, scopeGateOutput]
	var scopeStopped, scopeRepairPending wf.Counter
	scopeReplacementRecord := observeScopeReplacement()
	if scopeEnabled {
		gradeChild = scopeGradeGate(true)
		scopeStopped = d.Counter("scopeGradeStopped")
		scopeRepairPending = d.Counter("scopeReplacementPending")
	}
	var scopeGraph designGraphScope
	if scopeEnabled {
		scopeGraph = designGraphScope{VerifyBaseline: true, Enabled: func(wf.Ctx) bool { return true }, PersonRequest: func(c wf.Ctx) string { return c.Param(goal) }, Worktree: "{integrationWorktree}"}
	}
	obligationOption := wf.Field(opts, func(o *Options) *bool { return &o.RequireObligation })
	runBriefOption := wf.Field(opts, func(o *Options) *bool { return &o.RunBrief })
	childOptions := func(c wf.Ctx) Options {
		o := wf.OptionsOf(c, opts)
		o.RequireObligation = requireObligation || obligationOption.Of(c)
		return o
	}
	slug := d.Param("slug")
	runTag := d.Param("runTag")
	tools := d.Param("tools")
	depthP := d.Param(DepthParam)
	loaded := d.Param("skillVersion")
	// Run params the caller passes: the repository, the base branch the run is
	// cut from, the plugin the skill version is read from and the project's
	// test commands (the sweep at
	// the report, the suite at the finish; `go test ./...` in tinycalc).
	d.Param("repo")
	base := d.Param("base")
	d.Param("pluginRepo")
	d.Param("pluginRef")
	suiteCommand := d.Param(SuiteParam).Alias("sweepCommand", "test-command")
	buildCommand := d.Param(BuildParam)
	d.Param(measurementExecutableParam).Path(wf.WorkspaceRelative)
	d.RunKey(slug)

	roastCodeRound := d.Counter(roastCodeRoundName)
	redesignCyclesCode := d.Counter(redesignCyclesCodeName)
	// codeStepBackCycle is the cycle of the code loop's latest step-back taken
	// (0 for none): the redesign edge raises it to that cycle, so a cycle that
	// took none banks nothing (FixDepth.StepBackAllowed).
	codeStepBackCycle := d.Counter("codeStepBackCycle")
	// codeRouteBackStepRound is raised to the round on the edge that sends a
	// route-back through its forced step-back (CodeRouteBack);
	// routeBackStepping reports that this round's step-back came from one.
	codeRouteBackStepRound := d.Counter("codeRouteBackStepRound")
	routeBackStepping := func(c wf.Ctx) bool {
		return c.Count(codeRouteBackStepRound) > 0 && c.Count(codeRouteBackStepRound) == c.Count(roastCodeRound)
	}
	// codeSchedule is the code loop's fix rounds done and the cycle of its
	// latest step-back (fix-loop-depth §4). Every roast round after the first
	// follows exactly one fix round (a local fix, a route-back or a redesign
	// cycle, each re-entering code), so the rounds done are roastCodeRound - 1,
	// and a run adopted from before the schedule needs no backfill of them. Its
	// redesigns, taken before codeStepBackCycle existed, are read as cycle 1's
	// (codeScheduleOf).
	codeSchedule := func(c wf.Ctx) (done, lastCycle int) {
		return codeScheduleOf(c.Count(roastCodeRound), c.Count(codeStepBackCycle), c.Count(redesignCyclesCode))
	}
	codeStep := func(c wf.Ctx) fixStep {
		done, _ := codeSchedule(c)
		return fixDepthOf(c, depthP).Step(done)
	}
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
	// ledgerRebuilt rises each time findings-ledger rebuilds the code loop's
	// ledger (LedgerOK); the report points at the ledger only once it has.
	ledgerRebuilt := d.Counter("ledgerRebuilt")
	// Per-round step-back counters, zeroed when roastCodeRound rises on the
	// round-entry edge: the one re-dispatch, the records written and the records
	// step-back-check accepted this round.
	stepBackRedispatches := d.Counter("stepBackRedispatches", wf.ScopedTo(roastCodeRound))
	stepBackWritten := d.Counter("stepBackWritten", wf.ScopedTo(roastCodeRound))
	stepBackValid := d.Counter("stepBackValid", wf.ScopedTo(roastCodeRound))
	// A round with nothing open above Nit writes its record without the
	// seat (step_skip.go): stepBackSkipped counts that edge and
	// stepBackAgentWrites the seat's, so roundStepBack reads the round's own.
	stepBackSkipped := d.Counter("stepBackSkipped", wf.ScopedTo(roastCodeRound))
	stepBackAgentWrites := d.Counter("stepBackAgentWrites", wf.ScopedTo(roastCodeRound))

	trackerOK := wf.NewEnum(d, "tracker-ok", true, false)
	capabilities := wf.NewEnum(d, "capability", capWorkflow, capSubagents, capNone)
	skills := wf.NewEnum(d, "skill-state", skillCurrent, skillStale, skillUnknown)
	stales := wf.NewEnum(d, "stale-answer", staleRestart, staleFollow)
	resumes := wf.NewEnum(d, "resume-key", resumeKeys...)
	landed := wf.NewEnum(d, "code-landed", true, false)
	verdicts := wf.NewEnum(d, "converged-verdict", verdictConverged, verdictRegression, verdictOpen, verdictBad, verdictUnavailable)
	caps := wf.NewEnum(d, "cap-branch", capThrash, capLocal, capRedesign, capGapBlocked, capSpent, capLocalRouteBack, capLocalForced, capShouldFixDone, capProductDone)
	// shouldFixRoundUsed rises on the capShouldFixDone exit: the code exit
	// then parks as with a spent schedule (codeParked).
	shouldFixDone := d.Counter("shouldFixRoundUsed")
	codeParked := func(c wf.Ctx) bool { return codeStep(c) == fixPark || c.Count(shouldFixDone) > 0 }
	redesigns := wf.NewEnum(d, "redesign-answer", redesignTake, redesignLocal)

	drifts := wf.NewEnum(d, "base-drift", true, false)
	absorbs := wf.NewEnum(d, "base-absorb", absorbApplied, absorbMerge, absorbStalled)
	resolvedE := wf.NewEnum(d, "conflict-resolved", true, false)

	// Marker types are local so the state names (Design, Code, Finish, ...) do
	// not collide with the package-level identifiers of the sub-definitions.
	type (
		PreflightTracker        struct{}
		PreflightCapability     struct{}
		SkillVersion            struct{}
		StaleGate               struct{}
		ResumeDiscovery         struct{}
		Flags                   struct{}
		Workspace               struct{}
		WriteRunMD              struct{}
		CreateRunMD             struct{}
		Design                  struct{}
		Code                    struct{}
		ReportCollect           struct{}
		CodeLanded              struct{}
		RoastCode               struct{}
		RoundArg                struct{}
		CodeRoastCycle          struct{}
		CodeRoundWork           struct{}
		CodeFixLandingHistory   struct{}
		CodeAfterFix            struct{}
		CodeVerifyBlockingFixes struct{}
		ConvergedTest           struct{}
		RegressionItems         struct{}
		StepKeys                struct{}
		StepLedger              struct{}
		StepTriggers            struct{}
		StepSelect              struct{}
		StepBackAgent           struct{}
		StepBack                struct{}
		CapThrashTest           struct{}
		RedesignGate            struct{}
		ScopeAgent              struct{}
		ScopeFilter             struct{}
		PunchProject            struct{}
		AmendDesign             struct{}
		RegressionPass          struct{}
		FinalSHAGate            struct{}
		CodeRouteBack           struct{}
		CodeFixWorkItems        struct{}
		CodeFixPropose          struct{}
		CodeFixCrossCheck       struct{}
		CodeFixConflicts        struct{}
		CodeFixImpasse          struct{}
		CodeConflictStepBack    struct{}
		CodeConflictStepCheck   struct{}
		CodeConflictBranch      struct{}
		ConflictAgent           struct{}
		ReportSweep             struct{}
		SweepFix                struct{}
		SweepPrepare            struct{}
		SweepMeasurementRead    struct{}
		SweepDiagnosis          struct{}
		SweepRepairBeads        struct{}
		ReportMeasurementGate   struct{}
		SweepRepairIntent       struct{}
		// SweepRepairIntentRecheck re-checks the pending collection record when
		// the engine cannot say whether the intent ran (sw-y1sf).
		SweepRepairIntentRecheck struct{}
		SweepRepairCode          struct{}
		SweepRepairCollect       struct{}
		SweepRepairSettled       struct{}
		ReportStatusSnapshot     struct{}
		ReportInputs             struct{}
		ReportHead               struct{}
		ReportRender             struct{}
		BaseConflictHandback     struct{}
		Report                   struct{}
		ReportStalled            struct{}
		Finish                   struct{}
		Done                     struct{}
		StopHard                 struct{}
		StopRestart              struct{}
		StopAsk                  struct{}
		StopDesignReview         struct{}
		StopCappedBlocking       struct{}
		StopDesign               struct{}
		StopStalled              struct{}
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
		redesignCode                                            *wf.Sub[AmendDesign, RedesignInput, RedesignResult]
		stepAgent                                               *wf.Agent[StepBackAgent, StepBackResult]
		punchRead                                               *wf.Compute[PunchItems, topFixBeads]
		fixLatest                                               func(wf.Ctx) topFixBeads
		latestCode                                              func(c wf.Ctx) CodeOutcome
		codeResultsLatestFirst                                  func(c wf.Ctx) []CodeResult
		_/* keeps the var block aligned when an artifact is added */ struct{}
	)

	// ------------------------------------------------ P0-P6: pre-flight
	// P0. `bd --version` and `bd list --limit 1`; either failing is a hard stop.
	// The probe is declared as the state's DoneWhen so the walk shows what it
	// reads; the compute reads it through Observed.
	trackerProbe := bd.Ready("")
	tracker := wf.NewCompute[PreflightTracker](d, func(c wf.Ctx) (bool, error) {
		return trackerReady(c, trackerProbe)
	})
	wf.DoneWhen(tracker, trackerProbe, "bd answers a read-only query: the tracker is installed and initialised")

	// P1. The harness inventory arrives as the `tools` parameter: Workflow tool
	// preferred, ordinary subagents otherwise, neither stops.
	capability := wf.NewCompute[PreflightCapability](d, func(c wf.Ctx) (topCapability, error) {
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
	skill := wf.NewCompute[SkillVersion](d, func(c wf.Ctx) (topSkill, error) {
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

	// P3. This slug's super-auto/<slug> worktree -> the successor entry its
	// run.md facts select (successorEntry): the records, run.md among them,
	// reach this run only as an ended predecessor's, carried by the engine, so
	// this is where a successor enters. None -> P4. Another slug's run (a
	// parallel run, possibly from a different base worktree or state dir) is
	// never ours to resume and never blocks a fresh run: only this run's own
	// branch counts. An unreadable or undefined phase still stops and asks.
	runWorktrees := git.WorktreeList("{repo}")
	// run.md is read as the 6.8 line format, from the integration worktree by
	// its path: {workdir} is unbound at P3.
	resumePhase, resumeEpic := readRunField("phase"), readRunField("epic")
	carriedRounds := shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", inRecords(""), "{slug}", "pr"))
	carriedDesignRounds := shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", inRecords(""), "{slug}", "design"))
	discoverResume := func(c wf.Ctx) (topResumeRecord, error) {
		many := topResumeRecord{Key: resumeMany}
		wts, err := wf.Observed(c, runWorktrees)
		if err != nil {
			return many, err
		}
		branches := make([]string, 0, len(wts))
		for _, w := range wts {
			branches = append(branches, w.Branch)
		}
		if !ownRunListed(branches, c.Param(slug)) {
			return topResumeRecord{Key: resumeNone}, nil
		}
		ph, err := wf.Observed(c, resumePhase)
		if err != nil {
			return many, err
		}
		if ph.Exit != 0 {
			return many, fmt.Errorf("reading the phase of %s exited %d: %s", inRecords(RunMDPath), ph.Exit, strings.TrimSpace(ph.Stderr))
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
			return many, fmt.Errorf("reading the epic of %s exited %d: %s", inRecords(RunMDPath), ep.Exit, strings.TrimSpace(ep.Stderr))
		}
		epic := strings.TrimSpace(ep.Stdout)
		key := successorEntry(token, epic)
		if key == resumeUnrecorded {
			return topResumeRecord{Key: resumeUnrecorded}, nil
		}
		tree := strings.ReplaceAll(topWorktreePath, "{slug}", c.Param(slug))
		return topResumeRecord{Key: key, Workdir: tree, Worktree: tree, EpicID: epic}, nil
	}
	resume := wf.NewCompute[ResumeDiscovery](d, func(c wf.Ctx) (topResumeRecord, error) {
		rec, err := discoverResume(c)
		if err != nil {
			return rec, err
		}
		cr, err := wf.Observed(c, carriedRounds)
		if err != nil {
			return topResumeRecord{Key: resumeMany}, err
		}
		rec.RoundBase, rec.CarriedReport = parseCarriedRounds(cr.Stdout)
		rec.CarriedReport = wf.PathTemplate(rec.CarriedReport)
		dr, err := wf.Observed(c, carriedDesignRounds)
		if err != nil {
			return topResumeRecord{Key: resumeMany}, err
		}
		rec.DesignRoundBase, rec.CarriedDesignReport = parseCarriedRounds(dr.Stdout)
		rec.CarriedDesignReport = wf.PathTemplate(rec.CarriedDesignReport)
		return rec, nil
	})
	// codeRoundBase is the carried rounds this run numbers its code-roast
	// rounds after (topResumeRecord.RoundBase).
	codeRoundBase := func(c wf.Ctx) int { return wf.ComputedOf(c, resume).RoundBase }
	// roasted reports that landed code was roasted: a round of this run, or
	// one a successor carries from its predecessor (spw-033 review round 1).
	roasted := func(c wf.Ctx) bool { return c.Count(roastCodeRound) > 0 || codeRoundBase(c) > 0 }
	// codePrior is the code roast's prior report: the last round's, or on this
	// run's first round the carried round's report (a successor's round
	// numbering starts after it, so its first round is no round 1).
	codePrior := func(c wf.Ctx) wf.Ref[RoastReport] {
		if p := wf.ChildResult(c, roastCode).Report; p.Path != "" {
			return p
		}
		return wf.Ref[RoastReport]{Path: wf.ComputedOf(c, resume).CarriedReport}
	}
	wf.DoneWhen(resume, runWorktrees, "no super-auto/<slug> worktree is listed: a fresh run, nothing to resume")

	// P4. Stated flags, defaults otherwise, no question.
	flags := wf.NewCompute[Flags](d, func(c wf.Ctx) (Options, error) {
		return wf.OptionsOf(c, opts), nil
	})

	// P5. The integration worktree and the base commit.
	baseProbe := git.MergeBase("{repo}", "{base}", "HEAD")
	workspace := wf.NewCompute[Workspace](d, func(c wf.Ctx) (BaseRecord, error) {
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

	// P6. Create run.md in the real line format, register the run marker, then
	// commit run.md (phase: design). Only the fresh path reaches it, so a
	// run.md already there was carried from a predecessor whose worktree is
	// gone (ResumeDiscovery found none): the fresh mode writes over it, and the
	// written edge records the predecessor line. Stream the goal on stdin so
	// a long launch request reaches the workflow without an argv size limit.
	writeRunMD := shell.Command[WriteRunMD](d, shell.Run("bash", "-c", runMDCreateFromStdinScript, "run-md", inRecords(RunMDPath), "{slug}",
		"{planOneShot}", "{skipPlanRoast}", "{skipCodeRoast}", "{autonomous}", "{tools}", "{runTag}",
		"{assets}/super-code/scripts/context-preflight", "", "{base}", "{repo}/"+topWorktreePath+"/docs/superpowers/runs/{slug}/run.md",
		"super-auto", string(PhaseDesign), "", "fresh", runRecordAsset).WithStdin("{goal}"))
	wrote := wf.NewEnum(d, "run-md-written", true, false)
	createRunMD := Invoke[CreateRunMD](d, RunMarkerRegister,
		"--skill", "super-auto", "--worktree", wf.PathTemplate("{integrationWorktree}"), "--workspace", wf.PathTemplate("{workspace}"),
		"--run-md", inRecords(RunMDPath), "--run-tag", "{runTag}")

	// ------------------------------------------------ S1-S3: design, code
	design = wf.NewSub[Design](d, designChild, func(c wf.Ctx) DesignInput {
		r := wf.ComputedOf(c, resume)
		return DesignInput{Goal: c.Param(goal), Run: wf.RefOf(c, rmCreate), Options: childOptions(c),
			IntegrationWorktree: worktreeOf(c), RoundBase: r.DesignRoundBase, CarriedReport: wf.PathTemplate(r.CarriedDesignReport)}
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
				Options:        childOptions(c),
			}
		}
	}
	code = wf.NewSub[Code](d, codeChild, codeInput(func(wf.Ctx) string { return "code" }))
	collect := InvokeCollectVerdict[ReportCollect](d, "{reviewVerdict}",
		inRecords(RunMDPath), "--invocation", "{invocationId}", "--workspace", inRecords(PlanWorkspacePath), "--review", "{reviewArg}")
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
	codeLanded := wf.NewCompute[CodeLanded](d, func(c wf.Ctx) (bool, error) {
		return latestCode(c) == CodeDrainedOutcome, nil
	})

	// ------------------------------------------------ S4: code roast
	roastHead := scopeTopHead()
	scopeSpec := topScopeSpecRead()
	scopePatch := scopeReviewPatch()
	scopeRequest := func(c wf.Ctx, checkpoint string) ScopeGradeInput {
		return topScopeSpecIndex(c, scopeSpec, topScopeRequest(c, roastHead, c.Param(goal), checkpoint))
	}
	productSpec := shell.Observe(shell.Run("cat", SpecPath).In("{integrationWorktree}"))
	// The epic's beads: the integration sweep the fix beads block and the gate
	// bead the loop exit closes are found here by title, and a fix bead's
	// status says whether its fix landed.
	gateBeads := bd.ListByLabel("sp:{epicId}")
	taskCoverage := taskCoverageRead("{epicId}")
	// The settlement's other evidence: the code ledger, and the progress
	// ledger's merge records (codeFixSettlement).
	roastLedgerRead := ledgerObservation()
	progressRead := progressLedgerRead(strings.ReplaceAll(ProgressLedgerPath, "{epic}", "{epicId}"))
	var roundWork *wf.Compute[CodeRoundWork, codeRoundSelection]
	var landingHistory *wf.Compute[CodeFixLandingHistory, codeFixLandingBatch]
	collectedLandings := func(c wf.Ctx) codeFixLandingBatch {
		return wf.ComputedOf(c, landingHistory).collect(wf.ComputedOf(c, roundWork).Round, wf.ChildResult(c, reenter).Landings)
	}
	redesignSince := func(c wf.Ctx, work codeRoundSelection) RedesignResult {
		if c.Count(redesignCyclesCode) > work.Redesigns {
			return wf.ChildResult(c, redesignCode)
		}
		return RedesignResult{}
	}
	var roastCycle *wf.Compute[CodeRoastCycle, codeRoastScope]
	roastCycle = wf.NewCompute[CodeRoastCycle](d, func(c wf.Ctx) (codeRoastScope, error) {
		if c.Count(roastCodeRound) < 2 {
			return codeRoastScope{}, nil
		}
		prior := wf.ComputedOf(c, roundWork)
		return extendCodeRoastScope(wf.ComputedOf(c, roastCycle), prior.Head, redesignSince(c, prior), collectedLandings(c).Landings), nil
	})

	// settledMidLoop is the ledger as the loop's exit would settle it now
	// (settledCode). Its evidence (the epic's beads, the progress ledger's
	// merge records, the head) must all read; otherwise the ledger is left as
	// it is, which keeps the loop open, as the exit's own read error would.
	settledMidLoop := func(c wf.Ctx, l Ledger) Ledger {
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return l
		}
		head, err := wf.Observed(c, roastHead)
		if err != nil {
			return l
		}
		merged, err := mergedTasks(c, progressRead)
		if err != nil {
			return l
		}
		return settledCode(l, beads, merged, head)
	}
	roastCode = wf.NewSub[RoastCode](d, roastChild, func(c wf.Ctx) RoastInput {
		// An unavailable head leaves Head empty: the Sub's declared retry route
		// takes over before the closure runs (the Engine reads declared
		// observations first).
		head, _ := wf.Observed(c, roastHead)
		iteration := codeRoundBase(c) + c.Count(roastCodeRound)
		var ev landingEvidence
		var err error
		ev.Beads, err = wf.Observed(c, gateBeads)
		ev.BeadsOK = err == nil
		ev.Ledger, err = observedLedger(c, roastLedgerRead)
		ev.LedgerOK = err == nil
		// A failed or refused read (records marked and missing) leaves
		// Merged nil: no fix reads as landed.
		ev.Merged, _ = mergedTasks(c, progressRead)
		in := RoastInput{
			Mode:   ModePR,
			Source: SourceCodeRoast,
			Target: wf.RefOf(c, specArt),
			Head:   head,
			EpicID: epicOf(c),
			// Rounds are numbered after the carried ones (RoundBase); the round
			// after the depth schedule's last fix round is the capped one.
			Cap:       designRoastCap(iteration, fixDepthOf(c, depthP), func() int { done, _ := codeSchedule(c); return done }()),
			Iteration: iteration,
			Prior:     codePrior(c),
			PunchList: wf.RefOf(c, punchArt),
			Run:       wf.RefOf(c, rmLanded),
			Options:   childOptions(c),
			// A roast round is entered only after the latest code launch
			// drained; a fix bead it parked did not land (codeFixSettlement).
			// An applied redesign since the last roast settles the carried findings:
			// roastDesignRound rises only on RedesignApplied, so an aborted redesign
			// (redesignCycles.code rises on entry) keeps them.
			Disposition: wf.ChildResult(c, roastCode).Disposition.resetForRedesign(c.Count(roastDesignRound)).merge(
				codeFixSettlement(fixLatest(c), latestCode(c), ev, iteration-1)),
		}
		in.Cycle = wf.ComputedOf(c, roastCycle).Cycle
		return in
	})

	// ------------------------------------------------ S5: the fix loop
	// RoundArg names the round that just ended as the scripts' arguments: the
	// round, the latest report and one --report flag per round so far. Its
	// computed output binds {round}, {mode}, {reportPath} and {reports} for
	// every state of the fix loop.
	var roundArg *wf.Compute[RoundArg, reportsOut]
	roundArg = wf.NewCompute[RoundArg](d, func(c wf.Ctx) (reportsOut, error) {
		round := codeRoundBase(c) + c.Count(roastCodeRound)
		path := wf.ChildResult(c, roastCode).Report.Path
		out := reportsOut{Round: round, Mode: string(ModePR), ReportPath: wf.PathTemplate(path), ReportJSONPath: wf.PathTemplate(roastReportJSONPathOf(path)),
			RoundKind: roundKindOrdinary}
		if done, last := codeSchedule(c); fixDepthOf(c, depthP).StepBackForced(done, last) {
			out.RoundKind = roundKindForced
		}
		prefix := fmt.Sprintf("%d=", round)
		for _, p := range wf.ComputedOf(c, roundArg).Pairs {
			if !strings.HasPrefix(p, prefix) {
				out.Pairs = append(out.Pairs, p)
			}
		}
		if path != "" {
			out.Pairs = append(out.Pairs, prefix+filepath.Base(path))
		}
		flags := make([]string, len(out.Pairs))
		for i, p := range out.Pairs {
			flags[i] = "--report " + p
		}
		out.Reports = strings.Join(flags, " ")
		return out, nil
	})
	// The round's roast report is read from its typed result, never from the
	// rendered markdown.
	roastJSON := shell.Observe(shell.Run("cat", inRecords(RoastReportJSONPath)))
	readRoast := func(c wf.Ctx) (RoastReportResult, error) {
		r, err := wf.Observed(c, roastJSON)
		if err != nil {
			return RoastReportResult{}, err
		}
		if r.Exit != 0 {
			return RoastReportResult{}, fmt.Errorf("roast report result unreadable (exit %d): %s", r.Exit, strings.TrimSpace(r.Stderr))
		}
		return parseRoastReportJSON(r.Stdout)
	}
	// An unreadable report is a bad report, never a clean one (invariant 14),
	// and so is a degraded one: its empty findings are the reporter's failure.
	// A roast that confirms nothing is not converged while the code ledger
	// holds an open Blocking or Should-fix finding of the final review: the
	// fix loop files it whether or not the roast re-found it (bl-sonnet: the
	// final review's Blocking on crawlmath.go never reached a bead).
	convLedger := ledgerObservation()
	roundWork = wf.NewCompute[CodeRoundWork](d, func(c wf.Ctx) (codeRoundSelection, error) {
		result := wf.ChildResult(c, roastCode)
		request := wf.ComputedOf(c, roastCycle)
		out := codeRoundSelection{Active: request.Cycle != nil, Round: codeRoundBase(c) + c.Count(roastCodeRound),
			Head: result.ReviewedHead, Redesigns: c.Count(redesignCyclesCode)}
		if out.Active {
			if result.ReviewInputsUnavailable != "" {
				// ConvergedTest records the child's specific input failure.
				// With no eligible IDs, the ledger exit still closes the batch.
				return out, nil
			}
			if result.RoundFindings == nil || request.Cycle.Base == "" || result.ReviewedHead == "" {
				return out, fmt.Errorf("code roast returned incomplete cycle evidence")
			}
			l, err := observedLedger(c, convLedger)
			if err != nil {
				return codeRoundSelection{}, err
			}
			l = settledMidLoop(c, l)
			l.requireObligation = requireObligation
			out.Compulsory, out.Qualifying, out.Excluded = selectCodeRoundWork(l, result.RoundFindings)
			out.includeRequiredShouldFixes(l, codeParked(c))
		}
		return out, nil
	}).Observes(roastHead, convLedger, gateBeads, progressRead.Format, progressRead.Sidecar, progressRead.View)

	converged := wf.NewCompute[ConvergedTest](d, func(c wf.Ctx) (topVerdict, error) {
		if wf.ChildResult(c, roastCode).ReviewInputsUnavailable != "" {
			return verdictUnavailable, nil
		}
		rep, err := readRoast(c)
		if err != nil || roastDegraded(rep) {
			return verdictBad, nil
		}
		if work := wf.ComputedOf(c, roundWork); work.Active && len(work.Qualifying)+len(work.Compulsory) != 0 {
			return verdictOpen, nil
		}
		v := roastVerdictOf(rep)
		if !requireObligation && v != verdictConverged && v != verdictRegression {
			return v, nil
		}
		// Open final-review findings take the fix loop, whose items carry them
		// and the regression findings alike; the regression route files only
		// its tagged items.
		l, err := observedLedger(c, convLedger)
		if err != nil {
			return verdictBad, nil
		}
		// A landed fix is settled first: only a finding still open holds the
		// loop open. Unreadable evidence leaves the ledger as it is (held open).
		l = settledMidLoop(c, l)
		l.requireObligation = requireObligation
		if requireObligation {
			v = obligationRoastVerdict(rep, l)
		}
		if len(openFinalReviewEntries(l)) > 0 {
			return verdictOpen, nil
		}
		return v, nil
	}).Observes(roastJSON, convLedger, gateBeads, roastHead, progressRead.Format, progressRead.Sidecar, progressRead.View)
	// RegressionItems reads the tagged findings of the round's report; the
	// regression beads cannot be built before the report is read.
	regItems := wf.NewCompute[RegressionItems](d, func(c wf.Ctx) ([]regressionItem, error) {
		rep, err := readRoast(c)
		if err != nil {
			return nil, err
		}
		if requireObligation {
			l, err := observedLedger(c, convLedger)
			if err != nil {
				return nil, err
			}
			rep = admittedRoastReport(rep, settledMidLoop(c, l))
		}
		items := regressionItemsFrom(rep)
		if scopeEnabled {
			for i := range items {
				for _, finding := range rep.Confirmed {
					if items[i].Key == roastFindingKey(finding) {
						items[i].Work = topScopeObservedFix(finding.Obligation, finding.Paths)
						if items[i].Work != nil {
							items[i].Work.ID = finding.FindingID
						}
						break
					}
				}
			}
		}
		return items, nil
	}).Observes(roastJSON, convLedger, gateBeads, roastHead, progressRead.Format, progressRead.Sidecar, progressRead.View)
	keys := wf.NewCompute[StepKeys](d, func(c wf.Ctx) (topKeysOut, error) {
		rep, err := readRoast(c)
		if err != nil {
			return topKeysOut{}, nil
		}
		if requireObligation {
			l, err := observedLedger(c, convLedger)
			if err != nil {
				return topKeysOut{}, nil
			}
			rep = admittedRoastReport(rep, l)
		}
		items := roundList(codeRoundBase(c)+c.Count(roastCodeRound), rep)
		return topKeysOut{Text: roundListText(items), Readable: true, Items: items}, nil
	}).Observes(roastJSON, convLedger)
	ledger := InvokeStdin[StepLedger](d, topLedgerScript, "{reports}")
	stepAgent = wf.NewAgent[StepBackAgent, StepBackResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	stepBack := Invoke[StepBack](d, StepBackCheck,
		"--step-back", inRecords(StepBackPath), "--ledger", inRecords(topLedgerPath))
	// StepTriggers reads the mechanical triggers off the ledger the round just
	// rebuilt, before the step-back seat runs: the breach test is the ledger's.
	triggersRead := ledgerTriggersRead(topLedgerPath)
	stepTriggers := wf.NewCompute[StepTriggers](d, func(c wf.Ctx) (ledgerTriggers, error) {
		return observedLedgerTriggers(c, triggersRead, c.Count(roastCodeRound)+1)
	}).Observes(triggersRead)
	// StepSelect: a round with no live Blocking or Should-fix code
	// entry skips the seat (step_skip.go); a round with one dispatches it.
	selectLedger := ledgerObservation()
	stepSelect := wf.NewCompute[StepSelect](d, func(c wf.Ctx) (stepSelection, error) {
		round := codeRoundBase(c) + c.Count(roastCodeRound)
		rep, err := readRoast(c)
		if err != nil || roastDegraded(rep) {
			return stepSelection{Round: round, Skip: stepSkipNone}, nil
		}
		l, err := knownLedger(c, selectLedger)
		if err != nil {
			return stepSelection{}, err
		}
		if l != nil {
			settled := settledMidLoop(c, *l)
			settled.requireObligation = requireObligation
			l = &settled
		}
		return selectStepBack(round, reportAboveNit(rep), l, OwnerCode), nil
	}).Observes(roastJSON, selectLedger, gateBeads, roastHead, progressRead.Format, progressRead.Sidecar, progressRead.View)
	capTest := wf.NewCompute[CapThrashTest](d, func(c wf.Ctx) (topCap, error) {
		if requireObligation && c.Count(stepBackValid) > 0 && c.Count(stepBackValid) == c.Count(stepBackWritten) &&
			observedProductDone(c, roundStepBack(c, stepAgent, stepBackSkipped, stepBackAgentWrites), readinessLedgerObs, productSpec, roastHead, OwnerCode) {
			return capProductDone, nil
		}
		if codeStep(c) == fixPark {
			return capSpent, nil
		}
		// Vision's rule, by the settled ledger. A ledger it cannot read or
		// parse is this state's failure (its retry, then the ledger exit),
		// never a local fix round.
		// findingsReadScript: a missing ledger is none, one that exists and
		// cannot be read is an error (receiptReadScript would make it empty).
		text, bad := findingsSource(wf.Observed(c, readinessLedgerObs))
		if bad != "" {
			return "", errors.New(bad)
		}
		l, err := Parse(text)
		if err != nil {
			return "", err
		}
		l.requireObligation = requireObligation
		if len(wf.ComputedOf(c, roundWork).Qualifying) == 0 && shouldFixRoundUsed(settledMidLoop(c, l)) {
			return capShouldFixDone, nil
		}
		done, last := codeSchedule(c)
		triggers := wf.ComputedOf(c, stepTriggers).in(c.Count(roastCodeRound) + 1)
		step := stepOutOf(roundStepBack(c, stepAgent, stepBackSkipped, stepBackAgentWrites), triggers, c.Count(stepBackWritten), c.Count(stepBackValid))
		k := capOf(step, c.Count(collectionGaps), fixDepthOf(c, depthP).StepBackAllowed(done, last))
		switch {
		case k == capLocal && routeBackStepping(c):
			return capLocalRouteBack, nil
		// Only a validated record is a step-back taken (4d4ff9ba post-cap):
		// a failed or rejected one falls back to local and spends nothing.
		case k == capLocal && c.Count(stepBackValid) > 0 && fixDepthOf(c, depthP).StepBackForced(done, last):
			return capLocalForced, nil
		}
		return k, nil
	})
	redesignGate := wf.NewGate[RedesignGate, topRedesign](d,
		"The step-back recommends a redesign cycle: take it, or fix locally?", redesigns, wf.PolicyAnswerable)
	scopeAgent := wf.NewAgent[ScopeAgent, ScopeFilterResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	// ScopeFilter applies the rules to the filter's typed result and the
	// step-back's typed clusters; no script and no markdown is read. The
	// step-back clusters count only when this round's record was accepted.
	scopeLedger := ledgerObservation()
	scope := wf.NewCompute[ScopeFilter](d, func(c wf.Ctx) (topScopeOut, error) {
		rep, err := readRoast(c)
		if err != nil {
			return topScopeOut{}, err
		}
		round := codeRoundBase(c) + c.Count(roastCodeRound)
		items := wf.ComputedOf(c, keys).Items
		var clusters []ScopeCluster
		if c.Count(stepBackValid) > 0 {
			clusters = ScopeClustersOf(roundStepBack(c, stepAgent, stepBackSkipped, stepBackAgentWrites), items)
		}
		l, err := observedLedger(c, scopeLedger)
		if err != nil {
			return topScopeOut{}, err
		}
		work := wf.ComputedOf(c, roundWork)
		l.requireObligation = requireObligation
		required := work.required(settledMidLoop(c, l), round)
		requiredKeys := shouldFixScopeKeys(required)
		if requireObligation {
			l.requireObligation = true
			rep = admittedRoastReport(rep, l)
		}
		out := ComputeScope(round, roastKeys(rep), resolveScopeFilter(wf.OutputOf(c, scopeAgent), items), clusters, requiredKeys...)
		// In a run's last fix rounds a Nit gets no fix bead, only a report
		// line (vision's rule after r4-sonnet). A row whose key resolves to a
		// Blocking or Should-fix code entry is that entry's, whatever the key
		// says (r2-terra: "[FYI] go.mod:1" on a Blocking entry): it stays.
		if done, _ := codeSchedule(c); fixDepthOf(c, depthP).Finishing(done + 1) {
			out = out.NitsReportOnly(func(key string) bool {
				if slices.Contains(requiredKeys, key) {
					return true
				}
				_, e, r := l.Resolve(OwnerCode, key)
				return r == Resolved && (e.Severity == SeverityBlocking || e.Severity == SeverityShouldFix)
			})
		}
		res := topScopeOut{Out: out, Lines: out.Lines(), Record: out.ScopeRecord()}
		next := scopeLedgerRows(l, round, out.Rows).RequireFixVerification(work.Compulsory)
		if next.Seq != l.Seq || len(work.Compulsory) != 0 {
			res.Ledger = &next
		}
		return res, nil
	}).Observes(roastJSON, scopeLedger, gateBeads, progressRead.Format, progressRead.Sidecar, progressRead.View, roastHead)
	punch := Invoke[PunchProject](d, topPunchScript)
	punchFile := punchFileRead(inRecords(PunchListPath))
	// The fix round's item source: the round's in-scope decisions minus the
	// deferred keys in the punch-list file, plus the open Should-fixes required
	// by the grant, including entries absent from this round's report.
	scopeItems := FixItemSource(func(c wf.Ctx) ([]topPunchItem, []string, error) {
		punched, err := wf.Observed(c, punchFile)
		if err != nil {
			return nil, nil, err
		}
		if punched.Exit != 0 {
			return nil, nil, fmt.Errorf("punch list unreadable: %s", strings.TrimSpace(punched.Stderr))
		}
		deferred, err := parsePunchList(punched.Stdout)
		if err != nil {
			return nil, nil, err
		}
		l, err := observedLedger(c, scopeLedger)
		if err != nil {
			return nil, nil, err
		}
		// A landed fix is settled first, so it is never filed again.
		l = settledMidLoop(c, l)
		l.requireObligation = requireObligation
		scopeOut := wf.ComputedOf(c, scope).Out
		work := wf.ComputedOf(c, roundWork)
		required := work.required(l, scopeOut.Round)
		requiredKeys := shouldFixScopeKeys(required)
		deferred = slices.DeleteFunc(deferred, func(key string) bool { return slices.Contains(requiredKeys, key) })
		requiredIDs := make(map[string]bool, len(required))
		for _, e := range required {
			requiredIDs[e.ID] = true
		}
		var items []topPunchItem
		hasItem := func(id string) bool {
			return slices.ContainsFunc(items, func(it topPunchItem) bool { return it.Entry == id })
		}
		for _, r := range scopeOut.Rows {
			if r.Disposition != "in-scope" || slices.Contains(deferred, r.Key) {
				continue
			}
			_, loc, _ := strings.Cut(r.Key, "] ")
			it := topPunchItem{Key: r.Key, Title: r.Key, Description: r.Reason, Location: loc}
			for _, li := range wf.ComputedOf(c, keys).Items {
				if li.Key == r.Key {
					it.Item = li.ID.String()
				}
			}
			// The row's entry, when exactly one code entry holds its key: FixLoop
			// files its bead with the entry line and records the attempt.
			_, e, res := l.Resolve(OwnerCode, r.Key)
			switch res {
			case Ambiguous:
				if work.Active {
					// Resolve an ambiguous row only through attested IDs. The
					// required entries sharing this key are filed by ID below.
					for _, id := range work.Qualifying {
						e, ok := l.Entry(id)
						if ok && e.Status == StatusOpen && slices.Contains(e.Keys, r.Key) && !hasItem(id) {
							items = append(items, topPunchItem{Key: r.Key, Title: e.Ref() + " [" + e.Severity + "] " + loc,
								Description: r.Reason, Location: loc, Entry: e.ID, Ref: e.Ref()})
						}
					}
					continue
				}
				if slices.Contains(requiredKeys, r.Key) {
					continue
				}
			case Unmatched:
				if work.Active && (strings.HasPrefix(r.Key, "[Blocking] ") || strings.HasPrefix(r.Key, "[Should-fix] ")) {
					continue
				}
			case Resolved:
				if work.Active && mustFixSeverity(e.Severity) &&
					(e.Status != StatusOpen || (!requiredIDs[e.ID] && !slices.ContainsFunc(work.Qualifying, e.is))) {
					continue
				}
				if (work.Active || requiredIDs[e.ID]) && hasItem(e.ID) {
					continue
				}
				it.Entry, it.Ref = e.ID, e.Ref()
				// The bead is titled with the entry's identity and severity: a
				// row may carry a key an earlier round reported at another
				// severity (r2-terra: "[FYI] go.mod:1" on a Blocking entry), and
				// two entries may share a location; the title keys the bead and
				// FixWire finds it by title, so it must be the entry's alone
				// (the shape of a route-back bead's "<id> [SEV] <anchor>").
				it.Title = e.Ref() + " [" + e.Severity + "] " + loc
			}
			items = append(items, it)
		}
		for _, e := range required {
			if hasItem(e.ID) {
				continue
			}
			key := e.ID
			if len(e.Keys) > 0 {
				key = e.Keys[0]
			}
			items = append(items, topPunchItem{Key: key, Title: fmt.Sprintf("%s [%s] %s", e.Ref(), e.Severity, e.Anchor),
				Description: WorkItems([]LedgerEntry{e}), Location: e.Anchor, Entry: e.ID, Ref: e.Ref()})
		}
		final := finalReviewPunchItems(l, items, deferred)
		final = slices.DeleteFunc(final, func(it topPunchItem) bool { return slices.Contains(work.Excluded, it.Entry) })
		items = append(items, final...)
		if scopeEnabled {
			for i := range items {
				if entry, ok := l.Entry(items[i].Entry); ok {
					items[i].ScopeWork = topScopeObservedFix(entry.Obligation, entry.Paths)
				}
			}
		}
		return items, deferred, nil
	})
	redesignCode = wf.NewSub[AmendDesign](d, redesignChild, func(c wf.Ctx) RedesignInput {
		return RedesignInput{
			Loop:                LoopCode,
			Round:               wf.ComputedOf(c, resume).DesignRoundBase + c.Count(roastDesignRound),
			RoundBase:           wf.ComputedOf(c, resume).DesignRoundBase,
			Cycle:               c.Count(redesignCyclesCode),
			EpicID:              epicOf(c),
			IntegrationWorktree: worktreeOf(c),
			Spec:                wf.RefOf(c, specArt),
			Findings:            wf.RefOf(c, ledgerArt),
			Run:                 wf.RefOf(c, rmFix),
			Options:             childOptions(c),
		}
	})
	regression = wf.NewSub[RegressionPass](d, codeChild, codeInput(func(wf.Ctx) string { return "regression" }))

	// S5.G. Base drift: the final SHA is gated on the base not having moved.
	drift := wf.NewCompute[FinalSHAGate](d, func(c wf.Ctx) (topDrift, error) {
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
	conflict := wf.NewAgent[ConflictAgent, topConflictOut](d).Dispatch(wf.ModelTier(wf.TierStandard)).GitAuthority(GitAuthorityFor())
	baseConflictReason := func(c wf.Ctx) string {
		out := wf.OutputOf(c, conflict)
		if out.Resolved != nil && !*out.Resolved {
			return strings.TrimSpace(out.Reason)
		}
		return ""
	}

	// ------------------------------------------------ S6: report
	sweep := SuiteStep[ReportSweep](d, reportSuite)
	sweepFix := wf.NewAgent[SweepFix, sweepFixSubmission](d).Dispatch(wf.ModelTier(wf.TierStandard)).GitAuthority(GitAuthorityFor())
	// A run that skips the code roast (or stalls before it) has no report and
	// never bound {mode} or {round}; the report's roast pointer is computed here.
	// The engine writes this run's status, with its predecessor chain, to
	// {records}/status.json on the step's success edge (wf.StatusSnapshot,
	// F4) before the Compute below reads it; the client never reads the
	// journal itself. The step stays the detached Command it was, now running
	// only true, so recorded runs adopt with its shape unchanged. A run
	// adopted mid-step can write the file twice, by the old detached writer
	// and again on this edge: both are this run's status, and the later,
	// more current one stands (accepted, F4). Its failure does not stall the
	// report: the gap line then says the context modes are unverified.
	statusSnapshot := shell.Command[ReportStatusSnapshot](d, shell.Run("true")).
		Key("status-snapshot", "{run}").Idempotent().Detached(5 * time.Minute)
	statusFile := shell.Observe(shell.Run("cat", inRecords(statusFileName)).In("{workdir}"))
	var sweepRead *wf.Compute[SweepMeasurementRead, sweepSuiteRead]
	// sweepReadOf is the journaled sweep read in its portable form
	// (portableSweepRead): an upgraded run's read accepted before reads were
	// portable compares with a fresh one.
	sweepReadOf := func(c wf.Ctx) sweepSuiteRead { return portableSweepRead(c, wf.ComputedOf(c, sweepRead)) }
	// reviewOf is the newest code invocation's typed final review (set once
	// the repair invocation is defined).
	var reviewOf func(c wf.Ctx) *FinalReview
	collectionFile := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "collection", inRecords(CollectionPath)).In("{workdir}"))
	deferralsFile := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "deferrals", inRecords(DeferralsPath)).In("{workdir}"))
	scopeRoundsFile := shell.Observe(shell.Run("bash", "-c", scopeRoundsScript, "scope-rounds", inRecords("")).In("{workdir}"))
	latestRoastFile := shell.Observe(shell.Run("bash", "-c", latestRoastScript, "latest-roast", inRecords("")).In("{workdir}"))
	finishBuildFile := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "finish-build", inRecords(FinishBuildPath)).In("{workdir}"))
	reportInputsValue := func(c wf.Ctx) (topReportInputs, error) {
		// An unreadable snapshot degrades to an explicit "unavailable" gap line.
		status, serr := wf.Observed(c, statusFile)
		if serr == nil && status.Exit != 0 {
			serr = fmt.Errorf("status.json exit %d", status.Exit)
		}
		out := topReportInputs{LastRoastReport: "none: no code roast ran", ContextGaps: contextGapsText(status.Stdout, serr),
			ContextSnapshot: serr == nil && strings.TrimSpace(status.Stdout) != ""}
		if serr == nil {
			out.Friction = frictionLines(status.Stdout)
		}
		// The round counter rises on the edge into RoastCode even when the skip
		// guard routes around it, so the roast's own result says whether one ran.
		// A round that degraded before its write names no report; the pointer
		// then falls back to the newest round that wrote one (RoundArg's pairs
		// are ROUND=PATH for every written round, newest last).
		roast := wf.ChildResult(c, roastCode)
		if roast.Verdict != "" && roast.Report.Path == "" {
			out.LastRoundUnwritten = true
			out.LastRoastReport = "none: no code roast round wrote a report"
		}
		if pairs := wf.ComputedOf(c, roundArg).Pairs; len(pairs) > 0 {
			_, path, _ := strings.Cut(pairs[len(pairs)-1], "=")
			out.LastRoastReport = inRecords(path)
			out.RoastResultPath = inRecords(roastReportJSONPathOf(path))
		}
		collection, err := wf.Observed(c, collectionFile)
		if err != nil {
			return out, err
		}
		deferrals, err := wf.Observed(c, deferralsFile)
		if err != nil {
			return out, err
		}
		rounds, err := wf.Observed(c, scopeRoundsFile)
		if err != nil {
			return out, err
		}
		latestRoast, err := wf.Observed(c, latestRoastFile)
		if err != nil {
			return out, err
		}
		review := reviewOf(c)
		if review == nil {
			review = &FinalReview{}
		}
		suite := sweepReadOf(c)
		green := SuiteGreenFrom(suite.Source)
		baseConflict := baseConflictReason(c)
		green.Pass = green.Pass && suite.Usable && baseConflict == ""
		parked, err := wf.Observed(c, parkedObs)
		if err != nil {
			return out, err
		}
		finishBuildFact, err := wf.Observed(c, finishBuildFile)
		if err != nil {
			return out, err
		}
		if parked.Exit != 0 {
			parked.Stdout = "unreadable"
		}
		// A ledger read that fails is not "no gap": the run is not ready,
		// with the reason.
		gaps, gapsErr := wf.Observed(c, promoLedgersObs)
		// The same holds for the findings ledger and its parked findings.
		findings, findingsBad := findingsSource(wf.Observed(c, readinessLedgerObs))
		coverage, coverageBad := readinessCoverage(c, taskCoverage)
		out.Readiness = ComputeReadiness(ReadinessSources{RequireObligation: requireObligation, Review: *review, Suite: green, Findings: findings, FindingsUnreadable: findingsBad,
			Collection: collection.Stdout, Deferrals: deferrals.Stdout, ScopeRounds: rounds.Stdout, LatestRoast: latestRoast.Stdout,
			RoastDegraded: roast.Verdict == Degraded, FinishFollows: true, Parked: parked.Stdout, FinishBuild: finishBuildFact.Stdout, Gaps: gaps.Stdout, GapsUnreadable: gapsUnreadable(gaps, gapsErr),
			Coverage: coverage, CoverageUnreadable: coverageBad})
		if baseConflict != "" {
			out.Readiness.ReadyReasons = append(out.Readiness.ReadyReasons, "base merge aborted: "+baseConflict)
			out.Readiness.Acceptance = ReviewAcceptance{State: AcceptancePending, Reason: "the base merge is unresolved"}
		}
		if scopeEnabled && c.Count(scopeStopped) > 0 {
			out.Readiness.Ready = false
			out.Readiness.ReadyReasons = append(out.Readiness.ReadyReasons, "scope grading held the candidate for hand-back")
		}
		if scopeEnabled && c.Count(scopeRepairPending) > 0 {
			if open := scopeRepairRecorded(c, scopeReplacementRecord).unverified(); len(open) > 0 {
				out.Readiness.Ready = false
				out.Readiness.ReadyReasons = append(out.Readiness.ReadyReasons, "scope replacement direct check not passed: "+strings.Join(open, ", "))
			}
		}
		if reviewOf(c) == nil {
			out.Readiness.Ready = false
			out.Readiness.ReadyReasons = append([]string{"no final review ran"}, out.Readiness.ReadyReasons...)
		}
		return out, nil
	}
	reportInputs := wf.NewCompute[ReportInputs](d, reportInputsValue)
	if scopeEnabled {
		reportInputs.Observes(scopeReplacementRecord)
	}
	reportInputs.Observes(statusFile, collectionFile, deferralsFile, scopeRoundsFile, latestRoastFile, parkedObs, finishBuildFile, promoLedgersObs, readinessLedgerObs, reviewCoverageRead, taskCoverage)
	report := Invoke[Report](d, ReportStatus, inRecords(RunMDPath), "--tip", "{tip}", "--predecessor", "{predecessor}")
	stalled := Invoke[ReportStalled](d, ReportStatusStalled, inRecords(RunMDPath), "--stalled", "report", "--predecessor", "{predecessor}")
	// The command boundary invokes the producer and retains its proof. Pure
	// computes below read only declared observations and journaled results.
	recordFile := shell.Observe(shell.Run("bash", "-c", readSweepRepairScript, "read-sweep-repair", inRecords("sweep-repair.json")).In("{workdir}"))
	prepareValue := func(c wf.Ctx) (sweepPreparation, error) {
		result, err := wf.Observed(c, recordFile)
		if err != nil {
			return sweepPreparation{}, err
		}
		var record sweepRepairRecord
		if err = json.Unmarshal([]byte(result.Stdout), &record); err != nil {
			return sweepPreparation{}, err
		}
		record = portableSweepRecordIn(c, record)
		return sweepPreparation{Record: record, Attempt: len(record.Measurements) + 1, Reuse: record.FinalGreen && len(record.Measurements) > 0 && record.Measurements[len(record.Measurements)-1].Status == "pass"}, nil
	}
	sweepPrepare := wf.NewCompute[SweepPrepare](d, prepareValue)
	sweepPrepare.Observes(recordFile)
	sweepPrepare.Retry(wf.Attempts(1, sweepPrepare.To(stalled.Cmd, "repair state unreadable")).OnClass(wf.Unavailable, sweepPrepare.To(stalled.Cmd, "repair state unavailable")).
		OnClass(wf.Blocked, sweepPrepare.To(stalled.Cmd, "unavailable sweep facts not written")))
	// The suite receipt is the one carrier of a measurement; the identity
	// observed now says whether it still describes the tree.
	receiptFile, identityNow := ObserveSuiteReceipt(), ObserveSuiteIdentity()
	measurementValue := func(c wf.Ctx) (sweepSuiteRead, error) {
		receipt, err := wf.Observed(c, receiptFile)
		if err != nil {
			return sweepSuiteRead{}, err
		}
		identity, err := wf.Observed(c, identityNow)
		if err != nil {
			return sweepSuiteRead{}, err
		}
		check := decodeSweepReceipt(receipt, identity)
		check.Receipt = runOutputRef(c, check.Receipt)
		// A preparation journaled before records were portable is converted,
		// so the reuse comparison and the appended history are one format.
		prep := wf.ComputedOf(c, sweepPrepare)
		prep.Record = portableSweepRecordIn(c, prep.Record)
		if !prep.Reuse {
			check.Usable = check.Usable && check.Receipt.Exit == check.Measurement.Exit && check.Receipt.Exit != 124 && check.Receipt.Exit != 125 && check.Receipt.Exit != 126 && check.Receipt.Exit != 127
		}
		check.Record = prep.Record
		if prep.Reuse {
			if len(check.Record.Measurements) == 0 || check.Measurement != check.Record.Measurements[len(check.Record.Measurements)-1] {
				check.Usable = false
			}
		} else {
			check.Record.Measurements = append(check.Record.Measurements, check.Measurement)
			check.Record.Receipts = append(check.Record.Receipts, check.Receipt)
		}
		return check, nil
	}
	sweepRead = wf.NewCompute[SweepMeasurementRead](d, measurementValue)
	sweepRead.Observes(receiptFile, identityNow)
	sweepRead.Retry(wf.Attempts(1, sweepRead.To(stalled.Cmd, "measurement unreadable")).OnClass(wf.Unavailable, sweepRead.To(stalled.Cmd, "measurement unavailable")).
		OnClass(wf.Blocked, sweepRead.To(stalled.Cmd, "measurement record not written: stalled")))
	diagnosisValue := func(c wf.Ctx) (topSweepFixOut, error) {
		receipt, err := wf.Observed(c, receiptFile)
		if err != nil {
			return topSweepFixOut{}, err
		}
		identity, err := wf.Observed(c, identityNow)
		if err != nil {
			return topSweepFixOut{}, err
		}
		check := decodeSweepReceipt(receipt, identity)
		prior := sweepReadOf(c)
		if !check.Usable || check.Measurement != prior.Measurement {
			return topSweepFixOut{}, nil
		}
		out := maskSweepDiagnosis(submittedSweepDiagnosis(wf.OutputOf(c, sweepFix)), rawSuiteRoots(receipt, identity)...)
		out.InvocationID = repairInvocation(prior.Record)
		return out, nil
	}
	diagnosis := wf.NewCompute[SweepDiagnosis](d, diagnosisValue)
	diagnosis.Observes(receiptFile, identityNow)
	diagnosis.Retry(wf.Attempts(1, diagnosis.To(stalled.Cmd, "repair evidence unreadable")).OnClass(wf.Unavailable, diagnosis.To(stalled.Cmd, "repair evidence unavailable")).
		OnClass(wf.Blocked, diagnosis.To(stalled.Cmd, "repair record not written: stalled").Ends(endsTrackerUnrepaired)))
	sweepProposal := func(c wf.Ctx) topSweepFixOut {
		return maskSweepDiagnosis(wf.ComputedOf(c, diagnosis), sweepReadRoots(wf.ComputedOf(c, sweepRead))...)
	}
	sweepEffective := sweepProposal
	repairBeadsValue := func(c wf.Ctx) (sweepRepairRecord, error) {
		prior := sweepReadOf(c).Record
		// A diagnosis journaled before diagnoses were masked is masked by the
		// roots its sweep read names.
		out := sweepEffective(c)
		record := diagnosedRepairRecord(prior, out)
		record.Pending = repairInvocation(prior)
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return record, err
		}
		for _, issue := range sweepRepairIssues(epicOf(c), record.Pending, repairGroups(prior, out), scopeEnabled) {
			id := beadIDByExactTitle(beads, issue.Title)
			if id == "" {
				return record, fmt.Errorf("filed sweep bead unresolved: %s", issue.Title)
			}
			record.BeadIDs = append(record.BeadIDs, id)
		}
		return record, nil
	}
	repairBeads := wf.NewCompute[SweepRepairBeads](d, repairBeadsValue)
	repairBeads.Observes(gateBeads)
	repairBeads.Retry(wf.Attempts(1, repairBeads.To(stalled.Cmd, "filed repair bead IDs unavailable")).OnClass(wf.Unavailable, repairBeads.To(stalled.Cmd, "repair tracker unavailable")).
		OnClass(wf.Blocked, repairBeads.To(stalled.Cmd, "sweep repair record not written: stalled")))
	repairCode := wf.NewSub[SweepRepairCode](d, codeChild, codeInput(func(c wf.Ctx) string { return repairInvocation(sweepReadOf(c).Record) }))
	// codeResultsLatestFirst is every super-code result of the run, the one that
	// ran last first: the report's review link and its final review Gates row
	// both read it, so a sweep repair that changes the verdict changes both.
	codeResultsLatestFirst = func(c wf.Ctx) []CodeResult {
		return []CodeResult{wf.ChildResult(c, repairCode), wf.ChildResult(c, regression), wf.ChildResult(c, reenter), wf.ChildResult(c, code)}
	}
	reviewOf = func(c wf.Ctx) *FinalReview {
		return latestReview(wf.ChildResult(c, repairCode), wf.ChildResult(c, regression), wf.ChildResult(c, reenter), wf.ChildResult(c, code))
	}
	repairCollect := InvokeCollectVerdict[SweepRepairCollect](d, "{reviewVerdict}", inRecords(RunMDPath), "--invocation", "{invocationId}", "--workspace", inRecords(PlanWorkspacePath), "--review", "{reviewArg}")
	repairIntent := shell.Command[SweepRepairIntent](d, shell.Run("node", "-e", sweepCollectionIntentScript, inRecords(RunMDPath), "{invocationId}", inRecords(PlanWorkspacePath), "{assets}/super-auto/scripts/collection-records.cjs", "{predecessor}")).Key("sweep-intent", "{run}", "{invocationId}").Idempotent()
	settledValue := func(c wf.Ctx) (sweepRepairRecord, error) {
		record := wf.ComputedOf(c, repairBeads)
		record.Invocations = append(record.Invocations, record.Pending)
		record.Pending = ""
		return record, nil
	}
	repairSettled := wf.NewCompute[SweepRepairSettled](d, settledValue)
	head := newReportHead[ReportHead](d)
	// ReportRender observes what changed ({base}..{tip}, run records and
	// evidence excluded), the closed beads of the epic and the computed
	// report-status line, then renders report.md and the handback. The edge out
	// of it writes report.md.
	recordsObs := shell.Observe(shell.Run("printf", "%s", wf.PathTemplate("{records}")).In("{workdir}"))
	statusLineObs := shell.Observe(shell.Run("bash", "{assets}/super-auto/scripts/report-status", inRecords(RunMDPath), "--tip", "{tip}", "--predecessor", "{predecessor}").In("{workdir}"))
	commitsObs, diffObs := reportCommitsObs(), reportDiffObs()
	roastResultObs := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "roast-result", "{roastResultPath}").In("{workdir}"))
	unresolvedCodeConflict := func(c wf.Ctx) string {
		for _, result := range codeResultsLatestFirst(c) {
			if result.Outcome == CodeConflictUnresolvedOutcome {
				return cmp.Or(result.ConflictSummary, "Requirement conflict needs direction before acceptance.")
			}
		}
		return ""
	}
	conflictHistory := conflictHistoryObservation()
	scopeHoldRead := runRecordRead()
	renderValue := func(c wf.Ctx) (topReportOut, error) {
		observe := func(o wf.Observation[shell.Result]) (string, error) {
			r, err := wf.Observed(c, o)
			if err == nil && r.Exit != 0 {
				err = fmt.Errorf("report observation exit %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
			}
			return r.Stdout, err
		}
		records, err := observe(recordsObs)
		if err != nil {
			return topReportOut{}, err
		}
		status, err := observe(statusLineObs)
		if err != nil {
			return topReportOut{}, err
		}
		commits, err := observe(commitsObs)
		if err != nil {
			return topReportOut{}, err
		}
		diff, err := wf.Observed(c, diffObs)
		if err != nil {
			return topReportOut{}, err
		}
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return topReportOut{}, err
		}
		roastResult, err := wf.Observed(c, roastResultObs)
		if err != nil {
			return topReportOut{}, err
		}
		records = strings.TrimSpace(records)
		inputs := wf.ComputedOf(c, reportInputs)
		roastPath := inputs.LastRoastReport
		if strings.HasPrefix(roastPath, "none:") {
			roastPath = ""
		}
		changes := ChangeFacts{Commits: parseChangeCommits(commits), ClosedBeads: closedBeads(beads), Records: reportPointers(records, c.Count(ledgerRebuilt) > 0)}
		changes.Files, changes.Areas = parseDiffNames(diff)
		sweepNow := sweepReadOf(c)
		gates := withFinalReviewGate(withBuildGate(reportGates(records, suiteGateResult(sweepNow.Measurement.Status, sweepNow.Receipt), inputs), c.Param(buildCommand)),
			codeResultsLatestFirst(c)...)
		in := ReportInput{StatusLine: strings.TrimSpace(firstLine(status)), Records: records, Review: inputs.Readiness,
			Gates: gates, Changes: changes, RoastReportPath: roastPath, Friction: inputs.Friction}
		if sweepReadOf(c).Measurement.Status != "" {
			in.SuiteReceiptPath = resolveRecords(records, SuiteReceiptPath)
		}
		reportLedger(c, &in)
		in.UnbriefedCapBlockers = capUnbriefedBlockers(in.Ledger, beads, epicOf(c))
		reportScope(c, &in)
		in.RequirementDecisions = verifiedConflictNotes(c, epicOf(c), conflictHistory)
		results := codeResultsLatestFirst(c)
		for _, r := range results {
			if r.Measurement != nil {
				in.SweepEvidencePath = sweepEvidencePath(records, strings.ReplaceAll(ProgressLedgerPath, "{epic}", epicOf(c)))
				break
			}
		}
		if reviewOf(c) == nil {
			in.Untested = append(in.Untested, "no final review ran; the branch's scope is unreviewed")
		} else {
			in.FinalReviewPath = latestReviewPath(results...)
		}
		if inputs.LastRoundUnwritten {
			line := "the last code roast round wrote no report; its findings are not listed"
			if roastPath != "" {
				line += " (the roast report pointer is the newest round that wrote one)"
			}
			in.Untested = append(in.Untested, line)
		}
		if roastPath != "" {
			if parsed, perr := parseRoastReportJSON(roastResult.Stdout); perr == nil {
				in.Roasts = []RoastReportResult{parsed}
				// Every round's confirmed findings and what the fix passes
				// settled; no fix pass follows the last roast unreviewed, so
				// only the punch list's deferrals are added.
				in.Disposition = wf.ChildResult(c, roastCode).Disposition.merge(
					FindingDisposition{Deferred: wf.ComputedOf(c, punchRead).DeferredKeys})
			} else {
				in.Untested = append(in.Untested, "the code roast's typed result is unreadable; its findings are not listed")
			}
		}
		var escalations []string
		codeResults := []CodeResult{wf.ChildResult(c, code), wf.ChildResult(c, reenter), wf.ChildResult(c, regression), wf.ChildResult(c, repairCode)}
		for _, r := range codeResults {
			for _, e := range r.Counts.Escalated {
				if !slices.Contains(escalations, e) {
					escalations = append(escalations, e)
				}
			}
		}
		if conflict := unresolvedCodeConflict(c); conflict != "" {
			escalations = append(escalations, conflict)
			in.Review.Ready = false
			in.Review.ReadyReasons = append(in.Review.ReadyReasons, "unresolved requirement conflict")
		}
		in.Escalations = escalations
		// Parked promotion findings: known issues the design set aside.
		if err := reportParkedPromotions(c, &in); err != nil {
			return topReportOut{}, err
		}
		if err := reportParkedBeads(c, &in); err != nil {
			return topReportOut{}, err
		}
		if held := heldTasks(codeResults...); len(held) > 0 {
			// An unreadable blocker list still prints the resume line, naming
			// how to find the beads.
			blockers, _ := wf.Observed(c, blockerBeads)
			in.Resume = heldResumeLine(EntrySuperAuto, held, blockers)
		}
		elsewhere, _ := wf.Observed(c, verifyElsewhere("{epicId}"))
		in.NotVerified = notVerifiedLines(elsewhere)
		if scopeEnabled && c.Count(scopeRepairPending) > 0 {
			// The replacement the run filed and went on with: verified, or
			// open with its reason (sw-cl86).
			if batch := scopeRepairRecorded(c, scopeReplacementRecord); len(batch.Replacements) > 0 {
				in.ScopeOpen = append(in.ScopeOpen, batch.handback())
			}
		}
		if scopeEnabled && c.Count(scopeStopped) > 0 {
			in.StatusLine = "status: stalled (scope grading)"
			note := "Scope grading held the candidate. See the scope receipts for the reviewed head and remaining IDs."
			if record, err := wf.Observed(c, scopeHoldRead); err == nil {
				if st, err := decodeRunState(record); err == nil {
					if text, ok := st.runField("scopeGrade"); ok && text != "" {
						note = text
					}
				}
			}
			in.Escalations = append(in.Escalations, note)
		}
		if conflict := baseConflictReason(c); conflict != "" {
			status, _ := strings.CutPrefix(in.StatusLine, "status: ")
			detail, _ := strings.CutPrefix(status, "not ready: ")
			in.StatusLine = "status: not ready: unresolved base merge"
			if detail != "" && detail != "clean" {
				in.StatusLine += ", " + detail
			}
			in.Resume = strings.TrimSpace("Resolve the base merge before continuing (" + conflict + ") " + in.Resume)
		}
		return topReportOut{Report: portableReportText(composeReport(in), records), Handback: portableReportText(composeHandback(in), records), Status: in.StatusLine}, nil
	}
	render := wf.NewCompute[ReportRender](d, renderValue)
	if scopeEnabled {
		render.Observes(scopeHoldRead, scopeReplacementRecord)
	}
	render.Observes(recordsObs, statusLineObs, commitsObs, diffObs, gateBeads, roastResultObs, statusFile, blockerBeads, reportLedgerObs, reportScopeObs, reportScopeGradeObs, verifyElsewhere("{epicId}"), promoLedgersObs, parkedObs, conflictHistory)
	// Rendering may add run artifacts, but may not silently change either tested
	// product input before the successful report. The fresh shared observation
	// journals its proof without mutating the captured measurement.
	reportPair := wf.NewCompute[ReportMeasurementGate](d, func(c wf.Ctx) (bool, error) {
		receipt, err := wf.Observed(c, receiptFile)
		if err != nil {
			return false, err
		}
		identity, err := wf.Observed(c, identityNow)
		if err != nil {
			return false, err
		}
		read := sweepReadOf(c)
		drafted := read.Measurement
		if !sweepReadGreen(read, c.Param(suiteCommand), wf.ComputedOf(c, sweepPrepare).Reuse) || drafted.Exit != 0 {
			// The report was drafted not ready (fix-loop-depth §8): it claims no
			// green pair, so there is none to invalidate.
			return true, nil
		}
		check := decodeSweepReceipt(receipt, identity)
		return check.Usable && check.Measurement.Status == "pass" && check.Measurement.Exit == 0 && check.Measurement == drafted, nil
	})
	reportPair.Observes(receiptFile, identityNow)
	reportPair.Retry(wf.Attempts(1, reportPair.To(stalled.Cmd, "report pair unreadable")).OnClass(wf.Unavailable, reportPair.To(stalled.Cmd, "report pair unavailable")))
	type ReportPairInvalidChecked struct{}
	invalidFacts := runRecordRead()
	invalidChecked := wf.NewCompute[ReportPairInvalidChecked](d, func(c wf.Ctx) (persisted, error) {
		if outcome := wf.EdgeOutcome(c); outcome.Failed() {
			return persisted{}, fmt.Errorf("persist report invalidation: %s", edgeError(outcome))
		}
		actual, err := wf.Observed(c, invalidFacts)
		if err != nil {
			return persisted{}, err
		}
		st, err := decodeRunState(actual)
		if err != nil {
			return persisted{}, fmt.Errorf("persist report invalidation: readback unavailable: %w", err)
		}
		if st.Marker {
			// The record holds each fact once by construction (the writer
			// replaces by name): only its value is checked.
			fix, _ := st.Record.field("sweepFix")
			if b := st.Record.CodeBuckets; b == nil || b.Sweep == nil || b.Sweep.Text != "INVALID measurement" {
				return persisted{}, fmt.Errorf("persist report invalidation: stale sweep")
			}
			if fix != "INVALID post-draft product pair; report blocked" {
				return persisted{}, fmt.Errorf("persist report invalidation: stale sweepFix")
			}
			return persisted{}, nil
		}
		buckets, sweeps, fixes := 0, 0, 0
		inside := false
		for _, line := range strings.Split(st.Legacy, "\n") {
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
					return persisted{}, fmt.Errorf("persist report invalidation: stale sweep")
				}
				sweeps++
			}
			if strings.HasPrefix(line, "sweepFix:") {
				if line != "sweepFix: INVALID post-draft product pair; report blocked" {
					return persisted{}, fmt.Errorf("persist report invalidation: stale sweepFix")
				}
				fixes++
			}
		}
		if buckets != 1 || sweeps != 1 || fixes != 1 {
			return persisted{}, fmt.Errorf("persist report invalidation: missing or duplicate facts")
		}
		return persisted{}, nil
	})
	invalidChecked.Observes(invalidFacts)
	// The tree moved under the drafted report: state the run cannot trust, so
	// this stays a stall (fix-loop-depth §8 keeps StopStalled for it).
	invalidChecked.ThenTo(stalled.Cmd, "report invalidation persisted")
	reportPairValid := wf.NewEnum(d, "report-pair-valid", true, false)
	wf.RouteValue(reportPair, reportPairValid,
		wf.On(true, reportPair.To(report.Cmd, "final report pair revalidated")),
		wf.On(false, reportPair.To(invalidChecked, "post-draft product pair changed").Ends(endsStalled).Optional().With(sweepFacts(SuiteMeasurement{Status: "invalid"}), topSetField("sweepFix", "INVALID post-draft product pair; report blocked"))),
	)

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
			Tip:          wf.ComputedOf(c, head).Tip,
			Review:       wf.ComputedOf(c, reportInputs).Readiness,
			Options:      childOptions(c),
		}
	})
	done := wf.NewTerminal[Done](d, wf.Success)
	baseConflictHandback := wf.NewTerminal[BaseConflictHandback](d, wf.Partial)
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)
	stopRestart := wf.NewTerminal[StopRestart](d, wf.Stopped)
	stopAsk := wf.NewTerminal[StopAsk](d, wf.Stopped)
	stopDesignReview := wf.NewTerminal[StopDesignReview](d, wf.Stopped)
	stopCapped := wf.NewTerminal[StopCappedBlocking](d, wf.Stopped)
	stopDesign := wf.NewTerminal[StopDesign](d, wf.Stopped)
	stopStalled := wf.NewTerminal[StopStalled](d, wf.Stalled)
	partialWhenNotReady(done, finish, render)
	yieldEpic(done, epicOf)
	yieldEpic(baseConflictHandback, epicOf)
	yieldEpic(stopHard, epicOf)
	yieldEpic(stopRestart, epicOf)
	yieldEpic(stopAsk, epicOf)
	yieldEpic(stopDesignReview, epicOf)
	yieldEpic(stopCapped, epicOf)
	yieldEpic(stopDesign, epicOf)
	yieldEpic(stopStalled, epicOf)
	invalidChecked.Retry(wf.Attempts(1, invalidChecked.To(stopStalled, "report invalidation verification failed")).OnClass(wf.Unavailable, invalidChecked.To(stopStalled, "report invalidation readback unavailable")))

	// Site 3 of the findings contract (spec I3): the code-roast fix-loop exit,
	// before FinalSHAGate. Every way out of the code roast loop passes it; its
	// fixer is FixLoop's ledger item source (through CodeRouteBack), budget
	// codeExitBudget: FixRoundCap + redesignCycles.code, and escalate-only after
	// a collection gap or a thrash. (The route-back closes a cycle through the
	// whole code-roast loop; the engine's hand-out depth is linear on cycles
	// since spw-7rj.)
	// CodeRouteBack is true when the route-back's fix round is a forced
	// step-back the round has not taken yet (fix-loop-depth §3, §4; review
	// round 1): it goes through the step-back like a round that did not
	// converge, and the step-back's local answer comes back to the route-back
	// items.
	// A round whose report result cannot be read files the route-back items
	// directly: its step-back would only degrade into the exit again.
	var codeExit LedgerExitStates
	disputePasses := d.Counter("codeDisputePasses")
	codeRepeatClosed := d.Counter("codeRepeatClosed")
	codeVerificationDone := d.Counter("codeVerificationDone")
	codeCollectionFailed := d.Counter("codeCollectionFailed")
	disputeReview := func(c wf.Ctx) bool { return wf.ComputedOf(c, codeExit.Check).Route == ledgerRouteDisputes }
	disputeFix := func(c wf.Ctx) bool {
		exit := wf.ComputedOf(c, codeExit.Check)
		return exit.DisputeFix && exit.DisputeRound == codeRoundBase(c)+c.Count(roastCodeRound)
	}
	disputeItems := func(c wf.Ctx) []topPunchItem {
		var items []topPunchItem
		exit := wf.ComputedOf(c, codeExit.Check)
		for _, id := range exit.Disputes {
			it := topPunchItem{Entry: id}
			if e, ok := exit.Ledger.Entry(id); ok {
				it.Entry, it.Ref = e.ID, e.Ref()
			}
			items = append(items, it)
		}
		return items
	}
	canRouteBack := func(c wf.Ctx) bool {
		thrash := wf.ComputedOf(c, capTest) == capThrash || wf.ChildResult(c, redesignCode).Outcome == Thrash
		stuck := roasted(c) && latestCode(c) != CodeDrainedOutcome
		return !reentryBlocked(c.Count(collectionGaps)) && !thrash && !stuck
	}
	codeWorkLedger := ledgerObservation()
	// The epic's beads: a fix bead Code closed unlanded carries its blocker's
	// cause, which the entry's work item names so the plan avoids it (r3-terra).
	codeWorkBeads := bd.ListByLabel("sp:{epicId}")
	codeWorkItems := wf.NewCompute[CodeFixWorkItems](d, func(c wf.Ctx) (string, error) {
		l, err := observedLedger(c, codeWorkLedger)
		if err != nil {
			return "", err
		}
		if disputeReview(c) {
			var entries []LedgerEntry
			for _, item := range disputeItems(c) {
				if e, ok := l.Entry(item.Entry); ok {
					entries = append(entries, e)
				}
			}
			return "## Fixer disputes to adjudicate\n\n" + WorkItems(entries), nil
		}
		beads, err := wf.Observed(c, codeWorkBeads)
		if err != nil {
			return "", err
		}
		causes := notLandedCauses(beads)
		var es []LedgerEntry
		for _, it := range fixLatest(c).Items {
			if e, ok := l.Entry(it.Entry); ok && it.Entry != "" {
				if nl, ok := causes[e.Ref()]; ok {
					// The rendered copy only: the ledger is not written here.
					e.Text = strings.TrimSpace(e.Text) + "\n\nAn earlier fix of this finding (" + nl.Bead + ") was not landed: " + nl.Cause +
						"\nPlan a change that avoids that cause and that this run can build."
				}
				es = append(es, e)
			}
		}
		return WorkItems(es), nil
	}).Observes(codeWorkLedger, codeWorkBeads)
	codeRouteBack := wf.NewCompute[CodeRouteBack](d, func(c wf.Ctx) (bool, error) {
		if disputeReview(c) || disputeFix(c) {
			return false, nil
		}
		if work := wf.ComputedOf(c, roundWork); work.Active && len(work.Qualifying) == 0 {
			return false, nil
		}
		done, last := codeSchedule(c)
		if !fixDepthOf(c, depthP).StepBackForced(done, last) || c.Count(stepBackWritten) > 0 {
			return false, nil
		}
		_, err := readRoast(c)
		return err == nil, nil
	}).Observes(roastJSON)
	codeExit = ledgerExit(d, LedgerExitInputs{
		RequireObligation: func(wf.Ctx) bool { return requireObligation },
		Owner:             OwnerCode,
		Site:              func(wf.Ctx) string { return "code-roast" },
		Budget: func(c wf.Ctx) int {
			return codeExitBudget(c.Count(collectionGaps), !canRouteBack(c), codeParked(c))
		},
		DisputeReview: codeRouteBack,
		TryDispute: func(c wf.Ctx) bool {
			return canRouteBack(c) && c.Count(disputePasses) < maxFixRounds
		},
		// With the schedule spent the open code findings are parked, never
		// offered to FindingDecision (fix-loop-depth §5), in every mode.
		Spent: func(c wf.Ctx) (int, bool) {
			return codeRoundBase(c) + c.Count(roastCodeRound), codeParked(c)
		},
		FixBatch: func(c wf.Ctx, l Ledger) *ledgerFixBatch {
			if c.Count(codeRepeatClosed) != 0 {
				return &ledgerFixBatch{Closed: true}
			}
			work := wf.ComputedOf(c, roundWork)
			if !work.Active {
				return nil
			}
			if !canRouteBack(c) {
				return &ledgerFixBatch{Closed: true}
			}
			if codeParked(c) {
				batch := &ledgerFixBatch{IDs: slices.Clone(work.Compulsory), Verify: work.Compulsory}
				if slices.ContainsFunc(lastRoundShouldFix(l), func(id string) bool { return slices.Contains(work.Qualifying, id) }) {
					batch.IDs = lastRoundGrace(l, "code-roast")
					batch.Grace = len(batch.IDs) > 0
					batch.IDs = append(batch.IDs, work.Compulsory...)
				}
				return batch
			}
			batch := append(slices.Clone(work.Qualifying), work.Compulsory...)
			return &ledgerFixBatch{IDs: batch, Verify: work.Compulsory}
		},
		Fixer: codeRouteBack, Onward: codeKeptAdmission(d, drift, stopRestart, epicOf), Restart: stopRestart,
		// Budget's ceiling: every route-back is a fix round of the schedule.
		FixerVisits: ptr(wf.Const(2 * maxFixRounds)),
		EpicBeads:   gateBeads, Head: git.RevParse("{integrationWorktree}", "HEAD"),
		Progress: &progressRead,
		Landed:   codeLanding(progressRead),
		// Main's rule (3) with vision's (a): a new Should-fix at exit gives
		// all open, unattempted Should-fixes one extra round per run chain.
		Grace:      func(_ wf.Ctx, l Ledger) []string { return lastRoundGrace(l, "code-roast") },
		Epic:       epicOf,
		Autonomous: wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true),
		Parked:     func(c wf.Ctx) bool { return wf.OptionsOf(c, opts).Autonomous },
	})

	// Propose, cross-check, then apply (fix-loop-depth §2; crosscheck.go): a
	// fix round whose items name code-ledger entries, the ledger exit's
	// route-backs included, is planned before its beads are filed.
	// CodeFixWorkItems writes the round's entries as work items;
	// CodeFixPropose plans one fix per entry and changes nothing;
	// CodeFixCrossCheck, a fresh reviewer, lists the planned fixes that would
	// reopen a finding the ledger holds fixed (applied) or dissolved
	// (deferred). No conflict files the beads with their planned change. A
	// conflict is an early step-back while the cycle has one (a redesign
	// there is the cycle's), else an impasse: the conflicting fixes leave the
	// plan and their findings are escalated at the ledger exit.
	// codeFixPlanEntered rises on the way into the plan and codeFixPlanned
	// with each plan proposed, so a plan is this round's only when the two
	// agree; codeFixImpassedAt is raised to codeFixPlanned by an impasse.
	codeFixPlanEntered := d.Counter("codeFixPlanEntered")
	codeFixPlanned := d.Counter("codeFixPlanned")
	codeFixImpassedAt := d.Counter("codeFixImpassedAt")
	// codeFixChecked is raised to codeFixPlanned when the plan's cross-check
	// returns: the bead says whether its plan was checked.
	codeFixChecked := d.Counter("codeFixChecked")
	// codeFixPlanRound is raised to roastCodeRound on the way into the plan:
	// a plan, and its impasse, are only the round's that entered it (5b
	// post-cap: a later direct round, whose items name no entry, reused an
	// earlier round's impasse ledger).
	codeFixPlanRound := d.Counter("codeFixPlanRound")
	// raiseTo is the increments that bring counter n up to v (a counter that
	// only rises: none when it is there already).
	raiseTo := func(c wf.Ctx, n wf.Counter, v int) []wf.Effect {
		var effs []wf.Effect
		for range max(0, v-c.Count(n)) {
			effs = append(effs, n.Inc())
		}
		return effs
	}
	codePropose := wf.NewAgent[CodeFixPropose, fixPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	codeCrossCheck := wf.NewAgent[CodeFixCrossCheck, crossCheckOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	codePlanLedger := ledgerObservation()
	codeConflictRoutes := wf.NewEnum(d, "code-fix-conflicts", conflictApply, conflictStepBack, conflictImpasse)
	var codeImpasse *wf.Compute[CodeFixImpasse, fixImpasseOut]
	codeConflicts := wf.NewCompute[CodeFixConflicts](d, func(c wf.Ctx) (conflictRoute, error) {
		cur := wf.OutputOf(c, codeCrossCheck).Conflicts
		if len(cur) == 0 {
			return conflictApply, nil
		}
		if work := wf.ComputedOf(c, roundWork); work.Active && len(work.Qualifying) == 0 {
			return conflictImpasse, nil
		}
		// A qualifying repeat is an impasse before any step-back is
		// considered (7da97693 review).
		prev := wf.ComputedOf(c, codeImpasse)
		if _, last := codeSchedule(c); len(impasseRepeats(cur, prev.Refused, prev.Round, codeRoundBase(c)+c.Count(roastCodeRound), last > 0)) > 0 {
			return conflictImpasse, nil
		}
		// An early step-back counts as the cycle's (codeStepBackCycle), so it
		// is taken only while the cycle has one left; otherwise an impasse.
		if done, last := codeSchedule(c); fixDepthOf(c, depthP).StepBackAllowed(done, last) {
			return conflictStepBack, nil
		}
		return conflictImpasse, nil
	})
	codeImpasseLedger := ledgerObservation()
	codeImpasse = wf.NewCompute[CodeFixImpasse](d, func(c wf.Ctx) (fixImpasseOut, error) {
		// The round's ledger as FileFixBeads will write it: the own round's
		// copy with its attempts, else (a route-back, whose attempts the exit
		// wrote) the ledger as read.
		var l Ledger
		if p := fixLatest(c).Ledger; p != nil {
			l = *p
		} else {
			var err error
			if l, err = observedLedger(c, codeImpasseLedger); err != nil {
				return fixImpasseOut{}, err
			}
		}
		// Only the same refusal in consecutive rounds after a step-back is
		// an impasse (fix-loop-depth §5); the rest is set aside this round.
		cur := wf.OutputOf(c, codeCrossCheck).Conflicts
		prev := wf.ComputedOf(c, codeImpasse)
		round := codeRoundBase(c) + c.Count(roastCodeRound)
		_, last := codeSchedule(c)
		esc, aside := impasseSplit(cur, prev.Refused, prev.Round, round, last > 0)
		l, plan := fixImpasse(l, wf.OutputOf(c, codePropose), esc)
		return fixImpasseOut{Ledger: l, Plan: dropFixes(plan, aside), Round: round, Refused: cur}, nil
	}).Observes(codeImpasseLedger)
	codeConflictSB := wf.NewAgent[CodeConflictStepBack, StepBackResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	codeConflictCheck := Invoke[CodeConflictStepCheck](d, StepBackCheck,
		"--step-back", inRecords(StepBackPath), "--ledger", inRecords(topLedgerPath))
	codeConflictBranch := wf.NewCompute[CodeConflictBranch](d, func(c wf.Ctx) (stepBranchKind, error) {
		r := wf.OutputOf(c, codeConflictSB)
		if requireObligation && observedProductDone(c, r, readinessLedgerObs, productSpec, roastHead, OwnerCode) {
			return branchProductDone, nil
		}
		if r.Decision == "redesign" {
			return branchRedesign, nil
		}
		return branchLocal, nil
	}).Observes(readinessLedgerObs, roastHead, productSpec)
	// A plan is the round's when codeFixPlanned was raised to this round's
	// codeFixPlanEntered; the impasse and the cross-check are the plan's when
	// their counters were raised to it (5b review round 1: one failed proposal
	// left every later plan unbound).
	codePlanned := func(c wf.Ctx) (fixPlan, *Ledger, bool, bool) {
		if disputeFix(c) {
			// The proposal gave the judge a candidate. The fixer receives the
			// actual decision, including any caveat about the proposed change.
			return fixPlan{}, nil, false, false
		}
		entered, planned := c.Count(codeFixPlanEntered), c.Count(codeFixPlanned)
		if entered == 0 || planned != entered || c.Count(codeFixPlanRound) != c.Count(roastCodeRound) {
			return fixPlan{}, nil, false, false // no plan this round, or its proposal failed
		}
		checked := c.Count(codeFixChecked) == planned
		if c.Count(codeFixImpassedAt) == planned {
			o := wf.ComputedOf(c, codeImpasse)
			return o.Plan, &o.Ledger, checked, true
		}
		return wf.OutputOf(c, codePropose), nil, checked, true
	}

	// The fix round's shared core (S5.4 and the re-entry). The exits of
	// ReenterCode are routed below.
	var scopedFix *fixScopeGate
	if scopeEnabled {
		scopedFix = &fixScopeGate{Child: gradeChild, Graph: scopeGraph, Head: roastHead, Spec: scopeSpec, Patch: scopePatch, Stop: statusSnapshot, Stopped: scopeStopped, Pending: scopeRepairPending, Record: scopeReplacementRecord, Producer: codePropose}
	}
	fixLoop := FixLoop(d, FixLoopInputs{
		Scope:             scopedFix,
		RequireObligation: graphObligation,
		Round:             roastCodeRound,
		RoundBase:         codeRoundBase,
		Epic:              epicOf,
		EpicTemplate:      "{epicId}",
		Code:              codeChild,
		CodeInput:         codeInput,
		Restart:           stopRestart,
		NoWork:            codeExit.Check,
		NoWorkEffects:     []wf.Effect{topSetField("roastCodeExit", "no-in-scope")},
		Items:             scopeItems,
		Observes:          []wf.Reader{punchFile, gateBeads, roastHead, progressRead.Format, progressRead.Sidecar, progressRead.View},
		EpicBeads:         gateBeads,
		TitleFormat:       topFixTitleFormat,
		LedgerSite:        "code-roast",
		RouteBack:         func(c wf.Ctx) []string { return wf.ComputedOf(c, codeExit.Check).RouteBack },
		Plan:              codeWorkItems,
		Preplanned:        disputeFix,
		Planned:           codePlanned,
	})
	routeBackStep := codeRouteBack.To(keys, "route-back at a forced step-back round: step back first")
	wf.Measure(codeRouteBack, "An adjudication handles the pending batch before returning here. A fix route either consumes an ordinary scheduled round or uses one of the bounded adjudicated fix passes.")
	codeRouteBack.Retry(wf.Attempts(1, codeRouteBack.To(fixLoop.LedgerItems, "report result unreadable: the fix loop")).
		OnClass(wf.Unavailable, codeRouteBack.To(fixLoop.LedgerItems, "report result unavailable: the fix loop")))
	toRouteBackItems := codeRouteBack.To(fixLoop.LedgerItems, "route-back: the fix loop")
	toDisputeReview := codeRouteBack.To(codeWorkItems, "plan candidate fixes for the disputed findings")
	toAdjudicatedFix := toRouteBackItems.With(disputePasses.Inc())
	wf.RouteValue(codeRouteBack, landed,
		wf.OnRoute(false, func(c wf.Ctx) wf.Edge[CodeRouteBack] {
			if disputeReview(c) {
				return toDisputeReview
			}
			if disputeFix(c) {
				return toAdjudicatedFix
			}
			return toRouteBackItems
		}, toRouteBackItems, toAdjudicatedFix, toDisputeReview),
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[CodeRouteBack] {
			var incs []wf.Effect
			for range max(0, c.Count(roastCodeRound)-c.Count(codeRouteBackStepRound)) {
				incs = append(incs, codeRouteBackStepRound.Inc())
			}
			return routeBackStep.With(incs...)
		}, routeBackStep, routeBackStep.With(codeRouteBackStepRound.Inc())))

	punchRead, fixBeads, fixWire, reenter := fixLoop.PunchItems, fixLoop.FileFixBeads, fixLoop.FixWire, fixLoop.ReenterCode
	fixLatest = fixLoop.Latest

	var verification *wf.Sub[CodeVerifyBlockingFixes, FixVerificationInput, FixVerificationResult]
	var afterFix *wf.Compute[CodeAfterFix, codeAfterFixOut]
	afterFix = wf.NewCompute[CodeAfterFix](d, func(c wf.Ctx) (codeAfterFixOut, error) {
		l, err := observedLedger(c, roastLedgerRead)
		if err != nil {
			return codeAfterFixOut{}, err
		}
		beads, err := wf.Observed(c, gateBeads)
		if err != nil {
			return codeAfterFixOut{}, err
		}
		head, err := wf.Observed(c, roastHead)
		if err != nil {
			return codeAfterFixOut{}, err
		}
		work := wf.ComputedOf(c, roundWork)
		merged, err := mergedTasks(c, progressRead)
		if err != nil {
			return codeAfterFixOut{}, err
		}
		previous := wf.ComputedOf(c, afterFix)
		verificationCount := c.Count(codeVerificationDone)
		received := previous.Round == work.Round && previous.VerificationCount < verificationCount
		verificationClosed := received || (previous.Round == work.Round && previous.VerificationClosed)
		if received {
			l = l.RecordFixVerification(wf.ChildResult(c, verification).Receipts)
		}
		landings := collectedLandings(c).Landings
		redesign := redesignSince(c, work)
		scope := extendCodeRoastScope(wf.ComputedOf(c, roastCycle), work.Head, redesign, landings)
		l, items := reviewCodeRoundFixes(l, work, beads, merged, landings, head, scope.Cycle.Base, !verificationClosed)
		l = settledCode(l, beads, merged, head)
		continued := c.Count(codeRepeatClosed) == 0 && latestCode(c) == CodeDrainedOutcome && c.Count(collectionGaps) == 0 &&
			c.Count(codeCollectionFailed) == 0 && (!codeParked(c) || wf.ComputedOf(c, codeExit.Check).Grace) &&
			slices.ContainsFunc(work.Qualifying, func(id string) bool {
				if redesign.Outcome == Applied && redesign.Head != "" {
					return true
				}
				e, ok := l.Entry(id)
				if !ok {
					return false
				}
				_, ok = latestFixLanded(e, beads, merged)
				return ok
			})
		return codeAfterFixOut{Ledger: l, Verification: scope.verification(items, head), Continue: continued, Round: work.Round,
			VerificationCount: verificationCount, VerificationClosed: verificationClosed}, nil
	}).Observes(roastLedgerRead, gateBeads, progressRead.Format, progressRead.Sidecar, progressRead.View, roastHead)
	verification = wf.NewSub[CodeVerifyBlockingFixes](d, FixVerification(), func(c wf.Ctx) FixVerificationInput {
		return wf.ComputedOf(c, afterFix).Verification
	})

	// The plan's routes (fix-loop-depth §2). Every failure of the plan's own
	// agents applies the round's items as they are, with a degraded note: the
	// plan never stops the run.
	fileBeads := fixLoop.FileFixBeads
	disputeSequence := func(c wf.Ctx) string { return strconv.Itoa(wf.ComputedOf(c, codeExit.Check).Ledger.Seq) }
	codeWorkItemsFile := func(text string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("code-fix-work-items", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixWorkItemsPath), text)
	}
	toPropose := codeWorkItems.To(codePropose, "work items written: plan the fixes").With(codeFixPlanEntered.Inc())
	enteredThisRound := func(c wf.Ctx) []wf.Effect { return raiseTo(c, codeFixPlanRound, c.Count(roastCodeRound)) }
	codeWorkItems.Route(func(text string, c wf.Ctx) wf.Edge[CodeFixWorkItems] {
		if disputeReview(c) {
			return toPropose.With(coverageFileEffect(wf.KeyOf("code-fix-dispute-items", disputeSequence(c)), inRecords(codeFixWorkItemsPath), text))
		}
		return toPropose.With(append([]wf.Effect{codeWorkItemsFile(text)}, enteredThisRound(c)...)...)
	}, toPropose.With(codeWorkItemsFile("{items}"), codeFixPlanRound.Inc()))
	codeArtifact := wf.Bound("ARTIFACT", inWorktree(SpecPath)+", branch "+topSkillBranchPrefix+"{slug} against base {base} (review with git diff {base}...) and epic {epicId}")
	unplannedNote := coverageFileEffect(wf.KeyWith("code-fix-plan-off", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixPlanOffPath),
		"- [degraded] a code fix round's plan could not be proposed, so that round's fix tasks were filed unplanned and unchecked\n")
	type CodeFixUnavailable struct{}
	codeFixUnavailable := wf.NewCompute[CodeFixUnavailable](d, func(c wf.Ctx) (Ledger, error) {
		if !disputeReview(c) {
			return Ledger{}, nil
		}
		l, err := observedLedger(c, codePlanLedger)
		if err != nil {
			return Ledger{}, err
		}
		return l.parkFixerDisputes(wf.ComputedOf(c, codeExit.Check).Disputes), nil
	}).Observes(codePlanLedger)
	codeWorkItems.Retry(wf.Attempts(1, codeWorkItems.To(codeFixUnavailable, "work items unreadable: select fallback").With(codeFixPlanEntered.Inc())).
		OnClass(wf.Blocked, codeWorkItems.To(codeFixUnavailable, "work items not written: select fallback").With(codeFixPlanEntered.Inc())))
	codePropose.Spec(tieredPromptFile(stateOf(d, "CodeFixPropose"), SkillPrompt("super-auto/code-fix-propose-prompt.md"), runBriefInput(briefFixer),
		codeArtifact, wf.Bound("WORK_ITEMS_PATH", inRecords(codeFixWorkItemsPath)), wf.Bound("LEDGER_PATH", inRecords(FindingsPath)),
		wf.Bound("STEP_BACK_PATH", inRecords(StepBackPath)), wf.Bound("RECORDS_PATH", inRecords(""))),
		wf.Attempts(2, codePropose.To(codeFixUnavailable, "plan unavailable: select fallback")).
			OnClass(wf.Blocked, codePropose.To(codeFixUnavailable, "plan blocked: select fallback")),
		wf.Checkf("fix plan", func(p fixPlan, c wf.Ctx) error {
			if err := checkFixPlan(p); err != nil {
				return err
			}
			if disputeReview(c) {
				return planCoversItems(p, disputeItems(c))
			}
			return planCoversItems(p, fixLatest(c).Items)
		}).
			Accepts(fixPlan{Fixes: []plannedFix{}}).
			Refuses(fixPlan{Fixes: []plannedFix{}}, "the plan has no fix for work item 0000000000a1: plan one fix for every work item in the work items file",
				wf.ExampleComputedOf(punchRead, topFixBeads{Items: []topPunchItem{{Entry: "0000000000a1"}}})).
			Refuses(fixPlan{Fixes: []plannedFix{{Entry: "0000000000a1"}}}, "fix for 0000000000a1 states no change"))
	codePlanFile := func(p fixPlan) wf.Effect {
		b, _ := json.Marshal(p)
		return coverageFileEffect(wf.KeyWith("code-fix-plan", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixPlanPath), string(b))
	}
	codePlanDeclared := coverageFileEffect(wf.KeyWith("code-fix-plan", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixPlanPath), "{plan}")
	codeProposed := codePropose.To(codeCrossCheck, "plan written: cross-check it")
	codePropose.Route(func(p fixPlan, c wf.Ctx) wf.Edge[CodeFixPropose] {
		if disputeReview(c) {
			b, _ := json.Marshal(p)
			return codeProposed.With(coverageFileEffect(wf.KeyOf("code-fix-dispute-plan", disputeSequence(c)), inRecords(codeFixPlanPath), string(b)))
		}
		return codeProposed.With(append([]wf.Effect{codePlanFile(p)}, raiseTo(c, codeFixPlanned, c.Count(codeFixPlanEntered))...)...)
	}, codeProposed.With(codePlanDeclared, codeFixPlanned.Inc()))

	// A cross-check that fails is recorded as unavailable and the plan
	// applies; it never stops the run.
	uncheckedNote := coverageFileEffect(wf.KeyWith("code-fix-cross-check-off", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeCrossCheckOffPath),
		"- [degraded] a code fix round's plan cross-check was unavailable, so that round's plan was applied unchecked\n")
	unplanned := codeFixUnavailable.To(fileBeads, "file the items unplanned").With(unplannedNote)
	unchecked := codeFixUnavailable.To(fileBeads, "apply the plan unchecked").With(uncheckedNote)
	unanswered := codeFixUnavailable.To(codeExit.Check, "retain unanswered fixer disputes")
	codeFixUnavailable.Route(func(l Ledger, c wf.Ctx) wf.Edge[CodeFixUnavailable] {
		if disputeReview(c) {
			return unanswered.With(ledgerExitWrite("code-dispute-unavailable", l))
		}
		if c.Count(codeFixPlanned) == c.Count(codeFixPlanEntered) {
			return unchecked
		}
		return unplanned
	}, unanswered.With(ledgerExitWrite("code-dispute-unavailable", NewLedger())), unchecked, unplanned)
	codeFixUnavailable.Retry(wf.Attempts(1, codeFixUnavailable.To(stopRestart, "dispute fallback could not be recorded")).
		OnClass(wf.Unavailable, codeFixUnavailable.To(stopRestart, "dispute fallback ledger unavailable")).
		OnClass(wf.Blocked, codeFixUnavailable.To(stopRestart, "dispute fallback write failed")))
	wf.Measure(codeFixUnavailable, "Fallback records the pending batch as parked before returning to LedgerCheck, so the count of pending disputes strictly falls.")
	codeCrossCheck.Spec(tieredPromptFile(stateOf(d, "CodeFixCrossCheck"), SkillPrompt("super-auto/code-fix-cross-check-prompt.md"),
		codeArtifact, wf.Bound("PLAN_PATH", inRecords(codeFixPlanPath)), wf.Bound("LEDGER_PATH", inRecords(FindingsPath)),
		wf.Bound("PREVIOUS_REFUSALS_PATH", inRecords(codeFixRefusalsPath)), wf.Bound("WORK_ITEMS_PATH", inRecords(codeFixWorkItemsPath))),
		wf.Attempts(2, codeCrossCheck.To(codeFixUnavailable, "cross-check unavailable: select fallback")).
			OnClass(wf.Blocked, codeCrossCheck.To(codeFixUnavailable, "cross-check blocked: select fallback")),
		wf.Checkf("cross-check", func(o crossCheckOut, c wf.Ctx) error {
			if disputeReview(c) {
				if len(o.Conflicts) > 0 {
					return fmt.Errorf("dispute cross-check records its judgment in disputes")
				}
				request := wf.ComputedOf(c, codeExit.Check)
				return checkFixDisputeVerdicts(o.Disputes, request.Disputes, request.Ledger)
			}
			if len(o.Disputes) > 0 {
				return fmt.Errorf("this round did not request dispute judgments")
			}
			if err := checkCrossCheck(o, wf.OutputOf(c, codePropose)); err != nil {
				return err
			}
			l, err := observedLedger(c, codePlanLedger)
			if err != nil {
				return nil
			}
			return conflictsAgainst(o, l)
		}).Observes(codePlanLedger).
			Accepts(crossCheckOut{Conflicts: []planConflict{}}, wf.ExampleOutputOf(codePropose, fixPlan{Fixes: []plannedFix{}}), wf.ExampleObserved(codePlanLedger, shell.Result{Stdout: ""})).
			Refuses(crossCheckOut{Conflicts: []planConflict{{Fix: "x", Reopens: "y", Reason: "z"}}}, `conflict 1 names fix "x", which the plan does not hold`, wf.ExampleOutputOf(codePropose, fixPlan{Fixes: []plannedFix{}}), wf.ExampleObserved(codePlanLedger, shell.Result{Stdout: ""})))
	type CodeDisputesSettled struct{}
	disputesSettled := wf.NewCompute[CodeDisputesSettled](d, func(c wf.Ctx) (Ledger, error) {
		l, err := observedLedger(c, codePlanLedger)
		if err != nil {
			return Ledger{}, err
		}
		return l.decideFixerDisputes(wf.OutputOf(c, codeCrossCheck).Disputes), nil
	}).Observes(codePlanLedger)
	disputesSettled.Retry(wf.Attempts(1, disputesSettled.To(stopRestart, "dispute decisions could not be recorded")).
		OnClass(wf.Unavailable, disputesSettled.To(stopRestart, "dispute ledger unavailable")).
		OnClass(wf.Blocked, disputesSettled.To(stopRestart, "dispute ledger write failed")))
	disputeExit := disputesSettled.To(codeExit.Check, "dispute decisions recorded")
	disputesSettled.Route(func(l Ledger, _ wf.Ctx) wf.Edge[CodeDisputesSettled] {
		return disputeExit.With(ledgerExitWrite("code-dispute", l))
	}, disputeExit.With(ledgerExitWrite("code-dispute", NewLedger())))
	wf.Measure(disputesSettled, "The number of undispatched task-fix disputes strictly decreases: LedgerCheck records the whole requested set before entering the propose/cross-check path, and the path adds no task findings.")
	checkedDisputes := codeCrossCheck.To(disputesSettled, "fixer disputes cross-checked")
	codeChecked := codeCrossCheck.To(codeConflicts, "plan cross-checked")
	codeCrossCheck.Route(func(_ crossCheckOut, c wf.Ctx) wf.Edge[CodeFixCrossCheck] {
		if disputeReview(c) {
			return checkedDisputes
		}
		return codeChecked.With(raiseTo(c, codeFixChecked, c.Count(codeFixPlanned))...)
	}, codeChecked.With(codeFixChecked.Inc()), checkedDisputes)

	codeConflictsFile := func(c wf.Ctx) wf.Effect {
		return coverageFileEffect(wf.KeyWith("code-fix-conflicts", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixConflictsPath), renderConflicts(wf.OutputOf(c, codeCrossCheck).Conflicts))
	}
	toCodeConflictSB := codeConflicts.To(codeConflictSB, "conflicts: an early step-back (the cycle's)")
	codeConflicts.Retry(wf.Attempts(1, codeConflicts.To(codeImpasse, "conflicts unreadable: an impasse")).
		OnClass(wf.Blocked, codeConflicts.To(codeImpasse, "conflicts file not written: an impasse")))
	wf.RouteValue(codeConflicts, codeConflictRoutes,
		wf.On(conflictApply, codeConflicts.To(fileBeads, "no conflicts: apply the plan")),
		wf.OnRoute(conflictStepBack, func(c wf.Ctx) wf.Edge[CodeFixConflicts] { return toCodeConflictSB.With(codeConflictsFile(c)) },
			toCodeConflictSB.With(coverageFileEffect(wf.KeyWith("code-fix-conflicts", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixConflictsPath), "{conflicts}"))),
		wf.On(conflictImpasse, codeConflicts.To(codeImpasse, "conflicts with no step-back left: an impasse")))

	// IMPASSE: the conflicting fixes leave the plan and their findings are
	// escalated "conflicts with <entry>: <reason>"; FileFixBeads writes the
	// ledger with the round's beads (Planned), and the ledger exit offers them
	// for a decision (set aside in an autonomous run).
	codeImpasseBase := codeImpasse.To(fileBeads, "impasse: conflicting fixes escalated, the rest applies")
	codeImpasse.Retry(wf.Attempts(1, codeImpasse.To(fileBeads, "impasse failed: ledger unreadable, apply the plan")).
		OnClass(wf.Blocked, codeImpasse.To(stopRestart, "plan write failed: make the run's records dir writable, then resume").Ends(endsEnvironment)))
	codeImpasse.Route(func(o fixImpasseOut, c wf.Ctx) wf.Edge[CodeFixImpasse] {
		refusals := coverageFileEffect(wf.KeyWith("code-fix-refusals", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixRefusalsPath), renderRefusals(o.Round, o.Refused))
		return codeImpasseBase.With(append([]wf.Effect{codePlanFile(o.Plan), refusals}, raiseTo(c, codeFixImpassedAt, c.Count(codeFixPlanned))...)...)
	}, codeImpasseBase.With(codePlanDeclared, coverageFileEffect(wf.KeyWith("code-fix-refusals", wf.Template("{slug}"), wf.Template("{round}")), inRecords(codeFixRefusalsPath), "{refusals}"), codeFixImpassedAt.Inc()))

	// THE EARLY STEP-BACK: the step-back prompt with the conflicts; a valid
	// redesign is the cycle's step-back (codeStepBackCycle rises to it),
	// anything else an impasse.
	codeConflictWritten := codeConflictSB.To(codeConflictCheck.Cmd, "conflict step-back written")
	codeConflictSB.Route(func(r StepBackResult, _ wf.Ctx) wf.Edge[CodeConflictStepBack] {
		return codeConflictWritten.With(coverageFileEffect(wf.KeyWith("code-conflict-step-back-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(StepBackPath), renderStepBack(r)))
	}, codeConflictWritten.With(coverageFileEffect(wf.KeyWith("code-conflict-step-back-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(StepBackPath), "{record}")))
	codeConflictCheck.Route(
		wf.On(StepBackOK, codeConflictCheck.To(codeConflictBranch, "conflict step-back valid")),
		wf.On(StepBackRejected, codeConflictCheck.To(codeImpasse, "conflict step-back rejected: an impasse")),
		wf.On(StepBackBadInput, codeConflictCheck.To(codeImpasse, "conflict step-back check bad invocation: an impasse")),
	)
	wf.Measure(codeConflictBranch, "N - codeStepBackCycle: CodeConflictBranch reaches AmendDesign only through CodeFixConflicts' step-back route, taken while StepBackAllowed (the cycle of the round about to run is above codeStepBackCycle and at most N), and that edge raises codeStepBackCycle to it")
	codeConflictLocal := codeConflictBranch.To(codeImpasse, "no design change: an impasse")
	codeConflictBranch.Retry(wf.Attempts(1, codeConflictLocal).OnClass(wf.Unavailable, codeConflictLocal))
	codeConflictRedesign := codeConflictBranch.To(redesignCode, "redesign: the cycle's step-back").Optional().With(redesignCyclesCode.Inc(),
		treeDumpEffect(wf.KeyOf("tree-dump", "amend-code", "{epicId}", "{round}"), "{epicId}"))
	codeConflictBranch.RouteCases(wf.Cases(func(b stepBranchKind) stepBranchKind { return b }, wf.NewEnum(d, "code-conflict-redesign", branchRedesign, branchLocal, branchProductDone),
		wf.On(branchProductDone, codeConflictBranch.To(codeExit.Check, "requested product demonstrated during conflict review").Optional().With(topSetField("roastCodeExit", "product-done"), topSetField("productDone", "acceptance recorded in the step-back receipt"))),
		wf.OnRoute(branchRedesign, func(c wf.Ctx) wf.Edge[CodeConflictBranch] {
			done, _ := codeSchedule(c)
			var incs []wf.Effect
			for range max(0, cycleOf(done+1)-c.Count(codeStepBackCycle)) {
				incs = append(incs, codeStepBackCycle.Inc())
			}
			return codeConflictRedesign.With(incs...)
		}, codeConflictRedesign, codeConflictRedesign.With(codeStepBackCycle.Inc())),
		// A step-back that found no design change still was the cycle's
		// (5b review round 1): codeStepBackCycle rises to it.
		wf.OnRoute(branchLocal, func(c wf.Ctx) wf.Edge[CodeConflictBranch] {
			done, _ := codeSchedule(c)
			return codeConflictLocal.With(raiseTo(c, codeStepBackCycle, cycleOf(done+1))...)
		}, codeConflictLocal, codeConflictLocal.With(codeStepBackCycle.Inc()))))

	// ------------------------------------------------ artifacts
	// run.md is rewritten at each phase boundary, by the last state of the phase.
	runMD := func(s wf.State) wf.Artifact[RunMD] { return wf.NewArtifact[RunMD](s, "run.md", inRecords(RunMDPath)) }
	baseArt = wf.NewArtifact[BaseRecord](workspace, "base", inRecords(BaseRecordPath))
	wtArt = wf.NewArtifact[WorktreeRecord](workspace, "integration-worktree", inRecords(WorktreeRecordPath))
	rmCreate = runMD(createRunMD.Cmd)
	specArt = wf.NewArtifact[Spec](design, "spec", SpecPath)
	epicArt = wf.NewArtifact[EpicRecord](design, "epic", inRecords(EpicRecordPath))
	rmDesign = runMD(design)
	codeLedgerArt := wf.NewArtifact[CodeLedger](code, "codeBuckets", inRecords(CodeLedgerPath))
	reviewArt := wf.NewArtifact[FinalReview](code, "final-review", inRecords(FinalReviewPath))
	rmLanded = runMD(codeLanded)
	reportArt = wf.NewArtifact[RoastReport](roastCode, "roast-report", inRecords(RoastReportPath))
	roastFindingsArt := wf.NewArtifact[FindingsLedger](roastCode, "roast-findings", inRecords(topLedgerPath)+"#roast")
	rmRoast = runMD(roastCode)
	rmFix = runMD(converged)
	keysArt := wf.NewArtifact[topKeysFile](keys, "finding-keys", inRecords(topKeysPath))
	ledgerArt = wf.NewArtifact[FindingsLedger](ledger.Cmd, "findings-ledger", inRecords(topLedgerPath))
	stepArt := wf.NewArtifact[StepBackRecord](stepAgent, "step-back", inRecords(StepBackPath))
	filterArt := wf.NewArtifact[topScopeFilter](scopeAgent, "scope-filter", inRecords(ScopeFilterPath))
	punchArt = wf.NewArtifact[PunchList](punch.Cmd, "punch-list", inRecords(PunchListPath))
	amendArt := wf.NewArtifact[AmendRecord](redesignCode, "amend", inRecords(AmendPath))
	reenterLedgerArt := wf.NewArtifact[CodeLedger](reenter, "codeBuckets", inRecords(CodeLedgerPath))
	rmReenter = runMD(reenter)
	regressionLedgerArt := wf.NewArtifact[CodeLedger](regression, "codeBuckets", inRecords(CodeLedgerPath))
	rmGate = runMD(drift)
	rmConflict = runMD(conflict)
	finalReportArt = wf.NewArtifact[FinalReport](render, "report", inRecords(ReportPath))
	rmReport = runMD(report.Cmd)
	cleanupArt := wf.NewArtifact[CleanupFacts](finish, "cleanup-facts", inRecords(CleanupFactsPath))
	rmFinish = runMD(finish)

	// What each state reads. P0-P5 read nothing (see the header comment).
	wf.Consumes(createRunMD.Cmd, baseArt, wtArt)
	wf.Consumes(design, rmCreate)
	wf.Consumes(code, rmDesign, epicArt, wtArt)
	wf.Consumes(collect.Cmd, codeLedgerArt, reviewArt, rmDesign)
	wf.Consumes(codeLanded, codeLedgerArt)
	wf.Consumes(roastCode, rmLanded, specArt, punchArt)
	wf.Consumes(roundArg, reportArt, rmRoast)
	wf.Consumes(converged, reportArt, rmRoast)
	wf.Consumes(keys, reportArt)
	wf.Consumes(ledger.Cmd, reportArt, keysArt, roastFindingsArt)
	wf.Consumes(stepAgent, ledgerArt)
	wf.Consumes(stepBack.Cmd, ledgerArt, stepArt, keysArt)
	wf.Consumes(capTest, stepArt)
	capTest.Observes(readinessLedgerObs, gateBeads, progressRead.Format, progressRead.Sidecar, progressRead.View, roastHead, productSpec)
	// Its reads (the Should-fix rule's evidence) unavailable after a backoff:
	// the ledger exit decides from its own reads, never an extra round.
	capUnread := capTest.To(codeExit.Check, "cap test evidence unavailable after backoff: the ledger exit decides").Optional().With(topSetField("roastCodeExit", "degraded (cap test evidence unavailable)"))
	capTest.Retry(wf.Attempts(1, capUnread).
		OnClassBackoff(wf.Unavailable, capUnread, 30*time.Second, time.Minute, 2*time.Minute))
	wf.Consumes(redesignGate, stepArt)
	wf.Consumes(redesignCode, ledgerArt, specArt, rmFix)
	wf.Consumes(scopeAgent, ledgerArt, keysArt, reportArt)
	wf.Consumes(scope, keysArt, filterArt, stepArt)
	wf.Consumes(punch.Cmd, filterArt, rmFix)
	wf.Consumes(punchRead, punchArt, epicArt)
	wf.Consumes(fixBeads, punchArt, epicArt)
	wf.Consumes(fixWire, epicArt)
	wf.Consumes(reenter, epicArt, wtArt, punchArt, amendArt)
	wf.Consumes(regression, epicArt, wtArt, reportArt)
	wf.Consumes(drift, baseArt, wtArt, rmFix)
	wf.Consumes(conflict, baseArt, wtArt)
	wf.Consumes(sweep, codeLedgerArt, reenterLedgerArt, regressionLedgerArt)
	receiptArt := wf.NewArtifact[wf.RunResult](sweep, "suite-receipt", inRecords("suite-receipt.json"))
	sweepRepairArt := wf.NewArtifact[sweepRepairRecord](sweepRead, "sweep-repair", inRecords("sweep-repair.json"))
	wf.Consumes(sweepFix, codeLedgerArt, receiptArt, sweepRepairArt)
	wf.Consumes(sweepPrepare, codeLedgerArt, sweepRepairArt)
	wf.Consumes(sweepRead, receiptArt)
	wf.Consumes(diagnosis, receiptArt, sweepRepairArt)
	wf.Consumes(repairIntent, sweepRepairArt)
	runMD(repairIntent)
	wf.NewArtifact[sweepRepairRecord](repairSettled, "sweep-repair", inRecords("sweep-repair.json"))
	wf.Consumes(repairSettled, sweepRepairArt)

	wf.Consumes(repairCode, epicArt, wtArt)
	repairLedgerArt := wf.NewArtifact[CodeLedger](repairCode, "codeBuckets", inRecords(CodeLedgerPath))
	repairReviewArt := wf.NewArtifact[FinalReview](repairCode, "final-review", inRecords(FinalReviewPath))
	wf.Consumes(repairCollect.Cmd, repairLedgerArt, repairReviewArt)
	wf.Consumes(render, codeLedgerArt, reviewArt, repairLedgerArt, repairReviewArt, receiptArt, sweepRepairArt)
	wf.Consumes(reportPair, finalReportArt, receiptArt, sweepRepairArt)
	wf.Consumes(report.Cmd, finalReportArt, rmGate, rmConflict)
	wf.Consumes(stalled.Cmd, rmGate, rmConflict)
	wf.Consumes(finish, finalReportArt, baseArt, wtArt, rmReport)
	wf.Consumes(done, cleanupArt, rmFinish, rmReenter)

	// Every Compute that reads an Observation declares it and its unavailable
	// route. The pre-flight and workspace reads stop hard (the world is not
	// readable); the fix-loop reads stop for a restart, which resumes at the
	// recorded phase. CodeLanded reads no Observation (it folds the latest
	// super-code outcome), so it declares neither.
	roastCode.Observes(roastHead, gateBeads, roastLedgerRead, progressRead.Format, progressRead.Sidecar, progressRead.View)
	roastCode.Retry(wf.Attempts(1, roastCode.To(stopHard, "RoastCode failed x1")).
		OnClass(wf.Unavailable, roastCode.To(stopHard, "branch head unreadable: stop (hard)")))
	drift.Observes(git.MergeBase("{integrationWorktree}", "{base}", "HEAD"), git.RevParse("{integrationWorktree}", "{base}"), gateBeads)
	drift.Retry(wf.Attempts(1, drift.To(stopRestart, "FinalSHAGate failed x1")).
		OnClass(wf.Unavailable, drift.To(stopRestart, "base drift read unavailable: restart")).
		OnClass(wf.Blocked, drift.To(stalled.Cmd, "gate close or phase write failed: stalled").Ends(endsTrackerUnrepaired)))

	// ------------------------------------------------ edges: P0-P6
	tracker.Observes(trackerProbe)
	tracker.Retry(wf.Attempts(1, tracker.To(stopHard, "PreflightTracker failed x1")).
		OnClassBackoff(wf.Unavailable, tracker.To(stopHard, "tracker read unavailable after backoff: check that bd answers in the workspace, then resume"),
			30*time.Second, time.Minute, 2*time.Minute))
	wf.RouteValue(tracker, trackerOK,
		wf.On(true, tracker.To(capability, "bd --version and bd list succeed")),
		wf.On(false, tracker.To(stopHard, "bd not usable in the workspace (bd --version or bd ready failed): install bd and run bd init, then resume").Ends(endsEnvironment)),
	)

	wf.RouteValue(capability, capabilities,
		wf.On(capWorkflow, capability.To(skill, "Workflow tool loaded: codeMechanism=claude-workflow")),
		wf.On(capSubagents, capability.To(skill, "ordinary subagents (subagents): fallback edges for S3, S4, S5")),
		wf.On(capNone, capability.To(stopHard, "neither the Workflow tool nor ordinary subagents are available: run in a harness that provides one, then resume").Ends(endsEnvironment)),
	)

	skill.Observes(pluginProbe)
	skill.Retry(wf.Attempts(1, skill.To(stopHard, "SkillVersion failed x1")).
		OnClass(wf.Unavailable, skill.To(stopHard, "plugin.json read unavailable: stop (hard)")))
	wf.RouteValue(skill, skills,
		wf.On(skillCurrent, skill.To(resume, "loaded skill matches plugin.json")),
		wf.On(skillUnknown, skill.To(resume, "lookup failed: warn, continue degraded")),
		wf.On(skillStale, skill.To(stale, "stale: restart or follow the cache")),
	)
	stale.Answers(
		wf.On(staleRestart, stale.To(stopRestart, "restart on the updated plugin").Ends(wf.Stopped, endsRestart)),
		wf.On(staleFollow, stale.To(resume, "follow the cached skill source (skillSource: written at P6)")),
	)

	// The predecessor's sweep record is carried with its records, and its
	// receipts measured the predecessor's tip in the predecessor's records
	// directory, which is part of the suite identity. Neither entry can use
	// it: Code moves the tip, and even at the finish entry the identity
	// observed now names this run's records directory, so the receipt is
	// never usable again; a spent budget or a pending repair would dead-end
	// the report the same way. So both successor entries start the report
	// from an empty record and the sweep measures again. A failed reset
	// leaves the old record, which fails closed (the report stalls), so both
	// ways go on.
	// The fresh path is taken by a successor that finds no worktree, and its
	// records carry the predecessor's sweep record the same way. The fresh
	// path removes a carried record (a missing one reads as empty; a fresh run
	// with no predecessor has none, so the removal does nothing there), and
	// both ways go on to Flags.

	// A successor's entry edges write its predecessor line; the code and
	// finish entries also write the phase they enter at, over whatever phase
	// the predecessor reached (done, say).
	resume.Observes(runWorktrees, resumePhase, resumeEpic, carriedRounds, carriedDesignRounds)
	var preCode wf.State = code
	var preCodeEffects = []wf.Effect{setPredecessor(), setPhase(string(PhaseCode)), persistSweepRepair(sweepRepairRecord{})}
	freshCodeEffects := []wf.Effect{topSetField("epic", "{epicId}"), setPhase(string(PhaseCode))}
	if scopeEnabled {
		tree := gateTreeObs("{epicId}")
		members := gateMembersObs("{epicId}")
		gate, apply := topScopeGate[ScopeGradeDesign, ScopeApplyDesign](d, gradeChild, func(c wf.Ctx) ScopeGradeInput {
			out := scopeRequest(c, "pre-code")
			return topScopeDesign(c, tree, members, epicOf(c), out)
		}, roastHead, scopeSpec, tree, members)
		fresh := apply.To(code, "scope-approved design ready").With(freshCodeEffects...)
		resumed := apply.To(code, "scope-approved successor at code").With(preCodeEffects...)
		hold := apply.To(stopDesign, "scope decision holds the design hand-back").Ends(endsScopeHold)
		correction := topScopeDesignCorrection(d, apply, scopeGraph, epicOf, gate, stopDesign, graphObligation)
		correct := apply.To(correction, "return the design to a bounded graph correction")
		apply.Route(func(o topScopeDecision, c wf.Ctx) wf.Edge[ScopeApplyDesign] {
			if o.Redirect {
				return correct.With(topSetField("scopeGrade", topScopeHandback(o)))
			}
			if !o.Approved {
				return hold.With(topSetField("scopeGrade", topScopeHandback(o)))
			}
			if wf.ComputedOf(c, resume).Key == resumeCode {
				return resumed
			}
			return fresh
		}, fresh, resumed, correct.With(topSetField("scopeGrade", "{scopeGrade}")), hold.With(topSetField("scopeGrade", "{scopeGrade}")))
		apply.Retry(wf.Attempts(1, hold).OnClass(wf.Unavailable, hold).OnClass(wf.Blocked, hold))
		preCode = gate
		preCodeEffects = []wf.Effect{setPredecessor()}
		freshCodeEffects = []wf.Effect{topSetField("epic", "{epicId}")}
	}
	resume.Retry(wf.Attempts(1, resume.To(stopHard, "ResumeDiscovery failed x1")).
		OnClass(wf.Unavailable, resume.To(stopHard, "worktree list unavailable: stop (hard)")))
	resume.RouteCases(wf.Cases(func(r topResumeRecord) topResume { return r.Key }, resumes,
		wf.On(resumeNone, resume.To(flags, "no run found: a fresh run").Optional().With(resetCarriedSweepRepair())),
		wf.On(resumeMany, resume.To(stopAsk, "run state unreadable: stop and ask").Ends(endsHuman)),
		wf.On(resumeUnrecorded, resume.To(stopAsk, "run.md records no epic past design: stop and ask").Ends(endsHuman)),
		wf.On(resumeDesign, resume.To(design, "successor at design: super-design re-enters at step 1 (no epic yet: a known limit)").Optional().With(setPredecessor())),
		wf.On(resumeRoastDesign, resume.To(design, "successor at roast-design: super-design re-enters (no epic yet: a known limit)").Optional().With(setPredecessor())),
		wf.On(resumeCode, resume.To(preCode, "successor at code: recover the current design receipt before launching").Optional().
			With(preCodeEffects...)),
	))

	flags.RouteCases(topNext[Flags, Options](flags.To(workspace, "flags resolved")))

	// A failed external effect on these edges would falsify the state they enter:
	// the run branch has no worktree, run.md was never committed. The failed edge
	// stops, and the source's Blocked route stops the run (hard).
	workspace.Observes(baseProbe)
	workspace.Retry(wf.Attempts(1, workspace.To(stopHard, "Workspace failed x1")).
		OnClass(wf.Unavailable, workspace.To(stopHard, "base read unavailable: stop (hard)")).
		OnClass(wf.Blocked, workspace.To(stopHard, "integration worktree not added: stop (hard)")))
	workspace.RouteCases(topNext[Workspace, BaseRecord](workspace.To(writeRunMD, "worktree cut, base observed").With(
		git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"))))

	writeRunMD.RouteCases(wf.Cases(func(r wf.RunResult) bool { return r.Exit == 0 }, wrote,
		wf.On(true, writeRunMD.To(createRunMD.Cmd, "run.md written (phase: design)").Optional().With(setPredecessor())),
		wf.On(false, writeRunMD.To(stopHard, "run.md not written: make the run's records dir writable, then resume").Ends(endsEnvironment)),
	))

	// The run brief is written on the way in only when the option is on; a
	// failed write leaves no brief, which the roles read as none (sw-a564).
	registered := createRunMD.To(design, "run.md registered (phase: design)")
	withBrief := createRunMD.To(design, "run.md registered (phase: design), run brief written").Optional().With(runBriefEffect())
	createRunMD.Route(wf.OnRoute(MarkerOK, func(c wf.Ctx) wf.Edge[CreateRunMD] {
		if runBriefOption.Of(c) {
			return withBrief
		}
		return registered
	}, registered, withBrief))

	// ------------------------------------------------ edges: S1/S2/S2a, S3
	design.Exits(
		// The epic is known once the design is ready: written before the phase,
		// so a run.md at phase code always names it (resume reads both).
		wf.OnExit[DesignReady](design.To(preCode, "design ready").Optional().With(freshCodeEffects...)),
		wf.OnExit[DesignReview](design.To(stopDesignReview, "plan one-shot: design-review pending").Ends(endsHuman).Optional()),
		wf.OnExit[DesignCappedBlocking](design.To(stopCapped, "design roast capped with Blocking findings").Optional()),
		wf.OnExit[DesignStopped](design.To(stopDesign, "super-design stopped").Optional()),
		wf.OnExit[DesignBaselineStopped](design.To(stopDesign, baselineStopReason).Optional().Ends(baselineStopReason)),
	)

	// Budget and outage stops relaunch the coordinator (lane A S3); the relaunch
	// count is the visit bound.
	code.Exits(
		wf.OnExit[CodeDrained](code.To(collect.Cmd, "drained").Optional().With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](code.To(code, "budget stop: relaunch")),
		wf.OnExit[CodeOutage](code.To(code, "outage stop: relaunch")),
		wf.OnExit[CodeBlocked](code.To(collect.Cmd, "blocked: collect with the stalled status").Optional().With(setCodeBuckets(true))),
		wf.OnExit[CodeConflictUnresolved](code.To(statusSnapshot, "requirement conflict: report with acceptance open").Optional().With(setCodeBuckets(true), setPhase(string(PhaseReport)))),
		wf.OnExit[CodeStalled](code.To(collect.Cmd, "stalled: collect with the stalled status").Optional().With(setCodeBuckets(true))),
	)
	// Arrivals 1..3 launch super-code (the first launch and two relaunches); the
	// fourth takes the over edge.
	wf.MaxVisits(wf.Const(3), code.To(collect.Cmd, "relaunch bound spent: collect with the stalled status").Optional().With(setCodeBuckets(true)))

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
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(roastCodeRound)), collect.To(codeLanded, "collection call never repaired: recover landed fixes").
		With(codeCollectionFailed.Inc()))

	// The round counter rises on the edge into RoastCode (monotone, never reset).
	// A re-entry that did not drain after a roast round ran (spw-033) is not
	// "code did not land": the earlier launches' work landed and was roasted.
	// The loop exits through the code-roast ledger exit, which routes nothing
	// back into the blocked code (codeExitBudget), and the run reports not
	// ready. Only the first launch's failure reports the stalled status.
	notLanded := codeLanded.To(sweepPrepare, "code did not land: nothing to review, report the stalled status").Optional().With(setPhase(string(PhaseReport)))
	reentryStuck := codeLanded.To(codeExit.Check, "re-entry did not drain after a roast round: the loop exits, its findings at the ledger exit").Optional().
		With(setPhase(string(PhaseFixLoop)), topSetField("roastCodeExit", topRoastCodeExitReentryBlocked))
	checkedFixes := codeLanded.To(afterFix, "collect the batch's landed fixes")
	collectionFailed := codeLanded.To(stopHard, "collection call never repaired").Ends(endsEnvironment)
	nextRoast := codeLanded.To(roastCycle, "code landed: roast round").Optional().With(setPhase(string(PhaseRoastCode)), roastCodeRound.Inc())
	firstRoast := nextRoast
	if scopeEnabled {
		source := observeScopedReviewSource()
		gate, apply := topScopeAdvisoryGate[ScopeGradeFirstReview, ScopeApplyReview](d, gradeChild, func(c wf.Ctx) ScopeGradeInput {
			out := scopeRequest(c, "first-integrated-review")
			return topScopeReview(c, scopePatch, source, wf.ChildResult(c, code), out)
		}, roastHead, scopeSpec, scopePatch, source)
		roast := apply.To(roastCycle, "scope-approved first integrated review").
			With(setPhase(string(PhaseRoastCode)), roastCodeRound.Inc())
		stop := apply.To(statusSnapshot, "scope decision holds code review for hand-back").
			With(scopeStopped.Inc(), setPhase(string(PhaseReport)))
		apply.Route(func(o topScopeDecision, _ wf.Ctx) wf.Edge[ScopeApplyReview] {
			if o.Approved {
				return roast
			}
			return stop.With(topSetField("scopeGrade", topScopeHandback(o)))
		}, roast, stop.With(topSetField("scopeGrade", "{scopeGrade}")))
		apply.Retry(wf.Attempts(1, stop).OnClass(wf.Unavailable, stop).OnClass(wf.Blocked, stop))
		firstRoast = codeLanded.To(gate, "grade first integrated review before starting the roast")
	}
	roastCycle.ThenTo(roastCode, "dispatch the frozen code roast")
	baselineNoFix := codeLanded.To(codeExit.Check, "no accepted baseline fix: finish the batch").Optional().
		With(codeRepeatClosed.Inc(), topSetField("roastCodeExit", "baseline-fix-unverified"))
	baselineGap := codeLanded.To(codeExit.Check, "baseline collection gap: finish the batch").Optional().
		With(codeRepeatClosed.Inc(), topSetField("roastCodeExit", "collection-gap"))
	codeLandingRoute := func(c wf.Ctx, fallback wf.Edge[CodeLanded]) wf.Edge[CodeLanded] {
		if wf.ComputedOf(c, roundWork).Active {
			return checkedFixes
		}
		if c.Count(codeCollectionFailed) != 0 {
			return collectionFailed
		}
		return fallback
	}
	// A collected scope replacement goes on with the ordinary route; its
	// direct check runs at the report (sw-cl86).
	if scopeEnabled {
		scopeHold := codeLanded.To(statusSnapshot, "scope replacement phase unavailable: retain hand-back")
		scopeBlocked := codeLanded.To(statusSnapshot, "scope replacement phase blocked: retain hand-back")
		codeLanded.Retry(wf.Attempts(1, scopeHold).OnClass(wf.Blocked, scopeBlocked).OnClass(wf.Unavailable, scopeHold))
	}
	wf.RouteValue(codeLanded, landed,
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[CodeLanded] {
			if c.Count(roastCodeRound) > 0 && wf.ComputedOf(c, roastCycle).Cycle == nil && c.Count(codeCollectionFailed) == 0 {
				if c.Count(collectionGaps) != 0 {
					return baselineGap
				}
				if !slices.ContainsFunc(collectedLandings(c).Landings, validCodeLanding) {
					return baselineNoFix
				}
			}
			if c.Count(roastCodeRound) == 0 {
				return codeLandingRoute(c, firstRoast)
			}
			return codeLandingRoute(c, nextRoast)
		}, slices.Concat([]wf.Edge[CodeLanded]{nextRoast, checkedFixes, collectionFailed, baselineNoFix, baselineGap}, func() []wf.Edge[CodeLanded] {
			if scopeEnabled {
				return []wf.Edge[CodeLanded]{firstRoast}
			}
			return nil
		}())...),
		wf.OnRoute(false, func(c wf.Ctx) wf.Edge[CodeLanded] {
			if roasted(c) {
				return codeLandingRoute(c, reentryStuck)
			}
			return codeLandingRoute(c, notLanded)
		}, notLanded, reentryStuck, checkedFixes, collectionFailed),
	)

	verifyFixes := afterFix.To(verification, "verify only the landed Blocking fixes")
	afterFixRoast := afterFix.To(roastCycle, "qualifying fix landed: roast round").
		With(setPhase(string(PhaseRoastCode)), roastCodeRound.Inc())
	afterFixExit := afterFix.To(codeExit.Check, "finish the current fix batch").With(codeRepeatClosed.Inc())
	afterFixBlocked := afterFix.To(codeExit.Check, "re-entry did not drain: finish the current fix batch").
		With(codeRepeatClosed.Inc(), setPhase(string(PhaseFixLoop)), topSetField("roastCodeExit", topRoastCodeExitReentryBlocked))
	afterFixGap := afterFix.To(codeExit.Check, "collection gap retained after fix verification").
		With(codeRepeatClosed.Inc(), topSetField("roastCodeExit", "collection-gap"))
	afterFixFailed := afterFix.To(codeExit.Check, "fix landing or verification evidence unavailable").Optional().
		With(codeRepeatClosed.Inc(), topSetField("roastCodeExit", "fix-verification-unavailable"))
	afterFixHard := afterFix.To(stopHard, "collection call never repaired after checking landed fixes").Ends(endsEnvironment)

	afterFix.Retry(wf.Attempts(1, afterFixFailed).
		OnClass(wf.Unavailable, afterFixFailed).
		OnClass(wf.Blocked, afterFix.To(stopRestart, "fix verification receipt could not be written")))
	declaredAfterFixWrite := ledgerExitWrite("code-after-fix", NewLedger())
	afterFix.Route(func(o codeAfterFixOut, c wf.Ctx) wf.Edge[CodeAfterFix] {
		write := ledgerExitWrite("code-after-fix", o.Ledger)
		switch {
		case len(o.Verification.Items) != 0:
			return verifyFixes.With(write)
		case c.Count(codeCollectionFailed) != 0:
			return afterFixHard.With(write)
		case latestCode(c) != CodeDrainedOutcome:
			return afterFixBlocked.With(write)
		case c.Count(collectionGaps) != 0:
			return afterFixGap.With(write)
		case o.Continue:
			return afterFixRoast.With(write)
		default:
			return afterFixExit.With(write)
		}
	}, verifyFixes.With(declaredAfterFixWrite), afterFixHard.With(declaredAfterFixWrite), afterFixBlocked.With(declaredAfterFixWrite),
		afterFixGap.With(declaredAfterFixWrite), afterFixRoast.With(declaredAfterFixWrite), afterFixExit.With(declaredAfterFixWrite))
	wf.Measure(afterFix, "The focused verification returns at most once for the current frozen batch and consumes its counter.")
	verification.Exits(
		wf.OnExit[FixesReviewed](verification.To(afterFix, "settle the focused fix receipts").With(codeVerificationDone.Inc())),
		wf.OnExit[FixesUnverified](verification.To(afterFix, "retain the unverified fixes").With(codeVerificationDone.Inc())),
	)

	// ------------------------------------------------ edges: S4, S5.0
	// skipCodeRoast routes around the Sub to the final-SHA gate; the executor
	// evaluates the guard before launching the child.
	roastCode.To(drift, "skipCodeRoast: route around the code roast").
		When(wf.Field(opts, func(o *Options) *bool { return &o.SkipCodeRoast }).Is(true))
	roastCode.Exits(
		wf.OnExit[RoastConverged](roastCode.To(roundArg, "converged: confirm from the report result").Optional().With(setPhase(string(PhaseFixLoop)))),
		wf.OnExit[RoastNotConverged](roastCode.To(roundArg, "findings: read the report result").Optional().With(setPhase(string(PhaseFixLoop)))),
		wf.OnExit[RoastCapped](roastCode.To(roundArg, "roast cap: read the report result").Optional().With(setPhase(string(PhaseFixLoop)))),
		wf.OnExit[RoastDegraded](roastCode.To(roundArg, "degraded round: read the report result").Optional().With(setPhase(string(PhaseFixLoop)))),
	)

	roundArg.ThenTo(roundWork, "round named, select its current work")
	roundOrdinary := roundWork.To(converged, "inspect the current report")
	roundCompulsory := roundWork.To(codeExit.Check, "earlier and unknown findings: the current fix batch only")
	roundUnreadable := roundWork.To(codeExit.Check, "current round work unavailable").Optional().
		With(codeRepeatClosed.Inc(), topSetField("roastCodeExit", "degraded-round-work"))
	roundWork.Retry(wf.Attempts(1, roundUnreadable).OnClass(wf.Unavailable, roundUnreadable))
	roundWork.Route(func(o codeRoundSelection, _ wf.Ctx) wf.Edge[CodeRoundWork] {
		if o.Active && len(o.Qualifying) == 0 && len(o.Compulsory)+len(o.Excluded) != 0 {
			return roundCompulsory
		}
		return roundOrdinary
	}, roundCompulsory, roundOrdinary)

	// The loop-exit marker is written first, on the edge that exits (invariant 7).
	// The regression pass is a re-entry (S5.R): a retained collection gap sends
	// it to the final-SHA gate, the fix-regression bead still filed.
	// A fix-regression bead that failed to file leaves the regression pass with
	// nothing to fix: the run stops for a restart, as for the fix beads below.
	var regFiledChk *wf.Compute[RegressionGated, gateOut]
	var regBlockedFiledChk *wf.Compute[RegressionBlockedGated, gateOut]
	if scopeEnabled {
		regFiledChk = scopeGraphGateState[RegressionGated, RegressionGateRepair](d, "{epicId}", regression, stopRestart, scopeGraph, graphObligation)
		regBlockedFiledChk = scopeGraphGateState[RegressionBlockedGated, RegressionBlockedGateRepair](d, "{epicId}", codeExit.Check, stopRestart, scopeGraph, graphObligation)
	} else {
		regFiledChk = graphGateState[RegressionGated, RegressionGateRepair](d, "{epicId}", regression, stopRestart, graphObligation)
		regBlockedFiledChk = graphGateState[RegressionBlockedGated, RegressionBlockedGateRepair](d, "{epicId}", codeExit.Check, stopRestart, graphObligation)
	}
	regressionBead0 := bd.Create(bd.IssueKey("sp:{epicId}", "fix-regression-{round}: {finding.title}"),
		designIssueIn("{epicId}", "fix-regression-{round}: {finding.title}", "{finding.description}", "sp:{epicId}"))
	regItems.Retry(wf.Attempts(1, regItems.To(codeExit.Check, "unreadable report: the findings cannot be filed, degrade").Optional().
		With(topSetField("roastCodeExit", "degraded-regression"))).
		OnClass(wf.Blocked, regItems.To(stopRestart, "regression filing failed: restart").Ends(endsTrackerUnrepaired)))
	regressionRound := func(c wf.Ctx) int { return codeRoundBase(c) + c.Count(roastCodeRound) }
	regressionEffects := func(items []regressionItem, c wf.Ctx) []wf.Effect {
		epic, round := epicOf(c), regressionRound(c)
		effs := make([]wf.Effect, len(items))
		for i, it := range items {
			effs[i] = regressionBead(epic, round, it)
		}
		return effs
	}
	if scopeEnabled {
		var revision *wf.Compute[ScopeReviseRegression, regressionScopeRevision]
		idOf := func(c wf.Ctx, original []regressionItem) string {
			return topScopeDigest(struct {
				Round int
				Items []regressionItem
			}{regressionRound(c), original})
		}
		effective := func(c wf.Ctx) []regressionItem {
			items := wf.ComputedOf(c, regItems)
			revised := wf.ComputedOf(c, revision)
			if revised.Original == idOf(c, items) {
				return revised.Batch
			}
			return items
		}
		gate, apply := topScopeGate[ScopeGradeRegression, ScopeApplyRegression](d, gradeChild, func(c wf.Ctx) ScopeGradeInput {
			items, epic := effective(c), epicOf(c)
			out := scopeRequest(c, "before-regression-filing")
			var work []ScopeGradeWork
			for _, item := range items {
				if item.Work == nil {
					out.UnresolvedIDs = append(out.UnresolvedIDs, item.Key)
					continue
				}
				work = append(work, topScopeRegressionWork(item, epic))
			}
			out = topScopeProposal(out, struct {
				Epic  string
				Round int
				Items []regressionItem
			}{epic, regressionRound(c), items}, work)
			return topScopeRepairDiff(c, scopePatch, out)
		}, roastHead, scopeSpec, scopePatch, scopeReplacementRecord)
		regItems.ThenTo(gate, "grade the exact regression batch")
		toRegression := apply.To(regFiledChk, "scope-approved regression repairs filed")
		regressionBlocked := apply.To(regBlockedFiledChk, "scope-approved regression repairs filed, collection gap retained")
		stop := apply.To(statusSnapshot, "scope decision holds the regressions for hand-back").
			With(scopeStopped.Inc(), setPhase(string(PhaseReport)))
		revision = wf.NewCompute[ScopeReviseRegression](d, func(c wf.Ctx) (regressionScopeRevision, error) {
			current := effective(c)
			next, err := reviseTopScopeRegression(wf.ComputedOf(c, apply), current, epicOf(c))
			if err == nil && topScopeDigest(current) == topScopeDigest(next) {
				err = fmt.Errorf("scope correction did not change the regression work")
			}
			return regressionScopeRevision{Original: idOf(c, wf.ComputedOf(c, regItems)), Batch: next}, err
		})
		revision.ThenTo(gate, "grade the bounded regression repair and retained work")
		wf.Measure(revision, "Each regression correction consumes a distinct committed receipt under the shared redirect budget.")
		unresolved := revision.To(statusSnapshot, "no safe scope correction for the regressions").
			With(scopeStopped.Inc(), setPhase(string(PhaseReport)))
		revision.Retry(wf.Attempts(1, unresolved).OnClass(wf.Unavailable, unresolved).
			OnClass(wf.Blocked, revision.To(stopRestart, "scope repair hold could not be recorded")))
		correct := apply.To(revision, "replace only the scope-disapproved regressions")
		apply.Route(func(o topScopeDecision, c wf.Ctx) wf.Edge[ScopeApplyRegression] {
			items := effective(c)
			var filed []scopeFiledReplacement
			for _, item := range items {
				title := fmt.Sprintf("fix-regression-%d: %s", regressionRound(c), item.Key)
				filed = append(filed, scopeFiledRepair(title, item.Text, item.ScopeRepair)...)
			}
			if o.Redirect {
				return correct.With(scopeRepairHold(o, filed))
			}
			if !o.Approved {
				return stop.With(scopeRepairHold(o, filed))
			}
			effs := scopeRepairFiling(o, filed, scopeRepairPending, scopeRepairRecorded(c, scopeReplacementRecord))
			effs = append(effs, regressionEffects(items, c)...)
			if reentryBlocked(c.Count(collectionGaps)) {
				// The approved batch is filed with its replacement either way;
				// the collection gap is what blocks re-entry (sw-cl86).
				return regressionBlocked.With(effs...)
			}
			return toRegression.With(effs...)
		}, toRegression.With(regressionBead0), regressionBlocked.With(regressionBead0),
			correct.With(topSetField("scopeGrade", "{scopeGrade}")), stop.With(topSetField("scopeGrade", "{scopeGrade}")))
		apply.Retry(wf.Attempts(1, stop).OnClass(wf.Unavailable, stop).OnClass(wf.Blocked, stop))
	} else {
		toRegression := regItems.To(regFiledChk, "converged with [fix-regression]: file only those")
		regressionBlocked := regItems.To(regBlockedFiledChk, "converged with [fix-regression], collection gap retained: re-entry blocked")
		regItems.Route(func(items []regressionItem, c wf.Ctx) wf.Edge[RegressionItems] {
			effs := regressionEffects(items, c)
			if reentryBlocked(c.Count(collectionGaps)) {
				return regressionBlocked.With(effs...)
			}
			return toRegression.With(effs...)
		}, toRegression.With(regressionBead0), regressionBlocked.With(regressionBead0))
	}
	wf.RouteValue(converged, verdicts,
		wf.On(verdictConverged, converged.To(codeExit.Check, "converged, no regressions: roastCodeExit written").Optional().
			With(topSetField("roastCodeExit", topRoastCodeExitConverged))),
		wf.On(verdictRegression, converged.To(regItems, "converged with [fix-regression]: read the tagged findings").Optional().
			With(topSetField("roastCodeExit", topRoastCodeExitConverged))),
		wf.On(verdictOpen, converged.To(keys, "not converged: step back")),
		wf.On(verdictBad, converged.To(codeExit.Check, "unreadable report: unknown inspection is never clean").Optional().
			With(topSetField("roastCodeExit", "degraded"))),
		wf.On(verdictUnavailable, converged.To(codeExit.Check, "review inputs unverified: the cause is recorded").Optional().
			With(setRunFieldText(wf.KeyOf("run-field", "{slug}", "roastCodeExit", "unavailable ({reviewInputsUnavailable})"), "roastCodeExit", "unavailable ({reviewInputsUnavailable})"))),
	)

	// ------------------------------------------------ edges: S5.1
	// Each script's wrong call is fixed once, then the round degrades to the
	// final-SHA gate with the exit recorded. The caps below count visits over
	// the whole run (never reset), so the allowance grows with roastCodeRound
	// (cap = round + k) and an earlier round's repair uses up a later one's.
	degrade := func(from string) wf.Effect { return topSetField("roastCodeExit", "degraded-"+from) }
	// The keys file is rendered from the report's typed result; a result that
	// cannot be read degrades the round.
	keysWritten := keys.To(ledger.Cmd, "keys file written")
	keysUnreadable := keys.To(codeExit.Check, "report result unreadable: degrade").Optional().With(degrade("keys"))
	converged.Retry(wf.Attempts(1, converged.To(codeExit.Check, "report result unavailable: degrade").Optional().With(topSetField("roastCodeExit", "degraded (report result unavailable)"))))
	keys.Retry(wf.Attempts(1, keysUnreadable).
		OnClass(wf.Blocked, keys.To(stopRestart, "keys file not written: restart")))
	keysFile := func(text string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("keys-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(topKeysPath), text)
	}
	unlandedFile := func(text string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("unlanded-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(topUnlandedPath), text)
	}
	keys.Route(func(o topKeysOut, c wf.Ctx) wf.Edge[StepKeys] {
		if !o.Readable {
			return keysUnreadable
		}
		return keysWritten.With(keysFile(o.Text), unlandedFile(unlandedKeysJSON(wf.ChildResult(c, roastCode).Disposition.Unlanded)))
	}, keysWritten.With(keysFile(""), unlandedFile("[]\n")), keysUnreadable)

	// findings-ledger exit 2: drop the named input and retry once, else degrade.
	// The spent round (fix-loop-depth §5) still rebuilds the ledger the report
	// reads, but takes no step-back: no fix round follows it.
	toStepBack := ledger.To(stepTriggers, "ledger rebuilt").Optional().With(ledgerRebuilt.Inc())
	// A ledger whose triggers: line cannot be read degrades as a ledger that
	// could not be rebuilt does (the MaxVisits edge below): the step-back runs
	// without it, on a journaled edge of its own, and this round's breach
	// test has no mechanical trigger to act on.
	stepTriggers.Retry(wf.Attempts(1, stepTriggers.To(stepAgent, "ledger triggers unreadable: step-back without them")).
		OnClass(wf.Unavailable, stepTriggers.To(stepAgent, "ledger unavailable: step-back without its triggers")))
	stepTriggers.ThenTo(stepSelect, "ledger triggers read")
	spentNoStep := ledger.To(capTest, "ledger rebuilt, depth schedule spent: no step-back").Optional().With(ledgerRebuilt.Inc())
	ledger.Route(
		wf.OnRoute(LedgerOK, func(c wf.Ctx) wf.Edge[StepLedger] {
			if codeStep(c) == fixPark {
				return spentNoStep
			}
			return toStepBack
		}, toStepBack, spentNoStep),
		wf.On(LedgerBadInput, ledger.To(ledger.Cmd, "bad input: drop the named report and retry")),
	)
	// Once per run, growing with rounds: one arrival per round, so cap = roastCodeRound + 1
	// leaves one repair of a wrong call per run; the arrival past it degrades.
	wf.MaxVisits(wf.Count(roastCodeRound).Plus(wf.Const(1)), ledger.To(stepAgent, "ledger degraded: step-back without it"))

	stepAgent.Spec(tieredPromptFile(stateOf(d, "StepBackAgent"), SkillPrompt("super-design/step-back-prompt.md"), ledgerArt,
		wf.Bound("MODE", "code"), wf.Bound("ROUND_KIND", "{roundKind}"), wf.Bound("CONFLICTS_PATH", "none"),
		wf.Bound("ARTIFACT", inWorktree(SpecPath)+", branch "+topSkillBranchPrefix+"{slug} against base {base} (review with git diff {base}...) and epic {epicId}"),
		wf.Bound("LEDGER_PATH", inRecords(topLedgerPath)), wf.Bound("KEYS_FILE", inRecords(topKeysPath)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("ROOT_TOPIC", "{slug}"), wf.Bound("N", "{round}"),
		wf.Bound("ABS_PATH", "{reportPath}"), // already absolute: a {records} path
		wf.Bound("Each earlier round's step-back file", "none — first round; from round 2, the earlier rounds' *-step-back.md files in "+inRecords(""))),
		wf.Attempts(2, stepAgent.To(capTest, "step-back failed twice: cap and thrash test (no record: local)")).
			OnClass(wf.Blocked, stepAgent.To(capTest, "step-back blocked: cap and thrash test (no record: local)")), StepBackResultCheck,
		stepBackIDsCheck(keys))
	// The code plan's early step-back (declared with the plan states above).
	codeConflictSB.Spec(tieredPromptFile(stateOf(d, "CodeConflictStepBack"), SkillPrompt("super-design/step-back-prompt.md"), ledgerArt,
		wf.Bound("MODE", "code"), wf.Bound("ROUND_KIND", roundKindForced), wf.Bound("CONFLICTS_PATH", inRecords(codeFixConflictsPath)),
		codeArtifact,
		wf.Bound("LEDGER_PATH", inRecords(topLedgerPath)), wf.Bound("KEYS_FILE", inRecords(topKeysPath)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("ROOT_TOPIC", "{slug}"), wf.Bound("N", "{round}"),
		wf.Bound("ABS_PATH", "{reportPath}"),
		wf.Bound("Each earlier round's step-back file", "this round's in "+inRecords(StepBackPath)+"; the earlier rounds' *-step-back.md files in "+inRecords(""))),
		wf.Attempts(2, codeConflictSB.To(codeImpasse, "conflict step-back failed twice: an impasse")).
			OnClass(wf.Blocked, codeConflictSB.To(codeImpasse, "conflict step-back blocked: an impasse")), StepBackResultCheck,
		stepBackIDsCheck(keys))
	// The record file is rendered from the typed result; step-back-check holds
	// it to the round's keys and ledger.
	stepWritten := stepAgent.To(stepBack.Cmd, "step-back written").With(stepBackRecords.Inc(), stepBackWritten.Inc(), stepBackAgentWrites.Inc())
	stepFile := func(r StepBackResult) wf.Effect {
		return coverageFileEffect(wf.KeyWith("step-back-file", wf.Template("{slug}"), wf.Template("{round}")), inRecords(StepBackPath), renderStepBack(r))
	}
	stepAgent.Route(func(r StepBackResult, _ wf.Ctx) wf.Edge[StepBackAgent] { return stepWritten.With(stepFile(r)) }, stepWritten.With(stepFile(StepBackResult{})))
	// A skipped round's record takes the seat's path into step-back-check, so
	// the cap test and the depth schedule read it as a dispatched local.
	stepDispatch := stepSelect.To(stepAgent, "step-back dispatched")
	stepSkipped := stepSelect.To(stepBack.Cmd, "nothing open above Nit: local without a dispatch").
		With(stepFile(stepSkipRecord()), stepBackRecords.Inc(), stepBackWritten.Inc(), stepBackSkipped.Inc())
	routeStepSelect(stepSelect, stepSkipReasons(d), stepDispatch, stepSkipped)
	// An unreadable ledger never skips: the seat is dispatched, as before. A
	// skip record that cannot be written leaves the round without a record,
	// as a blocked seat does: the cap test decides local.
	stepSelect.Retry(wf.Attempts(1, stepSelect.To(stepAgent, "ledger unreadable: step-back dispatched")).
		OnClass(wf.Unavailable, stepSelect.To(stepAgent, "ledger unavailable: step-back dispatched")).
		OnClass(wf.Blocked, stepSelect.To(capTest, "step-back record not written: cap and thrash test (no record: local)")))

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
	// One arrival per round that did not converge, so arrival k is at most round
	// k. The depth schedule decides (fix-loop-depth §4): the round after its
	// last fix round is spent and exits, its open findings parked by the ledger
	// exit; a redesign needs a recommendation and the cycle's step-back unused.
	// Thrash exits. The visit cap is a backstop past the deepest schedule.
	capped := func(label string) wf.Edge[CapThrashTest] {
		return capTest.To(codeExit.Check, label).Optional().With(
			topSetField("roastCodeExit", "capped"), setRunFieldPath(wf.KeyOf("run-field", "{slug}", "roastCodeCapped", "capped-round-{round} · {reportPath}"), "roastCodeCapped", "capped-round-{round} · ", "{reportPath}"))
	}
	wf.MaxVisits(wf.Const(maxFixRounds+1), capped("round cap reached: past the deepest depth schedule"))
	capRouteBackLocal := capTest.To(fixLoop.LedgerItems, "local fix: the route-back items")
	capForcedLocal := capTest.To(scopeAgent, "local fix: the cycle's forced step-back")
	// cycleTaken raises codeStepBackCycle to the cycle of the fix round about
	// to run.
	cycleTaken := func(c wf.Ctx) []wf.Effect {
		done, _ := codeSchedule(c)
		var incs []wf.Effect
		for range max(0, cycleOf(done+1)-c.Count(codeStepBackCycle)) {
			incs = append(incs, codeStepBackCycle.Inc())
		}
		return incs
	}
	wf.RouteValue(capTest, caps,
		wf.On(capSpent, capped("depth schedule spent: park the open findings")),
		wf.On(capShouldFixDone, capped("no Blocking after the Should-fix round: park the open findings").With(shouldFixDone.Inc())),
		wf.On(capThrash, capTest.To(codeExit.Check, "thrash: no further round").Optional().With(topSetField("roastCodeExit", "thrash"))),
		wf.On(capLocal, capTest.To(scopeAgent, "local fix")),
		wf.On(capProductDone, capTest.To(codeExit.Check, "requested product demonstrated").Optional().With(
			topSetField("roastCodeExit", "product-done"), topSetField("productDone", "acceptance recorded in the step-back receipt"))),
		// A route-back steps back only on a forced round: either way the
		// cycle's step-back was taken.
		wf.OnRoute(capLocalRouteBack, func(c wf.Ctx) wf.Edge[CapThrashTest] {
			if c.Count(stepBackValid) == 0 {
				return capRouteBackLocal // no validated record: no step-back taken
			}
			return capRouteBackLocal.With(cycleTaken(c)...)
		},
			capRouteBackLocal, capRouteBackLocal.With(codeStepBackCycle.Inc())),
		wf.OnRoute(capLocalForced, func(c wf.Ctx) wf.Edge[CapThrashTest] { return capForcedLocal.With(cycleTaken(c)...) },
			capForcedLocal, capForcedLocal.With(codeStepBackCycle.Inc())),
		wf.On(capRedesign, capTest.To(redesignGate, "redesign recommended, budget left")),
		wf.On(capGapBlocked, capTest.To(codeExit.Check, "collection gap retained: re-entry blocked, the loop exits").Optional().With(topSetField("roastCodeExit", "collection-gap"))),
	)
	// The step-back taken is this cycle's: codeStepBackCycle rises to it.
	redesignEdge := redesignGate.To(redesignCode, "redesign cycle").Optional().With(redesignCyclesCode.Inc(),
		treeDumpEffect(wf.KeyOf("tree-dump", "amend-code", "{epicId}", "{round}"), "{epicId}"))
	declinedScope := redesignGate.To(scopeAgent, "declined: local fix, parked")
	declinedRouteBack := redesignGate.To(fixLoop.LedgerItems, "declined: local fix, the route-back items")
	redesignGate.Answers(
		wf.OnRoute(redesignTake, func(c wf.Ctx) wf.Edge[RedesignGate] {
			done, _ := codeSchedule(c)
			var incs []wf.Effect
			for range max(0, cycleOf(done+1)-c.Count(codeStepBackCycle)) {
				incs = append(incs, codeStepBackCycle.Inc())
			}
			return redesignEdge.With(incs...)
		}, redesignEdge, redesignEdge.With(codeStepBackCycle.Inc())),
		// A declined redesign on a forced round still was the cycle's
		// step-back.
		wf.OnRoute(redesignLocal, func(c wf.Ctx) wf.Edge[RedesignGate] {
			e := declinedScope
			if routeBackStepping(c) {
				e = declinedRouteBack
			}
			if done, last := codeSchedule(c); c.Count(stepBackValid) > 0 && fixDepthOf(c, depthP).StepBackForced(done, last) {
				return e.With(cycleTaken(c)...)
			}
			return e
		}, declinedScope, declinedRouteBack, declinedScope.With(codeStepBackCycle.Inc()), declinedRouteBack.With(codeStepBackCycle.Inc())),
	)

	// ------------------------------------------------ edges: S5.3, S5.4
	scopeAgent.Spec(tieredPromptFile(stateOf(d, "ScopeAgent"), SkillPrompt("super-auto/scope-filter-prompt.md"),
		wf.As("GOAL_AND_SCOPE", specArt), wf.As("CONFIRMED_FINDINGS", keysArt), wf.As("ROAST_REPORT", reportArt), wf.As("CLUSTERS", ledgerArt)),
		wf.Attempts(2, scopeAgent.To(codeExit.Check, "scope filter failed twice: no routes, a gap").Optional().With(degrade("scope"))).
			OnClass(wf.Blocked, scopeAgent.To(codeExit.Check, "scope filter blocked: no routes, a gap").Optional().With(degrade("scope"))), ScopeFilterResultCheck,
		scopeFilterIDsCheck(keys))
	scopeAgent.RouteCases(topNext[ScopeAgent, ScopeFilterResult](scopeAgent.To(scope, "filter returned")))

	// The dispositions are computed from the typed results; the round's lines
	// and its JSON record (read by Readiness's scope gate) are rendered from them.
	// A report result that cannot be read leaves no routes: a gap, and the loop exits.
	scope.Retry(wf.Attempts(1, scope.To(codeExit.Check, "scope result unreadable: no routes, a gap").Optional().With(degrade("scope"))).
		OnClass(wf.Blocked, scope.To(codeExit.Check, "scope record not written: a gap")))
	// A failed dispositions write (writer 5 among them) exits the loop through
	// the code-roast ledger exit, never past it.
	scopeDone := scope.To(punch.Cmd, "dispositions computed")
	scopeFiles := func(o topScopeOut) []wf.Effect {
		return []wf.Effect{
			coverageFileEffect(wf.KeyWith("scope-record", wf.Template("{slug}"), wf.Template("{round}")), inRecords(ScopeFilterPath), o.Record),
			coverageFileEffect(wf.KeyWith("scope-lines", wf.Template("{slug}"), wf.Template("{round}")), inRecords(ScopeOutPath), o.Lines),
		}
	}
	scope.Route(func(o topScopeOut, _ wf.Ctx) wf.Edge[ScopeFilter] {
		effs := scopeFiles(o)
		if o.Ledger != nil {
			effs = append(effs, ledgerWriteEffect(wf.KeyWith("ledger", "scope", wf.Template("{round}"), strconv.Itoa(o.Ledger.Seq)), *o.Ledger))
		}
		return scopeDone.With(effs...)
	}, scopeDone.With(append(scopeFiles(topScopeOut{}), ledgerWriteEffect(ledgerWriteKey("scope", "{round}", "{seq}"), NewLedger()))...))

	punch.Route(
		wf.On(ScopeProjected, punch.To(punchRead, "punch list projected")),
		wf.On(ScopeProjectGaps, punch.To(punchRead, "evidence gaps: retained")),
		wf.On(ScopeProjectBadInput, punch.To(codeExit.Check, "projection bad input: no routes, a gap").Optional().With(degrade("punch"))),
		wf.On(ScopeProjectNodeUnavailable, punch.To(codeExit.Check, "node unavailable: no routes, a gap").Optional().With(degrade("punch-node"))),
	)

	// ------------------------------------------------ edges: S5.5, S5.D, S5.R
	landingHistory = wf.NewCompute[CodeFixLandingHistory](d, func(c wf.Ctx) (codeFixLandingBatch, error) {
		return collectedLandings(c), nil
	})
	landingHistory.ThenTo(reenter, "accepted task ranges retained: relaunch code")
	reenter.Exits(
		wf.OnExit[CodeDrained](reenter.To(collect.Cmd, "drained: collect the review, then the next roast round").Optional().With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](reenter.To(landingHistory, "budget stop: retain task ranges")),
		wf.OnExit[CodeOutage](reenter.To(landingHistory, "outage stop: retain task ranges")),
		wf.OnExit[CodeBlocked](reenter.To(collect.Cmd, "blocked: collect with the stalled status").Optional().With(setCodeBuckets(true))),
		wf.OnExit[CodeConflictUnresolved](reenter.To(statusSnapshot, "requirement conflict: report with acceptance open").Optional().With(setCodeBuckets(true), setPhase(string(PhaseReport)))),
		wf.OnExit[CodeStalled](reenter.To(collect.Cmd, "stalled: collect with the stalled status").Optional().With(setCodeBuckets(true))),
	)
	// Once per run, growing with rounds: cap = 2 + roastCodeRound arrivals in the
	// run. One arrival per round plus the relaunches: two relaunches per run, as
	// S3 (arrivals 1..cap relaunch; the next collects with the stalled status).
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(roastCodeRound)), reenter.To(collect.Cmd, "relaunch bound spent: collect with the stalled status").Optional().With(setCodeBuckets(true)))

	// An applied cycle raises roastDesignRound once per amend roast it ran
	// (RedesignResult.AmendRounds).
	amendRounds := wf.NewCompute[AmendRounds](d, func(c wf.Ctx) (int, error) { return wf.ChildResult(c, redesignCode).AmendRounds, nil })
	reEnter := amendRounds.To(reenter, "amend applied: re-enter code")
	fixCarried := amendRounds.To(scopeAgent, "amend applied: plan the remaining compulsory code fixes")
	amendRounds.Route(func(rounds int, c wf.Ctx) wf.Edge[AmendRounds] {
		count := amendRoundIncs(roastDesignRound, rounds)
		if len(wf.ComputedOf(c, roundWork).Compulsory) != 0 {
			return fixCarried.With(count...)
		}
		return reEnter.With(count...)
	}, reEnter.With(roastDesignRound.Inc()), fixCarried.With(roastDesignRound.Inc()))
	type ScopeAmendmentHandback struct{}
	unfiled := redesignCode.To(codeExit.Check, "specs committed, beads not filed: the loop exits, redesign recorded").Optional().
		With(topSetField("roastCodeExit", "redesign-unfiled"))
	if scopeEnabled {
		amendmentResult := wf.NewCompute[ScopeAmendmentHandback](d, func(c wf.Ctx) (scopeAmendmentHold, error) {
			r := wf.ChildResult(c, redesignCode)
			note := "Scope grading held the checked amendment. See the amendment and scope receipts for the reviewed head and open work."
			if len(r.Filed) > 0 {
				note += " It had filed " + strings.Join(r.Filed, ", ") + " and reopened epic " + r.Reopened + "; their wiring was not written."
			}
			return scopeAmendmentHold{Held: r.Outcome == ScopeUnfiled, Note: note}, nil
		})
		hold := amendmentResult.To(statusSnapshot, "scope stopped the amendment: hand back with original findings open").
			With(scopeStopped.Inc(), setPhase(string(PhaseReport)))
		ordinary := amendmentResult.To(codeExit.Check, "ordinary unfiled amendment: existing ledger exit").
			Optional().With(topSetField("roastCodeExit", "redesign-unfiled"))
		amendmentResult.RouteCases(wf.Cases(func(o scopeAmendmentHold) bool { return o.Held }, landed,
			wf.OnRoute(true, func(c wf.Ctx) wf.Edge[ScopeAmendmentHandback] {
				return hold.With(topSetField("scopeGrade", wf.ComputedOf(c, amendmentResult).Note))
			}, hold.With(topSetField("scopeGrade", "{scopeGrade}"))), wf.On(false, ordinary)))
		amendmentResult.Retry(wf.Attempts(1, amendmentResult.To(stopStalled, "amendment scope hold could not be checked")).
			OnClass(wf.Blocked, amendmentResult.To(stopStalled, "amendment scope hold could not be recorded")))
		wf.NewArtifact[RunMD](amendmentResult, "run.md", inRecords(RunMDPath))
		unfiled = redesignCode.To(amendmentResult, "classify unfiled amendment or scope hold")
	}
	redesignCode.Exits(
		wf.OnExit[RedesignApplied](redesignCode.To(amendRounds, "amend applied: count its rounds")),
		wf.OnExit[RedesignAborted](redesignCode.To(scopeAgent, "aborted: local fix")),
		wf.OnExit[RedesignThrash](redesignCode.To(codeExit.Check, "thrash: the loop exits").Optional().With(topSetField("roastCodeExit", "thrash"))),
		wf.OnExit[RedesignUnfiled](unfiled),
	)
	// One redesign per cycle of the depth schedule, at most MaxFixDepthCycles
	// (CapThrashTest's StepBackAllowed keeps this edge a backstop).
	wf.MaxVisits(wf.Const(MaxFixDepthCycles), redesignCode.To(scopeAgent, "redesign budget spent: park, local fix"))

	// A filed scope replacement is checked at the report; the regressions
	// settle in the ledger either way (sw-cl86).
	var regressionDone wf.State = codeExit.Check
	regression.Exits(
		wf.OnExit[CodeDrained](regression.To(regressionDone, "regression pass done").Optional().With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](regression.To(regression, "budget stop: relaunch")),
		wf.OnExit[CodeOutage](regression.To(regression, "outage stop: relaunch")),
		wf.OnExit[CodeBlocked](regression.To(regressionDone, "blocked: reported at the gate").Optional().With(setCodeBuckets(true))),
		wf.OnExit[CodeConflictUnresolved](regression.To(statusSnapshot, "requirement conflict: report with acceptance open").Optional().With(setCodeBuckets(true), setPhase(string(PhaseReport)))),
		wf.OnExit[CodeStalled](regression.To(regressionDone, "stalled: reported at the gate").Optional().With(setCodeBuckets(true))),
	)
	// Arrivals 1..3 launch the regression pass (the launch and two relaunches).
	wf.MaxVisits(wf.Const(3), regression.To(regressionDone, "relaunch bound spent"))

	// ------------------------------------------------ edges: S5.G
	// Closing the "Gate: fix loop exited" bead, when the epic has one, releases the
	// final-SHA tasks. A moved base is absorbed with git merge (never a rebase) and
	// bounded conflict-agent attempts.
	// Nothing files the gate bead, so the close runs only when the epic has one:
	// a close with an empty id fails, and Skip would drop the edge's other effects.
	// The declared candidates carry the close for render and hash.
	closeGate := bd.Close(wf.KeyWith("gate", "fix-loop-exited", wf.Template("{slug}")), "{gateBead}", topGateTitle).
		WithTemplateArg(wf.Template("{gateBead}"), "id")
	// A failed gate close or phase write: nothing can move (stalled). On the
	// moved path AbsorbChecked reads the edge's outcome: a failed gate close
	// stalls, a failed absorb merge goes to the bounded conflict agent, and a clean
	// absorb goes straight to the sweep.
	absorbChk := wf.NewCompute[AbsorbChecked](d, func(c wf.Ctx) (absorbOutcome, error) {
		return absorbOf(wf.EdgeOutcome(c)), nil
	})
	toSweep := drift.To(sweepPrepare, "base unmoved")
	toConflict := drift.To(absorbChk, "base moved: absorb it").Optional()
	reportPhase := setPhase(string(PhaseReport))
	branch := topSkillBranchPrefix + "{slug}"
	attachForAbsorb := integrationAttach(wf.KeyOf("base-absorb-attach", "{slug}", "{baseTip}"), "{integrationWorktree}", branch)
	absorb := integrationMerge(wf.KeyWith("base-absorb", wf.Template("{slug}"), wf.Template("{baseTip}")), "{integrationWorktree}", "{base}", "", branch).
		WithTemplateArg(wf.Template("{integrationWorktree}"), "worktree").
		WithTemplateArg(wf.Template("{base}"), "commit")
	gateClose := func(c wf.Ctx) []wf.Effect {
		beads, err := wf.Observed(c, gateBeads)
		if err != nil || beadIDByTitle(beads, topGateTitle) == "" {
			return nil
		}
		return []wf.Effect{closeGate}
	}
	drift.RouteCases(wf.Cases(func(o topDrift) bool { return o.Drifted }, drifts,
		wf.OnRoute(false, func(c wf.Ctx) wf.Edge[FinalSHAGate] {
			return toSweep.With(append(gateClose(c), reportPhase)...)
		}, toSweep.With(closeGate, reportPhase)),
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FinalSHAGate] {
			effects := append([]wf.Effect{attachForAbsorb}, gateClose(c)...)
			return toConflict.With(append(effects, absorb)...)
		}, toConflict.With(attachForAbsorb, closeGate, absorb)),
	))
	absorbed := []wf.Effect{topSetField("baseAbsorbed", "{baseTip}"), setPhase(string(PhaseReport))}
	wf.RouteValue(absorbChk, absorbs,
		wf.On(absorbApplied, absorbChk.To(sweepPrepare, absorbAppliedLabel).Optional().With(absorbed...)),
		wf.On(absorbStalled, absorbChk.To(stalled.Cmd, "the integration branch check or gate close failed: nothing can move").Ends(endsStalled)),
		wf.On(absorbMerge, absorbChk.To(conflict, "the absorb merge failed: bounded conflict agent")),
	)
	// The agent is dispatched only when the keyed git.Merge failed; the runtime
	// aborted it and left no conflict markers, so the agent redoes the merge.
	conflict.Spec(tieredPromptFile(stateOf(d, "ConflictAgent"), SkillPrompt("super-auto/conflict-agent-prompt.md"), baseArt, wf.Bound("BASE", "{base}"),
		wf.Bound("INTEGRATION_BRANCH", branch), wf.Bound("WORKTREE", "{workspace}/{integrationWorktree}"), wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath))),
		wf.Attempts(2, conflict.To(stalled.Cmd, "conflicts unresolved: nothing can move")).
			OnClass(wf.Blocked, conflict.To(stalled.Cmd, "conflict agent blocked: nothing can move")),
		wf.Checkf("base-merge-result", func(o topConflictOut, _ wf.Ctx) error {
			if o.Resolved == nil {
				return errors.New("resolved must be an explicit boolean")
			}
			if !*o.Resolved && strings.TrimSpace(o.Reason) == "" {
				return errors.New("an aborted merge needs a reason describing what prevented resolution")
			}
			return nil
		}).Accepts(topConflictOut{Resolved: new(true)}).
			Accepts(topConflictOut{Resolved: new(false), Reason: "the requirements for a.go disagree"}).
			Refuses(topConflictOut{}, "resolved must be an explicit boolean").
			Refuses(topConflictOut{Resolved: new(false)}, "an aborted merge needs a reason describing what prevented resolution"))
	// An agent that verified its abort reports the unresolved conflict. Keep
	// the branch available for recovery without another merge or a finish action.
	conflict.RouteCases(wf.Cases(func(o topConflictOut) bool { return o.Resolved != nil && *o.Resolved }, resolvedE,
		wf.On(true, conflict.To(sweepPrepare, "base absorbed").Optional().With(absorbed...)),
		wf.On(false, conflict.To(statusSnapshot, "base merge aborted: report not ready").
			With(sweepFacts(SuiteMeasurement{Status: "unavailable"}), reportPhase)),
	))

	// ------------------------------------------------ edges: S6
	// No raw exit code authorizes repair or a green report. Timeout and
	// unavailable receipts still visit the producer boundary and fail closed.
	prepareRun := sweepPrepare.To(sweep, "suite measurement budget available")
	// A run whose work is done is never stalled by its own sweep (fix-loop-depth
	// §8): an unmeasured, invalid or unrepaired sweep goes on to the report,
	// whose status line says not ready and why, and the finish menu, where the
	// person decides. StopStalled is for a run where nothing can move.
	// It records the sweep UNAVAILABLE, so the report can never inherit an
	// earlier green line.
	prepareStop := sweepPrepare.To(statusSnapshot, "pending collection or suite budget exhausted: report it not ready").
		With(sweepFacts(SuiteMeasurement{Status: "unavailable"}), topSetField("sweepFix", "UNAVAILABLE measurement: suite budget exhausted or a collection pending; reported not ready"))
	prepareReuse := sweepPrepare.To(sweepRead, "re-read prior final green receipt against the current identity")
	sweepPrepare.RouteCases(wf.CasesOpen(func(sweepPreparation) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepPrepare] {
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
	suiteReceiptEdge := sweep.To(sweepRead, "validate measured pair")
	// A suite that cannot run twice is not measured: the report says not ready
	// (fix-loop-depth §8). Blocked (its receipt not persisted, or not applied
	// and not re-issued) is state the run cannot trust: it stalls.
	sweep.Retry(wf.Attempts(2, sweep.To(statusSnapshot, "suite failed to run twice: not measured, report it not ready").With(sweepFacts(SuiteMeasurement{Status: "unavailable"}))).
		OnClass(wf.Blocked, sweep.To(stalled.Cmd, "suite blocked: not measured")).
		// sw-y1sf: the engine cannot say whether the suite ran. Its measurement
		// is its own output, so nothing can re-check it: not measured, never
		// green.
		OnClass(wf.Uncertain, sweep.To(statusSnapshot, "suite run uncertain: not measured, report it not ready").With(sweepFacts(SuiteMeasurement{Status: "unavailable"}))))
	sweep.Route(func(receipt wf.RunResult, c wf.Ctx) wf.Edge[ReportSweep] {
		return suiteReceiptEdge.With(persistSuiteReceipt(receipt))
	}, suiteReceiptEdge.With(persistSuiteReceipt(wf.RunResult{})))

	sweepGreen := sweepRead.To(statusSnapshot, "green measured pair revalidated")
	sweepRed := sweepRead.To(sweepFix, "valid failing pair: diagnose without edits")
	// SweepMeasurementRead diagnoses only while the record holds fewer than two
	// invocations, and every repair adds one: two diagnoses per instance
	// (converge A3).
	wf.MaxVisits(wf.Const(2), sweepFix.To(statusSnapshot, "two sweep repairs spent: report it not ready"))
	sweepInvalid := sweepRead.To(statusSnapshot, "invalid, stale or exhausted measurement: report it not ready")
	sweepRead.RouteCases(wf.CasesOpen(func(sweepSuiteRead) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepMeasurementRead] {
		check, _ := measurementValue(c)
		check.Record.FinalGreen = false
		facts := []wf.Effect{persistSweepRepair(check.Record), sweepFacts(check.Measurement), topSetField("sweepFix", sweepRepairSummary(check.Record, check.Measurement))}
		if !sweepReadValid(check, c.Param(suiteCommand)) {
			status := "invalid"
			if check.Measurement.Status == "unavailable" || check.Receipt.Exit == 124 || check.Receipt.Exit == 125 || check.Receipt.Exit == 126 || check.Receipt.Exit == 127 {
				status = "unavailable"
			}
			// A dirty tree is then named, with its paths read from disk, in
			// run.md's sweep line and sweepFix (and so in the report's status
			// qualifiers).
			const fix = "INVALID or unavailable measurement; repair/report blocked"
			facts := append([]wf.Effect{persistSweepRepair(check.Record), sweepFacts(SuiteMeasurement{Status: status}), topSetField("sweepFix", fix)},
				sweepDirtyFacts(sweepFactOf(status), fix, check.Measurement.Before, check.Measurement.After, check.Source.Current)...)
			return sweepInvalid.With(facts...)
		}
		if sweepIdentityUnchanged(check, wf.ComputedOf(c, sweepPrepare).Reuse) {
			return sweepInvalid.With(persistSweepRepair(check.Record), sweepFacts(SuiteMeasurement{Status: "invalid"}), topSetField("sweepFix", "INVALID unchanged post-repair identity"))
		}
		if check.Measurement.Status == "pass" {
			check.Record.FinalGreen = true
			facts[0] = persistSweepRepair(check.Record)
			return sweepGreen.With(facts...)
		}
		if (!scopeEnabled || c.Count(scopeStopped) == 0) && check.Measurement.Status == "fail" && len(check.Record.Measurements) <= 2 && len(check.Record.Invocations) < 2 && c.Count(collectionGaps) == 0 {
			return sweepRed.With(facts...)
		}
		return sweepInvalid.With(facts...)
	}, sweepGreen.With(persistSweepRepair(sweepRepairRecord{}), sweepFacts(SuiteMeasurement{}), topSetField("sweepFix", "")),
		sweepRed.With(persistSweepRepair(sweepRepairRecord{}), sweepFacts(SuiteMeasurement{}), topSetField("sweepFix", "")),
		sweepInvalid.With(persistSweepRepair(sweepRepairRecord{}), sweepFacts(SuiteMeasurement{}), topSetField("sweepFix", "")))).Otherwise(sweepInvalid))
	sweepFix.Spec(tieredPromptFile(stateOf(d, "SweepFix"), SkillPrompt("super-auto/sweep-fix-prompt.md"), runBriefInput(briefFixer), codeLedgerArt, wf.Out(sweepRead), wf.Bound("SUITE_COMMAND", "{suite-command}"), wf.Bound("WORKTREE", "{workspace}/{integrationWorktree}"), wf.Bound("SPEC_FILE_PATH", inWorktree(SpecPath)), wf.Bound("MEASUREMENT", inRecords("suite-receipt.json"))), wf.Attempts(2, sweepFix.To(stalled.Cmd, "diagnosis unavailable")).
		OnClass(wf.Blocked, sweepFix.To(stalled.Cmd, "sweep fix blocked: diagnosis unavailable")))
	sweepFix.RouteCases(topNext[SweepFix, sweepFixSubmission](sweepFix.To(diagnosis, "diagnosis only; re-read the receipt before filing")))
	var filedCheck *wf.Compute[SweepRepairGated, gateOut]
	if scopeEnabled {
		filedCheck = scopeGraphGateState[SweepRepairGated, SweepRepairGateRepair](d, "{epicId}", repairBeads, stalled.Cmd, scopeGraph, graphObligation)
	} else {
		filedCheck = graphGateState[SweepRepairGated, SweepRepairGateRepair](d, "{epicId}", repairBeads, stalled.Cmd, graphObligation)
	}
	wf.Consumes(filedCheck, sweepRepairArt)
	noRepair := diagnosis.To(statusSnapshot, "no eligible repair or regression: report it not ready")
	noRepairEffects := func(record sweepRepairRecord) []wf.Effect {
		return []wf.Effect{persistSweepRepair(record), topSetField("sweepFix", "no eligible repair; diagnosis retained in sweep-repair.json")}
	}
	sweepEffects := func(c wf.Ctx, record sweepRepairRecord, groups []sweepCause) []wf.Effect {
		epic := epicOf(c)
		invocation := repairInvocation(record)
		record.Pending = invocation
		effects := []wf.Effect{persistSweepRepair(record), topSetField("sweepFix", invocation+" · reviewed repair pending"),
			bd.UpdateStatus(wf.KeyOf("sweep-reopen", epic, invocation), epic, bd.Open)}
		for _, issue := range sweepRepairIssues(epic, invocation, groups, scopeEnabled) {
			effects = append(effects, bd.Create(bd.IssueKey("sp:"+epic, issue.Title), issue))
		}
		return effects
	}
	sweepBead0 := []wf.Effect{
		bd.UpdateStatus(wf.KeyOf("sweep-reopen", "{epicId}", "{invocationId}"), "{epicId}", bd.Open),
		bd.Create(bd.IssueKey("sp:{epicId}", "sweep-{invocationId}: {finding.title}"), designIssueIn("{epicId}", "sweep-{invocationId}: {finding.title}", "{finding.description}", "sp:{epicId}")),
	}
	if scopeEnabled {
		var revision *wf.Compute[ScopeReviseSweep, sweepScopeRevision]
		idOf := func(c wf.Ctx, original topSweepFixOut) string {
			return topScopeDigest(struct {
				Prior     sweepRepairRecord
				Diagnosis topSweepFixOut
			}{sweepReadOf(c).Record, original})
		}
		sweepEffective = func(c wf.Ctx) topSweepFixOut {
			original := sweepProposal(c)
			revised := wf.ComputedOf(c, revision)
			if revised.Original == idOf(c, original) {
				return revised.Batch
			}
			return original
		}
		gate, apply := topScopeGate[ScopeGradeSweep, ScopeApplySweep](d, gradeChild, func(c wf.Ctx) ScopeGradeInput {
			out := scopeRequest(c, "before-report-sweep-filing")
			prior := sweepReadOf(c).Record
			diagnosed := sweepEffective(c)
			groups := repairGroups(prior, diagnosed)
			var work []ScopeGradeWork
			for _, group := range groups {
				projected := topScopeSweepWork(group, epicOf(c))
				work = append(work, projected)
				if group.Work == "" || len(group.Paths) == 0 {
					out.UnresolvedIDs = append(out.UnresolvedIDs, projected.ID)
				}
			}
			if len(groups) == 0 {
				out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultSweepCandidate)
			}
			out = topScopeProposal(out, struct {
				Epic      string
				Prior     sweepRepairRecord
				Diagnosis topSweepFixOut
				Groups    []sweepCause
			}{epicOf(c), prior, diagnosed, groups}, work)
			return topScopeRepairDiff(c, scopePatch, out)
		}, roastHead, scopeSpec, scopePatch, scopeReplacementRecord)
		grade := diagnosis.To(gate, "grade the exact measured sweep repair batch")
		diagnosis.RouteCases(wf.CasesOpen(func(topSweepFixOut) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepDiagnosis] {
			out, _ := diagnosisValue(c)
			check := sweepReadOf(c)
			if !check.Usable || c.Count(collectionGaps) > 0 || c.Count(scopeStopped) > 0 || len(repairGroups(check.Record, out)) == 0 {
				return noRepair.With(noRepairEffects(diagnosedRepairRecord(check.Record, out))...)
			}
			return grade
		}, grade, noRepair.With(noRepairEffects(sweepRepairRecord{})...))).Otherwise(noRepair))
		file := apply.To(filedCheck, "scope-approved cause-grouped sweep repairs filed")
		stop := apply.To(statusSnapshot, "scope decision holds the sweep repair for hand-back").With(scopeStopped.Inc())
		// An out-of-scope verdict returns the diagnosis to SweepFix once with
		// the grader's gaps, then hands back (sw-65vl).
		sweepVerdict := apply.SendBack(sweepFix, "nothing in the sweep repair is in scope: revise the diagnosis",
			func(o topScopeDecision) []string { return scopeVerdictReasons(o.Output) }, wf.Const(1),
			stop.With(topSetField("scopeGrade", "Scope grading found nothing in the sweep repair within the request, after the diagnosis was revised once. See the scope receipts.")))
		revision = wf.NewCompute[ScopeReviseSweep](d, func(c wf.Ctx) (sweepScopeRevision, error) {
			current := sweepEffective(c)
			next, err := reviseTopScopeSweep(wf.ComputedOf(c, apply), sweepReadOf(c).Record, current, epicOf(c))
			if err == nil && topScopeDigest(current) == topScopeDigest(next) {
				err = fmt.Errorf("scope correction did not change the measured repair work")
			}
			return sweepScopeRevision{Original: idOf(c, sweepProposal(c)), Batch: next}, err
		})
		revision.ThenTo(gate, "grade the bounded sweep replacement and retained causes")
		wf.Measure(revision, "Each sweep correction consumes a distinct committed receipt under the shared redirect budget.")
		unresolved := revision.To(statusSnapshot, "no safe scope correction for the sweep repair").With(scopeStopped.Inc())
		revision.Retry(wf.Attempts(1, unresolved).OnClass(wf.Unavailable, unresolved).
			OnClass(wf.Blocked, revision.To(stopRestart, "scope repair hold could not be recorded")))
		correct := apply.To(revision, "replace only the scope-disapproved sweep work")
		apply.Route(func(o topScopeDecision, c wf.Ctx) wf.Edge[ScopeApplySweep] {
			prior := sweepReadOf(c).Record
			diagnosed := sweepEffective(c)
			groups := repairGroups(prior, diagnosed)
			issues := sweepRepairIssues(epicOf(c), repairInvocation(prior), groups, scopeEnabled)
			var filed []scopeFiledReplacement
			for i, group := range groups {
				if group.ScopeRepair == nil || len(issues) == 0 {
					continue
				}
				if len(issues) == 1 {
					i = 0 // The second sweep invocation coalesces its causes into one bead.
				}
				issue := issues[i]
				filed = append(filed, scopeFiledRepair(issue.Title, issue.Description, group.ScopeRepair)...)
			}
			if o.Redirect {
				return correct.With(scopeRepairHold(o, filed))
			}
			if !o.Approved {
				if scopeVerdictStop(o.Output) {
					return sweepVerdict.With(scopeRepairHold(o, filed))
				}
				return stop.With(scopeRepairHold(o, filed))
			}
			effects := scopeRepairFiling(o, filed, scopeRepairPending, scopeRepairRecorded(c, scopeReplacementRecord))
			return file.With(append(effects, sweepEffects(c, diagnosedRepairRecord(prior, diagnosed), groups)...)...)
		}, file.With(sweepBead0...), correct.With(topSetField("scopeGrade", "{scopeGrade}")), stop.With(topSetField("scopeGrade", "{scopeGrade}")),
			sweepVerdict.With(topSetField("scopeGrade", "{scopeGrade}")))
		apply.Retry(wf.Attempts(1, stop).OnClass(wf.Unavailable, stop).OnClass(wf.Blocked, stop))
	} else {
		fileRepair := diagnosis.To(filedCheck, "cause-grouped sweep repairs filed")
		diagnosis.RouteCases(wf.CasesOpen(func(topSweepFixOut) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepDiagnosis] {
			out, _ := diagnosisValue(c)
			check := sweepReadOf(c)
			groups := repairGroups(check.Record, out)
			record := diagnosedRepairRecord(check.Record, out)
			if !check.Usable || c.Count(collectionGaps) > 0 || len(groups) == 0 {
				return noRepair.With(noRepairEffects(record)...)
			}
			return fileRepair.With(sweepEffects(c, record, groups)...)
		}, fileRepair.With(sweepBead0...), noRepair.With(noRepairEffects(sweepRepairRecord{})...))).Otherwise(noRepair))
	}
	wf.Consumes(repairBeads, epicArt, sweepRepairArt)
	recorded := repairBeads.To(repairIntent, "actual sweep bead IDs recorded")
	repairBeads.RouteCases(wf.CasesOpen(func(sweepRepairRecord) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepRepairBeads] {
		record, _ := repairBeadsValue(c)
		return recorded.With(persistSweepRepair(record), topSetField("sweepFix", fmt.Sprintf("initial failures=%d; beads=%s; %s pending", record.InitialFailures, strings.Join(record.BeadIDs, ","), record.Pending)))
	}, recorded.With(persistSweepRepair(sweepRepairRecord{}), topSetField("sweepFix", "{sweepFix}")))).Otherwise(recorded))
	// sw-y1sf: when the engine cannot say whether the intent ran, a typed
	// read decides: the run's latest collection record for this invocation
	// exists and is pending (what the intent leaves). Otherwise the
	// invocation stalls with the cause.
	intentRead := shell.Observe(shell.Run("node", "-e", sweepIntentRecheckScript, inRecords(RunMDPath), "{invocationId}", "{assets}/super-auto/scripts/collection-records.cjs", "{predecessor}").In("{workdir}"))
	intentRecheck := wf.NewCompute[SweepRepairIntentRecheck](d, func(c wf.Ctx) (uncertainRecheck, error) {
		return recheckOf(c, intentRead, "pending collection record uncertain")
	}).Observes(intentRead)
	repairIntent.Retry(wf.Attempts(2, repairIntent.To(stalled.Cmd, "collection intent failed twice: invocation blocked")).
		OnClass(wf.Blocked, repairIntent.To(stalled.Cmd, "collection intent blocked: invocation blocked")).
		OnClass(wf.Uncertain, repairIntent.To(intentRecheck, "collection intent uncertain: re-check the pending record")))
	routeRecheck(intentRecheck, repairCode, stalled.Cmd, "re-check: the pending record is there", "re-check: no pending record for the invocation", endsStalled)
	repairIntent.RouteCases(wf.CasesOpen(func(r wf.RunResult) bool { return r.Exit == 0 }, wf.On(true, repairIntent.To(repairCode, "collection intent retained"))).Otherwise(repairIntent.To(stalled.Cmd, "unsettled collection blocks invocation").Ends(endsStalled)))
	repairCode.Exits(
		wf.OnExit[CodeDrained](repairCode.To(repairCollect.Cmd, "reviewed sweep repair settled").Optional().With(setCodeBuckets(false))),
		wf.OnExit[CodeBudget](repairCode.To(repairCollect.Cmd, "repair budget stop: collect").Optional().With(setCodeBuckets(true))),
		wf.OnExit[CodeOutage](repairCode.To(repairCollect.Cmd, "repair outage: collect").Optional().With(setCodeBuckets(true))),
		wf.OnExit[CodeBlocked](repairCode.To(repairCollect.Cmd, "repair blocked: collect").Optional().With(setCodeBuckets(true))),
		wf.OnExit[CodeConflictUnresolved](repairCode.To(statusSnapshot, "requirement conflict: report with acceptance open").Optional().With(setCodeBuckets(true), setPhase(string(PhaseReport)))),
		wf.OnExit[CodeStalled](repairCode.To(repairCollect.Cmd, "repair stalled: collect").Optional().With(setCodeBuckets(true))),
	)
	repairCollect.Route(wf.On(CollectPreserved, repairCollect.To(repairSettled, "review collection complete")), wf.On(CollectBadInput, repairCollect.To(stalled.Cmd, "invalid repair collection").Ends(endsStalled)), wf.On(CollectGaps, repairCollect.To(stalled.Cmd, "repair collection gaps block further invocation").Ends(endsStalled)), wf.On(CollectNodeUnavailable, repairCollect.To(stalled.Cmd, "repair collection unavailable").Ends(endsStalled)))
	repairResweep := repairSettled.To(sweepPrepare, "remeasure unified suite after settled repair")
	repairSettled.RouteCases(wf.CasesOpen(func(sweepRepairRecord) bool { return true }, wf.OnRoute(true, func(c wf.Ctx) wf.Edge[SweepRepairSettled] {
		record, _ := settledValue(c)
		return repairResweep.With(persistSweepRepair(record), topSetField("sweepFix", record.Invocations[len(record.Invocations)-1]+" · collected; remeasurement required"))
	}, repairResweep.With(persistSweepRepair(sweepRepairRecord{}), topSetField("sweepFix", "")))).Otherwise(repairResweep))
	repairSettled.Retry(wf.Attempts(1, repairSettled.To(stalled.Cmd, "SweepRepairSettled failed x1")).
		OnClass(wf.Blocked, repairSettled.To(stalled.Cmd, "settled repair record not written: stalled")))

	var statusNext wf.State = reportInputs
	if scopeEnabled {
		statusNext = scopeRepairReview(d, observeScopeReplacement(), roastHead, gateBeads, epicOf, func(c wf.Ctx) []TaskLanding {
			var accepted []TaskLanding
			for _, result := range codeResultsLatestFirst(c) {
				accepted = append(accepted, result.Landings...)
			}
			return append(accepted, collectedLandings(c).Landings...)
		}, reportInputs)
	}
	statusSnapshot.Retry(wf.Attempts(2, statusSnapshot.To(statusNext, "status snapshot failed twice: context modes unverified")).
		OnClass(wf.Blocked, statusSnapshot.To(statusNext, "status snapshot blocked: context modes unverified")).
		// sw-y1sf: the engine cannot say whether the snapshot step ran (it runs
		// true; the snapshot is the success edge's). Take the success edge's
		// effect, so the snapshot is still written; its reader (statusFile,
		// contextGapsText) reports a missing one as a context gap.
		OnClass(wf.Uncertain, statusSnapshot.To(statusNext, "status snapshot step uncertain: snapshot written").With(wf.StatusSnapshot(wf.KeyOf("status-snapshot", "{run}"), inRecords(statusFileName), true))))
	statusSnapshot.RouteCases(wf.CasesOpen(func(r wf.RunResult) bool { return r.Exit == 0 }, wf.On(true, statusSnapshot.To(statusNext, "status snapshot written").With(wf.StatusSnapshot(wf.KeyOf("status-snapshot", "{run}"), inRecords(statusFileName), true)))).Otherwise(statusSnapshot.To(statusNext, "status snapshot unavailable: context modes unverified")))
	toDraft := reportInputs.To(head, "report inputs computed")
	reportInputs.RouteCases(wf.CasesOpen(func(topReportInputs) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[ReportInputs] {
			out, _ := reportInputsValue(c)
			return toDraft.With(writeReadiness(out.Readiness))
		}, toDraft.With(writeReadiness(FinalReview{})))).Otherwise(toDraft))
	reportInputs.Retry(wf.Attempts(1, reportInputs.To(stalled.Cmd, "readiness facts unreadable")).OnClass(wf.Unavailable, reportInputs.To(stalled.Cmd, "readiness facts unavailable")).
		OnClass(wf.Blocked, reportInputs.To(stalled.Cmd, "readiness record not written: stalled")))
	head.Retry(wf.Attempts(1, head.To(stalled.Cmd, "run branch head unreadable")).OnClass(wf.Unavailable, head.To(stalled.Cmd, "run branch head unavailable")))
	headRead := head.To(render, "tip observed: render the report")
	head.RouteCases(wf.CasesOpen(func(topReportHead) bool { return true }, wf.On(true, headRead)).Otherwise(headRead))
	render.Retry(wf.Attempts(1, render.To(stalled.Cmd, "report inputs unreadable")).OnClass(wf.Unavailable, render.To(stalled.Cmd, "report inputs unavailable")).
		OnClass(wf.Blocked, render.To(stalled.Cmd, "report not written: stalled")))
	rendered := render.To(reportPair, "report rendered: write report.md")
	baseConflictReported := render.To(baseConflictHandback, "unresolved base merge: write a partial handback")
	conflictReported := render.To(stalled.Cmd, "unresolved requirement or scope decision: hand back with acceptance open").Ends(endsBlocked)
	scopeReported := render.To(stalled.Cmd, "scope grading handed the work back: report with acceptance open").Ends(endsScopeHold)
	render.RouteCases(wf.CasesOpen(func(topReportOut) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[ReportRender] {
			out, _ := renderValue(c)
			if baseConflictReason(c) != "" {
				return baseConflictReported.With(writeReport(out.Report), writeHandback(out.Handback), setPhase(string(PhaseDone)))
			}
			if unresolvedCodeConflict(c) != "" {
				return conflictReported.With(writeReport(out.Report), writeHandback(out.Handback))
			}
			if scopeEnabled && c.Count(scopeStopped) > 0 {
				return scopeReported.With(writeReport(out.Report), writeHandback(out.Handback))
			}
			return rendered.With(writeReport(out.Report), writeHandback(out.Handback))
		}, rendered.With(writeReport(""), writeHandback("")), conflictReported.With(writeReport(""), writeHandback("")),
			scopeReported.With(writeReport(""), writeHandback("")),
			baseConflictReported.With(writeReport(""), writeHandback(""), setPhase(string(PhaseDone))))).Otherwise(rendered))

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
		wf.OnExit[FinishMerged](finish.To(done, "merged").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishPR](finish.To(done, "pull request opened").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishKept](finish.To(done, "kept").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishHandedOff](finish.To(done, "handed off to the coordinator").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishDiscarded](finish.To(done, "discarded").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishStalled](finish.To(stopStalled, "suite failed at finish: --stalled finish")),
	)

	// ------------------------------------------------ autonomy policy
	// One answer per policy-answerable gate declared here. The finish menu (the
	// merge into base) is reserved inside Finish() and has no rule (invariant 4).
	auto := wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true)
	d.SetPolicy(wf.Policy(
		wf.PolicyAnswer(stale, staleFollow, auto).Park("plugin cache newer than the loaded skill; following the cached skill source"),
		wf.PolicyAnswer(redesignGate, redesignTake, auto).Park("step-back recommended a redesign cycle; taken without asking"),
		codeExit.Policy,
	))

	return d
}

// ownRunListed reports whether the worktree list holds this slug's own run
// branch. Other super-auto/* branches belong to other runs and never count.
func ownRunListed(branches []string, slug string) bool {
	return slices.Contains(branches, topSkillBranchPrefix+slug)
}

// filedUnder reports whether bead b was filed for ledger entry ref under the
// event of Seq seq: its record's entry, or an entry line of a bead filed
// before the record.
func filedUnder(b bd.Issue, ref string, seq int) bool {
	es, err := beadEntries(b)
	return err == nil && slices.Contains(es, spEntry{Ref: ref, Seq: seq})
}

// unlandedKeysJSON is the fix-unlanded-keys file's content: keys as a JSON
// array, one line.
func unlandedKeysJSON(keys []string) string {
	raw, err := json.Marshal(append([]string{}, keys...))
	if err != nil {
		panic(err) // a []string always encodes
	}
	return string(raw) + "\n"
}
