package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The Configuration smoke for fresh context (IV1): the client's top-level
// definition is started under each harness, named explicitly (the process
// environment is scrubbed of the harness markers by TestMain, and the engine is
// handed the harness, so nothing here depends on CLAUDECODE,
// CLAUDE_CODE_ENTRYPOINT or CODEX_THREAD_ID). Every issued agent instruction
// must carry context: fresh, and the bootstrap must map it to that harness's
// spawn form and ask the coordinator to report it on started.
func TestIssuedInstructionsCarryFreshContextUnderEachHarness(t *testing.T) {
	for _, h := range []struct {
		harness, spawnForm string
	}{
		{"claude", "dispatch with any non-fork subagent type; a fork inherits the parent conversation"},
		{"codex", `fork_turns: "none"`},
	} {
		t.Run(h.harness, func(t *testing.T) {
			for _, k := range harnessMarkers {
				t.Setenv(k, "")
			}
			r := newTopRun(t)
			reg := wf.NewAdapters()
			if err := reg.Register(r.world); err != nil {
				t.Fatal(err)
			}
			x := wf.NewEngine(wf.MemJournal(), reg, wf.EngineOptions{Defs: []*wf.Def{fakedDefinition()}, Harness: h.harness})
			run, err := x.Run(fakedDefinition(), r.params, Options{Autonomous: true})
			if err != nil {
				t.Fatal(err)
			}
			ins, err := x.Next(run, "")
			if err != nil {
				t.Fatal(err)
			}
			agents := 0
			for _, in := range ins {
				if in.Kind != wf.InstructionAgent {
					continue
				}
				agents++
				raw, err := json.Marshal(in)
				if err != nil {
					t.Fatal(err)
				}
				if in.Context != wf.ContextFresh || !strings.Contains(string(raw), `"context":"fresh"`) {
					t.Errorf("%s instruction %s: context %q in %s, want fresh", h.harness, in.Name, in.Context, raw)
				}
			}
			if agents == 0 {
				t.Fatalf("%s: no agent instruction was issued: %+v", h.harness, ins)
			}
			st, err := x.Status(run)
			if err != nil {
				t.Fatal(err)
			}
			if st.Harness != h.harness {
				t.Fatalf("run harness %q, want %q", st.Harness, h.harness)
			}
			boot := wf.Bootstrap(st, "/bin/super", "/state")
			if !strings.Contains(boot, h.spawnForm) {
				t.Errorf("%s bootstrap does not map context: fresh to %q:\n%s", h.harness, h.spawnForm, boot)
			}
			if !strings.Contains(boot, "--context fresh") {
				t.Errorf("%s bootstrap started template lacks --context fresh:\n%s", h.harness, boot)
			}
		})
	}
}
