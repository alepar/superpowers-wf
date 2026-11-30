package superauto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// refusedSubmissions is how many refused submissions spend one agent attempt:
// one, since a refused done spends it (C5). A scripted fixture that spends an
// attempt on a refused output submits it this many times.
const refusedSubmissions = 1

// exhaust scripts what spends a budget-attempt agent state: every output is
// refused, each attempt takes refusedSubmissions submissions, and the spent
// budget takes the state's exhausted edge (C3: no delegated attempt, in any
// run mode).
func exhaust(budget int, s wftest.Step) []wftest.Step {
	var out []wftest.Step
	for range budget * refusedSubmissions {
		out = append(out, s)
	}
	return out
}

// script flattens steps and step slices into one script.
func script(parts ...any) []wftest.Step {
	var out []wftest.Step
	for _, p := range parts {
		switch v := p.(type) {
		case wftest.Step:
			out = append(out, v)
		case []wftest.Step:
			out = append(out, v...)
		default:
			panic("script: want a wftest.Step or []wftest.Step")
		}
	}
	return out
}

// harness is the status tests' engine harness (ported from the engine's
// wf/engine_helpers_test.go): NewEngine over MemJournal, a registry holding one
// runtime and a fixed clock.
type harness struct {
	t   *testing.T
	j   wf.Journal
	reg *wf.Adapters
	e   wf.Executor
	now time.Time
}

