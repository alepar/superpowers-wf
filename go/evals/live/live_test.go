package live_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest/hostile"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/live"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/internal/testroot"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The live tier's harness, exercised without a model: prepare, verify and the
// registry entry run through the real cmd/super binary; the CLI-tier test
// drives a whole offline run through that binary, one process per call.

var (
	binDir string
	built  = map[string]*builtBin{}
	mu     sync.Mutex
)

type builtBin struct {
	once sync.Once
	path string
	err  error
}

func TestMain(m *testing.M) {
	// git, bd and gh run under one isolated root for the whole binary (temp
	// HOME, pinned git identity, a gh that always fails so the run's
	// plugin.json read is unavailable and nothing reaches the network), so the
	// whole-run tests need no per-test t.Setenv and run in parallel.
	root, err := evalenv.IsolateProcess()
	if err != nil {
		fmt.Fprintln(os.Stderr, "live tests: isolating the process environment:", err)
		os.Exit(1)
	}
	sharedRoot = root
	code := m.Run()
	if binDir != "" {
		os.RemoveAll(binDir)
	}
	evalenv.RemoveRoot(root)
	os.Exit(code)
}

// sharedRoot is the process root of TestMain's isolation; the shared run lives
// under it, outside any one test's TempDir.
var sharedRoot string

// coordCmd adds env, a run's coordinator environment (preparedRun.coordEnv), when set,
// to a process the harness starts for the coordinator side (prepare, next, submit,
// answer, verify).
func coordCmd(cmd *exec.Cmd, env []string) *exec.Cmd {
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	return cmd
}

// build compiles ./cmd/<name> once per test process.
func build(t *testing.T, name string) string {
	t.Helper()
	mu.Lock()
	b := built[name]
	if b == nil {
		b = &builtBin{}
		built[name] = b
	}
	mu.Unlock()
	b.once.Do(func() {
		mu.Lock()
		if binDir == "" {
			binDir, b.err = os.MkdirTemp("", "live-bin-")
		}
		dir := binDir
		mu.Unlock()
		if b.err != nil {
			return
		}
		b.path = filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", b.path, "./cmd/"+name)
		cmd.Dir = filepath.Join("..", "..")
		if out, err := cmd.CombinedOutput(); err != nil {
			b.err = fmt.Errorf("go build ./cmd/%s: %v\n%s", name, err, out)
		}
	})
	if b.err != nil {
		t.Fatal(b.err)
	}
	return b.path
}

// superBin builds cmd/super: the binary that carries `eval tinycalc prepare|verify`
// and the one the run is started and driven with.
func superBin(t *testing.T) string { return build(t, "super") }

// setup fails without git, bd or go (SUPER_SMOKE_ALLOW_MISSING_TOOLS=1 skips) and builds
// super; TestMain already isolated the process environment.
func setup(t *testing.T) (bin, skillsRoot string) {
	t.Helper()
	testroot.RequireTools(t, "the live-tier harness test", "git", "bd", "go")
	bin = superBin(t)
	skillsRoot, err := filepath.Abs(filepath.Join("..", "testdata", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	return bin, skillsRoot
}

// prepared runs `super eval tinycalc prepare` as a process and returns its
// stdout and the run id, dir and state dir it printed.
type preparedRun struct {
	out, run, dir, stateDir, super, assets string
	coordEnv                               []string // the coordinator's environment, when it has its own
}

func prepare(t *testing.T, bin, skillsRoot string) preparedRun {
	t.Helper()
	return prepareIn(t, t.TempDir(), bin, skillsRoot)
}

// prepareIn is prepare under root.
func prepareIn(t *testing.T, root, bin, skillsRoot string) preparedRun {
	t.Helper()
	return prepareEnv(t, root, bin, skillsRoot, nil)
}

// prepareEnv is prepareIn from a coordinator environment of its own: env is added
// to prepare and to every coordinator call of the run.
func prepareEnv(t *testing.T, root, bin, skillsRoot string, env []string) preparedRun {
	t.Helper()
	dir := filepath.Join(root, "repo")
	var stdout, stderr bytes.Buffer
	cmd := coordCmd(exec.Command(bin, "eval", "tinycalc", "prepare", "--dir", dir, "--skills-root", skillsRoot, "--super-bin", superBin(t)), env)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("eval tinycalc prepare: %v\n%s", err, stderr.String())
	}
	p := preparedRun{out: stdout.String(), dir: dir, stateDir: live.DefaultStateDir(dir), super: superBin(t), assets: skillsRoot, coordEnv: env}
	// The header lines come first; the prompt after them may hold a line of its own starting "run: ".
	if v, ok := strings.CutPrefix(strings.SplitN(p.out, "\n", 2)[0], "run: "); ok {
		p.run = v
	}
	if p.run == "" {
		t.Fatalf("prepare printed no run line:\n%s", p.out)
	}
	return p
}

// exec runs the binary and returns stdout, stderr and the exit code.
func execBin(t *testing.T, bin string, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("%s %v: %v", bin, args, err)
	}
	return stdout.String(), stderr.String(), code
}

func nextInstructions(t *testing.T, bin string, p preparedRun) []wf.Instruction {
	t.Helper()
	out, errOut, code := execBin(t, bin, "wf", "next", "1", "--state-dir", p.stateDir, "--assets", p.assets, "--json")
	if code != 0 {
		t.Fatalf("next: exit %d: %s", code, errOut)
	}
	var ins []wf.Instruction
	if err := json.Unmarshal([]byte(out), &ins); err != nil {
		t.Fatalf("parsing next output: %v\n%s", err, out)
	}
	return ins
}

var downgraded = []string{"sonnet", "haiku"}

