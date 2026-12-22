"use strict";
const {capture}=require("./witness.js");
const targets = Object.freeze({
  opacity: {match:"AE.ADBE Opacity", label:"Opacity", title:"Opacity", zero:"0%", low:0, high:100},
  exposure: {match:"AE.ADBE Lumetri", label:"Exposure", title:"Lumetri Exposure", zero:"0", low:-5, high:5}
});
const exposureNeighborhood=["Light","Exposure","Contrast","Highlights","Shadows","Whites","Blacks"];
const same=(x,y)=>JSON.stringify(x)===JSON.stringify(y);
function insist(ok,msg){if(!ok)throw new Error(msg);}
function targetSlot(s, spec) {
  const hits=s.components.map((e,i)=>[e,i]).filter(([e])=>e.name===spec.match);
  insist(hits.length===1 , "Need exactly one "+spec.match+" component.");
  const [fx,i]=hits[0], ps=fx.params.map((p,j)=>[p,j]).filter(([p])=>p.label===spec.label);
  insist(ps.length===1,"Cannot identify one English "+spec.label+" parameter.");
  if (spec===targets.exposure) {
    insist(fx.params.length===130 && ps[0][1]===19 &&
      exposureNeighborhood.every((label,offset)=>fx.params[18+offset].label===label),
      "Uncharacterized Lumetri layout: expected the 130-slot English Light/Exposure neighborhood.");
  }
  const [p,j]=ps[0];insist(p.kind==="static" && typeof p.value==="number" && Number.isFinite(p.value) &&
    p.value>=spec.low && p.value<=spec.high,"Need a supported static numeric "+spec.title+"; animated/opaque controls are refused.");
  return {i,j,value:p.value};
}
function remainder(s,pos) {
  return s.components.map((e,i)=>({...e,params:e.params.map((p,j)=>i===pos.i && j===pos.j?{...p,value:0}:p)}));
}
function matchClip(a,b){insist(same(a.identity,b.identity),"Different project GUID, sequence, source, track, or clip bounds.");}
function sameFile(a,b){insist(a.path===b.path,"Wrong active project path.");matchClip(a,b);}
function createScratchExercise(ppro,onChange=()=>{},read=capture, targetName="opacity") {
  insist(Object.prototype.hasOwnProperty.call(targets,targetName),"Unsupported scratch scalar.");
  const spec=targets[targetName], scope=(targetName==="exposure" ? " Only the visible Exposure scalar; private grade data, LUTs and rendered color are not verified." : "");
  let state="source",source,scratch,edited,sourceValue,epoch=0,cycle=0,busy=false,observation;
  const subscriptions=[];
  const instructions={
    source:"Select one clip in the untouched source project. Its static "+spec.title+" must be nonzero.",
    closeSource:"Close the untouched source project without saving changes. Waiting for its exact close event before scratch observations.",
    invalid:"Source reopened during the scratch exercise. Discard the scratch result and reset.",
    scratch:"Open a separate disposable copy named VGit-scratch-….prproj. Select the same unchanged clip.",
    edit:"Only in that scratch copy, set the selected clip’s static "+spec.title+" to "+spec.zero+". Then check the edit.",
    close:"Save and close the named scratch project. Waiting for its close event.",
    open:"Reopen the saved scratch file. Waiting for its open event.",
    reread:"Select the same clip in the reopened scratch project and check its "+spec.title+".",
    openSource:"Reopen the untouched source file. Waiting for its exact open event.",
    original:"Select the original clip in the reopened source and recheck its baseline.",
    done:"Observed scratch "+spec.title+" at zero after matching close/open events; original selected clip retained its baseline. Not a renderer, merge, or full-effect test."
  };
  function view(){return {state,text:instructions[state]+scope,source:source?.path,scratch:scratch?.path,
    baseline:sourceValue,waiting:state==="closeSource" || state==="invalid" || state==="close" || state==="open" || state==="openSource" || state==="done"};}
  function set(next){state=next;onChange(view());}
  function detach(){for(const [type,fn] of subscriptions.splice(0)){
    try {ppro.EventManager.removeGlobalEventListener(type,fn,false);}catch(_){/* epoch invalidates stale handlers */}
  }}
  function reset(){epoch++;detach();source=scratch=edited=sourceValue=undefined;set("source");}
  function listen() {
    const m=ppro.EventManager,c=ppro.Constants?.ProjectEvent, generation=epoch;
    insist(typeof m?.addGlobalEventListener==="function" && typeof m?.removeGlobalEventListener==="function" &&
      typeof c?.CLOSED==="string" && typeof c?.OPENED==="string" && c.CLOSED!==c.OPENED,"Required Adobe project lifecycle events unavailable.");
    const matches=(e,s)=>!!s && e?.id===s.identity.projectId && e?.path===s.path;
    // The first scratch capture has no stored scratch identity yet. Retain only
    // primitive event identities during a pending observation, then compare with
    // its returned identity. A matching event makes the observation stale, even
    // when it would not move the lifecycle state machine.
    const remember=e=>{
      let id,path;
      try {({id,path}=e||{});}catch(_){if(observation)observation.lost=true;return null;}
      if(typeof id!=="string" || !id || id.length>1024 ||
          typeof path!=="string" || !path || path.length>8192){
        if(observation)observation.lost=true;
        return null;
      }
      const entry={id,path};
      if(observation){
        if(observation.events.length===128)observation.lost=true;
        else observation.events.push(entry);
      }
      return entry;
    };
    const closed=raw=>{
      if(generation!==epoch)return;
      const e=remember(raw);
      if(matches(e,source)){
        if(state==="closeSource"){cycle++;set("scratch");return;}
        if(state==="original"){cycle++;set("openSource");return;}
      }
      if(matches(e,scratch) && (state==="close" || state==="reread")){cycle++;set("open");}};
    const opened=raw=>{
      if(generation!==epoch)return;
      const e=remember(raw);
      if(matches(e,source)){
        if(["scratch","edit","close","open","reread"].includes(state)){
          cycle++;set("invalid");return;
        }
        if(state==="openSource"){cycle++;set("original");return;}
      }
      if(matches(e,scratch) && state==="open"){cycle++;set("reread");}};
    try {for(const [type,fn] of [[c.CLOSED,closed],[c.OPENED,opened]]) {
      subscriptions.push([type,fn]);m.addGlobalEventListener(type,fn,false);
    }}catch(error){epoch++;detach();throw error;}
  }
  async function next() {
    insist(!busy,"Observation already in progress.");
    insist(!view().waiting,"The required native events have not occurred, or the exercise already finished.");
    const stage=state, generation=epoch, observedCycle=cycle;busy=true;
    const observedEvents={events:[],lost:false};observation=observedEvents;
    try {
      const snap=await read(ppro);
      insist(generation===epoch && state===stage && observedCycle===cycle && !observedEvents.lost &&
        !observedEvents.events.some(e=>e.id===snap.identity.projectId && e.path===snap.path),
        "Exercise or project lifecycle changed during capture; retry.");
      const pos=targetSlot(snap,spec);
      if(stage==="source") {
        insist(pos.value!==0 && !/(^|[\\/])vgit-scratch-/i.test(snap.path),"Start on a nonzero "+spec.title+" in the original, not in the scratch copy.");
        source=snap;sourceValue=pos.value;
        try {listen();} catch (error) {source=sourceValue=undefined;throw error;}
        set("closeSource");
      } else if(stage==="scratch") {
        insist(snap.path!==source.path && /(^|[\\/])vgit-scratch-[^\\/]+\.prproj$/i.test(snap.path),"Choose a separately named VGit-scratch-….prproj.");
        matchClip(source,snap);insist(same(source.components,snap.components),"Scratch baseline differs from source observations.");
        scratch=snap;set("edit");
      } else if(stage==="edit") {
        sameFile(scratch,snap);const base=targetSlot(scratch,spec);
        insist(pos.value===0 && pos.i===base.i && pos.j===base.j && same(remainder(scratch,base),remainder(snap,pos)),
          "Need exactly the static "+spec.title+" change to zero; another observable changed or the edit is absent.");
        edited=snap;set("close");
      } else if(stage==="reread") {
        sameFile(edited,snap);insist(same(edited.components,snap.components),"Reopened scratch does not retain the observed edit.");
        set("openSource");
      } else if(stage==="original"){
        sameFile(source,snap);insist(same(source.components,snap.components),"Untouched source no longer matches its baseline.");
        epoch++;detach();set("done");
      }
      return view();
    } finally{observation=undefined;busy=false;}
  }
  return {next,reset,view};
}
module.exports={createScratchExercise};
