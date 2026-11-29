package superauto

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// uncertainRoute is what sw-y1sf rules for an idempotent command whose
// outcome the engine cannot settle: the Uncertain edge's target, an effect
// the edge must carry ("" for none), and for a re-check its continuation and
// its Blocked-style end.
type uncertainRoute struct {
	to, effect      string
	cont, blockedTo string
}

// wantUncertain is the ruled route of every idempotent command, by state
// name (one name can sit in several definitions; each must match).
var wantUncertain = map[string]uncertainRoute{
	// R: on to the success edge's next state, whose reader tolerates the
	// missing product (TestUncertainContinueReadersTolerateMissingProduct).
	"ReportStatusSnapshot": {effect: "status-snapshot"},
	"ScopeUsage":           {to: "ScopeMeasured", effect: "scope-usage"},
	"CoveragePre":          {to: "CoverageBrief"},
	// RC: a typed re-check, then the continuation or a Blocked-style end.
	"scopeGradeUnitAllocate": {to: "scopeGradeUnitRecheck", cont: "scopeGradeUnitPacket", blockedTo: "scopeGradeUnitFailed"},
	"SweepRepairIntent":      {to: "SweepRepairIntentRecheck", cont: "SweepRepairCode", blockedTo: "ReportStalled"},
	"RoastWriteFindings":     {to: "RoastWriteFindingsRecheck", cont: "RoastJudges", blockedTo: "RoastDegraded"},
	"RoastWriteReport":       {to: "RoastWriteReportRecheck", cont: "RoastLedgerMerge", blockedTo: "RoastDegraded"},
	// B: the suite step, at each of its four sites (see
	// TestUncertainSuiteNeverReadsGreen).
	"RoundSuite":      {},
	"StandaloneSuite": {},
	"VerifyTests":     {},
	"ReportSweep":     {effect: "sweep-facts"},
}

func classEdge(s wf.StateView, class string) (wf.EdgeView, bool) {
	for _, e := range s.Edges {
		if e.Class == class {
			return e, true
		}
	}
	return wf.EdgeView{}, false
}

func viewState(v wf.DefView, name string) (wf.StateView, bool) {
	for _, s := range v.States {
		if s.Name == name {
			return s, true
		}
	}
	return wf.StateView{}, false
}

// Every idempotent command of every entry has the Uncertain route vision
// ruled for it (sw-y1sf), and nothing idempotent goes unruled.
func TestIdempotentCommandsHaveTheirUncertainRoute(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, d := range append(entryDefs(), Definition()) {
		walkDefs(wf.Inspect(d), func(v wf.DefView) {
			for _, s := range v.States {
				if !s.Idempotent {
					continue
				}
				want, ok := wantUncertain[s.Name]
				if !ok {
					t.Errorf("%s/%s: an idempotent command with no ruled Uncertain route", v.Name, s.Name)
					continue
				}
				seen[s.Name] = true
				e, ok := classEdge(s, "uncertain")
				if !ok {
					t.Errorf("%s/%s: no Uncertain route", v.Name, s.Name)
					continue
				}
				if want.to != "" && e.To != want.to {
					t.Errorf("%s/%s: Uncertain goes to %s, want %s", v.Name, s.Name, e.To, want.to)
				}
				if want.effect != "" && !slices.ContainsFunc(e.Effects, func(x string) bool { return strings.Contains(x, want.effect) }) {
					t.Errorf("%s/%s: the Uncertain edge lacks the %s effect: %v", v.Name, s.Name, want.effect, e.Effects)
				}
				if want.cont == "" {
					continue
				}
				chk, ok := viewState(v, e.To)
				if !ok {
					t.Errorf("%s/%s: re-check %s not in %s", v.Name, s.Name, e.To, v.Name)
					continue
				}
				var conts, stops []wf.EdgeView
				for _, x := range chk.Edges {
					if x.To == want.cont {
						conts = append(conts, x)
					} else if x.To == want.blockedTo {
						stops = append(stops, x)
					} else {
						t.Errorf("%s/%s: edge %q to %s, want only %s or %s", v.Name, chk.Name, x.Label, x.To, want.cont, want.blockedTo)
					}
				}
				if len(conts) != 1 || len(stops) == 0 {
					t.Errorf("%s/%s: %d continuation and %d blocked edges, want 1 and some", v.Name, chk.Name, len(conts), len(stops))
				}
				if chk.Output != "superauto.uncertainRecheck" && !strings.HasSuffix(chk.Output, "uncertainRecheck") {
					t.Errorf("%s/%s: output %s, want the typed uncertainRecheck (its Cause is the journaled cause)", v.Name, chk.Name, chk.Output)
				}
			}
		})
	}
	for name := range wantUncertain {
		if !seen[name] {
			t.Errorf("%s: ruled but found nowhere: the table is stale", name)
		}
	}
}

