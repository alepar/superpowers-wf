// Package verify checks one finished eval run against a declared Expectation
// and reports every failed check by name.
//
// Owns: reading a run's journal (FileJournal format, typed payloads), finding
// the terminal, epic id and run branch through the superauto RunSurface, and
// the named checks over the terminal, the bead tree, the code at the run
// branch tip and the journal invariants.
// Does not: hardcode any project (every title, edge and signature comes from
// the Expectation), run or drive a run (evals/oracle does), or fix what it
// finds: it returns failures.
// Extend by: a new eval project is a new Expectation value; a new check is a
// constant, one function appending to the Result and a test in verify_test.go.
package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// Check names: stable identifiers of the failures Verify reports.
const (
	CheckTerminal           = "terminal"
	CheckEpicExists         = "epic-exists"
	CheckLeavesClosed       = "leaves-closed"
	CheckSweepLeaf          = "sweep-leaf"
	CheckOtherLeavesCovered = "other-leaves-covered"
	CheckEdgeExists         = "edge-exists"
	CheckEdgeOrder          = "edge-order"
	CheckSignatures         = "signatures"
	CheckGoTest             = "go-test"
	CheckJournalEffects     = "journal-effects-settled"
	CheckJournalAttempts    = "journal-attempts-settled"
	CheckEdgeUnchecked      = "edge-effect-unchecked"
)

// Edge says Dependent is blocked by Blocker (bead titles), and Blocker must
// have closed no later than Dependent.
type Edge struct{ Dependent, Blocker string }

// Expectation is what one finished run must look like.
type Expectation struct {
	Terminal     string            // the run's terminal
	Leaves       []string          // leaf titles that must exist and be closed
	SweepPrefix  string            // a leaf with this title prefix must exist and be closed
	CoversPrefix string            // any other leaf must be closed and carry a line starting with this
	Edges        []Edge            // blocked-by edges (with a blocked-by reason line), blocker closed first
	Funcs        map[string]string // function name to its exact signature in the package at the branch tip
}

// Failure is one failed check; Check is one of the Check constants.
type Failure struct{ Check, Detail string }

// Result lists every failed check, never just the first. No failures is a pass.
type Result struct{ Failed []Failure }

func (r *Result) fail(check, format string, a ...any) {
	r.Failed = append(r.Failed, Failure{Check: check, Detail: fmt.Sprintf(format, a...)})
}

// Facts are the run result datums found in the journal through a RunSurface.
type Facts struct {
	Terminal string // the run_ended terminal, "" if the run has not ended
	EpicID   string // the epic id, "" if not journaled
	Branch   string // the run branch: BranchPrefix plus the BranchParam value
}

// ReadJournal returns the run's records from the FileJournal under stateDir.
func ReadJournal(stateDir string, run wf.RunID) ([]wf.JournalRecord, error) {
	j := wf.FileJournal(stateDir)
	unlock, err := j.Lock(run)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return j.Records(run)
}

func decode[T any](r wf.JournalRecord) (T, error) {
	var v T
	if len(r.Data) == 0 {
		return v, nil
	}
	if err := json.Unmarshal(r.Data, &v); err != nil {
		return v, fmt.Errorf("%w: seq %d %s: %v", wf.ErrCorruptJournal, r.Seq, r.Kind, err)
	}
	return v, nil
}

// ReadFacts finds the terminal, epic id and branch in recs through s. The epic
// id is the EpicField of the result the EpicState settled with (its
// child_settled record), or, for a state that is not a Sub, of its accepted
// output. A datum the journal does not hold is left empty.
func ReadFacts(recs []wf.JournalRecord, s superauto.RunSurface) (Facts, error) {
	var f Facts
	var params map[string]string
	for _, r := range recs {
		switch r.Kind {
		case wf.JournalRunStarted:
			d, err := decode[wf.RunStartedData](r)
			if err != nil {
				return f, err
			}
			params = d.Params
		case wf.JournalRunEnded:
			d, err := decode[wf.RunEndedData](r)
			if err != nil {
				return f, err
			}
			f.Terminal = d.Terminal
		case wf.JournalChildSettled:
			d, err := decode[wf.ChildSettledData](r)
			if err != nil {
				return f, err
			}
			if d.State == s.EpicState {
				f.EpicID = stringField(d.Result, s.EpicField, f.EpicID)
			}
		case wf.JournalAccepted:
			if r.Instance == "" && r.State == s.EpicState {
				d, err := decode[wf.AcceptedData](r)
				if err != nil {
					return f, err
				}
				f.EpicID = stringField(d.Output, s.EpicField, f.EpicID)
			}
		}
	}
	if slug := params[s.BranchParam]; slug != "" {
		f.Branch = s.BranchPrefix + slug
	}
	return f, nil
}

