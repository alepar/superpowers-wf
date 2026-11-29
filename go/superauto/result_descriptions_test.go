package superauto

import (
	"path"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// describedCodeStates are the super-code agent states whose every result
// field carries a description tag: the text renders into the prompt the
// agent sees.
var describedCodeStates = []string{"Sweep", "FinalRev", "RederiveConflictTasks", "Implement", "Review", "Fix", "Rebase", "Triage"}

func isDescribedCodeState(statePath string) bool {
	if !strings.Contains(statePath, "super-code/") {
		return false
	}
	leaf := path.Base(statePath)
	for _, s := range describedCodeStates {
		if leaf == s {
			return true
		}
	}
	return false
}

// TestSuperCodeResultFieldsHaveDescriptions fails when a result field of one
// of the described super-code agent states has no description tag.
func TestSuperCodeResultFieldsHaveDescriptions(t *testing.T) {
	t.Parallel()
	// The states exist under super-code, so the check below is not vacuous.
	seen := map[string]bool{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if isDescribedCodeState(s.Path) {
				seen[path.Base(s.Path)] = true
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(SuperCode()))
	for _, s := range describedCodeStates {
		if !seen[s] {
			t.Errorf("state %s not found under super-code/", s)
		}
	}
	for _, f := range wf.UndescribedResultFields(SuperCode()) {
		if isDescribedCodeState(f.State) {
			t.Errorf("%s: result field %s has no description tag", f.State, f.Field)
		}
	}
}

// describedRoastStates are the super-roast agent states whose every result
// field carries a description tag: the text renders into the prompt the
// agent sees.
var describedRoastStates = []string{
	"RoastScoutRun",
	"RoastScoutRunOther",
	"RoastScoutFixReview",
	"RoastScoutFixReviewOther",
	"RoastReporter",
	"RoastDedupe",
	"RoastSeatJudge",
	"RoastProvenanceJudge",
	"RoastAssembler",
	"RoastTriage",
	"RoastIdentityJudge",
}

func isDescribedRoastState(statePath string) bool {
	if !strings.Contains(statePath, "super-roast/") {
		return false
	}
	leaf := path.Base(statePath)
	for _, s := range describedRoastStates {
		if leaf == s {
			return true
		}
	}
	return false
}

// TestSuperRoastResultFieldsHaveDescriptions fails when a result field of one
// of the described super-roast agent states has no description tag.
func TestSuperRoastResultFieldsHaveDescriptions(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if isDescribedRoastState(s.Path) {
				seen[path.Base(s.Path)] = true
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(SuperRoast()))
	for _, s := range describedRoastStates {
		if !seen[s] {
			t.Errorf("state %s not found under super-roast/", s)
		}
	}
	for _, f := range wf.UndescribedResultFields(SuperRoast()) {
		if isDescribedRoastState(f.State) {
			t.Errorf("%s: result field %s has no description tag", f.State, f.Field)
		}
	}
}
