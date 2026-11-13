package superauto

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Ownership closure (escalation-and-recovery E): the typed allocation a
// decomposition returns must give every boundary one owner (E1), give every
// consumer an edge onto the owner (E2) and give a stub's tests to the task
// that replaces the stub (E3). The check reads the typed lists only, never the
// description prose (E4).
//
// Decompose and the promotion repair are refused while the allocation is
// open (closureRefusal): the refusal keeps the attempt open and carries every
// closure line to the resubmission (29.1), so an accepted plan is closed.

// StubReplacement is a task's claim that it replaces a stub, and the tests
// asserting that stub (for example ErrNotImplemented) that it therefore owns.
type StubReplacement struct {
	Stub  string   `json:"stub"`
	Tests []string `json:"tests"`
}

// closureKind is the rule a closure finding breaks.
type closureKind string

const (
	closureUnowned     closureKind = "unowned"      // E1: consumed, owned by no task
	closureOwnedTwice  closureKind = "owned-twice"  // E1: owned by two or more tasks
	closureMissingEdge closureKind = "missing-edge" // E2: consumer not blocked by the owner
	closureSeamTests   closureKind = "seam-tests"   // E3: a replaced stub's tests owned elsewhere
)

// closureFinding is one ownership-closure failure. Items are the work titles
// involved: the consumers (unowned), the owners (owned-twice), consumer then
// owner (missing-edge), replacer then the other owner (seam-tests).
type closureFinding struct {
	Kind    closureKind
	Subject string
	Items   []string
}

// Line renders the finding as the `closure:` line the refusal shows.
func (f closureFinding) Line() string {
	switch f.Kind {
	case closureUnowned:
		return "closure: unowned " + f.Subject + " · consumed by " + strings.Join(f.Items, "; ")
	case closureOwnedTwice:
		return "closure: owned-twice " + f.Subject + " · owners " + strings.Join(f.Items, "; ")
	case closureMissingEdge:
		return "closure: missing-edge " + f.Items[0] + " <- " + f.Items[1] + " · consumes " + f.Subject
	default:
		return "closure: seam-tests " + f.Subject + " · replacer " + f.Items[0] + " · owned by " + f.Items[1]
	}
}

// ownershipClosure checks the typed allocation of items. Findings come in rule
// order (unowned, owned-twice, missing-edge, seam-tests), each kind sorted by
// subject and items. An empty result is a closed allocation.
func ownershipClosure(items []WorkItem) []closureFinding {
	owners := map[string][]string{} // boundary -> owning titles
	own := func(b, title string) {
		if !slices.Contains(owners[b], title) {
			owners[b] = append(owners[b], title)
		}
	}
	replacers := map[string][]string{} // seam test -> replacing titles
	for _, it := range items {
		for _, o := range it.Owns {
			own(o, it.Title)
		}
		for _, r := range it.Replaces {
			for _, t := range r.Tests {
				if !slices.Contains(replacers[t], it.Title) {
					replacers[t] = append(replacers[t], it.Title)
				}
			}
		}
	}
	var out []closureFinding
	// E3: a seam test owned by a task other than its replacer is reported once,
	// as seam-tests, not again as owned-twice. The replacer then owns it, so
	// its consumers are held to E2 like any owner's.
	seamClash := map[string]bool{}
	for t, rs := range replacers {
		for _, replacer := range rs {
			for _, o := range owners[t] {
				if !slices.Contains(rs, o) {
					out = append(out, closureFinding{Kind: closureSeamTests, Subject: t, Items: []string{replacer, o}})
					seamClash[t] = true
				}
			}
		}
	}
	for t, rs := range replacers {
		for _, r := range rs {
			own(t, r)
		}
	}
	consumers := map[string][]string{}
	for _, it := range items {
		for _, c := range it.Consumes {
			if !slices.Contains(consumers[c], it.Title) {
				consumers[c] = append(consumers[c], it.Title)
			}
		}
	}
	for b, cs := range consumers {
		if len(owners[b]) == 0 {
			out = append(out, closureFinding{Kind: closureUnowned, Subject: b, Items: sorted(cs)})
		}
	}
	for b, os := range owners {
		if len(os) > 1 && !seamClash[b] {
			out = append(out, closureFinding{Kind: closureOwnedTwice, Subject: b, Items: sorted(os)})
		}
	}
	blockers := map[string][]string{}
	for _, it := range items {
		blockers[it.Title] = it.BlockedBy
	}
	for _, it := range items {
		for _, c := range slices.Compact(sorted(it.Consumes)) {
			os := owners[c]
			if len(os) != 1 || os[0] == it.Title || blockedBy(blockers, it.Title, os[0]) {
				continue // unowned and owned-twice are reported above; self-use needs no edge
			}
			out = append(out, closureFinding{Kind: closureMissingEdge, Subject: c, Items: []string{it.Title, os[0]}})
		}
	}
	rank := map[closureKind]int{closureUnowned: 0, closureOwnedTwice: 1, closureMissingEdge: 2, closureSeamTests: 3}
	slices.SortFunc(out, func(a, b closureFinding) int {
		return cmp.Or(cmp.Compare(rank[a.Kind], rank[b.Kind]), cmp.Compare(a.Subject, b.Subject),
			slices.Compare(a.Items, b.Items))
	})
	return out
}

// blockedBy reports whether from waits on to through blocked-by edges,
// transitively. Titles with no item are dead ends.
func blockedBy(blockers map[string][]string, from, to string) bool {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, b := range blockers[cur] {
			if b == to {
				return true
			}
			if !seen[b] {
				seen[b] = true
				queue = append(queue, b)
			}
		}
	}
	return false
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

// mergeTypedPlans overlays later typed plans (a repair's items) on the first
// (the decomposition's) by title: a later item replaces the earlier one of the
// same title, and new titles append in order.
func mergeTypedPlans(plans ...[]WorkItem) []WorkItem {
	var out []WorkItem
	at := map[string]int{}
	for _, p := range plans {
		for _, it := range p {
			if i, ok := at[it.Title]; ok {
				out[i] = it
				continue
			}
			at[it.Title] = len(out)
			out = append(out, it)
		}
	}
	return out
}

// closureRefusal is the submission check's verdict on items: nil when the
// allocation is closed or untyped, else an error carrying every `closure:`
// line, which the refusal shows the agent.
func closureRefusal(items []WorkItem) error {
	fs := ownershipClosure(items)
	if len(fs) == 0 {
		return nil
	}
	lines := make([]string, len(fs))
	for i, f := range fs {
		lines[i] = f.Line()
	}
	return fmt.Errorf("ownership closure is open: fix the tree (bd) and the typed owns / consumes / replaces / blockedBy lists to match, then resubmit; a boundary that exists outside the tree is not consumed (drop it), and a closed or renamed bead is returned under its old title with empty lists:\n%s",
		strings.Join(lines, "\n"))
}
