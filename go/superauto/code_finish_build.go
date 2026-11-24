package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/internal/contain"
)

// The finish build gate (spw-x5r C): before Code's Finish, the build command
// runs on the integration tip. Green goes on to Finish. Red files a fix bead
// under the epic, which the next round takes ahead of anything else (nothing
// else is left by then), and goes back to the round, at most
// FinishBuildRedCap times; still red after that goes on to Finish, and the
// recorded fact makes the run not ready, so it hands off partial. Without a
// build-command the gate is skipped: the report's Gates row says the build was
// not checked, and readiness is unchanged (vision ruling, 2026-11-20).
//
// After a green build (or none), the design's smoke command runs (spw-m2j):
// the root epic's sp_smoke metadata, one command that starts the product's
// entry point and exits on its own. Red takes the build's path (a fix bead,
// back to the round, the same cap, then not ready); unset, nothing is
// checked.

type (
	FinishBuildGate struct{}
	FinishBuild     struct{}
	FinishSmokeGate struct{}
	FinishSmoke     struct{}
)

// FinishBuildRedCap is how many times a red finish build sends Code back to
// the round with a fix bead.
const FinishBuildRedCap = 2

// FinishBuildPath records the latest result or waiting reason for each finish check.
const FinishBuildPath = "finish-build.log"

// finishBuildTitle is the fix bead a red finish build files.
const finishBuildTitle = "Integration build red before finish"

// finishSmokeTitle is the fix bead a red smoke command files.
const finishSmokeTitle = "Integration smoke red before finish"

// SmokeMetadata is the root epic's metadata key holding the design's smoke
// command.
const SmokeMetadata = "sp_smoke"

// The smoke script's outcome is its exit code, never its output, which the
// engine may cut: 0 passed, smokeUnset nothing to check, smokeUnreadable the
// epic could not be read (not checked, so not ready), anything else red. A
// smoke command's own exit in the reserved pair is reported as 1.
const (
	smokeUnset      = 90
	smokeUnreadable = 91
	// smokeLimit is the smoke's own deadline in seconds, well inside the
	// shell adapter's: past it the smoke and everything it started are
	// stopped, and it is red (124).
	smokeLimit = "300"
)

// finishSmokeScript reads the epic's ($1) sp_smoke and runs it under the
// super binary's ($3) containment verb with a $2-second deadline: past it, or
// once the smoke returns, nothing it started is left running (spw-m2j). A
// value that is not a non-blank string is configured but unusable: 91.
const finishSmokeScript = `set -u
out=$(bd show "$1" --json 2>&1) || { printf 'bd show %s failed: %s\n' "$1" "$out" >&2; exit 91; }
smoke=$(printf '%s' "$out" | jq -er '(if type == "array" then .[0] else . end) | select(type == "object" and has("id")) | (.metadata // {}) | if type == "object" then .` + SmokeMetadata + ` else error("metadata is not an object") end | if . == null or . == "" then "" elif type == "string" and test("\\S") then . else error("` + SmokeMetadata + ` is not a command: \(tojson)") end' 2>&1) || { printf 'bd show %s gave no usable %s: %s\n' "$1" '` + SmokeMetadata + `' "$smoke" >&2; exit 91; }
[ -n "$smoke" ] || exit 90
[ -x "$3" ] || { printf 'the containment helper %s is not executable\n' "$3" >&2; exit 91; }
printf 'smoke: %s\n' "$smoke"
"$3" ` + contain.Verb + ` --limit "$2" -- bash -c "$smoke" </dev/null
rc=$?
case $rc in 90|91) exit 1 ;; esac
exit "$rc"`

type finishProducerReadiness struct {
	waiting         func(wf.Ctx, string) ([]string, error)
	observes        []wf.Reader
	onRecordFailure wf.State
}

func (r finishProducerReadiness) reason(c wf.Ctx, check string) string {
	if r.waiting == nil {
		return ""
	}
	ids, err := r.waiting(c, check)
	if err != nil {
		return "producer landings could not be verified: " + oneLine(err.Error())
	}
	if len(ids) != 0 {
		return "waiting for producers " + strings.Join(ids, ", ")
	}
	return ""
}

