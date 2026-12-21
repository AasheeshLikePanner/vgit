// Run with node, without a browser. Stub only the player, layout and HTTP boundary.
const {test} = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");
const source = fs.readFileSync(path.join(__dirname,"../server/ui/app.js"),"utf8");
const section = source.slice(source.indexOf("let historyRequest"),source.indexOf("const decidedCount"));
const commit = (...hashes) => hashes.map(hash => ({hash, message: "Cut " + hash}));
const deferred = () => Promise.withResolvers();
function harness(api) {
  const nodes = {};
  function $(id) { return nodes[id] ||= {children:[], replaceChildren(...c) {this.children=c;}, append(){}}; }
  const el = (tag, props, ...contents) => ({
    dataset:{h:props?.["data-h"]}, props, contents, setAttribute(name,value){this[name]=value;}
  });
  const settings = {branches:{main:"m1", idea:"i1"}, labels:{}, branch:"main",
                    log:commit("m1","old"), commit:null};
  const played = [];
  const ctx = vm.createContext({$, el, api, state: settings, short:(h)=>h.slice(0,10), ago:()=>"",
    rat:Number, tc:String, layout(){}, redraw(){}, renderDetail(){}, tag(){}, comparison:0,
    video:{pause(){},currentTime:0}, player:{load(h){played.push(h);return Promise.resolve(true);}}
  });
  vm.runInContext(section,ctx);
  return {...ctx, nodes, played};
}
const tl = h => ({timeline:{name:"Cut " + h,rate:"24"},duration:2});
test("a slower previous branch cannot relabel or replace the newest selection", async () => {
  const slow = deferred();
  const a = harness(url => url.startsWith("/api/log?rev=main") ? slow.promise
    : url.startsWith("/api/log?rev=idea") ? Promise.resolve(commit("i1"))
    : Promise.resolve(tl(url.split("=").at(-1))));
  const p = a.pickBranch("main");
  await a.pickBranch("idea");
  slow.resolve(commit("m1"));
  await p;
  assert.equal(a.nodes["#subtitle"].textContent,"i1 · Latest on idea");
  assert.deepEqual(a.played,["i1"]);
  assert.equal(a.nodes["#commits"].children[0].dataset.h,"i1");
});
test("an explicit historical click survives a poll already in flight", async () => {
  const poll = deferred(); let logs=0;
  const a = harness(url => url.startsWith("/api/log") ? (++logs===1 ? Promise.resolve(commit("m1","old")) : poll.promise)
    : Promise.resolve(tl(url.split("=").at(-1))));
  await a.loadLog(true);
  const pending = a.loadLog(true);
  await a.nodes["#commits"].children[1].props.onclick();
  a.state.branches.main="m2";
  poll.resolve(commit("m2","m1","old"));
  await pending;
  assert.equal(a.nodes["#subtitle"].textContent,"old · Earlier on main");
  assert.equal(a.state.pinned,true);
  assert.deepEqual(a.played,["m1","old"]);
});
test("a slow revision response cannot replace a newer pick on the same branch", async () => {
  const slow=deferred();
  const a = harness(url => url.endsWith("=old") ? slow.promise
    : Promise.resolve(tl(url.split("=").at(-1))));
  const p = a.pickCommit("old",undefined,true);
  await a.pickCommit("m1");
  slow.resolve(tl("old"));
  await p;
  assert.deepEqual(a.played,["m1"]);
  assert.equal(a.nodes["#subtitle"].textContent,"m1 · Latest on main");
});
