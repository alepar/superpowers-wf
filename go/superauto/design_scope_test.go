package superauto

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func scopeShellEnv(t *testing.T, dir string) []string {
	t.Helper()
	return append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_DATA_HOME="+dir, "XDG_STATE_HOME="+dir, "XDG_CACHE_HOME="+dir)
}

func TestDesignScopeHistoryReplayAfterLaterRecord(t *testing.T) {
	dir := t.TempDir()
	history := filepath.Join(dir, "history.jsonl")
	for _, id := range []string{"tripwire/1", "r1/ORPHAN/task", "tripwire/1"} {
		b, _ := json.Marshal(map[string]string{"id": id})
		cmd := exec.Command("bash", "-c", scopeRecordScript, "record", history, id)
		cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString(b))
		cmd.Env = scopeShellEnv(t, dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("record: %v %s", err, out)
		}
	}
	out, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(out), "\n"); got != 2 {
		t.Fatalf("replay duplicated history: %s", out)
	}
}

func TestDesignTripwireFreezeGuardsNonemptyEpics(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "updates")
	stub := `#!/usr/bin/env bash
set -e
case $1 in
list) printf '%s\n' '[{"id":"empty","issue_type":"epic","status":"open","labels":["sp:needs-design"]},{"id":"nonempty","issue_type":"epic","status":"open","labels":["sp:needs-design"]}]';;
children) if [ "$2" = empty ]; then echo '[]'; else echo '[{"id":"child"}]'; fi;;
update) printf '%s\n' "$*" >> "$UPDATES";;
*) exit 2;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", freezePromotionsScript, "freeze", "root")
	cmd.Env = append(scopeShellEnv(t, dir), "PATH="+dir+":"+os.Getenv("PATH"), "UPDATES="+log)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("freeze: %v %s", err, out)
	}
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "update empty -t task --remove-label sp:needs-design --add-label sp:frozen-promotion\n" {
		t.Fatalf("unsafe freeze: %s", out)
	}
}

func TestDesignCoverageScopeSourceOrderReplayAndRoundCap(t *testing.T) {
	requests := []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "no goal", Proposal: "delete"}, {Kind: "GAP", Subject: "B7", Evidence: "row text", Proposal: "no safe task"}}
	w := designWorld()
	steps := designThroughCoverage()
	steps[8] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: requests})
	steps = append(steps, wftest.SubmitAt("CoverageDisposition", coverageApplied{TreeChanged: true}),
		wftest.CrashAfterIntent("shell", "run"), wftest.Resume(),
		wftest.SubmitAt("CoverageDisposition", coverageApplied{}))
	round2 := designThroughCoverage()[4:]
	round2[4] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{requests[1]}, Degraded: true})
	steps = append(steps, round2...)
	steps = append(steps, wftest.SubmitAt("CoverageDisposition", coverageApplied{}), wftest.SubmitAt("GraphJudge", graphProposal{}))
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)
	if tr.Terminal() != "DesignReady" || visitsOf(tr, "CoverageRound") != 2 {
		t.Fatalf("route %v", tr.Route())
	}
	if got := strings.Join(autoAnswered(t, tr), ","); got != "apply,apply,park,park" {
		t.Fatalf("request order/replay %s", got)
	}
	seen := map[string]bool{}
	for _, e := range wftest.Applied(w) {
		if e.Key == nil {
			continue
		} // Command executions are intentionally unkeyed.
		key := fmt.Sprint(e.Key)
		if seen[key] {
			t.Errorf("duplicate effect %s", key)
		}
		seen[key] = true
	}
}

func TestDesignCoverageScopeHumanInputReread(t *testing.T) {
	w := designWorld()
	changed := false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.Contains(argvString(e), "scope-request") {
			changed = true
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		argv, _ := json.Marshal(d.Args["argv"])
		if d.Adapter == "shell" && strings.Contains(string(argv), `"cat"`) {
			text := "original spec"
			if changed {
				text = "human justification"
			}
			b, _ := json.Marshal(shell.Result{Stdout: text})
			return b, true
		}
		return designScriptReads(d)
	})
	steps := append([]wftest.Step{}, designThroughCoverage()[:4]...)
	steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
	steps = append(steps, designThroughCoverage()[4:8]...)
	steps = append(steps, wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "no goal", Proposal: "delete"}}}),
		wftest.AnswerAt("CoverageOrphan", "retain"), wftest.SubmitAt("CoverageDisposition", coverageApplied{}))
	// The engine sees the human edit even if the agent returns false.
	steps = append(steps, designThroughCoverage()[4:]...)
	steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))
	tr := runDesign(t, Options{SkipPlanRoast: true}, w, steps...)
	if tr.Terminal() != "DesignReady" || visitsOf(tr, "CoverageRound") != 2 {
		t.Fatalf("human edit not accounted: %v", tr.Route())
	}
}

func TestDesignCoverageScopeInteractiveAndAutonomous(t *testing.T) {
	for _, kind := range []string{"ORPHAN", "GAP"} {
		t.Run(kind, func(t *testing.T) {
			subject := "task"
			if kind == "GAP" {
				subject = "B7"
			}
			req := coverageScopeRequest{Kind: kind, Subject: subject, Evidence: "verified quote", Proposal: "reviewer proposal"}
			steps := designThroughCoverage()
			steps[8] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{req}})
			interactive := append([]wftest.Step{}, steps[:4]...)
			interactive = append(interactive, wftest.AnswerAt("TopSplit", "apply"))
			interactive = append(interactive, steps[4:]...)
			tr := runDesign(t, Options{}, designWorld(), interactive...)
			gate := "CoverageOrphan"
			if kind == "GAP" {
				gate = "CoverageGap"
			}
			if visitsOf(tr, gate) != 1 || visitsOf(tr, "CoverageDisposition") != 0 || tr.Terminal() != "" {
				t.Fatalf("scope did not wait: %v", tr.Route())
			}
			steps = append(steps, wftest.SubmitAt("CoverageDisposition", coverageApplied{}), wftest.SubmitAt("GraphJudge", graphProposal{}))
			// The decision history the scope-record effects wrote is what the
			// workflow reads for the disposition step.
			w := designWorld()
			history := ""
			wftest.OnApply(w, func(e wf.ExternalEffect) {
				if s := argvString(e); strings.Contains(s, "scope-record") && strings.Contains(s, designScopeHistoryPath) {
					v, err := base64.StdEncoding.DecodeString(fmt.Sprint(e.Args["stdin"]))
					if err != nil {
						t.Fatal(err)
					}
					history += string(v) + "\n"
				}
			})
			gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if argv, _ := json.Marshal(d.Args["argv"]); strings.Contains(string(argv), `"scope-decisions"`) {
					var a []string
					_ = json.Unmarshal(argv, &a)
					out, _ := json.Marshal(shell.Result{Stdout: a[len(a)-1] + "\n" + history}) // the identity line, then the history
					return out, true
				}
				return designScriptReads(d)
			})
			tr = runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, steps...)
			if t.Failed() {
				for _, r := range tr.Journal() {
					if r.State == "CoverageDisposition" {
						t.Log(r.Kind, string(r.Data))
					}
				}
			}
			if tr.Terminal() != "DesignReady" || visitsOf(tr, "CoverageRound") != 1 {
				t.Fatal(tr.Route())
			}
			answers := strings.Join(autoAnswered(t, tr), ",")
			want := "apply,apply"
			if kind == "GAP" {
				want = "apply,park"
			}
			if answers != want {
				t.Fatalf("answers %s", answers)
			}
			// The disposition step is handed the recorded scope answer, read by
			// the workflow when its prompt is issued, never by the agent.
			decision := ""
			for _, r := range records(tr, wf.JournalInstructionIssued) {
				if strings.HasSuffix(r.State, "CoverageDisposition") {
					var got coverageScopeDecision
					if err := json.Unmarshal([]byte(issuedAt(t, r).Inputs["SCOPE_DECISION"]), &got); err != nil {
						t.Fatalf("SCOPE_DECISION %q: %v", issuedAt(t, r).Inputs["SCOPE_DECISION"], err)
					}
					decision = got.Decision
				}
			}
			if wantDecision := want[strings.LastIndex(want, ",")+1:]; decision != wantDecision {
				t.Errorf("CoverageDisposition was handed %q, want the recorded %q", decision, wantDecision)
			}
		})
	}
}

func TestDesignCoverageApplyRefusesOrphanProseAndAcceptsCorrection(t *testing.T) {
	const badSubject = "R30 / r1h-l6e.10 - render.Grid.Line, render.Grid.Circle and render.Grid.Blend are delivered but consumed by no scene"
	bad := coverageScopeRequest{Kind: "ORPHAN", Subject: badSubject, Evidence: "the render primitives have no consumers", Proposal: "delete the task"}
	corrected := bad
	corrected.Subject = "r1h-l6e.10"

	prefix := designThroughCoverage()
	steps := append([]wftest.Step{}, prefix[:4]...)
	steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
	steps = append(steps, prefix[4:8]...)
	steps = append(steps,
		wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{bad}}),
		wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{corrected}}))
	world := designWorld()
	tr := runDesign(t, Options{}, world, steps...)

	wftest.AssertClass(t, tr, "CoverageApply", wf.Refused)
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalRefused || rec.State != "CoverageApply" {
			continue
		}
		var refusal wf.RefusedData
		if err := json.Unmarshal(rec.Data, &refusal); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(refusal.Reasons, "; "); !strings.Contains(got, "requests[0].subject") || !strings.Contains(got, badSubject) || !strings.Contains(got, "orphaned task ID alone") {
			t.Fatalf("refusal lacks a subject correction: %s", got)
		}
	}
	if visitsOf(tr, "CoverageApply") != 1 || visitsOf(tr, "CoverageScope") != 1 || visitsOf(tr, "CoverageOrphan") != 1 {
		t.Fatalf("correction did not reach CoverageOrphan on the same attempt: %v", tr.Route())
	}
	for _, effect := range wftest.Applied(world) {
		if effect.KeyID() == "scope-request/r1/ORPHAN/r1h-l6e.10" {
			return
		}
	}
	t.Fatal("CoverageScope did not present the corrected task ID")
}

func TestDesignCoverageRequestsRejectInvalidAndDeduplicate(t *testing.T) {
	r := coverageScopeRequest{Kind: "ORPHAN", Subject: "task", Evidence: "verified quote", Proposal: "delete"}
	first, err := selectCoverageScope([]coverageScopeRequest{r, r}, 2, 0)
	if err != nil || first.Identity != "r2/ORPHAN/task" {
		t.Fatalf("%+v %v", first, err)
	}
	done, err := selectCoverageScope([]coverageScopeRequest{r, r}, 2, 1)
	if err != nil || !done.Done {
		t.Fatalf("duplicate not replayed: %+v %v", done, err)
	}
	r.Evidence = ""
	if _, err := selectCoverageScope([]coverageScopeRequest{r}, 1, 0); err == nil {
		t.Fatal("unverified request accepted")
	}
	slot := coverageScopeRequest{Kind: "GAP", Subject: "R2 / B1", Evidence: "row text", Proposal: "no safe task"}
	if _, err := selectCoverageScope([]coverageScopeRequest{slot}, 1, 0); err == nil {
		t.Fatal("composite GAP slot accepted as scope subject")
	}
	slot.Subject = "B1"
	if sel, err := selectCoverageScope([]coverageScopeRequest{slot}, 1, 0); err != nil || sel.Identity != "r1/GAP/B1" {
		t.Fatalf("bare Bn GAP: %+v %v", sel, err)
	}
}

func TestDesignCoverageSnapshotIncludesDependencyOnlyEdits(t *testing.T) {
	w := designWorld()
	changed := false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.Contains(argvString(e), "scope-request") {
			changed = true
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		argv, _ := json.Marshal(d.Args["argv"])
		if d.Adapter == "shell" && strings.Contains(string(argv), "scope-tree") {
			text := `[{"id":"e1","issue_type":"epic"},{"id":"task","parent":"e1","issue_type":"task","metadata":{"sp_size":{"files":["task.go"]}},"dependencies":[]}]`
			if changed {
				text = `[{"id":"e1","issue_type":"epic"},{"id":"task","parent":"e1","issue_type":"task","metadata":{"sp_size":{"files":["task.go"]}},"dependencies":[{"depends_on_id":"producer"}]}]`
			}
			b, _ := json.Marshal(shell.Result{Stdout: text})
			return b, true
		}
		return designScriptReads(d)
	})
	steps := append([]wftest.Step{}, designThroughCoverage()[:4]...)
	steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
	steps = append(steps, designThroughCoverage()[4:8]...)
	steps = append(steps, wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "missing goal", Proposal: "delete"}}}), wftest.AnswerAt("CoverageOrphan", "retain"), wftest.SubmitAt("CoverageDisposition", coverageApplied{}))
	steps = append(steps, designThroughCoverage()[4:]...)
	steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))
	tr := runDesign(t, Options{SkipPlanRoast: true}, w, steps...)
	if tr.Terminal() != "DesignReady" || visitsOf(tr, "CoverageRound") != 2 {
		t.Fatalf("dependency-only edit vanished: %v", tr.Route())
	}
}

func TestDesignCoverageScopeGates(t *testing.T) {
	for _, name := range []string{"CoverageOrphan", "CoverageGap"} {
		if s := designState(t, name); s.Kind != "gate" {
			t.Fatalf("%s is %s", name, s.Kind)
		}
	}
}

func TestDescendCursorThresholds(t *testing.T) {
	tree := []cursorIssue{epic("root", "", 0, 0, "sp:root"), epic("child", "root", 3, 1, "sp:root", "sp:needs-design")}
	bin, data := cursorStubBD(t, "root", tree)
	out, errb, code := runCursor(t, bin, data, "root", true, "root", "6", "20")
	if code != 0 || out != "next: child · depth: 3 · count: 2 · tripwire: none\n" {
		t.Fatalf("exit %d output %q stderr %s", code, out, errb)
	}
	for _, args := range [][]string{{"root", "0", "20"}, {"root", "6", "bad"}, {"root", "6"}} {
		_, _, code := runCursor(t, bin, data, "root", true, args...)
		if code != 2 {
			t.Fatalf("%v exit %d", args, code)
		}
	}
}

// Returning any payload to argv, truncating the snapshot, changing a record
// identity or duplicating an older decision on replay must fail this test.
func TestDesignScopeLargePayloadPersistence(t *testing.T) {
	isolate(t)
	payload := strings.Repeat("quoted \" evidence\n{ literal } ", 8192)
	if err := exec.Command("/bin/true", payload).Run(); !errors.Is(err, syscall.E2BIG) {
		t.Fatalf("fixture must exceed actual process-start argument limit: %v", err)
	}
	tree := []bd.Issue{{ID: "e1", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1"}}, {ID: "local", Parent: "e1", Type: "epic", Status: bd.Open, Description: payload, Labels: []string{"sp:e1", "sp:needs-design"}}}
	rawTree, _ := json.Marshal(tree)
	var rawRows []map[string]any
	if err := json.Unmarshal(rawTree, &rawRows); err != nil {
		t.Fatal(err)
	}
	for i, row := range rawRows {
		row["id"], row["issue_type"], row["parent"], row["status"], row["labels"] = tree[i].ID, tree[i].Type, tree[i].Parent, tree[i].Status, tree[i].Labels
		row["metadata"] = map[string]any{"sp_size": map[string]any{"files": []string{"local.go"}}}
	}
	rawTree, _ = json.Marshal(rawRows)
	var effects []wf.ExternalEffect
	capture := func(w *wftest.World, tripwire bool) {
		gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			argv, _ := json.Marshal(d.Args["argv"])
			text := ""
			switch {
			case strings.Contains(string(argv), "scope-tree"):
				text = string(rawTree)
			case tripwire && strings.Contains(string(argv), "local-cursor"):
				text = "next: local · depth: 3 · count: 4 · tripwire: fire\n[{\"id\":\"local\",\"metadata\":{\"sp_depth\":3}}]"
			default:
				return designScriptReads(d)
			}
			b, _ := json.Marshal(shell.Result{Stdout: text})
			return b, true
		})
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			a := argvOf(e)
			if len(a) > 3 && (a[3] == "checkpoint" || a[3] == "request" || a[3] == "scope-record") && !(len(a) > 5 && a[5] == "scope-initial") {
				effects = append(effects, e)
			}
		})
	}
	w := designWorld(tree...)
	capture(w, true)
	steps := append(designThroughCoverage()[:4], wftest.AnswerAt("TopSplit", "apply"), wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The tree needs two epics.", Proposed: 20}), wftest.AnswerAt("ScopeExtension", "stop"))
	runDesignWithParams(t, "", Options{}, w, map[string]string{"scope-epics": "1"}, steps...)
	for _, answer := range []string{"apply", "retain", "park", "stop"} {
		kind, subject, gate := "ORPHAN", "R7", "CoverageOrphan"
		if answer == "park" || answer == "stop" {
			kind, subject, gate = "GAP", "B7", "CoverageGap"
		}
		w = designWorld()
		capture(w, false)
		steps = append([]wftest.Step{}, designThroughCoverage()[:4]...)
		steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
		rest := designThroughCoverage()[4:]
		rest[4] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: kind, Subject: subject, Evidence: payload, Proposal: "reviewer proposal"}}})
		steps = append(steps, rest...)
		steps = append(steps, wftest.AnswerAt(gate, answer))
		runDesign(t, Options{}, w, steps...)
	}
	if len(effects) != 10 {
		t.Fatalf("generated persistence effects=%d, want checkpoint/decision plus four request/decision pairs", len(effects))
	}
	for i, e := range effects {
		name := fmt.Sprintf("%02d-%s", i, argvOf(e)[3])
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "presented.json")
			args := append([]string(nil), argvOf(e)...)
			args[4] = path
			e.Args["argv"], e.Args["dir"] = args, dir
			runtime := shell.Runtime(shell.Config{})
			wantKeys := []string{"scope-checkpoint/1", "design-scope/scope-1", "scope-request/r1/ORPHAN/R7", "design-scope/r1/ORPHAN/R7", "scope-request/r1/ORPHAN/R7", "design-scope/r1/ORPHAN/R7", "scope-request/r1/GAP/B7", "design-scope/r1/GAP/B7", "scope-request/r1/GAP/B7", "design-scope/r1/GAP/B7"}
			if e.KeyID() != wantKeys[i] {
				t.Fatalf("writer key=%q, want %q", e.KeyID(), wantKeys[i])
			}
			var first, complete []byte
			for replay := 0; replay < 2; replay++ {
				raw, err := runtime.Apply(dir, e)
				if err != nil {
					t.Fatalf("persist replay %d: %v", replay, err)
				}
				var result wf.RunResult
				if err := json.Unmarshal(raw, &result); err != nil || result.Exit != 0 {
					t.Fatalf("persist result: %s %v", raw, err)
				}
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if replay == 0 {
					first = append([]byte(nil), got...)
					complete = first
					if args[3] == "scope-record" {
						later := scopeRecordEffect("later", "later/decision", map[string]string{"evidence": payload}).(wf.ExternalEffect)
						a := argvOf(later)
						a[4] = path
						later.Args["argv"], later.Args["dir"] = a, dir
						raw, err := runtime.Apply(dir, later)
						var result wf.RunResult
						if err != nil || json.Unmarshal(raw, &result) != nil || result.Exit != 0 {
							t.Fatalf("later record: %s %v", raw, err)
						}
						actual, _ := os.ReadFile(path)
						// Compare decoded complete records: object key order is not the contract.
						lines := bytes.Split(bytes.TrimSpace(actual), []byte("\n"))
						if len(lines) != 2 || !bytes.Equal(lines[0], bytes.TrimSpace(first)) {
							t.Fatal("append changed earlier record")
						}
						var laterDoc struct {
							ID     string
							Record map[string]string
						}
						if json.Unmarshal(lines[1], &laterDoc) != nil || laterDoc.ID != "later/decision" || laterDoc.Record["evidence"] != payload {
							t.Fatal("later record incomplete")
						}
						complete = actual
					}
				} else if !bytes.Equal(complete, got) {
					t.Fatal("replay changed complete bytes after later record")
				}
				got = bytes.TrimSpace(first)
				var doc struct {
					RawTree string               `json:"rawTree"`
					Input   string               `json:"scopeInputSnapshot"`
					Request coverageScopeRequest `json:"scopeRequest"`
					ID      string               `json:"id"`
					Record  struct {
						RawTree  string               `json:"rawTree"`
						Input    string               `json:"scopeInputSnapshot"`
						Request  coverageScopeRequest `json:"scopeRequest"`
						Decision string               `json:"scopeDecision"`
					} `json:"record"`
				}
				if err := json.Unmarshal(got, &doc); err != nil {
					t.Fatalf("complete JSON: %v", err)
				}
				switch args[3] {
				case "checkpoint":
					if doc.RawTree != string(rawTree) {
						t.Fatal("checkpoint lost raw tree bytes")
					}
				case "request":
					if doc.Request.Evidence != payload || !scopeSnapshotMatches(doc.Input, string(rawTree)) {
						t.Fatal("request lost evidence/snapshot")
					}
				case "scope-record":
					if i == 1 {
						if doc.ID != "scope/1" || doc.Record.RawTree != string(rawTree) {
							t.Fatal("tripwire decision lost identity/snapshot")
						}
					} else {
						answer := []string{"apply", "retain", "park", "stop"}[(i-3)/2]
						identity := "r1/ORPHAN/R7"
						if answer == "park" || answer == "stop" {
							identity = "r1/GAP/B7"
						}
						if doc.ID != identity || doc.Record.Request.Evidence != payload || doc.Record.Decision != answer || !scopeSnapshotMatches(doc.Record.Input, string(rawTree)) {
							t.Fatal("coverage decision lost identity/answer/snapshot")
						}
					}
				}
			}
			// Make the decoder write partial bytes and fail at the real replacement
			// target. Neither presented JSON nor history may be truncated by failure.
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\nprintf partial\nexit 42\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			if args[3] == "scope-record" {
				args[5] = "failed/new-decision"
			}
			e.Args["argv"] = args
			raw, err := runtime.Apply(dir, e)
			if err != nil {
				t.Fatal(err)
			}
			var result wf.RunResult
			if err := json.Unmarshal(raw, &result); err != nil || result.Exit == 0 {
				t.Fatalf("failed persistence reported success: %s %v", raw, err)
			}
			got, _ := os.ReadFile(path)
			if !bytes.Equal(got, complete) {
				t.Fatal("failed persistence changed previous bytes")
			}
			leftovers, err := filepath.Glob(path + ".*")
			if err != nil || len(leftovers) != 0 {
				t.Fatalf("temporary replacement leaked: %v %v", leftovers, err)
			}

		})
	}
}

func scopeSnapshotMatches(snapshot, rawTree string) bool {
	var doc struct{ RawTree string }
	return json.Unmarshal([]byte(snapshot), &doc) == nil && doc.RawTree == rawTree
}

// A persistence failure must be checked before the presented gate or the
// decision consumer can run. Exit 42 is also measured above from a real writer.
func TestDesignScopePersistenceFailureStopsConsumers(t *testing.T) {
	for _, target := range []string{"checkpoint", "request", "tripwire-record", "coverage-record"} {
		t.Run(target, func(t *testing.T) {
			w := designWorld()
			steps := append([]wftest.Step{}, designThroughCoverage()[:4]...)
			steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
			script, marker, consumer := scopePresentScript, "request", "CoverageOrphan"
			if target == "checkpoint" || target == "tripwire-record" {
				w = flatScopeWorld(t, 81)
				marker, consumer = "checkpoint", "ScopeReason"
				if target == "tripwire-record" {
					script, marker, consumer = scopeRecordScript, "scope-record", "ScopeFrozen"
					steps = append(steps, wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The files exceed scope.", Proposed: 100}), wftest.AnswerAt("ScopeExtension", "freeze"))
				}
			} else {
				rest := designThroughCoverage()[4:]
				rest[4] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "verified", Proposal: "delete"}}})
				steps = append(steps, rest...)
				if target == "coverage-record" {
					script, marker, consumer = scopeRecordScript, "scope-record", "CoverageDisposition"
					steps = append(steps, wftest.AnswerAt("CoverageOrphan", "apply"))
				}
			}
			args := []string{"bash", "-c", script, marker}

			if target == "coverage-record" {
				args = append(args, "/records/"+designScopeHistoryPath, "r1/ORPHAN/task")
			}
			wftest.Exit(w, 42, args...)
			tr := runDesign(t, Options{}, w, steps...)
			if tr.Terminal() != "DesignStopped" || visitsOf(tr, consumer) != 0 {
				t.Fatalf("failed %s advanced to %s: %v", target, consumer, tr.Route())
			}
			noFailurePassed(t, tr)
		})
	}
}
