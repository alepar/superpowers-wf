package superauto

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The entry points besides superauto: thin top-level definitions that run one
// sub-definition on its own. Each one checks the tracker, binds its params into
// the child's typed input, runs the Sub and ends with the child's outcome: one
// terminal per child exit, of the child's own outcome class.
//
// Owns: the three wrappers and the prelude they share with superauto's P5-P6
// (the integration worktree .worktrees/super-auto/{slug} on super-auto/{slug}
// and run.md, written, registered and committed).
// Does not: change the sub-definitions, check the skill version (superauto
// alone does), resume at a phase or finish a branch.
// Extend by: a new entry is a constructor here and a row in Registrations.

// Entry definition names: what `./super run <entry>` takes.
const (
	EntrySuperAuto   = "superauto"
	EntrySuperCode   = "supercode"
	EntrySuperDesign = "superdesign"
	EntrySuperRoast  = "superroast"
)

// RoastDefaultCap is the iteration cap of a standalone roast, the cap
// super-design and super-auto give their first round.
const RoastDefaultCap = 3

// entryPrelude is the shared start of supercode and superdesign: the tracker
// check, the flags, the integration worktree (cut, or reused when already
// listed) and run.md. next is where the committed run.md leads.
type entryPrelude struct {
	start    wf.State
	opts     wf.RunOptions[Options]
	baseArt  wf.Artifact[BaseRecord]
	wtArt    wf.Artifact[WorktreeRecord]
	runMD    wf.Artifact[RunMD]
	worktree func(c wf.Ctx) string
	stopHard wf.State
	connect  func(next wf.State)
}

