package superauto

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// The graph gate (graph-gate plan A): one check of the whole task tree, read
// back from the tracker, run after every writer that changes it. Ownership
// closure used to be checked once, on Decompose's typed result; every later
// writer (the roast's spec repair, redesign, supersede, fix beads, the graph
// pass) changed the tree without it, and items 85 and 95 were the same defect
// met twice. The gate checks the tree, not a writer's result, so no writer
// carries its own copy of the rules.
//
// The facts it re-checks live on the beads (A1): each task bead's bd metadata
// carries sp_owns, sp_consumes, sp_replaces and sp_needs. `bd create
// --metadata` stores them as JSON arrays and `bd update --set-metadata` as
// JSON strings holding the array; the gate reads either.

// StubReplacement is a task's claim that it replaces a stub, and the tests
// asserting that stub (for example ErrNotImplemented) that it therefore owns
// (escalation E3).
type StubReplacement struct {
	Stub  string   `json:"stub" maxlen:"1000"`
	Tests []string `json:"tests" maxlen:"2000"`
}

// Bead metadata keys the gate reads.
const (
	metaOwns      = "sp_owns"
	metaConsumes  = "sp_consumes"
	metaReplaces  = "sp_replaces"
	metaNeeds     = "sp_needs"
	metaSize      = "sp_size"
	metaSeamClass = "sp_seam_class"
)

// Labels of beads that are not tasks of the tree: a blocker bead (Code files
// it off the tree) and a verify-elsewhere follow-up (C3), which records
// evidence this environment cannot produce and is never drained by Code.
const (
	labelBlocker         = "blocker"
	labelVerifyElsewhere = "verify-elsewhere"
)

// gateBead is one bead of the dump, with its typed facts.
type gateBead struct {
	ID, Title, Status, Type, Parent string
	Labels                          []string
	Blocks                          []string // ids it is blocked by (bd `blocks` dependencies)
	SupersededBy                    string   // a closed bead's replacement (bd `supersedes` dependency)
	Owns, Consumes, Needs           []string
	Replaces                        []StubReplacement
	Size                            *TaskSize
	seamClass                       string
	content                         string  // the dump row's stable content (stableRow); "" for a bead built in code
	sizeErr                         string  // why the row's sp_size did not decode (parseGateDumpKeepingSizeErrors only)
	order                           float64 // sp_order as descend-cursor reads it: 0 when absent
	depth                           string  // the explicit sp_depth as text, "" when absent
}

func (b gateBead) open() bool       { return b.Status != "closed" }
func (b gateBead) superseded() bool { return b.SupersededBy != "" }
func (b gateBead) epic() bool       { return b.Type == "epic" }
func (b gateBead) name() string     { return fmt.Sprintf("%s %q", b.ID, b.Title) }

// task reports whether b is a task of the tree: not a blocker bead and not a
// verify-elsewhere follow-up.
func (b gateBead) task() bool {
	return !slices.Contains(b.Labels, labelBlocker) && !slices.Contains(b.Labels, labelVerifyElsewhere)
}

// The kinds of bead the workflow makes for its own structure (plan E1).
// They are not design material: never promoted, never decomposed. A bead
// carries its kind as an sp-kind:<kind> label; beads filed before the label
// are known by the markers they always had (title prefix or label).
const (
	kindSweep           = "sweep"
	kindBlocker         = "blocker"
	kindFix             = "fix"
	kindVerifyElsewhere = "verify-elsewhere"
)

// gateStructuralRule switches the structural rule. It is read when the gate
// runs, not when a definition is built, so the definition and its hash are
// the same either way. Only a replay of a run from before E1 turns it off,
// to carry the run's own recorded answers (a promoted sweep) to the state it
// died at.
var gateStructuralRule = true

// kindLabel is the label a structural bead carries.
func kindLabel(kind string) string { return "sp-kind:" + kind }

// structuralFixPrefixes start the titles of the fix beads the workflow files.
var structuralFixPrefixes = []string{"fix-code-", "fix-design-", "fix-regression-", "fix-final-"}

