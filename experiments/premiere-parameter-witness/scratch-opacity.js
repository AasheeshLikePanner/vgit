"use strict";
const {capture}=require("./witness.js");
const MATCH="AE.ADBE Opacity";
const same=(x,y)=>JSON.stringify(x)===JSON.stringify(y);
function insist(ok,msg){if(!ok)throw new Error(msg);}
function opacity(s) {
  const hits=s.components.map((e,i)=>[e,i]).filter(([e])=>e.name===MATCH);
  insist(hits.length===1,"Need exactly one built-in Opacity component.");
  const [fx,i]=hits[0], ps=fx.params.map((p,j)=>[p,j]).filter(([p])=>p.label==="Opacity");
  insist(ps.length===1,"Cannot identify one English Opacity parameter.");
  const [p,j]=ps[0];insist(p.kind==="static" && typeof p.value==="number" && Number.isFinite(p.value) &&
    p.value>=0 && p.value<=100,"Need a supported static numeric Opacity; animated/opaque controls are refused.");
  return {i,j,value:p.value};
}
function remainder(s,pos) {
  return s.components.map((e,i)=>({...e,params:e.params.map((p,j)=>i===pos.i && j===pos.j?{...p,value:0}:p)}));
}
function matchClip(a,b){insist(same(a.identity,b.identity),"Different project GUID, sequence, source, track, or clip bounds.");}
function sameFile(a,b){insist(a.path===b.path,"Wrong active project path.");matchClip(a,b);}
function createScratchExercise(ppro,onChange=()=>{},read=capture) {
  let state="source",source,scratch,edited,sourceValue,epoch=0,cycle=0,busy=false;
  const subscriptions=[];
  const instructions={
    source:"Select one clip in the untouched source project. Its static built-in Opacity must be above zero.",
    scratch:"Open a separate disposable copy named VGit-scratch-….prproj. Select the same unchanged clip.",
    edit:"Only in that scratch copy, set the selected clip’s static Opacity to 0%. Then check the edit.",
    close:"Save and close the named scratch project. Waiting for its close event.",
    open:"Reopen the saved scratch file. Waiting for its open event.",
    reread:"Select the same clip in the reopened scratch project and check its Opacity.",
    original:"Open the untouched source, select the original clip, and recheck its baseline.",
    done:"Observed scratch Opacity at zero after matching close/open events; original selected clip retained its baseline. Not a renderer, merge, or full-effect test."
  };
  function view(){return {state,text:instructions[state],source:source?.path,scratch:scratch?.path,
    baseline:sourceValue,waiting:state==="close" || state==="open" || state==="done"};}
  function set(next){state=next;onChange(view());}
  function detach(){for(const [type,fn] of subscriptions.splice(0)){
    try {ppro.EventManager.removeGlobalEventListener(type,fn,false);}catch(_){/* epoch invalidates stale handlers */}
  }}
  function reset(){epoch++;detach();source=scratch=edited=sourceValue=undefined;set("source");}
  function listen() {
    const m=ppro.EventManager,c=ppro.Constants?.ProjectEvent, generation=epoch;
    insist(typeof m?.addGlobalEventListener==="function" && typeof m?.removeGlobalEventListener==="function" &&
      typeof c?.CLOSED==="string" && typeof c?.OPENED==="string" && c.CLOSED!==c.OPENED,"Required Adobe project lifecycle events unavailable.");
    const wanted=e=>generation===epoch && e?.id===scratch?.identity.projectId && e?.path===scratch?.path;
    const closed=e=>{if(wanted(e) && (state==="close" || state==="reread")){cycle++;set("open");}};
    const opened=e=>{if(wanted(e) && state==="open"){cycle++;set("reread");}};
    try {for(const [type,fn] of [[c.CLOSED,closed],[c.OPENED,opened]]) {
      subscriptions.push([type,fn]);m.addGlobalEventListener(type,fn,false);
    }}catch(error){epoch++;detach();throw error;}
  }
  async function next() {
    insist(!busy,"Observation already in progress.");
    insist(!view().waiting,"The required native events have not occurred, or the exercise already finished.");
    const stage=state, generation=epoch, observedCycle=cycle;busy=true;
    try {
      const snap=await read(ppro);
      insist(generation===epoch && state===stage && observedCycle===cycle,"Exercise or project lifecycle changed during capture; retry.");
      const pos=opacity(snap);
      if(stage==="source") {
        insist(pos.value>0 && !/(^|[\\/])vgit-scratch-/i.test(snap.path),"Start on a nonzero Opacity in the original, not in the scratch copy.");
        source=snap;sourceValue=pos.value;set("scratch");
      } else if(stage==="scratch") {
        insist(snap.path!==source.path && /(^|[\\/])vgit-scratch-[^\\/]+\.prproj$/i.test(snap.path),"Choose a separately named VGit-scratch-….prproj.");
        matchClip(source,snap);insist(same(source.components,snap.components),"Scratch baseline differs from source observations.");
        scratch=snap;set("edit");
      } else if(stage==="edit") {
        sameFile(scratch,snap);const base=opacity(scratch);
        insist(pos.value===0 && pos.i===base.i && pos.j===base.j && same(remainder(scratch,base),remainder(snap,pos)),
          "Need exactly the static Opacity change to zero; another observable changed or the edit is absent.");
        listen();edited=snap;set("close");
      } else if(stage==="reread") {
        sameFile(edited,snap);insist(same(edited.components,snap.components),"Reopened scratch does not retain the observed edit.");
        epoch++;detach();set("original");
      } else if(stage==="original"){
        sameFile(source,snap);insist(same(source.components,snap.components),"Untouched source no longer matches its baseline.");
        set("done");
      }
      return view();
    } finally{busy=false;}
  }
  return {next,reset,view};
}
module.exports={createScratchExercise};
