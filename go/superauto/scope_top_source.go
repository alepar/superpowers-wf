package superauto

import (
	"bytes"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type scopeSourceLine struct {
	text  string
	known bool
}

func scopeReviewSourceLines(name string, data []byte) []scopeSourceLine {
	if !utf8.Valid(data) || bytes.ContainsRune(data, 0) {
		return nil
	}
	text := string(data)
	switch extension := path.Ext(name); extension {
	case ".go":
		if lines, ok := scopeGoOperative(data); ok {
			out := make([]scopeSourceLine, len(lines))
			for i, line := range lines {
				out[i] = scopeSourceLine{line, true}
			}
			return out
		}
	case ".js", ".mjs", ".cjs":
		return scopeJSLines(text)
	case ".sh", ".bash":
		return scopeShellLines(text)
	case ".md":
		return scopeMarkdownLines(text)
	default:
		first, _, _ := strings.Cut(text, "\n")
		if strings.HasPrefix(first, "#!") {
			switch {
			case strings.Contains(first, "bash"), strings.HasSuffix(first, "/sh"), strings.HasSuffix(first, " sh"):
				return scopeShellLines(text)
			case strings.Contains(first, "node"):
				return scopeJSLines(text)
			}
		}
	}
	return nil
}

func scopeJSLines(source string) []scopeSourceLine {
	clean := []byte(source)
	expression := true
	start := 0
	if strings.HasPrefix(source, "#!") {
		start = strings.IndexByte(source, '\n')
		if start < 0 {
			return scopeKnownLines(source)
		}
	}
	for i := start; i < len(source); i++ {
		switch ch := source[i]; ch {
		case ' ', '\t', '\n', '\r':
		case '\'', '"', '`':
			end := scopeJSStringEnd(source, i, ch)
			if end < 0 {
				return nil
			}
			i, expression = end, false
		case '/':
			if i+1 >= len(source) {
				continue
			}
			switch source[i+1] {
			case '/':
				end := strings.IndexByte(source[i:], '\n')
				if end < 0 {
					end = len(source) - i
				}
				scopeMask(clean[i : i+end])
				i += end - 1
			case '*':
				end := strings.Index(source[i+2:], "*/")
				if end < 0 {
					return nil
				}
				scopeMask(clean[i : i+end+4])
				i += end + 3
			default:
				if expression {
					end := scopeJSRegexpEnd(source, i)
					if end < 0 {
						return nil
					}
					i, expression = end, false
				} else {
					expression = true
				}
			}
		default:
			if scopeJSWord(ch) {
				start := i
				for i+1 < len(source) && scopeJSWord(source[i+1]) {
					i++
				}
				switch source[start : i+1] {
				case "case", "delete", "in", "instanceof", "of", "return", "throw", "typeof", "void", "yield":
					expression = true
				default:
					expression = false
				}
			} else {
				expression = strings.ContainsRune("({[=,:;!+*%&|^~?<>-", rune(ch))
			}
		}
	}
	return scopeKnownLines(string(clean))
}

func scopeJSWord(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' ||
		ch == '$' || ch == '_' || ch >= 128
}

// Template interpolation is supported when the interpolation contains no
// nested template or comment. In other cases the lexer cannot prove which
// bytes are operative and leaves the file unresolved.
func scopeJSStringEnd(source string, i int, quote byte) int {
	for i++; i < len(source); i++ {
		switch {
		case source[i] == '\\':
			i++
		case source[i] == quote:
			return i
		case source[i] == '\n' && quote != '`':
			return -1
		case quote == '`' && strings.HasPrefix(source[i:], "${"):
			depth := 1
			i += 2
			for ; i < len(source) && depth != 0; i++ {
				switch c := source[i]; c {
				case '{':
					depth++
				case '}':
					depth--
				case '\'', '"':
					i = scopeJSStringEnd(source, i, c)
					if i < 0 {
						return -1
					}
				case '`', '/':
					return -1
				}
			}
			i--
		}
	}
	return -1
}

func scopeJSRegexpEnd(source string, i int) int {
	class := false
	for i++; i < len(source); i++ {
		switch source[i] {
		case '\n':
			return -1
		case '\\':
			i++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return i
			}
		}
	}
	return -1
}

func scopeMask(text []byte) {
	for i, ch := range text {
		if ch != '\n' {
			text[i] = ' '
		}
	}
}

func scopeKnownLines(text string) []scopeSourceLine {
	lines := strings.Split(text, "\n")
	out := make([]scopeSourceLine, len(lines))
	for i, line := range lines {
		out[i] = scopeSourceLine{line, true}
	}
	return out
}

