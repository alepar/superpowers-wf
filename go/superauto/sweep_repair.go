package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Repair records live under the declared run directory, separate from Code's
// buckets. Engine journal replay and report-phase resume read the same record.
type sweepRepairRecord struct {
	Receipts        []wf.RunResult     `json:"receipts"`
	Measurements    []SuiteMeasurement `json:"measurements"`
	Diagnoses       []topSweepFixOut   `json:"diagnoses"`
	Invocations     []string           `json:"invocations"`
	Pending         string             `json:"pending,omitempty"`
	FinalGreen      bool               `json:"finalGreen"`
	InitialFailures int                `json:"initialFailures"`
	BeadIDs         []string           `json:"beadIds"`
}

type sweepTest struct {
	ID       string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Status   string `json:"status"`
	Evidence string `json:"evidence"`
}

type sweepCause struct {
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Tests       []string `json:"tests"`
	Evidence    []string `json:"evidence"`
	InScope     bool     `json:"inScope"`
	Attribution string   `json:"attribution"` // run, pre-run, unconfirmed
}

// sweepSuiteRead is the report sweep's reading of its suite receipt
// against the identity observed now.
type sweepSuiteRead struct {
	Source      SuiteEvidence     `json:"source"`
	Measurement SuiteMeasurement  `json:"measurement"`
	Receipt     wf.RunResult      `json:"receipt"`
	Usable      bool              `json:"usable"`
	Record      sweepRepairRecord `json:"record"`
}

// repairGroups authorizes work only from an attributed, measured failure. The
// second repair is one regression bead covering only initially passing tests.
func repairGroups(record sweepRepairRecord, diagnosis topSweepFixOut) []sweepCause {
	if record.Pending != "" || len(record.Invocations) >= 2 || len(record.Measurements) == 0 || len(record.Measurements) > 2 {
		return nil
	}
	if !validSweepTests(diagnosis.Tests) {
		return nil
	}
	failing := map[string]bool{}
	for _, test := range diagnosis.Tests {
		if test.Status == "fail" && test.ID != "" && test.Evidence != "" {
			failing[test.ID] = true
		}
	}
	previouslyGreen := map[string]bool{}
	if len(record.Invocations) == 1 {
		if len(record.Diagnoses) == 0 || !validSweepTests(record.Diagnoses[0].Tests) {
			return nil
		}
		for _, test := range record.Diagnoses[0].Tests {
			if test.Status == "pass" && test.Evidence != "" {
				previouslyGreen[test.ID] = true
			}
		}
	}
	groups := []sweepCause{}
	for _, group := range diagnosis.Groups {
		if group.Key == "" || group.Title == "" || group.Description == "" || !group.InScope || group.Attribution != "run" || len(group.Evidence) == 0 || slices.ContainsFunc(group.Evidence, func(e string) bool { return strings.TrimSpace(e) == "" }) || len(group.Tests) == 0 {
			continue
		}
		valid := true
		for _, test := range group.Tests {
			if !failing[test] || (len(record.Invocations) == 1 && !previouslyGreen[test]) {
				valid = false
			}
		}
		if !valid {
			continue
		}
		if i := slices.IndexFunc(groups, func(g sweepCause) bool { return g.Key == group.Key }); i >= 0 {
			groups[i].Tests = append(groups[i].Tests, group.Tests...)
			groups[i].Evidence = append(groups[i].Evidence, group.Evidence...)
		} else {
			groups = append(groups, group)
		}
	}
	if len(record.Invocations) == 1 && len(groups) > 0 {
		combined := sweepCause{Key: "regression", Title: "Repair sweep regressions", Description: "Repair only newly failing previously-green tests within the approved spec.", InScope: true, Attribution: "run"}
		for _, g := range groups {
			combined.Tests = append(combined.Tests, g.Tests...)
			combined.Evidence = append(combined.Evidence, g.Evidence...)
			combined.Description += "\n" + g.Description
		}
		return []sweepCause{combined}
	}
	return groups
}

func repairInvocation(record sweepRepairRecord) string {
	return fmt.Sprintf("sweep-repair-%d", len(record.Invocations)+1)
}

const sweepRecordScript = `mkdir -p "$1" || exit 1
t=$(mktemp "$1/sweep-repair.XXXXXX") || exit 1
node -e 'process.stdout.write(Buffer.from(require("node:fs").readFileSync(0, "utf8"), "base64"))' > "$t" && mv "$t" "$1/sweep-repair.json" || exit 1`

func persistSweepRepair(record sweepRepairRecord) wf.Effect {
	b, _ := json.Marshal(record)
	return shell.Effect(wf.KeyOf("sweep-record", fmt.Sprintf("%x", sha256.Sum256(b))), shell.Run("bash", "-c", sweepRecordScript, "sweep-record", inRecords("")).WithStdin(base64.StdEncoding.EncodeToString(b)).In("{workdir}"))
}

