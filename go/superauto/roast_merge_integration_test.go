package superauto

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// roundConfirming scripts one roast round whose first scout reports f and the
// deduper ranks it Blocking; the panel confirms it 2-of-3 at Blocking. The
// second scout's finding is a Nit that reaches no judge.
func roundConfirming(f RoastScoutFinding) []wftest.Step {
	return append([]wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{f}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfB}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Blocking", 1, 0), group("Nit", 2, 1))),
	}, append(panelStepsAt("Blocking", true, false, true), wftest.SubmitAt("RoastReporter", okReport))...)
}

// spw-1b4.19, the seam of the shared roast round exit: a design-roast, an
// amend-roast and a code-roast round each confirming a Blocking leave three
// entries of their own Source, one merged event per round; a second round of
// the same roast confirming the same finding adds an event to its entry, not
// an entry. Each roast is one definition run on the same records ledger.
func TestRoastRoundExitSeamAcrossTheThreeRoasts(t *testing.T) {
	design := RoastScoutFinding{Claim: "the goal omits rollback", Location: "spec.md:3", Category: "x", Evidence: "e"}
	amend := RoastScoutFinding{Claim: "the amend drops the cache", Location: "spec.md:9", Category: "x", Evidence: "e"}
	code := RoastScoutFinding{Claim: "the handle leaks", Location: "go/x.go:7", Category: "x", Evidence: "e"}
	amendIn := designInput(2)
	amendIn.Source = SourceAmendRoast
	runs := []struct {
		in      RoastInput
		roster  string
		finding RoastScoutFinding
	}{
		{designInput(1), "premortem", design},
		{designInput(2), "premortem", design}, // the same roast, the same finding, a second round
		{amendIn, "premortem", amend},
		{prInput(1), "correctness", code},
	}
	ledger := ""
	for _, run := range runs {
		r := newRoastRun(t, run.in, []string{run.roster}, readyOK, false)
		if ledger != "" { // the run's ledger so far, in this run's records root
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(ledger), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		r.run(roundConfirming(run.finding)...)
		ledger = readRoundLedger(t).Render()
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		src    Source
		rounds int
	}{
		RoastID(design.Location, design.Claim): {SourceDesignRoast, 2},
		RoastID(amend.Location, amend.Claim):   {SourceAmendRoast, 1},
		RoastID(code.Location, code.Claim):     {SourceCodeRoast, 1},
	}
	if len(l.Entries) != len(want) {
		t.Fatalf("entries %+v, want three", l.Entries)
	}
	for id, w := range want {
		e := mustEntry(t, l, id)
		merged := 0
		for _, ev := range e.History {
			if ev.Event == EventMerged {
				merged++
			}
		}
		if e.Source != w.src || merged != w.rounds || e.Severity != "Blocking" {
			t.Errorf("entry %s: source %s, %d merged events, severity %s; want %s, %d, Blocking", id, e.Source, merged, e.Severity, w.src, w.rounds)
		}
	}
	if len(l.Rounds) != 4 {
		t.Errorf("round marks %+v, want one per round", l.Rounds)
	}
}

func TestRoastDedupeReusesParkedLedgerIDAcrossRounds(t *testing.T) {
	const anchor = "tests/windows_console_integration.rs:29"
	const prior = "The Windows console integration tests share the invoking console’s input queue and can interfere with each other."
	const reworded = "The tests consume and inject records into the caller’s shared console input buffer."
	const distinct = "Console tests leave the output mode changed after a panic."

	initial := RoastFindingInput(anchor, prior, "Should-fix")
	unrelated := RoastFindingInput("tests/other.rs:29", "A stale handle is reused.", "Should-fix")
	neighbor := RoastFindingInput("tests/windows_console_integration.rs:8", "The integration tests leak a handle.", "Should-fix")
	shared := RoastFindingInput("console/input.rs:11; tests/windows_console_integration.rs:22", "The input timeout uses the system clock.", "Should-fix")
	resolved := RoastFindingInput(anchor, "A console mode lookup ignores errors.", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{initial, unrelated, neighbor, shared, resolved})
	asRecorded(l, &initial, &unrelated, &neighbor, &shared, &resolved)
	parked, err := Escalate(mustEntry(t, l, initial.ID), SpentCause(1))
	if err != nil {
		t.Fatal(err)
	}
	parked, err = KeepEntry(parked, true)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := applyEntry(mustEntry(t, l, resolved.ID))
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(parked).Update(applied)

	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sFind(anchor, reworded), sFind(anchor, distinct)}}),
		wftest.SubmitAt("RoastDedupe", map[string]any{"groups": []any{
			map[string]any{"ids": []int{0}, "suggestedSeverity": "Should-fix", "rank": 1, "ledgerId": initial.ID},
			group("Should-fix", 2, 1),
		}}),
	}
	steps = append(steps, panelStepsAt("Blocking", true, true, true)[:2]...)
	steps = append(steps, panelSteps(true, true, true)[:2]...)
	tr := r.run(append(steps,
		wftest.SubmitAt("RoastIdentityJudge", RoastIdentityVote{SameDefect: "yes"}),
		wftest.SubmitAt("RoastReporter", okReport),
	)...)

	dedupe := issued(t, tr, "RoastDedupe")
	if len(dedupe) != 1 {
		t.Fatalf("%d dedupe instructions, want one", len(dedupe))
	}
	mustContain(t, "dedupe prompt", dedupe[0].Prompt, initial.ID, prior, neighbor.ID, neighbor.Text, shared.ID, shared.Text, reworded, distinct)
	for _, id := range []string{unrelated.ID, resolved.ID} {
		if strings.Contains(dedupe[0].Prompt, id) {
			t.Errorf("dedupe got out-of-scope candidate %s", id)
		}
	}
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) != 4 {
		t.Fatalf("%d seat instructions, want two normal panels", len(seats))
	}
	for _, seat := range seats {
		if strings.Contains(seat.Prompt, initial.ID) || strings.Contains(seat.Prompt, prior) {
			t.Errorf("the blind judge received ledger context: %s", seat.Prompt)
		}
	}

	identity := issued(t, tr, "RoastIdentityJudge")
	if len(identity) != 1 {
		t.Fatalf("%d identity instructions, want one for the proposed match", len(identity))
	}
	mustContain(t, "identity prompt", identity[0].Prompt, prior, reworded)

	out := readRoundLedger(t)
	if _, ok := out.Entry(RoastID(anchor, reworded)); ok {
		t.Error("the reworded finding created a second ledger entry")
	}
	e := mustEntry(t, out, initial.ID)
	if e.Status != StatusEscalated || !e.Parked || e.Text != prior || e.Severity != "Blocking" {
		t.Errorf("parked entry %+v, want original identity and the panel's raised severity", e)
	}
	if last := e.History[len(e.History)-1]; last.Round != 2 || last.Event != EventMerged {
		t.Errorf("last event %+v, want a merge in round 2", last)
	}
	other := mustEntry(t, out, RoastID(anchor, distinct))
	if other.Text != distinct || other.Status != StatusOpen || other.Severity != "Should-fix" {
		t.Errorf("distinct entry %+v, want a separate open Should-fix at the same location", other)
	}
}

