package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestClusterPRJudgedFindings(t *testing.T) {
	t.Parallel()

	rp := func(s string) form.Of[form.RepoPath] {
		return form.MustParse[form.RepoPath](s)
	}
	rf := func(id, claim, loc string, paths ...string) RoastFinding {
		var ps []form.Of[form.RepoPath]
		for _, p := range paths {
			ps = append(ps, rp(p))
		}
		return RoastFinding{
			ID: id,
			RoastScoutFinding: RoastScoutFinding{
				Claim:    claim,
				Location: loc,
				Paths:    ps,
				Evidence: "ev",
			},
		}
	}

	var judged []RoastFinding
	// 1. Two findings sharing solo/two.go (< 3 threshold) -> NOT clustered; fork straight off RoastJudgeExplore.
	judged = append(judged,
		rf("F1", "two bug 1", "solo/two.go:10", "solo/two.go"),
		rf("F2", "two bug 2", "solo/two.go:42", "solo/two.go"),
	)
	// 2. Three findings sharing core/a.go (>= 3 threshold) -> same-file cluster-1.
	judged = append(judged,
		rf("F3", "core bug 1", "core/a.go:10", "core/a.go"),
		rf("F4", "core bug 2", "core/a.go:20", "core/a.go", "core/helper.go"),
		rf("F5", "core bug 3", "core/a.go:30", "core/a.go"),
	)
	// 3. Same-package sub-threshold buckets in pkg/ (2 on pkg/b.go + 1 on pkg/c.go = 3 findings, 2 files <= 4) -> package cluster-2.
	judged = append(judged,
		rf("F6", "pkg bug 1", "pkg/b.go:5", "pkg/b.go"),
		rf("F7", "pkg bug 2", "pkg/b.go:12", "pkg/b.go"),
		rf("F8", "pkg bug 3", "pkg/c.go:9", "pkg/c.go"),
	)
	// 4. Two same-package singletons in pair/ (< 3 combined) -> NOT merged into a package cluster.
	judged = append(judged,
		rf("F9", "pair bug 1", "pair/x.go:5", "pair/x.go"),
		rf("F10", "pair bug 2", "pair/y.go:9", "pair/y.go"),
	)
	// 5. Five singletons in wide/ (> 4 distinct files) -> NOT merged into a package cluster.
	for i := 1; i <= 5; i++ {
		p := fmt.Sprintf("wide/f%d.go", i)
		judged = append(judged, rf(fmt.Sprintf("F%d", 10+i), fmt.Sprintf("wide bug %d", i), p+":1", p))
	}
	// 6. Eight findings on hot/hub.go -> chunked at maxJudgeClusterSize (6 in cluster-3 + 2 remainder singletons).
	for i := 1; i <= 8; i++ {
		judged = append(judged, rf(fmt.Sprintf("F%d", 15+i), fmt.Sprintf("hub bug %d", i), fmt.Sprintf("hot/hub.go:%d", i*10), "hot/hub.go"))
	}
	// 7. Nine findings on big/big.go -> chunked at maxJudgeClusterSize (6 in cluster-4 + 3 in cluster-5).
	for i := 1; i <= 9; i++ {
		judged = append(judged, rf(fmt.Sprintf("F%d", 23+i), fmt.Sprintf("big bug %d", i), fmt.Sprintf("big/big.go:%d", i*10), "big/big.go"))
	}
	// 8. Pathless finding -> singleton.
	judged = append(judged, rf("F33", "general issue", "README"))

	groups := clusterPRJudgedFindings(judged)

	var multi []roastJudgeCluster
	var singleIDs []string
	for _, g := range groups {
		if g.ID != "" {
			multi = append(multi, g)
		} else {
			if len(g.Findings) != 1 {
				t.Errorf("unclustered entry must hold 1 finding, got %+v", g)
			}
			for _, f := range g.Findings {
				singleIDs = append(singleIDs, f.ID)
			}
		}
	}

	if len(multi) != 5 {
		t.Fatalf("multi clusters = %d, want 5 (got %+v)", len(multi), multi)
	}
	// cluster-1: F3, F4, F5 on core/a.go (+ core/helper.go)
	if multi[0].ID != "cluster-1" || multi[0].Label != "core/a.go" || len(multi[0].Findings) != 3 {
		t.Errorf("cluster-1 = %+v", multi[0])
	}
	if !slices.Equal(multi[0].Paths, []string{"core/a.go", "core/helper.go"}) {
		t.Errorf("cluster-1 paths = %v, want [core/a.go core/helper.go]", multi[0].Paths)
	}
	// cluster-2: F6, F7, F8 merged as package pkg (3 findings >= 3, 2 distinct files <= 4)
	if multi[1].ID != "cluster-2" || multi[1].Label != "pkg" || len(multi[1].Findings) != 3 {
		t.Errorf("cluster-2 = %+v", multi[1])
	}
	if !slices.Equal(multi[1].Paths, []string{"pkg/b.go", "pkg/c.go"}) {
		t.Errorf("cluster-2 paths = %v, want [pkg/b.go pkg/c.go]", multi[1].Paths)
	}
	// cluster-3: F16..F21 (6 findings on hot/hub.go); F22..F23 (2 findings < 3) become singletons!
	if multi[2].ID != "cluster-3" || multi[2].Label != "hot/hub.go" || len(multi[2].Findings) != 6 {
		t.Errorf("cluster-3 = %+v", multi[2])
	}
	// cluster-4 & cluster-5: F24..F29 (6) and F30..F32 (3) on big/big.go
	if multi[3].ID != "cluster-4" || multi[3].Label != "big/big.go" || len(multi[3].Findings) != 6 {
		t.Errorf("cluster-4 = %+v", multi[3])
	}
	if multi[4].ID != "cluster-5" || multi[4].Label != "big/big.go" || len(multi[4].Findings) != 3 {
		t.Errorf("cluster-5 = %+v", multi[4])
	}

	// Singletons: F1, F2 (2-finding file) + F9, F10 (2-finding package) + F11..F15 (wide/* > 4 files) + F22, F23 (2-finding remainder) + F33 (pathless)
	wantSingles := []string{"F1", "F2", "F9", "F10", "F11", "F12", "F13", "F14", "F15", "F22", "F23", "F33"}
	if !slices.Equal(singleIDs, wantSingles) {
		t.Errorf("singleton IDs = %v, want %v", singleIDs, wantSingles)
	}
	if got := countUnclusteredPRFindings(judged); got != len(wantSingles) {
		t.Errorf("countUnclusteredPRFindings = %d, want %d", got, len(wantSingles))
	}
}

