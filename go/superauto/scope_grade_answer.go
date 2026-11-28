package superauto

import (
	"encoding/json"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
)

// The scope grader's answer as a typed output (sw-tydx). Its shape reaches
// the grader as the schema the engine renders from ScopeGradeResult, never as
// prose: attributions is an object whose values are one of a closed set of
// classes. The answer is still read by the strict decoder
// (decodeScopeGradeResult: unknown fields, duplicate keys and the byte limit
// refused), and a refused answer is kept as a sentinel rather than an engine
// decode failure, so the unit's re-ask and its "ungraded" fallback are what
// they were with a raw answer.

// scopeAttributionGrammar is the closed set of attribution classes.
type scopeAttributionGrammar struct{}

var scopeAttributionClasses = []string{"direct", "indirect", "unsupported", "mixed", "unknown"}

func (scopeAttributionGrammar) Name() string { return "scope-attribution" }
func (scopeAttributionGrammar) Check(s string) error {
	return form.CheckWord(s, scopeAttributionClasses...)
}
func (scopeAttributionGrammar) Samples() []string { return []string{"direct"} }
func (scopeAttributionGrammar) Values() []string  { return scopeAttributionClasses }

// scopeGradeGrammars registers the answer's vocabularies (a package variable,
// as findingGrammars is).
var scopeGradeGrammars = func() bool {
	form.Register[scopeAttributionGrammar]()
	return true
}()

// ScopeAttribution is one item's attribution class. The schema shows its
// enum; decoding takes any string, and checkScopeGradeRow refuses a word
// outside the set, so a wrong class is a re-ask, not an engine refusal.
type ScopeAttribution string

// Schema is the attribution vocabulary's schema: its enum and example.
func (ScopeAttribution) Schema() form.Schema {
	_ = scopeGradeGrammars
	return form.Of[scopeAttributionGrammar]{}.Schema()
}

// scopeGradeUnreadable is the route an answer the strict decoder refused
// decodes to, its reason the one gap. It survives the engine's re-encoding of
// the accepted answer, so the check refuses it (re-ask) and the yield records
// the unit ungraded with that reason, as before.
const scopeGradeUnreadable = "unreadable"

// UnmarshalJSON reads the answer with the strict decoder; a refused answer
// becomes the unreadable sentinel instead of an error.
func (r *ScopeGradeResult) UnmarshalJSON(raw []byte) error {
	result, err := decodeScopeGradeResult(raw)
	if err != nil {
		*r = ScopeGradeResult{Route: scopeGradeUnreadable, Rows: []ScopeGradeRow{}, Gaps: []string{err.Error()}}
		return nil
	}
	*r = result
	return nil
}

// unreadable is the strict decoder's reason when the answer could not be read.
func (r ScopeGradeResult) unreadable() (string, bool) {
	if r.Route != scopeGradeUnreadable || len(r.Gaps) != 1 {
		return "", false
	}
	return r.Gaps[0], true
}

var _ json.Unmarshaler = (*ScopeGradeResult)(nil)
