/* app.js — UI + state for the agent-tree exec badge mockup. All data comes through MockApi
   (mock-api.js); nothing here knows about fixtures. */
(function () {
  "use strict";
  var MIN = 60000, SVGNS = "http://www.w3.org/2000/svg";
  var HARNESS = { claude: { l: "Cl", n: "Claude", bg: "#d97757", fg: "#fff" }, codex: { l: "Co", n: "Codex", bg: "#f2f2f2", fg: "#18181b" }, agy: { l: "Ag", n: "Antigravity", bg: "#3b7be8", fg: "#fff" } };
  var KIND = {
    shell: { name: "exec.shell", tag: "local shell", glyph: '<svg viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M4 5.8 8.2 9 4 12.2"/><path d="M9.8 12.6h4.4"/></svg>' },
    locked: { name: "exec.locked", tag: "local lane", glyph: '<svg viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><rect x="4.2" y="8" width="9.6" height="6.6" rx="1.8" fill="currentColor" fill-opacity=".18"/><path d="M6.4 8V6.4a2.6 2.6 0 0 1 5.2 0V8"/><circle cx="9" cy="11.3" r=".6" fill="currentColor"/></svg>' },
    ssh: { name: "exec.locked", tag: "ssh", glyph: '<svg viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="3.3" y="3.2" width="11.4" height="4.6" rx="1.4"/><rect x="3.3" y="10.2" width="11.4" height="4.6" rx="1.4"/><path d="M9 7.8v2.4"/><circle cx="5.9" cy="5.5" r=".7" fill="currentColor" stroke="none"/><circle cx="5.9" cy="12.5" r=".7" fill="currentColor" stroke="none"/></svg>' }
  };
  var $ = function (id) { return document.getElementById(id); };
  var S = { tree: null, jobs: [], now: Date.now(), popup: false, focus: null, active: "", seen: {}, loaded: false, error: null, hoverKey: "", scheduled: 0, lastSig: "", shape: "micro-pill", scale: "compact", frame: 0 };
  var edges = [], registry = {};

  function fmt(ms) { var s = Math.max(0, Math.floor(ms / 1000)), m = Math.floor(s / 60), h = Math.floor(m / 60); return h ? h + ":" + p2(m % 60) + ":" + p2(s % 60) : m + ":" + p2(s % 60); }
  function p2(n) { return (n < 10 ? "0" : "") + n; }
  function el(tag, cls, text) { var e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; }
  function elapsed(j) { return S.now - j.startedAt; }
  function hostLabel(j) { return j.kind === "ssh" ? "ssh " + j.host : j.kind === "locked" ? "lane " + j.lane : "local"; }
  function agentById(id) { var f = null; (function walk(a) { a.forEach(function (n) { if (n.id === id) f = n; walk(n.children || []); }); })(S.tree ? S.tree.roots : []); return f; }
  function ownerLabel(id) { if (id === "lead") return "lead"; var a = agentById(id); return a ? a.label : id; }
  function ownerHarness(id) { if (id === "lead") return "claude"; var a = agentById(id); return a ? a.harness : "claude"; }
  function hbMini(h) { var s = el("span", "hb-mini", HARNESS[h].l); s.style.background = HARNESS[h].bg; s.style.color = HARNESS[h].fg; return s; }

  /* ---- tier insignia + ring svg (ported from dashboard-hud.js / dashboard-animation.js) ---- */
  function star4(cx, cy, r) { var k = r * .3; return "M" + cx + " " + (cy - r) + "L" + (cx + k) + " " + (cy - k) + "L" + (cx + r) + " " + cy + "L" + (cx + k) + " " + (cy + k) + "L" + cx + " " + (cy + r) + "L" + (cx - k) + " " + (cy + k) + "L" + (cx - r) + " " + cy + "L" + (cx - k) + " " + (cy - k) + "Z"; }
  function tierSvg(rank) {
    var r = ({ small: "s", medium: "m", large: "l", xlarge: "x" })[rank] || "u", COL = { s: "#b9c0cb", m: "#6cbcf5", l: "#f2bb4a" }, G = "#ffd36b", c = COL[r];
    var o = '<circle class="hud-tier-halo" cx="5" cy="5" r="4.6"/><circle class="hud-tier-body" cx="5" cy="5" r="4.6"/>';
    if (r === "s") o += '<circle cx="5" cy="5" r="1.5" fill="' + c + '"/>';
    if (r === "m") o += '<circle cx="3.4" cy="5" r="1.25" fill="' + c + '"/><circle cx="6.6" cy="5" r="1.25" fill="' + c + '"/>';
    if (r === "l") o += '<circle cx="5" cy="3.1" r="1.1" fill="' + c + '"/><circle cx="3.2" cy="6.2" r="1.1" fill="' + c + '"/><circle cx="6.8" cy="6.2" r="1.1" fill="' + c + '"/>';
    if (r === "x") o += '<circle cx="5" cy="5" r="4.2" fill="none" stroke="' + G + '" stroke-width=".7" opacity=".8"/><path d="' + star4(5, 5, 3.6) + '" fill="' + G + '"/>';
    return '<svg class="hud-tier-insignia" viewBox="0 0 10 10" aria-hidden="true">' + o + "</svg>";
  }
  function ringInto(host, active, phaseKey) {
    var svg = document.createElementNS(SVGNS, "svg"), rect = document.createElementNS(SVGNS, "rect");
    svg.setAttribute("class", "ws-ring-svg"); svg.setAttribute("viewBox", "0 0 24 24"); svg.setAttribute("aria-hidden", "true");
    rect.setAttribute("class", "ws-ring-trk"); rect.setAttribute("x", ".75"); rect.setAttribute("y", ".75"); rect.setAttribute("width", "22.5"); rect.setAttribute("height", "22.5"); rect.setAttribute("rx", "6.25"); rect.setAttribute("pathLength", "80");
    svg.appendChild(rect); host.appendChild(svg);
    if (active) ["ws-ring-tail", "ws-ring-head"].forEach(function (c) { var m = el("span", "ws-ring-mask"), a = el("span", c); m.appendChild(a); host.appendChild(m); });
    var h = 0; for (var i = 0; i < phaseKey.length; i++) h = (h * 31 + phaseKey.charCodeAt(i)) % 1000;
    host.style.setProperty("--ws-phase", "-" + Math.round(h * 1) + "ms");
  }

  /* ---- grouping: >=1m exec jobs per owner+kind ---- */
  function visibleGroups() {
    var by = {}, order = [];
    S.jobs.forEach(function (j) {
      if (elapsed(j) < MIN) return;
      var k = j.owner + "|" + j.kind;
      if (!by[k]) { by[k] = { key: k, owner: j.owner, kind: j.kind, jobs: [] }; order.push(k); }
      by[k].jobs.push(j);
    });
    return order.map(function (k) {
      var g = by[k]; g.jobs.sort(function (a, b) { return a.startedAt - b.startedAt; });
      g.state = g.jobs.some(function (j) { return j.state === "running"; }) ? "running" : "queued";
      return g;
    });
  }
  function groupsOf(groups, owner) { return groups.filter(function (g) { return g.owner === owner; }); }

  /* ---- tree rendering ---- */
  function buildAgent(n) {
    var wrap = el("div", "tree-node"), slot = el("div", "node-slot"), btn = el("button", "hud-node");
    btn.type = "button"; btn.setAttribute("data-id", n.id); btn.setAttribute("data-state", n.state);
    btn.setAttribute("aria-label", n.label + " (" + HARNESS[n.harness].n + ", " + n.state + ")");
    var ring = el("span", "hud-ring"); ringInto(ring, n.state === "thinking" || n.state === "tool", n.id);
    var emb = el("span", "hud-emblem", HARNESS[n.harness].l); emb.setAttribute("data-h", n.harness);
    btn.appendChild(ring); btn.appendChild(emb); btn.insertAdjacentHTML("beforeend", tierSvg(n.tierRank));
    slot.appendChild(btn); wrap.appendChild(slot);
    registry[n.id] = { type: "agent", el: btn, node: n };
    return wrap;
  }
  /* ---- exec silhouettes (SVG outline so dashed queued edges are crisp on every shape) ---- */
  /* sizes per scale: [w, h, w when xN, glyph px]; Agent badge is 30px so every exec badge is <= 20px (<= 67%) */
  var SHAPES = {
    "micro-pill": { label: "Micro Pill", ko: "초소형 가로 필", compact: [24, 18, 29, 11], tiny: [21, 16, 28, 10] },
    "mini-circle": { label: "Mini Circle", ko: "미니 원형", compact: [20, 20, 20, 11], tiny: [18, 18, 18, 10] },
    "mini-diamond": { label: "Mini Diamond", ko: "미니 마름모", compact: [20, 20, 20, 10], tiny: [18, 18, 18, 9] },
    "mini-hex": { label: "Mini Hex", ko: "미니 육각", compact: [20, 20, 20, 11], tiny: [18, 18, 18, 10] },
    "mini-chip": { label: "Mini Chip", ko: "미니 모따기 칩", compact: [20, 18, 20, 11], tiny: [18, 16, 18, 10] },
    "tonal-bare": { label: "Borderless Tonal", ko: "무테 미니 토널", compact: [22, 18, 29, 11], tiny: [19, 16, 28, 10] }
  };
  function rpoly(pts, r) {
    var d = "";
    pts.forEach(function (p, i) {
      var a = pts[(i + pts.length - 1) % pts.length], b = pts[(i + 1) % pts.length];
      function toward(q, k) { var dx = q[0] - p[0], dy = q[1] - p[1], l = Math.hypot(dx, dy), t = Math.min(k, l / 2) / l; return [p[0] + dx * t, p[1] + dy * t]; }
      var p1 = toward(a, r), p2 = toward(b, r);
      d += (i ? "L" : "M") + p1[0].toFixed(2) + " " + p1[1].toFixed(2) + "Q" + p[0] + " " + p[1] + " " + p2[0].toFixed(2) + " " + p2[1].toFixed(2);
    });
    return d + "Z";
  }
  function shapeD(shape, w, h) {
    var i = .7, x1 = w - i, y1 = h - i, cx = w / 2, cy = h / 2, r;
    function rr(r) { return "M" + (i + r) + " " + i + "H" + (x1 - r) + "A" + r + " " + r + " 0 0 1 " + x1 + " " + (i + r) + "V" + (y1 - r) + "A" + r + " " + r + " 0 0 1 " + (x1 - r) + " " + y1 + "H" + (i + r) + "A" + r + " " + r + " 0 0 1 " + i + " " + (y1 - r) + "V" + (i + r) + "A" + r + " " + r + " 0 0 1 " + (i + r) + " " + i + "Z"; }
    if (shape === "mini-circle") { r = w / 2 - i; return "M" + i + " " + cy + "a" + r + " " + r + " 0 1 0 " + 2 * r + " 0a" + r + " " + r + " 0 1 0 " + (-2 * r) + " 0Z"; }
    if (shape === "micro-pill") return rr(h / 2 - i);
    if (shape === "tonal-bare") return rr(h / 3);
    if (shape === "mini-diamond") return rpoly([[cx, i], [x1, cy], [cx, y1], [i, cy]], 3);
    if (shape === "mini-hex") return rpoly([[w * .27, i], [w * .73, i], [x1, cy], [w * .73, y1], [w * .27, y1], [i, cy]], 2.4);
    var c = 5; return rpoly([[c, i], [w - c, i], [x1, c], [x1, h - c], [w - c, y1], [c, y1], [i, h - c], [i, c]], 1.1);
  }
  function shapeDims(shape, n) { var s = SHAPES[shape][S.scale]; return { w: n > 1 ? s[2] : s[0], h: s[1], gl: s[3] }; }
  function shapeSvg(shape, w, h, cls, full) {
    var d = shapeD(shape, w, h), svg = document.createElementNS(SVGNS, "svg");
    svg.setAttribute("class", cls); svg.setAttribute("viewBox", "0 0 " + w + " " + h); svg.setAttribute("width", w); svg.setAttribute("height", h); svg.setAttribute("aria-hidden", "true");
    ["xk-fill", "xk-edge"].forEach(function (c) { var p = document.createElementNS(SVGNS, "path"); p.setAttribute("class", c); p.setAttribute("d", d); svg.appendChild(p); });
    return svg;
  }
  /* shared badge builder: tree (interactive button) and comparison strip (static span) */
  function makeBadge(o) {
    var n = o.n || 1, dm = shapeDims(o.shape, n), wrap = el("div", "tree-node"), slot = el("div", "node-slot");
    slot.setAttribute("data-xk", o.kind); slot.setAttribute("data-xk-state", o.state); slot.setAttribute("data-shape", o.shape);
    if (o.enter) slot.classList.add("xk-enter");
    if (n > 2) slot.classList.add("xk-3");
    if (n > 1) { slot.classList.add("xk-stack"); if (n > 2) slot.appendChild(shapeSvg(o.shape, dm.w, dm.h, "xk-layer l2")); slot.appendChild(shapeSvg(o.shape, dm.w, dm.h, "xk-layer l1")); }
    var btn = el(o.id ? "button" : "span", "hud-node xk"); if (o.id) { btn.type = "button"; btn.setAttribute("data-id", o.id); }
    btn.setAttribute("data-state", o.state); btn.style.setProperty("--w", dm.w + "px"); btn.style.setProperty("--h", dm.h + "px"); btn.style.setProperty("--gl", dm.gl + "px");
    btn.setAttribute("aria-label", o.label);
    btn.appendChild(shapeSvg(o.shape, dm.w, dm.h, "xk-shape", true));
    btn.appendChild(el("span", "xk-dot"));
    var emb = el("span", "hud-emblem"); emb.setAttribute("data-k", o.kind); emb.innerHTML = KIND[o.kind].glyph; emb.firstChild.setAttribute("class", "xk-glyph");
    btn.appendChild(emb);
    if (n > 1) btn.appendChild(el("span", "xk-n", "×" + n));
    slot.appendChild(btn); wrap.appendChild(slot);
    return { wrap: wrap, btn: btn };
  }
  function buildExec(g) {
    var id = "x:" + g.key, n = g.jobs.length;
    var b = makeBadge({ id: id, kind: g.kind, state: g.state, n: n, shape: S.shape, enter: !S.seen[id],
      label: ownerLabel(g.owner) + " · " + KIND[g.kind].name + " " + KIND[g.kind].tag + (n > 1 ? " ×" + n : "") + " (" + g.state + ")" });
    if (S.active === id) b.btn.classList.add("is-active");
    registry[id] = { type: "exec", el: b.btn, group: g };
    S.seen[id] = true;
    return b.wrap;
  }
  /* ---- silhouette comparison strip ---- */
  function agentRef() {
    var w = el("div", "tree-node"), s = el("div", "node-slot"), b = el("span", "hud-node"); b.setAttribute("data-state", "tool"); b.setAttribute("aria-label", "Agent badge (reference)");
    var ring = el("span", "hud-ring"); ringInto(ring, false, "ref"); var emb = el("span", "hud-emblem", "Cl"); emb.setAttribute("data-h", "claude");
    b.appendChild(ring); b.appendChild(emb); s.appendChild(b); w.appendChild(s); return w;
  }
  function renderStrip() {
    var g = $("cmp-g"); g.textContent = "";
    ["Variant", "Agent", "Running · base↔dim 8f 1.5s", "Stacked ×3", "Queued ≥1m · dashed", "Failed · muted red"].forEach(function (t) { g.appendChild(el("div", "ch", t)); });
    var COLS = [["running", 1], ["stacked", 3], ["queued", 1], ["failed", 1]];
    Object.keys(SHAPES).forEach(function (sh) {
      var rl = el("button", "rl"); rl.type = "button"; rl.setAttribute("data-shape", sh); rl.innerHTML = SHAPES[sh].label + "<small>" + SHAPES[sh].ko + "</small>";
      rl.title = "Use " + SHAPES[sh].label + " in the tree"; g.appendChild(rl);
      var a = el("div", "cell"); a.setAttribute("data-shape", sh); a.appendChild(agentRef()); g.appendChild(a);
      COLS.forEach(function (c) {
        var cell = el("div", "cell"); cell.setAttribute("data-shape", sh);
        (c[0] === "running" ? ["shell", "locked", "ssh"] : [c[0] === "queued" ? "locked" : c[0] === "failed" ? "ssh" : "shell"]).forEach(function (k) {
          var st = c[0] === "stacked" ? "running" : c[0];
          cell.appendChild(makeBadge({ kind: k, state: st, n: c[1], shape: sh, label: SHAPES[sh].label + " " + k + " " + c[0] }).wrap);
        });
        g.appendChild(cell);
      });
    });
    syncStrip();
  }
  function syncStrip() { document.querySelectorAll("#cmp-g .rl, #cmp-g .cell").forEach(function (n) { n.classList.toggle("on", n.getAttribute("data-shape") === S.shape); }); }
  function setShape(v) {
    if (!SHAPES[v]) return; S.shape = v; hideTip();
    $("shape-sel").value = v;
    syncStrip(); if (S.tree) renderTree();
  }
  function setScale(v) {
    if (v !== "compact" && v !== "tiny") return; S.scale = v; hideTip(); document.documentElement.setAttribute("data-scale", v);
    document.querySelectorAll('[data-seg="scale"] button').forEach(function (b) { b.setAttribute("aria-pressed", b.getAttribute("data-v") === v ? "true" : "false"); });
    renderStrip(); if (S.tree) renderTree();
  }
  function renderTree() {
    var roots = $("hud-roots"), groups = visibleGroups();
    roots.textContent = ""; registry = {}; edges = [];
    function add(parent, nodes, pid) {
      nodes.forEach(function (n) {
        var w = buildAgent(n); parent.appendChild(w); if (pid) edges.push([pid, n.id]);
        var kids = (n.children || []), xs = groupsOf(groups, n.id);
        if (kids.length || xs.length) {
          var k = el("div", "tree-kids"); w.appendChild(k);
          add(k, kids, n.id);
          xs.forEach(function (g) { k.appendChild(buildExec(g)); edges.push([n.id, "x:" + g.key]); });
        }
      });
    }
    groupsOf(groups, "lead").forEach(function (g) { roots.appendChild(buildExec(g)); });
    add(roots, S.tree.roots, "");
    if (S.tree.folded > 0) { var f = el("button", "hud-folded", "+" + S.tree.folded); f.type = "button"; f.setAttribute("aria-label", S.tree.folded + " more agents folded"); roots.appendChild(f); }
    S.lastSig = sigOf(groups);
    scheduleLines();
  }
  function sigOf(groups) { return groups.map(function (g) { return g.key + ":" + g.jobs.map(function (j) { return j.id + j.state; }).join(","); }).join("|"); }

  function scheduleLines() { if (S.scheduled) return; S.scheduled = requestAnimationFrame(function () { S.scheduled = 0; drawLines(); }); }
  function drawLines() {
    var canvas = $("hud-canvas"), svg = $("hud-lines"), c = canvas.getBoundingClientRect();
    if (!c.width) return;
    svg.setAttribute("viewBox", "0 0 " + c.width + " " + c.height); svg.setAttribute("width", c.width); svg.setAttribute("height", c.height);
    var by = {}, order = [], parts = [];
    edges.forEach(function (e) { if (!by[e[0]]) { by[e[0]] = []; order.push(e[0]); } by[e[0]].push(e[1]); });
    order.forEach(function (pid) {
      var pe = registry[pid]; if (!pe) return;
      var pr = pe.el.getBoundingClientRect(), px = Math.round(pr.left - c.left + pr.width / 2) + .5, py = Math.round(pr.bottom - c.top), co = [];
      by[pid].forEach(function (cid) { var ce = registry[cid]; if (!ce) return; var r = ce.el.getBoundingClientRect(); co.push({ cx: Math.round(r.left - c.left + r.width / 2) + .5, cy: Math.round(r.top - c.top) }); });
      if (!co.length) return;
      var minCy = Math.min.apply(null, co.map(function (x) { return x.cy; })), midY = Math.round((py + minCy) / 2) + .5;
      if (co.length === 1) { var c0 = co[0]; parts.push(Math.abs(px - c0.cx) < 1 ? "M" + px + "," + py + "V" + c0.cy : "M" + px + "," + py + "V" + midY + "H" + c0.cx + "V" + c0.cy); }
      else {
        var xs = co.map(function (x) { return x.cx; });
        parts.push("M" + px + "," + py + "V" + midY); parts.push("M" + Math.min.apply(null, xs) + "," + midY + "H" + Math.max.apply(null, xs));
        co.forEach(function (x) { parts.push("M" + x.cx + "," + midY + "V" + x.cy); });
      }
    });
    svg.textContent = "";
    if (parts.length) { var path = document.createElementNS(SVGNS, "path"); path.setAttribute("d", parts.join(" ")); svg.appendChild(path); }
  }

  /* ---- tooltip ---- */
  function showTip(id) {
    var tt = $("hud-tooltip"), ent = registry[id]; if (!ent) { hideTip(); return; }
    S.hoverKey = id; tt.textContent = "";
    var head = el("div", "tt-head");
    if (ent.type === "exec") {
      var g = ent.group, n = g.jobs.length, k = KIND[g.kind];
      var ico = el("span", "xl-emb"); ico.setAttribute("data-k", g.kind); ico.style.cssText = "width:18px;height:18px;border-radius:5px"; ico.innerHTML = k.glyph; ico.firstChild.style.cssText = "width:12px;height:12px";
      head.appendChild(ico); head.appendChild(el("span", "tt-title", ownerLabel(g.owner) + " · " + (g.kind === "ssh" ? "ssh" : g.kind === "locked" ? "locked" : "shell") + (n > 1 ? " ×" + n : "")));
      var pill = el("span", "tt-pill" + (g.state === "queued" ? " q" : ""), g.state); head.appendChild(pill); tt.appendChild(head);
      var meta = el("div", "tt-meta"), hosts = {};
      g.jobs.forEach(function (j) { hosts[hostLabel(j)] = 1; });
      meta.innerHTML = "<span><b>" + k.name + "</b> · " + k.tag + " · " + Object.keys(hosts).join(" · ") + "</span>";
      tt.appendChild(meta);
      var box = el("div", "tt-cmdbox");
      g.jobs.slice(0, 3).forEach(function (j) { var r = el("div", "tt-cmd"); r.appendChild(el("span", "", j.cmd.length > 38 ? j.cmd.slice(0, 37) + "…" : j.cmd)); var e = el("span", "e", (j.state === "queued" ? "queued " : "") + fmt(elapsed(j))); e.setAttribute("data-el", j.id); r.appendChild(e); box.appendChild(r); });
      if (n > 3) box.appendChild(el("div", "tt-meta", "+" + (n - 3) + " more"));
      tt.appendChild(box);
      tt.appendChild(el("div", "tt-hint", n > 1 ? "Click: open list · highlight " + n + " jobs" : "Click: open list · highlight job"));
    } else {
      var nd = ent.node; head.appendChild(hbMini(nd.harness)); head.appendChild(el("span", "tt-title", nd.label));
      head.appendChild(el("span", "tt-pill mute", nd.state)); tt.appendChild(head);
      tt.appendChild(el("div", "tt-meta", HARNESS[nd.harness].n + " · " + nd.tierRank));
      tt.appendChild(el("div", "tt-hint", "Click: details"));
    }
    tt.hidden = false;
    var b = ent.el.getBoundingClientRect(), t = tt.getBoundingClientRect(), vw = window.innerWidth;
    var left = Math.max(8, Math.min(b.left + b.width / 2 - t.width / 2, vw - t.width - 8));
    tt.style.left = Math.round(left) + "px"; tt.style.top = Math.round(b.bottom + 8) + "px";
    Object.keys(registry).forEach(function (k2) { registry[k2].el.classList.toggle("is-hovered", k2 === id); });
  }
  function hideTip() { S.hoverKey = ""; $("hud-tooltip").hidden = true; Object.keys(registry).forEach(function (k) { registry[k].el.classList.remove("is-hovered"); }); }

  /* ---- bottom-right exec HUD chip ---- */
  function renderChip() {
    var chip = $("xchip"), jobs = S.jobs, run = jobs.filter(function (j) { return j.state === "running"; }).length;
    chip.textContent = "";
    var node = el("span", "xnode"), ring = el("span", "xring"); ringInto(ring, run > 0, "chip");
    var emb = el("span", "xemb"); emb.innerHTML = KIND.shell.glyph; node.appendChild(ring); node.appendChild(emb);
    chip.appendChild(node); chip.appendChild(el("span", "xn", String(jobs.length)));
    var oldest = jobs.reduce(function (m, j) { return Math.max(m, elapsed(j)); }, 0);
    var x = el("span", "xel", "oldest " + fmt(oldest)); x.id = "chip-el"; chip.appendChild(x);
    chip.setAttribute("aria-expanded", S.popup ? "true" : "false");
  }

  /* ---- popup ---- */
  function focusLabel() {
    if (!S.focus) return "";
    var j = S.jobs.find(function (x) { return x.id === S.focus.ids[0]; });
    return S.focus.ids.length > 1 ? ownerLabel(S.focus.owner) + " · " + S.focus.kind + " ×" + S.focus.ids.length : (j ? ownerLabel(j.owner) + " · " + j.kind : "job");
  }
  function renderPopup(opts) {
    var pop = $("xl-pop"); pop.hidden = !S.popup; $("xchip").setAttribute("aria-expanded", S.popup ? "true" : "false");
    if (!S.popup) return;
    var prevScroll = pop.querySelector(".xl-list") ? pop.querySelector(".xl-list").scrollTop : 0;
    pop.textContent = "";
    var top = el("div", "xl-top"); top.appendChild(el("h3", "", "Background exec"));
    top.appendChild(el("span", "xl-count", String(S.jobs.length)));
    top.appendChild(el("span", "grow"));
    if (S.focus) {
      var f = el("span", "xl-focus"); f.appendChild(el("span", "", "Focus: " + focusLabel()));
      var cb = el("button", "xibtn", "×"); cb.type = "button"; cb.id = "xl-clear"; cb.title = "Clear highlight"; cb.setAttribute("aria-label", "Clear highlight"); f.appendChild(cb); top.appendChild(f);
    }
    var close = el("button", "xibtn", "×"); close.type = "button"; close.id = "xl-close"; close.title = "Close"; close.setAttribute("aria-label", "Close list"); top.appendChild(close);
    pop.appendChild(top);
    var list = el("div", "xl-list"); list.setAttribute("role", "list"); pop.appendChild(list);
    if (S.error) {
      var er = el("div", "xl-err"); er.innerHTML = "<span><b>Can't load exec jobs.</b> " + S.error + "</span>";
      var rb = el("button", "xbtn", "Retry"); rb.type = "button"; rb.id = "xl-retry"; er.appendChild(rb); list.appendChild(er);
    } else if (!S.loaded) {
      var sk = el("div", "xl-skel"); sk.innerHTML = "<i></i><i></i><i></i><i></i>"; list.appendChild(sk);
    } else {
      var focusIds = S.focus ? S.focus.ids : [], rows = S.jobs.slice().sort(function (a, b) { return a.startedAt - b.startedAt; });
      rows.forEach(function (j) {
        var r = el("div", "xl-row"); r.setAttribute("role", "listitem"); r.setAttribute("data-job", j.id);
        if (elapsed(j) < MIN) r.classList.add("short");
        if (focusIds.indexOf(j.id) >= 0) { r.classList.add("is-focus"); if (opts && opts.settled) r.classList.add("settled"); }
        var emb = el("span", "xl-emb"); emb.setAttribute("data-k", j.kind); emb.innerHTML = KIND[j.kind].glyph;
        var main = el("div", "xl-main"); main.appendChild(el("div", "xl-cmd", j.cmd));
        main.appendChild(el("div", "xl-sub", j.cwd + " · " + hostLabel(j) + (j.state === "queued" ? " · queue #" + j.queuePos : "")));
        var own = el("span", "xl-owner"); own.appendChild(hbMini(ownerHarness(j.owner))); own.appendChild(document.createTextNode(ownerLabel(j.owner)));
        var st = el("span", "xl-state" + (j.state === "queued" ? " q" : ""), j.state);
        var e = el("span", "xl-el", fmt(elapsed(j))); e.setAttribute("data-el", j.id);
        if (elapsed(j) < MIN) { e.appendChild(el("small", "", "not in tree")); }
        r.appendChild(emb); r.appendChild(main); r.appendChild(own); r.appendChild(st); r.appendChild(e); list.appendChild(r);
      });
    }
    var run = S.jobs.filter(function (j) { return j.state === "running"; }).length, q = S.jobs.length - run, hid = S.jobs.filter(function (j) { return elapsed(j) < MIN; }).length;
    var foot = el("div", "xl-foot"); foot.appendChild(el("span", "", run + " running · " + q + " queued"));
    foot.appendChild(el("span", "sp", hid + " under 1:00 · hidden from tree"));
    pop.appendChild(foot);
    list.scrollTop = prevScroll;
    if (opts && opts.scrollToFocus) scrollToFocus();
  }
  function scrollToFocus() {
    var list = document.querySelector(".xl-list"), row = list && list.querySelector(".xl-row.is-focus");
    if (!row) return;
    var target = row.offsetTop - (list.clientHeight - row.offsetHeight) / 2;
    list.scrollTop = Math.max(0, target);
  }
  var settleTimer = 0;
  function openPopup(focusGroup, tileId) {
    S.popup = true; S.active = tileId || ""; hideTip();
    S.focus = focusGroup ? { ids: focusGroup.jobs.map(function (j) { return j.id; }), owner: focusGroup.owner, kind: focusGroup.kind } : null;
    renderPopup({ scrollToFocus: true });
    syncActive();
    clearTimeout(settleTimer);
    if (S.focus) settleTimer = setTimeout(function () { document.querySelectorAll(".xl-row.is-focus").forEach(function (r) { r.classList.add("settled"); }); }, 2300);
    if (!S.loaded) refresh();
  }
  function closePopup() { S.popup = false; S.focus = null; S.active = ""; clearTimeout(settleTimer); renderPopup(); syncActive(); }
  function syncActive() { Object.keys(registry).forEach(function (k) { registry[k].el.classList.toggle("is-active", k === S.active); }); }

  /* ---- data flow ---- */
  function refresh() {
    return Promise.all([MockApi.getAgentTree(), MockApi.listExecJobs()]).then(function (r) {
      S.tree = r[0].data; S.jobs = r[1].data.jobs; S.now = r[1].meta.serverNow; S.loaded = true; S.error = null;
      renderTree(); renderChip(); fillOwners();
      if (S.popup) renderPopup({ settled: !!S.focus && !!document.querySelector(".xl-row.is-focus.settled") });
    }).catch(function (e) {
      S.error = (e && e.error && e.error.message) || "unknown error"; S.loaded = true;
      if (S.popup) renderPopup();
    });
  }
  function tick() {
    S.now = MockApi.now();
    document.querySelectorAll("[data-el]").forEach(function (n) {
      var j = S.jobs.find(function (x) { return x.id === n.getAttribute("data-el"); }); if (!j) return;
      var txt = (n.classList.contains("e") && j.state === "queued" ? "queued " : "") + fmt(elapsed(j));
      if (n.firstChild && n.firstChild.nodeType === 3) n.firstChild.nodeValue = txt; else if (!n.firstChild) n.textContent = txt;
    });
    var chipEl = $("chip-el"); if (chipEl) chipEl.textContent = "oldest " + fmt(S.jobs.reduce(function (m, j) { return Math.max(m, elapsed(j)); }, 0));
    if (S.tree && sigOf(visibleGroups()) !== S.lastSig) {
      renderTree(); if (S.hoverKey) showTip(S.hoverKey);
      if (S.popup) renderPopup({ settled: !!S.focus });
    }
    var short = S.jobs.filter(function (j) { return elapsed(j) < MIN; }).sort(function (a, b) { return b.startedAt - a.startedAt; })[0];
    $("sc-note").textContent = short ? "Hidden: " + ownerLabel(short.owner) + " · " + short.kind + " at " + fmt(elapsed(short)) + " → shows at 1:00 (" + Math.max(0, Math.ceil((MIN - elapsed(short)) / 1000)) + "s)" : "No job under 1:00 right now.";
  }
  function fillOwners() {
    var sel = $("sc-owner"); if (sel.options.length) return;
    [["lead", "lead (root)"]].concat((function walk(a, d) { var o = []; a.forEach(function (n) { o.push([n.id, n.label]); o = o.concat(walk(n.children || [], d + 1)); }); return o; })(S.tree.roots, 0)).forEach(function (p) { var o = el("option", "", p[1]); o.value = p[0]; sel.appendChild(o); });
    sel.value = "a4";
  }

  /* ---- events ---- */
  var roots = $("hud-roots");
  roots.addEventListener("mouseover", function (e) { var b = e.target.closest && e.target.closest(".hud-node"); if (b) showTip(b.getAttribute("data-id")); });
  roots.addEventListener("mouseout", function (e) { var b = e.target.closest && e.target.closest(".hud-node"); if (b && (!e.relatedTarget || !b.contains(e.relatedTarget))) hideTip(); });
  roots.addEventListener("focusin", function (e) { var b = e.target.closest && e.target.closest(".hud-node"); if (b) showTip(b.getAttribute("data-id")); });
  roots.addEventListener("focusout", hideTip);
  roots.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest(".hud-node.xk"); if (!b) return;
    var id = b.getAttribute("data-id"), ent = registry[id]; if (ent) openPopup(ent.group, id);
  });
  $("xchip").addEventListener("click", function () { if (S.popup && !S.focus) closePopup(); else if (S.popup) { S.focus = null; S.active = ""; renderPopup(); syncActive(); } else openPopup(null, ""); });
  $("xl-pop").addEventListener("click", function (e) {
    if (e.target.closest("#xl-close")) closePopup();
    else if (e.target.closest("#xl-clear")) { S.focus = null; S.active = ""; renderPopup(); syncActive(); }
    else if (e.target.closest("#xl-retry")) { S.error = null; S.loaded = false; renderPopup(); refresh(); }
  });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape" && S.popup) closePopup(); });
  document.addEventListener("mousedown", function (e) { if (S.popup && !e.target.closest("#xl-pop, #xchip, .hud-node.xk, .mc")) closePopup(); });
  window.addEventListener("resize", function () { scheduleLines(); });
  if (window.ResizeObserver) new ResizeObserver(function () { scheduleLines(); }).observe($("hud-canvas"));

  /* controls */
  function seg(name, fn) { var box = document.querySelector('[data-seg="' + name + '"]'); box.addEventListener("click", function (e) { var b = e.target.closest("button"); if (!b) return; box.querySelectorAll("button").forEach(function (x) { x.setAttribute("aria-pressed", x === b ? "true" : "false"); }); fn(b.getAttribute("data-v")); }); }
  seg("theme", function (v) { if (v === "light") document.documentElement.setAttribute("data-theme", "light"); else document.documentElement.removeAttribute("data-theme"); scheduleLines(); });
  seg("scale", function (v) { setScale(v); scheduleLines(); });
  $("shape-sel").addEventListener("change", function (e) { setShape(e.target.value); scheduleLines(); });
  var BT = [1, .88, .72, .58, .5, .58, .72, .88];
  function showFrame(f) { $("mo-frame").textContent = "frame " + (f + 1) + "/8 · opacity " + BT[f].toFixed(2); }
  function applyFrame() { document.documentElement.style.setProperty("--bm", "var(--bt" + S.frame + ")"); showFrame(S.frame); }
  /* live readout: derive the held frame from the running CSS animation's own clock */
  function pollFrame() {
    if (document.documentElement.getAttribute("data-motion") === "step") return;
    var a = document.getAnimations().filter(function (x) { return x.animationName === "exec-breathe"; })[0];
    if (!a) { showFrame(0); return; }
    S.frame = Math.floor(((a.currentTime || 0) % 1500) / 187.5) % 8; showFrame(S.frame);
  }
  setInterval(pollFrame, 50);
  seg("motion", function (v) { document.documentElement.setAttribute("data-motion", v); $("mo-step").hidden = v !== "step"; if (v === "step") applyFrame(); });
  $("mo-step").addEventListener("click", function () { S.frame = (S.frame + 1) % 8; applyFrame(); });
  $("cmp-g").addEventListener("click", function (e) { var b = e.target.closest(".rl"); if (b) setShape(b.getAttribute("data-shape")); });
  $("sc-start").addEventListener("click", function () { MockApi.startJob($("sc-owner").value, $("sc-kind").value, 40); });
  $("sc-skip").addEventListener("click", function () { MockApi.skipToBoundary(); });
  $("sc-adv").addEventListener("click", function () { MockApi.advance(MIN); });
  $("sc-reset").addEventListener("click", function () { S.seen = {}; S.focus = null; S.active = ""; MockApi.reset(); });
  $("sc-fail").addEventListener("change", function (e) { MockApi.setFailing(e.target.checked); });
  $("mc-toggle").addEventListener("click", function () { var mc = $("mc"), c = mc.classList.toggle("collapsed"); $("mc-toggle").setAttribute("aria-expanded", c ? "false" : "true"); $("mc-caret").textContent = c ? "+" : "–"; });
  MockApi.subscribe(function () { refresh(); });
  document.querySelectorAll(".legend .xl-emb").forEach(function (n) { n.innerHTML = KIND[n.getAttribute("data-k")].glyph; });

  var qs = location.hash || ""; if (qs.indexOf("light") >= 0) { document.documentElement.setAttribute("data-theme", "light"); document.querySelector('[data-seg="theme"] [data-v="light"]').click(); }
  if (qs.indexOf("scale=tiny") >= 0) setScale("tiny");
  Object.keys(SHAPES).forEach(function (s) { if (qs.indexOf("shape=" + s) >= 0) setShape(s); });
  if (qs.indexOf("motion=pause") >= 0) document.querySelector('[data-seg="motion"] [data-v="pause"]').click();
  if (qs.indexOf("motion=step") >= 0) document.querySelector('[data-seg="motion"] [data-v="step"]').click();
  renderStrip();
  refresh().then(function () { setInterval(tick, 1000); tick(); });
})();
