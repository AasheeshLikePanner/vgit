"use strict";
const test=require("node:test"), assert=require("node:assert/strict");
const {createScratchExercise}=require("./scratch-opacity.js");
const {capture,compare}=require("./witness.js");
const shape=["Light","Exposure","Contrast","Highlights","Shadows","Whites","Blacks"];
const scratch="/projects/VGit-scratch-grade.prproj",original="/projects/grade.prproj",id="project-guid";
function host(verified={parameter_refs:130,light_group_slots_18_24:shape,exposure_slot:19,saved_exposure:1}) {
 const cfg={path:original,value:verified.saved_exposure,contrast:0,rawPrivate:101};
 const slots=Array.from({length:verified.parameter_refs},(_,i)=>({displayName:i%2?" ":"",isTimeVarying(){throw Error("unnamed private control read");}}));
 for(const [offset,name] of verified.light_group_slots_18_24.entries())slots[18+offset]={
   displayName:name,isTimeVarying:()=>false,getValueAtTime:()=>
     name==="Exposure"?cfg.value:name==="Contrast"?cfg.contrast:name==="Light"?{value:{private:cfg.rawPrivate}}:0};
 const fx={getMatchName:()=>"AE.ADBE Lumetri",getParamCount:()=>slots.length,getParam:i=>slots[i]};
 const chain={getComponentCount:()=>1,getComponentAtIndex:()=>fx};
 const item={getType:()=>1,getProjectItem:()=>({getId:()=>"asset"}),getMediaType:()=>"video",getTrackIndex:()=>0,getComponentChain:()=>chain};
 for(const t of ["StartTime","EndTime","InPoint","OutPoint"])item["get"+t]=()=>({ticks:"0"});
 const seq={guid:"seq",getSelection:()=>({getTrackItems:()=>[item]})},proj={guid:id,get path(){return cfg.path;},getActiveSequence:()=>seq};
 const listeners=new Map();const ppro={Project:{getActiveProject:()=>proj},ClipProjectItem:{},Constants:{TrackItemType:{CLIP:1},ProjectEvent:{CLOSED:"C",OPENED:"O"}},
 EventManager:{addGlobalEventListener:(type,cb)=>listeners.set(type,cb),removeGlobalEventListener:type=>listeners.delete(type)}};
 const e=createScratchExercise(ppro,()=>{},undefined,"exposure");return {cfg,slots,fx,chain,ppro,e,listeners,
  begin:async()=>{await e.next();listeners.get("C")({id,path:original});cfg.path=scratch;await e.next();},cycle:()=>{listeners.get("C")({id,path:scratch});listeners.get("O")({id,path:scratch});}};
}
async function full(h){
 await h.begin();h.cfg.value=0;await h.e.next();h.cycle();await h.e.next();h.cfg.path=original;h.cfg.value=1;h.listeners.get("O")({id,path:original});
 const result=await h.e.next();assert.equal(result.state,"done");assert.match(result.text,/Lumetri Exposure at zero/);
 assert.match(result.text,/private grade data, LUTs and rendered color are not verified/);
}
test("complete only the named scalar, not the private grade",async()=>{await full(host());});
test("escaping the 130-slot Light block, a second Exposure or a second Lumetri all refuse",async()=>{
 for(const edit of [h=>h.slots.pop(),h=>h.slots[18].displayName="Exposure section",h=>h.slots[20].displayName="Other",
   h=>[h.slots[19],h.slots[22]]=[h.slots[22],h.slots[19]],h=>h.slots[33].displayName="Exposure",
   h=>h.chain.getComponentCount=()=>2]){
  const h=host();edit(h);await assert.rejects(h.e.next());assert.equal(h.e.view().state,"source");
 }
});
test("non-scalar and out-of-calibration raw values cannot start; negative exposures can",async()=>{
 for(const val of [null,false,0,11,Infinity,"1"]){const h=host();h.cfg.value=val;await assert.rejects(h.e.next());}
 const h=host();h.cfg.value=-2;assert.equal((await h.e.next()).state,"closeSource");
});
test("changed Contrast is not an Exposure-only edit; changes at reopen refuse",async()=>{
 const h=host();await h.begin();h.cfg.value=0;h.cfg.contrast=.5;await assert.rejects(h.e.next(),/another observable/);
 h.cfg.contrast=0;await h.e.next();h.cycle();h.cfg.value=0.1;await assert.rejects(h.e.next(),/does not retain/);
});
test("opaque-only mutations and blank slots never become a successful whole-grade comparison",async()=>{
 const h=host();const a=await capture(h.ppro);h.cfg.rawPrivate++;const b=await capture(h.ppro);
 const r=compare(a,b);assert.equal(r.state,"inconclusive");assert.ok(r.missing.some(x=>x.includes("private grade state")));
 assert.ok(a.components[0].params.some(p=>p.reason==="unnamed Lumetri parameter"));
 assert.equal(a.components[0].params.length,130);
});
test("actual pinned saved-model layout and exposure through the host-read adapter (not an Adobe invocation)",{
 skip:!process.env.VGIT_LUMETRI_FIXTURE},async()=>{
 const {execFileSync}=require("node:child_process"),path=require("node:path");
 const verified=JSON.parse(execFileSync("python3",[path.join(__dirname,"check-lumetri-fixture.py"),process.env.VGIT_LUMETRI_FIXTURE],{encoding:"utf8"}));
 assert.equal(verified.unnamed_saved_records,52);assert.equal(verified.saved_parameter_record_types.ArbVideoComponentParam,24);
 assert.equal(verified.component_private_bytes,128);assert.equal(verified.exposure_slot,19);
 await full(host(verified));
});

