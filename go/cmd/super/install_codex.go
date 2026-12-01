package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// uninstallVerb is `.superpowers/bin/super uninstall --from <repo>`.
const uninstallVerb = "uninstall"

// codexRuleRel is where install writes the Codex rule for the binary it
// installs, relative to the repo: Codex loads it as the repo's project rules.
// It names the binary's absolute path, so it is ignored, never committed.
const codexRuleRel = ".codex/rules/super-workflow.rules"

// codexRule is the Codex project rule for the binary installed in repo, and
// its file.
func codexRule(repo string) (file, rule string, err error) {
	file, rule, ok, err := config().CodexProjectRule(repo)
	if err == nil && !ok {
		err = errors.New("the binary's wiring names no installed binary")
	}
	return file, rule, err
}

// ownedCodexRule is whether have is a rules file install wrote: it starts
// with the comment line every engine rule starts with.
func ownedCodexRule(have, rule string) bool {
	header, _, _ := strings.Cut(rule, "\n")
	return strings.HasPrefix(have, header+"\n")
}

// codexRuleWrite is the Codex project rule install would write for the
// binary installed in repo: its file and content, and whether the file
// differs. A rules file install did not write is the project's, and install
// refuses to replace it; it checks that before writing anything.
type codexRuleWrite struct {
	file, rule string
	change     bool
}

func planCodexRule(repo string) (codexRuleWrite, error) {
	if err := confined(repo, codexRuleRel); err != nil {
		return codexRuleWrite{}, err
	}
	file, rule, err := codexRule(repo)
	if err != nil {
		return codexRuleWrite{}, err
	}
	have, err := readOptional(file)
	switch {
	case err != nil:
		return codexRuleWrite{}, err
	case have != "" && have != rule && !ownedCodexRule(have, rule):
		return codexRuleWrite{}, fmt.Errorf("install changed nothing: %s exists and was not written by install; move or remove it and re-run install", codexRuleRel)
	}
	return codexRuleWrite{file, rule, have != rule}, nil
}

// uninstall removes what install put in the repo outside git: the Codex
// project rule and the binary. The committed skills, their manifest,
// .agents/rules/super-workflow.md, and the git-authority section stay: they
// are the project's history, removed by a commit.
func uninstall(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(uninstallVerb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "the repository to uninstall from")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *from == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: super uninstall --from <repo>")
		return 2
	}
	removed, err := uninstallFrom(*from)
	for _, p := range removed {
		fmt.Fprintln(stdout, "removed "+p)
	}
	if err != nil {
		fmt.Fprintf(stderr, "uninstall: %v\n", err)
		return 6
	}
	fmt.Fprintln(stdout, "uninstall leaves the committed skills, "+installManifest+", "+agentsRuleRel+" and the git-authority section: remove them with a commit if the project no longer wants them.")
	return 0
}

// uninstallFrom removes the Codex project rule install wrote and the
// installed binary from repo, and returns what it removed, relative to repo.
// A rules file install did not write is kept.
func uninstallFrom(repo string) ([]string, error) {
	var removed []string
	if err := confined(repo, codexRuleRel); err != nil {
		return nil, err
	}
	file, rule, err := codexRule(repo)
	if err != nil {
		return nil, err
	}
	have, err := readOptional(file)
	if err != nil {
		return nil, err
	}
	if have != "" {
		if !ownedCodexRule(have, rule) {
			return nil, fmt.Errorf("%s: was not written by install; uninstall changed nothing", codexRuleRel)
		}
		if err := os.Remove(file); err != nil {
			return nil, err
		}
		removed = append(removed, codexRuleRel)
		for _, d := range []string{".codex/rules", ".codex"} { // left empty by the removal
			if os.Remove(filepath.Join(repo, d)) != nil {
				break
			}
		}
	}
	if err := confined(repo, installBinPath); err != nil {
		return removed, err
	}
	switch err := os.Remove(filepath.Join(repo, installBinPath)); {
	case err == nil:
		removed = append(removed, installBinPath)
	case !errors.Is(err, os.ErrNotExist):
		return removed, err
	}
	return removed, nil
}
