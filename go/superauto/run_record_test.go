package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
)

// worktreesKept joins kept roots by equality, never by substring: a root
// nested inside one already kept (/w/a inside /w/a/b's text) is still added,
// on the text path of a run without the record and in the record alike
// (vision's 6c condition a; the old scripts' `case *"$wk"*` dropped it).
func TestWorktreesKeptJoinsNestedRoots(t *testing.T) {
	t.Parallel()
	needBash(t)
	for _, record := range []bool{false, true} {
		dir := t.TempDir()
		run := filepath.Join(dir, "run.md")
		if record {
			createRunMD(t, dir, run, ctxScript(t, dir), "demo goal")
		} else if err := os.WriteFile(run, []byte("phase: code\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		kept := filepath.Join(dir, "kept.txt")
		fallback := func(roots ...string) {
			t.Helper()
			if err := os.WriteFile(kept, []byte(strings.Join(roots, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{"-c", runBucketsScript, "run-buckets", run, "false", filepath.Join(dir, "missing-review.md"), kept}
			if record {
				args = append(args, realRunRecord(t))
			}
			if out, err := exec.Command("bash", args...).CombinedOutput(); err != nil {
				t.Fatalf("run-buckets: %v\n%s", err, out)
			}
		}
		fallback("/w/a/b")
		fallback("/w/a")
		text, err := os.ReadFile(run)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), "  worktreesKept: /w/a/b, /w/a\n") {
			t.Errorf("record=%v: worktreesKept after /w/a/b then /w/a:\n%s", record, text)
		}
	}
}

// rr runs the run record's writer and reader; it returns stdout, stderr and
// the exit code.
func rr(t *testing.T, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command("node", append([]string{realRunRecord(t)}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if x, ok := err.(*exec.ExitError); ok {
		code = x.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

// A run.md written before the record can hold a field twice. The legacy
// reader takes the FIRST line, the whole value after "name: ", in the
// writer's reader (run-record.mjs get) and in Go (legacyField, runMDFacts)
// alike: the choice every first-line reader (readRunField, run-marker,
// run-digest, compare-runs) made, which report-status's awk (last line) did
// not (vision's 6c condition c; report-status moves to the reader in 6c2).
func TestLegacyRunMDDuplicateFieldsTakeTheFirstLine(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := filepath.Join(dir, "run.md")
	text := "# super-auto run — demo\n\nphase: code\nepic: E1\nscopeGrade: held: a: b\nphase: done\nepic: E2\n"
	if err := os.WriteFile(run, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{"phase": "code", "epic": "E1", "scopeGrade": "held: a: b"} {
		if out, _, code := rr(t, "", "get", "--run", run, "--field", field); code != 0 || strings.TrimSpace(out) != want {
			t.Errorf("get %s = %q exit %d, want %q (the first line, whole)", field, out, code, want)
		}
		if got, _ := legacyField(text, field); got != want {
			t.Errorf("legacyField %s = %q, want %q", field, got, want)
		}
	}
	if phase, epic := runMDFacts(text); phase != "code" || epic != "E1" {
		t.Errorf("runMDFacts = %q %q, want code E1", phase, epic)
	}
}

// The record (sw-y7pu 6c): one writer, a field set twice is one line, an
// unknown field or a value with a line break is refused, a run.md without
// the marker stays on the text path, a marker without run.json is the typed
// error, and the rendered run.md keeps the lines today's readers parse.
func TestRunRecordWriter(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := filepath.Join(dir, "run.md")
	createRunMD(t, dir, run, ctxScript(t, dir), "demo goal")
	set := func(field, value string) int {
		t.Helper()
		_, _, code := rr(t, "", "set", "--run", run, "--field", field, "--value", value)
		return code
	}
	if set("roastCodeExit", "thrash") != 0 || set("roastCodeExit", "converged") != 0 {
		t.Fatal("set failed")
	}
	text, _ := os.ReadFile(run)
	if strings.Count(string(text), "roastCodeExit:") != 1 || !strings.Contains(string(text), "roastCodeExit: converged\n") {
		t.Errorf("a field set twice is not one line:\n%s", text)
	}
	if code := set("bogus", "x"); code != 2 {
		t.Errorf("an unknown field: exit %d, want 2", code)
	}
	if code := set("scopeGrade", "a\nb"); code != 2 {
		t.Errorf("a value with a line break: exit %d, want 2", code)
	}
	if _, _, code := rr(t, "", "phase", "--run", run, "--token", "nonsense"); code != 2 {
		t.Errorf("a phase not in the vocabulary: exit %d, want 2", code)
	}
	if _, _, code := rr(t, `{"invocationId":"i1","workspace":"/w"}`, "approve", "--run", run, "--type", "review-collection"); code != 0 {
		t.Fatal("approve failed")
	}
	text, _ = os.ReadFile(run)
	if !strings.Contains(string(text), "\napprovals:\n- review-collection · {\"invocationId\":\"i1\",\"workspace\":\"/w\"}\n") {
		t.Errorf("approval not rendered as today's line:\n%s", text)
	}
	format, _ := os.ReadFile(filepath.Join(dir, FormatPath))
	if !strings.Contains(string(format), `"run":1`) {
		t.Errorf("format.json %s lacks the run marker", format)
	}
	// The marker without its record is the typed error, for every verb.
	if err := os.Rename(filepath.Join(dir, runRecordSidecar), filepath.Join(dir, "moved.json")); err != nil {
		t.Fatal(err)
	}
	for _, verb := range [][]string{{"get", "--field", "phase"}, {"read"}, {"set", "--field", "epic", "--value", "E"}} {
		if _, stderr, code := rr(t, "", append([]string{verb[0], "--run", run}, verb[1:]...)...); code != 3 || !strings.Contains(stderr, "missing-record") {
			t.Errorf("%v with the marker and no run.json: exit %d %s, want 3", verb, code, stderr)
		}
	}
	// A run.md without the marker (a held run's): the text path, exit 7.
	legacyDir := t.TempDir()
	legacy := filepath.Join(legacyDir, "run.md")
	if err := os.WriteFile(legacy, []byte("phase: code\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, code := rr(t, "", "set", "--run", legacy, "--field", "epic", "--value", "E1"); code != 7 {
		t.Errorf("set on a run without the record: exit %d, want 7 (text path)", code)
	}
	if b, _ := os.ReadFile(legacy); string(b) != "phase: code\n" {
		t.Errorf("the text path's run.md was edited by the writer: %q", b)
	}
}

// Code's bucket snapshot accumulates completed across launches (minus ids
// now escalated, pending a retry or parked) and replaces the rest.
func TestRunRecordBucketsAccumulateCompleted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := filepath.Join(dir, "run.md")
	createRunMD(t, dir, run, ctxScript(t, dir), "demo goal")
	snap := func(js string) {
		t.Helper()
		if _, stderr, code := rr(t, js, "buckets", "--run", run); code != 0 {
			t.Fatalf("buckets: exit %d %s", code, stderr)
		}
	}
	snap(`{"completed":["a","b"],"escalated":[],"pendingRetry":[],"parked":[],"stalled":false,"review":"ready","sweep":"s1","kept":[]}`)
	snap(`{"completed":["c"],"escalated":["a"],"pendingRetry":[],"parked":[],"stalled":true,"review":"none","sweep":"s2","kept":[]}`)
	out, _, code := rr(t, "", "read", "--run", run)
	if code != 0 {
		t.Fatal("read failed")
	}
	st, err := decodeRunState(shell.Result{Stdout: out})
	if err != nil {
		t.Fatal(err)
	}
	b := st.Record.CodeBuckets
	if b == nil || strings.Join(b.Completed, ",") != "b,c" || strings.Join(b.Escalated, ",") != "a" || b.Stalled == nil || !*b.Stalled || *b.Sweep != "s2" {
		t.Errorf("buckets after two snapshots: %+v", b)
	}
}
