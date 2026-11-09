package superauto

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The R7 lint: a prompt body is the whole procedure an agent follows, so it may
// not point at a SKILL.md or at a section sign it does not carry. The lint reads
// the raw file; nothing (comments, fences) is stripped.

// sectionSignAllowlist is the named format allowlist, one entry per consumer. A
// match is removed from the line before the section-sign check, so a line passes
// only when every section sign on it belongs to a named format.
var sectionSignAllowlist = []*regexp.Regexp{
	// amend-check (amend-prompt.md): the owner:/amended: template and the bare
	// "- <spec path> §<section heading text>" list line.
	regexp.MustCompile(`(?:(?:owner|amended): ?)?<spec path> §<section heading text>`),
	// step-back-check and the findings ledger (step-back-prompt.md): a finding's
	// key is its "[SEV] <location>" prefix, optionally round-tagged ("r2 [Blocking] §4.3").
	regexp.MustCompile(`(?:r\d+ )?\[(?:Blocking|Should-fix|Nit|FYI|SEV)\] §\d+(?:\.\d+)*`),
	// key-abstractions template (key-abstractions-prompt.md): "Per spec §<n>:".
	regexp.MustCompile(`Per spec §<n>:`),
}

// lintPromptLines returns one problem per line of text that names SKILL.md or
// carries a section sign outside sectionSignAllowlist.
func lintPromptLines(path, text string) []string {
	var problems []string
	for i, line := range strings.Split(text, "\n") {
		bad := ""
		switch {
		case strings.Contains(line, "SKILL.md"):
			bad = "SKILL.md"
		default:
			rest := line
			for _, re := range sectionSignAllowlist {
				rest = re.ReplaceAllString(rest, "")
			}
			if strings.Contains(rest, "§") {
				bad = "§"
			}
		}
		if bad != "" {
			problems = append(problems, fmt.Sprintf("%s:%d: prompt body refers to %q (R7: copy the text it needs into the prompt)", path, i+1, bad))
		}
	}
	return problems
}

func TestPromptLintCatchesPlantedReference(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	lint := func(p string) []string {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return lintPromptLines(p, string(raw))
	}

	if got := lint(write("planted.md", "# P\n\nSee SKILL.md for details.\n")); len(got) != 1 || !strings.Contains(got[0], ":3:") || !strings.Contains(got[0], `"SKILL.md"`) {
		t.Errorf("planted SKILL.md reference: want one problem on line 3, got %q", got)
	}
	if got := lint(write("fenced.md", "# P\n\n```\nsee §Coverage\n```\n")); len(got) != 1 || !strings.Contains(got[0], ":4:") || !strings.Contains(got[0], `"§"`) {
		t.Errorf("prose section sign inside a fence: want one problem on line 4, got %q", got)
	}
	if got := lint(write("comment.md", "<!-- see SKILL.md -->\n")); len(got) != 1 {
		t.Errorf("SKILL.md inside an HTML comment: the raw file is linted, want one problem, got %q", got)
	}
	if got := lint(write("prose-key.md", "Look at §4.3 of the spec.\n")); len(got) != 1 {
		t.Errorf("a bare numbered section sign is not a [SEV] key: want one problem, got %q", got)
	}
	allowed := "- `owner: <spec path> §<section heading text>`: a design decision owns it\n" +
		"- <key> → owner: <spec path> §<section heading text>\n" +
		"    - <spec path> §<section heading text>\n" +
		"verbatim: `[Blocking] §4.3`; form is `r2 [Blocking] §4.3`.\n" +
		"<Per spec §<n>: <the decision>>\n"
	if got := lint(write("allowed.md", allowed)); len(got) != 0 {
		t.Errorf("allowlisted formats must pass, got %q", got)
	}
	if got := lint(write("mixed.md", "`owner: <spec path> §<section heading text>` and also see §2\n")); len(got) != 1 {
		t.Errorf("an allowlisted template does not excuse a second prose section sign on the line: want one problem, got %q", got)
	}
}

