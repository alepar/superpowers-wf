package superauto

import (
	"slices"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
)

// A finding's paths are the repository files it is about, typed where its
// scouts name them and carried with it into the report and the ledger
// (sw-tagk). Its location is prose for the reader: no decision about where a
// finding is reads a path out of it.

// addPaths is paths with each of more appended once, in order.
func addPaths(paths, more []form.Of[form.RepoPath]) []form.Of[form.RepoPath] {
	for _, p := range more {
		if !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

// unionPaths is the paths of a dedupe group's members, each once.
func unionPaths(members []RoastRawFinding) []form.Of[form.RepoPath] {
	var out []form.Of[form.RepoPath]
	for _, m := range members {
		out = addPaths(out, m.Paths)
	}
	return out
}

// pathsExcluded reports a finding whose every path is under ReviewExcludes
// (and not in a summarized root). A finding with no paths is never
// excluded: where it is was not said in a form anything can read.
func pathsExcluded(paths []form.Of[form.RepoPath]) bool {
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		if !findingExcluded(p.String()) {
			return false
		}
	}
	return true
}

// pathStrings is paths as plain strings, for records that hold them so.
func pathStrings(paths []form.Of[form.RepoPath]) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = p.String()
	}
	return out
}

// FindingLines is a line range a finding cites in one file: start through
// end, 1-based and inclusive (end is start for one line).
type FindingLines struct {
	Path  form.Of[form.RepoPath] `json:"path" description:"Repository-relative file path cited by the finding (a path from paths)."`
	Start int                    `json:"start" description:"First cited line number, 1-based and inclusive."`
	End   int                    `json:"end" description:"Last cited line number, 1-based and inclusive (equals start for one line)."`
}

// covers reports whether the range holds line n of path p.
func (l FindingLines) covers(p string, n int) bool {
	end := max(l.End, l.Start)
	return l.Path.String() == p && n >= l.Start && n <= end
}

// addLines is lines with each of more appended once, in order.
func addLines(lines, more []FindingLines) []FindingLines {
	for _, l := range more {
		if !slices.Contains(lines, l) {
			lines = append(lines, l)
		}
	}
	return lines
}

// unionLines is the line ranges of a dedupe group's members, each once.
func unionLines(members []RoastRawFinding) []FindingLines {
	var out []FindingLines
	for _, m := range members {
		out = addLines(out, m.Lines)
	}
	return out
}

// repoPath is s as a RepoPath; s is a literal the program knows to be one.
func repoPath(s string) form.Of[form.RepoPath] { return form.MustParse[form.RepoPath](s) }