func TestRoastDedupeRefusesInvalidLedgerReferences(t *testing.T) {
	const anchor = "console.rs:29"
	candidate := RoastFindingInput(anchor, "the console input buffer is shared", "Should-fix")
	otherFile := RoastFindingInput("file.rs:29", "the file handle is shared", "Should-fix")
	for _, tc := range []struct {
		name string
		ids  []any
	}{
		{"outside candidates", []any{otherFile.ID}},
		{"wrong shape", []any{7}},
		{"blank", []any{""}},
		{"same entry twice", []any{candidate.ID, candidate.ID}},
		{"implicit reference collides", []any{candidate.ID, nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{candidate, otherFile})
			asRecorded(l, &candidate, &otherFile)
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
				t.Fatal(err)
			}
			var groups []any
			for i, id := range tc.ids {
				g := map[string]any{"ids": []int{i}, "suggestedSeverity": "Should-fix", "rank": i + 1}
				if id != nil {
					g["ledgerId"] = id
				}
				groups = append(groups, g)
			}
			tr := r.run(
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sFind(anchor, "reworded claim"), sFind(anchor, candidate.Text)}}),
				wftest.SubmitAt("RoastDedupe", map[string]any{"groups": groups}),
			)
			wftest.AssertClass(t, tr, "RoastDedupe", wf.Refused)
		})
	}
}

