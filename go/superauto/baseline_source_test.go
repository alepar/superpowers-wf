package superauto

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

const r17KettleFuel = "Reaching Pell is not enough: the lantern has nothing left to burn, and the only thing that can\nlight it is the *Kettle* itself, her way out."

// The citation IDs were matched to the original launch text, independently of the splitter.
func r17BaselineCandidate(t *testing.T, kettleRow string) (string, string) {
	t.Helper()
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("testdata", "baseline-source", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	idea := read("r17-idea.md")
	legacy := read("r17-original-rows.md")
	var spec strings.Builder
	spec.WriteString("# Lanternfall\n\n## Goal\n\nLanternfall.\n\n## Requirement baseline\n\nSource: run input\n\n### Human request\n\n")
	for _, line := range strings.Split(strings.TrimSuffix(idea, "\n"), "\n") {
		fmt.Fprintln(&spec, "> "+line)
	}
	spec.WriteString("\n### Requirements\n\n")
	var row strings.Builder
	var index int
	citations := []string{"SRC-32, SRC-33", "SRC-34", "SRC-35", "SRC-36", "SRC-37", "SRC-38"}
	for line := range strings.SplitSeq(legacy, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if row.Len() > 0 {
			row.WriteByte(' ')
		}
		row.WriteString(strings.TrimSpace(line))
		if strings.Contains(line, " · source: ") {
			fmt.Fprintf(&spec, "%s · cites: %s\n", row.String(), citations[index])
			row.Reset()
			index++
		}
	}
	spec.WriteString(kettleRow)
	spec.WriteString("\n### Source spans without requirements\n\n")
	for id := 1; id <= 31; id++ {
		if id != 28 {
			fmt.Fprintf(&spec, "- SRC-%d · Accounted for separately in this fixture to isolate the Kettle regression.\n", id)
		}
	}
	spec.WriteString("\n### Human scope changes\n\n- none\n")
	return idea, spec.String()
}

func r17BaselineSubmission(t *testing.T, kettleRows string, afterFreeze ...func(string)) (*harness, wf.RunID, *wftest.World, map[string]any, string, string) {
	t.Helper()
	idea, spec := r17BaselineCandidate(t, kettleRows)
	return baselineSubmissionFixture(t, idea, spec, afterFreeze...)
}

func baselineSubmissionFixture(t *testing.T, idea, spec string, afterFreeze ...func(string)) (*harness, wf.RunID, *wftest.World, map[string]any, string, string) {
	t.Helper()
	repo := preflightReadyRepo(t, "integration")
	relative := strings.ReplaceAll(SpecPath, "{slug}", "demo")
	path := filepath.Join(repo, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	git := &gitTaskRun{t: t}
	git.git(repo, "add", "--", relative)
	git.git(repo, "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-m", "r17 baseline")
	head := git.git(repo, "rev-parse", "HEAD")

	d := designHarness("", func(in DesignInput) DesignInput {
		in.Goal = idea
		in.IntegrationWorktree = repo
		return in
	})
	w := designWorld()
	wftest.OnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if !isArgvRead(d, baselineSpecReadScript) && !isArgvRead(d, baselineDeliveryCommand) {
			return nil, false
		}
		raw, err := shell.Runtime(shell.Config{}).Read(repo, d)
		if err != nil {
			t.Fatalf("read baseline spec: %v", err)
		}
		return raw, true
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		argv := argvOf(e)
		if e.Adapter != "shell" || len(argv) < 5 || argv[3] != "freeze-baseline-spec-v1" {
			return
		}
		raw, err := shell.Runtime(shell.Config{}).Apply(repo, e)
		if err != nil {
			t.Fatalf("freeze baseline spec: %v", err)
		}
		var result shell.Result
		if err := json.Unmarshal(raw, &result); err != nil || result.Exit != 0 {
			t.Fatalf("freeze baseline spec: %v, %+v", err, result)
		}
		frozen, err := os.ReadFile(argv[4])
		if err != nil || string(frozen) != spec {
			t.Fatalf("frozen spec did not preserve committed bytes: %v", err)
		}
		for _, after := range afterFreeze {
			after(argv[4])
		}
	})
	h := newHarness(t, d, skillsRootFor(t), w)
	run := h.run(d, map[string]string{
		measurementExecutableParam: "/super", "slug": "demo", "workdir": repo,
		"runTag": "r17", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "",
	})
	out := map[string]any{
		"spec": Spec{Goal: "Lanternfall."}, "baselineCommit": head,
		"baselineSpecSHA256":   fmt.Sprintf("%x", sha256.Sum256([]byte(spec))),
		"baselineLaunchSHA256": baselineLaunchIdentity(spec),
	}
	return h, run, w, out, path, spec
}

