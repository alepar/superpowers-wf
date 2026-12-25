package superauto

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// RoastScoutItem is one scout Map item carrying static lane metadata.
type RoastScoutItem struct {
	LaneName           string    `json:"laneName"`
	LaneFocus          string    `json:"laneFocus"`
	LaneChecklist      string    `json:"laneChecklist"`
	Mode               RoastMode `json:"mode"`
	Round              int       `json:"round"`
	LateRound          bool      `json:"lateRound"`
	Target             string    `json:"target,omitempty"`
	BaseSHA            string    `json:"baseSha,omitempty"`
	HeadSHA            string    `json:"headSha,omitempty"`
	DiffExcludes       string    `json:"diffExcludes,omitempty"`
	SpecPath           string    `json:"specPath,omitempty"`
	PriorReport        string    `json:"priorReport,omitempty"`
	Goal               string    `json:"goal,omitempty"`
	NFR                string    `json:"nfr,omitempty"`
	Other              bool      `json:"other,omitempty"`
	DeltaMode          bool      `json:"deltaMode,omitempty"`
	PriorFindings      string    `json:"priorFindings,omitempty"`
	Prebundle          string    `json:"prebundle,omitempty"`
	PrebundleTruncated bool      `json:"prebundleTruncated,omitempty"`
	OmittedFiles       string    `json:"omittedFiles,omitempty"`
	// Research (design mode, design-research arms only).
	ResearchMode        string `json:"researchMode,omitempty"`
	ResearchDossierPath string `json:"researchDossierPath,omitempty"`
	ResearchIndex       string `json:"researchIndex,omitempty"`
}

func scoutItemKey(it RoastScoutItem) string {
	if it.Other {
		return it.LaneName + "@other"
	}
	return it.LaneName
}

type RoastScoutKind string

type RoastScoutFinding struct {
	Claim              string                   `json:"claim" maxlen:"2500" description:"The specific problem in one sentence, scoped to what evidence supports."`
	Location           string                   `json:"location" maxlen:"2300" description:"Where the finding is (file:line in PR mode; section/quote or absent in design mode)."`
	Paths              []form.Of[form.RepoPath] `json:"paths,omitempty" description:"Repository-relative path of every file the finding is about."`
	Lines              []FindingLines           `json:"lines,omitempty" description:"1-based inclusive line ranges cited in those files."`
	Category           string                   `json:"category" maxlen:"1000" description:"The lane or lens name for this scout dispatch."`
	External           bool                     `json:"external" description:"True if the claim depends on an external fact a judge must research."`
	Evidence           string                   `json:"evidence" maxlen:"8100" description:"The diff/file/spec quote or reasoning chain backing the claim."`
	Kind               RoastScoutKind           `json:"kind,omitempty" maxlen:"1000" description:"ISSUE for PR mode; GAP or UNVERIFIED-ASSUMPTION in design mode."`
	Spike              string                   `json:"spike,omitempty" maxlen:"2000" description:"Optional Question / Cheapest test / Kill criteria."`
	PreviouslyRejected bool                     `json:"previouslyRejected,omitempty" description:"True if the prior report rejected the same lead."`
}

type RoastScoutAnswer struct {
	Findings []RoastScoutFinding `json:"findings" description:"Raw findings raised by this scout lane (empty array when none)."`
}

type RoastScoutResult struct {
	Lane     string              `json:"lane,omitempty"`
	Findings []RoastScoutFinding `json:"findings"`
	Family   string              `json:"family,omitempty"`
}

type RoastRawFinding struct {
	ID int `json:"id"`
	RoastScoutFinding
	Family string `json:"family,omitempty"`
}

// RoastDedupeFinding is the compact projection sent to RoastDedupe so dedupe
// does not pay to ingest multi-kilobyte evidence/spike blobs per finding.
type RoastDedupeFinding struct {
	ID                 int            `json:"id"`
	Location           string         `json:"location"`
	Claim              string         `json:"claim"`
	Category           string         `json:"category"`
	Kind               RoastScoutKind `json:"kind,omitempty"`
	External           bool           `json:"external,omitempty"`
	Family             string         `json:"family,omitempty"`
	PreviouslyRejected bool           `json:"previouslyRejected,omitempty"`
}

func compactDedupeFindings(pool []RoastRawFinding) []RoastDedupeFinding {
	out := make([]RoastDedupeFinding, len(pool))
	for i, f := range pool {
		out[i] = RoastDedupeFinding{
			ID:                 f.ID,
			Location:           f.Location,
			Claim:              f.Claim,
			Category:           f.Category,
			Kind:               f.Kind,
			External:           f.External,
			Family:             f.Family,
			PreviouslyRejected: f.PreviouslyRejected,
		}
	}
	return out
}

type RoastDedupeGroup struct {
	IDs               []int         `json:"ids" description:"Raw integer finding IDs belonging to this group (at least one)."`
	SuggestedSeverity RoastSeverity `json:"suggestedSeverity" maxlen:"1000" description:"Suggested severity used to route verification depth."`
	Rank              int           `json:"rank" description:"Importance rank, 1 = most important."`
	MergedClaim       string        `json:"mergedClaim,omitempty" maxlen:"1300" description:"Optional one-sentence shared root claim."`
	LedgerID          *string       `json:"ledgerId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000" description:"Optional prior ledger candidate ID when this group matches a prior candidate."`
}

type RoastDedupeDrop struct {
	ID       *int    `json:"id" description:"Raw integer finding ID excluded by the late-round bar."`
	Reason   string  `json:"reason" maxlen:"1000" description:"Concrete reason the finding falls below the late-round bar."`
	LedgerID *string `json:"ledgerId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000" description:"Optional prior ledger candidate ID."`
}

type RoastDedupeGroups struct {
	Groups  []RoastDedupeGroup `json:"groups" description:"One entry per distinct retained finding."`
	Dropped []RoastDedupeDrop  `json:"dropped,omitempty" description:"Raw finding IDs excluded by the late-round materiality policy."`
	Notes   string             `json:"notes,omitempty" maxlen:"4100" description:"Optional free prose."`
}

type RoastLedgerCandidate struct {
	ID     string `json:"id"`
	Anchor string `json:"anchor"`
	Claim  string `json:"claim"`
}

type RoastFinding struct {
	ID       string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	LedgerID string `json:"ledgerId,omitempty"`
	RoastScoutFinding
	Lanes             []string `json:"lanes"`
	SuggestedSeverity string   `json:"suggestedSeverity,omitempty"`
	Families          []string `json:"families,omitempty"`
}

type RoastBlindFinding struct {
	ID       string   `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Claim    string   `json:"claim"`
	Location string   `json:"location"`
	Category string   `json:"category"`
	External bool     `json:"external"`
	Evidence string   `json:"evidence"`
	Kind     string   `json:"kind,omitempty"`
	Spike    string   `json:"spike,omitempty"`
	Families []string `json:"families,omitempty"`
}

func (f RoastFinding) blind() RoastBlindFinding {
	return RoastBlindFinding{
		ID: f.ID, Claim: f.Claim, Location: f.Location, Category: f.Category,
		External: f.External, Evidence: f.Evidence, Kind: string(f.Kind), Spike: f.Spike, Families: f.Families,
	}
}

type RoastSeatVerdict string

type RoastSeatAnswer struct {
	Verdict     RoastSeatVerdict `json:"verdict" maxlen:"1000" description:"CONFIRM, REJECT, or UNVERIFIED."`
	Severity    RoastSeverity    `json:"severity" maxlen:"1000" description:"Severity for CONFIRM; FYI for REJECT or UNVERIFIED."`
	Evidence    string           `json:"evidence" maxlen:"3500" description:"Summary of the deciding evidence and citations."`
	PreExisting bool             `json:"preExisting,omitempty" description:"True in PR mode when the defect already existed on the base branch."`
	Obligation  *Obligation      `json:"obligation,omitempty" description:"Optional obligation evidence."`
	Repro       *FindingRepro    `json:"repro,omitempty" description:"Optional (PR mode, CONFIRM only): self-contained executable reproduction command (and optional transient test file) you actually ran that failed on the reviewed commit and will exit 0 once fixed."`
	Research    *ResearchFinding `json:"research,omitempty" description:"Optional (design research runs only): the external fact or counter-spike you verified, as a research finding."`
}

type RoastSeatVote struct {
	Seat string `json:"seat"`
	RoastSeatAnswer
	Doc wf.Ref[string] `json:"doc"`
}

type RoastExploreOut struct {
	Loaded    bool     `json:"loaded" description:"True once the shared review context has been read."`
	FilesRead []string `json:"filesRead,omitempty" maxlen:"500" description:"Repository-relative paths read during exploration."`
}

type RoastSeatFindingPayload struct {
	Name       string            `json:"name"`
	Round      int               `json:"round"`
	Mode       RoastMode         `json:"mode"`
	Finding    RoastBlindFinding `json:"finding"`
	PriorVotes []RoastSeatVote   `json:"priorVotes,omitempty"`
}

type RoastSeat struct {
	Name       string            `json:"name"`
	Round      int               `json:"round"`
	Mode       RoastMode         `json:"mode"`
	InputsText string            `json:"inputsText"`
	Goal       string            `json:"goal,omitempty"`
	NFR        string            `json:"nfr,omitempty"`
	Finding    RoastBlindFinding `json:"finding"`
	PriorVotes []RoastSeatVote   `json:"priorVotes,omitempty"`
	// Research (design mode, design-research arms only).
	ResearchMode        string `json:"researchMode,omitempty"`
	ResearchDossierPath string `json:"researchDossierPath,omitempty"`
	ResearchIndex       string `json:"researchIndex,omitempty"`
	SpikeAllowed        bool   `json:"spikeAllowed,omitempty"`
}

type RoastPanelVerdict struct {
	Finding          string          `json:"finding"`
	Confirmed        bool            `json:"confirmed"`
	NotVerified      bool            `json:"notVerified"`
	LostSeat         bool            `json:"lostSeat,omitempty"`
	Severity         string          `json:"severity,omitempty"`
	Votes            []RoastSeatVote `json:"votes"`
	ApprovedLedgerID string          `json:"approvedLedgerId,omitempty"`
}

type RoastIdentityPair struct {
	Key     string               `json:"key"`
	Round   int                  `json:"round"`
	Mode    RoastMode            `json:"mode"`
	Current RoastBlindFinding    `json:"current"`
	Prior   RoastLedgerCandidate `json:"prior"`
}

type RoastIdentityAnswer string

const (
	sameDefectYes       RoastIdentityAnswer = "yes"
	sameDefectNo        RoastIdentityAnswer = "no"
	sameDefectUncertain RoastIdentityAnswer = "uncertain"
)

type RoastIdentityVote struct {
	SameDefect RoastIdentityAnswer `json:"sameDefect" maxlen:"1000" description:"yes, no, or uncertain."`
}

// RoastPlan preserves eval.py's RoastPreFlight contract: mode and capturedHead.
type RoastPlan struct {
	Mode              RoastMode        `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
	Round             int              `json:"round"`
	LateRound         bool             `json:"lateRound"`
	SkipExplore       bool             `json:"skipExplore,omitempty"`
	SkipJudging       bool             `json:"skipJudging,omitempty"`
	Cap               int              `json:"cap"`
	SingleJudge       bool             `json:"singleJudge,omitempty"`
	SingleScout       bool             `json:"singleScout,omitempty"`
	RegressionOnly    bool             `json:"regressionOnly,omitempty"`
	ScoutsBoth        bool             `json:"scoutsBoth,omitempty"`
	MinSeverity       string           `json:"minSeverity,omitempty"`
	Goal              string           `json:"goal,omitempty"`
	NFR               string           `json:"nfr,omitempty"`
	PriorReport       string           `json:"priorReport,omitempty"`
	PriorFindingLanes []string         `json:"priorFindingLanes,omitempty"`
	TestAuditSummary  string           `json:"testAuditSummary,omitempty"`
	CapturedBase      string           `json:"capturedBase,omitempty"`
	CapturedHead      string           `json:"capturedHead,omitempty"`
	Target            string           `json:"target,omitempty"`
	SpecPath          string           `json:"specPath,omitempty"`
	Workdir           string           `json:"workdir,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$|^$"`
	DeltaMode         bool             `json:"deltaMode,omitempty"`
	ReviewBase        string           `json:"reviewBase,omitempty" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$|^$"`
	PriorFindings     string           `json:"priorFindings,omitempty"`
	PriorFindingPaths []string         `json:"priorFindingPaths,omitempty"`
	BundleReqJSON     string           `json:"bundleReqJson"`
	InputsText        string           `json:"inputsText"`
	DiffExcludes      string           `json:"diffExcludes"`
	Lanes             []RoastScoutItem `json:"lanes"`
	ReportPath        string           `json:"reportPath"`
	// Research (design mode, design-research arms only).
	ResearchMode        string `json:"researchMode,omitempty"`
	ResearchDossierPath string `json:"researchDossierPath,omitempty"`
	ResearchIndex       string `json:"researchIndex,omitempty"`
	SpikeCap            int    `json:"spikeCap,omitempty"`
}

