package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// r4-sonnet (vision's rule): a Nit or FYI fix bead that cannot land is closed
// as "dropped: nit" and listed in the report; it is never parked and never
// counts as a parked task. r1s-5j5.31, "fix-code-2: [Nit]
// internal/crawl/render_test.go:204-219", blocked after its Triage repair
// and was parked: the run ended partial. Plan work tasks and Should-fix or
// Blocking fixes keep their path.
func TestNitOnlyFixBeadIsDroppedNotParked(t *testing.T) {
	t.Parallel()
	// fix is a fix bead the run filed: its creation key label and the Covers
	// lines the filing wrote from its work items.
	fix := func(id, title string, covers ...string) treeRow {
		return treeRow{ID: id, Title: title, Status: "open", Type: "task", Covers: covers,
			Labels: []string{"sp:E1", keptKeyLabel(issueKeyID("sp:E1", title))}}
	}
	plain := func(id, title string, deps ...string) treeRow {
		return treeRow{ID: id, Title: title, Status: "open", Type: "task", Deps: deps}
	}
	entryLinked := fix("linked", "fix-code-5: [Nit] e.go:5", "[Nit] e.go:5")
	entryLinked.Entry = "0123456789ab"
	behind := fix("behind", "fix-code-4: [a7] [Nit] a.go:1", "[Nit] a.go:1")
	behind.Deps = []string{"h"}
	round := codeRoundOut{Round: roundPartial, Completed: []string{"done"}, Escalated: []string{"nit", "fyi", "sf", "work", "notours", "linked", "mixed"}}
	tree := []treeRow{
		{ID: "done", Status: "closed", Type: "task"},
		fix("nit", "fix-code-2: [Nit] internal/crawl/render_test.go:204-219", "[Nit] internal/crawl/render_test.go:204-219"),
		fix("fyi", "fix-code-3: [FYI] go.mod:1", "[FYI] go.mod:1"),
		fix("sf", "fix-code-2: [Should-fix] internal/crawl/render.go:12", "[Should-fix] internal/crawl/render.go:12"),
		plain("work", "tcell adapter"),
		{ID: "notours", Title: "fix-code-2: [Nit] plan task", Status: "open", Type: "task", Covers: []string{"[Nit] plan task"}, Labels: []string{"sp:E1"}}, // Nit-looking, but not the run's: no creation key
		fix("mixed", "fix-code-6: [Nit] m.go:1", "[Nit] m.go:1", "[Should-fix] m.go:2"),                                                                     // a cluster with a severe member
		{ID: "h", Status: "in_progress", Assignee: "someone", Type: "task"},
		behind, // stranded behind a held one
	}
	p := planParkingWith("E1", round, tree, nil, nil)
	var parked, dropped []string
	for _, it := range p.Items {
		parked = append(parked, it.ID)
	}
	for _, it := range p.Dropped {
		dropped = append(dropped, it.ID)
		if it.Key == "" {
			t.Errorf("%s dropped with no key label to revalidate", it.ID)
		}
	}
	slices.Sort(parked)
	slices.Sort(dropped)
	if !slices.Equal(dropped, []string{"behind", "fyi", "nit"}) {
		t.Errorf("dropped %v, want [behind fyi nit]", dropped)
	}
	if !slices.Equal(parked, []string{"mixed", "notours", "sf", "work"}) {
		t.Errorf("parked %v, want [mixed notours sf work] (no run identity or a severe member keeps the normal path)", parked)
	}
	// An entry-linked Nit-titled fix bead is severe work: its normal path
	// (closed unlanded, back to the fix loop), never a drop.
	p = planParkingWith("E1", codeRoundOut{Round: roundPartial, Completed: []string{"done"}, Escalated: []string{"linked"}}, []treeRow{{ID: "done", Status: "closed", Type: "task"}, entryLinked}, nil, nil)
	if len(p.Dropped) != 0 || len(p.Unlanded) != 1 || p.Unlanded[0].ID != "linked" {
		t.Errorf("entry-linked bead: dropped %v, unlanded %v; want it unlanded, never dropped", p.Dropped, p.Unlanded)
	}
}

