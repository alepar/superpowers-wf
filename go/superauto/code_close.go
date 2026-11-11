package superauto

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// codeCloseBinding is carried in the close intent itself, so recovery cannot
// replace the measurement or review that authorized this invocation's close.
type codeCloseBinding struct {
	Root       string                `json:"root"`
	Invocation string                `json:"invocation"`
	Worktree   string                `json:"worktree"`
	RunDir     string                `json:"runDir"`
	Source     codeReviewSource      `json:"source"`
	Evidence   SuiteMeasurementCheck `json:"evidence"`
	Stamp      string                `json:"stamp"`
}

type codeAcceptance struct {
	Accepted bool   `json:"accepted"`
	Binding  string `json:"standaloneCloseBinding"`
}

func standaloneRootClose() wf.ExternalEffect {
	e := bd.Close(wf.KeyOf("close-root", "{epic}", "{invocationId}"), "{epic}", "standalone accepted")
	e.Args["standaloneAcceptance"] = "{standaloneCloseBinding}"
	return e
}

// StandaloneCloseRuntime decorates the client's bd runtime. All observations,
// completion checks and caller-owned operations keep the underlying semantics.
// Only a new standalone close application consumes the shared read-only proof.
func StandaloneCloseRuntime(delegate wf.AdapterRuntime) wf.AdapterRuntime {
	return standaloneCloseRuntime{delegate}
}

type standaloneCloseRuntime struct{ wf.AdapterRuntime }

func (r standaloneCloseRuntime) Apply(workspace string, e wf.ExternalEffect) (json.RawMessage, error) {
	raw, guarded := e.Args["standaloneAcceptance"]
	if e.Adapter != "bd" || e.Op != "close" || !guarded {
		return r.AdapterRuntime.Apply(workspace, e)
	}
	// An already completed historical close needs no new acceptance evidence.
	status, err := r.AdapterRuntime.Check(workspace, e)
	if err != nil {
		return nil, err
	}
	if status == wf.EffectDone {
		return json.RawMessage(`{}`), nil
	}
	if status != wf.EffectNotDone {
		return nil, fmt.Errorf("standalone close completion unknown")
	}
	var binding codeCloseBinding
	text, ok := raw.(string)
	if !ok || json.Unmarshal([]byte(text), &binding) != nil {
		return nil, fmt.Errorf("standalone close binding missing or invalid")
	}
	expected := bd.Close(wf.KeyOf("close-root", binding.Root, binding.Invocation), binding.Root, "")
	if binding.Root == "" || binding.Invocation == "" || e.Args["id"] != binding.Root || e.KeyID() != expected.KeyID() ||
		binding.Worktree == "" || binding.RunDir == "" || !binding.Source.Valid || binding.Source.Path == "" || binding.Stamp == "" || !codeGreenMeasurement(binding.Evidence) ||
		binding.Source.MeasurementRef != binding.Evidence.MeasurementRef || !reflect.DeepEqual(binding.Source.Measurement, binding.Evidence.Measurement) {
		return nil, fmt.Errorf("standalone close binding missing or invalid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	current, err := EvaluateSuiteMeasurement(ctx, binding.Worktree, binding.RunDir)
	if err != nil {
		return nil, fmt.Errorf("standalone close evidence unavailable: %w", err)
	}
	if !codeGreenMeasurement(current) || current.MeasurementRef != binding.Evidence.MeasurementRef ||
		!reflect.DeepEqual(current.Measurement, binding.Evidence.Measurement) || !reflect.DeepEqual(current.Revalidation, binding.Evidence.Revalidation) ||
		current.Revalidation.Current != binding.Source.Identity {
		return nil, fmt.Errorf("standalone close evidence changed or stale")
	}
	stamp := exec.CommandContext(ctx, "bash", "-c", codeReviewStampScript, "review-stamp", binding.Source.Path)
	stamp.Dir = binding.Worktree
	latest, err := stamp.Output()
	if err != nil || string(latest) != binding.Stamp {
		return nil, fmt.Errorf("standalone close review changed or unavailable")
	}
	eligible, err := r.AdapterRuntime.Read(workspace, bd.CloseEligible(binding.Root).Desc())
	if err != nil {
		return nil, fmt.Errorf("standalone close eligibility unavailable: %w", err)
	}
	var ids []string
	if err := json.Unmarshal(eligible, &ids); err != nil {
		return nil, fmt.Errorf("standalone close eligibility invalid: %w", err)
	}
	if !slices.Contains(ids, binding.Root) {
		return nil, fmt.Errorf("standalone root is no longer close eligible")
	}
	return r.AdapterRuntime.Apply(workspace, e)
}
