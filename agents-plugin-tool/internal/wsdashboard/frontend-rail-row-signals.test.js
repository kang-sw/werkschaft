const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { makeMiniDOM } = require("./testdata/rail-test-dom.cjs");
const source = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const plain = x => JSON.parse(JSON.stringify(x));

function world() {
  const parses = [], { doc } = makeMiniDOM(html => parses.push(html));
  const c = vm.createContext({ window: { WsCompanion: {} }, doc });
  for (const name of ["rail.js", "dashboard-companion-alert.js", "dashboard-companion-stage-signals.js"]) {
    vm.runInContext(source(name), c);
  }
  return { c, doc, parses, R: c.window.WsRail, C: c.window.WsCompanion };
}
function streamFunction(c, name) {
  const match = source("dashboard-stream.js").match(new RegExp("^(  +)function " + name + "\\([^\\n]*\\{[\\s\\S]*?^\\1\\}", "m"));
  assert.ok(match, name);
  vm.runInContext(match[0], c);
}
function row(id, attrs = "", inner = "", label = id, cls = "") {
  return `<div class="rs ${cls}" data-rid="${id}" ${attrs}><a class="rl"><span class="rid">${label}</span></a>${inner}<template class="shp-source">hover</template></div>`;
}
const wrap = rows => `<section data-full-rail="1">${rows}</section>`;
function parse(doc, html) { const box = doc.createElement("div"); box.innerHTML = html; return box; }
function patch(R, doc, base, order, changed = []) {
  return R.rowInputPatch(base, { hash: "next", order, rows: changed.map(([key, html]) => ({key, html, hash: key + "-new"})) }, doc);
}
function readFacts(fragment) {
  return Array.from(fragment.querySelectorAll(".rs[data-rid]"), n => ({
    rid: n.dataset.rid, inactive: n.matches(".ended, .stopped, .archived"),
    ended: n.matches(".ended, .stopped"), ap: n.hasAttribute("data-ap"),
    parent: n.closest(".rkids")?.getAttribute("data-parent") ?? null,
    busy: n.dataset.busy === "1", top: !n.hasAttribute("data-g"), active: n.dataset.active === "1",
    kap: !!n.querySelector(".kap"), err: !!n.querySelector(".hb.err"), asks: n.getAttribute("data-asks"),
    title: (n.querySelector(".rl .rid") || n.querySelector(".rid"))?.textContent || ""
  }));
}
function observerState(observer, ids) {
  return {
    counts: observer.counts(),
    rows: ids.map(id => [id, observer.pending(id), observer.inactive(id)]),
    posture: ids.flatMap(id => ["idle", "thinking", "permission", "error"].map(activity => observer.posture(id, activity, observer.inactive(id))))
  };
}

