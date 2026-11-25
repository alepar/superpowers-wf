package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Vision A1 (spw-x5r): an environment the run lacks is never a blocker. A task
// states each check it could not run in `unverified` and completes: it merges,
// its dependent proceeds, and its line is filed as a verify-elsewhere bead
// (no parent, labelled for the epic), which the report lists under Not
// verified in this environment.
func TestUnverifiedCheckCompletesAndIsFiledForTheReport(t *testing.T) {
	t.Parallel()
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
	for _, f := range unverifiedFilings(w) {
		if f.stdin == "t1: "+unverifiedExample+"\nt1: "+unverifiedExample+"\n"+unverifiedExample {
			filed++
			if f.epic != "E1" || f.task != "t1" {
				t.Errorf("the follow-up is filed for epic %q task %q, want E1 and t1", f.epic, f.task)
			}
		}
	}
	if filed != 1 {
		t.Errorf("%d verify-elsewhere beads for t1's line, want 1", filed)
	}
}

// The form check: every line opens with UnverifiedPrefix and says what.
func TestUnverifiedFormIsChecked(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	impl := wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1, Unverified: []string{unverifiedExample}})
	review := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headH1})
	filed := func(w *wftest.World) int {
		n := 0
		for _, e := range wftest.Applied(w) {
			if e.Adapter == "shell" && strings.Contains(fmt.Sprint(e.Args["argv"]), "unverified-create") && strings.Contains(fmt.Sprint(e.Args["stdin"]), "t1: "+unverifiedExample) {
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
			"A requirement that names a library capability is checked against what the library offers on each platform.",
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

// r4-terra: verify-elsewhere follow-ups that differed only by a trailing full
// stop were filed twice (r1x-7hr vs r1x-6tv). A reported line is normalised
// before its title and key: trimmed, whitespace collapsed, trailing
// punctuation stripped. Normalising is idempotent, and a line that is
// already normal keeps the exact title and key it had, so a bead filed from
// one is found again.
func TestUnverifiedLinesNormaliseBeforeTheirKey(t *testing.T) {
	t.Parallel()
	base := UnverifiedPrefix + "five-minute wall-clock playback needs a responsive interactive terminal"
	variants := []string{base, base + ".", "  " + base + " . ", strings.Replace(base, "wall-clock playback", "wall-clock\n  playback", 1) + ";", base + "..."}
	keys := map[string]bool{}
	for _, eff := range unverifiedBeads(variants, []string{base + "."}) {
		keys[eff.(wf.ExternalEffect).KeyID()] = true // a shell.run per follow-up
	}
	want := wf.KeyOf("verify-elsewhere", "{epic}", unverifiedTitle(base))
	if len(keys) != 1 || !keys[shell.Effect(want, shell.Run("true")).KeyID()] {
		t.Errorf("keys %v, want the one key of the normal line", keys)
	}
	for _, v := range variants {
		n := normaliseUnverified(v)
		if n != base || normaliseUnverified(n) != n {
			t.Errorf("normaliseUnverified(%q) = %q, want %q and idempotent", v, n, base)
		}
	}
	// Commas, quotes and inner punctuation stay: only the end is trimmed.
	inner := UnverifiedPrefix + "Windows/macOS resize, Ctrl-C, and restoration need those hosts"
	if normaliseUnverified(inner+".") != inner {
		t.Errorf("inner punctuation changed: %q", normaliseUnverified(inner+"."))
	}
}

// verify-key review round 1: a follow-up an earlier run filed for the same
// task and check, keyed on its punctuated line (or a long line's digest), is
// found by the normalised check text in its description, open or closed, and
// no second follow-up is filed. Another task's identical check still files.
func TestUnverifiedFilingMatchesALegacyFollowUp(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "jq", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	short := UnverifiedPrefix + "five-minute wall-clock playback needs a responsive interactive terminal"
	long := UnverifiedPrefix + strings.Repeat("physical terminal combinations and Windows/macOS interactive resize, Ctrl-C, and restoration ", 3) + "need those hosts"
	for _, c := range []struct {
		name, legacy, current string
		closed                bool
	}{
		{"punctuated, open", short + ".", short, false},
		{"punctuated, closed", short + ".", short, true},
		{"long, hashed key", long + ".", long, false},
		{"legacy spaced braces", short + " and { os.Interrupt}.", short + " and {os.Interrupt}", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			run := func(stdin string, name string, args ...string) string {
				t.Helper()
				cmd := exec.Command(name, args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
				cmd.Stdin = strings.NewReader(stdin)
				var stderr strings.Builder
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("%s %v: %v: %s%s", name, args, err, out, stderr.String())
				}
				return string(out)
			}
			run("", "git", "init", "-q")
			run("", "bd", "init", "--prefix", "tt")
			// The legacy bead, as the bd adapter filed it from the old title.
			title := strings.ReplaceAll(unverifiedTitle(c.legacy), "{id}", "T1")
			kid := "bd/verify-for:E1/" + title
			var made struct{ ID string }
			if err := json.Unmarshal([]byte(run("", "bd", "create", "--title", title, "--type", "task", "--labels", strings.Join([]string{labelVerifyElsewhere, "verify-for:E1", keptKeyLabel(kid)}, ","),
				"--description", "Task T1 completed without this check: "+c.legacy+"\n\nThe evidence is still owed from a host or service that has what this run lacked.", "--json")), &made); err != nil {
				t.Fatal(err)
			}
			if c.closed {
				run("", "bd", "close", made.ID)
			}
			file := func(id, line string) {
				t.Helper()
				n := normaliseUnverified(line)
				_, input := unverifiedFilingText(n)
				run(strings.ReplaceAll(input.Raw(), "{id}", id), "bash", "-c", unverifiedCreateScript, "unverified-create", "E1", id)
			}
			count := func() int {
				var rows []json.RawMessage
				if err := json.Unmarshal([]byte(run("", "bd", "list", "--label", labelVerifyElsewhere, "--all", "--limit", "0", "--json")), &rows); err != nil {
					t.Fatal(err)
				}
				return len(rows)
			}
			file("T1", c.current)
			file("T1", c.current+".")
			if n := count(); n != 1 {
				t.Errorf("%d follow-ups after refiling T1's check, want the legacy one only", n)
			}
			file("T2", c.current)
			file("T2", c.current)
			if n := count(); n != 2 {
				t.Errorf("%d follow-ups after filing T2's twice, want 2", n)
			}
		})
	}
}

// unverifiedFiling is one verify-elsewhere filing the run applied: the epic
// and task it is filed for, and its stdin (title line, then the check).
type unverifiedFiling struct{ epic, task, stdin string }

func unverifiedFilings(w *wftest.World) []unverifiedFiling {
	var out []unverifiedFiling
	for _, e := range wftest.Applied(w) {
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if e.Adapter != "shell" || len(argv) < 6 || argv[2] != unverifiedCreateScript {
			continue
		}
		in, _ := e.Args["stdin"].(string)
		out = append(out, unverifiedFiling{epic: argv[4], task: argv[5], stdin: in})
	}
	return out
}

// A legacy follow-up with a spaced-brace key is still found by its key
// alone after its verify-elsewhere label is removed, open or closed.
func TestUnverifiedFilingFindsTheExactKeyAlone(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "jq", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	line := UnverifiedPrefix + "checking {os.Interrupt} needs a responsive interactive terminal"
	legacy := strings.ReplaceAll(line, "{", "{ ")
	for _, closed := range []bool{false, true} {
		dir := t.TempDir()
		run := func(stdin string, name string, args ...string) string {
			t.Helper()
			cmd := exec.Command(name, args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
			cmd.Stdin = strings.NewReader(stdin)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s %v: %v: %s%s", name, args, err, out, stderr.String())
			}
			return string(out)
		}
		run("", "git", "init", "-q")
		run("", "bd", "init", "--prefix", "tt")
		file := func(line string) string {
			_, input := unverifiedFilingText(line)
			return strings.TrimSpace(run(strings.ReplaceAll(input.Raw(), "{id}", "T1"), "bash", "-c", unverifiedCreateScript, "unverified-create", "E1", "T1"))
		}
		id := file(legacy)
		run("", "bd", "update", id, "--remove-label", labelVerifyElsewhere)
		if closed {
			run("", "bd", "close", id)
		}
		file(line)
		var rows []json.RawMessage
		if err := json.Unmarshal([]byte(run("", "bd", "list", "--all", "--limit", "0", "--json")), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Errorf("closed %v: %d beads after refiling, want the legacy bead only", closed, len(rows))
		}
	}
}