// promptLintFiles are the files the lint covers: every .md the definitions bind,
// plus the prompt files of the four workflow skills, relative to the skills dir.
func promptLintFiles(t *testing.T) (string, []string) {
	t.Helper()
	bc, ok := Build()
	if !ok {
		t.Fatalf("no build checkout: the R7 lint needs the skills dir this binary was built from")
	}
	seen := map[string]bool{}
	for _, rel := range BoundSkillFiles() {
		if strings.HasSuffix(rel, ".md") {
			seen[rel] = true
		}
	}
	for _, skill := range []string{"super-auto", "super-code", "super-design", "super-roast"} {
		matches, err := filepath.Glob(filepath.Join(bc.SkillsDir, skill, "*-prompt*.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			rel, err := filepath.Rel(bc.SkillsDir, m)
			if err != nil {
				t.Fatal(err)
			}
			seen[filepath.ToSlash(rel)] = true
		}
	}
	files := make([]string, 0, len(seen))
	for rel := range seen {
		files = append(files, rel)
	}
	sort.Strings(files)
	return bc.SkillsDir, files
}

func TestPromptBodiesSelfContained(t *testing.T) {
	skills, files := promptLintFiles(t)
	if len(files) < 20 {
		t.Fatalf("only %d prompt files found under %s: the file set is wrong", len(files), skills)
	}
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(skills, rel))
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		for _, p := range lintPromptLines(rel, string(raw)) {
			t.Error(p)
		}
	}
}

func TestInlinePromptStatesOnlyRoastAssembler(t *testing.T) {
	want := map[string]string{
		"super-roast/RoastAssembler": "a pointer to the generated assembly brief whose procedure is super-code/assembler-prompt.md",
	}
	if !reflect.DeepEqual(inlinePromptStates, want) {
		t.Errorf("inlinePromptStates = %v, want only %v", inlinePromptStates, want)
	}
}

// outputContractTags returns every JSON tag name of t, recursing into struct,
// slice and pointer fields.
func outputContractTags(t reflect.Type) []string {
	for t.Kind() == reflect.Slice || t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var tags []string
	for i := 0; i < t.NumField(); i++ {
		name := strings.Split(t.Field(i).Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		tags = append(tags, name)
		tags = append(tags, outputContractTags(t.Field(i).Type)...)
	}
	return tags
}

func TestOwnedPromptContracts(t *testing.T) {
	skills, _ := promptLintFiles(t)
	table := []struct {
		file  string
		typ   reflect.Type
		enums []string
	}{
		{"super-design/root-brainstorm-prompt.md", reflect.TypeOf(brainstormOut{}), nil},
		{"super-design/decompose-prompt.md", reflect.TypeOf(designPlan{}), nil},
		{"super-design/descend-prompt.md", reflect.TypeOf(descendOut{}), []string{"more", "done", "frozen"}},
		{"super-design/coverage-canon-prompt.md", reflect.TypeOf(coverageCanon{}), nil},
		{"super-design/coverage-union-prompt.md", reflect.TypeOf(coverageReviews{}), nil},
		{"super-design/coverage-apply-prompt.md", reflect.TypeOf(coverageApplied{}), nil},
		{"super-design/design-fix-prompt.md", reflect.TypeOf(fixOut{}), nil},
		{"super-code/sweep-prompt.md", reflect.TypeOf(codeSweepOut{}), nil},
		{"super-code/final-review-prompt.md", reflect.TypeOf(codeReviewOut{}), []string{"ready", "not ready"}},
		{"super-code/rebase-prompt.md", reflect.TypeOf(codeRebaseOut{}), []string{"rebased", "blocked"}},
		{"super-auto/conflict-agent-prompt.md", reflect.TypeOf(topConflictOut{}), nil},
		{"super-auto/sweep-fix-prompt.md", reflect.TypeOf(topSweepFixOut{}), nil},
		{"super-roast/hand-assemble-prompt.md", reflect.TypeOf(RoastHandArgs{}), nil},
		{"super-roast/format-repair-prompt.md", reflect.TypeOf(RoastRepair{}), nil},
	}
	for _, row := range table {
		raw, err := os.ReadFile(filepath.Join(skills, row.file))
		if err != nil {
			t.Errorf("%s: %v", row.file, err)
			continue
		}
		_, section, found := strings.Cut(string(raw), "\n## Output contract")
		if !found {
			t.Errorf("%s: no '## Output contract' section", row.file)
			continue
		}
		if i := strings.Index(section, "\n## "); i >= 0 {
			section = section[:i]
		}
		tags := outputContractTags(row.typ)
		if len(tags) == 0 {
			t.Errorf("%s: type %s has no JSON tags to check", row.file, row.typ)
		}
		for _, tag := range tags {
			if !strings.Contains(section, "`"+tag+"`") {
				t.Errorf("%s: output contract does not name the %s field `%s`", row.file, row.typ.Name(), tag)
			}
		}
		for _, enum := range row.enums {
			if !regexp.MustCompile("[`\"]" + regexp.QuoteMeta(enum)).MatchString(section) {
				t.Errorf("%s: output contract does not name the enum value %q", row.file, enum)
			}
		}
	}
}
