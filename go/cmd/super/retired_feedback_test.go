package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/superpowers-wf/go/superauto"
)

// A run that stopped inside the finish's retired upstream-feedback step cannot
// be adopted: the engine refuses its live state as "(no such state)". The
// binary then prints the person's recovery. The journal is a real one: an
// offline tinycalc superauto run recorded by the binary at fork main 4f80900a,
// stopped with its UpstreamFeedback unit outstanding (testdata, 1628 records;
// the home-directory prefix of its paths is replaced by /home/user/).
func TestAdoptingARunParkedInTheRetiredFeedbackStepPrintsItsRecovery(t *testing.T) {
	const run = "superauto-33fd4042c88a"
	f, err := os.Open(filepath.Join("testdata", "legacy-feedback-park.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"State":"UpstreamFeedback"`)) {
		t.Fatal("the fixture does not stop in the feedback step")
	}
	state, ws := t.TempDir(), t.TempDir()
	dir := filepath.Join(state, "runs", run)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var out, er bytes.Buffer
	code := cli(config(), []string{"wf", "next", "--adopt", "--state-dir", state, "--workspace", ws, "--run-id", run}, &out, &er)
	if code == 0 {
		t.Fatalf("adoption of a run in the retired feedback step succeeded: %s", out.String())
	}
	got := er.String()
	if !strings.Contains(got, "finish/UpstreamFeedback (no such state)") {
		t.Fatalf("exit %d, stderr %q: want the engine's refusal naming finish/UpstreamFeedback", code, got)
	}
	cfg := config()
	if !strings.Contains(got, superauto.RetiredFeedbackRecovery("finish/UpstreamFeedback", cfg.Binary, state, run)) {
		t.Errorf("stderr lacks the recovery after the refusal:\n%s", got)
	}
	// The recovery keeps the coordinator's landing authority: it never tells
	// the person to close the epic by hand.
	if strings.Contains(got, "bd close") || !strings.Contains(got, "hand the branch to the coordinator") {
		t.Errorf("the recovery must hand the branch to the coordinator and not close the epic:\n%s", got)
	}
	// The printed commands parse: each runs through the CLI with its
	// placeholders filled, and fails only on the run's facts, never on usage.
	fork := t.TempDir()
	var commands [][]string
	for _, line := range strings.Split(got, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, cfg.Binary+" ") {
			continue
		}
		line = strings.NewReplacer("<seq>", "5", "<new dir>", fork).Replace(line)
		if strings.ContainsAny(line, "<>") {
			t.Errorf("a printed command keeps a placeholder: %s", line)
		}
		commands = append(commands, strings.Fields(line)[1:])
	}
	if len(commands) != 2 || strings.Join(commands[0][:3], " ") != "wf dev rewind" || strings.Join(commands[1][:3], " ") != "wf next --adopt" {
		t.Fatalf("want the rewind and the adoption commands, got %q", commands)
	}
	var rw bytes.Buffer
	if code := cli(cfg, commands[0], &out, &rw); code == 0 || code == 2 || !strings.Contains(rw.String(), "is not a checkpoint") {
		t.Errorf("%q: exit %d, stderr %q; want it parsed and refused at the checkpoint check", commands[0], code, rw.String())
	}
	// The adoption command, on a fork laid out as rewind --out lays one out
	// (state and workspace), reaches the adoption: here the same journal, so
	// the same refusal.
	forkRun := filepath.Join(fork, "state", "runs", run)
	if err := os.MkdirAll(forkRun, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fork, "workspace"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(forkRun, "journal.jsonl"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var ad bytes.Buffer
	if code := cli(cfg, commands[1], &out, &ad); code == 0 || !strings.Contains(ad.String(), "finish/UpstreamFeedback (no such state)") {
		t.Errorf("%q: exit %d, stderr %q; want it parsed and refused at the adoption", commands[1], code, ad.String())
	}
	// An unrelated refusal gets no such recovery.
	er.Reset()
	cli(config(), []string{"wf", "next", "--adopt", "--state-dir", state, "--workspace", ws, "--run-id", "no-such-run"}, &out, &er)
	if strings.Contains(er.String(), "upstream-feedback step") {
		t.Errorf("an unrelated failure printed the feedback recovery:\n%s", er.String())
	}
}
