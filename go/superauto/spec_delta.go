package superauto

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SpecDeltaResult is specDelta's typed outcome. NoChange means the diff parsed
// and held no change (a no-op amend, not an empty Delta). Otherwise Delta is
// the amend roast's non-empty section list and Changed the pre-closure changed
// sections that site-2 settlement reads, both in spec order.
type SpecDeltaResult struct {
	NoChange bool
	Changed  []string
	Delta    []string
}

type specSection struct {
	name       string
	start, end int // 1-based inclusive own-body line range: heading line to the next heading
	// labels are the decision labels of the section's own body: the text of a
	// paragraph that opens with "**<label>." (for example "**I2. Dispositions"
	// gives "I2"). A roast Location naming a label resolves to this section.
	labels []string
}

var (
	specHeadingRE = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?[ \t]*$`)
	specClosingRE = regexp.MustCompile(`[ \t]+#+$`)
	specFenceRE   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	specHunkRE    = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	specLinkRE    = regexp.MustCompile(`\]\(#([^)\s]+)\)`)
	specSlugDrop  = regexp.MustCompile(`[^\p{L}\p{N}\s_-]`)
	// A decision label is ID-like ("I2", "II2", "A3", "VI1"): a bold
	// paragraph opener such as "**Note." is no label.
	specLabelRE = regexp.MustCompile(`^\s{0,3}\*\*([A-Z]+[0-9]+[a-z]?)\.`)
)

// specNormalize lowercases s and collapses whitespace runs to single spaces.
func specNormalize(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// specSlug is the markdown anchor slug of a heading text.
func specSlug(name string) string {
	return strings.ReplaceAll(specSlugDrop.ReplaceAllString(specNormalize(name), ""), " ", "-")
}

// specSections splits spec into sections: each ATX heading outside a fenced
// block starts one, and its own body runs to the line before the next heading.
// Lines before the first heading belong to no section.
func specSections(spec string) []specSection {
	lines := strings.Split(spec, "\n")
	var out []specSection
	var fence string
	for i, line := range lines {
		n := i + 1
		if m := specFenceRE.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(line[strings.Index(line, m[1])+len(m[1]):]) == "":
				fence = ""
			}
			if len(out) > 0 {
				out[len(out)-1].end = n
			}
			continue
		}
		if fence == "" {
			if m := specHeadingRE.FindStringSubmatch(line); m != nil {
				name := strings.TrimSpace(specClosingRE.ReplaceAllString(m[2], ""))
				out = append(out, specSection{name: name, start: n, end: n})
				continue
			}
			if m := specLabelRE.FindStringSubmatch(line); m != nil && len(out) > 0 {
				out[len(out)-1].labels = append(out[len(out)-1].labels, strings.TrimSpace(m[1]))
			}
		}
		if len(out) > 0 {
			out[len(out)-1].end = n
		}
	}
	return out
}

// specSectionNames lists the section names in spec order, without repeats.
func specSectionNames(secs []specSection) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range secs {
		if !seen[s.name] {
			seen[s.name] = true
			out = append(out, s.name)
		}
	}
	return out
}

