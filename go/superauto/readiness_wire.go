package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Readiness wiring: how the facts of Readiness reach it, and how its inputs
// are written down. Readiness itself (readiness.go) stays pure.
//
// Owns: the paths of the three receipts (collection, deferrals, computed
// review), the Go effects that write them, the parsers that turn a receipt's
// text into a fact, and ComputeReadiness, the one call every site makes.
// Does not: decide a gate (Readiness does) or read a file (a Compute declares
// the observation and passes the text in).
// Extend by: a new fact is a field of ReadinessSources, a parser here and a
// clause in Readiness.

// Receipts, relative to the records root (compose with inRecords).
const (
	CollectionPath = "collection.json"
	DeferralsPath  = "final-review-deferrals.json"
	ReadinessPath  = "final-readiness.json"
)

// ReadinessSources is everything ComputeReadiness folds into a FinalReview.
// Collection, Deferrals, ScopeRounds and LatestRoast are the text of their
// receipts, empty when the receipt does not exist. LatestRoast is the newest
// code-roast round's typed result. RoastDegraded is the latest code roast's own
// exit: a roast that degraded before it wrote a report leaves no result, which
// must not read as no roast at all.
type ReadinessSources struct {
	RequireObligation bool
	Review            FinalReview
	Suite             SuiteGreen
	Collection        string
	NoCollection      bool // no collection step exists (standalone super-code): complete by construction
	Deferrals         string
	ScopeRounds       string
	LatestRoast       string
	RoastDegraded     bool
	FinishFollows     bool
	// Parked is parked.json's text and FinishBuild the finish build gate's
	// fact (spw-x5r): a parked work task, or a finish build that stayed red,
	// is unfinished work, so the run is not ready.
	Parked      string
	FinishBuild string
	// Gaps is the promotion ledgers' text (promoLedgersObs): a gap the
	// design proceeded past leaves the tree known unsound, so the run is not
	// ready.
	Gaps string
	// GapsUnreadable is why that read failed (gapsUnreadable), "" when it
	// did not: the run is then not ready, with this reason.
	GapsUnreadable string
	// Findings is the findings ledger's text (the ledger I/O pair's read):
	// a Blocking or Should-fix finding the ledger exit parked, or one still
	// open, is unfinished work, so the run is not ready. FindingsUnreadable is why that read
	// is unusable (findingsSource), "" when it is not: an unreadable ledger
	// is not a clean one.
	Findings           string
	FindingsUnreadable string
	Coverage           string
	CoverageUnreadable string
}

