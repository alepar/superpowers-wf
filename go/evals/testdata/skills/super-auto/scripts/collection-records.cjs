// Pure collection shape/provenance validation shared by collection and read-only gates.
const fs=require('node:fs'),path=require('node:path'),crypto=require('node:crypto');
const validCollection = r => r && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(r.invocationId) &&
 typeof r.workspace==='string' && path.isAbsolute(r.workspace) &&
 (r.reviewPath===null || (typeof r.reviewPath==='string' && path.isAbsolute(r.reviewPath))) &&
 typeof r.review==='string' && r.review.trim()!=='' && typeof r.settled==='boolean' &&
 Array.isArray(r.required) && r.required.every(f=>typeof f==='string' && f!=='' && !path.isAbsolute(f) && !f.split(/[\\/]/).includes('..')) &&
 (r.complete===undefined || typeof r.complete==='boolean') &&
 (r.archive===undefined || (typeof r.archive==='string' && /^reviews\/(?!\.\.?$)[^/\\]+$/.test(r.archive))) &&
 (r.gaps===undefined || (Array.isArray(r.gaps) && r.gaps.every(g=>typeof g==='string' && g!==''))) &&
 (r.files===undefined || (Array.isArray(r.files) && r.files.every(f=>f && typeof f.path==='string' && f.path!=='' && !path.isAbsolute(f.path) && !f.path.split(/[\\/]/).includes('..') && /^[a-f0-9]{64}$/.test(f.sha256)))) &&
 (!r.complete || (r.settled && Array.isArray(r.gaps) && r.gaps.length===0 &&
 (r.reviewPath===null ? r.review==='no work landed' : r.files?.some(f=>f.path==='final-review-'+r.invocationId+'.md'))));
