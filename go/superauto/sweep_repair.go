package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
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
	ID       string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"2000"`
	Status   string `json:"status" maxlen:"2000"`
	Evidence string `json:"evidence" maxlen:"2000"`
}

type sweepCauseSubmission struct {
	Key         string   `json:"key" maxlen:"2000"`
	Title       string   `json:"title" maxlen:"2000"`
	Description string   `json:"description" maxlen:"2000"`
	Work        string   `json:"scopeWork,omitempty" maxlen:"2000"`
	Paths       []string `json:"scopePaths,omitempty" maxlen:"2000"`
	Tests       []string `json:"tests" maxlen:"2000"`
	Evidence    []string `json:"evidence" maxlen:"2000"`
	InScope     bool     `json:"inScope"`
	Attribution string   `json:"attribution" maxlen:"2000"`
}

func submittedSweepDiagnosis(in sweepFixSubmission) topSweepFixOut {
	out := topSweepFixOut{Fixed: in.Fixed, Tests: in.Tests, InvocationID: in.InvocationID}
	for _, group := range in.Groups {
		out.Groups = append(out.Groups, sweepCause{Key: group.Key, Title: group.Title, Description: group.Description,
			Work: group.Work, Paths: group.Paths, Tests: group.Tests, Evidence: group.Evidence,
			InScope: group.InScope, Attribution: group.Attribution})
	}
	return out
}

type sweepCause struct {
	Key         string                  `json:"key"`
	Title       string                  `json:"title"`
	Description string                  `json:"description"`
	Work        string                  `json:"scopeWork,omitempty"`
	Paths       []string                `json:"scopePaths,omitempty"`
	BlockedBy   []string                `json:"scopeBlockedBy,omitempty"`
	ScopeRepair *scopeRepairReplacement `json:"scopeRepair,omitempty"`
	Tests       []string                `json:"tests"`
	Evidence    []string                `json:"evidence"`
	InScope     bool                    `json:"inScope"`
	Attribution string                  `json:"attribution"` // run, pre-run, unconfirmed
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

// repairGroups authorizes separate operations from attributed, measured failures.
// On the second repair, only initially passing tests are eligible.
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
	return groups
}

// The second invocation files one bead after scope has graded each operation.
func sweepRepairIssues(epic, invocation string, groups []sweepCause, scoped bool) []bd.Issue {
	if invocation == "sweep-repair-2" && len(groups) > 0 {
		combined := sweepCause{
			Key: "regression", Title: "Repair sweep regressions",
			Description: "Repair only newly failing previously-green tests within the approved spec.",
		}
		for _, group := range groups {
			combined.Tests = append(combined.Tests, group.Tests...)
			combined.Evidence = append(combined.Evidence, group.Evidence...)
			if scoped {
				combined.Description += "\n\n" + group.Work + "\nAllowed paths: " + strings.Join(group.Paths, ", ")
				if group.ScopeRepair != nil {
					combined.Description += "\nDirect check at accepted head: " + group.ScopeRepair.Check
				}
			} else {
				combined.Description += "\n" + group.Description
			}
		}
		groups = []sweepCause{combined}
	}
	var issues []bd.Issue
	for _, group := range groups {
		title := "sweep-" + invocation + "/" + group.Key + ": " + group.Title
		body := group.Description + "\nScope fence: approved spec only; preserve Goal.\nTests: " + strings.Join(group.Tests, ", ") +
			"\nEvidence: " + strings.Join(group.Evidence, ", ")
		issues = append(issues, withRecord(designIssueIn(epic, title, body, "sp:"+epic), spData{Kind: spKindFix, Covers: []string{group.Key}}))
	}
	return issues
}

func repairInvocation(record sweepRepairRecord) string {
	return fmt.Sprintf("sweep-repair-%d", len(record.Invocations)+1)
}

const sweepRecordScript = `mkdir -p "$1" || exit 1
t=$(mktemp "$1/sweep-repair.XXXXXX") || exit 1
node -e 'process.stdout.write(Buffer.from(require("node:fs").readFileSync(0, "utf8"), "base64"))' > "$t" && mv "$t" "$1/sweep-repair.json" || exit 1`

func persistSweepRepair(record sweepRepairRecord) wf.Effect {
	b, _ := json.Marshal(record)
	return shell.Effect(wf.KeyOf("sweep-record", fmt.Sprintf("%x", sha256.Sum256(b))), shell.RunWith("bash", "-c", sweepRecordScript, "sweep-record", effectRecordPath("")).WithStdin(base64.StdEncoding.EncodeToString(b)).InTemplate(wf.Template("{workdir}")))
}

// sweepRecordResetScript removes a sweep record carried from a predecessor:
// a missing record reads as the empty one (readSweepRepairScript), and a fresh
// run with no predecessor has none, so there it does nothing.
const sweepRecordResetScript = `rm -f "$1/sweep-repair.json"`

// resetCarriedSweepRepair is the fresh path's keyed removal of a carried sweep
// record (sweepRecordResetScript).
func resetCarriedSweepRepair() wf.Effect {
	return shell.Effect(wf.KeyOf("sweep-reset", "{run}"), shell.RunWith("bash", "-c", sweepRecordResetScript, "sweep-reset", effectRecordPath("")).In("{workdir}"))
}

// Only the sweep field changes. Latest Code buckets and cleanup facts retain
// their original bytes, including unknown/new fields owned by other phases.
const sweepFactsScript = runRecordArg + `if [ -n "$RR" ]; then node "$RR" bucket --run "$1" --key sweep --value "$2"; rc=$?; [ "$rc" = 7 ] || exit "$rc"; fi
t=$(mktemp "$1.XXXXXX") || exit 1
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
	fact := func() string {
		switch m.Status {
		case "pass":
			return "unified suite command: 1 passed, 0 failed, 0 errors @ " + m.Before.Client.Revision
		case "fail":
			return "FAIL unified suite @ " + m.Before.Client.Revision
		default:
			return sweepFactOf(m.Status)
		}
	}()
	return shell.Effect(wf.KeyOf("sweep-facts", fact), shell.RunWith("bash", "-c", sweepFactsScript, "sweep-facts", effectRecordPath(RunMDPath), fact, runRecordScript).InTemplate(wf.Template("{workdir}")))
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
const sweepDirtyFactsScript = runRecordArg + suiteIdentityScript + `recs=$1; runmd=$2; fact=$3; fix=$4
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
		shell.RunWith("bash", "-c", sweepDirtyFactsScript, "sweep-dirty-facts", effectRecordPath(""), effectRecordPath(RunMDPath), fact, fix, runRecordScript).InTemplate(wf.Template("{workdir}")))}
}

// Collection intent uses the existing collection schema and history validator,
// scoped to this run (collection-records.cjs runScope): a successor's
// inherited rows never block it, and the row it writes carries its run.
// A prior incomplete invocation blocks a different launch; replay of this same
// unsettled intent is idempotent. Only Code's actual settled exit collects it.
// sweepIntentRecheckScript exits 0 when the run's latest collection record
// for the invocation exists and is pending (not settled), as
// sweepCollectionIntentScript leaves it; otherwise it prints why. It reads
// the records (collection-records.cjs approvalRecords) and writes nothing.
const sweepIntentRecheckScript = `const path=require('node:path');
const [run,id,helper,predecessor]=process.argv.slice(1);
const h=require(path.resolve(helper));
let records;try{records=h.approvalRecords(run)}catch(e){console.log('run record unreadable');process.exit(1)}
const opts=predecessor!==undefined?Object.fromEntries([['predecessor',predecessor]]):undefined;
const r=h.collectionHistory(records,h.runScope(run,opts)).latest.get(id);
if(!r){console.log('no collection record for the invocation');process.exit(1)}
if(r.settled){console.log('the invocation is already settled');process.exit(1)}`

const sweepCollectionIntentScript = `const fs=require('node:fs'),path=require('node:path');
const [run,id,workspace,helper,predecessor]=process.argv.slice(1);
const h=require(path.resolve(helper));
let text=fs.readFileSync(run,'utf8');
const opts=predecessor!==undefined?Object.fromEntries([['predecessor',predecessor]]):undefined;
const scope=h.runScope(run,opts);
let records;try{records=h.approvalRecords(run)}catch{process.exit(3)}
const history=h.collectionHistory(records,scope);
if(history.errors)process.exit(3);
for(const [key,record] of history.latest)if(key!==id&&(!record.settled||!record.complete))process.exit(3);
const previous=history.latest.get(id);
if(previous)process.exit(previous.settled?3:0);
const record=Object.fromEntries([['invocationId',id],['workspace',path.resolve(workspace)],['reviewPath',null],['review','pending'],['required',[]],['settled',false],...(scope?[['run',scope.run]]:[])]);
if(!h.validCollection(record))process.exit(2);
// The run record's writer appends it (run-record.mjs approve); a run on the text path (exit 7)
// takes the line in run.md's approvals block, as before.
const rr=require('node:child_process').spawnSync('node',[path.join(path.dirname(path.resolve(helper)),'run-record.mjs'),'approve','--run',run,'--type','review-collection'],{input: JSON.stringify(record),stdio:['pipe','inherit','inherit']});
if(rr.status!==7)process.exit(rr.status===null?1:rr.status);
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
	// Usable is decided on the raw identities; the read keeps them portable.
	check := sweepSuiteRead{Source: evidence.portable(), Usable: evidence.Usable()}
	if run, err := ParseSuiteReceiptFile(receipt.Stdout); err == nil {
		var current SuiteIdentity
		_ = json.Unmarshal([]byte(identity.Stdout), &current)
		check.Receipt = portableReceipt(run, current)
	}
	if check.Source.Measurement != nil {
		check.Measurement = *check.Source.Measurement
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

// portableSweepRecord is a sweep record as computed outputs carry it: each
// receipt's text masked (portableReceipt), each diagnosis's evidence and
// descriptions masked (maskSweepDiagnosis) by the measured roots, and each
// measurement portable. A record written before measurements were portable
// reads the same way; one already portable is unchanged.
func portableSweepRecord(r sweepRepairRecord) sweepRepairRecord {
	var roots []SuiteIdentity
	for _, m := range r.Measurements {
		roots = append(roots, m.Before, m.After)
	}
	r.Receipts = slices.Clone(r.Receipts)
	for i := range r.Receipts {
		r.Receipts[i] = portableReceipt(r.Receipts[i], roots...)
	}
	r.Diagnoses = slices.Clone(r.Diagnoses)
	for i := range r.Diagnoses {
		r.Diagnoses[i] = maskSweepDiagnosis(r.Diagnoses[i], roots...)
	}
	r.Measurements = slices.Clone(r.Measurements)
	for i := range r.Measurements {
		r.Measurements[i] = r.Measurements[i].portable()
	}
	return r
}

// maskSweepDiagnosis masks the roots ids name in a diagnosis's retained free
// text: each test's and group's evidence and each group's description. Keys
// and titles are kept: a filed repair bead is found again by its exact title.
func maskSweepDiagnosis(d topSweepFixOut, ids ...SuiteIdentity) topSweepFixOut {
	d.Tests = slices.Clone(d.Tests)
	for i := range d.Tests {
		d.Tests[i].Evidence = maskSuiteRoots(d.Tests[i].Evidence, ids...)
	}
	d.Groups = slices.Clone(d.Groups)
	for i := range d.Groups {
		d.Groups[i].Description = maskSuiteRoots(d.Groups[i].Description, ids...)
		d.Groups[i].Work = maskSuiteRoots(d.Groups[i].Work, ids...)
		d.Groups[i].Paths = slices.Clone(d.Groups[i].Paths)
		for j := range d.Groups[i].Paths {
			d.Groups[i].Paths[j] = maskSuiteRoots(d.Groups[i].Paths[j], ids...)
		}
		d.Groups[i].Evidence = slices.Clone(d.Groups[i].Evidence)
		for j := range d.Groups[i].Evidence {
			d.Groups[i].Evidence[j] = maskSuiteRoots(d.Groups[i].Evidence[j], ids...)
		}
	}
	return d
}

// runOutputRef is run with its full-output path (RunResult.Output, set when
// a stream was cut) relative to the run directory, as wf.RunPathOf marks it,
// so a computed copy keeps a reference a fork can relocate. A path outside
// the run directory is dropped from the copy; the raw receipt keeps it.
func runOutputRef(c wf.Ctx, run wf.RunResult) wf.RunResult {
	if run.Output == "" || !filepath.IsAbs(run.Output) {
		return run
	}
	if p, err := wf.RunPathOf(c, run.Output); err == nil {
		run.Output = string(p)
	} else {
		run.Output = ""
	}
	return run
}

// portableSweepRecordIn is portableSweepRecord with each receipt's
// full-output path a run-relative reference (runOutputRef).
func portableSweepRecordIn(c wf.Ctx, r sweepRepairRecord) sweepRepairRecord {
	r = portableSweepRecord(r)
	for i := range r.Receipts {
		r.Receipts[i] = runOutputRef(c, r.Receipts[i])
	}
	return r
}

// portableSweepRead is a sweep read in its portable form. A read journaled
// before reads were portable (an upgraded run's SweepMeasurementRead) is
// converted, so a fresh read compares with it; a portable one is unchanged.
func portableSweepRead(c wf.Ctx, r sweepSuiteRead) sweepSuiteRead {
	r.Source = r.Source.portable()
	r.Measurement = r.Measurement.portable()
	r.Receipt = runOutputRef(c, portableReceipt(r.Receipt))
	r.Record = portableSweepRecordIn(c, r.Record)
	return r
}

// sweepReadRoots are the identities a journaled sweep read names: raw on a
// read journaled before reads were portable, digests (which mask nothing)
// after.
func sweepReadRoots(r sweepSuiteRead) []SuiteIdentity {
	ids := []SuiteIdentity{r.Source.Current, r.Measurement.Before, r.Measurement.After}
	for _, m := range r.Record.Measurements {
		ids = append(ids, m.Before, m.After)
	}
	return ids
}

// rawSuiteRoots are the raw identities a receipt and identity observation
// name, for masking text derived from them.
func rawSuiteRoots(receipt, identity shell.Result) []SuiteIdentity {
	var ids []SuiteIdentity
	var current SuiteIdentity
	if json.Unmarshal([]byte(identity.Stdout), &current) == nil {
		ids = append(ids, current)
	}
	if run, err := ParseSuiteReceiptFile(receipt.Stdout); err == nil {
		if m, err := ParseSuiteReceipt(run); err == nil {
			ids = append(ids, m.Before, m.After)
		}
	}
	return ids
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

// sweepReadValid is true when a sweep read can stand for the current tree: a
// usable receipt of the configured suite command, with no repair pending.
func sweepReadValid(r sweepSuiteRead, command string) bool {
	return r.Usable && r.Measurement.Command == command && r.Record.Pending == ""
}

// sweepIdentityUnchanged is true when a re-measure after a repair saw the same
// tree as the measurement before it (unless the prior green is being reused).
func sweepIdentityUnchanged(r sweepSuiteRead, reuse bool) bool {
	ms := r.Record.Measurements
	return len(ms) > 1 && !reuse && ms[len(ms)-2].Before == r.Measurement.Before
}

// sweepReadGreen is SweepMeasurementRead's green edge condition: the report
// drafted from such a read claims a green pair; any other read drafts it not
// ready.
func sweepReadGreen(r sweepSuiteRead, command string, reuse bool) bool {
	return sweepReadValid(r, command) && !sweepIdentityUnchanged(r, reuse) && r.Measurement.Status == "pass"
}