// An uncertain suite never reads green (sw-y1sf), at each of the suite
// step's four sites: its Uncertain edge is never the green edge, and goes
// where the site's not-measured path goes.
func TestUncertainSuiteNeverReadsGreen(t *testing.T) {
	t.Parallel()
	for _, site := range []struct {
		state, notMeasured string
	}{
		// The round suite is advisory: only red acts (a fix bead); green and
		// not measured both go on with no effect, so no reader can take an
		// uncertain round for a green one. Its uncertain edge is a not-measured
		// edge.
		{"RoundSuite", "round suite failed to run twice: not measured"},
		// The standalone suite blocks when not measured.
		{"StandaloneSuite", "standalone suite blocked: not measured"},
		// Finish stalls, as red and blocked do.
		{"VerifyTests", "suite blocked: not verified"},
		// The report sweep records an unavailable measurement and reports the
		// run not ready.
		{"ReportSweep", "suite failed to run twice: not measured, report it not ready"},
	} {
		found := false
		for _, d := range append(entryDefs(), Definition()) {
			walkDefs(wf.Inspect(d), func(v wf.DefView) {
				s, ok := viewState(v, site.state)
				if !ok {
					return
				}
				found = true
				u, ok := classEdge(s, "uncertain")
				if !ok {
					t.Errorf("%s/%s: no Uncertain route", v.Name, s.Name)
					return
				}
				if !strings.Contains(u.Label, "uncertain") || strings.Contains(u.Label, "green") {
					t.Errorf("%s/%s: Uncertain edge %q reads as green", v.Name, s.Name, u.Label)
				}
				var nm *wf.EdgeView
				for i, e := range s.Edges {
					if e.Label == site.notMeasured {
						nm = &s.Edges[i]
					}
				}
				if nm == nil {
					t.Errorf("%s/%s: no not-measured edge %q", v.Name, s.Name, site.notMeasured)
					return
				}
				if u.To != nm.To || !slices.Equal(u.Effects, nm.Effects) {
					t.Errorf("%s/%s: Uncertain goes %s %v, not the not-measured path %s %v", v.Name, s.Name, u.To, u.Effects, nm.To, nm.Effects)
				}
			})
		}
		if !found {
			t.Errorf("%s: no such suite site", site.state)
		}
	}
}

// The continue routes (R) rest on a reader that tolerates the missing
// product; each is named and exercised here, so the claim is pinned.
func TestUncertainContinueReadersTolerateMissingProduct(t *testing.T) {
	t.Parallel()
	// ReportStatusSnapshot: the report's inputs read status.json through
	// contextGapsText, which names a missing snapshot a context gap.
	if got := contextGapsText("", errors.New("cat: status.json: No such file")); !strings.HasPrefix(got, "unavailable:") {
		t.Errorf("contextGapsText with no snapshot = %q, want an unavailable gap", got)
	}
	// ScopeUsage: Measured reads the usage file through scopeUsageOf, which
	// records the snapshot unavailable when the file is missing.
	if got := scopeUsageOf(scopeCheckpoint{}, "", errors.New("missing")); got.UsageUnavailable == "" {
		t.Error("scopeUsageOf with no usage file: UsageUnavailable unset")
	}
	// CoveragePre: CoverageBrief observes the precheck script itself, so the
	// command's own result is never read.
	walkDefs(topView(t), func(v wf.DefView) {
		s, ok := viewState(v, "CoverageBrief")
		if !ok {
			return
		}
		if !slices.ContainsFunc(s.Observes, func(o string) bool { return strings.Contains(o, "coverage-precheck") }) {
			t.Errorf("%s/CoverageBrief observes %v, not the coverage-precheck script", v.Name, s.Observes)
		}
	})
}

// runRecheck runs a re-check script and reports its exit and output.
func runRecheck(t *testing.T, stdin string, argv ...string) (int, string) {
	t.Helper()
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		t.Fatal(err)
	}
	return c.ProcessState.ExitCode(), strings.TrimSpace(string(out))
}

