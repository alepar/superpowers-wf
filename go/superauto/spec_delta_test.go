package superauto

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const deltaSpec = `# Title

intro text

## Alpha

Alpha body uses Beta here.

### Inner Part

child body

## Beta

Beta body.

## Gamma

Gamma points at [Alpha](#alpha) only.

## Delta Section

Delta Section mentions Gamma.

## Epsilon

` + "```" + `
# not a heading
` + "```" + `
`

// diffOf is a one-hunk, full-context unified diff from old to new: the common
// prefix and suffix are context, the middle is removed then added.
func diffOf(oldSpec, newSpec string) string {
	o, n := strings.Split(oldSpec, "\n"), strings.Split(newSpec, "\n")
	p := 0
	for p < len(o) && p < len(n) && o[p] == n[p] {
		p++
	}
	q := 0
	for q < len(o)-p && q < len(n)-p && o[len(o)-1-q] == n[len(n)-1-q] {
		q++
	}
	var b strings.Builder
	b.WriteString("diff --git a/s.md b/s.md\n--- a/s.md\n+++ b/s.md\n")
	b.WriteString(fmt.Sprintf("@@ -1,%d +1,%d @@\n", len(o), len(n)))
	for _, l := range o[:p] {
		b.WriteString(" " + l + "\n")
	}
	for _, l := range o[p : len(o)-q] {
		b.WriteString("-" + l + "\n")
	}
	for _, l := range n[p : len(n)-q] {
		b.WriteString("+" + l + "\n")
	}
	for _, l := range o[len(o)-q:] {
		b.WriteString(" " + l + "\n")
	}
	return b.String()
}

func requireSpecDelta(t *testing.T, diff, spec string, claimed ...string) SpecDeltaResult {
	t.Helper()
	got, ok := specDelta(diff, spec, claimed...)
	if !ok {
		t.Fatalf("could not map patch: %s", diff)
	}
	return got
}

func TestSpecDeltaClosureOneHopBothWays(t *testing.T) {
	t.Parallel()
	// Gamma changes. Gamma links Alpha (forward); Delta Section names Gamma
	// (reverse). Alpha names Beta, which is two hops from Gamma: out.
	spec := strings.Replace(deltaSpec, "only.", "only, changed.", 1)
	got := requireSpecDelta(t, diffOf(deltaSpec, spec), spec)
	if got.NoChange {
		t.Fatal("NoChange on a real diff")
	}
	if want := []string{"Gamma"}; !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("Changed = %v, want %v", got.Changed, want)
	}
	if want := []string{"Alpha", "Gamma", "Delta Section"}; !reflect.DeepEqual(got.Delta, want) {
		t.Errorf("Delta = %v, want %v", got.Delta, want)
	}
}

func TestSpecDeltaOwnBodyNeverAncestor(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(deltaSpec, "child body", "child body2", 1)
	got := requireSpecDelta(t, diffOf(deltaSpec, spec), spec)
	// Neither Alpha (H2 above) nor Title (H1) enters: only the H3 changed and
	// nothing references it or is referenced by it.
	if want := []string{"Inner Part"}; !reflect.DeepEqual(got.Delta, want) {
		t.Errorf("Delta = %v, want %v", got.Delta, want)
	}
}

func TestSpecDeltaAddedSection(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(deltaSpec, "## Epsilon\n", "## Zeta\n\nnew\n\n## Epsilon\n", 1)
	got := requireSpecDelta(t, diffOf(deltaSpec, spec), spec)
	if want := []string{"Zeta"}; !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("Changed = %v, want %v", got.Changed, want)
	}
}

func TestSpecDeltaRenamedHeading(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(deltaSpec, "## Beta\n", "## Beta Renamed\n", 1)
	got := requireSpecDelta(t, diffOf(deltaSpec, spec), spec)
	if want := []string{"Beta Renamed"}; !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("Changed = %v, want %v", got.Changed, want)
	}
}

func TestSpecDeltaDeletedHeadingChangesHolder(t *testing.T) {
	t.Parallel()
	// "## Beta" is removed; its body now sits in Inner Part's own body.
	spec := strings.Replace(deltaSpec, "## Beta\n\n", "", 1)
	got := requireSpecDelta(t, diffOf(deltaSpec, spec), spec)
	if want := []string{"Inner Part"}; !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("Changed = %v, want %v", got.Changed, want)
	}
}

func TestSpecDeltaFencedHashIsNotAHeading(t *testing.T) {
	t.Parallel()
	for _, s := range specSections(deltaSpec) {
		if s.name == "not a heading" {
			t.Fatal("fenced # line parsed as a heading")
		}
	}
}

func TestSpecDeltaRejectsUnmappableChanges(t *testing.T) {
	t.Parallel()
	for name, d := range map[string]string{
		"garbage":      "this is not a diff\n",
		"deleted file": "diff --git a/s.md b/s.md\ndeleted file mode 100644\n--- a/s.md\n+++ /dev/null\n@@ -1,2 +0,0 @@\n-a\n-b\n",
		"no hunks":     "diff --git a/s.md b/s.md\nindex 1..2 100644\n",
		"bad counts":   "diff --git a/s.md b/s.md\n--- a/s.md\n+++ b/s.md\n@@ -1,3 +1,3 @@\n-a\n+b\n",
		"two files":    diffOf("a\nb", "a\nc") + "diff --git a/t.md b/t.md\n--- a/t.md\n+++ b/t.md\n@@ -1 +1 @@\n-a\n+b\n",
		"past the end": "diff --git a/s.md b/s.md\n--- a/s.md\n+++ b/s.md\n@@ -99 +99 @@\n-x\n+y\n",
	} {
		if got, ok := specDelta(d, deltaSpec); ok {
			t.Errorf("%s: mapped an invalid patch to %+v", name, got)
		}
	}
}

