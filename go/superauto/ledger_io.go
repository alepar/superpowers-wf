package superauto

import (
	"encoding/base64"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// FindingsPath is the ledger's file under {records}.
const FindingsPath = "findings.json"

// The ledger I/O pair is the single reader and writer of FindingsPath. It owns
// the path, the missing-file rule (a missing file observes as empty output,
// which Parse reads as the empty ledger) and the effect key scheme; it never
// computes ledger content. The writing compute renders the content with
// Ledger.Render and every writer is a sequential state, never a Map child. New
// ledger file behavior goes here; new ledger content rules go in ledger.go.

// ledgerObservation reads the ledger file, tolerating its absence. An
// Unavailable observation crosses as the engine class; each reader routes it as
// FixLoop routes its observations.
func ledgerObservation() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", receiptReadScript, "findings", inRecords(FindingsPath)))
}

// observedLedger reads and parses the ledger observation; a malformed file is
// an error, never the empty ledger.
func observedLedger(c wf.Ctx, o wf.Observation[shell.Result]) (Ledger, error) {
	lr, err := wf.Observed(c, o)
	if err != nil {
		return Ledger{}, err
	}
	return Parse(lr.Stdout)
}

// ledgerWriteKey is the idempotency key of one ledger write: the writer (a
// source or an exit site), the round, and the per-writer discriminators the
// write signature requires. Two writes in one round that carry different
// content must differ in a discriminator, or the second is skipped as done:
//   - super-code's RoundEnd task-fix write: the round (one write per round);
//   - LedgerWrite: the entry id and the decision sequence;
//   - the fix-loop applied helper: the phase or loop;
//   - a roast round exit: none.
func ledgerWriteKey(writer, round string, discriminators ...string) wf.Key {
	return wf.KeyOf(append([]string{"ledger", writer, round}, discriminators...)...)
}

// ledgerWriteEffect writes the rendered ledger atomically at FindingsPath. It
// names no working directory: the records path is the run's own, and the
// writers include child definitions (super-code's FinalRev) that bind none.
func ledgerWriteEffect(key wf.Key, l Ledger) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", scopePresentScript, "coverage-file", effectRecordPath(FindingsPath)).
		WithStdin(base64.StdEncoding.EncodeToString([]byte(l.Render()))))
}

// ledgerIfAnyScript writes stdin (base64) at $1 with the script in $2 when stdin
// is not empty, and does nothing otherwise.
const ledgerIfAnyScript = `in=$(cat)
if [ -n "$in" ]; then printf '%s' "$in" | bash -c "$2" coverage-file "$1"; fi`

// roundEndLedgerEffect is super-code's RoundEnd task-fix dispute write: one per
// round, keyed by the round, carrying RoundEnd's LedgerWrite (empty when no
// task disputed anything, which writes nothing). No task child writes the
// ledger (spec I1).
func roundEndLedgerEffect() wf.Effect {
	return shell.Effect(ledgerWriteKey("round-end", "{ledgerRound}"), shell.RunWith("bash", "-c", ledgerIfAnyScript, "ledger-round", effectRecordPath(FindingsPath), scopePresentScript).WithStdin("{ledgerWrite}"))
}
