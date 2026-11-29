package superauto

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const scopeGradeRedirectCap = 2

// These files belong to the carried run records. One atomically written file
// names the candidate and its decision, so replay neither spends the redirect
// twice nor releases the candidate while its budget update is unpublished.
// $3 is the checkpoint whose redirect budget is read.
const scopeGradeReadScript = `set -euo pipefail
dir="${1%/}/scope-grade"
if [[ ! -e "$dir" ]]; then
  printf '0\n'
  exit 0
fi
[[ -d "$dir" && ! -L "$dir" ]]
shopt -s nullglob
redirects=("$dir/"*.redirect.json)
# The redirect budget is per checkpoint: count only this checkpoint's
# redirects. A record that cannot be read counts against it.
count=0
if (( ${#redirects[@]} )); then
  count=$(node -e 'const fs = require("node:fs"); let n = 0; for (const f of process.argv.slice(2)) { try { if (JSON.parse(fs.readFileSync(f, "utf8")).receipt.checkpoint !== process.argv[1]) continue; } catch {} n++; } process.stdout.write(String(n));' "$3" "${redirects[@]}")
fi
printf '%d\n' "$count"
files=()
# A cached stop is not replayed: a resume grades again (sw-cl86).
for route in proceed redirect; do
  f="$dir/$2.$route.json"
  if [[ -e "$f" || -L "$f" ]]; then
    [[ -f "$f" && ! -L "$f" ]]
    files+=("$f")
  fi
done
case ${#files[@]} in
  0) ;;
  1) node -e 'const fs = require("node:fs"); const value = JSON.parse(fs.readFileSync(process.argv[1], "utf8")); delete value.receipt.results; process.stdout.write(JSON.stringify(value));' "${files[0]}";;
  *) exit 1;;
esac`

const scopeGradeWorkspaceScript = `set -euo pipefail
records="${1%/}"
key=$(jq -er '.key')
[[ "$records" = /* && -d "$records" && "$key" =~ ^[0-9a-f]{64}$ ]]
root="$(dirname -- "$records")/scope-grader-units"
umask 077
mkdir -p -- "$root"
[[ -d "$root" && ! -L "$root" ]]
target="$root/$key"
mkdir -p -- "$target"
[[ -d "$target" && ! -L "$target" ]]
shopt -s nullglob dotglob
contents=("$target/"*)
[[ ${#contents[@]} -eq 0 ]]
printf '%s' "$target"`

// scopeGradeWorkspaceRecheckScript exits 0 when the unit's grader workspace
// (records' sibling scope-grader-units/<key>) is a directory, not a symlink,
// and empty; otherwise it prints why. It reads; it writes nothing.
const scopeGradeWorkspaceRecheckScript = `t="$(dirname -- "${1%/}")/scope-grader-units/$2"
if [ -L "$t" ] || [ ! -d "$t" ]; then echo "no workspace directory"; exit 1; fi
if [ -n "$(ls -A -- "$t")" ]; then echo "workspace is not empty"; exit 1; fi`

// scopeGateInput carries no records root: the gate binds the engine's
// {records} where it uses one, so a fork binds its own. A copied absolute
// root would name the run that recorded it. Records is never set; it stays
// so a run that recorded it adopts this definition.
type scopeGateInput struct {
	Request ScopeGradeInput `json:"request"`
	Records string          `json:"records,omitempty"`
	// Advisory marks a checkpoint whose candidate is already landed: a
	// redirect there proceeds and records the grader's asks as open work.
	Advisory bool `json:"advisory,omitempty"`
}

type scopeGateOutput struct {
	Receipt          ScopeGradeReceipt `json:"receipt"`
	BaselineIdentity string            `json:"baselineIdentity,omitempty"`
	Reason           string            `json:"reason,omitempty"`
	Incomplete       bool              `json:"incomplete,omitempty"`
}

type scopeGateRecord struct {
	Redirects int              `json:"redirects"`
	Cached    *scopeGateOutput `json:"cached,omitempty"`
	Problem   string           `json:"problem,omitempty"`
}

