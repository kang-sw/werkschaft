// --- Home onboarding: first-launch setup wizard orchestrator ----------------
// Mounts on the Home landing (data-mode="index", #grid > .dlanding) for a
// local viewer only (data-sysopen); a LAN viewer keeps the plain Home. It
// picks the full three-step wizard, a compact welcome banner, or a Replay
// button from dashboard.onboarding_completed (global config, read through
// /api/config/snapshot and written through /api/config/set), the harness
// readiness Step 1 aggregates, and the shell rail's session rows. A
// completion is cached in localStorage so a returning Home shows Replay
// without a request; one idle revalidation per page load notices a reset in
// Settings. A MutationObserver on #grid remounts whenever the landing
// renders again. The wizard never blocks Home: Skip always persists. Step
// modules (dashboard-onboarding-{harness,vrm,tour}.js) register on
// window.WsOnboarding before this file runs; in the shell page this file
// only starts the tour module's shell-side runner.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var DONE_KEY = "dashboard.onboarding_completed";
  var CACHE_KEY = "ws.onboarding.done";
  var STEPS = ["harness", "vrm", "tour"];
  var STEP_LABELS = ["js.onboarding.step.harness", "js.onboarding.step.companion", "js.onboarding.step.tour"];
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

  // decide maps the facts to one view: "none" (plain Home), "replay",
  // "wizard", or "banner".
  function decide(f) {
    if (!f || !f.local) return "none";
    if (f.forced) return "wizard";
    if (f.completed) return "replay";
    if (!(f.readyCount > 0) || !(f.sessionCount > 0)) return "wizard";
    return "banner";
  }
  function forcedQuery(search) { return /(?:^|[?&])onboarding=1(?:&|$)/.test(String(search || "")); }
  function forcedByUrl() {
    if (forcedQuery(location.search)) return true;
    try { return window.parent !== window && forcedQuery(window.parent.location.search); } catch (_) { return false; }
  }
  function parentDoc() {
    try { return window.parent !== window && window.parent.document ? window.parent.document : null; } catch (_) { return null; }
  }
  // sessionCount counts the rail's session rows: the shell's rail for the
  // framed Home, else this page's own.
  function sessionCount() {
    var docs = [parentDoc(), document];
    for (var i = 0; i < docs.length; i++) {
      var d = docs[i];
      if (d && d.getElementById && d.getElementById("rlist")) return d.querySelectorAll("#rlist .rs[data-rid]").length;
    }
    return 0;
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
    this.view = "none";
    this.node = null;
    this.step = 0;
    this.stepApi = null;
    this.token = 0;
    this.state = {};
    this.forceNext = forcedByUrl();
    this.revalidated = false;
    this.listeners = [];
    this.onMessage = null;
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
    window.addEventListener("pagehide", this.onHide);
    this.sync();
  };
  P.stop = function () {
    this.stopped = true;
    this.token++;
    if (this.observer) { this.observer.disconnect(); this.observer = null; }
    if (this.onHide) { window.removeEventListener("pagehide", this.onHide); this.onHide = null; }
    this.clear();
    this.landing = null;
  };
  P.sync = function () {
    if (this.stopped) return;
    var landing = this.grid.querySelector(".dlanding");
    if (landing === this.landing && (!landing || !this.node || landing.contains(this.node))) return;
    this.clear();
    this.landing = landing;
    if (landing) this.evaluate();
  };
  // evaluate settles the view for the current landing. The cached completion
  // answers at once; anything else waits for the config and readiness reads
  // and draws nothing until then, so Home never flashes the wizard.
  P.evaluate = function () {
    var self = this, token = ++this.token;
    if (this.forceNext) { this.forceNext = false; this.render("wizard"); return; }
    if (readCache()) {
      this.render("replay");
      this.revalidate();
      return;
    }
    this.snapshot().then(function (snap) {
      if (token !== self.token) return;
      if (truthy(entryValue(snap, DONE_KEY))) {
        writeCache(true);
        self.render("replay");
        return;
      }
      var H = NS.harness;
      var load = H && H.load ? H.load(api) : Promise.resolve({ choices: null, status: null });
      return load.then(function (raw) {
        if (token !== self.token) return;
        var agg = H && H.aggregate ? H.aggregate(raw.choices, raw.status) : { readyCount: 0 };
        self.state.harness = agg;
        self.state.harnessRaw = raw;
        self.render(decide({ local: true, completed: false, readyCount: agg.readyCount, sessionCount: sessionCount() }));
      });
    });
  };
  P.snapshot = function () {
    var self = this;
    if (!this.snapPromise) {
      this.snapPromise = api("/api/config/snapshot?scope=global").then(function (r) {
        var snap = r.ok ? r.data : null;
        self.state.snapshot = snap;
        if (!snap) self.snapPromise = null;
        return snap;
      });
    }
    return this.snapPromise;
  };
  P.config = function (key) {
    return this.snapshot().then(function (snap) { return entryValue(snap, key); });
  };
  // revalidate re-reads the flag once per page load, idle, so a reset in
  // Settings brings the wizard back on the next Home view.
  P.revalidate = function () {
    if (this.revalidated) return;
    this.revalidated = true;
    var self = this;
    var run = function () {
      if (self.stopped) return;
      self.snapPromise = null;
      self.snapshot().then(function (snap) {
        if (!snap || self.stopped || truthy(entryValue(snap, DONE_KEY))) return;
        writeCache(false);
        if (self.view === "replay") { self.clear(); self.evaluate(); }
      });
    };
    if (typeof window.requestIdleCallback === "function") window.requestIdleCallback(run, { timeout: 4000 });
    else setTimeout(run, 1200);
  };

  P.clear = function () {
    this.disposeStep();
    this.listen(false);
    if (this.node) this.node.remove();
    this.node = null;
    if (this.landing) this.landing.removeAttribute("data-onboarding");
    this.view = "none";
  };
  P.place = function (node) {
    var landing = this.landing, logo = landing.querySelector(".dlogo");
    if (logo && logo.parentNode === landing) landing.insertBefore(node, logo.nextSibling);
    else landing.insertBefore(node, landing.firstChild);
  };
  P.render = function (view) {
    if (!this.landing) return;
    this.clear();
    this.view = view;
    if (view === "replay") this.renderReplay();
    else if (view === "banner") this.renderBanner();
    else if (view === "wizard") this.renderWizard(0);
  };
  P.renderReplay = function () {
    var self = this, row = el("div", "wob-replay-row");
    row.setAttribute("data-onboarding", "replay");
    var b = button("wob-replay", t("js.onboarding.replay"), function () { self.render("wizard"); });
    b.setAttribute("data-onboarding-replay", "1");
    row.appendChild(b);
    this.node = row;
    this.place(row);
  };
  P.renderBanner = function () {
    var self = this, box = el("div", "wob-banner");
    box.setAttribute("data-onboarding", "banner");
    box.setAttribute("role", "region");
    box.setAttribute("aria-label", t("js.onboarding.kicker"));
    box.appendChild(el("p", "wob-banner-text", t("js.onboarding.banner.text")));
    var acts = el("div", "wob-banner-acts");
    acts.appendChild(button("wob-btn wob-primary", t("js.onboarding.banner.open"), function () { self.render("wizard"); }));
    acts.appendChild(button("wob-btn wob-ghost", t("js.onboarding.banner.dismiss"), function () { self.finish("replay"); }));
    box.appendChild(acts);
    this.node = box;
    this.place(box);
  };
  P.renderWizard = function (step) {
    var self = this;
    var w = el("section", "wob");
    w.setAttribute("data-onboarding", "wizard");
    w.setAttribute("aria-labelledby", "wob-title");
    var top = el("div", "wob-top"), head = el("div", "wob-heading");
    head.appendChild(el("span", "wob-kicker", t("js.onboarding.kicker")));
    var h = el("h2", "wob-title", t("js.onboarding.title"));
    h.id = "wob-title";
    head.appendChild(h);
    head.appendChild(el("p", "wob-lead", t("js.onboarding.lead")));
    top.appendChild(head);
    var skip = button("wob-skip", t("js.onboarding.skip"), function () { self.finish("replay"); });
    skip.setAttribute("title", t("js.onboarding.skip_title"));
    skip.setAttribute("data-onboarding-skip", "1");
    top.appendChild(skip);
    w.appendChild(top);
    var pills = el("ol", "wob-steps");
    STEPS.forEach(function (_, i) {
      var li = el("li", "wob-pill");
      li.appendChild(el("span", "wob-pill-n", String(i + 1)));
      li.appendChild(el("span", "wob-pill-label", t(STEP_LABELS[i])));
      pills.appendChild(li);
    });
    w.appendChild(pills);
    var body = el("div", "wob-body");
    w.appendChild(body);
    var foot = el("div", "wob-foot");
    var back = button("wob-btn wob-ghost wob-back", t("js.onboarding.back"), function () { self.go(self.step - 1, true); });
    var next = button("wob-btn wob-primary wob-next", t("js.onboarding.next"), function () { if (!next.disabled) self.go(self.step + 1, true); });
    foot.appendChild(back);
    foot.appendChild(el("span", "wob-foot-sp"));
    foot.appendChild(next);
    w.appendChild(foot);
    this.parts = { root: w, pills: pills, body: body, foot: foot, back: back, next: next, skip: skip };
    this.node = w;
    this.landing.setAttribute("data-onboarding", "wizard");
    this.place(w);
    this.listen(true);
    this.go(step, false);
  };
  P.go = function (i, user) {
    var parts = this.parts;
    if (!parts || this.view !== "wizard") return;
    i = Math.max(0, Math.min(STEPS.length - 1, i));
    this.disposeStep();
    this.step = i;
    parts.root.setAttribute("data-step", STEPS[i]);
    var lis = parts.pills.children;
    for (var k = 0; k < lis.length; k++) {
      lis[k].setAttribute("data-state", k < i ? "done" : k === i ? "current" : "todo");
      if (k === i) lis[k].setAttribute("aria-current", "step");
      else lis[k].removeAttribute("aria-current");
    }
    parts.pills.setAttribute("aria-label", t("js.onboarding.step_label", i + 1, STEPS.length));
    parts.back.hidden = i === 0;
    parts.next.hidden = STEPS[i] === "tour";
    parts.next.disabled = false;
    parts.foot.hidden = false;
    parts.skip.hidden = false;
    parts.body.textContent = "";
    var mod = NS[STEPS[i]];
    if (mod && typeof mod.mount === "function") this.stepApi = mod.mount(this.ctx(), parts.body) || null;
    if (user) {
      var title = parts.body.querySelector(".wob-step-title");
      if (title && typeof title.focus === "function") { title.setAttribute("tabindex", "-1"); try { title.focus({ preventScroll: true }); } catch (_) {} }
    }
  };
  P.disposeStep = function () {
    var s = this.stepApi;
    this.stepApi = null;
    if (s && typeof s.dispose === "function") { try { s.dispose(); } catch (_) {} }
  };
  // persist records completion; the cache is written only once the daemon
  // accepted it, so a failed write shows the wizard again next time.
  P.persist = function () {
    return setConfig(DONE_KEY, true).then(function (r) {
      if (r.ok) writeCache(true);
      return r.ok;
    });
  };
  P.finish = function (view) {
    this.persist();
    this.render(view || "replay");
  };
  P.complete = function () {
    var parts = this.parts;
    if (parts) {
      parts.foot.hidden = true;
      parts.skip.hidden = true;
      if (parts.pills.lastChild) parts.pills.lastChild.setAttribute("data-state", "done");
    }
    return this.persist();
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
  P.listen = function (on) {
    var self = this;
    if (on && !this.onMessage) {
      this.onMessage = function (e) {
        if (e.source !== window.parent || e.origin !== location.origin) return;
        var m = window.WsShell && typeof window.WsShell.message === "function" ? window.WsShell.message(e.data) : null;
        if (!m || m.wsShell !== "onboarding-state") return;
        self.listeners.slice().forEach(function (fn) { try { fn(m); } catch (_) {} });
      };
      window.addEventListener("message", this.onMessage);
    } else if (!on && this.onMessage) {
      window.removeEventListener("message", this.onMessage);
      this.onMessage = null;
      this.listeners = [];
    }
  };
  P.ctx = function () {
    var self = this;
    return {
      t: t, el: el, button: button, api: api, postJson: postJson, setConfig: setConfig,
      state: this.state,
      config: function (key) { return self.config(key); },
      openSettings: openSettings,
      setNext: function (enabled) { if (self.parts) self.parts.next.disabled = !enabled; },
      next: function () { self.go(self.step + 1, true); },
      back: function () { self.go(self.step - 1, true); },
      skip: function () { self.finish("replay"); },
      complete: function () { return self.complete(); },
      goHome: function () { self.render("replay"); },
      newSession: function () { self.newSession(); },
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
        on: function (fn) {
          self.listeners.push(fn);
          return function () { self.listeners = self.listeners.filter(function (f) { return f !== fn; }); };
        }
      }
    };
  };

  function boot() {
    var root = document.documentElement;
    var local = root.hasAttribute("data-sysopen");
    var mode = root.getAttribute("data-mode");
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

  NS.decide = decide;
  NS.forcedQuery = forcedQuery;
  NS.entryValue = entryValue;
  NS.sessionCount = sessionCount;
  NS.cacheKey = CACHE_KEY;
  NS.controller = function () { return controller; };
  NS.open = function () { if (controller) controller.render("wizard"); };
  NS.unmount = function () { if (controller) controller.stop(); controller = null; };
  NS.boot = boot;
  boot();
})();
