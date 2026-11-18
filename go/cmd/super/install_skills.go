package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// installManifest records every skill file install owns in the repo, relative
// and slash-separated, with the sha256 of the content it last wrote and
// whether it made the file executable. It is committed with the skills, so
// every clone knows which files install may replace or remove: a file whose
// content and executable bit still match is install's, any other is the
// project's.
const installManifest = ".superpowers/install-manifest.json"

const manifestVersion = 1

type manifest struct {
	Version int                      `json:"version"`
	Files   map[string]manifestEntry `json:"files"`
}

type manifestEntry struct {
	SHA256 string `json:"sha256"`
	Exec   bool   `json:"exec"`
}

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// readManifest reads repo's manifest, absent as ok false. A manifest that is
// not one install wrote is an error, checked before install reads or changes
// anything on its word: the version, every hash, and every key, which must be
// a canonical relative path strictly inside a skill directory of a harness
// (<harness skills dir>/<skill>/<file>).
func readManifest(repo string) (m manifest, ok bool, err error) {
	if err := confined(repo, installManifest); err != nil {
		return m, false, err
	}
	raw, err := os.ReadFile(filepath.Join(repo, installManifest))
	if errors.Is(err, os.ErrNotExist) {
		return manifest{Version: manifestVersion, Files: map[string]manifestEntry{}}, false, nil
	}
	if err != nil {
		return m, false, err
	}
	bad := func(why string) (manifest, bool, error) {
		return m, false, fmt.Errorf("%s is not install's manifest: %s; fix or remove it and re-run install", installManifest, why)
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
		if skillDirOf(rel) == "" {
			return bad(fmt.Sprintf("%q is not a file inside a harness skill directory", rel))
		}
	}
	return m, true, nil
}

// skillDirOf is the harness skills directory rel lies strictly inside, as
// <dir>/<skill>/<file...> with rel canonical, or "" when it lies in none.
func skillDirOf(rel string) string {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || strings.Contains(rel, "\\") {
		return ""
	}
	for _, dir := range skillDirs {
		rest, ok := strings.CutPrefix(rel, dir+"/")
		if !ok {
			continue
		}
		parts := strings.Split(rest, "/")
		if len(parts) < 2 || slices.Contains(parts, "..") {
			return ""
		}
		return dir
	}
	return ""
}

// skillFile is one file install puts under a harness's skills directory.
type skillFile struct {
	rel  string // relative to the repo, slash-separated
	data []byte
	mode os.FileMode
}

// qualifiedSkillRe matches a plugin-qualified skill name. Installed as project
// skills, the companions answer to their bare names only, so their copies name
// each other bare.
var qualifiedSkillRe = regexp.MustCompile(`superpowers:([a-z][a-z0-9-]*)`)

