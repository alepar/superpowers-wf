package superauto

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The first usable GOPROXY entry is what `go get` would reach; off means no
// network for modules at all.
func TestGoproxyURL(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		list, url string
		off       bool
	}{
		{"https://proxy.golang.org,direct", "https://proxy.golang.org", false},
		{"https://corp.example/goproxy|https://proxy.golang.org", "https://corp.example/goproxy", false},
		{"direct", defaultGoProxy, false},
		{"off", "", true},
		{"", defaultGoProxy, false},
	} {
		url, off := goproxyURL(c.list)
		if url != c.url || off != c.off {
			t.Errorf("goproxyURL(%q) = %q, %v; want %q, %v", c.list, url, off, c.url, c.off)
		}
	}
}

// Any HTTP answer means the registry is reachable; only a failed connection
// is unavailable.
func TestProbeURL(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	if got := probeURL(srv.URL); got != networkAvailable {
		t.Errorf("reachable server: %q, want %q", got, networkAvailable)
	}
	srv.Close()
	if got := probeURL(srv.URL); got != networkUnavailable {
		t.Errorf("closed server: %q, want %q", got, networkUnavailable)
	}
	if got := probeURL("file:///srv/goproxy"); got != networkAvailable {
		t.Errorf("file:// mirror: %q, want %q", got, networkAvailable)
	}
}

// The registry follows the workspace's toolchain; a workspace with none is
// unknown, never a guess.
func TestRegistryFor(t *testing.T) {
	t.Parallel()
	for marker, want := range map[string]string{"package.json": "https://registry.npmjs.org/", "Cargo.toml": "https://index.crates.io/config.json", "pyproject.toml": "https://pypi.org/simple/"} {
		ws := t.TempDir()
		if err := os.WriteFile(filepath.Join(ws, marker), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if url, off := registryFor(ws); url != want || off {
			t.Errorf("%s: registry %q (off %v), want %q", marker, url, off, want)
		}
	}
	if url, off := registryFor(t.TempDir()); url != "" || off {
		t.Errorf("no marker: %q (off %v), want none", url, off)
	}
	if got := deriveNetworkFact(t.TempDir()); got != factUnknown {
		t.Errorf("no marker: network %q, want %q", got, factUnknown)
	}
}

func TestCacheWritable(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "cache")
	if got := cacheWritable(dir); got != cacheWritableFact {
		t.Errorf("fresh dir: %q, want %q", got, cacheWritableFact)
	}
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })
	if os.Geteuid() != 0 {
		if got := cacheWritable(filepath.Join(ro, "cache")); got != cacheNotWritable {
			t.Errorf("read-only parent: %q, want %q", got, cacheNotWritable)
		}
	}
	if got := deriveToolchainCacheFact(t.TempDir()); got != factUnknown {
		t.Errorf("no go.mod: toolchain cache %q, want %q", got, factUnknown)
	}
}

// Every entry derives both facts, so every run journals them and every
// prompt may bind them.
func TestEveryEntryDerivesEnvFacts(t *testing.T) {
	t.Parallel()
	for _, r := range paramsWith(BuildCheckout{}, false) {
		for _, name := range []string{NetworkParam, ToolchainCacheParam} {
			found := false
			for _, p := range r.Params {
				if p.Name == name {
					found = p.Derive != nil && !p.Required && p.AtCreation
				}
			}
			if !found {
				t.Errorf("%s: no derived %s param", r.Def.Name(), name)
			}
		}
	}
}

// A Go workspace end to end: GOPROXY=off in the environment is unavailable,
// with no request made, whether or not go is on PATH.
func TestGoWorkspaceProxyOff(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "go.mod"), []byte("module x\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOPROXY", "off")
	if got := deriveNetworkFact(ws); got != networkUnavailable {
		t.Errorf("GOPROXY=off: %q, want %q", got, networkUnavailable)
	}
	t.Setenv("PATH", t.TempDir()) // no go: the environment answers
	if got := deriveNetworkFact(ws); got != networkUnavailable {
		t.Errorf("GOPROXY=off, no go on PATH: %q, want %q", got, networkUnavailable)
	}
}

// The network fact reaches the text of the design prompts that choose
// dependencies: the root brainstorm and the decomposition.
func TestNetworkFactReachesDesignPrompts(t *testing.T) {
	t.Parallel()
	w := designWorld()
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "unavailable", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"}
	tr := wftest.New(designHarness(""), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params),
		wftest.WithWorld(w), wftest.WithTB(t)).Run(designThroughCoverage()[:2]...)
	seen := map[string]bool{}
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		p := issuedAt(t, r).Prompt
		if (r.State == "RootBrainstorm" || r.State == "Decompose") && strings.Contains(p, "NETWORK") && strings.Contains(p, "unavailable") {
			seen[r.State] = true
		}
	}
	for _, s := range []string{"RootBrainstorm", "Decompose"} {
		if !seen[s] {
			t.Errorf("%s prompt does not carry NETWORK=unavailable", s)
		}
	}
}
