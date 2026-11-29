package superauto

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Finding identity (sw-nnj7). A finding is named by an ID minted when it is
// recorded, never by its location, title or claim, and a reference to it is
// checked by membership in the recorded set:
//
//   - finding-id: the ledger's F<n>, minted by Merge, per run (a successor
//     carries the ledger). An entry recorded before sw-nnj7 keeps its 12-hex
//     content hash as its ID, which still resolves.
//   - round-item: r<round>.<n>, the n-th confirmed finding of a code roast
//     round, minted when Go records the round's list (Nit and FYI findings
//     have no ledger entry). The scope filter and the step-back name findings
//     by it alone.
//   - item-id: an open amendment item (a finding ID or a requirement-conflict
//     ID); an amend record's covers: is a comma-separated list of them, read
//     by parseItemIDList here and by amend-check's tokenizer, both tested
//     against testdata/item-id-lists.json.
//
// The [SEV] <location> keys entries still hold are display text: nothing an
// agent returns is matched against them.

// findingGrammars registers the grammars. It is a package variable, not an
// init, because package variables (example ledgers among them) mint IDs
// before any init runs; every reader below names it, so it is initialized
// first.
var findingGrammars = func() bool {
	form.Register[findingIDGrammar]()
	form.Register[mintedFindingGrammar]()
	form.Register[roundItemGrammar]()
	form.Register[itemIDGrammar]()
	return true
}()

// findingIDGrammar is a ledger entry's ID: F<n>, or a legacy 12-hex ID.
type findingIDGrammar struct{}

func (findingIDGrammar) Name() string { return "finding-id" }
func (findingIDGrammar) Check(s string) error {
	if form.CheckMinted('F', s) == nil || isLegacyFindingID(s) {
		return nil
	}
	return fmt.Errorf("%w: want F<n>", form.ErrNotMinted)
}
func (findingIDGrammar) Samples() []string { return []string{"F1", "F42", "0123456789ab"} }
func (findingIDGrammar) Pattern() string   { return findingIDPattern }

// findingIDPattern is findingIDGrammar's pattern. A struct tag cannot name a
// constant: TestNoAgentOutputEchoesAProseKey pins the ledgerId tag to it.
const findingIDPattern = `^(F[1-9][0-9]*|[0-9a-f]{12})$`

