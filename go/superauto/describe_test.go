package superauto

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// entryDescribe is the phrase each registered entry must give the engine.
var entryDescribe = map[string]string{
	EntrySuperAuto:   describeDevelopment,
	EntrySuperCode:   describeDevelopment,
	EntrySuperDesign: describeDesign,
	EntrySuperRoast:  describeRoast,
}

// TestEntryDescribe pins what each entry's units are said to do: every
// registered entry's run status carries its phrase (the text the bootstrap
// and every spawn brief print), each phrase is one line of at most 128
// characters (the engine's cap), and a development run's push is scoped to
// the person's finish choice, as the driver skills say.
func TestEntryDescribe(t *testing.T) {
	t.Parallel()
	regs := Registrations()
	if len(regs) != len(entryDescribe) {
		t.Errorf("%d registered entries, %d described", len(regs), len(entryDescribe))
	}
	for _, r := range regs {
		name := r.Def.Name()
		want, ok := entryDescribe[name]
		if !ok {
			t.Errorf("%s: no Describe phrase pinned", name)
			continue
		}
		params := map[string]string{}
		for _, p := range r.Params {
			params[p.Name] = p.Value
		}
		h := newHarness(t, r.Def, "", nil)
		if got := h.status(h.run(r.Def, params)).Work; got != want {
			t.Errorf("%s: run status work %q, want %q", name, got, want)
		}
	}
	for name, phrase := range map[string]string{
		"development": describeDevelopment, "design": describeDesign, "roast": describeRoast,
	} {
		if n := utf8.RuneCountInString(phrase); n > 128 || strings.Contains(phrase, "\n") {
			t.Errorf("%s: %d characters or more than one line: %q", name, n, phrase)
		}
	}
	if !strings.Contains(describeDevelopment, "push only at the finish choice") {
		t.Errorf("development phrase does not scope push to the finish choice: %q", describeDevelopment)
	}
	for name, phrase := range map[string]string{"design": describeDesign, "roast": describeRoast} {
		if !strings.Contains(phrase, "never") || !strings.Contains(phrase, "push") {
			t.Errorf("%s phrase does not rule out a push: %q", name, phrase)
		}
	}
}
