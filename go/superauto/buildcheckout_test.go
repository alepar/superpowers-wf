package superauto

// Owns: the BuildCheckout contract: locating and validating the checkout, and
// the skillsRoot, skillVersion and pluginRef derived from it.
// Does not: test the engine's param resolution beyond explicit-wins.

import (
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

func skillsRootSpecOf(t *testing.T, r wf.Registration) wf.ParamSpec {
	t.Helper()
	for _, p := range r.Params {
		if p.Name == SkillsRootParam {
			return p
		}
	}
	t.Fatalf("%s has no skillsRoot spec", r.Def.Name())
	return wf.ParamSpec{}
}

func TestSkillsRootDerived(t *testing.T) {
	bc, _ := Build()
	for _, r := range Registrations() {
		p := skillsRootSpecOf(t, r)
		if p.Required || p.Derive == nil || p.Source != "build checkout" {
			t.Errorf("%s: skillsRoot spec %+v, want derived from the build checkout", r.Def.Name(), p)
			continue
		}
		if got, err := p.Derive(wf.RunContext{}); err != nil || got != bc.SkillsDir {
			t.Errorf("%s: Derive = %q, %v; want %q", r.Def.Name(), got, err, bc.SkillsDir)
		}
	}
}

func TestSkillsRootRequiredWithoutCheckout(t *testing.T) {
	for _, r := range paramsWith(BuildCheckout{}, false) {
		if p := skillsRootSpecOf(t, r); !p.Required || p.Derive != nil {
			t.Errorf("%s: skillsRoot spec %+v, want required with no derivation", r.Def.Name(), p)
		}
	}
}

func TestExplicitSkillsRootWins(t *testing.T) {
	root := fakeCheckout(t, true, "9.9.9-test")
	got, code, er := derive(t, gitRepo(t, "trunk"), EntrySuperAuto, "goal=g", "suite-command=c", SkillsRootParam+"="+filepath.Join(root, "skills"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, er)
	}
	if want := filepath.Join(root, "skills"); got[SkillsRootParam] != want {
		t.Errorf("skillsRoot = %q, want the explicit %q", got[SkillsRootParam], want)
	}
}

func TestSkillVersionFollowsEffectiveRoot(t *testing.T) {
	ws := gitRepo(t, "trunk")
	root := fakeCheckout(t, true, "9.9.9-test")
	got, code, er := derive(t, ws, EntrySuperAuto, "goal=g", "suite-command=c", SkillsRootParam+"="+filepath.Join(root, "skills"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, er)
	}
	if got["skillVersion"] != "9.9.9-test" || got["pluginRef"] != "v9.9.9-test" || got["pluginRepo"] != DefaultPluginRepo {
		t.Errorf("explicit root: skillVersion %q pluginRef %q pluginRepo %q", got["skillVersion"], got["pluginRef"], got["pluginRepo"])
	}
	got, code, er = derive(t, ws, EntrySuperAuto, "goal=g", "suite-command=c")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, er)
	}
	if v := buildVersion(t); got["skillVersion"] != v || got["pluginRef"] != "v"+v {
		t.Errorf("derived root: skillVersion %q pluginRef %q, want %q", got["skillVersion"], got["pluginRef"], v)
	}
	// A root whose checkout has no plugin.json cannot give a version.
	bare := fakeCheckout(t, true, "")
	_, code, er = derive(t, ws, EntrySuperAuto, "goal=g", "suite-command=c", SkillsRootParam+"="+filepath.Join(bare, "skills"))
	if code != 2 || !strings.Contains(er, "cannot derive skillVersion (pass --param skillVersion=") {
		t.Errorf("no plugin.json: exit %d, stderr %q", code, er)
	}
}
