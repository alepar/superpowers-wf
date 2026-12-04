package superauto

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestSkillPrompt(t *testing.T) {
	t.Parallel()
	ref := SkillPrompt("super-roast/judge-seat-prompts.tmpl.md")
	if ref != "{assets}/super-roast/judge-seat-prompts.tmpl.md" {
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
	if err := os.WriteFile(filepath.Join(root, "super-roast", "judge-seat-prompts.tmpl.md"), []byte("seat text"), 0o644); err != nil {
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
}

func TestActivePRRoastLanesIncludesBaseGuarantees(t *testing.T) {
	t.Parallel()
	r1 := activeRoastLanes(ModePR, 1)
	if len(r1) != 9 {
		t.Fatalf("round 1 core PR lanes = %d, want 9", len(r1))
	}
	var found *RoastLaneSpec
	for i := range r1 {
		if r1[i].Name == "base-guarantees" {
			found = &r1[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("base-guarantees missing from round 1 active PR lanes")
	}
	if !found.Core || found.LateOnly {
		t.Errorf("base-guarantees Core=%v LateOnly=%v, want Core=true LateOnly=false", found.Core, found.LateOnly)
	}
	if !strings.Contains(found.Focus, "Start from the base revision") || !strings.Contains(found.Checklist, "base's real producers") {
		t.Errorf("unexpected base-guarantees prompt text: focus=%q checklist=%q", found.Focus, found.Checklist)
	}
	r2 := activeRoastLanes(ModePR, 2)
	if len(r2) != 10 {
		t.Fatalf("round 2 active PR lanes = %d, want 10 (9 core + regression)", len(r2))
	}
}
