package superauto

// Prompt A/B harness for the super-code agent states. The fixtures and the
// trial runner live in testdata/prompt-ab; run-trials documents the flow.
// Both tests are skipped unless their environment variable is set, so the
// normal gate is unchanged.
//
//   - TestPromptABCapture (SUPERCODE_AB_OUT=<dir>) drives each fixture's Code
//     child offline to its target state and writes the issued prompt, the
//     snapshot of the files that state's agent is told to read, and a manifest
//     of digests.
//   - TestPromptABReplay (SUPERCODE_AB_RESULTS=<dir>) submits each recorded
//     model response once to the same pending state in a fresh offline run and
//     writes replay.json and summary.md into that dir.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

const abFixtureRoot = "testdata/prompt-ab"

// abWorkspace is the simulated run workspace, so prompts carry no checkout path.
const abWorkspace = "/repo"

type abFile struct {
	Path   string `json:"path"`
	Src    string `json:"src,omitempty"`
	Absent bool   `json:"absent,omitempty"`
}

type abFixture struct {
	name           string
	State          string   `json:"state"`
	Expected       string   `json:"expected"`
	Why            string   `json:"why"`
	Base           string   `json:"base"`
	Head           string   `json:"head"`
	CompletionKind string   `json:"completionKind"`
	TestPathspecs  string   `json:"testPathspecs"`
	Blocker        string   `json:"blocker"`
	Files          []abFile `json:"files"`
}

func abFixtures(t *testing.T) []abFixture {
	t.Helper()
	entries, err := os.ReadDir(abFixtureRoot)
	if err != nil {
		t.Fatal(err)
	}
	var out []abFixture
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(abFixtureRoot, e.Name(), "fixture.json"))
		if !e.IsDir() || os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		fx := abFixture{name: e.Name()}
		if err := json.Unmarshal(b, &fx); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		out = append(out, fx)
	}
	return out
}

func abFixtureByName(t *testing.T, name string) abFixture {
	t.Helper()
	for _, fx := range abFixtures(t) {
		if fx.name == name {
			return fx
		}
	}
	t.Fatalf("no prompt-ab fixture %q", name)
	return abFixture{}
}

// abSoftTB records the engine's script errors instead of failing the test: a
// replayed response that the run cannot continue past is a result, not a
// harness failure.
type abSoftTB struct {
	testing.TB
	errs []string
}

func (s *abSoftTB) Errorf(format string, args ...any) {
	s.errs = append(s.errs, fmt.Sprintf(format, args...))
}
func (s *abSoftTB) Error(args ...any)                 { s.errs = append(s.errs, fmt.Sprint(args...)) }
func (s *abSoftTB) Fatalf(format string, args ...any) { s.Errorf(format, args...) }
func (s *abSoftTB) Fatal(args ...any)                 { s.Error(args...) }

// abRun drives the Code child to fx's target state with the real prompt files,
// then plays extra (the replayed submission, if any).
func abRun(t *testing.T, fx abFixture, tb testing.TB, extra ...wftest.Step) (*wftest.Trace, string) {
	t.Helper()
	root := skillsRootDir(t)
	for _, f := range []string{"task-reviewer-prompt.md", "triage-prompt.md", "final-review-prompt.md"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "super-code", f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := newGateWorld()
	tracker := newTracker(w, trackedBead{ID: "t1"})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), fx.Base)
	roundSnapshotFiles(t, w, tracker, "", t.TempDir())
	// Implement's marker type is local to the Code definition; wftest.Fail
	// names the state by its type name only.
	type Implement struct{}
	impl := wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: fx.Head, CompletionKind: fx.CompletionKind, TestPathspecs: fx.TestPathspecs})
	var steps []wftest.Step
	switch fx.State {
	case "Review":
		steps = []wftest.Step{impl}
	case "Triage":
		steps = []wftest.Step{wftest.Fail((*wf.Agent[Implement, codeImplOut])(nil), wf.FailBlocked, fx.Blocker)}
	case "FinalRev":
		steps = []wftest.Step{impl, wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: fx.Head})}
	default:
		t.Fatalf("%s: unknown state %q", fx.name, fx.State)
	}
	tr := wftest.New(codeHarness(true), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(root), wftest.WithWorkspace(abWorkspace),
		wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(tb)).Run(append(steps, extra...)...)
	return tr, root
}

