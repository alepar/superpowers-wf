package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Marker types of the states ledgerExit declares. Each definition holds at most
// one ledger exit, so the names are fixed.
type (
	LedgerCheck     struct{}
	FindingDecision struct{}
	LedgerKeep      struct{}
	// LedgerSpentKeep keeps, parks and files only the findings whose loop
	// spent its depth schedule; anything else still undecided goes on to
	// FindingDecision (fix-loop-depth §5).
	LedgerSpentKeep struct{}
	LedgerDecide    struct{}
	// The graph gate states every way out passes (graphgate_wire.go).
	LedgerFixerGated    struct{}
	LedgerOnwardGated   struct{}
	LedgerDecisionGated struct{}
)

// FindingDecision answers (spec I4).
type findingAnswer string

const (
	findingKeepAndFile findingAnswer = "keep-and-file"
	findingDecide      findingAnswer = "decide"
)

// The records files of an exit visit.
const (
	FindingDecisionPath  = "finding-decision.json" // the entries that need a decision, presented by the gate
	FindingDecisionsPath = "finding-decisions.txt" // the human's per-entry lines (answer decide)
	LedgerWorkItemsPath  = "ledger-work-items.md"  // the route-back items, bound into the fixer's input
)

// LedgerLanding reports whether an entry's change landed (spec I2 condition
// 1), given the epic's beads and HEAD; see defaultLanding.
type LedgerLanding func(c wf.Ctx, e LedgerEntry, beads []bd.Issue, head string) (bead, fixSHA string, ok bool)

// LedgerExitInputs is what a site passes to ledgerExit (spec I3).
// ledgerDecisionRounds is how many times FindingDecision is asked at one exit
// before the entries still undecided are kept and filed.
const ledgerDecisionRounds = 3

type LedgerExitInputs struct {
	RequireObligation func(wf.Ctx) bool
	Owner             Owner
	// Site is the site key the attempts are tagged with ("design",
	// "amend-<cycle>", "code-roast", "final-review", "finish").
	Site func(c wf.Ctx) string
	// Budget is the site's existing budget; 0 is escalate-only (Finish).
	Budget func(c wf.Ctx) int
	// Fixer is the site's fixer, handed the work items at LedgerWorkItemsPath;
	// nil for escalate-only.
	Fixer wf.State
	// FixerVisits is the ceiling Budget enforces on route-backs, declared so
	// the engine holds it too (converge A3): the fixer gate is entered at most
	// that many times per instance, and an arrival over it goes onward. Nil
	// declares none.
	FixerVisits *wf.Budget
	// Onward is where an empty work set goes; Restart is the stop every read or
	// write failure goes to.
	Onward, Restart wf.State
	// EpicBeads lists the epic's beads (their `entry: <id>` lines); Head reads
	// HEAD of the worktree the site's work lands in.
	EpicBeads wf.Observation[[]bd.Issue]
	Head      wf.Observation[string]
	// Epic is the epic id the keep-and-file beads are filed under.
	Epic func(c wf.Ctx) string
	// Autonomous is the run-options predicate under which the delegation policy
	// answers FindingDecision keep-and-file; Parked reads the same option at run
	// time, so a policy-kept escalation stays in Needs your decision.
	Autonomous wf.Pred
	Parked     func(c wf.Ctx) bool
	// Landed overrides defaultLanding (site 2's changed-set rule).
	Landed LedgerLanding
	// Spent reports that the site's fix loop has run its depth schedule out,
	// and the round it ended on: the owner's open entries are then escalated
	// with SpentCause and kept Parked with their beads filed (LedgerKeep),
	// never offered to FindingDecision. Nil is never spent.
	Spent func(c wf.Ctx) (round int, spent bool)
	// Progress is the code progress ledger: its task-state records are the
	// evidence that an entry's fix ran (Limit). Nil: the site makes no
	// limitations.
	Progress *progressReads
	// Grace names, when the loop is parked (Spent), the open entries that
	// get one more route-back instead of being parked. Eligibility rides the
	// check's output (Grace) through a preliminary decision; the grant is
	// recorded in the ledger (WithGrace) only by the route-back that takes it,
	// as its last effect, after the kept beads are filed and the work items
	// written. Grace reads that record, so it is granted once per run chain.
	// Nil: none.
	Grace func(c wf.Ctx, l Ledger) []string
	// FixBatch selects the caller's single frozen batch. A closed batch
	// settles and hands back instead of reopening ordinary work or grace.
	FixBatch func(c wf.Ctx, l Ledger) *ledgerFixBatch
	// DisputeReview is the autonomous code-roast adjudicator. TryDispute
	// protects its one extra fix pass with the caller's re-entry checks.
	DisputeReview wf.State
	TryDispute    func(wf.Ctx) bool
}

type ledgerFixBatch struct {
	IDs    []string
	Verify []string
	Closed bool
	Grace  bool
}

// LedgerExitStates are the handles ledgerExit returns. The caller routes into
// Check and adds Policy to its definition's AutonomyPolicy.
type LedgerExitStates struct {
	Check    *wf.Compute[LedgerCheck, ledgerCheckOut]
	Decision *wf.Gate[FindingDecision, findingAnswer]
	Policy   wf.PolicyRule
}

type ledgerRoute string

const (
	ledgerRouteDecide   ledgerRoute = "decide"
	ledgerRouteFix      ledgerRoute = "fix"
	ledgerRouteOnward   ledgerRoute = "onward"
	ledgerRouteDisputes ledgerRoute = "disputes"
	// ledgerRouteKeep keeps and files, parked, a decide set that is all
	// schedule-spent escalations: no gate, in any mode.
	ledgerRouteKeep ledgerRoute = "keep"
)

// ledgerCheckOut is one exit visit: the ledger to write (claims settled, the
// budget applied, the route-back attempts recorded), the route and the ids.
type ledgerCheckOut struct {
	Route     ledgerRoute `json:"route"`
	Site      string      `json:"site"`
	Decide    []string    `json:"decide"`
	RouteBack []string    `json:"routeBack"`
	Ledger    Ledger      `json:"ledger"`
	// Grace is a parked loop's one extra route-back (LedgerExitInputs.Grace).
	Grace        bool     `json:"grace,omitempty"`
	Disputes     []string `json:"disputes,omitempty"`
	DisputeFix   bool     `json:"disputeFix,omitempty"`
	DisputeRound int      `json:"disputeRound,omitempty"`
}

// ledgerDecidedOut is a decision's ledger and the kept entries that need a
// keep-and-file bead.
//
// A decision routes on itself, never back to LedgerCheck: the check's
// route-back items (still open) go to the fixer with their attempts, else
// onward; under decide, entries still undecided are asked again. So the exit
// adds no cycle through LedgerCheck (the engine's depth walk is exponential
// on cycles).
type ledgerDecidedOut struct {
	Ledger Ledger        `json:"ledger"`
	File   []LedgerEntry `json:"file"`
	// Reconcile are kept entries whose ledger-kept bead was adopted, not
	// filed: each is sized by id when it has no size.
	Reconcile []keptReconcile `json:"reconcile,omitempty"`
	Route     ledgerRoute     `json:"route"`
	Site      string          `json:"site"`
	RouteBack []string        `json:"routeBack,omitempty"`
	Decide    []string        `json:"decide,omitempty"`
	// Limit are the open fix beads of entries kept as documented limitations
	// (vision's readiness ruling): closed as limitations, never left parked.
	Limit []limitClose `json:"limit,omitempty"`
}

// limitClose is one fix bead a limitation closes, with the limitation's
// reason.
type limitClose struct {
	Bead   string `json:"bead"`
	Reason string `json:"reason"`
}

var reEntryLine = regexp.MustCompile(`(?m)^entry: ([0-9a-f]{12})(?: seq: ([0-9]+))?[ \t]*$`)

// entryLine is the description line a bead filed for a ledger entry carried
// before the record (spData.Entry): the entry id and the Seq of the ledger
// event (an attempt or a kept decision) it was filed under. Only tests and
// the read-only fallback (reEntryLine) use it now.
func entryLine(id string, seq int) string { return fmt.Sprintf("entry: %s seq: %d", id, seq) }

// unlandedBead is true for a fix bead Code closed unlanded (its record's
// notLanded, or the "not landed:" line of a bead filed before the record):
// closed with no merge, it never settles its entry. An unreadable record
// counts as unlanded: such a bead is never taken as a landed fix.
func unlandedBead(b bd.Issue) bool {
	d, err := beadData(b)
	return err != nil || d.NotLanded != ""
}

