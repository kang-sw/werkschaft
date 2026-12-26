// Drive the production framework through repeated warm mounts over one DOM.
boot({}, function () { return [topic("A", 10)]; }, { wide: true, split: true });
var W = page.W, store = page.store, toolbar = W.toolbar(), gallery = W.gallery();
var disposed = 0, removed = 0, oldDone = null, shapes = [], places = 0;
W.register("resource", {
  open: function (c) { c.title({ name: c.data.name }); },
  dispose: function () { disposed++; },
  close: function () { removed++; }
});
function mount(key) {
  W.mount(page.board, {
    host: page.dbody, key: key,
    load: function (k) { return store[k] || null; },
    save: function (k, v) { if (v === null) delete store[k]; else store[k] = v; },
    mode: function () { return { width: page.width, tabs: page.tabs }; }, split: page.split,
    layout: function (s) {
      shapes.push(s.narrow ? "narrow" : "col");
      page.doc.documentElement.setAttribute("data-gal", s.column ? "col" : "narrow");
      if (s.column) page.doc.documentElement.setAttribute("data-pincol", "");
      else page.doc.documentElement.removeAttribute("data-pincol");
    },
    placeNarrow: function () { places++; },
    closed: function (from, done) { oldDone = done; }
  });
}
function countListeners() {
  return [page.doc, page.win, page.board, gallery].map(function (n) {
    return Object.keys(n.listeners).reduce(function (sum, k) { return sum + n.listeners[k].length; }, 0);
  });
}
W.unmount(); page.board.innerHTML = ""; mount("A");
var a = W.open("resource", { name: "A" }); a.pin(true);
var aRecord = store.A, aPage = a.el.parentNode.parentNode;
var baseline = countListeners();
var splitEdge = page.split.querySelector(".dcv-edge"), released = [];
function pointer(x) { return { button: 0, clientX: x, pointerId: 7, preventDefault: function () {} }; }
splitEdge.setPointerCapture = function () {};
splitEdge.releasePointerCapture = function (id) { released.push(id); };
page.gridCols = "840px 1036px";
function blurs() { return (page.win.listeners.blur || []).length; }
var idleBlurs = blurs(), idleStore = JSON.stringify(store);
splitEdge.fire("pointerdown", pointer(1000));
splitEdge.fire("pointermove", pointer(1100));
check("splitter is held before swap", splitEdge.classList.contains("drag"), true);
check("a held splitter adds one window blur listener", blurs(), idleBlurs + 1);
var root = page.doc.documentElement;
var slot = [gallery.hidden, root.getAttribute("data-gal"), root.hasAttribute("data-pincol"), root.style.getPropertyValue("--bgal-eff-w")];
W.unmount();
check("unmount holds the visible outer slot and width", [gallery.hidden, root.getAttribute("data-gal"), root.hasAttribute("data-pincol"), root.style.getPropertyValue("--bgal-eff-w")], slot);
check("retained shell conceals chrome and is inert", [gallery.hasAttribute("data-session-hold"), gallery.inert], [true, true]);
W.unmount();
check("repeated unmount keeps the hold", gallery.hasAttribute("data-session-hold"), true);
check("unmount cancels capture and active splitter", [released, splitEdge.classList.contains("drag")], [[7], false]);
check("a swap while an edge is held leaves no window blur listener", blurs(), idleBlurs);
check("a swap while an edge is held saves nothing", JSON.stringify(store), idleStore);
splitEdge.fire("pointerdown", pointer(1000));
check("unbound splitter cannot start", splitEdge.classList.contains("drag"), false);
check("unmount preserves exact old record", store.A, aRecord);
check("disposes without destructive close", [disposed, removed, W.list().length, W.bound()], [1, 0, 0, false]);
check("old card and user page are detached", [a.el.parentNode, aPage.parentNode], [null, null]);
check("infrastructure is retained", [W.toolbar() === toolbar, W.gallery() === gallery], [true, true]);
a.save(); a.pin(true); a.bump(); a.close();
check("late old card actions cannot save", store.A, aRecord);
page.board.innerHTML = ""; mount("B");
check("empty B restores no cards", W.list().length, 0);
check("empty B releases hold and keeps always-open column", [gallery.hasAttribute("data-session-hold"), gallery.inert, gallery.hidden, root.getAttribute("data-gal"), root.hasAttribute("data-pincol")], [false, false, false, "col", true]);
var emptyB = store.B;
splitEdge.fire("pointermove", pointer(1100)); splitEdge.fire("pointerup", pointer(1100));
check("old splitter cannot change B width or storage", [page.doc.documentElement.style.getPropertyValue("--convow"), store.B], ["", emptyB]);
var b = W.open("resource", { name: "B" }); b.pin(true); b.h = 444; b.save();
var bRecord = store.B;
check("B writes leave A untouched", store.A, aRecord);
for (var key of ["A", "B", "A"]) {
  W.unmount(); page.board.innerHTML = ""; mount(key);
  check("restores " + key + " only", W.list().map(function (c) { return [c.data.name, !!c.pinned, c.h]; }), [[key, true, key === "B" ? 444 : 0]]);
  check("same listener counts after " + key, countListeners(), baseline);
  check("persistent toolbar/gallery after " + key, [W.toolbar() === toolbar, W.gallery() === gallery], [true, true]);
}
check("both exact records survive round trips", [store.A, store.B], [aRecord, bRecord]);
// Viewport/mode changes reconcile on mount, including a tabs layout at wide width.
for (var mode of [{ width: 1000, tabs: false }, { width: 2560, tabs: true }, { width: 2560, tabs: false }]) {
  W.unmount(); page.width = mode.width; page.tabs = mode.tabs;
  page.win.listeners.resize.forEach(function (f) { f(); });
  check("unbound resize keeps old layout", gallery.hasAttribute("data-session-hold"), true);
  page.board.innerHTML = ""; mount("A");
  check("incoming mode reconciles and releases", [root.getAttribute("data-gal"), root.hasAttribute("data-pincol"), gallery.hidden, gallery.inert, gallery.hasAttribute("data-session-hold")], [mode.width < 1600 || mode.tabs ? "narrow" : "col", mode.width >= 1600 && !mode.tabs, false, false, false]);
}
W.unmount(); W.releaseSessionHold(); W.releaseSessionHold();
check("fallback release is idempotent without remounting or saving", [gallery.hasAttribute("data-session-hold"), gallery.inert, W.bound(), store.A, store.B], [false, false, false, aRecord, bRecord]);
// An old closed-topic read must never adopt into a new session's topic map.
W.unmount(); page.board.innerHTML = "";
store.C = JSON.stringify({ cards: [], topics: [{ n: "late", p: 1 }], gallery: { pages: [] } });
var more = new El("button", page.doc); more.className = "closed-more"; more.setAttribute("data-closed-next", "1"); page.board.appendChild(more);
mount("C");
var stale = oldDone;
check("old session has a pending closed read", typeof stale, "function");
W.unmount(); page.board.innerHTML = ""; mount("B");
if (stale) { var box = new El("div", page.doc); box.appendChild(topic("late", 0)); stale(box); }
check("late old closed read cannot save B", store.B, bRecord);
check("late old closed read cannot adopt topics", W.docked().map(function (n) { return n.getAttribute("data-kind"); }), ["resource"]);
// An explorer left open while swapping must not retain its width control.
var owner = { shown: function () {}, hidden: function () {} };
boot({}, function () { owner.el = mk("section.fpane"); return []; }, { toolbar: { files: owner } });
page.doc.body.appendChild(owner.el);
var filesButton = page.W.toolbar().querySelector(".board-files");
filesButton.fire("click", {});
check("open Files has exactly one width control", page.W.toolbar().querySelectorAll(".sheet-width").length, 1);
page.W.unmount();
check("unmount removes Files width control and sheet state", [page.W.toolbar().querySelectorAll(".sheet-width").length, owner.el.hasAttribute("data-max"), owner.el.hasAttribute("data-has-sheet-width")], [0, false, false]);
page.W.mount(page.board, { key: "B", host: page.dbody, toolbar: { files: owner }, load: function () { return null; }, save: function () {}, mode: function () { return { width: 1000, tabs: false }; } });
filesButton.fire("click", {});
check("reopening Files has one fresh width control", page.W.toolbar().querySelectorAll(".sheet-width").length, 1);
page.W.unmount();
check("repeated Files teardown leaves no width control", page.W.toolbar().querySelectorAll(".sheet-width").length, 0);
// The layout cache outlives a swap: a same-shape remount skips layout() and its
// gallery paint, but still asks the page to place the narrow gallery. A shape
// that changed between the sessions is handed over, with one paint more.
boot({}, function () { return []; }, {});
W = page.W; store = page.store;
check("first mount is narrow with no pages", [page.states.map(function (s) { return !!s.narrow; }), W.docked().length], [[true], 0]);
var plusDot = W.gallery().querySelector(".gal-dot.empty"), setDot = plusDot.setAttribute, paints = 0;
plusDot.setAttribute = function (k, v) { if (k === "data-pos") paints++; return setDot.call(this, k, v); };
function remount(width) {
  W.unmount(); page.board.innerHTML = ""; page.width = width; shapes = []; places = paints = 0; mount("narrow-remount");
  return { shapes: shapes, placed: places > 0, paints: paints };
}
var same = remount(page.width), wide = remount(2560), sameWide = remount(2560), narrow = remount(1000);
check("same-shape narrow remount places without layout", [same.shapes, same.placed], [[], true]);
check("narrow to wide between sessions hands over the column only", [wide.shapes, wide.placed], [["col"], false]);
check("same-shape wide remount neither lays out nor places", [sameWide.shapes, sameWide.placed], [[], false]);
check("wide to narrow between sessions hands over and places", [narrow.shapes, narrow.placed], [["narrow"], true]);
check("only a changed shape adds a gallery paint", [wide.paints - same.paints, narrow.paints - sameWide.paints], [1, 1]);
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }

