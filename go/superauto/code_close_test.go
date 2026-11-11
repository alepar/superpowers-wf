package superauto

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

type closeRecorder struct {
	closed    bool
	applies   int
	eligible  []string
	readErr   error
	malformed bool
}

func (*closeRecorder) Ops() []string { return []string{"bd.close", "bd.epic_close_eligible"} }
func (r *closeRecorder) Read(_ string, d wf.ObservationDesc) (json.RawMessage, error) {
	if d.Adapter != "bd" || d.Op != "epic_close_eligible" || d.Args["epic"] != "E1" {
		return nil, fmt.Errorf("unexpected eligibility observation: %+v", d)
	}
	if r.readErr != nil {
		return nil, r.readErr
	}
	if r.malformed {
		return json.RawMessage(`{"eligible": ["E1"]}`), nil
	}
	return json.Marshal(r.eligible)
}
func (r *closeRecorder) Apply(string, wf.ExternalEffect) (json.RawMessage, error) {
	r.closed = true
	r.applies++
	return json.RawMessage(`{}`), nil
}
func (r *closeRecorder) Check(string, wf.ExternalEffect) (wf.EffectStatus, error) {
	if r.closed {
		return wf.EffectDone, nil
	}
	return wf.EffectNotDone, nil
}

func TestStandaloneCloseIntentRecovery(t *testing.T) {
	for _, mutation := range []string{"frontier-ineligible", "frontier-unavailable", "frontier-malformed", "unchanged", "unlinked", "artifact-successor", "client-commit", "engine-commit", "client-dirty", "engine-dirty", "retarget", "measurement-substitution", "new-green-measurement", "review-substitution", "missing-measurement", "historical-done", "caller"} {
		t.Run(mutation, func(t *testing.T) {
			var client, engine *scriptRepo
			if mutation == "unlinked" {
				client = newScriptRepo(t)
			} else {
				client, engine = linkedSuiteRepo(t)
			}
			if rc, out := client.suite(SuiteFlags{}, "true"); rc != 0 {
				t.Fatalf("suite %d: %s", rc, out)
			}
			if mutation == "artifact-successor" {
				client.commit(scriptRunDir+"/review-context.md", "generated artifact\n")
			}
			accepted, err := EvaluateSuiteMeasurement(context.Background(), client.dir, scriptRunDir)
			if err != nil || !codeGreenMeasurement(accepted) {
				t.Fatalf("evidence %+v: %v", accepted, err)
			}
			reviewPath := filepath.Join(client.dir, scriptRunDir, "review.md")
			client.write(scriptRunDir+"/review.md", "## Verdict\nready\n")
			stamp := exec.Command("bash", "-c", codeReviewStampScript, "stamp", reviewPath)
			rawStamp, err := stamp.Output()
			if err != nil {
				t.Fatal(err)
			}
			binding, err := json.Marshal(codeCloseBinding{Root: "E1", Invocation: "i1", Worktree: client.dir, RunDir: scriptRunDir, Source: codeReviewSource{Valid: true, Identity: accepted.Revalidation.Current, Path: reviewPath, codeSweepOut: codeSweepFacts(accepted)}, Evidence: accepted, Stamp: string(rawStamp)})
			if err != nil {
				t.Fatal(err)
			}
			effect := bd.Close(wf.KeyOf("close-root", "E1", "i1"), "E1", "standalone accepted")
			if mutation != "caller" {
				effect.Args["standaloneAcceptance"] = string(binding)
			}
			d := wf.New("standalone-close-recovery")
			type Start struct{}
			type Done struct{}
			type Blocked struct{}
			start := wf.NewCompute[Start, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
			done := wf.NewTerminal[Done](d, wf.Success)
			blocked := wf.NewTerminal[Blocked](d, wf.Stopped)
			checked := edgeCheck[struct{ Checked int }](d, done, blocked)
			edge := start.To(checked, "eligible").With(effect)
			start.Route(func(bool, wf.Ctx) wf.Edge[Start] { return edge }, edge)
			recorder := &closeRecorder{eligible: []string{"E1"}}
			adapters := wf.NewAdapters()
			if err := adapters.Register(StandaloneCloseRuntime(recorder)); err != nil {
				t.Fatal(err)
			}
			journal := wftest.NewCrashJournal(wf.MemJournal())
			options := wf.EngineOptions{Defs: []*wf.Def{d}, Harness: "claude", Workspace: client.dir, RunID: "close-recovery"}
			executor := wf.NewEngine(journal, adapters, options)
			run, err := executor.Run(d, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			journal.Arm(wf.JournalEffectIntent)
			if !wftest.Survive(func() { _, _ = executor.Next(run, "") }) {
				t.Fatal("did not crash after intent")
			}
			if recorder.applies != 0 || recorder.closed {
				t.Fatal("close ran before crash")
			}
			switch mutation {
			case "frontier-ineligible":
				// New unfinished root work removes E1 from the live frontier.
				recorder.eligible = []string{"other-epic"}
			case "frontier-unavailable":
				recorder.readErr = fmt.Errorf("tracker unavailable")
			case "frontier-malformed":
				recorder.malformed = true
			case "caller":
				recorder.readErr = fmt.Errorf("caller owns acceptance")
				client.commit("other.go", "package changed\n")
			case "client-commit":
				client.commit("other.go", "package changed\n")
			case "engine-commit":
				engine.commit("other.go", "package changed\n")
			case "client-dirty":
				client.write("a.go", "package dirty\n")
			case "engine-dirty":
				engine.write("a.go", "package dirty\n")
			case "retarget":
				other := filepath.Join(t.TempDir(), "clone")
				engine.git("clone", "-q", engine.dir, other)
				if err := os.Remove(filepath.Join(client.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, filepath.Join(client.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
			case "new-green-measurement":
				client.commit("other.go", "package changed\n")
				if rc, out := client.suite(SuiteFlags{}, "true"); rc != 0 {
					t.Fatalf("new suite %d: %s", rc, out)
				}
				newGreen, err := EvaluateSuiteMeasurement(context.Background(), client.dir, scriptRunDir)
				if err != nil || !codeGreenMeasurement(newGreen) {
					t.Fatalf("substitute not green: %+v: %v", newGreen, err)
				}
			case "measurement-substitution":
				m := *accepted.Measurement
				m.Command = "substituted green command"
				data, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				client.write(scriptRunDir+"/suite-measurement.json", string(data))
			case "review-substitution":
				client.write(scriptRunDir+"/review.md", "## Verdict\nready\nreplacement\n")
			case "missing-measurement":
				if err := os.Remove(accepted.MeasurementRef); err != nil {
					t.Fatal(err)
				}
			case "historical-done":
				recorder.closed = true
				recorder.readErr = fmt.Errorf("historical frontier unavailable")
				engine.write("a.go", "package dirty\n")
			}
			// Reconstruct the executor: only the journal carries the accepted binding.
			executor = wf.NewEngine(journal, adapters, options)
			if _, err := executor.Next(run, ""); err != nil {
				t.Fatal(err)
			}
			status, err := executor.Status(run)
			if err != nil {
				t.Fatal(err)
			}
			want := mutation == "unchanged" || mutation == "unlinked" || mutation == "artifact-successor" || mutation == "historical-done" || mutation == "caller"
			if !want && recorder.applies != 0 {
				t.Errorf("rejected close was delegated %d times", recorder.applies)
			}
			if recorder.closed != want {
				t.Errorf("root closed=%v want %v", recorder.closed, want)
			}
			if (status.Outcome == wf.Success) != want {
				t.Errorf("outcome=%v want success=%v", status.Outcome, want)
			}
			if mutation == "historical-done" && recorder.applies != 0 {
				t.Fatal("historical close was reapplied")
			}
		})
	}
}

func TestStandaloneCloseBindingIsJournaledByCode(t *testing.T) {
	tr, world := standaloneScenario(t, "", true)
	if tr.Terminal() != "Drained" {
		t.Fatalf("route: %v", tr.Route())
	}
	for _, effect := range wftest.Applied(world) {
		if effect.Adapter != "bd" || effect.Op != "close" || effect.Args["id"] != "E1" {
			continue
		}
		raw, ok := effect.Args["standaloneAcceptance"].(string)
		if !ok {
			t.Fatal("standalone close omitted accepted binding")
		}
		var binding codeCloseBinding
		if err := json.Unmarshal([]byte(raw), &binding); err != nil {
			t.Fatal(err)
		}
		if binding.Root != "E1" || binding.Invocation == "" || binding.Stamp == "" || !binding.Source.Valid || !codeGreenMeasurement(binding.Evidence) || binding.Source.Identity != binding.Evidence.Revalidation.Current {
			t.Fatalf("incomplete accepted binding: %+v", binding)
		}
		if binding.Source.Measurement == nil || *binding.Source.Measurement != *binding.Evidence.Measurement {
			t.Fatalf("original review measurement lost: %+v", binding)
		}
		return
	}
	t.Fatal("no standalone close")
}
