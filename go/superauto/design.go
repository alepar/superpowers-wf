package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	MaxTaskNodes = 20
	MaxTaskDepth = 20 // TaskGraph inserts T-land after each T, doubling chain depth to <= 2*MaxTaskDepth.
)

// designPlanCheck returns the inline wf.Checkf for Design and DesignRefine.
// Validates:
//   - If RequirementConflict != nil: conflict fields are valid.
//   - Else: non-empty valid relative SpecPath, non-empty Summary,
//     1 <= len(Tasks) <= 20, unique task IDs, non-empty Title/Goal/Paths,
//     acyclic After edges referencing declared task IDs.
func designPlanCheck() wf.Check[DesignPlan] {
	spec := form.MustParse[form.RepoPath]("docs/superpowers/specs/demo/demo-design.md")
	validExample := DesignPlan{
		SpecPath: &spec,
		Summary:  "Implement demo module and tests.",
		Tasks: []TaskSpec{{
			ID:    "T1",
			Title: "Implement core",
			Goal:  "Add core implementation and unit tests.",
			Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("core.go")},
		}},
	}
	return wf.Checkf("design-plan-schema", func(p DesignPlan, _ wf.Ctx) error {
		return checkDesignPlan(p)
	}).
		Accepts(validExample).
		Refuses(DesignPlan{}, "specPath is required")
}

func checkDesignPlan(p DesignPlan) error {
	if p.RequirementConflict != nil {
		return p.RequirementConflict.check()
	}
	if p.SpecPath == nil || p.SpecPath.IsZero() {
		return fmt.Errorf("specPath is required")
	}
	if strings.TrimSpace(p.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if len(p.Tasks) == 0 {
		return fmt.Errorf("tasks must contain 1 to %d items unless requirementConflict is set", MaxTaskNodes)
	}
	if len(p.Tasks) > MaxTaskNodes {
		return fmt.Errorf("tasks has %d items, max is %d", len(p.Tasks), MaxTaskNodes)
	}
	byID := make(map[string]int, len(p.Tasks))
	for i, task := range p.Tasks {
		id := strings.TrimSpace(task.ID)
		if id == "" {
			return fmt.Errorf("task %d: id is required", i)
		}
		if strings.HasSuffix(strings.ToLower(id), "-land") {
			return fmt.Errorf("task %q cannot end with \"-land\" (reserved for serialized landing nodes)", task.ID)
		}
		if _, dup := byID[task.ID]; dup {
			return fmt.Errorf("duplicate task id %q", task.ID)
		}
		byID[task.ID] = i
		if strings.TrimSpace(task.Title) == "" {
			return fmt.Errorf("task %q: title is required", task.ID)
		}
		if strings.TrimSpace(task.Goal) == "" {
			return fmt.Errorf("task %q: goal is required", task.ID)
		}
		if len(task.Paths) == 0 {
			return fmt.Errorf("task %q: at least one repo-relative path is required", task.ID)
		}
		for j, path := range task.Paths {
			if path.IsZero() {
				return fmt.Errorf("task %q path %d is empty", task.ID, j)
			}
		}
	}
	// Verify After edges reference declared IDs and are acyclic.
	adj := make(map[string][]string, len(p.Tasks))
	inDeg := make(map[string]int, len(p.Tasks))
	for _, task := range p.Tasks {
		seenDep := map[string]bool{}
		for _, dep := range task.After {
			if dep == task.ID {
				return fmt.Errorf("task %q cannot depend on itself", task.ID)
			}
			if _, ok := byID[dep]; !ok {
				return fmt.Errorf("task %q depends on unknown task %q", task.ID, dep)
			}
			if !seenDep[dep] {
				seenDep[dep] = true
				adj[dep] = append(adj[dep], task.ID)
				inDeg[task.ID]++
			}
		}
	}
	depth := make(map[string]int, len(p.Tasks))
	var queue []string
	for _, task := range p.Tasks {
		if inDeg[task.ID] == 0 {
			depth[task.ID] = 1
			queue = append(queue, task.ID)
		}
	}
	visited := 0
	maxDepth := 0
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		visited++
		if depth[u] > maxDepth {
			maxDepth = depth[u]
		}
		for _, v := range adj[u] {
			if depth[u]+1 > depth[v] {
				depth[v] = depth[u] + 1
			}
			inDeg[v]--
			if inDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if visited != len(p.Tasks) {
		return fmt.Errorf("task After dependencies contain a cycle")
	}
	if maxDepth > MaxTaskDepth {
		return fmt.Errorf("task chain depth %d exceeds max %d", maxDepth, MaxTaskDepth)
	}
	return nil
}

// formatDesignFindings renders confirmed design roast findings as plain text for DesignRefine.
func formatDesignFindings(r RoastResult) string {
	var b strings.Builder
	for i, f := range r.Report.Confirmed {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "- [%s] %s — %s\n  Evidence: %s", f.Severity, f.Location, f.Claim, f.Evidence)
	}
	if b.Len() == 0 {
		return "none"
	}
	return b.String()
}
