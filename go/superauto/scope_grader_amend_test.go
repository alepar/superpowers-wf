package superauto

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

type amendGitFixture struct {
	t                     *testing.T
	repo, records, parent string
}

func newAmendGitFixture(t *testing.T) amendGitFixture {
	t.Helper()
	f := amendGitFixture{t: t, repo: t.TempDir(), records: t.TempDir()}
	f.git("init", "-q", "-b", "run/amend")
	f.git("config", "user.name", "Amend Test")
	f.git("config", "user.email", "test@example.invalid")
	f.write("root-design.md", "original root\n", 0o644)
	f.write("obsolete-design.md", "original obsolete\n", 0o644)
	f.write("unrelated.txt", "original unrelated\n", 0o644)
	f.git("add", ".")
	f.git("commit", "-qm", "initial")
	f.parent = f.git("rev-parse", "HEAD")
	return f
}

func (f amendGitFixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f amendGitFixture) write(name, content string, mode os.FileMode) {
	f.t.Helper()
	path := filepath.Join(f.repo, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		f.t.Fatal(err)
	}
}

func (f amendGitFixture) remove(name string) {
	f.t.Helper()
	if err := os.Remove(filepath.Join(f.repo, name)); err != nil {
		f.t.Fatal(err)
	}
}

func (f amendGitFixture) adapter(mode, digest string) (string, error) {
	f.t.Helper()
	message := filepath.Join(f.records, "approved-message")
	if err := os.WriteFile(message, []byte("test redesign\n\nCoverage-SHA256: abc123"), 0600); err != nil {
		f.t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", frozenAmendGitScript, "frozen-amend", mode, f.parent,
		"*-design.md", f.records, digest, message, "", "refs/heads/run/amend")
	cmd.Dir = f.repo
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (f amendGitFixture) freeze() string {
	f.t.Helper()
	out, err := f.adapter("freeze", "")
	if err != nil {
		f.t.Fatalf("freeze draft: %v\n%s", err, out)
	}
	if len(out) != 64 {
		f.t.Fatalf("freeze draft receipt = %q", out)
	}
	return out
}

func TestFrozenAmendmentRefusesChangedDraft(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		change func(amendGitFixture)
	}{
		{"same HEAD different bytes", func(f amendGitFixture) { f.write("root-design.md", "outside edit\n", 0o644) }},
		{"extra path", func(f amendGitFixture) { f.write("extra-design.md", "outside addition\n", 0o644) }},
		{"missing approved path", func(f amendGitFixture) { f.remove("new-design.md") }},
		{"mode changed", func(f amendGitFixture) { f.write("root-design.md", "approved root\n", 0o755) }},
		{"moved lastGood", func(f amendGitFixture) { f.git("commit", "--allow-empty", "-qm", "outside commit") }},
		{"different branch at lastGood", func(f amendGitFixture) { f.git("switch", "-qc", "outside") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newAmendGitFixture(t)
			f.write("root-design.md", "approved root\n", 0o644)
			f.write("new-design.md", "approved addition\n", 0o644)
			digest := f.freeze()
			test.change(f)
			head := f.git("rev-parse", "HEAD")
			if out, err := f.adapter("commit", digest); err == nil {
				t.Fatalf("commit accepted changed draft: %s", out)
			}
			if got := f.git("rev-parse", "HEAD"); got != head {
				t.Fatalf("commit moved HEAD from %s to %s", head, got)
			}
		})
	}
}