// specDiffLines parses a single-file unified diff into the new-file line
// numbers it touches. ok is false when the diff is not a parseable, in-place
// diff of one file; an empty diff parses to no lines.
func specDiffLines(diff string, specLines int) (lines []int, ok bool) {
	if strings.TrimSpace(diff) == "" {
		return nil, true
	}
	var files, hunks int
	var oldLeft, newLeft, newLine, removed int
	inHunk := false
	// A removed run replaced by added lines belongs to the first added line
	// (a rename stays in its own section); a bare removal belongs to the line
	// before the gap, which is the section now holding the old neighbours.
	flush := func() {
		for ; removed > 0; removed-- {
			lines = append(lines, max(newLine-1, 1))
		}
	}
	for _, l := range strings.Split(strings.TrimRight(diff, "\n"), "\n") {
		if inHunk && (oldLeft > 0 || newLeft > 0) {
			switch {
			case strings.HasPrefix(l, `\`):
			case strings.HasPrefix(l, "+") && newLeft > 0:
				for ; removed > 0; removed-- {
					lines = append(lines, newLine)
				}
				lines = append(lines, newLine)
				newLine++
				newLeft--
			case strings.HasPrefix(l, "-") && oldLeft > 0:
				removed++
				oldLeft--
			case (strings.HasPrefix(l, " ") || l == "") && oldLeft > 0 && newLeft > 0:
				flush()
				newLine++
				oldLeft--
				newLeft--
			default:
				return nil, false
			}
			continue
		}
		flush()
		inHunk = false
		switch {
		case strings.HasPrefix(l, `\`):
		case strings.HasPrefix(l, "diff "):
			files++
			if files > 1 {
				return nil, false
			}
		case strings.HasPrefix(l, "deleted file mode"), l == "+++ /dev/null":
			return nil, false
		case strings.HasPrefix(l, "@@"):
			m := specHunkRE.FindStringSubmatch(l)
			if m == nil {
				return nil, false
			}
			oldLeft = specAtoi(m[2], 1)
			newLeft = specAtoi(m[4], 1)
			newLine = specAtoi(m[3], 0)
			if newLeft == 0 {
				newLine++ // a pure deletion's new start names the line before the gap
			}
			hunks++
			inHunk = true
		case strings.HasPrefix(l, "index "), strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "+++ "),
			strings.HasPrefix(l, "new file mode"), strings.HasPrefix(l, "old mode"), strings.HasPrefix(l, "new mode"),
			strings.HasPrefix(l, "similarity index"), strings.HasPrefix(l, "rename "), strings.HasPrefix(l, "Binary files"):
		default:
			return nil, false
		}
	}
	flush()
	if hunks == 0 || oldLeft > 0 || newLeft > 0 {
		return nil, false
	}
	for _, n := range lines {
		if n < 1 || n > specLines {
			return nil, false
		}
	}
	return lines, true
}

func specAtoi(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

// specDelta computes an amend roast's Delta (spec section II2) from the
// observed unified diff of the spec file and that file's current text. It owns
// the heading-level diff (a changed line changes only the section whose own
// body holds it, never an ancestor), the reference rule (A's own body holds B's
// heading text, case-insensitively with whitespace collapsed, or a link to B's
// #slug) and the one-hop closure in both directions. It runs no git. A diff that
// does not parse, deletes the spec file, or changes lines outside every section
// yields the full section list, never an empty Delta; a parseable empty diff
// yields NoChange.
//
// claimed holds the anchors (Locations) of the entries the amend claims. After
// the closure each adds the sections it resolves to (the anchor-in-delta
// resolution), bringing no closure of its own, so a claimed fix is judged even
// when the amend left its section untouched. A claimed anchor that resolves to
// no heading makes Delta the full section list. Changed stays the pre-closure
// changed set.
func specDelta(diff, spec string, claimed ...string) SpecDeltaResult {
	secs := specSections(spec)
	full := func() SpecDeltaResult {
		names := specSectionNames(secs)
		return SpecDeltaResult{Changed: names, Delta: names}
	}
	touched, ok := specDiffLines(diff, strings.Count(spec, "\n")+1)
	if !ok {
		return full()
	}
	if len(touched) == 0 {
		return SpecDeltaResult{NoChange: true}
	}
	changed := make([]bool, len(secs))
	for _, n := range touched {
		found := false
		for i, s := range secs {
			if n >= s.start && n <= s.end {
				changed[i], found = true, true
				break
			}
		}
		if !found {
			return full()
		}
	}

	lines := strings.Split(spec, "\n")
	norm := make([]string, len(secs))
	slugs := make([][]string, len(secs))
	for i, s := range secs {
		body := strings.Join(lines[s.start-1:s.end], "\n")
		norm[i] = specNormalize(body)
		for _, m := range specLinkRE.FindAllStringSubmatch(body, -1) {
			slugs[i] = append(slugs[i], strings.ToLower(m[1]))
		}
	}
	refs := func(a, b int) bool {
		if a == b || secs[b].name == "" {
			return false
		}
		if strings.Contains(norm[a], specNormalize(secs[b].name)) {
			return true
		}
		slug := specSlug(secs[b].name)
		for _, l := range slugs[a] {
			if l == slug {
				return true
			}
		}
		return false
	}
	inDelta := make([]bool, len(secs))
	for c := range secs {
		if !changed[c] {
			continue
		}
		inDelta[c] = true
		for o := range secs {
			if refs(c, o) || refs(o, c) {
				inDelta[o] = true
			}
		}
	}
	for _, a := range claimed {
		hit := specResolve(a, secs)
		if len(hit) == 0 {
			return SpecDeltaResult{Changed: specChangedNames(secs, changed), Delta: specSectionNames(secs)}
		}
		for _, i := range hit {
			inDelta[i] = true
		}
	}
	return SpecDeltaResult{Changed: specChangedNames(secs, changed), Delta: specChangedNames(secs, inDelta)}
}

// specChangedNames lists the changed sections' names in spec order, without
// repeats.
func specChangedNames(secs []specSection, changed []bool) []string {
	var out []string
	seen := map[string]bool{}
	for i, s := range secs {
		if changed[i] && !seen[s.name] {
			seen[s.name] = true
			out = append(out, s.name)
		}
	}
	return out
}

// specResolve is the anchor-in-delta resolution: the sections whose
// normalized heading text occurs in the normalized location, or one of whose
// decision labels the location names as a whole word.
func specResolve(location string, secs []specSection) []int {
	loc := specNormalize(location)
	var out []int
	for i, s := range secs {
		if n := specNormalize(s.name); n != "" && strings.Contains(loc, n) {
			out = append(out, i)
			continue
		}
		for _, lb := range s.labels {
			if hasWord(loc, specNormalize(lb)) {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// hasWord reports whether w occurs in s as a whole word (no letter or digit
// on either side).
func hasWord(s, w string) bool {
	if w == "" {
		return false
	}
	alnum := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i := 0; ; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(w)
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if (start == 0 || !alnum(before)) && (end == len(s) || !alnum(after)) {
			return true
		}
		i = start + 1
	}
}

// entryLocations are an entry's full Locations: each key's "<location>"
// after its "[SEV] " prefix, then its identity anchor.
func entryLocations(e LedgerEntry) []string {
	var out []string
	for _, k := range e.Keys {
		if _, loc, ok := strings.Cut(k, "] "); ok && strings.HasPrefix(k, "[") {
			out = append(out, loc)
		}
	}
	return append(out, e.Anchor)
}

// anchorInDelta is the judge filter's anchor-in-delta test (spec section II2):
// a Location resolves to every spec heading whose normalized text occurs in
// it, and is in the delta when any of those is a delta heading. A Location
// that resolves to no heading counts as in the delta (judge more, never less).
func anchorInDelta(location, spec string, delta []string) bool {
	in := map[string]bool{}
	for _, d := range delta {
		in[specNormalize(d)] = true
	}
	secs := specSections(spec)
	hit := specResolve(location, secs)
	for _, i := range hit {
		if in[specNormalize(secs[i].name)] {
			return true
		}
	}
	return len(hit) == 0
}