func parseScopeGateRecord(stdout, candidate string) (scopeGateRecord, error) {
	count, raw, ok := strings.Cut(stdout, "\n")
	if !ok {
		return scopeGateRecord{}, errors.New("scope grade record has no redirect count")
	}
	total, err := strconv.Atoi(count)
	if err != nil || total < 0 || total > scopeGradeRedirectCap {
		return scopeGateRecord{}, errors.New("scope grade redirect count is invalid")
	}
	history := scopeGateRecord{Redirects: total}
	if raw == "" {
		return history, nil
	}
	var output scopeGateOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		return scopeGateRecord{}, fmt.Errorf("read scope grade receipt: %w", err)
	}
	receipt := output.Receipt
	if receipt.CandidateID != candidate ||
		receipt.Route != "proceed" && receipt.Route != "redirect" ||
		receipt.Route == "redirect" && total == 0 {
		return scopeGateRecord{}, errors.New("scope grade receipt does not match the candidate and budget")
	}
	history.Cached = &output
	return history, nil
}

// applyScopeGradeBudget spends the checkpoint's redirect budget. Scope
// grading never ends a run: a redirect past the budget proceeds with the
// candidate as it stands, and the work it would have replaced or deferred is
// recorded as open with the grader's words (sw-cl86). A replaced item is not
// dropped, since its replacement was to keep a smaller version of it.
func applyScopeGradeBudget(output scopeGateOutput, history scopeGateRecord) scopeGateOutput {
	if history.Cached != nil && history.Cached.Receipt.CandidateID == output.Receipt.CandidateID {
		return *history.Cached
	}
	if output.Receipt.Route == "redirect" && history.Redirects >= scopeGradeRedirectCap {
		output.Receipt.Open = append(output.Receipt.Open, scopeGradeBudgetOpen(output.Receipt.Partition, "redirect budget spent")...)
		output.Receipt.Route, output.Receipt.Partition = "proceed", nil
		output.Reason = "scope grade redirect budget spent at this checkpoint: proceeding with the candidate as it stands; the replaced and deferred work is recorded as open"
	}
	return output
}

func scopeGradeBudgetOpen(partition *ScopeGradePartition, why string) []ScopeGradeUngraded {
	if partition == nil {
		return nil
	}
	var open []ScopeGradeUngraded
	replacement := func(id string) string {
		for _, group := range partition.Groups {
			if slices.Contains(group.Replaced, id) {
				return group.Replacement + " (check: " + group.DirectCheck + ")"
			}
		}
		return partition.Replacement + " (check: " + partition.DirectCheck + ")"
	}
	for _, id := range partition.Replaced {
		open = append(open, ScopeGradeUngraded{ID: id, Reason: why + ", proceeds unnarrowed; the grader asked to replace it: " + replacement(id)})
	}
	for _, id := range partition.Deferred {
		reason := why + ", proceeds undeferred; the grader asked to defer it"
		for _, d := range partition.Deferrals {
			if d.ID == id {
				reason += fmt.Sprintf(": prerequisite %s, reason %s, re-entry %s", d.Prerequisite, d.Reason, d.Reentry)
			}
		}
		open = append(open, ScopeGradeUngraded{ID: id, Reason: reason})
	}
	return open
}

// Baseline IDs index literal quotes from the launch request.
func scopeGradeBaselineIndex(spec, original string) []ScopeGradeBaseline {
	var index []ScopeGradeBaseline
	for _, row := range requirementBaselineRows(spec) {
		if row.ID[0] == 'B' && scopeGradeLiteralQuote(original, row.Text) {
			index = append(index, ScopeGradeBaseline{ID: row.ID, Text: row.Text})
		}
	}
	return index
}

func scopeGradeBaselineObservation() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("node", "-e", baselineDeliveryCommand,
		inRecords(acceptedBaselinePath), inWorktree(SpecPath), fmt.Sprint(baselineSpecLimit), "scope-snapshot").
		InTemplate(wf.Template("{workdir}")))
}

