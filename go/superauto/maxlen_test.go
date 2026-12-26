package superauto

import (
	"encoding/json"
	"sort"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// uncappedExempt are agent-schema paths no maxlen tag can cap, keyed by
// "<output type> <path>", or "<state> <path>" for a raw result. The engine
// caps a string, a *string or a []string. It cannot tag a map's values, and it
// neither shows nor validates the inside of a type with its own JSON encoding
// (shown as {}). These outputs are uncapped: follow-up sw-dma9.
//   - graphProposal's baseline is the tree fingerprint a compute fills in.
var uncappedExempt = map[string]bool{
	"coverageApplied $.operations[].item.replaces (untyped)": true,
	"designGraphPlan $.operations[].item.replaces (untyped)": true,
	"designPlan $.operations[].item.replaces (untyped)":      true,
	"fixOut $.operations[].item.replaces (untyped)":          true,
	"gateRepairOut $.operations[].item.replaces (untyped)":   true,
	"designGraphPlan $.specEdits[] (untyped)":                true,
	"fixOut $.specEdits[] (untyped)":                         true,
	"graphProposal $.baseline.descriptions.*":                true,
	"graphProposal $.baseline.facts.*":                       true,
	"graphProposal $.baseline.prints.*":                      true,
	"graphProposal $.baseline.protected.*":                   true,
	"graphProposal $.baseline.tasks.*[]":                     true,
	// StepBack and DesignStepBack synthesize cross-cutting architectural invariants across
	// multi-finding batches; arbitrary maxLength caps cause hard schema truncation retries (spw-mu4s.8).
	"stepBackAdvice $.diagnosis":       true,
	"stepBackAdvice $.guidance":        true,
	"designStepBackAdvice $.diagnosis": true,
	"designStepBackAdvice $.guidance":  true,
}

// TestAgentStringsAreCapped: model output is untrusted input, and prose
// belongs in an artifact (sw-kjlr). Every free string an agent returns inline
// carries a maxlen cap, which the agent sees as maxLength; an enum string is
// already bounded.
func TestAgentStringsAreCapped(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	agents := 0
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" {
				continue
			}
			agents++
			var schema any
			if err := json.Unmarshal(s.OutputSchema(), &schema); err != nil {
				t.Fatalf("%s/%s: %v", v.Name, s.Name, err)
			}
			paths := uncappedStrings(schema, "$")
			sort.Strings(paths)
			for _, path := range paths {
				if uncappedExempt[s.Output+" "+path] || uncappedExempt[s.Name+" "+path] {
					continue
				}
				key := v.Name + "/" + s.Name + " " + path
				if !seen[key] {
					seen[key] = true
					t.Errorf("%s/%s (%s): output string %s has no maxlen cap", v.Name, s.Name, s.Output, path)
				}
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	regs := Registrations()
	if len(regs) == 0 {
		t.Fatal("no registered definitions")
	}
	for _, r := range regs {
		walk(wf.Inspect(r.Def))
	}
	if agents == 0 {
		t.Fatal("no agent states visited")
	}
}

// uncappedStrings lists the string schemas under s with neither maxLength nor
// enum, and every schema with no type: the engine shows a field with its own
// encoding (json.RawMessage, any) as {}, which no maxlen tag can cap.
func uncappedStrings(s any, path string) []string {
	m, ok := s.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	// A const branch (Enum.Describe's anyOf of described values) is one fixed
	// value, bounded by itself.
	if m["type"] == nil && m["enum"] == nil && m["const"] == nil {
		out = append(out, path+" (untyped)")
	}
	// A string a form grammar checks (its schema states the pattern) is
	// bounded by the grammar, not a maxlen tag.
	if isStringType(m["type"]) && m["maxLength"] == nil && m["enum"] == nil && m["pattern"] == nil {
		out = append(out, path)
	}
	if props, ok := m["properties"].(map[string]any); ok {
		for k, p := range props {
			out = append(out, uncappedStrings(p, path+"."+k)...)
		}
	}
	if items, ok := m["items"]; ok {
		out = append(out, uncappedStrings(items, path+"[]")...)
	}
	if extra, ok := m["additionalProperties"]; ok {
		out = append(out, uncappedStrings(extra, path+".*")...)
	}
	for _, k := range []string{"anyOf", "oneOf", "allOf"} {
		if alts, ok := m[k].([]any); ok {
			for _, a := range alts {
				out = append(out, uncappedStrings(a, path)...)
			}
		}
	}
	return out
}

// isStringType reports a schema type of "string" or a list holding it.
func isStringType(t any) bool {
	switch t := t.(type) {
	case string:
		return t == "string"
	case []any:
		for _, x := range t {
			if x == "string" {
				return true
			}
		}
	}
	return false
}

func TestStepBackAndDesignStepBackSchemasHaveNoMaxLengthOnDiagnosisOrGuidance(t *testing.T) {
	t.Parallel()
	view := wf.Inspect(Definition())
	for _, stateName := range []string{"StepBack", "DesignStepBack"} {
		var found bool
		for _, s := range view.States {
			if s.Name != stateName {
				continue
			}
			found = true
			var schema map[string]any
			if err := json.Unmarshal(s.OutputSchema(), &schema); err != nil {
				t.Fatalf("%s schema: %v", stateName, err)
			}
			props, _ := schema["properties"].(map[string]any)
			for _, field := range []string{"diagnosis", "guidance"} {
				fp, ok := props[field].(map[string]any)
				if !ok {
					t.Fatalf("%s missing property %s", stateName, field)
				}
				if maxLen, hasCap := fp["maxLength"]; hasCap {
					t.Errorf("%s.%s still has maxLength=%v, want uncapped", stateName, field, maxLen)
				}
			}
		}
		if !found {
			t.Fatalf("state %s not found in Definition()", stateName)
		}
	}
}
