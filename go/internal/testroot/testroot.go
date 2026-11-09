// Package testroot is the one place the real-root eval tier gets its skills root.
//
// Owns: the order WORKFLOW_REAL_SKILLS_ROOT, then the build checkout's skills
// dir when node and jq are on PATH, then skip with a logged reason when there is
// no build checkout; a missing tool fails unless SUPER_SMOKE_ALLOW_MISSING_TOOLS=1
// (RequireTools, which every eval tier's tool check goes through).
// Does not: validate root contents (checkRoot does) or import superauto —
// callers pass superauto.Build()'s SkillsDir, so there is no cycle.
// Extend by: new tier prerequisites are added here; tests never read
// WORKFLOW_REAL_SKILLS_ROOT directly.
// Role: called once per real-root test; reads the environment and PATH, keeps
// no state.
package testroot

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Env names the explicit override of the real skills root.
const Env = "WORKFLOW_REAL_SKILLS_ROOT"

// AllowMissingEnv is the one opt-out of the eval tiers' missing-tool failure, the
// variable tinycalc's offline_test.go and cmd/super/main_test.go honour.
const AllowMissingEnv = "SUPER_SMOKE_ALLOW_MISSING_TOOLS"

// RequireTools fails t when any tool is not on PATH (a runner missing it would
// otherwise report green with the tier skipped), or skips t with the same reason
// when AllowMissingEnv is 1. tier names what cannot run.
func RequireTools(t testing.TB, tier string, tools ...string) {
	t.Helper()
	var missing []string
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			missing = append(missing, tool)
		}
	}
	if len(missing) == 0 {
		return
	}
	if os.Getenv(AllowMissingEnv) == "1" {
		t.Skipf("%s not on PATH: skipping %s (%s=1)", strings.Join(missing, " and "), tier, AllowMissingEnv)
	}
	t.Fatalf("%s not on PATH: %s cannot run (set %s=1 to skip it)", strings.Join(missing, " and "), tier, AllowMissingEnv)
}

// Resolve returns the skills root the real-root tests run against, skips t with
// the reason when there is no build checkout, or fails t (RequireTools) when node
// or jq is missing. buildSkillsDir is the build checkout's skills dir, "" when
// the binary has no checkout.
func Resolve(t testing.TB, buildSkillsDir string) string {
	t.Helper()
	if root := os.Getenv(Env); root != "" {
		t.Logf("real root: %s (%s)", root, Env)
		return root
	}
	if buildSkillsDir == "" {
		t.Skipf("no real skills root: %s is not set and there is no build checkout (built with -trimpath or the source tree moved)", Env)
	}
	RequireTools(t, "the real-root tier ("+Env+" is not set)", "node", "jq")
	t.Logf("real root: %s (build checkout)", buildSkillsDir)
	return buildSkillsDir
}
