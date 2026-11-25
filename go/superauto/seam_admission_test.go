package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestFreshDesignBypassesKeyAbstractions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, brainstorm, next string
		run                    func(*testing.T, ...wftest.Step) *wftest.Trace
	}{
		{"root", "RootBrainstorm", "Decompose", func(t *testing.T, steps ...wftest.Step) *wftest.Trace {
			return runDesign(t, Options{Autonomous: true}, designWorld(), steps...)
		}},
		{"local", "LocalBrainstorm", "LocalDecompose", func(t *testing.T, steps ...wftest.Step) *wftest.Trace {
			return runLocalDesign(t, newGateWorld(), steps...)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := tc.run(t, wftest.SubmitAt(tc.brainstorm, brainstormOut{Spec: Spec{Goal: "demo goal"}}))
			var next string
			for _, record := range records(trace, wf.JournalInstructionIssued) {
				next = record.State
			}
			if next != tc.next {
				t.Fatalf("after %s offered %s, want %s (route %v)", tc.brainstorm, next, tc.next, trace.Route())
			}
		})
	}
}

func TestNewBriefOmitsStoredAbstractionDigests(t *testing.T) {
	t.Parallel()
	needBash(t)
	description := strings.Join([]string{
		"## Global Constraints",
		"Keep portable",
		"<!-- key-abstractions digest: begin -->",
		"- obsolete root advice",
		"<!-- local-key-abstractions: child begin -->",
		"- obsolete local advice",
		"<!-- local-key-abstractions: child end -->",
		"<!-- key-abstractions digest: end -->",
		"Keep deterministic {literal}",
		"<!-- local-key-abstractions: old begin -->",
		"- obsolete standalone advice",
		"<!-- local-key-abstractions: old end -->",
		"## Acceptance",
	}, "\n")
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Set(w, bd.Show("t1"), bd.Issue{ID: "t1", Title: "Task t1", Description: description, Status: bd.Open})
	trace := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}),
		wftest.WithAssets(taskPromptsRoot(t)), wftest.WithParams(harnessParams(t)),
		wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(taskScript(headH1)[:1]...)
	prompt := firstIssued(t, trace)["Implement"].Prompt
	if strings.Contains(prompt, "obsolete root advice") || !strings.Contains(prompt, "Keep portable") {
		t.Error("Implement dispatched the raw bead description or dropped its active constraints")
	}
	want := "# t1: Task t1\n\n## Global Constraints\nKeep portable\nKeep deterministic {literal}\n## Acceptance\n"
	for _, effect := range wftest.Applied(w) {
		if fmt.Sprint(effect.Key) == "task-brief/t1" {
			argv := argvOf(effect)
			path := filepath.Join(t.TempDir(), "brief.md")
			cmd := exec.Command(argv[0], append(argv[1:len(argv)-1], path)...)
			cmd.Stdin = strings.NewReader(effect.Args["stdin"].(string))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("write brief: %v: %s", err, out)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Fatalf("brief = %q, want %q", got, want)
			}
			return
		}
	}
	t.Fatalf("workflow never wrote the task brief: route %v, applied %+v", trace.Route(), wftest.Applied(w))
}

// Cut the baseline traces before and after the old state's first offer, after
// it selected its old edge, and after that edge settled.
func TestAdoptRetiredKeyAbstractionsStates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, legacy, next string
		def                func() *wf.Def
		world              func() *wftest.World
	}{
		{"root", "KeyAbs", "Decompose", func() *wf.Def { return designHarness("") }, func() *wftest.World { return designWorld() }},
		{"local", "LocalKeyAbs", "LocalDecompose", localDesignHarness, newGateWorld},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join("testdata", "replay", "key-abs-"+tc.name+"-3de6c8a6.json")
			history, err := replayFixtureRecords(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, cut := range []struct {
				name    string
				kind    wf.JournalKind
				include bool
			}{
				{"before offer", wf.JournalInstructionIssued, false},
				{"after offer", wf.JournalInstructionIssued, true},
				{"after acceptance", wf.JournalAccepted, true},
				{"after transition", wf.JournalTransition, true},
			} {
				t.Run(cut.name, func(t *testing.T) {
					at := slices.IndexFunc(history, func(r wf.JournalRecord) bool {
						return r.State == tc.legacy && r.Kind == cut.kind
					})
					if at < 0 {
						t.Fatalf("fixture lacks %s %s", tc.legacy, cut.kind)
					}
					if cut.include {
						at++
					}
					prefix := history[:at]
					run := prefix[0].Run
					world := tc.world()
					journal := journalReplay(t, prefix)
					adapters := wf.NewAdapters()
					if err := adapters.Register(world); err != nil {
						t.Fatal(err)
					}
					dir := t.TempDir()
					h := &harness{t: t, e: wf.NewEngine(journal, adapters, wf.EngineOptions{
						Workspace: absoluteTestPath(t, "."), Assets: skillsRootFor(t),
						Defs: []*wf.Def{tc.def()}, Adopt: true, RunDir: func(wf.RunID) string { return dir },
					})}
					if cut.kind == wf.JournalInstructionIssued {
						acceptAt(t, h, run, tc.legacy, keyAbsOut{Section: keyAbsHeading})
					}
					open := h.next(run)
					if !slices.ContainsFunc(open, func(in wf.Instruction) bool { return strings.HasSuffix(in.State, "/"+tc.next) }) {
						t.Fatalf("after adopting %s, want %s, got %+v", tc.legacy, tc.next, open)
					}
					var oldWrite bool
					for _, e := range wftest.Applied(world) {
						key := fmt.Sprint(e.Key)
						oldWrite = oldWrite || strings.HasPrefix(key, "key-abstractions") || strings.HasPrefix(key, "local-abs-")
					}
					if oldWrite != (cut.kind == wf.JournalAccepted) {
						t.Errorf("retired effect applied = %v, want it only for an already selected edge", oldWrite)
					}
				})
			}
		})
	}
}

