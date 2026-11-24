#!/usr/bin/env python3
"""Lead merge: worker candidate files -> canonical ledgers. Idempotent per worker file."""
import json, subprocess, sys, os, re
D = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
S = '/var/home/alepar/.aisw/profiles/claude/claude-2/skills/deep-research/scripts'
FAM = {'literal', 'synonym', 'disciplinary', 'entity', 'source-specific', 'counterevidence',
       'citation-neighborhood', 'vocabulary-probe', 'delta'}
ST = {'academic': 'academic', 'web': 'web', 'documentation': 'documentation', 'book': 'book',
      'code': 'code', 'news': 'news'}

def jl(p):
    return [json.loads(l) for l in open(p) if l.strip()] if os.path.exists(p) else []

def run(script, *args):
    r = subprocess.run([sys.executable, f'{S}/{script}', *args], capture_output=True, text=True)
    if r.returncode != 0:
        print('ERR', script, r.stderr[:300]); return None
    return json.loads(r.stdout.strip().splitlines()[0]) if r.stdout.strip().startswith('{') else None

def norm(u):
    return re.sub(r'/+$', '', u.strip())

def main(files):
    done_q = {r['query_id'] for r in jl(f'{D}/queries.jsonl')}
    done_r = {r['retrieval_id'] for r in jl(f'{D}/retrievals.jsonl')}
    cand = jl(f'{D}/workers/candidates.jsonl')
    seen = {(c['source_id'], c['quote']) for c in cand}
    for f in files:
        w = json.load(open(f)); fid = w['facet']
        url2sid = {}
        labels = {}
        for s in w.get('sources', []):
            out = run('citation_manager.py', 'register-source', '--dir', D, '--json', json.dumps({
                'raw_url': s['url'], 'title': s.get('title', ''), 'authors': s.get('authors') or None,
                'year': str(s['year']) if s.get('year') else None,
                'source_type': ST.get(s.get('source_type'), 'web')}))
            if out:
                url2sid[norm(s['url'])] = out['source_id']
                labels[out['source_id']] = {'label': s.get('label'), 'note': s.get('note'), 'facet': fid}
        lab = json.load(open(f'{D}/workers/source_labels.json')) if os.path.exists(f'{D}/workers/source_labels.json') else {}
        for k, v in labels.items():
            lab.setdefault(k, v)
        json.dump(lab, open(f'{D}/workers/source_labels.json', 'w'), indent=1)
        with open(f'{D}/retrievals.jsonl', 'a') as fh:
            for r in w.get('retrievals', []):
                if r['retrieval_id'] in done_r: continue
                row = {'retrieval_id': r['retrieval_id'], 'query_id': r.get('query_id'),
                       'tool': r.get('tool', 'search -m extract'), 'url': r['url'],
                       'document_key': norm(r.get('document_key') or r['url']),
                       'status': r['status'], 'content_scope': r.get('content_scope', 'none' if r['status'] == 'failed' else 'full'),
                       'error': r.get('error'), 'error_category': r.get('error_category')}
                if 'verbatim' in r: row['verbatim'] = r['verbatim']
                fh.write(json.dumps(row) + '\n'); done_r.add(r['retrieval_id'])
        qrel = {}
        with open(f'{D}/workers/candidates.jsonl', 'a') as ch:
            for p in w.get('passages', []):
                sid = url2sid.get(norm(p['url']))
                if not sid:
                    print('NO SOURCE for passage', p['url'][:80]); continue
                if (sid, p['quote']) in seen: continue
                out = run('evidence_store.py', 'add', '--dir', D, '--json', json.dumps({
                    'source_id': sid, 'quote': p['quote'], 'locator': p.get('locator') or '',
                    'evidence_type': 'direct_quote' if p.get('verbatim', True) else 'paraphrase',
                    'retrieval_query': None, 'retrieval_id': p.get('retrieval_id'),
                    'capture_tool': p.get('capture_tool', 'search -m extract'),
                    'verbatim': bool(p.get('verbatim', True))}))
                if not out: continue
                ch.write(json.dumps({'facet': fid, 'source_id': sid, 'evidence_id': out['evidence_id'],
                                     'quote': p['quote'], 'supports': p.get('supports', ''),
                                     'stance': p.get('stance', 'support'), 'url': p['url']}) + '\n')
                seen.add((sid, p['quote']))
        with open(f'{D}/queries.jsonl', 'a') as fh:
            for q in w.get('queries', []):
                if q['query_id'] in done_q: continue
                sids = sorted({url2sid[norm(u)] for u in q.get('relevant_urls', []) if norm(u) in url2sid})
                fam = q.get('family') if q.get('family') in FAM else 'literal'
                fh.write(json.dumps({
                    'query_id': q['query_id'], 'round': int(q.get('round', 1)), 'facet_ids': [fid],
                    'gap': q.get('gap', ''), 'family': fam, 'query': q['query'],
                    'provider': 'search-cli:' + q.get('mode', 'general'),
                    'expected_evidence': q.get('expected_evidence', ''), 'result_source_ids': sids,
                    'new_relevant_source_ids': sids, 'coverage_changed': bool(q.get('coverage_changed', bool(sids))),
                    'notes': q.get('notes', ''), 'status': q.get('status', 'success'),
                    'error': q.get('error'), 'error_category': q.get('error_category'),
                    'provider_failures': q.get('provider_failures') or [],
                    'results_considered': q.get('results_considered')}) + '\n')
                done_q.add(q['query_id'])
        print(fid, 'sources', len(url2sid), 'passages', len(w.get('passages', [])),
              'queries', len(w.get('queries', [])), 'retrievals', len(w.get('retrievals', [])),
              'counter', w.get('counterevidence'))

if __name__ == '__main__':
    main(sys.argv[1:])
