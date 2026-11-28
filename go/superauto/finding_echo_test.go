package superauto

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// sw-nnj7 acceptance: no agent echoes a prose key. Three parts: the output
// schemas of every agent state carry no key field and name findings by a
// grammar-checked ID; every validator of a finding reference refuses a
// prose key; and no prompt asks an agent to write one.

// agentSchemaProps is every property path of an output schema, with the
// pattern its value (or its items) must match.
func agentSchemaProps(s any, path string, out map[string]string) {
	m, ok := s.(map[string]any)
	if !ok {
		return
	}
	if p, ok := m["properties"].(map[string]any); ok {
		for k, v := range p {
			pat := ""
			if vm, ok := v.(map[string]any); ok {
				if x, ok := vm["pattern"].(string); ok {
					pat = x
				} else if it, ok := vm["items"].(map[string]any); ok {
					pat, _ = it["pattern"].(string)
				}
			}
			out[path+"."+k] = pat
			agentSchemaProps(v, path+"."+k, out)
		}
	}
	if it, ok := m["items"]; ok {
		agentSchemaProps(it, path+"[]", out)
	}
}

// keyFieldAllowed are agent output fields named key that carry no recorded
// finding key.
var keyFieldAllowed = map[string]string{
	"sweepFixSubmission $.groups[].key": "the sweep agent's own name for a failure cause it groups, not a recorded finding's key",
}

func TestNoAgentOutputEchoesAProseKey(t *testing.T) {
	t.Parallel()
	props := map[string]map[string]string{} // output type -> path -> pattern
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" {
				continue
			}
			var schema any
			if err := json.Unmarshal(s.OutputSchema(), &schema); err != nil {
				t.Fatalf("%s/%s: %v", v.Name, s.Name, err)
			}
			if props[s.Output] == nil {
				props[s.Output] = map[string]string{}
			}
			agentSchemaProps(schema, "$", props[s.Output])
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(Definition()))
	for output, paths := range props {
		for path := range paths {
			name := path[strings.LastIndex(path, ".")+1:]
			if (name == "key" || name == "keys") && keyFieldAllowed[output+" "+path] == "" {
				t.Errorf("%s %s: an agent writes a finding key; name the finding by its ID", output, path)
			}
		}
	}
	for _, c := range []struct{ output, path, pattern string }{
		{"StepBackResult", "$.clusters[].members", roundItemPattern},
		{"StepBackResult", "$.redesign.dissolves", roundItemPattern},
		{"StepBackResult", "$.redesign.remains", roundItemPattern},
		{"ScopeFilterResult", "$.findings[].id", roundItemPattern},
		{"FinalReviewSubmission", "$.findings[].ledgerId", `^(F[1-9][0-9]*|[0-9a-f]{12})?$`},
	} {
		if got, ok := props[c.output][c.path]; !ok || got != c.pattern {
			t.Errorf("%s %s: pattern %q, want %q (the field names a finding by a grammar-checked ID)", c.output, c.path, got, c.pattern)
		}
	}
}

