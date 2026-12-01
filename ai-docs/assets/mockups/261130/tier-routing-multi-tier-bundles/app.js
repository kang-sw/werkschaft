/* app.js — Compact Matrix Interactive UI for agent.tier_routing (v0.55.0 Multi-Tier Global Bundles).
   Decoupled from fixture storage via window.MockTierApi (mock-api.js). */
(function () {
  "use strict";

  var Api = window.MockTierApi;
  var SIZES = Api.SIZES;
  var SHORT = { small: "S", medium: "M", large: "L", xlarge: "XL" };
  var SVG_NS = "http://www.w3.org/2000/svg";

  var HARNESS_LABELS = {
    claude: "Claude",
    codex: "Codex",
    agy: "AgY",
    werk: "Werk",
    "pi-rpc": "Pi (pi-rpc)"
  };

  var HARNESS_SHORT = {
    claude: "Claude",
    codex: "Codex",
    agy: "AgY",
    werk: "Werk",
    "pi-rpc": "Pi"
  };

  var HARNESS_ABBR = {
    claude: "Cl",
    codex: "Cx",
    agy: "Ag",
    werk: "Wk",
    "pi-rpc": "Pi"
  };

  var EFFORT_ABBR = {
    low: "low",
    medium: "med",
    high: "high",
    xhigh: "xhigh"
  };

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }

  function btn(cls, text, onClick, title) {
    var b = el("button", cls, text);
    b.type = "button";
    if (onClick) b.addEventListener("click", onClick);
    if (title) { b.title = title; b.setAttribute("aria-label", title); }
    return b;
  }

  function svgEl(tag) { return document.createElementNS(SVG_NS, tag); }
  function clone(v) { return v === undefined ? undefined : JSON.parse(JSON.stringify(v)); }

  function canon(v) {
    if (Array.isArray(v)) return v.map(canon);
    if (v && typeof v === "object") {
      var out = {};
      Object.keys(v).sort().forEach(function (k) { out[k] = canon(v[k]); });
      return out;
    }
    return v;
  }

  function same(a, b) { return JSON.stringify(canon(a)) === JSON.stringify(canon(b)); }

  function emptyRouting(r) {
    return !r || !["nodes", "bundles", "bare"].some(function (k) {
      return r[k] && Object.keys(r[k]).length > 0;
    });
  }

  function norm(r) { return emptyRouting(r) ? null : r; }

  function flat(r) {
    var out = {};
    if (!r) return out;
    Object.keys(r.nodes || {}).forEach(function (name) {
      var own = r.nodes[name];
      if (!Object.keys(own).length) out["n:" + name] = "{}";
      Object.keys(own).forEach(function (sel) { out["n:" + name + ":" + sel] = own[sel] || "(caller)"; });
    });
    Object.keys(r.bundles || {}).forEach(function (b) { out["b:" + b] = JSON.stringify(canon(r.bundles[b])); });
    Object.keys(r.bare || {}).forEach(function (s) { out["bare:" + s] = r.bare[s]; });
    return out;
  }

  function diffCount(a, b) {
    var fa = flat(a), fb = flat(b);
    var keys = Object.keys(fa).concat(Object.keys(fb)).filter(function (k, i, all) { return all.indexOf(k) === i; });
    var count = keys.filter(function (k) { return fa[k] !== fb[k]; }).length;
    if ((a && !b) || (!a && b)) count = Math.max(count, 1);
    return count;
  }

  function findNode(view, name) { return view && view.nodes.find(function (n) { return n.name === name; }); }
  function findBundle(view, name) { return view && view.bundles.find(function (b) { return b.name === name; }); }
  function sh(sz) { return sz === "*" ? "*" : (SHORT[sz] || sz); }

  function edgeTargetId(edge) {
    if (edge.kind === "node") return "n:" + edge.to;
    if (edge.kind === "harness") return "h:" + edge.to;
    if (edge.kind === "bundle") return "b:" + edge.to;
    return "caller";
  }

  function edgeClass(node, edge) {
    if (edge.kind === "caller") return "fall";
    if (edge.selector !== "*") return "exc";
    if (edge.kind === "bundle") return "bundle";
    return node.overrides && Object.prototype.hasOwnProperty.call(node.overrides, edge.selector) ? "user" : "default";
  }

  function reachPath(view, from, to) {
    var prev = {}, queue = [from];
    prev[from] = null;
    while (queue.length) {
      var cur = queue.shift();
      if (cur === to) {
        var path = [];
        for (var x = cur; x; x = prev[x]) path.unshift(x);
        return path;
      }
      var node = findNode(view, cur);
      ((node && node.edges) || []).forEach(function (e) {
        if (e.kind === "node" && !(e.to in prev)) { prev[e.to] = cur; queue.push(e.to); }
      });
    }
    return null;
  }

  function nodeTargetCheck(view, src, target) {
    if (src === target) return { ok: false, reason: "노드는 자기 자신을 가리킬 수 없습니다" };
    var path = reachPath(view, target, src);
    if (path) return { ok: false, reason: "순환 참조: " + [src].concat(path).join(" → ") };
    return { ok: true };
  }

  function litFor(view, focus) {
    var lit = { ids: {}, keys: {} };
    if (!focus || !view) return lit;
    var seed = focus.type === "node" ? "n:" + focus.name
      : focus.type === "bundle" ? "b:" + focus.name
      : focus.type === "terminal" ? focus.id
      : focus.type === "bare" ? "bare:" + focus.size : null;

    if (seed) {
      var outgoing = new Map(), incoming = new Map();
      view.nodes.forEach(function (node) {
        node.edges.forEach(function (edge) {
          var from = "n:" + node.name, to = edgeTargetId(edge);
          var link = { from: from, to: to, key: node.name + ">" + to };
          if (!outgoing.has(from)) outgoing.set(from, []);
          if (!incoming.has(to)) incoming.set(to, []);
          outgoing.get(from).push(link);
          incoming.get(to).push(link);
        });
      });
      function walk(index, dirKey) {
        var visited = new Set(), pending = [seed];
        while (pending.length) {
          var id = pending.pop();
          if (visited.has(id)) continue;
          visited.add(id);
          lit.ids[id] = true;
          (index.get(id) || []).forEach(function (link) {
            lit.keys[link.key] = true;
            pending.push(link[dirKey]);
          });
        }
      }
      walk(outgoing, "to");
      walk(incoming, "from");
    }
    if (focus.type === "bare") {
      lit.ids["bare:" + focus.size] = true;
      var brow = (view.bare || []).find(function (b) { return b.size === focus.size; });
      if (brow && brow.route) {
        if (brow.route.bundle) lit.ids["b:" + brow.route.bundle] = true;
        else if (brow.route.caller_fallthrough) lit.ids.caller = true;
        else if (brow.route.harness) lit.ids["h:" + brow.route.harness] = true;
      }
    }
    return lit;
  }

  function keyMap(bundles) {
    var m = {};
    (bundles || []).forEach(function (b) { m[b.name] = true; });
    return m;
  }

  function computeUsage(view) {
    var u = { caller: 0, harness: {}, bundle: {} };
    function addH(h, sel) {
      u.harness[h] = u.harness[h] || { total: 0 };
      u.harness[h][sel] = (u.harness[h][sel] || 0) + 1;
      u.harness[h].total++;
    }
    view.nodes.forEach(function (n) {
      n.edges.forEach(function (e) {
        if (e.kind === "caller") u.caller++;
        else if (e.kind === "harness") addH(e.to, e.size === "*" ? "*" : e.size);
        else if (e.kind === "bundle") u.bundle[e.to] = (u.bundle[e.to] || 0) + 1;
      });
    });
    (view.bare || []).forEach(function (b) {
      if (!b.pointer) return;
      var d = Api.decodePointer(b.pointer, keyMap(view.bundles));
      if (d.kind === "harness") addH(d.name, d.size === "*" ? "*" : d.size);
      else if (d.kind === "bundle") u.bundle[d.name] = (u.bundle[d.name] || 0) + 1;
    });
    return u;
  }

  function layoutGraph(view) {
    var terms = ["caller"];
    view.harnesses.forEach(function (h) { terms.push("h:" + h); });
    view.bundles.forEach(function (b) { terms.push("b:" + b.name); });
    var pos = {}, idx = {}, cols = [];
    terms.forEach(function (id, i) { pos[id] = (i + 0.5) / terms.length; });
    var max = view.nodes.reduce(function (m, n) { return Math.max(m, n.depth); }, 1);
    view.nodes.forEach(function (n, i) { idx[n.name] = i; });
    for (var d = 1; d <= max; d++) {
      var list = view.nodes.filter(function (n) { return n.depth === d; });
      var score = {};
      list.forEach(function (n) {
        var ys = n.edges.map(function (e) { return pos[edgeTargetId(e)]; }).filter(function (y) { return y !== undefined; });
        score[n.name] = ys.length ? ys.reduce(function (a, b) { return a + b; }, 0) / ys.length : 0.5;
      });
      list.sort(function (a, b) {
        var ka = a.kind === "role" ? 1 : 0, kb = b.kind === "role" ? 1 : 0;
        return (Math.round(score[a.name] * 1000) - Math.round(score[b.name] * 1000)) || (ka - kb) || (idx[a.name] - idx[b.name]);
      });
      list.forEach(function (n, i) { pos["n:" + n.name] = (i + 0.5) / list.length; });
      cols[d] = list;
    }
    return { max: max, cols: cols, terms: terms };
  }

  function formatBinding(route) {
    if (!route || !route.harness) return "";
    return [HARNESS_SHORT[route.harness] || route.harness, route.provider, route.model, route.effort].filter(Boolean).join(" · ");
  }

  function compactSlotText(slot) {
    var model = slot.model || "";
    if (slot.provider) {
      var pShort = slot.provider === "openrouter" ? "or" : slot.provider === "openai" ? "oa" : slot.provider;
      model = pShort + "/" + model;
    }
    var ef = slot.effort ? (" · " + (EFFORT_ABBR[slot.effort] || slot.effort)) : "";
    return model + ef;
  }

  function harnessBadge(h) {
    var span = el("span", "hb-chip", HARNESS_ABBR[h] || h);
    span.dataset.h = h;
    span.title = HARNESS_LABELS[h] || h;
    return span;
  }

  // ---- Main Editor Controller
  function mountTierEditor(rootEl) {
    var blankScope = function () { return { saved: null, revision: "", cur: null, undo: [], label: "", base: null }; };
    var S = {
      scope: "global",
      harness: "codex",
      view: null,
      loading: true,
      loadError: "",
      scopes: { global: blankScope(), project: blankScope() },
      hover: null,
      selected: { type: "bundle", name: "cost-saver" },
      bundleDraft: null,
      groupInput: false,
      drag: null,
      saving: false,
      switching: false,
      seq: 0,
      cseq: 0
    };

    var sc = function () { return S.scopes[S.scope]; };
    var dirty = function (scope) { return !same(norm(S.scopes[scope].cur), norm(S.scopes[scope].saved)); };

    var card = el("section", "tr-card");
    var head = el("div", "tr-head");
    var statusPill = el("span", "status");
    statusPill.setAttribute("role", "status");

    var titleLine = el("div", "title-line");
    titleLine.append(
      el("b", "title", "에이전트 티어 라우팅"),
      el("code", "skey", "agent.tier_routing"),
      el("span", "tag bundle", "v0.55.0"),
      statusPill
    );
    var scopeBar = el("div", "bar scope-bar");
    var toolBar = el("div", "bar tool-bar");
    head.append(titleLine, scopeBar, toolBar);

    var body = el("div", "body");
    var dock = el("div", "dock");
    var toastBox = el("div", "toast");
    toastBox.setAttribute("role", "status");
    var rubberLayer = el("div", "rubber");
    var groupControls = el("div", "tr-group-controls");
    card.append(head, body, dock, toastBox, rubberLayer);
    rootEl.append(card);

    var toastTimer = 0;
    var resizeObserver = null;

    function toast(text, kind, withUndo) {
      toastBox.replaceChildren(el("span", "", text));
      toastBox.className = "toast on " + (kind || "");
      if (withUndo) {
        toastBox.append(btn("btn ghost sm", "실행 취소", function () { undo(); toastBox.className = "toast"; }));
      }
      clearTimeout(toastTimer);
      toastTimer = setTimeout(function () { toastBox.className = "toast"; }, kind === "bad" ? 4800 : 3200);
    }

    function ensureCur() {
      var s = sc();
      if (s.cur === null || s.cur === undefined) {
        s.cur = clone(S.scope === "project" ? S.scopes.global.saved : null) || {};
        if (S.scope === "project") delete s.cur.bundles;
        else delete s.cur.bare;
      }
      return s.cur;
    }

    function normalizeDraft(routing) {
      routing.nodes = routing.nodes || {};
      Object.keys(routing.nodes).forEach(function (name) {
        var node = findNode(S.view, name);
        var own = routing.nodes[name];
        if (!node || node.kind === "user") return;
        Object.keys(own).forEach(function (sel) {
          if (own[sel] === (node.defaults[sel] || "")) delete own[sel];
        });
        if (!Object.keys(own).length) delete routing.nodes[name];
      });
      if (!Object.keys(routing.nodes).length) delete routing.nodes;
      if (S.scope === "project") delete routing.bundles;
      ["bundles", "bare"].forEach(function (k) {
        if (routing[k] && !Object.keys(routing[k]).length) delete routing[k];
      });
    }

    function edit(label, fn) {
      if (!S.view || S.saving || S.switching) return;
      var s = sc();
      s.undo.push({ cur: clone(s.cur), label: s.label });
      var routing = ensureCur();
      fn(routing);
      normalizeDraft(routing);
      s.label = label;
      refresh();
    }

    function undo() {
      var s = sc();
      if (S.saving || S.switching || !s.undo.length) return;
      var prev = s.undo.pop();
      s.cur = prev.cur;
      s.label = prev.label;
      refresh();
    }

    function discard() {
      var s = sc();
      if (S.saving || S.switching || !dirty(S.scope)) return;
      s.undo.push({ cur: clone(s.cur), label: s.label });
      s.cur = clone(s.saved);
      s.label = "";
      refresh();
    }

    function resetScope() {
      var s = sc();
      if (S.saving || S.switching || norm(s.cur) === null) return;
      s.undo.push({ cur: clone(s.cur), label: s.label });
      s.cur = null;
      s.label = S.scope === "project" ? "프로젝트 초기화 (전역 상속)" : "전역 기본값으로 초기화";
      if (S.selected && S.selected.type === "node") {
        var node = findNode(S.view, S.selected.name);
        if (node && node.kind === "user") S.selected = null;
      }
      refresh();
    }

    function setPtr(routing, name, sel, ptr) {
      routing.nodes = routing.nodes || {};
      routing.nodes[name] = routing.nodes[name] || {};
      if (ptr !== undefined) routing.nodes[name][sel] = ptr;
      else delete routing.nodes[name][sel];
    }

    function clearSel(routing, name, sel) {
      if (routing.nodes && routing.nodes[name]) delete routing.nodes[name][sel];
    }

    function setBare(size, ptr) {
      edit("기본 " + size + " → " + (ptr || "호출자"), function (r) {
        r.bare = r.bare || {};
        if (ptr) r.bare[size] = ptr;
        else delete r.bare[size];
      });
    }

    async function loadScope(scope, fresh) {
      var res = await Api.getTierRouting({ scope: scope, harness: S.harness });
      if (!res.ok) throw new Error(res.error && res.error.message || "불러오기 실패");
      var s = S.scopes[scope];
      s.base = res.json;
      if (fresh) {
        s.saved = res.json.stored || null;
        s.revision = res.json.revision || "";
        s.cur = clone(s.saved);
        s.undo = [];
        s.label = "";
      }
      S.harness = res.json.harness;
      return res.json;
    }

    async function init(preserveSelection) {
      S.loading = true;
      S.loadError = "";
      renderAll();
      try {
        await loadScope("global", true);
        await loadScope("project", true);
        if (!preserveSelection) S.selected = { type: "bundle", name: "cost-saver" };
        await refresh();
      } catch (err) {
        S.loadError = err.message || "설정 로드 오류";
        S.loading = false;
        renderAll();
      }
    }

    async function refresh() {
      var mine = ++S.seq;
      var s = sc();
      var view = s.base;
      if (dirty(S.scope)) {
        var val = norm(s.cur);
        var res = await Api.previewTierRouting({ scope: S.scope, harness: S.harness, value: val });
        if (mine !== S.seq) return true;
        if (!res.ok) {
          toast((res.error && res.error.message) || "미리보기 오류", "bad");
          return false;
        }
        view = res.json;
      }
      S.loading = false;
      S.view = view;
      if (S.selected && S.selected.type === "node" && !findNode(view, S.selected.name)) S.selected = null;
      if (S.selected && S.selected.type === "bundle" && !findBundle(view, S.selected.name)) S.selected = null;
      renderAll();
      return true;
    }

    async function save() {
      var s = sc();
      if (S.saving || !dirty(S.scope)) return;
      S.saving = true;
      renderDock();
      var scope = S.scope;
      var val = norm(s.cur);
      var res = await Api.saveTierRouting({ scope: scope, value: val, revision: s.revision });
      S.saving = false;
      if (!res.ok) {
        toast((res.error && res.error.message) || "저장 실패", "bad");
        renderDock();
        return;
      }
      await Promise.all([loadScope(scope, true), loadScope(scope === "global" ? "project" : "global", false)]);
      toast((scope === "global" ? "전역" : "프로젝트") + " 저장됨 · 리비전 " + S.scopes[scope].revision, "ok");
      await refresh();
    }

    async function setScope(nextScope, nextSelected, openNewBundle) {
      if (S.switching) return;
      if (S.scope === nextScope && !nextSelected && !openNewBundle) return;
      S.scope = nextScope;
      S.hover = null;
      S.groupInput = false;
      if (openNewBundle && nextScope === "global") {
        S.bundleDraft = {
          name: "",
          mode: "multi",
          slots: { small: { harness: S.harness, model: Api.HARNESS_CATALOG[S.harness].models[0] || "haiku", effort: "low" } },
          harness: S.harness,
          provider: "",
          model: Api.HARNESS_CATALOG[S.harness].models[0] || "",
          effort: "medium"
        };
        S.selected = { type: "newbundle" };
      } else if (nextSelected) {
        S.bundleDraft = null;
        S.selected = nextSelected;
      } else {
        S.bundleDraft = null;
        if (S.selected && S.selected.type === "newbundle") S.selected = null;
      }
      S.switching = true;
      await refresh();
      S.switching = false;
    }

    async function setCaller(harness) {
      var mine = ++S.cseq;
      S.harness = harness;
      try {
        await Promise.all([loadScope("global", false), loadScope("project", false)]);
      } catch (_) {}
      if (mine === S.cseq) refresh();
    }

    function select(sel) {
      S.selected = sel;
      if (!sel || sel.type !== "newbundle") S.bundleDraft = null;
      renderBody();
      renderDock();
    }

    function toggleNode(name) {
      select(S.selected && S.selected.type === "node" && S.selected.name === name ? null : { type: "node", name: name });
    }

    function newBundle() {
      if (S.scope !== "global") {
        setScope("global", null, true);
        return;
      }
      S.bundleDraft = {
        name: "",
        mode: "multi",
        slots: {
          small: { harness: S.harness, model: Api.HARNESS_CATALOG[S.harness].models[0] || "haiku", effort: "low" }
        },
        harness: S.harness,
        provider: "",
        model: Api.HARNESS_CATALOG[S.harness].models[0] || "",
        effort: "medium"
      };
      select({ type: "newbundle" });
    }

    function seg(items, value, pick, label, extraCls) {
      var group = el("div", "seg" + (extraCls ? " " + extraCls : ""));
      group.setAttribute("role", "group");
      group.setAttribute("aria-label", label);
      items.forEach(function (it) {
        var b = btn("", "", function () { pick(it.value); });
        b.append(el("span", "", it.label));
        if (it.dot) b.append(el("i", "dot-dirty"));
        b.setAttribute("aria-pressed", String(it.value === value));
        b.dataset.value = it.value;
        group.append(b);
      });
      return group;
    }

    // ---- Scope Bar & Tool Bar
    function renderStatus() {
      var v = S.view;
      statusPill.className = "status" + (v ? (v.error ? " bad" : " ok") : "");
      if (!v) { statusPill.textContent = ""; return; }
      var depth = v.nodes.reduce(function (m, n) { return Math.max(m, n.depth); }, 1);
      statusPill.textContent = v.error ? ("오류: " + v.error) : ("DAG 유효 · 깊이 " + depth + " · 최대 " + v.max_hops + "홉");
    }

    function renderScopeBar() {
      scopeBar.replaceChildren();
      var proj = S.scopes.project;
      var over = norm(proj.cur) !== null;

      var box = el("div", "scope-box");
      box.append(
        el("span", "blbl", "범위"),
        seg([
          { value: "global", label: "전역 (Global)", dot: dirty("global") },
          { value: "project", label: "프로젝트 (Project)", dot: dirty("project") }
        ], S.scope, function (v) { setScope(v); }, "설정 범위")
      );
      scopeBar.append(box);

      var badge;
      if (S.scope === "project") {
        badge = el("span", "scope-badge " + (over ? "over" : "inh"));
        badge.append(el("i"), el("span", "", over ? "프로젝트 오버라이드 · 번들 전역 상속" : "전역 라우팅 상속 중"));
      } else {
        badge = el("span", "scope-badge glob");
        badge.append(el("i"), el("span", "", "전역 · 모든 프로젝트가 번들 상속"));
      }
      scopeBar.append(badge);

      if (S.scope === "global" && proj.saved) {
        var soft = el("span", "scope-badge inh");
        soft.append(el("i"), el("span", "", "프로젝트 노드 오버라이드 있음"));
        scopeBar.append(soft);
      }

      var prec = el("span", "prec");
      var activeProj = S.scope === "project" && over;
      var activeGlob = !activeProj;
      [["프로젝트 (노드)", activeProj, false], ["전역 (노드+번들)", activeGlob, false], ["패키지 기본값", true, true]].forEach(function (step, i) {
        if (i) prec.append(el("span", "prec-arr", "›"));
        prec.append(el("span", "prec-step" + (step[1] ? " on" : "") + (step[2] ? " base" : ""), step[0]));
      });
      scopeBar.append(prec);

      var hasCur = norm(sc().cur) !== null;
      var resetBtn = btn("btn ghost sm", S.scope === "project" ? "전역으로 되돌리기" : "기본 제공값으로", resetScope);
      resetBtn.disabled = !hasCur;
      scopeBar.append(el("span", "sp"), resetBtn);
    }

    function renderToolBar() {
      toolBar.replaceChildren();
      groupControls.replaceChildren();

      if (S.groupInput) {
        var form = el("form", "grp-form");
        var row = el("div", "grp-main");
        var inp = el("input", "inp mono");
        inp.type = "text";
        inp.placeholder = "그룹 이름 (예: fast-qa)";
        inp.maxLength = 32;
        var tgt = el("select", "sel mono");
        var optCaller = el("option", "", "Caller (" + S.harness + ".*)");
        optCaller.value = "";
        tgt.append(optCaller);

        var hGrp = document.createElement("optgroup");
        hGrp.label = "하네스";
        Api.PALETTE_HARNESSES.forEach(function (h) {
          var o = el("option", "", (HARNESS_LABELS[h] || h) + " (" + h + ".*)");
          o.value = h + ".*";
          hGrp.append(o);
        });
        tgt.append(hGrp);

        if (S.view && S.view.bundles.length) {
          var bGrp = document.createElement("optgroup");
          bGrp.label = "전역 번들";
          S.view.bundles.forEach(function (b) {
            var o = el("option", "", b.name + (b.mode === "multi" ? ":* (다중)" : " (단일)"));
            o.value = b.mode === "multi" ? (b.name + ":*") : b.name;
            bGrp.append(o);
          });
          tgt.append(bGrp);
        }
        var errSpan = el("span", "grp-err");
        var okBtn = btn("btn pri sm", "추가");
        okBtn.type = "submit";
        row.append(inp, tgt, okBtn, btn("btn ghost sm", "취소", function () { S.groupInput = false; renderToolBar(); }));
        form.append(row, errSpan);
        form.addEventListener("submit", function (ev) {
          ev.preventDefault();
          var nm = inp.value.trim();
          var slugErr = validateSlug(nm, "");
          if (slugErr) { errSpan.textContent = slugErr; inp.focus(); return; }
          var ptr = tgt.value;
          S.groupInput = false;
          S.selected = { type: "node", name: nm };
          edit("그룹 " + nm + " 추가", function (r) { setPtr(r, nm, "*", ptr); });
        });
        toolBar.append(form);
        setTimeout(function () { if (inp.isConnected) inp.focus(); }, 0);
      } else {
        var addGrp = btn("btn ghost sm tr-add-group", "+ 그룹 추가", function () { S.groupInput = true; renderToolBar(); });
        addGrp.disabled = !S.view;
        groupControls.append(addGrp);
      }

      if (S.view) {
        var callerBox = el("div", "caller");
        callerBox.append(
          el("span", "blbl", "호출자 하네스"),
          seg(Api.PALETTE_HARNESSES.map(function (h) {
            return { value: h, label: HARNESS_SHORT[h] || h };
          }), S.harness, setCaller, "호출자 하네스 전환")
        );
        callerBox.title = "미지정 슬롯(caller.<size>)이 이 하네스의 기본 티어로 해석됩니다.";
        toolBar.append(callerBox);
      }

      var legend = el("div", "legend");
      [
        ["default", "기본"],
        ["user", "내 포인터"],
        ["exc", "크기 예외"],
        ["bundle", "전역 번들"],
        ["fall", "호출자 싱크"]
      ].forEach(function (pair) {
        var lg = el("span", "lg " + pair[0]);
        lg.append(el("i"), el("span", "", pair[1]));
        legend.append(lg);
      });
      toolBar.append(legend);
    }

    function validateSlug(name, allowExisting) {
      if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name)) return "소문자, 숫자, 하이픈(-)만 사용할 수 있습니다.";
      if (["small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"].indexOf(name) >= 0) {
        return "\"" + name + "\"은(는) 예약된 크기 이름입니다.";
      }
      if (name !== allowExisting && (findNode(S.view, name) || findBundle(S.view, name))) {
        return "\"" + name + "\"은(는) 이미 사용 중인 이름입니다.";
      }
      return "";
    }

    // ---- Bare Card (Project scope)
    function renderBareCard() {
      var view = S.view;
      var bMap = keyMap(view.bundles);
      var cardEl = el("div", "bare");
      var hd = el("div", "bare-hd");
      hd.append(
        el("b", "", "프로젝트 기본 크기"),
        el("code", "mono dim", "bare"),
        el("span", "tag proj", "프로젝트 전용")
      );
      cardEl.append(hd);
      var rows = el("div", "bare-rows");
      view.bare.forEach(function (b) {
        var row = el("div", "brow" + (b.pointer ? " set" : ""));
        row.dataset.bare = b.size;
        row.dataset.id = "bare:" + b.size;
        row.append(el("span", "sz", sh(b.size)), el("span", "bn mono", b.size), el("span", "arr", "→"));

        var sel = el("select", "sel bsel mono");
        var optNone = el("option", "", "호출자 (" + view.harness + "." + b.size + ")");
        optNone.value = "";
        sel.append(optNone);

        Api.PALETTE_HARNESSES.forEach(function (h) {
          var og = document.createElement("optgroup");
          og.label = HARNESS_LABELS[h] || h;
          [["*", h + ".*"]].concat(SIZES.map(function (sz) { return [sz, h + "." + sz]; })).forEach(function (pair) {
            var o = el("option", "", pair[1]);
            o.value = h + "." + pair[0];
            og.append(o);
          });
          sel.append(og);
        });

        if (view.bundles.length) {
          var bg = document.createElement("optgroup");
          bg.label = "전역 번들 (상속)";
          view.bundles.forEach(function (bnd) {
            if (bnd.mode === "multi") {
              var oStar = el("option", "", bnd.name + ":*");
              oStar.value = bnd.name + ":*";
              bg.append(oStar);
              SIZES.forEach(function (sz) {
                var oPin = el("option", "", bnd.name + ":" + sz + (bnd.slots[sz] ? " (" + bnd.slots[sz].harness + ")" : " (caller)"));
                oPin.value = bnd.name + ":" + sz;
                bg.append(oPin);
              });
            } else {
              var oSing = el("option", "", bnd.name + " (단일)");
              oSing.value = bnd.name;
              bg.append(oSing);
            }
          });
          sel.append(bg);
        }

        var curVal = b.pointer;
        if (curVal && bMap[curVal]) {
          var foundB = findBundle(view, curVal);
          if (foundB && foundB.mode === "multi") curVal = curVal + ":*";
        }
        sel.value = curVal;
        sel.addEventListener("change", function () { setBare(b.size, sel.value); });
        row.append(sel);

        var boundTxt = formatBinding(b.route);
        var resSpan = el("span", "bres", b.route && b.route.caller_fallthrough ? ("caller · " + boundTxt) : boundTxt);
        resSpan.title = boundTxt;
        row.append(resSpan);

        var xBtn = btn("x", "×", function () { setBare(b.size, ""); }, "호출자 기본값으로 되돌리기");
        xBtn.hidden = !b.pointer;
        row.append(xBtn);

        var port = el("span", "port");
        port.dataset.port = "1";
        row.append(port);
        rows.append(row);
      });
      cardEl.append(rows);
      return cardEl;
    }

    // ---- Compact Graph & Terminal Palette
    function chipText(selector, edge) {
      var sz = edge.size || "*";
      var to;
      if (edge.kind === "caller") to = "호출자";
      else if (edge.kind === "harness") to = sz === "*" ? (edge.to + ".*") : (edge.to + "." + sh(sz));
      else if (edge.kind === "bundle") to = edge.to + (sz === "*" ? ":*" : ":" + sh(sz));
      else to = edge.to + (sz !== "*" ? ":" + sh(sz) : "");
      return sh(selector) + "→" + to;
    }

    function nodeCard(node) {
      var isRole = node.kind === "role";
      var own = node.overrides && Object.keys(node.overrides).length;
      var isSel = S.selected && S.selected.type === "node" && S.selected.name === node.name;
      var cardEl = el("div", "node kind-" + node.kind + (own ? " over" : "") + (isSel ? " sel" : ""));
      cardEl.dataset.node = node.name;
      cardEl.dataset.id = "n:" + node.name;
      cardEl.tabIndex = 0;
      cardEl.setAttribute("role", "button");
      if (!isRole) cardEl.dataset.drop = "node:" + node.name;

      cardEl.append(el("span", "dot"), el("b", "nm", node.name));
      if (isRole) cardEl.append(el("span", "sz", sh(node.size)));
      else cardEl.append(el("span", "tag" + (node.kind === "user" ? " mine" : ""), node.kind === "user" ? "사용자" : "그룹"));

      var starCaller = !isRole && node.edges.some(function (e) { return e.selector === "*" && e.kind === "caller"; });
      if (starCaller) cardEl.append(el("span", "tag fall", "→ 호출자"));

      var exceptions = node.edges.filter(function (e) { return e.selector !== "*"; });
      if (exceptions.length) {
        if (exceptions.length > 1) cardEl.classList.add("has-multi");
        var ovs = el("span", "ovs" + (exceptions.length > 1 ? " multi" : ""));
        exceptions.forEach(function (e) {
          ovs.append(el("span", "ov", chipText(e.selector, e)));
        });
        cardEl.append(ovs);
      }

      if (!isRole && node.inbound.length) {
        cardEl.append(el("span", "cnt", String(node.inbound.length)));
      }

      cardEl.addEventListener("click", function (ev) {
        if (S.drag || ev.target.closest("[data-port]")) return;
        toggleNode(node.name);
      });

      var port = el("span", "port");
      port.dataset.port = "1";
      port.title = "오른쪽 종단으로 드래그";
      cardEl.append(port);
      return cardEl;
    }

    function renderPalette(col, plan) {
      var view = S.view;
      var u = computeUsage(view);

      // Caller default (1-line)
      var callerTerm = el("div", "term caller");
      callerTerm.dataset.id = "caller";
      callerTerm.dataset.drop = "caller";
      var ch = el("div", "th");
      ch.append(el("i", "inport"), el("b", "tn", "호출자 · " + (HARNESS_LABELS[view.harness] || view.harness)));
      callerTerm.append(ch, el("span", "tcnt", String(u.caller)));
      col.append(callerTerm);

      // Compact 1-line Harness cards (claude, codex, agy, werk, pi-rpc ALWAYS visible)
      plan.terms.filter(function (id) { return id.indexOf("h:") === 0; }).forEach(function (id) {
        var h = id.slice(2);
        var use = u.harness[h] || { total: 0 };
        var term = el("div", "term harness" + (use.total ? " used" : " unused"));
        term.dataset.id = id;
        term.dataset.drop = "harness:" + h + ":*";

        var th = el("div", "th");
        th.append(el("i", "inport"), el("b", "tn mono", h));
        if (h === "pi-rpc") th.append(el("span", "tag ok", "Pi"));
        var star = el("span", "star" + (use["*"] ? " used" : ""), "*");
        th.append(star);

        var chips = el("div", "tchips");
        SIZES.forEach(function (sz) {
          var chip = el("span", "tchip" + (use[sz] ? " used" : ""), SHORT[sz]);
          chip.dataset.drop = "harness:" + h + ":" + sz;
          chip.title = h + "." + sz;
          chips.append(chip);
        });
        term.append(th, chips, el("span", "tcnt", use.total ? String(use.total) : ""));
        col.append(term);
      });

      // Compact 1-line Bundle drop targets in DAG palette (full matrix sits below DAG)
      var bHead = el("div", "sublbl");
      bHead.append(el("span", "", "번들 (전역)"), el("span", "tag global-lock", S.scope === "project" ? "상속" : "편집"));
      col.append(bHead);

      view.bundles.forEach(function (b) {
        var isSel = S.selected && S.selected.type === "bundle" && S.selected.name === b.name;
        var term = el("div", "term bundle" + (isSel ? " sel" : ""));
        term.dataset.id = "b:" + b.name;
        term.dataset.drop = "bundle:" + b.name + ":*";
        term.dataset.bundle = b.name;
        term.tabIndex = 0;
        term.setAttribute("role", "button");

        var th = el("div", "th");
        th.append(
          el("i", "inport"),
          el("b", "tn mono", b.name),
          el("span", "tag " + (b.mode === "multi" ? "bundle" : "mine"), b.mode === "multi" ? "다중" : "단일")
        );
        term.append(th);

        if (b.mode === "multi") {
          var chips = el("div", "tchips");
          SIZES.forEach(function (sz) {
            var slot = b.slots && b.slots[sz];
            var c = el("span", "tchip " + (slot ? "is-set" : "is-sink"), SHORT[sz]);
            c.dataset.drop = "bundle:" + b.name + ":" + sz;
            c.title = slot
              ? (b.name + ":" + sz + " → " + slot.harness + " · " + slot.model)
              : (b.name + ":" + sz + " → caller." + sz);
            chips.append(c);
          });
          term.append(chips);
        } else {
          term.append(el("span", "tag", HARNESS_ABBR[b.harness] || b.harness));
        }

        term.append(el("span", "tcnt", String(u.bundle[b.name] || 0)));
        col.append(term);
      });
    }

    function renderGraph() {
      var view = S.view;
      var plan = layoutGraph(view);
      var scroller = el("div", "gscroll");
      var frame = el("div", "frame");
      var grid = el("div", "graph");

      var svg = svgEl("svg");
      svg.setAttribute("class", "wires");
      svg.setAttribute("aria-hidden", "true");

      for (var d = plan.max; d >= 0; d--) {
        var col = el("div", "col" + (d === 0 ? " pal" : ""));
        col.dataset.depth = String(d);
        var chd = el("div", "colhd");
        if (d === 0) chd.append(el("b", "", "종단 팔레트"), el("span", "", String(plan.terms.length)));
        else if (d === 1) chd.append(el("b", "", "역할 그룹"), el("span", "", String(plan.cols[d].length)));
        else chd.append(el("b", "", "플레이북 역할"), el("span", "", String(plan.cols[d].length)));
        col.append(chd);

        if (d === 0) {
          renderPalette(col, plan);
        } else {
          var prev = null;
          plan.cols[d].forEach(function (node) {
            var cardEl = nodeCard(node);
            var key = node.edges.filter(function (e) { return e.selector === "*"; }).map(edgeTargetId).join();
            if (prev !== null && key !== prev) cardEl.classList.add("gap-top");
            prev = key;
            col.append(cardEl);
          });
        }
        if (d === 1) col.append(groupControls);
        grid.append(col);
      }
      frame.append(svg, grid);
      scroller.append(frame);
      return scroller;
    }

    function drawWires() {
      var grid = body.querySelector(".graph");
      if (!grid || !S.view || !grid.isConnected) return;
      var frame = grid.parentNode;
      var svg = frame.querySelector(".wires");
      svg.setAttribute("width", "0");
      svg.setAttribute("height", "0");
      var box = grid.getBoundingClientRect();
      svg.setAttribute("width", String(Math.ceil(box.width)));
      svg.setAttribute("height", String(Math.ceil(box.height)));
      svg.replaceChildren();

      var at = {};
      grid.querySelectorAll("[data-id]").forEach(function (n) {
        var headEl = n.querySelector(".th");
        var r = n.getBoundingClientRect();
        var hr = headEl ? headEl.getBoundingClientRect() : r;
        at[n.dataset.id] = { left: r.left, right: r.right, y: hr.top + hr.height / 2 };
      });

      S.view.nodes.forEach(function (node) {
        var from = at["n:" + node.name];
        if (!from) return;
        node.edges.forEach(function (e) {
          var tid = edgeTargetId(e);
          var to = at[tid];
          if (!to) return;
          var x1 = from.right - box.left;
          var y1 = from.y - box.top;
          var x2 = to.left - box.left;
          var y2 = to.y - box.top;
          var dx = Math.max(20, (x2 - x1) / 2);
          var path = svgEl("path");
          path.setAttribute("d", "M" + x1 + "," + y1 + " C" + (x1 + dx) + "," + y1 + " " + (x2 - dx) + "," + y2 + " " + x2 + "," + y2);
          path.setAttribute("class", "wire " + edgeClass(node, e));
          path.dataset.key = node.name + ">" + tid;
          svg.append(path);
          if (e.selector !== "*") {
            var lbl = svgEl("text");
            lbl.setAttribute("x", String((x1 + x2) / 2));
            lbl.setAttribute("y", String((y1 + y2) / 2 - 3));
            lbl.setAttribute("class", "wlabel");
            lbl.textContent = sh(e.selector);
            lbl.dataset.key = node.name + ">" + tid;
            svg.append(lbl);
          }
        });
      });
    }

    // ---- 2. Compact Global Bundles Overview Matrix (전역 번들 매트릭스)
    function renderBundleMatrixCard() {
      var view = S.view;
      var u = computeUsage(view);
      var cardEl = el("div", "bm-card");

      var hd = el("div", "bm-hd");
      hd.append(
        el("b", "", "전역 번들 매트릭스"),
        el("span", "tag global-lock", S.scope === "project" ? "전역 상속 · 읽기 전용" : "전역 편집")
      );
      if (S.scope === "project") {
        hd.append(btn("btn soft-pri xs", "전역 편집 ↗", function () {
          var targetSel = (S.selected && S.selected.type === "bundle")
            ? S.selected
            : { type: "bundle", name: view.bundles[0] ? view.bundles[0].name : "cost-saver" };
          setScope("global", targetSel);
        }));
      }
      hd.append(el("span", "sp"));
      if (S.scope === "global") {
        hd.append(btn("btn soft-pri xs", "+ 새 번들", newBundle));
      } else {
        hd.append(btn("btn ghost xs", "전역에서 번들 추가 ↗", function () { setScope("global", null, true); }));
      }
      cardEl.append(hd);

      var scroll = el("div", "bm-scroll");
      var tbl = el("table", "bm-tbl");
      var thead = el("thead");
      var htr = el("tr");
      ["번들", "S (small)", "M (medium)", "L (large)", "XL (xlarge)", "참조"].forEach(function (lbl) {
        var th = el("th", "", lbl);
        th.scope = "col";
        htr.append(th);
      });
      thead.append(htr);
      tbl.append(thead);

      var tbody = el("tbody");
      view.bundles.forEach(function (b) {
        var isSel = S.selected && S.selected.type === "bundle" && S.selected.name === b.name;
        var tr = el("tr", "bm-row" + (isSel ? " sel" : ""));
        tr.dataset.bundle = b.name;
        tr.dataset.id = "bm:" + b.name;
        tr.tabIndex = 0;

        var tdName = el("td");
        var nameWrap = el("div", "bm-name-cell");
        nameWrap.append(
          el("span", "bm-name", b.name),
          el("span", "tag " + (b.mode === "multi" ? "bundle" : "mine"), b.mode === "multi" ? "다중" : "단일")
        );
        tdName.append(nameWrap);
        tr.append(tdName);

        if (b.mode === "single") {
          var tdSpan = el("td");
          tdSpan.colSpan = 4;
          var sp = el("span", "bm-single-span");
          sp.append(
            harnessBadge(b.harness),
            el("span", "", compactSlotText(b) + "  (단일 고정 · S/M/L/XL 공통)")
          );
          tdSpan.append(sp);
          tr.append(tdSpan);
        } else {
          SIZES.forEach(function (sz) {
            var td = el("td");
            var slot = b.slots && b.slots[sz];
            if (slot) {
              var cell = el("span", "bm-cell");
              cell.title = HARNESS_LABELS[slot.harness] + " · " + compactSlotText(slot);
              cell.append(harnessBadge(slot.harness), el("span", "bm-cell-txt", compactSlotText(slot)));
              td.append(cell);
            } else {
              var sink = el("span", "bm-cell is-sink", "· caller");
              sink.title = "미지정 — 호출자 기본(caller." + sz + ")으로 싱크";
              td.append(sink);
            }
            tr.append(td);
          });
        }

        var tdRef = el("td", "", String(u.bundle[b.name] || 0));
        tr.append(tdRef);

        tr.addEventListener("click", function () { select({ type: "bundle", name: b.name }); });
        tr.addEventListener("keydown", function (ev) {
          if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); select({ type: "bundle", name: b.name }); }
        });
        tr.addEventListener("mouseenter", function () {
          if (!S.drag) { S.hover = { type: "bundle", name: b.name }; applyFocus(); }
        });
        tr.addEventListener("mouseleave", function () {
          if (!S.drag && S.hover && S.hover.type === "bundle") { S.hover = null; applyFocus(); }
        });

        tbody.append(tr);
      });

      tbl.append(tbody);
      scroll.append(tbl);
      cardEl.append(scroll);
      return cardEl;
    }

    // ---- Shared Compact 4-Column Live Resolution Preview Strip (S | M | L | XL)
    function renderResolutionStrip(title, routes) {
      var box = el("div", "res-box");
      var hd = el("div", "res-box-hd");
      hd.append(
        el("b", "", title),
        el("span", "tag fall", "호출자: " + (HARNESS_SHORT[S.harness] || S.harness))
      );
      box.append(hd);

      var grid = el("div", "res-strip");
      routes.forEach(function (r) {
        var isSink = r.resolutionSource === "caller_sink" || r.resolutionSource === "caller_fallthrough";
        var tile = el("div", "res-tile" + (isSink ? " is-sink" : ""));
        tile.title = (r.token || r.size) + " → " + (r.hops || []).map(function (h) { return h.to; }).join(" → ");

        var top = el("div", "res-tile-top");
        top.append(el("span", "sz", SHORT[r.size]));
        var pillTxt = isSink ? "호출자" : (r.bundle ? (r.bundleMode === "single" ? "단일" : "번들") : "하네스");
        var pillCls = isSink ? "sink" : (r.bundle ? "bundle" : "harness");
        top.append(el("span", "src-pill " + pillCls, pillTxt));
        tile.append(top);

        if (r.error) {
          tile.append(el("span", "err", r.error));
        } else {
          var hText = (HARNESS_SHORT[r.harness] || r.harness) + (r.provider ? "·" + r.provider : "");
          tile.append(
            el("span", "res-tile-h", isSink ? ("caller." + SHORT[r.size] + " (" + hText + ")") : hText),
            el("span", "res-tile-m", [r.model, r.effort].filter(Boolean).join(" · "))
          );
        }
        grid.append(tile);
      });
      box.append(grid);
      return box;
    }

    // ---- Node Inspector
    function makeOption(val, text) {
      var o = el("option", "", text);
      o.value = val;
      return o;
    }

    function pointerRow(node, selector, primary) {
      var view = S.view;
      var bMap = keyMap(view.bundles);
      var current = node.pointers[selector] !== undefined ? node.pointers[selector] : (selector === "*" ? "" : null);
      var d = current === null ? { kind: "inherit", name: "", size: "*" } : Api.decodePointer(current, bMap);

      var row = el("div", "prow");
      var targetSel = el("select", "sel mono");
      var hasDefaultPtr = Boolean(node.pointers["*"] || (node.defaults && (node.defaults["*"] || node.defaults[selector])));
      var noneOk = node.kind === "user" || !(node.defaults && node.defaults[selector]);

      if (primary) {
        if (noneOk) targetSel.append(makeOption("none:", "Caller (" + view.harness + ".*)"));
      } else {
        targetSel.append(makeOption("inherit:", hasDefaultPtr ? "기본값(*) 따름" : "Caller (유지)"));
      }

      var nodeGrp = document.createElement("optgroup");
      nodeGrp.label = "역할 그룹";
      view.nodes.filter(function (x) { return x.kind !== "role" && x.name !== node.name; }).forEach(function (x) {
        var chk = nodeTargetCheck(view, node.name, x.name);
        var o = makeOption("node:" + x.name, x.name + (chk.ok ? "" : " ✕"));
        o.disabled = !chk.ok;
        nodeGrp.append(o);
      });
      if (nodeGrp.children.length) targetSel.append(nodeGrp);

      var hGrp = document.createElement("optgroup");
      hGrp.label = "하네스";
      Api.PALETTE_HARNESSES.forEach(function (h) {
        hGrp.append(makeOption("harness:" + h, HARNESS_LABELS[h] || h));
      });
      targetSel.append(hGrp);

      if (view.bundles.length) {
        var bGrp = document.createElement("optgroup");
        bGrp.label = "전역 번들";
        view.bundles.forEach(function (b) {
          bGrp.append(makeOption("bundle:" + b.name, b.name + (b.mode === "multi" ? " [다중]" : " [단일]")));
        });
        targetSel.append(bGrp);
      }

      var sizeSel = el("select", "sel mono");
      sizeSel.append(makeOption("*", "* (유지)"));
      SIZES.forEach(function (sz) { sizeSel.append(makeOption(sz, sz)); });

      var want = d.kind === "inherit" ? "inherit:" : d.kind === "none" ? "none:" : d.kind + ":" + d.name;
      targetSel.value = want;
      sizeSel.value = d.size || "*";

      function syncSizeState() {
        var kind = targetSel.value.split(":")[0];
        var tName = targetSel.value.slice(kind.length + 1);
        if (kind === "bundle") {
          var bObj = findBundle(view, tName);
          var isLegacySingle = bObj && bObj.mode === "single";
          sizeSel.disabled = isLegacySingle;
          if (isLegacySingle) sizeSel.value = "*";
        } else {
          sizeSel.disabled = kind === "none" || kind === "inherit";
        }
      }
      syncSizeState();

      function commit() {
        syncSizeState();
        var kind = targetSel.value.split(":")[0];
        var tName = targetSel.value.slice(kind.length + 1);
        var lbl = node.name + (selector === "*" ? "" : " " + sh(selector));
        if (kind === "inherit") {
          edit(lbl + " 기본값 따름", function (r) { clearSel(r, node.name, selector); });
        } else if (kind === "none") {
          edit(lbl + " → 호출자", function (r) { setPtr(r, node.name, selector, ""); });
        } else {
          var pointer = Api.encodePointer({ kind: kind, name: tName, size: sizeSel.value });
          if (kind === "bundle") {
            var bObj = findBundle(view, tName);
            if (bObj && bObj.mode === "single") pointer = tName;
          }
          edit(lbl + " → " + pointer, function (r) { setPtr(r, node.name, selector, pointer); });
        }
      }
      targetSel.addEventListener("change", commit);
      sizeSel.addEventListener("change", commit);
      row.append(targetSel, sizeSel);
      return row;
    }

    function renderNodeInspector(box, headEl, closeBtn, node) {
      var kindLabel = node.kind === "role" ? "플레이북" : node.kind === "user" ? "사용자 그룹" : "역할 그룹";
      headEl.append(
        el("b", "mono iname", node.name),
        el("span", "tag" + (node.kind === "user" ? " mine" : ""), kindLabel)
      );
      if (node.size) headEl.append(el("span", "sz", sh(node.size)));
      headEl.append(el("span", "sp"), closeBtn);
      box.append(headEl);

      var bEl = el("div", "insp-body");
      if (node.defaults && node.defaults["*"]) {
        bEl.append(el("p", "hint", "패키지 기본 포인터: " + node.defaults["*"]));
      }
      bEl.append(el("div", "sect-lbl", "기본 포인터 (*)"));
      bEl.append(pointerRow(node, "*", true));

      if (!node.pointers["*"]) {
        bEl.append(el("p", "hint tr-caller-hint",
          S.scope === "project"
            ? "포인터 없음 — 프로젝트 기본 크기(bare) 또는 호출자(" + S.harness + ".*)로 넘어갑니다."
            : "포인터 없음 — 호출자 하네스(" + S.harness + ".*)로 넘어갑니다."));
      }

      var excHd = el("div", "sect-hd");
      excHd.append(el("b", "", "크기별 예외"), el("span", "dim", ":* 또는 :<size>"));
      bEl.append(excHd);

      SIZES.forEach(function (sz) {
        var erow = el("div", "erow");
        erow.append(el("span", "sz big", SHORT[sz]), pointerRow(node, sz, false));
        bEl.append(erow);
      });

      var shownRoutes = node.size ? node.routes.filter(function (r) { return r.size === node.size; }) : node.routes;
      bEl.append(renderResolutionStrip("실시간 해석 미리보기", shownRoutes));

      if (node.inbound.length) {
        bEl.append(el("p", "hint", "참조 중: " + node.inbound.join(", ")));
      }
      box.append(bEl);

      var foot = el("div", "insp-foot");
      if (node.kind !== "user" && node.overrides && Object.keys(node.overrides).length) {
        foot.append(btn("btn sm", "노드 초기화", function () {
          edit(node.name + " 초기화", function (r) { if (r.nodes) delete r.nodes[node.name]; });
        }));
      }
      if (node.kind === "user") {
        foot.append(btn("btn danger sm", "그룹 삭제", function () {
          if (node.inbound.length) {
            toast("아직 " + node.inbound.join(", ") + "에서 참조 중입니다.", "bad");
            return;
          }
          S.selected = null;
          edit(node.name + " 삭제", function (r) { if (r.nodes) delete r.nodes[node.name]; });
        }));
      }
      box.append(foot);
    }

    // ---- Inline Matrix Controls for Bundle Editor Rows
    function buildInlineModelCell(slotData, readOnly, onUpdate) {
      var hId = slotData.harness || "claude";
      var catalog = Api.HARNESS_CATALOG[hId] || Api.HARNESS_CATALOG.codex;
      var cell = el("div", "bm-model-cell");

      if (hId === "werk") {
        var pSel = el("select", "sel mono bm-prov-sel");
        (catalog.providers || ["openrouter", "openai"]).forEach(function (p) {
          pSel.append(makeOption(p, p));
        });
        pSel.value = slotData.provider || "openrouter";
        pSel.disabled = readOnly;
        pSel.title = "Werk 프로바이더";
        pSel.addEventListener("change", function () {
          var next = clone(slotData);
          next.provider = pSel.value;
          onUpdate(next);
        });
        cell.append(pSel);
      }

      var mMain = el("div", "bm-model-main");
      var mSel = el("select", "sel mono");
      (catalog.models || []).forEach(function (m) {
        var bare = hId === "werk" && m.indexOf(" ") > 0 ? m.split(" ").slice(1).join(" ") : m;
        mSel.append(makeOption(bare, bare));
      });
      var curModel = slotData.model || "";
      if (curModel && !Array.from(mSel.options).some(function (o) { return o.value === curModel; })) {
        mSel.append(makeOption(curModel, curModel));
      }
      mSel.append(makeOption("__custom__", "직접 입력…"));
      mSel.value = curModel || (mSel.options[0] ? mSel.options[0].value : "__custom__");
      mSel.disabled = readOnly;

      var customInp = el("input", "inp mono");
      customInp.type = "text";
      customInp.placeholder = "모델 ID 입력";
      customInp.value = curModel;
      customInp.hidden = true;
      customInp.disabled = readOnly;

      mSel.addEventListener("change", function () {
        if (mSel.value === "__custom__") {
          customInp.hidden = false;
          customInp.focus();
        } else {
          customInp.hidden = true;
          var next = clone(slotData);
          next.model = mSel.value;
          onUpdate(next);
        }
      });
      customInp.addEventListener("change", function () {
        var v = customInp.value.trim();
        if (v) {
          var next = clone(slotData);
          next.model = v;
          onUpdate(next);
        }
      });

      mMain.append(mSel, customInp);
      cell.append(mMain);
      return cell;
    }

    function buildInlineSlotRow(sz, slot, readOnly, onSet, onClear) {
      var tr = el("tr", "bm-edit-row " + (slot ? "is-set" : "is-sink"));
      var tdTier = el("td");
      var szBadge = el("span", "sz", SHORT[sz]);
      szBadge.title = sz;
      tdTier.append(szBadge);
      tr.append(tdTier);

      if (slot) {
        var hId = slot.harness || "claude";
        var catalog = Api.HARNESS_CATALOG[hId] || Api.HARNESS_CATALOG.claude;

        // Harness cell
        var tdH = el("td");
        var hSel = el("select", "sel mono");
        Api.PALETTE_HARNESSES.forEach(function (h) {
          hSel.append(makeOption(h, HARNESS_SHORT[h] || h));
        });
        hSel.value = hId;
        hSel.disabled = readOnly;
        hSel.addEventListener("change", function () {
          var nextH = hSel.value;
          var nextCat = Api.HARNESS_CATALOG[nextH];
          var nextDef = nextCat.defaults[sz] || { model: nextCat.models[0], effort: "medium" };
          var nextSlot = { harness: nextH, model: nextDef.model, effort: nextDef.effort || "" };
          if (nextH === "werk") nextSlot.provider = nextDef.provider || "openrouter";
          onSet(nextSlot);
        });
        tdH.append(hSel);
        tr.append(tdH);

        // Model (+ inline Werk provider) cell
        var tdM = el("td");
        tdM.append(buildInlineModelCell(slot, readOnly, onSet));
        tr.append(tdM);

        // Effort cell
        var tdE = el("td");
        var eSel = el("select", "sel mono");
        (catalog.efforts || ["", "low", "medium", "high"]).forEach(function (ef) {
          eSel.append(makeOption(ef, ef ? (EFFORT_ABBR[ef] || ef) : "—"));
        });
        eSel.value = slot.effort || "";
        eSel.disabled = readOnly;
        eSel.addEventListener("change", function () {
          var next = clone(slot);
          if (eSel.value) next.effort = eSel.value;
          else delete next.effort;
          onSet(next);
        });
        tdE.append(eSel);
        tr.append(tdE);

        // Action cell: reset to caller
        var tdAct = el("td");
        if (!readOnly) {
          tdAct.append(btn("x", "×", onClear, "초기화 (호출자 기본 caller." + sz + "으로)"));
        } else {
          tdAct.append(el("span", "tag bundle", "전역"));
        }
        tr.append(tdAct);
      } else {
        // Unset row: spans middle 3 columns + "+ 지정" action
        var tdSpan = el("td");
        tdSpan.colSpan = 3;
        var sinkBound = Api.harnessBinding(S.harness, sz);
        var spanWrap = el("div", "bm-sink-span");
        spanWrap.append(
          el("span", "bm-sink-lbl", "→ 호출자 기본 (caller." + sz + ")"),
          el("span", "bm-sink-prev", (HARNESS_SHORT[sinkBound.harness] || sinkBound.harness) + " · " + sinkBound.model)
        );
        tdSpan.append(spanWrap);
        tr.append(tdSpan);

        var tdAdd = el("td");
        if (!readOnly) {
          tdAdd.append(btn("btn soft-pri xs", "+ 지정", function () {
            var def = Api.harnessBinding(S.harness, sz);
            var ns = { harness: def.harness, model: def.model };
            if (def.provider) ns.provider = def.provider;
            if (def.effort) ns.effort = def.effort;
            onSet(ns);
          }, sz + " 티어 별도 지정"));
        } else {
          tdAdd.append(el("span", "tag fall", "싱크"));
        }
        tr.append(tdAdd);
      }
      return tr;
    }

    // ---- Bundle Inspector (Compact 4-Row Matrix Editor)
    function renderBundleInspector(box, headEl, closeBtn, isNew) {
      var bundle = isNew ? S.bundleDraft : findBundle(S.view, S.selected.name);
      if (!bundle) return;
      var isProjectRO = !isNew && S.scope === "project";

      headEl.append(
        el("b", "mono iname", isNew ? "새 전역 번들" : bundle.name),
        el("span", "tag " + (bundle.mode === "multi" ? "bundle" : "mine"), bundle.mode === "multi" ? "다중 티어" : "단일 슬롯"),
        el("span", "tag global-lock", "전역"),
        el("span", "sp")
      );
      if (isProjectRO) {
        headEl.append(btn("btn soft-pri xs", "전역 편집 ↗", function () {
          setScope("global", { type: "bundle", name: bundle.name });
        }));
      }
      headEl.append(closeBtn);
      box.append(headEl);

      var bEl = el("div", "insp-body");
      var errMsg = el("p", "ierr");
      errMsg.hidden = true;
      function showErr(t) { errMsg.textContent = t; errMsg.hidden = !t; }

      if (isProjectRO) {
        bEl.append(el("p", "hint", "전역 번들은 프로젝트에서 읽기 전용으로 상속됩니다. 상단 '전역 편집 ↗'으로 수정하세요."));
      }

      // Single compact metadata row: Name (+ Rename) + Mode toggle
      var metaBar = el("div", "bm-meta-bar");
      var nameInp = el("input", "inp mono");
      nameInp.type = "text";
      nameInp.value = bundle.name;
      nameInp.placeholder = "번들 이름 (예: team-fast)";
      nameInp.disabled = isProjectRO;
      metaBar.append(nameInp);

      if (!isNew && !isProjectRO) {
        metaBar.append(btn("btn xs", "이름변경", async function () {
          var nextName = nameInp.value.trim();
          if (nextName === bundle.name) return;
          var why = validateSlug(nextName, bundle.name);
          if (why) { showErr(why); return; }
          var oldName = bundle.name;
          await Api.renameBundleReferences(oldName, nextName);
          S.selected = { type: "bundle", name: nextName };
          edit("번들 이름: " + oldName + " → " + nextName, function (r) {
            r.bundles = r.bundles || {};
            r.bundles[nextName] = clone(r.bundles[oldName]);
            delete r.bundles[oldName];
            Object.keys(r.nodes || {}).forEach(function (n) {
              Object.keys(r.nodes[n]).forEach(function (sel) {
                var p = r.nodes[n][sel];
                if (p === oldName) r.nodes[n][sel] = nextName + (bundle.mode === "multi" ? ":*" : "");
                else if (p && p.indexOf(oldName + ":") === 0) r.nodes[n][sel] = nextName + p.slice(oldName.length);
              });
            });
          });
          toast("전역 및 프로젝트 참조를 \"" + nextName + "\"(으)로 변경했습니다.", "ok");
        }));
      }

      if (!isProjectRO) {
        metaBar.append(seg([
          { value: "multi", label: "다중" },
          { value: "single", label: "단일" }
        ], bundle.mode, function (nextMode) {
          if (nextMode === bundle.mode) return;
          if (isNew) { bundle.mode = nextMode; renderBody(); return; }
          edit("번들 " + bundle.name + " → " + (nextMode === "multi" ? "다중 티어" : "단일 슬롯"), function (r) {
            r.bundles = r.bundles || {};
            if (nextMode === "multi") {
              var fs = { harness: bundle.harness || "claude", model: bundle.model || "opus" };
              if (bundle.provider) fs.provider = bundle.provider;
              if (bundle.effort) fs.effort = bundle.effort;
              r.bundles[bundle.name] = { mode: "multi", slots: { large: fs } };
            } else {
              var pk = SIZES.find(function (sz) { return bundle.slots && bundle.slots[sz]; }) || "large";
              var src = (bundle.slots && bundle.slots[pk]) || Api.harnessBinding(S.harness, "large");
              var sg = { mode: "single", harness: src.harness, model: src.model };
              if (src.provider) sg.provider = src.provider;
              if (src.effort) sg.effort = src.effort;
              r.bundles[bundle.name] = sg;
            }
          });
        }, "번들 유형", "mode-seg"));
      }
      bEl.append(metaBar);

      // Matrix Table (4-row Multi-Tier OR 1-row Legacy Single-Slot)
      var editWrap = el("div", "bm-edit-wrap");
      var tbl = el("table", "bm-edit-tbl");
      var colgroup = document.createElement("colgroup");
      ["36px", "72px", "", "62px", "48px"].forEach(function (w) {
        var c = document.createElement("col");
        if (w) c.style.width = w;
        colgroup.append(c);
      });
      var thead = el("thead");
      var htr = el("tr");
      ["티어", "하네스", "모델 (Werk 프로바이더 인라인)", "강도", ""].forEach(function (t) {
        var th = el("th", "", t);
        th.scope = "col";
        htr.append(th);
      });
      thead.append(htr);
      tbl.append(colgroup, thead);

      var tbody = el("tbody");
      if (bundle.mode === "multi") {
        SIZES.forEach(function (sz) {
          var slot = bundle.slots && bundle.slots[sz];
          tbody.append(buildInlineSlotRow(sz, slot, isProjectRO, function (updatedSlot) {
            if (isNew) {
              bundle.slots = bundle.slots || {};
              bundle.slots[sz] = updatedSlot;
              renderBody();
              return;
            }
            edit(bundle.name + ":" + sz + " → " + updatedSlot.harness + " " + updatedSlot.model, function (r) {
              r.bundles = r.bundles || {};
              var curB = Api.normalizeBundle(r.bundles[bundle.name] || bundle);
              curB.mode = "multi";
              curB.slots[sz] = updatedSlot;
              r.bundles[bundle.name] = curB;
            });
          }, function () {
            if (isNew) {
              delete bundle.slots[sz];
              renderBody();
              return;
            }
            edit(bundle.name + ":" + sz + " → 호출자 기본 싱크", function (r) {
              if (r.bundles && r.bundles[bundle.name] && r.bundles[bundle.name].slots) {
                delete r.bundles[bundle.name].slots[sz];
              }
            });
          }));
        });
      } else {
        // Legacy single-slot: 1 compact row spanning * (S~XL)
        var singleSlot = {
          harness: bundle.harness || "claude",
          provider: bundle.provider || "",
          model: bundle.model || "opus",
          effort: bundle.effort || ""
        };
        var trS = el("tr", "bm-edit-row is-set");
        var tdT = el("td");
        var allTag = el("span", "sz", "*");
        allTag.title = "레거시 단일 슬롯 (S/M/L/XL 공통)";
        tdT.append(allTag);
        trS.append(tdT);

        var sCatalog = Api.HARNESS_CATALOG[singleSlot.harness] || Api.HARNESS_CATALOG.claude;
        var tdH = el("td");
        var hSel = el("select", "sel mono");
        Api.PALETTE_HARNESSES.forEach(function (h) { hSel.append(makeOption(h, HARNESS_SHORT[h] || h)); });
        hSel.value = singleSlot.harness;
        hSel.disabled = isProjectRO;
        hSel.addEventListener("change", function () {
          var nextH = hSel.value;
          var nextCat = Api.HARNESS_CATALOG[nextH];
          var nextDef = nextCat.defaults.large || { model: nextCat.models[0], effort: "high" };
          var upd = { mode: "single", harness: nextH, model: nextDef.model, effort: nextDef.effort || "" };
          if (nextH === "werk") upd.provider = nextDef.provider || "openrouter";
          if (isNew) {
            Object.assign(bundle, upd);
            renderBody();
            return;
          }
          edit("번들 " + bundle.name + " 수정", function (r) { r.bundles = r.bundles || {}; r.bundles[bundle.name] = upd; });
        });
        tdH.append(hSel);
        trS.append(tdH);

        var tdM = el("td");
        tdM.append(buildInlineModelCell(singleSlot, isProjectRO, function (updSlot) {
          var upd = {
            mode: "single",
            harness: updSlot.harness,
            provider: updSlot.harness === "werk" ? (updSlot.provider || undefined) : undefined,
            model: updSlot.model,
            effort: updSlot.effort || undefined
          };
          if (isNew) {
            Object.assign(bundle, upd);
            renderBody();
            return;
          }
          edit("번들 " + bundle.name + " 수정", function (r) { r.bundles = r.bundles || {}; r.bundles[bundle.name] = upd; });
        }));
        trS.append(tdM);

        var tdE = el("td");
        var eSel = el("select", "sel mono");
        (sCatalog.efforts || ["", "low", "medium", "high"]).forEach(function (ef) {
          eSel.append(makeOption(ef, ef ? (EFFORT_ABBR[ef] || ef) : "—"));
        });
        eSel.value = singleSlot.effort || "";
        eSel.disabled = isProjectRO;
        eSel.addEventListener("change", function () {
          if (isNew) { bundle.effort = eSel.value; renderBody(); return; }
          edit("번들 " + bundle.name + " 강도", function (r) {
            r.bundles = r.bundles || {};
            var c = clone(r.bundles[bundle.name] || bundle);
            c.mode = "single";
            if (eSel.value) c.effort = eSel.value; else delete c.effort;
            r.bundles[bundle.name] = c;
          });
        });
        tdE.append(eSel);
        trS.append(tdE);

        var tdTag = el("td");
        tdTag.append(el("span", "tag mine", "고정"));
        trS.append(tdTag);
        tbody.append(trS);
      }

      tbl.append(tbody);
      editWrap.append(tbl);
      bEl.append(editWrap);
      bEl.append(errMsg);

      // Compact 4-column Live Resolution Preview Strip
      if (!isNew && bundle.routes) {
        bEl.append(renderResolutionStrip("실시간 해석 미리보기", bundle.routes));
      } else if (isNew) {
        var draftRoutes = SIZES.map(function (sz) {
          if (bundle.mode === "single") {
            return {
              token: "(새 번들):" + sz, size: sz, bundle: "(new)", bundleMode: "single",
              resolutionSource: "bundle_single", harness: bundle.harness || S.harness,
              provider: bundle.provider || "", model: bundle.model || "-", effort: bundle.effort || "",
              hops: [{ from: sz, to: "단일 슬롯" }]
            };
          }
          var s = bundle.slots && bundle.slots[sz];
          if (s) {
            return {
              token: "(새 번들):" + sz, size: sz, bundle: "(new)", bundleMode: "multi",
              resolutionSource: "bundle_slot", harness: s.harness, provider: s.provider || "",
              model: s.model, effort: s.effort || "", hops: [{ from: sz, to: s.harness + "." + sz }]
            };
          }
          var cb = Api.harnessBinding(S.harness, sz);
          return {
            token: "(새 번들):" + sz, size: sz, bundle: "(new)", bundleMode: "multi",
            resolutionSource: "caller_sink", caller_fallthrough: true,
            harness: cb.harness, provider: cb.provider || "", model: cb.model, effort: cb.effort || "",
            hops: [{ from: sz, to: "caller." + sz }]
          };
        });
        bEl.append(renderResolutionStrip("생성 전 미리보기", draftRoutes));
      }

      if (!isNew && bundle.allInbound && bundle.allInbound.length) {
        bEl.append(el("p", "hint", "참조 중: " + bundle.allInbound.join(", ")));
      }
      box.append(bEl);

      var foot = el("div", "insp-foot");
      if (isNew) {
        foot.append(btn("btn pri sm", "전역 번들 추가", function () {
          var nm = nameInp.value.trim();
          var why = validateSlug(nm, "");
          if (why) { showErr(why); nameInp.focus(); return; }
          if (bundle.mode === "single" && (!bundle.model || !bundle.model.trim())) {
            showErr("단일 슬롯 번들에는 모델이 필요합니다.");
            return;
          }
          var payload = bundle.mode === "multi"
            ? { mode: "multi", slots: clone(bundle.slots || {}) }
            : {
                mode: "single",
                harness: bundle.harness || "claude",
                provider: bundle.harness === "werk" ? (bundle.provider || undefined) : undefined,
                model: bundle.model,
                effort: bundle.effort || undefined
              };
          S.bundleDraft = null;
          S.selected = { type: "bundle", name: nm };
          edit("전역 번들 " + nm + " 추가", function (r) {
            r.bundles = r.bundles || {};
            r.bundles[nm] = payload;
          });
        }));
        foot.append(btn("btn ghost sm", "취소", function () { select(null); }));
      } else if (!isProjectRO) {
        foot.append(btn("btn danger sm", "번들 삭제", function () {
          if (bundle.allInbound && bundle.allInbound.length) {
            showErr("아직 " + bundle.allInbound.join(", ") + "에서 참조 중입니다.");
            return;
          }
          S.selected = null;
          edit("번들 " + bundle.name + " 삭제", function (r) {
            if (r.bundles) delete r.bundles[bundle.name];
          });
        }));
      }
      box.append(foot);
    }

    function renderInspector() {
      var box = el("aside", "insp");
      var headEl = el("div", "insp-hd");
      var closeBtn = btn("x close", "×", function () { select(null); }, "인스펙터 닫기");
      if (S.selected.type === "node") {
        var node = findNode(S.view, S.selected.name);
        if (node) renderNodeInspector(box, headEl, closeBtn, node);
      } else {
        renderBundleInspector(box, headEl, closeBtn, S.selected.type === "newbundle");
      }
      return box;
    }

    // ---- Focus, Trace Dock, Drag & Drop
    function focusOf() {
      if (S.hover) return S.hover;
      if (S.selected && S.selected.type === "node") return { type: "node", name: S.selected.name };
      if (S.selected && S.selected.type === "bundle") return { type: "bundle", name: S.selected.name };
      return null;
    }

    function applyFocus() {
      var wrap = body.querySelector(".stage-wrap");
      if (wrap && S.view) {
        var focus = focusOf();
        var lit = litFor(S.view, focus);
        wrap.classList.toggle("focusing", !!focus);
        wrap.querySelectorAll("[data-id]").forEach(function (n) {
          n.classList.toggle("lit", !!focus && !!lit.ids[n.dataset.id]);
        });
        wrap.querySelectorAll(".wire, .wlabel").forEach(function (w) {
          w.classList.toggle("lit", !!focus && !!lit.keys[w.dataset.key]);
        });
      }
      renderTrace();
    }

    function routeChips(route) {
      var wrap = el("span", "route");
      if (route.error) {
        wrap.append(el("code", "hop", route.token), el("span", "arrow", "→"), el("span", "err", route.error));
        return wrap;
      }
      wrap.append(el("code", "hop start", route.token));
      var hops = route.hops || [];
      hops.forEach(function (hop, i) {
        wrap.append(el("span", "arrow", "→"));
        var isFall = hop.via === "caller" || hop.via === "caller_sink" || hop.via === "fallthrough";
        var chip = el("code", "hop" + (isFall ? " fall" : "") + (i === hops.length - 1 ? " end" : ""), hop.to);
        wrap.append(chip);
      });
      wrap.append(el("span", "binding", formatBinding(route)));
      return wrap;
    }

    function renderTrace() {
      var trace = dock.querySelector(".trace");
      if (!trace) return;
      trace.replaceChildren(el("span", "tlbl", "실시간 트레이스 (" + (HARNESS_SHORT[S.harness] || S.harness) + "):"));
      var focus = focusOf();
      if (!S.view || !focus) {
        trace.append(el("span", "hint", "노드나 번들을 선택하면 4-크기 해석 트레이스를 볼 수 있습니다."));
        return;
      }
      var routes = [];
      if (focus.type === "node") {
        var node = findNode(S.view, focus.name);
        if (node) routes = node.size ? node.routes.filter(function (r) { return r.size === node.size; }) : node.routes;
      } else if (focus.type === "bundle") {
        var bnd = findBundle(S.view, focus.name);
        if (bnd) routes = bnd.routes || [];
      } else if (focus.type === "bare") {
        var brow = (S.view.bare || []).find(function (b) { return b.size === focus.size; });
        if (brow) routes = [brow.route];
      }
      if (!routes.length) {
        trace.append(el("span", "hint", "직접 해석 경로 없음"));
        return;
      }
      var lines = el("div", "tlines");
      routes.forEach(function (r) {
        var line = el("div", "tline");
        line.append(routeChips(r));
        lines.append(line);
      });
      trace.append(lines);
    }

    function renderDock() {
      dock.replaceChildren();
      var s = sc();
      var changed = dirty(S.scope);
      var count = diffCount(norm(s.cur), norm(s.saved));
      dock.append(el("div", "trace"));

      var bar = el("div", "dirty" + (changed ? " on" : ""));
      var info = el("span", "dinfo");
      var scopeLbl = S.scope === "global" ? "전역" : "프로젝트";
      if (changed) {
        info.append(
          el("i", "pulse"),
          el("b", "", "미저장 변경 " + count + "건"),
          el("span", "dim dl", s.label ? (" · " + s.label) : "")
        );
      } else {
        info.append(el("span", "dim", "저장됨 · " + scopeLbl + " · 리비전 " + (s.revision || "…")));
      }
      bar.append(info, el("span", "sp"));

      var undoBtn = btn("btn ghost sm", "실행 취소" + (s.undo.length ? " (" + s.undo.length + ")" : ""), undo, "Ctrl+Z");
      undoBtn.disabled = !s.undo.length;
      var discBtn = btn("btn ghost sm", "변경 버리기", discard);
      discBtn.disabled = !changed;
      var saveBtn = btn("btn pri sm", S.saving ? "저장 중…" : "저장", save);
      saveBtn.disabled = !changed || S.saving || Boolean(S.view && S.view.error);

      bar.append(undoBtn, discBtn, saveBtn);
      dock.append(bar);
      renderTrace();
      card.style.setProperty("--dock-h", dock.offsetHeight + "px");
    }

    function renderBody() {
      body.replaceChildren();
      if (resizeObserver) { resizeObserver.disconnect(); resizeObserver = null; }
      if (S.loadError) {
        body.append(el("p", "note bad", S.loadError), btn("btn sm", "다시 시도", function () { init(true); }));
        return;
      }
      if (S.loading || !S.view) {
        body.append(el("p", "note", "티어 라우팅 그래프를 불러오는 중…"));
        return;
      }

      var view = S.view;
      var wrap = el("div", "stage-wrap" + (S.selected ? " has-insp" : ""));
      var main = el("div", "main");

      if (S.scope === "project" && view.inherits && norm(sc().cur) === null) {
        main.append(el("div", "note info", "전역 라우팅을 상속 중입니다. 프로젝트 노드를 수정하면 프로젝트 오버라이드가 생성되며 번들은 전역에서 상속합니다."));
      }
      if (S.scope === "project" && view.bare) {
        main.append(renderBareCard());
      }
      var scroller = renderGraph();
      main.append(scroller);
      main.append(renderBundleMatrixCard());
      wrap.append(main);
      if (S.selected) wrap.append(renderInspector());
      body.append(wrap);

      requestAnimationFrame(function () {
        drawWires();
        applyFocus();
      });
      if (typeof ResizeObserver === "function") {
        resizeObserver = new ResizeObserver(function () {
          requestAnimationFrame(drawWires);
        });
        var g = scroller.querySelector(".graph");
        if (g) resizeObserver.observe(g);
      }
    }

    function renderAll() {
      renderStatus();
      renderScopeBar();
      renderToolBar();
      renderBody();
      renderDock();
    }

    // ---- Drag-to-Wire Rubber Band
    function evalDrop(src, zone) {
      var parts = zone.split(":");
      var kind = parts[0];
      if (kind === "caller") {
        if (src.type === "node") {
          var node = findNode(S.view, src.name);
          if (node && node.kind !== "user" && node.defaults && node.defaults["*"]) {
            return { ok: false, reason: "기본 제공값(" + node.defaults["*"] + ")이 있는 플레이북 노드는 호출자로 지울 수 없습니다." };
          }
        }
        return { ok: true, ptr: "", text: "호출자 (" + S.harness + ".*)" };
      }
      if (kind === "harness") {
        var ptrH = parts[1] + "." + parts[2];
        return { ok: true, ptr: ptrH, text: ptrH };
      }
      if (kind === "bundle") {
        var bName = parts[1], bSize = parts[2] || "*";
        var bObj = findBundle(S.view, bName);
        var ptrB = (bObj && bObj.mode === "single") ? bName : (bName + ":" + bSize);
        return { ok: true, ptr: ptrB, text: ptrB };
      }
      if (kind === "node") {
        if (src.type === "bare") return { ok: false, reason: "기본 크기(bare)는 하네스·번들·호출자만 가리킬 수 있습니다." };
        var chk = nodeTargetCheck(S.view, src.name, parts[1]);
        return { ok: chk.ok, reason: chk.reason, ptr: parts[1] + ":*", text: parts[1] + ":*" };
      }
      return { ok: false, reason: "알 수 없는 대상" };
    }

    function attachDrag() {
      var dragState = null;
      var svgR = svgEl("svg");
      var pathR = svgEl("path");
      pathR.setAttribute("class", "rubber-path");
      var dotR = svgEl("circle");
      dotR.setAttribute("class", "rubber-dot");
      dotR.setAttribute("r", "4");
      svgR.append(pathR, dotR);
      var tip = el("div", "dragtip");
      rubberLayer.append(svgR, tip);

      function startDrag(ev, src, originEl) {
        ev.preventDefault();
        var r = originEl.getBoundingClientRect();
        dragState = { src: src, x0: r.left + r.width / 2, y0: r.top + r.height / 2, zone: null, res: null };
        S.drag = dragState;
        card.classList.add("dragging");
        document.body.classList.add("tr-dragging");
        rubberLayer.classList.add("on");
        body.querySelectorAll("[data-drop]").forEach(function (z) {
          var res = evalDrop(src, z.dataset.drop);
          z.classList.add(res.ok ? "dz-ok" : "dz-no");
        });
        moveDrag(ev);
      }

      function moveDrag(ev) {
        if (!dragState) return;
        var x = ev.clientX, y = ev.clientY;
        var dx = Math.max(30, Math.abs(x - dragState.x0) * 0.45);
        pathR.setAttribute("d", "M" + dragState.x0 + "," + dragState.y0 + " C" + (dragState.x0 + dx) + "," + dragState.y0 + " " + (x - dx) + "," + y + " " + x + "," + y);
        dotR.setAttribute("cx", String(x));
        dotR.setAttribute("cy", String(y));

        body.querySelectorAll(".dz-hot").forEach(function (n) { n.classList.remove("dz-hot"); });
        var hit = document.elementFromPoint(x, y);
        var zEl = hit && hit.closest && hit.closest("[data-drop]");
        if (zEl) {
          zEl.classList.add("dz-hot");
          var res = evalDrop(dragState.src, zEl.dataset.drop);
          dragState.zone = zEl;
          dragState.res = res;
          pathR.classList.toggle("no", !res.ok);
          dotR.classList.toggle("no", !res.ok);
          tip.className = "dragtip " + (res.ok ? "ok" : "no");
          tip.textContent = res.ok ? ("→ " + res.text) : res.reason;
          tip.style.left = Math.min(window.innerWidth - 260, x + 14) + "px";
          tip.style.top = (y + 14) + "px";
          tip.hidden = false;
        } else {
          dragState.zone = null;
          dragState.res = null;
          pathR.classList.remove("no");
          dotR.classList.remove("no");
          tip.hidden = true;
        }
      }

      function endDrag() {
        if (!dragState) return;
        var d = dragState;
        dragState = null;
        S.drag = null;
        card.classList.remove("dragging");
        document.body.classList.remove("tr-dragging");
        rubberLayer.classList.remove("on");
        tip.hidden = true;
        body.querySelectorAll(".dz-ok, .dz-no, .dz-hot").forEach(function (n) {
          n.classList.remove("dz-ok", "dz-no", "dz-hot");
        });
        if (d.zone && d.res && d.res.ok) {
          if (d.src.type === "node") {
            edit(d.src.name + " → " + (d.res.ptr || "호출자"), function (r) { setPtr(r, d.src.name, "*", d.res.ptr); });
            toast(d.src.name + " → " + (d.res.ptr || "호출자"), "ok", true);
          } else {
            setBare(d.src.size, d.res.ptr);
            toast("기본 " + d.src.size + " → " + (d.res.ptr || "호출자"), "ok", true);
          }
        }
      }

      body.addEventListener("pointerdown", function (ev) {
        var port = ev.target.closest("[data-port]");
        if (!port || ev.button !== 0) return;
        var nodeEl = port.closest("[data-node]");
        var bareEl = port.closest("[data-bare]");
        if (nodeEl) startDrag(ev, { type: "node", name: nodeEl.dataset.node }, port);
        else if (bareEl) startDrag(ev, { type: "bare", size: bareEl.dataset.bare }, port);
      });
      window.addEventListener("pointermove", moveDrag);
      window.addEventListener("pointerup", endDrag);
      window.addEventListener("pointercancel", endDrag);
    }

    // ---- Body interactions
    function focusTarget(target) {
      var n = target.closest && target.closest("[data-node]");
      var r = target.closest && target.closest("[data-bare]");
      var t = target.closest && target.closest(".term[data-id]");
      if (n) return { type: "node", name: n.dataset.node };
      if (r) return { type: "bare", size: r.dataset.bare };
      if (t) {
        if (t.dataset.bundle) return { type: "bundle", name: t.dataset.bundle };
        return { type: "terminal", id: t.dataset.id };
      }
      return null;
    }

    body.addEventListener("mouseover", function (e) {
      if (S.drag) return;
      var next = focusTarget(e.target);
      if (JSON.stringify(next) !== JSON.stringify(S.hover)) { S.hover = next; applyFocus(); }
    });
    body.addEventListener("mouseleave", function () {
      if (!S.drag && S.hover) { S.hover = null; applyFocus(); }
    });
    body.addEventListener("click", function (e) {
      if (S.drag) return;
      var b = e.target.closest && e.target.closest(".term[data-bundle]");
      if (b) select({ type: "bundle", name: b.dataset.bundle });
    });

    window.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && !S.drag && S.selected) select(null);
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "z" && !(e.target.closest && e.target.closest("input, select, textarea"))) {
        e.preventDefault();
        undo();
      }
    });

    attachDrag();
    init(false);

    return {
      resetDemo: function () {
        Api.resetDemo();
        init(false);
        toast("데모 데이터를 초기 상태로 되돌렸습니다.", "ok");
      }
    };
  }

  document.addEventListener("DOMContentLoaded", function () {
    var stage = document.getElementById("tierStage");
    var editor = mountTierEditor(stage);

    var failChk = document.getElementById("failToggle");
    if (failChk) {
      failChk.addEventListener("change", function () {
        Api.setFailMode(failChk.checked);
      });
    }

    var resetBtn = document.getElementById("resetBtn");
    if (resetBtn) {
      resetBtn.addEventListener("click", function () {
        editor.resetDemo();
      });
    }

    var themeBtn = document.getElementById("themeBtn");
    var themeLbl = document.getElementById("themeLbl");
    if (themeBtn) {
      themeBtn.addEventListener("click", function () {
        var root = document.documentElement;
        var isDark = root.getAttribute("data-theme") !== "light";
        var next = isDark ? "light" : "dark";
        root.setAttribute("data-theme", next);
        themeLbl.textContent = next === "dark" ? "라이트 모드" : "다크 모드";
      });
    }
  });
})();
