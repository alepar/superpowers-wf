package superauto

import (
	"encoding/json"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// untypedNodes are the paths of a schema that state nothing about their
// value: no type, no enum and no alternatives. That is how the engine renders
// json.RawMessage, an interface (any) and a type with its own JSON encoding,
// none of which shows the agent a shape.
func untypedNodes(s any, path string) []string {
	m, ok := s.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	_, alts := m["anyOf"]
	_, oneOf := m["oneOf"]
	if m["type"] == nil && m["enum"] == nil && !alts && !oneOf {
		out = append(out, path)
	}
	if props, ok := m["properties"].(map[string]any); ok {
		for k, p := range props {
			out = append(out, untypedNodes(p, path+"."+k)...)
		}
	}
	if items, ok := m["items"]; ok {
		out = append(out, untypedNodes(items, path+"[]")...)
	}
	if extra, ok := m["additionalProperties"].(map[string]any); ok {
		out = append(out, untypedNodes(extra, path+".*")...)
	}
	return out
}

// untypedAllowed are the untyped output paths kept on purpose, by path.
var untypedAllowed = map[string]string{
	"$.operations[].item.replaces": "designGraphStubReplacements keeps its own encoding: typed, the operations/replaces/tests lists exceed the engine fuzz sampler's expansion bound (no maxItems in the engine schema); its decoder checks the stub and test paths",
	"$.specEdits[]":                "designScopedSpecEdit keeps its own encoding for the same sampler bound; its proposal check validates the path, bytes and finding bindings",
}

// sw-tydx: no agent output across every agent state of every registered
// definition is untyped, so every agent is shown its answer's shape,
// generated from its Go type (parsing-audit design: "agents return data as
// typed JSON checked at submission").
func TestNoAgentOutputIsUntyped(t *testing.T) {
	t.Parallel()
	states := 0
	reported := map[string]bool{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" {
				continue
			}
			states++
			var schema any
			if err := json.Unmarshal(s.OutputSchema(), &schema); err != nil {
				t.Fatalf("%s/%s: %v", v.Name, s.Name, err)
			}
			for _, path := range untypedNodes(schema, "$") {
				if untypedAllowed[path] != "" {
					continue
				}
				if key := s.Output + " " + path; !reported[key] {
					reported[key] = true
					t.Errorf("%s/%s (%s): output %s is untyped: give it a Go type the schema can show", v.Name, s.Name, s.Output, path)
				}
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, r := range Registrations() {
		walk(wf.Inspect(r.Def))
	}
	if states == 0 {
		t.Fatal("no agent state found")
	}
	t.Logf("%d agent states checked", states)
}