func TestNoMCPAuditAndForkFromToolSignatureParity(t *testing.T) {
	t.Parallel()

	wantNoMCP := map[string]bool{
		// 20 pure-code, oracle, and roast states: NoMCP enabled.
		"DesignTrim":            true,
		"DesignStepBack":        true,
		"SpecOracle":            true,
		"SpecOracleAdjudicate":  true,
		"SpecExplore":           true,
		"TaskWorker":            true,
		"TaskRecover":           true,
		"RebaseFix":             true,
		"StepBack":              true,
		"DeclineJudgeRun":       true,
		"TestDiffAudit":         true,
		"VerifyRecover":         true,
		"RoastExplore":          true,
		"RoastScoutRun":         true,
		"RoastScoutRunOther":    true,
		"RoastDedupe":           true,
		"RoastJudgeExplore":     true,
		"RoastJudgeFileExplore": true,
		"RoastSeatJudge":        true,
		"RoastIdentityJudge":    true,
		// 7 design, research, and UX critique states: MCP retained.
		"ResearchTriage":        false,
		"ResearchDocWorker":     false,
		"SpikeWorker":           false,
		"Design":                false,
		"DesignRefine":          false,
		"ProductCritique":       false,
		"ProductCritiqueVerify": false,
	}

	seenAcrossDefs := map[string]bool{}
	for _, reg := range Registrations() {
		if errs := reg.Def.Lint(); len(errs) > 0 {
			t.Fatalf("%s Lint() failed: %v", reg.Def.Name(), errs)
		}
		dispatchByName := map[string][]string{}
		forkPairs := map[string]string{}
		var walk func(prefix string, v wf.DefView)
		walk = func(prefix string, v wf.DefView) {
			for _, s := range v.States {
				if s.Kind != "agent" {
					continue
				}
				full := s.Name
				if prefix != "" {
					full = prefix + "/" + s.Name
				}
				seenAcrossDefs[s.Name] = true
				fields := strings.Fields(s.Dispatch)
				hasNoMCP := slices.Contains(fields, "no-mcp")
				want, known := wantNoMCP[s.Name]
				if !known {
					t.Errorf("%s: unexpected agent state %q (dispatch=%q) missing from NoMCP audit table", reg.Def.Name(), full, s.Dispatch)
				} else if hasNoMCP != want {
					t.Errorf("%s: %s no-mcp = %v, want %v (dispatch=%q)", reg.Def.Name(), full, hasNoMCP, want, s.Dispatch)
				}
				dispatchByName[s.Name] = fields
				for _, tok := range fields {
					if parent, ok := strings.CutPrefix(tok, "fork-from="); ok {
						forkPairs[full] = parent
					}
				}
			}
			for _, ch := range v.Children {
				p := ch.Name
				if prefix != "" {
					p = prefix + "/" + ch.Name
				}
				walk(p, ch)
			}
		}
		walk("", wf.Inspect(reg.Def))

		// Every ForkFrom child must share exact no-mcp parity with its upstream parent.
		for childPath, parentName := range forkPairs {
			childName := childPath[strings.LastIndex(childPath, "/")+1:]
			childNoMCP := slices.Contains(dispatchByName[childName], "no-mcp")
			parentNoMCP := slices.Contains(dispatchByName[parentName], "no-mcp")
			if childNoMCP != parentNoMCP {
				t.Errorf("%s: ForkFrom toolSig mismatch: %s (no-mcp=%v) forks from %s (no-mcp=%v)",
					reg.Def.Name(), childPath, childNoMCP, parentName, parentNoMCP)
			}
		}
	}

	for stateName := range wantNoMCP {
		if !seenAcrossDefs[stateName] {
			t.Errorf("audit table lists %q, which was never seen in any Registration", stateName)
		}
	}
}

