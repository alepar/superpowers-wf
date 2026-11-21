package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The three agents of a local design level (its spec, its abstractions, its
// decomposition) share their Blocked class with the git, sync and dump
// writes on their own edges. An agent's own blocked report leaves the level
// unfinished, as its spent attempts do: an autonomous run sets the level
// aside with the gap recorded and goes on. A write that did not land, in
// either of the engine's wordings, is the environment's and stops with
// nothing recorded. An attended run stops for the person either way.

type (
	LocalBrainstorm struct{}
	LocalKeyAbs     struct{}
	LocalDecompose  struct{}
)

// localAgentCase is one local agent: the steps that reach it from the start
// of the level, its blocked report, its accepted hand-back and the first
// write on its own edge.
type localAgentCase struct {
	name          string
	before        []wftest.Step
	blocked, done wftest.Step
	adapter, op   string
	key           wf.Key
}

func localAgentCases() []localAgentCase {
	spec := wftest.SubmitAt("LocalBrainstorm", brainstormOut{Spec: Spec{Goal: "child"}})
	abs := wftest.SubmitAt("LocalKeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends Thing."})
	const why = "the parent's spec does not say what this level owns"
	return []localAgentCase{
		{"LocalBrainstorm", nil, wftest.Fail[LocalBrainstorm, brainstormOut](nil, wf.FailBlocked, why), spec,
			"git", "commit", wf.KeyOf("local-spec", "e1.1")},
		{"LocalKeyAbs", []wftest.Step{spec}, wftest.Fail[LocalKeyAbs, keyAbsOut](nil, wf.FailBlocked, why), abs,
			"shell", "run", wf.KeyOf("local-abs-apply", "e1.1")},
		{"LocalDecompose", []wftest.Step{spec, abs}, wftest.Fail[LocalDecompose, designPlan](nil, wf.FailBlocked, why), wftest.SubmitAt("LocalDecompose", designPlan{EpicID: "e1.1"}),
			"shell", "run", wf.KeyOf("local-tree", "e1.1", "initial")},
	}
}

// levelDesigned reports whether the run applied the write that marks e1.1
// designed (LocalClear's removal of sp:needs-design).
func levelDesigned(w *wftest.World) bool {
	return len(appliedKeys(w, "local-designed/")) > 0
}

// (a) An agent's blocked report in an autonomous run: the level is set
// aside, the root goes on to the end of the design, one gap names the level,
// nothing marks the level designed, and the run's end reads not ready.
func TestBlockedLocalAgentSetsTheLevelAside(t *testing.T) {
	for _, tc := range localAgentCases() {
		t.Run(tc.name, func(t *testing.T) {
			w := setAsideWorld()
			steps := append(append(designThroughCoverage()[:4], tc.before...), tc.blocked)
			steps = append(append(steps, designThroughCoverage()[4:]...), wftest.SubmitAt("GraphJudge", graphProposal{}))
			tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)
			route := tr.Route()
			spent := slices.Index(route, "super-design/DescendSpent")
			if tr.Terminal() != "DesignReady" || spent < 0 || route[spent+1] != "super-design/DescendCursor" || visitsOf(tr, "Descend") != 1 ||
				!slices.Contains(route, "super-design/design-local-s1/LocalDesignUnfinished") {
				t.Fatalf("terminal %q, want the level set aside at DescendSpent and the design run to its end: %v", tr.Terminal(), route)
			}
			if ex := appliedKeys(w, "cursor-exclude/"); len(ex) != 1 || fmt.Sprint(ex[0].Key) != "cursor-exclude/e1.1" {
				t.Errorf("exclusions %v, want e1.1 excluded once", ex)
			}
			entries := gateLedgerEntries(w)
			if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] Descend could not act: ") || !strings.Contains(entries[0], "e1.1 has no finished local design") {
				t.Errorf("gate ledger entries %q, want one gap naming the level", entries)
			}
			if levelDesigned(w) {
				t.Error("the set-aside level was marked designed (sp:needs-design removed)")
			}
			// The level's uncommitted spec is moved out of the specs
			// directory, in the integration worktree, before the entry.
			if q := appliedKeys(w, "level-spec-quarantine/"); len(q) != 1 || fmt.Sprint(q[0].Key) != "level-spec-quarantine/e1.1" ||
				!slices.Contains(argvOf(q[0]), "docs/superpowers/specs/demo/e1.1-design.md") || !slices.Contains(argvOf(q[0]), "/records/e1.1-design.unfinished.md") {
				t.Errorf("spec quarantine %v, want one for e1.1's spec into the records", q)
			}
			// Nothing of the blocked agent's own edge was applied.
			for _, e := range wftest.Applied(w) {
				if e.Adapter == tc.adapter && e.Op == tc.op && fmt.Sprint(e.Key) == fmt.Sprint(tc.key) {
					t.Errorf("the blocked agent's edge write was applied: %v", e.Key)
				}
			}
			endsNotReady(t, w, nil, "Descend could not act")
		})
	}
}

