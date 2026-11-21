package superauto

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Vision A1 (spw-x5r): an environment the run lacks is never a blocker. A task
// states each check it could not run in `unverified` and completes: it merges,
// its dependent proceeds, and its line is filed as a verify-elsewhere bead
// (no parent, labelled for the epic), which the report lists under Not
// verified in this environment.
func TestUnverifiedCheckCompletesAndIsFiledForTheReport(t *testing.T) {
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2", BlockedBy: "t1"})
	tk.liveTree = true
	steps := script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1, Unverified: []string{unverifiedExample}}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headH1}),
		taskScript(headH2), finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" || !tk.closed["t1"] || !tk.closed["t2"] {
		t.Fatalf("terminal %q closed %v: want both tasks landed (route %v)", tr.Terminal(), tk.closed, tr.Route())
	}
	filed := 0
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "bd" || e.Op != "create" {
			continue
		}
		if args := fmt.Sprint(e.Args); strings.Contains(args, "t1: "+unverifiedExample) {
			filed++
			if !strings.Contains(args, labelVerifyElsewhere) || !strings.Contains(args, "verify-for:E1") {
				t.Errorf("the unverified bead lacks its labels: %s", args)
			}
		}
	}
	if filed != 1 {
		t.Errorf("%d verify-elsewhere beads for t1's line, want 1", filed)
	}
}

// The form check: every line opens with UnverifiedPrefix and says what.
func TestUnverifiedFormIsChecked(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	bad := wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1, Unverified: []string{"macOS not checked"}})
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(bad)
	refused := false
	for _, r := range tr.Journal() {
		refused = refused || r.Kind == wf.JournalRefused && strings.Contains(string(r.Data), "unverified-form")
	}
	if !refused {
		t.Error("an unverified line without the prefix was not refused")
	}
}

// review-wf-code A1 round 1, finding 3: every integrated exit files the
// task's stated limitations, not only a merge: a task superseded by a landed
// sibling, and one closed elsewhere with its head integrated.
func TestUnverifiedIsFiledOnEveryIntegratedExit(t *testing.T) {
	impl := wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1, Unverified: []string{unverifiedExample}})
	review := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headH1})
	filed := func(w *wftest.World) int {
		n := 0
		for _, e := range wftest.Applied(w) {
			if e.Adapter == "bd" && e.Op == "create" && strings.Contains(fmt.Sprint(e.Args), "t1: "+unverifiedExample) {
				n++
			}
		}
		return n
	}
	t.Run("superseded", func(t *testing.T) {
		w := newGateWorld()
		newTracker(w, trackedBead{ID: "t1"})
		wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
		steps := script(impl, review, wftest.SubmitAt("Rebase", codeRebaseOut{Status: rebaseSuperseded, Head: ontoO1, Onto: ontoO1, By: headSibling + " t2: the same change"}), finishScript())
		tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
		if tr.Terminal() != "harnessDrained" || filed(w) != 1 {
			t.Errorf("terminal %q, %d beads for t1's line; want drained and 1 (route %v)", tr.Terminal(), filed(w), tr.Route())
		}
	})
	t.Run("closed elsewhere, integrated", func(t *testing.T) {
		w := newGateWorld()
		tk := newTracker(w, trackedBead{ID: "t1"})
		tk.closedElsewhere["t1"] = true
		steps := script(impl, review, finishScript())
		tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
		if tr.Terminal() != "harnessDrained" || filed(w) != 1 {
			t.Errorf("terminal %q, %d beads for t1's line; want drained and 1 (route %v)", tr.Terminal(), filed(w), tr.Route())
		}
	})
}

