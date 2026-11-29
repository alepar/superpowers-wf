package superauto

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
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
	"code.go:buildTask:external-repair:In":                             {"{integrationWorktree}"},
	"code.go:buildTask:external-repair:shell.RunWith":                  {"{id}=closed"},
	"code.go:buildTask:merge:git.Merge":                                {"{worktree}", "{head}", "task-{id}"},
	"code.go:buildTask:task-worktree-rm:In":                            {"{integrationWorktree}"},
	"code.go:buildTask:task-worktree-rm:shell.RunWith":                 {"{run}/{id}"},
	"code.go:taskLeftovers:task-leftovers:In":                          {"{integrationWorktree}"},
	"code.go:taskLeftovers:task-leftovers:shell.RunWith":               {"task-{id}", "task-{id}-prev-{run}", "{taskBase}"},
	"code.go:taskWorktreeMark:task-worktree-mark:In":                   {"{integrationWorktree}"},
	"code.go:taskWorktreeMark:task-worktree-mark:shell.RunWith":        {"task-{id}", "{run}/{id}", "{taskBase}"},
	"code.go:taskWorktreeSweep:task-sweep:In":                          {"{integrationWorktree}"},
	"code.go:taskWorktreeSweep:task-sweep:shell.RunWith":               {"super-auto/{slug}", "{assets}/super-code/scripts/remove-task-worktree", "{slug}"},
	"run_brief.go:runBriefEffect:run-brief:shell.Run":                  {"inRecords()", "{assets}/super-auto/run-brief.md"},
	"code.go:triageDetail:triage-detail:In":                            {"{integrationWorktree}"},
	"code.go:triageDetail:triage-detail:shell.Run":                     {"{id}"},
	"code.go:triageEscalation:triage-detail:In":                        {"{integrationWorktree}"},
	"code.go:triageEscalation:triage-detail:shell.Run":                 {"{id}"},
	"code_park.go:blockerRetire:blocker-retire:In":                     {"{integrationWorktree}"},
	"code_park.go:blockerRetire:blocker-retire:shell.Run":              {"{id}"},
	"code_snapshot.go:codeSnapshotEffect:code-snapshot:shell.Run":      {"inRecords()", "inRecords(sdd/{epic}-plan/{epic}-plan.md)", "inRecords(sdd/{epic}-plan/worktrees-kept-{invocationId}.txt)", "inRecords({codeProgressPath})", "{snapshotKey}", "{assets}/super-auto/scripts/run-record.mjs"},
	"design.go:buildDesign:bd update:shell.Run":                        {"sp_depth={depth}", "sp_order={order}", "{id}"},
	"design.go:buildDesign:key-abs-apply:In":                           {"{workdir}"},
	"design.go:buildDesign:key-abs-apply:shell.Run":                    {"docs/superpowers/specs/{slug}/{slug}-design.md"},
	"design_local.go:buildLocalDesign:apply:In":                        {"{workdir}"},
	"design_local.go:buildLocalDesign:apply:shell.Run":                 {"{localSpecPath}"},
	"design_local.go:buildLocalDesign:bd update:In":                    {"{workdir}"},
	"design_local.go:buildLocalDesign:bd update:shell.Run":             {"{localEpicId}"},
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
	"redesign.go:restoreSpecs:restore-specs:shell.Run":                 {"docs/superpowers/specs/{slug}/*-design.md"},
	"runmd.go:launchLedgerEffect:progress-launch:shell.RunWith":        {"{epic}", "{invocationId}", "{runTag}", "super-auto/{slug}"},
	"runmd.go:setCodeBuckets:run-buckets:In":                           {"{workdir}"},
	"successor.go:setPredecessor:run-predecessor:shell.RunWith":        {"{run}"},
	"sweep_repair.go:resetCarriedSweepRepair:sweep-reset:In":           {"{workdir}"},
}

// These static commits predate typed spans; the engine binds their entire
// argument list. A partially templated commit never uses this exception.
var legacyCommitOperands = map[string][]string{
	"design_local.go:buildLocalDesign:local-spec:git.Commit": {"{integrationWorktree}", "{localEpicId}: local design", "{localSpecPath}"},
}