func TestPrepareStartsRunWithDowngradedModels(t *testing.T) {
	bin, root := setup(t)
	p := prepare(t, bin, root)
	ins := nextInstructions(t, bin, p)
	if len(ins) == 0 {
		t.Fatal("a prepared run has no first instruction")
	}
	for _, in := range ins {
		if in.Kind != wf.InstructionAgent {
			continue
		}
		if !slices.Contains(downgraded, in.Dispatch.Model) {
			t.Errorf("first instruction %q carries model %q, want one of %v", in.State, in.Dispatch.Model, downgraded)
		}
	}
	// The repo exists with a tracker and a clean first commit.
	for _, f := range []string{"README.md", "go.mod", "calc.go", ".beads"} {
		if _, err := os.Stat(filepath.Join(p.dir, f)); err != nil {
			t.Errorf("prepared repo lacks %s: %v", f, err)
		}
	}
}

// sidecarEnv applies the state dir's env sidecar to base the way the workflow
// binary applies it to itself (wf.applyStateEnv): K=V sets, -K unsets, in order.
func sidecarEnv(t *testing.T, base []string, stateDir string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stateDir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	env := slices.Clone(base)
	drop := func(k string) {
		env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, k+"=") })
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		if k, ok := strings.CutPrefix(line, "-"); ok {
			drop(k)
		} else if k, _, ok := strings.Cut(line, "="); ok {
			drop(k)
			env = append(env, line)
		}
	}
	return env
}

func bdIn(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("bd", args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bd %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return string(out)
}

// A run worktree is created by the run itself, so the harness cannot place a
// .beads/redirect in it; the env sidecar pins bd to the eval repo's tracker.
func TestRunWorktreeBdSeesMainTracker(t *testing.T) {
	bin, root := setup(t)
	p := prepare(t, bin, root)
	buildEnv := evalenv.Build(os.Environ(), live.EnvRoot(p.stateDir))
	var created struct{ ID string }
	if err := json.Unmarshal([]byte(bdIn(t, p.dir, buildEnv, "create", "probe", "--json")), &created); err != nil || created.ID == "" {
		t.Fatalf("bd create printed no id: %v", err)
	}
	wt := filepath.Join(p.dir, ".worktrees", "super-auto", "probe")
	git := exec.Command("git", "worktree", "add", "-q", "-b", "probe", wt, "main")
	git.Dir, git.Env = p.dir, buildEnv
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	runEnv := sidecarEnv(t, buildEnv, p.stateDir)
	if out := bdIn(t, wt, runEnv, "list", "--json"); !strings.Contains(out, created.ID) {
		t.Errorf("bd in the run worktree does not list %s:\n%s", created.ID, out)
	}
	// What live-2 hit: a fork of the tracker initialised inside the worktree.
	// bd init refuses to run where it finds the main tracker, so aim it at a local one.
	bdIn(t, wt, append(slices.Clone(buildEnv), "BEADS_DIR="+filepath.Join(wt, ".beads")), "init", "--quiet", "--prefix", "tc")
	if _, err := os.Stat(filepath.Join(wt, ".beads", "embeddeddolt")); err != nil {
		t.Fatalf("the stray fork was not created: %v", err)
	}
	if out := bdIn(t, wt, append(slices.Clone(buildEnv), "BEADS_DIR="+filepath.Join(wt, ".beads")), "list", "--json"); strings.Contains(out, created.ID) {
		t.Fatalf("the stray fork already lists %s; it does not model live-2:\n%s", created.ID, out)
	}
	if out := bdIn(t, wt, runEnv, "list", "--json"); !strings.Contains(out, created.ID) {
		t.Errorf("after a stray fork in the worktree, bd does not list %s:\n%s", created.ID, out)
	}
}

func TestPrepareOptionsAndModelMapInRunStarted(t *testing.T) {
	bin, root := setup(t)
	p := prepare(t, bin, root)
	recs, err := verify.ReadJournal(p.stateDir, wf.RunID(p.run))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 || recs[0].Kind != wf.JournalRunStarted {
		t.Fatalf("the journal must start with run_started, got %v", recs)
	}
	var d wf.RunStartedData
	if err := json.Unmarshal(recs[0].Data, &d); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"skillsRoot", "assets"} {
		if _, ok := d.Params[key]; ok {
			t.Errorf("asset root leaked into run params as %s", key)
		}
	}
	var opts map[string]bool
	if err := json.Unmarshal(d.Options, &opts); err != nil {
		t.Fatalf("options %s: %v", d.Options, err)
	}
	want := map[string]bool{"autonomous": true, "skipPlanRoast": false, "skipCodeRoast": false}
	for k, v := range want {
		if got, ok := opts[k]; !ok || got != v {
			t.Errorf("run_started option %s = %v (present %v), want %v", k, got, ok, v)
		}
	}
	wantMap := map[string]string{"opus": "sonnet", "fable": "sonnet", "sonnet": "haiku"}
	if len(d.ModelMap) != len(wantMap) {
		t.Errorf("run_started model map = %v, want %v", d.ModelMap, wantMap)
	}
	for k, v := range wantMap {
		if d.ModelMap[k] != v {
			t.Errorf("model map %s = %q, want %q", k, d.ModelMap[k], v)
		}
	}
	if d.Workspace != p.dir {
		t.Errorf("run_started workspace = %q, want %q", d.Workspace, p.dir)
	}
	if live.ModelMap != "opus=sonnet,fable=sonnet,sonnet=haiku" {
		t.Errorf("live.ModelMap = %q", live.ModelMap)
	}
}

func TestPreparePrintsFilledPrompt(t *testing.T) {
	bin, root := setup(t)
	// The host checkout is read-only to prepare: its status must not change.
	before := hostStatus(t)
	p := prepare(t, bin, root)
	for _, want := range []string{
		"Run id: " + p.run,
		"State dir (absolute): " + sink.Code(p.stateDir).String(),
		"Binary: " + sink.Code(sink.Quote(p.super)+" wf").String(),
		"When `wf next` prints the `finish/Menu` person gate, ask the person and wait for their reply.",
		"Relay only the answer they chose",
		"Never answer a question meant for a person yourself.",
		"--state-dir " + sink.Quote(p.stateDir),
		"--assets " + sink.Quote(root),
	} {
		if !strings.Contains(p.out, want) {
			t.Errorf("prepare output lacks %q", want)
		}
	}
	// ./super takes the run id from the state dir: no verb line names it.
	for _, bad := range []string{"next " + p.run, "wait " + p.run, "status " + p.run, "started " + p.run, "heartbeat " + p.run, "answer " + p.run} {
		if strings.Contains(p.out, "workflow "+bad) {
			t.Errorf("prepare output still passes the run id: %q", "workflow "+bad)
		}
	}
	if strings.Contains(p.out, "{{") {
		t.Errorf("prepare output keeps an unfilled placeholder:\n%s", p.out)
	}
	if after := hostStatus(t); after != before {
		t.Errorf("prepare changed the host checkout:\nbefore %q\nafter  %q", before, after)
	}
}

