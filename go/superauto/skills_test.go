package superauto

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestSkillPrompt(t *testing.T) {
	t.Parallel()
	ref := SkillPrompt("super-roast/judge-seat-prompts.md")
	if ref != "{assets}/super-roast/judge-seat-prompts.md" {
		t.Fatalf("SkillPrompt = %q", ref)
	}
	pr, err := wf.ParsePromptRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	if pr.String() != ref {
		t.Errorf("round trip %q", pr.String())
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "super-roast"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "super-roast", "judge-seat-prompts.md"), []byte("seat text"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := pr.Resolve(map[string]string{"assets": root}, t.TempDir())
	if err != nil || got != "seat text" {
		t.Fatalf("Resolve = %q, %v", got, err)
	}
	if _, err := pr.Resolve(nil, t.TempDir()); err == nil || !strings.Contains(err.Error(), "unbound") {
		t.Errorf("unbound assets: err = %v", err)
	}
}

func TestRoastArgsRefResolvesLanePointer(t *testing.T) {
	t.Parallel()
	ref := RoastArgsRef(ScoutPointer("security"))
	pr, err := wf.ParsePromptRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	p := filepath.Join(ws, "records", "s-roast-pr-1-args.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"prompts":{"scouts":{"security":"sec prompt"},"seats":{"ground":"g"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	params := map[string]string{"slug": "s", "mode": "pr", "round": "1", "records": filepath.Join(ws, "records")}
	if got, err := pr.Resolve(params, ws); err != nil || got != "sec prompt" {
		t.Errorf("scout pointer: %q, %v", got, err)
	}
	seat, _ := wf.ParsePromptRef(RoastArgsRef(SeatPointer("ground")))
	if got, err := seat.Resolve(params, ws); err != nil || got != "g" {
		t.Errorf("seat pointer: %q, %v", got, err)
	}
}

func TestLaneSeatTableAgainstCheckedInList(t *testing.T) {
	t.Parallel()
	f, err := os.Open("testdata/roast-lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string][]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kind, name, ok := strings.Cut(line, " ")
		if !ok {
			t.Fatalf("bad line %q", line)
		}
		want[kind] = append(want[kind], name)
	}
	for kind, got := range map[string][]string{"pr": PRLanes, "design": DesignLenses, "seat": JudgeSeats} {
		if !slices.Equal(got, want[kind]) {
			t.Errorf("%s: table %v, checked-in list %v", kind, got, want[kind])
		}
	}
	if len(JudgeSeats) != 3 {
		t.Errorf("a panel has three seats, table has %d", len(JudgeSeats))
	}
	if ScoutPointer("security") != "/prompts/scouts/security" || SeatPointer("refute") != "/prompts/seats/refute" {
		t.Errorf("pointers: %q %q", ScoutPointer("security"), SeatPointer("refute"))
	}
	// Every table row parses as a PromptRef through RoastArgsRef.
	for _, l := range append(slices.Clone(PRLanes), DesignLenses...) {
		if _, err := wf.ParsePromptRef(RoastArgsRef(ScoutPointer(l))); err != nil {
			t.Errorf("lane %s: %v", l, err)
		}
	}
}

func TestRoastLaneUnmarshalAcceptsStringOrObject(t *testing.T) {
	t.Parallel()
	var lanes []RoastLane
	if err := json.Unmarshal([]byte(`["correctness",{"name":"security","core":true}]`), &lanes); err != nil {
		t.Fatal(err)
	}
	if lanes[0] != (RoastLane{Name: "correctness"}) || lanes[1] != (RoastLane{Name: "security", Core: true}) {
		t.Errorf("lanes = %+v", lanes)
	}
}

func TestBracketParams(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"upper-case names, deduplicated", "Work in [WORKTREE] on [BRANCH]; again [WORKTREE].", []string{"WORKTREE", "BRANCH"}},
		{"a note after the name", "[SPEC_FILE_PATH — read it] and [ARTIFACT — per the caller's mode]", []string{"SPEC_FILE_PATH", "ARTIFACT"}},
		{"single letters are parameters", "round [N] of loop [K]", []string{"N", "K"}},
		{"prose parameters by leading words", "[bd-id] [FULL TEXT of the issue] [for each child task: its bead] [chain of ## Goal sections, root first]",
			[]string{"bd-id", "FULL TEXT of", "for each child task", "chain of ## Goal sections"}},
		{"a nested token is one token", "[The blocked task's `## Task <N>` section (`[plan file name]`, e.g. plan.md)]", []string{"The blocked task's"}},
		{"format text is not a parameter", "[Must-fix] [--stalled <phase>] [ ] [x] [class] [naming] [SEV] [A finding's key is its `[SEV]`]", nil},
		{"a markdown link is not a parameter", "see [WORKTREE](docs/x.md) and [BRANCH]", []string{"BRANCH"}},
		{"a prose name is not a prefix of a longer word", "[bd-identity] [Pasted text]", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := BracketParams(tc.text); !slices.Equal(got, tc.want) {
				t.Errorf("BracketParams(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}