func TestR17RootBrainstormRefusesUncitedKettleFuel(t *testing.T) {
	t.Parallel()
	h, run, w, out, _, _ := r17BaselineSubmission(t, "")
	open := refuseOpenAt(t, h, run, "RootBrainstorm", out, "SRC-28")
	res, refused := submitAt(t, h, run, "RootBrainstorm", out)
	if refused.Attempt != open.Attempt {
		t.Fatalf("validate spent attempt %d before done attempt %d", open.Attempt, refused.Attempt)
	}
	if res.Class != wf.Refused {
		t.Fatalf("RootBrainstorm accepted baseline without a Kettle-only row: %+v", res)
	}
	if got := strings.Join(res.Refusal, "\n"); !strings.Contains(got, "SRC-28") || !strings.Contains(got, "the only thing that can") {
		t.Errorf("refusal does not locate the wrapped Kettle sentence: %s", got)
	}
	second, attempt := submitAt(t, h, run, "RootBrainstorm", out)
	if second.Class != wf.Refused || attempt.Attempt != 2 {
		t.Fatalf("second attempt = %d, result %+v", attempt.Attempt, second)
	}
	h.next(run)
	if st := h.status(run); st.Outcome != wf.Stopped {
		t.Fatalf("exhaustion left run %+v", st)
	}
	if slices.ContainsFunc(wftest.Applied(w), func(e wf.ExternalEffect) bool { return e.Adapter == "bd" && e.Op == "create" }) {
		t.Fatal("RootBrainstorm created the root before checking coverage")
	}
}

const r17CoveredKettle = "- B7 · \"the lantern has nothing left to burn\" · source: run input · cites: SRC-28\n" +
	"- B8 · \"the only thing that can light it is the *Kettle* itself\" · source: run input · cites: SRC-28\n"

func TestR17RootBrainstormChecksDeliveredBytesAndAcceptsCompleteBaseline(t *testing.T) {
	t.Parallel()
	h, run, w, out, path, spec := r17BaselineSubmission(t, r17CoveredKettle)
	if err := os.WriteFile(path, []byte(spec+"\nDirty copy.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refuseOpenAt(t, h, run, "RootBrainstorm", out, "delivered root spec differs")
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	res, in := submitAt(t, h, run, "RootBrainstorm", out)
	if res.Class != wf.Accepted || in.Attempt != 1 {
		t.Fatalf("complete committed candidate = %+v, attempt %d", res, in.Attempt)
	}
	next := h.next(run)
	if !slices.ContainsFunc(next, func(i wf.Instruction) bool { return strings.HasSuffix(i.State, "/Decompose") || i.State == "Decompose" }) {
		t.Fatalf("complete baseline did not advance to decomposition: %+v", h.status(run))
	}
	effects := wftest.Applied(w)
	frozen := slices.IndexFunc(effects, func(e wf.ExternalEffect) bool {
		argv := argvOf(e)
		return len(argv) > 3 && argv[3] == "freeze-baseline-spec-v1"
	})
	create := slices.IndexFunc(effects, func(e wf.ExternalEffect) bool { return e.Adapter == "bd" && e.Op == "create" })
	if frozen < 0 || create < 0 || frozen >= create {
		t.Fatalf("frozen spec must precede root creation: freeze %d, create %d", frozen, create)
	}
	if ids := acceptedRequirementIDs(spec); !slices.Contains(ids, "B8") {
		t.Fatalf("new Kettle outcome is absent from the accepted index: %v", ids)
	}
}

func TestBaselineSourceSpanBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, goal string
		want       []string
	}{
		{"CJK", "対応は必須。監査記録も残す。", []string{"対応は必須。", "監査記録も残す。"}},
		{"CRLF, quotes and list wrap", "> - The log wraps\r\n> over a line. Use one file.\r\n> 2. Audit it.\r\n\r\nDone",
			[]string{"> - The log wraps\r\n> over a line.", "Use one file.", "> 2. Audit it.", "Done"}},
		{"closing punctuation", "First “quote!”\u00a0Then finish.", []string{"First “quote!”", "Then finish."}},
		{"abbreviation", "Dr. Vale runs it.", []string{"Dr.", "Vale runs it."}},
		{"leading inline triple backticks", "\x60\x60\x60keep\x60\x60\x60 must remain supported.", []string{"\x60\x60\x60keep\x60\x60\x60 must remain supported."}},
		{"inline code", "Use `one. two`. Keep an unclosed ` token. Finish.",
			[]string{"Use `one. two`.", "Keep an unclosed ` token.", "Finish."}},
		{"nested and unclosed fence", ">   ````text\n>   ```\n>   code with content.\n>   ````\n  ~~~\n  Preserve the rest.",
			[]string{">   ```", ">   code with content.", "Preserve the rest."}},
		{"punctuation free", strings.Repeat("監査記録", 1800), []string{strings.Repeat("監査記録", 1800)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, span := range baselineSourceSpans(tc.goal) {
				got = append(got, span.text(tc.goal))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("split returned %q, want %q", got, tc.want)
			}
			prepared, err := prepareBaselineSource(DesignInput{Goal: tc.goal})
			if err != nil || prepared.Count != len(tc.want) || prepared.SHA256 != baselineDigest(tc.goal) {
				t.Fatalf("issue source = %+v, %v", prepared, err)
			}
		})
	}
}

