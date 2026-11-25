package superauto

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// trackerClass is a kind of tracker write a rule can forbid and a prompt can
// instruct.
type trackerClass string

const (
	classClaim  trackerClass = "claim"
	classClose  trackerClass = "close"
	classStatus trackerClass = "status change"
	classAny    trackerClass = "any tracker write"
)

// trackerActions are the ways a prompt names a tracker write, as a bd command
// or as prose directing the same write ("close the children it was given"),
// each with the classes it falls in.
var trackerActions = []struct {
	re      *regexp.Regexp
	classes []trackerClass
	prose   bool
}{
	{regexp.MustCompile("bd update[^`]*(--claim|--status[ =]in_progress)"), []trackerClass{classClaim, classStatus, classAny}, false},
	{regexp.MustCompile("bd update[^`]*--status"), []trackerClass{classStatus, classAny}, false},
	{regexp.MustCompile(`bd close\b`), []trackerClass{classClose, classStatus, classAny}, false},
	{regexp.MustCompile(`bd reopen\b`), []trackerClass{classStatus, classAny}, false},
	{regexp.MustCompile(`bd (create|update|dep|label|delete|set-state)\b`), []trackerClass{classAny}, false},
	// Prose: an imperative (the base form; "the engine closes the task"
	// describes, it does not direct) whose object is a tracker item.
	{regexp.MustCompile(`(?i)\bclose\s+(the|its|each|every|all|any|this|that|these|those|a)\s+(\w+\s+)?(children|child|beads?|tasks?|epics?|subepics?|parent|issues?)\b`), []trackerClass{classClose, classStatus, classAny}, true},
	{regexp.MustCompile(`(?i)\bclaim\s+(the|its|each|every|all|any|this|that|these|those|a)\s+(\w+\s+)?(children|child|beads?|tasks?|epics?|subepics?|parent|issues?)\b`), []trackerClass{classClaim, classStatus, classAny}, true},
	{regexp.MustCompile(`(?i)\breopen\s+(the|its|each|every|all|any|this|that|these|those|a)\s+(\w+\s+)?(children|child|beads?|tasks?|epics?|subepics?|parent|issues?)\b`), []trackerClass{classStatus, classAny}, true},
	{regexp.MustCompile(`(?i)\b(change|set|update)\s+the\s+status\b`), []trackerClass{classStatus, classAny}, true},
}

// scopeStartRe ends a prohibition's reach: a clause boundary (a Markdown
// list item or paragraph, marked ¶ before wrapped prose is joined), or a
// contrast that turns from what is forbidden to what is directed ("never X,
// but run Y").
var scopeStartRe = regexp.MustCompile(`(?i)\. |; | — |¶|\bbut\b|\binstead\b|\bthen\b|\botherwise\b`)

// blockBoundaryRe is a Markdown paragraph break or the start of a list item.
var blockBoundaryRe = regexp.MustCompile(`\n[ \t]*\n|\n[ \t]*(?:[-*+]|\d+\.)[ \t]+`)

// notDirectedRe marks a clause that describes a consequence or a possibility
// rather than directing the agent ("lets the helper close the epic", "would
// close it"): prose actions in it are not directives. A bd command is.
var notDirectedRe = regexp.MustCompile(`(?i)\b(lets?|makes?|would|could|might|may|will|can)\b`)

// prohibitionRe marks a prohibition over the actions after it in its scope.
var prohibitionRe = regexp.MustCompile(`(?i)\b(never|do not|don't|must not|nor)\b`)

// trackerMentions are the prompt sentences that name a tracker write without
// directing the agent to make it, by file and a fragment of the sentence, each
// with why.
var trackerMentions = []struct{ file, fragment, why string }{
	{"super-code/planner-prompt.md", "the bead id remains the durable identity for every `bd` command", "says which id the commands use; the planner writes a plan file, not the tracker"},
}

// instructedAction is a tracker write a prompt directs: its file, its classes
// and the sentence that directs it.
type instructedAction struct {
	file, sentence string
	classes        []trackerClass
}

// readTrackerActions lists every tracker write text directs, each occurrence
// on its own: one with a prohibition ahead of it in its scope (from the last
// clause boundary or contrast before it) is forbidden, not directed, and a
// sentence trackerMentions lists for file directs nothing. used marks the
// mentions that matched.
func readTrackerActions(file, text string, used map[int]bool) []instructedAction {
	text = strings.Join(strings.Fields(blockBoundaryRe.ReplaceAllString(text, " ¶ ")), " ")
	var out []instructedAction
	for _, a := range trackerActions {
		for _, loc := range a.re.FindAllStringIndex(text, -1) {
			prefix := text[:loc[0]]
			if bs := scopeStartRe.FindAllStringIndex(prefix, -1); len(bs) > 0 {
				prefix = prefix[bs[len(bs)-1][1]:]
			}
			if prohibitionRe.MatchString(prefix) {
				continue
			}
			if a.prose && notDirectedRe.MatchString(prefix) {
				continue
			}
			start := strings.LastIndex(text[:loc[0]], ". ") + 1
			end := strings.Index(text[loc[1]:], ". ")
			if end < 0 {
				end = len(text) - loc[1]
			}
			sentence := strings.TrimSpace(strings.ReplaceAll(text[start:loc[1]+end], " ¶ ", " "))
			mentioned := false
			for i, m := range trackerMentions {
				if m.file == file && strings.Contains(sentence, m.fragment) {
					used[i], mentioned = true, true
				}
			}
			if !mentioned {
				out = append(out, instructedAction{file, sentence, a.classes})
			}
		}
	}
	return out
}

