package superauto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func rowOf(o ScopeOut, key string) ScopeRow {
	for _, r := range o.Rows {
		if r.Key == key {
			return r
		}
	}
	return ScopeRow{}
}

// A Blocking key is in-scope whatever the filter says; a key with no filter
// entry is in-scope (unrouted); otherwise the filter's disposition stands.
func TestComputeScopeRules(t *testing.T) {
	t.Parallel()
	keys := []string{"[Blocking] a.go:1", "[Should-fix] b.go:2", "[Nit] c.go:3", "[Nit] d.go:4"}
	filter := []scopeDisposition{
		{Key: "[Blocking] a.go:1", Disposition: "punch-list", Reason: "the filter disagrees"},
		{Key: "[Should-fix] b.go:2", Disposition: "in-scope", Reason: "goal-named path"},
		{Key: "[Nit] c.go:3", Disposition: "punch-list", Reason: "style"},
	}
	out := ComputeScope(2, keys, filter, nil)
	want := map[string][2]string{
		"[Blocking] a.go:1":   {"in-scope", "Blocking, always in-scope"},
		"[Should-fix] b.go:2": {"in-scope", "goal-named path"},
		"[Nit] c.go:3":        {"punch-list", "style"},
		"[Nit] d.go:4":        {"in-scope", "unrouted by filter — defaulted in-scope"},
	}
	for k, w := range want {
		if r := rowOf(out, k); r.Disposition != w[0] || r.Reason != w[1] {
			t.Errorf("%s = %q %q, want %q %q", k, r.Disposition, r.Reason, w[0], w[1])
		}
	}
	if out.InScope() != 3 || out.PunchListed() != 1 {
		t.Errorf("counts %d in-scope %d punch-listed, want 3 and 1", out.InScope(), out.PunchListed())
	}
	var order []string
	for _, r := range out.Rows {
		order = append(order, r.Key)
	}
	if !slices.Equal(order, keys) {
		t.Errorf("rows %v, want keys order %v", order, keys)
	}
}

// A cluster with an in-scope member pulls every punch-listed member in, except
// a member whose entry carries clusterOverride; a cluster with no in-scope
// member is dropped.
func TestComputeScopeClusters(t *testing.T) {
	t.Parallel()
	keys := []string{"[Blocking] a.go:1", "[Nit] b.go:2", "[Nit] c.go:3", "[Nit] d.go:4", "[Nit] e.go:5"}
	filter := []scopeDisposition{
		{Key: "[Nit] b.go:2", Disposition: "punch-list", Reason: "style"},
		{Key: "[Nit] c.go:3", Disposition: "punch-list", Reason: "style", ClusterOverride: "different file"},
		{Key: "[Nit] d.go:4", Disposition: "punch-list", Reason: "style"},
		{Key: "[Nit] e.go:5", Disposition: "punch-list", Reason: "style"},
	}
	clusters := []ScopeCluster{
		{ID: "c1", Rule: "one rule", Members: []string{"[Blocking] a.go:1", "[Nit] b.go:2", "[Nit] c.go:3"}},
		{ID: "c2", Rule: "other rule", Members: []string{"[Nit] d.go:4", "[Nit] e.go:5"}},
	}
	out := ComputeScope(1, keys, filter, clusters)
	if r := rowOf(out, "[Nit] b.go:2"); r.Disposition != "in-scope" || r.Reason != "cluster c1" {
		t.Errorf("cluster member = %+v, want pulled in by c1", r)
	}
	if r := rowOf(out, "[Nit] c.go:3"); r.Disposition != "punch-list" || r.Reason != "cluster override: different file" {
		t.Errorf("overridden member = %+v, want punch-list with the override", r)
	}
	if r := rowOf(out, "[Nit] d.go:4"); r.Disposition != "punch-list" {
		t.Errorf("member of a cluster with no in-scope member = %+v, want punch-list", r)
	}
	if want := []string{"cluster dropped: c2 — other rule"}; !slices.Equal(out.Dropped, want) {
		t.Errorf("dropped %v, want %v", out.Dropped, want)
	}
	lines := out.Lines()
	for _, l := range []string{
		"scopeFilter-round-1: [Nit] b.go:2 in-scope — cluster c1\n",
		"cluster dropped: c2 — other rule\n",
		"scope-filter: 2 in-scope · 3 punch-listed\n",
	} {
		if !strings.Contains(lines, l) {
			t.Errorf("lines lack %q:\n%s", l, lines)
		}
	}
}

