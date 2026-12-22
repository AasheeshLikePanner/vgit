"use strict";
const {boundedObservation,currentSelection,stableSelectionKey}=require("./workflow.js");

// Diagnostic only. Do not search disk, call relink, request renders, or expand nested timelines.
async function preflightOfflineMedia(ppro,key,timeoutMs=15000) {
  const ms=Number.isSafeInteger(timeoutMs) && timeoutMs>0 ? Math.min(timeoutMs,15000) : 15000;
  return boundedObservation(ms,async read=>{
    const getActive=()=>currentSelection(ppro,read);
    const active=await getActive();
    const same=state=>typeof key==="string" && stableSelectionKey(state)===key;
    if(!same(active))return {state:"stale-selection"};
    const type=ppro.Constants?.TrackItemType?.CLIP, caster=ppro.ClipProjectItem;
    if(!Number.isInteger(type) || typeof caster?.cast!=="function")return {state:"unavailable"};
    let tracks=0, clips=0, checked=0, offline=0, unknown=0, nested=0;
    const examples=[];
    for(const [kind,prefix] of [["Video","V"],["Audio","A"]]) {
      const count=await read(()=>active.sequence["get"+kind+"TrackCount"]());
      if(!Number.isSafeInteger(count) || count<0 || count>512-tracks)return {state:"limit-or-invalid"};
      tracks+=count;
      for(let i=0;i<count;i++) {
        if(!same(await getActive()))return {state:"stale-selection"};
        const track=await read(()=>active.sequence["get"+kind+"Track"](i));
        const items=await read(()=>track.getTrackItems(type,false));
        if(!Array.isArray(items) || items.length>4096-clips)return {state:"limit-or-invalid"};
        clips+=items.length;
        for(let j=0;j<items.length;j++) {
          let item;
          try {
            const projectItem=await read(()=>items[j].getProjectItem());
            if(!projectItem){unknown++;continue;}
            item=await read(()=>caster.cast(projectItem));
            if(!item){unknown++;continue;}
            const isSeq=await read(()=>item.isSequence());
            if(isSeq===true){nested++;continue;}
            if(isSeq!==false){unknown++;continue;}
            const isMulti=await read(()=>item.isMulticamClip());
            if(isMulti===true){nested++;continue;}
            if(isMulti!==false){unknown++;continue;}
            const isMerged=await read(()=>item.isMergedClip());
            if(isMerged===true){nested++;continue;}
            if(isMerged!==false){unknown++;continue;}
            const isOffline=await read(()=>item.isOffline());
            if(typeof isOffline!=="boolean"){unknown++;continue;}
            checked++;
            if(isOffline){offline++;if(examples.length<5)examples.push(prefix+(i+1)+" clip "+(j+1));}
          } catch(_){await read(()=>true);unknown++;}
        }
      }
    }
    if(!same(await getActive()))return {state:"stale-selection"};
    return {state:unknown || nested || !checked ? "partial":"observed",clips,checked,offline,unknown,nested,examples};
  });
}
module.exports={preflightOfflineMedia};