// ComputeReadiness drops findings on excluded paths, assembles the facts from
// their receipts and returns the review with Ready, ReadyReasons and
// Acceptance filled. The agent's own verdict is not an input.
func ComputeReadiness(s ReadinessSources) FinalReview {
	review := DropExcludedFindings(s.Review)
	deferrals := ParseDeferrals(s.Deferrals)
	collection := Collection{Complete: true}
	if !s.NoCollection {
		collection = ParseCollection(s.Collection)
	}
	roast := ParseLatestRoastKeys(s.LatestRoast)
	if s.RequireObligation && strings.TrimSpace(s.LatestRoast) != "" {
		var rep RoastReportResult
		if err := json.Unmarshal([]byte(s.LatestRoast), &rep); err == nil && roast.Readable {
			roast.Keys = roastKeys(RoastReportResult{Confirmed: admittedReportFindings(rep.Confirmed)})
		}
	}
	if s.RoastDegraded && roast.Cause == "" {
		roast = LatestRoast{Cause: "degraded: the latest code roast exited degraded and left no readable result of its own"}
	}
	// The ledger is read as report-status reads it (scanFindingsLedger), not
	// through Parse: the Verdict follows the status line for every shape of
	// file. No text is no ledger.
	var parked, open, parkedUnreadable []string
	admitted := map[string]bool{}
	switch {
	case s.FindingsUnreadable != "":
		parkedUnreadable = []string{s.FindingsUnreadable}
	case s.Findings != "":
		var seen bool
		if s.RequireObligation {
			l, err := Parse(s.Findings)
			if err == nil {
				l.Entries = slices.DeleteFunc(l.Entries, func(e LedgerEntry) bool {
					if e.Advisory || !e.Obligation.complete() {
						return true
					}
					admitted[e.ID] = live(e)
					return false
				})
				parked, open, seen = scanFindingsLedger(l.Render())
			}
		} else {
			parked, open, seen = scanFindingsLedger(s.Findings)
		}
		if !seen {
			parked, open = nil, nil
			parkedUnreadable = []string{`the findings ledger has no entries array in the layout report-status reads (a line starting two spaces, then "entries": )`}
		}
	}
	// A dropped Nit fix is listed (open issues, at Nit), never a reason.
	review.Findings = append(review.Findings, droppedNits(s.Parked)...)
	coverageReasons := unmetCoverage(s.Coverage)
	if s.CoverageUnreadable != "" {
		coverageReasons = append(coverageReasons, "coverage dispositions unreadable: "+s.CoverageUnreadable)
	}
	return Readiness(review, ReadinessFacts{
		RequireObligation: s.RequireObligation,
		AdmittedFindings:  admitted,
		SuiteGreen:        s.Suite,
		Collection:        collection,
		Deferrals:         deferrals,
		ScopeGates:        []ScopeGate{ScopeGateFrom(ParseScopeRounds(s.ScopeRounds), roast)},
		FinishFollows:     s.FinishFollows,
		ParkedWork:        parkedWork(s.Parked),
		FinishBuildRed:    FinishBuildRed(s.FinishBuild),
		ParkedFindings:    parked, OpenFindings: open, ParkedFindingsUnreadable: parkedUnreadable,
		CoverageReasons: coverageReasons,
		DesignGaps:      designGaps(s.Gaps),
		DesignGapsUnreadable: func() []string {
			var why []string
			if s.GapsUnreadable != "" {
				why = append(why, s.GapsUnreadable)
			}
			for _, name := range designGapsUnreadable(s.Gaps) {
				why = append(why, name+" could not be read")
			}
			return why
		}(),
	})
}

// DropExcludedFindings returns r without the findings whose path is under
// ReviewExcludes. Checks and Findings stay non-nil.
func DropExcludedFindings(r FinalReview) FinalReview {
	r.Findings = append([]ReviewFinding{}, keptFindings(r.Findings)...)
	if r.Checks == nil {
		r.Checks = []ReviewCheck{}
	}
	return r
}

// SuiteGreenFrom is the suite fact of one suite receipt: green when the latest
// receipt's measurement is a pass and its after identity equals the identity
// observed now. Without a measurement the fact is empty (not green).
func SuiteGreenFrom(e SuiteEvidence) SuiteGreen {
	if e.Measurement == nil {
		return SuiteGreen{}
	}
	return SuiteGreen{Pass: e.Green(), After: e.Measurement.After.Client.Revision, Current: e.Current.Client.Revision}
}

// ParseCollection reads {records}/collection.json. A missing or unreadable
// receipt is an incomplete collection.
func ParseCollection(s string) Collection {
	var c Collection
	if json.Unmarshal([]byte(strings.TrimSpace(s)), &c) != nil {
		return Collection{}
	}
	return c
}

// ParseDeferrals reads {records}/final-review-deferrals.json (a JSON array).
func ParseDeferrals(s string) []FindingDeferral {
	var d []FindingDeferral
	if json.Unmarshal([]byte(strings.TrimSpace(s)), &d) != nil {
		return nil
	}
	return d
}

// ParseLatestRoastKeys reads the newest code-roast round's typed result and
// returns its roast keys. A missing or unreadable result is not readable, and
// neither is the reporter's fallback result: it confirms nothing because the
// reporter failed, not because the findings are resolved.
func ParseLatestRoastKeys(s string) LatestRoast {
	rep, err := parseRoastReportJSON(strings.TrimSpace(s))
	if err != nil {
		return LatestRoast{}
	}
	if roastDegraded(rep) {
		return LatestRoast{Cause: "degraded: the reporter failed and its result carries no confirmed findings"}
	}
	return LatestRoast{Readable: true, Keys: roastKeys(rep)}
}

// ParseScopeRounds reads the scope-rounds observation (a JSON array).
func ParseScopeRounds(s string) []ScopeRound {
	var r []ScopeRound
	if json.Unmarshal([]byte(strings.TrimSpace(s)), &r) != nil {
		return nil
	}
	return r
}

