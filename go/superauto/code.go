package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type TaskWorkerMode string

const (
	WorkerModeTask TaskWorkerMode = "task"
	WorkerModeFix  TaskWorkerMode = "fix"
)

type TaskWorkerInput struct {
	Mode              TaskWorkerMode `json:"mode"`
	TaskID            string         `json:"taskId"`
	Slug              string         `json:"slug"`
	Title             string         `json:"title,omitempty"`
	Goal              string         `json:"goal,omitempty"`
	Paths             []string       `json:"paths,omitempty"`
	FindingsSummary   string         `json:"findingsSummary,omitempty"`
	StepBackGuidance  string         `json:"stepBackGuidance,omitempty"`
	SpecPath          string         `json:"specPath"`
	IntegrationTree   string         `json:"integrationTree"`
	IntegrationBranch string         `json:"integrationBranch"`
	BaseSHA           string         `json:"seedBaseSha"`
	SuiteCommand      string         `json:"suiteCommand"`
	BuildCommand      string         `json:"buildCommand"`
	// ResearchDossier is the spec-relative research dossier a task worker may
	// read (set for design-research runs and standalone super-code runs).
	ResearchDossier       string   `json:"researchDossier,omitempty"`
	IsContractTask        bool     `json:"isContractTask,omitempty"`
	OracleVisibleDir      string   `json:"oracleVisibleDir,omitempty"`
	OracleVisibleManifest string   `json:"oracleVisibleManifest,omitempty"`
	AssignedFindingIDs    []string `json:"assignedFindingIds,omitempty"`
}

// TaskPrepareOut preserves eval.py's TaskPrepare contract (Output.integrationBranch)
// and provides clean relative paths for TaskWorker.
type TaskPrepareOut struct {
	TaskID                string `json:"taskId"`
	Worktree              string `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir               string `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Branch                string `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	IntegrationBranch     string `json:"integrationBranch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	BaseSHA               string `json:"baseSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	SpecPath              string `json:"specPath"`
	Title                 string `json:"title,omitempty"`
	Goal                  string `json:"goal,omitempty"`
	PathsText             string `json:"pathsText,omitempty"`
	FindingsSummary       string `json:"findingsSummary,omitempty"`
	StepBackGuidance      string `json:"stepBackGuidance,omitempty"`
	SuiteCommand          string `json:"suiteCommand"`
	BuildCommand          string `json:"buildCommand"`
	ResearchDossier       string `json:"researchDossier,omitempty"`
	OracleVisibleDir      string `json:"oracleVisibleDir,omitempty"`
	OracleVisibleManifest string `json:"oracleVisibleManifest,omitempty"`
}

// DeclinedFinding records one confirmed finding a fix worker declined instead of fixing.
type DeclinedFinding struct {
	FindingID string `json:"findingId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"64" description:"Finding ID (for example F1 or O1) from FINDINGS_SUMMARY declined as invalid or wontfix."`
	Reason    string `json:"reason" maxlen:"1500" description:"Concrete technical justification citing code, spec, or test output for declining this finding."`
}

// DeclinedFindingRecord pairs a fix task ID with one declined finding and its reason.
type DeclinedFindingRecord struct {
	TaskID    string `json:"taskId"`
	FindingID string `json:"findingId"`
	Reason    string `json:"reason"`
}

type TaskWorkerOutput struct {
	Head                string               `json:"head" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$|^$" description:"Full lowercase commit SHA on your task branch; empty only when requirementConflict is set."`
	TestsPassed         bool                 `json:"testsPassed" description:"True only when the suite (and build command if configured) passed at head."`
	Summary             string               `json:"summary" maxlen:"4000" description:"Concise summary of implemented changes and verification."`
	DeclinedFindings    []DeclinedFinding    `json:"declinedFindings,omitempty" description:"Optional (fix mode only): confirmed findings you declined instead of fixing; each declined finding is routed to an independent judge re-check."`
	RequirementConflict *RequirementConflict `json:"requirementConflict,omitempty" description:"Set only when an irreducible requirement contradiction blocks completion."`
}

type TaskWorkerStatus string

const (
	TaskWorkerCompletedStatus     TaskWorkerStatus = "completed"
	TaskRequirementConflictStatus TaskWorkerStatus = "requirement-conflict"
	TaskWorkerFailedStatus        TaskWorkerStatus = "failed"
)

type TaskWorkerResult struct {
	TaskID              string               `json:"taskId"`
	Status              TaskWorkerStatus     `json:"status"`
	Head                string               `json:"head,omitempty" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	Worktree            string               `json:"worktree,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Branch              string               `json:"branch,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	IntegrationTree     string               `json:"integrationTree,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	IntegrationBranch   string               `json:"integrationBranch,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	SuiteCommand        string               `json:"suiteCommand,omitempty"`
	BuildCommand        string               `json:"buildCommand"`
	IsContractTask      bool                 `json:"isContractTask,omitempty"`
	Summary             string               `json:"summary,omitempty"`
	DeclinedFindings    []DeclinedFinding    `json:"declinedFindings,omitempty"`
	RequirementConflict *RequirementConflict `json:"requirementConflict,omitempty"`
}

type LandTaskInput struct {
	TaskID            string `json:"taskId"`
	Worktree          string `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Branch            string `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Head              string `json:"head" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	IntegrationTree   string `json:"integrationTree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	IntegrationBranch string `json:"integrationBranch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	SuiteCommand      string `json:"suiteCommand"`
	BuildCommand      string `json:"buildCommand"`
	IsContractTask    bool   `json:"isContractTask,omitempty"`
}

type landState struct {
	Attempt           int    `json:"attempt"`
	CurrentHead       string `json:"currentHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	IntegrationHead   string `json:"integrationHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	EffectiveBuildCmd string `json:"effectiveBuildCmd"`
}

type landResetOut struct {
	Attempt         int    `json:"resetAttempt"`
	InfraAttempt    int    `json:"infraAttempt"`
	TaskID          string `json:"taskId"`
	TaskSlug        string `json:"taskSlug" pattern:"^[a-z0-9][a-z0-9-]*$"`
	Worktree        string `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir         string `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Branch          string `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	IntegrationHead string `json:"integrationHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	FailureKind     string `json:"failureKind"`
	Diagnostics     string `json:"diagnostics"`
	BuildCommand    string `json:"buildCommand"`
	SuiteCommand    string `json:"suiteCommand"`
}

type LandInfraAnswer string

const (
	LandInfraRetry LandInfraAnswer = "retry"
	LandInfraAbort LandInfraAnswer = "abort"
)

type RebaseFixOutput struct {
	Head        string `json:"head" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$" description:"Full lowercase commit SHA on your rebased task branch."`
	TestsPassed bool   `json:"testsPassed" description:"True only when verification passed at head."`
	Summary     string `json:"summary" maxlen:"4000" description:"Concise summary of conflict/build resolution."`
}