// notLanded is the latest not-landed cause of an entry's fix beads: the bead
// Code closed unlanded and its blocker's cause.
type notLanded struct{ Bead, Cause string }

// notLandedCauses maps each entry to the not-landed cause of its latest fix
// bead (by the Seq its record names) that has one.
func notLandedCauses(beads []bd.Issue) map[string]notLanded {
	out := map[string]notLanded{}
	for id, bs := range entryBeads(beads) {
		best := -1
		for _, b := range bs {
			d, err := beadData(b.Issue)
			if err == nil && d.NotLanded != "" && b.Seq > best {
				best, out[id] = b.Seq, notLanded{Bead: b.ID, Cause: d.NotLanded}
			}
		}
	}
	return out
}

// entryBead is one epic bead filed for an entry, with the Seq its line names
// (0 when the line names none).
type entryBead struct {
	bd.Issue
	Seq int
}

// entryBeads maps each entry id to the epic beads filed for it (their
// record's entry, or the entry lines of a bead filed before the record), in
// listing order. A bead whose record does not decode is filed for no entry:
// it never settles one.
func entryBeads(beads []bd.Issue) map[string][]entryBead {
	out := map[string][]entryBead{}
	for _, b := range beads {
		es, _ := beadEntries(b)
		for _, e := range es {
			out[e.Ref] = append(out[e.Ref], entryBead{b, e.Seq})
		}
	}
	return out
}

// attemptedFixBeads are e's fix beads: fix-code beads of the epic filed under
// one of e's fix attempts, at any time. Unlike qualifies (which proves a fix
// landed), a later confirmation does not cut an attempt off, and a kept event
// is never an attempt. A bead of another epic, or a kept bead, is never one,
// whatever entry line it carries.
func attemptedFixBeads(e LedgerEntry, beads []bd.Issue, epic string) []bd.Issue {
	var out []bd.Issue
	judgment, _ := upheldDispute(e)
	for _, b := range entryBeads(beads)[e.Ref()] {
		if b.Parent != epic || !strings.HasPrefix(b.Title, "fix-code-") || b.Seq <= judgment.Seq {
			continue
		}
		if slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventAttempt && ev.Seq == b.Seq }) {
			out = append(out, b.Issue)
		}
	}
	return out
}

// lastAttemptSeq is the Seq of the entry's latest attempt at the site.
func lastAttemptSeq(e LedgerEntry, site string) int {
	for i := len(e.History) - 1; i >= 0; i-- {
		if ev := e.History[i]; ev.Event == EventAttempt && ev.Site == site {
			return ev.Seq
		}
	}
	return 0
}

// qualifies is true when the bead was filed under an attempt or kept event of
// the entry after its latest confirmation: a bead of an earlier run, or one
// filed before the finding was confirmed again, never settles it.
//
// A design entry handed off as code work is filed by the design fixer, whose
// bead line names no Seq: that bead qualifies when it is the one the hand-off
// recorded (Bead) and the hand-off came after the latest confirmation.
func qualifies(e LedgerEntry, b entryBead) bool {
	last := 0
	for _, ev := range e.History {
		if confirmation(ev.Event) {
			last = ev.Seq
		}
	}
	if b.Seq == 0 {
		for _, ev := range e.History {
			if ev.Event == EventHandedOff && ev.Seq > last && b.ID == e.Bead {
				return true
			}
		}
		return false
	}
	if b.Seq <= last {
		return false
	}
	for _, ev := range e.History {
		if ev.Seq == b.Seq && (ev.Event == EventAttempt || ev.Event == EventKept) {
			return true
		}
	}
	return false
}

// adoptedBead is the bead an entry records before settlement: its newest open
// qualifying bead.
func adoptedBead(e LedgerEntry, bs []entryBead) (entryBead, bool) {
	for i := len(bs) - 1; i >= 0; i-- {
		if bs[i].Status != bd.Closed && qualifies(e, bs[i]) {
			return bs[i], true
		}
	}
	return entryBead{}, false
}

// defaultLanding is the I2 condition 1 of sites 1 and 3 to 5. A design entry
// has landed once claimed (site 1: a full-spec design roast round follows every
// claim, so condition 2 is the check), with FixSHA HEAD. A code entry has
// landed when a qualifying bead (filed under one of its attempt or kept events
// after its latest confirmation) is closed, with Bead that bead and FixSHA the
// integration tip. The engine's bd.Issue carries no close reason (bd list
// --json has close_reason; the adapter drops it), so a qualifying bead closed
// outside a merge counts as landed too, and I3's "closed without a merge gets
// a new bead" cannot be told apart from a merge. Condition 2 (a later judging
// round that did not confirm it again) is then the only guard. Tracked as an
// engine follow-up.
func defaultLanding(_ wf.Ctx, e LedgerEntry, beads []bd.Issue, head string) (string, string, bool) {
	if e.Owner == OwnerDesign {
		return e.Bead, head, true
	}
	bs := entryBeads(beads)[e.Ref()]
	for i := len(bs) - 1; i >= 0; i-- {
		if bs[i].Status == bd.Closed && !unlandedBead(bs[i].Issue) && qualifies(e, bs[i]) {
			return bs[i].ID, head, true
		}
	}
	return "", "", false
}

// codeLanding is the code exits' Landed: a code entry lands by the same
// evidence the loop settles it by mid-loop (latestFixLanded, the progress
// ledger's merge records); an unreadable progress ledger lands nothing. A
// design entry keeps the design rule (defaultLanding). The code loop's exit,
// supercode's final-review exit and the finish's escalate-only exit all
// settle code entries through it, so no exit applies an entry by an older
// bead while its latest fix is open.
func codeLanding(progress progressReads) LedgerLanding {
	return func(c wf.Ctx, e LedgerEntry, beads []bd.Issue, head string) (string, string, bool) {
		if e.Owner == OwnerDesign {
			return defaultLanding(c, e, beads, head)
		}
		merged, err := mergedTasks(c, progress)
		if err != nil {
			return "", "", false
		}
		bead, ok := latestFixLanded(e, beads, merged)
		return bead, head, ok
	}
}

// settledCode is the ledger with its code entries whose fix landed settled, by
// the landing evidence codeFixSettlement holds the exit to: the entry's latest
// fix filed, and every bead of it closed and recorded merged (latestFixLanded).
// An older closed bead never settles an entry whose latest fix is open. The
// loop reads it where it decides on open entries mid-loop, ConvergedTest and
// the round's items: on the local fix path the exit runs only once the loop
// ends, so without it every final-review finding ever raised read as open,
// held the loop open and was filed again every round (r3-terra: f5ed59e86434
// attempted five times, applied only at the end). Nothing is written here: the
// exit's own settlement records it. A reverted landing does not reopen its
// finding, here as at the exit (head is only the fix's recorded sha; spw-w8y).
func settledCode(l Ledger, beads []bd.Issue, merged map[string]bool, head string) Ledger {
	return l.Settle(OwnerCode, func(e LedgerEntry) (string, string, bool) {
		bead, ok := latestFixLanded(e, beads, merged)
		return bead, head, ok
	})
}

// keptSeq is the Seq of the entry's latest kept event.
func keptSeq(e LedgerEntry) int {
	return lastKeptEvent(e).Seq
}

func lastKeptEvent(e LedgerEntry) LedgerEvent {
	var kept LedgerEvent
	for _, ev := range e.History {
		if ev.Event == EventKept {
			kept = ev
		}
	}
	return kept
}

// keptBeadTitle is the title of an entry's keep-and-file bead. It carries the
// kept event's Seq: bd.IssueKey dedupes by label and title, so a replay of one
// decision files once, and a later decision (after the first bead closed) files
// a new bead.
func keptBeadTitle(e LedgerEntry) string {
	return boundKeptTitle(fmt.Sprintf("ledger-kept: [k%d] %s [%s] %s", keptSeq(e), e.Ref(), e.Severity, e.Anchor))
}

// maxKeptTitle is bd's title limit, in bytes ("title must be 500 characters
// or less", counted in bytes).
const maxKeptTitle = 500