// stringField returns the string field name of the JSON object raw, or def.
func stringField(raw json.RawMessage, name, def string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return def
	}
	var s string
	if json.Unmarshal(m[name], &s) != nil || s == "" {
		return def
	}
	return s
}

// CheckJournal checks the journal invariants: every effect_intent has an
// effect_result or an effect_settled record, and every instruction_issued was
// settled: its token was submitted or rejected, a later instruction was issued
// for the same instance and state (it superseded the attempt), or the instance
// reached a terminal (run_ended for the run, child_settled for a child). A
// transition journaled with an UncheckedFailure fails edge-effect-unchecked.
func CheckJournal(recs []wf.JournalRecord) []Failure {
	var res Result
	settled := map[int64]bool{}
	ended := map[string]bool{}
	tokenDone := map[string]bool{} // "<instance>|<state>|<token>"
	lastIssue := map[string]int64{}
	type issue struct {
		seq             int64
		instance, state string
		token           string
	}
	var issues []issue
	var intents []int64
	for _, r := range recs {
		switch r.Kind {
		case wf.JournalEffectIntent:
			intents = append(intents, r.Seq)
		case wf.JournalEffectResult:
			if d, err := decode[wf.EffectResultData](r); err == nil {
				settled[d.Intent] = true
			}
		case wf.JournalEffectSettled:
			if d, err := decode[wf.EffectSettledData](r); err == nil {
				settled[d.Intent] = true
			}
		case wf.JournalTransition:
			if d, err := decode[wf.TransitionData](r); err == nil && d.UncheckedFailure != "" {
				res.fail(CheckEdgeUnchecked, "transition %q to %q followed a failed edge effect no target checked: %s", r.State, d.To, d.UncheckedFailure)
			}
		case wf.JournalInstructionIssued:
			d, err := decode[wf.InstructionIssuedData](r)
			if err != nil {
				res.fail(CheckJournalAttempts, "%v", err)
				continue
			}
			issues = append(issues, issue{r.Seq, r.Instance, r.State, d.Token})
			lastIssue[r.Instance+"|"+r.State] = r.Seq
		case wf.JournalSubmitted:
			if d, err := decode[wf.SubmittedData](r); err == nil {
				tokenDone[r.Instance+"|"+r.State+"|"+d.Token] = true
			}
		case wf.JournalRejected:
			if d, err := decode[wf.RejectedData](r); err == nil {
				tokenDone[r.Instance+"|"+r.State+"|"+d.Token] = true
			}
		case wf.JournalRunEnded:
			ended[""] = true
		case wf.JournalChildSettled:
			if d, err := decode[wf.ChildSettledData](r); err == nil {
				ended[d.ID] = true
			}
		}
	}
	for _, seq := range intents {
		if !settled[seq] {
			res.fail(CheckJournalEffects, "effect_intent seq %d has no effect_result or effect_settled", seq)
		}
	}
	for _, is := range issues {
		if tokenDone[is.instance+"|"+is.state+"|"+is.token] || ended[is.instance] || lastIssue[is.instance+"|"+is.state] > is.seq {
			continue
		}
		res.fail(CheckJournalAttempts, "instruction_issued seq %d (%q, instance %q) was never submitted, rejected, superseded or ended", is.seq, is.state, is.instance)
	}
	return res.Failed
}

// Verify checks one finished run. stateDir holds the FileJournal, run is its
// id and dir is the repository the run worked in. It returns an error only
// when the journal itself cannot be read; every other problem, including a
// missing git, bd or go, is a named Failure.
func Verify(stateDir string, run wf.RunID, dir string, exp Expectation, s superauto.RunSurface) (Result, error) {
	recs, err := ReadJournal(stateDir, run)
	if err != nil {
		return Result{}, fmt.Errorf("reading journal of run %s: %w", run, err)
	}
	facts, err := ReadFacts(recs, s)
	if err != nil {
		return Result{}, err
	}
	var res Result
	switch {
	case facts.Terminal == "":
		res.fail(CheckTerminal, "run %s has not ended; want terminal %q", run, exp.Terminal)
	case facts.Terminal != exp.Terminal:
		res.fail(CheckTerminal, "terminal is %q, want %q", facts.Terminal, exp.Terminal)
	}
	res.Failed = append(res.Failed, CheckJournal(recs)...)
	checkBeads(&res, dir, facts, exp)
	checkCode(&res, dir, facts, exp)
	return res, nil
}

