package superauto

import (
	"fmt"
	"path"
	"strings"
)

// Static roast lane and lens catalog replacing assemble-args.mjs.
// Each lane/lens supplies LANE_NAME, LANE_FOCUS, and LANE_CHECKLIST to
// skills/super-roast/scout-prompt.tmpl.md.

// RoastLaneSpec describes one static PR lane or design lens.
type RoastLaneSpec struct {
	Name      string
	Core      bool
	LateOnly  bool
	Focus     string
	Checklist string
}

var (
	// PRLanes lists all PR-mode scout lanes.
	PRLanes = []string{
		"regression", "correctness", "security", "premortem", "simplicity-design",
		"hot-path-perf", "concurrency-async", "text-formats", "base-guarantees", "data-migrations", "deploy-safety",
		"api-contract", "observability", "testing", "test-causality-lifecycle",
		"test-isolation-environment", "test-suite-cost", "dependency", "hygiene-docs",
	}
	// DesignLenses lists all design-mode scout lenses.
	DesignLenses = []string{
		"premortem", "completeness", "yagni", "failure-mode", "feasibility",
		"security", "maintainer", "regression",
	}
	// JudgeSeats lists the three judge seats of judge-seat-prompts.tmpl.md.
	JudgeSeats = []string{"reproduce", "refute", "ground"}
)

