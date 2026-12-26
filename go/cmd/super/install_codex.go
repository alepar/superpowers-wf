package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

type uninstallAssetsPlan struct {
	present    bool
	assetsPath string
	removes    []string
}

func planUninstallAssets(repo string) (uninstallAssetsPlan, error) {
	if err := confined(repo, installAssetsDir); err != nil {
		return uninstallAssetsPlan{}, err
	}
	assetsPath := filepath.Join(repo, installAssetsDir)
	st, err := os.Lstat(assetsPath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return uninstallAssetsPlan{}, nil
	case err != nil:
		return uninstallAssetsPlan{}, err
	case !st.IsDir():
		return uninstallAssetsPlan{}, fmt.Errorf("%s: was not written by install; uninstall changed nothing", installAssetsDir)
	}
	old, haveManifest, err := readAssetsManifest(repo, installAssetsDir)
	if err != nil {
		return uninstallAssetsPlan{}, err
	}
	if !haveManifest {
		return uninstallAssetsPlan{}, fmt.Errorf("%s: was not written by install; uninstall changed nothing", installAssetsDir)
	}
	var removes []string
	for _, rel := range slices.Sorted(maps.Keys(old.Files)) {
		if err := confined(repo, installAssetsDir+"/"+rel); err != nil {
			return uninstallAssetsPlan{}, err
		}
		e := old.Files[rel]
		p := filepath.Join(assetsPath, filepath.FromSlash(rel))
		info, err := os.Lstat(p)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return uninstallAssetsPlan{}, err
		case info.Mode().IsRegular():
			have, err := os.ReadFile(p)
			if err != nil {
				return uninstallAssetsPlan{}, err
			}
			if e == (manifestEntry{SHA256: digest(have), Exec: isExec(info.Mode())}) {
				removes = append(removes, rel)
			}
		}
	}
	return uninstallAssetsPlan{
		present:    true,
		assetsPath: assetsPath,
		removes:    removes,
	}, nil
}

// uninstallFrom removes the Codex project rule install wrote, the installed
// binary, and the managed runtime assets from repo, and returns what it
// removed, relative to repo. Any unowned rules file or assets directory is
// refused before changing anything, and user-added or locally modified files
// inside a previously installed assets tree are preserved.
func uninstallFrom(repo string) ([]string, error) {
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
	if have != "" && !ownedCodexRule(have, rule) {
		return nil, fmt.Errorf("%s: was not written by install; uninstall changed nothing", codexRuleRel)
	}
	if err := confined(repo, installBinPath); err != nil {
		return nil, err
	}
	assetsPlan, err := planUninstallAssets(repo)
	if err != nil {
		return nil, err
	}

	var removed []string
	if have != "" {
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
	switch err := os.Remove(filepath.Join(repo, installBinPath)); {
	case err == nil:
		removed = append(removed, installBinPath)
	case !errors.Is(err, os.ErrNotExist):
		return removed, err
	}
	if assetsPlan.present {
		for _, rel := range assetsPlan.removes {
			if err := os.Remove(filepath.Join(assetsPlan.assetsPath, filepath.FromSlash(rel))); err != nil && !errors.Is(err, os.ErrNotExist) {
				return removed, err
			}
			pruneEmptyAssetDirs(assetsPlan.assetsPath, rel)
		}
		if err := os.Remove(filepath.Join(assetsPlan.assetsPath, installAssetsManifestName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		_ = os.Remove(assetsPlan.assetsPath)
		removed = append(removed, installAssetsDir+"/")
	}
	return removed, nil
}
