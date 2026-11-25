package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// TaskSize records the concrete scope used to decide whether a task can remain a leaf.
type TaskSize struct {
	Files         []string `json:"files" maxlen:"1000"`
	Criteria      int      `json:"criteria"`
	Interfaces    []string `json:"interfaces" maxlen:"1000"`
	OpenQuestions []string `json:"open_questions" maxlen:"1000"`
}

// UnmarshalJSON accepts the size object, and the same object JSON-encoded
// once as a string: `bd update --set-metadata 'sp_size={...}'` stores that
// string, and an agent that reads it back and echoes it into its result
// (baseline 2026-11-17, Opus PromoRepair) must not be refused for the
// encoding. This is the only unwrap: the inner value must be an object, so a
// quoted "null" or a twice-encoded object is refused. A literal null leaves
// the size unset, as encoding/json does for any value.
func (s *TaskSize) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var quoted string
		if err := json.Unmarshal(b, &quoted); err != nil {
			return err
		}
		b = bytes.TrimSpace([]byte(quoted))
	}
	if len(b) == 0 || b[0] != '{' {
		return fmt.Errorf("task size: want a JSON object (or one JSON-encoded as a string), got %.40q", b)
	}
	type plain TaskSize
	var out plain
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	*s = TaskSize(out)
	return nil
}

type leafSizeLimits struct {
	Files      int
	Criteria   int
	Interfaces int
}

func defaultLeafSizeLimits() leafSizeLimits {
	return leafSizeLimits{Files: 8, Criteria: 12, Interfaces: 6}
}

func validateTaskSize(size TaskSize) error {
	if size.Files == nil {
		return fmt.Errorf("task size: files must be an explicit list")
	}
	if size.Interfaces == nil {
		return fmt.Errorf("task size: interfaces must be an explicit list")
	}
	if size.OpenQuestions == nil {
		return fmt.Errorf("task size: open_questions must be an explicit list")
	}
	if size.Criteria < 1 {
		return fmt.Errorf("task size: criteria must be at least 1")
	}
	files := map[string]bool{}
	for _, file := range size.Files {
		// Count concrete paths, not expressions that can stand for many files.
		// Brackets remain valid for literal framework routes such as app/[id].
		if strings.ContainsAny(file, "*?{}") {
			return fmt.Errorf("task size: files requires concrete paths, expand pattern %q", file)
		}
		if strings.TrimSpace(file) == "" || file == "." || path.IsAbs(file) || path.Clean(file) != file || strings.ContainsAny(file, "\\\x00") || file == ".." || strings.HasPrefix(file, "../") {
			return fmt.Errorf("task size: files contains invalid repository path %q", file)
		}
		if files[file] {
			return fmt.Errorf("task size: files contains duplicate %q", file)
		}
		files[file] = true
	}
	interfaces := map[string]bool{}
	for _, name := range size.Interfaces {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("task size: interfaces contains a blank entry")
		}
		if interfaces[name] {
			return fmt.Errorf("task size: interfaces contains duplicate %q", name)
		}
		interfaces[name] = true
	}
	for _, question := range size.OpenQuestions {
		if strings.TrimSpace(question) == "" {
			return fmt.Errorf("task size: open_questions contains a blank entry")
		}
	}
	return nil
}

func classifyTaskSize(size TaskSize, limits leafSizeLimits) (promoVerdict, promoTest) {
	if len(size.OpenQuestions) > 0 {
		return promoPromote, promoQuestions
	}
	if len(size.Files) > limits.Files || size.Criteria > limits.Criteria || len(size.Interfaces) > limits.Interfaces {
		return promoPromote, promoSize
	}
	return promoLeaf, promoNone
}
