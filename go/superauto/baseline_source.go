package superauto

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	baselineSourceVersion = "baseline-source-v1"
	baselineCheckName     = "baseline-source-coverage-v1"
	baselineGoalLimit     = 256 * 1024
	baselineSpecLimit     = 512 * 1024
	baselinePageLimit     = 4 * 1024
)

type sourceSpan struct {
	Start, End int
}

func (s sourceSpan) text(goal string) string { return goal[s.Start:s.End] }

func sourceSpanID(index int) string { return "SRC-" + strconv.Itoa(index+1) }

var sourceListMarker = regexp.MustCompile(`^(?:[-+*]|[0-9]+[.)])`)

// baselineSourceSpans partitions the launch text without normalizing it.
// Spans hold byte offsets so wrapping and paged reads preserve the source.
func baselineSourceSpans(goal string) []sourceSpan {
	var spans []sourceSpan
	blockStart, blockEnd, blockQuote := -1, 0, 0
	fenceMark, fenceSize, fenceQuote := byte(0), 0, 0
	flush := func() {
		if blockStart >= 0 {
			spans = splitSourceBlock(spans, goal, blockStart, blockEnd)
			blockStart = -1
		}
	}
	for start := 0; start < len(goal); {
		end := start + strings.IndexAny(goal[start:], "\r\n")
		if end < start {
			end = len(goal)
		}
		next := end
		if next < len(goal) {
			next++
			if goal[end] == '\r' && next < len(goal) && goal[next] == '\n' {
				next++
			}
		}
		line := goal[start:end]
		body, quoteDepth := sourceLineBody(line)
		fence, size := sourceFence(body)
		switch {
		case fenceMark != 0:
			if fence == fenceMark && size >= fenceSize && quoteDepth == fenceQuote && strings.TrimSpace(body[size:]) == "" {
				fenceMark = 0
			} else {
				spans = appendSourceSpan(spans, goal, start, end)
			}
		case sourceFenceOpens(body, fence, size):
			flush()
			fenceMark, fenceSize, fenceQuote = fence, size, quoteDepth
		case strings.TrimSpace(body) == "":
			flush()
		default:
			heading := sourceHeading(body)
			if heading || sourceListPrefix(body) > 0 || blockStart >= 0 && quoteDepth != blockQuote {
				flush()
			}
			if blockStart < 0 {
				blockStart, blockQuote = start, quoteDepth
			}
			blockEnd = end
			if heading {
				flush()
			}
		}
		start = next
	}
	flush()
	return spans
}

func sourceLineBody(line string) (string, int) {
	var depth int
	for {
		line = strings.TrimLeftFunc(line, unicode.IsSpace)
		if !strings.HasPrefix(line, ">") {
			return line, depth
		}
		line = line[1:]
		depth++
	}
}

func sourceHeading(line string) bool {
	count := len(line) - len(strings.TrimLeft(line, "#"))
	return count > 0 && count <= 6 && sourceSpaceAt(line, count)
}

func sourceListPrefix(line string) int {
	marker := sourceListMarker.FindString(line)
	if marker != "" && sourceSpaceAt(line, len(marker)) {
		return len(marker)
	}
	return 0
}

func sourceFence(line string) (byte, int) {
	if len(line) == 0 || line[0] != '`' && line[0] != '~' {
		return 0, 0
	}
	index := markerRun(line, 0)
	if index < 3 {
		return 0, 0
	}
	return line[0], index
}

func sourceFenceOpens(line string, marker byte, size int) bool {
	if marker == 0 {
		return false
	}
	// A backtick info string cannot contain a backtick. Preserve a
	// leading same-line inline span as prose for either marker.
	tail := line[size:]
	return (marker != 96 || !strings.ContainsRune(tail, 96)) &&
		!strings.Contains(tail, strings.Repeat(string(marker), size))
}

func markerRun(s string, start int) int {
	end := start + 1
	for end < len(s) && s[end] == s[start] {
		end++
	}
	return end
}

func sourceSpaceAt(s string, offset int) bool {
	r, _ := utf8.DecodeRuneInString(s[offset:])
	return unicode.IsSpace(r)
}

func sourceTerminal(r rune) bool { return strings.ContainsRune(".?!…。？！．؟۔।॥։።", r) }

