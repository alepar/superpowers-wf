package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/scanner"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Pin a complete, zero-context diff to full commit identities. The patch is
// observed before dispatch and before release so a moved head cannot use it.
// The trees scopePatchExcludes names are never diffed whole: the import-trees
// script reports each imported tree under a summarized root (its root, import
// commit, counts and the files the run patched), length-framed after the
// patch, and appends each patched file's diff against its baseline to the
// patch (sw-esqo, sw-d3yv, sw-n892). Upstream baseline blobs the repository
// lacks follow the patch's own blobs, in the same framing.
const topReviewPatchScript = `set -euo pipefail
export LC_ALL=C
head=$(git rev-parse --verify HEAD)
base=$(git merge-base -- "$1" "$head")
trees_script=$2
declared=$3
shift 3
excludes=()
while [ "$1" != -- ]; do excludes+=(":(top,exclude,glob)$1"); shift; done
shift
roots=("$@")
patch=$(git -c core.quotePath=false diff --no-color --no-ext-diff --no-textconv --no-renames --full-index --unified=0 "$base" "$head" -- . "${excludes[@]}")
trees=$(bash "$trees_script" trees --declared-dir "$declared" "$base" "$head" "${roots[@]}")
frames=$(mktemp)
trap 'rm -f "$frames"' EXIT
patched=$(bash "$trees_script" diff --declared-dir "$declared" --unified 0 --blobs "$frames" "$base" "$head" "${roots[@]}")
if [ -n "$patched" ]; then patch=${patch:+$patch$'\n'}$patched; fi
printf '%s\n%s\n%d\n%s\n%d\n%s\n' "$base" "$head" "${#patch}" "$patch" "${#trees}" "$trees"
printf '%s\n' "$patch" |
  sed -nE 's/^index ([a-f0-9]+)\.\.([a-f0-9]+)( [0-7]+)?$/\1\n\2/p' |
  sort -u | sed -E '/^0+$/d' |
  git cat-file --batch-check='%(objectname) %(objecttype) %(objectsize)' |
  awk '$2 == "blob" && $3 <= 1048576 { print $1 }' |
  git cat-file --batch
cat "$frames"
`

// importTreesScript is the import-trees script every review consumer runs.
const importTreesScript = "{assets}/super-code/scripts/import-trees"

// importPatchedDir holds the patched files tasks declared, one JSON file per
// task: {"patched":[path,...]}.
const importPatchedDir = "import-patched"

// scopePatchExcludes is the part of ReviewExcludes the scope patch leaves
// out: every glob but evidence/**, whose files the grader sees as unknown.
func scopePatchExcludes() []string {
	var out []string
	for _, g := range ReviewExcludes {
		if !scopePatchEvidence(g) {
			out = append(out, g)
		}
	}
	return out
}

// scopePatchArgs is the patch script's argv after $0: the base, the
// import-trees script, the declared-patches directory, the excluded globs,
// "--", then the summarized roots.
func scopePatchArgs(base string) []string {
	return slices.Concat([]string{base, importTreesScript, inRecords(importPatchedDir)}, scopePatchExcludes(), []string{"--"}, ScopeSummaryRoots)
}

func scopeReviewPatch() wf.Observation[shell.Result] {
	argv := slices.Concat([]string{"bash", "-c", topReviewPatchScript, "scope-review-patch"}, scopePatchArgs("{base}"))
	return shell.Observe(shell.Run(argv...).In("{integrationWorktree}"))
}

type scopedReviewSource struct {
	Base         string `json:"scopedReviewBase"`
	Head         string `json:"scopedReviewHead"`
	ReviewSHA256 string `json:"scopedReviewSHA256"`
}

const scopedReviewSourcePath = "scope-first-final-review.json"

func observeScopedReviewSource() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", receiptReadScript, "scope-final-review-source", inRecords(scopedReviewSourcePath)))
}

func scopedReviewSourceEffect(source scopedReviewSource) wf.Effect {
	raw, _ := json.Marshal(source)
	return coverageFileEffect(wf.KeyOf("scope-final-review-source", source.Head), inRecords(scopedReviewSourcePath), string(raw)+"\n")
}

