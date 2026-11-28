package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Whatever state a set-aside level's spec is left in, the quarantine leaves
// its path exactly as HEAD has it, index and worktree both, so the broad
// specs commits that follow (the fix round's, over the whole specs
// directory, and the redesign cycle's, over amendSpecPathspec) change
// nothing for it: a committed spec stays committed with its committed text,
// also when the agent deleted it or staged its deletion, and a spec that was
// never committed is never committed. Every differing content is kept in the
// run's records. On a real repository, with the real git adapter.
func TestSetAsideQuarantineLeavesTheSpecPathAtHead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	const specs, local, committed = "docs/superpowers/specs/demo", "docs/superpowers/specs/demo/e1.1-design.md", "the committed spec\n"
	amend := strings.ReplaceAll(amendSpecPathspec, "{slug}", "demo")
	type gitRun func(args ...string) string
	for _, tc := range []struct {
		name    string
		tracked bool
		// leave puts the spec in the state the agent left it in.
		leave func(t *testing.T, dir string, git gitRun)
		// kept and staged are what the records must hold afterwards ("" for
		// no file): the worktree's differing text, and the index's when it
		// differs from that too. A symlink is kept as its target
		// ("symlink -> <target>"); a directory at the path is moved whole,
		// and dirKept names a file it must still hold there.
		kept, staged, dirKept string
	}{
		{"committed, clean", true, func(*testing.T, string, gitRun) {}, "", "", ""},
		{"committed, modified, unstaged", true, func(t *testing.T, dir string, _ gitRun) {
			write(t, filepath.Join(dir, local), committed+"half an edit\n")
		}, committed + "half an edit\n", "", ""},
		{"committed, modified, staged", true, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), committed+"half an edit\n")
			git("add", "--", local)
		}, committed + "half an edit\n", "", ""},
		{"committed, staged, then modified again", true, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), committed+"a staged edit\n")
			git("add", "--", local)
			write(t, filepath.Join(dir, local), committed+"a later edit\n")
		}, committed + "a later edit\n", committed + "a staged edit\n", ""},
		{"committed, staged, then put back", true, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), committed+"a staged edit\n")
			git("add", "--", local)
			write(t, filepath.Join(dir, local), committed)
		}, "", committed + "a staged edit\n", ""},
		{"committed, deleted, unstaged", true, func(t *testing.T, dir string, _ gitRun) {
			if err := os.Remove(filepath.Join(dir, local)); err != nil {
				t.Fatal(err)
			}
		}, "", "", ""},
		{"committed, deleted, staged", true, func(_ *testing.T, _ string, git gitRun) { git("rm", "-q", "--", local) }, "", "", ""},
		{"committed, staged edit, then deleted", true, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), committed+"a staged edit\n")
			git("add", "--", local)
			if err := os.Remove(filepath.Join(dir, local)); err != nil {
				t.Fatal(err)
			}
		}, "", committed + "a staged edit\n", ""},
		{"never committed, untracked", false, func(t *testing.T, dir string, _ gitRun) {
			write(t, filepath.Join(dir, local), "half a spec\n")
		}, "half a spec\n", "", ""},
		{"never committed, staged", false, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), "half a spec\n")
			git("add", "--", local)
		}, "half a spec\n", "", ""},
		{"never committed, staged, then deleted", false, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), "half a spec\n")
			git("add", "--", local)
			if err := os.Remove(filepath.Join(dir, local)); err != nil {
				t.Fatal(err)
			}
		}, "", "half a spec\n", ""},
		{"never committed, absent", false, func(*testing.T, string, gitRun) {}, "", "", ""},
		{"never committed, staged, then edited", false, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), "draft A\n")
			git("add", "--", local)
			write(t, filepath.Join(dir, local), "draft B\n")
		}, "draft B\n", "draft A\n", ""},
		{"never committed, intent to add", false, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, local), "half a spec\n")
			git("add", "-N", "--", local)
		}, "half a spec\n", "", ""},
		{"committed, mode changed only", true, func(t *testing.T, dir string, _ gitRun) {
			chmod(t, filepath.Join(dir, local), 0o755)
		}, "", "", ""},
		{"committed, mode changed and staged", true, func(t *testing.T, dir string, git gitRun) {
			chmod(t, filepath.Join(dir, local), 0o755)
			git("add", "--", local)
		}, "", "", ""},
		{"committed, mode and content changed", true, func(t *testing.T, dir string, _ gitRun) {
			write(t, filepath.Join(dir, local), committed+"half an edit\n")
			chmod(t, filepath.Join(dir, local), 0o755)
		}, committed + "half an edit\n", "", ""},
		{"never committed, a dangling symlink", false, func(t *testing.T, dir string, _ gitRun) {
			symlink(t, "nowhere.md", filepath.Join(dir, local))
		}, "symlink -> nowhere.md\n", "", ""},
		{"never committed, a symlink to a file outside the tree", false, func(t *testing.T, dir string, _ gitRun) {
			symlink(t, filepath.Join(dir, "..", "outside.md"), filepath.Join(dir, local))
		}, "symlink -> " + outsideMark + "\n", "", ""},
		{"committed, replaced by a symlink", true, func(t *testing.T, dir string, _ gitRun) {
			if err := os.Remove(filepath.Join(dir, local)); err != nil {
				t.Fatal(err)
			}
			symlink(t, filepath.Join(dir, "..", "outside.md"), filepath.Join(dir, local))
		}, "symlink -> " + outsideMark + "\n", "", ""},
		{"committed, replaced by a directory", true, func(t *testing.T, dir string, _ gitRun) {
			if err := os.Remove(filepath.Join(dir, local)); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, local, "part-1.md"), "a part\n")
		}, "", "", "part-1.md"},
		{"never committed, a directory", false, func(t *testing.T, dir string, _ gitRun) {
			write(t, filepath.Join(dir, local, "part-1.md"), "a part\n")
		}, "", "", "part-1.md"},
		{"never committed, ignored", false, func(t *testing.T, dir string, _ gitRun) {
			write(t, filepath.Join(dir, ".git", "info", "exclude"), "e1.1-design.md\n")
			write(t, filepath.Join(dir, local), "half a spec\n")
		}, "half a spec\n", "", ""},
		{"never committed, an empty directory", false, func(t *testing.T, dir string, _ gitRun) {
			if err := os.MkdirAll(filepath.Join(dir, local), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "", "", ""},
		{"committed, the source of a staged rename", true, func(_ *testing.T, _ string, git gitRun) {
			git("mv", "--", local, specs+"/moved-design.md")
		}, "", "", ""},
		{"never committed, the target of a staged rename", false, func(t *testing.T, dir string, git gitRun) {
			write(t, filepath.Join(dir, specs, "sibling-design.md"), "a sibling\n")
			git("add", "--", specs)
			git("commit", "-q", "-m", "a sibling")
			git("mv", "--", specs+"/sibling-design.md", local)
		}, "a sibling\n", "", ""},
	} {
		for commit, pathspec := range map[string]string{"the fix round's specs commit": specs, "the redesign cycle's specs commit": amend} {
			t.Run(tc.name+"/"+commit, func(t *testing.T) {
				dir := t.TempDir()
				for _, kv := range []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"} {
					k, v, _ := strings.Cut(kv, "=")
					t.Setenv(k, v)
				}
				run := func(args ...string) string {
					t.Helper()
					cmd := exec.Command(args[0], args[1:]...)
					cmd.Dir = dir
					out, err := cmd.CombinedOutput()
					if err != nil {
						t.Fatalf("%v: %v: %s", args, err, out)
					}
					return string(out)
				}
				g := func(args ...string) string { t.Helper(); return run(append([]string{"git"}, args...)...) }
				g("init", "-q")
				write(t, filepath.Join(dir, specs, "demo-design.md"), "# root\n")
				if tc.tracked {
					write(t, filepath.Join(dir, local), committed)
				}
				g("add", "-A")
				g("commit", "-q", "-m", "specs")
				outside := filepath.Join(dir, "..", "outside.md")
				write(t, outside, "outside the tree\n")
				tc.leave(t, dir, g)

				kept, staged := filepath.Join(dir, "records", unfinishedSpecPath("e1.1")), filepath.Join(dir, "records", unfinishedStagedSpecPath("e1.1"))
				for range 2 { // the second run is a replay
					run("bash", "-c", levelSpecQuarantineScript, "level-spec-quarantine", local, kept, staged, kept+".dir")
				}
				if got, err := os.ReadFile(outside); string(got) != "outside the tree\n" {
					t.Errorf("the file outside the tree, which a symlink at the spec path named, is %q (%v)", got, err)
				}
				if tc.dirKept != "" {
					if _, err := os.Stat(filepath.Join(kept+".dir", tc.dirKept)); err != nil {
						t.Errorf("the directory left at the spec path was not moved to the records with its files: %v", err)
					}
				}
				for path, want := range map[string]string{kept: tc.kept, staged: tc.staged} {
					want = strings.ReplaceAll(want, outsideMark, outside)
					got, err := os.ReadFile(path)
					if want == "" && !os.IsNotExist(err) {
						t.Errorf("%s was written (%q, %v): nothing differed to keep there", filepath.Base(path), got, err)
					}
					if want != "" && string(got) != want {
						t.Errorf("%s holds %q (%v), want %q", filepath.Base(path), got, err, want)
					}
				}
				if st := g("status", "--porcelain=v1", "--ignored", "--untracked-files=all", "--", local); st != "" {
					t.Errorf("after the quarantine the spec's path differs from HEAD: %q", st)
				}

				// The broad specs commit that follows, over the real adapter.
				write(t, filepath.Join(dir, specs, "demo-design.md"), "# root, changed\n")
				commitSpecs := git.Commit(wf.KeyOf("specs", "demo", "1"), ".", "demo: specs", pathspec)
				if pathspec == amend { // the redesign cycle commits a glob (redesign.go)
					commitSpecs = git.CommitGlob(wf.KeyOf("specs", "demo", "1"), ".", "demo: specs", pathspec)
				}
				if _, err := git.Runtime(git.Config{}).Apply(dir, commitSpecs); err != nil {
					t.Fatalf("specs commit: %v", err)
				}
				if got := g("show", "HEAD:"+specs+"/demo-design.md"); got != "# root, changed\n" {
					t.Fatalf("the specs commit did not take the root spec: %q", got)
				}
				// And a plain add of the specs directory, with its commit.
				write(t, filepath.Join(dir, specs, "demo-design.md"), "# root, changed again\n")
				g("add", "--", specs)
				g("commit", "-q", "-m", "specs again")
				if touched := g("log", "--format=%s", "HEAD~2..HEAD", "--", local); touched != "" {
					t.Errorf("a specs commit changed the set-aside level's spec: %q", touched)
				}
				tracked := strings.TrimSpace(g("ls-files", "--", local))
				switch {
				case tc.tracked && (tracked != local || g("show", "HEAD:"+local) != committed):
					t.Errorf("the committed spec is gone or changed at HEAD: tracked %q", tracked)
				case !tc.tracked && tracked != "":
					t.Errorf("the never-committed spec is tracked after the specs commits: %q", tracked)
				}
				fi, err := os.Lstat(filepath.Join(dir, local))
				switch got, _ := os.ReadFile(filepath.Join(dir, local)); {
				case tc.tracked && (err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 != 0 || string(got) != committed):
					t.Errorf("the worktree's spec is %q (%v, %v), want the committed file", got, fi, err)
				case !tc.tracked && !os.IsNotExist(err):
					t.Errorf("the never-committed spec path is still in the specs directory: %v", fi.Mode())
				}
			})
		}
	}
}