// newHarness builds NewEngine over MemJournal, a registry holding rt, and a fixed clock.
func newHarness(t *testing.T, d *wf.Def, assetsRoot string, rt wf.AdapterRuntime) *harness {
	t.Helper()
	h := &harness{t: t, j: wf.MemJournal(), reg: wf.NewAdapters(), now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
	if rt != nil {
		if err := h.reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	// A run directory, as every real run has: allocated artifacts (the
	// implementer's evidence) live under its records.
	runDir := t.TempDir()
	workspace, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	h.e = wf.NewEngine(h.j, h.reg, wf.EngineOptions{Workspace: workspace, Assets: assetsRoot, Clock: func() time.Time { return h.now }, Defs: []*wf.Def{d}, RunDir: func(wf.RunID) string { return runDir }})
	return h
}

func (h *harness) run(d *wf.Def, params map[string]string) wf.RunID {
	h.t.Helper()
	id, err := h.e.Run(d, params, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) next(run wf.RunID) []wf.Instruction {
	h.t.Helper()
	ins, err := h.e.Next(run, "")
	if err != nil {
		h.t.Fatal(err)
	}
	return ins
}

func (h *harness) status(run wf.RunID) wf.RunStatus {
	h.t.Helper()
	st, err := h.e.Status(run)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

const guardRepoRoot = "../.."

func guardFiles(t *testing.T, root string, dirs []string, fn func(rel string, lines []string)) {
	t.Helper()
	for _, top := range dirs {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				if d.Name() == ".engine" || d.Name() == "node_modules" || d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			var lines []string
			sc := bufio.NewScanner(strings.NewReader(string(b)))
			sc.Buffer(make([]byte, 1<<20), 1<<26)
			for sc.Scan() {
				lines = append(lines, sc.Text())
			}
			fn(filepath.ToSlash(rel), lines)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}
}

func guardPlant(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func gitRepo(t *testing.T, branch string) string {
	t.Helper()
	return preflightReadyRepo(t, branch)
}

func registration(t *testing.T, name string) wf.Registration {
	t.Helper()
	for _, r := range Registrations() {
		if r.Def.Name() == name {
			return r
		}
	}
	t.Fatalf("no registration %s", name)
	return wf.Registration{}
}

func derive(t *testing.T, ws string, entry string, params ...string) (map[string]string, int, string) {
	t.Helper()
	isolate(t)
	state := t.TempDir()
	cfg := wf.MainConfig{Adapters: wf.NewAdapters(), Binary: "super", Defs: []wf.Registration{registration(t, entry)}}
	args := []string{"run", entry, "--state-dir", state, "--workspace", ws, "--harness", "claude"}
	for _, p := range params {
		args = append(args, "--param", p)
	}
	var out, er bytes.Buffer
	if code := wf.CLI(cfg, args, &out, &er); code != 0 {
		return nil, code, er.String()
	}
	run := wf.RunID(strings.TrimSpace(out.String()))
	recs, err := wf.ReadJournal(state, run)
	if err != nil || len(recs) == 0 {
		t.Fatalf("records of %s: %v", run, err)
	}
	var d wf.RunStartedData
	if err := json.Unmarshal(recs[0].Data, &d); err != nil {
		t.Fatal(err)
	}
	return d.Params, 0, ""
}

func buildVersion(t *testing.T) string {
	t.Helper()
	bc, ok := Build()
	if !ok {
		t.Fatal("no build checkout")
	}
	v, err := checkoutVersion(bc.SkillsDir)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

type suiteProbe struct{}

func helperArgv(t *testing.T, f SuiteFlags) []string {
	t.Helper()
	d := wf.New("suite-probe")
	d.Param(SuiteParam)
	SuiteStep[suiteProbe](d, f)
	return wf.Inspect(d).States[0].Argv
}

type scriptRepo struct {
	t       *testing.T
	dir     string
	log     string
	records string
	last    wf.RunResult
}

func newScriptRepo(t *testing.T) *scriptRepo {
	t.Helper()
	isolate(t)
	r := &scriptRepo{t: t, dir: t.TempDir(), log: filepath.Join(t.TempDir(), "ran.log"), records: t.TempDir()}
	r.git("init", "-q", ".")
	r.commit("a.go", "package a\n")
	return r
}

func (r *scriptRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *scriptRepo) write(path, text string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *scriptRepo) commit(path, text string) {
	r.t.Helper()
	r.write(path, text)
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "c "+path)
}

func (r *scriptRepo) receiptPath() string { return filepath.Join(r.records, "suite-receipt.json") }

func (r *scriptRepo) suite(f SuiteFlags, cmd string) (int, string) {
	r.t.Helper()
	argv := slices.Clone(helperArgv(r.t, f))
	for i, a := range argv {
		if a == wf.PathTemplate("{records}") {
			a = "{records}"
		}
		a = strings.ReplaceAll(a, "{suite-command}", "echo run >> "+r.log+"; "+cmd)
		a = strings.ReplaceAll(a, "{records}", r.records)
		argv[i] = strings.ReplaceAll(a, "{slug}", "demo")
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = r.dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.Output()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		r.t.Fatal(err)
	}
	r.last = wf.RunResult{Exit: code, Stdout: string(out)}
	r.writeReceipt(r.last)
	return code, string(out)
}

func (r *scriptRepo) writeReceipt(run wf.RunResult) {
	r.t.Helper()
	b, err := json.Marshal(run)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.receiptPath(), b, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *scriptRepo) measurement() SuiteMeasurement {
	r.t.Helper()
	m, err := ParseSuiteReceipt(r.last)
	if err != nil {
		r.t.Fatalf("latest suite run printed no measurement: %v\n%s", err, r.last.Stdout)
	}
	return m
}

func (r *scriptRepo) evidence() SuiteEvidence {
	r.t.Helper()
	identity, err := CaptureSuiteIdentity(context.Background(), r.dir, r.records)
	if err != nil {
		r.t.Fatal(err)
	}
	receipt, err := os.ReadFile(r.receiptPath())
	if err != nil {
		r.t.Fatal(err)
	}
	b, err := json.Marshal(identity)
	if err != nil {
		r.t.Fatal(err)
	}
	return NewSuiteEvidence(shell.Result{Stdout: string(receipt)}, shell.Result{Stdout: string(b)})
}

func (r *scriptRepo) runs() int {
	b, _ := os.ReadFile(r.log)
	return strings.Count(string(b), "run\n")
}

var (
	sweepFlags  = SuiteFlags{OnRed: SuiteFixOnce}
	finishFlags = SuiteFlags{OnRed: SuiteStall, SkipIfGreen: true}
)
