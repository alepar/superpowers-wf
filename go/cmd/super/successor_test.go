package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// Each entry keeps its own state dir: run picks it by the entry it starts
// (StateDirFor); the other verbs use the first entry's.
func TestEachEntryHasItsStateDir(t *testing.T) {
	cfg := config()
	if cfg.StateDirFor == nil || cfg.StateDirFor("supercode") != ".superpowers/state/supercode" {
		t.Errorf("StateDirFor(supercode) is not .superpowers/state/supercode")
	}
	if cfg.DefaultStateDir != ".superpowers/state/superauto" {
		t.Errorf("DefaultStateDir = %q, want the first entry's", cfg.DefaultStateDir)
	}
}

// `run` on a live run attaches it; on an ended run it starts a successor with
// a new run id and says so, naming the phase it enters at
// (escalation-and-recovery C1). A one-state
// definition named like the supercode entry, whose successors enter at code,
// stands in for the entry.
func TestRunOnAnEndedRunNamesTheSuccessorEntry(t *testing.T) {
	type (
		Start struct{}
		End   struct{}
	)
	d := wf.New(superauto.EntrySuperCode)
	slug := d.Param("slug")
	d.RunKey(slug)
	start := wf.NewCompute[Start, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	end := wf.NewTerminal[End](d, wf.Success)
	next := start.To(end, "done")
	start.Route(func(bool, wf.Ctx) wf.Edge[Start] { return next }, next)
	cfg := wf.MainConfig{Defs: []wf.Registration{{Def: d}}, Binary: "super", DefaultStateDir: filepath.Join(t.TempDir(), "state")}
	ws := t.TempDir()
	run := func(args ...string) (string, string) {
		var out, er bytes.Buffer
		if code := cli(cfg, append(args, "--workspace", ws), &out, &er); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, er.String())
		}
		return strings.TrimSpace(out.String()), er.String()
	}
	first, _ := run("run", superauto.EntrySuperCode, "--param", "slug=x")
	// A run that has not ended (live, or waiting on a human) is attached,
	// never succeeded.
	if again, notice := run("run", superauto.EntrySuperCode, "--param", "slug=x"); again != first || strings.Contains(notice, "previous run") {
		t.Errorf("run on the live run %s printed %q, stderr %q; want the same run attached", first, again, notice)
	}
	// wf next advances the one-state run to its terminal: exit 7, ended.
	var out, er bytes.Buffer
	if code := cli(cfg, []string{"wf", "next", "0"}, &out, &er); code != 7 {
		t.Fatalf("next exited %d: %s%s; want 7, the run ended", code, out.String(), er.String())
	}
	second, notice := run("run", superauto.EntrySuperCode, "--param", "slug=x")
	if second == first || second == "" {
		t.Fatalf("run on the ended run %s printed %q, want a successor id", first, second)
	}
	if want := "previous run " + first + " ended: "; !strings.Contains(notice, want) || !strings.Contains(notice, "; continuing as "+second+" from code\n") {
		t.Errorf("stderr %q, want the successor notice ending \"continuing as %s from code\"", notice, second)
	}
}

// run without --workspace defaults to the worktree's top level, so a run
// started from a subdirectory runs on the whole worktree; an explicit
// --workspace is kept (the preflight refuses one that is not a top level),
// and other verbs are untouched (sw-tagk).
func TestRunWorkspaceDefaultsToTheTopLevel(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	sub := filepath.Join(dir, "docs", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got := topLevelWorkspace([]string{"run", "superauto", "--param", "goal=x"}, sub)
	if want := []string{"run", "superauto", "--workspace", dir, "--param", "goal=x"}; !slices.Equal(got, want) {
		t.Errorf("from a subdirectory = %q, want %q", got, want)
	}
	for _, kept := range [][]string{
		{"run", "superauto", "--workspace", sub},
		{"run", "superauto", "--workspace=" + sub},
		{"next", "--json"},
	} {
		if got := topLevelWorkspace(kept, sub); !slices.Equal(got, kept) {
			t.Errorf("%q became %q", kept, got)
		}
	}
	outside := t.TempDir()
	if got := topLevelWorkspace([]string{"run", "superauto"}, outside); !slices.Equal(got, []string{"run", "superauto"}) {
		t.Errorf("outside a worktree = %q", got)
	}
}