// These existing descriptors are declared before the definition is sealed:
// the engine binds their legacy source strings. A runtime authoring site
// with explicit spans is checked without these exceptions.
var legacyAdapterOperands = map[string][]string{
	"code.go:buildTask::bd.Create":                                      {blockerDescription, "blocker: {id}"},
	"code.go:buildTask:blocker-edge:bd.DepAdd":                          {"{blockerId}", "{id}"},
	"code.go:buildTask:blocker-reopen:bd.UpdateStatus":                  {"{blockerId}"},
	"code.go:buildTask:close:bd.Close":                                  {"superseded by {by}", "{id}"},
	"code.go:buildTask:task-worktree:git.WorktreeAddOrRecut":            {"task-{id}", "{taskBase}", "{taskWorktree}"},
	"design.go:buildDesign:bd:bd.Create":                                {"fix-design-{round}: {finding.title}", "sp:{epicId}", "{epicId}", "{finding.description}"},
	"design.go:buildDesign:design-root:bd.Create":                       {"{goal}", "{slug}"},
	"design.go:buildDesign:design:bd.DepAdd":                            {"blocked-by {blocker.id}: consumes {work.consumes}", "{blocker.id}", "{work.id}"},
	"design.go:buildDesign:design:bd.DepAddBatch":                       {"{leaf.id}", "{sweep.id}"},
	"design.go:buildDesign:promotion-size:bd.SetMetadata":               {"{id}", "{size}"},
	"design.go:buildDesign:sp:{epicId}:bd.Create":                       {"sp:{epicId}", "{epicId}", "{work.description}", "{work.title}"},
	"design_local.go:buildLocalDesign:promotion-size:bd.SetMetadata":    {"{id}", "{size}"},
	"design_local.go:buildLocalDesign:sp:{treeRootId}:bd.Create":        {"sp:{treeRootId}", "{localEpicId}", "{work.description}", "{work.title}"},
	"entries.go:newEntryPrelude:worktree:git.WorktreeAdd":               {".worktrees/super-auto/{slug}", "super-auto/{slug}", "{base}"},
	"finish.go:Finish:close-root:bd.Close":                              {"{epic}"},
	"fixloop.go:FixLoop:fix:bd.DepAdd":                                  {"{fix.id}", "{sweep.id}"},
	"fixloop.go:FixLoop:fix:bd.UpdateStatus":                            {"{epicId}"},
	"fixloop.go:FixLoop:sp:{epicId}:bd.Create":                          {"sp:{epicId}", "{epicId}", "{finding.description}\nCovers: {finding.key}"},
	"ledger_exit.go:limitationCloseDeclared:ledger-limitation:bd.Close": {"{bead.id}", "{limitation.reason}"},
	"redesign.go:buildRedesign:bd:bd.Create":                            {"sp:redesign-{loop}-{cycle}", "sp:{epic}", "{work.description}", "{work.parent}", "{work.title}"},
	"redesign.go:buildRedesign:redesign:bd.DepAdd":                      {"blocked-by {blocker.id}: consumes {blocker.title}", "{blocker.id}", "{work.id}"},
	"redesign.go:buildRedesign:redesign:bd.Supersede":                   {"{old.id}", "{replacement.id}"},
	"redesign.go:buildRedesign:redesign:bd.UpdateStatus":                {"{epic}"},
	"superauto.go:buildDefinition:sp:{epicId}:bd.Create":                {"fix-regression-{round}: {finding.title}", "sp:{epicId}", "sweep-{invocationId}: {finding.title}", "{epicId}", "{finding.description}"},
	"superauto.go:buildDefinition:sweep-reopen:bd.UpdateStatus":         {"{epicId}"},
	"superauto.go:buildDefinition:worktree:git.WorktreeAdd":             {".worktrees/super-auto/{slug}", "super-auto/{slug}", "{base}"},
	"design.go:buildDesign:scope-usage:wf.StatusSnapshot":               {"PathTemplate({records}/design-scope-usage-{run}-{checkpoint}.json)"},
	"entries.go:buildSuperCode:status-snapshot:wf.StatusSnapshot":       {"PathTemplate({records}/)"},
	"superauto.go:buildDefinition:status-snapshot:wf.StatusSnapshot":    {"PathTemplate({records}/)"},
}