// hostStatus is the git state of the checkout the tests run in.
func hostStatus(t *testing.T) string {
	t.Helper()
	head, err1 := exec.Command("git", "rev-parse", "HEAD").Output()
	status, err2 := exec.Command("git", "status", "--porcelain").Output()
	if err1 != nil || err2 != nil {
		t.Skip("the test directory is not in a git checkout; cannot assert the host is untouched")
	}
	return string(head) + string(status)
}

func TestVerifyOnUnrunDirReportsFailuresByName(t *testing.T) {
	bin, root := setup(t)
	p := prepare(t, bin, root)
	out, _, code := execBin(t, bin, "eval", "tinycalc", "verify", "--dir", p.dir, "--run", p.run, "--state-dir", p.stateDir)
	if code == 0 {
		t.Fatalf("verify passed on a run nobody drove:\n%s", out)
	}
	for _, check := range []string{verify.CheckTerminal, verify.CheckEpicExists, live.CheckFinishHandedOff} {
		if !strings.Contains(out, check+": ") {
			t.Errorf("verify output lacks a %q failure:\n%s", check, out)
		}
	}
	// The default state dir is the one prepare used.
	out2, _, code2 := execBin(t, bin, "eval", "tinycalc", "verify", "--dir", p.dir, "--run", p.run)
	if code2 == 0 || out2 != out {
		t.Errorf("verify without --state-dir gave exit %d and %q, want the same failures as with it", code2, out2)
	}
}

// --assets is optional for a binary built from a checkout: the build checkout
// (BuildCheckout) supplies it, so omitting it still starts a run.
func TestRunSuperautoAssetsDefaultToBuildCheckout(t *testing.T) {
	bin, root := setup(t)
	params := live.Params()
	// The preflights need a repo with a commit carrying the git-authority section.
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte(superauto.ApplyGitAuthority("")), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"git", "init", "-q", "-b", "main"}, {"git", "add", "AGENTS.md"},
		{"git", "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "init"}} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
	args := func(withRoot bool) []string {
		a := []string{"run", "superauto", "--state-dir", t.TempDir(), "--workspace", ws, "--harness", "claude"}
		if withRoot {
			a = append(a, "--assets", root)
		}
		for k, v := range params {
			a = append(a, "--param", k+"="+v)
		}
		return a
	}
	out, errOut, code := execBin(t, bin, args(false)...)
	if code != 0 || strings.TrimSpace(out) == "" {
		t.Errorf("run without --assets: exit %d, stdout %q, stderr %q; want a run id (assets derive from the build checkout)", code, out, errOut)
	}
	out, errOut, code = execBin(t, bin, args(true)...)
	if code != 0 || strings.TrimSpace(out) == "" {
		t.Errorf("run with --assets: exit %d, stdout %q, stderr %q; want a run id", code, out, errOut)
	}
}

func TestReadmeDocumentsTiers(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	for _, want := range []string{
		"Offline tier", "Live tier",
		"go test ./evals/...",
		`go build -o "$SUPER" ./cmd/super`,
		"--super-bin", live.KillAndResume.Name,
		"eval tinycalc prepare", "eval tinycalc verify",
		"COORDINATOR.md",
		"--model-map", live.ModelMap,
		"go/internal/testroot",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("evals/README.md does not mention %q", want)
		}
	}
}

// pagedCap is this harness's own cap on concurrent subagents of the offline coordinator; it is
// the n the executor passes to `wf next`.
const pagedCap = 4

// errKilled is what a pagedExecutor returns when its coordinator is killed.
var errKilled = errors.New("the coordinator session was killed")

// pagedExecutor is a wf.Executor over the ./super binary that follows the
// paged protocol of the coordinator prompt, one process per call: `wf next <n>`
// hands out units, `wf dev started` (the manual override) attaches each one's
// session and `wf prompt` fetches its prompt, `wf done` submits, `wf next 0
// --wait` blocks when nothing is due and `wf status --json` reports. The run id is never passed: ./super reads it from
// the state dir. The oracle drives it like any Executor; a unit's name stands
// in for the token the oracle echoes back.
type pagedExecutor struct {
	wf.Executor // the rest of the interface: left nil, never called
	t           *testing.T
	bin         string
	stateDir    string
	assets      string
	session     string   // the coordinator session the units are claimed under
	coordEnv    []string // the run's coordinator environment (preparedRun.coordEnv)
	killAt      string   // when set, the first hand-out of a state containing it kills the coordinator
	running     []string // claimed and not yet submitted
	models      []string // dispatch.model of every agent instruction seen
	claimed     []string // every unit claimed, in order
	calls       int
	claims      map[string]string // handed claim by unit name
	outputs     map[string]string // allocated output by full handed unit name
	beat        bool              // a heartbeat active was sent
}

func newPaged(t *testing.T, p preparedRun, session string) *pagedExecutor {
	return &pagedExecutor{t: t, bin: p.super, stateDir: p.stateDir, assets: p.assets, session: session, coordEnv: p.coordEnv, outputs: make(map[string]string), claims: make(map[string]string)}
}