// structuralKind is the structural kind of b, "" for design material.
func structuralKind(b gateBead) string {
	for _, l := range b.Labels {
		if k, ok := strings.CutPrefix(l, "sp-kind:"); ok {
			return k
		}
	}
	switch {
	case slices.Contains(b.Labels, labelBlocker):
		return kindBlocker
	case slices.Contains(b.Labels, labelVerifyElsewhere):
		return kindVerifyElsewhere
	case strings.HasPrefix(b.Title, sweepTitlePrefix):
		return kindSweep
	}
	for _, p := range structuralFixPrefixes {
		if strings.HasPrefix(b.Title, p) {
			return kindFix
		}
	}
	return ""
}

// gateEnv is the run's environment facts (escalation F1, plan C1).
type gateEnv struct {
	OS      string   `json:"os"`
	Arch    string   `json:"arch"`
	Network string   `json:"network"`
	Devices []string `json:"devices"`
}

// gateTree is what the gate reads: the root epic, the environment and every
// bead labelled sp:<root>, open and closed.
type gateTree struct {
	Root         string
	ReviewParent string
	Env          gateEnv
	Beads        []gateBead
}

// gateKind is the rule a gate finding breaks.
type gateKind string

const (
	gateProducerAfter gateKind = "producer-after-consumer" // the producer waits on its consumer (95)
	gateMissingEdge   gateKind = "missing-edge"            // the consumer does not wait on the producer
	gateNoProducer    gateKind = "no-producer"             // consumed, owned by no task
	gateTwoOwners     gateKind = "two-owners"              // owned by two open tasks
	gateSeamTests     gateKind = "seam-tests"              // a replaced stub's tests owned elsewhere
	gateDangling      gateKind = "dangling-dependency"     // blocked by a superseded bead, not by its replacement (85)
	gateNoProgress    gateKind = "no-progress"             // a decomposition that copies its parent (hermes-ds 2b)
	gateDroppedPart   gateKind = "dropped-part"            // an epic owns a part none of its children owns (D1)
	gateCycle         gateKind = "cycle"                   // a wait cycle among open beads
	gateOutside       gateKind = "outside-tree"            // labelled into the tree, not under the root
	gateEnvNeeds      gateKind = "environment"             // an acceptance need this run cannot meet (97)
	gateStructural    gateKind = "structural"              // a bead the workflow made for itself, promoted or decomposed (E1)
)

// gateFinding is one refusal line: the rule, its subject and the beads named.
type gateFinding struct {
	Kind    gateKind
	Subject string
	Beads   []string // "<id> \"<title>\"", in the order the line reads them
	IDs     []string // the same beads' ids
}

// Line renders the finding as the `gate:` line a refusal shows.
func (f gateFinding) Line() string {
	return "gate: " + string(f.Kind) + " " + f.Subject + " · " + strings.Join(f.Beads, "; ")
}

// gateRank orders findings by rule in the refusal.
var gateRank = map[gateKind]int{gateStructural: -1, gateCycle: 0, gateOutside: 1, gateNoProgress: 2, gateDroppedPart: 3, gateDangling: 4,
	gateNoProducer: 5, gateTwoOwners: 6, gateSeamTests: 7, gateProducerAfter: 8, gateMissingEdge: 9, gateEnvNeeds: 10}