func TestDeterministicPrebundlersCapsAndSiblingTests(t *testing.T) {
	t.Parallel()

	// Inline Python scripts passed to shell.Observe must contain zero '{' or '}' characters
	// so wf's template/exec lints never treat Python syntax as workflow placeholders.
	for name, script := range map[string]string{
		"roastPrebundlePy":          roastPrebundlePy,
		"clusterFileBundlePy":       clusterFileBundlePy,
		"specExploreBundlePy":       specExploreBundlePy,
		"testDiffAuditPy":           testDiffAuditPy,
		"deterministicAuditPy":      deterministicAuditPy,
		"specOracleFreezePy":        specOracleFreezePy,
		"specOracleEvalPy":          specOracleEvalPy,
		"fixReproVerifyPy":          fixReproVerifyPy,
		"critiqueSingleReplayPy":    critiqueSingleReplayPy,
		"linkWorktreeNodeModulesPy": linkWorktreeNodeModulesPy,
	} {
		if strings.ContainsAny(script, "{}") {
			t.Fatalf("%s contains '{' or '}' brace character", name)
		}
	}

	repo := preflightReadyRepo(t, "main")
	mustWrite := func(rel, content string) {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Commit sibling test on base branch so it is NOT in base..head diff, proving sibling test discovery!
	mustWrite("pkg/calc.go", "package pkg\n\nfunc Add(a, b int) int { return a + b }\n")
	mustWrite("pkg/calc_test.go", "package pkg\n\nimport \"testing\"\nfunc TestAdd(t *testing.T) {}\n")
	mustWrite("docs/spec.md", "# Calc Spec\nMust add and multiply.\n")
	testGitCmd(t, repo, "add", ".")
	testGitCmd(t, repo, "commit", "-q", "-m", "base with sibling test")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	// Modify calc.go, add lockfile go.sum (must be skipped), and add an oversized 110 KB file to test truncation.
	mustWrite("pkg/calc.go", "package pkg\n\nfunc Add(a, b int) int { return a + b }\nfunc Mul(a, b int) int { return a * b }\n")
	mustWrite("go.sum", "example.com/mod v1.0.0 h1:deadbeef=\n")
	var big strings.Builder
	big.WriteString("package pkg\n")
	for i := range 2600 {
		fmt.Fprintf(&big, "// line %04d padding text to exceed eighty kilobytes production budget cleanly\n", i)
	}
	mustWrite("pkg/huge.go", big.String())
	testGitCmd(t, repo, "add", ".")
	testGitCmd(t, repo, "commit", "-q", "-m", "feature changes")
	headSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	reqJSON := buildRoastPrebundleReqJSON(roastPrebundleReq{
		Mode:           ModePR,
		Workdir:        repo,
		ReviewBase:     baseSHA,
		CapturedHead:   headSHA,
		SpecPath:       "docs/spec.md",
		DeltaMode:      true,
		ReviewExcludes: ReviewExcludes,
	})
	cmd := exec.Command("python3", "-c", roastPrebundlePy, "roast-prebundle")
	cmd.Stdin = strings.NewReader(reqJSON)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("run roastPrebundlePy: %v", err)
	}
	raw := decodeRoastPrebundle(shell.Result{Exit: 0, Stdout: stdout.String()}, nil)
	if raw.Bundle == "" {
		t.Fatal("expected non-empty PR prebundle")
	}
	if len(raw.Bundle) > 125*1024 {
		t.Errorf("prebundle exceeded 120 KB cap: %d bytes", len(raw.Bundle))
	}
	for _, want := range []string{
		"=== git diff --stat",
		"=== git diff (",
		"=== docs/spec.md ===",
		"=== pkg/calc.go ===",
		"=== pkg/calc_test.go ===",
		"     1\tpackage pkg",
	} {
		if !strings.Contains(raw.Bundle, want) {
			t.Errorf("prebundle missing %q", want)
		}
	}
	if strings.Contains(raw.Bundle, "=== go.sum ===") {
		t.Error("prebundle must exclude lockfile go.sum")
	}
	if !raw.Truncated || !strings.Contains(raw.OmittedFiles, "pkg/huge.go") {
		t.Errorf("expected Truncated=true and pkg/huge.go in OmittedFiles, got truncated=%v omitted=%q", raw.Truncated, raw.OmittedFiles)
	}
	// JudgeBundle must contain diff --stat and spec.md, NEVER .go source files, and stay <= 45 KB.
	if len(raw.JudgeBundle) == 0 || len(raw.JudgeBundle) > 45*1024 {
		t.Errorf("unexpected JudgeBundle size %d", len(raw.JudgeBundle))
	}
	if !strings.Contains(raw.JudgeBundle, "=== docs/spec.md ===") || strings.Contains(raw.JudgeBundle, "=== pkg/calc.go ===") {
		t.Errorf("JudgeBundle should include spec.md and exclude production .go source:\n%s", raw.JudgeBundle)
	}

	// Verify clusterFileBundlePy loads cited file + sibling _test.go with 1-based line numbers.
	cReq := buildClusterPrepReqJSON(roastClusterPrepReq{
		Workdir:      repo,
		CapturedHead: headSHA,
		Paths:        []string{"pkg/calc.go"},
	})
	cCmd := exec.Command("python3", "-c", clusterFileBundlePy, "bundle-judge-cluster")
	cCmd.Stdin = strings.NewReader(cReq)
	var cOut bytes.Buffer
	cCmd.Stdout = &cOut
	if err := cCmd.Run(); err != nil {
		t.Fatalf("run clusterFileBundlePy: %v", err)
	}
	cParsed := decodeClusterFileBundle(RoastJudgeClusterInput{
		ClusterID:   "cluster-1",
		Label:       "pkg/calc.go",
		Paths:       []string{"pkg/calc.go"},
		JudgeBundle: raw.JudgeBundle,
		JudgeFiles:  raw.JudgeFiles,
	}, shell.Result{Exit: 0, Stdout: cOut.String()}, nil)
	for _, want := range []string{"=== git diff --stat", "=== docs/spec.md ===", "=== pkg/calc.go ===", "=== pkg/calc_test.go ===", "     1\tpackage pkg"} {
		if !strings.Contains(cParsed.FileBundle, want) {
			t.Errorf("cluster FileBundle missing %q:\n%s", want, cParsed.FileBundle)
		}
	}
}

