package superauto

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scopePatchCmd is the scope patch observation as a command a test runs in a
// repository: its {assets} bound to this checkout's skills and its {records}
// to a fresh directory, returned so a test can declare patches there.
func scopePatchCmd(t *testing.T, base string) (*exec.Cmd, string) {
	t.Helper()
	skills, err := filepath.Abs("../../skills")
	if err != nil {
		t.Fatal(err)
	}
	records := t.TempDir()
	args := scopePatchArgs(base)
	for i, a := range args {
		a = strings.ReplaceAll(a, "{assets}", skills)
		args[i] = strings.ReplaceAll(a, "{records}", records)
	}
	return exec.Command("bash", append([]string{"-c", topReviewPatchScript, "scope-review-patch"}, args...)...), records
}

// emptyScopePatch is a scope patch observation with no change: an empty
// patch and an import-trees report with no tree.
const emptyScopePatch = "base1\ntip1\n0\n\n12\n{\"trees\":[]}\n"