// Check the authored dir, path and argv operands we can see in fork source.
// Explicit spans can still carry literal agent data containing brace tokens.
func TestRuntimeEffectSourceBindings(t *testing.T) {
	t.Parallel()
	list := exec.Command("go", "list", "-deps", "-export", "-buildvcs=false", "-json", "./...")
	list.Dir = filepath.Join(guardRepoRoot, "go")
	raw, err := list.Output()
	if err != nil {
		t.Fatalf("resolve Go package exports: %v", err)
	}

	// Use the same files and module replacements the Go compiler sees,
	// including the engine export data needed to resolve source expressions.
	type sourcePackage struct {
		Dir, ImportPath, Export string
		GoFiles                 []string
		Module                  *struct {
			Path string
			Main bool
		}
	}
	exports := map[string]string{}
	var packages []sourcePackage
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	for decoder.More() {
		var pkg sourcePackage
		if err := decoder.Decode(&pkg); err != nil {
			t.Fatal(err)
		}
		exports[pkg.ImportPath] = pkg.Export
		// Main alone also matches an engine checkout a go.work puts in the workspace.
		if pkg.Module != nil && pkg.Module.Main && pkg.Module.Path == "github.com/alepar/superpowers-wf/go" {
			packages = append(packages, pkg)
		}
	}
	if len(packages) == 0 {
		t.Fatal("no fork packages found")
	}
	for _, pkg := range packages {
		set := token.NewFileSet()
		var trees []*ast.File
		for _, file := range pkg.GoFiles {
			tree, err := parser.ParseFile(set, filepath.Join(pkg.Dir, file), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			trees = append(trees, tree)
		}
		conf := types.Config{Importer: importer.ForCompiler(set, "gc", func(path string) (io.ReadCloser, error) {
			return os.Open(exports[path])
		})}
		info := effectTypeInfo()
		if _, err := conf.Check(pkg.ImportPath, set, trees, info); err != nil {
			t.Fatal(err)
		}
		source := indexEffectSource(info, trees)
		for _, tree := range trees {
			for _, finding := range untypedOperands(set, tree, source) {
				t.Error(finding)
			}
		}
	}
}

func effectTypeInfo() *types.Info {
	return &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Uses:  map[*ast.Ident]types.Object{},
		Defs:  map[*ast.Ident]types.Object{},
	}
}

type effectSourceIndex struct {
	info       *types.Info
	helpers    map[types.Object]*ast.FuncDecl
	args       map[types.Object]ast.Expr
	reassigned map[types.Object]bool
}

// Index simple string-producing helpers across the package. Do not interpret
// arbitrary Go or try to expand text supplied by the running workflow.
func indexEffectSource(info *types.Info, trees []*ast.File) effectSourceIndex {
	source := effectSourceIndex{info: info, helpers: map[types.Object]*ast.FuncDecl{}, reassigned: map[types.Object]bool{}}
	for _, tree := range trees {
		ast.Inspect(tree, func(node ast.Node) bool {
			var assigned []ast.Expr
			switch n := node.(type) {
			case *ast.AssignStmt:
				assigned = n.Lhs
			case *ast.RangeStmt:
				if n.Tok == token.ASSIGN {
					assigned = []ast.Expr{n.Key, n.Value}
				}
			case *ast.IncDecStmt:
				assigned = []ast.Expr{n.X}
			}
			for _, lhs := range assigned {
				// Defs is used for declarations, Uses for writes to
				// an already-declared variable (including parameters).
				if id, ok := lhs.(*ast.Ident); ok {
					if variable, ok := info.Uses[id].(*types.Var); ok {
						source.reassigned[variable] = true
					}
				}
			}
			return true
		})
		for _, item := range tree.Decls {
			fn, ok := item.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil || len(fn.Body.List) != 1 {
				continue
			}
			if ret, ok := fn.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
				source.helpers[info.Defs[fn.Name]] = fn
			}
		}
	}
	return source
}

