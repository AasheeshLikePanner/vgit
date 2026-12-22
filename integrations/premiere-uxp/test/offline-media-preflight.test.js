"use strict";
const test=require("node:test"),assert=require("node:assert/strict");
const {createWorkflow}=require("../workflow.js");
const {preflightOfflineMedia}=require("../offline-media-preflight.js");
const tick=()=>new Promise(resolve=>setImmediate(resolve));
function host() {
  const cfg={counts:[1,1,0],v:[],a:[]};
  const track=items=>({getTrackItems:(type,empty)=>{assert.equal(type,1);assert.equal(empty,false);return items;}});
  const seq={guid:"seq",name:"Timeline",getVideoTrackCount:()=>cfg.counts[0],getAudioTrackCount:()=>cfg.counts[1],
    getCaptionTrackCount:()=>cfg.counts[2],getVideoTrack:()=>track(cfg.v),getAudioTrack:()=>track(cfg.a)};
  const proj={guid:"project",name:"Saved",path:"/fixtures/cut.prproj",getActiveSequence:()=>seq};
  const ppro={Constants:{TrackItemType:{CLIP:1}},Project:{getActiveProject:()=>proj},ClipProjectItem:{cast:x=>x}};
  const clip=(value,extra={})=>({getProjectItem:()=>({isSequence:()=>false,isMulticamClip:()=>false,isMergedClip:()=>false,
    isOffline:()=>value,...extra})});
  const key=JSON.stringify([JSON.stringify(["project","seq"]),proj.path]);
  return {cfg,seq,proj,ppro,clip,key,scan:(ms)=>preflightOfflineMedia(ppro,key,ms)};
}
test("online/offline video and audio references counted with bounded slot hints; no names needed",async()=>{
 const h=host();h.cfg.v=[h.clip(false),h.clip(true)];h.cfg.a=[h.clip(true)];const r=await h.scan();
 assert.deepEqual(r,{state:"observed",clips:3,checked:3,offline:2,unknown:0,nested:0,examples:["V1 clip 2","A1 clip 1"]});
});
test("nested, multicam, merged and opaque cannot silently count as online",async()=>{
 const h=host();let forbidden=0;const indirect=method=>h.clip(null,{[method]:()=>true,isOffline:()=>{forbidden++;return false;}});
 h.cfg.v=[indirect("isSequence"),indirect("isMulticamClip"),indirect("isMergedClip"),{getProjectItem:()=>null},
 h.clip("false"),h.clip(false,{isSequence:()=>{throw Error("unsupported");}}),h.clip(true)];
 const r=await h.scan();assert.deepEqual([r.state,r.nested,r.unknown,r.checked,r.offline,forbidden],["partial",3,3,1,1,0]);
});
test("stale sequence and Save As midscan do not publish mixed data",async()=>{
 const h=host();assert.equal((await preflightOfflineMedia(h.ppro,"bad")).state,"stale-selection");
 h.cfg.v=[h.clip(true,{isOffline:()=>{h.proj.path="/after.prproj";return true;}})];assert.deepEqual(await h.scan(),{state:"stale-selection"});
});
test("empty, missing methods, invalid collections or oversized inputs do not pass",async()=>{
 const h=host();assert.equal((await h.scan()).state,"partial");h.cfg.v=Array(4097);assert.deepEqual(await h.scan(),{state:"limit-or-invalid"});
 h.cfg.v={};assert.deepEqual(await h.scan(),{state:"limit-or-invalid"});h.cfg.counts[0]=513;assert.deepEqual(await h.scan(),{state:"limit-or-invalid"});
 delete h.ppro.ClipProjectItem.cast;assert.deepEqual(await h.scan(),{state:"unavailable"});
});
test("late pending native media reply cannot read further clips",async()=>{
 const h=host();let resume,extra=0;h.cfg.v=[h.clip(true,{isOffline:()=>new Promise(r=>resume=r)}),{getProjectItem:()=>{extra++;}}];
 assert.deepEqual(await h.scan(80),{state:"deadline"});resume(true);await tick();assert.equal(extra,0);
 assert.equal((await preflightOfflineMedia(h.ppro,"unrelated",80)).state,"stale-selection");
});
test("metadata lookup timeout never resumes old selection and permits another refresh",async()=>{
 const h=host();const workflow=createWorkflow(h.ppro,null,()=>new Date(),{metadataTimeoutMs:80});
 let resume,reads=0;h.ppro.Project.getActiveProject=()=>new Promise(r=>resume=r);
 h.proj.getActiveSequence=()=>{reads++;return h.seq;};assert.deepEqual(await workflow.getMetadata(),{state:"deadline"});
 h.ppro.Project.getActiveProject=()=>h.proj;assert.equal((await workflow.getMetadata()).state,"ready");const n=reads;
 resume(h.proj);await tick();assert.equal(reads,n);
});
test("invalid metadata counts cannot enable controls",async()=>{
 const h=host();h.cfg.counts[1]=NaN;await assert.rejects(createWorkflow(h.ppro,{}).getMetadata(),/Invalid sequence track counts/);
});
