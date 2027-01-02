  // --- session swap ----------------------------------------------------------
  // showRegions applies a lone held update immediately. Admit a burst to
  // the live stream queue before the first frame so newer arrivals can
  // supersede it. Other visibility listeners may call again in this turn:
  // an empty reveal must never flush the remaining frames.
  function showRegions() {
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) return;
    if (pageHidden()) { holdPendingRegions(); return; }
    var p = hiddenRegions;
    hiddenRegions = {};
    var keys = Object.keys(p);
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("stream", "showRegions") : null;
    try {
      keys.forEach(function (name) {
        var ev = { name: name, hash: p[name].hash, html: p[name].html };
        if (name === "board" && p[name].forced) ev.forced = true;
        queueRegionApply(ev, keys.length === 1);
      });
      tlCount();
      tlShown();
    } finally {
      if (jTok) WsJank.end(jTok, { count: keys.length });
    }
  }
  doc.addEventListener("visibilitychange", showRegions);
  // holdsDraft reports unsent work a reload would drop: composer text,
  // answers picked on the board, an attached image, a topic close request,
  // a staged topic action,
  // or a dirty file preview editor.
  function holdsDraft() { return !!((ctext && ctext.value) || cmdSel || boardAnswers() || imgs.length || (typeof textFiles !== "undefined" && textFiles.length) || (typeof binFiles !== "undefined" && binFiles.length) || topicNotes().length || closeRequests.length || stagedActions.length || (window.WsBoardNotes && window.WsBoardNotes.entries().some(function (entry) { return entry.text.trim(); })) || (window.BoardPopupComposer && window.BoardPopupComposer.shared().isOpen()) || outboxUnsent() || (window.WsPreview && window.WsPreview.hasDirty && window.WsPreview.hasDirty())); }
  // The shell asks its frames before an assets reload, which reloads them
  // too (shDrafts).
  if (framed) window.wsHoldsDraft = holdsDraft;
  function modeChanged(next) {
    // The other mode has other regions, and a reload renders them; text typed
    // in the composer or answers picked on the board are never dropped for it.
    if (holdsDraft()) {
      banner(wsT(next === "live" ? "js.banner.appeared" : "js.banner.wentaway"));
      return;
    }
    location.reload();
  }

  // The shell shows every session in one frame: a framed session page asked
  // to show another (shell message swap, dashboard-shell-bridge.js) swaps
  // it in place rather than the shell loading a second frame. It saves the
  // session it shows (draft, view), ends it (resetSession), and reads the
  // next one's fragment (fragment_route.go), the page as ?frame=1 would
  // draw it, as JSON. A fragment of this page's kind is written in: the
  // regions, the per-session <html> attributes, the title and the slots,
  // then the page boots it (bindSession, bootSession, the boot hooks) and
  // opens its stream. A failed read or kind mismatch loads the next page
  // in this frame. Superseded reads cannot apply or navigate.
  var SWAP_ROOT = ["data-rid", "data-board-incarnation", "data-can-edit-settings", "data-handed", "data-project"];
  var swapGen = 0, swapping = false, swapReset = false;
  // swapCapable tells whether this page can swap: a framed live or history
  // session page whose kind the server stamped.
  function swapCapable() {
    return !!(framed && !(typeof compact !== "undefined" && compact) && !worktree && (mode === "live" || mode === "history") && root.getAttribute("data-kind") && window.fetch && window.history && history.replaceState);
  }
  var SWAP_GATE_MS = 2500;
  // Keep the sync capability for older shells and the ready bridge.
  if (swapCapable()) {
    window.wsCanSwapSession = function () { return !holdsDraft(); };
    window.wsPrepareSessionSwap = function () {
      var timer;
      var flush = Promise.resolve().then(function () {
        return window.wsPrepareSessionLeave({ status: true });
      }).then(function (status) {
        if (!status || status.saved !== true || status.needsDecision || draftUnsaved || outboxUnsent()) return false;
        if (window.WsPreview && window.WsPreview.hasDirty && window.WsPreview.hasDirty()) return false;
        if (window.BoardPopupComposer && window.BoardPopupComposer.shared().isOpen()) return false;
        var answers = status.answers || {};
        return !(window.WsBoardNotes && window.WsBoardNotes.entries().some(function (entry) {
          if (!entry.text.trim()) return false;
          var key = entry.key.indexOf("item:") === 0 ? entry.key.slice(5) : entry.key.indexOf("topic:") === 0 ? "t:" + entry.key.slice(6) : entry.key;
          return !answers[key] || answers[key].note !== entry.text;
        }));
      });
      return Promise.race([flush, new Promise(function (resolve) { timer = setTimeout(function () { resolve(false); }, SWAP_GATE_MS); })])
        .catch(function () { return false; }).then(function (ok) { clearTimeout(timer); return ok === true; });
    };
  }
  function prepareCancelLeave() {
    var gen = swapGen;
    return waitForCancelLeave(function () {
      if (!swapReset && typeof saveDraft === "function") return saveDraft();
    }).then(function () {
      // A superseded leave must not reveal the next swap's retained shell.
      if (gen === swapGen && window.WsCards) window.WsCards.releaseSessionHold();
    });
  }
  if (framed) window.wsPrepareCancelLeave = function (target) {
    var active = swapSession.active;
    // The failure post may still be queued while the frame drains drafts
    // or even after location.replace. Leave that navigation with the frame.
    if (active && active.frameFallback && active.rid === target) return Promise.resolve(false);
    ++swapGen;
    swapSession.relayPaused = true;
    if (swapSession.cancelImages) swapSession.cancelImages();
    swapSession.active = { shellFallback: target };
    if (active && active.controller) active.controller.abort();
    return prepareCancelLeave();
  };
  // swapSession runs the shell's swap message m; resync drops the frame's
  // sent header and layout so the next post tells the shell afresh.
  function swapSession(m, resync) {
    if (!m.rid && !swapping) return;
    var previous = swapSession.active;
    // A queued swap message can arrive after the shell took over its load.
    if (previous && previous.shellFallback && (!m.rid || previous.shellFallback === m.rid)) return;
    var gen = ++swapGen;
    // Draft writes still own the outgoing rid and epoch until resetSession.
    swapSession.relayPaused = true;
    if (swapSession.cancelImages) swapSession.cancelImages();
    var attempt = swapSession.active = { rid: m.rid };
    if (previous && previous.controller) previous.controller.abort();
    var fetchTok = null;
    if (typeof WsJank !== "undefined" && WsJank) WsJank.crumb("session-swap", "start");
    function leave(navigate) {
      return prepareCancelLeave().then(function () {
        if (gen !== swapGen) return;
        swapping = false;
        navigate();
      });
    }
    if (!m.rid) {
      // An empty rid cancels: a page already reset loads its own address.
      if (swapping || swapReset) {
        if (typeof agClearLoading === "function") agClearLoading();
        return leave(function () { location.reload(); });
      }
      return;
    }
    var src = window.WsShell.src({ path: m.path, hash: m.hash }, m.anchor);
    function fail(error) {
      if (fetchTok) { WsJank.end(fetchTok, { event: "failed" }); fetchTok = null; }
      if (gen !== swapGen) return;
      attempt.frameFallback = true;
      if (attempt.controller) { attempt.controller.abort(); attempt.controller = null; }
      if (typeof agClearLoading === "function") agClearLoading();
      shPost("swapped", { ok: false, rid: m.rid, reason: error && error.message ? String(error.message).slice(0, 200) : "swap gate refused" });
      return leave(function () { location.replace(src); });
    }
    if (!swapCapable() || m.rid === rid && !swapping) { fail(); return; }
    swapping = true;
    shStaged = true;
    if (typeof cancelRestoreBooted !== "undefined") cancelRestoreBooted = false;
    var saved = null, live = null;
    try { if (typeof saveDraft === "function") saved = saveDraft(); } catch (e) { return fail(); }
    try { if (window.wsSaveSessionView) window.wsSaveSessionView(); } catch (e) { /* storage denied */ }
    // The draft's write reads rid when it runs: the old session ends once it
    // has (or after a bound, so a stuck store never holds the swap).
    var url = "/s/" + encodeURIComponent(m.rid) + "/fragment?frame=1" + (m.anchor ? "&anchor=" + encodeURIComponent(m.anchor) : "") + "&kind=" + encodeURIComponent(root.getAttribute("data-kind") || "");
    var saveTimer;
    new Promise(function (resolve, reject) {
      saveTimer = setTimeout(function () { reject(new Error("draft save timeout")); }, 1500);
      Promise.resolve(saved).then(function (ok) {
        clearTimeout(saveTimer);
        if (ok === false) reject(new Error("draft save failed")); else resolve();
      }, function (error) { clearTimeout(saveTimer); reject(error); });
    }).then(function fetchSwapFragment() {
      if (gen !== swapGen) return null;
      swapReset = true;
      swapStep("resetSession", resetSession);
      live = sessionCurrent();
      var ctl = attempt.controller = typeof sessionAbort === "function" ? sessionAbort() : null;
      fetchTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("session-swap", "fetch", true) : null;
      return fetch(url, ctl ? { credentials: "same-origin", cache: "no-store", signal: ctl.signal } : { credentials: "same-origin", cache: "no-store" });
    }).then(function readSwapFragment(r) {
      if (!r || gen !== swapGen || !live || !live()) return null;
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function applySessionFragment(a) {
      attempt.controller = null;
      if (fetchTok) { WsJank.end(fetchTok); fetchTok = null; }
      if (gen !== swapGen) return;
      if (!live || !live()) {
        if (window.WsCards) window.WsCards.releaseSessionHold();
        swapping = false;
        if (typeof agClearLoading === "function") agClearLoading();
        return;
      }
      if (!a || a.v !== 1 || a.kind !== root.getAttribute("data-kind") || !a.boot || a.boot.rid !== m.rid) throw new Error("fragment");
      history.replaceState(history.state, "", src);
      var applyTok = swapStepBegin("applySessionFragment");
      var applied;
      try { applied = applySwap(a, resync, function () { return gen === swapGen && live(); }); }
      finally { if (applyTok) WsJank.end(applyTok, { generation: gen }); }
      return Promise.resolve(applied).then(function (completed) {
        if (completed === false || gen !== swapGen || !live()) return;
        swapReset = false;
        swapping = false;
        swapSession.relayPaused = false;
        shPost("swapped", { ok: true, rid: m.rid });
        // Let boot geometry settle before revealing/mounting topic frames.
        sessionAfterPaint(function postSwapShown() {
          if (gen === swapGen && live()) swapShown();
        });
      });
    }).catch(fail);
  }
  // applySwap writes fragment a over the page and boots it.
  function applySwap(a, beforeFlush, current) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("session-swap", "applySwapContent", true) : null;
    try { return applySwapContent(a, beforeFlush, current); } finally { if (jTok) WsJank.end(jTok); }
  }
  // WsJank spans use performance.now() differences and write only to its
  // in-memory breadcrumb ring: measuring a step never probes the DOM.
  function swapStepBegin(op) {
    return typeof WsJank !== "undefined" && WsJank ? WsJank.begin("swap", op, true) : null;
  }
  function swapStep(op, fn) {
    var tok = swapStepBegin(op);
    try { return fn(); } finally { if (tok) WsJank.end(tok); }
  }
  function applySwapContent(a, beforeFlush, current) {
    var gen = swapGen, live = sessionCurrent();
    current = current || function () { return gen === swapGen && live(); };
    var boot = a.boot, attrs = boot.root || {}, boardSeedInput;
    swapStep("fragmentWrites", function () {
      SWAP_ROOT.forEach(function (k) {
        if (Object.prototype.hasOwnProperty.call(attrs, k)) {
          if (root.getAttribute(k) !== String(attrs[k])) root.setAttribute(k, attrs[k]);
        } else if (root.hasAttribute(k)) root.removeAttribute(k);
      });
      if (typeof boot.title === "string" && doc.title !== boot.title) doc.title = boot.title;
      Object.keys(a.regions || {}).forEach(function (name) {
        var el = region(name), r = a.regions[name];
        if (!el || !r || typeof r.html !== "string") return;
        if (name === "board") {
          var parsed = frag(r.html);
          boardSeedInput = boardInputFull(parsed);
          // Canonical nodes never become live nodes: boot may format or move them.
          el.replaceChildren(parsed.cloneNode(true));
        } else el.innerHTML = r.html;
        if (el.getAttribute("data-h") !== r.h) el.setAttribute("data-h", r.h);
      });
      Object.keys(a.slots || {}).forEach(function (id) { swapSlot($(id), a.slots[id]); });
      bindSession(boot, boardSeedInput);
      streamInputSeedFragment(a.regions);
    });
    // Keep layout-phase rAFs from firing mid-swap between yielded boot slices;
    // postBoot flushes all queued reads/writes together in one wsLayoutFlush(true).
    var resumeLayoutFrame = wsLayoutInstance.holdFrames();
    var deferredSteps = [];
    swapBoot = true;
    try { swapStep("bootSession", function () { bootSession({ deferred: deferredSteps }); }); }
    catch (e) { resumeLayoutFrame(); throw e; }
    finally { swapBoot = false; }
    // A task boundary releases the fragment writes before secondary boot work.
    // Keep each slice's boot mode local: reset or another swap may run between slices.
    var hooks = sessionBootHooks.slice(), at = 0, slice = 0, stepAt = 0, stepSlice = 0;
    function now() { return typeof performance !== "undefined" && performance.now ? performance.now() : Date.now(); }
    function yieldTask(fn) {
      return new Promise(function (resolve, reject) {
        function run() {
          try { resolve(fn()); } catch (e) { resumeLayoutFrame(); reject(e); }
        }
        if (window.MessageChannel) {
          var channel = new window.MessageChannel();
          channel.port1.onmessage = function () { channel.port1.close(); channel.port2.close(); run(); };
          channel.port2.postMessage(null);
        } else setTimeout(run, 0);
      });
    }
    function bootStepsSlice() {
      var tok = swapStepBegin("boot-steps"), start = now(), count = 0;
      try {
        while (stepAt < deferredSteps.length && (count === 0 || now() - start < 6)) {
          if (!current()) return false;
          var item = deferredSteps[stepAt++];
          swapBoot = true;
          try { swapStep(item.op, item.fn); count++; }
          finally { swapBoot = false; }
        }
        if (!current()) return false;
      } finally {
        var cancelled = !current();
        if (cancelled) resumeLayoutFrame();
        if (tok) WsJank.end(tok, { count: count, slice: stepSlice++, remaining: deferredSteps.length - stepAt, generation: gen, cancelled: cancelled, reason: "session-boot", deferred: true });
        if (cancelled) {
          var hookCancel = swapStepBegin("boot-hooks");
          if (hookCancel) WsJank.end(hookCancel, { count: 0, slice: slice++, remaining: hooks.length - at, generation: gen, cancelled: true, reason: "session-boot", deferred: true });
        }
      }
      return stepAt < deferredSteps.length ? yieldTask(bootStepsSlice) : yieldTask(bootSlice);
    }
    function bootSlice() {
      var tok = swapStepBegin("boot-hooks"), start = now(), count = 0;
      try {
        while (at < hooks.length && (count === 0 || now() - start < 6)) {
          if (!current()) return false;
          var hookIndex = at++, hook = hooks[hookIndex], hookTok = swapStepBegin("boot-hook");
          swapBoot = true;
          try { sessionRun([hook]); count++; }
          finally {
            swapBoot = false;
            if (hookTok) WsJank.end(hookTok, { site: hook.name || "sessionBootHooks[" + hookIndex + "]", slice: hookIndex, generation: gen, cancelled: !current() });
          }
        }
        if (!current()) return false;
      } finally {
        var cancelled = !current();
        if (cancelled) resumeLayoutFrame();
        if (tok) WsJank.end(tok, { count: count, slice: slice++, remaining: hooks.length - at, generation: gen, cancelled: cancelled, reason: "session-boot", deferred: true });
      }
      return at < hooks.length ? yieldTask(bootSlice) : yieldTask(postBoot);
    }
    function postBoot() {
      var tok = swapStepBegin("post-swap");
      try {
        if (!current()) { resumeLayoutFrame(); return false; }
        if (window.wbHistory && window.wbHistory.sweep) window.wbHistory.sweep();
        if (!current()) { resumeLayoutFrame(); return false; }
        if (beforeFlush) beforeFlush();
        if (!current()) { resumeLayoutFrame(); return false; }
        // Layout runs in its own task, after all boot mutations and resync.
        return yieldTask(function () {
          var layoutTok = swapStepBegin("wsLayoutFlush");
          try {
            if (!current()) { resumeLayoutFrame(); return false; }
            swapStep("postSwap", function () { wsLayoutFlush(true); });
            if (!current()) return false;
            connect();
            return true;
          } finally { resumeLayoutFrame(); if (layoutTok) WsJank.end(layoutTok, { generation: gen, cancelled: !current() }); }
        });
      } finally { if (!current()) resumeLayoutFrame(); if (tok) WsJank.end(tok, { generation: gen, cancelled: !current() }); }
    }
    return yieldTask(deferredSteps.length ? bootStepsSlice : bootSlice);
  }
  // swapSlot syncs a slot element in place to html, its markup as served:
  // the element (which scripts hold) stays, its attributes and children
  // become the served ones.
  function swapSlot(el, html) {
    if (!el || typeof html !== "string") return;
    var t = doc.createElement("template");
    t.innerHTML = html;
    var n = t.content.firstElementChild;
    if (!n || n.id !== el.id) return;
    Array.prototype.slice.call(el.attributes).forEach(function (at) { if (!n.hasAttribute(at.name)) el.removeAttribute(at.name); });
    Array.prototype.forEach.call(n.attributes, function (at) { if (el.getAttribute(at.name) !== at.value) el.setAttribute(at.name, at.value); });
    el.innerHTML = n.innerHTML;
  }
  // swapShown does what a shown frame does on its shell's shown message
  // (shFrameInit), for the session the swap brought in.
  function swapShown() {
    shUnstage();
    if (pageHidden()) return;
    showRegions();
    pauseDocFrames(false);
    mountFramesPaced(doc);
    if (typeof boardRevealSchedule === "function") boardRevealSchedule();
    tickTimes();
  }

  // A framed page's agents region is served as its lazy stub (frame_window.go
  // lazyTree): the island, the subagent badge and the companion read its
  // .ag-source at once, and the agents list comes in on the popover's first
  // open or when the shown page is idle (treeMaterialize, from the canonical
  // region). A stream update of the tree meanwhile is not drawn
  // (treeLazyDrop, called by dashboard-board.js swap): it marks treeStale
  // and is kept (treeHeld), the newest canonical tree, which materializes
  // with no read. Only a page with none yet (each connection's first frame
  // carries a full tree, sse.go) reads it (fragment_route.go ?regions=tree),
  // again if one arrives meanwhile. The stream's row baseline never reads
  // the DOM, so nothing is lost. Once the tree is due (treeDue: an open or
  // the idle pass asked for it) an update held meanwhile materializes on
  // the next frame, and a failed read is tried again, backing off
  // (treeRetry, 1 s doubling to 30 s): the stub never outlasts the read
  // that should have replaced it.
  var treeStale = false, treeFilling = false, treeFetch = null, treeHeld = null;
  var treeDue = false, treeQueued = false, treeRetry = 0, treeRetryTimer = 0;
  function treeLazy() { var t = region("tree"); return t && t.querySelector("[data-lazy-tree]") ? t : null; }
  function treeLazyDrop(el, hash, html) {
    if (treeFilling || !el.querySelector("[data-lazy-tree]")) return false;
    treeStale = true;
    treeHeld = { hash: hash, html: html };
    if (treeDue && !treeQueued) { treeQueued = true; sessionRaf(function () { treeQueued = false; treeMaterialize(); }, "treeMaterialize"); }
    return true;
  }
  // treeFill writes the canonical tree over the stub, whose canonical hash
  // is cleared so the swap writes.
  function treeFill(hash, html) {
    var t = treeLazy();
    if (!t) return;
    treeHeld = null;
    treeFilling = true;
    try { t.setAttribute("data-h", ""); swap("tree", hash, html); } finally { treeFilling = false; }
  }
  function treeMaterialize() {
    treeDue = true;
    if (treeHeld && treeLazy()) { treeFill(treeHeld.hash, treeHeld.html); return null; }
    if (treeFetch || !treeLazy() || !rid || !window.fetch) return treeFetch;
    var live = sessionCurrent(), tries = 0;
    function read() {
      treeStale = false;
      return fetch("/s/" + encodeURIComponent(rid) + "/fragment?frame=1&regions=tree", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
        if (!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      }).then(function (a) {
        if (!live() || !treeLazy()) return;
        if (treeHeld) { treeFill(treeHeld.hash, treeHeld.html); return; }
        if (treeStale && ++tries < 3) return read();
        var r = a && a.v === 1 && a.regions && a.regions.tree;
        if (r && typeof r.html === "string") treeFill(r.h, r.html);
      });
    }
    treeFetch = read().then(function () { if (live()) treeRetry = 0; }, function () {
      // An open reads again at once; otherwise the retry does, backing off.
      if (!live() || treeRetryTimer) return;
      treeRetry = Math.min(treeRetry ? treeRetry * 2 : 1000, 30000);
      treeRetryTimer = sessionTimeout(function () { treeRetryTimer = 0; treeMaterialize(); }, treeRetry);
    }).then(function () { if (live()) treeFetch = null; });
    return treeFetch;
  }
  // treeIdle materializes about 2 s after the page shows, when it is idle.
  function treeIdle() {
    if (!treeLazy()) return;
    sessionTimeout(function () {
      if (pageHidden()) { treeIdle(); return; }
      var live = sessionCurrent(), run = function () { if (live()) treeMaterialize(); };
      if (window.requestIdleCallback) requestIdleCallback(run, { timeout: 2000 }); else run();
    }, 2000);
  }
  onSessionReset(function () {
    treeStale = treeFilling = treeDue = treeQueued = false; treeFetch = treeHeld = null;
    treeRetry = treeRetryTimer = 0;
  });
  onSessionBoot(treeIdle);
  treeIdle();
