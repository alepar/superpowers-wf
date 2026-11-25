package verify_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/internal/testroot"
	"github.com/alepar/superpowers-wf/go/superauto"
)

var surface = superauto.RunSurface{
	Terminals:    []string{"Done", "Stopped"},
	Success:      "Done",
	EpicState:    "Design",
	EpicField:    "epicId",
	BranchParam:  "slug",
	BranchPrefix: "run/",
}

var expect = verify.Expectation{
	Terminal:     "Done",
	Leaves:       []string{"Add with tests", "Sub with tests", "Mul with tests"},
	SweepPrefix:  "Integration sweep:",
	CoversPrefix: "Covers:",
	Edges:        []verify.Edge{{Dependent: "Mul with tests", Blocker: "Add with tests"}},
	Funcs: map[string]string{
		"Add": "func Add(a, b int) int",
		"Sub": "func Sub(a, b int) int",
		"Mul": "func Mul(a, b int) int",
	},
}

const goodCalc = `package calc

func Add(a, b int) int { return a + b }
func Sub(a, b int) int { return a - b }
func Mul(a, b int) int {
	r := 0
	for i := 0; i < b; i++ {
		r = Add(r, a)
	}
	return r
}
`

const goodTest = `package calc

import "testing"

func TestAdd(t *testing.T) { if Add(1, 2) != 3 { t.Fatal("add") } }
func TestSub(t *testing.T) { if Sub(3, 2) != 1 { t.Fatal("sub") } }
func TestMul(t *testing.T) { if Mul(3, 2) != 6 { t.Fatal("mul") } }
`

// spec describes one synthetic finished run; the zero value is a passing one
// once fill has run.
type spec struct {
	calc, calcTest   string
	terminal         string
	noEpicInJournal  bool
	noEpicBead       bool
	open             []string // leaf titles left open
	noSweep          bool
	extra            []leaf // other leaves
	noEdge           bool
	noReason         bool
	mulBeforeAdd     bool
	noBranch         bool
	danglingIntent   bool
	unsettledAttempt bool
}

type leaf struct {
	title, desc string
	open        bool
}

func (s *spec) fill() {
	if s.calc == "" {
		s.calc = goodCalc
	}
	if s.calcTest == "" {
		s.calcTest = goodTest
	}
	if s.terminal == "" {
		s.terminal = "Done"
	}
}

type world struct {
	repo, state string
	run         wf.RunID
}

func needTools(t *testing.T) {
	t.Helper()
	testroot.RequireTools(t, "the verify test", "bd", "git", "go")
}

func sh(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed (%v): %s", name, args, err, out)
	}
	return string(out)
}

func raw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

var (
	templateOnce sync.Once
	templateDir  string
)

// templateRepo is a git repo with an initialised bd tracker, made once per
// package run (bd init costs seconds of CPU) and copied by every build.
// TestMain removes it.
func templateRepo(t *testing.T) string {
	t.Helper()
	templateOnce.Do(func() {
		dir, err := os.MkdirTemp("", "verify-template-")
		if err != nil {
			t.Fatal(err)
		}
		templateDir = dir
		home := t.TempDir()
		for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "tc"}} {
			cmd := exec.Command(c[0], c[1:]...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "HOME="+home)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v failed (%v): %s", c, err, out)
			}
		}
	})
	if templateDir == "" {
		t.Fatal("template repo was not built")
	}
	return templateDir
}

func TestMain(m *testing.M) {
	// git, bd and gh run under one isolated root for the whole binary, so the
	// tests need no per-test t.Setenv and run in parallel.
	root, err := evalenv.IsolateProcess()
	if err != nil {
		fmt.Fprintln(os.Stderr, "verify tests: isolating the process environment:", err)
		os.Exit(1)
	}
	code := m.Run()
	if templateDir != "" {
		os.RemoveAll(templateDir)
	}
	evalenv.RemoveRoot(root)
	os.Exit(code)
}