type PanelGraphMeta struct {
	Mode             RoastMode                       `json:"mode"`
	Round            int                             `json:"round"`
	SingleJudge      bool                            `json:"singleJudge,omitempty"`
	SeatTemplate     string                          `json:"seatTemplate,omitempty"`
	InputsText       string                          `json:"inputsText"`
	Goal             string                          `json:"goal,omitempty"`
	NFR              string                          `json:"nfr,omitempty"`
	Items            map[string]RoastFinding         `json:"items"`
	LedgerCandidates map[string]RoastLedgerCandidate `json:"ledgerCandidates,omitempty"`
	// Research (design mode, design-research arms only).
	ResearchMode        string `json:"researchMode,omitempty"`
	ResearchDossierPath string `json:"researchDossierPath,omitempty"`
	ResearchIndex       string `json:"researchIndex,omitempty"`
}

func checkScoutFindings(fs []RoastScoutFinding) error {
	if fs == nil {
		return fmt.Errorf("findings is required (use [] for none)")
	}
	for i, f := range fs {
		switch {
		case strings.TrimSpace(f.Claim) == "":
			return fmt.Errorf("finding %d has no claim", i)
		case strings.TrimSpace(f.Location) == "":
			return fmt.Errorf("finding %d has no location", i)
		case strings.TrimSpace(f.Evidence) == "":
			return fmt.Errorf("finding %d has no evidence", i)
		}
	}
	return nil
}

func checkSeatVote(v RoastSeatAnswer) error {
	switch {
	case !slices.Contains(roastVerdicts, string(v.Verdict)):
		return fmt.Errorf("verdict %q is not one of %v", v.Verdict, roastVerdicts)
	case !slices.Contains(roastSeverities, string(v.Severity)):
		return fmt.Errorf("severity %q is not one of %v", v.Severity, roastSeverities)
	case strings.TrimSpace(v.Evidence) == "":
		return fmt.Errorf("vote has no evidence")
	}
	if v.Repro != nil {
		if strings.TrimSpace(v.Repro.Command) == "" {
			return fmt.Errorf("repro.command is required when repro is set")
		}
		if v.Verdict == "CONFIRM" {
			if v.Repro.ObservedExit == 0 {
				return fmt.Errorf("repro.observedExit must be non-zero for CONFIRM")
			}
			if strings.TrimSpace(v.Repro.ObservedOutput) == "" {
				return fmt.Errorf("repro.observedOutput is required for CONFIRM")
			}
		}
		if tp := strings.TrimSpace(v.Repro.TestPath); tp != "" {
			if _, err := form.Parse[form.RepoPath](tp); err != nil {
				return fmt.Errorf("repro.testPath invalid: %w", err)
			}
			if strings.TrimSpace(v.Repro.TestCode) == "" {
				return fmt.Errorf("repro.testCode is required when repro.testPath is set")
			}
		}
	}
	return nil
}

func checkRoastReport(r RoastReportResult) error {
	var validVerdicts = append(slices.Clone(roastSeverities), "clean")
	switch {
	case !slices.Contains(validVerdicts, string(r.Verdict)):
		return fmt.Errorf("verdict %q is not one of %v", r.Verdict, validVerdicts)
	case r.Qualifiers == nil:
		return fmt.Errorf("qualifiers is required (use [] for none)")
	case r.Confirmed == nil:
		return fmt.Errorf("confirmed is required (use [] for none)")
	case r.Rejected == nil:
		return fmt.Errorf("rejected is required (use [] for none)")
	case r.Nits == nil:
		return fmt.Errorf("nits is required (use [] for none)")
	case r.Escalations == nil:
		return fmt.Errorf("escalations is required (use [] for none)")
	case strings.TrimSpace(r.SeatAgreement) == "":
		return fmt.Errorf("seatAgreement is required")
	}
	return nil
}

