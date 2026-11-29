// --- Home onboarding: the permanent setup and guide card ----------------------
// Home (data-mode="index", #grid > .dlanding) always shows a local viewer
// (data-sysopen) one centered card: a gradient table of contents on the left
// (three Setup chapters with live status marks, then the Guide chapters that
// fold the landing's "Getting started" steps) and the open chapter with
// Back/Next on the right. Any chapter opens at any time and nothing hides the
// card; a LAN viewer keeps the plain Home. dashboard.onboarding_completed
// (global config, read through /api/config/snapshot and written through
// /api/config/set) is the setup-complete badge: an unfinished setup opens on
// its first unfinished step, a finished one on the first Guide chapter. The
// completion is cached in localStorage so a returning Home opens on the Guide
// at once; the server value is read again on every mount, when the shell
// shows this frame again ("shown"), when the shell's Settings modal closes
// ("settings-closed", which reads harness readiness again as well), and when
// another page changes the cache (storage). A MutationObserver on #grid
// remounts whenever the landing renders again. Chapter modules
// (dashboard-onboarding-{harness,vrm,tour,guide}.js) register on
// window.WsOnboarding before this file runs. On every
// page this file also keeps data-home-rail on the root while Home shows (the
// shell's route, a framed Home's own path), which docks the session rail open
// on Home at every width (dashboard-home-rail.css); in the shell page it
// starts the tour module's shell-side runner as well.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var DONE_KEY = "dashboard.onboarding_completed";
  var PACK_KEY = "dashboard.companion_pack";
  var ENABLED_KEY = "dashboard.companion_enabled";
  var CACHE_KEY = "ws.onboarding.done";
  var HOME_RAIL = "data-home-rail";
  var SETUP = [
    { id: "harness", label: "js.onboarding.step.harness" },
    { id: "vrm", label: "js.onboarding.step.companion" },
    { id: "tour", label: "js.onboarding.step.tour" }
  ];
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
  function entryValue(snapshot, key) {
    var list = snapshot && Array.isArray(snapshot.entries) ? snapshot.entries : [];
    for (var i = 0; i < list.length; i++) if (list[i] && list[i].key === key) return list[i].value;
    return undefined;
  }
  function truthy(v) { return v === true || v === "true"; }

  function chapters() {
    var guide = NS.guide && Array.isArray(NS.guide.chapters) ? NS.guide.chapters : [];
    return SETUP.map(function (c) { return { id: c.id, label: c.label, kind: "setup" }; })
      .concat(guide.map(function (c, i) { return { id: c.id, label: c.label, kind: "guide", guide: i }; }));
  }
  // status answers which Setup chapters are done: one ready harness, a
  // companion that is on with an avatar picked, and the finished setup.
  function status(f) {
    f = f || {};
    return { harness: f.readyCount > 0, vrm: !!(f.companionOn && f.companionPack), tour: !!f.completed };
  }
  // initialChapter picks the chapter Home opens on: Setup's first unfinished
  // step until the setup is finished, then the first Guide chapter.
  function initialChapter(f) {
    if (!f || f.forced) return 0;
    if (f.completed) return SETUP.length;
    var s = status(f);
    for (var i = 0; i < SETUP.length; i++) if (!s[SETUP[i].id]) return i;
    return SETUP.length - 1;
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

  function Controller(grid) {
    this.grid = grid;
    this.observer = null;
    this.landing = null;
    this.node = null;
    this.parts = null;
    this.list = chapters();
    this.index = -1;
    this.stepApi = null;
    this.token = 0;
    this.state = {};
    this.facts = {};
    this.userMoved = false;
    this.forceNext = forcedByUrl();
    this.listeners = [];
    this.watchers = [];
    this.shown = true;
    // A Home opened in a background tab starts unseen, so no chapter polls
    // before the user looks.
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
    if (landing === this.landing && (!landing || !this.node || landing.contains(this.node))) return;
    this.clear();
    this.landing = landing;
    if (landing) this.mount();
  };
  // mount draws the card at once. A cached completion opens the Guide right
  // away; otherwise the chapter waits for the config and readiness reads, so
  // Home never flashes the wrong step. A chapter the user opens meanwhile
  // wins over the computed one.
  P.mount = function () {
    var token = ++this.token;
    this.userMoved = false;
    this.facts = { completed: readCache(), readyCount: 0, companionOn: false, companionPack: "" };
    this.renderCard();
    if (this.forceNext) { this.forceNext = false; this.userMoved = true; this.go(0, false); }
    else if (this.facts.completed) this.go(SETUP.length, false);
    else this.waiting();
    this.load(token);
  };
  P.load = function (token) {
    var self = this, H = NS.harness;
    this.snapPromise = null;
    var harness = H && H.load ? H.load(api) : Promise.resolve({ choices: null, status: null });
    return Promise.all([this.snapshot(), harness]).then(function (r) {
      if (token !== self.token || self.stopped) return;
      self.state.harnessRaw = r[1];
      self.state.harnessAt = Date.now();
      self.state.harness = H && H.aggregate ? H.aggregate(r[1].choices, r[1].status) : { readyCount: 0 };
      self.apply(r[0]);
      var want = initialChapter(self.facts);
      if (!self.userMoved && want !== self.index) self.go(want, false);
    });
  };
  P.snapshot = function () {
    var self = this;
    if (!this.snapPromise) {
      this.snapPromise = api("/api/config/snapshot?scope=global").then(function (r) {
        var snap = r.ok ? r.data : null;
        if (snap) self.state.snapshot = snap;
        else self.snapPromise = null;
        return snap;
      });
    }
    return this.snapPromise;
  };
  P.config = function (key) {
    return this.snapshot().then(function (snap) { return entryValue(snap, key); });
  };
  // apply folds a config snapshot (when read) and the cached harness
  // readiness into the facts, then redraws the status marks.
  P.apply = function (snap) {
    var f = this.facts;
    snap = snap || this.state.snapshot || null;
    if (snap) {
      f.completed = truthy(entryValue(snap, DONE_KEY));
      writeCache(f.completed);
      f.companionOn = truthy(entryValue(snap, ENABLED_KEY));
      var pack = entryValue(snap, PACK_KEY);
      f.companionPack = typeof pack === "string" ? pack : "";
    }
    f.readyCount = this.state.harness ? this.state.harness.readyCount || 0 : 0;
    this.marks();
  };
  // revalidate reads the server config again (a reset in Settings, a tour
  // finished in the shell) and redraws the marks without moving the user.
  P.revalidate = function () {
    if (this.stopped || this.checking || !this.landing) return;
    var self = this, token = this.token;
    this.checking = true;
    this.snapPromise = null;
    this.snapshot().then(function (snap) {
      self.checking = false;
      if (token !== self.token || self.stopped || !snap) return;
      self.apply(snap);
    });
  };
  // settingsClosed reads again what the Settings modal may have changed (the
  // completion, the companion, a harness sign-in), redraws the marks, and
  // redraws an open Harness or Companion chapter with it.
  P.settingsClosed = function () {
    if (this.stopped || !this.landing) return;
    var self = this, token = this.token, H = NS.harness;
    this.snapPromise = null;
    var harness = H && H.load ? H.load(api) : Promise.resolve(null);
    return Promise.all([this.snapshot(), harness]).then(function (r) {
      if (token !== self.token || self.stopped) return;
      if (r[1] && H.aggregate) {
        self.state.harnessRaw = r[1];
        self.state.harnessAt = Date.now();
        self.state.harness = H.aggregate(r[1].choices, r[1].status);
      }
      self.apply(r[0]);
      var c = self.list[self.index];
      if (c && (c.id === "harness" || c.id === "vrm")) self.go(self.index, false);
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
  // visibility tells the chapter watchers whether the card can be seen: the
  // tab is visible and the shell shows this frame.
  P.visibility = function () {
    var seen = this.shown && document.visibilityState !== "hidden";
    if (seen === this.seen) return;
    this.seen = seen;
    this.watchers.slice().forEach(function (fn) { try { fn(seen); } catch (_) {} });
  };

  P.clear = function () {
    this.disposeStep();
    if (this.node) this.node.remove();
    this.node = null;
    this.parts = null;
    this.index = -1;
    if (this.landing) this.landing.removeAttribute("data-onboarding");
  };
  P.place = function (node) {
    var landing = this.landing, logo = landing.querySelector(".dlogo");
    if (logo && logo.parentNode === landing) landing.insertBefore(node, logo.nextSibling);
    else landing.insertBefore(node, landing.firstChild);
  };
  P.tocItem = function (c, i) {
    var self = this, li = el("li", "wob-toc-li");
    var b = button("wob-toc-item", "", function () { self.go(i, true); });
    b.setAttribute("data-chapter", c.id);
    b.setAttribute("data-kind", c.kind);
    var n = el("span", "wob-toc-n", String(i + 1));
    n.setAttribute("aria-hidden", "true");
    b.appendChild(n);
    b.appendChild(el("span", "wob-toc-text", t(c.label)));
    if (c.kind === "setup") b.appendChild(el("span", "wob-sr wob-toc-sr"));
    li.appendChild(b);
    return li;
  };
  P.renderCard = function () {
    var self = this, list = this.list;
    var w = el("section", "wob");
    w.setAttribute("data-onboarding", "card");
    w.setAttribute("aria-labelledby", "wob-title");
    var shell = el("div", "wob-shell");
    var toc = el("nav", "wob-toc");
    toc.setAttribute("aria-label", t("js.onboarding.toc.label"));
    var head = el("div", "wob-toc-head");
    head.appendChild(el("span", "wob-kicker", t("js.onboarding.kicker")));
    var h = el("h2", "wob-title", t("js.onboarding.hub.title"));
    h.id = "wob-title";
    head.appendChild(h);
    var badge = el("span", "wob-badge");
    badge.setAttribute("data-onboarding-badge", "1");
    head.appendChild(badge);
    toc.appendChild(head);
    var groups = [["setup", "js.onboarding.toc.setup"], ["guide", "js.onboarding.toc.guide"]];
    groups.forEach(function (g) {
      var items = [];
      list.forEach(function (c, i) { if (c.kind === g[0]) items.push(self.tocItem(c, i)); });
      if (!items.length) return;
      toc.appendChild(el("p", "wob-toc-label", t(g[1])));
      var ol = el("ol", "wob-toc-list");
      ol.setAttribute("data-group", g[0]);
      items.forEach(function (li) { ol.appendChild(li); });
      toc.appendChild(ol);
    });
    shell.appendChild(toc);
    var main = el("div", "wob-main");
    var crumb = el("p", "wob-crumb");
    main.appendChild(crumb);
    var body = el("div", "wob-body");
    main.appendChild(body);
    var foot = el("div", "wob-foot");
    var back = button("wob-btn wob-ghost wob-back", t("js.onboarding.back"), function () { self.go(self.index - 1, true); });
    var next = button("wob-btn wob-primary wob-next", t("js.onboarding.next"), function () { self.go(self.index + 1, true); });
    foot.appendChild(back);
    foot.appendChild(el("span", "wob-foot-sp"));
    foot.appendChild(next);
    main.appendChild(foot);
    shell.appendChild(main);
    w.appendChild(shell);
    this.parts = { root: w, toc: toc, badge: badge, main: main, crumb: crumb, body: body, foot: foot, back: back, next: next };
    this.node = w;
    this.landing.setAttribute("data-onboarding", "card");
    this.place(w);
    this.marks();
  };
  // marks redraws the live status: a check on each finished Setup chapter
  // and the badge (the finished setup, or how many Setup steps are done).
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
    var complete = !!this.facts.completed;
    parts.badge.setAttribute("data-state", complete ? "done" : "progress");
    parts.badge.textContent = complete ? t("js.onboarding.badge.done") : t("js.onboarding.badge.progress", done, SETUP.length);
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
    parts.crumb.textContent = t(c.kind === "setup" ? "js.onboarding.toc.setup" : "js.onboarding.toc.guide") + " · " + t("js.onboarding.step_label", i + 1, list.length);
    parts.foot.hidden = false;
    parts.back.hidden = i === 0;
    parts.next.hidden = i === list.length - 1;
    parts.body.textContent = "";
    var mod = c.kind === "guide" ? NS.guide : NS[c.id];
    if (mod && typeof mod.mount === "function") {
      this.stepApi = (c.kind === "guide" ? mod.mount(this.ctx(), parts.body, c.guide) : mod.mount(this.ctx(), parts.body)) || null;
    }
    if (user) this.reveal();
  };
  // reveal focuses the new chapter's title and scrolls the landing back up
  // when the card's top went out of view (Next at the end of a long chapter).
  P.reveal = function () {
    var parts = this.parts, landing = this.landing;
    var title = parts && parts.body.querySelector(".wob-step-title");
    if (title && typeof title.focus === "function") { title.setAttribute("tabindex", "-1"); try { title.focus({ preventScroll: true }); } catch (_) {} }
    try {
      var top = parts.root.getBoundingClientRect().top, box = landing.getBoundingClientRect().top;
      if (top < box) landing.scrollTop += top - box - 16;
    } catch (_) {}
  };
  P.disposeStep = function () {
    var s = this.stepApi;
    this.stepApi = null;
    if (s && typeof s.dispose === "function") { try { s.dispose(); } catch (_) {} }
  };
  // persist records completion; the cache is written only once the daemon
  // accepted it, so a failed write keeps the setup unfinished.
  P.persist = function () {
    var self = this;
    return setConfig(DONE_KEY, true).then(function (r) {
      if (r.ok) self.completed(true);
      return r.ok;
    });
  };
  // completed records a completion someone else saved (the shell's tour
  // runner) or this page saved.
  P.completed = function (ok) {
    if (!ok) return;
    writeCache(true);
    this.facts.completed = true;
    var snap = this.state.snapshot;
    if (snap && Array.isArray(snap.entries)) remember(snap, DONE_KEY, true);
    this.marks();
  };
  P.refresh = function () { this.apply(null); };
  // fact keeps the facts in step with a config write, which also holds when
  // the snapshot could not be read (apply has nothing to fold then).
  P.fact = function (key, value) {
    var f = this.facts;
    if (key === ENABLED_KEY) f.companionOn = truthy(value);
    else if (key === PACK_KEY) f.companionPack = typeof value === "string" ? value : "";
    else if (key === DONE_KEY) f.completed = truthy(value);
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
  function remember(snap, key, value) {
    var list = snap.entries;
    for (var i = 0; i < list.length; i++) if (list[i] && list[i].key === key) { list[i].value = value; return; }
    list.push({ key: key, value: value });
  }
  function subscribe(arr, fn) {
    arr.push(fn);
    return function () { var k = arr.indexOf(fn); if (k >= 0) arr.splice(k, 1); };
  }
  P.ctx = function () {
    var self = this;
    return {
      t: t, el: el, button: button, api: api, postJson: postJson, setConfig: setConfig,
      state: this.state,
      config: function (key) { return self.config(key); },
      // remember keeps the cached snapshot (when one was read) and the facts
      // in step with a write, then redraws the status marks.
      remember: function (key, value) {
        var snap = self.state.snapshot;
        if (snap && Array.isArray(snap.entries)) remember(snap, key, value);
        self.fact(key, value);
        self.refresh();
      },
      changed: function () { self.refresh(); },
      openSettings: openSettings,
      next: function () { self.go(self.index + 1, true); },
      back: function () { self.go(self.index - 1, true); },
      guide: function () { self.go(SETUP.length, true); },
      guideSource: function () { return self.landing ? self.landing.querySelector(".dguide") : null; },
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

  // homeRail keeps data-home-rail on the root while Home shows: in the shell
  // from its route (ws-shell-route names the shown path), in a framed page
  // from its own path. dashboard-home-rail.css docks the rail open under it.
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
  NS.initialChapter = initialChapter;
  NS.chapters = chapters;
  NS.forcedQuery = forcedQuery;
  NS.entryValue = entryValue;
  NS.cacheKey = CACHE_KEY;
  NS.doneKey = DONE_KEY;
  NS.controller = function () { return controller; };
  NS.open = function (id) {
    if (!controller) return;
    var i = controller.list.map(function (c) { return c.id; }).indexOf(id || "harness");
    controller.go(i < 0 ? 0 : i, true);
  };
  NS.unmount = function () { if (controller) controller.stop(); controller = null; };
  NS.boot = boot;
  boot();
})();
