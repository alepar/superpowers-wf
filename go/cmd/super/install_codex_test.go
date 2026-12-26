package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// install writes the Codex project rule for the binary it installs, naming
// that binary's absolute path, and uninstall removes the rule and the binary
// and nothing committed.
func TestInstallWritesCodexRuleAndUninstallRemovesIt(t *testing.T) {
	repo := t.TempDir()
	root := withCompanion(t, skillsRootWith(t))
	if _, err := installInto(repo, fakeExe(t), root); err != nil {
		t.Fatal(err)
	}
	rule, err := os.ReadFile(filepath.Join(repo, codexRuleRel))
	if err != nil {
		t.Fatal(err)
	}
	if want := `prefix_rule(pattern = ["` + filepath.Join(repo, installBinPath) + `","wf","spawn"], decision = "allow"`; !strings.Contains(string(rule), want) {
		t.Errorf("rule %q lacks %q", rule, want)
	}
	removed, err := uninstallFrom(repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{codexRuleRel, installBinPath, installAssetsDir + "/"}; !slices.Equal(removed, want) {
		t.Errorf("uninstall removed %q, want %q", removed, want)
	}
	if _, err := os.Stat(filepath.Join(repo, installAssetsDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("installed assets directory left behind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".codex")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the emptied .codex directory is left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, installManifest)); err != nil {
		t.Errorf("uninstall removed the committed manifest: %v", err)
	}
	if removed, err := uninstallFrom(repo); err != nil || len(removed) != 0 {
		t.Errorf("a second uninstall: removed %q err %v", removed, err)
	}
}

// A rules file install did not write is the project's: install refuses to
// replace it and uninstall to remove it; one install wrote for an older path
// (the checkout moved) is replaced.
func TestCodexRuleKeepsTheProjectsFile(t *testing.T) {
	root := withCompanion(t, skillsRootWith(t))
	repo := t.TempDir()
	writeTree(t, repo, map[string]string{codexRuleRel: "prefix_rule(pattern = [\"x\"], decision = \"allow\")\n"})
	if _, err := installInto(repo, fakeExe(t), root); err == nil || !strings.Contains(err.Error(), "not written by install") {
		t.Errorf("install over the project's rules file: %v", err)
	}
	if _, err := uninstallFrom(repo); err == nil || !strings.Contains(err.Error(), "not written by install") {
		t.Errorf("uninstall of the project's rules file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, codexRuleRel)); err != nil {
		t.Errorf("the project's rules file is gone: %v", err)
	}
	if got := files(t, repo); !slices.Equal(got, []string{codexRuleRel}) {
		t.Errorf("a refused install wrote %q", got)
	}

	moved := t.TempDir()
	_, old, err := codexRule("/elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, moved, map[string]string{codexRuleRel: old})
	written, err := installInto(moved, fakeExe(t), root)
	if err != nil || !slices.Contains(written, codexRuleRel) {
		t.Fatalf("install over its own stale rule: written %q err %v", written, err)
	}
	if got, _ := os.ReadFile(filepath.Join(moved, codexRuleRel)); !strings.Contains(string(got), filepath.Join(moved, installBinPath)) {
		t.Errorf("stale rule not replaced: %q", got)
	}
}