// stopsAsEnvironment asserts the level stopped the design with nothing
// recorded and nothing set aside.
func stopsAsEnvironment(t *testing.T, tr *wftest.Trace, w *wftest.World) {
	t.Helper()
	route := tr.Route()
	if tr.Terminal() != "DesignStopped" || !slices.Contains(route, "super-design/design-local-s1/LocalDesignStopped") || slices.Contains(route, "super-design/DescendSpent") {
		t.Errorf("terminal %q, want the level stopped (LocalDesignStopped) and not set aside: %v", tr.Terminal(), route[max(0, len(route)-6):])
	}
	if !slices.Contains(route, "super-design/design-local-s1/LocalAgentBlocked") {
		t.Errorf("the stop did not go through LocalAgentBlocked: %v", route[max(0, len(route)-6):])
	}
	if entries := gateLedgerEntries(w); len(entries) != 0 {
		t.Errorf("gate ledger entries %q, want none", entries)
	}
	if ex := appliedKeys(w, "cursor-exclude/"); len(ex) != 0 {
		t.Errorf("exclusions %v, want none", ex)
	}
}

// (b) A write on the agent's own edge fails, and (c) is cut at its intent
// and settled as not applied: the level stops as the environment's, also in
// an autonomous run.
func TestWriteFaultOnALocalAgentsEdgeStillStops(t *testing.T) {
	for _, tc := range localAgentCases() {
		reach := append(append(designThroughCoverage()[:4], tc.before...), tc.done)
		t.Run(tc.name+"/the write fails", func(t *testing.T) {
			w := setAsideWorld()
			wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
				if e.Adapter == tc.adapter && e.Op == tc.op && fmt.Sprint(e.Key) == fmt.Sprint(tc.key) {
					return "write failed: read-only file system"
				}
				return ""
			})
			tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, reach...)
			stopsAsEnvironment(t, tr, w)
		})
		t.Run(tc.name+"/the write is settled as not applied", func(t *testing.T) {
			w := setAsideWorld()
			wftest.EffectUnknown(w, tc.adapter, tc.op, tc.key)
			tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, append(reach, wftest.CrashAfterIntent(tc.adapter, tc.op), wftest.Resume(), wftest.Settle(false))...)
			if _, reasons := notAppliedReasons(t, tr); len(reasons) != 1 {
				t.Fatalf("%d not-applied settlements journaled, want the one of the cut write: %v", len(reasons), tr.Route())
			}
			stopsAsEnvironment(t, tr, w)
		})
	}
}

// (d) An attended run stops at an agent's blocked report, as it did: nothing
// is recorded and nothing is set aside.
func TestBlockedLocalAgentStopsAnAttendedRun(t *testing.T) {
	for _, tc := range localAgentCases() {
		t.Run(tc.name, func(t *testing.T) {
			w := setAsideWorld()
			steps := append(append(append(designThroughCoverage()[:4], wftest.AnswerAt("TopSplit", string(splitApply))), tc.before...), tc.blocked)
			tr := runDesign(t, Options{}, w, steps...)
			stopsAsEnvironment(t, tr, w)
		})
	}
}