func TestClusteredPRJudgePanelsEndToEnd(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "docs/spec.md"), []byte("# Calc Spec\nDiv must handle b == 0 and overflow.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg/calc.go"), []byte("package pkg\nfunc Div(a, b int) int { return a / b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg/calc_test.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cmd/main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", ".")
	testGitCmd(t, repo, "commit", "-q", "-m", "add spec, calc, and main")
	headSHA := testGitCmd(t, repo, "rev-parse", "HEAD")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD~1")

	priorID := RoastID("pkg/calc.go:2", "division by zero in Div")
	priorLedger := []RoastLedgerEntry{{
		ID:       priorID,
		Anchor:   "pkg/calc.go:2",
		Keys:     []string{"pkg/calc.go"},
		Claim:    "division by zero in Div",
		Severity: string(SeverityBlocking),
		Status:   "open",
		Round:    1,
	}}

	type (
		RunRoast struct{}
		Done     struct{}
	)
	d := wf.New("clustered-judge-e2e")
	d.Param("slug")
	d.Param("repo")
	sub := wf.NewSub[RunRoast](d, Roast(), func(wf.Ctx) RoastInput {
		return RoastInput{
			SinglePass:  true,
			Mode:        ModePR,
			SpecPath:    "docs/spec.md",
			Base:        baseSHA,
			Head:        headSHA,
			Target:      baseSHA + ".." + headSHA,
			Iteration:   2,
			PriorLedger: priorLedger,
			Cap:         10,
			Options:     Options{Autonomous: true, Scouts: ScoutsSame},
		}
	})
	done := wf.NewTerminal[Done](d, wf.Success)
	sub.Exits(
		wf.OnExit[RoastConverged](sub.To(done, "converged")),
		wf.OnExit[RoastNotConverged](sub.To(done, "not-converged")),
		wf.OnExit[RoastCapped](sub.To(done, "capped")),
		wf.OnExit[RoastDegraded](sub.To(done, "degraded")),
	)

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(d, map[string]string{"slug": "cluster-demo", "repo": "."}, Options{Autonomous: true, Scouts: ScoutsSame})
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	var (
		sawFileExplore    bool
		fileExploreFork   string
		fileExploreBundle string
		sawJudgeExplore   bool
		sawClusteredSeat  int
		sawSingletonSeat  int
		refuteModelTier   wf.Tier
		sawClusteredIdent bool
		scoutSent         bool
		ended             bool
	)
	for range 200 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				ended = true
				break
			}
			if in.Kind != wf.InstructionAgent {
				continue
			}
			switch {
			case strings.HasSuffix(in.State, "RoastJudgeFileExplore"):
				sawFileExplore = true
				fileExploreFork = in.Dispatch.ForkFrom
				fileExploreBundle = in.Inputs["FILE_BUNDLE"]
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["pkg/calc.go"]}`)}); err != nil {
					t.Fatalf("submit RoastJudgeFileExplore: %v", err)
				}
			case strings.HasSuffix(in.State, "RoastJudgeExplore"):
				sawJudgeExplore = true
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
					t.Fatalf("submit RoastJudgeExplore: %v", err)
				}
			case strings.HasSuffix(in.State, "Explore"):
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
					t.Fatalf("submit explore: %v", err)
				}
			case strings.HasSuffix(in.State, "RoastScoutRun"):
				var out json.RawMessage
				if !scoutSent {
					scoutSent = true
					// 3 findings on pkg/calc.go (>= 3 cluster threshold -> cluster-1) +
					// 2 findings on cmd/main.go (< 3 cluster threshold -> unclustered singletons off RoastJudgeExplore).
					out = json.RawMessage(`{"findings":[
						{"claim":"division by zero in Div","location":"pkg/calc.go:2","paths":["pkg/calc.go"],"category":"correctness","external":false,"evidence":"b==0 panics","kind":"ISSUE"},
						{"claim":"integer overflow in Div","location":"pkg/calc.go:2","paths":["pkg/calc.go"],"category":"correctness","external":false,"evidence":"MinInt/-1 overflows","kind":"ISSUE"},
						{"claim":"missing negative remainder handling in Div","location":"pkg/calc.go:2","paths":["pkg/calc.go"],"category":"correctness","external":false,"evidence":"truncates toward zero","kind":"ISSUE"},
						{"claim":"missing exit status in main","location":"cmd/main.go:2","paths":["cmd/main.go"],"category":"correctness","external":false,"evidence":"ignores errors","kind":"ISSUE"},
						{"claim":"missing signal handling in main","location":"cmd/main.go:2","paths":["cmd/main.go"],"category":"correctness","external":false,"evidence":"drops sigterm","kind":"ISSUE"}
					]}`)
				} else {
					out = json.RawMessage(`{"findings":[]}`)
				}
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit scout: %v", err)
				}
			case strings.HasSuffix(in.State, "RoastDedupe"):
				var pool []struct {
					ID    int    `json:"id"`
					Claim string `json:"claim"`
				}
				_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
				var groups []map[string]any
				for i, p := range pool {
					g := map[string]any{"ids": []int{p.ID}, "suggestedSeverity": "Blocking", "rank": i + 1}
					if strings.Contains(p.Claim, "division by zero") {
						g["ledgerId"] = priorID
					}
					groups = append(groups, g)
				}
				out, _ := json.Marshal(map[string]any{"groups": groups})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit dedupe: %v", err)
				}
			case strings.HasSuffix(in.State, "RoastSeatJudge"):
				writeAllocatedVoteMD(t, in)
				if strings.Contains(in.State, "judge-seat-clustered") {
					sawClusteredSeat++
				} else if strings.Contains(in.State, "judge-seat-pr") {
					sawSingletonSeat++
				}
				var seat RoastSeat
				_ = json.Unmarshal([]byte(in.Inputs["FINDING_JSON"]), &seat)
				out := json.RawMessage(`{"verdict":"CONFIRM","severity":"Should-fix","evidence":"verified"}`)
				if seat.Finding.ID == "F1" {
					// Trigger 3-judge refute + identity inside judge-cluster!
					switch seat.Name {
					case "ground":
						out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"ground confirms"}`)
					case "reproduce":
						out = json.RawMessage(`{"verdict":"REJECT","severity":"FYI","evidence":"reproduce disagrees"}`)
					case "refute":
						refuteModelTier = in.Dispatch.Tier
						out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"refute confirms"}`)
					}
				}
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit seat: %v", err)
				}
			case strings.HasSuffix(in.State, "RoastIdentityJudge"):
				if strings.Contains(in.State, "judge-cluster") || strings.Contains(in.Child, "cluster-1") {
					sawClusteredIdent = true
				}
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"sameDefect":"yes"}`)}); err != nil {
					t.Fatalf("submit identity: %v", err)
				}
			default:
				t.Fatalf("unexpected state %s", in.State)
			}
		}
		if ended {
			break
		}
	}
	if !ended {
		t.Fatal("clustered PR roast run did not end")
	}
	if !sawFileExplore {
		t.Fatal("expected RoastJudgeFileExplore to run for 3 findings sharing pkg/calc.go")
	}
	if fileExploreFork != "" {
		t.Errorf("RoastJudgeFileExplore Dispatch.ForkFrom = %q, want empty (fresh 1-turn prewarm without persisted middle-hop fork)", fileExploreFork)
	}
	if !sawJudgeExplore {
		t.Error("expected RoastJudgeExplore to run for the 2 unclustered cmd/main.go findings")
	}
	for _, want := range []string{"=== git diff --stat", "=== docs/spec.md ===", "=== pkg/calc.go ===", "=== pkg/calc_test.go ==="} {
		if !strings.Contains(fileExploreBundle, want) {
			t.Errorf("RoastJudgeFileExplore FILE_BUNDLE missing %q:\n%s", want, fileExploreBundle)
		}
	}
	if sawClusteredSeat != 7 {
		t.Errorf("clustered seat count = %d, want 7 (F1: ground+reproduce+refute, F2: ground+reproduce, F3: ground+reproduce)", sawClusteredSeat)
	}
	if sawSingletonSeat != 4 {
		t.Errorf("singleton seat count = %d, want 4 (2-finding cmd/main.go F4 & F5 fork straight off RoastJudgeExplore)", sawSingletonSeat)
	}
	if refuteModelTier != wf.TierStrong {
		t.Errorf("clustered F1-refute ModelTier = %q, want %q (TierStrong must not be clobbered by cluster NodeSpec.Tier)", refuteModelTier, wf.TierStrong)
	}
	if !sawClusteredIdent {
		t.Error("expected RoastIdentityJudge to run inside judge-cluster for F1")
	}
}