// sweepRecordResetScript removes a sweep record carried from a predecessor:
// a missing record reads as the empty one (readSweepRepairScript), and a fresh
// run with no predecessor has none, so there it does nothing.
const sweepRecordResetScript = `rm -f "$1/sweep-repair.json"`

// resetCarriedSweepRepair is the fresh path's keyed removal of a carried sweep
// record (sweepRecordResetScript).
func resetCarriedSweepRepair() wf.Effect {
	return shell.Effect(wf.KeyOf("sweep-reset", "{run}"), shell.Run("bash", "-c", sweepRecordResetScript, "sweep-reset", inRecords("")).In("{workdir}"))
}

// Only the sweep field changes. Latest Code buckets and cleanup facts retain
// their original bytes, including unknown/new fields owned by other phases.
const sweepFactsScript = `t=$(mktemp "$1.XXXXXX") || exit 1
V="$2" awk '
/^codeBuckets:/ { bucket=1; seen=1; print; print "  sweep: " ENVIRON["V"]; next }
bucket && /^[ \t]+sweep:/ { next }
bucket && /^[^ \t]/ { bucket=0 }
{ print }
END { if (!seen) { print "codeBuckets:"; print "  sweep: " ENVIRON["V"] } }
' "$1" > "$t" && mv "$t" "$1" || exit 1`

// sweepFactOf is the sweep fact an invalid or unavailable measurement writes.
func sweepFactOf(status string) string {
	if status == "unavailable" {
		return "UNAVAILABLE measurement"
	}
	return "INVALID measurement"
}

func sweepFacts(m SuiteMeasurement) wf.Effect {
	fact := sweepFactOf(m.Status)
	if m.Status == "pass" {
		fact = "unified suite command: 1 passed, 0 failed, 0 errors @ " + m.Before.Client.Revision
	}
	if m.Status == "fail" {
		fact = "FAIL unified suite @ " + m.Before.Client.Revision
	}
	return shell.Effect(wf.KeyOf("sweep-facts", fact), shell.Run("bash", "-c", sweepFactsScript, "sweep-facts", inRecords(RunMDPath), fact).In("{workdir}"))
}

// sweepDirtyNoteCap bounds, in bytes, the dirty-tree note the sweep's run.md
// facts carry; sweepDirtyFactsScript passes the same number to its renderer.
const sweepDirtyNoteCap = 2048

// sweepDirtyFactsScript names a dirty tree in run.md's sweep line and
// sweepFix, after the plain invalid facts are written. No path reaches it as
// argument or stdin text, where the workflow would bind a literal {name} in a
// file name and an argument has a size limit: it reads the receipt's
// measurement from disk and, when that names no dirty tree, captures the
// identity now. The first dirty tree among the measurement's before and
// after and the identity now is rendered as "client tree dirty, N paths: a,
// b, …" within sweepDirtyNoteCap bytes, then "… (+K more)" for paths the
// identity did not name, or "… (+K more, truncated)" when the byte cap cut
// it. Nothing dirty: nothing is written.
// Arguments: the records directory, run.md, the invalid sweep fact and the
// sweepFix text the note follows.
const sweepDirtyFactsScript = suiteIdentityScript + `recs=$1; runmd=$2; fact=$3; fix=$4
dir=$recs
now=$(capture)
note=$(printf '%s' "$now" | node -e '
const fs = require("fs");
const cap = Number(process.argv[2]);
const ids = [];
try {
 const r = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
 const l = String(r.Stdout).split("\n").filter(x => x.startsWith("suite-measurement: ")).pop();
 if (l) { const m = JSON.parse(l.slice(19)); ids.push(m.before, m.after); }
} catch (e) {}
try { ids.push(JSON.parse(fs.readFileSync(0, "utf8"))); } catch (e) {}
const bytes = s => Buffer.byteLength(s);
for (const id of ids) for (const name of ["client", "engine"]) {
 const t = id && id[name];
 if (!t || t.clean || !(t.dirtyCount > 0)) continue;
 const paths = String(t.dirty || "").split("\n").filter(Boolean);
 let out = name + " tree dirty, " + t.dirtyCount + (t.dirtyCount === 1 ? " path: " : " paths: ");
 let shown = 0, cut = false;
 for (const p of paths) {
  const next = (shown ? ", " : "") + p;
  if (bytes(out + next) + 40 > cap) { cut = true; break; }
  out += next; shown++;
 }
 if (shown < t.dirtyCount) out += (shown ? ", " : "") + "… (+" + (t.dirtyCount - shown) + " more" + (cut ? ", truncated" : "") + ")";
 process.stdout.write(out);
 process.exit(0);
}
' "$recs/suite-receipt.json" 2048) || exit 1
[ -n "$note" ] || exit 0
sweep_facts() (
` + sweepFactsScript + `
)
run_field() (
` + runFieldScript + `
)
sweep_facts "$runmd" "$fact — $note" && run_field sweepFix "$fix; $note" "$runmd"`

