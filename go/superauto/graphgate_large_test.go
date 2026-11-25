package superauto

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// TestGateTreeScriptLargeTree runs the gate's tree read over a 300 KB tree,
// past the kernel's 128 KiB per-argument limit (spw-ccl): the dump reaches
// jq on stdin, so the read succeeds and the gate decodes every bead in id
// order.
func TestGateTreeScriptLargeTree(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	const n = 60
	var beads []map[string]any
	for i := n; i >= 1; i-- {
		beads = append(beads, map[string]any{
			"id": fmt.Sprintf("e.%02d", i), "title": fmt.Sprintf("task %d", i), "status": "open", "issue_type": "task",
			"labels": []string{"sp:e"}, "description": strings.Repeat("acceptance text ", 320),
			"dependencies": []map[string]string{{"depends_on_id": "e", "type": "parent-child"}},
		})
	}
	beads = append(beads, map[string]any{"id": "e", "title": "root", "status": "open", "issue_type": "epic", "labels": []string{"sp:e"}})
	tree, err := json.Marshal(beads)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) < 300_000 {
		t.Fatalf("the fixture tree is %d bytes, want at least 300 KB", len(tree))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tree.json"), tree, 0o644); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\n[ \"$1 $2 $3\" = 'list --label sp:e' ] || { echo \"unexpected bd $*\" >&2; exit 9; }\ncat '" + filepath.Join(dir, "tree.json") + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", gateTreeScript, "graph-gate-tree", "e", "linux", "amd64", "available", "")
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the tree read failed on a %d-byte tree: %v: %s", len(tree), err, stderr.String())
	}
	gt, err := parseGateDump(out)
	if err != nil {
		t.Fatal(err)
	}
	if gt.Root != "e" || len(gt.Beads) != n+1 || gt.Beads[0].ID != "e" || gt.Beads[1].ID != "e.01" || gt.Beads[n].ID != fmt.Sprintf("e.%02d", n) {
		t.Errorf("decoded root %q and %d beads (first %q), want root e and %d beads in id order", gt.Root, len(gt.Beads), gt.Beads[0].ID, n+1)
	}
}

// gateReadWorld answers the gate's tree read with result; it serves nothing else.
type gateReadWorld struct{ result shell.Result }

func (w gateReadWorld) Ops() []string { return []string{"shell.run"} }
func (w gateReadWorld) Read(_ string, d wf.ObservationDesc) (json.RawMessage, error) {
	if gateReadArgs(d) == nil {
		return nil, fmt.Errorf("unexpected read %v", d.Args)
	}
	return json.Marshal(w.result)
}
func (w gateReadWorld) Apply(string, wf.ExternalEffect) (json.RawMessage, error) {
	return nil, errors.New("no effects")
}
func (w gateReadWorld) Check(string, wf.ExternalEffect) (wf.EffectStatus, error) {
	return 0, errors.New("no effects")
}

// TestGateCheckFaultClasses drives a writer's graph-gate check through
// validate: a tree read that itself fails (the command exits non-zero, as
// jq did on an oversized argument) ends the attempt as Unavailable with a
// workflow-fault message, while a read that succeeds over a bead with
// malformed metadata is a refusal the writer can act on.
func TestGateCheckFaultClasses(t *testing.T) {
	t.Parallel()
	malformed, _ := json.Marshal(map[string]any{"root": "root", "os": "linux", "arch": "amd64", "network": "available", "devices": "",
		"tree": []map[string]any{{"id": "t", "title": "t", "status": "open", "issue_type": "task", "metadata": map[string]any{"sp_owns": "wrong"}}}})
	for _, tc := range []struct {
		name      string
		read      shell.Result
		class     wf.OutcomeClass
		want, not string
	}{
		{"the read fails", shell.Result{Exit: 126, Stderr: "graph-gate-tree: line 3: /usr/bin/jq: Argument list too long"}, wf.Unavailable,
			"the graph gate could not run: graph gate: the tree read exited 126: graph-gate-tree: line 3: /usr/bin/jq: Argument list too long; this is not your result's fault; tell your coordinator", ""},
		{"the tree's metadata is malformed", shell.Result{Stdout: string(malformed)}, wf.Refused,
			"sp_owns", "could not run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := wf.New("gate-check-class")
			a := wf.NewAgent[resultAsk, designPlan](d)
			end := wf.NewTerminal[resultAccepted](d, wf.Success)
			dead := wf.NewTerminal[resultDead](d, wf.Stopped)
			a.Spec(wf.PromptText("answer"), wf.Retry[resultAsk](wf.Const(1), a.To(dead, "refused")).
				OnClass(wf.Unavailable, a.To(dead, "unavailable")),
				graphGateCheck(boundEpic[designPlan], nil, designPlan{EpicID: "root"}))
			a.Then(a.To(end, "accepted"))
			h := newHarness(t, d, skillsRootDir(t), gateReadWorld{tc.read})
			run := h.run(d, map[string]string{"workdir": "/work", "epicId": "root", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})
			ins := h.next(run)
			if len(ins) != 1 {
				t.Fatalf("expected one agent: %v", ins)
			}
			out, _ := json.Marshal(designPlan{EpicID: "root"})
			res, err := h.e.(*wf.Engine).Validate(run, ins[0].Name, wf.Submission{Token: ins[0].Token, Child: ins[0].Child, Output: out})
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(res.Refusal, "\n")
			if res.Class != tc.class || !strings.Contains(got, tc.want) || tc.not != "" && strings.Contains(got, tc.not) {
				t.Errorf("class %v, refusal %q; want class %v with %q", res.Class, got, tc.class, tc.want)
			}
		})
	}
}
