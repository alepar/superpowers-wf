package superauto

import (
	"encoding/json"
	"slices"
	"strconv"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The fix-loop-depth schedule (docs/plans/fix-loop-depth.md section 4): fix
// rounds 3N+2, forced step-backs at the third round of each cycle.
func TestFixDepthSchedule(t *testing.T) {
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

// The preflight refuses a malformed depth before the run starts, and every
// fix-loop entry runs it and registers the parameter with its default.
func TestDepthPreflightAndRegistration(t *testing.T) {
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
