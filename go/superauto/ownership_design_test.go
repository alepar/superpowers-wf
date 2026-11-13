package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The advisory wiring of the ownership closure: the decomposition's typed
// allocation (with the latest promotion repair laid over it) reaches the graph
// judge as its CLOSURE_REPORT; the judge's escalated lines become
// DesignResult.Decisions and the graph-decisions record, which design-status
// folds in as "decisions".
func TestDesignClosureReachesJudgeAndEscalationsAreRecorded(t *testing.T) {
	needBash(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	steps := designThroughCoverage()
	steps[2] = wftest.SubmitAt("Decompose", designPlan{EpicID: "e1", Items: []WorkItem{
		{Title: "t1", Owns: []string{"pkg.Helper"}},
		{Title: "t2", Consumes: []string{"pkg.Helper", "pkg.Orphan"}},
	}})
	escalated := []string{"closure: unowned pkg.Orphan · consumed by t2 · who builds pkg.Orphan?"}
	steps = append(steps, roastRound(Converged, 0, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Escalated: escalated}))
	w := designWorld()
	var decisions []wf.ExternalEffect
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "graph-decisions/") {
			decisions = append(decisions, e)
		}
	})
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if got := tr.Terminal(); got != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady; route %v", got, tr.Route())
	}

	var judgePrompt string
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if r.State == "GraphJudge" {
			judgePrompt = issuedAt(t, r).Prompt
		}
	}
	for _, line := range []string{
		"closure: unowned pkg.Orphan · consumed by t2",
		"closure: missing-edge t2 <- t1 · consumes pkg.Helper",
	} {
		if !strings.Contains(judgePrompt, line) {
			t.Errorf("GraphJudge prompt lacks %q:\n%s", line, judgePrompt)
		}
	}

	if res := designResultOf(t, tr); !slices.Equal(res.Decisions, escalated) {
		t.Errorf("DesignResult.Decisions = %q, want the judge's escalated lines", res.Decisions)
	}

	if len(decisions) != 1 {
		t.Fatalf("%d graph-decisions effects, want 1; route %v", len(decisions), tr.Route())
	}
	records := t.TempDir()
	argv := argvStrings(decisions[0].Args["argv"])
	for i, s := range argv {
		if strings.HasPrefix(s, "/records/") {
			argv[i] = filepath.Join(records, strings.TrimPrefix(s, "/records/"))
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	stdin, _ := decisions[0].Args["stdin"].(string)
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
	status := filepath.Join(records, DesignStatusPath)
	if out, err := exec.Command("bash", "-c", designStatusScript, "design-status", status, "e1", "ready",
		filepath.Join(records, PromoStopPath), filepath.Join(records, GraphDecisionsPath)).CombinedOutput(); err != nil {
		t.Fatalf("status script: %v\n%s", err, out)
	}
	b, err := os.ReadFile(status)
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Epic, Outcome string
		Decisions     []string
	}
	if err := json.Unmarshal(b, &st); err != nil || st.Outcome != "ready" || !slices.Equal(st.Decisions, escalated) {
		t.Errorf("%s = %s (%v), want ready with the escalated decisions", DesignStatusPath, b, err)
	}
}

// No escalation leaves no "decisions" key: the record is an empty array.
func TestDesignStatusOmitsEmptyDecisions(t *testing.T) {
	needBash(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	records := t.TempDir()
	dec := filepath.Join(records, GraphDecisionsPath)
	if err := os.WriteFile(dec, []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status := filepath.Join(records, DesignStatusPath)
	if out, err := exec.Command("bash", "-c", designStatusScript, "design-status", status, "e1", "ready",
		filepath.Join(records, PromoStopPath), dec).CombinedOutput(); err != nil {
		t.Fatalf("status script: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(status)
	if strings.Contains(string(b), "decisions") {
		t.Errorf("%s = %s, want no decisions key", DesignStatusPath, b)
	}
}

// A skipped graph pass still records its (empty) decisions, so an earlier
// pass's record never survives into design-status.json.
func TestDesignSkippedGraphPassClearsDecisions(t *testing.T) {
	steps := append(designThroughCoverage(), roastRound(Converged, 0, "/records/demo-roast-design-1.md"))
	w := designWorld()
	root := skillsRootFor(t)
	wftest.Exit(w, int(DesignJQBadInput), "bash", root+"/super-design/scripts/graph-shape")
	var decisions []wf.ExternalEffect
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "graph-decisions/") {
			decisions = append(decisions, e)
		}
	})
	params := map[string]string{"slug": "demo", "records": "/records", "skillsRoot": root, "workdir": "/wt"}
	tr := wftest.New(designHarness(""), wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(params),
		wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if got := tr.Terminal(); got != "DesignReady" || visitsOf(tr, "GraphJudge") != 0 {
		t.Fatalf("terminal %q, want DesignReady with no judge; route %v", got, tr.Route())
	}
	if len(decisions) != 1 {
		t.Fatalf("%d graph-decisions effects on the skip path, want 1", len(decisions))
	}
	stdin, _ := decisions[0].Args["stdin"].(string)
	if raw, err := base64.StdEncoding.DecodeString(stdin); err != nil || strings.TrimSpace(string(raw)) != "[]" {
		t.Errorf("skip-path decisions payload %q (%v), want []", raw, err)
	}
}
