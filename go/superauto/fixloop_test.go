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
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestFixTitleTemplate(t *testing.T) {
	t.Parallel()
	got := fixTitleTemplate("fix-code-%d: %s")
	want := "fix-code-{round}: {finding.title}"
	if got != want {
		t.Fatalf("fixTitleTemplate = %q, want %q", got, want)
	}
}

type (
	FLStart struct{}
	FLDone  struct{}
	FLStop  struct{}
	FLCode  struct{}
)

// TestFixLoopLedgerHooks drives FixLoop beside a code-roast ledgerExit: an own
// round files a bead with the entry line and records its attempt (writer 6);
// the code "merges" every bead; with no judging round after it the entry stays
// open and routes back through LedgerItems, whose bead and re-entry carry the
// attempt Seq; at the budget the entry is kept and filed.
func TestFixLoopLedgerHooks(t *testing.T) {
	f := roastIn("a.go:1", "leaks the handle", "Should-fix")
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("records", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(codeEntryLedger(f).Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	beads := []bd.Issue{{ID: "spw-sw", Title: topSweepPrefix + " e1", Status: bd.Open}}
	var created []bd.Issue
	var deps [][2]string

	child := wf.New("fl-code")
	cs := wf.NewCompute[FLCode, bool](child, func(wf.Ctx) (bool, error) { return true, nil })
	drained := wf.NewTerminal[CodeDrained](child, wf.Success)
	wf.Yield(drained, func(wf.Ctx) CodeResult { return CodeResult{Outcome: CodeDrainedOutcome} })
	cs.RouteCases(topNext[FLCode, bool](cs.To(drained, "done")))
	code := wf.Typed[CodeInput, CodeResult](child)

	d := wf.New("fixloop-ledger")
	opts := wf.Options[exitTestOptions](d)
	auto := wf.Field(opts, func(o *exitTestOptions) *bool { return &o.Autonomous }).Is(true)
	start := wf.NewCompute[FLStart, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[FLDone](d, wf.Success)
	stop := wf.NewTerminal[FLStop](d, wf.Stopped)
	round := d.Counter("flRound")
	epicBeads := bd.ListByLabel("sp:e1")
	var exit LedgerExitStates
	fl := FixLoop(d, FixLoopInputs{
		Round: round, Epic: func(wf.Ctx) string { return "e1" }, EpicTemplate: "e1", Code: code,
		CodeInput: func(inv func(c wf.Ctx) string) func(c wf.Ctx) CodeInput {
			return func(c wf.Ctx) CodeInput { return CodeInput{EpicID: "e1", InvocationID: inv(c)} }
		},
		Restart: stop, NoWork: done,
		Items: func(wf.Ctx) ([]topPunchItem, []string, error) {
			return []topPunchItem{{Key: "[Should-fix] a.go:1", Title: "leaks", Description: "d", Location: "a.go:1", Entry: f.ID}}, nil, nil
		},
		Observes: []wf.Reader{epicBeads}, EpicBeads: epicBeads, TitleFormat: "fix-code-%d: %s",
		LedgerSite: "code-roast",
		RouteBack:  func(c wf.Ctx) []string { return wf.ComputedOf(c, exit.Check).RouteBack },
	})
	exit = ledgerExit(d, LedgerExitInputs{
		Owner: OwnerCode, Site: func(wf.Ctx) string { return "code-roast" }, Budget: func(wf.Ctx) int { return 2 },
		Fixer: fl.LedgerItems, Onward: done, Restart: stop,
		EpicBeads: epicBeads, Head: git.RevParse(".", "HEAD"), Epic: func(wf.Ctx) string { return "e1" },
		Autonomous: auto, Parked: func(c wf.Ctx) bool { return wf.OptionsOf(c, opts).Autonomous },
	})
	start.RouteCases(topNext[FLStart, bool](start.To(fl.PunchItems, "start")))
	fl.ReenterCode.Exits(wf.OnExit[CodeDrained](fl.ReenterCode.To(exit.Check, "drained: the exit")))
	d.SetPolicy(wf.Policy(exit.Policy))

	w := newGateWorld()
	gateOnRead(w, func(desc wf.ObservationDesc) (json.RawMessage, bool) {
		switch desc.Adapter + "." + desc.Op {
		case "shell.run":
			argv, _ := desc.Args["argv"].([]any)
			if len(argv) == 5 && argv[2] == receiptReadScript {
				b, _ := os.ReadFile(fmt.Sprint(argv[4]))
				out, _ := json.Marshal(wf.RunResult{Stdout: string(b)})
				return out, true
			}
		case "bd.list":
			out, _ := json.Marshal(beads)
			return out, true
		case "git.rev_parse": // each exit visit follows the code child: every fix bead merged
			for i := range beads {
				if beads[i].ID != "spw-sw" {
					beads[i].Status = bd.Closed
				}
			}
			return json.RawMessage(`"tip1"`), true
		}
		return nil, false
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		raw, _ := json.Marshal(e.Args)
		if is, ok := keptCreatedIssue(e); ok {
			is.ID = fmt.Sprintf("spw-%d", len(created)+1)
			is.Status = bd.Open
			created = append(created, is)
			beads = append(beads, is)
			return
		}
		switch e.Adapter + "." + e.Op {
		case "shell.run":
			var a struct {
				Argv  []string `json:"argv"`
				Stdin string   `json:"stdin"`
			}
			_ = json.Unmarshal(raw, &a)
			if len(a.Argv) > 3 && a.Argv[3] == "coverage-file" {
				cmd := exec.Command(a.Argv[0], a.Argv[1:]...)
				cmd.Stdin = strings.NewReader(a.Stdin)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("coverage-file: %v\n%s", err, out)
				}
			}
		case "bd.create":
			var a struct{ Issue bd.Issue }
			_ = json.Unmarshal(raw, &a)
			a.Issue.ID = fmt.Sprintf("spw-%d", len(created)+1)
			a.Issue.Status = bd.Open
			created = append(created, a.Issue)
			beads = append(beads, a.Issue)
		case "bd.dep_add":
			var a struct{ Dependent, Blocker string }
			_ = json.Unmarshal(raw, &a)
			deps = append(deps, [2]string{a.Dependent, a.Blocker})
		}
	})
	tr := wftest.New(d, wftest.WithOptions(exitTestOptions{Autonomous: true}),
		wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(map[string]string{"records": "records", "workdir": ".", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}), wftest.WithWorld(w), wftest.WithTB(t)).Run(wftest.Resume())
	if tr.Terminal() != "FLDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	b, _ := os.ReadFile(filepath.Join("records", FindingsPath))
	l, err := Parse(string(b))
	if err != nil {
		t.Fatal(err)
	}
	e := mustEntry(t, l, f.ID)
	var attempts []int
	for _, ev := range e.History {
		if ev.Event == EventAttempt {
			attempts = append(attempts, ev.Seq)
		}
	}
	if len(attempts) != 2 || e.Status != StatusEscalated || e.Reason != "cap reached" {
		t.Fatalf("entry %+v", e)
	}
	if len(created) != 3 {
		t.Fatalf("created %+v", created)
	}
	own, back, kept := created[0], created[1], created[2]
	if own.Title != "fix-code-0: leaks" || !strings.Contains(own.Description, entryLine(f.ID, attempts[0])) {
		t.Errorf("own-round bead %+v", own)
	}
	if !strings.HasPrefix(back.Title, fmt.Sprintf("fix-code-0: [a%d] %s", attempts[1], f.ID)) || !strings.Contains(back.Description, entryLine(f.ID, attempts[1])) {
		t.Errorf("route-back bead %+v", back)
	}
	if kept.Title != keptBeadTitle(e) {
		t.Errorf("kept bead %+v", kept)
	}
	if len(deps) != 2 || deps[0] != [2]string{"spw-sw", own.ID} || deps[1] != [2]string{"spw-sw", back.ID} {
		t.Errorf("sweep deps %v", deps)
	}
	var invocations []string
	for _, rec := range tr.Journal() {
		if s := string(rec.Data); strings.Contains(s, `"invocationId":"reenter-`) {
			i := strings.Index(s, `"invocationId":"`) + len(`"invocationId":"`)
			invocations = append(invocations, s[i:i+strings.Index(s[i:], `"`)])
		}
	}
	if !slices.Contains(invocations, "reenter-0") || !slices.Contains(invocations, fmt.Sprintf("reenter-0-a%d", attempts[1])) {
		t.Errorf("invocation ids %v", invocations)
	}
}
