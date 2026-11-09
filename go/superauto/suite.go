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
	SkipIfGreen bool // skip when the suite was recorded green at a tip, only the run dir changed since, and the working tree has no tracked change outside the run dir
}

// FixAllowed reports whether a red suite gets a fix when fixes were already
// spent: SuiteFixOnce allows one per run (lane A §3.1 item 6, invariant 15).
func (f SuiteFlags) FixAllowed(fixes int) bool { return f.OnRed == SuiteFixOnce && fixes < 1 }

// suiteExitSkipped is the exit code that says the suite was skipped; a suite
// that exits with it itself is reported as 1, so a skip is never faked.
const suiteExitSkipped = 10

// suiteScript runs the suite command ($1) and records its green tip under the
// run dir ($2); a non-empty $3 first skips a suite recorded green at a tip
// from which only the run dir changed. Both the skip and the record need a
// clean tree: no tracked change outside the run dir. A dirty tree runs the
// suite but records no tip and drops a stale one. Exit 124 (a timed-out
// suite) is red. The script holds no brace: argv is scanned for unbound
// placeholders, so the functions use subshell bodies.
const suiteScript = `cmd=$1; dir=$2; skip=$3; tipfile=$dir/suite-green-tip
outside() (
  while IFS= read -r p; do
    case $p in "$dir"/*|"") ;; *) exit 0 ;; esac
  done
  exit 1
)
clean() (
  changed=$(git diff --name-only "$@" 2>/dev/null) || exit 1
  ! outside <<EOT
$changed
EOT
)
if [ -n "$skip" ] && [ -f "$tipfile" ]; then
  tip=$(cat "$tipfile")
  if clean "$tip"..HEAD && clean HEAD; then echo "skipped: green at $tip"; exit 10; fi
fi
(eval "$cmd"); rc=$?
if [ $rc -eq 0 ]; then
  if clean HEAD; then mkdir -p "$dir" && git rev-parse HEAD > "$tipfile"; else rm -f "$tipfile"; fi
elif [ $rc -eq 10 ]; then
  rc=1
fi
exit $rc`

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
