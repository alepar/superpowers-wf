package superauto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// scopeGradeReviewState is the scope grader's agent state view.
func scopeGradeReviewState(t *testing.T) wf.StateView {
	t.Helper()
	var found *wf.StateView
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Name == "ScopeGradeReview" && found == nil {
				s := s
				found = &s
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(Definition()))
	if found == nil {
		t.Fatal("no ScopeGradeReview state")
	}
	return *found
}

// sw-tydx: the grader is shown its answer's shape, generated from the type.
// attributions is an object whose values are the class enum, never a list.
func TestScopeGradeAnswerShapeIsGenerated(t *testing.T) {
	t.Parallel()
	s := scopeGradeReviewState(t)
	var schema map[string]any
	if err := json.Unmarshal(s.OutputSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	rows := schema["properties"].(map[string]any)["rows"].(map[string]any)["items"].(map[string]any)
	attr := rows["properties"].(map[string]any)["attributions"].(map[string]any)
	values, _ := attr["additionalProperties"].(map[string]any)
	var enum []string
	for _, v := range values["enum"].([]any) {
		enum = append(enum, v.(string))
	}
	if attr["type"] != "object" || !slices.Equal(enum, scopeAttributionClasses) {
		t.Errorf("attributions schema %v, want an object whose values are %v", attr, scopeAttributionClasses)
	}
	var example ScopeGradeResult
	if err := json.Unmarshal(s.OutputExample(), &example); err != nil {
		t.Fatal(err)
	}
	if why, unreadable := example.unreadable(); unreadable {
		t.Errorf("the generated example does not decode strictly: %s", why)
	}
}

// The runs' breaking input (sw-r58a: 8, 67, 3 and 1 bounces per arm): an
// array for attributions. It decodes to the unreadable sentinel with the
// strict decoder's reason, which the check refuses, so the unit is re-asked
// as before; a well-formed object reads through.
func TestScopeGradeAnswerAttributionsArray(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"packetId":"p","route":"proceed","gaps":[],"rows":[{"mechanismId":"m","action":"keep","requirementIds":[],"check":"c","unresolvedFailureIds":[],"attributions":[{"id":"hunk:ab12","class":"direct"}]}]}`,
		`{"packetId":"p","route":"proceed","gaps":[],"rows":[{"mechanismId":"m","action":"keep","requirementIds":[],"check":"c","unresolvedFailureIds":[],"attributions":["direct"]}]}`,
	} {
		var r ScopeGradeResult
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatalf("decode %s: %v (an answer never fails the engine's decode)", raw, err)
		}
		if why, unreadable := r.unreadable(); !unreadable || !strings.Contains(why, "attributions") {
			t.Errorf("array attributions read as %+v, want unreadable naming attributions", r)
		}
	}
	var ok ScopeGradeResult
	raw := `{"packetId":"p","route":"proceed","gaps":[],"rows":[{"mechanismId":"m","action":"keep","requirementIds":[],"check":"c","unresolvedFailureIds":[],"attributions":{"hunk:ab12":"direct"}}]}`
	if err := json.Unmarshal([]byte(raw), &ok); err != nil {
		t.Fatal(err)
	}
	if _, unreadable := ok.unreadable(); unreadable || ok.Rows[0].Attributions["hunk:ab12"] != "direct" {
		t.Errorf("object attributions read as %+v", ok)
	}
	// The strict decoder's other refusals still hold: an unknown field and a
	// duplicate key.
	for _, bad := range []string{`{"packetId":"p","route":"proceed","gaps":[],"rows":[],"extra":1}`, `{"packetId":"p","packetId":"q","route":"proceed","gaps":[],"rows":[]}`} {
		var r ScopeGradeResult
		_ = json.Unmarshal([]byte(bad), &r)
		if _, unreadable := r.unreadable(); !unreadable {
			t.Errorf("%s read as %+v, want unreadable", bad, r)
		}
	}
}

// sw-tydx: an ordinary scout cannot fill reviewed fixes, because its answer
// has no such field; the fix-review scout's answer lists finding IDs, each
// matching the finding-id grammar.
func TestOnlyTheFixReviewScoutReturnsReviewedFixes(t *testing.T) {
	t.Parallel()
	found := map[string]map[string]any{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			switch s.Name {
			case "RoastScoutRun", "RoastScoutRunOther", "RoastScoutFixReview", "RoastScoutFixReviewOther":
				var schema map[string]any
				if err := json.Unmarshal(s.OutputSchema(), &schema); err != nil {
					t.Fatal(err)
				}
				found[s.Name] = schema["properties"].(map[string]any)
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(Definition()))
	for _, name := range []string{"RoastScoutRun", "RoastScoutRunOther"} {
		for prop := range found[name] {
			if strings.Contains(strings.ToLower(prop), "review") {
				t.Errorf("%s's answer has %q: an ordinary scout must have no reviewed-fix field", name, prop)
			}
		}
	}
	for _, name := range []string{"RoastScoutFixReview", "RoastScoutFixReviewOther"} {
		ids, _ := found[name]["reviewedFixIds"].(map[string]any)
		items, _ := ids["items"].(map[string]any)
		if ids == nil || items["pattern"] != findingIDPattern {
			t.Errorf("%s reviewedFixIds = %v, want a list of finding IDs (%s)", name, ids, findingIDPattern)
		}
	}
}
