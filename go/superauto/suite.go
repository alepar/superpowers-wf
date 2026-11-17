package superauto

import (
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// SuiteParam is the one test-command param of the suite step; sweepCommand and
// test-command are its aliases for one release.
const SuiteParam = "suite-command"

// BuildParam is the optional command that must pass on the integration branch
// after every merge (the task child's BuildCheck).
const BuildParam = "build-command"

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
	SkipIfGreen bool // skip only when the receipt's measurement passed and the identity is unchanged
	// Round keys the step by the Code round ({ledgerRound}), so each round
	// that merged measures once and a crash re-run of one round does not
	// measure again (loud-failures B6).
	Round bool
}

// FixAllowed reports whether a red suite gets a fix when fixes were already
// spent: SuiteFixOnce allows one per run (lane A §3.1 item 6, invariant 15).
func (f SuiteFlags) FixAllowed(fixes int) bool { return f.OnRed == SuiteFixOnce && fixes < 1 }

// suiteExitSkipped is the exit code that says the suite was skipped; a suite
// that exits with it itself is reported as 1, so a skip is never faked.
const suiteExitSkipped = 10

// suiteScript is the measurer. It captures the client and engine identity
// before and after the command, and prints the measurement as its last stdout
// line; the site routes that RunResult into the suite receipt. Exit stays the
// command's exit (compatibility); the measurement status independently
// distinguishes product red from invalid (identity moved or a tree dirty) and
// unavailable (124-127).
//
// With the skip argument it skips (exit 10) only when the receipt's measurement
// is a pass and the freshly captured identity equals that measurement's after
// identity; the skip prints the reused measurement line again, so the skip's own
// receipt still carries the green measurement. No file other than the receipt is
// read or written.
const suiteScript = suiteIdentityScript + `cmd=$1; dir=$2; skip=$3
receipt="$dir/suite-receipt.json"
now() (
 t=$EPOCHREALTIME
 if [ -n "$t" ]; then t=$(printf '%s' "$t" | tr -d '.,'); echo $((t / 1000)); else echo $(($(date +%s) * 1000)); fi
)
before=$(capture); beforevalid=$?
if [ -n "$skip" ] && [ "$beforevalid" -eq 0 ] && [ -f "$receipt" ]; then
 if reused=$(node -e '
const r=JSON.parse(require("fs").readFileSync(process.argv[1],"utf8"));
const l=String(r.Stdout).split("\n").filter(x=>x.startsWith("suite-measurement: ")).pop();
const m=l?JSON.parse(l.slice(19)):null;
const ok=m!==null&&m.status==="pass"&&m.exit===0&&JSON.stringify(m.after)===JSON.stringify(JSON.parse(process.argv[2]));
if(!ok)process.exit(1);
console.log("skipped: green at "+m.tip);
console.log(l);
' "$receipt" "$before" 2>/dev/null); then
  printf '%s\n' "$reused"; exit 10
 fi
fi
tip=$(git rev-parse HEAD 2>/dev/null)
start=$(now)
(eval "$cmd"); rc=$?
[ "$rc" -ne 10 ] || rc=1
end=$(now)
after=$(capture); aftervalid=$?
status=invalid
if [ "$beforevalid" -eq 0 ] && [ "$aftervalid" -eq 0 ] && [ "$before" = "$after" ]; then
 status=fail; [ "$rc" -ne 0 ] || status=pass
fi
case "$rc" in 124|125|126|127) status=unavailable ;; esac
printf '\nsuite-measurement: \173"before":%s,"after":%s,"command":' "$before" "$after"
q "$cmd"
printf ',"exit":%s,"status":"%s","durationMs":%s,"tip":' "$rc" "$status" "$((end - start))"
q "$tip"
printf '\175\n'
exit "$rc"`

// SuiteStep builds the test-suite step of the report sweep, the finish and the
// standalone super-code.
//
// Keyed on ("suite", "{run}") and measured by its own script: the effect
// result carries the suite-measurement line (before and after identity, exit,
// status, duration and the tip it tested), and each site routes that RunResult
// through persistSuiteReceipt into {records}/suite-receipt.json, the carrier
// for later steps and for the next skip decision. The skip compares the fresh
// identity with the receipt's after identity, never a file the suite wrote.
// Owns: the single test-command param and its aliases, the keyed, Idempotent,
// Detached(60m) shell Command and the two flags.
// Does not: route, or write the receipt; each site routes its RunResult (green,
// red, skipped) and attaches the receipt effect.
// Extend by: a new suite behaviour is a flag here; superauto.go, finish.go and
// code.go never build their own suite command.
func SuiteStep[S any](d *wf.Def, f SuiteFlags) *wf.Command[S] {
	skip := ""
	if f.SkipIfGreen {
		skip = "skip"
	}
	key := []string{"suite", "{run}"}
	if f.Round {
		key = append(key, "round", "{ledgerRound}")
	}
	return shell.Command[S](d, shell.Run("bash", "-c", suiteScript, "suite", "{suite-command}", wf.PathTemplate("{records}"), skip)).
		Key(key...).Idempotent().Detached(60 * time.Minute)
}