// Every validator of a finding reference refuses a prose key: an ID is
// checked against the recorded set, and a key names nothing in it.
func TestFindingReferenceValidatorsRefuseProseKeys(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "the loop never ends", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	asRecorded(l, &f)
	key := mustEntry(t, l, f.ID).Keys[0]
	items := []roundListItem{{ID: rid("r1.1"), Key: key}}
	for name, err := range map[string]error{
		"fix plan entry":     planCoverage(planOf(key), l),
		"fix pass applied":   fixAgainstPlan(fixOut{Applied: []string{key}}, planOf(f.ID), l),
		"fix pass deferred":  fixAgainstPlan(fixOut{Deferred: []string{key}}, planOf(f.ID), l),
		"fix pass claimed":   fixAgainstPlan(fixOut{Claimed: []string{key}}, planOf(f.ID), l),
		"conflict":           conflictsAgainst(crossCheckOut{Conflicts: []planConflict{{Fix: key, Reopens: f.ID, Reason: "r"}}}, l),
		"final review cited": checkCitedIDs(l, []ReviewFinding{{Severity: SeverityBlocking, Path: repoPath("a.go"), Title: "t", LedgerID: key}}),
	} {
		if err == nil {
			t.Errorf("%s: the prose key %q was accepted", name, key)
		}
	}
	if _, err := parseItemIDList(key); err == nil {
		t.Errorf("covers: the prose key %q was accepted", key)
	}
	for name, raw := range map[string]string{
		"step-back member":    `{"decision":"local","triggers":[],"summary":"s","pattern":"p","clusters":[{"id":"c1","members":[` + strconvQuote(key) + `],"rule":"r"}]}`,
		"step-back dissolves": `{"decision":"redesign","triggers":[],"summary":"s","pattern":"p","clusters":[],"redesign":{"changes":"c","to":"t","dissolves":[` + strconvQuote(key) + `],"remains":[],"scope":"inside","recommendation":"r"}}`,
		"scope filter id":     `{"findings":[{"id":` + strconvQuote(key) + `,"disposition":"in-scope","reason":"r"}]}`,
		"scope filter F<n>":   `{"findings":[{"id":"F1","disposition":"in-scope","reason":"r"}]}`,
	} {
		var sb StepBackResult
		var sf ScopeFilterResult
		var err error
		if strings.HasPrefix(name, "scope") {
			if err = json.Unmarshal([]byte(raw), &sf); err == nil {
				err = checkScopeFilterRefs(sf, items)
			}
		} else if err = json.Unmarshal([]byte(raw), &sb); err == nil {
			err = checkStepBackRefs(sb, items)
		}
		if err == nil {
			t.Errorf("%s: a non-round-item reference was accepted", name)
		}
	}
	if err := checkScopeFilterRefs(ScopeFilterResult{Findings: []ScopeFilterEntry{{ID: rid("r1.2"), Disposition: "in-scope", Reason: "r"}}}, items); err == nil || !strings.Contains(err.Error(), "r1.1") {
		t.Errorf("an ID outside the round's list: %v, want a refusal naming r1.1", err)
	}
}

// No prompt asks an agent to write a finding's prose key: the phrases that
// did (r8, sw-zz6w, the step-back's rN keys) are gone, and the prompts that
// name findings say to use IDs.
func TestPromptsAskForIDsNotKeys(t *testing.T) {
	t.Parallel()
	root := "../../skills"
	refused := []*regexp.Regexp{
		regexp.MustCompile("`rN \\[SEV\\]"),
		regexp.MustCompile(`covers: <key>`),
		regexp.MustCompile(`- <key> (→|->)`),
		regexp.MustCompile(`each ` + "`rN \\[SEV\\] <location>`"),
		regexp.MustCompile(`keys in canonical form`),
		regexp.MustCompile(`may name only keys`),
		regexp.MustCompile(`copied verbatim into your record`),
		regexp.MustCompile("`key` \\(string, required\\)"),
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, re := range refused {
			if loc := re.FindIndex(raw); loc != nil {
				t.Errorf("%s asks an agent for a prose key: %q", path, raw[loc[0]:loc[1]])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for path, wants := range map[string][]string{
		"super-design/step-back-prompt.md":  {"by their ids from [KEYS_FILE]", "may name only ids listed in [KEYS_FILE]"},
		"super-auto/scope-filter-prompt.md": {"`id` (string, required)", "Name the finding by its id alone"},
		"super-design/amend-prompt.md":      {"Name items by their id and nothing else", `"covers": ["<id>"]`, `{"id": "<id>", "kind": "local"}`, "never copy a ledger key into the record"},
	} {
		raw, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range wants {
			if !strings.Contains(string(raw), w) {
				t.Errorf("%s does not say %q", path, w)
			}
		}
	}
}