func TestDeltaRoastFollowUpScopesDiffAndFallsBackWhenNotAncestor(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	mustCommit := func(rel, body, msg string) string {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, repo, "add", rel)
		testGitCmd(t, repo, "commit", "-q", "-m", msg)
		return testGitCmd(t, repo, "rev-parse", "HEAD")
	}
	_ = mustCommit("untouched.go", "package app\nconst Untouched = 1\n", "base file")
	round1SHA := mustCommit("buggy.go", "package app\nfunc Bug() int { return 0 }\n", "round 1 commit")
	round2SHA := mustCommit("fixed.go", "package app\nfunc Fixed() int { return 42 }\n", "round 2 fix")

	// Create a divergent commit NOT in round2SHA's ancestry for the fallback test.
	testGitCmd(t, repo, "checkout", "-q", "-b", "divergent", round1SHA)
	divergentSHA := mustCommit("div.go", "package app\n", "divergent commit")
	testGitCmd(t, repo, "checkout", "-q", "main")

	rpBuggy := form.MustParse[form.RepoPath]("buggy.go")
	priorConfirmed := []ReportFinding{
		{FindingID: "F1", LedgerID: "L1", Severity: SeverityBlocking, Location: "buggy.go:2", Paths: []form.Of[form.RepoPath]{rpBuggy}, Claim: "Bug returns 0"},
		{FindingID: "F2", Severity: SeverityNit, Location: "untouched.go:2", Claim: "minor naming nit"},
	}

	runRoast := func(name string, prevHead string) (exploreInputs, scoutInputs, dedupeInputs map[string]string) {
		t.Helper()
		type (
			RunRoast struct{}
			Done     struct{}
		)
		d := wf.New("delta-roast-" + name)
		d.Param("slug")
		d.Param("repo")
		sub := wf.NewSub[RunRoast](d, Roast(), func(wf.Ctx) RoastInput {
			return RoastInput{
				SinglePass:     true,
				SingleScout:    true,
				SingleJudge:    true,
				Mode:           ModePR,
				Base:           "HEAD~2",
				Iteration:      2,
				PrevRoastHead:  prevHead,
				PriorConfirmed: priorConfirmed,
				PriorReport:    "VERBOSE_PRIOR_MARKDOWN_REPORT",
				Cap:            5,
				Options:        Options{Autonomous: true, Scouts: ScoutsSame},
			}
		})
		done := wf.NewTerminal[Done](d, wf.Success)
		sub.Exits(
			wf.OnExit[RoastConverged](sub.To(done, "c")),
			wf.OnExit[RoastNotConverged](sub.To(done, "nc")),
			wf.OnExit[RoastCapped](sub.To(done, "cap")),
			wf.OnExit[RoastDegraded](sub.To(done, "deg")),
		)
		reg := wf.NewAdapters()
		for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
			if err := reg.Register(rt); err != nil {
				t.Fatal(err)
			}
		}
		stateDir := filepath.Join(t.TempDir(), "state")
		x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
			Defs:      []*wf.Def{d},
			Assets:    skillsRootDir(t),
			Harness:   "claude",
			Workspace: repo,
			RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
		})
		runID, err := x.Run(d, map[string]string{"slug": name, "repo": "."}, Options{Autonomous: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatal(err)
		}
		for range 80 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatal(err)
			}
			var ended bool
			for _, in := range ins {
				if in.Kind == wf.InstructionEnded {
					ended = true
					break
				}
				if in.Kind != wf.InstructionAgent {
					continue
				}
				switch {
				case strings.HasSuffix(in.State, "RoastExplore"):
					exploreInputs = in.Inputs
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)})
				case strings.HasSuffix(in.State, "RoastScoutRun"):
					scoutInputs = in.Inputs
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"findings":[{"claim":"check","location":"fixed.go:2","category":"all-lanes","external":false,"evidence":"ev"}]}`)})
				case strings.HasSuffix(in.State, "RoastDedupe"):
					dedupeInputs = in.Inputs
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"groups":[]}`)})
				}
			}
			if ended {
				break
			}
		}
		return exploreInputs, scoutInputs, dedupeInputs
	}

	// 1. Valid ancestor PrevRoastHead -> DeltaMode=true, reviewBase=round1SHA, compact PRIOR_FINDINGS, no verbose PRIOR_REPORT on explore/scout!
	expIn, scoutIn, dedupeIn := runRoast("ancestor", round1SHA)
	if expIn["DELTA_MODE"] != "true" || expIn["BASE_SHA"] != round1SHA || expIn["HEAD_SHA"] != round2SHA {
		t.Fatalf("delta explore inputs: DELTA_MODE=%q BASE_SHA=%q HEAD_SHA=%q (want true, %s, %s)",
			expIn["DELTA_MODE"], expIn["BASE_SHA"], expIn["HEAD_SHA"], round1SHA, round2SHA)
	}
	if !strings.Contains(expIn["PRIOR_FINDINGS"], "Bug returns 0") || strings.Contains(expIn["PRIOR_FINDINGS"], "minor naming nit") {
		t.Errorf("PRIOR_FINDINGS should contain Blocking finding and omit Nit: %q", expIn["PRIOR_FINDINGS"])
	}
	if expIn["PRIOR_REPORT"] != "" || scoutIn["PRIOR_REPORT"] != "" {
		t.Errorf("delta mode must omit verbose PRIOR_REPORT from explore/scout, got %q / %q", expIn["PRIOR_REPORT"], scoutIn["PRIOR_REPORT"])
	}
	if dedupeIn["PRIOR_REPORT"] != "VERBOSE_PRIOR_MARKDOWN_REPORT" {
		t.Errorf("RoastDedupe must retain PRIOR_REPORT, got %q", dedupeIn["PRIOR_REPORT"])
	}
	// Prebundle in delta mode includes buggy.go (prior confirmed path) + fixed.go (delta) + unified diff, NOT untouched.go!
	if !strings.Contains(expIn["PREBUNDLE"], "=== fixed.go ===") || !strings.Contains(expIn["PREBUNDLE"], "=== buggy.go ===") || !strings.Contains(expIn["PREBUNDLE"], "=== git diff (") {
		t.Errorf("delta PREBUNDLE missing fixed.go, buggy.go, or git diff:\n%s", expIn["PREBUNDLE"])
	}
	if strings.Contains(expIn["PREBUNDLE"], "=== untouched.go ===") {
		t.Errorf("delta PREBUNDLE should not load untouched.go outside delta/prior paths")
	}

	// 2. Non-ancestor PrevRoastHead -> safe fallback to full diff against base branch!
	fbExp, _, _ := runRoast("divergent", divergentSHA)
	if fbExp["DELTA_MODE"] == "true" || fbExp["BASE_SHA"] == divergentSHA {
		t.Errorf("non-ancestor PrevRoastHead must fall back to full base diff, got DELTA_MODE=%q BASE_SHA=%q", fbExp["DELTA_MODE"], fbExp["BASE_SHA"])
	}
	if fbExp["PRIOR_REPORT"] != "VERBOSE_PRIOR_MARKDOWN_REPORT" {
		t.Errorf("fallback mode must retain full PRIOR_REPORT, got %q", fbExp["PRIOR_REPORT"])
	}

	// 3. Equal head (PrevRoastHead == HEAD) -> falls back (no empty diff).
	eqExp, _, _ := runRoast("equal-head", round2SHA)
	if eqExp["DELTA_MODE"] == "true" {
		t.Errorf("PrevRoastHead == HEAD must not activate delta mode")
	}
}

