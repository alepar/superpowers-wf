package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type productCritiquePrepOut struct {
	Round              string     `json:"round"`
	CritiqueMode       RoastDepth `json:"critiqueMode"`
	SpecPath           string     `json:"specPath"`
	SuiteCommand       string     `json:"suiteCommand"`
	BuildCommand       string     `json:"buildCommand,omitempty"`
	PriorSummary       string     `json:"priorSummary,omitempty"`
	PriorDefects       string     `json:"priorDefects,omitempty"`
	PriorPolishSummary string     `json:"priorPolishSummary,omitempty"`
}

type productPolishPrepOut struct {
	Round           string `json:"round"`
	PolishWorktree  string `json:"polishWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir         string `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	PolishBranch    string `json:"polishBranch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	BaseSHA         string `json:"baseSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	SpecPath        string `json:"specPath"`
	SuiteCommand    string `json:"suiteCommand"`
	BuildCommand    string `json:"buildCommand,omitempty"`
	CritiqueSummary string `json:"critiqueSummary"`
	DefectsSummary  string `json:"defectsSummary"`
}

type productPolishLandOut struct {
	Round          string `json:"round"`
	Head           string `json:"head" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	PolishWorktree string `json:"polishWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir        string `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
}

type productCritiqueExitOut struct {
	SkipCodeRoast bool   `json:"skipCodeRoast"`
	Workdir       string `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
}

func validateProductCritique(o ProductCritiqueOutput) error {
	switch o.Verdict {
	case "pass", "revise":
	default:
		return fmt.Errorf("verdict must be pass or revise")
	}
	summary := strings.TrimSpace(o.Summary)
	if summary == "" {
		return fmt.Errorf("summary is required")
	}
	if o.Verdict == "pass" {
		if len(summary) < 20 {
			return fmt.Errorf("pass summary must cite the concrete end-to-end checks actually executed")
		}
	}
	if o.Verdict == "revise" && len(o.Defects) == 0 {
		return fmt.Errorf("defects must be non-empty when verdict is revise")
	}
	for i, d := range o.Defects {
		normSev := strings.TrimSpace(string(d.Severity))
		if o.Verdict == "pass" && (strings.EqualFold(normSev, string(SeverityBlocking)) || strings.EqualFold(normSev, string(SeverityShouldFix))) {
			return fmt.Errorf("defect[%d]: verdict pass cannot include Blocking or Should-fix defects", i)
		}
		switch d.Severity {
		case SeverityBlocking, SeverityShouldFix, SeverityNit:
		default:
			return fmt.Errorf("defect[%d]: severity must be Blocking, Should-fix, or Nit", i)
		}
		if strings.TrimSpace(d.Area) == "" {
			return fmt.Errorf("defect[%d]: area is required", i)
		}
		if strings.TrimSpace(d.Observed) == "" {
			return fmt.Errorf("defect[%d]: observed is required", i)
		}
		if strings.TrimSpace(d.Expected) == "" {
			return fmt.Errorf("defect[%d]: expected is required", i)
		}
		if strings.TrimSpace(d.FixGuidance) == "" {
			return fmt.Errorf("defect[%d]: fixGuidance is required", i)
		}
	}
	return nil
}

func productDefectsToFindings(defects []ProductDefect) (blocking, shouldFix []ReportFinding) {
	for _, d := range defects {
		f := ReportFinding{
			Severity: d.Severity,
			Location: strings.TrimSpace(d.Area),
			Claim:    fmt.Sprintf("[ProductCritique] %s (expected: %s)", strings.TrimSpace(d.Observed), strings.TrimSpace(d.Expected)),
			Evidence: strings.TrimSpace(d.FixGuidance),
			Paths:    d.Paths,
		}
		switch {
		case strings.EqualFold(strings.TrimSpace(string(d.Severity)), string(SeverityBlocking)):
			f.Severity = SeverityBlocking
			blocking = append(blocking, f)
		case strings.EqualFold(strings.TrimSpace(string(d.Severity)), string(SeverityShouldFix)):
			f.Severity = SeverityShouldFix
			shouldFix = append(shouldFix, f)
		}
	}
	return blocking, shouldFix
}

func productCritiqueCheck() wf.Check[ProductCritiqueOutput] {
	validPass := ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran end-to-end checks on normal, edge, and invalid inputs; all outputs and exit codes matched GOAL.",
		Defects: []ProductDefect{},
	}
	return wf.Checkf("product-critique-output", func(o ProductCritiqueOutput, _ wf.Ctx) error {
		return validateProductCritique(o)
	}).
		Accepts(validPass).
		Refuses(ProductCritiqueOutput{Verdict: "revise", Summary: "Needs fixes."}, "defects must be non-empty when verdict is revise")
}

func validateProductPolish(o ProductPolishOutput) error {
	if !o.TestsPassed {
		return fmt.Errorf("testsPassed must be true")
	}
	if strings.TrimSpace(o.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	return nil
}

func productPolishCheck() wf.Check[ProductPolishOutput] {
	exampleSHA := "0123456789abcdef0123456789abcdef01234567"
	return wf.Checkf("product-polish-output", func(o ProductPolishOutput, _ wf.Ctx) error {
		return validateProductPolish(o)
	}).
		Accepts(ProductPolishOutput{Head: exampleSHA, TestsPassed: true, Summary: "Fixed defects and verified end-to-end."}).
		Refuses(ProductPolishOutput{Head: exampleSHA, TestsPassed: false, Summary: "Fixed defects."}, "testsPassed must be true")
}

func formatProductDefects(defects []ProductDefect) string {
	if len(defects) == 0 {
		return "none"
	}
	var b strings.Builder
	for i, d := range defects {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "%d. [%s] %s\n   Observed: %s\n   Expected: %s\n   Fix guidance: %s",
			i+1, d.Severity, strings.TrimSpace(d.Area), strings.TrimSpace(d.Observed), strings.TrimSpace(d.Expected), strings.TrimSpace(d.FixGuidance))
		if len(d.Paths) > 0 {
			paths := make([]string, len(d.Paths))
			for j, p := range d.Paths {
				paths[j] = p.String()
			}
			fmt.Fprintf(&b, "\n   Paths: %s", strings.Join(paths, ", "))
		}
	}
	return b.String()
}