func TestFrozenAmendmentCommitsExactTreeAndReplays(t *testing.T) {
	t.Parallel()
	f := newAmendGitFixture(t)
	f.write("root-design.md", "approved root\n", 0o755)
	f.write("new-design.md", "approved addition\n", 0o644)
	f.remove("obsolete-design.md")
	digest := f.freeze()
	f.write("unrelated.txt", "staged elsewhere\n", 0o644)
	f.git("add", "unrelated.txt")
	head, err := f.adapter("commit", digest)
	if err != nil {
		t.Fatalf("publish frozen draft: %v\n%s", err, head)
	}
	if current := f.git("rev-parse", "HEAD"); current != head {
		t.Fatalf("returned head %s, current head %s", head, current)
	}
	if parent := f.git("rev-parse", "HEAD^"); parent != f.parent {
		t.Fatalf("commit parent = %s, want %s", parent, f.parent)
	}
	if got := f.git("diff-tree", "--no-commit-id", "--name-status", "-r", "HEAD"); got != "A\tnew-design.md\nD\tobsolete-design.md\nM\troot-design.md" {
		t.Fatalf("commit changed paths = %q", got)
	}
	if got := f.git("ls-tree", "HEAD", "root-design.md"); !strings.HasPrefix(got, "100755 ") {
		t.Fatalf("committed root mode = %q", got)
	}
	if got := f.git("show", "HEAD:root-design.md"); got != "approved root" {
		t.Fatalf("committed root bytes = %q", got)
	}
	if got := f.git("show", "HEAD:new-design.md"); got != "approved addition" {
		t.Fatalf("committed addition bytes = %q", got)
	}
	if got := f.git("log", "-1", "--format=%B"); got != "test redesign\n\nCoverage-SHA256: abc123" {
		t.Fatalf("commit message = %q", got)
	}
	if got := f.git("status", "--porcelain"); got != "M  unrelated.txt" {
		t.Fatalf("working state after publishing = %q", got)
	}
	// Recreate the state left if the branch moved immediately before an
	// interruption, with the working index still at the old tree.
	f.git("reset", "-q", f.parent, "--", ":(glob)*-design.md")
	if out, err := f.adapter("verify", digest); err == nil {
		t.Fatalf("verification released a partially published amendment: %s", out)
	}
	for _, mode := range []string{"commit", "verify"} {
		if got, err := f.adapter(mode, digest); err != nil || got != head {
			t.Fatalf("%s after publish = %q, %v, want %s", mode, got, err, head)
		}
	}
	f.write("root-design.md", "outside edit after commit\n", 0o755)
	if out, err := f.adapter("verify", digest); err == nil {
		t.Fatalf("verification accepted external scoped edit: %s", out)
	}
}