// The exception the rules grant a task's own prompt.
const promptException = " unless your task's prompt tells you to"

// forbiddenTrackerClasses is what rules forbids of this run's tracker items,
// clause by clause: in each sentence holding "never", the clause naming this
// run's tracker items is the run of list items before it whose verbs are
// tracker verbs ("claim", "close or change the status of"). A clause followed
// by promptException forbids nothing a task's prompt instructs.
func forbiddenTrackerClasses(t *testing.T, rules string) (forbidden []trackerClass) {
	t.Helper()
	const items = "this run's tracker items"
	for _, sentence := range strings.SplitAfter(rules, ". ") {
		if !strings.Contains(strings.ToLower(sentence), "never") {
			continue
		}
		for rest := sentence; ; {
			i := strings.Index(rest, items)
			if i < 0 {
				break
			}
			before, after := rest[:i], rest[i+len(items):]
			rest = after
			if strings.HasPrefix(after, promptException) {
				continue
			}
			var clause []string
			parts := strings.Split(before, ", ")
			for j := len(parts) - 1; j >= 0; j-- {
				w := strings.Fields(strings.TrimPrefix(parts[j], "or "))
				if len(w) == 0 || !slices.Contains([]string{"claim", "close", "change", "reopen", "create", "edit", "update"}, w[0]) {
					break
				}
				clause = append(clause, parts[j])
			}
			if len(clause) == 0 {
				t.Fatalf("cannot find the verbs that act on %q in %q", items, sentence)
			}
			c := strings.Join(clause, ", ")
			switch {
			case strings.Contains(c, "change the status"):
				forbidden = append(forbidden, classStatus)
			case strings.Contains(c, "change") || strings.Contains(c, "edit") || strings.Contains(c, "update") || strings.Contains(c, "create"):
				forbidden = append(forbidden, classAny)
			}
			if regexp.MustCompile(`\bclaim\b`).MatchString(c) {
				forbidden = append(forbidden, classClaim)
			}
			if regexp.MustCompile(`\bclose\b`).MatchString(c) {
				forbidden = append(forbidden, classClose)
			}
		}
	}
	return forbidden
}

// The classifier reads the rules' tracker clause as written: the exception
// clears it, its absence forbids claims, closes and status changes, and an
// unqualified "change" forbids every write.
func TestForbiddenTrackerClassesReadsTheClause(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		rules string
		want  []trackerClass
	}{
		{"Never use flags, claim, close or change the status of this run's tracker items unless your task's prompt tells you to, copy run state.", nil},
		{"Never use flags, claim, close or change the status of this run's tracker items, copy run state.", []trackerClass{classStatus, classClaim, classClose}},
		{"Never edit the workflow's lock, journal or state files, change this run's tracker items, bypass a sandbox.", []trackerClass{classAny}},
		{"Use only the commands it prints. A reported stop counts as success.", nil},
	} {
		if got := forbiddenTrackerClasses(t, c.rules); !slices.Equal(got, c.want) {
			t.Errorf("%q: forbids %v, want %v", c.rules, got, c.want)
		}
	}
}

