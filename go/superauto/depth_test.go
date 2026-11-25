package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The fix-loop-depth schedule (docs/plans/fix-loop-depth.md section 4): fix
// rounds 3N+2, forced step-backs at the third round of each cycle.
func TestFixDepthSchedule(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in        string
		rounds    int
		stepBacks []int
		name      string
	}{
		{"quick", 2, nil, "quick"},
		{"", 5, []int{3}, "standard"},
		{"standard", 5, []int{3}, "standard"},
		{"deep", 8, []int{3, 6}, "deep"},
		{"3", 11, []int{3, 6, 9}, "3"},
		{"0", 2, nil, "quick"},
	} {
		d, err := ParseFixDepth(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		var steps []int
		for r := 1; r <= d.FixRounds(); r++ {
			if d.ForcedStepBack(r) {
				steps = append(steps, r)
			}
		}
		if d.FixRounds() != tc.rounds || !slices.Equal(steps, tc.stepBacks) || d.String() != tc.name {
			t.Errorf("%q: rounds %d step-backs %v name %s, want %d %v %s", tc.in, d.FixRounds(), steps, d, tc.rounds, tc.stepBacks, tc.name)
		}
	}
	for _, bad := range []string{"-1", "deeper", "03", "2.5", "1e1"} {
		if _, err := ParseFixDepth(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A step-back is taken at most once per cycle, inside the N cycles: the
// third round of a cycle is forced only while its cycle has none, an early
// one is the cycle's and adds no rounds, a cycle that took none banks nothing
// for the next (review round 1: deep allowed round 4 after none and round 5
// after one), and the finishing rounds and quick take none. lastCycle is the
// cycle of the latest step-back.
func TestFixDepthStepBacks(t *testing.T) {
	t.Parallel()
	std, deep, quick := FixDepth{Cycles: 1}, FixDepth{Cycles: 2}, FixDepth{Cycles: 0}
	for _, tc := range []struct {
		name            string
		d               FixDepth
		done, lastCycle int
		allowed, forced bool
	}{
		{"standard round 1 may step back early", std, 0, 0, true, false},
		{"standard round 3 is forced", std, 2, 0, true, true},
		{"standard round 3 after an early step-back is ordinary", std, 2, 1, false, false},
		{"standard finishing round 4 takes none", std, 3, 0, false, false},
		{"deep round 4 after none in cycle 1: cycle 2's own", deep, 3, 0, true, false},
		{"deep round 5 after cycle 2's: none banked", deep, 4, 2, false, false},
		{"deep round 6 forced after cycle 1's", deep, 5, 1, true, true},
		{"deep round 6 after cycle 2's early one is ordinary", deep, 5, 2, false, false},
		{"deep round 2 after cycle 1's", deep, 1, 1, false, false},
		{"deep finishing round 7 takes none", deep, 6, 1, false, false},
		{"quick never steps back", quick, 0, 0, false, false},
	} {
		if a, f := tc.d.StepBackAllowed(tc.done, tc.lastCycle), tc.d.StepBackForced(tc.done, tc.lastCycle); a != tc.allowed || f != tc.forced {
			t.Errorf("%s: allowed %v forced %v, want %v %v", tc.name, a, f, tc.allowed, tc.forced)
		}
	}
	// The design roast is capped at the round after the last fix round, and
	// uncapped before it.
	if designRoastCap(5, std, 4) != 0 || designRoastCap(6, std, 5) != 6 || designRoastCap(3, quick, 2) != 3 {
		t.Error("designRoastCap does not follow the schedule")
	}
	// An adopted run's schedule, from its old counters. A redesign started
	// and not applied is in flight at the completing edge (the applied
	// return's AmendRounds edge reads redesignsApplied before it rises; the
	// aborted return's fix edge never raises it): it is this round's step-back.
	for _, tc := range []struct {
		name                                       string
		roast, applied, ext, redesigns, done, last int
	}{
		{"applied return of round 1's redesign", 1, 0, 0, 1, 0, 1},
		{"aborted return of round 1's redesign", 1, 0, 0, 1, 0, 1},
		{"round 3's redesign in flight after two fixes", 3, 0, 0, 1, 2, 1},
		{"a completed redesign, then a fix", 4, 1, 0, 1, 2, 1},
		{"no redesign", 3, 0, 0, 0, 2, 0},
	} {
		if done, last := legacySchedule(tc.roast, tc.applied, tc.ext, tc.redesigns); done != tc.done || last != tc.last {
			t.Errorf("%s: done %d last %d, want %d %d", tc.name, done, last, tc.done, tc.last)
		}
	}
	// An adopted run's fix rounds, from its old counters: the first round,
	// each applied redesign as two, the extension round.
	for _, tc := range []struct{ roast, applied, ext, want int }{
		{1, 0, 0, 0}, {3, 0, 0, 2}, {4, 1, 0, 2}, {5, 0, 1, 3}, {0, 0, 0, 0},
	} {
		if got := legacyFixRounds(tc.roast, tc.applied, tc.ext); got != tc.want {
			t.Errorf("legacyFixRounds(%d, %d, %d) = %d, want %d", tc.roast, tc.applied, tc.ext, got, tc.want)
		}
	}
}

// The preflight refuses a malformed depth before the run starts, and every
// fix-loop entry runs it and registers the parameter with its default.
func TestDepthPreflightAndRegistration(t *testing.T) {
	t.Parallel()
	check := depthPreflight()
	if r := check.Run(wf.PreflightContext{Params: map[string]string{DepthParam: "deeper"}}); r == nil {
		t.Error("malformed depth passed preflight")
	}
	if r := check.Run(wf.PreflightContext{Params: map[string]string{}}); r != nil {
		t.Errorf("absent depth refused: %+v", r)
	}
	for _, r := range Registrations() {
		if r.Def.Name() == EntrySuperRoast {
			continue
		}
		hasSpec := slices.ContainsFunc(r.Params, func(p wf.ParamSpec) bool { return p.Name == DepthParam && p.Value == DepthStandard })
		hasCheck := slices.ContainsFunc(r.Preflight, func(p wf.PreflightCheck) bool { return p.Name == "fix-loop-depth" })
		if !hasSpec || !hasCheck {
			t.Errorf("%s: depth spec %v, preflight %v", r.Def.Name(), hasSpec, hasCheck)
		}
	}
}

// The result's size decodes from the object and from the same object as a
// JSON string (what bd hands back), and still refuses a malformed one.
func TestTaskSizeDecodesTheQuotedObject(t *testing.T) {
	t.Parallel()
	want := TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	for _, raw := range []string{
		`{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}`,
		`"{\"files\":[\"worker.go\"],\"criteria\":1,\"interfaces\":[],\"open_questions\":[]}"`,
	} {
		var got TaskSize
		if err := json.Unmarshal([]byte(raw), &got); err != nil || !slices.Equal(got.Files, want.Files) || got.Criteria != 1 || got.Interfaces == nil || got.OpenQuestions == nil {
			t.Errorf("%s: %+v %v", raw, got, err)
		}
	}
	for _, raw := range []string{`"not json"`, `[1]`, `"[1]"`} {
		var got TaskSize
		if err := json.Unmarshal([]byte(raw), &got); err == nil {
			t.Errorf("%s decoded: %+v", raw, got)
		}
	}
}

// Review round 1: a custom depth is capped, so the round count never
// overflows; an Atoi overflow is refused too.
func TestFixDepthCap(t *testing.T) {
	t.Parallel()
	last, err := ParseFixDepth(strconv.Itoa(MaxFixDepthCycles))
	if err != nil || last.FixRounds() != 3*MaxFixDepthCycles+2 {
		t.Fatalf("last valid depth: %+v %v", last, err)
	}
	for _, bad := range []string{strconv.Itoa(MaxFixDepthCycles + 1), "3074457345618258602", "99999999999999999999999"} {
		if d, err := ParseFixDepth(bad); err == nil {
			t.Errorf("%s accepted: %d fix rounds", bad, d.FixRounds())
		}
		if r := depthPreflight().Run(wf.PreflightContext{Params: map[string]string{DepthParam: bad}}); r == nil {
			t.Errorf("%s passed preflight", bad)
		}
	}
}

// Review round 1: one unwrap, an object inside. A literal null leaves the
// size unset (a nil pointer field, the tracker's missing size); a quoted
// null and a twice-encoded object are refused, on the result path and on
// the tracker path.
func TestTaskSizeDecodesOneUnwrapToAnObject(t *testing.T) {
	t.Parallel()
	obj := `{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}`
	once, _ := json.Marshal(obj)
	twice, _ := json.Marshal(string(once))
	for _, tc := range []struct {
		name, raw string
		ok, null  bool
		// tracker: the tracker path's verdict when it differs (bd's
		// stored "null" is a missing size there, as it always was).
		tracker *bool
	}{
		{"object", obj, true, false, nil},
		{"quoted object", string(once), true, false, nil},
		{"twice-quoted object", string(twice), false, false, nil},
		{"quoted null", `"null"`, false, false, ptr(true)},
		{"literal null", `null`, true, true, nil},
		{"quoted array", `"[1]"`, false, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var item struct {
				Size *TaskSize `json:"size"`
			}
			err := json.Unmarshal([]byte(`{"size":`+tc.raw+`}`), &item)
			if (err == nil) != tc.ok || (err == nil && (item.Size == nil) != tc.null) {
				t.Errorf("result path: %+v %v", item.Size, err)
			}
			ok, null := tc.ok, tc.null
			if tc.tracker != nil {
				ok, null = true, *tc.tracker
			}
			size, err := metaTaskSize(map[string]json.RawMessage{metaSize: json.RawMessage(tc.raw)})
			if (err == nil) != ok || (err == nil && (size == nil) != null) {
				t.Errorf("tracker path: %+v %v", size, err)
			}
		})
	}
	if size, err := metaTaskSize(map[string]json.RawMessage{}); size != nil || err != nil {
		t.Errorf("missing sp_size: %+v %v", size, err)
	}
}

// Fix-loop-depth commit 2: run.md records the depth when the first fix loop
// starts (the root tree is filed).
func TestDepthIsRecordedInRunMD(t *testing.T) {
	t.Parallel()
	for depth, want := range map[string]string{"": "standard (1 cycle; at most 5 fix rounds per loop)", "deep": "deep (2 cycles; at most 8 fix rounds per loop)", "3": "3 (3 cycles; at most 11 fix rounds per loop)", "quick": "quick (0 cycles; at most 2 fix rounds per loop)"} {
		w := designWorld()
		var got []string
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			if strings.HasPrefix(fmt.Sprint(e.Key), "run-depth/") {
				got = argvStrings(e.Args["argv"])
			}
		})
		params := map[string]string{}
		if depth != "" {
			params[DepthParam] = depth
		}
		runDesignWithParams(t, "", Options{Autonomous: true}, w, params, designThroughCoverage()[:3]...)
		if len(got) < 6 || got[4] != "depth" || got[5] != want {
			t.Errorf("depth %q: run.md effect %v, want depth: %s", depth, got, want)
		}
	}
}

// The tracker path reads a string-encoded null, however spaced or escaped,
// as no size, as admission does (reviewer detail, commit 1).
func TestMetaTaskSizeDecodedTrimmedNull(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`null`, `"null"`, `" null "`, `"null"`, ` null `} {
		s, err := metaTaskSize(map[string]json.RawMessage{metaSize: json.RawMessage(raw)})
		if s != nil || err != nil {
			t.Errorf("%s: %+v %v, want no size", raw, s, err)
		}
		if _, declared, err := scopeSizeFiles(json.RawMessage(raw)); declared || err != nil {
			t.Errorf("%s: admission reads it declared=%v err=%v", raw, declared, err)
		}
	}
}
