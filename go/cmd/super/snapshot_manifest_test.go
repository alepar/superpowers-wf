package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// round-1119 (r1-sol): a world whose .gitignore ignores .superpowers/ lost
// install's manifest on wf dev rewind, and install into the fork then refused
// every driver skill as not its own (exit 6). With super's SnapshotFiles the
// rewind carries the manifest byte for byte, and install into the fork
// succeeds.
func TestRewindForkKeepsTheInstallManifest(t *testing.T) {
	repo := gitRepo(t, false)
	var out, er bytes.Buffer
	if code := install([]string{"--into", repo}, &out, &er); code != 0 {
		t.Fatalf("install exit %d: %s", code, er.String())
	}
	gitignore := filepath.Join(repo, ".gitignore")
	ignore, _ := os.ReadFile(gitignore)
	if err := os.WriteFile(gitignore, append(ignore, []byte(".superpowers/\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=a@b", "-c", "user.name=a"}, args...)...)
		cmd.Dir = dir
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	run(repo, "add", "-A")
	run(repo, "commit", "-q", "-m", "skills installed; .superpowers/ ignored")
	if got := run(repo, "status", "--porcelain", "--ignored", "--", installManifest); !strings.HasPrefix(got, "!! ") {
		t.Fatalf("the fixture must ignore the manifest, as round 1119's world did: %q", got)
	}
	manifest, err := os.ReadFile(filepath.Join(repo, installManifest))
	if err != nil {
		t.Fatal(err)
	}

	// A one-agent run with world snapshots, in that repo, under super's own
	// declared SnapshotFiles.
	type (
		Work    struct{}
		Done    struct{}
		Stopped struct{}
	)
	d := wf.New("manifest-probe")
	a := wf.NewAgent[Work, string](d)
	done := wf.NewTerminal[Done](d, wf.Success)
	d.OnFailure(wf.Blocked, wf.NewTerminal[Stopped](d, wf.Stopped))
	a.Spec(wf.PromptText("work"), wf.Retry[Work](wf.Const(1), a.To(done, "stop")))
	edge := a.To(done, "done")
	a.Route(func(string, wf.Ctx) wf.Edge[Work] { return edge }, edge)
	reg := wf.NewAdapters()
	if err := reg.Register(git.Runtime(git.Config{})); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "state")
	cfg := wf.MainConfig{Defs: []wf.Registration{{Def: d}}, Adapters: reg, Binary: "super", DefaultStateDir: state, SnapshotFiles: config().SnapshotFiles}
	call := func(args ...string) string {
		t.Helper()
		var o, e bytes.Buffer
		if code := wf.CLI(cfg, args, &o, &e); code != 0 && code != 7 {
			t.Fatalf("%v exited %d: %s%s", args, code, o.String(), e.String())
		}
		return o.String() + e.String()
	}
	id := "manifest-probe-1"
	call("run", "manifest-probe", "--snapshots", "--workspace", repo, "--run-id", id)
	call("wf", "next", "0", "--run-id", id)

	seq := int64(-1)
	f, err := os.Open(filepath.Join(state, "runs", id, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var r wf.JournalRecord
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Kind == wf.JournalWorldSnapshot {
			seq = r.Seq
		}
	}
	f.Close()
	if seq < 0 {
		t.Fatal("the run took no world snapshot")
	}
	fork := filepath.Join(t.TempDir(), "rewind")
	call("wf", "dev", "rewind", "--to", strconv.FormatInt(seq, 10), "--out", fork, "--state-dir", state, "--workspace", repo, "--run-id", id)

	ws := filepath.Join(fork, "workspace")
	if got, err := os.ReadFile(filepath.Join(ws, installManifest)); err != nil || !bytes.Equal(got, manifest) {
		t.Fatalf("the fork's manifest is %q (%v), want the source's %d bytes", got, err, len(manifest))
	}
	out.Reset()
	er.Reset()
	if code := install([]string{"--into", ws}, &out, &er); code != 0 {
		t.Fatalf("install into the rewound fork exited %d: %s", code, er.String())
	}
}
