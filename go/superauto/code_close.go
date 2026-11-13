package superauto

// codeAcceptCase is StandaloneAcceptance's case value (spec D4), checked in
// order: provenance, verdict, close-eligibility. acceptEvidence and
// acceptNotClosable are the two evidence failures, kept apart so each blocked
// edge names its failed check.
type codeAcceptCase string

const (
	acceptAccepted    codeAcceptCase = "accepted"
	acceptNotReady    codeAcceptCase = "not-ready"
	acceptEvidence    codeAcceptCase = "evidence"
	acceptNotClosable codeAcceptCase = "evidence-not-close-eligible"
)

type codeAcceptance struct {
	Case codeAcceptCase `json:"case"`
	// Review is the final review after Readiness; nil before it ran.
	Review *FinalReview `json:"review,omitempty"`
}