// Each re-check (RC) is a typed read with both outcomes: the product there
// continues, and anything else names its cause (sw-y1sf).
func TestUncertainRechecksBothOutcomes(t *testing.T) {
	t.Parallel()
	t.Run("scope grader workspace", func(t *testing.T) {
		root := t.TempDir()
		records := filepath.Join(root, "records")
		key := strings.Repeat("a", 64)
		unit := filepath.Join(root, "scope-grader-units", key)
		if err := os.MkdirAll(records, 0o755); err != nil {
			t.Fatal(err)
		}
		check := func() (int, string) {
			return runRecheck(t, "", "bash", "-c", scopeGradeWorkspaceRecheckScript, "x", records, key)
		}
		if code, out := check(); code == 0 || out != "no workspace directory" {
			t.Errorf("no workspace: exit %d %q", code, out)
		}
		if err := os.MkdirAll(unit, 0o700); err != nil {
			t.Fatal(err)
		}
		if code, out := check(); code != 0 {
			t.Errorf("empty workspace: exit %d %q, want found", code, out)
		}
		if err := os.WriteFile(filepath.Join(unit, "x"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out := check(); code == 0 || out != "workspace is not empty" {
			t.Errorf("used workspace: exit %d %q", code, out)
		}
	})
	t.Run("roast findings", func(t *testing.T) {
		dir := t.TempDir()
		given := "f1\t{}\nf2\t{}\n"
		check := func() (int, string) {
			return runRecheck(t, given, "bash", "-c", roastFindingsRecheckScript, "x", dir)
		}
		for _, f := range []string{"f1.json", "f2.json"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("{}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if code, out := check(); code != 0 {
			t.Errorf("exact set: exit %d %q, want found", code, out)
		}
		if err := os.WriteFile(filepath.Join(dir, "f3.json"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if code, out := check(); code == 0 || out != "unexpected f3.json" {
			t.Errorf("an extra file: exit %d %q", code, out)
		}
		if err := os.Remove(filepath.Join(dir, "f2.json")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "f3.json")); err != nil {
			t.Fatal(err)
		}
		if code, out := check(); code == 0 || out != "missing f2.json" {
			t.Errorf("a missing file: exit %d %q", code, out)
		}
	})
	t.Run("roast report", func(t *testing.T) {
		dir := t.TempDir()
		md, js, vw := filepath.Join(dir, "r.md"), filepath.Join(dir, "r.json"), filepath.Join(dir, "r.view.json")
		payload := "{\"v\":1}\n{\"view\":1}\n# report\nbody\n"
		for f, b := range map[string]string{js: "{\"v\":1}\n", vw: "{\"view\":1}\n", md: "# report\nbody\n"} {
			if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		check := func() (int, string) {
			return runRecheck(t, payload, "bash", "-c", roastReportRecheckScript, "x", md, js, vw)
		}
		if code, out := check(); code != 0 {
			t.Errorf("byte-equal files: exit %d %q, want found", code, out)
		}
		if err := os.WriteFile(md, []byte("# report\nother\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, out := check(); code == 0 || out != "report markdown differs" {
			t.Errorf("a changed markdown: exit %d %q", code, out)
		}
	})
	t.Run("pending collection record", func(t *testing.T) {
		helper := absoluteTestPath(t, "../../skills/super-auto/scripts/collection-records.cjs")
		dir := t.TempDir()
		run := filepath.Join(dir, "run.md")
		write := func(lines string) {
			if err := os.WriteFile(run, []byte("# super-auto run — s\n\nphase: report\napprovals:\n"+lines), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		check := func() (int, string) {
			return runRecheck(t, "", "node", "-e", sweepIntentRecheckScript, run, "inv-1", helper)
		}
		write("")
		if code, out := check(); code == 0 || out != "no collection record for the invocation" {
			t.Errorf("no record: exit %d %q", code, out)
		}
		pending := `- review-collection · {"invocationId":"inv-1","workspace":"` + dir + `","reviewPath":null,"review":"pending","required":[],"settled":false}` + "\n"
		write(pending)
		if code, out := check(); code != 0 {
			t.Errorf("a pending record: exit %d %q, want found", code, out)
		}
		write(pending + `- review-collection · {"invocationId":"inv-1","workspace":"` + dir + `","reviewPath":null,"review":"no work landed","required":[],"settled":true}` + "\n")
		if code, out := check(); code == 0 || out != "the invocation is already settled" {
			t.Errorf("a settled record: exit %d %q", code, out)
		}
	})
}

// recheckOf maps a re-check's read to the typed result: exit 0 is found, any
// other exit carries the script's last line as the cause, and a read that is
// unavailable is a cause too, never found.
func TestRecheckOfTypesTheCause(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		exit int
		out  string
		err  error
		want uncertainRecheck
	}{
		{"found", 0, "", nil, uncertainRecheck{Found: true}},
		{"cause", 1, "noise\nmissing f2.json\n", nil, uncertainRecheck{Cause: "w: missing f2.json"}},
		{"silent", 1, "", nil, uncertainRecheck{Cause: "w: re-check failed"}},
		{"unavailable", 0, "", errors.New("down"), uncertainRecheck{Cause: "w: re-check unavailable: down"}},
	} {
		if got := recheckCause(tc.exit, tc.out, tc.err, "w"); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
