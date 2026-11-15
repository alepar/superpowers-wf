package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The successor notice names the phase the successor enters at; other stderr
// lines, and a notice whose phase is unknown, pass through unchanged.
func TestSuccessorWriterNamesTheEntryPhase(t *testing.T) {
	var out bytes.Buffer
	w := &successorWriter{w: &out, phase: func(id string) string {
		if id == "r.2" {
			return "code"
		}
		return ""
	}}
	for _, chunk := range []string{"warn: x\nprevious run r ended: stopped: blocked: ", "task E1.3; continuing as r.2\n", "previous run q ended: done; continuing as q.2\n", "tail"} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	w.flush()
	want := "warn: x\nprevious run r ended: stopped: blocked: task E1.3; continuing as r.2 from code\nprevious run q ended: done; continuing as q.2\ntail"
	if out.String() != want {
		t.Errorf("stderr %q, want %q", out.String(), want)
	}
}

func TestRunTargetReadsEntryAndStateDir(t *testing.T) {
	cfg := config()
	for _, c := range []struct {
		args            []string
		entry, stateDir string
	}{
		{[]string{"supercode", "--param", "slug=x"}, "supercode", cfg.DefaultStateDir},
		{[]string{"--state-dir", "/s"}, "superauto", "/s"},
		{[]string{"superdesign", "--state-dir=/d"}, "superdesign", "/d"},
	} {
		if e, s := runTarget(cfg, c.args); e != c.entry || s != c.stateDir {
			t.Errorf("runTarget(%v) = %s, %s; want %s, %s", c.args, e, s, c.entry, c.stateDir)
		}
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
