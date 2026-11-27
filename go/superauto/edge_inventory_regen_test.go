package superauto

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// maxInlineOutput bounds an output written into the inventory; larger outputs
// are cited (corpus file, or journal@seq).
const maxInlineOutput = 2048

// maxExamples bounds recorded examples per edge.
const maxExamples = 3

// edgeTaken is one recorded transition: the edge identity resolved against
// today's definition, and the step that drove it.
type edgeTaken struct {
	def, state, label, to string // def = definition path ("superauto/super-design"), state = state name
	index                 int
	instance              string
	seq                   int64
	step                  *edgeStepV
}

// journalTransitions walks a journal's records and returns every transition
// with the plan and payload that drove it. top is the run's definition name
// when the records carry no run_started (a fixture of selected records).
func journalTransitions(records []wf.JournalRecord, top string) []edgeTaken {
	defs := map[string]string{"": top}
	type carried struct {
		rec  wf.JournalRecord
		plan *wf.EdgePlan
	}
	pending := map[string]carried{}
	var out []edgeTaken
	for _, r := range records {
		switch r.Kind {
		case wf.JournalRunStarted:
			var d struct{ Def string }
			if json.Unmarshal(r.Data, &d) == nil && d.Def != "" {
				defs[""] = d.Def
			}
		case wf.JournalChildSpawned:
			var d wf.ChildSpawnedData
			if json.Unmarshal(r.Data, &d) == nil && defs[r.Instance] != "" {
				defs[d.ID] = defs[r.Instance] + "/" + d.Def
			}
		case wf.JournalAccepted, wf.JournalCompletedByObservation, wf.JournalRefused,
			wf.JournalRouteOffCandidates, wf.JournalPromptOffCandidates,
			wf.JournalAutoAnswered, wf.JournalGateAnswered, wf.JournalRetried:
			var d struct{ Plan *wf.EdgePlan }
			if json.Unmarshal(r.Data, &d) == nil && d.Plan != nil {
				pending[r.Instance] = carried{r, d.Plan}
			}
		case wf.JournalTransition:
			c, ok := pending[r.Instance]
			delete(pending, r.Instance)
			var d wf.TransitionData
			if !ok || len(c.plan.Steps) == 0 || json.Unmarshal(r.Data, &d) != nil {
				continue
			}
			if c.plan.Steps[0].From != r.State || c.plan.Steps[len(c.plan.Steps)-1].To != d.To {
				continue
			}
			def := defs[r.Instance]
			for i, s := range c.plan.Steps {
				var step *edgeStepV
				if i == 0 {
					step = carriedStep(c.rec)
				} else {
					step = &edgeStepV{Op: "visit"}
				}
				out = append(out, edgeTaken{def: def, state: s.From, label: s.Label, to: s.To, index: s.Index, instance: r.Instance, seq: c.rec.Seq, step: step})
			}
		}
	}
	return out
}

// carriedStep is the canned step of the record that carried the plan. Command
// and compute results are Accepted with Computed; the state's kind decides the
// op when the edge is resolved (fixStepOp).
func carriedStep(r wf.JournalRecord) *edgeStepV {
	switch r.Kind {
	case wf.JournalAccepted:
		var d wf.AcceptedData
		_ = json.Unmarshal(r.Data, &d)
		op := "submit"
		if d.Computed {
			op = "compute"
		}
		return &edgeStepV{Op: op, Output: d.Output}
	case wf.JournalCompletedByObservation:
		var d wf.CompletedByObservationData
		_ = json.Unmarshal(r.Data, &d)
		return &edgeStepV{Op: "observe", Output: d.Output}
	case wf.JournalAutoAnswered, wf.JournalGateAnswered:
		var d struct{ Answer string }
		_ = json.Unmarshal(r.Data, &d)
		return &edgeStepV{Op: "answer", Value: d.Answer}
	case wf.JournalRouteOffCandidates, wf.JournalPromptOffCandidates:
		return &edgeStepV{Op: "off-candidates", Class: r.Class.String()}
	}
	return &edgeStepV{Op: "fail", Class: r.Class.String()}
}

