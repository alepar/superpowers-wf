package superauto

// Owns: the sweep of recorded e2e journals for values a fork or rewind cannot
// relocate. A run is forked or rewound only when every journaled value that
// survives into the fork's state is relocatable (wf.CheckJournalRelocation):
// an absolute path under the source workspace or state root must be a typed
// path (wf.RunPath, a PathTemplate or a path param), not a plain string.
// Does not: run by default. WF_RELOCATION_JOURNALS names colon-separated
// roots; every *.jsonl and *.jsonl.gz under them that is a run journal of a
// fork definition is checked whole, refusal after refusal. Coverage it cannot
// complete (an unreadable or truncated journal, a refusal it cannot place,
// too many refusals) fails the test: a clean result means every record was
// checked.

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// relocationRefusal is one record the check refuses.
type relocationRefusal struct {
	Journal, Def, Instance, State, Kind, Field string
	Seq                                        int64
}

// relocationRefusalCap bounds the refusals noted in one journal; reaching it
// is incomplete coverage, never a silent stop.
const relocationRefusalCap = 500

var (
	relocationFieldRE = regexp.MustCompile(`(\S+) records untyped paths`)
	relocationSeqRE   = regexp.MustCompile(`\(journal (\d+) \S+\)$`)
	relocationParamRE = regexp.MustCompile(`^Params\.([A-Za-z0-9_.-]+)$`)
)

// readRunJournal reads a .jsonl or .jsonl.gz file strictly. journal is false
// for a file that holds no journal record (a transcript, a coordinator log);
// problem names what keeps a journal's coverage incomplete: an unreadable
// file, a line that is not a record, or a journal that does not start a run.
func readRunJournal(path string) (recs []wf.JournalRecord, journal bool, problem string) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err.Error()
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, false, err.Error()
		}
		defer gz.Close()
		r = gz
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<30)
	bad, line := 0, 0
	var lastSeq int64
	for sc.Scan() {
		line++
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var rec wf.JournalRecord
		var shape map[string]json.RawMessage
		if json.Unmarshal(sc.Bytes(), &rec) != nil || json.Unmarshal(sc.Bytes(), &shape) != nil {
			bad++
			continue
		}
		if rec.Run != "" && rec.Seq > 0 {
			journal = true
		}
		// A record has its identity and shape: Run, Seq and Kind present, Run
		// and Kind set, and Seq increasing.
		_, hasRun := shape["Run"]
		_, hasSeq := shape["Seq"]
		_, hasKind := shape["Kind"]
		if !hasRun || !hasSeq || !hasKind || rec.Run == "" || rec.Kind == 0 || rec.Seq <= lastSeq {
			bad++
			continue
		}
		lastSeq = rec.Seq
		recs = append(recs, rec)
	}
	switch {
	case !journal && sc.Err() == nil:
		return nil, false, ""
	case sc.Err() != nil:
		return recs, true, fmt.Sprintf("read stopped at line %d: %v", line, sc.Err())
	case bad > 0:
		return recs, true, fmt.Sprintf("%d lines are not journal records", bad)
	case len(recs) == 0 || recs[0].Kind != wf.JournalRunStarted:
		return recs, true, "the journal does not start with run_started (truncated?)"
	}
	return recs, true, ""
}

// relocationRefusals checks the whole journal as a fork would; on a refusal
// it notes the record, drops it and checks again, so one refusal does not
// hide the next while every record keeps the context the check reads (a
// command state's earlier records, the run's roots and path params). A
// run_started parameter refusal drops that parameter and checks on. problem
// names coverage it could not complete.
func relocationRefusals(journal string, recs []wf.JournalRecord) (out []relocationRefusal, problem string) {
	var started struct{ Def string }
	_ = json.Unmarshal(recs[0].Data, &started)
	recs = slices.Clone(recs)
	for len(out) < relocationRefusalCap {
		err := wf.CheckJournalRelocation(recs, wf.PathRoots{})
		if err == nil {
			return out, ""
		}
		msg := err.Error()
		field := msg
		if m := relocationFieldRE.FindStringSubmatch(msg); m != nil {
			field = m[1]
		}
		at := -1
		if m := relocationSeqRE.FindStringSubmatch(msg); m != nil {
			for i, rec := range recs {
				if fmt.Sprint(rec.Seq) == m[1] {
					at = i
				}
			}
		}
		switch {
		case at < 0:
			return out, "a refusal names no record of the journal: " + msg
		case at == 0:
			param := relocationParamRE.FindStringSubmatch(field)
			if param == nil {
				return out, "run_started refused: " + msg
			}
			var data map[string]any
			if json.Unmarshal(recs[0].Data, &data) != nil {
				return out, "run_started unreadable: " + msg
			}
			params, _ := data["Params"].(map[string]any)
			delete(params, param[1])
			raw, _ := json.Marshal(data)
			recs[0].Data = raw
			out = append(out, relocationRefusal{Journal: journal, Def: started.Def, State: "run_started", Kind: "run_started", Field: field, Seq: int64(recs[0].Seq)})
		default:
			rec := recs[at]
			out = append(out, relocationRefusal{Journal: journal, Def: started.Def, Instance: rec.Instance, State: rec.State, Kind: fmt.Sprint(rec.Kind), Field: field, Seq: int64(rec.Seq)})
			recs = slices.Delete(recs, at, at+1)
		}
	}
	return out, fmt.Sprintf("more than %d refusals: the rest are unchecked", relocationRefusalCap)
}