// build makes the repo, the tracker and the journal for s.
func build(t *testing.T, s spec) world {
	t.Helper()
	needTools(t)
	s.fill()
	repo := t.TempDir()
	sh(t, ".", "cp", "-a", "--reflink=auto", templateRepo(t)+"/.", repo)
	sh(t, repo, "git", "checkout", "-q", "-b", "run/demo")
	files := map[string]string{"go.mod": "module calc\n\ngo 1.26\n", "calc.go": s.calc, "calc_test.go": s.calcTest}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sh(t, repo, "git", "add", "go.mod", "calc.go", "calc_test.go")
	sh(t, repo, "git", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "work")
	if s.noBranch {
		sh(t, repo, "git", "branch", "-m", "run/other")
	}

	rt := bd.Runtime(bd.Config{})
	apply := func(e wf.ExternalEffect) bd.Issue {
		out, err := rt.Apply(repo, e)
		if err != nil {
			t.Fatalf("bd %s: %v", e.Op, err)
		}
		var is bd.Issue
		if err := json.Unmarshal(out, &is); err != nil {
			t.Fatal(err)
		}
		return is
	}
	epic := apply(bd.Create(wf.KeyOf("epic"), bd.Issue{Title: "tinycalc epic", Type: "epic"}))
	create := func(title, desc string) bd.Issue {
		return apply(bd.Create(wf.KeyOf(title), bd.Issue{Title: title, Description: desc, Parent: epic.ID}))
	}
	closeBead := func(id string) { apply(bd.Close(wf.KeyOf("close", id), id, "done")) }
	isOpen := func(title string) bool { return slices.Contains(s.open, title) }

	add := create("Add with tests", "add")
	sub := create("Sub with tests", "sub")
	mul := create("Mul with tests", "mul")
	var sweep bd.Issue
	if !s.noSweep {
		sweep = create("Integration sweep: tinycalc", "sweep")
	}
	var extras []bd.Issue
	for _, l := range s.extra {
		x := create(l.title, l.desc)
		if !l.open {
			extras = append(extras, x)
		}
	}
	if !s.noEdge {
		reason := "blocked-by " + add.ID + ": consumes Add"
		if s.noReason {
			reason = "consumes Add"
		}
		apply(bd.DepAdd(wf.KeyOf("dep"), mul.ID, add.ID, reason))
	}
	if s.mulBeforeAdd {
		sh(t, repo, "bd", "close", mul.ID, "--force", "--reason", "early") // bd refuses a plain close of a blocked bead
		// bd stamps closed_at to the second: close Add once the clock is a whole
		// second past Mul's stamp, so Add's stamp is later however bd rounds.
		var shown []struct {
			ClosedAt time.Time `json:"closed_at"`
		}
		if err := json.Unmarshal([]byte(sh(t, repo, "bd", "show", mul.ID, "--json")), &shown); err != nil || len(shown) != 1 || shown[0].ClosedAt.IsZero() {
			t.Fatalf("bd show %s --json: no closed_at (%v)", mul.ID, err)
		}
		for later := shown[0].ClosedAt.Truncate(time.Second).Add(time.Second); time.Now().Before(later); {
			time.Sleep(10 * time.Millisecond)
		}
		closeBead(add.ID)
	} else {
		if !isOpen(add.Title) {
			closeBead(add.ID)
		}
		if !isOpen(mul.Title) {
			closeBead(mul.ID)
		}
	}
	if !isOpen(sub.Title) {
		closeBead(sub.ID)
	}
	if !s.noSweep {
		closeBead(sweep.ID)
	}
	for _, x := range extras {
		closeBead(x.ID)
	}

	// The journal, written through the FileJournal directly.
	state := t.TempDir()
	run := wf.RunID("run-1")
	j := wf.FileJournal(state)
	unlock, err := j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	app := func(kind wf.JournalKind, instance, st string, data any) {
		t.Helper()
		if err := j.Append(wf.JournalRecord{Run: run, Kind: kind, Instance: instance, State: st, Data: raw(data)}); err != nil {
			t.Fatal(err)
		}
	}
	app(wf.JournalRunStarted, "", "", wf.RunStartedData{Def: "top", Params: map[string]string{"slug": "demo"}})
	app(wf.JournalInstructionIssued, "", "Intake", wf.InstructionIssuedData{Token: "t1"})
	app(wf.JournalSubmitted, "", "Intake", wf.SubmittedData{Token: "t1"})
	app(wf.JournalInstructionIssued, "", "Intake", wf.InstructionIssuedData{Token: "t2"}) // supersedes nothing: t1 was submitted
	app(wf.JournalInstructionIssued, "", "Intake", wf.InstructionIssuedData{Token: "t3"}) // supersedes t2
	app(wf.JournalRejected, "", "Intake", wf.RejectedData{Token: "t3", Reason: "stale"})
	app(wf.JournalEffectIntent, "", "Intake", wf.EffectIntentData{Index: 0, Effect: wf.EffectData{Kind: "external", Adapter: "bd", Op: "create"}})
	app(wf.JournalEffectResult, "", "Intake", wf.EffectResultData{Intent: 7, OK: true})
	app(wf.JournalEffectIntent, "", "Intake", wf.EffectIntentData{Index: 1, Effect: wf.EffectData{Kind: "external", Adapter: "bd", Op: "close"}})
	app(wf.JournalEffectSettled, "", "Intake", wf.EffectSettledData{Intent: 9, Applied: true})
	if s.danglingIntent {
		app(wf.JournalEffectIntent, "", "Intake", wf.EffectIntentData{Index: 2, Effect: wf.EffectData{Kind: "external", Adapter: "bd", Op: "close"}})
	}
	if s.unsettledAttempt {
		app(wf.JournalInstructionIssued, "Map#2", "Build", wf.InstructionIssuedData{Token: "t9"})
	}
	if !s.noEpicInJournal {
		id := epic.ID
		if s.noEpicBead {
			id = "tc-nosuch"
		}
		app(wf.JournalChildSettled, "", "Design", wf.ChildSettledData{ID: "Design#1", State: "Design", Terminal: "Done", Outcome: wf.Success, Class: wf.Accepted, Result: raw(map[string]string{"epicId": id})})
	}
	app(wf.JournalRunEnded, "", "", wf.RunEndedData{Terminal: s.terminal, Outcome: wf.Success})
	return world{repo: repo, state: state, run: run}
}