// graphGate checks the whole tree. An empty result is a sound tree.
func graphGate(t gateTree) []gateFinding {
	by := map[string]gateBead{}
	for _, b := range t.Beads {
		by[b.ID] = b
	}
	t.Beads = slices.Clone(t.Beads)
	slices.SortStableFunc(t.Beads, func(a, b gateBead) int { return cmp.Compare(a.ID, b.ID) }) // lines name beads in id order
	w := newWaits(t.Root, t.Beads, by)
	var out []gateFinding
	add := func(k gateKind, subject string, beads ...gateBead) {
		names, ids := make([]string, len(beads)), make([]string, len(beads))
		for i, b := range beads {
			names[i], ids[i] = b.name(), b.ID
		}
		out = append(out, gateFinding{Kind: k, Subject: subject, Beads: names, IDs: ids})
	}

	// The tasks whose facts stand: a superseded bead's allocation is withdrawn
	// and its replacement's holds. A closed task still owns what it built.
	var facts, open []gateBead
	for _, b := range t.Beads {
		if !b.task() || b.ID == t.Root {
			continue
		}
		if !b.superseded() {
			facts = append(facts, b)
		}
		if b.open() {
			open = append(open, b)
		}
	}

	// Tree membership: every task's parent chain reaches the root.
	for _, b := range t.Beads {
		if b.task() && b.ID != t.Root && !w.underRoot(b.ID) {
			add(gateOutside, "parent "+cmp.Or(b.Parent, "none"), b)
		}
	}

	// Cycles among open beads.
	for _, c := range w.cycles(open) {
		beads := make([]gateBead, len(c))
		for i, id := range c {
			beads[i] = by[id]
		}
		add(gateCycle, strings.Join(c, " -> ")+" -> "+c[0], beads...)
	}

	// Dangling dependencies: an open bead blocked by a superseded bead that it
	// does not also wait on the replacement of. A closed replacement has
	// delivered, so nothing is owed.
	for _, b := range open {
		for _, d := range b.Blocks {
			old, ok := by[d]
			if !ok || !old.superseded() || w.waitsOn(b.ID, old.SupersededBy) {
				continue
			}
			repl, ok := by[old.SupersededBy]
			if ok && !repl.open() {
				continue
			}
			if !ok {
				repl = gateBead{ID: old.SupersededBy}
			}
			add(gateDangling, "superseded by "+old.SupersededBy, b, old, repl)
		}
	}

	// E1: a structural bead promoted to an epic or given children.
	for _, b := range t.Beads {
		if !gateStructuralRule {
			break
		}
		if b.ID == t.Root || !b.open() {
			continue
		}
		// Only open children count: the repair closes the children it was
		// given, and a closed copy under a demoted sweep is history.
		openKid := slices.ContainsFunc(w.kids[b.ID], func(id string) bool { k := by[id]; return k.open() && !k.superseded() })
		if k := structuralKind(b); k != "" && (b.epic() || openKid) {
			add(gateStructural, k+" bead is promoted or decomposed", b)
		}
	}

	// No-progress decomposition: a promoted epic with a single child, a child
	// that owns exactly what its parent lists, and a promoted task that owns
	// one file. A child may own more than its parent lists (a new test file
	// is normal work): the parent is widened to its children's parts below
	// (plan E3), and the descent is bounded by its depth cap.
	children := map[string][]gateBead{}
	for _, b := range facts {
		if b.Parent != "" {
			children[b.Parent] = append(children[b.Parent], b)
		}
	}
	for _, e := range facts {
		if !e.epic() || !e.open() || e.ID == t.Root {
			continue
		}
		if files := ownedFiles(e.Owns); len(files) == 1 && len(e.Owns) == 1 {
			add(gateNoProgress, "promoted task owns one file "+files[0], e)
		}
		kids := children[e.ID]
		if len(kids) == 1 {
			add(gateNoProgress, "epic has a single child", e, kids[0])
		}
		for _, k := range kids {
			if len(e.Owns) == 0 {
				continue
			}
			if sameSet(k.Owns, e.Owns) {
				add(gateNoProgress, "child owns what its parent owns", e, k)
			}
		}
	}

	// E3: an epic's parts are widened to the union of its own list and its
	// children's (recursively), so a part a grandchild owns covers the
	// grandparent even when the epic between them does not list it.
	wide := map[string][]string{}
	var widened func(id string) []string
	widened = func(id string) []string {
		if w, ok := wide[id]; ok {
			return w
		}
		wide[id] = nil // a parent cycle widens no further
		set := map[string]bool{}
		for _, o := range by[id].Owns {
			set[o] = true
		}
		for _, k := range children[id] {
			for _, o := range widened(k.ID) {
				set[o] = true
			}
		}
		w := sortedKeys(set)
		wide[id] = w
		return w
	}

	// D1: promotion never changes who produces what. An epic with no
	// children yet produces and consumes as the task it was; once it has
	// children, they must own all of its parts between them, and they are
	// the producers.
	for _, e := range facts {
		kids := children[e.ID]
		if !e.epic() || len(kids) == 0 {
			continue
		}
		covered := map[string]bool{}
		for _, k := range kids {
			for _, o := range widened(k.ID) {
				covered[o] = true
			}
		}
		for _, o := range slices.Compact(sorted(e.Owns)) {
			if !covered[o] {
				add(gateDroppedPart, o, e)
			}
		}
	}
	acts := func(b gateBead) bool { return !b.epic() || len(children[b.ID]) == 0 }

	// Ownership: every consumed boundary has one owner, the owner is not
	// blocked by its consumer, and the consumer waits on the owner. Leaves
	// and childless epics own and consume; a decomposed epic's lists are its
	// children's, read only by the rules above.
	owners := map[string][]gateBead{}
	openOwners := map[string][]gateBead{}
	var leaves []gateBead
	for _, b := range open {
		if acts(b) {
			leaves = append(leaves, b)
		}
	}
	for _, b := range facts {
		if !acts(b) {
			continue
		}
		for _, o := range slices.Compact(sorted(b.Owns)) {
			owners[o] = append(owners[o], b)
			if b.open() {
				openOwners[o] = append(openOwners[o], b)
			}
		}
	}
	// E3: a replaced stub's tests belong to the replacer.
	seam := map[string]bool{}
	for _, r := range leaves {
		for _, rep := range r.Replaces {
			for _, tst := range rep.Tests {
				for _, o := range openOwners[tst] {
					if o.ID != r.ID {
						add(gateSeamTests, tst, r, o)
						seam[tst] = true
					}
				}
				if !slices.ContainsFunc(owners[tst], func(o gateBead) bool { return o.ID == r.ID }) {
					owners[tst] = append(owners[tst], r)
					openOwners[tst] = append(openOwners[tst], r)
				}
			}
		}
	}
	for _, x := range sortedKeys(openOwners) {
		if os := openOwners[x]; len(os) > 1 && !seam[x] {
			add(gateTwoOwners, x, os...)
		}
	}
	consumers := map[string][]gateBead{}
	for _, c := range leaves {
		for _, x := range slices.Compact(sorted(c.Consumes)) {
			consumers[x] = append(consumers[x], c)
		}
	}
	for _, x := range sortedKeys(consumers) {
		os := owners[x]
		if len(os) == 0 {
			add(gateNoProducer, x, consumers[x]...)
			continue
		}
		if len(os) != 1 {
			continue // two owners is reported above
		}
		p := os[0]
		for _, c := range consumers[x] {
			switch {
			case p.ID == c.ID || !p.open():
				// self-use needs no edge; a closed producer has delivered
			case w.waitsOn(p.ID, c.ID):
				add(gateProducerAfter, x, c, p)
			case !w.waitsOn(c.ID, p.ID):
				add(gateMissingEdge, x, c, p)
			}
		}
	}

	// Acceptance needs this environment cannot meet.
	for _, b := range open {
		for _, n := range slices.Compact(sorted(b.Needs)) {
			if why := t.Env.unmet(n); why != "" {
				add(gateEnvNeeds, n+" ("+why+")", b)
			}
		}
	}

	slices.SortStableFunc(out, func(a, b gateFinding) int {
		return cmp.Or(cmp.Compare(gateRank[a.Kind], gateRank[b.Kind]), cmp.Compare(a.Subject, b.Subject),
			slices.Compare(a.Beads, b.Beads))
	})
	return slices.CompactFunc(out, func(a, b gateFinding) bool {
		return a.Kind == b.Kind && a.Subject == b.Subject && slices.Equal(a.Beads, b.Beads)
	})
}