// A dropped Nit is listed (the report's and the handback's open issues, at
// Nit) and is no readiness reason.
func TestDroppedNitIsListedNotANotReadyReason(t *testing.T) {
	t.Parallel()
	real := ParkedEntry{ID: "r1s-5j5.31", Title: "fix-code-2: [Nit] internal/crawl/render_test.go:204-219",
		Kind: ParkNitDropped, Step: "ParkTasks", Reason: "its Nit or FYI fix could not land", Parked: false, Prior: "open"}
	conflict := ParkedEntry{ID: "r1s-5j5.32", Title: "fix-code-3: [Nit] a.go:1", Kind: ParkNitDropConflict, Step: "ParkTasks",
		Reason: "its Nit or FYI fix could not land", Parked: false, NotParked: "changed meanwhile: open/0/alice", Prior: "open"}
	raw, _ := json.MarshalIndent([]ParkedEntry{real, conflict}, "", "  ")
	r := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "t", Current: "t"}, NoCollection: true, Parked: string(raw)})
	if !r.Ready {
		t.Errorf("a dropped Nit or a drop conflict is a readiness reason: %q", r.ReadyReasons)
	}
	var listed []string
	for _, f := range r.Findings {
		if f.Severity == "Nit" && strings.Contains(f.Title, "dropped: nit") {
			listed = append(listed, f.Path)
		}
	}
	if !slices.Equal(listed, []string{"r1s-5j5.31"}) {
		t.Errorf("listed drops %v, want only the real one [r1s-5j5.31] (a guard conflict is no drop)", listed)
	}
}

// Nit drop parity (round 2): the Go readiness and the real report-status read
// parked.json's drop rows alike: a real drop and a drop conflict are neither
// parked tasks; a parked Should-fix fix beside them still is.
func TestReadinessAndReportStatusAgreeOverNitDrops(t *testing.T) {
	t.Parallel()
	needBash(t)
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	drop := ParkedEntry{ID: "d1", Title: "fix-code-2: [Nit] a.go:1", Kind: ParkNitDropped, Step: "ParkTasks", Reason: "r", Parked: false, Prior: "open"}
	conflict := ParkedEntry{ID: "d2", Title: "fix-code-3: [Nit] b.go:2", Kind: ParkNitDropConflict, Step: "ParkTasks", Reason: "r", Parked: false, NotParked: "changed meanwhile: open/0/alice", Prior: "open"}
	severe := ParkedEntry{ID: "p1", Title: "fix-code-4: [Should-fix] c.go:3", Kind: ParkTaskBlocked, Step: "ParkTasks", Reason: "r", Parked: true, Prior: "open"}
	for _, tc := range []struct {
		name  string
		rows  []ParkedEntry
		ready bool
	}{
		{"a real drop", []ParkedEntry{drop}, true},
		{"a drop conflict", []ParkedEntry{conflict}, true},
		{"both", []ParkedEntry{drop, conflict}, true},
		{"beside a parked Should-fix fix", []ParkedEntry{drop, conflict, severe}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := ledgerDir(t, string(clean), nil)
			raw, _ := json.MarshalIndent(tc.rows, "", "  ")
			if err := os.WriteFile(filepath.Join(dir, ParkedPath), append(raw, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			status := reportStatusIn(t, dir)
			r := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "t", Current: "t"}, NoCollection: true, Parked: string(raw)})
			if (status == "status: clean") != tc.ready || r.Ready != tc.ready {
				t.Errorf("report-status %q, readiness ready=%v %q; want ready=%v", status, r.Ready, r.ReadyReasons, tc.ready)
			}
		})
	}
}

