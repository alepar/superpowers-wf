package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func baseGreenFacts() ReadinessFacts {
	return ReadinessFacts{
		Slug:             "demo",
		Goal:             "ship demo",
		Summary:          "added demo feature",
		Branch:           "super-auto/demo",
		BaseBranch:       "main",
		Worktree:         ".worktrees/super-auto/demo",
		TipSHA:           "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		RecordsDir:       "/tmp/run/records",
		SuiteGreen:       true,
		BuildConfigured:  true,
		BuildGreen:       true,
		RoastRan:         true,
		ReviewedSHA:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ReviewedAncestor: true,
		StatusReadable:   true,
	}
}

func TestComputeAssessmentMatrix(t *testing.T) {
	t.Parallel()

	sampleConflict := ReportedConflict{
		Source: "Design",
		Conflict: RequirementConflict{
			Requirements: []ConflictGuarantee{
				{Ref: "R1", Guarantee: "always fast"},
				{Ref: "R2", Guarantee: "always synchronous"},
			},
			Condition:             "under unbounded load",
			SupportedCondition:    "bounded queue",
			ExceptionalLimitation: "cannot satisfy both simultaneously",
			DirectCheck:           "counterexample trace",
		},
	}

	cases := []struct {
		name            string
		mutate          func(*ReadinessFacts)
		wantReady       bool
		wantOutcome     wf.Outcome
		wantG1          bool
		wantG2          bool
		wantG3          bool
		wantReasonSub   string
		wantFrictionSub string
		wantUnrec       int
	}{
		{
			name:        "clean_all_green",
			mutate:      func(*ReadinessFacts) {},
			wantReady:   true,
			wantOutcome: wf.Success,
			wantG1:      true,
			wantG2:      true,
			wantG3:      true,
		},
		{
			name:          "guard1_suite_failed",
			mutate:        func(f *ReadinessFacts) { f.SuiteGreen = false; f.SuiteError = "exit 1" },
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        false,
			wantG2:        true,
			wantG3:        true,
			wantReasonSub: "suite failed at branch tip: exit 1",
		},
		{
			name:          "guard1_build_failed",
			mutate:        func(f *ReadinessFacts) { f.BuildConfigured = true; f.BuildGreen = false },
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        false,
			wantG2:        true,
			wantG3:        true,
			wantReasonSub: "build failed at branch tip",
		},
		{
			name:          "guard2_reviewed_sha_not_ancestor",
			mutate:        func(f *ReadinessFacts) { f.ReviewedAncestor = false },
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        false,
			wantG3:        true,
			wantReasonSub: "not an ancestor of tip",
		},
		{
			name:          "guard2_roast_degraded",
			mutate:        func(f *ReadinessFacts) { f.RoastDegraded = true; f.RoastDegradedWhy = "reporter timeout" },
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        false,
			wantG3:        true,
			wantReasonSub: "code roast degraded: reporter timeout",
		},
		{
			name: "guard2_skipped_when_skip_code_roast",
			mutate: func(f *ReadinessFacts) {
				f.SkipCodeRoast = true
				f.RoastRan = false
				f.ReviewedSHA = ""
				f.ReviewedAncestor = false
			},
			wantReady:   true,
			wantOutcome: wf.Success,
			wantG1:      true,
			wantG2:      true,
			wantG3:      true,
		},
		{
			name: "guard3_open_blocking",
			mutate: func(f *ReadinessFacts) {
				f.OpenBlocking = []ReportFinding{{FindingID: "F1", Severity: SeverityBlocking, Location: "a.go:1", Claim: "nil bug"}}
			},
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        false,
			wantReasonSub: "1 Blocking finding(s) unresolved",
		},
		{
			name:          "guard3_panel_gaps",
			mutate:        func(f *ReadinessFacts) { f.PanelGaps = []string{"F2: missing judge votes"} },
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        false,
			wantReasonSub: "1 judge panel gap(s)/unverified finding(s)",
		},
		{
			name: "open_should_fix_partial",
			mutate: func(f *ReadinessFacts) {
				f.OpenShouldFix = []ReportFinding{{FindingID: "F3", Severity: SeverityShouldFix, Location: "b.go:9", Claim: "edge case"}}
			},
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        true,
			wantReasonSub: "1 Should-fix finding(s) unresolved",
		},
		{
			name:          "requirement_conflict_partial",
			mutate:        func(f *ReadinessFacts) { f.RequirementConflicts = []ReportedConflict{sampleConflict} },
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        true,
			wantReasonSub: "1 requirement conflict(s) unresolved",
		},
		{
			name: "spawn_graph_failed_or_dropped_partial",
			mutate: func(f *ReadinessFacts) {
				f.TaskGraphFailed = []string{"T2: blocked"}
				f.TaskGraphDropped = []string{"T3: upstream failed"}
			},
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        true,
			wantReasonSub: "TaskGraph had 1 failed and 1 dropped node(s)",
		},
		{
			name: "unrecovered_degraded_partial",
			mutate: func(f *ReadinessFacts) {
				f.Degraded = []wf.DegradedData{
					{Kind: wf.DegradedExhausted, Unit: "RoastDedupe", Cause: "bad json", Action: "fallback"},
					{Kind: wf.DegradedJoin, Unit: "TaskGraph", Cause: "short", Action: "joined"},
					{Kind: wf.DegradedOptional, Unit: "Preflight", Cause: "bd failed", Action: "continued"},
				}
			},
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        true,
			wantUnrec:     3,
			wantReasonSub: "unrecovered degraded (exhausted) on RoastDedupe",
		},
		{
			name:          "unreadable_status_json_partial",
			mutate:        func(f *ReadinessFacts) { f.StatusReadable = false; f.StatusReadError = "missing file" },
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        true,
			wantUnrec:     1,
			wantReasonSub: "status.json unreadable: missing file",
		},
		{
			name: "recovered_degraded_stays_ready_with_friction_only",
			mutate: func(f *ReadinessFacts) {
				f.Degraded = []wf.DegradedData{
					{Kind: wf.DegradedLost, Unit: "Scout#1", Cause: "orphan", Action: "reissued"},
					{Kind: wf.DegradedOrphan, Unit: "Scout#2", Cause: "dead", Action: "reclaimed"},
					{Kind: wf.DegradedEscalated, Unit: "Worker#1", Cause: "timeout", Action: "escalated"},
				}
			},
			wantReady:       true,
			wantOutcome:     wf.Success,
			wantG1:          true,
			wantG2:          true,
			wantG3:          true,
			wantUnrec:       0,
			wantFrictionSub: "[orphan] Scout#2: dead (action: reclaimed)",
		},
		{
			name: "final_fix_round_addressed_all_green",
			mutate: func(f *ReadinessFacts) {
				f.AddressedBlockingCount = 2
				f.AddressedShouldFixCount = 1
			},
			wantReady:   true,
			wantOutcome: wf.Success,
			wantG1:      true,
			wantG2:      true,
			wantG3:      true,
		},
		{
			name: "final_fix_round_failed_fix_task_partial",
			mutate: func(f *ReadinessFacts) {
				f.AddressedBlockingCount = 1
				f.FixTasksFailed = []string{"fix-r2-1: blocked"}
			},
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        true,
			wantReasonSub: "FixTasks had 1 failed and 0 dropped node(s)",
		},
		{
			name: "final_fix_round_dropped_fix_task_partial",
			mutate: func(f *ReadinessFacts) {
				f.AddressedShouldFixCount = 1
				f.FixTasksDropped = []string{"fix-r2-2: upstream failed"}
			},
			wantReady:     false,
			wantOutcome:   wf.Partial,
			wantG1:        true,
			wantG2:        true,
			wantG3:        true,
			wantReasonSub: "FixTasks had 0 failed and 1 dropped node(s)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := baseGreenFacts()
			tc.mutate(&facts)
			got := ComputeAssessment(facts)
			if got.Ready != tc.wantReady || got.Outcome != tc.wantOutcome {
				t.Errorf("Ready=%v Outcome=%v, want Ready=%v Outcome=%v (reasons=%v)",
					got.Ready, got.Outcome, tc.wantReady, tc.wantOutcome, got.Reasons)
			}
			if got.Guards.SuiteBuildGreen != tc.wantG1 || got.Guards.ReviewedAncestor != tc.wantG2 || got.Guards.ZeroBlockingGaps != tc.wantG3 {
				t.Errorf("Guards=%+v, want (%v, %v, %v)", got.Guards, tc.wantG1, tc.wantG2, tc.wantG3)
			}
			if got.UnrecoveredCount != tc.wantUnrec {
				t.Errorf("UnrecoveredCount=%d, want %d", got.UnrecoveredCount, tc.wantUnrec)
			}
			if tc.wantReasonSub != "" && !strings.Contains(strings.Join(got.Reasons, "\n"), tc.wantReasonSub) {
				t.Errorf("Reasons=%v, want substring %q", got.Reasons, tc.wantReasonSub)
			}
			if tc.wantFrictionSub != "" && !strings.Contains(strings.Join(got.Friction, "\n"), tc.wantFrictionSub) {
				t.Errorf("Friction=%v, want substring %q", got.Friction, tc.wantFrictionSub)
			}

			// RenderReport derives report.md, assessment.json, handoffMsg, handbackText from one immutable assessment.
			doc := RenderReport(facts, got)
			if doc.Assessment.Ready != got.Ready || doc.Assessment.Outcome != got.Outcome {
				t.Fatalf("ReportDocument altered assessment")
			}
			if !strings.HasPrefix(doc.ReportMarkdown, doc.StatusLine+"\n"+doc.OutcomeLine+"\n") {
				t.Errorf("report.md header mismatch:\n%s", doc.ReportMarkdown)
			}
			if !strings.Contains(doc.HandoffMsg, doc.StatusLine+"\n"+doc.OutcomeLine+"\n") {
				t.Errorf("handoffMsg disagrees with report status/outcome:\n%s", doc.HandoffMsg)
			}
			var decoded struct {
				Facts      ReadinessFacts      `json:"facts"`
				Assessment ReadinessAssessment `json:"assessment"`
			}
			if err := json.Unmarshal([]byte(doc.AssessmentJSON), &decoded); err != nil {
				t.Fatalf("assessment.json invalid JSON: %v", err)
			}
			if decoded.Assessment.StatusLine != got.StatusLine || decoded.Assessment.Outcome != got.Outcome || decoded.Assessment.Ready != got.Ready {
				t.Errorf("assessment.json disagrees with ComputeAssessment: got %+v vs %+v", decoded.Assessment, got)
			}
			if facts.AddressedBlockingCount > 0 || facts.AddressedShouldFixCount > 0 {
				if !strings.Contains(doc.ReportMarkdown, "(addressed in final fix round, not re-roasted)") {
					t.Errorf("report.md missing final-fix note when addressed counts=(%d,%d):\n%s",
						facts.AddressedBlockingCount, facts.AddressedShouldFixCount, doc.ReportMarkdown)
				}
			}
		})
	}
}
