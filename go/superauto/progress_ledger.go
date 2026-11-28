package superauto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// FormatPath is the run's record-format marker under {records}: one file,
// a field per record kind ("progress" here; later slices add theirs), written
// by each kind's writer after that kind's records exist (progress-ledger.mjs).
const FormatPath = "format.json"

// progressLedgerScript is the progress ledger's writer and renderer, as a
// path template; the engine reads the files it writes (progressReads).
var progressLedgerScript = wf.PathTemplate(progressLedgerAsset)

// progressLedgerAsset is the writer's path, for a typed effect argument.
const progressLedgerAsset = "{assets}/super-code/scripts/progress-ledger.mjs"

// progressSidecarName is the records file beside progress.md.
const progressSidecarName = "progress.jsonl"

// ProgressRecord is one record of progress.jsonl, as progress-ledger.mjs
// writes it, with the fields the engine acts on.
type ProgressRecord struct {
	V       int    `json:"v"`
	Kind    string `json:"kind"`
	Task    string `json:"task,omitempty"`
	Ordinal int    `json:"ordinal,omitempty"`
	State   string `json:"state,omitempty"`
	Value   string `json:"value,omitempty"`
	Text    string `json:"text,omitempty"`
}

// progressRecordWire is a record as written: the launch fields too, which
// the engine does not act on, so that no other field is ever accepted.
type progressRecordWire struct {
	ProgressRecord
	Mechanism           string `json:"mechanism,omitempty"`
	Epic                string `json:"epic,omitempty"`
	Branch              string `json:"branch,omitempty"`
	IntegrationWorktree string `json:"integrationWorktree,omitempty"`
	RunTag              string `json:"runTag,omitempty"`
	InvocationID        string `json:"invocationId,omitempty"`
	MergeCheck          string `json:"mergeCheck,omitempty"`
}

// progressLedger is a read of the progress ledger: the records of a run that
// keeps them, or, for a run written before them (no marker), its view.
type progressLedger struct {
	Marker  bool
	Records []ProgressRecord
	Legacy  string
}

// ErrProgressSidecarMissing is a run marked as keeping progress records
// whose records are missing: never read as the legacy view.
var ErrProgressSidecarMissing = errors.New("progress records missing")

// progressFileReadScript prints the file $1, or exits 3 when there is none:
// a missing file is told from an empty one.
const progressFileReadScript = `[ -e "$1" ] || exit 3; cat -- "$1"`

// progressReads are the three reads a progress ledger is read from: the
// format marker, the records and the view.
type progressReads struct {
	Format, Sidecar, View wf.Observation[shell.Result]
}

// progressLedgerRead observes the progress ledger at ledger (a path under
// {records} whose directory is literal, as ProgressLedgerPath's is: the
// records file is read beside it), each read run in dir when one is given.
func progressLedgerRead(ledger string, dir ...string) progressReads {
	read := func(name, file string) wf.Observation[shell.Result] {
		run := shell.Run("bash", "-c", progressFileReadScript, name, inRecords(file))
		if len(dir) > 0 {
			run = run.In(dir[0])
		}
		return shell.Observe(run)
	}
	return progressReads{
		Format:  read("format", FormatPath),
		Sidecar: read("progress-records", path.Join(path.Dir(ledger), progressSidecarName)),
		View:    read("progress", ledger),
	}
}

// readers are the reads, for a state's Observes.
func (p progressReads) readers() []wf.Reader { return []wf.Reader{p.Format, p.Sidecar, p.View} }

// ledger is the progress ledger the reads observed: its records when the
// format marker says the run keeps them; its view when there is no marker
// (a run written before the records); ErrProgressSidecarMissing when the
// marker is present and the records are missing.
func (p progressReads) ledger(c wf.Ctx) (progressLedger, error) {
	var got [3]shell.Result
	for i, o := range []wf.Observation[shell.Result]{p.Format, p.Sidecar, p.View} {
		r, err := wf.Observed(c, o)
		if err != nil {
			return progressLedger{}, err
		}
		got[i] = r
	}
	return progressLedgerOf(got[0], got[1], got[2])
}

// progressLedgerOf decides the ledger from its three reads.
func progressLedgerOf(format, sidecar, view shell.Result) (progressLedger, error) {
	marked, err := progressMarked(format)
	if err != nil {
		return progressLedger{}, err
	}
	if !marked {
		if view.Exit != 0 && view.Exit != 3 {
			return progressLedger{}, fmt.Errorf("progress ledger read exited %d: %s", view.Exit, view.Stderr)
		}
		return progressLedger{Legacy: view.Stdout}, nil
	}
	return progressRecordsRead(sidecar)
}