func validateScopeGradeBaseline(request ScopeGradeInput, delivered baselineDelivery, currentHead, currentSpec string) error {
	if delivered.Commit == "" || delivered.SpecSHA256 == "" || delivered.SourceSHA256 == "" || delivered.LaunchBaselineSHA256 == "" {
		return errors.New("accepted launch baseline is missing")
	}
	if baselineDigest(request.PersonRequest) != delivered.SourceSHA256 {
		return errors.New("launch request differs from the accepted baseline source")
	}
	if baselineDigest(delivered.Snapshot) != delivered.SpecSHA256 {
		return errors.New("accepted baseline snapshot digest mismatch")
	}
	if baselineLaunchIdentity(delivered.Snapshot) != delivered.LaunchBaselineSHA256 {
		return errors.New("snapshot differs from the accepted launch baseline")
	}
	if currentHead != request.Head || currentHead == "" {
		return errors.New("current spec does not belong to the scope candidate head")
	}
	if baselineLaunchIdentity(currentSpec) != delivered.LaunchBaselineSHA256 {
		return errors.New("current spec differs from the accepted launch baseline")
	}
	index := make(map[ScopeGradeBaseline]bool)
	for _, row := range scopeGradeBaselineIndex(delivered.Snapshot, request.PersonRequest) {
		index[row] = true
	}
	for _, row := range request.Baseline {
		if !index[row] {
			return fmt.Errorf("scope baseline row %s differs from the accepted launch baseline", row.ID)
		}
	}
	return nil
}

func observeScopeGradeBaseline(c wf.Ctx, request ScopeGradeInput, accepted, current wf.Observation[shell.Result]) (string, error) {
	result, err := wf.Observed(c, accepted)
	if err != nil {
		return "", err
	}
	delivered, err := parseBaselineDelivery(result)
	if err != nil {
		return "", fmt.Errorf("read accepted launch baseline: %w", err)
	}
	result, err = wf.Observed(c, current)
	if err != nil {
		return "", err
	}
	if result.Exit != 0 {
		return "", errors.New("cannot read current spec at the scope candidate head")
	}
	text, err := topScopeObservationText(result)
	if err != nil {
		return "", err
	}
	head, spec, _ := strings.Cut(text, "\n")
	if err := validateScopeGradeBaseline(request, delivered, head, spec); err != nil {
		return "", err
	}
	// Bind the accepted manifest fields. The spec digest binds the snapshot
	// bytes independently of where carried run records are stored.
	return acceptedBaselineIdentity(delivered), nil
}

func acceptedBaselineIdentity(delivered baselineDelivery) string {
	return baselineDigest(strings.Join([]string{
		delivered.Commit, delivered.SpecSHA256, delivered.SourceSHA256, delivered.LaunchBaselineSHA256,
	}, "\x00"))
}

func matchScopeGradeBaseline(c wf.Ctx, request ScopeGradeInput, expected string, accepted, current wf.Observation[shell.Result]) error {
	identity, err := observeScopeGradeBaseline(c, request, accepted, current)
	if err != nil {
		return err
	}
	if identity != expected {
		return errors.New("accepted launch baseline changed since scope grading")
	}
	return nil
}

func checkScopeGateRelease(c wf.Ctx, request ScopeGradeInput, output scopeGateOutput, accepted, current wf.Observation[shell.Result]) error {
	return matchScopeGradeBaseline(c, request, output.BaselineIdentity, accepted, current)
}

func scopeGateMatches(request ScopeGradeInput, receipt ScopeGradeReceipt) bool {
	packets, err := packScopeGrade(request)
	return err == nil && len(packets) > 0 && packets[0].CandidateID == receipt.CandidateID &&
		request.Head == receipt.Head && request.Checkpoint == receipt.Checkpoint
}

type (
	ScopeGradeProceed  struct{}
	ScopeGradeRedirect struct{}
	ScopeGradeStop     struct{}

	scopeGradePrepare struct{}
	scopeGradeHistory struct{}
	scopeGradeUnits   struct{}
	scopeGradeCollect struct{}

	scopeGradeUnitContext  struct{}
	scopeGradeUnitAllocate struct{}
	// scopeGradeUnitRecheck re-checks the grader workspace when the engine
	// cannot say whether its allocation ran (sw-y1sf).
	scopeGradeUnitRecheck struct{}
	scopeGradeUnitPacket  struct{}
	ScopeGradeReview      struct{}
	scopeGradeUnitDone    struct{}
	scopeGradeUnitFailed  struct{}
)

