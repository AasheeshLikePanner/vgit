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
      if (name === "AE.ADBE Lumetri" && (rawLabel == null ||
          (typeof rawLabel === "string" && rawLabel.length <= 1024 && !rawLabel.trim()))) {
        params.push({label:"",kind:"unobserved",reason:"unnamed Lumetri parameter"});
        continue;
      }
      const label = id(rawLabel);
      const varying = await call(() => param.isTimeVarying());
      valid(typeof varying === "boolean", "Missing time-varying status.");
      if (!varying) {
        const time = await call(() => item.getInPoint());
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
        const mode=interpolation(await call(()=>k.getTemporalInterpolationMode()),ppro);
        const value=await sampleScalar(param,time,call);
        if (value===null) {complete=false;continue;}
        frames.push({ticks,value,mode});
      }
      params.push(complete ? {label,kind:"animated",frames}
        : {label,kind:"unobserved",reason:"empty animation or non-scalar keys"});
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
      if(JSON.stringify(left)!==JSON.stringify(right)) differences.push(where);
    }
  }
  return {state:differences.length?"different":missing.length || !checked?"inconclusive":"observed-values-match",
    checked,differences,missing};
}
module.exports={capture,compare};
