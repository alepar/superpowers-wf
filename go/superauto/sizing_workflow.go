package superauto

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const leafMaxFilesParam = "leaf-max-files"
const leafMaxCriteriaParam = "leaf-max-criteria"
const leafMaxInterfacesParam = "leaf-max-interfaces"

func parseLeafSizeLimits(files, criteria, interfaces string) (leafSizeLimits, error) {
	limits := defaultLeafSizeLimits()
	for _, p := range []struct {
		name, raw string
		dest      *int
	}{{leafMaxFilesParam, files, &limits.Files}, {leafMaxCriteriaParam, criteria, &limits.Criteria}, {leafMaxInterfacesParam, interfaces, &limits.Interfaces}} {
		if p.raw == "" {
			continue
		}
		n, err := strconv.Atoi(p.raw)
		if err != nil || n <= 0 {
			return limits, fmt.Errorf("%s must be a positive integer", p.name)
		}
		*p.dest = n
	}
	return limits, nil
}
func declareLeafSizeParams(d *wf.Def) func(wf.Ctx) (leafSizeLimits, error) {
	files := d.Param("leaf-max-files")
	criteria := d.Param("leaf-max-criteria")
	interfaces := d.Param("leaf-max-interfaces")
	return func(ctx wf.Ctx) (leafSizeLimits, error) {
		return parseLeafSizeLimits(ctx.Param(files), ctx.Param(criteria), ctx.Param(interfaces))
	}
}

type sizeLimitsOutput struct {
	Files      int `json:"leafMaxFiles"`
	Criteria   int `json:"leafMaxCriteria"`
	Interfaces int `json:"leafMaxInterfaces"`
}

func sizeLimitsValue(l leafSizeLimits) sizeLimitsOutput {
	return sizeLimitsOutput{l.Files, l.Criteria, l.Interfaces}
}

var leafFilesInput = wf.Bound("LEAF_MAX_FILES", "{leafMaxFiles}")
var leafCriteriaInput = wf.Bound("LEAF_MAX_CRITERIA", "{leafMaxCriteria}")
var leafInterfacesInput = wf.Bound("LEAF_MAX_INTERFACES", "{leafMaxInterfaces}")

type sizeCorrection struct {
	ID   string   `json:"id" maxlen:"2000"`
	Size TaskSize `json:"size"`
}

func sizedPromotionDecision(o promoOut, tree gateTree, parent string, limits leafSizeLimits) (applyOut, error) {
	if err := validatePromotionRows(o, tree, parent); err != nil {
		return applyOut{}, err
	}
	var out applyOut
	for _, row := range o.Rows {
		var bead gateBead
		for _, b := range tree.Beads {
			if b.ID == row.ID {
				bead = b
				break
			}
		}
		if structuralKind(bead) != "" {
			continue
		}
		size := bead.Size
		if row.Size != nil {
			size = row.Size
		}
		if size == nil {
			return applyOut{}, fmt.Errorf("promotion size: %s has no declaration; supply a complete size correction", row.ID)
		}
		if err := validateTaskSize(*size); err != nil {
			return applyOut{}, fmt.Errorf("promotion size: %s: %w", row.ID, err)
		}
		verdict, test := classifyTaskSize(*size, limits)
		if row.Verdict != promoSplit && (row.Verdict != verdict || row.Test != test) {
			return applyOut{}, fmt.Errorf("promotion size: %s requires verdict %s and test %s", row.ID, verdict, test)
		}
		if verdict == promoPromote {
			out.Promoted = append(out.Promoted, row.ID)
		}
		out.Split = out.Split || row.Verdict == promoSplit
		if row.Size != nil {
			out.Corrections = append(out.Corrections, sizeCorrection{row.ID, *size})
		}
	}
	return out, nil
}
func sizeCorrectionEffects(out applyOut) []wf.Effect {
	var effects []wf.Effect
	for _, fix := range out.Corrections {
		raw, _ := json.Marshal(fix.Size)
		effects = append(effects, bd.SetMetadata(wf.KeyOf("promotion-size", fix.ID, string(raw)), fix.ID, map[string]string{metaSize: string(raw)}))
	}
	return effects
}