// neighbours is the beads one step from ids in t: parent, children,
// blockers, the beads they block and supersede links, with ids themselves.
func (t gateTree) neighbours(ids []string) []string {
	set := map[string]bool{}
	in := func(id string) bool { return slices.Contains(ids, id) }
	for _, b := range t.Beads {
		if in(b.ID) {
			set[b.ID] = true
			set[b.Parent] = true
			set[b.SupersededBy] = true
			for _, x := range b.Blocks {
				set[x] = true
			}
		}
		if in(b.Parent) || in(b.SupersededBy) || slices.ContainsFunc(b.Blocks, in) {
			set[b.ID] = true
		}
	}
	delete(set, "")
	return sortedKeys(set)
}

// prints is a fingerprint per bead, recorded with a gate's refusal.
// It covers the bead's whole stable content as the dump gave it, so a
// rewritten description or acceptance counts as a change, not only its
// graph facts.
func (t gateTree) prints() map[string]string {
	out := make(map[string]string, len(t.Beads))
	for _, b := range t.Beads {
		b.Blocks, b.Labels = sorted(b.Blocks), sorted(b.Labels)
		raw, _ := json.Marshal(b)
		raw = append(raw, b.content...)
		sum := sha256.Sum256(raw)
		out[b.ID] = hex.EncodeToString(sum[:8])
	}
	return out
}

