package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// agentsRuleRel is where install writes the repo-scoped markdown rule for
// Antigravity/agent harnesses: it uses only relative repo paths, so it is
// committed alongside the installed skills and AGENTS.md.
const agentsRuleRel = ".agents/rules/super-workflow.md"

const (
	agentsRuleBeginMarker = "<!-- superpowers:agents-rule -->"
	agentsRuleEndMarker   = "<!-- /superpowers:agents-rule -->"
)

const agentsRuleContent = agentsRuleBeginMarker + `
# Super-workflow session authorization

Sessions working in this repository on a ` + "`.superpowers/bin/super`" + ` workflow run are explicitly authorized to execute:

- ` + "`.superpowers/bin/super`" + ` commands (` + "`run`" + `, ` + "`next`" + `, ` + "`wf ...`" + `, ` + "`install`" + `, ` + "`models`" + `, ` + "`eval`" + `)
- Plain ` + "`git`" + ` commands on run branches and worktrees (` + "`git status`" + `, ` + "`git add`" + `, ` + "`git commit -m \"...\"`" + `, ` + "`git rebase`" + `, ` + "`git diff`" + `, ` + "`git log`" + `, ` + "`git rev-parse`" + `, ` + "`git merge --abort`" + `)
- The repository's configured build and test commands inside run worktrees

Never push to remotes, modify the base branch outside an explicit finish decision, or modify global harness settings.
` + agentsRuleEndMarker + "\n"

func ownedAgentsRule(have string) bool {
	return strings.HasPrefix(have, agentsRuleBeginMarker+"\n")
}

type agentsRuleWrite struct {
	file, content string
	change        bool
}

func planAgentsRule(repo string) (agentsRuleWrite, error) {
	if err := confined(repo, agentsRuleRel); err != nil {
		return agentsRuleWrite{}, err
	}
	file := filepath.Join(repo, agentsRuleRel)
	have, err := readOptional(file)
	switch {
	case err != nil:
		return agentsRuleWrite{}, err
	case have != "" && have != agentsRuleContent && !ownedAgentsRule(have):
		return agentsRuleWrite{}, fmt.Errorf("install changed nothing: %s exists and was not written by install; move or remove it and re-run install", agentsRuleRel)
	}
	return agentsRuleWrite{file: file, content: agentsRuleContent, change: have != agentsRuleContent}, nil
}