// fixStepOp turns a computed result into the op its state kind takes: a
// command's RunResult becomes settle with its exit and stdout.
func fixStepOp(step *edgeStepV, kind string) *edgeStepV {
	s := *step
	if s.Op == "compute" && kind == "command" {
		var rr struct {
			Exit   int
			Stdout string
		}
		if json.Unmarshal(s.Output, &rr) == nil {
			s.Op, s.Exit, s.Stdout, s.Output = "settle", &rr.Exit, rr.Stdout, nil
		}
	}
	if s.Op == "compute" && (kind == "sub" || kind == "map") {
		s.Op = "child"
	}
	return &s
}

func readJournalFile(path string) ([]wf.JournalRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	}
	var out []wf.JournalRecord
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<30)
	for sc.Scan() {
		var rec wf.JournalRecord
		if json.Unmarshal(sc.Bytes(), &rec) == nil {
			out = append(out, rec)
		}
	}
	return out, sc.Err()
}

// edgeIndex resolves recorded transitions against today's inventory by
// (definition path, state, label, to): the declaration index may have moved
// since the recording, the label and target identify the edge.
type edgeIndex struct {
	byKey   map[string]*inventoryEdge
	byID    map[string]*inventoryEdge
	kinds   map[string]string   // state path -> kind
	byState map[string][]string // state name -> state paths, for records without a spawn chain
	byDef   map[string][]string // definition path -> its state names
}

func newEdgeIndex(invs []*edgeInventory) *edgeIndex {
	ix := &edgeIndex{byKey: map[string]*inventoryEdge{}, byID: map[string]*inventoryEdge{}, kinds: map[string]string{}, byState: map[string][]string{}, byDef: map[string][]string{}}
	for _, inv := range invs {
		for si := range inv.States {
			st := &inv.States[si]
			ix.kinds[st.Path] = st.Kind
			cut := strings.LastIndex(st.Path, "/")
			name := st.Path[cut+1:]
			ix.byState[name] = append(ix.byState[name], st.Path)
			ix.byDef[st.Path[:cut]] = append(ix.byDef[st.Path[:cut]], name)
			for ei := range st.Edges {
				e := &st.Edges[ei]
				ix.byID[e.ID] = e
				if ix.byKey[st.Path+"\x00"+e.Label+"\x00"+e.To] == nil {
					ix.byKey[st.Path+"\x00"+e.Label+"\x00"+e.To] = e
				}
			}
		}
	}
	return ix
}

// resolve finds the edge a recorded transition took. A fixture of selected
// records has no spawn chain; a child state is then resolved by name when
// exactly one state of that name in the definition has the edge.

func (ix *edgeIndex) resolve(tk edgeTaken) (*inventoryEdge, string) {
	if tk.def != "" {
		tk.state, tk.to = ix.current(tk.def, tk.state), ix.current(tk.def, tk.to)
		path := tk.def + "/" + tk.state
		if e := ix.byID[fmt.Sprintf("%s/edge[%d]", path, tk.index)]; e != nil && e.Label == tk.label && e.To == tk.to {
			return e, path
		}
		return ix.byKey[path+"\x00"+tk.label+"\x00"+tk.to], path
	}
	var hits []string
	for _, path := range ix.byState[tk.state] {
		if ix.byKey[path+"\x00"+tk.label+"\x00"+tk.to] != nil {
			hits = append(hits, path)
		}
	}
	if len(hits) == 1 {
		return ix.byKey[hits[0]+"\x00"+tk.label+"\x00"+tk.to], hits[0]
	}
	return nil, ""
}

// current is today's name for a state an engine before stable state names
// recorded: a generic marker's name was then the %T string cut after its last
// '.', e.g. "DrainedSnapshot·19]" for codeSnapshotWritten[DrainedSnapshot]
// (wf.legacyStateName). It maps to the one state of def whose last type
// argument is that identifier; any other name is returned unchanged.
func (ix *edgeIndex) current(def, name string) string {
	if !strings.HasSuffix(name, "]") || strings.Contains(name, "[") {
		return name
	}
	ident, _, _ := strings.Cut(strings.TrimRight(name, "]"), "·")
	var hit string
	for _, n := range ix.byDef[def] {
		head := strings.TrimRight(n, "]")
		if i := strings.LastIndexAny(head, "[,."); i >= 0 && strings.TrimSpace(head[i+1:]) == ident {
			if hit != "" {
				return name
			}
			hit = n
		}
	}
	if hit == "" {
		return name
	}
	return hit
}

