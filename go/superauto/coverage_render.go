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

// lineField is s as one field of a line format this workflow's scripts and
// agents split on its own delimiters (` · `, ` | `): whitespace folded to one
// line (a field is one line, and its identity ignores layout), then %, the
// middle dot and | percent-encoded, so no value can add or end a field. The
// encoding is injective, so a reader that only compares fields
// (coverage-divergence) needs no decoding; one that shows a field decodes the
// %XX escapes.
func lineField(s string) string { return lineFieldEscaper.Replace(oneLine(s)) }

var lineFieldEscaper = strings.NewReplacer("%", "%25", "·", "%C2%B7", "|", "%7C")

// listField is lineField for one element of a `, `-separated list: the comma
// is percent-encoded too.
func listField(s string) string { return strings.ReplaceAll(lineField(s), ",", "%2C") }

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

func coverageRowText(source CoverageSource, ref, text string) string {
	if source == "" {
		return oneLine(text)
	}
	return fmt.Sprintf("[%s: %s] %s", source, oneLine(ref), oneLine(text))
}

// renderCoverageFindingLines is `<TYPE> · <subject> · <evidence> | fix: <proposedFix>`
// per finding, with provenance after the fix, or the single `# no findings` line.
// Each field is a lineField, so no value adds or ends a field.
func renderCoverageFindingLines(fs []CoverageFinding) string {
	return renderCoverageFindings(fs, nil)
}

func renderCoverageFindings(fs []CoverageFinding, canon map[string]CoverageRequirement) string {
	if len(fs) == 0 {
		return "# no findings\n"
	}
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%s · %s · %s | fix: %s", f.Type, lineField(f.subject()), lineField(f.Evidence), lineField(f.ProposedFix))
		q, found := canon[f.Requirement]
		if !found && f.BaselineRow != "" {
			q.Source, q.SourceRef = "human", f.BaselineRow
		}
		writeCoverageAttestation(&b, q.Source, q.SourceRef, f.Claim, f.HumanQuote)
		b.WriteByte('\n')
	}
	return b.String()
}

func writeCoverageAttestation(b *strings.Builder, source CoverageSource, ref string, claim CoverageClaim, quote string) {
	if quote == "" {
		return
	}
	if claim != "" {
		fmt.Fprintf(b, " | claim: %s", claim)
	}
	provenance := "unverified"
	if source != "" {
		provenance = fmt.Sprintf("[%s: %s]", source, oneLine(ref))
	}
	fmt.Fprintf(b, " | source: %s | human quote: %q", provenance, quote)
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
			m = recordCoverageProposal(m)
			row := coverageRowText(m.Source, m.SourceRef, m.Text)
			if retiredAbstractionSource(m.Source, m.SourceRef) {
				fmt.Fprintf(&archive, "# archived · R-new: %s → %s", row, ids)
				writeCoverageAttestation(&archive, m.Source, m.SourceRef, m.Claim, m.HumanQuote)
				archive.WriteByte('\n')
				continue
			}
			fmt.Fprintf(&b, "R-new: %s → %s", row, ids)
			writeCoverageAttestation(&b, m.Source, m.SourceRef, m.Claim, m.HumanQuote)
			b.WriteByte('\n')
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
func renderCoverageUnion(r CoverageUnionResult, canon CoverageCanonResult, reviews ...CoverageReviewResult) string {
	canonical := make(map[string]CoverageRequirement, len(canon.Requirements))
	for _, q := range canon.Requirements {
		canonical[q.ID] = q
	}
	type slot struct{ kind, subject string }
	attestations := make(map[slot]CoverageFinding)
	for _, review := range reviews {
		for _, f := range review.Findings {
			key := slot{f.Type, f.subject()}
			if f.HumanQuote != "" && attestations[key].HumanQuote == "" {
				attestations[key] = f
			}
		}
	}
	var actionable, advisory, history []CoverageFinding
	for _, f := range r.Findings {
		if f.HumanQuote == "" {
			attestation := attestations[slot{f.Type, f.subject()}]
			f.Claim, f.HumanQuote = attestation.Claim, attestation.HumanQuote
		}
		q := canonical[f.Requirement]
		if q.archived() {
			history = append(history, f)
		} else if q.Source == coverageSourceDesign {
			advisory = append(advisory, f)
		} else {
			actionable = append(actionable, f)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# valid reviews: %d\n", r.Valid)
	b.WriteString(renderCoverageFindings(actionable, canonical))
	for _, f := range advisory {
		b.WriteString("# advisory · ")
		b.WriteString(renderCoverageFindings([]CoverageFinding{f}, canonical))
	}
	for _, f := range history {
		b.WriteString("# archived · ")
		b.WriteString(renderCoverageFindings([]CoverageFinding{f}, canonical))
	}
	proposals := make(map[string]bool)
	for _, review := range reviews {
		for _, m := range review.Requirements {
			if m.ID != "R-new" || retiredAbstractionSource(m.Source, m.SourceRef) {
				continue
			}
			m = recordCoverageProposal(m)
			var row strings.Builder
			fmt.Fprintf(&row, "# proposal · %s", coverageRowText(m.Source, m.SourceRef, m.Text))
			writeCoverageAttestation(&row, m.Source, m.SourceRef, m.Claim, m.HumanQuote)
			if line := row.String(); !proposals[line] {
				proposals[line] = true
				b.WriteString(line)
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// recordCoverageProposal supplies provenance for a proposal with neither a source
// nor an attestation. The collected quote alone never changes an established source.
func recordCoverageProposal(m CoverageMapping) CoverageMapping {
	if m.Source == "" && m.HumanQuote == "" {
		m.Source, m.SourceRef = coverageSourceDesign, "coverage proposal"
	}
	return m
}

// coverageFileEffect writes a rendered coverage file atomically at path.
func coverageFileEffect(key wf.Key, path, content string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", scopePresentScript, "coverage-file", wf.PathText(path)).
		WithStdin(base64.StdEncoding.EncodeToString([]byte(content))).InTemplate(wf.Template("{workdir}")))
}
