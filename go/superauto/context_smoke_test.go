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
// CLAUDE_CODE_ENTRYPOINT or CODEX_THREAD_ID). Every handed-out agent
// instruction must carry context: fresh, and the spawn line next prints
// for it must be that harness's fresh-context spawn call carrying the unit's
// complete brief.
func TestIssuedInstructionsCarryFreshContextUnderEachHarness(t *testing.T) {
	for _, h := range []struct {
		harness, spawnForm string
	}{
		{"claude", "Agent(subagent_type="},
		{"codex", `fork_turns="none")`},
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
			x := wf.NewEngine(wf.MemJournal(), reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: r.skills, Defs: []*wf.Def{fakedDefinition()}, Harness: h.harness})
			run, err := x.Run(fakedDefinition(), r.params, Options{Autonomous: true})
			if err != nil {
				t.Fatal(err)
			}
			ins, err := x.HandOut(run, 100)
			if err != nil {
				t.Fatal(err)
			}
			var agents []wf.Instruction
			for _, in := range ins {
				if in.Kind != wf.InstructionAgent {
					continue
				}
				agents = append(agents, in)
				raw, err := json.Marshal(in)
				if err != nil {
					t.Fatal(err)
				}
				if in.Context != wf.ContextFresh || !strings.Contains(string(raw), `"context":"fresh"`) {
					t.Errorf("%s instruction %s: context %q in %s, want fresh", h.harness, in.Name, in.Context, raw)
				}
			}
			if len(agents) == 0 {
				t.Fatalf("%s: no agent instruction was issued: %+v", h.harness, ins)
			}
			st, err := x.Status(run)
			if err != nil {
				t.Fatal(err)
			}
			if st.Harness != h.harness {
				t.Fatalf("run harness %q, want %q", st.Harness, h.harness)
			}
			out := wf.RenderNext(wf.NextResult{Instructions: agents}, h.harness, func(verb string, args ...string) string { return verb })
			for _, in := range agents {
				// The offer names the spawn call; the brief follows between
				// its lines (coordinator protocol I1).
				var line, brief string
				lines := strings.Split(out, "\n")
				for i, l := range lines {
					if strings.HasPrefix(l, "start a child agent for "+in.Name+" with ") && i+2 < len(lines) && lines[i+1] == "-----" {
						line = l
						for end := i + 2; end < len(lines); end++ {
							if lines[end] == "-----" {
								brief = strings.Join(lines[i+2:end], "\n")
								break
							}
						}
						break
					}
				}
				command, ok := wf.BriefCommand(brief)
				if !strings.Contains(line, h.spawnForm) || strings.Contains(line, "fork\"") || brief != in.Brief || !ok || !strings.Contains(command, "--claim") {
					t.Errorf("%s spawn line of %s does not map context: fresh to %q with its brief:\n%s", h.harness, in.Name, h.spawnForm, out)
				}
			}
		})
	}
}
