#!/usr/bin/env python3
"""Generate facet dossiers from the canonical ledgers (supported claims only)."""
import json, os
D = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
jl = lambda p: [json.loads(l) for l in open(f'{D}/{p}') if l.strip()]
src = jl('sources.jsonl'); num = {s['source_id']: i + 1 for i, s in enumerate(src)}
sb = {s['source_id']: s for s in src}
ev = {e['evidence_id']: e for e in jl('evidence.jsonl')}
claims = {c['claim_id']: c for c in jl('claims.jsonl')}
cand = jl('workers/candidates.jsonl')
cmap = json.load(open(f'{D}/workers/claim_map.json'))
labels = json.load(open(f'{D}/workers/source_labels.json'))
GROUPS = [('empirical', 'Empirical studies'), ('foundational', 'Foundational texts'),
          ('vendor-guidance', 'Vendor guidance and tool documentation'),
          ('engineering-writeup', 'Engineering write-ups'),
          ('practitioner-opinion', 'Practitioner opinion')]
META = {
 'f1': ('F1', 'Upfront versus emergent abstractions and seams',
  "What do empirical studies and the foundational and practitioner literature say about deciding abstractions and module boundaries upfront versus letting them emerge?",
  "The literature does not support either extreme. Parnas's criterion (hide the decisions likely to change) is a rule for where a boundary goes, not an instruction to add boundaries. The empirical record splits by scale and by whether the variation is real: a calibrated cost model and one firm's data show architecture neglect is expensive in large systems, while controlled experiments, a co-change study and a cost-to-fix study show that structure added without a present need can cost maintenance effort and that deferring a decision is often cheap. The practical reading for a small, agent-built change is that the default is no new structure, and a boundary needs a present reason.",
  "The evidence on upfront architecture comes from large human-built systems and a parametric model; none of it is about changes of the size one workflow run produces. The pattern experiments are small and old, and their authors still recommend the pattern as a default when in doubt. No empirical test of the rule of three, fitness functions or the last responsible moment was found; those rest on practitioner argument. Ousterhout's book text was not retrieved; his position is taken from a published debate."),
 'f2': ('F2', 'Seams that pay upfront, premature abstractions and decision tests',
  "Which seams reliably pay for themselves when placed upfront, which abstractions are usually premature, and what decision tests do authors propose?",
  "Authors converge on a short list of seams worth placing early: dependencies that are out of process, nondeterministic or not owned (databases, queues, web services, the filesystem, time and randomness), because those are what tests must control and what is costly to retrofit. They also converge that an interface with a single implementation, a layer that only forwards, and an abstraction extracted before the variation exists are the usual premature ones. The decision tests are concrete: is the dependency volatile in Seemann's sense; is there a realistic consumer now (Go); are there two implementations or a real inversion need (Rentea). Almost all of this is practitioner and vendor guidance. The one empirical study shows developers do mock external resources most and that mocks carry a maintenance cost.",
  "Only one empirical study (mocking practice) is in this dossier; everything else is argument from experience. Counter-positions are real: testability-driven indirection is called design damage, and Google reports that mock-heavy tests were costly and found few bugs, which argues for few seams and for fakes or real implementations behind them. Texts not retrieved: the Go proverbs, Bernhardt's talk content, Cockburn's own caveats, Beck's test desiderata. The Seemann text is a pre-publication draft."),
 'f3': ('F3', 'How LLM coding agents handle architecture and abstraction decisions',
  "How do LLM coding agents handle architecture and abstraction decisions, and which design artefact do they follow most reliably?",
  "Both failure modes are documented, and they are not the same failure. Measured studies mostly show under-structuring and bloat: duplication, God Classes, monoliths, verbosity and erosion that grow as agents extend their own code. Over-building is documented by vendor guidance for specific models and by a scope benchmark, and is strongly sensitive to an explicit scope statement. Generic design prompting has weak or no measured effect on quality, and prompt-level quality guidance improves the starting point without changing how fast code degrades. Structural artefacts do better than prose: a program skeleton cut test error and erosion, tests given with the problem raise success, and an architect role improved executability in one ablation. A plan-first prompt lowered strict pass rate in one benchmark, and one vendor keeps its planner deliberately high-level to avoid cascading errors.",
  "No retrieved study measures unrequested abstractions directly; the closest paper was behind a verification wall. No ablation compares prose, signatures, tests and diagrams head to head. Several studies are preprints on single benchmarks. The vendor statement about over-engineering names specific model versions and may not transfer to others. The MetaGPT ablation's sample size was not verified."),
 'f4': ('F4', 'What comparable agentic development systems do at the architecture step',
  "What do comparable agentic development systems do between specification and task decomposition, and what is reported to work and to fail?",
  "Comparable systems fall into three groups. Spec-driven tools (Spec Kit, Kiro) emit a design document plus data model and contracts before tasks; Spec Kit alone pairs this with explicit simplicity and anti-abstraction gates that require a written justification for extra structure. BMAD narrows its architecture document to decisions on which independently built units could choose incompatibly, and says most changes need no architecture step. Parallel-agent write-ups (Cursor, Anthropic's compiler build) coordinate through tasks, locks and tests, not through an interface-design stage. Reported failures are consistent: heavy spec workflows are overkill for small changes, produce a review burden, and agents both ignore and over-follow the instructions; role pipelines shift failures from design to verification.",
  "Most of this dossier is vendor documentation describing intent, not measured outcomes. Primary documentation for OpenSpec, Tessl, Agent OS, Devin, OpenHands and the plan modes of several tools was not fetched. The figures attributed to an aggregator article are secondary and were not checked against the underlying preprints. No study isolates the effect of an architecture step on parallel decomposition."),
 'f5': ('F5', 'Interface contracts as the coordination mechanism for parallel work',
  "What does the evidence say about interface contracts as the coordination mechanism for parallel implementation, and about the cost of getting them wrong early?",
  "For human teams the classic finding is double-edged: interfaces let people work in isolation, and incomplete interface specifications let teams build on different assumptions that surface only at integration. For agents the same pattern is now measured: two agents integrate far worse than one as specification detail is removed, restoring the full specification recovers the single-agent ceiling, and a harness that records and checks interface commitments outperforms free-form messaging. The counter-position is also measured or reported: on real merged pull-request pairs semantic interference was almost absent, and several teams prefer frequent merging, single-threaded writes or planner-issued tasks to agreed contracts. The cost of a wrong early interface is known for published APIs (breaking releases are common and break affected clients) but not for a contract fixed inside one parallel build.",
  "The agent studies use constructed tasks (class-level integration, synthetic interface changes); the one test on real pull-request pairs found almost no interference, so the size of the problem in ordinary decompositions is unknown. No study prices a wrong early interface in a parallel agent build. Baldwin and Clark's design-rules text was blocked. The merge-conflict studies are human-only and predate agents."),
}

