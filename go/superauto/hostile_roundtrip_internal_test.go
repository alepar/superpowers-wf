package superauto

// Round-trip tests of the renderers that write a value into a format with its
// own syntax, against the shared hostile corpus. Each case renders a corpus
// value through the real function and reads it back with the format's real
// parser (exec of a fake argv printer, encoding/csv, encoding/json, filepath
// containment, a Markdown line-structure check). A refusal with an error
// passes; silent corruption or injection fails.

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest/hostile"
)

// hostileExtra are inputs for delimiters this workflow's own line formats use
// that the shared corpus does not carry.
var hostileExtra = []hostile.Input{
	{Name: "middle-dot-delimiter", Value: "left · right"},
	{Name: "pipe-fix-delimiter", Value: "evidence | fix: injected"},
	{Name: "comma-space", Value: "r1 [Blocking] a.go, r2 [Nit] b.go"},
}

func hostileInputs(extra bool) []hostile.Input {
	in := hostile.Corpus()
	if extra {
		in = append(in, hostileExtra...)
	}
	return in
}

// hostileArgvPrinter writes a script that prints each argument NUL-terminated.
func hostileArgvPrinter(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "argv-printer")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nfor a; do printf '%s\\0' \"$a\"; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func hostileSplitNUL(out []byte) []string {
	s := strings.TrimSuffix(string(out), "\x00")
	if s == "" && len(out) == 0 {
		return nil
	}
	return strings.Split(s, "\x00")
}

// hostileRunShell runs src with bash -c; an exec error (a NUL in argv) is a
// refusal and reports ok=false.
func hostileRunShell(t *testing.T, src string, env ...string) (argv []string, stderr string, ok bool) {
	t.Helper()
	cmd := exec.Command("bash", "-c", src)
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, errb.String() + err.Error(), false
	}
	return hostileSplitNUL(out.Bytes()), errb.String(), true
}

func hostileFold(s string) string { return strings.Join(strings.Fields(s), " ") }

// ------------------------------------------------------------------ shell

func TestHostileShellQuote(t *testing.T) {
	t.Parallel()
	printer := hostileArgvPrinter(t)
	for _, in := range hostileInputs(false) {
		t.Run(in.Name, func(t *testing.T) {
			argv, why, ok := hostileRunShell(t, sink.Quote(printer)+" "+sink.Quote(in.Value))
			if !ok {
				if strings.Contains(in.Value, "\x00") {
					return // argv cannot hold NUL: exec refuses
				}
				t.Fatalf("command failed: %s", why)
			}
			if len(argv) != 1 || argv[0] != in.Value {
				t.Fatalf("argv %q, want [%q]", argv, in.Value)
			}
		})
	}
}

func TestHostileRenderPackageCommand(t *testing.T) {
	t.Parallel()
	printer := hostileArgvPrinter(t)
	for _, in := range hostileInputs(false) {
		t.Run(in.Name, func(t *testing.T) {
			brief := "/records/" + in.Value + "/brief.md"
			ops := []string{printer, brief, "base-" + in.Value, "head", "/records/diff.patch", "/assets/import-trees", "/records/import-patched"}
			cmdline, err := renderPackageCommand(shell.Result{Stdout: strings.Join(ops, "\x00") + "\x00"})
			if err != nil {
				return // refused
			}
			src := strings.TrimPrefix(cmdline, "bash ") // run the printer itself, not bash on it
			argv, why, ok := hostileRunShell(t, src)
			if !ok {
				t.Fatalf("rendered %q does not run: %s", cmdline, why)
			}
			want := slices.Concat(reviewExcludeFlags(), []string{"--import-trees", ops[5], "--declared-dir", ops[6], "--import-root", "vendor", "--import-root", "third_party"}, ops[1:5])
			if strings.Join(argv, "\x01") != strings.Join(want, "\x01") {
				t.Fatalf("rendered %q\nargv %q\nwant %q", cmdline, argv, want)
			}
		})
	}
}