func TestFrozenAmendmentRestorePreservesOtherEdits(t *testing.T) {
	t.Parallel()
	for _, changed := range []bool{false, true} {
		name := "matching draft"
		if changed {
			name = "external scoped edit"
		}
		t.Run(name, func(t *testing.T) {
			f := newAmendGitFixture(t)
			f.write("root-design.md", "approved root\n", 0o755)
			f.write("new-design.md", "approved addition\n", 0o644)
			f.remove("obsolete-design.md")
			digest := f.freeze()
			f.write("unrelated.txt", "outside work\n", 0o644)
			if changed {
				f.write("root-design.md", "outside edit\n", 0o755)
			}
			out, err := f.adapter("restore", digest)
			if changed {
				if err == nil {
					t.Fatalf("restore accepted changed draft: %s", out)
				}
				data, err := os.ReadFile(filepath.Join(f.repo, "root-design.md"))
				if err != nil || string(data) != "outside edit\n" {
					t.Fatalf("restore altered external edit: %q, %v", data, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("restore matching draft: %v\n%s", err, out)
			}
			if got := f.git("status", "--porcelain"); got != "M unrelated.txt" {
				t.Fatalf("restore left unexpected working state: %q", got)
			}
			if out, err := f.adapter("restore", digest); err != nil {
				t.Fatalf("replay completed restoration: %v\n%s", err, out)
			}
		})
	}
}

func TestAmendmentFreezeValidatesAndBindsWorkAndCoverage(t *testing.T) {
	t.Parallel()
	f := newAmendGitFixture(t)
	f.write("root-design.md", "## Goal\n\nHonor request.\n\n## Unchanged behavior\n\nKeep existing behavior.\n\n## Behavior\n\nOld contract.\n\n## Rationale\n\nA private story for the old author.\n", 0o644)
	f.git("commit", "-qam", "root spec")
	f.parent = f.git("rev-parse", "HEAD")
	f.write("root-design.md", "## Goal\n\nHonor request.\n\n## Unchanged behavior\n\nKeep existing behavior.\n\n## Behavior\n\nNew contract.\n\n## Rationale\n\nA private story for the new author.\n", 0o644)
	amend := filepath.Join(f.records, "amend.json")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(amend, `{"v":1,"owners":[{"id":"F1","kind":"owner","spec":"root-design.md","section":"Behavior"}],"amended":[{"spec":"root-design.md","section":"Behavior"}],`+
		`"work":[{"id":"W1","title":"Repair parser","description":"Check direct result","files":["parser.go"],"blockedBy":[],"covers":["F1"]}],"supersedes":[],"unchanged":["Keep existing behavior."],"requirements":[]}`)
	open := filepath.Join(f.records, "open.tsv")
	write(open, "F1\t[major] root-design.md\n")
	candidate := filepath.Join(f.records, "selected.json")
	validator, err := filepath.Abs("../../skills/super-design/scripts/amend-check")
	if err != nil {
		t.Fatal(err)
	}
	parser := filepath.Join(filepath.Dir(validator), "amend-file-beads")
	cmd := exec.Command("bash", "-c", freezeAmendCandidateScript, "freeze-amend", frozenAmendGitScript,
		f.parent, "*-design.md", f.records, candidate, amend, "root-design.md", validator, parser, "refs/heads/run/amend",
		"--loop", "design", "--ledger", filepath.Join(f.records, "findings.md"), "--open", open)
	cmd.Dir = f.repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("freeze checked amendment: %v\n%s", err, out)
	}
	var packet frozenAmendCandidateOut
	raw, err := os.ReadFile(candidate)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &packet); err != nil {
		t.Fatal(err)
	}
	if packet.Parent != f.parent || !strings.Contains(packet.Diff, "+New contract.") ||
		packet.Coverage != "[]" || len(packet.Plan.Items) != 1 || packet.Plan.Items[0].Title != "Repair parser" {
		t.Fatalf("unexpected frozen candidate: %+v", packet)
	}
	request := frozenAmendScopeRequest("Update the contract.", RedesignInput{EpicID: "e1"}, packet, AmendDraft{})
	rawRequest, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawRequest), "private story") || !strings.Contains(string(rawRequest), "New contract.") {
		t.Fatalf("amendment scope packet omitted the contract or leaked rationale: %s", rawRequest)
	}
	write(amend, "replaced after grading\n")
	verify := exec.Command("bash", "-c", verifyAmendPublicationScript, "verify-amend", frozenAmendGitScript,
		f.parent, "*-design.md", f.records, "commit", packet.Digest, "approved", packet.Record, amend, "refs/heads/run/amend")
	verify.Dir = f.repo
	if out, err := verify.CombinedOutput(); err == nil || !strings.Contains(string(out), "live amend record changed") {
		t.Fatalf("commit with replaced work content = %s, %v", out, err)
	}
	if head := f.git("rev-parse", "HEAD"); head != f.parent {
		t.Fatalf("replaced work advanced HEAD to %s", head)
	}
}

func TestFrozenAmendmentPublicationCarriesLargeCoverageTrailer(t *testing.T) {
	t.Parallel()
	f := newAmendGitFixture(t)
	f.write("root-design.md", "approved root\n", 0o644)
	digest := f.freeze()
	const checked = "requirements: checked\n"
	record := scopeGradeDigest([]byte(checked))
	live := filepath.Join(f.records, "amend.json")
	frozen := filepath.Join(f.records, digest, record+".json")
	for _, path := range []string{live, frozen} {
		if err := os.WriteFile(path, []byte(checked), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const branch = "refs/heads/run/amend"
	publication := filepath.Join(f.records, "publication.json")
	message := "amend checked specification\n\nCoverage-Proposal: " + strings.Repeat("a", 140000)
	cmd := exec.Command("bash", "-c", persistAmendPublicationScript, "publish-amend",
		verifyAmendPublicationScript, frozenAmendGitScript, f.parent, "*-design.md", f.records, digest, record, live, publication, branch)
	cmd.Dir = f.repo
	cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte(message)))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("publish long coverage proposal: %v\n%s", err, out)
	}
	if got := f.git("log", "-1", "--format=%B"); got != message {
		t.Fatalf("committed message has %d bytes, want the exact %d bytes", len(got), len(message))
	}
	recheck := exec.Command("bash", "-c", recheckAmendPublicationScript, "verify-publication",
		verifyAmendPublicationScript, frozenAmendGitScript, f.parent, "*-design.md", f.records, publication, live, branch)
	recheck.Dir = f.repo
	if out, err := recheck.CombinedOutput(); err != nil {
		t.Fatalf("verify long coverage proposal: %v\n%s", err, out)
	}
}

