package superauto

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

func TestBoundSkillFilesCoversAllRegistrations(t *testing.T) {
	t.Parallel()
	got := BoundSkillFiles()
	for _, c := range []struct{ rel, why string }{
		{"super-auto/scope-filter-prompt.md", "a prompt file superauto's own states bind"},
		{"super-code/triage-prompt.md", "a prompt file bound by the supercode registration's Triage state"},
		{"super-code/assembler-prompt.md", "a prompt file bound by superroast's RoastAssembler"},
		{"super-roast/scripts/assemble-args", "a script argv path of superroast"},
		{"super-design/graph-pass-prompt.md", "a prompt file of superdesign"},
		{"super-design/edge-rules.md", "a Bound-input path shared by Decompose, CoverageApply and the graph pass"},
	} {
		if !slices.Contains(got, c.rel) {
			t.Errorf("BoundSkillFiles lacks %s (%s)", c.rel, c.why)
		}
	}
}

func TestBoundSkillFilesShape(t *testing.T) {
	t.Parallel()
	got := BoundSkillFiles()
	if len(got) < 12 {
		t.Fatalf("BoundSkillFiles found %d files, want at least 12", len(got))
	}
	if !sort.StringsAreSorted(got) {
		t.Errorf("result is not sorted: %v", got)
	}
	for i, p := range got {
		switch {
		case p == "":
			t.Errorf("entry %d is empty", i)
		case strings.HasPrefix(p, "/"), strings.Contains(p, "{"), strings.Contains(p, "#"), strings.Contains(p, " "):
			t.Errorf("entry %q is not a clean assets-relative path", p)
		case i > 0 && got[i-1] == p:
			t.Errorf("entry %q is duplicated", p)
		}
	}
}
