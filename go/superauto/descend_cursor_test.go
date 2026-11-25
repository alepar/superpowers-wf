package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// cursorScript is the real descend-cursor, found from the package directory.
const cursorScript = "../../skills/super-design/scripts/descend-cursor"

// cursorIssue is one row of the stub `bd list --label sp:ROOT --all --json` dump.
type cursorIssue struct {
	ID       string
	Parent   string
	Type     string
	Status   string
	Labels   []string
	Depth    int
	Order    int
	NoMarker bool // omit the sp_depth/sp_order metadata
}

func (i cursorIssue) json() map[string]any {
	m := map[string]any{"id": i.ID, "issue_type": i.Type, "status": i.Status, "labels": i.Labels}
	if i.Parent != "" {
		m["parent"] = i.Parent
	}
	if !i.NoMarker && i.Depth > 0 {
		m["metadata"] = map[string]any{"sp_depth": i.Depth, "sp_order": i.Order}
	}
	return m
}

// cursorStubBD writes a stub bd into a new dir and returns that dir. It serves
// `bd show ROOT --json` and `bd list --label sp:ROOT --all --json --limit 0`
// from canned files under STUB_BD_DIR, and exits 1 for any other id.
func cursorStubBD(t *testing.T, root string, tree []cursorIssue) (binDir, dataDir string) {
	t.Helper()
	binDir, dataDir = t.TempDir(), t.TempDir()
	rows := make([]map[string]any, len(tree))
	for i, x := range tree {
		rows[i] = x.json()
	}
	list, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	show := fmt.Sprintf(`[{"id":%q,"issue_type":"epic","status":"open"}]`, root)
	for name, body := range map[string]string{"list.json": string(list), "show.json": show} {
		if err := os.WriteFile(filepath.Join(dataDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stub := `#!/usr/bin/env bash
set -u
case "${1:-}" in
show)
  [ "${2:-}" = "$STUB_BD_ROOT" ] || { echo "bd: no issue ${2:-}" >&2; exit 1; }
  cat "$STUB_BD_DIR/show.json" ;;
list)
  [ "$*" = "list --label sp:$STUB_BD_ROOT --all --json --limit 0" ] || { echo "stub bd: unexpected query: $*" >&2; exit 1; }
  cat "$STUB_BD_DIR/list.json" ;;
*) echo "stub bd: unexpected command: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	return binDir, dataDir
}

// runCursor runs the real script with PATH = binDir (plus the jq directory when
// withJQ) and returns stdout, stderr and the exit code.
func runCursor(t *testing.T, binDir, dataDir, root string, withJQ bool, args ...string) (string, string, int) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	path := binDir
	if withJQ {
		jq, err := exec.LookPath("jq")
		if err != nil {
			t.Skip("jq is not installed")
		}
		path += string(os.PathListSeparator) + filepath.Dir(jq)
	}
	cmd := exec.Command(bash, append([]string{cursorScript}, args...)...)
	cmd.Env = []string{"PATH=" + path, "STUB_BD_DIR=" + dataDir, "STUB_BD_ROOT=" + root, "HOME=" + t.TempDir()}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

func epic(id, parent string, depth, order int, labels ...string) cursorIssue {
	return cursorIssue{ID: id, Parent: parent, Type: "epic", Status: "open", Labels: labels, Depth: depth, Order: order}
}

func TestDescendCursor(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	const root = "p-1"
	rootRow := cursorIssue{ID: root, Type: "epic", Status: "open", Labels: []string{"sp:" + root}}
	leaf := func(id, parent string) cursorIssue {
		return cursorIssue{ID: id, Parent: parent, Type: "task", Status: "open", Labels: []string{"sp:" + root}}
	}
	// manyEpics is the root plus n designed epics under it (count = n + 1).
	manyEpics := func(n int) []cursorIssue {
		tree := []cursorIssue{rootRow}
		for i := 1; i <= n; i++ {
			tree = append(tree, epic(fmt.Sprintf("p-1.%d", i), root, 1, i, "sp:"+root))
		}
		return tree
	}

	cases := []struct {
		name string
		tree []cursorIssue
		want string
	}{
		{"one eligible epic at depth 1",
			[]cursorIssue{rootRow, leaf("p-1.1", root), epic("p-1.2", root, 1, 1, "sp:"+root, "sp:needs-design")},
			"next: p-1.2 · depth: 1 · count: 2 · tripwire: none"},
		{"coverage-created child derives depth without metadata",
			[]cursorIssue{rootRow, {ID: "p-1.2", Parent: root, Type: "epic", Status: "open", Labels: []string{"sp:" + root, "sp:needs-design"}, NoMarker: true}},
			"next: p-1.2 · depth: 1 · count: 2 · tripwire: none"},
		{"none eligible: every epic designed",
			[]cursorIssue{rootRow, epic("p-1.1", root, 1, 1, "sp:"+root), epic("p-1.1.1", "p-1.1", 2, 1, "sp:"+root)},
			"next: none · depth: 2 · count: 3 · tripwire: none"},
		{"none eligible: a flat tree",
			[]cursorIssue{rootRow, leaf("p-1.1", root)},
			"next: none · depth: 0 · count: 1 · tripwire: none"},
		{"a closed needs-design epic is not eligible",
			[]cursorIssue{rootRow, {ID: "p-1.1", Parent: root, Type: "epic", Status: "closed", Labels: []string{"sp:" + root, "sp:needs-design"}, Depth: 1, Order: 1}},
			"next: none · depth: 1 · count: 2 · tripwire: none"},
		{"lowest sp_order sibling first",
			[]cursorIssue{rootRow,
				epic("p-1.3", root, 1, 2, "sp:"+root, "sp:needs-design"),
				epic("p-1.2", root, 1, 1, "sp:"+root, "sp:needs-design")},
			"next: p-1.2 · depth: 1 · count: 3 · tripwire: none"},
		{"a later sibling waits while an earlier sibling's subtree has pending design",
			[]cursorIssue{rootRow,
				epic("p-1.1", root, 1, 1, "sp:"+root),
				epic("p-1.1.1", "p-1.1", 2, 1, "sp:"+root, "sp:needs-design"),
				epic("p-1.2", root, 1, 2, "sp:"+root, "sp:needs-design")},
			"next: p-1.1.1 · depth: 2 · count: 4 · tripwire: none"},
		{"eligible epic at depth 3 fires the tripwire",
			[]cursorIssue{rootRow,
				epic("p-1.1", root, 1, 1, "sp:"+root),
				epic("p-1.1.1", "p-1.1", 2, 1, "sp:"+root),
				epic("p-1.1.1.1", "p-1.1.1", 3, 1, "sp:"+root, "sp:needs-design")},
			"next: p-1.1.1.1 · depth: 3 · count: 4 · tripwire: fire"},
		{"count 10 does not fire", append(manyEpics(8), epic("p-1.9", root, 1, 9, "sp:"+root, "sp:needs-design")),
			"next: p-1.9 \u00b7 depth: 1 \u00b7 count: 10 \u00b7 tripwire: none"},
		{"count 11 fires", append(manyEpics(10), epic("p-1.11", root, 1, 11, "sp:"+root, "sp:needs-design")),
			"next: p-1.11 · depth: 1 · count: 12 · tripwire: fire"},
		{"count over 10 with nothing eligible does not fire", manyEpics(11),
			"next: none · depth: 1 · count: 12 · tripwire: none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin, data := cursorStubBD(t, root, tc.tree)
			out, errb, code := runCursor(t, bin, data, root, true, root)
			if code != 0 {
				t.Fatalf("exit %d, want 0 (stderr %q)", code, errb)
			}
			if got := strings.TrimSuffix(out, "\n"); got != tc.want {
				t.Errorf("stdout %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDescendCursorBadInput(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	const root = "p-1"
	bin, data := cursorStubBD(t, root, []cursorIssue{{ID: root, Type: "epic", Status: "open", Labels: []string{"sp:" + root}}})
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no argument", nil},
		{"two arguments", []string{root, "extra"}},
		{"unknown root id", []string{"nope-9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, errb, code := runCursor(t, bin, data, root, true, tc.args...)
			if code != 2 {
				t.Errorf("exit %d, want 2 (stdout %q, stderr %q)", code, out, errb)
			}
			if out != "" {
				t.Errorf("stdout %q, want empty on bad input", out)
			}
		})
	}
}

func TestDescendCursorWithoutJQ(t *testing.T) {
	t.Parallel()
	const root = "p-1"
	bin, data := cursorStubBD(t, root, []cursorIssue{{ID: root, Type: "epic", Status: "open", Labels: []string{"sp:" + root}}})
	out, errb, code := runCursor(t, bin, data, root, false, root)
	if code != 4 {
		t.Errorf("exit %d, want 4 (stdout %q, stderr %q)", code, out, errb)
	}
	if !strings.Contains(errb, "jq") {
		t.Errorf("stderr %q does not name jq", errb)
	}
}

// Review round 1, finding 1: a bead the run excluded from its descent (one
// carrying this root's label that is not under the root) is in the run's own
// exclusion list, written by cursorExcludeScript, and the real cursor skips
// it: it is never selected and does not hold back its siblings.
func TestDescendCursorSkipsTheRunsExcludedBeads(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq is not installed")
	}
	tree := []cursorIssue{
		epic("r", "", 0, 0, "sp:r"),
		epic("x.1", "x", 1, 1, "sp:r", "sp:needs-design"), // another epic's bead with a stale label
		epic("r.2", "r", 1, 2, "sp:r", "sp:needs-design"),
	}
	binDir, dataDir := cursorStubBD(t, "r", tree)
	list := filepath.Join(t.TempDir(), "records", cursorExcludedPath)
	run := func() string {
		cmd := exec.Command(bash, cursorScript, "r")
		cmd.Env = []string{"PATH=" + binDir + string(os.PathListSeparator) + filepath.Dir(jq), "STUB_BD_DIR=" + dataDir, "STUB_BD_ROOT=r", "HOME=" + t.TempDir(), "DESCEND_CURSOR_EXCLUDE=" + list}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("descend-cursor: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(); !strings.HasPrefix(got, "next: x.1 ") {
		t.Fatalf("with no exclusion list: %q, want the stale bead selected first", got)
	}
	for range 2 { // a replay appends nothing
		if out, err := exec.Command(bash, "-c", cursorExcludeScript, "cursor-exclude", list, "x.1").CombinedOutput(); err != nil {
			t.Fatalf("exclude: %v: %s", err, out)
		}
	}
	if raw, _ := os.ReadFile(list); string(raw) != "x.1\n" {
		t.Fatalf("exclusion list %q, want x.1 once", raw)
	}
	if got := run(); !strings.HasPrefix(got, "next: r.2 ") {
		t.Fatalf("with x.1 excluded: %q, want the run's own subepic r.2 selected", got)
	}
}
