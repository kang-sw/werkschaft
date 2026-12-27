  // --- chat block actions (msgacts, dashboard.tmpl) ---------------------------
  // Copy fetches the block's stored text from the entry text route
  // (entry_text_route.go) and copies it quietly: the button confirms
  // (data-done, with its pill pinned) for 1.6 s, so no toast doubles it. A
  // batch's bubbles share one entry key; the route answers one text per
  // bubble, in order, and the bubble's index picks its own. Where the async
  // Clipboard API takes a pending item, the write starts inside the click,
  // so a browser that ties clipboard writes to the gesture still allows it
  // after the fetch; elsewhere the fetched text goes through copyText. A
  // disabled action (rewind, edit) only shows its tooltip.
  var ACT_CONFIRM_MS = 1600;
  function entryText(msg) {
    // A folded reply lives under the turn's entry, but Copy uses the reply key.
    var clone = msg.closest("[data-wb-clone-entry]");
    var holder = clone || msg.closest("[data-entry]");
    var key = holder && holder.getAttribute(clone ? "data-wb-clone-entry" : "data-entry");
    if (!key || !window.fetch) return Promise.reject(new Error("no entry"));
    var index = 0;
    if (holder !== msg) {
      var selector = holder.matches(".reply-batch") ? ".msg.fromlead" : ".msg.user";
      var bubbles = Array.prototype.filter.call(holder.children, function (child) { return child.matches(selector); });
      index = bubbles.indexOf(msg);
    }
    return fetch("/s/" + rid + "/entry?key=" + encodeURIComponent(key), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (ans) {
      var text = ans && ans.blocks && ans.blocks[index];
      if (typeof text !== "string") throw new Error("no text");
      return text;
    });
  }
  function copyEntry(msg) {
    var text = entryText(msg);
    function viaCopyText() { return text.then(function (s) { return copyText(s, true); }); }
    if (window.ClipboardItem && window.isSecureContext && navigator.clipboard && navigator.clipboard.write) {
      var item = null;
      try { item = new ClipboardItem({ "text/plain": text.then(function (s) { return new Blob([s], { type: "text/plain" }); }) }); } catch (e) { item = null; }
      if (item) return navigator.clipboard.write([item]).then(function () { return true; }, viaCopyText);
    }
    return viaCopyText();
  }
  // actConfirm shows b's tooltip (a disabled action), or its done state with
  // its pill pinned (a copy), for ACT_CONFIRM_MS.
  function actConfirm(b, done) {
    var bar = b.parentNode;
    clearTimeout(b.wsActTimer);
    b.setAttribute(done ? "data-done" : "data-tipshow", "");
    if (done) bar.setAttribute("data-pinned", "");
    b.wsActTimer = setTimeout(function () {
      b.removeAttribute("data-done");
      b.removeAttribute("data-tipshow");
      bar.removeAttribute("data-pinned");
    }, ACT_CONFIRM_MS);
  }
  function msgActClick(e) {
    var t = e.target, box = entriesBox();
    var b = t && t.closest ? t.closest(".d-act") : null;
    if (!b || !box || !box.contains(b)) return;
    e.preventDefault();
    if (b.getAttribute("aria-disabled") === "true") { actConfirm(b, false); return; }
    if (b.getAttribute("data-act") !== "copy" || b.wsActBusy) return;
    b.wsActBusy = true;
    copyEntry(b.closest(".msg")).then(function (ok) {
      b.wsActBusy = false;
      if (!ok) throw new Error("copy refused");
      actConfirm(b, true);
    }).catch(function () {
      b.wsActBusy = false;
      toast(wsT("js.entry.copyfail"));
    });
  }
  doc.addEventListener("click", msgActClick);

  // --- older history: loaded a page at a time when scrolled to the top -------
  // The region draws the newest entries; older ones come from the history
  // route and are prepended with the scroll position kept. histBefore is the
  // next page's cursor ("" asks for the newest page, so a page that drew no
  // entries can still start loading); null takes it from the box's oldest
  // entry. histReset forgets the cursor and the end once the box's oldest
  // entry changed under it (evicted, or the box started over), and its epoch
  // drops a page still in flight, which would no longer join what the box
  // holds.
  var histBefore = null, histEnd = false, histBusy = false, histEpoch = 0, histPromise = null;
  function histReset() {
    var s = liveCallStore(); s.map = Object.create(null); s.order = [];
    histBefore = null; histEnd = false; histBusy = false; histPromise = null; histEpoch++; emitAuditEvent("ws-history-reset", {});
  }
  function fetchHistoryPage(opts) {
    opts = opts || {};
    var residencyLoad = typeof opts.residencyCursor === "string";
    if ((!residencyLoad && histEnd) || !window.fetch || !convo || (!opts.force && !visible(convo))) return Promise.resolve({ end: !!histEnd, skipped: true });
    if (histBusy) return histPromise || Promise.resolve({ end: !!histEnd, skipped: true });
    var box = entriesBox();
    if (!box) return Promise.resolve({ end: true, skipped: true });
    var prevOldest = firstEntryEl(box), prevOldestAt = prevOldest ? prevOldest.getAttribute("data-at") || "" : "";
    if (!residencyLoad && histBefore === null) {
      histBefore = prevOldest ? prevOldest.getAttribute("data-entry") || "" : "";
    }
    histBusy = true;
    var epoch = histEpoch;
    var url = "/s/" + rid + "/history?n=50" + ((residencyLoad ? opts.residencyCursor : histBefore) ? "&before=" + encodeURIComponent(residencyLoad ? opts.residencyCursor : histBefore) : "");
    var p = fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (res) {
      if (epoch !== histEpoch) return { aborted: true, end: !!histEnd };
      histBusy = false;
      histPromise = null;
      // Keep what the user was reading in place: the prepended height goes
      // above the reading anchor, which the controller moves back under it.
      var mergeTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("history", "conv-history:merge", true) : null;
      var tok = ConvoScroll.captureAnchor(residencyLoad ? null : box), added;
      try {
        added = mergeEntries(box, frag(res.html || ""));
        if (added.length && tok.olderKey) convoOlderAnchorKey = tok.olderKey;
        added.forEach(sweepOutImgs);
        ConvoScroll.restoreAnchor(tok, true);
      } finally { if (mergeTok) WsJank.end(mergeTok, { count: added ? added.length : 0, generation: epoch }); }
      // Capture the reader's current anchor at each pass, not the pre-fetch
      // anchor: the user may have scrolled while these tasks waited.
      var current = sessionCurrent();
      function enhance(op, fn) {
        setTimeout(function () {
          var stale = epoch !== histEpoch || !current() || box.isConnected === false;
          var stageTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("history", op, true) : null;
          try {
            if (stale) return;
            var anchor = ConvoScroll.captureAnchor();
            try { fn(added.filter(function (node) { return node.isConnected !== false; })); }
            finally { ConvoScroll.restoreAnchor(anchor, true); }
          } finally { if (stageTok) WsJank.end(stageTok, { count: added.length, generation: epoch, deferred: true, cancelled: stale }); }
        }, 0);
      }
      enhance("conv-history:mermaid", mermaid);
      enhance("conv-history:math", math);
      if (!residencyLoad) {
        if (res.before) histBefore = res.before;
        if (res.end || !res.before) histEnd = true;
      }
      var nextOldest = firstEntryEl(box), nextOldestAt = nextOldest ? nextOldest.getAttribute("data-at") || "" : "";
      emitAuditEvent("ws-history-page", { prevOldestAt: prevOldestAt, oldestAt: nextOldestAt, end: !!histEnd, empty: !nextOldest });
      // Next frame's read phase: a read now would force the merge's layout.
      if (!opts.skipNearTop) wsReadPhase(nearTop);
      return { added: added, end: !!histEnd };
    }, function () {
      // A failed fetch (daemon replaced, network) is retried on the next
      // scroll to the top, after a pause.
      if (epoch === histEpoch) {
        histPromise = null;
        setTimeout(function () { if (epoch === histEpoch) histBusy = false; }, 3000);
      }
      return { error: true, end: !!histEnd };
    });
    histPromise = p;
    return p;
  }
  function loadHistory() { fetchHistoryPage(); }
  // nearTop loads older entries when the conversation is scrolled to (or
  // too short to scroll away from) its top.
  // Keyed phases: a burst of scroll events coalesces into one check.
  var NEAR_TOP = { owner: "conversation-nav", key: "near-top" };
  function nearTop() {
    queueConvoResidency();
    wsReadPhase(function () {
      var allowed = !window.wsResidencyLedger || window.wsResidencyLedger.canAutoExpand("conversation");
      if (allowed && convo && visible(convo) && ConvoScroll.plannedTop() < 160) wsWritePhase(function () { fetchHistoryPage({ force: true }); }, NEAR_TOP);
    }, NEAR_TOP);
  }
  if (convo) convo.addEventListener("scroll", nearTop);

  // --- #entry=<key> jump: paginate up to 5 pages, highlight, or show notice --
  var ENTRY_JUMP_MAX_PAGES = 5, ENTRY_FLASH_MS = 1800, ENTRY_NOTICE_MS = 4500;
  // entryJumpDone is the key already scrolled to: the shell replays a cached
  // frame's unchanged #entry= hash on every return, and that is not a request.
  var entryJumpEpoch = 0, entryJumpPending = "", entryJumpDone = "", entryNoticeEl = null, entryNoticeTimer = 0;
  // A session swap (resetSession) starts the history over, as a load does:
  // the old session's cursor and end are forgotten, a page or jump in
  // flight for it is dropped (the epochs), and its notice goes.
  if (typeof onSessionReset === "function") onSessionReset(function () {
    histReset();
    entryJumpEpoch++; entryJumpPending = entryJumpDone = "";
    clearTimeout(entryNoticeTimer); entryNoticeTimer = 0;
    if (entryNoticeEl && entryNoticeEl.parentNode) entryNoticeEl.parentNode.remove();
    entryNoticeEl = null;
  });
  function parseEntryHash(h) {
    var raw = String(h || "");
    if (raw.charAt(0) === "#") raw = raw.slice(1);
    var m = /(?:^|&)entry=([^&]+)/.exec(raw);
    if (!m) return "";
    try { return decodeURIComponent(m[1]).trim(); } catch (_) { return m[1].trim(); }
  }
  function entryJumpNotice(text) {
    if (!convo) return;
    if (!entryNoticeEl || !entryNoticeEl.isConnected) {
      var wrap = doc.createElement("div");
      wrap.className = "conv-entry-notice-wrap";
      var pill = doc.createElement("div");
      pill.className = "conv-entry-notice";
      pill.setAttribute("role", "status");
      pill.setAttribute("aria-live", "polite");
      pill.hidden = true;
      wrap.appendChild(pill);
      convo.insertBefore(wrap, convo.firstChild);
      entryNoticeEl = pill;
    }
    entryNoticeEl.textContent = text;
    entryNoticeEl.hidden = false;
    if (entryNoticeTimer) clearTimeout(entryNoticeTimer);
    entryNoticeTimer = setTimeout(function () {
      entryNoticeTimer = 0;
      if (entryNoticeEl) entryNoticeEl.hidden = true;
    }, ENTRY_NOTICE_MS);
  }
  function entryJumpRevealTarget(box, el, key) {
    var target = el;
    for (var p = target; p && p !== box; p = p.parentNode) {
      if (p.tagName === "DETAILS") p.open = true;
    }
    return target;
  }
  function entryJumpFlash(target) {
    if (!target || !target.classList) return;
    target.classList.remove("conv-entry-flash");
    void target.offsetWidth;
    target.classList.add("conv-entry-flash");
    clearTimeout(target.wsEntryFlashTimer);
    target.wsEntryFlashTimer = setTimeout(function () {
      target.classList.remove("conv-entry-flash");
    }, ENTRY_FLASH_MS);
  }
  // opts.instant: land at once (a deferred or replayed jump is a restore).
  function entryJumpTo(key, opts) {
    if (!key || !convo) return Promise.resolve(false);
    if (typeof shHidden !== "undefined" && shHidden) {
      entryJumpPending = key;
      return Promise.resolve(false);
    }
    entryJumpPending = "";
    if (grid && typeof tabShown === "function" && !tabShown("convo")) {
      if (typeof setTab === "function") setTab("convo");
      if (typeof setCtab === "function") setCtab("convo");
    }
    var epoch = ++entryJumpEpoch;
    var pages = 0;
    function finishFound(box, el) {
      if (epoch !== entryJumpEpoch) return false;
      // Flush any pending async whiteboard-only fold before revealing/flashing
      // so newly paginated replies are already cloned into their turn drawer.
      var target = entryJumpRevealTarget(box, el, key);
      if (ConvoScroll.jump(target, opts && opts.instant ? { instant: true } : undefined) !== false) entryJumpDone = key;
      entryJumpFlash(target);
      return true;
    }
    function step() {
      if (epoch !== entryJumpEpoch) return Promise.resolve(false);
      var box = entriesBox();
      if (!box) return Promise.resolve(false);
      var hit = entryKeys(box)[key];
      // An evicted key jumps to its own exact-height slice of its range spacer.
      if (hit && hit.wsRange) hit = convoIsolate(box, hit, key) || hit;
      if (hit) return Promise.resolve(finishFound(box, hit));
      if (histEnd || pages >= ENTRY_JUMP_MAX_PAGES || !window.fetch) {
        entryJumpNotice(wsT("js.conv.entry.not_found"));
        return Promise.resolve(false);
      }
      var wait = histBusy && histPromise ? histPromise : null;
      if (wait) {
        return wait.then(function () { return step(); });
      }
      pages++;
      return fetchHistoryPage({ force: true, skipNearTop: true }).then(function (res) {
        if (epoch !== entryJumpEpoch) return false;
        if (res && (res.aborted || res.error || res.skipped)) {
          entryJumpNotice(wsT("js.conv.entry.not_found"));
          return false;
        }
        return step();
      });
    }
    return step();
  }
  // opts.replay: the shell re-applying a cached frame's hash on return; an
  // already-scrolled key is skipped, a new one lands instantly.
  function entryJumpFromHash(h, opts) {
    var key = parseEntryHash(h !== undefined ? h : location.hash);
    if (!key) { entryJumpDone = ""; return Promise.resolve(false); }
    if (opts && opts.replay) return key === entryJumpDone ? Promise.resolve(false) : entryJumpTo(key, { instant: true });
    return entryJumpTo(key);
  }
  function entryJumpRunPending() {
    if (!entryJumpPending) return;
    var key = entryJumpPending;
    entryJumpPending = "";
    entryJumpTo(key, { instant: true });
  }
  if (typeof window !== "undefined") {
    window.wsEntryJumpFromHash = entryJumpFromHash;
    window.addEventListener("hashchange", function () { entryJumpFromHash(); });
  }

  // --- chat jump arrow (top-left of #convo) --------------------------------
  // Single arrow that jumps to the user's most recent own message not
  // currently visible in #convo; points up when above, down when below, and
  // hides when the latest own message is already visible (or none exist).
  function userJumpTarget(msgs, viewTop, viewBottom) {
    var latest = null, rect = null;
    for (var i = msgs.length - 1; i >= 0; i--) {
      var r = msgs[i].getBoundingClientRect();
      if (!r || (!r.width && !r.height)) continue;
      latest = msgs[i];
      rect = r;
      break;
    }
    if (!latest) return null;
    if (rect.bottom > viewTop && rect.top < viewBottom) return null;
    return { el: latest, dir: rect.bottom <= viewTop ? "up" : "down" };
  }
  var userJumpBtn = null, userJumpCur = null, userJumpFrame = 0;
  function ensureUserJump() {
    if (!convo) return null;
    if (userJumpBtn && userJumpBtn.isConnected) return userJumpBtn;
    var wrap = doc.createElement("div");
    wrap.className = "d-jump-wrap";
    var btn = doc.createElement("button");
    btn.type = "button";
    btn.className = "d-jump-btn";
    btn.hidden = true;
    btn.innerHTML = '<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg>';
    btn.addEventListener("click", function () {
      if (!userJumpCur || !userJumpCur.el || userJumpCur.el.isConnected === false) return;
      ConvoScroll.jump(userJumpCur.el);
    });
    wrap.appendChild(btn);
    convo.insertBefore(wrap, convo.firstChild);
    userJumpBtn = btn;
    return btn;
  }
  function updateUserJump() {
    userJumpFrame = 0;
    var btn = ensureUserJump();
    if (!btn) return;
    var shown = visible(convo), hit = null;
    if (shown) {
      var cr = convo.getBoundingClientRect();
      hit = userJumpTarget(convo.querySelectorAll(".msg.user"), cr.top, cr.bottom);
    }
    var current = sessionCurrent();
    wsWritePhase(function () {
      if (!current() || btn !== userJumpBtn) return;
      userJumpCur = hit;
      var hide = !hit;
      if (btn.hidden !== hide) btn.hidden = hide;
      if (!hit) return;
      if (btn.getAttribute("data-dir") !== hit.dir) btn.setAttribute("data-dir", hit.dir);
      var tip = hit.dir === "down" ? wsT("js.convo.jump.down") : wsT("js.convo.jump.up");
      if (btn.title !== tip) btn.title = tip;
      if (btn.getAttribute("aria-label") !== tip) btn.setAttribute("aria-label", tip);
    });
  }
  function scheduleUserJump() {
    if (!convo || userJumpFrame) return;
    // Create the button before its first visibility read.
    ensureUserJump();
    userJumpFrame = -1;
    wsReadPhase(updateUserJump);
  }
  function resetUserJump() {
    // The phase reset drops this session's queued read before it can clear
    // the dedup flag. Let the next session schedule its own measurement.
    userJumpFrame = 0;
  }
  onSessionReset(resetUserJump);
  if (convo) {
    convo.addEventListener("scroll", scheduleUserJump, { passive: true });
    window.addEventListener("resize", scheduleUserJump);
    // Layout changes arrive from the observer; a mutation only matters when it
    // adds or removes a user message (streaming text nodes do not), so the
    // rect reads of updateUserJump run once per layout or scroll, not per patch.
    ConvoScroll.watch(scheduleUserJump);
    if (window.MutationObserver) {
      var touchesUser = function (n) { return n.nodeType === 1 && (n.matches(".msg.user") || !!n.querySelector(".msg.user")); };
      new MutationObserver(function (recs) {
        if (recs.some(function (r) {
          var n = r.target;
          if (n && n.closest && n.closest(".d-jump-wrap")) return false;
          return Array.prototype.some.call(r.addedNodes, touchesUser) || Array.prototype.some.call(r.removedNodes, touchesUser);
        })) scheduleUserJump();
      }).observe(convo, { childList: true, subtree: true });
    }
    scheduleUserJump();
  }