// parkScript on a real bd: a dropped Nit fix bead ends closed, with a
// parked.json record of kind nit-dropped that says not parked.
func TestParkScriptDropsANitFixBeadOnARealBd(t *testing.T) {
	t.Parallel()
	r := newRealBd(t)
	epic := r.create("E", "", "", "")
	title := "fix-code-2: [Nit] internal/crawl/render_test.go:204-219"
	key := keptKeyLabel(issueKeyID("sp:"+epic, title))
	id := r.create(title, epic, "sp:"+epic+","+key, "a Nit fix\nCovers: [Nit] internal/crawl/render_test.go:204-219")
	rec := filepath.Join(r.dir, "records", ParkedPath)
	cmd := exec.Command("bash", "-c", parkScript, "park", id, ParkNitDropped, "ParkTasks", "true", rec, "sp:parked:t1", key, epic)
	cmd.Dir = r.dir
	cmd.Stdin = strings.NewReader("its Nit or FYI fix could not land")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("park script: %v: %s", err, out)
	}
	var row []struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal([]byte(r.run("bd", "show", id, "--json")), &row)
	if len(row) == 0 || row[0].Status != "closed" {
		t.Errorf("bead %s status %+v, want closed", id, row)
	}
	raw, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	var es []ParkedEntry
	if err := json.Unmarshal(raw, &es); err != nil || len(es) != 1 || es[0].Kind != ParkNitDropped || es[0].Parked {
		t.Errorf("parked.json %s, want one nit-dropped record, not parked", raw)
	}
}

// Vision's rule (2): in a run's last fix rounds (the schedule's finishing
// rounds, after its N cycles) Nit and FYI findings get no fix bead, only a
// report line: the scope sends them to the punch list.
func TestNitsAreReportOnlyInTheLastFixRounds(t *testing.T) {
	t.Parallel()
	out := ComputeScope(5, []string{"[Blocking] a.go:1", "[Should-fix] b.go:2", "[Nit] c.go:3", "[FYI] d.go:4", "[FYI] e.go:5"}, ScopeFilterResult{}, nil).NitsReportOnly(func(k string) bool { return k == "[FYI] e.go:5" })
	for _, r := range out.Rows {
		// e.go:5 is a severe entry's key: it stays in scope.
		nit := (strings.HasPrefix(r.Key, "[Nit]") || strings.HasPrefix(r.Key, "[FYI]")) && r.Key != "[FYI] e.go:5"
		if nit && (r.Disposition != "punch-list" || !strings.Contains(r.Reason, "report only")) {
			t.Errorf("%s: %s (%s), want punch-list, report only", r.Key, r.Disposition, r.Reason)
		}
		if !nit && r.Disposition != "in-scope" {
			t.Errorf("%s: %s, want in-scope", r.Key, r.Disposition)
		}
	}
	for _, c := range []struct {
		depth FixDepth
		round int
		last  bool
	}{
		{FixDepth{Cycles: 1}, 1, false}, {FixDepth{Cycles: 1}, 3, false}, {FixDepth{Cycles: 1}, 4, true}, {FixDepth{Cycles: 1}, 5, true},
		{FixDepth{Cycles: 0}, 1, true}, {FixDepth{Cycles: 2}, 6, false}, {FixDepth{Cycles: 2}, 7, true},
	} {
		if got := c.depth.Finishing(c.round); got != c.last {
			t.Errorf("depth %d, fix round %d: finishing %v, want %v", c.depth.Cycles, c.round, got, c.last)
		}
	}
}

// (2) through the real scope step: at quick depth every fix round is a
// finishing one, so round 1's Nit row goes to the punch list (report only)
// and its Should-fix row stays in scope.
func TestScopeStepSendsNitsToThePunchListInTheLastFixRounds(t *testing.T) {
	t.Parallel()
	sf, nit := roastFinding("Should-fix", "s.go:1"), roastFinding("Nit", "n.go:2")
	ledger := NewLedger().Render()
	r := newTopRun(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	r.setRoast("/records/demo-roast-pr-1.md", roastResult("Blocking", nil, sf, nit))
	wftest.Set(r.world, shell.Observe(shell.Run("cat", rec(strings.NewReplacer("{mode}", "pr", "{round}", "1").Replace(PunchListPath)))), shell.Result{})
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(), roastRound(NotConverged, 1, "/records/demo-roast-pr-1.md"),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
	var out topScopeOut
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalAccepted && j.State == "ScopeFilter" {
			var acc struct {
				Output topScopeOut `json:"Output"`
			}
			_ = json.Unmarshal(j.Data, &acc)
			out = acc.Output
		}
	}
	got := map[string]string{}
	for _, row := range out.Out.Rows {
		got[row.Key] = row.Disposition
	}
	if got["[Nit] n.go:2"] != "punch-list" || got["[Should-fix] s.go:1"] != "in-scope" {
		t.Errorf("scope rows %v, want the Nit on the punch list and the Should-fix in scope", got)
	}
}