// Each action is read on its own, with the prohibition's reach ending at a
// clause boundary or a contrast: paired fixtures, one directing a write and
// one forbidding it.
func TestReadTrackerActionsPairs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text string
		want []trackerClass // the classes directed, in any order, none when nil
	}{
		{"Never use bd close on the parent, but run bd close on the child.", []trackerClass{classClose}},
		{"Never use bd close on the parent.", nil},
		{"Demote it and close the children it was given.", []trackerClass{classClose}},
		{"Never close the children it was given.", nil},
		{"Never claim (`bd update --claim`), change the status of, or close the task bead.", nil},
		{"Claim the task with `bd update --claim`.", []trackerClass{classClaim}},
		{"Do not run `bd dep add`; instead run `bd update <id> --description`.", []trackerClass{classAny}},
		{"Do not run `bd dep add` or `bd create`.", nil},
		{"Never close, delete, retitle or re-plan any other bead.", nil},
		{"The engine then closes the task as a duplicate.", nil},
		{"Does the fix close the finding it answers?", nil},
		{"- Never close the parent\n- Close the child", []trackerClass{classClose}},
		{"- Never close the parent or\n  close the child", nil},
		{"Never close the parent.\n\nClose the child.", []trackerClass{classClose}},
		{"A bead outside the tree lets `bd epic close-eligible` close the epic mid-fix.", nil},
		{"A stale edge would close the task early.", nil},
		{"Set the status to blocked.", []trackerClass{classStatus}},
		{"Never set the status to blocked.", nil},
		{"Change the status of the bead to deferred.", []trackerClass{classStatus}},
	} {
		got := map[trackerClass]bool{}
		for _, a := range readTrackerActions("fixture.md", c.text, map[int]bool{}) {
			for _, cl := range a.classes {
				got[cl] = true
			}
		}
		for _, w := range c.want {
			if !got[w] {
				t.Errorf("%q: %s not directed; read %v", c.text, w, got)
			}
		}
		if c.want == nil && len(got) > 0 {
			t.Errorf("%q: read as directing %v, want nothing", c.text, got)
		}
	}
}

// shippedPromptTexts is the text of every shipped prompt, by path relative to
// root: the driver prompts and SKILL.md files, the coordinator card and the
// upstream-feedback analyst prompt.
func shippedPromptTexts(t *testing.T, root string) map[string]string {
	t.Helper()
	var paths []string
	for _, d := range []string{"super-auto", "super-code", "super-design", "super-roast"} {
		m, _ := filepath.Glob(filepath.Join(root, d, "*prompt*.md"))
		paths = append(paths, m...)
		paths = append(paths, filepath.Join(root, d, "SKILL.md"))
	}
	paths = append(paths, filepath.Join(root, "super-code", "coordinator-card.md"), filepath.Join(root, "upstream-feedback", "analyst-prompt.md"))
	out := map[string]string{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(raw)
	}
	return out
}

// trackerRuleViolations is every directed action a rule forbids: one line per
// rule constant, class and directing sentence.
func trackerRuleViolations(t *testing.T, rules map[string]string, actions []instructedAction) []string {
	t.Helper()
	var out []string
	for name, text := range rules {
		for _, class := range forbiddenTrackerClasses(t, text) {
			for _, a := range actions {
				if slices.Contains(a.classes, class) {
					out = append(out, name+" forbids this ("+string(class)+"), which "+a.file+" directs: "+a.sentence)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// No rule sentence an agent is given forbids a tracker write a shipped prompt
// directs: the rules for any agent (every issued prompt opens with them, and
// the coordinator's rules hold them) and the spawn-brief rules. Against the
// wording before the "unless your task's prompt tells you to" exception the
// same reading fails, on tracker-repair-prompt.md's prose close among others.
func TestNoRuleForbidsATrackerWriteAPromptInstructs(t *testing.T) {
	t.Parallel()
	root := realRoot(t)
	used := map[int]bool{}
	var actions []instructedAction
	for file, text := range shippedPromptTexts(t, root) {
		actions = append(actions, readTrackerActions(file, text, used)...)
	}
	if !slices.ContainsFunc(actions, func(a instructedAction) bool { return a.file == "super-design/decompose-prompt.md" }) {
		t.Fatal("no tracker write read from decompose-prompt.md, whose bd create and bd dep add the run depends on")
	}
	for i, m := range trackerMentions {
		if !used[i] {
			t.Errorf("trackerMentions[%d] (%s: %q) matches no sentence", i, m.file, m.fragment)
		}
	}
	for _, v := range trackerRuleViolations(t, map[string]string{"wf.RulesForAnyAgent": wf.RulesForAnyAgent, "wf.RulesForSpawnBrief": wf.RulesForSpawnBrief}, actions) {
		t.Error(v)
	}

	// The negative: without the exception, the rules forbid the prose close
	// tracker-repair-prompt.md directs, and the old spawn brief every write.
	old := map[string]string{
		"old RulesForAnyAgent":   "Never use flags that bypass a sandbox or approvals, claim, close or change the status of this run's tracker items, copy run state elsewhere.",
		"old RulesForSpawnBrief": "Never edit the workflow's lock, journal or state files, change this run's tracker items, bypass a sandbox or approvals, or start another agent CLI.",
	}
	got := trackerRuleViolations(t, old, actions)
	for _, want := range []string{
		"old RulesForAnyAgent forbids this (close), which super-design/tracker-repair-prompt.md directs",
		"old RulesForSpawnBrief forbids this (any tracker write), which super-design/decompose-prompt.md directs",
	} {
		if !slices.ContainsFunc(got, func(v string) bool { return strings.HasPrefix(v, want) }) {
			t.Errorf("against the old wording, no violation %q; got:\n%s", want, strings.Join(got, "\n"))
		}
	}
}