func sourceCloser(r rune) bool {
	return unicode.Is(unicode.Pe, r) || unicode.Is(unicode.Pf, r) || strings.ContainsRune("\"'`*_", r)
}

func splitSourceBlock(spans []sourceSpan, goal string, start, end int) []sourceSpan {
	block := goal[start:end]
	body, _ := sourceLineBody(block)
	scan := len(block) - len(body) + sourceListPrefix(body)
	pending := 0
	for scan < len(block) {
		r, size := utf8.DecodeRuneInString(block[scan:])
		if r == '`' {
			markEnd := markerRun(block, scan)
			if close := matchingBackticks(block, markEnd, markEnd-scan); close > 0 {
				scan = close
				continue
			}
			scan = markEnd
			continue
		}
		scan += size
		if !sourceTerminal(r) {
			continue
		}
		needsSpace := strings.ContainsRune(".?!…", r)
		for scan < len(block) {
			next, width := utf8.DecodeRuneInString(block[scan:])
			if !sourceTerminal(next) {
				break
			}
			needsSpace = needsSpace && strings.ContainsRune(".?!…", next)
			scan += width
		}
		for scan < len(block) {
			next, width := utf8.DecodeRuneInString(block[scan:])
			if !sourceCloser(next) {
				break
			}
			scan += width
		}
		if !needsSpace || scan == len(block) || sourceSpaceAt(block, scan) {
			spans = appendSourceSpan(spans, goal, start+pending, start+scan)
			pending = scan
		}
	}
	return appendSourceSpan(spans, goal, start+pending, end)
}

func matchingBackticks(block string, after, length int) int {
	for after < len(block) {
		start := strings.IndexByte(block[after:], '`')
		if start < 0 {
			break
		}
		start += after
		after = markerRun(block, start)
		if after-start == length {
			return after
		}
	}
	return 0
}

func appendSourceSpan(spans []sourceSpan, goal string, start, end int) []sourceSpan {
	raw := goal[start:end]
	left := strings.TrimLeftFunc(raw, unicode.IsSpace)
	text := strings.TrimRightFunc(left, unicode.IsSpace)
	if text == "" {
		return spans
	}
	start += len(raw) - len(left)
	return append(spans, sourceSpan{Start: start, End: start + len(text)})
}

const (
	requirementBaselineHeading = "## Requirement baseline"
	humanRequestHeading        = "### Human request"
	requirementsHeading        = "### Requirements"
	sourceDispositionsHeading  = "### Source spans without requirements"
	humanScopeHeading          = "### Human scope changes"
	baselineCitationField      = " · cites: "
)

var (
	baselineBRow        = regexp.MustCompile(`^- (B[1-9][0-9]*) · (.+)$`)
	baselineSRow        = regexp.MustCompile(`^- (S[1-9][0-9]*) · (.+)$`)
	baselineDisposition = regexp.MustCompile(`^- (SRC-[1-9][0-9]*) · (.+)$`)
)

type baselineBlock []string

// readBaselineBlocks recognizes one Markdown layout for v1 admission and
// indexing. Legacy indexing also recognizes the indented headings it accepted
// before v1. Fenced examples never participate in either path.
func readBaselineBlocks(spec string, legacy bool) []baselineBlock {
	var blocks []baselineBlock
	current := -1
	var fence byte
	var size, depth int
	for raw := range strings.SplitSeq(strings.ReplaceAll(spec, "\r\n", "\n"), "\n") {
		body, quoteDepth := sourceLineBody(raw)
		mark, run := sourceFence(body)
		if fence != 0 {
			if mark == fence && run >= size && quoteDepth == depth && strings.TrimSpace(body[run:]) == "" {
				fence = 0
			}
			continue
		}
		if sourceFenceOpens(body, mark, run) {
			fence, size, depth = mark, run, quoteDepth
			continue
		}
		line := strings.TrimSuffix(raw, "\r")
		if legacy {
			line = strings.TrimSpace(line)
		}
		switch {
		case line == requirementBaselineHeading:
			blocks = append(blocks, baselineBlock{})
			current = len(blocks) - 1
		case strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "# "):
			current = -1
		case current >= 0:
			blocks[current] = append(blocks[current], strings.TrimSuffix(raw, "\r"))
		}
	}
	return blocks
}

