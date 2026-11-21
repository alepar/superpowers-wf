package superauto

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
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
			if n := normaliseUnverified(u); n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// normaliseUnverified is a reported line as its follow-up is keyed: trimmed,
// whitespace collapsed, trailing punctuation stripped (r4-terra filed
// r1x-7hr and r1x-6tv for one check, with and without a full stop). It is
// idempotent, and a line that is already normal is unchanged, so a bead
// filed from one keeps its key.
func normaliseUnverified(line string) string {
	return strings.TrimRight(strings.Join(strings.Fields(line), " "), " .,;:!?")
}

// unverifiedBeads files one verify-elsewhere bead per stated limitation of a
// merged task, its implementer's and its fixer's, once each (keyed by title).
func unverifiedBeads(lists ...[]string) []wf.Effect {
	var effs []wf.Effect
	for _, l := range unverifiedOf(lists...) {
		effs = append(effs, unverifiedBead(l))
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
	title, input := unverifiedFilingText(line)
	return shell.Effect(wf.KeyWith("verify-elsewhere", wf.Template("{epic}"), title),
		shell.RunWith("bash", "-c", unverifiedCreateScript, "unverified-create", wf.Template("{epic}"), wf.Template("{id}")).
			WithStdinTemplate(input).InTemplate(wf.Template("{integrationWorktree}")))
}

func unverifiedFilingText(line string) (title, input wf.Text) {
	title = wf.TextOf(wf.Template("{id}"), strings.TrimPrefix(unverifiedTitle(line), "{id}"))
	// Older runs inserted a space after each opening brace before deriving
	// the title and key. This title is used only to look up those beads.
	legacy := strings.ReplaceAll(line, "{", "{ ")
	legacyTitle := wf.TextOf(wf.Template("{id}"), strings.TrimPrefix(unverifiedTitle(legacy), "{id}"))
	return title, wf.TextOf(title, "\n", legacyTitle, "\n", line)
}

// unverifiedCreateScript files task $2's verify-elsewhere follow-up for one
// check under epic $1. Stdin is the current title, the legacy spaced title,
// then the normalised check. It files as bd.Create would under bd.IssueKey("verify-for:
// <epic>", title): stamped with the bd runtime's key label for that key and
// found again by that label alone, in every status, whatever else changed on
// the bead. It first looks for the same follow-up an earlier run
// filed under another key (a punctuated line, or a long line's digest title):
// among the epic's verify-elsewhere beads, open or closed, one for the same
// task whose description holds the same check once normalised. Either match
// files nothing.
const unverifiedCreateScript = keyLabelSH + `set -o pipefail
epic=$1 id=$2
tmp=$(mktemp -d) || exit 1
trap 'rm -r "$tmp"' EXIT
IFS= read -r title || exit 1
IFS= read -r legacy_title || exit 1
cat > "$tmp/line" || exit 1
k=$(keylabel "bd/verify-for:$epic/$title")
# The exact key, on its own and in every status, as bd.Create's lookup.
found=$(bd list --label "$k" --all --limit 0 --json | jq -r 'first | .id // empty') || exit 1
if [ -z "$found" ] && [ "$legacy_title" != "$title" ]; then
  old_key=$(keylabel "bd/verify-for:$epic/$legacy_title")
  found=$(bd list --label "$old_key" --all --limit 0 --json | jq -r 'first | .id // empty') || exit 1
fi
if [ -z "$found" ]; then
  # A follow-up an earlier run filed under another key: the epic's
  # verify-elsewhere beads, for this task, with the same check.
  rows=$(bd list --label ` + labelVerifyElsewhere + ` --label "verify-for:$epic" --all --limit 0 --json) || exit 1
  found=$(printf '%s' "$rows" | jq -r --arg id "$id" --rawfile line "$tmp/line" '
    def norm: gsub("\\s+"; " ") | sub("^ +"; "") | sub("[ .,;:!?]+$"; "");
    [.[] | select(((((.description // "") | capture("^Task (?<t>\\S+) completed without this check: (?<l>[\\s\\S]*?)\\n\\nThe evidence is still owed")) // null) as $m
      | $m != null and $m.t == $id and (($m.l | norm) == ($line | norm)
        or ($m.l | norm) == ($line | gsub("\\{"; "{ ") | norm))))] | first | .id // empty') || exit 1
fi
if [ -n "$found" ]; then echo "unverified: $found already records this check of $id"; exit 0; fi
{ printf 'Task %s completed without this check: ' "$id"; cat "$tmp/line"; printf '\n\nThe evidence is still owed from a host or service that has what this run lacked.\n'; } > "$tmp/desc" || exit 1
bd create --title "$title" --type task --labels "` + labelVerifyElsewhere + `,verify-for:$epic,$k" --body-file "$tmp/desc" --json | jq -er .id`
