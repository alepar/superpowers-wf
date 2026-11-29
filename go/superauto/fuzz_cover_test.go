package superauto

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The fuzz suites' full sweeps take minutes each. By default a suite runs only
// its pinned seed cover: a greedy set of the full sweep's seeds that together
// reach every agent state and every terminal class the full sweep reaches, so
// the missing-state assertion holds on the cover as on the sweep. Two checks see
// only the cover's seeds: an unknown finding on another seed, and a state marked
// unreachable that another seed reaches. The full sweep, the opt-in long run,
// still catches those (SUPERAUTO_FUZZ_FULL=1).
const (
	// fuzzFullEnv=1 runs every seed of every suite.
	fuzzFullEnv = "SUPERAUTO_FUZZ_FULL"
	// fuzzCoverEnv=1 runs the full sweep and logs each suite's new cover, to
	// paste into fuzzCovers after a definition change moves the seeds.
	fuzzCoverEnv = "SUPERAUTO_FUZZ_COVER"
	fuzzFullMode = "full sweep"
)

// fuzzSeedsFor is the seed list a suite runs and a description of the choice.
func fuzzSeedsFor(test string, sweep int) ([]int64, string) {
	cover, pinned := fuzzCovers[test]
	if os.Getenv(fuzzFullEnv) == "1" || os.Getenv(fuzzCoverEnv) == "1" || !pinned {
		all := make([]int64, sweep)
		for i := range all {
			all[i] = int64(i)
		}
		return all, fuzzFullMode
	}
	return cover, fmt.Sprintf("pinned cover of %d of the full sweep's %d (%s=1 runs all)", len(cover), sweep, fuzzFullEnv)
}

// fuzzSeedCover picks, greedily, the fewest seeds whose results together reach
// every agent state and every terminal class any result reached, and renders
// them as a Go slice literal.
func fuzzSeedCover(results []*wftest.FuzzResult) string {
	features := func(r *wftest.FuzzResult) map[string]bool {
		f := map[string]bool{"end:" + r.End: true}
		for _, s := range r.Reached {
			f["state:"+s] = true
		}
		return f
	}
	want := map[string]bool{}
	for _, r := range results {
		for k := range features(r) {
			want[k] = true
		}
	}
	var cover []int64
	for len(want) > 0 {
		var best *wftest.FuzzResult
		gain := 0
		for _, r := range results {
			n := 0
			for k := range features(r) {
				if want[k] {
					n++
				}
			}
			if n > gain {
				best, gain = r, n
			}
		}
		for k := range features(best) {
			delete(want, k)
		}
		cover = append(cover, best.Seed)
	}
	slices.Sort(cover)
	parts := make([]string, len(cover))
	for i, s := range cover {
		parts[i] = fmt.Sprint(s)
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// fuzzCovers are the pinned seed covers, by test name, from
// SUPERAUTO_FUZZ_COVER=1.
var fuzzCovers = map[string][]int64{
	"TestFuzzCodeTasks":   {1, 6, 7},
	"TestFuzzDesign":      {6, 21, 123, 198, 199},
	"TestFuzzFinish":      {0, 3, 20},
	"TestFuzzLocalDesign": {1, 4, 6, 30},
	"TestFuzzRedesign":    {1, 4, 6, 30, 231},
	"TestFuzzRoast":       {14, 24, 27},
}
