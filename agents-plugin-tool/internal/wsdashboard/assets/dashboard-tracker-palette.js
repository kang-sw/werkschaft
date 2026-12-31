  // --- search palette: local rows and the board jump ----------------------
  function paletteText(el) {
    if (!el) return "";
    var copy = el.cloneNode(true);
    q("script, style, template, noscript", copy).forEach(function (n) { n.remove(); });
    return copy.textContent.replace(/\s+/g, " ").trim();
  }
  // paletteRows lists what the daemon's board search cannot know: the rail's
  // sessions and this page's unsent answers and notes. It reads the draft
  // stores, never the board's corpus, and never claims a draft is settled.
  function paletteRows() {
    var rows = [];
    q("#rail .rs[data-rid]", framed ? shParentDoc() : doc).forEach(function (el) {
      var label = typeof railName === "function" ? railName(el) : el.querySelector(".rid")?.textContent.trim();
      var link = el.querySelector("a.rl");
      if (label && link) rows.push({ group: 0, kind: "session", title: label, href: link.getAttribute("href") });
    });
    if (!region("board")) return rows;
    var labels = Object.create(null), drafts = Object.create(null);
    function label(topic) {
      if (!(topic in labels)) {
        var sec = boardTopicSection(topic);
        labels[topic] = paletteText(sec && sec.querySelector(".tname")) || topic;
      }
      return labels[topic];
    }
    function draft(id, topic, answer, note) {
      var item = boardItem(id), sec = item && item.closest("section.topic[data-topic]");
      topic = topic || (sec && sec.getAttribute("data-topic")) || "";
      var text = (answer + " " + note).trim();
      if (!topic || !text || drafts[id]) return;
      drafts[id] = true;
      var title = paletteText(item && item.querySelector(".title, .wb-hmain > b, .wb-hmain > a, .stext > b"));
      rows.push({ group: 4, kind: "board-answer", draft: true, topic: topic, id: id, title: text, hint: label(topic) + (title ? " · " + title : "") });
    }
    chipList().forEach(function (c) { draft(String(c.id), c.topic || paletteNavTopic(answerNav(c)), c.answer || "", c.note || ""); });
    if (window.WsBoardNotes) window.WsBoardNotes.entries("item:").forEach(function (n) {
      draft(String(n.id || n.key.slice(5)), n.topic, "", n.text.trim());
    });
    // A note on a topic or a panel opens its topic, or that panel.
    topicNoteEntries().forEach(function (n) {
      var row = { group: 2, kind: "board-body", topic: n.boardTopic, title: n.value.trim(), hint: label(n.boardTopic) };
      if (n.kind === "panel") { row.panel = n.id; row.draft = true; }
      rows.push(row);
    });
    return rows;
  }
  // paletteNavTopic is the topic name in a chip's topic-<hex> anchor.
  function paletteNavTopic(nav) {
    var hex = nav && /^topic-((?:[0-9a-f]{2})+)$/.exec(nav.topic);
    try { return hex ? decodeURIComponent(hex[1].replace(/../g, "%$&")) : ""; } catch (e) { return ""; }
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
  // One palette jump loads and lands at a time. It outlives the modal that
  // picked it and ends by landing, by finding nothing, by a newer jump, or by
  // a session switch, and holds only its own topic resident meanwhile.
  var paletteNav = null;
  function paletteEnd(nav) {
    if (paletteNav === nav) paletteNav = null;
    if (nav.release) nav.release();
    nav.release = null;
  }
  function paletteCancel() {
    var nav = paletteNav;
    if (!nav) return;
    nav.cancelled = true;
    if (nav.wait) nav.wait();
    paletteEnd(nav);
    if (nav.controller) nav.controller.abort();
  }
  onSessionReset(paletteCancel);
  window.addEventListener("pagehide", paletteCancel);
  // Only a selected draft missing from local history needs this lookup.
  // Jump results include partial IDs and other topics. Send only the ID.
  function paletteDraftAnchor(row, signal) {
    var panel = row.kind === "board-panel", id = panel ? row.panel : row.id;
    if (!(panel ? /^p[1-9][0-9]*$/ : /^[1-9][0-9]*$/).test(id)) return Promise.resolve(null);
    return fetch("/s/" + encodeURIComponent(rid) + "/board/search?mode=jump&q=" + encodeURIComponent(id), {
      credentials: "same-origin", cache: "no-store", signal: signal
    }).then(function (r) {
      return r.ok ? r.json() : null;
    }).then(function (data) {
      if (!data || data.complete !== true || !Array.isArray(data.results)) return null;
      return data.results.find(function (hit) {
        if (!hit || hit.topic !== row.topic) return false;
        return panel ? hit.kind === "board-panel" && hit.panel === id : hit.kind === "board-item" && hit.id === id;
      });
    }).catch(function () { return null; });
  }
  // palettePick opens a palette row. o.keep scrolls and flashes the target
  // behind the open palette, which keeps the focus; o.origin ("click" or
  // "keyboard") decides what history may load to reach it (seekPalette).
  function palettePick(row, o) {
    if (!row) return Promise.resolve();
    paletteCancel();
    if (row.kind === "session") { go(row.href); return Promise.resolve(); }
    if (!row.topic || !region("board")) return Promise.resolve();
    cancelBoardJump();
    effectJumpEpoch++;
    var keep = !!(o && o.keep), same = sessionCurrent(), virtual = window.WsBoardVirtual;
    var nav = paletteNav = { cancelled: false, controller: typeof AbortController === "function" ? new AbortController() : null, release: null };
    nav.release = virtual && virtual.holdTarget ? virtual.holdTarget(row.topic) : null;
    function current() { return paletteNav === nav && !nav.cancelled && same(); }
    function missing(key) { if (current()) toast(wsT(key)); }
    function focus(target) {
      if (keep) return;
      target.setAttribute("tabindex", "-1");
      target.focus({ preventScroll: true });
    }
    // Pending board updates apply first, so the jump reads the newest board.
    function applied() {
      return new Promise(function (resolve) {
        function cancel() {
          // A newer palette pick may already own the active lease.
          if (paletteNav === nav) paletteCancel();
          else resolve();
        }
        nav.wait = resolve;
        (function step() {
          var gate = window.wbPill && window.wbPill.beforeNavigate;
          if (current() && gate) {
            if (!gate(step, { topic: row.topic, cancel: cancel, keep: nav.gated, reconcileOrder: row.kind === "board-topic" })) return;
            nav.gated = true;
          }
          nav.wait = null;
          resolve();
        })();
      });
    }
    function shown() {
      if (!current()) return;
      if (doc.body.classList.contains("tk-paged") && tkApi) tkApi.leavePage();
      if (live && !tabShown("board")) setTab("board");
      var overview = window.WsOverview;
      if (!overview || !overview.holding()) return;
      return new Promise(function (resolve) { overview.exit(null, resolve, { keep: keep }); }).then(applied);
    }
    function mount() { return current() ? boardStubTarget(row.topic, nav) : null; }
    // A filter hiding the topic resets, which may render its section again.
    function reveal(owner) {
      var cards = window.WsCards;
      if (!owner || !current() || !cards) return owner;
      if (!owner.hasAttribute("data-state-filtered")) { cards.unfoldTopic(owner); return owner; }
      return new Promise(function (resolve) { cards.revealTopic(owner, resolve); }).then(mount);
    }
    return applied().then(shown).then(function () {
      return current() ? loadClosedTopic(row.topic, nav) : false;
    }).then(function (present) { return present ? mount() : null; }).then(reveal).then(function (owner) {
      if (!current()) return;
      if (!owner) { missing("js.whiteboard.jump.missing"); return; }
      if (row.kind === "board-topic" || (row.kind === "board-body" && !row.panel)) { paletteLand(owner, row, focus, nav.gated); return; }
      var seek = row.kind === "board-body" ? { kind: "board-panel", topic: row.topic, panel: row.panel } : row;
      // History owns disclosure, flash and viewport landing. In particular,
      // scrollIntoView would scroll its clipped box and break bottom anchoring.
      return window.wbHistory.seekPalette(owner, seek, {
        keep: nav.gated,
        resolveAnchor: row.draft && !row.entry && !row.settled ? paletteDraftAnchor : null,
        current: current, origin: o && o.origin === "click" ? "click" : "keyboard", signal: nav.controller ? nav.controller.signal : undefined
      }).then(function (node) {
        if (!current()) return;
        if (node) focus(node); else missing("js.whiteboard.jump.itemmissing");
      });
    }).catch(function (e) {
      console.warn("Palette jump failed", e);
      missing("js.whiteboard.jump.itemmissing");
    }).then(function () { paletteEnd(nav); });
  }
  // paletteLand lands on a mounted topic, or on its body.
  function paletteLand(topic, row, focus, gated) {
    var target = row.kind === "board-body" && topic.querySelector(":scope > .tdoc") || topic;
    for (var p = target; p && p !== topic.parentElement; p = p.parentElement) if (p.tagName === "DETAILS") p.open = true;
    focus(target);
    window.wbHistory.navigate(target, { behavior: "instant", keep: gated, alignBottom: row.kind === "board-topic" });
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

  window.WsBoardPaletteBridge = { rows: paletteRows, pick: palettePick, cancelNavigation: paletteCancel };

  function tkMount() {
    var header = doc.querySelector(".dwrap > .top"), slot = framed ? null : $("qsslot"), wrap = doc.querySelector(".dwrap");
    if (!header || !wrap) return;
    header.classList.add("tk-room");
    if (tkSupport) tkAdapter.ext = supExt();
    // Match the gallery's local host gate. Elsewhere the existing drawer
    // remains independent because the core rejects even drawer launches.
    var docking = window.WsCards?.focusOrCreateGlobal && window.WsCards.gallery() &&
      root.hasAttribute("data-sysopen") && root.getAttribute("data-mode") !== "history";
    tkApi = window.WsTracker.mount(tkAdapter, { header: header, qsSlot: slot,
      docking: docking ? window.WsCards : null,
      pageParent: wrap.querySelector(":scope > .dbody") || wrap, storagePrefix: "ws.tracker.", onRender: function (unreads) {
      syncSpinnerPhases(doc.getElementById("tkhandles"));
      tlTracker(unreads);
    },
      drawerHeight: drMax, drawerBoundary: $("composer") });
    window.WsExtChatHost = { openRegister: tkApi.openRegister, closeStore: tkApi.closeStore, height: drMax };
  }
  function tkSearch() {
    sessionAuxiliaryReady("tracker", tkReload, true);
    if (!tkApi && !tkBusy) tkReload();
    shCommandRoute({ key: "cmd-k", mode: "open" });
  }
  function trackerStart() {
    window.wsCapsuleTopics = capsuleTopics;
    if (!window.WsTracker || !window.fetch) return;
    // A frame the shell opens later revalidates this frame's answers (tkLent).
    window.wsTrackerAnswer = function (id) { return tkAnswers[id] || null; };
    if (sessionAuxiliaryReady("tracker", tkReload, false)) tkReload();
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
    if (!sessionAuxiliaryReady("tracker", tkReload, false)) return;
    if (tkBusy) { tkNudgedRev = rev; return; }
    if (rev === tkLastRev) return;
    tkLastRev = rev;
    tkReload();
  }
  function trackerLost() { tkLastRev = null; }

