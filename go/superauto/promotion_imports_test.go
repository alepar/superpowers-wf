package superauto

import (
	"os"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
)

// vendorImportTree is vendor-terra-rerun's .1 import task (sw-jamz): the
// manifests in files and the vendor tree as one import root.
func vendorImportTree() gateTree {
	size := &TaskSize{Files: []string{"go.mod", "go.sum"}, Criteria: 3, Interfaces: []string{}, OpenQuestions: []string{},
		Imports: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("vendor")}}
	return gateTree{Root: "root", Beads: []gateBead{{ID: "root.1", Parent: "root", Status: "open", Size: size}}}
}

// A declared import root counts as one file: the import task is a leaf.
func TestPromotionCountsAnImportRootAsOneFile(t *testing.T) {
	t.Parallel()
	row := promoRow{ID: "root.1", Verdict: promoLeaf, Test: promoNone, Reason: "two manifests and one import root"}
	out, err := sizedPromotionDecision(promoOut{Status: promoComplete, Rows: []promoRow{row}}, vendorImportTree(), "root", defaultLeafSizeLimits())
	if err != nil || len(out.Promoted) != 0 {
		t.Fatalf("the import task did not stay a leaf: %+v %v", out, err)
	}
}

// A correction that enumerates files under the declared import root is
// refused with the root named; one that keeps the root is accepted.
func TestPromotionRefusesACorrectionUnderAnImportRoot(t *testing.T) {
	t.Parallel()
	tree := vendorImportTree()
	enumerated := &TaskSize{Files: []string{"go.mod", "go.sum", "vendor/modules.txt", "vendor/github.com/gdamore/tcell/v2/LICENSE"},
		Criteria: 3, Interfaces: []string{}, OpenQuestions: []string{}}
	row := promoRow{ID: "root.1", Verdict: promoLeaf, Test: promoNone, Reason: "lists the vendor tree", Size: enumerated}
	err := validatePromotionRows(promoOut{Status: promoComplete, Rows: []promoRow{row}}, tree, "root")
	if err == nil || !strings.Contains(err.Error(), `under the declared import root "vendor"`) {
		t.Fatalf("an enumerated import root = %v, want refused naming the root", err)
	}
	kept := *tree.Beads[0].Size
	kept.Criteria = 4
	row.Size, row.Reason = &kept, "one more acceptance criterion"
	if err := validatePromotionRows(promoOut{Status: promoComplete, Rows: []promoRow{row}}, tree, "root"); err != nil {
		t.Fatalf("a correction keeping the import root was refused: %v", err)
	}
}

// The reviewer prompt declares import roots: in the declaration, in the
// child size it is given, and in the correction rule.
func TestPromotionReviewerPromptDeclaresImports(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../skills/super-design/promotion-reviewer-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	prompt := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{
		"`imports` lists the root of each tree the task imports rather than writes",
		"never ask for the files under a declared import root",
		"imports on an import task}",
		"A correction keeps the task's import roots in `imports`",
		`{"files":["go.mod","go.sum"],"imports":["vendor"],"criteria":3,"interfaces":[],"open_questions":[]}`,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the promotion reviewer prompt lacks %q", want)
		}
	}
}
