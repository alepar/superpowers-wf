package superauto

import (
	"fmt"
	"sync"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Script is the contract of one helper script: its argv prefix and exit codes.
type Script[E ~int] struct {
	Name   string
	Mode   string
	Source string
	Exit   string
	Argv   []string
	Usage  string
	Codes  []E
	Always bool
}

// Call is a command state bound to a Script.
type Call[S any, E ~int] struct {
	Cmd   *wf.Command[S]
	exits wf.Enum[E]
}

var enumCache = struct {
	sync.Mutex
	m map[*wf.Def]map[string]any
}{m: map[*wf.Def]map[string]any{}}

func exitEnum[E ~int](d *wf.Def, s Script[E]) wf.Enum[E] {
	enumCache.Lock()
	defer enumCache.Unlock()
	byName := enumCache.m[d]
	if byName == nil {
		byName = map[string]any{}
		enumCache.m[d] = byName
	}
	if e, ok := byName[s.Exit].(wf.Enum[E]); ok {
		return e
	}
	e := wf.NewEnum(d, s.Exit, s.Codes...)
	byName[s.Exit] = e
	return e
}

func Invoke[S any, E ~int](d *wf.Def, s Script[E], args ...string) Call[S, E] {
	argv := append(append([]string{}, s.Argv...), args...)
	return Call[S, E]{Cmd: shell.Command[S](d, shell.Run(argv...)), exits: exitEnum(d, s)}
}

func InvokeBase[S any, E ~int](d *wf.Def, s Script[E], args ...string) Call[S, E] {
	c := Invoke[S, E](d, s, args...)
	c.Cmd.In(".")
	return c
}

func (c Call[S, E]) To(target wf.State, label string) wf.Edge[S] { return c.Cmd.To(target, label) }

func (c Call[S, E]) Route(cases ...wf.Case[S, E]) {
	c.Cmd.RouteCases(wf.Cases(wf.ExitAs[E], c.exits, cases...))
}

func exitName(code int, names map[int]string) string {
	if n, ok := names[code]; ok {
		return n
	}
	return fmt.Sprintf("exit-%d", code)
}

const codeSource = "superpowers@34fd607:skills/super-code/scripts/"

func argv(skill, script string, mode ...string) []string {
	return append([]string{"bash", "{assets}/" + skill + "/scripts/" + script}, mode...)
}

// StopExit is stop-run-processes' exit set.
type StopExit int

const (
	StopOK       StopExit = 0
	StopBadInput StopExit = 2
	StopSurvived StopExit = 3
	StopUnknown  StopExit = 4
)

func (e StopExit) String() string {
	return exitName(int(e), map[int]string{0: "ok", 2: "bad-input", 3: "survived", 4: "unknown"})
}

var StopRunProcesses = Script[StopExit]{
	Name: "stop-run-processes", Source: codeSource + "stop-run-processes", Exit: "StopExit",
	Argv:  argv("super-code", "stop-run-processes"),
	Usage: "[--check] WORKTREE",
	Codes: []StopExit{StopOK, StopBadInput, StopSurvived, StopUnknown},
}

type scriptInfo struct {
	name, mode, source, exit string
	argv                     []string
	usage                    string
	codes                    []int
	always                   bool
}

func info[E ~int](s Script[E]) scriptInfo {
	var codes []int
	for _, c := range s.Codes {
		codes = append(codes, int(c))
	}
	return scriptInfo{s.Name, s.Mode, s.Source, s.Exit, s.Argv, s.Usage, codes, s.Always}
}

func allScripts() []scriptInfo {
	return []scriptInfo{
		info(StopRunProcesses),
	}
}

// ScriptContract is the exported view of one Script for eval contract tests.
type ScriptContract struct {
	Name, Mode string
	Argv       []string
	Usage      string
	Codes      []int
	Always     bool
}

func ScriptContracts() []ScriptContract {
	var out []ScriptContract
	for _, s := range allScripts() {
		out = append(out, ScriptContract{s.name, s.mode, s.argv, s.usage, s.codes, s.always})
	}
	return out
}
