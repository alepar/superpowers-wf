package evals

// The unwired sweep: walks wf.Inspect(superauto.Definition()) and greps the
// superauto sources for values that are declared but never reach an
// instruction (an option field, a param, a model hint, a prompt candidate, a
// run budget). The offline super-auto run supplies the journal that the
// placeholder and model-hint checks read.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/gh"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/internal/testroot"
	"github.com/alepar/superpowers-wf/go/superauto"
)

func TestMain(m *testing.M) {
	// A run names its harness explicitly; the session that launched the tests must not pick one.
	for _, k := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_THREAD_ID"} {
		os.Unsetenv(k)
	}
	code := m.Run()
	testroot.CleanupSuperBinary()
	os.Exit(code)
}

// superautoSources returns the non-test Go sources of the superauto package.
func superautoSources(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "superauto", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no superauto sources found: %v", err)
	}
	out := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(f)] = string(b)
	}
	return out
}

func allSource(src map[string]string) string {
	var sb strings.Builder
	for _, s := range src {
		sb.WriteString(s)
	}
	return sb.String()
}

// walk calls fn for every definition view of the tree, root first.
func walk(v wf.DefView, fn func(wf.DefView)) {
	fn(v)
	for _, c := range v.Children {
		walk(c, fn)
	}
}

func TestEveryOptionFieldIsReadByAFieldHandle(t *testing.T) {
	src := allSource(superautoSources(t))
	typ := reflect.TypeFor[superauto.Options]()
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		handle := regexp.MustCompile(`wf\.Field\([^)]*func\(o \*Options\) \*bool \{ return &o\.` + name + ` \}\)`)
		if !handle.MatchString(src) {
			t.Errorf("Options.%s has no wf.Field handle in superauto: it is declared but never read", name)
		}
	}
}

func TestEveryDeclaredParamReachesAnInstructionOrClosure(t *testing.T) {
	src := allSource(superautoSources(t))
	bound := regexp.MustCompile(`(\w+)\s*:?=\s*\w+\.Param\("([^"]+)"\)`)
	varOf := map[string]string{} // param name -> Go variable, when bound
	for _, m := range bound.FindAllStringSubmatch(src, -1) {
		varOf[m[2]] = m[1]
	}
	walk(wf.Inspect(superauto.Definition()), func(v wf.DefView) {
		for _, p := range v.Params {
			placeholder := regexp.MustCompile(`\{\{?` + regexp.QuoteMeta(p) + `\}\}?`)
			used := placeholder.MatchString(src)
			// Composed constants need not contain the literal placeholder in Go
			// source; inspected command/observation descriptors carry the actual use.
			for _, state := range v.States {
				texts := append(append(slices.Clone(state.Argv), state.Observes...), state.Inputs...)
				texts = append(texts, state.CommandKey...)
				texts = append(texts, state.Prompt)
				for _, edge := range state.Edges {
					texts = append(texts, edge.Effects...)
				}
				if placeholder.MatchString(strings.Join(texts, "\n")) {
					used = true
				}
			}
			if name, ok := varOf[p]; ok && regexp.MustCompile(`\.Param\(`+name+`\)`).MatchString(src) {
				used = true
			}
			if !used {
				t.Errorf("def %s declares param %q but no argv, key, prompt or closure reads it", v.Name, p)
			}
		}
	})
}

func TestEveryPromptLaneLensAndSeatIsAPromptForCandidate(t *testing.T) {
	var cands []string
	walk(wf.Inspect(superauto.Definition()), func(v wf.DefView) {
		for _, s := range v.States {
			cands = append(cands, s.PromptCandidates...)
		}
	})
	if len(cands) == 0 {
		t.Fatal("no PromptFor candidates found in the superauto tree")
	}
	has := func(ref string) bool {
		return slices.ContainsFunc(cands, func(c string) bool { return strings.Contains(c, ref) })
	}
	for _, l := range superauto.PRLanes {
		if !has(superauto.RoastArgsRef(superauto.ScoutPointer(l))) {
			t.Errorf("PR lane %q is not a candidate of any PromptFor", l)
		}
	}
	for _, l := range superauto.DesignLenses {
		if !has(superauto.RoastArgsRef(superauto.ScoutPointer(l))) {
			t.Errorf("design lens %q is not a candidate of any PromptFor", l)
		}
	}
	for _, s := range superauto.JudgeSeats {
		if !has(superauto.RoastArgsRef(superauto.SeatPointer(s))) {
			t.Errorf("judge seat %q is not a candidate of any PromptFor", s)
		}
	}
}