type LandTaskResult struct {
	TaskID        string `json:"taskId"`
	Landed        bool   `json:"landed"`
	Head          string `json:"head,omitempty"`
	BuildVerified bool   `json:"buildVerified,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

func sanitizeTaskSlug(id string) string {
	s := Slug(id)
	if len(s) > 24 {
		s = s[:24]
	}
	sum := sha256.Sum256([]byte(id))
	return s + "-" + hex.EncodeToString(sum[:3])
}

type taskRecoverPrepOut struct {
	FailureContext string `json:"failureContext"`
}

type taskWorkerOption struct {
	name         string
	forkUpstream wf.State
}

func withTaskWorkerFork(name string, upstream wf.State) taskWorkerOption {
	return taskWorkerOption{name: name, forkUpstream: upstream}
}

type (
	TaskWorkerDone     struct{}
	TaskWorkerConflict struct{}
	TaskWorkerFailed   struct{}
)

type (
	Landed      struct{}
	LandFailed  struct{}
	LandBlocked struct{}
)

// taskWorkerChild builds the "task-worker" (or "task-worker-forked") SpawnGraph template:
// TaskPrepare (Compute) -> TaskWorker (Agent, TierStandard) -> bounded
// TaskRecover (Agent, TierStrong, max 1 visit) on worker failure/block.
// Only TaskWorker carries wf.ForkFrom when configured; TaskRecover is never forked.
func taskWorkerChild(opts ...taskWorkerOption) wf.Child[TaskWorkerInput, TaskWorkerResult] {
	defName := "task-worker"
	var forkUpstream wf.State
	for _, opt := range opts {
		if opt.name != "" {
			defName = opt.name
		}
		if opt.forkUpstream != nil {
			forkUpstream = opt.forkUpstream
		}
	}
	type (
		TaskPrepare     struct{}
		TaskWorker      struct{}
		TaskRecoverPrep struct{}
		TaskRecover     struct{}
	)
	d := wf.New(defName)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	recoverRan := d.Counter("recoverRan")

	tipObs := git.RevParse("{integrationTree}", "refs/heads/{integrationBranch}")
	prepare := wf.NewCompute[TaskPrepare](d, func(c wf.Ctx) (TaskPrepareOut, error) {
		in := wf.InputOf[TaskWorkerInput](c)
		baseSHA := in.BaseSHA
		if tip, err := wf.Observed(c, tipObs); err == nil && isCommitID(strings.TrimSpace(tip)) {
			baseSHA = strings.TrimSpace(tip)
		}
		taskSlug := sanitizeTaskSlug(in.TaskID)
		wt := path.Join(".worktrees/super-auto", in.Slug+"-task-"+taskSlug)
		branch := "super-auto/" + in.Slug + "-task-" + taskSlug
		specPath := path.Join(wt, strings.TrimPrefix(in.SpecPath, "./"))
		return TaskPrepareOut{
			TaskID:                in.TaskID,
			Worktree:              wt,
			Workdir:               wt,
			Branch:                branch,
			IntegrationBranch:     in.IntegrationBranch,
			BaseSHA:               baseSHA,
			SpecPath:              specPath,
			Title:                 in.Title,
			Goal:                  in.Goal,
			PathsText:             strings.Join(in.Paths, "\n"),
			FindingsSummary:       in.FindingsSummary,
			StepBackGuidance:      in.StepBackGuidance,
			SuiteCommand:          in.SuiteCommand,
			BuildCommand:          in.BuildCommand,
			ResearchDossier:       researchDossierInWorktree(wt, in.ResearchDossier),
			OracleVisibleDir:      in.OracleVisibleDir,
			OracleVisibleManifest: in.OracleVisibleManifest,
		}, nil
	}).Observes(tipObs)

	workerDispatch := []wf.DispatchOption{wf.ModelTier(wf.TierStandard), wf.Writable(), wf.Shell(), wf.NoMCP()}
	if forkUpstream != nil {
		workerDispatch = append(workerDispatch, wf.ForkFrom(forkUpstream))
	}
	worker := wf.NewAgent[TaskWorker, TaskWorkerOutput](d).Dispatch(workerDispatch...).GitAuthority(GitAuthorityFor()).Labels("code")
	recoverPrep := wf.NewCompute[TaskRecoverPrep](d, func(c wf.Ctx) (taskRecoverPrepOut, error) {
		cause := strings.TrimSpace(wf.BlockedCause(c))
		if cause == "" {
			cause = "TaskWorker exhausted its attempts without submitting a passing commit."
		}
		return taskRecoverPrepOut{FailureContext: truncateTail(cause, 3000)}, nil
	})
	recoverAgent := wf.NewAgent[TaskRecover, TaskWorkerOutput](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.Writable(), wf.Shell(), wf.NoMCP()).GitAuthority(GitAuthorityFor()).Labels("code")
	done := wf.NewTerminal[TaskWorkerDone](d, wf.Success)
	tConflict := wf.NewTerminal[TaskWorkerConflict](d, wf.Stopped)
	failed := wf.NewTerminal[TaskWorkerFailed](d, wf.Stopped)

	prepare.Retry(wf.Attempts(1, prepare.To(failed, "task prepare failed")))
	prepare.Then(prepare.To(worker, "cut task worktree").With(
		git.WorktreeAdd(wf.KeyOf("task-wt", "{slug}", "{taskId}"), "{worktree}", "{branch}", "{baseSha}"),
	))

	exampleSHA := "0123456789abcdef0123456789abcdef01234567"
	commitCheck := commitSubmissionCheck("head", "{worktree}",
		func(o TaskWorkerOutput) (string, string) {
			if o.RequirementConflict != nil {
				return "", ""
			}
			return o.Head, "refs/heads/{branch}"
		},
		TaskWorkerOutput{Head: exampleSHA, TestsPassed: true, Summary: "ok"},
		TaskWorkerOutput{Head: "short", TestsPassed: true, Summary: "ok"},
	)
	outputCheck := wf.Checkf("task-worker-output", func(o TaskWorkerOutput, c wf.Ctx) error {
		if o.RequirementConflict != nil {
			return o.RequirementConflict.check()
		}
		if strings.TrimSpace(o.Summary) == "" {
			return fmt.Errorf("summary is required")
		}
		if !o.TestsPassed {
			return fmt.Errorf("testsPassed must be true unless requirementConflict is set")
		}
		var assignedSet map[string]bool
		var assignedList []string
		if c != nil {
			in := wf.InputOf[TaskWorkerInput](c)
			if len(o.DeclinedFindings) > 0 && in.Mode != WorkerModeFix {
				return fmt.Errorf("declinedFindings is only valid in fix mode")
			}
			if in.Mode == WorkerModeFix && len(in.AssignedFindingIDs) > 0 {
				assignedSet = make(map[string]bool, len(in.AssignedFindingIDs))
				for _, id := range in.AssignedFindingIDs {
					if trimmed := strings.TrimSpace(id); trimmed != "" {
						assignedSet[trimmed] = true
						assignedList = append(assignedList, trimmed)
					}
				}
			}
		}
		seenDeclined := make(map[string]bool, len(o.DeclinedFindings))
		for i, df := range o.DeclinedFindings {
			fid := strings.TrimSpace(df.FindingID)
			if fid == "" {
				return fmt.Errorf("declinedFindings[%d]: findingId is required", i)
			}
			if assignedSet != nil && !assignedSet[fid] {
				return fmt.Errorf("declinedFindings[%d]: findingId %q is not assigned to this fix task (assigned: %s)", i, fid, strings.Join(assignedList, ", "))
			}
			if strings.TrimSpace(df.Reason) == "" {
				return fmt.Errorf("declinedFindings[%d] (%s): reason is required", i, fid)
			}
			if seenDeclined[fid] {
				return fmt.Errorf("declinedFindings: duplicate findingId %q", fid)
			}
			seenDeclined[fid] = true
		}
		return nil
	}).
		Accepts(TaskWorkerOutput{Head: exampleSHA, TestsPassed: true, Summary: "done"}).
		Refuses(TaskWorkerOutput{Head: exampleSHA, TestsPassed: false, Summary: "done"}, "testsPassed must be true unless requirementConflict is set")

	worker.Spec(
		tieredPromptTemplateFor(
			taskState(d, "TaskWorker"),
			func(in TaskWorkerInput) string { return string(in.Mode) },
			SkillPrompt("super-code/task-worker-prompt.tmpl.md"),
			[]string{string(WorkerModeTask), string(WorkerModeFix)},
			wf.Label("TASK_ID", wf.OutField(prepare, "taskId")),
			wf.OptionalInput(wf.As("TASK_TITLE", wf.OutField(prepare, "title"))),
			wf.OptionalInput(wf.As("TASK_GOAL", wf.OutField(prepare, "goal"))),
			wf.OptionalInput(wf.As("TASK_PATHS", wf.OutField(prepare, "pathsText"))),
			wf.OptionalInput(wf.As("FINDINGS_SUMMARY", wf.OutField(prepare, "findingsSummary"))),
			wf.OptionalInput(wf.As("STEP_BACK_GUIDANCE", wf.OutField(prepare, "stepBackGuidance"))),
			wf.BoundPath("SPEC_PATH", "{specPath}"),
			wf.BoundPath("WORKTREE", "{worktree}"),
			wf.BoundBranch("BRANCH", "{branch}"),
			wf.BoundCommit("BASE_SHA", "{baseSha}"),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(prepare, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(prepare, "buildCommand"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_DOSSIER_PATH", wf.OutField(prepare, "researchDossier"))),
			wf.OptionalInput(wf.Untrusted("ORACLE_VISIBLE_DIR", wf.OutField(prepare, "oracleVisibleDir"))),
			wf.OptionalInput(wf.Untrusted("ORACLE_VISIBLE_MANIFEST", wf.OutField(prepare, "oracleVisibleManifest"))),
			wf.ModelClass(),
			wf.Forked(),
		),
		wf.Attempts(2, worker.To(recoverPrep, "task worker exhausted: attempt recovery")).
			OnClass(wf.Blocked, worker.To(recoverPrep, "task worker blocked: attempt recovery")).
			GraphRecovery(),
		outputCheck, commitCheck,
	)

	toDone := worker.To(done, "worker submitted")
	toConflict := worker.To(tConflict, "worker reported requirement conflict")
	worker.Route(func(o TaskWorkerOutput, _ wf.Ctx) wf.Edge[TaskWorker] {
		if o.RequirementConflict != nil {
			return toConflict
		}
		return toDone
	}, toDone, toConflict)

	recoverPrep.Retry(wf.Attempts(1, recoverPrep.To(failed, "task recover prep failed")))
	recoverPrep.Then(recoverPrep.To(recoverAgent, "recover context ready").With(recoverRan.Inc()))

	wf.MaxVisits(wf.Const(1), recoverAgent.To(failed, "task recover limit reached"))
	recoverAgent.Spec(
		tieredPromptTemplate(
			taskState(d, "TaskRecover"),
			SkillPrompt("super-code/task-recover-prompt.tmpl.md"),
			wf.Label("TASK_ID", wf.OutField(prepare, "taskId")),
			wf.OptionalInput(wf.As("TASK_TITLE", wf.OutField(prepare, "title"))),
			wf.OptionalInput(wf.As("TASK_GOAL", wf.OutField(prepare, "goal"))),
			wf.OptionalInput(wf.As("TASK_PATHS", wf.OutField(prepare, "pathsText"))),
			wf.OptionalInput(wf.As("FINDINGS_SUMMARY", wf.OutField(prepare, "findingsSummary"))),
			wf.OptionalInput(wf.As("STEP_BACK_GUIDANCE", wf.OutField(prepare, "stepBackGuidance"))),
			wf.BoundPath("SPEC_PATH", "{specPath}"),
			wf.BoundPath("WORKTREE", "{worktree}"),
			wf.BoundBranch("BRANCH", "{branch}"),
			wf.BoundCommit("BASE_SHA", "{baseSha}"),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(prepare, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(prepare, "buildCommand"))),
			wf.OptionalInput(wf.Untrusted("RESEARCH_DOSSIER_PATH", wf.OutField(prepare, "researchDossier"))),
			wf.OptionalInput(wf.Untrusted("ORACLE_VISIBLE_DIR", wf.OutField(prepare, "oracleVisibleDir"))),
			wf.OptionalInput(wf.Untrusted("ORACLE_VISIBLE_MANIFEST", wf.OutField(prepare, "oracleVisibleManifest"))),
			wf.Untrusted("FAILURE_CONTEXT", wf.OutField(recoverPrep, "failureContext")),
			wf.LastRefusal(),
			wf.ModelClass(),
		),
		wf.Attempts(2, recoverAgent.To(failed, "task recover exhausted")).
			OnClass(wf.Blocked, recoverAgent.To(failed, "task recover blocked")),
		outputCheck, commitCheck,
	)

	recoverToDone := recoverAgent.To(done, "task recover submitted")
	recoverToConflict := recoverAgent.To(tConflict, "task recover reported requirement conflict")
	recoverAgent.Route(func(o TaskWorkerOutput, _ wf.Ctx) wf.Edge[TaskRecover] {
		if o.RequirementConflict != nil {
			return recoverToConflict
		}
		return recoverToDone
	}, recoverToDone, recoverToConflict)

	activeWorkerOut := func(c wf.Ctx) TaskWorkerOutput {
		if c.Count(recoverRan) > 0 {
			return wf.OutputOf(c, recoverAgent)
		}
		return wf.OutputOf(c, worker)
	}

	wf.Yield(done, func(c wf.Ctx) TaskWorkerResult {
		in := wf.InputOf[TaskWorkerInput](c)
		prep := wf.ComputedOf(c, prepare)
		out := activeWorkerOut(c)
		return TaskWorkerResult{
			TaskID:            in.TaskID,
			Status:            TaskWorkerCompletedStatus,
			Head:              out.Head,
			Worktree:          prep.Worktree,
			Branch:            prep.Branch,
			IntegrationTree:   in.IntegrationTree,
			IntegrationBranch: in.IntegrationBranch,
			SuiteCommand:      in.SuiteCommand,
			BuildCommand:      in.BuildCommand,
			IsContractTask:    in.IsContractTask,
			Summary:           out.Summary,
			DeclinedFindings:  out.DeclinedFindings,
		}
	})
	wf.Yield(tConflict, func(c wf.Ctx) TaskWorkerResult {
		in := wf.InputOf[TaskWorkerInput](c)
		prep := wf.ComputedOf(c, prepare)
		out := activeWorkerOut(c)
		return TaskWorkerResult{
			TaskID:              in.TaskID,
			Status:              TaskRequirementConflictStatus,
			Worktree:            prep.Worktree,
			Branch:              prep.Branch,
			Summary:             out.Summary,
			RequirementConflict: out.RequirementConflict,
		}
	})
	wf.Yield(failed, func(c wf.Ctx) TaskWorkerResult {
		in := wf.InputOf[TaskWorkerInput](c)
		return TaskWorkerResult{TaskID: in.TaskID, Status: TaskWorkerFailedStatus, IsContractTask: in.IsContractTask}
	})

	return wf.Typed[TaskWorkerInput, TaskWorkerResult](d)
}

const (
	landFailureMergeConflict = "merge-conflict"
	landFailureBuildRed      = "build-red"
	landFailureInfra         = "infra-error"
)

const buildExitSkipped = 10

const contractAutoBuildProbe = `run_probe() (
  "$@"; rc=$?
  [ "$rc" -ne 10 ] || rc=1
  exit "$rc"
)
if [ -f go.mod ] && command -v go >/dev/null 2>&1; then
  run_probe go build ./...
elif [ -f Cargo.toml ] && command -v cargo >/dev/null 2>&1; then
  run_probe cargo check
elif [ -f tsconfig.json ] && [ -x ./node_modules/.bin/tsc ]; then
  run_probe ./node_modules/.bin/tsc --noEmit
elif [ -f pyproject.toml ] && command -v python3 >/dev/null 2>&1; then
  run_probe env PYTHONDONTWRITEBYTECODE=1 python3 -B -c '
import os, sys
bad = 0
for root, dirs, files in os.walk("."):
    dirs[:] = [d for d in dirs if not d.startswith(".") and d not in ("__pycache__", "node_modules", "vendor", "third_party")]
    for fn in files:
        if fn.endswith(".py"):
            p = os.path.join(root, fn)
            try:
                with open(p, "rb") as f:
                    src = f.read()
                compile(src, p, "exec")
            except Exception as ex:
                sys.stderr.write("%s: %s\n" % (p, ex))
                bad = 1
sys.exit(bad)
'
else
  exit 10
fi`

// landTaskChild builds the "land-task" SpawnGraph template:
// LandMerge -> BuildCheck -> RemoveWorktree -> Landed.
// On conflict or red build (C08): workflow runs LandReset (git merge --abort /
// git reset --hard HEAD^1 — NEVER agent-run), dispatches 1 bounded RebaseFix
// (Agent) in the task worktree, retries LandMerge -> BuildCheck once; 2nd
// failure -> LandReset -> LandFailed. Git infrastructure/sandbox failures
// (EROFS, EACCES, EPERM, unavailable git) route to LandInfraGate (wf.Reserved)
// so the operator can fix permissions and retry without burning RebaseFix or
// dropping downstream SpawnGraph dependents, or explicitly abort to LandBlocked.
func landTaskChild() wf.Child[LandTaskInput, LandTaskResult] {
	type (
		LandMerge      struct{}
		BuildCheck     struct{}
		RemoveWorktree struct{}
		LandReset      struct{}
		LandInfraGate  struct{}
		RebaseFix      struct{}
	)
	d := wf.New("land-task")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	d.OnFailureAs(wf.Unavailable, wf.Blocked)

	attempts := d.Counter("landAttempts")
	infraRetries := d.Counter("infraRetries")
	buildFailed := d.Counter("buildFailed")
	infraAnsEnum := wf.NewEnum(d, "land-infra-decision", LandInfraRetry, LandInfraAbort)
	intHeadObs := git.RevParse("{integrationTree}", "HEAD")

	var rebaseFix *wf.Agent[RebaseFix, RebaseFixOutput]
	landMerge := wf.NewCompute[LandMerge](d, func(c wf.Ctx) (landState, error) {
		in := wf.InputOf[LandTaskInput](c)
		intHead, err := wf.Observed(c, intHeadObs)
		if err != nil {
			return landState{}, err
		}
		head := in.Head
		if c.Count(attempts) > 0 {
			if rHead := wf.OutputOf(c, rebaseFix).Head; rHead != "" {
				head = rHead
			}
		}
		effBuild := in.BuildCommand
		if strings.TrimSpace(effBuild) == "" && in.IsContractTask {
			effBuild = contractAutoBuildProbe
		}
		return landState{
			Attempt:           c.Count(attempts),
			CurrentHead:       head,
			IntegrationHead:   strings.TrimSpace(intHead),
			EffectiveBuildCmd: effBuild,
		}, nil
	}).Observes(intHeadObs)

	const buildScript = `cmd=$(cat); if [ -n "$cmd" ]; then bash -c "$cmd"; fi`
	buildCheck := shell.Command[BuildCheck](d, shell.Run("bash", "-c", buildScript, "build-check").WithStdin("{effectiveBuildCmd}").In("{integrationTree}"))

	const resetScript = `set -euo pipefail
head_commit=$1
pre_head=$2
if [ -e "$(git rev-parse --git-path MERGE_HEAD)" ]; then
  git merge --abort || exit 1
fi
p2=$(git rev-parse --verify -q HEAD^2 || true)
if [ "$p2" = "$head_commit" ] || { [ -n "$pre_head" ] && [ "$(git rev-parse HEAD)" != "$pre_head" ]; }; then
  if [ -n "$pre_head" ]; then
    git reset --hard "$pre_head" || exit 1
  else
    git reset --hard HEAD^1 || exit 1
  fi
fi`

	landReset := wf.NewCompute[LandReset](d, func(c wf.Ctx) (landResetOut, error) {
		in := wf.InputOf[LandTaskInput](c)
		st := wf.ComputedOf(c, landMerge)
		kind := landFailureMergeConflict
		const defaultMergeDiag = "merge failed on integration branch"
		diag := defaultMergeDiag
		eo := wf.EdgeOutcome(c)
		for _, ef := range eo.Effects {
			if ef.Error != "" {
				diag = truncateTail(ef.Error, 3000)
				break
			}
		}
		if diag == defaultMergeDiag {
			if cause := strings.TrimSpace(wf.BlockedCause(c)); cause != "" {
				diag = truncateTail(cause, 3000)
			}
		}
		effBuild := st.EffectiveBuildCmd
		if effBuild == "" {
			effBuild = in.BuildCommand
		}
		if c.Count(buildFailed) > 0 {
			kind = landFailureBuildRed
			if in.BuildCommand != "" {
				diag = "build command failed on integration branch: " + in.BuildCommand
			} else {
				diag = "contract skeleton compile check failed on integration branch"
			}
			cmdOut := wf.CommandOutputOf(c, buildCheck)
			combined := strings.TrimSpace(cmdOut.Stdout)
			if se := strings.TrimSpace(cmdOut.Stderr); se != "" {
				if combined != "" {
					combined += "\n" + se
				} else {
					combined = se
				}
			}
			if combined != "" {
				diag += "\n" + truncateTail(combined, 2500)
			}
		} else if isGitInfraFailure(diag) {
			kind = landFailureInfra
		}
		return landResetOut{
			Attempt:         c.Count(attempts),
			InfraAttempt:    c.Count(infraRetries),
			TaskID:          in.TaskID,
			TaskSlug:        sanitizeTaskSlug(in.TaskID),
			Worktree:        in.Worktree,
			Workdir:         in.Worktree,
			Branch:          in.Branch,
			IntegrationHead: st.IntegrationHead,
			FailureKind:     kind,
			Diagnostics:     diag,
			BuildCommand:    effBuild,
			SuiteCommand:    in.SuiteCommand,
		}, nil
	})
	infraDiagArt := wf.NewArtifact[string](landReset, "land-infra-diagnostics", inRecords(LandInfraDiagPath))

	removeWorktree := wf.NewCompute[RemoveWorktree](d, func(wf.Ctx) (bool, error) { return true, nil })

	rebaseFix = wf.NewAgent[RebaseFix, RebaseFixOutput](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Writable(), wf.Shell(), wf.NoMCP()).GitAuthority(GitAuthorityFor()).Labels("code")
	landInfraGate := wf.NewGate[LandInfraGate, LandInfraAnswer](
		d,
		"Landing hit a git infrastructure or sandbox error. Fix the repository or sandbox permissions and choose retry, or abort landing this task.",
		infraAnsEnum,
		wf.Reserved,
	).Presents(infraDiagArt)
	landed := wf.NewTerminal[Landed](d, wf.Success)
	landFailed := wf.NewTerminal[LandFailed](d, wf.Stopped)
	landBlocked := wf.NewTerminal[LandBlocked](d, wf.Stopped)

	// LandMerge -> BuildCheck via git.Merge; merge failure routes directly to LandReset.
	landMerge.Then(landMerge.To(buildCheck, "merge into integration branch").With(
		git.Merge(wf.KeyOf("land-merge", "{taskId}", "{attempt}"), "{integrationTree}", "{currentHead}", "", true),
	))
	landMerge.Retry(wf.Attempts(1, landMerge.To(landReset, "merge conflict or failure: reset")).
		OnClass(wf.Blocked, landMerge.To(landReset, "merge conflict or failure: reset")))

	// BuildCheck -> RemoveWorktree on exit 0 (or skipped auto-probe exit 10), else LandReset.
	buildOK := buildCheck.To(removeWorktree, "build green")
	buildRed := buildCheck.To(landReset, "build red: reset").With(buildFailed.Inc())
	buildCheck.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[BuildCheck] {
		in := wf.InputOf[LandTaskInput](c)
		skippedProbe := in.IsContractTask && strings.TrimSpace(in.BuildCommand) == "" && r.Exit == buildExitSkipped
		if r.Exit == 0 || skippedProbe {
			return buildOK
		}
		return buildRed
	}, buildOK, buildRed)
	buildCheck.Retry(wf.Attempts(1, buildRed).
		OnClass(wf.Blocked, buildRed).
		OnClass(wf.Unavailable, buildRed))

	// RemoveWorktree -> Landed via git.WorktreeRemove.
	removeWorktree.Then(removeWorktree.To(landed, "worktree removed").Optional().With(
		git.WorktreeRemove(wf.KeyOf("rm-wt", "{taskId}"), "{worktree}"),
	))

	// LandReset runs deterministic git reset on its outgoing edge (C08: never agent-run),
	// except on infrastructure/sandbox failures which write diagnostics and pause at LandInfraGate.
	resetEff := func() wf.Effect {
		return shell.Effect(wf.KeyOf("land-reset", "{taskId}", "{resetAttempt}"),
			shell.RunWith("bash", "-c", resetScript, "land-reset", wf.Template("{currentHead}"), wf.Template("{integrationHead}")).InTemplate(wf.Template("{integrationTree}")))
	}
	const writeDiagScript = `set -euo pipefail
mkdir -p "$(dirname "$1")"
cat > "$1.tmp" && mv "$1.tmp" "$1"`
	toRebase := landReset.To(rebaseFix, "first failure: reset and dispatch RebaseFix").With(resetEff(), attempts.Inc())
	toFail := landReset.To(landFailed, "second failure: reset and fail").With(resetEff())
	toInfraGate := landReset.To(landInfraGate, "git infrastructure or sandbox failure: pause for operator").Optional().With(
		infraRetries.Inc(),
		shell.Effect(
			wf.KeyOf("land-infra-diag", "{taskSlug}", "{infraAttempt}"),
			shell.RunWith("bash", "-c", writeDiagScript, "land-infra-diag", wf.PathText(inRecords(LandInfraDiagPath))).WithStdinTemplate(wf.Template("{diagnostics}")),
		),
	)
	toFailClean := landReset.To(landFailed, "land reset failed")
	landReset.Route(func(o landResetOut, c wf.Ctx) wf.Edge[LandReset] {
		if o.FailureKind == landFailureInfra {
			return toInfraGate
		}
		if c.Count(attempts) == 0 {
			return toRebase
		}
		return toFail
	}, toRebase, toFail, toInfraGate)
	landReset.Retry(wf.Attempts(1, toFailClean).
		OnClass(wf.Blocked, toFailClean).
		OnClass(wf.Unavailable, toFailClean))

	landInfraGate.Answers(
		wf.On(LandInfraRetry, landInfraGate.To(landMerge, "retry landing after infra fix")),
		wf.On(LandInfraAbort, landInfraGate.To(landBlocked, "operator aborted landing").Ends(wf.Stopped, endsEnvironment)),
	)

	wf.MaxVisits(wf.Const(1), rebaseFix.To(landFailed, "rebase fix limit reached"))

	rebaseExampleSHA := "fedcba9876543210fedcba9876543210fedcba98"
	rebaseCommitCheck := commitSubmissionCheck("head", "{worktree}",
		commitAt("refs/heads/{branch}", func(o RebaseFixOutput) string { return o.Head }),
		RebaseFixOutput{Head: rebaseExampleSHA, TestsPassed: true, Summary: "rebased"},
		RebaseFixOutput{Head: "bad", TestsPassed: true, Summary: "rebased"},
	)
	rebaseCheck := wf.Checkf("rebase-fix-output", func(o RebaseFixOutput, _ wf.Ctx) error {
		if !o.TestsPassed {
			return fmt.Errorf("testsPassed must be true")
		}
		if strings.TrimSpace(o.Summary) == "" {
			return fmt.Errorf("summary is required")
		}
		return nil
	}).
		Accepts(RebaseFixOutput{Head: rebaseExampleSHA, TestsPassed: true, Summary: "rebased"}).
		Refuses(RebaseFixOutput{Head: rebaseExampleSHA, TestsPassed: false, Summary: "rebased"}, "testsPassed must be true")

	rebaseFix.Spec(
		tieredPromptTemplate(
			taskState(d, "RebaseFix"),
			SkillPrompt("super-code/rebase-fix-prompt.tmpl.md"),
			wf.Label("TASK_ID", wf.OutField(landReset, "taskId")),
			wf.BoundPath("WORKTREE", "{worktree}"),
			wf.BoundBranch("BRANCH", "{branch}"),
			wf.BoundCommit("INTEGRATION_HEAD", "{integrationHead}"),
			wf.Label("FAILURE_KIND", wf.OutField(landReset, "failureKind")),
			wf.Untrusted("DIAGNOSTICS", wf.OutField(landReset, "diagnostics")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(landReset, "buildCommand"))),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(landReset, "suiteCommand")),
		),
		wf.Attempts(1, rebaseFix.To(landFailed, "rebase fix exhausted")).
			OnClass(wf.Blocked, rebaseFix.To(landFailed, "rebase fix blocked")),
		rebaseCheck, rebaseCommitCheck,
	)
	rebaseFix.ThenTo(landMerge, "retry land after rebase")

	wf.Yield(landed, func(c wf.Ctx) LandTaskResult {
		in := wf.InputOf[LandTaskInput](c)
		st := wf.ComputedOf(c, landMerge)
		buildVerified := (strings.TrimSpace(in.BuildCommand) != "" || in.IsContractTask) && wf.CommandOutputOf(c, buildCheck).Exit == 0
		return LandTaskResult{TaskID: in.TaskID, Landed: true, Head: st.CurrentHead, BuildVerified: buildVerified}
	})
	wf.Yield(landFailed, func(c wf.Ctx) LandTaskResult {
		in := wf.InputOf[LandTaskInput](c)
		return LandTaskResult{TaskID: in.TaskID, Landed: false, Reason: "landing failed after bounded rebase retry"}
	})
	wf.Yield(landBlocked, func(c wf.Ctx) LandTaskResult {
		in := wf.InputOf[LandTaskInput](c)
		lr := wf.ComputedOf(c, landReset)
		return LandTaskResult{
			TaskID: in.TaskID,
			Landed: false,
			Reason: "landing blocked by git infrastructure/sandbox error: " + lr.Diagnostics,
		}
	})

	return wf.Typed[LandTaskInput, LandTaskResult](d)
}

// onTaskNodeSettled is the pure OnNodeSettled hook shared by TaskGraph and FixTasks.
// When "task-worker" T settles wf.Accepted with RequirementConflict == nil, it
// emits NodeSpec{ID: T + "-land", Template: "land-task", Writes: []string{"integration-branch"}},
// edge T -> T-land, and rewires every pending downstream edge e (e.After == T &&
// snap.Nodes[e.Node].Status == wf.GraphNodePending) to add edge T-land -> e.Node
// so downstream tasks never cut before T-land commits.
func isTaskWorkerTemplate(tmpl string) bool {
	return tmpl == "task-worker" || tmpl == "task-worker-forked"
}

func countWave1Tasks(tasks []TaskSpec) int {
	n := 0
	for _, t := range tasks {
		if len(t.After) == 0 {
			n++
		}
	}
	return n
}

func onTaskNodeSettled(snap wf.GraphSnapshot, settled wf.SettledNode) (wf.GraphDelta, error) {
	if !isTaskWorkerTemplate(settled.Template) || settled.Class != wf.Accepted {
		return wf.GraphDelta{}, nil
	}
	res, err := wf.DecodeNodeResult[TaskWorkerResult](settled)
	if err != nil {
		return wf.GraphDelta{}, fmt.Errorf("decode task-worker %q result: %w", settled.ID, err)
	}
	if res.Status == TaskRequirementConflictStatus || res.RequirementConflict != nil || res.Head == "" {
		return wf.GraphDelta{}, nil
	}
	landID := settled.ID + "-land"
	if _, exists := snap.Nodes[landID]; exists {
		return wf.GraphDelta{}, nil
	}
	delta := wf.GraphDelta{
		Nodes: []wf.NodeSpec{{
			ID:       landID,
			Template: "land-task",
			Writes:   []string{"integration-branch"},
			Input: LandTaskInput{
				TaskID:            res.TaskID,
				Worktree:          res.Worktree,
				Branch:            res.Branch,
				Head:              res.Head,
				IntegrationTree:   res.IntegrationTree,
				IntegrationBranch: res.IntegrationBranch,
				SuiteCommand:      res.SuiteCommand,
				BuildCommand:      res.BuildCommand,
				IsContractTask:    res.IsContractTask,
			},
		}},
		Edges: []wf.EdgeSpec{{After: settled.ID, Node: landID}},
	}
	for _, e := range snap.Edges {
		if e.After != settled.ID {
			continue
		}
		if target, ok := snap.Nodes[e.Node]; ok && target.Status == wf.GraphNodePending {
			delta.Edges = append(delta.Edges, wf.EdgeSpec{After: landID, Node: e.Node})
		}
	}
	return delta, nil
}

// splitContractTask separates the optional wave-0 ContractTaskID from plan.Tasks.
// When ContractTaskID is empty or unmatched, it returns (nil, plan.Tasks, nil).
// When contractLanded is true, ContractTaskID is stripped from remaining tasks'
// After slices so wave-1 dependents run immediately atop the landed skeleton.
// When contractLanded is false, tasks transitively depending on ContractTaskID
// are excluded and returned in blockedIDs so they never run on a missing skeleton.
func splitContractTask(plan DesignPlan, contractLanded bool) (contract *TaskSpec, remaining []TaskSpec, blockedIDs []string) {
	cid := strings.TrimSpace(plan.ContractTaskID)
	if cid == "" {
		return nil, plan.Tasks, nil
	}
	var found *TaskSpec
	others := make([]TaskSpec, 0, len(plan.Tasks))
	for _, t := range plan.Tasks {
		if t.ID == cid && found == nil {
			cp := t
			found = &cp
			continue
		}
		others = append(others, t)
	}
	if found == nil {
		return nil, plan.Tasks, nil
	}
	if contractLanded {
		remaining = make([]TaskSpec, 0, len(others))
		for _, t := range others {
			cp := t
			if len(t.After) > 0 {
				filtered := make([]string, 0, len(t.After))
				for _, dep := range t.After {
					if dep != cid {
						filtered = append(filtered, dep)
					}
				}
				cp.After = filtered
			}
			remaining = append(remaining, cp)
		}
		return found, remaining, nil
	}
	blocked := map[string]bool{cid: true}
	changed := true
	for changed {
		changed = false
		for _, t := range others {
			if blocked[t.ID] {
				continue
			}
			for _, dep := range t.After {
				if blocked[dep] {
					blocked[t.ID] = true
					changed = true
					break
				}
			}
		}
	}
	for _, t := range others {
		if blocked[t.ID] {
			blockedIDs = append(blockedIDs, t.ID)
		} else {
			remaining = append(remaining, t)
		}
	}
	return found, remaining, blockedIDs
}

func attachOracleVisible(spec *wf.GraphSpec, visibleDir, visibleManifest string) {
	if visibleDir == "" || visibleManifest == "" {
		return
	}
	for i := range spec.Nodes {
		if in, ok := spec.Nodes[i].Input.(TaskWorkerInput); ok {
			in.OracleVisibleDir = visibleDir
			in.OracleVisibleManifest = visibleManifest
			spec.Nodes[i].Input = in
		}
	}
}

// buildInitialTaskGraph builds the TaskGraph wf.GraphSpec from DesignPlan.Tasks.
// NodeSpec.Tier is omitted so TaskWorker runs at TierStandard while TaskRecover
// retains its declared TierStrong dispatch; wave-1 tasks (len(After) == 0) use
// "task-worker-forked" when 2+ wave-1 tasks exist so they inherit SpecExplore.
func buildInitialTaskGraph(plan DesignPlan, slug, integrationTree, integrationBranch, baseSHA, suiteCmd, buildCmd string) wf.GraphSpec {
	wave1Count := countWave1Tasks(plan.Tasks)
	nodes := make([]wf.NodeSpec, 0, len(plan.Tasks))
	var edges []wf.EdgeSpec
	for _, t := range plan.Tasks {
		paths := make([]string, len(t.Paths))
		for i, p := range t.Paths {
			paths[i] = p.String()
		}
		tmpl := "task-worker"
		if wave1Count >= 2 && len(t.After) == 0 {
			tmpl = "task-worker-forked"
		}
		nodes = append(nodes, wf.NodeSpec{
			ID:       t.ID,
			Template: tmpl,
			Effort:   normalizeTaskEffort(t.Effort),
			Input: TaskWorkerInput{
				Mode:              WorkerModeTask,
				TaskID:            t.ID,
				Slug:              slug,
				Title:             t.Title,
				Goal:              t.Goal,
				Paths:             paths,
				SpecPath:          plan.SpecPathString(),
				IntegrationTree:   integrationTree,
				IntegrationBranch: integrationBranch,
				BaseSHA:           baseSHA,
				SuiteCommand:      suiteCmd,
				BuildCommand:      buildCmd,
			},
		})
		for _, dep := range t.After {
			edges = append(edges, wf.EdgeSpec{After: dep, Node: t.ID})
		}
	}
	return wf.GraphSpec{Nodes: nodes, Edges: edges}
}

type fixGroup struct {
	TaskID   string
	After    string
	Findings []ReportFinding
	Paths    []string
}

const maxFixGroupSize = 5

func normalizeFixPath(p string) string {
	cleaned := path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "./"))
	if cleaned == "" || cleaned == "." {
		return ""
	}
	return cleaned
}

// assignFixGroups clusters confirmed Blocking and Should-fix findings that
// share any overlapping repo-relative file path (connected components on
// normalized paths, capped at maxFixGroupSize findings per bundle) into
// file-disjoint fix tasks, assigning deterministic fix-r{round}-{i} task IDs.
// It returns both the ordered groups and a map from original findings slice
// index to assigned task ID.
func assignFixGroups(findings []ReportFinding, round int) ([]fixGroup, map[int]string) {
	type eligible struct {
		origIdx int
		finding ReportFinding
		paths   []string
	}
	var items []eligible
	for idx, f := range findings {
		if f.Severity != SeverityBlocking && f.Severity != SeverityShouldFix {
			continue
		}
		seenPath := make(map[string]bool, len(f.Paths))
		var normPaths []string
		for _, p := range f.Paths {
			np := normalizeFixPath(p.String())
			if np != "" && !seenPath[np] {
				seenPath[np] = true
				normPaths = append(normPaths, np)
			}
		}
		items = append(items, eligible{origIdx: idx, finding: f, paths: normPaths})
	}

	parent := make([]int, len(items))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}
	}

	pathOwner := make(map[string]int)
	pathlessOwner := -1
	for i, it := range items {
		if len(it.paths) == 0 {
			if pathlessOwner >= 0 {
				union(i, pathlessOwner)
			} else {
				pathlessOwner = i
			}
			continue
		}
		for _, p := range it.paths {
			if owner, ok := pathOwner[p]; ok {
				union(i, owner)
			} else {
				pathOwner[p] = i
			}
		}
	}

	var compOrder []int
	compMembers := make(map[int][]int)
	for i := range items {
		r := find(i)
		if _, exists := compMembers[r]; !exists {
			compOrder = append(compOrder, r)
		}
		compMembers[r] = append(compMembers[r], i)
	}

	type group struct {
		findings []ReportFinding
		indices  []int
		paths    map[string]bool
		afterIdx int
	}
	var groups []group
	for _, r := range compOrder {
		members := compMembers[r]
		prevIdx := -1
		for start := 0; start < len(members); start += maxFixGroupSize {
			end := start + maxFixGroupSize
			if end > len(members) {
				end = len(members)
			}
			g := group{paths: make(map[string]bool), afterIdx: prevIdx}
			for _, mIdx := range members[start:end] {
				it := items[mIdx]
				g.findings = append(g.findings, it.finding)
				g.indices = append(g.indices, it.origIdx)
				for _, p := range it.paths {
					g.paths[p] = true
				}
			}
			prevIdx = len(groups)
			groups = append(groups, g)
		}
	}

	// Deterministically fold overflow groups beyond MaxJudgeCap so FixTasks never exceeds MaxNodes/2.
	if len(groups) > MaxJudgeCap {
		for i := MaxJudgeCap; i < len(groups); i++ {
			dst := i % MaxJudgeCap
			groups[dst].findings = append(groups[dst].findings, groups[i].findings...)
			groups[dst].indices = append(groups[dst].indices, groups[i].indices...)
			for p := range groups[i].paths {
				groups[dst].paths[p] = true
			}
		}
		groups = groups[:MaxJudgeCap]
	}

	out := make([]fixGroup, 0, len(groups))
	taskByIndex := make(map[int]string, len(findings))
	for i, g := range groups {
		taskID := fmt.Sprintf("fix-r%d-%d", round, i+1)
		var afterID string
		if g.afterIdx >= 0 && g.afterIdx < i {
			afterID = fmt.Sprintf("fix-r%d-%d", round, g.afterIdx+1)
		}
		var pathList []string
		for p := range g.paths {
			pathList = append(pathList, p)
		}
		slices.Sort(pathList)
		out = append(out, fixGroup{
			TaskID:   taskID,
			After:    afterID,
			Findings: g.findings,
			Paths:    pathList,
		})
		for _, idx := range g.indices {
			taskByIndex[idx] = taskID
		}
	}
	return out, taskByIndex
}

func formatFixTasksPlan(groups []fixGroup) string {
	if len(groups) == 0 {
		return ""
	}
	var b strings.Builder
	for i, g := range groups {
		if i > 0 {
			b.WriteByte('\n')
		}
		paths := "pathless"
		if len(g.Paths) > 0 {
			paths = strings.Join(g.Paths, ", ")
		}
		noun := "findings"
		if len(g.Findings) == 1 {
			noun = "finding"
		}
		fmt.Fprintf(&b, "- %s (paths: %s): %d %s", g.TaskID, paths, len(g.Findings), noun)
	}
	return b.String()
}

// groupFindingsIntoFixTasks clusters confirmed Blocking and Should-fix findings
// with overlapping file paths into file-disjoint fix tasks (capped at
// maxFixGroupSize findings per worker). Consecutive chunks split from the same
// overlapping component are chained with After edges so onTaskNodeSettled
// serializes them through each predecessor's land-task while disjoint
// components fan out in parallel.
func groupFindingsIntoFixTasks(findings []ReportFinding, round int, stepBackGuidance, slug, specPath, integrationTree, integrationBranch, baseSHA, suiteCmd, buildCmd string, efforts ...FixEffortHint) wf.GraphSpec {
	return groupFindingsIntoFixTasksWithOracle(findings, round, stepBackGuidance, slug, specPath, integrationTree, integrationBranch, baseSHA, suiteCmd, buildCmd, "", "", efforts...)
}

func groupFindingsIntoFixTasksWithOracle(findings []ReportFinding, round int, stepBackGuidance, slug, specPath, integrationTree, integrationBranch, baseSHA, suiteCmd, buildCmd, oracleVisibleDir, oracleVisibleManifest string, efforts ...FixEffortHint) wf.GraphSpec {
	groups, _ := assignFixGroups(findings, round)
	effortByTaskID := make(map[string]string, len(efforts))
	for _, h := range efforts {
		if e := normalizeTaskEffort(h.Effort); e != "" && strings.TrimSpace(h.TaskID) != "" {
			effortByTaskID[strings.TrimSpace(h.TaskID)] = e
		}
	}
	nodes := make([]wf.NodeSpec, 0, len(groups))
	var edges []wf.EdgeSpec
	for _, g := range groups {
		var sum strings.Builder
		var assignedIDs []string
		hasVisibleOracle := false
		for j, f := range g.Findings {
			if j > 0 {
				sum.WriteString("\n\n")
			}
			fid := strings.TrimSpace(f.FindingID)
			if fid != "" {
				assignedIDs = append(assignedIDs, fid)
				fmt.Fprintf(&sum, "- [%s] [%s] %s — %s\n  Evidence: %s", fid, f.Severity, f.Location, f.Claim, f.Evidence)
			} else {
				fmt.Fprintf(&sum, "- [%s] %s — %s\n  Evidence: %s", f.Severity, f.Location, f.Claim, f.Evidence)
			}
			if f.FixShape != "" {
				fmt.Fprintf(&sum, "\n  Suggested shape: %s", f.FixShape)
			}
			if f.OracleTier == OracleTierHeldOut {
				if len(f.OracleRequirementIDs) > 0 {
					fmt.Fprintf(&sum, "\n  Requirement IDs: %s", strings.Join(f.OracleRequirementIDs, ", "))
				}
				continue
			}
			if strings.TrimSpace(f.OracleCaseID) != "" {
				hasVisibleOracle = true
			}
			if f.Repro != nil && strings.TrimSpace(f.Repro.Command) != "" {
				cmdText := oneLine(f.Repro.Command)
				if strings.TrimSpace(f.OracleCaseID) != "" && oracleVisibleDir != "" {
					cmdText = fmt.Sprintf("ORACLE_DIR=%q %s", oracleVisibleDir, cmdText)
				}
				fmt.Fprintf(&sum, "\n  Executable repro command: %s", cmdText)
				if f.Repro.ObservedExit != 0 || strings.TrimSpace(f.Repro.ObservedOutput) != "" {
					fmt.Fprintf(&sum, "\n  Observed failing output (exit %d): %s", f.Repro.ObservedExit, strings.TrimSpace(f.Repro.ObservedOutput))
				}
				if strings.TrimSpace(f.Repro.TestPath) != "" && strings.TrimSpace(f.Repro.TestCode) != "" {
					fmt.Fprintf(&sum, "\n  Transient repro test (%s):\n%s", strings.TrimSpace(f.Repro.TestPath), f.Repro.TestCode)
				}
			}
		}
		var visDir, visManifest string
		if hasVisibleOracle && oracleVisibleDir != "" && oracleVisibleManifest != "" {
			visDir = oracleVisibleDir
			visManifest = oracleVisibleManifest
		}
		nodes = append(nodes, wf.NodeSpec{
			ID:       g.TaskID,
			Template: "task-worker",
			Effort:   effortByTaskID[g.TaskID],
			Input: TaskWorkerInput{
				Mode:                  WorkerModeFix,
				TaskID:                g.TaskID,
				Slug:                  slug,
				Paths:                 g.Paths,
				FindingsSummary:       sum.String(),
				StepBackGuidance:      stepBackGuidance,
				SpecPath:              specPath,
				IntegrationTree:       integrationTree,
				IntegrationBranch:     integrationBranch,
				BaseSHA:               baseSHA,
				SuiteCommand:          suiteCmd,
				BuildCommand:          buildCmd,
				OracleVisibleDir:      visDir,
				OracleVisibleManifest: visManifest,
				AssignedFindingIDs:    assignedIDs,
			},
		})
		if g.After != "" {
			edges = append(edges, wf.EdgeSpec{After: g.After, Node: g.TaskID})
		}
	}
	return wf.GraphSpec{Nodes: nodes, Edges: edges}
}

type taskGraphSummary struct {
	Conflicts     []ReportedConflict      `json:"conflicts,omitempty"`
	Failed        []string                `json:"failed,omitempty"`
	Dropped       []string                `json:"dropped,omitempty"`
	Landed        int                     `json:"landed"`
	LandedTaskIDs []string                `json:"landedTaskIds,omitempty"`
	Declined      []DeclinedFindingRecord `json:"declined,omitempty"`
	ReproReqJSON  string                  `json:"reproReqJson"`
}

func summarizeTaskGraph(res wf.GraphResult) taskGraphSummary {
	var s taskGraphSummary
	if res.SourceError != "" {
		s.Failed = append(s.Failed, "source: "+res.SourceError)
	}
	for _, n := range res.Completed {
		switch n.Template {
		case "task-worker", "task-worker-forked":
			out, err := wf.DecodeNodeResult[TaskWorkerResult](n)
			if err == nil {
				if out.RequirementConflict != nil {
					s.Conflicts = append(s.Conflicts, ReportedConflict{Source: n.ID, Conflict: *out.RequirementConflict})
				}
				for _, df := range out.DeclinedFindings {
					if fid := strings.TrimSpace(df.FindingID); fid != "" {
						s.Declined = append(s.Declined, DeclinedFindingRecord{
							TaskID:    n.ID,
							FindingID: fid,
							Reason:    strings.TrimSpace(df.Reason),
						})
					}
				}
			}
		case "land-task":
			out, err := wf.DecodeNodeResult[LandTaskResult](n)
			if err == nil && out.Landed {
				s.Landed++
				taskID := out.TaskID
				if taskID == "" {
					taskID = strings.TrimSuffix(n.ID, "-land")
				}
				s.LandedTaskIDs = append(s.LandedTaskIDs, taskID)
			}
		}
	}
	for _, n := range res.Failed {
		if isTaskWorkerTemplate(n.Template) {
			if out, err := wf.DecodeNodeResult[TaskWorkerResult](n); err == nil && out.RequirementConflict != nil {
				s.Conflicts = append(s.Conflicts, ReportedConflict{Source: n.ID, Conflict: *out.RequirementConflict})
				continue
			}
		}
		reason := fmt.Sprint(n.Class)
		if n.Terminal != "" {
			reason += " (" + n.Terminal + ")"
		}
		if n.Template == "land-task" {
			if out, err := wf.DecodeNodeResult[LandTaskResult](n); err == nil && out.Reason != "" {
				reason += ": " + out.Reason
			}
		}
		s.Failed = append(s.Failed, fmt.Sprintf("%s [%s]: %s", n.ID, n.Template, reason))
	}
	for _, d := range res.Dropped {
		msg := fmt.Sprintf("%s [%s]: %s", d.ID, d.Template, d.Reason)
		if d.BlockedBy != "" {
			msg += " (blocked by " + d.BlockedBy + ")"
		}
		s.Dropped = append(s.Dropped, msg)
	}
	return s
}

// isGitInfraFailure reports whether a git.merge failure diagnostic reflects an
// infrastructure or sandbox error (EROFS/EACCES/EPERM, lockfile/object-store
// write refusal, or unavailable git binary) rather than a merge conflict.
func isGitInfraFailure(diag string) bool {
	low := strings.ToLower(diag)
	for _, pat := range []string{
		"read-only file system",
		"operation not permitted",
		"permission denied",
		"insufficient permission",
		"git.merge: record ownership:",
		"git.merge unavailable:",
		"unable to create '",
		"cannot lock ref",
		"no space left on device",
		"input/output error",
		": erofs",
		": eacces",
		": eperm",
	} {
		if strings.Contains(low, pat) {
			return true
		}
	}
	return false
}

func truncateTail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "...\n" + s[len(s)-max:]
}
