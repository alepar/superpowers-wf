package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The phase-5 scope dispositions of one fix-loop round, computed from the scope
// filter's typed result (ScopeFilterResult) and the step-back's typed clusters.
// No script and no markdown is read: the round's lines and its JSON record are
// rendered from the computed rows.

// ScopeRow is one confirmed finding's disposition after the rules.
type ScopeRow struct {
	Key         string `json:"key"` // `[SEV] <location>`
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
}

// ScopeCluster is a step-back cluster restricted to this round's members, keys
// without the `rN ` prefix.
type ScopeCluster struct {
	ID      string
	Rule    string
	Members []string
}

// ScopeOut is the round's dispositions.
type ScopeOut struct {
	Round   int        `json:"round"`
	Rows    []ScopeRow `json:"rows"`
	Dropped []string   `json:"dropped"` // `cluster dropped: <id> — <rule>` lines
}

// InScope and PunchListed count the rows by disposition.
func (o ScopeOut) InScope() int     { return o.count("in-scope") }
func (o ScopeOut) PunchListed() int { return o.count("punch-list") }

func (o ScopeOut) count(d string) int {
	n := 0
	for _, r := range o.Rows {
		if r.Disposition == d {
			n++
		}
	}
	return n
}

// ScopeClustersOf reads the clusters of a step-back result as the keys of
// their members, each a round item ID the recorded round list holds (the
// step-back's check refused any other, so none is dropped here).
func ScopeClustersOf(sb StepBackResult, items []roundListItem) []ScopeCluster {
	var out []ScopeCluster
	for _, c := range sb.Clusters {
		var members []string
		for _, m := range c.Members {
			if k, ok := roundListKey(items, m); ok {
				members = append(members, k)
			}
		}
		if len(members) > 0 {
			out = append(out, ScopeCluster{ID: c.ID, Rule: c.Rule, Members: members})
		}
	}
	return out
}

// ComputeScope applies the rules in order. Blocking and required Should-fix
// keys are in-scope. A key with no exact filter entry is in-scope (unrouted).
// Other keys take the filter's disposition. A cluster with an in-scope member
// pulls every other punch-listed member in, except a member whose entry carries
// clusterOverride.
// Rows follow keys order. A cluster with a member among the keys and no
// in-scope member is reported dropped.
func ComputeScope(round int, keys []string, filter []scopeDisposition, clusters []ScopeCluster, requiredShouldFix ...string) ScopeOut {
	by := map[string]scopeDisposition{}
	for _, e := range filter {
		by[e.Key] = e
	}
	type row struct {
		d, reason, override string
	}
	var ks []string
	for _, k := range keys {
		if k = strings.TrimSpace(k); k != "" {
			ks = append(ks, k)
		}
	}
	base := map[string]row{}
	for _, k := range ks {
		switch e, ok := by[k]; {
		case strings.HasPrefix(k, "[Blocking]"):
			base[k] = row{d: "in-scope", reason: "Blocking, always in-scope"}
		case slices.Contains(requiredShouldFix, k):
			base[k] = row{d: "in-scope", reason: "open Should-fix in its granted fix round"}
		case !ok:
			base[k] = row{d: "in-scope", reason: "unrouted by filter — defaulted in-scope"}
		default:
			base[k] = row{d: e.Disposition, reason: e.Reason, override: e.ClusterOverride}
		}
	}
	cur := map[string]row{}
	for k, r := range base {
		cur[k] = r
	}
	for _, c := range clusters {
		pulled := false
		for _, m := range c.Members {
			if r, ok := base[m]; ok && r.d == "in-scope" {
				pulled = true
			}
		}
		if !pulled {
			continue
		}
		for _, m := range c.Members {
			if r, ok := base[m]; !ok || r.d != "punch-list" {
				continue
			}
			r := cur[m]
			if r.override != "" {
				r.reason = "cluster override: " + r.override
			} else {
				r.d, r.reason = "in-scope", "cluster "+oneLine(c.ID)
			}
			cur[m] = r
		}
	}
	out := ScopeOut{Round: round, Rows: []ScopeRow{}, Dropped: []string{}}
	for _, k := range ks {
		r := cur[k]
		out.Rows = append(out.Rows, ScopeRow{Key: k, Disposition: r.d, Reason: r.reason})
	}
	for _, c := range clusters {
		seen, in := false, false
		for _, m := range c.Members {
			if r, ok := cur[m]; ok {
				seen = true
				in = in || r.d == "in-scope"
			}
		}
		if seen && !in {
			out.Dropped = append(out.Dropped, fmt.Sprintf("cluster dropped: %s — %s", oneLine(c.ID), oneLine(c.Rule)))
		}
	}
	return out
}

// shouldFixScope is the code ledger work required by the first Blocking-free
// round. Earlier findings can be absent from the latest roast and its keys.
func shouldFixScope(l Ledger, round int) []LedgerEntry {
	grantedRound, _ := shouldFixRound(l)
	if grantedRound == 0 || grantedRound != round {
		return nil
	}
	var out []LedgerEntry
	for _, e := range l.Entries {
		if l.admits(e) && unattemptedCodeShouldFix(e) {
			out = append(out, e)
		}
	}
	return out
}

func shouldFixScopeKeys(entries []LedgerEntry) []string {
	var keys []string
	for _, e := range entries {
		keys = append(keys, e.Keys...)
	}
	return keys
}