// archiveReview is the review as archived beside the run: Readiness over the
// findings gate alone, because the suite, the collection and the scope gates
// are facts of a later step. Its verdict line is what the collection script
// compares with the review markdown.
func archiveReview(r FinalReview) FinalReview {
	return Readiness(DropExcludedFindings(r), ReadinessFacts{
		SuiteGreen: SuiteGreen{Pass: true, After: "-", Current: "-"},
		Collection: Collection{Complete: true},
	})
}

// receiptWriteScript writes stdin (base64) to $1 atomically, creating its
// directory.
const receiptWriteScript = `mkdir -p "$(dirname -- "$1")" || exit 1
t=$(mktemp "$1.XXXXXX") || exit 1
node -e 'process.stdout.write(Buffer.from(require("node:fs").readFileSync(0, "utf8"), "base64"))' > "$t" && mv "$t" "$1" || exit 1`

// writeFinalReviewMD writes the review markdown the collection script
// archives, at FinalReviewPath, with its reader view before it
// (FinalReviewViewPath), then marks the run's report views. Both are
// rendered from the typed review; no agent writes them.
func writeFinalReviewMD(r FinalReview) wf.Effect {
	md, view := finalReviewDoc(archiveReview(r))
	return shell.Effect(wf.KeyWith("final-review", wf.Template("{run}"), wf.Template("{epic}"), wf.Template("{invocationId}")),
		shell.RunWith("bash", "-c", reportViewWriteScript, "final-review", effectRecordPath(FinalReviewPath), effectRecordPath(FinalReviewViewPath),
			wf.PathText(formatMarkerAsset), effectRecordPath("")).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(viewJSON(view)+"\n"+md))).InTemplate(wf.Template("{integrationWorktree}")))
}

// formatMarkerAsset merges a field into a run's format.json under its lock;
// its `reports` operation marks the run's report views.
const formatMarkerAsset = "{assets}/super-code/scripts/format-marker.mjs"

// reportViewWriteScript writes a rendered report and its view: stdin is base64
// of the view's JSON line, then the markdown. $1 the markdown, $2 the view, $3
// format-marker.mjs, $4 the run's records. The view is written first, then the
// markdown, each to a temporary file renamed into place, then the run's report
// views are marked. A marker that is not set leaves the run on Markdown reads,
// so it fails nothing.
const reportViewWriteScript = `mkdir -p "$(dirname -- "$1")" "$(dirname -- "$2")" || exit 1
node -e '
const fs = require("node:fs");
const [md, view] = process.argv.slice(1);
const text = Buffer.from(fs.readFileSync(0, "utf8"), "base64").toString("utf8");
const i = text.indexOf("\n");
if (i < 0) process.exit(1);
const put = (f, s) => { const t = f + "." + process.pid + ".tmp"; fs.writeFileSync(t, s); fs.renameSync(t, f); };
put(view, text.slice(0, i + 1));
put(md, text.slice(i + 1));
' "$1" "$2" || exit 1
node "$3" reports --records "$4" >&2 || echo "report views not marked" >&2`

// writeReadiness records the computed review at ReadinessPath.
func writeReadiness(r FinalReview) wf.Effect {
	b, _ := json.Marshal(r)
	return shell.Effect(wf.KeyWith("final-readiness", wf.Template("{run}")),
		shell.RunWith("bash", "-c", receiptWriteScript, "final-readiness", effectRecordPath(ReadinessPath)).
			WithStdin(base64.StdEncoding.EncodeToString(b)).InTemplate(wf.Template("{workdir}")))
}

// scopeRoundsScript prints the scope-filter rounds of the run directory $1 as
// a ScopeRound array.
const scopeRoundsScript = `node -e '
const fs = require("node:fs"), path = require("node:path");
const dir = process.argv[1];
const rounds = [];
for (const f of fs.existsSync(dir) ? fs.readdirSync(dir) : []) {
  const m = /^scopeFilter-round-(\d+)\.json$/.exec(f);
  if (!m) continue;
  try {
    const r = JSON.parse(fs.readFileSync(path.join(dir, f), "utf8"));
    rounds.push({ round: Number(m[1]), dispositions: (r.findings || []).map((x) => ({ key: x.key, disposition: x.disposition })) });
  } catch (e) {}
}
process.stdout.write(JSON.stringify(rounds.sort((a, b) => a.round - b.round)));
' "$1"`