// boundKeptTitle is t when bd accepts it, else its first part and a hash of
// the whole, maxKeptTitle bytes in all: two long titles stay distinct. bd
// refuses a longer title, so no bead was ever filed under one, and bounding
// it changes no filed bead's identity.
func boundKeptTitle(t string) string {
	if len(t) <= maxKeptTitle {
		return t
	}
	sum := sha256.Sum256([]byte(t))
	suffix := " … sha256:" + hex.EncodeToString(sum[:6])
	cut := maxKeptTitle - len(suffix)
	for cut > 0 && !utf8.RuneStart(t[cut]) {
		cut--
	}
	return t[:cut] + suffix
}

// keptBeadEffect files a kept entry's bead under its latest kept event.
func keptBeadEffect(epic string, e LedgerEntry) wf.Effect {
	t := keptBeadTitle(e)
	raw, _ := json.Marshal(keptBeadSize(e))
	return keptCreate(bd.IssueKey("sp:"+epic, t), epic, t, strings.TrimSpace(e.Text), string(raw), e.Ref(), strconv.Itoa(keptSeq(e)))
}

// keptCreate files a kept entry's bead with its sp_size and its record (the
// ledger entry ref and the Seq of its kept event: spData kind kept) in one
// keyed step
// (Codex baseline 2026-11-17: kept beads filed without a size stopped design
// at ScopeAdmission). bd.Create cannot carry metadata and a create's result
// is not in bind scope, so a separate sizing step would race the create; this
// one is atomic. It keeps the bd adapter's identity: the same journal key,
// the same key label stamped on the bead, and a match on that label, the
// title and the parent, so a bead an earlier run filed is reconciled, never
// filed twice. The key label is derived inside the script from the key ID
// passed in argv: wf binds placeholders in argv as it binds them in the key,
// so the label is computed on the same bound text the adapter hashes.
//
// It stays a script, the one create path for kept beads (sw-xjwn slice 5b,
// vision's option a): bd.Create can now carry metadata, but not the brief
// gate an unsized bead is born blocked by, reconcile_kept or own_deps.
func keptCreate(key wf.Key, epic, title, desc, size, ref, seq string) wf.Effect {
	keyID := bd.Create(key, bd.Issue{Title: title}).KeyID()
	return shell.Effect(key, shell.Run("bash", "-c", keptCreateScript, "ledger-kept", keyID, title, epic, ref, seq).WithStdin(keptStdin(size, desc)).InTemplate(wf.Template("{workdir}")))
}

// keptStdin is what keptCreateScript reads on stdin: the size object, compact
// JSON on one line, then the description verbatim. Both are unbounded (the
// size lists every path the entry names), so neither goes in argv, where one
// argument is capped at 128 KiB; bd reads each from a file.
func keptStdin(size, desc string) string { return size + "\n" + desc }

// keptKeyLabel is the key label the bd adapter stamps on a bead it creates
// under keyID (bd keyLabel): "key:" and the key ID as one sink.Label (which
// percent-encodes %, a comma, a double quote, CR, LF and a space at either
// end), a sha256 form past 200 bytes. keyLabelSH computes the same in shell;
// tests hold the two equal. The adapter refuses a key ID holding a NUL, so
// no bead carries one; its sha256 form here matches none.
func keptKeyLabel(keyID string) string {
	l, err := sink.NewLabel("key:" + keyID)
	if err != nil || len(l.String()) > 200 {
		sum := sha256.Sum256([]byte(keyID))
		return "key:sha256-" + hex.EncodeToString(sum[:])
	}
	return l.String()
}

// keptLegacyKeyLabel is the key label the bd adapter stamped under keyID
// before sink.Label, which encoded only a comma, a double quote, CR and LF,
// and false where it is not consulted. That mirrors the engine's bd Check
// (legacyKeyLookup): it is the current label, bd trimmed its trailing
// whitespace into another key's stamp, it holds a sequence the old escaper
// wrote (two old keys share it), or it is another key's current label. A
// bead carrying it in any of those cases may be another key's; not looking
// costs at most a duplicate bead for a key filed before the change.
// legacykeylabel (keyLabelSH) computes the same in shell.
func keptLegacyKeyLabel(keyID string) (string, bool) {
	l := "key:" + legacyKeyEscaper.Replace(keyID)
	if len(l) > 200 || l == keptKeyLabel(keyID) || strings.TrimRightFunc(l, unicode.IsSpace) != l {
		return "", false // a long one was hashed, as the current label is
	}
	for _, seq := range []string{"%2C", "%22", "%0D", "%0A"} {
		if strings.Contains(l, seq) {
			return "", false
		}
	}
	if d, err := url.PathUnescape(l); err == nil {
		if other, err := sink.NewLabel(d); err == nil && other.String() == l {
			return "", false
		}
	}
	return l, true
}

var legacyKeyEscaper = strings.NewReplacer(",", "%2C", `"`, "%22", "\r", "%0D", "\n", "%0A")

// hasKeptKeyLabel is true when labels carry keyID's key label, or its
// pre-sink.Label form where that is consulted (keptLegacyKeyLabel), and
// returns the label found.
func hasKeptKeyLabel(labels []string, keyID string) (string, bool) {
	if k := keptKeyLabel(keyID); slices.Contains(labels, k) {
		return k, true
	}
	if l, ok := keptLegacyKeyLabel(keyID); ok && slices.Contains(labels, l) {
		return l, true
	}
	return "", false
}

// keptSizedJQ is true for a bd row whose sp_size is declared: not missing,
// not null, and not the "null" string bd stores for sp_size=null (as
// metaTaskSize reads it).
const keptSizedJQ = `((.metadata // {}).sp_size // null) as $s | ($s != null and $s != "null")`

// keptCreateScript files or reconciles the kept bead: $1 the bound key ID,
// $2 title (within bd's limit), $3 parent epic, $4 the entry ref and $5 the
// Seq of its kept event, and on stdin the size object and the description
// (keptStdin), which bd reads from files. jq builds the metadata, sp_size
// and the record (sp_data), from those; nothing is concatenated as text.
// A bead found under the key, title and parent whose record names another
// entry is not this effect's bead: refused, never reconciled. One without a
// record (filed before it) keeps its entry line, read-only. A bead matches
// by key label, title and parent; when none carries the key label, the
// label's form before sink.Label is tried where that is consulted
// (legacykeylabel), as the bd adapter's Check finds a create. No match: create it with the size as metadata; an
// unsized one (keptUnsizedMarker) is created already labelled needs-brief and
// blocked by its brief gate (keptGateSH), in one bd create, so no reader ever
// sees it ready. One such bead: reconcile it against what it stores
// (keptGateSH's reconcile_kept). More than one: refuse. Each success prints
// the bead's id.
const keptCreateScript = `set -euo pipefail
shopt -s inherit_errexit
kid=$1 title=$2 epic=$3 ref=$4 seq=$5
in='' desc='' meta=''
trap 'rm -f "$in" "$desc" "$meta"' EXIT
in=$(mktemp) desc=$(mktemp) meta=$(mktemp)
cat > "$in"
head -n 1 "$in" | jq -c --arg ref "$ref" --arg seq "$seq" '{sp_size: ., sp_data: {v: 1, kind: "` + spKindKept + `", entry: {ref: $ref, seq: ($seq | tonumber)}}}' > "$meta"
tail -n +2 "$in" > "$desc"
` + keptGateSH + keptOwnerDepsSH + `
` + keyLabelSH + `key=$(keylabel "$kid") legacy=$(legacykeylabel "$kid")
bkey="key:needs-brief/sha256-$(printf %s "$kid" | sha256sum | cut -c1-40)"
found=$key
listed=$(bd list --label "$key" --all --limit 0 --json)
match=$(printf '%s' "$listed" | jq -c --arg t "$title" --arg p "$epic" '[.[] | select(.title == $t and (.parent // "") == $p)]')
n=$(printf '%s' "$match" | jq length)
if [ "$n" = 0 ] && [ -n "$legacy" ]; then
  found=$legacy
  listed=$(bd list --label "$legacy" --all --limit 0 --json)
  match=$(printf '%s' "$listed" | jq -c --arg t "$title" --arg p "$epic" '[.[] | select(.title == $t and (.parent // "") == $p)]')
  n=$(printf '%s' "$match" | jq length)
fi
if [ "$n" = 0 ]; then
  if kept_unsized "$meta"; then
    gate=$(gate_blocker "$bkey" "$epic")
    id=$(bd create "$title" --json --labels "sp:$epic,$key,` + labelNeedsBrief + `" --parent "$epic" --no-inherit-labels --metadata "@$meta" --body-file "$desc" --deps "blocked-by:$gate" | jq -er .id)
  else
    id=$(bd create "$title" --json --labels "sp:$epic,$key" --parent "$epic" --no-inherit-labels --metadata "@$meta" --body-file "$desc" | jq -er .id)
  fi
elif [ "$n" = 1 ]; then
  row=$(printf '%s' "$match" | jq -c '.[0]')
  id=$(printf '%s' "$row" | jq -er .id)
  printf '%s' "$row" | jq -e --slurpfile m "$meta" '` + spDataJQ + ` spdata as $s | $s == null or ($s.kind == $m[0].sp_data.kind and $s.entry == $m[0].sp_data.entry)' >/dev/null ||
    { echo "ledger-kept: $id carries $found and the title but a record of another entry" >&2; exit 1; }
  reconcile_kept "$id" "$row" "$meta" "$bkey" "$epic"
else
  echo "ledger-kept: more than one bead carries $found" >&2; exit 1
fi
own_deps "$id" "$epic"
printf '%s\n' "$id"`