// NitsReportOnly sends the round's in-scope Nit and FYI rows to the punch
// list (vision's rule after r4-sonnet): in a run's last fix rounds a Nit gets
// no fix bead, only a report line. A row keep names (one a severe entry
// holds) stays as it is.
func (o ScopeOut) NitsReportOnly(keep func(key string) bool) ScopeOut {
	out := o
	out.Rows = slices.Clone(o.Rows)
	for i, r := range out.Rows {
		if r.Disposition == "in-scope" && (strings.HasPrefix(r.Key, "[Nit]") || strings.HasPrefix(r.Key, "[FYI]")) && !keep(r.Key) {
			out.Rows[i].Disposition, out.Rows[i].Reason = "punch-list", "Nit in the run's last fix rounds: report only, no fix bead"
		}
	}
	return out
}

// Lines renders the round as the `scopeFilter-round-N:` lines, the cluster
// lines and the aggregate line.
func (o ScopeOut) Lines() string {
	var b strings.Builder
	for _, r := range o.Rows {
		fmt.Fprintf(&b, "scopeFilter-round-%d: %s %s — %s\n", o.Round, r.Key, r.Disposition, oneLine(r.Reason))
	}
	for _, d := range o.Dropped {
		b.WriteString(d + "\n")
	}
	fmt.Fprintf(&b, "scope-filter: %d in-scope · %d punch-listed\n", o.InScope(), o.PunchListed())
	return b.String()
}

// scopeRecordEntry is one finding of the round's JSON record. Key is the
// roast key (`[SEV] <location>`), the key Readiness's scope gate judges against
// the latest roast round.
type scopeRecordEntry struct {
	Key         string `json:"key"`
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
}

// ScopeRecord renders the round's JSON record (ScopeFilterPath), keyed by roast
// key.
func (o ScopeOut) ScopeRecord() string {
	entries := make([]scopeRecordEntry, 0, len(o.Rows))
	for _, r := range o.Rows {
		entries = append(entries, scopeRecordEntry{Key: r.Key, Disposition: r.Disposition, Reason: r.Reason})
	}
	b, _ := json.Marshal(struct {
		Round    int                `json:"round"`
		Findings []scopeRecordEntry `json:"findings"`
	}{o.Round, entries})
	return string(b) + "\n"
}

// renderStepBack renders the step-back record from its typed result, in the
// fields step-back-check reads against the round's keys and the ledger, and
// the later rounds' step-back agents and the redesign amend read. No agent
// writes the file. A cluster's id, members and rule and a receipt's fields are
// lineFields (listField in a list), so a value cannot add a member or field.
func renderStepBack(r StepBackResult) string {
	var b strings.Builder
	triggers := "none"
	if len(r.Triggers) > 0 {
		values := make([]string, len(r.Triggers))
		for i, trigger := range r.Triggers {
			values[i] = string(trigger)
		}
		triggers = strings.Join(values, ", ")
	}
	fmt.Fprintf(&b, "decision: %s\ntriggers: %s\n", r.Decision, triggers)
	if target := oneLine(r.Target); target != "" {
		fmt.Fprintf(&b, "target: %s\n", target)
	}
	fmt.Fprintf(&b, "summary: %s\npattern: %s\n", oneLine(r.Summary), oneLine(r.Pattern))
	if len(r.Clusters) == 0 {
		b.WriteString("clusters: none\n")
	} else {
		b.WriteString("clusters:\n")
		for _, c := range r.Clusters {
			members := make([]string, len(c.Members))
			for i, m := range c.Members {
				members[i] = m.String()
			}
			fmt.Fprintf(&b, "- %s: %s | rule: %s\n", listField(c.ID), strings.Join(members, ", "), lineField(c.Rule))
		}
	}
	for _, receipt := range r.Receipts {
		fmt.Fprintf(&b, "receipt: %s · %s · %s\n", lineField(receipt.Requirement), lineField(receipt.Identity), lineField(receipt.Evidence))
	}
	if d := r.Redesign; r.Decision == "redesign" && d != nil {
		list := func(ids []RoundItemID) string { // display: no script reads these lists
			if len(ids) == 0 {
				return "none"
			}
			out := make([]string, len(ids))
			for i, id := range ids {
				out[i] = id.String()
			}
			return strings.Join(out, ", ")
		}
		fmt.Fprintf(&b, "changes: %s\nto: %s\ndissolves: %s\nremains: %s\nscope: %s\nrecommendation: %s\n",
			oneLine(d.Changes), oneLine(d.To), list(d.Dissolves), list(d.Remains), d.Scope, oneLine(d.Recommendation))
		if alternative := oneLine(d.LocalAlternative); alternative != "" {
			fmt.Fprintf(&b, "localAlternative: %s\n", alternative)
		}
	}
	return b.String()
}

// scopeLedgerRows is writer 5: the scope filter's rows settled against the
// ledger by the Ledger's resolver (an id, or a key exactly one code entry
// holds; an ambiguous key records key-ambiguous on each holder). A punch-list
// row whose reason names a B<n> baseline row narrows it: the entry it
// settles, or a new code-roast entry for the row, is escalated "narrows
// baseline row B<n>" (spec I4). A punch-list row is no classed deferral, so
// any other row leaves its entry open.
func scopeLedgerRows(l Ledger, round int, rows []ScopeRow) Ledger {
	for _, r := range rows {
		if m := reBaselineRow.FindStringSubmatch(r.Reason); m != nil && r.Disposition != "in-scope" {
			sev, _, _ := strings.Cut(strings.TrimPrefix(r.Key, "["), "] ")
			row := NarrowingRow(m[1], r.Reason, sev)
			row.Keys = dedupeKeys(row.Keys, []string{r.Key}) // a later round's same row resolves to it
			if next, err := Narrow(l, SourceCodeRoast, round, r.Key, m[1], row); err == nil {
				l = next
			}
			continue
		}
		l, _, _ = l.Resolve(OwnerCode, r.Key)
	}
	return l
}
