// --- Home tutorial hub & Page 0 workflow selector ---------------------------
// Local Home (data-mode="index", data-sysopen) hosts .wob-stage (.wob +
// Release Notes slots). First-run Page 0 gates via window.WsWorkflowModeUI
// before hub mutations when global_workflow_mode.source_scope === "builtin";
// LAN viewers keep plain Home. Also maintains data-home-rail and shell tour.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var DONE_KEY = "dashboard.onboarding_completed";
  var PACK_KEY = "dashboard.companion_pack";
  var LEVEL_KEY = "dashboard.companion_level";
  var ENABLED_KEY = "dashboard.companion_enabled";
  var LANG_KEY = "workflow.lang";
  var LEVELS = ["off", "messenger", "avatar"];
  var CACHE_KEY = "ws.onboarding.done";
  var HOME_RAIL = "data-home-rail";
  var GROUPS = [
    { id: "basic", label: "js.onboarding.toc.basic" },
    { id: "advanced", label: "js.onboarding.toc.advanced" }
  ];
  var CHAPTERS = [
    { id: "harness", group: "basic", kind: "setup", label: "js.onboarding.step.harness", deepLink: "/settings?section=account" },
    { id: "workflow", group: "basic", kind: "setup", label: "js.onboarding.step.workflow", deepLink: "/settings?section=workflow" },
    { id: "vrm", group: "basic", kind: "setup", label: "js.onboarding.step.companion", deepLink: "/settings?section=companion" },
    { id: "tier-routing", group: "advanced", kind: "advanced", label: "js.onboarding.step.tier_routing", deepLink: "/settings?section=tier_routing" },
    { id: "compaction", group: "advanced", kind: "advanced", label: "js.onboarding.step.compaction", deepLink: "/settings?section=compaction" },
    { id: "worktree", group: "advanced", kind: "advanced", label: "js.onboarding.step.worktree", deepLink: "/settings?section=execution" },
    { id: "review-gates", group: "advanced", kind: "advanced", label: "js.onboarding.step.review_gates", deepLink: "/settings?section=review" }
  ];
  var BASIC = CHAPTERS.filter(function (c) { return c.group === "basic"; });
  var controller = null;

  function t(key) {
    if (typeof window.wsT === "function") return window.wsT.apply(null, arguments);
    return key;
  }
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null && text !== "") n.textContent = text;
    return n;
  }
  function button(cls, text, onClick) {
    var b = el("button", cls, text);
    b.type = "button";
    if (onClick) b.addEventListener("click", function (e) { e.preventDefault(); onClick(e); });
    return b;
  }
  // api answers {ok, status, data} and never rejects.
  function api(url, opts) {
    var o = Object.assign({ credentials: "same-origin", cache: "no-store" }, opts || {});
    var p;
    try { p = window.fetch(url, o); } catch (_) { return Promise.resolve({ ok: false, status: 0, data: null }); }
    return Promise.resolve(p).then(function (res) {
      return Promise.resolve(res.text()).then(function (txt) {
        var data = null;
        try { data = txt ? JSON.parse(txt) : null; } catch (_) { data = null; }
        return { ok: !!res.ok, status: res.status, data: data };
      });
    }).catch(function () { return { ok: false, status: 0, data: null }; });
  }
  function postJson(url, body) {
    return api(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });
  }
  function setConfig(key, value) {
    return postJson("/api/config/set", { scope: "global", key: key, value: value });
  }
  function activeProjectInfo() {
    var pdoc = document, base = { target: "", name: "", worktree: "" }, W = wui();
    try { if (window.parent && window.parent !== window && window.parent.document) pdoc = window.parent.document; } catch (_) {}
    if (window.WsShell && typeof window.WsShell.railActiveWorkspace === "function") {
      try { base = window.WsShell.railActiveWorkspace(pdoc) || base; } catch (_) {}
    }
    return W && typeof W.resolveActiveProjectInfo === "function" ? W.resolveActiveProjectInfo(pdoc, base) : base;
  }
  function chapterIndex(list, id) {
    for (var i = 0; i < list.length; i++) if (list[i].id === id) return i;
    return -1;
  }
  function wui() {
    var m = window.WsWorkflowModeUI;
    return m && typeof m.renderPage0 === "function" ? m : null;
  }
  function setConfigWith(key, value, opts) {
    opts = opts || {};
    var scope = opts.scope || "global";
    var body = { scope: scope, key: key, value: value };
    if (scope === "project") {
      var target = opts.target || activeProjectInfo().target;
      if (!target) return Promise.resolve({ ok: false, status: 404, data: null });
      body.target = target;
    }
    if (opts.selectors && Object.keys(opts.selectors).length) body.selectors = opts.selectors;
    return postJson("/api/config/set", body);
  }
  function resetConfig(key, opts) {
    opts = opts || {};
    var scope = opts.scope || "global";
    var body = { scope: scope, key: key };
    if (scope === "project") {
      var target = opts.target || activeProjectInfo().target;
      if (!target) return Promise.resolve({ ok: false, status: 404, data: null });
      body.target = target;
    }
    if (opts.selectors && Object.keys(opts.selectors).length) body.selectors = opts.selectors;
    return postJson("/api/config/reset", body);
  }
  function entryOf(snapshot, key, harness) {
    var list = snapshot && Array.isArray(snapshot.entries) ? snapshot.entries : [];
    var fallback = null;
    for (var i = 0; i < list.length; i++) {
      var item = list[i];
      if (!item || item.key !== key) continue;
      var h = item.selectors && typeof item.selectors.harness === "string" ? item.selectors.harness : "";
      if (harness) {
        if (h === harness) return item;
        if (!fallback && !h) fallback = item;
      } else {
        if (!h || h === "*") return item;
        if (!fallback) fallback = item;
      }
    }
    return fallback;
  }
  function entryValue(snapshot, key, harness) {
    var item = entryOf(snapshot, key, harness);
    return item ? item.value : undefined;
  }
  function truthy(v) { return v === true || v === "true"; }

  function chapters() {
    return CHAPTERS.map(function (c) {
      return { id: c.id, group: c.group, kind: c.kind, label: c.label, deepLink: c.deepLink };
    });
  }
  // levelOf answers the companion level the facts hold: the stored
  // dashboard.companion_level, else (an older daemon) the legacy enabled
  // flag, on meaning avatar, as WsCompanion.levelOf reads it.
  function levelOf(f) {
    f = f || {};
    if (LEVELS.indexOf(f.companionLevel) >= 0) return f.companionLevel;
    return f.companionOn ? "avatar" : "off";
  }
  // status answers which Basic setup chapters are done: one ready harness, a
  // configured workflow language, and a companion at the messenger level or at
  // the avatar level with a pack picked (plus tour completion).
  function status(f) {
    f = f || {};
    var level = levelOf(f);
    return {
      harness: f.readyCount > 0,
      workflow: !!(f.workflowLang && String(f.workflowLang).trim()),
      vrm: level === "messenger" || (level === "avatar" && !!f.companionPack),
      tour: !!f.completed
    };
  }
  // initialChapter picks the chapter Home opens on: the first unfinished Basic
  // step, or Chapter 3 (Companion & Tour) if all Basic items are set before
  // completion, or Chapter 1 once setup is finished.
  function initialChapter(f, list) {
    if (!f || f.forced || f.completed) return 0;
    var s = status(f), all = list || CHAPTERS;
    var basic = all.filter(function (c) { return c.group === "basic"; });
    if (!basic.length) return 0;
    for (var i = 0; i < basic.length; i++) if (!s[basic[i].id]) return all.indexOf(basic[i]);
    return all.indexOf(basic[basic.length - 1]);
  }
  function forcedQuery(search) { return /(?:^|[?&])onboarding=1(?:&|$)/.test(String(search || "")); }
  function forcedByUrl() {
    if (forcedQuery(location.search)) return true;
    try { return window.parent !== window && forcedQuery(window.parent.location.search); } catch (_) { return false; }
  }
  function readCache() { try { return window.localStorage.getItem(CACHE_KEY) === "1"; } catch (_) { return false; } }
  function writeCache(on) {
    try { if (on) window.localStorage.setItem(CACHE_KEY, "1"); else window.localStorage.removeItem(CACHE_KEY); } catch (_) {}
  }
  function framedInShell() {
    try { return document.documentElement.hasAttribute("data-frame") && window.parent !== window && !!window.parent.WsShell; } catch (_) { return false; }
  }
  function openSettings(href) {
    if (typeof window.wsOpenSettings === "function") window.wsOpenSettings(href);
    else location.href = href;
  }
  function visible(n) {
    if (!n || n.hidden) return false;
    try { if (n.getClientRects && n.getClientRects().length === 0) return false; } catch (_) {}
    return true;
  }
  function groupLabelKey(groupId) {
    for (var i = 0; i < GROUPS.length; i++) if (GROUPS[i].id === groupId) return GROUPS[i].label;
    return GROUPS[0].label;
  }
  function rememberInSnap(snap, key, value, harness) {
    if (!snap || !Array.isArray(snap.entries)) return;
    var list = snap.entries;
    for (var i = 0; i < list.length; i++) {
      var item = list[i];
      if (!item || item.key !== key) continue;
      var h = item.selectors && typeof item.selectors.harness === "string" ? item.selectors.harness : "";
      if ((harness && h === harness) || (!harness && (!h || h === "*"))) {
        item.value = value;
        return;
      }
    }
    var entry = { key: key, value: value };
    if (harness) entry.selectors = { harness: harness };
    list.push(entry);
  }

  function Controller(grid) {
    this.grid = grid;
    this.observer = null;
    this.landing = null;
    this.stage = null;
    this.node = null;
    this.parts = null;
    this.list = chapters();
    this.index = -1;
    this.view = "hub";
    this.stepApi = null;
    this.page0Api = null;
    this.rnApi = null;
    this.token = 0;
    this.modeGen = 0;
    this.savingMode = false;
    this.lastModeSig = "";
    this.state = {};
    this.facts = {};
    this.userMoved = false;
    this.forceNext = forcedByUrl();
    this.autoSeedTried = false;
    this.listeners = [];
    this.watchers = [];
    this.shown = true;
    this.seen = typeof document === "undefined" || document.visibilityState !== "hidden";
    this.checking = false;
    this.stopped = false;
  }
  var P = Controller.prototype;

  P.start = function () {
    var self = this;
    if (typeof window.MutationObserver === "function") {
      this.observer = new window.MutationObserver(function () { self.sync(); });
      this.observer.observe(this.grid, { childList: true });
    }
    this.onHide = function (e) { if (!e || !e.persisted) self.stop(); };
    this.onMessage = function (e) { self.message(e); };
    this.onStorage = function (e) { if (!e || e.key === CACHE_KEY || e.key == null) self.revalidate(); };
    this.onVis = function () { self.visibility(); };
    window.addEventListener("pagehide", this.onHide);
    window.addEventListener("message", this.onMessage);
    window.addEventListener("storage", this.onStorage);
    document.addEventListener("visibilitychange", this.onVis);
    this.sync();
  };
  P.stop = function () {
    this.stopped = true;
    this.token++;
    if (this.observer) { this.observer.disconnect(); this.observer = null; }
    if (this.onHide) window.removeEventListener("pagehide", this.onHide);
    if (this.onMessage) window.removeEventListener("message", this.onMessage);
    if (this.onStorage) window.removeEventListener("storage", this.onStorage);
    if (this.onVis) document.removeEventListener("visibilitychange", this.onVis);
    this.onHide = this.onMessage = this.onStorage = this.onVis = null;
    this.clear();
    this.landing = null;
    this.listeners = [];
    this.watchers = [];
  };
  P.sync = function () {
    if (this.stopped) return;
    var landing = this.grid.querySelector(".dlanding");
    if (landing === this.landing && (!landing || !this.stage || landing.contains(this.stage))) return;
    this.clear();
    this.landing = landing;
    if (landing) this.mount();
  };
  P.mount = function () {
    var token = ++this.token;
    this.modeGen++;
    this.savingMode = false;
    this.userMoved = false;
    this.lastModeSig = "";
    this.list = chapters();
    this.facts = { completed: readCache(), readyCount: 0, workflowLang: "", companionOn: false, companionLevel: "", companionPack: "" };
    var deferGate = !!(wui() && !this.facts.completed && !this.forceNext);
    this.renderCard(deferGate ? "loading" : "hub");
    if (!deferGate) {
      if (this.forceNext) { this.forceNext = false; this.userMoved = true; this.go(0, false); }
      else if (this.facts.completed) this.go(0, false);
      else this.waiting();
    }
    this.load(token);
  };
  P.effectiveSnapshot = function () { return this.state.projectSnapshot || this.state.snapshot || null; };
  P.runAutoSeed = function (token, gen) {
    var self = this, globalSnap = this.state.snapshot;
    if (this.autoSeedTried || !globalSnap || !NS.workflow || typeof NS.workflow.autoSeedLang !== "function") return Promise.resolve();
    this.autoSeedTried = true;
    return NS.workflow.autoSeedLang({
      globalSnap: globalSnap, projectSnap: this.state.projectSnapshot, setConfig: setConfig,
      remember: function (key, value) {
        rememberInSnap(self.state.snapshot, key, value, "");
        if (self.state.projectSnapshot) rememberInSnap(self.state.projectSnapshot, key, value, "");
        self.fact(key, value);
      }
    }).then(function () { if (token === self.token && !self.stopped && gen === self.modeGen) self.marks(); });
  };
  P.clearSnaps = function () { this.snapPromise = null; this.projSnapPromise = null; };
  P.stale = function (token, gen, snapP, projP) {
    return token !== this.token || this.stopped || this.savingMode || gen !== this.modeGen ||
      (snapP && this.snapPromise && this.snapPromise !== snapP) ||
      (projP && this.projSnapPromise && this.projSnapPromise !== projP);
  };
  P.load = function (token) {
    var self = this, H = NS.harness, gen = this.modeGen;
    this.clearSnaps();
    var snapP = this.snapshot(), projP = this.projectSnapshot();
    var harness = H && H.load ? H.load(api) : Promise.resolve({ choices: null, status: null });
    return Promise.all([snapP, projP, harness]).then(function (r) {
      if (self.stale(token, gen, snapP, projP)) return;
      self.state.harnessRaw = r[2]; self.state.harnessAt = Date.now();
      self.state.harness = H && H.aggregate ? H.aggregate(r[2].choices, r[2].status) : { readyCount: 0 };
      self.apply(r[0], r[1]); self.syncModeUi();
      var W = wui();
      if (W && !self.userMoved && W.shouldShowPage0(r[0], self.facts.completed)) { self.showPage0(false); return; }
      if (self.view !== "hub") self.showHub();
      return self.runAutoSeed(token, gen).then(function () {
        if (self.stale(token, gen) || self.view !== "hub") return;
        if (self.stepApi && typeof self.stepApi.sync === "function") self.stepApi.sync();
        var want = initialChapter(self.facts, self.list);
        if ((!self.userMoved && want !== self.index) || self.index < 0) self.go(want, false);
      });
    });
  };
  P.snapshot = function () {
    var self = this;
    if (!this.snapPromise) {
      var token = this.token, gen = this.modeGen;
      var p = api("/api/config/snapshot?scope=global").then(function (r) {
        if (token !== self.token || self.stopped || gen !== self.modeGen || self.snapPromise !== p) return null;
        var snap = r.ok ? r.data : null;
        if (snap) self.state.snapshot = snap; else self.snapPromise = null;
        return snap;
      });
      this.snapPromise = p;
    }
    return this.snapPromise;
  };
  P.projectSnapshot = function () {
    var self = this;
    if (!this.projSnapPromise) {
      var info = activeProjectInfo(), W = wui();
      var url = W && typeof W.projectSnapshotUrl === "function"
        ? W.projectSnapshotUrl(info)
        : (info.target ? "/api/config/snapshot?scope=project&target=" + encodeURIComponent(info.target) : "");
      if (!url) { self.state.projectSnapshot = null; this.projSnapPromise = Promise.resolve(null); }
      else {
        var token = this.token, gen = this.modeGen;
        var p = api(url).then(function (r) {
          if (token !== self.token || self.stopped || gen !== self.modeGen || self.projSnapPromise !== p) return null;
          var snap = r.ok && r.data && (Array.isArray(r.data.entries) || r.data.workspace_workflow_mode) ? r.data : null;
          self.state.projectSnapshot = snap; return snap;
        });
        this.projSnapPromise = p;
      }
    }
    return this.projSnapPromise;
  };
  P.config = function (key) {
    return this.snapshot().then(function (snap) { return entryValue(snap, key); });
  };
  P.apply = function (snap, projSnap) {
    var f = this.facts;
    snap = snap || this.state.snapshot || null;
    projSnap = projSnap !== undefined ? projSnap : (this.state.projectSnapshot || null);
    if (snap) {
      f.completed = truthy(entryValue(snap, DONE_KEY));
      writeCache(f.completed);
      f.companionOn = truthy(entryValue(snap, ENABLED_KEY));
      var level = entryValue(snap, LEVEL_KEY);
      f.companionLevel = typeof level === "string" ? level : "";
      var pack = entryValue(snap, PACK_KEY);
      f.companionPack = typeof pack === "string" ? pack : "";
    }
    var lang = entryValue(projSnap, LANG_KEY);
    if (lang == null || String(lang).trim() === "") lang = entryValue(snap, LANG_KEY);
    f.workflowLang = typeof lang === "string" ? lang.trim() : "";
    f.readyCount = this.state.harness ? this.state.harness.readyCount || 0 : 0;
    this.marks();
  };
  P.afterRefresh = function (prevId, redrawOpen) {
    var modeChanged = this.syncModeUi();
    if (this.view === "page0") { if (this.page0Api) this.page0Api.update(this.state.snapshot || this.state.projectSnapshot); return; }
    if (this.view !== "hub") return;
    if (modeChanged) {
      var nextIdx = prevId ? chapterIndex(this.list, prevId) : this.index;
      this.go(nextIdx < 0 ? 0 : nextIdx, false);
    } else if (redrawOpen) {
      var c = this.list[this.index];
      if (c && c.id !== "tier-routing") this.go(this.index, false);
    }
  };
  P.revalidate = function () {
    if (this.stopped || this.checking || this.savingMode || !this.landing) return Promise.resolve();
    var self = this, token = this.token, gen = this.modeGen;
    this.checking = true; this.clearSnaps();
    var snapP = this.snapshot(), projP = this.projectSnapshot();
    return Promise.all([snapP, projP]).then(function (r) {
      self.checking = false;
      if (self.stale(token, gen, snapP, projP) || !r[0]) return;
      var prevId = self.list[self.index] ? self.list[self.index].id : "";
      self.apply(r[0], r[1]); self.afterRefresh(prevId, false);
    });
  };
  P.settingsClosed = function () {
    if (this.stopped || this.savingMode || !this.landing) return;
    var self = this, token = this.token, gen = this.modeGen, H = NS.harness;
    this.clearSnaps();
    var snapP = this.snapshot(), projP = this.projectSnapshot();
    var harness = H && H.load ? H.load(api) : Promise.resolve(null);
    return Promise.all([snapP, projP, harness]).then(function (r) {
      if (self.stale(token, gen, snapP, projP)) return;
      if (r[2] && H.aggregate) {
        self.state.harnessRaw = r[2]; self.state.harnessAt = Date.now();
        self.state.harness = H.aggregate(r[2].choices, r[2].status);
      }
      var prevId = self.list[self.index] ? self.list[self.index].id : "";
      self.apply(r[0], r[1]); self.afterRefresh(prevId, true);
    });
  };
  P.message = function (e) {
    if (!e || e.source !== window.parent || e.origin !== location.origin) return;
    var m = window.WsShell && typeof window.WsShell.message === "function" ? window.WsShell.message(e.data) : null;
    if (!m) return;
    if (m.wsShell === "shown") {
      this.shown = !!m.shown;
      this.visibility();
      if (m.shown) this.revalidate();
    } else if (m.wsShell === "settings-closed") {
      this.settingsClosed();
    } else if (m.wsShell === "onboarding-state") {
      this.listeners.slice().forEach(function (fn) { try { fn(m); } catch (_) {} });
    }
  };
  P.visibility = function () {
    var seen = this.shown && document.visibilityState !== "hidden";
    if (seen === this.seen) return;
    this.seen = seen;
    this.watchers.slice().forEach(function (fn) { try { fn(seen); } catch (_) {} });
  };

  P.disposePage0 = function () {
    var api = this.page0Api;
    this.page0Api = null;
    if (api && typeof api.dispose === "function") { try { api.dispose(); } catch (_) {} }
  };
  P.clear = function () {
    this.disposeStep();
    this.disposePage0();
    if (this.rnApi) { try { this.rnApi.dispose(); } catch (_) {} this.rnApi = null; }
    if (this.stage) this.stage.remove();
    else if (this.node) this.node.remove();
    this.stage = null;
    this.node = null;
    this.parts = null;
    this.index = -1;
    this.view = "hub";
    this.savingMode = false;
    if (this.landing) this.landing.removeAttribute("data-onboarding");
  };
  P.place = function (node) {
    var landing = this.landing, logo = landing.querySelector(".dlogo");
    if (logo && logo.parentNode === landing) landing.insertBefore(node, logo.nextSibling);
    else landing.insertBefore(node, landing.firstChild);
  };
  P.tocItem = function (c, i, nonSW) {
    var self = this, li = el("li", "wob-toc-li"), W = wui();
    var b = button("wob-toc-item", "", function () { self.go(i, true); });
    b.setAttribute("data-chapter", c.id);
    b.setAttribute("data-kind", c.kind);
    b.setAttribute("data-group", c.group);
    var n = el("span", "wob-toc-n", String(i + 1));
    n.setAttribute("aria-hidden", "true");
    b.appendChild(n);
    var lbl = W && typeof W.chapterLabelKey === "function" ? W.chapterLabelKey(c, nonSW) : c.label;
    b.appendChild(el("span", "wob-toc-text", t(lbl)));
    if (c.kind === "setup") b.appendChild(el("span", "wob-sr wob-toc-sr"));
    li.appendChild(b);
    return li;
  };
  P.rebuildToc = function () {
    var self = this, parts = this.parts;
    if (!parts || !parts.tocGroups) return;
    var W = wui(), eff = this.effectiveSnapshot(), all = chapters();
    var vis = W ? W.visibleTutorialChapters(all, eff) : all, nonSW = W ? W.isNonSWCopy(eff) : false;
    this.list = vis;
    parts.tocGroups.textContent = "";
    GROUPS.forEach(function (grp) {
      var has = vis.some(function (c) { return c.group === grp.id; });
      var note = W && typeof W.hiddenChapterNote === "function" ? W.hiddenChapterNote(all, grp.id, eff, t) : null;
      if (!has && !note) return;
      parts.tocGroups.appendChild(el("p", "wob-toc-label", t(grp.label)));
      if (has) {
        var ol = el("ol", "wob-toc-list");
        ol.setAttribute("data-group", grp.id);
        vis.forEach(function (c, i) { if (c.group === grp.id) ol.appendChild(self.tocItem(c, i, nonSW)); });
        parts.tocGroups.appendChild(ol);
      }
      if (note) parts.tocGroups.appendChild(note);
    });
    this.marks();
  };
  P.renderModeBar = function () {
    var self = this, parts = this.parts, W = wui();
    if (!parts || !parts.modeBar) return;
    if (!W || typeof W.renderModeBar !== "function") { parts.modeBar.textContent = ""; parts.modeBar.hidden = true; return; }
    W.renderModeBar({ container: parts.modeBar, snapshot: this.effectiveSnapshot(), t: t, onSwitch: function () { self.userMoved = true; self.showPage0(true); } });
  };
  P.syncModeUi = function () {
    var W = wui(), eff = this.effectiveSnapshot();
    var sig = W && typeof W.modeSignature === "function" ? W.modeSignature(eff) : "wsflow|false||false|false";
    var changed = this.lastModeSig !== "" && this.lastModeSig !== sig, firstMeta = this.lastModeSig === "" && !!(W && W.hasModeMetadata(eff));
    this.lastModeSig = sig;
    if (changed || firstMeta) { this.rebuildToc(); this.renderModeBar(); }
    return changed;
  };
  P.showPage0 = function (canReturn) {
    var self = this, parts = this.parts, W = wui();
    if (!parts || !W) return;
    this.disposeStep(); this.disposePage0(); this.index = -1; this.view = "page0";
    parts.root.setAttribute("data-view", "page0");
    parts.root.setAttribute("aria-labelledby", "wob-p0-title");
    parts.root.removeAttribute("data-chapter");
    parts.gateLoading.hidden = true; parts.gateLoading.textContent = ""; parts.shell.hidden = true; parts.p0Host.hidden = false;
    this.page0Api = W.renderPage0({
      container: parts.p0Host, snapshot: this.state.snapshot || this.state.projectSnapshot, t: t, canReturn: !!canReturn,
      onSelect: function (id) { return self.saveWorkflowMode(id); }, onBack: function () { self.returnToHub(); }, onOpenSettings: openSettings
    });
  };
  P.showHub = function () {
    var parts = this.parts;
    if (!parts) return;
    this.disposePage0(); this.view = "hub";
    parts.root.setAttribute("data-view", "hub");
    parts.root.setAttribute("aria-labelledby", "wob-title");
    parts.gateLoading.hidden = true; parts.gateLoading.textContent = ""; parts.p0Host.hidden = true; parts.shell.hidden = false;
    this.rebuildToc(); this.renderModeBar();
  };
  P.returnToHub = function () { if (!this.savingMode && !this.stopped) { this.modeGen++; this.showHub(); this.go(initialChapter(this.facts, this.list), false); } };
  P.saveWorkflowMode = function (modeId) {
    var self = this;
    if (this.savingMode || this.stopped) return Promise.resolve({ ok: false });
    this.savingMode = true;
    var tok = this.token, saveGen = ++this.modeGen;
    return setConfig("workflow.mode", modeId).then(function (r) {
      if (!r || !r.ok) {
        self.savingMode = false;
        var e = r && r.data && r.data.error;
        return { ok: false, error: typeof e === "string" ? e : (e && e.message) || "" };
      }
      self.clearSnaps();
      return Promise.all([self.snapshot(), self.projectSnapshot()]).then(function (snaps) {
        self.savingMode = false;
        if (tok !== self.token || self.stopped || saveGen !== self.modeGen) return { ok: true };
        self.apply(snaps[0], snaps[1]); self.syncModeUi(); self.showHub();
        return self.runAutoSeed(tok, saveGen).then(function () {
          if (tok === self.token && !self.stopped && self.view === "hub" && saveGen === self.modeGen) self.go(initialChapter(self.facts, self.list), false);
          return { ok: true };
        });
      });
    });
  };
  P.renderCard = function (initialView) {
    var self = this, view = initialView || "hub";
    this.view = view;
    var stage = el("div", "wob-stage");
    stage.setAttribute("data-onboarding", "stage");

    var w = el("section", "wob");
    w.setAttribute("data-onboarding", "card");
    w.setAttribute("data-view", view);
    w.setAttribute("aria-labelledby", view === "page0" ? "wob-p0-title" : "wob-title");
    var gateLoading = el("div", "wob-gate-loading");
    gateLoading.hidden = view !== "loading";
    if (view === "loading") {
      var lm = el("p", "wob-loading", t("js.onboarding.harness.loading"));
      lm.setAttribute("role", "status");
      gateLoading.appendChild(lm);
    }
    w.appendChild(gateLoading);
    var p0Host = el("div", "p0-host");
    p0Host.hidden = view !== "page0";
    w.appendChild(p0Host);
    var shell = el("div", "wob-shell");
    shell.hidden = view !== "hub";

    var toc = el("nav", "wob-toc");
    toc.setAttribute("aria-label", t("js.onboarding.toc.label"));
    var head = el("div", "wob-toc-head");
    var headRow = el("div", "wob-toc-head-row");
    headRow.appendChild(el("span", "wob-kicker", t("js.onboarding.kicker")));
    var rnBadgeSlot = el("div", "wob-rn-badge-slot");
    rnBadgeSlot.setAttribute("data-wob-slot", "release-notes-badge");
    rnBadgeSlot.hidden = true;
    headRow.appendChild(rnBadgeSlot);
    head.appendChild(headRow);

    var h = el("h2", "wob-title", t("js.onboarding.hub.title"));
    h.id = "wob-title";
    head.appendChild(h);
    var badge = el("span", "wob-badge");
    badge.setAttribute("data-onboarding-badge", "1");
    head.appendChild(badge);
    toc.appendChild(head);

    var tocGroups = el("div", "wob-toc-groups");
    toc.appendChild(tocGroups);
    shell.appendChild(toc);

    var main = el("div", "wob-main");
    var topBar = el("div", "wob-top-bar");
    var crumb = el("p", "wob-crumb");
    var modeBar = el("div", "wob-mode-bar");
    modeBar.hidden = true;
    topBar.appendChild(crumb);
    topBar.appendChild(modeBar);
    main.appendChild(topBar);
    var body = el("div", "wob-body");
    main.appendChild(body);
    var foot = el("div", "wob-foot");
    var back = button("wob-btn wob-ghost wob-back", t("js.onboarding.back"), function () { self.go(self.index - 1, true); });
    var settingsLink = button("wob-btn wob-ghost wob-settings-link", t("js.onboarding.view_in_settings"), function () {
      var href = settingsLink.getAttribute("data-href");
      if (href) openSettings(href);
    });
    settingsLink.setAttribute("data-onboarding-settings-link", "1");
    var next = button("wob-btn wob-primary wob-next", t("js.onboarding.next"), function () { self.go(self.index + 1, true); });
    foot.appendChild(back);
    foot.appendChild(settingsLink);
    foot.appendChild(el("span", "wob-foot-sp"));
    foot.appendChild(next);
    main.appendChild(foot);
    shell.appendChild(main);
    w.appendChild(shell);

    var rnSlot = el("aside", "wob-rn-slot");
    rnSlot.setAttribute("data-wob-slot", "release-notes");
    rnSlot.hidden = true;

    stage.appendChild(w);
    stage.appendChild(rnSlot);

    this.parts = {
      stage: stage, root: w, shell: shell, gateLoading: gateLoading, p0Host: p0Host,
      toc: toc, tocGroups: tocGroups, badge: badge, main: main, topBar: topBar, modeBar: modeBar,
      crumb: crumb, body: body, foot: foot, back: back, settingsLink: settingsLink, next: next,
      rnSlot: rnSlot, rnBadgeSlot: rnBadgeSlot
    };
    this.stage = stage;
    this.node = w;
    this.landing.setAttribute("data-onboarding", "card");
    this.place(stage);
    this.rebuildToc();
    if (NS.releaseNotes) this.rnApi = NS.releaseNotes.mount(this.ctx(), { stage: stage, sideSlot: rnSlot, badgeSlot: rnBadgeSlot });
  };
  P.marks = function () {
    var parts = this.parts;
    if (!parts) return;
    var s = status(this.facts), done = 0;
    var items = parts.toc.querySelectorAll(".wob-toc-item[data-kind=\"setup\"]");
    for (var i = 0; i < items.length; i++) {
      var on = !!s[items[i].getAttribute("data-chapter")];
      if (on) done++;
      items[i].setAttribute("data-status", on ? "done" : "todo");
      var sr = items[i].querySelector(".wob-toc-sr");
      if (sr) sr.textContent = on ? " " + t("js.onboarding.toc.done") : "";
    }
    var basicCount = this.list.filter(function (c) { return c.group === "basic"; }).length || BASIC.length;
    var complete = !!this.facts.completed;
    parts.badge.setAttribute("data-state", complete ? "done" : "progress");
    parts.badge.textContent = complete ? t("js.onboarding.badge.done") : t("js.onboarding.badge.progress", done, basicCount);
  };
  P.waiting = function () {
    var parts = this.parts;
    if (!parts) return;
    parts.body.textContent = "";
    parts.foot.hidden = true;
    parts.crumb.textContent = "";
    var w = el("p", "wob-loading", t("js.onboarding.harness.loading"));
    w.setAttribute("role", "status");
    parts.body.appendChild(w);
  };
  P.go = function (i, user) {
    var parts = this.parts, list = this.list;
    if (!parts || !list.length) return;
    i = Math.max(0, Math.min(list.length - 1, i));
    if (user) this.userMoved = true;
    this.disposeStep();
    this.index = i;
    var c = list[i];
    parts.root.setAttribute("data-chapter", c.id);
    var items = parts.toc.querySelectorAll(".wob-toc-item");
    for (var k = 0; k < items.length; k++) {
      if (k === i) items[k].setAttribute("aria-current", "step");
      else items[k].removeAttribute("aria-current");
    }
    parts.crumb.textContent = t(groupLabelKey(c.group)) + " · " + t("js.onboarding.step_label", i + 1, list.length);
    parts.foot.hidden = false;
    parts.back.hidden = i === 0;
    parts.next.hidden = i === list.length - 1;
    parts.settingsLink.setAttribute("data-href", c.deepLink || "/settings");
    parts.settingsLink.hidden = !c.deepLink;
    parts.body.textContent = "";
    parts.body.scrollTop = 0;

    var ctx = this.ctx();
    if (c.id === "vrm") {
      var vrmApi = NS.vrm && typeof NS.vrm.mount === "function" ? NS.vrm.mount(ctx, parts.body) : null;
      var tourWrap = el("section", "wob-hub-tour-section");
      tourWrap.setAttribute("data-onboarding-tour-section", "1");
      parts.body.appendChild(tourWrap);
      var tourApi = NS.tour && typeof NS.tour.mount === "function" ? NS.tour.mount(ctx, tourWrap) : null;
      this.stepApi = {
        handleFile: vrmApi && vrmApi.handleFile ? function (f) { return vrmApi.handleFile(f); } : undefined,
        sync: function () {
          if (vrmApi && typeof vrmApi.sync === "function") vrmApi.sync();
          if (tourApi && typeof tourApi.sync === "function") tourApi.sync();
        },
        dispose: function () {
          if (vrmApi && typeof vrmApi.dispose === "function") try { vrmApi.dispose(); } catch (_) {}
          if (tourApi && typeof tourApi.dispose === "function") try { tourApi.dispose(); } catch (_) {}
          tourWrap.remove();
        }
      };
    } else {
      var mod = NS[c.id];
      if (mod && typeof mod.mount === "function") this.stepApi = mod.mount(ctx, parts.body) || null;
    }
    if (user) this.reveal();
  };
  P.reveal = function () {
    var parts = this.parts, landing = this.landing;
    var title = parts && parts.body.querySelector(".wob-step-title");
    if (title && typeof title.focus === "function") { title.setAttribute("tabindex", "-1"); try { title.focus({ preventScroll: true }); } catch (_) {} }
    parts.body.scrollTop = 0;
    try {
      var top = parts.root.getBoundingClientRect().top, box = landing.getBoundingClientRect().top;
      if (landing.scrollHeight > landing.clientHeight && top < box) landing.scrollTop += top - box - 16;
    } catch (_) {}
  };
  P.disposeStep = function () {
    var s = this.stepApi;
    this.stepApi = null;
    if (s && typeof s.dispose === "function") { try { s.dispose(); } catch (_) {} }
  };
  P.persist = function () {
    var self = this;
    return setConfig(DONE_KEY, true).then(function (r) {
      if (r.ok) self.completed(true);
      return r.ok;
    });
  };
  P.completed = function (ok) {
    if (!ok) return;
    writeCache(true);
    this.facts.completed = true;
    rememberInSnap(this.state.snapshot, DONE_KEY, true, "");
    this.marks();
  };
  P.refresh = function () { this.apply(null); };
  P.fact = function (key, value) {
    var f = this.facts;
    if (key === ENABLED_KEY) f.companionOn = truthy(value);
    else if (key === LEVEL_KEY) f.companionLevel = typeof value === "string" ? value : "";
    else if (key === PACK_KEY) f.companionPack = typeof value === "string" ? value : "";
    else if (key === DONE_KEY) f.completed = truthy(value);
    else if (key === LANG_KEY) f.workflowLang = typeof value === "string" ? value.trim() : "";
  };
  P.newSession = function () {
    if (framedInShell()) { this.post("new-session", {}); return; }
    var sels = ["#rail .rnew", "#rail .rail-empty-add", "#rail .radd[data-add=\"ws\"]"];
    for (var i = 0; i < sels.length; i++) {
      var b = document.querySelector(sels[i]);
      if (b && visible(b)) { b.click(); return; }
    }
  };
  P.post = function (op, params) {
    if (!framedInShell()) return false;
    try { window.parent.postMessage({ wsShell: "onboarding", op: op, params: params || {} }, location.origin); return true; } catch (_) { return false; }
  };
  function subscribe(arr, fn) {
    arr.push(fn);
    return function () { var k = arr.indexOf(fn); if (k >= 0) arr.splice(k, 1); };
  }
  P.ctx = function () {
    var self = this;
    return {
      t: t, el: el, button: button, api: api, postJson: postJson,
      setConfig: setConfig, setConfigWith: setConfigWith, resetConfig: resetConfig,
      state: this.state,
      config: function (key) { return self.config(key); },
      entry: function (key, harness, scope) {
        if (scope === "project") {
          return entryOf(self.state.projectSnapshot, key, harness) || entryOf(self.state.snapshot, key, harness);
        }
        return entryOf(self.state.snapshot, key, harness) || entryOf(self.state.projectSnapshot, key, harness);
      },
      projectAvailable: function () {
        return !!(self.state.projectSnapshot && Array.isArray(self.state.projectSnapshot.entries));
      },
      projectSnapshot: function () { return self.state.projectSnapshot || null; },
      effectiveSnapshot: function () { return self.effectiveSnapshot(); },
      workflowMode: function () { var W = wui(); return W ? W.effectiveMode(self.effectiveSnapshot()) : "wsflow"; },
      isNonSWCopy: function () { var W = wui(); return W ? W.isNonSWCopy(self.effectiveSnapshot()) : false; },
      level: function () { return levelOf(self.facts); },
      remember: function (key, value) {
        rememberInSnap(self.state.snapshot, key, value, "");
        self.fact(key, value);
        self.refresh();
      },
      rememberBucket: function (key, value, harness, scope) {
        if (scope === "project") {
          rememberInSnap(self.state.projectSnapshot, key, value, harness || "");
        } else {
          rememberInSnap(self.state.snapshot, key, value, harness || "");
          if (self.state.projectSnapshot) rememberInSnap(self.state.projectSnapshot, key, value, harness || "");
        }
        self.fact(key, value);
        self.refresh();
      },
      changed: function () { self.refresh(); },
      revalidate: function () { self.revalidate(); },
      openSettings: openSettings,
      openChapter: function (id) { NS.open(id); },
      next: function () { self.go(self.index + 1, true); },
      back: function () { self.go(self.index - 1, true); },
      complete: function () { return self.persist(); },
      completed: function (ok) { self.completed(ok); },
      newSession: function () { self.newSession(); },
      seen: function () { return self.seen; },
      onSeen: function (fn) { return subscribe(self.watchers, fn); },
      notifyPacks: function (pack) {
        try {
          if (typeof window.BroadcastChannel === "function") {
            var ch = new window.BroadcastChannel("ws-companion-packs");
            ch.postMessage({ type: "companion-packs-changed", pack: pack || "" });
            ch.close();
          }
        } catch (_) {}
      },
      shell: {
        available: framedInShell,
        post: function (op, params) { return self.post(op, params); },
        on: function (fn) { return subscribe(self.listeners, fn); }
      }
    };
  };

  function homeRail(root, mode) {
    var mark = function (path) {
      if (path === "/") root.setAttribute(HOME_RAIL, "");
      else root.removeAttribute(HOME_RAIL);
    };
    if (mode === "shell") {
      mark(location.pathname);
      document.addEventListener("ws-shell-route", function (e) { mark(e && e.detail && typeof e.detail.path === "string" ? e.detail.path : location.pathname); });
    } else if (mode === "index" && root.hasAttribute("data-frame")) {
      mark(location.pathname);
    }
  }

  function boot() {
    var root = document.documentElement;
    var local = root.hasAttribute("data-sysopen");
    var mode = root.getAttribute("data-mode");
    homeRail(root, mode);
    if (mode === "shell") {
      if (local && NS.tour && typeof NS.tour.shellInit === "function") NS.tour.shellInit();
      return;
    }
    if (mode !== "index" || !local) return;
    var grid = document.getElementById("grid");
    if (!grid) return;
    controller = new Controller(grid);
    controller.start();
  }

  NS.status = status;
  NS.levelOf = levelOf;
  NS.initialChapter = initialChapter;
  NS.chapters = chapters;
  NS.forcedQuery = forcedQuery;
  NS.entryOf = entryOf;
  NS.entryValue = entryValue;
  NS.cacheKey = CACHE_KEY;
  NS.doneKey = DONE_KEY;
  NS.controller = function () { return controller; };
  NS.open = function (id) {
    if (!controller) return;
    if (controller.view !== "hub" && controller.parts) controller.showHub();
    var target = id === "tour" ? "vrm" : (id || "harness");
    var i = chapterIndex(controller.list, target);
    controller.go(i < 0 ? 0 : i, true);
  };
  NS.unmount = function () { if (controller) controller.stop(); controller = null; };
  NS.boot = boot;
  boot();
})();