// unmet is why need n is not met by the environment, "" when it is. A need is
// os:<goos>, arch:<goarch>, network, or device:<name> / service:<name> from
// the run's declared devices. An unknown network fact meets network (facts
// that cannot be decided never refuse); an unknown kind of need is unmet, so a
// typo is refused rather than passed.
func (e gateEnv) unmet(n string) string {
	kind, val, _ := strings.Cut(n, ":")
	switch kind {
	case "os":
		if val != e.OS {
			return "this run is on " + cmp.Or(e.OS, "an unknown os")
		}
	case "arch":
		if val != e.Arch {
			return "this run is on " + cmp.Or(e.Arch, "an unknown arch")
		}
	case "network":
		if e.Network == networkUnavailable {
			return "the network is unavailable"
		}
	case "device", "service":
		if !slices.Contains(e.Devices, n) && !slices.Contains(e.Devices, val) {
			return "not among the run's devices"
		}
	default:
		return "unknown need: use os:, arch:, network, device: or service:"
	}
	return ""
}

// ownedFiles is the entries of owns that name files: a path with a slash or
// a file extension.
func ownedFiles(owns []string) []string {
	var out []string
	for _, o := range owns {
		if strings.Contains(o, "/") || (path.Ext(o) != "" && !strings.ContainsAny(o, " ()")) {
			out = append(out, o)
		}
	}
	return out
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Compact(sorted(a)), slices.Compact(sorted(b)))
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// waits is the tree's wait relation as bd ready computes it: a bead waits on
// its blockers; a bead blocked by an epic waits on everything under that
// epic; a bead under an epic also waits on that epic's blockers.
type waits struct {
	root string
	by   map[string]gateBead
	kids map[string][]string
}

func newWaits(root string, beads []gateBead, by map[string]gateBead) waits {
	w := waits{root: root, by: by, kids: map[string][]string{}}
	for _, b := range beads {
		if b.Parent != "" {
			w.kids[b.Parent] = append(w.kids[b.Parent], b.ID)
		}
	}
	return w
}

// direct is what id waits on in one step. As in bd ready, only an open
// blocker holds a bead: a closed one (done or superseded) holds nothing, so
// no wait runs through it. A blocker outside the dump holds nothing the gate
// can see.
func (w waits) direct(id string) []string {
	var out []string
	seenParent := map[string]bool{}
	for cur := id; cur != "" && !seenParent[cur]; cur = w.by[cur].Parent {
		seenParent[cur] = true
		for _, b := range w.by[cur].Blocks {
			if bb, ok := w.by[b]; !ok || !bb.open() {
				continue
			}
			out = append(out, b)
			for _, d := range w.descendants(b) {
				if w.by[d].open() {
					out = append(out, d)
				}
			}
		}
	}
	return out
}

func (w waits) descendants(id string) []string {
	var out []string
	queue := slices.Clone(w.kids[id])
	seen := map[string]bool{id: true}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		out = append(out, cur)
		queue = append(queue, w.kids[cur]...)
	}
	return out
}

// waitsOn reports whether from waits on to, transitively.
func (w waits) waitsOn(from, to string) bool {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range w.direct(cur) {
			if n == to {
				return true
			}
			if !seen[n] {
				seen[n] = true
				queue = append(queue, n)
			}
		}
	}
	return false
}

