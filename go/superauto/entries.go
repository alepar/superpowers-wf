package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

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

// epicTreeBeadsScript prints, as a JSON array, every bead in the epic's tree
// ($2, by parent-child links via the epic-tree script $1), open and closed, except
// the root epic $2 itself (epic-tree's first line): the report lists the work under it.
// jq missing is an error: epic-tree itself prints the JQ_UNAVAILABLE line and exits 4.
const epicTreeBeadsScript = `set -euo pipefail
ids=$(mktemp)
trap 'rm -f "$ids"' EXIT
bash "$1" "$2" > "$ids"
bd list --all --json --limit 0 | jq -c --rawfile ids "$ids" --arg epic "$2" '($ids | split("\n") | map(select(. != ""))) as $t | [.[] | select(.id != $epic and (.id as $i | $t | index($i))) | {id, title, status, labels}]'`

// Entry definition names: what `./super run <entry>` takes.
const (
	EntrySuperAuto   = "superauto"
	EntrySuperCode   = "supercode"
	EntrySuperDesign = "superdesign"
	EntrySuperRoast  = "superroast"
)

// What each entry's units do beyond the workflow commands (wf Def.Describe):
// the coordinator bootstrap and every spawn brief state it, so a permission
// checker reading only that context sees the expected work. One phrase of at
// most 128 characters; the driver skills' "What this run does" says the same
// at length (spw-zah). A development run pushes or merges into the base only
// when the person chooses that at the finish menu.
const (
	describeDevelopment = "use the repo's bd tracker, git in the run's branch and worktrees, and its build and tests; push only at the finish choice"
	describeDesign      = "write and commit the spec, and file the bd task tree, as prompted, with git in the run's branch and worktree; never push"
	describeRoast       = "review the target read-only; write only assigned scratch and run records; never commit, push or change the tracker"
)

// RoastDefaultCap is the iteration cap of a standalone roast, the cap
// super-design and super-auto give their first round.
const RoastDefaultCap = 3

