"use strict";
const { test }=require("node:test"), assert=require("node:assert/strict");
const {capture,compare}=require("./witness.js");
const time=ticks=>({ticks});
function host() {
 const cfg={value:0.5,keys:["9007199254740992","9007199254740993"],modes:[0,1],values:[false,true],selected:1,track:0,repeated:false,source:"asset",path:"/copy.prproj",guid:"seq"};
 const p={displayName:"Exposure",isTimeVarying:()=>false,getValueAtTime:()=>({value:cfg.value})};
 const anim={displayName:"Enabled",isTimeVarying:()=>true,areKeyframesSupported:()=>true,getKeyframeListAsTickTimes:()=>cfg.keys.map(time),
   getKeyframePtr:t=>({position:t,getTemporalInterpolationMode:()=>cfg.modes[cfg.keys.indexOf(t.ticks)]}),
   getValueAtTime:t=>({value:cfg.values[cfg.keys.indexOf(t.ticks)]})};
 const comp={getMatchName:()=>"FX",getParamCount:()=>2,getParam:i=>[p,anim][i]};
 const chain={getComponentCount:()=>cfg.repeated?2:1,getComponentAtIndex:()=>comp};
 const item={getType:()=>1,getTrackIndex:()=>cfg.track,getMediaType:()=>"video",getProjectItem:()=>({getId:()=>cfg.source}),getComponentChain:()=>chain};
 for(const field of ["StartTime","EndTime","InPoint","OutPoint"]) item["get"+field]=()=>time("1");
 const seq={get guid(){return cfg.guid;},getSelection:()=>({getTrackItems:()=>Array(cfg.selected).fill(item)})};
 const project={guid:"proj",get path(){return cfg.path;},getActiveSequence:()=>seq};
 return {cfg,p,anim,comp,chain,ppro:{Constants:{TrackItemType:{CLIP:1},InterpolationMode:{LINEAR:0,HOLD:1,BEZIER:2}},Project:{getActiveProject:()=>project}}};
}
test("same static and animated values; exact adjacent ticks above 2^53",async()=>{
 const h=host(),a=await capture(h.ppro);h.cfg.path="/restored.prproj";const b=await capture(h.ppro);
 assert.equal(a.components[0].params[1].frames[1].ticks,"9007199254740993");
 assert.throws(()=>compare(a,b),/Different project paths/);
 assert.deepEqual(compare(a,b,{from:a.path,to:b.path}),{state:"observed-values-match",checked:2,differences:[],missing:[]});
});
for(const [field,value] of [["value",0.49],["keys",["9007199254740991","9007199254740993"]],["modes",[0,2]],["values",[true,true]]]){
 test("detect changed "+field+" without topology change",async()=>{
 const h=host(),a=await capture(h.ppro);h.cfg[field]=value;assert.equal(compare(a,await capture(h.ppro)).state,"different");});
}
test("partial, opaque, and empty cannot match",async()=>{
 const h=host();h.cfg.value="private title";h.cfg.values=[[1,2],[2,3]];
 const a=await capture(h.ppro);assert.ok(!JSON.stringify(a).includes("private title"));assert.equal(compare(a,a).state,"inconclusive");
 assert.equal(compare(a,a).missing.length,2);h.chain.getComponentCount=()=>0;
 const b=await capture(h.ppro);assert.equal(compare(b,b).state,"inconclusive");assert.equal(compare(a,b).state,"different");
});
test("refuse ambiguous selections, effects, and key ticks",async()=>{
 const h=host();h.cfg.selected=2;await assert.rejects(capture(h.ppro),/exactly one/);
 h.cfg.selected=1;h.cfg.repeated=true;await assert.rejects(capture(h.ppro),/Repeated/);
 h.cfg.repeated=false;h.cfg.keys[1]=h.cfg.keys[0];await assert.rejects(capture(h.ppro),/Duplicate/);
});
test("refuse wrong clip or track",async()=>{
 const h=host(),a=await capture(h.ppro);h.cfg.track=1;const b=await capture(h.ppro);
 assert.throws(()=>compare(a,b),/not comparable/);h.cfg.track=0;h.cfg.source="other";const c=await capture(h.ppro);
 assert.throws(()=>compare(a,c),/not comparable/);
});
test("mid-read mutation yields no snapshot",async()=>{
 const h=host();let v=0;h.p.getValueAtTime=()=>({value:v++});await assert.rejects(capture(h.ppro),/changed/);
});
test("stale key pointer and over-limit key list refused",async()=>{
 const h=host();h.anim.getKeyframePtr=()=>({position:time("0")});await assert.rejects(capture(h.ppro),/moved/);
 h.anim.getKeyframeListAsTickTimes=()=>Array(2049);await assert.rejects(capture(h.ppro),/limit/);
});
test("hung host read times out, late reply does not resume traversal",async()=>{
 const h=host();let resume,more=0;h.p.getValueAtTime=()=>new Promise(r=>resume=r);
 h.anim.isTimeVarying=()=>{more++;return true;};
 await assert.rejects(capture(h.ppro,80),/timed out/);resume({value:0});await new Promise(r=>setImmediate(r));assert.equal(more,0);
});
test("raw and wrapped false/zero exact; false not equal to zero",async()=>{
 const h=host();h.cfg.value=0;const a=await capture(h.ppro);h.p.getValueAtTime=()=>0;h.anim.getValueAtTime=t=>h.cfg.values[h.cfg.keys.indexOf(t.ticks)];
 assert.equal(compare(a,await capture(h.ppro)).state,"observed-values-match");
 h.p.getValueAtTime=()=>false;assert.equal(compare(a,await capture(h.ppro)).state,"different");
});
test("missing, throwing and non-scalar slots cannot verify or hide changed readable neighbor",async()=>{
 const h=host();for(const raw of [undefined,null,NaN,Infinity,"1",{value:null},{value:[1,2]},{value:{value:0}}]){
 h.p.getValueAtTime=()=>raw;const a=await capture(h.ppro),r=compare(a,a);assert.equal(r.state,"inconclusive");assert.equal(r.checked,1);}
 h.p.getValueAtTime=()=>{throw Error("unsupported native type");};const a=await capture(h.ppro);h.cfg.values[0]=true;
 const r=compare(a,await capture(h.ppro));assert.equal(r.state,"different");assert.equal(r.missing.length,1);
});
test("unknown interpolation enums are not evidence",async()=>{
 const h=host();for(const v of [undefined,NaN,24680,"LINEAR"]){h.cfg.modes[0]=v;await assert.rejects(capture(h.ppro),/Unknown interpolation/);}
});
test("Save As acceptance cannot be reused for third file or overrule identity",async()=>{
 const h=host(),a=await capture(h.ppro);h.cfg.path="/restored.prproj";const b=await capture(h.ppro),accept={from:a.path,to:b.path};
 assert.throws(()=>compare(a,b,{from:b.path,to:a.path}),/Different project paths/);h.cfg.path="/surprise.prproj";const c=await capture(h.ppro);
 assert.throws(()=>compare(a,c,accept),/Different project paths/);h.cfg.path=b.path;h.cfg.source="relinked";const d=await capture(h.ppro);
 assert.throws(()=>compare(a,d,accept),/not comparable/);
});
test("panel confirms named pair, re-reads the copy and drops failed replacement",async()=>{
 const h=host(),nodes=new Map();
 for(const name of ["capture","compare","status"])nodes.set(name,{addEventListener(_event,fn){this.click=fn;}});
 require("node:vm").runInNewContext(require("node:fs").readFileSync(require("node:path").join(__dirname,"panel.js"),"utf8"),{
 document:{getElementById:id=>nodes.get(id)},require:n=>{
 if(n==="premierepro")return h.ppro;if(n==="./witness.js")return {capture,compare};if(n==="uxp")return {entrypoints:{setup(){}}};
 throw Error("Unexpected panel dependency "+n);}});
 const base=nodes.get("capture"),next=nodes.get("compare"),status=nodes.get("status");
 await base.click();h.cfg.path="/wanted.prproj";await next.click();assert.ok(status.textContent.includes("Baseline: /copy.prproj. Selected: /wanted.prproj."));
 assert.equal(next.textContent,"Confirm these two files");h.cfg.path="/surprise.prproj";await next.click();assert.match(status.textContent,/No comparison/);
 h.cfg.path="/wanted.prproj";await next.click();h.cfg.value=0.7;await next.click();assert.ok(status.textContent.includes("Different: FX[0] Exposure"));
 h.cfg.selected=0;await base.click();assert.equal(next.disabled,true);
});
test("equal visible Lumetri values cannot attest its private grade state",async()=>{
 const h=host();h.comp.getMatchName=()=>"AE.ADBE Lumetri";const a=await capture(h.ppro),r=compare(a,await capture(h.ppro));
 assert.equal(r.state,"inconclusive");assert.equal(r.checked,2);assert.match(r.missing[0],/private grade state/);
 h.cfg.value=0.75;const c=compare(a,await capture(h.ppro));assert.equal(c.state,"different");assert.match(c.differences[0],/Exposure/);assert.match(c.missing[0],/private grade state/);
});
function animatedOpacity() {
 const h=host();h.comp.getMatchName=()=>"AE.ADBE Opacity";h.anim.displayName="Opacity";
 h.cfg.keys=["127008000000","381024000000","635040000000","889056000000"];
 h.cfg.values=[25,75,50,90];
 // Host enum values are a test contract; no mapping from project-file mode tokens.
 h.cfg.modes=[0,1,2,2];h.cfg.nudge="";h.ppro.TickTime={createWithTicks:time};
 h.anim.getValueAtTime=t=>{
   const key=h.cfg.keys.indexOf(t.ticks);
   if(key>=0)return h.cfg.values[key];
   // Diagnostic control only, never an emulation of Adobe interpolation.
   return t.ticks===h.cfg.nudge ? 41 : 40;
 };
 return h;
}
test("same opacity knots/modes but different between-knot reading is detected",async()=>{
 const h=animatedOpacity(),a=await capture(h.ppro);const pts=a.components[0].params[1].intervals.points;
 assert.equal(pts.length,9);assert.equal(pts[0].ticks,"190512000000");assert.equal(pts[8].ticks,"825552000000");
 const eq=compare(a,await capture(h.ppro));assert.equal(eq.state,"inconclusive");assert.match(eq.missing[0],/complete temporal curve/);
 h.cfg.nudge=pts[6].ticks;const r=compare(a,await capture(h.ppro));assert.equal(r.state,"different");assert.match(r.differences[0],/between-key samples/);
});
test("exact key and host temporal mode changes do not require curve sampling",async()=>{
 const h=animatedOpacity();delete h.ppro.TickTime;const a=await capture(h.ppro);
 h.cfg.modes[2]=1;assert.match(compare(a,await capture(h.ppro)).differences[0],/keys or modes/);
 h.cfg.modes[2]=2;h.cfg.keys[1]="381024000001";assert.match(compare(a,await capture(h.ppro)).differences[0],/keys or modes/);
});
test("unsupported or partly unreadable interval samples cannot claim a curve difference or match",async()=>{
 const h=animatedOpacity(),a=await capture(h.ppro);delete h.ppro.TickTime;
 const b=await capture(h.ppro);assert.equal(compare(a,b).state,"inconclusive");assert.ok(compare(a,b).missing.includes("AE.ADBE Opacity[1] Opacity between-key samples"));
 h.ppro.TickTime={createWithTicks:time};const get=h.anim.getValueAtTime;h.anim.getValueAtTime=t=>t.ticks==="190512000000"?[0.1,0.2]:get(t);
 const c=await capture(h.ppro);assert.equal(c.components[0].params[1].intervals.status,"unobserved");assert.equal(compare(a,c).state,"inconclusive");
});
test("interval arithmetic preserves >2^53 ticks and rejects misrepresented native TickTime",async()=>{
 const h=animatedOpacity();h.cfg.keys=["9007199254740993","9007199254741001"];h.cfg.values=[25,75];h.cfg.modes=[0,1];
 const a=await capture(h.ppro);assert.deepEqual(a.components[0].params[1].intervals.points.map(p=>p.ticks),
 ["9007199254740995","9007199254740997","9007199254740999"]);
 h.ppro.TickTime.createWithTicks=t=>time(String(Number(t)));await assert.rejects(capture(h.ppro),/exact requested/);
});
function motionCase(keys=["9007199254740993","9007199254740997"], xy=[[-.25,.5],[1.04,.5]]) {
 const h=host(),data={xy,keys,shape:"pair",missing:false,stored:null};
 h.comp.getMatchName=()=>"AE.ADBE Motion";h.comp.getParamCount=()=>7;
 const params=["Position","Scale","Scale Width"," ","Rotation","Anchor Point","Anti-flicker Filter"].map(label=>
  ({displayName:label,isTimeVarying:()=>false,getValueAtTime:()=>label==="Anchor Point"?{value:[.5,.5]}:1}));
 const p=params[0];p.isTimeVarying=()=>true;p.areKeyframesSupported=()=>true;p.getKeyframeListAsTickTimes=()=>data.keys.map(time);
 p.getKeyframePtr=t=>({position:t,get value(){if(data.missing)throw Error("unsupported");return {value:(data.stored||data.xy)[data.keys.indexOf(t.ticks)]};}});
 p.getValueAtTime=t=>{const v=data.xy[data.keys.indexOf(t.ticks)];return data.shape==="pair"?v:{value:v};};
 h.comp.getParam=i=>params[i];return {...h,data,params};
}
test("spatial point reads both documented tuple shapes; temporal/spatial handles explicitly unobserved",async()=>{
 const h=motionCase(),a=await capture(h.ppro);h.data.shape="wrapper";const b=await capture(h.ppro);
 const r=compare(a,b);assert.equal(r.state,"inconclusive");assert.ok(r.missing.some(m=>m.includes("spatial tangents")));
 const frames=a.components[0].params[0].frames;assert.deepEqual(frames[0],{ticks:"9007199254740993",stored:[-.25,.5],sampled:[-.25,.5]});
 assert.deepEqual(a.components[0].params[5].value,[.5,.5]);
});
test("stored XY, sampled XY, Anchor Point and a one-tick retime each produce distinct findings",async()=>{
 const h=motionCase(),a=await capture(h.ppro);h.data.stored=[[-.25,.5],[1.04,.50000001]];
 let r=compare(a,await capture(h.ppro));assert.deepEqual(r.differences,["AE.ADBE Motion[0] Position stored XY"]);
 h.data.stored=h.data.xy;h.data.xy=[[-.25000001,.5],[1.04,.5]];
 r=compare(a,await capture(h.ppro));assert.deepEqual(r.differences,["AE.ADBE Motion[0] Position sampled XY"]);
 h.data.xy=h.data.stored;h.data.keys[1]="9007199254740998";r=compare(a,await capture(h.ppro));assert.match(r.differences[0],/exact key ticks/);
 h.data.keys[1]="9007199254740997";h.params[5].getValueAtTime=()=>[.5,.5001];assert.match(compare(a,await capture(h.ppro)).differences[0],/Anchor Point/);
});
test("unreadable keys or arbitrary objects cannot become a coordinate match or invent a difference",async()=>{
 const h=motionCase(),a=await capture(h.ppro);h.data.missing=true;
 h.params[0].getValueAtTime=()=>({x:1,y:2});let r=compare(a,await capture(h.ppro));
 assert.equal(r.state,"inconclusive");assert.deepEqual(r.differences,[]);assert.ok(r.missing.some(x=>x.endsWith("stored XY")));
 assert.ok(r.missing.some(x=>x.endsWith("sampled XY")));h.params[0].getValueAtTime=()=>({value:[false,Infinity]});
 assert.equal(compare(a,await capture(h.ppro)).state,"inconclusive");
});
test("ambiguous Motion labels are refused",async()=>{
 const h=motionCase();h.params[1].displayName="Position";await assert.rejects(capture(h.ppro),/Duplicated/);
 const shifted=motionCase();shifted.params[1].displayName="Unexpected";await assert.rejects(capture(shifted.ppro),/Uncharacterized built-in Motion layout/);
});
test("pinned 64-key creator shake file supplies observation controls, not Adobe execution",{skip:!process.env.VGIT_MOTION_FIXTURE},async()=>{
 const json=JSON.parse(require("node:child_process").execFileSync("python3",[require("node:path").join(__dirname,"check-motion-position.py"),
   process.env.VGIT_MOTION_FIXTURE,"--include-points"],{encoding:"utf8"}));
 const h=motionCase(json.ticks,json.xy);const a=await capture(h.ppro);assert.equal(a.components[0].params[0].frames.length,64);
 assert.equal(a.components[0].params[0].frames[0].ticks,json.first_tick);assert.equal(json.fields_per_key,14);
 h.data.xy[42]=[h.data.xy[42][0],h.data.xy[42][1]+1e-7];assert.equal(compare(a,await capture(h.ppro)).state,"different");
});
