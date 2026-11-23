package superauto

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The coverage round's files (canonical list, the two reviews, the findings
// file) are rendered here from the steps' typed results, in the line formats
// requirements-tally, coverage-divergence and the apply agent read. No agent
// writes them and no consumer parses agent prose.

// renderCoverageCanon keeps the requirement ID first for requirements-tally.
func renderCoverageCanon(r CoverageCanonResult) string {
	var b, archive strings.Builder
	for _, q := range r.Requirements {
		row := coverageRowText(q.Source, q.SourceRef, q.Text)
		if q.archived() {
			fmt.Fprintf(&archive, "# %s %s\n", q.ID, row)
			continue
		}
		fmt.Fprintf(&b, "%s %s\n", q.ID, row)
	}
	if archive.Len() > 0 {
		b.WriteString("# Archived requirements\n")
		b.WriteString(archive.String())
	}
	return b.String()
}

func coverageRowText(source, ref, text string) string {
	if source == "" {
		return oneLine(text)
	}
	return fmt.Sprintf("[%s: %s] %s", source, oneLine(ref), oneLine(text))
}

// renderCoverageFindingLines is `<TYPE> · <subject> · <evidence> | fix: <proposedFix>`
// per finding, or the single `# no findings` line.
func renderCoverageFindingLines(fs []CoverageFinding) string {
	if len(fs) == 0 {
		return "# no findings\n"
	}
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%s · %s · %s | fix: %s\n", f.Type, oneLine(f.subject()), oneLine(f.Evidence), oneLine(f.ProposedFix))
	}
	return b.String()
}

// renderCoverageReview is the `requirements:` block, then the findings and the
// NEEDS-SPEC lines.
func renderCoverageReview(r CoverageReviewResult) string {
	var b, archive strings.Builder
	b.WriteString("requirements:\n")
	for _, m := range r.Requirements {
		ids := "(unmapped)"
		if len(m.Tasks) > 0 {
			ids = strings.Join(m.Tasks, ", ")
		}
		if m.ID == "R-new" {
			row := coverageRowText(m.Source, m.SourceRef, m.Text)
			if retiredAbstractionSource(m.Source, m.SourceRef) {
				fmt.Fprintf(&archive, "# archived · R-new: %s → %s\n", row, ids)
				continue
			}
			fmt.Fprintf(&b, "R-new: %s → %s\n", row, ids)
		} else {
			fmt.Fprintf(&b, "%s → %s\n", m.ID, ids)
		}
	}
	b.WriteString("\n")
	b.WriteString(archive.String())
	b.WriteString(renderCoverageFindingLines(r.Findings))
	for _, n := range r.NeedsSpec {
		fmt.Fprintf(&b, "NEEDS-SPEC: %s\n", oneLine(n))
	}
	return b.String()
}

// renderCoverageUnion keeps draft-only findings in the record as comments.
// Apply and divergence process only the actionable lines. A real failure must
// be reported against its own accepted row, even if a draft artifact exposed it.
func renderCoverageUnion(r CoverageUnionResult, canon CoverageCanonResult) string {
	draft, archived := make(map[string]bool), make(map[string]bool)
	for _, q := range canon.Requirements {
		if q.archived() {
			archived[q.ID] = true
		} else if q.Source == coverageSourceDesign {
			draft[q.ID] = true
		}
	}
	var actionable, advisory, history []CoverageFinding
	for _, f := range r.Findings {
		if archived[f.Requirement] {
			history = append(history, f)
		} else if draft[f.Requirement] {
			advisory = append(advisory, f)
		} else {
			actionable = append(actionable, f)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# valid reviews: %d\n", r.Valid)
	b.WriteString(renderCoverageFindingLines(actionable))
	for _, f := range advisory {
		b.WriteString("# advisory · ")
		b.WriteString(renderCoverageFindingLines([]CoverageFinding{f}))
	}
	for _, f := range history {
		b.WriteString("# archived · ")
		b.WriteString(renderCoverageFindingLines([]CoverageFinding{f}))
	}
	return b.String()
}

// coverageFileEffect writes a rendered coverage file atomically at path.
func coverageFileEffect(key wf.Key, path, content string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", scopePresentScript, "coverage-file", wf.PathText(path)).
		WithStdin(base64.StdEncoding.EncodeToString([]byte(content))).InTemplate(wf.Template("{workdir}")))
}
