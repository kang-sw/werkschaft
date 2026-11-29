/* app.js — Tier Routing UX redesign (interactive mock).
 * UI + state only. All graph facts (edges, depth, per-size routes, validity,
 * inbound refs) come from MockTierApi (mock-api.js), mirroring the daemon.
 * Drag-validity is computed here from the described edges because it must be
 * synchronous while the pointer moves; the daemon still re-validates on preview/save.
 */
(function () {
  "use strict";

  const api = window.MockTierApi;
  const SIZES = api.SIZES, SHORT = api.SHORT;
  const MAX = api.MAX_HOPS;
  const PALETTE_HARNESSES = ["claude", "codex", "agy", "werk"]; // pi-rpc only shows when a stored route uses it
  const PROJECT_NAME = "devenv";

  const $ = function (id) { return document.getElementById(id); };
  function el(tag, cls, text) { const n = document.createElement(tag); if (cls) n.className = cls; if (text !== undefined) n.textContent = text; return n; }
  function btn(cls, text, fn, title) { const b = el("button", cls, text); b.type = "button"; if (fn) b.addEventListener("click", fn); if (title) { b.title = title; b.setAttribute("aria-label", title); } return b; }
  function clone(v) { return v === undefined ? undefined : JSON.parse(JSON.stringify(v)); }
  function canon(v) { if (Array.isArray(v)) return v.map(canon); if (v && typeof v === "object") { const o = {}; Object.keys(v).sort().forEach(function (k) { o[k] = canon(v[k]); }); return o; } return v; }
  function same(a, b) { return JSON.stringify(canon(a)) === JSON.stringify(canon(b)); }
  function decode(p) {
    if (!p) return { kind: "none", name: "", size: "*" };
    let i = p.indexOf(":"); if (i >= 0) return { kind: "node", name: p.slice(0, i), size: p.slice(i + 1) };
    i = p.indexOf("."); if (i >= 0) return { kind: "harness", name: p.slice(0, i), size: p.slice(i + 1) };
    return { kind: "bundle", name: p, size: "" };
  }
  function encode(t) { return t.kind === "node" ? t.name + ":" + (t.size || "*") : t.kind === "harness" ? t.name + "." + (t.size || "*") : t.kind === "bundle" ? t.name : ""; }
  const sh = function (s) { return s === "*" ? "*" : (SHORT[s] || s); };

  // ---------------------------------------------------------------- state
  const S = {
    scope: "project", caller: "agy", view: null, loading: true, loadError: "",
    scopes: {
      global: { saved: {}, revision: "", cur: {}, undo: [], label: "" },
      project: { saved: null, revision: "", cur: null, undo: [], label: "" }
    },
    hover: null, selected: null, drag: null, seq: 0, saving: false, groupInput: false,
    flash: "", mockOpen: false, bundleDraft: null
  };
  const sc = function () { return S.scopes[S.scope]; };

  // ---------------------------------------------------------------- routing value helpers
  function emptyRouting(r) { return !r || (!Object.keys(r.nodes || {}).length && !Object.keys(r.bundles || {}).length && !Object.keys(r.bare || {}).length); }
  function norm(r) { return emptyRouting(r) ? null : r; }
  function isDirty(scope) { const s = S.scopes[scope]; return !same(norm(s.cur), norm(s.saved)); }
  function flat(r) {
    const o = {};
    if (!r) return o;
    Object.keys(r.nodes || {}).forEach(function (n) {
      const own = r.nodes[n]; if (!Object.keys(own).length) o["n:" + n] = "{}";
      Object.keys(own).forEach(function (sel) { o["n:" + n + ":" + sel] = own[sel] || "(none)"; });
    });
    Object.keys(r.bundles || {}).forEach(function (b) { o["b:" + b] = JSON.stringify(r.bundles[b]); });
    Object.keys(r.bare || {}).forEach(function (s) { o["bare:" + s] = r.bare[s]; });
    return o;
  }
  function diffCount(a, b) {
    const fa = flat(a), fb = flat(b); let n = 0;
    Object.keys(fa).concat(Object.keys(fb)).filter(function (k, i, all) { return all.indexOf(k) === i; }).forEach(function (k) { if (fa[k] !== fb[k]) n++; });
    if (!a && b || a && !b) n = Math.max(n, 1);
    return n;
  }
  function defaultsOf(name) { const n = S.view && S.view.nodes.find(function (x) { return x.name === name; }); return n ? { d: n.defaults, user: n.kind === "user" } : { d: {}, user: true }; }
  function normalize(r) {
    r.nodes = r.nodes || {};
    Object.keys(r.nodes).forEach(function (name) {
      const info = defaultsOf(name), own = r.nodes[name];
      if (info.user) return;
      Object.keys(own).forEach(function (sel) { if (own[sel] === (info.d[sel] || "")) delete own[sel]; });
      if (!Object.keys(own).length) delete r.nodes[name];
    });
    if (!Object.keys(r.nodes).length) delete r.nodes;
    ["bundles", "bare"].forEach(function (k) { if (r[k] && !Object.keys(r[k]).length) delete r[k]; });
  }
  function ensureCur() {
    const s = sc();
    if (s.cur === null || s.cur === undefined) {
      // first edit in a project that inherits: copy the global graph (project replaces it wholesale)
      s.cur = clone(S.scopes.global.saved) || {};
      delete s.cur.bare;
    }
    return s.cur;
  }
  function edit(label, fn) {
    const s = sc();
    s.undo.push({ cur: clone(s.cur), label: s.label });
    const r = ensureCur();
    fn(r);
    // fn may add nodes; normalize needs the freshest view only for packaged defaults, which never change
    normalize(r);
    s.label = label;
    S.flash = label.split(" ")[0].replace(/[`]/g, "");
    refresh();
  }
  function setPtr(r, name, sel, ptr) { r.nodes = r.nodes || {}; r.nodes[name] = r.nodes[name] || {}; r.nodes[name][sel] = ptr; }
  function clearSel(r, name, sel) { if (r.nodes && r.nodes[name]) delete r.nodes[name][sel]; }

  // ---------------------------------------------------------------- data flow
  async function loadScope(scope) {
    const r = await api.getTierRouting({ scope: scope, harness: S.caller });
    if (!r.ok) throw new Error(r.error || r.code);
    const s = S.scopes[scope];
    s.saved = scope === "global" ? (r.json.stored || {}) : r.json.stored;
    s.revision = r.json.revision;
    return r.json;
  }
  async function init() {
    S.loading = true; S.loadError = ""; renderAll();
    try {
      await loadScope("global"); await loadScope("project");
      ["global", "project"].forEach(function (k) { const s = S.scopes[k]; s.cur = clone(s.saved); s.undo = []; s.label = ""; });
      await refresh(true);
    } catch (e) { S.loadError = String(e.message || e); S.loading = false; renderAll(); }
  }
  async function refresh(first) {
    const mine = ++S.seq, s = sc();
    const r = await api.previewTierRouting({ scope: S.scope, harness: S.caller, value: s.cur === undefined ? null : s.cur });
    if (mine !== S.seq) return;
    S.loading = false;
    if (!r.ok) { toast(r.error || r.code, "bad"); return; }
    S.view = r.json;
    if (S.selected && S.selected.type === "node" && !findNode(S.selected.name)) S.selected = null;
    if (!S.drag) renderAll();
  }
  async function save() {
    const s = sc(); if (S.saving) return;
    S.saving = true; renderDock();
    const value = emptyRouting(s.cur) ? null : clone(s.cur);
    const r = await api.setTierRouting({ scope: S.scope, value: value, revision: s.revision });
    S.saving = false;
    if (!r.ok) {
      toast(r.error || r.code, "bad");
      if (r.code === "stale_revision") { await loadScope(S.scope); toast("최신 리비전(" + s.revision + ")을 불러왔습니다. 변경을 검토하고 다시 저장하세요.", "warn"); }
      renderAll(); return;
    }
    s.saved = value; s.revision = r.json.revision; s.undo = []; s.label = "";
    toast("저장했습니다 · " + (S.scope === "global" ? "전역" : "프로젝트 " + PROJECT_NAME) + " " + s.revision, "ok");
    await refresh();
  }
  function undo() { const s = sc(); const u = s.undo.pop(); if (!u) return; s.cur = u.cur; s.label = u.label; refresh(); }
  function discard() { const s = sc(); if (!isDirty(S.scope)) return; s.undo.push({ cur: clone(s.cur), label: s.label }); s.cur = clone(s.saved); s.label = ""; refresh(); }
  function resetProject() { const s = S.scopes.project; if (s.cur === null) return; s.undo.push({ cur: clone(s.cur), label: s.label }); s.cur = null; s.label = "프로젝트 오버라이드 초기화"; S.selected = null; refresh(); }
  function setScope(scope) { if (S.scope === scope) return; S.scope = scope; S.selected = null; S.hover = null; refresh(); }
  function setCaller(h) { S.caller = h; refresh(); }

  // ---------------------------------------------------------------- view lookups
  function findNode(n) { return S.view && S.view.nodes.find(function (x) { return x.name === n; }); }
  function findBundle(n) { return S.view && S.view.bundles.find(function (x) { return x.name === n; }); }
  function edgeTargetId(e) { return e.kind === "node" ? "n:" + e.to : e.kind === "harness" ? "h:" + e.to : e.kind === "bundle" ? "b:" + e.to : "caller"; }
  function edgeClass(node, e) {
    if (e.kind === "caller") return "fall";
    if (e.selector !== "*") return "exc";
    if (e.kind === "bundle") return "bundle";
    if (node.overrides && Object.prototype.hasOwnProperty.call(node.overrides, e.selector)) return "user";
    return "default";
  }
  function callerLabel(size) { return S.caller + "." + (size || "*"); }
  function bindText(t) { return t && t.binding ? [t.binding.model, t.binding.effort].filter(Boolean).join(" / ") : ""; }

  // drop-validity (synchronous, from the described edges)
  function reachPath(from, to) {
    const prev = {}; const q = [from]; prev[from] = null;
    while (q.length) {
      const c = q.shift(); if (c === to) { const p = []; for (let x = c; x; x = prev[x]) p.unshift(x); return p; }
      (findNode(c).edges || []).forEach(function (e) { if (e.kind === "node" && !(e.to in prev)) { prev[e.to] = c; q.push(e.to); } });
    }
    return null;
  }
  function ancestorDepth(name, memo) {
    memo = memo || {}; if (name in memo) return memo[name];
    let d = 0; findNode(name).inbound.forEach(function (i) { d = Math.max(d, 1 + ancestorDepth(i.from, memo)); });
    return (memo[name] = d);
  }
  function nodeTargetCheck(src, target, selector) {
    if (src === target) return { ok: false, reason: "자기 자신에는 연결할 수 없습니다" };
    const path = reachPath(target, src);
    if (path) return { ok: false, reason: "순환: " + [src].concat(path).join(" → ") + (path.length ? "" : "") };
    const sn = findNode(src), tn = findNode(target);
    let other = 1;
    sn.edges.forEach(function (e) { if (e.selector !== (selector || "*") && e.kind === "node") other = Math.max(other, 1 + findNode(e.to).depth); });
    const total = ancestorDepth(src) + Math.max(1 + tn.depth, other);
    if (total > MAX) return { ok: false, reason: "깊이 " + total + "홉 > 최대 " + MAX + "홉" };
    return { ok: true };
  }
  function parseDrop(str) { const p = str.split(":"); return { kind: p[0], a: p[1], b: p[2] }; }
  // what a drop would store, and whether it is allowed
  function evalDrop(src, str) {
    const z = parseDrop(str);
    let ptr = "", text = "";
    if (z.kind === "node") ptr = z.a + ":*";
    else if (z.kind === "harness") ptr = z.a + "." + (z.b === "*" ? "*" : z.b);
    else if (z.kind === "bundle") ptr = z.a;
    if (z.kind === "caller") text = "호출자 기본 (" + callerLabel() + ")";
    else if (z.kind === "harness") text = z.b === "*" ? ptr + " · 요청한 크기 유지" : ptr + " · 크기 고정";
    else text = ptr;
    if (src.type === "bare") {
      if (z.kind === "node") return { ok: false, reason: "기본 티어는 노드를 가리킬 수 없습니다 (하네스·번들만)", ptr: ptr, text: text };
      if (z.kind === "harness" && z.b === "*") { ptr = z.a + ".*"; }
      return { ok: true, ptr: ptr, text: text };
    }
    if (z.kind === "node") { const c = nodeTargetCheck(src.name, z.a); return Object.assign({ ptr: ptr, text: text }, c); }
    return { ok: true, ptr: ptr, text: text };
  }

  // ---------------------------------------------------------------- layout
  function terminalIds(view) {
    const ids = ["caller"];
    const used = {};
    view.nodes.forEach(function (n) { n.edges.forEach(function (e) { if (e.kind === "harness") used[e.to] = true; }); });
    view.bare.forEach(function (b) { const d = decode(b.effective); if (d.kind === "harness") used[d.name] = true; });
    PALETTE_HARNESSES.concat(view.harnesses.filter(function (h) { return PALETTE_HARNESSES.indexOf(h) < 0 && used[h]; })).forEach(function (h) { ids.push("h:" + h); });
    view.bundles.forEach(function (b) { ids.push("b:" + b.name); });
    return ids;
  }
  function layout(view) {
    const terms = terminalIds(view), pos = {};
    terms.forEach(function (id, i) { pos[id] = (i + 0.5) / terms.length; });
    const max = view.nodes.reduce(function (m, n) { return Math.max(m, n.depth); }, 1);
    const idx = {}; view.nodes.forEach(function (n, i) { idx[n.name] = i; });
    const cols = [];
    for (let d = 1; d <= max; d++) {
      const list = view.nodes.filter(function (n) { return n.depth === d; }), score = {};
      list.forEach(function (n) {
        const ys = n.edges.map(function (e) { return pos[edgeTargetId(e)]; }).filter(function (y) { return y !== undefined; });
        score[n.name] = ys.length ? ys.reduce(function (a, b) { return a + b; }, 0) / ys.length : 0.5;
      });
      list.sort(function (a, b) {
        const ka = a.kind === "role" ? 1 : 0, kb = b.kind === "role" ? 1 : 0;
        return (Math.round(score[a.name] * 1000) - Math.round(score[b.name] * 1000)) || (ka - kb) || (idx[a.name] - idx[b.name]);
      });
      list.forEach(function (n, i) { pos["n:" + n.name] = (i + 0.5) / list.length; });
      cols[d] = list;
    }
    return { max: max, cols: cols, terms: terms };
  }

  // ---------------------------------------------------------------- render: header bars
  function renderAll() {
    renderMock(); renderScopeBar(); renderToolBar(); renderBody(); renderDock(); renderStatus();
  }
  function renderStatus() {
    const st = $("status"), v = S.view;
    if (!v) { st.textContent = ""; st.className = "status"; return; }
    const depth = v.nodes.reduce(function (m, n) { return Math.max(m, n.depth); }, 1);
    st.className = "status " + (v.error ? "bad" : "ok");
    st.textContent = v.error ? "사용할 수 없음: " + v.error : "DAG 유효 · 깊이 " + depth + " · 최대 " + v.max_hops + "홉";
  }
  function seg(items, value, onPick, label) {
    const g = el("div", "seg"); g.setAttribute("role", "group"); if (label) g.setAttribute("aria-label", label);
    items.forEach(function (it) {
      const b = btn("", "", function () { onPick(it.value); });
      b.append(el("span", "", it.label)); if (it.dot) b.append(el("i", "dot-dirty"));
      b.setAttribute("aria-pressed", String(it.value === value)); b.dataset.value = it.value; g.append(b);
    });
    return g;
  }
  function renderScopeBar() {
    const bar = $("scopeBar"); bar.replaceChildren();
    const g = el("div", "scope-box");
    g.append(el("span", "blbl", "범위"));
    g.append(seg([
      { value: "global", label: "전역", dot: isDirty("global") },
      { value: "project", label: "프로젝트 · " + PROJECT_NAME, dot: isDirty("project") }
    ], S.scope, setScope, "범위"));
    bar.append(g);
    const proj = S.scopes.project, overriding = proj.cur !== null;
    const v = S.view;
    if (S.scope === "project") {
      const b = el("span", "scope-badge " + (overriding ? "over" : "inh"));
      b.append(el("i"), el("span", "", overriding ? "프로젝트 오버라이드 중 — 전역 그래프를 통째로 대체" : "전역 상속 중 — 프로젝트 오버라이드 없음"));
      b.dataset.state = overriding ? "override" : "inherit";
      bar.append(b);
    } else {
      const b = el("span", "scope-badge glob");
      b.append(el("i"), el("span", "", "전역 · 모든 워크트리에 그래프 하나"));
      bar.append(b);
      if (proj.saved) { const n = el("span", "scope-badge over soft"); n.append(el("i"), el("span", "", PROJECT_NAME + " 프로젝트는 오버라이드로 이 그래프를 대체 중")); n.title = "프로젝트 오버라이드가 있으면 agent.spawn이 이 전역 그래프 대신 프로젝트 그래프를 씁니다."; bar.append(n); }
    }
    // precedence chain
    const pr = el("span", "prec"); pr.title = "해석 우선순위: 프로젝트 오버라이드가 있으면 전역을 통째로 대체합니다. 패키지 기본값(explore·implement·review)은 둘 다에 겹쳐 적용됩니다.";
    const activeProj = S.scope === "project" && overriding, activeGlob = !activeProj && (S.scope === "global" || !overriding);
    [["프로젝트", activeProj, false], ["전역", activeGlob, false], ["패키지 기본값", true, true]].forEach(function (c, i) {
      if (i) pr.append(el("span", "prec-arr", "›"));
      pr.append(el("span", "prec-step" + (c[1] ? " on" : "") + (c[2] ? " base" : ""), c[0]));
    });
    bar.append(pr);
    if (S.scope === "project") {
      const rb = btn("btn ghost reset-proj", "↺ 프로젝트 오버라이드 초기화 (전역 사용)", resetProject);
      rb.disabled = !overriding; rb.title = overriding ? "프로젝트 그래프를 지우고 전역 그래프를 그대로 씁니다. 저장 전까지 되돌릴 수 있습니다." : "이미 전역 그래프를 쓰는 중입니다.";
      bar.append(el("span", "sp"), rb);
    }
  }
  function renderToolBar() {
    const bar = $("toolBar"); bar.replaceChildren();
    if (S.groupInput) {
      const box = el("form", "grp-form");
      const inp = el("input", "inp mono"); inp.placeholder = "새 그룹 이름 (소문자·숫자·하이픈)"; inp.maxLength = 32; inp.setAttribute("aria-label", "새 그룹 이름");
      const err = el("span", "grp-err");
      const ok = btn("btn pri", "추가"), cancel = btn("btn ghost", "취소", function () { S.groupInput = false; renderToolBar(); });
      ok.type = "submit";
      box.append(inp, ok, cancel, err);
      box.addEventListener("submit", function (ev) {
        ev.preventDefault();
        const name = inp.value.trim();
        if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name)) { err.textContent = "소문자, 숫자, 하이픈만 쓸 수 있습니다."; return; }
        if (findNode(name) || findBundle(name)) { err.textContent = name + "은(는) 이미 노드 또는 번들입니다."; return; }
        S.groupInput = false;
        edit(name + " 그룹 추가", function (r) { setPtr(r, name, "__tmp", ""); delete r.nodes[name].__tmp; });
        S.selected = { type: "node", name: name };
      });
      bar.append(box); setTimeout(function () { inp.focus(); }, 0);
    } else {
      bar.append(btn("btn pri", "+ 그룹", function () { S.groupInput = true; renderToolBar(); }, "사용자 그룹 추가"));
    }
    const cb = el("div", "caller");
    cb.append(el("span", "blbl", "호출자 하네스"));
    cb.append(seg(api.HARNESSES.map(function (h) { return { value: h, label: h }; }), S.caller, setCaller, "호출자 하네스"));
    cb.title = "트레이스는 " + S.caller + "의 호출자 기준으로 계산됩니다. 포인터가 없는 노드는 해당 하네스로 넘어갑니다. (은퇴한 pi는 숨김)";
    bar.append(cb);
    const lg = el("div", "legend");
    [["default", "기본 포인터"], ["user", "내 포인터"], ["exc", "크기 예외"], ["bundle", "번들"], ["fall", "호출자로 넘김"]].forEach(function (p) {
      const i = el("span", "lg " + p[0]); i.append(el("i"), el("span", "", p[1])); lg.append(i);
    });
    bar.append(lg);
  }
  function renderMock() {
    const box = $("mockTools"); box.replaceChildren();
    const b = btn("btn ghost mock-btn", "목 설정", function () { S.mockOpen = !S.mockOpen; renderMock(); }, "목 전용: 지연·오류 시뮬레이션");
    b.setAttribute("aria-expanded", String(S.mockOpen)); box.append(b);
    if (!S.mockOpen) return;
    const pop = el("div", "pop mock-pop");
    const lat = el("select", "sel");
    [[0, "지연 없음"], [70, "지연 70ms"], [700, "지연 700ms"], [2500, "느린 응답 2.5s"]].forEach(function (o) { const op = el("option", "", o[1]); op.value = o[0]; lat.append(op); });
    lat.value = String(api.sim.latency); lat.addEventListener("change", function () { api.sim.latency = Number(lat.value); });
    function chk(label, key) { const l = el("label", "chk"); const c = el("input"); c.type = "checkbox"; c.checked = api.sim[key]; c.addEventListener("change", function () { api.sim[key] = c.checked; }); l.append(c, el("span", "", label)); return l; }
    pop.append(el("b", "", "목 전용 시뮬레이션"), lat, chk("다음 저장을 서버 오류로 실패", "failNextSave"), chk("다음 저장을 stale 리비전으로 거절", "staleNextSave"),
      btn("btn", "로딩 상태 다시 보기", function () { S.mockOpen = false; init(); }));
    box.append(pop);
  }

  // ---------------------------------------------------------------- render: body
  function renderBody() {
    const body = $("body"); body.replaceChildren();
    if (S.loading && !S.view) { const n = el("p", "note", "라우팅 그래프를 불러오는 중…"); n.setAttribute("role", "status"); body.append(skeleton(), n); return; }
    if (S.loadError) { const n = el("p", "note bad", "불러오지 못했습니다: " + S.loadError); n.setAttribute("role", "alert"); body.append(n, btn("btn", "다시 시도", init)); return; }
    const view = S.view, plan = layout(view);
    const wrap = el("div", "stage-wrap" + (S.selected ? " has-insp" : ""));
    const main = el("div", "main");
    if (S.scope === "project" && view.inherits) main.append(infoNote("프로젝트 오버라이드가 없어 전역 그래프를 그대로 쓰는 중입니다. 노드를 편집하면 전역 그래프를 복사해 프로젝트 오버라이드가 생성되고, 이후 전역 그래프를 대체합니다."));
    if (S.scope === "project") main.append(bareCard(view));
    const scroller = el("div", "gscroll"), frame = el("div", "frame"), grid = el("div", "graph");
    grid.style.gridTemplateColumns = (plan.max > 1 ? "minmax(0, 1fr) " : "") + "repeat(" + (plan.max > 1 ? plan.max - 1 : 1) + ", minmax(0, 1.08fr)) minmax(0, .95fr)";
    grid.style.minWidth = (plan.max * 160 + 220) + "px";
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg"); svg.setAttribute("class", "wires"); svg.setAttribute("aria-hidden", "true");
    for (let d = plan.max; d >= 0; d--) {
      const col = el("div", "col" + (d === 0 ? " pal" : "")); col.dataset.depth = String(d);
      const hd = el("div", "colhd");
      if (d === 0) hd.append(el("b", "", "깊이 0 · 종단"), el("span", "", String(plan.terms.length)));
      else hd.append(el("b", "", "깊이 " + d), el("span", "", plan.cols[d].length + "개"));
      col.append(hd);
      if (d === 0) paletteInto(col, view, plan);
      else {
        let prevKey = null;
        plan.cols[d].forEach(function (n) {
          const c = nodeCard(n), key = n.edges.filter(function (e) { return e.selector === "*"; }).map(edgeTargetId).join();
          if (prevKey !== null && key !== prevKey) c.classList.add("gap-top");
          prevKey = key; col.append(c);
        });
      }
      grid.append(col);
    }
    frame.append(svg, grid); scroller.append(frame); main.append(scroller);
    wrap.append(main);
    if (S.selected) wrap.append(inspector());
    body.append(wrap);
    requestAnimationFrame(function () { drawWires(); applyFocus(); flash(); });
    if (typeof ResizeObserver === "function") {
      if (S.ro) S.ro.disconnect();
      S.ro = new ResizeObserver(function () { requestAnimationFrame(drawWires); });
      S.ro.observe(grid);
    }
  }
  function skeleton() { const s = el("div", "skel"); for (let i = 0; i < 6; i++) s.append(el("i")); return s; }
  function infoNote(text) { const n = el("p", "note info", text); n.setAttribute("role", "status"); return n; }
  function flash() {
    if (!S.flash) return;
    const n = document.querySelector('[data-node="' + S.flash + '"]');
    if (n) { n.classList.remove("flash"); void n.offsetWidth; n.classList.add("flash"); }
    S.flash = "";
  }

  function ovChip(sel, e) {
    let t;
    if (e.kind === "caller") t = "호출자";
    else if (e.kind === "harness") t = e.size === "*" ? e.to + ".*" : (e.size === sel ? e.to : e.to + "." + sh(e.size));
    else t = e.to + (e.kind === "node" && e.size !== "*" ? ":" + sh(e.size) : "");
    return sh(sel) + "→" + t;
  }
  function nodeCard(n) {
    const isRole = n.kind === "role";
    const c = el("div", "node kind-" + n.kind + (n.overrides && Object.keys(n.overrides).length ? " over" : "") + (S.selected && S.selected.name === n.name ? " sel" : ""));
    c.dataset.node = n.name; c.dataset.id = "n:" + n.name; c.tabIndex = 0; c.setAttribute("role", "button");
    if (!isRole) c.dataset.drop = "node:" + n.name;
    c.setAttribute("aria-label", n.name);
    c.append(el("span", "dot"), el("b", "nm", n.name));
    if (isRole) c.append(el("span", "sz", SHORT[n.size]));
    else c.append(el("span", "tag" + (n.kind === "user" ? " mine" : ""), n.kind === "user" ? "내 것" : "그룹"));
    const exc = n.edges.filter(function (e) { return e.selector !== "*"; });
    if (exc.length) {
      if (exc.length > 1) c.classList.add("has-multi");
      const chips = el("span", "ovs" + (exc.length > 1 ? " multi" : ""));
      exc.forEach(function (e) { const ch = el("span", "ov", ovChip(e.selector, e)); ch.title = sh(e.selector) + " → " + (e.pointer || "호출자"); chips.append(ch); });
      c.append(chips);
    }
    if (!isRole && n.inbound.length) { const k = el("span", "cnt", String(n.inbound.length)); k.title = n.inbound.length + "곳에서 참조 중"; c.append(k); }
    const own = n.routes.find(function (r) { return r.size === (n.size || "large"); });
    if (own && own.terminal && own.terminal.kind === "harness" && S.view.unavailable && S.view.unavailable[own.terminal.harness]) c.classList.add("unavail");
    const p = el("span", "port"); p.dataset.port = "1"; p.title = "끌어서 대상에 연결"; c.append(p);
    return c;
  }

  // ---- bare card (project scope)
  function bareOptions(sel, size) {
    sel.replaceChildren();
    const o0 = el("option", "", "호출자 기본 (" + callerLabel(size) + ")"); o0.value = ""; sel.append(o0);
    api.HARNESSES.forEach(function (h) {
      if (api.HARNESSES.indexOf(h) > 3 && !(S.view.bare.some(function (b) { return decode(b.pointer).name === h; }))) return;
      const og = document.createElement("optgroup"); og.label = h;
      [["*", h + ".*  (요청한 크기 유지)"]].concat(SIZES.map(function (s) { return [s, h + "." + s]; })).forEach(function (p) { const o = el("option", "", p[1]); o.value = h + "." + p[0]; og.append(o); });
      sel.append(og);
    });
    if (S.view.bundles.length) {
      const og = document.createElement("optgroup"); og.label = "번들";
      S.view.bundles.forEach(function (b) { const o = el("option", "", b.name); o.value = b.name; og.append(o); });
      sel.append(og);
    }
  }
  function bareCard(view) {
    const card = el("div", "bare");
    const hd = el("div", "bare-hd");
    hd.append(el("b", "", "기본 티어"), el("code", "mono dim", "bare"), el("span", "tag proj", "프로젝트 전용"));
    const hint = el("span", "dim hint", "크기만 요청하고 포인터가 없을 때의 도착지 · 비우면 호출자 기본");
    hd.append(hint); card.append(hd);
    const rows = el("div", "bare-rows");
    view.bare.forEach(function (b) {
      const row = el("div", "brow" + (b.pointer ? " set" : "")); row.dataset.bare = b.size; row.dataset.id = "bare:" + b.size;
      row.append(el("span", "sz", SHORT[b.size]), el("span", "bn mono", b.size), el("span", "arr", "→"));
      const sel = el("select", "sel bsel mono"); sel.setAttribute("aria-label", b.size + " 기본 티어 대상");
      bareOptions(sel, b.size);
      if (b.pointer && !Array.from(sel.options).some(function (o) { return o.value === b.pointer; })) { const o = el("option", "", b.pointer); o.value = b.pointer; sel.append(o); }
      sel.value = b.pointer;
      sel.addEventListener("change", function () { setBare(b.size, sel.value); });
      row.append(sel);
      const res = el("span", "bres", b.pointer || b.effective ? bindText(b.terminal) : "호출자 기본 · " + bindText(b.terminal)); res.title = bindText(b.terminal);
      row.append(res);
      const x = btn("x", "×", function () { setBare(b.size, ""); }, b.size + "을(를) 호출자 기본으로 되돌리기");
      x.hidden = !b.pointer; row.append(x);
      const p = el("span", "port"); p.dataset.port = "1"; p.title = "끌어서 오른쪽 종단에 연결"; row.append(p);
      rows.append(row);
    });
    card.append(rows);
    return card;
  }
  function setBare(size, ptr) {
    edit("기본 티어 " + size + " → " + (ptr || "호출자 기본"), function (r) {
      r.bare = r.bare || {};
      if (ptr) r.bare[size] = ptr; else delete r.bare[size];
    });
  }

  // ---- palette (terminals)
  function usage(view) {
    const u = { caller: 0, harness: {}, bundle: {} };
    function addH(h, sel) { u.harness[h] = u.harness[h] || { total: 0 }; u.harness[h][sel] = (u.harness[h][sel] || 0) + 1; u.harness[h].total++; }
    view.nodes.forEach(function (n) {
      n.edges.forEach(function (e) {
        if (e.kind === "caller") u.caller++;
        else if (e.kind === "harness") addH(e.to, e.size === "*" ? "*" : e.size);
        else if (e.kind === "bundle") u.bundle[e.to] = (u.bundle[e.to] || 0) + 1;
      });
    });
    view.bare.forEach(function (b) {
      const d = decode(b.pointer);
      if (d.kind === "harness") addH(d.name, d.size === "*" ? "*" : d.size);
      else if (d.kind === "bundle") u.bundle[d.name] = (u.bundle[d.name] || 0) + 1;
    });
    return u;
  }
  function paletteInto(col, view, plan) {
    const u = usage(view);
    const caller = el("div", "term caller"); caller.dataset.id = "caller"; caller.dataset.drop = "caller";
    const th = el("div", "th"); th.append(el("b", "tn", "호출자 기본 (" + S.caller + ".*)"), el("span", "tcnt", String(u.caller)));
    caller.append(th);
    caller.title = "포인터를 비워 호출자 하네스(" + S.caller + ")의 기본 크기로 넘깁니다";
    col.append(caller);
    plan.terms.filter(function (id) { return id.indexOf("h:") === 0; }).forEach(function (id) {
      const h = id.slice(2), us = u.harness[h] || { total: 0 };
      const t = el("div", "term harness" + (us.total ? " used" : " unused")); t.dataset.id = id; t.dataset.drop = "harness:" + h + ":*";
      const head = el("div", "th"); head.append(el("i", "inport"), el("b", "tn mono", h));
      const star = el("span", "star" + (us["*"] ? " used" : ""), "*"); star.title = "요청한 크기를 그대로 유지";
      head.append(star, el("span", "tcnt", us.total ? String(us.total) : ""));
      t.append(head);
      const chips = el("div", "tchips");
      SIZES.forEach(function (s) { const c = el("span", "tchip" + (us[s] ? " used" : ""), SHORT[s]); c.dataset.drop = "harness:" + h + ":" + s; c.title = h + "." + s + " 로 고정"; chips.append(c); });
      t.append(chips); col.append(t);
    });
    col.append(el("div", "sublbl", "번들"));
    view.bundles.forEach(function (b) {
      const t = el("div", "term bundle" + (S.selected && S.selected.type === "bundle" && S.selected.name === b.name ? " sel" : "")); t.dataset.id = "b:" + b.name; t.dataset.drop = "bundle:" + b.name; t.dataset.bundle = b.name;
      t.tabIndex = 0; t.setAttribute("role", "button");
      t.append(el("b", "tn mono", b.name), el("span", "tsub mono", [b.harness, b.model, b.effort].filter(Boolean).join(" · ")), el("span", "tcnt", String(u.bundle[b.name] || 0)));
      col.append(t);
    });
    col.append(btn("btn ghost addb", "+ 번들 추가", function () { S.bundleDraft = { name: "", harness: "claude", model: "", effort: "" }; S.selected = { type: "newbundle" }; renderBody(); }));
  }

  // ---- wires
  function svgEl(tag) { return document.createElementNS("http://www.w3.org/2000/svg", tag); }
  function drawWires() {
    const grid = document.querySelector(".graph"); if (!grid || !S.view) return;
    const svg = grid.parentNode.querySelector(".wires");
    svg.setAttribute("width", "0"); svg.setAttribute("height", "0");
    const frame = grid.parentNode; const box = grid.getBoundingClientRect();
    svg.setAttribute("width", String(Math.ceil(box.width))); svg.setAttribute("height", String(Math.ceil(box.height)));
    svg.replaceChildren();
    const at = {};
    grid.querySelectorAll("[data-id]").forEach(function (n) {
      if (n.dataset.id.indexOf("bare:") === 0) return;
      const head = n.querySelector(".th"), r = n.getBoundingClientRect(), hr = head ? head.getBoundingClientRect() : r;
      at[n.dataset.id] = { left: r.left, right: r.right, y: hr.top + hr.height / 2 };
    });
    S.view.nodes.forEach(function (node) {
      const from = at["n:" + node.name]; if (!from) return;
      node.edges.forEach(function (e) {
        const tid = edgeTargetId(e), to = at[tid]; if (!to) return;
        const x1 = from.right - box.left, y1 = from.y - box.top, x2 = to.left - box.left, y2 = to.y - box.top;
        const dx = Math.max(24, (x2 - x1) / 2);
        const p = svgEl("path"); p.setAttribute("d", "M" + x1 + "," + y1 + " C" + (x1 + dx) + "," + y1 + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2);
        p.setAttribute("class", "wire " + edgeClass(node, e)); p.dataset.key = node.name + ">" + tid;
        svg.append(p);
        if (e.selector !== "*") {
          const t = svgEl("text"); t.setAttribute("x", String((x1 + x2) / 2)); t.setAttribute("y", String((y1 + y2) / 2 - 3)); t.setAttribute("class", "wlabel"); t.textContent = sh(e.selector); t.dataset.key = node.name + ">" + tid;
          svg.append(t);
        }
      });
    });
    frame.style.setProperty("--w", box.width + "px");
  }

  // ---- focus / trace
  function focusOf() { return S.hover || (S.selected && S.selected.type === "node" ? { type: "node", name: S.selected.name } : null); }
  function routesFor(f) {
    if (!f || !S.view) return [];
    if (f.type === "bare") { const b = S.view.bare.find(function (x) { return x.size === f.size; }); return b ? [{ bare: b, size: f.size, hops: [], terminal: b.terminal, token: "기본 티어:" + SHORT[f.size], via: "bare-row" }] : []; }
    const n = findNode(f.name); if (!n || !n.routes.length) return [];
    return n.size ? n.routes.filter(function (r) { return r.size === n.size; }) : n.routes;
  }
  function termId(t) { return !t ? "" : t.kind === "caller" ? "caller" : t.kind === "bundle" ? "b:" + t.bundle : "h:" + t.harness; }
  function litFor(f) {
    const lit = { ids: {}, keys: {} };
    routesFor(f).forEach(function (rt) {
      (rt.hops || []).forEach(function (h) {
        lit.ids["n:" + h.from] = true;
        const d = decode(h.pointer);
        if (h.via === "pointer") { const tid = d.kind === "node" ? "n:" + d.name : d.kind === "harness" ? "h:" + d.name : "b:" + d.name; lit.keys[h.from + ">" + tid] = true; lit.ids[tid] = true; }
        else { lit.keys[h.from + ">caller"] = true; lit.ids.caller = rt.via === "caller"; if (rt.via === "bare") lit.ids["bare:" + rt.size] = true; }
      });
      if (rt.terminal) lit.ids[termId(rt.terminal)] = true;
      if (rt.bare) lit.ids["bare:" + rt.size] = true;
    });
    return lit;
  }
  function applyFocus() {
    const grid = document.querySelector(".stage-wrap"); if (!grid) return;
    const f = S.hover, lit = litFor(f);
    grid.classList.toggle("focusing", !!f);
    grid.querySelectorAll("[data-id]").forEach(function (n) { n.classList.toggle("lit", !!f && !!lit.ids[n.dataset.id]); });
    grid.querySelectorAll(".wire, .wlabel").forEach(function (w) { w.classList.toggle("lit", !!f && !!lit.keys[w.dataset.key]); });
    renderTrace();
  }
  function routeChain(rt) {
    const w = el("span", "route");
    function hop(text, cls) { const c = el("code", "hop" + (cls ? " " + cls : ""), text); w.append(c); return c; }
    function arrow() { w.append(el("span", "arrow", "→")); }
    if (rt.error) { hop(rt.token || "", ""); arrow(); w.append(el("span", "err", rt.error)); return w; }
    hop(rt.token, "start");
    (rt.hops || []).forEach(function (h) {
      arrow();
      if (h.via === "caller") hop("호출자 · " + h.to, "fall");
      else if (h.via === "bare") { hop("기본 티어 · " + sh(rt.size === undefined ? "" : h.pointer.split(":")[1]), "bare"); arrow(); hop(rt.terminal.kind === "bundle" ? rt.terminal.bundle : rt.terminal.harness + "." + rt.terminal.size, "end"); }
      else if (decode(h.pointer).kind === "node") hop(h.pointer, "");
      else hop(h.to, "end");
    });
    if (rt.via === "bare-row") { arrow(); hop(rt.terminal.kind === "bundle" ? rt.terminal.bundle : rt.terminal.harness + "." + rt.terminal.size, rt.terminal.kind === "caller" ? "fall" : "end"); }
    if (rt.terminal) w.append(el("span", "binding", "(" + (bindText(rt.terminal) || "모델 미지정") + ")"));
    return w;
  }
  function traceLines(f) { const wrap = el("div", "tlines"); routesFor(f).forEach(function (rt) { wrap.append(el("div", "tline", "")); wrap.lastChild.append(routeChain(rt)); }); return wrap; }
  function renderTrace() {
    const t = $("dock").querySelector(".trace"); if (!t) return;
    t.replaceChildren();
    t.append(el("span", "tlbl", "트레이스(호출자 " + S.caller + "):"));
    const f = focusOf();
    if (!f || !routesFor(f).length) { t.append(el("span", "hint", S.view && S.view.error ? "그래프가 유효하지 않아 트레이스를 계산할 수 없습니다." : "노드에 마우스를 올리거나 선택하면 트레이스를 볼 수 있습니다.")); return; }
    t.append(traceLines(f));
  }
  function renderDock() {
    const d = $("dock"); d.replaceChildren();
    const trace = el("div", "trace"); d.append(trace);
    const s = sc(), dirty = isDirty(S.scope), n = diffCount(norm(s.cur), norm(s.saved));
    const bar = el("div", "dirty" + (dirty ? " on" : ""));
    const info = el("span", "dinfo");
    if (dirty) { info.append(el("i", "pulse"), el("b", "", "변경 " + n + "건"), el("span", "dim dl", s.label ? " · " + s.label : "")); }
    else info.append(el("span", "dim", "저장됨 · " + (S.scope === "global" ? "전역" : "프로젝트 " + PROJECT_NAME) + " · 리비전 " + (s.revision || "…")));
    bar.append(info, el("span", "sp"));
    const u = btn("btn ghost", "↶ 되돌리기" + (s.undo.length ? " (" + s.undo.length + ")" : ""), undo, "마지막 변경 되돌리기 (Ctrl/⌘+Z)"); u.disabled = !s.undo.length;
    const r = btn("btn ghost", "초기화", discard, "저장하지 않은 변경을 모두 버립니다"); r.disabled = !dirty;
    const sv = btn("btn pri", S.saving ? "저장 중…" : "저장", save); sv.disabled = !dirty || S.saving || !!(S.view && S.view.error);
    if (S.view && S.view.error && dirty) sv.title = "유효하지 않은 그래프는 저장할 수 없습니다";
    bar.append(u, r, sv); d.append(bar);
    renderTrace();
    document.documentElement.style.setProperty("--dock-h", d.offsetHeight + "px");
  }

  // ---------------------------------------------------------------- inspector
  function inspector() {
    const box = el("aside", "insp"); box.setAttribute("aria-label", "인스펙터");
    const hd = el("div", "insp-hd");
    const x = btn("x close", "×", closeInspector, "닫기 (Esc)");
    if (S.selected.type === "node") {
      const n = findNode(S.selected.name); if (!n) { return box; }
      hd.append(el("b", "mono iname", n.name), el("span", "tag" + (n.kind === "user" ? " mine" : ""), n.kind === "role" ? "플레이북" : n.kind === "user" ? "내 것" : "그룹"));
      if (n.size) hd.append(el("span", "sz", SHORT[n.size]));
      hd.append(el("span", "sp"), x); box.append(hd);
      const bodyEl = el("div", "insp-body");
      if (n.defaults["*"]) bodyEl.append(el("p", "hint", "기본 제공값: " + n.defaults["*"] + (n.size ? " · 요청 크기 " + SHORT[n.size] : "")));
      bodyEl.append(sectionLabel("기본 포인터 (*)"));
      bodyEl.append(pointerRow(n, "*", true));
      const eh = el("div", "sect-hd"); eh.append(el("b", "", "크기별 예외"), el("span", "dim", "비워 두면 기본 포인터를 따릅니다")); bodyEl.append(eh);
      SIZES.forEach(function (s) { const row = el("div", "erow"); row.append(el("span", "sz big", SHORT[s])); row.append(pointerRow(n, s, false)); bodyEl.append(row); });
      const tb = el("div", "itrace"); tb.append(el("b", "", "실시간 트레이스(호출자 " + S.caller + ")"));
      const rs = n.size ? n.routes.filter(function (r) { return r.size === n.size; }) : n.routes;
      const lines = el("div", "tlines"); rs.forEach(function (rt) { const l = el("div", "tline"); l.append(routeChain(rt)); lines.append(l); }); tb.append(lines); bodyEl.append(tb);
      if (n.inbound.length) bodyEl.append(el("p", "hint", n.inbound.map(function (i) { return i.from + (i.selector !== "*" ? "·" + sh(i.selector) : ""); }).join(", ") + "에서 참조 중"));
      box.append(bodyEl);
      const foot = el("div", "insp-foot");
      if (n.kind !== "user" && n.overrides && Object.keys(n.overrides).length) foot.append(btn("btn", "↺ 기본값으로 되돌리기", function () { edit(n.name + " 기본값 복원", function (r) { delete r.nodes[n.name]; }); }));
      if (n.kind === "user") {
        const del = btn("btn danger", "삭제", function () {
          if (n.inbound.length) { toast(n.name + "은(는) 아직 " + n.inbound.map(function (i) { return i.from; }).join(", ") + "에서 참조 중입니다. 먼저 해당 포인터를 바꾸세요.", "bad"); return; }
          S.selected = null; edit(n.name + " 삭제", function (r) { delete r.nodes[n.name]; });
        });
        foot.append(del);
      }
      box.append(foot);
    } else if (S.selected.type === "bundle" || S.selected.type === "newbundle") {
      const isNew = S.selected.type === "newbundle";
      const b = isNew ? S.bundleDraft : findBundle(S.selected.name); if (!b) return box;
      hd.append(el("b", "iname", isNew ? "새 번들" : "번들 편집 · " + b.name), el("span", "tag bundle", "번들"), el("span", "sp"), x); box.append(hd);
      const bodyEl = el("div", "insp-body");
      const name = el("input", "inp mono"); name.value = b.name; name.disabled = !isNew; name.placeholder = "이름 (소문자·숫자·하이픈)";
      const harness = el("select", "sel mono"); api.HARNESSES.forEach(function (h) { const o = el("option", "", h); o.value = h; harness.append(o); }); harness.value = b.harness;
      const model = el("input", "inp mono"); model.value = b.model; model.placeholder = "예: opus-5.5";
      const effort = el("input", "inp mono"); effort.value = b.effort || ""; effort.placeholder = "예: high";
      [["이름", name], ["하네스", harness], ["모델", model], ["노력도 (선택)", effort]].forEach(function (p) { const f = el("label", "field"); f.append(el("span", "flbl", p[0]), p[1]); bodyEl.append(f); });
      const err = el("p", "ierr"); err.hidden = true; bodyEl.append(err);
      if (!isNew && b.inbound.length) bodyEl.append(el("p", "hint", b.inbound.map(function (i) { return i.from; }).join(", ") + "에서 참조 중"));
      box.append(bodyEl);
      const foot = el("div", "insp-foot");
      function value() { const v = { harness: harness.value, model: model.value.trim() }; if (effort.value.trim()) v.effort = effort.value.trim(); return v; }
      if (isNew) {
        foot.append(btn("btn pri", "번들 추가", function () {
          const nm = name.value.trim();
          if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(nm)) { err.textContent = "이름은 소문자, 숫자, 하이픈만 쓸 수 있습니다."; err.hidden = false; return; }
          if (findNode(nm) || findBundle(nm)) { err.textContent = nm + "은(는) 이미 노드 또는 번들입니다."; err.hidden = false; return; }
          if (!model.value.trim()) { err.textContent = "모델을 입력하세요."; err.hidden = false; return; }
          const v = value(); S.selected = { type: "bundle", name: nm };
          edit(nm + " 번들 추가", function (r) { r.bundles = r.bundles || {}; r.bundles[nm] = v; });
        }));
      } else {
        [harness, model, effort].forEach(function (c) { c.addEventListener("change", function () { const v = value(); edit(b.name + " 번들 수정", function (r) { r.bundles[b.name] = v; }); }); });
        foot.append(btn("btn danger", "삭제", function () {
          if (b.inbound.length) { err.textContent = "아직 " + b.inbound.map(function (i) { return i.from; }).join(", ") + "에서 참조 중입니다. 먼저 해당 포인터를 다른 곳으로 바꾸세요."; err.hidden = false; return; }
          S.selected = null; edit(b.name + " 번들 삭제", function (r) { delete r.bundles[b.name]; });
        }));
      }
      box.append(foot);
    }
    return box;
  }
  function sectionLabel(t) { return el("div", "sect-lbl", t); }
  // one pointer editor: a target select and (for node/harness) a size select
  function pointerRow(n, sel, primary) {
    const cur = n.pointers[sel] !== undefined ? n.pointers[sel] : (sel === "*" ? "" : null);
    const hasOwnNone = n.overrides && n.overrides[sel] === "";
    const d = cur === null ? { kind: "inherit", name: "", size: "*" } : decode(cur);
    const row = el("div", "prow");
    const tgt = el("select", "sel mono"); tgt.setAttribute("aria-label", (sel === "*" ? "기본" : sh(sel)) + " 포인터 대상");
    if (primary) { const o = el("option", "", "없음 · 호출자 (" + callerLabel() + ")"); o.value = "none:"; tgt.append(o); }
    else { const o = el("option", "", "— 기본 포인터 따름"); o.value = "inherit:"; tgt.append(o); const o2 = el("option", "", "없음 · 호출자 기본"); o2.value = "none:"; tgt.append(o2); }
    const og1 = document.createElement("optgroup"); og1.label = "노드";
    S.view.nodes.filter(function (x) { return x.kind !== "role" && x.name !== n.name; }).forEach(function (x) {
      const chk = nodeTargetCheck(n.name, x.name, sel), o = el("option", "", x.name + (chk.ok ? "" : "  ✕ " + chk.reason.split(":")[0]));
      o.value = "node:" + x.name; o.disabled = !chk.ok; if (!chk.ok) o.title = chk.reason; og1.append(o);
    });
    if (og1.children.length) tgt.append(og1);
    const og2 = document.createElement("optgroup"); og2.label = "하네스 슬롯";
    api.HARNESSES.filter(function (h) { return PALETTE_HARNESSES.indexOf(h) >= 0 || (d.kind === "harness" && d.name === h); }).forEach(function (h) { const o = el("option", "", h); o.value = "harness:" + h; og2.append(o); });
    tgt.append(og2);
    if (S.view.bundles.length) { const og3 = document.createElement("optgroup"); og3.label = "번들"; S.view.bundles.forEach(function (b) { const o = el("option", "", b.name); o.value = "bundle:" + b.name; og3.append(o); }); tgt.append(og3); }
    const szs = el("select", "sel mono sizesel"); szs.setAttribute("aria-label", "크기 모드");
    [["*", "* (요청 크기)"]].concat(SIZES.map(function (s) { return [s, s]; })).forEach(function (p) { const o = el("option", "", p[1]); o.value = p[0]; szs.append(o); });
    const want = d.kind === "inherit" ? "inherit:" : d.kind === "none" ? "none:" : d.kind + ":" + d.name;
    tgt.value = want; szs.value = d.size && d.size !== "" ? d.size : "*";
    function syncSz() { const k = tgt.value.split(":")[0]; szs.disabled = k === "none" || k === "inherit" || k === "bundle"; }
    syncSz();
    function commit() {
      syncSz();
      const k = tgt.value.split(":")[0], nm = tgt.value.slice(k.length + 1);
      const label = n.name + (sel === "*" ? "" : " " + sh(sel));
      if (k === "inherit") edit(label + " → 기본 포인터 따름", function (r) { clearSel(r, n.name, sel); });
      else if (k === "none") edit(label + " → 호출자 기본", function (r) { setPtr(r, n.name, sel, ""); });
      else { const ptr = encode({ kind: k, name: nm, size: szs.value }); edit(label + " → " + ptr, function (r) { setPtr(r, n.name, sel, ptr); }); }
    }
    tgt.addEventListener("change", commit); szs.addEventListener("change", commit);
    row.append(tgt, szs);
    void hasOwnNone;
    return row;
  }
  function closeInspector() { S.selected = null; S.bundleDraft = null; renderBody(); renderDock(); }

  // ---------------------------------------------------------------- drag & drop
  const body = $("body");
  let pend = null;
  body.addEventListener("pointerdown", function (e) {
    if (e.button !== 0 || S.drag) return;
    if (e.target.closest("select, option, input, button, .insp, a")) return;
    const port = e.target.closest("[data-port]"), node = e.target.closest("[data-node]"), row = e.target.closest("[data-bare]");
    let src = null;
    if (node && node.dataset.node) src = { type: "node", name: node.dataset.node, el: node };
    else if (row) src = { type: "bare", size: row.dataset.bare, el: row };
    if (!src) return;
    pend = { src: src, x: e.clientX, y: e.clientY, port: !!port, id: e.pointerId };
    window.addEventListener("pointermove", onMove); window.addEventListener("pointerup", onUp); window.addEventListener("pointercancel", onCancel); window.addEventListener("keydown", onDragKey, true);
    if (port) e.preventDefault();
  });
  function cleanupListeners() { window.removeEventListener("pointermove", onMove); window.removeEventListener("pointerup", onUp); window.removeEventListener("pointercancel", onCancel); window.removeEventListener("keydown", onDragKey, true); }
  function portCenter(src) { const p = src.el.querySelector("[data-port]").getBoundingClientRect(); return { x: p.left + p.width / 2, y: p.top + p.height / 2 }; }
  function onMove(e) {
    if (!pend) return;
    if (!S.drag) {
      if (!pend.port && Math.hypot(e.clientX - pend.x, e.clientY - pend.y) < 5) return;
      startDrag(pend.src);
    }
    updateDrag(e);
  }
  function startDrag(src) {
    S.drag = { src: src, hot: null, from: portCenter(src) };
    S.hover = null; applyFocus();
    document.body.classList.add("dragging"); src.el.classList.add("drag-src");
    document.querySelectorAll("[data-drop]").forEach(function (z) {
      const r = evalDrop(src, z.dataset.drop); z.dataset.ok = r.ok ? "1" : "0"; z.dataset.why = r.reason || "";
      z.classList.add(r.ok ? "dz-ok" : "dz-no");
    });
    $("rubber").classList.add("on");
  }
  function zoneAt(x, y) { const t = document.elementFromPoint(x, y); return t && t.closest ? t.closest("[data-drop]") : null; }
  function updateDrag(e) {
    const d = S.drag, z = zoneAt(e.clientX, e.clientY);
    if (d.hot !== z) {
      if (d.hot) { d.hot.classList.remove("dz-hot"); const par = d.hot.parentElement && d.hot.parentElement.closest(".term"); if (par) par.classList.remove("dz-hot-parent"); }
      d.hot = z;
      if (z) { z.classList.add("dz-hot"); const par = z.parentElement && z.parentElement.closest(".term"); if (par) par.classList.add("dz-hot-parent"); }
    }
    let x2 = e.clientX, y2 = e.clientY, cls = "";
    const tip = $("dragTip");
    const srcName = d.src.type === "node" ? d.src.name : "기본 티어 " + d.src.size;
    if (z) {
      const r = evalDrop(d.src, z.dataset.drop), zr = z.getBoundingClientRect();
      const head = z.classList.contains("term") && z.querySelector(".th") ? z.querySelector(".th").getBoundingClientRect() : zr;
      if (r.ok) { x2 = zr.left; y2 = head.top + head.height / 2; if (z.classList.contains("tchip")) { x2 = zr.left + zr.width / 2; y2 = zr.top; } cls = "ok"; tip.textContent = srcName + " → " + r.text; }
      else { cls = "no"; tip.textContent = "✕ " + r.reason; }
    } else tip.textContent = "연결할 대상 위에 놓으세요";
    tip.className = "dragtip " + cls;
    tip.style.left = Math.min(window.innerWidth - 20, e.clientX + 14) + "px"; tip.style.top = (e.clientY + 16) + "px";
    const f = d.from, dx = Math.max(40, Math.abs(x2 - f.x) / 2);
    $("rubberPath").setAttribute("d", "M" + f.x + "," + f.y + " C" + (f.x + dx) + "," + f.y + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2);
    $("rubberPath").setAttribute("class", cls);
    const dot = $("rubberDot"); dot.setAttribute("cx", x2); dot.setAttribute("cy", y2); dot.setAttribute("class", cls);
  }
  function endDrag() {
    cleanupListeners(); pend = null;
    document.body.classList.remove("dragging"); $("rubber").classList.remove("on");
    document.querySelectorAll(".dz-ok, .dz-no, .dz-hot, .dz-hot-parent, .drag-src").forEach(function (n) { n.classList.remove("dz-ok", "dz-no", "dz-hot", "dz-hot-parent", "drag-src"); });
    S.drag = null;
  }
  function onUp(e) {
    const d = S.drag, p = pend;
    if (!d) { cleanupListeners(); pend = null; if (p && p.src.type === "node") { S.selected = S.selected && S.selected.name === p.src.name ? null : { type: "node", name: p.src.name }; renderBody(); renderDock(); } return; }
    const z = zoneAt(e.clientX, e.clientY), src = d.src;
    const res = z ? evalDrop(src, z.dataset.drop) : null;
    endDrag();
    if (!z) return;
    if (!res.ok) { toast("연결할 수 없습니다 — " + res.reason, "bad"); shake(z); return; }
    if (src.type === "node") edit(src.name + " → " + res.ptr, function (r) { setPtr(r, src.name, "*", res.ptr === "" ? "" : res.ptr); });
    else setBare(src.size, res.ptr);
    toast((src.type === "node" ? src.name : "기본 티어 " + src.size) + " → " + (res.ptr || "호출자 기본") + " · 저장 전 변경", "ok", true);
  }
  function onCancel() { if (S.drag) endDrag(); else { cleanupListeners(); pend = null; } }
  function onDragKey(e) { if (e.key === "Escape") { e.stopPropagation(); onCancel(); } }
  function shake(z) { z.classList.remove("shake"); void z.offsetWidth; z.classList.add("shake"); setTimeout(function () { z.classList.remove("shake"); }, 400); }

  // hover focus
  body.addEventListener("mouseover", function (e) {
    if (S.drag) return;
    const n = e.target.closest("[data-node]"), r = e.target.closest("[data-bare]");
    const f = n ? { type: "node", name: n.dataset.node } : r ? { type: "bare", size: r.dataset.bare } : null;
    if (JSON.stringify(f) === JSON.stringify(S.hover)) return;
    S.hover = f; applyFocus();
  });
  body.addEventListener("mouseleave", function () { if (S.hover) { S.hover = null; applyFocus(); } });
  body.addEventListener("click", function (e) {
    const b = e.target.closest("[data-bundle]");
    if (b && !S.drag) { S.selected = { type: "bundle", name: b.dataset.bundle }; renderBody(); }
  });
  body.addEventListener("keydown", function (e) {
    const n = e.target.closest && e.target.closest("[data-node]");
    if (n && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); S.selected = { type: "node", name: n.dataset.node }; renderBody(); renderDock(); }
  });
  window.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && !S.drag && S.selected) closeInspector();
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "z" && !e.target.closest("input, select, textarea")) { e.preventDefault(); undo(); }
  });
  document.addEventListener("click", function (e) { if (S.mockOpen && !e.target.closest("#mockTools")) { S.mockOpen = false; renderMock(); } });

  // ---------------------------------------------------------------- toast
  let toastTimer = 0;
  function toast(text, kind, withUndo) {
    const t = $("toast"); t.replaceChildren(); t.className = "toast on " + (kind || "");
    t.append(el("span", "", text));
    if (withUndo) t.append(btn("btn ghost", "↶ 되돌리기", function () { undo(); t.className = "toast"; }));
    clearTimeout(toastTimer); toastTimer = setTimeout(function () { t.className = "toast"; }, kind === "bad" ? 5200 : 3200);
  }

  new ResizeObserver(function () { document.documentElement.style.setProperty("--dock-h", $("dock").offsetHeight + "px"); }).observe($("dock"));
  window.__tierMock = { S: S, api: api, refresh: refresh }; // handy for headless verification
  init();
})();