type buildReadiness struct {
	Configured bool   `json:"configured"`
	Waiting    string `json:"waiting,omitempty"`
}

// wireFinishBuild declares the gate between Code's round loop and its Finish
// (next) and returns the state the drained and parked edges enter, and the
// count of red finish builds; round is where a red build goes with its fix
// bead.
func wireFinishBuild(d *wf.Def, build wf.Param, next, round wf.State, readiness ...finishProducerReadiness) (wf.State, wf.Counter) {
	var producers finishProducerReadiness
	if len(readiness) != 0 {
		producers = readiness[0]
	}
	recordFailed := producers.onRecordFailure
	if recordFailed == nil {
		recordFailed = next
	}
	gate := wf.NewCompute[FinishBuildGate](d, func(c wf.Ctx) (buildReadiness, error) {
		if strings.TrimSpace(c.Param(build)) == "" {
			return buildReadiness{}, nil
		}
		return buildReadiness{Configured: true, Waiting: producers.reason(c, "build")}, nil
	}).Observes(producers.observes...)
	run := wf.NewCommand[FinishBuild](d, "bash", "-c", "{"+BuildParam+"}").In("{integrationWorktree}")
	// Every reader of the integration tip holds the run's merge lock.
	wf.Hold(run, d.Lock("merge", wf.LockRunKey))
	reds := d.Counter("finishBuildReds")

	// The smoke runs after the round has drained, when no merge is in flight,
	// so it takes no merge lock (the build's fact on its green edge stays
	// outside the lock, like its red edges').
	smoke := wf.NewCommand[FinishSmoke](d, "bash", "-c", finishSmokeScript, "finish-smoke", "{epic}", smokeLimit, measurementExecutable).In("{integrationWorktree}")

	smokeGate := wf.NewCompute[FinishSmokeGate](d, func(c wf.Ctx) (string, error) {
		return producers.reason(c, "smoke"), nil
	}).Observes(producers.observes...)

	check := gate.To(run, "build-command set: build the integration tip before Finish")
	skip := gate.To(smokeGate, "no build-command: the build is not checked")
	buildWaiting := gate.To(smokeGate, "build producer evidence incomplete: check smoke")
	gate.Route(func(r buildReadiness, _ wf.Ctx) wf.Edge[FinishBuildGate] {
		switch {
		case r.Waiting != "":
			return buildWaiting.With(finishBuildUnchecked(r.Waiting))
		case r.Configured:
			return check
		}
		return skip
	}, check, skip, buildWaiting.With(finishBuildUnchecked("{reason}")))

	smokeCheck := smokeGate.To(smoke, "smoke producer evidence complete: the design's smoke command")
	smokeWaiting := smokeGate.To(next, "smoke producer evidence incomplete: Finish, not ready")
	smokeGate.Route(func(why string, _ wf.Ctx) wf.Edge[FinishSmokeGate] {
		if why != "" {
			return smokeWaiting.With(finishSmokeUnchecked(why))
		}
		return smokeCheck
	}, smokeCheck, smokeWaiting.With(finishSmokeUnchecked("{reason}")))

	buildRecordFailed := gate.To(recordFailed, "could not record missing build producer evidence")
	gate.Retry(wf.Attempts(1, buildRecordFailed).OnClass(wf.Blocked, buildRecordFailed))
	smokeRecordFailed := smokeGate.To(recordFailed, "could not record missing smoke producer evidence")
	smokeGate.Retry(wf.Attempts(1, smokeRecordFailed).OnClass(wf.Blocked, smokeRecordFailed))

	green := run.To(smokeGate, "integration tip builds: the design's smoke command")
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
	run.Retry(wf.Attempts(2, spent.With(finishBuildFact(wf.RunResult{Exit: -1, Stderr: "the build command could not run"}))).
		OnClass(wf.Blocked, spent.With(finishBuildFact(wf.RunResult{Exit: -1, Stderr: "the build command was blocked"}))))

	none := smoke.To(next, "no smoke command: Finish")
	if producers.waiting != nil {
		none = none.With(finishFact("finish-smoke-unset", "smoke", ""))
	}
	unchecked := smoke.To(next, "the smoke command was not checked: Finish, not ready")
	smokeGreen := smoke.To(next, "the smoke command passes on the integration tip: Finish")
	smokeAgain := smoke.To(round, "the smoke command fails: a fix bead, back to the round").With(reds.Inc())
	smokeSpent := smoke.To(next, "the smoke command still fails after its fix rounds: Finish, not ready")
	smoke.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[FinishSmoke] {
		switch {
		case r.Exit == smokeUnset:
			return none
		case r.Exit == smokeUnreadable:
			return unchecked.With(finishSmokeUnchecked("the epic's " + SmokeMetadata + " could not be read: " + strings.TrimSpace(r.Stderr)))
		case r.Exit == 0:
			return smokeGreen.With(finishSmokeFact(r))
		case c.Count(reds) < FinishBuildRedCap:
			return smokeAgain.With(finishSmokeFact(r), finishSmokeFixBead(strconv.Itoa(c.Count(reds)+1), finishOutput("smoke", r)))
		}
		return smokeSpent.With(finishSmokeFact(r))
	}, none, unchecked.With(finishSmokeUnchecked("{why}")), smokeGreen.With(finishSmokeFact(wf.RunResult{})), smokeAgain.With(finishSmokeFact(wf.RunResult{}), finishSmokeFixBead("{n}", "{output}")), smokeSpent.With(finishSmokeFact(wf.RunResult{})))
	// A smoke that cannot run (the adapter failed or hit its own deadline) is
	// not checked: recorded, the run goes on to Finish not ready.
	smoke.Retry(wf.Attempts(1, unchecked.With(finishSmokeUnchecked("the smoke command could not run"))).
		OnClass(wf.Blocked, unchecked.With(finishSmokeUnchecked("the smoke command was blocked"))))
	return gate, reds
}