func TestSpecDeltaEmptyDiffIsNoChange(t *testing.T) {
	t.Parallel()
	for _, d := range []string{"", "\n  \n"} {
		got := requireSpecDelta(t, d, deltaSpec)
		if !got.NoChange || got.Delta != nil || got.Changed != nil {
			t.Errorf("diff %q: got %+v, want NoChange with nil Delta", d, got)
		}
	}
}

func TestAnchorInDelta(t *testing.T) {
	t.Parallel()
	delta := []string{"Gamma"}
	cases := []struct {
		loc  string
		want bool
	}{
		{"design.md, section  GAMMA, para 2", true}, // delta heading, case and whitespace folded
		{"design.md#Beta first sentence", false},    // resolves only to a non-delta heading
		{"nothing resembling a heading zzz", true},  // resolves to no heading: judge more
		{"Beta and Gamma together", true},           // one delta heading among several is enough
	}
	for _, c := range cases {
		if got := anchorInDelta(c.loc, deltaSpec, delta); got != c.want {
			t.Errorf("anchorInDelta(%q) = %v, want %v", c.loc, got, c.want)
		}
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func TestSpecDeltaClaimedAnchors(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(deltaSpec, "child body", "child body2", 1)
	diff := diffOf(deltaSpec, spec)
	// Epsilon was not touched; its claim adds it, with no closure of its own.
	got := requireSpecDelta(t, diff, spec, "§ Epsilon: the fence")
	if want := []string{"Inner Part", "Epsilon"}; !reflect.DeepEqual(got.Delta, want) {
		t.Errorf("Delta = %v, want %v", got.Delta, want)
	}
	if want := []string{"Inner Part"}; !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("Changed = %v, want the pre-closure set %v", got.Changed, want)
	}
	// A claimed Gamma brings Gamma only, not the sections Gamma references.
	if got := requireSpecDelta(t, diff, spec, "Gamma"); !reflect.DeepEqual(got.Delta, []string{"Inner Part", "Gamma"}) {
		t.Errorf("claimed Gamma: Delta = %v", got.Delta)
	}
	// An unresolved claim leaves the mapped scope unchanged.
	got = requireSpecDelta(t, diff, spec, "R7")
	if want := []string{"Inner Part"}; !reflect.DeepEqual(got.Delta, want) || !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("unresolvable claim: %+v", got)
	}
	// A no-op amend stays a no-op whatever it claims.
	if got := requireSpecDelta(t, "", deltaSpec, "Gamma"); !got.NoChange {
		t.Errorf("empty diff with a claim: %+v", got)
	}
}

// A design spec in this run's shape: decision labels in bold under ATX
// sections, and roast Locations that name the labels, not the headings.
const labelSpec = `# Findings contract

## Decision points

### I. The findings contract

**I1. Storage: a records file.**
- storage text

**I2. Dispositions and who sets them.**
- disposition text

### II. Redesign costs what it changes

**II2. Delta amend roast.**
- delta text

## Unchanged behavior

- unchanged text
`

// spw-1b4.36: a Location resolves by heading text and by decision label (the
// label of a "**<label>." paragraph maps to its enclosing ATX section).
func TestSpecResolveDecisionLabels(t *testing.T) {
	t.Parallel()
	secs := specSections(labelSpec)
	names := func(loc string) []string {
		var out []string
		for _, i := range specResolve(loc, secs) {
			out = append(out, secs[i].name)
		}
		return out
	}
	for loc, want := range map[string][]string{
		"I2 cond. 1 (code); I3 Code route-back":             {"I. The findings contract"},
		"II2 Claimed anchors (Delta widening)":              {"II. Redesign costs what it changes"},
		"I1 Identity (legacy-key rows); Unchanged behavior": {"I. The findings contract", "Unchanged behavior"},
		"go/superauto/x.go:120":                             nil,
	} {
		if got := names(loc); !reflect.DeepEqual(got, want) {
			t.Errorf("%q resolves to %v, want %v", loc, got, want)
		}
	}
	// "I1" is a whole word: "I12" names no label.
	if got := names("I12 something"); got != nil {
		t.Errorf("I12 resolved to %v", got)
	}
	// anchorInDelta: a label-resolved Location is in a delta holding its
	// section; one resolving nothing counts as in the delta.
	if !anchorInDelta("I2 cond. 1", labelSpec, []string{"I. The findings contract"}) || anchorInDelta("I2 cond. 1", labelSpec, []string{"Unchanged behavior"}) {
		t.Error("label resolution in anchorInDelta")
	}
	if !anchorInDelta("go/x.go:120", labelSpec, []string{"Unchanged behavior"}) {
		t.Error("an unresolvable Location must count as in the delta")
	}
}

// A claimed entry anchored at a file line whose Location names I2 adds only
// I2's enclosing section to the delta (the entry's Locations come from its
// keys, not its identity anchor).
func TestSpecDeltaClaimedLocationFromKeys(t *testing.T) {
	t.Parallel()
	f := RoastFindingInput("go/x.go:120; I2 cond. 1 (code)", "claim", "Should-fix")
	e := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f}).Entries[0]
	if e.Anchor != "go/x.go:120" {
		t.Fatalf("anchor %q", e.Anchor)
	}
	changed := strings.Replace(labelSpec, "unchanged text", "unchanged text, edited", 1)
	got := requireSpecDelta(t, diffOf(labelSpec, changed), changed, strings.Join(entryLocations(e), "; "))
	if want := []string{"I. The findings contract", "Unchanged behavior"}; !reflect.DeepEqual(got.Delta, want) {
		t.Errorf("Delta %v, want %v", got.Delta, want)
	}
}
