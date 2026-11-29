package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/live"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The configuration smoke of the root goal, on the production binary: a
// superauto-shaped run driven only through `./super` by a fake coordinator
// whose subagents are goroutines (wf prompt, the offline oracle's answer,
// wf done). The coordinator is killed mid-run with claimed units, and a fresh
// one that knows only the run id resumes it.

var (
	buildOnce sync.Once
	binPath   string
	buildErr  error
	scratch   string // holds the binary
)

func TestMain(m *testing.M) {
	// A run names its harness explicitly; the session that launched the tests must not pick one.
	for _, k := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_THREAD_ID"} {
		os.Unsetenv(k)
	}
	// The isolation keeps the real go build and module caches.
	root, err := evalenv.IsolateProcess()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmd/super tests: isolating the process environment:", err)
		os.Exit(1)
	}
	code := m.Run()
	for _, dir := range processCleanup {
		os.RemoveAll(dir)
	}
	if scratch != "" {
		os.RemoveAll(scratch)
	}
	evalenv.RemoveRoot(root)
	os.Exit(code)
}

func scratchDir() string {
	if scratch == "" {
		var err error
		if scratch, err = os.MkdirTemp("", "super-smoke-"); err != nil {
			panic(err)
		}
	}
	return scratch
}

// setup fails without git, bd or go (a runner missing them would otherwise
// report green with the whole file skipped) unless
// SUPER_SMOKE_ALLOW_MISSING_TOOLS=1 opts out, and builds ./super once. The
// process environment is already isolated (TestMain: temp HOME, pinned git
// identity, a gh that always fails so nothing reaches the network) with the
// real go build cache.
func setup(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("the configuration smoke drives whole runs through the binary; skipped in short mode")
	}
	for _, tool := range []string{"git", "bd", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("SUPER_SMOKE_ALLOW_MISSING_TOOLS") == "1" {
				t.Skipf("%s is not on PATH; skipping the configuration smoke (SUPER_SMOKE_ALLOW_MISSING_TOOLS=1)", tool)
			}
			t.Fatalf("%s is not on PATH: the configuration smoke needs git, bd and go (set SUPER_SMOKE_ALLOW_MISSING_TOOLS=1 to skip it)", tool)
		}
	}
	buildOnce.Do(func() {
		binPath = filepath.Join(scratchDir(), "super")
		if out, err := exec.Command("go", "build", "-o", binPath, ".").CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build ./cmd/super: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return binPath
}

// smoke is one prepared run: the throwaway tinycalc repo, its state dir and
// the marks dir the suite command writes to.
type smoke struct {
	t                                 *testing.T
	bin, dir, stateDir, marks, assets string
	run                               wf.RunID
	runArgs                           []string   // the ./super run line that started the run
	mu                                sync.Mutex // the oracle's answers do real git and bd work: one at a time
	errs                              []string   // problems the subagent goroutines hit
}

func (s *smoke) fail(format string, a ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = append(s.errs, fmt.Sprintf(format, a...))
	s.t.Logf("subagent problem: "+format, a...)
}

func (s *smoke) sh(dir string, argv ...string) {
	s.t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		s.t.Fatalf("%v: %v\n%s", argv, err, out)
	}
}

// suiteScript is the run's test-suite command: it records the process group it
// runs in and every proc record under the state directory (proc-at-start, one
// block per start), counts its starts, announces itself, waits while the hold
// file exists, then runs the real suite.
func suiteScript(marks, stateDir string) string {
	seen := filepath.Join(marks, "proc-at-start")
	return "#!/bin/sh\n" +
		"{ echo \"pgrp $(cut -d' ' -f5 /proc/$$/stat)\"\n" +
		"for f in " + filepath.Join(stateDir, "runs") + "/*/effects/*.proc; do\n" +
		"[ -e \"$f\" ] && echo \"proc $f $(tr -d '\\n' < \"$f\")\"\n" +
		"done\n" +
		"echo end; } >> " + seen + "\n" +
		"echo start >> " + filepath.Join(marks, "suite-runs") + "\n" +
		"touch " + filepath.Join(marks, "suite-running") + "\n" +
		"while [ -e " + filepath.Join(marks, "hold") + " ]; do sleep 0.02; done\n" +
		"exec go test ./...\n"
}

// attendedOverride, as a key of prepare's overrides, starts the run attended.
const attendedOverride = "option:attended"

// prepare builds the tinycalc repo and starts the run through ./super run. It
// is live.Prepare with the one difference that matters here: the suite step's
// suite-command param is a script the test can hold.
func prepare(t *testing.T, bin string, overrides ...map[string]string) *smoke {
	t.Helper()
	return prepareIn(t, t.TempDir(), bin, overrides...)
}