func TestResumedTaskPrepareKeepsRecordedWriterAndFiltersDispatch(t *testing.T) {
	t.Parallel()
	const oldDescription = "Keep portable\n<!-- key-abstractions digest: begin -->\nobsolete root advice\n<!-- key-abstractions digest: end -->"
	assets := taskPromptsRoot(t)
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Set(w, bd.Show("t1"), bd.Issue{ID: "t1", Title: "Task t1", Description: oldDescription, Status: bd.Open})
	w = withNoLedger(w)
	def := codeHarness(false)
	params := harnessParams(t)
	params["build-command"] = "go test ./..."
	trace := wftest.New(def, wftest.WithOptions(Options{Autonomous: true}),
		wftest.WithAssets(assets), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).
		Run(taskScript(headH1)[:1]...)
	history := slices.Clone(trace.Journal())
	prepare := -1
	marshal := func(value any) json.RawMessage {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for i := range history {
		record := &history[i]
		if record.Kind != wf.JournalAccepted || (record.State != "TaskBrief" && record.State != "TaskPrepare") {
			continue
		}
		var accepted wf.AcceptedData
		if err := json.Unmarshal(record.Data, &accepted); err != nil {
			t.Fatal(err)
		}
		if record.State == "TaskBrief" {
			accepted.Output = marshal(codeBriefOut{ID: "t1", Title: "Task t1", Description: oldDescription})
		} else {
			for j := range accepted.Plan.Steps {
				for k := range accepted.Plan.Steps[j].Effects {
					effect := &accepted.Plan.Steps[j].Effects[k]
					if !strings.HasPrefix(effect.Key, "task-brief/") {
						continue
					}
					argv := effect.Args["argv"].([]any)
					argv[2] = `mkdir -p "$(dirname "$1")" && cat > "$1"`
					effect.Args["stdin"] = "# t1: Task t1\n\n" + oldDescription + "\n"
					prepare = i
				}
			}
		}
		record.Data = marshal(accepted)
	}
	if prepare < 0 {
		t.Fatal("missing recorded TaskPrepare writer")
	}
	history[0].DefHash = "sha256:historical-task-brief"
	journal := journalReplay(t, history[:prepare+1])
	replayWorld := newGateWorld()
	newTracker(replayWorld, trackedBead{ID: "t1"})
	wftest.Set(replayWorld, bd.Show("t1"), bd.Issue{ID: "t1", Title: "Task t1", Description: oldDescription, Status: bd.Open})
	adapters := wf.NewAdapters()
	if err := adapters.Register(withNoLedger(replayWorld)); err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	h := &harness{t: t, e: wf.NewEngine(journal, adapters, wf.EngineOptions{
		Workspace: absoluteTestPath(t, "."), Assets: assets, Defs: []*wf.Def{def}, Adopt: true,
		RunDir: func(wf.RunID) string { return runDir },
	})}
	instructions := h.next(history[0].Run)
	var writerResumed bool
	for _, e := range wftest.Applied(replayWorld) {
		if fmt.Sprint(e.Key) == "task-brief/t1" {
			stdin, _ := e.Args["stdin"].(string)
			writerResumed = strings.Contains(stdin, oldDescription)
		}
	}
	if !writerResumed {
		t.Fatal("did not finish the historical writer with its recorded input")
	}
	for _, in := range instructions {
		if strings.HasSuffix(in.State, "/Implement") {
			if strings.Contains(in.Prompt, "obsolete root advice") || !strings.Contains(in.Prompt, "Keep portable") {
				t.Error("resumed Implement dispatched the retired digest or omitted the active constraint")
			}
			return
		}
	}
	t.Fatalf("no Implement instruction after replay: %v", instructions)
}

func TestTrackerAdmissionChecksDeclaredSeamClass(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, metadata, report string
		want                   bool
	}{
		{"ordinary", "", "", true},
		{"renamed seam", "P", "P", true},
		{"invalid", "X", "X", false},
		{"missing class in handback", "V", "", false},
		{"missing class on bead", "", "N", false},
		{"mismatch", "N", "P", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree, err := parseGateDump([]byte(fmt.Sprintf(`{"root":"e","tree":[{"id":"e.1","title":"Split file: backend.go","parent":"e","status":"open","issue_type":"task","metadata":{%s}}]}`,
				optionalSeamJSON("sp_seam_class", tc.metadata))))
			if err != nil {
				t.Fatal(err)
			}
			raw := fmt.Sprintf(`{"id":"e.1","title":"Split file: backend.go","obligation":{"requirement":"B1","failure":"mixed dispatch","directCheck":"backend matrix"}%s}`, optionalSeamJSON("seamClass", tc.report, ","))
			var item WorkItem
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				t.Fatal(err)
			}
			err = checkTrackerAdmission(trackerBaseline{}, tree, "e", []WorkItem{item}, nil)
			if (err == nil) != tc.want {
				t.Fatalf("admission = %v, want accepted %v", err, tc.want)
			}
		})
	}
}

func optionalSeamJSON(key, value string, prefix ...string) string {
	if value == "" {
		return ""
	}
	return strings.Join(prefix, "") + fmt.Sprintf("%q:%q", key, value)
}
