package superauto

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Host environment facts (escalation-and-recovery F1): whether the registry
// the workspace's toolchain uses is reachable, and whether its build cache is
// writable. They are derived run params, so run_started journals them and any
// prompt can bind them ({network}, {toolchainCache}). They are facts, not
// refusals: a probe that cannot decide says unknown, and a run never stops on
// them. --param network=... (or toolchainCache=...) states a fact instead of
// probing it. They are derived only when a run is created (AtCreation): a
// resume keeps the journaled facts and probes nothing.
const (
	NetworkParam        = "network"
	ToolchainCacheParam = "toolchainCache"
	HostOSParam         = "hostOS"
	HostArchParam       = "hostArch"
	DevicesParam        = "devices"

	networkAvailable   = "available"
	networkUnavailable = "unavailable"
	cacheWritableFact  = "writable"
	cacheNotWritable   = "not writable"
	factUnknown        = "unknown"

	defaultGoProxy = "https://proxy.golang.org"
	probeTimeout   = 3 * time.Second
	goEnvTimeout   = 2 * time.Second
)

func hostFactParams() []wf.ParamSpec {
	return []wf.ParamSpec{
		{Name: HostOSParam, Value: "<goos>", Source: "the host the run executes on (runtime.GOOS)",
			AtCreation: true, Derive: func(wf.RunContext) (string, error) { return runtime.GOOS, nil }},
		{Name: HostArchParam, Value: "<goarch>", Source: "the host the run executes on (runtime.GOARCH)",
			AtCreation: true, Derive: func(wf.RunContext) (string, error) { return runtime.GOARCH, nil }},
		{Name: DevicesParam, Value: "<device,...>", Source: "declared: the devices or services the run can reach; none unless given",
			AtCreation: true, Derive: func(wf.RunContext) (string, error) { return "", nil }},
	}
}

// networkInput binds the network fact into the design prompts (F2): the
// brainstorms and the decompositions, root and local.
var networkInput = wf.Bound("NETWORK", "{"+NetworkParam+"}")

// envFactParams are the derived fact params every entry takes: network,
// toolchainCache and the host facts the graph gate reads (hostFactParams).
func envFactParams() []wf.ParamSpec {
	return append([]wf.ParamSpec{
		{Name: NetworkParam, Value: "available|unavailable|unknown", Source: "one probe of the module proxy or registry the workspace's toolchain uses",
			AtCreation: true, Derive: func(rc wf.RunContext) (string, error) { return deriveNetworkFact(rc.Workspace), nil }},
		{Name: ToolchainCacheParam, Value: "writable|not writable|unknown", Source: "a write probe of the toolchain's build cache (Go: go env GOCACHE)",
			AtCreation: true, Derive: func(rc wf.RunContext) (string, error) { return deriveToolchainCacheFact(rc.Workspace), nil }},
	}, hostFactParams()...)
}

// deriveNetworkFact probes the registry of the workspace's toolchain.
func deriveNetworkFact(workspace string) string {
	url, off := registryFor(workspace)
	switch {
	case off:
		return networkUnavailable
	case url == "":
		return factUnknown
	}
	return probeURL(url)
}

// registryFor is the registry the workspace's toolchain fetches from, by its
// marker file: Go reads GOPROXY (off means no module network at all); npm,
// Cargo and Python use their default registries. No marker is no registry.
func registryFor(workspace string) (url string, off bool) {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(workspace, name))
		return err == nil
	}
	switch {
	case has("go.mod"):
		return goproxyURL(goEnv(workspace)["GOPROXY"])
	case has("package.json"):
		return "https://registry.npmjs.org/", false
	case has("Cargo.toml"):
		return "https://index.crates.io/config.json", false
	case has("pyproject.toml"), has("requirements.txt"):
		return "https://pypi.org/simple/", false
	}
	return "", false
}

// goproxyURL is the first proxy of a GOPROXY list that `go get` would reach.
// "direct" (or an unset list) fetches over the network too, so it probes the
// default proxy; "direct" really fetches from the VCS hosts, so the probe is a
// proxy for reachability, not an exact answer. "off" means no module network.
func goproxyURL(list string) (url string, off bool) {
	for _, e := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == '|' }) {
		switch e = strings.TrimSpace(e); e {
		case "off":
			return "", true
		case "direct", "":
			continue
		default:
			return e, false
		}
	}
	return defaultGoProxy, false
}

// probeURL is available when the URL answers at all (any status), else
// unavailable. A file:// proxy is a local mirror: available with no request.
func probeURL(url string) string {
	if strings.HasPrefix(url, "file://") {
		return networkAvailable
	}
	c := http.Client{Timeout: probeTimeout}
	resp, err := c.Head(url)
	if err != nil {
		return networkUnavailable
	}
	resp.Body.Close()
	return networkAvailable
}

// deriveToolchainCacheFact probes the Go build cache of a Go workspace;
// other toolchains are unknown until one is seen.
func deriveToolchainCacheFact(workspace string) string {
	if _, err := os.Stat(filepath.Join(workspace, "go.mod")); err != nil {
		return factUnknown
	}
	dir := goEnv(workspace)["GOCACHE"]
	if dir == "" || dir == "off" {
		return factUnknown
	}
	return cacheWritable(dir)
}

// cacheWritable creates dir if needed and writes a temp file in it.
func cacheWritable(dir string) string {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return cacheNotWritable
	}
	f, err := os.CreateTemp(dir, ".super-probe-*")
	if err != nil {
		return cacheNotWritable
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return cacheWritableFact
}

// goEnv is `go env -json GOPROXY GOCACHE` in the workspace, run once per
// probe with a short timeout and GOTOOLCHAIN=local, so a go.mod asking for a
// newer toolchain never downloads one before a run exists. When go is missing
// or slow, it falls back to the process environment.
func goEnv(workspace string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), goEnvTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "env", "-json", "GOPROXY", "GOCACHE")
	cmd.Dir = workspace
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	env := map[string]string{}
	if out, err := cmd.Output(); err == nil && json.Unmarshal(out, &env) == nil {
		return env
	}
	return map[string]string{"GOPROXY": os.Getenv("GOPROXY"), "GOCACHE": os.Getenv("GOCACHE")}
}

// StatedEnvFacts are the environment facts a run that probes nothing states:
// network and toolchain cache unknown, this host's os and arch, no devices.
// Offline evals and tests pass them so no run depends on the host's network.
func StatedEnvFacts() map[string]string {
	return map[string]string{NetworkParam: factUnknown, ToolchainCacheParam: factUnknown,
		HostOSParam: runtime.GOOS, HostArchParam: runtime.GOARCH, DevicesParam: ""}
}
