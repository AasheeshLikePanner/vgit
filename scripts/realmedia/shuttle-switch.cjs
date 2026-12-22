// Exercise the real UI's J/K shuttle, player, fetches, and history navigation.
// DOM/video/MSE are a Node shell. SourceBuffer checks real prepared MP4 bytes;
// this does not test a browser's decoder or paint.
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const vm = require("node:vm");
const { spawn, execFileSync } = require("node:child_process");
const hash = data => createHash("sha256").update(data).digest("hex");
const sleep = ms => new Promise(r => setTimeout(r, ms));
async function until(f, message) {
  for (let i = 0; i < 400; i++) { if (await f()) return; await sleep(25); }
  throw Error(message);
}
async function main() {
  const [bin, repo, a, b] = process.argv.slice(2);
  assert(bin && repo && [a,b].every(h => /^[a-f0-9]{64}$/.test(h)) && a !== b,
    "usage: node shuttle-switch.cjs /path/vgit /path/project currentTip otherRevision");
  const probe = http.createServer();
  await new Promise(r => probe.listen(0,"127.0.0.1",r));
  const port = probe.address().port;
  await new Promise(r => probe.close(r));
  const base = "http://127.0.0.1:"+port;
  const child = spawn(path.resolve(bin),["serve","-addr","127.0.0.1:"+port],{cwd:repo,stdio:"ignore"});
  let failPath, failureCount=0;
  const failHTTP = http.createServer((req,res)=>{
    failureCount++;
    res.writeHead(503,{"Content-Type":"application/json"});
    res.end(JSON.stringify({error:"Original render unavailable (controlled 503)"}));
  });
  await new Promise(r=>failHTTP.listen(0,"127.0.0.1",r));
  const failURL="http://127.0.0.1:"+failHTTP.address().port;
  const timers = new Set();
  try {
    await until(async () => {try { return (await fetch(base+"/api/status")).ok; } catch {return false;}}, "server unavailable");
    const expected = {}, firstSegment = {};
    for (const h of [a,b]) {
      const p = await (await fetch(base+"/api/play/"+h+"/pieces.json")).json();
      assert(p.pieces[0].end >= 1.6,"fixture needs a long first segment");
      firstSegment[h] = path.resolve(repo,".vgit","cache",p.pieces[0].hash+".mp4");
      expected[h] = hash(fs.readFileSync(firstSegment[h]));
    }
    assert.notEqual(expected[a], expected[b],"choose two revisions with different first-segment media");
    class Node extends EventTarget {
      children=[]; dataset={}; style={}; hidden=true; paused=true; currentTime=0; readyState=0; isConnected=true;
      clientWidth=1000; scrollLeft=0; classList={toggle(){}, add(){}, remove(){}};
      getBoundingClientRect(){return {left:0};} setPointerCapture(){}
      async decode(){await (await fetch(this.src)).arrayBuffer();}
      setAttribute(k,v){this[k]=v;} append(...kids){this.children.push(...kids);} replaceChildren(...kids){for(const child of this.children)if(child && typeof child==="object")child.isConnected=false;this.children=kids;for(const child of kids)if(child && typeof child==="object")child.isConnected=true;} observe(){} removeAttribute(){}
      pause(){this.paused=true;} play(){this.paused=false;return Promise.resolve();}
    }
    class SourceBuffer extends EventTarget {
      constructor() { super(); this.hashes=[]; }
      appendBuffer(bytes){this.hashes.push(hash(Buffer.from(bytes))); queueMicrotask(()=>this.dispatchEvent(new Event("updateend")));}
    }
    class MediaSource extends EventTarget {
      readyState="open";
      addSourceBuffer(){return new SourceBuffer();}
      endOfStream(){this.readyState="ended";}
    }
    let openGate;
    class LocalURL extends URL {
      static createObjectURL(obj){
        if (!(obj instanceof MediaSource)) return URL.createObjectURL(obj);
        if (openGate) {
          const gate=openGate;openGate=null;gate.held=true;
          gate.release=()=>obj.dispatchEvent(new Event("sourceopen"));
        } else queueMicrotask(()=>obj.dispatchEvent(new Event("sourceopen")));
        return "blob:test-ms";
      }
      static revokeObjectURL(id){if (id!=="blob:test-ms") URL.revokeObjectURL(id);}
    }
    const nodes = new Map(), doc = new Node();
    doc.body = new Node(); doc.createElement=()=>new Node(); doc.querySelector = key => {
      if (!nodes.has(key)) nodes.set(key,new Node());
      return nodes.get(key);
    };
    let metadataGate, audit;
    const scope = vm.createContext({document:doc, Event, CustomEvent, MediaSource, URL:LocalURL, Image:Node,
      HTMLMediaElement:{HAVE_CURRENT_DATA:2}, URLSearchParams, ResizeObserver:Node,
      requestAnimationFrame:()=>1, AbortSignal, AbortController, setTimeout, clearTimeout,
      setInterval:(fn,ms)=>{const t=setInterval(fn,ms);timers.add(t);return t;}, clearInterval,
      location:new URL(base),fetch:async(u,o)=>{
        const window = audit;
        if (window) window.paths.push(u);
        const response=await fetch(new URL(u,failPath && u.startsWith(failPath) ? failURL : base),o);
        if (window?.delay && /^\/api\/(timeline|diff)\?/.test(u)) await sleep(window.delay);
        if (metadataGate && (metadataGate.prefix ? u.startsWith(metadataGate.prefix) :
            u===(metadataGate.path || "/api/timeline?rev="+metadataGate.revision))) {
          const gate=metadataGate; metadataGate=null;
          gate.held=true;
          await gate.released;
        }
        return response;
      }});
    const run = code => vm.runInContext(code,scope);
    run(await (await fetch(base+"/app.js")).text());
    const at = () => run("video.currentTime");
    const ready = h => run("player.commit")===h && run("player.sb?.hashes[0]")===expected[h];
    await until(()=>ready(a),"initial UI version never consumed the exact prepared MP4");
    // Optional API/UI sidecar status QA. Caller must use a disposable fixture
    // with a real snapshot on A and none on B.
    if (process.env.VGIT_NATIVE_SNAPSHOT_STATUS) {
      const statusPath = h => "/api/premiere-snapshot?rev="+h;
      const visible = () => doc.querySelector("#detail").children.find(n => n?.role==="status")?.textContent || "";
      await until(()=>visible().includes("entry present (not verified)"), "initial snapshot status missing");
      let release;
      const gate=metadataGate={path:statusPath(a),released:new Promise(r=>release=r)};
      const older=run("pickCommit("+JSON.stringify(a)+",0,true)");
      await until(()=>gate.held,"A snapshot status did not arrive");
      await run("pickCommit("+JSON.stringify(b)+",0,true)");
      await until(()=>ready(b)&&visible().includes("No local Premiere snapshot"),"unbound B status missing");
      release();await older;await sleep(100);
      assert(visible().includes("No local Premiere snapshot"),"obsolete A status overwrote B");
      failPath=statusPath(a);
      await run("pickCommit("+JSON.stringify(a)+",0,true)");
      await until(()=>ready(a)&&visible().includes("status unavailable"),"status failure blocked or mislabeled A");
      failPath=undefined;
      await run("pickCommit("+JSON.stringify(a)+",0,true)");
      await until(()=>ready(a)&&visible().includes("entry present (not verified)"),"status did not recover on fresh request");
      console.log(JSON.stringify({boundA:true,unboundB:true,staleStatusIgnored:true,statusFailureDidNotBlockExactPlayback:true,retryRecovered:true}));
      return;
    }
    // Optional QA: one viewer alternates two actual versions, then scrubs frame
    // 30. Only the metadata response delivery is held, not the media or decoding.
    if (process.env.VGIT_AUDIT_SWITCHES) {
      const delay=Number(process.env.VGIT_AUDIT_SWITCHES);
      audit={paths:[],delay};
      const calls=[];
      for (const rev of [a,b,a,b]) {
        calls.push(run("pickCommit("+JSON.stringify(rev)+",0,true)"));
        if (calls.length!==4) await sleep(110);
      }
      const lastClick=performance.now();
      await Promise.all(calls);await until(()=>ready(b),"final selection did not load B");
      const lastClickToReadyMs=+(performance.now()-lastClick).toFixed(1);
      const chosen=30.25/run("state.rate");
      for (const t of [0.2,0.5,chosen,chosen]) {
        const e=new Event("pointermove");
        Object.defineProperty(e,"clientX",{value:t*1000/run("state.tl.duration")});
        doc.querySelector("#strip").dispatchEvent(e);
      }
      const target="/api/frame/"+b+"?t="+(30.5/run("state.rate")).toFixed(6);
      const overlay=doc.querySelector("#scrub");
      await until(()=>!overlay.hidden && overlay.dataset.frame?.startsWith(target),"latest scrub unavailable");
      const actual=hash(Buffer.from(await (await fetch(overlay.src)).arrayBuffer()));
      const expectedFrame=hash(execFileSync("ffmpeg",["-hide_banner","-loglevel","error","-i",firstSegment[b],
        "-an","-vf","select=eq(n\\,30)","-frames:v","1","-q:v","4","-f","mjpeg","-"]));
      assert.equal(actual,expectedFrame);
      const metadata=audit.paths.filter(u=>/^\/api\/(timeline|diff)\?/.test(u));
      console.log(JSON.stringify({metadataDelayMs:delay,lastClickToReadyMs,timeline:metadata.filter(u=>u.startsWith("/api/timeline")).length,
        diff:metadata.filter(u=>u.startsWith("/api/diff")).length,uniqueMetadata:new Set(metadata).size,
        frameRequests:audit.paths.filter(u=>u.startsWith("/api/frame/")).length,
        finalRevisionAndFrameExact:true}));
      if (process.env.VGIT_EXPECT_COALESCED && delay>=450)
        assert.equal(metadata.length,new Set(metadata).size,"duplicated overlapping immutable-version requests");
      if (delay>=450) {
        doc.querySelector("#strip").dispatchEvent(new Event("pointerleave"));
        const diff=await (await fetch(base+"/api/diff?a="+a+"&b="+b)).json();
        const region=diff.regions.find(r=>r.before&&r.after);
        const path="/api/timeline?rev="+a;
        audit.paths=[];
        const presses=[];
        for (let i=0;i<3;i++) {
          presses.push(run("playChange("+JSON.stringify(diff)+","+JSON.stringify(region)+")"));
          if(i<2) await sleep(110);
        }
        await until(()=>ready(a) && !run("video.paused"),"last audition before was not exact");
        const tick=()=>run("video.currentTime=player.duration;video.dispatchEvent(new Event('timeupdate'))");
        tick();await until(()=>ready(b) && !run("video.paused"),"last audition after was not exact");
        tick();await Promise.all(presses);
        const timelineReads=audit.paths.filter(u=>u===path).length;
        console.log(JSON.stringify({auditionPresses:3,beforeTimelineReads:timelineReads,bothSidesExact:true}));
        if (process.env.VGIT_EXPECT_COALESCED) assert.equal(timelineReads,1);
      }
      return;
    }
    // Use production's document listener, with a non-input target.
    doc.closest=()=>null;
    const key = k => {const e=new Event("keydown");Object.defineProperty(e,"key",{value:k});doc.dispatchEvent(e);};
    run("player.seek(1.5)"); key("j");
    await until(()=>at()<1.46,"J never began shuttling");
    await run("pickCommit("+JSON.stringify(b)+",36,true)");
    await until(()=>ready(b),"new revision did not consume exact prepared MP4");
    const expectedTime = 36/run("state.rate");
    await sleep(400);
    const result = {changedRevision:run("state.commit")===b,paused:run("video.paused"),
      requested:expectedTime,afterPause:at(),shuttle:run("shuttle"),bothPreparedSegmentsExact:true};
    console.log(JSON.stringify(result));
    if (process.env.VGIT_SHUTTLE_COMPARE_ONLY !== "1") {
      assert(Math.abs(at()-expectedTime)<1e-6,"old reverse shuttle moved playhead on the new paused revision");
      assert.equal(run("shuttle"),0);
    }
    key("j"); await until(()=>at()<expectedTime-0.04,"new deliberate J press ignored");
    key("k"); const stopped = at(); await sleep(220);
    assert.equal(at(),stopped,"K failed to stop new shuttle");
    console.log(JSON.stringify({newVersionAcceptsFreshShuttle:true,kStopsIt:true}));
    // Ask the server for the real edit, and run the actual before/after flow.
    // Synthetic video timeupdate events stand in only for the decoder clock.
    const diff = await (await fetch(base+"/api/diff?a="+a+"&b="+b)).json();
    const region = diff.regions.find(r => r.before && r.after);
    assert(region,"fixture must contain a changed span in both versions");
    run("player.seek(1.5)"); key("j");
    await until(()=>at()<1.46,"reverse before comparison never began");
    const compare = run("playChange("+JSON.stringify(diff)+","+JSON.stringify(region)+")");
    await until(()=>ready(a) && !run("video.paused"),"before side never played");
    assert.equal(run("shuttle"),0,"old J is still running during before playback");
    const advance = () => run("video.currentTime = player.duration; video.dispatchEvent(new Event('timeupdate'))");
    advance();
    await until(()=>ready(b) && !run("video.paused"),"after side never played");
    advance();
    await compare;
    assert.equal(run("state.tl.commit"),b);
    console.log(JSON.stringify({realChangeBeforeAfterExact:true,oldJogStoppedForCompare:true}));
    // A slow transition still belongs to the currently displayed timeline.
    // A new J before the metadata arrives must not move the next revision.
    const gate = metadataGate = { revision:a };
    gate.released = new Promise(r => {gate.release=r;});
    const switching = run("pickCommit("+JSON.stringify(a)+",36,true)");
    await until(()=>gate.held,"new timeline metadata was not held");
    run("player.seek(1.5)"); key("j");
    await until(()=>at()<1.46,"old visible revision did not accept J");
    gate.release(); await switching;
    await until(()=>ready(a),"new A revision did not receive its prepared media");
    await sleep(250);
    assert.equal(at(),expectedTime,"J issued during metadata load bled into new A");
    console.log(JSON.stringify({jDuringMetadataLoadStayedWithOldView:true}));
    // The same video and MSE buffer are deliberately reused. An obsolete
    // range listener must not pause its replacement on a later timeupdate.
    run("const rangeResults=[]; const ranges=[]; const originalRange=player.range.bind(player);"+
        "player.range=(...args)=>{const id=ranges.length; const pending=originalRange(...args);"+
        "ranges.push(pending); pending.then(done=>rangeResults[id]=done); return pending;}");
    const clock = t => run("video.currentTime="+t+";video.dispatchEvent(new Event('timeupdate'))");
    const mark = (lo, hi) => {
      run("player.seek("+lo+")"); key("i"); run("player.seek("+hi+")"); key("o");
      key(String.fromCharCode(92));
    };
    mark(0.2,0.9);
    await until(()=>!run("video.paused") && Math.abs(at()-0.2)<1e-6,"first range never started");
    mark(1.1,1.9);
    await until(()=>!run("video.paused") && Math.abs(at()-1.1)<1e-6,"second range never started");
    // Let the async range() continuation install before delivering a video tick.
    await sleep(20);
    clock(1.25);
    await new Promise(resolve=>setImmediate(resolve));
    console.log(JSON.stringify({position:at(),replacementStillPlaying:!run("video.paused"),
      previousCompleted:run("rangeResults[0]"),samePreparedMediaExact:ready(a)}));
    assert(!run("video.paused"),"obsolete range paused replacement before its own endpoint");
    assert.equal(run("rangeResults[0]"),false,"previous range must resolve interrupted");
    clock(1.92);
    await until(()=>run("rangeResults[1]")===true,"replacement did not finish at its endpoint");
    assert(run("video.paused") && ready(a));
    console.log(JSON.stringify({onlyReplacementReachedEnd:true}));
    // Even a range still loading a different revision cannot take playback
    // away from the newer request once its real manifest arrives late.
    const manifest = metadataGate = {path:"/api/play/"+b+"/pieces.json"};
    manifest.released = new Promise(r => {manifest.release=r;});
    const oldRange = run("player.range("+JSON.stringify(b)+",0.2,0.9)");
    await until(()=>manifest.held,"stale manifest was not held");
    const newRange = run("player.range("+JSON.stringify(a)+",1.1,1.9)");
    await until(()=>ready(a) && !run("video.paused"),"replacement failed to load before old manifest");
    manifest.release();
    assert.equal(await oldRange,false);
    assert.equal(await run("player.range("+JSON.stringify(a)+",1.5,1.1)"),false);
    clock(1.25); assert(!run("video.paused") && ready(a));
    clock(1.92); assert.equal(await newRange,true);
    assert.equal(run("player.activeRange"),null,"completed range retained active owner");
    console.log(JSON.stringify({heldOldManifestIgnored:true,newRangeEnded:true}));
    // The strip already belongs to B while its playback manifest is waiting.
    const holdManifest = rev => {
      const gate=metadataGate={path:"/api/play/"+rev+"/pieces.json"};
      gate.released=new Promise(r=>{gate.release=r;});return gate;
    };
    const pointer = (name,sec) => {
      const e=new Event(name);
      Object.defineProperty(e,"clientX",{value:sec*1000/run("state.tl.duration")});
      Object.defineProperty(e,"pointerId",{value:1});
      doc.querySelector("#strip").dispatchEvent(e);
    };
    const delayed = holdManifest(b);
    const opening=run("pickCommit("+JSON.stringify(b)+",5,true)");
    await until(()=>delayed.held && run("state.tl.commit")===b,"B was not visible during manifest wait");
    pointer("pointerdown",0.4); pointer("pointerup",0.4);
    const chosen=(30+0.25)/run("state.rate");
    pointer("pointerdown",chosen);
    const overlay=doc.querySelector("#scrub");
    await until(()=>!overlay.hidden && overlay.dataset.frame?.includes(b),"exact B scrub preview unavailable");
    const previewHash=hash(Buffer.from(await (await fetch(overlay.src)).arrayBuffer()));
    const reference=hash(execFileSync("ffmpeg",["-hide_banner","-loglevel","error","-i",firstSegment[b],
      "-an","-vf","select=eq(n\\,30)","-frames:v","1","-q:v","4","-f","mjpeg","-"]));
    assert.equal(previewHash,reference,"prepared frame 30 differs from displayed scrub");
    pointer("pointerup",chosen);
    delayed.release();await opening;
    await until(()=>ready(b),"B did not receive its prepared MP4");
    console.log(JSON.stringify({target:chosen,landed:at(),lastScrubFrame30Exact:true,
      preparedBExact:true}));
    assert(Math.abs(at()-chosen)<1e-6,"release during load snapped back to the opening frame");
    const stale=holdManifest(a);
    const first=run("pickCommit("+JSON.stringify(a)+",10,true)");
    await until(()=>stale.held,"A manifest never paused");
    pointer("pointerdown",1.51); pointer("pointerup",1.51);
    const winner=run("pickCommit("+JSON.stringify(b)+",20,true)");
    await winner;
    await until(()=>ready(b),"winner B did not restore before held A response");
    stale.release();await first;
    assert(Math.abs(at()-20/run("state.rate"))<1e-6 && ready(b),"late A applied its seek to B");
    console.log(JSON.stringify({staleRevisionSeekDiscarded:true}));
    // Interrupt a real before/after audition when the old MSE instance is
    // waiting to open. A late sourceopen must not affect the winner's time.
    const interrupted = openGate = {};
    const audition=run("playChange("+JSON.stringify(diff)+","+JSON.stringify(region)+")");
    await until(()=>interrupted.held && run("state.tl.commit")===a,"before sourceopen never held");
    pointer("pointerdown",1.59);pointer("pointerup",1.59);
    await run("pickCommit("+JSON.stringify(b)+",24,true)");
    await until(()=>ready(b),"B never recovered its exact media after interrupted comparison");
    interrupted.release();await audition;
    assert.equal(run("state.tl.commit"),b);
    assert(Math.abs(at()-24/run("state.rate"))<1e-6 && ready(b));
    console.log(JSON.stringify({lateSourceOpenFromCompareIgnored:true}));
    // Only the before-side segment fails. The original reviewed version and its
    // fragments remain healthy: restoring B must not erase the audition error.
    let notice;
    scope.comparisonRow={
      querySelector:()=>notice,
      append:el=>{notice=el;el.remove=()=>{if(notice===el)notice=null;};}
    };
    const compareIntoRow=()=>run("playChange("+JSON.stringify(diff)+","+JSON.stringify(region)+",comparisonRow)");
    failPath="/api/play/"+a+"/0.mp4?";
    await compareIntoRow();
    await until(()=>ready(b) && !run("player.busy"),"failed before side did not restore B");
    const contextual=notice?.children?.join("") || "";
    const general=doc.querySelector("#msg").textContent;
    console.log(JSON.stringify({received503:failureCount,reviewRestoredExact:ready(b),
      visibleFailure:contextual || general || ""}));
    assert(failureCount>0 && /before/i.test(contextual) && /controlled 503/.test(contextual),
      "failed before render silently vanished after source restoration");
    assert.equal(notice.role,"alert");
    failPath=null;
    const retry=compareIntoRow();
    await until(()=>ready(a) && !run("video.paused"),"healthy before retry never played");
    advance();
    await until(()=>ready(b) && !run("video.paused"),"healthy after retry never played");
    advance();await retry;
    assert(!notice,"successful retry left stale error visible");
    console.log(JSON.stringify({retryClearsContextualAlert:true}));
    // A cancelled audition cannot report a delayed 503 in the current selection.
    failPath="/api/play/"+a+"/0.mp4?";
    const obsoleteResponse=metadataGate={prefix:failPath};
    obsoleteResponse.released=new Promise(r=>{obsoleteResponse.release=r;});
    const obsoleteCompare=compareIntoRow();
    await until(()=>obsoleteResponse.held,"obsolete 503 was not held");
    await run("pickCommit("+JSON.stringify(b)+",20,true)");
    await until(()=>ready(b) && !run("player.busy"),"independent selection did not play B");
    obsoleteResponse.release();await obsoleteCompare;
    assert(!notice && !/controlled 503/.test(doc.querySelector("#msg").textContent || ""),
      "obsolete compare error leaked into winning revision");
    // If the second side fails instead of the first, name the side correctly.
    failPath="/api/play/"+b+"/0.mp4?";
    const badAfter=compareIntoRow();
    await until(()=>ready(a) && !run("video.paused"),"before side did not play before after-side failure");
    advance();await badAfter;
    assert(/after/i.test(notice?.children.join("") || "") && /controlled 503/.test(notice.children.join("")));
    await until(()=>!run("player.busy") && run("video.paused"),"failed after side left transport busy or playing");
    failPath=null;
    const repaired=compareIntoRow();
    await until(()=>ready(a) && !run("video.paused"),"before did not play after repair");
    advance();await until(()=>ready(b) && !run("video.paused"),"repaired after side still unavailable");
    advance();await repaired;
    assert(!notice);
    console.log(JSON.stringify({obsolete503Silent:true,failedAfterLabeled:true,repairedAfterExact:true}));
  } finally {
    for (const t of timers) clearInterval(t);
    failHTTP.closeAllConnections(); failHTTP.close(); child.kill("SIGINT");
  }
}
main().catch(e=>{console.error(e.message);process.exitCode=1;});
