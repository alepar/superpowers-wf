package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The finish build gate (spw-x5r C): before Code's Finish, the build command
// runs on the integration tip. Green goes on to Finish. Red files a fix bead
// under the epic, which the next round takes ahead of anything else (nothing
// else is left by then), and goes back to the round, at most
// FinishBuildRedCap times; still red after that goes on to Finish, and the
// recorded fact makes the run not ready, so it hands off partial. Without a
// build-command the gate is skipped: the report's Gates row says the build was
// not checked, and readiness is unchanged (vision ruling, 2026-11-20).

type (
	FinishBuildGate struct{}
	FinishBuild     struct{}
)

// FinishBuildRedCap is how many times a red finish build sends Code back to
// the round with a fix bead.
const FinishBuildRedCap = 2

// FinishBuildPath is the finish build's fact under the run's records: its
// first line is "build-command exit <n>", then the output tail.
const FinishBuildPath = "finish-build.log"

// finishBuildTitle is the fix bead a red finish build files.
const finishBuildTitle = "Integration build red before finish"

// wireFinishBuild declares the gate between Code's round loop and its Finish
// (next) and returns the state the drained and parked edges enter, and the
// count of red finish builds; round is where a red build goes with its fix
// bead.
func wireFinishBuild(d *wf.Def, build wf.Param, next, round wf.State) (wf.State, wf.Counter) {
	gate := wf.NewCompute[FinishBuildGate, bool](d, func(c wf.Ctx) (bool, error) {
		return strings.TrimSpace(c.Param(build)) != "", nil
	})
	run := wf.NewCommand[FinishBuild](d, "bash", "-c", "{"+BuildParam+"}").In("{integrationWorktree}")
	// Every reader of the integration tip holds the run's merge lock.
	wf.Hold(run, d.Lock("merge", wf.LockRunKey))
	reds := d.Counter("finishBuildReds")

	check, skip := gate.To(run, "build-command set: build the integration tip before Finish"), gate.To(next, "no build-command: the build is not checked")
	gate.Route(func(set bool, _ wf.Ctx) wf.Edge[FinishBuildGate] {
		if set {
			return check
		}
		return skip
	}, check, skip)

	green := run.To(next, "integration tip builds: Finish")
	again := run.To(round, "integration tip does not build: a fix bead, back to the round").With(reds.Inc())
	spent := run.To(next, "integration tip still does not build after its fix rounds: Finish, not ready")
	run.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[FinishBuild] {
		fact := finishBuildFact(r)
		switch {
		case r.Exit == 0:
			return green.With(fact)
		case c.Count(reds) < FinishBuildRedCap:
			return again.With(fact, finishBuildFixBead(strconv.Itoa(c.Count(reds)+1), finishBuildOutput(r)))
		}
		return spent.With(fact)
	}, green.With(finishBuildFact(wf.RunResult{})), again.With(finishBuildFact(wf.RunResult{}), finishBuildFixBead("{n}", "{output}")), spent.With(finishBuildFact(wf.RunResult{})))
	// A build that cannot run is not a green build: the fact records it and
	// the run goes on to Finish not ready.
	run.Retry(wf.Retry[FinishBuild](wf.Const(2), spent.With(finishBuildFact(wf.RunResult{Exit: -1, Stderr: "the build command could not run"}))).
		OnClass(wf.Blocked, spent.With(finishBuildFact(wf.RunResult{Exit: -1, Stderr: "the build command was blocked"}))))
	return gate, reds
}

// finishBuildOutput is a build's exit line and output tail.
func finishBuildOutput(r wf.RunResult) string {
	out := r.Stdout + r.Stderr
	if len(out) > buildOutputTail {
		out = "...\n" + out[len(out)-buildOutputTail:]
	}
	return fmt.Sprintf("build-command exit %d\n\n%s", r.Exit, out)
}

// finishBuildFact writes the build's exit and output tail to FinishBuildPath,
// keyed by its content, so each build of the gate is recorded.
func finishBuildFact(r wf.RunResult) wf.Effect {
	text := finishBuildOutput(r)
	return shell.Effect(wf.KeyOf("finish-build", "{epic}", "{invocationId}", fmt.Sprintf("%x", sha256.Sum256([]byte(text)))[:12]),
		shell.Run("bash", "-c", suiteReceiptScript, "finish-build", inRecords(FinishBuildPath)).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(text))).In("{integrationWorktree}"))
}

// finishBuildFixBead files the n-th red finish build's fix bead under the
// epic, keyed so a crash re-run files it once. The output's braces are spaced
// so nothing in it binds as a placeholder.
func finishBuildFixBead(n, output string) wf.Effect {
	title := finishBuildTitle + " (" + n + ")"
	out := output
	if n != "{n}" {
		out = strings.ReplaceAll(output, "{", "{ ")
	}
	return bd.Create(bd.IssueKey("sp:{epic}", title), bd.Issue{
		Title: title, Type: "task", Labels: []string{"sp:{epic}", kindLabel(kindFix)},
		Parent: "{epic}", RootLabel: "sp:{epic}", NoInheritLabels: true,
		Description: "The build command ({" + BuildParam + "}) failed on the integration branch before Finish:\n\n" + out +
			"\n\nMake the integration branch build. This bead is the finish build gate (spw-x5r): the build runs again once it lands.",
	})
}

// FinishBuildRed reads the finish build fact (FinishBuildPath's text): the
// reason the run is not ready when the last finish build was red, "" when it
// was green or never ran.
func FinishBuildRed(fact string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(fact), "\n")
	n, ok := strings.CutPrefix(first, "build-command exit ")
	if !ok || n == "0" {
		return ""
	}
	return "the build command is red on the integration branch at finish (" + first + "; " + FinishBuildPath + ")"
}
