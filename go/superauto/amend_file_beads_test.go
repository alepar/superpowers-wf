package superauto

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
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
	out, exit := runAmendFileBeads(t, "", "--amend", filepath.Join("testdata", "amend-file-beads", "record.md"))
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
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plan %+v, want %+v", got, want)
	}
}

func TestAmendFileBeadsNoWorkItems(t *testing.T) {
	t.Parallel()
	needJQ(t)
	rec := filepath.Join(t.TempDir(), "amend.md")
	if err := os.WriteFile(rec, []byte("owners:\n- a -> local\n\nwork:\n\nsupersedes: none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, exit := runAmendFileBeads(t, "", "--amend", rec)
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
	empty := filepath.Join(t.TempDir(), "amend.md")
	if err := os.WriteFile(empty, []byte("work:\n- Fine | ok\n-  | no title\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	badRecord := func(work string) []string {
		p := filepath.Join(t.TempDir(), "amend.md")
		if err := os.WriteFile(p, []byte("work:\n"+work), 0o644); err != nil {
			t.Fatal(err)
		}
		return []string{"--amend", p}
	}
	for name, args := range map[string][]string{
		"missing file":    {"--amend", filepath.Join(t.TempDir(), "nope.md")},
		"empty title":     {"--amend", empty},
		"no --amend":      {},
		"stray pipe":      badRecord("- Title |desc | covers: k\n"),
		"leading pipe":    badRecord("- | desc | covers: k\n"),
		"duplicate title": badRecord("- Same | one | covers: k\n- Same | two | covers: k\n"),
		"blank item":      badRecord("- \n"),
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
	if out, exit := runAmendFileBeads(t, t.TempDir(), "--amend", filepath.Join("testdata", "amend-file-beads", "record.md")); exit != 4 {
		t.Errorf("exit %d (stdout %q), want 4", exit, out)
	}
}

func TestAmendFileBeadsTrimsTitle(t *testing.T) {
	t.Parallel()
	needJQ(t)
	rec := filepath.Join(t.TempDir(), "amend.md")
	if err := os.WriteFile(rec, []byte("work:\n-   Lead | d | covers: k\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, exit := runAmendFileBeads(t, "", "--amend", rec)
	if exit != 0 {
		t.Fatalf("exit %d, want 0", exit)
	}
	var got BeadPlan
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not a BeadPlan: %v\n%s", err, out)
	}
	want := BeadPlan{Items: []WorkItem{{Title: "Lead", Description: "d | covers: k", BlockedBy: []string{}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plan %+v, want %+v", got, want)
	}
}

// TestAmendFileBeadsTitleParity pins that amend-check and amend-file-beads
// read one work: grammar: for every line, either both accept it and record the
// same title, or both reject it. amend-check's recorded title is observed
// through a design-loop supersedes: line, which passes only when its title
// equals the work: title exactly.
func TestAmendFileBeadsTitleParity(t *testing.T) {
	t.Parallel()
	needJQ(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	b, ok := Build()
	if !ok {
		t.Fatal("no build checkout: the parity test needs the fork's skills directory")
	}
	check := filepath.Join(b.SkillsDir, "super-design/scripts/amend-check")
	isolate(t)

	repo := t.TempDir()
	spec := filepath.Join(repo, "spec.md")
	ledger := filepath.Join(repo, "ledger.md")
	for p, body := range map[string]string{
		spec:   "# Spec\n\n## Goal\n\nx\n\n## Unchanged behavior\n\n- y\n",
		ledger: "# findings ledger\n- [Nit] k \u00b7 raised r1@abc \u00b7 open \u00b7 source roast \u00b7 text r.md\n",
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	rec, err := os.ReadFile(filepath.Join("testdata", "amend-file-beads", "record.md"))
	if err != nil {
		t.Fatal(err)
	}
	var fromRecord []string // the work: lines of the shared fixture, given a covers: field
	for _, l := range strings.Split(string(rec), "\n") {
		if strings.HasPrefix(l, "- ") && strings.Contains(l, " | ") && !strings.Contains(l, "->") {
			fromRecord = append(fromRecord, l[2:]+" | covers: [Nit] k")
		}
	}
	if len(fromRecord) != 2 {
		t.Fatalf("record.md work lines = %q, want 2", fromRecord)
	}
	cases := []struct {
		line  string // the text after the "- " marker
		title string // the title both scripts must record; "" means both reject
	}{
		{"Title |desc | files | covers: [Nit] k", ""},
		{" Lead | d | covers: [Nit] k", "Lead"},
		{"  Lead | d | files | covers: [Nit] k", "Lead"},
		{"| desc | covers: [Nit] k", ""},
		{"Plain | d | covers: [Nit] k", "Plain"},
		{fromRecord[0], "Add the cache"},
		{fromRecord[1], `Escape "quotes" <tags>`},
	}
	for _, c := range cases {
		t.Run(c.line, func(t *testing.T) {
			work := "- " + c.line + "\n"
			plain := "owners:\n- [Nit] k -> local\nwork:\n" + work + "unchanged:\n- y\n"
			withSup := plain + "supersedes:\n- bd-1 -> " + c.title + "\n"
			amend := filepath.Join(t.TempDir(), "amend.md")
			runCheck := func(record string) int {
				if err := os.WriteFile(amend, []byte(record), 0o644); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command("bash", check, "--loop", "design", "--amend", amend, "--ledger", ledger, "--specs", spec)
				cmd.Dir = repo
				out, err := cmd.CombinedOutput()
				var ee *exec.ExitError
				switch {
				case err == nil:
					return 0
				case errors.As(err, &ee):
					return ee.ExitCode()
				}
				t.Fatalf("amend-check: %v\n%s", err, out)
				return -1
			}
			if err := os.WriteFile(amend, []byte(plain), 0o644); err != nil {
				t.Fatal(err)
			}
			out, fileExit := runAmendFileBeads(t, "", "--amend", amend)
			if c.title == "" {
				if got := runCheck(plain); got != 3 {
					t.Errorf("amend-check exit %d, want 3 (reject)", got)
				}
				if fileExit != 2 {
					t.Errorf("amend-file-beads exit %d (stdout %q), want 2", fileExit, out)
				}
				return
			}
			if got := runCheck(withSup); got != 0 {
				t.Errorf("amend-check exit %d, want 0: it did not record title %q", got, c.title)
			}
			if fileExit != 0 {
				t.Fatalf("amend-file-beads exit %d, want 0", fileExit)
			}
			var plan BeadPlan
			if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan.Items) != 1 {
				t.Fatalf("plan %q: %v", out, err)
			}
			if plan.Items[0].Title != c.title {
				t.Errorf("amend-file-beads title %q, want %q", plan.Items[0].Title, c.title)
			}
		})
	}
}

// Losing parent or supersedes during parsing makes the engine file into the
// wrong subtree or leave obsolete work active.
func TestAmendFileBeadsAmendmentIdentity(t *testing.T) {
	t.Parallel()
	needJQ(t)
	rec := filepath.Join(t.TempDir(), "amend.md")
	body := "work:\n- Replace cache | own cache | parent: e1.2 | blocked-by: Prepare API | covers: k\n- Prepare API | own API | parent: e1.3 | covers: j\nsupersedes:\n- old-1 → Replace cache\n"
	if err := os.WriteFile(rec, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	out, exit := runAmendFileBeads(t, "", "--amend", rec)
	if exit != 0 {
		t.Fatalf("exit %d: %s", exit, out)
	}
	var got struct {
		Items []struct {
			Parent    string   `json:"parent"`
			BlockedBy []string `json:"blockedBy"`
		}
		Supersedes []struct {
			Old         string `json:"old"`
			Replacement string `json:"replacement"`
		}
	}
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

func TestAmendFileBeadsSupersedesKeepsReplacementTitle(t *testing.T) {
	t.Parallel()
	needJQ(t)
	p := filepath.Join(t.TempDir(), "amend.md")
	if err := os.WriteFile(p, []byte("work:\n- Convert A -> B | desc\nsupersedes:\n- old-1 -> Convert A -> B\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, exit := runAmendFileBeads(t, "", "--amend", p)
	if exit != 0 {
		t.Fatalf("exit %d, want valid replacement title: %s", exit, out)
	}
	var plan BeadPlan
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Supersedes) != 1 || plan.Supersedes[0].Replacement != "Convert A -> B" {
		t.Fatalf("mapping %+v", plan.Supersedes)
	}
}

func TestAmendFileBeadsRejectsUnknownReplacement(t *testing.T) {
	t.Parallel()
	needJQ(t)
	p := filepath.Join(t.TempDir(), "amend.md")
	if err := os.WriteFile(p, []byte("work:\n- Replace | desc\nsupersedes:\n- old-1 -> Missing\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, exit := runAmendFileBeads(t, "", "--amend", p); exit != 2 {
		t.Fatalf("exit %d, want bad input: %s", exit, out)
	}
}