// keptPathNormJQ is the jq path normaliser own_deps compares sp_size files
// with: empty and "." components drop out ("./a", ".//a" and "a" are one
// path); nothing else changes, and no rename mapping is consulted.
const keptPathNormJQ = `def norm: split("/") | map(select(. != "" and . != ".")) | join("/");`

// beadInTreeSH returns 0 for membership, 1 for a chain ending outside the
// epic, or 2 when ancestry could not be verified.
const beadInTreeSH = `in_tree() {
  local cur=$1 n=0 row p
  while [ "$n" -lt 64 ]; do
    row=$(bd show "$cur" --json) || return 2
    p=$(jq -r 'if type == "array" then .[0] else . end | if type == "object" then .parent // "" else error("bd show returned no bead") end' <<< "$row") || return 2
    [ -n "$p" ] || return 1
    [ "$p" != "$2" ] || return 0
    cur=$p n=$((n + 1))
  done
  return 2
}
`

// keptOwnerDepsSH is own_deps ID EPIC, which the kept-bead scripts share. It
// blocks kept bead ID on each open planned task in EPIC's tree whose sp_size
// files share one with ID's stored sp_size. A file the change has not
// created yet is listed by its creating task, so the bead waits for it
// (r3-sonnet: kept beads on a file a later-merging task created were
// dispatched first and deferred).
//
// Both ends must be in EPIC's tree, walked through bd parent by parent
// (in_tree): a run label alone places neither, and an unlabelled intermediate
// parent hides neither. A kept bead outside the tree gets no edges. Skipped
// owners: closed tasks, epics, the bead itself, kept and fix beads (an entry
// in the record, or the entry line of a bead filed before it: two kept beads
// never block each other), and owners ID already has a
// blocks edge on. An existing related edge gives way to the blocks edge (bd
// keeps one edge per pair); any other type is left alone and the blocks edge
// skipped. An edge bd refuses as a cycle is already ordered the other way.
// Each of those is a note on stderr, which the journal keeps with the
// effect's result. It reads what the bead stores, so running it on every
// pass is idempotent and a retry whose gate is already gone still reconciles.
const keptOwnerDepsSH = beadInTreeSH + `own_deps() {
  local id=$1 epic=$2 ff hf rf ef t rc old
  ff=$(mktemp) hf=$(mktemp) rf=$(mktemp) ef=$(mktemp)
  bd show "$id" --json | jq -c 'if type == "array" then .[0] else . end | [(.metadata // {}).sp_size | if type == "string" then (fromjson? // {}) else . end | objects | .files // [] | .[] | strings]' > "$ff"
  [ -s "$ff" ] || echo '[]' > "$ff"
  if [ "$(jq length "$ff")" = 0 ]; then rm -f "$ff" "$hf" "$rf" "$ef"; return 0; fi
  if ! in_tree "$id" "$epic"; then
    echo "ledger-kept: $id is not in the tree of $epic: no owner edges" >&2
    rm -f "$ff" "$hf" "$rf" "$ef"; return 0
  fi
  bd dep list "$id" --json | jq -c '[.[]? | {id, type: (.dependency_type // "")}]' > "$hf"
  bd list --label "sp:$epic" --all --limit 0 --json > "$rf"
  for t in $(jq -n -r --arg id "$id" --slurpfile f "$ff" --slurpfile have "$hf" --slurpfile rows "$rf" '` + keptPathNormJQ + spDataJQ + `
    ($f[0] | map(norm)) as $want
    | $rows[0][]
    | select(.id != $id and (.status // "") != "closed" and (.issue_type // "") != "epic")
    | select(spdata as $s | if $s != null then $s.entry == null else ((.description // "") | split("\n") | any(test("^entry: [0-9a-f]{12}")) | not) end)
    | select([(.metadata // {}).sp_size | if type == "string" then (fromjson? // {}) else . end | objects | .files // [] | .[] | strings | norm] as $tf | any($want[]; . as $x | $tf | index($x) != null))
    | select(.id as $x | [($have[0] // [])[] | select(.id == $x and .type == "blocks")] | length == 0)
    | .id'); do
    in_tree "$t" "$epic" || continue
    old=$(jq -r --arg t "$t" '[.[] | select(.id == $t) | .type] | first // ""' "$hf")
    if [ -n "$old" ] && [ "$old" != related ]; then
      echo "ledger-kept: $id -> $t already has a $old edge: left alone, no blocks edge" >&2
      continue
    fi
    [ -z "$old" ] || bd dep remove "$id" "$t" >/dev/null
    rc=0
    bd dep add "$id" "$t" >/dev/null 2>"$ef" || rc=$?
    if [ "$rc" = 0 ]; then
      [ -z "$old" ] || echo "ledger-kept: $id -> $t: its related edge was replaced by a blocks edge" >&2
    elif grep -qi cycle "$ef"; then
      [ -z "$old" ] || bd dep add "$id" "$t" --type related >/dev/null
      echo "ledger-kept: $t is already ordered after $id (bd refused the edge as a cycle); no edge added" >&2
    else
      [ -z "$old" ] || bd dep add "$id" "$t" --type related >/dev/null || true
      cat "$ef" >&2; rm -f "$ff" "$hf" "$rf" "$ef"; return "$rc"
    fi
  done
  rm -f "$ff" "$hf" "$rf" "$ef"
}
`

