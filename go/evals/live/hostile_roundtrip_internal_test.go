package live

// Round-trip tests of the command lines the live coordinator prompts embed in
// Markdown code spans: each command, as the agent would copy it out of its
// code span and run it, must give the binary the intended argv.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest/hostile"
)

// hostileSpans is the content of each inline code span (CommonMark backtick
// runs of equal length) and of each fenced code block, as an agent copies a
// command out of it.
func hostileSpans(md string) []string {
	var out []string
	lines := strings.Split(md, "\n")
	for i := 0; i < len(lines); i++ {
		if fence := len(lines[i]) - len(strings.TrimLeft(lines[i], "`")); fence >= 3 && fence == len(lines[i]) {
			var body []string
			for i++; i < len(lines) && !(strings.Trim(lines[i], "`") == "" && len(lines[i]) >= fence); i++ {
				body = append(body, lines[i])
			}
			out = append(out, strings.Join(body, "\n"))
			continue
		}
		out = append(out, inlineSpans(lines[i])...)
	}
	return out
}

// inlineSpans is the content of each inline code span on one line.
func inlineSpans(line string) []string {
	var out []string
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		n := 0
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		start, found := i+n, false
		for j := start; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			m := 0
			for j+m < len(line) && line[j+m] == '`' {
				m++
			}
			if m == n {
				span := line[start:j]
				if len(span) >= 2 && span[0] == ' ' && span[len(span)-1] == ' ' && strings.Trim(span, " ") != "" {
					span = span[1 : len(span)-1]
				}
				out, i, found = append(out, span), j+m, true
				break
			}
			j += m
		}
		if !found {
			i = start
		}
	}
	return out
}

func hostilePrinter(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "super")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nfor a; do printf '%s\\0' \"$a\"; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// hostileRunSpan runs the code span holding " next --state-dir " and returns
// its argv; a leading "workflow " is the binary named by bin.
func hostileRunSpan(t *testing.T, prompt, bin string) ([]string, string) {
	t.Helper()
	var span string
	for _, s := range hostileSpans(prompt) {
		if strings.Contains(s, " next --state-dir ") {
			span = s
			break
		}
	}
	if rest, ok := strings.CutPrefix(span, "workflow "); ok {
		span = sink.Quote(bin) + " wf " + rest
	}
	if span == "" {
		return nil, "no code span holds the next command"
	}
	cmd := exec.Command("bash", "-c", span)
	cmd.Dir = t.TempDir() // an injected redirect writes here, not in the package
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, "span " + span + ": " + err.Error() + " " + errb.String()
	}
	return strings.Split(strings.TrimSuffix(out.String(), "\x00"), "\x00"), ""
}

func TestHostilePromptCommands(t *testing.T) {
	base := t.TempDir()
	bin := hostilePrinter(t, base)
	for _, field := range []string{"state-dir", "assets"} {
		for _, in := range hostile.Corpus() {
			t.Run(field+"/"+in.Name, func(t *testing.T) {
				stateDir, assets := filepath.Join(base, "state"), filepath.Join(base, "assets")
				if field == "state-dir" {
					stateDir = filepath.Join(base, "state "+in.Value)
				} else {
					assets = filepath.Join(base, "assets "+in.Value)
				}
				resume, rerr := ResumePrompt(bin, stateDir, assets)
				fill, ferr := FillPrompt("run-1", stateDir, bin, assets)
				if rerr != nil || ferr != nil {
					if rerr == nil || ferr == nil {
						t.Fatalf("one prompt refused the path, the other did not: %v / %v", rerr, ferr)
					}
					return // a path a prompt cannot carry: refused
				}
				for name, prompt := range map[string]string{"ResumePrompt": resume, "FillPrompt": fill} {
					argv, why := hostileRunSpan(t, prompt, bin)
					if strings.Contains(in.Value, "\x00") && why != "" {
						continue // argv cannot hold NUL: refused
					}
					want := []string{"next", "--state-dir", stateDir, "--assets", assets}
					if name == "FillPrompt" {
						want = append([]string{"wf"}, want...)
					}
					if why != "" || strings.Join(argv, "\x01") != strings.Join(want, "\x01") {
						t.Errorf("%s: argv %q, want %q %s", name, argv, want, why)
					}
				}
			})
		}
	}
}
