package main

import (
	"bytes"
	"slices"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

func TestConfigWiresDetachedRunner(t *testing.T) {
	cfg := config()
	if cfg.EffectRunner == nil {
		t.Error("config has no EffectRunner")
	}
	if cfg.Extra[shell.DetachedVerb] == nil {
		t.Errorf("Extra has no %s verb", shell.DetachedVerb)
	}
	var names []string
	for _, r := range cfg.Defs {
		names = append(names, r.Def.Name())
	}
	if want := []string{"superauto", "supercode", "superdesign", "superroast"}; cfg.Binary != "super" || !slices.Equal(names, want) {
		t.Errorf("config = binary %q over %v; want super over %v", cfg.Binary, names, want)
	}
	if cfg.Extra[installVerb] == nil {
		t.Errorf("Extra has no %s verb", installVerb)
	}
}

func TestLintAndGraphOverTheEntries(t *testing.T) {
	var out, er bytes.Buffer
	if code := wf.CLI(config(), []string{"graph", "superauto"}, &out, &er); code != 0 {
		t.Fatalf("graph exited %d: %s", code, er.String())
	}
	if want := superauto.Definition().Render(); out.String() != want {
		t.Errorf("graph differs from superauto's render:\n%s\nwant:\n%s", out.String(), want)
	}
	out.Reset()
	if code := wf.CLI(config(), []string{"lint"}, &out, &er); code != 0 {
		t.Fatalf("lint exited %d: %s", code, er.String())
	}
	for _, name := range []string{"superauto", "supercode", "superdesign", "superroast"} {
		if !bytes.Contains(out.Bytes(), []byte("lint "+name+": ok\n")) {
			t.Errorf("lint output lacks %s: %q", name, out.String())
		}
	}
}
