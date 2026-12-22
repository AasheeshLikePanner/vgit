"use strict";
const test=require("node:test"),assert=require("node:assert/strict");
const {createScratchExercise}=require("./scratch-opacity.js");
const SOURCE="/media/lesson.prproj",SCRATCH="/media/VGit-scratch-test.prproj",ID="project";
function snap(path,value,second=20) {
 return {schema:"vgit.premiere.numeric-parameter-witness.v1",path,
  identity:{projectId:ID,sequence:"sequence",projectItem:"asset",mediaType:"video",track:1,StartTime:"0",EndTime:"1600",InPoint:"360",OutPoint:"1960"},
  components:[{name:"AE.ADBE Opacity",params:[{label:"Opacity",kind:"static",value}]},
    {name:"AE.ADBE Other",params:[{label:"Other",kind:"static",value:second}]}]};
}
function setup(){
 let data=snap(SOURCE,75),defer=null;
 const events={closed:new Set(),opened:new Set()},saved=[],m={addGlobalEventListener:(type,cb,phase)=>{
   assert.equal(phase,false);events[type].add(cb);saved.push(cb);},removeGlobalEventListener:(type,cb)=>events[type].delete(cb)};
 const ppro={EventManager:m,Constants:{ProjectEvent:{CLOSED:"closed",OPENED:"opened"}}};let reads=0;
 const e=createScratchExercise(ppro,()=>{},async()=>{reads++;return defer?defer():structuredClone(data);});
 return {e,ppro,events,saved,path:(p,v,o)=>{data=snap(p,v,o);},data:()=>data,delay:f=>{defer=f;},reads:()=>reads,
   fire:(type,event={id:ID,path:SCRATCH})=>{for(const cb of events[type])cb(event);},
   async closeSource(){await e.next();this.fire("closed",{id:ID,path:SOURCE});},
   async ready(){await this.closeSource();data=snap(SCRATCH,75);await e.next();data=snap(SCRATCH,0);await e.next();}};
}
test("ordered scratch change plus host close/open, exact reread and untouched source",async()=>{
 const h=setup();await h.ready();assert.equal(h.e.view().state,"close");h.fire("closed");assert.equal(h.e.view().state,"open");
 h.fire("opened");assert.equal((await h.e.next()).state,"openSource");assert.equal(h.events.closed.size,1);
 h.path(SOURCE,75);h.fire("opened",{id:ID,path:SOURCE});assert.equal((await h.e.next()).state,"done");assert.equal(h.reads(),5);assert.equal(h.events.closed.size,0);
});
test("repeated reads, opened before closed, wrong GUID or wrong path cannot substitute for a close event",async()=>{
 const h=setup();await h.ready();h.fire("opened");h.fire("closed",{id:"another",path:SCRATCH});h.fire("closed",{id:ID,path:SOURCE});
 await assert.rejects(h.e.next(),/native events/);assert.equal(h.reads(),3);
 h.fire("closed");h.fire("opened",{id:"different",path:SOURCE});await assert.rejects(h.e.next(),/native events/);
});
test("unsupported, ambiguous, or already-zero opacity refuses before any experiment",async()=>{
 for(const mutate of [s=>s.components.shift(),s=>s.components.push(s.components[0]),
   s=>s.components[0].params.push({...s.components[0].params[0]}),s=>s.components[0].params[0].kind="animated",
   s=>s.components[0].params[0].value=0,s=>s.components[0].params[0].label="other"]){
  const h=setup();mutate(h.data());await assert.rejects(h.e.next());assert.equal(h.e.view().state,"source");
 }
});
test("same original, renamed arbitrary project, wrong clip and stale scratch baseline refused",async()=>{
 const h=setup();await h.closeSource();await assert.rejects(h.e.next(),/separately named/);
 h.path("/media/random.prproj",75);await assert.rejects(h.e.next(),/separately named/);
 h.path(SCRATCH,75);h.data().identity.sequence="other";await assert.rejects(h.e.next(),/Different/);
 h.path(SCRATCH,74);await assert.rejects(h.e.next(),/baseline differs/);
});
test("no-op, wrong amount, original retarget and a collateral changed scalar cannot arm",async()=>{
 const h=setup();await h.closeSource();h.path(SCRATCH,75);await h.e.next();
 for(const [path,val,collateral] of [[SCRATCH,75,20],[SCRATCH,2,20],[SOURCE,0,20],[SCRATCH,0,21]]){
  h.path(path,val,collateral);await assert.rejects(h.e.next());assert.equal(h.e.view().state,"edit");
 }
});
test("missing lifecycle or partial registration cannot pass and handlers are invalidated",async()=>{
 const h=setup();
 delete h.ppro.Constants.ProjectEvent.OPENED;await assert.rejects(h.e.next(),/unavailable/);
 h.ppro.Constants.ProjectEvent.OPENED="opened";const register=h.ppro.EventManager.addGlobalEventListener;
 h.ppro.EventManager.addGlobalEventListener=(n,...args)=>{if(n==="opened")throw Error("host refused");register(n,...args);};
 await assert.rejects(h.e.next(),/refused/);assert.equal(h.events.closed.size,0);assert.equal(h.saved.length,1);
 h.saved[0]({id:ID,path:SCRATCH});assert.equal(h.e.view().state,"source");
});
test("losing edit on reopen or changing original keeps exercise incomplete",async()=>{
 const h=setup();await h.ready();h.fire("closed");h.fire("opened");
 h.path(SCRATCH,75);await assert.rejects(h.e.next(),/does not retain/);
 h.path(SCRATCH,0);await h.e.next();h.path(SOURCE,0);h.fire("opened",{id:ID,path:SOURCE});await assert.rejects(h.e.next(),/no longer matches/);
 assert.equal(h.e.view().state,"original");
});
test("reset and close/open cycle during pending capture invalidate late reads",async()=>{
 const h=setup();await h.ready();h.fire("closed");h.fire("opened");
 let resolve;h.delay(()=>new Promise(r=>{resolve=r;}));const a=h.e.next();await assert.rejects(h.e.next(),/in progress/);
 h.fire("closed");h.fire("opened");resolve(snap(SCRATCH,0));await assert.rejects(a,/changed during/);
 const b=h.e.next();h.e.reset();resolve(snap(SCRATCH,0));await assert.rejects(b,/changed during/);
 assert.equal(h.e.view().state,"source");assert.equal(h.events.opened.size,0);
});
test("real UI, real UXP-read adapter, and event handlers complete without any mutating host API",async()=>{
 const fs=require("node:fs"),path=require("node:path"),vm=require("node:vm");
 const dom=new Map(["scratch-next","scratch-reset","scratch-status","exposure-next","exposure-reset","exposure-status"].map(k=>[k,{addEventListener(_,cb){this.click=cb;}}]));
 const listeners=new Map();let value=0.75,file=SOURCE;
 const p={displayName:"Opacity",isTimeVarying:()=>false,getValueAtTime:()=>value},fx={getMatchName:()=> "AE.ADBE Opacity",getParamCount:()=>1,getParam:()=>p};
 const clip={getType:()=>1,getProjectItem:()=>({getId:()=>"asset"}),getMediaType:()=>"video",getTrackIndex:()=>1,
   getComponentChain:()=>({getComponentCount:()=>1,getComponentAtIndex:()=>fx})};
 for(const key of ["StartTime","EndTime","InPoint","OutPoint"])clip["get"+key]=()=>({ticks:"12"});
 const proj={guid:ID,get path(){return file;},getActiveSequence:()=>({guid:"seq",getSelection:()=>({getTrackItems:()=>[clip]})})};
 const ppro={Project:{getActiveProject:()=>proj},Constants:{TrackItemType:{CLIP:1},ProjectEvent:{CLOSED:"closed",OPENED:"opened"}},
   EventManager:{addGlobalEventListener:(type,cb)=>listeners.set(type,cb),removeGlobalEventListener:type=>listeners.delete(type)}};
 vm.runInNewContext(fs.readFileSync(path.join(__dirname,"scratch-panel.js"),"utf8"),{
   require:n=>{if(n==="premierepro")return ppro;if(n==="./scratch-opacity.js")return {createScratchExercise};throw Error(n);},
   document:{getElementById:id=>dom.get(id)}});
 const next=dom.get("scratch-next"),status=dom.get("scratch-status");
 await next.click();assert.equal(next.disabled,true);listeners.get("closed")({id:ID,path:SOURCE});file=SCRATCH;await next.click();assert.match(status.textContent,/Only in that scratch copy/);
 value=0;await next.click();assert.equal(next.disabled,true);listeners.get("closed")({id:ID,path:file});
 listeners.get("opened")({id:ID,path:file});assert.equal(next.disabled,false);await next.click();
 assert.equal(next.disabled,true);file=SOURCE;value=0.75;listeners.get("opened")({id:ID,path:SOURCE});await next.click();assert.match(status.textContent,/original selected clip retained/);
 assert.equal(next.disabled,true);assert.equal(listeners.size,0);dom.get("scratch-reset").click();assert.equal(next.disabled,false);
});