func validateDecompositionSizes(items []WorkItem, tree gateTree, parent string) error {
	for _, item := range items {
		var bead *gateBead
		for i := range tree.Beads {
			b := &tree.Beads[i]
			if b.open() && b.Parent == parent && b.Title == item.Title {
				bead = b
				break
			}
		}
		if bead == nil {
			return fmt.Errorf("decompose size: %s has no open direct child bead", item.Title)
		}
		if structuralKind(*bead) != "" {
			continue
		}
		if item.Size == nil {
			return fmt.Errorf("decompose size: %s has no declaration", item.Title)
		}
		if err := validateTaskSize(*item.Size); err != nil {
			return fmt.Errorf("decompose size: %s: %w", item.Title, err)
		}
		if !reflect.DeepEqual(item.Size, bead.Size) {
			return fmt.Errorf("decompose size: %s does not match bead sp_size", item.Title)
		}
	}
	for _, b := range tree.Beads {
		if !b.open() || b.Parent != parent || structuralKind(b) != "" {
			continue
		}
		if b.Size == nil {
			return fmt.Errorf("decompose size: %s has no declaration", b.Title)
		}
		if err := validateTaskSize(*b.Size); err != nil {
			return fmt.Errorf("decompose size: %s: %w", b.Title, err)
		}
	}
	return nil
}
func decompositionSizeCheck(epicOf func(designPlan) string, parent ...string) wf.Check[designPlan] {
	return decompositionSizeCheckMode(epicOf, designGraphScope{}, parent...)
}

func decompositionSizeCheckMode(epicOf func(designPlan) string, scope designGraphScope, parent ...string) wf.Check[designPlan] {
	obsOf := func(p designPlan) wf.Observation[shell.Result] {
		epic := epicOf(p)
		if len(parent) == 0 {
			return gateTreeObs(epic)
		}
		return shell.Observe(shell.Run("bash", "-c", localPromotionTreeScript, "graph-gate-tree", epic, "{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}", parent[0]).In("{workdir}"))
	}
	goodSize := TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	good := designPlan{EpicID: "example-root", Items: []WorkItem{{Title: "worker", Size: &goodSize}}}
	bad := designPlan{EpicID: "example-root", Items: []WorkItem{{Title: "worker"}}}
	example := `{"root":"example-root","reviewParent":"example-root","tree":[{"id":"example-task","title":"worker","parent":"example-root","metadata":{"sp_size":{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}}}]}`
	return wf.Checkf("decompose-size", func(p designPlan, c wf.Ctx) error {
		if scope.enabled(c) || epicOf(p) == "" {
			return nil
		}
		tree, err := readGateTree(c, obsOf(p))
		if err != nil {
			return err
		}
		reviewed := tree.Root
		if len(parent) > 0 {
			reviewed = tree.ReviewParent
		}
		return validateDecompositionSizes(p.Items, tree, reviewed)
	}).ObservesFrom(func(p designPlan) []wf.Reader {
		if epicOf(p) == "" {
			return nil
		}
		return []wf.Reader{obsOf(p)}
	}).
		Accepts(good, wf.ExampleObserved(obsOf(good), shell.Result{Stdout: example})).
		Refuses(bad, "decompose size: worker has no declaration", wf.ExampleObserved(obsOf(bad), shell.Result{Stdout: example}))
}

func leafSizeParamSpecs() []wf.ParamSpec {
	return []wf.ParamSpec{
		{Name: leafMaxFilesParam, Value: "8", Source: "maximum declared files for a leaf"},
		{Name: leafMaxCriteriaParam, Value: "12", Source: "maximum acceptance criteria for a leaf"},
		{Name: leafMaxInterfacesParam, Value: "6", Source: "maximum public interfaces for a leaf"},
	}
}
func leafSizePreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "leaf-size-limits", Run: func(c wf.PreflightContext) *wf.Refusal {
		_, err := parseLeafSizeLimits(c.Params[leafMaxFilesParam], c.Params[leafMaxCriteriaParam], c.Params[leafMaxInterfacesParam])
		if err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "supply positive integer leaf limits"}
		}
		return nil
	}}
}

