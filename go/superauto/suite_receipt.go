package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The suite receipt: a SuiteStep site routes its RunResult through a write
// effect to {records}/suite-receipt.json. The suite script is the measurer and
// prints the measurement as its last stdout line; the receipt carries that line
// to later steps and to the next skip decision. No file but the receipt holds a
// measurement.
//
// Owns: the measurement line's prefix, its parser, the receipt's path and write
// effect, the identity observation and SuiteEvidence, the one judgement of
// "this measurement is green (or a valid red) for the tree as it is now".
// Does not: run the suite (SuiteStep), decide a route or a repair.
// Extend by: a new fact of a measurement is a field of SuiteMeasurement and a
// clause of SuiteEvidence.

// SuiteReceiptPath is the receipt every SuiteStep site writes.
const SuiteReceiptPath = "{records}/suite-receipt.json"

// suiteMeasurementPrefix starts the suite script's last stdout line.
const suiteMeasurementPrefix = "suite-measurement: "

// ParseSuiteReceipt reads the measurement a suite run printed: the last line of
// the receipt's stdout that starts with the measurement prefix. A skip prints
// the reused line again, so a skip's receipt carries the green measurement.
func ParseSuiteReceipt(r wf.RunResult) (SuiteMeasurement, error) {
	var m SuiteMeasurement
	lines := strings.Split(r.Stdout, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if rest, ok := strings.CutPrefix(strings.TrimRight(lines[i], "\r"), suiteMeasurementPrefix); ok {
			if err := json.Unmarshal([]byte(rest), &m); err != nil {
				return SuiteMeasurement{}, fmt.Errorf("suite receipt measurement line: %w", err)
			}
			return m, nil
		}
	}
	return m, errors.New("suite receipt carries no measurement line")
}

// ParseSuiteReceiptFile reads the receipt file's text back into the RunResult
// it was written from.
func ParseSuiteReceiptFile(text string) (wf.RunResult, error) {
	var r wf.RunResult
	err := json.Unmarshal([]byte(strings.TrimSpace(text)), &r)
	return r, err
}

// suiteReceiptScript writes stdin (base64) to $1 atomically, creating its
// directory.
const suiteReceiptScript = `mkdir -p "$(dirname -- "$1")" || exit 1
t=$(mktemp "$1.XXXXXX") || exit 1
node -e 'process.stdout.write(Buffer.from(require("node:fs").readFileSync(0, "utf8"), "base64"))' > "$t" && mv "$t" "$1" || exit 1`

// persistSuiteReceipt is the write effect a SuiteStep site puts on the edge out
// of the suite step. Commands have no Ctx result accessor, so the site's Route
// hands the effect its own RunResult.
func persistSuiteReceipt(receipt wf.RunResult) wf.Effect {
	b, _ := json.Marshal(receipt)
	return shell.Effect(wf.KeyOf("suite-receipt", "{run}", fmt.Sprintf("%x", sha256.Sum256(b))),
		shell.Run("bash", "-c", suiteReceiptScript, "suite-receipt", wf.PathTemplate(SuiteReceiptPath)).WithStdin(base64.StdEncoding.EncodeToString(b)).In("{workdir}"))
}

// ObserveSuiteReceipt reads the receipt file.
func ObserveSuiteReceipt() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("cat", wf.PathTemplate(SuiteReceiptPath)).In("{workdir}"))
}

// ObserveSuiteIdentity is the read-only identity observation of the checkout
// the workflow runs in (the same capture the suite script measures with).
func ObserveSuiteIdentity() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", suiteIdentityScript+`dir=$1; capture; exit 0`, "suite-identity", wf.PathTemplate("{records}")).In("{workdir}"))
}

// SuiteEvidence is a receipt's measurement read against the identity observed
// now. A nonempty Error always rejects the evidence.
type SuiteEvidence struct {
	Measurement *SuiteMeasurement `json:"measurement"`
	Current     SuiteIdentity     `json:"current"`
	Error       string            `json:"error,omitempty"`
}

// NewSuiteEvidence folds the receipt observation and the identity observation.
func NewSuiteEvidence(receipt, identity shell.Result) SuiteEvidence {
	var e SuiteEvidence
	if err := json.Unmarshal([]byte(identity.Stdout), &e.Current); err != nil || identity.Exit != 0 {
		e.Error = "current suite identity unavailable"
	}
	if receipt.Exit != 0 {
		e.Error = "suite receipt unavailable"
		return e
	}
	run, err := ParseSuiteReceiptFile(receipt.Stdout)
	if err != nil {
		e.Error = "suite receipt unreadable"
		return e
	}
	m, err := ParseSuiteReceipt(run)
	if err != nil {
		e.Error = "suite receipt carries no measurement"
		return e
	}
	e.Measurement = &m
	return e
}

// stable reports a measurement taken over one valid, clean identity that is
// still the current one. Run-moved, dirty, retargeted or unavailable
// measurements are never stable.
func (e SuiteEvidence) stable() bool {
	m := e.Measurement
	return e.Error == "" && m != nil && validSuiteIdentity(m.Before) && m.Before == m.After && m.After == e.Current
}

// Green is a pass on the tree as it is now.
func (e SuiteEvidence) Green() bool {
	return e.stable() && e.Measurement.Status == "pass" && e.Measurement.Exit == 0
}

// Failed is a product red on the tree as it is now: a nonzero exit that is not
// a timeout or an unavailable runner.
func (e SuiteEvidence) Failed() bool {
	m := e.Measurement
	return e.stable() && m.Status == "fail" && m.Exit > 0 && m.Exit < 256 && (m.Exit < 124 || m.Exit > 127)
}

// Usable is a valid pass or fail of the current tree.
func (e SuiteEvidence) Usable() bool { return e.Green() || e.Failed() }