// skill and phase head run.md: the entry's skill name and its first phase.
func newEntryPrelude(d *wf.Def, slug wf.Param, base wf.Param, skill string, phase Phase) entryPrelude {
	type (
		PreflightTracker struct{}
		Flags            struct{}
		Workspace        struct{}
		WriteRunMD       struct{}
		CreateRunMD      struct{}
		StopHard         struct{}
	)
	opts := wf.Options[Options](d)
	trackerOK := wf.NewEnum(d, "tracker-ok", true, false)
	wrote := wf.NewEnum(d, "run-md-written", true, false)

	trackerProbe := bd.Ready("")
	tracker := wf.NewCompute[PreflightTracker, bool](d, func(c wf.Ctx) (bool, error) {
		_, err := wf.Observed(c, trackerProbe)
		return err == nil, nil
	})
	wf.DoneWhen(tracker, trackerProbe, "bd answers a read-only query: the tracker is installed and initialised")
	flags := wf.NewCompute[Flags, Options](d, func(c wf.Ctx) (Options, error) {
		return wf.OptionsOf(c, opts), nil
	})
	baseProbe := git.MergeBase("{repo}", "{base}", "HEAD")
	tree := func(c wf.Ctx) string { return strings.ReplaceAll(topWorktreePath, "{slug}", c.Param(slug)) }
	workspace := wf.NewCompute[Workspace, BaseRecord](d, func(c wf.Ctx) (BaseRecord, error) {
		mb, err := wf.Observed(c, baseProbe)
		return BaseRecord{Branch: c.Param(base), Commit: mb, Worktree: tree(c), Workdir: tree(c)}, err
	})
	wf.DoneWhen(workspace, git.WorktreeList("{repo}"), "the integration worktree is already listed on its super-auto/ branch")
	writeRunMD := shell.Command[WriteRunMD](d, shell.Run("bash", "-c", runMDCreateScript, "run-md", inRecords(RunMDPath), "{slug}",
		"{planOneShot}", "{skipPlanRoast}", "{skipCodeRoast}", "{autonomous}", "{tools}", "{runTag}",
		"{skillsRoot}/super-code/scripts/context-preflight", "{goal}", "{base}", "{repo}/"+topWorktreePath+"/docs/superpowers/runs/{slug}/run.md",
		skill, string(phase)))
	createRunMD := Invoke[CreateRunMD](d, RunMarkerRegister,
		"--skill", "super-auto", "--worktree", "{workspace}/{integrationWorktree}", "--run-md", inRecords(RunMDPath), "--run-tag", "{runTag}")
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)

	p := entryPrelude{start: tracker, opts: opts, stopHard: stopHard}
	p.baseArt = wf.NewArtifact[BaseRecord](workspace, "base", inRecords(BaseRecordPath))
	p.wtArt = wf.NewArtifact[WorktreeRecord](workspace, "integration-worktree", inRecords(WorktreeRecordPath))
	p.runMD = wf.NewArtifact[RunMD](createRunMD.Cmd, "run.md", inRecords(RunMDPath))
	p.worktree = func(c wf.Ctx) string { return wf.ComputedOf(c, workspace).Worktree }
	wf.Consumes(createRunMD.Cmd, p.baseArt, p.wtArt)

	tracker.Observes(trackerProbe)
	tracker.Retry(wf.Retry[PreflightTracker](wf.Const(1), tracker.To(stopHard, "PreflightTracker failed x1")).
		OnClass(wf.Unavailable, tracker.To(stopHard, "tracker read unavailable: stop (hard)")))
	workspace.Observes(baseProbe)
	workspace.Retry(wf.Retry[Workspace](wf.Const(1), workspace.To(stopHard, "Workspace failed x1")).
		OnClass(wf.Unavailable, workspace.To(stopHard, "base read unavailable: stop (hard)")))
	tracker.RouteCases(wf.Cases[PreflightTracker, bool](func(ok bool) bool { return ok }, trackerOK,
		wf.On(true, tracker.To(flags, "bd --version and bd list succeed")),
		wf.On(false, tracker.To(stopHard, "tracker unavailable: stop (hard)")),
	))
	flags.RouteCases(topNext[Flags, Options](flags.To(workspace, "flags resolved")))
	worktreeChk := edgeCheck[WorktreeChecked](d, writeRunMD, stopHard)
	workspace.RouteCases(topNext[Workspace, BaseRecord](workspace.To(worktreeChk, "worktree cut, base observed").With(
		git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"))))
	writeRunMD.RouteCases(wf.Cases[WriteRunMD, wf.RunResult](func(r wf.RunResult) bool { return r.Exit == 0 }, wrote,
		wf.On(true, writeRunMD.To(createRunMD.Cmd, "run.md written")),
		wf.On(false, writeRunMD.To(stopHard, "run.md not written: stop (hard)")),
	))
	p.connect = func(next wf.State) {
		createRunMD.Route(wf.On(MarkerOK, createRunMD.To(next, "run.md registered")))
	}
	return p
}

// entryParams are the run params every entry declares: what the prelude and
// the children read.
type entryParams struct{ slug, runTag, base wf.Param }

func declareEntryParams(d *wf.Def) entryParams {
	p := entryParams{slug: d.Param("slug"), runTag: d.Param("runTag")}
	d.Param("tools")
	d.Param(SkillsRootParam)
	d.Param("repo")
	p.base = d.Param("base")
	d.RunKey(p.slug)
	return p
}

// SuperDesign is the superdesign entry: super-design on a goal, its design
// roast included, in the integration worktree; it stops where super-design
// stops and runs no code phase.
func SuperDesign() *wf.Def { return buildSuperDesign(Design()) }

func buildSuperDesign(designChild wf.Child[DesignInput, DesignResult]) *wf.Def {
	d := wf.New(EntrySuperDesign).Version(1)
	ps := declareEntryParams(d)
	goal := d.Param("goal")
	p := newEntryPrelude(d, ps.slug, ps.base, "super-auto", PhaseDesign)
	type (
		Design         struct{}
		Ready          struct{}
		Review         struct{}
		CappedBlocking struct{}
		Stopped        struct{}
	)
	design := wf.NewSub[Design](d, designChild, func(c wf.Ctx) DesignInput {
		return DesignInput{Goal: c.Param(goal), Run: wf.RefOf(c, p.runMD), Options: wf.OptionsOf(c, p.opts),
			IntegrationWorktree: p.worktree(c)}
	})
	ready := wf.NewTerminal[Ready](d, wf.Success)
	review := wf.NewTerminal[Review](d, wf.Stopped)
	capped := wf.NewTerminal[CappedBlocking](d, wf.Stopped)
	stopped := wf.NewTerminal[Stopped](d, wf.Stopped)
	p.connect(design)
	wf.Consumes(design, p.runMD)
	// Every exit records the epic the design filed, stopped ones included: a
	// design that stopped after Decompose still left an epic to hand to
	// super-code. The engine's own status carries no client value, so the
	// terminal JSON the client owns is DesignStatusPath.
	design.Exits(
		wf.OnExit[DesignReady](design.To(ready, "design ready: the epic is filed").With(designEpicRecord("ready")...)),
		wf.OnExit[DesignReview](design.To(review, "plan one-shot: design-review pending").With(designEpicRecord("review")...)),
		wf.OnExit[DesignCappedBlocking](design.To(capped, "design roast capped with Blocking findings").With(designEpicRecord("capped-blocking")...)),
		wf.OnExit[DesignStopped](design.To(stopped, "super-design stopped").With(designEpicRecord("stopped")...)),
	)
	return d
}

// DesignStatusPath is the superdesign entry's terminal status record, relative
// to the run's records root: {"epic": <id>, "outcome": <exit>}.
const DesignStatusPath = "design-status.json"

// PromoStopPath is the record a third unresolved promotion ISSUES leaves, relative to
// the run's records root: {"cause": <stop cause>, "issues": [<open findings>]}. The
// superdesign entry folds it into DesignStatusPath on a stopped outcome.
const PromoStopPath = "promo-stop.json"

// promoStopScript writes PromoStopPath ($1 path, $2 cause; stdin the open findings as a
// base64 JSON array of strings) through a temp file and a rename. The findings are agent
// free text, so they ride stdin: argv is bound and a {token} in a finding would be.

const promoStopScript = `mkdir -p "$(dirname "$1")" && t=$(mktemp "$1.XXXXXX") || exit 1
base64 -d | jq --arg cause "$2" '{cause: $cause, issues: .}' > "$t" && chmod 644 "$t" && mv "$t" "$1" || { rm -f "$t"; exit 1; }`

// promoStopEffect records the cause and the open findings of the promotion review that
// hit the cap.
func promoStopEffect(issues []string) wf.Effect {
	if issues == nil {
		issues = []string{}
	}
	b, _ := json.Marshal(issues)
	return shell.Effect(wf.KeyOf("promo-stop", "{slug}"),
		shell.Run("bash", "-c", promoStopScript, "promo-stop", inRecords(PromoStopPath), promoIssuesStopCause).
			WithStdin(base64.StdEncoding.EncodeToString(b)))
}

// designStatusScript writes the terminal status JSON ($1 path, $2 epic id, $3
// outcome, $4 the promotion stop record, merged in on a stopped outcome when present) through a temp file and a rename.
const designStatusScript = `mkdir -p "$(dirname "$1")" && t=$(mktemp "$1.XXXXXX") || exit 1
extra='{}'; if [ "$3" = stopped ] && [ -f "$4" ]; then extra=$(cat "$4") || exit 1; fi
jq -n --arg epic "$2" --arg outcome "$3" --argjson extra "$extra" '{epic: $epic, outcome: $outcome} + $extra' > "$t" && chmod 644 "$t" && mv "$t" "$1" || { rm -f "$t"; exit 1; }`

// designEpicRecord is the superdesign exit effects: the epic into run.md and
// the terminal status JSON.
func designEpicRecord(outcome string) []wf.Effect {
	return []wf.Effect{
		topSetField("epic", "{epicId}"),
		shell.Effect(wf.KeyOf("design-status", "{slug}"), shell.Run("bash", "-c", designStatusScript, "design-status",
			inRecords(DesignStatusPath), "{epicId}", outcome, inRecords(PromoStopPath))),
	}
}

// SuperCode is the supercode entry: super-code over an existing epic in the
// integration worktree, running its own sweep (no caller defers it).
func SuperCode() *wf.Def { return buildSuperCode(Code()) }

func buildSuperCode(codeChild wf.Child[CodeInput, CodeResult]) *wf.Def {
	d := wf.New(EntrySuperCode).Version(1)
	ps := declareEntryParams(d)
	epic := d.Param("epic")
	// run.md's idea line; derived from the epic id by default.
	d.Param("goal")
	d.Param(SuiteParam).Alias("sweepCommand", "test-command")
	p := newEntryPrelude(d, ps.slug, ps.base, "super-code", PhaseCode)
	type (
		Code    struct{}
		Drained struct{}
		Budget  struct{}
		Outage  struct{}
		Blocked struct{}
		Stalled struct{}
	)
	code := wf.NewSub[Code](d, codeChild, func(c wf.Ctx) CodeInput {
		return CodeInput{
			EpicID:         c.Param(epic),
			WorktreePath:   p.worktree(c),
			Worktree:       wf.RefOf(c, p.wtArt),
			RunTag:         c.Param(ps.runTag),
			LedgerPath:     strings.ReplaceAll(CodeLedgerPath, "{slug}", c.Param(ps.slug)),
			ProgressPath:   strings.ReplaceAll(ProgressLedgerPath, "{epic}", c.Param(epic)),
			InvocationID:   "code",
			DeferSweep:     false,
			RootAcceptance: "super-code",
			Options:        wf.OptionsOf(c, p.opts),
		}
	})
	drained := wf.NewTerminal[Drained](d, wf.Success)
	budget := wf.NewTerminal[Budget](d, wf.Stopped)
	outage := wf.NewTerminal[Outage](d, wf.Stopped)
	blocked := wf.NewTerminal[Blocked](d, wf.Stopped)
	stalled := wf.NewTerminal[Stalled](d, wf.Stalled)
	p.connect(code)
	wf.Consumes(code, p.runMD, p.wtArt)
	code.Exits(
		wf.OnExit[CodeDrained](code.To(drained, "drained: the epic's work is closed")),
		wf.OnExit[CodeBudget](code.To(budget, "budget stop: run next again to relaunch")),
		wf.OnExit[CodeOutage](code.To(outage, "outage stop: run next again to relaunch")),
		wf.OnExit[CodeBlocked](code.To(blocked, "blocked: blocker beads filed")),
		wf.OnExit[CodeStalled](code.To(stalled, "stalled: no progress")),
	)
	return d
}

// SuperRoast is the superroast entry: one super-roast round in the workspace,
// of a design doc (mode=design, target=<doc>) or a change (mode=pr,
// target=<base>..<head>, or a branch diffed against the base param).
func SuperRoast() *wf.Def { return buildSuperRoast(Roast()) }

func buildSuperRoast(roastChild wf.Child[RoastInput, RoastResult]) *wf.Def {
	d := wf.New(EntrySuperRoast).Version(1)
	ps := declareEntryParams(d)
	mode := d.Param("mode")
	target := d.Param("target")
	type (
		PreflightTracker struct{}
		Workspace        struct{}
		RunDir           struct{}
		Roast            struct{}
		Converged        struct{}
		NotConverged     struct{}
		Capped           struct{}
		Degraded         struct{}
		StopHard         struct{}
	)
	opts := wf.Options[Options](d)
	trackerOK := wf.NewEnum(d, "tracker-ok", true, false)
	trackerProbe := bd.Ready("")
	tracker := wf.NewCompute[PreflightTracker, bool](d, func(c wf.Ctx) (bool, error) {
		_, err := wf.Observed(c, trackerProbe)
		return err == nil, nil
	})
	wf.DoneWhen(tracker, trackerProbe, "bd answers a read-only query: the tracker is installed and initialised")
	// The roast reads and writes in the workspace itself: {integrationWorktree}
	// and {workdir} are bound to it.
	workspace := wf.NewCompute[Workspace, BaseRecord](d, func(c wf.Ctx) (BaseRecord, error) {
		return BaseRecord{Branch: c.Param(ps.base), Worktree: ".", Workdir: "."}, nil
	})
	// The roast writes its args, report and findings under {records}; the
	// engine creates it on first use, and this step makes the dependency explicit.
	runDir := shell.Command[RunDir](d, shell.Run("mkdir", "-p", inRecords(""))).In("{workdir}")
	made := wf.NewEnum(d, "run-dir-made", true, false)
	roast := wf.NewSub[Roast](d, roastChild, func(c wf.Ctx) RoastInput {
		in := RoastInput{Mode: RoastMode(c.Param(mode)), Head: "HEAD", Iteration: 1, Cap: RoastDefaultCap,
			Options: wf.OptionsOf(c, opts)}
		t := c.Param(target)
		switch in.Mode {
		case ModeDesign:
			in.Target = wf.Ref[Spec]{Path: t}
		case ModePR:
			in.Readiness = ReadinessStandalone // no run produced this range
			if _, head, ok := strings.Cut(t, ".."); ok {
				in.Head = head
			} else {
				in.Head = t
			}
		}
		return in
	})
	converged := wf.NewTerminal[Converged](d, wf.Success)
	notConverged := wf.NewTerminal[NotConverged](d, wf.Success)
	capped := wf.NewTerminal[Capped](d, wf.Stopped)
	degraded := wf.NewTerminal[Degraded](d, wf.Stopped)
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)

	tracker.Observes(trackerProbe)
	tracker.Retry(wf.Retry[PreflightTracker](wf.Const(1), tracker.To(stopHard, "PreflightTracker failed x1")).
		OnClass(wf.Unavailable, tracker.To(stopHard, "tracker read unavailable: stop (hard)")))
	tracker.RouteCases(wf.Cases[PreflightTracker, bool](func(ok bool) bool { return ok }, trackerOK,
		wf.On(true, tracker.To(workspace, "bd --version and bd list succeed")),
		wf.On(false, tracker.To(stopHard, "tracker unavailable: stop (hard)")),
	))
	workspace.RouteCases(topNext[Workspace, BaseRecord](workspace.To(runDir, "roast in the workspace")))
	runDir.RouteCases(wf.Cases[RunDir, wf.RunResult](func(r wf.RunResult) bool { return r.Exit == 0 }, made,
		wf.On(true, runDir.To(roast, "run dir present")),
		wf.On(false, runDir.To(stopHard, "run dir not created: stop (hard)")),
	))
	roast.Exits(
		wf.OnExit[RoastConverged](roast.To(converged, "converged")),
		wf.OnExit[RoastNotConverged](roast.To(notConverged, "findings: see the report")),
		wf.OnExit[RoastCapped](roast.To(capped, "roast cap reached")),
		wf.OnExit[RoastDegraded](roast.To(degraded, "degraded round")),
	)
	return d
}
