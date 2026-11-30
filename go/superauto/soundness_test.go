package superauto

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// knownUnsound is the soundness findings (wf LintSound, converge plan A) the
// served definitions still have, keyed by the finding's site: its rule, the
// definition and state it is in, and for an edge its label. Each is a defect
// listed for its owner, not accepted: TestSoundnessLint fails on any finding
// not here and on any entry here that no longer fires.
var knownUnsound = map[string]string{}

// soundSite is a finding's site: the rule, the last definition/state of its
// path (a child linted under several parents is one site) and the edge, by
// label and target.
var soundSite = regexp.MustCompile(`^lint: ([a-z-]+) (?:[^ ]+/)?([^ /]+/[^ /]+) (edge "(?:[^"\\]|\\.)*" -> [^ ]+)?`)

func soundFindings(defs ...*wf.Def) map[string]string {
	out := map[string]string{}
	for _, d := range defs {
		for _, p := range d.LintSound() {
			m := soundSite.FindStringSubmatch(p.Line())
			if m == nil {
				out[p.Line()] = p.Line()
				continue
			}
			out[strings.TrimSpace(m[1]+" "+m[2]+" "+m[3])] = p.Line()
		}
	}
	return out
}

// TestSoundnessLint (converge plan A1-A3, C): every served entry is linted
// for stops with no reason, loops nothing can repair and cycles with no
// measure.
func TestSoundnessLint(t *testing.T) {
	t.Parallel()
	found := soundFindings(Definition(), SuperDesign(), SuperCode(), SuperRoast())
	var sites []string
	for s := range found {
		sites = append(sites, s)
	}
	slices.Sort(sites)
	for _, s := range sites {
		if _, ok := knownUnsound[s]; !ok {
			t.Errorf("%s", found[s])
		}
	}
	for s, why := range knownUnsound {
		if _, ok := found[s]; !ok {
			t.Errorf("known finding %q (%s) no longer fires: remove it", s, why)
		}
	}
}

func TestNoUnrepairedTrackerWrites(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	var walkDefs func(wf.DefView, func(wf.DefView))
	walkDefs = func(v wf.DefView, fn func(wf.DefView)) {
		fn(v)
		for _, c := range v.Children {
			walkDefs(c, fn)
		}
	}
	for _, d := range []*wf.Def{Definition(), SuperDesign(), SuperCode(), SuperRoast()} {
		walkDefs(wf.Inspect(d), func(v wf.DefView) {
			for _, s := range v.States {
				for _, e := range s.Edges {
					if e.Ends == endsTrackerUnrepaired {
						seen[v.Name+"/"+s.Name] = true
					}
				}
			}
		})
	}
	if len(seen) > 0 {
		t.Errorf("unexpected unrepaired tracker writes: %v", seen)
	}
}
