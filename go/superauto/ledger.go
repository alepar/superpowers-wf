package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// ledgerVersion is the findings.json schema version Parse accepts. Version 2
// added the ledger-wide Seq; a version-1 file has unordered events and is
// refused (fail closed), never stamped late.
const ledgerVersion = 2

// Source is where a ledger entry was first confirmed. It is a closed enum:
// handle it with a switch, and add a value here only with a case in ownerOf.
//
// Per-task review findings have no source by design (spec Out of scope): the
// task review returns a verdict, not typed findings. A disputed fix lands as
// task-fix; whatever the task's one Fix leaves behind in the merged tree
// reaches the ledger through FinalRev (final-review); a failed task ends at
// Blocker with its blocker bead. The plan roast is the design roast
// (skipPlanRoast skips it). spw-1b4.17 carries the test.
type Source string

const (
	SourceDesignRoast Source = "design-roast"
	SourceAmendRoast  Source = "amend-roast"
	SourceCodeRoast   Source = "code-roast"
	SourceFinalReview Source = "final-review"
	SourceTaskFix     Source = "task-fix"
)

func (s Source) valid() bool {
	switch s {
	case SourceDesignRoast, SourceAmendRoast, SourceCodeRoast, SourceFinalReview, SourceTaskFix:
		return true
	}
	return false
}

// Owner is the phase that owns an entry: design or code. OwnerAll is a query
// value for OpenSet and CapEscalate (both owners); no entry carries it.
type Owner string

const (
	OwnerDesign Owner = "design"
	OwnerCode   Owner = "code"
	OwnerAll    Owner = "all"
)

// ownerOf derives an entry's Owner from its Source. An unknown Source is a
// programming error, never an empty Owner.
func ownerOf(s Source) Owner {
	switch s {
	case SourceDesignRoast, SourceAmendRoast:
		return OwnerDesign
	case SourceCodeRoast, SourceFinalReview, SourceTaskFix:
		return OwnerCode
	}
	panic(fmt.Sprintf("superauto: ledger source %q has no owner", string(s)))
}

// Status is an entry's lifecycle state, a closed enum.
type Status string

const (
	StatusOpen      Status = "open"
	StatusApplied   Status = "applied"
	StatusDeferred  Status = "deferred"
	StatusEscalated Status = "escalated"
)

func (s Status) valid() bool {
	switch s {
	case StatusOpen, StatusApplied, StatusDeferred, StatusEscalated:
		return true
	}
	return false
}

// EventKind is a history event, a closed enum.
type EventKind string

const (
	EventMerged    EventKind = "merged"
	EventEscalated EventKind = "escalated"
	EventKept      EventKind = "kept"
	EventDeferred  EventKind = "deferred"
	EventApplied   EventKind = "applied"
	EventReopened  EventKind = "reopened"
	EventHandedOff EventKind = "handed-off"
	// EventClaimed is a design fixer's claim (writers 3 and 4), EventAttempt a
	// code fix attempt or a route-back (writers 6 and 7, tagged with the site
	// key). Both are history only, never a status change: settlement decides.
	EventClaimed         EventKind = "claimed"
	EventAttempt         EventKind = "attempt"
	EventKeyAmbiguous    EventKind = "key-ambiguous"
	EventDisputeUpheld   EventKind = "dispute-upheld"
	EventDisputeUnlanded EventKind = "dispute-unlanded"
)

func (e EventKind) valid() bool {
	switch e {
	case EventMerged, EventEscalated, EventKept, EventDeferred, EventApplied, EventReopened, EventHandedOff,
		EventClaimed, EventAttempt, EventKeyAmbiguous, EventDisputeUpheld, EventDisputeUnlanded:
		return true
	}
	return false
}

// DeferClass is the class of a deferral reason, a closed enum.
type DeferClass string

const (
	DeferOutOfScope DeferClass = "out-of-scope"
	DeferSuperseded DeferClass = "superseded"
	DeferInfeasible DeferClass = "infeasible"
)

