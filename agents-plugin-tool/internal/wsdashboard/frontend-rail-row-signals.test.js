const assert = require("node:assert/strict");
const test = require("node:test");
const vm = require("node:vm");
const { makeMiniDOM } = require("./testdata/rail-test-dom.cjs");
const source = name => require("./testdata/asset-source.cjs").readAssetSource("wsdashboard", name);
const plain = x => JSON.parse(JSON.stringify(x));

function world() {
  const parses = [], { doc } = makeMiniDOM(html => parses.push(html));
  const caches = [];
  class Cache extends Map { constructor() { super(); caches.push(this); } }
  const c = vm.createContext({ window: { WsCompanion: {} }, doc, WeakMap: Cache });
  for (const name of ["rail.js", "dashboard-companion-alert.js", "dashboard-companion-stage-signals.js"]) {
    vm.runInContext(source(name), c);
  }
  return { c, doc, parses, caches, R: c.window.WsRail, C: c.window.WsCompanion };
}
function streamFunction(c, name) {
  const match = source("dashboard-stream.js").match(new RegExp("^(  +)function " + name + "\\([^\\n]*\\{[\\s\\S]*?^\\1\\}", "m"));
  assert.ok(match, name);
  vm.runInContext(match[0], c);
}
function row(id, attrs = "", inner = "", label = id, cls = "") {
  return `<div class="rs ${cls}" data-rid="${id}" ${attrs}><a class="rl"><span class="rid">${label}</span></a><button class="drren" data-label="${label}"></button>${inner}<template class="shp-source">hover</template></div>`;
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
    unheldAsks: n.getAttribute("data-unheld-asks"),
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
    migrationPlaceholder: false, migrationRailUpdate() {},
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
    assert.deepEqual(plain(a.rows.map(n => [n.getAttribute("data-rid"), n.getAttribute("data-asks"), n.getAttribute("data-unheld-asks")])),
      Array.from(fragment.querySelectorAll(".rs[data-rid]"), n => [n.dataset.rid, n.getAttribute("data-asks"), n.getAttribute("data-unheld-asks")]));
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
  // A newly held ask arrives in raw data-asks only: no companion alert.
  delta(reordered, [["other", row("other", 'data-g="1" data-asks="a b c" data-unheld-asks="a b"')]]);
  assert.notEqual(observed.at(-1).winner?.kind, "ask.open", "held ask never alerts");
  assert.equal(observed.at(-1).snapshot.rows.find(r => r.rid === "other").unheldAsks, "a b");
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

test("rail sources stay lazy through installs and hover-only deltas", () => {
  const { doc, parses, R } = world();
  const raw = wrap(row("a") + row("b"));
  const base = R.rowInputFull(raw, doc), root = parse(doc, raw);
  const legacy = R.hoverUpdates(root);
  assert.equal(root.querySelector(".shp-source"), null);
  const next = patch(R, doc, base, ["a", "b"], [["a", row("a").replace(">hover<", ">latest<")]]);
  parses.length = 0;
  assert.equal(R.mergeRows(root, base, next), false);
  assert.equal(parses.length, 0);
  assert.equal(root.querySelector(".shp-source"), null);
  assert.equal(next.rows.a.node, null);
  assert.ok(next.rows.a.html.includes("latest"));
  assert.equal(next.rows.a.bare, base.rows.a.bare);
  assert.equal(legacy(raw), true);
  assert.equal(root.querySelector(".shp-source"), null);
});

test("pointer and keyboard demand restore current sources and preserve lazy siblings", () => {
  const { doc, R } = world(), events = {};
  const raw = wrap(row("a") + row("b")), base = R.rowInputFull(raw, doc), root = parse(doc, raw);
  R.hoverUpdates(root);
  const a = root.querySelector('[data-rid="a"]'), b = root.querySelector('[data-rid="b"]');
  const create = doc.createElement;
  doc.createElement = tag => { const n = create(tag); n.style = {}; return n; };
  doc.body = root; doc.documentElement = root;
  doc.addEventListener = (name, fn) => { events[name] = fn; };
  doc.elementFromPoint = () => a;
  for (const n of [a, b]) {
    const matches = n.matches.bind(n);
    n.matches = sel => sel === ":hover" || sel === ":focus-visible" || matches(sel);
    n.isConnected = true;
    n.getClientRects = () => [1];
    n.getBoundingClientRect = () => ({top: 0, right: 10, left: 0});
  }
  const win = {innerWidth: 1000, innerHeight: 800, addEventListener() {},
    MutationObserver: class { observe() {} }};
  R.hover(doc, win);
  events.mouseover({target: a, clientX: 0, clientY: 0});
  assert.equal(a.querySelector(".shp-source").innerHTML, "hover");
  assert.equal(b.querySelector(".shp-source"), null);
  const next = patch(R, doc, base, ["a", "b"], [["a", row("a").replace(">hover<", ">updated<")],
    ["b", row("b").replace(">hover<", ">keyboard<")]]);
  assert.equal(R.mergeRows(root, base, next), false);
  assert.equal(a.querySelector(".shp-source").innerHTML, "updated");
  assert.equal(b.querySelector(".shp-source"), null);
  events.keydown({key: "Tab"});
  doc.activeElement = b;
  events.focusin({target: b});
  assert.equal(b.querySelector(".shp-source").innerHTML, "keyboard");
});

test("fold demand restores ended rows and keyed deltas can update detached fold rows", () => {
  const { doc, R } = world();
  const raw = '<div class="rws"><div class="wsbody"><div class="rsessions">' +
    row("a") + '<div class="rended" data-k="del"><div class="rsessions">' +
    row("b", "", "", "B", "ended") + '</div></div></div></div></div>';
  const base = R.rowInputFull(raw, doc), root = parse(doc, raw);
  R.hoverUpdates(root);
  assert.equal(root.querySelector(".rended"), null);
  const next = patch(R, doc, base, ["a", "b"], [["b", row("b", "", "", "New B", "ended")]]);
  assert.equal(R.mergeRows(root, base, next), true);
  assert.equal(root.querySelector(".rended"), null);
  const fold = R.foldSource(root.querySelector(".wsbody"), "del");
  assert.ok(fold);
  assert.equal(fold.querySelector(".rid").textContent, "New B");
  assert.equal(fold.querySelector(".shp-source"), null);
});

test("reload and full lifecycle installs bind fold sources to current worktree owners", () => {
  const { doc, R } = world();
  const markup = (kind, label) => '<div class="rws"><div class="wsbody"><div class="rwt"><div class="rsessions">' +
    row("a") + (kind ? '<div class="rended" data-k="' + kind + '"><div class="rsessions">' : '') +
    row("b", "", "", label, kind === "arch" ? "archived" : kind ? "ended" : "") +
    (kind ? '</div></div>' : '') + '</div></div></div></div>';
  function install(raw) {
    const input = R.rowInputFull(raw, doc), root = parse(doc, R.rowInputHTML(input));
    R.hoverUpdates(root);
    assert.equal(root.querySelector(".rended"), null);
    assert.equal(root.querySelector(".shp-source"), null);
    return {input, root, group: root.querySelector(".rwt")};
  }
  const first = install(markup("arch", "Before reload"));
  const reload = install(markup("arch", "After reload"));
  assert.equal(R.foldSource(reload.group, "arch").querySelector(".rid").textContent, "After reload");
  assert.equal(first.root.querySelector(".rended"), null, "reload demand cannot restore an old owner");
  const deleted = install(markup("del", "Deleted"));
  assert.equal(R.mergeRows(reload.root, reload.input, deleted.input), null, "lifecycle shell changes require canonical full install");
  assert.equal(R.foldSource(deleted.group, "arch"), null);
  assert.equal(R.foldSource(deleted.group, "del").querySelector(".rid").textContent, "Deleted");
  const live = install(markup("", "Restored"));
  assert.equal(R.foldSource(live.group, "del"), null);
  assert.equal(live.root.querySelectorAll(".rs").length, 2);
});

test("foldedSessions names cold rows and their rows box without materializing them", () => {
  const { doc, parses, R } = world();
  const raw = '<div class="rws"><div class="wsbody"><div class="rsessions">' + row("a") +
    '<div class="rended" data-k="arch"><div class="rsessions">' + row("b", "", "", "B", "archived") + '</div></div>' +
    '<div class="rended" data-k="del"><div class="rsessions">' + row("c", "", "", "C", "ended") + '</div></div>' +
    '</div></div></div>';
  const root = parse(doc, raw), box = root.querySelector(".rsessions");
  R.hoverUpdates(root);
  parses.length = 0;
  const found = Array.from(R.foldedSessions(root));
  assert.deepEqual(found.map(s => s.rid), ["b", "c"], "a plain folder's folds are covered");
  assert.ok(found.every(s => s.box === box));
  assert.equal(parses.length, 0);
  assert.equal(root.querySelector(".rended"), null);
});

// Inspect every value, including any template.content or detached subtree a
// regression stores. Document queries alone cannot establish DOM residency.
function assertColdValues(caches) {
  let records = 0;
  function walk(value) {
    if (value === null || typeof value !== "object") return;
    assert.equal(value.nodeType, undefined, "cold cache must contain no native or detached DOM nodes");
    for (const child of Object.values(value)) walk(child);
  }
  for (const cache of caches) for (const value of cache.values()) { walk(value); records += value.length; }
  return records;
}

test("cold caches contain only data through deltas and materialize latest content once", () => {
  const { doc, parses, caches, R } = world();
  const coldRows = Array.from({length: 120}, (_, i) => row("cold" + i, "", "", "C" + i, "archived")).join("");
  const raw = '<div class="rws"><div class="wsbody"><div class="rwt"><div class="rsessions">' + row("a") +
    '<div class="rended" data-k="arch"><div class="rsessions">' + coldRows + '</div></div></div></div></div></div>';
  let input = R.rowInputFull(raw, doc);
  const root = parse(doc, raw), applyLegacy = R.hoverUpdates(root), group = root.querySelector(".rwt");
  assert.equal(assertColdValues(caches), 2, "one active-row source and one folded string record");
  const before = root.querySelectorAll("*").length;
  for (const label of ["latest", "newest"]) {
    const next = patch(R, doc, input, input.order, [["cold71", row("cold71", "", "", "C71", "archived").replace(">hover<", ">" + label + "<")],
      ["a", row("a").replace(">hover<", ">" + label + " active<")]]);
    parses.length = 0;
    let creates = 0;
    const create = doc.createElement;
    doc.createElement = tag => { creates++; return create(tag); };
    assert.equal(R.mergeRows(root, input, next), false);
    doc.createElement = create;
    assert.equal(creates, 0, "cold hover-only apply creates no elements");
    assert.equal(parses.length, 0, "cold hover-only apply does not parse sources");
    assert.equal(root.querySelectorAll("*").length, before);
    assert.equal(next.rows.cold71.node, null);
    assert.equal(assertColdValues(caches), 2);
    input = next;
  }
  parses.length = 0;
  assert.equal(applyLegacy(R.rowInputHTML(input)), true);
  assert.equal(parses.length, 1, "legacy full input has its existing one parse, no cold reader parse");
  assert.equal(assertColdValues(caches), 2);
  parses.length = 0;
  const fold = R.foldSource(group, "arch");
  assert.equal(parses.length, 1, "first fold demand parses once");
  assert.equal(fold.querySelectorAll(".rs").length, 120);
  assert.equal(fold.querySelector("template"), null);
  assert.equal(R.foldSource(group, "arch"), fold);
  assert.equal(parses.length, 1, "repeat fold demand retains identity without parsing");
  const cold71 = fold.querySelector('[data-rid="cold71"]');
  R.restoreSources(cold71, "shp-source");
  const source = cold71.querySelector("template");
  assert.equal(source.innerHTML, "newest");
  assert.equal(parses.length, 2, "hover demand parses just that row source");
  R.restoreSources(cold71, "shp-source");
  assert.equal(cold71.querySelector("template"), source);
  assert.equal(parses.length, 2);
  assert.equal(assertColdValues(caches), 120, "only remaining cold hover sources are retained as data");
});

test("cold and materialized fold slots reorder without materializing the cold destination", () => {
  const { doc, parses, caches, R } = world();
  const raw = '<div class="rws"><div class="wsbody"><div class="rsessions">' + row("a") +
    '<div class="rended" data-k="del"><div class="rsessions">' + row("b") + row("c") + '</div></div></div></div></div>';
  const input = R.rowInputFull(raw, doc), root = parse(doc, raw);
  R.hoverUpdates(root);
  assert.equal(R.mergeRows(root, input, input), false);
  const next = patch(R, doc, input, ["b", "c", "a"]);
  parses.length = 0;
  assert.equal(R.mergeRows(root, input, next), true);
  assert.equal(parses.length, 1, "only the cold row moving into a visible slot is demanded");
  assert.equal(root.querySelector(".rs").getAttribute("data-rid"), "b");
  assert.equal(root.querySelector(".rended"), null);
  assertColdValues(caches);
  const fold = R.foldSource(root.querySelector(".wsbody"), "del");
  assert.deepEqual(Array.from(fold.querySelectorAll(".rs"), n => n.getAttribute("data-rid")), ["c", "a"]);
});


test("full snapshots release unused cold scratch after a successful keyed merge", () => {
  const { doc, caches, R } = world();
  const raw = '<div class="rws"><div class="wsbody"><div class="rsessions">' + row("a") +
    '<div class="rended" data-k="arch"><div class="rsessions">' + row("b") + '</div></div>' +
    '<div class="rended" data-k="del"><div class="rsessions">' + row("c") + '</div></div></div></div></div>';
  const base = R.rowInputFull(raw, doc), root = parse(doc, raw);
  R.hoverUpdates(root);
  const next = R.rowInputFull(raw.replace(">hover<", ">current<"), doc);
  assert.equal(R.mergeRows(root, base, next), false);
  assert.equal(next.parsed, null);
  for (const r of Object.values(next.rows)) assert.equal(r.node, null);
  assertColdValues(caches);
  const group = root.querySelector(".wsbody");
  assert.equal(R.foldSource(group, "missing"), null);
  assert.equal(root.querySelector(".rended"), null, "an absent kind must not demand other folds");
  assert.ok(R.foldSource(group, "arch"));
  assert.equal(root.querySelectorAll(".rended").length, 1, "trash remains cold when archive is demanded");
  assert.ok(R.foldSource(group, "del"));
  assertColdValues(caches);
});


test("moving a changed cold row into view consumes its existing parsed node", () => {
  const { doc, parses, R } = world();
  const raw = '<div class="rws"><div class="wsbody"><div class="rsessions">' + row("a") +
    '<div class="rended" data-k="del"><div class="rsessions">' + row("b") + '</div></div></div></div></div>';
  const input = R.rowInputFull(raw, doc), root = parse(doc, raw);
  R.hoverUpdates(root);
  assert.equal(R.mergeRows(root, input, input), false);
  const next = patch(R, doc, input, ["b", "a"], [["b", row("b", "", "", "New B")]]);
  const cached = next.rows.b.node;
  parses.length = 0;
  assert.equal(R.mergeRows(root, input, next), true);
  assert.equal(root.querySelector(".rs"), cached);
  assert.equal(next.rows.b.node, null);
  assert.equal(parses.length, 0, "a new visible destination reuses the delta parse");
});

test("cold foldedLabels follow mergeRows changes without reviving history DOM", () => {
  const { doc, parses, caches, R } = world();
  const raw = '<div class="rws"><div class="wsbody"><div class="rwt"><div class="rsessions">' + row("a") +
    '<div class="rended" data-k="arch"><div class="rsessions">' +
    row("coldA", "", "", "Folder/Arch A", "archived") + '</div></div>' +
    '<div class="rended" data-k="del"><div class="rsessions">' +
    row("coldD", "", "", "Folder/Del D", "ended") + '</div></div>' +
    '</div></div></div></div>';
  const input = R.rowInputFull(raw, doc);
  const root = parse(doc, raw), box = root.querySelector(".rsessions");
  R.hoverUpdates(root);
  assert.equal(root.querySelector(".rended"), null, "both history folds are cold");
  assert.equal(root.querySelector('[data-rid="coldA"]'), null);
  assert.equal(root.querySelector('[data-rid="coldD"]'), null);
  assert.deepEqual(Array.from(R.foldedLabels(box)), ["Folder/Arch A", "Folder/Del D"]);
  assert.equal(root.querySelector(".rended"), null, "reading cold labels creates no nodes");
  assertColdValues(caches);

  const before = root.querySelectorAll("*").length;
  const next = patch(R, doc, input, input.order, [
    ["coldA", row("coldA", "", "", "Folder/Arch A2", "archived")],
    ["coldD", row("coldD", "", "", "Folder/Del D2", "ended")],
    ["a", row("a").replace(">hover<", ">active<")],
  ]);
  parses.length = 0;
  let creates = 0;
  const create = doc.createElement;
  doc.createElement = tag => { creates++; return create(tag); };
  assert.equal(R.mergeRows(root, input, next), true, "changed cold labels are visible work for marks");
  doc.createElement = create;
  assert.equal(creates, 0, "cold label merge creates no history elements");
  assert.equal(parses.length, 0, "cold label merge parses no history markup");
  assert.equal(root.querySelectorAll("*").length, before);
  assert.equal(root.querySelector(".rended"), null, "merge never revives history folds");
  assert.equal(root.querySelector('[data-rid="coldA"]'), null);
  assert.equal(root.querySelector('[data-rid="coldD"]'), null);
  assert.deepEqual(Array.from(R.foldedLabels(box)), ["Folder/Arch A2", "Folder/Del D2"]);
  assert.equal(root.querySelector(".rended"), null, "updated cold labels stay cold");
  assertColdValues(caches);

  const hover = patch(R, doc, next, next.order, [
    ["coldA", row("coldA", "", "", "Folder/Arch A2", "archived").replace(">hover<", ">arch hover<")],
  ]);
  parses.length = 0;
  assert.equal(R.mergeRows(root, next, hover), false, "hover-only cold source changes keep the rail in place");
  assert.equal(parses.length, 0);
  assert.equal(root.querySelector(".rended"), null);
  assert.equal(root.querySelector('[data-rid="coldA"]'), null);
  assert.deepEqual(Array.from(R.foldedLabels(box)), ["Folder/Arch A2", "Folder/Del D2"]);
  assert.equal(root.querySelector(".rended"), null, "foldedLabels never materializes hover-only updates");
  assertColdValues(caches);
});
