package superauto

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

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
	if e.Adapter != "shell" || len(argv) != 9 || argv[3] != "ledger-kept" {
		return bd.Issue{}, false
	}
	_, desc := keptStdinParts(e)
	seq, _ := strconv.Atoi(argv[8])
	return bd.Issue{Title: argv[5], Description: desc, Parent: argv[6], Labels: []string{"sp:" + argv[6]},
		Metadata: spMetadata(spData{Kind: spKindKept, Entry: &spEntry{Ref: argv[7], Seq: seq}})}, true
}

// expandingBdStub is a stub bd (bash) that answers list with the file
// listed (only for label key) and show with the file shown, and logs every
// other call with each @file argument and the --body-file argument replaced
// by the file's content, as bd reads them.
func expandingBdStub(t *testing.T, dir, log, key, listed, shown string) {
	t.Helper()
	stub := `#!/usr/bin/env bash
case "$1" in
list) if [ "$3" = '` + key + `' ]; then cat '` + listed + `'; else echo '[]'; fi; exit ;;
show) cat '` + shown + `'; exit ;;
esac
out=() body=0
for a in "$@"; do
  if [ "$body" = 1 ]; then out+=("$(cat "$a")"); body=0
  elif [ "$a" = --body-file ]; then out+=("$a"); body=1
  elif [ "${a#@}" != "$a" ]; then out+=("$(cat "${a#@}")")
  else out+=("$a"); fi
done
echo "${out[*]}" >> '` + log + `'
[ "$1" = create ] && echo '{"id":"e.9"}'
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
}

// keptStdinParts splits a kept create's stdin (keptStdin) into its size and
// its description.
func keptStdinParts(e wf.ExternalEffect) (size, desc string) {
	in, _ := e.Args["stdin"].(string)
	size, desc, _ = strings.Cut(in, "\n")
	return size, desc
}

// Codex baseline: LedgerKeep filed four ledger-kept beads with no sp_size and
// ScopeAdmission stopped design on them. Each kept bead is now created with
// its size in one keyed step, under the bd adapter's identity, so the
// recorded tree admits.
func TestLedgerKeptBeadsCarryTheirSize(t *testing.T) {
	t.Parallel()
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
		if !ok || len(argv) != 9 || argv[3] != "ledger-kept" || argv[5] != keptBeadTitle(e) || argv[6] != rec.Epic {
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
		sz, _ := keptStdinParts(x)
		if err := json.Unmarshal([]byte(sz), &size); err != nil || validateTaskSize(size) != nil || len(size.OpenQuestions) != 1 {
			t.Errorf("%s: size %s (%v)", e.ID, sz, err)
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
	t.Parallel()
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
	t.Parallel()
	const kid, key, title, epic, size = "bd/sp:e/ledger-kept: t", "key:bd/sp:e/ledger-kept: t", "ledger-kept: t", "e", `{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}`
	for _, tc := range []struct {
		name, listed string
		want         string // the write it makes, "" for none
		fails        bool
	}{
		{"none: create with the size", `[]`, `create ledger-kept: t --json --labels sp:e,key:bd/sp:e/ledger-kept: t --parent e --no-inherit-labels --metadata {"sp_size":{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]},"sp_data":{"v":1,"kind":"kept","entry":{"ref":"cccccccccccc","seq":1}}} --body-file d`, false},
		{"created but unsized: size it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e"}]`, `update e.1 --metadata {"sp_size":` + size + `}`, false},
		{"sized: keep it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":{"files":["a.go"],"criteria":2,"interfaces":[],"open_questions":[]}}}]`, "", false},
		{"stored \"null\": size it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":"null"}}]`, `update e.1 --metadata {"sp_size":` + size + `}`, false},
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
			expandingBdStub(t, dir, log, key, listed, "/dev/null")
			cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", kid, title, epic, "cccccccccccc", "1")
			cmd.Stdin = strings.NewReader(keptStdin(size, "d"))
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
	t.Parallel()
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
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:3], wftest.SubmitAt("ScopeSizeRepair", repair))...)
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
	t.Parallel()
	good := TaskSize{Files: []string{"a.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	for _, tc := range []struct {
		name string
		out  scopeSizeRepairOut
		ok   bool
	}{
		{"all declared", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"b", good}}}, true},
		{"one missing", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}}}, false},
		// A size for a bead that was not missing one is ignored, valid or not.
		{"extra id", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"b", good}, {"c", good}}}, true},
		{"extra id, invalid size", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"b", good}, {"c", TaskSize{}}}}, true},
		{"twice", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"a", good}, {"b", good}}}, false},
		{"invalid size", scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"b", TaskSize{Files: []string{"*.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}}}, false},
	} {
		if err := checkScopeSizes(tc.out, []string{"a", "b"}); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// An extra size is never written, valid or not.
	extra := scopeSizeRepairOut{Sizes: []sizeCorrection{{"a", good}, {"c", TaskSize{}}, {"d", good}}}
	if got := len(scopeSizeEffects(extra, []string{"a", "b"}, "e1")); got != 1 {
		t.Errorf("%d size writes, want 1: the extra sizes are dropped", got)
	}
}

// A size repair whose tree the graph gate refuses goes to the gate's repair
// agent, then admission runs again; it never stops design.
func TestScopeSizeRepairGraphRefusal(t *testing.T) {
	t.Parallel()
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
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:3],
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
	if e.Adapter != "shell" || len(a) < 6 || a[3] != "scope-size" {
		return "", "", false
	}
	size, _ := e.Args["stdin"].(string)
	return a[4], size, true
}

// When the graph gate keeps refusing after a size repair and its repair is
// spent, the run does not hold for a person (design owner's ruling on eval
// run r2-sol): the gate line is recorded as a gap in the design ledger and
// admission runs again on the tree as it is.
func TestScopeSizeGateRefusalIsRecordedAsAGapNotHeld(t *testing.T) {
	t.Parallel()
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
	steps := append(designThroughCoverage()[:3], wftest.SubmitAt("ScopeSizeRepair", repair))
	steps = append(steps, exhaust(2, wftest.SubmitAt("ScopeSizeGateRepair", gateRepairOut{Summary: "claims a fix"}))...)
	steps = append(steps, designThroughCoverage()[3:]...)
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	route := tr.Route()
	if slices.Contains(route, "super-design/ScopeSizeHold") || tr.Terminal() == "DesignStopped" {
		t.Fatalf("held or stopped (terminal %q) on a gate refusal: %v", tr.Terminal(), route)
	}
	spent := slices.Index(route, "super-design/ScopeSizeGateSpent")
	if spent < 0 || !slices.Contains(route[spent:], "super-design/ScopeAdmission") {
		t.Fatalf("the spent repair did not go on to admission: %v", route)
	}
	entries := gateLedgerEntries(w)
	if len(entries) == 0 || !strings.Contains(entries[0], gateGap) || !strings.Contains(entries[0], "- [gap] graph gate: no-producer Unowned") {
		t.Fatalf("gate ledger entries %q, want the standing refusal recorded as a gap", entries)
	}
}

// TestKeptCreateLargeEntry files, with real bd, a kept entry whose text is
// 150 KB and whose anchor names 80 long paths in over 500 bytes of
// multi-byte text (spw-ccl): its size object is past the kernel's 128 KiB
// per-argument limit and its full title past bd's 500-byte title limit. The
// text and the size reach bd from files, never argv; the title is bounded to
// bd's limit with a hash of the whole; every path the entry names is kept;
// and filing it again files nothing.
func TestKeptCreateLargeEntry(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "jq", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "tl"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	raw, err := bd.Runtime(bd.Config{}).Apply(dir, bd.Create(wf.KeyOf("epic"), bd.Issue{Title: "E", Type: "epic"}))
	if err != nil {
		t.Fatal(err)
	}
	var epic bd.Issue
	_ = json.Unmarshal(raw, &epic)

	var paths []string
	for i := range 80 {
		paths = append(paths, fmt.Sprintf("pkg/%sfile%02d.go", strings.Repeat("deeply/nested/", 130), i))
	}
	anchor := "§ Überblick — " + strings.Join(paths, ":1, ") + ":1"
	text := strings.Repeat("a finding's long reasoning. ", 150_000/28)
	e := LedgerEntry{ID: "big1", Severity: "Should-fix", Anchor: anchor, Text: text, History: []LedgerEvent{{Event: EventKept, Seq: 3}}}
	sizeRaw, _ := json.Marshal(keptBeadSize(e))
	if len(sizeRaw) < 128*1024 {
		t.Fatalf("the size object is %d bytes, want past 128 KiB", len(sizeRaw))
	}
	title := keptBeadTitle(e)
	if len(title) > maxKeptTitle || !strings.Contains(title, "sha256:") || !utf8.ValidString(title) {
		t.Fatalf("title of %d bytes is not bounded to %d with a hash: %.80q", len(title), maxKeptTitle, title)
	}
	x := keptBeadEffect(epic.ID, e).(wf.ExternalEffect)
	for i, a := range argvOf(x) {
		if len(a) >= 128*1024 {
			t.Fatalf("argv[%d] is %d bytes, at or over the 128 KiB per-argument limit", i, len(a))
		}
	}
	file := func() {
		t.Helper()
		argv := argvOf(x)
		stdin, _ := x.Args["stdin"].(string)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("kept create: %v: %.400s", err, out)
		}
	}
	file()
	file() // a replay files nothing twice
	cmd := exec.Command("bd", "list", "--label", "sp:"+epic.ID, "--all", "--limit", "0", "--json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Title       string
		Description string
		Metadata    map[string]json.RawMessage
	}
	_ = json.Unmarshal(out, &rows)
	var kept []int
	for i, r := range rows {
		if r.Title == title {
			kept = append(kept, i)
		}
	}
	if len(kept) != 1 {
		t.Fatalf("%d beads titled %.60q, want one", len(kept), title)
	}
	r := rows[kept[0]]
	if !strings.HasPrefix(r.Description, strings.TrimSpace(text)) {
		t.Errorf("the bead's description is %d bytes, want the entry's %d-byte text", len(r.Description), len(text))
	}
	var size TaskSize
	if err := json.Unmarshal(r.Metadata[metaSize], &size); err != nil || !slices.Equal(size.Files, paths) {
		t.Errorf("the bead's sp_size names %d files, want all %d the entry names (%v)", len(size.Files), len(paths), err)
	}
}

