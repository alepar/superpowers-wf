package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A kept finding filed without an implementation scope carries the
// needs-brief label and an open "needs brief" blocker (keptCreateScript), so
// bd ready never offers it to Code. ScopeAdmission lists it in briefNeeded and
// ScopeSizeRepair writes its brief: a description Code can implement from and
// a complete size. A kept bead the repair declines, or that a failed repair
// left unbriefed, is recorded in keptBriefDeclinedPath with the reason and is
// not offered to the repair again: admission lists it in unbriefable.

type codeKeptCheck struct {
	Pending []string       `json:"pending,omitempty"`
	Ends    []keptBriefEnd `json:"ends,omitempty"`
	Tree    string         `json:"tree"`
}

// codeKeptAdmission briefs kept findings produced after design admission has
// ended. It spends no fix rounds and sends only the pending briefs to the
// existing size-repair prompt.
func codeKeptAdmission(d *wf.Def, onward, restart wf.State, epicOf func(wf.Ctx) string) wf.State {
	type (
		CodeKeptAdmission struct{}
		CodeKeptBrief     struct{}
		CodeKeptFailed    struct{}
		CodeKeptChecked   struct{}
	)
	gates := shell.Observe(shell.Run("bash", "-c", briefGatesScript, "late-kept-gates", "{epicId}").In("{integrationWorktree}"))
	excluded := shell.Observe(shell.Run("bash", "-c", scopeHistoryReadScript, "late-kept-excluded", inRecords(cursorExcludedPath)).In("{integrationWorktree}"))
	tree := shell.Observe(shell.Run("bash", "-c", `set -euo pipefail; bd list --label "sp:$1" --all --json --limit 0 | jq -Sc 'sort_by(.id)'`, "late-kept-tree", "{epicId}").In("{integrationWorktree}"))
	read := func(c wf.Ctx) (scopeCheckpoint, error) {
		result, err := wf.Observed(c, tree)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if result.Exit != 0 {
			return scopeCheckpoint{}, fmt.Errorf("code-kept brief admission: tracker read exited %d: %s", result.Exit, strings.TrimSpace(result.Stderr))
		}
		skip, err := wf.Observed(c, excluded)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if skip.Exit != 0 {
			return scopeCheckpoint{}, fmt.Errorf("cursor exclusion list unavailable: %s", skip.Stderr)
		}
		scoped, err := scopeTreeWithout(result.Stdout, cursorExcludedIDs(skip.Stdout))
		if err != nil {
			return scopeCheckpoint{}, err
		}
		facts, err := collectScopeFacts(epicOf(c), scoped)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		open, err := wf.Observed(c, gates)
		if err != nil {
			return scopeCheckpoint{}, err
		}
		if open.Exit != 0 {
			return scopeCheckpoint{}, fmt.Errorf("code-kept brief gates: tracker read exited %d: %s", open.Exit, strings.TrimSpace(open.Stderr))
		}
		stale, err := staleBriefGates(scoped, open.Stdout)
		return scopeCheckpoint{scopeFacts: scopeFacts{BriefNeeded: facts.BriefNeeded, GateOpen: stale}, RawTree: scoped}, err
	}
	admit := wf.NewCompute[CodeKeptAdmission](d, read).Observes(tree, excluded, gates)
	repair := wf.NewAgent[CodeKeptBrief, scopeSizeRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	notAdmitted := func(c wf.Ctx) func(string) bool {
		ids := wf.ComputedOf(c, admit).BriefNeeded
		return func(id string) bool { return !slices.Contains(ids, id) }
	}
	failed := wf.NewCompute[CodeKeptFailed](d, func(c wf.Ctx) (keptBriefFailed, error) {
		current, err := read(c)
		return keptBriefFailed{IDs: slices.DeleteFunc(current.BriefNeeded, notAdmitted(c))}, err
	}).Observes(tree, excluded, gates)
	checked := wf.NewCompute[CodeKeptChecked](d, func(c wf.Ctx) (codeKeptCheck, error) {
		current, err := read(c)
		if err != nil {
			return codeKeptCheck{}, err
		}
		check := codeKeptCheck{Pending: slices.DeleteFunc(current.BriefNeeded, notAdmitted(c))}
		check.Ends = keptBriefFinishOf(current.GateOpen, current.RawTree)
		check.Tree = treeDigest(current.RawTree)
		return check, nil
	}).Observes(tree, excluded, gates)
	admit.Retry(wf.Attempts(1, admit.To(restart, "the code-kept brief tree is unreadable: repair the tracker and resume")))
	none := admit.To(onward, "no kept findings need a brief")
	toRepair := admit.To(repair, "open kept findings need briefs")
	toCheck := admit.To(checked, "previously briefed findings still have open gates")
	gateRepairs := d.Counter("codeKeptGateRepairs")
	wf.Measure(admit, "remaining brief gate repairs: each return from CodeKeptChecked spends one of three writes")
	admit.Route(func(o scopeCheckpoint, _ wf.Ctx) wf.Edge[CodeKeptAdmission] {
		if len(o.BriefNeeded) > 0 {
			return toRepair
		}
		if len(o.GateOpen) > 0 {
			return toCheck
		}
		return none
	}, none, toRepair, toCheck)

	repair.Spec(tieredPromptFile(stateOf(d, "CodeKeptBrief"), SkillPrompt("super-design/size-repair-prompt.md"),
		wf.As("SCOPE_FACTS", wf.Out(admit)), wf.Bound("ROOT_EPIC_ID", "{epicId}")),
		wf.Attempts(2, repair.To(failed, "code-kept brief repair failed twice: record the limitations")).
			OnClass(wf.Blocked, repair.To(failed, "code-kept brief repair blocked: record the limitations")),
		scopeSizeRepairCheck(admit))
	declared := repair.To(checked, "kept briefs and limitations written: check the tracker")
	repair.Route(func(o scopeSizeRepairOut, c wf.Ctx) wf.Edge[CodeKeptBrief] {
		raw := wf.ComputedOf(c, admit).RawTree
		return declared.With(append(keptBriefEffects(o, epicOf(c), raw), keptBriefParkEffects(o.Unbriefed, raw)...)...)
	}, declared.With(keptBriefWrite(keptBrief{ID: "{id}", Description: "{brief}"}, "{epicId}", briefAdmitted{})),
		declared.With(keptBriefDecline("{id}", "{reason}"), keptBriefParkEffect("{id}", "{reason}", briefAdmitted{})))

	recorded := failed.To(checked, "unbriefed kept findings recorded and parked: check the tracker")
	failed.Route(func(o keptBriefFailed, c wf.Ctx) wf.Edge[CodeKeptFailed] {
		unbriefed := make([]keptUnbriefed, 0, len(o.IDs))
		for _, id := range o.IDs {
			unbriefed = append(unbriefed, keptUnbriefed{ID: id, Reason: "the code-kept brief repair did not produce a usable brief"})
		}
		return recorded.With(append(keptBriefEffects(scopeSizeRepairOut{Unbriefed: unbriefed}, epicOf(c), wf.ComputedOf(c, admit).RawTree),
			keptBriefParkEffects(unbriefed, wf.ComputedOf(c, admit).RawTree)...)...)
	}, recorded.With(keptBriefDecline("{id}", "{reason}"), keptBriefParkEffect("{id}", "{reason}", briefAdmitted{})))
	failed.Retry(wf.Attempts(1, failed.To(restart, "code-kept brief limitations could not be recorded: repair the tracker and resume")).
		OnClass(wf.Blocked, failed.To(restart, "the tracker refused a code-kept brief limitation: repair it and resume").Ends(endsEnvironment)))
	checked.Retry(wf.Attempts(1, checked.To(restart, "code-kept briefs cannot be verified: repair the tracker and resume")).
		OnClass(wf.Blocked, checked.To(restart, "a kept brief gate could not be closed: repair the tracker and resume").Ends(endsEnvironment)))
	settled := checked.To(onward, "kept findings briefed or recorded as limitations")
	recheck := checked.To(admit, "brief gate changes written: re-admit").With(gateRepairs.Inc())
	spent := checked.To(restart, "kept brief gates did not settle after rechecking: inspect CodeKeptChecked and repair the tracker").Ends(endsEnvironment)
	stillPending := checked.To(restart, "kept findings still need briefs: inspect CodeKeptChecked and resume after briefing them").Ends(endsEnvironment)
	checked.Route(func(o codeKeptCheck, c wf.Ctx) wf.Edge[CodeKeptChecked] {
		if len(o.Ends) > 0 {
			if c.Count(gateRepairs) >= 3 {
				return spent
			}
			effects := make([]wf.Effect, 0, len(o.Ends))
			for _, end := range o.Ends {
				effects = append(effects, keptBriefFinish(end.ID, epicOf(c), end.Finished, end.Size, o.Tree))
			}
			return recheck.With(effects...)
		}
		if len(o.Pending) > 0 {
			return stillPending
		}
		return settled
	}, settled, recheck.With(keptBriefFinish("{id}", "{epicId}", true, "{size}", "{tree}")), stillPending, spent)
	return admit
}

// keptBriefDeclinedPath records, per kept bead, why the size repair could not
// brief it: a JSON object of id to reason.
const keptBriefDeclinedPath = "kept-brief-declined.json"

// keptBrief is the repair's brief for one kept bead: the description that
// replaces the finding's, and the complete size of the work it describes.
type keptBrief struct {
	ID          string   `json:"id" maxlen:"1000"`
	Description string   `json:"description" maxlen:"12000"`
	Size        TaskSize `json:"size"`
}

// keptUnbriefed is a kept bead the repair could not brief, with its reason.
type keptUnbriefed struct {
	ID     string `json:"id" maxlen:"1000"`
	Reason string `json:"reason" maxlen:"4500"`
}

// keptBriefFailed is ScopeRepairFailed's output: the kept beads the failed
// repair was asked to brief.
type keptBriefFailed struct {
	IDs []string `json:"ids"`
}

// keptRepairFailedReason is recorded for each kept bead a failed size repair
// left unbriefed.
const keptRepairFailedReason = "the size repair failed before it briefed this kept finding"

// splitDeclinedBriefs moves each briefNeeded bead with a recorded reason to
// unbriefable: the repair already declined it.
func splitDeclinedBriefs(f *scopeFacts, declined string) error {
	reasons := map[string]string{}
	if strings.TrimSpace(declined) != "" {
		if err := json.Unmarshal([]byte(declined), &reasons); err != nil {
			return fmt.Errorf("%s: %w", keptBriefDeclinedPath, err)
		}
	}
	var need []string
	for _, id := range f.BriefNeeded {
		if r, ok := reasons[id]; ok {
			f.Unbriefable = append(f.Unbriefable, keptUnbriefed{ID: id, Reason: r})
			continue
		}
		need = append(need, id)
	}
	f.BriefNeeded = need
	return nil
}

// keptBriefSizeErr is the one test of a finished kept-bead size: a valid
// task size (validateTaskSize) that names the files the work changes and is
// not the unsized placeholder. The repair's briefs are checked with it
// (checkKeptBriefs) and so is a bead's gate release (keptBriefFinishOf).
func keptBriefSizeErr(size TaskSize) error {
	if err := validateTaskSize(size); err != nil {
		return err
	}
	if len(size.Files) == 0 {
		return fmt.Errorf("a brief names the files the work changes")
	}
	for _, q := range size.OpenQuestions {
		if strings.HasPrefix(q, keptUnsizedMarker) {
			return fmt.Errorf("the size still says the scope is not sized")
		}
	}
	return nil
}

func checkKeptBriefs(o scopeSizeRepairOut, need []string) error {
	seen := map[string]bool{}
	mark := func(id string) error {
		if !slices.Contains(need, id) {
			return fmt.Errorf("scope size repair: %s is not a kept bead needing a brief", id)
		}
		if seen[id] {
			return fmt.Errorf("scope size repair: %s answered twice", id)
		}
		seen[id] = true
		return nil
	}
	for _, b := range o.Briefs {
		if err := mark(b.ID); err != nil {
			return err
		}
		if strings.TrimSpace(b.Description) == "" {
			return fmt.Errorf("scope size repair: %s: empty brief", b.ID)
		}
		if err := keptBriefSizeErr(b.Size); err != nil {
			return fmt.Errorf("scope size repair: %s: %w", b.ID, err)
		}
	}
	for _, u := range o.Unbriefed {
		if err := mark(u.ID); err != nil {
			return err
		}
		if strings.TrimSpace(u.Reason) == "" {
			return fmt.Errorf("scope size repair: %s: unbriefed without a reason", u.ID)
		}
	}
	for _, id := range need {
		if !seen[id] {
			return fmt.Errorf("scope size repair: %s has no brief", id)
		}
	}
	return nil
}

// keptBriefEffects writes each brief, guarded by the bead's content as
// admission read it (raw, admission's tree), and records each declined bead.
func keptBriefEffects(o scopeSizeRepairOut, epic, raw string) []wf.Effect {
	admitted := briefAdmittedRows(raw)
	var effs []wf.Effect
	for _, b := range o.Briefs {
		effs = append(effs, keptBriefWrite(b, epic, admitted[b.ID]))
	}
	for _, u := range o.Unbriefed {
		effs = append(effs, keptBriefDecline(u.ID, u.Reason))
	}
	return effs
}

// briefAdmitted is the part of a kept bead the brief write and the park
// guard compare: what admission read, so a person's edit since is not
// overwritten or parked.
type briefAdmitted struct {
	Description string          `json:"description"`
	Size        json.RawMessage `json:"sp_size"`
	Labels      []string        `json:"labels"`
}

func briefAdmittedOf(row bdDumpIssue) briefAdmitted {
	labels := slices.Clone(row.Labels)
	sort.Strings(labels)
	return briefAdmitted{Description: row.Description, Size: row.Metadata["sp_size"], Labels: labels}
}

func (a briefAdmitted) equal(b briefAdmitted) bool {
	return a.Description == b.Description && string(a.Size) == string(b.Size) && slices.Equal(a.Labels, b.Labels)
}

// briefAdmittedRows indexes a scope tree's rows by id; an unreadable tree
// indexes nothing, so every guarded write refuses.
func briefAdmittedRows(raw string) map[string]briefAdmitted {
	var rows []bdDumpIssue
	_ = json.Unmarshal([]byte(raw), &rows)
	out := map[string]briefAdmitted{}
	for _, r := range rows {
		out[r.ID] = briefAdmittedOf(r)
	}
	return out
}

// keptBriefFailedEffects records every kept bead a failed repair was asked to
// brief.
func keptBriefFailedEffects(need []string) []wf.Effect {
	ids := slices.Clone(need)
	sort.Strings(ids)
	var effs []wf.Effect
	for _, id := range ids {
		effs = append(effs, keptBriefDecline(id, keptRepairFailedReason))
	}
	return effs
}

// keptBriefWrite briefs one kept bead. Everything of any length (the brief,
// its size, the admitted content) rides stdin as one JSON document.
func keptBriefWrite(b keptBrief, epic string, admitted briefAdmitted) wf.Effect {
	in, _ := json.Marshal(map[string]any{"admitted": admitted, "description": b.Description, "size": b.Size})
	sum := sha256.Sum256(in)
	return shell.Effect(wf.KeyOf("kept-brief", b.ID, hex.EncodeToString(sum[:8])),
		shell.Run("bash", "-c", keptBriefWriteScript, "kept-brief", b.ID, epic).WithStdin(string(in)).InTemplate(wf.Template("{workdir}")))
}

// keptBriefFinish ends the brief gate of a kept bead without the
// needs-brief label, as ScopeBriefClose decided with keptBriefSizeErr:
// finished closes its gate, otherwise the label goes back. Stdin carries the
// sp_size that decision read; the script acts only while the bead still has
// it (and no label), so a change since is left to the next admission.
func keptBriefFinish(id, epic string, finished bool, size, tree string) wf.Effect {
	raw := json.RawMessage("null")
	if json.Valid([]byte(size)) {
		raw = json.RawMessage(size)
	}
	in, _ := json.Marshal(map[string]any{"sp_size": raw})
	return shell.Effect(wf.KeyOf("kept-brief-finish", id, tree),
		shell.Run("bash", "-c", keptBriefFinishScript, "kept-brief-finish", id, epic, strconv.FormatBool(finished)).WithStdin(string(in)).InTemplate(wf.Template("{workdir}")))
}

// keptBriefFinishOf decides each stale bead of the admitted tree: finished
// (keptBriefSizeErr accepts its size) or not.
func keptBriefFinishOf(ids []string, raw string) []keptBriefEnd {
	var rows []bdDumpIssue
	_ = json.Unmarshal([]byte(raw), &rows)
	byID := map[string]bdDumpIssue{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	var out []keptBriefEnd
	for _, id := range ids {
		r := byID[id]
		size, err := metaTaskSize(r.Metadata)
		done := err == nil && size != nil && keptBriefSizeErr(*size) == nil
		out = append(out, keptBriefEnd{ID: id, Finished: done, Size: string(r.Metadata["sp_size"])})
	}
	return out
}

// keptBriefEnd is one ScopeBriefClose decision.
type keptBriefEnd struct {
	ID       string `json:"id"`
	Finished bool   `json:"finished"`
	Size     string `json:"sp_size"` // the raw sp_size JSON the decision read
}

func keptBriefDecline(id, reason string) wf.Effect {
	return shell.Effect(wf.KeyOf("kept-brief-declined", id),
		shell.RunWith("bash", "-c", keptBriefDeclineScript, "kept-brief-declined", id, effectRecordPath(keptBriefDeclinedPath)).WithStdin(reason).InTemplate(wf.Template("{workdir}")))
}

// keptBriefCloseSH defines close_gate ID EPIC: close every open brief gate
// (the epic's brief-gate label) bead ID depends on by a blocks edge, guarded
// by --if-status open. A failed read fails the script; nothing is masked.
const keptBriefCloseSH = `close_gate() {
  local deps ids b row rc
  deps=$(bd dep list "$1" --json)
  ids=$(printf '%s' "$deps" | jq -r '.[] | select(.status == "open" and .dependency_type == "blocks") | .id')
  for b in $ids; do
    row=$(bd show "$b" --json | jq -c 'if type == "array" then .[0] else . end')
    if [ "$(printf '%s' "$row" | jq --arg l "` + labelBriefGatePrefix + `$2" '(.labels // []) | index($l) != null')" = true ]; then
      rc=0
      bd update "$b" --status closed --if-status open >/dev/null || rc=$?
      [ "$rc" = 0 ] || [ "$rc" = 13 ] || return "$rc"
    fi
  done
}
`

// keptBriefWriteScript briefs kept bead $1 of epic $2 from stdin's JSON
// {admitted, description, size}. While the bead is in the epic and carries
// the needs-brief label, it writes only if the bead is open and its
// description, sp_size and labels are still what admission read (admitted);
// a bead a person changed since is skipped and named, and admission takes it
// up again. The one guarded update (--if-status open --if-assignee ”)
// replaces the description, keeping every "entry: <id> seq: <n>" provenance
// line of the old one that the brief lacks (adoption and settlement read
// them), writes sp_size merged into the bead's metadata, and drops the label.
// Its last step, after its own write of a brief checkKeptBriefs accepted,
// closes the bead's gate. A bead whose label was already gone is left to
// admission's ScopeBriefClose, which judges its size.
//
// Known residual race: bd has no compare-and-set (spw-8ox), so an edit
// between the bd show and the bd update is overwritten.
const keptBriefWriteScript = `set -euo pipefail
shopt -s inherit_errexit
id=$1 epic=$2
in='' desc='' meta=''
trap 'rm -f "$in" "$desc" "$meta"' EXIT
in=$(mktemp) desc=$(mktemp) meta=$(mktemp)
cat > "$in"
skip() { printf 'skip %s: %s\n' "$id" "$1"; exit 0; }
` + keptBriefCloseSH + keptOwnerDepsSH + `
row=$(bd show "$id" --json | jq -c 'if type == "array" then .[0] else . end')
[ "$(printf '%s' "$row" | jq --arg l "sp:$epic" '(.labels // []) | index($l) != null')" = true ] || skip "not in $epic"
if [ "$(printf '%s' "$row" | jq '(.labels // []) | index("` + labelNeedsBrief + `") != null')" = true ]; then
  canon='{description: (.description // ""), sp_size: (.sp_size // null), labels: ((.labels // []) | sort)}'
  live=$(printf '%s' "$row" | jq -c '{description, sp_size: (.metadata // {}).sp_size, labels}' | jq -S -c "$canon")
  adm=$(jq -c '.admitted' "$in" | jq -S -c "$canon")
  [ "$live" = "$adm" ] || skip "changed since admission"
  status=$(printf '%s' "$row" | jq -r '.status // ""')
  [ "$status" = open ] || skip "status $status"
  printf '%s' "$row" | jq -j --slurpfile i "$in" '` + spDataJQ + ` $i[0].description as $n
    | if spdata != null then $n
      else ($n | split("\n")) as $have
        | [(.description // "") | match("(?m)^entry: [0-9a-f]{12}( seq: [0-9]+)?[ \\t]*$"; "g") | .string | select(. as $l | $have | index($l) == null)]
        | $n + (map("\n" + .) | join("")) end' > "$desc"
  printf '%s' "$row" | jq -c --slurpfile i "$in" '(.metadata // {}) + {sp_size: $i[0].size}' > "$meta"
  rc=0
  bd update "$id" --if-status open --if-assignee '' --body-file "$desc" --metadata "@$meta" --remove-label "` + labelNeedsBrief + `" >/dev/null || rc=$?
  [ "$rc" != 13 ] || skip "status or claim changed at the write"
  [ "$rc" = 0 ] || exit "$rc"
  own_deps "$id" "$epic"
  close_gate "$id" "$epic"
else
  # A retry after the gate came off: the edges are reconciled on every pass.
  own_deps "$id" "$epic"
fi
printf '%s\n' "$id"`

// keptBriefFinishScript carries out ScopeBriefClose's decision for bead $1
// (epic $2): $3 true closes its brief gate, false labels it needs-brief
// again (bd's status guard does not cover a label-only edit; the bead is
// read as open just before, and an extra label on a still-gated bead is
// harmless). It acts only while the bead has no label and the sp_size on
// stdin; otherwise it prints a skip and admission decides again.
const keptBriefFinishScript = `set -euo pipefail
shopt -s inherit_errexit
id=$1 epic=$2 finished=$3
in=''
trap 'rm -f "$in"' EXIT
in=$(mktemp)
cat > "$in"
` + keptBriefCloseSH + keptOwnerDepsSH + `
row=$(bd show "$id" --json | jq -c 'if type == "array" then .[0] else . end')
skip() { printf 'skip %s: %s\n' "$id" "$1"; exit 0; }
[ "$(printf '%s' "$row" | jq '(.labels // []) | index("` + labelNeedsBrief + `") == null')" = true ] || skip "labelled needs-brief again"
live=$(printf '%s' "$row" | jq -S -c '(.metadata // {}).sp_size // null')
want=$(jq -S -c '.sp_size // null' "$in")
[ "$live" = "$want" ] || skip "size changed since admission"
if [ "$finished" = true ]; then
  own_deps "$id" "$epic"
  close_gate "$id" "$epic"
else
  [ "$(printf '%s' "$row" | jq -r '.status // ""')" = open ] || skip "not open"
  bd update "$id" --add-label "` + labelNeedsBrief + `" >/dev/null
  echo "recovered $id: no needs-brief label but an unfinished size; labelled again" >&2
fi
printf '%s\n' "$id"`

// keptBriefDeclineScript upserts $1's reason (stdin: agent text, never argv)
// into the JSON object at $2, written whole through a temp file.
const keptBriefDeclineScript = `set -euo pipefail
id=$1 f=$2
mkdir -p "$(dirname "$f")"
r=$(mktemp)
t=''
trap 'rm -f "$r" "$t"' EXIT
cat > "$r"
cur='{}'
[ ! -s "$f" ] || cur=$(cat "$f")
t=$(mktemp "$f.XXXXXX")
printf '%s' "$cur" | jq --arg id "$id" --rawfile reason "$r" '.[$id] = $reason' >"$t"
mv "$t" "$f"`

// keptBriefParkOut is ScopeBriefPark's output: the kept beads it parks, each
// with the reason the repair gave.
type keptBriefParkOut struct {
	Parks []keptUnbriefed `json:"parks"`
	// Changed are the unbriefable beads a person changed since admission:
	// not parked; admission takes them up again.
	Changed []string `json:"changed,omitempty"`
}

type keptBriefHoldAnswer string

const (
	keptBriefDone     keptBriefHoldAnswer = "briefed"
	keptBriefSetAside keptBriefHoldAnswer = "set-aside"
)

const keptBriefHoldQuestion = "Kept review findings could not be briefed: the ScopeAdmission output lists each under unbriefable with the size repair's reason. For each, either brief it yourself (replace its description with what to change, the files and the acceptance checks; set its sp_size; remove the " + labelNeedsBrief + " label; the run then closes its brief gate) and answer briefed, or answer set-aside: the run parks every listed finding (bd status deferred, kept under the epic, listed under Needs your decision in the report) and carries on. Only a person may answer."

// keptBriefParkStep names the state that parks a kept bead, in parked.json.
const keptBriefParkStep = "ScopeBriefPark"

// keptBriefParkEffect parks kept bead id through the shared parking helper's
// script (parkScript), behind keptParkGuardSH: the bead is parked only if,
// at the effect, it is still open, unclaimed, labelled needs-brief and as
// admission read it (admitted). Stdin carries both the reason and the
// admitted content.
func keptBriefParkEffect(id, reason string, admitted briefAdmitted) wf.Effect {
	in, _ := json.Marshal(map[string]any{"reason": "the size repair could not brief it: " + reason, "admitted": admitted})
	return shell.Effect(wf.KeyOf("park", ParkKeptUnbriefed, id),
		shell.RunWith("bash", "-c", keptParkGuardSH+parkScript, "park", id, ParkKeptUnbriefed, keptBriefParkStep, "true", effectRecordPath(ParkedPath), wf.Template(parkMarker)).WithStdin(string(in)))
}

func keptBriefParkEffects(ps []keptUnbriefed, raw string) []wf.Effect {
	admitted := briefAdmittedRows(raw)
	var effs []wf.Effect
	for _, p := range ps {
		effs = append(effs, keptBriefParkEffect(p.ID, p.Reason, admitted[p.ID]))
	}
	return effs
}

// keptParkGuardSH runs before parkScript in the same script, with its argv
// ($1 the bead): it reads stdin's {reason, admitted}, and parks nothing
// (prints "not parked") unless bead $1 is open (or already deferred: an
// earlier attempt of this park, which parkScript records), unassigned,
// labelled needs-brief, and its description, sp_size and labels equal
// admitted; then it hands the reason to parkScript as its stdin (parkScript
// sets its own EXIT trap, so the guard's files are released first, and its
// own error handling, so errexit is off again). It runs with errexit and
// pipefail: a failed read (bd show failing with nothing on stdout) fails the
// effect, for a retry, never reads as "changed".
const keptParkGuardSH = `set -eo pipefail
g_in=$(mktemp) && g_r=$(mktemp) || exit 1
trap 'rm -f "$g_in" "$g_r"' EXIT
cat > "$g_in" || exit 1
jq -j '.reason' "$g_in" > "$g_r" || exit 1
g_row=$(bd show "$1" --json | jq -c 'if type == "array" then .[0] else . end') || { echo "park: cannot read $1" >&2; exit 1; }
g_canon='{description: (.description // ""), sp_size: (.sp_size // null), labels: ((.labels // []) | sort)}'
g_live=$(printf '%s' "$g_row" | jq -c '{description, sp_size: (.metadata // {}).sp_size, labels}' | jq -S -c "$g_canon") || exit 1
g_adm=$(jq -c '.admitted' "$g_in" | jq -S -c "$g_canon") || exit 1
g_ok=$(printf '%s' "$g_row" | jq '(.status == "open" or .status == "deferred") and ((.assignee // "") == "") and ((.labels // []) | index("` + labelNeedsBrief + `") != null)') || exit 1
if [ "$g_ok" != true ] || [ "$g_live" != "$g_adm" ]; then echo "not parked $1 ($2): changed since admission"; exit 0; fi
exec 0< "$g_r"
rm -f "$g_in" "$g_r"
trap - EXIT
set +e
`

// keptBriefCloseOut is ScopeBriefClose's output: its decision for each
// bead without the label whose gate is open, and the digest of the tree admission read (it keys the closes, so
// a gate reopened later is closed again).
type keptBriefCloseOut struct {
	Ends []keptBriefEnd `json:"ends"`
	Tree string         `json:"tree"`
}

func treeDigest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

// briefGatesScript lists the ids of epic $1's open brief gates.
const briefGatesScript = `set -euo pipefail; bd list --label "` + labelBriefGatePrefix + `$1" --status open --json --limit 0 | jq -c '[.[].id]'`

// staleBriefGates are the tree's open beads without the needs-brief label
// that still depend, by a blocks edge (the only edge close_gate releases), on
// an open brief gate (gates: a JSON array of ids). ScopeBriefClose finishes
// each: it closes the gate of a finished brief and labels an unfinished one
// again.
func staleBriefGates(raw, gates string) ([]string, error) {
	var open []string
	if strings.TrimSpace(gates) != "" {
		if err := json.Unmarshal([]byte(gates), &open); err != nil {
			return nil, fmt.Errorf("brief gates: %w", err)
		}
	}
	if len(open) == 0 {
		return nil, nil
	}
	var rows []bdDumpIssue
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, fmt.Errorf("scope tree: %w", err)
	}
	var out []string
	for _, r := range rows {
		if r.Status != "open" || slices.Contains(r.Labels, labelNeedsBrief) {
			continue
		}
		for _, d := range r.Dependencies {
			if d.Type == "blocks" && slices.Contains(open, d.DependsOn) {
				out = append(out, r.ID)
				break
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// guardedBriefParks keeps the unbriefable beads still as admission read them
// (admitted tree) in the fresh tree: open, unclaimed, labelled and with the
// same description, size and labels.
func guardedBriefParks(unbriefable []keptUnbriefed, admitted, fresh string) keptBriefParkOut {
	then, now := briefAdmittedRows(admitted), map[string]bdDumpIssue{}
	var rows []bdDumpIssue
	_ = json.Unmarshal([]byte(fresh), &rows)
	for _, r := range rows {
		now[r.ID] = r
	}
	var o keptBriefParkOut
	for _, u := range unbriefable {
		r, ok := now[u.ID]
		a, had := then[u.ID]
		if ok && had && r.Status == "open" && r.Assignee == "" && slices.Contains(r.Labels, labelNeedsBrief) && briefAdmittedOf(r).equal(a) {
			o.Parks = append(o.Parks, u)
		} else {
			o.Changed = append(o.Changed, u.ID)
		}
	}
	return o
}