type scopeGateCandidate struct {
	Packets          []scopeGradeUnitInput `json:"packets"`
	ScopeCandidate   string                `json:"scopeCandidate" pattern:"^[0-9a-f]{64}$"`
	Checkpoint       string                `json:"scopeCheckpoint" pattern:"^([A-Za-z0-9][A-Za-z0-9._:-]*)?$"`
	Problem          string                `json:"problem,omitempty"`
	BaselineIdentity string                `json:"baselineIdentity,omitempty"`
}

// scopeGradeUnitInput.Records is never set, as scopeGateInput.Records.
type scopeGradeUnitInput struct {
	Packet  ScopeGradePacket `json:"packet"`
	Records string           `json:"records,omitempty"`
}

type scopeGradeUnitOut struct {
	Result   *ScopeGradeResult    `json:"result,omitempty"`
	Ungraded []ScopeGradeUngraded `json:"ungraded,omitempty"`
	Open     []ScopeGradeUngraded `json:"open,omitempty"`
}

type scopeGradeAllocation struct {
	Key string `json:"key"`
}

type scopeGradeUnitContextOut struct {
	Input string `json:"scopeGradeAllocation"`
	Key   string `json:"scopeGradeAllocationKey" pattern:"^[0-9a-f]{64}$"`
}

type scopeGradeBoundPacket struct {
	Workdir wf.RunPath `json:"workdir"`
	Packet  string     `json:"isolatedScopePacket"`
}