// readSkills reads what install puts in the repo from root, for every harness:
// each driver skill's SKILL.md (the binary reads a driver's prompts from its own
// root), and every other skill of root (a directory holding a SKILL.md) whole,
// file modes kept, since the drivers' prompts and the skills they load invoke
// them (brainstorming, using-git-worktrees, ...) and a repo without the plugin
// installed globally has them only from install. In every Markdown file a
// plugin-qualified name of an installed skill is rewritten to its bare name.
func readSkills(root string) ([]skillFile, error) {
	var src []skillFile // relative to root
	for _, d := range driverSkills {
		raw, err := os.ReadFile(filepath.Join(root, d.Skill, "SKILL.md"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, &usageErr{fmt.Sprintf("%s has no %s/SKILL.md", root, d.Skill)}
		}
		if err != nil {
			return nil, err
		}
		src = append(src, skillFile{d.Skill + "/SKILL.md", raw, 0o644})
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, d := range driverSkills {
		names[d.Skill] = true
	}
	for _, e := range entries {
		if !e.IsDir() || names[e.Name()] {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		names[e.Name()] = true
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			mode := os.FileMode(0o644)
			if isExec(info.Mode()) {
				mode = 0o755
			}
			src = append(src, skillFile{filepath.ToSlash(rel), data, mode})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	var out []skillFile
	for _, f := range src {
		if strings.HasSuffix(f.rel, ".md") {
			f.data = qualifiedSkillRe.ReplaceAllFunc(f.data, func(m []byte) []byte {
				if n := string(m[len("superpowers:"):]); names[n] {
					return []byte(n)
				}
				return m
			})
		}
		for _, dir := range skillDirs {
			out = append(out, skillFile{dir + "/" + f.rel, f.data, f.mode})
		}
	}
	return out, nil
}

// legacyOwned reports whether have, at rel, is a driver SKILL.md an install
// from before the manifest wrote: a released version of that driver's
// SKILL.md (releasedDriverSHA256). It applies only while the repo has no
// manifest.
func legacyOwned(rel string, have []byte) bool {
	for _, dir := range skillDirs {
		for _, d := range driverSkills {
			if rel == dir+"/"+d.Skill+"/SKILL.md" {
				return slices.Contains(releasedDriverSHA256[d.Skill], digest(have))
			}
		}
	}
	return false
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// installSkills puts the skills in place under repo and returns what it
// changed: a driver's SKILL.md by path, another skill by its directory with a
// trailing slash, and the manifest; and, prefixed "kept: ", each obsolete file
// left in place because it was changed locally.
//
// It checks the manifest and every destination before changing any: a file
// install does not own (absent from the manifest, or its content or executable
// bit changed since install wrote it) that differs from what install would
// write, and any destination reached through a symlink, is a conflict, and
// install writes nothing and names them all. Without a manifest, a driver
// SKILL.md holding a released version is install's. A file the manifest lists
// that this install no longer ships is removed when install still owns it,
// and kept when changed locally.
func installSkills(repo string, files []skillFile) ([]string, error) {
	old, haveManifest, err := readManifest(repo)
	if err != nil {
		return nil, err
	}
	next := manifest{Version: manifestVersion, Files: map[string]manifestEntry{}}
	var conflicts, changed []string
	var writes []skillFile
	for _, f := range files {
		next.Files[f.rel] = manifestEntry{digest(f.data), isExec(f.mode)}
		if err := confined(repo, f.rel); err != nil {
			conflicts = append(conflicts, err.Error())
			continue
		}
		have, exec, err := readInstalled(repo, f.rel)
		if errors.Is(err, os.ErrNotExist) {
			writes = append(writes, f)
			continue
		}
		if err != nil {
			return nil, err
		}
		switch e, listed := old.Files[f.rel]; {
		case string(have) == string(f.data) && exec == isExec(f.mode):
		case listed && e == manifestEntry{digest(have), exec}:
			writes = append(writes, f)
		case !haveManifest && legacyOwned(f.rel, have):
			writes = append(writes, f)
		default:
			conflicts = append(conflicts, f.rel+": exists and was not written by install, or its content or executable bit was changed since")
		}
	}
	var removes, kept []string
	for rel, e := range old.Files {
		if _, ok := next.Files[rel]; ok {
			continue
		}
		if err := confined(repo, rel); err != nil {
			conflicts = append(conflicts, err.Error())
			continue
		}
		have, exec, err := readInstalled(repo, rel)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, err
		case e == manifestEntry{digest(have), exec}:
			removes = append(removes, rel)
		default:
			kept = append(kept, rel)
		}
	}
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return nil, fmt.Errorf("install changed nothing; move or remove these and re-run it:\n  %s", strings.Join(conflicts, "\n  "))
	}
	for _, f := range writes {
		if err := writeFile(filepath.Join(repo, f.rel), f.data, f.mode); err != nil {
			return changed, err
		}
		changed = appendReported(changed, f.rel)
	}
	for _, rel := range removes {
		if err := os.Remove(filepath.Join(repo, rel)); err != nil {
			return changed, err
		}
		pruneEmptyDirs(repo, rel)
		changed = appendReported(changed, rel)
	}
	slices.Sort(kept)
	for _, rel := range kept {
		changed = append(changed, "kept: "+rel+" (no longer installed, but changed locally)")
	}
	if !haveManifest || !maps.Equal(old.Files, next.Files) {
		out, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return changed, err
		}
		if err := writeFile(filepath.Join(repo, installManifest), append(out, '\n'), 0o644); err != nil {
			return changed, err
		}
		changed = append(changed, installManifest)
	}
	return changed, nil
}

// readInstalled reads the file at rel under repo with whether it is
// executable (by its owner).
func readInstalled(repo, rel string) ([]byte, bool, error) {
	p := filepath.Join(repo, rel)
	st, err := os.Stat(p)
	if err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(p)
	return data, isExec(st.Mode()), err
}

// isExec is the permission bit install tracks: git keeps only the executable
// bit, so a clone's other bits follow its umask and are not the project's.
func isExec(m os.FileMode) bool { return m.Perm()&0o100 != 0 }

// appendReported adds rel to the report once: a driver's SKILL.md by its path,
// any other skill file as its skill's directory.
func appendReported(out []string, rel string) []string {
	for _, d := range driverSkills {
		if strings.HasSuffix(rel, "/"+d.Skill+"/SKILL.md") {
			return append(out, rel)
		}
	}
	for _, dir := range skillDirs {
		if rest, ok := strings.CutPrefix(rel, dir+"/"); ok {
			skill, _, _ := strings.Cut(rest, "/")
			rel = dir + "/" + skill + "/"
		}
	}
	if !slices.Contains(out, rel) {
		out = append(out, rel)
	}
	return out
}

// confined refuses rel when any existing component of it below repo is a
// symlink, so a write never lands outside the repo (a symlinked skill
// directory pointing at a shared install, say).
func confined(repo, rel string) error {
	p := repo
	for _, part := range strings.Split(rel, "/") {
		p = filepath.Join(p, part)
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			r, _ := filepath.Rel(repo, p)
			return fmt.Errorf("%s: is a symlink; install writes only inside the repo", filepath.ToSlash(r))
		}
	}
	return nil
}

// pruneEmptyDirs removes the directories of rel left empty, below its
// harness skills directory and never that directory itself.
func pruneEmptyDirs(repo, rel string) {
	top := skillDirOf(rel)
	if top == "" {
		return
	}
	for dir := path.Dir(rel); strings.HasPrefix(dir, top+"/"); dir = path.Dir(dir) {
		if os.Remove(filepath.Join(repo, dir)) != nil {
			return
		}
	}
}
