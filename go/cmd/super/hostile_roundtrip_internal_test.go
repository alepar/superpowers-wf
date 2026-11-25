package main

// Round trip of install's manifest path check: a rel that skillDirOf accepts
// must resolve inside the repo's skills directory it names.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest/hostile"
)

func TestHostileSkillDirOf(t *testing.T) {
	repo := t.TempDir()
	for _, in := range hostile.Corpus() {
		for _, rel := range []string{".claude/skills/s/" + in.Value, ".claude/skills/" + in.Value + "/f", ".claude/skills/" + in.Value} {
			t.Run(in.Name+"/"+rel, func(t *testing.T) {
				dir := skillDirOf(rel)
				if dir == "" {
					return // refused
				}
				root := filepath.Join(repo, filepath.FromSlash(dir))
				p := filepath.Join(repo, filepath.FromSlash(rel))
				inside, err := filepath.Rel(root, p)
				if err != nil || inside == "." || strings.HasPrefix(inside, "..") || filepath.ToSlash(inside) != strings.TrimPrefix(rel, dir+"/") {
					t.Fatalf("skillDirOf(%q) = %q but it resolves to %q (rel %q)", rel, dir, p, inside)
				}
				if err := confined(repo, rel); err != nil {
					t.Logf("confined refuses: %v", err)
				}
			})
		}
	}
}
