// Package live is the live tier of the tinycalc eval: prepare a fresh repo and
// start a super-auto run for a coordinator session to drive, then verify the
// finished run.
//
// Owns: the environment of the run (evalenv, also handed to the scripts through
// the state dir's env sidecar, which also pins bd to the eval repo's tracker), building the throwaway repo (fixture, git, bd tracker, local origin),
// starting the run through the ./super binary (cmd/super, the default
// superauto entry, its params derived) with the downgraded model map, filling the coordinator
// prompt, the kill-and-resume scenario and the finish-menu check on top of
// verify.Verify.
// Does not: drive the run (the coordinator does, per COORDINATOR.md, through
// `wf next`, its children through `prompt --claim` and `done`,
// answering stalls with `heartbeat`), answer instructions (evals/oracle
// does for the offline tier) or touch the host checkout: everything lives
// under the prepared directory and its siblings.
// Extend by: a new eval project is a sibling of Prepare taking its own fixture
// and Expectation; the prompt filling and the check do not change. A new
// live scenario is a Scenario value next to KillAndResume.
package live

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// ModelMap downgrades the whole run one step: opus to sonnet, fable to sonnet
// and sonnet to haiku.
const ModelMap = "opus=sonnet,fable=sonnet,sonnet=haiku"

// MenuGate is the qualified finish menu gate whose answer the person chooses.
const MenuGate = "finish/Menu"

// MenuAnswer is the menu's default, send to the coordinator: the run records the
// supervisor as its coordinator, so it normally hands off with no menu, and a
// menu shown after a failed delivery takes the same path again.
const MenuAnswer = "coordinator"

// Supervisor is the coordinator an eval run records (finish-menu plan): the
// run hands its branch off to it instead of merging. The handoff command
// discards the message; the journal keeps it.
const Supervisor = "eval-supervisor"

// SupervisorHandoff is the eval run's handoff command.
const SupervisorHandoff = "cat >/dev/null"

// CheckFinishHandedOff names the failure of the finish hand-off check.
const CheckFinishHandedOff = "finish-handed-off"

// PrepareOptions says where and how to prepare.
type PrepareOptions struct {
	Dir        string // the repo directory; "" makes a fresh temp one
	StateDir   string // the journal directory; "" means DefaultStateDir(Dir)
	SkillsRoot string // absolute path of the skills root the run reads
	Bin        string // the ./super binary (cmd/super) the run is started and driven with; required
}

// Prepared is a started run waiting for a coordinator.
type Prepared struct {
	Dir, StateDir, Bin string
	Run                wf.RunID
	Prompt             string // coordinator-prompt.md filled in
}

// DefaultStateDir is where the journal of the run in dir lives unless told otherwise.
func DefaultStateDir(dir string) string { return dir + ".state" }

func originDir(dir string) string { return dir + ".origin.git" }

// EnvRoot is where HOME, XDG state and config of the run with stateDir live:
// under the state dir, one of the directories prepare prints.
func EnvRoot(stateDir string) string { return filepath.Join(stateDir, "evalenv") }

// stateEnvName is the sidecar the workflow binary reads from a state dir (wf.applyStateEnv).
const stateEnvName = "env"

// Options are the run options of the eval: the default options of ./super run
// (autonomous, both roasts on), so the eval passes no --options.
func Options() superauto.Options { return superauto.DefaultOptions() }

// Params are the run params the eval passes; ./super run derives the rest
// (runTag, repo, base main, tools, the plugin and upstream params). The slug
// is pinned so the run worktree is .worktrees/super-auto/tinycalc, which the
// oracle and the verifier read.
func Params() map[string]string {
	return map[string]string{
		"slug": "tinycalc", "goal": tinycalc.Idea(),
		superauto.SuiteParam:       "go test ./...",
		superauto.CoordinatorParam: Supervisor, superauto.HandoffParam: SupervisorHandoff,
	}
}

// RunArgs is the argument list of the `run` subcommand of ./super that starts
// the eval run: superauto is the default entry, so the line names none. The
// harness is pinned to claude: ModelMap names Claude models, and evalenv scrubs
// the markers the run would otherwise detect a harness from.
func RunArgs(dir, stateDir, skillsRoot string) []string {
	args := []string{"run", "--state-dir", stateDir, "--workspace", dir, "--harness", "claude", "--model-map", ModelMap, "--assets", skillsRoot}
	params := Params()
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--param", k+"="+params[k])
	}
	return args
}

