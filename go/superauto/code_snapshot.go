package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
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
	// Evidence is the hex-encoded producer measurement, written to
	// evidenceFile beside the progress ledger; the sweep scalar carries only a
	// pointer to it. Empty when there is no measurement.
	Evidence string `json:"evidence"`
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
	for _, category := range []struct {
		name  string
		ids   []string
		state string
	}{
		{"completed", r.Counts.Completed, "complete"}, {"escalated", r.Counts.Escalated, "BLOCKED"},
		{"pendingRetry", r.Counts.PendingRetry, "pending retry"}, {"parked", r.Counts.Parked, "complete, parked"},
	} {
		fmt.Fprintf(&b, "  %s: %s\n", category.name, strings.Join(category.ids, ", "))
		for _, id := range category.ids {
			fmt.Fprintf(&tasks, "%s\t%s\n", id, category.state)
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
	return codeSnapshot{Snapshot: text, ProgressRecords: tasks.String(), SnapshotKey: fmt.Sprintf("%x", sha256.Sum256([]byte(string(r.Outcome)+text+tasks.String()+evidenceHex))), Evidence: evidenceHex}
}

// codeSnapshotScript replaces Code-owned bucket values file by file: run.md,
// then the progress ledger, then the evidence file the sweep lines point to. All values
// arrive as data. It keeps unknown bucket fields verbatim, including unresolved
// cleanup facts; missing or empty fresh kept files cannot prove cleanup.
const codeSnapshotScript = `p=$1; key=$2; ledger=$3; kept=$4; plan=${5:-}
mkdir -p "$(dirname "$p")" "$(dirname "$ledger")" || exit 1
[ -f "$p" ] || : > "$p"
[ -f "$ledger" ] || : > "$ledger"
# Payloads travel on stdin, never through argv or an environment string.
data=$(mktemp -d "$p.snapshot.$key.XXXXXX") || exit 1
trap 'rm -rf "$data"' EXIT
IFS= read -r -d '' block || exit 1
printf '%s' "$block" > "$data/block" || exit 1
IFS= read -r -d '' recs || true
printf '%s' "$recs" > "$data/records" || exit 1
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
 wk=$(awk 'NF {printf "%s%s",(n++ ? ", " : ""),$0}' "$kept")
 old=$(awk '/^  worktreesKept:/ {sub(/^  worktreesKept: ?/,"");print}' "$t")
 case "$old" in *"$wk"*) wk= ;; esac
 if [ -n "$wk" ]; then
  if [ -n "$old" ]; then wk="$old, $wk"; fi
  t2=$(mktemp "$p.XXXXXX") || exit 1
  awk '!/^  worktreesKept:/' "$t" > "$t2"
  printf '  worktreesKept: %s\n' "$wk" >> "$t2"
  mv "$t2" "$t"
 fi
fi
chmod 644 "$t" && mv "$t" "$p" || exit 1
# Existing task ordinals and review/Recovery prose remain authoritative.
# A snapshot updates one managed current-state record per task, preserving
# historical/free-text records. Replay produces exactly the same file.
t=$(mktemp "$ledger.XXXXXX") || exit 1
: > "$data/ordinals"
if [ -f "$plan" ]; then
 awk '/^## Task [0-9]+:/ {n=$3;sub(/:$/,"",n)} /^Bead: / && n {print $2 "\t" n}' "$plan" > "$data/ordinals" || exit 1
fi
awk '
FILENAME==ARGV[1] {split($0,v,"\t"); ordinal[v[1]]=v[2]+0; if(v[2]>max) max=v[2]+0; next}
FILENAME==ARGV[2] {if($0!="") {rs[++records]=$0; split($0,v,"\t"); incoming[v[1]]=1}; next}
FILENAME==ARGV[3] {if(/^  sweep:/) {sub(/^  sweep: ?/,""); sweep=$0}; next}
/^Task [0-9]+ \([^)]+\):/ {
 id=$0; sub(/^Task [0-9]+ \(/,"",id); sub(/\):.*$/,"",id)
 n=$2+0; if (!(id in existing)) {ordinal[id]=n; existing[id]=1}; if(n>max) max=n
 if($0 ~ / \[code-state\]$/ && (id in incoming)) next
}
/^Merge: .* \[code-merge\]$/ && ($2 in incoming) { next }
/ \[code-sweep\]$/ { next }
{lines[++count]=$0}
END {
 for(i=1;i<=count;i++) print lines[i]
 for(i=1;i<=records;i++) {
  split(rs[i],v,"\t"); id=v[1]; if(!(id in ordinal)) ordinal[id]=++max
  print "Task " ordinal[id] " (" id "): " v[2] " [code-state]"
  if(v[2]=="complete") print "Merge: " id " — complete [code-merge]"
 }
 print "Sweep: " sweep " [code-sweep]"
}' "$data/ordinals" "$data/records" "$data/block" "$ledger" > "$t" && chmod 644 "$t" && mv "$t" "$ledger" || { [ -z "$te" ] || rm -f "$te"; exit 1; }
if [ -n "$te" ]; then mv "$te" "$(dirname "$ledger")/sweep-evidence.hex" || { rm -f "$te"; exit 1; }; fi`

func codeSnapshotEffect() wf.Effect {
	return shell.Effect(wf.KeyOf("code-snapshot", "{invocationId}", "{snapshotKey}"), shell.Run("bash", "-c", codeSnapshotScript, "code-snapshot", inRecords(RunMDPath), "{snapshotKey}", inRecords("{codeProgressPath}"), inRecords(worktreesKeptPath), inRecords(PlanWorkspacePath+"/{epic}-plan.md")).WithStdin("{snapshot}\x00{progressRecords}\x00{evidence}"))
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
	checked.Observes(codeSnapshotRunRead(), codeSnapshotLedgerRead())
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

func codeSnapshotRunRead() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("cat", inRecords(RunMDPath)))
}
func codeSnapshotLedgerRead() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("cat", inRecords("{codeProgressPath}")))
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
	ledger, err := wf.Observed(c, codeSnapshotLedgerRead())
	if err != nil {
		return err
	}
	if run.Exit != 0 || ledger.Exit != 0 {
		return fmt.Errorf("persist Code snapshot: readback unavailable")
	}
	return matchCodeSnapshot(expected, run.Stdout, ledger.Stdout)
}

func matchCodeSnapshot(expected codeSnapshot, run, ledger string) error {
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
