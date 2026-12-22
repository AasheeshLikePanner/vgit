"use strict";
// Read-only; the panel requests neither network nor filesystem permission.
const schema = "vgit.premiere.numeric-parameter-witness.v1";
function valid(ok, message) { if (!ok) throw new Error(message); }
function id(v) {
  valid(typeof v === "string" && v.trim().length > 0 && v.length <= 1024, "Missing or invalid target identity.");
  return v;
}
function guid(v) { valid(v && v.toString !== Object.prototype.toString, "Missing GUID."); return id(v.toString()); }
function tick(t) {
  valid(typeof t?.ticks === "string" && /^(?:0|-?[1-9][0-9]{0,23})$/.test(t.ticks), "Missing exact tick position.");
  return t.ticks;
}
function bounded(n, limit) {
  valid(Number.isSafeInteger(n) && n >= 0 && n <= limit, "Effect witness size limit exceeded.");
  return n;
}
function scalar(v) { return typeof v === "boolean" || Number.isFinite(v); }
// Only recognize Adobe's documented two-coordinate shapes, never a Color,
// arbitrary object, or number-like string. Copy native arrays immediately.
function pointValue(raw) {
  const xy=Array.isArray(raw)?raw:raw?.value;
  return Array.isArray(xy) && xy.length===2 && Number.isFinite(xy[0]) && Number.isFinite(xy[1])
    ? [xy[0],xy[1]] : null;
}
async function samplePoint(param,time,call){
  try {return pointValue(await call(()=>param.getValueAtTime(time)));} catch(_){return null;}
}
async function sampleScalar(param, time, call) {
  try {
    const raw = await call(() => param.getValueAtTime(time));
    const value = scalar(raw) ? raw : raw?.value;
    return scalar(value) ? value : null;
  } catch (_) {
    // Some Premiere native types cannot be sampled. Do not infer equality.
    // Mandatory subsequent call checks the same expiration / cancellation.
    return null;
  }
}
function interpolation(value, ppro) {
  const modes = ppro.Constants?.InterpolationMode;
  const known = ["BEZIER", "HOLD", "LINEAR", "TIME", "TIME_TRANSITION_END", "TIME_TRANSITION_START"];
  valid(Number.isSafeInteger(value) && modes && known.some(name => modes[name] === value), "Unknown interpolation mode.");
  return value;
}
// Intermediate samples can distinguish some ease curves with identical knots and
// temporal enums. Neither Adobe's enum nor a handful of samples exposes all curve handles.
async function sampleOpacityIntervals(ppro,param,frames,call) {
  if (frames.length<2 || frames.length>128 || typeof BigInt!=="function" ||
      typeof ppro.TickTime?.createWithTicks!=="function") return {status:"unobserved",points:[]};
  if (!frames.every(f=>typeof f.value==="number" && f.value>=0 && f.value<=100))
    return {status:"unobserved",points:[]};
  const points=[];
  for(let i=1;i<frames.length;i++){
    const lo=BigInt(frames[i-1].ticks), hi=BigInt(frames[i].ticks);
    valid(hi>lo,"Opacity keyframes outside increasing tick order.");
    let last=lo;
    for(let q=1;q<=3;q++){
      const u=lo+(hi-lo)*BigInt(q)/BigInt(4);
      if(u<=last || u>=hi)continue;
      const ticks=u.toString();last=u;
      const t=await call(()=>ppro.TickTime.createWithTicks(ticks));
      valid(tick(t)===ticks,"Host did not retain exact requested interval tick.");
      const value=await sampleScalar(param,t,call);
      if(typeof value!=="number" || !Number.isFinite(value) || value<0 || value>100)
        return {status:"unobserved",points:[]};
      points.push({ticks,value});
    }
  }
  return {status:"sampled",points};
}
async function target(ppro, call) {
  const project = await call(() => ppro.Project.getActiveProject());
  valid(project && typeof project.path === "string" && project.path.length > 0, "Open a saved project.");
  const path = project.path, projectId = guid(project.guid);
  const seq = await call(() => project.getActiveSequence());
  valid(seq, "Choose an active sequence.");
  const sequence = guid(seq.guid);
  const selection = await call(() => seq.getSelection());
  const clips = await call(() => selection.getTrackItems());
  valid(Array.isArray(clips) && clips.length === 1, "Select exactly one audio or video clip (not a linked pair).");
  const item = clips[0], type = await call(() => item.getType());
  valid(Number.isInteger(type) && type === ppro.Constants?.TrackItemType?.CLIP, "Choose a clip, not a transition.");
  const src = await call(() => item.getProjectItem());
  const projectItem = id(await call(() => src.getId()));
  const mediaType = guid(await call(() => item.getMediaType()));
  const track = bounded(await call(() => item.getTrackIndex()), 511);
  const span = {};
  for (const field of ["StartTime", "EndTime", "InPoint", "OutPoint"]) span[field] = tick(await call(() => item["get"+field]()));
  return {item, path, identity:{projectId, sequence, projectItem, mediaType, track, ...span}};
}
async function readOnce(ppro, call) {
  const {item, path, identity} = await target(ppro, call);
  const chain = await call(() => item.getComponentChain());
  const n = bounded(await call(() => chain.getComponentCount()), 128);
  const components = [], seen = new Set();
  let paramsLeft = 512, keysLeft = 2048;
  for (let i=0; i<n; i++) {
    const comp = await call(() => chain.getComponentAtIndex(i));
    const name = id(await call(() => comp.getMatchName()));
    valid(!seen.has(name), "Repeated effect identity. Cannot distinguish repeated effects safely.");
    seen.add(name);
    const size = bounded(await call(() => comp.getParamCount()), paramsLeft);
    paramsLeft -= size;
    const params = [];
    for (let j=0; j<size; j++) {
      const param = await call(() => comp.getParam(j));
      const rawLabel = param.displayName;
      // The characterized Lumetri fixture has unnamed and whitespace-only native
      // records. Their indices are retained, but they cannot identify an editable slot.
      if ((name === "AE.ADBE Lumetri" || name === "AE.ADBE Motion") && (rawLabel == null ||
          (typeof rawLabel === "string" && rawLabel.length <= 1024 && !rawLabel.trim()))) {
        params.push({label:"",kind:"unobserved",reason:name==="AE.ADBE Lumetri"?"unnamed Lumetri parameter":"unnamed Motion parameter"});
        continue;
      }
      const label = id(rawLabel);
      const motionPoint=name==="AE.ADBE Motion" && size===7 &&
        ((label==="Position" && j===0) || (label==="Anchor Point" && j===5));
      const varying = await call(() => param.isTimeVarying());
      valid(typeof varying === "boolean", "Missing time-varying status.");
      if (!varying) {
        const time = await call(() => item.getInPoint());
        if(motionPoint) {
          const value=await samplePoint(param,time,call);
          params.push(value?{label,kind:"static-xy",value}:{label,kind:"unobserved",reason:"no exact numeric XY tuple"});
          continue;
        }
        const value = await sampleScalar(param, time, call);
        params.push(value !== null ? {label,kind:"static",value}
          : {label,kind:"unobserved",reason:"not a numeric or boolean scalar"});
        continue;
      }
      valid(await call(() => param.areKeyframesSupported()) === true, "Inconsistent animated parameter.");
      const times = await call(() => param.getKeyframeListAsTickTimes());
      valid(Array.isArray(times), "Missing keyframe list.");
      keysLeft -= bounded(times.length, keysLeft);
      const frames=[], used=new Set();
      let complete=times.length>0;
      for (const time of times) {
        const ticks=tick(time);
        valid(!used.has(ticks),"Duplicate keyframe tick.");
        used.add(ticks);
        const k=await call(()=>param.getKeyframePtr(time));
        valid(tick(k?.position)===ticks,"Keyframe moved during capture.");
        if(motionPoint){
          const sampled=await samplePoint(param,time,call);
          let stored=null;
          try {stored=pointValue(k.value);} catch(_) { /* no observable stored tuple */ }
          frames.push({ticks,stored,sampled});
          continue;
        }
        const mode=interpolation(await call(()=>k.getTemporalInterpolationMode()),ppro);
        const value=await sampleScalar(param,time,call);
        if (value===null) {complete=false;continue;}
        frames.push({ticks,value,mode});
      }
      if(complete){
        const result={label,kind:motionPoint?"animated-xy":"animated",frames};
        if(name==="AE.ADBE Opacity" && label==="Opacity")
          result.intervals=await sampleOpacityIntervals(ppro,param,frames,call);
        params.push(result);
      }else params.push({label,kind:"unobserved",reason:"empty animation or non-scalar keys"});
    }
    if(name==="AE.ADBE Motion"){
      for(const label of ["Position","Anchor Point"])
        valid(params.filter(p=>p.label===label).length<=1,"Duplicated built-in Motion point label.");
      if(params.some(p=>p.kind==="static-xy" || p.kind==="animated-xy")){
        const expected=["Position","Scale","Scale Width","","Rotation","Anchor Point","Anti-flicker Filter"];
        valid(expected.every((v,k)=>params[k]?.label===v),"Uncharacterized built-in Motion layout.");
      }
    }
    components.push({name,params});
  }
  return {path,schema,identity,components};
}
async function capture(ppro, timeout=30000) {
  let timer,cancelled=false;
  const expires=Date.now()+timeout;
  const check=()=>valid(!cancelled && Date.now()<expires,"Capture timed out. No result.");
  const call=async fn=>{check();const value=await fn();check();return value;};
  try {
    return await Promise.race([new Promise((_,reject)=>{
      timer=setTimeout(()=>{cancelled=true;reject(new Error("Capture timed out. No result."));},timeout);
    }), (async()=>{
      const a=await readOnce(ppro,call), b=await readOnce(ppro,call), final=await target(ppro,call);
      valid(JSON.stringify(a)===JSON.stringify(b) && b.path===final.path &&
        JSON.stringify(b.identity)===JSON.stringify(final.identity),"Selection or effect state changed during capture.");
      return b;
    })()]);
  } finally {cancelled=true;clearTimeout(timer);}
}
function compare(a,b,acceptedPair) {
  valid(a && b && a.schema===schema && b.schema===schema,"Capture a baseline first.");
  valid(JSON.stringify(a.identity)===JSON.stringify(b.identity),"Different project, sequence, clip, track or span; not comparable.");
  valid(a.path===b.path || (acceptedPair?.from===a.path && acceptedPair?.to===b.path),
    "Different project paths; confirm the specific source and comparison copy.");
  const differences=[],missing=[];
  let checked=0;
  if(a.components.length!==b.components.length) differences.push("effect count");
  for(let i=0;i<Math.min(a.components.length,b.components.length);i++) {
    const x=a.components[i],y=b.components[i];
    if(x.name!==y.name) {differences.push("effect at slot "+i);continue;}
    if(x.name==="AE.ADBE Lumetri") missing.push(x.name+" private grade state (not exposed by this witness)");
    if(x.params.length!==y.params.length) differences.push(x.name+" parameter count");
    for(let j=0;j<Math.min(x.params.length,y.params.length);j++) {
      const left=x.params[j],right=y.params[j],where=x.name+"["+j+"] "+left.label;
      if(left.label!==right.label) {differences.push(where+" identity");continue;}
      if(left.kind==="unobserved" || right.kind==="unobserved") {missing.push(where);continue;}
      checked++;
      if(left.kind==="animated-xy" || right.kind==="animated-xy"){
        missing.push(where+" spatial tangents, temporal modes and full motion path");
        if(left.kind!==right.kind || left.frames.length!==right.frames.length ||
            left.frames.some((f,n)=>f.ticks!==right.frames[n].ticks)){
          differences.push(where+" animation or exact key ticks");continue;
        }
        for(const field of ["stored","sampled"]){
          let lost=false,changed=false;
          for(let n=0;n<left.frames.length;n++){
            const u=left.frames[n][field],v=right.frames[n][field];
            if(!u || !v){lost=true;continue;}
            if(u[0]!==v[0] || u[1]!==v[1])changed=true;
          }
          if(lost)missing.push(where+" "+field+" XY");
          if(changed)differences.push(where+" "+field+" XY");
        }
      }else if(x.name==="AE.ADBE Opacity" && left.label==="Opacity" && (left.kind==="animated" || right.kind==="animated")){
        missing.push(where+" complete temporal curve and private handles");
        if(left.kind!==right.kind || JSON.stringify(left.frames)!==JSON.stringify(right.frames)) differences.push(where+" keys or modes");
        else if(left.intervals?.status==="sampled" && right.intervals?.status==="sampled"){
          if(JSON.stringify(left.intervals.points)!==JSON.stringify(right.intervals.points)) differences.push(where+" between-key samples");
        } else missing.push(where+" between-key samples");
      }else if(JSON.stringify(left)!==JSON.stringify(right)) differences.push(where);
    }
  }
  return {state:differences.length?"different":missing.length || !checked?"inconclusive":"observed-values-match",
    checked,differences,missing};
}
module.exports={capture,compare};