// outsideMark stands, in an expected text, for the path of the file outside
// the tree that a test's symlink names.
const outsideMark = "{outside}"

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// The quarantine's success is its postcondition: when the path cannot be put
// back as HEAD has it, the script fails, which stops the design as the
// environment's. Here something that is neither a file, a symlink nor a
// directory sits at the path.
func TestSetAsideQuarantineFailsWhenThePathIsNotAtHead(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"git", "mkfifo"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	const local = "docs/superpowers/specs/demo/e1.1-design.md"
	dir := t.TempDir()
	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		return cmd.CombinedOutput()
	}
	write(t, filepath.Join(dir, "docs/superpowers/specs/demo/demo-design.md"), "# root\n")
	for _, argv := range [][]string{{"git", "init", "-q"}, {"git", "add", "-A"}, {"git", "commit", "-q", "-m", "specs"}, {"mkfifo", local}} {
		if out, err := run(argv...); err != nil {
			t.Fatalf("%v: %v: %s", argv, err, out)
		}
	}
	out, err := run("bash", "-c", levelSpecQuarantineScript, "level-spec-quarantine", local, filepath.Join(dir, "records", "kept.md"), filepath.Join(dir, "records", "staged.md"), filepath.Join(dir, "records", "kept.md.dir"))
	if err == nil || !strings.Contains(string(out), "level-spec-quarantine: "+local) {
		t.Fatalf("the quarantine returned %v (%s) with a fifo left at the spec path, want a failure naming it", err, out)
	}
}

