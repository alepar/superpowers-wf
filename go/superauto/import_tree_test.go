package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func roots(names ...string) []form.Of[RepoPath] {
	out := make([]form.Of[RepoPath], len(names))
	for i, n := range names {
		out[i] = form.MustParse[RepoPath](n)
	}
	return out
}

// The vendor-terra replay (superauto-d0e19ab8b157, seq 90): Decompose made
// the 530-file go-runewidth/tcell vendor graph in scratch and could not
// declare a leaf for it. As one import task it counts three, a leaf within
// every cap and far under scope-files=200; enumerated, it promotes.
func TestImportTaskCountsItsRootOnce(t *testing.T) {
	importTask := TaskSize{Files: []string{"go.mod", "go.sum"}, Imports: roots("vendor"), Criteria: 3, Interfaces: []string{}, OpenQuestions: []string{}}
	if err := validateTaskSize(importTask); err != nil {
		t.Fatalf("import task refused: %v", err)
	}
	if n := sizeFileCount(importTask); n != 3 {
		t.Fatalf("import task counts %d, want 3", n)
	}
	if v, test := classifyTaskSize(importTask, defaultLeafSizeLimits()); v != promoLeaf || test != promoNone {
		t.Fatalf("import task classified %s/%s, want leaf/none", v, test)
	}
	raw, err := json.Marshal(importTask)
	if err != nil {
		t.Fatal(err)
	}
	files, declared, err := scopeSizeFiles(raw)
	if err != nil || !declared || len(files) != 3 {
		t.Fatalf("scope budget reads %v %v %v, want 3 declared scopes", files, declared, err)
	}
	limits, _ := parseScopeLimits("40", "", "200")
	if exceeded := scopeExceeded(scopeLimits{Epics: 1, Depth: 1, Files: len(files)}, limits); exceeded != "" {
		t.Fatalf("scope budget exceeded on %s", exceeded)
	}

	enumerated := TaskSize{Files: []string{"go.mod", "go.sum"}, Criteria: 3, Interfaces: []string{}, OpenQuestions: []string{}}
	for i := range 530 {
		enumerated.Files = append(enumerated.Files, fmt.Sprintf("vendor/example.com/m/f%d.go", i))
	}
	if v, _ := classifyTaskSize(enumerated, defaultLeafSizeLimits()); v != promoPromote {
		t.Fatalf("the enumerated vendor tree classified %s, want promote", v)
	}
}

func TestImportRootsAreFormChecked(t *testing.T) {
	base := func(files []string, imports ...string) TaskSize {
		return TaskSize{Files: files, Imports: roots(imports...), Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	}
	for name, tc := range map[string]struct {
		size TaskSize
		want string
	}{
		"file under root":       {base([]string{"go.mod", "vendor/modules.txt"}, "vendor"), "under import root"},
		"root outside":          {base([]string{"go.mod"}, "internal/vendored"), "lies under none of"},
		"duplicate root":        {base([]string{"go.mod"}, "vendor", "vendor"), "duplicate"},
		"nested module copy ok": {base([]string{"go.mod"}, "third_party/tcell"), ""},
	} {
		err := validateTaskSize(tc.size)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
	var size TaskSize
	if err := json.Unmarshal([]byte(`{"files":[],"imports":["/abs/vendor"],"criteria":1,"interfaces":[],"open_questions":[]}`), &size); err == nil {
		t.Fatal("an absolute import root decoded")
	}
	if err := json.Unmarshal([]byte(`{"files":["go.mod"],"criteria":1,"interfaces":[],"open_questions":[]}`), &size); err != nil || size.Imports != nil {
		t.Fatalf("a size without imports: %v %v", err, size.Imports)
	}
}

func TestImportTreeOfPicksTheDeepestRoot(t *testing.T) {
	trees := []ImportTree{{Root: form.MustParse[RepoPath]("third_party")}, {Root: form.MustParse[RepoPath]("third_party/tcell")}}
	got, ok := importTreeOf(trees, form.MustParse[RepoPath]("third_party/tcell/tscreen.go"))
	if !ok || got.Root.String() != "third_party/tcell" {
		t.Fatalf("got %v %v", got.Root, ok)
	}
	if _, ok := importTreeOf(trees, form.MustParse[RepoPath]("third_partyx/a.go")); ok {
		t.Fatal("a sibling prefix matched")
	}
}

// An import task's declared patches are recorded once it is implemented, as
// the records file the import-trees script reads (sw-n892).
func TestImplementRecordsDeclaredPatches(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	steps := script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1, Patched: roots("vendor/example.com/tcell/tscreen.go")}),
		wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictClean, Head: headH1}),
		finishScript())
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	want := base64.StdEncoding.EncodeToString([]byte(`{"patched":["vendor/example.com/tcell/tscreen.go"]}` + "\n"))
	found := false
	for _, r := range tr.Journal() {
		raw, _ := json.Marshal(r)
		if strings.Contains(string(raw), "import-patched") && strings.Contains(string(raw), want) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no import-patched record carrying the declaration (route %v)", tr.Route())
	}
}

// RepoPath's schema pattern matches every sample and refuses the leading
// forms that would read as absolute, relative or pathspec magic.
func TestRepoPathPatternIsWithinCheck(t *testing.T) {
	re := regexp.MustCompile(RepoPath{}.Pattern())
	for _, s := range (RepoPath{}).Samples() {
		if !re.MatchString(s) {
			t.Errorf("sample %q does not match the pattern", s)
		}
	}
	for _, s := range []string{".", "..", "./a", "../a", "/abs", ":(top)a", "a b", "a*"} {
		if re.MatchString(s) {
			t.Errorf("pattern admits %q", s)
		}
	}
}
