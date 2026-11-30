package superauto

import (
	"encoding/json"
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

// Every git-writing agent instruction (Design, DesignRefine, TaskWorker,
// RebaseFix) carries GitAuthorityFor(); non-writing states carry none.
func TestGitWritingInstructionsCarryGitAuthority(t *testing.T) {
	t.Parallel()
	assets := skillsRootDir(t)
	checkInst := func(t *testing.T, tr *wftest.Trace, want map[string]bool) {
		t.Helper()
		seen := map[string]bool{}
		for _, rec := range tr.Journal() {
			if rec.Kind != wf.JournalInstructionIssued {
				continue
			}
			var d wf.InstructionIssuedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			name := rec.State[strings.LastIndex(rec.State, "/")+1:]
			if !want[name] {
				if d.GitAuthority != nil {
					t.Errorf("non-writing %s carries gitAuthority %+v", rec.State, d.GitAuthority)
				}
				continue
			}
			seen[name] = true
			if d.GitAuthority == nil || !reflect.DeepEqual(*d.GitAuthority, GitAuthorityFor()) {
				t.Errorf("%s gitAuthority = %+v, want %+v", rec.State, d.GitAuthority, GitAuthorityFor())
			}
		}
		for name := range want {
			if !seen[name] {
				t.Errorf("state %s never issued an instruction; route=%v term=%s journalLen=%d last=%s", name, tr.Route(), tr.Terminal(), len(tr.Journal()), string(tr.Journal()[len(tr.Journal())-1].Data))
			}
		}
	}

	// Design writes in the integration worktree; StepBack does not.
	w := wftest.NewWorld()
	wftest.OnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		switch d.Adapter + "." + d.Op {
		case "git.merge_base":
			return json.RawMessage(`"1111111111111111111111111111111111111111"`), true
		case "git.worktree_list":
			return json.RawMessage(`[]`), true
		}
		return nil, false
	})
	tr := wftest.New(Definition(), wftest.WithAssets(assets), wftest.WithWorld(w), wftest.WithTB(t),
		wftest.WithParams(map[string]string{
			"slug": "auth", "goal": "demo", "base": "main", "repo": ".", "records": "/records",
			measurementExecutableParam: "/super", "runTag": "t1", "coordinatorSource": "none: test run",
			"tools": "workflow", "skillVersion": "v", "pluginRepo": "p", "pluginRef": "r",
			SuiteParam: "go test ./...", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "",
		}),
		wftest.WithOptions(Options{Autonomous: true, SkipPlanRoast: true}),
	).Run(wftest.SubmitAt("Design", DesignPlan{
		RequirementConflict: &RequirementConflict{
			Requirements: []ConflictGuarantee{{Ref: "R1", Guarantee: "always fast"}, {Ref: "R2", Guarantee: "always synchronous"}},
			Condition:    "stall", SupportedCondition: "normal", ExceptionalLimitation: "cannot both block and return", DirectCheck: "direct check",
		},
	}))
	checkInst(t, tr, map[string]bool{"Design": true})
}
