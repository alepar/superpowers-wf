package superauto

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// runAmendFileBeads runs the real script from the build checkout with the
// given arguments and PATH ("" keeps the test's own PATH).
func runAmendFileBeads(t *testing.T, path string, args ...string) (stdout string, exit int) {
	t.Helper()
	b, ok := Build()
	if !ok {
		t.Fatal("no build checkout: the amend-file-beads test needs the fork's skills directory")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	script := filepath.Join(b.SkillsDir, "super-design/scripts/amend-file-beads")
	cmd := exec.Command(bash, append([]string{script}, args...)...)
	if path != "" {
		cmd.Env = append(os.Environ(), "PATH="+path)
	}
	out, err := cmd.Output()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &ee):
		return string(out), ee.ExitCode()
	}
	t.Fatalf("running %s: %v", script, err)
	return "", -1
}

func needJQ(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
}

func TestAmendFileBeadsParsesAndEscapes(t *testing.T) {
	t.Parallel()
	needJQ(t)
	out, exit := runAmendFileBeads(t, "", "--amend", filepath.Join("testdata", "amend-file-beads", "record.json"))
	if exit != 0 {
		t.Fatalf("exit %d, want 0", exit)
	}
	var got BeadPlan
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not a BeadPlan: %v\n%s", err, out)
	}
	want := BeadPlan{Items: []WorkItem{
		{Title: "Add the cache", Description: "wire read-through cache in front of user lookup", BlockedBy: []string{}},
		{Title: `Escape "quotes" <tags>`, Description: `description with a | pipe and "quotes"`, BlockedBy: []string{}},
	}, Work: []amendPlanWork{
		{ID: "W1", Title: "Add the cache", Description: "wire read-through cache in front of user lookup", Files: []string{"cache.go"}, Covers: []string{"a"}},
		{ID: "W2", Title: `Escape "quotes" <tags>`, Description: `description with a | pipe and "quotes"`, Files: []string{"a, b.go"}, Covers: []string{"a"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plan %+v, want %+v", got, want)
	}
}

// writeAmendRecord writes a JSON amend record (sw-xjwn) with the given work
// items and supersedes, and returns its path.
func writeAmendRecord(t *testing.T, work, supersedes string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "amend.json")
	body := `{"v":1,"work":[` + work + `],"supersedes":[` + supersedes + `]}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAmendFileBeadsNoWorkItems(t *testing.T) {
	t.Parallel()
	needJQ(t)
	out, exit := runAmendFileBeads(t, "", "--amend", writeAmendRecord(t, "", ""))
	if exit != 0 {
		t.Fatalf("exit %d, want 0", exit)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil || string(raw["items"]) != "[]" {
		t.Errorf("stdout %q, want {\"items\":[]}", out)
	}
}

func TestAmendFileBeadsBadInput(t *testing.T) {
	t.Parallel()
	needJQ(t)
	legacy := filepath.Join(t.TempDir(), "amend.md")
	if err := os.WriteFile(legacy, []byte("work:\n- Fine | ok | covers: k\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := func(id, title, blocked string) string {
		return `{"id":"` + id + `","title":"` + title + `","description":"d","files":[],"blockedBy":[` + blocked + `],"covers":["k"]}`
	}
	for name, args := range map[string][]string{
		"missing file":     {"--amend", filepath.Join(t.TempDir(), "nope.json")},
		"no --amend":       {},
		"a line record":    {"--amend", legacy},
		"empty title":      {"--amend", writeAmendRecord(t, item("W1", " ", ""), "")},
		"duplicate title":  {"--amend", writeAmendRecord(t, item("W1", "Same", "")+","+item("W2", "Same", ""), "")},
		"ghost blockedBy":  {"--amend", writeAmendRecord(t, item("W1", "One", `"W7"`), "")},
		"ghost supersedes": {"--amend", writeAmendRecord(t, item("W1", "One", ""), `{"old":"old-1","by":"W2"}`)},
	} {
		t.Run(name, func(t *testing.T) {
			if out, exit := runAmendFileBeads(t, "", args...); exit != 2 {
				t.Errorf("exit %d (stdout %q), want 2", exit, out)
			}
		})
	}
}

func TestAmendFileBeadsNoJQ(t *testing.T) {
	t.Parallel()
	if out, exit := runAmendFileBeads(t, t.TempDir(), "--amend", filepath.Join("testdata", "amend-file-beads", "record.json")); exit != 4 {
		t.Errorf("exit %d (stdout %q), want 4", exit, out)
	}
}

// Losing parent or supersedes while reading the record makes the engine file
// into the wrong subtree or leave obsolete work active. blockedBy names work
// ids; the plan wires by the producers' titles.
func TestAmendFileBeadsAmendmentIdentity(t *testing.T) {
	t.Parallel()
	needJQ(t)
	rec := writeAmendRecord(t,
		`{"id":"W1","title":"Replace cache","description":"own cache","files":["cache.go"],"parent":"e1.2","blockedBy":["W2"],"covers":["k"]},`+
			`{"id":"W2","title":"Prepare API","description":"own API","files":["api.go"],"parent":"e1.3","blockedBy":[],"covers":["j"]}`,
		`{"old":"old-1","by":"W1"}`)
	out, exit := runAmendFileBeads(t, "", "--amend", rec)
	if exit != 0 {
		t.Fatalf("exit %d: %s", exit, out)
	}
	var got BeadPlan
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0].Parent != "e1.2" || !reflect.DeepEqual(got.Items[0].BlockedBy, []string{"Prepare API"}) {
		t.Fatalf("lost item identity: %s", out)
	}
	if len(got.Supersedes) != 1 || got.Supersedes[0].Old != "old-1" || got.Supersedes[0].Replacement != "Replace cache" {
		t.Fatalf("lost supersedes mapping: %s", out)
	}
}

// A title holding "->", "|" or "," is one title: nothing splits it.
func TestAmendFileBeadsSupersedesKeepsReplacementTitle(t *testing.T) {
	t.Parallel()
	needJQ(t)
	rec := writeAmendRecord(t, `{"id":"W1","title":"Convert A -> B | c, d","description":"desc","files":[],"blockedBy":[],"covers":["k"]}`, `{"old":"old-1","by":"W1"}`)
	out, exit := runAmendFileBeads(t, "", "--amend", rec)
	if exit != 0 {
		t.Fatalf("exit %d, want valid replacement title: %s", exit, out)
	}
	var plan BeadPlan
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Supersedes) != 1 || plan.Supersedes[0].Replacement != "Convert A -> B | c, d" {
		t.Fatalf("mapping %+v", plan.Supersedes)
	}
}