test("original must actually close before scratch; matching path alone or GUID alone never suffices",async()=>{
 const h=setup();await h.e.next();h.path(SCRATCH,75);
 for(const evt of [{id:ID,path:SCRATCH},{id:"different",path:SOURCE}])h.fire("closed",evt);
 assert.equal(h.e.view().state,"closeSource");await assert.rejects(h.e.next(),/native events/);
 h.fire("closed",{id:ID,path:SOURCE});assert.equal((await h.e.next()).state,"edit");
});
test("reopening source before edit or during a pending scratch reread invalidates the observation",async()=>{
 const h=setup();await h.closeSource();h.fire("opened",{id:ID,path:SOURCE});
 assert.equal(h.e.view().state,"invalid");await assert.rejects(h.e.next());
 h.e.reset();await h.ready();h.fire("closed");h.fire("opened");
 let resolve;h.delay(()=>new Promise(r=>{resolve=r;}));const observed=h.e.next();
 h.fire("opened",{id:ID,path:SOURCE});resolve(snap(SCRATCH,0));await assert.rejects(observed,/changed during/);
 assert.equal(h.e.view().state,"invalid");
});

test("matching scratch lifecycle during initial baseline, edit or reopened readback cannot publish stale observations",async()=>{
 for(const stage of ["scratch","edit","reread"]){
  const h=setup();await h.closeSource();h.path(SCRATCH,75);
  if(stage!=="scratch")await h.e.next();
  if(stage==="reread"){h.path(SCRATCH,0);await h.e.next();h.fire("closed");h.fire("opened");}
  assert.equal(h.e.view().state,stage);
  let resolve;h.delay(()=>new Promise(r=>{resolve=r;}));const pending=h.e.next();
  // A matching duplicate OPENED alone in reread still signals a possible new
  // instance. An exact close/open cycle at earlier phases must also cancel.
  if(stage!=="reread")h.fire("closed");
  h.fire("opened");
  resolve(snap(SCRATCH,stage==="scratch"?75:0));
  await assert.rejects(pending,/lifecycle changed during capture/);
  assert.equal(h.e.view().state,stage);
  h.delay(null);h.path(SCRATCH,stage==="scratch"?75:0);
  assert.equal((await h.e.next()).state,stage==="scratch"?"edit":stage==="edit"?"close":"openSource");
 }
});
test("same-path wrong GUID and same-GUID wrong path events do not poison an in-flight baseline",async()=>{
 const h=setup();await h.closeSource();h.path(SCRATCH,75);let resolve;h.delay(()=>new Promise(r=>{resolve=r;}));
 const pending=h.e.next();h.fire("closed",{id:"different",path:SCRATCH});h.fire("opened",{id:ID,path:"/media/other.prproj"});
 resolve(snap(SCRATCH,75));assert.equal((await pending).state,"edit");
});
test("final original check requires observed matching reopen and refuses an in-flight original replacement",async()=>{
 const h=setup();await h.ready();h.fire("closed");h.fire("opened");
 assert.equal((await h.e.next()).state,"openSource");h.path(SOURCE,75);
 await assert.rejects(h.e.next(),/native events/);
 h.fire("opened",{id:ID,path:SCRATCH});h.fire("opened",{id:"different",path:SOURCE});
 assert.equal(h.e.view().state,"openSource");
 h.fire("opened",{id:ID,path:SOURCE});assert.equal(h.e.view().state,"original");
 let resolve;h.delay(()=>new Promise(r=>{resolve=r;}));const pending=h.e.next();
 h.fire("closed",{id:ID,path:SOURCE});h.fire("opened",{id:ID,path:SOURCE});
 resolve(snap(SOURCE,75));await assert.rejects(pending,/lifecycle changed during capture/);
 h.delay(null);assert.equal((await h.e.next()).state,"done");assert.equal(h.events.closed.size,0);
});
test("bounded observation event buffer refuses a flood instead of silently missing a close",async()=>{
 const h=setup();await h.closeSource();h.path(SCRATCH,75);
 let resolve;h.delay(()=>new Promise(r=>{resolve=r;}));const pending=h.e.next();
 for(let i=0;i<129;i++)h.fire("opened",{id:"other"+i,path:"/media/other.prproj"});
 resolve(snap(SCRATCH,75));await assert.rejects(pending,/lifecycle changed during capture/);
});
