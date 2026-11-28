package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Only artifacts produced by the nested child's recognized commands are visible.
// This augments the parent's fixture without replacing its tracker/suite effects.
type checkerNestedFiles struct {
	assets string
	files  codeSnapshotFiles
	dirs   map[string]bool
}

func newCheckerNestedFiles(assets string) *checkerNestedFiles {
	return &checkerNestedFiles{assets: assets, files: codeSnapshotFiles{}, dirs: map[string]bool{}}
}

func (f *checkerNestedFiles) apply(e wf.ExternalEffect) {
	if e.Adapter != "shell" || e.Op != "run" {
		return
	}
	var argv []string
	raw, _ := json.Marshal(e.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if len(argv) < 2 || argv[0] != "bash" {
		return
	}
	flag := func(name string) string {
		for i := 2; i+1 < len(argv); i++ {
			if argv[i] == name {
				return argv[i+1]
			}
		}
		return ""
	}
	stdin, _ := e.Args["stdin"].(string)
	payload := []byte(stdin)
	if argv[1] == filepath.Join(f.assets, "super-roast/scripts/assemble-args") {
		out := flag("--out")
		if out == "" {
			return
		}
		round, _ := strconv.Atoi(flag("--iteration"))
		mode := RoastMode(flag("--mode"))
		roster := []string{"correctness"}
		if mode == ModeDesign {
			roster = []string{DesignLenses[0]}
		}
		var readiness map[string]any
		_ = json.Unmarshal(payload, &readiness)
		args := roastFixtureArgs(RoastInput{Mode: mode, Iteration: round}, roster, readiness)
		args["priorReport"] = string(f.files[flag("--prior-report")])
		f.files[out], _ = json.Marshal(args)
		if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			panic(err)
		}
		if err := os.WriteFile(out, f.files[out], 0o600); err != nil {
			panic(err)
		}
		return
	}
	if len(argv) >= 5 && argv[1] == "-c" && argv[2] == roastWriteFindingsScript && argv[3] == "roast-write-findings" {
		dir := filepath.Clean(argv[4])
		f.dirs[dir] = true
		for p := range f.files {
			if filepath.Dir(p) == dir && strings.HasPrefix(filepath.Base(p), "f") && strings.HasSuffix(p, ".json") {
				delete(f.files, p)
			}
		}
		for _, line := range strings.Split(string(payload), "\n") {
			id, body, ok := strings.Cut(line, "\t")
			if ok && id != "" {
				f.files[filepath.Join(dir, id+".json")] = []byte(body)
			}
		}
		return
	}
	if len(argv) == 9 && argv[1] == "-c" && argv[2] == roastWriteReportScript && argv[3] == "roast-write-report" {
		// The typed result's line, the view's line, then the markdown.
		result, rest, ok := strings.Cut(string(payload), "\n")
		view, markdown, ok2 := strings.Cut(rest, "\n")
		if ok && ok2 {
			f.files[argv[4]] = []byte(markdown)
			f.files[argv[5]] = []byte(result)
			f.files[argv[6]] = []byte(view + "\n")
		}
		return
	}
	f.files.apply(e)
}

func (f *checkerNestedFiles) read(d wf.ObservationDesc) (json.RawMessage, bool) {
	if d.Adapter == "shell" && d.Op == "run" {
		var argv []string
		raw, _ := json.Marshal(d.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		path := ""
		if len(argv) == 2 && argv[0] == "cat" {
			path = argv[1]
		}
		if len(argv) == 5 && argv[0] == "bash" && argv[1] == "-c" && argv[2] == receiptReadScript {
			path = argv[4]
		}
		if len(argv) == 5 && argv[0] == "bash" && argv[1] == "-c" && argv[2] == progressFileReadScript {
			// A progress ledger read: the file, or missing (exit 3).
			r := wf.RunResult{Exit: 3}
			if data, ok := f.files[argv[4]]; ok {
				r = wf.RunResult{Stdout: string(data)}
			}
			raw, _ := json.Marshal(r)
			return raw, true
		}
		if data, ok := f.files[path]; ok {
			raw, _ := json.Marshal(wf.RunResult{Stdout: string(data)})
			return raw, true
		}
	}
	if d.Adapter != "fsx" {
		return nil, false
	}
	path, _ := d.Args["path"].(string)
	switch d.Op {
	case "read_json":
		data, ok := f.files[path]
		if !ok {
			return nil, false
		}
		var value any
		if json.Unmarshal(data, &value) != nil {
			return nil, false
		}
		ptr, _ := d.Args["pointer"].(string)
		if ptr != "" {
			for _, part := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
				obj, ok := value.(map[string]any)
				if !ok {
					return nil, false
				}
				value, ok = obj[strings.NewReplacer("~1", "/", "~0", "~").Replace(part)]
				if !ok {
					return nil, false
				}
			}
		}
		raw, err := json.Marshal(value)
		return raw, err == nil
	case "exists":
		if _, ok := f.files[path]; ok {
			return json.RawMessage(`true`), true
		}
	case "glob":
		dir, _ := d.Args["dir"].(string)
		dir = filepath.Clean(dir)
		if !f.dirs[dir] {
			return nil, false
		}
		pattern, _ := d.Args["pattern"].(string)
		files := []fsx.File{}
		for path := range f.files {
			if filepath.Dir(path) == dir {
				name := filepath.Base(path)
				if match, _ := filepath.Match(pattern, name); match {
					files = append(files, fsx.File{Name: name, Path: path})
				}
			}
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
		raw, _ := json.Marshal(files)
		return raw, true
	}
	return nil, false
}

// A real nested roast must consume the artifacts its commands produced, without
// the standalone fixture pre-writing its args or report for it.
func TestCheckerNestedRoastWritesArtifacts(t *testing.T) {
	for _, in := range []RoastInput{prInput(2), designInput(2)} {
		t.Run(string(in.Mode), func(t *testing.T) {
			r := newRoastRun(t, in, []string{"correctness"}, readyOK, true)
			if err := os.Remove(filepath.Join("records", "s1-roast-"+string(in.Mode)+"-2-args.json")); err != nil {
				t.Fatal(err)
			}
			files := newCheckerNestedFiles(r.skills)
			wftest.OnApply(r.world, files.apply)
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if raw, ok := files.read(d); ok {
						return raw, true
					}
					return next(d)
				}
			})
			progress := checkerProgress(EntrySuperRoast)
			progress["RoastAssembler"] = []json.RawMessage{marshalCheckerExample(r.assembled)}
			factory := func() *wftest.Sim {
				return wftest.New(roastHarness(in), wftest.WithAssets(r.skills), wftest.WithParams(map[string]string{"slug": "s1", "runTag": "tag1", "coordinatorSource": "none: test run", "records": "records", "workdir": ".", "integrationWorktree": ".", "base": "main"}), wftest.WithWorld(r.world))
			}
			got := wftest.Fuzz(factory, wftest.FuzzConfig{MaxSteps: 128, Liveness: true, Progress: progress})
			if got.Finding != nil {
				t.Fatal(got)
			}
			if !routed(got.Trace, "super-roast/RoastWriteReport") {
				t.Fatalf("nested roast did not write its report: %v", got.Trace.Route())
			}
		})
	}
}