// scopeSizeRepairOut is ScopeSizeRepair's output: one complete size for each
// leaf ScopeAdmission found without sp_size.
type scopeSizeRepairOut struct {
	Sizes []sizeCorrection `json:"sizes"`
	// Briefs and Unbriefed answer briefNeeded: each kept bead is briefed or
	// declined with a reason.
	Briefs    []keptBrief     `json:"briefs,omitempty"`
	Unbriefed []keptUnbriefed `json:"unbriefed,omitempty"`
}

// scopeSizeDefaultOut is ScopeSizeDefault's output: the leaves it gives the
// default size.
type scopeSizeDefaultOut struct {
	IDs []string `json:"ids"`
}

type scopeSizeHoldAnswer string

const (
	scopeSizeRetry scopeSizeHoldAnswer = "retry"
	scopeSizeStop  scopeSizeHoldAnswer = "stop"
)

// scopeSizeHoldQuestion is the question of the ScopeSizeHold gate. No route
// enters the gate now (see legacyHoldReason); it is kept for a run adopted
// while held there.
const scopeSizeHoldQuestion = "Scope admission found leaves with no sp_size or kept findings with no brief, and the size repair or the graph gate after it could not settle them. Read the ScopeAdmission output (malformedSize lists each bead whose sp_size cannot be read, with its raw value) and the ScopeSizeRepair journal reasons (a repair line \"skip <id>: present but not a complete size: <raw>\" names a bead whose existing sp_size the repair will not overwrite) and, when the graph gate refused the tree, its findings in " + GraphGateStopPath + " in the run records. A kept finding listed under unbriefable could not be briefed (its reason is given); brief it yourself (replace its description, set its sp_size, remove the sp:needs-brief label) or close it. Set each listed bead's sp_size (bd update <id> --set-metadata 'sp_size={...}') and fix any refused graph rule, then retry: the tree is checked again before admission. Stop ends design. Only a person may answer."

// scopeSizeRepairCheck refuses a repair that leaves a missing leaf without a
// complete valid size. A size for a bead that was not missing one is ignored.
func scopeSizeRepairCheck[S any](admission *wf.Compute[S, scopeCheckpoint]) wf.Check[scopeSizeRepairOut] {
	ok := scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "t", Size: TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}}}
	missing := scopeCheckpoint{scopeFacts: scopeFacts{MissingSize: []string{"t"}}}
	briefed := scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k", Description: "Change worker.go so ...", Size: TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}}}
	kept := scopeCheckpoint{scopeFacts: scopeFacts{BriefNeeded: []string{"k"}}}
	return wf.Checkf("scope-size-repair", func(o scopeSizeRepairOut, c wf.Ctx) error {
		a := wf.ComputedOf(c, admission)
		if err := checkScopeSizes(o, sizeNeeded(a.scopeFacts)); err != nil {
			return err
		}
		return checkKeptBriefs(o, a.BriefNeeded)
	}).Accepts(ok, wf.ExampleComputedOf(admission, missing)).
		Accepts(briefed, wf.ExampleComputedOf(admission, kept)).
		Refuses(scopeSizeRepairOut{}, "scope size repair: t has no size", wf.ExampleComputedOf(admission, missing)).
		Refuses(scopeSizeRepairOut{}, "scope size repair: k has no brief", wf.ExampleComputedOf(admission, kept))
}

func checkScopeSizes(o scopeSizeRepairOut, missing []string) error {
	seen := map[string]bool{}
	for _, s := range o.Sizes {
		if !slices.Contains(missing, s.ID) {
			continue // an extra size is not this check's business
		}
		if seen[s.ID] {
			return fmt.Errorf("scope size repair: %s declared twice", s.ID)
		}
		seen[s.ID] = true
		if err := validateTaskSize(s.Size); err != nil {
			return fmt.Errorf("scope size repair: %s: %w", s.ID, err)
		}
	}
	for _, id := range missing {
		if !seen[id] {
			return fmt.Errorf("scope size repair: %s has no size", id)
		}
	}
	return nil
}

