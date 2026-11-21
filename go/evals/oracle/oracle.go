// Package oracle scripts the agent side of an eval: a table of answers keyed
// by qualified state, and the loop that drives an Executor with it.
package oracle

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Env is what an Answer may use to do real work before it answers.
type Env struct {
	Dir     string                               // the repo or workspace the run works in
	RunBd   func(args ...string) ([]byte, error) // runs bd in Dir
	Advance func()                               // test clock hook: moves time past a wait
}

// Answer produces one instruction's JSON output, doing whatever real work it
// needs first (files, commits, beads).
type Answer func(in wf.Instruction, env Env) (json.RawMessage, error)

// maxSteps bounds Drive so a definition that never ends is an error, not a hang.
const maxSteps = 2000

// Table is the scripted answers of one eval project.
//
// Owns: the answers keyed by qualified state (an agent state's instruction
// State, child def names joined with "/") and the gate answers, plus the drive
// loop that applies them over any Executor.
// Does not: know any project (a project fills the table), check the result
// (verify does), or answer manual verification.
// Extend by: a new eval project is a new Table value; the loop does not change.
type Table struct {
	Answers map[string]Answer // qualified state to agent answer
	Gates   map[string]string // qualified state to a simulated person's explicit reply
}

// Drive runs the loop over x (the engine or the CLI): list Next, answer each
// instruction in list order, submit, until Status shows the run ended. A wait
// instruction calls env.Advance; without it a wait is an error, since nothing
// would clear it. An instruction with no entry, a manual-verification
// instruction and a failing Answer are errors naming the qualified state.
func (t Table) Drive(x wf.Executor, run wf.RunID, env Env) (wf.RunStatus, error) {
	for range maxSteps {
		st, err := x.Status(run)
		if err != nil {
			return st, err
		}
		if st.Phase == wf.RunEnded {
			return st, nil
		}
		ins, err := x.Next(run, "")
		if err != nil {
			return st, err
		}
		if len(ins) == 0 {
			return st, fmt.Errorf("run %s is %s with no instruction to answer", run, st.Phase)
		}
		for _, in := range ins {
			if err := t.answer(x, run, env, in); err != nil {
				return st, err
			}
		}
	}
	return wf.RunStatus{}, fmt.Errorf("run %s did not end in %d steps", run, maxSteps)
}

func (t Table) answer(x wf.Executor, run wf.RunID, env Env, in wf.Instruction) error {
	switch in.Kind {
	case wf.InstructionAgent:
		a, ok := t.Answers[in.State]
		if !ok {
			return fmt.Errorf("oracle has no answer for state %q", in.State)
		}
		out, err := a(in, env)
		if err != nil {
			return fmt.Errorf("oracle answer for state %q: %w", in.State, err)
		}
		if _, err := x.Submit(run, wf.Submission{Attempt: in.Attempt, Token: in.Token, Child: in.Child, Output: out}); err != nil {
			// A panel settles on quorum: its last seat, listed in the same batch,
			// is already settled when its turn comes. The engine reports that as a
			// stale class (not an error); the CLI exits non-zero with the same text.
			if strings.Contains(err.Error(), "stale: attempt") {
				return nil
			}
			return fmt.Errorf("submit for state %q: %w", in.State, err)
		}
	case wf.InstructionHumanGate, wf.InstructionStopped:
		// This offline table models the person's reply separately from agent
		// output. A plain stop is not permission to manufacture a gate answer.
		if in.Kind == wf.InstructionStopped && in.Question == "" {
			return fmt.Errorf("state %q stopped without a question for the simulated person", in.State)
		}
		v, ok := t.Gates[in.State]
		if !ok {
			return fmt.Errorf("oracle has no gate answer for state %q", in.State)
		}
		var err error
		if in.Child != "" || in.Visit != 0 {
			err = x.AnswerVisit(run, wf.GateAnswer{Gate: in.State, Child: in.Child, Visit: in.Visit, Value: v})
		} else {
			err = x.Answer(run, in.State, v)
		}
		if err != nil {
			return fmt.Errorf("gate answer for state %q: %w", in.State, err)
		}
	case wf.InstructionEnded:
		// The run ended while next ran it; Drive's next Status sees that.
		return nil
	case wf.InstructionWait:
		if env.Advance == nil {
			return fmt.Errorf("state %q waits and the oracle has no clock to advance", in.State)
		}
		env.Advance()
	case wf.InstructionManualVerification:
		return fmt.Errorf("state %q needs manual verification; a clean eval never does", in.State)
	default:
		return fmt.Errorf("state %q: unknown instruction kind %q", in.State, in.Kind)
	}
	return nil
}