test("mounted companion observes rail deltas as structured rows with zero full-rail parses", () => {
  const { c, doc, parses, R, C } = world(), observed = [], attention = [], scans = [], queued = [];
  const structuredObserver = C.railSignals(), domObserver = C.railSignals();
  let hidden = false, fragCalls = 0;
  Object.assign(c, {
    WsRail: R, shell: true, framed: false, rid: "p", assetsSkewed: false,
    railInput: null, railFirst: true, railBaselined: false, railDisconnectedAt: null, RAIL_RECONNECT_GRACE_MS: 60000,
    pageHidden: () => hidden, hiddenRegions: {}, current: () => true,
    railAttention: { observe(rows, id, baseline) { attention.push({rows, baseline}); } },
    apScan(fragment, name, baseline) { scans.push({fragment, baseline}); },
    frag(html) { fragCalls++; return parse(doc, html); }, q: (sel, fragment) => fragment.querySelectorAll(sel),
    tlHold() {}, companionSettled() {}, companionRelay: null, boardReturnTimer: 0,
    queueRegionApply(ev) { queued.push(ev); },
  });
  C.hasRailObserver = () => true;
  C.observeRail = (snapshot, id, baseline) => {
    assert.ok(Array.isArray(snapshot.rows), "companion receives structured rows even on baseline/hidden updates");
    observed.push({ snapshot, winner: structuredObserver.read(snapshot, id, baseline), baseline });
  };
  vm.runInContext(source("dashboard-stream-input.js"), c);
  for (const name of ["receiveRegion", "onRailRows"]) streamFunction(c, name);
  const order = ["p", "child", "other", "ended", "stopped", "archived"];
  const raw = wrap(row("p", 'data-asks="" data-busy="1" data-active="1"', '<span class="kap"></span>') +
    `<div class="rkids" data-parent="p">${row("child", 'data-g="1" data-asks=""')}</div>` +
    row("other", 'data-g="1" data-asks=""') + row("ended", 'data-ap data-asks="ignored"', '', 'End', 'ended') +
    row("stopped", 'data-ap', '<span class="hb err"></span>', 'Stop', 'stopped') + row("archived", 'data-asks=""', '', 'Archive', 'archived'));
  c.railInput = R.rowInputFull(raw, doc);
  assert.equal(parses.filter(s => s.includes('data-full-rail')).length, 1, "full input parses once");
  c.streamInputRecord("rail", "full", c.railInput, true);
  c.receiveRegion({name: "rail", hash: "full", html: c.railInput});
  assert.equal(fragCalls, 0, "baseline notifications reuse parsed full input");
  assert.equal(scans[0].fragment, c.railInput.parsed);

  function parity(input, baseline) {
    const fragment = parse(doc, R.rowInputHTML(input));
    const last = observed.at(-1), a = attention.at(-1);
    assert.deepEqual(plain(last.snapshot.rows), readFacts(fragment));
    assert.deepEqual(plain(a.rows.map(n => [n.getAttribute("data-rid"), n.getAttribute("data-asks")])),
      Array.from(fragment.querySelectorAll(".rs[data-rid]"), n => [n.dataset.rid, n.getAttribute("data-asks")]));
    assert.equal(last.baseline, baseline);
    assert.equal(a.baseline, baseline);
    assert.deepEqual(plain(last.winner), plain(domObserver.read(fragment, "p", baseline)));
    assert.deepEqual(plain(observerState(structuredObserver, order)), plain(observerState(domObserver, order)));
  }
  parity(c.railInput, true);
  function delta(nextOrder, rows, expectedWinner) {
    parses.length = 0; fragCalls = 0;
    c.onRailRows({hash: "delta", order: nextOrder, rows: rows.map(([key, html]) => ({key, html, hash: "changed"}))});
    assert.equal(parses.filter(s => s.includes('data-full-rail')).length, 0, "delta never parses the whole rail");
    assert.equal(fragCalls, 0);
    c.railInput = c.streamInputGet("rail");
    parity(c.railInput, false);
    if (expectedWinner) assert.deepEqual(plain(observed.at(-1).winner), expectedWinner);
  }
  delta(order, [["child", row("child", 'data-g="1" data-ap data-asks=""')]]);
  assert.equal(structuredObserver.pending("p"), false, "child approval suppresses parent rollup");
  const reordered = ["p", "other", "child", "ended", "stopped", "archived"];
  delta(reordered, []);
  assert.equal(structuredObserver.pending("p"), true, "child approval moved out of parent's slot");
  assert.equal(observed.at(-1).snapshot.rows.find(r => r.rid === "other").parent, "p");
  delta(reordered, [["other", row("other", 'data-g="1" data-asks="a b"', '', '  Renamed   session\u202e  ')]], {
    rid: "other", kind: "ask.open", token: "ask:other:a", rank: 260, source: "rail", reason: "ask", title: "Renamed session"
  });
  delta(reordered, [["other", row("other", 'data-g="1" data-asks="a b"', '<span class="hb err"></span>')]]);
  assert.equal(observed.at(-1).winner.kind, "session.error");
  assert.ok(queued.length >= 5);

  // Notifications still need approval args, workspace labels and previews.
  // Hidden deltas and a resumed first delta baseline share at most one parse.
  hidden = true; parses.length = 0; fragCalls = 0;
  c.onRailRows({hash: "hidden", order: reordered, rows: []});
  assert.equal(fragCalls, 1);
  assert.equal(parses.filter(s => s.includes('data-full-rail')).length, 1);
  parity(c.railInput, false);
  hidden = false; c.railFirst = true; c.railBaselined = false; fragCalls = 0;
  c.onRailRows({hash: "resumed", order: reordered, rows: []});
  assert.equal(fragCalls, 1, "resumed delta baseline is allowed one notification parse");
  parity(c.railInput, true);
  assert.equal(R.rowInputSignals("legacy rail"), null);
});