// The redesign cycle's specs commit (git.CommitGlob over amendSpecPathspec)
// stages every design file directly under the run's spec directory and
// nothing else: not another file there, not a nested directory's design
// file, not a design file of another run's directory. On a real repository,
// with the real git adapter.
func TestAmendSpecGlobCommitStagesOnlyTheSpecDirDesigns(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	g := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	g("init", "-q", "-b", "main")
	write(t, filepath.Join(dir, "README.md"), "x\n")
	g("add", "--", "README.md")
	g("commit", "-q", "-m", "init")
	specs := "docs/superpowers/specs/demo"
	in := []string{specs + "/demo-design.md", specs + "/tc-9-design.md", specs + "/demo--new-design.md"}
	out := []string{specs + "/notes.md", specs + "/nested/x-design.md", "docs/superpowers/specs/other/demo-design.md", "README.md", "a-design.md"}
	for _, p := range append(append([]string{}, in...), out...) {
		write(t, filepath.Join(dir, p), "changed "+p+"\n")
	}
	pattern := strings.ReplaceAll(amendSpecPathspec, "{slug}", "demo")
	if _, err := git.Runtime(git.Config{}).Apply(dir, git.CommitGlob(wf.KeyOf("specs", "demo", "1"), ".", "demo: specs", pattern)); err != nil {
		t.Fatalf("glob commit: %v", err)
	}
	got := strings.Split(g("show", "--name-only", "--format=", "HEAD"), "\n")
	slices.Sort(got)
	want := slices.Clone(in)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the amend specs commit took %q, want exactly %q", got, want)
	}
}

