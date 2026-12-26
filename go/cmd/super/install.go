package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alepar/superpowers-wf/go/superauto"
)

// installVerb is `.superpowers/bin/super install --into <repo> [--skills-root <dir>]`.
const installVerb = "install"

// skillDirs are where the harnesses discover project skills: Claude Code reads
// .claude/skills; Codex, pi and OpenCode read .agents/skills.
var skillDirs = []string{".claude/skills", ".agents/skills"}

// installBinPath is where install puts the binary, relative to the repo; the SKILL.md
// files name it.
const installBinPath = ".superpowers/bin/super"

// installAssetsDir is where install copies the workflow prompt/script assets
// and plugin version metadata so the installed binary runs self-contained
// inside repo-confined sandboxes and survives deleting the build checkout.
const installAssetsDir = ".superpowers/assets"

// installAssetsManifestName records the runtime asset files install owns inside
// installAssetsDir so upgrades and uninstalls only touch managed files and
// never destroy user-added or unowned files.
const installAssetsManifestName = ".super-assets-manifest.json"
const installAssetsManifest = installAssetsDir + "/" + installAssetsManifestName

// ignored are the .gitignore lines install ensures: the binary and its runtime
// assets are never committed, nor the run state the skills put under
// .superpowers/state, nor the Codex rule for the binary.
// The Codex rule names the binary's absolute path, so it is this checkout's
// alone.
var ignored = []string{".superpowers/bin/", ".superpowers/assets/", ".superpowers/state/", ".worktrees/", codexRuleRel}

// usageErr is bad input to install: no skills root, or a root lacking a driver
// skill. install maps it to exit 2 and every other error to exit 6; that
// mapping is the only exit-code choice, and only installInto creates one.
type usageErr struct{ msg string }

func (e *usageErr) Error() string { return e.msg }

// install copies the driver skills and their companion skills from the skills
// root into the repo for both harnesses, copies the running binary next to them,
// writes the Codex project rule for that binary and ignores both in git. It touches nothing outside the repo and is idempotent.
func install(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(installVerb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	into := fs.String("into", "", "the repository to install into")
	skillsRoot := fs.String("skills-root", "", "the directory holding the driver skills (default: the build checkout's skills)")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *into == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: super install --into <repo> [--skills-root <dir>]")
		return 2
	}
	root := *skillsRoot
	if root == "" {
		if b, ok := superauto.Build(); ok {
			root = b.SkillsDir
		}
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "install: locating the running binary: %v\n", err)
		return 6
	}
	written, err := installInto(*into, exe, root)
	for _, p := range written {
		fmt.Fprintln(stdout, p)
	}
	if err != nil {
		fmt.Fprintf(stderr, "install: %v\n", err)
		if errors.As(err, new(*usageErr)) {
			return 2
		}
		return 6
	}
	fmt.Fprintln(stdout, codexRuleRel+" lets Codex run this repository's "+installBinPath+" spawn verb outside its sandbox; Codex loads it only for a session in this repository while it trusts the repository (`super uninstall --from <repo>` removes it with the binary).")
	fmt.Fprintln(stdout, "install does not commit: commit the installed skills with "+installManifest+" (which records the files install owns, so a later install may update or remove them), "+agentsRuleRel+", and the git-authority section (AGENTS.md, and CLAUDE.md if listed above) before `.superpowers/bin/super run`; the preflight reads the committed base ref.")
	for _, note := range checkGitInfoExclude(*into) {
		fmt.Fprintln(stdout, note)
	}
	return 0
}

