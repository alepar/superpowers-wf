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
	ResearchDossier string `json:"researchDossier,omitempty"`
}

// TaskPrepareOut preserves eval.py's TaskPrepare contract (Output.integrationBranch)
// and provides clean relative paths for TaskWorker.
type TaskPrepareOut struct {
	TaskID            string `json:"taskId"`
	Worktree          string `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir           string `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Branch            string `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	IntegrationBranch string `json:"integrationBranch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	BaseSHA           string `json:"baseSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	SpecPath          string `json:"specPath"`
	Title             string `json:"title,omitempty"`
	Goal              string `json:"goal,omitempty"`
	PathsText         string `json:"pathsText,omitempty"`
	FindingsSummary   string `json:"findingsSummary,omitempty"`
	StepBackGuidance  string `json:"stepBackGuidance,omitempty"`
	SuiteCommand      string `json:"suiteCommand"`
	BuildCommand      string `json:"buildCommand"`
	ResearchDossier   string `json:"researchDossier,omitempty"`
}

type TaskWorkerOutput struct {
	Head                string               `json:"head" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$|^$" description:"Full lowercase commit SHA on your task branch; empty only when requirementConflict is set."`
	TestsPassed         bool                 `json:"testsPassed" description:"True only when the suite (and build command if configured) passed at head."`
	Summary             string               `json:"summary" maxlen:"4000" description:"Concise summary of implemented changes and verification."`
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
	Summary             string               `json:"summary,omitempty"`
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
}