// scopeSizeEffects writes the declared size of each leaf the recorded
// admission found missing one (missing), with scopeSizeWriteScript, keyed by
// bead and size. A size for any other bead is ignored and not written:
// nobody asked for it, and a leaf created since, or one admission left out,
// would otherwise get a size no step requested. The repair declared against
// an earlier admission's tree, so each write is also conditioned on the bead
// as it is now.
func scopeSizeEffects(o scopeSizeRepairOut, missing []string, epic string) []wf.Effect {
	var effs []wf.Effect
	for _, s := range o.Sizes {
		if !slices.Contains(missing, s.ID) {
			continue
		}
		raw, _ := json.Marshal(s.Size)
		effs = append(effs, scopeSizeWrite(s.ID, epic, string(raw)))
	}
	return effs
}

func scopeSizeWrite(id, epic, size string) wf.Effect {
	return shell.Effect(wf.KeyOf("scope-size", id, size),
		shell.Run("bash", "-c", scopeSizeWriteScript, "scope-size", id, epic).WithStdin(size).InTemplate(wf.Template("{workdir}")))
}

// undeclaredSize is the default the run writes on a leaf no step could
// declare a size for: the smallest valid size, so the leaf stays a leaf and
// adds nothing to the scope budget's file count. It is a placeholder, not an
// estimate: the bead is marked sp_size_undeclared and the ledger records it.
const undeclaredSize = `{"files":[],"criteria":1,"interfaces":[],"open_questions":[]}`

// scopeSizeDefault writes undeclaredSize on bead id, marked undeclared, under
// scopeSizeWriteScript's conditions. pass tells one default round's write
// from the next for the same bead.
func scopeSizeDefault(id, epic, pass string) wf.Effect {
	return shell.Effect(wf.KeyOf("scope-size-default", id, pass),
		shell.Run("bash", "-c", scopeSizeWriteScript, "scope-size", id, epic, "undeclared").WithStdin(undeclaredSize).InTemplate(wf.Template("{workdir}")))
}

// scopeSizeReplace writes size on the descent cursor's selected task, whose
// present size is invalid by the leaf rules even where admission can read it
// (a criteria count of 0, a missing list). The write runs after the repair
// unit returns, so the script checks the leaf's current size again at the
// write: it replaces a size that is missing, unreadable or incomplete, and
// never a complete one (a person may have written it meanwhile). flag
// "undeclared" marks a default.
func scopeSizeReplace(id string, epic any, size, flag string) wf.Effect {
	return shell.Effect(wf.KeyOf("scope-size-replace", id, size, flag),
		shell.RunWith("bash", "-c", scopeSizeWriteScript, "scope-size", id, epic, flag, "replace-incomplete").WithStdin(size).InTemplate(wf.Template("{workdir}")))
}

// sizeNeeded is the leaves admission sends to the size repair: those with no
// size and those whose size cannot be read.
func sizeNeeded(f scopeFacts) []string {
	ids := slices.Clone(f.MissingSize)
	for _, m := range f.MalformedSize {
		ids = append(ids, m.ID)
	}
	return ids
}

