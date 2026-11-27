package superauto

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type scopeDeferredRepair struct {
	Work             ScopeGradeWork       `json:"work"`
	Deferrals        []ScopeGradeDeferral `json:"deferrals"`
	RelatedOriginals []ScopeGradeWork     `json:"relatedOriginals,omitempty"`
}

type scopeRepairReplacement struct {
	ID         string                `json:"id"`
	Check      string                `json:"directCheck"`
	Originals  []ScopeGradeWork      `json:"originals"`
	Deferred   []scopeDeferredRepair `json:"deferred,omitempty"`
	SourceKeys map[string]string     `json:"sourceKeys,omitempty"`
}

func scopeRepairRoster(decision topScopeDecision, id string, earlier []*scopeRepairReplacement, sourceKeys map[string]string) *scopeRepairReplacement {
	p := decision.Output.Receipt.Partition
	record := &scopeRepairReplacement{ID: id, Check: p.DirectCheck, SourceKeys: map[string]string{}}
	for _, work := range decision.Input.Next {
		if key := sourceKeys[work.ID]; key != "" && key != work.ID {
			record.SourceKeys[work.ID] = key
		}
		var prior *scopeRepairReplacement
		for _, past := range earlier {
			if past != nil && past.ID == work.ID {
				prior = past
				record.Deferred = append(record.Deferred, past.Deferred...)
				maps.Copy(record.SourceKeys, past.SourceKeys)
				break
			}
		}
		switch topScopeRepairAllocation(decision, work.ID, work.FindingIDs) {
		case "replace":
			if prior == nil {
				record.Originals = append(record.Originals, work)
			} else {
				record.Originals = append(record.Originals, prior.Originals...)
			}
		case "defer":
			deferred := scopeDeferredRepair{Work: work}
			if prior != nil {
				deferred.RelatedOriginals = prior.Originals
			}
			for _, deferral := range p.Deferrals {
				if deferral.ID == work.ID || slices.Contains(work.FindingIDs, deferral.ID) {
					deferred.Deferrals = append(deferred.Deferrals, deferral)
				}
			}
			record.Deferred = append(record.Deferred, deferred)
		}
	}
	return record
}

type scopeFiledReplacement struct {
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Repair      scopeRepairReplacement `json:"repair"`
	// Checkpoint and Receipt name the grade that filed this replacement when
	// it joined a batch filed at an earlier checkpoint; empty means the
	// batch's own.
	Checkpoint string `json:"checkpoint,omitempty"`
	Receipt    string `json:"candidateId,omitempty"`
}

type scopeReplacementBatch struct {
	Base         string                   `json:"base"`
	Checkpoint   string                   `json:"scopeRepairCheckpoint"`
	Replacements []scopeFiledReplacement  `json:"replacements"`
	Receipt      string                   `json:"candidateId"`
	Settlement   []FixVerificationReceipt `json:"settlement,omitempty"`
}

func scopeFiledRepair(title, description string, repair *scopeRepairReplacement) []scopeFiledReplacement {
	if repair == nil {
		return nil
	}
	return []scopeFiledReplacement{{Title: title, Description: description, Repair: *repair}}
}