var prLaneSpecs = []RoastLaneSpec{
	{
		Name:     "regression",
		Core:     false,
		LateOnly: true,
		Focus:    "The prior round's fixes are the change under review. Identify commits/hunks from those fixes and hunt for damage or incomplete fixes.",
		Checklist: "1. Fix-introduced defects breaking invariants or original cases.\n" +
			"2. Claimed-but-absent fixes missing from one or more paths.\n" +
			"3. Contradictions where callers, docs, or tests still assume the old behavior.\n" +
			"4. Unreviewed behavior introduced by the fix.",
	},
	{
		Name:  "correctness",
		Core:  true,
		Focus: "Does the change do what it intends across the full input domain — boundaries, error paths, encoding, time, numbers?",
		Checklist: "1. Boundary/off-by-one: <= vs <, loop bounds, slice indices, empty/single-element collections.\n" +
			"2. Null/undefined: unchecked dereferences, dropped errors.\n" +
			"3. Error paths: swallowed errors, partial failure leaving inconsistent state.\n" +
			"4. Missing input validation at system boundaries; trusting client-supplied IDs.\n" +
			"5. Numeric: overflow, float equality, division-by-zero, rounding.\n" +
			"6. Time/encoding/idempotency/TOCTOU/collection mutation during iteration.",
	},
	{
		Name:  "security",
		Core:  true,
		Focus: "Does the change introduce or fail to close a security hole — input handling, authN/authZ, secrets, or crypto?",
		Checklist: "1. Injection (SQL/OS/command/LDAP), eval/exec on untrusted data.\n" +
			"2. XSS/output encoding, AuthZ/IDOR/mass-assignment.\n" +
			"3. Hardcoded secrets or secrets logged/committed.\n" +
			"4. Unsafe deserialization, SSRF, weak crypto, XXE, path traversal, sensitive data in errors.",
	},
	{
		Name:  "premortem",
		Core:  true,
		Focus: "Assume this PR shipped and broke badly in production: trace dependency failures, resource exhaustion, and blast radius under real runtime conditions.",
		Checklist: "1. Missing timeouts or retries without backoff+jitter or on non-idempotent ops.\n" +
			"2. Missing fallback/circuit breaker; cascading failure.\n" +
			"3. Unbounded queues/caches/goroutines/file descriptors; resource leaks on error paths.",
	},
	{
		Name:  "simplicity-design",
		Core:  true,
		Focus: "Is the change as simple as the problem justifies, cleanly factored by responsibility, and respecting abstraction boundaries?",
		Checklist: "1. Duplicated logic or shallow pass-through abstractions.\n" +
			"2. Information leakage across modules or logic at the wrong abstraction level.\n" +
			"3. Over-engineering or reimplementing an existing helper/stdlib primitive.",
	},
	{
		Name:  "hot-path-perf",
		Core:  true,
		Focus: "Does the change add allocation/GC pressure, I/O, or algorithmic cost on a hot path?",
		Checklist: "1. Allocations/chatty I/O/N+1 queries inside loops.\n" +
			"2. Accidental O(n^2) scans or missing pagination/preallocation.\n" +
			"3. Cache invalidation/stampede or redundant recomputation.",
	},
	{
		Name:  "concurrency-async",
		Core:  true,
		Focus: "Does the change introduce a data race, deadlock, or async lifecycle bug?",
		Checklist: "1. Unsynchronized shared mutable state or inconsistent lock ordering.\n" +
			"2. Locks held across I/O or callbacks; missing cancellation/deadline propagation.\n" +
			"3. Unbounded parallelism, leaked goroutines/timers, or assumed ordering.",
	},
	{
		Name:  "text-formats",
		Core:  true,
		Focus: "Text that carries structure (IDs, keys, paths, command lines, templates, markup): check producer/parser agreement and unneutralized embedding.",
		Checklist: "1. Ad hoc framing (Join/Split on delimiters content can contain).\n" +
			"2. Unneutralized embedding into shell, SQL, path, regex, or template.\n" +
			"3. Unstable derived identifiers, non-canonical path/hash comparisons, format drift, or parsing prose meant for people.",
	},
	{
		Name:  "base-guarantees",
		Core:  true,
		Focus: "Start from the base revision, not from the change. For the data, fields and decisions this change writes or decides, what did the base system already guarantee about them (in code, config, schemas, or prompts and docs that instruct an agent), and does each guarantee still hold at head on inputs where the existing rule and the new one both apply? The hazard is a change that is right for the cases it was written for and passes its own tests, while replacing or weakening a value an existing rule produced.",
		Checklist: "1. A finding names the existing rule and where it lives in base, and gives one concrete input on which base keeps the guarantee and head loses it.\n" +
			"2. Take inputs from what the base's real producers can emit, not from the change's own tests or fixtures; those show only the cases the author had in mind.\n" +
			"3. A loss the spec or goal asks for is not a finding; a loss they are silent about is.",
	},
	{
		Name:  "data-migrations",
		Core:  false,
		Focus: "Does a schema or persistence change preserve backward compatibility, transactional integrity, and recoverability?",
		Checklist: "1. Non-backward-compatible DDL/schema change or locking DDL.\n" +
			"2. Missing transaction boundary, non-idempotent backfill, or irreversible migration.",
	},
	{
		Name:      "deploy-safety",
		Core:      false,
		Focus:     "Can this ship and roll back safely under rolling deploy and version skew?",
		Checklist: "1. Unflagged risky behavior change, wire-format skew, or rollout ordering assumptions.",
	},
	{
		Name:      "api-contract",
		Core:      false,
		Focus:     "Does the change preserve consumer-facing signatures, error shapes, and wire compatibility?",
		Checklist: "1. Breaking exported symbol/response change, leaky internals, or inconsistent error contracts.",
	},
	{
		Name:      "observability",
		Core:      false,
		Focus:     "If this change fails in production, do logs, metrics, and errors surface it without leaking secrets?",
		Checklist: "1. Silent failure paths, PII/secrets in logs, or high-cardinality labels.",
	},
	{
		Name:  "testing",
		Core:  true,
		Focus: "Does test coverage track actual risk (error branches, edge cases, determinism) rather than line-count theater?",
		Checklist: "1. Risky production paths missing tests or weak assertions/over-mocking.\n" +
			"2. Flakiness (sleeps, real clock, shared state) or removed/weakened spec assertions.",
	},
	{
		Name:      "test-causality-lifecycle",
		Core:      false,
		Focus:     "Can affected tests pass or fail without the happens-before ordering or resource lifetime they claim to test?",
		Checklist: "1. Fixed sleeps, stale-event waits, observer-readiness races, or premature teardown.",
	},
	{
		Name:      "test-isolation-environment",
		Core:      false,
		Focus:     "Can affected tests interfere with each other or depend on ambient host state?",
		Checklist: "1. Shared mutable state, fixed ports/temp paths, unrestored env/cwd, or ambient clock/network.",
	},
	{
		Name:      "test-suite-cost",
		Core:      false,
		Focus:     "Does verification pay for avoidable idle time, repeated setup, or oversized fixtures?",
		Checklist: "1. Fixed sleeps on passing paths, repeated builds, unnecessary serialization, or leaked processes.",
	},
	{
		Name:      "dependency",
		Core:      false,
		Focus:     "Is any new or changed third-party dependency justified, maintained, compatibly licensed, and pinned?",
		Checklist: "1. Redundant dependency vs stdlib, unmaintained/vulnerable/incompatible license, or unpinned version.",
	},
	{
		Name:      "hygiene-docs",
		Core:      false,
		Focus:     "Is the change cohesive and does it keep docs/comments current for what it touches?",
		Checklist: "1. Unrelated changes bundled, stale docs/comments after code removal, or undocumented invariants.",
	},
}