// helperResult substitutes caller arguments for the helper's named parameters.
// Clone the caller scope so nested helpers can still see their own arguments.
func (s effectSourceIndex) helperResult(call *ast.CallExpr) (effectSourceIndex, ast.Expr) {
	id, ok := call.Fun.(*ast.Ident)
	if !ok || s.info == nil {
		return s, nil
	}
	fn := s.helpers[s.info.Uses[id]]
	if fn == nil {
		return s, nil
	}
	args := make(map[types.Object]ast.Expr, len(s.args)+len(call.Args))
	maps.Copy(args, s.args)
	i := 0
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			if _, variadic := field.Type.(*ast.Ellipsis); variadic && !call.Ellipsis.IsValid() {
				args[s.info.Defs[name]] = &ast.CompositeLit{Elts: call.Args[i:]}
			} else if i < len(call.Args) {
				args[s.info.Defs[name]] = call.Args[i]
			}
			i++
		}
	}
	s.args = args
	return s, fn.Body.List[0].(*ast.ReturnStmt).Results[0]
}

func (s effectSourceIndex) initializer(id *ast.Ident) ast.Expr {
	if s.info != nil {
		if arg := s.args[s.info.Uses[id]]; arg != nil {
			return arg
		}
	}
	if id.Obj != nil {
		switch decl := id.Obj.Decl.(type) {
		case *ast.AssignStmt:
			for i, lhs := range decl.Lhs {
				if ident, ok := lhs.(*ast.Ident); ok && ident.Name == id.Name && i < len(decl.Rhs) {
					return decl.Rhs[i]
				}
			}
		case *ast.ValueSpec:
			for i, name := range decl.Names {
				if name.Name == id.Name && i < len(decl.Values) {
					return decl.Values[i]
				}
			}
		}
	}
	return nil
}

// A reassigned source operand has no single initializer the guard can audit.
func reassignedOperand(s effectSourceIndex, expr ast.Expr, depth int) *ast.Ident {
	if s.info == nil || expr == nil || depth > 8 {
		return nil
	}
	next := func(e ast.Expr) *ast.Ident { return reassignedOperand(s, e, depth+1) }
	switch e := expr.(type) {
	case *ast.Ident:
		if s.reassigned[s.info.Uses[e]] {
			return e
		}
		return next(s.initializer(e))
	case *ast.ParenExpr:
		return next(e.X)
	case *ast.BinaryExpr:
		if id := next(e.X); id != nil {
			return id
		}
		return next(e.Y)
	case *ast.CallExpr:
		scope, value := s.helperResult(e)
		return reassignedOperand(scope, value, depth+1)
	case *ast.CompositeLit:
		for _, item := range e.Elts {
			if id := next(item); id != nil {
				return id
			}
		}
	case *ast.KeyValueExpr:
		return next(e.Value)
	}
	return nil
}

// spreadPaths resolves an authored path slice without treating the whole
// slice as one operand. An opaque spread cannot prove its path indices.
func spreadPaths(s effectSourceIndex, expr ast.Expr, depth int) (effectSourceIndex, []ast.Expr, bool) {
	if depth > 8 {
		return s, nil, false
	}
	switch e := expr.(type) {
	case *ast.CompositeLit:
		for _, elt := range e.Elts {
			if _, keyed := elt.(*ast.KeyValueExpr); keyed {
				return s, nil, false
			}
		}
		return s, e.Elts, true
	case *ast.Ident:
		return spreadPaths(s, s.initializer(e), depth+1)
	case *ast.CallExpr:
		next, result := s.helperResult(e)
		return spreadPaths(next, result, depth+1)
	case *ast.ParenExpr:
		return spreadPaths(s, e.X, depth+1)
	default:
		return s, nil, false
	}
}

