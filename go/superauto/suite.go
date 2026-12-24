package superauto

import (
	"fmt"
	"strings"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// SuiteSlowThresholdMs is the non-blocking 10-minute full-suite duration target.
const SuiteSlowThresholdMs int64 = 10 * 60 * 1000

const maxVerifyRecoverVisits = 2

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

// verifySuiteScript measures a suite command in the integration worktree,
// streams its stdout/stderr, prints the suite-measurement line, and atomically
// writes the wf.RunResult JSON receipt to $2 without literal braces.
const verifySuiteScript = suiteIdentityScript + `cmd=$1; receipt=$2
dir=$(dirname -- "$receipt")
rm -f -- "$receipt"
now() (
 t=$EPOCHREALTIME
 if [ -n "$t" ]; then t=$(printf '%s' "$t" | tr -d '.,'); echo $((t / 1000)); else echo $(($(date +%s) * 1000)); fi
)
before=$(capture); beforevalid=$?
tip=$(git rev-parse HEAD 2>/dev/null || true)
outtmp=; errtmp=; mtmp=
trap 'rm -f -- "$outtmp" "$errtmp" "$mtmp"' EXIT INT TERM
outtmp=$(mktemp) || exit 1
errtmp=$(mktemp) || exit 1
mtmp=$(mktemp) || exit 1
start=$(now)
bash -c "$cmd" >"$outtmp" 2>"$errtmp"; rc=$?
end=$(now)
after=$(capture); aftervalid=$?
status=invalid
if [ "$beforevalid" -eq 0 ] && [ "$aftervalid" -eq 0 ] && [ "$before" = "$after" ]; then
 status=fail; [ "$rc" -ne 0 ] || status=pass
fi
case "$rc" in 124|125|126|127) status=unavailable ;; esac
(
 printf '\nsuite-measurement: \173"before":%s,"after":%s,"command":' "$before" "$after"
 q "$cmd"
 printf ',"exit":%s,"status":"%s","durationMs":%s,"tip":' "$rc" "$status" "$((end - start))"
 q "$tip"
 printf '\175\n'
) >"$mtmp"
cat "$outtmp"
cat "$errtmp" >&2
cat "$mtmp"
python3 -c '
import json, os, sys
rc = int(sys.argv[1])
out_p, err_p, m_p, dest = sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5]
def tail(p, cap):
    try:
        with open(p, "rb") as f:
            b = f.read()
        if len(b) > cap:
            b = b[-cap:]
        return b.decode("utf-8", errors="replace")
    except Exception:
        return ""
out_s = tail(out_p, 16384) + tail(m_p, 16384)
err_s = tail(err_p, 8192)
d = os.path.dirname(dest)
if d:
    os.makedirs(d, exist_ok=True)
tmp = dest + ".tmp." + str(os.getpid())
with open(tmp, "w", encoding="utf-8") as f:
    json.dump(dict(Exit=rc, Stdout=out_s, Stderr=err_s), f)
os.replace(tmp, dest)
' "$rc" "$outtmp" "$errtmp" "$mtmp" "$receipt" 2>/dev/null || true
exit "$rc"`

// isValidSuitePass reports whether a zero-exit VerifySuite run recorded a
// clean, stable pass measurement bound to expectedHead.
func isValidSuitePass(r wf.RunResult, expectedHead string) bool {
	if r.Exit != 0 {
		return false
	}
	m, err := ParseSuiteReceipt(r)
	if err != nil {
		return false
	}
	if m.Status != "pass" || m.Exit != 0 || !validSuiteIdentity(m.Before) || m.Before != m.After {
		return false
	}
	if isCommitID(expectedHead) {
		if m.Tip != expectedHead || m.After.Client.Revision != expectedHead {
			return false
		}
	}
	return true
}

// isSuiteUnavailable reports whether a VerifySuite exit represents a missing or
// timed-out runner (exit 124-127 or measurement status "unavailable") rather
// than a product test failure that VerifyRecover can repair.
func isSuiteUnavailable(r wf.RunResult) bool {
	if r.Exit >= 124 && r.Exit <= 127 {
		return true
	}
	if m, err := ParseSuiteReceipt(r); err == nil && m.Status == "unavailable" {
		return true
	}
	return false
}

func validateVerifyRecover(o VerifyRecoverOutput) error {
	if strings.TrimSpace(o.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if o.PreExistingOnly {
		if strings.TrimSpace(o.Head) != "" {
			return fmt.Errorf("head must be empty when preExistingOnly is true")
		}
		if o.TestsPassed {
			return fmt.Errorf("testsPassed must be false when preExistingOnly is true")
		}
		return nil
	}
	if !o.TestsPassed {
		return fmt.Errorf("testsPassed must be true unless preExistingOnly is true")
	}
	if !isCommitID(o.Head) {
		return fmt.Errorf("head %q must be a full lowercase commit SHA unless preExistingOnly is true", o.Head)
	}
	return nil
}

func verifyRecoverCheck() wf.Check[VerifyRecoverOutput] {
	exampleSHA := "0123456789abcdef0123456789abcdef01234567"
	return wf.Checkf("verify-recover-output", func(o VerifyRecoverOutput, _ wf.Ctx) error {
		return validateVerifyRecover(o)
	}).
		Accepts(VerifyRecoverOutput{Head: exampleSHA, TestsPassed: true, Summary: "Fixed cross-task regression and verified failing tests."}).
		Refuses(VerifyRecoverOutput{Head: exampleSHA, TestsPassed: false, Summary: "Attempted fix."}, "testsPassed must be true unless preExistingOnly is true")
}