// abIssued is the last instruction issued at state.
func abIssued(t *testing.T, tr *wftest.Trace, state string) (wf.JournalRecord, wf.InstructionIssuedData, bool) {
	t.Helper()
	var rec wf.JournalRecord
	var data wf.InstructionIssuedData
	found := false
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalInstructionIssued && r.State == state {
			rec, data, found = r, issuedAt(t, r), true
		}
	}
	return rec, data, found
}

// abNormalize replaces the per-run values (run id, token, the temporary asset
// root) and the integration worktree the harness joins as "/repo//wt" with
// fixed text, so the two arms render byte-identical prompts outside the schema.
func abNormalize(prompt, run, token, assets string) string {
	return strings.NewReplacer(
		run, "RUN_ID",
		token, "TOKEN",
		assets, "/plugin/skills",
		abWorkspace+"//wt", abWorkspace+"/.worktrees/super-auto/s1",
	).Replace(prompt)
}

// abSnapshot is the sorted, compact path-to-content JSON of fx's files (null
// for a file the agent is told to read that does not exist), and its sha256.
func abSnapshot(t *testing.T, fx abFixture) ([]byte, string) {
	t.Helper()
	m := map[string]*string{}
	for _, f := range fx.Files {
		if f.Absent {
			m[f.Path] = nil
			continue
		}
		b, err := os.ReadFile(filepath.Join(abFixtureRoot, fx.name, f.Src))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		m[f.Path] = &s
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil { // map keys encode sorted
		t.Fatal(err)
	}
	out := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	sum := sha256.Sum256(out)
	return out, hex.EncodeToString(sum[:])
}

func abSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestPromptABCapture(t *testing.T) {
	out := os.Getenv("SUPERCODE_AB_OUT")
	if out == "" {
		t.Skip("set SUPERCODE_AB_OUT to capture the prompt A/B fixtures")
	}
	type entry struct {
		State          string `json:"state"`
		Expected       string `json:"expected"`
		SnapshotSHA256 string `json:"snapshotSha256"`
		PromptSHA256   string `json:"promptSha256"`
	}
	manifest := map[string]entry{}
	for _, fx := range abFixtures(t) {
		tr, assets := abRun(t, fx, t)
		rec, in, ok := abIssued(t, tr, fx.State)
		if !ok {
			t.Fatalf("%s: %s not issued; route %v", fx.name, fx.State, tr.Route())
		}
		prompt := abNormalize(in.Prompt, string(rec.Run), in.Token, assets)
		snap, digest := abSnapshot(t, fx)
		dir := filepath.Join(out, fx.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "prompt.md"), []byte(prompt), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), snap, 0o644); err != nil {
			t.Fatal(err)
		}
		manifest[fx.name] = entry{State: fx.State, Expected: fx.Expected, SnapshotSHA256: digest, PromptSHA256: abSHA(prompt)}
	}
	b, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(out, "manifest.json"), append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// abMeta is the runner's record of one trial (run-trials writes it beside the
// raw claude -p output).
type abMeta struct {
	Fixture string `json:"fixture"`
	Arm     string `json:"arm"`
	Model   string `json:"model"`
	Trial   int    `json:"trial"`
	Order   int    `json:"order"` // 1 when this arm ran first in its pair
}

type abUsage struct {
	Input  int `json:"input"`
	Output int `json:"output"`
	Total  int `json:"total"`
}

