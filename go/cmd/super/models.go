package main

import (
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// modelsVerb is `.superpowers/bin/super models <entry>`: how to give a run its
// models. The driver skills turn a person's words ("sonnet for everything",
// "haiku for light work") into the flag this prints, and name no syntax
// themselves, so the flag's form lives here alone.
const modelsVerb = "models"

// The engine's --model-map form (sw-1mw). Per tier, a tier key beats all,
// which beats a model key, which beats the harness's own table.
const (
	modelMapFlag  = "--model-map"
	modelMapForm  = modelMapFlag + " <key>=<value>[,<key>=<value>...]  (one flag, comma-separated pairs, each key once; quote the whole value for the shell when one holds a space)"
	modelMapKeys  = "keys: a tier (light, standard, strong, top) or all for its model; <tier>.effort or all.effort for its effort (low, medium, high, xhigh, or '" + wf.EffortHarnessDefault + "'); or a model name, to replace that model wherever the harness would use it"
	modelMapVerbs = "give it on run; to change it, wf stop the run and resume it with a new " + modelMapFlag + " (next takes none)"
	modelMapScope = "A tier's model applies to every step listed under it, and its effort to those of them without their own effort (listed above), never to one role: a role word (review, implementation) is no key, and a tier this entry does not use changes nothing."
)

// tierOrder is the engine's tiers, lightest first.
var tierOrder = []wf.Tier{wf.TierLight, wf.TierStandard, wf.TierStrong, wf.TierTop}

// models prints the --model-map form and, for the named entry, the steps each
// tier runs, read from the definition's dispatch hints.
func models(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: super models <entry>")
		return 2
	}
	for _, r := range superauto.Registrations() {
		if r.Def.Name() == args[0] {
			fmt.Fprint(stdout, modelsHelp(r.Def))
			return 0
		}
	}
	fmt.Fprintf(stderr, "models: unknown entry %s\n", args[0])
	return 2
}

// modelsHelp is what `super models` prints for d.
func modelsHelp(d *wf.Def) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s\n%s\n\ntiers %s uses, and the steps each runs:\n", modelMapForm, modelMapKeys, modelMapVerbs, d.Name())
	v := wf.Inspect(d)
	steps := tierSteps(v)
	for _, t := range tierOrder {
		if len(steps[t]) > 0 {
			fmt.Fprintf(&b, "  %-9s %s\n", t, strings.Join(steps[t], ", "))
		}
	}
	if own := ownEfforts(v); len(own) > 0 {
		fmt.Fprintf(&b, "\nsteps with their own effort, which <tier>.effort and all.effort do not change: %s\n", strings.Join(own, ", "))
	}
	b.WriteString("\n" + modelMapScope + "\n")
	return b.String()
}

// visitModelStates walks the suite entry's own dispatches. The shared design
// and amendment definitions declare scope graders for their super-auto caller.
func visitModelStates(root wf.DefView, visit func(wf.StateView)) {
	var walk func(wf.DefView)
	walk = func(v wf.DefView) {
		if root.Name != superauto.EntrySuperAuto && v.Name == "scope-grade" {
			return
		}
		for _, state := range v.States {
			visit(state)
		}
		for _, child := range v.Children {
			walk(child)
		}
	}
	walk(root)
}

// ownEfforts lists, as "<step>=<effort>", the agent states whose dispatch
// hints set an effort, which wins over a tier's.
func ownEfforts(v wf.DefView) []string {
	var out []string
	visitModelStates(v, func(s wf.StateView) {
		for _, f := range strings.Fields(s.Dispatch) {
			if effort, ok := strings.CutPrefix(f, "effort="); ok {
				step := path.Base(s.Path) + "=" + effort
				if !slices.Contains(out, step) {
					out = append(out, step)
				}
			}
		}
	})
	slices.Sort(out)
	return out
}

// tierSteps maps each tier to the names of the agent states that dispatch at
// it, sorted and without repeats.
func tierSteps(v wf.DefView) map[wf.Tier][]string {
	out := map[wf.Tier][]string{}
	visitModelStates(v, func(s wf.StateView) {
		for _, f := range strings.Fields(s.Dispatch) {
			if t, ok := strings.CutPrefix(f, "tier="); ok {
				tier, step := wf.Tier(t), path.Base(s.Path)
				if !slices.Contains(out[tier], step) {
					out[tier] = append(out[tier], step)
				}
			}
		}
	})
	for tier := range out {
		slices.Sort(out[tier])
	}
	return out
}