// relocationKnown are the refusals the recorded journals still carry, by
// definition, state, record kind and field (indices and item keys
// generalized), each with what became of it. Journals are history: a fix in
// the definitions changes what new runs record, not what old ones did.
var relocationKnown = map[string]string{
	"superauto SweepMeasurementRead accepted Output.measurement.after.artifactDirectory": "fixed: suite evidence carries portable roots (portableIdentity) and masked receipt text",
	"superauto StepBack effect_intent Effect.Args.argv[]":                                "fixed: roastCodeCapped's report path is its own typed argument (setRunFieldPath)",
	"superauto ReportRender accepted Output.handback":                                    "fixed: the computed report and handback carry the records directory as an encoded reference, resolved when report.md and handback.md are written",
	"superauto RoastSeatJudge submitted Output.evidence":                                 "open: a judge's evidence prose cites absolute workspace paths",
	"superauto RoastSeatJudge accepted Output.evidence":                                  "open: a judge's evidence prose cites absolute workspace paths",
	"superauto RoastPanelSeats child_settled Result.evidence":                            "open: carries the judge's evidence prose",
	"superauto RoastPanelSeats accepted Output.Items.*.Result.evidence":                  "open: carries the judge's evidence prose",
	"superauto RoastJudges child_settled Result.votes[].evidence":                        "open: carries the judge's evidence prose",
	"superauto RoastJudges accepted Output.Items.*.Result.votes[].evidence":              "open: carries the judge's evidence prose",
	"superauto RoastReporterInputs accepted Output.PACKETS_JSON":                         "open: the reporter's packets carry the judges' evidence prose",
}

// relocationExcluded are evidence files, by path suffix, whose refusals and
// coverage problems are logged but do not fail the sweep, each with why.
var relocationExcluded = map[string]string{
	"workflow-checker/fanout1/step2/golden-journal.jsonl": "stale: a checker golden recorded before the definitions typed their paths " +
		"(an untyped measurementExecutable param, untyped run.md and descent paths); no journal recorded by the current definitions refuses these states",
	"workflow-checker-archive/wf-amend/evidence/fork-journal-tail.jsonl.gz": "an excerpt: the tail of a fork journal, without its run_started",
}

// relocationExclusion is why path is excluded, or "".
func relocationExclusion(path string) string {
	for suffix, why := range relocationExcluded {
		if strings.HasSuffix(path, "/"+suffix) {
			return why
		}
	}
	return ""
}

var (
	relocationIndexRE = regexp.MustCompile(`\[\d+\]`)
	relocationItemRE  = regexp.MustCompile(`\.Items\.[^.]+\.`)
)

// relocationKey generalizes a refusal to its relocationKnown key.
func relocationKey(r relocationRefusal) string {
	field := relocationItemRE.ReplaceAllString(relocationIndexRE.ReplaceAllString(r.Field, "[]"), ".Items.*.")
	return r.Def + " " + r.State + " " + r.Kind + " " + field
}

