package superauto

import (
	"encoding/json"
	"strings"
)

// ReportView: the reader's view of a rendered report (sw-y7pu slice 6d).
//
// Owns: <report>.view.json, written beside the final review and each roast
// report before the Markdown (FinalReviewViewPath, RoastReportViewPath). It
// carries what report-verdict's default, --keys and --complete modes and
// findings-ledger read: the kind, the verdict as the report shows it, the
// roast header facts, and each list section's items. The Markdown and the view
// are built from the same sections (reportDoc), so the two cannot disagree and
// no reader parses the Markdown of a report that has a view.
// Does not: apply a reader's rules. Which sections count, the `none` marker,
// the roast key cut at " — " and the caps stay in report-verdict, which applies
// them to the view exactly as to the Markdown (the equivalence test holds the
// two outputs equal over every renderer fixture).
// Extend by: a new list section is one more viewList in the renderer.
type ReportView struct {
	V        int              `json:"v"`
	Kind     string           `json:"kind"` // "final-review" | "roast"
	Verdict  string           `json:"verdict"`
	Header   *RoastViewHeader `json:"header,omitempty"`
	Sections []ViewSection    `json:"sections"`
}

// RoastViewHeader is the roast report's header facts findings-ledger reads:
// the inputs and delta lines' text (absent when the report has no delta
// line) and the verdict line's qualifiers.
type RoastViewHeader struct {
	Inputs     string   `json:"inputs"`
	Delta      *string  `json:"delta,omitempty"`
	Qualifiers []string `json:"qualifiers"`
}

// ViewSection is one `## <label>` list section and its items, in order; an
// empty section (rendered `- none`) has no items.
type ViewSection struct {
	Label string     `json:"label"`
	Items []ViewItem `json:"items"`
}

// ViewItem is one list item. Text is its Markdown as rendered: the first line
// without its `- ` marker, then its continuation lines. Line is the first
// line as literal text: what sink.Text escaped there, unescaped.
type ViewItem struct {
	Line string `json:"line"`
	Text string `json:"text"`
}

// viewList is a list section as the renderer builds it.
type viewList struct {
	label string
	items []ViewItem
}

// item is a list item: md is its rendered first line (no marker), literal
// the same line's literal text, and more its continuation lines.
func item(md, literal string, more ...string) ViewItem {
	return ViewItem{Line: literal, Text: strings.Join(append([]string{md}, more...), "\n")}
}

// write renders the section: its heading, then each item (`- none` when it
// has none).
func (s viewList) write(b *strings.Builder) {
	b.WriteString("\n## " + s.label + "\n")
	if len(s.items) == 0 {
		b.WriteString("- none\n")
	}
	for _, it := range s.items {
		b.WriteString("- " + it.Text + "\n")
	}
}

func viewSections(ss []viewList) []ViewSection {
	out := make([]ViewSection, len(ss))
	for i, s := range ss {
		items := s.items
		if items == nil {
			items = []ViewItem{}
		}
		out[i] = ViewSection{Label: s.label, Items: items}
	}
	return out
}

// textItem is a list item of one literal text value (mdItem's item).
func textItem(s string) ViewItem { return item(mdText(s), literalText(s)) }

// literalText is s as mdText's Markdown reads back: folded to one line, a NUL
// as U+FFFD (sink.Text's replacement; json.Marshal replaces invalid UTF-8 the
// same way, byte by byte).
func literalText(s string) string { return strings.ReplaceAll(oneLine(s), "\x00", "\uFFFD") }

// viewJSON is the view as the one line the write scripts put first.
func viewJSON(v ReportView) string {
	b, _ := json.Marshal(v)
	return string(b)
}