// Run scope (r3-sonnet .2). The engine copies a predecessor's whole records
// tree into its successor: run.md with its review-collection rows, and
// reviews/ with their archives. The run is the directory that holds records/
// (the engine's runs/<run>/records layout). Whether it is a successor, and of
// which run, is passed in opts.predecessor (from the engine's {predecessor}
// binding, "" for none); when opts.predecessor is omitted on an absolute path,
// legacy runs fall back to the run_started record opening journal.jsonl beside
// records/ (kind 1, its Run and Predecessor). An unreadable record, or one of
// another run, is no provenance: the run is read as not a successor. The name
// is never parsed. A row is this run's when it carries this run's id, or,
// untagged, when its workspace is under this run's own records/ directory. Any
// other row is a predecessor's in a successor (it never blocks and is not
// counted), and is counted as before in a run that is not one. scope is null
// when run.md is not in a records/ directory: nothing is scoped. opts: records,
// a repository-relative records directory (dispatch-text's git tree, which
// holds no journal: no provenance there); predecessor, the engine-provided
// predecessor run id ("" for none).
const RUN_STARTED=1, JOURNAL_HEAD=4<<20;
function runScope(runMd,opts={}){
 const dir=opts.records!==undefined?opts.records:path.dirname(path.resolve(runMd));
 const norm=dir.split(path.sep).join('/');
 if(path.posix.basename(norm)!=='records')return null;
 const run=path.posix.basename(path.posix.dirname(norm));
 let predecessor=null;
 if(opts.predecessor!==undefined){
  if(typeof opts.predecessor==='string'&&opts.predecessor!=='')predecessor=opts.predecessor;
 }else if(path.isAbsolute(dir))try{
  const fd=fs.openSync(path.join(path.dirname(dir),'journal.jsonl'),'r');
  try{
   const buf=Buffer.alloc(JOURNAL_HEAD),n=fs.readSync(fd,buf,0,JOURNAL_HEAD,0),nl=buf.subarray(0,n).indexOf(10);
   const r=JSON.parse(buf.subarray(0,nl<0?n:nl).toString('utf8'));
   if(r&&r.Kind===RUN_STARTED&&r.Run===run&&r.Data&&typeof r.Data.Predecessor==='string'&&r.Data.Predecessor!=='')predecessor=r.Data.Predecessor;
  }finally{fs.closeSync(fd)}
 }catch{}
 return {run,records:path.isAbsolute(dir)?dir:null,successor:predecessor!==null,predecessor};
}
// ownRecord: r is the scope's run's. An untagged row is placed by the run's own
// records prefix (absolute), or, for a repository-relative scope, by the run's
// "/<run>/records/" segment; never by the last "records" component.
function ownRecord(r,scope){
 if(!scope)return true;
 if(typeof r.run==='string'&&r.run!=='')return r.run===scope.run;
 const ws=typeof r.workspace==='string'?path.resolve(r.workspace):'';
 const placed=scope.records!==null?(ws+path.sep).startsWith(scope.records+path.sep):(ws+'/').includes('/'+scope.run+'/records/');
 return placed||!scope.successor;
}
// evidenceId: the identity a new row's evidence takes: the invocation id,
// qualified by the run in a successor, so it never writes into, or names, the
// archive it inherited. The collector records it on the row as archive
// (reviews/<evidenceId>); archiveOf reads it back, and a row without one (an
// earlier collector's) keeps the legacy reviews/<invocationId>, its files
// checked against their recorded digests. sourcePrefix is the finding-source
// id prefix of the row's evidence (<prefix>/<part>).
const evidenceId=(r,scope)=>scope&&scope.successor?r.invocationId+'@'+scope.run:r.invocationId;
const archiveOf=r=>typeof r.archive==='string'?r.archive:'reviews/'+r.invocationId;
const sourcePrefix=r=>path.posix.basename(archiveOf(r));
const recordHash=r=>crypto.createHash('sha256').update(JSON.stringify(r)).digest('hex');
const sameBundle=(a,b)=>a.workspace===b.workspace&&JSON.stringify(a.required)===JSON.stringify(b.required);
const sameRecovery=(a,b)=>JSON.stringify(a)===JSON.stringify(b);
const sameResult=(a,b)=>a.invocationId===b.invocationId&&sameBundle(a,b)&&a.reviewPath===b.reviewPath&&a.review===b.review&&a.settled===b.settled&&sameRecovery(a.recovery,b.recovery);
// approvalRecords is the run's approval records, in order: from its run record (run.json beside
// run.md) when format.json marks the run (sw-y7pu 6c), else from run.md's approvals block, the
// legacy read. Each is {type, data, line} (line: the rendered `- <type> · <json>`); a legacy line
// that names a record but is outside the block or does not parse is {type, data: null, line,
// malformed: true}, counted by its reader. A marker without run.json throws.
// keepsRecord: format.json beside run.md marks the run as keeping the run record.
function keepsRecord(runMd){
 try{const f=JSON.parse(fs.readFileSync(path.join(path.dirname(runMd),'format.json'),'utf8'));return !!f&&f.run===1}catch(e){if(e.code==='ENOENT')return false;throw e}
}
function approvalRecords(runMd){
 const dir=path.dirname(runMd);let format={};
 try{format=JSON.parse(fs.readFileSync(path.join(dir,'format.json'),'utf8'))}catch(e){if(e.code!=='ENOENT')throw e}
 if(format&&format.run===1){
  const rec=JSON.parse(fs.readFileSync(path.join(dir,'run.json'),'utf8'));
  if(!rec||![1,2].includes(rec.v)||!Array.isArray(rec.approvals))throw Error('run.json is not a version 1 or 2 run record');
  return rec.approvals.map((a,i)=>({type:a.type,data:a.data,line:'- '+a.type+' · '+JSON.stringify(a.data),index:i}));
 }
 let text='';try{text=fs.readFileSync(runMd,'utf8')}catch(e){if(e.code!=='ENOENT')throw e}
 return legacyApprovalRecords(text);
}
// legacyApprovalRecords reads the approvals block of run.md text written before the run record:
// `- <type> · <json>` lines inside it. A line that names a record (any `- review-collection…`
// line included) outside the block, without ` · `, or whose JSON does not parse, is malformed.
// Lines inside a ``` or ~~~ fence are examples, not records.
function legacyApprovalRecords(text){
 const out=[];let approvals=false,fence=null;
 for(const [index,line] of text.split(/\r?\n/).entries()){
  const f=/^\s*(```|~~~)/.exec(line);
  if(f){fence=fence===null?f[1]:(fence===f[1]?null:fence);continue}
  if(fence!==null)continue;
  if(/^[A-Za-z][A-Za-z0-9-]*:/.test(line))approvals=line==='approvals:';
  const m=/^- ([a-z][a-z0-9-]*)/.exec(line);
  if(!m)continue;
  const type=line.startsWith('- review-collection')?'review-collection':m[1];
  const head='- '+type+' · ';
  let data=null,reason=!approvals?'outside':!line.startsWith(head)?'form':null;
  if(!reason)try{data=JSON.parse(line.slice(head.length))}catch{reason='json'}
  out.push(reason?{type,data:null,line,lineNo:index+1,malformed:true,reason}:{type,data,line,lineNo:index+1});
 }
 return out;
}
function collectionHistory(records,scope=null){
 const latest=new Map(),history=new Map(),completed=new Map();let errors=0;
 if(typeof records==='string')records=legacyApprovalRecords(records);
for(const rec of records){
 if(rec.type!=='review-collection')continue;
 try{
  if(rec.malformed)throw Error();
  const r=rec.data;if(!validCollection(r))throw Error();
  if(!ownRecord(r,scope))continue; // a predecessor's row
  const old=latest.get(r.invocationId);
  // Collection snapshots are append-only commitments. A later record cannot hide
  // a saved digest (or any other saved input) by dropping it from its manifest.
  if(old?.files?.length){
   const files=new Map((r.files||[]).map(f=>[f.path,f.sha256]));
   for(const f of old.files)if(files.get(f.path)!==f.sha256)throw Error();
  }
  // Provenance is mandatory for the transition and every later recovery snapshot,
  // including when a corrupted record omits the marker instead of changing it.
  if(r.recovery!==undefined||old?.recovery!==undefined||(old?.settled&&old.reviewPath===null&&r.reviewPath!==null)){
   const recovery=r.recovery,base=history.get(recovery?.recordSha256);
   if(!recovery||recovery.kind!=='settled-null'||!base||!base.settled||base.reviewPath!==null||base.review!==recovery.review||
      base.invocationId!==r.invocationId||!sameBundle(base,r)||!r.settled||r.reviewPath!==path.join(r.workspace,'final-review-'+r.invocationId+'.md')||
      !(recordHash(old)===recovery.recordSha256||(old?.reviewPath===r.reviewPath&&old.review===r.review&&sameRecovery(old.recovery,recovery))))throw Error();
  }
  // A failed retry does not erase prior completion, but a changed result cannot
  // inherit it. Consumers must still match each saved file to this basis.
  if(old&&!sameResult(old,r))completed.delete(r.invocationId);
  if(r.complete)completed.set(r.invocationId,r);
  latest.set(r.invocationId,r);history.set(recordHash(r),r);
 }catch{errors++}
}
 return {latest,completed,errors};
}

// ClusterState: the closed enum on every cluster record of assembled/clusters.json.
// `dispatched` clusters need a cluster report; `skipped` clusters (with a skipReason) are
// complete without one. Skip is NEVER inferred from absence: a missing cluster report or a
// missing state is indistinguishable from a lost cluster, so a record with no state stays a
// blocking defect, unless no cluster of the manifest has a state (a pre-change manifest, below). The state is stamped (stampClusterState) after the dispatch decision and
// before the bundle is archived and hashed; nothing edits an archived manifest afterwards.
const CLUSTER_STATES=Object.freeze(['dispatched','skipped']);
const clusterLabel=(c,n)=>typeof c?.name==='string'&&c.name!==''?c.name:'#'+(n+1);
// Pre-change manifest (legacy rule): no cluster carries any state, so the manifest predates
// ClusterState and every cluster needs a result. The moment one cluster carries a state, the
// manifest is stamped and every cluster needs a valid one.
const preChangeManifest=manifest=>!(Array.isArray(manifest?.clusters)?manifest.clusters:[]).some(c=>c?.state!==undefined);
// Whether cluster c of `manifest` needs a result: dispatched, or any cluster of a pre-change manifest.
const clusterNeedsResult=(manifest,c)=>c?.state==='dispatched'||preChangeManifest(manifest);
// Gaps in a manifest's cluster states. hasResult(n) says whether cluster n (0-based) has a result.
function clusterStateGaps(manifest,hasResult){
 const gaps=[],legacy=preChangeManifest(manifest);
 for(const [n,c] of (Array.isArray(manifest?.clusters)?manifest.clusters:[]).entries()){
  const label='cluster '+clusterLabel(c,n);
  if(legacy){if(!hasResult(n))gaps.push(label+': dispatched but has no result')}
  else if(!CLUSTER_STATES.includes(c?.state))gaps.push(label+': no valid state (dispatched or skipped required; skip is never inferred from absence)');
  else if(c.state==='skipped'){if(typeof c.skipReason!=='string'||c.skipReason.trim()==='')gaps.push(label+': skipped without skipReason')}
  else if(!hasResult(n))gaps.push(label+': dispatched but has no result');
 }
 return gaps;
}
// The manifest with each cluster's state set: skipped (with its reason) for a name in `skipped`
// (a Map of name -> reason), dispatched for the rest. Pure; the caller writes the file.
function stampClusterState(manifest,skipped){
 return {...manifest,clusters:manifest.clusters.map(c=>{
  const {state:_s,skipReason:_r,...rest}=c;
  return skipped.has(c.name)?{...rest,state:'skipped',skipReason:skipped.get(c.name)}:{...rest,state:'dispatched'};
 })};
}
module.exports={keepsRecord,approvalRecords,legacyApprovalRecords,runScope,ownRecord,evidenceId,archiveOf,sourcePrefix,validCollection,recordHash,sameBundle,sameResult,collectionHistory,CLUSTER_STATES,clusterNeedsResult,clusterStateGaps,stampClusterState};