func (b scopeReplacementBatch) handback() string {
	var open, verified, deferred, sourceKeys []string
	for _, item := range b.Replacements {
		originals := scopeRepairIDs(item.Repair.Originals)
		for stable, source := range item.Repair.SourceKeys {
			sourceKeys = append(sourceKeys, stable+" = "+source)
		}
		at := slices.IndexFunc(b.Settlement, func(r FixVerificationReceipt) bool { return r.ID == item.Repair.ID })
		if at >= 0 && b.Settlement[at].Disposition == FixVerified {
			r := b.Settlement[at]
			verified = append(verified, fmt.Sprintf("%s at %s (%s)", originals, r.Tip, r.Evidence))
		} else {
			reason := "direct check pending or unavailable"
			if at >= 0 {
				reason = b.Settlement[at].Evidence
			}
			open = append(open, fmt.Sprintf("%s (%s)", originals, reason))
		}
		for _, work := range item.Repair.Deferred {
			if len(work.RelatedOriginals) > 0 {
				deferred = append(deferred, "original IDs "+scopeRepairIDs(work.RelatedOriginals)+" carried by "+work.Work.ID)
			}
			for _, d := range work.Deferrals {
				deferred = append(deferred, fmt.Sprintf("%s, prerequisite %s, reason %s, re-entry %s", d.ID, d.Prerequisite, d.Reason, d.Reentry))
			}
		}
	}
	var details []string
	if len(open) > 0 {
		details = append(details, "Open replaced IDs: "+strings.Join(open, ", "))
	}
	if len(verified) > 0 {
		details = append(details, "Verified replacement for IDs: "+strings.Join(verified, ", "))
	}
	if len(deferred) > 0 {
		details = append(details, "Open deferred work: "+strings.Join(deferred, ". "))
	}
	if len(sourceKeys) > 0 {
		slices.Sort(sourceKeys)
		details = append(details, "Original report keys: "+strings.Join(slices.Compact(sourceKeys), ", "))
	}
	return strings.Join(strings.Fields(fmt.Sprintf("Scope repair at %s, original head %s. %s", b.Checkpoint, b.Base, strings.Join(details, ". "))), " ")
}

func scopeRepairIDs(works []ScopeGradeWork) string {
	var ids []string
	for _, work := range works {
		ids = append(ids, work.ID)
		ids = append(ids, work.FindingIDs...)
	}
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), ", ")
}

const scopeReplacementPath = "scope-repair.json"

func observeScopeReplacement() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", receiptReadScript, "scope-replacement-record", inRecords(scopeReplacementPath)).In("{workdir}"))
}

// persistScopeReplacement records the batch in the run records. It leaves
// run.md's scopeGrade note alone, so a hold's note is never overwritten; the
// report reads the batch from the record (sw-cl86).
func persistScopeReplacement(batch scopeReplacementBatch) []wf.Effect {
	raw, _ := json.Marshal(batch)
	return []wf.Effect{
		coverageFileEffect(wf.KeyWith("scope-repair", wf.Template("{run}"), topScopeDigest(batch)), inRecords(scopeReplacementPath), string(raw)),
	}
}

func scopeRepairFromRecord(result shell.Result) scopeReplacementBatch {
	var batch scopeReplacementBatch
	data, err := topScopeObservationText(result)
	if err != nil || result.Exit != 0 || json.Unmarshal([]byte(data), &batch) != nil {
		return scopeReplacementBatch{}
	}
	return batch
}

// scopeRepairFiling records an approved replacement for its direct check at
// the report. The run goes on: an applied redirect is the grade's guidance
// taken, not a hold (sw-cl86). A replacement filed while an earlier one is
// still unchecked joins its batch, which keeps the earlier base.
func scopeRepairFiling(decision topScopeDecision, filed []scopeFiledReplacement, pending wf.Counter, prior scopeReplacementBatch) []wf.Effect {
	if len(filed) == 0 {
		return nil
	}
	batch := scopeReplacementBatch{Base: decision.Input.Head, Checkpoint: decision.Input.Checkpoint,
		Receipt: decision.Output.Receipt.CandidateID, Replacements: filed}
	if len(prior.Replacements) != 0 && len(prior.Settlement) == 0 {
		merged := prior
		merged.Replacements = slices.Clone(prior.Replacements)
		for _, item := range filed {
			if slices.ContainsFunc(merged.Replacements, func(r scopeFiledReplacement) bool { return r.Repair.ID == item.Repair.ID }) {
				continue
			}
			if batch.Checkpoint != prior.Checkpoint || batch.Receipt != prior.Receipt {
				item.Checkpoint, item.Receipt = batch.Checkpoint, batch.Receipt
			}
			merged.Replacements = append(merged.Replacements, item)
		}
		batch = merged
	}
	return append(persistScopeReplacement(batch), pending.Inc())
}