// scopeSizeWriteScript writes the size on stdin on bead $1 only while that is
// still what ScopeAdmission would send to the repair: the bead is in run $2
// (its parent chain reaches the epic), not closed, not a structural record, a
// leaf (no open children, as admission counts them), and its sp_size is one
// admission cannot count: absent, null, the "null" string bd stores, an
// object without a files list, or a value that does not read as a size
// (malformed text, a non-object, a blank file path). Such a present value is
// overwritten (guard-audit ruling 8: an unreadable size is the repair's to
// replace, not a person's hold); a size admission can read is never touched.
// With $3 set the bead is also marked sp_size_undeclared: the run wrote a
// default because no step could declare its size. With $4
// "replace-incomplete" (scopeSizeReplace) a size admission can read is
// replaced too unless it is complete, checked here at the write. It prints
// the bead id after a write.
//
// Known residual race: bd has no compare-and-set for metadata, so a size a
// person writes between the final bd show and the bd update is overwritten.
// The window is kept to those two adjacent calls, and the update requires
// the status that show observed (--if-status), so a status change in it is
// caught (exit 13 is a skip). spw-8ox tracks a bd metadata compare-and-set
// that would close it.
var scopeSizeWriteScript = `set -euo pipefail
shopt -s inherit_errexit
id=$1 epic=$2
in='' meta=''
trap 'rm -f "$in" "$meta"' EXIT
in=$(mktemp) meta=$(mktemp)
cat > "$in"
one() { jq -c 'if type == "array" then .[0] else . end'; }
skip() { printf 'skip %s: %s\n' "$id" "$1"; exit 0; }
[ "$(bd children "$id" --json | jq '[.[] | select(.status != "closed")] | length')" = 0 ] || skip "has open children"
parent=$(bd show "$id" --json | one | jq -r '.parent // ""')
p=$parent n=0
while [ "$p" != "$epic" ]; do
  { [ -n "$p" ] && [ "$n" -lt 32 ]; } || skip "not under $epic"
  p=$(bd show "$p" --json | one | jq -r '.parent // ""'); n=$((n + 1))
done
row=$(bd show "$id" --json | one)
[ "$(printf '%s' "$row" | jq -r '.parent // ""')" = "$parent" ] || skip "moved"
status=$(printf '%s' "$row" | jq -r '.status // ""')
case $status in open|in_progress) ;; *) skip "status $status" ;; esac
printf '%s' "$row" | jq -e '[.labels[]? | select(startswith("sp-kind:") or . == "` + labelBlocker + `" or . == "` + labelVerifyElsewhere + `")] | length == 0' >/dev/null || skip structural
case $(printf '%s' "$row" | jq -r '.title // ""') in "` + sweepTitlePrefix + `"*|` + strings.Join(structuralFixPrefixes, "*|") + `*) skip structural ;; esac
if [ "$(printf '%s' "$row" | jq -r '.issue_type // ""')" = epic ]; then
  printf '%s' "$row" | jq -e '(.labels // []) | index("sp:needs-design")' >/dev/null || skip "an epic not pending design"
fi
sized='(.metadata.sp_size | if type == "string" then (try fromjson catch null) else . end) as $o
  | if ($o | type) != "object" then false else ($o | with_entries(.key |= ascii_downcase)) as $s | '
if [ "${4:-}" = replace-incomplete ]; then
  # A complete size as validateTaskSize reads it: concrete clean relative
  # paths without repeats, a criteria count of at least 1, and both lists.
  printf '%s' "$row" | jq -e "$sized"'
      ($s.files | type) == "array" and all($s.files[]; type == "string" and (test("^\\s*$") | not) and (test("[*?{}\\\\]") | not)
        and (startswith("/") | not) and (test("(^|/)\\.\\.?(/|$)") | not) and (test("//") | not) and (endswith("/") | not))
      and ($s.files | length) == ($s.files | unique | length)
      and ($s.criteria | type) == "number" and $s.criteria >= 1 and $s.criteria == ($s.criteria | floor)
      and ($s.interfaces | type) == "array" and all($s.interfaces[]; type == "string" and (test("^\\s*$") | not))
      and ($s.interfaces | length) == ($s.interfaces | unique | length)
      and ($s.open_questions | type) == "array" and all($s.open_questions[]; type == "string" and (test("^\\s*$") | not)) end' >/dev/null && skip "holds a complete size"
elif printf '%s' "$row" | jq -e "$sized"'
      ($s.files | type) == "array" and all($s.files[]; type == "string" and (test("^\\s*$") | not)) end' >/dev/null; then
  skip "holds a size admission can read"
fi
rc=0
printf '%s' "$row" | jq -c --slurpfile s "$in" --arg flag "${3:-}" '(.metadata // {}) + {sp_size: $s[0]} + (if $flag == "" then {} else {sp_size_undeclared: true} end)' > "$meta"
bd update "$id" --if-status "$status" --metadata "@$meta" >/dev/null || rc=$?
[ "$rc" != 13 ] || skip "status changed at the write"
[ "$rc" = 0 ] || exit "$rc"
printf '%s\n' "$id"`
