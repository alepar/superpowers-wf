package main

import (
	"strings"
	"testing"

	"github.com/alepar/superpowers-wf/go/superauto"
)

func TestRetiredFeedbackRecoveryCommands(t *testing.T) {
	cfg := config()
	state, run := t.TempDir(), "superauto-33fd4042c88a"
	got := superauto.RetiredFeedbackRecovery("finish/UpstreamFeedback", cfg.Binary, state, run)
	for _, want := range []string{"finish/UpstreamFeedback", cfg.Binary, state, run} {
		if !strings.Contains(got, want) {
			t.Errorf("recovery missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "bd close") {
		t.Errorf("recovery must never tell human to bd close:\n%s", got)
	}
}