type landState struct {
	Attempt         int    `json:"attempt"`
	CurrentHead     string `json:"currentHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	IntegrationHead string `json:"integrationHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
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
	TaskID string `json:"taskId"`
	Landed bool   `json:"landed"`
	Head   string `json:"head,omitempty"`
	Reason string `json:"reason,omitempty"`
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

// taskWorkerChild builds the "task-worker" (or "task-worker-forked") SpawnGraph template:
// TaskPrepare (Compute) -> TaskWorker (Agent, TierStandard) -> bounded
// TaskRecover (Agent, TierStrong, max 1 visit) on worker failure/block.
// Only TaskWorker carries wf.ForkFrom when configured; TaskRecover is never forked.
func taskWorkerChild(opts ...taskWorkerOption) *wf.Def {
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
		TaskPrepare        struct{}
		TaskWorker         struct{}
		TaskRecoverPrep    struct{}
		TaskRecover        struct{}
		TaskWorkerDone     struct{}
		TaskWorkerConflict struct{}
		TaskWorkerFailed   struct{}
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
			TaskID:            in.TaskID,
			Worktree:          wt,
			Workdir:           wt,
			Branch:            branch,
			IntegrationBranch: in.IntegrationBranch,
			BaseSHA:           baseSHA,
			SpecPath:          specPath,
			Title:             in.Title,
			Goal:              in.Goal,
			PathsText:         strings.Join(in.Paths, "\n"),
			FindingsSummary:   in.FindingsSummary,
			StepBackGuidance:  in.StepBackGuidance,
			SuiteCommand:      in.SuiteCommand,
			BuildCommand:      in.BuildCommand,
			ResearchDossier:   researchDossierInWorktree(wt, in.ResearchDossier),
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
	outputCheck := wf.Checkf("task-worker-output", func(o TaskWorkerOutput, _ wf.Ctx) error {
		if o.RequirementConflict != nil {
			return o.RequirementConflict.check()
		}
		if strings.TrimSpace(o.Summary) == "" {
			return fmt.Errorf("summary is required")
		}
		if !o.TestsPassed {
			return fmt.Errorf("testsPassed must be true unless requirementConflict is set")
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
			Summary:           out.Summary,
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
		return TaskWorkerResult{TaskID: in.TaskID, Status: TaskWorkerFailedStatus}
	})

	return wf.Typed[TaskWorkerInput, TaskWorkerResult](d).Def()
}

const (
	landFailureMergeConflict = "merge-conflict"
	landFailureBuildRed      = "build-red"
	landFailureInfra         = "infra-error"
)

// landTaskChild builds the "land-task" SpawnGraph template:
// LandMerge -> BuildCheck -> RemoveWorktree -> Landed.
// On conflict or red build (C08): workflow runs LandReset (git merge --abort /
// git reset --hard HEAD^1 — NEVER agent-run), dispatches 1 bounded RebaseFix
// (Agent) in the task worktree, retries LandMerge -> BuildCheck once; 2nd
// failure -> LandReset -> LandFailed. Git infrastructure/sandbox failures
// (EROFS, EACCES, EPERM, unavailable git) route to LandInfraGate (wf.Reserved)
// so the operator can fix permissions and retry without burning RebaseFix or
// dropping downstream SpawnGraph dependents, or explicitly abort to LandBlocked.
func landTaskChild() *wf.Def {
	type (
		LandMerge      struct{}
		BuildCheck     struct{}
		RemoveWorktree struct{}
		LandReset      struct{}
		LandInfraGate  struct{}
		RebaseFix      struct{}
		Landed         struct{}
		LandFailed     struct{}
		LandBlocked    struct{}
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
		return landState{
			Attempt:         c.Count(attempts),
			CurrentHead:     head,
			IntegrationHead: strings.TrimSpace(intHead),
		}, nil
	}).Observes(intHeadObs)

	const buildScript = `cmd=$(cat); if [ -n "$cmd" ]; then bash -c "$cmd"; fi`
	buildCheck := shell.Command[BuildCheck](d, shell.Run("bash", "-c", buildScript, "build-check").WithStdin("{buildCommand}").In("{integrationTree}"))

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
		if c.Count(buildFailed) > 0 {
			kind = landFailureBuildRed
			diag = "build command failed on integration branch: " + in.BuildCommand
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
			BuildCommand:    in.BuildCommand,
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

	// BuildCheck -> RemoveWorktree on exit 0, else LandReset.
	buildOK := buildCheck.To(removeWorktree, "build green")
	buildRed := buildCheck.To(landReset, "build red: reset").With(buildFailed.Inc())
	buildCheck.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[BuildCheck] {
		if r.Exit == 0 {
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
		return LandTaskResult{TaskID: in.TaskID, Landed: true, Head: st.CurrentHead}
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

	return wf.Typed[LandTaskInput, LandTaskResult](d).Def()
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
		for j, f := range g.Findings {
			if j > 0 {
				sum.WriteString("\n\n")
			}
			fmt.Fprintf(&sum, "- [%s] %s — %s\n  Evidence: %s", f.Severity, f.Location, f.Claim, f.Evidence)
			if f.FixShape != "" {
				fmt.Fprintf(&sum, "\n  Suggested shape: %s", f.FixShape)
			}
		}
		nodes = append(nodes, wf.NodeSpec{
			ID:       g.TaskID,
			Template: "task-worker",
			Effort:   effortByTaskID[g.TaskID],
			Input: TaskWorkerInput{
				Mode:              WorkerModeFix,
				TaskID:            g.TaskID,
				Slug:              slug,
				Paths:             g.Paths,
				FindingsSummary:   sum.String(),
				StepBackGuidance:  stepBackGuidance,
				SpecPath:          specPath,
				IntegrationTree:   integrationTree,
				IntegrationBranch: integrationBranch,
				BaseSHA:           baseSHA,
				SuiteCommand:      suiteCmd,
				BuildCommand:      buildCmd,
			},
		})
		if g.After != "" {
			edges = append(edges, wf.EdgeSpec{After: g.After, Node: g.TaskID})
		}
	}
	return wf.GraphSpec{Nodes: nodes, Edges: edges}
}

type taskGraphSummary struct {
	Conflicts     []ReportedConflict `json:"conflicts,omitempty"`
	Failed        []string           `json:"failed,omitempty"`
	Dropped       []string           `json:"dropped,omitempty"`
	Landed        int                `json:"landed"`
	LandedTaskIDs []string           `json:"landedTaskIds,omitempty"`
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
			if err == nil && out.RequirementConflict != nil {
				s.Conflicts = append(s.Conflicts, ReportedConflict{Source: n.ID, Conflict: *out.RequirementConflict})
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
