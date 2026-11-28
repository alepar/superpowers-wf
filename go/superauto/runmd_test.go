package superauto

import (
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"

	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func needBash(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
}

// ctxScript is a context-preflight stand-in that prints two lines: the file
// must keep the first, verbatim.
func ctxScript(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "context-preflight")
	if err := os.WriteFile(p, []byte("echo 'Context: claude · planner=200K/167K'\necho 'second line'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func createRunMD(t *testing.T, dir, path, ctx string, idea string) string {
	t.Helper()
	out, err := exec.Command("bash", "-c", runMDCreateScript, "run-md", path, "2026-11-04-demo",
		"false", "true", "false", "true", "workflow", "demo-20261104T010203", ctx, idea, "main", "", "", "", "", "", realRunRecord(t)).CombinedOutput()
	if err != nil {
		t.Fatalf("create script: %v\n%s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRunMDCreateFormat(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "docs", "runs", "demo", "run.md")
	got := createRunMD(t, dir, path, ctxScript(t, dir), "first line\nsecond line")
	want := "# super-auto run — 2026-11-04-demo\n" +
		"\n" +
		"flags: planOneShot=f skipPlanRoast=t skipCodeRoast=f autonomous=t\n" +
		"phase: design\n" +
		"codeMechanism: Workflow\n" +
		"runTag: demo-20261104T010203\n" +
		"context: Context: claude · planner=200K/167K\n" +
		"\n" +
		"idea: first line second line\n" +
		"branch: super-auto/2026-11-04-demo\n" +
		"base: main\n"
	if got != want {
		t.Fatalf("run.md:\n%s\nwant:\n%s", got, want)
	}
	// A re-run leaves a live record alone.
	if err := os.WriteFile(path, []byte(got+"epic: E1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if again := createRunMD(t, dir, path, ctxScript(t, dir), "another idea"); again != got+"epic: E1\n" {
		t.Errorf("second run rewrote run.md:\n%s", again)
	}
	if left, _ := filepath.Glob(path + ".*"); len(left) != 0 {
		t.Errorf("temp files left behind: %v", left)
	}
}

// TestRunMDContextWarningsOneLine runs the real context-preflight under an
// explicitly pinned Claude environment with 200K models for every role, which
// produces one "warn:" per model family, and checks run.md keeps one line.
func TestRunMDContextWarningsOneLine(t *testing.T) {
	needBash(t)
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"model":"claude-sonnet-4-5"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Harness env set or cleared explicitly, never inherited from the session.
	t.Setenv("CLAUDECODE", "1")
	for _, k := range []string{"CODEX_THREAD_ID", "CLAUDE_CODE_SESSION_ID", "ANTHROPIC_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL",
		"ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "CLAUDE_CODE_AUTO_COMPACT_WINDOW"} {
		t.Setenv(k, "")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	script := filepath.Join(realRoot(t), "super-code", "scripts", "context-preflight")
	raw, err := exec.Command("bash", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), " · warn: "); n < 2 {
		t.Fatalf("fixture must produce several warnings, got %d: %s", n, raw)
	}
	dir := t.TempDir()
	got := createRunMD(t, dir, filepath.Join(dir, "run.md"), script, "idea")
	var ctxLines []string
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "context:") {
			ctxLines = append(ctxLines, l)
		}
	}
	if len(ctxLines) != 1 {
		t.Fatalf("want one context line:\n%s", got)
	}
	if n := strings.Count(ctxLines[0], "warn:"); n != 1 {
		t.Errorf("want one collapsed warning, got %d: %s", n, ctxLines[0])
	}
	if !strings.Contains(ctxLines[0], "planner=") || strings.Contains(ctxLines[0], "ANTHROPIC_DEFAULT") {
		t.Errorf("context line lost its windows or kept per-role fixes: %s", ctxLines[0])
	}
}

func TestRunMDCreateSubagentsMechanism(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "run.md")
	out, err := exec.Command("bash", "-c", runMDCreateScript, "run-md", path, "s",
		"true", "false", "false", "false", "subagents", "t", ctxScript(t, dir), "i", "main").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(path)
	for _, line := range []string{"codeMechanism: ordinary-subagents", "flags: planOneShot=t skipPlanRoast=f skipCodeRoast=f autonomous=f"} {
		if !strings.Contains(string(b), line+"\n") {
			t.Errorf("run.md lacks %q:\n%s", line, b)
		}
	}
}

func setField(t *testing.T, path, field, value string) {
	t.Helper()
	if out, err := exec.Command("bash", "-c", runFieldScript, "run-field", field, value, path).CombinedOutput(); err != nil {
		t.Fatalf("set %s: %v\n%s", field, err, out)
	}
}

func TestRunFieldReplacesAndAppends(t *testing.T) {
	t.Parallel()
	needBash(t)
	path := filepath.Join(t.TempDir(), "run.md")
	start := "# title\n\nphase: design\nphaseX: keep\nidea: a: b\nroastCodeExit: old\nroastCodeExit: dup\n"
	if err := os.WriteFile(path, []byte(start), 0o644); err != nil {
		t.Fatal(err)
	}
	setField(t, path, "phase", "code")
	setField(t, path, "roastCodeExit", "capped")
	setField(t, path, "roastCodeCapped", `capped-round-3 · docs/r\n3.md & more`)
	got, _ := os.ReadFile(path)
	want := "# title\n\nphase: code\nphaseX: keep\nidea: a: b\nroastCodeExit: capped\nroastCodeExit: dup\n" +
		`roastCodeCapped: capped-round-3 · docs/r\n3.md & more` + "\n"
	if string(got) != want {
		t.Fatalf("run.md:\n%s\nwant:\n%s", got, want)
	}
	if left, _ := filepath.Glob(path + ".*"); len(left) != 0 {
		t.Errorf("temp files left behind: %v", left)
	}
}

func TestRunWritersTakeHostileValuesAsData(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	hostile := "x$(touch pwn)"
	path := filepath.Join(dir, "run.md")
	cmd := exec.Command("bash", "-c", runMDCreateScript, "run-md", path, hostile,
		"false", "false", "false", "false", "workflow", hostile, ctxScript(t, dir), hostile, hostile)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cmd = exec.Command("bash", "-c", runFieldScript, "run-field", hostile, hostile, path)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwn")); err == nil {
		t.Fatal("a value was executed: pwn exists")
	}
	b, _ := os.ReadFile(path)
	for _, line := range []string{"# super-auto run — " + hostile, "idea: " + hostile, "branch: super-auto/" + hostile,
		"base: " + hostile, "runTag: " + hostile, hostile + ": " + hostile} {
		if !strings.Contains(string(b)+"\n", line+"\n") {
			t.Errorf("run.md lacks the literal line %q:\n%s", line, b)
		}
	}
}

func TestParsePhase(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		want Phase
		ok   bool
	}{
		{"code\n", PhaseCode, true},
		{"roast-design (skipped)\n", PhaseRoastDesign, true},
		{"  fix-loop  ", PhaseFixLoop, true},
		{"capped-blocking\n", "", false},
		{"", "", false},
		{"bogus", "", false},
	} {
		got, ok := parsePhase(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parsePhase(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// The producer and the real consumer agree: report-status from the real 6.8
// skills root accepts the file the create script wrote.
func TestRealReportStatusAcceptsCreatedRunMD(t *testing.T) {
	t.Parallel()
	root := realRoot(t)
	needBash(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "run.md")
	createRunMD(t, dir, path, filepath.Join(root, "super-code", "scripts", "context-preflight"), "an idea")
	out, err := exec.Command("bash", filepath.Join(root, "super-auto", "scripts", "report-status"), path).CombinedOutput()
	if err != nil {
		t.Fatalf("report-status rejected the created run.md: %v\n%s", err, out)
	}
	if !strings.HasPrefix(string(out), "status: ") {
		t.Errorf("report-status output %q, want a status line", out)
	}
}

func writeBuckets(t *testing.T, root, runMD, review string, stalled string, kept ...string) {
	t.Helper()
	args := append([]string{"-c", runBucketsScript, "run-buckets", runMD, stalled, review}, kept...)
	cmd := exec.Command("bash", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("buckets script: %v\n%s", err, out)
	}
}

func TestRunBucketsReplacesTheBlock(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	runMD := filepath.Join(dir, "run.md")
	base := "flags: a=t\nphase: code\ncodeBuckets:\n  stalled: false\n  review: old\nbranch: b\n"
	if err := os.WriteFile(runMD, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	// No review file: review none; the old block is replaced, the lines after it stay.
	writeBuckets(t, dir, runMD, filepath.Join(dir, "absent.md"), "true")
	got, _ := os.ReadFile(runMD)
	if want := "flags: a=t\nphase: code\nbranch: b\ncodeBuckets:\n  stalled: true\n  review: none\n  worktreesKept: \n"; string(got) != want {
		t.Errorf("run.md:\n%s\nwant:\n%s", got, want)
	}
	// A review file: the line under its Verdict heading is recorded, and the block is still one block.
	review := filepath.Join(dir, "final-review.md")
	if err := os.WriteFile(review, []byte("## Verdict\nready\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuckets(t, dir, runMD, review, "false")
	got, _ = os.ReadFile(runMD)
	if n := strings.Count(string(got), "codeBuckets:"); n != 1 || !strings.Contains(string(got), "  stalled: false\n  review: ready\n  worktreesKept: \n") {
		t.Errorf("run.md after a second write:\n%s", got)
	}
}

// TestRunBucketsWorktreesKept: the kept file's entries become one
// worktreesKept line joined by ", " (blank lines dropped); an absent or empty
// file leaves the value empty, and a later write replaces the earlier value.
func TestRunBucketsWorktreesKept(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	runMD := filepath.Join(dir, "run.md")
	if err := os.WriteFile(runMD, []byte("phase: code\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(dir, "worktrees-kept.txt")
	if err := os.WriteFile(kept, []byte("/w/a — a is not merged into i\n\n/w/b — uncommitted or untracked changes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuckets(t, dir, runMD, filepath.Join(dir, "absent.md"), "true", kept)
	got, _ := os.ReadFile(runMD)
	if want := "phase: code\ncodeBuckets:\n  stalled: true\n  review: none\n  worktreesKept: /w/a — a is not merged into i, /w/b — uncommitted or untracked changes\n"; string(got) != want {
		t.Errorf("run.md:\n%s\nwant:\n%s", got, want)
	}
	if err := os.WriteFile(kept, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuckets(t, dir, runMD, filepath.Join(dir, "absent.md"), "true", kept)
	got, _ = os.ReadFile(runMD)
	if strings.Count(string(got), "codeBuckets:") != 1 || !strings.Contains(string(got), "  worktreesKept: /w/a — a is not merged into i, /w/b — uncommitted or untracked changes\n") {
		t.Errorf("run.md with an empty kept file:\n%s", got)
	}
}

// TestRealReportStatusStalledWhenCodeStalled runs the literal scripts against
// the real report-status: a stalled launch's block makes it print the stalled
// status, and a clean one with no review prints the missing-review qualifier.
func TestRealReportStatusStalledWhenCodeStalled(t *testing.T) {
	t.Parallel()
	root := realRoot(t)
	needBash(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	runMD := filepath.Join(dir, "run.md")
	if err := os.WriteFile(runMD, []byte("# super-auto run — demo\n\nflags: planOneShot=f skipPlanRoast=f skipCodeRoast=f autonomous=t\nphase: code\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status := func() string {
		cmd := exec.Command("bash", filepath.Join(root, "super-auto", "scripts", "report-status"), runMD)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("report-status: %v", err)
		}
		return string(out)
	}
	writeBuckets(t, dir, runMD, filepath.Join(dir, "absent.md"), "true")
	if got := status(); !strings.Contains(got, "stalled at phase code") {
		t.Errorf("a stalled launch: report-status printed %q, want stalled at phase code", got)
	}
	writeBuckets(t, dir, runMD, filepath.Join(dir, "absent.md"), "false")
	if got := status(); strings.Contains(got, "stalled at phase code") {
		t.Errorf("a drained launch: report-status printed %q, want no stalled status", got)
	}
}

func TestRunMDCreateRefusesLegacyRun(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	legacy := filepath.Join(dir, "wt", "docs", "superpowers", "runs", "demo", "run.md")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("phase: code\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "records", "run.md")
	out, err := exec.Command("bash", "-c", runMDCreateScript, "run-md", path, "demo",
		"false", "true", "false", "true", "workflow", "tag", ctxScript(t, dir), "idea", "main", legacy).CombinedOutput()
	if err == nil {
		t.Fatalf("legacy run accepted:\n%s", out)
	}
	if want := "run predates the records root (sw-2ku I1): finish it on the previous binary or start a new run"; strings.TrimSpace(string(out)) != want {
		t.Fatalf("message = %q, want %q", out, want)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("records dir written for a legacy run: %v", err)
	}
	// With a live {records}/run.md the legacy file is ignored (resume).
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("live\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-c", runMDCreateScript, "run-md", path, "demo",
		"false", "true", "false", "true", "workflow", "tag", ctxScript(t, dir), "idea", "main", legacy).CombinedOutput(); err != nil {
		t.Fatalf("resume refused: %v\n%s", err, out)
	}
}

// A super-code entry passes its skill and first phase: the header and the
// phase line follow them, the rest of the file is unchanged.
func TestRunMDCreateHeaderFromEntry(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "run.md")
	out, err := exec.Command("bash", "-c", runMDCreateScript, "run-md", path, "demo",
		"false", "false", "false", "true", "workflow", "tag", ctxScript(t, dir), "i", "main", "", "super-code", "code").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), "# super-code run — demo\n") || !strings.Contains(string(b), "\nphase: code\n") ||
		strings.Contains(string(b), "phase: design") {
		t.Errorf("run.md header or phase not from the entry:\n%s", b)
	}
}

// A known epic is written as an epic: line after the phase; an absent one writes none.
func TestRunMDCreateEpicLine(t *testing.T) {
	t.Parallel()
	needBash(t)
	for _, c := range []struct{ epic, want string }{{"E9", "\nphase: code\nepic: E9\ncodeMechanism:"}, {"", "\nphase: code\ncodeMechanism:"}} {
		dir := t.TempDir()
		path := filepath.Join(dir, "run.md")
		out, err := exec.Command("bash", "-c", runMDCreateScript, "run-md", path, "demo",
			"false", "false", "false", "true", "workflow", "tag", ctxScript(t, dir), "i", "main", "", "super-code", "code", c.epic).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if b, _ := os.ReadFile(path); !strings.Contains(string(b), c.want) {
			t.Errorf("epic %q: run.md lacks %q:\n%s", c.epic, c.want, b)
		}
	}
}

// A successor that finds no worktree takes the fresh path (ResumeDiscovery
// none), but its records carry the predecessor's run.md. The fresh mode writes
// a new run.md over it: the carried phase, epic and roastCodeExit (which would
// skip the code roast) are gone, and the written edge records only the
// predecessor line. Without the mode, as the entries call it, a carried run.md
// is left alone.
func TestRunMDFreshPathRewritesCarriedRunMD(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	path := filepath.Join(runs, "r1.2", "records", "run.md")
	if err := os.MkdirAll(filepath.Join(runs, "r1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	carried := "# super-auto run — demo\n\nphase: done\nepic: E1\nroastCodeExit: converged\npredecessor: r0\ncodeBuckets:\n  stalled: false\n"
	write := func(mode string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(carried), 0o644); err != nil {
			t.Fatal(err)
		}
		args := []string{"-c", runMDCreateScript, "run-md", path, "demo", "false", "false", "false", "true", "workflow", "tag",
			ctxScript(t, dir), "idea", "main", "", "super-auto", "design", ""}
		if mode != "" {
			args = append(args, mode)
		}
		if out, err := exec.Command("bash", args...).CombinedOutput(); err != nil {
			t.Fatalf("create script (%q): %v\n%s", mode, err, out)
		}
		b, _ := os.ReadFile(path)
		return string(b)
	}
	if got := write(""); got != carried {
		t.Fatalf("without the fresh mode a carried run.md was rewritten:\n%s", got)
	}
	write("fresh")
	if out, err := exec.Command("bash", "-c", runPredecessorScript, "run-predecessor", path, "r1.2").CombinedOutput(); err != nil {
		t.Fatalf("predecessor script: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(path)
	got := string(b)
	for _, stale := range []string{"phase: done", "epic:", "roastCodeExit:", "predecessor: r0", "codeBuckets:"} {
		if strings.Contains(got, stale) {
			t.Errorf("fresh run.md keeps the carried %q:\n%s", stale, got)
		}
	}
	for _, want := range []string{"# super-auto run — demo\n", "phase: design\n", "predecessor: r1\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("fresh run.md lacks %q:\n%s", want, got)
		}
	}
	// super-auto's WriteRunMD passes the fresh mode, and its written edge
	// records the predecessor line.
	w := topState(t, "WriteRunMD")
	if n := len(w.Argv); n < 2 || w.Argv[n-2] != "fresh" || w.Argv[n-1] != runRecordAsset {
		t.Errorf("super-auto WriteRunMD argv %v does not end with the fresh mode", w.Argv)
	}
	recorded := false
	for _, e := range w.Edges {
		for _, ef := range e.Effects {
			recorded = recorded || e.To == "CreateRunMD" && strings.Contains(ef, "key=run-field/{slug}/predecessor/{run}")
		}
	}
	if !recorded {
		t.Errorf("WriteRunMD's written edge records no predecessor line: %+v", w.Edges)
	}
}

// runPhase runs runPhaseScript on a run.md holding carried, with models (JSON)
// on stdin, and returns the file after.
func runPhase(t *testing.T, carried, token, models string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run.md")
	if err := os.WriteFile(path, []byte(carried), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", runPhaseScript, "run-field", "phase", token, path)
	cmd.Stdin = strings.NewReader(models)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("phase script: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A phase write sets the phase line and, from the run's resolved models (the
// {resolvedModels} binding on stdin), the models line: lightest tier first,
// replaced in place or added after the phase line; none resolved reads
// "harness defaults", and empty stdin leaves the models line alone.
func TestRunPhaseRecordsTheResolvedModels(t *testing.T) {
	t.Parallel()
	needBash(t)
	needJQ(t)
	const head = "# super-auto run — demo\n\nflags: x\n"
	for name, c := range map[string]struct{ carried, models, want string }{
		"added after phase": {
			head + "phase: design\nrunTag: t\ncodeBuckets:\n  stalled: false\n", `{"strong":"opus","light":"haiku","standard":"sonnet"}`,
			head + "phase: code\nmodels: light=haiku standard=sonnet strong=opus (as of phase code; wf status shows the current map)\nrunTag: t\ncodeBuckets:\n  stalled: false\n",
		},
		"replaced in place": {
			head + "phase: code\nrunTag: t\nmodels: top=fable\n", `{"top":"gpt-6.2-astra","strong":"gpt-6.2-astra"}`,
			head + "phase: report\nrunTag: t\nmodels: strong=gpt-6.2-astra top=gpt-6.2-astra (as of phase report; wf status shows the current map)\n",
		},
		"none resolved": {
			head + "phase: code\n", `{}`,
			head + "phase: report\nmodels: harness defaults (as of phase report; wf status shows the current map)\n",
		},
		"no stdin": {
			head + "phase: code\nmodels: top=fable\n", ``,
			head + "phase: report\nmodels: top=fable\n",
		},
		"no phase line yet": {
			head, `{"light":"haiku"}`,
			head + "phase: report\nmodels: light=haiku (as of phase report; wf status shows the current map)\n",
		},
	} {
		token := "report"
		if name == "added after phase" {
			token = "code"
		}
		if got := runPhase(t, c.carried, token, c.models); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, c.want)
		}
	}
}

func stubRunMD(world *wftest.World) {
	wftest.Exit(world, 0, "bash", "-c", runMDCreateScript)
	wftest.Exit(world, 0, "bash", "-c", runMDCreateFromStdinScript)
}

func TestRunMDCreateStreamsLaunchTextPastArgvLimit(t *testing.T) {
	t.Parallel()
	needBash(t)
	path := filepath.Join(t.TempDir(), "run.md")
	goal := strings.Repeat("one sentence. ", 12_000) + "\nfinal outcome.\n"
	command := exec.Command("bash", "-c", runMDCreateFromStdinScript, "run-md", path, "overflow",
		"false", "false", "false", "true", "workflow", "test", "/does-not-exist",
		"", "main", "", "super-auto", "design", "", "fresh")
	command.Stdin = strings.NewReader(goal)
	if raw, err := command.CombinedOutput(); err != nil {
		t.Fatalf("stream launch goal: %v: %s", err, raw)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "idea: "+strings.ReplaceAll(goal, "\n", " ")+"\n") {
		t.Fatal("run.md lost part of the streamed goal")
	}
}
