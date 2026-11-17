package superauto

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const leafMaxFilesParam = "leaf-max-files"
const leafMaxCriteriaParam = "leaf-max-criteria"
const leafMaxInterfacesParam = "leaf-max-interfaces"

func parseLeafSizeLimits(files, criteria, interfaces string) (leafSizeLimits, error) {
	limits := defaultLeafSizeLimits()
	for _, p := range []struct {
		name, raw string
		dest      *int
	}{{leafMaxFilesParam, files, &limits.Files}, {leafMaxCriteriaParam, criteria, &limits.Criteria}, {leafMaxInterfacesParam, interfaces, &limits.Interfaces}} {
		if p.raw == "" {
			continue
		}
		n, err := strconv.Atoi(p.raw)
		if err != nil || n <= 0 {
			return limits, fmt.Errorf("%s must be a positive integer", p.name)
		}
		*p.dest = n
	}
	return limits, nil
}
func declareLeafSizeParams(d *wf.Def) func(wf.Ctx) (leafSizeLimits, error) {
	files := d.Param("leaf-max-files")
	criteria := d.Param("leaf-max-criteria")
	interfaces := d.Param("leaf-max-interfaces")
	return func(ctx wf.Ctx) (leafSizeLimits, error) {
		return parseLeafSizeLimits(ctx.Param(files), ctx.Param(criteria), ctx.Param(interfaces))
	}
}

type sizeLimitsOutput struct {
	Files      int `json:"leafMaxFiles"`
	Criteria   int `json:"leafMaxCriteria"`
	Interfaces int `json:"leafMaxInterfaces"`
}

func sizeLimitsValue(l leafSizeLimits) sizeLimitsOutput {
	return sizeLimitsOutput{l.Files, l.Criteria, l.Interfaces}
}

var leafFilesInput = wf.Bound("LEAF_MAX_FILES", "{leafMaxFiles}")
var leafCriteriaInput = wf.Bound("LEAF_MAX_CRITERIA", "{leafMaxCriteria}")
var leafInterfacesInput = wf.Bound("LEAF_MAX_INTERFACES", "{leafMaxInterfaces}")

type sizeCorrection struct {
	ID   string   `json:"id"`
	Size TaskSize `json:"size"`
}

func sizedPromotionDecision(o promoOut, tree gateTree, parent string, limits leafSizeLimits) (applyOut, error) {
	if err := validatePromotionRows(o, tree, parent); err != nil {
		return applyOut{}, err
	}
	var out applyOut
	for _, row := range o.Rows {
		var bead gateBead
		for _, b := range tree.Beads {
			if b.ID == row.ID {
				bead = b
				break
			}
		}
		if structuralKind(bead) != "" {
			continue
		}
		size := bead.Size
		if row.Size != nil {
			size = row.Size
		}
		if size == nil {
			return applyOut{}, fmt.Errorf("promotion size: %s has no declaration; supply a complete size correction", row.ID)
		}
		if err := validateTaskSize(*size); err != nil {
			return applyOut{}, fmt.Errorf("promotion size: %s: %w", row.ID, err)
		}
		verdict, test := classifyTaskSize(*size, limits)
		if row.Verdict != promoSplit && (row.Verdict != verdict || row.Test != test) {
			return applyOut{}, fmt.Errorf("promotion size: %s requires verdict %s and test %s", row.ID, verdict, test)
		}
		if verdict == promoPromote {
			out.Promoted = append(out.Promoted, row.ID)
		}
		out.Split = out.Split || row.Verdict == promoSplit
		if row.Size != nil {
			out.Corrections = append(out.Corrections, sizeCorrection{row.ID, *size})
		}
	}
	return out, nil
}
func sizeCorrectionEffects(out applyOut) []wf.Effect {
	var effects []wf.Effect
	for _, fix := range out.Corrections {
		raw, _ := json.Marshal(fix.Size)
		effects = append(effects, bd.SetMetadata(wf.KeyOf("promotion-size", fix.ID, string(raw)), fix.ID, map[string]string{metaSize: string(raw)}))
	}
	return effects
}