// parkScript revalidates a drop on a real bd before closing: a bead without
// the run's key label, one with an entry line, one with a severe Covers line,
// and one a person claimed are not closed; each is a drop conflict.
func TestParkScriptRevalidatesANitDropOnARealBd(t *testing.T) {
	t.Parallel()
	r := newRealBd(t)
	epic := r.create("E", "", "", "")
	title := "fix-code-2: [Nit] a.go:1"
	key := keptKeyLabel(issueKeyID("sp:"+epic, title))
	for _, tc := range []struct {
		name, labels, desc, assignee string
	}{
		{"no key label", "sp:" + epic, "fix\nCovers: [Nit] a.go:1", ""},
		{"an entry line", "sp:" + epic + "," + key, "fix\nCovers: [Nit] a.go:1\nentry: 0123456789ab seq: 3", ""},
		{"a severe member", "sp:" + epic + "," + key, "fix\nCovers: [Nit] a.go:1\nCovers: [Should-fix] a.go:2", ""},
		{"claimed", "sp:" + epic + "," + key, "fix\nCovers: [Nit] a.go:1", "alice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := r.create(title, epic, tc.labels, tc.desc)
			if tc.assignee != "" {
				r.run("bd", "update", id, "--assignee", tc.assignee)
			}
			rec := filepath.Join(t.TempDir(), ParkedPath)
			cmd := exec.Command("bash", "-c", parkScript, "park", id, ParkNitDropped, "ParkTasks", "true", rec, "sp:parked:t1", key, epic)
			cmd.Dir = r.dir
			cmd.Stdin = strings.NewReader("its Nit or FYI fix could not land")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("park script: %v: %s", err, out)
			}
			var row []struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal([]byte(r.run("bd", "show", id, "--json")), &row)
			if len(row) == 0 || row[0].Status != "open" {
				t.Errorf("bead %s %+v, want left open", id, row)
			}
			raw, _ := os.ReadFile(rec)
			var es []ParkedEntry
			if err := json.Unmarshal(raw, &es); err != nil || len(es) != 1 || es[0].Kind != ParkNitDropConflict || es[0].NotParked == "" {
				t.Errorf("parked.json %s, want one nit-drop-conflict record with its cause", raw)
			}
		})
	}
}

// Nit item final round: exact ownership. Bead tl-gkd.1 was filed under
// tl-gkd, carries sp:tl-gkd and sp:tl-7sr, and holds only tl-gkd's creation
// key. Planning for tl-7sr derives the one permitted key from tl-7sr and the
// title: the bead holds no such key, so it is never dropped.
func TestNitDropNeedsTheActiveEpicsOwnKey(t *testing.T) {
	t.Parallel()
	title := "fix-code-2: [Nit] a.go:1"
	foreign := treeRow{ID: "tl-gkd.1", Title: title, Status: "open", Type: "task", Covers: []string{"[Nit] a.go:1"},
		Labels: []string{"sp:tl-gkd", "sp:tl-7sr", keptKeyLabel(issueKeyID("sp:tl-gkd", title))}}
	own := treeRow{ID: "tl-7sr.4", Title: title, Status: "open", Type: "task", Covers: []string{"[Nit] a.go:1"},
		Labels: []string{"sp:tl-7sr", keptKeyLabel(issueKeyID("sp:tl-7sr", title))}}
	round := codeRoundOut{Round: roundPartial, Completed: []string{"done"}, Escalated: []string{"tl-gkd.1", "tl-7sr.4"}}
	p := planParkingWith("tl-7sr", round, []treeRow{{ID: "done", Status: "closed", Type: "task"}, foreign, own}, nil, nil)
	var dropped []string
	for _, it := range p.Dropped {
		dropped = append(dropped, it.ID)
		if it.Key != keptKeyLabel(issueKeyID("sp:tl-7sr", title)) {
			t.Errorf("%s dropped with key %q, want the active epic's", it.ID, it.Key)
		}
	}
	if !slices.Equal(dropped, []string{"tl-7sr.4"}) {
		t.Errorf("dropped %v, want only the active epic's own bead [tl-7sr.4]", dropped)
	}
	if p.Epic != "tl-7sr" {
		t.Errorf("plan epic %q, want tl-7sr (the drop revalidates against it)", p.Epic)
	}
}