test("mergeRows consumes cached nodes, falls back after consumption and keeps pristine comparisons", () => {
  const { doc, parses, R } = world();
  const raw = wrap(row("a", 'data-asks=""') + row("b")), base = R.rowInputFull(raw, doc);
  const root = parse(doc, raw), next = patch(R, doc, base, ["a", "b"], [["a", row("a", 'data-asks="q"')]]);
  const cached = next.rows.a.node, bare = next.rows.a.bare;
  assert.equal(next.rows.b, base.rows.b, "unchanged records are shared");
  parses.length = 0;
  assert.equal(R.mergeRows(root, base, next), true);
  assert.equal(parses.length, 0, "cached merge invokes rowNode zero times");
  assert.equal(root.querySelector('[data-rid="a"]'), cached);
  assert.equal(next.rows.a.node, null, "inserted cache is consumed");
  cached.classList.add("cur"); cached.querySelector(".rid").textContent = "client mutation";
  assert.equal(next.rows.a.bare, bare);
  assert.equal(R.rowInputHTML(next).includes("client mutation"), false);

  // Replaying the same next input into a second rail cannot reuse live DOM.
  const secondRoot = parse(doc, raw); parses.length = 0;
  assert.equal(R.mergeRows(secondRoot, base, next), true);
  assert.equal(parses.length, 1, "only the consumed next row falls back to rowNode");
  assert.notEqual(secondRoot.querySelector('[data-rid="a"]'), cached);
  assert.equal(root.querySelector('[data-rid="a"]'), cached, "first live rail retains its node");

  const hover = patch(R, doc, next, ["a", "b"], [["a", row("a", 'data-asks="q"').replace('>hover<', '>new hover<')]]);
  parses.length = 0;
  assert.equal(R.mergeRows(root, next, hover), false, "hover comparison uses pristine bare, ignoring client marks");
  assert.equal(parses.length, 0);
  assert.equal(root.querySelector('[data-rid="a"]'), cached);
  assert.equal(hover.rows.a.node, null, "moving a cached subtree also consumes its row cache");
});

test("invalid merges leave cached rows pristine and replacement inputs retain no dropped records", () => {
  const { doc, R } = world();
  const raw = wrap(row("a") + row("b")), base = R.rowInputFull(raw, doc), root = parse(doc, raw);
  const next = patch(R, doc, base, ["a", "b"], [["a", row("a", 'data-ap')], ["b", row("b", 'data-ap')]]);
  const cached = next.rows.a.node;
  root.querySelector('[data-rid="b"]').remove();
  assert.equal(R.mergeRows(root, base, next), null);
  assert.equal(next.rows.a.node, cached);
  assert.equal(cached.hasAttribute("data-ap"), true);
  const replacement = patch(R, doc, base, ["a", "c"], [["c", row("c")]]);
  assert.deepEqual(Object.keys(replacement.rows), ["a", "c"]);
  assert.equal(replacement.rows.b, undefined);
  assert.equal(replacement.parsed, undefined);
  assert.equal(Object.values(replacement).includes(base), false, "inputs do not link previous record sets");
});
