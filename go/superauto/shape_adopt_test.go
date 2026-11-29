package superauto

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func journalReplay(t *testing.T, records []wf.JournalRecord) wf.Journal {
	t.Helper()
	j := wf.MemJournal()
	unlock, err := j.Lock(records[0].Run)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, record := range records {
		if err := j.Append(record); err != nil {
			t.Fatal(err)
		}
	}
	return j
}

// openReplayBehavior first checks the actual recording against the candidate,
// then exercises the recorded branch in a separate synthetic journal. It
// updates known descriptors and the saved redesign hold inputs in the copy.
// The historical replay itself remains pinned.
func openReplayBehavior(t *testing.T, records []wf.JournalRecord, adapters *wf.Adapters,
	opts wf.EngineOptions, pinReason string) (wf.Journal, wf.Executor) {
	t.Helper()
	j := journalReplay(t, records)
	e := wf.NewEngine(j, adapters, opts)
	if pinReason == "" {
		return j, e
	}
	run := records[0].Run
	if _, err := e.Status(run); !errors.Is(err, wf.ErrDefChanged) ||
		!strings.Contains(err.Error(), "states do not all carry over") || !strings.Contains(err.Error(), pinReason) {
		t.Fatalf("historical journal must stay pinned because of %q: %v", pinReason, err)
	}
	unlock, err := j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	after, err := j.Records(run)
	unlock()
	if err != nil || !reflect.DeepEqual(after, records) {
		t.Fatalf("failed adoption changed the historical journal: %d records, want unchanged %d, err=%v", len(after), len(records), err)
	}

	var start map[string]json.RawMessage
	if err := json.Unmarshal(records[0].Data, &start); err != nil {
		t.Fatal(err)
	}
	var shape map[string]string
	if err := json.Unmarshal(start["Shape"], &shape); err != nil {
		t.Fatal(err)
	}
	legacyRedesignHold := string(start["Def"]) == `"redesign-harness"` && shape["redesign-cycle/SpecsCommitted"] == "compute bool"
	const taskResult = "superauto.TaskResult{Status superauto.TaskStatus; Head string; "
	const resultDisputes = "Disputes []superauto.codeDispute"
	const resultLanding = "Base string; Review superauto.TaskLandingReview; "
	const resultConflict = "; RequirementConflict *superauto.requirementConflict}"
	addFields := strings.NewReplacer(
		"; Delta []string; Source superauto.Source}", "; Delta []string; Cycle *superauto.RoastCycle; Source superauto.Source}",
		"; Findings wf.Ref[github.com/alepar/superpowers-wf/go/superauto.FindingsLedger]; Disposition superauto.FindingDisposition; ReviewInputsUnavailable string}",
		"; Findings wf.Ref[github.com/alepar/superpowers-wf/go/superauto.FindingsLedger]; ReviewedHead string; Disposition superauto.FindingDisposition; RoundFindings []superauto.RoundFinding; ReviewInputsUnavailable string}",
		"; Amend wf.Ref[github.com/alepar/superpowers-wf/go/superauto.AmendRecord]; AmendRounds int}",
		"; Amend wf.Ref[github.com/alepar/superpowers-wf/go/superauto.AmendRecord]; Base string; Head string; AmendRounds int; Uncommitted string; Filed []string; Reopened string}",
		"; Measurement *superauto.SuiteMeasurement; ReviewVerdict string", "; Measurement *superauto.SuiteMeasurement; Landings []superauto.TaskLanding; ReviewVerdict string",
		taskResult+resultDisputes+"}", taskResult+resultLanding+resultDisputes+resultConflict,
		taskResult+resultLanding+resultDisputes+"}", taskResult+resultLanding+resultDisputes+resultConflict,
		"superauto.CodeResult{Outcome superauto.CodeOutcome", "superauto.CodeResult{ConflictSummary string; Outcome superauto.CodeOutcome",
		"superauto.RedesignInput{Loop superauto.LoopKind", "superauto.RedesignInput{Conflict *superauto.ConflictAmendment; Loop superauto.LoopKind",
		"superauto.RedesignResult{Outcome superauto.RedesignOutcome", "superauto.RedesignResult{ConflictVerified bool; Outcome superauto.RedesignOutcome",
	)
	for state, descriptor := range shape {
		if state == "redesign-cycle/SpecsCommitted" && descriptor == "compute bool" {
			shape[state] = "compute string"
			continue
		}
		shape[state] = addFields.Replace(descriptor)
	}
	if start["Shape"], err = json.Marshal(shape); err != nil {
		t.Fatal(err)
	}
	derived := slices.Clone(records)
	if derived[0].Data, err = json.Marshal(start); err != nil {
		t.Fatal(err)
	}
	if legacyRedesignHold {
		for i, record := range derived {
			if record.Kind != wf.JournalAccepted || (record.State != "AmendItems" && record.State != "SpecsCommitted") {
				continue
			}
			var data wf.AcceptedData
			if err := json.Unmarshal(record.Data, &data); err != nil {
				t.Fatal(err)
			}
			// The hold fixtures are for the first design amendment and
			// recorded head-after in their SpecsCommitted git observation.
			if record.State == "SpecsCommitted" {
				data.Output = json.RawMessage(`"head-after"`)
			} else {
				var items amendItemsOut
				if err := json.Unmarshal(data.Output, &items); err != nil {
					t.Fatal(err)
				}
				items.RecordStem, items.BeadLabel, items.EffectPart = "amend-design-1", "sp:redesign-design-1", "1"
				if data.Output, err = json.Marshal(items); err != nil {
					t.Fatal(err)
				}
			}
			if derived[i].Data, err = json.Marshal(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	j = journalReplay(t, derived)
	return j, wf.NewEngine(j, adapters, opts)
}

// adoptableShape checks that a run whose run_started recorded the shape was
// can be adopted (next --adopt, no Migration) onto a definition whose shape
// is now: every recorded entry is still there, with the same kind and type,
// under its name as an adoption carries it over. An engine with stable state
// names renames a state an older engine recorded under its legacy name
// (Ident·N] for a generic marker over a local type: the %T string cut after
// its last '.') to the one state of the same definition whose marker's last
// type argument is Ident, nested as deep; the rename keeps the recorded kind
// and type, and is one to one. On an engine that still records legacy names
// nothing is renamed and the check is the literal one. It returns the
// entries now has that no recorded entry became, and each recorded entry an
// adoption would refuse.
func adoptableShape(was, now map[string]string) (added, problems []string) {
	errorf := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	became := map[string]string{} // now key -> the recorded key it carries
	for key, shape := range was {
		if got, ok := now[key]; ok {
			if got != shape {
				errorf("%s: recorded %q, now %q", key, shape, got)
			}
			became[key] = key
			continue
		}
		to, ok := legacyRename(key, was, now)
		switch {
		case !ok:
			errorf("%s: recorded %q, now absent and no state carries it over", key, shape)
		case now[to] != shape:
			errorf("%s: recorded %q, carried over to %s, which is %q", key, shape, to, now[to])
		case became[to] != "":
			errorf("%s and %s would both become %s", became[to], key, to)
		default:
			became[to] = key
		}
	}
	for key := range now {
		if became[key] == "" {
			added = append(added, key)
		}
	}
	slices.Sort(added)
	slices.Sort(problems)
	return added, problems
}

// withoutRetiredFeedback is a recorded shape less the finish's
// upstream-feedback states, removed by the user's ruling (2026-11-19: runs
// draft no upstream feedback). The engine's adoption requires only the states
// a run is at or visited, and the recorded journals these checks adopt never
// reached the finish, so they still adopt; the literal shape check drops them.
func withoutRetiredFeedback(shape map[string]string) map[string]string {
	out := maps.Clone(shape)
	for _, k := range RetiredFeedbackStates {
		delete(out, k)
	}
	// sw-m0jk step 1 retired super-roast/RoastAssembleText (replaced by
	// binding assembler-prompt.md directly on RoastAssembler).
	delete(out, "super-roast/RoastAssembleText")
	return out
}

// legacyRename is the state a recorded legacy-named key is adopted as: the
// one key of now, under the same definition and not itself recorded, that
// ends in "[" + Ident followed by as many closing brackets as the legacy name
// had. ok is false for a key not in the legacy form, or with no such state or
// several.
func legacyRename(key string, was, now map[string]string) (string, bool) {
	slash := strings.LastIndex(key, "/")
	def, name := key[:slash+1], key[slash+1:]
	if strings.Contains(name, "[") || !strings.HasSuffix(name, "]") {
		return "", false
	}
	ident := strings.TrimRight(name, "]")
	brackets := name[len(ident):]
	if i := strings.Index(ident, "·"); i >= 0 {
		ident = ident[:i]
	}
	var found []string
	for k := range now {
		if _, recorded := was[k]; recorded || !strings.HasPrefix(k, def) || strings.Contains(k[len(def):], "/") {
			continue
		}
		if strings.HasSuffix(k, "["+ident+brackets) {
			found = append(found, k)
		}
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}

func TestAdoptableShapeCarriesLegacyNames(t *testing.T) {
	t.Parallel()
	was := map[string]string{"c/": "Start", "c/Start": "agent out", "c/Drained·19]": "compute persisted", "c/Nested·3]]": "compute persisted"}
	now := map[string]string{"c/": "Start", "c/Start": "agent out", "c/write[Drained]": "compute persisted", "c/wrap[inner[Nested]]": "compute persisted", "c/flat[Nested]": "compute persisted", "c/New": "agent out"}
	added, problems := adoptableShape(was, now)
	if len(problems) != 0 || !slices.Equal(added, []string{"c/New", "c/flat[Nested]"}) {
		t.Fatalf("added %v, problems %v; want the legacy names carried over (nesting kept) and only New and flat added", added, problems)
	}
	for name, now := range map[string]map[string]string{
		"a changed kind": {"c/": "Start", "c/Start": "agent out", "c/write[Drained]": "agent out", "c/wrap[inner[Nested]]": "compute persisted"},
		"two candidates": {"c/": "Start", "c/Start": "agent out", "c/write[Drained]": "compute persisted", "c/read[Drained]": "compute persisted", "c/wrap[inner[Nested]]": "compute persisted"},
		"no candidate":   {"c/": "Start", "c/Start": "agent out", "c/wrap[inner[Nested]]": "compute persisted"},
	} {
		if _, problems := adoptableShape(was, now); len(problems) != 1 || !strings.Contains(problems[0], "Drained·19]") {
			t.Errorf("%s: problems %v, want Drained·19] refused", name, problems)
		}
	}
	two := map[string]string{"c/Item·1]": "compute x", "c/Item·2]": "compute x"}
	if _, problems := adoptableShape(two, map[string]string{"c/one[Item]": "compute x"}); len(problems) != 1 || !strings.Contains(problems[0], "both become") {
		t.Errorf("two onto one: problems %v, want refused", problems)
	}
}