// The global preference crosses session/worktree keys, including empty records.
boot({}, function () { return []; }, { wide: true, split: true });
W = page.W; store = page.store;
function width() { return page.doc.documentElement.style.getPropertyValue("--convow"); }
W.unmount(); mount("width-source"); page.gridCols = "840px 1036px";
var widthEdge = page.split.querySelector(".dcv-edge");
widthEdge.fire("pointerdown", pointer(1000)); widthEdge.fire("pointermove", pointer(1100)); widthEdge.fire("pointerup", pointer(1100));
check("drag saves globally", store["ws.dashboard.convow"], "940");
W.unmount(); mount("other-worktree/no-record");
check("empty destination keeps global width", width(), "940px");
W.unmount(); store.legacy = JSON.stringify({ cw: 600 }); mount("legacy");
check("global overrides legacy", width(), "940px");
page.split.querySelector(".dcv-edge").fire("dblclick", {});
check("reset stores zero", store["ws.dashboard.convow"], "0");
W.unmount(); store.legacy = JSON.stringify({ cw: 600 }); mount("legacy");
check("reset suppresses legacy", width(), "");
for (var invalid of [null, "invalid", "-4", "Infinity", ""]) {
  W.unmount();
  if (invalid === null) delete store["ws.dashboard.convow"]; else store["ws.dashboard.convow"] = invalid;
  store.legacy = JSON.stringify({ cw: 600 }); mount("legacy");
  check("legacy fallback: " + invalid, width(), "600px");
}
store["ws.dashboard.convow"] = "940";
boot(store, function () { return []; }, { split: true });
check("fresh page restores global", width(), "940px");
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
