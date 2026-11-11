package evals

// Owns: TestSuperautoStartsUnderRunKey and TestSuperNextFindsRunByKey,
// the start check of the superauto definition under the run-key requirement
// of `run` (wf/main_run.go), and the keyed `./super next`. The engine's own
// examples are checked in the engine repository.
// Does not: drive a run; starting one only journals run_started.

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// superautoParams is the full parameter set a superauto run starts with.
func superautoParams(slug string) []string {
	kv := map[string]string{
		"slug": slug, "goal": "g", "runTag": "t1", "tools": "workflow", "skillVersion": "v",
		superauto.SkillsRootParam: "/skills", "repo": ".", "base": "main", "pluginRepo": "p",
		"pluginRef": "r", "upstream-repo": "u", "test-command": "go test ./...",
	}
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		out = append(out, "--param", k+"="+kv[k])
	}
	return out
}

func runCLI(cfg wf.MainConfig, args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	code = wf.CLI(cfg, args, &o, &e)
	return code, strings.TrimSpace(o.String()), strings.TrimSpace(e.String())
}

func TestSuperautoStartsUnderRunKey(t *testing.T) {
	cfg := wf.MainConfig{
		Defs:     []wf.Registration{{Def: superauto.Definition(), Required: []string{superauto.SkillsRootParam}}},
		Adapters: wf.NewAdapters(),
	}
	dir := t.TempDir()
	base := []string{"run", "superauto", "--state-dir", dir, "--workspace", dir, "--harness", "claude"}
	params := superautoParams("rk")

	// The key param (slug) is missing: exit 2 naming it.
	noKey := slices.Clone(base)
	for i := 0; i+1 < len(params); i += 2 {
		if !strings.HasPrefix(params[i+1], "slug=") {
			noKey = append(noKey, params[i], params[i+1])
		}
	}
	code, _, stderr := runCLI(cfg, noKey...)
	if code != 2 || !strings.Contains(stderr, "slug") {
		t.Fatalf("run without slug = %d %q, want exit 2 naming the param", code, stderr)
	}
	// Present twice: the second start resumes the same run by key.
	code, first, stderr := runCLI(cfg, append(slices.Clone(base), params...)...)
	if code != 0 || first == "" {
		t.Fatalf("run = %d %q (stderr %q), want exit 0 printing the id", code, first, stderr)
	}
	code, again, stderr := runCLI(cfg, append(slices.Clone(base), params...)...)
	if code != 0 || again != first {
		t.Fatalf("second run = %d %q (stderr %q), want exit 0 and the same id %q", code, again, stderr, first)
	}
}

func TestSuperNextFindsRunByKey(t *testing.T) {
	cfg := wf.MainConfig{
		Defs:     []wf.Registration{{Def: superauto.Definition(), Required: []string{superauto.SkillsRootParam}}},
		Adapters: wf.NewAdapters(),
		Binary:   "super",
	}
	// An empty state dir has no run.
	empty := t.TempDir()
	if code, _, stderr := runCLI(cfg, "next", "--state-dir", empty); code != 2 || !strings.Contains(stderr, "no run in") {
		t.Fatalf("next in an empty state dir = %d %q, want exit 2 \"no run in\"", code, stderr)
	}

	dir := t.TempDir()
	run := append([]string{"run", "--state-dir", dir, "--workspace", dir, "--harness", "claude"}, superautoParams("one")...)
	code, id, stderr := runCLI(cfg, run...)
	if code != 0 || id == "" {
		t.Fatalf("run with the run key and no --run-id = %d %q (stderr %q), want exit 0 printing the id", code, id, stderr)
	}
	code, out, stderr := runCLI(cfg, "next", "--state-dir", dir)
	if code != 0 || !strings.Contains(out, "You are the coordinator of workflow run "+id) {
		t.Fatalf("next = %d (stderr %q), want exit 0 naming run %s; got:\n%s", code, stderr, id, out)
	}

	// A second run in the same state dir, with the run-id file gone, is ambiguous.
	run2 := append([]string{"run", "--state-dir", dir, "--workspace", dir, "--harness", "claude"}, superautoParams("two")...)
	if code, _, stderr := runCLI(cfg, run2...); code != 0 {
		t.Fatalf("second run = %d %q", code, stderr)
	}
	if err := os.Remove(filepath.Join(dir, "run-id")); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCLI(cfg, "next", "--state-dir", dir)
	if code != 2 || !strings.Contains(stderr, "several runs in") || !strings.Contains(stderr, "pass --run-id") {
		t.Fatalf("next with two runs = %d %q, want exit 2 \"several runs in ...; pass --run-id\"", code, stderr)
	}
}
