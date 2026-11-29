package superauto

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// A finding the ledger exit parked (a spent fix budget, a finding parked at a
// gate) is unfinished: report-status counts it and prints not ready, so
// Readiness must too, one reason per parked Blocking or Should-fix finding.
// An unreadable ledger is not a clean one. A run with none is unchanged.
func TestReadinessCountsParkedFindings(t *testing.T) {
	t.Parallel()
	green := SuiteGreen{Pass: true, After: "t", Current: "t"}
	clean := ComputeReadiness(ReadinessSources{Suite: green, NoCollection: true})
	if !clean.Ready || len(clean.ReadyReasons) != 0 {
		t.Fatalf("no ledger: %+v", clean)
	}
	blocking := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	should := roastIn("§ Naming", "the name misleads", "Should-fix")
	open := roastIn("§ Open", "still being fixed", "Blocking")
	// As the ledger exit leaves a spent fix budget: escalated, then parked.
	l := EscalateSpent(NewLedger().Merge(SourceDesignRoast, 3, []Finding{blocking, should}), OwnerDesign, 3)
	for _, f := range []Finding{blocking, should} {
		kept, err := KeepEntry(mustEntry(t, l, f.ID), true)
		if err != nil {
			t.Fatal(err)
		}
		l = l.Update(kept)
	}
	l = l.Merge(SourceDesignRoast, 4, []Finding{open})
	// A live open Blocking or Should-fix entry is outstanding too, as
	// report-status counts it ("N findings open"); a Consider one is not.
	minor := NewLedger().Merge(SourceDesignRoast, 1, []Finding{roastIn("§ Style", "a nicer name exists", "Consider")})
	if none := ComputeReadiness(ReadinessSources{Suite: green, NoCollection: true, Findings: minor.Render()}); !none.Ready {
		t.Fatalf("a ledger with no severe live finding made the run not ready: %v", none.ReadyReasons)
	}
	onlyOpen := ComputeReadiness(ReadinessSources{Suite: green, NoCollection: true, Findings: NewLedger().Merge(SourceDesignRoast, 1, []Finding{open}).Render()})
	if onlyOpen.Ready || !slices.Equal(onlyOpen.ReadyReasons, []string{"finding open: § open: still being fixed"}) {
		t.Fatalf("open finding: ready %v, reasons %q", onlyOpen.Ready, onlyOpen.ReadyReasons)
	}
	got := ComputeReadiness(ReadinessSources{Suite: green, NoCollection: true, Findings: l.Render()})
	want := "finding parked: § rollback: the rollback path is undefined (fix budget spent (round 3))"
	if got.Ready || !slices.Contains(got.ReadyReasons, want) {
		t.Fatalf("ready %v, reasons %q, want %q", got.Ready, got.ReadyReasons, want)
	}
	if len(got.ReadyReasons) != 3 || !slices.Contains(got.ReadyReasons, "finding parked: § naming: the name misleads (fix budget spent (round 3))") ||
		!slices.Contains(got.ReadyReasons, "finding open: § open: still being fixed") {
		t.Errorf("reasons %q, want one per parked finding and one for the open one", got.ReadyReasons)
	}
	for name, s := range map[string]ReadinessSources{
		"malformed":   {Suite: green, NoCollection: true, Findings: "{not json"},
		"read failed": {Suite: green, NoCollection: true, FindingsUnreadable: "the findings ledger read exited 2: permission denied"},
	} {
		r := ComputeReadiness(s)
		if r.Ready || len(r.ReadyReasons) != 1 || !strings.HasPrefix(r.ReadyReasons[0], "findings ledger unreadable: ") {
			t.Errorf("%s: ready %v, reasons %q", name, r.Ready, r.ReadyReasons)
		}
	}
}