var designLensSpecs = []RoastLaneSpec{
	{
		Name:      "premortem",
		Core:      true,
		Focus:     "Assume this shipped and failed badly in a month. Write the failure stories.",
		Checklist: "1. Trace realistic operational/user failures, data corruption, and broken assumptions.",
	},
	{
		Name:  "completeness",
		Core:  true,
		Focus: "Missing requirements, undefined interfaces, unhandled error/edge cases, and fragile text formats.",
		Checklist: "1. Unspecified interfaces, missing error handling, or integration gaps.\n" +
			"2. Ad hoc text formats, derived IDs, or non-canonical comparisons without a single producer/parser.",
	},
	{
		Name:  "yagni",
		Core:  true,
		Focus: "Over-engineering, unjustified complexity, and speculative generality relative to what the user goal, stated NFRs, or repository invariants actually require.",
		Checklist: "1. Unused abstractions, speculative hooks, or multi-stage ceremony where a direct path suffices.\n" +
			"2. New persistent state stores, sidecars, or orchestration loops invented by the spec rather than required by the original user goal, a stated NFR, or a repository invariant.",
	},
	{
		Name:      "failure-mode",
		Core:      true,
		Focus:     "Assume each component or dependency fails — trace the blast radius and recovery path.",
		Checklist: "1. Partial failures, crash recovery, retries, and clean degradation.",
	},
	{
		Name:  "feasibility",
		Core:  true,
		Focus: "Surface every load-bearing assumption and verify environment vs behavioral requirements.",
		Checklist: "1. Unverified external API/scaling assumptions.\n" +
			"2. Requirements naming the execution host (network/cache/sandbox) rather than observable behavior.",
	},
	{
		Name:      "security",
		Core:      false,
		Focus:     "Security risks, trust boundaries, authN/authZ, injection, and secret handling in the design.",
		Checklist: "1. Trust boundaries, untrusted input embedding, path traversal, and privilege escalation.",
	},
	{
		Name:      "maintainer",
		Core:      false,
		Focus:     "Long-term maintainability, module boundaries, and testability of the design.",
		Checklist: "1. Tight coupling, hidden global state, and structural testability.",
	},
	{
		Name:      "regression",
		Core:      false,
		LateOnly:  true,
		Focus:     "The prior round's design fixes are under review: check for contradictions, ownership collisions, or missed fixes.",
		Checklist: "1. Contradictions with unchanged sections, ownership collisions, or claimed-but-absent fixes.",
	},
}

func prLaneSpec(name string) RoastLaneSpec {
	for _, s := range prLaneSpecs {
		if s.Name == name {
			return s
		}
	}
	return RoastLaneSpec{Name: name, Focus: "Review the change under lane " + name + ".", Checklist: "1. Report concrete, evidence-backed issues."}
}

func designLensSpec(name string) RoastLaneSpec {
	for _, s := range designLensSpecs {
		if s.Name == name {
			return s
		}
	}
	return RoastLaneSpec{Name: name, Focus: "Review the design under lens " + name + ".", Checklist: "1. Report concrete, evidence-backed gaps or assumptions."}
}

// activeRoastLanes returns the static lanes/lenses for a roast round.
// Round >= 2 includes the regression lane.
func activeRoastLanes(mode RoastMode, round int) []RoastLaneSpec {
	var src []RoastLaneSpec
	if mode == ModeDesign {
		src = designLensSpecs
	} else {
		src = prLaneSpecs
	}
	var out []RoastLaneSpec
	for _, s := range src {
		if s.Core || (s.LateOnly && round >= 2) {
			out = append(out, s)
		}
	}
	return out
}

// prScoutBundle groups cohesive PR core lanes into one multi-lens scout to cut
// redundant prefix-rent across parallel PR scouts while preserving full coverage
// of every defect category. Testing remains standalone so production-code scouts
// do not need to load *_test.* files.
type prScoutBundle struct {
	Name  string
	Lanes []string
}

var prScoutBundles = []prScoutBundle{
	{Name: "correctness-premortem", Lanes: []string{"correctness", "premortem"}},
	{Name: "concurrency-perf", Lanes: []string{"concurrency-async", "hot-path-perf"}},
	{Name: "security-formats", Lanes: []string{"security", "text-formats"}},
	{Name: "design-guarantees", Lanes: []string{"simplicity-design", "base-guarantees"}},
	{Name: "testing", Lanes: []string{"testing", "test-causality-lifecycle", "test-suite-cost"}},
}