// This is a cooperative read boundary. The issued workspace binds workflow
// tool operations, while the native launcher can inherit its host cwd.
// Only the sealed packet is supplied as task input in the fresh grader context.
func scopeGradeReviewUnit() wf.Child[scopeGradeUnitInput, scopeGradeUnitOut] {
	d := wf.New("scope-grade-unit").Version(1)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	pre := wf.NewCompute[scopeGradeUnitContext](d, func(c wf.Ctx) (scopeGradeUnitContextOut, error) {
		in := wf.InputOf[scopeGradeUnitInput](c)
		raw, err := json.Marshal(scopeGradeAllocation{Key: in.Packet.PacketID})
		return scopeGradeUnitContextOut{Input: string(raw), Key: in.Packet.PacketID}, err
	})
	allocate := shell.Command[scopeGradeUnitAllocate](d, shell.Run("bash", "-c", scopeGradeWorkspaceScript,
		"scope-grade-workspace", inRecords("")).WithStdin("{scopeGradeAllocation}").InTemplate(wf.Template("{workdir}"))).
		Key("scope-grade-workspace", "{scopeGradeAllocationKey}").Idempotent()
	bind := wf.NewCompute[scopeGradeUnitPacket](d, func(c wf.Ctx) (scopeGradeBoundPacket, error) {
		in := wf.InputOf[scopeGradeUnitInput](c)
		raw, err := json.Marshal(in.Packet)
		return scopeGradeBoundPacket{
			Workdir: wf.RunPath("scope-grader-units/" + in.Packet.PacketID),
			Packet:  string(raw),
		}, err
	})
	reviewer := wf.NewAgent[ScopeGradeReview, ScopeGradeResult](d).Dispatch(wf.ModelTier(wf.TierTop))
	done := wf.NewTerminal[scopeGradeUnitDone](d, wf.Success)
	failed := wf.NewTerminal[scopeGradeUnitFailed](d, wf.Stopped)
	pre.ThenTo(allocate, "isolate scope grader workspace")
	allocate.RouteCases(wf.CasesOpen(func(r wf.RunResult) bool { return r.Exit == 0 },
		wf.On(true, allocate.To(bind, "empty review workspace prepared"))).
		Otherwise(allocate.To(failed, "scope grader workspace unavailable")))
	// sw-y1sf: when the engine cannot say whether the allocation ran, a typed
	// read decides: the unit's workspace exists, is no symlink, and is empty
	// (what the allocation leaves). Otherwise the unit fails with the cause.
	workspaceRead := shell.Observe(shell.Run("bash", "-c", scopeGradeWorkspaceRecheckScript, "scope-grade-workspace-recheck", inRecords(""), "{scopeGradeAllocationKey}").In("{workdir}"))
	recheck := wf.NewCompute[scopeGradeUnitRecheck](d, func(c wf.Ctx) (uncertainRecheck, error) {
		return recheckOf(c, workspaceRead, "scope grader workspace allocation uncertain")
	}).Observes(workspaceRead)
	allocate.Retry(wf.Attempts(1, allocate.To(failed, "scope grader workspace allocation failed")).
		OnClass(wf.Uncertain, allocate.To(recheck, "allocation uncertain: re-check the workspace")))
	routeRecheck(recheck, bind, failed, "re-check: the empty workspace is there", "re-check: the workspace is not as allocated", "")
	bind.ThenTo(reviewer, "send only the sealed scope packet")
	reviewer.Spec(wf.PromptFile(SkillPrompt("super-auto/scope-grader-prompt.md"), wf.Bound("SCOPE_PACKET", "{isolatedScopePacket}")),
		wf.Attempts(2, reviewer.To(failed, "scope grader response unavailable")).NoRecovery().
			OnClass(wf.Blocked, reviewer.To(failed, "scope grader dispatch blocked")).
			OnClass(wf.Unavailable, reviewer.To(failed, "scope grader dispatch unavailable")),
		wf.Checkf("scope-grade-answer", func(output ScopeGradeResult, c wf.Ctx) error {
			var err error
			if why, unreadable := output.unreadable(); unreadable {
				// The strict decoder refused the answer: refused on every
				// attempt, as a raw answer that did not decode was, so a
				// second refusal ends the unit at failed (ungraded).
				return errors.New(why)
			}
			var packet ScopeGradePacket
			if err := json.Unmarshal([]byte(wf.ComputedOf(c, bind).Packet), &packet); err != nil {
				return err
			}
			normalized, _ := normalizeScopeGrade(packet, output)
			err = checkScopeGrade(packet, normalized)
			if err == nil && normalized.Route == "stop" && !normalized.OutOfScope {
				err = fmt.Errorf("a stop is only for a packet none of whose work is within the person's request (set outOfScope true); this stop reports missing evidence (%s): grade what the packet holds, keep a mechanism you cannot judge, record the missing evidence in gaps, and return proceed or redirect",
					strings.Join(normalized.Gaps, " / "))
			}
			if err != nil && c.Attempt() > 1 {
				// The first refusal named what was wrong. What the re-ask
				// still leaves unusable is settled at the yield: recorded
				// as ungraded, never a stop (sw-ubmj, sw-cl86).
				return nil
			}
			return err
		}).Accepts(ScopeGradeResult{PacketID: "example", Route: "proceed", Rows: []ScopeGradeRow{}, Gaps: []string{}},
			wf.ExampleComputedOf(bind, scopeGradeBoundPacket{Workdir: "scope-grader-units/example", Packet: `{"packetId":"example"}`})).
			Refuses(ScopeGradeResult{PacketID: "stale", Route: "stop", Rows: []ScopeGradeRow{}, Gaps: []string{"No direct check recorded."}},
				"scope grader result has stale packet ID", wf.ExampleComputedOf(bind, scopeGradeBoundPacket{Workdir: "scope-grader-units/example", Packet: `{"packetId":"example"}`})))
	reviewer.ThenTo(done, "scope grade recorded")
	wf.Yield(done, func(c wf.Ctx) scopeGradeUnitOut {
		packet := wf.InputOf[scopeGradeUnitInput](c).Packet
		result := wf.OutputOf(c, reviewer)
		if why, unreadable := result.unreadable(); unreadable {
			fallback, ungraded := unitScopeGradeFallback(packet, "the grader's answer could not be read: "+why)
			return scopeGradeUnitOut{Result: &fallback, Ungraded: ungraded}
		}
		settled, ungraded, open := settleScopeGrade(packet, result)
		return scopeGradeUnitOut{Result: &settled, Ungraded: ungraded, Open: open}
	})
	// A unit the grader never answered keeps its work as proposed, ungraded
	// with the reason: a missing answer never stops a run (sw-cl86).
	wf.Yield(failed, func(c wf.Ctx) scopeGradeUnitOut {
		fallback, ungraded := unitScopeGradeFallback(wf.InputOf[scopeGradeUnitInput](c).Packet, "the grader gave no usable answer (unavailable, blocked or invalid twice)")
		return scopeGradeUnitOut{Result: &fallback, Ungraded: ungraded}
	})
	return wf.Typed[scopeGradeUnitInput, scopeGradeUnitOut](d)
}