// The status line, the outcome and report.md's Verdict agree. Over a ledger
// with one parked design finding the real report-status prints not ready, a
// super-auto run ends partial, and the Verdict says "Not ready." and lists
// the finding; the same for one live open finding: never "Ready to land" beside "not ready". With no parked
// finding the same run reads ready throughout.
func TestVerdictAgreesWithStatusAndOutcomeOverAParkedFinding(t *testing.T) {
	needBash(t)
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := EscalateSpent(NewLedger().Merge(SourceDesignRoast, 3, []Finding{f}), OwnerDesign, 3)
	kept, err := KeepEntry(mustEntry(t, l, f.ID), true)
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(kept)
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, ledger, status, reason string
		outcome                      wf.Outcome
		ready                        bool
	}{
		{"parked", l.Render(), "status: not ready: 1 findings parked", "- finding parked: § rollback: the rollback path is undefined (fix budget spent (round 3))", wf.Partial, false},
		{"open", NewLedger().Merge(SourceDesignRoast, 3, []Finding{f}).Render(), "status: not ready: 1 findings open", "- finding open: § rollback: the rollback path is undefined", wf.Partial, false},
		{"whitespace only", " \n\n", "status: not ready: findings.json unreadable", "- findings ledger unreadable: the findings ledger file is blank", wf.Partial, false},
		{"no entries array", `{"version":2}`, "status: not ready: findings.json unreadable", "- findings ledger unreadable: ", wf.Partial, false},
		{"none", "", "status: clean", "", wf.Success, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := reportStatusOver(t, string(clean), tc.ledger)
			if status != tc.status {
				t.Fatalf("report-status printed %q, want %q", status, tc.status)
			}
			r := newTopRun(t)
			wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "findings", "/records/"+FindingsPath)), shell.Result{Stdout: tc.ledger})
			if tc.ledger != "" {
				findingsLedgerRead = "present\n" + tc.ledger
				defer func() { findingsLedgerRead = "absent\n" }()
			}
			wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1", "--predecessor", "").In(topWT)),
				shell.Result{Stdout: status + "\n"})
			tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
			if tr.Terminal() != "Done" {
				t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
			}
			if got := runEndedOutcome(t, tr); got != tc.outcome {
				t.Errorf("run_ended outcome = %s, want %s", got, tc.outcome)
			}
			report := appliedReport(t, r.world)
			verdict := report[strings.Index(report, "## Verdict"):]
			if end := strings.Index(verdict[2:], "\n## "); end >= 0 {
				verdict = verdict[:end+2]
			}
			// The handback carries the status line and the outcome, not the reasons.
			if hb := deliveredHandback(t, r.world); !strings.Contains(hb, status) || strings.Contains(hb, "outcome: partial") == tc.ready {
				t.Errorf("handback.md does not agree with %q and outcome %s:\n%s", status, tc.outcome, hb)
			}
			if tc.ready {
				if !strings.Contains(verdict, "Ready to land.") {
					t.Errorf("a run with no parked finding is no longer ready:\n%s", verdict)
				}
				return
			}
			if !strings.Contains(verdict, "Not ready.") || strings.Contains(verdict, "Ready to land") ||
				!strings.Contains(verdict, tc.reason) {
				t.Errorf("the Verdict does not agree with %q and the partial outcome:\n%s", status, verdict)
			}
		})
	}
}

// reportStatusOver is the real report-status's status line over a run.md and
// a findings ledger ("" for none).
func reportStatusOver(t *testing.T, runMD, ledger string) string {
	t.Helper()
	var write func(path string)
	if ledger != "" {
		write = ledgerText(t, ledger)
	}
	return reportStatusIn(t, ledgerDir(t, runMD, write))
}