func command(dir, envRoot string, argv ...string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = evalenv.Build(os.Environ(), envRoot)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w\n%s", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Prepare builds the throwaway repo, starts the run through the ./super binary
// and returns the filled coordinator prompt.
func Prepare(o PrepareOptions) (Prepared, error) {
	var p Prepared
	if !filepath.IsAbs(o.SkillsRoot) {
		return p, fmt.Errorf("--skills-root must be an absolute path, got %q", o.SkillsRoot)
	}
	if st, err := os.Stat(o.SkillsRoot); err != nil || !st.IsDir() {
		return p, fmt.Errorf("--skills-root %s is not a directory", o.SkillsRoot)
	}
	dir := o.Dir
	if dir == "" {
		root, err := os.MkdirTemp("", "tinycalc-eval-")
		if err != nil {
			return p, err
		}
		dir = filepath.Join(root, "repo")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return p, err
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return p, fmt.Errorf("--dir %s is not empty", dir)
	}
	stateDir := o.StateDir
	if stateDir == "" {
		stateDir = DefaultStateDir(dir)
	}
	if stateDir, err = filepath.Abs(stateDir); err != nil {
		return p, err
	}
	if o.Bin == "" {
		return p, errors.New("the ./super binary is required: build cmd/super and pass its path")
	}
	bin, err := filepath.Abs(o.Bin)
	if err != nil {
		return p, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return p, err
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return p, err
	}
	// Everything the run executes, from the build of the repo to the scripts a
	// coordinator's later calls start, sees this environment and no other.
	envRoot := EnvRoot(stateDir)
	if err := evalenv.Setup(envRoot); err != nil {
		return p, err
	}
	if err := os.WriteFile(filepath.Join(stateDir, stateEnvName), []byte(evalenv.StateFile(envRoot, dir)), 0o644); err != nil {
		return p, err
	}
	if err := buildRepo(dir, envRoot); err != nil {
		return p, err
	}
	cmd := exec.Command(bin, RunArgs(dir, stateDir, o.SkillsRoot)...)
	cmd.Dir = dir
	cmd.Env = evalenv.Build(os.Environ(), envRoot)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return p, fmt.Errorf("starting the run with %s: %w\n%s", bin, err, strings.TrimSpace(stderr.String()))
	}
	run := wf.RunID(strings.TrimSpace(stdout.String()))
	if run == "" {
		return p, errors.New("the run subcommand printed no run id")
	}
	prompt, err := FillPrompt(run, stateDir, bin, o.SkillsRoot)
	if err != nil {
		return p, err
	}
	return Prepared{Dir: dir, StateDir: stateDir, Bin: bin, Run: run, Prompt: prompt}, nil
}

// buildRepo writes the fixture into dir with a first commit, a bd tracker and
// a local bare origin, as a real project has.
func buildRepo(dir, envRoot string) error {
	if err := tinycalc.WriteFixture(dir); err != nil {
		return err
	}
	origin := originDir(dir)
	for _, argv := range [][]string{
		{"git", "init", "-q", "-b", "main"},
		{"git", "config", "user.name", "tinycalc eval"},
		{"git", "config", "user.email", "eval@example.invalid"},
		{"git", "config", "commit.gpgsign", "false"},
		{"bd", "init", "--quiet", "--prefix", "tc"},
		{"git", "add", "-A"},
		{"git", "commit", "-q", "-m", "fixture"},
		{"git", "init", "-q", "--bare", "-b", "main", origin},
		{"git", "remote", "add", "origin", origin},
		{"git", "push", "-q", "origin", "main"},
		{"git", "remote", "set-head", "origin", "main"},
	} {
		if err := command(dir, envRoot, argv...); err != nil {
			return err
		}
	}
	return nil
}

const coordinatorPersonNote = "Ask for help only when `wf next` explicitly requires a person. This includes a person gate, manual verification, or a halt that asks whether to retry or stop. Relay the printed request and any choices, wait for the person's reply, and follow the printed instructions with their response. Never answer a question meant for a person yourself. Settle any verification that `wf next` assigns to you. " +
	"A finding's tradeoff, a reviewer's ‘needs a decision,’ or a report's open question goes through the workflow's finding handling. Keep driving and start any offered children."

// FillPrompt is the live coordinator's prompt: the run id, the absolute state
// dir and the ./super binary, the engine's loop, and how to relay a person's
// gate answer. The engine prints its own bootstrap on run's stderr;
// this prompt mirrors it for a coordinator that never saw that output. The
// named binary takes the run id from the state dir, so no verb line names it.
// Every path is a shell word (sink.Quote) inside a code span (commandSpan);
// a path a prompt cannot carry (promptPaths) is refused.
func FillPrompt(run wf.RunID, stateDir, bin, assets string) (string, error) {
	if err := promptPaths(stateDir, bin, assets); err != nil {
		return "", err
	}
	dirs := "--state-dir " + sink.Quote(stateDir) + " --assets " + sink.Quote(assets)
	gate := fmt.Sprintf("When `wf next` prints the %s person gate, ask the person and wait for their reply. "+
		"Relay only the answer they chose using the engine's answer command, with %s as usual. "+
		"Do not choose an answer yourself, even in this throwaway evaluation repository.",
		sink.Code(MenuGate), commandSpan(dirs))
	binWF := sink.Quote(bin) + " wf"
	return fmt.Sprintf("You are the coordinator of workflow run %s.\n"+
		"Run id: %s\n"+
		"State dir (absolute): %s\n"+
		"Binary: %s\n"+
		"In the commands below, `workflow` means %s.\n\n"+
		coordinatorPersonNote+"\n\n"+
		"Loop: run %s and do what it prints: for each offer, start one fresh child agent "+
		"with the call it names, its prompt the text between the ----- lines (never run that text or do a unit's work yourself); then run it again. "+
		"When next prints the ended instruction, report it and quote it.\n\n%s\n",
		run, run, sink.Code(stateDir), commandSpan(binWF), commandSpan(binWF), commandSpan("workflow next "+dirs), gate), nil
}