// installInto does the install into repo with the binary at exe and the skills
// read from root, and returns what it changed, relative to repo (see
// installSkills for how skills are reported). It reads every skill and checks
// every skill destination before writing anything.
func installInto(repo, exe, root string) ([]string, error) {
	if root == "" {
		return nil, &usageErr{"no skills root: pass --skills-root <dir>"}
	}
	files, err := readSkills(root)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(repo)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", repo)
	}
	codex, err := planCodexRule(repo)
	if err != nil {
		return nil, err
	}
	agentsRule, err := planAgentsRule(repo)
	if err != nil {
		return nil, err
	}
	assetsPlan, err := planAssets(repo, root, filepath.Join(repo, installAssetsDir))
	if err != nil {
		return nil, err
	}
	if err := preflightGitAuthority(repo); err != nil {
		return nil, err
	}
	written, err := installSkills(repo, files)
	if err != nil {
		return written, err
	}
	if err := copyBinary(exe, filepath.Join(repo, installBinPath)); err != nil {
		return written, err
	}
	written = append(written, installBinPath)
	assetsChanged, err := applyAssets(assetsPlan)
	if err != nil {
		return written, err
	}
	if assetsChanged {
		written = append(written, installAssetsDir+"/")
	}
	if codex.change {
		if err := writeFile(codex.file, []byte(codex.rule), 0o644); err != nil {
			return written, err
		}
		written = append(written, codexRuleRel)
	}
	if agentsRule.change {
		if err := writeFile(agentsRule.file, []byte(agentsRule.content), 0o644); err != nil {
			return written, err
		}
		written = append(written, agentsRuleRel)
	}
	if err := ensureIgnored(filepath.Join(repo, ".gitignore"), ignored); err != nil {
		return written, err
	}
	written = append(written, ".gitignore")
	return writeGitAuthority(repo, written)
}

func preflightGitAuthority(repo string) error {
	claude, err := readOptional(filepath.Join(repo, "CLAUDE.md"))
	if err != nil {
		return err
	}
	for _, name := range superauto.GitAuthorityFiles(claude) {
		old, err := readOptional(filepath.Join(repo, name))
		if err != nil {
			return err
		}
		if err := superauto.CheckGitAuthorityMarkers(old); err != nil {
			return fmt.Errorf("%s: malformed git-authority markers: %w; fix or remove them and re-run install", name, err)
		}
	}
	return nil
}

// writeGitAuthority puts the managed git-authority section into each instruction file
// superauto.GitAuthorityFiles names, replacing a section already there, and appends the files
// it changed to written. It rewrites nothing that is already current.
func writeGitAuthority(repo string, written []string) ([]string, error) {
	claude, err := readOptional(filepath.Join(repo, "CLAUDE.md"))
	if err != nil {
		return written, err
	}
	for _, name := range superauto.GitAuthorityFiles(claude) {
		path := filepath.Join(repo, name)
		old, err := readOptional(path)
		if err != nil {
			return written, err
		}
		if err := superauto.CheckGitAuthorityMarkers(old); err != nil {
			return written, fmt.Errorf("%s: malformed git-authority markers: %w; fix or remove them and re-run install", name, err)
		}
		updated := superauto.ApplyGitAuthority(old)
		if updated == old {
			continue
		}
		if err := writeFile(path, []byte(updated), 0o644); err != nil {
			return written, err
		}
		written = append(written, name)
	}
	return written, nil
}

// readOptional reads path, giving "" when it does not exist.
func readOptional(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(raw), err
}