// ---------------------------------------------------------------- beads

type bead struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	Status       string `json:"status"`
	Type         string `json:"issue_type"`
	Parent       string `json:"parent"`
	ClosedAt     string `json:"closed_at"`
	Dependencies []struct {
		DependsOn string `json:"depends_on_id"`
		Type      string `json:"type"`
	} `json:"dependencies"`
}

func (b bead) closed() bool { return b.Status == "closed" }

func listBeads(dir string) ([]bead, error) {
	if _, err := exec.LookPath("bd"); err != nil {
		return nil, errors.New("bd is not on PATH")
	}
	cmd := exec.Command("bd", "list", "--json", "--all", "--limit", "0")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("bd list: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	var bs []bead
	if err := json.Unmarshal(out, &bs); err != nil {
		return nil, fmt.Errorf("bd list output: %v", err)
	}
	return bs, nil
}

// descendants returns every bead under epic (children, grandchildren, ...).
func descendants(all []bead, epic string) []bead {
	in := map[string]bool{epic: true}
	var out []bead
	for grew := true; grew; {
		grew = false
		for _, b := range all {
			if !in[b.ID] && in[b.Parent] {
				in[b.ID] = true
				out = append(out, b)
				grew = true
			}
		}
	}
	return out
}

func checkBeads(res *Result, dir string, facts Facts, exp Expectation) {
	if facts.EpicID == "" {
		res.fail(CheckEpicExists, "the journal carries no epic id")
		return
	}
	all, err := listBeads(dir)
	if err != nil {
		res.fail(CheckEpicExists, "%v", err)
		return
	}
	if !slices.ContainsFunc(all, func(b bead) bool { return b.ID == facts.EpicID }) {
		res.fail(CheckEpicExists, "epic %s is not in the tracker", facts.EpicID)
		return
	}
	tree := descendants(all, facts.EpicID)
	hasChild := map[string]bool{}
	for _, b := range tree {
		hasChild[b.Parent] = true
	}
	var leaves []bead
	for _, b := range tree {
		if !hasChild[b.ID] && b.Type != "epic" {
			leaves = append(leaves, b)
		}
	}
	byTitle := func(title string) (bead, bool) {
		for _, b := range leaves {
			if b.Title == title {
				return b, true
			}
		}
		return bead{}, false
	}

	prescribed := map[string]bool{}
	for _, title := range exp.Leaves {
		prescribed[title] = true
		b, ok := byTitle(title)
		switch {
		case !ok:
			res.fail(CheckLeavesClosed, "leaf %q does not exist under epic %s", title, facts.EpicID)
		case !b.closed():
			res.fail(CheckLeavesClosed, "leaf %q is %s, want closed", title, b.Status)
		}
	}
	if exp.SweepPrefix != "" {
		found := false
		for _, b := range leaves {
			if strings.HasPrefix(b.Title, exp.SweepPrefix) {
				found = true
				prescribed[b.Title] = true
				if !b.closed() {
					res.fail(CheckSweepLeaf, "sweep leaf %q is %s, want closed", b.Title, b.Status)
				}
			}
		}
		if !found {
			res.fail(CheckSweepLeaf, "no leaf with title prefix %q", exp.SweepPrefix)
		}
	}
	for _, b := range leaves {
		if prescribed[b.Title] {
			continue
		}
		if !b.closed() {
			res.fail(CheckOtherLeavesCovered, "leaf %q (%s) is %s, want closed", b.Title, b.ID, b.Status)
		}
		if !hasLinePrefix(b.Description, exp.CoversPrefix) {
			res.fail(CheckOtherLeavesCovered, "leaf %q (%s) has no %q line", b.Title, b.ID, exp.CoversPrefix)
		}
	}
	for _, e := range exp.Edges {
		checkEdge(res, tree, e)
	}
}

func hasLinePrefix(text, prefix string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), prefix) {
			return true
		}
	}
	return false
}