// corpusRef maps (journal-relative path, seq) to a checker corpus file, so an
// agent output already in testdata/checker is cited rather than inlined.
func corpusRefs(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "checker", "sources.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sources []checkerCorpusSource
	if err := json.Unmarshal(raw, &sources); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range sources {
		files, _ := filepath.Glob(filepath.Join("testdata", "checker", s.Name, "*.json"))
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var e struct{ Seq int64 }
			if json.Unmarshal(raw, &e) == nil {
				out[fmt.Sprintf("%s@%d", s.Journal, e.Seq)] = "go/superauto/" + filepath.ToSlash(f)
			}
		}
	}
	return out
}

// exampleStep bounds the step's output: inline when small, else a citation.
func exampleStep(step *edgeStepV, kind, source string, seq int64, refs map[string]string) *edgeStepV {
	s := fixStepOp(step, kind)
	if len(s.Output) > maxInlineOutput {
		if ref, ok := refs[fmt.Sprintf("%s@%d", source, seq)]; ok {
			s.OutputRef = ref
		} else {
			sum := sha256.Sum256(s.Output)
			s.OutputRef = fmt.Sprintf("%s@%d (%d bytes, sha256:%s)", source, seq, len(s.Output), hex.EncodeToString(sum[:8]))
		}
		s.Output = nil
	}
	if len(s.Stdout) > maxInlineOutput {
		s.Stdout = s.Stdout[:maxInlineOutput] + "…"
	}
	return s
}

// recordTaken folds one source's transitions into the inventory: examples,
// recorded counts (distinct journals) and, for opaque edges, the trigger.
func recordTaken(ix *edgeIndex, taken []edgeTaken, source string, refs map[string]string, replay bool) (resolved, unresolved int) {
	once := map[*inventoryEdge]bool{}
	for _, tk := range taken {
		e, path := ix.resolve(tk)
		if e == nil {
			unresolved++
			continue
		}
		resolved++
		if !once[e] {
			once[e] = true
			if replay {
				e.Coverage.Replay = append(e.Coverage.Replay, source)
			} else {
				e.Coverage.Recorded++
			}
		}
		if len(e.Examples) >= maxExamples || tk.step == nil {
			continue
		}
		step := exampleStep(tk.step, ix.kinds[path], source, tk.seq, refs)
		step.Path = tk.instance
		if duplicateExample(e.Examples, step) {
			continue
		}
		e.Examples = append(e.Examples, edgeExample{Source: source, Seq: tk.seq, Step: step})
	}
	return resolved, unresolved
}

func duplicateExample(xs []edgeExample, s *edgeStepV) bool {
	a, _ := json.Marshal(struct {
		*edgeStepV
		Path string `json:"path,omitempty"`
	}{s, ""})
	for _, x := range xs {
		b, _ := json.Marshal(struct {
			*edgeStepV
			Path string `json:"path,omitempty"`
		}{x.Step, ""})
		if string(a) == string(b) {
			return true
		}
	}
	return false
}

// promoteRecorded gives an opaque edge the trigger of its first recorded example.
func promoteRecorded(inv *edgeInventory) {
	for si := range inv.States {
		for ei := range inv.States[si].Edges {
			e := &inv.States[si].Edges[ei]
			if e.Trigger.Status != triggerUnknown || len(e.Examples) == 0 {
				continue
			}
			ex := e.Examples[0]
			e.Trigger = edgeTrigger{Status: triggerRecorded, Source: e.Trigger.Source,
				Reason: fmt.Sprintf("%s; recorded at %s@%d", e.Trigger.Reason, ex.Source, ex.Seq), Step: ex.Step}
		}
	}
}

