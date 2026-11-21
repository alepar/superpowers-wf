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

// renderCoverageCanon is one `R<n> <outcome>` line per requirement.
func renderCoverageCanon(r CoverageCanonResult) string {
	var b strings.Builder
	for _, q := range r.Requirements {
		fmt.Fprintf(&b, "%s %s\n", q.ID, oneLine(q.Text))
	}
	return b.String()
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
	var b strings.Builder
	b.WriteString("requirements:\n")
	for _, m := range r.Requirements {
		ids := "(unmapped)"
		if len(m.Tasks) > 0 {
			ids = strings.Join(m.Tasks, ", ")
		}
		if m.ID == "R-new" {
			fmt.Fprintf(&b, "R-new: %s → %s\n", oneLine(m.Text), ids)
		} else {
			fmt.Fprintf(&b, "%s → %s\n", m.ID, ids)
		}
	}
	b.WriteString("\n")
	b.WriteString(renderCoverageFindingLines(r.Findings))
	for _, n := range r.NeedsSpec {
		fmt.Fprintf(&b, "NEEDS-SPEC: %s\n", oneLine(n))
	}
	return b.String()
}

// renderCoverageUnion is the deduped findings file.
func renderCoverageUnion(r CoverageUnionResult) string { return renderCoverageFindingLines(r.Findings) }

// coverageFileEffect writes a rendered coverage file atomically at path.
func coverageFileEffect(key wf.Key, path, content string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", scopePresentScript, "coverage-file", wf.PathText(path)).
		WithStdin(base64.StdEncoding.EncodeToString([]byte(content))).InTemplate(wf.Template("{workdir}")))
}