// TestRunBudgetHasACallerOrIsDocumentedEngineOnly: EngineOptions.RunBudget is
// set by no binary, so its field comment must say it is engine-only.
func TestRunBudgetHasACallerOrIsDocumentedEngineOnly(t *testing.T) {
	var callers []string
	err := filepath.Walk("..", func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		if filepath.Base(filepath.Dir(p)) == "wf" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err == nil && strings.Contains(string(b), "RunBudget:") {
			callers = append(callers, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(callers) > 0 {
		return
	}
	// The engine source the build resolves: the pinned module, or a go.work checkout.
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/alepar/super-workflow/docs/proposals/go-api").Output()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "wf", "engine.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`RunBudget\s+RunBudget\s+//[^\n]*engine-only`).Match(b) {
		t.Error("EngineOptions.RunBudget has no caller outside wf and its field comment does not say engine-only")
	}
}

// ---------------------------------------------------------------- offline run

func requireTools(t *testing.T) {
	t.Helper()
	testroot.RequireTools(t, "the offline-journal sweep", "git", "bd", "go")
}

func sh(t *testing.T, dir string, argv ...string) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
}

// offlineJournal runs the full offline super-auto eval (the tinycalc oracle
// answering every instruction, real git and bd under a temp HOME) and returns
// its journal.
func offlineJournal(t *testing.T) []wf.JournalRecord {
	t.Helper()
	requireTools(t)
	dir := t.TempDir()
	envRoot := t.TempDir()
	evalenv.Apply(t, envRoot)
	if err := evalenv.Setup(envRoot); err != nil {
		t.Fatal(err)
	}
	if err := tinycalc.WriteFixture(dir); err != nil {
		t.Fatal(err)
	}
	sh(t, dir, "git", "init", "-q", "-b", "main")
	sh(t, dir, "bd", "init", "--quiet", "--prefix", "tc")
	sh(t, dir, "git", "add", "-A")
	sh(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "fixture")
	origin := filepath.Join(t.TempDir(), "origin.git")
	sh(t, dir, "git", "init", "-q", "--bare", "-b", "main", origin)
	sh(t, dir, "git", "remote", "add", "origin", origin)
	sh(t, dir, "git", "push", "-q", "origin", "main")
	sh(t, dir, "git", "remote", "set-head", "origin", "main")

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{
		fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{}),
		gh.Runtime(gh.Config{Bin: "gh-absent-offline-eval"}), bd.Runtime(bd.Config{}),
	} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(dir, ".workflow")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	n := 0
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{superauto.Definition()},
		Assets:    stubRoot,
		Harness:   "claude",
		Workspace: dir,
		// {records} binds under the run's directory, as the CLI sets it.
		RunDir: func(run wf.RunID) string { return filepath.Join(stateDir, "runs", string(run)) },
		Clock:  func() time.Time { now = now.Add(time.Second); return now },
		Nonce:  func() string { n++; return fmt.Sprintf("n%04d", n) },
	})
	params := map[string]string{
		"measurementExecutable": testroot.SuperBinary(t, ".."),
		"slug":                  "tinycalc", "goal": tinycalc.Idea(), "runTag": "t1", "tools": "subagents",
		"skillVersion": "6.8", "pluginRepo": "offline/none", "pluginRef": "main",
		"repo": ".", "base": "main",
		"sweepCommand": "go test ./...", "test-command": "go test ./...",
	}
	for f, v := range superauto.StatedEnvFacts() {
		params[f] = v
	}
	// The run records its supervisor as the coordinator (finish-menu plan).
	for f, v := range superauto.StatedCoordinator("eval-supervisor", "cat >/dev/null") {
		params[f] = v
	}
	run, err := x.Run(superauto.Definition(), params, superauto.Options{Autonomous: true})
	if err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	env := oracle.Env{
		Dir: dir,
		RunBd: func(args ...string) ([]byte, error) {
			cmd := exec.Command("bd", args...)
			cmd.Dir = dir
			return cmd.Output()
		},
		Advance: func() { now = now.Add(time.Hour) },
	}
	st, err := oracle.TinyCalc(tinycalc.Expectation).Drive(x, run, env)
	if err != nil {
		t.Fatalf("driving the offline run: %v", err)
	}
	if st.Terminal != "Done" {
		t.Fatalf("offline run ended at %q, want Done", st.Terminal)
	}
	recs, err := verify.ReadJournal(stateDir, run)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func TestOfflineJournalHasNoUnresolvedPlaceholderAndCarriesEveryModelHint(t *testing.T) {
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	recs := offlineJournal(t)

	// Every placeholder has a binding: no record, of any kind, reports one unresolved.
	for _, r := range recs {
		if strings.Contains(string(r.Data), wf.ErrUnresolved.Error()) {
			t.Errorf("journal seq %d (%v, state %q) reports an unresolved placeholder: %.300s", r.Seq, r.Kind, r.State, r.Data)
		}
	}

	// Every model hint reaches an instruction: an issued instruction carries
	// the dispatch hints its state declares (the offline run's harness is claude).
	declared := map[string][]string{} // state name -> distinct declared dispatch hint strings
	var hinted []string
	walk(wf.Inspect(superauto.Definition()), func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" {
				continue
			}
			if s.Dispatch == "" {
				continue
			}
			hinted = append(hinted, s.Name)
			if !slices.Contains(declared[s.Name], s.Dispatch) {
				declared[s.Name] = append(declared[s.Name], s.Dispatch)
			}
		}
	})
	// The tier -> effort map the run resolved at creation: a tiered state that
	// declares no wf.Effort of its own is issued at its tier's effort.
	var efforts map[string]string
	harness := ""
	for _, r := range recs {
		if r.Kind == wf.JournalRunStarted {
			var d wf.RunStartedData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			efforts, harness = d.Efforts, d.Harness
			break
		}
	}
	// The agent type a state that declares none is issued with: the harness's
	// own (the Agent tool's subagent_type on Claude Code; none on Codex).
	defaultAgentType := map[string]string{"claude": "general-purpose"}[harness]
	if len(efforts) == 0 {
		t.Fatal("run_started journals no tier efforts")
	}
	issued := map[string]bool{}
	for _, r := range recs {
		if r.Kind != wf.JournalInstructionIssued {
			continue
		}
		var d wf.InstructionIssuedData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		issued[r.State] = true
		want, ok := declared[r.State]
		if !ok {
			continue // an agent state with no declared hints
		}
		// A tiered state is issued with the tier it declares and the concrete
		// model the run's harness maps that tier to.
		hints := d.Dispatch
		if hints.Tier != "" && hints.Model == "" {
			t.Errorf("seq %d: state %q issued tier %q with no concrete model", r.Seq, r.State, hints.Tier)
		}
		hints.Model = ""
		// A state's own wf.Effort wins and is part of its declared hints;
		// without one, the effort is the tier's as the run resolved it.
		ownEffort := slices.ContainsFunc(want, func(h string) bool { return strings.Contains(h, "effort=") })
		if hints.Tier != "" && !ownEffort {
			tierEffort := efforts[string(hints.Tier)]
			if tierEffort == wf.EffortHarnessDefault {
				tierEffort = ""
			}
			if hints.Effort != tierEffort {
				t.Errorf("seq %d: state %q issued effort %q, want tier %q's effort %q", r.Seq, r.State, hints.Effort, hints.Tier, tierEffort)
			}
			hints.Effort = ""
		}
		ownType := slices.ContainsFunc(want, func(h string) bool { return strings.Contains(h, "agent-type=") })
		if !ownType {
			if hints.AgentType != defaultAgentType {
				t.Errorf("seq %d: state %q issued agent type %q, want the %s default %q", r.Seq, r.State, hints.AgentType, harness, defaultAgentType)
			}
			hints.AgentType = ""
		}
		if !slices.Contains(want, hints.String()) {
			t.Errorf("seq %d: state %q issued with hints %q, declared %q", r.Seq, r.State, hints.String(), want)
		}
	}
	if len(issued) == 0 || len(hinted) == 0 {
		t.Fatalf("no instructions (%d states) or no hinted agent states (%d) found", len(issued), len(hinted))
	}
	var visited int
	for _, name := range hinted {
		if issued[name] {
			visited++
		}
	}
	if visited == 0 {
		t.Error("no agent state with dispatch hints was visited by the offline run")
	}
}