func TestRoastDedupeKeepsPriorEntryWhenUnjudgedNitCitesIt(t *testing.T) {
	const anchor = "console.rs:29"
	const reworded = "The console diagnostic capitalizes its first word inconsistently."
	candidate := RoastFindingInput(anchor, "The console input buffer is shared.", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{candidate})
	asRecorded(l, &candidate)
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	g := group("Nit", 1, 0)
	g.LedgerID = &candidate.ID
	tr := r.run(
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sFind(anchor, reworded)}}),
		wftest.SubmitAt("RoastDedupe", groupOf(g)),
		wftest.SubmitAt("RoastReporter", okReport),
	)
	if seats := issued(t, tr, "RoastSeatJudge"); len(seats) != 0 {
		t.Errorf("%d judge seats, want the ordinary unjudged Nit route", len(seats))
	}
	out := readRoundLedger(t)
	e := mustEntry(t, out, candidate.ID)
	if e.Status != StatusOpen || len(e.History) != 1 {
		t.Errorf("original entry %+v, want it to remain open with its history intact", e)
	}
	if len(out.Rounds) != 2 || !slices.Equal(out.Rounds[1].Unjudged, []string{RoastID(anchor, reworded)}) {
		t.Errorf("round marks %+v, want only the new Nit marked unjudged in round 2", out.Rounds)
	}
}

func TestRoastDedupeKeepsDistinctFindingWhenItCitesParkedEntry(t *testing.T) {
	const anchor = "console.rs:29"
	const claim = "The helper closes the caller-owned console handle."
	candidate := RoastFindingInput(anchor, "The Windows console input queue is shared with the caller.", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{candidate})
	asRecorded(l, &candidate)
	parked, err := Escalate(mustEntry(t, l, candidate.ID), SpentCause(1))
	if err != nil {
		t.Fatal(err)
	}
	parked, err = KeepEntry(parked, true)
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(parked)
	testJudge := wf.NewAgent[RoastIdentityJudge, RoastIdentityVote](wf.New("test-identity"))
	for _, tc := range []struct {
		name string
		vote wftest.Step
	}{
		{"no", wftest.SubmitAt("RoastIdentityJudge", RoastIdentityVote{SameDefect: "no"})},
		{"uncertain", wftest.SubmitAt("RoastIdentityJudge", RoastIdentityVote{SameDefect: "uncertain"})},
		{"unavailable", wftest.Fail(testJudge, wf.FailTransient, "identity judge unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
				t.Fatal(err)
			}
			g := group("Blocking", 1, 0)
			g.LedgerID = &candidate.ID
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sFind(anchor, claim)}}),
				wftest.SubmitAt("RoastDedupe", groupOf(g)),
			}
			steps = append(steps, panelStepsAt("Blocking", true, true, true)[:2]...)
			tr := r.run(append(steps,
				tc.vote,
				wftest.SubmitAt("RoastReporter", okReport),
			)...)
			identity := issued(t, tr, "RoastIdentityJudge")
			if len(identity) != 1 {
				t.Fatalf("%d identity instructions, want one", len(identity))
			}
			mustContain(t, "identity prompt", identity[0].Prompt, candidate.Text, claim)

			out := readRoundLedger(t)
			e := mustEntry(t, out, candidate.ID)
			if !e.Parked || e.Severity != "Should-fix" || len(e.History) != len(parked.History) {
				t.Errorf("parked entry %+v, want original severity and history", e)
			}
			newEntry := mustEntry(t, out, RoastID(anchor, claim))
			if newEntry.Text != claim || newEntry.Status != StatusOpen || newEntry.Severity != "Blocking" {
				t.Errorf("new entry %+v, want open Blocking under its own ID", newEntry)
			}
		})
	}
}

func TestRoastDedupeProposalCannotHideFindingOutsideDesignDelta(t *testing.T) {
	t.Parallel()
	location := "Beta, para 2; docs/spec.md:8"
	prior := RoastFindingInput(location, "the old known issue", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{prior})
	asRecorded(l, &prior)
	raw := []RoastRawFinding{{RoastScoutFinding: sFind(location, "new issue")}}
	if candidates := roastDedupeCandidates(raw, l); len(candidates) != 1 || candidates[0].ID != prior.ID {
		t.Fatalf("shortlist %+v, want the cited entry", candidates)
	}
	f := RoastFinding{Location: location, Claim: "new issue", LedgerID: prior.ID, SuggestedSeverity: "Should-fix"}
	kept, dropped := judgeFilter([]RoastFinding{f}, l, filterSpec, []string{"Alpha"})
	if len(kept) != 1 || dropped != 0 {
		t.Fatalf("kept %v, dropped %d: the proposed match hid a new finding outside the delta", kept, dropped)
	}
}

