package superauto

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Run records live under the git-ignored {records}; a prompt that binds a
// records path and tells the agent to commit it sends the agent after a file
// git will not take. The guard walks every registered definition, finds each
// prompt file and the tokens it binds to a {records} path, and fails on any
// clause (split at ". " and "; ") that names such a token and tells the agent
// to commit. Specs and other
// design artifacts are bound under the worktree, so their commit instructions
// are not touched.

var (
	boundPathRE    = regexp.MustCompile(regexp.QuoteMeta(SkillPrompt("")) + `([A-Za-z0-9_./-]*[A-Za-z0-9_])`)
	boundRecordsRE = regexp.MustCompile(`^bound ([A-Z][A-Z0-9_]*) = .*\{records\}`)
	// commitVerbRE is commit as an instruction ("commit it", "commit the ledger",
	// "is committed"), not the noun ("the base commit") or an adjective.
	commitVerbRE  = regexp.MustCompile("(?i)\\bcommit\\s+(it|them|that|this|the|any|every|all|only|on|in|\\[|`)|\\b(is|are|be) committed")
	clauseSplitRE = regexp.MustCompile(`[.;] `)
)

// guardPromptBinding is one prompt file and the inputs a state binds for it.
type guardPromptBinding struct {
	prompt string // skills-relative path
	inputs []string
}

func guardPromptBindings() []guardPromptBinding {
	var out []guardPromptBinding
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			for _, p := range append(slices.Clone(s.PromptCandidates), s.Prompt) {
				if m := boundPathRE.FindStringSubmatch(p); m != nil {
					out = append(out, guardPromptBinding{m[1], s.Inputs})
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
	return out
}

// guardCommitRecordsPath returns one line per prompt line (under skillsDir) that
// names a token bound to a {records} path and says to commit.
func guardCommitRecordsPath(t *testing.T, skillsDir string, bindings []guardPromptBinding) []string {
	t.Helper()
	var bad []string
	seen := map[string]bool{}
	for _, b := range bindings {
		var tokens []string
		for _, in := range b.inputs {
			if m := boundRecordsRE.FindStringSubmatch(in); m != nil {
				tokens = append(tokens, "["+m[1]+"]")
			}
		}
		if len(tokens) == 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(skillsDir, filepath.FromSlash(b.prompt)))
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, clause := range clauseSplitRE.Split(line, -1) {
				if !commitVerbRE.MatchString(clause) {
					continue
				}
				for _, tok := range tokens {
					key := b.prompt + ":" + tok + ":" + clause
					if strings.Contains(clause, tok) && !seen[key] {
						seen[key] = true
						bad = append(bad, b.prompt+":"+strconv.Itoa(i+1)+": "+tok+" is bound under {records} but is told to be committed: "+strings.TrimSpace(clause))
					}
				}
			}
		}
	}
	return bad
}

func TestNoReachablePromptCommitsARecordsPath(t *testing.T) {
	t.Parallel()
	bindings := guardPromptBindings()
	if len(bindings) == 0 {
		t.Fatal("no prompt bindings found; the test matched nothing")
	}
	if bad := guardCommitRecordsPath(t, filepath.Join(guardRepoRoot, "skills"), bindings); len(bad) != 0 {
		t.Errorf("prompts that tell the agent to commit a {records} path:\n%s", strings.Join(bad, "\n"))
	}
}

func TestCommitRecordsGuardPlanted(t *testing.T) {
	t.Parallel()
	dir := guardPlant(t, map[string]string{
		"x/a-prompt.md": "Append to [LEDGER] and commit it.\nCommit the spec [SPEC].\nRead [LEDGER]; commit the spec.\nThe base commit, then write [LEDGER].\n",
	})
	got := guardCommitRecordsPath(t, dir, []guardPromptBinding{{
		prompt: "x/a-prompt.md",
		inputs: []string{"bound LEDGER = {records}/ledger.md", "bound SPEC = {workspace}/{integrationWorktree}/docs/s.md"},
	}})
	if len(got) != 1 || !strings.HasPrefix(got[0], "x/a-prompt.md:1: [LEDGER]") {
		t.Fatalf("violations %v, want exactly the [LEDGER] commit line", got)
	}
}
