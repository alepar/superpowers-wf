package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The brief is the ceiling file followed by the request byte for byte; a
// role reads its sentence then the brief, and nothing when there is none.
func TestRunBriefIsTheCeilingThenTheVerbatimRequest(t *testing.T) {
	t.Parallel()
	ceiling, err := filepath.Abs("../../skills/super-auto/run-brief.md")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "records", runBriefPath)
	request := "add a `--dry-run` flag\n\nkeep $HOME untouched; \"quotes\" stay\n"
	cmd := exec.Command("bash", "-c", runBriefScript, "run-brief", out, ceiling)
	cmd.Stdin = strings.NewReader(request)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run brief script: %v: %s", err, b)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	head, err := os.ReadFile(ceiling)
	if err != nil {
		t.Fatal(err)
	}
	if want := string(head) + request + "\n"; string(got) != want {
		t.Fatalf("brief:\n%s\nwant:\n%s", got, want)
	}
	text, _ := briefReviewer.render(shell.Result{Stdout: string(got)})
	if !strings.HasPrefix(text, string(briefReviewer)+"\n\n# Run brief") || !strings.Contains(text, request[:20]) {
		t.Errorf("reviewer input:\n%s", text)
	}
	for _, r := range []shell.Result{{}, {Stdout: " \n"}, {Exit: 1, Stdout: "x"}} {
		if text, _ := briefFixer.render(r); text != "" {
			t.Errorf("no brief %+v rendered %q, want empty", r, text)
		}
	}
}

// The brief is written on the way into Design only when the option is on.
func TestRunBriefIsWrittenOnlyWhenTheOptionIsOn(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		r := newTopRun(t)
		r.verdictClean(topReport1)
		var writes []string
		wftest.OnApply(r.world, func(e wf.ExternalEffect) {
			var a struct{ Argv []string }
			raw, _ := json.Marshal(e.Args)
			_ = json.Unmarshal(raw, &a)
			if len(a.Argv) > 5 && a.Argv[2] == runBriefScript {
				writes = append(writes, a.Argv[5])
			}
		})
		tr := r.run(t, Options{Autonomous: true, RunBrief: on}, happySteps()...)
		if tr.Terminal() == "" {
			t.Fatalf("RunBrief=%v: no terminal, route %v", on, tr.Route())
		}
		want := 0
		if on {
			want = 1
		}
		if len(writes) != want {
			t.Errorf("RunBrief=%v: brief writes %v, want %d", on, writes, want)
		}
		if on && len(writes) == 1 && !strings.HasSuffix(writes[0], "/super-auto/run-brief.md") {
			t.Errorf("brief ceiling %q, want the super-auto asset", writes[0])
		}
	}
}