// receiptRead prints a receipt file, or nothing when it does not exist.
const receiptReadScript = `cat -- "$1" 2>/dev/null; exit 0`

// latestRoastScript prints the typed result of the newest code-roast (ModePR) round in
// the run directory $1, or nothing when no code roast ran.
var latestRoastScript = strings.Replace(`node -e '
const fs = require("node:fs"), path = require("node:path");
const dir = process.argv[1];
let best = -1, file = "";
for (const f of fs.existsSync(dir) ? fs.readdirSync(dir) : []) {
  const m = /^PATTERN$/.exec(f);
  if (m && Number(m[1]) > best) { best = Number(m[1]); file = f; }
}
if (file) process.stdout.write(fs.readFileSync(path.join(dir, file), "utf8"));
' "$1"`, "PATTERN", latestRoastPattern(), 1)

// latestRoastPattern is RoastReportJSONPath for the code roast (ModePR) as a
// regular expression, so the pattern follows the producer's file name.
func latestRoastPattern() string {
	return strings.NewReplacer(`\{slug\}`, `.+`, `\{mode\}`, string(ModePR), `\{round\}`, `(\d+)`).
		Replace(regexp.QuoteMeta(RoastReportJSONPath))
}

// latestReview picks the review of the newest code invocation that ran one.
func latestReview(results ...CodeResult) *FinalReview {
	for _, r := range slices.Clone(results) {
		if r.ReviewResult != nil {
			return r.ReviewResult
		}
	}
	return nil
}

// latestReviewPath is the path of the review latestReview returns: the
// stamped absolute path the code result carries, "" when it carries none.
func latestReviewPath(results ...CodeResult) string {
	for _, r := range results {
		if r.ReviewResult != nil {
			if r.ReviewArg == "none" {
				return ""
			}
			return r.ReviewArg
		}
	}
	return ""
}

// InvokeCollect is Invoke for report-status --collect with --receipt: the script
// writes its outcome to CollectionPath, a Collection that Readiness reads. The
// script writes a pessimistic receipt first, so an early stop never leaves an
// older complete one.
func InvokeCollect[S any](d *wf.Def, args ...string) Call[S, CollectExit] {
	return Invoke[S](d, ReportStatusCollect, append(args, "--receipt", inRecords(CollectionPath), "--predecessor", "{predecessor}")...)
}

// InvokeCollectVerdict is InvokeCollect with the review's verdict line, which
// is text, on stdin (--verdict -).
func InvokeCollectVerdict[S any](d *wf.Def, verdict string, args ...string) Call[S, CollectExit] {
	return InvokeStdin[S](d, ReportStatusCollect, verdict, append(args, "--verdict", "-", "--receipt", inRecords(CollectionPath), "--predecessor", "{predecessor}")...)
}

// droppedNits are parked.json's dropped Nit fix beads (ParkNitDropped) as
// Nit findings, the report's and the handback's open issues: listed, never a
// readiness reason.
func droppedNits(text string) []ReviewFinding {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	es, err := readParked(shell.Result{Stdout: text})
	if err != nil {
		return nil // parkedWork reports the unreadable record
	}
	var out []ReviewFinding
	for _, e := range es {
		if e.Kind == ParkNitDropped {
			// The dropped Nit is named by its bead id; one that is not a
			// clean path leaves the path empty.
			p, _ := form.Parse[form.RepoPath](e.ID)
			out = append(out, ReviewFinding{Severity: "Nit", Path: p, Title: "dropped: nit: " + e.Title + " (" + e.ID + ")", Detail: e.Reason})
		}
	}
	return out
}

// parkedWork is one line per work task parked.json still holds parked: id,
// kind and cause. An unreadable record reads as one line saying so, never as
// nothing parked.
func parkedWork(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	es, err := readParked(shell.Result{Stdout: text})
	if err != nil {
		return []string{"parked.json unreadable: " + err.Error()}
	}
	var out []string
	for _, e := range es {
		if e.Parked && (e.Kind == ParkTaskBlocked || e.Kind == ParkTaskStranded || e.Kind == ParkTaskRedesign) {
			out = append(out, fmt.Sprintf("%s (%s): %s", e.ID, e.Kind, e.Reason))
		}
	}
	return out
}
