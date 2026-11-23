package main

// Owns: the structural contract of every driver SKILL.md (TestDriverSkills)
// and the gap-C collision check against the pinned 6.8 plugin descriptions
// (TestDriverDescriptionsDistinct).
// Does not: assert coordinator prose; the binary owns the procedure.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/alepar/superpowers-wf/go/superauto"
)

// driverFrontmatter parses the name and description of a driver SKILL.md and
// fails on any other frontmatter key.
func driverFrontmatter(t *testing.T, raw string) (name, desc string) {
	t.Helper()
	body, ok := strings.CutPrefix(raw, "---\n")
	head, _, ok2 := strings.Cut(body, "\n---\n")
	if !ok || !ok2 {
		t.Fatalf("no frontmatter block:\n%s", raw)
	}
	for _, l := range strings.Split(head, "\n") {
		k, v, _ := strings.Cut(l, ": ")
		switch k {
		case "name":
			name = v
		case "description":
			desc = v
		default:
			t.Errorf("unexpected frontmatter line %q", l)
		}
	}
	return name, desc
}

// indentedBlocks is the text of the indented (code) lines of a SKILL.md.
func indentedBlocks(text string) string {
	var b strings.Builder
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "    ") {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

var superRunRe = regexp.MustCompile(`super run (?:--help )?([A-Za-z0-9_-]+)`)

func TestDriverSkills(t *testing.T) {
	bc, ok := superauto.Build()
	if !ok {
		t.Fatal("no build checkout: the driver skills are read from <checkout>/skills")
	}
	registered := map[string]bool{}
	required := map[string][]string{} // entry -> Required param names
	for _, r := range superauto.Registrations() {
		registered[r.Def.Name()] = true
		for _, p := range r.Params {
			if p.Required {
				required[r.Def.Name()] = append(required[r.Def.Name()], p.Name)
			}
		}
	}
	bin := installBinPath
	for _, d := range driverSkills {
		t.Run(d.Skill, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(bc.SkillsDir, d.Skill, "SKILL.md"))
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			name, desc := driverFrontmatter(t, text)
			if name != d.Skill {
				t.Errorf("frontmatter name %q, want %q", name, d.Skill)
			}
			if len(desc) < 40 || len(desc) > 1024 || strings.Contains(desc, ": ") {
				t.Errorf("description of %d chars (want 40-1024) or contains ': ': %q", len(desc), desc)
			}
			maxLines := 70
			if d.Entry == superauto.EntrySuperAuto {
				// sw-azmn temporarily allows the approved Done and stops section.
				maxLines = 75
				const done = "The run is done when `next` prints its ended line (exit 7). " +
					"When a handback exists, that line is followed by `handback:`, `records:` and `report:` lines (see Follow next), which you relay."
				if !strings.Contains(text, "\n## Done and stops\n"+done) {
					t.Error("Done and stops must define completion by the ended line and make the handback conditional")
				}
			}
			if n := strings.Count(text, "\n"); n > maxLines {
				t.Errorf("%d lines, want at most %d", n, maxLines)
			}
			for _, want := range []string{
				bin + " run " + d.Entry,
				"next --state-dir .superpowers/state/" + d.Entry,
				"run --help " + d.Entry,
				"wf status", "runs/<run id>/", "## When to use", "## Resume",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("lacks %q", want)
				}
			}
			// The entries whose report step delivers handback.md point the
			// coordinator at it as the final report.
			if d.Entry == superauto.EntrySuperAuto || d.Entry == superauto.EntrySuperCode {
				if !strings.Contains(text, "`"+superauto.HandbackPath+"`") || !strings.Contains(text, "final report to the person") {
					t.Errorf("does not point the coordinator at %s as the final report", superauto.HandbackPath)
				}
			}
			// The launch step carries the coordinator derivation the binary
			// cannot make (finish-menu plan): a session another seat handed its
			// task through herdr-threads passes that sender's seat and the
			// source the binary reads as a handoff record; a greeting or chat
			// supplies none. The criterion is the handoff message, not a launch
			// prompt's wording (handoff --existing has no new first prompt).
			if d.Entry == superauto.EntrySuperAuto || d.Entry == superauto.EntrySuperCode || d.Entry == superauto.EntrySuperDesign {
				start := text[strings.Index(text, "## Start"):]
				start = start[:strings.Index(start[1:], "\n## ")+1]
				for _, want := range []string{
					"handed you this task through herdr-threads", "a handoff message carrying the task", "that sender's seat",
					"--param " + superauto.CoordinatorParam + "=<seat>",
					"--param " + superauto.CoordinatorSourceParam + "='" + superauto.HandoffSourcePrefix + "<seat>'",
					"an ordinary greeting or chat supplies none", "otherwise pass neither",
				} {
					if !strings.Contains(start, want) {
						t.Errorf("the Start section lacks %q", want)
					}
				}
			}
			for _, p := range required[d.Entry] {
				if !strings.Contains(text, "--param "+p+"=") {
					t.Errorf("the run command lacks required --param %s=", p)
				}
			}
			if strings.Contains(indentedBlocks(text), "skillsRoot") {
				t.Error("a run block names skillsRoot")
			}
			for _, m := range superRunRe.FindAllStringSubmatch(text, -1) {
				if !registered[m[1]] {
					t.Errorf("`super run %s` names no registered entry", m[1])
				}
			}
			for _, bad := range []string{"SKILL.md", "§"} {
				if strings.Contains(text, bad) {
					t.Errorf("contains %q", bad)
				}
			}
		})
	}
}

// firstSentence is the text up to the first ". " or the end, trimmed.
func firstSentence(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), ". ")
	return strings.TrimSpace(s)
}

func TestDriverDescriptionsDistinct(t *testing.T) {
	bc, ok := superauto.Build()
	if !ok {
		t.Fatal("no build checkout: the driver skills are read from <checkout>/skills")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "plugin-descriptions.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pinned := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		skill, desc, found := strings.Cut(l, "\t")
		if !found {
			t.Fatalf("pinned line %q is not <skill>\\t<description>", l)
		}
		pinned[skill] = desc
	}
	if len(pinned) != len(driverSkills) {
		t.Fatalf("pinned %d skills, driverSkills has %d", len(pinned), len(driverSkills))
	}
	drivers := map[string]string{}
	for _, d := range driverSkills {
		if _, ok := pinned[d.Skill]; !ok {
			t.Fatalf("no pinned description for %s", d.Skill)
		}
		file, err := os.ReadFile(filepath.Join(bc.SkillsDir, d.Skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		_, desc := driverFrontmatter(t, string(file))
		drivers[d.Skill] = desc
		if !strings.HasPrefix(desc, "Use when running") || !strings.Contains(desc, installBinPath) {
			t.Errorf("%s: description must start 'Use when running' and name %s: %q", d.Skill, installBinPath, desc)
		}
	}
	for ds, dd := range drivers {
		for ps, pd := range pinned {
			if dd == pd {
				t.Errorf("driver %s equals the plugin's %s description", ds, ps)
			}
			if strings.EqualFold(firstSentence(dd), firstSentence(pd)) {
				t.Errorf("driver %s and plugin %s share the first sentence %q", ds, ps, firstSentence(dd))
			}
		}
	}
}
