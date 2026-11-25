package superauto

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The R7 lint checks prose (including HTML comments) for references to
// procedures the prompt does not carry. Literal Markdown code is not prose.
var promptSectionReference = regexp.MustCompile(`§[\pL\pN_<]`)

// lintPromptLines returns one problem per prose line naming SKILL.md or a section.
func lintPromptLines(path, text string) []string {
	var problems []string
	var fence byte
	var fenceLen int
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			n := 0
			for n < len(trimmed) && trimmed[n] == trimmed[0] {
				n++
			}
			if fence == 0 && n >= 3 {
				fence, fenceLen = trimmed[0], n
				continue
			}
			if fence == trimmed[0] && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				fence, fenceLen = 0, 0
				continue
			}
		}
		if fence != 0 {
			continue
		}
		// Only matched runs of the same backtick length delimit literal code.
		// An unmatched opener remains prose so it cannot hide a reference.
		var prose strings.Builder
		for start := 0; start < len(line); {
			if line[start] != '`' {
				prose.WriteByte(line[start])
				start++
				continue
			}
			end := start
			for end < len(line) && line[end] == '`' {
				end++
			}
			closeEnd := 0
			for next := end; next < len(line); {
				if line[next] != '`' {
					next++
					continue
				}
				runEnd := next
				for runEnd < len(line) && line[runEnd] == '`' {
					runEnd++
				}
				if runEnd-next == end-start {
					closeEnd = runEnd
					break
				}
				next = runEnd
			}
			if closeEnd == 0 {
				prose.WriteString(line[start:end])
				start = end
			} else {
				prose.WriteByte(' ')
				start = closeEnd
			}
		}
		bad := ""
		switch {
		case strings.Contains(prose.String(), "SKILL.md"):
			bad = "SKILL.md"
		case promptSectionReference.MatchString(prose.String()):
			bad = "§"
		}
		if bad != "" {
			problems = append(problems, fmt.Sprintf("%s:%d: prompt body refers to %q (R7: copy the text it needs into the prompt)", path, i+1, bad))
		}
	}
	return problems
}

func TestPromptLintCatchesPlantedReference(t *testing.T) {
	t.Parallel()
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

	tests := []struct {
		name string
		body string
		line int
		bad  string
	}{
		{"prose-skill", "# P\n\nSee SKILL.md for details.\n", 3, "SKILL.md"},
		{"comment-skill", "<!-- see SKILL.md -->\n", 1, "SKILL.md"},
		{"comment-section", "<!-- see §Coverage -->\n", 1, "§"},
		{"numbered-section", "Look at §4.3 of the spec.\n", 1, "§"},
		{"named-section", "Follow §Coverage.\n", 1, "§"},
		{"template-in-prose", "owner: <spec path> §<section heading text>\n", 1, "§"},
		{"bare-separator", "Separate the path and heading with §.\n", 0, ""},
		{"inline-literals", "Examples: `SKILL.md` and `§Coverage` and `§4.3`.\n", 0, ""},
		{"format-template", "Use `owner: <spec path> §<section heading text>`.\n", 0, ""},
		{"backtick-fence", "# P\n\n```text\nSKILL.md and §Coverage\n```\n", 0, ""},
		{"tilde-fence", "~~~text\nSKILL.md and §4.3\n~~~\n", 0, ""},
		{"long-fence", "````text\n```\nSKILL.md and §4.3\n````\n", 0, ""},
		{"after-fence", "```\nSKILL.md\n```\nSee §Coverage.\n", 4, "§"},
		{"mixed-section", "`owner: <spec path> §<section heading text>` and also see §2\n", 1, "§"},
		{"mixed-skill", "`SKILL.md` and see SKILL.md for details.\n", 1, "SKILL.md"},
		{"long-inline", "``SKILL.md ` §Coverage``\n", 0, ""},
		{"unmatched-inline", "An unmatched ` before SKILL.md\n", 1, "SKILL.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lint(write(tt.name+".md", tt.body))
			if tt.line == 0 {
				if len(got) != 0 {
					t.Errorf("literal code or separator must pass, got %q", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], fmt.Sprintf(":%d:", tt.line)) || !strings.Contains(got[0], fmt.Sprintf("%q", tt.bad)) {
				t.Errorf("want one %q problem on line %d, got %q", tt.bad, tt.line, got)
			}
		})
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

func TestLocalBrainstormAndScopePromptBoundaries(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(skills, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	local := read("super-design/descend-prompt.md")
	mustContain(t, "local brainstorm", local, "docs/superpowers/specs/INDEX.md", "commit message")
	scope := read("super-auto/scope-filter-prompt.md")
	for _, stale := range []string{"standard tier", "{{harness}}", "{{resolvedModels}}"} {
		if strings.Contains(scope, stale) {
			t.Errorf("scope filter prompt duplicates dispatch configuration with %q", stale)
		}
	}
}

func TestBoundedAcceptanceAndSpecChecks(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	for _, tc := range []struct {
		file string
		want []string
	}{
		{"super-code/implementer-prompt.md", []string{"tests the brief explicitly requires", "record the command, configuration and result"}},
		{"super-code/task-reviewer-prompt.md", []string{"test or a recorded command run that exercises the criterion", "tests the brief explicitly requires", "follows the codebase's established patterns"}},
		{"super-design/descend-prompt.md", []string{"Step 3 replaces the brainstorming skill's pre-commit walk-through and commit"}},
		{"brainstorming/SKILL.md", []string{"whole design fits a single implementation plan", "End the walk-through after one pass", "affected outcome paths once", "requirement wording is unchanged"}},
	} {
		raw, err := os.ReadFile(filepath.Join(skills, tc.file))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(raw)), " ")
		for _, want := range tc.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", tc.file, want)
			}
		}
	}
}