func TestPerNodeEffortWiringAndTaskRecoverTierPreservation(t *testing.T) {
	t.Parallel()
	isolate(t)

	sp := form.MustParse[form.RepoPath]("docs/spec.md")
	pA := form.MustParse[form.RepoPath]("a.go")
	pB := form.MustParse[form.RepoPath]("b.go")

	// checkDesignPlan validates TaskSpec.Effort and rejects upward escalation to "high".
	for _, badEffort := range []string{"ultra", "high"} {
		badPlan := DesignPlan{
			SpecPath: &sp,
			Summary:  "s",
			Tasks:    []TaskSpec{{ID: "T1", Title: "t", Goal: "g", Paths: []form.Of[form.RepoPath]{pA}, Effort: badEffort}},
		}
		if err := checkDesignPlan(badPlan); err == nil {
			t.Fatalf("expected checkDesignPlan to reject effort %q", badEffort)
		}
	}
	if got := normalizeTaskEffort("high"); got != "" {
		t.Fatalf("normalizeTaskEffort(\"high\") = %q, want empty", got)
	}

	plan := DesignPlan{
		SpecPath: &sp,
		Summary:  "s",
		Tasks: []TaskSpec{
			{ID: "T1", Title: "scaffold", Goal: "g1", Paths: []form.Of[form.RepoPath]{pA}, Effort: "low"},
			{ID: "T2", Title: "engine", Goal: "g2", Paths: []form.Of[form.RepoPath]{pB}, After: []string{"T1"}, Effort: "medium"},
			{ID: "T3", Title: "default", Goal: "g3", Paths: []form.Of[form.RepoPath]{pB}, After: []string{"T2"}},
		},
	}
	if err := checkDesignPlan(plan); err != nil {
		t.Fatalf("checkDesignPlan valid efforts failed: %v", err)
	}
	gs := buildInitialTaskGraph(plan, "demo", ".worktrees/super-auto/demo", "super-auto/demo", strings.Repeat("a", 40), "true", "")
	if gs.Nodes[0].Effort != "low" || gs.Nodes[1].Effort != "medium" || gs.Nodes[2].Effort != "" {
		t.Fatalf("TaskGraph NodeSpec.Effort = [%q, %q, %q], want [low, medium, \"\"]", gs.Nodes[0].Effort, gs.Nodes[1].Effort, gs.Nodes[2].Effort)
	}
	if gs.Nodes[0].Tier != "" || gs.Nodes[1].Tier != "" || gs.Nodes[2].Tier != "" {
		t.Fatalf("TaskGraph NodeSpec.Tier = [%q, %q, %q], want empty so TaskRecover keeps TierStrong", gs.Nodes[0].Tier, gs.Nodes[1].Tier, gs.Nodes[2].Tier)
	}

	// FixTasks maps downward FixEffortHint ("low" / "medium") onto NodeSpec.Effort, ignores "high", and omits NodeSpec.Tier.
	findings := []ReportFinding{
		{Severity: SeverityBlocking, Location: "a.go:1", Paths: []form.Of[form.RepoPath]{pA}, Claim: "race", Evidence: "ev"},
		{Severity: SeverityShouldFix, Location: "b.go:2", Paths: []form.Of[form.RepoPath]{pB}, Claim: "typo", Evidence: "ev"},
	}
	groups, _ := assignFixGroups(findings, 1)
	planText := formatFixTasksPlan(groups)
	if !strings.Contains(planText, "- fix-r1-1 (paths: a.go): 1 finding") || !strings.Contains(planText, "- fix-r1-2 (paths: b.go): 1 finding") {
		t.Errorf("unexpected formatFixTasksPlan:\n%s", planText)
	}
	fgs := groupFindingsIntoFixTasks(findings, 1, "fix root cause", "demo", "docs/spec.md", ".worktrees/super-auto/demo", "super-auto/demo", strings.Repeat("a", 40), "true", "",
		FixEffortHint{TaskID: "fix-r1-1", Effort: "high"},
		FixEffortHint{TaskID: "fix-r1-2", Effort: "low"},
		FixEffortHint{TaskID: "nonexistent", Effort: "low"},
	)
	if fgs.Nodes[0].Effort != "" || fgs.Nodes[1].Effort != "low" {
		t.Fatalf("FixTasks NodeSpec.Effort = [%q, %q], want [\"\", low] (upward high must be disallowed)", fgs.Nodes[0].Effort, fgs.Nodes[1].Effort)
	}
	if fgs.Nodes[0].Tier != "" || fgs.Nodes[1].Tier != "" {
		t.Fatalf("FixTasks NodeSpec.Tier = [%q, %q], want empty", fgs.Nodes[0].Tier, fgs.Nodes[1].Tier)
	}

	// Verify at runtime in wf.Engine that NodeSpec.Effort ("low") reaches TaskWorker instruction AND
	// TaskRecover runs at wf.TierStrong (no longer downgraded to TierStandard!).
	repo := preflightReadyRepo(t, "main")
	intTree := ".worktrees/super-auto/effort-demo"
	intBranch := "super-auto/effort-demo"
	testGitCmd(t, repo, "worktree", "add", "-q", "-b", intBranch, filepath.Join(repo, intTree), "main")
	baseSHA := testGitCmd(t, filepath.Join(repo, intTree), "rev-parse", "HEAD")

	type (
		RunGraph struct{}
		Done     struct{}
	)
	d := wf.New("effort-recover-tier-harness")
	d.Param("slug")
	sg := wf.NewSpawnGraph[RunGraph](d, func(wf.Ctx) (wf.GraphSpec, error) {
		return buildInitialTaskGraph(DesignPlan{
			SpecPath: &sp,
			Summary:  "single task",
			Tasks:    []TaskSpec{{ID: "T1", Title: "scaffold task", Goal: "g", Paths: []form.Of[form.RepoPath]{pA}, Effort: "low"}},
		}, "effort-demo", intTree, intBranch, baseSHA, "true", ""), nil
	}).
		Template("task-worker", taskWorkerChild().Def()).
		Template("land-task", landTaskChild().Def()).
		Bounds(wf.GraphBounds{MaxNodes: 4, MaxDepth: 4, MaxExpandRounds: 4}).
		OnSiblingFailure(wf.ContinueSiblings)
	done := wf.NewTerminal[Done](d, wf.Success)
	sg.Join(wf.AllSettled(), sg.To(done, "ok"), sg.To(done, "partial"))

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(d, map[string]string{"slug": "effort-demo"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ins, err := x.Next(runID, "")
	if err != nil || len(ins) != 1 {
		t.Fatalf("step 1 Next: ins=%+v err=%v", ins, err)
	}
	if ins[0].Dispatch.Effort != "low" || ins[0].Dispatch.Tier != wf.TierStandard {
		t.Fatalf("TaskWorker Effort=%q Tier=%q, want effort=low tier=standard", ins[0].Dispatch.Effort, ins[0].Dispatch.Tier)
	}
	if ins[0].Tools == nil || !ins[0].Tools.NoMCP {
		t.Fatalf("TaskWorker Tools = %+v, want NoMCP=true", ins[0].Tools)
	}
	if _, err := x.(*wf.Engine).FailedAs(runID, ins[0].Name, "worker blocked", wf.FailBlocked); err != nil {
		t.Fatal(err)
	}
	ins2, err := x.Next(runID, "")
	if err != nil || len(ins2) != 1 || !strings.HasSuffix(ins2[0].State, "TaskRecover") {
		t.Fatalf("step 2 Next: ins=%+v err=%v, want TaskRecover", ins2, err)
	}
	if ins2[0].Dispatch.Tier != wf.TierStrong {
		t.Fatalf("TaskRecover Tier = %q, want %q", ins2[0].Dispatch.Tier, wf.TierStrong)
	}
}

func TestProductCritiqueVerifyRunsFreshAtTipWithPriorDefectsAndFixSummary(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	def := Definition()
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	params := map[string]string{
		"goal":             "Build CLI",
		"suite-command":    "true",
		"slug":             "crit-fork",
		"base":             "main",
		"repo":             ".",
		"design-roast":     "off",
		"code-roast":       "off",
		"product-critique": "standard",
		"design-research":  "off",
		"skillVersion":     "0.10.0",
		"runTag":           "t",
		"tools":            "claude",
		"network":          "off",
		"toolchainCache":   "cold",
	}
	runID, err := x.Run(def, params, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipSpecOracle: true})
	if err != nil {
		t.Fatal(err)
	}

	var (
		fixUnitName string
		verifyIns   *wf.Instruction
	)
	for range 120 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				break
			}
			if in.Kind == wf.InstructionHumanGate {
				_ = x.Answer(runID, in.State, "coordinator")
				continue
			}
			if in.Kind != wf.InstructionAgent {
				continue
			}
			switch {
			case in.State == "Design":
				wt := filepath.Join(repo, ".worktrees/super-auto/crit-fork")
				specRel := "docs/superpowers/specs/crit-fork/design.md"
				_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
				_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
				testGitCmd(t, wt, "add", specRel)
				testGitCmd(t, wt, "commit", "-q", "-m", "spec")
				out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"s","tasks":[{"id":"T1","title":"t1","goal":"g1","paths":["app.txt"]}]}`)
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
			case in.State == "DesignTrim":
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
			case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
				wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
				_ = os.WriteFile(filepath.Join(wt, "app.txt"), []byte("v1\n"), 0o644)
				testGitCmd(t, wt, "add", "app.txt")
				testGitCmd(t, wt, "commit", "-q", "-m", "t1")
				sha := testGitCmd(t, wt, "rev-parse", "HEAD")
				out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "t1"})
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
			case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
				fixUnitName = in.Name
				wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
				_ = os.WriteFile(filepath.Join(wt, "app.txt"), []byte("v2-fixed\n"), 0o644)
				testGitCmd(t, wt, "add", "app.txt")
				testGitCmd(t, wt, "commit", "-q", "-m", "fix critique defect")
				sha := testGitCmd(t, wt, "rev-parse", "HEAD")
				out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "Added --help handler"})
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
			case strings.HasSuffix(in.State, "ProductCritique") && in.State != "ProductCritiqueVerify":
				out := json.RawMessage(`{"verdict":"revise","summary":"Round 1 UX issue","defects":[{"severity":"Blocking","area":"CLI --help","observed":"bad help flag","expected":"clean usage","fixGuidance":"add --help handler","paths":["app.txt"]}]}`)
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit ProductCritique: err=%v refusal=%v", err, sub.Refusal)
				}
			case in.State == "ProductCritiqueVerify":
				cp := in
				verifyIns = &cp
				out := json.RawMessage(`{"verdict":"pass","summary":"Verified --help handler in integration worktree","defects":[]}`)
				_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
			}
		}
		if verifyIns != nil {
			break
		}
	}
	if verifyIns == nil {
		t.Fatal("ProductCritiqueVerify never ran")
	}
	if fixUnitName == "" || verifyIns.Dispatch.ForkFrom != "" {
		t.Fatalf("ProductCritiqueVerify Dispatch.ForkFrom=%q fixUnit=%q, want empty (fresh non-author context)",
			verifyIns.Dispatch.ForkFrom, fixUnitName)
	}
	if verifyIns.Dispatch.Tier != wf.TierStandard {
		t.Errorf("ProductCritiqueVerify Dispatch.Tier = %q, want %q", verifyIns.Dispatch.Tier, wf.TierStandard)
	}
	if verifyIns.Tools != nil && verifyIns.Tools.NoMCP {
		t.Errorf("ProductCritiqueVerify unexpectedly set NoMCP=true")
	}
	if !strings.Contains(verifyIns.Inputs["PRIOR_DEFECTS"], "bad help flag") ||
		!strings.Contains(verifyIns.Inputs["PRIOR_FIX_SUMMARY"], "Added --help handler") ||
		!strings.Contains(verifyIns.Inputs["PRIOR_SUMMARY"], "Round 1 UX issue") {
		t.Errorf("ProductCritiqueVerify missing prior context: inputs=%v", verifyIns.Inputs)
	}
	if !strings.Contains(verifyIns.Prompt, ".worktrees/super-auto/crit-fork") {
		t.Errorf("ProductCritiqueVerify prompt missing integration worktree")
	}
}

func TestSpecExploreWave1GatingAndForkedWorkers(t *testing.T) {
	t.Parallel()
	isolate(t)

	runCase := func(t *testing.T, slug string, tasksJSON string) (sawSpecExplore bool, specBundle string, workerStates map[string]string, workerForked map[string]string) {
		t.Helper()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		reg := wf.NewAdapters()
		for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
			if err := reg.Register(rt); err != nil {
				t.Fatal(err)
			}
		}
		stateDir := filepath.Join(t.TempDir(), "state")
		x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
			Defs:      []*wf.Def{def},
			Assets:    skillsRootDir(t),
			Harness:   "claude",
			Workspace: repo,
			RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
		})
		params := map[string]string{
			"goal":             "Build app",
			"suite-command":    "true",
			"slug":             slug,
			"base":             "main",
			"repo":             ".",
			"design-roast":     "off",
			"code-roast":       "off",
			"product-critique": "off",
			"design-research":  "off",
			"skillVersion":     "0.10.0",
			"runTag":           "t",
			"tools":            "claude",
			"network":          "off",
			"toolchainCache":   "cold",
		}
		runID, err := x.Run(def, params, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipProductCritique: true, SkipSpecOracle: true})
		if err != nil {
			t.Fatal(err)
		}
		workerStates = map[string]string{}
		workerForked = map[string]string{}
		for range 120 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatal(err)
			}
			var ended bool
			for _, in := range ins {
				if in.Kind == wf.InstructionEnded {
					ended = true
					break
				}
				if in.Kind == wf.InstructionHumanGate {
					_ = x.Answer(runID, in.State, "coordinator")
					continue
				}
				if in.Kind != wf.InstructionAgent {
					continue
				}
				switch {
				case in.State == "Design":
					wt := filepath.Join(repo, ".worktrees/super-auto/"+slug)
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
					_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Shared Spec\nWave 1 details.\n"), 0o644)
					testGitCmd(t, wt, "add", specRel)
					testGitCmd(t, wt, "commit", "-q", "-m", "spec")
					out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"s","tasks":` + tasksJSON + `}`)
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
				case in.State == "DesignTrim":
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
				case in.State == "SpecExplore":
					sawSpecExplore = true
					specBundle = in.Inputs["SPEC_BUNDLE"]
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)})
				case strings.HasSuffix(in.State, "TaskWorker"):
					tid := strings.TrimSpace(in.Inputs["TASK_ID"])
					workerStates[tid] = in.State
					workerForked[tid] = in.Dispatch.ForkFrom
					wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					fname := tid + ".txt"
					_ = os.WriteFile(filepath.Join(wt, fname), []byte(tid+"\n"), 0o644)
					testGitCmd(t, wt, "add", fname)
					testGitCmd(t, wt, "commit", "-q", "-m", tid)
					sha := testGitCmd(t, wt, "rev-parse", "HEAD")
					out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: tid})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
				}
			}
			if ended {
				break
			}
		}
		return sawSpecExplore, specBundle, workerStates, workerForked
	}

	// 1. Single wave-1 task (T1 -> T2): SpecExplore MUST be skipped!
	saw1, _, states1, forked1 := runCase(t, "wave1-single", `[
		{"id":"T1","title":"t1","goal":"g1","paths":["T1.txt"]},
		{"id":"T2","title":"t2","goal":"g2","paths":["T2.txt"],"after":["T1"]}
	]`)
	if saw1 {
		t.Error("SpecExplore must be skipped when wave1Count < 2")
	}
	if states1["T1"] != "task-worker/TaskWorker" || states1["T2"] != "task-worker/TaskWorker" || forked1["T1"] != "" {
		t.Errorf("single wave-1 workers = %v (forkFrom=%v), want unforked task-worker/TaskWorker", states1, forked1)
	}

	// 2. Two wave-1 tasks (T1, T2 parallel) + one wave-2 task (T3 after T1, T2):
	// SpecExplore runs once; T1 & T2 use task-worker-forked (ForkFrom=SpecExplore); T3 uses unforked task-worker!
	saw2, bundle2, states2, forked2 := runCase(t, "wave1-fanout", `[
		{"id":"T1","title":"t1","goal":"g1","paths":["T1.txt"]},
		{"id":"T2","title":"t2","goal":"g2","paths":["T2.txt"]},
		{"id":"T3","title":"t3","goal":"g3","paths":["T3.txt"],"after":["T1","T2"]}
	]`)
	if !saw2 {
		t.Fatal("expected SpecExplore to run when wave1Count == 2")
	}
	if !strings.Contains(bundle2, "# Shared Spec") || !strings.Contains(bundle2, "repository files (git ls-files)") {
		t.Errorf("SpecExplore SPEC_BUNDLE missing spec or git ls-files:\n%s", bundle2)
	}
	if states2["T1"] != "task-worker-forked/TaskWorker" || states2["T2"] != "task-worker-forked/TaskWorker" {
		t.Errorf("wave-1 states = %v, want task-worker-forked/TaskWorker for T1 and T2", states2)
	}
	if forked2["T1"] != "SpecExplore" || forked2["T2"] != "SpecExplore" {
		t.Errorf("wave-1 Dispatch.ForkFrom = %v, want SpecExplore for T1 and T2", forked2)
	}
	if states2["T3"] != "task-worker/TaskWorker" || forked2["T3"] != "" {
		t.Errorf("wave-2 T3 state=%q forkFrom=%q, want unforked task-worker/TaskWorker", states2["T3"], forked2["T3"])
	}
}