func isLegacyFindingID(s string) bool {
	if len(s) != 12 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// FindingID is a finding's ID as an agent returns it.
type FindingID = form.Of[findingIDGrammar]

// mintFindingID is the next F<n> over the ledger's recorded IDs.
func mintFindingID(entries []LedgerEntry) string {
	_ = findingGrammars
	var recorded []form.Of[mintedFindingGrammar]
	for _, e := range entries {
		if v, err := form.Parse[mintedFindingGrammar](e.ID); err == nil {
			recorded = append(recorded, v)
		}
	}
	return form.Mint(recorded).String()
}

// mintedFindingGrammar is the minted half of finding-id, for form.Mint.
type mintedFindingGrammar struct{}

func (mintedFindingGrammar) Name() string         { return "minted-finding-id" }
func (mintedFindingGrammar) Check(s string) error { return form.CheckMinted('F', s) }
func (mintedFindingGrammar) Samples() []string    { return []string{"F1", "F42"} }
func (mintedFindingGrammar) Pattern() string      { return form.MintedPattern('F') }
func (mintedFindingGrammar) Prefix() byte         { return 'F' }

// roundItemGrammar is r<round>.<n>: round and n positive, no leading zero.
type roundItemGrammar struct{}

func (roundItemGrammar) Name() string { return "round-item" }
func (roundItemGrammar) Check(s string) error {
	if _, _, ok := scanRoundItem(s); !ok {
		return errors.New("not a round item id: want r<round>.<n>")
	}
	return nil
}
func (roundItemGrammar) Samples() []string { return []string{"r1.1", "r3.12"} }
func (roundItemGrammar) Pattern() string   { return roundItemPattern }

const roundItemPattern = `^r[1-9][0-9]*\.[1-9][0-9]*$`

// RoundItemID is a round's confirmed finding as the scope filter and the
// step-back name it: a round-item value (form) shown to agents with its
// pattern. Decoding is tolerant so that a journal recorded before sw-nnj7
// (cluster members and dissolves written as "rN [SEV] <location>" keys)
// still folds on resume: text the grammar refuses decodes to an ID that
// names no finding and keeps the text (Legacy), and checkRoundRefs refuses
// it at submission, naming the round's IDs. A malformed reference is never
// accepted and never mapped.
type RoundItemID struct {
	v      form.Of[roundItemGrammar]
	legacy string
}

// Schema is the round-item grammar's schema: pattern and example.
func (id RoundItemID) Schema() form.Schema { return id.v.Schema() }

// String is the ID as written, or a legacy reference's text.
func (id RoundItemID) String() string {
	if id.v.IsZero() {
		return id.legacy
	}
	return id.v.String()
}

// IsZero reports no ID: absent, or a legacy reference.
func (id RoundItemID) IsZero() bool { return id.v.IsZero() }

// Legacy is the text of a reference the grammar refused, "" for an ID.
func (id RoundItemID) Legacy() string { return id.legacy }

func (id RoundItemID) MarshalText() ([]byte, error) {
	if id.v.IsZero() && id.legacy != "" {
		return []byte(id.legacy), nil
	}
	return id.v.MarshalText()
}

func (id *RoundItemID) UnmarshalText(text []byte) error {
	var v form.Of[roundItemGrammar]
	if err := v.UnmarshalText(text); err != nil {
		*id = RoundItemID{legacy: string(text)}
		return nil
	}
	*id = RoundItemID{v: v}
	return nil
}

// scanRoundItem reads r<round>.<n> in one pass: a counter, the one '.', a
// counter. It is the grammar's only reader.
func scanRoundItem(s string) (round, n int, ok bool) {
	if len(s) < 4 || s[0] != 'r' {
		return 0, 0, false
	}
	counter := func(i int) (int, int, bool) {
		j := i
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j == i || s[i] == '0' {
			return 0, i, false
		}
		v, err := strconv.Atoi(s[i:j])
		return v, j, err == nil
	}
	round, i, ok := counter(1)
	if !ok || i >= len(s) || s[i] != '.' {
		return 0, 0, false
	}
	n, j, ok := counter(i + 1)
	if !ok || j != len(s) {
		return 0, 0, false
	}
	return round, n, true
}

// roundItem is the ID of round's n-th listed finding.
func roundItem(round, n int) RoundItemID {
	_ = findingGrammars
	return RoundItemID{v: form.MustParse[roundItemGrammar]("r" + strconv.Itoa(round) + "." + strconv.Itoa(n))}
}

// itemIDGrammar is an open amendment item's ID.
type itemIDGrammar struct{}

func (itemIDGrammar) Name() string { return "amend-item-id" }
func (itemIDGrammar) Check(s string) error {
	if s == "" || !isItemIDByte(s[0], true) {
		return errors.New("not an item id")
	}
	for i := 1; i < len(s); i++ {
		if !isItemIDByte(s[i], false) {
			return errors.New("not an item id")
		}
	}
	return nil
}
func (itemIDGrammar) Samples() []string { return []string{"F1", "0123456789ab", "conflict-1"} }
func (itemIDGrammar) Pattern() string   { return `^[A-Za-z0-9][A-Za-z0-9._:-]*$` }

func isItemIDByte(c byte, first bool) bool {
	alnum := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
	return alnum || !first && (c == '.' || c == '_' || c == ':' || c == '-')
}

// parseItemIDList reads a comma-separated list of item IDs, the one list of
// IDs a line still carries (an amend record's covers:, until the record is
// JSON). Spaces around a token are allowed. An empty list is none; an empty or
// malformed token is an error, never dropped and never read as a key.
func parseItemIDList(s string) ([]string, error) {
	_ = findingGrammars
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []string
	for _, tok := range strings.Split(s, ",") {
		id := strings.Trim(tok, " ") // spaces only: a tab or newline is malformed
		if _, err := form.Parse[itemIDGrammar](id); err != nil {
			return nil, fmt.Errorf("covers: %q is not an item id: name items by their id", tok)
		}
		out = append(out, id)
	}
	return out, nil
}

// roundListItem is one confirmed finding of a roast round as Go recorded the
// round's list: its round item ID and its display key.
type roundListItem struct {
	ID  RoundItemID `json:"id"`
	Key string      `json:"key"`
}

// roundList numbers a round's confirmed findings in report order. It runs
// once, when Go records the round's list (the keys compute); a later read
// resolves an ID by membership in that recorded list, never by renumbering.
func roundList(round int, rep RoastReportResult) []roundListItem {
	keys := roastKeys(rep)
	out := make([]roundListItem, len(keys))
	for i, k := range keys {
		out[i] = roundListItem{ID: roundItem(round, i+1), Key: k}
	}
	return out
}

// roundListText is the round's list as the step-back and the scope filter
// read it: one `<id> <key>` line per finding. Display only: nothing parses it.
func roundListText(items []roundListItem) string {
	var b strings.Builder
	for _, it := range items {
		b.WriteString(it.ID.String() + " " + it.Key + "\n")
	}
	return b.String()
}

// roundListIDs is the list's IDs, for a refusal that names the valid ones.
func roundListIDs(items []roundListItem) string {
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID.String())
	}
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, ", ")
}

