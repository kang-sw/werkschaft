/* app.js — v5 interactive UI + state for the agent-tree exec badge mockup.
   All data flows through MockApi (mock-api.js); UI components stay decoupled from fixtures. */
(function () {
  "use strict";
  var MIN = 60000, SVGNS = "http://www.w3.org/2000/svg";
  var HARNESS = {
    claude: { l: "Cl", n: "Claude", bg: "#d97757", fg: "#fff" },
    codex: { l: "Co", n: "Codex", bg: "#f2f2f2", fg: "#18181b" },
    agy: { l: "Ag", n: "Antigravity", bg: "#3b7be8", fg: "#fff" }
  };

  /* Miniature 14x14 crisp symbols (~55-62% optical mass of the 18x18 Agent emblem).
     .xk-cur = binary cursor/pip blinked by cursor-blink; .xk-p1 / .xk-p2 (+ .xk-p1b) alternate in chevron-tick. */
  var KIND = {
    shell: {
      name: "exec.shell",
      tag: "local shell",
      glyph: '<svg class="xk-glyph" viewBox="0 0 14 14" aria-hidden="true">' +
        '<path class="xk-p1" d="M2.2 4.3 5.6 7 2.2 9.7" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round"/>' +
        '<rect class="xk-cur xk-p2" x="7.2" y="9.1" width="4.4" height="1.5" rx="0.4" fill="currentColor"/>' +
        "</svg>"
    },
    locked: {
      name: "exec.locked",
      tag: "local lane",
      glyph: '<svg class="xk-glyph" viewBox="0 0 14 14" aria-hidden="true">' +
        '<path class="xk-p1" d="M4.8 6.2V4.6a2.2 2.2 0 0 1 4.4 0v1.6" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>' +
        '<rect class="xk-p1" x="3.4" y="6.2" width="7.2" height="5.2" rx="1.35" fill="none" stroke="currentColor" stroke-width="1.4"/>' +
        '<rect class="xk-cur xk-p2" x="6.25" y="7.9" width="1.5" height="1.8" rx="0.45" fill="currentColor"/>' +
        "</svg>"
    },
    ssh: {
      name: "exec.locked",
      tag: "ssh",
      glyph: '<svg class="xk-glyph" viewBox="0 0 14 14" aria-hidden="true">' +
        '<path class="xk-p1" d="M1.8 4.4 4.7 7 1.8 9.6" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/>' +
        '<path class="xk-p1b" d="M5.1 4.4 8 7 5.1 9.6" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/>' +
        '<circle class="xk-cur xk-p2" cx="10.7" cy="7" r="1.2" fill="currentColor"/>' +
        "</svg>"
    }
  };

  var ANIMS = [
    { id: "cursor-blink", label: "Binary Cursor Blink", ko: "바이너리 커서 깜빡임 · 1.06s steps(1)", def: true },
    { id: "pixel-march", label: "Micro Scan Bar", ko: "하단 2px 스캔 픽셀 · 1.2s steps(1)" },
    { id: "chevron-tick", label: "Prompt-Tick", ko: "프롬프트 틱 · 1.0s 2-level ink" },
    { id: "steady-pip", label: "Binary Corner Pip", ko: "정적 심볼 + 이진 상태 픽셀 · 1.1s" }
  ];

  var SURFACES = [
    { id: "tonal-match", label: "Flat Tonal Match", ko: "플랫 토널 매치 · 무테 소프트 필", def: true },
    { id: "recessed-cell", label: "Recessed Flat Cell", ko: "플랫 리세스 셀 · 단차 톤 다운" },
    { id: "ghost-grid", label: "Borderless Ghost", ko: "보더리스 고스트 · 투명 그리드 셀" }
  ];

  var $ = function (id) { return document.getElementById(id); };
  var S = {
    tree: null, jobs: [], now: Date.now(),
    popup: false, focus: null, active: "",
    seen: {}, loaded: false, error: null,
    hoverKey: "", scheduled: 0, lastSig: "",
    anim: "cursor-blink", surface: "tonal-match", paused: false
  };
  var edges = [], registry = {};

  function p2(n) { return (n < 10 ? "0" : "") + n; }
  function fmt(ms) {
    var s = Math.max(0, Math.floor(ms / 1000)), m = Math.floor(s / 60), h = Math.floor(m / 60);
    return h ? h + ":" + p2(m % 60) + ":" + p2(s % 60) : m + ":" + p2(s % 60);
  }
  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function elapsed(j) { return S.now - j.startedAt; }
  function hostLabel(j) { return j.kind === "ssh" ? "ssh " + j.host : j.kind === "locked" ? "lane " + j.lane : "local"; }
  function agentById(id) {
    var f = null;
    (function walk(a) { a.forEach(function (n) { if (n.id === id) f = n; walk(n.children || []); }); })(S.tree ? S.tree.roots : []);
    return f;
  }
  function ownerLabel(id) { if (id === "lead") return "lead"; var a = agentById(id); return a ? a.label : id; }
  function ownerHarness(id) { if (id === "lead") return "claude"; var a = agentById(id); return a ? a.harness : "claude"; }
  function hbMini(h) {
    var s = el("span", "hb-mini", HARNESS[h].l);
    s.style.background = HARNESS[h].bg;
    s.style.color = HARNESS[h].fg;
    return s;
  }

  /* ---- Authentic Agent tier insignia + ring SVG (dashboard-hud.js) ---- */
  function star4(cx, cy, r) {
    var k = r * .3;
    return "M" + cx + " " + (cy - r) + "L" + (cx + k) + " " + (cy - k) + "L" + (cx + r) + " " + cy + "L" + (cx + k) + " " + (cy + k) +
      "L" + cx + " " + (cy + r) + "L" + (cx - k) + " " + (cy + k) + "L" + (cx - r) + " " + cy + "L" + (cx - k) + " " + (cy - k) + "Z";
  }
  function tierSvg(rank) {
    var r = ({ small: "s", medium: "m", large: "l", xlarge: "x" })[rank] || "u";
    var COL = { s: "#b9c0cb", m: "#6cbcf5", l: "#f2bb4a" }, G = "#ffd36b", c = COL[r];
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
    rect.setAttribute("class", "ws-ring-trk"); rect.setAttribute("x", ".75"); rect.setAttribute("y", ".75");
    rect.setAttribute("width", "22.5"); rect.setAttribute("height", "22.5"); rect.setAttribute("rx", "6.25"); rect.setAttribute("pathLength", "80");
    svg.appendChild(rect); host.appendChild(svg);
    if (active) ["ws-ring-tail", "ws-ring-head"].forEach(function (c) { var m = el("span", "ws-ring-mask"), a = el("span", c); m.appendChild(a); host.appendChild(m); });
    var h = 0; for (var i = 0; i < phaseKey.length; i++) h = (h * 31 + phaseKey.charCodeAt(i)) % 1000;
    host.style.setProperty("--ws-phase", "-" + Math.round(h) + "ms");
  }
  function queuedRingSvg() {
    var svg = document.createElementNS(SVGNS, "svg"), rect = document.createElementNS(SVGNS, "rect");
    svg.setAttribute("class", "xk-qring"); svg.setAttribute("viewBox", "0 0 24 24"); svg.setAttribute("aria-hidden", "true");
    rect.setAttribute("x", ".75"); rect.setAttribute("y", ".75");
    rect.setAttribute("width", "22.5"); rect.setAttribute("height", "22.5"); rect.setAttribute("rx", "6.25"); rect.setAttribute("pathLength", "80");
    svg.appendChild(rect);
    return svg;
  }

  /* ---- Grouping: >=1m exec jobs per owner+kind ---- */
  function visibleGroups() {
    var by = {}, order = [];
    S.jobs.forEach(function (j) {
      if (elapsed(j) < MIN) return;
      var k = j.owner + "|" + j.kind;
      if (!by[k]) { by[k] = { key: k, owner: j.owner, kind: j.kind, jobs: [] }; order.push(k); }
      by[k].jobs.push(j);
    });
    return order.map(function (k) {
      var g = by[k];
      g.jobs.sort(function (a, b) { return a.startedAt - b.startedAt; });
      g.state = g.jobs.some(function (j) { return j.state === "running"; }) ? "running" : "queued";
      return g;
    });
  }
  function groupsOf(groups, owner) { return groups.filter(function (g) { return g.owner === owner; }); }

  /* ---- Uniform 24x24px Agent & Exec badge builders ---- */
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

  function makeExecBadge(o) {
    var n = o.n || 1, wrap = el("div", "tree-node"), slot = el("div", "node-slot");
    slot.setAttribute("data-xk", o.kind);
    slot.setAttribute("data-xk-state", o.state);
    if (o.enter) slot.classList.add("xk-enter");
    if (n > 1) slot.classList.add("xk-stack");

    var btn = el(o.id ? "button" : "span", "hud-node xk");
    if (o.id) { btn.type = "button"; btn.setAttribute("data-id", o.id); }
    btn.setAttribute("data-state", o.state);
    btn.setAttribute("data-kind", o.kind);
    btn.setAttribute("aria-label", o.label);

    if (o.state === "queued") btn.appendChild(queuedRingSvg());
    btn.insertAdjacentHTML("beforeend", KIND[o.kind].glyph);

    var scan = el("span", "xk-scan");
    scan.setAttribute("aria-hidden", "true");
    scan.innerHTML = "<i></i><i></i><i></i>";
    btn.appendChild(scan);

    var pip = el("span", "xk-pip");
    pip.setAttribute("aria-hidden", "true");
    btn.appendChild(pip);

    if (n > 1) {
      var cnt = el("span", "xk-n", "×" + n);
      cnt.setAttribute("aria-hidden", "true");
      btn.appendChild(cnt);
    }

    slot.appendChild(btn);
    wrap.appendChild(slot);
    return { wrap: wrap, btn: btn };
  }

  function buildExec(g) {
    var id = "x:" + g.key, n = g.jobs.length;
    var b = makeExecBadge({
      id: id, kind: g.kind, state: g.state, n: n, enter: !S.seen[id],
      label: ownerLabel(g.owner) + " · " + KIND[g.kind].name + " " + KIND[g.kind].tag + (n > 1 ? " ×" + n : "") + " (" + g.state + ")"
    });
    if (S.active === id) b.btn.classList.add("is-active");
    registry[id] = { type: "exec", el: b.btn, group: g };
    S.seen[id] = true;
    return b.wrap;
  }

  function renderTree() {
    var roots = $("hud-roots"), groups = visibleGroups();
    roots.textContent = ""; registry = {}; edges = [];
    function add(parent, nodes, pid) {
      nodes.forEach(function (n) {
        var w = buildAgent(n); parent.appendChild(w); if (pid) edges.push([pid, n.id]);
        var kids = n.children || [], xs = groupsOf(groups, n.id);
        if (kids.length || xs.length) {
          var k = el("div", "tree-kids"); w.appendChild(k);
          add(k, kids, n.id);
          xs.forEach(function (g) { k.appendChild(buildExec(g)); edges.push([n.id, "x:" + g.key]); });
        }
      });
    }
    groupsOf(groups, "lead").forEach(function (g) { roots.appendChild(buildExec(g)); });
    add(roots, S.tree.roots, "");
    if (S.tree.folded > 0) {
      var f = el("button", "hud-folded", "+" + S.tree.folded);
      f.type = "button"; f.setAttribute("aria-label", S.tree.folded + " more agents folded");
      roots.appendChild(f);
    }
    S.lastSig = sigOf(groups);
    scheduleLines();
  }
  function sigOf(groups) {
    return groups.map(function (g) { return g.key + ":" + g.jobs.map(function (j) { return j.id + j.state; }).join(","); }).join("|");
  }

  function scheduleLines() {
    if (S.scheduled) return;
    S.scheduled = requestAnimationFrame(function () { S.scheduled = 0; drawLines(); });
  }
  function drawLines() {
    var canvas = $("hud-canvas"), svg = $("hud-lines"), c = canvas.getBoundingClientRect();
    if (!c.width) return;
    svg.setAttribute("viewBox", "0 0 " + c.width + " " + c.height);
    svg.setAttribute("width", c.width); svg.setAttribute("height", c.height);
    var by = {}, order = [], parts = [];
    edges.forEach(function (e) { if (!by[e[0]]) { by[e[0]] = []; order.push(e[0]); } by[e[0]].push(e[1]); });
    order.forEach(function (pid) {
      var pe = registry[pid]; if (!pe) return;
      var pr = pe.el.getBoundingClientRect();
      var px = Math.round(pr.left - c.left + pr.width / 2) + .5, py = Math.round(pr.bottom - c.top), co = [];
      by[pid].forEach(function (cid) {
        var ce = registry[cid]; if (!ce) return;
        var r = ce.el.getBoundingClientRect();
        co.push({ cx: Math.round(r.left - c.left + r.width / 2) + .5, cy: Math.round(r.top - c.top) });
      });
      if (!co.length) return;
      var minCy = Math.min.apply(null, co.map(function (x) { return x.cy; }));
      var midY = Math.round((py + minCy) / 2) + .5;
      if (co.length === 1) {
        var c0 = co[0];
        parts.push(Math.abs(px - c0.cx) < 1 ? "M" + px + "," + py + "V" + c0.cy : "M" + px + "," + py + "V" + midY + "H" + c0.cx + "V" + c0.cy);
      } else {
        var xs = co.map(function (x) { return x.cx; });
        parts.push("M" + px + "," + py + "V" + midY);
        parts.push("M" + Math.min.apply(null, xs) + "," + midY + "H" + Math.max.apply(null, xs));
        co.forEach(function (x) { parts.push("M" + x.cx + "," + midY + "V" + x.cy); });
      }
    });
    svg.textContent = "";
    if (parts.length) {
      var path = document.createElementNS(SVGNS, "path");
      path.setAttribute("d", parts.join(" "));
      svg.appendChild(path);
    }
  }

  /* ---- Comparison Strip (4 micro-motion rows + 3 flat surface rows at exact 1:1 24px scale) ---- */
  function agentRef(h) {
    var w = el("div", "tree-node"), s = el("div", "node-slot"), b = el("span", "hud-node");
    b.setAttribute("data-state", "tool"); b.setAttribute("aria-label", "Agent badge reference (24×24px)");
    var ring = el("span", "hud-ring"); ringInto(ring, false, "ref-" + h);
    var emb = el("span", "hud-emblem", HARNESS[h].l); emb.setAttribute("data-h", h);
    b.appendChild(ring); b.appendChild(emb); b.insertAdjacentHTML("beforeend", tierSvg("large"));
    s.appendChild(b); w.appendChild(s);
    return w;
  }

  function buildCmpTable(host, items, mode) {
    host.textContent = "";
    var head = el("div", "cmp-head");
    [mode === "anim" ? "Motion concept" : "Surface treatment", "Agent", "Running", "Stacked ×3", "Queued ≥1m", "Failed"].forEach(function (t) {
      head.appendChild(el("div", "", t));
    });
    host.appendChild(head);

    var cols = [
      { state: "running", kinds: ["shell", "locked", "ssh"], n: 1 },
      { state: "running", kinds: ["shell"], n: 3 },
      { state: "queued", kinds: ["locked"], n: 1 },
      { state: "failed", kinds: ["ssh"], n: 1 }
    ];
    items.forEach(function (item, idx) {
      var row = el("button", "cmp-row");
      row.type = "button";
      row.setAttribute("data-pick-mode", mode);
      row.setAttribute("data-pick-id", item.id);
      if (mode === "anim") row.setAttribute("data-anim", item.id);
      else row.setAttribute("data-surface", item.id);

      var lbl = el("div", "cmp-lbl");
      var strong = el("strong", "", item.label);
      if (item.def) strong.appendChild(el("span", "cmp-def", "Default"));
      lbl.appendChild(strong);
      lbl.appendChild(el("small", "", item.ko));
      row.appendChild(lbl);

      var agCell = el("div", "cmp-cell");
      agCell.appendChild(agentRef(idx % 2 === 0 ? "claude" : "codex"));
      row.appendChild(agCell);

      cols.forEach(function (c) {
        var cell = el("div", "cmp-cell");
        c.kinds.forEach(function (k) {
          cell.appendChild(makeExecBadge({
            kind: k, state: c.state, n: c.n,
            label: item.label + " " + k + " " + c.state + (c.n > 1 ? " ×" + c.n : "")
          }).wrap);
        });
        row.appendChild(cell);
      });
      host.appendChild(row);
    });
  }

  function renderStrip() {
    buildCmpTable($("cmp-anim"), ANIMS, "anim");
    buildCmpTable($("cmp-surf"), SURFACES, "surface");
    syncStrip();
  }
  function syncStrip() {
    document.querySelectorAll('#cmp-anim .cmp-row').forEach(function (r) {
      var on = r.getAttribute("data-pick-id") === S.anim;
      r.classList.toggle("is-on", on);
      r.setAttribute("aria-pressed", on ? "true" : "false");
    });
    document.querySelectorAll('#cmp-surf .cmp-row').forEach(function (r) {
      var on = r.getAttribute("data-pick-id") === S.surface;
      r.classList.toggle("is-on", on);
      r.setAttribute("aria-pressed", on ? "true" : "false");
    });
  }

  function setAnim(v) {
    if (!ANIMS.some(function (a) { return a.id === v; })) return;
    S.anim = v;
    document.documentElement.setAttribute("data-anim", v);
    document.querySelectorAll('[data-seg="anim"] button').forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-v") === v ? "true" : "false");
    });
    syncStrip();
  }
  function setSurface(v) {
    if (!SURFACES.some(function (s) { return s.id === v; })) return;
    S.surface = v;
    document.documentElement.setAttribute("data-surface", v);
    document.querySelectorAll('[data-seg="surface"] button').forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-v") === v ? "true" : "false");
    });
    syncStrip();
  }
  function setPaused(p) {
    S.paused = !!p;
    document.documentElement.setAttribute("data-play", S.paused ? "pause" : "run");
    var btn = $("play-toggle");
    btn.setAttribute("aria-pressed", S.paused ? "true" : "false");
    btn.textContent = S.paused ? "▶" : "⏸";
    btn.title = S.paused ? "Resume motion" : "Pause motion";
  }

  /* ---- Tooltip ---- */
  function showTip(id) {
    var tt = $("hud-tooltip"), ent = registry[id]; if (!ent) { hideTip(); return; }
    S.hoverKey = id; tt.textContent = "";
    var head = el("div", "tt-head");
    if (ent.type === "exec") {
      var g = ent.group, n = g.jobs.length, k = KIND[g.kind];
      var ico = el("span", "xl-emb"); ico.setAttribute("data-k", g.kind);
      ico.style.cssText = "width:18px;height:18px;border-radius:5px";
      ico.innerHTML = k.glyph; ico.firstChild.style.cssText = "width:12px;height:12px";
      head.appendChild(ico);
      head.appendChild(el("span", "tt-title", ownerLabel(g.owner) + " · " + (g.kind === "ssh" ? "ssh" : g.kind === "locked" ? "locked" : "shell") + (n > 1 ? " ×" + n : "")));
      head.appendChild(el("span", "tt-pill" + (g.state === "queued" ? " q" : ""), g.state));
      tt.appendChild(head);
      var meta = el("div", "tt-meta"), hosts = {};
      g.jobs.forEach(function (j) { hosts[hostLabel(j)] = 1; });
      meta.innerHTML = "<span><b>" + k.name + "</b> · " + k.tag + " · " + Object.keys(hosts).join(" · ") + "</span>";
      tt.appendChild(meta);
      var box = el("div", "tt-cmdbox");
      g.jobs.slice(0, 3).forEach(function (j) {
        var r = el("div", "tt-cmd");
        r.appendChild(el("span", "", j.cmd.length > 38 ? j.cmd.slice(0, 37) + "…" : j.cmd));
        var e = el("span", "e", (j.state === "queued" ? "queued " : "") + fmt(elapsed(j)));
        e.setAttribute("data-el", j.id); r.appendChild(e); box.appendChild(r);
      });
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
  function hideTip() {
    S.hoverKey = ""; $("hud-tooltip").hidden = true;
    Object.keys(registry).forEach(function (k) { registry[k].el.classList.remove("is-hovered"); });
  }

  /* ---- Bottom-right exec HUD chip & Exec List popup ---- */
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
        if (elapsed(j) < MIN) e.appendChild(el("small", "", "not in tree"));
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
    list.scrollTop = Math.max(0, row.offsetTop - (list.clientHeight - row.offsetHeight) / 2);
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

  /* ---- Data flow ---- */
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
    [["lead", "lead (root)"]].concat((function walk(a) { var o = []; a.forEach(function (n) { o.push([n.id, n.label]); o = o.concat(walk(n.children || [])); }); return o; })(S.tree.roots)).forEach(function (p) {
      var o = el("option", "", p[1]); o.value = p[0]; sel.appendChild(o);
    });
    sel.value = "a4";
  }

  /* ---- Events ---- */
  var roots = $("hud-roots");
  roots.addEventListener("mouseover", function (e) { var b = e.target.closest && e.target.closest(".hud-node"); if (b) showTip(b.getAttribute("data-id")); });
  roots.addEventListener("mouseout", function (e) { var b = e.target.closest && e.target.closest(".hud-node"); if (b && (!e.relatedTarget || !b.contains(e.relatedTarget))) hideTip(); });
  roots.addEventListener("focusin", function (e) { var b = e.target.closest && e.target.closest(".hud-node"); if (b) showTip(b.getAttribute("data-id")); });
  roots.addEventListener("focusout", hideTip);
  roots.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest(".hud-node.xk"); if (!b) return;
    var id = b.getAttribute("data-id"), ent = registry[id]; if (ent) openPopup(ent.group, id);
  });
  $("xchip").addEventListener("click", function () {
    if (S.popup && !S.focus) closePopup();
    else if (S.popup) { S.focus = null; S.active = ""; renderPopup(); syncActive(); }
    else openPopup(null, "");
  });
  $("xl-pop").addEventListener("click", function (e) {
    if (e.target.closest("#xl-close")) closePopup();
    else if (e.target.closest("#xl-clear")) { S.focus = null; S.active = ""; renderPopup(); syncActive(); }
    else if (e.target.closest("#xl-retry")) { S.error = null; S.loaded = false; renderPopup(); refresh(); }
  });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape" && S.popup) closePopup(); });
  document.addEventListener("mousedown", function (e) { if (S.popup && !e.target.closest("#xl-pop, #xchip, .hud-node.xk, .mc")) closePopup(); });
  window.addEventListener("resize", function () { scheduleLines(); });
  if (window.ResizeObserver) new ResizeObserver(function () { scheduleLines(); }).observe($("hud-canvas"));

  /* Controls */
  function seg(name, fn) {
    var box = document.querySelector('[data-seg="' + name + '"]');
    box.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      box.querySelectorAll("button").forEach(function (x) { x.setAttribute("aria-pressed", x === b ? "true" : "false"); });
      fn(b.getAttribute("data-v"));
    });
  }
  seg("anim", function (v) { setAnim(v); });
  seg("surface", function (v) { setSurface(v); });
  seg("theme", function (v) {
    if (v === "light") document.documentElement.setAttribute("data-theme", "light");
    else document.documentElement.removeAttribute("data-theme");
    scheduleLines();
  });
  $("play-toggle").addEventListener("click", function () { setPaused(!S.paused); });

  document.querySelector(".cmp-stack").addEventListener("click", function (e) {
    var row = e.target.closest(".cmp-row"); if (!row) return;
    var mode = row.getAttribute("data-pick-mode"), id = row.getAttribute("data-pick-id");
    if (mode === "anim") setAnim(id);
    else if (mode === "surface") setSurface(id);
  });

  $("sc-start").addEventListener("click", function () { MockApi.startJob($("sc-owner").value, $("sc-kind").value, 40); });
  $("sc-skip").addEventListener("click", function () { MockApi.skipToBoundary(); });
  $("sc-adv").addEventListener("click", function () { MockApi.advance(MIN); });
  $("sc-reset").addEventListener("click", function () { S.seen = {}; S.focus = null; S.active = ""; MockApi.reset(); });
  $("sc-fail").addEventListener("change", function (e) { MockApi.setFailing(e.target.checked); });
  $("mc-toggle").addEventListener("click", function () {
    var mc = $("mc"), c = mc.classList.toggle("collapsed");
    $("mc-toggle").setAttribute("aria-expanded", c ? "false" : "true");
    $("mc-caret").textContent = c ? "+" : "–";
  });
  MockApi.subscribe(function () { refresh(); });
  document.querySelectorAll(".legend .xl-emb").forEach(function (n) { n.innerHTML = KIND[n.getAttribute("data-k")].glyph; });

  /* URL hash presets for deep-linking / automated verification */
  var qs = location.hash || "";
  if (qs.indexOf("light") >= 0) {
    document.documentElement.setAttribute("data-theme", "light");
    document.querySelector('[data-seg="theme"] [data-v="light"]').click();
  }
  ANIMS.forEach(function (a) { if (qs.indexOf("anim=" + a.id) >= 0) setAnim(a.id); });
  SURFACES.forEach(function (s) { if (qs.indexOf("surface=" + s.id) >= 0) setSurface(s.id); });
  if (qs.indexOf("pause") >= 0) setPaused(true);

  renderStrip();
  refresh().then(function () { setInterval(tick, 1000); tick(); });
})();