func (w world) verify(t *testing.T) verify.Result {
	t.Helper()
	res, err := verify.Verify(w.state, w.run, w.repo, expect, surface)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func names(r verify.Result) []string {
	var out []string
	for _, f := range r.Failed {
		out = append(out, f.Check)
	}
	slices.Sort(out)
	return out
}

// failsOnly asserts that exactly the one check failed, with a non-empty detail.
func failsOnly(t *testing.T, r verify.Result, check string) {
	t.Helper()
	if got := names(r); !slices.Equal(got, []string{check}) {
		t.Fatalf("failed checks = %v (%+v), want only %s", got, r.Failed, check)
	}
	if r.Failed[0].Detail == "" {
		t.Errorf("failure %s has no detail", check)
	}
}

func TestPassingSyntheticResult(t *testing.T) {
	t.Parallel()
	r := build(t, spec{}).verify(t)
	if len(r.Failed) != 0 {
		t.Fatalf("failed = %+v", r.Failed)
	}
}

func TestFailsTerminal(t *testing.T) {
	t.Parallel()
	failsOnly(t, build(t, spec{terminal: "Stopped"}).verify(t), verify.CheckTerminal)
}

func TestFailsEpicExists(t *testing.T) {
	t.Parallel()
	failsOnly(t, build(t, spec{noEpicBead: true}).verify(t), verify.CheckEpicExists)
	// No epic id in the journal at all: the epic check fails and the bead
	// checks that need it are not run (and so not reported twice).
	r := build(t, spec{noEpicInJournal: true}).verify(t)
	failsOnly(t, r, verify.CheckEpicExists)
}

func TestFailsLeavesClosed(t *testing.T) {
	t.Parallel()
	r := build(t, spec{open: []string{"Sub with tests"}}).verify(t)
	failsOnly(t, r, verify.CheckLeavesClosed)
	if !strings.Contains(r.Failed[0].Detail, "Sub with tests") {
		t.Errorf("detail = %q, want it to name the open leaf", r.Failed[0].Detail)
	}
}

func TestFailsSweepLeaf(t *testing.T) {
	t.Parallel()
	failsOnly(t, build(t, spec{noSweep: true}).verify(t), verify.CheckSweepLeaf)
}

func TestOtherLeafNeedsCovers(t *testing.T) {
	t.Parallel()
	fix := leaf{title: "Fix nil crash", desc: "Covers: Add handles overflow"}
	if r := build(t, spec{extra: []leaf{fix}}).verify(t); len(r.Failed) != 0 {
		t.Fatalf("fix bead with Covers: failed = %+v", r.Failed)
	}
	failsOnly(t, build(t, spec{extra: []leaf{{title: "Fix nil crash", desc: "no coverage line"}}}).verify(t), verify.CheckOtherLeavesCovered)
	failsOnly(t, build(t, spec{extra: []leaf{{title: "Fix nil crash", desc: "Covers: x", open: true}}}).verify(t), verify.CheckOtherLeavesCovered)
}

func TestFailsEdgeExists(t *testing.T) {
	t.Parallel()
	failsOnly(t, build(t, spec{noEdge: true}).verify(t), verify.CheckEdgeExists)
	failsOnly(t, build(t, spec{noReason: true}).verify(t), verify.CheckEdgeExists)
}

func TestFailsEdgeOrder(t *testing.T) {
	t.Parallel()
	failsOnly(t, build(t, spec{mulBeforeAdd: true}).verify(t), verify.CheckEdgeOrder)
}

func TestFailsSignatures(t *testing.T) {
	t.Parallel()
	bad := strings.Replace(goodCalc, "func Sub(a, b int) int", "func Sub(a, b int64) int64", 1)
	bad = strings.Replace(bad, "a - b", "int64(0)", 1)
	failsOnly(t, build(t, spec{calc: bad, calcTest: "package calc\n"}).verify(t), verify.CheckSignatures)
}

func TestFailsGoTest(t *testing.T) {
	t.Parallel()
	bad := strings.Replace(goodTest, "Add(1, 2) != 3", "Add(1, 2) != 4", 1)
	failsOnly(t, build(t, spec{calcTest: bad}).verify(t), verify.CheckGoTest)
}

func TestFailsWhenBranchMissing(t *testing.T) {
	t.Parallel()
	r := build(t, spec{noBranch: true}).verify(t)
	if got := names(r); !slices.Equal(got, []string{verify.CheckGoTest, verify.CheckSignatures}) {
		t.Fatalf("failed = %v, want signatures and go-test", got)
	}
}

func TestFailsJournalEffectsSettled(t *testing.T) {
	t.Parallel()
	failsOnly(t, build(t, spec{danglingIntent: true}).verify(t), verify.CheckJournalEffects)
}

func TestFailsJournalAttemptsSettled(t *testing.T) {
	t.Parallel()
	failsOnly(t, build(t, spec{unsettledAttempt: true}).verify(t), verify.CheckJournalAttempts)
}

func TestReportsEveryFailureByName(t *testing.T) {
	t.Parallel()
	r := build(t, spec{terminal: "Stopped", open: []string{"Add with tests"}, danglingIntent: true, noEdge: true}).verify(t)
	want := []string{verify.CheckEdgeExists, verify.CheckEdgeOrder, verify.CheckJournalEffects, verify.CheckLeavesClosed, verify.CheckTerminal}
	if got := names(r); !slices.Equal(got, want) {
		t.Fatalf("failed = %v, want %v", got, want)
	}
}

// Types of a small typed definition, run through NewEngine over a FileJournal.
type (
	Design  struct{}
	Done    struct{}
	Stopped struct{}
)

type designOut struct {
	EpicID string `json:"epicId"`
}

func TestReadsEngineWrittenJournal(t *testing.T) {
	d := wf.New("mini")
	d.Param("slug")
	design := wf.NewAgent[Design, designOut](d)
	done := wf.NewTerminal[Done](d, wf.Success)
	stop := wf.NewTerminal[Stopped](d, wf.Stopped)
	design.Spec(wf.PromptText("Design it."), wf.Retry[Design](wf.Const(1), design.To(stop, "gave up")))
	next := design.To(done, "designed")
	design.Route(func(designOut, wf.Ctx) wf.Edge[Design] { return next }, next)

	state := t.TempDir()
	j := wf.FileJournal(state)
	workspace := t.TempDir()
	e := wf.NewEngine(j, nil, wf.EngineOptions{Defs: []*wf.Def{d}, Workspace: workspace, StateRoot: state})
	run, err := e.Run(d, map[string]string{"slug": "demo"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ins, err := e.Next(run, "")
	if err != nil || len(ins) != 1 {
		t.Fatalf("next = %v, %v", ins, err)
	}
	if _, err := e.Submit(run, wf.Submission{Token: ins[0].Token, Output: json.RawMessage(`{"epicId":"tc-42"}`)}); err != nil {
		t.Fatal(err)
	}

	recs, err := verify.ReadJournal(state, run)
	if err != nil {
		t.Fatal(err)
	}
	var start wf.RunStartedData
	if err := json.Unmarshal(recs[0].Data, &start); err != nil || start.Workspace != workspace {
		t.Fatalf("decoded workspace = %q, want %q (%v)", start.Workspace, workspace, err)
	}
	// The mini definition's agent state stands in for the Design Sub: the
	// accepted output of the surface's EpicState carries the epic id.
	facts, err := verify.ReadFacts(recs, surface)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Terminal != "Done" || facts.EpicID != "tc-42" || facts.Branch != "run/demo" {
		t.Fatalf("facts = %+v, want Done / tc-42 / run/demo", facts)
	}
	if fails := verify.CheckJournal(recs); len(fails) != 0 {
		t.Fatalf("journal checks on an engine-written journal failed: %+v", fails)
	}
}

func TestJournalChecksSeeBrokenEngineJournal(t *testing.T) {
	d := wf.New("mini2")
	design := wf.NewAgent[Design, designOut](d)
	done := wf.NewTerminal[Done](d, wf.Success)
	stop := wf.NewTerminal[Stopped](d, wf.Stopped)
	design.Spec(wf.PromptText("Design it."), wf.Retry[Design](wf.Const(1), design.To(stop, "gave up")))
	next := design.To(done, "designed")
	design.Route(func(designOut, wf.Ctx) wf.Edge[Design] { return next }, next)
	j := wf.FileJournal(t.TempDir())
	e := wf.NewEngine(j, nil, wf.EngineOptions{Defs: []*wf.Def{d}})
	run, err := e.Run(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Next(run, ""); err != nil { // issued, never answered, run not ended
		t.Fatal(err)
	}
	unlock, _ := j.Lock(run)
	recs, err := j.Records(run)
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	fails := verify.CheckJournal(recs)
	if len(fails) != 1 || fails[0].Check != verify.CheckJournalAttempts {
		t.Fatalf("fails = %+v, want one %s", fails, verify.CheckJournalAttempts)
	}
}

// A failing setup step must fail the test, never skip it: a bd that exits 1
// is a real failure, not a missing tool.
func TestSetupFailureFailsTheTest(t *testing.T) {
	needTools(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "verify.test")
	if out, err := exec.Command("go", "test", "-c", "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("go test -c: %v\n%s", err, out)
	}
	shim := filepath.Join(dir, "shim")
	if err := os.Mkdir(shim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shim, "bd"), []byte("#!/bin/sh\necho shim bd failing >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-test.v", "-test.run", "^TestPassingSyntheticResult$")
	cmd.Env = append(os.Environ(), "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("test binary passed with a failing bd:\n%s", out)
	}
	if strings.Contains(string(out), "SKIP") {
		t.Fatalf("setup failure was skipped:\n%s", out)
	}
	if !strings.Contains(string(out), "shim bd failing") {
		t.Fatalf("failure does not carry the command's output:\n%s", out)
	}
}