// scopeRepairRecorded is the replacement record already in the run records,
// or none.
func scopeRepairRecorded(c wf.Ctx, record wf.Observation[shell.Result]) scopeReplacementBatch {
	result, err := wf.Observed(c, record)
	if err != nil {
		return scopeReplacementBatch{}
	}
	return scopeRepairFromRecord(result)
}

// unverified lists the replacements whose direct check did not pass.
func (b scopeReplacementBatch) unverified() []string {
	var open []string
	for _, item := range b.Replacements {
		at := slices.IndexFunc(b.Settlement, func(r FixVerificationReceipt) bool { return r.ID == item.Repair.ID })
		if at < 0 || b.Settlement[at].Disposition != FixVerified {
			open = append(open, item.Repair.ID)
		}
	}
	return open
}

func scopeRepairVerification(batch scopeReplacementBatch, epic, head string, beads []bd.Issue, landings []TaskLanding) FixVerificationInput {
	if !fullCommitSHA.MatchString(head) || head == batch.Base {
		return FixVerificationInput{}
	}
	input := FixVerificationInput{CycleBase: batch.Base, CycleTip: head}
	var accepted []TaskLanding
	for _, filed := range batch.Replacements {
		at := slices.IndexFunc(beads, func(bead bd.Issue) bool {
			return bead.Title == filed.Title && bead.Parent == epic && bead.Description == filed.Description
		})
		if at < 0 {
			continue
		}
		landed := codeTaskFixRanges([]bd.Issue{beads[at]}, landings)
		if len(landed) != 1 {
			continue
		}
		claim, _ := json.Marshal(filed.Repair.Originals)
		site, cycle := batch.Checkpoint, batch.Receipt
		if filed.Checkpoint != "" {
			site, cycle = filed.Checkpoint, filed.Receipt
		}
		input.Items = append(input.Items, FixVerificationItem{
			FixVerificationKey: FixVerificationKey{ID: filed.Repair.ID, ClaimSeq: 1, AttemptSeq: 1, Tip: head},
			Site:               site, Cycle: cycle, Base: landed[0].Base, Changes: codeFixRange(landed[0]),
			Claim: "Direct check at the accepted integration tip: " + filed.Repair.Check + "\nOriginal operations and behavior: " + string(claim),
		})
		accepted = append(accepted, landed[0])
	}
	input.CycleDiff = formatCodeFixRanges(accepted)
	return input
}

func settleScopeRepair(batch scopeReplacementBatch, input FixVerificationInput, result FixVerificationResult, current string) scopeReplacementBatch {
	var receipts []FixVerificationReceipt
	if current == input.CycleTip && checkFixVerification(result, input) == nil {
		receipts = result.Receipts
	}
	for _, filed := range batch.Replacements {
		at := slices.IndexFunc(receipts, func(r FixVerificationReceipt) bool { return r.ID == filed.Repair.ID })
		if at >= 0 {
			batch.Settlement = append(batch.Settlement, receipts[at])
			continue
		}
		reason := "No matching accepted replacement and direct-check receipt."
		if input.CycleTip != "" && current != input.CycleTip {
			reason = "Integration head changed or could not be confirmed after the direct check."
		}
		batch.Settlement = append(batch.Settlement, FixVerificationReceipt{
			FixVerificationKey: FixVerificationKey{ID: filed.Repair.ID, ClaimSeq: 1, AttemptSeq: 1, Tip: input.CycleTip},
			Disposition:        FixUnverified, Evidence: reason,
		})
	}
	return batch
}

// The filed roster is the hand-back fallback if Code or direct verification
// cannot run. A later stop also retains a roster already carried into regrading.
func scopeRepairHold(decision topScopeDecision, replacements []scopeFiledReplacement) wf.Effect {
	note := topScopeHandback(decision)
	if len(replacements) > 0 {
		batch := scopeReplacementBatch{Base: decision.Input.Head, Checkpoint: decision.Input.Checkpoint, Replacements: replacements}
		note += ". " + batch.handback()
	}
	return topSetField("scopeGrade", note)
}

type (
	ScopeReadReplacement   struct{}
	ScopeVerifyReplacement struct{}
	ScopeSettleReplacement struct{}
)

