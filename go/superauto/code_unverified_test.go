package superauto

import (
	"fmt"
	"os"
	"path/filepath"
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
