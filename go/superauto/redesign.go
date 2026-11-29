package superauto

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// ConflictAmendment carries the decision that scopes one requirement-conflict amendment.
type ConflictAmendment struct {
	ID                    string   `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	CanonicalRefs         []string `json:"canonicalRefs"`
	AcceptedReading       string   `json:"acceptedReading"`
	Rationale             string   `json:"rationale"`
	Condition             string   `json:"condition"` // the exceptional trigger reported by Triage
	SupportedCondition    string   `json:"supportedCondition"`
	ExceptionalLimitation string   `json:"exceptionalLimitation"`
	Evidence              string   `json:"evidence"`
	AffectedTasks         []string `json:"affectedTasks"`
}

// The redesign cycle (lane A §3 row S5.D; resume.md "Redesign cycle replay";
// D2 Amend Mode). Shared by the design and code loops: the caller passes the
// LoopKind and the cycle number K in RedesignInput.
//
// The release records the cycle as `redesign-<loop>-<K>` in run.md with seven
// states: started, amend-checked, specs-committed, beads-filed, applied,
// aborted, thrash. Each is a state of this Def below; the marker type name
// stands for the token (Started = started, ...; the three outcomes are the
// RedesignApplied, RedesignAborted and RedesignThrash terminals). Two extra
// states: AmendRoast sits between beads-filed and applied (the amend design
// roast the release runs as part of the `beads-filed` replay, "applied is
// written only after these remaining steps", modelled as a Sub), and the
// RedesignUnfiled terminal ends a cycle whose specs commit landed but whose
// bead filing was exhausted. Past the specs commit nothing aborts.
//
// Idempotent replay is by state, never by inferring a state from output files
// (resume.md): redesignReplay names, per state, what the executor does when it
// resumes a record found in that state. Keys below carry {loop} and {cycle}
// placeholders that the executor fills from RedesignInput.

// redesignReplay is the replay action of each of the seven states, keyed by the
// release's state token (resume.md lines 73-83).
var redesignReplay = map[string]string{
	"started":         "with an amend file and a spec diff run amend-check; exit 0 continues at the commit, exit 3 restores the specs (git checkout HEAD -- specs) and re-runs Amend Mode, exit 2 fixes the call and re-runs without restoring; with no amend file restore and re-run Amend Mode",
	"amend-checked":   "if git diff --quiet lastGood HEAD -- specs exits 1 the commit already landed: rewrite the state to specs-committed and go on without re-running amend-check; otherwise re-run amend-check (exit 3 restores the specs and writes `aborted — amend rejected on resume`)",
	"specs-committed": "file only the work items whose titles are missing from the beads labelled sp:redesign-<loop>-<K>",
	"beads-filed":     "write any missing dispute line, run the coverage-amend round unless its approvals line exists, then replay the amend design roast by its designRoast sub-state; applied is written only after these steps",
	"applied":         "nothing to replay; the loop continues from its other records",
	"aborted":         "the round runs local; first finish the abort: park the degraded-verdict unless parked already holds it, remove this round's dissolved@r<N> lines from the overrides file and rebuild the ledger",
	"thrash":          "nothing to replay (thrash — lastGood breach); the loop continues from its other records",
}

// redesignStates maps each state token to the marker type name of its state in
// the Def (wf state names derive from marker type names).
var redesignStates = map[string]string{
	"started":         "Started",
	"amend-checked":   "AmendChecked",
	"specs-committed": "SpecsCommitted",
	"beads-filed":     "BeadsFiled",
	"applied":         "RedesignApplied",
	"aborted":         "RedesignAborted",
	"thrash":          "RedesignThrash",
}

// StartStatus is what the Amend Mode designer reports after its pre-amend check.
type StartStatus string

// The StartStatus values.
const (
	AmendWritten   StartStatus = "amend-written"   // amend file and spec diff exist
	LastGoodBreach StartStatus = "lastgood-breach" // the spec already moved past lastGood: thrash
)

// StartStatuses lists every StartStatus.
var StartStatuses = []StartStatus{AmendWritten, LastGoodBreach}

// AmendDraft is the Amend Mode designer's output (output of Started).
type AmendDraft struct {
	Status   StartStatus `json:"status"`
	LastGood string      `json:"lastGood" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$" maxlen:"1000"` // HEAD before the amendment, recorded in redesign-<loop>-<K>
	Amend    AmendRecord `json:"amend"`
	// The ledger (spec I2, writer 4): Claimed names the work-item entry ids the
	// amend fixes, Deferrals the ones it sets aside with a classed reason. They
	// are written after the specs commit, so a restored amend claims nothing.
	Claimed   []string      `json:"claimed,omitempty" maxlen:"1000"`
	Deferrals []fixDeferral `json:"deferrals,omitempty"`
}

// amendItemsOut is the work and tracker context for one amendment attempt.
type amendItemsOut struct {
	ScopeTracker trackerBaseline `json:"scopeTracker,omitempty"`
	RecordStem   string          `json:"amendRecordStem" pattern:"^amend-[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	BeadLabel    string          `json:"amendBeadLabel" pattern:"^sp:redesign-[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	EffectPart   string          `json:"amendEffectPart" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	ConflictID   string          `json:"amendConflictID" pattern:"^([A-Za-z0-9][A-Za-z0-9._:-]*)?$"`
	ConflictBase string          `json:"amendConflictBase,omitempty" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$"`
	Items        string          `json:"items"`
	// Open is the canonical open set for the designer and amend-check. The
	// initial code-loop attempt uses its Markdown ledger. Every follow-up
	// uses only the frozen design findings selected by the scoped roast.
	Open string `json:"open,omitempty"`
	// Sweeps are the run's open Integration sweep beads, comma-separated.
	// amend-check --sweeps warns on a record whose supersedes: lines would
	// leave the epic with none (r1-sol), and BeadsFiled drops those lines
	// (dropAbsorbedSupersedes): the sweep consumes every leaf and is
	// not amend work.
	Sweeps string `json:"amendSweeps" pattern:"^([A-Za-z0-9][A-Za-z0-9._:-]*(,[A-Za-z0-9][A-Za-z0-9._:-]*)*)?$"`
	// Closed are the tree's closed beads, comma-separated, each <id> or
	// <id>><replacement> (its supersedes link). amend-check --closed warns on
	// a supersedes: line naming one and BeadsFiled drops it (r1-sol rewind2:
	// a route-back round re-listed the beads round 1 had superseded).
	Closed string `json:"amendClosed" pattern:"^([A-Za-z0-9][A-Za-z0-9._:-]*(>[A-Za-z0-9][A-Za-z0-9._:-]*)?(,[A-Za-z0-9][A-Za-z0-9._:-]*(>[A-Za-z0-9][A-Za-z0-9._:-]*)?)*)?$"`
}

// amendClosedList is the --closed list of the gate tree: every closed bead of the
// epic, with its replacement when a supersedes link names one.
func amendClosedList(gt gateTree) string {
	var out []string
	for _, b := range gt.Beads {
		if b.open() || b.ID == "" {
			continue
		}
		if b.superseded() {
			out = append(out, b.ID+">"+b.SupersededBy)
		} else {
			out = append(out, b.ID)
		}
	}
	return strings.Join(out, ",")
}

// dropAbsorbedSupersedes drops the supersedes mappings the run absorbs
// instead of refusing the record; amend-check warns on the same lines and
// passes it. It runs at BeadsFiled only, after the identity repairs.
//   - A mapping whose old bead is already closed supersedes nothing. A replay
//     of this plan's own filing sees the beads it superseded closed by design:
//     the mapping stays only when the tracker holds the actual supersedes link
//     from the old bead (links, supersedeLinks of the gate's tree read) to the
//     replacement this cycle filed under the work item's parent. A filed
//     replacement of the same title proves creation, not who closed the old
//     bead: a bead closed by anything else is dropped, or bd would write the
//     link onto it.
//   - Mappings that together would leave the epic with no open Integration
//     sweep: the sweep consumes every leaf and is not amend work, so every
//     mapping of an open sweep is dropped and the sweep stays open.
func dropAbsorbedSupersedes(plan BeadPlan, tree, existing []bd.Issue, links map[string]string, in RedesignInput) (BeadPlan, []string) {
	var repairs []string
	var kept []beadReplacement
	for _, r := range plan.Supersedes {
		replacement := filedReplacementID(plan, existing, r.Replacement, in)
		own := replacement != "" && links[r.Old] == replacement
		if i := slices.IndexFunc(tree, func(b bd.Issue) bool { return b.ID == r.Old }); !own && i >= 0 && tree[i].Status == bd.Closed {
			repairs = append(repairs, fmt.Sprintf("supersedes %s: already closed; dropped", r.Old))
			continue
		}
		kept = append(kept, r)
	}
	superseded := func(id string) bool {
		return slices.ContainsFunc(kept, func(r beadReplacement) bool { return r.Old == id })
	}
	if open := openSweeps(tree, in.EpicID); len(open) > 0 && !slices.ContainsFunc(open, func(id string) bool { return !superseded(id) }) {
		kept = slices.DeleteFunc(kept, func(r beadReplacement) bool { return slices.Contains(open, r.Old) })
		repairs = append(repairs, fmt.Sprintf("supersedes %s: would leave %s with no open Integration sweep; dropped", strings.Join(open, ", "), in.EpicID))
	}
	plan.Supersedes = kept
	return plan, repairs
}

// supersedeLinks are the tracker's supersedes links of gt: each superseded
// bead's id to its replacement's.
func supersedeLinks(gt gateTree) map[string]string {
	links := map[string]string{}
	for _, b := range gt.Beads {
		if b.superseded() {
			links[b.ID] = b.SupersededBy
		}
	}
	return links
}

// closedWithFiledReplacement reports whether plan has a supersedes mapping
// whose old bead is closed and whose replacement this cycle already filed:
// the one case dropAbsorbedSupersedes decides on the tracker's links.
func closedWithFiledReplacement(plan BeadPlan, tree, existing []bd.Issue, in RedesignInput) bool {
	return slices.ContainsFunc(plan.Supersedes, func(r beadReplacement) bool {
		return slices.ContainsFunc(tree, func(b bd.Issue) bool { return b.ID == r.Old && b.Status == bd.Closed }) &&
			filedReplacementID(plan, existing, r.Replacement, in) != ""
	})
}

// twoOpenSweeps refuses an epic with more than one open Integration sweep:
// the tree was invalid before the amendment touched anything (an epic keeps
// exactly one sweep, and the wiring cannot tell which one consumes the new
// work), so the cycle stops at AmendItems, before the designer runs and before
// the specs commit.
func twoOpenSweeps(open []string, epic string) error {
	if len(open) < 2 {
		return nil
	}
	return fmt.Errorf("epic %s has %d open Integration sweeps (%s): an epic keeps exactly one, and the amendment's work cannot be wired to two; close the extra sweep, then run the redesign again", epic, len(open), strings.Join(open, ", "))
}