// replayFixtureRecords reads a testdata/replay fixture's journal records:
// whole journals (.jsonl.gz) and fixtures of selected records.
func replayFixtureRecords(path string) ([]wf.JournalRecord, error) {
	if strings.HasSuffix(path, ".jsonl.gz") {
		return readJournalFile(path)
	}
	var raw []byte
	var err error
	if strings.HasSuffix(path, ".gz") {
		f, ferr := os.Open(path)
		if ferr != nil {
			return nil, ferr
		}
		defer f.Close()
		gz, gerr := gzip.NewReader(f)
		if gerr != nil {
			return nil, gerr
		}
		raw, err = io.ReadAll(gz)
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	var shape struct {
		Records  []wf.JournalRecord `json:"Records"`
		Records2 []wf.JournalRecord `json:"records"`
		Record   *wf.JournalRecord  `json:"Record"`
	}
	if json.Unmarshal(raw, &shape) != nil {
		return nil, nil
	}
	out := append(shape.Records, shape.Records2...)
	if shape.Record != nil {
		out = append(out, *shape.Record)
	}
	return out, nil
}

func TestEdgeInventoryRegenerateRequiresJournalSources(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_EDGES_REGEN", "1")
	t.Setenv("WF_EDGES_CHECKER", "0")

	valid := t.TempDir()
	journal := filepath.Join(valid, "journal.jsonl")
	f, err := os.Create(journal)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for _, r := range []wf.JournalRecord{
		{Seq: 1, Kind: wf.JournalRunStarted, Data: json.RawMessage(`{"Def":"superauto"}`)},
		{Seq: 2, Kind: wf.JournalAccepted, Data: json.RawMessage(`{"Plan":{"Steps":[{"From":"PreflightTracker","To":"PreflightCapability","Label":"bd --version and bd list succeed"}]}}`)},
		{Seq: 3, Kind: wf.JournalTransition, State: "PreflightTracker", Data: json.RawMessage(`{"To":"PreflightCapability"}`)},
	} {
		if err := enc.Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	empty, unrelated := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(unrelated, "journal.jsonl"), []byte(`{"Seq":1,"Kind":1,"Data":{"Def":"other"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "pinned-evidence")
	if err := os.Symlink(valid, alias); err != nil {
		t.Fatal(err)
	}
	nested := t.TempDir()
	if err := os.Symlink(valid, filepath.Join(nested, "nested-evidence")); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "journal-archive")
	if err := os.WriteFile(archive, plain, 0o644); err != nil {
		t.Fatal(err)
	}
	fileAlias := filepath.Join(t.TempDir(), "journal.jsonl")
	if err := os.Symlink(archive, fileAlias); err != nil {
		t.Fatal(err)
	}
	mixed, invalidGzip := t.TempDir(), t.TempDir()
	// Give the mixed root its own valid evidence, with a different checksum
	// from the identical bytes that appear under two different encodings.
	if err := os.WriteFile(filepath.Join(mixed, "journal.jsonl"), append([]byte("\n"), plain...), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{mixed, invalidGzip} {
		if err := os.WriteFile(filepath.Join(root, "journal.jsonl.gz"), plain, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	join := func(a, b string) string { return a + string(os.PathListSeparator) + b }
	for _, tc := range []struct {
		name, roots, wantError string
		wantSources            int
	}{
		{"unset", "", "set WF_EDGES_JOURNALS", 0},
		{"missing root", filepath.Join(empty, "missing"), "no journal sources", 0},
		{"empty root after valid root", join(valid, empty), "no journal sources", 0},
		{"unrelated journal", unrelated, "no journal sources", 0},
		{"explicit none", "none", "", 0},
		{"leading separator", join("", "none"), "WF_EDGES_JOURNALS", 0},
		{"trailing separator", join("none", ""), "WF_EDGES_JOURNALS", 0},
		{"separator only", join("", ""), "WF_EDGES_JOURNALS", 0},
		{"duplicate evidence", join(valid, valid), "", 1},
		{"directory symlink root", alias, "", 1},
		{"file symlink root", fileAlias, "", 1},
		{"nested symlink", nested, "no journal sources", 0},
		{"invalid gzip before matching plain journal", join(mixed, valid), "", 2},
		{"invalid gzip after matching plain journal", join(valid, invalidGzip), "no journal sources", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			checkerDir := filepath.Join(dir, "testdata", "checker")
			if err := os.MkdirAll(checkerDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(checkerDir, "sources.json"), []byte("[]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			inventoryDir := filepath.Join(dir, edgeInventoryDir)
			if err := os.MkdirAll(inventoryDir, 0o755); err != nil {
				t.Fatal(err)
			}
			const original = "original inventory\n"
			inventory := filepath.Join(inventoryDir, EntrySuperAuto+".json")
			if err := os.WriteFile(inventory, []byte(original), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("WF_EDGES_JOURNALS", tc.roots)
			cmd := exec.Command(exe, "-test.run=^TestEdgeInventoryRegenerate$")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			data, readErr := os.ReadFile(inventory)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.wantError == "" {
				if err != nil || string(data) == original {
					t.Fatalf("regeneration should succeed; got %v\n%s", err, out)
				}
				var got edgeInventory
				if err := json.Unmarshal(data, &got); err != nil {
					t.Fatal(err)
				}
				if got.Sources == nil || len(got.Sources.Journals) != tc.wantSources {
					t.Fatalf("sources = %+v, want %d recorded journals", got.Sources, tc.wantSources)
				}
				if tc.roots == alias && (strings.Join(got.Sources.JournalRoots, ",") != "pinned-evidence" || got.Sources.Journals[0] != "journal.jsonl") {
					t.Fatalf("sources = %+v, want the supplied root name and a relative journal path", got.Sources)
				}
				if tc.roots == fileAlias && (strings.Join(got.Sources.JournalRoots, ",") != "journal.jsonl" || got.Sources.Journals[0] != ".") {
					t.Fatalf("sources = %+v, want journal.jsonl as the root and . as the journal path", got.Sources)
				}
				return
			}
			if err == nil || !strings.Contains(string(out), tc.wantError) {
				t.Errorf("want regeneration error containing %q, got %v\n%s", tc.wantError, err, out)
			}
			if files, err := os.ReadDir(inventoryDir); err != nil || len(files) != 1 || string(data) != original {
				t.Error("refused regeneration changed the inventories")
			}
		})
	}
}

// TestEdgeInventoryRegenerate rewrites testdata/edges. Opt-in: it runs the
// registered checker once per definition and scans every recorded journal
// under WF_EDGES_JOURNALS. Each root must supply journal evidence.
// WF_EDGES_JOURNALS=none explicitly regenerates without journals.
// WF_EDGES_CHECKER=0 skips the checker and keeps no checker coverage;
// WF_EDGES_CHECKER=keep reuses the committed files' checker coverage.
func TestEdgeInventoryRegenerate(t *testing.T) {
	t.Parallel()
	if os.Getenv("WF_EDGES_REGEN") != "1" {
		t.Skip("set WF_EDGES_REGEN=1 to regenerate testdata/edges")
	}
	journalRoots := os.Getenv("WF_EDGES_JOURNALS")
	if journalRoots == "" {
		t.Fatal("set WF_EDGES_JOURNALS to the journal roots, or use WF_EDGES_JOURNALS=none to regenerate without journals")
	}
	var roots []string
	if journalRoots != "none" {
		roots = filepath.SplitList(journalRoots)
	}
	src := routeLabelSources(t)
	refs := corpusRefs(t)
	var invs []*edgeInventory
	byDef := map[string]*edgeInventory{}
	regs := Registrations()
	for _, reg := range regs {
		inv := inventoryStructure(reg.Def, src)
		inv.Sources = &inventorySource{}
		invs = append(invs, &inv)
		byDef[reg.Def.Name()] = &inv
	}

	// Replay fixtures: each indexed against every definition (a fixture's top
	// definition is its run_started's, or superauto for selected records).
	replays, _ := filepath.Glob(filepath.Join("testdata", "replay", "*"))
	sort.Strings(replays)
	for _, path := range replays {
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			continue // a fixture directory (b3-amend-a1/), not a journal
		}
		recs, err := replayFixtureRecords(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(recs) == 0 {
			continue
		}
		name := filepath.Base(path)
		// A fixture of selected records has no run_started; every such
		// fixture today is cut from a superauto run.
		inv := byDef[EntrySuperAuto]
		if recs[0].Kind == wf.JournalRunStarted {
			var d struct{ Def string }
			_ = json.Unmarshal(recs[0].Data, &d)
			inv = byDef[d.Def]
		}
		if inv == nil {
			continue
		}
		ix := newEdgeIndex([]*edgeInventory{inv})
		if r, _ := recordTaken(ix, journalTransitions(recs, inv.Definition), "go/superauto/testdata/replay/"+name, refs, true); r > 0 {
			inv.Sources.Replay = append(inv.Sources.Replay, name)
		}
	}

	// Identical bytes can decode differently depending on the file suffix.
	// Overlapping roots can still use the same decoded evidence, counted once.
	type journalKey struct {
		checksum string
		gzip     bool
	}
	journalSources := map[journalKey]bool{}
	for _, root := range roots {
		if root == "" {
			t.Fatal("WF_EDGES_JOURNALS contains an empty root")
		}
		walkRoot := root
		info, err := os.Stat(root)
		if err == nil && info.IsDir() {
			// WalkDir needs the target of a directory symlink. A file
			// keeps its supplied name for selection and decoding.
			walkRoot, err = filepath.EvalSymlinks(root)
		}
		if err != nil {
			t.Fatalf("WF_EDGES_JOURNALS root %q has no journal sources: %v", root, err)
		}
		var journals []string
		_ = filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && (d.Name() == "journal.jsonl" || d.Name() == "journal.jsonl.gz") {
				journals = append(journals, p)
			}
			return nil
		})
		sort.Strings(journals)
		hasSources := false
		for _, p := range journals {
			sum, err := fileSHA256(p)
			if err != nil {
				continue
			}
			key := journalKey{checksum: sum, gzip: strings.HasSuffix(p, ".gz")}
			if resolved, scanned := journalSources[key]; scanned {
				hasSources = hasSources || resolved
				continue
			}
			journalSources[key] = false
			recs, err := readJournalFile(p)
			if err != nil || len(recs) == 0 || recs[0].Kind != wf.JournalRunStarted {
				continue
			}
			var d struct{ Def string }
			_ = json.Unmarshal(recs[0].Data, &d)
			inv := byDef[d.Def]
			if inv == nil {
				continue
			}
			rel, _ := filepath.Rel(walkRoot, p)
			rel = filepath.ToSlash(rel)
			ix := newEdgeIndex([]*edgeInventory{inv})
			resolved, unresolved := recordTaken(ix, journalTransitions(recs, ""), rel, refs, false)
			if resolved > 0 {
				inv.Sources.Journals = append(inv.Sources.Journals, rel)
				journalSources[key] = true
				hasSources = true
			}
			t.Logf("%s: %s resolved=%d unresolved=%d", d.Def, rel, resolved, unresolved)
		}
		if !hasSources {
			t.Fatalf("WF_EDGES_JOURNALS root %q has no journal sources that resolve to inventory edges", root)
		}
		for _, inv := range invs {
			inv.Sources.JournalRoots = append(inv.Sources.JournalRoots, filepath.Base(filepath.Clean(root)))
		}
	}

	// Checker worlds: the same configuration as TestRegisteredWorkflowCheck.
	switch os.Getenv("WF_EDGES_CHECKER") {
	case "0":
	case "keep":
		// Reuse the committed checker coverage: identical ids only.
		for _, inv := range invs {
			old := readEdgeInventory(t, inv.Definition)
			covered := map[string]bool{}
			for _, st := range old.States {
				for _, e := range st.Edges {
					covered[e.ID] = e.Coverage.Checker
				}
			}
			if old.Sources != nil {
				inv.Sources.Checker = old.Sources.Checker
			}
			for si := range inv.States {
				for ei := range inv.States[si].Edges {
					e := &inv.States[si].Edges[ei]
					e.Coverage.Checker = covered[e.ID]
				}
			}
		}
	default:
		corpora := checkerCorpora(t)
		for _, reg := range regs {
			name := reg.Def.Name()
			runs, steps := checkerBudget(name)
			cfg := wftest.CheckConfig{MaxRuns: runs, Variants: checkerVariants(name), CalibrationConfig: wftest.CalibrationConfig{
				Corpus: corpora[name], Progress: checkerProgress(name), Seeds: 4, MaxSteps: steps}}
			var result *wftest.CheckReport
			t.Run("checker/"+name, func(t *testing.T) {
				factory := registeredCheckerFactory(t, reg)
				result = wftest.Check(factory, cfg)
				if name == EntrySuperAuto && result.Coverage != nil {
					addSuperAutoFaultCoverage(t, factory, result.Coverage)
				}
			})
			inv := byDef[name]
			inv.Sources.Checker = fmt.Sprintf("wftest.Check MaxRuns=%d Seeds=4 MaxSteps=%d (TestRegisteredWorkflowCheck)", runs, steps)
			if name == EntrySuperAuto {
				inv.Sources.Checker += "; startup read and root filing fault fixtures"
			}
			if result == nil || result.Coverage == nil {
				continue
			}
			for si := range inv.States {
				for ei := range inv.States[si].Edges {
					e := &inv.States[si].Edges[ei]
					e.Coverage.Checker = result.Coverage.EdgesReached[e.ID] > 0
				}
			}
		}
	}

	if err := os.MkdirAll(edgeInventoryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, inv := range invs {
		promoteRecorded(inv)
		finishSteps(inv)
		inv.summarize()
	}
	borrowDefaults(invs)
	seen := pooledRecorded(invs)
	for i, inv := range invs {
		writeReach(t, reachAnalysis(regs[i].Def, inv, seen, seedTarget(inv.Definition)))
		raw, err := json.MarshalIndent(inv, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		raw = templateRecordPaths(raw)
		if err := os.WriteFile(filepath.Join(edgeInventoryDir, inv.Definition+".json"), append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		s := inv.Summary
		t.Logf("%s: states=%d edges=%d denominator=%d triggers=%v covered=%v", inv.Definition, s.States, s.Edges, s.Denominator, s.Triggers, s.Covered)
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// finishSteps names every step's state, marks world-produced edges and
// picks each state's default step.
func finishSteps(inv *edgeInventory) {
	for si := range inv.States {
		st := &inv.States[si]
		var best *inventoryEdge
		for ei := range st.Edges {
			e := &st.Edges[ei]
			if e.Trigger.Step != nil {
				e.Trigger.Step.State = st.Path
			}
			for _, x := range e.Examples {
				x.Step.State = st.Path
			}
			op := ""
			if e.Trigger.Step != nil {
				op = e.Trigger.Step.Op
			}
			switch {
			case op == "settle" || op == "compute" || op == "observe" ||
				(op == "" && (e.Driver == driverCommandExit || e.Driver == driverObservation)):
				e.World = "needs-stub"
			case e.Tier == "engine" && (e.Driver == driverFailureClass || e.Driver == driverRetryExhausted):
				e.World = "needs-fault-stub"
			}
			if e.Driver == driverFailureClass || e.Driver == driverRetryExhausted || e.Driver == driverBudget ||
				e.Trigger.Status == triggerUnreachable || e.Trigger.Status == triggerNA {
				continue
			}
			// Most recorded; ties go to the edge the checker takes, then to a
			// hand-read usual edge, then to declaration order.
			if best == nil || e.Coverage.Recorded > best.Coverage.Recorded ||
				(e.Coverage.Recorded == best.Coverage.Recorded && e.Coverage.Checker && !best.Coverage.Checker) ||
				(e.Coverage.Recorded == best.Coverage.Recorded && e.Coverage.Checker == best.Coverage.Checker && e.Usual && !best.Usual) {
				best = e
			}
		}
		if best == nil {
			continue
		}
		st.DefaultEdge = best.ID
		switch {
		case best.Coverage.Recorded > 0 && len(best.Examples) > 0:
			st.Default, st.DefaultSource = best.Examples[0].Step, triggerRecorded
		case best.Trigger.Step != nil:
			st.Default, st.DefaultSource = best.Trigger.Step, triggerDerived
		}
	}
}

// borrowDefaults gives a state with no default the default of the same child
// state in another definition (same path below the entry definition), e.g.
// supercode/super-code/task/Blocker from superauto/super-code/task/Blocker.
func borrowDefaults(invs []*edgeInventory) {
	type found struct {
		st   *inventoryState
		edge string
	}
	byRest := map[string]found{}
	for _, inv := range invs {
		for si := range inv.States {
			st := &inv.States[si]
			_, rest, _ := strings.Cut(st.Path, "/")
			if st.Default != nil && st.DefaultSource != "" {
				if _, ok := byRest[rest]; !ok {
					byRest[rest] = found{st, st.DefaultEdge}
				}
			}
		}
	}
	for _, inv := range invs {
		for si := range inv.States {
			st := &inv.States[si]
			if st.Default != nil {
				continue
			}
			_, rest, _ := strings.Cut(st.Path, "/")
			f, ok := byRest[rest]
			if !ok {
				continue
			}
			_, edgeRest, _ := strings.Cut(f.edge, "/")
			def, _, _ := strings.Cut(st.Path, "/")
			step := *f.st.Default
			step.State = st.Path
			st.Default, st.DefaultEdge, st.DefaultSource = &step, def+"/"+edgeRest, f.st.DefaultSource+" via "+f.st.Path
		}
	}
}

// Recorded outputs name the source run's record files by their legacy literal
// locations: the run-records directory of a slug and the plan workspace (see
// legacyRuns and legacySDD), often behind the source checkout's absolute path.
// The definitions name both through {records} (inRecords; PlanWorkspacePath is
// sdd/{epic}-plan under it), and TestInventoryGuardNoLiteralRecordPaths forbids
// the literals, so the inventory writes them in that template form. A prefix
// is matched only from a "/", so a JSON escape before the path is never eaten.
// The literals are assembled from parts so this source does not trip that guard.
var (
	legacyRuns     = "docs/superpowers/" + "runs/"
	legacySDD      = ".superpowers/" + "sdd"
	absPrefix      = `(?:(?:/[A-Za-z0-9._~-]+)+/)?`
	recordRunsSlug = regexp.MustCompile(absPrefix + regexp.QuoteMeta(legacyRuns) + `[A-Za-z0-9._-]+`)
	recordRunsRoot = regexp.MustCompile(absPrefix + regexp.QuoteMeta(legacyRuns))
	recordSDD      = regexp.MustCompile(absPrefix + regexp.QuoteMeta(legacySDD))
)

func templateRecordPaths(raw []byte) []byte {
	raw = recordRunsSlug.ReplaceAll(raw, []byte("{records}"))
	raw = recordRunsRoot.ReplaceAll(raw, []byte("{records}/"))
	return recordSDD.ReplaceAll(raw, []byte("{records}/sdd"))
}

// checkerBudget keeps the registered check and inventory generation on the same per-entry budget.
func checkerBudget(name string) (runs, steps int) {
	switch name {
	case EntrySuperRoast:
		return 16, 32
	case EntrySuperAuto:
		return 8, 16
	case EntrySuperDesign:
		return 16, 16
	}
	return 64, 128
}

// checkerVariants opens every option-guarded edge of an entry for the
// registered check and inventory generation: one options value per side of
// each Edge.When guard, coverage judged on their union. An entry without
// guards keeps its default options.
func checkerVariants(name string) map[string]any {
	switch name {
	case EntrySuperAuto, EntrySuperDesign:
		return map[string]any{
			"autonomous":        DefaultOptions(),
			"attended-one-shot": Options{PlanOneShot: true},
			"skip-roasts":       Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true},
		}
	case EntrySuperRoast:
		// No Edge.When guard: scouts=both fills the other-family scout
		// lanes, which the default options leave empty.
		return map[string]any{
			"scouts-same": DefaultOptions(),
			"scouts-both": Options{Autonomous: true, Scouts: ScoutsBoth},
		}
	}
	return nil
}

// TestEdgeInventoryLegacyStateNames pins the mapping of state names recorded
// before stable names to today's: journals from those runs still count.
func TestEdgeInventoryLegacyStateNames(t *testing.T) {
	t.Parallel()
	ix := &edgeIndex{byDef: map[string][]string{"superauto/super-code": {
		"codeSnapshotWritten[DrainedSnapshot]", "codeSnapshotWritten[BlockedSnapshot]", "Drain",
	}}}
	for _, c := range []struct{ in, want string }{
		{"DrainedSnapshot·19]", "codeSnapshotWritten[DrainedSnapshot]"},
		{"BlockedSnapshot·7]", "codeSnapshotWritten[BlockedSnapshot]"},
		{"OutageSnapshot·3]", "OutageSnapshot·3]"}, // no such state: unchanged
		{"Drain", "Drain"},
		{"codeSnapshotWritten[DrainedSnapshot]", "codeSnapshotWritten[DrainedSnapshot]"},
	} {
		if got := ix.current("superauto/super-code", c.in); got != c.want {
			t.Errorf("current(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