type ScopeReplacementRecord struct{}

type scopeReplacementReview struct {
	Batch scopeReplacementBatch `json:"scopeRepairBatch"`
	Input FixVerificationInput  `json:"scopeRepairCheckInput"`
}

func scopeReplacementVerifier() wf.Child[FixVerificationInput, FixVerificationResult] {
	return buildFixVerification("scope-replacement-verification", func(state string) wf.Prompt {
		return tieredPromptFile(state, SkillPrompt("super-auto/scope-replacement-prompt.md"), wf.ChildInput(), wf.Bound("REPO_ROOT", "{integrationWorktree}"))
	})
}

func scopeRepairReview(d *wf.Def, record wf.Observation[shell.Result], head wf.Observation[string], beads wf.Observation[[]bd.Issue],
	epic func(wf.Ctx) string, landings func(wf.Ctx) []TaskLanding, next wf.State) *wf.Compute[ScopeReadReplacement, scopeReplacementReview] {
	prepare := wf.NewCompute[ScopeReadReplacement](d, func(c wf.Ctx) (scopeReplacementReview, error) {
		source, _ := wf.Observed(c, record)
		batch := scopeRepairFromRecord(source)
		out := scopeReplacementReview{Batch: batch}
		if len(batch.Replacements) != 0 && len(batch.Settlement) == 0 {
			current, _ := wf.Observed(c, head)
			tracker, _ := wf.Observed(c, beads)
			out.Input = scopeRepairVerification(batch, epic(c), current, tracker, landings(c))
		}
		return out, nil
	}).Observes(record, head, beads)
	verify := wf.NewSub[ScopeVerifyReplacement](d, scopeReplacementVerifier(), func(c wf.Ctx) FixVerificationInput {
		return wf.ComputedOf(c, prepare).Input
	})
	settled := wf.NewCompute[ScopeSettleReplacement](d, func(c wf.Ctx) (scopeReplacementBatch, error) {
		plan := wf.ComputedOf(c, prepare)
		if len(plan.Batch.Settlement) != 0 {
			return plan.Batch, nil
		}
		current, _ := wf.Observed(c, head)
		return settleScopeRepair(plan.Batch, plan.Input, wf.ChildResult(c, verify), current), nil
	}).Observes(head)
	ordinary := prepare.To(next, "no filed scope replacement")
	check := prepare.To(verify, "check the named replacement at its accepted head")
	unavailable := prepare.To(settled, "no verified landing to check")
	prepare.Route(func(out scopeReplacementReview, _ wf.Ctx) wf.Edge[ScopeReadReplacement] {
		if len(out.Batch.Replacements) == 0 {
			return ordinary
		}
		if len(out.Input.Items) == 0 {
			return unavailable
		}
		return check
	}, ordinary, unavailable, check)
	prepare.Retry(wf.Attempts(1, ordinary).OnClass(wf.Unavailable, ordinary).OnClass(wf.Blocked, ordinary))
	done := verify.To(settled, "retain direct-check disposition")
	verify.Exits(wf.OnExit[FixesReviewed](done), wf.OnExit[FixesUnverified](done))
	verify.Retry(wf.Attempts(1, done).OnClass(wf.Unavailable, done).OnClass(wf.Blocked, done))
	// The settled replacement is reported, verified or open; it never holds
	// the run (sw-cl86). An unverified one makes the report not ready.
	handback := settled.To(next, "report exact original and deferred findings")
	settled.Route(func(out scopeReplacementBatch, c wf.Ctx) wf.Edge[ScopeSettleReplacement] {
		return handback.With(persistScopeReplacement(out)...)
	}, handback.With(persistScopeReplacement(scopeReplacementBatch{})...))
	settled.Retry(wf.Attempts(1, handback).OnClass(wf.Unavailable, handback).OnClass(wf.Blocked, handback))
	wf.NewArtifact[RunMD](settled, "run.md", inRecords(RunMDPath))
	wf.NewArtifact[ScopeReplacementRecord](settled, "scope-repair.json", inRecords(scopeReplacementPath))
	return prepare
}