// prepareIn is prepare under root.
func prepareIn(t *testing.T, root, bin string, overrides ...map[string]string) *smoke {
	t.Helper()
	s := &smoke{t: t, bin: bin, dir: filepath.Join(root, "repo"), stateDir: filepath.Join(root, "state"), marks: filepath.Join(root, "marks")}
	for _, d := range []string{s.dir, s.stateDir, s.marks} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envRoot := os.Getenv("HOME")[:len(os.Getenv("HOME"))-len("/home")]
	if err := os.WriteFile(filepath.Join(s.stateDir, "env"), []byte(evalenv.StateFile(envRoot, s.dir)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tinycalc.WriteFixture(s.dir); err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(root, "origin.git")
	for _, argv := range [][]string{
		{"git", "init", "-q", "-b", "main"},
		{"git", "config", "commit.gpgsign", "false"},
		{"bd", "init", "--quiet", "--prefix", "tc"},
		{"git", "add", "-A"},
		{"git", "commit", "-q", "-m", "fixture"},
		{"git", "init", "-q", "--bare", "-b", "main", origin},
		{"git", "remote", "add", "origin", origin},
		{"git", "push", "-q", "origin", "main"},
		{"git", "remote", "set-head", "origin", "main"},
	} {
		s.sh(s.dir, argv...)
	}
	script := filepath.Join(s.marks, "suite.sh")
	if err := os.WriteFile(script, []byte(suiteScript(s.marks, s.stateDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	skills, err := filepath.Abs(filepath.Join("..", "..", "evals", "testdata", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	// The attended override is a run option, not a param: an attended run asks
	// the person where an autonomous one answers by policy.
	runOptions := live.Options()
	params := live.Params()
	for _, values := range overrides {
		for key, value := range values {
			if key == attendedOverride {
				runOptions.Autonomous = false
				continue
			}
			params[key] = value
		}
	}
	opts, err := json.Marshal(runOptions)
	if err != nil {
		t.Fatal(err)
	}
	optsFile := filepath.Join(s.stateDir, "options.json")
	if err := os.WriteFile(optsFile, opts, 0o644); err != nil {
		t.Fatal(err)
	}
	s.assets = skills
	params["suite-command"] = "sh " + script
	params["skillVersion"] = "6.8" // the stub skills root has no plugin.json to derive it from
	args := []string{"run", "--state-dir", s.stateDir, "--workspace", s.dir, "--options", optsFile, "--harness", "claude", "--model-map", live.ModelMap, "--assets", skills}
	for k, v := range params {
		args = append(args, "--param", k+"="+v)
	}
	out, code := s.cli(args...)
	if code != 0 {
		t.Fatalf("super run: exit %d: %s", code, out)
	}
	s.run, s.runArgs = wf.RunID(strings.TrimSpace(out)), args
	return s
}

// cli runs ./super with args in the repo and returns stdout and the exit code.
// It adds stderr on failure, but wf next --json uses exit 7 for a normal end.
func (s *smoke) cli(args ...string) (string, int) {
	if len(args) > 0 && (args[0] == "run" || args[0] == "next" || args[0] == "wf") && s.assets != "" && !slices.Contains(args, "--assets") {
		args = append(slices.Clone(args), "--assets", s.assets)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(s.bin, args...)
	cmd.Dir = s.dir
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		code := ee.ExitCode()
		if code == 7 && len(args) >= 2 && args[0] == "wf" && args[1] == "next" && slices.Contains(args, "--json") {
			return stdout.String(), code
		}
		return stdout.String() + stderr.String(), code
	} else if err != nil {
		s.t.Errorf("%s %v: %v", s.bin, args, err)
		return "", -1
	}
	return stdout.String(), 0
}

// wfCLI runs `./super wf <verb> ...` against the run's state dir.
func (s *smoke) wfCLI(verb string, args ...string) (string, int) {
	return s.cli(append(append([]string{"wf", verb}, args...), "--state-dir", s.stateDir, "--run-id", string(s.run))...)
}

func (s *smoke) status() wf.RunStatus {
	s.t.Helper()
	out, code := s.wfCLI("status", "--json")
	var st wf.RunStatus
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil {
		s.t.Fatalf("wf status --json: exit %d: %s", code, out)
	}
	return st
}

func (s *smoke) journal() []wf.JournalRecord {
	s.t.Helper()
	var recs []wf.JournalRecord
	var err error
	// A read can race a record being appended: retry until it parses.
	if !poll(time.Second, func() bool { recs, err = verify.ReadJournal(s.stateDir, s.run); return err == nil }) {
		s.t.Fatalf("reading the journal: still unreadable after 1s: %v", err)
	}
	return recs
}

// inputsOf are the Inputs of the instruction a unit was handed out for, read
// from the journal: the paged `wf prompt` prints them only inside the prompt.
func (s *smoke) inputsOf(name string) map[string]string {
	recs := s.journal()
	var token, inst string
	for _, r := range recs {
		var d wf.HandedOutData
		if r.Kind == wf.JournalHandedOut && json.Unmarshal(r.Data, &d) == nil && d.Name == name {
			token, inst = d.Token, r.Instance
		}
	}
	for _, r := range recs {
		var d wf.InstructionIssuedData
		if r.Kind == wf.JournalInstructionIssued && r.Instance == inst && json.Unmarshal(r.Data, &d) == nil && d.Token == token {
			return d.Inputs
		}
	}
	return nil
}

// role says what a fake subagent does with its unit.
type role struct {
	orphan  bool          // fetch the prompt, then hang: the coordinator is killed under it
	session string        // claim under this session instead of the coordinator's
	release chan struct{} // finish the unit only once this is closed
	blocked string        // fail the unit `--class blocked` with this cause instead of submitting
}

// coordinator is the fake coordinator: it hands out units, claims each with
// wf dev started and spawns a subagent goroutine for it, answers gates and sleeps
// through waits. Everything goes through ./super.
type coordinator struct {
	s         *smoke
	session   string
	harness   string
	cap       int
	plan      func(ins wf.Instruction) role // nil: every unit completes normally
	stop      func(c *coordinator) bool     // checked after each round: the kill point
	running   atomic.Int32                  // claimed units of this coordinator not yet done
	orphans   atomic.Int32
	waits     atomic.Int32 // wait instructions seen
	rounds    atomic.Int32
	agents    atomic.Int32
	table     oracle.Table
	kick      chan struct{} // a subagent finished: the loop has something to hand out
	wg        sync.WaitGroup
	live      sync.WaitGroup  // subagents claimed under another session
	results   chan doneResult // every done a subagent sent
	started   []string        // names this coordinator claimed
	orphaned  []string        // names whose subagent hung
	startedMu sync.Mutex
}

type doneResult struct {
	name string
	out  string
	code int
}

func newCoordinator(s *smoke, session, harness string) *coordinator {
	return &coordinator{s: s, session: session, harness: harness, cap: 6, table: oracle.TinyCalc(tinycalc.Expectation), results: make(chan doneResult, 256), kick: make(chan struct{}, 1)}
}

// pollEvery is the interval of every condition poll in these tests: often
// enough not to waste wall-clock time, sparse enough not to burn CPU.
const pollEvery = 20 * time.Millisecond

// poll checks cond every pollEvery until it holds (true) or timeout passes
// (false, after one last check).
func poll(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			return cond()
		}
		time.Sleep(pollEvery)
	}
	return true
}

// runActivity is a cheap fingerprint of the run's progress: the journal's
// size and the number of files under its effects directory, where a detached
// effect writes its result.
func (s *smoke) runActivity() string {
	dir := filepath.Join(s.stateDir, "runs", string(s.run))
	var b strings.Builder
	for _, name := range []string{"run.db", "run.db-wal", "journal.jsonl"} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil {
			fmt.Fprintf(&b, "%s:%d:%d;", name, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	effects, _ := os.ReadDir(filepath.Join(dir, "effects"))
	fmt.Fprintf(&b, "eff:%d", len(effects))
	return b.String()
}

// idle waits, at most max, for something the loop can act on: a subagent
// finished (kick), the journal grew or a detached effect wrote its result.
func (c *coordinator) idle(ctx context.Context, max time.Duration) {
	before := c.s.runActivity()
	deadline := time.Now().Add(max)
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-c.kick:
			return
		case <-tick.C:
			if c.s.runActivity() != before {
				return
			}
		}
	}
}

func (c *coordinator) claimed() []string {
	c.startedMu.Lock()
	defer c.startedMu.Unlock()
	return slices.Clone(c.started)
}

// loop drives the run until it ends (returns true) or until the stop point
// says the coordinator is gone or ctx ends (returns false).
func (c *coordinator) loop(ctx context.Context) bool {
	s := c.s
	deadline := time.Now().Add(10 * time.Minute)
	for ctx.Err() == nil {
		s.mu.Lock()
		bad := len(s.errs) > 0
		s.mu.Unlock()
		if bad {
			s.t.Errorf("coordinator %s: a subagent failed; giving up", c.session)
			return false
		}
		if time.Now().After(deadline) {
			s.t.Errorf("coordinator %s: the run did not end in 10 minutes", c.session)
			return false
		}
		c.rounds.Add(1)
		n := max(c.cap-int(c.running.Load()), 0)
		if c.codePhase() {
			// The oracle's code tasks all edit the same files and rebase onto the
			// tip once: two of them in flight make the second merge conflict. Real
			// coordinators get this from the tasks' own dependencies; here, one task
			// unit at a time.
			n = min(n, 1-int(c.running.Load()))
			n = max(n, 0)
		}
		out, code := s.wfCLI("next", strconv.Itoa(n), "--json")
		if code != 0 && code != 7 {
			s.t.Errorf("coordinator %s: wf next %d: exit %d: %s", c.session, n, code, out)
			return false
		}
		var ins []wf.Instruction
		if err := json.Unmarshal([]byte(out), &ins); err != nil {
			s.t.Errorf("coordinator %s: parsing wf next: %v\n%s", c.session, err, out)
			return false
		}
		did := false
		for _, in := range ins {
			switch in.Kind {
			case wf.InstructionAgent:
				c.spawn(ctx, in)
				did = true
			case wf.InstructionEnded:
				return s.status().Phase == wf.RunEnded
			case wf.InstructionHumanGate, wf.InstructionStopped:
				if in.Kind == wf.InstructionStopped && (in.Question == "" || !strings.HasPrefix(in.Prompt, "This run is waiting for a person at ")) {
					s.t.Errorf("coordinator %s: unexpected stop at %s: %s", c.session, in.State, in.Prompt)
					return false
				}
				// The oracle supplies the simulated person's explicit reply. The
				// coordinator relays it only after receiving this gate instruction.
				v, ok := c.table.Gates[in.State]
				if !ok {
					s.t.Errorf("coordinator %s: no person reply for gate %s", c.session, in.State)
					return false
				}
				if o, code := s.wfCLI("answer", "--gate", in.State, "--value", v, "--child", in.Child, "--visit", strconv.Itoa(in.Visit)); code != 0 {
					s.t.Errorf("coordinator %s: answer %s: exit %d: %s", c.session, in.State, code, o)
					return false
				}
				did = true
			case wf.InstructionWait:
				c.waits.Add(1)
				c.idle(ctx, min(time.Duration(in.RetryAfterSeconds)*time.Second, time.Second))
			default:
				s.t.Errorf("coordinator %s: unexpected %s instruction at %s", c.session, in.Kind, in.State)
				return false
			}
		}
		if c.stop != nil && c.stop(c) {
			return false
		}
		if s.status().Phase == wf.RunEnded {
			return true
		}
		if !did {
			c.idle(ctx, 150*time.Millisecond)
		}
	}
	return false
}

// codePhase reports whether a unit of the code round is still to run.
func (c *coordinator) codePhase() bool {
	for _, u := range c.s.status().Units {
		if strings.HasPrefix(u.Name, "Code/Round/") && slices.Contains([]string{wf.UnitPending.String(), wf.UnitHanded.String(), wf.UnitStarted.String(), wf.UnitRunning.String(), wf.UnitStalled.String()}, u.State) {
			return true
		}
	}
	return false
}

// spawn claims the handed-out unit and starts its subagent.
func (c *coordinator) spawn(ctx context.Context, in wf.Instruction) {
	s := c.s
	r := role{}
	if c.plan != nil {
		r = c.plan(in)
	}
	session := c.session
	if r.session != "" {
		session = r.session
	}
	agent := fmt.Sprintf("a%d", c.agents.Add(1))
	transcript := filepath.Join(s.marks, "transcript-"+c.session+"-"+agent)
	if err := os.WriteFile(transcript, nil, 0o644); err != nil {
		s.t.Fatal(err)
	}
	o, code := s.wfCLI("dev", "started", in.Name, "--harness", c.harness, "--session", session, "--agent", agent, "--transcript", transcript)
	if code == 4 && strings.Contains(o, "retired") {
		return // a panel settled on quorum between hand-out and claim: nothing to spawn
	}
	if code != 0 {
		s.t.Errorf("coordinator %s: wf dev started %s: exit %d: %s", c.session, in.Name, code, o)
		return
	}
	if r.session == "" {
		c.running.Add(1)
		c.startedMu.Lock()
		c.started = append(c.started, in.Name)
		c.startedMu.Unlock()
	}
	if r.orphan {
		if o, code := s.wfCLI("prompt", "--claim", handedClaim(s.t, in)); code != 0 {
			s.fail("wf prompt %s: exit %d: %s", in.Name, code, o)
		}
		c.orphans.Add(1)
		c.startedMu.Lock()
		c.orphaned = append(c.orphaned, in.Name)
		c.startedMu.Unlock()
	}
	if r.session != "" {
		ctx = context.Background() // a subagent of another, living session does not die with this coordinator
		c.live.Add(1)
		go func() { defer c.live.Done(); c.subagent(ctx, in, r, transcript) }()
		return
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.subagent(ctx, in, r, transcript)
	}()
}

// subagent is one fake subagent: fetch the prompt, answer it with the oracle,
// write the output file and run wf done.
func (c *coordinator) subagent(ctx context.Context, in wf.Instruction, r role, transcript string) {
	s := c.s
	prompt := ""
	if !r.orphan { // an orphan fetched its prompt before the coordinator died, in spawn
		var code int
		// --json: the whole prompt; a child is shown one page naming its body file.
		var raw string
		if raw, code = s.wfCLI("prompt", "--claim", handedClaim(s.t, in), "--json"); code != 0 {
			s.fail("wf prompt %s: exit %d: %s", in.Name, code, raw)
			return
		}
		var fetch wf.PromptFetch
		if err := json.Unmarshal([]byte(raw), &fetch); err != nil {
			s.fail("wf prompt %s --json: %v: %s", in.Name, err, raw)
			return
		}
		prompt = fetch.Prompt
	} else {
		<-ctx.Done()
		return
	}
	if r.blocked != "" {
		o, code := s.wfCLI("failed", "--claim", handedClaim(s.t, in), "--class", "blocked", "--reason", r.blocked)
		c.running.Add(-1)
		if code != 0 {
			s.fail("wf failed %s --class blocked: exit %d: %s", in.Name, code, o)
		}
		c.results <- doneResult{name: in.Name, out: o, code: code}
		return
	}
	if in.Output == "" {
		s.fail("wf next %s: missing allocated output", in.Name)
		return
	}
	if !strings.Contains(prompt, "Write your result as JSON to this allocated output file: "+in.Output+"\n") {
		s.fail("wf prompt %s: completion instructions do not name allocated output %q", in.Name, in.Output)
		return
	}
	answer, ok := c.table.Answers[in.State]
	if !ok {
		s.fail("the oracle has no answer for state %q", in.State)
		return
	}
	s.mu.Lock()
	out, err := answer(wf.Instruction{State: in.State, Attempt: in.Attempt, Child: in.Child, Prompt: prompt, Inputs: s.inputsOf(in.Name)},
		oracle.Env{Dir: s.dir, RunBd: func(args ...string) ([]byte, error) {
			cmd := exec.Command("bd", args...)
			cmd.Dir = s.dir
			return cmd.Output()
		}})
	s.mu.Unlock()
	if err != nil {
		s.fail("oracle answer for %q (%s): %v", in.State, in.Name, err)
		return
	}
	if err := os.WriteFile(in.Output, out, 0o644); err != nil {
		s.fail("%v", err)
		return
	}
	if r.release != nil {
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
	wait:
		for { // a live subagent keeps writing its transcript
			select {
			case <-r.release:
				break wait
			case <-ctx.Done():
				return
			case <-tick.C:
				os.Chtimes(transcript, time.Now(), time.Now())
			}
		}
	}
	if r.session == "" && ctx.Err() != nil {
		return // the coordinator was killed before the subagent finished
	}
	os.Chtimes(transcript, time.Now(), time.Now())
	o, code := s.wfCLI("done", "--claim", handedClaim(s.t, in))
	if r.session == "" {
		c.running.Add(-1)
	}
	select {
	case c.kick <- struct{}{}:
	default:
	}
	if code != 0 && r.release == nil {
		s.fail("wf done %s: exit %d: %s", in.Name, code, o)
	}
	c.results <- doneResult{name: in.Name, out: o, code: code}
}

// kill stops the coordinator: its subagents that have not run wf done are
// abandoned, as when the session behind them dies.
func (c *coordinator) kill(cancel context.CancelFunc) {
	cancel()
	c.wg.Wait()
}

// finish runs a coordinator to the end of the run and returns it.
func (s *smoke) finish(session, harness string) *coordinator {
	s.t.Helper()
	c := newCoordinator(s, session, harness)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !c.loop(ctx) {
		s.dumpTail()
		s.t.Fatalf("coordinator %s did not reach the end of the run", session)
	}
	c.wg.Wait()
	s.checkErrs()
	return c
}

func (s *smoke) checkErrs() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.errs {
		s.t.Errorf("subagent: %s", e)
	}
	s.errs = nil
}

// resume is what a fresh coordinator does first: print the bootstrap, which
// names the run and its one-call loop and nothing about earlier sessions. Each
// gone session's units are then cleared with the manual override, `wf
// heartbeat died --session`: a new session's own next clears them (B4) only
// when the engine can tell the sessions apart, and the eval state dir's env
// sidecar scrubs the session variables it reads them from. It returns the
// bootstrap.
func (s *smoke) resume(gone ...string) string {
	s.t.Helper()
	boot, code := s.cli("next", "--state-dir", s.stateDir, "--run-id", string(s.run))
	if code != 0 {
		s.t.Fatalf("./super next: exit %d: %s", code, boot)
	}
	if !strings.Contains(boot, "You are the coordinator of workflow run "+string(s.run)) || !strings.Contains(boot, " wf next --state-dir ") || !strings.Contains(boot, " --run-id "+string(s.run)) || strings.Contains(boot, "--wait") {
		s.t.Errorf("the bootstrap does not name the run and its next loop:\n%s", boot)
	}
	for _, sess := range gone {
		if strings.Contains(boot, "session "+sess) {
			s.t.Errorf("the bootstrap names the earlier session %s; a new coordinator's next clears it:\n%s", sess, boot)
		}
		if out, code := s.wfCLI("heartbeat", "died", "--session", sess); code != 0 {
			s.t.Fatalf("wf heartbeat died --session %s: exit %d: %s", sess, code, out)
		}
	}
	return boot
}

// facts are what two runs are compared on.
type facts struct {
	terminal  string
	suiteRuns int
	lost      []string // causes of every attempt_lost, in journal order
	refused   int
	// procAtStart is what each start of the suite command saw: its process
	// group and the proc records on disk at that moment.
	procAtStart []procSeen
	// writer is every RoastWriteFindings effect of the journal.
	writer []writerSeen
}

type procSeen struct {
	pgrp  int
	procs map[string]string // path -> record JSON
}

type writerSeen struct {
	seq   int64
	stdin string
	argv  []string
	exit0 bool // an effect_result with exit 0 follows for this intent
}

// parseProcAtStart reads the blocks suiteScript appends.
func parseProcAtStart(raw string) []procSeen {
	var out []procSeen
	var cur *procSeen
	for _, l := range strings.Split(raw, "\n") {
		kind, rest, _ := strings.Cut(l, " ")
		switch kind {
		case "pgrp":
			n, _ := strconv.Atoi(rest)
			cur = &procSeen{pgrp: n, procs: map[string]string{}}
		case "proc":
			if cur != nil {
				path, body, _ := strings.Cut(rest, " ")
				cur.procs[path] = body
			}
		case "end":
			if cur != nil {
				out = append(out, *cur)
				cur = nil
			}
		}
	}
	return out
}

func (s *smoke) facts() facts {
	s.t.Helper()
	st := s.status()
	f := facts{terminal: st.Terminal}
	raw, _ := os.ReadFile(filepath.Join(s.marks, "suite-runs"))
	f.suiteRuns = strings.Count(string(raw), "start")
	seen, _ := os.ReadFile(filepath.Join(s.marks, "proc-at-start"))
	f.procAtStart = parseProcAtStart(string(seen))
	writerAt := map[int64]int{} // intent seq -> index in f.writer
	for _, r := range s.journal() {
		switch r.Kind {
		case wf.JournalAttemptLost:
			var d wf.AttemptLostData
			if json.Unmarshal(r.Data, &d) == nil {
				f.lost = append(f.lost, d.Cause)
			}
		case wf.JournalRefused:
			f.refused++
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if !strings.HasSuffix(r.State, "RoastWriteFindings") || json.Unmarshal(r.Data, &d) != nil {
				continue
			}
			w := writerSeen{seq: r.Seq}
			w.stdin, _ = d.Effect.Args["stdin"].(string)
			if argv, ok := d.Effect.Args["argv"].([]any); ok {
				for _, a := range argv {
					w.argv = append(w.argv, fmt.Sprint(a))
				}
			}
			writerAt[r.Seq] = len(f.writer)
			f.writer = append(f.writer, w)
		case wf.JournalEffectResult:
			var d wf.EffectResultData
			if json.Unmarshal(r.Data, &d) != nil {
				continue
			}
			i, ok := writerAt[d.Intent]
			if !ok {
				continue
			}
			var res wf.RunResult
			f.writer[i].exit0 = d.OK && json.Unmarshal(d.Result, &res) == nil && res.Exit == 0
		}
	}
	return f
}

// checkRun verifies the finished run like the offline tiers do.
func (s *smoke) checkRun() {
	s.t.Helper()
	res, err := live.Verify(s.dir, s.stateDir, s.run)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, f := range res.Failed {
		s.t.Errorf("verify %s: %s", f.Check, f.Detail)
	}
}

// checkHandbackPointer: the ended run's text next names the handback the run
// delivered, by absolute path, and repeats that file's own records: and
// report: lines, which name this run's records directory and its report.md.
func (s *smoke) checkHandbackPointer() {
	s.t.Helper()
	out, code := s.wfCLI("next", "0")
	if code != 7 {
		s.t.Fatalf("wf next on the ended run: exit %d: %s", code, out)
	}
	var path, records, report string
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "handback: "); ok {
			path = v
		} else if v, ok := strings.CutPrefix(line, "records: "); ok {
			records = v
		} else if v, ok := strings.CutPrefix(line, "report: "); ok {
			report = v
		}
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != superauto.HandbackPath {
		s.t.Fatalf("the ended instruction does not point at the handback:\n%s", out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatalf("the pointed-at handback: %v", err)
	}
	delivered := string(raw)
	if strings.Contains(delivered, "\x1f") {
		s.t.Errorf("the delivered handback is not resolved:\n%q", delivered)
	}
	if !strings.Contains(delivered, "\nrecords: "+records+"\nreport: "+report+"\n") {
		s.t.Errorf("the printed records: %q and report: %q are not the delivered handback's own lines:\n%s", records, report, delivered)
	}
	want := filepath.Join(s.stateDir, "runs", string(s.run), "records")
	if records != filepath.Dir(path) || !sameDir(records, want) || report != records+"/"+superauto.ReportPath {
		s.t.Errorf("records: %q, report: %q for handback %q; want this run's records directory %s and its report.md", records, report, path, want)
	}
	if _, err := os.Stat(report); err != nil {
		s.t.Errorf("the report the handback names: %v", err)
	}
}

var (
	baseOnce sync.Once
	baseline *baseRun
)

// baseRun is the reference run every whole-run test compares with or reads:
// one coordinator drives it to the end and is never killed. Its files live
// under the process scratch directory, not one test's TempDir, so every test
// that reads it may outlive the test that happened to start it.
type baseRun struct {
	facts     facts
	records   []wf.JournalRecord
	first     string // the driver that started the run
	installed bool   // a workspace binary existed right after the start
	s         *smoke
}

// smoke is the base run's files and run id, for test t.
func (b *baseRun) smoke(t *testing.T) *smoke {
	return &smoke{t: t, bin: b.s.bin, dir: b.s.dir, stateDir: b.s.stateDir, marks: b.s.marks, assets: b.s.assets, run: b.s.run, runArgs: b.s.runArgs}
}

// uninterrupted is the reference run, made once per test binary: the
// tinycalc run started by one driver copy, resumed before any unit by a
// fresh process at another path (the relocated measurement driver), and
// driven to the end by one coordinator.
func uninterrupted(t *testing.T, bin string) *baseRun {
	t.Helper()
	baseOnce.Do(func() {
		first, second, dir, err := makeMeasurementDrivers(bin)
		if dir != "" {
			processCleanup = append(processCleanup, dir)
		}
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.MkdirTemp(scratchDir(), "baseline-")
		if err != nil {
			t.Fatal(err)
		}
		s := prepareIn(t, root, first)
		_, statErr := os.Stat(filepath.Join(s.dir, ".superpowers/bin/super"))
		installed := !os.IsNotExist(statErr)
		// A fresh process at a different path reconstructs the same definition.
		// Its newly derived executable must not replace the original persisted path.
		s.bin = second
		out, code := s.cli("run", "--state-dir", s.stateDir, "--workspace", s.dir,
			"--param", "slug=tinycalc", "--param", "goal=measure", "--param", "suite-command=true")
		if code != 0 || strings.TrimSpace(out) != string(s.run) {
			t.Fatalf("relocated resume: %d %s", code, out)
		}
		s.finish("s0", "claude-code")
		baseline = &baseRun{facts: s.facts(), records: s.journal(), first: first, installed: installed, s: s}
	})
	if baseline == nil || baseline.facts.terminal == "" {
		t.Fatal("the uninterrupted run did not reach a terminal")
	}
	return baseline
}

// processCleanup are directories outside any test's TempDir that TestMain
// removes when the tests end.
var processCleanup []string

// TestSuperUninterruptedRunVerifies: the reference run passes the offline
// tiers' verification and its ended next points at the handback it delivered.
func TestSuperUninterruptedRunVerifies(t *testing.T) {
	t.Parallel()
	s := uninterrupted(t, setup(t)).smoke(t)
	s.checkRun()
	s.checkHandbackPointer()
}

// TestSuperWritesProcBeforeSuite: the detached suite step's proc record is on
// disk, with the group the suite command runs in, before the command's first
// line runs.
func TestSuperWritesProcBeforeSuite(t *testing.T) {
	t.Parallel()
	bin := setup(t)
	base := uninterrupted(t, bin).facts
	if len(base.procAtStart) == 0 {
		t.Fatal("the suite command never recorded a start")
	}
	for i, blk := range base.procAtStart {
		if len(blk.procs) == 0 {
			t.Errorf("suite start %d (pgrp %d) saw no .proc: the suite command ran before its proc record", i, blk.pgrp)
			continue
		}
		matched := false
		for path, body := range blk.procs {
			// the JSON tags of shell's procRecord (shell/detached.go)
			var rec struct {
				Pid, Pgid  int
				StartTicks uint64
			}
			if err := json.Unmarshal([]byte(body), &rec); err != nil {
				t.Errorf("suite start %d: %s is not a proc record: %v (%q)", i, path, err, body)
				continue
			}
			if rec.Pgid == blk.pgrp && rec.StartTicks > 0 {
				matched = true
			}
		}
		if !matched {
			t.Errorf("suite start %d ran in group %d; no proc record names that group with start ticks: %v", i, blk.pgrp, blk.procs)
		}
	}
}

// TestSuperRoastWriterReadsStdin: the roast round's findings reach
// RoastWriteFindings as its stdin payload (one `<id>\t{json}` line per
// finding), never on argv, and the writer succeeds.
func TestSuperRoastWriterReadsStdin(t *testing.T) {
	t.Parallel()
	bin := setup(t)
	base := uninterrupted(t, bin).facts
	if len(base.writer) == 0 {
		t.Fatal("the run journaled no RoastWriteFindings effect")
	}
	line := regexp.MustCompile(`^[^\t]+\t\{.*\}$`)
	for _, w := range base.writer {
		if w.stdin == "" {
			t.Errorf("writer intent %d has an empty stdin: the payload did not reach it", w.seq)
		}
		for _, l := range strings.Split(strings.TrimRight(w.stdin, "\n"), "\n") {
			if !line.MatchString(l) {
				t.Errorf("writer intent %d stdin line %q is not <id>\\t{json}", w.seq, l)
			}
		}
		for _, a := range w.argv {
			if strings.Contains(a, "\t") || strings.Contains(a, `{"`) {
				t.Errorf("writer intent %d argv element %q carries the payload", w.seq, a)
			}
		}
		if !w.exit0 {
			t.Errorf("writer intent %d has no effect_result with exit 0", w.seq)
		}
	}
}

// lostReissuedWithoutRetry checks the journal of a resumed run: every
// attempt_lost carries cause, and no refused record follows the first one.
func lostReissuedWithoutRetry(t *testing.T, s *smoke, cause string, wantLost []string) {
	t.Helper()
	var lost []string
	first := int64(-1)
	for _, r := range s.journal() {
		switch r.Kind {
		case wf.JournalAttemptLost:
			var d wf.AttemptLostData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d.Cause != cause {
				t.Errorf("attempt_lost %s has cause %q, want %q", d.Name, d.Cause, cause)
			}
			lost = append(lost, d.Name)
			if first < 0 {
				first = r.Seq
			}
		case wf.JournalRefused:
			if first >= 0 {
				t.Errorf("refused at seq %d follows attempt_lost at seq %d: a lost attempt spent a retry (%s)", r.Seq, first, r.Data)
			}
		}
	}
	slices.Sort(lost)
	want := slices.Clone(wantLost)
	slices.Sort(want)
	if !slices.Equal(lost, want) {
		t.Errorf("lost units = %v, want exactly %v", lost, want)
	}
	// each lost attempt was handed out again as the next attempt of its unit
	handed := map[string]bool{}
	for _, r := range s.journal() {
		var d wf.HandedOutData
		if r.Kind == wf.JournalHandedOut && json.Unmarshal(r.Data, &d) == nil {
			handed[d.Name] = true
		}
	}
	for _, name := range lost {
		base, k, _ := strings.Cut(name, "#")
		n, _ := strconv.Atoi(k)
		if next := fmt.Sprintf("%s#%d", base, n+1); !handed[next] {
			t.Errorf("lost unit %s was never handed out again as %s", name, next)
		}
	}
}

func isJudge(in wf.Instruction) bool { return strings.HasSuffix(in.State, "RoastSeatJudge") }
func isScout(in wf.Instruction) bool { return strings.HasSuffix(in.State, "RoastScoutRun") }

// TestSuperKillsAndResumesReachTheSameTerminal is one run killed and resumed
// three times, each kill a different coordinator death the engine must absorb,
// and the run still reaches the uninterrupted run's terminal with the suite
// started as often:
//
//  1. At the design roast's scouts, a claude-code coordinator dies with
//     orphaned scouts while one scout belongs to a second, still living
//     session of the same harness. A codex coordinator resumes: the orphans are
//     marked lost and handed out again, the living session's unit is left
//     alone (a stall is reported, never a reissue) and its done is accepted.
//  2. At the roast's judges, that codex coordinator dies with a judge orphaned
//     and its claimed units held; a claude-code coordinator resumes them.
//  3. While the detached suite runs (held by the test), that coordinator dies.
//     A fresh codex coordinator is told to wait on the running suite instead
//     of starting it again, picks up its result and drives the run to its end;
//     no unit is lost to this kill.
//
// Every lost attempt carries the orphan cause, is handed out again as the next
// attempt of its unit, and spends no retry.
func TestSuperKillsAndResumesReachTheSameTerminal(t *testing.T) {
	t.Parallel()
	bin := setup(t)
	s := prepare(t, bin)
	hold := filepath.Join(s.marks, "hold")
	t.Cleanup(func() { os.Remove(hold) })
	var wantLost []string

	// 1. Scouts: a dead claude-code session and a living one; codex resumes.
	live := make(chan struct{})
	liveUnit := ""
	a := newCoordinator(s, "a-dead", "claude-code")
	a.plan = func(in wf.Instruction) role {
		if !isScout(in) {
			return role{}
		}
		if liveUnit == "" {
			liveUnit = in.Name
			// a second coordinator session of harness A, still alive
			return role{session: "a-live", release: live}
		}
		return role{orphan: true}
	}
	a.stop = func(c *coordinator) bool { return liveUnit != "" && c.orphans.Load() > 0 }
	actx, acancel := context.WithCancel(context.Background())
	if a.loop(actx) {
		t.Fatal("the run ended before the first kill point: no roast scout was handed out")
	}
	a.startedMu.Lock()
	orphans := slices.Clone(a.orphaned)
	a.startedMu.Unlock()
	wantLost = append(wantLost, orphans...)
	// cancel the dead coordinator, but not the live one's subagent: it waits on its own release
	acancel()
	s.resume("a-dead")

	b := newCoordinator(s, "b1", "codex")
	b.plan = func(in wf.Instruction) role { return role{orphan: isJudge(in)} }
	b.stop = func(c *coordinator) bool { return c.orphans.Load() > 0 }
	bctx, bcancel := context.WithCancel(context.Background())
	stopped := make(chan bool, 1)
	go func() { stopped <- b.loop(bctx) }()
	lostSoFar := func() int {
		n := 0
		for _, r := range s.journal() {
			if r.Kind == wf.JournalAttemptLost {
				n++
			}
		}
		return n
	}
	if !poll(2*time.Minute, func() bool { return lostSoFar() >= len(orphans) }) {
		t.Errorf("after 2m the codex coordinator had marked %d attempts lost, want the %d orphans %v", lostSoFar(), len(orphans), orphans)
	}
	var found bool
	for _, u := range s.status().Units {
		if u.Name == liveUnit {
			found = true
			if u.Session != "a-live" || !slices.Contains([]string{wf.UnitRunning.String(), wf.UnitStarted.String(), wf.UnitStalled.String()}, u.State) {
				t.Errorf("live unit %s of A is %s under session %q; want it still claimed by a-live (a stall is reported, never a reissue)", u.Name, u.State, u.Session)
			}
		}
	}
	if !found {
		t.Errorf("live unit %s is not in the status view", liveUnit)
	}
	close(live)
	// a.results also holds the buffered results of units A finished before the kill: skip them
	liveTimer := time.After(time.Minute)
liveResult:
	for {
		select {
		case res := <-a.results:
			if res.name != liveUnit {
				continue
			}
			if res.code != 0 {
				t.Errorf("done of the live unit %s exited %d: %s", res.name, res.code, res.out)
			}
			var sr wf.SubmitResult
			if err := json.Unmarshal([]byte(res.out), &sr); err != nil || sr.Class != wf.Accepted {
				t.Errorf("done of the live unit %s was not accepted: %s", res.name, res.out)
			}
			break liveResult
		case <-liveTimer:
			t.Fatal("the live unit of A never finished")
		}
	}
	a.wg.Wait()
	a.live.Wait()

	// 2. Judges: the codex coordinator dies with a judge orphaned.
	if <-stopped {
		t.Fatal("the run ended before the second kill point: no roast judge was handed out")
	}
	b.kill(bcancel)
	var held []string
	for _, u := range s.status().Units {
		if u.Session == "b1" && (u.State == wf.UnitRunning.String() || u.State == wf.UnitStarted.String()) {
			held = append(held, u.Name)
		}
	}
	if len(held) == 0 {
		t.Fatal("no unit was left claimed by the killed codex coordinator")
	}
	wantLost = append(wantLost, held...)
	if boot := s.resume("b1"); !strings.Contains(boot, "You are the coordinator of workflow run "+string(s.run)) {
		t.Errorf("the bootstrap does not name the run:\n%s", boot)
	}

	// 3. The detached suite: held at its first start, its coordinator dies.
	suiteStarts := func() int {
		raw, _ := os.ReadFile(filepath.Join(s.marks, "suite-runs"))
		return strings.Count(string(raw), "start")
	}
	startsBefore := suiteStarts()
	if err := os.WriteFile(hold, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	running := filepath.Join(s.marks, "suite-running")
	os.Remove(running)
	c := newCoordinator(s, "c1", "claude-code")
	c.stop = func(*coordinator) bool { _, err := os.Stat(running); return err == nil }
	cctx, ccancel := context.WithCancel(context.Background())
	if c.loop(cctx) {
		t.Fatal("the run ended before the suite started")
	}
	c.kill(ccancel)
	if n := suiteStarts() - startsBefore; n != 1 {
		t.Fatalf("suite starts at the third kill = %d, want exactly one", n)
	}
	lostAtSuiteKill := lostSoFar()

	s.resume()
	d := newCoordinator(s, "d1", "codex")
	dctx, dcancel := context.WithCancel(context.Background())
	defer dcancel()
	ended := make(chan bool, 1)
	go func() { ended <- d.loop(dctx) }()
	// the suite is still running: the fresh coordinator must be told to wait
	if !poll(time.Minute, func() bool { return d.waits.Load() > 0 }) {
		t.Error("after 1m the resumed coordinator had never been told to wait on the running suite")
	}
	if n := suiteStarts() - startsBefore; n != 1 {
		t.Errorf("the resume started the suite again while it ran: %d starts", n)
	}
	os.Remove(hold)
	if !<-ended {
		t.Fatal("the last coordinator did not reach the end of the run")
	}
	d.wg.Wait()
	s.checkErrs()

	base := uninterrupted(t, bin).facts
	f := s.facts()
	if f.terminal != base.terminal {
		t.Errorf("resumed run terminal = %q, uninterrupted = %q", f.terminal, base.terminal)
	}
	if f.suiteRuns != base.suiteRuns {
		t.Errorf("the suite started %d times, the uninterrupted run %d: the held suite's result file was not picked up", f.suiteRuns, base.suiteRuns)
	}
	if n := len(f.lost) - lostAtSuiteKill; n != 0 {
		t.Errorf("the kill during the suite lost %d attempts %v; no unit was claimed", n, f.lost[lostAtSuiteKill:])
	}
	lostReissuedWithoutRetry(t, s, wf.LostCauseOrphan, wantLost)
	for _, r := range s.journal() {
		var ld wf.AttemptLostData
		if r.Kind == wf.JournalAttemptLost && json.Unmarshal(r.Data, &ld) == nil && ld.Name == liveUnit {
			t.Errorf("the live unit %s of A was marked lost", liveUnit)
		}
	}
	s.checkRun()
}

// dumpTail logs the last journal records, to find where a run that did not
// finish stopped.
func (s *smoke) dumpTail() {
	recs := s.journal()
	for _, r := range recs[max(0, len(recs)-25):] {
		d := string(r.Data)
		if len(d) > 300 {
			d = d[:300] + "..."
		}
		s.t.Logf("journal seq %d %s inst=%q state=%q %s", r.Seq, r.Kind, r.Instance, r.State, d)
	}
}

// Catch a missing or shared entry default, and a default overriding an explicit path.
func TestEntryDefaultStateDirectories(t *testing.T) {
	evalenv.Isolate(t)
	build, ok := superauto.Build()
	if !ok {
		t.Fatal("no build checkout")
	}
	for _, tc := range []struct {
		entry, skill string
		params       []string
	}{
		{"superauto", "super-auto", []string{"goal=Test", "suite-command=true"}},
		{"supercode", "super-code", []string{"epic=test-1", "suite-command=true"}},
		{"superdesign", "super-design", []string{"goal=Test"}},
		{"superroast", "super-roast", []string{"mode=design", "target=idea.md"}},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			for _, explicit := range []bool{false, true} {
				name := "default"
				if explicit {
					name = "override"
				}
				t.Run(name, func(t *testing.T) {
					dir := gitRepo(t, false) // a preflight-ready repo
					t.Chdir(dir)
					want := ".superpowers/state/" + tc.entry
					installed := t.TempDir()
					if _, err := installInto(installed, fakeExe(t), build.SkillsDir); err != nil {
						t.Fatal(err)
					}
					for _, root := range []string{build.SkillsDir, filepath.Join(installed, ".claude", "skills"), filepath.Join(installed, ".agents", "skills")} {
						raw, err := os.ReadFile(filepath.Join(root, tc.skill, "SKILL.md"))
						if err != nil {
							t.Fatal(err)
						}
						if !strings.Contains(string(raw), "--state-dir "+want) {
							t.Fatalf("driver %s lacks state directory %s", tc.skill, want)
						}
					}
					args := []string{"run", tc.entry, "--workspace", dir, "--harness", "claude", "--assets", build.SkillsDir, "--param", "base=main"}
					for _, p := range tc.params {
						args = append(args, "--param", p)
					}
					if tc.entry == "superauto" && !explicit {
						args = append(args[:1], args[2:]...)
					}
					if explicit {
						want = "custom-state"
						args = append(args, "--state-dir", want)
					}
					oldArgs := os.Args
					os.Args = append([]string{"super"}, args...)
					defer func() { os.Args = oldArgs }()
					var out, er bytes.Buffer
					if code := wf.CLI(config(), args, &out, &er); code != 0 {
						t.Fatalf("run: exit %d: %s", code, er.String())
					}
					run := strings.TrimSpace(out.String())
					raw, err := os.ReadFile(filepath.Join(want, "run-id"))
					if err != nil {
						t.Fatalf("entry state: %v (run %s)", err, run)
					}
					if strings.TrimSpace(string(raw)) != run {
						t.Fatalf("run-id = %q, want %q", raw, run)
					}
					for _, verb := range [][]string{{"next"}, {"wf", "status", "--json"}} {
						out.Reset()
						er.Reset()
						os.Args = append([]string{"super"}, verb...)
						if explicit || tc.entry != "superauto" {
							verb = append(verb, "--state-dir", want)
						}
						if code := wf.CLI(config(), verb, &out, &er); code != 0 || !strings.Contains(out.String(), run) {
							t.Errorf("%v: exit %d: %s%s", verb, code, out.String(), er.String())
						}
					}
				})
			}
		})
	}
}

// Composes the shipped entry/config with the engine's prompt-first protocol.
func TestPhaseOneLinkedDriverContract(t *testing.T) {
	t.Parallel()
	bin := setup(t)
	build, ok := superauto.Build()
	if !ok {
		t.Fatal("no build checkout")
	}
	for _, harness := range []string{"codex", "claude"} {
		for _, explicit := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/override=%v", harness, explicit), func(t *testing.T) {
				t.Parallel()
				fixture := prepare(t, bin)
				dir := fixture.dir
				// The binary runs in the repo, so a relative state dir resolves there.
				state := ".superpowers/state/superauto"
				if explicit {
					state = "custom-state"
				}
				stateAbs := filepath.Join(dir, state)
				invoke := func(args ...string) (string, string, int) {
					t.Helper()
					cmd := exec.Command(bin, args...)
					cmd.Dir = dir
					var out, er bytes.Buffer
					cmd.Stdout, cmd.Stderr = &out, &er
					err := cmd.Run()
					var exit *exec.ExitError
					if err != nil && !errors.As(err, &exit) {
						t.Fatalf("%s %v: %v", bin, args, err)
					}
					return out.String(), er.String(), cmd.ProcessState.ExitCode()
				}
				cli := func(args ...string) string {
					t.Helper()
					out, er, code := invoke(args...)
					if code != 0 {
						t.Fatalf("%v: exit %d: %s%s", args, code, out, er)
					}
					return out
				}
				args := []string{"run", "superauto", "--workspace", dir, "--harness", harness, "--param", "base=main", "--param", "goal=Contract", "--param", "suite-command=true", "--assets", build.SkillsDir}
				if explicit {
					args = append(args, "--state-dir", state)
				}
				run := wf.RunID(strings.TrimSpace(cli(args...)))
				call := func(verb string, args ...string) string {
					return cli(append(append([]string{"wf", verb}, args...), "--state-dir", state, "--run-id", string(run))...)
				}
				raw, err := os.ReadFile(filepath.Join(stateAbs, "run-id"))
				if err != nil || strings.TrimSpace(string(raw)) != string(run) {
					t.Fatalf("state selection: %s %v", raw, err)
				}
				var ins []wf.Instruction
				if err := json.Unmarshal([]byte(call("next", "1", "--json")), &ins); err != nil || len(ins) != 1 {
					t.Fatalf("instructions %v: %v", ins, err)
				}
				in := ins[0]
				if in.Output == "" || !strings.Contains(in.Output, filepath.Join(state, "runs", string(run), "out")+string(os.PathSeparator)) {
					t.Fatalf("allocated output outside selected state: %+v", in)
				}
				prompt := fullPrompt(t, call("prompt", "--claim", handedClaim(t, in), "--json"))
				if !strings.Contains(prompt, in.Output) {
					t.Fatal("prompt lost allocated output")
				}
				status := func() wf.RunStatus {
					var st wf.RunStatus
					if err := json.Unmarshal([]byte(call("status", "--json")), &st); err != nil {
						t.Fatal(err)
					}
					return st
				}
				st := status()
				claimed := false
				for _, u := range st.Units {
					if u.Name == in.Name {
						claimed = u.State == wf.UnitStarted.String() || u.State == wf.UnitRunning.String()
					}
				}
				if !claimed {
					t.Fatalf("prompt did not claim handed unit: %+v", st.Units)
				}
				transcript := filepath.Join(dir, "transcript")
				if err := os.WriteFile(transcript, nil, 0600); err != nil {
					t.Fatal(err)
				}
				for i := 0; i < 2; i++ {
					call("dev", "started", in.Name, "--harness", harness, "--session", "s1", "--agent", "a1", "--transcript", transcript)
				}
				if repeated := fullPrompt(t, call("prompt", "--claim", handedClaim(t, in), "--json")); !strings.Contains(repeated, in.Output) {
					t.Fatal("metadata attachment changed allocated path")
				}
				// Missing allocated data: validate's exit-5 refusal names the path
				// and records nothing, so the attempt stays the child's (C5).
				if out, er, code := invoke("wf", "validate", "--state-dir", state, "--run-id", string(run), "--claim", handedClaim(t, in)); code != 5 || !strings.Contains(er, "no output file at "+in.Output) {
					t.Fatalf("missing output accepted: exit %d %s%s", code, out, er)
				}
				// Settle the allocated attempt with the root brainstorm’s committed
				// baseline and the same identities its prompt asks a real agent to send.
				specPath := filepath.Join(in.Workspace, strings.ReplaceAll(superauto.SpecPath, "{slug}", filepath.Base(in.Workspace)))
				if err := os.MkdirAll(filepath.Dir(specPath), 0o755); err != nil {
					t.Fatal(err)
				}
				const spec = "# Contract\n\n## Requirement baseline\n\nSource: test launch\n\n### Human request\n\n> Contract\n\n" +
					"### Requirements\n\n- B1 · \"Contract\" · source: test launch · cites: SRC-1\n\n" +
					"### Source spans without requirements\n\n- none\n\n### Human scope changes\n\n- none\n"
				if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
					t.Fatal(err)
				}
				git := func(args ...string) string {
					t.Helper()
					c := exec.Command("git", args...)
					c.Dir = in.Workspace
					raw, err := c.CombinedOutput()
					if err != nil {
						t.Fatalf("git %v: %v: %s", args, err, raw)
					}
					return strings.TrimSpace(string(raw))
				}
				git("add", "--", specPath)
				git("commit", "-m", "test: project the launch baseline")
				var identity, identityError bytes.Buffer
				if superauto.BaselineSourceCommand([]string{"identity", specPath}, &identity, &identityError) != 0 {
					t.Fatal(identityError.String())
				}
				var output map[string]any
				if err := json.Unmarshal(identity.Bytes(), &output); err != nil {
					t.Fatal(err)
				}
				output["spec"] = superauto.Spec{Goal: "Contract"}
				output["baselineCommit"] = git("rev-parse", "HEAD")
				raw, err = json.Marshal(output)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(in.Output, raw, 0o600); err != nil {
					t.Fatal(err)
				}
				call("done", "--claim", handedClaim(t, in))
				call("next", "1") // coordinator consumes the submitted typed result
				accepted := false
				for _, u := range status().Units {
					if u.Name == in.Name {
						accepted = u.State == wf.UnitDone.String()
					}
				}
				if !accepted {
					t.Fatal("allocated-file completion was not accepted")
				}
				recs, err := verify.ReadJournal(stateAbs, run)
				if err != nil {
					t.Fatal(err)
				}
				// The prompt fetch claims the unit (one attempt_started with no
				// agent); the first wf dev started after it attaches its metadata as a
				// late metadata_attached, and the repeat journals nothing.
				var claims []wf.AttemptStartedData
				var attached []wf.MetadataAttachedData
				resultAccepted := false
				for _, r := range recs {
					if r.Kind == wf.JournalMetadataAttached {
						var att wf.MetadataAttachedData
						if err := json.Unmarshal(r.Data, &att); err != nil {
							t.Fatal(err)
						}
						if att.Name == in.Name {
							attached = append(attached, att)
						}
					}
					if r.Kind == wf.JournalAttemptStarted {
						var claim wf.AttemptStartedData
						if err := json.Unmarshal(r.Data, &claim); err != nil {
							t.Fatal(err)
						}
						if claim.Name == in.Name {
							claims = append(claims, claim)
						}
					}
					if r.Kind == wf.JournalAccepted && r.State == filepath.Base(in.State) {
						var accepted wf.AcceptedData
						if err := json.Unmarshal(r.Data, &accepted); err != nil {
							t.Fatal(err)
						}
						var result struct{ Spec superauto.Spec }
						if err := json.Unmarshal(accepted.Output, &result); err != nil {
							t.Fatal(err)
						}
						resultAccepted = result.Spec.Goal == "Contract"
					}
				}
				if len(claims) != 1 || claims[0].Agent != "" || len(attached) != 1 || !attached[0].Late || attached[0].Harness != harness || attached[0].Session != "s1" || attached[0].Agent != "a1" || attached[0].Transcript != transcript || !resultAccepted {
					t.Fatalf("claim/result protocol lost: claims %+v attached %+v accepted=%v", claims, attached, resultAccepted)
				}
				var stored wf.RunStartedData
				if err := json.Unmarshal(recs[0].Data, &stored); err != nil {
					t.Fatal(err)
				}
				if stored.Harness != harness || st.Harness != stored.Harness {
					t.Fatalf("harness disagreement: journal=%+v status=%+v", stored, st)
				}
				line := "harness: " + harness
				if boot := cli("next", "--state-dir", state, "--run-id", string(run)); !strings.Contains(boot, line) {
					t.Fatalf("bootstrap lost stored harness: %s", boot)
				}
				driver, err := os.ReadFile(filepath.Join(build.SkillsDir, "super-auto/SKILL.md"))
				if err != nil || !strings.Contains(string(driver), "--state-dir .superpowers/state/superauto") {
					t.Fatalf("driver default mismatch: %v", err)
				}
			})
		}
	}
}

