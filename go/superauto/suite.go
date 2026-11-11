package superauto

import (
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// SuiteParam is the one test-command param of the suite step; sweepCommand and
// test-command are its aliases for one release.
const SuiteParam = "suite-command"

// SuiteOnRed is what a red suite does.
type SuiteOnRed int

const (
	SuiteStall   SuiteOnRed = iota // stall at once (the standalone finish)
	SuiteFixOnce                   // one SweepFix, then the suite again, then a stall (the report sweep)
)

// SuiteFlags tweak the one suite step; the zero value is the standalone
// finish: no prior sweep, run the suite, red stalls.
type SuiteFlags struct {
	OnRed       SuiteOnRed
	SkipIfGreen bool // skip only for revalidated green product inputs and proven run-artifact-only successors
}

// FixAllowed reports whether a red suite gets a fix when fixes were already
// spent: SuiteFixOnce allows one per run (lane A §3.1 item 6, invariant 15).
func (f SuiteFlags) FixAllowed(fixes int) bool { return f.OnRed == SuiteFixOnce && fixes < 1 }

// suiteExitSkipped is the exit code that says the suite was skipped; a suite
// that exits with it itself is reported as 1, so a skip is never faked.
const suiteExitSkipped = 10

// suiteScript retains command exit compatibility; measurement status in the
// artifact independently distinguishes product red from invalid/unavailable.
const suiteScript = suiteIdentityScript + `cmd=$1; dir=$2; skip=$3
mkdir -p "$dir" || exit 125
before=$(capture "$dir/suite-current-identity"); beforevalid=$?
if [ -n "$skip" ] && [ "$beforevalid" -eq 0 ] && reuse; then
 tip=$(cat "$dir/suite-green-tip")
 echo "skipped: green at $tip"; exit 10
fi
rm -f "$dir/suite-green-tip" "$dir/suite-green-identity" "$dir/suite-revalidation.json"
cp "$dir/suite-current-identity" "$dir/suite-before-identity" || exit 125
# Publish a fail-closed pending record before a runner can disappear.
printf '\173"before":%s,"after":null,"command":' "$before" > "$dir/suite-measurement.json"
q "$cmd" >> "$dir/suite-measurement.json"
printf ',"exit":-1,"status":"unavailable"\175\n' >> "$dir/suite-measurement.json"
(eval "$cmd"); rc=$?
[ "$rc" -ne 10 ] || rc=1
after=$(capture "$dir/suite-current-identity"); aftervalid=$?
status=invalid
if [ "$beforevalid" -eq 0 ] && [ "$aftervalid" -eq 0 ] && [ "$before" = "$after" ]; then
 status=fail; [ "$rc" -ne 0 ] || status=pass
fi
case "$rc" in 124|125|126|127) status=unavailable ;; esac
printf '\173"before":%s,"after":%s,"command":' "$before" "$after" > "$dir/suite-measurement.json"
q "$cmd" >> "$dir/suite-measurement.json"
printf ',"exit":%s,"status":"%s"\175\n' "$rc" "$status" >> "$dir/suite-measurement.json"
if [ "$status" = pass ]; then
 git rev-parse HEAD > "$dir/suite-green-tip"
 cp "$dir/suite-before-identity" "$dir/suite-green-identity" || exit 125
 printf '%s\0' "$(git hash-object -- "$dir/suite-measurement.json")" >> "$dir/suite-green-identity"
fi
exit "$rc"`

// SuiteStep builds the test-suite step of the report sweep and the finish.
//
// Owns: the single test-command param and its aliases, the keyed,
// Idempotent, Detached(60m) shell Command, the two flags, and the recorded
// green tip (the command writes <run dir>/suite-green-tip on exit 0).
// Does not: route; each site routes its RunResult (green, red, skipped).
// Extend by: a new suite behaviour is a flag here; superauto.go and finish.go
// never build their own suite command.
func SuiteStep[S any](d *wf.Def, f SuiteFlags) *wf.Command[S] {
	skip := ""
	if f.SkipIfGreen {
		skip = "skip"
	}
	return shell.Command[S](d, shell.Run("bash", "-c", suiteScript, "suite", "{suite-command}", RunDirPath, skip)).
		Key("suite", "{run}").Idempotent().Detached(60 * time.Minute)
}
