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

func TestBuildCheckoutIsThisFork(t *testing.T) {
	bc, ok := Build()
	want, _ := filepath.Abs(filepath.Join("..", "..", "skills"))
	if !ok || bc.SkillsDir != want {
		t.Errorf("Build() = %+v, %v; want skills dir %s", bc, ok, want)
	}
}

func TestRegistrationsDoNotAdvertiseAssetRootParam(t *testing.T) {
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
	state := t.TempDir()
	cfg := wf.MainConfig{Adapters: wf.NewAdapters(), Binary: "super", Defs: []wf.Registration{registration(t, EntrySuperAuto)}}
	args := []string{"run", EntrySuperAuto, "--state-dir", state, "--workspace", ws, "--harness", "claude", "--assets", root, "--param", "goal=g", "--param", "suite-command=c"}
	var out, er bytes.Buffer
	code := wf.CLI(cfg, args, &out, &er)
	if code != 0 {
		return nil, code, er.String()
	}
	j := wf.FileJournal(state)
	id := wf.RunID(strings.TrimSpace(out.String()))
	unlock, err := j.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	records, err := j.Records(id)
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
