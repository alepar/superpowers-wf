package oracle_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
)

// scriptExec is a fake Executor over a fixed script of instructions: one per
// step, in order. It records what was submitted and answered.
type scriptExec struct {
	wf.Executor // HandOut and the rest of the paged path: left nil, never called
	steps       []wf.Instruction
	at          int
	submitted   []string // "<state>=<output>"
	answered    []string // "<gate>=<value>"
	visits      []wf.GateAnswer
	waits       int  // how many Next calls returned a wait
	released    bool // a wait step ends once the clock advanced
}

func (f *scriptExec) Run(*wf.Def, map[string]string, any) (wf.RunID, error) { return "r", nil }

func (f *scriptExec) Next(wf.RunID, string) ([]wf.Instruction, error) {
	if f.at >= len(f.steps) {
		return nil, nil
	}
	in := f.steps[f.at]
	if in.Kind == wf.InstructionWait {
		f.waits++
		if f.released {
			f.at++
			return f.Next("r", "")
		}
	}
	return []wf.Instruction{in}, nil
}

func (f *scriptExec) Submit(_ wf.RunID, s wf.Submission) (wf.SubmitResult, error) {
	f.submitted = append(f.submitted, f.steps[f.at].State+"="+string(s.Output))
	f.at++
	return wf.SubmitResult{Class: wf.Accepted}, nil
}

func (f *scriptExec) Fail(wf.RunID, string, string) (wf.SubmitResult, error) {
	return wf.SubmitResult{}, errors.New("unused")
}

func (f *scriptExec) Answer(_ wf.RunID, gate, value string) error {
	f.answered = append(f.answered, gate+"="+value)
	f.at++
	return nil
}

func (f *scriptExec) AnswerVisit(run wf.RunID, answer wf.GateAnswer) error {
	f.visits = append(f.visits, answer)
	return f.Answer(run, answer.Gate, answer.Value)
}

func (f *scriptExec) Settle(wf.RunID, int64, bool) error { return errors.New("unused") }

func (f *scriptExec) SettleRun(wf.RunID, int64, wf.RunResult) error { return errors.New("unused") }

func (f *scriptExec) Retry(wf.RunID, string, bool) error { return errors.New("unused") }

func (f *scriptExec) Status(wf.RunID) (wf.RunStatus, error) {
	if f.at >= len(f.steps) {
		return wf.RunStatus{Phase: wf.RunEnded, Terminal: "Done"}, nil
	}
	return wf.RunStatus{Phase: wf.RunRunning}, nil
}

func agent(state string) wf.Instruction {
	return wf.Instruction{State: state, Kind: wf.InstructionAgent, Token: "t-" + state, Attempt: 1}
}