// A failed write inside keptCreateScript fails the script: nothing masks it
// behind the printed id (the old case ... || wrapper turned errexit off in
// the matched branch).
func TestKeptCreateScriptFailsLoudly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stub := `#!/bin/sh
case "$1" in
list) echo '[{"id":"e.1","title":"ledger-kept: t","parent":"e"}]' ;;
show) echo '[{"id":"e.1","title":"ledger-kept: t","parent":"e"}]' ;;
dep) echo '[]' ;;
update) exit 1 ;;
*) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	size := `{"files":[],"criteria":1,"interfaces":[],"open_questions":["` + keptUnsizedMarker + ` x was observed at y"]}`
	cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", "bd/sp:e/ledger-kept: t", "ledger-kept: t", "e", "cccccccccccc", "1")
	cmd.Stdin = strings.NewReader(keptStdin(size, "d"))
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err == nil || strings.Contains(string(out), "e.1") {
		t.Fatalf("a failed update was masked: err %v, printed %q", err, out)
	}
}

// Review F5a-3: an extra size is ignored, so it is not written either: only
// the leaves the recorded admission found missing get a size.
func TestScopeSizeRepairWritesOnlyAdmittedMissingSizes(t *testing.T) {
	t.Parallel()
	w := missingSizeWorld(t)
	var wrote []string
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if id, _, ok := scopeSizeWritten(e); ok {
			wrote = append(wrote, id)
		}
		return ""
	})
	size := TaskSize{Files: []string{"t1.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	repair := scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "t1", Size: size}, {ID: "t9", Size: size}}}
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:3], wftest.SubmitAt("ScopeSizeRepair", repair))...)
	if visitsOf(tr, "ScopeSizeRepair") != 1 {
		t.Fatalf("route %v", tr.Route())
	}
	if !slices.Equal(wrote, []string{"t1"}) {
		t.Fatalf("sizes written for %v, want t1 only: t9 was not missing a size at admission", wrote)
	}
}

// The size repair writes a kept finding's acceptance checks, so its prompt
// carries the design rule for a check the run cannot make, and says how this
// step, which runs no bd write, hands such a proof off in its result.
func TestSizeRepairPromptKeepsUnrunnableChecksOutOfAcceptance(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-design", "size-repair-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"a person", "this run does not have", "`not verified: no host: ", "`unbriefed`"} {
		if !strings.Contains(text, want) {
			t.Errorf("size-repair-prompt.md does not say %q", want)
		}
	}
	// The hand-off sits with the rule, inside this step's write contract.
	rule := strings.Index(text, "this run does not have")
	if rule < 0 || !strings.Contains(text[rule:], "`not verified: no host: ") {
		t.Error("size-repair-prompt.md does not say how a check the run cannot make is handed off")
	}
}