// finishBuildOutput is a build's exit line and output tail.
func finishBuildOutput(r wf.RunResult) string { return finishOutput("build-command", r) }

// finishOutput is what's exit line and output tail.
func finishOutput(what string, r wf.RunResult) string {
	out := r.Stdout + r.Stderr
	if len(out) > buildOutputTail {
		out = "...\n" + out[len(out)-buildOutputTail:]
	}
	return fmt.Sprintf("%s exit %d\n\n%s", what, r.Exit, out)
}

// Finish records share a file so the existing readiness reader can see both
// checks. Update only the current check so a green check cannot erase a
// waiting or red fact for its neighbor. Import the legacy single-check log
// when updating older run records.
const finishFactScript = `set -eu
mkdir -p -- "$(dirname -- "$1")"
t=$(mktemp "$1.XXXXXX")
trap 'rm -f -- "$t"' EXIT
node -e '
const fs = require("node:fs");
const [path, check] = process.argv.slice(1);
const next = Buffer.from(fs.readFileSync(0, "utf8"), "base64").toString("utf8");
const prior = fs.existsSync(path) ? fs.readFileSync(path, "utf8") : "";
let facts = {};
if (prior.startsWith("{")) {
    facts = JSON.parse(prior);
} else if (prior) {
    facts[prior.startsWith("smoke ") ? "smoke" : "build"] = prior;
}
if (next) {
    facts[check] = next;
} else if (!Object.hasOwn(facts, check)) {
    process.exit(0);
} else {
    delete facts[check];
}
process.stdout.write(JSON.stringify(facts, null, 2) + "\n");
' "$1" "$2" > "$t"
if [ -s "$t" ]; then
    mv -- "$t" "$1"
fi`

func finishFact(key, check, text string) wf.Effect {
	return shell.Effect(wf.KeyWith(key, wf.Template("{epic}"), wf.Template("{invocationId}"), fmt.Sprintf("%x", sha256.Sum256([]byte(text)))[:12]),
		shell.RunWith("bash", "-c", finishFactScript, key, effectRecordPath(FinishBuildPath), check).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(text))).InTemplate(wf.Template("{integrationWorktree}")))
}

func finishBuildFact(r wf.RunResult) wf.Effect {
	return finishFact("finish-build", "build", finishBuildOutput(r))
}

func finishBuildUnchecked(why string) wf.Effect {
	return finishFact("finish-build", "build", "build-command unchecked: "+why)
}

func finishSmokeFact(r wf.RunResult) wf.Effect {
	return finishFact("finish-smoke", "smoke", finishOutput("smoke", r))
}

