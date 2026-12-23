// --- Home tutorial hub Chapter 2: Workflow & Whiteboard ---------------------
// Explains the ticket-driven workflow, subagents, and interactive Whiteboard,
// and exposes live global controls for workflow.lang (populated from live
// wsi18n.Languages()) and workflow.prefer_subagent. Also provides the
// one-time browser-locale auto-seed for workflow.lang gated on
// dashboard.lang_seeded === false without touching the dashboard UI language
// cookie.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var LANG_KEY = "workflow.lang";
  var SEEDED_KEY = "dashboard.lang_seeded";
  var SUBAGENT_KEY = "workflow.prefer_subagent";

  function normTag(tag) {
    return String(tag || "").trim().replace(/_/g, "-").toLowerCase();
  }

  function resolveLangCatalog(override) {
    var src = Array.isArray(override) ? override : (Array.isArray(window.wsI18nLanguages) ? window.wsI18nLanguages : []);
    return src.filter(function (item) {
      return item && typeof item.code === "string" && item.code && typeof item.name === "string" && item.name;
    }).map(function (item) {
      return { code: item.code, name: item.name, tag: item.tag || item.code };
    });
  }

  function labelForCode(raw, uiLang) {
    var code = String(raw || "").trim();
    if (!code) return "";
    if (!/^[a-z]{2,3}(?:-[a-z0-9]{2,8})*$/i.test(code)) return code;
    try {
      if (typeof Intl !== "undefined" && typeof Intl.DisplayNames === "function") {
        var disp = new Intl.DisplayNames([uiLang || document.documentElement.getAttribute("data-lang") || "en"], { type: "language" });
        var name = disp.of(code);
        if (name && name.toLowerCase() !== code.toLowerCase()) return name + " (" + code + ")";
      }
    } catch (_) {}
    return code;
  }

  function matchSingleTag(rawTag, catalog) {
    var norm = normTag(rawTag);
    if (!norm || !catalog.length) return null;
    var i, item;
    // 1. Exact code or BCP-47 tag match.
    for (i = 0; i < catalog.length; i++) {
      item = catalog[i];
      if (normTag(item.code) === norm || normTag(item.tag) === norm) return item;
    }
    // 2. Chinese script / region disambiguation before falling back to base subtag.
    if (norm === "zh" || norm.indexOf("zh-") === 0) {
      var isTrad = /(?:^|-)(?:hant|tw|hk|mo)(?:$|-)/.test(norm);
      var target = isTrad ? "zh-hant" : "zh-hans";
      for (i = 0; i < catalog.length; i++) {
        if (normTag(catalog[i].code) === target) return catalog[i];
      }
    }
    // 3. Base language subtag match (e.g. ko-KR -> ko, pt-PT -> pt-BR).
    var base = norm.split("-")[0];
    if (base) {
      for (i = 0; i < catalog.length; i++) {
        item = catalog[i];
        if (normTag(item.code) === base || normTag(item.code).split("-")[0] === base) return item;
      }
    }
    return null;
  }

  function matchBrowserLang(browserLangs, catalogOverride) {
    var catalog = resolveLangCatalog(catalogOverride);
    if (!catalog.length) return null;
    var list = Array.isArray(browserLangs) && browserLangs.length
      ? browserLangs
      : (typeof browserLangs === "string" && browserLangs ? [browserLangs] : []);
    for (var i = 0; i < list.length; i++) {
      var found = matchSingleTag(list[i], catalog);
      if (found) return found;
    }
    return null;
  }

  function hasEntry(snap, key) {
    var list = snap && Array.isArray(snap.entries) ? snap.entries : [];
    for (var i = 0; i < list.length; i++) if (list[i] && list[i].key === key) return true;
    return false;
  }

  function readEntryVal(snap, key) {
    var list = snap && Array.isArray(snap.entries) ? snap.entries : [];
    for (var i = 0; i < list.length; i++) if (list[i] && list[i].key === key) return list[i].value;
    return undefined;
  }

  function isTruthy(v) {
    return v === true || v === "true" || v === "on";
  }

  // autoSeedLang seeds workflow.lang once on first launch when
  // dashboard.lang_seeded is explicitly false and the resolved workflow.lang
  // is empty. Never reads or writes the ws_dashboard_lang cookie.
  function autoSeedLang(opts) {
    opts = opts || {};
    var globalSnap = opts.globalSnap || null;
    var projectSnap = opts.projectSnap || null;
    if (!globalSnap || !hasEntry(globalSnap, SEEDED_KEY)) {
      return Promise.resolve({ ran: false, reason: "no_flag" });
    }
    if (isTruthy(readEntryVal(globalSnap, SEEDED_KEY))) {
      return Promise.resolve({ ran: false, reason: "already_seeded" });
    }
    var resolvedLang = readEntryVal(projectSnap, LANG_KEY);
    if (resolvedLang == null || String(resolvedLang).trim() === "") {
      resolvedLang = readEntryVal(globalSnap, LANG_KEY);
    }
    var setConfig = opts.setConfig;
    var remember = opts.remember || function () {};
    if (resolvedLang != null && String(resolvedLang).trim() !== "") {
      return Promise.resolve(setConfig(SEEDED_KEY, true)).then(function (r) {
        if (r && r.ok) remember(SEEDED_KEY, true);
        return { ran: true, seeded: false, reason: "existing_value" };
      });
    }
    var nav = opts.navigator || (typeof window !== "undefined" ? window.navigator : null);
    var prefs = Array.isArray(opts.browserLangs)
      ? opts.browserLangs
      : (nav && Array.isArray(nav.languages) && nav.languages.length ? nav.languages : (nav && nav.language ? [nav.language] : []));
    var match = matchBrowserLang(prefs, opts.catalog);
    if (!match) {
      return Promise.resolve(setConfig(SEEDED_KEY, true)).then(function (r) {
        if (r && r.ok) remember(SEEDED_KEY, true);
        return { ran: true, seeded: false, value: "" };
      });
    }
    return Promise.resolve(setConfig(LANG_KEY, match.name)).then(function (r) {
      if (!r || !r.ok) {
        return { ran: true, seeded: false, reason: "lang_write_failed", value: "" };
      }
      remember(LANG_KEY, match.name);
      return Promise.resolve(setConfig(SEEDED_KEY, true)).then(function (sr) {
        if (sr && sr.ok) remember(SEEDED_KEY, true);
        return { ran: true, seeded: true, value: match.name };
      });
    });
  }

  function findByNameOrCode(val, catalog) {
    var trimmed = String(val || "").trim();
    if (!trimmed) return null;
    for (var i = 0; i < catalog.length; i++) {
      if (catalog[i].name === trimmed) return { exact: true, item: catalog[i] };
    }
    return { exact: false, raw: trimmed };
  }

  function mount(ctx, host) {
    var t = ctx.t, el = ctx.el, button = ctx.button;
    var disposed = false;
    var root = el("div", "wob-step wob-workflow");
    root.setAttribute("data-onboarding-step", "workflow");
    host.appendChild(root);

    function setRowStatus(node, kind, text) {
      node.textContent = text || "";
      node.setAttribute("data-kind", kind || "");
      node.hidden = !text;
    }

    function readToggleOn(entry, fallback) {
      if (!entry || entry.value === undefined || entry.value === null) return !!fallback;
      return entry.value === true || entry.value === "true" || entry.value === "on";
    }

    function serializeToggle(entry, on) {
      if (entry && entry.type === "boolean") return !!on;
      return on ? "on" : "off";
    }

    function isNonSW() {
      if (typeof ctx.isNonSWCopy === "function") return !!ctx.isNonSWCopy();
      var W = window.WsWorkflowModeUI;
      return !!(W && typeof W.isNonSWCopy === "function" && W.isNonSWCopy(ctx.state.projectSnapshot || ctx.state.snapshot));
    }

    function buildOverview(nonSW) {
      var box = el("section", "wob-hub-section");
      var flow = el("div", "wob-flow-strip");
      flow.setAttribute("aria-label", t(nonSW ? "js.onboarding.workflow.non_sw.flow_aria" : "js.onboarding.workflow.flow_aria"));
      var steps = nonSW ? [
        { step: "1", label: "js.onboarding.workflow.non_sw.flow.folder" },
        { step: "2", label: "js.onboarding.workflow.non_sw.flow.brief" },
        { step: "3", label: "js.onboarding.workflow.non_sw.flow.delegate" },
        { step: "4", label: "js.onboarding.workflow.non_sw.flow.notes" }
      ] : [
        { step: "1", label: "js.onboarding.workflow.flow.discuss" },
        { step: "2", label: "js.onboarding.workflow.flow.ticket" },
        { step: "3", label: "js.onboarding.workflow.flow.run" },
        { step: "4", label: "js.onboarding.workflow.flow.review" }
      ];
      steps.forEach(function (item, idx) {
        if (idx > 0) {
          var arr = el("span", "wob-flow-arr", "→");
          arr.setAttribute("aria-hidden", "true");
          flow.appendChild(arr);
        }
        var pill = el("span", "wob-flow-pill");
        pill.appendChild(el("span", "wob-flow-num", item.step));
        pill.appendChild(el("span", "wob-flow-txt", t(item.label)));
        flow.appendChild(pill);
      });
      box.appendChild(flow);

      var grid = el("div", "wob-overview-grid");
      var cards = nonSW ? [
        { tag: "01", title: "js.onboarding.workflow.non_sw.card.whiteboard.title", body: "js.onboarding.workflow.non_sw.card.whiteboard.body" },
        { tag: "02", title: "js.onboarding.workflow.non_sw.card.subagent.title", body: "js.onboarding.workflow.non_sw.card.subagent.body" },
        { tag: "03", title: "js.onboarding.workflow.non_sw.card.notes.title", body: "js.onboarding.workflow.non_sw.card.notes.body" }
      ] : [
        { tag: "01", title: "js.onboarding.workflow.card.tickets.title", body: "js.onboarding.workflow.card.tickets.body" },
        { tag: "02", title: "js.onboarding.workflow.card.subagent.title", body: "js.onboarding.workflow.card.subagent.body" },
        { tag: "03", title: "js.onboarding.workflow.card.whiteboard.title", body: "js.onboarding.workflow.card.whiteboard.body" }
      ];
      cards.forEach(function (card) {
        var art = el("article", "wob-overview-card");
        art.appendChild(el("span", "wob-overview-tag", card.tag));
        art.appendChild(el("h4", "wob-overview-title", t(card.title)));
        art.appendChild(el("p", "wob-overview-body", t(card.body)));
        grid.appendChild(art);
      });
      box.appendChild(grid);
      return box;
    }

    function buildLangRow(nonSW) {
      var catalog = resolveLangCatalog();
      var entry = ctx.entry(LANG_KEY);
      var current = entry && typeof entry.value === "string" ? entry.value.trim() : "";
      var row = el("div", "wob-ctrl-row");
      row.setAttribute("data-wob-row", LANG_KEY);

      var langLabelKey = nonSW ? "js.onboarding.workflow.non_sw.lang.label" : "js.onboarding.workflow.lang.label";
      var langDescKey = nonSW ? "js.onboarding.workflow.non_sw.lang.desc" : "js.onboarding.workflow.lang.desc";
      var meta = el("div", "wob-ctrl-meta");
      var head = el("div", "wob-ctrl-head");
      head.appendChild(el("label", "wob-ctrl-title", t(langLabelKey)));
      head.appendChild(el("code", "wob-ctrl-key", LANG_KEY));
      meta.appendChild(head);
      meta.appendChild(el("p", "wob-ctrl-desc", t(langDescKey)));
      meta.appendChild(el("p", "wob-ctrl-hint", t("js.onboarding.workflow.lang.ui_note")));

      var act = el("div", "wob-ctrl-act");
      var select = el("select", "wob-select");
      select.setAttribute("data-wob-config", LANG_KEY);
      select.setAttribute("aria-label", t(langLabelKey));

      var autoOpt = el("option", "", t("js.onboarding.workflow.lang.unset"));
      autoOpt.value = "";
      select.appendChild(autoOpt);

      var matched = findByNameOrCode(current, catalog);
      if (matched && !matched.exact && matched.raw) {
        var customOpt = el("option", "", labelForCode(matched.raw));
        customOpt.value = matched.raw;
        customOpt.setAttribute("data-custom-lang", "1");
        select.appendChild(customOpt);
      }

      catalog.forEach(function (lang) {
        var opt = el("option", "", lang.name);
        opt.value = lang.name;
        opt.setAttribute("data-lang-code", lang.code);
        select.appendChild(opt);
      });
      select.value = current;

      var status = el("span", "wob-row-status");
      status.setAttribute("role", "status");
      status.hidden = true;

      var prevVal = current;
      select.addEventListener("change", function () {
        var nextVal = select.value;
        if (nextVal === prevVal) return;
        select.disabled = true;
        setRowStatus(status, "busy", t("js.onboarding.saving"));
        var req = nextVal === ""
          ? ctx.resetConfig(LANG_KEY, { scope: "global", selectors: {} })
          : ctx.setConfigWith(LANG_KEY, nextVal, { scope: "global", selectors: {} });
        Promise.resolve(req).then(function (r) {
          if (disposed) return;
          select.disabled = false;
          if (r && r.ok) {
            prevVal = nextVal;
            ctx.rememberBucket(LANG_KEY, nextVal, "");
            setRowStatus(status, "ok", t("js.onboarding.saved"));
          } else {
            select.value = prevVal;
            setRowStatus(status, "err", t("js.onboarding.save_failed"));
          }
        });
      });

      act.appendChild(select);
      act.appendChild(status);
      row.appendChild(meta);
      row.appendChild(act);
      return row;
    }

    function buildToggleRow(spec) {
      var entry = ctx.entry(spec.key, spec.harness || "");
      var on = readToggleOn(entry, spec.fallback);
      var row = el("div", "wob-ctrl-row");
      row.setAttribute("data-wob-row", spec.key);

      var meta = el("div", "wob-ctrl-meta");
      var head = el("div", "wob-ctrl-head");
      head.appendChild(el("span", "wob-ctrl-title", t(spec.label)));
      head.appendChild(el("code", "wob-ctrl-key", spec.key));
      meta.appendChild(head);
      meta.appendChild(el("p", "wob-ctrl-desc", t(spec.desc)));

      var act = el("div", "wob-ctrl-act");
      var seg = el("div", "wob-seg");
      seg.setAttribute("role", "radiogroup");
      seg.setAttribute("aria-label", t(spec.label));
      seg.setAttribute("data-wob-config", spec.key);

      var status = el("span", "wob-row-status");
      status.setAttribute("role", "status");
      status.hidden = true;

      var btns = [];
      function syncBtns(stateOn, busy) {
        btns.forEach(function (pair) {
          pair.btn.setAttribute("aria-checked", String(pair.val === stateOn));
          pair.btn.disabled = !!busy;
        });
      }

      [
        { val: true, text: "js.onboarding.toggle.on", attr: "on" },
        { val: false, text: "js.onboarding.toggle.off", attr: "off" }
      ].forEach(function (choice) {
        var b = button("wob-seg-btn", t(choice.text), function () {
          if (choice.val === on) return;
          var prev = on;
          on = choice.val;
          syncBtns(on, true);
          setRowStatus(status, "busy", t("js.onboarding.saving"));
          var wireVal = serializeToggle(entry, on);
          var selectors = spec.harness ? { harness: spec.harness } : {};
          Promise.resolve(ctx.setConfigWith(spec.key, wireVal, { scope: "global", selectors: selectors })).then(function (r) {
            if (disposed) return;
            if (r && r.ok) {
              ctx.rememberBucket(spec.key, wireVal, spec.harness || "");
              syncBtns(on, false);
              setRowStatus(status, "ok", t("js.onboarding.saved"));
            } else {
              on = prev;
              syncBtns(on, false);
              setRowStatus(status, "err", t("js.onboarding.save_failed"));
            }
          });
        });
        b.setAttribute("role", "radio");
        b.setAttribute("data-wob-choice", choice.attr);
        seg.appendChild(b);
        btns.push({ val: choice.val, btn: b });
      });
      syncBtns(on, false);

      act.appendChild(seg);
      act.appendChild(status);
      row.appendChild(meta);
      row.appendChild(act);
      return row;
    }

    function render() {
      if (disposed) return;
      var nonSW = isNonSW();
      root.textContent = "";
      root.appendChild(el("h3", "wob-step-title", t(nonSW ? "js.onboarding.workflow.non_sw.title" : "js.onboarding.workflow.title")));
      root.appendChild(el("p", "wob-step-lead", t(nonSW ? "js.onboarding.workflow.non_sw.lead" : "js.onboarding.workflow.lead")));
      root.appendChild(buildOverview(nonSW));

      var controls = el("section", "wob-ctrl-section");
      controls.appendChild(el("p", "wob-sub", t("js.onboarding.workflow.controls_title")));
      var list = el("div", "wob-ctrl-list");
      list.appendChild(buildLangRow(nonSW));
      list.appendChild(buildToggleRow({
        key: SUBAGENT_KEY,
        label: "js.onboarding.workflow.subagent.label",
        desc: nonSW ? "js.onboarding.workflow.non_sw.subagent.desc" : "js.onboarding.workflow.subagent.desc",
        fallback: true
      }));
      controls.appendChild(list);
      root.appendChild(controls);
    }

    render();
    return {
      sync: render,
      dispose: function () { disposed = true; root.remove(); }
    };
  }

  NS.workflow = {
    mount: mount,
    autoSeedLang: autoSeedLang,
    matchBrowserLang: matchBrowserLang,
    resolveLangCatalog: resolveLangCatalog,
    labelForCode: labelForCode
  };
})();