func TestRoastDedupeProposalWithUnverifiedOrNitPanelKeepsPriorEntry(t *testing.T) {
	const anchor = "console.rs:29"
	const claim = "The caller-owned handle is closed by the helper."
	prior := RoastFindingInput(anchor, "The console input queue is shared.", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{prior})
	asRecorded(l, &prior)
	unverified := seatStep(RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "need access to console"})
	for _, tc := range []struct {
		name     string
		panel    []wftest.Step
		unjudged []string
	}{
		{"unverified", []wftest.Step{unverified, unverified, unverified}, []string{RoastID(anchor, claim)}},
		{"confirmed Nit", panelStepsAt("Nit", true, true, true)[:2], nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
				t.Fatal(err)
			}
			g := group("Should-fix", 1, 0)
			g.LedgerID = &prior.ID
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sFind(anchor, claim)}}),
				wftest.SubmitAt("RoastDedupe", groupOf(g)),
			}
			steps = append(steps, tc.panel...)
			tr := r.run(append(steps, wftest.SubmitAt("RoastReporter", okReport))...)
			if identities := issued(t, tr, "RoastIdentityJudge"); len(identities) != 0 {
				t.Fatalf("%d identity checks, want none", len(identities))
			}
			out := readRoundLedger(t)
			entry := mustEntry(t, out, prior.ID)
			if entry.Status != StatusOpen || len(entry.History) != 1 {
				t.Errorf("prior entry changed: %+v", entry)
			}
			if len(out.Rounds) != 2 || !slices.Equal(out.Rounds[1].Unjudged, tc.unjudged) {
				t.Errorf("round marks %+v, want round 2 unjudged IDs %v", out.Rounds, tc.unjudged)
			}
		})
	}
}

func TestRoastDedupeProposalOnOverflowUsesOwnID(t *testing.T) {
	const anchor = "console.rs:29"
	const claim = "The retry path abandons pending input records."
	prior := RoastFindingInput(anchor, "The console input queue is shared.", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{prior})
	asRecorded(l, &prior)
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	r.params = map[string]string{JudgeCapParam: "1"}
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	overflow := group("Should-fix", 2, 1)
	overflow.LedgerID = &prior.ID
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA, sFind(anchor, claim)}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Blocking", 1, 0), overflow)),
	}
	steps = append(steps, panelSteps(false, false, false)[:2]...)
	tr := r.run(append(steps, wftest.SubmitAt("RoastReporter", okReport))...)
	if identities := issued(t, tr, "RoastIdentityJudge"); len(identities) != 0 {
		t.Fatalf("%d identity checks, want none", len(identities))
	}
	out := readRoundLedger(t)
	if e := mustEntry(t, out, prior.ID); e.Status != StatusOpen || len(e.History) != 1 {
		t.Errorf("prior entry changed: %+v", e)
	}
	if e := mustEntry(t, out, RoastID(anchor, claim)); e.Status != StatusOpen || e.Severity != "Should-fix" {
		t.Errorf("overflow entry %+v, want separate open Should-fix", e)
	}
}

func TestRoastDedupeUnjudgedExactMatchStillUsesOwnID(t *testing.T) {
	t.Parallel()
	location, claim := "console.rs:29", "The console input queue is shared."
	id := RoastID(location, claim)
	f := RoastFinding{Location: location, Claim: claim, LedgerID: id, SuggestedSeverity: "Nit"}
	ids := nitReports([]RoastFinding{f})
	if len(ids) != 1 || ids[0] == id {
		t.Fatalf("downgrade IDs %v include prior entry %s without identity confirmation", ids, id)
	}
}