// checkEdge checks e exists as a blocks dependency with a "blocked-by <id>"
// reason line on the dependent, and that the blocker closed no later than the
// dependent. bd stamps closed_at to the second, so a tie passes.
func checkEdge(res *Result, tree []bead, e Edge) {
	find := func(title string) (bead, bool) {
		for _, b := range tree {
			if b.Title == title {
				return b, true
			}
		}
		return bead{}, false
	}
	dep, ok1 := find(e.Dependent)
	blk, ok2 := find(e.Blocker)
	if !ok1 || !ok2 {
		res.fail(CheckEdgeExists, "edge %q blocked by %q: bead %q is missing", e.Dependent, e.Blocker, map[bool]string{true: e.Blocker, false: e.Dependent}[ok1])
		return
	}
	blocked := slices.ContainsFunc(dep.Dependencies, func(d struct {
		DependsOn string `json:"depends_on_id"`
		Type      string `json:"type"`
	}) bool {
		return d.Type == "blocks" && d.DependsOn == blk.ID
	})
	if !blocked {
		res.fail(CheckEdgeExists, "%q (%s) is not blocked by %q (%s)", e.Dependent, dep.ID, e.Blocker, blk.ID)
	} else if !hasLinePrefix(dep.Description, "blocked-by "+blk.ID) {
		res.fail(CheckEdgeExists, "%q (%s) has the edge but no \"blocked-by %s\" reason line", e.Dependent, dep.ID, blk.ID)
	}
	if !blk.closed() || !dep.closed() {
		res.fail(CheckEdgeOrder, "%q is %s and %q is %s; both must be closed, the blocker first", e.Blocker, blk.Status, e.Dependent, dep.Status)
	} else if blk.ClosedAt > dep.ClosedAt { // RFC 3339 UTC strings order lexically
		res.fail(CheckEdgeOrder, "blocker %q closed at %s, after %q at %s", e.Blocker, blk.ClosedAt, e.Dependent, dep.ClosedAt)
	}
}

// ---------------------------------------------------------------- code

// checkCode checks the signatures and go test at the run branch tip, in a
// detached worktree that it removes afterwards.
func checkCode(res *Result, dir string, facts Facts, exp Expectation) {
	failBoth := func(format string, a ...any) {
		res.fail(CheckSignatures, format, a...)
		res.fail(CheckGoTest, format, a...)
	}
	if facts.Branch == "" {
		failBoth("the journal carries no run branch")
		return
	}
	if _, err := exec.LookPath("git"); err != nil {
		failBoth("git is not on PATH")
		return
	}
	tmp, err := os.MkdirTemp("", "verify-wt-")
	if err != nil {
		failBoth("%v", err)
		return
	}
	defer os.RemoveAll(tmp)
	wt := filepath.Join(tmp, "wt")
	if out, err := run(dir, "git", "worktree", "add", "--detach", wt, facts.Branch); err != nil {
		failBoth("git worktree add %s: %v: %s", facts.Branch, err, out)
		return
	}
	defer func() {
		_, _ = run(dir, "git", "worktree", "remove", "--force", wt)
		_, _ = run(dir, "git", "worktree", "prune")
	}()

	checkSignatures(res, wt, facts.Branch, exp.Funcs)
	if _, err := exec.LookPath("go"); err != nil {
		res.fail(CheckGoTest, "go is not on PATH")
		return
	}
	if out, err := run(wt, "go", "test", "./..."); err != nil {
		res.fail(CheckGoTest, "go test ./... at %s: %v\n%s", facts.Branch, err, tail(out))
	}
}

func run(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 2000 {
		return "..." + s[len(s)-2000:]
	}
	return s
}

func checkSignatures(res *Result, dir, branch string, want map[string]string) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		res.fail(CheckSignatures, "parsing %s: %v", branch, err)
		return
	}
	got := map[string]string{}
	for _, p := range pkgs {
		for _, f := range p.Files {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Recv != nil {
					continue
				}
				fd.Body, fd.Doc = nil, nil
				var b bytes.Buffer
				if err := printer.Fprint(&b, fset, fd); err == nil {
					got[fd.Name.Name] = b.String()
				}
			}
		}
	}
	for _, name := range sortedKeys(want) {
		switch g, ok := got[name]; {
		case !ok:
			res.fail(CheckSignatures, "function %s is missing at %s", name, branch)
		case g != want[name]:
			res.fail(CheckSignatures, "function %s is %q, want %q", name, g, want[name])
		}
	}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
