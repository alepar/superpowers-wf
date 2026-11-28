package superauto

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// runRecordSidecar is the run record (sw-y7pu slice 6c) beside run.md: its
// source, which run-record.mjs writes and renders run.md from. FormatPath's
// "run" field marks a run that keeps it.
const runRecordSidecar = "run.json"

// runRecord is run.json as run-record.mjs writes it, with the parts the
// engine reads.
type runRecord struct {
	V           int              `json:"v"`
	Fields      []runRecordField `json:"fields"`
	CodeBuckets *runBuckets      `json:"codeBuckets"`
}

type runRecordField struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}

// runBuckets is the record's codeBuckets: null lists and scalars were never
// written.
type runBuckets struct {
	Completed      []string `json:"completed"`
	Escalated      []string `json:"escalated"`
	PendingRetry   []string `json:"pendingRetry"`
	Parked         []string `json:"parked"`
	Stalled        *bool    `json:"stalled"`
	Review         *string  `json:"review"`
	Sweep          *string  `json:"sweep"`
	WorktreesKept  []string `json:"worktreesKept"`
	ExternalChange *string  `json:"externalChange"`
}

// runState is run-record.mjs read's output: the record of a run that keeps
// one, or the legacy run.md text of one that does not ("" when there is no
// run.md).
type runState struct {
	Marker bool      `json:"marker"`
	Record runRecord `json:"record"`
	Legacy string    `json:"legacy"`
}

// errRunRecord is a run whose marker names a record that is missing or
// unreadable (run-record.mjs exit 3): an error, never a legacy run.
var errRunRecord = errors.New("run record unreadable")

// runRecordRead observes the run's state through the record's reader.
func runRecordRead() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("node", runRecordAsset, "read", "--run", inRecords(RunMDPath)))
}

// decodeRunState decodes runRecordRead's result.
func decodeRunState(r shell.Result) (runState, error) {
	switch r.Exit {
	case 0:
	case 3:
		return runState{}, fmt.Errorf("%w: %s", errRunRecord, strings.TrimSpace(r.Stderr))
	default:
		return runState{}, fmt.Errorf("run-record read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	var s runState
	if err := json.Unmarshal([]byte(r.Stdout), &s); err != nil {
		return runState{}, fmt.Errorf("run-record read: %w", err)
	}
	if s.Marker && s.Record.V != 1 {
		return runState{}, fmt.Errorf("%w: version %d", errRunRecord, s.Record.V)
	}
	return s, nil
}

// field is a string field's value and whether the record holds it.
func (r runRecord) field(name string) (string, bool) {
	for _, f := range r.Fields {
		if f.Name == name {
			var s string
			if json.Unmarshal(f.Value, &s) == nil {
				return s, true
			}
			return string(f.Value), true
		}
	}
	return "", false
}

// legacyField is the legacy reader of run.md text: the first `name: ` line's
// whole value. A duplicate line after it is ignored, as readRunField and every
// first-line reader did (report-status's awk took the last; a run that keeps
// the record has no duplicate: the writer replaces by name).
func legacyField(text, name string) (string, bool) {
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, name+": "); ok {
			return v, true
		}
		if line == name+":" {
			return "", true
		}
	}
	return "", false
}

// runField is a field of the run's state.
func (s runState) runField(name string) (string, bool) {
	if s.Marker {
		return s.Record.field(name)
	}
	return legacyField(s.Legacy, name)
}