func scoutChild(name string, forkUpstream wf.State) wf.Child[RoastScoutItem, RoastScoutResult] {
	type (
		RoastScoutFamily   struct{}
		RoastScoutRun      struct{}
		RoastScoutRunOther struct{}
		RoastScoutDone     struct{}
		RoastScoutDead     struct{}
	)
	d := wf.New(name)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	enum := wf.NewEnum(d, "roast-scout-kind", append(slices.Clone(roastKinds), "")...)
	_ = enum

	pick := wf.NewCompute[RoastScoutFamily](d, func(c wf.Ctx) (RoastScoutItem, error) {
		return wf.InputOf[RoastScoutItem](c), nil
	})
	runOpts := []wf.DispatchOption{wf.ModelTier(wf.TierStrong), wf.NoMCP()}
	if forkUpstream != nil {
		runOpts = append(runOpts, wf.ForkFrom(forkUpstream))
	}
	run := wf.NewAgent[RoastScoutRun, RoastScoutAnswer](d).Dispatch(runOpts...).Labels("scout")
	other := wf.NewAgent[RoastScoutRunOther, RoastScoutAnswer](d).Dispatch(wf.OnFamily(wf.FamilyOther), wf.ModelTier(wf.TierStrong), wf.NoMCP()).Labels("scout")
	done := wf.NewTerminal[RoastScoutDone](d, wf.Success)
	dead := wf.NewTerminal[RoastScoutDead](d, wf.Stopped)

	home := pick.To(run, "home family")
	away := pick.To(other, "other family")
	pick.Route(func(it RoastScoutItem, _ wf.Ctx) wf.Edge[RoastScoutFamily] {
		if it.Other {
			return away
		}
		return home
	}, home, away)

	findingsCheck := wf.Checkf("findings-schema", func(r RoastScoutAnswer, _ wf.Ctx) error {
		return checkScoutFindings(r.Findings)
	}).
		Accepts(RoastScoutAnswer{Findings: []RoastScoutFinding{{Claim: "missing guard", Location: "worker.go:12", Evidence: "nil reaches dereference"}}}).
		Refuses(RoastScoutAnswer{}, "findings is required (use [] for none)")

	makePrompt := func(state string) wf.Prompt {
		return tieredPromptTemplateFor(
			stateOf(d, state)+"-{mode}-{round}-{laneName}",
			func(it RoastScoutItem) string { return string(it.Mode) },
			SkillPrompt("super-roast/scout-prompt.tmpl.md"),
			[]string{string(ModePR), string(ModeDesign)},
			wf.Label("LANE_NAME", wf.OutField(pick, "laneName")),
			wf.Untrusted("LANE_FOCUS", wf.OutField(pick, "laneFocus")),
			wf.Untrusted("LANE_CHECKLIST", wf.OutField(pick, "laneChecklist")),
			wf.As("ROUND", wf.OutField(pick, "round")),
			wf.As("LATE_ROUND", wf.OutField(pick, "lateRound")),
			wf.OptionalInput(wf.Untrusted("TARGET", wf.OutField(pick, "target"))),
			wf.OptionalInput(wf.Untrusted("BASE_SHA", wf.OutField(pick, "baseSha"))),
			wf.OptionalInput(wf.Untrusted("HEAD_SHA", wf.OutField(pick, "headSha"))),
			wf.OptionalInput(wf.Untrusted("DIFF_EXCLUDES", wf.OutField(pick, "diffExcludes"))),
			wf.OptionalInput(wf.Untrusted("SPEC_PATH", wf.OutField(pick, "specPath"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_REPORT", wf.OutField(pick, "priorReport"))),
			wf.OptionalInput(wf.Untrusted("GOAL", wf.OutField(pick, "goal"))),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(pick, "nfr"))),
			wf.OptionalInput(wf.Label("RESEARCH_MODE", wf.OutField(pick, "researchMode"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_DOSSIER_PATH", wf.OutField(pick, "researchDossierPath"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_INDEX", wf.OutField(pick, "researchIndex"))),
			wf.OptionalInput(wf.As("DELTA_MODE", wf.OutField(pick, "deltaMode"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_FINDINGS", wf.OutField(pick, "priorFindings"))),
			wf.OptionalInput(wf.Untrusted("PREBUNDLE", wf.OutField(pick, "prebundle"))),
			wf.OptionalInput(wf.As("PREBUNDLE_TRUNCATED", wf.OutField(pick, "prebundleTruncated"))),
			wf.OptionalInput(wf.Untrusted("OMITTED_FILES", wf.OutField(pick, "omittedFiles"))),
			wf.Forked(),
		)
	}

	run.Spec(makePrompt("RoastScoutRun"),
		wf.Attempts(1, run.To(dead, "scout dead: lane lost")).
			OnClass(wf.Blocked, run.To(dead, "scout blocked: lane lost")),
		findingsCheck,
	)
	other.Spec(makePrompt("RoastScoutRunOther"),
		wf.Attempts(1, other.To(dead, "other-family scout dead: lane lost")).
			OnClass(wf.Blocked, other.To(dead, "other-family scout blocked: lane lost")).
			OnClass(wf.Unavailable, other.To(dead, "other-family unavailable: lane lost")).
			GraphRecovery(),
		findingsCheck,
	)

	run.ThenTo(done, "findings returned")
	other.ThenTo(done, "other-family findings returned")

	wf.Yield(done, func(c wf.Ctx) RoastScoutResult {
		in := wf.InputOf[RoastScoutItem](c)
		ans := wf.OutputOf(c, run)
		fam := wf.HarnessOf(c, run)
		if in.Other {
			ans = wf.OutputOf(c, other)
			fam = wf.HarnessOf(c, other)
		}
		return RoastScoutResult{Lane: in.LaneName, Findings: ans.Findings, Family: fam}
	})
	wf.Yield(dead, func(c wf.Ctx) RoastScoutResult {
		return RoastScoutResult{Lane: wf.InputOf[RoastScoutItem](c).LaneName}
	})
	return wf.Typed[RoastScoutItem, RoastScoutResult](d)
}

// seatChild is the SpawnGraph template "judge-seat" (or "judge-seat-pr" without
// ForkFrom in PR mode, where localized 1-2 file repros otherwise pay extra
// cache-read rent on RoastExplore's broad repo prefix).
// CRITICAL: ALL valid votes (CONFIRM, REJECT, UNVERIFIED) end at wf.Success
// terminals so SpawnGraph marks them GraphNodeCompleted! Only exhausted/blocked
// RoastSeatDead uses wf.Stopped.
func seatChild(name string, forkUpstream wf.State) *wf.Def {
	type (
		RoastSeatPrep       struct{}
		RoastSeatPayload    struct{}
		RoastSeatJudge      struct{}
		RoastSeatConfirmed  struct{}
		RoastSeatRefuted    struct{}
		RoastSeatUnverified struct{}
		RoastSeatDead       struct{}
	)
	d := wf.New(name)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	wf.NewEnum(d, "roast-seat-verdict", RoastSeatVerdict("CONFIRM"), RoastSeatVerdict("REJECT"), RoastSeatVerdict("UNVERIFIED"))
	wf.NewEnum(d, "roast-severity", SeverityBlocking, SeverityShouldFix, SeverityNit, SeverityFYI)

	prep := wf.NewCompute[RoastSeatPrep](d, func(c wf.Ctx) (RoastSeat, error) {
		return wf.InputOf[RoastSeat](c), nil
	})
	payload := wf.NewCompute[RoastSeatPayload](d, func(c wf.Ctx) (RoastSeatFindingPayload, error) {
		in := wf.ComputedOf(c, prep)
		return RoastSeatFindingPayload{
			Name:       in.Name,
			Round:      in.Round,
			Mode:       in.Mode,
			Finding:    in.Finding,
			PriorVotes: in.PriorVotes,
		}, nil
	})
	judgeOpts := []wf.DispatchOption{wf.ModelTier(wf.TierStandard), wf.NoMCP()}
	if forkUpstream != nil {
		judgeOpts = append(judgeOpts, wf.ForkFrom(forkUpstream))
	}
	judge := wf.NewAgent[RoastSeatJudge, RoastSeatAnswer](d).Dispatch(judgeOpts...).Labels("judge")
	voteDoc := wf.NewArtifact[string](judge, "vote.md")
	confirmed := wf.NewTerminal[RoastSeatConfirmed](d, wf.Success)
	refuted := wf.NewTerminal[RoastSeatRefuted](d, wf.Success)
	unverified := wf.NewTerminal[RoastSeatUnverified](d, wf.Success)
	dead := wf.NewTerminal[RoastSeatDead](d, wf.Stopped)

	prep.ThenTo(payload, "seat prepared")
	payload.ThenTo(judge, "finding payload ready")
	toConfirmed := judge.To(confirmed, "confirm")
	toRefuted := judge.To(refuted, "refute")
	toUnverified := judge.To(unverified, "unverified")

	judge.Spec(
		tieredPromptTemplateFor(
			stateOf(d, "RoastSeatJudge")+"-{mode}-{round}-{finding.id}-{name}",
			func(s RoastSeat) string { return string(s.Mode) + "-" + s.Name },
			SkillPrompt("super-roast/judge-seat-prompts.tmpl.md"),
			[]string{"pr-ground", "pr-reproduce", "pr-reproduce-or-ground", "pr-refute", "design-ground", "design-reproduce", "design-refute"},
			wf.As("FINDING_JSON", wf.Out(payload)),
			wf.Untrusted("INPUTS", wf.OutField(prep, "inputsText")),
			wf.OptionalInput(wf.Untrusted("GOAL", wf.OutField(prep, "goal"))),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(prep, "nfr"))),
			wf.OptionalInput(wf.Label("RESEARCH_MODE", wf.OutField(prep, "researchMode"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_DOSSIER_PATH", wf.OutField(prep, "researchDossierPath"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_INDEX", wf.OutField(prep, "researchIndex"))),
			wf.OptionalInput(wf.As("SPIKE_ALLOWED", wf.OutField(prep, "spikeAllowed"))),
			wf.Forked(),
		),
		wf.Attempts(2, judge.To(dead, "seat dead twice: judge lost")).
			OnClass(wf.Blocked, judge.To(dead, "seat blocked: judge lost")),
		wf.Checkf("vote-schema", func(v RoastSeatAnswer, c wf.Ctx) error {
			if err := checkSeatVote(v); err != nil {
				return err
			}
			if v.Research == nil {
				return nil
			}
			var seat RoastSeat
			if c != nil {
				seat = wf.ComputedOf(c, prep)
			}
			return checkSeatResearch(*v.Research, seat)
		}).
			Accepts(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking, Evidence: "nil dereference"}).
			Refuses(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking}, "vote has no evidence"),
	)

	judge.Route(func(v RoastSeatAnswer, _ wf.Ctx) wf.Edge[RoastSeatJudge] {
		switch v.Verdict {
		case "CONFIRM":
			return toConfirmed
		case "UNVERIFIED":
			return toUnverified
		default:
			return toRefuted
		}
	}, toConfirmed, toRefuted, toUnverified)

	yieldVote := func(c wf.Ctx) RoastSeatVote {
		return RoastSeatVote{
			Seat:            wf.InputOf[RoastSeat](c).Name,
			RoastSeatAnswer: wf.OutputOf(c, judge),
			Doc:             wf.RefOf(c, voteDoc),
		}
	}
	wf.Yield(confirmed, yieldVote)
	wf.Yield(refuted, yieldVote)
	wf.Yield(unverified, yieldVote)
	wf.Yield(dead, func(c wf.Ctx) RoastSeatVote {
		return RoastSeatVote{Seat: wf.InputOf[RoastSeat](c).Name}
	})
	return wf.Typed[RoastSeat, RoastSeatVote](d).Def()
}

func identityChild() *wf.Def {
	type (
		RoastIdentityJudge   struct{}
		RoastIdentitySettled struct{}
		RoastIdentityLost    struct{}
	)
	d := wf.New("super-roast-identity")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	wf.NewEnum(d, "roast-identity-answer", sameDefectYes, sameDefectNo, sameDefectUncertain)

	judge := wf.NewAgent[RoastIdentityJudge, RoastIdentityVote](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.NoMCP()).Labels("judge")
	settled := wf.NewTerminal[RoastIdentitySettled](d, wf.Success)
	lost := wf.NewTerminal[RoastIdentityLost](d, wf.Stopped)

	judge.Spec(
		tieredPromptTemplate(
			stateOf(d, "RoastIdentityJudge")+"-{mode}-{round}-{key}",
			SkillPrompt("super-roast/identity-judge-prompt.tmpl.md"),
			wf.As("IDENTITY_JSON", wf.ChildInput()),
		),
		wf.Attempts(1, judge.To(lost, "identity judge lost")).
			OnClass(wf.Blocked, judge.To(lost, "identity judge blocked")),
		wf.Checkf("identity-vote", func(v RoastIdentityVote, _ wf.Ctx) error {
			switch v.SameDefect {
			case sameDefectYes, sameDefectNo, sameDefectUncertain:
				return nil
			default:
				return fmt.Errorf("sameDefect must be yes, no, or uncertain")
			}
		}).
			Accepts(RoastIdentityVote{SameDefect: sameDefectYes}).
			Refuses(RoastIdentityVote{}, "sameDefect must be yes, no, or uncertain"),
	)
	judge.ThenTo(settled, "identity vote returned")
	wf.Yield(settled, func(c wf.Ctx) RoastIdentityVote { return wf.OutputOf(c, judge) })
	wf.Yield(lost, func(wf.Ctx) RoastIdentityVote { return RoastIdentityVote{SameDefect: sameDefectUncertain} })
	return wf.Typed[RoastIdentityPair, RoastIdentityVote](d).Def()
}

func isPanelNodeSettled(st wf.GraphNodeStatus) bool {
	return st == wf.GraphNodeCompleted || st == wf.GraphNodeFailed || st == wf.GraphNodeDropped || st == wf.GraphNodeCancelled
}

func panelFindingIDFromNode(nodeID string) (fid string, ok bool) {
	for _, suf := range []string{"-reproduce-or-ground", "-ground", "-reproduce", "-refute", "-identity"} {
		if base, cut := strings.CutSuffix(nodeID, suf); cut && base != "" {
			return base, true
		}
	}
	return "", false
}

func completedSeatVote(v wf.GraphNodeView) (RoastSeatVote, bool) {
	if v.Status != wf.GraphNodeCompleted || len(v.Result) == 0 {
		return RoastSeatVote{}, false
	}
	var sv RoastSeatVote
	if err := json.Unmarshal(v.Result, &sv); err != nil {
		return RoastSeatVote{}, false
	}
	return sv, true
}

func singleJudgeSeat(mode RoastMode) string {
	if mode == ModeDesign {
		return "ground"
	}
	return "reproduce-or-ground"
}

func judgeSeatTemplate(mode RoastMode) string {
	if mode == ModePR {
		return "judge-seat-pr"
	}
	return "judge-seat"
}

// onPanelNodeSettled is the pure OnNodeSettled hook for PerFindingPanels.
//   - When meta.SingleJudge is true, waits for the single initial seat
//     (ground for design, reproduce for PR), never spawns refute, computes
//     verdict with quorum 1, and emits F{i}-identity if eligible.
//   - Otherwise (3-judge panel): when both initial seats (ground, reproduce)
//     settle and disagree (or one failed), emits F{i}-refute ("judge-seat", TierStrong)
//     with edges ONLY from GraphNodeCompleted seat(s).
//   - Once panel is decided (agreement or refute settled), if LedgerCandidates[fid] exists
//     and identityEligibleVerdict(v) holds, immediately emits F{i}-identity ("identity-judge",
//     TierStandard) with edges ONLY from GraphNodeCompleted seat(s) — zero global barrier.
func onPanelNodeSettled(snap wf.GraphSnapshot, settled wf.SettledNode) (wf.GraphDelta, error) {
	fid, ok := panelFindingIDFromNode(settled.ID)
	if !ok {
		return wf.GraphDelta{}, nil
	}
	if strings.HasSuffix(settled.ID, "-identity") {
		return wf.GraphDelta{}, nil
	}
	var meta PanelGraphMeta
	if len(snap.Meta) > 0 {
		if err := json.Unmarshal(snap.Meta, &meta); err != nil {
			return wf.GraphDelta{}, fmt.Errorf("panel meta: %w", err)
		}
	}
	finding, hasFinding := meta.Items[fid]
	if !hasFinding {
		return wf.GraphDelta{}, nil
	}

	_, hasID := snap.Nodes[fid+"-identity"]
	if meta.SingleJudge {
		seatView, hasS := snap.Nodes[fid+"-"+singleJudgeSeat(meta.Mode)]
		if !hasS || !isPanelNodeSettled(seatView.Status) || hasID {
			return wf.GraphDelta{}, nil
		}
		sv, ok := completedSeatVote(seatView)
		if !ok {
			return wf.GraphDelta{}, nil
		}
		verdict := roastPanelVerdict(fid, []RoastSeatVote{sv}, 1)
		if cand, ok := meta.LedgerCandidates[fid]; ok && identityEligibleVerdict(verdict) {
			return emitIdentityDelta(fid, meta, finding, cand, []string{seatView.ID}), nil
		}
		return wf.GraphDelta{}, nil
	}

	gView, hasG := snap.Nodes[fid+"-ground"]
	rView, hasR := snap.Nodes[fid+"-reproduce"]
	if !hasG || !hasR || !isPanelNodeSettled(gView.Status) || !isPanelNodeSettled(rView.Status) {
		return wf.GraphDelta{}, nil
	}

	var completedInitialIDs []string
	var initialVotes []RoastSeatVote
	if sv, ok := completedSeatVote(gView); ok {
		completedInitialIDs = append(completedInitialIDs, gView.ID)
		initialVotes = append(initialVotes, sv)
	}
	if sv, ok := completedSeatVote(rView); ok {
		completedInitialIDs = append(completedInitialIDs, rView.ID)
		initialVotes = append(initialVotes, sv)
	}

	refView, hasRef := snap.Nodes[fid+"-refute"]

	if !hasRef {
		// Both initial seats settled.
		if len(completedInitialIDs) == 0 {
			// Both failed/blocked; panel is absent, cannot spawn refute or identity.
			return wf.GraphDelta{}, nil
		}
		if len(initialVotes) == 2 && roastVotesAgree(initialVotes) {
			verdict := roastPanelVerdict(fid, initialVotes, 2)
			if cand, ok := meta.LedgerCandidates[fid]; ok && identityEligibleVerdict(verdict) && !hasID {
				return emitIdentityDelta(fid, meta, finding, cand, completedInitialIDs), nil
			}
			return wf.GraphDelta{}, nil
		}
		// Disagreement or single completed seat: spawn TierStrong refute with edges ONLY from completed seats.
		seatTmpl := meta.SeatTemplate
		if seatTmpl == "" {
			seatTmpl = judgeSeatTemplate(meta.Mode)
		}
		refID := fid + "-refute"
		delta := wf.GraphDelta{
			Nodes: []wf.NodeSpec{{
				ID:       refID,
				Template: seatTmpl,
				Tier:     wf.TierStrong,
				Input: RoastSeat{
					Name:       "refute",
					Round:      meta.Round,
					Mode:       meta.Mode,
					InputsText: meta.InputsText,
					Goal:       meta.Goal,
					NFR:        meta.NFR,
					Finding:    finding.blind(),
					PriorVotes: initialVotes,

					ResearchMode:        meta.ResearchMode,
					ResearchDossierPath: meta.ResearchDossierPath,
					ResearchIndex:       meta.ResearchIndex,
				},
			}},
		}
		for _, afterID := range completedInitialIDs {
			delta.Edges = append(delta.Edges, wf.EdgeSpec{After: afterID, Node: refID})
		}
		return delta, nil
	}

	// Refute exists; wait for it to settle before deciding identity.
	if !isPanelNodeSettled(refView.Status) || hasID {
		return wf.GraphDelta{}, nil
	}
	allVotes := slices.Clone(initialVotes)
	completedIDs := slices.Clone(completedInitialIDs)
	if sv, ok := completedSeatVote(refView); ok {
		allVotes = append(allVotes, sv)
		completedIDs = append(completedIDs, refView.ID)
	}
	if len(completedIDs) == 0 {
		return wf.GraphDelta{}, nil
	}
	verdict := roastPanelVerdict(fid, allVotes, 2)
	if cand, ok := meta.LedgerCandidates[fid]; ok && identityEligibleVerdict(verdict) {
		return emitIdentityDelta(fid, meta, finding, cand, completedIDs), nil
	}
	return wf.GraphDelta{}, nil
}

func emitIdentityDelta(fid string, meta PanelGraphMeta, finding RoastFinding, cand RoastLedgerCandidate, completedEdges []string) wf.GraphDelta {
	idNode := fid + "-identity"
	delta := wf.GraphDelta{
		Nodes: []wf.NodeSpec{{
			ID:       idNode,
			Template: "identity-judge",
			Tier:     wf.TierStandard,
			Input: RoastIdentityPair{
				Key:     fid,
				Round:   meta.Round,
				Mode:    meta.Mode,
				Current: finding.blind(),
				Prior:   cand,
			},
		}},
	}
	for _, afterID := range completedEdges {
		delta.Edges = append(delta.Edges, wf.EdgeSpec{After: afterID, Node: idNode})
	}
	return delta
}

type (
	panelCollectOut struct {
		Verdicts      []RoastPanelVerdict     `json:"verdicts"`
		Unjudged      []RoastFinding          `json:"unjudged"`
		Overflowed    []RoastFinding          `json:"overflowed"`
		PanelGaps     []string                `json:"panelGaps,omitempty"`
		SeatAgreement string                  `json:"seatAgreement"`
		PacketsJSON   string                  `json:"packetsJson"`
		CoverageJSON  string                  `json:"coverageJson"`
		CoverageLine  string                  `json:"coverageLine"`
		Independence  string                  `json:"independence"`
		Mode          string                  `json:"mode"`
		Round         int                     `json:"round"`
		Iteration     string                  `json:"iteration"`
		Profile       string                  `json:"profile"`
		Inputs        string                  `json:"inputs"`
		NFR           string                  `json:"nfr,omitempty"`
		PriorReport   string                  `json:"priorReport"`
		PunchListed   string                  `json:"punchListed"`
		Unlanded      string                  `json:"unlanded"`
		ItemsByID     map[string]RoastFinding `json:"itemsById"`
	}
	dedupePrepared struct {
		Pool        []RoastRawFinding      `json:"pool"`
		Candidates  []RoastLedgerCandidate `json:"candidates,omitempty"`
		Mode        string                 `json:"mode"`
		SkipJudging bool                   `json:"skipJudging,omitempty"`
		PriorPath   string                 `json:"priorPath,omitempty"`
		AmendScope  string                 `json:"amendScope,omitempty"`
		PriorReport string                 `json:"priorReport,omitempty"`
		NFR         string                 `json:"nfr,omitempty"`
	}
	dedupedOut struct {
		Items      []RoastFinding `json:"items"`
		Judged     []RoastFinding `json:"judged"`
		Unjudged   []RoastFinding `json:"unjudged"`
		Overflowed []RoastFinding `json:"overflowed"`
	}
	quickReportOut struct {
		Report    RoastReportResult       `json:"report"`
		ItemsByID map[string]RoastFinding `json:"itemsById"`
	}
	roastFinalOut struct {
		Result     RoastResult `json:"result"`
		ReportMD   string      `json:"reportMd"`
		ReportJSON string      `json:"reportJson"`
		MDPath     string      `json:"mdPath" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
		JSONPath   string      `json:"jsonPath" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	}
)

// Roast builds the collapsed super-roast sub-definition:
// RoastPreFlight -> RoastExplore (read-only context loader for ForkFrom) -> Scouts (Map) -> DedupePrep -> Dedupe (Agent) -> [RoastJudgeExplore (PR mode)] -> PerFindingPanels (SpawnGraph) -> RoastReportBuild (Compute) -> Done.
func Roast() wf.Child[RoastInput, RoastResult] {
	type (
		RoastPreFlight      struct{}
		RoastExplorePrep    struct{}
		RoastExplore        struct{}
		RoastScouts         struct{}
		RoastRawPool        struct{}
		RoastDedupePrep     struct{}
		RoastDedupe         struct{}
		RoastDedupeFallback struct{}
		RoastQuickReport    struct{}
		RoastJudgeExplore   struct{}
		RoastPanels         struct{}
		RoastPanelCollect   struct{}
		RoastReportBuild    struct{}
		RoastFinalize       struct{}
	)

	d := wf.New("super-roast").Labels("roast")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	headObs := git.RevParse("{worktree}", "HEAD")
	repoHeadObs := git.RevParse("{repo}", "HEAD")
	baseObs := git.MergeBase("{worktree}", "{base}", "HEAD")
	repoBaseObs := git.MergeBase("{repo}", "{base}", "HEAD")
	rangeRevsObs := shell.Observe(shell.Run("bash", "-c", `t=$(cat); if [[ $t == *..* ]]; then b=$(git rev-parse --verify "${t%%..*}" 2>/dev/null || true); h=$(git rev-parse --verify "${t#*..}" 2>/dev/null || true); if [ -n "$b" ] && [ -n "$h" ]; then printf '%s\n%s\n' "$b" "$h"; fi; fi`, "range-revs").WithStdin("{target}").In("{repo}"))
	ancestorsObs := shell.Observe(shell.Run("bash", "-c", `IFS= read -r wt || true; IFS= read -r t || true; dir="."; if [ -n "$wt" ]; then dir="$wt"; fi; rev="HEAD"; if [[ $t == *..* ]]; then rev="${t#*..}"; fi; git -C "$dir" rev-list --max-count=2000 "$rev" 2>/dev/null || true`, "head-ancestors").WithStdin("{worktree}\n{target}").In("."))

	pre := wf.NewCompute[RoastPreFlight](d, func(c wf.Ctx) (RoastPlan, error) {
		in := wf.InputOf[RoastInput](c)
		round := in.Iteration
		if round < 1 {
			round = 1
		}
		capN := in.Cap
		if capN <= 0 {
			capN = DefaultJudgeCap
		}
		var baseSHA, headSHA string
		rangedTarget := false
		if in.Mode == ModePR && in.Target != "" {
			if rr, ranged, err := roastTarget(in.Target); err == nil && ranged {
				rangedTarget = true
				if res, err := wf.Observed(c, rangeRevsObs); err == nil {
					if fields := strings.Fields(res.Stdout); len(fields) == 2 && isCommitID(fields[0]) && isCommitID(fields[1]) {
						baseSHA = fields[0]
						headSHA = fields[1]
					}
				}
				if baseSHA == "" && isCommitID(rr.Base.String()) {
					baseSHA = rr.Base.String()
				}
				if headSHA == "" && isCommitID(rr.Head.String()) {
					headSHA = rr.Head.String()
				}
			}
		}
		if in.Worktree != "" && !rangedTarget {
			if h, err := wf.Observed(c, headObs); err == nil {
				headSHA = strings.TrimSpace(h)
			}
			if b, err := wf.Observed(c, baseObs); err == nil {
				baseSHA = strings.TrimSpace(b)
			}
		} else if !rangedTarget {
			if h, err := wf.Observed(c, repoHeadObs); err == nil {
				headSHA = strings.TrimSpace(h)
			}
			if b, err := wf.Observed(c, repoBaseObs); err == nil {
				baseSHA = strings.TrimSpace(b)
			}
		}
		if in.RegressionOnly {
			tip, err := wf.Observed(c, headObs)
			if err != nil || in.Mode != ModePR || !rangedTarget || !isCommitID(in.Base) ||
				baseSHA != in.Base || !isCommitID(headSHA) || headSHA == baseSHA || strings.TrimSpace(tip) != headSHA {
				return RoastPlan{}, fmt.Errorf("regression roast requires a nonempty range from the reviewed commit to the worktree head")
			}
		}
		if headSHA == "" && isCommitID(in.Head) {
			headSHA = in.Head
		}
		if baseSHA == "" && isCommitID(in.Base) {
			baseSHA = in.Base
		}
		if in.Mode == ModePR && (baseSHA == "" || headSHA == "") {
			return RoastPlan{}, fmt.Errorf("roast preflight: cannot resolve base/head commits (base=%q target=%q)", in.Base, in.Target)
		}
		specPath := strings.TrimPrefix(in.SpecPath, "./")
		if in.Worktree != "" && specPath != "" && !strings.HasPrefix(specPath, in.Worktree+"/") && !strings.HasPrefix(specPath, "/") {
			specPath = path.Join(in.Worktree, specPath)
		}
		deltaMode := false
		if in.Mode == ModePR && isCommitID(in.PrevRoastHead) && isCommitID(headSHA) && in.PrevRoastHead != headSHA {
			if in.RegressionOnly {
				deltaMode = true
			} else if res, err := wf.Observed(c, ancestorsObs); err == nil {
				deltaMode = slices.Contains(strings.Fields(res.Stdout), in.PrevRoastHead)
			}
		}
		reviewBase := baseSHA
		var priorFindings string
		var priorFindingPaths []string
		if deltaMode {
			reviewBase = in.PrevRoastHead
			priorFindings = formatPriorConfirmedManifest(in.PriorConfirmed)
			priorFindingPaths = collectPriorConfirmedPaths(in.PriorConfirmed)
		} else if in.Mode == ModeDesign && round >= 2 && strings.TrimSpace(in.PrevSpecRecord) != "" {
			deltaMode = true
			priorFindings = formatPriorConfirmedManifest(in.PriorConfirmed)
		}
		target := in.Target
		if in.Mode == ModePR && (target == "" || in.RegressionOnly || deltaMode) {
			target = reviewBase + ".." + headSHA
		}
		if target == "" {
			target = specPath
		}
		inputsText := fmt.Sprintf("mode: %s\ntarget: %s\nbase: %s\nhead: %s\nspec: %s", in.Mode, target, reviewBase, headSHA, specPath)
		goal := strings.TrimSpace(in.Goal)
		nfr := strings.TrimSpace(in.NFR)
		minSev := minSeverityValue(in.MinSeverity)
		diffExcludes := strings.Join(ReviewExcludes, ", ")
		specs := narrowLateRoundLanes(in.Mode, round, in.PriorFindingLanes)
		if in.RegressionOnly {
			specs = slices.DeleteFunc(specs, func(s RoastLaneSpec) bool { return s.Name != "regression" })
		} else if in.SingleScout && len(specs) > 1 {
			specs = []RoastLaneSpec{combinedRoastLane(specs)}
		} else if in.Mode == ModePR {
			specs = bundlePRScoutLanes(specs)
		}
		var researchMode, researchPath, researchIndex string
		spikeCap := 0
		if in.Mode == ModeDesign && in.ResearchMode != "" {
			researchMode = in.ResearchMode
			researchPath = in.ResearchDossierPath
			researchIndex = renderDossierIndex(in.ResearchDossier)
			spikeCap = in.SpikeCap
		}
		explorePriorReport := in.PriorReport
		if priorFindings != "" {
			explorePriorReport = ""
		}
		var items []RoastScoutItem
		addItems := func(other bool) {
			for _, sp := range specs {
				items = append(items, RoastScoutItem{
					LaneName:      sp.Name,
					LaneFocus:     sp.Focus,
					LaneChecklist: sp.Checklist,
					Mode:          in.Mode,
					Round:         round,
					LateRound:     round >= 2,
					Target:        target,
					BaseSHA:       reviewBase,
					HeadSHA:       headSHA,
					DiffExcludes:  diffExcludes,
					SpecPath:      specPath,
					PriorReport:   explorePriorReport,
					Goal:          goal,
					NFR:           nfr,
					Other:         other,
					DeltaMode:     deltaMode,
					PriorFindings: priorFindings,

					ResearchMode:        researchMode,
					ResearchDossierPath: researchPath,
					ResearchIndex:       researchIndex,
				})
			}
		}
		addItems(false)
		if in.Options.Scouts == ScoutsBoth {
			addItems(true)
		}
		reportFile := strings.NewReplacer("{mode}", string(in.Mode), "{round}", itoa(round)).Replace(RoastReportPath)
		workdir := ""
		if in.Worktree != "" && in.Worktree != "." {
			workdir = in.Worktree
		}
		bundleReqJSON := buildRoastPrebundleReqJSON(roastPrebundleReq{
			Mode:                in.Mode,
			Workdir:             workdir,
			ReviewBase:          reviewBase,
			CapturedHead:        headSHA,
			DeltaMode:           deltaMode,
			SpecPath:            specPath,
			PrevSpecRecord:      strings.TrimSpace(in.PrevSpecRecord),
			ResearchDossierPath: researchPath,
			PriorFindingPaths:   priorFindingPaths,
			ReviewExcludes:      ReviewExcludes,
		})
		return RoastPlan{
			Mode:              in.Mode,
			Round:             round,
			LateRound:         round >= 2,
			SkipExplore:       in.RegressionOnly,
			SkipJudging:       in.SkipJudging,
			Cap:               capN,
			SingleJudge:       in.SingleJudge,
			SingleScout:       in.SingleScout,
			RegressionOnly:    in.RegressionOnly,
			ScoutsBoth:        in.Options.Scouts == ScoutsBoth,
			MinSeverity:       minSev,
			Goal:              goal,
			NFR:               nfr,
			PriorReport:       explorePriorReport,
			PriorFindingLanes: slices.Clone(in.PriorFindingLanes),
			TestAuditSummary:  strings.TrimSpace(in.TestAuditSummary),
			CapturedBase:      baseSHA,
			CapturedHead:      headSHA,
			Target:            target,
			SpecPath:          specPath,
			Workdir:           workdir,
			DeltaMode:         deltaMode,
			ReviewBase:        reviewBase,
			PriorFindings:     priorFindings,
			PriorFindingPaths: priorFindingPaths,
			BundleReqJSON:     bundleReqJSON,
			InputsText:        inputsText,
			DiffExcludes:      diffExcludes,
			Lanes:             items,
			ReportPath:        reportFile,

			ResearchMode:        researchMode,
			ResearchDossierPath: researchPath,
			ResearchIndex:       researchIndex,
			SpikeCap:            spikeCap,
		}, nil
	}).Observes(headObs, repoHeadObs, baseObs, repoBaseObs, rangeRevsObs, ancestorsObs)

	prebundleObs := observeRoastPrebundle()
	detAuditObs := observeDeterministicAudit()
	explorePrep := wf.NewCompute[RoastExplorePrep](d, func(c wf.Ctx) (roastExplorePrepOut, error) {
		in := wf.InputOf[RoastInput](c)
		plan := wf.ComputedOf(c, pre)
		res, err := wf.Observed(c, prebundleObs)
		raw := decodeRoastPrebundle(res, err)
		detRes, detErr := wf.Observed(c, detAuditObs)
		detFull, detJudge := formatDeterministicAudit(decodeDeterministicAudit(detRes, detErr))

		deltaActive := plan.DeltaMode
		priorReport := plan.PriorReport
		lanes := slices.Clone(plan.Lanes)
		if plan.Mode == ModeDesign && plan.DeltaMode && !raw.DeltaActive {
			deltaActive = false
			priorReport = in.PriorReport
			for i := range lanes {
				lanes[i].DeltaMode = false
				lanes[i].PriorReport = in.PriorReport
			}
		}
		if plan.Mode == ModePR && !plan.RegressionOnly && len(raw.ChangedFiles) > 0 {
			specs := selectPRLanes(plan.Round, plan.PriorFindingLanes, raw.ChangedFiles)
			if plan.SingleScout && len(specs) > 1 {
				specs = []RoastLaneSpec{combinedRoastLane(specs)}
			} else {
				specs = bundlePRScoutLanes(specs)
			}
			var rebuilt []RoastScoutItem
			addItems := func(other bool) {
				for _, sp := range specs {
					rebuilt = append(rebuilt, RoastScoutItem{
						LaneName:            sp.Name,
						LaneFocus:           sp.Focus,
						LaneChecklist:       sp.Checklist,
						Mode:                plan.Mode,
						Round:               plan.Round,
						LateRound:           plan.LateRound,
						Target:              plan.Target,
						BaseSHA:             plan.ReviewBase,
						HeadSHA:             plan.CapturedHead,
						DiffExcludes:        plan.DiffExcludes,
						SpecPath:            plan.SpecPath,
						PriorReport:         plan.PriorReport,
						Goal:                plan.Goal,
						NFR:                 plan.NFR,
						Other:               other,
						DeltaMode:           plan.DeltaMode,
						PriorFindings:       plan.PriorFindings,
						ResearchMode:        plan.ResearchMode,
						ResearchDossierPath: plan.ResearchDossierPath,
						ResearchIndex:       plan.ResearchIndex,
					})
				}
			}
			addItems(false)
			if plan.ScoutsBoth {
				addItems(true)
			}
			lanes = rebuilt
		}

		var prefixParts []string
		if detFull != "" {
			prefixParts = append(prefixParts, detFull)
		}
		var testAuditBlock string
		if plan.TestAuditSummary != "" {
			testAuditBlock = "=== Test-Diff Integrity Audit (TierLight pre-screen) ===\n" + plan.TestAuditSummary
			prefixParts = append(prefixParts, testAuditBlock)
		}
		bundle := raw.Bundle
		if len(prefixParts) > 0 {
			prefix := strings.Join(prefixParts, "\n\n")
			if bundle != "" {
				bundle = prefix + "\n\n" + bundle
			} else {
				bundle = prefix
			}
		}

		judgeBundle := raw.JudgeBundle
		for _, extra := range []string{detJudge, testAuditBlock} {
			if extra == "" {
				continue
			}
			if judgeBundle == "" {
				judgeBundle = extra
			} else if len(judgeBundle)+2+len(extra) <= roastJudgeBundleCapBytes {
				judgeBundle = judgeBundle + "\n\n" + extra
			}
		}

		if bundle != "" {
			for i := range lanes {
				lanes[i].Prebundle = bundle
				lanes[i].PrebundleTruncated = raw.Truncated
				lanes[i].OmittedFiles = raw.OmittedFiles
			}
		}
		return roastExplorePrepOut{
			SkipExplore:   plan.SkipExplore,
			DeltaMode:     deltaActive,
			PriorReport:   priorReport,
			Bundle:        bundle,
			FilesIncluded: raw.FilesIncluded,
			OmittedFiles:  raw.OmittedFiles,
			Truncated:     raw.Truncated,
			JudgeBundle:   judgeBundle,
			JudgeFiles:    raw.JudgeFiles,
			Lanes:         lanes,
		}, nil
	}).Observes(prebundleObs, detAuditObs)

	explore := wf.NewAgent[RoastExplore, RoastExploreOut](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.NoMCP()).Labels("explore")

	scouts := wf.NewMap[RoastScouts, RoastScoutItem, string, RoastScoutResult](
		d,
		wf.FromCompute(explorePrep, func(p roastExplorePrepOut) []RoastScoutItem { return p.Lanes }),
		scoutItemKey,
		scoutChild("super-roast-scout", explore),
	).Labels("scout")
	scouts.OnSiblingFailure(wf.ContinueSiblings)

	rawPool := wf.NewCompute[RoastRawPool](d, func(c wf.Ctx) (dedupePrepared, error) {
		in := wf.InputOf[RoastInput](c)
		plan := wf.ComputedOf(c, pre)
		pool := pooledFindings(nil, wf.Joined(c, scouts))
		cands := roastDedupeCandidates(pool, in.PriorLedger)
		var amendScope string
		if plan.Mode == ModeDesign && wf.ComputedOf(c, explorePrep).DeltaMode {
			amendScope = fmt.Sprintf("Round %d delta review of amended specification sections and prior confirmed findings", plan.Round)
		}
		return dedupePrepared{
			Pool:        pool,
			Candidates:  cands,
			Mode:        string(plan.Mode),
			SkipJudging: plan.SkipJudging,
			PriorPath:   in.PriorPath,
			AmendScope:  amendScope,
			PriorReport: in.PriorReport,
			NFR:         plan.NFR,
		}, nil
	})

	dedupePrep := wf.NewCompute[RoastDedupePrep](d, func(c wf.Ctx) ([]RoastDedupeFinding, error) {
		return compactDedupeFindings(wf.ComputedOf(c, rawPool).Pool), nil
	})
	dedupe := wf.NewAgent[RoastDedupe, RoastDedupeGroups](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.NoMCP()).Labels("dedupe")
	dedupeFallback := wf.NewCompute[RoastDedupeFallback](d, func(c wf.Ctx) (dedupedOut, error) {
		plan := wf.ComputedOf(c, pre)
		prep := wf.ComputedOf(c, rawPool)
		items := fallbackDedupeFindings(prep.Pool)
		judged, unjudged, overflowed := judgeSelect(items, plan.Cap, plan.MinSeverity)
		return dedupedOut{Items: items, Judged: judged, Unjudged: unjudged, Overflowed: overflowed}, nil
	})
	quickReport := wf.NewCompute[RoastQuickReport](d, func(c wf.Ctx) (quickReportOut, error) {
		plan := wf.ComputedOf(c, pre)
		prep := wf.ComputedOf(c, rawPool)
		var items []RoastFinding
		if g := wf.OutputOf(c, dedupe); g.Groups != nil {
			items = mergeDedupeGroups(prep.Pool, g.Groups)
		} else {
			items = wf.ComputedOf(c, dedupeFallback).Items
		}
		rr, byID := buildQuickReport(items, prep.Candidates, plan.MinSeverity)
		return quickReportOut{Report: rr, ItemsByID: byID}, nil
	})
	judgeExplore := wf.NewAgent[RoastJudgeExplore, RoastExploreOut](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.NoMCP()).Labels("explore")

	var panels *wf.SpawnGraph[RoastPanels]
	panelCollect := wf.NewCompute[RoastPanelCollect](d, func(c wf.Ctx) (panelCollectOut, error) {
		in := wf.InputOf[RoastInput](c)
		plan := wf.ComputedOf(c, pre)
		var dOut dedupedOut
		if len(wf.ComputedOf(c, rawPool).Pool) > 0 {
			if wf.OutputOf(c, dedupe).Groups != nil {
				items := mergeDedupeGroups(wf.ComputedOf(c, rawPool).Pool, wf.OutputOf(c, dedupe).Groups)
				j, u, o := judgeSelect(items, plan.Cap, plan.MinSeverity)
				dOut = dedupedOut{Items: items, Judged: j, Unjudged: u, Overflowed: o}
			} else {
				dOut = wf.ComputedOf(c, dedupeFallback)
			}
		}
		gr := wf.GraphJoined(c, panels)
		itemsByID := make(map[string]RoastFinding, len(dOut.Judged))
		for _, f := range dOut.Judged {
			itemsByID[f.ID] = f
		}
		var verdicts []RoastPanelVerdict
		var gaps []string
		if gr.SourceError != "" {
			gaps = append(gaps, "panel source error: "+gr.SourceError)
		}
		clusterFindingsByNodeID := map[string][]string{}
		if plan.Mode == ModePR {
			for _, cl := range clusterPRJudgedFindings(dOut.Judged) {
				if cl.ID != "" {
					fids := make([]string, len(cl.Findings))
					for i, f := range cl.Findings {
						fids[i] = f.ID
					}
					clusterFindingsByNodeID[cl.ID] = fids
				}
			}
		}

		clusterOutcomesByFindingID := map[string]RoastClusterFindingOutcome{}
		failedClusterFinding := map[string]bool{}
		completedByID := map[string]wf.SettledNode{}
		for _, n := range gr.Completed {
			completedByID[n.ID] = n
			if n.Template == "judge-cluster" {
				cr, err := wf.DecodeNodeResult[RoastJudgeClusterResult](n)
				if err != nil {
					gaps = append(gaps, fmt.Sprintf("panel cluster %s decode failed: %v", n.ID, err))
					for _, fid := range clusterFindingsByNodeID[n.ID] {
						failedClusterFinding[fid] = true
					}
					continue
				}
				gaps = append(gaps, cr.Gaps...)
				for _, oc := range cr.Outcomes {
					clusterOutcomesByFindingID[oc.FindingID] = oc
				}
			}
		}
		failedByID := map[string]wf.SettledNode{}
		for _, n := range gr.Failed {
			failedByID[n.ID] = n
			gaps = append(gaps, fmt.Sprintf("panel node %s failed (%s)", n.ID, n.Class))
			if n.Template == "judge-cluster" {
				for _, fid := range clusterFindingsByNodeID[n.ID] {
					failedClusterFinding[fid] = true
				}
			}
		}
		droppedByID := map[string]wf.DroppedNode{}
		for _, dn := range gr.Dropped {
			droppedByID[dn.ID] = dn
			gaps = append(gaps, fmt.Sprintf("panel node %s dropped (%s)", dn.ID, dn.Reason))
			if dn.Template == "judge-cluster" {
				for _, fid := range clusterFindingsByNodeID[dn.ID] {
					failedClusterFinding[fid] = true
				}
			}
		}

		quorum := 2
		if plan.SingleJudge {
			quorum = 1
		}
		var packets []map[string]any
		confirmedN, rejectedN, unverifiedN, agreedN, disagreedN := 0, 0, 0, 0, 0
		for _, f := range dOut.Judged {
			var votes []RoastSeatVote
			lostSeat := false
			var approvedLedgerID string
			if oc, ok := clusterOutcomesByFindingID[f.ID]; ok {
				votes = oc.Votes
				lostSeat = oc.LostSeat
				approvedLedgerID = oc.ApprovedLedgerID
			} else if failedClusterFinding[f.ID] {
				lostSeat = true
			} else {
				for _, suffix := range []string{"-reproduce-or-ground", "-ground", "-reproduce", "-refute"} {
					nodeID := f.ID + suffix
					if n, ok := completedByID[nodeID]; ok {
						if sv, err := wf.DecodeNodeResult[RoastSeatVote](n); err == nil {
							votes = append(votes, sv)
						}
					} else if _, failed := failedByID[nodeID]; failed {
						lostSeat = true
					} else if _, dropped := droppedByID[nodeID]; dropped {
						lostSeat = true
					}
				}
				if idNode, ok := completedByID[f.ID+"-identity"]; ok {
					if iv, err := wf.DecodeNodeResult[RoastIdentityVote](idNode); err == nil && iv.SameDefect == sameDefectYes {
						approvedLedgerID = f.LedgerID
					}
				}
			}
			v := roastPanelVerdict(f.ID, votes, quorum)
			v.LostSeat = lostSeat
			v.ApprovedLedgerID = approvedLedgerID
			if !plan.SingleJudge {
				if len(votes) >= 2 && roastVotesAgree(votes[:2]) {
					agreedN++
				} else if len(votes) >= 2 {
					disagreedN++
				}
			}
			verdicts = append(verdicts, v)
			switch {
			case v.Confirmed:
				confirmedN++
			case !v.NotVerified:
				rejectedN++
			default:
				unverifiedN++
				gaps = append(gaps, fmt.Sprintf("finding %s unverified (votes=%d, lostSeat=%t)", f.ID, len(votes), lostSeat))
			}
			packets = append(packets, panelPacket(f, v, v.ApprovedLedgerID))
		}
		for _, f := range dOut.Unjudged {
			packets = append(packets, map[string]any{"finding": f, "votes": []any{}, "tier": "unjudged", "valid": 0, "defaultRoute": "unjudged"})
		}
		for _, f := range dOut.Overflowed {
			packets = append(packets, map[string]any{"finding": f, "votes": []any{}, "tier": "panel", "valid": 0, "defaultRoute": "overflow"})
			gaps = append(gaps, fmt.Sprintf("finding %s overflowed judge cap %d", f.ID, plan.Cap))
		}

		var seatAgreement string
		if plan.SingleJudge {
			if len(dOut.Judged) == 0 {
				seatAgreement = "not available"
			} else {
				seatAgreement = fmt.Sprintf("single-judge (%s): %d confirmed, %d rejected, %d unverified",
					singleJudgeSeat(plan.Mode), confirmedN, rejectedN, unverifiedN)
			}
		} else {
			seatAgreement = fmt.Sprintf("%d/%d initial seats agreed, %d refuted", agreedN, agreedN+disagreedN, disagreedN)
			if agreedN+disagreedN == 0 {
				seatAgreement = "not available"
			}
		}
		covObj := map[string]any{
			"qualifiers":        []string{},
			"lowCoverage":       len(gaps) > 0,
			"readinessComplete": true,
			"converged":         confirmedN == 0 && unverifiedN == 0 && len(dOut.Overflowed) == 0,
			"confirmedFindings": confirmedN,
			"rejectedFindings":  rejectedN,
			"notVerifiedCount":  unverifiedN,
		}
		prof := strings.TrimSpace(in.Profile)
		if prof == "" {
			prof = "not supplied"
		}
		covLine := fmt.Sprintf("confirmed=%d rejected=%d unverified=%d overflow=%d", confirmedN, rejectedN, unverifiedN, len(dOut.Overflowed))
		return panelCollectOut{
			Verdicts:      verdicts,
			Unjudged:      dOut.Unjudged,
			Overflowed:    dOut.Overflowed,
			PanelGaps:     gaps,
			SeatAgreement: seatAgreement,
			PacketsJSON:   formatJSONPretty(packets),
			CoverageJSON:  formatJSONPretty(covObj),
			CoverageLine:  covLine,
			Independence:  string(in.Options.Scouts),
			Mode:          string(plan.Mode),
			Round:         plan.Round,
			Iteration:     itoa(plan.Round),
			Profile:       prof,
			Inputs:        plan.InputsText,
			NFR:           plan.NFR,
			PriorReport:   in.PriorReport,
			PunchListed:   "none",
			Unlanded:      "none",
			ItemsByID:     itemsByID,
		}, nil
	})

	panels = wf.NewSpawnGraph[RoastPanels](d, func(c wf.Ctx) (wf.GraphSpec, error) {
		in := wf.InputOf[RoastInput](c)
		plan := wf.ComputedOf(c, pre)
		prep := wf.ComputedOf(c, rawPool)
		if len(prep.Pool) == 0 {
			return wf.GraphSpec{}, nil
		}
		var judged []RoastFinding
		if wf.OutputOf(c, dedupe).Groups != nil {
			items := mergeDedupeGroups(prep.Pool, wf.OutputOf(c, dedupe).Groups)
			judged, _, _ = judgeSelect(items, plan.Cap, plan.MinSeverity)
		} else {
			items := fallbackDedupeFindings(prep.Pool)
			judged, _, _ = judgeSelect(items, plan.Cap, plan.MinSeverity)
		}
		itemsMap := make(map[string]RoastFinding, len(judged))
		candByID := make(map[string]RoastLedgerCandidate)
		priorByID := make(map[string]RoastLedgerCandidate, len(prep.Candidates))
		for _, cand := range prep.Candidates {
			priorByID[cand.ID] = cand
		}
		seats := []string{"ground", "reproduce"}
		if plan.SingleJudge {
			seats = []string{singleJudgeSeat(plan.Mode)}
		}
		nodes := make([]wf.NodeSpec, 0, len(judged)*len(seats))
		spikeAllowed := spikeAllowance(judged, plan.SpikeCap)
		for _, f := range judged {
			itemsMap[f.ID] = f
			if f.LedgerID != "" {
				if cand, ok := priorByID[f.LedgerID]; ok {
					candByID[f.ID] = cand
				}
			}
		}
		emitFindingSeats := func(f RoastFinding) {
			for _, seat := range seats {
				nodes = append(nodes, wf.NodeSpec{
					ID:       f.ID + "-" + seat,
					Template: judgeSeatTemplate(plan.Mode),
					Tier:     wf.TierStandard,
					Input: RoastSeat{
						Name:       seat,
						Round:      plan.Round,
						Mode:       plan.Mode,
						InputsText: plan.InputsText,
						Goal:       plan.Goal,
						NFR:        plan.NFR,
						Finding:    f.blind(),

						ResearchMode:        plan.ResearchMode,
						ResearchDossierPath: plan.ResearchDossierPath,
						ResearchIndex:       plan.ResearchIndex,
						SpikeAllowed:        spikeAllowed[f.ID] && seat == spikeSeat(plan),
					},
				})
			}
		}
		if plan.Mode == ModePR {
			ep := wf.ComputedOf(c, explorePrep)
			for _, cl := range clusterPRJudgedFindings(judged) {
				if cl.ID == "" {
					for _, f := range cl.Findings {
						emitFindingSeats(f)
					}
					continue
				}
				nodes = append(nodes, wf.NodeSpec{
					ID:       cl.ID,
					Template: "judge-cluster",
					Input:    newRoastJudgeClusterInput(cl, plan, ep.JudgeBundle, ep.JudgeFiles, candByID),
				})
			}
		} else {
			for _, f := range judged {
				emitFindingSeats(f)
			}
		}
		_ = in
		metaRaw, err := json.Marshal(PanelGraphMeta{
			Mode:             plan.Mode,
			Round:            plan.Round,
			SingleJudge:      plan.SingleJudge,
			InputsText:       plan.InputsText,
			Goal:             plan.Goal,
			NFR:              plan.NFR,
			Items:            itemsMap,
			LedgerCandidates: candByID,

			ResearchMode:        plan.ResearchMode,
			ResearchDossierPath: plan.ResearchDossierPath,
			ResearchIndex:       plan.ResearchIndex,
		})
		if err != nil {
			return wf.GraphSpec{}, err
		}
		return wf.GraphSpec{Nodes: nodes, Meta: metaRaw}, nil
	}).
		Template("judge-seat", seatChild("super-roast-judge-seat", explore)).
		Template("judge-seat-pr", seatChild("super-roast-judge-seat-pr", judgeExplore)).
		Template("judge-cluster", judgeClusterChild()).
		Template("identity-judge", identityChild()).
		Bounds(wf.GraphBounds{MaxNodes: 4 * MaxJudgeCap, MaxDepth: 4, MaxExpandRounds: 2*MaxJudgeCap + 4}).
		Parallel(8).
		OnSiblingFailure(wf.ContinueSiblings).
		OnNodeSettled(onPanelNodeSettled).
		Labels("judge")

	reportBuild := wf.NewCompute[RoastReportBuild](d, func(c wf.Ctx) (RoastReportResult, error) {
		pc := wf.ComputedOf(c, panelCollect)
		return buildFallbackReport(pc.Verdicts, pc.ItemsByID, pc.Unjudged, pc.Overflowed, pc.SeatAgreement, false), nil
	})

	finalize := wf.NewCompute[RoastFinalize](d, func(c wf.Ctx) (roastFinalOut, error) {
		in := wf.InputOf[RoastInput](c)
		plan := wf.ComputedOf(c, pre)
		var (
			rr             RoastReportResult
			itemsByID      map[string]RoastFinding
			verdicts       []RoastPanelVerdict
			panelGaps      []string
			degradedReason string
		)
		switch {
		case len(wf.ComputedOf(c, rawPool).Pool) == 0:
			rr = buildFallbackReport(nil, nil, nil, nil, "not available", false)
		case plan.SkipJudging:
			qr := wf.ComputedOf(c, quickReport)
			rr = qr.Report
			itemsByID = qr.ItemsByID
		default:
			pc := wf.ComputedOf(c, panelCollect)
			rr = wf.ComputedOf(c, reportBuild)
			itemsByID = pc.ItemsByID
			verdicts = pc.Verdicts
			panelGaps = pc.PanelGaps
		}
		if in.RegressionOnly {
			scout := wf.Joined(c, scouts).Items["regression"]
			if scout.Terminal != "RoastScoutDone" || scout.BudgetStopped || scout.Class == wf.Unavailable {
				degradedReason = "final regression scout did not complete"
			}
		}
		if in.Profile != "" {
			rr.Profile = in.Profile
			rr.ProfileSource = ProfileSupplied
		} else if rr.Profile != "" {
			rr.ProfileSource = ProfileInferred
		}

		// Attach canonical Paths/Lines/LedgerID from findings onto Confirmed entries.
		verdictByID := make(map[string]RoastPanelVerdict, len(verdicts))
		for _, v := range verdicts {
			verdictByID[v.Finding] = v
		}
		var blockingN, shouldFixN int
		var ledgerEntries []RoastLedgerEntry
		for i := range rr.Confirmed {
			cf := &rr.Confirmed[i]
			if f, ok := itemsByID[cf.FindingID]; ok {
				if len(cf.Paths) == 0 {
					cf.Paths = f.Paths
				}
				if len(cf.Lines) == 0 {
					cf.Lines = f.Lines
				}
				if cf.LedgerID == "" {
					if v, vok := verdictByID[f.ID]; vok && v.ApprovedLedgerID != "" {
						cf.LedgerID = v.ApprovedLedgerID
					} else {
						cf.LedgerID = RoastID(f.Location, f.Claim)
					}
				}
			} else if cf.LedgerID == "" {
				cf.LedgerID = RoastID(cf.Location, cf.Claim)
			}
			if cf.Severity == SeverityBlocking {
				blockingN++
			} else if cf.Severity == SeverityShouldFix {
				shouldFixN++
			}
			if cf.Severity == SeverityBlocking || cf.Severity == SeverityShouldFix {
				ledgerEntries = append(ledgerEntries, RoastLedgerEntry{
					ID:       cf.LedgerID,
					Anchor:   cf.Location,
					Claim:    cf.Claim,
					Severity: string(cf.Severity),
					Status:   "open",
					Keys:     pathStrings(cf.Paths),
					Round:    plan.Round,
				})
			}
		}

		verdict := Converged
		switch {
		case degradedReason != "" || slices.Contains(rr.Qualifiers, RoastDegradedQualifier):
			verdict = Degraded
		case blockingN > 0 || shouldFixN > 0 || len(panelGaps) > 0:
			if in.RoundCap > 0 && plan.Round >= in.RoundCap {
				verdict = Capped
			} else {
				verdict = NotConverged
			}
		}
		findingLaneSet := map[string]bool{}
		for _, rf := range wf.ComputedOf(c, rawPool).Pool {
			if lane := strings.TrimSpace(rf.Category); lane != "" && lane != "all-lanes" {
				findingLaneSet[lane] = true
			}
		}
		findingLanes := make([]string, 0, len(findingLaneSet))
		for lane := range findingLaneSet {
			findingLanes = append(findingLanes, lane)
		}
		slices.Sort(findingLanes)
		md := renderRoastMarkdown(plan.Mode, plan.Round, plan.Target, plan.CapturedHead, rr)
		res := RoastResult{
			Verdict:        verdict,
			Blocking:       blockingN,
			ShouldFix:      shouldFixN,
			ReviewedHead:   plan.CapturedHead,
			ReviewedBase:   plan.CapturedBase,
			ReportPath:     plan.ReportPath,
			ReportMarkdown: md,
			Report:         rr,
			PanelGaps:      panelGaps,
			LedgerEntries:  ledgerEntries,
			FindingLanes:   findingLanes,
			DegradedReason: degradedReason,
			Research:       collectSeatResearch(verdicts, itemsByID),
		}
		rawJSON, _ := json.MarshalIndent(res, "", "  ")
		return roastFinalOut{
			Result:     res,
			ReportMD:   md,
			ReportJSON: string(rawJSON),
			MDPath:     plan.ReportPath,
			JSONPath:   strings.TrimSuffix(plan.ReportPath, ".md") + ".report.json",
		}, nil
	})

	tConv := wf.NewTerminal[RoastConverged](d, wf.Success)
	tNotConv := wf.NewTerminal[RoastNotConverged](d, wf.Success)
	tCapped := wf.NewTerminal[RoastCapped](d, wf.Success)
	tDegraded := wf.NewTerminal[RoastDegraded](d, wf.Partial)

	// Wiring:
	pre.Retry(wf.Attempts(1, pre.To(tDegraded, "preflight failed")).
		OnClass(wf.Blocked, pre.To(tDegraded, "preflight blocked")).
		OnClass(wf.Unavailable, pre.To(tDegraded, "preflight unavailable")))
	pre.ThenTo(explorePrep, "prepare deterministic roast bundle")

	prepToExplore := explorePrep.To(explore, "load shared roast context")
	prepToScouts := explorePrep.To(scouts, "regression-only: skip explore")
	explorePrep.Route(func(p roastExplorePrepOut, _ wf.Ctx) wf.Edge[RoastExplorePrep] {
		if p.SkipExplore {
			return prepToScouts
		}
		return prepToExplore
	}, prepToExplore, prepToScouts)
	explorePrepFallback := explorePrep.To(scouts, "roast prebundle unavailable: continue without prebundle")
	explorePrep.Retry(wf.Attempts(1, explorePrepFallback).
		OnClass(wf.Blocked, explorePrepFallback).
		OnClass(wf.Unavailable, explorePrepFallback))

	explore.Spec(
		tieredPromptTemplateFor(
			stateOf(d, "RoastExplore")+"-{mode}-{round}",
			func(in RoastInput) string { return string(in.Mode) },
			SkillPrompt("super-roast/explore-prompt.tmpl.md"),
			[]string{string(ModePR), string(ModeDesign)},
			wf.As("ROUND", wf.OutField(pre, "round")),
			wf.As("LATE_ROUND", wf.OutField(pre, "lateRound")),
			wf.OptionalInput(wf.Untrusted("TARGET", wf.OutField(pre, "target"))),
			wf.OptionalInput(wf.Untrusted("BASE_SHA", wf.OutField(pre, "reviewBase"))),
			wf.OptionalInput(wf.Untrusted("HEAD_SHA", wf.OutField(pre, "capturedHead"))),
			wf.OptionalInput(wf.Untrusted("DIFF_EXCLUDES", wf.OutField(pre, "diffExcludes"))),
			wf.OptionalInput(wf.Untrusted("SPEC_PATH", wf.OutField(pre, "specPath"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_REPORT", wf.OutField(explorePrep, "priorReport"))),
			wf.OptionalInput(wf.Untrusted("GOAL", wf.OutField(pre, "goal"))),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(pre, "nfr"))),
			wf.OptionalInput(wf.Label("RESEARCH_MODE", wf.OutField(pre, "researchMode"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_DOSSIER_PATH", wf.OutField(pre, "researchDossierPath"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_INDEX", wf.OutField(pre, "researchIndex"))),
			wf.OptionalInput(wf.As("DELTA_MODE", wf.OutField(explorePrep, "deltaMode"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_FINDINGS", wf.OutField(pre, "priorFindings"))),
			wf.OptionalInput(wf.Untrusted("PREBUNDLE", wf.OutField(explorePrep, "bundle"))),
			wf.OptionalInput(wf.As("PREBUNDLE_TRUNCATED", wf.OutField(explorePrep, "truncated"))),
			wf.OptionalInput(wf.Untrusted("OMITTED_FILES", wf.OutField(explorePrep, "omittedFiles"))),
		),
		wf.Attempts(1, explore.To(scouts, "explore exhausted: continue without fork")).
			OnClass(wf.Blocked, explore.To(scouts, "explore blocked: continue without fork")).
			GraphRecovery(),
		wf.Checkf("roast-explore", func(o RoastExploreOut, _ wf.Ctx) error {
			if !o.Loaded {
				return fmt.Errorf("loaded must be true once shared context has been read")
			}
			return nil
		}).
			Accepts(RoastExploreOut{Loaded: true, FilesRead: []string{"spec.md"}}).
			Refuses(RoastExploreOut{}, "loaded must be true once shared context has been read"),
	)
	explore.ThenTo(scouts, "run scouts")
	scouts.Join(wf.AllSettled(), scouts.To(rawPool, "pool raw findings"), scouts.To(rawPool, "scouts partial"))

	rawPoolToDedupe := rawPool.To(dedupePrep, "prepare compact dedupe payload")
	rawPoolToPanels := rawPool.To(panels, "empty pool: skip dedupe and panels")
	rawPoolToFinalize := rawPool.To(finalize, "empty pool (quick): finalize clean report")
	rawPool.Route(func(p dedupePrepared, _ wf.Ctx) wf.Edge[RoastRawPool] {
		if len(p.Pool) == 0 {
			if p.SkipJudging {
				return rawPoolToFinalize
			}
			return rawPoolToPanels
		}
		return rawPoolToDedupe
	}, rawPoolToDedupe, rawPoolToPanels, rawPoolToFinalize)
	dedupePrep.ThenTo(dedupe, "dedupe pooled findings")

	dedupe.Spec(
		tieredPromptTemplate(
			stateOf(d, "RoastDedupe")+"-{mode}-{round}",
			SkillPrompt("super-roast/dedupe-prompt.tmpl.md"),
			wf.As("FINDINGS_JSON", wf.Out(dedupePrep)),
			wf.OptionalInput(wf.As("LEDGER_CANDIDATES_JSON", wf.OutField(rawPool, "candidates"))),
			wf.AuthorText("MODE", wf.OutField(rawPool, "mode")),
			wf.OptionalInput(wf.As("SKIP_JUDGING", wf.OutField(rawPool, "skipJudging"))),
			wf.OptionalInput(wf.AuthorText("PRIOR_PATH", wf.OutField(rawPool, "priorPath"))),
			wf.OptionalInput(wf.Untrusted("AMEND_SCOPE", wf.OutField(rawPool, "amendScope"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_REPORT", wf.OutField(rawPool, "priorReport"))),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(rawPool, "nfr"))),
		),
		wf.Attempts(2, dedupe.To(dedupeFallback, "dedupe exhausted: fallback")).
			OnClass(wf.Blocked, dedupe.To(dedupeFallback, "dedupe blocked: fallback")),
		wf.Checkf("dedupe-groups", func(g RoastDedupeGroups, c wf.Ctx) error {
			return checkDedupeGroups(wf.ComputedOf(c, rawPool).Pool, g)
		}).
			Accepts(RoastDedupeGroups{Groups: []RoastDedupeGroup{}}).
			Refuses(RoastDedupeGroups{}, "groups is required (use [] for none)"),
	)
	dedupeToQuick := dedupe.To(quickReport, "quick mode: promote deduped findings without judging")
	dedupeToJudgeExplore := dedupe.To(judgeExplore, "load compact PR judge context")
	dedupeToPanels := dedupe.To(panels, "spawn per-finding judge panels")
	dedupe.Route(func(g RoastDedupeGroups, c wf.Ctx) wf.Edge[RoastDedupe] {
		plan := wf.ComputedOf(c, pre)
		if plan.SkipJudging {
			return dedupeToQuick
		}
		if plan.Mode == ModePR && !plan.SkipExplore {
			items := mergeDedupeGroups(wf.ComputedOf(c, rawPool).Pool, g.Groups)
			judged, _, _ := judgeSelect(items, plan.Cap, plan.MinSeverity)
			if countUnclusteredPRFindings(judged) >= 2 {
				return dedupeToJudgeExplore
			}
		}
		return dedupeToPanels
	}, dedupeToQuick, dedupeToJudgeExplore, dedupeToPanels)

	dedupeFallbackToQuick := dedupeFallback.To(quickReport, "quick mode fallback: promote raw findings without judging")
	dedupeFallbackToJudgeExplore := dedupeFallback.To(judgeExplore, "load compact PR judge context from fallback")
	dedupeFallbackToPanels := dedupeFallback.To(panels, "spawn panels from fallback")
	dedupeFallback.Route(func(out dedupedOut, c wf.Ctx) wf.Edge[RoastDedupeFallback] {
		plan := wf.ComputedOf(c, pre)
		if plan.SkipJudging {
			return dedupeFallbackToQuick
		}
		if plan.Mode == ModePR && !plan.SkipExplore && countUnclusteredPRFindings(out.Judged) >= 2 {
			return dedupeFallbackToJudgeExplore
		}
		return dedupeFallbackToPanels
	}, dedupeFallbackToQuick, dedupeFallbackToJudgeExplore, dedupeFallbackToPanels)
	quickReport.ThenTo(finalize, "quick report ready")

	judgeExplore.Spec(
		tieredPromptTemplate(
			stateOf(d, "RoastJudgeExplore")+"-{mode}-{round}",
			SkillPrompt("super-roast/explore-prompt.tmpl.md"),
			wf.As("ROUND", wf.OutField(pre, "round")),
			wf.As("LATE_ROUND", wf.OutField(pre, "lateRound")),
			wf.OptionalInput(wf.Untrusted("TARGET", wf.OutField(pre, "target"))),
			wf.OptionalInput(wf.Untrusted("BASE_SHA", wf.OutField(pre, "reviewBase"))),
			wf.OptionalInput(wf.Untrusted("HEAD_SHA", wf.OutField(pre, "capturedHead"))),
			wf.OptionalInput(wf.Untrusted("DIFF_EXCLUDES", wf.OutField(pre, "diffExcludes"))),
			wf.OptionalInput(wf.Untrusted("SPEC_PATH", wf.OutField(pre, "specPath"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_REPORT", wf.OutField(pre, "priorReport"))),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(pre, "nfr"))),
			wf.OptionalInput(wf.As("DELTA_MODE", wf.OutField(pre, "deltaMode"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_FINDINGS", wf.OutField(pre, "priorFindings"))),
			wf.OptionalInput(wf.Untrusted("PREBUNDLE", wf.OutField(explorePrep, "judgeBundle"))),
		).Section("pr-judge"),
		wf.Attempts(1, judgeExplore.To(panels, "judge explore exhausted: continue without fork")).
			OnClass(wf.Blocked, judgeExplore.To(panels, "judge explore blocked: continue without fork")).
			GraphRecovery(),
		wf.Checkf("roast-judge-explore", func(o RoastExploreOut, _ wf.Ctx) error {
			if !o.Loaded {
				return fmt.Errorf("loaded must be true once shared context has been read")
			}
			return nil
		}).
			Accepts(RoastExploreOut{Loaded: true, FilesRead: []string{"spec.md"}}).
			Refuses(RoastExploreOut{}, "loaded must be true once shared context has been read"),
	)
	judgeExplore.ThenTo(panels, "spawn per-finding judge panels")

	panels.Join(wf.AllSettled(), panels.To(panelCollect, "panels settled"), panels.To(panelCollect, "panels partial"))

	collectToReport := panelCollect.To(reportBuild, "build deterministic roast report")
	collectToFinalize := panelCollect.To(finalize, "empty findings: finalize clean report")
	panelCollect.Route(func(pc panelCollectOut, c wf.Ctx) wf.Edge[RoastPanelCollect] {
		if len(wf.ComputedOf(c, rawPool).Pool) == 0 {
			return collectToFinalize
		}
		return collectToReport
	}, collectToReport, collectToFinalize)
	reportBuild.ThenTo(finalize, "finalize report")

	const writeRoastScript = `set -euo pipefail
mkdir -p "$(dirname "$1")"
cat > "$1.tmp" && mv "$1.tmp" "$1"`
	writeEffect := func() wf.Effect {
		return shell.Effect(
			wf.KeyOf("roast-write", "{mode}", "{round}"),
			shell.RunWith("bash", "-c", writeRoastScript, "roast-write", effectRecordPath("{mdPath}")).WithStdinTemplate(wf.Template("{reportMd}")),
		)
	}

	toConv := finalize.To(tConv, "converged").Optional().With(writeEffect())
	toNotConv := finalize.To(tNotConv, "not-converged").Optional().With(writeEffect())
	toCapped := finalize.To(tCapped, "capped").Optional().With(writeEffect())
	toDeg := finalize.To(tDegraded, "degraded").Optional().With(writeEffect())
	finalize.Route(func(f roastFinalOut, _ wf.Ctx) wf.Edge[RoastFinalize] {
		switch f.Result.Verdict {
		case Converged:
			return toConv
		case Capped:
			return toCapped
		case Degraded:
			return toDeg
		default:
			return toNotConv
		}
	}, toConv, toNotConv, toCapped, toDeg)

	yieldRes := func(c wf.Ctx) RoastResult { return wf.ComputedOf(c, finalize).Result }
	wf.Yield(tConv, yieldRes)
	wf.Yield(tNotConv, yieldRes)
	wf.Yield(tCapped, yieldRes)
	wf.Yield(tDegraded, func(c wf.Ctx) RoastResult {
		res := wf.ComputedOf(c, finalize).Result
		if res.Verdict == "" {
			res.Verdict = Degraded
			res.DegradedReason = "roast preflight failed"
		}
		return res
	})

	return wf.Typed[RoastInput, RoastResult](d)
}
