"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const {El, parse} = require("./conv-live-harness.cjs");
const read = name => fs.readFileSync(path.join(__dirname, "../assets", name), "utf8");
const delivery = read("dashboard-composer-delivery.js"), status = read("dashboard-composer-status.js");
function fixture() {
  const root = new El("div");
  const el = parse('<div class="held" data-entry="A"><button data-steer="A"></button><button data-cancel="A"></button></div>')[0];
  root.appendChild(el);
  const ctx = {outbox: [{acked:true, id:"A", el, pics:[], user:"u", at:Date.now()}],
    imgs:[], imgTrash:{}, clearTimeout, release(){}, lastUserEntry:()=>"u", OUTBOX_LINGER:30000,
    doc:{querySelector:()=>root, querySelectorAll:()=>root.querySelectorAll("[data-steer]")},
    $:()=>null, isMacPlatform:false, liveMode:true, wsT:k=>k, noteOk(){}, noteWarn(){},
    post(route, body, done){ctx.request={route, body, done};}
  };
  vm.createContext(ctx);
  vm.runInContext(delivery.slice(delivery.indexOf("  function outboxDrop("), delivery.indexOf("  function outboxFail(")), ctx);
  vm.runInContext(delivery.slice(delivery.indexOf("  function outboxAdoptSteered(")), ctx);
  vm.runInContext(status.slice(status.indexOf("  function steerHeld("),status.indexOf("  // applySent marks")),ctx);
  return {ctx, root, el, render(){root.appendChild(parse('<div class="held" data-entry="B"></div>')[0]);ctx.outboxSync();}};
}
for (const all of [false,true]) for (const first of ["http","sse"]) {
  test("steer handoff all="+all+" first="+first,()=>{
    const h=fixture(), {ctx,root,el}=h;
    if(all)ctx.steerAllHeld({}); else ctx.steerHeld(el.querySelector("[data-steer]"));
    if(first==="sse")h.render();
    ctx.request.done(true,all?{ok:true,count:1,remapped:{A:"B"}}:{id:"B"});
    if(first==="http"){
      assert.equal(root.children.length,1);
      assert.equal(el.getAttribute("data-entry"),"B");
      assert.equal(el.querySelector("[data-steer]"),null);
      assert.equal(el.querySelector("[data-cancel]").getAttribute("data-cancel"),"B");
      h.render();
    }
    assert.equal(root.children.length,1);
    assert.equal(root.children[0].getAttribute("data-entry"),"B");
    assert.equal(ctx.outbox.length,0);
  });
}
test("old daemon fallback drops acked steer placeholders only",()=>{
  const h=fixture(), {ctx,root}=h;
  ctx.outbox.push({acked:false,id:"unsent"});
  ctx.steerAllHeld({});
  ctx.request.done(true,{ok:true,count:1});
  h.render();
  assert.equal(root.children.length,1);
  assert.equal(ctx.outbox.length,1);
  assert.equal(ctx.outbox[0].id,"unsent");
});
test("missing single-steer ID drops placeholder",()=>{
  const {ctx,el,root}=fixture();
  ctx.steerHeld(el.querySelector("[data-steer]"));
  ctx.request.done(true,{});
  assert.equal(root.children.length,0);
});


for (const count of [0, 1]) test("old daemon fallback preserves later acknowledgement, count=" + count, () => {
  const {ctx, root} = fixture();
  const laterEl = parse('<div class="held" data-entry="C"><button data-steer="C"></button><button data-cancel="C"></button></div>')[0];
  const later = {acked:false, id:"C", el:laterEl, pics:[], user:"u", at:Date.now()};
  ctx.outbox.push(later);
  ctx.steerAllHeld({});
  later.acked = true;
  root.appendChild(laterEl);
  ctx.request.done(true, {ok:true, count});
  assert.equal(ctx.outbox.length, 1);
  assert.equal(ctx.outbox[0], later);
  assert.equal(root.children.length, 1);
  assert.equal(root.children[0], laterEl);
  assert.equal(laterEl.querySelector("[data-steer]").getAttribute("data-steer"), "C");
  assert.equal(laterEl.querySelector("[data-cancel]").getAttribute("data-cancel"), "C");
});
