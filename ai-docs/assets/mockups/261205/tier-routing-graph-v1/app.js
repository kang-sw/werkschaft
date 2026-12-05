// Tier routing graph — Option A (name-first pure visual encoding) mockup.
// Structure follows dashboard-settings-tiers-graph.js: depth columns (deepest
// on the left), the depth-0 terminal palette on the right, an SVG wire layer
// under a pointer-transparent grid, and hover focus patched by class toggles.
(function () {
  "use strict";

  const D = window.TierMockData;
  const SVG = "http://www.w3.org/2000/svg";
  const KIND = { group: "기본 그룹", user: "사용자 그룹", role: "역할" };

  const S = {
    mode: "a",            // a | before | chip
    scenario: "standard",
    nodes: [],
    hover: null,          // {type: node|term|edge|dest, id}
    pinDest: null,        // legend / terminal click filter
    selected: null,       // node name with the inspector open
    dirty: false,
    seq: 1,
    L: null,
  };

  const card = document.getElementById("card");
  const panel = document.getElementById("panel");
  const tip = document.getElementById("tip");
  const insp = document.getElementById("insp");
  const meter = document.getElementById("mk-trunc");

  // ---------- helpers ----------
  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }
  function svgEl(tag) { return document.createElementNS(SVG, tag); }
  function clone(x) { return JSON.parse(JSON.stringify(x)); }
  const isA = () => S.mode !== "before";
  const isNodeId = (id) => typeof id === "string" && id.indexOf("n:") === 0;
  const nodeBy = (name) => S.nodes.find((n) => n.name === name);
  const nodeById = (id) => (isNodeId(id) ? nodeBy(id.slice(2)) : null);
  const termBy = (id) => D.terminals.find((t) => t.id === id);
  const destMeta = (key) => D.dests.find((d) => d.key === key);
  const sel = (id) => '.graph [data-id="' + CSS.escape(id) + '"]';

  function edgesOf(n) {
    const out = [{ sel: "*", to: n.to, pin: n.pin || "" }];
    (n.exc || []).forEach((e) => out.push({ sel: e.size, to: e.to, pin: e.pin || "" }));
    return out;
  }
  const edgeKey = (n, e) => n.name + ">" + e.to + ">" + e.sel;
  function allEdges() {
    const out = [];
    S.nodes.forEach((n) => edgesOf(n).forEach((e) => out.push({ from: "n:" + n.name, to: e.to, sel: e.sel, key: edgeKey(n, e) })));
    return out;
  }

  // Default-pointer chain from an id to its terminal.
  function chain(id) {
    const path = [], seen = new Set();
    let cur = id, pin = "";
    while (isNodeId(cur)) {
      if (seen.has(cur)) return { path: path, term: null, pin: "" };
      seen.add(cur);
      path.push(cur);
      const n = nodeById(cur);
      if (!n) return { path: path, term: null, pin: "" };
      pin = n.pin || "";
      cur = n.to;
    }
    return { path: path, term: cur, pin: isNodeId(id) ? pin : "" };
  }
  function destOf(id) {
    const c = chain(id), t = c.term && termBy(c.term);
    return t ? t.dest : "caller";
  }
  function isDynamic(id) {
    const c = chain(id), t = c.term && termBy(c.term);
    return !!t && (t.type === "caller" || t.type === "dyn");
  }
  function inbound(id) {
    const from = new Set();
    allEdges().forEach((e) => { if (e.to === id) from.add(e.from); });
    return Array.from(from);
  }
  function termText(tid, pin) {
    const t = termBy(tid);
    if (!t) return tid;
    if (t.type === "caller") return "호출자 (" + t.harness + ")";
    if (t.type === "dyn") return t.code + " (" + t.harness + ")";
    if (t.type === "harness") return t.harness + "." + (pin || "*");
    return "번들 " + t.title + (pin ? ":" + pin : "");
  }
  function targetText(id, pin) {
    if (isNodeId(id)) return id.slice(2);
    return termText(id, pin);
  }
  function resolvedText(id) {
    const c = chain(id);
    return c.term ? termText(c.term, c.pin) : "순환 참조";
  }
  function displayName(n) { return n.label || n.name; }

  // ---------- layout (depth = 1 + deepest edge target) ----------
  function layout() {
    const depth = {}, stack = new Set();
    function dep(id) {
      if (!isNodeId(id)) return 0;
      if (depth[id] != null) return depth[id];
      if (stack.has(id)) return 0;
      stack.add(id);
      const n = nodeById(id);
      let d = 1;
      if (n) edgesOf(n).forEach((e) => { d = Math.max(d, 1 + dep(e.to)); });
      stack.delete(id);
      depth[id] = d;
      return d;
    }
    S.nodes.forEach((n) => dep("n:" + n.name));
    let max = 1;
    S.nodes.forEach((n) => { max = Math.max(max, depth["n:" + n.name]); });
    const pos = {};
    D.terminals.forEach((t, i) => { pos[t.id] = i; });
    const rank = { group: 0, user: 1, role: 2 };
    const cols = {};
    for (let d = 1; d <= max; d++) {
      const list = S.nodes.map((n, i) => ({ n: n, i: i })).filter((x) => depth["n:" + x.n.name] === d);
      list.sort((a, b) => ((pos[a.n.to] ?? 999) - (pos[b.n.to] ?? 999)) || (rank[a.n.kind] - rank[b.n.kind]) || (a.i - b.i));
      cols[d] = list.map((x) => x.n);
      cols[d].forEach((n, i) => { pos["n:" + n.name] = i; });
    }
    return { max: max, cols: cols, depth: depth };
  }

  // ---------- render: card ----------
  function render() {
    S.L = layout();
    card.className = "tr-card m-" + S.mode + (isA() ? " va" : "");
    card.replaceChildren(head(), graph(S.L), foot());
    observe();
    schedule();
  }

  function head() {
    const h = el("div", "tr-head");
    const line = el("div", "title-line");
    const badge = el("span", "scope-badge");
    badge.append(el("i"), el("span", "", "전역"));
    const status = el("span", "status", S.dirty ? "변경됨 · 저장 안 됨" : "");
    const reset = el("button", "btn ghost", "↺ 초기화");
    reset.type = "button";
    reset.dataset.act = "reset";
    reset.title = "시나리오 초기 상태로 되돌리기";
    line.append(el("b", "title", "티어 라우팅"), el("code", "mono dim key", "agent.tier_routing"), badge, el("span", "sp"), status, reset);
    h.append(line);

    const bar = el("div", "bar");
    if (isA()) {
      bar.append(el("span", "blbl", "최종 목적지"));
      const lg = el("div", "dlegend");
      const counts = {};
      S.nodes.forEach((n) => { const d = destOf("n:" + n.name); counts[d] = (counts[d] || 0) + 1; });
      D.dests.forEach((d) => {
        const b = el("button", "dlg d-" + d.key + (d.dynamic ? " dash" : ""));
        b.type = "button";
        b.dataset.dest = d.key;
        b.setAttribute("aria-pressed", String(S.pinDest === d.key));
        b.title = d.desc + " — 마우스를 올려 미리보기, 클릭해 고정";
        b.append(el("i"), el("span", "", d.label), el("span", "n", String(counts[d.key] || 0)));
        lg.append(b);
      });
      const key = el("span", "kindkey");
      const kg = el("span", "kk g"); kg.append(el("i"), el("span", "", "기본 그룹"));
      const ku = el("span", "kk u"); ku.append(el("i"), el("i"), el("span", "", "사용자 그룹"));
      const kr = el("span", "kk r"); kr.append(el("i"), el("span", "", "역할"));
      key.append(kg, ku, kr);
      bar.append(lg, key);
    } else {
      bar.append(el("span", "blbl", "범례"));
      const lg = el("div", "legend");
      [["default", "기본 포인터"], ["user", "내 포인터"], ["exc", "크기 예외"], ["bundle", "번들"], ["fall", "호출자로 넘김"]].forEach((p) => {
        const s = el("span", "lg " + p[0]);
        s.append(el("i"), el("span", "", p[1]));
        lg.append(s);
      });
      bar.append(lg);
    }
    h.append(bar);
    return h;
  }

  function graph(L) {
    const scroller = el("div", "gscroll"), frame = el("div", "frame"), grid = el("div", "graph");
    if (isA()) {
      // Option A budget: every depth column gets >= 232px so names stay whole.
      grid.style.gridTemplateColumns = "repeat(" + L.max + ", minmax(232px, 1fr)) minmax(200px, 1.1fr)";
      grid.style.minWidth = (L.max * 232 + 200 + L.max * 34 + 28) + "px";
    } else {
      // The live formula from dashboard-settings-tiers-graph.js.
      grid.style.gridTemplateColumns = (L.max > 1 ? "minmax(0, 1fr) " : "") + "repeat(" + (L.max > 1 ? L.max - 1 : 1) + ", minmax(0, 1.08fr)) minmax(196px, 1.18fr)";
      grid.style.minWidth = (L.max * 195 + 230) + "px";
    }
    const svg = svgEl("svg");
    svg.setAttribute("class", "wires");
    svg.setAttribute("aria-hidden", "true");
    for (let d = L.max; d >= 0; d--) {
      const col = el("div", "col" + (d === 0 ? " pal" : ""));
      col.dataset.depth = String(d);
      const hd = el("div", "colhd");
      if (d === 0) hd.append(el("b", "", "깊이 0 · 종단"), el("span", "", String(D.terminals.length)));
      else hd.append(el("b", "", "깊이 " + d), el("span", "", String(L.cols[d].length)));
      col.append(hd);
      if (d === 0) palette(col);
      else {
        let prev = null;
        L.cols[d].forEach((n) => {
          const c = nodeCard(n);
          if (prev !== null && n.to !== prev) c.classList.add("gap-top");
          prev = n.to;
          col.append(c);
        });
      }
      if (d === 1) {
        const add = el("button", "btn ghost tr-add-group", "+ 사용자 그룹 추가");
        add.type = "button";
        add.dataset.act = "add-group";
        col.append(add);
      }
      grid.append(col);
    }
    frame.append(svg, grid);
    scroller.append(frame);
    scroller.addEventListener("scroll", onScroll, { passive: true });
    return scroller;
  }

  function foot() {
    const f = el("div", "foot");
    const text = isA()
      ? "인라인 텍스트 배지를 없애고 종류는 왼쪽 강조(막대 · 점선 막대◇ · 점), 목적지는 선 색으로 표현합니다. 노드에 마우스를 올리면 전체 경로와 상세가, 클릭하면 대상 편집기가 열립니다."
      : "현재 UI 재현 — 195px 열 예산에 그룹 · 사용자 그룹 · → 호출자 · @LEAD · AGY 배지가 이름과 같은 줄을 다툽니다.";
    f.append(el("p", "hint", text));
    return f;
  }

  // ---------- node cards ----------
  function nodeCard(n) {
    const id = "n:" + n.name, dest = destOf(id), kids = inbound(id);
    const c = el("div", "node kind-" + n.kind + " d-" + dest + (S.selected === n.name ? " sel" : ""));
    c.dataset.id = id;
    c.tabIndex = 0;
    c.setAttribute("role", "button");
    c.setAttribute("aria-label", displayName(n) + ", " + KIND[n.kind] + ", " + n.name + " → " + resolvedText(id));
    const exc = n.exc || [];
    if (isA()) {
      c.append(el("span", "dot"), el("b", "nm", displayName(n)));
      exc.forEach((e) => {
        const p = el("span", "pin d-" + (isNodeId(e.to) ? destOf(e.to) : termBy(e.to).dest));
        p.setAttribute("aria-hidden", "true");
        c.append(p);
      });
      if (S.mode === "chip") c.append(el("span", "dchip", destMeta(dest).chip));
      if (n.kind === "role") c.append(el("span", "szl", n.size));
      else if (kids.length) c.append(el("span", "cnt", String(kids.length)));
    } else {
      // Faithful reproduction of the live card (nodeCard in the real module).
      c.title = n.name;
      c.append(el("span", "dot"), el("b", "nm", displayName(n)));
      if (n.kind === "role") c.append(el("span", "sz", n.size));
      else c.append(el("span", "tag" + (n.kind === "user" ? " mine" : ""), KIND[n.kind] === "기본 그룹" ? "그룹" : "사용자 그룹"));
      if (n.kind !== "role" && n.to === "caller") c.append(el("span", "tag caller-pill", "→ 호출자"));
      if (exc.length) {
        const ovs = el("span", "ovs");
        exc.forEach((e) => {
          const t = termBy(e.to);
          const to = !t ? e.to.slice(2) : t.type === "harness" ? (e.pin === e.size ? t.harness : t.harness + "." + (e.pin || "*")) : t.type === "bundle" ? t.title : t.short;
          ovs.append(el("span", "ov", e.size + "→" + to));
        });
        c.append(ovs);
      }
      if (n.kind !== "role" && kids.length) c.append(el("span", "cnt", String(kids.length)));
      const tc = chain(id), dyn = tc.term && termBy(tc.term);
      if (dyn && dyn.type === "dyn") c.append(el("span", "tag explicit-" + dyn.kind, dyn.code + " · " + dyn.harness));
    }
    const port = el("span", "port");
    c.append(port);
    return c;
  }

  // ---------- terminal palette ----------
  function palette(col) {
    const use = {};
    allEdges().forEach((e) => { if (!isNodeId(e.to)) { use[e.to] = use[e.to] || { total: 0, pins: {} }; use[e.to].total++; if (e.sel !== "*") use[e.to].pins[e.sel] = 1; } });
    S.nodes.forEach((n) => { if (n.pin && use[n.to]) use[n.to].pins[n.pin] = 1; });
    (S.nodes.flatMap((n) => n.exc || [])).forEach((e) => { if (e.pin && use[e.to]) use[e.to].pins[e.pin] = 1; });
    let bundleHead = false;
    D.terminals.forEach((t) => {
      const u = use[t.id] || { total: 0, pins: {} };
      const pinned = S.pinDest === t.dest && isA();
      let term;
      if (t.type === "caller") {
        term = el("div", "term caller d-" + t.dest);
        const th = el("div", "th");
        th.append(el("b", "tn", t.title), el("span", "tcnt", String(u.total)));
        term.append(th);
      } else if (t.type === "dyn") {
        term = el("div", "term explicit-" + t.kind + " d-" + t.dest);
        const th = el("div", "th");
        th.append(el("i", "inport"), el("b", "tn", t.title), el("code", "", t.code), el("span", "tcnt", String(u.total)));
        term.append(th, el("span", "tsub", t.sub));
      } else if (t.type === "harness") {
        term = el("div", "term harness d-" + t.dest + (u.total ? " used" : " unused"));
        const th = el("div", "th");
        th.append(el("i", "inport"), el("b", "tn", t.title), el("span", "star" + (u.total > Object.keys(u.pins).length ? " used" : ""), "*"), el("span", "tcnt", u.total ? String(u.total) : ""));
        const chips = el("div", "tchips");
        D.sizes.forEach((s) => chips.append(el("span", "tchip" + (u.pins[s] ? " used" : ""), s)));
        th.append(chips);
        term.append(th);
      } else {
        if (!bundleHead) { col.append(el("div", "sublbl", "번들")); bundleHead = true; }
        term = el("div", "term bundle d-" + t.dest);
        term.append(el("i", "inport"), el("b", "tn", t.title));
        if (t.slots) {
          const chips = el("div", "tchips");
          D.sizes.forEach((s) => { const ch = el("span", "tchip used", s); ch.title = t.title + ":" + s + " → " + t.slots[s]; chips.append(ch); });
          term.append(chips);
        } else term.append(el("span", "tsub", t.sub));
        term.append(el("span", "tcnt", String(u.total)));
      }
      if (pinned) term.classList.add("pinned");
      term.dataset.id = t.id;
      term.tabIndex = 0;
      term.title = isA() ? destMeta(t.dest).desc + " — 클릭해 이 목적지로 가는 경로 고정" : t.title;
      col.append(term);
    });
  }

  // ---------- wires ----------
  function drawWires() {
    const grid = card.querySelector(".graph");
    if (!grid || !grid.isConnected) return;
    const svg = card.querySelector(".wires");
    svg.setAttribute("width", "0");
    svg.setAttribute("height", "0");
    const box = grid.getBoundingClientRect();
    svg.setAttribute("width", String(Math.ceil(box.width)));
    svg.setAttribute("height", String(Math.ceil(box.height)));
    svg.replaceChildren();
    const at = {};
    grid.querySelectorAll("[data-id]").forEach((n) => {
      const hd = n.querySelector(".th"), r = n.getBoundingClientRect(), hr = hd ? hd.getBoundingClientRect() : r;
      at[n.dataset.id] = { left: r.left, right: r.right, y: hr.top + hr.height / 2 };
    });
    const gHit = svgEl("g"), gWire = svgEl("g"), gLbl = svgEl("g");
    gWire.setAttribute("class", "gw");
    S.nodes.forEach((n) => {
      const from = at["n:" + n.name];
      if (!from) return;
      edgesOf(n).forEach((e) => {
        const to = at[e.to];
        if (!to) return;
        const x1 = from.right - box.left, y1 = from.y - box.top, x2 = to.left - box.left, y2 = to.y - box.top;
        const dx = Math.max(24, (x2 - x1) / 2);
        const d = "M" + x1 + "," + y1 + " C" + (x1 + dx) + "," + y1 + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2;
        const key = edgeKey(n, e);
        const path = svgEl("path");
        path.setAttribute("d", d);
        path.setAttribute("class", "wire " + wireClass(n, e));
        path.dataset.key = key;
        gWire.append(path);
        const hit = svgEl("path");
        hit.setAttribute("d", d);
        hit.setAttribute("class", "whit");
        hit.dataset.key = key;
        gHit.append(hit);
        if (e.sel !== "*") {
          const lbl = svgEl("text");
          lbl.setAttribute("x", String((x1 + x2) / 2));
          lbl.setAttribute("y", String((y1 + y2) / 2 - 4));
          lbl.setAttribute("text-anchor", "middle");
          lbl.setAttribute("class", "wlabel" + (isA() ? " d-" + destOf(e.to) : ""));
          lbl.textContent = e.sel + (!isA() && (e.to === "@lead" || e.to === "@caller") ? " → " + e.to : "");
          lbl.dataset.key = key;
          gLbl.append(lbl);
        }
      });
    });
    svg.append(gHit, gWire, gLbl);
    updateMeter();
  }
  function wireClass(n, e) {
    if (isA()) return "d-" + destOf(e.to) + (e.sel !== "*" ? " exc" : isDynamic(e.to) ? " dash" : "");
    if (e.sel !== "*") return "exc";
    if (e.to === "caller") return "fall";
    if (e.to === "@lead") return "explicit-lead";
    if (e.to === "@caller") return "explicit-caller";
    if (e.to.indexOf("b:") === 0) return "bundle";
    if (n.kind === "user") return "user";
    return "default";
  }
  function updateMeter() {
    const names = card.querySelectorAll(".graph .node .nm");
    let cut = 0;
    names.forEach((nm) => { if (nm.scrollWidth > nm.clientWidth + 0.5) cut++; });
    meter.textContent = "잘린 이름 " + cut + " / " + names.length;
    meter.classList.toggle("bad", cut > 0);
  }

  // ---------- focus / highlight ----------
  function currentFocus() {
    if (S.hover) return S.hover;
    if (S.pinDest && isA()) return { type: "dest", id: S.pinDest };
    if (S.selected) return { type: "node", id: "n:" + S.selected };
    return null;
  }
  function litFor(f) {
    const ids = new Set(), keys = new Set(), E = allEdges();
    function walk(start, dir) {
      const q = [start], seen = new Set([start]);
      while (q.length) {
        const x = q.shift();
        E.forEach((e) => {
          if ((dir === "up" ? e.to : e.from) !== x) return;
          const nx = dir === "up" ? e.from : e.to;
          keys.add(e.key);
          ids.add(nx);
          if (!seen.has(nx)) { seen.add(nx); q.push(nx); }
        });
      }
    }
    if (f.type === "node" || f.type === "term") {
      ids.add(f.id);
      walk(f.id, "up");
      if (f.type === "node") walk(f.id, "down");
    } else if (f.type === "edge") {
      const e = E.find((x) => x.key === f.id);
      if (e) { ids.add(e.from); ids.add(e.to); keys.add(e.key); walk(e.from, "up"); walk(e.to, "down"); }
    } else if (f.type === "dest") {
      D.terminals.filter((t) => t.dest === f.id).forEach((t) => { ids.add(t.id); walk(t.id, "up"); });
    }
    return { ids: ids, keys: keys };
  }
  function applyFocus() {
    const f = currentFocus(), lit = f ? litFor(f) : null;
    card.classList.toggle("focusing", !!f);
    card.querySelectorAll(".graph [data-id]").forEach((n) => n.classList.toggle("lit", !!lit && lit.ids.has(n.dataset.id)));
    card.querySelectorAll(".wire, .wlabel").forEach((w) => {
      const on = !!lit && lit.keys.has(w.dataset.key);
      w.classList.toggle("lit", on);
      if (on) w.parentNode.appendChild(w); // raise lit wires above dimmed ones
    });
    card.querySelectorAll(".dlg").forEach((b) => {
      b.classList.toggle("on", !!f && f.type === "dest" && f.id === b.dataset.dest);
      b.setAttribute("aria-pressed", String(S.pinDest === b.dataset.dest));
    });
    card.querySelectorAll(".graph .term").forEach((t) => t.classList.toggle("pinned", isA() && S.pinDest === termBy(t.dataset.id).dest));
  }

  function focusFromEl(t) {
    if (!t) return null;
    if (t.classList.contains("dlg")) return isA() ? { type: "dest", id: t.dataset.dest } : null;
    if (t.classList.contains("whit")) return { type: "edge", id: t.dataset.key };
    if (t.dataset.id) return { type: isNodeId(t.dataset.id) ? "node" : "term", id: t.dataset.id };
    return null;
  }
  function setHover(f, anchor) {
    const same = (S.hover && f && S.hover.type === f.type && S.hover.id === f.id) || (!S.hover && !f);
    if (same) return;
    S.hover = f;
    applyFocus();
    if (f && f.type === "node" && anchor) showTip(nodeById(f.id), anchor);
    else hideTip();
  }
  const HOVERABLE = ".graph [data-id], .whit, .dlg";
  card.addEventListener("mouseover", (e) => {
    const t = e.target.closest(HOVERABLE);
    setHover(focusFromEl(t), t);
  });
  card.addEventListener("mouseleave", () => setHover(null));
  card.addEventListener("focusin", (e) => {
    const t = e.target.closest(".graph [data-id], .dlg");
    if (t) setHover(focusFromEl(t), t);
  });
  card.addEventListener("focusout", (e) => {
    if (!e.relatedTarget || !card.contains(e.relatedTarget)) setHover(null);
  });

  // ---------- smart tooltip ----------
  function showTip(n, anchor) {
    if (!n || !isA() || S.selected === n.name) { hideTip(); return; }
    const id = "n:" + n.name, dest = destOf(id), c = chain(id), kids = inbound(id);
    tip.className = "tr-tip d-" + dest;
    tip.replaceChildren();
    const hd = el("div", "tt-hd");
    hd.append(el("span", "sw k-" + n.kind), el("b", "", n.name), el("span", "tt-kind", KIND[n.kind]));
    const route = el("div", "tt-route");
    route.append(document.createTextNode(n.name + " → "), el("em", "", resolvedText(id)));
    const dl = el("dl");
    function row(k, v) { dl.append(el("dt", "", k), el("dd", "", v)); }
    row("최종 목적지", resolvedText(id) + (destMeta(dest).dynamic ? " · 동적" : ""));
    row("직접 대상", targetText(n.to, n.pin));
    if (n.kind === "role") row("요청 크기", n.size);
    else row("하위 노드", kids.length + "개");
    if (n.label) row("표시 이름", n.label);
    (n.exc || []).forEach((e) => row("크기 예외 " + e.size, targetText(e.to, e.pin)));
    tip.append(hd, route, dl);
    if (c.path.length > 1 || c.term) {
      const hops = c.path.map((p) => p.slice(2));
      if (c.term) hops.push(termBy(c.term).short);
      tip.append(el("div", "tt-path", hops.join(" › ")));
    }
    tip.append(el("div", "tt-foot", "클릭하여 대상 변경"));
    tip.hidden = false;
    placeTip(anchor);
    requestAnimationFrame(() => tip.classList.add("on"));
  }
  function placeTip(anchor) {
    // Hang below the node inside its own column: the same-column siblings are
    // the ones dimmed off-route, so the lit children (left) and the lit
    // target/terminal (right) stay visible. Flip above when out of room.
    const r = anchor.getBoundingClientRect(), w = tip.offsetWidth, h = tip.offsetHeight;
    const x = Math.max(8, Math.min(r.left + 14, innerWidth - w - 8));
    let y = r.bottom + 6;
    if (y + h > innerHeight - 8) y = r.top - h - 6;
    y = Math.max(8, Math.min(y, innerHeight - h - 8));
    tip.style.transform = "";
    tip.style.left = Math.round(x) + "px";
    tip.style.top = Math.round(y) + "px";
  }
  function hideTip() { tip.classList.remove("on"); tip.hidden = true; }

  // ---------- inspector ----------
  function openInspector(name) {
    S.selected = name;
    hideTip();
    card.querySelectorAll(".graph .node").forEach((n) => n.classList.toggle("sel", n.dataset.id === "n:" + name));
    renderInspector();
    applyFocus();
  }
  function closeInspector() {
    if (!S.selected) return;
    S.selected = null;
    card.querySelectorAll(".graph .node.sel").forEach((n) => n.classList.remove("sel"));
    renderInspector();
    applyFocus();
  }

  function targetSelect(n, cur, pin, cls) {
    const s = el("select", "sel" + (cls ? " " + cls : ""));
    const self = "n:" + n.name;
    const groups = S.nodes.filter((g) => g.kind !== "role" && g.name !== n.name && chain("n:" + g.name).path.indexOf(self) < 0);
    function opt(parent, value, label) { const o = el("option", "", label); o.value = value; parent.append(o); }
    if (groups.length) {
      const og = document.createElement("optgroup");
      og.label = "그룹";
      groups.forEach((g) => opt(og, "n:" + g.name + "|", g.name + (g.kind === "user" ? "  ◇" : "")));
      s.append(og);
    }
    const dyn = document.createElement("optgroup");
    dyn.label = "종단 · 동적";
    opt(dyn, "caller|", "호출자로 넘김 (" + D.callerHarness + ".*)");
    opt(dyn, "@caller|", "@caller — 호출자 하네스");
    opt(dyn, "@lead|", "@lead — 루트 리드 하네스 (" + D.leadHarness + ")");
    s.append(dyn);
    D.terminals.filter((t) => t.type === "harness").forEach((t) => {
      const og = document.createElement("optgroup");
      og.label = t.harness;
      opt(og, t.id + "|", t.harness + ".*");
      D.sizes.forEach((z) => opt(og, t.id + "|" + z, t.harness + "." + z));
      s.append(og);
    });
    const bg = document.createElement("optgroup");
    bg.label = "번들";
    D.terminals.filter((t) => t.type === "bundle").forEach((t) => opt(bg, t.id + "|", t.title));
    s.append(bg);
    s.value = cur + "|" + (pin || "");
    if (s.selectedIndex < 0) s.value = cur + "|";
    return s;
  }
  function splitTarget(v) { const i = v.lastIndexOf("|"); return { to: v.slice(0, i), pin: v.slice(i + 1) }; }

  function renderInspector() {
    const n = S.selected && nodeBy(S.selected);
    if (!n) { insp.hidden = true; insp.replaceChildren(); return; }
    const id = "n:" + n.name, dest = destOf(id);
    insp.className = "tr-insp d-" + dest;
    insp.replaceChildren();

    // header
    const hd = el("div", "insp-hd");
    hd.append(el("span", "sw k-" + n.kind));
    const err = el("p", "ierr");
    err.hidden = true;
    if (n.kind === "user") {
      const inp = el("input", "inp");
      inp.value = n.name;
      inp.setAttribute("aria-label", "그룹 이름");
      inp.spellcheck = false;
      inp.addEventListener("keydown", (e) => { if (e.key === "Enter") inp.blur(); if (e.key === "Escape") { inp.value = n.name; inp.blur(); } });
      inp.addEventListener("change", () => rename(n, inp.value.trim(), err, inp));
      hd.append(inp);
    } else hd.append(el("b", "iname", displayName(n)));
    hd.append(el("span", "tag" + (n.kind === "user" ? " mine" : ""), KIND[n.kind]));
    const x = el("button", "x", "×");
    x.type = "button";
    x.title = "닫기 (Esc)";
    x.setAttribute("aria-label", "닫기");
    x.addEventListener("click", closeInspector);
    hd.append(x);

    // body
    const body = el("div", "insp-body");
    const f1 = el("div", "field");
    f1.append(el("span", "sect-lbl", "기본 대상 (*)"));
    const s1 = targetSelect(n, n.to, n.pin, "");
    s1.addEventListener("change", () => {
      const t = splitTarget(s1.value);
      n.to = t.to;
      if (t.pin) n.pin = t.pin; else delete n.pin;
      commit(n.name);
    });
    f1.append(s1);
    body.append(f1);

    if (n.kind === "role") {
      const f = el("div", "field");
      f.append(el("span", "sect-lbl", "요청 크기"));
      const s = el("select", "sel");
      D.sizes.forEach((z) => { const o = el("option", "", z); o.value = z; s.append(o); });
      s.value = n.size;
      s.addEventListener("change", () => { n.size = s.value; commit(n.name); });
      f.append(s);
      body.append(f);
    }

    const fx = el("div", "field");
    fx.append(el("span", "sect-lbl", "크기 예외"));
    (n.exc || []).forEach((e, i) => {
      const r = el("div", "erow");
      const sz = el("select", "sel esz");
      D.sizes.forEach((z) => { const o = el("option", "", z); o.value = z; sz.append(o); });
      sz.value = e.size;
      sz.addEventListener("change", () => { e.size = sz.value; commit(n.name); });
      const st = targetSelect(n, e.to, e.pin, "");
      st.addEventListener("change", () => { const t = splitTarget(st.value); e.to = t.to; if (t.pin) e.pin = t.pin; else delete e.pin; commit(n.name); });
      const rm = el("button", "x", "×");
      rm.type = "button";
      rm.title = "예외 제거";
      rm.setAttribute("aria-label", e.size + " 예외 제거");
      rm.addEventListener("click", () => { n.exc.splice(i, 1); if (!n.exc.length) delete n.exc; commit(n.name); });
      r.append(sz, st, rm);
      fx.append(r);
    });
    const used = new Set((n.exc || []).map((e) => e.size));
    const free = D.sizes.filter((z) => !used.has(z));
    if (free.length) {
      const addEx = el("button", "btn ghost", "+ 크기 예외");
      addEx.type = "button";
      addEx.style.alignSelf = "flex-start";
      addEx.addEventListener("click", () => {
        n.exc = n.exc || [];
        const z = free[free.length - 1];
        n.exc.push({ size: z, to: "h:claude", pin: z });
        commit(n.name);
      });
      fx.append(addEx);
    }
    body.append(fx);

    // trace
    const tr = el("div", "itrace");
    tr.append(el("b", "", "경로 (" + (n.kind === "role" ? n.size : "*") + ")"));
    const route = el("span", "route");
    const c = chain(id);
    route.append(el("code", "hop start", n.name));
    c.path.slice(1).forEach((p) => { route.append(el("span", "arrow", "→"), el("code", "hop", p.slice(2))); });
    if (c.term) {
      route.append(el("span", "arrow", "→"), el("code", "hop end", termText(c.term, c.pin)));
      const t = termBy(c.term);
      route.append(el("span", "binding", t.type === "bundle" ? (t.slots ? "슬롯 S/M→codex · L/XL→claude" : t.sub) : t.harness + "." + (c.pin || (n.kind === "role" ? n.size : "*"))));
    } else route.append(el("span", "arrow", "→"), el("code", "hop", "순환"));
    tr.append(route);
    body.append(tr);

    if (n.kind !== "role") {
      const kids = inbound(id);
      const f = el("div", "field");
      f.append(el("span", "sect-lbl", "하위 노드 " + kids.length));
      const wrap = el("div", "kids");
      kids.forEach((k) => {
        const kn = nodeById(k);
        const b = el("button", "kid d-" + destOf(k));
        b.type = "button";
        b.append(el("span", "sw k-" + kn.kind), el("span", "", displayName(kn)));
        b.addEventListener("click", () => openInspector(kn.name));
        wrap.append(b);
      });
      if (!kids.length) wrap.append(el("span", "hint", "아직 이 그룹을 가리키는 노드가 없습니다."));
      f.append(wrap);
      body.append(f);
    }
    body.append(err);

    // footer
    const ft = el("div", "insp-foot");
    const wrapBtn = el("button", "btn pri", "+ 사용자 그룹 추가");
    wrapBtn.type = "button";
    wrapBtn.title = "이 노드를 새 사용자 그룹으로 감쌉니다 — 그룹이 현재 대상을 이어받습니다";
    wrapBtn.addEventListener("click", () => wrapInGroup(n));
    ft.append(wrapBtn);
    if (n.kind === "user") ft.append(holdButton("그룹 삭제 (길게)", () => removeGroup(n)));
    insp.append(hd, body, ft);
    insp.hidden = false;
    placeInspector();
  }

  function placeInspector() {
    if (insp.hidden || !S.selected) return;
    const a = card.querySelector(sel("n:" + S.selected));
    if (!a) return;
    const r = a.getBoundingClientRect(), w = insp.offsetWidth, h = insp.offsetHeight;
    let x = r.left, y = r.bottom + 8;
    if (y + h > innerHeight - 8) y = r.top - h - 8;
    if (y < 8) {
      y = Math.max(8, Math.min(r.top, innerHeight - h - 8));
      x = r.right + 10;
      if (x + w > innerWidth - 8) x = r.left - w - 10;
    }
    x = Math.max(8, Math.min(x, innerWidth - w - 8));
    insp.style.left = Math.round(x) + "px";
    insp.style.top = Math.round(y) + "px";
  }

  function holdButton(label, action) {
    const b = el("button", "btn danger");
    b.type = "button";
    b.append(el("span", "", label));
    b.title = "1.5초 동안 누르고 있으면 삭제됩니다";
    let timer = 0;
    function start() {
      b.classList.add("holding");
      timer = setTimeout(() => { b.classList.remove("holding"); action(); }, 1500);
    }
    function cancel() { clearTimeout(timer); b.classList.remove("holding"); }
    b.addEventListener("pointerdown", (e) => { if (e.button === 0) start(); });
    ["pointerup", "pointerleave", "blur"].forEach((ev) => b.addEventListener(ev, cancel));
    b.addEventListener("keydown", (e) => { if ((e.key === " " || e.key === "Enter") && !e.repeat) { e.preventDefault(); start(); } if (e.key === "Escape") cancel(); });
    b.addEventListener("keyup", (e) => { if (e.key === " " || e.key === "Enter") cancel(); });
    return b;
  }

  // ---------- edits ----------
  function uniqueName(base) {
    let name;
    do { name = base + "-" + S.seq++; } while (nodeBy(name));
    return name;
  }
  function addUserGroup() {
    const g = { name: uniqueName("새-그룹"), kind: "user", to: "caller" };
    S.nodes.push(g);
    S.selected = g.name;
    commit(g.name, true);
  }
  function wrapInGroup(n) {
    const g = { name: uniqueName("새-그룹"), kind: "user", to: n.to };
    if (n.pin) g.pin = n.pin;
    S.nodes.push(g);
    n.to = "n:" + g.name;
    delete n.pin;
    S.selected = g.name;
    commit(g.name, true);
  }
  function retarget(fromId, to, pin) {
    S.nodes.forEach((m) => {
      if (m.to === fromId) { m.to = to; if (pin) m.pin = pin; else delete m.pin; }
      (m.exc || []).forEach((e) => { if (e.to === fromId) { e.to = to; if (pin) e.pin = pin; else delete e.pin; } });
    });
  }
  function removeGroup(n) {
    retarget("n:" + n.name, n.to, n.pin);
    S.nodes = S.nodes.filter((m) => m !== n);
    S.selected = null;
    commit(null);
  }
  function rename(n, name, err, inp) {
    if (name === n.name) return;
    let why = "";
    if (!name) why = "이름을 입력하세요.";
    else if (/\s/.test(name)) why = "이름에 공백을 쓸 수 없습니다.";
    else if (nodeBy(name)) why = "이미 있는 이름입니다: " + name;
    if (why) { err.textContent = why; err.hidden = false; inp.value = n.name; return; }
    const old = "n:" + n.name;
    S.nodes.forEach((m) => {
      if (m.to === old) m.to = "n:" + name;
      (m.exc || []).forEach((e) => { if (e.to === old) e.to = "n:" + name; });
    });
    n.name = name;
    S.selected = name;
    commit(name);
  }
  function commit(name, focusName) {
    S.dirty = true;
    S.hover = null;
    hideTip();
    render();
    drawWires();
    applyFocus();
    renderInspector();
    if (name) {
      const node = card.querySelector(sel("n:" + name));
      if (node) {
        node.classList.remove("flash");
        void node.offsetWidth;
        node.classList.add("flash");
        node.addEventListener("animationend", () => node.classList.remove("flash"), { once: true });
        if (focusName) {
          const inp = insp.querySelector(".inp");
          if (inp) { inp.focus(); inp.select(); }
        }
      }
    }
  }

  // ---------- card clicks / keys ----------
  card.addEventListener("click", (e) => {
    const act = e.target.closest("[data-act]");
    if (act) {
      if (act.dataset.act === "add-group") addUserGroup();
      if (act.dataset.act === "reset") { loadScenario(S.scenario); render(); renderInspector(); }
      return;
    }
    const lg = e.target.closest(".dlg");
    if (lg) { togglePin(lg.dataset.dest); return; }
    const node = e.target.closest(".graph .node");
    if (node) { openInspector(node.dataset.id.slice(2)); return; }
    const term = e.target.closest(".graph .term");
    if (term && isA()) togglePin(termBy(term.dataset.id).dest);
  });
  card.addEventListener("keydown", (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    const t = e.target.closest(".graph .node, .graph .term");
    if (!t) return;
    e.preventDefault();
    if (t.classList.contains("node")) openInspector(t.dataset.id.slice(2));
    else if (isA()) togglePin(termBy(t.dataset.id).dest);
  });
  function togglePin(dest) {
    S.pinDest = S.pinDest === dest ? null : dest;
    applyFocus();
  }
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    if (S.selected) closeInspector();
    else if (S.pinDest) { S.pinDest = null; applyFocus(); }
  });
  document.addEventListener("pointerdown", (e) => {
    if (!S.selected) return;
    const t = e.target;
    if (insp.contains(t) || (t.closest && t.closest(".graph .node, .dlg, .mk-bar, [data-act]"))) return;
    closeInspector();
  });

  // ---------- geometry scheduling ----------
  let raf = 0;
  function schedule() {
    if (raf) return;
    raf = requestAnimationFrame(() => {
      raf = 0;
      drawWires();
      applyFocus();
      placeInspector();
    });
  }
  let scrollRaf = 0;
  function onScroll() {
    hideTip();
    if (scrollRaf) return;
    scrollRaf = requestAnimationFrame(() => { scrollRaf = 0; placeInspector(); });
  }
  const ro = new ResizeObserver(schedule);
  function observe() {
    ro.disconnect();
    ro.observe(panel);
    const g = card.querySelector(".graph"), s = card.querySelector(".gscroll");
    if (g) ro.observe(g);
    if (s) ro.observe(s);
  }
  window.addEventListener("resize", schedule);
  window.addEventListener("scroll", () => { hideTip(); placeInspector(); }, { passive: true });
  if (document.fonts && document.fonts.ready) document.fonts.ready.then(schedule);

  // ---------- mockup chrome ----------
  function loadScenario(name) {
    S.scenario = name;
    S.nodes = clone(D.scenarios[name]);
    S.selected = null;
    S.pinDest = null;
    S.hover = null;
    S.dirty = false;
    S.seq = 1;
  }
  document.querySelector(".mk-bar").addEventListener("click", (e) => {
    const b = e.target.closest(".mk-seg button");
    if (!b) return;
    const seg = b.parentNode, ctl = seg.dataset.ctl, v = b.dataset.v;
    seg.querySelectorAll("button").forEach((x) => x.setAttribute("aria-pressed", String(x === b)));
    hideTip();
    if (ctl === "mode") { S.mode = v; S.hover = null; render(); renderInspector(); }
    else if (ctl === "scenario") { loadScenario(v); render(); renderInspector(); }
    else if (ctl === "theme") { document.documentElement.dataset.theme = v; schedule(); }
    else if (ctl === "width") { panel.classList.toggle("narrow", v === "narrow"); schedule(); }
  });

  loadScenario("standard");
  render();
})();