// The adapters build descriptors from these public operands. Reject new
// effect constructors until their arguments have a checked descriptor path.
var adapterEffectFields = map[string][]string{
	"bd.Create":              {"issue"},
	"bd.UpdateStatus":        {"id", "status"},
	"bd.SetMetadata":         {"id", "fields"},
	"bd.DepAdd":              {"dependent", "blocker", "reason"},
	"bd.DepAddBatch":         {"dependent", "blockers"},
	"bd.Close":               {"id", "reason"},
	"bd.Supersede":           {"old", "new"},
	"git.WorktreeAdd":        {"path", "branch", "base"},
	"git.WorktreeAddOrRecut": {"path", "branch", "base"},
	"git.WorktreeRemove":     {"path"},
	"gh.IssueCreate":         {"repo", "title", "body"},
	"wf.StatusSnapshot":      {"path", "predecessors"},
}

func externalEffectType(info *types.Info, expr ast.Expr) bool {
	if info == nil || info.TypeOf(expr) == nil {
		return false
	}
	return types.TypeString(info.TypeOf(expr), (*types.Package).Path) ==
		"github.com/alepar/super-workflow/docs/proposals/go-api/wf.ExternalEffect"
}

func effectConstructor(source effectSourceIndex, call *ast.CallExpr) bool {
	if !externalEffectType(source.info, call) {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	fn, ok := source.info.Uses[sel.Sel].(*types.Func)
	return ok && strings.HasPrefix(fn.Pkg().Path(), "github.com/alepar/super-workflow/docs/proposals/go-api/") &&
		fn.Signature().Recv() == nil
}

// visitEffectLeaves follows authored structs, slices and maps to their
// descriptor path. A runtime parameter is visited as data, not rewritten.
func visitEffectLeaves(s effectSourceIndex, expr ast.Expr, path []string, depth int, visit func(effectSourceIndex, ast.Expr, []string)) {
	if depth > 8 || expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if initial := s.initializer(e); initial != nil {
			visitEffectLeaves(s, initial, path, depth+1, visit)
			return
		}
	case *ast.CallExpr:
		if next, result := s.helperResult(e); result != nil {
			visitEffectLeaves(next, result, path, depth+1, visit)
			return
		}
	case *ast.CompositeLit:
		index := 0
		for _, elt := range e.Elts {
			name := strconv.Itoa(index)
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				name = effectString(kv.Key)
				if id, ok := kv.Key.(*ast.Ident); ok {
					name = id.Name
				}
				if key, ok := kv.Key.(*ast.BasicLit); ok && key.Kind == token.INT {
					name = key.Value
				}
				elt = kv.Value
			}
			visitEffectLeaves(s, elt, append(slices.Clone(path), name), depth+1, visit)
			index++
		}
		return
	}
	visit(s, expr, path)
}

