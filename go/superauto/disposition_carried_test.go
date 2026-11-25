package superauto

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A superdesign run recorded before the workflow read the scope decision
// (p-after probe superdesign-super-design-CoverageDisposition/0001, definition
// sha256:1aefdcb5, journal sha256 25a402be..., Seq 1..233): its GAP request
// r1/GAP/B12 was answered park, and its CoverageDisposition agent was told to
// run the jq read itself (the harness refused it). Adopted onto the current
// superdesign definition, whether the run had only entered CoverageDisposition
// (Seq 223) or already had the attempt open (Seq 232), the prompt fetched
// after adoption carries the recorded decision, read by the workflow.
func TestCarriedDispositionAdoptsWithTheRecordedDecision(t *testing.T) {
	t.Parallel()
	f, err := os.Open("testdata/replay/disposition-carried-1aefdcb5.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var all []wf.JournalRecord
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var r wf.JournalRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
	}
	if err := sc.Err(); err != nil || len(all) != 233 {
		t.Fatalf("fixture: %d records, %v", len(all), err)
	}
	history, err := os.ReadFile("testdata/replay/disposition-carried-1aefdcb5-decisions.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	skills, err := filepath.Abs("../../skills")
	if err != nil {
		t.Fatal(err)
	}
	var def *wf.Def
	for _, r := range Registrations() {
		if r.Def.Name() == EntrySuperDesign {
			def = r.Def
		}
	}
	// The open attempt was handed out with claim 49acf50fbdc99724 (Seq 231)
	// and started (232); its first prompt fetch (233) is cut, so the adopted
	// definition renders it.
	for _, tc := range []struct {
		name, claim string
		last        int64
	}{{"entered, not yet issued", "", 223}, {"attempt open, prompt not yet fetched", "49acf50fbdc99724", 232}} {
		t.Run(tc.name, func(t *testing.T) {
			var recs []wf.JournalRecord
			for _, r := range all {
				if r.Seq <= tc.last {
					recs = append(recs, r)
				}
			}
			run := recs[0].Run
			j := wf.MemJournal()
			unlock, err := j.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range recs {
				if err := j.Append(r); err != nil {
					t.Fatal(err)
				}
			}
			unlock()
			w := designWorld()
			reads := 0
			gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				var argv []string
				raw, _ := json.Marshal(d.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				if len(argv) > 3 && argv[3] == "scope-decisions" {
					reads++
					out, _ := json.Marshal(shell.Result{Stdout: argv[len(argv)-1] + "\n" + string(history)})
					return out, true
				}
				return designScriptReads(d)
			})
			reg := wf.NewAdapters()
			if err := reg.Register(w); err != nil {
				t.Fatal(err)
			}
			runDir := t.TempDir()
			e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skills, Defs: []*wf.Def{def}, Adopt: true, RunDir: func(wf.RunID) string { return runDir }})
			// Not yet issued: the coordinator's next issues it. Open: its own
			// agent fetches the prompt (a next would first lose the recorded
			// child, whose session is gone, and settle the attempt).
			if tc.claim == "" {
				if _, err := e.Next(run, ""); err != nil {
					t.Fatalf("next: %v", err)
				}
			}
			fetched, err := e.(*wf.Engine).PromptFetch(run, "Design/CoverageDisposition#1", tc.claim)
			if err != nil {
				t.Fatalf("prompt: %v", err)
			}
			prompt := fetched.Prompt
			want := `{"scopeIdentity":"r1/GAP/B12","kind":"GAP","scopeDecision":"park"}`
			if got := fetched.Inputs["SCOPE_DECISION"]; got != want {
				t.Errorf("SCOPE_DECISION = %q, want the recorded %s", got, want)
			}
			if !strings.Contains(prompt, "The workflow has read the decision for you: `"+want+"`") {
				i := strings.Index(prompt, "The workflow has read")
				t.Errorf("the adopted disposition prompt lacks the recorded decision %s; it reads: %.300s", want, prompt[max(i, 0):])
			}
			if strings.Contains(prompt, "jq -rs") || strings.Contains(prompt, "[DECISIONS_FILE]") {
				t.Error("the adopted disposition prompt still prescribes the jq read")
			}
			if reads == 0 {
				t.Error("the decision was never read from the world")
			}
		})
	}
}