// A level set aside after its spec agent blocked is not read as designed by
// the level designed next: its spec is not among that level's sibling specs,
// and the spec the blocked agent may have left in the worktree was never
// committed.
func TestSetAsideLevelIsNotASiblingSpec(t *testing.T) {
	pending := func(id string) bd.Issue {
		return bd.Issue{ID: id, Parent: "e1", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}}
	}
	w := designWorld(pending("e1.1"), pending("e1.2"), bd.Issue{ID: "l1"})
	next := "e1.1"
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"local-cursor"`) {
			b, _ := json.Marshal(shell.Result{Stdout: "next: " + next + " · depth: 1 · count: 1 · tripwire: none\n" + `[{"id":"` + next + `","description":"child goal"}]`})
			return b, true
		}
		return designScriptReads(d)
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "cursor-exclude/") {
			next = "e1.2"
		}
	})
	blocked := wftest.Fail[LocalBrainstorm, brainstormOut](nil, wf.FailBlocked, "the parent's spec does not say what this level owns")
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, append(designThroughCoverage()[:4], blocked)...)
	var levels []LocalDesignInput
	for _, rec := range records(tr, wf.JournalChildSpawned) {
		var sp wf.ChildSpawnedData
		if err := json.Unmarshal(rec.Data, &sp); err != nil {
			t.Fatal(err)
		}
		if sp.Def != "design-local-s1" {
			continue
		}
		var in LocalDesignInput
		if err := tr.DecodeValue(sp.Input, &in); err != nil {
			t.Fatal(err)
		}
		levels = append(levels, in)
	}
	if len(levels) != 2 || levels[0].LocalEpicID != "e1.1" || levels[1].LocalEpicID != "e1.2" {
		t.Fatalf("local levels entered %+v, want e1.1 set aside and e1.2 entered next: %v", levels, tr.Route())
	}
	if len(levels[1].SiblingSpecs) != 0 {
		t.Errorf("e1.2 reads sibling specs %v, want none: e1.1 has no finished design", levels[1].SiblingSpecs)
	}
	if len(appliedKeys(w, "local-spec/")) != 0 || levelDesigned(w) {
		t.Errorf("the set-aside level's spec was committed or the level marked designed: %v", appliedKeys(w, "local-spec/"))
	}
}

// setAsideWithFiledChildren runs an autonomous design whose level e1.1 is
// set aside after its decomposition agent blocked with children already
// filed: an open task, a held one, a child epic with an open task under it,
// and a closed task.
func setAsideWithFiledChildren(t *testing.T) (*wftest.Trace, *wftest.World) {
	t.Helper()
	under := func(id, parent, typ string, status bd.Status) bd.Issue {
		return bd.Issue{ID: id, Parent: parent, Type: typ, Status: status, Labels: []string{"sp:e1"}}
	}
	w := designWorld(bd.Issue{ID: "e1.1", Parent: "e1", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}}, bd.Issue{ID: "l1"},
		under("e1.1.1", "e1.1", "task", bd.Open), under("e1.1.2", "e1.1", "task", bd.InProgress), under("e1.1.3", "e1.1", "epic", bd.Open),
		under("e1.1.3.1", "e1.1.3", "task", bd.Open), under("e1.1.4", "e1.1", "task", bd.Closed))
	selected := true
	// The world's own tree read (designWorld's rows) stays under the cursor.
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"local-cursor"`) {
				out := "next: none · depth: 1 · count: 0 · tripwire: none\n"
				if selected {
					out = "next: e1.1 · depth: 1 · count: 1 · tripwire: none\n" + `[{"id":"e1.1","description":"child goal"}]`
				}
				b, _ := json.Marshal(shell.Result{Stdout: out})
				return b, true
			}
			return next(d)
		}
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "cursor-exclude/") {
			selected = false
		}
	})
	tc := localAgentCases()[2]
	steps := append(append(designThroughCoverage()[:4], tc.before...), tc.blocked)
	return runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...), w
}