// writeFile writes data to path through a temp file and a rename, creating
// the parent directories.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// copyBinary copies the binary at src to dst; the binary installed there
// re-installing itself leaves it alone.
func copyBinary(src, dst string) error {
	if s, err := filepath.EvalSymlinks(src); err == nil {
		src = s
	}
	if d, err := filepath.EvalSymlinks(dst); err == nil && d == src {
		return nil
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeFile(dst, raw, 0o755)
}

func evalSymlinksOrClean(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

type assetsPlan struct {
	noop          bool
	fresh         bool
	relAssetsDir  string
	dstAssetsDir  string
	writes        []skillFile
	removes       []string
	next          manifest
	writeManifest bool
}

func assetsRelDir(repo, dstAssetsDir string) (string, error) {
	rel, err := filepath.Rel(repo, dstAssetsDir)
	if err != nil {
		return "", err
	}
	relSlash := filepath.ToSlash(filepath.Clean(rel))
	if relSlash == "." || relSlash == ".." || strings.HasPrefix(relSlash, "../") || path.IsAbs(relSlash) {
		return "", fmt.Errorf("%s: lies outside repository %s", dstAssetsDir, repo)
	}
	return relSlash, nil
}

func validAssetManifestRel(rel string) bool {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || strings.Contains(rel, "\\") {
		return false
	}
	parts := strings.Split(rel, "/")
	if slices.Contains(parts, "..") {
		return false
	}
	if rel == ".claude-plugin/plugin.json" {
		return true
	}
	return strings.HasPrefix(rel, "skills/") && len(parts) >= 2
}

func readAssetsManifest(repo, relAssetsDir string) (m manifest, ok bool, err error) {
	manifestRel := relAssetsDir + "/" + installAssetsManifestName
	if err := confined(repo, manifestRel); err != nil {
		return m, false, err
	}
	p := filepath.Join(repo, filepath.FromSlash(manifestRel))
	st, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return manifest{Version: manifestVersion, Files: map[string]manifestEntry{}}, false, nil
	}
	if err != nil {
		return m, false, err
	}
	bad := func(why string) (manifest, bool, error) {
		return m, false, fmt.Errorf("%s is not install's assets manifest: %s; fix or remove it and re-run", manifestRel, why)
	}
	if !st.Mode().IsRegular() {
		return bad("not a regular file")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return m, false, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return bad(err.Error())
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad("data after the manifest object")
	}
	if m.Version != manifestVersion {
		return bad(fmt.Sprintf("version %d, want %d", m.Version, manifestVersion))
	}
	if m.Files == nil {
		return bad("no files")
	}
	for rel, e := range m.Files {
		if !sha256Re.MatchString(e.SHA256) {
			return bad(fmt.Sprintf("%q has no sha256", rel))
		}
		if !validAssetManifestRel(rel) {
			return bad(fmt.Sprintf("%q is not a managed runtime asset path", rel))
		}
	}
	return m, true, nil
}

func readAssetSources(srcSkillsRoot string) ([]skillFile, error) {
	srcReal := evalSymlinksOrClean(srcSkillsRoot)
	var out []skillFile
	err := filepath.WalkDir(srcSkillsRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			targetReal, err := filepath.EvalSymlinks(p)
			if err != nil {
				return err
			}
			relCheck, err := filepath.Rel(srcReal, targetReal)
			if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
				return fmt.Errorf("%s: symlink escapes skills root", p)
			}
		}
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcSkillsRoot, p)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if isExec(info.Mode()) {
			mode = 0o755
		}
		out = append(out, skillFile{
			rel:  "skills/" + filepath.ToSlash(rel),
			data: data,
			mode: mode,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	if filepath.Base(filepath.Clean(srcSkillsRoot)) == "skills" {
		srcPlugin := filepath.Join(srcSkillsRoot, "..", ".claude-plugin", "plugin.json")
		if pluginRaw, err := os.ReadFile(srcPlugin); err == nil {
			out = append(out, skillFile{
				rel:  ".claude-plugin/plugin.json",
				data: pluginRaw,
				mode: 0o644,
			})
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}

	slices.SortFunc(out, func(a, b skillFile) int { return strings.Compare(a.rel, b.rel) })
	return out, nil
}

func planAssets(repo, srcSkillsRoot, dstAssetsDir string) (assetsPlan, error) {
	relAssetsDir, err := assetsRelDir(repo, dstAssetsDir)
	if err != nil {
		return assetsPlan{}, err
	}
	if err := confined(repo, relAssetsDir); err != nil {
		return assetsPlan{}, err
	}

	old := manifest{Version: manifestVersion, Files: map[string]manifestEntry{}}
	var haveManifest bool
	st, err := os.Lstat(dstAssetsDir)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return assetsPlan{}, err
	case !st.IsDir():
		return assetsPlan{}, fmt.Errorf("install changed nothing: %s exists and was not written by install; move or remove it and re-run install", relAssetsDir)
	default:
		old, haveManifest, err = readAssetsManifest(repo, relAssetsDir)
		if err != nil {
			return assetsPlan{}, err
		}
		if !haveManifest {
			return assetsPlan{}, fmt.Errorf("install changed nothing: %s exists and was not written by install; move or remove it and re-run install", relAssetsDir)
		}
	}

	srcReal := evalSymlinksOrClean(srcSkillsRoot)
	dstSkillsReal := evalSymlinksOrClean(filepath.Join(dstAssetsDir, "skills"))
	if haveManifest && srcReal == dstSkillsReal {
		return assetsPlan{noop: true}, nil
	}

	srcFiles, err := readAssetSources(srcSkillsRoot)
	if err != nil {
		return assetsPlan{}, err
	}

	next := manifest{Version: manifestVersion, Files: map[string]manifestEntry{}}
	var conflicts []string
	var writes []skillFile
	for _, f := range srcFiles {
		next.Files[f.rel] = manifestEntry{SHA256: digest(f.data), Exec: isExec(f.mode)}
		fullRel := relAssetsDir + "/" + f.rel
		if err := confined(repo, fullRel); err != nil {
			conflicts = append(conflicts, err.Error())
			continue
		}
		dstPath := filepath.Join(dstAssetsDir, filepath.FromSlash(f.rel))
		info, err := os.Lstat(dstPath)
		if errors.Is(err, os.ErrNotExist) {
			writes = append(writes, f)
			continue
		}
		if err != nil {
			return assetsPlan{}, err
		}
		if !info.Mode().IsRegular() {
			conflicts = append(conflicts, fullRel+": exists and was not written by install, or its content or executable bit was changed since")
			continue
		}
		have, err := os.ReadFile(dstPath)
		if err != nil {
			return assetsPlan{}, err
		}
		exec := isExec(info.Mode())
		onDisk := manifestEntry{SHA256: digest(have), Exec: exec}
		switch e, listed := old.Files[f.rel]; {
		case !listed || e != onDisk:
			conflicts = append(conflicts, fullRel+": exists and was not written by install, or its content or executable bit was changed since")
		case !bytes.Equal(have, f.data) || exec != isExec(f.mode):
			writes = append(writes, f)
		}
	}

	var removes []string
	for _, rel := range slices.Sorted(maps.Keys(old.Files)) {
		if _, ok := next.Files[rel]; ok {
			continue
		}
		e := old.Files[rel]
		fullRel := relAssetsDir + "/" + rel
		if err := confined(repo, fullRel); err != nil {
			conflicts = append(conflicts, err.Error())
			continue
		}
		dstPath := filepath.Join(dstAssetsDir, filepath.FromSlash(rel))
		info, err := os.Lstat(dstPath)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return assetsPlan{}, err
		case info.Mode().IsRegular():
			have, err := os.ReadFile(dstPath)
			if err != nil {
				return assetsPlan{}, err
			}
			if e == (manifestEntry{SHA256: digest(have), Exec: isExec(info.Mode())}) {
				removes = append(removes, rel)
			}
		}
	}

	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return assetsPlan{}, fmt.Errorf("install changed nothing; move or remove these and re-run it:\n  %s", strings.Join(conflicts, "\n  "))
	}

	writeManifest := !haveManifest || !maps.Equal(old.Files, next.Files)
	return assetsPlan{
		fresh:         !haveManifest,
		relAssetsDir:  relAssetsDir,
		dstAssetsDir:  dstAssetsDir,
		writes:        writes,
		removes:       removes,
		next:          next,
		writeManifest: writeManifest,
	}, nil
}