// bundlePRScoutLanes consolidates active PR lanes into multi-lens scouts per
// prScoutBundles (9 core PR lanes -> 5 scouts). When only one lane of a bundle
// is active (e.g. narrowed late rounds), it keeps that individual lane spec;
// unbundled lanes (such as regression) pass through untouched.
func bundlePRScoutLanes(specs []RoastLaneSpec) []RoastLaneSpec {
	byName := make(map[string]RoastLaneSpec, len(specs))
	for _, s := range specs {
		byName[s.Name] = s
	}
	bundled := make(map[string]bool, len(specs))
	var out []RoastLaneSpec

	// Preserve leading non-bundled lanes (e.g. regression in round 2+) in order.
	bundleMember := make(map[string]bool)
	for _, b := range prScoutBundles {
		for _, lane := range b.Lanes {
			bundleMember[lane] = true
		}
	}
	for _, s := range specs {
		if !bundleMember[s.Name] {
			out = append(out, s)
			bundled[s.Name] = true
		}
	}

	for _, b := range prScoutBundles {
		var active []RoastLaneSpec
		for _, lane := range b.Lanes {
			if s, ok := byName[lane]; ok {
				active = append(active, s)
				bundled[lane] = true
			}
		}
		if len(active) == 0 {
			continue
		}
		if len(active) == 1 {
			out = append(out, active[0])
			continue
		}
		names := make([]string, 0, len(active))
		var checklist strings.Builder
		for i, s := range active {
			names = append(names, s.Name)
			if i > 0 {
				checklist.WriteString("\n\n")
			}
			fmt.Fprintf(&checklist, "### %s\n%s\n%s", s.Name, s.Focus, s.Checklist)
		}
		out = append(out, RoastLaneSpec{
			Name:      b.Name,
			Core:      true,
			Focus:     "Multi-lens review covering " + strings.Join(names, " and ") + ". Set each finding's category to the most relevant lane name (" + strings.Join(names, " or ") + ").",
			Checklist: checklist.String(),
		})
	}
	return out
}

// narrowLateRoundLanes narrows PR round >= 2 scouts to lanes that produced
// findings in the prior round plus regression, correctness, and concurrency-async,
// always guaranteeing at least 2 lanes while avoiding empty scouts in deep mode.
func narrowLateRoundLanes(mode RoastMode, round int, priorFindingLanes []string) []RoastLaneSpec {
	all := activeRoastLanes(mode, round)
	if mode != ModePR || round < 2 {
		return all
	}
	keep := map[string]bool{
		"regression":        true,
		"correctness":       true,
		"concurrency-async": true,
	}
	bundleByName := make(map[string][]string, len(prScoutBundles))
	for _, b := range prScoutBundles {
		bundleByName[b.Name] = b.Lanes
	}
	for _, lane := range priorFindingLanes {
		name := strings.TrimSpace(lane)
		if name == "concurrency" {
			name = "concurrency-async"
		}
		if members, ok := bundleByName[name]; ok {
			for _, m := range members {
				keep[m] = true
			}
			continue
		}
		if name != "" && name != "all-lanes" {
			keep[name] = true
		}
	}
	var out []RoastLaneSpec
	for _, s := range all {
		if keep[s.Name] {
			out = append(out, s)
		}
	}
	if len(out) < 2 {
		return all
	}
	return out
}

// combinedRoastLane merges multiple lane/lens specs into a single scout item
// for quick mode (SingleScout: true).
func combinedRoastLane(specs []RoastLaneSpec) RoastLaneSpec {
	names := make([]string, 0, len(specs))
	var b strings.Builder
	for i, s := range specs {
		names = append(names, s.Name)
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "### %s\n%s\n%s", s.Name, s.Focus, s.Checklist)
	}
	return RoastLaneSpec{
		Name:      "all-lanes",
		Core:      true,
		Focus:     "Combined single-scout review covering all active lanes: " + strings.Join(names, ", ") + ". Set each finding's category to the most relevant lane name.",
		Checklist: b.String(),
	}
}

func isTestFilePath(p string) bool {
	p = path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "./"))
	if p == "" || p == "." {
		return false
	}
	b := path.Base(p)
	for _, suf := range []string{
		"_test.go", "_test.py", "_test.rs",
		".test.ts", ".test.tsx", ".test.js", ".test.jsx",
		".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx",
		"_spec.rb", "Test.java", "Test.kt", "Tests.cs",
	} {
		if strings.HasSuffix(b, suf) {
			return true
		}
	}
	if strings.HasPrefix(b, "test_") && (strings.HasSuffix(b, ".py") || strings.HasSuffix(b, ".sh")) {
		return true
	}
	parts := strings.Split(p, "/")
	for _, seg := range parts[:len(parts)-1] {
		switch seg {
		case "tests", "__tests__", "spec", "test":
			return true
		}
	}
	return false
}

