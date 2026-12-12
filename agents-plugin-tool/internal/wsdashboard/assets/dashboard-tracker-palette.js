  // --- search palette: the rendered rail and this session's board only -----
  function paletteText(el) {
    if (!el) return "";
    var copy = el.cloneNode(true);
    q("script, style, template, noscript", copy).forEach(function (n) { n.remove(); });
    return copy.textContent.replace(/\s+/g, " ").trim();
  }
  function paletteBodyText(body) {
    var frame = body && body.querySelector(".doc-frame");
    if (!frame) return paletteText(body);
    if (frame.getAttribute("data-mockup-src") !== null || frame.getAttribute("data-fallback-text") !== null) {
      return (frame.getAttribute("data-fallback-text") || "").replace(/\s+/g, " ").trim();
    }
    // Both mounted frames and inert placeholders retain the source document.
    // A template reads its text without executing scripts or fetching images.
    var parsed = doc.createElement("template");
    parsed.innerHTML = frame.getAttribute("data-srcdoc") || frame.getAttribute("srcdoc") || "";
    return paletteText(parsed.content.querySelector(".doc-body"));
  }
  function paletteEntryText(entry) {
    function own(selector) {
      return q(selector, entry).filter(function (n) { return n.closest(".wb-entry") === entry; })[0];
    }
    var recap = own(".entry-recap"), body = own(".entry-body");
    if (recap || body) return (paletteText(recap) + " " + paletteBodyText(body)).trim();
    var line = own(".entry-text");
    if (!line) return "";
    var copy = line.cloneNode(true);
    q("time", copy).forEach(function (n) { n.remove(); });
    return paletteText(copy).replace(/^—\s*/, "");
  }
  function paletteRows(update) {
    // The board caps its initially rendered closed topics. Reuse its existing
    // show-more path so older hits are searchable and already mounted to jump to.
    if (update) { paletteClosed(update); paletteHistory(update); }
    var rows = [];
    q("#rail .rs[data-rid]", framed ? shParentDoc() : doc).forEach(function (el) {
      var label = el.querySelector(".rid"), link = el.querySelector("a.rl");
      if (label && link) rows.push({ group: 0, kind: "session", title: label.textContent.trim(), href: link.getAttribute("href") });
    });
    boardQ("section.topic[data-topic]").forEach(function (topic) {
      var name = topic.getAttribute("data-topic");
      var vRoots = topic.hasAttribute("data-wb-virtual") && window.WsBoardVirtual && window.WsBoardVirtual.searchRoots
        ? window.WsBoardVirtual.searchRoots(name)
        : null;
      var stashedRoot = vRoots && vRoots.length === 1 && vRoots[0] && vRoots[0].tagName === "SECTION" && vRoots[0].hasAttribute("data-topic")
        ? vRoots[0]
        : null;
      var headRoot = stashedRoot || topic;
      var scanRoots = stashedRoot ? [stashedRoot] : vRoots && vRoots.length ? [topic].concat(vRoots) : [topic];
      var label = paletteText(headRoot.querySelector(".tname")) || paletteText(topic.querySelector(".tname")) || name;
      var time = headRoot.querySelector(".tbar time") || topic.querySelector(".tbar time"), at = time ? Number(time.getAttribute("data-at")) || Date.parse(time.getAttribute("datetime")) || 0 : 0;
      rows.push({ group: 1, kind: "board-topic", topic: name, title: label, at: at });
      // Only the topic-owned fold can supply a body, never a stream panel.
      var body = null;
      for (var bi = 0; bi < scanRoots.length && !body; bi++) {
        var r = scanRoots[bi];
        if (!r || r.nodeType !== 1) continue;
        if (r.tagName === "SECTION" && r.hasAttribute("data-topic")) body = r.querySelector(":scope > .tdoc > .doc-body");
        else if (r.classList && r.classList.contains("tdoc")) body = r.querySelector(":scope > .doc-body");
      }
      var text = paletteBodyText(body);
      var recap = paletteText(headRoot.querySelector(".rtext"));
      text = (recap + " " + text).trim();
      if (body && text) rows.push({ group: 2, kind: "board-body", topic: name, title: text, hint: label });
      var seenEntries = Object.create(null);
      function entries(root) {
        q("article.wb-entry", root).forEach(function (entry) {
          if (entry.id && seenEntries[entry.id]) return;
          if (entry.id) seenEntries[entry.id] = true;
          var clock = q("time.entry-at", entry).filter(function (n) { return n.closest(".wb-entry") === entry; })[0];
          var panelId = entry.getAttribute("data-panel") || "";
          var entryKind = entry.getAttribute("data-kind") || "";
          var row = { group: 5, kind: "board-entry", topic: name, entry: entry.id,
            title: paletteEntryText(entry), hint: label + (clock ? " · " + paletteText(clock) : "") };
          if (panelId) row.panel = panelId;
          if (entryKind) row.entryKind = entryKind;
          rows.push(row);
        });
      }
      var seenStreams = new Set();
      function scanStream(stream) {
        if (!stream || seenStreams.has(stream)) return;
        seenStreams.add(stream);
        entries(stream);
        q("template[data-history-page], template[data-history-gap]", stream).forEach(function (page) { entries(page.content); });
      }
      scanRoots.forEach(function (r) {
        if (!r || r.nodeType !== 1) return;
        if (r.classList && r.classList.contains("topic-stream")) scanStream(r);
        q(".topic-stream", r).forEach(scanStream);
      });
      var seenItems = Object.create(null);
      function scanItem(item) {
        var id = /^item-(\d+)$/.exec(item.id);
        if (!id || seenItems[id[1]]) return;
        seenItems[id[1]] = true;
        var title = paletteText(item.querySelector(".title, .wb-hmain > b, .wb-hmain > a, .stext > b"));
        rows.push({ group: 3, kind: "board-item", topic: name, id: id[1], title: title, hint: label, at: at });
        var answer = q(".pick, .ans, .quote, .stamp, .said", item).map(paletteText).join(" ");
        if (item.hasAttribute("data-id")) {
          var draft = readItem(item);
          if (draft) answer += " " + draft.answer + " " + draft.note;
        }
        if (answer.trim()) rows.push({ group: 4, kind: "board-answer", topic: name, id: id[1], title: answer.trim(), hint: label + " · " + title });
      }
      function scanItemsIn(root) {
        if (!root) return;
        if (root.nodeType === 1 && root.id && /^item-\d+$/.test(root.id)) scanItem(root);
        q('[id^="item-"]', root).forEach(scanItem);
        q("template[data-history-page], template[data-history-gap]", root).forEach(function (page) {
          q('[id^="item-"]', page.content).forEach(scanItem);
        });
      }
      scanRoots.forEach(scanItemsIn);
    });
    return rows;
  }
  // Capsule candidates share the selected board's labels and closed-page route.
  // Parse older pages inertly rather than opening folds or changing reader history.
  var capsuleTopicLoad = null, capsuleTopicKey = "";
  function capsuleTopics(done) {
    if (!rid || shell) { done([]); return; }
    var board = region("board"), more = boardQ("button.closed-more[data-closed-next]")[0];
    var key = (board && board.getAttribute("data-h") || "") + ":" + (more ? more.getAttribute("data-closed-next") : "end");
    if (!capsuleTopicLoad || key !== capsuleTopicKey) {
      capsuleTopicKey = key;
      var rows = [], seen = {};
      function add(topics) {
        topics.forEach(function (topic) {
          var id = topic.getAttribute("data-topic");
          if (!id || seen[id]) return;
          seen[id] = true; rows.push({ id: id, label: paletteText(topic.querySelector(".tname")) || id });
        });
      }
      add(boardQ("section.topic[data-topic]"));
      function page(next) {
        if (next == null || !window.fetch) return Promise.resolve(rows);
        return fetch("/s/" + rid + "/closed?from=" + encodeURIComponent(next), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
          if (!r.ok) throw new Error("HTTP " + r.status);
          return r.json();
        }).then(function (res) {
          var parsed = frag(res.html || "");
          add(q("section.topic[data-topic]", parsed));
          var button = parsed.querySelector("button.closed-more[data-closed-next]"), after = button && button.getAttribute("data-closed-next");
          return after != null && Number(after) > Number(next) ? page(after) : rows;
        });
      }
      capsuleTopicLoad = page(more ? more.getAttribute("data-closed-next") : null).catch(function () {
        capsuleTopicLoad = null;
        // A failed closed-page load is not a complete topic inventory.
        return [];
      });
    }
    capsuleTopicLoad.then(done);
  }
  // Lazy board history leaves older entries out of the page; fetch them so
  // the entry search stays complete.
  function paletteHistory(update) {
    var w = window.wbHistory;
    if (!w || !w.hydrateAll) return;
    var virtual = window.WsBoardVirtual;
    w.hydrateAll(doc, virtual && virtual.searchRoots).then(function (n) { if (n) update(paletteRows()); });
    if (virtual && virtual.hydrateLazySearch && window.wbHistoryFetch) {
      virtual.hydrateLazySearch().then(function (n) { if (n) update(paletteRows()); }).catch(function () {});
    }
  }
  function paletteClosed(update) {
    var more = boardQ("button.closed-more[data-closed-next]")[0];
    if (!more || more.disabled) return;
    loadClosed(more).then(function (loaded) {
      if (!loaded) return;
      update(paletteRows());
      paletteHistory(update);
      paletteClosed(update);
    });
  }
  // o.keep (the palette's Ctrl+Enter) scrolls and flashes the target behind
  // the open palette, which keeps the focus.
  function palettePick(row, o) {
    if (row.kind === "session") { go(row.href); return; }
    if (window.wbPill && window.wbPill.apply && !window.wbPill.apply(function () { palettePick(row, o); })) return;
    // Look the target up again: an SSE board swap may have replaced its node
    // while the palette was open. Open every enclosing fold before scrolling.
    var topic = boardQ("section.topic[data-topic]").filter(function (n) { return n.getAttribute("data-topic") === row.topic; })[0];
    if (!topic) return;
    if (topic.hasAttribute("data-wb-virtual") && window.WsBoardAnchor && window.WsBoardAnchor.hydrate) {
      window.WsBoardAnchor.hydrate(topic, { immediate: true });
    }
    var target = row.id ? $("item-" + row.id) : topic;
    var historyId = row.kind === "board-entry" ? row.entry : (!target && row.id ? "item-" + row.id : "");
    if (!target && !historyId) return;
    function prepare(owner) {
      if (window.WsCards) window.WsCards.unfoldTopic(owner);
      if (doc.body.classList.contains("tk-paged") && tkApi) tkApi.leavePage();
      if (live && !tabShown("board")) setTab("board");
    }
    var waited = false;
    function entryPick() {
      if (window.wbPill && window.wbPill.apply && !window.wbPill.apply(entryPick)) return;
      // Overview releases held board swaps before after callbacks; look up
      // the live topic again rather than navigating a detached history tree.
      var owner = boardQ("section.topic[data-topic]").filter(function (n) { return n.getAttribute("data-topic") === row.topic; })[0];
      if (!owner) return;
      if (owner.hasAttribute("data-wb-virtual") && window.WsBoardAnchor && window.WsBoardAnchor.hydrate) {
        window.WsBoardAnchor.hydrate(owner, { immediate: true });
      }
      var prepared = false;
      var entry = window.wbHistory && window.wbHistory.loadTarget(owner, historyId, function () {
        if (prepared) return;
        prepared = true;
        prepare(owner);
      });
      // An entry or settled item in history the page has not fetched yet:
      // pick again once its topic arrives.
      var waiting = !entry && !waited && window.wbHistory && window.wbHistory.loading && window.wbHistory.loading(historyId);
      if (waiting) { waited = true; waiting.then(entryPick); return; }
      if (!entry) { palettePick({ kind: "board-topic", topic: row.topic }, o); return; }
      // History owns disclosure, flash and viewport landing. In particular,
      // scrollIntoView would scroll its clipped box and break bottom anchoring.
      if (!(o && o.keep)) {
        entry.setAttribute("tabindex", "-1");
        entry.focus({ preventScroll: true });
      }
    }
    if (window.WsOverview && window.WsOverview.pick(topic, o)) {
      if (historyId) window.WsOverview.after(function () {
        // During entry animation, after is not an exit barrier: hand off
        // again until Overview has finished its queued exit.
        if (window.WsOverview.holding()) palettePick(row, o);
        else entryPick();
      });
      return;
    }
    if (historyId) { entryPick(); return; }
    prepare(topic);
    if (row.kind === "board-body") target = topic.querySelector(".tdoc") || topic;
    // A paired reply card opens too, unless the pick is its reply band (#eR).
    var band = !!target.closest(".wb-pair-reply");
    for (var p = target; p && p !== topic.parentElement; p = p.parentElement) {
      if (p.tagName === "DETAILS") p.open = true;
      else if (!band && p.tagName === "DIV" && p.classList.contains("entry-panel")) window.wbPanel.setOpen(p, true);
    }
    if (!(o && o.keep)) {
      target.setAttribute("tabindex", "-1");
      target.focus({ preventScroll: true });
    }
    if (window.wbHistory && window.wbHistory.navigate) window.wbHistory.navigate(target, { behavior: "instant" });
    else {
      if (window.WsCards && window.WsCards.activate) window.WsCards.activate(target);
      var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(target);
      if (card) anchor.select(card, { smooth: false });
      if (target !== card) target.scrollIntoView({ block: "center", behavior: "instant" });
    }
    target.classList.remove("palette-flash");
    void target.offsetWidth;
    target.classList.add("palette-flash");
    setTimeout(function () { target.classList.remove("palette-flash"); }, 1600);
  }
  // The palette's file hooks (tracker.js keeps no page knowledge): the
  // session's file routes (fs_search.go, fs_routes.go), the preview card
  // (preview.js), and fs/act's open. A page without a session has none.
  function paletteFs(route, params, signal) {
    var qs = Object.keys(params).map(function (k) { return k + "=" + encodeURIComponent(params[k]); }).join("&");
    return fetch("/s/" + rid + "/fs/" + route + "?" + qs, { credentials: "same-origin", cache: "no-store", signal: signal }).then(function (r) {
      if (r.ok) return r.json();
      return r.text().then(function (t) { throw { status: r.status, text: (t || "").trim() }; });
    });
  }
  function paletteFiles(o) {
    if (!rid || !window.fetch) return o;
    o.fileLocal = function () { return root.hasAttribute("data-sysopen"); };
    o.fileScope = function () { var h = region("head"), m = h && h.querySelector(".meta"); return m ? m.textContent.trim() : ""; };
    o.fileFind = function (q, signal) { return paletteFs("find", { q: q }, signal); };
    o.fileSearch = function (q, signal) { return paletteFs("search", { q: q }, signal); };
    // the directory is the browsing root itself; dir equal to an absolute root is refused
    o.fileList = function (dir, signal) { return paletteFs("list", { root: dir }, signal); };
    o.filePreview = function (path, opt) { if (window.WsPreview) window.WsPreview.open(path, opt); };
    o.fileOpen = function (name, dir) {
      post("fs/act", { path: name, action: "open", root: dir }, function (ok, v) { toast(ok ? wsT("js.toast.openednative") : wsT("js.toast.openfail", v)); });
    };
    return o;
  }

  function paletteBoardEpoch() {
    var board = typeof region === "function" ? region("board") : null;
    var inc = root && root.getAttribute ? root.getAttribute("data-board-incarnation") || "" : "";
    var h = board && board.getAttribute ? board.getAttribute("data-h") || "" : "";
    var count = boardQ("section.topic[data-topic]").length;
    return inc + ":" + h + ":" + count;
  }
  function paletteHydrateOnce(onUpdate) {
    function hydrateHistory() {
      var list = [];
      var w = window.wbHistory, virtual = window.WsBoardVirtual;
      if (w && w.hydrateAll) {
        list.push(Promise.resolve(w.hydrateAll(doc, virtual && virtual.searchRoots)).then(function (n) {
          if (n && typeof onUpdate === "function") onUpdate(paletteRows());
        }).catch(function () {}));
      }
      if (virtual && virtual.hydrateLazySearch && window.wbHistoryFetch) {
        list.push(Promise.resolve(virtual.hydrateLazySearch()).then(function (n) {
          if (n && typeof onUpdate === "function") onUpdate(paletteRows());
        }).catch(function () {}));
      }
      return Promise.all(list);
    }
    var tasks = [];
    if (typeof boardStubWait === "function") {
      tasks.push(Promise.resolve(boardStubSearch()).then(function () {
        if (typeof onUpdate === "function") onUpdate(paletteRows());
        return hydrateHistory();
      }).catch(function () {}));
    }
    tasks.push(new Promise(function (resolve) {
      function stepClosed() {
        var more = boardQ("button.closed-more[data-closed-next]")[0];
        if (!more || more.disabled) { resolve(); return; }
        var p = loadClosed(more);
        if (!p || !p.then) { resolve(); return; }
        p.then(function (loaded) {
          if (!loaded) { resolve(); return; }
          if (typeof onUpdate === "function") onUpdate(paletteRows());
          hydrateHistory().then(stepClosed, stepClosed);
        }, function () { resolve(); });
      }
      stepClosed();
    }));
    tasks.push(hydrateHistory());
    return Promise.all(tasks).then(function () {
      var rows = paletteRows();
      if (typeof onUpdate === "function") onUpdate(rows);
      return rows;
    });
  }
  window.WsBoardPaletteBridge = {
    beginSearch: function () { window.WsBoardVirtual.beginSearch(); },
    endSearch: function () { window.WsBoardVirtual.endSearch(); },
    rows: function () { return paletteRows(); },
    hydrate: paletteHydrateOnce,
    pick: palettePick,
    epoch: paletteBoardEpoch
  };

  function tkMount() {
    var header = doc.querySelector(".dwrap > .top"), slot = framed ? null : $("qsslot"), wrap = doc.querySelector(".dwrap");
    if (!header || !wrap) return;
    header.classList.add("tk-room");
    if (tkSupport) tkAdapter.ext = supExt();
    tkApi = window.WsTracker.mount(tkAdapter, { header: header, qsSlot: slot, pageParent: wrap.querySelector(":scope > .dbody") || wrap, storagePrefix: "ws.tracker.", onRender: function (unreads) {
      syncSpinnerPhases(doc.getElementById("tkhandles"));
      tlTracker(unreads);
    },
      drawerHeight: drMax, drawerBoundary: $("composer") });
    window.WsExtChatHost = { openRegister: tkApi.openRegister, closeStore: tkApi.closeStore, height: drMax };
  }
  function tkSearch() {
    shCommandRoute({ key: "cmd-k", mode: "open" });
  }
  function trackerStart() {
    window.wsCapsuleTopics = capsuleTopics;
    if (!window.WsTracker || !window.fetch) return;
    // A frame the shell opens later revalidates this frame's answers (tkLent).
    window.wsTrackerAnswer = function (id) {
      if (!tkApi && (typeof sessionAuxiliaryReady !== "function" || sessionAuxiliaryReady("tracker", tkReload, true)) && !tkBusy) tkReload();
      return tkAnswers[id] || null;
    };
    if (typeof sessionAuxiliaryReady !== "function" || sessionAuxiliaryReady("tracker", tkReload, false)) tkReload();
  }
  // trackerNudge handles the stream's tracker event: a revision other than
  // the last one handled reloads. While a reload runs (the page load's, which
  // the stream's first event usually meets), the revision waits for its end
  // and reloads again only when the store list it read brought another one,
  // so a page loads once. trackerLost forgets the revision when the stream
  // drops, since a restarted daemon counts from 0 again; the reload that
  // follows (a frame shown again, a reconnect) revalidates what the page
  // holds, so an unchanged store answers it with 304s.
  function trackerNudge(rev) {
    if ((typeof compact !== "undefined" && compact) || !window.WsTracker || !window.fetch) return;
    if (typeof sessionAuxiliaryReady === "function" && !sessionAuxiliaryReady("tracker", tkReload, false)) return;
    if (tkBusy) { tkNudgedRev = rev; return; }
    if (rev === tkLastRev) return;
    tkLastRev = rev;
    tkReload();
  }
  function trackerLost() { tkLastRev = null; }