// TestJournalRelocationSweep lists every record of the recorded journals of
// the fork's definitions that a fork or rewind would refuse, grouped by
// relocationKey with the first journal and seq of each group, and fails on a
// group relocationKnown does not explain or on coverage it could not
// complete. Journals of other definitions (the engine's own reference
// workflows) are counted, not judged.
func TestJournalRelocationSweep(t *testing.T) {
	t.Parallel()
	roots := os.Getenv("WF_RELOCATION_JOURNALS")
	if roots == "" {
		t.Skip("set WF_RELOCATION_JOURNALS to the e2e evidence roots to sweep recorded journals")
	}
	fork := map[string]bool{}
	for _, r := range Registrations() {
		fork[r.Def.Name()] = true
	}
	seen := map[string]bool{}
	type group struct {
		first relocationRefusal
		count int
	}
	groups := map[string]*group{}
	var incomplete, excluded []string
	checked, foreign := 0, 0
	for _, root := range strings.Split(roots, ":") {
		var journals []string
		if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				incomplete = append(incomplete, p+": "+err.Error())
				return nil
			}
			if !d.IsDir() && (strings.HasSuffix(p, ".jsonl") || strings.HasSuffix(p, ".jsonl.gz")) {
				journals = append(journals, p)
			}
			return nil
		}); err != nil {
			incomplete = append(incomplete, root+": "+err.Error())
		}
		sort.Strings(journals)
		for _, p := range journals {
			sum, err := fileSHA256(p)
			if err != nil {
				incomplete = append(incomplete, p+": "+err.Error())
				continue
			}
			if seen[sum] {
				continue
			}
			seen[sum] = true
			recs, journal, problem := readRunJournal(p)
			if !journal && problem == "" {
				continue
			}
			if why := relocationExclusion(p); why != "" {
				n := 0
				if problem == "" {
					refusals, rest := relocationRefusals(p, recs)
					n, problem = len(refusals), rest
				}
				if problem != "" {
					problem = "; " + problem
				}
				excluded = append(excluded, fmt.Sprintf("%s: %d refusals%s\n    %s", p, n, problem, why))
				continue
			}
			if problem != "" {
				incomplete = append(incomplete, p+": "+problem)
				continue
			}
			var started struct{ Def string }
			_ = json.Unmarshal(recs[0].Data, &started)
			if !fork[started.Def] {
				foreign++
				continue
			}
			checked++
			refusals, problem := relocationRefusals(p, recs)
			if problem != "" {
				incomplete = append(incomplete, p+": "+problem)
			}
			for _, r := range refusals {
				key := relocationKey(r)
				if g := groups[key]; g != nil {
					g.count++
					continue
				}
				groups[key] = &group{first: r, count: 1}
			}
		}
	}
	if checked == 0 {
		t.Fatalf("no fork run journal under %s", roots)
	}
	var known, unknown []string
	for key, g := range groups {
		line := fmt.Sprintf("%s: %d records; first %s@%d (%s)", key, g.count, g.first.Journal, g.first.Seq, g.first.Instance)
		if reason := relocationKnown[key]; reason != "" {
			known = append(known, line+"\n    "+reason)
		} else {
			unknown = append(unknown, line)
		}
	}
	slices.Sort(known)
	slices.Sort(unknown)
	slices.Sort(incomplete)
	slices.Sort(excluded)
	t.Logf("%d fork journals checked, %d of other definitions skipped; known refusals:\n%s\nexcluded:\n%s", checked, foreign, strings.Join(known, "\n"), strings.Join(excluded, "\n"))
	if len(incomplete) > 0 {
		t.Errorf("coverage incomplete in %d files:\n%s", len(incomplete), strings.Join(incomplete, "\n"))
	}
	if len(unknown) > 0 {
		t.Errorf("%d kinds of record a fork or rewind refuses that relocationKnown does not explain:\n%s", len(unknown), strings.Join(unknown, "\n"))
	}
}

// The sweep fails closed: a truncated journal, a line that is not a record,
// and a refusal past the cap are incomplete coverage, never a clean result.
func TestReadRunJournalFailsClosed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	start := `{"Seq":1,"Kind":1,"Run":"r","Data":{"Def":"superauto"}}` + "\n"
	next := `{"Seq":2,"Kind":4,"Run":"r","State":"S","Data":{}}` + "\n"
	for name, c := range map[string]struct {
		text    string
		journal bool
		problem bool
	}{
		"whole":      {start + next, true, false},
		"truncated":  {next, true, true},
		"bad line":   {start + "{not json\n" + next, true, true},
		"not record": {start + `{"type":"not a record","Data":{}}` + "\n" + next, true, true},
		"no kind":    {start + `{"Seq":2,"Run":"r","Data":{}}` + "\n", true, true},
		"seq back":   {start + next + next, true, true},
		"transcript": {`{"type":"user","message":"hi"}` + "\n", false, false},
	} {
		_, journal, problem := readRunJournal(write(strings.ReplaceAll(name, " ", "-")+".jsonl", c.text))
		if journal != c.journal || (problem != "") != c.problem {
			t.Errorf("%s: journal %v problem %q, want journal %v problem %v", name, journal, problem, c.journal, c.problem)
		}
	}
	// A journal with more refusals than the cap is incomplete.
	roots := wf.PathRoots{Workspace: "/src/ws", State: "/src/state"}
	recs := []wf.JournalRecord{{Roots: &roots, Seq: 1, Kind: wf.JournalRunStarted, Run: "r", Data: json.RawMessage(`{}`)}}
	for i := range relocationRefusalCap + 1 {
		recs = append(recs, wf.JournalRecord{Seq: int64(i + 2), Kind: wf.JournalAccepted, Run: "r", State: "S", Data: json.RawMessage(`{"Output":"/src/ws/x"}`)})
	}
	if refusals, problem := relocationRefusals("j", recs); len(refusals) != relocationRefusalCap || problem == "" {
		t.Errorf("past the cap: %d refusals, problem %q", len(refusals), problem)
	}
}
