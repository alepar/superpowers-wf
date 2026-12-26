package superauto

// Owns: the BuildCheckout contract: locating and validating the checkout, and
// the definition asset root and its version metadata.
// Does not: test the engine's param resolution beyond explicit-wins.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// fakeCheckout writes a minimal checkout under a temp dir and returns its root.
func fakeCheckout(t *testing.T, withDesign bool, version string) string {
	t.Helper()
	root := t.TempDir()
	dirs := []string{"skills/super-code/scripts", ".claude-plugin"}
	if withDesign {
		dirs = append(dirs, "skills/super-design")
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if version != "" {
		pj := `{"version":"` + version + `"}`
		if err := os.WriteFile(filepath.Join(root, ".claude-plugin", "plugin.json"), []byte(pj), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestLocateCheckout(t *testing.T) {
	t.Parallel()
	root := fakeCheckout(t, true, "")
	file := filepath.Join(root, "go", "superauto", "skills.go")
	bc, ok := locateCheckout(file)
	if !ok || bc.Dir != root || bc.SkillsDir != filepath.Join(root, "skills") {
		t.Errorf("locateCheckout(%s) = %+v, %v", file, bc, ok)
	}
	if _, ok := locateCheckout(filepath.Join(fakeCheckout(t, false, ""), "go", "superauto", "skills.go")); ok {
		t.Error("a checkout without skills/super-design was accepted")
	}
	if _, ok := locateCheckout("github.com/alepar/superpowers-wf/go/superauto/skills.go"); ok {
		t.Error("a relative (-trimpath) file was accepted")
	}
}

func TestResolveCheckoutPrefersExecutableAssets(t *testing.T) {
	t.Parallel()
	callerRoot := fakeCheckout(t, true, "1.0.0-caller")
	callerFile := filepath.Join(callerRoot, "go", "superauto", "skills.go")

	repo := t.TempDir()
	binPath := filepath.Join(repo, ".superpowers", "bin", "super")
	assetsDir := filepath.Join(repo, ".superpowers", "assets")
	for _, d := range []string{
		filepath.Dir(binPath),
		filepath.Join(assetsDir, "skills", "super-code", "scripts"),
		filepath.Join(assetsDir, "skills", "super-design"),
		filepath.Join(assetsDir, ".claude-plugin"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(binPath, []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, ".claude-plugin", "plugin.json"), []byte(`{"version":"2.3.4-installed"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Executable with sibling ../assets/skills wins over callerFile.
	bc, ok := resolveCheckout(binPath, callerFile)
	if !ok || bc.Dir != assetsDir || bc.SkillsDir != filepath.Join(assetsDir, "skills") {
		t.Fatalf("resolveCheckout(installed exe) = %+v, %v; want %s", bc, ok, assetsDir)
	}
	if v, err := checkoutVersion(bc.SkillsDir); err != nil || v != "2.3.4-installed" {
		t.Fatalf("checkoutVersion(installed assets) = %q, %v; want 2.3.4-installed", v, err)
	}

	// 2. Symlinked executable resolves through EvalSymlinks to installed assets.
	linkPath := filepath.Join(t.TempDir(), "super-link")
	if err := os.Symlink(binPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if bcLink, okLink := resolveCheckout(linkPath, callerFile); !okLink || bcLink.Dir != assetsDir {
		t.Fatalf("resolveCheckout(symlinked exe) = %+v, %v; want %s", bcLink, okLink, assetsDir)
	}

	// 3. Even after deleting callerRoot, installed exe continues resolving its own assets.
	if err := os.RemoveAll(callerRoot); err != nil {
		t.Fatal(err)
	}
	if bcGone, okGone := resolveCheckout(binPath, callerFile); !okGone || bcGone.Dir != assetsDir {
		t.Fatalf("resolveCheckout after deleting build checkout = %+v, %v; want %s", bcGone, okGone, assetsDir)
	}

	// 4. Executable without sibling ../assets/skills falls back to callerFile.
	freshCaller := fakeCheckout(t, true, "3.0.0-dev")
	freshFile := filepath.Join(freshCaller, "go", "superauto", "skills.go")
	cacheExe := filepath.Join(t.TempDir(), "go-build", "superauto.test")
	if bcFallback, okFallback := resolveCheckout(cacheExe, freshFile); !okFallback || bcFallback.Dir != freshCaller {
		t.Fatalf("resolveCheckout(cache exe) = %+v, %v; want fallback %s", bcFallback, okFallback, freshCaller)
	}
}

func TestBuildCheckoutIsThisFork(t *testing.T) {
	t.Parallel()
	bc, ok := Build()
	want, _ := filepath.Abs(filepath.Join("..", "..", "skills"))
	if !ok || bc.SkillsDir != want {
		t.Errorf("Build() = %+v, %v; want skills dir %s", bc, ok, want)
	}
}

func TestRegistrationsDoNotAdvertiseAssetRootParam(t *testing.T) {
	t.Parallel()
	for _, r := range paramsWith(BuildCheckout{}, false) {
		for _, p := range r.Params {
			if p.Name == "skillsRoot" || p.Name == "assets" {
				t.Errorf("%s advertises asset root as parameter: %s", r.Def.Name(), p.Name)
			}
		}
	}
}

func deriveWithAssets(t *testing.T, ws, root string) (map[string]string, int, string) {
	t.Helper()
	isolate(t)
	state := t.TempDir()
	cfg := wf.MainConfig{Adapters: wf.NewAdapters(), Binary: "super", Defs: []wf.Registration{registration(t, EntrySuperAuto)}}
	args := []string{"run", EntrySuperAuto, "--state-dir", state, "--workspace", ws, "--harness", "claude", "--assets", root, "--param", "goal=g", "--param", "suite-command=c"}
	var out, er bytes.Buffer
	code := wf.CLI(cfg, args, &out, &er)
	if code != 0 {
		return nil, code, er.String()
	}
	id := wf.RunID(strings.TrimSpace(out.String()))
	records, err := wf.ReadJournal(state, id)
	if err != nil || len(records) == 0 {
		t.Fatalf("records: %v", err)
	}
	var started wf.RunStartedData
	if err := json.Unmarshal(records[0].Data, &started); err != nil {
		t.Fatal(err)
	}
	return started.Params, 0, ""
}

func TestSkillVersionFollowsEffectiveAssets(t *testing.T) {
	t.Parallel()
	ws := gitRepo(t, "trunk")
	root := fakeCheckout(t, true, "9.9.9-test")
	if err := os.CopyFS(filepath.Join(root, "skills"), os.DirFS(fixtureAssets(t))); err != nil {
		t.Fatal(err)
	}
	got, code, er := deriveWithAssets(t, ws, filepath.Join(root, "skills"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, er)
	}
	if got["skillVersion"] != "9.9.9-test" || got["pluginRef"] != "v9.9.9-test" || got["pluginRepo"] != DefaultPluginRepo {
		t.Fatalf("wrong asset metadata: %v", got)
	}
	for _, key := range []string{"skillsRoot", "assets"} {
		if _, ok := got[key]; ok {
			t.Errorf("asset root journaled as param %s", key)
		}
	}
	got, code, er = derive(t, ws, EntrySuperAuto, "goal=g", "suite-command=c")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, er)
	}
	if v := buildVersion(t); got["skillVersion"] != v || got["pluginRef"] != "v"+v {
		t.Errorf("default asset metadata: %v, want %s", got, v)
	}
	bare := fakeCheckout(t, true, "")
	if err := os.CopyFS(filepath.Join(bare, "skills"), os.DirFS(fixtureAssets(t))); err != nil {
		t.Fatal(err)
	}
	_, code, er = deriveWithAssets(t, ws, filepath.Join(bare, "skills"))
	if code != 2 || !strings.Contains(er, "cannot derive skillVersion (pass --param skillVersion=") {
		t.Errorf("missing asset metadata: exit%d %s", code, er)
	}
}