// sweepDirtyFacts is the run.md write that names a dirty tree after the
// invalid facts fact and fix (sweepDirtyFactsScript), when one of ids is
// dirty with its paths named; none otherwise. Its key is a digest of the
// dirty paths and counts, which never pass through workflow binding.
func sweepDirtyFacts(fact, fix string, ids ...SuiteIdentity) []wf.Effect {
	h := sha256.New()
	dirty := false
	for _, id := range ids {
		for _, tree := range []SuiteRepository{id.Client, id.Engine} {
			if !tree.Clean && tree.DirtyCount > 0 {
				dirty = true
			}
			fmt.Fprintf(h, "%d\x00%s\x00", tree.DirtyCount, tree.Dirty)
		}
	}
	if !dirty {
		return nil
	}
	return []wf.Effect{shell.Effect(wf.KeyOf("sweep-dirty-facts", "{run}", fmt.Sprintf("%x", h.Sum(nil))),
		shell.Run("bash", "-c", sweepDirtyFactsScript, "sweep-dirty-facts", inRecords(""), inRecords(RunMDPath), fact, fix).In("{workdir}"))}
}

// Collection intent uses the existing collection schema and history validator.
// A prior incomplete invocation blocks a different launch; replay of this same
// unsettled intent is idempotent. Only Code's actual settled exit collects it.
const sweepCollectionIntentScript = `const fs=require('node:fs'),path=require('node:path');
const [run,id,workspace,helper]=process.argv.slice(1);
const h=require(path.resolve(helper));
let text=fs.readFileSync(run,'utf8');
const history=h.collectionHistory(text);
if(history.errors)process.exit(3);
for(const [key,record] of history.latest)if(key!==id&&(!record.settled||!record.complete))process.exit(3);
const previous=history.latest.get(id);
if(previous)process.exit(previous.settled?3:0);
const record=Object.fromEntries([['invocationId',id],['workspace',path.resolve(workspace)],['reviewPath',null],['review','pending'],['required',[]],['settled',false]]);
if(!h.validCollection(record))process.exit(2);
const lines=text.trimEnd().split('\n');let start=lines.indexOf('approvals:');if(start<0){lines.push('approvals:');start=lines.length-1;}
let end=start+1;while(end<lines.length&&!/^[A-Za-z][A-Za-z0-9-]*:/.test(lines[end]))end++;
lines.splice(end,0,'- review-collection · '+JSON.stringify(record));
const temp=run+'.intent-'+process.pid;fs.writeFileSync(temp,lines.join('\n')+'\n');fs.renameSync(temp,run);`

const readSweepRepairScript = `if [ -f "$1" ]; then cat "$1"; else printf '{}\n'; fi`

type sweepPreparation struct {
	Record  sweepRepairRecord `json:"record"`
	Attempt int               `json:"sweepAttempt"`
	Reuse   bool              `json:"reuse"`
}

// decodeSweepReceipt reads the receipt and the current identity into the
// sweep's check. This is only consumer routing: SuiteEvidence is the sole
// authority for whether the measurement is usable.
func decodeSweepReceipt(receipt, identity shell.Result) sweepSuiteRead {
	evidence := NewSuiteEvidence(receipt, identity)
	check := sweepSuiteRead{Source: evidence, Usable: evidence.Usable()}
	if run, err := ParseSuiteReceiptFile(receipt.Stdout); err == nil {
		check.Receipt = run
	}
	if evidence.Measurement != nil {
		check.Measurement = *evidence.Measurement
	}
	return check
}

// Positive pass evidence is unusable if the same measurement names that test
// twice; in particular a concurrent fail entry cannot be hidden by a pass.
func validSweepTests(tests []sweepTest) bool {
	seen := map[string]bool{}
	for _, test := range tests {
		if test.ID == "" || test.Evidence == "" || (test.Status != "pass" && test.Status != "fail") || seen[test.ID] {
			return false
		}
		seen[test.ID] = true
	}
	return len(tests) > 0
}

func diagnosedRepairRecord(record sweepRepairRecord, diagnosis topSweepFixOut) sweepRepairRecord {
	if len(record.Diagnoses) == 0 {
		for _, test := range diagnosis.Tests {
			if test.Status == "fail" {
				record.InitialFailures++
			}
		}
	}
	record.Diagnoses = append(record.Diagnoses, diagnosis)
	return record
}

func sweepRepairSummary(record sweepRepairRecord, m SuiteMeasurement) string {
	return fmt.Sprintf("initial failures=%d; beads=%s; %d reviewed repair invocations collected; final suite %s @ %s", record.InitialFailures, strings.Join(record.BeadIDs, ","), len(record.Invocations), m.Status, m.Before.Client.Revision)
}