func normalizeBaselineQuote(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func baselineQuoteIsCited(goal, quote string, spans []sourceSpan, cited []int) bool {
	slices.Sort(cited)
	for at := 0; at < len(cited); {
		start, end := cited[at], cited[at]
		at++
		for at < len(cited) && cited[at] <= end+1 {
			end = cited[at]
			at++
		}
		source := goal[spans[start].Start:spans[end].End]
		if strings.Contains(normalizeBaselineQuote(source), normalizeBaselineQuote(quote)) {
			return true
		}
	}
	return false
}

func baselineLaunchIdentity(spec string) string {
	blocks := readBaselineBlocks(spec, false)
	if len(blocks) != 1 {
		return ""
	}
	var prefix []string
	for _, line := range blocks[0] {
		if line == humanScopeHeading {
			return baselineDigest(strings.Join(prefix, "\n"))
		}
		prefix = append(prefix, line)
	}
	return ""
}

type baselineAccounting struct {
	Missing  []int
	Problems []string
}

// accountBaselineSource checks the shape and coverage of the producer's
// attestation. It deliberately does not infer outcomes from prose.
func accountBaselineSource(goal, spec string) baselineAccounting {
	spans := baselineSourceSpans(goal)
	if len(spans) == 0 {
		return baselineAccounting{}
	}
	var result baselineAccounting
	issues := func(message string) { result.Problems = append(result.Problems, message) }
	blocks := readBaselineBlocks(spec, false)
	if len(blocks) != 1 {
		issues("expected exactly one Requirement baseline section")
	}
	section := ""
	nextHeading := 0
	headings := []string{humanRequestHeading, requirementsHeading, sourceDispositionsHeading, humanScopeHeading}
	rows := map[string]bool{}
	citations := map[string]bool{}
	dispositions := map[string]bool{}
	mark := func(set map[string]bool, id string) int {
		index, err := strconv.Atoi(strings.TrimPrefix(id, "SRC-"))
		if err != nil || index < 1 || index > len(spans) || id != sourceSpanID(index-1) {
			issues(fmt.Sprintf("unknown source span %q", id))
			return -1
		}
		set[id] = true
		return index - 1
	}
	none, noScope := false, false
	sourceLines := 0
	var request []string
	if len(blocks) != 0 {
		for _, line := range blocks[0] {
			switch {
			case strings.TrimSpace(line) == "":
				continue
			case strings.HasPrefix(line, "### "):
				section = line
				if nextHeading == len(headings) || line != headings[nextHeading] {
					issues(fmt.Sprintf("unexpected or duplicate baseline heading %q", line))
				} else {
					nextHeading++
				}
				continue
			}
			switch section {
			case "":
				sourceLines++
				if source, ok := strings.CutPrefix(line, "Source: "); !ok || strings.TrimSpace(source) == "" {
					issues("expected a nonempty Source line before the Human request heading")
				}
			case humanRequestHeading:
				if !strings.HasPrefix(line, "> ") {
					issues("Human request lines must begin with > and a space")
				} else {
					request = append(request, strings.TrimPrefix(line, "> "))
				}
			case requirementsHeading:
				match := baselineBRow.FindStringSubmatch(line)
				if match == nil {
					issues("each requirement must be a single physical B row at column zero")
					continue
				}
				if rows[match[1]] {
					issues("duplicate requirement row " + match[1])
				}
				rows[match[1]] = true
				at := strings.LastIndex(match[2], baselineCitationField)
				if at < 0 {
					issues(match[1] + " has no cites field")
					continue
				}
				body := match[2][:at]
				quote, quoted := baselineRowQuote(body)
				var cited []int
				for _, id := range strings.Split(match[2][at+len(baselineCitationField):], ",") {
					if index := mark(citations, strings.TrimSpace(id)); index >= 0 {
						cited = append(cited, index)
					}
				}
				switch {
				case !quoted:
					issues(match[1] + " must quote the person's words and name its source")
				case !baselineQuoteIsCited(goal, quote, spans, cited):
					issues(match[1] + " quote does not occur in its cited source spans")
				}
			case sourceDispositionsHeading:
				if line == "- none" && !none {
					none = true
					continue
				}
				match := baselineDisposition.FindStringSubmatch(line)
				if match == nil || strings.TrimSpace(match[2]) == "" {
					issues("each non-requirement disposition needs one source ID and a reason")
					continue
				}
				if dispositions[match[1]] {
					issues("duplicate disposition for " + match[1])
				}
				mark(dispositions, match[1])
			case humanScopeHeading:
				if line == "- none" && !noScope {
					noScope = true
				} else {
					issues("initial human scope changes must be - none until recorded by the person's approval path")
				}
			}
		}
	}

	if sourceLines != 1 {
		issues("the baseline needs exactly one Source line")
	}
	if !noScope {
		issues("write - none in initial Human scope changes")
	}
	if !none && len(dispositions) == 0 && len(citations) == len(spans) {
		issues("write - none in Source spans without requirements when every span is cited")
	}
	if nextHeading != len(headings) {
		issues("expected exactly one baseline with Human request, Requirements, Source spans without requirements and Human scope changes")
	}
	normalizeQuote := func(text string) string {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		return strings.TrimSuffix(strings.ReplaceAll(text, "\r", "\n"), "\n")
	}
	if strings.Join(request, "\n") != normalizeQuote(goal) {
		issues("the Human request quote differs from the frozen launch text")
	}
	if none && len(dispositions) > 0 {
		issues("use either - none or explicit non-requirement dispositions")
	}
	for index := range spans {
		id := sourceSpanID(index)
		switch {
		case citations[id] && dispositions[id]:
			issues(id + " is both cited and marked non-requirement")
		case !citations[id] && !dispositions[id]:
			result.Missing = append(result.Missing, index)
		}
	}
	return result
}

func baselineRowQuote(body string) (string, bool) {
	const delimiter = "\" · source: "
	end := strings.LastIndex(body, delimiter)
	if end <= 1 || body[0] != '"' || strings.TrimSpace(body[end+len(delimiter):]) == "" {
		return "", false
	}
	quote := body[1:end]
	return quote, strings.TrimSpace(quote) != ""
}

// requirementBaselineRows preserves the legacy leading row IDs and wrapped
// text. Source citations never enter the accepted requirement/scope index.
func requirementBaselineRows(spec string) []baselineAuthorityRow {
	blocks := readBaselineBlocks(spec, false)
	v1 := slices.ContainsFunc(blocks, func(block baselineBlock) bool {
		return slices.Contains(block, sourceDispositionsHeading)
	})
	if v1 && len(blocks) != 1 {
		return nil
	}
	if !v1 {
		blocks = readBaselineBlocks(spec, true)
	}
	var rows []baselineAuthorityRow
	seen := map[string]bool{}
	for _, block := range blocks {
		var pattern *regexp.Regexp
		row := -1
		for _, raw := range block {
			line := raw
			if !v1 {
				line = strings.TrimSpace(raw)
			}
			switch {
			case line == requirementsHeading:
				pattern, row = baselineBRow, -1
			case line == humanScopeHeading:
				pattern, row = baselineSRow, -1
			case strings.HasPrefix(line, "### "):
				pattern, row = nil, -1
			case pattern != nil:
				m := pattern.FindStringSubmatch(line)
				if m == nil {
					if !v1 && row >= 0 && line != "" && raw != strings.TrimLeft(raw, " \t") {
						rows[row].Text += " " + line
					} else {
						row = -1
					}
					continue
				}
				row = -1
				if !seen[m[1]] {
					if v1 && m[1][0] == 'S' && !recordedBaselineScopeRow(m[2]) {
						continue
					}
					seen[m[1]] = true
					row = len(rows)
					rows = append(rows, baselineAuthorityRow{ID: m[1], Text: m[2]})
				}
			}
		}
	}
	for index := range rows {
		row := &rows[index]
		if at := strings.LastIndex(row.Text, baselineCitationField); at != -1 && row.ID[0] == 'B' {
			row.Text = row.Text[:at]
		}
		if quote, ok := baselineRowQuote(row.Text); ok && row.ID[0] == 'B' {
			row.Text = quote
		}
	}
	return rows
}

type baselineAuthorityRow struct {
	ID, Text string
}

func recordedBaselineScopeRow(text string) bool {
	decision, source, found := strings.Cut(text, " · source: ")
	return found && strings.TrimSpace(decision) != "" && strings.TrimSpace(source) != ""
}