func untypedEffectOperands(t *testing.T, file, source string) []string {
	t.Helper()
	set := token.NewFileSet()
	tree, err := parser.ParseFile(set, file, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	return untypedOperands(set, tree, effectSourceIndex{})
}

func untypedOperands(set *token.FileSet, tree *ast.File, source effectSourceIndex) []string {
	file := set.Position(tree.Pos()).Filename
	if filepath.Base(filepath.Dir(file)) == "superauto" {
		file = filepath.Base(file)
	}
	var findings []string
	ast.PreorderStack(tree, nil, func(node ast.Node, stack []ast.Node) bool {
		if lit, ok := node.(*ast.CompositeLit); ok && externalEffectType(source.info, lit) {
			findings = append(findings, fmt.Sprintf("%s: use a checked adapter constructor for external effects", set.Position(lit.Pos())))
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		method := effectCallName(call)
		command := ""
		var args []ast.Expr
		var spread effectSourceIndex
		var spreadArgs []ast.Expr
		var descriptorFields []string
		legacyCommit := false
		switch method {
		case "shell.RunWith":
			command, args = shellCommandName(call), call.Args
		case "shell.Run", "In":
			run := shellInvocation(call)
			if run == nil || (effectCallName(run) != "shell.RunWith" && !inShellEffect(stack)) {
				return true
			}
			command, args = shellCommandName(run), call.Args
		case "git.Commit", "git.CommitGlob", "git.Merge", "git.MergeInto":
			if len(call.Args) < 3 {
				return true
			}
			command = effectKeyName(call.Args[0])
			if !hasEffectSpan(stack, call, "worktree") {
				args = append(args, call.Args[1])
			}
			if method == "git.Commit" || method == "git.CommitGlob" {
				pathsField := "paths"
				if method == "git.CommitGlob" {
					pathsField = "globs"
				}
				key, keyCall := call.Args[0].(*ast.CallExpr)
				legacyCommit = keyCall && effectCallName(key) == "KeyOf" && !hasEffectSpan(stack, call)
				if !hasEffectSpan(stack, call, "message") {
					args = append(args, call.Args[2])
				}
				paths := call.Args[3:]
				if call.Ellipsis.IsValid() {
					if id := reassignedOperand(source, paths[0], 0); id != nil {
						findings = append(findings, fmt.Sprintf("%s: effect operand %q is reassigned; use a single-assignment value", set.Position(id.Pos()), id.Name))
						return true
					}
					var ok bool
					spread, paths, ok = spreadPaths(source, paths[0], 0)
					if !ok {
						findings = append(findings, fmt.Sprintf("%s: git.Commit path spread is not auditable; use explicit operands or an authored path slice", set.Position(call.Args[3].Pos())))
					}
				}
				for i, path := range paths {
					if !hasEffectSpan(stack, call, pathsField, strconv.Itoa(i)) {
						if call.Ellipsis.IsValid() {
							spreadArgs = append(spreadArgs, path)
						} else {
							args = append(args, path)
						}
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
		case "shell.Effect", "wf.Outside":
			// The invocation or nested constructor is checked at its source.
		default:
			descriptorFields = adapterEffectFields[method]
			if len(descriptorFields) != 0 {
				command = effectKeyName(call.Args[0])
			} else if effectConstructor(source, call) {
				findings = append(findings, fmt.Sprintf("%s: external effect constructor %s has no operand check", set.Position(call.Pos()), method))
			}
		}
		owner := ""
		for _, parent := range stack {
			if fn, ok := parent.(*ast.FuncDecl); ok {
				owner = fn.Name.Name
				break
			}
		}
		site := file + ":" + owner + ":" + command + ":" + method
		check := func(source effectSourceIndex, args []ast.Expr) {
			for _, arg := range args {
				if id := reassignedOperand(source, arg, 0); id != nil {
					findings = append(findings, fmt.Sprintf("%s: effect operand %q is reassigned; use a single-assignment value", set.Position(id.Pos()), id.Name))
					continue
				}
				value := plainEffectTemplate(source, arg, 0)
				if value != "" && !slices.Contains(definitionEffectOperands[site], value) &&
					!(len(descriptorFields) != 0 && !hasEffectSpan(stack, call) && slices.Contains(legacyAdapterOperands[site], value)) &&
					!(legacyCommit && slices.Contains(legacyCommitOperands[site], value)) {
					findings = append(findings, fmt.Sprintf("%s: %s operand %q needs an explicit template span", set.Position(arg.Pos()), site, value))
				}
			}
		}
		check(source, args)
		check(spread, spreadArgs)
		for i, field := range descriptorFields {
			if i+1 >= len(call.Args) {
				break
			}
			arg := call.Args[i+1]
			if id := reassignedOperand(source, arg, 0); id != nil {
				findings = append(findings, fmt.Sprintf("%s: effect operand %q is reassigned; use a single-assignment value", set.Position(id.Pos()), id.Name))
				continue
			}
			visitEffectLeaves(source, arg, []string{field}, 0, func(s effectSourceIndex, expr ast.Expr, path []string) {
				if !hasEffectSpan(stack, call, path...) {
					check(s, []ast.Expr{expr})
				}
			})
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
	if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "shell" || id.Name == "git" || id.Name == "bd" || id.Name == "gh" ||
		id.Name == "wf" && (sel.Sel.Name == "Outside" || sel.Sel.Name == "StatusSnapshot")) {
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
		if len(path) == 0 || slices.EqualFunc(call.Args[1:], path, func(arg ast.Expr, name string) bool { return effectString(arg) == name }) {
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

// Follow simple aliases, package constants and single-return helpers.
// Data supplied by running callbacks is outside the source check.
func plainEffectTemplate(source effectSourceIndex, expr ast.Expr, depth int) string {
	if depth > 8 {
		return ""
	}
	if source.info != nil {
		if c := source.info.Types[expr].Value; c != nil && c.Kind() == constant.String {
			return authoredPlaceholderOperand(constant.StringVal(c))
		}
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		return authoredPlaceholderOperand(effectString(e))
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return plainEffectTemplate(source, e.X, depth+1) + plainEffectTemplate(source, e.Y, depth+1)
		}
	case *ast.Ident:
		return plainEffectTemplate(source, source.initializer(e), depth+1)
	case *ast.ParenExpr:
		return plainEffectTemplate(source, e.X, depth+1)
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && len(e.Args) == 1 && (id.Name == "inRecords" || id.Name == "inWorktree") {
			return id.Name + "(" + plainEffectTemplate(source, e.Args[0], depth+1) + ")"
		}
		if effectCallName(e) == "PathTemplate" && len(e.Args) == 1 {
			return "PathTemplate(" + plainEffectTemplate(source, e.Args[0], depth+1) + ")"
		}
		next, result := source.helperResult(e)
		if result != nil {
			return plainEffectTemplate(next, result, depth+1)
		}
	}
	return ""
}

func authoredPlaceholderOperand(value string) string {
	for _, match := range effectPlaceholder.FindAllStringIndex(value, -1) {
		if match[0] == 0 || value[match[0]-1] != '$' {
			return value
		}
	}
	return ""
}

func TestRuntimeEffectSourceBindingsPlanted(t *testing.T) {
	t.Parallel()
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

func TestRuntimeEffectSourceBindingsCrossFileOperands(t *testing.T) {
	t.Parallel()
	set := token.NewFileSet()
	files := []struct{ name, content string }{
		{"operands.go", `package superauto
const prefix = "docs/specs/"
const specDir = prefix + "{slug}"
func message() string { return "{slug}: amend" }
func pathList(a, b string) []string { return []string{a, b} }
type effect struct{}
func (effect) WithTemplateArg(string, ...string) effect { return effect{} }
var git struct{ Commit func(string, string, string, ...string) effect }
func key(string) string { return "" }
type issue struct { Title string }
func issueWithTitle(title string) issue { return issue{Title:title} }
var bd struct{ Create func(string, issue) effect }
`},
		{"edges.go", `package superauto
func declare() {
	git.Commit(key("outer"), "{workdir}", message(), specDir)
	git.Commit(key("safe"), "/wt", "fix", specDir).WithTemplateArg(specDir, "paths", "0")
	paths := pathList("docs/safe", specDir)
	git.Commit(key("spread"), "/wt", "{slug}: fix", paths...).WithTemplateArg("{slug}: fix", "message")
	git.Commit(key("safe-spread"), "/wt", "fix", paths...).WithTemplateArg(specDir, "paths", "1")
	bd.Create(key("issue"), issueWithTitle(specDir))
	altered := "docs/design.md"
	altered = specDir
	git.Commit(key("reassigned-path"), "/wt", "fix", altered)
}
func opaque(paths []string) {
	git.Commit(key("opaque"), "/wt", "fix", paths...)
}
`},
	}
	var trees []*ast.File
	for _, f := range files {
		tree, err := parser.ParseFile(set, f.name, f.content, 0)
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, tree)
	}
	info := effectTypeInfo()
	conf := types.Config{}
	if _, err := conf.Check("example", set, trees, info); err != nil {
		t.Fatal(err)
	}
	findings := untypedOperands(set, trees[1], indexEffectSource(info, trees))
	want := []string{
		`operand "{workdir}"`, `operand "{slug}: amend"`, `operand "docs/specs/{slug}"`,
		`operand "docs/specs/{slug}"`, `bd.Create operand "docs/specs/{slug}"`, `effect operand "altered" is reassigned`, `git.Commit path spread is not auditable`,
	}
	if len(findings) != len(want) {
		t.Fatalf("findings %v, want %v", findings, want)
	}
	for i, operand := range want {
		if !strings.Contains(findings[i], operand) {
			t.Errorf("finding %q does not name %s", findings[i], operand)
		}
	}
}
