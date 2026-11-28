package superauto

import (
	"encoding/base64"
	"encoding/json"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"testing"
)

func TestTrackerReviewStampFollowsWriter(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w)
	desc := wf.ObservationDesc{Adapter: "shell", Op: "run", Args: map[string]any{"argv": []string{"bash", "-c", "stamp", "review-stamp", "/records/final-review.md"}, "dir": "/wt"}}
	stamp := func() string {
		raw, err := w.Read("", desc)
		if err != nil {
			t.Fatal(err)
		}
		var r wf.RunResult
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		return r.Stdout
	}
	before := stamp()
	if got := stamp(); got != before {
		t.Fatal("a read changed the stamp without a write")
	}
	effect := wf.ExternalEffect{Adapter: "shell", Op: "run", Args: map[string]any{"argv": []string{"bash", "-c", reportViewWriteScript, "final-review", "/records/final-review.md", "/records/final-review.view.json", formatMarkerAsset, "/records/"}, "dir": "/wt", "stdin": base64.StdEncoding.EncodeToString([]byte("{}\nreview body"))}}
	if _, err := w.Apply("", effect); err != nil {
		t.Fatal(err)
	}
	after := stamp()
	if after == before {
		t.Fatal("review writer did not change its stamp")
	}
	if got := stamp(); got != after {
		t.Fatal("unchanged review bytes changed the stamp")
	}
	if _, err := w.Apply("", effect); err != nil {
		t.Fatal(err)
	}
	if got := stamp(); got == after {
		t.Fatal("identical rewrite did not change its metadata stamp")
	}
}
