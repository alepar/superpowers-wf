package superauto

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// codexScopeRecording is the Codex baseline (2026-11-17) trimmed from its
// journal: the entries LedgerKeep kept (seq 1834, 1954, 2299, filed as
// blc-v3i.18-.21 with no sp_size), the tree ScopeAdmission read (2351), its
// history read (2352) and the refusal it stopped design on (2353).
type codexScopeRecording struct {
	Source    string        `json:"source"`
	SHA256    string        `json:"sha256"`
	Sequences []int         `json:"sequences"`
	Kept      []LedgerEntry `json:"kept"`
	Epic      string        `json:"epic"`
	Tree      string        `json:"tree"`
	History   string        `json:"history"`
	Fault     string        `json:"fault"`
}

func loadCodexScopeRecording(t *testing.T) codexScopeRecording {
	t.Helper()
	f, err := os.Open("testdata/replay/codex-scope-admission.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var out codexScopeRecording
	if err := json.NewDecoder(z).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// withKeptSizes is the recorded tree after keptSizeScript ran for each kept
// entry: the bead titled as LedgerKeep filed it carries the declaration as
// bd stores --set-metadata values, a JSON string.
func withKeptSizes(t *testing.T, tree string, kept []LedgerEntry) string {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(tree), &rows); err != nil {
		t.Fatal(err)
	}
	for _, e := range kept {
		n := 0
		for _, row := range rows {
			if row["title"] != keptBeadTitle(e) {
				continue
			}
			n++
			raw, _ := json.Marshal(keptBeadSize(e))
			meta, _ := row["metadata"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
			}
			meta["sp_size"] = string(raw)
			row["metadata"] = meta
		}
		if n != 1 {
			t.Fatalf("kept entry %s: %d recorded beads titled %q", e.ID, n, keptBeadTitle(e))
		}
	}
	b, _ := json.Marshal(rows)
	return string(b)
}

// keptCreatedIssue is the bead a kept-create effect files, as a test world
// records it; false for any other effect.
func keptCreatedIssue(e wf.ExternalEffect) (bd.Issue, bool) {
	argv := argvOf(e)
	if e.Adapter != "shell" || len(argv) != 8 || argv[3] != "ledger-kept" {
		return bd.Issue{}, false
	}
	desc, _ := e.Args["stdin"].(string)
	return bd.Issue{Title: argv[5], Description: desc, Parent: argv[6], Labels: []string{"sp:" + argv[6]}}, true
}

// Codex baseline: LedgerKeep filed four ledger-kept beads with no sp_size and
// ScopeAdmission stopped design on them. Each kept bead is now created with
// its size in one keyed step, under the bd adapter's identity, so the
// recorded tree admits.
func TestLedgerKeptBeadsCarryTheirSize(t *testing.T) {
	rec := loadCodexScopeRecording(t)
	if !strings.Contains(rec.Fault, "missing sp_size for blc-v3i.18, blc-v3i.19, blc-v3i.20, blc-v3i.21") {
		t.Fatalf("fixture fault %q", rec.Fault)
	}
	before, err := collectScopeFacts(rec.Epic, rec.Tree)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before.MissingSize, []string{"blc-v3i.18", "blc-v3i.19", "blc-v3i.20", "blc-v3i.21"}) {
		t.Fatalf("recorded tree missing sizes %v", before.MissingSize)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(rec.Tree), &rows); err != nil {
		t.Fatal(err)
	}
	for _, e := range rec.Kept {
		x, ok := keptBeadEffect(rec.Epic, e).(wf.ExternalEffect)
		argv := argvOf(x)
		if !ok || len(argv) != 8 || argv[3] != "ledger-kept" || argv[5] != keptBeadTitle(e) || argv[6] != rec.Epic {
			t.Fatalf("%s: kept create %v", e.ID, argv)
		}
		// The key label derived from the key ID is the one the adapter
		// stamped on the recorded bead.
		recorded := false
		for _, row := range rows {
			if row["title"] == argv[5] && slices.Contains(toStrings(row["labels"]), keptKeyLabel(argv[4])) {
				recorded = true
			}
		}
		if !recorded {
			t.Errorf("%s: key label %q is not the recorded bead's", e.ID, keptKeyLabel(argv[4]))
		}
		var size TaskSize
		if err := json.Unmarshal([]byte(argv[7]), &size); err != nil || validateTaskSize(size) != nil || len(size.OpenQuestions) != 1 {
			t.Errorf("%s: size %s (%v)", e.ID, argv[7], err)
		}
	}
	after, err := collectScopeFacts(rec.Epic, withKeptSizes(t, rec.Tree, rec.Kept))
	if err != nil {
		t.Fatal(err)
	}
	if len(after.MissingSize) != 0 {
		t.Errorf("still missing sp_size: %v", after.MissingSize)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// A kept entry's size carries its unresolved scope as an open sizing
// question; its files are the repository paths its locations name.
func TestKeptBeadSizeFiles(t *testing.T) {
	for _, tc := range []struct {
		loc  string
		want []string
	}{
		{"timeline and playback clock, lines 100–102", []string{}},
		{"internal/term/sim.go: Simulate", []string{"internal/term/sim.go"}},
		{"worker.go:12 nil reaches dereference", []string{"worker.go"}},
		{"app/[id]/page.tsx renders twice", []string{"app/[id]/page.tsx"}},
		{"film.Frame and player.Run", []string{}},
		{"../escape.go:3 and /abs/x.go:1", []string{}},
	} {
		size := keptBeadSize(LedgerEntry{ID: "f1", Anchor: tc.loc})
		if !slices.Equal(size.Files, tc.want) || len(size.OpenQuestions) != 1 || !strings.Contains(size.OpenQuestions[0], "f1") || validateTaskSize(size) != nil {
			t.Errorf("%q: %+v, want files %v and one open sizing question", tc.loc, size, tc.want)
		}
	}
}

// keptCreateScript against a stub bd: it creates with the size when no bead
// carries the key label, title and parent; sizes an unsized one (an earlier
// create whose size was never written); keeps a sized one; refuses two; and
// never touches a lookalike without the key label.
func TestKeptCreateScript(t *testing.T) {
	const kid, key, title, epic, size = "bd/sp:e/ledger-kept: t", "key:bd/sp:e/ledger-kept: t", "ledger-kept: t", "e", `{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}`
	for _, tc := range []struct {
		name, listed string
		want         string // the write it makes, "" for none
		fails        bool
	}{
		{"none: create with the size", `[]`, `create ledger-kept: t --json --labels sp:e,key:bd/sp:e/ledger-kept: t --parent e --no-inherit-labels --metadata {"sp_size":{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}} --body-file `, false},
		{"created but unsized: size it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e"}]`, `update e.1 --set-metadata sp_size=` + size, false},
		{"sized: keep it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":{"files":["a.go"],"criteria":2,"interfaces":[],"open_questions":[]}}}]`, "", false},
		{"stored \"null\": size it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":"null"}}]`, `update e.1 --set-metadata sp_size=` + size, false},
		{"other parent: create", `[{"id":"x.1","title":"ledger-kept: t","parent":"x"}]`, "create ledger-kept: t", false},
		{"two: refuse", `[{"id":"e.1","title":"ledger-kept: t","parent":"e"},{"id":"e.2","title":"ledger-kept: t","parent":"e"}]`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "writes")
			listed := filepath.Join(dir, "listed.json")
			if err := os.WriteFile(listed, []byte(tc.listed), 0o644); err != nil {
				t.Fatal(err)
			}
			// list answers only for the key label, as bd list --label does.
			stub := "#!/bin/sh\ncase \"$1\" in\nlist) [ \"$3\" = '" + key + "' ] && cat '" + listed + "' || echo '[]' ;;\ncreate) eval \"body=\\${$#}\"; echo \"$* body=$(cat \"$body\")\" >> '" + log + "'; echo '{\"id\":\"e.9\"}' ;;\n*) echo \"$*\" >> '" + log + "' ;;\nesac\n"
			if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", kid, title, epic, size)
			cmd.Stdin = strings.NewReader("d")
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.fails {
				t.Fatalf("err %v: %s", err, out)
			}
			b, _ := os.ReadFile(log)
			got := strings.TrimSpace(string(b))
			if tc.want == "" && got != "" || tc.want != "" && !strings.HasPrefix(got, tc.want) {
				t.Errorf("writes %q, want %q", got, tc.want)
			}
			// A create reads its description from stdin, through a file.
			if strings.HasPrefix(got, "create ") && !strings.HasSuffix(got, " body=d") {
				t.Errorf("create %q does not carry the description from stdin", got)
			}
			// Every success prints the bead's id (the create's receipt).
			if !tc.fails && !regexp.MustCompile(`^e\.[0-9]+\n$`).Match(out) {
				t.Errorf("printed %q, want the bead id", out)
			}
		})
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// missingSizeWorld answers the scope tree with rows (a JSON array as the
// scope-tree script prints it) and applies each bd set_metadata of sp_size to
// it, so the next admission reads what the repair declared.
func missingSizeWorldWith(t *testing.T, rows string) *wftest.World {
	t.Helper()
	w := flatScopeWorld(t, 1)
	var tree []map[string]any
	if err := json.Unmarshal([]byte(rows), &tree); err != nil {
		t.Fatal(err)
	}
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		id, size, ok := scopeSizeWritten(e)
		if !ok {
			return
		}
		for _, row := range tree {
			if row["id"] == id {
				meta, _ := row["metadata"].(map[string]any)
				if meta == nil {
					meta = map[string]any{}
				}
				meta[metaSize] = size
				row["metadata"] = meta
			}
		}
	})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if args, _ := json.Marshal(d.Args["argv"]); strings.Contains(string(args), `"scope-tree"`) {
				cur, _ := json.Marshal(tree)
				b, _ := json.Marshal(shell.Result{Stdout: string(cur)})
				return b, true
			}
			return next(d)
		}
	})
	return w
}

func missingSizeWorld(t *testing.T) *wftest.World {
	return missingSizeWorldWith(t, `[{"id":"e1","issue_type":"epic","status":"open"},{"id":"t1","parent":"e1","issue_type":"task","status":"open"}]`)
}

// Codex baseline, sizing fix b: the recorded tree ScopeAdmission stopped on
// (four leaves without sp_size) now goes to the size repair; once the
// declared sizes are written, admission passes and design goes on. It never
// reaches DesignStopped.
func TestScopeAdmissionRepairsRecordedMissingSizes(t *testing.T) {
	rec := loadCodexScopeRecording(t)
	tree := strings.ReplaceAll(rec.Tree, rec.Epic, "e1") // the harness's epic, same structure
	w := missingSizeWorldWith(t, tree)
	facts, err := collectScopeFacts("e1", tree)
	if err != nil || !slices.Equal(facts.MissingSize, []string{"e1.18", "e1.19", "e1.20", "e1.21"}) {
		t.Fatalf("recorded missing sizes %v %v", facts.MissingSize, err)
	}
	var repair scopeSizeRepairOut
	for _, id := range facts.MissingSize {
		repair.Sizes = append(repair.Sizes, sizeCorrection{ID: id, Size: TaskSize{Files: []string{"internal/term/term.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}})
	}
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeSizeRepair", repair))...)
	route := tr.Route()
	if tr.Terminal() == "DesignStopped" || visitsOf(tr, "ScopeSizeRepair") != 1 || visitsOf(tr, "ScopeAdmission") < 2 {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), route)
	}
	last := slices.Index(route, "super-design/ScopeSizeRepair")
	if next := route[last+1:]; !slices.Contains(next, "super-design/ScopeAdmission") || slices.Contains(next, "super-design/ScopeSizeRepair") {
		t.Fatalf("after the repair: %v", next)
	}
	// The second admission admitted: design went on past ScopeAdmission.
	lastAdmission := -1
	for i, st := range route {
		if st == "super-design/ScopeAdmission" {
			lastAdmission = i
		}
	}
	if after := route[lastAdmission+1:]; len(after) == 0 {
		t.Fatalf("design did not go on after admission: %v", route)
	}
}

// The repair's output is checked against the admission's missing list.
func TestScopeSizeRepairCheck(t *testing.T) {
	good := TaskSize{Files: []string{"a.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	for _, tc := range []struct {
		name string
		out  scopeSizeRepairOut
		ok   bool
	}{
		{"all declared", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"b", good}}}, true},
		{"one missing", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}}}, false},
		{"extra id", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"b", good}, {"c", good}}}, false},
		{"twice", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"a", good}, {"b", good}}}, false},
		{"invalid size", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"b", TaskSize{Files: []string{"*.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}}}, false},
	} {
		if err := checkScopeSizes(tc.out, []string{"a", "b"}); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// A size repair whose tree the graph gate refuses goes to the gate's repair
// agent, then admission runs again; it never stops design.
func TestScopeSizeRepairGraphRefusal(t *testing.T) {
	w := missingSizeWorld(t)
	sized, refused := false, false
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if gateReadArgs(d) != nil && sized && !refused {
				refused = true
				// t1 consumes a part no bead owns: one gate finding.
				return gateRead(d, map[string]any{"id": "t1", "parent": "e1", "issue_type": "task", "status": "open", "title": "t1",
					"metadata": map[string]any{metaConsumes: []string{"Unowned"}, metaSize: leafSizeForTest()}})
			}
			return next(d)
		}
	})
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if id, _, ok := scopeSizeWritten(e); ok && id == "t1" {
			sized = true
		}
		return ""
	})
	repair := scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "t1", Size: TaskSize{Files: []string{"t1.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}}}
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:4],
		wftest.SubmitAt("ScopeSizeRepair", repair),
		wftest.SubmitAt("ScopeSizeGateRepair", gateRepairOut{Summary: "gave Unowned an owner"}))...)
	if !refused || visitsOf(tr, "ScopeSizeGateRepair") != 1 || tr.Terminal() == "DesignStopped" {
		t.Fatalf("refused %v, terminal %q; route %v", refused, tr.Terminal(), tr.Route())
	}
	route := tr.Route()
	if i := slices.Index(route, "super-design/ScopeSizeGateRepair"); i < 0 || !slices.Contains(route[i:], "super-design/ScopeAdmission") {
		t.Fatalf("the gate repair did not return to admission: %v", route)
	}
}

// scopeSizeWritten is the bead id and size a guarded scope-size write
// applies, as a test world records it; false for any other effect.
func scopeSizeWritten(e wf.ExternalEffect) (string, string, bool) {
	a := argvOf(e)
	if e.Adapter != "shell" || len(a) != 7 || a[3] != "scope-size" {
		return "", "", false
	}
	return a[4], a[6], true
}

// Sizing fix b review: when the graph gate keeps refusing after a size
// repair and its repair is spent, the run holds; a person's retry checks the
// tree again (ScopeSizeGated) before any admission, so a standing graph
// refusal is never admitted past.
func TestScopeSizeHoldRetryRechecksTheTree(t *testing.T) {
	w := missingSizeWorld(t)
	sized := false
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if gateReadArgs(d) != nil && sized {
				// t1 consumes a part no bead owns, on every read.
				return gateRead(d, map[string]any{"id": "t1", "parent": "e1", "issue_type": "task", "status": "open", "title": "t1",
					"metadata": map[string]any{metaConsumes: []string{"Unowned"}, metaSize: leafSizeForTest()}})
			}
			return next(d)
		}
	})
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if id, _, ok := scopeSizeWritten(e); ok && id == "t1" {
			sized = true
		}
		return ""
	})
	repair := scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "t1", Size: TaskSize{Files: []string{"t1.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}}}
	steps := append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeSizeRepair", repair))
	steps = append(steps, exhaust(2, wftest.SubmitAt("ScopeSizeGateRepair", gateRepairOut{Summary: "claims a fix"}))...)
	steps = append(steps, wftest.AnswerAt("super-design/ScopeSizeHold", string(scopeSizeRetry)))
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	route := tr.Route()
	hold := slices.Index(route, "super-design/ScopeSizeHold")
	if hold < 0 || tr.Terminal() == "DesignStopped" {
		t.Fatalf("no hold (terminal %q): %v", tr.Terminal(), route)
	}
	after := route[hold+1:]
	if len(after) == 0 || after[0] != "super-design/ScopeSizeGated" {
		t.Fatalf("the retry did not recheck the tree first: %v", after)
	}
	if i := slices.Index(after, "super-design/ScopeAdmission"); i >= 0 {
		t.Errorf("admitted past a standing graph refusal: %v", after)
	}
}

// TestKeptCreateLargeEntry: a kept entry with a 150 KB text and a 150 KB
// anchor files its bead (spw-ccl). The text reaches bd on stdin, through a
// file; the anchor is bounded where it lands in the title and the size, both
// of which bd takes in argv, where one argument is capped at 128 KiB.
func TestKeptCreateLargeEntry(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	text := strings.Repeat("a finding's long reasoning. ", 150_000/28)
	anchor := "docs/spec.md, " + strings.Repeat("section ", 150_000/8)
	e := LedgerEntry{ID: "big1", Severity: "Should-fix", Anchor: anchor, Text: text, History: []LedgerEvent{{Event: EventKept, Seq: 3}}}
	x := keptBeadEffect("e", e).(wf.ExternalEffect)
	argv := argvOf(x)
	for i, a := range argv {
		if len(a) >= 128*1024 {
			t.Fatalf("argv[%d] is %d bytes, at or over the 128 KiB per-argument limit", i, len(a))
		}
	}
	if title := keptBeadTitle(e); len(title) > maxKeptAnchor+100 || !strings.Contains(title, "sha256:") {
		t.Errorf("title of %d bytes not bounded with a hash: %.80q", len(title), title)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "body")
	stub := "#!/bin/sh\ncase \"$1\" in\nlist) echo '[]' ;;\ncreate) eval \"body=\\${$#}\"; cp \"$body\" '" + log + "'; echo '{\"id\":\"e.9\"}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	stdin, _ := x.Args["stdin"].(string)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("kept create of a %d-byte entry: %v: %.300s", len(text)+len(anchor), err, out)
	}
	body, err := os.ReadFile(log)
	if err != nil || !strings.HasPrefix(string(body), strings.TrimSpace(text)) {
		t.Errorf("bd got a %d-byte description, want the entry's %d-byte text (%v)", len(body), len(text), err)
	}
}