// Finding 4: a long line keeps the title under the tracker's limit, keeps
// two lines with one long opening distinct, and keeps the whole line in the
// description.
func TestUnverifiedTitleIsCapped(t *testing.T) {
	long := UnverifiedPrefix + strings.Repeat("é", 400)
	a, b := unverifiedTitle(long+" a"), unverifiedTitle(long+" b")
	if len(a) > 300 || a == b || !utf8.ValidString(a) {
		t.Errorf("titles %d bytes, distinct %v, valid %v", len(a), a != b, utf8.ValidString(a))
	}
	if short := unverifiedTitle(unverifiedExample); short != "{id}: "+unverifiedExample {
		t.Errorf("a short line's title %q", short)
	}
	if args := fmt.Sprint(unverifiedBead(long + " a")); !strings.Contains(args, long+" a") {
		t.Error("the description lost the whole line")
	}
}

// Finding 2: the prompt Implement and Fix share teaches the field, its exact
// prefix, that a host-only check is not a block, and that a check this run
// can run is never put there.
func TestImplementerPromptTeachesUnverified(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", "implementer-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	p := string(raw)
	for _, want := range []string{"`unverified`", "`" + UnverifiedPrefix + "`", "is never a reason\nto block", "Never list a\ncheck you could have run", "goes in `unverified`, see \"Unattended run\""} {
		if !strings.Contains(p, want) {
			t.Errorf("implementer-prompt.md lacks %q", want)
		}
	}
	if n := strings.Count(p, "`unverified`"); n < 4 {
		t.Errorf("`unverified` appears %d times: want the rule, completion kind and both returns", n)
	}
	for name, want := range map[string]string{
		"task-reviewer-prompt.md": "is a recorded\nlimitation, not a finding and not missing coverage",
		"triage-prompt.md":        "An unavailable\n      environment is never a reason to escalate.",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), want) || !strings.Contains(string(raw), "not verified: no host: ") {
			t.Errorf("%s lacks %q or the exact prefix", name, want)
		}
	}
}

// r4-terra r1x-su0.7, commit A review round 1: a refusal stands and its
// effect is never reissued, with one exception: a refusal that itself says it
// rejected the command's form (Codex's rm -f rule) lets the same effect be
// made in a precise safer form, on the same files, inside the worktree. An
// earlier attempt's refusal or note is context: a fresh worktree re-checks
// whether the effect is needed, and never re-opens a permission denial.
// Triage says the same, and never names an alternative for any other refusal.
func TestRefusalAndPlatformCodeGuidance(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(string(raw)), " ")
	}
	for _, name := range []string{"implementer-prompt.md", "rebase-prompt.md"} {
		p := read(name)
		for _, want := range []string{
			// Denial cases: they stand, and the effect is not reissued.
			"a person, a permission mode, an approvals reviewer or the sandbox declined it",
			"A refusal stands: do not reissue its effect by any tool, wrapper or script, and do not run it again.",
			"If the task no longer needs the effect, skip it and say so in your report",
			"BLOCKED_AUTH: <the refusal, verbatim>",
			// The shape-only exception, and only it.
			"Only when the refusal itself says it rejected the command's form, not its effect",
			"and the effect itself is still authorized",
			"A run that ran and failed (below) and a check this host cannot make (`unverified`) keep their own routes.",
			"`rm -f style commands are not permitted. Use a safer approach`",
			"on the same files, inside",
			"`rm` without `-f` on exactly the files this attempt created, `git restore <paths>`, or `git clean` on exactly those paths",
			"Never a broader command.",
			"Any other or unclear refusal is the case above.",
			// An earlier attempt's refusal or note.
			"A refusal or triage note recorded for an earlier attempt is context, never a standing instruction",
			"It never re-opens a permission denial",
		} {
			if !strings.Contains(p, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
		if strings.Contains(p, "git clean -fd") {
			t.Errorf("%s names git clean -fd as a substitute", name)
		}
	}
	tri := read("triage-prompt.md")
	if strings.Contains(tri, "every other refusal is") {
		t.Error("triage-prompt.md declares every other refusal a permission the user must grant")
	}
	for _, want := range []string{
		"platform code this host cannot run",
		"cross-compile",
		"Never ask for it to be omitted, and never forbid recording a limitation",
		"say whether the re-dispatch still needs its effect",
		"Only where the refusal itself says it rejected the command's form, not its effect",
		"and the effect itself is still authorized",
		"Any other refusal (a person's, a permission mode's, a reviewer's, a path or network denial, or an unclear one) stands",
		"never suggest another way to reach it",
		"Your note is context for the next attempt, never a standing instruction",
		"Never write that user authorization is needed",
		"A refusal of a command's form only (above) is not a permission the user must grant.",
		"Any other refusal stands and is reported verbatim; while its effect is still needed, ESCALATE with it, without naming user authorization as the remedy.",
	} {
		if !strings.Contains(tri, want) {
			t.Errorf("triage-prompt.md lacks %q", want)
		}
	}
	if strings.Contains(tri, "git clean -fd") {
		t.Error("triage-prompt.md names git clean -fd as a substitute")
	}
	// No skill text hands an agent an rm -f to run (Codex refuses it under
	// approval never). Only these exact phrases may name it; everything else in
	// the file is still scanned. A walk or read error fails.
	// The explanatory contexts that name it (this commit's prompts, and
	// codex-tools.md's list of what Codex rejects) are allowed exactly.
	allowed := []string{"rm -f style commands are not permitted. Use a safer approach", "`rm` without `-f`", "such as `rm -f` in a script", "`/bin/rm -rf`", "the `rm -f` one"}
	re := regexp.MustCompile(`\brm -[a-zA-Z]*f`)
	root := filepath.Join("..", "..", "skills")
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		// Whitespace collapsed, so an allowed phrase wrapped over two lines
		// is still the phrase.
		text := strings.Join(strings.Fields(string(raw)), " ")
		for _, a := range allowed {
			text = strings.ReplaceAll(text, a, "")
		}
		for _, m := range re.FindAllStringIndex(text, -1) {
			t.Errorf("%s hands an agent an rm -f: ...%s...", path, text[max(0, m[0]-60):min(len(text), m[1]+60)])
		}
		return nil
	})
	if err != nil || scanned < 50 {
		t.Fatalf("skill scan incomplete: %d files, %v", scanned, err)
	}
}

