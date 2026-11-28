package superauto

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

func TestBeadSPData(t *testing.T) {
	t.Parallel()
	rec := spData{Kind: spKindFix, Covers: []string{"[Nit] a.go:1 | b, c"}, Entry: &spEntry{Ref: "aaaaaaaaaaaa", Seq: 2}}
	want := rec
	want.V = spDataVersion
	cases := []struct {
		name    string
		b       bd.Issue
		want    spData
		ok      bool
		wantErr bool
	}{
		{"record", bd.Issue{ID: "x", Metadata: spMetadata(rec)}, want, true, false},
		{"record beside other metadata", bd.Issue{ID: "x", Metadata: json.RawMessage(`{"sp_size":{"files":["a"]},"sp_data":` + string(must(json.Marshal(want))) + `}`)}, want, true, false},
		{"stored as a string", bd.Issue{ID: "x", Metadata: json.RawMessage(`{"sp_data":` + string(must(json.Marshal(string(must(json.Marshal(want)))))) + `}`)}, want, true, false},
		{"metadata printed as a string", bd.Issue{ID: "x", Metadata: json.RawMessage(must(json.Marshal(string(spMetadata(rec)))))}, want, true, false},
		{"none", bd.Issue{ID: "x", Metadata: json.RawMessage(`{"sp_size":{}}`)}, spData{}, false, false},
		{"no metadata", bd.Issue{ID: "x"}, spData{}, false, false},
		{"another version", bd.Issue{ID: "x", Metadata: json.RawMessage(`{"sp_data":{"v":2,"kind":"fix"}}`)}, spData{}, false, true},
		{"not an object", bd.Issue{ID: "x", Metadata: json.RawMessage(`{"sp_data":[1]}`)}, spData{}, false, true},
	}
	for _, c := range cases {
		got, ok, err := beadSPData(c.b)
		if (err != nil) != c.wantErr || ok != c.ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v %v, want %+v %v err=%v", c.name, got, ok, err, c.want, c.ok, c.wantErr)
		}
		if err != nil && !errors.Is(err, errSPData) {
			t.Errorf("%s: %v is not errSPData", c.name, err)
		}
	}
}

// A bead with a record is never read from its description, so finding prose
// that starts a line with "Covers: " or "entry: " is not data. One without a
// record is read from its prefix lines.
func TestBeadDataReadsTheRecordNotTheProse(t *testing.T) {
	t.Parallel()
	prose := "quoted from the finding:\nCovers: [Blocking] x.go:1\nentry: cccccccccccc seq: 9\nnot landed: no"
	b := bd.Issue{ID: "x", Description: prose, Metadata: spMetadata(spData{Kind: spKindFix, Covers: []string{"[Nit] a.go:1"}})}
	d, err := beadData(b)
	if err != nil || !reflect.DeepEqual(d.Covers, []string{"[Nit] a.go:1"}) || d.Entry != nil || d.NotLanded != "" {
		t.Errorf("record bead = %+v (%v), want only its record", d, err)
	}
	if es, _ := beadEntries(b); len(es) != 0 || filedUnder(b, "cccccccccccc", 9) || unlandedBead(b) {
		t.Errorf("record bead read its prose as data: entries %v", es)
	}
	legacy := bd.Issue{ID: "y", Description: "fix\nCovers: [Nit] a.go:1\nentry: cccccccccccc seq: 9\nnot landed: no"}
	d, err = beadData(legacy)
	if err != nil || !reflect.DeepEqual(d.Covers, []string{"[Nit] a.go:1"}) || d.Entry == nil || *d.Entry != (spEntry{Ref: "cccccccccccc", Seq: 9}) || d.NotLanded != "no" {
		t.Errorf("legacy bead = %+v (%v)", d, err)
	}
	if !filedUnder(legacy, "cccccccccccc", 9) || !unlandedBead(legacy) {
		t.Error("legacy bead's prefix lines were not read")
	}
}

// spDataJQ is embedded in single-quoted shell: it can never hold a quote.
func TestSPDataJQHoldsNoSingleQuote(t *testing.T) {
	t.Parallel()
	if strings.Contains(spDataJQ, "'") {
		t.Fatal("spDataJQ holds a single quote, which ends the shell string it is embedded in")
	}
}

// must2 is v, panicking on err.
func must2[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