func isDependencyFilePath(p string) bool {
	b := path.Base(path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "./")))
	switch b {
	case "go.mod", "go.sum", "go.work", "go.work.sum",
		"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock",
		"Cargo.toml", "Cargo.lock",
		"pyproject.toml", "poetry.lock", "uv.lock",
		"Gemfile", "Gemfile.lock",
		"composer.json", "composer.lock":
		return true
	}
	return strings.HasPrefix(b, "requirements") && strings.HasSuffix(b, ".txt")
}

func isDataMigrationFilePath(p string) bool {
	p = path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "./"))
	if p == "" || p == "." {
		return false
	}
	low := strings.ToLower(p)
	if strings.HasSuffix(low, ".sql") {
		return true
	}
	b := strings.ToLower(path.Base(p))
	if strings.Contains(b, "migration") || b == "schema.prisma" {
		return true
	}
	parts := strings.Split(low, "/")
	for _, seg := range parts[:len(parts)-1] {
		switch seg {
		case "migrations", "migration", "migrate", "alembic", "prisma":
			return true
		}
	}
	return false
}

func isAPIContractFilePath(p string) bool {
	p = path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "./"))
	if p == "" || p == "." || isTestFilePath(p) {
		return false
	}
	low := strings.ToLower(p)
	for _, suf := range []string{".proto", ".graphql", ".gql", ".avsc"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	b := strings.ToLower(path.Base(p))
	if (strings.Contains(b, "openapi") || strings.Contains(b, "swagger")) &&
		(strings.HasSuffix(b, ".yaml") || strings.HasSuffix(b, ".yml") || strings.HasSuffix(b, ".json")) {
		return true
	}
	parts := strings.Split(low, "/")
	for _, seg := range parts[:len(parts)-1] {
		switch seg {
		case "api", "proto", "schemas", "contracts":
			return true
		}
	}
	return false
}

// triggeredPRDormantLanes returns dormant PR lanes triggered deterministically
// by the diff's changed file paths.
func triggeredPRDormantLanes(changedFiles []string) []RoastLaneSpec {
	var wantDep, wantMig, wantAPI, wantTest bool
	for _, raw := range changedFiles {
		p := strings.TrimSpace(raw)
		if p == "" || ReviewExcluded(p) {
			continue
		}
		if isDependencyFilePath(p) {
			wantDep = true
		}
		if isDataMigrationFilePath(p) {
			wantMig = true
		}
		if isAPIContractFilePath(p) {
			wantAPI = true
		}
		if isTestFilePath(p) {
			wantTest = true
		}
	}
	want := map[string]bool{
		"dependency":               wantDep,
		"data-migrations":          wantMig,
		"api-contract":             wantAPI,
		"test-causality-lifecycle": wantTest,
		"test-suite-cost":          wantTest,
	}
	var out []RoastLaneSpec
	for _, s := range prLaneSpecs {
		if want[s.Name] {
			out = append(out, s)
		}
	}
	return out
}

// selectPRLanes combines static active PR lanes with diff-triggered dormant PR
// lanes (preserving prLaneSpecs order and applying late-round narrowing on round >= 2).
func selectPRLanes(round int, priorFindingLanes, changedFiles []string) []RoastLaneSpec {
	active := map[string]bool{}
	for _, s := range activeRoastLanes(ModePR, round) {
		active[s.Name] = true
	}
	for _, s := range triggeredPRDormantLanes(changedFiles) {
		active[s.Name] = true
	}
	var all []RoastLaneSpec
	for _, s := range prLaneSpecs {
		if active[s.Name] {
			all = append(all, s)
		}
	}
	if round < 2 {
		return all
	}
	keep := map[string]bool{
		"regression":        true,
		"correctness":       true,
		"concurrency-async": true,
	}
	bundleByName := make(map[string][]string, len(prScoutBundles))
	for _, b := range prScoutBundles {
		bundleByName[b.Name] = b.Lanes
	}
	for _, lane := range priorFindingLanes {
		name := strings.TrimSpace(lane)
		if name == "concurrency" {
			name = "concurrency-async"
		}
		if members, ok := bundleByName[name]; ok {
			for _, m := range members {
				keep[m] = true
			}
			continue
		}
		if name != "" && name != "all-lanes" {
			keep[name] = true
		}
	}
	var out []RoastLaneSpec
	for _, s := range all {
		if keep[s.Name] {
			out = append(out, s)
		}
	}
	if len(out) < 2 {
		return all
	}
	return out
}