// r4-terra commit B: platform code this host cannot run is written,
// cross-compiled and listed unverified, on the library's own path where the
// named capability is missing (a stated deviation); and decompose checks a
// per-platform library capability before it becomes acceptance, splitting
// what cannot be built or tested here into a verify-elsewhere follow-up.
func TestPlatformCodeAndLibraryCapabilityGuidance(t *testing.T) {
	read := func(rel string) string {
		raw, err := os.ReadFile(filepath.Join("..", "..", "skills", rel))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(string(raw)), " ")
	}
	for rel, wants := range map[string][]string{
		"super-code/implementer-prompt.md": {
			"Platform code this host cannot run is never a reason to block.",
			"write it behind its build constraint, cross-compile it where the toolchain can",
			"an alternate API it offers is acceptable only if it preserves every observable criterion of the task",
			"as a deviation, with why",
			"keep the requirement, build everything else, and name the unsupported behaviour in your report as a concern",
			"never count it done and never rewrite the criterion to fit what you built",
		},
		"super-design/decompose-prompt.md": {
			"A requirement that names a library capability holds only where the library has it.",
			"check what the library offers on each platform the spec targets",
			"The acceptance keeps the criterion itself.",
			"only when it preserves that criterion",
			"never rewrite the acceptance to fit a fallback",
			"a testable task plus a `verify-elsewhere` follow-up",
		},
	} {
		p := read(rel)
		for _, want := range wants {
			if !strings.Contains(p, want) {
				t.Errorf("%s lacks %q", rel, want)
			}
		}
	}
	// Commit B review round 1: a fallback that changes an observable
	// criterion (a caller-supplied console handle swapped for the default
	// console) is never "done", and never rewrites the acceptance.
	for rel, banned := range map[string]string{
		"super-code/implementer-prompt.md": "that is the task done as well as the library allows",
		"super-design/decompose-prompt.md": "write the acceptance for the library's own path there",
	} {
		if strings.Contains(read(rel), banned) {
			t.Errorf("%s still says %q", rel, banned)
		}
	}
}