func TestBaselineSourcePagesDoNotTruncateLongSpan(t *testing.T) {
	t.Parallel()
	goal := strings.Repeat("監査記録", 1800)
	path := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(path, []byte(goal), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"spans", path, baselineDigest(goal)}
	var collected strings.Builder
	for range 10 {
		var page strings.Builder
		if err := baselineSourceCommand(args, &page); err != nil {
			t.Fatal(err)
		}
		if page.Len() > baselinePageLimit || !utf8.ValidString(page.String()) {
			t.Fatalf("invalid page of %d bytes", page.Len())
		}
		chunk, next, more := strings.Cut(page.String(), "\n\nNext page offset ")
		collected.WriteString(chunk)
		if !more {
			want := fmt.Sprintf("SRC-1 bytes 0..%d\n%s\n\n", len(goal), goal)
			if collected.String() != want {
				t.Fatalf("paged span differs from the original")
			}
			return
		}
		args = append(args[:3], strings.TrimSpace(next))
	}
	t.Fatal("span did not terminate across pages")
}

func TestR17BaselineScopeIDsAndPartialAttestation(t *testing.T) {
	t.Parallel()
	idea, spec := r17BaselineCandidate(t, "- B7 · \"the lantern has nothing left to burn\" · source: run input · cites: SRC-28\n")
	result := accountBaselineSource(idea, spec)
	if len(result.Missing)+len(result.Problems) != 0 {
		t.Fatalf("partial meaning is outside the citation check: %+v", result)
	}
	// The existing human approval path adds this recorded row only after
	// the initial baseline has been admitted.
	recorded := strings.Replace(spec, "### Human scope changes\n\n- none",
		"### Human scope changes\n\n- S1 · 2026-11-03 · \"three retries are enough on mobile\" · source: planning session · affects: B1\n- S2 · Person invented an exception.", 1)
	rows := requirementBaselineRows(recorded)
	if got := acceptedRequirementIDs(recorded); !slices.Equal(got, []string{"B1", "B2", "B3", "B4", "B5", "B6", "B7"}) {
		t.Errorf("accepted requirement IDs = %v", got)
	}
	if len(rows) != 8 || rows[7].ID != "S1" || strings.Contains(rows[6].Text, "SRC") {
		t.Fatalf("source metadata entered the authority index: %+v", rows)
	}
}

func TestBaselineTransportLimitRejectsWholeInput(t *testing.T) {
	t.Parallel()
	tooLong := strings.Repeat("x", baselineGoalLimit+1)
	if prepared, err := prepareBaselineSource(DesignInput{Goal: tooLong}); err == nil || prepared.Count != 0 {
		t.Fatalf("prepare parsed an oversized goal: %+v, %v", prepared, err)
	}
	if text, err := readBaselineBytes(strings.NewReader(tooLong), "source", baselineGoalLimit); err == nil || text != "" {
		t.Fatalf("paged read returned data from an oversized goal: %d bytes, %v", len(text), err)
	}
	if err := checkBaselineDelivery(shell.Result{Exit: 3, Stderr: "Root spec exceeds the transport limit"}, ""); !errors.Is(err, wf.ErrUnavailable) {
		t.Fatalf("transport error would spend a correction attempt: %v", err)
	}
}

