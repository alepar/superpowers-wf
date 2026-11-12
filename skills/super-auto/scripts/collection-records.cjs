// Pure collection shape/provenance validation shared by collection and read-only gates.
const path=require('node:path'),crypto=require('node:crypto');
const validCollection = r => r && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(r.invocationId) &&
 typeof r.workspace==='string' && path.isAbsolute(r.workspace) &&
 (r.reviewPath===null || (typeof r.reviewPath==='string' && path.isAbsolute(r.reviewPath))) &&
 typeof r.review==='string' && r.review.trim()!=='' && typeof r.settled==='boolean' &&
 Array.isArray(r.required) && r.required.every(f=>typeof f==='string' && f!=='' && !path.isAbsolute(f) && !f.split(/[\\/]/).includes('..')) &&
 (r.complete===undefined || typeof r.complete==='boolean') &&
 (r.gaps===undefined || (Array.isArray(r.gaps) && r.gaps.every(g=>typeof g==='string' && g!==''))) &&
 (r.files===undefined || (Array.isArray(r.files) && r.files.every(f=>f && typeof f.path==='string' && f.path!=='' && !path.isAbsolute(f.path) && !f.path.split(/[\\/]/).includes('..') && /^[a-f0-9]{64}$/.test(f.sha256)))) &&
 (!r.complete || (r.settled && Array.isArray(r.gaps) && r.gaps.length===0 &&
 (r.reviewPath===null ? r.review==='no work landed' : r.files?.some(f=>f.path==='final-review-'+r.invocationId+'.md'))));
const recordHash=r=>crypto.createHash('sha256').update(JSON.stringify(r)).digest('hex');
const sameBundle=(a,b)=>a.workspace===b.workspace&&JSON.stringify(a.required)===JSON.stringify(b.required);
const sameRecovery=(a,b)=>JSON.stringify(a)===JSON.stringify(b);
const sameResult=(a,b)=>a.invocationId===b.invocationId&&sameBundle(a,b)&&a.reviewPath===b.reviewPath&&a.review===b.review&&a.settled===b.settled&&sameRecovery(a.recovery,b.recovery);
function collectionHistory(text){
 const latest=new Map(),history=new Map(),completed=new Map();let approvals=false,errors=0;
for(const line of text.split('\n')){
 if(/^[A-Za-z][A-Za-z0-9-]*:/.test(line))approvals=line==='approvals:';
 if(!line.startsWith('- review-collection'))continue;
 try{
  if(!approvals||!line.startsWith('- review-collection · '))throw Error();
  const r=JSON.parse(line.slice('- review-collection · '.length));if(!validCollection(r))throw Error();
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
module.exports={validCollection,recordHash,sameBundle,sameResult,collectionHistory,CLUSTER_STATES,clusterNeedsResult,clusterStateGaps,stampClusterState};
