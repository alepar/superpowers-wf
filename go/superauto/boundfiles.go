package superauto

import (
	"regexp"
	"slices"
	"sort"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// boundPathRE matches one skills-root path: "{skillsRoot}/" then the path up to
// the first space, quote, '#', brace or other character outside a file name.
var boundPathRE = regexp.MustCompile(regexp.QuoteMeta(SkillPrompt("")) + `([A-Za-z0-9_./-]*[A-Za-z0-9_])`)

// BoundSkillFiles lists every skillsRoot-relative path that any registered definition binds:
// prompt files (PromptFile/PromptFor candidates), Bound inputs whose value is a {skillsRoot}/
// path (prose params such as super-design/edge-rules.md), and script argv paths. It walks all
// of Registrations(), not only Definition(). Owns: the walk and the path extraction. Does not:
// apply a lint rule or know about stubs — the R7 lint, TestStubParity and the real-root checks
// judge the list themselves. New path-bearing binding kinds are handled here; tests never walk
// definitions for paths themselves. Pure over wf.Inspect views; holds no state.
// An entry can name a directory (a script directory passed as a prose param).
// The result is sorted and deduplicated; no entry carries the {skillsRoot}/ prefix or a #pointer.
func BoundSkillFiles() []string {
	var out []string
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			texts := slices.Clone(s.PromptCandidates)
			texts = append(texts, s.Prompt)
			texts = append(texts, s.Inputs...)
			texts = append(texts, s.Argv...)
			for _, t := range texts {
				for _, m := range boundPathRE.FindAllStringSubmatch(t, -1) {
					if !slices.Contains(out, m[1]) {
						out = append(out, m[1])
					}
				}
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, r := range Registrations() {
		walk(wf.Inspect(r.Def))
	}
	sort.Strings(out)
	return out
}