def bib(nums):
    return '\n'.join(f"[{n}] [{src[n-1]['title']}]({src[n-1]['raw_url']})" for n in sorted(nums))

rows = []
for d, (fid, title, question, summary, limits) in META.items():
    did = f'dossier-{d}'
    items = [m for m in cmap if m['sec'] == f'{did}:findings' and claims[m['claim_id']]['support_status'] == 'supported']
    used = set(); cids = []; eids = set(); sids = set()
    def line(m):
        c = claims[m['claim_id']]; e = c['evidence_ids'][0]; s = c['cited_source_ids'][0]
        used.add(num[s]); cids.append(c['claim_id']); eids.add(e); sids.add(s)
        q = ev[e]['quote'].replace('\n', ' ').strip()
        return (f"- {c['text'].rstrip('.')} [{num[s]}]. <!-- claim: {c['claim_id']}; evidence: {e}; source: {s} -->\n"
                f"  > \"{q}\" ({ev[e].get('locator') or 'passage'})")
    body = []
    main = [m for m in items if cand[m['cand']]['stance'] != 'counter']
    counter = [m for m in items if cand[m['cand']]['stance'] == 'counter']
    for key, head in GROUPS:
        g = [m for m in main if labels[cand[m['cand']]['source_id']]['label'] == key]
        if g:
            body.append(f"### {head}\n\n" + '\n'.join(line(m) for m in g))
    ctext = '\n'.join(line(m) for m in counter) or 'No contrary passage was retained for this facet.'
    notes = '\n'.join(f"- [{num[s]}] {labels[s]['label']}: {labels[s].get('note') or ''}" for s in sorted(sids, key=lambda x: num[x]))
    md = f"""# Dossier {fid}: {title}

This dossier is a derived reading artefact, not an original source. Each finding is one registered
claim with the exact passage that supports it. Labels separate empirical studies from guidance and
opinion.

## Summary

{summary}

## Facet Questions and Scope

<!-- facet: {fid} -->

{question}

## Source Groups and Findings

{chr(10).join(x + chr(10) for x in body)}
## Counterevidence and Disagreements

Passages the retrieval worker recorded as running against the facet's leading position:

{ctext}

## Methodological Limits and Open Gaps

{limits}

Source notes:

{notes}

## Bibliography

{bib(used)}
"""
    open(f'{D}/{did}.md', 'w').write(md)
    rows.append({'id': did, 'path': f'{did}.md', 'facet_ids': [fid], 'source_ids': sorted(sids),
                 'evidence_ids': sorted(eids), 'claim_ids': cids, 'status': 'complete'})
    print(did, len(items), 'claims')
m = json.load(open(f'{D}/run_manifest.json'))
m['reporting'] = {'output_mode': 'markdown', 'final_report_path': 'REPORT.md', 'dossiers': rows}
m['artifact_paths']['report'] = 'REPORT.md'
json.dump(m, open(f'{D}/run_manifest.json', 'w'), indent=1)
