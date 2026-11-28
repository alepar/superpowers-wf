package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
)

//go:generate go run ./vocabgen

// Vocabulary is every closed token set a skill script reads or writes, in one
// place: the scripts load it from the files go generate renders from it
// (VocabularyJSONPath for Node, VocabularyShellPath for bash and awk), so no
// script restates a token. A set's order is the order a reader tries it in:
// a token that another one begins with comes after it (DONE_WITH_CONCERNS
// before DONE).
type Vocabulary struct {
	// Version changes when a set is removed or a token changes meaning.
	Version int `json:"version"`
	// RunPhases are the values of run.md's phase: line: Phases, and the
	// design's capped-blocking stop.
	RunPhases []string `json:"runPhases"`
	// LivePhases are RunPhases a run can still be in: all but done.
	LivePhases []string `json:"livePhases"`
	// TaskReportStatuses are the tokens of a task report's or review's
	// Status: line on the ordinary path (implementer-prompt.md and the
	// coordinator's result statuses), longest first where one begins another.
	TaskReportStatuses []string `json:"taskReportStatuses"`
	// PassStatuses are the TaskReportStatuses that carry no items.
	PassStatuses []string `json:"passStatuses"`
	// EngineTaskStates are the states the code snapshot records for a task
	// (snapshotCode), longest first where one begins another.
	EngineTaskStates []string `json:"engineTaskStates"`
	// OrdinaryTaskStates are the states an ordinary-path ledger entry
	// records (progress-kinds.mjs), longest first where one begins another.
	OrdinaryTaskStates []string `json:"ordinaryTaskStates"`
	// OrdinaryRecordKinds are the record kinds the ordinary path writes
	// (progress-kinds.mjs). The engine reads them as known and acts on none.
	OrdinaryRecordKinds []string `json:"ordinaryRecordKinds"`
	// RoastCodeExits are the kinds of run.md's roastCodeExit value, which
	// super-auto writes when the code-roast loop ends: a value is a kind, a
	// kind and " (<cause>)", or degraded-<step>. report-status refuses a
	// value of any other kind (sw-y7pu 6c).
	RoastCodeExits []string `json:"roastCodeExits"`
}

// VocabularyRoots are the skill trees the vocabulary is rendered into,
// relative to go/: the real skills, and the evals' stub skills, whose
// byte copies of real scripts (report-verdict-runtime) source it too.
var VocabularyRoots = []string{"../skills", "evals/testdata/skills"}

// The states the code snapshot records for a task.
const (
	EngineTaskComplete     = "complete"
	EngineTaskBlocked      = "BLOCKED"
	EngineTaskPendingRetry = "pending retry"
	EngineTaskParked       = "complete, parked"
)

// Paths of the rendered vocabulary, relative to a skills root.
const (
	VocabularyJSONPath  = "super-code/scripts/vocabulary.json"
	VocabularyShellPath = "super-code/scripts/vocabulary.sh"
)

// ScriptVocabulary is the vocabulary as the Go definitions declare it.
func ScriptVocabulary() Vocabulary {
	var run, live []string
	for _, p := range Phases {
		run = append(run, string(p))
		if p != PhaseDone {
			live = append(live, string(p))
		}
	}
	// capped-blocking is a design outcome the run records as its phase: a
	// stop, never a place to resume (parsePhase), but a phase: value.
	run = append(run, string(DesignCappedBlockingOutcome))
	live = append(live, string(DesignCappedBlockingOutcome))
	return Vocabulary{
		Version:             1,
		RunPhases:           run,
		LivePhases:          live,
		TaskReportStatuses:  []string{"DONE_WITH_CONCERNS", "DONE", "NEEDS_CONTEXT", "BLOCKED_AUTH", "BLOCKED", "IMPLEMENTED", "FIXED", "CLEAN", "NEEDS_FIX", "INVALID"},
		PassStatuses:        []string{"DONE", "IMPLEMENTED", "FIXED", "CLEAN"},
		EngineTaskStates:    []string{EngineTaskParked, EngineTaskComplete, EngineTaskBlocked, EngineTaskPendingRetry},
		OrdinaryRecordKinds: []string{"header", "entry", "merge-line", "merge-cleanup", "cleanup", "recovery", "edge-add", "human-action", "launch-args", "sweep-baseline", "split-unconfirmed", "split-refused", "split-partial", "split", "process-sweep", "sweep-result", "metrics", "final-review", "text"},
		OrdinaryTaskStates:  []string{"complete", "parked finding", "landed", "released", "minor (deferred)", "cancelled", "stacked on", "fix pass", "BLOCKED-AUTH", "BLOCKED", "waiting on", "pending retry"},
		RoastCodeExits: []string{topRoastCodeExitConverged, "thrash", "capped", "operator-skipped", "degraded", "unavailable", "no-in-scope",
			"collection-gap", "redesign-unfiled", topRoastCodeExitReentryBlocked, "product-done", "fix-verification-unavailable", "baseline-fix-unverified"},
	}
}