func TestDriveAnswersToTerminal(t *testing.T) {
	f := &scriptExec{steps: []wf.Instruction{
		agent("Plan"),
		{State: "Review/Approve", Kind: wf.InstructionHumanGate},
		agent("Build"),
	}}
	var seen []string
	tab := oracle.Table{
		Answers: map[string]oracle.Answer{
			"Plan": func(in wf.Instruction, env oracle.Env) (json.RawMessage, error) {
				seen = append(seen, in.State+"@"+env.Dir)
				return json.RawMessage(`{"n":1}`), nil
			},
			"Build": func(in wf.Instruction, _ oracle.Env) (json.RawMessage, error) {
				return json.RawMessage(`{"n":2}`), nil
			},
		},
		Gates: map[string]string{"Review/Approve": "yes"},
	}
	st, err := tab.Drive(f, "r", oracle.Env{Dir: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Phase != wf.RunEnded || st.Terminal != "Done" {
		t.Fatalf("status = %+v", st)
	}
	if got := strings.Join(f.submitted, ","); got != `Plan={"n":1},Build={"n":2}` {
		t.Errorf("submitted = %s", got)
	}
	if got := strings.Join(f.answered, ","); got != "Review/Approve=yes" {
		t.Errorf("gates answered = %s", got)
	}
	if len(seen) != 1 || seen[0] != "Plan@/w" {
		t.Errorf("answer saw %v", seen)
	}
}

func TestUnansweredNamesTheState(t *testing.T) {
	f := &scriptExec{steps: []wf.Instruction{agent("Plan"), agent("Mystery/Step")}}
	tab := oracle.Table{Answers: map[string]oracle.Answer{
		"Plan": func(wf.Instruction, oracle.Env) (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
	}}
	_, err := tab.Drive(f, "r", oracle.Env{})
	if err == nil || !strings.Contains(err.Error(), `"Mystery/Step"`) {
		t.Fatalf("err = %v, want one naming Mystery/Step", err)
	}
	gate := &scriptExec{steps: []wf.Instruction{{State: "G/Ask", Kind: wf.InstructionHumanGate}}}
	if _, err := (oracle.Table{}).Drive(gate, "r", oracle.Env{}); err == nil || !strings.Contains(err.Error(), `"G/Ask"`) {
		t.Fatalf("gate err = %v, want one naming G/Ask", err)
	}
}

func TestAnswerErrorNamesTheState(t *testing.T) {
	f := &scriptExec{steps: []wf.Instruction{agent("Plan")}}
	tab := oracle.Table{Answers: map[string]oracle.Answer{
		"Plan": func(wf.Instruction, oracle.Env) (json.RawMessage, error) { return nil, errors.New("boom") },
	}}
	_, err := tab.Drive(f, "r", oracle.Env{})
	if err == nil || !strings.Contains(err.Error(), `"Plan"`) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestManualVerificationIsAnError(t *testing.T) {
	f := &scriptExec{steps: []wf.Instruction{{State: "Push", Kind: wf.InstructionManualVerification}}}
	_, err := (oracle.Table{}).Drive(f, "r", oracle.Env{})
	if err == nil || !strings.Contains(err.Error(), `"Push"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestWaitAdvancesTheClock(t *testing.T) {
	f := &scriptExec{steps: []wf.Instruction{{State: "Backoff", Kind: wf.InstructionWait}, agent("Plan")}}
	tab := oracle.Table{Answers: map[string]oracle.Answer{
		"Plan": func(wf.Instruction, oracle.Env) (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
	}}
	advanced := 0
	env := oracle.Env{Advance: func() { advanced++; f.released = true }}
	if _, err := tab.Drive(f, "r", env); err != nil {
		t.Fatal(err)
	}
	if advanced != 1 {
		t.Errorf("advanced = %d, want 1", advanced)
	}
	// Without a clock hook a wait can never clear: an error, not a spin.
	stuck := &scriptExec{steps: []wf.Instruction{{State: "Backoff", Kind: wf.InstructionWait}}}
	if _, err := tab.Drive(stuck, "r", oracle.Env{}); err == nil || !strings.Contains(err.Error(), `"Backoff"`) {
		t.Fatalf("stuck err = %v", err)
	}
}

func TestDriveRelaysScriptedPersonReplyToStoppedQuestion(t *testing.T) {
	in := wf.Instruction{State: "finish/Menu", Kind: wf.InstructionStopped, Question: "Keep or discard?", Answers: []string{"keep", "discard"}, Child: "Finish#2", Visit: 3, Submit: "scoped answer command"}
	f := &scriptExec{steps: []wf.Instruction{in}}
	tab := oracle.Table{Gates: map[string]string{"finish/Menu": "keep"}}
	if _, err := tab.Drive(f, "r", oracle.Env{}); err != nil {
		t.Fatal(err)
	}
	if len(f.visits) != 1 || f.visits[0] != (wf.GateAnswer{Gate: "finish/Menu", Child: "Finish#2", Visit: 3, Value: "keep"}) {
		t.Fatalf("lost gate scope: %+v", f.visits)
	}
}

func TestDriveDoesNotInventPersonReplyOrAnswerGenericStop(t *testing.T) {
	for _, question := range []string{"", "Keep or discard?"} {
		f := &scriptExec{steps: []wf.Instruction{{State: "finish/Menu", Kind: wf.InstructionStopped, Question: question}}}
		tab := oracle.Table{}
		if question == "" {
			tab.Gates = map[string]string{"finish/Menu": "keep"}
		}
		if _, err := tab.Drive(f, "r", oracle.Env{}); err == nil {
			t.Fatal("answered without a person's scripted reply to a question")
		}
		if len(f.answered) != 0 {
			t.Fatal("invented answer")
		}
	}
}
