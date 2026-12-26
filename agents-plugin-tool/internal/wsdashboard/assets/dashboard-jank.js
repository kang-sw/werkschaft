  function bundleIdentity() {
    var map = getSourceMap();
    return map ? { id: identityHash(map.bundleHash).slice(0,24), inlineId: identityHash(map.inlineHash).slice(0,24), mapId: scrubString(map.mapId || ""),
      hash: identityHash(map.bundleHash), inlineHash: identityHash(map.inlineHash),
      scriptFile: scrubString(map.scriptFile || ""), frameScriptFile: scrubString(map.frameScriptFile || "") } : null;
  }

  function formatJSON() {
    return JSON.stringify({
      schema: "wsdashboard.jank.v1",
      bundle: bundleIdentity(),
      metrics: { forcedStyleMs: "deprecated v1 frame style/layout metric; render tail when styleAndLayoutStart exists", scriptForcedStyleSumMs: "real forced layout across captured top-5 scripts", allScriptForcedStyleSumMs: "real forced layout across all frame scripts" },
      thresholdMs: STALL_THRESHOLD_MS,
      mode: observerMode,
      minorLoaf: getMinorStats(),
      stalls: getStalls().reverse(),
      serverLatency: getServerLatency()
    }, null, 2);
  }

  function mdCode(v) {
    return String(v || "").replace(/`/g, "'");
  }

  function serverEntryDetails(e) {
    var details = [];
    if (Object.prototype.hasOwnProperty.call(e, "queueWaitMs")) details.push("queueWaitMs=" + e.queueWaitMs + "ms");
    if (Object.prototype.hasOwnProperty.call(e, "attempts")) details.push("attempts=" + e.attempts);
    if (Object.prototype.hasOwnProperty.call(e, "segmentsVisited")) details.push("segmentsVisited=" + e.segmentsVisited);
    if (Object.prototype.hasOwnProperty.call(e, "archivesOpened")) details.push("archivesOpened=" + e.archivesOpened);
    if (Object.prototype.hasOwnProperty.call(e, "bytesInflated")) details.push("bytesInflated=" + e.bytesInflated);
    if (e.phases && typeof e.phases === "object" && !Array.isArray(e.phases)) {
      Object.keys(e.phases).forEach(function (name) {
        details.push(name + "=" + e.phases[name] + "ms");
      });
    }
    return details.length ? " · " + details.join(" · ") : "";
  }

  function serverMarkdownLines() {
    var s = serverState;
    var lines = ["## Server HTTP Latency", ""];
    if (s.status === "not_fetched") {
      lines.push("- **Status**: `not_fetched`", "- **Threshold**: >=" + s.thresholdMs + "ms · **Capacity**: " + s.capacity, "",
        "_Not fetched: open the Latency Log dialog to load the daemon snapshot._");
      return lines;
    }
    if (s.status === "unsupported") {
      lines.push("- **Status**: `unsupported` (HTTP " + s.httpStatus + ")", "",
        "_This daemon does not support server latency logging yet._");
      return lines;
    }
    if (s.status === "error") {
      lines.push("- **Status**: `error` (HTTP " + s.httpStatus + ")", "- **Message**: " + mdCode(s.message));
      return lines;
    }
    lines.push("- **Status**: `ok`",
      "- **Captured**: " + s.entries.length + " (last " + s.capacity + ", daemon-wide short dashboard HTTP requests)",
      "- **Threshold**: >=" + s.thresholdMs + "ms",
      "- **Fetched**: " + s.fetchedAt, "");
    if (s.entries.length === 0) {
      lines.push("_No server requests >= " + s.thresholdMs + "ms recorded._");
      return lines;
    }
    for (var i = 0; i < s.entries.length; i++) {
      var e = s.entries[i];
      lines.push((i + 1) + ". **" + e.durationMs + "ms** `" + (e.method ? e.method + " " : "") + mdCode(e.route) + "` -> " + e.status +
        " @ " + (e.completedAt || formatWallTime(e.completedAtMs)) + (e.sessionLabel ? " · session `" + mdCode(e.sessionLabel) + "`" : "") +
        serverEntryDetails(e));
    }
    return lines;
  }

  function formatMarkdown() {
    return uiMarkdownLines().concat([""], serverMarkdownLines()).join("\n");
  }

  function uiMarkdownLines() {
    var rev = getStalls().reverse();
    var minor = getMinorStats();
    var minorLine = minor.count100to399 > 0
      ? (minor.count100to399 + " (max " + minor.maxMs100to399 + "ms" + (minor.topInvoker ? (", max invoker: `" + minor.topInvoker + "`") : "") + ")")
      : "0";
    var lines = [
      "## Dashboard UI Stall Report",
      "",
      "- **Captured**: " + rev.length + " (last " + STALL_CAP + ")",
      "- **Threshold**: >=" + STALL_THRESHOLD_MS + "ms",
      "- **100-399ms LoAFs**: " + minorLine,
      "- **Observer mode**: `" + observerMode + "`",
      "- **Bundle / inline / map IDs**: `" + ((bundleIdentity() || {}).id || "unknown") + "` / `" + ((bundleIdentity() || {}).inlineId || "unknown") + "` / `" + ((bundleIdentity() || {}).mapId || "unknown") + "`",
      ""
    ];
    minor.recent.forEach(function (rec) {
      lines.push("### Minor LoAF · " + rec.durMs + "ms");
      rec.crumbs.forEach(function (c) { lines.push("- " + formatCrumbSummary(c)); });
      lines.push("");
    });
    if (rev.length === 0) {
      lines.push("_No UI stalls recorded._");
      return lines;
    }
    for (var i = 0; i < rev.length; i++) {
      var s = rev[i];
      var srcLabel = Array.isArray(s.sources) ? s.sources.join("+") : s.source;
      lines.push("### #" + (i + 1) + " · " + s.durMs + "ms (`" + srcLabel + "`, `" + s.frameKind + "` @ " + formatWallTime(s.wallTs) + ")");
      var metrics = [];
      if (s.blockingMs !== null) metrics.push("blocking=" + s.blockingMs + "ms");
      if (s.renderMs !== null) metrics.push("render=" + s.renderMs + "ms");
      if (s.renderTailMs !== null) metrics.push("renderTail=" + s.renderTailMs + "ms");
      if (s.scriptForcedStyleSumMs !== null) metrics.push("capturedTop5ForcedStyleSum=" + s.scriptForcedStyleSumMs + "ms");
      if (s.allScriptForcedStyleSumMs !== null) metrics.push("allScriptsForcedStyleSum=" + s.allScriptForcedStyleSumMs + "ms");
      if (s.renderTailMs === null && s.forcedStyleMs !== null) metrics.push("legacyV1StyleLayout=" + s.forcedStyleMs + "ms");
      if (s.trigger && s.trigger.op) metrics.push("span=`" + s.trigger.op + "` (" + s.trigger.durMs + "ms)");
      if (metrics.length) lines.push("- **Metrics**: " + metrics.join(" · "));
      if (s.scripts && s.scripts.length) {
        lines.push("- **Top scripts**:");
        for (var j = 0; j < s.scripts.length; j++) {
          var sc = s.scripts[j];
          var where = sc.loc || sc.mappedFile || sc.sourceURL || "<unknown>";
          var identity = " [" + (sc.attribution || "legacy-premapped") + ", raw@" + (typeof sc.rawCharOffset === "number" ? sc.rawCharOffset : "?") + ", window=" + sc.windowRole + "]";
          var fn = sc.fn ? (" `" + sc.fn + "`") : "";
          var inv = sc.invoker ? (" [" + sc.invoker + "]") : "";
          lines.push("  - `" + where + "`" + fn + inv + identity + " — **" + sc.durMs + "ms**" +
            (sc.forcedStyleMs > 0 ? (" (style " + sc.forcedStyleMs + "ms)") : "") +
            (sc.pauseMs > 0 ? (" (pause " + sc.pauseMs + "ms)") : ""));
        }
      }
      if (s.crumbs && s.crumbs.length) {
        lines.push("- **Leading breadcrumbs (" + s.crumbs.length + ")**:");
        for (var k = 0; k < s.crumbs.length; k++) {
          lines.push("  - `" + formatWallTime(s.crumbs[k].wallTs) + "` " + formatCrumbSummary(s.crumbs[k]));
        }
      }
      lines.push("");
    }
    return lines;
  }

  function el(doc, tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = text;
    return n;
  }

  function ensureModal() {
    if (modalEls) return modalEls;
    var doc = typeof document !== "undefined" ? document : null;
    if (!doc || !doc.body) return null;

    var scrim = el(doc, "div", "d-jank-scrim");
    scrim.hidden = true;

    var dialog = el(doc, "div", "d-jank-modal");
    dialog.hidden = true;
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    dialog.setAttribute("aria-labelledby", "d-jank-title");
    dialog.tabIndex = -1;

    var head = el(doc, "div", "d-jank-head");
    var headInfo = el(doc, "div", "d-jank-head-info");
    var title = el(doc, "h2", "d-jank-title", t("js.jank.title", "Latency Log"));
    title.id = "d-jank-title";
    var sub = el(doc, "p", "d-jank-sub");
    headInfo.appendChild(title);
    headInfo.appendChild(sub);

    var acts = el(doc, "div", "d-jank-acts");
    var copyMdBtn = el(doc, "button", "d-jank-btn", t("js.jank.copy.md", "Copy Markdown"));
    copyMdBtn.type = "button";
    var copyJsonBtn = el(doc, "button", "d-jank-btn d-jank-btn-muted", t("js.jank.copy.json", "Copy JSON"));
    copyJsonBtn.type = "button";
    var clearBtn = el(doc, "button", "d-jank-btn d-jank-btn-danger", t("js.jank.clear", "Clear"));
    clearBtn.type = "button";
    var closeBtn = el(doc, "button", "d-jank-btn d-jank-btn-muted", t("js.jank.close", "Close"));
    closeBtn.type = "button";
    acts.appendChild(copyMdBtn);
    acts.appendChild(copyJsonBtn);
    acts.appendChild(clearBtn);
    acts.appendChild(closeBtn);
    head.appendChild(headInfo);
    head.appendChild(acts);

    var tabBar = el(doc, "div", "d-jank-tabbar");
    var tabList = el(doc, "div", "d-jank-tabs");
    tabList.setAttribute("role", "tablist");
    tabList.setAttribute("aria-label", t("js.jank.tabs.label", "Latency source"));
    var uiTab = makeTab(doc, "ui", t("js.jank.tab.ui", "UI"));
    var serverTab = makeTab(doc, "server", t("js.jank.tab.server", "Server"));
    tabList.appendChild(uiTab.btn);
    tabList.appendChild(serverTab.btn);
    tabBar.appendChild(tabList);

    var uiPanel = makePanel(doc, "ui");
    var srvPanel = makePanel(doc, "server");
    srvPanel.hidden = true;

    var empty = el(doc, "div", "d-jank-empty");
    empty.appendChild(el(doc, "p", "d-jank-empty-title", t("js.jank.empty.title", "No UI stalls >= {0}ms recorded yet", STALL_THRESHOLD_MS)));
    empty.appendChild(el(doc, "p", "d-jank-empty-sub", t("js.jank.empty.body", "Monitoring Long Animation Frames and UI spans passively in memory. Slow interactions will appear here automatically.")));

    var body = el(doc, "div", "d-jank-body");
    var list = el(doc, "div", "d-jank-list");
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", t("js.jank.tab.ui", "UI"));
    var detail = el(doc, "div", "d-jank-detail");
    body.appendChild(list);
    body.appendChild(detail);
    uiPanel.appendChild(empty);
    uiPanel.appendChild(body);

    var srvBar = el(doc, "div", "d-jank-srv-bar");
    var srvStatus = el(doc, "p", "d-jank-srv-status");
    srvStatus.setAttribute("aria-live", "polite");
    var refreshBtn = el(doc, "button", "d-jank-btn d-jank-btn-muted d-jank-refresh", t("js.jank.refresh", "Refresh"));
    refreshBtn.type = "button";
    srvBar.appendChild(srvStatus);
    srvBar.appendChild(refreshBtn);
    var srvMsg = el(doc, "div", "d-jank-srv-msg");
    var srvMsgTitle = el(doc, "p", "d-jank-srv-msg-title");
    var srvMsgBody = el(doc, "p", "d-jank-srv-msg-sub");
    srvMsg.appendChild(srvMsgTitle);
    srvMsg.appendChild(srvMsgBody);
    var srvList = el(doc, "div", "d-jank-srv-list");
    srvList.setAttribute("role", "list");
    srvList.setAttribute("aria-label", t("js.jank.tab.server", "Server"));
    srvList.hidden = true;
    srvPanel.appendChild(srvBar);
    srvPanel.appendChild(srvMsg);
    srvPanel.appendChild(srvList);

    var foot = el(doc, "div", "d-jank-foot");
    var footNote = el(doc, "p", "d-jank-note");
    foot.appendChild(footNote);

    dialog.appendChild(head);
    dialog.appendChild(tabBar);
    dialog.appendChild(uiPanel);
    dialog.appendChild(srvPanel);
    dialog.appendChild(foot);
    scrim.appendChild(dialog);
    doc.body.appendChild(scrim);

    scrim.addEventListener("click", function (ev) {
      if (ev.target === scrim) closeModal();
    });
    closeBtn.addEventListener("click", closeModal);
    // Clear acts on the active tab only: local UI ring, or the daemon ring.
    clearBtn.addEventListener("click", function () {
      if (activeTab === "server") clearServer();
      else clear();
    });
    refreshBtn.addEventListener("click", refreshServer);
    uiTab.btn.addEventListener("click", function () { selectTab("ui", false); });
    serverTab.btn.addEventListener("click", function () { selectTab("server", false); });
    tabList.addEventListener("keydown", function (ev) {
      var next = ev.key === "ArrowLeft" || ev.key === "Home" ? "ui"
        : ev.key === "ArrowRight" || ev.key === "End" ? "server" : "";
      if (!next) return;
      ev.preventDefault();
      selectTab(next, true);
    });
    copyMdBtn.addEventListener("click", function () {
      performCopy(formatMarkdown(), t("js.jank.copied.md", "Copied stall report (Markdown)"));
    });
    copyJsonBtn.addEventListener("click", function () {
      performCopy(formatJSON(), t("js.jank.copied.json", "Copied stall log (JSON)"));
    });
    dialog.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape") {
        ev.preventDefault();
        closeModal();
        return;
      }
      if ((ev.key === "ArrowDown" || ev.key === "ArrowUp") && activeTab === "ui" && stalls.length > 0) {
        ev.preventDefault();
        var rev = getStalls().reverse();
        var cur = 0;
        for (var i = 0; i < rev.length; i++) {
          if (rev[i].id === selectedId) { cur = i; break; }
        }
        var next = ev.key === "ArrowDown" ? Math.min(rev.length - 1, cur + 1) : Math.max(0, cur - 1);
        selectedId = rev[next].id;
        renderModal();
        var btns = list.querySelectorAll(".d-jank-item");
        if (btns[next] && typeof btns[next].focus === "function") btns[next].focus();
      }
    });

    modalEls = {
      scrim: scrim, dialog: dialog, sub: sub,
      copyMdBtn: copyMdBtn, copyJsonBtn: copyJsonBtn, clearBtn: clearBtn, closeBtn: closeBtn,
      tabs: { ui: uiTab, server: serverTab }, panels: { ui: uiPanel, server: srvPanel },
      refreshBtn: refreshBtn, srvStatus: srvStatus, srvMsg: srvMsg, srvMsgTitle: srvMsgTitle,
      srvMsgBody: srvMsgBody, srvList: srvList,
      empty: empty, body: body, list: list, detail: detail, footNote: footNote
    };
    serverDirty = true;
    return modalEls;
  }

  function makeTab(doc, key, label) {
    var btn = el(doc, "button", "d-jank-tab");
    btn.type = "button";
    btn.id = "d-jank-tab-" + key;
    btn.setAttribute("role", "tab");
    btn.setAttribute("aria-controls", "d-jank-panel-" + key);
    btn.setAttribute("data-tab", key);
    var count = el(doc, "span", "d-jank-tab-n");
    count.hidden = true;
    btn.appendChild(el(doc, "span", "d-jank-tab-label", label));
    btn.appendChild(count);
    return { btn: btn, count: count };
  }

  function makePanel(doc, key) {
    var panel = el(doc, "div", "d-jank-panel d-jank-panel-" + key);
    panel.id = "d-jank-panel-" + key;
    panel.setAttribute("role", "tabpanel");
    panel.setAttribute("aria-labelledby", "d-jank-tab-" + key);
    return panel;
  }

  function selectTab(key, focus) {
    if (key !== "ui" && key !== "server") return;
    activeTab = key;
    if (!modalEls) return;
    if (modalOpen) renderModal();
    var btn = modalEls.tabs[key].btn;
    if (focus && typeof btn.focus === "function") btn.focus();
  }

  function syncTabs(m) {
    ["ui", "server"].forEach(function (key) {
      var on = key === activeTab;
      m.tabs[key].btn.setAttribute("aria-selected", on ? "true" : "false");
      m.tabs[key].btn.tabIndex = on ? 0 : -1;
      m.panels[key].hidden = !on;
    });
    var uiCount = stalls.length;
    m.tabs.ui.count.textContent = uiCount > 0 ? String(uiCount) : "";
    m.tabs.ui.count.hidden = uiCount <= 0;
    var srvCount = serverState.status === "ok" ? serverState.entries.length : 0;
    m.tabs.server.count.textContent = srvCount > 0 ? String(srvCount) : "";
    m.tabs.server.count.hidden = srvCount <= 0;
  }

  function serverStatusLine() {
    if (serverLoading) return t("js.jank.server.loading", "Loading server latency snapshot…");
    if (serverState.status === "ok") return t("js.jank.server.fetched", "Fetched {0}", formatWallTime(serverFetchedMs));
    return "";
  }

  // Rebuilds at most 10 rows, and only after a server state change.
  function renderServerPanel(m, doc) {
    m.refreshBtn.disabled = serverLoading;
    m.panels.server.setAttribute("aria-busy", serverLoading ? "true" : "false");
    if (!serverDirty) return;
    serverDirty = false;
    var s = serverState;
    m.srvStatus.textContent = serverStatusLine();
    var msgTitle = "";
    var msgBody = "";
    if (s.status === "not_fetched") {
      msgTitle = serverLoading ? t("js.jank.server.loading", "Loading server latency snapshot…") : "";
    } else if (s.status === "unsupported") {
      msgTitle = t("js.jank.server.unsupported.title", "Server latency logging is not available");
      msgBody = t("js.jank.server.unsupported.body", "This daemon does not support server latency logging yet. Update the daemon to record slow dashboard HTTP requests.");
    } else if (s.status === "error") {
      msgTitle = t("js.jank.server.error.title", "Could not load server latency");
      msgBody = t("js.jank.server.error.body", "{0}: {1}", s.httpStatus ? "HTTP " + s.httpStatus : "network", s.message);
    } else if (s.entries.length === 0) {
      msgTitle = t("js.jank.server.empty.title", "No server requests >= {0}ms recorded yet", s.thresholdMs);
      msgBody = t("js.jank.server.empty.body", "The daemon keeps the latest {0} slow short dashboard HTTP requests in memory only. Streams and upgrades are excluded.", s.capacity);
    }
    m.srvMsgTitle.textContent = msgTitle;
    m.srvMsgBody.textContent = msgBody;
    m.srvMsgBody.hidden = !msgBody;
    m.srvMsg.hidden = !msgTitle;
    var rows = s.status === "ok" ? s.entries : [];
    m.srvList.textContent = "";
    m.srvList.hidden = rows.length === 0;
    for (var i = 0; i < rows.length; i++) {
      var e = rows[i];
      var row = el(doc, "div", "d-jank-srv-row");
      row.setAttribute("role", "listitem");
      var top = el(doc, "div", "d-jank-srv-top");
      top.appendChild(el(doc, "span", "d-jank-dur " + (e.durationMs >= 1000 ? "d-jank-sev-crit" : "d-jank-sev-warn"), e.durationMs + "ms"));
      if (e.method) top.appendChild(el(doc, "span", "d-jank-srv-method", e.method));
      var route = el(doc, "span", "d-jank-srv-route", e.route || "—");
      route.title = e.route;
      top.appendChild(route);
      var codeCls = e.status >= 500 ? " d-jank-sev-crit" : e.status >= 400 ? " d-jank-sev-warn" : "";
      top.appendChild(el(doc, "span", "d-jank-srv-code" + codeCls, e.status ? String(e.status) : "—"));
      var meta = el(doc, "div", "d-jank-srv-meta");
      var when = el(doc, "span", "d-jank-srv-when", formatWallTime(e.completedAtMs));
      if (e.completedAt) when.title = e.completedAt;
      meta.appendChild(when);
      if (e.sessionLabel) meta.appendChild(el(doc, "span", "d-jank-tag", e.sessionLabel));
      row.appendChild(top);
      row.appendChild(meta);
      m.srvList.appendChild(row);
    }
  }

  function performCopy(text, toastMsg) {
    if (activeOpts && typeof activeOpts.copyText === "function") {
      try { activeOpts.copyText(text, true); } catch (x) {}
    } else if (typeof navigator !== "undefined" && navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      try { navigator.clipboard.writeText(text); } catch (y) {}
    }
    if (typeof window !== "undefined" && window.WsToast && typeof window.WsToast.show === "function") {
      try { window.WsToast.show(toastMsg); } catch (z) {}
    }
  }

  function renderKV(doc, wrap, label, val) {
    var kv = el(doc, "div", "d-jank-kv");
    kv.appendChild(el(doc, "span", "d-jank-k", label));
    kv.appendChild(el(doc, "span", "d-jank-v", val));
    wrap.appendChild(kv);
  }

  function formatMinorSummaryText() {
    if (minorCount <= 0) {
      return t("js.jank.minor.zero", "100–399ms LoAFs: 0");
    }
    var topPart = minorTopInvoker ? (" · " + "max invoker: " + minorTopInvoker) : "";
    return t("js.jank.minor.summary", "100–399ms LoAFs: {0} (max {1}ms{2})", minorCount, minorMaxMs, topPart);
  }

  function syncModalSubtitle(m, stallCount) {
    if (!m || !m.sub) return;
    if (activeTab === "server") {
      var th = serverState.thresholdMs || SERVER_THRESHOLD_MS;
      var cap = serverState.capacity || SERVER_CAP;
      m.sub.textContent = t("js.jank.server.subtitle", "Daemon-wide short HTTP requests · threshold {0}ms · last {1}", th, cap);
    } else {
      var base = stallCount === 0
        ? t("js.jank.subtitle.zero", "Passive monitor active · threshold {0}ms · 0 stalls recorded", STALL_THRESHOLD_MS)
        : t("js.jank.subtitle.count", "{0} stalls captured (last {1}) · threshold {2}ms", stallCount, STALL_CAP, STALL_THRESHOLD_MS);
      m.sub.textContent = base + " · " + formatMinorSummaryText();
    }
    var hasUiExport = stallCount > 0 || minorCount > 0;
    var hasAnyExport = hasUiExport || serverState.status !== "not_fetched";
    m.copyMdBtn.disabled = !hasAnyExport;
    m.copyJsonBtn.disabled = !hasAnyExport;
    m.clearBtn.disabled = activeTab === "server"
      ? serverLoading || serverState.status !== "ok" || serverState.entries.length === 0
      : !hasUiExport;
  }

  function renderModal() {
    var m = modalEls;
    var doc = typeof document !== "undefined" ? document : null;
    if (!m || !doc) return;

    var modeLabel = observerMode === "loaf"
      ? t("js.jank.mode.loaf", "LoAF + spans")
      : t("js.jank.mode.fallback", "Longtask + spans");
    m.footNote.textContent = t("js.jank.note", "In-memory only · metadata scrubbed · {0}", modeLabel);

    var rev = getStalls().reverse();
    syncTabs(m);
    syncModalSubtitle(m, rev.length);
    renderServerPanel(m, doc);

    var hasData = rev.length > 0;
    m.empty.hidden = hasData;
    m.body.hidden = !hasData;

    if (!hasData) {
      m.list.textContent = "";
      m.detail.textContent = "";
      return;
    }

    var selected = null;
    for (var i = 0; i < rev.length; i++) {
      if (rev[i].id === selectedId) { selected = rev[i]; break; }
    }
    if (!selected) {
      selected = rev[0];
      selectedId = selected.id;
    }

    m.list.textContent = "";
    for (var idx = 0; idx < rev.length; idx++) {
      (function (st) {
        var btn = el(doc, "button", "d-jank-item");
        btn.type = "button";
        btn.setAttribute("role", "option");
        btn.setAttribute("aria-selected", st.id === selected.id ? "true" : "false");

        var top = el(doc, "div", "d-jank-item-top");
        var durCls = "d-jank-dur " + (st.durMs >= 1000 ? "d-jank-sev-crit" : "d-jank-sev-warn");
        top.appendChild(el(doc, "span", durCls, st.durMs + "ms"));
        top.appendChild(el(doc, "span", "d-jank-time", formatWallTime(st.wallTs)));

        var meta = el(doc, "div", "d-jank-item-meta");
        meta.appendChild(el(doc, "span", "d-jank-tag", st.frameKind));
        var primarySrc = (st.scripts && st.scripts[0] && (st.scripts[0].loc || st.scripts[0].mappedFile || st.scripts[0].fn || st.scripts[0].invoker)) ||
          (st.trigger && st.trigger.op) ||
          (Array.isArray(st.sources) ? st.sources.join("+") : st.source);
        meta.appendChild(el(doc, "span", "d-jank-item-src", primarySrc));

        btn.appendChild(top);
        btn.appendChild(meta);
        var age = el(doc, "time", "d-jank-relative", t("js.relago.now", "just now"));
        age.setAttribute("data-ms", String(st.wallTs));
        age.setAttribute("data-f", "relago");
        age.title = formatWallTime(st.wallTs);
        btn.appendChild(age);
        if (typeof window !== "undefined" && typeof window.wsFmtTimes === "function") {
          window.wsFmtTimes(btn);
        }
        btn.addEventListener("click", function () {
          selectedId = st.id;
          renderModal();
        });
        m.list.appendChild(btn);
      })(rev[idx]);
    }

    m.detail.textContent = "";
    var summary = el(doc, "div", "d-jank-summary");
    renderKV(doc, summary, t("js.jank.col.duration", "Duration"), selected.durMs + "ms");
    renderKV(doc, summary, t("js.jank.col.blocking", "Blocking"), selected.blockingMs !== null ? (selected.blockingMs + "ms") : "—");
    var rsText = (selected.renderMs !== null ? (selected.renderMs + "ms") : "—") + " / " +
      (selected.renderTailMs !== null ? (selected.renderTailMs + "ms") : "—");
    renderKV(doc, summary, t("js.jank.col.render", "Render / Style"), rsText);
    var srcListText = (Array.isArray(selected.sources) ? selected.sources.join("+") : selected.source) + " · " + selected.frameKind;
    renderKV(doc, summary, t("js.jank.col.source", "Capture / Frame"), srcListText);
    m.detail.appendChild(summary);

    var scSec = el(doc, "div", "d-jank-sec");
    scSec.appendChild(el(doc, "h3", "d-jank-sec-h", t("js.jank.sec.scripts", "Top culprit scripts")));
    if (!selected.scripts || selected.scripts.length === 0) {
      scSec.appendChild(el(doc, "p", "d-jank-note", t("js.jank.sec.scripts.empty", "No script timings captured for this stall.")));
    } else {
      var scWrap = el(doc, "div", "d-jank-scripts");
      for (var j = 0; j < selected.scripts.length; j++) {
        var sc = selected.scripts[j];
        var card = el(doc, "div", "d-jank-script");
        var scTop = el(doc, "div", "d-jank-script-top");
        var label = (sc.fn ? (sc.fn + " · ") : "") + (sc.invoker || sc.invokerType || "script");
        scTop.appendChild(el(doc, "span", "d-jank-script-inv", label));
        scTop.appendChild(el(doc, "span", "d-jank-time", sc.durMs + "ms"));
        card.appendChild(scTop);
        if (sc.loc || sc.sourceURL) {
          card.appendChild(el(doc, "div", "d-jank-script-loc", sc.loc || sc.sourceURL));
        }
        var extra = [];
        if (sc.invokerType) extra.push(sc.invokerType);
        if (sc.forcedStyleMs > 0) extra.push("style " + sc.forcedStyleMs + "ms");
        if (sc.pauseMs > 0) extra.push("pause " + sc.pauseMs + "ms");
        if (sc.windowAttribution) extra.push(sc.windowAttribution);
        if (extra.length) card.appendChild(el(doc, "div", "d-jank-script-meta", extra.join(" · ")));
        scWrap.appendChild(card);
      }
      scSec.appendChild(scWrap);
    }
    m.detail.appendChild(scSec);

    var crSec = el(doc, "div", "d-jank-sec");
    var crumbs = selected.crumbs || [];
    crSec.appendChild(el(doc, "h3", "d-jank-sec-h", t("js.jank.sec.crumbs", "Leading breadcrumbs ({0})", crumbs.length)));
    if (crumbs.length === 0) {
      crSec.appendChild(el(doc, "p", "d-jank-note", t("js.jank.sec.crumbs.empty", "No instrumented breadcrumbs recorded right before this stall.")));
    } else {
      var crWrap = el(doc, "div", "d-jank-crumbs");
      for (var k = 0; k < crumbs.length; k++) {
        var row = el(doc, "div", "d-jank-crumb");
        row.appendChild(el(doc, "span", "d-jank-crumb-main", formatCrumbSummary(crumbs[k])));
        row.appendChild(el(doc, "span", "d-jank-crumb-ts", formatWallTime(crumbs[k].wallTs)));
        crWrap.appendChild(row);
      }
      crSec.appendChild(crWrap);
    }
    m.detail.appendChild(crSec);

    var rawDet = el(doc, "details", "d-jank-raw-wrap");
    rawDet.appendChild(el(doc, "summary", "", t("js.jank.sec.raw", "Raw scrubbed JSON")));
    rawDet.appendChild(el(doc, "pre", "d-jank-raw", JSON.stringify(selected, null, 2)));
    m.detail.appendChild(rawDet);
  }

  function openModal(opts) {
    activeOpts = opts || null;
    if (activeOpts && typeof activeOpts.closeMenu === "function") {
      try { activeOpts.closeMenu(); } catch (x) {}
    }
    prevFocus = (opts && opts.triggerEl) || (typeof document !== "undefined" ? document.activeElement : null);
    var m = ensureModal();
    if (!m) return;
    modalOpen = true;
    m.scrim.hidden = false;
    m.dialog.hidden = false;
    renderModal();
    if (typeof m.dialog.focus === "function") m.dialog.focus();
    refreshServer();
  }

  function closeModal() {
    modalOpen = false;
    cancelServerRequest();
    if (modalEls) {
      modalEls.scrim.hidden = true;
      modalEls.dialog.hidden = true;
    }
    if (prevFocus && prevFocus.isConnected !== false && typeof prevFocus.focus === "function") {
      try { prevFocus.focus(); } catch (x) {}
    }
    prevFocus = null;
  }

  return {
    THRESHOLD_MS: STALL_THRESHOLD_MS,
    start: start,
    stop: stop,
    crumb: crumb,
    stage: stage,
    now: nowPerf,
    begin: begin,
    end: end,
    span: span,
    ingest: ingest,
    ingestMinor: ingestMinor,
    ingestEntries: ingestEntries,
    setRelay: setRelay,
    setMinorRelay: setMinorRelay,
    onChange: onChange,
    getStalls: getStalls,
    getMinorStats: getMinorStats,
    getCrumbs: getCrumbs,
    clear: clear,
    mapLocation: mapLocation,
    scrubString: scrubString,
    scrubUrlPath: scrubUrlPath,
    formatJSON: formatJSON,
    formatMarkdown: formatMarkdown,
    getServerLatency: getServerLatency,
    openModal: openModal,
    closeModal: closeModal,
    mode: function () { return observerMode; },
    count: function () { return stalls.length; }
  };
})();
if (typeof window !== "undefined") window.WsJank = WsJank;
if (typeof globalThis !== "undefined") globalThis.WsJank = WsJank;
if (typeof window !== "undefined" && typeof PerformanceObserver === "function") WsJank.start();
