package main

// Owns: the guard that install ships every skill the workflow's prompts
// reference (TestInstallShipsEveryReferencedSkill), so a child told to invoke a
// skill finds it in a repo without the plugin installed globally.

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/superpowers-wf/go/superauto"
)

// externalSkills are skill names the skills mention that install does not ship,
// each with why no step needs it.
var externalSkills = map[string]string{
	"deep-research": "named only to say a dispatched agent cannot use it",
	"super-plan":    "the former name of super-design, in a rename note",
}

// skillNameRe matches the forms that name a skill outright: a plugin-qualified
// name, or a backticked name followed by "skill".
var skillNameRe = regexp.MustCompile("superpowers:([a-z][a-z0-9-]*)|`([a-z][a-z0-9-]*)` skill")

// referencedSkills is the closure of skill names reached from the driver skill
// directories of root: every file of a driver skill, then every file of each
// skill those name, and so on. A skill counts as named when its directory name
// appears as a whole word. It also returns each outright name (skillNameRe)
// that is no skill of root, with the file it appears in.
func referencedSkills(t *testing.T, root string) (reached map[string]string, unknown map[string]string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(root, e.Name(), "SKILL.md")); e.IsDir() && err == nil {
			names = append(names, e.Name())
		}
	}
	wordRe := map[string]*regexp.Regexp{}
	for _, n := range names {
		wordRe[n] = regexp.MustCompile(`(^|[^a-z0-9-])` + regexp.QuoteMeta(n) + `($|[^a-z0-9-])`)
	}
	reached = map[string]string{} // skill -> the file that first named it
	unknown = map[string]string{}
	var queue []string
	for _, d := range driverSkills {
		reached[d.Skill] = "(driver)"
		queue = append(queue, d.Skill)
	}
	for len(queue) > 0 {
		skill := queue[0]
		queue = queue[1:]
		err := filepath.WalkDir(filepath.Join(root, skill), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			for _, n := range names {
				if _, ok := reached[n]; !ok && wordRe[n].Match(raw) {
					reached[n] = rel
					queue = append(queue, n)
				}
			}
			for _, m := range skillNameRe.FindAllSubmatch(raw, -1) {
				n := string(m[1]) + string(m[2])
				if !slices.Contains(names, n) {
					unknown[n] = rel
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return reached, unknown
}

// Every skill the driver skills reach (root-brainstorm-prompt.md invokes
// brainstorming, which names using-git-worktrees, and so on) is installed for
// both harnesses, advertising its directory name; a skill named outright that
// the skills root does not hold is listed in externalSkills with its reason.
// Every identifier the installed copies, and the prompts the binary issues,
// invoke resolves without the plugin: no plugin-qualified name (with the
// plugin absent, Claude has no superpowers:using-git-worktrees), and each
// backticked skill name an installed skill.
func TestInstallShipsEveryReferencedSkill(t *testing.T) {
	b, ok := superauto.Build()
	if !ok {
		t.Fatal("no build checkout: the skills are read from <checkout>/skills")
	}
	reached, unknown := referencedSkills(t, b.SkillsDir)
	if _, ok := reached["brainstorming"]; !ok {
		t.Fatalf("the closure misses brainstorming, which root-brainstorm-prompt.md invokes: %v", reached)
	}
	for n, file := range unknown {
		if _, ok := externalSkills[n]; !ok {
			t.Errorf("%s names the skill %q, which the skills root does not hold and externalSkills does not list", file, n)
		}
	}
	repo := t.TempDir()
	if _, err := installInto(repo, fakeExe(t), b.SkillsDir); err != nil {
		t.Fatal(err)
	}
	for n, from := range reached {
		for _, dir := range skillDirs {
			raw, err := os.ReadFile(filepath.Join(repo, dir, n, "SKILL.md"))
			if err != nil {
				t.Errorf("%s/%s/SKILL.md is not installed (named in %s): %v", dir, n, from, err)
				continue
			}
			if name, _ := driverFrontmatterName(string(raw)); name != n {
				t.Errorf("%s/%s/SKILL.md advertises the name %q, not its directory's", dir, n, name)
			}
		}
	}
	// A companion's own files come along: brainstorming hands its spec reviewer
	// a prompt file beside its SKILL.md.
	for _, dir := range skillDirs {
		if _, err := os.Stat(filepath.Join(repo, dir, "brainstorming", "spec-document-reviewer-prompt.md")); err != nil {
			t.Errorf("%s: brainstorming's prompt file is missing: %v", dir, err)
		}
	}
	// The identifiers invoked: every installed Markdown file, and every prompt
	// file and SKILL.md of a driver, which the binary issues from its own root.
	invoking := map[string]string{} // display path -> absolute
	for _, dir := range skillDirs {
		filepath.WalkDir(filepath.Join(repo, dir), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
				rel, _ := filepath.Rel(repo, p)
				invoking[rel] = p
			}
			return err
		})
	}
	for _, d := range driverSkills {
		matches, _ := filepath.Glob(filepath.Join(b.SkillsDir, d.Skill, "*prompt*.md"))
		for _, p := range append(matches, filepath.Join(b.SkillsDir, d.Skill, "SKILL.md")) {
			rel, _ := filepath.Rel(b.SkillsDir, p)
			invoking["skills root: "+rel] = p
		}
	}
	for shown, p := range invoking {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range skillNameRe.FindAllSubmatch(raw, -1) {
			switch n := string(m[2]); {
			case len(m[1]) > 0:
				t.Errorf("%s invokes %s, which no project install answers to", shown, m[0])
			case reached[n] == "" && externalSkills[n] == "":
				t.Errorf("%s invokes the skill %q, which is not installed", shown, n)
			}
		}
	}
	if t.Failed() {
		t.Logf("reached: %s", strings.Join(slices.Sorted(maps.Keys(reached)), " "))
	}
}

// driverFrontmatterName is the name a SKILL.md's frontmatter advertises.
func driverFrontmatterName(raw string) (string, bool) {
	body, ok := strings.CutPrefix(raw, "---\n")
	head, _, ok2 := strings.Cut(body, "\n---\n")
	if !ok || !ok2 {
		return "", false
	}
	for _, l := range strings.Split(head, "\n") {
		if v, ok := strings.CutPrefix(l, "name: "); ok {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}
