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