// roundListKey is the key of the item id names in the recorded list.
func roundListKey(items []roundListItem, id RoundItemID) (string, bool) {
	for _, it := range items {
		if it.ID == id {
			return it.Key, true
		}
	}
	return "", false
}

// checkRoundRefs refuses a reference that is not a round item ID (a prose
// key or an F<n>: a form fault) or that the recorded list does not hold,
// naming the list's IDs either way.
func checkRoundRefs(field string, ids []RoundItemID, items []roundListItem) error {
	for _, id := range ids {
		if id.IsZero() {
			return fmt.Errorf("%s: %q is not a round item id (r<round>.<n>); name findings by the round's ids (%s)", field, id.Legacy(), roundListIDs(items))
		}
		if _, ok := roundListKey(items, id); !ok {
			return fmt.Errorf("%s: %s is not a finding of this round; name findings by the round's ids (%s)", field, id, roundListIDs(items))
		}
	}
	return nil
}

// roundIDsCheck is a submission check holding an agent's round item IDs to
// the round's list as the keys compute recorded it. accept names r1.1 and
// refuse names r1.2 against an example list holding r1.1 alone.
func roundIDsCheck[O any, S any](keys *wf.Compute[S, topKeysOut], check func(O, []roundListItem) error, accept, refuse O, refusal string) wf.Check[O] {
	_ = findingGrammars
	list := wf.ExampleComputedOf(keys, topKeysOut{Readable: true, Items: []roundListItem{{ID: roundItem(1, 1), Key: "[Nit] a.go:1"}}})
	return wf.Checkf("round-item-ids", func(o O, c wf.Ctx) error {
		return check(o, wf.ComputedOf(c, keys).Items)
	}).Accepts(accept, list).Refuses(refuse, refusal, list)
}

// The examples the round-item-ids checks declare.
func stepBackIDsCheck[S any](keys *wf.Compute[S, topKeysOut]) wf.Check[StepBackResult] {
	sb := func(id RoundItemID) StepBackResult {
		return StepBackResult{Decision: "local", Triggers: []StepBackTrigger{}, Summary: "s", Target: "the current design", Pattern: "none",
			Clusters: []StepBackCluster{{ID: "c1", Members: []RoundItemID{id}, Rule: "r"}}}
	}
	return roundIDsCheck(keys, checkStepBackRefs, sb(roundItem(1, 1)), sb(roundItem(1, 2)),
		"cluster 0 members: r1.2 is not a finding of this round; name findings by the round's ids (r1.1)")
}

func scopeFilterIDsCheck[S any](keys *wf.Compute[S, topKeysOut]) wf.Check[ScopeFilterResult] {
	f := func(id RoundItemID) ScopeFilterResult {
		return ScopeFilterResult{Findings: []ScopeFilterEntry{{ID: id, Disposition: "in-scope", Reason: "goal-named"}}}
	}
	return roundIDsCheck(keys, checkScopeFilterRefs, f(roundItem(1, 1)), f(roundItem(1, 2)),
		"finding 0: r1.2 is not a finding of this round; name findings by the round's ids (r1.1)")
}
