package main

import "github.com/alepar/superpowers-wf/go/superauto"

// driverSkills is the registry of driver skills: the skills/<Skill>/SKILL.md
// that starts the workflow entry <Entry>.
//
// Owns: the one list of {Skill, Entry} pairs; entries come from the
// superauto.Entry* constants, never string literals.
// Does not: hold paths, descriptions or file contents; the skills root holds
// the content and BuildCheckout locates it.
// Extend by: a new driver skill is one row here (plus its SKILL.md); the
// driver lint and the description test range over this list and keep no copy.
var driverSkills = []struct{ Skill, Entry string }{
	{"super-auto", superauto.EntrySuperAuto},
	{"super-code", superauto.EntrySuperCode},
	{"super-design", superauto.EntrySuperDesign},
	{"super-roast", superauto.EntrySuperRoast},
}