func topScopeReview(c wf.Ctx, read, recorded wf.Observation[shell.Result], code CodeResult, out ScopeGradeInput) ScopeGradeInput {
	r, err := wf.Observed(c, read)
	if err != nil || r.Exit != 0 {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultPatch)
		return out
	}
	patch, err := topScopeObservationText(r)
	if err != nil {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultPatch)
		return out
	}
	base, head, diff, report, blobs, parsed := decodeTopReviewPatch(patch)
	record, recordErr := wf.Observed(c, recorded)
	var source scopedReviewSource
	if !parsed || base == "" || head == "" || head != out.Head || recordErr != nil || record.Exit != 0 ||
		json.Unmarshal([]byte(record.Stdout), &source) != nil || source.Base != base || source.Head != head ||
		code.InvocationID != "code" || code.ReviewResult == nil || code.Review.Path == "" ||
		source.ReviewSHA256 != topScopeDigest(*code.ReviewResult) {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultReviewReceipt)
		return out
	}
	out.Binding = topScopeDigest(struct {
		Base, Head, Patch string
		Review            *FinalReview
	}{base, head, scopePatchDigest(diff, report), code.ReviewResult})
	hunks, incomplete := topScopeHunks(diff, blobs)
	summaries, trees, unread := scopeSummaryHunks(report)
	hunks = append(hunks, summaries...)
	out.Current.Diff = hunks
	out.UnresolvedIDs = append(out.UnresolvedIDs, incomplete...)
	out.UnresolvedIDs = append(out.UnresolvedIDs, unread...)
	failures := map[string][]string{}
	observed := map[string]bool{}
	for _, finding := range code.ReviewResult.Findings {
		id := finding.LedgerID
		if id == "" {
			id = "final-review:" + topScopeDigest(FindingKey(finding.Path, finding.Title))[:12]
		}
		// A finding inside an imported tree fails that tree's summary, unless
		// it is on a patched file, which has its own hunks.
		failed := scopeSummaryPath(trees, finding.Path)
		failures[failed] = append(failures[failed], id)
		// A review finding names its file in a typed field (Path), checked
		// as a clean repository path above.
		var paths []form.Of[form.RepoPath]
		if p, err := form.Parse[form.RepoPath](finding.Path); err == nil {
			paths = append(paths, p)
		}
		work := topScopeObservedFix(finding.Obligation, paths)
		if observed[id] || work == nil || len(work.Paths) != 1 ||
			strings.TrimSpace(work.Actual) == "" || strings.TrimSpace(work.Expected) == "" {
			continue
		}
		file := work.Paths[0]
		clean := path.Clean(file)
		if clean != file || clean == "." || clean == ".." || path.IsAbs(clean) ||
			strings.HasPrefix(clean, "../") || reviewHidden(trees, clean) {
			continue
		}
		observed[id] = true
		work.ID = id
		work.Operation = "observe an integrated review finding"
		work.FindingIDs = []string{id}
		out.Current.Plan = append(out.Current.Plan, *work)
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{
			ID: "review-finding:" + id, TaskIDs: []string{id}, FailureIDs: []string{id},
		})
	}
	linked := map[string]bool{}
	for _, hunk := range hunks {
		linked[hunk.Path] = true
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{
			ID: hunk.ID, HunkIDs: []string{hunk.ID}, FailureIDs: failures[hunk.Path],
		})
	}
	var outstanding []string
	for file, ids := range failures {
		if !linked[file] {
			outstanding = append(outstanding, ids...)
		}
	}
	slices.Sort(outstanding)
	if len(outstanding) > 0 {
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{ID: "review-failures-outside-diff", FailureIDs: slices.Compact(outstanding)})
	}
	// The observed review work is what a redirect here can partition, so a
	// redirect is expressible (sw-cl86). The checkpoint is advisory: the
	// roast goes on and what the grader asked is reported as open.
	out.Next = slices.Clone(out.Current.Plan)
	return out
}

