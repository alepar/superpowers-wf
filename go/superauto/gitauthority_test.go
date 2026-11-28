package superauto

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestGitAuthoritySectionNamesScope(t *testing.T) {
	t.Parallel()
	s := GitAuthoritySection()
	if !strings.HasPrefix(s, GitAuthorityBeginMarker) || !strings.HasSuffix(s, GitAuthorityEndMarker) {
		t.Fatalf("section not delimited by markers:\n%s", s)
	}
	for _, want := range []string{
		"`task-*`", "task worktrees", "integration branch", "its worktree",
		"commit", "rebase onto the integration branch", "reset a run-owned `task-<id>` branch to its\n  accepted head", "merge (with its commit and abort) into the run's integration branch",
		"the base branch", "push", "force-updates of any ref the run did not create", "settings",
		"`.superpowers/bin/super run",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("section missing %q", want)
		}
	}
}

func TestApplyGitAuthorityIdempotentAndPreserving(t *testing.T) {
	t.Parallel()
	before := "# Agents\n\nintro text\n"
	after := "\n## Later\n\nmore text\n"
	once := ApplyGitAuthority(before)
	if twice := ApplyGitAuthority(once); twice != once {
		t.Fatalf("append not idempotent:\n%q\n%q", once, twice)
	}
	if !strings.HasPrefix(once, before) {
		t.Fatalf("leading content altered: %q", once)
	}
	// Section in the middle, stale: replaced in place, surroundings kept.
	stale := before + GitAuthorityBeginMarker + "\nold wording\n" + GitAuthorityEndMarker + "\n" + after
	got := ApplyGitAuthority(stale)
	want := before + GitAuthoritySection() + "\n" + after
	if got != want {
		t.Fatalf("replace in place:\n got %q\nwant %q", got, want)
	}
	if ApplyGitAuthority(got) != got {
		t.Fatal("replace not idempotent")
	}
	if strings.Count(got, GitAuthorityBeginMarker) != 1 {
		t.Fatal("section duplicated")
	}
	if got := ApplyGitAuthority(""); got != GitAuthoritySection()+"\n" {
		t.Fatalf("empty file: %q", got)
	}
}

func TestGitAuthorityCurrentDetectsAbsentStaleCurrent(t *testing.T) {
	t.Parallel()
	absent := "# Agents\n"
	stale := "# Agents\n" + GitAuthorityBeginMarker + "\nold\n" + GitAuthorityEndMarker + "\n"
	unterminated := "# Agents\n" + GitAuthorityBeginMarker + "\n"
	current := ApplyGitAuthority(absent)
	cases := []struct {
		name            string
		in              string
		present, latest bool
	}{
		{"absent", absent, false, false},
		{"unterminated", unterminated, false, false},
		{"stale", stale, true, false},
		{"current", current, true, true},
	}
	for _, c := range cases {
		if p := GitAuthorityPresent(c.in); p != c.present {
			t.Errorf("%s: present=%v want %v", c.name, p, c.present)
		}
		if l := GitAuthorityCurrent(c.in); l != c.latest {
			t.Errorf("%s: current=%v want %v", c.name, l, c.latest)
		}
	}
}

func TestGitAuthorityFiles(t *testing.T) {
	t.Parallel()
	if got := GitAuthorityFiles(""); len(got) != 1 || got[0] != "AGENTS.md" {
		t.Fatalf("no CLAUDE.md: %v", got)
	}
	if got := GitAuthorityFiles("See @AGENTS.md\n"); len(got) != 1 {
		t.Fatalf("pointer CLAUDE.md: %v", got)
	}
	got := GitAuthorityFiles("## Beads Issue Tracker\nRun `bd prime`\n")
	if len(got) != 2 || got[1] != "CLAUDE.md" {
		t.Fatalf("own bd block: %v", got)
	}
}

func TestGitAuthorityForMatchesSection(t *testing.T) {
	t.Parallel()
	g := GitAuthorityFor()
	if len(g.Refs) == 0 || len(g.Allowed) == 0 || len(g.Forbidden) == 0 {
		t.Fatalf("GitAuthorityFor() = %+v, want non-empty refs, allowed and forbidden", g)
	}
	if g.Section != GitAuthoritySectionName || !strings.Contains(GitAuthoritySection(), "## "+g.Section+"\n") {
		t.Errorf("section %q is not the heading of GitAuthoritySection()", g.Section)
	}
	// Each item is restated in the section text by a distinctive fragment.
	for _, frag := range []string{"task-*", "integration branch", "commit", "rebase onto", "reset a run-owned", "merge", "base branch", "push", "force-updates", "settings"} {
		if !strings.Contains(GitAuthoritySection(), frag) {
			t.Errorf("section text lacks %q", frag)
		}
		found := false
		for _, item := range append(append(slices.Clone(g.Refs), g.Allowed...), g.Forbidden...) {
			found = found || strings.Contains(item, frag)
		}
		if !found {
			t.Errorf("GitAuthorityFor() has no item naming %q", frag)
		}
	}
}

// Every git-writing instruction (Implement, Fix, Rebase, SweepFix, ConflictAgent) carries the value
// GitAuthorityFor builds; every other agent instruction carries none.
func TestGitWritingInstructionsCarryGitAuthority(t *testing.T) {
	t.Parallel()
	writing := map[string]bool{"Implement": true, "Fix": true, "Rebase": true, "SweepFix": true, "ConflictAgent": true}
	seen := map[string]bool{}
	check := func(tr *wftest.Trace) {
		for _, r := range records(tr, wf.JournalInstructionIssued) {
			name := r.State[strings.LastIndex(r.State, "/")+1:]
			got := issuedAt(t, r).GitAuthority
			if !writing[name] {
				if got != nil {
					t.Errorf("non-writing %s carries gitAuthority %+v", name, got)
				}
				continue
			}
			seen[name] = true
			if got == nil || !reflect.DeepEqual(*got, GitAuthorityFor()) {
				t.Errorf("%s gitAuthority = %+v, want %+v", name, got, GitAuthorityFor())
			}
		}
	}

	// Implement, Fix, Review and the rest of the task.
	tr, _ := runOneTask(t, taskPromptsRoot(t))
	check(tr)

	// Rebase, after a merge conflict.
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	steps := append(append(taskScript(headH1), wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1})), finishScript()...)
	check(wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...))

	// SweepFix.
	r := newTopRun(t)
	repairWorld(t, r, "fail", "fail")
	check(sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), codeDrained(), wftest.SubmitAt("SweepFix", repairDiagnosis(false))))

	// ConflictAgent, after a failed base-absorb merge.
	c := newTopRun(t)
	c.verdictClean(topReport1)
	movedBase(c)
	wftest.FailApply(c.world, "git", "merge", "git merge: CONFLICT (content) in a.go")
	check(c.run(t, Options{Autonomous: true}, append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: new(true)})}, reportSteps()...)...))

	for name := range writing {
		if !seen[name] {
			t.Errorf("no %s instruction was issued, so its gitAuthority went unchecked", name)
		}
	}
}