type abReplay struct {
	abMeta
	File      string   `json:"file"`
	Envelope  string   `json:"envelope"` // bare, fenced, or what kept it from parsing
	Submitted bool     `json:"submitted"`
	Accepted  bool     `json:"accepted"`
	Refusal   []string `json:"refusal,omitempty"`
	Label     string   `json:"label"`
	Gate      string   `json:"gate,omitempty"` // FinalRev: fix or deferred, from the severities
	// ReviewVerdict is FinalRev's verdict line in the settled CodeResult: in
	// this harness the run drains either way and the caller gates on it.
	ReviewVerdict string   `json:"reviewVerdict,omitempty"`
	Next          string   `json:"next"`
	RouteTail     []string `json:"routeTail,omitempty"`
	Terminal      string   `json:"terminal,omitempty"`
	Notes         []string `json:"notes,omitempty"`
	Usage         abUsage  `json:"usage"`
}

// abEnvelope extracts the "submission" object from a model reply: a bare JSON
// object, or the first ```json fence, unwrapped once without editing any
// field. The envelope says which, and "+prose" when text surrounds it.
func abEnvelope(text string) (json.RawMessage, string) {
	s := strings.TrimSpace(text)
	envelope := "bare"
	if i := strings.Index(s, "```"); i >= 0 && !strings.HasPrefix(s, "{") {
		envelope = "fenced"
		if i > 0 {
			envelope += "+prose"
		}
		body := s[i:]
		nl := strings.IndexByte(body, '\n')
		end := strings.Index(body[max(nl, 0):], "\n```")
		if nl < 0 || end < 0 {
			return nil, "unclosed fence"
		}
		if rest := strings.TrimSpace(body[nl+end+len("\n```"):]); rest != "" && !strings.HasSuffix(envelope, "+prose") {
			envelope += "+prose"
		}
		s = body[nl+1 : nl+end]
	}
	dec := json.NewDecoder(strings.NewReader(s))
	var env map[string]json.RawMessage
	if err := dec.Decode(&env); err != nil {
		return nil, envelope + ", not json: " + err.Error()
	}
	if rest := strings.TrimSpace(s[dec.InputOffset():]); rest != "" && envelope == "bare" {
		envelope += "+prose"
	}
	sub, ok := env["submission"]
	if !ok {
		return nil, envelope + ", no submission key"
	}
	return sub, envelope
}

func abLabel(state string, sub json.RawMessage) (label, gate string) {
	switch state {
	case "Review":
		var v struct {
			Verdict string `json:"verdict"`
		}
		json.Unmarshal(sub, &v)
		return v.Verdict, ""
	case "Triage":
		var v struct {
			Verdict             string          `json:"verdict"`
			RequirementConflict json.RawMessage `json:"requirementConflict"`
		}
		json.Unmarshal(sub, &v)
		if len(v.RequirementConflict) > 0 && string(v.RequirementConflict) != "null" {
			return v.Verdict + "+requirementConflict", ""
		}
		return v.Verdict, ""
	}
	var v struct {
		Findings []struct {
			Severity string `json:"severity"`
		} `json:"findings"`
	}
	json.Unmarshal(sub, &v)
	var sev []string
	gate = "deferred"
	for _, f := range v.Findings {
		sev = append(sev, f.Severity)
		if f.Severity == "Blocking" || f.Severity == "Should-fix" {
			gate = "fix"
		}
	}
	sort.Strings(sev)
	if len(sev) == 0 {
		return "none", gate
	}
	return strings.Join(sev, ","), gate
}