func TestPromptBodiesSelfContained(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// promptWithoutFields removes only fields owned by another producer from a
// shared DTO. New fields and all other nested tags still join the prompt audit.
func promptWithoutFields(typ reflect.Type, names ...string) reflect.Type {
	for _, name := range names {
		if _, ok := typ.FieldByName(name); !ok {
			panic("unknown producer-owned output field: " + name)
		}
	}
	var fields []reflect.StructField
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !slices.Contains(names, f.Name) {
			fields = append(fields, f)
		}
	}
	return reflect.StructOf(fields)
}

func TestOwnedPromptContracts(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	// Measurement/proof is decoded from the command, never supplied by Sweep.
	sweepAgent := promptWithoutFields(reflect.TypeOf(codeSweepOut{}), "Measurement")
	// WorkItem.Parent belongs to amendment filing. Decompose's typed effect
	// selects the owning epic itself; the agent supplies only these item fields.
	planType := reflect.TypeOf(designPlan{})
	var decomposeFields []reflect.StructField
	for i := 0; i < planType.NumField(); i++ {
		f := planType.Field(i)
		if f.Name == "Items" {
			f.Type = reflect.SliceOf(promptWithoutFields(f.Type.Elem(), "Parent"))
		}
		decomposeFields = append(decomposeFields, f)
	}
	decomposeAgent := reflect.StructOf(decomposeFields)
	table := []struct {
		file  string
		typ   reflect.Type
		enums []string
	}{
		{"super-design/root-brainstorm-prompt.md", reflect.TypeOf(brainstormOut{}), nil},
		{"super-design/decompose-prompt.md", decomposeAgent, nil},
		{"super-design/descend-prompt.md", reflect.TypeOf(brainstormOut{}), nil},
		{"super-design/coverage-canon-prompt.md", reflect.TypeOf(CoverageCanonResult{}), nil},
		{"super-design/coverage-union-prompt.md", reflect.TypeOf(CoverageUnionResult{}), nil},
		{"super-design/coverage-apply-prompt.md", reflect.TypeOf(coverageApplied{}), nil},
		{"super-design/design-fix-prompt.md", reflect.TypeOf(fixOut{}), nil},
		{"super-code/sweep-prompt.md", sweepAgent, nil},
		{"super-code/final-review-prompt.md", reflect.TypeOf(FinalReview{}), []string{"Blocking", "Should-fix"}},
		{"super-code/rebase-prompt.md", reflect.TypeOf(codeRebaseOut{}), []string{"rebased"}},
		{"super-auto/conflict-agent-prompt.md", reflect.TypeOf(topConflictOut{}), nil},
		{"super-auto/sweep-fix-prompt.md", reflect.TypeOf(sweepFixSubmission{}), nil},
		// Hand assembly returns an empty object; it has no field tags.
		{"super-roast/reporter-prompt.md", reflect.TypeOf(RoastReportResult{}), []string{"Blocking", "Should-fix", "clean"}},
		{"super-roast/triage-prompt.md", reflect.TypeOf(RoastTriageResult{}), nil},
		{"super-roast/dedupe-prompt.md", reflect.TypeOf(RoastDedupeGroups{}), []string{"Blocking", "Should-fix", "Nit", "FYI"}},
		{"super-roast/identity-judge-prompt.md", reflect.TypeOf(RoastIdentityVote{}), []string{"yes", "no", "uncertain"}},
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

// TestGitWritingPromptsBlockedAndDoneLast pins the blocked and last-action
// text of the git-writing task prompts: the implementer prompt (also the Fix
// prompt) and the rebase prompt. Neither output contract offers a blocked
// status; every BLOCKED_* outcome is `wf failed --class blocked`; a refusal is
// never bypassed or retried; `wf done` is the agent's last action; and the
// rebase starts by resetting the branch to the accepted head.
func TestGitWritingPromptsBlockedAndDoneLast(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	read := func(f string) string {
		raw, err := os.ReadFile(filepath.Join(skills, f))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	section := func(body, head string) string {
		_, rest, ok := strings.Cut(body, "\n"+head+"\n")
		if !ok {
			t.Fatalf("no %q section", head)
		}
		if i := strings.Index(rest, "\n## "); i >= 0 {
			rest = rest[:i]
		}
		return rest
	}
	shared := []string{
		"Every `BLOCKED_*` outcome",
		"`wf failed --class blocked --reason",
		"BLOCKED_AUTH",
		"Never bypass or retry a refusal yourself",
		"do not run it again",
		"do not resubmit",
		"run the same command with `wf validate` in place of `wf done`",
		"A `wf done` that exits 5 has spent your attempt",
		"is your last action",
		// The refused-vs-ran-and-failed rule (escalation-and-recovery D1, D3) and
		// the sandbox escalation rule that replaced item 80's never-escalate rule.
		"**Ran and failed:**",
		"`wf failed --class transient`",
		"**When the sandbox blocks a command the task needs, request escalation**",
		"pass `--escalated '<command>: <reason>: <outcome>'` to the `wf done` or\n  `wf failed` that ends the unit",
		"If escalation is refused, that",
		"A refused `wf` command that says your attempt is still open tells you what to do: do it and run it\nagain; never re-run a command that was accepted.",
	}
	impl := read("super-code/implementer-prompt.md")
	rebase := read("super-code/rebase-prompt.md")
	for name, body := range map[string]string{"implementer": impl, "rebase": rebase} {
		for _, want := range shared {
			if !strings.Contains(body, want) {
				t.Errorf("%s prompt missing %q", name, want)
			}
		}
	}

	// Implement and Fix: neither return line offers a blocked status.
	implReturn := section(impl, "## Report")
	implReturn = implReturn[strings.Index(implReturn, "Then return:"):]
	fixReturn := section(impl, "## Fix pass")
	fixReturn = fixReturn[strings.Index(fixReturn, "Return:"):]
	for name, ret := range map[string]string{"implement": implReturn, "fix": fixReturn} {
		if !strings.Contains(ret, "is not returned: it goes") || !strings.Contains(ret, "`wf failed --class blocked`") {
			t.Errorf("%s return does not route a blocked outcome to wf failed --class blocked:\n%s", name, ret)
		}
		if strings.Contains(ret, "blockerBead") || strings.Contains(ret, "IMPLEMENTED or BLOCKED") || strings.Contains(ret, "FIXED (or BLOCKED") {
			t.Errorf("%s return still offers a blocked status:\n%s", name, ret)
		}
	}
	if last := section(impl, "## Last action"); !strings.Contains(last, "In both jobs, `wf done`") || !strings.Contains(last, "no commit, amend, rebase, reset or edit") {
		t.Errorf("implementer Last action section does not make wf done the last action in both jobs:\n%s", last)
	}

	// Rebase: the workflow (RebaseReset) checks BRANCH is at HEAD, and the first
	// step only confirms it; the agent runs no destructive git command (spw-714);
	// HEAD is an input; the output contract offers rebased and superseded (item
	// 84); a conflict, and an empty rebase whose change did not land, fail
	// blocked, after the agent ends its own unresolved rebase.
	if !strings.Contains(section(rebase, "## Inputs"), "[HEAD]") {
		t.Error("rebase prompt Inputs do not name [HEAD]")
	}
	proc := section(rebase, "## Procedure")
	first, _, _ := strings.Cut(strings.TrimSpace(proc), "\n2. ")
	if !strings.HasPrefix(first, "1. The workflow has checked that `[BRANCH]` is checked out at [HEAD]") || !strings.Contains(first, "`git rev-parse HEAD` prints [HEAD]") {
		t.Errorf("rebase step 1 does not confirm the workflow's check of [HEAD]:\n%s", first)
	}
	for _, cmd := range []string{"git reset --hard", "git checkout --", "git clean", "git branch -D"} {
		if strings.Contains(proc, cmd) {
			t.Errorf("the rebase procedure asks the agent to run %s; nothing in the rebase discards work", cmd)
		}
	}
	// The verbs and reason prefixes the run depends on, not the prose around them.
	for _, want := range []string{"`git rebase --abort`", "wf failed --class blocked", "\"BLOCKED_CONFLICT:", "\"BLOCKED_BUILD:", "\"BLOCKED_EMPTY:", "status `superseded`"} {
		if !strings.Contains(proc, want) {
			t.Errorf("rebase procedure missing %q", want)
		}
	}
	contract := section(rebase, "## Output contract")
	if !strings.Contains(contract, "`status`: `rebased`, or `superseded`") || !strings.Contains(contract, "There is no blocked status") || strings.Contains(contract, "`blocked`") || strings.Contains(contract, "`reason`") {
		t.Errorf("rebase output contract still offers a blocked status:\n%s", contract)
	}
}

// TestBlockerBeadHasOneOwner pins the single owner of a blocked task's blocker
// bead: the task definition's Blocker state files it (keyed `blocker: {id}`,
// from the blocked cause), so no task prompt files one of its own. The
// implementer (also Fix) and rebase prompts report `wf failed --class blocked`
// with the cause and never run bd create; the reviewer and triage prompts
// write no bead at all.
func TestBlockerBeadHasOneOwner(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	read := func(f string) string {
		raw, err := os.ReadFile(filepath.Join(skills, f))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, f := range []string{"implementer-prompt.md", "rebase-prompt.md", "task-reviewer-prompt.md", "triage-prompt.md"} {
		body := read("super-code/" + f)
		for _, l := range strings.Split(body, "\n") {
			if strings.Contains(l, "bd create") && !strings.Contains(l, "Never file a blocker bead yourself (no `bd create`)") {
				t.Errorf("%s still tells its agent to file a bead: %q", f, l)
			}
		}
	}
	impl := read("super-code/implementer-prompt.md")
	for _, want := range []string{
		"Never file a blocker bead yourself (no `bd create`): the run files one per blocked task, with your\n`--reason` as its cause, verbatim.",
		"`wf failed --class blocked --reason \"<BLOCKED_*>: <the cause>\"`",
		"the run files the blocker bead for a blocked task, never you.",
	} {
		if !strings.Contains(impl, want) {
			t.Errorf("implementer prompt missing %q", want)
		}
	}
	// The engine side: Blocker's one exit files the keyed blocker bead. The
	// close edges' verify-elsewhere follow-ups (spw-x5r A1) are not blocker
	// beads; their keys are pinned to verify-for so nothing else hides there.
	filed := 0
	for _, st := range wf.Inspect(taskChild().Def()).States {
		for _, e := range st.Edges {
			for _, eff := range e.Effects {
				if strings.HasPrefix(eff, "bd.create key=bd/verify-for:{epic}/") {
					continue
				}
				if strings.HasPrefix(eff, "bd.create") {
					if st.Name != "Blocker" {
						t.Errorf("edge %s -> %s files a bead (%s); only Blocker owns the blocker bead", st.Name, e.To, eff)
					}
					filed++
				}
			}
		}
	}
	if filed != 1 {
		t.Errorf("the task definition files %d beads, want exactly one (Blocker's)", filed)
	}
}

func TestConflictPromptRetryContract(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	raw, err := os.ReadFile(filepath.Join(skills, "super-auto/conflict-agent-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, required := range []string{"fresh unit", "retry budget", "workflow journal <run>", "submitted outputs and refusal reasons", "git merge --abort", "git status --porcelain", "git rev-parse -q --verify MERGE_HEAD", "including both parents", "Only evidenced true"} {
		if !strings.Contains(body, required) {
			t.Errorf("conflict prompt missing %q", required)
		}
	}
	if strings.Contains(body, "Dispatched once") {
		t.Error("conflict prompt promises a single dispatch")
	}
}

// The coordinator text and the task reviewer carry the same refusal rules as
// the git-writing briefs (escalation-and-recovery D1, D3): refused is not
// ran-and-failed, a sandbox block is escalated and each escalation recorded, a
// refused escalation stays a refusal, a refused wf command is fixed and run
// again, and one child's failure never holds its siblings.
func TestRefusalRulesInCoordinatorText(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	for file, wants := range map[string][]string{
		"super-code/coordinator-card.md": {"Ran and failed:",
			"A child checks its output with `validate` before `done`; a refused `done` spends that attempt. Never re-run a command that was accepted. A failed attempt is the engine's to retry, and the coordinator never reruns `done` for a child.",
			"One child's failure belongs to that child; never hold or pause sibling children over it."},
		"super-code/coordinator-workflow.md": {"Refused is not ran-and-failed.", "requests escalation",
			"Each escalation is recorded in the run report (command, reason, outcome)", "each sandbox escalation an agent or the coordinator reports (command, reason, outcome)",
			"If escalation is refused, that is still a blocked failure",
			"A child checks its output with `validate` before `done`; a refused `done`\n   spends that attempt. Never re-run a command that was accepted. A failed attempt is the\n   engine's to retry, and the coordinator never reruns `done` for a child.",
			"One task's failure belongs to that task: never\n   hold or pause sibling tasks over it."},
		"super-code/task-reviewer-prompt.md": {"When the sandbox, the harness or an approvals reviewer blocks a check you need, request escalation", "refused is a permission refusal, not INVALID", "pass `--escalated '<command>: <reason>: <outcome>'` to your `wf done` for each one", "If escalation is refused, or no escalation is offered, the review cannot happen", "that is a blocked failure, not INVALID", "`wf failed --class blocked --reason \"BLOCKED_AUTH: <the refused escalation, verbatim>\"`", "run the same command with `wf validate` in place of `wf done`"},
		"super-code/coordinator.js":          {"REQUEST ESCALATION", "list each escalation (command, reason, outcome) in your report", "if escalation is refused, that is still a refusal"},
	} {
		raw, err := os.ReadFile(filepath.Join(skills, file))
		if err != nil {
			t.Fatal(err)
		}
		flat := strings.Join(strings.Fields(string(raw)), " ")
		for _, want := range wants {
			if !strings.Contains(string(raw), want) && !strings.Contains(flat, want) {
				t.Errorf("%s lacks %q", file, want)
			}
		}
	}
	// The escalation rule is the child's: the engine carries it in the
	// Finishing block of every fetched prompt, and the card names the same
	// rule in the same words.
	r := newTopRun(t)
	reg := wf.NewAdapters()
	if err := reg.Register(r.world); err != nil {
		t.Fatal(err)
	}
	x := wf.NewEngine(wf.MemJournal(), reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: r.skills, Defs: []*wf.Def{fakedDefinition()}, Harness: "claude"})
	run, err := x.Run(fakedDefinition(), r.params, Options{Autonomous: true})
	if err != nil {
		t.Fatal(err)
	}
	ins, err := x.HandOut(run, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(ins) == 0 || ins[0].Kind != wf.InstructionAgent {
		t.Fatalf("no agent unit was handed out: %+v", ins)
	}
	prompt, err := x.Prompt(run, ins[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	const rule, refusedRule = "When the sandbox blocks a command the task needs, request escalation", "If escalation is refused, that is still"
	_, finishing, ok := strings.Cut(prompt, "## Finishing")
	if !ok || !strings.Contains(finishing, rule) || !strings.Contains(finishing, refusedRule) || !strings.Contains(finishing, "--escalated '<command>: <reason>: <outcome>'") {
		t.Fatalf("the fetched prompt's Finishing block lacks the sandbox escalation rule:\n%s", finishing)
	}
	if card, err := os.ReadFile(filepath.Join(skills, "super-code/coordinator-card.md")); err != nil || !strings.Contains(string(card), "\n- "+rule) || !strings.Contains(string(card), refusedRule) {
		t.Errorf("coordinator-card.md lacks the prompt's escalation rule %q (%v)", rule, err)
	}
	// The fix-and-rerun rule covers only a refusal that leaves the attempt
	// open: an exit 5 without the still-open line stands as final, so no wf
	// text offers a rerun of every refused wf command.
	for _, file := range []string{"super-code/coordinator-card.md", "super-code/coordinator-workflow.md", "super-code/task-reviewer-prompt.md", "super-code/implementer-prompt.md", "super-code/rebase-prompt.md"} {
		raw, err := os.ReadFile(filepath.Join(skills, file))
		if err != nil {
			t.Fatal(err)
		}
		flat := strings.Join(strings.Fields(string(raw)), " ")
		if strings.Contains(flat, "Never request sandbox escalation") {
			t.Errorf("%s keeps the old no-escalation rule", file)
		}
		for _, unscoped := range []string{"A refused `wf` command tells you what to fix", "A refused `wf` command (its stderr says what was wrong) tells you what to fix", "A refused command tells you what to fix", "a refusal without that line stands as final: report it and stop"} {
			if strings.Contains(flat, unscoped) {
				t.Errorf("%s offers a rerun of every refused wf command: %q", file, unscoped)
			}
		}
	}
}

// TestStepPromptsAskForNoDestructiveCommand sweeps every super-* agent prompt
// for a destructive command: discarding git state (reset --hard, clean,
// branch -D, checkout --) or deleting files (rm -r, rm -f). Harness approval
// policies refuse them, so they are workflow steps, never model actions
// (spw-714). A line that forbids one ("never run ...") is allowed.
func TestStepPromptsAskForNoDestructiveCommand(t *testing.T) {
	t.Parallel()
	destructive := regexp.MustCompile(`git reset --hard|git clean\b|git branch -D|git checkout -- |\brm -(r|f|rf|fr)\b`)
	var files []string
	for _, pat := range []string{"super-*/*prompt*.md", "super-*/scout-prompts*.md"} {
		m, err := filepath.Glob(filepath.Join(skillsRootDir(t), pat))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 10 {
		t.Fatalf("found only %d step prompts: %v", len(files), files)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if destructive.MatchString(line) && !strings.Contains(strings.ToLower(line), "never") {
				t.Errorf("%s:%d asks the agent to run a destructive command: %s", filepath.Base(f), i+1, strings.TrimSpace(line))
			}
		}
	}
}
