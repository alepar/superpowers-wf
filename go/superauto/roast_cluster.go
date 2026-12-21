package superauto

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	minJudgeClusterSize      = 3
	maxJudgeClusterSize      = 6
	maxPkgClusterDistinctFls = 4
)

type roastJudgeCluster struct {
	ID       string         // "cluster-1", "cluster-2", ... (empty for unclustered singletons)
	Label    string         // primary repo-relative file or package dir
	Paths    []string       // sorted unique repo-relative paths across findings in cluster
	Findings []RoastFinding // len == 1 -> unclustered singleton; len >= 3 -> prewarmed cluster
}

type RoastJudgeClusterInput struct {
	ClusterID        string                          `json:"clusterId" pattern:"^cluster-[1-9][0-9]*$"`
	Label            string                          `json:"label"`
	Paths            []string                        `json:"paths"`
	PrepReqJSON      string                          `json:"prepReqJson"`
	JudgeBundle      string                          `json:"judgeBundle,omitempty"`
	JudgeFiles       []string                        `json:"judgeFiles,omitempty"`
	Workdir          string                          `json:"workdir,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$|^$"`
	CapturedHead     string                          `json:"capturedHead,omitempty" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$|^$"`
	Mode             RoastMode                       `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
	Round            int                             `json:"round"`
	SingleJudge      bool                            `json:"singleJudge,omitempty"`
	InputsText       string                          `json:"inputsText"`
	Goal             string                          `json:"goal,omitempty"`
	NFR              string                          `json:"nfr,omitempty"`
	Findings         []RoastFinding                  `json:"findings"`
	LedgerCandidates map[string]RoastLedgerCandidate `json:"ledgerCandidates,omitempty"`
}

type RoastClusterFindingOutcome struct {
	FindingID        string          `json:"findingId"`
	Votes            []RoastSeatVote `json:"votes"`
	LostSeat         bool            `json:"lostSeat,omitempty"`
	ApprovedLedgerID string          `json:"approvedLedgerId,omitempty"`
}

type RoastJudgeClusterResult struct {
	ClusterID string                       `json:"clusterId"`
	Outcomes  []RoastClusterFindingOutcome `json:"outcomes"`
	Gaps      []string                     `json:"gaps,omitempty"`
}

func normalizedFindingPaths(f RoastFinding) []string {
	seen := make(map[string]bool, len(f.Paths))
	var out []string
	for _, p := range f.Paths {
		np := normalizeFixPath(p.String())
		if np != "" && !seen[np] {
			seen[np] = true
			out = append(out, np)
		}
	}
	return out
}

func unionSortedFindingPaths(findings []RoastFinding) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range findings {
		for _, p := range normalizedFindingPaths(f) {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return out
}

// clusterPRJudgedFindings deterministically groups PR-mode judged findings by
// typed primary file path (>= 3 findings), promotes same-package sub-threshold
// buckets (>= 3 combined findings covering <= 4 distinct files in a non-root
// directory), and caps cluster size at maxJudgeClusterSize (6). Groups or
// remainder chunks below minJudgeClusterSize (3) stay unclustered singletons
// so 1- and 2-finding files fork directly off RoastJudgeExplore as ephemeral
// leaves without an extra prewarm hop. It never parses prose Location strings.
func clusterPRJudgedFindings(judged []RoastFinding) []roastJudgeCluster {
	type rankedFinding struct {
		rank    int
		finding RoastFinding
	}
	type fileBucket struct {
		firstRank int
		primary   string
		items     []rankedFinding
	}

	var pathless []rankedFinding
	var buckets []*fileBucket
	byPrimary := map[string]*fileBucket{}

	for idx, f := range judged {
		np := normalizedFindingPaths(f)
		if len(np) == 0 {
			pathless = append(pathless, rankedFinding{rank: idx, finding: f})
			continue
		}
		p0 := np[0]
		if b, ok := byPrimary[p0]; ok {
			b.items = append(b.items, rankedFinding{rank: idx, finding: f})
		} else {
			nb := &fileBucket{
				firstRank: idx,
				primary:   p0,
				items:     []rankedFinding{{rank: idx, finding: f}},
			}
			byPrimary[p0] = nb
			buckets = append(buckets, nb)
		}
	}

	type dirGroup struct {
		dir       string
		firstRank int
		members   []*fileBucket
	}
	var dirOrder []*dirGroup
	byDir := map[string]*dirGroup{}
	for _, b := range buckets {
		if len(b.items) >= minJudgeClusterSize {
			continue
		}
		dir := path.Dir(b.primary)
		if dir == "." || dir == "" {
			continue
		}
		if dg, ok := byDir[dir]; ok {
			dg.members = append(dg.members, b)
		} else {
			ndg := &dirGroup{
				dir:       dir,
				firstRank: b.firstRank,
				members:   []*fileBucket{b},
			}
			byDir[dir] = ndg
			dirOrder = append(dirOrder, ndg)
		}
	}

	type rankedGroup struct {
		rank     int
		label    string
		findings []RoastFinding
	}
	var groups []rankedGroup
	consumedSubThreshold := map[*fileBucket]bool{}

	for _, dg := range dirOrder {
		var combined []RoastFinding
		for _, m := range dg.members {
			for _, it := range m.items {
				combined = append(combined, it.finding)
			}
		}
		if len(combined) < minJudgeClusterSize {
			continue
		}
		distinct := unionSortedFindingPaths(combined)
		if len(distinct) <= maxPkgClusterDistinctFls {
			for _, m := range dg.members {
				consumedSubThreshold[m] = true
			}
			groups = append(groups, rankedGroup{
				rank:     dg.firstRank,
				label:    dg.dir,
				findings: combined,
			})
		}
	}

	for _, b := range buckets {
		if consumedSubThreshold[b] {
			continue
		}
		if len(b.items) < minJudgeClusterSize {
			for _, it := range b.items {
				groups = append(groups, rankedGroup{
					rank:     it.rank,
					label:    b.primary,
					findings: []RoastFinding{it.finding},
				})
			}
			continue
		}
		fs := make([]RoastFinding, len(b.items))
		for i, it := range b.items {
			fs[i] = it.finding
		}
		groups = append(groups, rankedGroup{
			rank:     b.firstRank,
			label:    b.primary,
			findings: fs,
		})
	}
	for _, pl := range pathless {
		groups = append(groups, rankedGroup{
			rank:     pl.rank,
			label:    "",
			findings: []RoastFinding{pl.finding},
		})
	}

	slices.SortStableFunc(groups, func(a, b rankedGroup) int {
		return a.rank - b.rank
	})

	var out []roastJudgeCluster
	clusterSeq := 0
	for _, g := range groups {
		for start := 0; start < len(g.findings); start += maxJudgeClusterSize {
			end := min(start+maxJudgeClusterSize, len(g.findings))
			chunk := slices.Clone(g.findings[start:end])
			if len(chunk) < minJudgeClusterSize {
				for _, f := range chunk {
					fPaths := unionSortedFindingPaths([]RoastFinding{f})
					fLabel := g.label
					if fLabel == "" && len(fPaths) > 0 {
						fLabel = fPaths[0]
					}
					out = append(out, roastJudgeCluster{
						Label:    fLabel,
						Paths:    fPaths,
						Findings: []RoastFinding{f},
					})
				}
				continue
			}
			paths := unionSortedFindingPaths(chunk)
			label := g.label
			if label == "" && len(paths) > 0 {
				label = paths[0]
			}
			clusterSeq++
			out = append(out, roastJudgeCluster{
				ID:       fmt.Sprintf("cluster-%d", clusterSeq),
				Label:    label,
				Paths:    paths,
				Findings: chunk,
			})
		}
	}
	return out
}

func countUnclusteredPRFindings(judged []RoastFinding) int {
	n := 0
	for _, cl := range clusterPRJudgedFindings(judged) {
		if cl.ID == "" {
			n += len(cl.Findings)
		}
	}
	return n
}

func newRoastJudgeClusterInput(c roastJudgeCluster, plan RoastPlan, judgeBundle string, judgeFiles []string, candByID map[string]RoastLedgerCandidate) RoastJudgeClusterInput {
	clusterCands := map[string]RoastLedgerCandidate{}
	for _, f := range c.Findings {
		if cand, ok := candByID[f.ID]; ok {
			clusterCands[f.ID] = cand
		}
	}
	if len(clusterCands) == 0 {
		clusterCands = nil
	}
	return RoastJudgeClusterInput{
		ClusterID:        c.ID,
		Label:            c.Label,
		Paths:            c.Paths,
		PrepReqJSON:      buildClusterPrepReqJSON(roastClusterPrepReq{Workdir: plan.Workdir, CapturedHead: plan.CapturedHead, Label: c.Label, Paths: c.Paths, ExcludePaths: judgeFiles}),
		JudgeBundle:      judgeBundle,
		JudgeFiles:       slices.Clone(judgeFiles),
		Workdir:          plan.Workdir,
		CapturedHead:     plan.CapturedHead,
		Mode:             plan.Mode,
		Round:            plan.Round,
		SingleJudge:      plan.SingleJudge,
		InputsText:       plan.InputsText,
		Goal:             plan.Goal,
		NFR:              plan.NFR,
		Findings:         c.Findings,
		LedgerCandidates: clusterCands,
	}
}

func judgeClusterChild() *wf.Def {
	type (
		RoastJudgeFilePrep    struct{}
		RoastJudgeFileExplore struct{}
		RoastClusterPanels    struct{}
		RoastClusterCollect   struct{}
		RoastClusterDone      struct{}
		RoastClusterFailed    struct{}
	)
	d := wf.New("super-roast-judge-cluster")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	bundleObs := observeClusterFileBundle()
	filePrep := wf.NewCompute[RoastJudgeFilePrep](d, func(c wf.Ctx) (roastJudgeFilePrepOut, error) {
		in := wf.InputOf[RoastJudgeClusterInput](c)
		res, err := wf.Observed(c, bundleObs)
		return decodeClusterFileBundle(in, res, err), nil
	}).Observes(bundleObs)

	fileExplore := wf.NewAgent[RoastJudgeFileExplore, RoastExploreOut](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.NoMCP()).Labels("explore")

	clusterPanels := wf.NewSpawnGraph[RoastClusterPanels](d, func(c wf.Ctx) (wf.GraphSpec, error) {
		in := wf.InputOf[RoastJudgeClusterInput](c)
		if len(in.Findings) == 0 {
			return wf.GraphSpec{}, nil
		}
		seats := []string{"ground", "reproduce"}
		if in.SingleJudge {
			seats = []string{singleJudgeSeat(in.Mode)}
		}
		itemsMap := make(map[string]RoastFinding, len(in.Findings))
		nodes := make([]wf.NodeSpec, 0, len(in.Findings)*len(seats))
		for _, f := range in.Findings {
			itemsMap[f.ID] = f
			for _, seat := range seats {
				nodes = append(nodes, wf.NodeSpec{
					ID:       f.ID + "-" + seat,
					Template: "judge-seat-clustered",
					Tier:     wf.TierStandard,
					Input: RoastSeat{
						Name:       seat,
						Round:      in.Round,
						Mode:       in.Mode,
						InputsText: in.InputsText,
						Goal:       in.Goal,
						NFR:        in.NFR,
						Finding:    f.blind(),
					},
				})
			}
		}
		metaRaw, err := json.Marshal(PanelGraphMeta{
			Mode:             in.Mode,
			Round:            in.Round,
			SingleJudge:      in.SingleJudge,
			SeatTemplate:     "judge-seat-clustered",
			InputsText:       in.InputsText,
			Goal:             in.Goal,
			NFR:              in.NFR,
			Items:            itemsMap,
			LedgerCandidates: in.LedgerCandidates,
		})
		if err != nil {
			return wf.GraphSpec{}, err
		}
		return wf.GraphSpec{Nodes: nodes, Meta: metaRaw}, nil
	}).
		Template("judge-seat-clustered", seatChild("super-roast-judge-seat-clustered", fileExplore)).
		Template("identity-judge", identityChild()).
		Bounds(wf.GraphBounds{MaxNodes: 4 * maxJudgeClusterSize, MaxDepth: 4, MaxExpandRounds: 2*maxJudgeClusterSize + 4}).
		Parallel(8).
		OnSiblingFailure(wf.ContinueSiblings).
		OnNodeSettled(onPanelNodeSettled).
		Labels("judge")

	clusterCollect := wf.NewCompute[RoastClusterCollect](d, func(c wf.Ctx) (RoastJudgeClusterResult, error) {
		in := wf.InputOf[RoastJudgeClusterInput](c)
		gr := wf.GraphJoined(c, clusterPanels)
		var gaps []string
		if gr.SourceError != "" {
			gaps = append(gaps, fmt.Sprintf("%s panel source error: %s", in.ClusterID, gr.SourceError))
		}
		completedByID := make(map[string]wf.SettledNode, len(gr.Completed))
		for _, n := range gr.Completed {
			completedByID[n.ID] = n
		}
		failedByID := make(map[string]wf.SettledNode, len(gr.Failed))
		for _, n := range gr.Failed {
			failedByID[n.ID] = n
			gaps = append(gaps, fmt.Sprintf("panel node %s failed (%s)", n.ID, n.Class))
		}
		droppedByID := make(map[string]wf.DroppedNode, len(gr.Dropped))
		for _, dn := range gr.Dropped {
			droppedByID[dn.ID] = dn
			gaps = append(gaps, fmt.Sprintf("panel node %s dropped (%s)", dn.ID, dn.Reason))
		}
		outcomes := make([]RoastClusterFindingOutcome, 0, len(in.Findings))
		for _, f := range in.Findings {
			var votes []RoastSeatVote
			lostSeat := false
			for _, suffix := range []string{"-reproduce-or-ground", "-ground", "-reproduce", "-refute"} {
				nodeID := f.ID + suffix
				if n, ok := completedByID[nodeID]; ok {
					if sv, err := wf.DecodeNodeResult[RoastSeatVote](n); err == nil {
						votes = append(votes, sv)
					}
				} else if _, failed := failedByID[nodeID]; failed {
					lostSeat = true
				} else if _, dropped := droppedByID[nodeID]; dropped {
					lostSeat = true
				}
			}
			var approvedLedgerID string
			if idNode, ok := completedByID[f.ID+"-identity"]; ok {
				if iv, err := wf.DecodeNodeResult[RoastIdentityVote](idNode); err == nil && iv.SameDefect == sameDefectYes {
					approvedLedgerID = f.LedgerID
				}
			}
			outcomes = append(outcomes, RoastClusterFindingOutcome{
				FindingID:        f.ID,
				Votes:            votes,
				LostSeat:         lostSeat,
				ApprovedLedgerID: approvedLedgerID,
			})
		}
		return RoastJudgeClusterResult{
			ClusterID: in.ClusterID,
			Outcomes:  outcomes,
			Gaps:      gaps,
		}, nil
	})

	done := wf.NewTerminal[RoastClusterDone](d, wf.Success)
	failed := wf.NewTerminal[RoastClusterFailed](d, wf.Stopped)

	filePrep.Retry(wf.Attempts(1, filePrep.To(failed, "cluster file prep failed")).
		OnClass(wf.Blocked, filePrep.To(failed, "cluster file prep blocked")).
		OnClass(wf.Unavailable, filePrep.To(failed, "cluster file prep unavailable")))
	filePrep.ThenTo(fileExplore, "cluster file bundle ready")

	fileExplore.Spec(
		tieredPromptTemplate(
			stateOf(d, "RoastJudgeFileExplore")+"-{clusterId}",
			SkillPrompt("super-roast/explore-prompt.tmpl.md"),
			wf.Label("CLUSTER_ID", wf.OutField(filePrep, "clusterId")),
			wf.Untrusted("LABEL", wf.OutField(filePrep, "label")),
			wf.Untrusted("PATHS_TEXT", wf.OutField(filePrep, "pathsText")),
			wf.OptionalInput(wf.Untrusted("FILE_BUNDLE", wf.OutField(filePrep, "fileBundle"))),
			wf.OptionalInput(wf.As("TRUNCATED", wf.OutField(filePrep, "truncated"))),
			wf.OptionalInput(wf.Untrusted("OMITTED_FILES", wf.OutField(filePrep, "omittedFiles"))),
			wf.Untrusted("INPUTS", wf.OutField(filePrep, "inputsText")),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(filePrep, "nfr"))),
		).Section("pr-judge-file"),
		wf.Attempts(1, fileExplore.To(clusterPanels, "file explore exhausted: continue without file fork")).
			OnClass(wf.Blocked, fileExplore.To(clusterPanels, "file explore blocked: continue without file fork")).
			OnClass(wf.Unavailable, fileExplore.To(clusterPanels, "file explore unavailable: continue without file fork")).
			GraphRecovery(),
		wf.Checkf("roast-judge-file-explore", func(o RoastExploreOut, _ wf.Ctx) error {
			if !o.Loaded {
				return fmt.Errorf("loaded must be true once cluster file context has been read")
			}
			return nil
		}).
			Accepts(RoastExploreOut{Loaded: true, FilesRead: []string{"pkg/a.go"}}).
			Refuses(RoastExploreOut{}, "loaded must be true once cluster file context has been read"),
	)
	fileExplore.ThenTo(clusterPanels, "spawn clustered per-finding judge seats")

	clusterPanels.Join(wf.AllSettled(), clusterPanels.To(clusterCollect, "cluster panels settled"), clusterPanels.To(clusterCollect, "cluster panels partial"))
	clusterCollect.ThenTo(done, "cluster outcomes collected")

	wf.Yield(done, func(c wf.Ctx) RoastJudgeClusterResult {
		return wf.ComputedOf(c, clusterCollect)
	})
	wf.Yield(failed, func(c wf.Ctx) RoastJudgeClusterResult {
		in := wf.InputOf[RoastJudgeClusterInput](c)
		return RoastJudgeClusterResult{
			ClusterID: in.ClusterID,
			Gaps:      []string{fmt.Sprintf("cluster %s file prep failed", in.ClusterID)},
		}
	})
	return wf.Typed[RoastJudgeClusterInput, RoastJudgeClusterResult](d).Def()
}
