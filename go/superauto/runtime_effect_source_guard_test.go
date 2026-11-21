package superauto

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var effectPlaceholder = regexp.MustCompile(`\{[a-zA-Z_][a-zA-Z0-9_.-]*\}`)

// Definition-time effects may use untyped templates. Keep exceptions at the
// individual command and operand so new route effects have to mark spans.
var definitionEffectOperands = map[string][]string{
	"code.go:taskChild:external-repair:In":                             {"{integrationWorktree}"},
	"code.go:taskChild:external-repair:shell.RunWith":                  {"{id}=closed"},
	"code.go:taskChild:merge:git.Merge":                                {"{worktree}", "{head}", "task-{id}"},
	"code.go:taskChild:task-worktree-rm:In":                            {"{integrationWorktree}"},
	"code.go:taskChild:task-worktree-rm:shell.RunWith":                 {"{run}/{id}"},
	"code.go:taskLeftovers:task-leftovers:In":                          {"{integrationWorktree}"},
	"code.go:taskLeftovers:task-leftovers:shell.RunWith":               {"task-{id}", "task-{id}-prev-{run}", "{taskBase}"},
	"code.go:taskWorktreeMark:task-worktree-mark:In":                   {"{integrationWorktree}"},
	"code.go:taskWorktreeMark:task-worktree-mark:shell.RunWith":        {"task-{id}", "{run}/{id}", "{taskBase}"},
	"code.go:taskWorktreeSweep:task-sweep:In":                          {"{integrationWorktree}"},
	"code.go:taskWorktreeSweep:task-sweep:shell.RunWith":               {"{assets}/super-code/scripts/remove-task-worktree", "{slug}"},
	"code.go:triageDetail:triage-detail:In":                            {"{integrationWorktree}"},
	"code.go:triageDetail:triage-detail:shell.Run":                     {"{id}"},
	"code.go:triageEscalation:triage-detail:In":                        {"{integrationWorktree}"},
	"code.go:triageEscalation:triage-detail:shell.Run":                 {"{id}"},
	"code_park.go:blockerRetire:blocker-retire:In":                     {"{integrationWorktree}"},
	"code_park.go:blockerRetire:blocker-retire:shell.Run":              {"{id}"},
	"code_snapshot.go:codeSnapshotEffect:code-snapshot:shell.Run":      {"inRecords()", "inRecords(/{epic}-plan.md)", "inRecords({codeProgressPath})", "{snapshotKey}"},
	"design.go:buildDesign:bd update:shell.Run":                        {"sp_depth={depth}", "sp_order={order}", "{id}"},
	"design.go:buildDesign:design-fix-specs:git.Commit":                {"{integrationWorktree}"},
	"design.go:buildDesign:key-abs-apply:In":                           {"{workdir}"},
	"design.go:buildDesign:key-abstractions:git.Commit":                {"{integrationWorktree}"},
	"design_local.go:buildLocalDesign:apply:In":                        {"{workdir}"},
	"design_local.go:buildLocalDesign:apply:shell.Run":                 {"{localSpecPath}"},
	"design_local.go:buildLocalDesign:bd update:In":                    {"{workdir}"},
	"design_local.go:buildLocalDesign:bd update:shell.Run":             {"{localEpicId}"},
	"design_local.go:buildLocalDesign:local-abs-commit:git.Commit":     {"{integrationWorktree}", "{localSpecPath}"},
	"design_local.go:buildLocalDesign:local-spec:git.Commit":           {"{integrationWorktree}", "{localSpecPath}"},
	"design_local.go:buildLocalDesign:sync:In":                         {"{workdir}"},
	"design_local.go:buildLocalDesign:sync:shell.Run":                  {"{localEpicId}", "{localSpecPath}", "{treeRootId}"},
	"entries.go:designEpicRecord:design-status:shell.RunWith":          {"{epicId}"},
	"finish.go:Finish:finish-merge:git.MergeInto":                      {"{repo}", "{branch}", "{base}"},
	"finish.go:Finish:gh pr:In":                                        {"{workdir}"},
	"finish.go:Finish:gh pr:shell.Run":                                 {"{base}", "{branch}"},
	"finish.go:Finish:git push:In":                                     {"{workdir}"},
	"finish.go:Finish:git push:shell.Run":                              {"{branch}"},
	"graphgate_wire.go:gateLedgerDeclared:promo-ledger:In":             {"{workdir}"},
	"graphgate_wire.go:gateLedgerDeclared:promo-ledger:shell.RunWith":  {"{entry}"},
	"ledger_exit.go:keptReconcileDeclared:ledger-kept-size:In":         {"{workdir}"},
	"ledger_exit.go:keptReconcileDeclared:ledger-kept-size:shell.Run":  {"{bead.id}", "{epic}"},
	"park.go:parkLanded:park-landed:In":                                {"{integrationWorktree}"},
	"park.go:parkLanded:park-landed:shell.RunWith":                     {"{id}"},
	"park.go:unparkBeadEffect:unpark:shell.RunWith":                    {"sp:parked:{runTag}"},
	"promo_ledger.go:promoLedgerDeclared:promo-ledger:In":              {"{workdir}"},
	"promo_ledger.go:promoLedgerDeclared:promo-ledger:shell.RunWith":   {"## Review {review}: {disposition}", "{entry}"},
	"promo_ledger.go:promoWithheldDeclared:promo-ledger:In":            {"{workdir}"},
	"promo_ledger.go:promoWithheldDeclared:promo-ledger:shell.RunWith": {"## Review {review}: promotions withheld", "{entry}"},
	"redesign.go:restoreSpecs:restore-specs:In":                        {"{integrationWorktree}"},
	"runmd.go:launchLedgerEffect:progress-launch:shell.RunWith":        {"{epic}", "{invocationId}", "{runTag}", "{slug}"},
	"runmd.go:setCodeBuckets:run-buckets:In":                           {"{workdir}"},
	"successor.go:setPredecessor:run-predecessor:shell.RunWith":        {"{run}"},
	"sweep_repair.go:resetCarriedSweepRepair:sweep-reset:In":           {"{workdir}"},
}