// parkScript revalidates ownership on a real bd: a bead filed under another
// epic (its parent) carrying the active epic's run label too is left open,
// whichever key it is handed.
func TestParkScriptKeepsAnotherEpicsBeadOnARealBd(t *testing.T) {
	t.Parallel()
	r := newRealBd(t)
	gkd, sr := r.create("E-gkd", "", "", ""), r.create("E-7sr", "", "", "")
	title := "fix-code-2: [Nit] a.go:1"
	keyGkd := keptKeyLabel(issueKeyID("sp:"+gkd, title))
	id := r.create(title, gkd, "sp:"+gkd+",sp:"+sr+","+keyGkd, "fix\nCovers: [Nit] a.go:1")
	for _, key := range []string{keyGkd, keptKeyLabel(issueKeyID("sp:"+sr, title))} {
		rec := filepath.Join(t.TempDir(), ParkedPath)
		cmd := exec.Command("bash", "-c", parkScript, "park", id, ParkNitDropped, "ParkTasks", "true", rec, "sp:parked:t1", key, sr)
		cmd.Dir = r.dir
		cmd.Stdin = strings.NewReader("its Nit or FYI fix could not land")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("park script: %v: %s", err, out)
		}
		var row []struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal([]byte(r.run("bd", "show", id, "--json")), &row)
		if len(row) == 0 || row[0].Status != "open" {
			t.Fatalf("another epic's bead %s %+v closed with key %q", id, row, key)
		}
		raw, _ := os.ReadFile(rec)
		if !strings.Contains(string(raw), ParkNitDropConflict) {
			t.Errorf("parked.json %s, want a nit-drop-conflict", raw)
		}
	}
}

func TestParkScriptDropsBlockedNitWithoutChangingBlockers(t *testing.T) {
	t.Parallel()
	r := newRealBd(t)
	epic := r.create("E", "", "", "")
	const title = "fix-code-2: [Nit] internal/termio/keys.go:19-55 (readKeys keyEsc state, lines 36-53); internal/termio/session_test.go:293"
	key := keptKeyLabel(issueKeyID("sp:"+epic, title))
	for _, tc := range []struct {
		name                              string
		foreign, shared, assigned, nested bool
		ambiguous, wrongIdentity          bool
	}{
		{name: "r5-sonnet"},
		{name: "also held by a third party", foreign: true},
		{name: "blocker shared with another task", shared: true},
		{name: "blocker assigned to a person", assigned: true},
		{name: "run blocker itself blocked", nested: true},
		{name: "two blockers with the same identity", ambiguous: true},
		{name: "key matches but the blocker description differs", wrongIdentity: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &realBd{t, r.dir}
			id := r.create(title, epic, "sp:"+epic+","+key, "Covers: "+strings.TrimPrefix(title, "fix-code-2: "))
			blockKeyID := strings.NewReplacer("{id}", id, "{run}", "reenter-2").Replace(blockerKeyID())
			desc := "Blocked task: " + id + "\n\nReview attempts spent."
			if tc.wrongIdentity {
				desc = "This belongs to someone else."
			}
			labels := "blocker," + keptKeyLabel(blockKeyID)
			blocker := r.create("blocker: "+id, "", labels, desc)
			r.run("bd", "dep", "add", id, blocker)
			prereqs := []string{blocker}
			if tc.foreign {
				foreign := r.create("external prerequisite", "", "", "")
				r.run("bd", "dep", "add", id, foreign)
				prereqs = append(prereqs, foreign)
			}
			if tc.nested {
				foreign := r.create("external prerequisite", "", "", "")
				r.run("bd", "dep", "add", blocker, foreign)
				prereqs = append(prereqs, foreign)
			}
			if tc.shared {
				sibling := r.create("other task", epic, "", "")
				r.run("bd", "dep", "add", sibling, blocker)
			}
			if tc.assigned {
				r.run("bd", "update", blocker, "--assignee", "alice")
			}
			if tc.ambiguous {
				duplicate := r.create("blocker: "+id, "", labels, desc)
				r.run("bd", "dep", "add", id, duplicate)
				prereqs = append(prereqs, duplicate)
			}
			rec := filepath.Join(t.TempDir(), ParkedPath)
			args := []string{"park", id, ParkNitDropped, "ParkTasks", "true", rec, "sp:parked:t1", key, epic, blockKeyID}
			r.script("the Nit could not land", parkScript, args...)
			// A replay preserves the drop record and leaves all blockers alone.
			r.script("the Nit could not land", parkScript, args...)
			assertNitDropState(t, r, id, "deferred", ParkNitDropped, rec)
			for _, bead := range prereqs {
				shown := r.run("bd", "show", bead, "--json")
				if strings.Contains(shown, `"status": "closed"`) {
					t.Errorf("blocker %s was closed: %s", bead, shown)
				}
			}
		})
	}
}

