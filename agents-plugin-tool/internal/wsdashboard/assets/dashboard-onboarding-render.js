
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
          if (!self.stale(tok, saveGen) && self.view === "hub" && !self.intro && self.index < 0) {
            self.go(initialChapter(self.facts, self.list), false);
          }
          return { ok: true };
        });
      });
    });
  };
  // Do not build the hub or grant its config and Settings callbacks to a
  // remote frame. Reuse the same landing, teardown and visibility lifecycle.
  P.mountRemote = function () {
    var self = this;
    var stage = this.stage = el("div", "wob-stage wob-remote");
    var w = this.node = el("section", "wob wob-main");
    var body = el("div", "wob-body");
    this.view = "remote";
    this.landing.setAttribute("data-onboarding", "card");
    stage.setAttribute("data-onboarding", "stage");
    w.setAttribute("data-onboarding", "card");
    w.setAttribute("data-chapter", "harness");
    w.setAttribute("aria-label", t("js.onboarding.harness.title"));
    w.appendChild(body);
    stage.appendChild(w);
    this.place(stage);
    this.stepApi = NS.harness.mount({
      local: false, t: t, el: el, button: button, api: api, postJson: postJson, state: {},
      seen: function () { return self.seen; },
      onSeen: function (fn) { return subscribe(self.watchers, fn); }
    }, body);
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

    var intro = button("wob-toc-intro", "", function () { self.openIntro(); });
    intro.hidden = !window.WsOnboardingIntro;
    intro.setAttribute("aria-label", t("js.onboarding.intro.crumb"));
    intro.title = t("js.onboarding.intro.crumb");
    var play = el("span", "wob-toc-n");
    play.setAttribute("aria-hidden", "true");
    intro.appendChild(play);
    intro.appendChild(el("span", "wob-toc-text", t("js.onboarding.intro.toc")));
    toc.appendChild(intro);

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
    var introFoot = el("div", "wob-foot wob-intro-foot");
    introFoot.hidden = true;
    introFoot.appendChild(el("span", "wob-intro-note", t("js.onboarding.intro.download_note")));
    introFoot.appendChild(el("span", "wob-foot-sp"));
    introFoot.appendChild(button("wob-btn wob-primary", t("js.onboarding.intro.start"), function () { self.go(0, true); }));
    main.appendChild(introFoot);
    shell.appendChild(main);
    w.appendChild(shell);

    var rnSlot = el("aside", "wob-rn-slot");
    rnSlot.setAttribute("data-wob-slot", "release-notes");
    rnSlot.hidden = true;

    stage.appendChild(w);
    stage.appendChild(rnSlot);

    this.parts = {
      stage: stage, root: w, shell: shell, gateLoading: gateLoading, p0Host: p0Host,
      intro: intro, introFoot: introFoot,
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
  P.openIntro = function () {
    var parts = this.parts;
    if (!parts || this.view !== "hub" || this.intro) return;
    this.disposeStep();
    this.userMoved = true;
    this.index = -1;
    this.intro = true;
    parts.root.removeAttribute("data-chapter");
    parts.root.setAttribute("data-intro", "");
    var current = parts.tocGroups.querySelector(".wob-toc-item[aria-current]");
    if (current) current.removeAttribute("aria-current");
    parts.intro.setAttribute("aria-current", "page");
    parts.crumb.textContent = t("js.onboarding.intro.crumb");
    parts.foot.hidden = true;
    parts.introFoot.hidden = false;
    if (this.rnApi) this.rnApi.setIntroSuppressed(true);
    this.stepApi = window.WsOnboardingIntro.mount(this.ctx(), parts.body);
    this.reveal();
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
    if (this.intro) {
      this.intro = false;
      this.parts.root.removeAttribute("data-intro");
      this.parts.intro.removeAttribute("aria-current");
      this.parts.introFoot.hidden = true;
      if (this.rnApi) this.rnApi.setIntroSuppressed(false);
    }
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
      local: this.local, t: t, el: el, button: button, api: api, postJson: postJson,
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
    if (mode !== "index") return;
    var grid = document.getElementById("grid");
    if (!grid) return;
    controller = new Controller(grid, local);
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
    if (!controller || !controller.local) return;
    if (controller.view !== "hub" && controller.parts) controller.showHub();
    var target = id === "tour" ? "vrm" : (id || "harness");
    var i = chapterIndex(controller.list, target);
    controller.go(i < 0 ? 0 : i, true);
  };
  NS.unmount = function () { if (controller) controller.stop(); controller = null; };
  NS.boot = boot;
  boot();
})();