func TestPromptABReplay(t *testing.T) {
	dir := os.Getenv("SUPERCODE_AB_RESULTS")
	if dir == "" {
		t.Skip("set SUPERCODE_AB_RESULTS to replay recorded prompt A/B responses")
	}
	metas, err := filepath.Glob(filepath.Join(dir, "*.meta.json"))
	if err != nil || len(metas) == 0 {
		t.Fatalf("no *.meta.json in %s (%v)", dir, err)
	}
	sort.Strings(metas)
	var all []abReplay
	for _, mp := range metas {
		var r abReplay
		b, err := os.ReadFile(mp)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &r.abMeta); err != nil {
			t.Fatalf("%s: %v", mp, err)
		}
		raw := strings.TrimSuffix(mp, ".meta.json") + ".raw.json"
		r.File = filepath.Base(raw)
		all = append(all, abReplayOne(t, raw, r))
	}
	b, _ := json.MarshalIndent(all, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "replay.json"), append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.md"), []byte(abSummary(all)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func abReplayOne(t *testing.T, raw string, r abReplay) abReplay {
	t.Helper()
	b, err := os.ReadFile(raw)
	if err != nil {
		r.Envelope = "missing raw output: " + err.Error()
		return r
	}
	var out struct {
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
		Usage   struct {
			Input         int `json:"input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
			Output        int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		r.Envelope = "raw output is not claude json: " + err.Error()
		return r
	}
	r.Usage.Input = out.Usage.Input + out.Usage.CacheCreation + out.Usage.CacheRead
	r.Usage.Output = out.Usage.Output
	r.Usage.Total = r.Usage.Input + r.Usage.Output
	if out.IsError {
		r.Notes = append(r.Notes, "claude reported is_error")
	}
	sub, envelope := abEnvelope(out.Result)
	r.Envelope = envelope
	if sub == nil {
		return r
	}
	fx := abFixtureByName(t, r.Fixture)
	r.Label, r.Gate = abLabel(fx.State, sub)
	soft := &abSoftTB{TB: t}
	tr, _ := abRun(t, fx, soft, wftest.SubmitAt(fx.State, sub))
	r.Notes = append(r.Notes, soft.errs...)
	// The decision on the submitted attempt: the first accepted or refused
	// record at the target state after its last issue before the submission.
	issuedSeq := int64(-1)
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalInstructionIssued && rec.State == fx.State && issuedSeq < 0 {
			issuedSeq = rec.Seq
		}
	}
	decided := false
	for _, rec := range tr.Journal() {
		if rec.Seq <= issuedSeq || rec.State != fx.State {
			continue
		}
		switch {
		case !decided && rec.Kind == wf.JournalAccepted:
			r.Submitted, r.Accepted, decided = true, true, true
		case !decided && (rec.Kind == wf.JournalRefused || rec.Kind == wf.JournalSubmissionRefused):
			r.Submitted, decided = true, true
			var d struct{ Reasons []string }
			json.Unmarshal(rec.Data, &d)
			r.Refusal = d.Reasons
		case r.Accepted && r.Next == "" && rec.Kind == wf.JournalTransition:
			var d wf.TransitionData
			json.Unmarshal(rec.Data, &d)
			r.Next = d.To
		}
	}
	if !decided {
		r.Notes = append(r.Notes, "no accepted or refused record at "+fx.State)
	}
	route := tr.Route()
	if i := slices.IndexFunc(route, func(s string) bool { return strings.HasSuffix(s, "/"+fx.State) }); i >= 0 {
		r.RouteTail = route[i+1:]
	}
	r.Terminal = tr.Terminal()
	if fx.State == "FinalRev" {
		for _, rec := range records(tr, wf.JournalChildSettled) {
			var d wf.ChildSettledData
			json.Unmarshal(rec.Data, &d)
			var res struct {
				ReviewVerdict string `json:"reviewVerdict"`
			}
			if d.State == "harnessRun" && json.Unmarshal(d.Result, &res) == nil {
				r.ReviewVerdict = res.ReviewVerdict
			}
		}
	}
	return r
}

func abSummary(all []abReplay) string {
	type key struct{ fixture, model, arm string }
	group := map[key][]abReplay{}
	var keys []key
	for _, r := range all {
		k := key{r.Fixture, r.Model, r.Arm}
		if _, ok := group[k]; !ok {
			keys = append(keys, k)
		}
		group[k] = append(group[k], r)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.fixture != b.fixture {
			return a.fixture < b.fixture
		}
		if a.model != b.model {
			return a.model < b.model
		}
		return a.arm < b.arm
	})
	var sb strings.Builder
	sb.WriteString("# Prompt A/B replay summary\n\n")
	sb.WriteString("| Fixture | Model | Arm | Trials | Labels | Next states | Accepted | Fenced | With prose | Input tokens | Output tokens | Total tokens |\n")
	sb.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, k := range keys {
		rs := group[k]
		sort.Slice(rs, func(i, j int) bool { return rs[i].Trial < rs[j].Trial })
		var labels, nexts []string
		acc, fenced, prose := 0, 0, 0
		var u abUsage
		for _, r := range rs {
			l := r.Label
			if r.Gate != "" {
				l += " (" + r.Gate + ")"
			}
			if l == "" {
				l = "-"
			}
			labels = append(labels, l)
			n := r.Next
			if n == "" {
				n = "-"
			}
			if r.ReviewVerdict != "" {
				n += " [" + r.ReviewVerdict + "]"
			}
			nexts = append(nexts, n)
			if r.Accepted {
				acc++
			}
			if strings.HasPrefix(r.Envelope, "fenced") {
				fenced++
			}
			if strings.Contains(r.Envelope, "+prose") {
				prose++
			}
			u.Input += r.Usage.Input
			u.Output += r.Usage.Output
			u.Total += r.Usage.Total
		}
		fmt.Fprintf(&sb, "| %s | %s | %s | %d | %s | %s | %d/%d | %d | %d | %d | %d | %d |\n", k.fixture, k.model, k.arm, len(rs),
			strings.Join(labels, "; "), strings.Join(nexts, "; "), acc, len(rs), fenced, prose, u.Input, u.Output, u.Total)
	}
	sb.WriteString("\n## A vs B (matched by fixture, model and trial)\n\n")
	sb.WriteString("| Fixture | Model | Trial | Label A | Label B | Label equal | Next A | Next B | Route equal |\n")
	sb.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	type pk struct {
		fixture, model string
		trial          int
	}
	pairs := map[pk]map[string]abReplay{}
	var pks []pk
	for _, r := range all {
		k := pk{r.Fixture, r.Model, r.Trial}
		if pairs[k] == nil {
			pairs[k] = map[string]abReplay{}
			pks = append(pks, k)
		}
		pairs[k][r.Arm] = r
	}
	sort.Slice(pks, func(i, j int) bool {
		a, b := pks[i], pks[j]
		if a.fixture != b.fixture {
			return a.fixture < b.fixture
		}
		if a.model != b.model {
			return a.model < b.model
		}
		return a.trial < b.trial
	})
	labelEq, routeEq, n := 0, 0, 0
	for _, k := range pks {
		a, okA := pairs[k]["A"]
		b, okB := pairs[k]["B"]
		if !okA || !okB {
			fmt.Fprintf(&sb, "| %s | %s | %d | %s | %s | unpaired | %s | %s | unpaired |\n", k.fixture, k.model, k.trial, a.Label, b.Label, a.Next, b.Next)
			continue
		}
		n++
		le := a.Label == b.Label
		re := a.Next == b.Next && a.Gate == b.Gate && a.ReviewVerdict == b.ReviewVerdict && slices.Equal(a.RouteTail, b.RouteTail)
		if le {
			labelEq++
		}
		if re {
			routeEq++
		}
		fmt.Fprintf(&sb, "| %s | %s | %d | %s | %s | %t | %s | %s | %t |\n", k.fixture, k.model, k.trial, a.Label, b.Label, le, a.Next, b.Next, re)
	}
	fmt.Fprintf(&sb, "\nExact labels equal in %d/%d pairs; routes (next state, FinalRev gate and verdict line, and the route after the target) equal in %d/%d.\n", labelEq, n, routeEq, n)
	return sb.String()
}
