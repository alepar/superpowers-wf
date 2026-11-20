package superauto

import (
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The finish build gate (spw-x5r C): with a build-command set, Code builds the
// integration tip before its Finish. A red build files a fix bead and goes
// back to the round; green then goes on to Finish, and the fact says green.
func TestFinishBuildRedGoesBackToTheRound(t *testing.T) {
	w := newGateWorld()
	newTracker(w)
	wftest.ExitOnce(w, 1, "bash", "-c", "make build")
	wftest.Stdout(w, "main.go:1: undefined: Player\n", "bash", "-c", "make build")
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(buildParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(finishScript()...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "FinishBuild"); n != 2 {
		t.Errorf("FinishBuild ran %d times, want red then green (route %v)", n, tr.Route())
	}
	var filed []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" && strings.Contains(e.KeyID(), finishBuildTitle) {
			filed = append(filed, e.KeyID())
		}
	}
	if len(filed) != 1 || !strings.HasSuffix(filed[0], finishBuildTitle+" (1)") {
		t.Errorf("fix beads %v, want one for the red build", filed)
	}
}

// Still red after FinishBuildRedCap fix rounds, Code goes on to Finish: the
// fact records the red build, which makes the run not ready (partial), never
// a stall.
func TestFinishBuildStillRedGoesOnNotReady(t *testing.T) {
	w := newGateWorld()
	newTracker(w)
	wftest.Exit(w, 1, "bash", "-c", "make build")
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(buildParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(finishScript()...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "FinishBuild"); n != 1+FinishBuildRedCap {
		t.Errorf("FinishBuild ran %d times, want %d (route %v)", n, 1+FinishBuildRedCap, tr.Route())
	}
}

// Without a build-command the gate is skipped (readiness unchanged).
func TestFinishBuildSkippedWithoutBuildCommand(t *testing.T) {
	w := newGateWorld()
	newTracker(w)
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(finishScript()...)
	if tr.Terminal() != "harnessDrained" || routeVisits(tr, "FinishBuild") != 0 || !slices.Contains(tr.Route(), "super-code/FinishBuildGate") {
		t.Errorf("terminal %q route %v: want the gate skipped and Code drained", tr.Terminal(), tr.Route())
	}
}

// Readiness: a parked work task and a red finish build each make the run not
// ready with their reason; a green fact, no fact and parked kept findings do
// not.
func TestReadinessParkedWorkAndFinishBuild(t *testing.T) {
	parked := `[{"id":"t2","title":"Scaffold","kind":"task-redesign","step":"ParkTasks","reason":"needs redesign","parked":true,"prior":"open"},
{"id":"k1","title":"kept","kind":"kept-unsized","step":"x","reason":"r","parked":true,"prior":"open"},
{"id":"t9","title":"back","kind":"task-blocked","step":"ParkTasks","reason":"r","parked":false,"prior":"open"}]`
	got := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true,
		Parked: parked, FinishBuild: "build-command exit 2\n\nboom"})
	if got.Ready {
		t.Fatal("ready with a parked work task and a red finish build")
	}
	want := []string{"work task parked: t2 (task-redesign): needs redesign", FinishBuildRed("build-command exit 2")}
	for _, w := range want {
		if !slices.Contains(got.ReadyReasons, w) {
			t.Errorf("reasons %q lack %q", got.ReadyReasons, w)
		}
	}
	for _, fact := range []string{"", "build-command exit 0\n\nok"} {
		if r := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, FinishBuild: fact}); !r.Ready {
			t.Errorf("fact %q: not ready %q", fact, r.ReadyReasons)
		}
	}
	if r := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, Parked: "unreadable"}); r.Ready {
		t.Error("an unreadable parked.json read as nothing parked")
	}
}
