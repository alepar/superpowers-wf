package superauto

// Owns: the command-shape guard over the shipped prompt and skill files. A
// command a run's agent is shown or told to write is one plain line: no shell
// loop, no $(...) or variable expansion, no bash -c, and no sleep, since
// waiting is the blocking `next` or the harness's own background notification.
// Permission checkers refuse those shapes outright, which stops unattended runs.
// Does not: scan engine-printed command templates (the engine's own guard) or
// the scripts the engine runs itself, which no agent types.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// commandShapeDirs are the skill directories whose files the binary's runs
// hand to agents or that a unit reaches from them: the driver skills, the
// finish hook's analyst, brainstorming (RootBrainstorm invokes it, even
// autonomously) and the skills brainstorming calls on, using-git-worktrees and
// finishing-a-development-branch. No run prompt points a unit at the other
// plugin skills, which serve interactive sessions.
var commandShapeDirs = []string{
	"skills/super-auto", "skills/super-code", "skills/super-design",
	"skills/super-roast", "skills/upstream-feedback",
	"skills/brainstorming", "skills/using-git-worktrees", "skills/finishing-a-development-branch",
}

// commandShapeExempt are files in those directories that no run hands to an
// agent, with the reason.
var commandShapeExempt = map[string]string{
	"skills/super-code/MAINTENANCE.md":           "maintainer history, never handed to an agent",
	"skills/super-code/coordinator-workflow.md":  "the legacy script coordinator; the binary drives runs",
	"skills/super-code/coordinator-subagents.md": "the legacy script coordinator; the binary drives runs",
	"skills/super-code/coordinator-card.md":      "the legacy script coordinator; the binary drives runs",
}

// commandShapes are the refused shapes, matched inside command text only.
var commandShapes = []struct {
	name string
	re   *regexp.Regexp
}{
	{"shell loop", regexp.MustCompile(`\b(?:while|until|for)\b[^;\n]*;\s*do\b`)},
	{"command substitution", regexp.MustCompile(`\$\(`)},
	{"variable expansion", regexp.MustCompile(`\$\{?[A-Za-z_]`)},
	{"shell -c", regexp.MustCompile(`\b(?:bash|sh|zsh)\s+-c\b`)},
	{"shell conditional", regexp.MustCompile(`\bif\s+\[[^\n]*;\s*then\b`)},
	{"sleep (a wait loop)", regexp.MustCompile(`\bsleep\s+[0-9]`)},
}

var (
	fenceRE       = regexp.MustCompile("(?ms)^[ \\t]*```.*?^[ \\t]*```")
	inlineCodeRE  = regexp.MustCompile("`(?:[^`\\n]|\\n[^\\S\\n]*\\S)+?`")
	singleQuoteRE = regexp.MustCompile(`'[^'\n]*'`)
)

// commandSpans returns the command text of a markdown file with the line each
// span starts on: fenced blocks, indented blocks that follow a blank line, and
// inline code (which may wrap inside a paragraph). Single-quoted text is
// blanked: the shell expands nothing there (a jq program's $var, say).
func commandSpans(text string) (spans []string, lines []int) {
	add := func(start int, s string) {
		spans = append(spans, singleQuoteRE.ReplaceAllString(s, "''"))
		lines = append(lines, strings.Count(text[:start], "\n")+1)
	}
	rest := []byte(text)
	for _, m := range fenceRE.FindAllStringIndex(text, -1) {
		add(m[0], text[m[0]:m[1]])
		for i := m[0]; i < m[1]; i++ {
			if rest[i] != '\n' {
				rest[i] = ' '
			}
		}
	}
	all := strings.Split(string(rest), "\n")
	off, prevBlank := 0, true
	for i := 0; i < len(all); i++ {
		if prevBlank && strings.HasPrefix(all[i], "    ") && strings.TrimSpace(all[i]) != "" {
			start := off
			var b strings.Builder
			for ; i < len(all) && (strings.HasPrefix(all[i], "    ") || strings.TrimSpace(all[i]) == ""); i++ {
				b.WriteString(all[i] + "\n")
				off += len(all[i]) + 1
			}
			add(start, b.String())
			prevBlank = true
			i--
			continue
		}
		prevBlank = strings.TrimSpace(all[i]) == ""
		off += len(all[i]) + 1
	}
	for _, m := range inlineCodeRE.FindAllStringIndex(string(rest), -1) {
		add(m[0], text[m[0]:m[1]])
	}
	return spans, lines
}

// guardCommandShapes returns one line per refused shape in a shipped file.
func guardCommandShapes(t *testing.T, root string) []string {
	t.Helper()
	var bad []string
	guardFiles(t, root, commandShapeDirs, func(rel string, lines []string) {
		if !strings.HasSuffix(rel, ".md") || commandShapeExempt[rel] != "" {
			return
		}
		spans, at := commandSpans(strings.Join(lines, "\n"))
		for i, s := range spans {
			for _, sh := range commandShapes {
				if sh.re.MatchString(s) {
					bad = append(bad, rel+":"+strconv.Itoa(at[i])+": "+sh.name+": "+strings.Join(strings.Fields(s), " "))
					break
				}
			}
		}
	})
	slices.Sort(bad)
	return bad
}

func TestCommandShapeGuard(t *testing.T) {
	if bad := guardCommandShapes(t, guardRepoRoot); len(bad) != 0 {
		t.Errorf("shipped prompts show commands a permission checker refuses; write one plain command per line, with absolute paths and no wait loop:\n%s", strings.Join(bad, "\n"))
	}
}

func TestCommandShapeGuardPlanted(t *testing.T) {
	root := guardPlant(t, map[string]string{
		"skills/super-code/new-prompt.md": "Wait with `until test -f done.txt; do sleep 5; done`.\n\n" +
			"Run it under `$TMPDIR/base`, then\n`git log $(git merge-base\n  HEAD main)..HEAD`.\n\n" +
			"```\nbash -c 'make test'\n```\n\n" +
			"Text.\n\n    sleep 30\n",
		// Allowed: single-quoted jq variables, placeholders, prose and an exempt file.
		"skills/super-design/ok-prompt.md": "Run `jq -r --arg id '<id>' 'select(.id == $id)' \"[FILE]\"`; do not loop.\n" +
			"Check with `kill -0 <pid>`, then wait for the notification. Costs $5 while it runs.\n\n" +
			"- a list item\n    continued; do not sleep 5 minutes here\n",
		"skills/super-code/coordinator-workflow.md": "`for i in $(seq 3); do sleep 1; done`\n",
	})
	got := guardCommandShapes(t, root)
	want := []string{
		"skills/super-code/new-prompt.md:1: shell loop: `until test -f done.txt; do sleep 5; done`",
		"skills/super-code/new-prompt.md:13: sleep (a wait loop): sleep 30",
		"skills/super-code/new-prompt.md:3: variable expansion: `$TMPDIR/base`",
		"skills/super-code/new-prompt.md:4: command substitution: `git log $(git merge-base HEAD main)..HEAD`",
		"skills/super-code/new-prompt.md:7: shell -c: ``` bash -c '' ```",
	}
	slices.Sort(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("planted guard hits:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
