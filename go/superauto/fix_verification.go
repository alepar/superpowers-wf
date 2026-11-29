package superauto

import (
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	FixVerified   = "verified"
	FixUnverified = "unverified"
	FixRegressed  = "regressed"
)

type FixVerificationDisposition string

var fixVerificationDispositions = []FixVerificationDisposition{FixVerified, FixUnverified, FixRegressed}

// FixVerificationKey joins a finding and precisely one claimed, landed attempt.
type FixVerificationKey struct {
	ID         string `json:"id" maxlen:"1000"`
	ClaimSeq   int    `json:"claimSeq"`
	AttemptSeq int    `json:"attemptSeq"`
	Tip        string `json:"tip" maxlen:"1000"`
}

func (k FixVerificationKey) valid() bool {
	return k.ID != "" && k.AttemptSeq > 0 && k.ClaimSeq >= k.AttemptSeq && strings.TrimSpace(k.Tip) != ""
}

// FixVerificationItem supplies the frozen evidence for one named fix.
type FixVerificationItem struct {
	FixVerificationKey
	Site    string `json:"site"`
	Cycle   string `json:"cycle"`
	Base    string `json:"base"`
	Changes string `json:"changes"`
	Claim   string `json:"claim"`
}

// FixVerificationInput separates the cycle's cumulative comparison from
// each named fix's exact landing and changed evidence.
type FixVerificationInput struct {
	CycleBase string                `json:"cycleBase"`
	CycleTip  string                `json:"cycleTip"`
	CycleDiff string                `json:"cycleDiff"`
	Items     []FixVerificationItem `json:"items"`
}

// FixVerificationReceipt is the reviewer's evidence for exactly one request.
// Evidence can describe a problem directly caused by the named fix.
type FixVerificationReceipt struct {
	FixVerificationKey
	Disposition FixVerificationDisposition `json:"disposition" maxlen:"1000"`
	Evidence    string                     `json:"evidence" maxlen:"2700"`
}

func (r FixVerificationReceipt) valid() bool {
	return slices.Contains(fixVerificationDispositions, r.Disposition) && r.FixVerificationKey.valid() && strings.TrimSpace(r.Evidence) != ""
}

type FixVerificationResult struct {
	Receipts []FixVerificationReceipt `json:"receipts"`
}

type (
	ReviewFixes     struct{}
	FixesReviewed   struct{}
	FixesUnverified struct{}
)

func checkFixVerification(out FixVerificationResult, in FixVerificationInput) error {
	requests := make(map[string]FixVerificationKey, len(in.Items))
	for _, item := range in.Items {
		if _, duplicate := requests[item.ID]; duplicate || !item.FixVerificationKey.valid() {
			return fmt.Errorf("invalid or repeated verification request for finding %q", item.ID)
		}
		requests[item.ID] = item.FixVerificationKey
	}
	for _, receipt := range out.Receipts {
		if key, found := requests[receipt.ID]; !found || key != receipt.FixVerificationKey {
			return fmt.Errorf("unexpected or repeated receipt for finding %q", receipt.ID)
		}
		if !receipt.valid() {
			return fmt.Errorf("receipt for finding %q needs a disposition and evidence", receipt.ID)
		}
		delete(requests, receipt.ID)
	}
	if len(requests) != 0 {
		return fmt.Errorf("%d requested fixes have no verification receipt", len(requests))
	}
	return nil
}

// FixVerification reviews a frozen fix batch and returns entry receipts
// without producing findings, changing the ledger, or spending a roast round.
func FixVerification() wf.Child[FixVerificationInput, FixVerificationResult] {
	return buildFixVerification("fix-verification", func(state string) wf.Prompt {
		return tieredPromptFile(state, SkillPrompt("super-auto/review-fixes-prompt.md"),
			wf.ChildInput(), wf.Bound("REPO_ROOT", "{integrationWorktree}"))
	})
}

func buildFixVerification(name string, prompt func(string) wf.Prompt) wf.Child[FixVerificationInput, FixVerificationResult] {
	d := wf.New(name)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	wf.NewEnum(d, "fix-verification-disposition", fixVerificationDispositions...)
	review := wf.NewAgent[ReviewFixes, FixVerificationResult](d).Dispatch(wf.ModelTier(wf.TierStrong))
	reviewed := wf.NewTerminal[FixesReviewed](d, wf.Success)
	unverified := wf.NewTerminal[FixesUnverified](d, wf.Stopped)
	failed := review.To(unverified, "verification returned no usable receipts")
	review.Spec(prompt(stateOf(d, "ReviewFixes")),
		wf.Attempts(2, failed).OnClass(wf.Unavailable, failed).OnClass(wf.Blocked, failed),
		wf.Checkf("fix-receipts", func(out FixVerificationResult, c wf.Ctx) error {
			return checkFixVerification(out, wf.InputOf[FixVerificationInput](c))
		}).Accepts(FixVerificationResult{}).
			Refuses(FixVerificationResult{Receipts: []FixVerificationReceipt{{FixVerificationKey: FixVerificationKey{ID: "unrequested"}, Disposition: FixVerified}}},
				`unexpected or repeated receipt for finding "unrequested"`))
	review.Then(review.To(reviewed, "received a disposition for every named fix"))
	wf.Yield(reviewed, func(c wf.Ctx) FixVerificationResult { return wf.OutputOf(c, review) })
	wf.Yield(unverified, func(c wf.Ctx) FixVerificationResult {
		var out FixVerificationResult
		for _, item := range wf.InputOf[FixVerificationInput](c).Items {
			out.Receipts = append(out.Receipts, FixVerificationReceipt{
				FixVerificationKey: item.FixVerificationKey,
				Disposition:        FixUnverified,
				Evidence:           "Focused review returned no usable evidence.",
			})
		}
		return out
	})
	return wf.Typed[FixVerificationInput, FixVerificationResult](d)
}