// A level set aside with children already filed under it (its decomposition
// agent files them itself, and blocked midway) parks them on the set-aside's
// own edge: every open, unassigned work bead under the level at any depth,
// never one somebody holds, and the gap names both lists.
func TestSetAsideParksTheLevelsFiledChildren(t *testing.T) {
	tr, w := setAsideWithFiledChildren(t)
	if !slices.Contains(tr.Route(), "super-design/DescendSpent") || tr.Terminal() == "DesignStopped" {
		t.Fatalf("terminal %q, want the level set aside: %v", tr.Terminal(), tr.Route())
	}
	var parked []string
	for _, e := range appliedKeys(w, "park/") {
		parked = append(parked, fmt.Sprint(e.Key))
		if argv := argvOf(e); len(argv) < 8 || argv[7] != "true" {
			t.Errorf("park %v is not guarded to an unclaimed bead: %v", e.Key, argv[3:])
		}
	}
	if want := []string{"park/" + ParkTaskStranded + "/e1.1.1", "park/" + ParkTaskStranded + "/e1.1.3.1"}; !slices.Equal(parked, want) {
		t.Errorf("parked %v, want %v: the open children at any depth, not the held or the closed one, nor an epic", parked, want)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "children filed before the level was left unfinished, deferred: e1.1.1, e1.1.3.1") ||
		!strings.Contains(entries[0], "in progress, not deferred: e1.1.2") {
		t.Errorf("gate ledger entries %q, want the gap to name the deferred and the held children", entries)
	}
	// The parks are applied before the entry that names them.
	keys := []string{}
	for _, e := range wftest.Applied(w) {
		keys = append(keys, fmt.Sprint(e.Key))
	}
	if len(parked) == 0 {
		return
	}
	if p, g := slices.Index(keys, parked[len(parked)-1]), slices.IndexFunc(keys, func(k string) bool { return strings.HasPrefix(k, "gate-ledger/") }); p < 0 || g < p {
		t.Errorf("the gap entry was written before the parks: %v", keys[max(0, len(keys)-6):])
	}
}

// A level with nothing filed under it parks nothing, and the gap says so.
func TestSetAsideWithNoFiledChildParksNothing(t *testing.T) {
	w := setAsideWorld()
	tc := localAgentCases()[0]
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, append(designThroughCoverage()[:4], tc.blocked)...)
	entries := gateLedgerEntries(w)
	if len(appliedKeys(w, "park/")) != 0 || len(entries) != 1 || !strings.Contains(entries[0], "no child was filed under it, so none of its work is scheduled") {
		t.Errorf("parks %v, entries %q, want no park and a gap saying no child was filed: %v", appliedKeys(w, "park/"), entries, tr.Route())
	}
}