// run starts `<bin> wf <verb> ... --state-dir <dir>` and returns its output and exit code.
func (c *pagedExecutor) run(verb string, args ...string) (string, int) {
	c.t.Helper()
	c.calls++
	argv := append(append([]string{"wf", verb}, args...), "--state-dir", c.stateDir, "--assets", c.assets)
	var stdout, stderr bytes.Buffer
	cmd := coordCmd(exec.Command(c.bin, argv...), c.coordEnv)
	// Synthetic identities are an explicit operator fixture, not an agent
	// fallback. Keep the actual coordinator environment for every other call.
	if verb == "dev" && len(args) > 0 && args[0] == "started" {
		cmd.Env = append(os.Environ(), c.coordEnv...)
		cmd.Env = append(cmd.Env, "CLAUDECODE=", "CLAUDE_CODE_ENTRYPOINT=", "CLAUDE_CODE_SESSION_ID=", "CODEX_THREAD_ID=", "CODEX_SESSION_ID=", "HERMES_SESSION_ID=", "HERMES_DELEGATED_CHILD_CONTEXT=")
	}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		c.t.Fatalf("%v: %v", argv, err)
	}
	if code != 0 {
		return stdout.String() + stderr.String(), code
	}
	return stdout.String(), 0
}

func (c *pagedExecutor) Run(*wf.Def, map[string]string, any) (wf.RunID, error) {
	return "", fmt.Errorf("the run is started by prepare")
}

// HandOut asks for up to n units, claims every agent unit and fetches its
// prompt, the way a coordinator spawns subagents.
func (c *pagedExecutor) HandOut(_ wf.RunID, n int) ([]wf.Instruction, error) {
	out, code := c.run("next", fmt.Sprint(n), "--json")
	if code != 0 && code != 7 {
		return nil, fmt.Errorf("wf next %d: exit %d: %s", n, code, out)
	}
	var ins []wf.Instruction
	if err := json.Unmarshal([]byte(out), &ins); err != nil {
		return nil, fmt.Errorf("parsing wf next output: %w\n%s", err, out)
	}
	if code == 7 {
		if len(ins) == 0 {
			return nil, fmt.Errorf("wf next %d stopped without instructions", n)
		}
		for _, in := range ins {
			// A run can end inside next (the finish's hand-off is a command next
			// runs): exit 7 then carries the ended instruction.
			if in.Kind == wf.InstructionEnded {
				continue
			}
			if in.Kind != wf.InstructionStopped || in.Question == "" {
				return nil, fmt.Errorf("wf next %d: exit %d: %s", n, code, out)
			}
		}
		// Keep the question, scoped Submit command, Child and Visit intact.
		// The offline oracle supplies the simulated person's explicit reply.
	}
	if len(ins) > n && n >= 0 {
		var agents int
		for _, in := range ins {
			if in.Kind == wf.InstructionAgent {
				agents++
			}
		}
		if agents > n {
			return nil, fmt.Errorf("wf next %d handed out %d agent units", n, agents)
		}
	}
	kill := false
	for i, in := range ins {
		if in.Kind != wf.InstructionAgent {
			continue
		}
		if in.Name == "" || in.Brief == "" || in.Token != "" || in.Prompt != "" {
			return nil, fmt.Errorf("a paged unit carries a name and a brief, no token and no prompt: %+v", in)
		}
		if in.Output == "" {
			return nil, fmt.Errorf("wf next %s: missing allocated output", in.Name)
		}
		c.outputs[in.Name] = in.Output
		claim := regexp.MustCompile(`--claim\s+([a-f0-9]+)`).FindStringSubmatch(in.Brief)
		if len(claim) != 2 {
			return nil, fmt.Errorf("handout has no claim: %s", in.Brief)
		}
		c.claims[in.Name] = claim[1]
		fakeClaudeChild(c.t, c.coordEnv, in)
		args := []string{in.Name, "--harness", "offline", "--session", c.session, "--agent", "agent-" + in.Name}
		if out, code := c.run("dev", append([]string{"started"}, args...)...); code != 0 {
			return nil, fmt.Errorf("wf dev started %s: exit %d: %s", in.Name, code, out)
		}
		c.claimed = append(c.claimed, in.Name)
		c.running = append(c.running, in.Name)
		// --json: the full rendered prompt and every input value. A child is
		// shown one page naming the body file, and the Inputs block leaves out
		// the inputs a token consumed.
		raw, code := c.run("prompt", "--claim", c.claims[in.Name], "--json")
		if code != 0 {
			return nil, fmt.Errorf("wf prompt %s: exit %d: %s", in.Name, code, raw)
		}
		var fetch wf.PromptFetch
		if err := json.Unmarshal([]byte(raw), &fetch); err != nil {
			return nil, fmt.Errorf("wf prompt %s --json: %w", in.Name, err)
		}
		prompt := fetch.Prompt
		if !strings.Contains(prompt, "Write your result as JSON to this allocated output file: "+in.Output+"\n") {
			return nil, fmt.Errorf("wf prompt %s: completion instructions do not name allocated output %q", in.Name, in.Output)
		}
		ins[i].Prompt, ins[i].Inputs = prompt, fetch.Inputs
		ins[i].Token = in.Name
		c.models = append(c.models, in.Dispatch.Model)
		if !c.beat {
			c.beat = true
			if out, code := c.run("heartbeat", "active", in.Name); code != 0 {
				return nil, fmt.Errorf("wf heartbeat active %s: exit %d: %s", in.Name, code, out)
			}
		}
		kill = kill || (c.killAt != "" && strings.Contains(in.State, c.killAt))
	}
	if kill {
		return nil, errKilled
	}
	return ins, nil
}

// Next is the oracle's way to ask for work: it asks for as many units as its own cap leaves free and, when
// nothing is due (a detached effect is running), blocks in `wf next 0`, which hands out nothing
// and returns when the run has something for the coordinator.
func (c *pagedExecutor) Next(run wf.RunID, _ string) ([]wf.Instruction, error) {
	for range 12 {
		ins, err := c.HandOut(run, pagedCap-len(c.running))
		if err != nil || len(ins) > 0 {
			return ins, err
		}
		out, code := c.run("next", "0", "--timeout", "5s")
		if code == 7 {
			return c.HandOut(run, 0) // retrieve a stopped question with its gate scope for the simulated person
		}
		if code != 0 {
			return nil, fmt.Errorf("wf next 0: exit %d: %s", code, out)
		}
		if hasBlockedLine(out) {
			// next reports blocked only for a run held at a halt (nothing moves
			// it on without a human); a halt a Map or Sub settled prints no
			// blocked line, and the loop goes on handing out.
			return nil, nil // nothing to hand out: the oracle sees the blocked run
		}
	}
	return nil, nil
}

