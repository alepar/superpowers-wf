package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Round 2 of the kept-owner dependencies, on a real bd: the owner must be
// in the epic's tree by parent (not by run label), paths are compared
// normalised, an existing edge of another type does not stand in for the
// blocks edge, a cycle bd refuses is already-ordered and never fails the
// script, a retry whose gate is gone still reconciles the edges, and an
// adopted kept bead (keptReconcileScript) gets them too.

type realBd struct {
	t   *testing.T
	dir string
}

func newRealBd(t *testing.T) *realBd {
	t.Helper()
	for _, tool := range []string{"bd", "jq", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	r := &realBd{t, t.TempDir()}
	r.run("git", "init", "-q")
	r.run("bd", "init", "--quiet", "--prefix", "tl")
	return r
}

func (r *realBd) run(name string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = r.dir
	out, err := cmd.Output()
	if err != nil {
		var stderr string
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		r.t.Fatalf("%s %v: %v: %s%s", name, args, err, out, stderr)
	}
	return string(out)
}

// create files a bead and returns its id; files, when given, are its
// sp_size files.
func (r *realBd) create(title, parent, labels, desc string, files ...string) string {
	r.t.Helper()
	args := []string{"create", title, "--json", "--description", desc}
	if parent != "" {
		args = append(args, "--parent", parent)
	}
	if labels != "" {
		args = append(args, "--labels", labels)
	}
	if files != nil {
		meta, _ := json.Marshal(map[string]any{"sp_size": TaskSize{Files: files, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}})
		p := filepath.Join(r.t.TempDir(), "meta.json")
		if err := os.WriteFile(p, meta, 0o644); err != nil {
			r.t.Fatal(err)
		}
		args = append(args, "--metadata", "@"+p)
	}
	var b struct{ ID string }
	if err := json.Unmarshal([]byte(r.run("bd", args...)), &b); err != nil || b.ID == "" {
		r.t.Fatalf("create %q: %v", title, err)
	}
	return b.ID
}

// blockers are the ids id depends on by a blocks edge.
func (r *realBd) blockers(id string) []string {
	r.t.Helper()
	var deps []struct {
		ID   string `json:"id"`
		Type string `json:"dependency_type"`
	}
	_ = json.Unmarshal([]byte(r.run("bd", "dep", "list", id, "--json")), &deps)
	var out []string
	for _, d := range deps {
		if d.Type == "blocks" {
			out = append(out, d.ID)
		}
	}
	slices.Sort(out)
	return out
}

func (r *realBd) script(stdin, script string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("bash", append([]string{"-c", script}, args...)...)
	cmd.Dir = r.dir
	cmd.Stdin = strings.NewReader(stdin)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatalf("script exited: %v: %s%s", err, out, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

// ownerWorld is an epic E whose tree owns display.go (one task directly, one
// under a sub-epic), another epic's task carrying E's run label, and an
// owner already ordered after the kept bead through a middle task.
type ownerWorld struct {
	*realBd
	epic, direct, nested, foreign, relates, chained string
	want                                            []string
}

func newOwnerWorld(t *testing.T, kept func(r *realBd, epic string) string) (*ownerWorld, string) {
	r := newRealBd(t)
	w := &ownerWorld{realBd: r}
	w.epic = r.create("E", "", "", "")
	sub := r.create("E.sub", w.epic, "sp:"+w.epic, "")
	other := r.create("OTHER", "", "", "")
	w.direct = r.create("tcell adapter", w.epic, "sp:"+w.epic, "creates it", "internal/tty/display.go")
	w.nested = r.create("glyph table", sub, "sp:"+w.epic, "nested", "./internal/tty//display.go")
	w.foreign = r.create("other epic's task", other, "sp:"+w.epic, "foreign", "internal/tty/display.go")
	w.relates = r.create("related task", w.epic, "sp:"+w.epic, "relates", "internal/tty/display.go")
	w.chained = r.create("chained owner", w.epic, "sp:"+w.epic, "chained", "internal/tty/display.go")
	w.want = []string{w.direct, w.nested, w.relates, w.chained}
	slices.Sort(w.want)
	if kept == nil { // the kept bead is filed by the script under test
		return w, ""
	}
	k := kept(r, w.epic)
	middle := r.create("middle", w.epic, "sp:"+w.epic, "middle")
	r.run("bd", "dep", "add", middle, k)         // middle waits on the kept bead
	r.run("bd", "dep", "add", w.chained, middle) // the owner waits on middle
	r.run("bd", "dep", "add", k, w.relates, "--type", "related")
	w.want = []string{w.direct, w.nested, w.relates}
	slices.Sort(w.want)
	return w, k
}

func TestOwnerDepsOnARealBd(t *testing.T) {
	t.Parallel()
	size := `{"files":["./internal/tty/display.go"],"criteria":1,"interfaces":[],"open_questions":[]}`
	t.Run("filed (create)", func(t *testing.T) {
		w, _ := newOwnerWorld(t, nil)
		k := w.script(keptStdin(size, "colour-mode glyphs\nentry: cccccccccccc seq: 1"), keptCreateScript, "ledger-kept", "bd/sp:"+w.epic+"/ledger-kept: t", "ledger-kept: t", w.epic, "cccccccccccc", "1")
		if got := w.blockers(k); !slices.Equal(got, w.want) {
			t.Errorf("filed kept bead blocked by %v, want %v (every in-tree owner; never the foreign task)", got, w.want)
		}
		// A replay adds nothing and does not fail.
		w.script(keptStdin(size, "colour-mode glyphs\nentry: cccccccccccc seq: 1"), keptCreateScript, "ledger-kept", "bd/sp:"+w.epic+"/ledger-kept: t", "ledger-kept: t", w.epic, "cccccccccccc", "1")
		if got := w.blockers(k); !slices.Equal(got, w.want) {
			t.Errorf("after a replay: blocked by %v, want %v", got, w.want)
		}
	})
	t.Run("a person's brief, finished", func(t *testing.T) {
		w, k := newOwnerWorld(t, func(r *realBd, epic string) string {
			return r.create("ledger-kept: [k1] dddddddddddd [Should-fix] internal/tty/display.go:3", epic, "sp:"+epic, "kept\nentry: dddddddddddd seq: 1", "./internal/tty/display.go")
		})
		w.script(`{"sp_size":`+size+`}`, keptBriefFinishScript, "kept-brief-finish", k, w.epic, "true")
		if got := w.blockers(k); !slices.Equal(got, w.want) {
			t.Errorf("finished kept bead blocked by %v, want %v", got, w.want)
		}
	})
	t.Run("adopted kept bead (reconcile)", func(t *testing.T) {
		w, k := newOwnerWorld(t, func(r *realBd, epic string) string {
			return r.create("ledger-kept: [k1] aaaaaaaaaaaa [Should-fix] internal/tty/display.go:3", epic, "sp:"+epic, "kept\nentry: aaaaaaaaaaaa seq: 1", "./internal/tty/display.go")
		})
		w.script(size, keptReconcileScript, "ledger-kept-size", k, w.epic)
		if got := w.blockers(k); !slices.Equal(got, w.want) {
			t.Errorf("kept bead blocked by %v, want %v (direct, nested, relates; never the foreign or the chained owner)", got, w.want)
		}
	})
	t.Run("brief retried after its gate came off", func(t *testing.T) {
		w, k := newOwnerWorld(t, func(r *realBd, epic string) string {
			// The first pass wrote the brief and dropped needs-brief, then
			// failed before the edges.
			return r.create("ledger-kept: [k1] bbbbbbbbbbbb [Should-fix] internal/tty/display.go:3", epic, "sp:"+epic, "briefed\nentry: bbbbbbbbbbbb seq: 1", "./internal/tty/display.go")
		})
		in := `{"admitted":{"description":"x","sp_size":null,"labels":[]},"description":"briefed","size":` + size + `}`
		w.script(in, keptBriefWriteScript, "kept-brief", k, w.epic)
		if got := w.blockers(k); !slices.Equal(got, w.want) {
			t.Errorf("retried brief left the kept bead blocked by %v, want %v", got, w.want)
		}
	})
}

// Final round, on a real bd: the kept bead itself must be in the epic's tree
// (a bead moved to another epic keeps its run label and gets no edges); only
// a related edge gives way to the blocks edge, any other type is left alone;
// the tree is walked through bd, so an unlabelled intermediate parent does
// not hide an owner below it.
func TestOwnerDepsFinalRoundOnARealBd(t *testing.T) {
	t.Parallel()
	size := `{"files":["internal/tty/display.go"],"criteria":1,"interfaces":[],"open_questions":[]}`
	t.Run("a kept bead moved to another epic", func(t *testing.T) {
		r := newRealBd(t)
		epic, other := r.create("E", "", "", ""), r.create("OTHER", "", "", "")
		owner := r.create("tcell adapter", epic, "sp:"+epic, "creates it", "internal/tty/display.go")
		k := r.create("ledger-kept: [k1] eeeeeeeeeeee [Should-fix] internal/tty/display.go:3", other, "sp:"+epic, "kept\nentry: eeeeeeeeeeee seq: 1", "internal/tty/display.go")
		r.run("bd", "dep", "add", k, owner, "--type", "related")
		r.script(`{"sp_size":`+size+`}`, keptBriefFinishScript, "kept-brief-finish", k, epic, "true")
		if got := r.blockers(k); len(got) != 0 {
			t.Errorf("a kept bead outside the epic's tree got blocks edges %v", got)
		}
		if types := r.depTypes(k); types[owner] != "related" {
			t.Errorf("its related link became %q", types[owner])
		}
	})
	t.Run("an edge of another type than related", func(t *testing.T) {
		r := newRealBd(t)
		epic := r.create("E", "", "", "")
		owner := r.create("tcell adapter", epic, "sp:"+epic, "creates it", "internal/tty/display.go")
		k := r.create("ledger-kept: [k1] ffffffffffff [Should-fix] internal/tty/display.go:3", epic, "sp:"+epic, "kept\nentry: ffffffffffff seq: 1", "internal/tty/display.go")
		r.run("bd", "dep", "add", k, owner, "--type", "discovered-from")
		r.script(`{"sp_size":`+size+`}`, keptBriefFinishScript, "kept-brief-finish", k, epic, "true")
		if types := r.depTypes(k); types[owner] != "discovered-from" {
			t.Errorf("the discovered-from edge became %q, want it left alone", types[owner])
		}
	})
	t.Run("an owner below an unlabelled parent", func(t *testing.T) {
		r := newRealBd(t)
		epic := r.create("E", "", "", "")
		mid := r.create("unlabelled group", epic, "", "")
		owner := r.create("glyph table", mid, "sp:"+epic, "nested", "internal/tty/display.go")
		k := r.create("ledger-kept: [k1] 111111111111 [Should-fix] internal/tty/display.go:3", epic, "sp:"+epic, "kept\nentry: 111111111111 seq: 1", "internal/tty/display.go")
		r.script(`{"sp_size":`+size+`}`, keptBriefFinishScript, "kept-brief-finish", k, epic, "true")
		if got := r.blockers(k); !slices.Equal(got, []string{owner}) {
			t.Errorf("blocked by %v, want [%s] (the owner under an unlabelled parent)", got, owner)
		}
	})
}

// The path normaliser compares repository paths as one: ./ and empty
// components drop out, nothing else changes.
func TestKeptPathNormaliser(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}
	for in, want := range map[string]string{
		"a": "a", "./a": "a", ".//a": "a", "././a": "a", "a//b": "a/b", "a/./b": "a/b",
		"internal/tty//display.go": "internal/tty/display.go", "a/b/": "a/b", "../a": "../a", ".a/b": ".a/b",
	} {
		out, err := exec.Command("jq", "-n", "-r", "--arg", "p", in, keptPathNormJQ+` $p | norm`).Output()
		if got := strings.TrimSpace(string(out)); err != nil || got != want {
			t.Errorf("norm(%q) = %q (%v), want %q", in, got, err, want)
		}
	}
}

// depTypes are id's dependencies by target, with their types.
func (r *realBd) depTypes(id string) map[string]string {
	r.t.Helper()
	var deps []struct {
		ID   string `json:"id"`
		Type string `json:"dependency_type"`
	}
	_ = json.Unmarshal([]byte(r.run("bd", "dep", "list", id, "--json")), &deps)
	out := map[string]string{}
	for _, d := range deps {
		out[d.ID] = d.Type
	}
	return out
}