// keptGateSH is the shell the kept-bead scripts share (keptCreateScript,
// keptReconcileScript) to gate an unsized kept bead until it is briefed.
//
// kept_unsized FILE: the {sp_size: ...} object in FILE carries the
// keptUnsizedMarker open question (a string sp_size is decoded first).
//
// gate_blocker BKEY EPIC prints the brief gate for BKEY: a structural blocker
// bead (labelBlocker, the epic's brief-gate label, BKEY), created when absent
// and reopened when a person or an earlier brief closed it while the bead
// still needs one.
//
// attached_gate ID EPIC prints the brief gate bead ID already depends on by
// a blocks edge (reopened if closed), or nothing: an existing bead keeps
// its gate whichever script attached it.
//
// reconcile_kept ID ROW NEWMETA BKEY EPIC reconciles an existing kept bead
// (ROW its bd row) against what it STORES, not this call's size: the stored
// size when it has one (a brief or a person's correction), else NEWMETA's.
// When that size is still the unsized placeholder, the bead is gated first
// (its attached gate, else BKEY's with a new dependency, then the
// needs-brief label) and only then given the
// size, so a legacy bead filed without a gate becomes not-ready before it is
// sized. A briefed bead (stored size without the marker) is left alone, so a
// replay never puts the label back on a finished brief. A missing size is
// written merged into the bead's metadata (bd's --metadata replaces it all).
const keptGateSH = `kept_unsized() {
  jq -e '[(.sp_size | if type == "string" then (fromjson? // {}) else . end) | objects | .open_questions[]? | strings | startswith("` + keptUnsizedMarker + `")] | any' "$1" >/dev/null
}
gate_blocker() {
  local rows n b st
  rows=$(bd list --label "$1" --all --limit 0 --json)
  n=$(printf '%s' "$rows" | jq length)
  if [ "$n" = 0 ]; then
    bd create "needs brief: a kept review finding" --json --description "A kept review finding has no implementation scope yet. The run's scope admission briefs and sizes it, which closes this blocker; until then it stays out of bd ready." --labels "` + labelBlocker + `,` + labelBriefGatePrefix + `$2,$1" | jq -er .id
    return
  fi
  [ "$n" = 1 ] || { echo "ledger-kept: more than one brief gate carries $1" >&2; return 1; }
  b=$(printf '%s' "$rows" | jq -er '.[0].id')
  st=$(printf '%s' "$rows" | jq -r '.[0].status // ""')
  if [ "$st" = closed ]; then
    rc=0
    bd update "$b" --status open --if-status closed >/dev/null || rc=$?
    [ "$rc" = 0 ] || [ "$rc" = 13 ] || return "$rc"
  fi
  printf '%s\n' "$b"
}
attached_gate() {
  local deps ids b row st rc
  deps=$(bd dep list "$1" --json)
  ids=$(printf '%s' "$deps" | jq -r '.[] | select(.dependency_type == "blocks") | .id')
  for b in $ids; do
    row=$(bd show "$b" --json | jq -c 'if type == "array" then .[0] else . end')
    if [ "$(printf '%s' "$row" | jq --arg l "` + labelBriefGatePrefix + `$2" '(.labels // []) | index($l) != null')" = true ]; then
      st=$(printf '%s' "$row" | jq -r '.status // ""')
      if [ "$st" = closed ]; then
        rc=0
        bd update "$b" --status open --if-status closed >/dev/null || rc=$?
        [ "$rc" = 0 ] || [ "$rc" = 13 ] || return "$rc"
      fi
      printf '%s\n' "$b"
      return
    fi
  done
}
reconcile_kept() {
  local id=$1 row=$2 new=$3 bkey=$4 epic=$5 stored sized gate deps merged
  stored=$(mktemp) merged=$(mktemp)
  sized=$(printf '%s' "$row" | jq -r '` + keptSizedJQ + `')
  if [ "$sized" = true ]; then printf '%s' "$row" | jq -c '{sp_size: .metadata.sp_size}' > "$stored"; else cp "$new" "$stored"; fi
  if kept_unsized "$stored"; then
    gate=$(attached_gate "$id" "$epic")
    if [ -z "$gate" ]; then
      gate=$(gate_blocker "$bkey" "$epic")
      bd dep add "$id" "$gate" >/dev/null
    fi
    if [ "$(printf '%s' "$row" | jq '(.labels // []) | index("` + labelNeedsBrief + `") == null')" = true ]; then bd update "$id" --add-label "` + labelNeedsBrief + `" >/dev/null; fi
  fi
  if [ "$sized" != true ]; then
    printf '%s' "$row" | jq -c --slurpfile n "$new" '(.metadata // {}) + {sp_size: $n[0].sp_size}' > "$merged"
    bd update "$id" --metadata "@$merged" >/dev/null
  fi
  rm -f "$stored" "$merged"
}
`

// keptUnsizedMarker opens the open question keptBeadSize gives a kept bead
// whose implementation scope it could not size; labelNeedsBrief marks the
// bead until a design unit has briefed it.
const (
	keptUnsizedMarker = "implementation scope not sized: kept finding"
	labelNeedsBrief   = "sp:needs-brief"
	// labelBriefGatePrefix + epic marks the epic's brief gates, the
	// blockers that keep an unbriefed kept bead out of bd ready.
	labelBriefGatePrefix = "sp:brief-gate:"
)

// keptReconcile is a kept entry whose bead the decision adopted: an open
// ledger-kept bead already filed under its kept event (by an earlier run,
// possibly without a size), reconciled by its id.
type keptReconcile struct {
	ID   string   `json:"id"`
	Epic string   `json:"epic"`
	Size TaskSize `json:"size"`
}

// keptReconcileScript reconciles adopted kept bead $1 (reconcile_kept) with
// the size on stdin (unbounded: bd reads it from a file) and prints its id.
// It refuses unless the bead's parent is still the run's epic $2: the
// decision adopted it under that parent, and a bead moved since is outside
// the run.
const keptReconcileScript = `set -euo pipefail
shopt -s inherit_errexit
meta=''
trap 'rm -f "$meta"' EXIT
meta=$(mktemp)
jq -c '{sp_size: .}' > "$meta"
` + keptGateSH + keptOwnerDepsSH + `
row=$(bd show "$1" --json | jq -c 'if type == "array" then .[0] else . end')
parent=$(printf '%s' "$row" | jq -r '.parent // ""')
[ "$parent" = "$2" ] || { echo "ledger-kept: $1 is under $parent, not $2: not sized" >&2; exit 1; }
reconcile_kept "$1" "$row" "$meta" "key:needs-brief/$1" "$2"
own_deps "$1" "$2"
printf '%s\n' "$1"`

// keptReconcileEffect sizes an adopted kept bead by id, keyed by id and size.
func keptReconcileEffect(r keptReconcile) wf.Effect {
	raw, _ := json.Marshal(r.Size)
	return shell.Effect(wf.KeyOf("ledger-kept-size", r.ID, string(raw)),
		shell.Run("bash", "-c", keptReconcileScript, "ledger-kept-size", r.ID, r.Epic).WithStdin(string(raw)).InTemplate(wf.Template("{workdir}")))
}

// keptInEpic is beads without the ledger-kept beads whose parent is not epic.
func keptInEpic(beads []bd.Issue, epic string) []bd.Issue {
	var out []bd.Issue
	for _, b := range beads {
		if strings.HasPrefix(b.Title, "ledger-kept:") && b.Parent != epic {
			continue
		}
		out = append(out, b)
	}
	return out
}

// adoptedKeptBeads are the kept entries whose open ledger-kept bead the
// decision adopted instead of filing: they get keptReconcileEffect. Other
// qualifying attempt beads (a route-back's fix bead) are not ledger-kept
// beads and are left alone.
func adoptedKeptBeads(l Ledger, ids []string, beads []bd.Issue, epic string) []keptReconcile {
	byID := entryBeads(beads)
	var out []keptReconcile
	for _, id := range ids {
		e, ok := l.Entry(id)
		if !ok {
			continue
		}
		if b, open := adoptedBead(e, byID[e.Ref()]); open && strings.HasPrefix(b.Title, "ledger-kept:") && b.Parent == epic {
			out = append(out, keptReconcile{ID: b.ID, Epic: epic, Size: keptBeadSize(e)})
		}
	}
	return out
}

// keptBeadSize is the size declaration a kept entry's bead is filed with. A
// finding's location says where it was observed, not the work's scope, so
// the declaration carries that as an open sizing question: the promotion
// review then sizes the bead rather than trusting a confident leaf. Its
// files are the repository paths the locations name, a hint (none for a spec
// section anchor; a dotted identifier is not a path).
func keptBeadSize(e LedgerEntry) TaskSize {
	size := TaskSize{Files: []string{}, Criteria: 1, Interfaces: []string{},
		OpenQuestions: []string{fmt.Sprintf("%s %s was observed at %s", keptUnsizedMarker, e.ID, strings.TrimSpace(e.Anchor))}}
	for _, loc := range entryLocations(e) {
		for _, m := range keptPathRE.FindAllStringSubmatch(loc, -1) {
			file := m[1]
			if !strings.Contains(file, "/") && m[2] == "" {
				continue // a dotted identifier (film.Frame), not a path
			}
			if slices.Contains(size.Files, file) || validateTaskSize(TaskSize{Files: append(slices.Clone(size.Files), file), Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}) != nil {
				continue
			}
			size.Files = append(size.Files, file)
		}
	}
	return size
}