func TestRoastPostVoteIDsKeepCaseSensitiveDefectsSeparate(t *testing.T) {
	const anchor = "config.go:29"
	const upper = "API_KEY is logged"
	const lower = "api_key is logged"
	const reworded = "The logger prints the uppercase API_KEY value."
	prior := RoastFindingInput(anchor, upper, "Should-fix")
	unrelated := RoastFindingInput(anchor, "The logger prints the wrong timestamp.", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{prior, unrelated})
	asRecorded(l, &prior, &unrelated)
	for _, tc := range []struct {
		name         string
		proposals    []string
		claims       []string
		votes        []string
		severity     string
		keepsPriorID bool
	}{
		{"yes first", []string{prior.ID, unrelated.ID}, []string{reworded, lower}, []string{"yes", "no"}, "Should-fix", true},
		{"yes last", []string{unrelated.ID, prior.ID}, []string{lower, reworded}, []string{"no", "yes"}, "Should-fix", true},
		{"older unapproved entry", []string{unrelated.ID}, []string{lower}, []string{"no"}, "Should-fix", false},
		{"unjudged proposal", []string{unrelated.ID}, []string{lower}, nil, "Nit", false},
		{"implicit same-line keys", []string{"", ""}, []string{upper, lower}, nil, "Should-fix", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
				t.Fatal(err)
			}
			var findings []RoastScoutFinding
			var groups []RoastDedupeGroup
			for i, claim := range tc.claims {
				findings = append(findings, sFind(anchor, claim))
				g := group(tc.severity, i+1, i)
				if tc.proposals[i] != "" {
					g.LedgerID = &tc.proposals[i]
				}
				groups = append(groups, g)
			}
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: findings}),
				wftest.SubmitAt("RoastDedupe", groupOf(groups...)),
			}
			if tc.severity == "Should-fix" {
				for range tc.claims {
					steps = append(steps, panelSteps(true, true, true)[:2]...)
				}
			}
			for _, vote := range tc.votes {
				steps = append(steps, wftest.SubmitAt("RoastIdentityJudge", RoastIdentityVote{SameDefect: RoastIdentityAnswer(vote)}))
			}
			r.run(append(steps, wftest.SubmitAt("RoastReporter", okReport))...)
			out := readRoundLedger(t)
			wantHistory := 1
			if tc.keepsPriorID {
				wantHistory++
			}
			entry := mustEntry(t, out, prior.ID)
			if len(entry.History) != wantHistory || entry.Status != StatusOpen || entry.Text != upper {
				t.Errorf("original entry %+v, want %d history events and original case-sensitive claim", entry, wantHistory)
			}
			if tc.severity == "Should-fix" {
				i := slices.IndexFunc(out.Entries, func(e LedgerEntry) bool { return e.Text == lower })
				if i < 0 || out.Entries[i].ID == prior.ID || out.Entries[i].ID == unrelated.ID {
					t.Errorf("entries %+v, want the lowercase-key finding under its own ID", out.Entries)
				}
				return
			}
			unjudged := out.Rounds[len(out.Rounds)-1].Unjudged
			if len(unjudged) != 1 || unjudged[0] == prior.ID || unjudged[0] == unrelated.ID {
				t.Errorf("unjudged IDs %v refer to an unrelated prior entry", unjudged)
			}
		})
	}
}

func TestRoastJudgeFilterDoesNotApplyKnownStatusThroughProposalCollision(t *testing.T) {
	t.Parallel()
	const anchor = "Beta, config.go:29"
	prior := RoastFindingInput(anchor, "API_KEY is logged", "Should-fix")
	candidate := RoastFindingInput(anchor, "The logger prints the wrong timestamp.", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{prior, candidate})
	asRecorded(l, &prior, &candidate)
	known, err := deferEntry(mustEntry(t, l, prior.ID))
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(known)
	f := RoastFinding{Location: anchor, Claim: "api_key is logged", SuggestedSeverity: "Should-fix"}
	if kept, dropped := judgeFilter([]RoastFinding{f}, l, filterSpec, []string{"Alpha"}); len(kept) != 0 || dropped != 1 {
		t.Fatal("the uncited natural hash should retain its legacy known-entry behavior")
	}
	f.LedgerID = candidate.ID
	if kept, dropped := judgeFilter([]RoastFinding{f}, l, filterSpec, []string{"Alpha"}); len(kept) != 1 || dropped != 0 {
		t.Fatalf("kept %v, dropped %d: known status hid a group with an unresolved proposal", kept, dropped)
	}
}