// The hand-off script: the seat is data, never shell source.
func TestHostileHandoffSeat(t *testing.T) {
	t.Parallel()
	script, err := filepath.Abs("../../skills/super-auto/scripts/handoff")
	if err != nil {
		t.Fatal(err)
	}
	printer := hostileArgvPrinter(t)
	for _, form := range []string{"{coordinator}", `"$SUPER_COORDINATOR"`} {
		for _, in := range hostileInputs(false) {
			t.Run(form+"/"+in.Name, func(t *testing.T) {
				cmd := exec.Command("bash", script, printer+" "+form, in.Value)
				cmd.Stdin = strings.NewReader("message")
				out, err := cmd.Output()
				if err != nil {
					return // refused (exit 2, or NUL in argv)
				}
				if argv := hostileSplitNUL(out); len(argv) != 1 || argv[0] != in.Value {
					t.Fatalf("argv %q, want [%q]", argv, in.Value)
				}
			})
		}
	}
}

// ------------------------------------------------------------------ bd labels

// The key label must stay one CSV field (bd splits --label as CSV) and must
// name its key ID alone: decoding it gives the key ID back.
func TestHostileKeyLabel(t *testing.T) {
	t.Parallel()
	for _, in := range hostileInputs(false) {
		t.Run(in.Name, func(t *testing.T) {
			keyID := "bd/blocker/task-1/" + in.Value
			label := keptKeyLabel(keyID)
			if strings.HasPrefix(label, "key:sha256-") {
				return
			}
			r := csv.NewReader(strings.NewReader(label))
			r.FieldsPerRecord = -1
			rec, err := r.Read()
			if err != nil || len(rec) != 1 || rec[0] != label {
				t.Fatalf("label %q does not read back as one CSV field: %q %v", label, rec, err)
			}
			// sink.Label percent-encodes every byte it changes, % included.
			if got, err := url.PathUnescape(strings.TrimPrefix(label, "key:")); err != nil || got != keyID {
				t.Fatalf("label %q decodes to %q, not its key ID %q (another key ID shares the label)", label, got, keyID)
			}
		})
	}
}

// keyLabelSH (the scripts' keylabel) agrees with keptKeyLabel.
func TestHostileKeyLabelShell(t *testing.T) {
	t.Parallel()
	for _, in := range hostileInputs(false) {
		t.Run(in.Name, func(t *testing.T) {
			keyID := "bd/blocker/task-1/" + in.Value
			cmd := exec.Command("bash", "-c", keyLabelSH+`keylabel "$1"`, "kl", keyID)
			out, err := cmd.Output()
			if err != nil {
				return // NUL in argv: refused
			}
			if string(out) != keptKeyLabel(keyID) {
				t.Fatalf("shell label %q, Go label %q", out, keptKeyLabel(keyID))
			}
		})
	}
}

// ------------------------------------------------------------------ paths

func TestHostileSlugPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, in := range hostileInputs(false) {
		t.Run(in.Name, func(t *testing.T) {
			s := Slug(in.Value)
			p := filepath.Join(root, s)
			if filepath.Dir(p) != root || s == "." || s == ".." || strings.ContainsAny(s, "/\\\x00") {
				t.Fatalf("Slug(%q) = %q escapes one path component", in.Value, s)
			}
		})
	}
}

// ------------------------------------------------------------------ JSON

// findings.json is written by Ledger.Render and read back by
// scanFindingsLedger in its layout (as report-status reads it); each value
// is decoded as JSON, which carries invalid UTF-8 as U+FFFD.
func TestHostileFindingsLedgerScan(t *testing.T) {
	t.Parallel()
	for _, in := range hostileInputs(false) {
		t.Run(in.Name, func(t *testing.T) {
			v := in.Value
			l := Ledger{Entries: []LedgerEntry{{ID: "F1", Severity: "Blocking", Anchor: v, Text: v, Status: StatusEscalated, Reason: "cause " + v, Parked: true, Keys: []string{v}}}}
			parked, open, seen := scanFindingsLedger(l.Render())
			var r string // v as JSON carries it
			if b, err := json.Marshal(v); err != nil || json.Unmarshal(b, &r) != nil {
				t.Fatal(err)
			}
			want := r + ": " + oneLineText(r) + " (cause " + r + ")"
			if !seen || len(open) != 0 || len(parked) != 1 || parked[0] != want {
				t.Fatalf("scan: parked %q open %q seen %v, want parked [%q]", parked, open, seen, want)
			}
			var back Ledger
			if err := json.Unmarshal([]byte(l.Render()), &back); err != nil || back.Entries[0].Anchor != r {
				t.Fatalf("json round trip: %v, anchor %q want %q", err, back.Entries[0].Anchor, r)
			}
		})
	}
}