func scopeShellLines(source string) []scopeSourceLine {
	lines := scopeKnownLines(source)
	var quote byte
	var heredoc string
	for i := range lines {
		line := lines[i].text
		if heredoc != "" {
			lines[i].known = false
			if strings.TrimLeft(line, "\t") == heredoc {
				heredoc = ""
			}
			continue
		}
		tokenStart := quote == 0
		for j := 0; j < len(line); j++ {
			switch ch := line[j]; {
			case ch == '\\' && quote != '\'':
				j++
				tokenStart = false
			case quote != 0:
				if ch == quote {
					quote = 0
				}
				if quote == '"' && strings.HasPrefix(line[j:], "$(") {
					// Shell words inside command substitution have a separate
					// lexical context. Disallow its ambiguous source line.
					lines[i].known = false
				}
			case ch == '\'' || ch == '"' || ch == '`':
				quote = ch
				tokenStart = false
			case ch == '#' && tokenStart:
				if i != 0 || !strings.HasPrefix(line, "#!") {
					lines[i].text = line[:j]
				}
				j = len(line)
			case strings.HasPrefix(line[j:], "<<<"):
				j += 2
				tokenStart = true
			case strings.HasPrefix(line[j:], "<<"):
				rest := strings.TrimSpace(strings.TrimPrefix(line[j+2:], "-"))
				word := strings.Fields(rest)
				if len(word) == 0 {
					return nil
				}
				heredoc = strings.Trim(word[0], "'\"")
				if heredoc == "" || strings.ContainsAny(heredoc, "|<>&;()") {
					return nil
				}
				j = len(line)
			default:
				tokenStart = strings.ContainsRune(" \t;|&()", rune(ch))
			}
		}
	}
	if quote != 0 || heredoc != "" {
		return nil
	}
	return lines
}

// Historical prose outside an explicit contract heading needs a human or
// sealed projection. Known narrative headings redact their full section.
func scopeMarkdownLines(source string) []scopeSourceLine {
	return scopeMarkdownLinesIn(source, "")
}

// scopeSpecMarkdownLines projects a run's design spec. The spec is product
// data, so a section under a heading outside the known vocabulary is contract
// text rather than unknown prose: its author chose the heading, and only the
// Goal and Requirement baseline headings are prescribed (r21-terra: a fix to
// "## Decisions and alternatives" was quarantined as unprojectable).
func scopeSpecMarkdownLines(source string) []scopeSourceLine {
	return scopeMarkdownLinesIn(source, "contract")
}

func scopeMarkdownLinesIn(source, fallback string) []scopeSourceLine {
	lines := scopeKnownLines(source)
	var headings []string
	htmlComment := false
	for i := range lines {
		line := strings.TrimSpace(lines[i].text)
		if htmlComment || strings.HasPrefix(line, "<!--") {
			htmlComment = !strings.Contains(line, "-->")
			lines[i].text = ""
			continue
		}
		if line == "" {
			continue
		}
		if strings.Contains(line, "<!--") {
			lines[i].known = false
			continue
		}
		if hash, heading, ok := strings.Cut(line, " "); ok && strings.Trim(hash, "#") == "" {
			level := len(hash)
			if level <= len(headings) {
				headings = headings[:level-1]
			}
			for len(headings) < level-1 {
				headings = append(headings, "")
			}
			headings = append(headings, strings.ToLower(strings.TrimSpace(heading)))
		}
		mode := ""
		if len(headings) != 0 {
			mode = fallback
		}
		for _, heading := range headings {
			switch heading {
			case "background", "rationale", "context", "problem", "problem description", "main challenges", "requirement baseline":
				mode = "redact"
			case "goal", "scope", "out of scope", "functional contract", "requirements", "inputs", "output contract", "output", "behavior", "acceptance", "acceptance criteria", "test plan", "testing", "procedure":
				if mode != "redact" {
					mode = "contract"
				}
			default:
				if fallback != "" && slices.ContainsFunc(strings.FieldsFunc(heading, func(r rune) bool { return !unicode.IsLetter(r) }), func(word string) bool {
					return slices.Contains([]string{"background", "rationale", "motivation", "problem", "problems", "challenges"}, word)
				}) {
					mode = "redact"
				}
			}
		}
		switch mode {
		case "redact":
			lines[i].text = ""
		case "contract":
			lower := strings.ToLower(line)
			if strings.Contains(lower, "because ") || strings.Contains(lower, "rationale:") || strings.Contains(lower, "we chose") {
				lines[i].known = false
			}
		default:
			lines[i].known = strings.HasPrefix(line, "# ")
		}
	}
	if htmlComment {
		return nil
	}
	return lines
}
