package superauto

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BaselineSourceVerb is the read-only source and diagnostic pager used by the
// root brainstorm and its coordinator.
const BaselineSourceVerb = baselineSourceVersion

// BaselineSourceCommand serves source pages and reproduces submission
// diagnostics from the frozen source and an immutable Git commit.
func BaselineSourceCommand(args []string, stdout, stderr io.Writer) int {
	if err := baselineSourceCommand(args, stdout); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	return 0
}

func baselineSourceCommand(args []string, stdout io.Writer) error {
	if len(args) == 2 && args[0] == "identity" {
		spec, err := readBaselineFile(args[1], baselineSpecLimit)
		if err != nil {
			return err
		}
		launch := baselineLaunchIdentity(spec)
		if launch == "" {
			return fmt.Errorf("cannot identify a unique launch baseline in %s", args[1])
		}
		return json.NewEncoder(stdout).Encode(struct {
			SpecSHA256   string `json:"baselineSpecSHA256"`
			LaunchSHA256 string `json:"baselineLaunchSHA256"`
		}{SpecSHA256: baselineDigest(spec), LaunchSHA256: launch})
	}
	want := 0
	if len(args) > 0 {
		switch args[0] {
		case "spans":
			want = 3
		case "report":
			want = 6
		}
	}
	if want == 0 || (len(args) != want && len(args) != want+1) {
		return fmt.Errorf("usage: super %s spans SOURCE SHA256 [OFFSET], report SOURCE SHA256 WORKTREE COMMIT SPEC [OFFSET], or identity SPEC", BaselineSourceVerb)
	}
	goal, err := readBaselineFile(args[1], baselineGoalLimit)
	if err != nil {
		return err
	}
	if baselineDigest(goal) != args[2] {
		return fmt.Errorf("source digest mismatch at %s", args[1])
	}
	var page strings.Builder
	spans := baselineSourceSpans(goal)
	writeSpan := func(index int) {
		span := spans[index]
		fmt.Fprintf(&page, "%s bytes %d..%d\n%s\n\n", sourceSpanID(index), span.Start, span.End, span.text(goal))
	}
	if args[0] == "spans" {
		for index := range spans {
			writeSpan(index)
		}
	} else {
		spec, err := baselineReportBlob(args[3], args[4], args[5])
		if err != nil {
			return err
		}
		result := accountBaselineSource(goal, spec)
		fmt.Fprintf(&page, "%d uncovered spans, %d format problems\n\n", len(result.Missing), len(result.Problems))
		for _, index := range result.Missing {
			writeSpan(index)
		}
		for _, problem := range result.Problems {
			fmt.Fprintln(&page, problem)
		}
	}
	offset := 0
	if len(args) > want {
		offset, err = strconv.Atoi(args[want])
		if err != nil {
			return fmt.Errorf("invalid page offset %q", args[want])
		}
	}
	text := page.String()
	if offset < 0 || offset > len(text) || offset < len(text) && !utf8.RuneStart(text[offset]) {
		return fmt.Errorf("invalid page offset %d", offset)
	}
	end := min(len(text), offset+baselinePageLimit-48)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	if _, err := io.WriteString(stdout, text[offset:end]); err != nil {
		return err
	}
	if end < len(text) {
		_, err = fmt.Fprintf(stdout, "\n\nNext page offset %d\n", end)
	}
	return err
}

func readBaselineFile(path string, limit int) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return readBaselineBytes(file, path, limit)
}

func readBaselineBytes(r io.Reader, path string, limit int) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if len(raw) > limit || !utf8.Valid(raw) {
		return "", fmt.Errorf("%s must be UTF-8 and at most %d bytes", path, limit)
	}
	return string(raw), nil
}

func baselineReportBlob(dir, commit, path string) (string, error) {
	if !baselineCommitPattern.MatchString(commit) {
		return "", fmt.Errorf("report needs a full commit ID")
	}
	cmd := exec.Command("git", "-C", dir, "cat-file", "blob", commit+":"+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	text, readErr := readBaselineBytes(out, commit+":"+path, baselineSpecLimit)
	if readErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return "", readErr
	}
	if waitErr != nil {
		return "", fmt.Errorf("read committed spec %s:%s: %w", commit, path, waitErr)
	}
	return text, nil
}
