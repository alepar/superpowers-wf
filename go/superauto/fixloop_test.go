package superauto

import "testing"

func TestFixTitleTemplate(t *testing.T) {
	got := fixTitleTemplate("fix-code-%d: %s")
	want := "fix-code-{round}: {finding.title}"
	if got != want {
		t.Fatalf("fixTitleTemplate = %q, want %q", got, want)
	}
}