// The SessionStart hook builds its JSON by hand (escape_for_json).
func TestHostileSessionStartHookJSON(t *testing.T) {
	t.Parallel()
	hook, err := filepath.Abs("../../hooks/session-start")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(hook)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range hostileInputs(false) {
		t.Run(in.Name, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range []string{"hooks", "skills/using-superpowers"} {
				if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, "hooks/session-start"), src, 0o755); err != nil {
				t.Fatal(err)
			}
			skill := "head " + in.Value + " tail"
			if err := os.WriteFile(filepath.Join(root, "skills/using-superpowers/SKILL.md"), []byte(skill), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", filepath.Join(root, "hooks/session-start"))
			cmd.Env = append(os.Environ(), "CLAUDE_PLUGIN_ROOT="+root, "CURSOR_PLUGIN_ROOT=", "COPILOT_CLI=")
			out, err := cmd.Output()
			if err != nil {
				return // refused
			}
			var got struct {
				HookSpecificOutput struct {
					AdditionalContext string `json:"additionalContext"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("hook output is not JSON: %v\n%q", err, out)
			}
			if got.HookSpecificOutput.AdditionalContext != skill {
				t.Fatalf("additionalContext %q, want %q", got.HookSpecificOutput.AdditionalContext, skill)
			}
		})
	}
}

// ------------------------------------------------------------------ Markdown / line formats

const hostileSentinel = "HOSTILESENTINEL"

// hostileReadMarkdown reads a Markdown field back (hostile.ReadInline). A
// field after other text on its line cannot start a block, so it is read
// behind a letter.
func hostileReadMarkdown(field string, lineStart bool) (string, error) {
	if lineStart {
		return hostile.ReadInline(field)
	}
	s, err := hostile.ReadInline("x" + field)
	return strings.TrimPrefix(s, "x"), err
}

// hostileReadField reads a line-format field back (lineField's %XX escapes).
func hostileReadField(field string, _ bool) (string, error) { return url.PathUnescape(field) }

// hostileLines checks a line-oriented render: rendered with the hostile
// value, the text has the sentinel rendering's lines, and each line holding
// the sentinel keeps the text around it, with what stands in its place
// reading back (read) as want. A table row is read cell by cell
// (hostile.ReadRow). split, when set, is the format's own field reader, and
// the line must keep its field count.
func hostileLines(t *testing.T, render func(v string) string, v, want string, read func(field string, lineStart bool) (string, error), split func(line string) []string) {
	t.Helper()
	sent, got := render(hostileSentinel), render(v)
	sl, gl := strings.Split(sent, "\n"), strings.Split(got, "\n")
	if len(sl) != len(gl) {
		t.Fatalf("line count %d, want %d (a value added or removed lines)\n%s", len(gl), len(sl), got)
	}
	for i := range sl {
		pre, post, found := strings.Cut(sl[i], hostileSentinel)
		if !found {
			if sl[i] != gl[i] {
				t.Fatalf("line %d changed: %q, want %q", i+1, gl[i], sl[i])
			}
			continue
		}
		if strings.HasPrefix(sl[i], "|") {
			sc, err := hostile.ReadRow(sl[i])
			if err != nil {
				t.Fatalf("sentinel row %d: %v", i+1, err)
			}
			gc, err := hostile.ReadRow(gl[i])
			if err != nil {
				t.Fatalf("line %d: %v", i+1, err)
			}
			if len(gc) != len(sc) {
				t.Fatalf("line %d %q: %d table cells, want %d", i+1, gl[i], len(gc), len(sc))
			}
			for j := range sc {
				if w := strings.ReplaceAll(sc[j], hostileSentinel, want); gc[j] != w {
					t.Fatalf("line %d cell %d reads %q, want %q", i+1, j+1, gc[j], w)
				}
			}
			continue
		}
		if !strings.HasPrefix(gl[i], pre) || !strings.HasSuffix(gl[i], post) || len(gl[i]) < len(pre)+len(post) {
			t.Fatalf("line %d is %q, want %q around the value", i+1, gl[i], sl[i])
		}
		field := gl[i][len(pre) : len(gl[i])-len(post)]
		back, err := read(field, strings.TrimLeft(pre, " -#>") == "")
		if err != nil || back != want {
			t.Fatalf("line %d %q: value reads back %q (%v), want %q", i+1, gl[i], back, err, want)
		}
		if split != nil {
			if sf, gf := split(sl[i]), split(gl[i]); len(sf) != len(gf) {
				t.Fatalf("line %d %q: %d fields, want %d (%q)", i+1, gl[i], len(gf), len(sf), gf)
			}
		}
	}
}

func hostileMarkdownCases(t *testing.T, extra bool, cases map[string]func(v string) string, want func(v string) string, split func(string) []string) {
	read := hostileReadMarkdown
	if split != nil {
		read = hostileReadField
	}
	for name, render := range cases {
		t.Run(name, func(t *testing.T) {
			for _, in := range hostileInputs(extra) {
				t.Run(in.Name, func(t *testing.T) {
					hostileLines(t, render, in.Value, want(in.Value), read, split)
				})
			}
		})
	}
}

// hostileMarkdownWant is what a Markdown report line shows for v: its
// whitespace folded to one line (the report's display), and NUL and invalid
// UTF-8 as U+FFFD, as Markdown reads them.
func hostileMarkdownWant(v string) string { return hostile.Readable(hostileFold(v)) }

func hostileReport(in ReportInput) string {
	if in.StatusLine == "" {
		in.StatusLine = "status: clean"
	}
	return renderReport(in)
}

func TestHostileReportMarkdown(t *testing.T) {
	t.Parallel()
	hostileMarkdownCases(t, false, map[string]func(string) string{
		"gate-name": func(v string) string {
			return hostileReport(ReportInput{Gates: []ReportGate{{Name: v, Result: "pass"}}})
		},
		"gate-result": func(v string) string {
			return hostileReport(ReportInput{Gates: []ReportGate{{Name: "suite", Result: v}}})
		},
		"friction":     func(v string) string { return hostileReport(ReportInput{Friction: []string{v}}) },
		"not-verified": func(v string) string { return hostileReport(ReportInput{NotVerified: []string{v}}) },
		"escalation":   func(v string) string { return hostileReport(ReportInput{Escalations: []string{v}}) },
		"commit-subject": func(v string) string {
			return hostileReport(ReportInput{Changes: ChangeFacts{Commits: []ChangeCommit{{SHA: "0123456789", Subject: v}}}})
		},
		"ready-reason": func(v string) string {
			return hostileReport(ReportInput{Review: FinalReview{ReadyReasons: []string{v}}})
		},
		"ledger-anchor": func(v string) string {
			return hostileReport(ReportInput{Ledger: &Ledger{Entries: []LedgerEntry{{ID: "F1", Severity: "Nit", Anchor: v, Text: "t", Status: StatusDeferred, Reason: "out-of-scope: x"}}}})
		},
	}, hostileMarkdownWant, nil)
}

// The suite gate's failure line goes into a table cell (sink.Row escapes it).
func TestHostileSuiteGateCell(t *testing.T) {
	t.Parallel()
	hostileMarkdownCases(t, false, map[string]func(string) string{
		"suite-tail": func(v string) string {
			return hostileReport(ReportInput{Gates: []ReportGate{{Name: "suite", Result: suiteGateResult("fail", wf.RunResult{Stdout: "x\n" + v})}}})
		},
	}, func(v string) string {
		// lastOutputLine keeps the last non-empty line, trimmed.
		ls := strings.Split(v, "\n")
		last := "x"
		for i := len(ls) - 1; i >= 0; i-- {
			if l := strings.TrimSpace(ls[i]); l != "" {
				last = l
				break
			}
		}
		return hostileMarkdownWant(last)
	}, nil)
}

func TestHostileRoastReportMarkdown(t *testing.T) {
	t.Parallel()
	h := RoastReportHeader{Mode: "code", Iteration: "1"}
	f := func(loc, claim, ev string) RoastReportResult {
		return RoastReportResult{Verdict: "Blocking", Confirmed: []ReportFinding{{Severity: "Blocking", Location: loc, Claim: claim, Evidence: ev}}}
	}
	hostileMarkdownCases(t, false, map[string]func(string) string{
		"location": func(v string) string { return renderRoastReport(f(v, "c", "e"), h) },
		"claim":    func(v string) string { return renderRoastReport(f("a.go:1", v, "e"), h) },
		"evidence": func(v string) string { return renderRoastReport(f("a.go:1", "c", v), h) },
		"rejected": func(v string) string {
			r := f("a.go:1", "c", "e")
			r.Rejected = []string{v}
			return renderRoastReport(r, h)
		},
		"qualifier": func(v string) string {
			r := f("a.go:1", "c", "e")
			r.Qualifiers = []string{v}
			return renderRoastReport(r, h)
		},
	}, hostileMarkdownWant, nil)
}

func TestHostileFinalReviewMarkdown(t *testing.T) {
	t.Parallel()
	hostileMarkdownCases(t, false, map[string]func(string) string{
		"check-name": func(v string) string {
			return renderFinalReview(FinalReview{Ready: true, Checks: []ReviewCheck{{Name: v, Result: "pass"}}})
		},
		"title": func(v string) string {
			return renderFinalReview(FinalReview{Ready: true, Findings: []ReviewFinding{{Severity: "Nit", Path: repoPath("a.go"), Title: v, Detail: "d"}}})
		},
		"detail": func(v string) string {
			return renderFinalReview(FinalReview{Ready: true, Findings: []ReviewFinding{{Severity: "Nit", Path: repoPath("a.go"), Title: "t", Detail: v}}})
		},
	}, hostileMarkdownWant, nil)
}

// coverage-divergence reads a finding line as `<TYPE> · <subject> · ...`
// (awk -F ' · '); the apply agent reads `| fix: ` after the evidence.
func hostileCoverageFields(line string) []string {
	head, fix, _ := strings.Cut(line, " | fix: ")
	return append(strings.Split(head, " · "), fix)
}

func TestHostileCoverageFindingLine(t *testing.T) {
	t.Parallel()
	hostileMarkdownCases(t, true, map[string]func(string) string{
		"label": func(v string) string {
			return renderCoverageFindingLines([]CoverageFinding{{Type: "GAP", Label: v, Evidence: "e", ProposedFix: "f"}})
		},
		"evidence": func(v string) string {
			return renderCoverageFindingLines([]CoverageFinding{{Type: "GAP", Label: "l", Evidence: v, ProposedFix: "f"}})
		},
		"fix": func(v string) string {
			return renderCoverageFindingLines([]CoverageFinding{{Type: "GAP", Label: "l", Evidence: "e", ProposedFix: v}})
		},
	}, hostileFold, hostileCoverageFields)
	// lineField folds whitespace (a field is one line) and percent-encodes
	// the delimiters; the field reads back folded.
}

// The step-back record: `- <id>: <member>, <member> | rule: <rule>` and
// `receipt: <requirement> · <identity> · <evidence>`.
func hostileStepBackFields(line string) []string {
	if rest, ok := strings.CutPrefix(line, "receipt: "); ok {
		return strings.Split(rest, " · ")
	}
	if rest, ok := strings.CutPrefix(line, "- "); ok {
		id, rest, _ := strings.Cut(rest, ": ")
		members, rule, _ := strings.Cut(rest, " | rule: ")
		return append(append([]string{id}, strings.Split(members, ", ")...), rule)
	}
	return []string{line}
}

func TestHostileStepBackRecord(t *testing.T) {
	t.Parallel()
	// A member is a round item ID (sw-nnj7), so no text reaches the record
	// through it; the cluster id, rule and receipt fields still carry text.
	sb := func(rule, identity string) string {
		return renderStepBack(StepBackResult{Decision: "local", Summary: "s", Pattern: "p",
			Clusters: []StepBackCluster{{ID: "C1", Members: []RoundItemID{rid("r1.1")}, Rule: rule}},
			Receipts: []StepBackReceipt{{Requirement: "R1", Identity: identity, Evidence: "e"}}})
	}
	hostileMarkdownCases(t, true, map[string]func(string) string{
		"rule":     func(v string) string { return sb(v, "id") },
		"identity": func(v string) string { return sb("rule", v) },
	}, hostileFold, hostileStepBackFields)
}
