package superauto

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A run recorded on fork b6e1d3de, before ReviewPackage existed, is cut where
// task lf2-eoe.1 enters Review: its Implement edge wrote a plain git diff as
// [DIFF_FILE] (p-after probe supercode-super-code-task-Review/0001, journal
// sha256 50bd4a4f, Seq 1..113). The code result added landing ranges,
// which requires a definition pin. A synthetic copy exercises the carried
// Review and its legacy-only package build for that same diff file.
func TestCarriedReviewRequiresPinAndRetainsLegacyPackageBuild(t *testing.T) {
	t.Parallel()
	f, err := os.Open("testdata/replay/review-carried-b6e1d3de.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var recs []wf.JournalRecord
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var r wf.JournalRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	if err := sc.Err(); err != nil || len(recs) != 113 {
		t.Fatalf("fixture: %d records, %v", len(recs), err)
	}
	run := recs[0].Run

	var def *wf.Def
	for _, r := range Registrations() {
		if r.Def.Name() == EntrySuperCode {
			def = r.Def
		}
	}
	w := newGateWorld()
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	// A state root makes the engine read the recording's path tokens as
	// this workspace, as a real run does: the Review's WORKTREE is a shell
	// word, which no unresolved token (it holds NUL) can be.
	skills, err := filepath.Abs("../../skills") // the real prompts: the carried Review renders the shipped template
	if err != nil {
		t.Fatal(err)
	}
	j, e := openReplayBehavior(t, recs, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), StateRoot: t.TempDir(), Assets: skills, Defs: []*wf.Def{def}, Adopt: true, RunDir: func(wf.RunID) string { return runDir }}, "Code (child super-code")
	var review *wf.Instruction
	for step := 0; step < 5 && review == nil; step++ {
		ins, err := e.Next(run, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		for i := range ins {
			if strings.HasSuffix(ins[i].State, "Review") && strings.Contains(ins[i].Child, "lf2-eoe.1") {
				review = &ins[i]
			}
		}
	}
	if review == nil {
		t.Fatal("the adopted run issued no Review for lf2-eoe.1")
	}

	unlock, err := j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	after, err := j.Records(run)
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	adopted := false
	for _, r := range after[len(recs):] {
		if r.Kind == wf.JournalMigrated {
			adopted = true
		}
		if strings.Contains(r.Instance, "lf2-eoe.1") && r.State == "ReviewPackage" {
			t.Errorf("the carried Review was routed through ReviewPackage: %s %s", r.Kind, r.Data)
		}
	}
	if !adopted {
		t.Error("no adoption was journaled")
	}

	diff := review.Inputs["DIFF_FILE"]
	if !strings.HasSuffix(diff, "/task-lf2-eoe.1-diff.patch") {
		t.Fatalf("Review DIFF_FILE %q, want the plain diff the old Implement edge wrote", diff)
	}
	prompt := review.Prompt
	if prompt == "" {
		if prompt, err = e.Prompt(run, review.Name); err != nil {
			t.Fatal(err)
		}
	}
	cmd := review.Inputs["PACKAGE_COMMAND"]
	wantCmd := "bash " + sink.Quote(filepath.Join(skills, "subagent-driven-development/scripts/review-package")) + " " + reviewExcludeShell() + " --import-trees " + sink.Quote(filepath.Join(skills, "super-code/scripts/import-trees")) +
		" --declared-dir " + sink.Quote(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(diff))), "import-patched")) + " --import-root vendor --import-root third_party " +
		sink.Quote(strings.TrimSuffix(diff, "-diff.patch")+"-brief.md") + " " + sink.Quote(review.Inputs["BASE"]) + " " + sink.Quote(review.Inputs["HEAD"]) + " " + sink.Quote(diff)
	if cmd != wantCmd {
		t.Errorf("PACKAGE_COMMAND %q, want %q", cmd, wantCmd)
	}
	for _, want := range []string{"Legacy only:", "`" + cmd + "`", "# Review package: " + review.Inputs["BASE"] + ".." + review.Inputs["HEAD"]} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the carried Review's prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "{{PACKAGE_COMMAND}}") || strings.Contains(prompt, "[DIFF_FILE]") {
		t.Error("the carried Review's prompt holds an unbound parameter")
	}
}