// LedgerEvent is one history entry of a ledger entry. Seq is the ledger-wide
// order (see Ledger.Seq). Site is set on attempt events and Reason records
// why a task fix attempt did not land.
type LedgerEvent struct {
	Seq       int       `json:"seq"`
	Round     int       `json:"round"`
	Source    Source    `json:"source"`
	Event     EventKind `json:"event"`
	Severity  string    `json:"severity"`
	Site      string    `json:"site,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	KeptAtCap bool      `json:"keptAtCap,omitempty"`
}

// RoundMark records that a judging round ran: one per roast round exit and per
// FinalRev exit, appended by Merge whether or not anything was confirmed.
//
// Unjudged names the entries whose group the round left with no panel verdict
// (a panel cap, a lost or budget-stopped judge, an unverified panel): the
// round is no judging round for them. A scoped round judges only the IDs
// in Reviewed.
type RoundMark struct {
	Seq      int            `json:"seq"`
	Source   Source         `json:"source"`
	Round    int            `json:"round"`
	Unjudged []string       `json:"unjudged,omitempty"`
	Scoped   bool           `json:"scoped,omitempty"`
	Reviewed []string       `json:"reviewed,omitempty"`
	Cycle    *RoastCycle    `json:"cycle,omitempty"`
	Head     string         `json:"head,omitempty"`
	Findings []RoundFinding `json:"roundFindings,omitempty"`
}

// LedgerEntry is one finding in the ledger. Mutate it only through the
// transitions in this file (Ledger.Merge, Apply, Defer, Accept, Escalate, Keep,
// Handoff, Reopen, Narrow, CapEscalate); no caller sets Status, Owner, Parked
// or History directly.
type LedgerEntry struct {
	CurrentRoastClaim string      `json:"currentRoastClaim,omitempty"`
	Obligation        *Obligation `json:"obligation,omitempty"`
	Advisory          bool        `json:"advisory,omitempty"`
	// ID is the entry's name in the run: F<n>, minted by Merge (sw-nnj7), or
	// the 12-hex content hash of an entry a ledger recorded before that.
	ID string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	// Fingerprint is the content hash (shapeID) Merge matches a re-reported
	// finding by. Agents never see it; outside the run's records (bead lines,
	// titles and keys) the entry is named by it (Ref). Empty on an entry whose
	// ID is itself that hash.
	Fingerprint string `json:"fingerprint,omitempty"`
	Severity    string `json:"severity"`
	Anchor      string `json:"anchor"`
	// Paths are the files the finding is about, as its scouts named them
	// (sw-tagk); none on an entry recorded before, or on no file.
	Paths []form.Of[form.RepoPath] `json:"paths,omitempty"`
	// Lines are the line ranges it cites in those files (sw-xjwn).
	Lines  []FindingLines `json:"lines,omitempty"`
	Text   string         `json:"text"`
	Keys   []string       `json:"keys"`
	Source Source         `json:"source"`
	Owner  Owner          `json:"owner"`
	Status Status         `json:"status"`
	Reason string         `json:"reason,omitempty"`
	// ReviewReason is the original task review input for a fixer dispute.
	ReviewReason string `json:"reviewReason,omitempty"`
	Bead         string `json:"bead,omitempty"`
	FixSHA       string `json:"fixSha,omitempty"`
	Parked       bool   `json:"parked,omitempty"`
	// Limited are a limitation's verified fix beads: the in-epic fix beads of
	// its attempts that ran to a recorded result. Its close and report-status's
	// escalation count read exactly these.
	Limited       []string              `json:"limited,omitempty"`
	Verification  *fixVerification      `json:"verification,omitempty"`
	AmendAttempts []amendAttemptReceipt `json:"amendAttempts,omitempty"`
	History       []LedgerEvent         `json:"history"`
}

// fixVerification is present from selection onward. A landed fix pins the
// key before dispatch, and its receipt can only answer that key. Settlement
// satisfies the obligation while keeping the receipt if the finding reopens.
type fixVerification struct {
	Key       FixVerificationKey      `json:"key,omitzero"`
	Receipt   *FixVerificationReceipt `json:"receipt,omitempty"`
	Satisfied bool                    `json:"satisfied,omitempty"`
}

type amendAttemptReceipt struct {
	AttemptSeq int    `json:"attemptSeq"`
	Outcome    string `json:"outcome"`
}

// Ledger is the run's typed findings ledger: an immutable value type plus
// pure transitions. It owns the shape, the identity of a finding, Merge, the
// typed dispositions and their legality, the no-downgrade rule, the narrowing
// rule, cap escalation, the per-owner open set, Parse and rendering. It does
// not observe, write files, know state names, file beads or route; callers
// (round exit edges, ledgerExit, Finish) do the I/O (ledger_io.go) and hand it
// parsed values. A new transition or rule goes here, never in a caller. A
// value is built fresh per state from the observed file and then discarded;
// every transition returns a new Ledger and leaves its input unchanged.
//
// Seq is the ledger-wide order: every history event and every RoundMark takes
// the next value, so "after" in settlement compares Seq, never round numbers
// across sources. Entry-level transitions (Apply, Escalate, ...) leave their new
// event's Seq zero; Update stamps it as the entry enters the ledger.
type Ledger struct {
	requireObligation bool
	Version           int            `json:"version"`
	Seq               int            `json:"seq"`
	Entries           []LedgerEntry  `json:"entries"`
	Rounds            []RoundMark    `json:"rounds"`
	Counts            map[string]int `json:"counts"`
	// RouteBacks counts each site's route-back visits (an exit's fix route,
	// RouteBack), independent of entry ids: a finding whose id drifts between
	// rounds still spends the site's budget (spw-1b4.34).
	RouteBacks map[string]int `json:"routeBacks,omitempty"`
	// Graces counts each site's last-round grace (main's rule 3), recorded
	// when the exit grants it, so a successor that carries the ledger never
	// grants it again: once per run chain.
	Graces map[string]int `json:"graces,omitempty"`
}

// NewLedger is the empty ledger: no finding confirmed yet.
func NewLedger() Ledger {
	return Ledger{Version: ledgerVersion, Entries: []LedgerEntry{}, Rounds: []RoundMark{}, Counts: map[string]int{}}
}

// ---------------------------------------------------------------- identity

var (
	reTagFixRegression = regexp.MustCompile(`\[fix-regression\]`)
	reTagSeverity      = regexp.MustCompile(`\[(?:blocking|should-fix|nit|minor|fyi)\]`)
	reStatusSuffix     = regexp.MustCompile(`\s*\((?:resolved|regressed|still-open|punch-listed|open)[^()]*\)\s*$`)
	reRequirementID    = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./-])([BR][0-9]+)\b`)
	// A directory element may hold dots (vendor/github.com/x, .github): the
	// anchor is the whole file location, not its first dotted element
	// (sw-tagk).
	reFileLocation = regexp.MustCompile(`(?:[\w.~-]+/)*[\w~-]+\.[A-Za-z]\w*(?::\d+)?`)
	reBaselineRow  = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./-])(B[0-9]+)\b`)
)

// normText is the identity form of a claim: lower-cased, whitespace
// collapsed, with the [fix-regression] tag, the severity label and a trailing
// parenthesised reporter status suffix stripped.
func normText(s string) string {
	s = strings.Join(strings.Fields(strings.ToLower(s)), " ")
	s = reTagFixRegression.ReplaceAllString(s, " ")
	s = reTagSeverity.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(reStatusSuffix.ReplaceAllString(s, ""))
}

// ledgerAnchor is the identity anchor of a location: the B<n>/R<n> id when it
// names one, else the first file location with its line suffix, else the
// location's first "; "-separated part, normalized as normText is.
func ledgerAnchor(location string) string {
	if m := reRequirementID.FindStringSubmatch(location); m != nil {
		return m[1]
	}
	if m := reFileLocation.FindString(location); m != "" {
		return m
	}
	first, _, _ := strings.Cut(location, "; ")
	return normText(first)
}

// shapeID hashes an anchor and a claim into a 12-hex-digit id. Severity is
// never part of it. It is called only by the per-shape id functions below.
func shapeID(location, text string) (anchor, id string) {
	anchor = ledgerAnchor(location)
	sum := sha256.Sum256([]byte(anchor + "\n" + normText(text)))
	return anchor, hex.EncodeToString(sum[:])[:12]
}

// RoastID derives an unmatched roast finding's ledger ID from its judge-stage
// Location and Claim. The reporter's text is never hashed.
func RoastID(location, claim string) string { _, id := shapeID(location, claim); return id }

// separateRoastID derives a fallback ID for a ledger collision. Its input
// domain is separate from shapeID's.
func separateRoastID(id string, salt ...string) string {
	sum := sha256.Sum256([]byte("separate roast finding\n\n" + strings.Join(append([]string{id}, salt...), "\n")))
	return hex.EncodeToString(sum[:])[:12]
}

// ReviewID is the id of a review finding: the Path and Title FindingKey uses.
func ReviewID(path, title string) string { _, id := shapeID(path, title); return id }

// DisputeID is the id of a fixer dispute.
func DisputeID(location, text string) string { _, id := shapeID(location, text); return id }

// Finding is the common input Merge takes. Build it with an adapter below;
// never fill ID or Anchor by hand.
type Finding struct {
	CurrentRoastClaim string
	Obligation        *Obligation
	Paths             []form.Of[form.RepoPath]
	Lines             []FindingLines
	ID                string
	Severity          string
	Anchor            string
	Text              string
	Keys              []string
}

func newFinding(id, anchor, severity, text string, keys ...string) Finding {
	return Finding{ID: id, Severity: severity, Anchor: anchor, Text: strings.TrimSpace(text), Keys: dedupeKeys(nil, keys)}
}

// RoastFindingInput adapts a roast finding in its judge-stage form (Location, Claim,
// panel severity). Keys holds "[SEV] <location>" for the panel severity and
// for each reporter severity of the same Location.
func RoastFindingInput(location, claim, panelSeverity string, reporterSeverities ...string) Finding {
	return roastFindingInput("", location, claim, panelSeverity, reporterSeverities...)
}

func roastFindingInput(ledgerID, location, claim, panelSeverity string, reporterSeverities ...string) Finding {
	anchor, id := shapeID(location, claim)
	if ledgerID != "" {
		id = ledgerID
	}
	loc := roastKeyLocation(location)
	keys := []string{"[" + panelSeverity + "] " + loc}
	for _, s := range reporterSeverities {
		keys = append(keys, "["+s+"] "+loc)
	}
	return newFinding(id, anchor, panelSeverity, claim, keys...)
}

// ReviewInput adapts a review finding; its Keys holds the FindingKey.
func ReviewInput(f ReviewFinding) Finding {
	anchor, id := shapeID(f.Path.String(), f.Title)
	entry := newFinding(id, anchor, string(f.Severity), f.Title, FindingKey(f.Path, f.Title))
	entry.Obligation = f.Obligation
	return entry
}

// DisputeInput adapts a fixer dispute.
func DisputeInput(location, text, severity string) Finding {
	anchor, id := shapeID(location, text)
	return newFinding(id, anchor, severity, text)
}

// NarrowingRow adapts a disposition row that narrows requirement-baseline row
// B<n> and matches no entry (see Narrow).
func NarrowingRow(baseline, text, severity string) Finding {
	anchor, id := shapeID(baseline, text)
	return newFinding(id, anchor, severity, text)
}

func dedupeKeys(have, add []string) []string {
	out := append([]string{}, have...)
	for _, k := range add {
		seen := false
		for _, h := range out {
			if h == k {
				seen = true
				break
			}
		}
		if !seen {
			out = append(out, k)
		}
	}
	return out
}

// ---------------------------------------------------------------- severity

// ledgerSeverityRank orders severities; 0 is unknown. Only Blocking and Should-fix
// findings become entries; every other severity only increments Counts.
func ledgerSeverityRank(s string) int {
	switch s {
	case "Blocking":
		return 4
	case "Should-fix":
		return 3
	case "Nit", "Minor":
		return 2
	case "FYI":
		return 1
	}
	return 0
}

func tracked(severity string) bool { return ledgerSeverityRank(severity) >= 3 }

// -------------------------------------------------------------- transitions

// ErrIllegalTransition is returned (wrapped) by a transition the entry's
// status does not allow. The entry is returned unchanged.
var ErrIllegalTransition = errors.New("illegal ledger transition")

// DeferRefusal is the typed refusal of a deferral. Narrows names the B<n>
// baseline row when the reason narrows one: the returned entry is then
// escalated with that cause. Otherwise the reason was not one of the three
// classes and the entry is returned unchanged, still open.
type DeferRefusal struct {
	Reason  string
	Narrows string
}

func (r *DeferRefusal) Error() string {
	if r.Narrows != "" {
		return fmt.Sprintf("deferral %q narrows baseline row %s", r.Reason, r.Narrows)
	}
	return fmt.Sprintf("deferral reason %q is not out-of-scope: <non-goal>, superseded: <entry id> or infeasible: <evidence>", r.Reason)
}

// ParseDeferral parses a deferral reason into its class and detail.
func ParseDeferral(reason string) (DeferClass, string, error) {
	r := strings.TrimSpace(reason)
	for _, c := range []DeferClass{DeferOutOfScope, DeferSuperseded, DeferInfeasible} {
		if rest, ok := strings.CutPrefix(r, string(c)+":"); ok {
			if detail := strings.TrimSpace(rest); detail != "" {
				return c, detail, nil
			}
		}
	}
	return "", "", &DeferRefusal{Reason: reason}
}

func clone(e LedgerEntry) LedgerEntry {
	e.Keys = append([]string{}, e.Keys...)
	e.History = append([]LedgerEvent{}, e.History...)
	e.AmendAttempts = slices.Clone(e.AmendAttempts)
	if e.Verification != nil {
		verification := *e.Verification
		if verification.Receipt != nil {
			receipt := *verification.Receipt
			verification.Receipt = &receipt
		}
		e.Verification = &verification
	}
	return e
}

// stand is the event an entry's transition records: the round and source of
// its latest history event, at the entry's current severity.
func stand(e LedgerEntry, kind EventKind) LedgerEvent {
	ev := LedgerEvent{Source: e.Source, Event: kind, Severity: e.Severity}
	if n := len(e.History); n > 0 {
		ev.Round, ev.Source = e.History[n-1].Round, e.History[n-1].Source
	}
	return ev
}

func illegal(e LedgerEntry, to string) error {
	return fmt.Errorf("%w: %s entry %s cannot %s", ErrIllegalTransition, e.Status, e.ID, to)
}

func live(e LedgerEntry) bool { return e.Status == StatusOpen || e.Status == StatusEscalated }

// Apply settles an open or escalated entry as applied, recording the fix bead
// and SHA. FixSHA is a record only; nothing tests its ancestry.
func Apply(e LedgerEntry, bead, fixSHA string) (LedgerEntry, error) {
	if !live(e) {
		return e, illegal(e, "apply")
	}
	e = clone(e)
	e.Status, e.Reason, e.Bead, e.FixSHA = StatusApplied, "", bead, fixSHA
	e.History = append(e.History, stand(e, EventApplied))
	return e, nil
}

func setDeferred(e LedgerEntry, reason string) LedgerEntry {
	e = clone(e)
	e.Status, e.Reason = StatusDeferred, reason
	e.History = append(e.History, stand(e, EventDeferred))
	return e
}

// Defer defers an open or escalated entry. The reason must parse as one of the
// three classes; any other form is a *DeferRefusal and the entry is returned
// unchanged. A reason that names a B<n> baseline row narrows it: the entry is
// returned escalated with the cause "narrows baseline row B<n>" (keeping id,
// anchor and Source), together with a *DeferRefusal whose Narrows is set.
func Defer(e LedgerEntry, reason string) (LedgerEntry, error) {
	if !live(e) {
		return e, illegal(e, "defer")
	}
	if m := reBaselineRow.FindStringSubmatch(reason); m != nil {
		esc, err := Escalate(e, "narrows baseline row "+m[1])
		if err != nil {
			return e, err
		}
		return esc, &DeferRefusal{Reason: reason, Narrows: m[1]}
	}
	c, detail, err := ParseDeferral(reason)
	if err != nil {
		return e, err
	}
	return setDeferred(e, string(c)+": "+detail), nil
}

// DeferByHuman is a human's classed deferral (FindingDecision's decide): the
// reason must parse as one of the three classes, and a reason that names a
// B<n> row is the human's own scope call, not a narrowing.
func DeferByHuman(e LedgerEntry, reason string) (LedgerEntry, error) {
	if !live(e) {
		return e, illegal(e, "defer")
	}
	c, detail, err := ParseDeferral(reason)
	if err != nil {
		return e, err
	}
	return setDeferred(e, string(c)+": "+detail), nil
}

// Accept is a human's decision to accept an open or escalated entry: it is
// deferred as "out-of-scope: human accepted <reason>".
func Accept(e LedgerEntry, reason string) (LedgerEntry, error) {
	if !live(e) {
		return e, illegal(e, "accept")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return e, &DeferRefusal{Reason: reason}
	}
	return setDeferred(e, string(DeferOutOfScope)+": human accepted "+reason), nil
}

// Escalate escalates an open or escalated entry with a cause. Escalating an
// already escalated entry records a new escalation (it needs a decision
// again, see NeedsDecision).
func Escalate(e LedgerEntry, cause string) (LedgerEntry, error) {
	if !live(e) {
		return e, illegal(e, "escalate")
	}
	e = clone(e)
	e.Status, e.Reason = StatusEscalated, cause
	e.History = append(e.History, stand(e, EventEscalated))
	return e, nil
}

// Reopen returns an applied entry to open, history kept.
func Reopen(e LedgerEntry) (LedgerEntry, error) {
	if e.Status != StatusApplied {
		return e, illegal(e, "reopen")
	}
	e = clone(e)
	e.Status, e.Reason = StatusOpen, ""
	e.History = append(e.History, stand(e, EventReopened))
	return e, nil
}

// KeepEntry keeps an escalated entry escalated (a decision), setting Parked when
// asked.
func KeepEntry(e LedgerEntry, parked bool) (LedgerEntry, error) {
	if e.Status != StatusEscalated {
		return e, illegal(e, "keep")
	}
	e = clone(e)
	e.Parked = e.Parked || parked
	kept := stand(e, EventKept)
	kept.KeptAtCap = capKeepReason(e.Reason)
	e.History = append(e.History, kept)
	return e, nil
}

func capKeepReason(reason string) bool {
	return reason == "cap reached" || strings.HasPrefix(reason, "fix budget spent (round ")
}

// Handoff records the fix bead on an open design-owned entry and moves its
// Owner to code. The entry stays open: the design open set no longer holds
// it, the code and all open sets still do.
func Handoff(e LedgerEntry, bead string) (LedgerEntry, error) {
	if e.Status != StatusOpen || e.Owner != OwnerDesign {
		return e, illegal(e, "hand off")
	}
	e = clone(e)
	e.Owner, e.Bead = OwnerCode, bead
	e.History = append(e.History, stand(e, EventHandedOff))
	return e, nil
}

// NeedsDecision is true for an escalated entry with no decision (a kept event)
// after its latest escalation.
func NeedsDecision(e LedgerEntry) bool {
	if e.Status != StatusEscalated {
		return false
	}
	for i := len(e.History) - 1; i >= 0; i-- {
		switch e.History[i].Event {
		case EventKept:
			return false
		case EventEscalated:
			return true
		}
	}
	return true
}

// ------------------------------------------------------- ledger-level moves

// index finds an entry by its ID or its fingerprint: Go code that hashed a
// finding before Merge names the entry by the hash, agents by its ID.
func (l Ledger) index(id string) int {
	for i, e := range l.Entries {
		if e.is(id) {
			return i
		}
	}
	return -1
}

// is reports whether id names the entry: its ID or its fingerprint.
func (e LedgerEntry) is(id string) bool {
	return id != "" && (e.ID == id || e.Fingerprint == id)
}

// Ref is the entry's name outside the run's own records: the fingerprint,
// which a later run's ledger cannot mint (F<n> is per run). Bead entry lines,
// titles and keys carry it until the bead data block carries {run, id}.
func (e LedgerEntry) Ref() string {
	if e.Fingerprint != "" {
		return e.Fingerprint
	}
	return e.ID
}

// canon is the ID of the entry id names (its ID or its fingerprint), or id
// when no entry has that name.
func (l Ledger) canon(id string) string {
	if i := l.index(id); i >= 0 {
		return l.Entries[i].ID
	}
	return id
}

// canonIDs is ids, each as the ID of the entry it names (canon). A round mark
// records entries by their IDs, whichever name its caller held.
func (l Ledger) canonIDs(ids []string) []string {
	if ids == nil {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = l.canon(id)
	}
	return out
}

// entryRef is the item's entry as its bead names it.
func (it topPunchItem) entryRef() string {
	if it.Ref != "" {
		return it.Ref
	}
	return it.Entry
}

// mint is the next finding ID: F<n>, one above the highest the ledger holds.
func (l Ledger) mint() string { return mintFindingID(l.Entries) }

// Entry returns the entry with the id.
func (l Ledger) Entry(id string) (LedgerEntry, bool) {
	if i := l.index(id); i >= 0 {
		return clone(l.Entries[i]), true
	}
	return LedgerEntry{}, false
}

func (l Ledger) copied() Ledger {
	out := Ledger{Version: l.Version, Seq: l.Seq, requireObligation: l.requireObligation, Entries: make([]LedgerEntry, len(l.Entries)),
		Rounds: make([]RoundMark, len(l.Rounds)), Counts: map[string]int{}}
	for i, m := range l.Rounds {
		m.Unjudged = slices.Clone(m.Unjudged)
		m.Reviewed = slices.Clone(m.Reviewed)
		m.Findings = slices.Clone(m.Findings)
		m.Cycle = cloneLedgerRoastCycle(m.Cycle)
		out.Rounds[i] = m
	}
	for i, e := range l.Entries {
		out.Entries[i] = clone(e)
	}
	for k, v := range l.Counts {
		out.Counts[k] = v
	}
	if len(l.Graces) > 0 {
		out.Graces = maps.Clone(l.Graces)
	}
	if len(l.RouteBacks) > 0 {
		out.RouteBacks = map[string]int{}
		for k, v := range l.RouteBacks {
			out.RouteBacks[k] = v
		}
	}
	if out.Version == 0 {
		out.Version = ledgerVersion
	}
	return out
}

// next takes the next ledger-wide Seq.
func (l *Ledger) next() int { l.Seq++; return l.Seq }

// put stores e at index i, stamping each new (Seq zero) history event with
// the next Seq in order.
func (l *Ledger) put(i int, e LedgerEntry) {
	e = clone(e)
	for j := range e.History {
		if e.History[j].Seq == 0 {
			e.History[j].Seq = l.next()
		}
	}
	l.Entries[i] = e
}

// Update returns the ledger with the entry (matched by ID) replaced by e, a
// result of a transition.
func (l Ledger) Update(e LedgerEntry) Ledger {
	out := l.copied()
	if i := out.index(e.ID); i >= 0 {
		out.put(i, e)
	}
	return out
}

// Merge folds one round's confirmed findings of a source into the ledger. It
// is pure and never fails. A new Blocking/Should-fix id appends an open entry;
// any other new severity only increments Counts. A known id appends a merged
// event and never a second entry; an applied entry it sees again is reopened.
// A known id at a lower severity keeps its severity and is escalated as
// "contested by <source>: <reason>" (the panel's severities are compared with
// the panel's, so a profile demotion never reads as a downgrade); a higher
// severity raises the entry's. Both rules apply in that order: an applied
// entry confirmed at a lower severity is reopened, then escalated as contested.
// The round's RoundMark is appended last, after every event of the round.
func (l Ledger) Merge(source Source, round int, confirmed []Finding) Ledger {
	out := l.copied()
	owner := ownerOf(source)
	for _, f := range confirmed {
		i := out.index(f.ID)
		if i < 0 {
			if !tracked(f.Severity) {
				out.Counts[f.Severity]++
				continue
			}
			out.Entries = append(out.Entries, LedgerEntry{
				ID: out.mint(), Fingerprint: f.ID, Severity: f.Severity, Anchor: f.Anchor, Text: f.Text, Keys: dedupeKeys(nil, f.Keys), Obligation: f.Obligation, Advisory: l.requireObligation && !f.Obligation.complete(),
				CurrentRoastClaim: f.CurrentRoastClaim, Paths: slices.Clone(f.Paths), Lines: slices.Clone(f.Lines), Source: source, Owner: owner, Status: StatusOpen,
				History: []LedgerEvent{{Seq: out.next(), Round: round, Source: source, Event: EventMerged, Severity: f.Severity}},
			})
			continue
		}
		e := out.Entries[i]
		if f.Obligation.complete() {
			e.Obligation = f.Obligation
			if f.CurrentRoastClaim != "" {
				e.CurrentRoastClaim = f.CurrentRoastClaim
			}
			e.Advisory = false
		} else if l.requireObligation && e.Obligation.complete() {
			continue
		}
		e.Keys = dedupeKeys(e.Keys, f.Keys)
		e.Paths, e.Lines = addPaths(e.Paths, f.Paths), addLines(e.Lines, f.Lines)
		e.History = append(e.History, LedgerEvent{Seq: out.next(), Round: round, Source: source, Event: EventMerged, Severity: f.Severity})
		if e.Status == StatusApplied {
			e.Status, e.Reason = StatusOpen, ""
			e.History = append(e.History, LedgerEvent{Seq: out.next(), Round: round, Source: source, Event: EventReopened, Severity: f.Severity})
		}
		switch old, now := ledgerSeverityRank(e.Severity), ledgerSeverityRank(f.Severity); {
		case now > old && e.Status == StatusDeferred && strings.HasPrefix(e.Reason, downgradedReason):
			// A finding deferred as downgraded to Nit, re-reported above its
			// severity: a real escalation is never hidden. It reopens.
			e.Severity, e.Status, e.Reason = f.Severity, StatusOpen, ""
			e.History = append(e.History, LedgerEvent{Seq: out.next(), Round: round, Source: source, Event: EventReopened, Severity: f.Severity})
		case now > old:
			// A Blocking is never a limitation (vision's readiness ruling):
			// a raised limitation is parked for its cause again.
			if isLimitation(e) {
				e.Reason, e.Limited = limitationOf(e.Reason), nil
			}
			e.Severity = f.Severity
		case now < old && live(e):
			e.Status = StatusEscalated
			e.Reason = fmt.Sprintf("contested by %s: reported %s after %s", source, f.Severity, e.Severity)
			e.History = append(e.History, LedgerEvent{Seq: out.next(), Round: round, Source: source, Event: EventEscalated, Severity: f.Severity})
		}
		out.Entries[i] = e
	}
	out.Rounds = append(out.Rounds, RoundMark{Seq: out.next(), Source: source, Round: round})
	return out
}

// downgradedReason opens the deferral DowngradeToNit records.
const downgradedReason = "superseded: downgraded to Nit"

// DowngradeToNit is vision's drift rule (2026-11-20): a live Should-fix entry
// the round re-reported at Nit or FYI (ids) counts as Nit from then on, so
// drift between the two never buys a fix round. A re-report below Should-fix
// takes no judge seat (roast policy rule 1), so it reaches the ledger only
// here: the entry is deferred as superseded by its Nit re-report. A later
// Should-fix re-report leaves it deferred (Merge reopens only applied
// entries); a Blocking re-report reopens it. Other entries are left alone.
func (l Ledger) DowngradeToNit(ids []string, source Source, round int) Ledger {
	out := l.copied()
	for i, e := range out.Entries {
		if !slices.ContainsFunc(ids, e.is) || !live(e) || e.Severity != SeverityShouldFix {
			continue
		}
		d := setDeferred(e, fmt.Sprintf("%s by the %s panel in round %d", downgradedReason, source, round))
		d.History[len(d.History)-1].Round, d.History[len(d.History)-1].Source = round, source
		out.put(i, d)
	}
	return out
}

// Narrow is the coverage gap rule (spec I4): a disposition row that names the
// B<n> baseline row as out-of-scope escalates the entry it settles, `match`
// being an id or a legacy key, with the cause "narrows baseline row B<n>",
// keeping its id, anchor and Source. A row that matches no entry is first
// merged as a new entry of the producer's own Source (code-roast, design-roast
// or amend-roast), anchored at B<n> with the row's text, then escalated the
// same way. Producers call this and carry no copy of the rule.
func Narrow(l Ledger, producer Source, round int, match, baseline string, row Finding) (Ledger, error) {
	resolved, e, r := l.Resolve(ownerOf(producer), match)
	switch r {
	case Resolved:
		esc, err := Escalate(e, "narrows baseline row "+baseline)
		if err != nil {
			return l, err
		}
		return resolved.Update(esc), nil
	case Ambiguous:
		// No entry is settled; each holder records the key-ambiguous event.
		return resolved, nil
	}
	out := l.Merge(producer, round, []Finding{row})
	e, ok := out.Entry(row.ID)
	if !ok {
		return l, fmt.Errorf("narrowing row %s has severity %q, which is not tracked", baseline, row.Severity)
	}
	esc, err := Escalate(e, "narrows baseline row "+baseline)
	if err != nil {
		return l, err
	}
	return out.Update(esc), nil
}

// CapEscalate turns the owner's open entries into "escalated: cap reached"; it
// never drops one. OwnerAll covers both owners.
func CapEscalate(l Ledger, owner Owner) Ledger {
	out := l.copied()
	for i, e := range out.Entries {
		if l.admits(e) && e.Status == StatusOpen && (owner == OwnerAll || e.Owner == owner) {
			esc, _ := Escalate(e, "cap reached")
			out.put(i, esc)
		}
	}
	return out
}

// SpentCause is the cause an entry is escalated with when its fix loop has
// run its depth schedule out at round N (fix-loop-depth §5).
func SpentCause(round int) string { return fmt.Sprintf("fix budget spent (round %d)", round) }

// EscalateSpent escalates every open entry of owner whose fix loop spent its
// depth schedule at round, with SpentCause. The exit then keeps them Parked
// and files their beads without asking anyone (spentOnly): exhaustion needs
// no decision in any mode, and report.md and the finish menu show them.
func EscalateSpent(l Ledger, owner Owner, round int) Ledger {
	return escalateSpentExcept(l, owner, round, nil)
}

// escalateSpentExcept is EscalateSpent leaving the entries keep names open.
func escalateSpentExcept(l Ledger, owner Owner, round int, keep []string) Ledger {
	out := l.copied()
	for i, e := range out.Entries {
		if l.admits(e) && e.Status == StatusOpen && (owner == OwnerAll || e.Owner == owner) && !slices.ContainsFunc(keep, e.is) {
			cause := SpentCause(round)
			esc, _ := Escalate(e, cause)
			out.put(i, esc)
		}
	}
	return out
}

// Limit documents Should-fix findings whose fixes ran and whose schedule
// is spent. Evidence is an accepted task Fix result, a fix bead that tried
// confirms ran (recorded in Limited), or a completed amend attempt receipt.
// Route-back events alone do not prove a fix ran.
func Limit(l Ledger, tried func(LedgerEntry) []string) Ledger {
	out := l.copied()
	for i, e := range out.Entries {
		if e.Status != StatusEscalated || e.Severity != "Should-fix" || !strings.HasPrefix(e.Reason, "fix budget spent (round ") {
			continue
		}
		var ran []string
		count, cause := 0, e.Reason
		switch e.Owner {
		case OwnerCode:
			ran = tried(e)
			count = len(ran)
			_, adjudicated := upheldDispute(e)
			for _, attempt := range e.History {
				if !adjudicated && attempt.Event == EventAttempt && attempt.Site == string(SourceTaskFix) && attempt.Reason != "" {
					count++
					cause = e.Reason + "; " + oneLineText(attempt.Reason)
				}
			}
		case OwnerDesign:
			for _, receipt := range e.AmendAttempts {
				if receipt.Outcome != "" && slices.ContainsFunc(e.History, func(ev LedgerEvent) bool {
					return ev.Seq == receipt.AttemptSeq && ev.Event == EventAttempt
				}) {
					count++
					cause = e.Reason + "; " + oneLineText(receipt.Outcome)
				}
			}
		}
		if count > 0 {
			e = clone(e)
			e.Reason, e.Limited = LimitationCause(count, cause), slices.Clone(ran)
			out.put(i, e)
		}
	}
	return out
}

// LimitationCause is a limitation's reason: the fix attempts the ledger
// recorded and why none landed. A limitation is listed in the report and the
// hand-off and never keeps the run from ending ready.
func LimitationCause(tried int, cause string) string {
	return fmt.Sprintf("limitation (tried %d, not landed: %s)", tried, cause)
}

// isLimitation reports whether e is a documented limitation.
func isLimitation(e LedgerEntry) bool {
	return e.Status == StatusEscalated && e.Parked && e.Severity == "Should-fix" && strings.HasPrefix(e.Reason, "limitation (")
}

// limitationOf is the cause a limitation's reason wraps: a limitation raised
// to Blocking is parked for that cause again.
func limitationOf(reason string) string {
	if m := reLimitation.FindStringSubmatch(reason); m != nil {
		return m[1]
	}
	return reason
}

var reLimitation = regexp.MustCompile(`^limitation \(tried [0-9]+, not landed: (.*)\)$`)

// anySpent reports whether any entry awaiting a decision was escalated
// because its loop's schedule was spent: such entries are parked without a
// gate (LedgerSpentKeep), and only the rest are offered to FindingDecision.
func anySpent(es []LedgerEntry) bool {
	for _, e := range es {
		if spentOnly([]LedgerEntry{e}) {
			return true
		}
	}
	return false
}

// spentOnly reports whether every entry awaiting a decision was escalated
// only because its loop's schedule was spent: such a set is kept and parked
// without a gate; any other escalation (a finding that needs a design
// decision) brings the whole set to FindingDecision.
func spentOnly(es []LedgerEntry) bool {
	for _, e := range es {
		if !strings.HasPrefix(e.Reason, "fix budget spent (round ") && !strings.HasPrefix(e.Reason, "limitation (") {
			return false
		}
	}
	return len(es) > 0
}

// Known is the I5 filter predicate: true only for a deferred entry. An applied
// entry is never known, so its re-report reaches the judges.
func (l Ledger) Known(id string) bool {
	i := l.index(id)
	return i >= 0 && l.Entries[i].Status == StatusDeferred
}

// OpenSet is the owner's open and escalated entries; OwnerAll holds both
// owners'.
func (l Ledger) OpenSet(owner Owner) []LedgerEntry {
	var out []LedgerEntry
	for _, e := range l.Entries {
		if l.admits(e) && live(e) && (owner == OwnerAll || e.Owner == owner) {
			out = append(out, clone(e))
		}
	}
	return out
}

// ------------------------------------------------------- claims and settling

// Claim records a design fixer's claimed event (writers 3 and 4) on each id
// that names an open design entry; any other id is ignored. A claim is
// history, never a status change: Settle decides.
func (l Ledger) Claim(ids []string) Ledger {
	out := l.copied()
	for _, id := range ids {
		if i := out.index(id); i >= 0 && out.Entries[i].Status == StatusOpen && out.Entries[i].Owner == OwnerDesign {
			e := clone(out.Entries[i])
			e.History = append(e.History, stand(e, EventClaimed))
			out.put(i, e)
		}
	}
	return out
}

// Attempt records one attempt event tagged with the site key on each id that
// names an open entry (writers 6 and 7); any other id is ignored.
func (l Ledger) Attempt(site string, ids []string) Ledger {
	return l.attempt(site, ids, "")
}

func (l Ledger) attempt(site string, ids []string, reason string) Ledger {
	out := l.copied()
	for _, id := range ids {
		if i := out.index(id); i >= 0 && out.Entries[i].Status == StatusOpen {
			e := clone(out.Entries[i])
			ev := stand(e, EventAttempt)
			ev.Site, ev.Reason = site, reason
			e.History = append(e.History, ev)
			out.put(i, e)
		}
	}
	return out
}

// RecordAmendAttempt marks a completed amend attempt, including a no-op.
// A route-back or an unavailable designer has no completion receipt.
func (l Ledger) RecordAmendAttempt(ids []string, site, outcome string) Ledger {
	outcome = oneLineText(outcome)
	if outcome == "" {
		return l
	}
	out := l.copied()
	for _, id := range ids {
		i := out.index(id)
		if i < 0 || out.Entries[i].Owner != OwnerDesign || !live(out.Entries[i]) {
			continue
		}
		e := out.Entries[i]
		seq := lastAttemptSeq(e, site)
		if seq != 0 && !slices.ContainsFunc(e.AmendAttempts, func(r amendAttemptReceipt) bool { return r.AttemptSeq == seq }) {
			e.AmendAttempts = append(e.AmendAttempts, amendAttemptReceipt{AttemptSeq: seq, Outcome: outcome})
			out.put(i, e)
		}
	}
	return out
}

// RouteBack is one route-back visit at the site: an attempt on each id and
// one more visit counted for the site.
func (l Ledger) RouteBack(site string, ids []string) Ledger {
	out := l.Attempt(site, ids)
	if out.RouteBacks == nil {
		out.RouteBacks = map[string]int{}
	}
	out.RouteBacks[site]++
	return out
}

// Attempts is the entry's number of attempt events at the site.
func Attempts(e LedgerEntry, site string) int {
	n := 0
	for _, ev := range e.History {
		if ev.Event == EventAttempt && ev.Site == site {
			n++
		}
	}
	return n
}

// confirmation is true for the events that confirm a finding.
func confirmation(k EventKind) bool { return k == EventMerged || k == EventReopened }

// claims is true for the events that claim an entry of the owner (spec I2
// Claims): a design entry only by a fixer's claimed event, never by the
// route-back attempt an exit records; a code entry by an attempt (its fix
// bead) or the design hand-off.
func claims(k EventKind, o Owner) bool {
	if o == OwnerDesign {
		return k == EventClaimed
	}
	return k == EventAttempt || k == EventHandedOff
}

// claimSeq is the Seq of the entry's first claim after its latest
// confirmation, or 0 when it has none: a confirmation after a claim means the
// fix did not hold.
func claimSeq(e LedgerEntry) int {
	for i := len(e.History) - 1; i >= 0; i-- {
		if confirmation(e.History[i].Event) {
			for _, ev := range e.History[i+1:] {
				if claims(ev.Event, e.Owner) {
					return ev.Seq
				}
			}
			return 0
		}
	}
	return 0
}

func needsFixVerification(e LedgerEntry) bool {
	return e.Verification != nil && !e.Verification.Satisfied
}

// RequireFixVerification records an obligation even if a selected fix
// never starts or lands. No later broad round can satisfy it.
func (l Ledger) RequireFixVerification(ids []string) Ledger {
	out := l.copied()
	for _, id := range ids {
		if i := out.index(id); i >= 0 && live(out.Entries[i]) && !needsFixVerification(out.Entries[i]) {
			out.Entries[i].Verification = &fixVerification{}
		}
	}
	return out
}

// verificationKey identifies the current attempt since the latest
// confirmation, including its claim and the tip at which it landed.
func verificationKey(e LedgerEntry, tip string) FixVerificationKey {
	key := FixVerificationKey{ID: e.ID, Tip: tip}
	for i := len(e.History) - 1; i >= 0; i-- {
		ev := e.History[i]
		if confirmation(ev.Event) {
			break
		}
		if key.ClaimSeq == 0 && claims(ev.Event, e.Owner) {
			key.ClaimSeq = ev.Seq
		}
		if key.AttemptSeq == 0 && ev.Event == EventAttempt {
			key.AttemptSeq = ev.Seq
		}
		if key.ClaimSeq != 0 && key.AttemptSeq != 0 {
			break
		}
	}
	return key
}

// BindFixVerification pins the observed landed tip for a required fix.
// Replaying the same claim and attempt retains the first captured tip.
func (l Ledger) BindFixVerification(id, tip string) (Ledger, FixVerificationKey, bool) {
	i := l.index(id)
	if i < 0 || !live(l.Entries[i]) || !needsFixVerification(l.Entries[i]) {
		return l, FixVerificationKey{}, false
	}
	e := l.Entries[i]
	key := verificationKey(e, tip)
	if !key.valid() {
		return l, FixVerificationKey{}, false
	}
	old := e.Verification.Key
	if old.valid() && old.ClaimSeq == key.ClaimSeq && old.AttemptSeq == key.AttemptSeq {
		return l, old, true
	}
	e.Verification = &fixVerification{Key: key}
	return l.Update(e), key, true
}

// RecordFixVerification retains the response to a pinned request. A complete
// response is immutable so retries and unrelated head advances cannot change it.
func (l Ledger) RecordFixVerification(receipts []FixVerificationReceipt) Ledger {
	out := l.copied()
	for _, receipt := range receipts {
		if i := out.index(receipt.ID); i >= 0 && receipt.valid() {
			e := out.Entries[i]
			v := e.Verification
			if live(e) && needsFixVerification(e) && v.Receipt == nil && v.Key == receipt.FixVerificationKey &&
				v.Key == verificationKey(e, v.Key.Tip) {
				v.Receipt = &receipt
			}
		}
	}
	return out
}

// verifiedFixTip is empty unless the current claim and attempt have a
// matching positive receipt for their frozen tip.
func verifiedFixTip(e LedgerEntry) string {
	v := e.Verification
	if v == nil || v.Receipt == nil || !v.Receipt.valid() || v.Receipt.Disposition != FixVerified ||
		v.Key != v.Receipt.FixVerificationKey || v.Key != verificationKey(e, v.Key.Tip) {
		return ""
	}
	return v.Key.Tip
}

// verificationNote supplies the current failed or missing focused review's
// evidence without changing the finding's escalation or limitation cause.
func verificationNote(e LedgerEntry) string {
	v := e.Verification
	if !needsFixVerification(e) || !v.Key.valid() || v.Key != verificationKey(e, v.Key.Tip) {
		return ""
	}
	if v.Receipt == nil || v.Key != v.Receipt.FixVerificationKey || !v.Receipt.valid() {
		return " (focused verification returned no matching receipt)"
	}
	if v.Receipt.Disposition != FixVerified {
		return " (focused verification: " + oneLineText(v.Receipt.Evidence) + ")"
	}
	return ""
}

// judges is true when a round of the source judges entries of the owner:
// design-roast and amend-roast rounds judge design entries, code-roast rounds
// and FinalRev code entries. A task-fix merge is no judging round.
func judges(s Source, o Owner) bool {
	switch s {
	case SourceDesignRoast, SourceAmendRoast:
		return o == OwnerDesign
	case SourceCodeRoast, SourceFinalReview:
		return o == OwnerCode
	}
	return false
}

// Landing is the caller's observation of whether an entry's change landed
// (spec I2 condition 1): the bead whose `entry: <id>` line names it closed
// merged with FixSHA the integration tip (code), or the amend's changed set
// holding its anchor or a following full-spec round with FixSHA HEAD (design).
// ok false leaves the entry open.
type Landing func(e LedgerEntry) (bead, fixSHA string, ok bool)

// Settle is the only path to applied (spec I2). A live entry of the owner
// (OwnerAll: both) becomes applied when it was claimed after its latest
// confirmation, its change landed, and either a judging round followed the
// claim or it has the positive receipt its fix required.
func (l Ledger) Settle(owner Owner, landed Landing) Ledger {
	out := l.copied()
	for i, e := range out.Entries {
		if !live(e) || (owner != OwnerAll && e.Owner != owner) {
			continue
		}
		c := claimSeq(e)
		if c == 0 {
			continue
		}
		tip := verifiedFixTip(e)
		if needsFixVerification(e) {
			if tip == "" {
				continue
			}
		} else if !out.judgedAfter(e, c) {
			continue
		}
		bead, sha, ok := landed(clone(e))
		if !ok {
			continue
		}
		if bead == "" {
			bead = e.Bead
		}
		if needsFixVerification(e) {
			sha = tip
		}
		applied, err := Apply(e, bead, sha)
		if err == nil {
			if needsFixVerification(applied) {
				applied.Verification.Satisfied = true
			}
			out.put(i, applied)
		}
	}
	return out
}

// judgedAfter is true when a judging round of the entry's owner, one that
// did not leave the entry unjudged, has a RoundMark after seq.
func (l Ledger) judgedAfter(e LedgerEntry, seq int) bool {
	for _, m := range l.Rounds {
		if m.Seq > seq && judges(m.Source, e.Owner) && !slices.ContainsFunc(m.Unjudged, e.is) &&
			(!m.Scoped || slices.ContainsFunc(m.Reviewed, e.is)) {
			return true
		}
	}
	return false
}

func cloneLedgerRoastCycle(cycle *RoastCycle) *RoastCycle {
	if cycle == nil {
		return nil
	}
	out := *cycle
	out.Fixes = slices.Clone(cycle.Fixes)
	out.Reviewed = slices.Clone(cycle.Reviewed)
	out.Sections = maps.Clone(cycle.Sections)
	for path, headings := range out.Sections {
		out.Sections[path] = slices.Clone(headings)
	}
	return &out
}

// WithRoastRound records the immutable round context and the current
// confirmations on the latest mark.
func (l Ledger) WithRoastRound(cycle *RoastCycle, head string, findings []RoundFinding, scoped bool, reviewed []string) Ledger {
	out := l.copied()
	if n := len(out.Rounds); n > 0 {
		m := &out.Rounds[n-1]
		m.Cycle, m.Head = cloneLedgerRoastCycle(cycle), head
		m.Findings = slices.Clone(findings)
		for i := range m.Findings {
			m.Findings[i].ID = l.canon(m.Findings[i].ID)
		}
		m.Scoped, m.Reviewed = scoped, l.canonIDs(reviewed)
	}
	return out
}

// WithScopedReview limits the latest mark to a named set, including an
// empty set when the round's reviewer attested no IDs.
func (l Ledger) WithScopedReview(ids []string) Ledger {
	out := l.copied()
	if n := len(out.Rounds); n > 0 {
		out.Rounds[n-1].Scoped, out.Rounds[n-1].Reviewed = true, l.canonIDs(ids)
	}
	return out
}

// WithUnjudged records on the ledger's latest RoundMark the ids the round
// left unjudged.
func (l Ledger) WithUnjudged(ids []string) Ledger {
	out := l.copied()
	if n := len(out.Rounds); n > 0 && len(ids) > 0 {
		out.Rounds[n-1].Unjudged = append(slices.Clone(out.Rounds[n-1].Unjudged), l.canonIDs(ids)...)
	}
	return out
}

// WithBead records the bead the epic holds for an entry (its `entry: <id>`
// line), which an exit adopts at a visit: an effect's result is not in bind
// scope, so a filed bead is found by its line at the next visit. It records
// no event.
func (l Ledger) WithBead(id, bead string) Ledger {
	out := l.copied()
	if i := out.index(id); i >= 0 && bead != "" {
		out.Entries[i].Bead = bead
	}
	return out
}

// ---------------------------------------------------------------- work set

// Work is one exit visit's split of the owner's entries (spec I3): Decide holds
// every undecided escalation (the entries at the budget, just escalated, among
// them), RouteBack the open entries still under the site's budget.
type Work struct {
	Decide    []LedgerEntry
	RouteBack []LedgerEntry
}

// WorkSet splits the owner's entries for a visit to the site with the budget:
// an open entry with fewer attempts at the site than the budget routes back; an
// open entry at the budget becomes "escalated: cap reached" (never dropped) and
// joins the undecided escalations. Budget 0 is escalate-only (Finish). Once
// the site's route-back visits reach the budget, every open entry is at it,
// whatever its own attempts.
func (l Ledger) WorkSet(owner Owner, site string, budget int) (Ledger, Work) {
	out := l.copied()
	var w Work
	spent := budget > 0 // a fix loop whose budget ran out, not Finish's escalate-only call
	if out.RouteBacks[site] >= budget {
		budget = 0
	}
	for i, e := range out.Entries {
		if !l.admits(e) || (owner != OwnerAll && e.Owner != owner) {
			continue
		}
		switch {
		case e.Status == StatusOpen && Attempts(e, site) < budget:
			w.RouteBack = append(w.RouteBack, clone(e))
		case e.Status == StatusOpen && spent && lateFinalReview(e, site):
			// A code finding the final review raised after the fix budget was
			// spent needs no decision, only the pass the budget did not give it:
			// parked with its cause, shown in report.md and at the finish menu,
			// where the person can choose another pass (fix-loop-depth §5).
			esc, _ := Escalate(e, fmt.Sprintf("found by the final review after the fix budget was spent (round %d)", firstRound(e)))
			kept, _ := KeepEntry(esc, true)
			out.put(i, kept)
		case e.Status == StatusOpen:
			esc, _ := Escalate(e, "cap reached")
			out.put(i, esc)
			w.Decide = append(w.Decide, clone(out.Entries[i]))
		case NeedsDecision(e):
			w.Decide = append(w.Decide, clone(e))
		}
	}
	return out, w
}

// WorkItems renders entries as a fixer's work items: "<id> [SEV] <anchor>"
// followed by the entry's full Text, indented, one blank line between items.
func WorkItems(entries []LedgerEntry) string {
	var b strings.Builder
	for i, e := range entries {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s [%s] %s\n", e.ID, e.Severity, e.Anchor)
		for _, line := range strings.Split(strings.TrimSpace(e.Text), "\n") {
			b.WriteString("  " + line + "\n")
		}

		if isFixerDispute(e) || e.Status == StatusOpen && e.Reason != "" {
			fmt.Fprintf(&b, "  %s\n", strings.Join(strings.Fields(e.Reason), " "))
		}
		if isFixerDispute(e) && e.ReviewReason != "" {
			b.WriteString("  Original task review:\n")
			for _, line := range strings.Split(e.ReviewReason, "\n") {
				fmt.Fprintf(&b, "    %s\n", line)
			}
		}
	}
	return b.String()
}

// Resolution is Resolve's outcome.
type Resolution int

const (
	Unmatched Resolution = iota
	Resolved
	Ambiguous
)

// Resolve settles a disposition row to an entry: by id when one matches, else
// by a legacy key exactly one entry of the owner (OwnerAll: any) holds. A key
// several entries hold settles none of them: each gains a key-ambiguous event
// in the returned ledger, and the result is Ambiguous.
func (l Ledger) Resolve(owner Owner, idOrKey string) (Ledger, LedgerEntry, Resolution) {
	if e, ok := l.Entry(idOrKey); ok {
		return l, e, Resolved
	}
	var holders []int
	for i, e := range l.Entries {
		if owner != OwnerAll && e.Owner != owner {
			continue
		}
		for _, k := range e.Keys {
			if k == idOrKey {
				holders = append(holders, i)
				break
			}
		}
	}
	switch len(holders) {
	case 0:
		return l, LedgerEntry{}, Unmatched
	case 1:
		return l, clone(l.Entries[holders[0]]), Resolved
	}
	out := l.copied()
	for _, i := range holders {
		e := clone(out.Entries[i])
		e.History = append(e.History, stand(e, EventKeyAmbiguous))
		out.put(i, e)
	}
	return out, LedgerEntry{}, Ambiguous
}

// ---------------------------------------------------------- Parse and render

// Parse reads findings.json. Empty input (a missing file) is the empty ledger;
// malformed input is an error, so the caller fails closed instead of reading a
// corrupt ledger as empty.
func Parse(s string) (Ledger, error) {
	if strings.TrimSpace(s) == "" {
		return NewLedger(), nil
	}
	var l Ledger
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		return Ledger{}, fmt.Errorf("findings ledger unreadable: %w", err)
	}
	if l.Version != ledgerVersion {
		return Ledger{}, fmt.Errorf("findings ledger unreadable: version %d, want %d", l.Version, ledgerVersion)
	}
	for _, m := range l.Rounds {
		if !m.Source.valid() {
			return Ledger{}, fmt.Errorf("findings ledger unreadable: a round mark has source %q", m.Source)
		}
	}
	for _, e := range l.Entries {
		if e.ID == "" || !e.Source.valid() || !e.Status.valid() || (e.Owner != OwnerDesign && e.Owner != OwnerCode) {
			return Ledger{}, fmt.Errorf("findings ledger unreadable: entry %q has an unknown id, source, owner or status", e.ID)
		}
		for _, ev := range e.History {
			if !ev.Event.valid() || !ev.Source.valid() {
				return Ledger{}, fmt.Errorf("findings ledger unreadable: entry %s has an unknown history event", e.ID)
			}
		}
	}
	return l.copied(), nil
}

// Render is the findings.json content.
func (l Ledger) Render() string {
	b, err := json.MarshalIndent(l.copied(), "", "  ")
	if err != nil {
		panic(err) // a Ledger of plain strings and ints always marshals
	}
	return string(b) + "\n"
}

// oneLineText folds s to one line for a plain-text ledger line; the report
// escapes the joined line for Markdown (mdItem).
func oneLineText(s string) string { return strings.Join(strings.Fields(s), " ") }

// OpenFindings returns "<id> [SEV] <anchor>" for each open or escalated
// Blocking/Should-fix entry. RootPendingLine and RootAcceptance pass its
// result in (replacing the openLedgerFindings stub in rootgate.go), so ready is
// false while any is present.
func (l Ledger) OpenFindings() []string {
	var out []string
	for _, e := range l.Entries {
		if l.admits(e) && live(e) && tracked(e.Severity) {
			out = append(out, fmt.Sprintf("%s [%s] %s", e.ID, e.Severity, e.Anchor))
		}
	}
	return out
}

// RenderOpenIssues is the report's Open issues lines: every open or escalated
// entry, with its cause when escalated.
func RenderOpenIssues(l Ledger) []string {
	var out []string
	for _, e := range l.Entries {
		if !live(e) {
			continue
		}
		line := fmt.Sprintf("%s [%s] %s: %s", e.ID, e.Severity, e.Anchor, oneLineText(e.Text))
		if e.Status == StatusEscalated {
			line += " (escalated: " + e.Reason + ")"
		}
		if e.Advisory {
			line += " (advisory)"
		}
		out = append(out, line+verificationNote(e))
	}
	return out
}

// RenderNeedsDecision is the report's Needs your decision lines: parked
// escalations.
func RenderNeedsDecision(l Ledger) []string {
	var out []string
	for _, e := range l.Entries {
		if e.Status == StatusEscalated && e.Parked && !isLimitation(e) {
			// A finding parked because its loop's schedule ran out was never
			// escalated for a decision: it says so.
			verb := "escalated"
			if spentOnly([]LedgerEntry{e}) {
				verb = "parked"
			}
			out = append(out, fmt.Sprintf("%s [%s] %s: %s (%s: %s)%s", e.ID, e.Severity, e.Anchor, oneLineText(e.Text), verb, e.Reason, verificationNote(e)))
		}
	}
	return out
}

// RenderLimitations is the report's Limitations lines: Should-fix findings
// whose fix was tried through its schedule and never landed (vision's
// readiness ruling), each with its attempts and cause. They never keep the
// run from ending ready.
func RenderLimitations(l Ledger) []string {
	var out []string
	for _, e := range l.Entries {
		if isLimitation(e) {
			why := strings.TrimSuffix(strings.TrimPrefix(e.Reason, "limitation ("), ")")
			out = append(out, fmt.Sprintf("%s [%s] %s: %s (%s)%s", e.ID, e.Severity, e.Anchor, oneLineText(e.Text), why, verificationNote(e)))
		}
	}
	return out
}

// RenderDeferred is the report's deferred-with-reason lines, each field
// folded to one line before the join (the report escapes the whole line).
func RenderDeferred(l Ledger) []string {
	var out []string
	for _, e := range l.Entries {
		if e.Status == StatusDeferred {
			out = append(out, fmt.Sprintf("%s [%s] %s: deferred: %s", e.ID, e.Severity, oneLineText(e.Anchor), oneLineText(e.Reason)))
		}
	}
	return out
}

// lastRoundGrace grants the exit one extra route-back, once per run chain.
// A newly raised Should-fix triggers it, and every open code Should-fix
// that has never been attempted shares that round.
func lastRoundGrace(l Ledger, site string) []string {
	if l.Graces[site] > 0 || len(lastRoundShouldFix(l)) == 0 {
		return nil
	}
	var ids []string
	for _, e := range l.Entries {
		if unattemptedCodeShouldFix(e) {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func unattemptedCodeShouldFix(e LedgerEntry) bool {
	return e.Owner == OwnerCode && e.Status == StatusOpen && e.Severity == SeverityShouldFix &&
		!slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventAttempt })
}

// WithGrace records that the site's last-round grace was granted.
func (l Ledger) WithGrace(site string) Ledger {
	out := l.copied()
	if out.Graces == nil {
		out.Graces = map[string]int{}
	}
	out.Graces[site]++
	return out
}

// codeRoundEnds is each code-roast round's last RoundMark, in
// order: one window per round, not per mark, since a round can leave more
// than one (a narrowing row's Merge adds one).
func codeRoundEnds(l Ledger) []RoundMark {
	var ends []RoundMark
	for _, m := range l.Rounds {
		if m.Source != SourceCodeRoast {
			continue
		}
		if len(ends) > 0 && m.Round == ends[len(ends)-1].Round {
			ends[len(ends)-1] = m
			continue
		}
		ends = append(ends, m)
	}
	return ends
}

// lastRoundShouldFix are the code ledger's open Should-fix entries the latest
// code-roast round raised first (their first merge after the round before's
// RoundMark) and no fix has attempted: main's rule (3), with vision's (a),
// gives them one extra fix round when the loop exits on that round.
func lastRoundShouldFix(l Ledger) []string {
	marks := codeRoundEnds(l)
	if len(marks) == 0 {
		return nil
	}
	lo, hi := 0, marks[len(marks)-1].Seq
	if len(marks) > 1 {
		lo = marks[len(marks)-2].Seq
	}
	var out []string
	for _, e := range l.Entries {
		if !unattemptedCodeShouldFix(e) || len(e.History) == 0 {
			continue
		}
		if first := e.History[0]; first.Event == EventMerged && first.Source == SourceCodeRoast && first.Seq > lo && first.Seq <= hi {
			out = append(out, e.ID)
		}
	}
	return out
}

// shouldFixRound identifies the first Blocking-free code-roast round while
// it is current and reports whether the grant has been used on subsequent
// Blocking-free rounds (vision's rule, 2026-11-20, after r3-terra). A round
// raised a Blocking when, between the previous round's last code-roast
// RoundMark and its own last, a code-roast or final-review event merged or
// reopened one; a Blocking
// a later round or a final review raises keeps the loop going while the
// schedule allows. The loop then proceeds as with a spent schedule: open
// Should-fix findings take the limitation path.
func shouldFixRound(l Ledger) (grantedRound int, used bool) {
	marks := codeRoundEnds(l)
	if len(marks) == 0 {
		return 0, false
	}
	raised := func(lo, hi int) bool {
		for _, e := range l.Entries {
			if !l.admits(e) {
				continue
			}
			for _, ev := range e.History {
				if ev.Seq > lo && ev.Seq <= hi && (ev.Event == EventMerged || ev.Event == EventReopened) &&
					ev.Severity == SeverityBlocking && (ev.Source == SourceCodeRoast || ev.Source == SourceFinalReview) {
					return true
				}
			}
		}
		return false
	}
	free := func(i int) bool {
		lo := 0
		if i > 0 {
			lo = marks[i-1].Seq
		}
		return !raised(lo, marks[i].Seq)
	}
	n := len(marks) - 1
	if !free(n) {
		return 0, false
	}
	// Every live code Blocking holds the loop, an escalated one whose fix has
	// not landed included; one parked on its own disposition does not.
	for _, e := range l.Entries {
		if l.admits(e) && e.Owner == OwnerCode && e.Severity == SeverityBlocking && live(e) && !e.Parked {
			return 0, false
		}
	}
	for i := range n {
		if free(i) {
			return 0, true
		}
	}
	return marks[n].Round, false
}

func shouldFixRoundUsed(l Ledger) bool {
	_, used := shouldFixRound(l)
	return used
}

// openFinalReviewEntries are the code ledger's open Blocking and Should-fix
// findings of a final review, in ledger order: confirmed findings for the
// code fix loop whether or not a roast re-found them.
func openFinalReviewEntries(l Ledger) []LedgerEntry {
	var out []LedgerEntry
	for _, e := range l.Entries {
		if l.admits(e) && finalReviewConfirmed(e) && e.Owner == OwnerCode && e.Status == StatusOpen &&
			(e.Severity == SeverityBlocking || e.Severity == SeverityShouldFix) {
			out = append(out, e)
		}
	}
	return out
}

// lateFinalReview is a code-owned final-review finding never attempted at
// site: the final review raised it after the site's fix budget was spent.
func lateFinalReview(e LedgerEntry, site string) bool {
	return e.Owner == OwnerCode && finalReviewConfirmed(e) && Attempts(e, site) == 0
}

// finalReviewConfirmed is true when a final review confirmed the entry:
// merged or re-reported it, whichever source first reported it (a roast's
// finding the final review confirms again records that only in History).
func finalReviewConfirmed(e LedgerEntry) bool {
	if e.Source == SourceFinalReview {
		return true
	}
	return slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Source == SourceFinalReview && confirmation(ev.Event) })
}

// firstRound is the round an entry was first merged in.
func firstRound(e LedgerEntry) int {
	if len(e.History) == 0 {
		return 0
	}
	return e.History[0].Round
}
