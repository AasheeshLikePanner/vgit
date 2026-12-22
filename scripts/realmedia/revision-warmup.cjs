// Local UI-script/HTTP integration check (Node VM; not a browser). Run with two
// prepared, distinct versions whose pictures differ at the supplied frame.
const assert = require("node:assert/strict");
const http = require("node:http");
const { execFileSync, spawn } = require("node:child_process");
const { createHash } = require("node:crypto");
const path = require("node:path");
const vm = require("node:vm");
const digest = data => createHash("sha256").update(data).digest("hex");
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
async function waitFor(test, ms, label) {
  const until = Date.now() + ms;
  while (Date.now() < until) { if (await test()) return; await sleep(20); }
  throw Error(label);
}
async function listen(server) {
  await new Promise((res,rej) => server.once("error",rej).listen(0,"127.0.0.1",res));
  return server.address().port;
}

async function run() {
  const [bin, repo, a, b, frameNumber = "30"] = process.argv.slice(2);
  assert(bin && repo && /^[a-f0-9]+$/.test(a) && /^[a-f0-9]+$/.test(b) && a !== b, "vgit-bin repo tip earlier frame");
  const stub = http.createServer(); const port = await listen(stub); await new Promise(r=>stub.close(r));
  const upstream = 'http://127.0.0.1:' + port;
  const child = spawn(path.resolve(bin), ["serve", "-addr", "127.0.0.1:" + port], { cwd: repo, stdio:"ignore" });
  const held = new Set(), records = [];
  let hold = a;
  // Only pause timeline fetches from the switching tab. Let the same old
  // revision stream normally for another viewer. Real requests still reach
  // VGit; closing the tab-scoped request aborts the local upstream request too.
  let failMetadata = null;
  const proxy = http.createServer((req,res)=>{
    if (failMetadata && req.url === "/api/timeline?rev="+failMetadata.revision) {
      const fault = failMetadata;
      failMetadata = null;
      fault.hit = true;
      fault.release = () => {
        if (fault.disconnect) { res.destroy(); return; }
        res.writeHead(503, {"Content-Type":"application/json"});
        res.end(JSON.stringify({error:"test: timeline temporarily unavailable"}));
      };
      return;
    }
    const isJob = req.headers["x-vgit-qa-strip"] === "1";
    const m = /^\/api\/(frame|waveform)\/([0-9a-f]+)\?/.exec(req.url);
    const revision = m?.[2], gated = !!(isJob && hold && revision === hold);
    const record = { revision, url:req.url, gated, started:Date.now(), aborted:false };
    if (isJob && m) records.push(record);
    if (gated) held.add(record);
    const headers = { ...req.headers, host:"127.0.0.1:"+port }; delete headers["x-vgit-qa-strip"];
    let body, released = !gated;
    function send(){ if(released && body && !res.destroyed){res.writeHead(body.status,body.headers);res.end(body.data);} }
    record.release=()=>{released=true;held.delete(record);send();};
    const outgoing = http.request(upstream+req.url,{method:req.method,headers},r=>{
      const chunks=[];r.on("data",chunk=>chunks.push(chunk));r.on("error",()=>{});
      r.on("end",()=>{body={status:r.statusCode,headers:r.headers,data:Buffer.concat(chunks)};record.upstreamStatus=r.statusCode;send();});
    });
    outgoing.on("error",()=>{if(!res.destroyed)res.destroy();});
    res.on("close",()=>{if(!res.writableEnded){record.aborted=true;held.delete(record);outgoing.destroy();}});
    req.pipe(outgoing);
  });
  try {
    await waitFor(async()=>{try{return(await fetch(upstream+"/api/status")).ok;}catch{return false;}},15000,"server unavailable");
    const base = "http://127.0.0.1:"+await listen(proxy);
    const expected={};let sec;
    for(const rev of [a,b]){
      const pieces=await(await fetch(upstream+"/api/play/"+rev+"/pieces.json")).json();
      const tl=await(await fetch(upstream+"/api/timeline?rev="+rev)).json();
      const rate=String(tl.timeline.rate).split("/").map(Number);
      sec=(Number(frameNumber)+0.25)/(rate[0]/(rate[1]||1));
      assert(sec<pieces.pieces[0].end,"choose a frame in the first segment");
      const mp4=path.resolve(repo,".vgit","cache",pieces.pieces[0].hash+".mp4");
      const bytes=execFileSync("ffmpeg",["-hide_banner","-loglevel","error","-i",mp4,"-an","-vf","select=eq(n\\,"+frameNumber+")","-frames:v","1","-q:v","4","-f","mjpeg","-"]);
      expected[rev]=digest(bytes);
    }
    assert.notEqual(expected[a],expected[b],"two revisions must show different pictures");
    // Run the full served UI script. Only its DOM, image decode and MSE
    // shell are substituted; version selection, the strip queue, AbortSignals,
    // fetch and the loopback VGit server run as implemented.
    const node=()=>({children:[],dataset:{},style:{},classList:{toggle(){},remove(){}},addEventListener(){},setAttribute(){},append(){},replaceChildren(){},pause(){},paused:true,currentTime:0});
    const nodes=new Map();const document={hidden:true,body:node(),addEventListener(){},createElement:node,querySelector:k=>{if(!nodes.has(k))nodes.set(k,node());return nodes.get(k);}};
    let nextDecode;
    class TestImage {
      async decode() {
        this.hash = digest(Buffer.from(await (await fetch(this.src)).arrayBuffer()));
        if (nextDecode) {
          const gate = nextDecode;
          nextDecode = null;
          gate.image = this;
          await gate.done;
        }
      }
    }
    const scope=vm.createContext({document,URL,URLSearchParams,Image:TestImage,
      ResizeObserver:class{observe(){}},requestAnimationFrame:()=>1,setTimeout,clearTimeout,setInterval:()=>1,clearInterval,AbortController,AbortSignal,
      location:new URL(base),fetch:(u,o={})=>fetch(new URL(u,base),/^\/api\/(frame|waveform)\//.test(u)?{...o,headers:{...o.headers,"x-vgit-qa-strip":"1"}}:o)});
    const js=await(await fetch(upstream+"/app.js")).text();
    const ev=x=>vm.runInContext(x,scope);
    ev(js);ev("player.load=async()=>true");
    await waitFor(()=>ev("state.tl?.commit")==a,10000,"UI could not select initial revision");
    // Reproduce the thumbnail loads a visible filmstrip enqueues, with the
    // reference frame first. rAF is intentionally disabled: no canvas claim.
    const stamps=[sec,0.2,0.45,0.78,1.62,2.09,2.71,3.42];
    const queue=()=>ev('for(const t of '+JSON.stringify(stamps)+') thumb(t)');
    const pick=rev=>ev('pickCommit('+JSON.stringify(rev)+')');
    const value=rev=>ev('cache.get('+JSON.stringify('t:'+rev+':'+sec.toFixed(2))+')?.hash');
    const getActual=async rev=>{
      const res=await fetch(base+"/api/frame/"+rev+"?t="+sec+"&review=1");return {status:res.status,source:res.headers.get("X-Vgit-Frame-Source"),hash:digest(Buffer.from(await res.arrayBuffer()))};
    };
    queue();
    await waitFor(()=>held.size===3 && [...held].every(x=>x.upstreamStatus===200),30000,"three genuine old responses not held");
    const old=[...held];const pre=ev("({displayed:state.tl?.commit,queued:jobs.length})");
    assert.equal(pre.displayed,a);assert(pre.queued>0,"fixture has no queue backlog");
    await pick(b);assert.equal(ev("state.tl.commit"),b);queue();
    const independent=await getActual(a);assert.deepEqual(independent,{status:200,source:"playback",hash:expected[a]});
    let fresh;
    try{await waitFor(()=>value(b)===expected[b],4000,"current strip stayed blocked behind abandoned work");fresh=true;}catch{fresh=false;}
    const atSwitch={oldRunning:old.length,oldQueued:pre.queued,oldAborted:old.filter(x=>x.aborted).length,newStarted:records.filter(x=>x.revision===b).length,currentWarmedBeforeRelease:fresh,otherViewerExact:true};
    console.log(JSON.stringify(atSwitch));assert(fresh && atSwitch.oldAborted===3,"new revision must warm before manually releasing old requests");
    hold=null;for(const r of held)r.release();
    const freshPicture=await getActual(b);assert.deepEqual(freshPicture,{status:200,source:"playback",hash:expected[b]});
    // Returning to A must make previously abandoned keys eligible again.
    const n=records.filter(x=>x.revision===a).length;
    await pick(a);queue();
    await waitFor(()=>records.filter(x=>x.revision===a).slice(n).some(x=>x.upstreamStatus===200)&&value(a)===expected[a],10000,"old pending keys poisoned the return to A");
    const returned=await getActual(a);assert.deepEqual(returned,independent);
    console.log(JSON.stringify({currentAndReturnExact:true,old:expected[a],current:expected[b]}));
    // Byte fetch is finished, but decode need not honor an abort. A late
    // completion from the first A must not overwrite the new A's cache key.
    await waitFor(()=>ev("runningJobs.size === 0 && jobs.length === 0"),10000,"strip did not drain");
    const lateTime = 1.41;
    const lateKey = JSON.stringify("t:"+a+":"+lateTime.toFixed(2));
    const gate = {};
    gate.done = new Promise(resolve => { gate.release = resolve; });
    nextDecode = gate;
    ev("thumb("+lateTime+")");
    await waitFor(()=>gate.image,10000,"old A never reached image decode");
    await pick(b);
    await pick(a);
    ev("thumb("+lateTime+")");
    await waitFor(()=>ev("cache.get("+lateKey+")?.hash"),10000,"fresh A remained blocked");
    const owner = ev("cache.get("+lateKey+")");
    assert.notEqual(owner, gate.image);
    assert.equal(owner.hash, gate.image.hash);
    gate.release();
    // Let the promise's .then and .finally both settle.
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(ev("cache.get("+lateKey+")"), owner, "late old A stole fresh A's key");
    console.log(JSON.stringify({staleDecodeCouldNotOverwrite:true}));
    // An unsuccessful selection must not strand the *still visible* version.
    // Remove a genuine cached frame to force a request, not a cached answer.
    const uncachedA = () => ev("cache.delete("+JSON.stringify("t:"+a+":"+sec.toFixed(2))+");thumb("+sec+")");
    const selection = () => ev("({visible:state.tl.commit,selected:state.commit})");
    const fault = failMetadata = {revision:b};
    const switching = pick(b).then(()=>null, e=>e.message);
    await waitFor(()=>fault.hit,10000,"B metadata did not reach proxy");
    fault.release();
    assert.equal(await switching,"test: timeline temporarily unavailable");
    const count = records.length;
    uncachedA();
    let rendered = true;
    try { await waitFor(()=>value(a)===expected[a],2500,"visible revision could not reload"); }
    catch { rendered = false; }
    const { visible, selected } = selection();
    console.log(JSON.stringify({failedMetadataKeptSelection:selected===a,
      visibleStillA:visible===a,visibleFrameReloaded:rendered,
      newHttpRequests:records.length-count}));
    assert.equal(selected,a,"failed revision selected despite old timeline remaining visible");
    assert(rendered,"failure left visible revision's strip disabled");
    // If a newer selection wins first, the old 503 is not its error to show.
    const obsolete = failMetadata = {revision:b};
    const stale = pick(b).then(()=>null, e=>e.message);
    await waitFor(()=>obsolete.hit,10000,"B metadata did not reach proxy on retry");
    await pick(a);
    obsolete.release();
    assert.equal(await stale,null,"discard a superseded selection error");
    uncachedA();
    await waitFor(()=>value(a)===expected[a],10000,"late failure damaged current frame");
    assert.equal(selection().selected,a);
    assert.deepEqual(await getActual(b),{status:200,source:"playback",hash:expected[b]});
    console.log(JSON.stringify({lateHttp503Ignored:true,independentViewerBExact:true}));
    const dropped = failMetadata = {revision:b, disconnect:true};
    const click = ev("pickFromHistory("+JSON.stringify(b)+", true)");
    await waitFor(()=>dropped.hit,10000,"history selection never requested metadata");
    dropped.release();
    await click;
    assert.match(ev('document.querySelector("#msg").textContent'),/Couldn.t open version/);
    assert.equal(selection().selected,a);
    uncachedA();
    await waitFor(()=>value(a)===expected[a],10000,"dropped connection stranded current filmstrip");
    await ev("pickFromHistory("+JSON.stringify(b)+", true)");
    assert.equal(selection().selected,b);
    assert.equal(ev('document.querySelector("#msg").textContent'),"");
    console.log(JSON.stringify({droppedConnectionReported:true,oldFrameExact:true,retrySucceeded:true}));
  } finally {
    hold=null;for(const r of held)r.release();
    proxy.closeAllConnections();proxy.close();child.kill("SIGINT");
  }
}
run().catch(e=>{console.error(e.message);process.exitCode=1;});