test("Exposure requires the matching source close before any scratch observation",async()=>{
 const h=host();assert.equal((await h.e.next()).state,"closeSource");assert.equal(h.e.view().waiting,true);
 h.cfg.path=scratch;
 for(const evt of [{id,path:scratch},{id:"other-project",path:original}]){
  h.listeners.get("C")(evt);assert.equal(h.e.view().state,"closeSource");
 }
 await assert.rejects(h.e.next(),/native events/);
 h.listeners.get("C")({id,path:original});
 assert.equal((await h.e.next()).state,"edit");
});
test("Exposure source reopen invalidates scratch exercise at every pre-reread stage",async()=>{
 for(const stage of ["scratch","edit","close","open","reread"]){
  const h=host();await h.e.next();h.listeners.get("C")({id,path:original});
  if(stage!=="scratch"){h.cfg.path=scratch;await h.e.next();}
  if(["close","open","reread"].includes(stage)){h.cfg.value=0;await h.e.next();}
  if(["open","reread"].includes(stage))h.listeners.get("C")({id,path:scratch});
  if(stage==="reread")h.listeners.get("O")({id,path:scratch});
  assert.equal(h.e.view().state,stage);
  h.listeners.get("O")({id:"other-project",path:original});assert.equal(h.e.view().state,stage);
  h.listeners.get("O")({id,path:original});assert.equal(h.e.view().state,"invalid");
  await assert.rejects(h.e.next(),/native events/);
  h.e.reset();assert.equal(h.listeners.size,0);assert.equal(h.e.view().state,"source");
 }
});
test("Exposure refuses missing or failed original lifecycle registrations",async()=>{
 const h=host();delete h.ppro.Constants.ProjectEvent.OPENED;
 await assert.rejects(h.e.next(),/unavailable/);assert.equal(h.e.view().state,"source");
 h.ppro.Constants.ProjectEvent.OPENED="O";
 const register=h.ppro.EventManager.addGlobalEventListener;
 h.ppro.EventManager.addGlobalEventListener=(name,cb)=>{if(name==="O")throw Error("host refused");register(name,cb);};
 await assert.rejects(h.e.next(),/refused/);assert.equal(h.listeners.size,0);
 assert.equal(h.e.view().state,"source");
});