// Run a real tracker edit immediately before the old blocker write or the
// new guarded defer. The shim only places the edit inside the race window.
func TestParkScriptBlockedNitInterleavings(t *testing.T) {
	t.Parallel()
	r := newRealBd(t)
	epic := r.create("E", "", "", "")
	realBdPath, _ := exec.LookPath("bd")
	for _, tc := range []struct {
		name, edit, wantStatus, wantKind string
	}{
		{"changed blocker identity", `"$NIT_REAL_BD" update "$NIT_BLOCKER" --title unrelated --remove-label blocker`, "deferred", ParkNitDropped},
		{"claimed Nit", `"$NIT_REAL_BD" update "$NIT_TASK" --assignee alice`, "open", ParkNitDropConflict},
		{"new dependent", `"$NIT_REAL_BD" dep add "$NIT_SIBLING" "$NIT_BLOCKER"`, "deferred", ParkNitDropped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &realBd{t, r.dir}
			title := "fix-code-2: [Nit] keys.go:41"
			key := keptKeyLabel(issueKeyID("sp:"+epic, title))
			id := r.create(title, epic, "sp:"+epic+","+key, "Covers: [Nit] keys.go:41")
			blockKeyID := strings.NewReplacer("{id}", id, "{run}", "reenter-2").Replace(blockerKeyID())
			blocker := r.create("blocker: "+id, "", "blocker,"+keptKeyLabel(blockKeyID), "Blocked task: "+id)
			sibling := r.create("other task", epic, "", "")
			r.run("bd", "dep", "add", id, blocker)

			shim := t.TempDir()
			rec := filepath.Join(t.TempDir(), ParkedPath)
			marker := filepath.Join(shim, "edit-applied")
			script := `#!/usr/bin/env bash
if [ "$1" = update ] && { [ "$2" = "$NIT_BLOCKER" ] || { [ "$2" = "$NIT_TASK" ] && [ "$4" = deferred ]; }; }; then
  ` + tc.edit + ` >/dev/null || exit 1
  touch "$NIT_MARKER" || exit 1
fi
exec "$NIT_REAL_BD" "$@"
`
			if err := os.WriteFile(filepath.Join(shim, "bd"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", parkScript, "park", id, ParkNitDropped, "ParkTasks", "true", rec, "sp:parked:t1", key, epic, blockKeyID)
			cmd.Dir = r.dir
			cmd.Stdin = strings.NewReader("the Nit could not land")
			cmd.Env = append(os.Environ(), "PATH="+shim+":"+os.Getenv("PATH"), "NIT_REAL_BD="+realBdPath,
				"NIT_BLOCKER="+blocker, "NIT_TASK="+id, "NIT_SIBLING="+sibling, "NIT_MARKER="+marker)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("park script: %v: %s", err, out)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("concurrent edit was not applied: %v", err)
			}
			assertNitDropState(t, r, id, tc.wantStatus, tc.wantKind, rec)
			shown := r.run("bd", "show", blocker, "--json")
			if !strings.Contains(shown, `"status": "open"`) {
				t.Errorf("blocker no longer open: %s", shown)
			}
			if tc.name == "new dependent" {
				ready := r.run("bd", "ready", "--json")
				if strings.Contains(ready, sibling) {
					t.Errorf("sibling %s is now ready: %s", sibling, ready)
				}
			}
		})
	}
}

