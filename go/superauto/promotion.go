package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A legacy promoted list is a second, contradictory source of truth. Refuse it
// even when valid rows accompany it, rather than silently discarding it. Any
// other field the schema does not name is ignored.
func (o *promoOut) UnmarshalJSON(raw []byte) error {
	type output promoOut
	var decoded struct {
		output
		Promoted json.RawMessage `json:"promoted"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	if decoded.Promoted != nil {
		return fmt.Errorf(`json: unknown field "promoted": the legacy promoted list is not read; give each verdict in rows`)
	}
	*o = promoOut(decoded.output)
	return nil
}

type promoVerdict string
type promoTest string

const (
	promoLeaf       promoVerdict = "leaf"
	promoPromote    promoVerdict = "promote"
	promoSplit      promoVerdict = "split"
	promoNone       promoTest    = "none"
	promoSize       promoTest    = "size"
	promoQuestions  promoTest    = "open-questions"
	promoBottleneck promoTest    = "bottleneck"
)

type promoRow struct {
	Obligation *Obligation  `json:"obligation,omitempty"`
	Size       *TaskSize    `json:"size,omitempty"`
	ID         string       `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000"`
	Verdict    promoVerdict `json:"verdict"`
	Test       promoTest    `json:"test"`
	Reason     string       `json:"reason" maxlen:"1400"`
	Artifact   string       `json:"artifact,omitempty" maxlen:"1000"`
	Remainder  string       `json:"remainder,omitempty" maxlen:"1000"`
}

func promotionEnums(d *wf.Def) {
	wf.NewEnum(d, "promotion-verdict", promoLeaf, promoPromote, promoSplit)
	wf.NewEnum(d, "promotion-test", promoNone, promoSize, promoQuestions, promoBottleneck)
}

func promotionDecision(o promoOut) applyOut {
	var out applyOut
	for _, row := range o.Rows {
		if row.Verdict == promoPromote {
			out.Promoted = append(out.Promoted, row.ID)
		}
		out.Split = out.Split || row.Verdict == promoSplit
	}
	return out
}

func validatePromotionRows(o promoOut, tree gateTree, parent string) error {
	var expected []string
	for _, b := range tree.Beads {
		if b.Parent == parent && b.open() {
			expected = append(expected, b.ID)
		}
	}
	slices.Sort(expected)
	fail := func(reason string) error {
		return fmt.Errorf("promotion verdicts: %s; expected direct child ids: %s", reason, jsonList(expected))
	}
	seen := map[string]bool{}
	for _, row := range o.Rows {
		if seen[row.ID] || !slices.Contains(expected, row.ID) {
			return fail("duplicate or unexpected id " + row.ID)
		}
		seen[row.ID] = true
		for _, b := range tree.Beads {
			if b.ID == row.ID && structuralKind(b) != "" && row.Verdict != promoLeaf {
				return fail("structural child must remain a leaf: " + row.ID)
			}
			if b.ID == row.ID {
				if err := importRootCorrection(b, row); err != nil {
					return fail(err.Error())
				}
			}
		}
		if strings.TrimSpace(row.Reason) == "" {
			return fail("missing reason for " + row.ID)
		}
		switch row.Verdict {
		case promoLeaf:
			if row.Test != promoNone {
				return fail("leaf needs test none: " + row.ID)
			}
		case promoPromote:
			if row.Test != promoSize && row.Test != promoQuestions {
				return fail("promote needs test size or open-questions: " + row.ID)
			}
		case promoSplit:
			if row.Test != promoBottleneck || strings.TrimSpace(row.Artifact) == "" || strings.TrimSpace(row.Remainder) == "" {
				return fail("split needs test bottleneck and both artifact and remainder: " + row.ID)
			}
		default:
			return fail("unknown verdict for " + row.ID)
		}
	}
	if len(seen) != len(expected) {
		return fail("missing verdict rows")
	}
	return nil
}

// The complete root tree still backs graph checks; only the review coverage
// selects the local parent. The parent is bound by the engine, not the answer.
const localPromotionTreeScript = gateTreeScript + ` | jq --arg reviewParent "$6" '. + {reviewParent: $reviewParent}'`

// importRootCorrection refuses a row's corrected size that lists files under
// one of the task's persisted import roots (sw-jamz): the root stands for its
// whole tree, so the correction keeps it in imports instead of enumerating
// it. A correction that drops a root without listing its files is the
// reviewer's to explain in its reason.
func importRootCorrection(b gateBead, row promoRow) error {
	if row.Size == nil || b.Size == nil {
		return nil
	}
	for _, file := range row.Size.Files {
		p, err := form.Parse[form.RepoPath](file)
		if err != nil {
			return fmt.Errorf("%s: the corrected size lists %q, which is not a repository path", row.ID, file)
		}
		for _, root := range b.Size.Imports {
			if underRoot(p, root) {
				return fmt.Errorf("%s: the corrected size lists %q under the declared import root %q; the root stands for its whole tree, so keep it in imports and list only the manifests the import changes", row.ID, file, root)
			}
		}
	}
	return nil
}