func finishSmokeUnchecked(why string) wf.Effect {
	return finishFact("finish-smoke", "smoke", "smoke unchecked: "+why)
}

// finishSmokeFixBead files the n-th red finish check's fix bead for the smoke
// command, as finishBuildFixBead does for the build.
func finishSmokeFixBead(n, output string) wf.Effect {
	title := finishSmokeTitle + " (" + n + ")"
	return codeFixIssue(wf.KeyWith("bd", wf.Template("sp:{epic}"), title), bd.Issue{
		Title: title, Type: "task", Labels: []string{"sp:{epic}", kindLabel(kindFix)},
		Parent: "{epic}", RootLabel: "sp:{epic}", NoInheritLabels: true,
		Description: "The design's smoke command (the epic's " + SmokeMetadata + " metadata) failed on the integration branch before Finish:\n\n" + output +
			"\n\nMake the product's entry point start as the smoke command expects. When the command itself is wrong for the product as built, correct the epic's " + SmokeMetadata + " instead and say why. This bead is the finish check (spw-m2j): the build and the smoke run again once it lands.",
	})
}

// finishBuildFixBead files the n-th red finish build's fix bead under the
// epic, keyed so a crash re-run files it once.
func finishBuildFixBead(n, output string) wf.Effect {
	title := finishBuildTitle + " (" + n + ")"
	description := wf.TextOf("The build command (", wf.Template("{"+BuildParam+"}"), ") failed on the integration branch before Finish:\n\n", output,
		"\n\nMake the integration branch build. This bead is the finish build gate (spw-x5r): the build runs again once it lands.")
	return codeFixIssue(wf.KeyWith("bd", wf.Template("sp:{epic}"), title), bd.Issue{
		Title: title, Type: "task", Labels: []string{"sp:{epic}", kindLabel(kindFix)},
		Parent: "{epic}", RootLabel: "sp:{epic}", NoInheritLabels: true,
		Description: description.Raw(),
	}).WithTemplateArg(description, "issue", "Description")
}

// codeFixIssue files a fix under the current epic. The first label is the
// epic label, carried alongside the explicit parent and root label.
func codeFixIssue(key wf.Key, issue bd.Issue) wf.ExternalEffect {
	return bd.Create(key, issue).
		WithTemplateArg(wf.Template("{epic}"), "issue", "Parent").
		WithTemplateArg(wf.Template("sp:{epic}"), "issue", "RootLabel").
		WithTemplateArg(wf.Template("sp:{epic}"), "issue", "Labels", "0")
}

// FinishBuildRed reads the current or legacy finish record and returns the
// reasons any red or unchecked finish checks make the run incomplete.
func FinishBuildRed(fact string) string {
	var checks struct{ Build, Smoke string }
	if strings.HasPrefix(strings.TrimSpace(fact), "{") {
		if err := json.Unmarshal([]byte(fact), &checks); err != nil {
			return "the finish check record could not be read (" + FinishBuildPath + ")"
		}
		var reasons []string
		for _, check := range []string{checks.Build, checks.Smoke} {
			if reason := finishCheckRed(check); reason != "" {
				reasons = append(reasons, reason)
			}
		}
		return strings.Join(reasons, ". ")
	}
	return finishCheckRed(fact)
}

func finishCheckRed(fact string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(fact), "\n")
	if why, ok := strings.CutPrefix(first, "build-command unchecked: "); ok {
		return "the build command was not checked at finish: " + why + " (" + FinishBuildPath + ")"
	}
	if why, ok := strings.CutPrefix(first, "smoke unchecked: "); ok {
		return "the design's smoke command was not checked at finish: " + why + " (" + FinishBuildPath + ")"
	}
	if n, ok := strings.CutPrefix(first, "smoke exit "); ok {
		if n == "0" {
			return ""
		}
		return "the design's smoke command is red on the integration branch at finish (" + first + "; " + FinishBuildPath + ")"
	}
	n, ok := strings.CutPrefix(first, "build-command exit ")
	if !ok || n == "0" {
		return ""
	}
	return "the build command is red on the integration branch at finish (" + first + "; " + FinishBuildPath + ")"
}