func scopeGradeGate(requireBaseline bool) wf.Child[scopeGateInput, scopeGateOutput] {
	d := wf.New("scope-grade").Version(1)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	accepted, current := scopeGradeBaselineObservation(), topScopeSpecRead()
	pre := wf.NewCompute[scopeGradePrepare](d, func(c wf.Ctx) (scopeGateCandidate, error) {
		in := wf.InputOf[scopeGateInput](c)
		var identity string
		if requireBaseline {
			var err error
			identity, err = observeScopeGradeBaseline(c, in.Request, accepted, current)
			if err != nil {
				return scopeGateCandidate{Problem: err.Error()}, nil
			}
		}
		packets, err := packScopeGrade(in.Request)
		if err != nil {
			return scopeGateCandidate{Problem: err.Error()}, nil
		}
		if len(packets) == 0 {
			return scopeGateCandidate{Problem: "scope candidate unavailable"}, nil
		}
		out := scopeGateCandidate{ScopeCandidate: packets[0].CandidateID, BaselineIdentity: identity, Checkpoint: in.Request.Checkpoint}
		for _, packet := range packets {
			out.Packets = append(out.Packets, scopeGradeUnitInput{Packet: packet})
		}
		return out, nil
	})
	if requireBaseline {
		pre.Observes(accepted, current)
	}
	read := shell.Observe(shell.Run("bash", "-c", scopeGradeReadScript, "scope-grade-read", inRecords(""), "{scopeCandidate}", "{scopeCheckpoint}").
		InTemplate(wf.Template("{workdir}")))
	history := wf.NewCompute[scopeGradeHistory](d, func(c wf.Ctx) (scopeGateRecord, error) {
		r, err := wf.Observed(c, read)
		if err != nil {
			return scopeGateRecord{}, err
		}
		if r.Exit != 0 {
			return scopeGateRecord{Problem: "cannot read scope grade run records"}, nil
		}
		candidate := wf.ComputedOf(c, pre)
		request := wf.InputOf[scopeGateInput](c).Request
		if requireBaseline {
			if err := matchScopeGradeBaseline(c, request, candidate.BaselineIdentity, accepted, current); err != nil {
				return scopeGateRecord{Problem: err.Error()}, nil
			}
		}
		record, err := parseScopeGateRecord(r.Stdout, candidate.ScopeCandidate)
		if err != nil {
			return scopeGateRecord{Problem: err.Error()}, nil
		}
		if record.Cached != nil {
			if !scopeGateMatches(request, record.Cached.Receipt) ||
				requireBaseline && record.Cached.BaselineIdentity != candidate.BaselineIdentity ||
				record.Cached.Receipt.Route == "redirect" && record.Cached.Receipt.Partition == nil {
				return scopeGateRecord{Problem: "cached scope grade does not match the frozen candidate"}, nil
			}
		}
		return record, nil
	}).Observes(read)
	if requireBaseline {
		history.Observes(accepted, current)
	}
	units := wf.NewMap[scopeGradeUnits, scopeGradeUnitInput, string, scopeGradeUnitOut](d,
		wf.FromCompute(pre, func(o scopeGateCandidate) []scopeGradeUnitInput { return o.Packets }),
		func(in scopeGradeUnitInput) string { return in.Packet.PacketID }, scopeGradeReviewUnit())
	collect := wf.NewCompute[scopeGradeCollect](d, func(c wf.Ctx) (scopeGateOutput, error) {
		in := wf.InputOf[scopeGateInput](c)
		candidate := wf.ComputedOf(c, pre)
		joined := wf.Joined(c, units)
		stop := func(reason string) scopeGateOutput {
			return scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: candidate.ScopeCandidate, Head: in.Request.Head,
				Checkpoint: in.Request.Checkpoint, Route: "stop"}, Reason: reason, Incomplete: true}
		}
		packets := make([]ScopeGradePacket, 0, len(candidate.Packets))
		results := make([]ScopeGradeResult, 0, len(candidate.Packets))
		var ungraded []ScopeGradeUngraded
		var open []ScopeGradeUngraded
		for _, unit := range candidate.Packets {
			item := joined.Items[unit.Packet.PacketID]
			packets = append(packets, unit.Packet)
			if item.Result.Result == nil || item.BudgetStopped {
				// A unit that did not complete keeps its work as proposed,
				// ungraded with the reason (sw-cl86).
				fallback, why := unitScopeGradeFallback(unit.Packet, "the scope grader unit did not complete")
				results = append(results, fallback)
				ungraded = append(ungraded, why...)
				continue
			}
			results = append(results, *item.Result.Result)
			ungraded = append(ungraded, item.Result.Ungraded...)
			open = append(open, item.Result.Open...)
		}
		receipt, err := scopeGradeReceipt(in.Request, packets, results)
		if err != nil {
			return stop(err.Error()), nil
		}
		receipt.Ungraded = append(receipt.Ungraded, ungraded...)
		receipt.Open = append(receipt.Open, open...)
		out := scopeGateOutput{Receipt: receipt, BaselineIdentity: candidate.BaselineIdentity}
		if requireBaseline {
			if err := checkScopeGateRelease(c, in.Request, out, accepted, current); err != nil {
				return stop(err.Error()), nil
			}
		}
		if receipt.Route == "stop" {
			var gaps []string
			for _, result := range receipt.Results {
				gaps = append(gaps, result.Gaps...)
			}
			out.Reason = strings.Join(gaps, " / ")
		}
		routeOnly := out
		routeOnly.Receipt.Results, routeOnly.Receipt.Ungraded, routeOnly.Receipt.Open = nil, nil, nil
		raw, err := json.Marshal(routeOnly)
		if err != nil || len(raw) > wf.OutputTail-128 {
			return stop("scope grade routing receipt exceeds its replay bound"), nil
		}
		out = applyScopeGradeBudget(out, wf.ComputedOf(c, history))
		if in.Advisory && out.Receipt.Route == "redirect" {
			out.Receipt.Open = append(out.Receipt.Open, scopeGradeBudgetOpen(out.Receipt.Partition, "advisory checkpoint")...)
			out.Receipt.Route, out.Receipt.Partition = "proceed", nil
			out.Reason = "advisory scope checkpoint: proceeding with the landed candidate; the replaced and deferred work is recorded as open"
		}
		return out, nil
	})
	if requireBaseline {
		collect.Observes(accepted, current)
	}
	proceed := wf.NewTerminal[ScopeGradeProceed](d, wf.Success)
	redirect := wf.NewTerminal[ScopeGradeRedirect](d, wf.Success)
	stop := wf.NewTerminal[ScopeGradeStop](d, wf.Success)
	packOK := pre.To(history, "scope packets sealed")
	packBad := pre.To(stop, "scope packet incomplete")
	if requireBaseline {
		pre.Retry(wf.Attempts(1, packBad).OnClass(wf.Unavailable, packBad))
	}
	pre.Route(func(o scopeGateCandidate, _ wf.Ctx) wf.Edge[scopeGradePrepare] {
		if o.Problem != "" {
			return packBad
		}
		return packOK
	}, packOK, packBad)
	historyBad := history.To(stop, "scope grade run records unavailable")
	history.Retry(wf.Attempts(1, historyBad).OnClass(wf.Unavailable, historyBad))
	historyGo := history.To(units, "dispatch fresh scope graders")
	replayProceed := history.To(proceed, "reuse exact approved scope candidate")
	replayRedirect := history.To(redirect, "reuse exact redirected scope candidate")
	history.Route(func(o scopeGateRecord, _ wf.Ctx) wf.Edge[scopeGradeHistory] {
		switch {
		case o.Problem != "":
			return historyBad
		case o.Cached == nil:
			return historyGo
		case o.Cached.Receipt.Route == "proceed":
			return replayProceed
		default:
			return replayRedirect
		}
	}, historyBad, historyGo, replayProceed, replayRedirect)
	units.OnSiblingFailure(wf.ContinueSiblings).
		Join(wf.AllSettled(), units.To(collect, "scope units complete"), units.To(collect, "collect missing scope units"))
	proceedEdge := collect.To(proceed, "scope plan approved")
	redirectEdge := collect.To(redirect, "scope replacement approved")
	stopEdge := collect.To(stop, "scope hand-back")
	unrecorded := collect.To(stop, "scope receipt could not be recorded")
	collect.Retry(wf.Attempts(1, unrecorded).OnClass(wf.Blocked, collect.To(stop, "scope receipt write blocked")).OnClass(wf.Unavailable, collect.To(stop, "scope receipt writer unavailable")))
	write := func(path string, key wf.Key, value scopeGateOutput) wf.Effect {
		raw, _ := json.Marshal(value)
		return coverageFileEffect(key, path, string(raw))
	}
	declared := func(route string) wf.Effect {
		return write(inRecords("scope-grade/{scopeCandidate}."+route+".json"),
			wf.KeyOf("scope-grade-receipt", "{scopeCandidate}", route), scopeGateOutput{})
	}
	collect.Route(func(o scopeGateOutput, c wf.Ctx) wf.Edge[scopeGradeCollect] {
		candidate := wf.ComputedOf(c, pre)
		route := o.Receipt.Route
		if o.Incomplete {
			route = "incomplete"
		}
		file := inRecords("scope-grade/" + candidate.ScopeCandidate + "." + route + ".json")
		effect := write(file, wf.KeyOf("scope-grade-receipt", candidate.ScopeCandidate, route), o)
		switch o.Receipt.Route {
		case "proceed":
			return proceedEdge.With(effect)
		case "redirect":
			return redirectEdge.With(effect)
		default:
			return stopEdge.With(effect)
		}
	}, proceedEdge.With(declared("proceed")), redirectEdge.With(declared("redirect")), stopEdge.With(declared("stop")), stopEdge.With(declared("incomplete")))

	result := func(c wf.Ctx) scopeGateOutput {
		if cached := wf.ComputedOf(c, history).Cached; cached != nil {
			return *cached
		}
		return wf.ComputedOf(c, collect)
	}
	wf.Yield(proceed, result)
	wf.Yield(redirect, result)
	wf.Yield(stop, func(c wf.Ctx) scopeGateOutput {
		if o := result(c); o.Receipt.Route == "stop" {
			return o
		}
		reason := wf.ComputedOf(c, pre).Problem
		if reason == "" {
			reason = wf.ComputedOf(c, history).Problem
		}
		if reason == "" {
			reason = "scope receipt unavailable"
		}
		return scopeGateOutput{Receipt: ScopeGradeReceipt{Route: "stop"}, Reason: reason}
	})
	return wf.Typed[scopeGateInput, scopeGateOutput](d)
}

// scopeVerdictReasons are what a producer is sent back with when the grader
// found nothing in its work within the person's request: the verdict and the
// grader's gaps (sw-65vl).
func scopeVerdictReasons(out scopeGateOutput) []string {
	reasons := []string{"The scope grade found nothing in this work within the person's request. Revise it to what the request asks for, or keep it and say in your result why it is in scope."}
	for _, result := range out.Receipt.Results {
		reasons = append(reasons, result.Gaps...)
	}
	return reasons
}

// scopeVerdictStop reports whether a gate's stop is the grader's own
// out-of-scope verdict on the candidate, not a preparation or baseline stop.
func scopeVerdictStop(out scopeGateOutput) bool {
	return out.Receipt.Route == "stop" && !out.Incomplete && len(out.Receipt.Results) > 0
}
