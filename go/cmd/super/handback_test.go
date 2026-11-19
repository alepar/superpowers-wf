package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// A text next on an ended run is followed by the handback's path and its own
// records: and report: lines when the run delivered one for its own records
// directory; never on --json, never without a handback, never for a handback
// naming another records directory.
func TestEndedNextPointsAtTheHandback(t *testing.T) {
	type (
		Start struct{}
		End   struct{}
	)
	d := wf.New(superauto.EntrySuperCode)
	slug := d.Param("slug")
	d.RunKey(slug)
	start := wf.NewCompute[Start, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	end := wf.NewTerminal[End](d, wf.Success)
	next := start.To(end, "done")
	start.Route(func(bool, wf.Ctx) wf.Edge[Start] { return next }, next)
	state := filepath.Join(t.TempDir(), "state")
	cfg := wf.MainConfig{Defs: []wf.Registration{{Def: d}}, Binary: "super", DefaultStateDir: state}
	ws := t.TempDir()
	call := func(args ...string) (string, int) {
		var out, er bytes.Buffer
		code := cli(cfg, args, &out, &er)
		return out.String(), code
	}
	var id string
	if out, code := call("run", superauto.EntrySuperCode, "--param", "slug=x", "--workspace", ws); code != 0 {
		t.Fatalf("run exited %d: %s", code, out)
	} else {
		id = strings.TrimSpace(strings.Split(strings.TrimSpace(out), "\n")[0])
	}
	if out, code := call("wf", "next", "0"); code != endedExit || strings.Contains(out, "handback: ") {
		t.Fatalf("wf next with no handback: exit %d:\n%s\nwant %d and no handback line", code, out, endedExit)
	}

	records, err := filepath.Abs(filepath.Join(state, "runs", id, "records"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatal(err)
	}
	handback := filepath.Join(records, superauto.HandbackPath)
	write := func(dir string) {
		body := "Run summary.\n\nrecords: " + dir + "\nreport: " + dir + "/" + superauto.ReportPath + "\n"
		if err := os.WriteFile(handback, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(records)
	want := "handback: " + handback + "\nrecords: " + records + "\nreport: " + records + "/" + superauto.ReportPath + "\n"
	for _, args := range [][]string{{"wf", "next", "0"}, {"wf", "next", "--state-dir", state, "--run-id", id, "0"}, {"wf", "next", "--state-dir=" + state, "0"}} {
		out, code := call(args...)
		if code != endedExit || !strings.Contains(out, "ended: ") || !strings.Contains(out, want) {
			t.Errorf("%v: exit %d:\n%s\nwant the ended instruction followed by\n%s", args, code, out, want)
		}
	}
	if out, _ := call("wf", "next", "0", "--json"); strings.Contains(out, "handback: ") {
		t.Errorf("wf next --json printed the handback lines:\n%s", out)
	}

	write(t.TempDir()) // a predecessor's handback, carried over
	if out, _ := call("wf", "next", "0"); strings.Contains(out, "handback: ") {
		t.Errorf("a handback naming another records directory was pointed at:\n%s", out)
	}
}
