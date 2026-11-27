package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

// ignored are the .gitignore lines install ensures: the binary is never
// committed, nor the run state the skills put under .superpowers/state, nor
// the Codex rule for the binary.
// The Codex rule names the binary's absolute path, so it is this checkout's
// alone.
var ignored = []string{".superpowers/bin/", ".superpowers/state/", ".worktrees/", codexRuleRel}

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
	fmt.Fprintln(stdout, "install does not commit: commit the installed skills with "+installManifest+" (which records the files install owns, so a later install may update or remove them), and the git-authority section (AGENTS.md, and CLAUDE.md if listed above) before `.superpowers/bin/super run`; the preflight reads the committed base ref.")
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
	written, err := installSkills(repo, files)
	if err != nil {
		return written, err
	}
	if err := copyBinary(exe, filepath.Join(repo, installBinPath)); err != nil {
		return written, err
	}
	written = append(written, installBinPath)
	if codex.change {
		if err := writeFile(codex.file, []byte(codex.rule), 0o644); err != nil {
			return written, err
		}
		written = append(written, codexRuleRel)
	}
	if err := ensureIgnored(filepath.Join(repo, ".gitignore"), ignored); err != nil {
		return written, err
	}
	written = append(written, ".gitignore")
	return writeGitAuthority(repo, written)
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

// ensureIgnored appends each line missing from the .gitignore at path,
// creating the file when absent.
func ensureIgnored(path string, lines []string) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(raw), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	out := string(raw)
	for _, l := range lines {
		if have[l] {
			continue
		}
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += l + "\n"
	}
	if out == string(raw) {
		return nil
	}
	return writeFile(path, []byte(out), 0o644)
}