var scopePatchRange = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
var scopePatchIndex = regexp.MustCompile(`^index ([a-f0-9]+)\.\.([a-f0-9]+)(?: [0-7]+)?$`)

// decodeTopReviewPatch validates length-framed Git output, including the
// import-trees report and the full before and after source blobs needed to
// distinguish comments from code.
func decodeTopReviewPatch(input string) (base, head, diff, report string, blobs map[string][]byte, ok bool) {
	base, input, ok = strings.Cut(input, "\n")
	if !ok {
		return
	}
	head, input, ok = strings.Cut(input, "\n")
	if !ok {
		return
	}
	framed := func() (string, bool) {
		sizeText, rest, ok := strings.Cut(input, "\n")
		size, err := strconv.Atoi(sizeText)
		if !ok || err != nil || size < 0 || size >= len(rest) || rest[size] != '\n' {
			return "", false
		}
		input = rest[size+1:]
		return rest[:size], true
	}
	if diff, ok = framed(); !ok {
		return "", "", "", "", nil, false
	}
	if report, ok = framed(); !ok {
		return "", "", "", "", nil, false
	}
	blobs = map[string][]byte{}
	for input != "" {
		var header string
		header, input, ok = strings.Cut(input, "\n")
		fields := strings.Fields(header)
		if !ok || len(fields) != 3 || fields[1] != "blob" {
			return "", "", "", "", nil, false
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size >= len(input) || input[size] != '\n' {
			return "", "", "", "", nil, false
		}
		blobs[fields[0]] = []byte(input[:size])
		input = input[size+1:]
	}
	return base, head, diff, report, blobs, true
}

// scopeSummaryHunks reduces the import-trees report to one hunk per changed
// imported tree: its root, import commit, counts and how far it was
// reproduced, never its text. Its patched files are graded from their own
// hunks in the patch. A report it cannot read leaves one ID unresolved.
func scopeSummaryHunks(report string) ([]ScopeGradeHunk, []ImportTree, []string) {
	trees, err := decodeImportTrees(report)
	if err != nil {
		return nil, nil, []string{"summary:unreadable-import-trees"}
	}
	var hunks []ScopeGradeHunk
	for _, t := range trees {
		hunks = append(hunks, ScopeGradeHunk{ID: "summary:" + t.Root.String(), Path: t.Root.String() + "/", Status: "summary", Category: "unknown",
			Added: t.Added, Deleted: t.Deleted, Excerpt: importTreeSummary(t)})
	}
	return hunks, trees, nil
}

// importTreeSummary is the one line a reader sees for an imported tree.
func importTreeSummary(t ImportTree) string {
	how := "verified against its " + t.Source.String() + " source offline"
	if !t.Verified {
		how = "unverified: no offline reproduction (" + t.Source.String() + "), patched files from history and declarations only"
	}
	return fmt.Sprintf("%s/: %d files changed, +%d -%d lines; imported at %.12s, %s; %d patched files graded from their own hunks, the rest from this summary only",
		t.Root, t.Files, t.Added, t.Deleted, t.Commit, how, len(t.Patched))
}

// scopeSummaryPath names the summary a path's finding fails: its imported
// tree's root, unless the path is a patched file graded from its own hunk.
func scopeSummaryPath(trees []ImportTree, p string) string {
	rp, err := form.Parse[form.RepoPath](p)
	if err != nil {
		return p
	}
	t, ok := importTreeOf(trees, rp)
	if !ok || slices.Contains(t.Patched, rp) {
		return p
	}
	return t.Root.String() + "/"
}

// reviewHidden reports whether review and grading leave p out: an excluded
// path that is not a patched file of an imported tree.
func reviewHidden(trees []ImportTree, p string) bool {
	if !ReviewExcluded(p) {
		return false
	}
	rp, err := form.Parse[form.RepoPath](p)
	return err != nil || !importPatched(trees, rp)
}

func topScopeHunks(diff string, sources ...map[string][]byte) ([]ScopeGradeHunk, []string) {
	return topScopeHunksWith(scopeReviewSourceLines, diff, sources...)
}

// topScopeHunksWith projects each changed line through lines, which
// classifies a file's source into operative and redacted text.
func topScopeHunksWith(lines func(name string, data []byte) []scopeSourceLine, diff string, sources ...map[string][]byte) ([]ScopeGradeHunk, []string) {
	var hunks []ScopeGradeHunk
	var incomplete []string
	var name, status, fileID string
	var oldBlob, newBlob, configFormat string
	cached := map[string][]scopeSourceLine{}
	var change bool
	var rangeLine string
	var operative []string
	var added, deleted, oldAt, newAt int
	var unprojectable bool
	flushHunk := func() {
		if rangeLine == "" {
			return
		}
		id := "hunk:" + topScopeDigest([]string{name, oldBlob, newBlob, rangeLine})[:20]
		match := scopePatchRange.FindStringSubmatch(rangeLine)
		if configFormat != "" && !change {
			var blobs map[string][]byte
			if len(sources) != 0 {
				blobs = sources[0]
			}
			excerpt, ok := scopeConfigChanges(name, configFormat, blobs, oldBlob, newBlob)
			operative, unprojectable = []string{excerpt}, !ok
		}
		if !utf8.ValidString(name) || name == "" || oldBlob == "" || newBlob == "" || len(match) == 0 ||
			added != scopePatchCount(match[4]) || deleted != scopePatchCount(match[2]) || unprojectable {
			incomplete = append(incomplete, id)
		}
		category := "product"
		if strings.HasSuffix(name, "_test.go") {
			category = "test"
			if strings.HasPrefix(path.Base(name), "mock_") {
				category = "mock"
			}
		} else if scopePatchEvidence(name) {
			category = "unknown"
		} else if strings.Contains("/"+name, "/testdata/") {
			category = "mock"
		}
		excerpt := strings.Join(operative, "\n")
		hunks = append(hunks, ScopeGradeHunk{ID: id, Path: name, Status: status, Category: category,
			Added: added, Deleted: deleted, Excerpt: excerpt})
		change = true
		rangeLine, operative, added, deleted, unprojectable = "", nil, 0, 0, false
	}
	flushFile := func() {
		flushHunk()
		if !change && fileID != "" && !scopePatchExcluded(name) {
			incomplete = append(incomplete, fileID)
		}
	}
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flushFile()
			fileID, name, status, change = "file:"+topScopeDigest(line)[:20], "", "modified", false
			oldBlob, newBlob, configFormat = "", "", ""
			if rest, ok := strings.CutPrefix(line, "diff --git a/"); ok {
				if a, b, ok := strings.Cut(rest, " b/"); ok && a == b {
					name = a
					if !scopePatchEvidence(name) {
						configFormat = scopeConfigFormat(name)
					}
				}
			}
		case strings.HasPrefix(line, "new file mode "):
			status = "added"
		case strings.HasPrefix(line, "deleted file mode "):
			status = "deleted"
		case strings.HasPrefix(line, "index "):
			if match := scopePatchIndex.FindStringSubmatch(line); len(match) != 0 {
				oldBlob, newBlob = match[1], match[2]
			}
		case strings.HasPrefix(line, "@@"):
			flushHunk()
			if !scopePatchExcluded(name) {
				match := scopePatchRange.FindStringSubmatch(line)
				if len(match) == 0 {
					incomplete = append(incomplete, fileID)
				} else {
					rangeLine = match[0]
					oldAt, newAt = scopePatchCount(match[1]), scopePatchCount(match[3])
				}
			}
		case rangeLine != "" && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")):
			blob, at := oldBlob, oldAt+deleted
			if line[0] == '+' {
				blob, at = newBlob, newAt+added
				added++
			} else {
				deleted++
			}
			if scopePatchEvidence(name) || configFormat != "" {
				// Evidence contributes only path and counts. Config is
				// projected once from complete blobs when its first hunk closes.
				continue
			}
			key := name + ":" + blob
			source, ready := cached[key]
			if !ready && len(sources) != 0 {
				source = lines(name, sources[0][blob])
				cached[key] = source
			}
			if at < 1 || at > len(source) || !source[at-1].known {
				unprojectable = true
			} else if text := strings.TrimSpace(source[at-1].text); text != "" {
				operative = append(operative, line[:1]+text)
			}
		}
	}
	flushFile()
	return hunks, incomplete
}

