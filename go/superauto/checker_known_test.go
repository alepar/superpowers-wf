package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

type checkerKnownFinding struct{ Entry, Kind, Site, Issue string }

func checkerFindingKey(entry, problem string) checkerKnownFinding {
	// A finding under a CheckConfig variant reads "variant <name>: <problem>";
	// the ratchet keys on the problem, whichever variant reached it.
	if text, ok := strings.CutPrefix(problem, "variant "); ok {
		if _, rest, ok := strings.Cut(text, ": "); ok {
			problem = rest
		}
	}
	if text, ok := strings.CutPrefix(problem, "fuzz: "); ok {
		site, _, _ := strings.Cut(text, " · ")
		kind, site, _ := strings.Cut(site, " ")
		return checkerKnownFinding{Entry: entry, Kind: kind, Site: site}
	}
	return checkerKnownFinding{Entry: entry, Kind: "calibration", Site: problem}
}

func checkerKnownFindings(t *testing.T) []checkerKnownFinding {
	t.Helper()
	raw, err := os.ReadFile("testdata/checker/known-findings.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []checkerKnownFinding
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	entries := map[string]bool{}
	for _, r := range Registrations() {
		entries[r.Def.Name()] = true
	}
	seen := map[checkerKnownFinding]bool{}
	for _, row := range rows {
		key := row
		key.Issue = ""
		if !entries[row.Entry] || row.Kind == "" || row.Site == "" || (!strings.HasPrefix(row.Issue, "spw-") && !strings.HasPrefix(row.Issue, "sw-")) || seen[key] {
			t.Fatalf("invalid or duplicate known finding: %+v", row)
		}
		seen[key] = true
	}
	return rows
}

func checkerFindingChanges(entry string, problems []string, known []checkerKnownFinding) []string {
	expected := map[checkerKnownFinding]string{}
	for _, row := range known {
		if row.Entry == entry {
			key := row
			key.Issue = ""
			expected[key] = row.Issue
		}
	}
	seen := map[checkerKnownFinding]bool{}
	var changes []string
	for _, problem := range problems {
		key := checkerFindingKey(entry, problem)
		seen[key] = true
		if _, ok := expected[key]; !ok {
			changes = append(changes, "new real finding: "+problem)
		}
	}
	for _, row := range known {
		if row.Entry != entry {
			continue
		}
		key := row
		key.Issue = ""
		if !seen[key] {
			changes = append(changes, fmt.Sprintf("resolved known finding: remove %s %s (%s)", row.Kind, row.Site, row.Issue))
		}
	}
	return changes
}

func TestCheckerKnownFindingsRatchet(t *testing.T) {
	t.Parallel()
	known := []checkerKnownFinding{{Entry: "entry", Kind: "liveness", Site: "child/Work", Issue: "spw-test"}}
	for _, tc := range []struct {
		name     string
		problems []string
		want     int
	}{
		{"same", []string{"fuzz: liveness child/Work · stopped · seed 0"}, 0},
		{"new site", []string{"fuzz: liveness child/Other · stopped · seed 0"}, 2},
		{"new kind", []string{"fuzz: fixture-gap child/Work · missing read · seed 0"}, 2},
		{"resolved", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkerFindingChanges("entry", tc.problems, known); len(got) != tc.want {
				t.Fatalf("changes %v, want %d", got, tc.want)
			}
		})
	}
}
