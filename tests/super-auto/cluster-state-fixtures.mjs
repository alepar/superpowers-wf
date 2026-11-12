#!/usr/bin/env node
// Breaks caught: the cluster-state rule (pre-change manifests, dispatched, skipped, mixed) drifting
// between its three checkers. cluster-state-fixtures.json is the one table all of them run against.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import cp from 'node:child_process';
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {createHash} from 'node:crypto';
import {fileURLToPath} from 'node:url';

const root=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const {cases}=JSON.parse(fs.readFileSync(path.join(root,'tests/super-auto/cluster-state-fixtures.json'),'utf8'));
const {clusterStateGaps}=createRequire(import.meta.url)(path.join(root,'skills/super-auto/scripts/collection-records.cjs'));
const reportStatus=path.join(root,'skills/super-auto/scripts/report-status');
const dispatchText=path.join(root,'skills/super-code/scripts/dispatch-text');
const tmp=fs.mkdtempSync(path.join(os.tmpdir(),'cluster-state-fixtures-'));
process.on('exit',()=>fs.rmSync(tmp,{recursive:true,force:true}));
const sha=bytes=>createHash('sha256').update(bytes).digest('hex');
const review='## Verdict\nready\n## Must-fix\nnone\n## Deferred OK\nnone\n## Untested scope\nnone\n';
const manifestOf=c=>({clusters:c.clusters.map(([name,state,skipReason],i)=>({name,...(state?{state}:{}),...(skipReason?{skipReason}:{}),slices:['slices/'+name+'.diff']}))});
const rendered=c=>c.gaps;
let passed=0,failed=0;
function check(checker,c,body){
 try{body();passed++;console.log('PASS '+checker+': '+c.name)}catch(e){failed++;console.error('FAIL '+checker+': '+c.name+'\n'+e.stack)}
}
function bundle(dir,id,c){
 const prefix='final-review-'+id,files=new Map([[prefix+'.md',review]]);
 files.set('assembled/'+prefix+'-final/clusters.json',JSON.stringify(manifestOf(c))+'\n');
 for(const f of ['diffstat.txt','digest.md'])files.set('assembled/'+prefix+'-final/'+f,f+'\n');
 for(const [name] of c.clusters)files.set('assembled/'+prefix+'-final/slices/'+name+'.diff','slice '+name+'\n');
 for(const n of c.reports)files.set(prefix+'.cluster-'+n+'.md',review);
 for(const [rel,bytes] of files){const f=path.join(dir,rel);fs.mkdirSync(path.dirname(f),{recursive:true});fs.writeFileSync(f,bytes)}
 return files;
}
const clusterGaps=text=>text.split('\n').flatMap(l=>{const m=/cluster [^:]+: (?:no valid state|dispatched but|skipped without).*$/.exec(l);return m?[m[0].replace(/^.*?(cluster )/,'$1').replace('; keep source workspace and archive; owner: orchestrator','')]:[]});

for(const [i,c] of cases.entries()){
 // 1. collection-records.cjs, the shared rule itself.
 check('collection-records',c,()=>{
  assert.deepEqual(clusterStateGaps(manifestOf(c),n=>c.reports.includes(n+1)),rendered(c));
 });
 // 2. report-status --collect, the collector.
 check('report-status',c,()=>{
  const id='cs'+i,work=path.join(tmp,'rs'+i,'work'),run=path.join(tmp,'rs'+i,'run.md'),receipt=path.join(tmp,'rs'+i,'collection.json');
  fs.mkdirSync(work,{recursive:true});bundle(work,id,c);
  fs.writeFileSync(run,'flags: skipPlanRoast=false skipCodeRoast=false\nphase: report\napprovals:\n');
  const p=cp.spawnSync('bash',[reportStatus,'--collect',run,'--invocation',id,'--workspace',work,'--review',path.join(work,'final-review-'+id+'.md'),'--verdict','ready','--receipt',receipt],{encoding:'utf8'});
  assert.equal(p.status,c.gaps.length?3:0,p.stdout+p.stderr);
  assert.deepEqual(clusterGaps(p.stdout+p.stderr),rendered(c));
  assert.equal(JSON.parse(fs.readFileSync(receipt,'utf8')).complete,c.gaps.length===0);
 });
 // 3. dispatch-text review-inputs, the read-only reviewer's check of a committed archive.
 check('dispatch-text',c,()=>{
  const id='cs'+i,repo=path.join(tmp,'dt'+i);
  const git=(...a)=>cp.execFileSync('git',['-c','maintenance.auto=false','-c','gc.auto=0',...a],{cwd:repo,encoding:'utf8'}).trim();
  fs.mkdirSync(repo,{recursive:true});git('init','-q');git('config','user.email','fixture@example.test');git('config','user.name','Fixture');
  fs.writeFileSync(path.join(repo,'product.txt'),'before\n');git('add','.');git('commit','-qm','base');const base=git('rev-parse','HEAD');
  const archive=path.join(repo,'docs/run/reviews',id),files=bundle(archive,id,c);
  const record={invocationId:id,workspace:path.join(tmp,'workspace'),reviewPath:path.join(tmp,'workspace','final-review-'+id+'.md'),review:'ready',required:[],settled:true,complete:true,gaps:[],
   files:[...files].map(([p,b])=>({path:p,sha256:sha(b)})).sort((a,b)=>a.path<b.path?-1:1)};
  fs.writeFileSync(path.join(repo,'docs/run/run.md'),'phase: code\napprovals:\n- review-collection · '+JSON.stringify(record)+'\n');
  git('add','.');git('commit','-qm','archive');const head=git('rev-parse','HEAD');
  const ledger=path.join(tmp,'ledger-'+i+'.md'),out=path.join(tmp,'sel-'+i);
  fs.writeFileSync(ledger,'Launch: args '+JSON.stringify({epicId:'fixture',integrationBranch:'fixture',integrationWorktree:repo,invocationId:'reviewer'})+'\n');
  const p=cp.spawnSync('bash',[dispatchText,'review-inputs','--ledger',ledger,'--base',base,'--head',head,'--out-dir',out],{cwd:repo,encoding:'utf8'});
  const data=JSON.parse(fs.readFileSync(path.join(out,'review-inputs.json'),'utf8'));
  assert.equal(p.status,c.gaps.length?3:0,p.stdout+p.stderr+JSON.stringify(data.gaps));
  assert.deepEqual(clusterGaps(data.gaps.join('\n')),rendered(c),JSON.stringify(data.gaps));
  if(!c.gaps.length)assert.deepEqual(data.gaps,[]);
 });
}
console.log(passed+' passed, '+failed+' failed');
process.exit(failed?1:0);
