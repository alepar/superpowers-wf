package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Git authority section: the single source of the managed
// `<!-- superpowers:git-authority -->` block that `.superpowers/bin/super install` writes into a repo's
// instruction files and that the git-authority preflight checks.
//
// Owns: the section text (the run's git authority: what a `.superpowers/bin/super run` may write and what it may
// never touch), its begin/end markers, which instruction files carry it (AGENTS.md, plus
// CLAUDE.md when it holds its own bd block), the replace-in-place edit, and the "present and
// current" test.
// Does not own: reading or writing files (install writes, the preflight reads, through git or
// the file system as each needs), or any other part of the instruction files. It does build the
// engine's wf.GitAuthority value (GitAuthorityFor), from the same lists the section text is
// rendered from, so the instruction and the section cannot disagree.
// Where new behavior goes: a wording or scope change is an edit to gitAuthorityBody and nothing
// else, since install and the preflight both derive from it; a new carrying file is a rule in
// GitAuthorityFiles. Callers pass file contents in and take contents out; nothing here has state.
// Role: the single source of the section, so a wording change cannot make install and the
// preflight disagree.

const (
	// GitAuthorityBeginMarker opens the managed section.
	GitAuthorityBeginMarker = "<!-- superpowers:git-authority -->"
	// GitAuthorityEndMarker closes the managed section.
	GitAuthorityEndMarker = "<!-- /superpowers:git-authority -->"
)

// GitAuthoritySectionName is the heading of the managed section, which the GitAuthority value
// names as the section that states the same grant.
const GitAuthoritySectionName = "Git authority for super runs"

const gitAuthorityBody = `## ` + GitAuthoritySectionName + `

This section is the explicit request that the conservative Beads default asks for before an agent
commits. It applies only to runs launched by ` + "`.superpowers/bin/super run <entry>`" + `; launching one authorizes git
writes on the run's own refs and nothing else.

Allowed, on the run's own refs only:

- the task branches (` + "`task-*`" + `) in the task worktrees;
- the run's integration branch and its worktree;
- operations: commit, rebase onto the integration branch, reset a run-owned ` + "`task-<id>`" + ` branch to its
  accepted head, and merge (with its commit and abort) into the run's integration branch.
  Merging the base branch into the integration branch is the run's own base absorption.

Never allowed, even inside a run:

- the base branch;
- push;
- force-updates of any ref the run did not create;
- settings (agent, tool, approval or git configuration).

Outside a run launched by ` + "`.superpowers/bin/super run`" + `, the conservative default applies unchanged.`

// GitAuthorityFor is the one helper that builds the wf.GitAuthority value the git-writing
// states (Implement, Fix, Rebase, SweepFix and ConflictAgent) declare on their dispatch. The lists restate the
// section's allowed and forbidden items in short form; GitAuthoritySectionName ties the value to
// the section text.
func GitAuthorityFor() wf.GitAuthority {
	return wf.GitAuthority{
		Refs: []string{
			"task-* branches in the task worktrees",
			"the run's integration branch and its worktree",
		},
		Allowed: []string{
			"commit",
			"rebase onto the integration branch",
			"reset a run-owned task-<id> branch to its accepted head",
			"merge, commit and merge --abort on the run's integration branch",
		},
		Forbidden: []string{
			"the base branch",
			"push",
			"force-updates of refs the run did not create",
			"settings",
		},
		Section: GitAuthoritySectionName,
	}
}

// GitAuthoritySection returns the complete managed section, markers included, without a
// trailing newline.
func GitAuthoritySection() string {
	return GitAuthorityBeginMarker + "\n" + gitAuthorityBody + "\n" + GitAuthorityEndMarker
}

// GitAuthorityFiles lists the repo-relative instruction files that carry the section:
// AGENTS.md always, and CLAUDE.md when claudeMD (its content, "" if absent) carries its own bd
// block rather than pointing to AGENTS.md.
func GitAuthorityFiles(claudeMD string) []string {
	files := []string{"AGENTS.md"}
	if carriesOwnBdBlock(claudeMD) {
		files = append(files, "CLAUDE.md")
	}
	return files
}

func carriesOwnBdBlock(content string) bool {
	for _, m := range []string{"BEGIN BEADS INTEGRATION", "Beads Issue Tracker", "bd prime"} {
		if strings.Contains(content, m) {
			return true
		}
	}
	return false
}

// CheckGitAuthorityMarkers reports why content's markers are malformed: an orphan begin or end
// marker, more than one of either, or an end marker before the begin marker. No markers, or
// exactly one begin followed by one end, is well formed. A caller that writes the section
// refuses on an error instead of appending a second section beside the broken one.
func CheckGitAuthorityMarkers(content string) error {
	b := strings.Count(content, GitAuthorityBeginMarker)
	e := strings.Count(content, GitAuthorityEndMarker)
	switch {
	case b == 0 && e == 0:
		return nil
	case b == 1 && e == 0:
		return fmt.Errorf("begin marker %s has no end marker %s", GitAuthorityBeginMarker, GitAuthorityEndMarker)
	case b == 0 && e == 1:
		return fmt.Errorf("end marker %s has no begin marker %s", GitAuthorityEndMarker, GitAuthorityBeginMarker)
	case b != 1 || e != 1:
		return fmt.Errorf("found %d begin and %d end markers; expected one of each", b, e)
	case strings.Index(content, GitAuthorityEndMarker) < strings.Index(content, GitAuthorityBeginMarker):
		return fmt.Errorf("end marker %s comes before begin marker %s", GitAuthorityEndMarker, GitAuthorityBeginMarker)
	}
	return nil
}

// ApplyGitAuthority returns content with the managed section in place: an existing section
// (begin marker through end marker) is replaced where it stands, otherwise the section is
// appended after a blank line. Applying it twice gives the same result as once, and text outside
// the markers is untouched. Content with malformed markers (see CheckGitAuthorityMarkers) is
// not repaired here; writers check first.
func ApplyGitAuthority(content string) string {
	section := GitAuthoritySection()
	if start, end, ok := findGitAuthority(content); ok {
		return content[:start] + section + content[end:]
	}
	if content == "" {
		return section + "\n"
	}
	return strings.TrimRight(content, "\n") + "\n\n" + section + "\n"
}

// GitAuthorityCurrent reports whether content holds exactly the current managed section.
func GitAuthorityCurrent(content string) bool {
	start, end, ok := findGitAuthority(content)
	return ok && content[start:end] == GitAuthoritySection()
}

// GitAuthorityPresent reports whether content holds a managed section of any wording, so a
// caller can tell absent from stale.
func GitAuthorityPresent(content string) bool {
	_, _, ok := findGitAuthority(content)
	return ok
}

func findGitAuthority(content string) (start, end int, ok bool) {
	start = strings.Index(content, GitAuthorityBeginMarker)
	if start < 0 {
		return 0, 0, false
	}
	rel := strings.Index(content[start:], GitAuthorityEndMarker)
	if rel < 0 {
		return 0, 0, false
	}
	return start, start + rel + len(GitAuthorityEndMarker), true
}