// r1-pi-glm53 (finding #28): bd parses --label as CSV, so the kept key
// label percent-encodes every CSV-special character (", comma, CR, LF), as
// the bd runtime's keyLabel does, in Go and in keptCreateScript alike; a key
// whose escaped label passes 200 bytes takes the sha256 form.
func TestKeptKeyLabelEscapesEveryCSVSpecialCharacter(t *testing.T) {
	t.Parallel()
	const kid = "bd/sp:e/ledger-kept: say \"hi\", a\nb\r"
	const key = "key:bd/sp:e/ledger-kept: say %22hi%22%2C a%0Ab%0D"
	if got := keptKeyLabel(kid); got != key {
		t.Fatalf("keptKeyLabel = %q, want %q", got, key)
	}
	long := strings.Repeat(`"`, 60) + strings.Repeat("x", 120)
	if got := keptKeyLabel(long); !strings.HasPrefix(got, "key:sha256-") {
		t.Errorf("a key over 200 bytes once escaped = %q, want the sha256 form", got)
	}
	for _, k := range []string{kid, long} {
		dir := t.TempDir()
		log := filepath.Join(dir, "writes")
		listed := filepath.Join(dir, "listed.json")
		if err := os.WriteFile(listed, []byte(`[]`), 0o644); err != nil {
			t.Fatal(err)
		}
		expandingBdStub(t, dir, log, keptKeyLabel(k), listed, "/dev/null")
		cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", k, "ledger-kept: t", "e", "cccccccccccc", "1")
		cmd.Stdin = strings.NewReader(keptStdin(`{"files":[],"criteria":1,"interfaces":[],"open_questions":[]}`, "d"))
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if b, _ := os.ReadFile(log); !strings.Contains(string(b), "--labels sp:e,"+keptKeyLabel(k)+" ") {
			t.Errorf("the script created with %q, want the label %q", b, keptKeyLabel(k))
		}
	}
}

