package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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
	return shell.Effect(wf.KeyWith("suite-receipt", wf.Template("{run}"), fmt.Sprintf("%x", sha256.Sum256(b))),
		shell.RunWith("bash", "-c", suiteReceiptScript, "suite-receipt", wf.PathText(SuiteReceiptPath)).WithStdin(base64.StdEncoding.EncodeToString(b)).InTemplate(wf.Template("{workdir}")))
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

// portable is e with every identity portable (portableIdentity), for a
// computed output that keeps it: compare it only with portable identities.
func (e SuiteEvidence) portable() SuiteEvidence {
	e.Current = portableIdentity(e.Current)
	if e.Measurement != nil {
		m := e.Measurement.portable()
		e.Measurement = &m
	}
	return e
}

// portableRoot names a root in a computed identity: a digest of its absolute
// path. Two identities still compare equal exactly when their roots do, and
// no source workspace or state path survives into the run's journaled
// outputs, where a fork could not relocate it. Empty and already portable
// roots are kept.
func portableRoot(p string) string {
	if p == "" || strings.HasPrefix(p, "sha256:") {
		return p
	}
	sum := sha256.Sum256([]byte(p))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

// portableIdentity is s with every root portable (portableRoot).
func portableIdentity(s SuiteIdentity) SuiteIdentity {
	s.Client.Root = portableRoot(s.Client.Root)
	s.Engine.Root = portableRoot(s.Engine.Root)
	s.EngineTarget = portableRoot(s.EngineTarget)
	s.ArtifactDirectory = portableRoot(s.ArtifactDirectory)
	return s
}

// portable is m with both identities portable.
func (m SuiteMeasurement) portable() SuiteMeasurement {
	m.Before, m.After = portableIdentity(m.Before), portableIdentity(m.After)
	return m
}

// maskSuiteRoots replaces, in a receipt's text, each absolute root the raw
// identities name with a token (<client root>, <run records>, <engine root>,
// <engine target>), longest first, so a receipt copied into a computed output
// names no source path (a failing test's stack names files under the client
// root).
func maskSuiteRoots(text string, ids ...SuiteIdentity) string {
	type mask struct{ root, token string }
	var masks []mask
	for _, id := range ids {
		for _, m := range []mask{{id.Client.Root, "<client root>"}, {id.ArtifactDirectory, "<run records>"}, {id.Engine.Root, "<engine root>"}, {id.EngineTarget, "<engine target>"}} {
			if len(m.root) > 1 && strings.HasPrefix(m.root, "/") {
				masks = append(masks, m)
			}
		}
	}
	sort.SliceStable(masks, func(i, j int) bool { return len(masks[i].root) > len(masks[j].root) })
	for _, m := range masks {
		text = strings.ReplaceAll(text, m.root, m.token)
	}
	return text
}

// portableReceipt is a receipt as a computed output keeps it: its
// suite-measurement line carries the portable measurement (so it parses to
// what the record holds), and the rest of its text is masked by the roots of
// that measurement and of extra raw identities (maskSuiteRoots).
func portableReceipt(run wf.RunResult, extra ...SuiteIdentity) wf.RunResult {
	ids := extra
	if m, err := ParseSuiteReceipt(run); err == nil {
		ids = append(ids, m.Before, m.After)
	}
	lines := strings.Split(run.Stdout, "\n")
	for i, line := range lines {
		rest, ok := strings.CutPrefix(line, suiteMeasurementPrefix)
		var m SuiteMeasurement
		if ok && json.Unmarshal([]byte(rest), &m) == nil {
			b, _ := json.Marshal(m.portable())
			lines[i] = suiteMeasurementPrefix + string(b)
			continue
		}
		lines[i] = maskSuiteRoots(line, ids...)
	}
	run.Stdout = strings.Join(lines, "\n")
	run.Stderr = maskSuiteRoots(run.Stderr, ids...)
	return run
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

// ObserveSuiteReceiptFile reads a suite receipt file under {records} when
// present, exiting 0 with empty stdout when absent so optional or mock runs
// never fail observation.
func ObserveSuiteReceiptFile(worktree, relFile string) wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("bash", "-c", `if [ -f "$1" ]; then cat "$1"; fi`, "read-suite-receipt", inRecords(relFile)).
			In(worktree),
	)
}

type suiteReceiptSummary struct {
	Present    bool
	Exit       int
	Status     string
	DurationMs int64
	Tip        string
	OutputTail string
}

func parseSuiteReceiptSummary(res shell.Result, err error) suiteReceiptSummary {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return suiteReceiptSummary{}
	}
	run, err := ParseSuiteReceiptFile(res.Stdout)
	if err != nil {
		return suiteReceiptSummary{}
	}
	out := suiteReceiptSummary{
		Present: true,
		Exit:    run.Exit,
	}
	if m, merr := ParseSuiteReceipt(run); merr == nil {
		out.Status = m.Status
		out.DurationMs = m.DurationMs
		out.Tip = m.Tip
	}
	var stdoutLines []string
	for _, ln := range strings.Split(run.Stdout, "\n") {
		if strings.HasPrefix(strings.TrimRight(ln, "\r"), suiteMeasurementPrefix) {
			continue
		}
		stdoutLines = append(stdoutLines, ln)
	}
	combined := strings.TrimSpace(strings.Join(stdoutLines, "\n"))
	if stderr := strings.TrimSpace(run.Stderr); stderr != "" {
		if combined != "" {
			combined += "\n--- stderr ---\n" + stderr
		} else {
			combined = stderr
		}
	}
	out.OutputTail = truncateSuiteTail(combined, 8192)
	return out
}

func truncateSuiteTail(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	tail := s[len(s)-maxBytes:]
	if idx := strings.IndexByte(tail, '\n'); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	return "... (truncated)\n" + tail
}
