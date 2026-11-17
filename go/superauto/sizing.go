package superauto

import (
	"fmt"
	"path"
	"strings"
)

// TaskSize records the concrete scope used to decide whether a task can remain a leaf.
type TaskSize struct {
	Files         []string `json:"files"`
	Criteria      int      `json:"criteria"`
	Interfaces    []string `json:"interfaces"`
	OpenQuestions []string `json:"open_questions"`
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