func validateDecompositionSizes(items []WorkItem, tree gateTree, parent string) error {
	for _, item := range items {
		var bead *gateBead
		for i := range tree.Beads {
			b := &tree.Beads[i]
			if b.open() && b.Parent == parent && b.Title == item.Title {
				bead = b
				break
			}
		}
		if bead == nil {
			return fmt.Errorf("decompose size: %s has no open direct child bead", item.Title)
		}
		if structuralKind(*bead) != "" {
			continue
		}
		if item.Size == nil {
			return fmt.Errorf("decompose size: %s has no declaration", item.Title)
		}
		if err := validateTaskSize(*item.Size); err != nil {
			return fmt.Errorf("decompose size: %s: %w", item.Title, err)
		}
		if !reflect.DeepEqual(item.Size, bead.Size) {
			return fmt.Errorf("decompose size: %s does not match bead sp_size", item.Title)
		}
	}
	for _, b := range tree.Beads {
		if !b.open() || b.Parent != parent || structuralKind(b) != "" {
			continue
		}
		if b.Size == nil {
			return fmt.Errorf("decompose size: %s has no declaration", b.Title)
		}
		if err := validateTaskSize(*b.Size); err != nil {
			return fmt.Errorf("decompose size: %s: %w", b.Title, err)
		}
	}
	return nil
}
func decompositionSizeCheck(epicOf func(designPlan) string, parent ...string) wf.Check[designPlan] {
	obsOf := func(p designPlan) wf.Observation[shell.Result] {
		epic := epicOf(p)
		if len(parent) == 0 {
			return gateTreeObs(epic)
		}
		return shell.Observe(shell.Run("bash", "-c", localPromotionTreeScript, "graph-gate-tree", epic, "{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}", parent[0]).In("{workdir}"))
	}
	goodSize := TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	good := designPlan{EpicID: "example-root", Items: []WorkItem{{Title: "worker", Size: &goodSize}}}
	bad := designPlan{EpicID: "example-root", Items: []WorkItem{{Title: "worker"}}}
	example := `{"root":"example-root","reviewParent":"example-root","tree":[{"id":"example-task","title":"worker","parent":"example-root","metadata":{"sp_size":{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}}}]}`
	return wf.Checkf("decompose-size", func(p designPlan, c wf.Ctx) error {
		if epicOf(p) == "" {
			return nil
		}
		tree, err := readGateTree(c, obsOf(p))
		if err != nil {
			return err
		}
		reviewed := tree.Root
		if len(parent) > 0 {
			reviewed = tree.ReviewParent
		}
		return validateDecompositionSizes(p.Items, tree, reviewed)
	}).ObservesFrom(func(p designPlan) []wf.Reader {
		if epicOf(p) == "" {
			return nil
		}
		return []wf.Reader{obsOf(p)}
	}).
		Accepts(good, wf.ExampleObserved(obsOf(good), shell.Result{Stdout: example})).
		Refuses(bad, "decompose size: worker has no declaration", wf.ExampleObserved(obsOf(bad), shell.Result{Stdout: example}))
}

func leafSizeParamSpecs() []wf.ParamSpec {
	return []wf.ParamSpec{
		{Name: leafMaxFilesParam, Value: "8", Source: "maximum declared files for a leaf"},
		{Name: leafMaxCriteriaParam, Value: "12", Source: "maximum acceptance criteria for a leaf"},
		{Name: leafMaxInterfacesParam, Value: "6", Source: "maximum public interfaces for a leaf"},
	}
}
func leafSizePreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "leaf-size-limits", Run: func(c wf.PreflightContext) *wf.Refusal {
		_, err := parseLeafSizeLimits(c.Params[leafMaxFilesParam], c.Params[leafMaxCriteriaParam], c.Params[leafMaxInterfacesParam])
		if err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "supply positive integer leaf limits"}
		}
		return nil
	}}
}
