// Package legacy owns the wire contracts of the ordinary super-code Workflow
// driver. Each contract leaves with its JavaScript reader.
package legacy

import "github.com/alepar/super-workflow/docs/proposals/go-api/form"

type (
	resultStatus   string
	completionKind string
	evidenceKind   string
	evidenceResult string
	mergeCheck     string
	triageDecision string
)

type checkIdentity struct {
	SourceTree    form.Of[form.CommitID] `json:"sourceTree"`
	Command       string                 `json:"command" minlen:"1"`
	Configuration string                 `json:"configuration" minlen:"1"`
}

type checkEvidence struct {
	checkIdentity
	Outcome  evidenceResult `json:"outcome"`
	Location string         `json:"location" minlen:"1"`
	Kind     evidenceKind   `json:"kind"`
}

type failureAttribution struct {
	Failure       string `json:"failure" minlen:"1"`
	Command       string `json:"command" minlen:"1"`
	Configuration string `json:"configuration" minlen:"1"`
	Observed      *int   `json:"observed,omitempty" minimum:"0"`
	RunBaseline   *int   `json:"runBaseline,omitempty" minimum:"0"`
	TaskBase      *int   `json:"taskBase,omitempty" minimum:"0"`
	Verification  *int   `json:"verification,omitempty" minimum:"0"`
	IntroducedBy  string `json:"introducedBy,omitempty" minlen:"1"`
}

// CheckEvidenceView is the partial RESULT used by dispatch-text check-evidence.
type CheckEvidenceView struct {
	Evidence           []checkEvidence `json:"evidence,omitzero"`
	RequiredLiveChecks []checkIdentity `json:"requiredLiveChecks,omitzero"`
}

// ReviewResultView is the partial RESULT used by dispatch-text review. The
// review's task and commit identities come from the CLI arguments.
type ReviewResultView struct {
	CheckEvidenceView
	CompletionKind completionKind         `json:"completionKind,omitempty"`
	SourceTree     form.Of[form.CommitID] `json:"sourceTree,omitzero"`
}

// Result is the shared RESULT used by coordinator.js dispatch and the
// implementation, review, fix, and mechanical dispatch readers.
type Result struct {
	ReviewResultView
	ID                 string               `json:"id"`
	N                  *int                 `json:"n,omitempty"`
	Status             resultStatus         `json:"status"`
	Files              []string             `json:"files,omitzero"`
	Branch             string               `json:"branch,omitempty"`
	Base               string               `json:"base,omitempty"`
	BlockerBead        string               `json:"blockerBead,omitempty"`
	Finding            string               `json:"finding,omitempty"`
	Minors             []string             `json:"minors,omitzero"`
	Head               string               `json:"head,omitempty"`
	AlreadyMerged      *bool                `json:"alreadyMerged,omitempty"`
	Declined           string               `json:"declined,omitempty"`
	EvidenceOnly       string               `json:"evidenceOnly,omitempty"`
	FailureAttribution []failureAttribution `json:"failureAttribution,omitzero"`
	Stacked            *bool                `json:"stacked,omitempty"`
	Reopened           *bool                `json:"reopened,omitempty"`
	HumanAction        string               `json:"humanAction,omitempty"`
}

type mergeCleanup struct {
	Exit  int      `json:"exit"`
	Lines []string `json:"lines"`
}

// Merge is the MERGE result used by coordinator.js's integration loop.
type Merge struct {
	ID                  string        `json:"id"`
	Merged              bool          `json:"merged"`
	BlockerBead         string        `json:"blockerBead,omitempty"`
	Head                string        `json:"head,omitempty" pattern:"^[0-9a-f]{40}$"`
	MergeBase           string        `json:"mergeBase,omitempty" pattern:"^[0-9a-f]{40}$"`
	AuthRefused         string        `json:"authRefused,omitempty"`
	SeamOverlap         []string      `json:"seamOverlap,omitzero"`
	RebaseConflictFiles []string      `json:"rebaseConflictFiles,omitzero"`
	Check               mergeCheck    `json:"check,omitempty"`
	CheckOutput         string        `json:"checkOutput,omitempty"`
	MergeExit           *float64      `json:"mergeExit,omitempty"`
	MergeHead           *bool         `json:"mergeHead,omitempty"`
	Dirty               []string      `json:"dirty,omitzero"`
	DetachedHead        string        `json:"detachedHead,omitempty"`
	RemovedIdentical    []string      `json:"removedIdentical,omitzero"`
	Cleanup             *mergeCleanup `json:"cleanup,omitempty"`
	AlreadyMerged       *bool         `json:"alreadyMerged,omitempty"`
}

// Triage is the TRIAGE result used by coordinator.js handleBlocker.
type Triage struct {
	Decision triageDecision `json:"decision"`
	Detail   string         `json:"detail"`
	Cause    string         `json:"cause,omitempty"`
	WaitFor  string         `json:"waitFor,omitempty"`
}

// FinalVerdict is the FINAL_VERDICT used by coordinator.js for single,
// cluster, and seam final reviews.
type FinalVerdict struct {
	Verdict string `json:"verdict"`
	Path    string `json:"path,omitempty"`
}
