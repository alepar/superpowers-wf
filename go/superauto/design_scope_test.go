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
	"slices"
	"strings"
	"syscall"
	"testing"
)

func scopeShellEnv(t *testing.T, dir string) []string {
	t.Helper()
	return append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_DATA_HOME="+dir, "XDG_STATE_HOME="+dir, "XDG_CACHE_HOME="+dir)
}

func TestDesignScopeHistoryReplayAfterLaterRecord(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	dir := t.TempDir()
	log := filepath.Join(dir, "updates")
	stub := `#!/usr/bin/env bash
set -e
case $1 in
list) cat "$TREE";;
children) if [ "$2" = empty ]; then echo '[]'; else echo '[{"id":"child"}]'; fi;;
update) printf '%s\n' "$*" >> "$UPDATES";;
*) exit 2;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	// The sizes as bd stores them: a files-only object, a malformed string, a
	// complete declaration, none.
	marked := func(id, typ, size string) string {
		return `{"id":"` + id + `","parent":"root","issue_type":"` + typ + `","status":"open","labels":["sp:root","sp:needs-design"],"metadata":{"sp_size":` + size + `}}`
	}
	tree := "[" + strings.Join([]string{
		marked("empty", "epic", "null"), marked("nonempty", "epic", "null"),
		marked("filesonly", "task", `"{\"files\":[\"a.go\"]}"`), marked("malformed", "task", `"{files:"`),
		marked("complete", "task", `{"files":["a.go"],"criteria":1,"interfaces":[],"open_questions":[]}`), marked("unsized", "task", `"null"`),
		`{"id":"plain","parent":"root","issue_type":"task","status":"open","labels":["sp:root"]}`,
	}, ",") + "]"
	treeFile := filepath.Join(dir, "tree.json")
	if err := os.WriteFile(treeFile, []byte(tree), 0600); err != nil {
		t.Fatal(err)
	}
	// Review F5a-5: only a size that passes CursorRepair's own validation
	// lets the freeze drop a task's marker.
	unmark := frozenMarkerRemovals("root", tree)
	if !slices.Equal(unmark, []string{"complete"}) {
		t.Fatalf("freeze would unmark %v, want the task with a complete valid size only", unmark)
	}
	// The script unmarks only what it is handed, and only a still-marked open task.
	cmd := exec.Command("bash", "-c", freezePromotionsScript, "freeze", "root", strings.Join(append(unmark, "plain", "nonempty", "gone"), " "))
	cmd.Env = append(scopeShellEnv(t, dir), "PATH="+dir+":"+os.Getenv("PATH"), "UPDATES="+log, "TREE="+treeFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("freeze: %v %s", err, out)
	}
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "update empty -t task --remove-label sp:needs-design --add-label sp:frozen-promotion\nupdate complete --remove-label sp:needs-design\n" {
		t.Fatalf("unsafe freeze: %s", out)
	}
}

func TestDesignCoverageScopeSourceOrderReplayAndRoundCap(t *testing.T) {
	t.Parallel()
	requests := []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "no goal", Proposal: "delete"}, {Kind: "GAP", Subject: "B7", Evidence: "row text", Proposal: "no safe task"}}
	w := designWorld()
	steps := designThroughCoverage()
	steps[7] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: requests})
	steps = append(steps, wftest.SubmitAt("CoverageDisposition", coverageApplied{TreeChanged: true}),
		wftest.CrashAfterIntent("shell", "run"), wftest.Resume(),
		wftest.SubmitAt("CoverageDisposition", coverageApplied{}))
	round2 := designThroughCoverage()[3:]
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
	t.Parallel()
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
	steps := append([]wftest.Step{}, designThroughCoverage()[:3]...)
	steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
	steps = append(steps, designThroughCoverage()[3:7]...)
	steps = append(steps, wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "no goal", Proposal: "delete"}}}),
		wftest.AnswerAt("CoverageOrphan", "retain"), wftest.SubmitAt("CoverageDisposition", coverageApplied{}))
	// The engine sees the human edit even if the agent returns false.
	steps = append(steps, designThroughCoverage()[3:]...)
	steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))
	tr := runDesign(t, Options{SkipPlanRoast: true}, w, steps...)
	if tr.Terminal() != "DesignReady" || visitsOf(tr, "CoverageRound") != 2 {
		t.Fatalf("human edit not accounted: %v", tr.Route())
	}
}

func TestDesignCoverageScopeInteractiveAndAutonomous(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"ORPHAN", "GAP"} {
		t.Run(kind, func(t *testing.T) {
			subject := "task"
			if kind == "GAP" {
				subject = "B7"
			}
			req := coverageScopeRequest{Kind: coverageScopeKind(kind), Subject: subject, Evidence: "verified quote", Proposal: "reviewer proposal"}
			steps := designThroughCoverage()
			steps[7] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{req}})
			interactive := append([]wftest.Step{}, steps[:3]...)
			interactive = append(interactive, wftest.AnswerAt("TopSplit", "apply"))
			interactive = append(interactive, steps[3:]...)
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
	t.Parallel()
	const badSubject = "R30 / r1h-l6e.10 - render.Grid.Line, render.Grid.Circle and render.Grid.Blend are delivered but consumed by no scene"
	bad := coverageScopeRequest{Kind: "ORPHAN", Subject: badSubject, Evidence: "the render primitives have no consumers", Proposal: "delete the task"}
	corrected := bad
	corrected.Subject = "r1h-l6e.10"

	prefix := designThroughCoverage()
	steps := append([]wftest.Step{}, prefix[:3]...)
	steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
	steps = append(steps, prefix[3:7]...)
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
		if effect.KeyID() == "scope-request/r1%2FORPHAN%2Fr1h-l6e.10" {
			return
		}
	}
	t.Fatal("CoverageScope did not present the corrected task ID")
}

func TestDesignCoverageRequestsRejectInvalidAndDeduplicate(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	steps := append([]wftest.Step{}, designThroughCoverage()[:3]...)
	steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
	steps = append(steps, designThroughCoverage()[3:7]...)
	steps = append(steps, wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "missing goal", Proposal: "delete"}}}), wftest.AnswerAt("CoverageOrphan", "retain"), wftest.SubmitAt("CoverageDisposition", coverageApplied{}))
	steps = append(steps, designThroughCoverage()[3:]...)
	steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))
	tr := runDesign(t, Options{SkipPlanRoast: true}, w, steps...)
	if tr.Terminal() != "DesignReady" || visitsOf(tr, "CoverageRound") != 2 {
		t.Fatalf("dependency-only edit vanished: %v", tr.Route())
	}
}

func TestDesignCoverageScopeGates(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"CoverageOrphan", "CoverageGap"} {
		if s := designState(t, name); s.Kind != "gate" {
			t.Fatalf("%s is %s", name, s.Kind)
		}
	}
}

func TestDescendCursorThresholds(t *testing.T) {
	t.Parallel()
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
	// A request's evidence is agent output, capped by its maxlen (sw-kjlr):
	// the request record stays past the argument limit through its tree
	// snapshot.
	requestEvidence := payload[:2400]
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
	steps := append(designThroughCoverage()[:3], wftest.AnswerAt("TopSplit", "apply"), wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The tree needs two epics.", Proposed: 20}), wftest.AnswerAt("ScopeExtension", "stop"))
	runDesignWithParams(t, "", Options{}, w, map[string]string{"scope-epics": "1"}, steps...)
	for _, answer := range []string{"apply", "retain", "park", "stop"} {
		kind, subject, gate := "ORPHAN", "R7", "CoverageOrphan"
		if answer == "park" || answer == "stop" {
			kind, subject, gate = "GAP", "B7", "CoverageGap"
		}
		w = designWorld()
		capture(w, false)
		steps = append([]wftest.Step{}, designThroughCoverage()[:3]...)
		steps = append(steps, wftest.AnswerAt("TopSplit", "apply"))
		rest := designThroughCoverage()[3:]
		rest[4] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: coverageScopeKind(kind), Subject: subject, Evidence: requestEvidence, Proposal: "reviewer proposal"}}})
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
			wantKeys := []string{"scope-checkpoint/1", "design-scope/scope-1", "scope-request/r1%2FORPHAN%2FR7", "design-scope/r1%2FORPHAN%2FR7", "scope-request/r1%2FORPHAN%2FR7", "design-scope/r1%2FORPHAN%2FR7", "scope-request/r1%2FGAP%2FB7", "design-scope/r1%2FGAP%2FB7", "scope-request/r1%2FGAP%2FB7", "design-scope/r1%2FGAP%2FB7"} // engine v0.4.18: a bound part's "/" is escaped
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
					if doc.Request.Evidence != requestEvidence || !scopeSnapshotMatches(doc.Input, string(rawTree)) {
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
						if doc.ID != identity || doc.Record.Request.Evidence != requestEvidence || doc.Record.Decision != answer || !scopeSnapshotMatches(doc.Record.Input, string(rawTree)) {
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
	t.Parallel()
	for _, target := range []string{"checkpoint", "request", "tripwire-record", "coverage-record"} {
		t.Run(target, func(t *testing.T) {
			w := designWorld()
			steps := append([]wftest.Step{}, designThroughCoverage()[:3]...)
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
				rest := designThroughCoverage()[3:]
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

// coverageWriterRun drives the design to an open CoverageApply; tree is what
// the graph gate's tree read returns from then on.
func coverageWriterRun(t *testing.T, tree *[]map[string]any) (*harness, wf.RunID) {
	t.Helper()
	d := designHarness("")
	w := designWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, *tree...)
		}
		return designScriptReads(d)
	})
	h := newHarness(t, d, skillsRootFor(t), w)
	run, err := h.e.Run(d, map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available",
		HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt", "runTag": "demo-tag"}, Options{Autonomous: true, SkipPlanRoast: true})
	if err != nil {
		t.Fatal(err)
	}
	acceptAt(t, h, run, "RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}})
	acceptAt(t, h, run, "Decompose", designPlan{EpicID: "e1"})
	acceptAt(t, h, run, "PromoReview", promoOut{Status: promoComplete, Rows: []promoRow{}})
	acceptAt(t, h, run, "CoverageCanon", coverageCanonSample)
	acceptAt(t, h, run, "CoverageReview", coverageReviewSample)
	acceptAt(t, h, run, "CoverageReview2", coverageReviewSample)
	acceptAt(t, h, run, "CoverageUnion", coverageUnionSample)
	return h, run
}

func pendingMarker(b map[string]any) { b["labels"] = []string{"sp:e1", "sp:needs-design"} }

// Guidance, not containment: a coverage writer is not refused for a pending
// marker on a sized task it never touched (CursorRepair removes the marker or
// promotes the task on the cursor's own route), and a degraded GAP
// disposition is not refused for the wording of its ledger line (no ledger
// exists here at all).
func TestCoverageWritersAcceptedWithStrayMarkerAndFreeLedgerWording(t *testing.T) {
	t.Parallel()
	var tree []map[string]any
	h, run := coverageWriterRun(t, &tree)
	tree = []map[string]any{dumpBead("e1.9", "stray", pendingMarker)}
	acceptAt(t, h, run, "CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "GAP", Subject: "B7", Evidence: "row text", Proposal: "no safe task"}}})
	acceptAt(t, h, run, "CoverageDisposition", coverageApplied{Degraded: true})
	h.next(run)
	if st := h.status(run); st.Phase == wf.RunEnded {
		t.Fatalf("run ended at %s (%s): want it past the coverage writers", st.Terminal, st.Cause)
	}
}

// The markers the cursor's own correction cannot settle from the bead's data
// are the coverage writer's to fix first: every such bead is listed in one
// refusal with what to write, a self-correcting marker beside them is not,
// and the same hand-back is accepted once the beads are fixed.
func TestCoverageWriterRefusedForMarkersTheCursorCannotCorrect(t *testing.T) {
	t.Parallel()
	var tree []map[string]any
	h, run := coverageWriterRun(t, &tree)
	noSize := func(b map[string]any) { delete(b["metadata"].(map[string]any), metaSize) }
	tree = []map[string]any{
		dumpBead("e1.1", "sized", pendingMarker),
		dumpBead("e1.2", "unsized", pendingMarker, noSize),
		dumpBead("e1.3", "orphan", pendingMarker, func(b map[string]any) { b["parent"] = "gone" }),
		dumpBead("e1.4", "defect", pendingMarker, func(b map[string]any) { b["issue_type"] = "bug" }),
	}
	out := coverageApplied{Requests: []coverageScopeRequest{{Kind: "GAP", Subject: "B7", Evidence: "row text", Proposal: "no safe task"}}}
	// e1.4 is not a material task: the cursor's own correction removes its
	// marker now, so the writer is no longer asked to.
	// e1.3's parent chain does not reach the root: it may be another epic's
	// bead with a stale label, so the writer is told nothing about it (post-cap
	// review, finding 2). The cursor excludes it in the run's own records.
	in := refuseOpenAt(t, h, run, "CoverageApply", out, "cursor-hold-repairable", "You have the tree in hand",
		`e1.2 "unsized": missing sp_size declaration`, "bd update e1.2 --set-metadata 'sp_size=")
	res, err := h.e.Validate(run, in.Name, wf.Submission{Output: json.RawMessage(`{"treeChanged":false,"degraded":false,"requests":[]}`)})
	if refusal := strings.Join(res.Refusal, "\n"); err != nil || strings.Contains(refusal, "e1.1") || strings.Contains(refusal, "e1.4") {
		t.Fatalf("a marker the cursor corrects itself (e1.1, e1.4) was listed: %+v, %v", res, err)
	} else if strings.Contains(refusal, "its parent chain does not reach") || strings.Contains(refusal, "bd update e1.3") {
		t.Fatalf("a write to a bead that is not under the root was suggested:\n%s", refusal)
	}
	tree = []map[string]any{
		dumpBead("e1.1", "sized", pendingMarker),
		dumpBead("e1.2", "unsized", pendingMarker),
		dumpBead("e1.3", "orphan", pendingMarker),
		dumpBead("e1.4", "defect", func(b map[string]any) { b["issue_type"] = "bug" }),
	}
	acceptAt(t, h, run, "CoverageApply", out)
	// The disposition is held to the same check.
	tree[1] = dumpBead("e1.2", "unsized", pendingMarker, noSize)
	refuseOpenAt(t, h, run, "CoverageDisposition", coverageApplied{}, "cursor-hold-repairable", `e1.2 "unsized": missing sp_size declaration`)
	tree[1] = dumpBead("e1.2", "unsized", pendingMarker)
	acceptAt(t, h, run, "CoverageDisposition", coverageApplied{})
}

// Review F5a-2: the cursor also selects a marked root, which cannot be
// designed: the writer is given the command. A marked epic whose parent chain
// does not reach the root is not the writer's: the cursor excludes it.
func TestCoverageWriterRefusedForMarkedEpicsTheCursorCannotDesign(t *testing.T) {
	t.Parallel()
	var tree []map[string]any
	h, run := coverageWriterRun(t, &tree)
	epic := func(b map[string]any) { b["issue_type"] = "epic" }
	tree = []map[string]any{
		dumpBead("e1", "root", pendingMarker, epic, func(b map[string]any) { delete(b, "parent") }),
		dumpBead("e1.5", "adrift", pendingMarker, epic, func(b map[string]any) { b["parent"] = "gone" }),
		dumpBead("e1.6", "pending subepic", pendingMarker, epic),
	}
	in := refuseOpenAt(t, h, run, "CoverageApply", coverageApplied{}, "cursor-hold-repairable",
		`e1 "root"`, "bd update e1 --remove-label sp:needs-design")
	res, err := h.e.Validate(run, in.Name, wf.Submission{Output: json.RawMessage(`{"treeChanged":false,"degraded":false,"requests":[]}`)})
	if err != nil || strings.Contains(strings.Join(res.Refusal, "\n"), "e1.6") {
		t.Fatalf("a pending subepic the cursor can design was listed: %+v, %v", res, err)
	}
	// e1.5 is not under the root: no write to it is suggested.
	if refusal := strings.Join(res.Refusal, "\n"); strings.Contains(refusal, "its parent chain does not reach") || strings.Contains(refusal, "bd update e1.5") {
		t.Fatalf("a write to a bead that is not under the root was suggested:\n%s", refusal)
	}
}

// Review F5a-4: a size that does not decode is listed per bead with its
// command, every offender in one refusal, not as the first parse error only.
func TestCoverageWriterListsEveryUndecodableSize(t *testing.T) {
	t.Parallel()
	var tree []map[string]any
	h, run := coverageWriterRun(t, &tree)
	badSize := func(b map[string]any) { b["metadata"].(map[string]any)[metaSize] = "{files:" }
	tree = []map[string]any{
		dumpBead("e1.2", "first", pendingMarker, badSize),
		dumpBead("e1.3", "second", pendingMarker, badSize),
	}
	refuseOpenAt(t, h, run, "CoverageApply", coverageApplied{}, "cursor-hold-repairable",
		`e1.2 "first": its sp_size does not decode`, "bd update e1.2 --set-metadata 'sp_size=",
		`e1.3 "second": its sp_size does not decode`, "bd update e1.3 --set-metadata 'sp_size=")
}

// Review F5a-2: once the run no longer descends (frozen or flat scope), a
// marked epic stays pending and first in the cursor's order, so the marked
// tasks behind it are never selected: they are the writer's. While the run
// still descends they are CursorRepair's and not listed.
func TestCursorHoldListsMarkedTasksTheCursorWillNotReach(t *testing.T) {
	t.Parallel()
	needs := []string{"sp:r", "sp:needs-design"}
	size := leafSizeForTest()
	tree := gateTree{Root: "r", Beads: []gateBead{
		{ID: "r", Type: "epic", Status: "open"},
		{ID: "r.1", Title: "frozen subepic", Type: "epic", Status: "open", Parent: "r", Labels: needs},
		{ID: "r.2", Title: "behind", Type: "task", Status: "open", Parent: "r", Labels: needs, Size: size},
	}}
	if err := cursorHoldRefusal(tree, false); err != nil {
		t.Fatalf("descending run: %v", err)
	}
	err := cursorHoldRefusal(tree, true)
	if err == nil || !strings.Contains(err.Error(), `r.2 "behind"`) || !strings.Contains(err.Error(), "bd update r.2 --remove-label sp:needs-design") || strings.Contains(err.Error(), "r.1") {
		t.Fatalf("no descent: %v", err)
	}
	// No pending epic ahead: the cursor selects the task and CursorRepair corrects it.
	tree.Beads[1].Labels = []string{"sp:r"}
	if err := cursorHoldRefusal(tree, true); err != nil {
		t.Fatalf("no epic ahead: %v", err)
	}
}

// Final review P1: descend-cursor prints an epic's explicit sp_depth as it
// is, and readLocalSelection refuses a depth below 1, so a marked epic with
// sp_depth 0 can never be designed and only a person gate is left. The
// writer is given the depth to set.
func TestCoverageWriterRefusedForMarkedEpicWithUnusableDepth(t *testing.T) {
	t.Parallel()
	var tree []map[string]any
	h, run := coverageWriterRun(t, &tree)
	epic := func(b map[string]any) { b["issue_type"] = "epic" }
	depth := func(v any) func(map[string]any) {
		return func(b map[string]any) { b["metadata"].(map[string]any)["sp_depth"] = v }
	}
	tree = []map[string]any{
		dumpBead("e1.5", "zero depth", pendingMarker, epic, depth("0")),
		dumpBead("e1.6", "good depth", pendingMarker, epic, depth("1")),
		dumpBead("e1.7", "no depth", pendingMarker, epic),
	}
	in := refuseOpenAt(t, h, run, "CoverageApply", coverageApplied{}, "cursor-hold-repairable",
		`e1.5 "zero depth"`, "bd update e1.5 --set-metadata sp_depth=1")
	res, err := h.e.Validate(run, in.Name, wf.Submission{Output: json.RawMessage(`{"treeChanged":false,"degraded":false,"requests":[]}`)})
	if got := strings.Join(res.Refusal, "\n"); err != nil || strings.Contains(got, "e1.6") || strings.Contains(got, "e1.7") {
		t.Fatalf("an epic with a usable depth was listed: %+v, %v", res, err)
	}
	tree[0] = dumpBead("e1.5", "zero depth", pendingMarker, epic, depth("1"))
	acceptAt(t, h, run, "CoverageApply", coverageApplied{})
}

// Final review P2: with no descent left, only the marked tasks that sort
// after a pending epic in the cursor's own order are never selected. A task
// ordered before the epic is selected and corrected by CursorRepair.
func TestCursorHoldFollowsTheCursorOrder(t *testing.T) {
	t.Parallel()
	row := func(id, typ string, order int) string {
		return fmt.Sprintf(`{"id":%q,"title":%q,"parent":"r","issue_type":%q,"status":"open","labels":["sp:r","sp:needs-design"],"metadata":{"sp_order":"%d","sp_size":{"files":["a.go"],"criteria":1,"interfaces":[],"open_questions":[]}}}`, id, id, typ, order)
	}
	dump := func(rows ...string) gateTree {
		return mustGateTree(`{"root":"r","tree":[` + strings.Join(rows, ",") + `]}`)
	}
	// r.1 (task) before r.2 (epic): the cursor selects r.1 first.
	if err := cursorHoldRefusal(dump(row("r.1", "task", 1), row("r.2", "epic", 2)), true); err != nil {
		t.Fatalf("a task ordered before the pending epic was handed to the writer: %v", err)
	}
	// The epic first: the task behind it is never selected. A task ahead of
	// the epic is still CursorRepair's.
	err := cursorHoldRefusal(dump(row("r.1", "task", 3), row("r.2", "epic", 2), row("r.3", "task", 1)), true)
	if err == nil || !strings.Contains(err.Error(), `r.1 "r.1"`) || strings.Contains(err.Error(), "r.3") {
		t.Fatalf("epic ordered between two tasks: %v", err)
	}
}