// openSweeps are the open Integration sweeps of epic in tree. The tree is
// a root-label list, and a copied label does not establish ownership: a sweep
// counts only when its parent chain reaches epic.
func openSweeps(tree []bd.Issue, epic string) []string {
	under := descendsFrom(tree, epic)
	var ids []string
	for _, b := range tree {
		if isSweep(b) && b.Status != bd.Closed && under(b.ID) {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

// descendsFrom reports whether an id is epic or reaches it through the
// parent fields of tree.
func descendsFrom(tree []bd.Issue, epic string) func(string) bool {
	byID := make(map[string]bd.Issue, len(tree))
	for _, b := range tree {
		if b.ID != "" {
			byID[b.ID] = b
		}
	}
	return func(id string) bool {
		seen := map[string]bool{}
		for id != epic {
			if id == "" || seen[id] {
				return false
			}
			seen[id] = true
			b, ok := byID[id]
			if !ok {
				return false
			}
			id = b.Parent
		}
		return epic != ""
	}
}

// amendOpenHeader opens every canonical open set, so a set with no items is
// still a published file: amend-check reads a present file as the whole open
// set and falls back to the Markdown ledger only when it is absent.
const amendOpenHeader = "#\tamend open set: one open item per line, its id then its keys\n"

// amendOpenFile renders the canonical open set amend-check's --open reads:
// the header, then one open item per line, its id then each of its keys,
// tab-separated (a tab or newline inside a key is a space). An entry with no
// keys is its id alone.
func amendOpenFile(entries []LedgerEntry) string {
	var b strings.Builder
	b.WriteString(amendOpenHeader)
	flat := strings.NewReplacer("\t", " ", "\r", " ", "\n", " ")
	for _, e := range entries {
		b.WriteString(e.ID)
		for _, k := range e.Keys {
			b.WriteString("\t" + flat.Replace(k))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// amendDeltaOut freezes the committed evidence for the scout or verifier.
type amendDeltaOut struct {
	NoChange   bool                `json:"noChange"`
	Head       string              `json:"amendTip" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$"`
	Base       string              `json:"amendBase"`
	CycleBase  string              `json:"amendCycleBase" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$"`
	LandedHead string              `json:"amendLandedHead"`
	Fixes      []string            `json:"fixes"`
	Diff       string              `json:"diff"`
	Sections   map[string][]string `json:"sections"`
	Landed     []string            `json:"landed"`
	Round      int                 `json:"round"`
	Prior      wf.Ref[RoastReport] `json:"prior"`
	Gap        string              `json:"gap,omitempty"`
}

type amendSpecChange struct {
	Path      string
	Headings  []specSection
	Changed   []string
	BaseLines []int
}

// Marker types of the site-2 ledger states.
type (
	// AmendItems writes the open design entries as work items before the
	// designer: the cycle's start state.
	AmendItems struct{}
	// AmendClaims records the designer's claims and deferrals (writer 4) after
	// the specs commit.
	AmendClaims struct{}
	// AmendDelta computes the amend roast's Delta, or the no-op route.
	AmendDelta               struct{}
	AmendVerificationItems   struct{}
	AmendVerifyFixes         struct{}
	AmendVerificationSettled struct{}
	AmendConflictSettled     struct{}
	AmendConflictWired       struct{}
	AmendRejectedAttempt     struct{}
	// AmendRouteBack is the site-2 exit's fixer target: it counts the route-back
	// and re-dispatches the designer.
	AmendRouteBack struct{}
	// AmendGiveUp ends an attempt that produced no committed amend: the first
	// aborts the cycle; a route-back's is a no-op attempt, back to the exit.
	AmendGiveUp struct{}
	// AmendRounds is the caller's state after an applied cycle: it raises
	// roastDesignRound once per amend roast the cycle ran (AmendRounds).
	AmendRounds struct{}
)

// amendRoundIncs counts dispatched amend roast slots, including a dispatch
// that emitted no report.
func amendRoundIncs(round wf.Counter, n int, extra ...wf.Effect) []wf.Effect {
	effs := slices.Clone(extra)
	for range n {
		effs = append(effs, round.Inc())
	}
	return effs
}

// amendDiffScript emits the commit list, then each changed spec's path, raw
// patch and committed contents as NUL-delimited fields. $1 and $2 resolve to
// immutable SHAs before computing the evidence. $3 is the amend pathspec.
const amendDiffScript = `set -euo pipefail
base=$(git rev-parse --verify "$1")
tip=$(git rev-parse --verify "$2")
printf '%s\n%s\n' "$base" "$tip"
git rev-list --reverse "$base..$tip"
printf '\0'
git diff --no-renames --name-only -z "$base" "$tip" -- ":(top,glob)$3" |
while IFS= read -r -d '' spec; do
  printf '%s\0' "$spec"
  git diff --no-renames --no-color --no-ext-diff --no-textconv "$base" "$tip" -- ":(top,literal)$spec"
  printf '\0'
  git show "$tip:$spec"
  printf '\0'
done`

// The amend pathspec is a glob everywhere it is read (sw-tagk): * stays
// within one directory, as CommitGlob and the frozen scope read it.
const amendCycleDiffScript = `git diff --no-renames --no-color --no-ext-diff --no-textconv "$1" "$2" -- ":(top,glob)$3"`

// amendSpecChanges parses the observed changes, requiring every changed file
// to have a patch and mapped headings before a scoped review can run.
func amendSpecChanges(raw string, l Ledger, claimed []string) (amendDeltaOut, error) {
	parts := strings.Split(raw, "\x00")
	if len(parts) < 2 || parts[len(parts)-1] != "" || (len(parts)-2)%3 != 0 {
		return amendDeltaOut{}, errors.New("invalid amendment diff record")
	}
	commits := strings.Fields(parts[0])
	if len(commits) < 2 {
		return amendDeltaOut{}, errors.New("amendment diff record is missing its base or head")
	}
	out := amendDeltaOut{Base: commits[0], Head: commits[1], Fixes: commits[2:], Sections: map[string][]string{}}
	var changes []amendSpecChange
	var diff strings.Builder
	for i := 1; i < len(parts)-1; i += 3 {
		file, patch, text := parts[i], parts[i+1], parts[i+2]
		var locations []string
		for _, id := range claimed {
			if entry, ok := l.Entry(id); ok {
				locations = append(locations, amendLocations(entry, file)...)
			}
		}
		r, ok := specDelta(patch, text, locations...)
		if !ok || r.NoChange || len(r.Changed) == 0 || slices.Contains(r.Changed, "") {
			return amendDeltaOut{}, fmt.Errorf("cannot map the amendment diff to headings in %q", file)
		}
		changes = append(changes, amendSpecChange{Path: file, Headings: specSections(text),
			Changed: r.Changed, BaseLines: r.changedBaseLines})
		diff.WriteString(patch)
		out.Sections[file] = r.Delta
	}
	out.NoChange = len(changes) == 0
	out.Diff = diff.String()
	for _, e := range l.OpenSet(OwnerDesign) {
		if claimSeq(e) == 0 {
			continue
		}
		resolved, landed := false, false
		for _, change := range changes {
			if amendChangedLine(e, change) {
				landed = true
				break
			}
			for _, location := range amendLocations(e, change.Path) {
				for _, i := range specResolve(location, change.Headings) {
					resolved = true
					landed = landed || slices.Contains(change.Changed, change.Headings[i].name)
				}
			}
		}
		if landed || (!resolved && len(changes) > 0 && slices.ContainsFunc(claimed, e.is) && !amendLocationNamesFile(e)) {
			out.Landed = append(out.Landed, e.ID)
		}
	}
	return out, nil
}

const amendSpecPathPattern = "[^\\s()<>\\[\\]`]+\\.md\\b"

var (
	amendSpecLocation = regexp.MustCompile(amendSpecPathPattern)
	amendSpecLine     = regexp.MustCompile("(" + amendSpecPathPattern + "):([0-9]+)\\b")
)

// A file:line claim refers to the version that the scout reviewed. The
// patch's old-file changed lines rule out context lines and shifted offsets.
func amendChangedLine(e LedgerEntry, change amendSpecChange) bool {
	// An entry with typed paths (sw-tagk, sw-xjwn) names its files and lines
	// as fields: its location text is not read.
	if len(e.Paths) != 0 || len(e.Lines) != 0 {
		for _, l := range e.Lines {
			for _, n := range change.BaseLines {
				if l.covers(change.Path, n) {
					return true
				}
			}
		}
		return false
	}
	for _, loc := range entryLocations(e) {
		for _, match := range amendSpecLine.FindAllStringSubmatch(loc, -1) {
			if amendPathMatches(match[1], change.Path) && slices.Contains(change.BaseLines, specAtoi(match[2], 0)) {
				return true
			}
		}
	}
	return false
}

func amendPathMatches(ref, file string) bool {
	return ref == file || ref == path.Base(file)
}

func amendLocations(e LedgerEntry, file string) []string {
	// With typed paths the entry concerns file only when one of them is file
	// itself (never a basename match); its locations then name the sections.
	if len(e.Paths) != 0 {
		if !slices.ContainsFunc(e.Paths, func(p form.Of[form.RepoPath]) bool { return p.String() == file }) {
			return nil
		}
		var out []string
		for _, loc := range entryLocations(e) {
			out = append(out, amendSpecLocation.ReplaceAllString(loc, ""))
		}
		return out
	}
	var out []string
	for _, loc := range entryLocations(e) {
		files := amendSpecLocation.FindAllString(loc, -1)
		if len(files) == 0 || slices.ContainsFunc(files, func(ref string) bool {
			return amendPathMatches(ref, file)
		}) {
			out = append(out, amendSpecLocation.ReplaceAllString(loc, ""))
		}
	}
	return out
}

func amendLocationNamesFile(e LedgerEntry) bool {
	if len(e.Paths) != 0 {
		return true
	}
	return slices.ContainsFunc(entryLocations(e), amendSpecLocation.MatchString)
}

func amendSite(c wf.Ctx) string {
	in := wf.InputOf[RedesignInput](c)
	return fmt.Sprintf("amend-%s-%d", in.Loop, in.Cycle)
}

func amendBatchIDs(batch []RoundFinding) []string {
	var ids []string
	for _, finding := range batch {
		ids = append(ids, finding.ID)
	}
	return ids
}

func amendRoundWork(l Ledger, findings []RoundFinding, site string) []RoundFinding {
	var batch []RoundFinding
	for _, f := range findings {
		e, ok := l.Entry(f.ID)
		if !ok || !l.admits(e) || e.Owner != OwnerDesign || e.Status != StatusOpen || Attempts(e, site) > 0 {
			continue
		}
		f.Severity = e.Severity
		if f.Severity != "Blocking" && f.Severity != "Should-fix" {
			continue
		}
		qualifies := f.Provenance == ProvenanceRegression || f.Provenance == ProvenanceIntroduced
		if !qualifies && slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventAttempt }) {
			continue
		}
		batch = append(batch, f)
	}
	return batch
}

type conflictVerificationMark struct {
	Scope      *ConflictAmendment      `json:"decision"`
	Base       string                  `json:"base"`
	Head       string                  `json:"amendConflictSettledHead"`
	DiffSHA256 string                  `json:"diffSha256"`
	Receipt    *FixVerificationReceipt `json:"receipt,omitempty"`
	Gap        string                  `json:"gap,omitempty"`
}

func (m conflictVerificationMark) verified() bool {
	return m.Receipt != nil && m.Receipt.Disposition == FixVerified && m.Gap == ""
}

// conflictVerificationEvidence is the form of a positive conflict receipt.
type conflictVerificationEvidence struct {
	Check                 string            `json:"check"`
	SupportedCondition    string            `json:"supportedCondition"`
	Outcomes              map[string]string `json:"outcomes"`
	ExceptionalTrigger    string            `json:"exceptionalTrigger"`
	ExceptionalLimitation string            `json:"exceptionalLimitation"`
}

func namedConflictEvidence(raw string, scope ConflictAmendment) bool {
	var evidence conflictVerificationEvidence
	if json.Unmarshal([]byte(raw), &evidence) != nil || strings.TrimSpace(evidence.Check) == "" ||
		evidence.SupportedCondition != scope.SupportedCondition ||
		evidence.ExceptionalTrigger != scope.Condition ||
		evidence.ExceptionalLimitation != scope.ExceptionalLimitation {
		return false
	}
	refs := scope.CanonicalRefs
	if len(refs) != 2 || refs[0] == refs[1] || len(evidence.Outcomes) != len(refs) {
		return false
	}
	return strings.TrimSpace(evidence.Outcomes[refs[0]]) != "" && strings.TrimSpace(evidence.Outcomes[refs[1]]) != ""
}

type amendVerificationPlan struct {
	Input  FixVerificationInput `json:"input"`
	Ledger Ledger               `json:"ledger"`
}

// WorkItem is one `work:` item of the amend record, filed as a bead.
type WorkDependency struct {
	Blocker    string      `json:"blocker" maxlen:"2000"`
	Obligation *Obligation `json:"obligation,omitempty"`
}

type WorkItem struct {
	EdgeObligations []WorkDependency `json:"edgeObligations,omitempty"`
	ID              string           `json:"id,omitempty" pattern:"^([A-Za-z0-9][A-Za-z0-9._:-]*)?$" maxlen:"1000"`
	Obligation      *Obligation      `json:"obligation,omitempty"`
	SeamClass       string           `json:"seamClass,omitempty" enum:"P,V,N" maxlen:"2000"`
	Title           string           `json:"title" maxlen:"1000"`
	Parent          string           `json:"parent,omitempty" maxlen:"1000"` // selected subepic; empty means the run epic
	Description     string           `json:"description" maxlen:"22000"`
	BlockedBy       []string         `json:"blockedBy" maxlen:"1000"` // titles of the items it consumes from
	// The typed allocation the ownership-closure check reads (ownership.go):
	// the boundaries (files, exported symbols, config fields) the item owns
	// and consumes, and the stubs it replaces with the tests that assert them.
	Owns     []string          `json:"owns,omitempty" maxlen:"1000"`
	Consumes []string          `json:"consumes,omitempty" maxlen:"1000"`
	Replaces []StubReplacement `json:"replaces,omitempty"`
	Size     *TaskSize         `json:"size,omitempty"`
}

// BeadPlan is the bead list amend-file-beads parses from the amend record.
type BeadPlan struct {
	Items []WorkItem `json:"items"`
	// Work is the JSON record's typed work items (sw-xjwn): its W ids, files
	// and covers, which scope grading reads. A plan parsed from a line
	// record before has none.
	Work       []amendPlanWork   `json:"work,omitempty"`
	Supersedes []beadReplacement `json:"supersedes,omitempty"`
	// Extends is set by the BeadsFiled repair, never by amend-file-beads: each
	// item here is filed under the nearest epic and has an eligible edge
	// to its original leaf parent (graph-gate plan section E).
	Extends []beadExtension `json:"extends,omitempty"`
}

// amendPlanWork is one work item of a JSON amend record as scope grading
// reads it.
type amendPlanWork struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Files       []string `json:"files"`
	Covers      []string `json:"covers"`
}

// beadExtension is one work item (by title) that follows a leaf task.
type beadExtension struct {
	Work      string `json:"work"`
	Leaf      string `json:"leaf"`
	LeafTitle string `json:"leafTitle"`
}

// beadReplacement maps an obsolete bead to a replacement work title. The
// replacement is resolved to its actual tracker ID only after filing succeeds.
type beadReplacement struct {
	Old         string `json:"old"`
	Replacement string `json:"replacement"`
}

type beadFiling struct {
	Plan     BeadPlan   `json:"plan"`
	Existing []bd.Issue `json:"existing"`
	// Repairs lists the deterministic corrections applied to the parsed plan.
	Repairs []string `json:"repairs,omitempty"`
	// Hold is the invalid tracker identity no deterministic repair resolves.
	// It is data, not an error: retrying the same record against the same
	// tree cannot change it (spw-8qw). The cycle hands it to
	// BeadsFiledRepair, once.
	Hold string `json:"hold,omitempty"`
	// Dropped lists what the filing gave up on after that repair: each
	// identity still unresolvable and what was done with its line, and each
	// supersedes line the record asked for that the filing does not carry.
	Dropped []string `json:"dropped,omitempty"`
	// RecordSum is the amend record's checksum as it was filed from, ""
	// when it could not be read: BeadsFiledRepair may not change the record.
	RecordSum string `json:"recordSum,omitempty"`
	// Revisions are the notes a later attempt's revised plan adds to tasks an
	// earlier attempt of this cycle filed (sw-cl86).
	Revisions []amendRevision `json:"revisions,omitempty"`
	// Asked is the plan as parsed when the filing first held, carried by
	// every later filing of the cycle: the identity repair's edits are
	// applied to it, never to a later parse of the record.
	Asked *BeadPlan `json:"asked,omitempty"`
}

// identityRepairOut is BeadsFiledRepair's answer: the identity edits, as
// data. The unit does not edit the amend record; the engine applies these to
// the plan parsed from it, so no other field of the record changes.
type identityRepairOut struct {
	// Parents gives a work item (by its title) the epic to file it under.
	Parents []identityParent `json:"parents"`
	// DropSupersedes lists the old bead ids whose supersedes line is given up.
	DropSupersedes []string `json:"dropSupersedes" maxlen:"2000"`
	Summary        string   `json:"summary" maxlen:"2000"`
}

type identityParent struct {
	Title  string `json:"title" maxlen:"2000"`
	Parent string `json:"parent" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"2000"`
}

// amendRecordSumScript prints the checksum of the amend record $1.
const amendRecordSumScript = `set -euo pipefail
sha256sum "$1" | cut -d' ' -f1`

// applyIdentityEdits applies the repair unit's identity edits to plan and
// returns it with one note per edit applied or not applicable.
func applyIdentityEdits(plan BeadPlan, edits identityRepairOut) (BeadPlan, []string) {
	out := plan
	out.Items = slices.Clone(plan.Items)
	var notes []string
	for _, e := range edits.Parents {
		i := slices.IndexFunc(out.Items, func(it WorkItem) bool { return it.Title == e.Title })
		if i < 0 {
			notes = append(notes, fmt.Sprintf("identity repair: no work item titled %q; edit ignored", e.Title))
			continue
		}
		if out.Items[i].Parent != e.Parent {
			notes = append(notes, fmt.Sprintf("identity repair: work %q parent %s -> %s", e.Title, out.Items[i].Parent, e.Parent))
			out.Items[i].Parent = e.Parent
		}
	}
	out.Supersedes = slices.DeleteFunc(slices.Clone(plan.Supersedes), func(r beadReplacement) bool { return slices.Contains(edits.DropSupersedes, r.Old) })
	return out, notes
}

// droppedSupersedes is one note for each supersedes line of asked that
// accepted does not carry and no note of noted already names.
func droppedSupersedes(asked, accepted BeadPlan, noted []string) []string {
	var out []string
	for _, r := range asked.Supersedes {
		if slices.Contains(accepted.Supersedes, r) || slices.ContainsFunc(noted, func(n string) bool { return strings.HasPrefix(n, "supersedes "+r.Old+":") }) {
			continue
		}
		out = append(out, fmt.Sprintf("supersedes %s: line dropped by the identity repair", r.Old))
	}
	return out
}

// BeadsFiledRepair is the amend designer's one repair of the record's tracker
// identities (its parent: fields and supersedes: lines).
type BeadsFiledRepair struct{}

type beadWiring struct {
	Deps       []beadDep         `json:"deps"`
	Supersedes []beadReplacement `json:"supersedes"` // replacement is now a resolved ID
	// Facts are the typed facts of each filed item, by its resolved ID: what
	// the graph gate reads back from the bead's metadata (graph-gate A1).
	Facts []beadFacts `json:"facts,omitempty"`
	// Repairs lists leaf-extension edges left out: the leaf left the run tree
	// after BeadsFiled, or the edge would close a cycle with the tree or this
	// wiring (a repointed dependent wins).
	Repairs []string `json:"repairs,omitempty"`
	// Unblock lists blocked-by edges onto a superseded bead whose dependent
	// is itself replaced by the same bead (staleBlockers): each is removed
	// once its dependent is confirmed superseded, before its blocker's
	// supersede, which would otherwise be refused moving it (wiringOrder).
	Unblock []beadDep `json:"unblock,omitempty"`
}

// beadFacts is one filed bead's typed allocation.
type beadFacts struct {
	ID        string            `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Owns      []string          `json:"owns,omitempty"`
	Consumes  []string          `json:"consumes,omitempty"`
	Replaces  []StubReplacement `json:"replaces,omitempty"`
	Size      *TaskSize         `json:"size,omitempty"`
	SeamClass string            `json:"seamClass,omitempty"`
}

// Started is state `started`: the cycle begins. The Amend Mode designer
// records lastGood (HEAD before the amendment), then writes amend-<loop>-<K>.md
// and the spec diff; if the spec is already past lastGood it reports
// LastGoodBreach.
//
// Replay: see redesignReplay["started"].
type Started struct{}

// AmendChecked is state `amend-checked`: amend-check validates the record
// (exit 0 ok, 3 rejected, 2 bad invocation or git failure, never a reject).
// A first rejection restores the specs and re-dispatches Amend Mode once; a
// second rejection aborts. Exit 2 re-runs the check with the call fixed.
//
// Replay: see redesignReplay["amend-checked"].
type AmendChecked struct{}

// SpecsCommitted is state `specs-committed`: the specs commit landed. The
// commit is the effect on the edge into this state (key
// redesign/{loop}/{cycle}/specs); the state itself only probes that the commit
// is at HEAD past lastGood, which is the replay check.
//
// Replay: see redesignReplay["specs-committed"].
type SpecsCommitted struct{}

type AmendCoverageProposed struct{}
type AmendCoverageApproval struct{}

// BeadsFiled is state `beads-filed`: amend-file-beads parses the record's work: items into the bead list; the
// edge out of it files each bead with bd.Create, keyed by label+title so replay
// files only missing beads; BeadsWire then adds each bead's bd.DepAdd edges.
//
// Replay: see redesignReplay["beads-filed"].
type BeadsFiled struct{}

// BeadsWire is the state between beads-filed and the amend roast: it reads the
// beads the previous edge filed and blocks each item on the items it consumes
// from. An effect's result is not in bind scope, so the ids come from this
// observation, never from bd.Create.
type BeadsWire struct{}

// BeadsFiledHold is the Reserved hold for amendment tracker identities that the
// BeadsFiled repair cannot resolve (a parent or superseded bead outside the run
// tree). A person repairs the record or the tree and retries, or stops.
type BeadsFiledHold struct{}

type beadsFiledHoldAnswer string

const (
	beadsFiledRetry beadsFiledHoldAnswer = "retry"
	beadsFiledStop  beadsFiledHoldAnswer = "stop"
)

// AmendRoast is the extra state between beads-filed and applied: the amend
// design roast, a Sub running super-roast in ModeDesign.
type AmendRoast struct{}

// Redesign is the redesign-cycle sub-definition (lane A S5.D).
func Redesign() wf.Child[RedesignInput, RedesignResult] { return buildRedesign(Roast()) }

// buildRedesign builds the cycle over roastChild, the super-roast definition the
// amend design roast runs; Redesign passes the real one.
func buildRedesign(roastChild wf.Child[RoastInput, RoastResult], scopeMode ...bool) wf.Child[RedesignInput, RedesignResult] {
	d := wf.New("redesign-cycle")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	scopeEnabled, scopeRequest := scopeRequestFor(d, scopeMode)
	redesignOutcomes(d)
	starts := wf.NewEnum(d, "start-status", StartStatuses...)
	rejects := d.Counter("amendRejects")
	scopeRedirects := d.Counter("amendScopeRedirects")
	scopeVisited := d.Counter("amendScopeVisited")
	// amendRouteBacks counts the site-2 exit's route-backs into this cycle's
	// designer: each re-dispatch is one more amend attempt, so the attempt-bound
	// caps (amend-check visits, the roast round) count it.
	routeBacks := d.Counter("amendRouteBacks")
	opts := wf.Options[Options](d)
	ledgerRead := ledgerObservation()
	amendTreeObs := gateTreeObs("{epic}") // the tree with supersedes links, for --closed

	amendRoasts := d.Counter("amendRoasts")
	amendVerifications := d.Counter("amendVerifications")
	var rb *wf.Compute[AmendRouteBack, []RoundFinding]
	amendHead := git.Head("{integrationWorktree}")
	items := wf.NewCompute[AmendItems](d, func(c wf.Ctx) (amendItemsOut, error) {
		in := wf.InputOf[RedesignInput](c)
		part := amendEffectIdentity(in)
		id := string(in.Loop) + "-" + part
		var scopeTracker trackerBaseline
		if scopeEnabled {
			tree, err := readGateTree(c, amendTreeObs)
			if err != nil {
				return amendItemsOut{}, err
			}
			scopeTracker = scopedTrackerBaseline(tree)
		}
		if in.Conflict != nil {
			if in.Loop != LoopRequirementConflict {
				return amendItemsOut{}, errors.New("conflict amendment requires the requirement-conflict loop")
			}
			selected, trigger := strings.TrimSpace(in.Conflict.SupportedCondition), strings.TrimSpace(in.Conflict.Condition)
			if selected == "" || trigger == "" || selected == trigger || strings.TrimSpace(in.Conflict.ExceptionalLimitation) == "" {
				return amendItemsOut{}, errors.New("the conflict needs a selected supported condition and a distinct exceptional trigger with a limitation")
			}
			head, err := wf.Observed(c, amendHead)
			if err != nil {
				return amendItemsOut{}, err
			}
			return amendItemsOut{RecordStem: "amend-" + id, BeadLabel: "sp:redesign-" + id, EffectPart: part,
				ConflictID: in.Conflict.ID, ConflictBase: head, Open: amendOpenHeader + in.Conflict.ID + "\n", ScopeTracker: scopeTracker}, nil
		}
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return amendItemsOut{}, err
		}
		entries := l.OpenSet(OwnerDesign)
		if c.Count(routeBacks) > 0 {
			entries = slices.DeleteFunc(entries, func(e LedgerEntry) bool {
				return !slices.ContainsFunc(wf.ComputedOf(c, rb), func(f RoundFinding) bool { return e.is(f.ID) })
			})
		}
		out := amendItemsOut{Items: WorkItems(entries), RecordStem: "amend-" + id, BeadLabel: "sp:redesign-" + id, EffectPart: part, ScopeTracker: scopeTracker}
		loop := in.Loop
		switch {
		case loop == LoopDesign || c.Count(routeBacks) > 0:
			out.Open = amendOpenFile(entries)
		default:
			// The code loop's open items are its open code findings, named by
			// ID like the design loop's (sw-nnj7): amend-check reads no
			// Markdown ledger, so no record names an item by its prose key.
			var code []LedgerEntry
			for _, e := range l.OpenSet(OwnerCode) {
				if e.Status == StatusOpen {
					code = append(code, e)
				}
			}
			out.Open = amendOpenFile(code)
		}
		if loop == LoopDesign {
			// An unreadable tree passes no sweep: the attempt goes on, and
			// the filing drops a sweep supersede itself.
			if tree, err := wf.Observed(c, bd.ListByLabel("sp:{epic}")); err == nil {
				epic := wf.InputOf[RedesignInput](c).EpicID
				open := openSweeps(tree, epic)
				if err := twoOpenSweeps(open, epic); err != nil {
					return amendItemsOut{}, err
				}
				out.Sweeps = strings.Join(open, ",")
			}
			if gt, err := readGateTree(c, amendTreeObs); err == nil {
				out.Closed = amendClosedList(gt)
			}
		}
		return out, nil
	})
	started := wf.NewAgent[Started, AmendDraft](d).Dispatch(wf.ModelTier(wf.TierStrong))
	chk := Invoke[AmendChecked](d, amendCheckOverSpecs,
		inRecords(amendScopedPath), "--loop", "{loop}", "--ledger", inRecords(FindingsLedgerPath), "--open", inRecords(amendScopedOpenPath), "--conflict", "{amendConflictID}", "--sweeps", "{amendSweeps}", "--closed", "{amendClosed}")
	committed := wf.NewCompute[SpecsCommitted](d, func(c wf.Ctx) (string, error) {
		if r := wf.EdgeOutcome(c); r.Failed() {
			return "", errors.New("the specs commit or its coverage publication failed")
		}
		head, err := wf.Observed(c, amendHead)
		if err != nil {
			return "", err
		}
		last, err := wf.Observed(c, git.RevParse("{integrationWorktree}", "{lastGood}"))
		if err != nil || head == last {
			return "", err
		}
		return head, nil
	})
	amendFileBeads := shell.Observe(shell.Run(append(slices.Clone(AmendFileBeads.Argv), "--amend", inRecords(amendScopedPath))...).In("{workdir}"))
	// The compute reads its own previous output (a held record), so the
	// variable is declared before the state it holds.
	var filed *wf.Compute[BeadsFiled, beadFiling]
	var conflictSettled *wf.Compute[AmendConflictSettled, conflictVerificationMark]
	var identityRepair *wf.Agent[BeadsFiledRepair, identityRepairOut]
	recordSum := shell.Observe(shell.Run("bash", "-c", amendRecordSumScript, "amend-record-sum", inRecords(amendScopedPath)).In("{workdir}"))
	// identityRedo counts the identity repairs of the cycle: one, after which
	// BeadsFiled drops what it still cannot resolve.
	identityRedo := d.Counter("beadsFiledRedo")
	filed = wf.NewCompute[BeadsFiled](d, func(c wf.Ctx) (beadFiling, error) {
		res, err := wf.Observed(c, amendFileBeads)
		if err != nil {
			return beadFiling{}, err
		}
		prev := wf.ComputedOf(c, filed)
		// The identity repair ran once: its edits are applied to the plan as
		// parsed, and what is still unresolvable is dropped.
		redone := c.Count(identityRedo) > 0
		if res.Exit != 0 {
			if prev.Hold != "" && !redone && res.Exit == int(AmendFileBeadsBadInput) {
				// A person's retry of an adopted hold left a record that
				// does not parse: hold again on the held baseline. An
				// adapter failure (no jq) keeps the retry policy.
				return beadFiling{Plan: prev.Plan, RecordSum: prev.RecordSum, Asked: prev.Asked, Hold: "the retried amend record does not parse: " + strings.TrimSpace(res.Stderr)}, nil
			}
			return beadFiling{}, fmt.Errorf("amend-file-beads exited %s: %s", AmendFileBeadsExit(res.Exit), strings.TrimSpace(res.Stderr))
		}
		var plan BeadPlan
		if err := json.Unmarshal([]byte(res.Stdout), &plan); err != nil {
			return beadFiling{}, fmt.Errorf("amend-file-beads stdout is not a BeadPlan: %w", err)
		}
		in := wf.InputOf[RedesignInput](c)
		if in.Conflict != nil {
			if !wf.ComputedOf(c, conflictSettled).verified() {
				return beadFiling{}, errors.New("conflict work filing requires a positive verification receipt")
			}
			if err := validateConflictWork(plan); err != nil {
				// The conflict record is Started's: it revises it (sw-65vl).
				return beadFiling{}, wf.RejectOf(started, err.Error())
			}
		} else if in.Options.RequireObligation {
			plan = admittedAmendPlan(plan)
		}
		existing, err := wf.Observed(c, bd.ListByLabel("{amendBeadLabel}"))
		if err != nil {
			return beadFiling{}, err
		}
		// A task an earlier attempt filed and this plan revises takes the
		// revision: a note when it is open and unclaimed, else a supersede.
		var revisions []amendRevision
		if scopeEnabled && len(existing) != 0 {
			gt, err := readGateTree(c, amendTreeObs)
			if err != nil {
				return beadFiling{}, err
			}
			byID := map[string]gateBead{}
			for _, b := range gt.Beads {
				byID[b.ID] = b
			}
			plan, revisions = reviseFiledAmendTasks(plan, existing, func(id string) bool { return byID[id].claimed() }, in)
		}
		if scopeEnabled {
			if err := checkFrozenAmendTasks(plan, existing, in, false, amendRevisedIDs(revisions)); err != nil {
				return beadFiling{}, wf.RejectOf(started, err.Error())
			}
		}
		// The record's bytes as filed: BeadsFiledRepair may not change them.
		sum := ""
		if r, err := wf.Observed(c, recordSum); err == nil && r.Exit == 0 {
			sum = strings.TrimSpace(r.Stdout)
		}
		// A person's retry of an adopted hold skips amend-check, whose
		// coverage the claims already recorded rely on: it may change only
		// the identities the hold names (each item's parent:, the
		// supersedes:).
		if prev.Hold != "" && !redone {
			if why := identityOnlyEdit(prev.Plan, plan); why != "" {
				return beadFiling{Plan: prev.Plan, Existing: existing, RecordSum: prev.RecordSum, Asked: prev.Asked, Hold: why, Revisions: revisions}, nil
			}
		}
		// The repair returns its identity edits as data and the engine
		// applies them here, to the plan parsed from the unchanged record:
		// no other field of the record can change with them.
		var repairs, dropped []string
		if redone && prev.Asked != nil {
			plan = *prev.Asked // the plan the repair was shown, whatever the record holds now
		}
		original := plan
		if redone {
			plan, repairs = applyIdentityEdits(plan, wf.OutputOf(c, identityRepair))
		}
		if len(original.Items) != 0 || len(original.Supersedes) != 0 {
			root, err := wf.Observed(c, bd.Show("{epic}"))
			if err != nil {
				return beadFiling{}, err
			}
			if root.ID != in.EpicID || root.Type != "epic" {
				return beadFiling{}, fmt.Errorf("invalid amendment root %q", in.EpicID)
			}
			tree, err := wf.Observed(c, bd.ListByLabel("sp:{epic}"))
			if err != nil {
				return beadFiling{}, err
			}
			isFinding := func(string) bool { return false }
			if len(original.Supersedes) != 0 {
				l, err := observedLedger(c, ledgerRead)
				if err != nil {
					return beadFiling{}, err
				}
				isFinding = func(id string) bool { _, ok := l.Entry(id); return ok }
			}
			repaired, fixed := repairAmendTrackerIdentities(plan, tree, isFinding, in)
			repairs = append(repairs, fixed...)
			// A closed old bead beside a filed replacement is this cycle's own
			// supersede only when the tracker links the two.
			var asked BeadPlan
			if redone {
				asked, _ = repairAmendTrackerIdentities(original, tree, isFinding, in)
			}
			var links map[string]string
			if closedWithFiledReplacement(repaired, tree, existing, in) || closedWithFiledReplacement(asked, tree, existing, in) {
				gt, err := readGateTree(c, amendTreeObs)
				if err != nil {
					return beadFiling{}, err
				}
				links = supersedeLinks(gt)
			}
			repaired, absorbed := dropAbsorbedSupersedes(repaired, tree, existing, links, in)
			repairs = append(repairs, absorbed...)
			if err := validateAmendTrackerIdentities(repaired, tree, in); err != nil {
				if !redone {
					return beadFiling{Plan: plan, Existing: existing, Repairs: repairs, RecordSum: sum, Asked: &original, Hold: err.Error(), Revisions: revisions}, nil
				}
				var gone []string
				repaired, gone = dropUnresolvableIdentities(repaired, tree, existing, links, in)
				dropped = append(dropped, gone...)
			}
			if redone {
				// Every supersedes line the record asked for and the filing
				// does not carry is recorded, whoever dropped it: the repair
				// unit's own drop validates cleanly and would otherwise
				// leave no trace.
				// An absorbed line is in the repairs already and is no
				// limitation.
				asked, _ = dropAbsorbedSupersedes(asked, tree, existing, links, in)
				dropped = append(dropped, droppedSupersedes(asked, repaired, dropped)...)
			}
			return beadFiling{Plan: repaired, Existing: existing, Repairs: repairs, Dropped: dropped, RecordSum: sum, Asked: prev.Asked, Revisions: revisions}, nil
		}
		return beadFiling{Plan: plan, Existing: existing, RecordSum: sum, Asked: prev.Asked, Revisions: revisions}, nil
	})
	wireTree := gateTreeObs("{epic}")
	var fileRedirect *wf.Compute[AmendScopeFileRedirect, amendFileCorrection]
	fileCorrection := func(c wf.Ctx) amendFileCorrection { return wf.ComputedOf(c, fileRedirect) }
	// effectivePlan is the filing plan with the approved filing redirects
	// applied: what is graded and what is filed (spw-km11).
	effectivePlan := func(c wf.Ctx, plan BeadPlan) BeadPlan { return correctedAmendPlan(plan, fileCorrection(c)) }
	computeAmendWiring := func(c wf.Ctx) (beadWiring, error) {
		in := wf.InputOf[RedesignInput](c)
		if in.Conflict != nil && wf.EdgeOutcome(c).Failed() {
			return beadWiring{}, errors.New("the conflict amendment's work could not be filed")
		}
		beads, err := wf.Observed(c, bd.ListByLabel("{amendBeadLabel}"))
		if err != nil {
			return beadWiring{}, err
		}
		var tree []bd.Issue
		if len(wf.ComputedOf(c, filed).Plan.Items) != 0 || in.Loop == LoopDesign {
			tree, err = wf.Observed(c, bd.ListByLabel("sp:{epic}"))
			if err != nil {
				return beadWiring{}, err
			}
		}
		plan := effectivePlan(c, wf.ComputedOf(c, filed).Plan)
		if scopeEnabled {
			if err := checkFrozenAmendTasks(plan, beads, in, true, amendRevisedIDs(wf.ComputedOf(c, filed).Revisions)); err != nil {
				return beadWiring{}, err
			}
		}
		w, err := resolveBeadWiring(plan, beads, tree, in)
		if err != nil {
			return w, err
		}
		ext, drifted, err := extensionDeps(plan, beads, tree, in)
		if err != nil {
			return beadWiring{}, err
		}
		w.Repairs = append(w.Repairs, drifted...)
		if len(w.Supersedes)+len(ext) == 0 {
			return w, nil
		}
		// A superseded bead's open dependents move onto its replacement (item
		// 85): the dependency rows are in the gate's tree read. Leaf extensions
		// go last: a repointed dependent carries a real consumption, an
		// extension edge only an ordering, so the extension yields on a cycle.
		gt, err := readGateTree(c, wireTree)
		if err != nil {
			return beadWiring{}, err
		}
		return completeWiring(gt, w, ext), nil
	}
	wire := wf.NewCompute[BeadsWire](d, computeAmendWiring)
	designReportsRead := shell.Observe(shell.Run("bash", "-c", designReportsScript, "design-reports", wf.PathTemplate("{records}"), "{slug}").In("{workdir}"))
	reportRounds := func(c wf.Ctx) (map[int]bool, error) {
		r, err := wf.Observed(c, designReportsRead)
		if err != nil {
			return nil, err
		}
		if r.Exit != 0 {
			return nil, fmt.Errorf("design report listing exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
		}
		return designReportRounds(r.Stdout), nil
	}
	diffRead := shell.Observe(shell.Run("bash", "-c", amendDiffScript, "amend-diff", "{lastGood}", "HEAD", amendSpecPathspec).In("{integrationWorktree}"))
	amendFixOut := func(c wf.Ctx) fixOut {
		o := wf.OutputOf(c, started)
		if c.Count(routeBacks) == 0 {
			return fixOut{Claimed: o.Claimed, Deferrals: o.Deferrals}
		}
		batch := wf.ComputedOf(c, rb)
		inBatch := func(id string) bool {
			return slices.ContainsFunc(batch, func(f RoundFinding) bool { return f.ID == id })
		}
		return fixOut{
			Claimed:   slices.DeleteFunc(slices.Clone(o.Claimed), func(id string) bool { return !inBatch(id) }),
			Deferrals: slices.DeleteFunc(slices.Clone(o.Deferrals), func(d fixDeferral) bool { return !inBatch(d.Entry) }),
		}
	}
	claims := wf.NewCompute[AmendClaims](d, func(c wf.Ctx) (Ledger, error) {
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return Ledger{}, err
		}
		hasCommit := wf.ComputedOf(c, committed) != ""
		if c.Count(routeBacks) > 0 {
			outcome := "no spec changes committed"
			if hasCommit {
				outcome = "spec amendment committed"
			}
			l = l.RecordAmendAttempt(amendBatchIDs(wf.ComputedOf(c, rb)), amendSite(c), outcome)
		}
		if hasCommit {
			l = designFixLedger(l, amendFixOut(c))
		}
		return l, nil
	})
	var delta *wf.Compute[AmendDelta, amendDeltaOut]
	delta = wf.NewCompute[AmendDelta](d, func(c wf.Ctx) (amendDeltaOut, error) {
		in := wf.InputOf[RedesignInput](c)
		diff, err := wf.Observed(c, diffRead)
		if err != nil {
			return amendDeltaOut{}, err
		}
		if diff.Exit != 0 {
			return amendDeltaOut{}, fmt.Errorf("amend spec diff exited %d: %s", diff.Exit, strings.TrimSpace(diff.Stderr))
		}
		var l Ledger
		var claimed []string
		if in.Conflict == nil {
			l, err = observedLedger(c, ledgerRead)
			if err != nil {
				return amendDeltaOut{}, err
			}
			claimed = amendFixOut(c).Claimed
		}
		out, err := amendSpecChanges(diff.Stdout, l, claimed)
		if err != nil {
			return amendDeltaOut{}, err
		}
		if in.Conflict != nil && (out.Base != wf.ComputedOf(c, items).ConflictBase ||
			out.Head != wf.ComputedOf(c, committed) || len(out.Fixes) != 1 || out.Fixes[0] != out.Head) {
			return amendDeltaOut{}, errors.New("conflict amendment is missing its exact committed base-to-head change")
		}
		previous := wf.ComputedOf(c, delta)
		out.CycleBase = previous.CycleBase
		if out.CycleBase == "" {
			out.CycleBase = out.Base
		}
		out.LandedHead = previous.LandedHead
		if !out.NoChange {
			out.LandedHead = out.Head
		}
		if out.NoChange || c.Count(routeBacks) > 0 {
			return out, nil
		}
		out.Round = in.Round + 1
		if in.Round > 0 || in.Conflict != nil {
			have, err := reportRounds(c)
			if err != nil {
				return amendDeltaOut{}, err
			}
			latest := in.Round
			if in.Conflict != nil {
				for round := range have {
					latest = max(latest, round)
				}
			}
			for round := latest; round >= 1; round-- {
				if have[round] {
					out.Prior = designRoastReportRef(round)
					break
				}
			}
		}
		if out.Prior.Path == "" {
			out.Gap = "No prior design roast report is available for this amendment."
		}
		return out, nil
	})
	var settled *wf.Compute[AmendRoastSettled, amendRoastMark]
	roast := wf.NewSub[AmendRoast](d, roastChild, func(c wf.Ctx) RoastInput {
		in := wf.InputOf[RedesignInput](c)
		delta := wf.ComputedOf(c, delta)
		return RoastInput{Mode: ModeDesign, Source: SourceAmendRoast, Head: delta.Head, Target: in.Spec,
			Iteration: delta.Round, Cap: in.RoundBase + 3 + in.Cycle, Prior: delta.Prior,
			EpicID: in.EpicID, Run: in.Run, Options: in.Options,
			Cycle: &RoastCycle{Base: delta.Base, Fixes: delta.Fixes, Diff: delta.Diff, Sections: delta.Sections, Reviewed: delta.Landed, Gap: delta.Gap}}
	})
	// AmendRoastSettled records the last emitted amend roast report and its
	// round. It reads only the settling child's own result, never its own
	// history, so a run adopted with a roast in flight (no earlier Settled
	// output) marks the same as a fresh one: a degraded roast may still emit a
	// report, and a reportless one must not lose the previous report.
	settled = wf.NewCompute[AmendRoastSettled](d, func(c wf.Ctx) (amendRoastMark, error) {
		res := wf.ChildResult(c, roast)
		prev := wf.ComputedOf(c, settled)
		prev.Hold = ""
		if len(res.RoundFindings) > 0 {
			l, err := observedLedger(c, ledgerRead)
			if err != nil {
				return amendRoastMark{}, err
			}
			l.requireObligation = wf.InputOf[RedesignInput](c).Options.RequireObligation
			prev.Batch = amendRoundWork(l, res.RoundFindings, amendSite(c))
		}
		mark, ok, err := amendRoastSettledMark(res, func() (map[int]bool, error) { return reportRounds(c) })
		if err != nil {
			// A failed listing is no evidence of an empty one. A mark this
			// cycle already recorded stays trustworthy; without one (the first
			// visit, as after adopting a run mid-roast) a guess could reissue
			// a round whose report exists, so a person decides.
			if prev.Known {
				return prev, nil
			}
			return amendRoastMark{}, fmt.Errorf("design report listing failed with no recorded amend roast round: %w", err)
		}
		if ok {
			mark.Known = true
			mark.Batch = prev.Batch
			return mark, nil
		}
		// A result that names no round (not a roast record path): number it
		// from this cycle's own history.
		if res.Report.Path == "" {
			return prev, nil
		}
		round := wf.ComputedOf(c, delta).Round
		return amendRoastMark{Report: res.Report, Round: round, Known: true, Batch: prev.Batch}, nil
	}).Observes(designReportsRead, ledgerRead)

	applied := wf.NewTerminal[RedesignApplied](d, wf.Success)
	// Aborted is written state-first (`aborted — <reason>`, invariant 11): the
	// executor records the state before the cleanup steps, so a crash anywhere
	// in them replays from the recorded state.
	aborted := wf.NewTerminal[RedesignAborted](d, wf.Stopped)
	thrash := wf.NewTerminal[RedesignThrash](d, wf.Stopped)
	// Unfiled is past the specs commit: it stops forward with the record left
	// at specs-committed (which resume replays), never as an abort.
	unfiled := wf.NewTerminal[RedesignUnfiled](d, wf.Stalled)
	amendRestored, amendQuarantined := d.Counter("amendScopeRestoredStop"), d.Counter("amendScopeQuarantined")
	scopeHeld := d.Counter("amendScopeHeld")
	filingApplied := d.Counter("amendFilingApplied")
	// The cycle's gate route (see beads-filed below); the ledger exit's gates
	// take it too.
	cycleGate := newGateRoute(d, "amend-{loop}-{cycle}", promoLedgerPath, "gateLedgerEntries", unfiled)
	cycleGate.RequireObligation = func(c wf.Ctx) bool { return wf.InputOf[RedesignInput](c).Options.RequireObligation }
	cycleGate.Scope = designGraphScope{VerifyBaseline: scopeEnabled, Enabled: func(c wf.Ctx) bool {
		return scopeEnabled
	}, PersonRequest: func(c wf.Ctx) string {
		return scopeRequest(c)
	}, Worktree: "{integrationWorktree}"}
	// The ledger is the root's, shared with the design and every other
	// cycle: each entry's heading names this cycle.
	cycleGate.Instance = cycleGate.Level
	cycleGate.runtimeIdentity = func(c wf.Ctx) (level, instance string) {
		in := wf.InputOf[RedesignInput](c)
		name := fmt.Sprintf("amend-%s-%d", in.Loop, in.Cycle)
		return name, name
	}
	routeGates(d, cycleGate)

	amend := wf.NewArtifact[AmendRecord](started, "amend", inRecords(amendScopedPath))
	for _, t := range []wf.State{applied, aborted, thrash, unfiled} {
		wf.Consumes(t, amend)
	}
	wf.Yield(applied, func(c wf.Ctx) RedesignResult {
		change := wf.ComputedOf(c, delta)
		return RedesignResult{Outcome: Applied, Amend: wf.RefOf(c, amend), AmendRounds: c.Count(amendRoasts),
			Base: change.CycleBase, Head: change.LandedHead,
			ConflictVerified: wf.InputOf[RedesignInput](c).Conflict != nil && wf.ComputedOf(c, conflictSettled).verified()}
	})
	wf.Yield(aborted, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Aborted, Amend: wf.RefOf(c, amend)} })
	wf.Yield(thrash, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Thrash, Amend: wf.RefOf(c, amend)} })
	wf.Yield(unfiled, func(c wf.Ctx) RedesignResult {
		result := RedesignResult{Outcome: Unfiled, Amend: wf.RefOf(c, amend)}
		if c.Count(filingApplied) > 0 {
			in := wf.InputOf[RedesignInput](c)
			result.Reopened = in.EpicID
			for _, f := range wf.ComputedOf(c, wire).Facts {
				result.Filed = append(result.Filed, f.ID)
			}
			if len(result.Filed) == 0 {
				for _, item := range effectivePlan(c, wf.ComputedOf(c, filed).Plan).Items {
					result.Filed = append(result.Filed, item.Title)
				}
			}
		}
		switch {
		case c.Count(amendRestored) > 0:
			result.Uncommitted = "restored"
		case c.Count(amendQuarantined) > 0:
			result.Uncommitted = "quarantined"
		}
		// Only a cycle that scope grading stopped is a scope hold; an
		// environment failure after the grade stays an ordinary unfiled
		// cycle (sw-cl86).
		if c.Count(scopeHeld) > 0 {
			result.Outcome = ScopeUnfiled
		}
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			result.Base, result.Head = wf.ComputedOf(c, items).ConflictBase, wf.ComputedOf(c, committed)
		}
		return result
	})

	// Route-back carries exactly the canonical IDs selected by the exit.
	var exit LedgerExitStates
	rb = wf.NewCompute[AmendRouteBack](d, func(c wf.Ctx) ([]RoundFinding, error) {
		ids := wf.ComputedOf(c, exit.Check).RouteBack
		batch := slices.Clone(wf.ComputedOf(c, settled).Batch)
		return slices.DeleteFunc(batch, func(f RoundFinding) bool { return !slices.Contains(ids, f.ID) }), nil
	})
	exit = ledgerExit(d, LedgerExitInputs{
		Owner: OwnerDesign, Site: amendSite,
		Budget: func(wf.Ctx) int { return 1 },
		Spent: func(c wf.Ctx) (int, bool) {
			return wf.InputOf[RedesignInput](c).Round + c.Count(amendRoasts), false
		},
		FixBatch: func(c wf.Ctx, _ Ledger) *ledgerFixBatch {
			ids := amendBatchIDs(wf.ComputedOf(c, settled).Batch)
			return &ledgerFixBatch{IDs: ids, Verify: ids, Closed: c.Count(routeBacks) > 0 || len(ids) == 0}
		},
		Fixer: rb, Onward: applied, Restart: unfiled,
		FixerVisits: ptr(wf.Const(1)),
		EpicBeads:   bd.ListByLabel("sp:{epic}"), Head: git.RevParse("{integrationWorktree}", "HEAD"),
		Epic:       func(c wf.Ctx) string { return wf.InputOf[RedesignInput](c).EpicID },
		Autonomous: wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true),
		Parked:     func(c wf.Ctx) bool { return wf.InputOf[RedesignInput](c).Options.Autonomous },
		Landed: func(c wf.Ctx, e LedgerEntry, _ []bd.Issue, _ string) (string, string, bool) {
			out := wf.ComputedOf(c, delta)
			if c.Count(routeBacks) > 0 && !slices.ContainsFunc(amendFixOut(c).Claimed, e.is) {
				return e.Bead, out.Head, false
			}
			return e.Bead, out.Head, slices.ContainsFunc(out.Landed, e.is)
		},
	})
	d.SetPolicy(wf.Policy(exit.Policy))
	rb.Then(rb.To(items, "route-back: amend again").With(routeBacks.Inc()))

	// AmendGiveUp: the first attempt aborts the cycle; a route-back attempt that
	// committed nothing is a no-op amend, back to the exit (past the first
	// attempt's commit nothing aborts).
	giveUp := wf.NewCompute[AmendGiveUp](d, func(c wf.Ctx) (bool, error) { return c.Count(routeBacks) > 0, nil })
	giveUpEnum := wf.NewEnum(d, "amend-give-up/route-back", false, true)
	giveUpAbort := giveUp.To(aborted, "first attempt: aborted, specs restored")
	giveUpRouteBack := giveUp.To(exit.Check, "route-back attempt: no amend, back to the exit")
	giveUpAfterRedirect := giveUp.To(unfiled, "redirected amendment did not produce a checked draft").Ends(wf.Stalled, endsStalled)
	wf.RouteValue(giveUp, giveUpEnum,
		wf.OnRoute(false, func(c wf.Ctx) wf.Edge[AmendGiveUp] {
			if c.Count(scopeRedirects) > 0 {
				return giveUpAfterRedirect
			}
			return giveUpAbort
		}, giveUpAbort, giveUpAfterRedirect),
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[AmendGiveUp] {
			if c.Count(scopeRedirects) > 0 {
				return giveUpAfterRedirect
			}
			return giveUpRouteBack
		}, giveUpRouteBack, giveUpAfterRedirect))

	// AmendItems: the work items, then the designer.
	items.Observes(ledgerRead, bd.ListByLabel("sp:{epic}"), amendTreeObs, amendHead)
	items.Retry(wf.Attempts(1, items.To(giveUp, "AmendItems failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, items.To(giveUp, "ledger unavailable: give up the attempt")).
		OnClass(wf.Blocked, items.To(giveUp, "work items not written: give up")))
	itemsBase := items.To(started, "work items written")
	// A route-back keeps the exit's work items (its route-back entries); only
	// the first attempt writes the open design entries.
	// The designer and amend-check both consume the scope of this attempt.
	// The initial code-loop attempt uses the Markdown ledger.
	openFile := func(attempt, content string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("amend-open", wf.Template("{amendRecordStem}"), attempt), inRecords(amendScopedOpenPath), content)
	}
	workFile := func(attempt, content string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("ledger-work", wf.Template("amend-{loop}-{cycle}"), attempt), inRecords(LedgerWorkItemsPath), content)
	}
	conflictRecord := func(name, value string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("redesign-conflict", wf.Template("{epic}"), wf.Template("{amendConflictID}"), name),
			inRecords("{amendRecordStem}-"+name+".json"), value+"\n")
	}
	items.Route(func(o amendItemsOut, c wf.Ctx) wf.Edge[AmendItems] {
		if scope := wf.InputOf[RedesignInput](c).Conflict; scope != nil {
			raw, _ := json.Marshal(struct {
				Conflict *ConflictAmendment `json:"decision"`
				Base     string             `json:"base"`
			}{scope, o.ConflictBase})
			return itemsBase.With(openFile("0", o.Open), conflictRecord("decision", string(raw)))
		}
		var effs []wf.Effect
		if c.Count(routeBacks) == 0 {
			effs = append(effs, workFile("0", o.Items))
		}
		if o.Open != "" {
			effs = append(effs, openFile(fmt.Sprint(c.Count(routeBacks)), o.Open))
		}
		return itemsBase.With(effs...)
	}, itemsBase, itemsBase.With(workFile("{attempt}", "{items}")), itemsBase.With(openFile("{attempt}", "{open}")),
		itemsBase.With(workFile("{attempt}", "{items}"), openFile("{attempt}", "{open}")),
		itemsBase.With(openFile("0", "{open}"), conflictRecord("decision", "")))

	// started
	toCheck := started.To(chk.Cmd, "amend written")
	startThrash := started.To(thrash, "lastGood breach")
	startScopeBreach := started.To(unfiled, "lastGood changed during a scope redirect").Ends(wf.Stalled, endsStalled)
	restoreDraft := restoreAmendSpecs(wf.KeyWith("redesign", wf.Template("{loop}"), wf.Template("{amendEffectPart}"), "restore", "no-amend"))
	noAmend := started.To(giveUp, "aborted — no amend produced").Optional().With(restoreDraft)
	blockedAmend := started.To(giveUp, "amend blocked: aborted, specs restored").Optional().With(restoreDraft)
	started.Spec(tieredPromptFile(stateOf(d, "Started"), SkillPrompt("super-design/amend-prompt.md"), wf.ChildInput(), amend,
		wf.Bound("LOOP", "{loop}"), wf.Bound("K", "{cycle}"),
		// The spec files the amend may edit: the root spec, then any nested spec beside it.
		wf.Bound("SPEC_PATHS", "the root spec "+inWorktree(SpecPath)+", then every nested spec matching "+inWorktree(amendSpecPathspec)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("AMEND_RECORD_PATH", inRecords(amendScopedPath)),
		wf.Bound("LEDGER_PATH", inRecords(FindingsLedgerPath)),
		wf.Bound("OPEN_ITEMS", inRecords(amendScopedOpenPath)),
		wf.Bound("STEP_BACK_PATH", "the step-back record of round {round} in "+inRecords("")+
			" ({slug}-roast-<mode>-{round}-step-back.md; mode design for the design loop, pr for the code loop)"),
		wf.Bound("TASK_TREE_DUMP_PATH", inRecords(treeDumpPath)),
		wf.Bound("REPORT_PATHS", "the roast reports in "+inRecords("")+", oldest first ({slug}-roast-<mode>-<round>.md)"),
		wf.Bound("REJECTS", "the reject: lines of the failed amend-check run in "+inRecords(amendScopedRejectsPath)+
			" (none when that file is absent or empty: the first attempt)"),
		wf.Bound("LEDGER_WORK_ITEMS", inRecords(LedgerWorkItemsPath))),
		wf.Attempts(2, noAmend).OnClass(wf.Blocked, blockedAmend),
		commitSubmissionCheck("lastGood", "{integrationWorktree}", commitAt("HEAD", func(o AmendDraft) string { return o.LastGood }),
			AmendDraft{Status: AmendWritten, LastGood: checkExampleHead}, AmendDraft{Status: AmendWritten}))
	started.RouteCases(wf.Cases(func(o AmendDraft) StartStatus { return o.Status }, starts,
		wf.On(AmendWritten, toCheck), wf.OnRoute(LastGoodBreach, func(c wf.Ctx) wf.Edge[Started] {
			if c.Count(scopeRedirects) > 0 {
				return startScopeBreach
			}
			return startThrash
		}, startScopeBreach, startThrash)))

	// amend-checked
	commitEdge := chk.To(committed, "ok").Optional()
	commitSpecs := func(key wf.Key, message wf.Text) wf.Effect {
		return git.CommitGlob(key, "{integrationWorktree}", message.Raw(), amendSpecPathspec).
			WithTemplateArg(wf.Template("{integrationWorktree}"), "worktree").
			WithTemplateArg(message, "message").
			WithTemplateArg(wf.Template(amendSpecPathspec), "globs", "0")
	}
	specCommit := func(coverage string) wf.Effect {
		return commitSpecs(wf.KeyWith(wf.Template(amendSpecCommitKey)), wf.TextOf(wf.Template("redesign {loop}-{cycle}: amend specs"), coverage))
	}
	toCommit := commitEdge.With(specCommit(""))
	conflictCommit := commitEdge.With(commitSpecs(
		wf.KeyWith("redesign-conflict", wf.Template("{epic}"), wf.Template("{amendConflictID}"), "specs"),
		wf.TextOf(wf.Template("Resolve requirement conflict {amendConflictID}"))))
	withCoverage := func(checked string, entries []coverageDisposition) wf.Edge[AmendChecked] {
		digest := amendCoverageDigest(checked)
		return commitEdge.With(specCommit("\n\nCoverage-SHA256: "+digest), amendReviewCoverageEffect(digest, publishAmendedCoverage(entries, ""), ""))
	}
	proposalRead := shell.Observe(shell.Run("bash", "-c", amendCoverageCommitRead, "amend-coverage-proposal", amendSpecCommitKey).In("{integrationWorktree}"))
	proposal := wf.NewCompute[AmendCoverageProposed](d, func(c wf.Ctx) (amendCoverageProposal, error) {
		if wf.EdgeOutcome(c).Failed() {
			return amendCoverageProposal{}, errors.New("the spec commit failed before coverage approval")
		}
		r, err := wf.Observed(c, proposalRead)
		if err != nil {
			return amendCoverageProposal{}, err
		}
		if r.Exit != 0 {
			return amendCoverageProposal{}, fmt.Errorf("read coverage proposal from spec commit: %s", strings.TrimSpace(r.Stderr))
		}
		return readAmendCoverageProposal(r.Stdout, amendCoverageSource(c))
	})
	proposal.Observes(proposalRead)
	proposalStop := proposal.To(unfiled, "coverage proposal unavailable")
	proposal.Retry(wf.Attempts(1, proposalStop).
		OnClass(wf.Blocked, proposal.To(unfiled, "coverage proposal could not be presented")).
		OnClass(wf.Unavailable, proposal.To(unfiled, "coverage proposal read unavailable")))
	answers := wf.NewEnum(d, "amend-coverage-approval", "accept", "keep-unmet")
	approval := wf.NewGate[AmendCoverageApproval](d,
		"Only a person may answer. Read the coverage proposal from this spec commit. Accept the exact rows marked changed, with their platform or trigger, allowed behavior and guarantees, or keep them unmet. The other rows stay unmet.",
		answers, wf.Reserved)
	preview := wf.NewArtifact[amendCoverageProposal](proposal, "coverage proposal", inRecords(amendCoverageProposalPath))
	approval.Presents(preview)
	offer := proposal.To(approval, "ask a person about proposed coverage changes")
	noProposal := proposal.To(committed, "no committed coverage proposal")
	show := func(p amendCoverageProposal) wf.Edge[AmendCoverageProposed] {
		return offer.With(coverageFileEffect(wf.KeyWith("amend-coverage-proposal", wf.Template("{loop}"), wf.Template("{cycle}"), wf.Template("{lastGood}")), preview.Path(), p.preview()))
	}
	proposal.Route(func(p amendCoverageProposal, _ wf.Ctx) wf.Edge[AmendCoverageProposed] {
		if len(p.Entries) == 0 {
			return noProposal
		}
		return show(p)
	}, noProposal, show(amendCoverageProposal{}))
	approve := approval.To(committed, "person accepted exact coverage proposal").Optional()
	keep := approval.To(committed, "person kept coverage unmet").Optional()
	publish := func(edge wf.Edge[AmendCoverageApproval], p amendCoverageProposal, accepted, frozen bool) wf.Edge[AmendCoverageApproval] {
		decision := ""
		if accepted {
			decision = "AmendCoverageApproval accept for " + p.Digest
		}
		entries, preview := publishAmendedCoverage(p.Entries, decision), amendCoverageDigest(p.preview())
		if frozen {
			return edge.With(frozenAmendCoverageEffect(p.Digest, entries, preview))
		}
		return edge.With(amendReviewCoverageEffect(p.Digest, entries, preview))
	}
	approval.Answers(wf.OnRoute("accept", func(c wf.Ctx) wf.Edge[AmendCoverageApproval] {
		return publish(approve, wf.ComputedOf(c, proposal), true, scopeEnabled)
	}, publish(approve, amendCoverageProposal{}, true, false), publish(approve, amendCoverageProposal{}, true, true)), wf.OnRoute("keep-unmet", func(c wf.Ctx) wf.Edge[AmendCoverageApproval] {
		return publish(keep, wf.ComputedOf(c, proposal), false, scopeEnabled)
	}, publish(keep, amendCoverageProposal{}, false, false), publish(keep, amendCoverageProposal{}, false, true)))
	rejectedAttempt := wf.NewCompute[AmendRejectedAttempt](d, func(c wf.Ctx) (Ledger, error) {
		if wf.EdgeOutcome(c).Failed() {
			return Ledger{}, errors.New("the rejected follow-up's specs could not be restored")
		}
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return Ledger{}, err
		}
		return l.RecordAmendAttempt(amendBatchIDs(wf.ComputedOf(c, rb)), amendSite(c), "amendment rejected and restored"), nil
	}).Observes(ledgerRead)
	rejectedBase := rejectedAttempt.To(giveUp, "rejected fix attempt recorded")
	rejectedWrite := func(l Ledger) wf.Edge[AmendRejectedAttempt] {
		return rejectedBase.With(ledgerWriteEffect(wf.KeyWith("ledger", "amend-rejected-attempt", wf.Template("amend-{loop}-{cycle}")), l))
	}
	rejectedAttempt.Route(func(l Ledger, _ wf.Ctx) wf.Edge[AmendRejectedAttempt] { return rejectedWrite(l) }, rejectedWrite(NewLedger()))
	rejectedAttempt.Retry(wf.Attempts(1, rejectedAttempt.To(unfiled, "rejected fix attempt could not be recorded")).
		OnClass(wf.Unavailable, rejectedAttempt.To(unfiled, "rejected fix attempt evidence unavailable")).
		OnClass(wf.Blocked, rejectedAttempt.To(unfiled, "rejected fix attempt receipt not written: stop forward")))
	redispatch := chk.To(started, "rejected: restore specs, re-dispatch Amend Mode once").Optional().With(rejects.Inc(), restoreSpecs("reject"))
	rejectedTwice := chk.To(giveUp, "aborted — amend rejected twice").Optional().With(restoreSpecs("rejected-twice"))
	rejectedFix := chk.To(rejectedAttempt, "rejected follow-up: restore specs and record the outcome").
		OptionalRoutedBy("AmendRejectedAttempt checks that restoration succeeded").With(restoreSpecs("rejected-twice"))
	fixCall := chk.To(chk.Cmd, "bad invocation: fix the call and re-run, no restore")
	badCall := chk.To(giveUp, "aborted — amend-check bad invocation not fixed").Optional().With(restoreSpecs("bad-call"))
	toProposal := chk.To(proposal, "spec committed: present coverage proposal").Optional()
	withProposal := func(checked string) wf.Edge[AmendChecked] {
		trailers := "\n\nCoverage-SHA256: " + amendCoverageDigest(checked) +
			"\nCoverage-Proposal: " + base64.StdEncoding.EncodeToString([]byte(checked))
		return toProposal.With(specCommit(trailers))
	}
	// The standalone route keeps the established commit adapter. super-auto
	// snapshots and revalidates the draft, then publishes only its graded tree.
	scopeFrozen := shell.Command[AmendScopeFreeze](d, shell.Run("bash", "-c", freezeAmendCandidateScript, "freeze-amend-candidate",
		frozenAmendGitScript, "{lastGood}", amendSpecPathspec, inRecords(frozenAmendDirectory),
		inRecords(frozenAmendCandidate), inRecords(amendScopedPath), SpecPath,
		AmendCheck.Argv[1], AmendFileBeads.Argv[1], frozenAmendBranch, "--loop", "{loop}", "--ledger", inRecords(FindingsLedgerPath),
		"--open", inRecords(amendScopedOpenPath), "--conflict", "{amendConflictID}",
		"--sweeps", "{amendSweeps}", "--closed", "{amendClosed}").In("{integrationWorktree}"))
	gradeFrozen := chk.To(scopeFrozen, "validated amendment: grade frozen candidate").With(scopeVisited.Inc())
	frozenRead := shell.Observe(shell.Run("cat", "--", inRecords(frozenAmendCandidate)).In("{integrationWorktree}"))
	frozen := wf.NewCompute[AmendScopeCandidate](d, func(c wf.Ctx) (frozenAmendCandidateOut, error) {
		r, err := wf.Observed(c, frozenRead)
		if err != nil {
			return frozenAmendCandidateOut{}, err
		}
		var o frozenAmendCandidateOut
		if r.Exit != 0 || json.Unmarshal([]byte(r.Stdout), &o) != nil ||
			len(o.Digest) != 64 || len(o.Record) != 64 || o.Parent != wf.OutputOf(c, started).LastGood {
			return frozenAmendCandidateOut{}, errors.New("the validated frozen amendment could not be read")
		}
		tree, err := readGateTree(c, amendTreeObs)
		if err != nil {
			return frozenAmendCandidateOut{}, err
		}
		// The frozen manifest names repo-relative paths (git diff-tree): the
		// root spec is compared in that form (sw-vm74).
		rootSpec, err := repoRelativePath(c, SpecPath)
		if err != nil {
			return frozenAmendCandidateOut{}, err
		}
		if err := checkFrozenAmendBaseline(o, rootSpec); err != nil {
			// Started's spec edit changed the accepted launch baseline: it
			// revises the edit (sw-65vl).
			return frozenAmendCandidateOut{}, wf.RejectOf(started, err.Error())
		}
		err = graphAuditBefore(wf.ComputedOf(c, items).ScopeTracker, tree)
		return o, err
	}).Observes(frozenRead, amendTreeObs)
	freezeFailed := scopeFrozen.To(unfiled, "frozen amendment could not be validated").Ends(wf.Stalled, endsStalled)
	scopeFrozen.RouteExit(scopeFrozen.To(frozen, "frozen amendment validated"), freezeFailed)
	scopeFrozen.Retry(wf.Attempts(1, freezeFailed).OnClass(wf.Unavailable, freezeFailed).OnClass(wf.Blocked, freezeFailed))
	candidateFailed := frozen.To(unfiled, "frozen amendment could not be projected").Ends(wf.Stalled, endsStalled)
	frozen.Retry(wf.Attempts(1, candidateFailed).OnClass(wf.Unavailable, candidateFailed).OnClass(wf.Blocked, candidateFailed))
	scopeInput := func(c wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: frozenAmendScopeRequest(scopeRequest(c), wf.InputOf[RedesignInput](c), wf.ComputedOf(c, frozen), wf.OutputOf(c, started))}
	}
	grade := wf.NewSub[AmendScopeGrade](d, scopeGradeGate(scopeEnabled), scopeInput)
	var restored *wf.Compute[AmendScopeRestored, string]
	frozen.ThenTo(grade, "grade exact checked specs and work")
	amendAccepted, amendCurrent := scopeGradeBaselineObservation(), topScopeSpecRead()
	scopeSettled := wf.NewCompute[AmendScopeSettle](d, func(c wf.Ctx) (frozenAmendDecision, error) {
		o := wf.ChildResult(c, grade)
		req := scopeInput(c).Request
		if !scopeGateMatches(req, o.Receipt) {
			return frozenAmendDecision{Route: "stop", Reason: o.Reason}, nil
		}
		if scopeEnabled && (o.Receipt.Route == "proceed" || o.Receipt.Route == "redirect") {
			if err := checkScopeGateRelease(c, req, o, amendAccepted, amendCurrent); err != nil {
				return frozenAmendDecision{Route: "stop", Reason: err.Error()}, nil
			}
		}
		if o.Receipt.Route == "redirect" && o.Receipt.CandidateID == wf.ComputedOf(c, restored) {
			return frozenAmendDecision{Route: "stop", Reason: "the redirected amendment repeated the same checked candidate"}, nil
		}
		if o.Receipt.Route != "proceed" {
			reason, _ := json.Marshal(o.Receipt.Partition)
			return frozenAmendDecision{Route: o.Receipt.Route, Reason: strings.TrimSpace(o.Reason + "\n" + string(reason))}, nil
		}
		in := wf.InputOf[RedesignInput](c)
		if in.Conflict != nil {
			return frozenAmendDecision{Route: o.Receipt.Route, Message: fmt.Sprintf("Resolve requirement conflict %s\n\nEffect-Key: redesign-conflict/%s/%s/specs",
				in.Conflict.ID, in.EpicID, in.Conflict.ID)}, nil
		}
		draft := wf.ComputedOf(c, frozen)
		message := fmt.Sprintf("redesign %s-%d: amend specs", in.Loop, in.Cycle)
		entries := amendedCoverage(draft.Coverage, amendCoverageSource(c))
		if len(entries) > 0 {
			message += "\n\nCoverage-SHA256: " + amendCoverageDigest(draft.Coverage)
			if !in.Options.Autonomous && slices.ContainsFunc(entries, func(d coverageDisposition) bool {
				return d.Status == "changed" && d.bounded()
			}) {
				message += "\nCoverage-Proposal: " + base64.StdEncoding.EncodeToString([]byte(draft.Coverage))
			}
		}
		message += fmt.Sprintf("\n\nEffect-Key: redesign/%s/%d/specs/%s", in.Loop, in.Cycle, draft.Parent)
		return frozenAmendDecision{Route: o.Receipt.Route, Message: message}, nil
	})
	if scopeEnabled {
		scopeSettled.Observes(amendAccepted, amendCurrent)
		unavailable := scopeSettled.To(unfiled, "accepted amendment baseline unavailable at release").Ends(wf.Stalled, endsStalled)
		blocked := scopeSettled.To(unfiled, "accepted amendment baseline blocked at release").Ends(wf.Stalled, endsStalled)
		scopeSettled.Retry(wf.Attempts(1, unavailable).OnClass(wf.Unavailable, unavailable).OnClass(wf.Blocked, blocked))
	}
	toSettlement := grade.To(scopeSettled, "check amendment scope receipt")
	grade.Exits(wf.OnExit[ScopeGradeProceed](toSettlement), wf.OnExit[ScopeGradeRedirect](toSettlement), wf.OnExit[ScopeGradeStop](toSettlement))
	grade.Retry(wf.Attempts(1, toSettlement).OnClass(wf.Unavailable, toSettlement).OnClass(wf.Blocked, toSettlement))
	publicationRead := shell.Observe(shell.Run("bash", "-c", recheckAmendPublicationScript, "check-amend-publication",
		verifyAmendPublicationScript, frozenAmendGitScript, "{lastGood}", amendSpecPathspec,
		inRecords(frozenAmendDirectory), inRecords(frozenAmendPublication), inRecords(amendScopedPath), frozenAmendBranch).In("{integrationWorktree}"))
	checkScopePublication := func(c wf.Ctx) (string, error) {
		r, err := wf.Observed(c, publicationRead)
		if err != nil {
			return "", err
		}
		draft, decision := wf.ComputedOf(c, frozen), wf.ComputedOf(c, scopeSettled)
		var o frozenAmendPublicationOut
		if r.Exit != 0 || json.Unmarshal([]byte(r.Stdout), &o) != nil ||
			decision.Route != "proceed" || o.Digest != draft.Digest || o.Record != draft.Record ||
			o.Message != decision.Message || o.Head == "" {
			return "", fmt.Errorf("published amendment did not match its approved frozen candidate: %s", strings.TrimSpace(r.Stderr))
		}
		if scopeEnabled {
			request := scopeInput(c).Request
			request.Head = o.Head
			if err := checkScopeGateRelease(c, request, wf.ChildResult(c, grade), amendAccepted, amendCurrent); err != nil {
				return "", err
			}
		}
		return o.Head, nil
	}
	published := wf.NewCompute[AmendScopePublished](d, func(c wf.Ctx) (string, error) {
		if wf.EdgeOutcome(c).Failed() {
			return "", errors.New("approved frozen amendment was not published")
		}
		return checkScopePublication(c)
	}).Observes(publicationRead)
	if scopeEnabled {
		published.Observes(amendAccepted, amendCurrent)
	}
	quarantine := published.To(unfiled, "approved frozen amendment could not be verified").Ends(wf.Stalled, endsStalled)
	published.Retry(wf.Attempts(1, quarantine).OnClass(wf.Unavailable, quarantine).OnClass(wf.Blocked, quarantine))
	verified := published.To(committed, "approved frozen amendment published")
	verifiedProposal := published.To(proposal, "approved frozen amendment published: present coverage proposal")
	withFrozenCoverage := func(checked string, entries []coverageDisposition) wf.Edge[AmendScopePublished] {
		return verified.With(frozenAmendCoverageEffect(amendCoverageDigest(checked), publishAmendedCoverage(entries, ""), ""))
	}
	published.Route(func(_ string, c wf.Ctx) wf.Edge[AmendScopePublished] {
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			return verified
		}
		checked := wf.ComputedOf(c, frozen).Coverage
		if strings.Contains(wf.ComputedOf(c, scopeSettled).Message, "\nCoverage-Proposal: ") {
			return verifiedProposal
		}
		if entries := amendedCoverage(checked, amendCoverageSource(c)); len(entries) > 0 {
			return withFrozenCoverage(checked, entries)
		}
		return verified
	}, verified, verifiedProposal, withFrozenCoverage("", nil))
	restored = wf.NewCompute[AmendScopeRestored](d, func(c wf.Ctx) (string, error) {
		if wf.EdgeOutcome(c).Failed() {
			return "", errors.New("the amendment draft could not be restored without touching outside edits")
		}
		if wf.ComputedOf(c, scopeSettled).Route == "redirect" && c.Count(scopeRedirects) < 2 {
			return wf.ChildResult(c, grade).Receipt.CandidateID, nil
		}
		return "", nil
	})
	restoreFailed := restored.To(unfiled, "scope decision left the amendment quarantined").Ends(wf.Stalled, endsStalled).With(amendQuarantined.Inc(), scopeHeld.Inc())
	// An out-of-scope verdict returns the amendment to Started once with the
	// grader's gaps, then stops it (sw-65vl).
	type AmendScopeVerdict struct{}
	amendVerdict := wf.NewCompute[AmendScopeVerdict](d, func(c wf.Ctx) (scopeGateOutput, error) { return wf.ChildResult(c, grade), nil })
	verdictStop := amendVerdict.To(unfiled, "amendment scope grading stopped").Ends(wf.Stalled, endsStalled).With(amendRestored.Inc(), scopeHeld.Inc())
	verdictBack := amendVerdict.SendBack(started, "nothing in the amendment is in scope: revise it", scopeVerdictReasons, wf.Const(1), verdictStop)
	amendVerdict.Route(func(o scopeGateOutput, _ wf.Ctx) wf.Edge[AmendScopeVerdict] {
		if scopeVerdictStop(o) {
			return verdictBack
		}
		return verdictStop
	}, verdictBack, verdictStop)
	restoreStop := restored.To(amendVerdict, "amendment scope grading stopped: read the verdict")
	restoreRedirect := restored.To(started, "scope redirect: revise the restored amendment").With(scopeRedirects.Inc())
	restored.Retry(wf.Attempts(1, restoreFailed).OnClass(wf.Unavailable, restoreFailed).OnClass(wf.Blocked, restoreFailed))
	restored.Route(func(candidate string, _ wf.Ctx) wf.Edge[AmendScopeRestored] {
		if candidate != "" {
			return restoreRedirect
		}
		return restoreStop
	}, restoreRedirect, restoreStop)
	wf.Measure(restored, "2 - amendScopeRedirects: a scope redirect increments the count and the exhausted route stops")
	publishBase := scopeSettled.To(published, "publish approved frozen amendment").OptionalRoutedBy("AmendScopePublished verifies commit and worktree")
	restoreBase := scopeSettled.To(restored, "restore rejected frozen amendment").OptionalRoutedBy("AmendScopeRestored verifies exact scoped restore")
	publishFrozen := func(o frozenAmendDecision, draft frozenAmendCandidateOut) wf.Edge[AmendScopeSettle] {
		return publishBase.With(shell.Effect(wf.KeyWith("amend-scope-publish", wf.Template("{amendRecordStem}"), draft.Digest, draft.Record),
			shell.RunWith("bash", "-c", persistAmendPublicationScript, "publish-frozen-amend",
				verifyAmendPublicationScript, frozenAmendGitScript, wf.Template("{lastGood}"), wf.Template(amendSpecPathspec),
				effectRecordPath(frozenAmendDirectory), draft.Digest, draft.Record,
				effectRecordPath(amendScopedPath), effectRecordPath(frozenAmendPublication), wf.Template(frozenAmendBranch)).
				WithStdin(base64.StdEncoding.EncodeToString([]byte(o.Message))).InTemplate(wf.Template("{integrationWorktree}"))))
	}
	restoreFrozen := func(o frozenAmendDecision, draft frozenAmendCandidateOut, redirect int) wf.Edge[AmendScopeSettle] {
		return restoreBase.With(shell.Effect(wf.KeyWith("amend-scope-restore", wf.Template("{amendRecordStem}"), strconv.Itoa(redirect), draft.Digest, draft.Record),
			shell.RunWith("bash", "-c", restoreFrozenAmendmentScript, "restore-frozen-amend",
				verifyAmendPublicationScript, frozenAmendGitScript, wf.Template("{lastGood}"), wf.Template(amendSpecPathspec),
				effectRecordPath(frozenAmendDirectory), draft.Digest, draft.Record, effectRecordPath(amendScopedPath),
				effectRecordPath(amendScopedRejectsPath), o.Reason, wf.Template(frozenAmendBranch)).InTemplate(wf.Template("{integrationWorktree}"))))
	}
	scopeSettled.Route(func(o frozenAmendDecision, c wf.Ctx) wf.Edge[AmendScopeSettle] {
		draft := wf.ComputedOf(c, frozen)
		if o.Route == "proceed" {
			return publishFrozen(o, draft)
		}
		return restoreFrozen(o, draft, c.Count(scopeRedirects))
	}, publishFrozen(frozenAmendDecision{}, frozenAmendCandidateOut{}), restoreFrozen(frozenAmendDecision{}, frozenAmendCandidateOut{}, 0))
	// Arrivals = 1 + re-dispatches (rejects) + bad-invocation repairs, so cap =
	// 2 + rejects leaves one repair of a wrong call: arrival 1 is the check,
	// arrival 2 the repaired call, the third takes the over edge. Each site-2
	// route-back is one more attempt with its own check.
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(rejects)).Plus(wf.Count(routeBacks)).Plus(wf.Count(scopeRedirects)), badCall)
	conflictReject := chk.To(giveUp, "conflict amendment failed its one scoped check").Optional().With(restoreConflictSpecs("rejected"))
	chk.Cmd.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[AmendChecked] {
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			if AmendExit(r.Exit) != AmendOK || (r.Output != "" && strings.HasPrefix(r.Stdout, "... <")) ||
				wf.ComputedOf(c, items).ConflictBase != wf.OutputOf(c, started).LastGood {
				return conflictReject
			}
			if scopeEnabled {
				return gradeFrozen
			}
			return conflictCommit
		}
		switch AmendExit(r.Exit) {
		case AmendOK:
			if r.Output != "" && strings.HasPrefix(r.Stdout, "... <") {
				return fixCall
			}
			if scopeEnabled {
				return gradeFrozen
			}
			_, checked, _ := strings.Cut(r.Stdout, "\nvalidated-amend:\n")
			if entries := amendedCoverage(checked, amendCoverageSource(c)); len(entries) > 0 {
				if !wf.InputOf[RedesignInput](c).Options.Autonomous &&
					slices.ContainsFunc(entries, func(d coverageDisposition) bool { return d.Status == "changed" && d.bounded() }) {
					return withProposal(checked)
				}
				return withCoverage(checked, entries)
			}
			return toCommit
		case AmendRejected:
			// One re-dispatch per attempt: attempt k (k-1 route-backs) may
			// re-dispatch while the rejects so far stay under k.
			if c.Count(rejects) >= 1+c.Count(routeBacks) {
				if c.Count(routeBacks) > 0 {
					return rejectedFix
				}
				return rejectedTwice
			}
			return redispatch
		default:
			return fixCall
		}
	}, toCommit, rejectedTwice, rejectedFix, redispatch, fixCall, withCoverage("", nil), withProposal(""), conflictReject, conflictCommit, gradeFrozen)

	// specs-committed
	// SpecsCommitted reads git: past the specs commit an unreachable read stops
	// forward as unfiled, never as an abort.
	committed.Observes(git.Head("{integrationWorktree}"), git.RevParse("{integrationWorktree}", "{lastGood}"))
	committed.Retry(wf.Attempts(1, committed.To(unfiled, "SpecsCommitted failed x1")).
		OnClass(wf.Unavailable, committed.To(unfiled, "git read unavailable after the specs commit: stop forward")))
	ordinaryCommit := committed.To(claims, "specs at HEAD")
	claimReady := wf.NewCompute[AmendScopeClaimReady](d, checkScopePublication).Observes(publicationRead)
	if scopeEnabled {
		claimReady.Observes(amendAccepted, amendCurrent)
	}
	claimReadyStop := claimReady.To(unfiled, "approved amendment no longer matches HEAD before claims").Ends(wf.Stalled, endsStalled)
	claimReady.Retry(wf.Attempts(1, claimReadyStop).OnClass(wf.Unavailable, claimReadyStop).OnClass(wf.Blocked, claimReadyStop))
	frozenClaims := claimReady.To(claims, "frozen spec commit verified for claims")
	frozenConflict := claimReady.To(delta, "frozen conflict spec verified for focused review")
	claimReady.Route(func(_ string, c wf.Ctx) wf.Edge[AmendScopeClaimReady] {
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			return frozenConflict
		}
		return frozenClaims
	}, frozenClaims, frozenConflict)
	frozenCommit := committed.To(claimReady, "verify approved amendment before claims")
	conflictCommitted := committed.To(delta, "conflict specs at HEAD: verify before filing work")
	conflictNoCommit := committed.To(unfiled, "the conflict amendment did not commit a spec change").Ends(wf.Stalled, endsStalled)
	committed.Route(func(head string, c wf.Ctx) wf.Edge[SpecsCommitted] {
		if scopeEnabled {
			return frozenCommit
		}
		if wf.InputOf[RedesignInput](c).Conflict == nil {
			return ordinaryCommit
		}
		if head == "" {
			return conflictNoCommit
		}
		return conflictCommitted
	}, ordinaryCommit, frozenCommit, conflictCommitted, conflictNoCommit)

	// amend claims (writer 4): after the commit, never before, so a restored
	// amend claims nothing.
	claims.Observes(ledgerRead)
	claims.Retry(wf.Attempts(1, claims.To(unfiled, "AmendClaims failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, claims.To(unfiled, "ledger unavailable after the specs commit: stop forward")).
		OnClass(wf.Blocked, claims.To(unfiled, "claims not recorded: unfiled")))
	claimsBase := claims.To(filed, "claims recorded")
	claims.Route(func(l Ledger, _ wf.Ctx) wf.Edge[AmendClaims] {
		return claimsBase.With(ledgerWriteEffect(wf.KeyWith("ledger", wf.Template("amend-{loop}-{cycle}"), wf.Template("{lastGood}"), strconv.Itoa(l.Seq)), l))
	}, claimsBase.With(ledgerWriteEffect(wf.KeyWith("ledger", wf.Template("amend-{loop}-{cycle}"), wf.Template("{lastGood}"), wf.Template("{seq}")), NewLedger())))

	// beads-filed
	// The declared candidate keeps the template bead for render and hash; the
	// route closure returns the same edge with one concrete bd.Create per item.
	// Dependencies need the filed ids, so BeadsWire files them after reading the
	// tracker.
	label := "sp:redesign-{loop}-{cycle}"
	issue := bd.Issue{Title: "{work.title}", Description: "{work.description}", Labels: []string{label},
		Parent: "{work.parent}", NoInheritLabels: true, RootLabel: "sp:{epic}"}
	// Past the specs commit only an environment outage stops forward as
	// unfiled (the tracker or the ledger unreachable, a git failure, a record
	// that cannot be read). A graph gate refusal its repair cannot clear, and
	// a write the tracker keeps refusing after its repair, are recorded as a
	// gap in the root's promotion ledger and the cycle goes on (design
	// owner's ruling on eval run r2-sol): the calling loop's next fix round
	// and the report read them there.
	wiredChk := graphGateRouted[RedesignGated, RedesignGateRepair, RedesignGateSpent](graphGate, d, "{epic}", delta, cycleGate)
	wireBase := filed.To(wire, "beads filed").With(filingApplied.Inc())
	toWire := wireBase.With(bd.UpdateStatus(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "reopen"), "{epic}", bd.Open), amendWireNoteEffect(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "revise", "{work.id}", "{note.digest}"), "{work.id}", "{note}"), bd.Create(wf.KeyOf("bd", label, "{epic}", "{work.parent}", "{work.title}"), issue))
	filedGiveUp := filed.To(unfiled, "bead filing exhausted after the specs commit: stop, record stays specs-committed")
	filed.Observes(amendFileBeads, bd.ListByLabel("{amendBeadLabel}"), bd.Show("{epic}"), bd.ListByLabel("sp:{epic}"), ledgerRead, recordSum, amendTreeObs)
	holdAnswers := wf.NewEnum(d, "beads-filed-hold-answer", beadsFiledRetry, beadsFiledStop)
	hold := wf.NewGate[BeadsFiledHold, beadsFiledHoldAnswer](d, "The amendment names a parent or superseded bead outside the run's task tree. Read the BeadsFiled journal hold reason, then repair the tree, or only the parent: fields and supersedes: lines of the amend record (any other change to its work is refused), and retry; stop ends the cycle unfiled. Only a person may answer.", holdAnswers, wf.Reserved)
	hold.Answers(wf.On(beadsFiledRetry, hold.To(filed, "identities repaired: file the beads again")),
		wf.On(beadsFiledStop, hold.To(unfiled, "person stopped bead filing").Ends(wf.Stalled, endsHuman)))
	// No route holds for a person over an identity now (guard-audit ruling
	// 8): BeadsFiledRepair, an amend designer unit, is given the reason once
	// and returns identity edits (a parent for a work item, a supersedes line
	// to give up) that the engine applies; what is still unresolvable after
	// it, and every supersedes line given up, is recorded in the design
	// ledger as a gap.
	toHold := filed.To(hold, "unresolvable amendment tracker identity: hold for a person").Unreachable(legacyHoldReason)
	identityRepair = wf.NewAgent[BeadsFiledRepair, identityRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	identityRepair.Spec(tieredPromptFile(stateOf(d, "BeadsFiledRepair"), SkillPrompt("super-design/amend-identity-prompt.md"),
		wf.As("FILING", wf.Out(filed)), wf.Bound("AMEND_RECORD_PATH", inRecords(amendScopedPath)), wf.Bound("ROOT_EPIC_ID", "{epic}")),
		wf.Attempts(2, identityRepair.To(filed, "identity repair failed twice: file with the unresolvable identities dropped")).
			OnClass(wf.Blocked, identityRepair.To(filed, "identity repair blocked: file with the unresolvable identities dropped")),
		// The unit returns its edits; it does not touch the record, whose
		// work items, owners: and amended: lines were checked and committed
		// against. The record must be byte-identical to the one filed from.
		wf.Checkf("amend-record-unchanged", func(_ identityRepairOut, c wf.Ctx) error {
			want := wf.ComputedOf(c, filed).RecordSum
			r, err := wf.Observed(c, recordSum)
			// A checksum that cannot be read or compared is not a pass: an
			// edit to owners: or amended: would go unnoticed.
			const unverified = "; the record could not be verified unchanged, so this hand-back is not taken: return your identity edits in the result again once the record can be read"
			switch {
			case err != nil:
				return fmt.Errorf("the amend record's checksum could not be read (%v)%s", err, unverified)
			case r.Exit != 0:
				return fmt.Errorf("the amend record's checksum could not be read (exit %d: %s)%s", r.Exit, strings.TrimSpace(r.Stderr), unverified)
			case want == "":
				return fmt.Errorf("the amend record's checksum could not be read when it was filed from, so there is nothing to compare it with%s", unverified)
			}
			if got := strings.TrimSpace(r.Stdout); got != want {
				return fmt.Errorf("the amend record changed (checksum %s, was %s): restore it to the committed text and return your identity edits in the result; the record is not yours to edit here", got, want)
			}
			return nil
		}).Observes(recordSum).
			Accepts(identityRepairOut{Parents: []identityParent{}, DropSupersedes: []string{}, Summary: "no edit"},
				wf.ExampleComputedOf(filed, beadFiling{RecordSum: "abc"}), wf.ExampleObserved(recordSum, shell.Result{Stdout: "abc\n"})).
			Refuses(identityRepairOut{Parents: []identityParent{}, DropSupersedes: []string{}, Summary: "edited the record"},
				"the amend record changed (checksum def, was abc): restore it to the committed text and return your identity edits in the result; the record is not yours to edit here",
				wf.ExampleComputedOf(filed, beadFiling{RecordSum: "abc"}), wf.ExampleObserved(recordSum, shell.Result{Stdout: "def\n"})).
			Refuses(identityRepairOut{Parents: []identityParent{}, DropSupersedes: []string{}, Summary: "the record cannot be read"},
				"the amend record's checksum could not be read (exit 1: sha256sum: amend-design-1.md: Permission denied); the record could not be verified unchanged, so this hand-back is not taken: return your identity edits in the result again once the record can be read",
				wf.ExampleComputedOf(filed, beadFiling{RecordSum: "abc"}), wf.ExampleObserved(recordSum, shell.Result{Exit: 1, Stderr: "sha256sum: amend-design-1.md: Permission denied\n"})))
	identityRepair.ThenTo(filed, "identities repaired: file the beads again")
	wf.MaxVisits(wf.Const(1), identityRepair.To(filed, "identity repair already ran: file with the unresolvable identities dropped"))
	wf.Measure(identityRepair, "1 - beadsFiledRedo: the edge into the repair raises the counter, and BeadsFiled then drops what it cannot resolve instead of returning a hold")
	toRepair := filed.To(identityRepair, "unresolvable amendment tracker identity: the designer repairs the record once").With(identityRedo.Inc())
	droppedNote := func(p beadFiling, c wf.Ctx) []wf.Effect {
		if len(p.Dropped) == 0 {
			return nil
		}
		return []wf.Effect{gateLedgerEffect(cycleGate.at(c), "BeadsFiled", fmt.Sprint(c.Count(cycleGate.Entries)+1), gateGap,
			gateSpentOut{Cause: "the amendment named tracker identities no step could resolve: " + strings.Join(p.Dropped, "; ")}), cycleGate.Entries.Inc()}
	}
	droppedDeclared := []wf.Effect{gateLedgerDeclared(cycleGate, "BeadsFiled", gateGap), cycleGate.Entries.Inc()}
	filed.Retry(wf.Attempts(2, filedGiveUp).
		OnClass(wf.Blocked, filed.To(trackerRepairRouted[BeadsFiledTrackerRefused, BeadsFiledTrackerRepair, BeadsFiledTrackerSpent](d, "{epic}", filed, delta, cycleGate), TrackerRefusedLabel)))
	noWork := filed.To(delta, "no work items")
	conflictNoWork := filed.To(applied, "conflict verified: no work items to file")
	conflictFiling := filed.To(wire, "conflict work filed").OptionalRoutedBy("BeadsWire checks that filing succeeded").With(filingApplied.Inc())
	fileScopeReq := func(c wf.Ctx, plan BeadPlan) ScopeGradeInput {
		request := amendFilingRequest(scopeRequest(c), wf.InputOf[RedesignInput](c), wf.ComputedOf(c, frozen), wf.OutputOf(c, started),
			wf.ComputedOf(c, committed), effectivePlan(c, plan))
		request.Returned = fileCorrection(c).Return
		return request
	}
	fileScope := wf.NewSub[AmendScopeFiling](d, scopeGradeGate(scopeEnabled), func(c wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: fileScopeReq(c, wf.ComputedOf(c, filed).Plan)}
	})
	fileScopeStop := fileScope.To(unfiled, "changed amendment work failed scope grading").Ends(wf.Stalled, endsStalled).With(scopeHeld.Inc())
	// An approved redirect narrows the plan before anything is filed; the
	// corrected plan is regraded (spw-km11). A partition that cannot be
	// applied is returned to the grader once with the reason and the item
	// IDs it may name; past that the run proceeds with the candidate as it
	// stands and records the grader's asks as open: scope grading ends a run
	// only when nothing is in scope (sw-cl86, sw-lwhe).
	fileRedirect = wf.NewCompute[AmendScopeFileRedirect](d, func(c wf.Ctx) (amendFileCorrection, error) {
		prior := fileCorrection(c)
		request, receipt := fileScopeReq(c, wf.ComputedOf(c, filed).Plan), wf.ChildResult(c, fileScope).Receipt
		if !scopeGateMatches(request, receipt) {
			return prior, errors.New("amendment filing changed after its scope redirect")
		}
		next, err := correctAmendFiling(prior, request, receipt)
		if err == nil {
			next.ReturnOf = prior.ReturnOf
			return next, nil
		}
		out := prior
		out.Unapplied, out.Why = receipt.CandidateID, err.Error()
		if prior.ReturnOf == "" {
			out.Return = &ScopeGradeReturn{Reason: truncateRunes(err.Error(), scopeGradeTextBytes), Items: amendGradedItems(request)}
			out.ReturnOf = receipt.CandidateID
		}
		return out, nil
	})
	// An inconsistency of the run's own records is no scope verdict: the
	// cycle ends as an ordinary unfiled one (sw-cl86).
	fileRedirectStop := fileRedirect.To(unfiled, "amendment filing redirect could not be checked").Ends(wf.Stalled, endsStalled)
	fileRedirectApplied := fileRedirect.To(filed, "apply the approved filing narrowing and regrade")
	fileRedirectOpen := fileRedirect.To(filed, "filing partition still unusable after its return: proceed with the candidate, the grader's asks recorded open")
	// The grader is a child workflow, not an agent of this one, so the
	// return is an edge: the regrade's packet carries the reason and the item
	// IDs (ScopeGradeInput.Returned), and ReturnOf bounds it to once.
	fileRedirectBack := fileRedirect.To(fileScope, "the filing partition could not be applied: regrade with the reason")
	fileRedirect.Route(func(o amendFileCorrection, c wf.Ctx) wf.Edge[AmendScopeFileRedirect] {
		switch {
		case o.Unapplied == "":
			return fileRedirectApplied
		case o.ReturnOf == o.Unapplied:
			return fileRedirectBack
		}
		receipt := wf.ChildResult(c, fileScope).Receipt
		record := scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: receipt.CandidateID, Head: receipt.Head, Checkpoint: receipt.Checkpoint,
			Route: "proceed", Open: scopeGradeBudgetOpen(receipt.Partition, "the partition could not be applied after its return ("+o.Why+")")},
			Reason: scopeGradeUnappliedReason}
		raw, _ := json.Marshal(record)
		return fileRedirectOpen.With(coverageFileEffect(wf.KeyOf("scope-grade-unapplied", receipt.CandidateID),
			inRecords("scope-grade/"+receipt.CandidateID+".unapplied.json"), string(raw)))
	}, fileRedirectApplied, fileRedirectBack, fileRedirectOpen.With(coverageFileEffect(wf.KeyOf("scope-grade-unapplied", "{scopeCandidate}"),
		inRecords("scope-grade/{scopeCandidate}.unapplied.json"), "")))
	fileRedirect.Retry(wf.Attempts(1, fileRedirectStop).OnClass(wf.Unavailable, fileRedirectStop).OnClass(wf.Blocked, fileRedirectStop))
	wf.MaxVisits(wf.Const(scopeGradeRedirectCap), fileRedirectStop)
	// fileScopeAccepted: the current filing's grade lets it be filed. A
	// proceed does, and so does a redirect whose partition could not be
	// applied after its return (sw-lwhe).
	fileScopeAccepted := func(c wf.Ctx, request ScopeGradeInput, receipt ScopeGradeReceipt) bool {
		if !scopeGateMatches(request, receipt) {
			return false
		}
		return receipt.Route == "proceed" || receipt.Route == "redirect" && fileCorrection(c).Unapplied == receipt.CandidateID
	}
	fileScope.Exits(wf.OnExit[ScopeGradeProceed](fileScope.To(filed, "changed work approved: recheck current filing")),
		wf.OnExit[ScopeGradeRedirect](fileScope.To(fileRedirect, "scope narrowed the amendment filing")), wf.OnExit[ScopeGradeStop](fileScopeStop))
	fileScope.Retry(wf.Attempts(1, fileScopeStop).OnClass(wf.Unavailable, fileScopeStop).OnClass(wf.Blocked, fileScopeStop))
	wf.MaxVisits(wf.Const(2+scopeGradeRedirectCap), fileScopeStop)
	fileScopeChanged := filed.To(fileScope, "grade changed amendment work before filing")
	conflictIssue := issue
	conflictIssue.Labels = []string{"{amendBeadLabel}"}
	fileEffects := func(p beadFiling, c wf.Ctx) []wf.Effect {
		in := wf.InputOf[RedesignInput](c)
		lbl := wf.ComputedOf(c, items).BeadLabel
		cycleKey := amendEffectIdentity(in)
		effs := []wf.Effect{bd.UpdateStatus(wf.KeyOf("redesign", in.EpicID, string(in.Loop), cycleKey, "reopen"), in.EpicID, bd.Open)}
		for _, r := range p.Revisions {
			effs = append(effs, amendWireNoteEffect(wf.KeyOf("redesign", in.EpicID, string(in.Loop), cycleKey, "revise", r.ID, scopeGradeDigest([]byte(r.Note))[:16]), r.ID, r.Note))
		}
		// Adopt existing cycle-label/title records only under the selected parent.
		// New keys include root and parent so equal titles in other trees cannot
		// satisfy the adapter replay check.
		for _, it := range p.Plan.Items {
			parent := workParent(it, in)
			if slices.ContainsFunc(p.Existing, func(b bd.Issue) bool { return b.ID != "" && b.Title == it.Title && b.Parent == parent }) {
				continue
			}
			effs = append(effs, bd.Create(wf.KeyOf("bd", lbl, in.EpicID, parent, it.Title), bd.Issue{Title: it.Title, Description: it.Description,
				Labels: []string{lbl}, Parent: parent, NoInheritLabels: true, RootLabel: "sp:" + in.EpicID}))
		}
		return effs
	}
	fileApply := wf.NewCompute[AmendScopeFileApply](d, func(c wf.Ctx) (beadFiling, error) {
		if _, err := checkScopePublication(c); err != nil {
			return beadFiling{}, err
		}
		out := wf.ComputedOf(c, filed)
		request := fileScopeReq(c, out.Plan)
		out.Plan = effectivePlan(c, out.Plan)
		if scopeEnabled && !sameAmendPlan(out.Plan, wf.ComputedOf(c, frozen).Plan) {
			approval := wf.ChildResult(c, fileScope)
			if !fileScopeAccepted(c, request, approval.Receipt) {
				return beadFiling{}, errors.New("amendment filing changed after scope grading")
			}
			if err := checkScopeGateRelease(c, request, approval, amendAccepted, amendCurrent); err != nil {
				return beadFiling{}, err
			}
		}
		existing, err := wf.Observed(c, bd.ListByLabel("{amendBeadLabel}"))
		if err != nil {
			return beadFiling{}, err
		}
		if err := checkFrozenAmendTasks(out.Plan, existing, wf.InputOf[RedesignInput](c), false, amendRevisedIDs(out.Revisions)); err != nil {
			return beadFiling{}, err
		}
		out.Existing = existing
		return out, nil
	}).Observes(publicationRead, bd.ListByLabel("{amendBeadLabel}"))
	if scopeEnabled {
		fileApply.Observes(amendAccepted, amendCurrent)
	}
	fileApplyStop := fileApply.To(unfiled, "amendment filing was quarantined before tracker writes").Ends(wf.Stalled, endsStalled)
	fileApply.Retry(wf.Attempts(1, fileApplyStop).OnClass(wf.Unavailable, fileApplyStop).OnClass(wf.Blocked, fileApplyStop))
	fileApproved := fileApply.To(wire, "file approved amendment work").With(filingApplied.Inc())
	fileApply.Route(func(p beadFiling, c wf.Ctx) wf.Edge[AmendScopeFileApply] {
		return fileApproved.With(append(fileEffects(p, c), droppedNote(p, c)...)...)
	}, fileApproved.With(bd.UpdateStatus(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "reopen"), "{epic}", bd.Open), amendWireNoteEffect(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "revise", "{work.id}", "{note.digest}"), "{work.id}", "{note}"),
		bd.Create(wf.KeyOf("bd", label, "{epic}", "{work.parent}", "{work.title}"), issue)))
	fileScopeApproved := filed.To(fileApply, "verify exact amendment before filing work")
	filed.Route(func(p beadFiling, c wf.Ctx) wf.Edge[BeadsFiled] {
		if p.Hold != "" {
			if wf.InputOf[RedesignInput](c).Conflict != nil {
				return filedGiveUp
			}
			return toRepair
		}
		in := wf.InputOf[RedesignInput](c)
		if scopeEnabled && !sameAmendPlan(effectivePlan(c, p.Plan), wf.ComputedOf(c, frozen).Plan) {
			if !fileScopeAccepted(c, fileScopeReq(c, p.Plan), wf.ChildResult(c, fileScope).Receipt) {
				return fileScopeChanged
			}
		}
		if len(p.Plan.Items) == 0 {
			if in.Conflict != nil {
				return conflictNoWork
			}
			return noWork.With(droppedNote(p, c)...)
		}
		if scopeEnabled {
			return fileScopeApproved
		}
		effs := fileEffects(p, c)
		if in.Conflict != nil {
			return conflictFiling.With(effs...)
		}
		return wireBase.With(append(effs, droppedNote(p, c)...)...)
	}, toWire, noWork, toHold, toRepair, fileScopeChanged, fileScopeApproved, toWire.With(droppedDeclared...), noWork.With(droppedDeclared...), conflictNoWork,
		conflictFiling.With(bd.UpdateStatus(wf.KeyOf("redesign", "{epic}", "{loop}", "{amendEffectPart}", "reopen"), "{epic}", bd.Open), amendWireNoteEffect(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "revise", "{work.id}", "{note.digest}"), "{work.id}", "{note}"),
			bd.Create(wf.KeyOf("bd", "{amendBeadLabel}", "{epic}", "{work.parent}", "{work.title}"), conflictIssue)))

	// beads-wire
	wire.Observes(bd.ListByLabel("{amendBeadLabel}"), bd.ListByLabel("sp:{epic}"), wireTree)
	wireGiveUp := wire.To(unfiled, "bead wiring exhausted after the specs commit: stop, record stays specs-committed")
	wire.Retry(wf.Attempts(2, wireGiveUp).
		OnClass(wf.Blocked, wire.To(trackerRepairRouted[BeadsWireTrackerRefused, BeadsWireTrackerRepair, BeadsWireTrackerSpent](d, "{epic}", wire, wiredChk, cycleGate), TrackerRefusedLabel)))
	roastBase := wire.To(wiredChk, "beads blocked on the items they consume")
	confirmConflictWiring := wf.NewCompute[AmendConflictWired](d, func(c wf.Ctx) (bool, error) {
		if wf.EdgeOutcome(c).Failed() {
			return false, nil
		}
		tree, err := readGateTree(c, wireTree)
		if err != nil {
			return false, err
		}
		if findings := graphGate(tree); len(findings) != 0 {
			return false, errors.New(gateRefusalText(gateLinesOf(findings)))
		}
		return true, nil
	}).Observes(wireTree)
	wf.RouteValue(confirmConflictWiring, wf.NewEnum(d, "conflict-work-wired", true, false),
		wf.On(true, confirmConflictWiring.To(applied, GraphGateSoundLabel)),
		wf.On(false, confirmConflictWiring.To(unfiled, "verified conflict work wiring failed").Ends(wf.Stalled, endsStalled)))
	confirmConflictWiring.Retry(wf.Attempts(1, confirmConflictWiring.To(unfiled, "verified conflict work failed the graph gate")).
		OnClass(wf.Unavailable, confirmConflictWiring.To(unfiled, "verified conflict work graph unavailable")))
	conflictWired := wire.To(confirmConflictWiring, "conflict work wired").OptionalRoutedBy("AmendConflictWired checks the write and graph")
	var wireRedirect *wf.Compute[AmendScopeWireRedirect, amendWireCorrection]
	wireCorrection := func(c wf.Ctx) amendWireCorrection { return wf.ComputedOf(c, wireRedirect) }
	wireScopeReq := func(c wf.Ctx, w beadWiring) ScopeGradeInput {
		in := wf.InputOf[RedesignInput](c)
		return frozenAmendWiringRequest(scopeRequest(c), in, wf.ComputedOf(c, frozen), wf.ComputedOf(c, committed), w, wireCorrection(c))
	}
	wireScope := wf.NewSub[AmendScopeWiring](d, scopeGradeGate(scopeEnabled), func(c wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: wireScopeReq(c, wf.ComputedOf(c, wire))}
	})
	// An approved redirect narrows the filed work in place: the partition is
	// folded into the wiring correction and the corrected wiring is regraded.
	// Only a stop route, or a partition that cannot be applied, stops (sw-9mpv).
	wireRedirect = wf.NewCompute[AmendScopeWireRedirect](d, func(c wf.Ctx) (amendWireCorrection, error) {
		request, receipt := wireScopeReq(c, wf.ComputedOf(c, wire)), wf.ChildResult(c, wireScope).Receipt
		if !scopeGateMatches(request, receipt) {
			return wireCorrection(c), errors.New("amendment wiring changed after its scope redirect")
		}
		return correctAmendWiring(wireCorrection(c), request, receipt)
	}).Observes(bd.ListByLabel("{amendBeadLabel}"), bd.ListByLabel("sp:{epic}"), wireTree)
	wireScopeStop := wireScope.To(unfiled, "amendment wiring failed scope grading").Ends(wf.Stalled, endsStalled).With(scopeHeld.Inc())
	wireRedirectStop := wireRedirect.To(unfiled, "amendment wiring redirect could not be applied").Ends(wf.Stalled, endsStalled).With(scopeHeld.Inc())
	wireRedirect.Then(wireRedirect.To(wire, "apply the approved wiring narrowing and regrade"))
	wireRedirect.Retry(wf.Attempts(1, wireRedirectStop).OnClass(wf.Unavailable, wireRedirectStop).OnClass(wf.Blocked, wireRedirectStop))
	wf.MaxVisits(wf.Const(scopeGradeRedirectCap), wireRedirectStop)
	wireScope.Exits(wf.OnExit[ScopeGradeProceed](wireScope.To(wire, "wiring approved: recheck endpoints")),
		wf.OnExit[ScopeGradeRedirect](wireScope.To(wireRedirect, "scope narrowed the amendment wiring")), wf.OnExit[ScopeGradeStop](wireScopeStop))
	wireScope.Retry(wf.Attempts(1, wireScopeStop).OnClass(wf.Unavailable, wireScopeStop).OnClass(wf.Blocked, wireScopeStop))
	wf.MaxVisits(wf.Const(2+scopeGradeRedirectCap), wireScopeStop)
	wireScopeChanged := wire.To(wireScope, "grade resolved amendment graph endpoints before writing")
	wireEffects := func(w beadWiring, c wf.Ctx) []wf.Effect {
		in := wf.InputOf[RedesignInput](c)
		cycleKey := amendEffectIdentity(in)
		var effs []wf.Effect
		correction := wireCorrection(c)
		if !correction.empty() {
			notes := amendWireNarrowings(wireScopeReq(c, w), correction)
			for _, id := range sortedKeys(notes) {
				for _, note := range notes[id] {
					effs = append(effs, amendWireNoteEffect(wf.KeyOf("redesign", in.EpicID, string(in.Loop), cycleKey, "narrow", id,
						scopeGradeDigest([]byte(note))[:16]), id, note))
				}
			}
			w = withoutDeferredWiring(w, correction)
		}
		for _, d := range w.Deps {
			effs = append(effs, bd.DepAdd(wf.KeyOf("redesign", in.EpicID, string(in.Loop), cycleKey, "dep", d.WorkID, d.BlockerID),
				d.WorkID, d.BlockerID, "blocked-by "+d.BlockerID+": consumes "+d.Blocker))
		}
		// A stale edge is retired only after its dependent's own supersede
		// applied, and before its blocker's (wiringOrder): a refused
		// supersede leaves every edge after it in place.
		for _, s := range wiringOrder(w) {
			if u := s.unblock; u != nil {
				effs = append(effs, unblockEffect(wf.KeyOf("redesign", in.EpicID, string(in.Loop), cycleKey, "unblock", u.WorkID, u.BlockerID), u.WorkID, u.BlockerID))
				continue
			}
			r := s.supersede
			effs = append(effs, bd.Supersede(wf.KeyOf("redesign", in.EpicID, string(in.Loop), cycleKey, "supersede", r.Old, r.Replacement), r.Old, r.Replacement))
		}
		for _, f := range w.Facts {
			effs = append(effs, factsEffect(wf.KeyOf("redesign", in.EpicID, string(in.Loop), cycleKey, "facts", f.ID), f))
		}
		return effs
	}
	wireApply := wf.NewCompute[AmendScopeWireApply](d, func(c wf.Ctx) (beadWiring, error) {
		if _, err := checkScopePublication(c); err != nil {
			return beadWiring{}, err
		}
		w, err := computeAmendWiring(c)
		if err != nil {
			return beadWiring{}, err
		}
		approval := wf.ChildResult(c, wireScope)
		request := wireScopeReq(c, w)
		receipt := approval.Receipt
		if receipt.Route != "proceed" || !scopeGateMatches(request, receipt) {
			return beadWiring{}, errors.New("amendment graph endpoints changed after scope grading")
		}
		if scopeEnabled {
			if err := checkScopeGateRelease(c, request, approval, amendAccepted, amendCurrent); err != nil {
				return beadWiring{}, err
			}
		}
		return w, nil
	}).Observes(publicationRead, bd.ListByLabel("{amendBeadLabel}"), bd.ListByLabel("sp:{epic}"), wireTree)
	if scopeEnabled {
		wireApply.Observes(amendAccepted, amendCurrent)
	}
	wireApplyStop := wireApply.To(unfiled, "amendment wiring was quarantined before tracker writes").Ends(wf.Stalled, endsStalled)
	wireApply.Retry(wf.Attempts(1, wireApplyStop).OnClass(wf.Unavailable, wireApplyStop).OnClass(wf.Blocked, wireApplyStop))
	wireApproved := wireApply.To(wiredChk, "write approved amendment wiring")
	conflictWireApproved := wireApply.To(confirmConflictWiring, "write approved conflict amendment wiring")
	declaredWire := bd.DepAdd(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "dep", "{work.id}", "{blocker.id}"),
		"{work.id}", "{blocker.id}", "blocked-by {blocker.id}: consumes {blocker.title}")
	declaredNote := amendWireNoteEffect(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "narrow", "{work.id}", "{note.digest}"), "{work.id}", "{note}")
	wireApply.Route(func(w beadWiring, c wf.Ctx) wf.Edge[AmendScopeWireApply] {
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			return conflictWireApproved.With(wireEffects(w, c)...)
		}
		return wireApproved.With(wireEffects(w, c)...)
	}, wireApproved.With(declaredWire, declaredNote), conflictWireApproved.With(declaredWire, declaredNote))
	wireScopeApproved := wire.To(wireApply, "verify exact amendment before writing accepted edges")
	wire.Route(func(w beadWiring, c wf.Ctx) wf.Edge[BeadsWire] {
		in := wf.InputOf[RedesignInput](c)
		if scopeEnabled && len(w.Deps)+len(w.Supersedes)+len(w.Unblock)+len(w.Facts) > 0 {
			approval := wf.ChildResult(c, wireScope)
			request := wireScopeReq(c, w)
			receipt := approval.Receipt
			if receipt.Route != "proceed" || !scopeGateMatches(request, receipt) {
				return wireScopeChanged
			}
			return wireScopeApproved
		}
		effs := wireEffects(w, c)
		if in.Conflict != nil {
			return conflictWired.With(effs...)
		}
		return roastBase.With(effs...)
	}, wireScopeChanged, wireScopeApproved, conflictWired.With(bd.DepAdd(wf.KeyOf("redesign", "{epic}", "{loop}", "{amendEffectPart}", "dep", "{work.id}", "{blocker.id}"),
		"{work.id}", "{blocker.id}", "blocked-by {blocker.id}: consumes {blocker.title}")), roastBase.With(bd.DepAdd(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "dep", "{work.id}", "{blocker.id}"),
		"{work.id}", "{blocker.id}", "blocked-by {blocker.id}: consumes {blocker.title}"),
		bd.Supersede(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "supersede", "{old.id}", "{replacement.id}"), "{old.id}", "{replacement.id}"),
		unblockEffect(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "unblock", "{work.id}", "{old.id}"), "{work.id}", "{old.id}"),
		factsEffect(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "facts", "{work.id}"), beadFacts{ID: "{work.id}"})))

	cycleDiffRead := shell.Observe(shell.Run("bash", "-c", amendCycleDiffScript, "amend-cycle-diff",
		"{amendCycleBase}", "{amendTip}", amendSpecPathspec).In("{integrationWorktree}"))
	verificationItems := wf.NewCompute[AmendVerificationItems](d, func(c wf.Ctx) (amendVerificationPlan, error) {
		change := wf.ComputedOf(c, delta)
		if scope := wf.InputOf[RedesignInput](c).Conflict; scope != nil {
			// The durable ID and the sole commit bind this receipt to the
			// frozen decision and exact base-to-head patch, without a ledger row.
			key := FixVerificationKey{ID: scope.ID, ClaimSeq: 1, AttemptSeq: 1, Tip: change.Head}
			decision, _ := json.Marshal(scope)
			sections, _ := json.Marshal(change.Sections)
			claim := "The amended design follows the accepted reading. A named direct check or worked case establishes " +
				"that both guarantees hold under supportedCondition. The amended spec separately states exceptionalLimitation " +
				"for the exceptional trigger in condition." +
				"\nDecision: " + string(decision) + "\nChanged sections: " + string(sections)
			if change.Prior.Path != "" {
				claim += "\nPrior design regression evidence: " + change.Prior.Path
			} else {
				claim += "\n" + change.Gap
			}
			input := FixVerificationInput{CycleBase: change.Base, CycleTip: change.Head, CycleDiff: change.Diff,
				Items: []FixVerificationItem{{FixVerificationKey: key, Site: "requirement-conflict", Cycle: scope.ID,
					Base: change.Base, Changes: change.Diff, Claim: claim}}}
			return amendVerificationPlan{Input: input}, nil
		}
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return amendVerificationPlan{}, err
		}
		claimed := amendFixOut(c).Claimed
		site := amendSite(c)
		var input FixVerificationInput
		for _, f := range wf.ComputedOf(c, rb) {
			if !slices.Contains(claimed, f.ID) || !slices.Contains(change.Landed, f.ID) {
				continue
			}
			withPin, key, bound := l.BindFixVerification(f.ID, change.Head)
			if !bound {
				continue
			}
			l = withPin
			e, _ := l.Entry(f.ID)
			input.Items = append(input.Items, FixVerificationItem{FixVerificationKey: key,
				Site: site, Cycle: site, Base: change.Base, Changes: change.Diff,
				Claim: e.Anchor + "\n" + e.Text})
		}
		if len(input.Items) > 0 {
			cumulative, err := wf.Observed(c, cycleDiffRead)
			if err != nil {
				return amendVerificationPlan{}, err
			}
			if cumulative.Exit != 0 {
				return amendVerificationPlan{}, fmt.Errorf("amend cycle diff exited %d: %s", cumulative.Exit, strings.TrimSpace(cumulative.Stderr))
			}
			input.CycleBase, input.CycleTip, input.CycleDiff = change.CycleBase, change.Head, cumulative.Stdout
		}
		return amendVerificationPlan{Input: input, Ledger: l}, nil
	}).Observes(ledgerRead, cycleDiffRead)
	verify := wf.NewSub[AmendVerifyFixes](d, FixVerification(), func(c wf.Ctx) FixVerificationInput {
		return wf.ComputedOf(c, verificationItems).Input
	})
	verificationSettled := wf.NewCompute[AmendVerificationSettled](d, func(c wf.Ctx) (Ledger, error) {
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			return Ledger{}, nil
		}
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return Ledger{}, err
		}
		receipts := wf.ChildResult(c, verify).Receipts
		if len(receipts) == 0 {
			for _, item := range wf.ComputedOf(c, verificationItems).Input.Items {
				receipts = append(receipts, FixVerificationReceipt{FixVerificationKey: item.FixVerificationKey,
					Disposition: FixUnverified, Evidence: "Focused verification could not be dispatched."})
			}
		}
		return l.RecordFixVerification(receipts), nil
	}).Observes(ledgerRead)
	verifyBase := verificationItems.To(verify, "landed amend fixes: focused verification")
	verifyWrite := func(l Ledger) wf.Edge[AmendVerificationItems] {
		return verifyBase.With(amendVerifications.Inc(),
			ledgerWriteEffect(wf.KeyWith("ledger", "amend-verification-binds", wf.Template("amend-{loop}-{cycle}")), l))
	}
	noLandedFixes := verificationItems.To(exit.Check, "no landed amend fixes: settle the batch")
	verifyConflict := verifyBase.With(amendVerifications.Inc())
	verificationItems.Route(func(p amendVerificationPlan, c wf.Ctx) wf.Edge[AmendVerificationItems] {
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			return verifyConflict
		}
		if len(p.Input.Items) == 0 {
			return noLandedFixes
		}
		return verifyWrite(p.Ledger)
	}, noLandedFixes, verifyWrite(NewLedger()), verifyConflict)
	verificationItems.Retry(wf.Attempts(1, verificationItems.To(unfiled, "verification inputs could not be recorded")).
		OnClass(wf.Unavailable, verificationItems.To(unfiled, "verification inputs unavailable")).
		OnClass(wf.Blocked, verificationItems.To(unfiled, "verification pins not written: stop forward")))
	verify.Exits(
		wf.OnExit[FixesReviewed](verify.To(verificationSettled, "reviewed: record focused receipts")),
		wf.OnExit[FixesUnverified](verify.To(verificationSettled, "unverified: record focused receipts")))
	verify.Retry(wf.Attempts(1, verify.To(verificationSettled, "verification dispatch failed")).
		OnClass(wf.Blocked, verify.To(verificationSettled, "verification dispatch blocked")).
		OnClass(wf.Unavailable, verify.To(verificationSettled, "verification dispatch unavailable")))
	verificationBase := verificationSettled.To(exit.Check, "focused receipts recorded: settle the batch")
	verificationWrite := func(l Ledger) wf.Edge[AmendVerificationSettled] {
		return verificationBase.With(ledgerWriteEffect(wf.KeyWith("ledger", "amend-verification-receipts", wf.Template("amend-{loop}-{cycle}")), l))
	}
	conflictSettled = wf.NewCompute[AmendConflictSettled](d, func(c wf.Ctx) (conflictVerificationMark, error) {
		change := wf.ComputedOf(c, delta)
		scope := wf.InputOf[RedesignInput](c).Conflict
		out := conflictVerificationMark{Scope: scope, Base: change.Base, Head: change.Head, DiffSHA256: amendCoverageDigest(change.Diff)}
		request := wf.ComputedOf(c, verificationItems).Input
		proof := wf.ChildResult(c, verify)
		if err := checkFixVerification(proof, request); err != nil || len(proof.Receipts) != 1 {
			out.Gap = "No receipt matched the frozen conflict amendment."
			return out, nil
		}
		receipt := proof.Receipts[0]
		out.Receipt = &receipt
		if receipt.Disposition != FixVerified {
			out.Gap = receipt.Evidence
			return out, nil
		}
		if !namedConflictEvidence(receipt.Evidence, *scope) {
			out.Gap = "The receipt needs both canonical outcomes from a named check under the selected supported condition and the separately pinned exceptional limitation."
			return out, nil
		}
		head, err := wf.Observed(c, amendHead)
		if err != nil || head != change.Head {
			out.Gap = "The verified spec head is no longer confirmed as the integration head."
		}
		return out, nil
	}).Observes(amendHead)
	settleConflict := verificationSettled.To(conflictSettled, "check the conflict receipt")
	verificationSettled.Route(func(l Ledger, c wf.Ctx) wf.Edge[AmendVerificationSettled] {
		if wf.InputOf[RedesignInput](c).Conflict != nil {
			return settleConflict
		}
		return verificationWrite(l)
	}, verificationWrite(NewLedger()), settleConflict)
	fileVerifiedConflict := conflictSettled.To(filed, "the conflict amendment is verified: file and wire its work")
	unresolvedConflict := conflictSettled.To(unfiled, "no positive receipt for the committed conflict amendment").Ends(wf.Stalled, endsStalled)
	recordConflict := func(e wf.Edge[AmendConflictSettled], out conflictVerificationMark) wf.Edge[AmendConflictSettled] {
		raw, _ := json.Marshal(out)
		return e.With(conflictRecord("verification", string(raw)))
	}
	conflictSettled.Route(func(out conflictVerificationMark, _ wf.Ctx) wf.Edge[AmendConflictSettled] {
		if !out.verified() {
			return recordConflict(unresolvedConflict, out)
		}
		return recordConflict(fileVerifiedConflict, out)
	}, recordConflict(fileVerifiedConflict, conflictVerificationMark{}), recordConflict(unresolvedConflict, conflictVerificationMark{}))
	wf.MaxVisits(wf.Const(1), conflictSettled.To(unfiled, "the conflict verification slot already settled").Ends(wf.Stalled, endsCap))
	receiptBlocked := conflictSettled.To(unfiled, "conflict verification record could not be written")
	conflictSettled.Retry(wf.Attempts(1, unresolvedConflict).
		OnClass(wf.Blocked, receiptBlocked).
		OnClass(wf.Unavailable, conflictSettled.To(unfiled, "conflict verification evidence unavailable")))
	verificationSettled.Retry(wf.Attempts(1, verificationSettled.To(unfiled, "focused receipts could not be recorded")).
		OnClass(wf.Unavailable, verificationSettled.To(unfiled, "focused receipts unavailable")).
		OnClass(wf.Blocked, verificationSettled.To(unfiled, "focused receipts not written: stop forward")))

	// The first committed delta spends the scoped roast slot. A committed
	// route-back can only spend the separate focused verification slot.
	delta.Observes(diffRead, ledgerRead, designReportsRead)
	delta.Retry(wf.Attempts(1, delta.To(unfiled, "AmendDelta failed x1")).
		OnClass(wf.Unavailable, delta.To(unfiled, "spec diff, ledger or report listing unavailable: stop forward")))
	noChange := delta.To(exit.Check, "no-op amend: no roast, the ledger exit")
	toRoast := delta.To(roast, "delta computed: the amend roast").With(amendRoasts.Inc())
	toVerify := delta.To(verificationItems, "delta computed: verify the frozen amendment batch")
	conflictNoChange := delta.To(unfiled, "the conflict amends no spec section").Ends(wf.Stalled, endsStalled)
	delta.Route(func(o amendDeltaOut, c wf.Ctx) wf.Edge[AmendDelta] {
		switch {
		case wf.InputOf[RedesignInput](c).Conflict != nil:
			if o.NoChange || c.Count(amendVerifications) != 0 {
				return conflictNoChange
			}
			return toVerify
		case o.NoChange:
			return noChange
		case c.Count(routeBacks) > 0 && c.Count(amendVerifications) == 0:
			return toVerify
		case c.Count(routeBacks) == 0 && c.Count(amendRoasts) == 0:
			return toRoast
		default:
			return noChange
		}
	}, noChange, toRoast, toVerify, conflictNoChange)

	// The amend roast's verdicts all go through the site-2 exit (spec I3: not
	// converged no longer means applied); its onward route is applied.
	roast.Exits(
		wf.OnExit[RoastConverged](roast.To(settled, "converged: record the report")),
		wf.OnExit[RoastNotConverged](roast.To(settled, "not converged: record the report")),
		wf.OnExit[RoastCapped](roast.To(settled, "design cap spent: record the report")),
		wf.OnExit[RoastDegraded](roast.To(settled, "degraded: record any report")),
	)
	settledAnswers := wf.NewEnum(d, "amend-roast-settled-hold-answer", amendSettledRetry, amendSettledStop)
	settledHold := wf.NewGate[AmendRoastSettledHold, amendSettledHoldAnswer](d, "The design report listing failed with no recorded amend roast round to fall back on, so the next amend roast's round and prior cannot be told. Read the AmendRoastSettled journal reason, make the run's records directory listable, then retry; stop ends the cycle unfiled. Only a person may answer.", settledAnswers, wf.Reserved)
	settledHold.Answers(wf.On(amendSettledRetry, settledHold.To(settled, "listing repaired: settle the amend roast again")),
		wf.On(amendSettledStop, settledHold.To(unfiled, "person stopped after an unreadable report listing").Ends(wf.Stalled, endsHuman)))
	toExit := settled.To(exit.Check, "the ledger exit")
	toSettledHold := settled.To(settledHold, "report listing failed with no trustworthy mark: hold for a person").Unreachable(legacyHoldReason)
	settled.Route(func(m amendRoastMark, _ wf.Ctx) wf.Edge[AmendRoastSettled] {
		if m.Hold != "" {
			return toSettledHold
		}
		return toExit
	}, toExit, toSettledHold)
	// A listing that fails with no mark to fall back on is an environment
	// fault: the cycle stops forward, as on any unreadable record.
	settled.Retry(wf.Attempts(1, settled.To(unfiled, "design report listing failed with no recorded amend roast round: make the run's records directory listable, then resume").Ends(wf.Stalled, endsEnvironment)).
		OnClass(wf.Unavailable, settled.To(unfiled, "design report listing unavailable: make the run's records directory listable, then resume").Ends(wf.Stalled, endsEnvironment)))
	return wf.Typed[RedesignInput, RedesignResult](d)
}

// The amend cycle works on one enumerated spec set: the root spec plus every
// nested spec in the run dir ({slug}--<name>-design.md). amendSpecGlob is its
// only definition; SPEC_PATHS, amend-check --specs, the specs commit and the
// restore all derive from it.
const (
	amendSpecGlob      = "*-design.md" // relative to SpecDirPath
	amendSpecPathspec  = SpecDirPath + "/" + amendSpecGlob
	amendSpecCommitKey = "redesign/{loop}/{cycle}/specs/{lastGood}"
	// The amend record is JSON (sw-xjwn): amend-check and amend-file-beads
	// read its fields, nothing splits a line.
	amendScopedPath = "{amendRecordStem}.json"
	// The open set is absent for the initial ordinary code-loop attempt.
	amendScopedOpenPath = "{amendRecordStem}-open.tsv"
	// The latest amend-check truncates the rejects file before writing its lines.
	amendScopedRejectsPath = "{amendRecordStem}-rejects.txt"
)

func amendEffectIdentity(in RedesignInput) string {
	if in.Conflict != nil {
		return in.Conflict.ID
	}
	return fmt.Sprint(in.Cycle)
}

// amendCheckSpecsScript runs amend-check over the spec set. $1 amend-check,
// $2 the spec glob, $3 the root spec, $4 the rejects file, $5 the amend record,
// then amend-check's other flags. Validate a private copy and return the
// exact requirements rows on success so publication cannot see later edits.
// No braces: the engine reads {name} in an argv element as a placeholder.
const amendCheckSpecsScript = `check=$1; pat=$2; root=$3; rej=$4; amend=$5; shift 5
: > "$rej"
[ -f "$root" ] || { echo "amend specs: root spec not found: $root" >&2; exit 2; }
checked=$(mktemp) || exit 2
trap 'rm -f "$checked"' EXIT
cat -- "$amend" > "$checked" || exit 2
shopt -s nullglob
set -- --amend "$checked" "$@" --specs "$root"
for s in $pat; do [ "$s" = "$root" ] || set -- "$@" "$s"; done
out=$(bash "$check" "$@"); rc=$?
printf '%s\n' "$out"
printf '%s\n' "$out" | grep '^reject:' > "$rej"
if [ "$rc" = 0 ]; then
  # The record's requirements, as JSON (sw-xjwn): the coverage proposal.
  rows=$(jq -c '.requirements // []' "$checked") || exit 2
  printf 'validated-amend:\n%s\n' "$rows"
fi
exit $rc`

// amendCheckOverSpecs is AmendCheck run through amendCheckSpecsScript: same
// exit contract, --specs supplied by the script from amendSpecGlob.
var amendCheckOverSpecs = func() Script[AmendExit] {
	s := AmendCheck
	s.Argv = []string{"bash", "-c", amendCheckSpecsScript, "amend-check-specs",
		AmendCheck.Argv[1], amendSpecPathspec, SpecPath, inRecords(amendScopedRejectsPath)}
	return s
}()

// restoreSpecs puts the spec set back to HEAD: tracked specs are checked out,
// untracked ones the amend created are removed. A clean set is a no-op, so
// re-running after a crash is safe; attempt tells the edges apart.
func restoreSpecs(attempt string) wf.ExternalEffect {
	return restoreAmendSpecs(wf.KeyOf("redesign", "{loop}", "{cycle}", "restore", attempt))
}

func restoreConflictSpecs(attempt string) wf.ExternalEffect {
	return restoreAmendSpecs(wf.KeyWith("redesign-conflict", wf.Template("{epic}"), wf.Template("{amendConflictID}"), "restore", attempt))
}

func restoreAmendSpecs(key wf.Key) wf.ExternalEffect {
	return shell.Effect(key, shell.RunWith("bash", "-c", `git checkout -q HEAD -- ":(top,glob)$1" && git clean -fq -- ":(top,glob)$1"`, "restore-specs", wf.Template(amendSpecPathspec)).
		InTemplate(wf.Template("{integrationWorktree}")))
}

// beadDep is one blocked-by edge between filed beads, with their real ids.
type beadDep struct {
	Work      string `json:"work"`    // title
	Blocker   string `json:"blocker"` // title
	WorkID    string `json:"workId"`
	BlockerID string `json:"blockerId"`
}

func workParent(it WorkItem, in RedesignInput) string {
	if it.Parent != "" {
		return it.Parent
	}
	return in.EpicID
}

// filedWorkID resolves a cycle-labelled work item by title and parent.
func filedWorkID(beads []bd.Issue, title, parent string) (id string, ambiguous bool) {
	for _, b := range beads {
		if b.Title != title || b.Parent != parent || b.ID == "" {
			continue
		}
		if id != "" && id != b.ID {
			return "", true
		}
		id = b.ID
	}
	return id, false
}

func filedReplacementID(plan BeadPlan, beads []bd.Issue, title string, in RedesignInput) string {
	for _, it := range plan.Items {
		if it.Title == title {
			id, _ := filedWorkID(beads, title, workParent(it, in))
			return id
		}
	}
	return ""
}

// filedIDs rejects missing or ambiguous tracker identities before any wiring
// effect can run. A same-title bead under a different parent cannot substitute.
func filedIDs(plan BeadPlan, beads []bd.Issue, in RedesignInput) (map[string]string, error) {
	ids := map[string]string{}
	for _, it := range plan.Items {
		id, ambiguous := filedWorkID(beads, it.Title, workParent(it, in))
		if ambiguous || (id != "" && ids[it.Title] != "" && ids[it.Title] != id) {
			return nil, fmt.Errorf("ambiguous filed bead for %q", it.Title)
		}
		if id != "" {
			ids[it.Title] = id
		}
		if ids[it.Title] == "" {
			return nil, fmt.Errorf("redesign %s-%d: no bead filed for %q under %s", in.Loop, in.Cycle, it.Title, workParent(it, in))
		}
	}
	// Existing same-cycle work can be a prerequisite of an amendment item.
	for _, it := range plan.Items {
		for _, title := range it.BlockedBy {
			if ids[title] != "" {
				continue
			}
			for _, b := range beads {
				if b.Title == title && b.Parent == workParent(it, in) && b.ID != "" {
					if ids[title] != "" && ids[title] != b.ID {
						return nil, fmt.Errorf("ambiguous blocker %q", title)
					}
					ids[title] = b.ID
				}
			}
		}
	}
	return ids, nil
}

// wireDeps resolves work prerequisites against parent-qualified filed IDs.
func wireDeps(plan BeadPlan, beads []bd.Issue, in RedesignInput) ([]beadDep, error) {
	ids, err := filedIDs(plan, beads, in)
	if err != nil {
		return nil, err
	}
	var out []beadDep
	for _, it := range plan.Items {
		for _, blocker := range it.BlockedBy {
			wid, bid := ids[it.Title], ids[blocker]
			if wid == "" || bid == "" {
				return nil, fmt.Errorf("redesign %s-%d: no bead filed for %q or %q", in.Loop, in.Cycle, it.Title, blocker)
			}
			out = append(out, beadDep{Work: it.Title, Blocker: blocker, WorkID: wid, BlockerID: bid})
		}
	}
	return out, nil
}

// extensionDeps revalidates each BeadsFiled leaf extension against the wiring
// read, which may postdate the filing. An edge is written only to a leaf still
// inside the run tree: a leaf that left it gets no cross-tree dependency, and
// the drop is returned as a repair. The edge is only an ordering hint, so the
// filed work stands without it; the strict identity check (resolveBeadWiring)
// already covers the work's own parent. A work item adopted as the leaf
// itself gets no edge.
func extensionDeps(plan BeadPlan, beads, tree []bd.Issue, in RedesignInput) (deps []beadDep, drifted []string, err error) {
	if len(plan.Extends) == 0 {
		return nil, nil, nil
	}
	ids, err := filedIDs(plan, beads, in)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]bd.Issue{}
	for _, b := range tree {
		byID[b.ID] = b
	}
	for _, x := range plan.Extends {
		if in.Options.RequireObligation && !slices.ContainsFunc(plan.Items, func(item WorkItem) bool {
			return item.Title == x.Work && item.admitsDependency(x.Leaf)
		}) {
			continue
		}
		leaf, ok := byID[x.Leaf]
		if _, inTree := nearestEpic(byID, leaf.Parent, in.EpicID); !ok || !inTree {
			drifted = append(drifted, fmt.Sprintf("extension %s blocked by leaf %s left out: the leaf left %s after filing", ids[x.Work], x.Leaf, in.EpicID))
			continue
		}
		if ids[x.Work] == "" {
			continue
		}
		// A work item adopted as the leaf itself is a self-edge, which
		// acyclicDeps drops and completeWiring journals.
		deps = append(deps, beadDep{Work: x.Work, Blocker: x.LeafTitle, WorkID: ids[x.Work], BlockerID: x.Leaf})
	}
	return deps, drifted, nil
}

// nearestEpic is the nearest epic on id's parent chain, the root included.
// It answers only once the whole chain is proven to reach root: a labelled
// subepic moved out of the run, with its leaves, is still in the candidate
// list, so stopping at the first epic would accept a foreign one. False when
// the chain leaves the tree or cycles.
func nearestEpic(byID map[string]bd.Issue, id, root string) (string, bool) {
	seen := map[string]bool{}
	nearest := ""
	for id != root {
		b, ok := byID[id]
		if id == "" || seen[id] || !ok {
			return "", false
		}
		seen[id] = true
		if nearest == "" && b.Type == "epic" {
			nearest = id
		}
		id = b.Parent
	}
	if root == "" {
		return "", false
	}
	if nearest == "" {
		nearest = root
	}
	return nearest, true
}

// amendCoversDelimiter is amend-check's covers: delimiter (its work()
// function: match(rest, /[ \t]\|[ \t]*covers:/), last match wins). Keep the
// two identical: the hold retry's identity check reads coverage as
// amend-check does.
var amendCoversDelimiter = regexp.MustCompile(`[ \t]\|[ \t]*covers:`)

// amendCoversSplit splits a work: item line at its last covers: delimiter
// into the head before it and the literal key tail after it; with no
// delimiter the whole line is the head.
func amendCoversSplit(item string) (head, tail string) {
	m := amendCoversDelimiter.FindAllStringIndex(item, -1)
	if len(m) == 0 {
		return item, ""
	}
	last := m[len(m)-1]
	return item[:last[0]], "covers:" + item[last[1]:]
}

// identityOnlyEdit reports why a record retried from BeadsFiledHold changed
// more than identities, or "" when it did not: the same work items in order,
// equal but for the parent: field (the supersedes: lines may change freely).
func identityOnlyEdit(held, now BeadPlan) string {
	const why = "the retried amend record changed its work beyond parent: and supersedes: (amend-check does not run again); restore it and repair only identities"
	if len(held.Items) != len(now.Items) {
		return why
	}
	// A JSON record (sw-xjwn) carries each item's fields apart: the parent
	// may change, nothing else, and the typed work (ids, files, covers) not
	// at all. A plan held before has no work list and is read as it was.
	if len(held.Work) != 0 || len(now.Work) != 0 {
		hw, _ := json.Marshal(held.Work)
		nw, _ := json.Marshal(now.Work)
		if string(hw) != string(nw) {
			return why
		}
		for i := range held.Items {
			h, n := held.Items[i], now.Items[i]
			h.Parent, n.Parent = "", ""
			hb, _ := json.Marshal(h)
			nb, _ := json.Marshal(n)
			if string(hb) != string(nb) {
				return why
			}
		}
		return ""
	}
	// The coverage keys are what amend-check reads: everything after the last
	// covers: delimiter of the item line. That tail must stay literal; a
	// parent: field may change only in the head before it.
	strip := func(it WorkItem) string {
		head, tail := amendCoversSplit(it.Title + " | " + it.Description)
		var kept []string
		for _, f := range strings.Split(head, " | ") {
			if !strings.HasPrefix(strings.TrimSpace(f), "parent:") {
				kept = append(kept, f)
			}
		}
		it.Parent, it.Description = "", strings.Join(kept, " | ")+"\x00"+tail
		b, _ := json.Marshal(it)
		return string(b)
	}
	for i := range held.Items {
		if strip(held.Items[i]) != strip(now.Items[i]) {
			return why
		}
	}
	return ""
}

// repairAmendTrackerIdentities applies the graph-gate plan section E repairs
// to a parsed amendment before any tracker write:
//   - a work item whose parent is a leaf task in the run tree is filed under
//     that leaf's nearest epic ancestor. An obligation-enabled plan wires the
//     optional leaf dependency only with an attestation for that leaf's ID.
//     The promotion review's leaf verdict and size rows stay as they are.
//   - a supersedes mapping whose old id is a findings-ledger entry, not a bead,
//     supersedes nothing in the tracker and is dropped.
//
// Anything else (a parent or old id outside the tree) is left for
// validateAmendTrackerIdentities, the strict check of the repaired plan, whose
// refusal holds at BeadsFiledHold.
func repairAmendTrackerIdentities(plan BeadPlan, tree []bd.Issue, isFinding func(string) bool, in RedesignInput) (BeadPlan, []string) {
	byID := make(map[string]bd.Issue, len(tree))
	for _, b := range tree {
		if b.ID != "" {
			byID[b.ID] = b
		}
	}
	var repairs []string
	out := BeadPlan{Items: slices.Clone(plan.Items)}
	for i, it := range out.Items {
		parent := workParent(it, in)
		leaf, ok := byID[parent]
		if parent == in.EpicID || !ok || leaf.Type == "epic" {
			continue
		}
		epic, ok := nearestEpic(byID, leaf.Parent, in.EpicID)
		if !ok {
			continue // outside the tree: the strict check names it
		}
		out.Items[i].Parent = epic
		repairs = append(repairs, fmt.Sprintf("work %q: parent %s is a leaf; filed under %s", it.Title, parent, epic))
		if strings.HasPrefix(leaf.Title, "Integration sweep:") {
			continue // the sweep is blocked by every leaf; a reverse edge would cycle
		}
		if in.Options.RequireObligation && !it.admitsDependency(parent) {
			continue
		}
		out.Extends = append(out.Extends, beadExtension{Work: it.Title, Leaf: parent, LeafTitle: leaf.Title})
		repairs[len(repairs)-1] += " blocked by " + parent
	}
	for _, r := range plan.Supersedes {
		if _, inTree := byID[r.Old]; !inTree && r.Old != in.EpicID && isFinding(r.Old) {
			repairs = append(repairs, fmt.Sprintf("supersedes %s: a findings-ledger entry, not a bead; dropped", r.Old))
			continue
		}
		out.Supersedes = append(out.Supersedes, r)
	}
	return out, repairs
}

// dropUnresolvableIdentities makes a plan validateAmendTrackerIdentities
// still refuses fileable, after the designer's one repair of
// it: a work item whose parent is not an epic of the tree is filed under the
// root epic (the work is kept, only its place is given up), and a supersedes
// line whose old bead is outside the tree, already closed, or the epic's last
// open Integration sweep is dropped. It returns the plan and one note per
// change.
func dropUnresolvableIdentities(plan BeadPlan, tree, existing []bd.Issue, links map[string]string, in RedesignInput) (BeadPlan, []string) {
	byID := make(map[string]bd.Issue, len(tree))
	for _, b := range tree {
		if b.ID != "" {
			byID[b.ID] = b
		}
	}
	inTree := descendsFrom(tree, in.EpicID)
	var notes []string
	out := plan
	out.Items = slices.Clone(plan.Items)
	for i, it := range out.Items {
		if parent := workParent(it, in); !inTree(parent) || (parent != in.EpicID && byID[parent].Type != "epic") {
			out.Items[i].Parent = ""
			notes = append(notes, fmt.Sprintf("work %q: parent %s is not an epic in %s; filed under %s", it.Title, parent, in.EpicID, in.EpicID))
		}
	}
	sweeps := openSweeps(tree, in.EpicID)
	out.Supersedes = nil
	for _, r := range plan.Supersedes {
		// A fallback may have changed the parent of a linked replacement.
		replacement := filedReplacementID(out, existing, r.Replacement, in)
		own := replacement != "" && links[r.Old] == replacement
		switch {
		case r.Old == in.EpicID || !inTree(r.Old):
			notes = append(notes, fmt.Sprintf("supersedes %s: not a descendant of %s; line dropped", r.Old, in.EpicID))
		case !own && byID[r.Old].Status == bd.Closed:
			notes = append(notes, fmt.Sprintf("supersedes %s: already closed; line dropped", r.Old))
		default:
			out.Supersedes = append(out.Supersedes, r)
		}
	}
	superseded := func(id string) bool {
		return slices.ContainsFunc(out.Supersedes, func(r beadReplacement) bool { return r.Old == id })
	}
	if len(sweeps) > 0 && !slices.ContainsFunc(sweeps, func(id string) bool { return !superseded(id) }) {
		keep := sweeps[0]
		out.Supersedes = slices.DeleteFunc(out.Supersedes, func(r beadReplacement) bool { return r.Old == keep })
		notes = append(notes, fmt.Sprintf("supersedes %s: the epic's last open Integration sweep; line dropped", keep))
	}
	return out, notes
}

// The all-status root-label list is only a candidate set: a copied label does
// not establish ownership. Follow actual parent relationships back to the root.
// Closed (including superseded) descendants remain members during replay.
func validateAmendTrackerIdentities(plan BeadPlan, tree []bd.Issue, in RedesignInput) error {
	byID := make(map[string]bd.Issue, len(tree))
	for _, b := range tree {
		if b.ID != "" {
			byID[b.ID] = b
		}
	}
	inTree := descendsFrom(tree, in.EpicID)
	for _, it := range plan.Items {
		parent := workParent(it, in)
		if !inTree(parent) || (parent != in.EpicID && byID[parent].Type != "epic") {
			return fmt.Errorf("amendment parent %q is not an epic in %s", parent, in.EpicID)
		}
	}
	for _, r := range plan.Supersedes {
		if r.Old == in.EpicID || !inTree(r.Old) {
			return fmt.Errorf("superseded issue %q is not a descendant of %s", r.Old, in.EpicID)
		}
	}
	// The epic keeps an open Integration sweep: it consumes every leaf, and
	// an amend cycle never files a new one.
	if open := openSweeps(tree, in.EpicID); len(open) > 0 && !slices.ContainsFunc(open, func(id string) bool {
		return !slices.ContainsFunc(plan.Supersedes, func(r beadReplacement) bool { return r.Old == id })
	}) {
		return fmt.Errorf("the amendment leaves %s with no open Integration sweep (supersedes %s): remove the supersedes line for at least one in-epic sweep; keep leaf replacement work separate", in.EpicID, strings.Join(open, ", "))
	}
	return nil
}

func validateConflictWork(plan BeadPlan) error {
	if len(plan.Supersedes) != 0 {
		return errors.New("a conflict amendment cannot supersede an existing task")
	}
	for _, item := range plan.Items {
		if !item.Obligation.complete() {
			return fmt.Errorf("conflict work %q needs an obligation", item.Title)
		}
		for _, blocker := range item.BlockedBy {
			if !item.admitsDependency(blocker) {
				return fmt.Errorf("conflict work %q needs an obligation for prerequisite %q", item.Title, blocker)
			}
		}
	}
	return nil
}

func resolveBeadWiring(plan BeadPlan, beads, tree []bd.Issue, in RedesignInput) (beadWiring, error) {
	if err := validateAmendTrackerIdentities(plan, tree, in); err != nil {
		return beadWiring{}, err
	}
	deps, err := wireDeps(plan, beads, in)
	if err != nil {
		return beadWiring{}, err
	}
	ids, err := filedIDs(plan, beads, in)
	if err != nil {
		return beadWiring{}, err
	}
	out := beadWiring{Deps: deps}
	for _, it := range plan.Items {
		if len(it.Owns)+len(it.Consumes)+len(it.Replaces) > 0 || it.Size != nil || it.SeamClass != "" {
			out.Facts = append(out.Facts, beadFacts{ID: ids[it.Title], Owns: it.Owns, Consumes: it.Consumes, Replaces: it.Replaces, Size: it.Size, SeamClass: it.SeamClass})
		}
	}
	if in.Loop != LoopDesign && in.Conflict == nil {
		return out, nil
	}
	for _, r := range plan.Supersedes {
		replacement := ids[r.Replacement]
		if r.Old == "" || replacement == "" || r.Old == replacement {
			return beadWiring{}, fmt.Errorf("unresolved or invalid supersedes mapping %q -> %q", r.Old, r.Replacement)
		}
		out.Supersedes = append(out.Supersedes, beadReplacement{Old: r.Old, Replacement: replacement})
	}
	open := openSweeps(tree, in.EpicID)
	if err := twoOpenSweeps(open, in.EpicID); err != nil {
		return beadWiring{}, err
	}
	if len(open) == 1 {
		sweep := open[0]
		for _, it := range plan.Items {
			if sweep == ids[it.Title] {
				return beadWiring{}, errors.New("amendment work item is the Integration sweep")
			}
			out.Deps = append(out.Deps, beadDep{Work: "Integration sweep", Blocker: "all leaves (integration sweep)", WorkID: sweep, BlockerID: ids[it.Title]})
		}
	}
	return out, nil
}

// AmendRoastSettled is the state after every amend roast exit: it records the
// last report an amend roast of this cycle emitted (amendRoastMark).
type AmendRoastSettled struct{}

// AmendRoastSettledHold is the Reserved hold for a failed report listing
// when no trustworthy mark exists: a person makes the listing work and
// retries, or stops.
type AmendRoastSettledHold struct{}

type amendSettledHoldAnswer string

const (
	amendSettledRetry amendSettledHoldAnswer = "retry"
	amendSettledStop  amendSettledHoldAnswer = "stop"
)

// amendRoastMark is the last emitted amend roast report and its round.
// Known is set once AmendRoastSettled recorded a mark in this cycle (empty
// or not); Hold is why the settle holds.
type amendRoastMark struct {
	Report wf.Ref[RoastReport] `json:"report"`
	Round  int                 `json:"round"`
	Known  bool                `json:"known,omitempty"`
	Hold   string              `json:"hold,omitempty"`
	Batch  []RoundFinding      `json:"batch,omitempty"`
}

// amendRoastRoundPath is the round in a design roast record path:
// {slug}-roast-design-{round}.md or its -findings.json.
var amendRoastRoundPath = regexp.MustCompile(`-roast-design-([1-9][0-9]*)(\.md|-findings\.json)$`)

// designReportsScript prints, for each file in the records directory $1
// named $2-roast-design-*.md ($2 the slug), what follows that exact prefix,
// one per line; nothing when there are none. A missing or unlistable records
// directory exits 1: a failed scan is not an empty one.
const designReportsScript = `d=$1 p=$2-roast-design-
[ -d "$d" ] && [ -r "$d" ] && [ -x "$d" ] || { echo "design-reports: the records directory is missing or unlistable" >&2; exit 1; }
cd -- "$d" || exit 1
for f in "$p"*.md; do [ -f "$f" ] && printf '%s\n' "${f#"$p"}"; done
exit 0`

// designReportSuffix is a listed remainder that is exactly a report: a
// canonical positive round and .md. Another slug sharing the prefix, a
// leading zero and every other per-round record fail it, so a reconstructed
// {slug}-roast-design-<N>.md always names the observed file.
var designReportSuffix = regexp.MustCompile(`^[1-9][0-9]*\.md$`)

// designReportRounds is the rounds with a report in designReportsScript's
// listing.
func designReportRounds(listing string) map[int]bool {
	out := map[int]bool{}
	for _, line := range strings.Split(listing, "\n") {
		if designReportSuffix.MatchString(line) {
			n, _ := strconv.Atoi(strings.TrimSuffix(line, ".md"))
			out[n] = true
		}
	}
	return out
}

// amendRoastSettledMark is the mark after an amend roast settled, from that
// roast's own result and the reports that exist: its findings ref is bound to
// the round's declared path on every exit, so it names the round N even when
// the roast degraded. With a report, the mark is that report at N. Without
// one, it is the highest-numbered design report that exists below N, or none:
// a definition that numbered rounds by route-backs may have left gaps, so the
// prior cannot be inferred from N alone. False when the result names no round.
func amendRoastSettledMark(r RoastResult, existing func() (map[int]bool, error)) (amendRoastMark, bool, error) {
	round := 0
	for _, p := range []string{r.Report.Path, r.Findings.Path} {
		if m := amendRoastRoundPath.FindStringSubmatch(p); m != nil {
			round, _ = strconv.Atoi(m[1])
			break
		}
	}
	switch {
	case round < 1:
		return amendRoastMark{}, false, nil
	case r.Report.Path != "":
		return amendRoastMark{Report: r.Report, Round: round}, true, nil
	}
	have, err := existing()
	if err != nil {
		return amendRoastMark{}, false, err
	}
	for k := round - 1; k >= 1; k-- {
		if have[k] {
			return amendRoastMark{Report: designRoastReportRef(k), Round: k}, true, nil
		}
	}
	return amendRoastMark{}, true, nil
}

// designRoastReportRef is the run's design roast report of round.
func designRoastReportRef(round int) wf.Ref[RoastReport] {
	return wf.Ref[RoastReport]{Path: inRecords(strings.ReplaceAll(strings.ReplaceAll(RoastReportPath, "{mode}", string(ModeDesign)), "{round}", strconv.Itoa(round)))}
}

// staleBlockers is the blocked-by edges onto a bead this wiring supersedes
// whose dependent is replaced by the same bead, in the tree or by this
// wiring: the dependent already points at the replacement as its own
// successor, so the fact the supersede wants (the dependent waits on the
// replacement, not on the closed bead) holds once the old edge is gone. Left
// in place, bd refuses the move ("dependency ... already exists with type
// supersedes", eval run r2-sol) and the wiring fails. The edge is retired
// only once that dependent is confirmed superseded (wiringOrder,
// unblockScript): until then it is the dependent's real ordering.
func staleBlockers(t gateTree, sup []beadReplacement) []beadDep {
	replacedBy := map[string]string{}
	for _, b := range t.Beads {
		// Only a bead that is closed now: a superseded bead someone
		// reopened is open work again and keeps its ordering.
		if b.SupersededBy != "" && !b.open() {
			replacedBy[b.ID] = b.SupersededBy
		}
	}
	for _, r := range sup {
		replacedBy[r.Old] = r.Replacement
	}
	var out []beadDep
	for _, r := range sup {
		for _, b := range t.Beads {
			if b.ID != r.Replacement && replacedBy[b.ID] == r.Replacement && slices.Contains(b.Blocks, r.Old) {
				out = append(out, beadDep{Work: b.Title, Blocker: "superseded " + r.Old, WorkID: b.ID, BlockerID: r.Old})
			}
		}
	}
	return out
}

// wiringStep is one write of a wiring's supersede phase.
type wiringStep struct {
	supersede *beadReplacement
	unblock   *beadDep
}

// wiringOrder orders a wiring's supersedes and the stale edges it retires. A
// planned supersede is not an applied one: until the dependent of a stale
// edge is itself superseded it is open work that still waits on its blocker,
// and Code dispatches straight from bd ready. So each supersede is issued
// after the supersedes of the beads that wait on its old bead, and a stale
// edge after its dependent's supersede and before its blocker's. An effect
// that fails stops the edge, so a refused supersede leaves every later edge
// in place, and unblockScript checks the dependent again at the write.
func wiringOrder(w beadWiring) []wiringStep {
	pending := map[string]bool{}
	for _, r := range w.Supersedes {
		pending[r.Old] = true
	}
	var out []wiringStep
	left := slices.Clone(w.Supersedes)
	for len(left) > 0 {
		progressed := false
		for i := 0; i < len(left); i++ {
			r := left[i]
			// r.Old waits for the supersede of every stale dependent of it
			// that this wiring supersedes too.
			if slices.ContainsFunc(w.Unblock, func(u beadDep) bool { return u.BlockerID == r.Old && u.WorkID != r.Old && pending[u.WorkID] }) {
				continue
			}
			for j := range w.Unblock {
				if w.Unblock[j].BlockerID == r.Old {
					out = append(out, wiringStep{unblock: &w.Unblock[j]})
				}
			}
			out = append(out, wiringStep{supersede: &left[i]})
			delete(pending, r.Old)
			left = slices.Delete(slices.Clone(left), i, i+1)
			progressed = true
			break
		}
		if !progressed {
			// Stale edges in a ring (the tracker allows no blocking cycle,
			// so this is not expected): supersede the rest as planned and
			// retire nothing among them.
			for i := range left {
				out = append(out, wiringStep{supersede: &left[i]})
			}
			break
		}
	}
	return out
}

// unblockScript removes the blocks edge $1 -> $2, and only once $1 is
// confirmed out of the work: its current status is closed. A supersedes link
// is history, not status: bd reopen keeps it, and a reopened bead is open
// work again. While $1 is open the edge is its real ordering and stays. It
// does nothing when the edge is already gone, so a replay is safe.
const unblockScript = `set -euo pipefail
row=$(bd show "$1" --json | jq -c 'if type == "array" then .[0] else . end')
printf '%s' "$row" | jq -e --arg b "$2" 'any(.dependencies[]?; .id == $b and .dependency_type == "blocks")' >/dev/null || exit 0
printf '%s' "$row" | jq -e '.status == "closed"' >/dev/null || { printf 'kept %s -> %s: %s is still open work\n' "$1" "$2" "$1"; exit 0; }
bd dep remove "$1" "$2"`

// unblockEffect drops a stale blocked-by edge (staleBlockers).
func unblockEffect(key wf.Key, dependent, blocker string) wf.Effect {
	return shell.Effect(key, shell.Run("bash", "-c", unblockScript, "unblock", dependent, blocker).InTemplate(wf.Template("{workdir}")))
}

// completeWiring adds, over the gate's tree read, the repoints of each
// superseded bead's open dependents and then the leaf-extension edges that
// close no cycle with the tree and every edge proposed before them.
func completeWiring(gt gateTree, w beadWiring, ext []beadDep) beadWiring {
	w.Unblock = staleBlockers(gt, w.Supersedes)
	w.Deps = append(w.Deps, repointDependents(gt, w.Supersedes, w.Deps)...)
	w.Facts = inheritFacts(gt, w.Supersedes, w.Facts)
	kept, dropped := acyclicDeps(gt, w.Deps, ext)
	w.Deps = append(w.Deps, kept...)
	for _, d := range dropped {
		why := "it would close a cycle"
		if d.WorkID == d.BlockerID {
			why = "the work was adopted as the leaf itself"
		}
		w.Repairs = append(w.Repairs, fmt.Sprintf("extension %s blocked by leaf %s left out: %s", d.WorkID, d.BlockerID, why))
	}
	return w
}

// repoRelativePath resolves template and returns it relative to the
// workspace, the form Git names the path in.
func repoRelativePath(c wf.Ctx, template string) (string, error) {
	root, err := wf.ResolvePath(c, wf.PathTemplate("{workspace}"))
	if err != nil {
		return "", err
	}
	path, err := wf.ResolvePath(c, wf.PathTemplate(template))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}