// EntryInput and EntryResult type the three entries that have an epic: the
// terminal result JSON of a run (run_ended) carries the epic id, empty when the
// run stopped before one was filed. The epic is also an epic: line of run.md.
type (
	EntryInput  struct{}
	EntryResult struct {
		EpicID string `json:"epicId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		// RootAcceptance is supercode's finish decision on the root epic:
		// closed, or why it stayed open (FinishResult.RootAcceptance).
		RootAcceptance string `json:"rootAcceptance,omitempty"`
	}
)

// yieldEpic makes t yield the run's epic; the definition is typed by
// wf.Typed[EntryInput, EntryResult].
func yieldEpic[S any](t *wf.Terminal[S], epic func(c wf.Ctx) string) {
	wf.Yield(t, func(c wf.Ctx) EntryResult { return EntryResult{EpicID: epic(c)} })
}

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
	// yieldStop makes the prelude's hard stop yield the run's epic.
	yieldStop func(epic func(c wf.Ctx) string)
	connect   func(next wf.State)
}

// skill and phase head run.md: the entry's skill name and its first phase; a
// non-empty epic is written as run.md's epic: line at creation.
func newEntryPrelude(d *wf.Def, slug wf.Param, base wf.Param, skill string, phase Phase, epic string) entryPrelude {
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
	tracker := wf.NewCompute[PreflightTracker](d, func(c wf.Ctx) (bool, error) {
		return trackerReady(c, trackerProbe)
	})
	wf.DoneWhen(tracker, trackerProbe, "bd answers a read-only query: the tracker is installed and initialised")
	flags := wf.NewCompute[Flags](d, func(c wf.Ctx) (Options, error) {
		return wf.OptionsOf(c, opts), nil
	})
	baseProbe := git.MergeBase("{repo}", "{base}", "HEAD")
	tree := func(c wf.Ctx) string { return strings.ReplaceAll(topWorktreePath, "{slug}", c.Param(slug)) }
	workspace := wf.NewCompute[Workspace](d, func(c wf.Ctx) (BaseRecord, error) {
		mb, err := wf.Observed(c, baseProbe)
		return BaseRecord{Branch: c.Param(base), Commit: mb, Worktree: tree(c), Workdir: tree(c)}, err
	})
	wf.DoneWhen(workspace, git.WorktreeList("{repo}"), "the integration worktree is already listed on its super-auto/ branch")
	script, ideaArg, ideaStdin := runMDCreateScript, "{goal}", ""
	if phase == PhaseDesign {
		script, ideaArg, ideaStdin = runMDCreateFromStdinScript, "", "{goal}"
	}
	writeRunMD := shell.Command[WriteRunMD](d, shell.Run("bash", "-c", script, "run-md", inRecords(RunMDPath), "{slug}",
		"{planOneShot}", "{skipPlanRoast}", "{skipCodeRoast}", "{autonomous}", "{tools}", "{runTag}",
		"{assets}/super-code/scripts/context-preflight", ideaArg, "{base}", "{repo}/"+topWorktreePath+"/docs/superpowers/runs/{slug}/run.md",
		skill, string(phase), epic, "", runRecordAsset).WithStdin(ideaStdin))
	createRunMD := Invoke[CreateRunMD](d, RunMarkerRegister,
		"--skill", skill, "--worktree", wf.PathTemplate("{integrationWorktree}"), "--workspace", wf.PathTemplate("{workspace}"),
		"--run-md", inRecords(RunMDPath), "--run-tag", "{runTag}")
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)

	p := entryPrelude{start: tracker, opts: opts, stopHard: stopHard,
		yieldStop: func(epic func(c wf.Ctx) string) { yieldEpic(stopHard, epic) }}
	p.baseArt = wf.NewArtifact[BaseRecord](workspace, "base", inRecords(BaseRecordPath))
	p.wtArt = wf.NewArtifact[WorktreeRecord](workspace, "integration-worktree", inRecords(WorktreeRecordPath))
	p.runMD = wf.NewArtifact[RunMD](createRunMD.Cmd, "run.md", inRecords(RunMDPath))
	p.worktree = func(c wf.Ctx) string { return wf.ComputedOf(c, workspace).Worktree }
	wf.Consumes(createRunMD.Cmd, p.baseArt, p.wtArt)

	tracker.Observes(trackerProbe)
	tracker.Retry(wf.Attempts(1, tracker.To(stopHard, "PreflightTracker failed x1")).
		OnClassBackoff(wf.Unavailable, tracker.To(stopHard, "tracker read unavailable after backoff: check that bd answers in the workspace, then resume"),
			30*time.Second, time.Minute, 2*time.Minute))
	workspace.Observes(baseProbe)
	workspace.Retry(wf.Attempts(1, workspace.To(stopHard, "Workspace failed x1")).
		OnClass(wf.Unavailable, workspace.To(stopHard, "base read unavailable: stop (hard)")).
		OnClass(wf.Blocked, workspace.To(stopHard, "integration worktree not added: stop (hard)")))
	wf.RouteValue(tracker, trackerOK,
		wf.On(true, tracker.To(flags, "bd --version and bd list succeed")),
		wf.On(false, tracker.To(stopHard, "bd not usable in the workspace (bd --version or bd ready failed): install bd and run bd init, then resume").Ends(endsEnvironment)),
	)
	d.Param(DepthParam)
	flags.RouteCases(topNext[Flags, Options](flags.To(workspace, "flags resolved")))
	workspace.RouteCases(topNext[Workspace, BaseRecord](workspace.To(writeRunMD, "worktree cut, base observed").With(
		git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"))))
	writeRunMD.RouteCases(wf.Cases(func(r wf.RunResult) bool { return r.Exit == 0 }, wrote,
		// A successor finds its predecessor's run.md carried into its records
		// (the script leaves it alone) and records the predecessor line.
		wf.On(true, writeRunMD.To(createRunMD.Cmd, "run.md written").Optional().With(setPredecessor())),
		wf.On(false, writeRunMD.To(stopHard, "run.md not written: make the run's records dir writable, then resume").Ends(endsEnvironment)),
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
	d.Param("repo")
	p.base = d.Param("base")
	d.RunKey(p.slug)
	return p
}

// SuperDesign is the superdesign entry: super-design on a goal, its design
// roast included, in the integration worktree; it stops where super-design
// stops and runs no code phase.
func SuperDesign() *wf.Def {
	// sw-kxdv: the declared enums keep the journal's JSON strings.
	return buildSuperDesign(Design()).Migrations(wf.Migration{
		FromHash: "sha256:d70684b486f2f9d4", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-bk47: the grep -q pipelines in its scripts became redirections;
		// outputs and recorded state are unchanged.
		FromHash: "sha256:5151ed4cbe6d00db", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-y7pu 6c2a: report-status reads the run's facts through the run
		// record; a legacy run.md that writes a field twice now reads its
		// first line. No journaled shape changes.
		FromHash: "sha256:b8322f8b91eb98f5", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-y7pu 6c3: run.json types roastCodeExit, roastCodeCapped and the
		// buckets' review and sweep. No journaled shape changes.
		FromHash: "sha256:17f2694d1215cdf3", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-y1sf: an Uncertain route for each idempotent command, with typed
		// re-check states. No journaled shape changes.
		FromHash: "sha256:710099ec800b69b7", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-0owe: a step-back round with nothing open above Nit writes the
		// plain local record without dispatching the seat (StepSelect). No
		// journaled shape changes.
		FromHash: "sha256:7fbad077e087ecd5", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-478p: an undecidable effect takes the state's Blocked route
		// (OnFailureAs(Uncertain, Blocked)). New edges only; no journaled shape changes.
		FromHash: "sha256:d0717f05ba05a0ae", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-0owe: the forced step-back prompt changes. New submissions require
		// target. Accepted outputs and records carry over, and routes stay the same.
		FromHash: "sha256:7741d5bb623f0d3a", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-50q / sw-pmvy: SweepWire batches its bd dependency edges via
		// bd.DepAddBatch and collection-records.cjs reads SQLite run.db. No
		// journaled shape changes.
		FromHash: "sha256:e0c6752be0b7a235", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-m0jk step 1: RoastAssembler binds super-code/assembler-prompt.md and
		// standalone review-inputs directly, removing RoastAssembleText. No
		// journaled output or record shape changes.
		FromHash: "sha256:2c57ec574091dd37", ToHash: "sha256:34cf422415c904d6",
	}, wf.Migration{
		// sw-m0jk step 2: retired JS/ordinary-subagents coordinator and bound
		// legacy script/asset text. No Go state or record shape changes.
		FromHash: "sha256:9434c83679e26ddd", ToHash: "sha256:34cf422415c904d6",
	})
}

func buildSuperDesign(designChild wf.Child[DesignInput, DesignResult]) *wf.Def {
	d := wf.New(EntrySuperDesign).Version(1).Assets(buildAssets()).Describe(describeDesign)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	d.Param(measurementExecutableParam).Path(wf.WorkspaceRelative)
	ps := declareEntryParams(d)
	goal := d.Param("goal")
	p := newEntryPrelude(d, ps.slug, ps.base, "super-design", PhaseDesign, "")
	wf.Typed[EntryInput, EntryResult](d)
	type (
		Design         struct{}
		DesignParked   struct{}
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
	// A design ready with findings parked (the spent round budget parks
	// them) is delivered but not ready: the run ends partial, as super-auto's
	// does, and the status record says so (57049267 review round 1).
	parkedLedger := ledgerObservation()
	parked := wf.NewCompute[DesignParked](d, func(c wf.Ctx) (designParkedOut, error) {
		l, err := observedLedger(c, parkedLedger)
		if err != nil {
			return designParkedOut{}, err
		}
		// A gap the design proceeded past (a `[gap]` line of a promotion
		// ledger, or a ledger that cannot be read) is not ready either:
		// the same readers super-auto's readiness uses.
		r, err := wf.Observed(c, promoLedgersObs)
		if err != nil {
			return designParkedOut{}, err
		}
		if r.Exit != 0 {
			return designParkedOut{}, fmt.Errorf("promotion ledgers read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
		}
		gaps := len(designGaps(r.Stdout)) + len(designGapsUnreadable(r.Stdout))
		return designParkedOut{Parked: parkedFindings(l) > 0 || gaps > 0}, nil
	}).Observes(parkedLedger, promoLedgersObs)
	// An unreadable ledger is not ready: the failure edge counts it, since a
	// failed compute leaves no output to read (26bb5927 post-cap).
	parkedUnread := d.Counter("designParkedUnread")
	ready.PartialWhen(func(c wf.Ctx) bool { return c.Count(parkedUnread) > 0 || wf.ComputedOf(c, parked).Parked })
	review := wf.NewTerminal[Review](d, wf.Stopped)
	capped := wf.NewTerminal[CappedBlocking](d, wf.Stopped)
	stopped := wf.NewTerminal[Stopped](d, wf.Stopped)
	epicOf := func(c wf.Ctx) string { return wf.ChildResult(c, design).EpicID }
	p.yieldStop(epicOf)
	yieldEpic(ready, epicOf)
	yieldEpic(review, epicOf)
	yieldEpic(capped, epicOf)
	yieldEpic(stopped, epicOf)
	p.connect(design)
	wf.Consumes(design, p.runMD)
	// Every exit records the epic the design filed, stopped ones included: a
	// design that stopped after Decompose still left an epic to hand to
	// super-code. The engine's own status carries no client value, so the
	// terminal JSON the client owns is DesignStatusPath.
	design.Exits(
		wf.OnExit[DesignReady](design.To(parked, "design ready: the epic is filed").Optional().With(topSetField("epic", "{epicId}"))),
		wf.OnExit[DesignReview](design.To(review, "plan one-shot: design-review pending").Ends(endsHuman).Optional().With(designEpicRecord("review")...)),
		wf.OnExit[DesignCappedBlocking](design.To(capped, "design roast capped with Blocking findings").Optional().With(designEpicRecord("capped-blocking")...)),
		wf.OnExit[DesignStopped](design.To(stopped, "super-design stopped").Optional().With(designEpicRecord("stopped")...)),
		wf.OnExit[DesignBaselineStopped](design.To(stopped, baselineStopReason).Optional().Ends(baselineStopReason).With(designEpicRecord("stopped")...)),
	)
	parkedEnum := wf.NewEnum(d, "design-parked", true, false)
	parked.RouteCases(wf.Cases(func(o designParkedOut) bool { return o.Parked }, parkedEnum,
		wf.On(false, parked.To(ready, "nothing parked: ready").Optional().With(designEpicRecord("ready")[1])),
		wf.On(true, parked.To(ready, "findings parked: delivered, not ready").Optional().With(designEpicRecord("partial")[1]))))
	parked.Retry(wf.Attempts(1, parked.To(ready, "ledger unreadable: delivered, not ready").Optional().With(designEpicRecord("partial")[1], parkedUnread.Inc())))
	return d
}

// designParkedOut is DesignParked's answer: whether the design ledger holds
// live parked findings. The status record's epic binds from the design's
// result, never from this output.
type designParkedOut struct {
	Parked bool `json:"parked"`
}

// parkedFindings is the ledger's live parked Blocking and Should-fix
// entries: escalated, parked, not since settled.
func parkedFindings(l Ledger) int {
	n := 0
	for _, e := range l.Entries {
		if e.Status == StatusEscalated && e.Parked && (e.Severity == "Blocking" || e.Severity == "Should-fix") {
			n++
		}
	}
	return n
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

// designStatusScript writes the terminal status JSON ($1 path, $2 epic id, $3
// outcome, $4 the promotion stop record and $5 the graph gate's, each merged in
// on a stopped outcome when present, the gate's last, and $6 the scope
// decisions log) through a temp file and a rename. jq reads every record from
// its file: a document in argv dies past the kernel's 128 KiB per-argument
// limit, and these records grow with the scope.
const designStatusScript = `mkdir -p "$(dirname "$1")" && t=$(mktemp "$1.XXXXXX") || exit 1
records=()
if [ "$3" = stopped ] && [ -f "$4" ]; then records+=("$4"); fi
if [ "$3" = stopped ] && [ -n "${5:-}" ] && [ -f "$5" ]; then records+=("$5"); fi
decisions=/dev/null
if [ -n "${6:-}" ] && [ -f "$6" ]; then decisions=$6; fi
jq -n --arg epic "$2" --arg outcome "$3" --slurpfile decisions "$decisions" '
  (reduce inputs as $r ({}; . + $r)) as $extra
  | ($decisions | (map(select(.id == "scope-initial") | .record) | last) as $initial
    | if $initial == null then null else
      (map(select(.id | startswith("scope/")) | .record)) as $ds
      | {initial: $initial, limits: (reduce $ds[] as $d ($initial; if $d.answer == "extend" then .[$d.dimension] = $d.value else . end)), frozen: any($ds[]; .answer == "freeze"), decisions: $ds}
      end) as $scope
  | {epic: $epic, outcome: $outcome} + $extra + (if $scope == null then {} else {scope: $scope} end)' "${records[@]}" /dev/null > "$t" && chmod 644 "$t" && mv "$t" "$1" || { rm -f "$t"; exit 1; }`

// designEpicRecord is the superdesign exit effects: the epic into run.md and
// the terminal status JSON.
func designEpicRecord(outcome string) []wf.Effect {
	return []wf.Effect{
		topSetField("epic", "{epicId}"),
		shell.Effect(wf.KeyOf("design-status", "{slug}"), shell.RunWith("bash", "-c", designStatusScript, "design-status",
			effectRecordPath(DesignStatusPath), "{epicId}", outcome, effectRecordPath(PromoStopPath), effectRecordPath(GraphGateStopPath), effectRecordPath(scopeBudgetHistoryPath))),
	}
}

// SuperCode is the supercode entry: super-code over an existing epic in the
// integration worktree, running its own sweep (no caller defers it). A drained
// run goes through a report step to the phase-7 finish, whose menu is reserved;
// a drained run that is not ready with fileable Blocking or Should-fix findings
// first passes the fix-or-menu gate (spec D4, D5), at most FixRoundCap times.
func SuperCode() *wf.Def {
	// sw-kxdv: the declared enums keep the journal's JSON strings.
	return buildSuperCode(Code(), Finish()).Migrations(wf.Migration{
		FromHash: "sha256:1032b0080440a74c", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-bk47: the grep -q pipelines in its scripts became redirections;
		// outputs and recorded state are unchanged.
		FromHash: "sha256:eb6784fa559c5e0b", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-y7pu 6c2a: report-status reads the run's facts through the run
		// record; a legacy run.md that writes a field twice now reads its
		// first line. No journaled shape changes.
		FromHash: "sha256:42a587c4adbca653", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-y7pu 6c2b: a run that keeps the run record reads its approval
		// records from run.json. No journaled shape changes.
		FromHash: "sha256:4827b04302fd1d24", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-y7pu 6c3: run.json types roastCodeExit, roastCodeCapped and the
		// buckets' review and sweep. No journaled shape changes.
		FromHash: "sha256:3d06b8c40ad7e683", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-qexo: stop-run-processes treats a zombie as gone and takes
		// --run-start, which remove-task-worktree passes through. No
		// journaled shape changes.
		FromHash: "sha256:dc98b97cce23578b", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-y1sf: an Uncertain route for each idempotent command, with typed
		// re-check states. No journaled shape changes.
		FromHash: "sha256:96f479db9c2888ec", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-0kn7: stop-run-processes also excuses a privileged process
		// that started during the run under a parent of another user with
		// no run ancestor (an ssh login). No journaled shape changes.
		FromHash: "sha256:756bb82bb1a40285", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-478p: an undecidable effect takes the state's Blocked route
		// (OnFailureAs(Uncertain, Blocked)). New edges only; no journaled shape changes.
		FromHash: "sha256:bb9348b22c49e621", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-0owe: the amendment prompt calls out the optional local alternative
		// in the step-back record. Journaled values and routes stay the same.
		FromHash: "sha256:ceccde68c4b2f2d2", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-50q / sw-pmvy: report-status passes the engine's {predecessor}
		// binding to collection-records.cjs instead of reading the run journal.
		// No journaled shape changes.
		FromHash: "sha256:29f0cf657c00fbbb", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-m0jk step 1: RoastAssembler binds super-code/assembler-prompt.md and
		// standalone review-inputs directly, removing RoastAssembleText. No
		// journaled output or record shape changes.
		FromHash: "sha256:6ea6fa646e606dfa", ToHash: "sha256:c3f871a4b4859fab",
	}, wf.Migration{
		// sw-m0jk step 2: retired JS/ordinary-subagents coordinator and bound
		// legacy script/asset text. No Go state or record shape changes.
		FromHash: "sha256:c178ed153be73f01", ToHash: "sha256:c3f871a4b4859fab",
	})
}

// The gate check's routes and the gate's answers.
const (
	gateReady   = "ready"
	gateNothing = "nothing-to-file"
	gateCapped  = "capped"
	gateAsk     = "ask"
	gateFix     = "fix"
	gateMenu    = "menu"
)

// finalReviewPunchItems are the fix loop's punch items for the code ledger's
// open final-review findings (openFinalReviewEntries) that the round's items
// do not already cover (by ledger entry) and the punch list did not defer:
// each with its entry, so the fix bead records the attempt.
func finalReviewPunchItems(l Ledger, have []topPunchItem, deferred []string) []topPunchItem {
	var out []topPunchItem
	for _, e := range openFinalReviewEntries(l) {
		key := e.ID
		if len(e.Keys) > 0 {
			key = e.Keys[0]
		}
		if slices.ContainsFunc(have, func(it topPunchItem) bool { return e.is(it.Entry) }) || slices.Contains(deferred, key) {
			continue
		}
		out = append(out, topPunchItem{Key: key, Title: fmt.Sprintf("%s (%s)", e.Text, e.Anchor),
			Description: e.Text + " (a " + e.Severity + " finding of the final review, open in the findings ledger)", Location: e.Anchor, Paths: e.Paths, Entry: e.ID, Ref: e.Ref()})
	}
	return out
}

// finalReviewItems is supercode's FixItemSource: the open Blocking and Should-fix
// findings of the final review that ran last, as punch items. Nothing else is
// filed; the other findings' keys are deferred, and their record is that
// review's markdown (report.md lists them in Open issues).
func finalReviewItems(r CodeResult) (items []topPunchItem, deferred []string) {
	if r.ReviewResult == nil {
		return nil, nil
	}
	for _, f := range keptFindings(r.ReviewResult.Findings) {
		if f.Severity != SeverityBlocking && f.Severity != SeverityShouldFix {
			deferred = append(deferred, FindingKey(f.Path, f.Title))
			continue
		}
		items = append(items, topPunchItem{Key: FindingKey(f.Path, f.Title), Title: fmt.Sprintf("%s (%s)", f.Title, f.Path),
			Description: f.Detail, Location: f.Path.String()})
	}
	return items, deferred
}

// reportEntryOut is ReportEntry's output: the measurement of the Code call that
// ran last, which the edge out writes as the codeBuckets sweep line.
type reportEntryOut struct {
	Measurement SuiteMeasurement `json:"measurement"`
}

func buildSuperCode(codeChild wf.Child[CodeInput, CodeResult], finishChild wf.Child[FinishInput, FinishResult]) *wf.Def {
	d := wf.New(EntrySuperCode).Version(1).Assets(buildAssets()).Describe(describeDevelopment)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	ps := declareEntryParams(d)
	epic := d.Param("epic")
	// run.md's idea line; derived from the epic id by default.
	d.Param("goal")
	d.Param(SuiteParam).Alias("sweepCommand", "test-command")
	buildCommand := d.Param(BuildParam)
	// The report step's status snapshot runs the measurement executable.
	d.Param("skillVersion")
	d.Param(measurementExecutableParam).Path(wf.WorkspaceRelative)
	p := newEntryPrelude(d, ps.slug, ps.base, "super-code", PhaseCode, "{epic}")
	wf.Typed[EntryInput, EntryResult](d)
	type (
		Code                 struct{}
		Drained              struct{}
		Budget               struct{}
		Outage               struct{}
		Blocked              struct{}
		Stalled              struct{}
		FixGateCheck         struct{}
		ReviewRouteBack      struct{}
		FixGate              struct{}
		ReportEntry          struct{}
		ReportStatusSnapshot struct{}
		ReportInputs         struct{}
		ReportHead           struct{}
		ReportRender         struct{}
		ReportStalled        struct{}
		Report               struct{}
		Finish               struct{}
	)
	codeInput := func(invocation func(c wf.Ctx) string) func(c wf.Ctx) CodeInput {
		return func(c wf.Ctx) CodeInput {
			return CodeInput{
				EpicID:         c.Param(epic),
				WorktreePath:   p.worktree(c),
				Worktree:       wf.RefOf(c, p.wtArt),
				RunTag:         c.Param(ps.runTag),
				LedgerPath:     strings.ReplaceAll(CodeLedgerPath, "{slug}", c.Param(ps.slug)),
				ProgressPath:   strings.ReplaceAll(ProgressLedgerPath, "{epic}", c.Param(epic)),
				InvocationID:   invocation(c),
				DeferSweep:     false,
				RootAcceptance: "super-code",
				Options:        wf.OptionsOf(c, p.opts),
			}
		}
	}
	code := wf.NewSub[Code](d, codeChild, codeInput(func(wf.Ctx) string { return "code" }))
	// reenter is the fix round's Code call (FixLoop declares it below).
	var reenter *wf.Sub[ReenterCode, CodeInput, CodeResult]
	// lastCode is the CodeResult of the Code call that ran last (a fix round's
	// ReenterCode once one has run): the one result the gate check and the report
	// step read.
	lastCode := func(c wf.Ctx) CodeResult {
		if r := wf.ChildResult(c, reenter); r.Outcome != "" {
			return r
		}
		return wf.ChildResult(c, code)
	}
	drained := wf.NewTerminal[Drained](d, wf.Success)
	budget := wf.NewTerminal[Budget](d, wf.Stopped)
	outage := wf.NewTerminal[Outage](d, wf.Stopped)
	blocked := wf.NewTerminal[Blocked](d, wf.Stopped)
	stalled := wf.NewTerminal[Stalled](d, wf.Stalled)
	epicOf := func(c wf.Ctx) string { return c.Param(epic) }
	p.yieldStop(epicOf)
	yieldEpic(budget, epicOf)
	yieldEpic(outage, epicOf)
	yieldEpic(blocked, epicOf)
	p.connect(code)
	wf.Consumes(code, p.runMD, p.wtArt)

	// ------------------------------------------------ the fix-or-menu gate
	// After each drained Code or ReenterCode, the gate check applies spec D4's
	// routing table. FixRoundCap bounds the fix rounds; fixRound moves only on the
	// gate's fix edge.
	fixRound := d.Counter("fixRound")
	gateRoutes := wf.NewEnum(d, "fix-gate-route", gateReady, gateNothing, gateCapped, gateAsk)
	gateAnswers := wf.NewEnum(d, "fix-gate-answer", gateFix, gateMenu)
	gateCheck := wf.NewCompute[FixGateCheck](d, func(c wf.Ctx) (string, error) {
		res := lastCode(c)
		switch items, _ := finalReviewItems(res); {
		case res.ReviewResult == nil:
			return gateNothing, nil
		case res.ReviewResult.Ready:
			return gateReady, nil
		case len(items) == 0:
			return gateNothing, nil
		case c.Count(fixRound) >= FixRoundCap:
			return gateCapped, nil
		}
		return gateAsk, nil
	})
	finalReviewArt := wf.NewArtifact[FinalReview](code, "final-review", inRecords(FinalReviewPath))
	fixGate := wf.NewGate[FixGate, string](d,
		"The final review left open Blocking or Should-fix findings; they are listed in the presented final review. Run a fix round, or go to the finish menu?",
		gateAnswers, wf.PolicyAnswerable).Presents(finalReviewArt)
	epicBeads := bd.ListByLabel("sp:{epic}")

	// ------------------------------------------------ the report step
	// No suite runs here: Code swept (DeferSweep false), and a red or invalid
	// suite ended at CodeBlocked inside it. Readiness is the CodeResult's.
	reportStalled := Invoke[ReportStalled](d, ReportStatusStalled, inRecords(RunMDPath), "--stalled", "report", "--predecessor", "{predecessor}")
	entryValue := func(c wf.Ctx) (reportEntryOut, error) {
		if m := lastCode(c).Measurement; m != nil {
			return reportEntryOut{Measurement: *m}, nil
		}
		return reportEntryOut{Measurement: SuiteMeasurement{Status: "unavailable"}}, nil
	}
	reportEntry := wf.NewCompute[ReportEntry](d, entryValue)
	// Site 4 of the findings contract (spec I3): the standalone final-review
	// fix-loop exit, before the report. Its fixer is FixLoop's ledger item
	// source (through ReviewRouteBack), budget FixRoundCap.
	reviewRouteBack := wf.NewCompute[ReviewRouteBack](d, func(wf.Ctx) (bool, error) { return true, nil })
	reviewProgress := progressLedgerRead(ProgressLedgerPath)
	reviewExit := ledgerExit(d, LedgerExitInputs{
		Owner:  OwnerCode,
		Site:   func(wf.Ctx) string { return "final-review" },
		Budget: func(wf.Ctx) int { return FixRoundCap },
		Fixer:  reviewRouteBack, Onward: reportEntry, Restart: blocked,
		// Budget is FixRoundCap.
		FixerVisits: ptr(wf.Const(FixRoundCap)),
		EpicBeads:   epicBeads, Head: git.RevParse("{integrationWorktree}", "HEAD"),
		Epic:       epicOf,
		Autonomous: wf.Field(p.opts, func(o *Options) *bool { return &o.Autonomous }).Is(true),
		Parked:     func(c wf.Ctx) bool { return wf.OptionsOf(c, p.opts).Autonomous },
		// Code entries land by the loop's own evidence (codeLanding).
		Progress: &reviewProgress,
		Landed:   codeLanding(reviewProgress),
	})
	itemsLedger := ledgerObservation()
	fixLoop := FixLoop(d, FixLoopInputs{
		Round:        fixRound,
		Epic:         epicOf,
		EpicTemplate: "{epic}",
		Code:         codeChild,
		CodeInput:    codeInput,
		Restart:      blocked,
		NoWork:       reviewExit.Check,
		Items: func(c wf.Ctx) ([]topPunchItem, []string, error) {
			items, deferred := finalReviewItems(lastCode(c))
			l, err := observedLedger(c, itemsLedger)
			if err != nil {
				return nil, nil, err
			}
			// Each item's entry, when exactly one code entry holds its key.
			for i := range items {
				if _, e, res := l.Resolve(OwnerCode, items[i].Key); res == Resolved {
					items[i].Entry, items[i].Ref = e.ID, e.Ref()
				}
			}
			return items, deferred, nil
		},
		Observes:    []wf.Reader{epicBeads},
		EpicBeads:   epicBeads,
		TitleFormat: "fix-final-{runTag}-%d: %s",
		TitleTag:    func(c wf.Ctx) string { return c.Param(ps.runTag) },
		LedgerSite:  "final-review",
		RouteBack:   func(c wf.Ctx) []string { return wf.ComputedOf(c, reviewExit.Check).RouteBack },
	})
	reviewRouteBackNext := reviewRouteBack.To(fixLoop.LedgerItems, "route-back: the fix loop")
	reviewRouteBack.RouteCases(topNext[ReviewRouteBack, bool](reviewRouteBackNext))
	reenter = fixLoop.ReenterCode
	statusSnapshot := shell.Command[ReportStatusSnapshot](d, shell.Run("true")).
		Key("status-snapshot", "{run}").Idempotent().Detached(5 * time.Minute)
	statusFile := shell.Observe(shell.Run("cat", inRecords(statusFileName)).In("{workdir}"))
	inputsValue := func(c wf.Ctx) (topReportInputs, error) {
		status, serr := wf.Observed(c, statusFile)
		if serr == nil && status.Exit != 0 {
			serr = fmt.Errorf("status.json exit %d", status.Exit)
		}
		out := topReportInputs{LastRoastReport: "none: no code roast ran", ContextGaps: contextGapsText(status.Stdout, serr),
			ContextSnapshot: serr == nil && strings.TrimSpace(status.Stdout) != ""}
		if serr == nil {
			out.Friction = frictionLines(status.Stdout)
		}
		if review := lastCode(c).ReviewResult; review != nil {
			out.Readiness = *review
		} else {
			out.Readiness = FinalReview{ReadyReasons: []string{"no final review ran"}}
		}
		return out, nil
	}
	reportInputs := wf.NewCompute[ReportInputs](d, inputsValue)
	reportInputs.Observes(statusFile)
	head := newReportHead[ReportHead](d)
	recordsObs := shell.Observe(shell.Run("printf", "%s", wf.PathTemplate("{records}")).In("{workdir}"))
	// The epic's tree by parent-child links (scripts/epic-tree), not by the sp:
	// label: a hand-made epic or a sub-epic carries no sp:<epic> label, so the
	// label list would leave its closed work out of the Changes section.
	treeBeadsObs := shell.Observe(shell.Run("bash", "-c", epicTreeBeadsScript, "epic-tree-beads", EpicTree.Argv[1], "{epic}").In("{workdir}"))
	statusLineObs := shell.Observe(shell.Run("bash", "{assets}/super-auto/scripts/report-status", inRecords(RunMDPath), "--tip", "{tip}", "--predecessor", "{predecessor}").In("{workdir}"))
	commitsObs, diffObs := reportCommitsObs(), reportDiffObs()
	conflictHistory := conflictHistoryObservation()
	renderValue := func(c wf.Ctx) (topReportOut, error) {
		observe := func(o wf.Observation[shell.Result]) (string, error) {
			r, err := wf.Observed(c, o)
			if err == nil && r.Exit != 0 {
				err = fmt.Errorf("report observation exit %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
			}
			return r.Stdout, err
		}
		records, err := observe(recordsObs)
		if err != nil {
			return topReportOut{}, err
		}
		status, err := observe(statusLineObs)
		if err != nil {
			return topReportOut{}, err
		}
		commits, err := observe(commitsObs)
		if err != nil {
			return topReportOut{}, err
		}
		diff, err := wf.Observed(c, diffObs)
		if err != nil {
			return topReportOut{}, err
		}
		treeJSON, err := observe(treeBeadsObs)
		if err != nil {
			return topReportOut{}, err
		}
		var beads []bd.Issue
		if err := json.Unmarshal([]byte(treeJSON), &beads); err != nil {
			return topReportOut{}, fmt.Errorf("epic tree beads: %w", err)
		}
		records = strings.TrimSpace(records)
		inputs := wf.ComputedOf(c, reportInputs)
		result := lastCode(c)
		changes := ChangeFacts{Commits: parseChangeCommits(commits), ClosedBeads: closedBeads(beads)}
		changes.Files, changes.Areas = parseDiffNames(diff)
		suiteStatus := ""
		if result.Measurement != nil {
			suiteStatus = result.Measurement.Status
		}
		in := ReportInput{StatusLine: strings.TrimSpace(firstLine(status)), Records: records, Review: inputs.Readiness,
			Gates: withFinalReviewGate(withBuildGate(reportGates(records, suiteStatus, inputs), c.Param(buildCommand)), result), Changes: changes, FinalReviewPath: latestReviewPath(result),
			Escalations: notReadyDecisions(inputs.Readiness), Friction: inputs.Friction}
		if suiteStatus != "" {
			in.SuiteReceiptPath = resolveRecords(records, SuiteReceiptPath)
		}
		reportLedger(c, &in)
		in.UnbriefedCapBlockers = capUnbriefedBlockers(in.Ledger, beads, c.Param(epic))
		reportScope(c, &in)
		in.RequirementDecisions = verifiedConflictNotes(c, c.Param(epic), conflictHistory)
		if err := reportParkedPromotions(c, &in); err != nil {
			return topReportOut{}, err
		}
		if err := reportParkedBeads(c, &in); err != nil {
			return topReportOut{}, err
		}
		if result.Measurement != nil {
			in.SweepEvidencePath = sweepEvidencePath(records, strings.ReplaceAll(ProgressLedgerPath, "{epic}", c.Param(epic)))
		}
		if result.ReviewResult == nil {
			in.Untested = append(in.Untested, "no final review ran; the branch's scope is unreviewed")
		}
		in.Escalations = append(in.Escalations, result.Counts.Escalated...)
		if result.Outcome == CodeConflictUnresolvedOutcome {
			in.Escalations = append(in.Escalations, result.ConflictSummary)
			in.Review.Ready = false
			in.Review.ReadyReasons = append(in.Review.ReadyReasons, "unresolved requirement conflict")
		}
		if held := heldTasks(result); len(held) > 0 {
			blockers, _ := wf.Observed(c, blockerBeads)
			in.Resume = heldResumeLine(EntrySuperCode, held, blockers)
		}
		elsewhere, _ := wf.Observed(c, verifyElsewhere("{epic}"))
		in.NotVerified = notVerifiedLines(elsewhere)
		return topReportOut{Report: portableReportText(composeReport(in), records), Handback: portableReportText(composeHandback(in), records), Status: in.StatusLine}, nil
	}
	render := wf.NewCompute[ReportRender](d, renderValue)
	render.Observes(recordsObs, statusLineObs, commitsObs, diffObs, treeBeadsObs, blockerBeads, reportLedgerObs, reportScopeObs, reportScopeGradeObs, verifyElsewhere("{epic}"), promoLedgersObs, parkedObs, conflictHistory)
	report := Invoke[Report](d, ReportStatus, inRecords(RunMDPath), "--tip", "{tip}", "--predecessor", "{predecessor}")

	reportArt := wf.NewArtifact[FinalReport](render, "report", inRecords(ReportPath))
	finish := wf.NewSub[Finish](d, finishChild, func(c wf.Ctx) FinishInput {
		return FinishInput{
			Report:       wf.RefOf(c, reportArt),
			Branch:       topSkillBranchPrefix + c.Param(ps.slug),
			BaseBranch:   c.Param(ps.base),
			Base:         wf.RefOf(c, p.baseArt),
			EpicID:       c.Param(epic),
			WorktreePath: p.worktree(c),
			Worktree:     wf.RefOf(c, p.wtArt),
			Outermost:    true,
			Phase:        PhaseReport,
			Tip:          wf.ComputedOf(c, head).Tip,
			Review:       wf.ComputedOf(c, reportInputs).Readiness,
			// The menu can sit parked while the branch moves: the root closes
			// only on the reported tip.
			RequireLandedTip: true,
			Options:          wf.OptionsOf(c, p.opts),
		}
	})
	// The hand-back after the menu names the root decision; a stalled finish
	// reports the root open.
	finishYield := func(c wf.Ctx) EntryResult {
		return EntryResult{EpicID: epicOf(c), RootAcceptance: wf.ChildResult(c, finish).RootAcceptance}
	}
	partialWhenNotReady(drained, finish, render)
	wf.Yield(drained, finishYield)
	wf.Yield(stalled, finishYield)
	rmReport := wf.NewArtifact[RunMD](report.Cmd, "run.md", inRecords(RunMDPath))
	wf.Consumes(report.Cmd, reportArt)
	wf.Consumes(finish, reportArt, p.baseArt, p.wtArt, rmReport)

	// Every route into the report step targets ReportEntry. Its edge writes the
	// codeBuckets sweep line and the report phase; the review line is Code's own.
	toSnapshot := reportEntry.To(statusSnapshot, "route into the report step")
	reportEntry.RouteCases(wf.CasesOpen(func(reportEntryOut) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[ReportEntry] {
			out, _ := entryValue(c)
			return toSnapshot.With(sweepFacts(out.Measurement), setPhase(string(PhaseReport)))
		}, toSnapshot.With(sweepFacts(SuiteMeasurement{Status: "unavailable"}), setPhase(string(PhaseReport))))).Otherwise(toSnapshot))
	reportEntry.Retry(wf.Attempts(1, reportEntry.To(reportStalled.Cmd, "ReportEntry failed x1")).
		OnClass(wf.Blocked, reportEntry.To(reportStalled.Cmd, "report entry facts not written: stalled")))
	statusSnapshot.Retry(wf.Attempts(2, statusSnapshot.To(reportInputs, "status snapshot failed twice: context modes unverified")).
		OnClass(wf.Blocked, statusSnapshot.To(reportInputs, "status snapshot blocked: context modes unverified")).
		// sw-y1sf: the engine cannot say whether the snapshot step ran (it runs
		// true; the snapshot is the success edge's). Take the success edge's
		// effect, so the snapshot is still written; its reader (statusFile,
		// contextGapsText) reports a missing one as a context gap.
		OnClass(wf.Uncertain, statusSnapshot.To(reportInputs, "status snapshot step uncertain: snapshot written").With(wf.StatusSnapshot(wf.KeyOf("status-snapshot", "{run}"), inRecords(statusFileName), true))))
	statusSnapshot.RouteCases(wf.CasesOpen(func(r wf.RunResult) bool { return r.Exit == 0 }, wf.On(true, statusSnapshot.To(reportInputs, "status snapshot written").With(wf.StatusSnapshot(wf.KeyOf("status-snapshot", "{run}"), inRecords(statusFileName), true)))).Otherwise(statusSnapshot.To(reportInputs, "status snapshot unavailable: context modes unverified")))
	toDraft := reportInputs.To(head, "report inputs computed")
	reportInputs.RouteCases(wf.CasesOpen(func(topReportInputs) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[ReportInputs] {
			out, _ := inputsValue(c)
			return toDraft.With(writeReadiness(out.Readiness))
		}, toDraft.With(writeReadiness(FinalReview{})))).Otherwise(toDraft))
	reportInputs.Retry(wf.Attempts(1, reportInputs.To(reportStalled.Cmd, "readiness facts unreadable")).OnClass(wf.Unavailable, reportInputs.To(reportStalled.Cmd, "readiness facts unavailable")).
		OnClass(wf.Blocked, reportInputs.To(reportStalled.Cmd, "readiness record not written: stalled")))
	head.Retry(wf.Attempts(1, head.To(reportStalled.Cmd, "run branch head unreadable")).OnClass(wf.Unavailable, head.To(reportStalled.Cmd, "run branch head unavailable")))
	headRead := head.To(render, "tip observed: render the report")
	head.RouteCases(wf.CasesOpen(func(topReportHead) bool { return true }, wf.On(true, headRead)).Otherwise(headRead))
	render.Retry(wf.Attempts(1, render.To(reportStalled.Cmd, "report inputs unreadable")).OnClass(wf.Unavailable, render.To(reportStalled.Cmd, "report inputs unavailable")).
		OnClass(wf.Blocked, render.To(reportStalled.Cmd, "report not written: stalled")))
	rendered := render.To(report.Cmd, "report rendered: write report.md")
	conflictReported := render.To(reportStalled.Cmd, "unresolved requirement conflict: hand back with acceptance open").Ends(endsBlocked)
	render.RouteCases(wf.CasesOpen(func(topReportOut) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[ReportRender] {
			out, _ := renderValue(c)
			if lastCode(c).Outcome == CodeConflictUnresolvedOutcome {
				return conflictReported.With(writeReport(out.Report), writeHandback(out.Handback))
			}
			return rendered.With(writeReport(out.Report), writeHandback(out.Handback))
		}, rendered.With(writeReport(""), writeHandback("")), conflictReported.With(writeReport(""), writeHandback("")))).Otherwise(rendered))
	// Finish writes no phase: its first state, gate I2, reads phase == report.
	report.Route(
		wf.On(StatusOK, report.To(finish, "status line spliced; gate I2 holds")),
		wf.On(StatusBadInput, report.To(report.Cmd, "bad invocation: fix the call and re-run")),
	)
	wf.MaxVisits(wf.Const(2), report.To(reportStalled.Cmd, "status call never repaired: nothing can move"))
	reportStalled.Route(
		wf.On(StatusOK, reportStalled.To(stalled, "stalled status written")),
		wf.On(StatusBadInput, reportStalled.To(stalled, "stalled status call failed: stop stalled")),
	)
	finish.Exits(
		wf.OnExit[FinishMerged](finish.To(drained, "merged").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishPR](finish.To(drained, "pull request opened").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishKept](finish.To(drained, "kept").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishHandedOff](finish.To(drained, "handed off to the coordinator").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishDiscarded](finish.To(drained, "discarded").Optional().With(setPhase(string(PhaseDone)))),
		wf.OnExit[FinishStalled](finish.To(stalled, "suite failed at finish: --stalled finish")),
	)

	// ------------------------------------------------ edges: the gate and the fix round
	// None of the gate check's or the gate's edges targets Blocked: a verdict is
	// never a stop (spec D4).
	wf.RouteValue(gateCheck, gateRoutes,
		wf.On(gateReady, gateCheck.To(reviewExit.Check, "final review ready: the ledger exit, then the report")),
		wf.On(gateNothing, gateCheck.To(reviewExit.Check, "not ready, nothing to file: the ledger exit, then the report")),
		wf.On(gateCapped, gateCheck.To(reviewExit.Check, "fix-round cap reached: the ledger exit, then the report")),
		wf.On(gateAsk, gateCheck.To(fixGate, "not ready with fileable findings: fix round or menu")),
	)
	// FixGateCheck asks only while fixRound < FixRoundCap, and every fix round
	// raises it: the gate is entered at most FixRoundCap times (converge A3).
	wf.MaxVisits(wf.Const(FixRoundCap), fixGate.To(reviewExit.Check, "fix-round cap reached: the ledger exit, then the report"))
	fixGate.Answers(
		wf.On(gateFix, fixGate.To(fixLoop.PunchItems, "fix round").With(fixRound.Inc())),
		// The human chose the menu over a fix round: no route-back is wanted, so
		// the site-4 exit is skipped; Finish's escalate-only exit takes what is
		// still open.
		wf.On(gateMenu, fixGate.To(reportEntry, "menu: report the run, then the finish menu")),
	)
	d.SetPolicy(wf.Policy(
		wf.PolicyAnswer(fixGate, gateFix, wf.Field(p.opts, func(o *Options) *bool { return &o.Autonomous }).Is(true)).
			Park("final review not ready: fix round taken without asking"),
		reviewExit.Policy,
	))
	// A drained fix round goes back to the gate check; its other exits end where
	// the first Code call's do, with no new relaunch rule.
	reenter.Exits(
		wf.OnExit[CodeDrained](reenter.To(gateCheck, "drained: check the re-review")),
		wf.OnExit[CodeBudget](reenter.To(budget, "budget stop: run next again to relaunch")),
		wf.OnExit[CodeOutage](reenter.To(outage, "outage stop: run next again to relaunch")),
		wf.OnExit[CodeBlocked](reenter.To(blocked, "blocked: blocker beads filed")),
		wf.OnExit[CodeConflictUnresolved](reenter.To(reportEntry, "requirement conflict: report with acceptance open")),
		wf.OnExit[CodeStalled](reenter.To(stalled, "stalled: no progress")),
	)
	code.Exits(
		wf.OnExit[CodeDrained](code.To(gateCheck, "drained: check the final review")),
		wf.OnExit[CodeBudget](code.To(budget, "budget stop: run next again to relaunch")),
		wf.OnExit[CodeOutage](code.To(outage, "outage stop: run next again to relaunch")),
		wf.OnExit[CodeBlocked](code.To(blocked, "blocked: blocker beads filed")),
		wf.OnExit[CodeConflictUnresolved](code.To(reportEntry, "requirement conflict: report with acceptance open")),
		wf.OnExit[CodeStalled](code.To(stalled, "stalled: no progress")),
	)
	return d
}