// progressRecordsRead is the records read of a run the marker says keeps
// them.
func progressRecordsRead(sidecar shell.Result) (progressLedger, error) {
	switch sidecar.Exit {
	case 0:
	case 3:
		return progressLedger{}, fmt.Errorf("%w: %s marks progress records and %s is missing", ErrProgressSidecarMissing, FormatPath, progressSidecarName)
	default:
		return progressLedger{}, fmt.Errorf("progress records read exited %d: %s", sidecar.Exit, sidecar.Stderr)
	}
	records, err := parseProgressRecords(sidecar.Stdout)
	if err != nil {
		return progressLedger{}, err
	}
	return progressLedger{Marker: true, Records: records}, nil
}

// progressMarked reads the format marker: a missing file is no marker; a
// file that is not a JSON object, or names a progress format this reader
// does not know, is an error, never "no marker".
func progressMarked(r shell.Result) (bool, error) {
	switch r.Exit {
	case 3:
		return false, nil
	case 0:
	default:
		return false, fmt.Errorf("format marker read exited %d: %s", r.Exit, r.Stderr)
	}
	var f map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.Stdout), &f); err != nil {
		return false, fmt.Errorf("%s: %w", FormatPath, err)
	}
	v, ok := f["progress"]
	if !ok {
		return false, nil
	}
	var n int
	if err := json.Unmarshal(v, &n); err != nil || n != 1 {
		return false, fmt.Errorf("%s: unknown progress format %s", FormatPath, v)
	}
	return true, nil
}

// parseProgressRecords decodes progress.jsonl: one version-1 record after
// another. A record that does not decode is an error, never skipped. An
// ordinary-path record (a kind in Vocabulary's OrdinaryRecordKinds) is kept
// by its kind alone: its fields are progress-kinds.mjs's, and the engine acts
// on none of them.
func parseProgressRecords(text string) ([]ProgressRecord, error) {
	var out []ProgressRecord
	dec := json.NewDecoder(strings.NewReader(text))
	for n := 1; ; n++ {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("%s record %d: %w", progressSidecarName, n, err)
		}
		var head struct {
			V    int    `json:"v"`
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return nil, fmt.Errorf("%s record %d: %w", progressSidecarName, n, err)
		}
		if head.V != 1 {
			return nil, fmt.Errorf("%s record %d: version %d", progressSidecarName, n, head.V)
		}
		if slices.Contains(ScriptVocabulary().OrdinaryRecordKinds, head.Kind) {
			out = append(out, ProgressRecord{V: 1, Kind: head.Kind})
			continue
		}
		strict := json.NewDecoder(bytes.NewReader(raw))
		strict.DisallowUnknownFields()
		var r progressRecordWire
		if err := strict.Decode(&r); err != nil {
			return nil, fmt.Errorf("%s record %d: %w", progressSidecarName, n, err)
		}
		out = append(out, r.ProgressRecord)
	}
}

// Legacy reading: a run written before progress records has only its view.
// These are the engine's own tagged lines, the regexes it always read them
// with; a run that keeps records never comes here.
var (
	reLegacyProgressMerge = regexp.MustCompile(`(?m)^Merge: (\S+) — complete \[code-merge\]$`)
	reLegacyTaskEnded     = regexp.MustCompile(`(?m)^Task [0-9]+ \((\S+)\): (?:complete|BLOCKED) \[code-state\]$`)
)

// merged is the set of task ids the progress ledger records as merged
// (merged, already merged or superseded onto the integration branch, or
// closed elsewhere with the head integrated; one ledger across every launch).
func (p progressLedger) merged() map[string]bool {
	out := map[string]bool{}
	if !p.Marker {
		for _, m := range reLegacyProgressMerge.FindAllStringSubmatch(p.Legacy, -1) {
			out[m[1]] = true
		}
		return out
	}
	for _, r := range p.Records {
		if r.Kind == "merge" {
			out[r.Task] = true
		}
	}
	return out
}

// ended is the set of tasks the progress ledger records as ended with a
// result: merged, or blocked (escalated). A pending retry or a parked task
// never ran to a result.
func (p progressLedger) ended() map[string]bool {
	out := map[string]bool{}
	if !p.Marker {
		for _, m := range reLegacyTaskEnded.FindAllStringSubmatch(p.Legacy, -1) {
			out[m[1]] = true
		}
		return out
	}
	for _, r := range p.Records {
		if r.Kind == "task" && (r.State == EngineTaskComplete || r.State == EngineTaskBlocked) {
			out[r.Task] = true
		}
	}
	return out
}

// mergedTasks is the set of task ids the progress ledger records as merged.
// A refused read (ErrProgressSidecarMissing) is an error, never an empty set.
func mergedTasks(c wf.Ctx, p progressReads) (map[string]bool, error) {
	l, err := p.ledger(c)
	if err != nil {
		return nil, err
	}
	return l.merged(), nil
}

// endedTasks is the set of tasks the progress ledger records as ended.
func endedTasks(c wf.Ctx, p progressReads) (map[string]bool, error) {
	l, err := p.ledger(c)
	if err != nil {
		return nil, err
	}
	return l.ended(), nil
}