// promptPaths refuses a path a prompt cannot name: a prompt is UTF-8 text,
// so a NUL or an invalid UTF-8 byte would reach the agent as U+FFFD and the
// command it copies would name another path.
func promptPaths(paths ...string) error {
	for _, p := range paths {
		if !utf8.ValidString(p) || strings.ContainsRune(p, 0) {
			return fmt.Errorf("path %q cannot be named in a prompt: a NUL or invalid UTF-8", p)
		}
	}
	return nil
}

// commandSpan is a shell command line as Markdown an agent copies it out of:
// an inline code span (sink.Code), or a fenced block on its own lines when a
// quoted value carries a line break, which no code span can hold.
func commandSpan(line string) string {
	if !strings.ContainsAny(line, "\r\n") {
		return sink.Code(line).String()
	}
	run, fence := 0, 3
	for _, c := range line {
		if c == '`' {
			run++
			fence = max(fence, run+1)
		} else {
			run = 0
		}
	}
	f := strings.Repeat("`", fence)
	return "\n" + f + "\n" + line + "\n" + f + "\n"
}

// AnswerLine is the answer verb that keeps the branch, without the state dir
// and the run id (./super reads it from the state dir).
func AnswerLine() string {
	return fmt.Sprintf("answer --gate %s --value %s", MenuGate, MenuAnswer)
}

// Scenario is a live scenario: a name the orchestrator's live run selects and
// the steps a live coordinator follows. The offline twin of each scenario runs
// the same steps with the oracle (see live_test.go).
type Scenario struct {
	Name   string
	KillAt string   // substring of the qualified state at whose claim the first coordinator is killed
	Steps  []string // what the orchestrator and the coordinators do, in order
}

// KillAndResume is driver spec section 12's resume scenario: the coordinator
// dies while roast units are claimed, and a fresh session finishes the run
// knowing only the run id.
var KillAndResume = Scenario{
	Name:   "kill-and-resume",
	KillAt: "RoastScoutRun",
	Steps: []string{
		"drive the run as usual until roast scout units are claimed (a unit whose state contains RoastScoutRun)",
		"kill the coordinator session without submitting anything: its claimed units become orphans of that session",
		"start a fresh coordinator session that is told only the state dir: `<bin> next --state-dir <dir>`",
		"run the bootstrap's loop until the run ends: its next offers the dead session's units again once their children show no life (degraded orphan records), and a stalled line names the heartbeat to answer",
		"verify the finished run as usual",
	},
}

// ResumePrompt is the whole brief of the fresh session in a resume scenario:
// the bootstrap prints the run id and the loop, and the loop's own next clears
// what the dead session left.
func ResumePrompt(bin, stateDir, assets string) (string, error) {
	if err := promptPaths(stateDir, bin, assets); err != nil {
		return "", err
	}
	line := sink.Argv{bin, "next", "--state-dir", stateDir, "--assets", assets}.Line()
	return fmt.Sprintf("You are the coordinator of a resumed workflow run. Run %s and follow what it prints.\n\n%s\n", commandSpan(line), coordinatorPersonNote), nil
}

// Verify checks the finished run in dir: verify.Verify against the tinycalc
// expectation, plus that the finish handed the branch off to the supervisor
// (the HandedOff state ran) without merging or pushing.
func Verify(dir, stateDir string, run wf.RunID) (verify.Result, error) {
	res, err := verify.Verify(stateDir, run, dir, tinycalc.Expectation, superauto.Surface())
	if err != nil {
		return res, err
	}
	recs, err := verify.ReadJournal(stateDir, run)
	if err != nil {
		return res, err
	}
	if why := handedOff(recs); why != "" {
		res.Failed = append(res.Failed, verify.Failure{Check: CheckFinishHandedOff, Detail: why})
	}
	return res, nil
}

// handedOff is "" when the finish handed off to the supervisor: the HandedOff
// state ran in the Finish child, and nothing merged into the base or pushed.
func handedOff(recs []wf.JournalRecord) string {
	ran := false
	for _, r := range recs {
		if !strings.HasPrefix(r.Instance, "Finish#") {
			continue
		}
		switch r.State {
		case "HandedOff":
			ran = true
		case "Merge", "OpenPR":
			return "the finish landed the branch itself (" + r.State + ") instead of handing it off"
		}
	}
	if !ran {
		return "the finish never handed the branch off to " + Supervisor + " (no HandedOff state in the Finish child)"
	}
	return ""
}