// Check the authored dir, path and argv operands we can see in fork source.
// Explicit spans can still carry literal agent data containing brace tokens.
func TestRuntimeEffectSourceBindings(t *testing.T) {
	guardFiles(t, guardRepoRoot, []string{"go"}, func(rel string, lines []string) {
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return
		}
		for _, finding := range untypedEffectOperands(t, rel, strings.Join(lines, "\n")) {
			t.Error(finding)
		}
	})
}

func untypedEffectOperands(t *testing.T, file, source string) []string {
	t.Helper()
	set := token.NewFileSet()
	tree, err := parser.ParseFile(set, file, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	var findings []string
	ast.PreorderStack(tree, nil, func(node ast.Node, stack []ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		method := effectCallName(call)
		command := ""
		var args []ast.Expr
		switch method {
		case "shell.RunWith":
			command, args = shellCommandName(call), call.Args
		case "shell.Run", "In":
			run := shellInvocation(call)
			if run == nil || (effectCallName(run) != "shell.RunWith" && !inShellEffect(stack)) {
				return true
			}
			command, args = shellCommandName(run), call.Args
		case "With":
			args = call.Args
		case "git.Commit", "git.Merge", "git.MergeInto":
			if len(call.Args) < 3 {
				return true
			}
			command = effectKeyName(call.Args[0])
			if !hasEffectSpan(stack, call, "worktree") {
				args = append(args, call.Args[1])
			}
			if method == "git.Commit" {
				for i, path := range call.Args[3:] {
					if !hasEffectSpan(stack, call, "paths", strconv.Itoa(i)) {
						args = append(args, path)
					}
				}
			} else {
				if !hasEffectSpan(stack, call, "commit") {
					args = append(args, call.Args[2])
				}
				field := "task_ref"
				if method == "git.MergeInto" {
					field = "into"
				}
				if len(call.Args) > 3 && !hasEffectSpan(stack, call, field) {
					args = append(args, call.Args[3])
				}
			}
		}
		owner := ""
		for _, parent := range stack {
			if fn, ok := parent.(*ast.FuncDecl); ok {
				owner = fn.Name.Name
				break
			}
		}
		site := strings.TrimPrefix(file, "go/superauto/") + ":" + owner + ":" + command + ":" + method
		for _, arg := range args {
			value := plainEffectTemplate(arg, 0)
			if value != "" && !slices.Contains(definitionEffectOperands[site], value) {
				findings = append(findings, fmt.Sprintf("%s: %s operand %q needs an explicit template span", set.Position(arg.Pos()), site, value))
			}
		}
		return true
	})
	return findings
}

func effectCallName(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "shell" || id.Name == "git") {
		return id.Name + "." + sel.Sel.Name
	}
	return sel.Sel.Name
}

func effectKeyName(expr ast.Expr) string {
	if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) > 0 {
		return effectString(call.Args[0])
	}
	return ""
}

// Walk only the chain on this effect, so a span on a nearby effect cannot
// excuse its untyped operand.
func hasEffectSpan(stack []ast.Node, effect *ast.CallExpr, path ...string) bool {
	for i := len(stack) - 1; i > 0; i-- {
		sel, ok := stack[i].(*ast.SelectorExpr)
		if !ok || sel.X != effect || sel.Sel.Name != "WithTemplateArg" {
			return false
		}
		call, ok := stack[i-1].(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return false
		}
		if slices.EqualFunc(call.Args[1:], path, func(arg ast.Expr, name string) bool { return effectString(arg) == name }) {
			return true
		}
		effect = call
		i--
	}
	return false
}

