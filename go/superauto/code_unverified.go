package superauto

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// An environment the run does not have is never a blocker (vision A1,
// spw-x5r): a task whose acceptance check needs a host or service this run
// lacks does everything else, states each such check in its `unverified`
// list and completes; its dependents proceed. The run trusts the statement
// (guidance, not containment) and carries the gap to the report's Not
// verified section as a stated limitation. Only the form is checked.

// UnverifiedPrefix opens every unverified line; the rest says what was not
// verified and why it needs a host or service this run lacks.
const UnverifiedPrefix = "not verified: no host: "

// UnverifiedPath is the launch's record of its tasks' stated limitations,
// one "<task>: not verified: no host: ..." per line, under the run records.
const UnverifiedPath = "unverified.md"

const unverifiedExample = UnverifiedPrefix + "the live terminal proof on macOS: this run has a Linux host only"

// unverifiedCheck refuses an unverified line that is not UnverifiedPrefix
// followed by what was not verified: form only, never content.
func unverifiedCheck[O any](lines func(O) []string, accepted, refused O) wf.Check[O] {
	return wf.Checkf("unverified-form", func(o O, _ wf.Ctx) error {
		for _, l := range lines(o) {
			if rest, ok := strings.CutPrefix(l, UnverifiedPrefix); !ok || strings.TrimSpace(rest) == "" {
				return fmt.Errorf("unverified line %q: each starts %q and says what was not verified and why it needs a host or service this run lacks", l, UnverifiedPrefix)
			}
		}
		return nil
	}).Accepts(accepted).Refuses(refused, `unverified line "macOS not checked": each starts "`+UnverifiedPrefix+`" and says what was not verified and why it needs a host or service this run lacks`)
}

// unverifiedOf is a task's stated limitations, its implementer's and its
// fixer's, once each.
func unverifiedOf(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		for _, u := range l {
			if !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	return out
}

// unverifiedBeads files one verify-elsewhere bead per stated limitation of a
// merged task, its implementer's and its fixer's, once each (keyed by title).
func unverifiedBeads(lists ...[]string) []wf.Effect {
	var effs []wf.Effect
	for _, l := range unverifiedOf(lists...) {
		effs = append(effs, unverifiedBead(strings.ReplaceAll(l, "{", "{ ")))
	}
	return effs
}

// unverifiedTitleMax caps a bead title's line, well under the tracker's
// 500-byte title limit with the task id in front.
const unverifiedTitleMax = 200

// unverifiedTitle is the bead title of a line: the task and the line, cut at
// unverifiedTitleMax bytes on a rune boundary with a hash of the whole line,
// so two long lines with one opening stay distinct beads. The description
// keeps the line whole.
func unverifiedTitle(line string) string {
	if len(line) <= unverifiedTitleMax {
		return "{id}: " + line
	}
	cut := line[:unverifiedTitleMax]
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return fmt.Sprintf("{id}: %s... [%x]", cut, sha256.Sum256([]byte(line)))[:len("{id}: ")+len(cut)+len("... [")+12] + "]"
}

// unverifiedBead is the verify-elsewhere bead (plan C3) of one line: no
// parent, so the run never executes it; labelled for the report's Not
// verified section.
func unverifiedBead(line string) wf.Effect {
	title := unverifiedTitle(line)
	return bd.Create(bd.IssueKey("verify-for:{epic}", title), bd.Issue{
		Title: title, Type: "task", Labels: []string{labelVerifyElsewhere, "verify-for:{epic}"}, NoInheritLabels: true,
		Description: "Task {id} completed without this check: " + line + "\n\nThe evidence is still owed from a host or service that has what this run lacked.",
	})
}
