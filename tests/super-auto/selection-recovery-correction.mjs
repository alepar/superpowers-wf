import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import cp from 'node:child_process';
import {createHash} from 'node:crypto';
import assert from 'node:assert/strict';
const root=process.cwd(),tmp=fs.mkdtempSync(path.join(os.tmpdir(),'selection-correction-')),repo=path.join(tmp,'repo'),ws=path.join(tmp,'workspace');
fs.mkdirSync(repo);fs.mkdirSync(ws);
const run=path.join(repo,'runs/current/run.md'),ledger=path.join(ws,'progress.md'),ri=path.join(root,'skills/super-code/scripts/review-inputs'),rs=path.join(root,'skills/super-auto/scripts/report-status');
const write=(p,t)=>{fs.mkdirSync(path.dirname(p),{recursive:true});fs.writeFileSync(p,t)};
const exec=(c,a,cwd=repo)=>cp.execFileSync(c,a,{cwd,encoding:'utf8'}).trim();
const git=(...a)=>exec('git',['-c','maintenance.auto=false','-c','gc.auto=0',...a]);
let failed=0,passed=0,n=0;
function check(name,f){if(process.env.TEST_FILTER&&!name.includes(process.env.TEST_FILTER))return;try{f();passed++;console.log('PASS '+name)}catch(e){failed++;console.error('FAIL '+name+': '+e.stack)}}
function commit(){git('add','.');git('commit','-qm','snapshot '+n++);return git('rev-parse','HEAD')}
function selection(head,out=path.join(tmp,'selection-'+n++)){const r=cp.spawnSync('bash',[ri,'--ledger',ledger,'--base',base,'--head',head,'--out-dir',out],{cwd:repo,encoding:'utf8'});return {...r,out,data:JSON.parse(fs.readFileSync(path.join(out,'review-inputs.json')))}}
function collect(...a){return cp.spawnSync('bash',[rs,'--collect',run,...a],{encoding:'utf8'})}
console.log('implementation identities: '+JSON.stringify({head:exec('git',['rev-parse','HEAD'],root),reviewInputsSha256:createHash('sha256').update(fs.readFileSync(path.join(root,'skills/super-code/scripts/review-inputs.mjs'))).digest('hex')}));
const report='## Verdict\nready\n## Must fix before landing\n- product.txt:1 — retained concrete finding\n## Untested scope\n- none\n## Deferred OK\n- none\n';
git('init','-q');git('config','user.email','fixture@example.test');git('config','user.name','Fixture');
write(run,'flags: skipPlanRoast=false skipCodeRoast=false\nphase: code\napprovals:\n');write(path.join(repo,'product.txt'),'before\n');const base=commit();
write(ledger,'Launch: args '+JSON.stringify({epicId:'fixture',integrationBranch:'fixture',integrationWorktree:repo,invocationId:'bounded'})+'\n');
const args=['--invocation','probe','--workspace',ws,'--review','none','--verdict','UNAVAILABLE'];assert.equal(collect(...args).status,3);
const old=fs.readFileSync(run,'utf8');const source=path.join(ws,'final-review-probe.md');write(source,report);
assert.equal(collect('--invocation','probe','--workspace',ws,'--review',source,'--verdict','ready','--recover-null').status,0);
assert(fs.readFileSync(run,'utf8').includes(old.trimEnd()));write(path.join(repo,'product.txt'),'after\n');const recovered=fs.readFileSync(run,'utf8'),head=commit();
check('real recovered collector history grants only validated omission authority',()=>{const s=selection(head);assert.equal(s.status,0,s.stdout+s.stderr);assert.deepEqual(s.data.gaps,[])});
for(const mode of ['all markers','last marker','forged predecessor','changed recovered verdict','changed required','changed path'])check('reject '+mode,()=>{
 const lines=recovered.split('\n'),indices=lines.flatMap((l,i)=>l.startsWith('- review-collection · ')?[i]:[]),last=indices.at(-1);
 for(const i of indices){const r=JSON.parse(lines[i].split(' · ')[1]);if(r.recovery){if(mode==='all markers'||(mode==='last marker'&&i===last))delete r.recovery;else if(mode==='forged predecessor')r.recovery.recordSha256='0'.repeat(64);else if(mode==='changed recovered verdict'&&i===last)r.review='not ready';else if(mode==='changed required')r.required=['different'];else if(mode==='changed path')r.reviewPath=path.join(ws,'other.md')};lines[i]='- review-collection · '+JSON.stringify(r)}
 write(run,lines.join('\n'));const s=selection(commit());assert.equal(s.status,3);assert.equal(s.data.omitted.length,0);assert(s.data.gaps.length);write(run,recovered);
});
check('reject hash-linked but invalid complete null predecessor',()=>{
 const lines=recovered.split('\n'),records=lines.flatMap((line,i)=>line.startsWith('- review-collection · ')?[{i,r:JSON.parse(line.split(' · ')[1])}]:[]);
 const predecessor=records.filter(({r})=>r.reviewPath===null).at(-1);predecessor.r.complete=true;predecessor.r.gaps=[];
 const digest=createHash('sha256').update(JSON.stringify(predecessor.r)).digest('hex');
 for(const record of records){if(record.r.recovery)record.r.recovery.recordSha256=digest;lines[record.i]='- review-collection · '+JSON.stringify(record.r)}
 write(run,lines.join('\n'));const invalid=selection(commit());assert.equal(invalid.status,3);assert.equal(invalid.data.omitted.length,0);write(run,recovered);
});
write(run,recovered);
// This actual copied run record has no sibling archive. Its name cannot authorize omission,
// but the captured independent product hunk is still available for a bounded review.
write(path.join(repo,'fixtures/captured/run.md'),recovered);const nestedHead=commit();
const s=selection(nestedHead,path.join(ws,'assembled/final-review-bounded-final'));
check('nested historical provenance retains source availability without omission or whole-range readiness',()=>{assert.equal(s.status,3);assert.equal(s.data.sourceAvailable,true);assert.equal(s.data.wholeRangeReady,false);assert(s.data.changed.includes('product.txt'));assert.equal(s.data.omitted.length,0);assert(s.data.gaps.some(g=>g.includes('fixtures/captured/run.md')))});
check('large captured range does not lose source to redundant diffstat argv',()=>{
 // Enough real long Git paths to exceed this host's argument limit. Selection must
 // ask Git for the whole range directly when no path has omission authority.
 const prefix=Array.from({length:4},(_,i)=>('segment'+i+'-').padEnd(180,'x')).join('/');
 const limit=Number(exec('getconf',['ARG_MAX'])),count=Math.ceil(limit/(prefix.length+12))+80;
 console.log('large range fixture: '+JSON.stringify({argMax:limit,files:count,pathPrefixBytes:prefix.length}));
 for(let i=0;i<count;i++)write(path.join(repo,prefix,'file-'+i+'.txt'),'captured source '+i+'\n');
 const wide=selection(commit());assert.equal(wide.status,3,wide.stderr);assert.equal(wide.data.sourceAvailable,true,wide.data.gaps.at(-1));assert.equal(wide.data.omitted.length,0);assert(wide.data.changed.length>=count);assert(!wide.data.gaps.some(g=>g.includes('E2BIG')));
});
console.log(JSON.stringify({passed,failed,tmp,base,head:nestedHead,sourceHead:git('rev-parse','HEAD')}));if(!process.env.KEEP_FIXTURES&&!failed)fs.rmSync(tmp,{recursive:true,force:true});process.exitCode=failed?1:0;
