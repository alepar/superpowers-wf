package superauto

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestValidateTaskSize(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, raw, wantError string }{
		{"read only", `{"files":[],"criteria":1,"interfaces":[],"open_questions":[]}`, ""},
		{"bracket route", `{"files":["app/[id]/page.tsx"],"criteria":1,"interfaces":[],"open_questions":[]}`, ""},
		{"ordinary", `{"files":["go/main.go","README.md"],"criteria":2,"interfaces":["API.Run"],"open_questions":["Which format?"]}`, ""},
		{"missing files", `{"criteria":1,"interfaces":[],"open_questions":[]}`, "files"},
		{"null files", `{"files":null,"criteria":1,"interfaces":[],"open_questions":[]}`, "files"},
		{"missing interfaces", `{"files":[],"criteria":1,"open_questions":[]}`, "interfaces"},
		{"null interfaces", `{"files":[],"criteria":1,"interfaces":null,"open_questions":[]}`, "interfaces"},
		{"missing questions", `{"files":[],"criteria":1,"interfaces":[]}`, "open_questions"},
		{"null questions", `{"files":[],"criteria":1,"interfaces":[],"open_questions":null}`, "open_questions"},
		{"missing criteria", `{"files":[],"interfaces":[],"open_questions":[]}`, "criteria"},
		{"zero criteria", `{"files":[],"criteria":0,"interfaces":[],"open_questions":[]}`, "criteria"},
		{"negative criteria", `{"files":[],"criteria":-1,"interfaces":[],"open_questions":[]}`, "criteria"},
		{"duplicate files", `{"files":["a.go","a.go"],"criteria":1,"interfaces":[],"open_questions":[]}`, "files"},
		{"duplicate interfaces", `{"files":[],"criteria":1,"interfaces":["API","API"],"open_questions":[]}`, "interfaces"},
		{"blank interface", `{"files":[],"criteria":1,"interfaces":["  "],"open_questions":[]}`, "interfaces"},
		{"blank question", `{"files":[],"criteria":1,"interfaces":[],"open_questions":["\t"]}`, "open_questions"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var size TaskSize
			if err := json.Unmarshal([]byte(tt.raw), &size); err != nil {
				t.Fatal(err)
			}
			err := validateTaskSize(size)
			if tt.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("error = %v, want mentioning %s", err, tt.wantError)
			}
		})
	}
}

func TestValidateTaskSizeRejectsUncleanPaths(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", " ", ".", "..", "../a", "a/../b", "/a", "a//b", "./a", "a/./b", "a/", `a\b`, `C:\a`, "a\x00b"} {
		t.Run(name, func(t *testing.T) {
			size := TaskSize{Files: []string{name}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
			if err := validateTaskSize(size); err == nil {
				t.Fatalf("accepted path %q", name)
			}
		})
	}
}

func TestValidateTaskSizeRejectsFilePatterns(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"src/**/*.go", "src/{a,b,c}.go", "src/a?.go", "src/a}.go"} {
		t.Run(name, func(t *testing.T) {
			size := TaskSize{Files: []string{name}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
			if err := validateTaskSize(size); err == nil || !strings.Contains(err.Error(), "concrete") {
				t.Fatalf("error = %v, want concrete file requirement for %q", err, name)
			}
		})
	}
}

func TestClassifyTaskSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                        string
		files, criteria, interfaces int
		questions                   []string
		verdict                     promoVerdict
		test                        promoTest
	}{
		{"read only", 0, 1, 0, []string{}, promoLeaf, promoNone},
		{"at all limits", 8, 12, 6, []string{}, promoLeaf, promoNone},
		{"over files", 9, 1, 0, []string{}, promoPromote, promoSize},
		{"over criteria", 0, 13, 0, []string{}, promoPromote, promoSize},
		{"over interfaces", 0, 1, 7, []string{}, promoPromote, promoSize},
		{"question", 0, 1, 0, []string{"Which API?"}, promoPromote, promoQuestions},
		{"questions before size", 9, 13, 7, []string{"Which API?"}, promoPromote, promoQuestions},
		{"no validation cap", 100, 100, 100, []string{}, promoPromote, promoSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			size := TaskSize{Files: []string{}, Criteria: tt.criteria, Interfaces: []string{}, OpenQuestions: tt.questions}
			for i := 0; i < tt.files; i++ {
				size.Files = append(size.Files, fmt.Sprintf("file%d.go", i))
			}
			for i := 0; i < tt.interfaces; i++ {
				size.Interfaces = append(size.Interfaces, fmt.Sprintf("API%d", i))
			}
			if err := validateTaskSize(size); err != nil {
				t.Fatal(err)
			}
			verdict, test := classifyTaskSize(size, defaultLeafSizeLimits())
			if verdict != tt.verdict || test != tt.test {
				t.Fatalf("got (%s,%s), want (%s,%s)", verdict, test, tt.verdict, tt.test)
			}
		})
	}
}

func TestClassifyTaskSizeUsesProvidedLimits(t *testing.T) {
	t.Parallel()
	limits := leafSizeLimits{Files: 1, Criteria: 2, Interfaces: 1}
	size := TaskSize{Files: []string{"a"}, Criteria: 2, Interfaces: []string{"API"}, OpenQuestions: []string{}}
	if v, test := classifyTaskSize(size, limits); v != promoLeaf || test != promoNone {
		t.Fatalf("at custom limits: (%s,%s)", v, test)
	}
	for _, field := range []string{"files", "criteria", "interfaces"} {
		t.Run(field, func(t *testing.T) {
			over := size
			switch field {
			case "files":
				over.Files = append(over.Files, "b")
			case "criteria":
				over.Criteria++
			case "interfaces":
				over.Interfaces = append(over.Interfaces, "Other")
			}
			if v, test := classifyTaskSize(over, limits); v != promoPromote || test != promoSize {
				t.Fatalf("over custom limit: (%s,%s)", v, test)
			}
		})
	}
}
