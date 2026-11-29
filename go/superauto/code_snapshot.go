package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const ProgressLedgerPath = PlanWorkspacePath + "/progress.md"

type codePaths struct {
	ProgressPath string `json:"codeProgressPath" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
}
type codeSnapshot struct {
	Round           codeRound `json:"round"`
	Snapshot        string    `json:"snapshot"`
	ProgressRecords string    `json:"progressRecords"`
	SnapshotKey     string    `json:"snapshotKey" pattern:"^[A-Za-z0-9][A-Za-z0-9._:/-]*$"`
	// Progress is the engine's progress records as the writer takes them
	// (progress-ledger.mjs snapshot), and ProgressInput the same as its
	// stdin. ProgressRecords stays the legacy check's input for a ledger
	// written before the records.
	Progress      progressSnapshot `json:"progress"`
	ProgressInput string           `json:"progressInput"`
	// Buckets is Code's bucket facts as the run record's writer takes them
	// (run-record.mjs buckets, without kept, which the script adds from the
	// kept file); empty in a snapshot journaled before sw-y7pu 6c, which
	// writes run.md as text.
	Buckets string `json:"buckets"`
	// Evidence is the hex-encoded producer measurement, written to
	// evidenceFile beside the progress ledger; the sweep scalar carries only a
	// pointer to it. Empty when there is no measurement.
	Evidence string `json:"evidence"`
}

// progressSnapshot is the input of progress-ledger.mjs snapshot.
type progressSnapshot struct {
	Tasks []progressTask `json:"tasks"`
	Sweep string         `json:"sweep"`
}

type progressTask struct {
	Task  string `json:"task"`
	State string `json:"state"`
}

// evidenceFile is the file, beside the progress ledger under {records}, that
// holds the hex evidence blob the run.md and ledger sweep lines point to.
// codeSnapshotScript spells the same name.
const evidenceFile = "sweep-evidence.hex"

// sweepEvidencePath resolves the evidence file beside the progress ledger at
// progressPath (relative to the records root), as codeSnapshotScript writes it.
func sweepEvidencePath(records, progressPath string) string {
	return path.Join(records, path.Dir(progressPath), evidenceFile)
}

// snapshotCode formats only fields Code owns. Cleanup/process/slowness facts
// stay in the existing bucket block until their owner verifies a disposition.
func snapshotCode(r CodeResult) codeSnapshot {
	var b, tasks strings.Builder
	progress := progressSnapshot{Tasks: []progressTask{}}
	for _, category := range []struct {
		name  string
		ids   []string
		state string
	}{
		{"completed", r.Counts.Completed, EngineTaskComplete}, {"escalated", r.Counts.Escalated, EngineTaskBlocked},
		{"pendingRetry", r.Counts.PendingRetry, EngineTaskPendingRetry}, {"parked", r.Counts.Parked, EngineTaskParked},
	} {
		fmt.Fprintf(&b, "  %s: %s\n", category.name, strings.Join(category.ids, ", "))
		for _, id := range category.ids {
			fmt.Fprintf(&tasks, "%s\t%s\n", id, category.state)
			progress.Tasks = append(progress.Tasks, progressTask{Task: id, State: category.state})
		}
	}
	fmt.Fprintf(&b, "  stalled: %t\n  review: %s\n", r.Outcome == CodeBlockedOutcome || r.Outcome == CodeStalledOutcome || r.Outcome == CodeConflictUnresolvedOutcome, r.ReviewVerdict)
	// Keep the legacy summary/stamp scalar readable by report-status.
	sweep := strings.ReplaceAll(r.Sweep, "\n", " ")
	evidenceHex := ""
	if r.Measurement != nil {
		// Keep the complete producer facts out of run.md: the hex-encoded JSON
		// goes to a file under {records}, and the sweep scalar (shared
		// verbatim with the progress ledger) points to it. Hex keeps legacy
		// status readers from mistaking words in identity paths or commands for
		// FAIL/INVALID/UNAVAILABLE markers or test failure counts.
		evidence, _ := json.Marshal(r.Measurement)
		evidenceHex = hex.EncodeToString(evidence)
		sweep += " — evidence: " + evidenceFile + " (beside the progress ledger)"
	}
	fmt.Fprintf(&b, "  sweep: %s\n", sweep)
	text := b.String()
	progress.Sweep = sweep
	stalled := r.Outcome == CodeBlockedOutcome || r.Outcome == CodeStalledOutcome || r.Outcome == CodeConflictUnresolvedOutcome
	bucketsJSON, err := json.Marshal(codeBucketsInput{Completed: nonNil(r.Counts.Completed), Escalated: nonNil(r.Counts.Escalated),
		PendingRetry: nonNil(r.Counts.PendingRetry), Parked: nonNil(r.Counts.Parked), Stalled: stalled, Review: r.ReviewVerdict, Sweep: sweep})
	if err != nil {
		panic("superauto: marshalling the bucket snapshot: " + err.Error()) // strings only
	}
	input, err := json.Marshal(progress)
	if err != nil {
		panic("superauto: marshalling the progress snapshot: " + err.Error()) // strings only
	}
	return codeSnapshot{Snapshot: text, ProgressRecords: tasks.String(), Progress: progress, ProgressInput: string(input), Buckets: string(bucketsJSON), SnapshotKey: fmt.Sprintf("%x", sha256.Sum256([]byte(string(r.Outcome)+text+tasks.String()+evidenceHex))), Evidence: evidenceHex}
}

// codeSnapshotScript replaces Code-owned bucket values file by file: run.md,
// then the progress ledger, then the evidence file the sweep lines point to. All values
// arrive as data. It keeps unknown bucket fields verbatim, including unresolved
// cleanup facts; missing or empty fresh kept files cannot prove cleanup.
const codeSnapshotScript = runRecordArg + `p=$1; key=$2; ledger=$3; kept=$4; plan=${5:-}; # $6 progress-ledger.mjs, $7 format.json
mkdir -p "$(dirname "$p")" "$(dirname "$ledger")" || exit 1
[ -f "$p" ] || : > "$p"
# Payloads travel on stdin, never through argv or an environment string.
data=$(mktemp -d "$p.snapshot.$key.XXXXXX") || exit 1
trap 'rm -rf "$data"' EXIT
IFS= read -r -d '' block || exit 1
printf '%s' "$block" > "$data/block" || exit 1
IFS= read -r -d '' recs || true
printf '%s' "$recs" > "$data/records" || exit 1
IFS= read -r -d '' bk || true
cat > "$data/evidence" || exit 1
# The evidence blob lives beside the ledger, not in run.md. Stage it now so a
# staging failure aborts before anything is replaced; publish it last (below),
# so a failed earlier step never leaves new evidence beside sweep lines that
# describe the previous measurement.
te=
if [ -s "$data/evidence" ]; then
 te=$(mktemp "$(dirname "$ledger")/sweep-evidence.hex.XXXXXX") || exit 1
 cat "$data/evidence" > "$te" && chmod 644 "$te" || { rm -f "$te"; exit 1; }
fi
# The run record (run-record.mjs buckets): the bucket facts and the kept paths, jq-built. A run on
# the text path (exit 7), or a snapshot journaled before the record (no bucket facts), edits run.md
# as before.
rr=7
if [ -n "$RR" ] && [ -n "$bk" ]; then
 printf '%s' "$bk" > "$data/buckets" || exit 1
 { [ -s "$kept" ] && awk 'NF' "$kept"; true; } | jq -Rsc --slurpfile b "$data/buckets" '$b[0] + {kept: (split("\n") | map(select(. != "")))}' |
  node "$RR" buckets --run "$p"; rr=$?
 [ "$rr" = 0 ] || [ "$rr" = 7 ] || exit "$rr"
fi
if [ "$rr" = 7 ]; then
t=$(mktemp "$p.XXXXXX") || exit 1
awk '/^codeBuckets:/ { skip=1; next } skip && /^[ \t]/ { next } { skip=0; print }' "$p" > "$t" || exit 1
printf 'codeBuckets:\n%s' "$block" >> "$t"
awk '/^codeBuckets:/ { inside=1; next } inside && /^[ \t]/ { if ($0 !~ /^  (completed|escalated|pendingRetry|parked|stalled|review|sweep):/) print; next } {inside=0}' "$p" >> "$t"
# completed accumulates across launches and across a successor chain (the
# block is otherwise the latest launch's): the earlier completed ids stay, in
# order, before the new ones.
# An earlier id the latest launch reports in another bucket (a reopened task
# now escalated, pending a retry or parked) leaves completed.
bucket() { awk -v k="$2" '/^codeBuckets:/ {inside=1;next} inside && /^[^ \t]/ {inside=0} inside && index($0, "  " k ":") == 1 {sub(/^  [A-Za-z]+: ?/,"");print}' "$1"; }
oc=$(bucket "$p" completed)
if [ -n "$oc" ]; then
 nc=$(bucket "$t" completed)
 drop=$(printf '%s, %s, %s\n' "$(bucket "$t" escalated)" "$(bucket "$t" pendingRetry)" "$(bucket "$t" parked)")
 mc=$(printf '%s\n%s, %s\n' "$drop" "$oc" "$nc" | awk -F', *' 'NR==1 {for(i=1;i<=NF;i++) if($i!="") gone[$i]=1; next} {for(i=1;i<=NF;i++) if($i!="" && !gone[$i] && !seen[$i]++) printf "%s%s", (n++ ? ", " : ""), $i}')
 t2=$(mktemp "$p.XXXXXX") || exit 1
 awk -v mc="$mc" '/^codeBuckets:/ { inside=1 } inside && /^[^ \t]/ && !/^codeBuckets:/ { inside=0 } inside && /^  completed:/ { print "  completed: " mc; next } { print }' "$t" > "$t2" && mv "$t2" "$t" || exit 1
fi
# Append newly retained resources without erasing any prior unknown.
if [ -s "$kept" ]; then
 old=$(awk '/^  worktreesKept:/ {sub(/^  worktreesKept: ?/,"");print}' "$t")
 # Kept roots join by equality, never by substring (a root nested in one already kept is added).
 wk=$(awk -v old="$old" 'BEGIN { n = split(old, o, /, /); for (i = 1; i <= n; i++) if (o[i] != "" && !(o[i] in s)) { s[o[i]] = 1; out = out (c++ ? ", " : "") o[i] } } NF && !($0 in s) { s[$0] = 1; out = out (c++ ? ", " : "") $0 } END { printf "%s", out }' "$kept")
 [ "$wk" != "$old" ] || wk=
 if [ -n "$wk" ]; then
  t2=$(mktemp "$p.XXXXXX") || exit 1
  awk '!/^  worktreesKept:/' "$t" > "$t2"
  printf '  worktreesKept: %s\n' "$wk" >> "$t2"
  mv "$t2" "$t"
 fi
fi
chmod 644 "$t" && mv "$t" "$p" || exit 1
fi
# The progress records are the engine's (progress-ledger.mjs): it replaces its own task,
# merge and sweep records, keeps every other record and its ordinals, and writes the records,
# then progress.md rendered from them, then the format marker.
node "$6" snapshot --ledger "$ledger" --format "$7" --plan "$plan" < "$data/records" || { [ -z "$te" ] || rm -f "$te"; exit 1; }
if [ -n "$te" ]; then mv "$te" "$(dirname "$ledger")/sweep-evidence.hex" || { rm -f "$te"; exit 1; }; fi`

func codeSnapshotEffect() wf.Effect {
	return shell.Effect(wf.KeyOf("code-snapshot", "{invocationId}", "{snapshotKey}"), shell.Run("bash", "-c", codeSnapshotScript, "code-snapshot", inRecords(RunMDPath), "{snapshotKey}", inRecords("{codeProgressPath}"), inRecords(worktreesKeptPath), inRecords(PlanWorkspacePath+"/{epic}-plan.md"), progressLedgerScript, inRecords(FormatPath), runRecordAsset).WithStdin("{snapshot}\x00{progressInput}\x00{buckets}\x00{evidence}"))
}

type codeSnapshotWritten[S any] struct{}

// persisted is the output of a state that reads back what the edge into it
// wrote: nothing but the check's verdict (its error).
type persisted struct{}

func codeSnapshotBefore[S any](d *wf.Def, target, failed wf.State, facts func(wf.Ctx) CodeResult) *wf.Compute[S, codeSnapshot] {
	s := wf.NewCompute[S](d, func(c wf.Ctx) (codeSnapshot, error) { return snapshotCode(facts(c)), nil })
	checked := wf.NewCompute[codeSnapshotWritten[S], persisted](d, func(c wf.Ctx) (persisted, error) {
		return persisted{}, verifyCodeSnapshot(c, wf.ComputedOf(c, s))
	})
	checked.Observes(append([]wf.Reader{codeSnapshotRunRead()}, codeSnapshotLedgerRead().readers()...)...)
	checked.Retry(wf.Retry[codeSnapshotWritten[S]](wf.Const(1), checked.To(failed, "snapshot verification failed")).OnClass(wf.Unavailable, checked.To(failed, "snapshot readback unavailable")))
	done := checked.To(target, "snapshot persisted")
	checked.Route(func(persisted, wf.Ctx) wf.Edge[codeSnapshotWritten[S]] { return done }, done)
	edge := s.To(checked, "write snapshot").Optional().With(codeSnapshotEffect())
	s.Then(edge)
	return s
}

func codeCounts(t codeRoundOut, reason string) CodeLedger {
	return CodeLedger{Completed: t.Completed, Escalated: t.Escalated, PendingRetry: t.PendingRetry, Parked: t.Parked, Closed: t.Closed, Blocked: t.Blocked, Deferred: t.Deferred, StopReason: reason}
}

// codeSnapshotRunRead reads the run's state back through the record's
// reader (runRecordRead).
func codeSnapshotRunRead() wf.Observation[shell.Result] {
	return runRecordRead()
}

// codeSnapshotLedgerRead reads the progress ledger the snapshot writes
// ({codeProgressPath} binds to ProgressLedgerPath): through the structural
// path, so its records file is found beside it.
func codeSnapshotLedgerRead() progressReads {
	return progressLedgerRead(ProgressLedgerPath)
}

// edgeError is the failed effects of r as one line ("adapter.op outcome:
// error", joined by "; "), plus the count skipped after them; "" when every
// effect applied.
func edgeError(r wf.EdgeResult) string {
	var parts []string
	for _, e := range r.Effects {
		if e.Outcome == "failed" || e.Outcome == "unavailable" {
			parts = append(parts, fmt.Sprintf("%s.%s %s: %s", e.Adapter, e.Op, e.Outcome, e.Error))
		}
	}
	if r.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d effect(s) skipped after it", r.Skipped))
	}
	return strings.Join(parts, "; ")
}

// Reads are journaled observations. A successful process alone does not prove
// either file contains the facts this producing edge promised to persist.
func verifyCodeSnapshot(c wf.Ctx, expected codeSnapshot) error {
	if outcome := wf.EdgeOutcome(c); outcome.Failed() {
		return fmt.Errorf("persist Code snapshot: %s", edgeError(outcome))
	}
	run, err := wf.Observed(c, codeSnapshotRunRead())
	if err != nil {
		return err
	}

	st, err := decodeRunState(run)
	if err != nil {
		return fmt.Errorf("persist Code snapshot: readback unavailable: %w", err)
	}
	progress, err := codeSnapshotLedgerRead().ledger(c)
	if err != nil {
		return fmt.Errorf("persist Code snapshot: %w", err)
	}
	if st.Marker {
		if err := matchRecordBuckets(expected, st.Record.CodeBuckets); err != nil {
			return err
		}
		return matchProgress(expected, progress)
	}
	return matchCodeSnapshot(expected, st.Legacy, progress)
}

// matchRecordBuckets checks the record holds the snapshot's bucket facts:
// completed holds this launch's ids (it accumulates), the rest equal.
func matchRecordBuckets(expected codeSnapshot, b *runBuckets) error {
	var want codeBucketsInput
	if err := json.Unmarshal([]byte(expected.Buckets), &want); err != nil {
		return fmt.Errorf("persist Code snapshot: the snapshot has no bucket facts for the run record")
	}
	if b == nil {
		return fmt.Errorf("persist Code snapshot: expected one bucket block")
	}
	for _, id := range want.Completed {
		if !slices.Contains(b.Completed, id) {
			return fmt.Errorf("persist Code snapshot: stale completed")
		}
	}
	for name, pair := range map[string][2][]string{"escalated": {b.Escalated, want.Escalated}, "pendingRetry": {b.PendingRetry, want.PendingRetry}, "parked": {b.Parked, want.Parked}} {
		if !slices.Equal(pair[0], pair[1]) {
			return fmt.Errorf("persist Code snapshot: stale %s", name)
		}
	}
	switch {
	case b.Stalled == nil || *b.Stalled != want.Stalled:
		return fmt.Errorf("persist Code snapshot: stale stalled")
	case b.Review == nil || b.Review.Text != want.Review:
		return fmt.Errorf("persist Code snapshot: stale review")
	case b.Sweep == nil || b.Sweep.Text != want.Sweep:
		return fmt.Errorf("persist Code snapshot: stale sweep")
	}
	return nil
}

func matchCodeSnapshot(expected codeSnapshot, run string, progress progressLedger) error {
	wanted := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(expected.Snapshot, "\n"), "\n") {
		key, value, _ := strings.Cut(line, ":")
		wanted[key] = strings.TrimPrefix(value, " ")
	}
	seen := map[string]int{}
	blocks := 0
	inside := false
	for _, line := range strings.Split(run, "\n") {
		if line == "codeBuckets:" {
			blocks++
			inside = true
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inside = false
		}
		if !inside {
			continue
		}
		key, value, _ := strings.Cut(line, ":")
		if want, owned := wanted[key]; owned {
			seen[key]++
			got := strings.TrimPrefix(value, " ")
			// completed accumulates across launches (codeSnapshotScript): it
			// holds this launch's ids, after any earlier ones.
			if key == "  completed" && holdsAll(got, want) {
				continue
			}
			if got != want {
				return fmt.Errorf("persist Code snapshot: stale %s", strings.TrimSpace(key))
			}
		}
	}
	if blocks != 1 {
		return fmt.Errorf("persist Code snapshot: expected one bucket block")
	}
	for key := range wanted {
		if seen[key] != 1 {
			return fmt.Errorf("persist Code snapshot: missing or duplicate %s", strings.TrimSpace(key))
		}
	}
	return matchProgress(expected, progress)
}

// matchProgress checks the progress ledger holds the snapshot.
func matchProgress(expected codeSnapshot, progress progressLedger) error {
	if !progress.Marker {
		return matchLegacyProgress(expected, progress.Legacy)
	}
	return matchProgressRecords(expected.Progress, progress.Records)
}

// matchProgressRecords checks the records hold the snapshot: one task record
// per task in its state, a merge record exactly for each complete one, and
// the one sweep record.
func matchProgressRecords(want progressSnapshot, records []ProgressRecord) error {
	tasks, merges := map[string][]string{}, map[string]int{}
	var sweeps []string
	for _, r := range records {
		switch r.Kind {
		case "task":
			tasks[r.Task] = append(tasks[r.Task], r.State)
		case "merge":
			merges[r.Task]++
		case "sweep":
			sweeps = append(sweeps, r.Value)
		}
	}
	for _, t := range want.Tasks {
		if got := tasks[t.Task]; len(got) != 1 || got[0] != t.State {
			return fmt.Errorf("persist Code snapshot: missing, duplicate or stale task %s", t.Task)
		}
		if n := merges[t.Task]; (t.State == EngineTaskComplete) != (n == 1) || n > 1 {
			return fmt.Errorf("persist Code snapshot: missing or duplicate merge %s", t.Task)
		}
	}
	if len(sweeps) != 1 || sweeps[0] != want.Sweep {
		return fmt.Errorf("persist Code snapshot: missing, duplicate or stale sweep")
	}
	return nil
}

// matchLegacyProgress is the check of a ledger written before progress
// records: its tagged lines, read as they always were.
func matchLegacyProgress(expected codeSnapshot, ledger string) error {
	// The expected sweep is the snapshot block's, as a held run journaled it
	// before Progress existed.
	wanted := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(expected.Snapshot, "\n"), "\n") {
		key, value, _ := strings.Cut(line, ":")
		wanted[key] = strings.TrimPrefix(value, " ")
	}
	lines := strings.Split(ledger, "\n")
	for _, record := range strings.Split(strings.TrimSuffix(expected.ProgressRecords, "\n"), "\n") {
		if record == "" {
			continue
		}
		id, status, ok := strings.Cut(record, "\t")
		if !ok {
			return fmt.Errorf("persist Code snapshot: invalid expected task")
		}
		task := regexp.MustCompile(`^Task [1-9][0-9]* \(` + regexp.QuoteMeta(id) + `\): (.*) \[code-state\]$`)
		n, merges := 0, 0
		for _, line := range lines {
			if match := task.FindStringSubmatch(line); match != nil {
				n++
				if match[1] != status {
					return fmt.Errorf("persist Code snapshot: stale task %s", id)
				}
			}
			if strings.HasPrefix(line, "Merge: "+id+" ") && strings.HasSuffix(line, " [code-merge]") {
				merges++
				if line != "Merge: "+id+" — complete [code-merge]" {
					return fmt.Errorf("persist Code snapshot: stale merge %s", id)
				}
			}
		}
		if n != 1 || status == "complete" && merges != 1 || status != "complete" && merges != 0 {
			return fmt.Errorf("persist Code snapshot: missing or duplicate task/merge %s", id)
		}
	}
	sweeps := 0
	for _, line := range lines {
		if strings.HasSuffix(line, " [code-sweep]") {
			sweeps++
			if line != "Sweep: "+wanted["  sweep"]+" [code-sweep]" {
				return fmt.Errorf("persist Code snapshot: stale ledger sweep")
			}
		}
	}
	if sweeps != 1 {
		return fmt.Errorf("persist Code snapshot: missing or duplicate ledger sweep")
	}
	return nil
}

// holdsAll reports whether the comma list got holds every id of the comma
// list want.
func holdsAll(got, want string) bool {
	have := map[string]bool{}
	for _, id := range strings.Split(got, ",") {
		have[strings.TrimSpace(id)] = true
	}
	for _, id := range strings.Split(want, ",") {
		if id = strings.TrimSpace(id); id != "" && !have[id] {
			return false
		}
	}
	return true
}

// codeBucketsInput is run-record.mjs buckets' input, less the kept paths.
type codeBucketsInput struct {
	Completed    []string `json:"completed"`
	Escalated    []string `json:"escalated"`
	PendingRetry []string `json:"pendingRetry"`
	Parked       []string `json:"parked"`
	Stalled      bool     `json:"stalled"`
	Review       string   `json:"review"`
	Sweep        string   `json:"sweep"`
}

// nonNil is ids, or an empty list: a bucket the snapshot writes is a list.
func nonNil(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}