// keptPathRE is a whole repository path token with an extension (bracketed
// route segments included), optionally followed by :line: it never starts
// inside a longer path (../x.go, /abs/x.go).
var keptPathRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./\[\]-])([A-Za-z0-9_\[][A-Za-z0-9_./\[\]-]*\.[A-Za-z0-9]+)(:[0-9]+)?`)

// ledgerExitWrite writes the visit's ledger, keyed by the site and the
// content, so a replay of the same visit writes once and a later visit writes
// again.
func ledgerExitWrite(site string, l Ledger) wf.Effect {
	sum := sha256.Sum256([]byte(l.Render()))
	return ledgerWriteEffect(ledgerWriteKey("exit-"+site, strconv.Itoa(l.Seq), hex.EncodeToString(sum[:])[:12]), l)
}

// findingDecisionDoc is the gate's presented file: the entries that need a
// decision, with their causes.
func findingDecisionDoc(l Ledger, ids []string) string {
	type row struct {
		ID, Severity, Anchor, Text, Reason string
	}
	rows := []row{}
	for _, id := range ids {
		if e, ok := l.Entry(id); ok {
			rows = append(rows, row{e.ID, e.Severity, e.Anchor, e.Text, e.Reason})
		}
	}
	b, _ := json.MarshalIndent(map[string]any{
		"entries": rows,
		"answers": "keep-and-file keeps every listed entry escalated and files its fix bead; decide (interactive) applies " + FindingDecisionsPath +
			": one line per entry, `<id> keep-and-file`, `<id> defer <out-of-scope|superseded|infeasible>: <text>` or `<id> accept <reason>`",
	}, "", "  ")
	return string(b) + "\n"
}

// applyFindingDecisions applies the human's decision lines to the owner's
// undecided escalations (the entries the gate listed) through the Ledger's
// transitions. A listed entry with no line, or a line the parser refuses,
// stays escalated (it is asked again). It returns the kept entries that need a
// bead.
func applyFindingDecisions(l Ledger, owner Owner, text string) (Ledger, []string) {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		id, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		e, ok := l.Entry(id)
		if !ok || !NeedsDecision(e) || (owner != OwnerAll && e.Owner != owner) {
			continue
		}
		verb, arg, _ := strings.Cut(strings.TrimSpace(rest), " ")
		var next LedgerEntry
		var err error
		switch verb {
		case "keep-and-file":
			next, err = KeepEntry(e, false)
			if err == nil {
				kept = append(kept, id)
			}
		case "defer":
			next, err = DeferByHuman(e, arg)
		case "accept":
			next, err = Accept(e, arg)
		default:
			continue
		}
		if err == nil {
			l = l.Update(next)
		}
	}
	return l, kept
}

// needsBead keeps the kept entries that have no open bead carrying their line.
func needsBead(l Ledger, ids []string, beads []bd.Issue) []LedgerEntry {
	byID := entryBeads(beads)
	var out []LedgerEntry
	for _, id := range ids {
		e, ok := l.Entry(id)
		if !ok {
			continue
		}
		if _, open := adoptedBead(e, byID[e.Ref()]); open {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ledgerExit declares one phase exit's ledger gate into the caller's definition
// (spec I3): LedgerCheck settles the owner's claims into applied, splits the
// work set, records one attempt per route-back item and routes to
// FindingDecision (any undecided escalation), the fixer (route-back items, the
// work items written to LedgerWorkItemsPath) or onward. FindingDecision's
// keep-and-file keeps every listed entry (Parked under the delegation policy)
// and files its bead; decide applies FindingDecisionsPath; both go back to
// LedgerCheck. Every ledger write rides an edge, edge-checked to Restart.
//
// Owns: the settle -> work set -> route-back or escalate -> decide sequence,
// the attempt bound and applied. Does not own the fixer's work, the roast round
// counter or the site's own budget value. Role: builder, one call per site.
func ledgerExit(d *wf.Def, in LedgerExitInputs) LedgerExitStates {
	hasSpent := in.Spent != nil || in.FixBatch != nil
	// decisionCapped rises when FindingDecision's round cap keeps the rest:
	// those entries were never decided, so they are parked and the report
	// lists them under Needs your decision.
	decisionCapped := d.Counter("ledgerDecisionCapped")
	if (in.Fixer == nil && in.Budget != nil) || (in.Fixer != nil && in.Budget == nil && in.FixBatch == nil) {
		panic("superauto: ledgerExit takes a fixer and its budget together, or neither (escalate-only)")
	}
	landed := in.Landed
	if landed == nil {
		landed = defaultLanding
	}
	budget := in.Budget
	if budget == nil {
		budget = func(wf.Ctx) int { return 0 }
	}
	ledgerRead := ledgerObservation()
	check := wf.NewCompute[LedgerCheck](d, func(c wf.Ctx) (ledgerCheckOut, error) {
		lr, err := wf.Observed(c, ledgerRead)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		l, err := Parse(lr.Stdout)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		l.requireObligation = in.RequireObligation != nil && in.RequireObligation(c)
		beads, err := wf.Observed(c, in.EpicBeads)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		head, err := wf.Observed(c, in.Head)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		for id, bs := range entryBeads(beads) {
			if e, ok := l.Entry(id); ok && live(e) {
				if b, ok := adoptedBead(e, bs); ok {
					l = l.WithBead(id, b.ID)
				}
			}
		}
		if in.DisputeReview != nil {
			l = l.disputeSeverityFloor()
		}
		l = l.Settle(in.Owner, func(e LedgerEntry) (string, string, bool) { return landed(c, e, beads, head) })
		site := in.Site(c)
		round, spent := 0, false
		if in.Spent != nil {
			round, spent = in.Spent(c)
		}
		var uphold []string
		var ran map[string]bool
		disputeSpent := false
		if in.DisputeReview != nil && in.Parked(c) {
			if ids := pendingFixerDisputes(l); len(ids) > 0 {
				return ledgerCheckOut{Site: site, Route: ledgerRouteDisputes, Disputes: ids, Ledger: l}, nil
			}
			if slices.ContainsFunc(l.Entries, func(e LedgerEntry) bool {
				_, upheld := upheldDispute(e)
				return e.Status == StatusOpen && upheld
			}) {
				var err error
				if ran, err = endedTasks(c, *in.Progress); err != nil {
					return ledgerCheckOut{}, err
				}
				l, uphold, disputeSpent = finishDisputeAttempts(l, site, round, in.TryDispute(c), beads, in.Epic(c), ran)
			}
		}
		closedBatch := false
		var grace []string
		if in.FixBatch != nil && len(uphold) == 0 {
			if batch := in.FixBatch(c, l); batch != nil {
				if !batch.Closed {
					var ids, verify []string
					for _, id := range batch.IDs {
						e, ok := l.Entry(id)
						if !ok || e.Status != StatusOpen || e.Owner != in.Owner || Attempts(e, site) != 0 || slices.Contains(ids, id) {
							continue
						}
						ids = append(ids, id)
						if slices.Contains(batch.Verify, id) {
							verify = append(verify, id)
						}
					}
					if len(ids) != 0 {
						l = l.RequireFixVerification(verify)
						if batch.Grace {
							// Keep and file parked siblings before consuming the
							// grant and starting the accepted route-back.
							grace = ids
						} else {
							l = l.RouteBack(site, ids)
							return ledgerCheckOut{Site: site, Route: ledgerRouteFix, RouteBack: ids, Ledger: l}, nil
						}
					}
				}
				closedBatch, spent = true, true
			}
		}
		if spent && len(uphold) == 0 {
			if len(grace) == 0 && in.Grace != nil && !closedBatch {
				grace = in.Grace(c, l)
			}
			l = escalateSpentExcept(l, in.Owner, round, grace)
		}
		if (spent || disputeSpent) && in.Progress != nil {
			if ran == nil {
				var err error
				if ran, err = endedTasks(c, *in.Progress); err != nil {
					return ledgerCheckOut{}, err
				}
			}
			epic := in.Epic(c)
			l = Limit(l, func(e LedgerEntry) []string {
				var ids []string
				for _, b := range attemptedFixBeads(e, beads, epic) {
					if ran[b.ID] {
						ids = append(ids, b.ID)
					}
				}
				return ids
			})
		} else if closedBatch && in.Owner == OwnerDesign {
			l = Limit(l, func(LedgerEntry) []string { return nil })
		}
		if len(uphold) > 0 {
			return ledgerCheckOut{Site: site, Route: ledgerRouteFix, RouteBack: uphold, DisputeFix: true, DisputeRound: round, Ledger: l}, nil
		}
		b := budget(c)
		if closedBatch {
			b = 0
		}
		if len(grace) > 0 { // the graced entries alone are open: one route-back
			// The grace is recorded only on the route-back that takes it
			// (graceWrite), never on a preliminary decision's write.
			b = l.RouteBacks[site] + 1
		}
		l, w := l.WorkSet(in.Owner, site, b)
		out := ledgerCheckOut{Site: site, Route: ledgerRouteOnward, Grace: len(grace) > 0}
		for _, e := range w.Decide {
			out.Decide = append(out.Decide, e.ID)
		}
		for _, e := range w.RouteBack {
			out.RouteBack = append(out.RouteBack, e.ID)
		}
		switch {
		case hasSpent && anySpent(w.Decide):
			out.Route = ledgerRouteKeep
		case len(out.Decide) > 0:
			out.Route = ledgerRouteDecide
		case len(out.RouteBack) > 0:
			out.Route = ledgerRouteFix
			l = l.RouteBack(site, out.RouteBack)
		}
		out.Ledger = l
		return out, nil
	})
	if in.Progress != nil {
		check.Observes(append([]wf.Reader{ledgerRead, in.EpicBeads, in.Head}, in.Progress.readers()...)...)
	} else {
		check.Observes(ledgerRead, in.EpicBeads, in.Head)
	}
	check.Retry(wf.Attempts(1, check.To(in.Restart, "LedgerCheck failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, check.To(in.Restart, "ledger, beads or HEAD unavailable: restart")).
		OnClass(wf.Blocked, check.To(in.Restart, "ledger write failed: restart")))

	answers := wf.NewEnum(d, "finding-decision", findingKeepAndFile, findingDecide)
	gate := wf.NewGate[FindingDecision, findingAnswer](d,
		"Read the escalated findings in "+inRecords(FindingDecisionPath)+". keep-and-file keeps every listed entry escalated with a fix bead; decide applies your per-entry lines in "+
			inRecords(FindingDecisionsPath)+" (keep-and-file, a classed defer, or accept). The run never narrows scope on its own.",
		answers, wf.PolicyAnswerable)

	decideRead := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "finding-decisions", inRecords(FindingDecisionsPath)))
	// decided is a decision state's step: useLines applies the person's
	// per-entry lines; otherwise every undecided entry is kept, or with
	// spentOnlyKeep only those escalated because the schedule was spent (the
	// rest stay undecided for FindingDecision).
	decided := func(useLines, spentOnlyKeep bool) func(c wf.Ctx) (ledgerDecidedOut, error) {
		return func(c wf.Ctx) (ledgerDecidedOut, error) {
			lr, err := wf.Observed(c, ledgerRead)
			if err != nil {
				return ledgerDecidedOut{}, err
			}
			l, err := Parse(lr.Stdout)
			if err != nil {
				return ledgerDecidedOut{}, err
			}
			beads, err := wf.Observed(c, in.EpicBeads)
			if err != nil {
				return ledgerDecidedOut{}, err
			}
			var kept []string
			if useLines {
				dr, err := wf.Observed(c, decideRead)
				if err != nil {
					return ledgerDecidedOut{}, err
				}
				l, kept = applyFindingDecisions(l, in.Owner, dr.Stdout)
			} else {
				parked := spentOnlyKeep || (in.Parked != nil && in.Parked(c)) || c.Count(decisionCapped) > 0
				if in.Spent != nil {
					_, spent := in.Spent(c)
					parked = parked || spent
				}
				for _, e := range l.Entries {
					if (in.Owner == OwnerAll || e.Owner == in.Owner) && NeedsDecision(e) && (!spentOnlyKeep || spentOnly([]LedgerEntry{e})) {
						k, err := KeepEntry(e, parked)
						if err == nil {
							l = l.Update(k)
							kept = append(kept, e.ID)
						}
					}
				}
			}
			// A ledger-kept bead under another epic is not this run's: it is
			// neither adopted (it would suppress filing the in-epic bead) nor
			// sized.
			keptBeads := keptInEpic(beads, in.Epic(c))
			// A limitation files no kept bead; its own open fix beads close as
			// limitations instead.
			var limits []limitClose
			kept = slices.DeleteFunc(kept, func(id string) bool {
				e, ok := l.Entry(id)
				if !ok || !isLimitation(e) {
					return false
				}
				for _, b := range beads {
					if slices.Contains(e.Limited, b.ID) && b.Parent == in.Epic(c) && b.Status != bd.Closed && !slices.ContainsFunc(limits, func(x limitClose) bool { return x.Bead == b.ID }) {
						limits = append(limits, limitClose{Bead: b.ID, Reason: e.Reason})
					}
				}
				return true
			})
			out := ledgerDecidedOut{File: needsBead(l, kept, keptBeads), Reconcile: adoptedKeptBeads(l, kept, keptBeads, in.Epic(c)), Route: ledgerRouteOnward, Site: wf.ComputedOf(c, check).Site, Limit: limits}
			for _, e := range l.Entries {
				if (in.Owner == OwnerAll || e.Owner == in.Owner) && NeedsDecision(e) {
					out.Decide = append(out.Decide, e.ID)
				}
			}
			for _, id := range wf.ComputedOf(c, check).RouteBack {
				if e, ok := l.Entry(id); ok && e.Status == StatusOpen {
					out.RouteBack = append(out.RouteBack, id)
				}
			}
			switch {
			case len(out.Decide) > 0:
				out.Route = ledgerRouteDecide
			case len(out.RouteBack) > 0 && in.Fixer != nil:
				out.Route = ledgerRouteFix
				l = l.RouteBack(out.Site, out.RouteBack)
				// The check's grace, carried through this decision: recorded
				// with the route-back that takes it (its write is the edge's
				// last effect, after the kept beads are filed).
				if wf.ComputedOf(c, check).Grace {
					l = l.WithGrace(out.Site)
				}
			}
			out.Ledger = l
			return out, nil
		}
	}
	keep := wf.NewCompute[LedgerKeep](d, decided(false, false))
	keep.Observes(ledgerRead, in.EpicBeads)
	var spentKeep *wf.Compute[LedgerSpentKeep, ledgerDecidedOut]
	if hasSpent {
		spentKeep = wf.NewCompute[LedgerSpentKeep](d, decided(false, true))
		spentKeep.Observes(ledgerRead, in.EpicBeads)
		spentKeep.Retry(wf.Attempts(1, spentKeep.To(in.Restart, "LedgerSpentKeep failed x1")).
			OnClass(wf.Unavailable, spentKeep.To(in.Restart, "ledger or beads unavailable: restart")).
			OnClass(wf.Blocked, spentKeep.To(in.Restart, "kept beads or ledger write failed: restart").Ends(endsTrackerUnrepaired)))
	}
	decide := wf.NewCompute[LedgerDecide](d, decided(true, false))
	decide.Observes(ledgerRead, in.EpicBeads, decideRead)
	keep.Retry(wf.Attempts(1, keep.To(in.Restart, "LedgerKeep failed x1")).
		OnClass(wf.Unavailable, keep.To(in.Restart, "ledger or beads unavailable: restart")).
		OnClass(wf.Blocked, keep.To(in.Restart, "kept beads or ledger write failed: restart").Ends(endsTrackerUnrepaired)))
	decide.Retry(wf.Attempts(1, decide.To(in.Restart, "LedgerDecide failed x1")).
		OnClass(wf.Unavailable, decide.To(in.Restart, "ledger, beads or decisions unavailable: restart")).
		OnClass(wf.Blocked, decide.To(in.Restart, "decided beads or ledger write failed: restart").Ends(endsTrackerUnrepaired)))
	gate.Answers(
		wf.On(findingKeepAndFile, gate.To(keep, "keep and file every listed entry")),
		wf.On(findingDecide, gate.To(decide, "apply the per-entry decisions")),
	)

	// The visit's edges. The declared candidate carries the template effects;
	// the route closure returns the same edge with the visit's content.
	// The kept entries' beads join the epic's tree, so every way out passes
	// the graph gate (graph-gate A3, spw-20p). The epic template is the one
	// EpicBeads lists ("sp:<epic>").
	epic := strings.TrimPrefix(fmt.Sprint(in.EpicBeads.Desc().Args["label"]), "sp:")
	toDecision := graphGateState[LedgerDecisionGated, LedgerDecisionGateRepair](d, epic, gate, in.Restart, in.RequireObligation)
	toOnward := graphGateState[LedgerOnwardGated, LedgerOnwardGateRepair](d, epic, in.Onward, in.Restart, in.RequireObligation)
	decideBase := check.To(toDecision, "undecided escalations: FindingDecision")
	var keepBase wf.Edge[LedgerCheck]
	if hasSpent {
		keepBase = check.To(spentKeep, "fix budget spent: keep, park and file the open findings")
	}
	onwardBase := check.To(toOnward, "no open work: onward")
	declaredWrite := ledgerWriteEffect(ledgerWriteKey("exit-{site}", "{seq}", "{hash}"), NewLedger())
	var toFixer wf.State
	if in.Fixer != nil {
		fixerGated := graphGateState[LedgerFixerGated, LedgerFixerGateRepair](d, epic, in.Fixer, in.Restart, in.RequireObligation)
		toFixer = fixerGated
		if in.FixerVisits != nil {
			wf.MaxVisits(*in.FixerVisits, fixerGated.To(toOnward, "route-back budget spent: onward"))
		}
	}
	// The decision loop (decide, with entries still undecided, asks again) is
	// bounded by the human; the cap makes that a declared bound: after
	// ledgerDecisionRounds rounds the rest are kept and filed.
	wf.MaxVisits(wf.Const(ledgerDecisionRounds), gate.To(keep, "decision rounds spent: keep and file the rest").With(decisionCapped.Inc()))
	decl := []wf.Edge[LedgerCheck]{
		decideBase.With(declaredWrite, coverageFileEffect(wf.KeyOf("finding-decision", "{site}", "{seq}"), inRecords(FindingDecisionPath), "{decision}")),
		onwardBase.With(declaredWrite),
	}
	if hasSpent {
		decl = append(decl, keepBase.With(declaredWrite))
	}
	var disputeBase wf.Edge[LedgerCheck]
	if in.DisputeReview != nil {
		disputeBase = check.To(in.DisputeReview, "autonomous fixer disputes: propose and cross-check")
		decl = append(decl, disputeBase.With(declaredWrite))
	}
	var fixBase wf.Edge[LedgerCheck]
	if toFixer != nil {
		fixBase = check.To(toFixer, "route-back: the fixer")
		decl = append(decl, fixBase.With(coverageFileEffect(wf.KeyOf("ledger-work", "{site}", "{seq}"), inRecords(LedgerWorkItemsPath), "{items}"), declaredWrite))
	}
	check.Route(func(out ledgerCheckOut, c wf.Ctx) wf.Edge[LedgerCheck] {
		write := ledgerExitWrite(out.Site, out.Ledger)
		switch out.Route {
		case ledgerRouteDisputes:
			return disputeBase.With(write)
		case ledgerRouteKeep:
			if hasSpent {
				return keepBase.With(write)
			}
			return decideBase.With(write,
				coverageFileEffect(wf.KeyOf("finding-decision", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(FindingDecisionPath), findingDecisionDoc(out.Ledger, out.Decide)))
		case ledgerRouteDecide:
			return decideBase.With(write,
				coverageFileEffect(wf.KeyOf("finding-decision", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(FindingDecisionPath), findingDecisionDoc(out.Ledger, out.Decide)))
		case ledgerRouteFix:
			var items []LedgerEntry
			for _, id := range out.RouteBack {
				if e, ok := out.Ledger.Entry(id); ok {
					items = append(items, e)
				}
			}
			if out.Grace {
				write = ledgerExitWrite(out.Site, out.Ledger.WithGrace(out.Site))
			}
			// The work items first and the ledger last: a route-back whose
			// effects fail records no grace (and no route-back).
			return fixBase.With(coverageFileEffect(wf.KeyOf("ledger-work", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(LedgerWorkItemsPath), WorkItems(items)), write)
		}
		return onwardBase.With(write)
	}, decl...)

	// A decision's edge files the kept entries' beads, writes the ledger and
	// goes on as the check would have: to the fixer with the route-back items,
	// onward, or (decide) back to the gate for the entries still undecided.
	decisionRoutes(keep, "kept", in, toFixer, toOnward, nil, declaredWrite)
	if spentKeep != nil {
		// The spent findings are parked; another escalation in the same set
		// still goes to the person (FindingDecision), with only its entries
		// listed.
		decisionRoutes(spentKeep, "spent kept", in, toFixer, toOnward, toDecision, declaredWrite)
	}
	decisionRoutes(decide, "decided", in, toFixer, toOnward, toDecision, declaredWrite)

	auto := wf.PolicyAnswer(gate, findingKeepAndFile, in.Autonomous).Park("escalated findings kept and filed; see " + inRecords(FindingDecisionPath))
	return LedgerExitStates{Check: check, Decision: gate, Policy: auto}
}

// decisionRoutes routes a decision state on its own output.
func decisionRoutes[S any](st *wf.Compute[S, ledgerDecidedOut], verb string, in LedgerExitInputs,
	toFixer, toOnward, toDecision wf.State, declaredWrite wf.Effect) {
	onward := st.To(toOnward, verb+": onward")
	decl := []wf.Edge[S]{onward.With(keptBeadDeclared(), keptReconcileDeclared(), limitationCloseDeclared(), declaredWrite)}
	var fix, again wf.Edge[S]
	if toFixer != nil {
		fix = st.To(toFixer, verb+": route-back: the fixer")
		decl = append(decl, fix.With(keptBeadDeclared(), keptReconcileDeclared(), limitationCloseDeclared(), coverageFileEffect(wf.KeyOf("ledger-work", "{site}", "{seq}"), inRecords(LedgerWorkItemsPath), "{items}"), declaredWrite))
	}
	if toDecision != nil {
		again = st.To(toDecision, verb+": undecided entries: ask again")
		decl = append(decl, again.With(keptBeadDeclared(), keptReconcileDeclared(), limitationCloseDeclared(), declaredWrite, coverageFileEffect(wf.KeyOf("finding-decision", "{site}", "{seq}"), inRecords(FindingDecisionPath), "{decision}")))
	}
	st.Route(func(out ledgerDecidedOut, c wf.Ctx) wf.Edge[S] {
		effs := decisionEffects(c, in, verb, out)
		switch {
		case out.Route == ledgerRouteDecide && toDecision != nil:
			return again.With(append(effs, coverageFileEffect(wf.KeyOf("finding-decision", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(FindingDecisionPath), findingDecisionDoc(out.Ledger, out.Decide)))...)
		case out.Route == ledgerRouteFix && toFixer != nil:
			var items []LedgerEntry
			for _, id := range out.RouteBack {
				if e, ok := out.Ledger.Entry(id); ok {
					items = append(items, e)
				}
			}
			// The ledger write (effs' last) after the work items: a route-back
			// whose effects fail records nothing.
			n := len(effs) - 1
			return fix.With(append(append(slices.Clone(effs[:n]), coverageFileEffect(wf.KeyOf("ledger-work", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(LedgerWorkItemsPath), WorkItems(items))), effs[n])...)
		}
		return onward.With(effs...)
	}, decl...)
}

// decisionEffects files the kept entries' beads first and writes the ledger
// last (spw-1b4.37): a failed bd create skips the write, so the ledger never
// records a kept event for a bead that was not filed, and the failed edge
// takes the state's Blocked route to the restart stop. A re-run files no bead twice (the IssueKey and
// the entry-line adoption).
func decisionEffects(c wf.Ctx, in LedgerExitInputs, how string, out ledgerDecidedOut) []wf.Effect {
	var effs []wf.Effect
	epic := in.Epic(c)
	for _, e := range out.File {
		effs = append(effs, keptBeadEffect(epic, e))
	}
	for _, r := range out.Reconcile {
		effs = append(effs, keptReconcileEffect(r))
	}
	for _, x := range out.Limit {
		effs = append(effs, bd.Close(wf.KeyOf("ledger-limitation", x.Bead), x.Bead, x.Reason))
	}
	return append(effs, ledgerExitWrite(in.Site(c)+"-"+how, out.Ledger))
}

// limitationCloseDeclared is a limitation's fix-bead close as the definition
// declares it.
func limitationCloseDeclared() wf.Effect {
	return bd.Close(wf.KeyOf("ledger-limitation", "{bead.id}"), "{bead.id}", "{limitation.reason}")
}

// keptReconcileDeclared is keptReconcileEffect as the definition declares it.
func keptReconcileDeclared() wf.Effect {
	return shell.Effect(wf.KeyOf("ledger-kept-size", "{bead.id}", "{entry.size}"),
		shell.Run("bash", "-c", keptReconcileScript, "ledger-kept-size", "{bead.id}", "{epic}").WithStdin("{entry.size}").In("{workdir}"))
}

func keptBeadDeclared() wf.Effect {
	t := "ledger-kept: [k{entry.seq}] {entry.id} [{entry.severity}] {entry.anchor}"
	return keptCreate(bd.IssueKey("sp:{epic}", t), "{epic}", t, "{entry.text}", "{entry.size}", "{entry.id}", "{entry.seq}")
}

// ptr is a pointer to v.
func ptr[T any](v T) *T { return &v }