func inShellEffect(stack []ast.Node) bool {
	for _, node := range stack {
		if call, ok := node.(*ast.CallExpr); ok && effectCallName(call) == "shell.Effect" {
			return true
		}
	}
	return false
}

func shellInvocation(call *ast.CallExpr) *ast.CallExpr {
	for call != nil {
		switch effectCallName(call) {
		case "shell.Run", "shell.RunWith":
			return call
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return nil
		}
		call, _ = sel.X.(*ast.CallExpr)
	}
	return nil
}

func shellCommandName(call *ast.CallExpr) string {
	if len(call.Args) == 0 {
		return ""
	}
	name := effectString(call.Args[0])
	if len(call.Args) > 3 && effectString(call.Args[1]) == "-c" {
		return effectString(call.Args[3])
	}
	if len(call.Args) > 1 {
		return name + " " + effectString(call.Args[1])
	}
	return name
}

func effectString(expr ast.Expr) string {
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		value, _ := strconv.Unquote(lit.Value)
		return value
	}
	return ""
}

// Follow simple same-file aliases so a raw path assigned before a route
// callback is checked as well. Data from callbacks and other builders is not
// evaluated by this source check.
func plainEffectTemplate(expr ast.Expr, depth int) string {
	if depth > 8 {
		return ""
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		value := effectString(e)
		for _, match := range effectPlaceholder.FindAllStringIndex(value, -1) {
			if match[0] == 0 || value[match[0]-1] != '$' {
				return value
			}
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return plainEffectTemplate(e.X, depth+1) + plainEffectTemplate(e.Y, depth+1)
		}
	case *ast.Ident:
		if e.Obj != nil {
			switch decl := e.Obj.Decl.(type) {
			case *ast.AssignStmt:
				for i, lhs := range decl.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == e.Name && i < len(decl.Rhs) {
						return plainEffectTemplate(decl.Rhs[i], depth+1)
					}
				}
			case *ast.ValueSpec:
				for i, id := range decl.Names {
					if id.Name == e.Name && i < len(decl.Values) {
						return plainEffectTemplate(decl.Values[i], depth+1)
					}
				}
			}
		}
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && len(e.Args) == 1 && (id.Name == "inRecords" || id.Name == "inWorktree") {
			return id.Name + "(" + plainEffectTemplate(e.Args[0], depth+1) + ")"
		}
		if effectCallName(e) == "PathTemplate" && len(e.Args) == 1 {
			return "PathTemplate(" + plainEffectTemplate(e.Args[0], depth+1) + ")"
		}
	}
	return ""
}

func TestRuntimeEffectSourceBindingsPlanted(t *testing.T) {
	source := `package superauto

func promoLedgerDeclared() {
	shell.Effect(key, shell.RunWith("bash", "-c", script, "promo-ledger").In("{workdir}"))
}

func promoLedgerEffect() {
	shell.Effect(key, shell.RunWith("bash", "-c", script, "promo-ledger").In("{workdir}"))
	path := inRecords("{localEpicId}-tree.json")
	edge.With(shell.Effect(key, shell.RunWith("cat", path)))
	edge.With(git.Commit(key, "{integrationWorktree}", message, "{specPath}"))
	edge.With(git.Commit(key, "/wt", message, "{specPath}").
		WithTemplateArg(wf.PathText("{specPath}"), "paths", "0"))
	edge.With(git.Merge(key, "{integrationWorktree}", "{base}", "", true).
		WithTemplateArg(wf.Template("{integrationWorktree}"), "worktree").
		WithTemplateArg(wf.Template("{base}"), "commit"))
	edge.With(shell.Effect(key, shell.RunWith("cat", wf.PathText(path)).InTemplate(wf.Template("{workdir}"))))
}
`
	findings := untypedEffectOperands(t, "go/superauto/promo_ledger.go", source)
	want := []string{`In operand "{workdir}"`, `shell.RunWith operand "inRecords({localEpicId}-tree.json)"`, `git.Commit operand "{integrationWorktree}"`, `git.Commit operand "{specPath}"`}
	if len(findings) != len(want) {
		t.Fatalf("found %d untyped operands, want %d: %v", len(findings), len(want), findings)
	}
	for i, operand := range want {
		if !strings.Contains(findings[i], operand) {
			t.Errorf("finding %q does not name %s", findings[i], operand)
		}
	}
}