// fullPrompt is the whole prompt of a wf prompt --json fetch: the child is
// shown one page naming the body file that holds it.
func fullPrompt(t *testing.T, raw string) string {
	t.Helper()
	var fetch wf.PromptFetch
	if err := json.Unmarshal([]byte(raw), &fetch); err != nil {
		t.Fatalf("wf prompt --json: %v\n%s", err, raw)
	}
	return fetch.Prompt
}

// handedClaim is the capability the simulated child received in its task text.
func handedClaim(t *testing.T, in wf.Instruction) string {
	t.Helper()
	match := regexp.MustCompile(`--claim\s+([a-f0-9]+)`).FindStringSubmatch(in.Brief)
	if len(match) != 2 {
		t.Fatalf("handout has no claim: %+v", in)
	}
	return match[1]
}

// Status takes the same lock as the driving command. A scope checkpoint must
// collect usage through the detached runner rather than from an observation.
func TestScopeUsageCheckpointDoesNotLockItsRun(t *testing.T) {
	bin := setup(t)
	// Attended: only a person's checkpoint collects usage; an autonomous run
	// over budget freezes at admission without one.
	s := prepare(t, bin, map[string]string{"scope-files": "1", attendedOverride: ""})
	c := newCoordinator(s, "scope-budget", "claude-code")
	c.table.Answers["super-design/ScopeReason"] = func(wf.Instruction, oracle.Env) (json.RawMessage, error) {
		return json.RawMessage(`{"reason":"The fixture requires its declared files.","proposed":80}`), nil
	}
	c.table.Gates["super-design/TopSplit"] = "apply"
	c.table.Gates["super-design/ScopeExtension"] = "stop"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if !c.loop(ctx) {
		s.dumpTail()
		t.Fatal("scope checkpoint did not reach the person stop")
	}
	c.wg.Wait()
	s.checkErrs()
	var checkpoint string
	if err := filepath.WalkDir(s.stateDir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Name() == "design-scope-checkpoint.json" {
			checkpoint = path
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if checkpoint == "" {
		t.Fatal("no scope checkpoint written")
	}
	raw, err := os.ReadFile(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		UsageUnavailable string `json:"usageUnavailable"`
		ElapsedSeconds   int64  `json:"elapsedSeconds"`
	}
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	if facts.UsageUnavailable != "" || facts.ElapsedSeconds <= 0 {
		t.Fatalf("usage not collected outside run lock: %s", raw)
	}
}