// SuperRoast is the superroast entry: one super-roast round in the workspace,
// of a design doc (mode=design, target=<doc>) or a change (mode=pr,
// target=<base>..<head>, or a branch diffed against the base param).
func SuperRoast() *wf.Def {
	// sw-kxdv: the declared enums keep the journal's JSON strings.
	return buildSuperRoast(Roast()).Migrations(wf.Migration{
		FromHash: "sha256:0566c90882310565", ToHash: "sha256:8881d6a87aa9ac71",
	}, wf.Migration{
		// sw-y1sf: an Uncertain route for each idempotent command, with typed
		// re-check states. No journaled shape changes.
		FromHash: "sha256:af545b124c7010c1", ToHash: "sha256:8881d6a87aa9ac71",
	}, wf.Migration{
		// sw-478p: an undecidable effect takes the state's Blocked route
		// (OnFailureAs(Uncertain, Blocked)). New edges only; no journaled shape changes.
		FromHash: "sha256:05aa2c420d9f1c6a", ToHash: "sha256:8881d6a87aa9ac71",
	}, wf.Migration{
		// sw-m0jk step 1: RoastAssembler binds super-code/assembler-prompt.md and
		// standalone review-inputs directly, removing RoastAssembleText. No
		// journaled output or record shape changes.
		FromHash: "sha256:adf41c1f2830ce0d", ToHash: "sha256:8881d6a87aa9ac71",
	}, wf.Migration{
		// sw-m0jk step 2: retired JS/ordinary-subagents coordinator and bound
		// legacy script/asset text. No Go state or record shape changes.
		FromHash: "sha256:3e2d0b541f0f0e91", ToHash: "sha256:8881d6a87aa9ac71",
	})
}

