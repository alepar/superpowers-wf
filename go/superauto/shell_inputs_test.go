package superauto

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Every prompt input an agent pastes into a shell command is bound as shell
// words (spw-n4m): cd [WORKTREE] and git diff -- [TEST_PATHSPECS] in the
// reviewer prompt, [SUPER] baseline-source-v1 in the root brainstorm, and
// bash [GRAPH_SHAPE_SCRIPT] in both decompositions.
func TestShellPlacedInputsAreShellWords(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"Review/WORKTREE":                   "(shell word)",
		"Review/TEST_PATHSPECS":             "(shell words)",
		"RootBrainstorm/SUPER":              "(shell word)",
		"Decompose/GRAPH_SHAPE_SCRIPT":      "(shell word)",
		"LocalDecompose/GRAPH_SHAPE_SCRIPT": "(shell word)",
	}
	seen := map[string]bool{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			for key, mode := range want {
				state, name, _ := strings.Cut(key, "/")
				if s.Name != state {
					continue
				}
				for _, in := range s.Inputs {
					if strings.HasPrefix(in, "bound "+name+" ") {
						seen[key] = true
						if !strings.Contains(in, mode) {
							t.Errorf("%s input %q, want %s", s.Path, in, mode)
						}
					}
				}
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(Definition()))
	for key := range want {
		if !seen[key] {
			t.Errorf("no state %s declares that input", key)
		}
	}
}

// TestPathspecs reaches the reviewer as shell words: the implementer's output
// refuses, at submission, a backtick or a control byte other than the tab
// and line breaks that separate pathspecs, none of which a prompt line can
// carry as a word.
func TestTestPathspecsPattern(t *testing.T) {
	t.Parallel()
	f, _ := reflect.TypeOf(codeImplOut{}).FieldByName("TestPathspecs")
	re := regexp.MustCompile(f.Tag.Get("pattern"))
	for v, ok := range map[string]bool{
		"":                           true,
		"calc_test.go":               true,
		"a_test.go\tb/c test.go\n x": true,
		"`calc_test.go`":             false,
		"a\x00b":                     false,
		"a\x1bb":                     false,
		"a\x7fb":                     false,
	} {
		if re.MatchString(v) != ok {
			t.Errorf("pattern on %q: match %v, want %v", v, !ok, ok)
		}
	}
}