// blockedLine reports whether a blocking wf next output line is a blocked event.
func blockedLine(line string) bool { return strings.HasPrefix(line, "blocked ") }

func hasBlockedLine(out string) bool {
	return slices.ContainsFunc(strings.Split(out, "\n"), blockedLine)
}

func (c *pagedExecutor) settled(name string) {
	c.running = slices.DeleteFunc(c.running, func(n string) bool { return n == name })
}

func (c *pagedExecutor) Submit(_ wf.RunID, s wf.Submission) (wf.SubmitResult, error) {
	var res wf.SubmitResult
	file := c.outputs[s.Token]
	if file == "" {
		return res, fmt.Errorf("wf done %s: missing handed output allocation", s.Token)
	}
	if err := os.WriteFile(file, s.Output, 0o644); err != nil {
		return res, err
	}
	out, code := c.run("done", "--claim", c.claims[s.Token])
	if code != 0 {
		return res, fmt.Errorf("wf done %s: exit %d: %s", s.Token, code, out)
	}
	c.settled(s.Token)
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return res, fmt.Errorf("parsing wf done output: %w\n%s", err, out)
	}
	return res, nil
}

func (c *pagedExecutor) Fail(_ wf.RunID, name, reason string) (wf.SubmitResult, error) {
	var res wf.SubmitResult
	out, code := c.run("failed", "--claim", c.claims[name], "--reason", reason)
	if code != 0 {
		return res, fmt.Errorf("wf failed %s: exit %d: %s", name, code, out)
	}
	c.settled(name)
	return res, json.Unmarshal([]byte(out), &res)
}

func (c *pagedExecutor) Answer(_ wf.RunID, gate, value string) error {
	if out, code := c.run("answer", "--gate", gate, "--value", value); code != 0 {
		return fmt.Errorf("wf answer: exit %d: %s", code, out)
	}
	return nil
}

// AnswerVisit relays the offline table's simulated-person reply to exactly
// the offered gate instance and visit, just as its scoped Submit command does.
func (c *pagedExecutor) AnswerVisit(run wf.RunID, answer wf.GateAnswer) error {
	args := []string{"--run-id", string(run), "--gate", answer.Gate, "--value", answer.Value, "--child", answer.Child, "--visit", fmt.Sprint(answer.Visit)}
	if out, code := c.run("answer", args...); code != 0 {
		return fmt.Errorf("wf answer scoped: exit %d: %s", code, out)
	}
	return nil
}

func (c *pagedExecutor) Settle(_ wf.RunID, effect int64, applied bool) error {
	flag := "--not-applied"
	if applied {
		flag = "--applied"
	}
	if out, code := c.run("settle", "--effect", fmt.Sprint(effect), flag); code != 0 {
		return fmt.Errorf("wf settle: exit %d: %s", code, out)
	}
	return nil
}

func (c *pagedExecutor) SettleRun(wf.RunID, int64, wf.RunResult) error {
	return fmt.Errorf("settle with an exit code is not driven by the live eval")
}

func (c *pagedExecutor) Retry(_ wf.RunID, child string, stop bool) error {
	var args []string
	if stop {
		args = append(args, "--stop")
	}
	return c.retry(child, args)
}

func (c *pagedExecutor) ReleaseApproval(_ wf.RunID, child string, holdSeq int64) error {
	return c.retry(child, []string{"--approval-hold", strconv.FormatInt(holdSeq, 10)})
}

func (c *pagedExecutor) retry(child string, args []string) error {
	if child != "" {
		args = append(args, "--child", child)
	}
	if out, code := c.run("retry", args...); code != 0 {
		return fmt.Errorf("wf retry: exit %d: %s", code, out)
	}
	return nil
}

// Status reads `wf status --json`: nothing parses the human view.
func (c *pagedExecutor) Status(wf.RunID) (wf.RunStatus, error) {
	var st wf.RunStatus
	out, code := c.run("status", "--json")
	if code != 0 {
		return st, fmt.Errorf("wf status --json: exit %d: %s", code, out)
	}
	return st, json.Unmarshal([]byte(out), &st)
}

var _ wf.Executor = (*pagedExecutor)(nil)

// offlineEnv is the oracle's environment on prepared run p. A wait passes
// real time: Advance returns once the run moved (its journal grew or a
// detached effect wrote its result), or after a second.
func offlineEnv(p preparedRun) oracle.Env {
	return oracle.Env{
		Dir: p.dir,
		RunBd: func(args ...string) ([]byte, error) {
			cmd := exec.Command("bd", args...)
			cmd.Dir = p.dir
			return cmd.Output()
		},
		Advance: func() {
			before := runActivity(p)
			deadline := time.Now().Add(time.Second)
			for runActivity(p) == before && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
		},
	}
}

// runActivity is a cheap fingerprint of run p's progress: the journal's size
// and the number of files under its effects directory.
func runActivity(p preparedRun) string {
	dir := filepath.Join(p.stateDir, "runs", p.run)
	var size int64
	if fi, err := os.Stat(filepath.Join(dir, "journal.jsonl")); err == nil {
		size = fi.Size()
	}
	effects, _ := os.ReadDir(filepath.Join(dir, "effects"))
	return fmt.Sprint(size, len(effects))
}

// plainRun is one prepared tinycalc run driven to its end through the binary
// by one coordinator session, coord-1: made once per test binary under the
// shared root, and only read by the tests that share it.
type plainRun struct {
	p       preparedRun
	x       *pagedExecutor
	st      wf.RunStatus
	start   wf.RunStartedData // run_started as prepare journaled it
	err     error
	bin     string
	prepped bool // prepare's install check passed: no workspace binary
}

var (
	plainOnce sync.Once
	plain     *plainRun
)