// vocabularySets are the vocabulary's sets by their shell name, in file order.
func (v Vocabulary) vocabularySets() []struct {
	name   string
	tokens []string
} {
	return []struct {
		name   string
		tokens []string
	}{
		{"VOCAB_RUN_PHASES", v.RunPhases},
		{"VOCAB_LIVE_PHASES", v.LivePhases},
		{"VOCAB_TASK_REPORT_STATUSES", v.TaskReportStatuses},
		{"VOCAB_PASS_STATUSES", v.PassStatuses},
		{"VOCAB_ENGINE_TASK_STATES", v.EngineTaskStates},
		{"VOCAB_ORDINARY_TASK_STATES", v.OrdinaryTaskStates},
		{"VOCAB_ORDINARY_RECORD_KINDS", v.OrdinaryRecordKinds},
		{"VOCAB_ROAST_CODE_EXITS", v.RoastCodeExits},
	}
}

// check refuses a vocabulary a reader could misread: an empty set, an empty
// or repeated token, a token holding a line break (a reader takes one token
// per line), or a token another one begins with listed before it.
func (v Vocabulary) check() error {
	for _, s := range v.vocabularySets() {
		if len(s.tokens) == 0 {
			return fmt.Errorf("vocabulary %s is empty", s.name)
		}
		for i, t := range s.tokens {
			if t == "" || bytes.ContainsAny([]byte(t), "\n\r") {
				return fmt.Errorf("vocabulary %s: token %q is empty or holds a line break", s.name, t)
			}
			if slices.Index(s.tokens, t) != i {
				return fmt.Errorf("vocabulary %s: token %q twice", s.name, t)
			}
			for _, later := range s.tokens[i+1:] {
				if len(later) > len(t) && later[:len(t)] == t {
					return fmt.Errorf("vocabulary %s: %q is listed before %q, which begins with it", s.name, t, later)
				}
			}
		}
	}
	// A reader builds a regular expression from the statuses: each is
	// upper-case letters and underscores only.
	for _, t := range v.TaskReportStatuses {
		for _, r := range t {
			if (r < 'A' || r > 'Z') && r != '_' {
				return fmt.Errorf("vocabulary: task report status %q holds %q", t, r)
			}
		}
	}
	for _, p := range v.PassStatuses {
		if !slices.Contains(v.TaskReportStatuses, p) {
			return fmt.Errorf("vocabulary: pass status %q is not a task report status", p)
		}
	}
	return nil
}

const generatedNote = "Generated by go generate from go/superauto/vocabulary.go; do not edit."

// RenderVocabularyJSON is the vocabulary as Node and other JSON readers load it.
func RenderVocabularyJSON(v Vocabulary) ([]byte, error) {
	if err := v.check(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(struct {
		Note string `json:"_generated"`
		Vocabulary
	}{generatedNote, v}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RenderVocabularyShell is the vocabulary as bash sources it: one array per
// set, each token one shell word.
func RenderVocabularyShell(v Vocabulary) ([]byte, error) {
	if err := v.check(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\n# Source it from bash; each set is an array, one token per element.\n", generatedNote)
	fmt.Fprintf(&b, "VOCAB_VERSION=%d\n", v.Version)
	for _, s := range v.vocabularySets() {
		fmt.Fprintf(&b, "%s=(%s)\n", s.name, sink.Argv(s.tokens).Line())
	}
	return b.Bytes(), nil
}
