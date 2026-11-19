package superauto

// Owns: the guard that no fork script or Go-built command hands jq a
// document in argv (spw-ccl). Linux caps one argument at 128 KiB: a bead
// tree, a bd dump or a file's content passed as --argjson or --arg dies with
// "Argument list too long" once the design grows (bl-sonnet's 25-bead tree
// stopped the graph gate on every attempt). Documents go by stdin, a temp
// file with --slurpfile or --rawfile, or a file path.
// Does not: see every way a document can reach argv. It reads script text
// line by line for jq's --argjson and --arg: a value built in Go and passed
// as a command argument, an exported variable, a document handed to an
// external command (an external printf, bd's own flags) or a bash -c string
// assembled at run time are outside it. Those need review; the call sites
// known today are keptCreate (its text is on stdin, its anchor bounded by
// maxKeptAnchor) and the shell.Run arguments the definitions bind.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	// jqArgVarRE is a jq --argjson or --arg whose value is a shell variable.
	jqArgVarRE = regexp.MustCompile(`--(argjson|arg)\s+[A-Za-z_][A-Za-z0-9_]*\s+"?\$\{?([A-Za-z_][A-Za-z0-9_]*)`)
	// jqArgSubstRE is a jq --argjson or --arg whose value is a command
	// substitution written in place.
	jqArgSubstRE = regexp.MustCompile(`--(argjson|arg)\s+[A-Za-z_][A-Za-z0-9_]*\s+"?\$\(`)
	// substAssignRE is a variable filled by a command substitution: the
	// output of a command, often a document.
	substAssignRE = regexp.MustCompile(`(?:^|[\s;(&|])([A-Za-z_][A-Za-z0-9_]*)=\$\(`)
)

// argvScalars are the call sites that pass a scalar as --argjson, or a
// command-substituted scalar as --arg: the file, the variable, and why it is
// a scalar. An entry exempts that variable in that file only.
var argvScalars = map[string]string{
	"skills/super-design/scripts/descend-cursor:count_threshold": "a number from argv",
	"skills/super-design/scripts/descend-cursor:depth_threshold": "a number from argv",
	"skills/super-code/scripts/review-bead:implClosed":           "true or false",
	"skills/super-code/scripts/review-bead:created":              "true or false",
	"skills/super-code/scripts/review-bead:rid":                  "one review bead id",
	"skills/super-code/scripts/close-in-tree-epics:status":       "one bead's status word",
	"skills/super-code/scripts/context-preflight:model":          "a model name",
	"skills/super-design/scripts/amend-file-beads:title":         "one work item's title, a single trimmed line",
	"go/superauto/park.go:parked":                                "true or false",
	"go/superauto/park.go:e":                                     "the epic's bd status, one word",
}

// guardArgvDocuments returns one line per jq argument that may carry a
// document: --argjson from any variable, --arg from a variable the same file
// fills by command substitution, and either from a command substitution in
// place, outside the argvScalars call sites.
func guardArgvDocuments(t *testing.T, root string) []string {
	t.Helper()
	var bad []string
	guardFiles(t, root, []string{"skills", "go"}, func(rel string, lines []string) {
		if !argvScanned(rel, lines) {
			return
		}
		substituted := map[string]bool{}
		for _, l := range lines {
			for _, m := range substAssignRE.FindAllStringSubmatch(l, -1) {
				substituted[m[1]] = true
			}
		}
		for i, l := range lines {
			at := rel + ":" + strconv.Itoa(i+1) + ": "
			for _, m := range jqArgSubstRE.FindAllStringSubmatch(l, -1) {
				bad = append(bad, at+"--"+m[1]+" $(...)")
			}
			for _, m := range jqArgVarRE.FindAllStringSubmatch(l, -1) {
				flag, v := m[1], m[2]
				if argvScalars[rel+":"+v] != "" || (flag == "arg" && !substituted[v]) {
					continue
				}
				bad = append(bad, at+"--"+flag+" $"+v)
			}
		}
	})
	slices.Sort(bad)
	return bad
}

// argvScanned is whether rel is a fork script or Go source that builds
// commands: a file under a skill's scripts/ directory or with a shell
// shebang, or a non-test Go file. Tests, testdata and the legacy script
// coordinator's own JavaScript are not.
func argvScanned(rel string, lines []string) bool {
	switch {
	case strings.Contains(rel, "/testdata/"), strings.HasSuffix(rel, "_test.go"):
		return false
	case strings.HasSuffix(rel, ".go"):
		return true
	case strings.HasPrefix(rel, "skills/") && strings.Contains(rel, "/scripts/"):
		return true
	}
	return len(lines) > 0 && strings.HasPrefix(lines[0], "#!") && strings.Contains(lines[0], "sh")
}

func TestArgvDocumentGuard(t *testing.T) {
	if bad := guardArgvDocuments(t, guardRepoRoot); len(bad) != 0 {
		t.Errorf("jq takes a possible document in argv, which dies past the kernel's 128 KiB per-argument limit; pass it by stdin, --slurpfile or --rawfile, or add a scalar to argvScalars with its reason:\n%s", strings.Join(bad, "\n"))
	}
}

func TestArgvDocumentGuardPlanted(t *testing.T) {
	root := guardPlant(t, map[string]string{
		"skills/super-x/scripts/tree":  "#!/usr/bin/env bash\ntree=$(bd list --json)\njq -n --argjson tree \"$tree\" '$tree'\n",
		"skills/super-x/scripts/dump":  "#!/usr/bin/env bash\ndump=$(cat \"$1\")\njq -n --arg d \"$dump\" '$d'\n",
		"skills/super-x/scripts/subst": "#!/usr/bin/env bash\njq -n --argjson t \"$(bd list --json)\" --arg f \"$(cat x)\" '.'\n",
		"go/superauto/newscript.go":    "package superauto\nconst s = `extra=$(cat \"$4\")\njq -n --argjson extra \"$extra\" '.'`\n",
		// A name exempt in one script is not exempt in another.
		"skills/super-x/scripts/size": "#!/usr/bin/env bash\ncount_threshold=$(cat tree.json)\njq -n --argjson c \"$count_threshold\" '.'\n",
		// Clean: a positional --arg, an exempt call site, stdin, a file and a here-string.
		"skills/super-design/scripts/descend-cursor": "#!/usr/bin/env bash\njq -n --argjson count_threshold \"$count_threshold\" '.'\n",
		"skills/super-x/scripts/clean":               "#!/usr/bin/env bash\nroot=$1\njq -n --arg root \"$root\" --slurpfile t f '.'\nbd list | jq -c --arg r \"$root\" '.'\njq -c . <<< \"$doc\"\n",
		"go/superauto/new_test.go":                   "package superauto\nconst s = `jq -n --argjson x \"$x\" '.'`\n",
	})
	got := guardArgvDocuments(t, root)
	want := []string{
		"go/superauto/newscript.go:3: --argjson $extra",
		"skills/super-x/scripts/dump:3: --arg $dump",
		"skills/super-x/scripts/size:3: --argjson $count_threshold",
		"skills/super-x/scripts/subst:2: --arg $(...)",
		"skills/super-x/scripts/subst:2: --argjson $(...)",
		"skills/super-x/scripts/tree:3: --argjson $tree",
	}
	slices.Sort(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("planted guard hits:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