func ledgerText(t *testing.T, body string) func(string) {
	return func(path string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// ledgerDir is a run directory holding runMD and the findings ledger write
// leaves at its path (nil: none).
func ledgerDir(t *testing.T, runMD string, write func(path string)) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RunMDPath), []byte(runMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if write != nil {
		write(filepath.Join(dir, FindingsPath))
	}
	return dir
}

func reportStatusIn(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("bash", "../../skills/super-auto/scripts/report-status", filepath.Join(dir, RunMDPath), "--tip", "3f9c2e1").Output()
	if err != nil {
		t.Fatalf("report-status: %v", err)
	}
	return strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
}

// readinessIn is the Go readiness over the findings ledger in dir, read by
// the real findingsReadScript as the readiness sites read it.
func readinessIn(t *testing.T, dir string) FinalReview {
	t.Helper()
	cmd := exec.Command("bash", "-c", findingsReadScript, "findings-ledger", filepath.Join(dir, FindingsPath))
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	res := shell.Result{}
	if err := cmd.Run(); err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		res.Exit = exit.ExitCode()
	}
	res.Stdout, res.Stderr = stdout.String(), stderr.String()
	text, bad := findingsSource(res, nil)
	return ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "t", Current: "t"}, NoCollection: true, Findings: text, FindingsUnreadable: bad})
}

