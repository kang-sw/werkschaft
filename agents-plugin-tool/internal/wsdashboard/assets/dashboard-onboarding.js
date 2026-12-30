// --- Home tutorial hub & Page 0 workflow selector ---------------------------
// Local Home (data-mode="index", data-sysopen) hosts .wob-stage (.wob +
// Release Notes slots). First-run Page 0 gates via window.WsWorkflowModeUI
// before hub mutations when global_workflow_mode.source_scope === "builtin";
// LAN viewers see only the harness cards. Also maintains data-home-rail and shell tour.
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
  function writeConfig(act, key, val, opts) {
    opts = opts || {};
    var scope = opts.scope || "global", body = { scope: scope, key: key };
    if (act === "set") body.value = val;
    if (scope === "project") {
      body.target = opts.target || activeProjectInfo().target;
      if (!body.target) return Promise.resolve({ ok: false, status: 404, data: null });
    }
    if (opts.selectors && Object.keys(opts.selectors).length) body.selectors = opts.selectors;
    return postJson("/api/config/" + act, body);
  }
  function setConfig(key, value) { return writeConfig("set", key, value); }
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
  function setConfigWith(key, value, opts) { return writeConfig("set", key, value, opts); }
  function resetConfig(key, opts) { return writeConfig("reset", key, null, opts); }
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

  function Controller(grid, local) {
    this.local = local;
    this.grid = grid;
    this.observer = null;
    this.landing = null;
    this.stage = null;
    this.node = null;
    this.parts = null;
    this.list = local ? chapters() : [];
    this.index = -1;
    this.view = "hub";
    // Intro lives inside the hub, outside its indexed chapter list.
    this.intro = false;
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
    if (this.local) window.addEventListener("storage", this.onStorage);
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
    if (!this.local) return this.mountRemote();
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
        if (self.stale(token, gen) || self.view !== "hub" || self.intro) return;
        if (self.stepApi && typeof self.stepApi.sync === "function") self.stepApi.sync();
        // Keep a background installation reachable after a reload, even
        // when another ready provider would normally advance the tutorial.
        var hasAttempt = (self.state.harness.harnesses || []).some(function (h) {
          var p = h.auth;
          return p && p.install && p.install.can_run === true && p.install_attempt;
        });
        var want = hasAttempt ? 0 : initialChapter(self.facts, self.list);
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
          self.state.projectSnapshot = snap;
          return snap;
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
    if (this.view !== "hub" || this.intro) return;
    if (modeChanged) {
      var nextIdx = prevId ? chapterIndex(this.list, prevId) : this.index;
      this.go(nextIdx < 0 ? 0 : nextIdx, false);
    } else if (redrawOpen) {
      var c = this.list[this.index];
      if (c && c.id !== "tier-routing") this.go(this.index, false);
    }
  };
  P.revalidate = function () {
    if (!this.local || this.stopped || this.checking || this.savingMode || !this.landing) return Promise.resolve();
    if (this.view === "loading") return this.load(this.token);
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
    if (!this.local || this.stopped || this.savingMode || !this.landing) return;
    if (this.view === "loading") return this.load(this.token);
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