// Two size repairs that declare nothing do not hold for a person (guard-audit
// ruling 8): ScopeSizeDefault writes the default size on each leaf still
// without one, marked undeclared, records it as a gap in the design ledger,
// and admission passes.
func TestScopeSizeDefaultAfterTheRepairFails(t *testing.T) {
	t.Parallel()
	w := missingSizeWorld(t)
	steps := append(designThroughCoverage()[:3], exhaust(2, wftest.SubmitAt("ScopeSizeRepair", scopeSizeRepairOut{}))...)
	steps = append(steps, designThroughCoverage()[3:]...)
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	var defaults [][]string
	for _, e := range wftest.Applied(w) {
		if a := argvOf(e); len(a) > 6 && a[3] == "scope-size" {
			defaults = append(defaults, append(a[4:], e.Args["stdin"].(string)))
		}
	}
	route := tr.Route()
	if slices.Contains(route, "super-design/ScopeSizeHold") || tr.Terminal() == "DesignStopped" || visitsOf(tr, "ScopeSizeDefault") != 1 || visitsOf(tr, "CoverageRound") == 0 {
		t.Fatalf("terminal %q: want one ScopeSizeDefault, no hold, and coverage reached: %v", tr.Terminal(), route)
	}
	if len(defaults) != 1 || !slices.Equal(defaults[0], []string{"t1", "e1", "undeclared", undeclaredSize}) {
		t.Errorf("default writes %v, want t1 given the default size marked undeclared", defaults)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] ScopeSizeDefault could not act: no step could declare a size for t1") {
		t.Errorf("gate ledger %q, want the default recorded as a gap", entries)
	}
}