func sharedPlainRun(t *testing.T) *plainRun {
	t.Helper()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	bin, root := setup(t)
	plainOnce.Do(func() {
		base, err := os.MkdirTemp(sharedRoot, "plain-")
		if err != nil {
			t.Fatal(err)
		}
		r := &plainRun{bin: bin}
		r.p = prepareIn(t, base, bin, root)
		records, err := wf.ReadJournal(r.p.stateDir, wf.RunID(r.p.run))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(records[0].Data, &r.start); err != nil {
			t.Fatal(err)
		}
		_, statErr := os.Stat(filepath.Join(r.p.dir, ".superpowers/bin/super"))
		r.prepped = os.IsNotExist(statErr)
		r.x = newPaged(t, r.p, "coord-1")
		r.st, r.err = oracle.TinyCalc(tinycalc.Expectation).Drive(r.x, wf.RunID(r.p.run), offlineEnv(r.p))
		plain = r
	})
	if plain == nil {
		t.Fatal("the shared plain run did not complete")
	}
	return plain
}

func TestCLITierOfflineRun(t *testing.T) {
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	t.Parallel()
	r := sharedPlainRun(t)
	p, x, st := r.p, r.x, r.st
	if r.err != nil {
		t.Fatalf("driving the run through the binary (%d processes): %v", x.calls, r.err)
	}
	if st.Terminal != tinycalc.Expectation.Terminal {
		t.Errorf("terminal = %q, want %q", st.Terminal, tinycalc.Expectation.Terminal)
	}
	// status --json lists every unit the run materialised, each done and
	// claimed by the one session that drove it.
	if len(st.Units) == 0 {
		t.Fatal("status --json lists no units")
	}
	if len(st.Units) < len(x.claimed) {
		t.Errorf("status --json lists %d units, the coordinator claimed %d", len(st.Units), len(x.claimed))
	}
	for _, u := range st.Units {
		if u.State != "done" {
			t.Errorf("unit %s is %q after the run ended, want done", u.Name, u.State)
		}
		if u.Session != "" && u.Session != "coord-1" {
			t.Errorf("unit %s is claimed by session %q, want coord-1", u.Name, u.Session)
		}
	}
	res, err := live.Verify(p.dir, p.stateDir, wf.RunID(p.run))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Failed {
		t.Errorf("verify %s: %s", f.Check, f.Detail)
	}
	if len(x.models) == 0 {
		t.Fatal("no agent instruction was issued")
	}
	for i, m := range x.models {
		if !slices.Contains(downgraded, m) {
			t.Errorf("agent instruction %d carries model %q, want one of %v", i, m, downgraded)
		}
	}
	t.Logf("%d processes, %d units claimed", x.calls, len(x.claimed))
}

// claimedLive is whether a unit state (UnitStatus.State) holds a running agent.
func claimedLive(state string) bool {
	return slices.Contains([]string{"started", "running", "stalled"}, state)
}