func TestBaselineExhaustionIsVisibleAtBothEntries(t *testing.T) {
	t.Parallel()
	for _, registration := range Registrations() {
		entry := registration.Def.Name()
		if entry != EntrySuperAuto && entry != EntrySuperDesign {
			continue
		}
		t.Run(entry, func(t *testing.T) {
			wrong := checkerRootBrainstorm("demo goal")
			wrong.BaselineSpecSHA256 = strings.Repeat("0", 64)
			output := marshalCheckerExample(wrong)
			result := wftest.Fuzz(registeredCheckerFactory(t, registration), wftest.FuzzConfig{
				MaxSteps: 8,
				Prefix: []wftest.FuzzAction{
					{State: "RootBrainstorm", Kind: wftest.FuzzSubmit, Output: output},
					{State: "RootBrainstorm", Kind: wftest.FuzzSubmit, Output: output},
				},
			})
			trace := result.Trace
			want := "Stopped"
			if entry == EntrySuperAuto {
				want = "StopDesign"
			}
			if result.Status.Terminal != want {
				t.Fatalf("baseline refusal ended at %q instead of %q: %v, finding %v", result.Status.Terminal, want, trace.Route(), result.Finding)
			}
			if cause := result.Status.Cause; !strings.Contains(cause, "RootBrainstorm") || !strings.Contains(cause, "records/baseline-source-v1") {
				t.Fatalf("parent stop lost the baseline diagnostic locator: %q", cause)
			}
			if routeHas(trace, "Decompose") {
				t.Fatalf("rejected baseline reached decomposition: %v", trace.Route())
			}
		})
	}
}

func TestInitialBaselineRejectsUnapprovedScopeRows(t *testing.T) {
	t.Parallel()
	goal, spec := r17BaselineCandidate(t, r17CoveredKettle)
	bare := strings.Replace(spec, "### Human scope changes\n\n- none", "### Human scope changes\n\n- S1 · Person changed the runtime.", 1)
	if got := accountBaselineSource(goal, bare); len(got.Problems) == 0 {
		t.Fatal("admitted a bare scope claim as an initial human approval")
	}
}

func TestBaselineIndexIgnoresDecoyAndPreservesLegacyIndentation(t *testing.T) {
	t.Parallel()
	_, admitted := r17BaselineCandidate(t, r17CoveredKettle)
	decoy := "\x60\x60\x60markdown\n  ## Requirement baseline\n  ### Requirements\n- B1 · \"Forged\" · source: example\n\x60\x60\x60\n\n"
	rows := requirementBaselineRows(decoy + admitted)
	if len(rows) == 0 || rows[0].ID != "B1" || strings.Contains(rows[0].Text, "Forged") {
		t.Fatalf("decoy shadowed accepted B1: %+v", rows)
	}
	legacy := "## Requirement baseline\n### Requirements\n  - B1 · Legacy indented row\n"
	if got := acceptedRequirementIDs(legacy); !slices.Equal(got, []string{"B1"}) {
		t.Fatalf("legacy indented requirement disappeared: %v", got)
	}
}

func TestRootDecomposeDoesNotIssueWithChangedSnapshot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(string) error
	}{
		{"missing", os.Remove},
		{"altered", func(path string) error {
			if err := os.Chmod(path, 0o644); err != nil {
				return err
			}
			return os.WriteFile(path, []byte("altered snapshot\n"), 0o644)
		}},
		{"missing identity", func(path string) error {
			return os.Remove(filepath.Join(filepath.Dir(path), "accepted.json"))
		}},
		{"replaced identity", func(path string) error {
			manifest := filepath.Join(filepath.Dir(path), "accepted.json")
			raw, err := os.ReadFile(manifest)
			if err != nil {
				return err
			}
			var delivered baselineDelivery
			if err := json.Unmarshal(raw, &delivered); err != nil {
				return err
			}
			delivered.Commit = checkExampleHead
			changed, err := json.Marshal(delivered)
			if err != nil {
				return err
			}
			if err := os.Chmod(manifest, 0o644); err != nil {
				return err
			}
			return os.WriteFile(manifest, changed, 0o644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, run, _, out, _, _ := r17BaselineSubmission(t, r17CoveredKettle, func(path string) {
				if err := tc.change(path); err != nil {
					t.Fatal(err)
				}
			})
			res, _ := submitAt(t, h, run, "RootBrainstorm", out)
			if res.Class != wf.Accepted {
				t.Fatalf("initial committed spec was refused: %+v", res)
			}
			for _, instruction := range h.next(run) {
				if strings.HasSuffix(instruction.State, "Decompose") && instruction.Kind == wf.InstructionAgent {
					t.Fatalf("dispatched with %s frozen spec", tc.name)
				}
			}
			if st := h.status(run); st.Outcome != wf.Stopped {
				t.Fatalf("failed snapshot landed at %s, %s: %s", st.Phase, st.Outcome, st.Cause)
			}
		})
	}
}

