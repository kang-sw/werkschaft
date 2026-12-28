"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const {El, parse} = require("./conv-live-harness.cjs");
const {readAssetSource} = require("./asset-source.cjs");
const read = name => fs.readFileSync(path.join(__dirname, "../assets", name), "utf8");
const delivery = readAssetSource("wsdashboard", "dashboard-composer-delivery.js"), status = readAssetSource("wsdashboard", "dashboard-composer-status.js");
// Held entries expire by wall clock (outboxSync, OUTBOX_LINGER). Freeze it so
// host load cannot expire an entry between its acknowledgement and the asserts.
const NOW = Date.UTC(2026, 0, 1);
class FrozenDate extends Date { static now() { return NOW; } }
function fixture() {
  const root = new El("div");
  const el = parse('<div class="held" data-entry="A"><button data-steer="A"></button><button data-cancel="A"></button></div>')[0];
  root.appendChild(el);
  const ctx = {outbox: [{acked:true, id:"A", el, pics:[], user:"u", at:NOW}],
    Date:FrozenDate, imgs:[], imgTrash:{}, clearTimeout, release(){}, lastUserEntry:()=>"u", OUTBOX_LINGER:30000,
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
  const later = {acked:false, id:"C", el:laterEl, pics:[], user:"u", at:NOW};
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

function patchHarness(initialOutbox, canSteer = true) {
  const convSrc = readAssetSource("wsdashboard", "dashboard-conversation.js");
  const bubbleSrc = read("dashboard-composer-outbox-bubble.js");
  const cur = new El("div");
  cur.className = "conv clive";
  const convlive = new El("div");
  convlive.setAttribute("id", "r-convlive");
  convlive.appendChild(cur);
  const heldacts = new El("template");
  heldacts.setAttribute("id", "heldacts");
  // Render the real clone template with Korean server translations. wsT below
  // deliberately has no held.* entries, matching the client table.
  const translations = JSON.parse(fs.readFileSync(path.join(__dirname, "../../wsi18n/tables/ko.json"), "utf8"));
  const markup = read("dashboard.tmpl").match(/<template id="heldacts">(.*?)<\/template>/s)[1]
    .replace(/{{if \.CanSteer}}(.*?){{end}}/g, (_, body) => canSteer ? body : "")
    .replace(/{{template "hsteer" ""}}/g, '<button class="btn mini hsteer" data-steer=""></button>')
    .replace(/{{template "hcancel" ""}}/g, '<button class="btn mini hcancel" data-cancel=""></button>')
    .replace(/{{t "([^"]+)"}}/g, (_, key) => translations[key]);
  const content = new El("div");
  parse(markup).forEach(el => content.appendChild(el));
  heldacts.content = {
    querySelector(sel) {
      // The shared minimal DOM does not implement :not; preserve its CSS meaning.
      if (sel === ".heldtag:not(.steertag)") {
        return content.querySelectorAll(".heldtag").find(el => !el.classList.contains("steertag")) || null;
      }
      return content.querySelector(sel);
    },
  };
  const outbox = initialOutbox.map(m => Object.assign({}, m));
  outbox.forEach(m => { if (m.el && !m.el.parentNode) cur.appendChild(m.el); });
  const ctx = {
    outbox, imgs: [], imgTrash: {}, clearTimeout, release() {}, lastUserEntry: () => "u", OUTBOX_LINGER: 30000,
    Map, Set, Array, Date: FrozenDate,
    doc: {
      createElement: tag => new El(tag),
      querySelector: sel => sel === "#r-convlive .clive" ? cur
        : sel === "#heldacts" ? heldacts
        : sel === "#convo .msg .src.wb" ? null
        : sel.startsWith("#r-convlive ") ? cur.querySelector(sel.slice("#r-convlive ".length))
        : convlive.querySelector(sel),
      querySelectorAll: sel => convlive.querySelectorAll(sel.startsWith("#r-convlive ") ? sel.slice("#r-convlive ".length) : sel),
    },
    $: () => null, isMacPlatform: false, liveMode: true, wsT: k => k, noteOk() {}, noteWarn() {},
    window: {}, formatUcmdPreview: s => s, parseUcmdBlock: () => null,
    post(route, body, done) { ctx.request = { route, body, done }; },
    patchLiveBubble() {},
  };
  vm.createContext(ctx);
  vm.runInContext(delivery.slice(delivery.indexOf("  function heldAct("), delivery.indexOf("  function ucmdUnescapeXml(")), ctx);
  vm.runInContext(delivery.slice(delivery.indexOf("  function outboxDrop("), delivery.indexOf("  function outboxFail(")), ctx);
  vm.runInContext(delivery.slice(delivery.indexOf("  function outboxAdoptSteered(")), ctx);
  vm.runInContext(status.slice(status.indexOf("  function steerHeld("), status.indexOf("  // applySent marks")), ctx);
  vm.runInContext(bubbleSrc + "\nvar outboxBubbleExport = outboxBubble;", ctx);
  vm.runInContext(convSrc.slice(convSrc.indexOf("  function patchHeldNode("), convSrc.indexOf("  function swapConvLive(")), ctx);

  // Record the held-bubble count after every synchronous DOM mutation on cur.
  const heldHistory = [];
  const recordHeld = () => heldHistory.push(cur.children.filter(c => c.classList && c.classList.contains("held")).length);
  const origInsertBefore = cur.insertBefore.bind(cur);
  cur.insertBefore = (ch, ref) => { const r = origInsertBefore(ch, ref); recordHeld(); return r; };
  const origRemoveChild = cur.removeChild.bind(cur);
  cur.removeChild = (ch) => { const r = origRemoveChild(ch); recordHeld(); return r; };

  return {
    ctx, cur, heldHistory,
    patchHtml(html) {
      const fresh = parse(`<div class="conv clive">${html}</div>`)[0];
      return ctx.patchLiveReply(cur, fresh);
    },
  };
}

for (const all of [false, true]) {
  test("SSE before HTTP steer drops A before inserting B (zero intermediate 2-bubble state), all=" + all, () => {
    const elA = parse('<div class="msg user held" data-entry="A"><div class="mh"><span class="heldtag">대기</span><button data-steer="A"></button><button data-cancel="A"></button></div><div class="bub"><div class="hpart">same text</div></div></div>')[0];
    const h = patchHarness([{ acked: true, id: "A", el: elA, pics: [], user: "u", at: NOW }]);
    const { ctx, cur, heldHistory } = h;

    if (all) ctx.steerAllHeld({});
    else ctx.steerHeld(elA.querySelector("[data-steer]"));

    // SSE arrives BEFORE HTTP response, carrying B with data-steered-from="A".
    const ok = h.patchHtml('<div class="msg user held" data-entry="B" data-steered-from="A"><div class="mh"><span class="heldtag steertag">즉시 전달</span><button data-cancel="B"></button></div><div class="bub"><div class="hpart">same text</div></div></div>');
    assert.equal(ok, true);
    assert.deepEqual(heldHistory, [0, 1], "A must be removed before B is inserted; never 2 held bubbles simultaneously");
    assert.equal(cur.children.length, 1);
    assert.equal(cur.children[0].getAttribute("data-entry"), "B");
    assert.equal(ctx.outbox.length, 0);

    // Late HTTP response arrives cleanly as a no-op.
    ctx.request.done(true, all ? { ok: true, count: 1, remapped: { A: "B" } } : { id: "B" });
    assert.equal(cur.children.length, 1);
    assert.equal(cur.children[0].getAttribute("data-entry"), "B");
    assert.equal(ctx.outbox.length, 0);
  });
}

test("distinct equal-text held entries A1 and A2 never falsely drop A2 when A1 is steered", () => {
  const el1 = parse('<div class="msg user held" data-entry="A1"><div class="mh"><span class="heldtag">대기</span><button data-steer="A1"></button><button data-cancel="A1"></button></div><div class="bub"><div class="hpart">hello</div></div></div>')[0];
  const el2 = parse('<div class="msg user held" data-entry="A2"><div class="mh"><span class="heldtag">대기</span><button data-steer="A2"></button><button data-cancel="A2"></button></div><div class="bub"><div class="hpart">hello</div></div></div>')[0];
  const h = patchHarness([
    { acked: true, id: "A1", el: el1, pics: [], user: "u", at: NOW },
    { acked: true, id: "A2", el: el2, pics: [], user: "u", at: NOW },
  ]);
  const { ctx, cur, heldHistory } = h;

  // Steer only A1; SSE delivers B1 (data-steered-from="A1") while A2 is still only in client outbox.
  ctx.steerHeld(el1.querySelector("[data-steer]"));
  h.patchHtml('<div class="msg user held" data-entry="B1" data-steered-from="A1"><div class="mh"><span class="heldtag steertag">즉시 전달</span><button data-cancel="B1"></button></div><div class="bub"><div class="hpart">hello</div></div></div>');

  assert.equal(Math.max(...heldHistory), 2, "never 3 held bubbles during A1 -> B1 reconciliation");
  assert.deepEqual(cur.children.map(c => c.getAttribute("data-entry")), ["B1", "A2"]);
  assert.deepEqual(ctx.outbox.map(m => m.id), ["A2"]);

  ctx.request.done(true, { id: "B1" });
  assert.deepEqual(cur.children.map(c => c.getAttribute("data-entry")), ["B1", "A2"]);
  assert.deepEqual(ctx.outbox.map(m => m.id), ["A2"]);
});

test("outboxBubble renders steertag without [data-steer] when steer=true and falls back for old daemons", () => {
  const { ctx } = patchHarness([]);
  const steeredEl = ctx.outboxBubble({
    id: "S1",
    body: { text: "now", steer: true },
    pics: [],
    back: { text: "now", chips: [], topics: [], mentions: [] },
  });
  assert.ok(steeredEl.querySelector(".heldtag.steertag"));
  assert.equal(steeredEl.querySelector("[data-steer]"), null);
  assert.equal(steeredEl.querySelector("[data-cancel]").getAttribute("data-cancel"), "S1");

  // Old daemon omitted res.steered -> outboxAcked sets m.steered = false, so
  // outboxBubble preserves [data-steer] for the steerAllHeld fallback.
  const fallbackEl = ctx.outboxBubble({
    id: "S2",
    steered: false,
    body: { text: "now", steer: true },
    pics: [],
    back: { text: "now", chips: [], topics: [], mentions: [] },
  });
  assert.equal(fallbackEl.querySelector(".heldtag.steertag"), null);
  assert.equal(fallbackEl.querySelector("[data-steer]").getAttribute("data-steer"), "S2");
});

test("outboxSync drops optimistic entry A when a full-replace render carries B with data-steered-from=A", () => {
  const { ctx, root } = fixture();
  root.appendChild(parse('<div class="msg user held" data-entry="B" data-steered-from="A"></div>')[0]);
  ctx.outboxSync();
  assert.equal(ctx.outbox.length, 0);
  assert.deepEqual(root.children.map(c => c.getAttribute("data-entry")), ["B"]);
});

// Keep persistence and transport completion under test control; use the real
// flush, pump, settle, acknowledgement, promotion and optimistic DOM paths.
function deliveryHarness(capability) {
  const h = patchHarness([], capability !== "0"), {ctx, cur} = h;
  if (capability !== undefined) cur.setAttribute("data-can-steer", capability);
  const posts = [], timers = new Map();
  Object.assign(ctx, {
    steerAllBtn: {}, rid: "one", ctext: {value: ""}, cmdSel: null, bselections: [], bmentions: [],
    closeRequests: [], stagedActions: [], validStagedActions: x => x || [], wpicks: [], wconsoles: [], imgs: [], textRefs: [], textFiles: [], binFiles: [],
    chipList: () => [], topicNotes: () => [], commitOpenMention() {},
    imgSeq: 0, txtSeq: 0, binSeq: 0, draftDetached: false, outboxPosting: false,
    OUTBOX_WAIT: 1, OUTBOX_LINGER: 1, OUTBOX_ROUTER_WAIT: 305000,
    setTimeout(fn, ms) { const token = {}; timers.set(token, { fn, ms }); return token; },
    clearTimeout(token) { timers.delete(token); },
    persistOutbox(done) { done(true); }, prepareDelivery(m, done) { done(m.body); },
    saveDraft() {}, outboxUnrow() {}, outboxRouteClear() {}, outboxRouteSet() {}, releaseTopics() {}, followConvo() {}, boardFlushViewed() {},
    outboxUnsent: () => ctx.outbox.some(m => !m.acked),
    preRouterEligible: () => false,
    post(route, body, done, routerEligible) { posts.push({route, body, done, routerEligible}); },
    sendMessage(done, opts) {
      const text = ctx.ctext.value;
      if (!text) { if (done) done(false); return; }
      ctx.ctext.value = "";
      enqueue(text, !!(opts && opts.steer));
      if (done) done(true);
    },
  });
  vm.runInContext(delivery.slice(delivery.indexOf("  var composerFlush"), delivery.indexOf("  var studioSendPending")), ctx);
  vm.runInContext(delivery.slice(delivery.indexOf("  function outboxPump("), delivery.indexOf("  function outboxFail(")), ctx);
  function enqueue(text, steer) {
    const m = {body: {text, steer}, pics: [], back: {text, chips: [], topics: [], mentions: []}, user: "u", recoveryState: "queued"};
    ctx.outbox.push(m);
    ctx.outboxPump();
    return m;
  }
  let sequence = 0;
  function ack(request, field) {
    const response = {id: "20261215T120000.000000000Z-" + (++sequence).toString(16).padStart(8, "0")};
    if (field !== undefined) response.steered = field;
    request.done(true, response);
    return response.id;
  }
  function routed(request) {
    const id = "20261215T120000.000000000Z-" + (++sequence).toString(16).padStart(8, "0");
    request.done(true, {id, routed: true});
    return id;
  }
  return {...h, posts, timers, enqueue, ack, routed};
}
for (const capability of [undefined, "1"]) for (const field of [undefined, false, true]) {
  test("real settle honours steer acknowledgement capability=" + capability + " field=" + field, () => {
    const {ctx, posts, ack} = deliveryHarness(capability);
    ctx.ctext.value = "draft";
    ctx.sendAndSteerAll();
    assert.deepEqual(posts.map(p => p.route), ["message"]);
    assert.equal(posts[0].body.steer, true);
    ack(posts[0], field);
    const m = ctx.outbox[0];
    assert.equal(m.acked, true);
    assert.equal(m.steerDeclined, field === false);
    assert.equal(!!m.el.querySelector(".steertag"), field === true);
    assert.equal(!!m.el.querySelector("[data-steer]"), field === undefined);
    assert.equal(m.el.querySelector("[data-cancel]").getAttribute("data-cancel"), m.id);
    assert.deepEqual(posts.map(p => p.route), field === undefined ? ["message", "steer-all"] : ["message"]);
  });
}
for (const pending of [false, true]) for (const draft of [false, true]) {
  test("unsupported real delivery pending=" + pending + " draft=" + draft, () => {
    const {ctx, cur, posts, enqueue, ack} = deliveryHarness("0");
    if (pending) enqueue("earlier", false);
    if (draft) ctx.ctext.value = "draft";
    ctx.sendAndSteerAll();
    assert.equal(ctx.composerFlush, null);
    assert.equal(posts.length, pending || draft ? 1 : 0);
    if (pending) ack(posts[0], false);
    if (draft) {
      const request = posts[posts.length - 1];
      assert.equal(request.body.text, "draft");
      assert.equal(request.body.steer, false);
      ack(request, false);
      const m = ctx.outbox[ctx.outbox.length - 1];
      assert.ok(m.el.querySelector(".heldtag"));
      assert.equal(m.el.querySelector(".steertag"), null);
      assert.equal(m.el.querySelector("[data-steer]"), null);
      assert.ok(m.el.querySelector("[data-cancel]"));
    }
    const stale = parse('<button data-steer="stale"></button>')[0];
    ctx.steerHeld(stale);
    ctx.steerAllHeld({});
    assert.ok(posts.every(p => p.route === "message"));
    assert.equal(posts.length, Number(pending) + Number(draft));
    assert.equal(cur.getAttribute("data-can-steer"), "0");
  });
}
test("supported in-flight delivery settles before promotion and draft acknowledgement", () => {
  const {ctx, posts, enqueue, ack} = deliveryHarness("1");
  enqueue("earlier", false);
  ctx.ctext.value = "later";
  ctx.sendAndSteerAll();
  assert.deepEqual(posts.map(p => p.route), ["message"]);
  ack(posts[0], false);
  assert.deepEqual(posts.map(p => p.route), ["message", "steer-all"]);
  assert.equal(ctx.ctext.value, "later");
  posts[1].done(true, {count: 1});
  assert.deepEqual(posts.map(p => p.route), ["message", "steer-all", "message"]);
  assert.equal(posts[2].body.text, "later");
  assert.equal(posts[2].body.steer, true);
  ack(posts[2], true);
  assert.equal(ctx.composerFlush, null);
  assert.equal(posts.length, 3);
});

test("no-draft flush with in-flight routed send promotes unrelated visible held once after receipt", () => {
  const {ctx, cur, posts, enqueue, ack, routed} = deliveryHarness("1");
  enqueue("earlier held", false);
  const heldId = ack(posts[0], false);
  assert.equal(cur.querySelectorAll("[data-steer]").length, 1);

  enqueue("routed lookup", false);
  ctx.sendAndSteerAll();
  assert.deepEqual(posts.map(p => p.route), ["message", "message"], "no premature steer-all while routed send is in flight");

  const routedId = routed(posts[1]);
  assert.deepEqual(ctx.outbox.map(m => m.id), [heldId]);
  assert.equal(cur.querySelectorAll("[data-entry='" + routedId + "']").length, 0);
  assert.deepEqual(posts.map(p => p.route), ["message", "message", "steer-all"]);

  posts[2].done(true, {ok: true, count: 1, remapped: {[heldId]: "steered-held"}});
  assert.equal(ctx.composerFlush, null);
  assert.equal(cur.querySelectorAll("[data-steer]").length, 0);
  assert.equal(cur.children.length, 1);
  assert.equal(cur.children[0].getAttribute("data-entry"), "steered-held");
  assert.equal(posts.length, 3);
});

test("no-draft flush with only routed send and no held does not steer-all", () => {
  const {ctx, cur, posts, enqueue, routed} = deliveryHarness("1");
  enqueue("routed only", false);
  ctx.sendAndSteerAll();
  assert.deepEqual(posts.map(p => p.route), ["message"]);
  routed(posts[0]);
  assert.equal(ctx.composerFlush, null);
  assert.equal(ctx.outbox.length, 0);
  assert.equal(cur.children.length, 0);
  assert.deepEqual(posts.map(p => p.route), ["message"]);
});

for (const draftOutcome of ["steered", "routed", "fallback"]) {
  test("earlier routed send during draft flush without held skips pre-steer, outcome=" + draftOutcome, () => {
    const {ctx, posts, enqueue, ack, routed} = deliveryHarness("1");
    enqueue("routed lookup", false);
    ctx.ctext.value = "follow up";
    ctx.sendAndSteerAll();
    assert.deepEqual(posts.map(p => p.route), ["message"]);
    assert.equal(ctx.ctext.value, "follow up");

    routed(posts[0]);
    assert.deepEqual(posts.map(p => p.route), ["message", "message"]);
    assert.equal(posts[1].body.text, "follow up");
    assert.equal(posts[1].body.steer, true);

    if (draftOutcome === "steered") ack(posts[1], true);
    else if (draftOutcome === "routed") routed(posts[1]);
    else {
      ack(posts[1], undefined);
      assert.deepEqual(posts.map(p => p.route), ["message", "message", "steer-all"]);
      posts[2].done(true, {ok: true, count: 1});
    }
    assert.equal(ctx.composerFlush, null);
    assert.equal(posts.length, draftOutcome === "fallback" ? 3 : 2);
  });
}

for (const draftOutcome of ["steered", "routed"]) {
  test("earlier routed send during draft flush promotes visible held once before draft, outcome=" + draftOutcome, () => {
    const {ctx, cur, posts, enqueue, ack, routed} = deliveryHarness("1");
    // Server-rendered held bubble stays in DOM until SSE even after steer-all disables its button.
    cur.appendChild(parse('<div class="msg user held" data-entry="H0"><button data-steer="H0"></button><button data-cancel="H0"></button></div>')[0]);
    enqueue("routed lookup", false);
    ctx.ctext.value = "follow up";
    ctx.sendAndSteerAll();
    assert.deepEqual(posts.map(p => p.route), ["message"]);

    routed(posts[0]);
    assert.deepEqual(posts.map(p => p.route), ["message", "steer-all"]);
    assert.equal(ctx.ctext.value, "follow up");

    posts[1].done(true, {ok: true, count: 1, remapped: {H0: "H0-steered"}});
    assert.deepEqual(posts.map(p => p.route), ["message", "steer-all", "message"]);
    assert.equal(posts[2].body.text, "follow up");
    assert.equal(posts[2].body.steer, true);

    if (draftOutcome === "steered") ack(posts[2], true);
    else routed(posts[2]);

    assert.equal(ctx.composerFlush, null);
    assert.deepEqual(posts.map(p => p.route), ["message", "steer-all", "message"], "already pre-steered entry must not trigger a second steer-all");
  });
}

for (const order of ["routed-then-held", "held-then-routed"]) {
  test("mixed in-flight sends without draft promote held after all settle, order=" + order, () => {
    const {ctx, posts, enqueue, ack, routed} = deliveryHarness("1");
    enqueue("first", false);
    enqueue("second", false);
    ctx.sendAndSteerAll();
    assert.deepEqual(posts.map(p => p.route), ["message"]);

    if (order === "routed-then-held") {
      routed(posts[0]);
      assert.deepEqual(posts.map(p => p.route), ["message", "message"], "no premature steer-all while second is still in flight");
      ack(posts[1], false);
    } else {
      ack(posts[0], false);
      assert.deepEqual(posts.map(p => p.route), ["message", "message"], "no premature steer-all while second is still in flight");
      routed(posts[1]);
    }

    assert.deepEqual(posts.map(p => p.route), ["message", "message", "steer-all"]);
    posts[2].done(true, {ok: true, count: 1});
    assert.equal(ctx.composerFlush, null);
  });

  test("mixed in-flight sends with draft promote held before draft, order=" + order, () => {
    const {ctx, posts, enqueue, ack, routed} = deliveryHarness("1");
    enqueue("first", false);
    enqueue("second", false);
    ctx.ctext.value = "draft";
    ctx.sendAndSteerAll();
    assert.deepEqual(posts.map(p => p.route), ["message"]);

    if (order === "routed-then-held") {
      routed(posts[0]);
      assert.deepEqual(posts.map(p => p.route), ["message", "message"]);
      ack(posts[1], false);
    } else {
      ack(posts[0], false);
      assert.deepEqual(posts.map(p => p.route), ["message", "message"]);
      routed(posts[1]);
    }

    assert.deepEqual(posts.map(p => p.route), ["message", "message", "steer-all"]);
    assert.equal(ctx.ctext.value, "draft");
    posts[2].done(true, {ok: true, count: 1});
    assert.deepEqual(posts.map(p => p.route), ["message", "message", "steer-all", "message"]);
    assert.equal(posts[3].body.steer, true);
    ack(posts[3], true);
    assert.equal(ctx.composerFlush, null);
  });
}

for (const capability of ["0", "1"]) test("first held bubble clones localized template capability=" + capability, () => {
  const {ctx, cur} = patchHarness([], capability === "1");
  cur.setAttribute("data-can-steer", capability);
  assert.equal(cur.querySelector(".heldtag"), null);
  const bubble = ctx.outboxBubbleExport({id: "first", body: {steer: false}, pics: [], back: {text: "first", chips: [], topics: [], mentions: []}});
  const tag = bubble.querySelector(".heldtag");
  const translations = JSON.parse(fs.readFileSync(path.join(__dirname, "../../wsi18n/tables/ko.json"), "utf8"));
  assert.ok(translations["held.held"].trim());
  assert.ok(translations["held.held.title"].trim());
  assert.equal(tag.textContent, translations["held.held"]);
  assert.equal(tag.getAttribute("title"), translations["held.held.title"]);
  assert.equal(bubble.querySelector(".steertag"), null);
});

test("outboxPump computes pre-router eligibility once before arming 305s vs 30s watchdog and forwards it to post", () => {
  const {ctx, posts, timers, enqueue, routed, ack} = deliveryHarness("1");
  ctx.OUTBOX_WAIT = 30000;
  let calls = 0;
  let nextEligible = true;
  ctx.preRouterEligible = () => { calls++; return nextEligible; };

  enqueue("pre-router message", false);
  assert.equal(calls, 1);
  assert.equal(posts.length, 1);
  assert.equal(posts[0].routerEligible, true);
  assert.deepEqual([...timers.values()].map(t => t.ms), [305000]);
  routed(posts[0]);

  nextEligible = false;
  enqueue("ordinary message", false);
  assert.equal(calls, 2);
  assert.equal(posts.length, 2);
  assert.equal(posts[1].routerEligible, false);
  assert.deepEqual([...timers.values()].map(t => t.ms), [30000]);
  ack(posts[1], false);
});