// The Go readiness and the real report-status read the same findings ledger
// with the same rule, so they agree on ready versus not ready, and on how
// many findings each counts parked and open: the two cannot drift silently.
func TestReadinessAndReportStatusAgreeOverTheFindingsLedger(t *testing.T) {
	t.Parallel()
	needBash(t)
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	park := func(l Ledger, fs ...Finding) Ledger {
		l = EscalateSpent(l, OwnerDesign, 3)
		for _, f := range fs {
			kept, err := KeepEntry(mustEntry(t, l, f.ID), true)
			if err != nil {
				t.Fatal(err)
			}
			l = l.Update(kept)
		}
		return l
	}
	a := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	b := roastIn("§ Naming", "the name misleads", "Should-fix")
	c := roastIn("§ Style", "a nicer name exists", "Consider")
	parked := park(NewLedger().Merge(SourceDesignRoast, 3, []Finding{a}), a)
	// A documented limitation: a Should-fix tried through its schedule and not
	// landed, parked with the limitation reason and its verified fix bead. It
	// is listed, never outstanding.
	limit := func(l Ledger, f Finding) Ledger {
		e := mustEntry(t, park(l, f), f.ID)
		e.Reason, e.Limited = LimitationCause(2, e.Reason), []string{"F9"}
		return park(l, f).Update(e)
	}
	limitation := limit(NewLedger().Merge(SourceDesignRoast, 3, []Finding{b}), b)
	mixed := limit(NewLedger().Merge(SourceDesignRoast, 3, []Finding{a, b}), b)
	mixed = park(mixed, a)
	text := func(body string) func(string) { return ledgerText(t, body) }
	openA := NewLedger().Merge(SourceDesignRoast, 1, []Finding{a}).Render()
	for _, want := range []string{`"status": "open"`, `"severity": "Blocking"`, "      \"severity\": \"Blocking\",\n", `"version": 2`, `      "keys"`, "\n  ]"} {
		if !strings.Contains(openA, want) {
			t.Fatalf("the rendered ledger lacks %q; the shapes below are built from it:\n%s", want, openA)
		}
	}
	unreadable := "status: not ready: findings.json unreadable"
	for _, tc := range []struct {
		name   string
		write  func(path string)
		status string
	}{
		{"none", nil, "status: clean"},
		{"blank file", text(""), unreadable},
		{"whitespace only", text(" \n\n"), unreadable},
		{"no permission", func(path string) {
			if os.Getuid() == 0 {
				t.Skip("root reads a mode-000 file")
			}
			text(parked.Render())(path)
			if err := os.Chmod(path, 0); err != nil {
				t.Fatal(err)
			}
		}, unreadable},
		{"empty ledger", text(NewLedger().Render()), "status: clean"},
		{"minor open only", text(NewLedger().Merge(SourceDesignRoast, 1, []Finding{c}).Render()), "status: clean"},
		{"open only", text(NewLedger().Merge(SourceDesignRoast, 1, []Finding{a, b, c}).Render()), "status: not ready: 2 findings open"},
		{"parked only", text(parked.Render()), "status: not ready: 1 findings parked"},
		{"both", text(parked.Merge(SourceDesignRoast, 4, []Finding{b}).Render()), "status: not ready: 1 findings parked, 1 findings open"},
		{"limitation only", text(limitation.Render()), "status: clean"},
		{"limitation and a parked finding", text(mixed.Render()), "status: not ready: 1 findings parked"},
		// Every shape below is held to the real script's answer, whatever a JSON
		// parser would make of it: the script reads the ledger as Ledger.Render
		// lays it out, line by line.
		{"empty object", text(`{}`), unreadable},
		{"version only", text(`{"version":2}`), unreadable},
		{"entries null, compact", text(`{"entries":null}`), unreadable},
		{"entries an object", text(`{"entries":{}}`), unreadable},
		{"entries a string", text(`{"entries":"x"}`), unreadable},
		{"entries empty, compact", text(`{"entries":[]}`), unreadable},
		{"top-level array", text(`[]`), unreadable},
		{"null", text(`null`), unreadable},
		{"an entry with no fields, compact", text(`{"entries":[{}]}`), unreadable},
		{"a valid ledger, compact", text(compact(t, parked.Render())), unreadable},
		{"truncated before entries", text("{\n  \"version\": 2,\n"), unreadable},
		{"entries null, rendered", text("{\n  \"version\": 2,\n  \"entries\": null\n}\n"), "status: clean"},
		{"an entry with no fields, rendered", text("{\n  \"version\": 2,\n  \"entries\": [\n    {\n    }\n  ]\n}\n"), "status: clean"},
		{"unknown status", text(strings.Replace(openA, `"status": "open"`, `"status": "weird"`, 1)), "status: clean"},
		{"unknown severity", text(strings.Replace(openA, `"severity": "Blocking"`, `"severity": "Huge"`, 1)), "status: clean"},
		{"missing severity", text(strings.Replace(openA, "      \"severity\": \"Blocking\",\n", "", 1)), "status: clean"},
		{"wrong version", text(strings.Replace(openA, `"version": 2`, `"version": 7`, 1)), "status: not ready: 1 findings open"},
		{"trailing garbage", text(openA + "garbage!!"), "status: not ready: 1 findings open"},
		{"a UTF-8 BOM", text("\xef\xbb\xbf" + openA), "status: not ready: 1 findings open"},
		{"truncated inside an entry", text(openA[:strings.Index(openA, `      "keys"`)]), "status: clean"},
		{"truncated after an entry", text(openA[:strings.Index(openA, "\n  ]")]), "status: not ready: 1 findings open"},
		{"unreadable", text("{not json"), "status: not ready: findings.json unreadable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := ledgerDir(t, string(clean), tc.write)
			status := reportStatusIn(t, dir)
			if status != tc.status {
				t.Fatalf("report-status printed %q, want %q", status, tc.status)
			}
			r := readinessIn(t, dir)
			if r.Ready != (status == "status: clean") {
				t.Fatalf("readiness ready=%v %q beside %q", r.Ready, r.ReadyReasons, status)
			}
			count := func(prefix string) int {
				n := 0
				for _, reason := range r.ReadyReasons {
					if strings.HasPrefix(reason, prefix) {
						n++
					}
				}
				return n
			}
			for prefix, item := range map[string]string{"finding parked: ": " findings parked", "finding open: ": " findings open"} {
				want := ""
				if n := count(prefix); n > 0 {
					want = strconv.Itoa(n) + item
				}
				if (want != "") != strings.Contains(status, item) || !strings.Contains(status, want) {
					t.Errorf("readiness counts %q, the status line is %q: %q", want, status, r.ReadyReasons)
				}
			}
			if (count("findings ledger unreadable: ") > 0) != strings.Contains(status, "findings.json unreadable") {
				t.Errorf("unreadable: readiness %q beside %q", r.ReadyReasons, status)
			}
		})
	}
}

// compact is JSON text without its layout.
func compact(t *testing.T, text string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(text)); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