// A cluster's members are round item IDs, read as their keys through the
// round's recorded list (sw-nnj7).
func TestScopeClustersOfReadsMembersThroughTheRecordedList(t *testing.T) {
	t.Parallel()
	items := []roundListItem{{ID: rid("r2.1"), Key: "[Nit] a.go:1"}, {ID: rid("r2.2"), Key: "[Nit] b.go:2"}}
	sb := StepBackResult{Clusters: []StepBackCluster{
		{ID: "c1", Rule: "r", Members: []RoundItemID{rid("r2.2"), rid("r2.1")}},
	}}
	got := ScopeClustersOf(sb, items)
	if len(got) != 1 || got[0].ID != "c1" || !slices.Equal(got[0].Members, []string{"[Nit] b.go:2", "[Nit] a.go:1"}) {
		t.Errorf("ScopeClustersOf = %+v, want c1 with both keys", got)
	}
}

// The round's JSON record keeps the roast `[SEV] <location>` keys, and
// Readiness's scope gate judges them against the latest roast round: an
// in-scope key the roast still confirms fails the gate, a punch-listed one does
// not, and a key the next roast no longer confirms is resolved.
func TestScopeRecordFeedsTheScopeGate(t *testing.T) {
	t.Parallel()
	report := roastResult("Blocking", nil,
		ReportFinding{Severity: "Blocking", Location: "a.go:1", Claim: "Nil deref", Evidence: "e"},
		ReportFinding{Severity: "Should-fix", Location: "b.go:2", Claim: "Leaks a handle", Evidence: "e"})
	filter := []scopeDisposition{{Key: "[Should-fix] b.go:2", Disposition: "punch-list", Reason: "out of goal"}}
	out := ComputeScope(1, roastKeys(report), filter, nil)

	var rec struct {
		Round    int `json:"round"`
		Findings []struct {
			Key         string `json:"key"`
			Disposition string `json:"disposition"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(out.ScopeRecord()), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Findings[0].Key != "[Blocking] a.go:1" || rec.Findings[0].Disposition != "in-scope" {
		t.Fatalf("record entry %+v, want the roast key, in-scope", rec.Findings[0])
	}
	var round ScopeRound
	round.Round = rec.Round
	for _, f := range rec.Findings {
		round.Dispositions = append(round.Dispositions, ScopeDisposition{Key: f.Key, Disposition: f.Disposition})
	}

	roast := LatestRoast{Readable: true, Keys: roastKeys(report)}
	g := ScopeGateFrom([]ScopeRound{round}, roast)
	if g.Met || !strings.Contains(g.Reason, "[Blocking] a.go:1") || strings.Contains(g.Reason, "b.go:2") {
		t.Errorf("gate %+v: want unmet on the in-scope Blocking key only", g)
	}
	// The next roast no longer confirms it: resolved.
	if g := ScopeGateFrom([]ScopeRound{round}, LatestRoast{Readable: true, Keys: []string{"[Should-fix] b.go:2"}}); !g.Met {
		t.Errorf("gate %+v with the key no longer confirmed, want met", g)
	}
	// A punch-listed key alone never blocks.
	round.Dispositions[0].Disposition = "punch-list"
	if g := ScopeGateFrom([]ScopeRound{round}, roast); !g.Met {
		t.Errorf("gate %+v with every key punch-listed, want met", g)
	}
}

func TestRenderStepBackIsWhatStepBackCheckReads(t *testing.T) {
	t.Parallel()
	r := StepBackResult{Decision: "redesign", Triggers: []StepBackTrigger{"recurrence", "shared-cause"}, Summary: "one decision", Target: "the target design", Pattern: "r1.1",
		Clusters: []StepBackCluster{{ID: "c1", Members: []RoundItemID{rid("r1.1"), rid("r1.2")}, Rule: "apply the rule"}},
		Redesign: &StepBackRedesign{Changes: "the owner", To: "the replacement", Dissolves: []RoundItemID{rid("r1.1"), rid("r1.2")}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "do it", LocalAlternative: "patch the current rule"}}
	md := renderStepBack(r)
	for _, want := range []string{
		"decision: redesign\n", "triggers: recurrence, shared-cause\n", "clusters:\n- c1: r1.1, r1.2 | rule: apply the rule\n",
		"target: the target design\n", "dissolves: r1.1, r1.2\n", "remains: none\n", "scope: inside\n",
		"localAlternative: patch the current rule\n",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("rendered step-back lacks %q:\n%s", want, md)
		}
	}
	if local := renderStepBack(stepBackLocal()); !strings.Contains(local, "triggers: none\n") || !strings.Contains(local, "clusters: none\n") || strings.Contains(local, "dissolves") {
		t.Errorf("local record:\n%s", local)
	}
}

func TestStepBackRequiresTarget(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"", " \n"} {
		r := stepBackLocal()
		r.Target = target
		if err := checkStepBack(r); err == nil || !strings.Contains(err.Error(), "target is required") {
			t.Fatalf("target %q: got %v, want target is required", target, err)
		}
	}
}

// A newline in a cluster id, member or rule would split the step-back record's
// one-line cluster entry: the renderer folds it (lineField), so the check
// accepts it.
func TestStepBackClusterFieldsStaySingleLine(t *testing.T) {
	t.Parallel()
	base := func() StepBackResult {
		return StepBackResult{Decision: "local", Triggers: []StepBackTrigger{}, Summary: "s", Target: "the target design", Pattern: "none",
			Clusters: []StepBackCluster{{ID: "c1", Members: []RoundItemID{rid("r1.1")}, Rule: "rule"}}}
	}
	if err := checkStepBack(base()); err != nil {
		t.Fatalf("clean record refused: %v", err)
	}
	for name, mut := range map[string]func(*StepBackCluster){
		"id":   func(c *StepBackCluster) { c.ID = "c1\nx" },
		"rule": func(c *StepBackCluster) { c.Rule = "rule\nmore" },
	} {
		r := base()
		mut(&r.Clusters[0])
		if err := checkStepBack(r); err != nil {
			t.Errorf("newline in %s: check = %v, want it accepted", name, err)
		}
		if md := renderStepBack(r); strings.Count(md, "\n- ") != 1 {
			t.Errorf("newline in %s split the cluster entry:\n%s", name, md)
		}
	}
	out := ComputeScope(1, []string{"[Nit] a", "[Blocking] b"},
		[]scopeDisposition{{Key: "[Nit] a", Disposition: "punch-list", Reason: "r", ClusterOverride: "o"}},
		[]ScopeCluster{{ID: "c\n1", Rule: "r\nx", Members: []string{"[Nit] a"}}})
	if len(out.Dropped) != 1 {
		t.Fatalf("dropped = %v, want one cluster dropped", out.Dropped)
	}
	for _, d := range out.Dropped {
		if strings.Contains(d, "\n") {
			t.Errorf("dropped line has a newline: %q", d)
		}
	}
}

// The breach test reads the ledger's own `triggers:` line: the seat's
// `triggers` list decides nothing mechanical, whatever it lists. Trigger is
// any trigger, the ledger's or a semantic one of the seat's.
func TestStepBackThrashAndTriggerAreDerivedFromTheLedgerTriggers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ledger string
		seat   []StepBackTrigger
		want   topStepOut
	}{
		{"triggers: none", []StepBackTrigger{}, topStepOut{Decision: "local"}},
		{"triggers: none", []StepBackTrigger{"shared-cause"}, topStepOut{Decision: "local", Trigger: true}},
		{"triggers: none", []StepBackTrigger{"recurrence", "no-progress"}, topStepOut{Decision: "local", Trigger: true}},
		{"triggers: no-progress(r1 Blocking keys all re-confirmed in r2: 1)", []StepBackTrigger{}, topStepOut{Decision: "local", Trigger: true}},
		{"triggers: recurrence([Should-fix] auth/session.ts:12, 14 in r1, r2)", []StepBackTrigger{}, topStepOut{Decision: "local", Trigger: true}},
		{"triggers: recurrence(regressedB=1, returned=2), no-progress(r1 keys (all), again: 1)\n", []StepBackTrigger{}, topStepOut{Decision: "local", Trigger: true, Thrash: true}},
	}
	for _, c := range cases {
		r := stepBackLocal()
		r.Triggers = c.seat
		names := ledgerTriggerNames(c.ledger)
		lt := ledgerTriggers{Round: 1, NoProgress: slices.Contains(names, "no-progress"), Recurrence: slices.Contains(names, "recurrence")}
		if got := stepOutOf(r, lt, 1, 1); got != c.want {
			t.Errorf("ledger %q, seat %v: %+v, want %+v", c.ledger, c.seat, got, c.want)
		}
		if got := stepBackOutOf(r, lt); got.Thrash != c.want.Thrash || got.Decision != "local" {
			t.Errorf("ledger %q, seat %v: design view %+v", c.ledger, c.seat, got)
		}
		// Another round's read is not this round's.
		if got := stepOutOf(r, lt.in(2), 1, 1); got.Thrash {
			t.Errorf("ledger %q: a round-1 read thrashes round 2", c.ledger)
		}
	}
	if got := ledgerTriggerNames("triggers: no-progress(a, b (c), d), recurrence(e)"); !slices.Equal(got, []string{"no-progress", "recurrence"}) {
		t.Errorf("ledgerTriggerNames = %v, want the two names, evidence skipped", got)
	}
}

func TestRoastFactsAreReadFromTheTypedResult(t *testing.T) {
	t.Parallel()
	rep := roastResult("Blocking", []string{"converged"},
		ReportFinding{Severity: "Blocking", Location: "a.go:1", Claim: "[fix-regression] nil deref", Evidence: "e"},
		ReportFinding{Severity: "Nit", Location: "b.go:2", Claim: "style", Evidence: "e"})
	if got := roastKeysText(rep); got != "[Blocking] a.go:1\n[Nit] b.go:2\n" {
		t.Errorf("keys %q", got)
	}
	if got := roastVerdictOf(rep); got != verdictRegression {
		t.Errorf("converged with a tagged finding = %q, want regression", got)
	}
	rep.Confirmed = rep.Confirmed[1:]
	if got := roastVerdictOf(rep); got != verdictConverged {
		t.Errorf("converged with no tagged finding = %q, want converged", got)
	}
	rep.Qualifiers = []string{}
	if got := roastVerdictOf(rep); got != verdictOpen {
		t.Errorf("no converged qualifier = %q, want open", got)
	}
	if got := roastKeysText(roastResult("clean", nil)); got != "" {
		t.Errorf("a report with no findings has keys %q, want none", got)
	}
	if p := roastReportJSONPathOf("d/demo-roast-pr-1.md"); p != "d/demo-roast-pr-1.report.json" {
		t.Errorf("sidecar path %q", p)
	}
	// The sidecar path derived from the report path is the path the writer
	// resolves from the same slug, mode and round.
	for _, mode := range []string{"pr", "design"} {
		rp := strings.NewReplacer("{slug}", "demo", "{mode}", mode, "{round}", "3")
		if got, want := roastReportJSONPathOf(rp.Replace(RoastReportPath)), rp.Replace(RoastReportJSONPath); got != want {
			t.Errorf("mode %s: roastReportJSONPathOf(report) = %q, writer's %q", mode, got, want)
		}
	}
	for _, bad := range []string{``, `{"verdict":"Blocking"`, `{"verdict":"nonsense","qualifiers":[],"confirmed":[],"rejected":[],"nits":[],"escalations":[],"seatAgreement":"x"}`} {
		if _, err := parseRoastReportJSON(bad); err == nil {
			t.Errorf("parseRoastReportJSON(%q) accepted an unreadable result", bad)
		}
	}
}

// Writer 5 (spec I1 Identity, I4): a scope row settles the entry whose key
// exactly one code entry holds; a key two entries hold settles neither and
// records key-ambiguous; a punch-list row naming a baseline row narrows its
// entry (escalated), never defers it.
func TestScopeLedgerRows(t *testing.T) {
	t.Parallel()
	a := RoastFindingInput("a.go:1", "claim a", "Should-fix")
	b1, b2 := RoastFindingInput("b.go:2", "one", "Should-fix"), RoastFindingInput("b.go:2", "two", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{a, b1, b2})
	out := scopeLedgerRows(l, 1, []ScopeRow{
		{Key: "[Should-fix] a.go:1", Disposition: "punch-list", Reason: "drops B4: the fallback"},
		{Key: "[Should-fix] b.go:2", Disposition: "in-scope", Reason: "fix it"},
	})
	if e := mustEntry(t, out, a.ID); e.Status != StatusEscalated || e.Reason != "narrows baseline row B4" {
		t.Errorf("narrowed entry %+v", e)
	}
	for _, id := range []string{b1.ID, b2.ID} {
		if e := mustEntry(t, out, id); e.Status != StatusOpen || lastEvent(e) != EventKeyAmbiguous {
			t.Errorf("ambiguous holder %+v", e)
		}
	}
	// A punch-list row with no baseline row leaves its entry open (no classed
	// deferral), and records nothing.
	same := scopeLedgerRows(l, 1, []ScopeRow{{Key: "[Should-fix] a.go:1", Disposition: "punch-list", Reason: "later"}})
	if same.Seq != l.Seq {
		t.Errorf("an unclassed punch-list row changed the ledger: %+v", mustEntry(t, same, a.ID))
	}
}