// The spec a blocked spec agent left uncommitted sits in the run's specs
// directory, and the fix round's commit stages that whole directory: on a
// real repository, with the real git adapter, the commit takes it. The
// set-aside's quarantine moves it into the records first, so the same commit
// leaves it out; a committed spec keeps its committed text; and a replay
// changes nothing.
func TestSetAsideQuarantinesTheUncommittedSpec(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	const specs, local = "docs/superpowers/specs/demo", "docs/superpowers/specs/demo/e1.1-design.md"
	repo := func(t *testing.T) (string, func(args ...string) string) {
		dir := t.TempDir()
		run := func(args ...string) string {
			t.Helper()
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %v: %s", args, err, out)
			}
			return string(out)
		}
		run("git", "init", "-q")
		write(t, filepath.Join(dir, specs, "demo-design.md"), "# root\n")
		run("git", "add", "-A")
		run("git", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "root spec")
		return dir, run
	}
	// The fix round's commit, as the design declares it, over the real adapter.
	fixCommit := func(t *testing.T, dir string) {
		t.Helper()
		t.Setenv("GIT_AUTHOR_NAME", "t")
		t.Setenv("GIT_AUTHOR_EMAIL", "t@t")
		t.Setenv("GIT_COMMITTER_NAME", "t")
		t.Setenv("GIT_COMMITTER_EMAIL", "t@t")
		write(t, filepath.Join(dir, specs, "demo-design.md"), "# root, fixed\n")
		if _, err := git.Runtime(git.Config{}).Apply(dir, git.Commit(wf.KeyOf("design-fix-specs", "demo", "1"), ".", "demo: design fix, round 1", specs)); err != nil {
			t.Fatalf("fix specs commit: %v", err)
		}
	}
	quarantine := func(run func(args ...string) string, dir string) {
		run("bash", "-c", levelSpecQuarantineScript, "level-spec-quarantine", local, filepath.Join(dir, "records", unfinishedSpecPath("e1.1")), filepath.Join(dir, "records", unfinishedStagedSpecPath("e1.1")), filepath.Join(dir, "records", unfinishedSpecDirPath("e1.1")))
	}
	t.Run("unquarantined, the fix commit takes it", func(t *testing.T) {
		dir, run := repo(t)
		write(t, filepath.Join(dir, local), "half a spec\n")
		fixCommit(t, dir)
		if tracked := run("git", "ls-files", "--", local); strings.TrimSpace(tracked) != local {
			t.Fatalf("the fix commit left the uncommitted local spec out (%q): the hazard this test pins is gone", tracked)
		}
	})
	t.Run("never committed: moved to the records", func(t *testing.T) {
		dir, run := repo(t)
		write(t, filepath.Join(dir, local), "half a spec\n")
		quarantine(run, dir)
		quarantine(run, dir) // a replay
		fixCommit(t, dir)
		kept, err := os.ReadFile(filepath.Join(dir, "records", unfinishedSpecPath("e1.1")))
		if err != nil || string(kept) != "half a spec\n" {
			t.Errorf("the spec was not kept in the records: %q %v", kept, err)
		}
		if tracked := run("git", "ls-files", "--", local); strings.TrimSpace(tracked) != "" {
			t.Errorf("the set-aside level's spec is tracked after the fix commit: %q", tracked)
		}
		if _, err := os.Stat(filepath.Join(dir, local)); !os.IsNotExist(err) {
			t.Errorf("the spec is still in the specs directory: %v", err)
		}
	})
	t.Run("committed, then changed: the changes kept apart, the committed text restored", func(t *testing.T) {
		dir, run := repo(t)
		write(t, filepath.Join(dir, local), "the committed spec\n")
		run("git", "add", "-A")
		run("git", "commit", "-q", "-m", "e1.1: local design")
		write(t, filepath.Join(dir, local), "the committed spec\nhalf an edit\n")
		quarantine(run, dir)
		fixCommit(t, dir)
		if got := run("git", "show", "HEAD:"+local); got != "the committed spec\n" {
			t.Errorf("the fix commit took the uncommitted edit: %q", got)
		}
		if kept, _ := os.ReadFile(filepath.Join(dir, "records", unfinishedSpecPath("e1.1"))); string(kept) != "the committed spec\nhalf an edit\n" {
			t.Errorf("the edit was not kept in the records: %q", kept)
		}
	})
	t.Run("committed as it stands: left alone", func(t *testing.T) {
		dir, run := repo(t)
		write(t, filepath.Join(dir, local), "the committed spec\n")
		run("git", "add", "-A")
		run("git", "commit", "-q", "-m", "e1.1: local design")
		quarantine(run, dir)
		if _, err := os.Stat(filepath.Join(dir, "records", unfinishedSpecPath("e1.1"))); !os.IsNotExist(err) {
			t.Errorf("a committed spec was copied to the records: %v", err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, local)); string(got) != "the committed spec\n" {
			t.Errorf("the committed spec changed: %q", got)
		}
	})
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