func pruneEmptyAssetDirs(assetsDir, rel string) {
	for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if os.Remove(filepath.Join(assetsDir, filepath.FromSlash(dir))) != nil {
			return
		}
	}
}

func applyAssets(plan assetsPlan) (bool, error) {
	if plan.noop || (len(plan.writes) == 0 && len(plan.removes) == 0 && !plan.writeManifest) {
		return false, nil
	}
	if plan.fresh {
		parent := filepath.Dir(plan.dstAssetsDir)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return false, err
		}
		stageDir, err := os.MkdirTemp(parent, ".assets-stage-*")
		if err != nil {
			return false, err
		}
		defer os.RemoveAll(stageDir)
		if err := os.Chmod(stageDir, 0o755); err != nil {
			return false, err
		}
		for _, f := range plan.writes {
			if err := writeFile(filepath.Join(stageDir, filepath.FromSlash(f.rel)), f.data, f.mode); err != nil {
				return false, err
			}
		}
		out, err := json.MarshalIndent(plan.next, "", "  ")
		if err != nil {
			return false, err
		}
		if err := writeFile(filepath.Join(stageDir, installAssetsManifestName), append(out, '\n'), 0o644); err != nil {
			return false, err
		}
		if _, err := os.Lstat(plan.dstAssetsDir); err == nil {
			return false, fmt.Errorf("install changed nothing: %s exists and was not written by install; move or remove it and re-run install", plan.relAssetsDir)
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if err := os.Rename(stageDir, plan.dstAssetsDir); err != nil {
			return false, err
		}
		return true, nil
	}
	for _, f := range plan.writes {
		if err := writeFile(filepath.Join(plan.dstAssetsDir, filepath.FromSlash(f.rel)), f.data, f.mode); err != nil {
			return false, err
		}
	}
	for _, rel := range plan.removes {
		if err := os.Remove(filepath.Join(plan.dstAssetsDir, filepath.FromSlash(rel))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		pruneEmptyAssetDirs(plan.dstAssetsDir, rel)
	}
	if plan.writeManifest {
		out, err := json.MarshalIndent(plan.next, "", "  ")
		if err != nil {
			return false, err
		}
		if err := writeFile(filepath.Join(plan.dstAssetsDir, installAssetsManifestName), append(out, '\n'), 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}

// copyAssets stages the workflow runtime assets (skills/ and optional sibling
// .claude-plugin/plugin.json) into dstAssetsDir with manifest-backed ownership
// checks, preserving user-added files in mixed trees and refusing unowned trees.
// When an installed binary re-installs itself into the same repo using its own
// .superpowers/assets/skills, it leaves dstAssetsDir untouched.
func copyAssets(repo, srcSkillsRoot, dstAssetsDir string) (bool, error) {
	plan, err := planAssets(repo, srcSkillsRoot, dstAssetsDir)
	if err != nil {
		return false, err
	}
	return applyAssets(plan)
}

// ensureIgnored updates the .gitignore at path (creating it when absent): it
// narrows broad .superpowers/ or .agents/ directory ignores to wildcard form so
// committed install artifacts (.superpowers/install-manifest.json and
// .agents/rules/super-workflow.md) are not shadowed, and appends each missing
// ignore line.
func ensureIgnored(path string, lines []string) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	orig := string(raw)
	existing := strings.Split(orig, "\n")
	var needUnignore []string
	addUnignore := func(neg string) {
		if !slices.Contains(needUnignore, neg) {
			needUnignore = append(needUnignore, neg)
		}
	}
	for i, line := range existing {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case ".superpowers/", ".superpowers":
			existing[i] = ".superpowers/*"
			addUnignore("!" + installManifest)
		case "/.superpowers/", "/.superpowers":
			existing[i] = "/.superpowers/*"
			addUnignore("!" + installManifest)
		case ".superpowers/*", "/.superpowers/*":
			addUnignore("!" + installManifest)
		case ".agents/", ".agents":
			existing[i] = ".agents/*"
			addUnignore("!.agents/skills/")
			addUnignore("!.agents/rules/")
			addUnignore(".agents/rules/*")
			addUnignore("!" + agentsRuleRel)
		case "/.agents/", "/.agents":
			existing[i] = "/.agents/*"
			addUnignore("!.agents/skills/")
			addUnignore("!.agents/rules/")
			addUnignore(".agents/rules/*")
			addUnignore("!" + agentsRuleRel)
		case ".agents/*", "/.agents/*":
			addUnignore("!.agents/skills/")
			addUnignore("!.agents/rules/")
			addUnignore(".agents/rules/*")
			addUnignore("!" + agentsRuleRel)
		case ".agents/rules/", ".agents/rules":
			existing[i] = ".agents/rules/*"
			addUnignore("!" + agentsRuleRel)
		case "/.agents/rules/", "/.agents/rules":
			existing[i] = "/.agents/rules/*"
			addUnignore("!" + agentsRuleRel)
		case ".agents/rules/*", "/.agents/rules/*":
			addUnignore("!" + agentsRuleRel)
		}
	}
	out := strings.Join(existing, "\n")
	have := map[string]bool{}
	for _, l := range existing {
		have[strings.TrimSpace(l)] = true
	}
	toAdd := append(slices.Clone(lines), needUnignore...)
	for _, l := range toAdd {
		if have[l] {
			continue
		}
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += l + "\n"
		have[l] = true
	}
	if out == orig {
		return nil
	}
	return writeFile(path, []byte(out), 0o644)
}

// checkGitInfoExclude inspects repo's .git/info/exclude (including linked
// worktrees) and returns actionable notes if it broadly ignores .superpowers/
// or .agents/ without unignoring the committed install files.
func checkGitInfoExclude(repo string) []string {
	dotGit := filepath.Join(repo, ".git")
	st, err := os.Stat(dotGit)
	if err != nil {
		return nil
	}
	excludePath := filepath.Join(dotGit, "info", "exclude")
	if !st.IsDir() {
		cmd := exec.Command("git", "-C", repo, "rev-parse", "--git-path", "info/exclude")
		out, err := cmd.Output()
		if err != nil {
			return nil
		}
		p := strings.TrimSpace(string(out))
		if p == "" {
			return nil
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(repo, p)
		}
		excludePath = p
	}
	raw, err := os.ReadFile(excludePath)
	if err != nil {
		return nil
	}
	var hasSuperpowers, hasManifestNegation, hasAgents, hasAgentsRuleNegation bool
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		switch trimmed {
		case ".superpowers/", "/.superpowers/", ".superpowers", "/.superpowers", ".superpowers/*", "/.superpowers/*":
			hasSuperpowers = true
		case "!" + installManifest, "!/" + installManifest:
			hasManifestNegation = true
		case ".agents/", "/.agents/", ".agents", "/.agents", ".agents/*", "/.agents/*", ".agents/rules/", "/.agents/rules/", ".agents/rules", "/.agents/rules":
			hasAgents = true
		case "!" + agentsRuleRel, "!/" + agentsRuleRel, "!.agents/rules/", "!/.agents/rules/":
			hasAgentsRuleNegation = true
		}
	}
	var notes []string
	if hasSuperpowers && !hasManifestNegation {
		notes = append(notes, fmt.Sprintf("note: %s ignores .superpowers/, which shadows %s; replace .superpowers/ with .superpowers/* and !%s (or stage with `git add -f %s`).", excludePath, installManifest, installManifest, installManifest))
	}
	if hasAgents && !hasAgentsRuleNegation {
		notes = append(notes, fmt.Sprintf("note: %s ignores .agents/, which shadows %s; narrow it with !.agents/rules/ and !.agents/skills/ (or stage with `git add -f %s`).", excludePath, agentsRuleRel, agentsRuleRel))
	}
	return notes
}
