package superauto

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// measurementExecutableParam is persisted at run start, outside the definition
// hash and slug run key. Direct engine embeddings supply this param explicitly
// with a binary implementing __suite-measurement; the CLI derives its own path.
// Keep that executable available for the lifetime of the run, including resume.
const measurementExecutableParam = "measurementExecutable"

const measurementExecutable = "{" + measurementExecutableParam + "}"

// SuiteMeasurementCheck is the recorded command/observation envelope. A nonempty
// Error always rejects the evidence, even when a measurement was readable.
type SuiteMeasurementCheck struct {
	Measurement    *SuiteMeasurement  `json:"measurement"`
	MeasurementRef string             `json:"measurementRef"`
	Revalidation   *SuiteRevalidation `json:"revalidation"`
	Error          string             `json:"error,omitempty"`
}

// EvaluateSuiteMeasurement freshly evaluates pass or failure evidence without
// writing files. Call it at an I/O boundary, never from workflow Compute.
func EvaluateSuiteMeasurement(ctx context.Context, worktree, runDir string) (SuiteMeasurementCheck, error) {
	return evaluateSuiteMeasurement(ctx, worktree, runDir, true)
}

func evaluateSuiteMeasurement(ctx context.Context, worktree, runDir string, allowFailure bool) (SuiteMeasurementCheck, error) {
	var check SuiteMeasurementCheck
	reject := func(err error) (SuiteMeasurementCheck, error) { check.Error = err.Error(); return check, err }
	current, err := CaptureSuiteIdentity(ctx, worktree, runDir)
	if err != nil {
		return reject(err)
	}
	relative, err := filepath.Rel(current.Client.Root, current.ArtifactDirectory)
	if err != nil || !filepath.IsAbs(current.Client.Root) || !filepath.IsAbs(current.ArtifactDirectory) || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return reject(fmt.Errorf("run directory must be a proper descendant of the actual client root"))
	}
	check.MeasurementRef = filepath.Join(current.ArtifactDirectory, "suite-measurement.json")
	m, err := ReadSuiteMeasurement("", current.ArtifactDirectory)
	if err != nil {
		return reject(err)
	}
	check.Measurement = &m
	proof := proveSuiteMeasurement(ctx, m, current, allowFailure)
	check.Revalidation = &proof
	return check, nil
}

// ObserveSuiteMeasurement is the sole read-only invocation. The caller supplies
// an absolute executable path before switching to the actual run worktree.
func ObserveSuiteMeasurement(binary, worktree, runDir string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run(binary, "__suite-measurement", "--observe", runDir).In(worktree))
}
