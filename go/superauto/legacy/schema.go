package legacy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	coordinatorSchemasStart = "// BEGIN GENERATED LEGACY AGENT SCHEMAS\n"
	coordinatorSchemasEnd   = "// END GENERATED LEGACY AGENT SCHEMAS\n"
)

// Schemas returns the legacy Workflow contracts and dispatch-text views keyed
// by their generated JavaScript names.
func Schemas() map[string]json.RawMessage {
	d := wf.New("legacy-agent-results")
	wf.NewEnum(d, "result-status", resultStatus("IMPLEMENTED"), "SETUP_FAILED", "ALREADY_MERGED", "BLOCKED", "BLOCKED_AUTH",
		"CLEAN", "NEEDS_FIX", "INVALID", "FIXED", "CLOSED", "STACK_CONFLICT")
	wf.NewEnum(d, "completion-kind", completionKind("implementation"), "verification-only")
	wf.NewEnum(d, "evidence-kind", evidenceKind("live"), "simulated", "fallback")
	wf.NewEnum(d, "evidence-outcome", evidenceResult("pass"), "fail", "unavailable")
	wf.NewEnum(d, "merge-check", mergeCheck("pass"), "fail", "aborted", "none")
	wf.NewEnum(d, "triage-decision", triageDecision("RESOLVE"), "ESCALATE")
	return map[string]json.RawMessage{
		"RESULT":              workflowSchema[Result](d),
		"MERGE":               workflowSchema[Merge](d),
		"TRIAGE":              workflowSchema[Triage](d),
		"FINAL_VERDICT":       workflowSchema[FinalVerdict](d),
		"CHECK_EVIDENCE_VIEW": workflowSchema[CheckEvidenceView](d),
		"REVIEW_RESULT_VIEW":  workflowSchema[ReviewResultView](d),
	}
}

func workflowSchema[T any](d *wf.Def) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(wf.OutputSchemaFor[T](d)))
	dec.UseNumber()
	var schema map[string]any
	if err := dec.Decode(&schema); err != nil {
		panic(err)
	}
	// The legacy Workflow schemas carry the wire constraints. Omit the form
	// grammar's example annotations so the Workflow option shape stays the same.
	omitExamples(schema)
	data, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		panic(err)
	}
	return data
}

func omitExamples(schema map[string]any) {
	delete(schema, "examples")
	if items, ok := schema["items"].(map[string]any); ok {
		omitExamples(items)
	}
	if fields, ok := schema["properties"].(map[string]any); ok {
		for _, field := range fields {
			omitExamples(field.(map[string]any))
		}
	}
}

// CoordinatorSource replaces the generated declarations in the standalone
// Workflow source, whose runtime cannot load a JSON file.
func CoordinatorSource(source []byte) ([]byte, error) {
	before, rest, ok := bytes.Cut(source, []byte(coordinatorSchemasStart))
	if !ok {
		return nil, fmt.Errorf("coordinator.js is missing the legacy agent schema start marker")
	}
	_, after, ok := bytes.Cut(rest, []byte(coordinatorSchemasEnd))
	if !ok {
		return nil, fmt.Errorf("coordinator.js is missing the legacy agent schema end marker")
	}

	schemas := Schemas()
	var out, compact bytes.Buffer
	out.Write(before)
	out.WriteString(coordinatorSchemasStart)
	for _, name := range slices.Sorted(maps.Keys(schemas)) {
		compact.Reset()
		if err := json.Compact(&compact, schemas[name]); err != nil {
			return nil, fmt.Errorf("encoding legacy schema %s: %w", name, err)
		}
		fmt.Fprintf(&out, "const %s = %s\n", name, compact.Bytes())
	}
	out.WriteString(coordinatorSchemasEnd)
	out.Write(after)
	return out.Bytes(), nil
}