func assertNitDropState(t *testing.T, r *realBd, id, wantStatus, wantKind, rec string) {
	t.Helper()
	var rows []struct {
		Status string `json:"status"`
		Notes  string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(r.run("bd", "show", id, "--json")), &rows); err != nil || len(rows) != 1 || rows[0].Status != wantStatus {
		t.Errorf("bead %s: got %+v (%v), want %s", id, rows, err, wantStatus)
	} else if wantKind == ParkNitDropped && strings.Count(rows[0].Notes, "dropped: nit") != 1 {
		t.Errorf("bead %s: want one drop note, got %q", id, rows[0].Notes)
	}
	raw, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	var entries []ParkedEntry
	if err := json.Unmarshal(raw, &entries); err != nil || len(entries) != 1 || entries[0].Kind != wantKind || entries[0].Parked || (entries[0].NotParked != "") != (wantKind == ParkNitDropConflict) {
		t.Errorf("parked.json %s: want %s", raw, wantKind)
	}
}

func TestFinalizeDroppedNitsOnRealBd(t *testing.T) {
	t.Parallel()
	r := newRealBd(t)
	for _, tc := range []struct {
		name, otherStatus         string
		blocked, wrongKey, legacy bool
	}{
		{name: "only dropped Nit"},
		{name: "filed under the legacy key label", legacy: true},
		{name: "Nit still blocked", blocked: true},
		{name: "ordinary open child", otherStatus: "open"},
		{name: "ordinary deferred child", otherStatus: "deferred"},
		{name: "record without creation key", wrongKey: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &realBd{t, r.dir}
			epic := r.create("E", "", "", "")
			r.run("bd", "update", epic, "--type", "epic")
			title := "fix-code-2: [Nit] a.go:1"
			labels := "sp:" + epic
			switch {
			case tc.legacy:
				// Filed before sink.Label: the key holds a %, stamped raw.
				title = "fix-code-2: [Nit] 100% a.go:1"
				legacy, ok := keptLegacyKeyLabel(issueKeyID("sp:"+epic, title))
				if !ok {
					t.Fatal("no legacy label to consult")
				}
				labels += "," + legacy
			case !tc.wrongKey:
				labels += "," + keptKeyLabel(issueKeyID("sp:"+epic, title))
			}
			id := r.create(title, epic, labels, "Covers: [Nit] a.go:1")
			r.run("bd", "update", id, "--status", "deferred")
			drop := ParkedEntry{ID: id, Title: title, Kind: ParkNitDropped, Prior: "open"}
			raw, err := json.Marshal([]ParkedEntry{drop})
			if err != nil {
				t.Fatal(err)
			}
			rec := filepath.Join(t.TempDir(), ParkedPath)
			if err := os.WriteFile(rec, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.otherStatus != "" {
				other := r.create("unrelated work", epic, "", "")
				r.run("bd", "update", other, "--status", tc.otherStatus)
			}
			var blocker string
			if tc.blocked {
				blocker = r.create("external blocker", "", "", "")
				r.run("bd", "dep", "add", id, blocker)
			}
			why := strings.TrimSpace(r.script("", finalizeDroppedNitsScript, "finalize-dropped-nits", epic, rec))
			if tc.blocked && !strings.Contains(why, "dropped Nit "+id+" is still blocked by "+blocker) {
				t.Errorf("root open reason: %q", why)
			}
			if tc.blocked && !strings.Contains(r.run("bd", "show", blocker, "--json"), `"status": "open"`) {
				t.Errorf("blocker %s changed", blocker)
			}
			closeEpic := exec.Command("bd", "close", epic, "--reason", "ready and accepted")
			closeEpic.Dir = r.dir
			out, err := closeEpic.CombinedOutput()
			canClose := !tc.blocked && !tc.wrongKey && tc.otherStatus == ""
			if (err == nil) != canClose {
				t.Errorf("plain root close: %v: %s, want success=%v", err, out, canClose)
			}
			want := "deferred"
			if canClose {
				want = "closed"
			}
			if got := r.run("bd", "show", id, "--json"); !strings.Contains(got, `"status": "`+want+`"`) {
				t.Errorf("Nit %s status: %s, want %s", id, got, want)
			}
		})
	}
}