// A filed task the plan does not name is an earlier attempt's and stays
// accounted for; one the plan names must match what the plan checked.
func TestCheckFrozenAmendTasksKeepsEarlierAttemptsWork(t *testing.T) {
	t.Parallel()
	in := RedesignInput{EpicID: "e1"}
	earlier := bd.Issue{ID: "e1.7", Title: "Earlier attempt work", Parent: "e1", Description: "old"}
	plan := BeadPlan{Items: []WorkItem{{Title: "New work", Description: "new"}}}
	if err := checkFrozenAmendTasks(BeadPlan{}, []bd.Issue{earlier}, in, false); err != nil {
		t.Fatalf("an earlier attempt's task with an empty plan: %v", err)
	}
	filed := bd.Issue{ID: "e1.8", Title: "New work", Parent: "e1", Description: "new"}
	if err := checkFrozenAmendTasks(plan, []bd.Issue{earlier, filed}, in, true); err != nil {
		t.Fatalf("the plan's task beside an earlier attempt's: %v", err)
	}
	changed := filed
	changed.Description = "edited"
	if err := checkFrozenAmendTasks(plan, []bd.Issue{changed}, in, false); err == nil {
		t.Fatal("a filed task the plan names but changed was accepted")
	}
	if err := checkFrozenAmendTasks(plan, []bd.Issue{earlier}, in, true); err == nil {
		t.Fatal("a missing planned task passed the required check")
	}
}

// A route-back plan that revises a task an earlier attempt filed (same title
// and parent, new description) is never refused (vision, sw-cl86): an open,
// unclaimed task takes the revision as a note; a claimed or started one is
// superseded by a revised task.
func TestReviseFiledAmendTasks(t *testing.T) {
	t.Parallel()
	in := RedesignInput{EpicID: "e1"}
	plan := BeadPlan{Items: []WorkItem{
		{Title: "Open work", Description: "new open"},
		{Title: "Claimed work", Description: "new claimed"},
		{Title: "Consumer", Description: "same", BlockedBy: []string{"Claimed work"}},
	}}
	existing := []bd.Issue{
		{ID: "e1.1", Title: "Open work", Parent: "e1", Description: "old open", Status: bd.Open},
		{ID: "e1.2", Title: "Claimed work", Parent: "e1", Description: "old claimed", Status: bd.Open},
		{ID: "e1.3", Title: "Consumer", Parent: "e1", Description: "same", Status: bd.Open},
	}
	revised, notes := reviseFiledAmendTasks(plan, existing, func(id string) bool { return id == "e1.2" }, in)
	if len(notes) != 1 || notes[0].ID != "e1.1" || !strings.Contains(notes[0].Note, "new open") {
		t.Fatalf("revision notes %+v, want one on the open task", notes)
	}
	if revised.Items[1].Title != "Claimed work (revised)" || len(revised.Supersedes) != 1 ||
		revised.Supersedes[0] != (beadReplacement{Old: "e1.2", Replacement: "Claimed work (revised)"}) ||
		revised.Items[2].BlockedBy[0] != "Claimed work (revised)" {
		t.Fatalf("claimed revision = %+v", revised)
	}
	if err := checkFrozenAmendTasks(revised, existing, in, false, amendRevisedIDs(notes)); err != nil {
		t.Fatalf("the revised plan failed the filing check: %v", err)
	}
}

// The baseline reason names only the lines that moved, nothing else
// (sw-65vl R4).
func TestBaselineMovedLinesNamesWhatMoved(t *testing.T) {
	t.Parallel()
	accepted, edited := checkerBaselineSpec("Keep the story."), checkerBaselineSpec("Keep the story short.")
	moved := baselineMovedLines(accepted, edited)
	joined := strings.Join(moved, "; ")
	if !strings.Contains(joined, "- ") || !strings.Contains(joined, "+ ") || !strings.Contains(joined, "Keep the story short.") {
		t.Fatalf("moved lines %q", moved)
	}
	if got := baselineMovedLines(accepted, accepted); len(got) != 1 || got[0] != "the baseline section's text or order" {
		t.Fatalf("an unmoved baseline reports %q", got)
	}
}