func scopePatchCount(text string) int {
	if text == "" {
		return 1
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return -1
	}
	return n
}

// scopePatchDigest binds a candidate to its patch and its import-trees
// report.
func scopePatchDigest(diff, report string) string {
	return topScopeDigest([]string{diff, report})
}

func scopePatchEvidence(name string) bool { return strings.HasPrefix(name, "evidence/") }

// scopePatchExcluded reports a path the projection drops. A file under a
// summarized root reaches the patch only as a patched file of an imported
// tree (the import-trees diff), so it projects like any other.
func scopePatchExcluded(name string) bool {
	return ReviewExcluded(name) && !scopePatchEvidence(name) && !inSummaryRoot(name)
}

// inSummaryRoot reports whether a repo-relative path lies under a summarized
// root.
func inSummaryRoot(name string) bool {
	p, err := form.Parse[form.RepoPath](name)
	if err != nil {
		return false
	}
	return importRootAllowed(p)
}

// Preserve operative Go directives and redact complete lexical comments
// before range selection. A rationale continuation in an unchanged block
// boundary cannot appear as an operative statement in the hunk.
func scopeGoOperative(data []byte) ([]string, bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	clean := bytes.Clone(data)
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(data))
	valid := true
	var scan scanner.Scanner
	scan.Init(file, data, func(token.Position, string) { valid = false }, scanner.ScanComments)
	for {
		at, kind, literal := scan.Scan()
		if kind == token.EOF {
			break
		}
		if kind != token.COMMENT || strings.HasPrefix(literal, "//go:") ||
			strings.HasPrefix(literal, "// +build ") || strings.HasPrefix(literal, "//line ") ||
			strings.HasPrefix(literal, "/*line ") {
			continue
		}
		start := file.Offset(at)
		var end int
		if bytes.HasPrefix(data[start:], []byte("//")) {
			end = bytes.IndexByte(data[start:], '\n')
			if end < 0 {
				end = len(data) - start
			}
		} else {
			end = bytes.Index(data[start:], []byte("*/")) + 2
			if end < 2 {
				return nil, false
			}
		}
		for i := start; i < start+end; i++ {
			if clean[i] != '\n' {
				clean[i] = ' '
			}
		}
	}
	return strings.Split(string(clean), "\n"), valid
}

