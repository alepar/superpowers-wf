package superauto

import (
	"archive/zip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

const (
	upstreamTscreen = "package tcell\n\nfunc (t *tScreen) Init() error {\n\treturn t.engage()\n}\n"
	patchedTscreen  = "package tcell\n\nfunc (t *tScreen) Init() (err error) {\n\tdefer func() { rollback-canary(err) }()\n\treturn t.engage()\n}\n"
	upstreamCell    = "package tcell\n\n// pristine-canary\nfunc cell() {}\n"
	upstreamLicense = "pristine-canary license\n"
)

// importModuleCache returns a module cache holding example.com/tcell v1.0.0,
// seeded once from a file-system proxy so the script under test reads it
// with GOPROXY=off.
func importModuleCache(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	proxy := filepath.Join(t.TempDir(), "proxy")
	at := filepath.Join(proxy, "example.com", "tcell", "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"list":        "v1.0.0\n",
		"v1.0.0.info": `{"Version":"v1.0.0","Time":"2024-01-01T00:00:00Z"}`,
		"v1.0.0.mod":  "module example.com/tcell\n\ngo 1.18\n",
	} {
		if err := os.WriteFile(filepath.Join(at, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Create(filepath.Join(at, "v1.0.0.zip"))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, text := range map[string]string{"go.mod": "module example.com/tcell\n\ngo 1.18\n", "tscreen.go": upstreamTscreen, "cell.go": upstreamCell, "LICENSE": upstreamLicense} {
		w, err := z.Create("example.com/tcell@v1.0.0/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(t.TempDir(), "modcache")
	cmd := exec.Command("go", "mod", "download", "-json", "example.com/tcell@v1.0.0")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "GOMODCACHE="+cache, "GOPROXY=file://"+proxy, "GOSUMDB=off", "GOFLAGS=-modcacherw", "GOWORK=off", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("seed the module cache: %v: %s", err, out)
	}
	return cache
}

// importReplayRepo builds the 1127 runbrief-terra-on-v2 shape in miniature:
// one commit vendors the module with a patched tscreen.go alongside a
// product change (eba2fc69), the next copies the patched module into
// third_party/tcell, points a replace at it and edits vendor/modules.txt
// (cf134376). It returns the repository and its base.
func importReplayRepo(t *testing.T) (dir, base string) {
	t.Helper()
	dir = gitRepo(t, "main")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(files map[string]string) {
		t.Helper()
		for name, text := range files {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(map[string]string{
		"main.go": "package main\n\nfunc main() { run(1) }\n",
		"go.mod":  "module app\n\ngo 1.22\n\nrequire example.com/tcell v1.0.0\n",
	})
	git("add", ".")
	git("commit", "-m", "base")
	base = git("rev-parse", "HEAD")
	git("switch", "-c", "integration")
	write(map[string]string{
		"main.go":                             "package main\n\nfunc main() { run(2) }\n",
		"vendor/modules.txt":                  "# example.com/tcell v1.0.0\n## explicit; go 1.18\nexample.com/tcell\n",
		"vendor/example.com/tcell/tscreen.go": patchedTscreen,
		"vendor/example.com/tcell/cell.go":    upstreamCell,
		"vendor/example.com/tcell/LICENSE":    upstreamLicense,
	})
	git("add", ".")
	git("commit", "-m", "Fix transactional terminal initialization")
	write(map[string]string{
		"go.mod":                       "module app\n\ngo 1.22\n\nrequire example.com/tcell v1.0.0\n\nreplace example.com/tcell => ./third_party/tcell\n",
		"vendor/modules.txt":           "# example.com/tcell v1.0.0 => ./third_party/tcell\n## explicit; go 1.18\nexample.com/tcell\n# example.com/tcell => ./third_party/tcell\n",
		"third_party/tcell/go.mod":     "module example.com/tcell\n\ngo 1.18\n",
		"third_party/tcell/tscreen.go": patchedTscreen,
		"third_party/tcell/cell.go":    upstreamCell,
		"third_party/tcell/LICENSE":    upstreamLicense,
	})
	git("add", ".")
	git("commit", "-m", "Keep terminal initialization rollback in module builds")
	return dir, base
}

func runImportTrees(t *testing.T, dir, cache string, args ...string) string {
	t.Helper()
	script, err := filepath.Abs("../../skills/super-code/scripts/import-trees")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOMODCACHE="+cache, "GOFLAGS=-modcacherw")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("import-trees %v: %v", args, err)
	}
	return string(out)
}

func treesByRoot(t *testing.T, report string) map[string]ImportTree {
	t.Helper()
	trees, err := decodeImportTrees(report)
	if err != nil {
		t.Fatalf("decode %s: %v", report, err)
	}
	out := map[string]ImportTree{}
	for _, tr := range trees {
		out[tr.Root.String()] = tr
	}
	return out
}

func patchedNames(tr ImportTree) []string {
	var out []string
	for _, p := range tr.Patched {
		out = append(out, p.String())
	}
	return out
}

// The 1127 replay in miniature (sw-n892): the run's patch rode in the commit
// that imported the module, so the per-commit shape alone cannot see it; the
// offline reproduction against the module cache finds exactly the patched
// tscreen.go in both copies, plus the modules.txt the next commit edited, and
// every pristine file stays out. Without the cache the trees are unverified
// and only history speaks.
func TestImportTreesReplay1127(t *testing.T) {
	t.Parallel()
	cache := importModuleCache(t)
	dir, base := importReplayRepo(t)

	got := treesByRoot(t, runImportTrees(t, dir, cache, "trees", base, "HEAD", "vendor", "third_party"))
	vendor, tp := got["vendor"], got["third_party/tcell"]
	if len(got) != 2 || vendor.Source.String() != importGoVendor || tp.Source.String() != importGoModule {
		t.Fatalf("trees: %+v", got)
	}
	if !vendor.Verified || !tp.Verified {
		t.Fatalf("not verified: vendor %v, third_party/tcell %v", vendor.Verified, tp.Verified)
	}
	if want := []string{"vendor/example.com/tcell/tscreen.go", "vendor/modules.txt"}; !slices.Equal(patchedNames(vendor), want) {
		t.Errorf("vendor patched %v, want %v", patchedNames(vendor), want)
	}
	if want := []string{"third_party/tcell/tscreen.go"}; !slices.Equal(patchedNames(tp), want) {
		t.Errorf("third_party/tcell patched %v, want %v", patchedNames(tp), want)
	}
	if vendor.Files != 4 || tp.Files != 4 {
		t.Errorf("files: vendor %d, third_party/tcell %d", vendor.Files, tp.Files)
	}

	frames := filepath.Join(t.TempDir(), "frames")
	diff := runImportTrees(t, dir, cache, "diff", "--unified", "0", "--blobs", frames, base, "HEAD", "vendor", "third_party")
	if strings.Contains(diff, "pristine-canary") || !strings.Contains(diff, "diff --git a/vendor/example.com/tcell/tscreen.go b/vendor/example.com/tcell/tscreen.go") ||
		!strings.Contains(diff, "+\tdefer func() { rollback-canary(err) }()") {
		t.Fatalf("patched diff:\n%s", diff)
	}
	// tscreen.go is diffed against upstream, not added whole.
	if strings.Contains(diff, "+package tcell") {
		t.Errorf("tscreen.go was diffed as a whole file:\n%s", diff)
	}
	raw, err := os.ReadFile(frames)
	if err != nil || !strings.Contains(string(raw), " blob ") || !strings.Contains(string(raw), "func (t *tScreen) Init() error {") {
		t.Errorf("upstream baseline blob not framed: %v %q", err, raw)
	}

	// A declared patch joins the set; an empty cache leaves only history.
	declared := t.TempDir()
	if err := os.WriteFile(filepath.Join(declared, "task-t1.json"), []byte(`{"patched":["vendor/example.com/tcell/cell.go"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	got = treesByRoot(t, runImportTrees(t, dir, empty, "trees", "--declared-dir", declared, base, "HEAD", "vendor", "third_party"))
	vendor, tp = got["vendor"], got["third_party/tcell"]
	if vendor.Verified || tp.Verified {
		t.Fatal("verified without a module cache")
	}
	if want := []string{"vendor/example.com/tcell/cell.go", "vendor/modules.txt"}; !slices.Equal(patchedNames(vendor), want) {
		t.Errorf("unverified vendor patched %v, want %v", patchedNames(vendor), want)
	}
	if len(tp.Patched) != 0 {
		t.Errorf("unverified third_party/tcell patched %v, want none", patchedNames(tp))
	}
}

// Through the scope grader, the 1127 miniature grades the patched tscreen.go
// from its own hunk and a finding on it fails that hunk, not a summary.
func TestScopeGradesPatchedImportFiles(t *testing.T) {
	t.Parallel()
	cache := importModuleCache(t)
	dir, base := importReplayRepo(t)
	cmd, _ := scopePatchCmd(t, base)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOMODCACHE="+cache, "GOFLAGS=-modcacherw")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("scope patch: %v", err)
	}
	patch := string(raw)
	if strings.Contains(patch, "pristine-canary") {
		t.Fatalf("a pristine imported file entered the patch:\n%s", patch)
	}
	head := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	world := newGateWorld()
	first := shell.Observe(shell.Run("test-import-first"))
	receipt := shell.Observe(shell.Run("test-import-receipt"))
	wftest.Set(world, first, shell.Result{Stdout: patch})
	f4 := ReviewFinding{Path: "vendor/example.com/tcell/tscreen.go", Title: "module builds lose the terminal initialization rollback"}
	code := CodeResult{InvocationID: "code", Review: wf.Ref[FinalReview]{Path: "final-review.md"}, ReviewResult: &FinalReview{Findings: []ReviewFinding{f4}}}
	source, _ := json.Marshal(scopedReviewSource{Base: base, Head: head, ReviewSHA256: topScopeDigest(*code.ReviewResult)})
	wftest.Set(world, receipt, shell.Result{Stdout: string(source)})
	type Projection struct{}
	type Done struct{}
	d := wf.New("scope-test-import-patched")
	var out ScopeGradeInput
	project := wf.NewCompute[Projection](d, func(c wf.Ctx) (ScopeGradeInput, error) {
		return topScopeReview(c, first, receipt, code, ScopeGradeInput{Head: head}), nil
	}).Observes(first, receipt)
	end := project.To(wf.NewTerminal[Done](d, wf.Success), "project")
	project.Route(func(o ScopeGradeInput, _ wf.Ctx) wf.Edge[Projection] { out = o; return end }, end)
	wftest.New(d, wftest.WithWorld(world), wftest.WithTB(t)).Run(wftest.Resume())

	// go.mod and modules.txt are text the projector has no grammar for: their
	// hunks are unresolved, as any changed go.mod already is. Nothing else is.
	for _, h := range out.Current.Diff {
		if slices.Contains(out.UnresolvedIDs, h.ID) && h.Path != "go.mod" && h.Path != "vendor/modules.txt" {
			t.Errorf("unresolved hunk on %s", h.Path)
		}
	}
	var tscreen *ScopeGradeHunk
	for i, h := range out.Current.Diff {
		if h.Path == f4.Path {
			tscreen = &out.Current.Diff[i]
		}
		if strings.HasPrefix(h.Path, "vendor/example.com/tcell/cell.go") || strings.HasPrefix(h.Path, "third_party/tcell/cell.go") {
			t.Errorf("a pristine file projected: %+v", h)
		}
	}
	if tscreen == nil {
		t.Fatalf("tscreen.go did not project: %+v", out.Current.Diff)
	}
	findingID := "final-review:" + topScopeDigest(FindingKey(f4.Path, f4.Title))[:12]
	for _, m := range out.Mechanisms {
		if slices.Contains(m.FailureIDs, findingID) && m.ID != tscreen.ID {
			t.Errorf("f4 fails %s, want its own hunk %s", m.ID, tscreen.ID)
		}
	}
	if !importPatched([]ImportTree{{Root: form.MustParse[form.RepoPath]("vendor"), Patched: roots(f4.Path)}}, form.MustParse[form.RepoPath](f4.Path)) {
		t.Error("importPatched")
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

// The real 1127 run (runbrief-terra-on-v2), read-only, when
// SUPERAUTO_REPLAY_1127 names its repository: 621 changed files under the
// summarized roots, 616 pristine and out, and finding f4's tscreen.go in.
func TestImportTreesReplay1127Live(t *testing.T) {
	repo := os.Getenv("SUPERAUTO_REPLAY_1127")
	if repo == "" {
		t.Skip("SUPERAUTO_REPLAY_1127 is not set")
	}
	script, _ := filepath.Abs("../../skills/super-code/scripts/import-trees")
	cmd := exec.Command("bash", script, "trees", "eb35ea7f7d86f116fe244d2200bd4c4ddfd46ff0", "ce502d6", "vendor", "third_party")
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("import-trees: %v", err)
	}
	files, patched := 0, map[string]bool{}
	for _, tr := range treesByRoot(t, string(out)) {
		files += tr.Files
		for _, p := range tr.Patched {
			patched[p.String()] = true
		}
	}
	if files != 621 || len(patched) != 5 || files-len(patched) != 616 || !patched["vendor/github.com/gdamore/tcell/v2/tscreen.go"] {
		t.Fatalf("files %d, patched %v", files, patched)
	}
}