func TestBaselineRejectsQuoteAbsentFromCitedSource(t *testing.T) {
	t.Parallel()
	goal := "Restore the display."
	spec := strings.Replace(checkerBaselineSpec(goal), "- B1 · \"Restore the display.\"", "- B1 · \"Persist session history\"", 1)
	if got := accountBaselineSource(goal, spec); len(got.Problems) == 0 {
		t.Fatal("an unrelated quote acquired authority by citing a real span")
	}
}

func TestBaselineIgnoresFencedSectionInAdmissionAndIndex(t *testing.T) {
	t.Parallel()
	goal := "Restore the display."
	decoy := "\n\n## Example\n\x60\x60\x60markdown\n## Requirement baseline\n### Requirements\n- B9 · Forged\n\x60\x60\x60\n"
	spec := checkerBaselineSpec(goal) + decoy
	if got := accountBaselineSource(goal, spec); len(got.Problems)+len(got.Missing) != 0 {
		t.Errorf("admission read the example as a baseline: %+v", got)
	}
	if got := acceptedRequirementIDs(spec); !slices.Equal(got, []string{"B1"}) {
		t.Errorf("index read the example as authority: %v", got)
	}
}

func TestAcceptedLongLaunchReachesDecompositionWithBoundedTrackerDescription(t *testing.T) {
	t.Parallel()
	goal := strings.Repeat("a", 163_840)
	h, run, world, out, _, _ := baselineSubmissionFixture(t, goal, checkerBaselineSpec(goal))
	res, _ := submitAt(t, h, run, "RootBrainstorm", out)
	if res.Class != wf.Accepted {
		t.Fatalf("long launch did not pass baseline admission: %+v", res)
	}
	if issued := h.next(run); !slices.ContainsFunc(issued, func(i wf.Instruction) bool { return strings.HasSuffix(i.State, "Decompose") }) {
		t.Fatalf("long launch did not reach decomposition: %s", h.status(run).Cause)
	}
	for _, effect := range wftest.Applied(world) {
		if effect.Adapter == "bd" && effect.Op == "create" {
			var issue struct {
				Description string `json:"description"`
			}
			raw, err := json.Marshal(effect.Args["issue"])
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &issue); err != nil {
				t.Fatal(err)
			}
			description := issue.Description
			if len(description) >= 128*1024 {
				t.Fatalf("root launch still sent a %d-byte single tracker argument", len(description))
			}
			if !strings.Contains(description, "baseline-source-v1") {
				t.Errorf("tracker description has no full-source locator: %q", description)
			}
			return
		}
	}
	t.Fatal("root was never filed")
}

func TestBaselinePreparationFailuresNameTheirPhase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		goal string
		want string
	}{
		{"oversize", strings.Repeat("x", baselineGoalLimit+1), "262144 bytes"},
		{"publish", "A short goal.", "records/baseline-source-v1/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := designHarness("", func(in DesignInput) DesignInput {
				in.Goal = tc.goal
				return in
			})
			w := designWorld()
			if tc.name == "publish" {
				wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
					if strings.HasPrefix(fmt.Sprint(e.Key), "baseline-source-v1/") {
						return "could not publish records/baseline-source-v1/source.txt"
					}
					return ""
				})
			}
			h := newHarness(t, d, skillsRootFor(t), w)
			run := h.run(d, map[string]string{
				"slug": "demo", "records": "/records", "workdir": "/wt",
				measurementExecutableParam: "/super", NetworkParam: "available",
			})
			for _, instruction := range h.next(run) {
				if instruction.Kind == wf.InstructionAgent {
					t.Fatalf("preparation failure offered %s", instruction.State)
				}
			}
			st := h.status(run)
			if st.Outcome != wf.Stopped || !strings.Contains(st.Cause, "PrepareBaselineSource") || !strings.Contains(st.Cause, tc.want) {
				t.Fatalf("preparation stop = %s: %s", st.Outcome, st.Cause)
			}
		})
	}
}