// underRoot reports whether id's parent chain reaches the root.
func (w waits) underRoot(id string) bool {
	seen := map[string]bool{}
	for cur := w.by[id].Parent; cur != "" && !seen[cur]; cur = w.by[cur].Parent {
		if cur == w.root {
			return true
		}
		seen[cur] = true
	}
	return false
}

// cycles is the blocked-by cycles among the open beads, one per cycle, each
// rotated to start at its smallest id.
func (w waits) cycles(open []gateBead) [][]string {
	isOpen := map[string]bool{}
	for _, b := range open {
		isOpen[b.ID] = true
	}
	var out [][]string
	seen := map[string]bool{}
	const (
		white = iota
		grey
		black
	)
	color := map[string]int{}
	var stack []string
	var visit func(id string)
	visit = func(id string) {
		color[id] = grey
		stack = append(stack, id)
		for _, n := range w.by[id].Blocks {
			if !isOpen[n] {
				continue
			}
			switch color[n] {
			case white:
				visit(n)
			case grey:
				i := slices.Index(stack, n)
				c := slices.Clone(stack[i:])
				m := slices.Index(c, slices.Min(c))
				c = append(c[m:], c[:m]...)
				if k := strings.Join(c, " "); !seen[k] {
					seen[k] = true
					out = append(out, c)
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[id] = black
	}
	ids := make([]string, 0, len(open))
	for _, b := range open {
		ids = append(ids, b.ID)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if color[id] == white {
			visit(id)
		}
	}
	return out
}

// gateDump is the JSON the gate's observation prints: the environment facts
// and the tree dump (`bd list --label sp:<root> --all --json --limit 0`).
type gateDump struct {
	ReviewParent string        `json:"reviewParent"`
	Root         string        `json:"root"`
	OS           string        `json:"os"`
	Arch         string        `json:"arch"`
	Network      string        `json:"network"`
	Devices      string        `json:"devices"` // comma-separated, as the param holds it
	Tree         []bdDumpIssue `json:"tree"`
}

// gateRows is the dump's rows as raw JSON, for stableRow.
type gateRows struct {
	Tree []map[string]json.RawMessage `json:"tree"`
}

// stableRow is a bd list row's content without the fields that change
// without the bead being changed (timestamps such as updated_at and
// heartbeat_at, and the derived *_count fields): title, description,
// design, acceptance, priority, labels, every metadata key and the edges.
// Object keys marshal sorted, so equal content gives equal text.
func stableRow(row map[string]json.RawMessage) string {
	out := map[string]json.RawMessage{}
	for k, v := range row {
		if strings.HasSuffix(k, "_at") || strings.HasSuffix(k, "_count") {
			continue
		}
		var x any
		if json.Unmarshal(v, &x) == nil {
			if deps, ok := x.([]any); ok && k == "dependencies" {
				slices.SortFunc(deps, func(a, b any) int { return cmp.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
				x = deps
			}
			v, _ = json.Marshal(x)
		}
		out[k] = v
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// bdDumpIssue is the part of a bd list --json row the gate reads.
type bdDumpIssue struct {
	ID           string                     `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Title        string                     `json:"title"`
	Description  string                     `json:"description,omitempty"`
	Status       string                     `json:"status"`
	IssueType    string                     `json:"issue_type"`
	Parent       string                     `json:"parent"`
	Assignee     string                     `json:"assignee,omitempty"`
	Labels       []string                   `json:"labels"`
	Dependencies []bdDumpDep                `json:"dependencies"`
	Metadata     map[string]json.RawMessage `json:"metadata"`
}

type bdDumpDep struct {
	DependsOn string `json:"depends_on_id"`
	Type      string `json:"type"`
}

// parseGateDump decodes the observation into the tree the gate checks.
func parseGateDump(raw []byte) (gateTree, error) { return parseGateDumpWith(raw, false) }

// parseGateDumpKeepingSizeErrors is parseGateDump for a reader that reports
// every bead: a bead whose sp_size does not decode stays in the tree with no
// size and the reason in sizeErr, where parseGateDump stops at the first.
func parseGateDumpKeepingSizeErrors(raw []byte) (gateTree, error) {
	return parseGateDumpWith(raw, true)
}

func parseGateDumpWith(raw []byte, keepSizeErrors bool) (gateTree, error) {
	var d gateDump
	if err := json.Unmarshal(raw, &d); err != nil {
		return gateTree{}, fmt.Errorf("graph gate: the tree dump does not decode: %w", err)
	}
	if d.Root == "" {
		return gateTree{}, fmt.Errorf("graph gate: the tree dump names no root epic")
	}
	var rows gateRows
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows.Tree) != len(d.Tree) {
		return gateTree{}, fmt.Errorf("graph gate: the tree dump's rows do not decode: %v", err)
	}
	t := gateTree{Root: d.Root, ReviewParent: d.ReviewParent, Env: gateEnv{OS: d.OS, Arch: d.Arch, Network: d.Network}}
	for _, dv := range strings.Split(d.Devices, ",") {
		if dv = strings.TrimSpace(dv); dv != "" {
			t.Env.Devices = append(t.Env.Devices, dv)
		}
	}
	for i, is := range d.Tree {
		b := gateBead{ID: is.ID, Title: is.Title, Status: is.Status, Type: is.IssueType, Parent: is.Parent, Labels: is.Labels,
			content: stableRow(rows.Tree[i])}
		for _, dep := range is.Dependencies {
			switch dep.Type {
			case "blocks":
				b.Blocks = append(b.Blocks, dep.DependsOn)
			case "parent-child":
				if b.Parent == "" {
					b.Parent = dep.DependsOn
				}
			case "supersedes":
				b.SupersededBy = dep.DependsOn
			}
		}
		b.seamClass = metaText(is.Metadata, metaSeamClass)
		b.depth = metaText(is.Metadata, "sp_depth")
		b.order, _ = strconv.ParseFloat(metaText(is.Metadata, "sp_order"), 64)
		var err error
		if b.Owns, err = metaList[string](is.Metadata, metaOwns); err == nil {
			if b.Consumes, err = metaList[string](is.Metadata, metaConsumes); err == nil {
				if b.Needs, err = metaList[string](is.Metadata, metaNeeds); err == nil {
					b.Replaces, err = metaList[StubReplacement](is.Metadata, metaReplaces)
				}
			}
		}
		if err == nil {
			if b.Size, err = metaTaskSize(is.Metadata); err != nil && keepSizeErrors {
				b.sizeErr, err = err.Error(), nil
			}
		}
		if err != nil {
			return gateTree{}, fmt.Errorf("graph gate: bead %s: %w", is.ID, err)
		}
		t.Beads = append(t.Beads, b)
	}
	return t, nil
}

// metaText is metadata key k as text, whether bd stored a number or a string
// holding one; "" when the key is absent or null.
func metaText(m map[string]json.RawMessage, k string) string {
	raw := strings.TrimSpace(string(m[k]))
	if raw == "" || raw == "null" {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return strings.TrimSpace(s)
	}
	return raw
}

// metaList decodes metadata key k as a JSON array, stored natively or as a
// string holding the array. A missing key is an empty list.
func metaList[T any](m map[string]json.RawMessage, k string) ([]T, error) {
	raw, ok := m[k]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = []byte(s)
	}
	var out []T
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("metadata %s is not a JSON array: %w", k, err)
	}
	return out, nil
}

// metaTaskSize preserves unknown sizes: a missing or null sp_size is nil,
// whether null is literal or the string bd stores for --set-metadata
// 'sp_size=null'. Both encodings of a declared size (the object, or the
// object as a JSON string) decode through TaskSize's single unwrap.
func metaTaskSize(m map[string]json.RawMessage) (*TaskSize, error) {
	raw, ok := m[metaSize]
	if v := strings.TrimSpace(string(raw)); !ok || v == "null" {
		return nil, nil
	}
	// bd hands metadata back string-encoded: a string whose decoded, trimmed
	// text is null is no size, as admission (scopeSizeFiles) reads it.
	var s string
	if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) == "null" {
		return nil, nil
	}
	var out TaskSize
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("metadata %s: %w", metaSize, err)
	}
	return &out, nil
}