// A repair gate compares its effective work with the current committed
// product candidate, independently of the first integrated review receipt.
func topScopeRepairDiff(c wf.Ctx, read wf.Observation[shell.Result], out ScopeGradeInput) ScopeGradeInput {
	result, err := wf.Observed(c, read)
	if err != nil || result.Exit != 0 {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultRepairDiff)
		return out
	}
	text, err := topScopeObservationText(result)
	if err != nil {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultRepairDiff)
		return out
	}
	base, head, diff, report, blobs, ok := decodeTopReviewPatch(text)
	if !ok || base == "" || head != out.Head {
		out.UnresolvedIDs = append(out.UnresolvedIDs, scopeFaultRepairDiff)
		return out
	}
	hunks, incomplete := topScopeHunks(diff, blobs)
	summaries, _, unread := scopeSummaryHunks(report)
	hunks = append(hunks, summaries...)
	out.Current.Diff = hunks
	out.UnresolvedIDs = append(out.UnresolvedIDs, incomplete...)
	out.UnresolvedIDs = append(out.UnresolvedIDs, unread...)
	for _, hunk := range hunks {
		out.Mechanisms = append(out.Mechanisms, ScopeGradeMechanism{ID: hunk.ID, HunkIDs: []string{hunk.ID}})
	}
	out.Binding = topScopeDigest([]string{out.Binding, base, head, scopePatchDigest(diff, report)})
	return out
}