func buildSuperRoast(roastChild wf.Child[RoastInput, RoastResult]) *wf.Def {
	d := wf.New(EntrySuperRoast).Version(1).Assets(buildAssets()).Describe(describeRoast)
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	ps := declareEntryParams(d)
	mode := d.Param("mode")
	target := d.Param("target")
	profile := d.Param("profile")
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
	tracker := wf.NewCompute[PreflightTracker](d, func(c wf.Ctx) (bool, error) {
		return trackerReady(c, trackerProbe)
	})
	wf.DoneWhen(tracker, trackerProbe, "bd answers a read-only query: the tracker is installed and initialised")
	// The roast reads and writes in the workspace itself: {integrationWorktree}
	// and {workdir} are bound to it.
	workspace := wf.NewCompute[Workspace](d, func(c wf.Ctx) (BaseRecord, error) {
		return BaseRecord{Branch: c.Param(ps.base), Worktree: ".", Workdir: "."}, nil
	})
	// The roast writes its args, report and findings under {records}; the
	// engine creates it on first use, and this step makes the dependency explicit.
	runDir := shell.Command[RunDir](d, shell.Run("mkdir", "-p", inRecords(""))).In("{workdir}")
	made := wf.NewEnum(d, "run-dir-made", true, false)
	roast := wf.NewSub[Roast](d, roastChild, func(c wf.Ctx) RoastInput {
		in := RoastInput{Mode: RoastMode(c.Param(mode)), Head: "HEAD", Iteration: 1, Cap: RoastDefaultCap, SinglePass: true,
			Options: wf.OptionsOf(c, opts), Profile: c.Param(profile)}
		t := c.Param(target)
		switch in.Mode {
		case ModeDesign:
			in.Source = SourceDesignRoast
			in.Target = wf.Ref[Spec]{Path: t}
		case ModePR:
			in.Source = SourceCodeRoast
			in.Readiness = ReadinessStandalone // no run produced this range
			// A malformed range stays whole, so the head read refuses it.
			in.Head = t
			if r, ranged, err := roastTarget(t); ranged && err == nil {
				in.Head = r.Head.String()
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
	tracker.Retry(wf.Attempts(1, tracker.To(stopHard, "PreflightTracker failed x1")).
		OnClassBackoff(wf.Unavailable, tracker.To(stopHard, "tracker read unavailable after backoff: check that bd answers in the workspace, then resume"),
			30*time.Second, time.Minute, 2*time.Minute))
	wf.RouteValue(tracker, trackerOK,
		wf.On(true, tracker.To(workspace, "bd --version and bd list succeed")),
		wf.On(false, tracker.To(stopHard, "bd not usable in the workspace (bd --version or bd ready failed): install bd and run bd init, then resume").Ends(endsEnvironment)),
	)
	workspace.RouteCases(topNext[Workspace, BaseRecord](workspace.To(runDir, "roast in the workspace")))
	runDir.RouteCases(wf.Cases(func(r wf.RunResult) bool { return r.Exit == 0 }, made,
		wf.On(true, runDir.To(roast, "run dir present")),
		wf.On(false, runDir.To(stopHard, "run dir not created: make the state dir writable, then resume").Ends(endsEnvironment)),
	))
	roast.Exits(
		wf.OnExit[RoastConverged](roast.To(converged, "converged")),
		wf.OnExit[RoastNotConverged](roast.To(notConverged, "findings: see the report")),
		wf.OnExit[RoastCapped](roast.To(capped, "roast cap reached")),
		wf.OnExit[RoastDegraded](roast.To(degraded, "degraded round")),
	)
	return d
}