// The quarantine keeps the staged copy of a spec whose name git would quote
// or read as a pattern (sw-tagk): the index read is -z and the pathspecs
// literal, so "é" and "[x]" in the name neither hide the entry nor match
// another file.
func TestSetAsideQuarantineKeepsTheStagedCopyOfAnyName(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	const local = "docs/superpowers/specs/demo/e1.1 [x] désign.md"
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return string(out)
	}
	write(t, filepath.Join(dir, local), "head\n")
	write(t, filepath.Join(dir, "docs/superpowers/specs/demo/e1.1 x désign.md"), "a file the pattern would match\n")
	run("git", "init", "-q")
	run("git", "add", "-A")
	run("git", "commit", "-q", "-m", "specs")
	write(t, filepath.Join(dir, local), "staged\n")
	run("git", "add", "--", local)
	write(t, filepath.Join(dir, local), "worktree\n")
	kept, staged := filepath.Join(dir, "records", "kept.md"), filepath.Join(dir, "records", "staged.md")
	run("bash", "-c", levelSpecQuarantineScript, "level-spec-quarantine", local, kept, staged, kept+".dir")
	if got, _ := os.ReadFile(staged); string(got) != "staged\n" {
		t.Errorf("staged copy = %q, want the staged text", got)
	}
	if got, _ := os.ReadFile(kept); string(got) != "worktree\n" {
		t.Errorf("worktree copy = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, local)); string(got) != "head\n" {
		t.Errorf("the spec path is %q, want HEAD's", got)
	}
}

// The amend diff reads the amend pathspec as the glob CommitGlob and the
// frozen scope read (sw-tagk): a design file in a nested directory is not
// in the delta, and the read means the same from a subdirectory.
func TestAmendDiffReadsThePathspecAsAGlob(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	run := func(in string, args ...string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = filepath.Join(dir, in)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return string(out)
	}
	write(t, filepath.Join(dir, "docs/superpowers/specs/demo/demo-design.md"), "# root\n")
	run("", "git", "init", "-q")
	run("", "git", "add", "-A")
	run("", "git", "commit", "-q", "-m", "base")
	base := strings.TrimSpace(run("", "git", "rev-parse", "HEAD"))
	write(t, filepath.Join(dir, "docs/superpowers/specs/demo/e1.1-design.md"), "# level\n")
	write(t, filepath.Join(dir, "docs/superpowers/specs/demo/sub/e9-design.md"), "# nested\n")
	run("", "git", "add", "-A")
	run("", "git", "commit", "-q", "-m", "amend")
	for _, in := range []string{"", "docs"} {
		out := run(in, "bash", "-c", amendDiffScript, "amend-diff", base, "HEAD", "docs/superpowers/specs/demo/*-design.md")
		if !strings.Contains(out, "docs/superpowers/specs/demo/e1.1-design.md\x00") || strings.Contains(out, "sub/e9-design.md") {
			t.Errorf("from %q the delta is %q, want e1.1-design.md and not the nested design", in, out)
		}
	}
}