// TestKillAndResumeScenarioOffline is the offline twin of live.KillAndResume:
// the same steps with the oracle standing in for the subagents.
func TestKillAndResumeScenarioOffline(t *testing.T) {
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	t.Parallel()
	sc := live.KillAndResume
	if sc.KillAt == "" || len(sc.Steps) == 0 || sc.Name != "kill-and-resume" {
		t.Fatalf("scenario %+v lacks a kill point or steps", sc)
	}
	bin, root := setup(t)
	p := prepare(t, bin, root)
	table := oracle.TinyCalc(tinycalc.Expectation)
	// Step 1 and 2: drive until roast units are claimed, then the coordinator dies.
	first := newPaged(t, p, "coord-1")
	first.killAt = sc.KillAt
	if _, err := table.Drive(first, wf.RunID(p.run), offlineEnv(p)); !errors.Is(err, errKilled) {
		t.Fatalf("the first coordinator was not killed at %s: %v", sc.KillAt, err)
	}
	orphans := 0
	st, err := first.Status("")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range st.Units {
		if u.Session == "coord-1" && claimedLive(u.State) {
			orphans++
		}
	}
	if orphans == 0 {
		t.Fatalf("the killed coordinator left no live claimed unit: %+v", st.Units)
	}
	// Step 3: a fresh session knows only the state dir; the bootstrap names the
	// run and its loop, and nothing of the dead session.
	out, errOut, code := execBin(t, p.super, "next", "--state-dir", p.stateDir, "--assets", p.assets)
	if code != 0 {
		t.Fatalf("bootstrap: exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "You are the coordinator of workflow run "+p.run) || !strings.Contains(out, " wf next --state-dir ") || strings.Contains(out, "--wait") {
		t.Fatalf("the bootstrap does not name the run and its next loop:\n%s", out)
	}
	if strings.Contains(out, "coord-1") {
		t.Errorf("the bootstrap names the dead session; its own next clears it:\n%s", out)
	}
	// Step 4: the orphans' children fetched their prompts moments ago, so they
	// still show life within their stall threshold and a new session's next
	// would not offer them again yet. The offline twin clears the dead session
	// at once with the manual override instead of waiting out the threshold.
	fresh := newPaged(t, p, "coord-2")
	if out, code := fresh.run("heartbeat", "died", "--session", "coord-1"); code != 0 {
		t.Fatalf("wf heartbeat died --session coord-1: exit %d: %s", code, out)
	}
	st, err = fresh.Status("")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range st.Units {
		if u.Session == "coord-1" && claimedLive(u.State) {
			t.Errorf("unit %s is still %q under the dead session", u.Name, u.State)
		}
	}
	// Step 5 and 6: the fresh coordinator finishes the run, and it verifies.
	st, err = table.Drive(fresh, wf.RunID(p.run), offlineEnv(p))
	if err != nil {
		t.Fatalf("the resumed coordinator did not finish the run: %v", err)
	}
	if st.Terminal != tinycalc.Expectation.Terminal {
		t.Errorf("terminal = %q, want %q", st.Terminal, tinycalc.Expectation.Terminal)
	}
	res, err := live.Verify(p.dir, p.stateDir, wf.RunID(p.run))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Failed {
		t.Errorf("verify %s: %s", f.Check, f.Detail)
	}
	if prompt := mustPrompt(t)(live.ResumePrompt(p.super, p.stateDir, p.assets)); !strings.Contains(prompt, sink.Argv{p.super, "next", "--state-dir", p.stateDir, "--assets", p.assets}.Line()) || strings.Contains(prompt, p.run) {
		t.Errorf("the resume prompt must name the bootstrap and not the run id: %q", prompt)
	}
}

// snapshot lists every file under roots with a hash of its content, so a
// canary that was written, created in or deleted from shows as a difference.
func snapshot(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				out[path] = "dir"
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path] = fmt.Sprintf("%x", sha256.Sum256(raw))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// TestLiveRunTouchesOnlyPrintedDirs drives a whole run through the binary from
// a coordinator environment that holds a session id, a GIT_DIR and a HOME and
// XDG_STATE_HOME of the user: none of them may be read or written by the run.
func TestLiveRunTouchesOnlyPrintedDirs(t *testing.T) {
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	t.Parallel()
	bin, root := setup(t)
	canary := t.TempDir()
	canaryGit := filepath.Join(canary, "repo", ".git")
	canaryHome, canaryState := filepath.Join(canary, "home"), filepath.Join(canary, "state")
	for _, d := range []string{canaryHome, canaryState} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := exec.Command("git", "init", "-q", filepath.Join(canary, "repo")).Run(); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, canary)
	// The coordinator's environment, on the processes it starts (prepare and the
	// calls of the executor) but not on the oracle, which stands in for the
	// subagents and runs git in this process.
	// The coordinator's Claude Code records live outside the canaries: the
	// engine reads a child's kickoff there (coordinator protocol J2).
	coordEnv := []string{"CLAUDE_CODE_SESSION_ID=fake", "CLAUDE_CONFIG_DIR=" + t.TempDir(), "GIT_DIR=" + canaryGit, "HOME=" + canaryHome, "XDG_STATE_HOME=" + canaryState}

	p := prepareEnv(t, t.TempDir(), bin, root, coordEnv)
	x := newPaged(t, p, "coord-1")
	st, err := oracle.TinyCalc(tinycalc.Expectation).Drive(x, wf.RunID(p.run), offlineEnv(p))
	if err != nil {
		t.Fatalf("driving the run: %v", err)
	}
	if st.Terminal != tinycalc.Expectation.Terminal {
		t.Errorf("terminal = %q, want %q", st.Terminal, tinycalc.Expectation.Terminal)
	}
	// The coordinator runs the printed verify line from its own environment
	// too: verify must read the run's repo and tracker, never the canaries.
	var vout, verr bytes.Buffer
	vcmd := coordCmd(exec.Command(bin, "eval", "tinycalc", "verify", "--dir", p.dir, "--run", p.run, "--state-dir", p.stateDir), coordEnv)
	vcmd.Stdout, vcmd.Stderr = &vout, &verr
	if err := vcmd.Run(); err != nil {
		t.Errorf("eval tinycalc verify from the coordinator's environment: %v\n%s%s", err, vout.String(), verr.String())
	}
	after := snapshot(t, canary)
	if !reflect.DeepEqual(before, after) {
		for k, v := range after {
			if before[k] != v {
				t.Errorf("canary %s changed: %q -> %q", k, before[k], v)
			}
		}
		for k := range before {
			if _, ok := after[k]; !ok {
				t.Errorf("canary %s was removed", k)
			}
		}
	}
	// The sidecar is what carries the environment to the coordinator's calls.
	raw, err := os.ReadFile(filepath.Join(p.stateDir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "-CLAUDE_CODE_SESSION_ID\n") || !strings.Contains(string(raw), "HOME="+filepath.Join(live.EnvRoot(p.stateDir), "home")+"\n") {
		t.Errorf("the state dir env file does not scrub the session and pin HOME:\n%s", raw)
	}
}

func TestSetupBuildsBinariesBeforeIsolation(t *testing.T) {
	setup(t)
	mu.Lock()
	defer mu.Unlock()
	b := built["super"]
	if b == nil {
		t.Fatal("setup did not build super")
	}
	if b.path == "" || b.err != nil {
		t.Errorf("built[super] = path %q, err %v; want a path and no error", b.path, b.err)
	}
}

func TestBlockedLine(t *testing.T) {
	if !blockedLine("blocked Build effect 3 settled as not applied") || blockedLine("done Build") {
		t.Fatal("blockedLine must match a blocked event line and no other")
	}
	if !hasBlockedLine("done A\nblocked Build") || hasBlockedLine("done A\nfailed B") {
		t.Fatal("hasBlockedLine must find a blocked line among others")
	}
}

// fakeWf is a stand-in for ./super: `wf next --json` prints [] on its first
// call and one non-agent instruction after; the blocking `wf next` (with its
// --timeout) prints waitOut.
func fakeWf(t *testing.T, waitOut string) *pagedExecutor {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"case \"$2 $4\" in\n" +
		"'next --timeout') echo '" + waitOut + "' ;;\n" +
		"next*) if [ -e \"" + dir + "/seen\" ]; then echo '[{\"Kind\":\"manual verification\"}]'; else : > \"" + dir + "/seen\"; echo '[]'; fi ;;\n" +
		"esac\n"
	bin := filepath.Join(dir, "super")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &pagedExecutor{t: t, bin: bin, stateDir: dir, session: "s"}
}

// next reports blocked only for a held run: a wait with no blocked
// line (an absorbed Map child halt prints none) keeps the loop handing out,
// while a blocked line stops it with nothing.
func TestPagedNextGoesOnPastAbsorbedHalt(t *testing.T) {
	ins, err := fakeWf(t, "nothing yet: run next again").Next("r", "")
	if err != nil || len(ins) != 1 {
		t.Fatalf("Next = %+v, %v; want the loop to go on and hand out the next instruction", ins, err)
	}
	ins, err = fakeWf(t, "blocked Build effect 3 settled as not applied").Next("r", "")
	if err != nil || len(ins) != 0 {
		t.Fatalf("Next = %+v, %v; want nothing for a held run", ins, err)
	}
}

// fakeClaudeChild writes, for a coordinator environment that names a Claude
// Code session, the transcript a real subagent started with in's brief
// would leave: the session's own transcript and the child's kickoff. The
// engine accepts a child's verbs only when the harness's records show such a
// child (coordinator protocol J2).
func fakeClaudeChild(t *testing.T, coordEnv []string, in wf.Instruction) {
	t.Helper()
	var session, cfg string
	for _, kv := range coordEnv {
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CODE_SESSION_ID="); ok {
			session = v
		}
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok {
			cfg = v
		}
	}
	if session == "" || cfg == "" {
		return
	}
	project := filepath.Join(cfg, "projects", "-run")
	sub := filepath.Join(project, session, "subagents")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, session+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kick, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": in.Brief}})
	name := strings.NewReplacer("/", "-", "#", "-").Replace(in.Name)
	if err := os.WriteFile(filepath.Join(sub, "agent-"+name+".jsonl"), append(kick, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Prompts are shell commands: quoting must preserve asset paths literally.
// mustPrompt is a prompt builder's result, failing the test on a refusal.
func mustPrompt(t *testing.T) func(string, error) string {
	return func(p string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
}

func TestPromptAssetPathsSurviveShell(t *testing.T) {
	t.Setenv("USER", "expanded-user")
	root := filepath.Join(t.TempDir(), "assets $USER $(printf substituted) `printf substituted` 'quoted'")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	filled := mustPrompt(t)(live.FillPrompt("run-1", "/state", "workflow", root))
	for _, tc := range []struct {
		name, prompt, before, after, prefix string
	}{
		{"loop", filled, "Loop: run ", " and do", ""},
		{"gate", filled, "answer command, with ", " as usual", "workflow " + live.AnswerLine() + " "},
		{"resume", mustPrompt(t)(live.ResumePrompt("workflow", "/state", root)), "Run ", " and follow", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tail, ok := strings.Cut(tc.prompt, tc.before)
			if !ok {
				t.Fatalf("missing command start in %q", tc.prompt)
			}
			span, _, ok := strings.Cut(tail, tc.after)
			if !ok {
				t.Fatalf("missing command end in %q", tc.prompt)
			}
			// The command is a code span; read it back as Markdown does.
			command, err := hostile.ReadInline(span)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", "workflow() { printf '%s\\0' \"$@\"; }; "+tc.prefix+command)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("command: %v: %s", err, out)
			}
			args := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
			i := slices.Index(args, "--assets")
			if i < 0 || i+2 != len(args) || args[i+1] != root {
				t.Fatalf("asset argv = %q, want final --assets %q", args, root)
			}
		})
	}
}

func TestCoordinatorPromptsDistinguishPersonRequestsFromFindings(t *testing.T) {
	for name, prompt := range map[string]string{
		"fresh":  mustPrompt(t)(live.FillPrompt("run-1", "/state", "super", "/assets")),
		"resume": mustPrompt(t)(live.ResumePrompt("super", "/state", "/assets")),
	} {
		t.Run(name, func(t *testing.T) {
			for _, want := range []string{
				"only when `wf next` explicitly requires a person",
				"a person gate, manual verification, or a halt that asks whether to retry or stop",
				"tradeoff", "needs a decision", "open question", "start any offered children",
			} {
				if !strings.Contains(prompt, want) {
					t.Errorf("prompt lacks %q", want)
				}
			}
		})
	}
}

func TestCoordinatorCardAfterCompaction(t *testing.T) {
	card, err := os.ReadFile("../../../skills/super-code/coordinator-card.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Pause for a person only when `wf next` explicitly requires one",
		"a person gate, manual verification, or a halt that asks whether to retry or stop",
		"Relay the request and any choices, and wait for the person's reply even in an unattended run.",
		"Keep driving and start any offered children.",
		"## Legacy coordinator loop\n\n- While a coordinator Workflow runs",
		"In an unattended run, if `wf next` has no request for a person and ordinary ambiguity remains",
	} {
		if !strings.Contains(string(card), want) {
			t.Errorf("re-injected card lacks %q", want)
		}
	}
}

func TestFillPromptReservedGateRelaysPersonChoice(t *testing.T) {
	prompt := mustPrompt(t)(live.FillPrompt("run-1", "/state", "super", "/assets"))
	for _, want := range []string{
		"When `wf next` prints the `finish/Menu` person gate, ask the person and wait for their reply.",
		"Relay only the answer they chose",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	for _, bad := range []string{"stand in for the human", "--value keep", "answer what it asks", "interactive terminal"} {
		if strings.Contains(prompt, bad) {
			t.Errorf("prompt grants obsolete permission: %q", bad)
		}
	}
}

func TestPagedStoppedQuestionPreservesScopedPersonReply(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "workflow")
	instruction := wf.Instruction{Run: "r", State: "finish/Menu", Kind: wf.InstructionStopped, Question: "Keep or discard?", Answers: []string{"keep", "discard"}, Child: "Finish#2", Visit: 3, Submit: "workflow answer --gate finish/Menu --child Finish#2 --visit 3 --value <value>"}
	data, err := json.Marshal([]wf.Instruction{instruction})
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$2\" in\nnext) cat <<'QUESTION'\n" + string(data) + "\nQUESTION\nexit 7;;\nanswer) printf '%s\\n' \"$@\" > \"$0.args\";;\nesac\n"
	if err = os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := &pagedExecutor{t: t, bin: bin, stateDir: t.TempDir(), assets: "/assets"}
	got, err := c.HandOut("r", 4)
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], instruction) {
		t.Fatalf("instructions %+v: %v", got, err)
	}
	if err = c.AnswerVisit("r", wf.GateAnswer{Gate: got[0].State, Child: got[0].Child, Visit: got[0].Visit, Value: "keep"}); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(bin + ".args")
	if err != nil {
		t.Fatal(err)
	}
	want := "wf\nanswer\n--run-id\nr\n--gate\nfinish/Menu\n--value\nkeep\n--child\nFinish#2\n--visit\n3\n--state-dir\n" + c.stateDir + "\n--assets\n/assets\n"
	if string(args) != want {
		t.Fatalf("answer lost scope: %s", args)
	}
}
