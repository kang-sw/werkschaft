  // --- landing guard -------------------------------------------------------
  // Only the landing viewport is protected, until each initial mount commits
  // a height or explicitly retires. Destination ownership outlives this guard.
  var boardLandingGuard = null, frameMeasureClock = 0;
  function boardLandingScan(card) {
    if (!card) return;
    if (card.hasAttribute("data-wb-virtual") || card.hasAttribute("data-wb-stub")) {
      boardLandingGuard.pending.set(card, "hydrate"); return;
    }
    q(".doc-frame[data-srcdoc]", card).forEach(function (f) {
      if (f.classList.contains("doc-frame-next") || isMockupFrame(f)) return;
      if (f.tagName === "DIV") {
        if (frameShown(f) && !f.wbCapBlocked) boardLandingGuard.pending.set(f, 0);
      } else if (f.tagName === "IFRAME") {
        if (!f.wbMeasureGen) f.wbMeasureGen = ++frameMeasureClock;
        if (f.wbMeasured !== f.wbMeasureGen && f.wbRetired !== f.wbMeasureGen) boardLandingGuard.pending.set(f, f.wbMeasureGen);
      }
    });
  }
  function boardLandingRelease() {
    if (!boardLandingGuard) return;
    boardLandingGuard = null;
    // Defer eviction beyond height commits and unmount placeholder swaps.
    if (frameCap.size > frameCapLimit() || (frameLedger() && frameCap.size)) frameCapSchedule();
  }
  function boardLandingDrain() {
    if (boardLandingGuard && !boardLandingGuard.pending.size) boardLandingRelease();
  }
  function boardLandingBegin(keys, lookup) {
    boardLandingGuard = { keys: new Set(keys), cards: new Map(), pending: new Map() };
    boardLandingGuard.keys.forEach(function (key) {
      var card = lookup(key); boardLandingGuard.cards.set(key, card); boardLandingScan(card);
    });
    boardLandingDrain();
  }
  function boardLandingEnd() { boardLandingRelease(); }
  function boardLandingSync(lookup) {
    if (!boardLandingGuard) return;
    boardLandingGuard.keys.forEach(function (key) {
      var card = lookup(key);
      if (card !== boardLandingGuard.cards.get(key)) {
        boardLandingGuard.cards.set(key, card); boardLandingScan(card);
      }
    });
    boardLandingGuard.pending.forEach(function (gen, el) {
      if (!el.isConnected) boardLandingGuard.pending.delete(el);
      else if (gen === "hydrate" && !el.hasAttribute("data-wb-virtual") && !el.hasAttribute("data-wb-stub")) {
        boardLandingGuard.pending.delete(el); boardLandingScan(el);
      }
    });
    boardLandingDrain();
  }
  function boardLandingHolds(el) {
    return !!(boardLandingGuard && boardLandingGuard.keys.has(anchorId(anchorOwner(el))));
  }
  function boardLandingHoldsKey(key) { return !!(boardLandingGuard && boardLandingGuard.keys.has(key)); }
  function boardLandingMounted(p, f) {
    if (boardLandingGuard && (boardLandingGuard.pending.has(p) || boardLandingHolds(f))) {
      boardLandingGuard.pending.delete(p); boardLandingGuard.pending.set(f, f.wbMeasureGen);
    }
  }
  function boardLandingRetire(el) {
    // Terminal retirement belongs to the mount, even before the first landing.
    // Placeholders can still legitimately enroll when scanned again.
    if (el.tagName === "IFRAME") el.wbRetired = el.wbMeasureGen;
    if (boardLandingGuard) { boardLandingGuard.pending.delete(el); boardLandingDrain(); }
  }
  function boardLandingMeasured(f) {
    f.wbMeasured = f.wbMeasureGen;
    if (boardLandingGuard && boardLandingGuard.pending.get(f) === f.wbMeasureGen) boardLandingRetire(f);
  }
  function boardLandingState() {
    return boardLandingGuard ? { keys: Array.from(boardLandingGuard.keys), pending: boardLandingGuard.pending.size } : null;
  }

  // One soft cap spans board, conversation and gallery document frames.
  // Records never retain an evicted iframe; its ordinary placeholder owns
  // height and the existing card lifecycle owns scroll restoration.
  var frameCap = new Map(), frameCapParked = new Set(), frameCapPaused = new Map(), frameCapClock = 0, frameCapSeq = 0, frameCapTask = 0, frameCapChanges = null, frameCapExhaustionBound = false;
  var frameCapIO = window.IntersectionObserver && new IntersectionObserver(function (entries) {
    entries.forEach(function (r) { frameCapVisible(r.target, r.isIntersecting); });
  });
  function frameLedger() { return window.wsResidencyLedger || null; }
  function frameCapLimit() { var ledger = frameLedger(); return ledger ? ledger.limits().frames : 12; }
  function frameCapKey(f) {
    if (!f) return "";
    if (!f.wbCapKey) {
      var docKey = (f.getAttribute && (f.getAttribute("data-doc-key") || f.getAttribute("data-doc") || f.getAttribute("data-mockup-src"))) || "frame";
      f.wbCapKey = docKey + "#" + (++frameCapSeq);
    }
    return f.wbCapKey;
  }
  function frameCapOwner(f) { return "frame:" + frameCapKey(f); }
  function frameCapSurface(f) { return typeof convoFrame === "function" && convoFrame(f) ? "conversation" : "board"; }
  function frameCapBindExhaustion() {
    var ledger = frameLedger();
    if (!ledger || frameCapExhaustionBound) return;
    frameCapExhaustionBound = true;
    ledger.onExhaustionChange(function () {
      if (ledger.isProtectedExhausted("frames") || !frameCapPaused.size) return;
      Array.from(frameCapPaused.keys()).forEach(function (p) {
        frameCapReleasePaused(p);
        if (p.isConnected && typeof frameShown === "function" && frameShown(p) && typeof frameNear === "function" && frameNear(p)) {
          if (typeof mountFramesPaced === "function") mountFramesPaced(p.parentNode);
        }
      });
    });
  }
  frameCapBindExhaustion();
  function frameCapSchedule() {
    if (!frameCapTask) frameCapTask = requestAnimationFrame(frameCapReclaim);
  }
  function frameCapMount(f) {
    if (!f.isConnected || !f.matches("iframe.doc-frame") || frameCap.has(f)) return;
    frameCapBindExhaustion();
    var rec = { seen: ++frameCapClock, visible: null, surface: frameCapSurface(f) };
    frameCap.set(f, rec);
    frameCapObserve();
    var ledger = frameLedger();
    if (ledger) {
      ledger.setFrameMounted(frameCapKey(f), true);
      frameCapSyncLeases(f, rec);
    }
    // Mockups already have a viewport observer. The topic/conversation bands
    // have expanded margins, so other frames share a zero-margin observer.
    if (frameCapIO && !isMockupFrame(f)) frameCapIO.observe(f);
    else if (isMockupFrame(f) && f.wbMockupVisible !== undefined) frameCapVisible(f, f.wbMockupVisible);
    frameCapSchedule();
  }
  function frameCapUnmount(f, p) {
    frameCap.delete(f);
    if (frameCapIO) frameCapIO.unobserve(f);
    var ledger = frameLedger();
    if (ledger) {
      var key = frameCapKey(f);
      ledger.setFrameMounted(key, false);
      ledger.disposeOwner("frame:" + key);
    }
    if (!f.wbCapEvicting) return;
    p.wbCapBlocked = true;
    frameCapParked.add(p);
    // Watching the replacement allows a real viewport entry inside a topic
    // that stays NEAR. An initial offscreen callback cannot remount it.
    if (frameCapIO && !isMockupFrame(p)) frameCapIO.observe(p);
  }
  // The button and its explicit load belong to the outgoing placeholder,
  // even when a layout write is still waiting behind the swap's frame hold.
  function frameCapWrite(fn) {
    wsWritePhase(fn, { owner: frameCap, key: fn });
  }
  function frameCapReleasePaused(p) {
    if (!p || !frameCapPaused.delete(p)) return;
    function apply() {
      if (frameCapPaused.has(p)) return;
      if (p.removeAttribute) p.removeAttribute("data-wb-residency-paused");
      if (p.wbCapPauseBtn) {
        var btn = p.wbCapPauseBtn;
        p.wbCapPauseBtn = null;
        if (btn.parentNode === p && p.removeChild) p.removeChild(btn);
        else if (btn.remove) btn.remove();
      }
    }
    frameCapWrite(apply);
  }
  function frameCapPause(p) {
    if (!p || !p.isConnected) return;
    frameCapPaused.set(p, true);
    function apply() {
      if (!frameCapPaused.has(p) || !p.isConnected) return;
      if (p.setAttribute) p.setAttribute("data-wb-residency-paused", "1");
      if (!p.wbCapPauseBtn && doc.createElement && p.appendChild) {
        var btn = doc.createElement("button");
        btn.type = "button";
        btn.className = "wb-residency-load";
        btn.textContent = "Load frame";
        if (btn.setAttribute) btn.setAttribute("aria-label", "Load frame");
        if (btn.addEventListener) {
          btn.addEventListener("click", function () {
            function load() { if (typeof mountFrame === "function") mountFrame(p, { manual: true }); }
            frameCapWrite(load);
          });
        }
        p.wbCapPauseBtn = btn;
        p.appendChild(btn);
      }
    }
    frameCapWrite(apply);
  }
  function frameCapCanMount(p, opts) {
    if (opts && opts.manual) {
      frameCapRelease(p);
      frameCapReleasePaused(p);
      return true;
    }
    if (p.wbCapBlocked) return false;
    var ledger = frameLedger();
    if (ledger && ledger.isProtectedExhausted("frames")) {
      frameCapPause(p);
      return false;
    }
    frameCapReleasePaused(p);
    return true;
  }
  function frameCapVisible(f, visible) {
    var rec = frameCap.get(f);
    if (rec) {
      if (visible && rec.visible !== true) rec.seen = ++frameCapClock;
      rec.visible = visible;
      frameCapSyncLeases(f, rec);
      frameCapSchedule();
    } else if (visible && frameCapParked.has(f)) {
      frameCapRelease(f);
      if (frameShown(f) && frameNear(f)) mountFramesPaced(f.parentNode);
    }
  }
  function frameCapRelease(p) {
    p.wbCapBlocked = false;
    frameCapParked.delete(p);
    if (frameCapIO) frameCapIO.unobserve(p);
  }
  function frameCapBand(scope, near, was) {
    if (near === was) return;
    frameCap.forEach(function (r, f) {
      if (near && (f === scope || scope.contains(f))) r.seen = ++frameCapClock;
    });
    if (near && was === false) frameCapParked.forEach(function (p) {
      if (p === scope || scope.contains(p)) frameCapRelease(p);
    });
    frameCapSchedule();
  }
  function frameCapViewport(f) {
    var b = f.getBoundingClientRect();
    return !!(b.width && b.height && b.bottom > 0 && b.right > 0 && b.top < window.innerHeight && b.left < window.innerWidth);
  }
  // Map frame exemptions onto the core ledger protection vocabulary
  // (docked, selection, focus-ime, nav-transaction, terminal, open-ask):
  // - visible / overview-live / landing-guard / graft -> "nav-transaction"
  // - active / held-selection / mention-popover     -> "selection"
  // - docked / pinned / maximized / convo-panel     -> "docked"
  // - focused iframe                                -> "focus-ime"
  // - terminal host                                 -> "terminal"
  // - open ask stack                                -> "open-ask"
  function frameCapReasons(f, r) {
    var reasons = [], cards = window.WsCards;
    var visible = r ? (frameCapIO ? r.visible === true : frameCapViewport(f)) : false;
    var nav = visible ||
      !!(typeof boardLandingHolds === "function" && boardLandingHolds(f)) ||
      !!(f.wbNext || f.wbOut) ||
      !!(f.closest && f.closest("[data-overview-live], .overview-preview-stage"));
    if (nav) reasons.push("nav-transaction");
    var sel = !!((window.WsBoardSelection && window.WsBoardSelection.frameActive(f)) || (typeof mpend !== "undefined" && mpend && mpend.frame === f)) ||
      !!(f.closest && f.closest(".bcard[data-active], section.topic[data-active]"));
    if (sel) reasons.push("selection");
    if (f === doc.activeElement) reasons.push("focus-ime");
    var topic = f.closest && f.closest("section.topic[data-topic]");
    var panel = f.closest && f.closest('.bcard[data-kind="panel"]');
    var docked = !!(f.closest && f.closest("[data-docked], [data-max], [data-has-panel-max]")) ||
      !!(topic && cards && cards.isDocked && cards.isDocked(topic)) ||
      !!(panel && cards && cards.list && cards.list("panel").some(function (c) { return c.el === panel && (c.pinned || c.convo); }));
    if (docked) reasons.push("docked");
    if (f.closest && f.closest(".xterm, .tm-host")) reasons.push("terminal");
    if (f.closest && f.closest(".wb-asks")) reasons.push("open-ask");
    return reasons;
  }
  function frameCapSyncLeases(f, r) {
    var reasons = frameCapReasons(f, r);
    var ledger = frameLedger();
    if (ledger) {
      var surface = (r && r.surface) || frameCapSurface(f);
      ledger.syncOwnerLeases(frameCapOwner(f), surface, reasons.map(function (reason) {
        return { reason: reason, frames: 1 };
      }));
    }
    return reasons;
  }
  function frameCapProtected(f, r) {
    var reasons = frameCapSyncLeases(f, r);
    // Until the first IO report, keep the frame rather than guessing about
    // clipped scrollers.
    if (r && r.visible !== false && frameCapIO) return true;
    return reasons.length > 0;
  }
  function frameCapReclaim() {
    frameCapTask = 0;
    frameCap.forEach(function (_, f) { if (!f.isConnected) frameCapUnmount(f); });
    frameCapParked.forEach(function (p) { if (!p.isConnected) frameCapRelease(p); });
    frameCapPaused.forEach(function (_, p) { if (!p.isConnected) frameCapReleasePaused(p); });
    var reenter = !frameCapIO ? Array.from(frameCapParked).filter(frameCapViewport) : [];
    reenter.forEach(function (p) { frameCapRelease(p); });
    var limit = frameCapLimit(), ledger = frameLedger();
    // Read protections and sync ledger leases before unmount writes;
    // IO supplies visibility without layout reads on the normal path.
    var candidates = [];
    if (frameCap.size > limit || ledger) {
      frameCap.forEach(function (r, f) {
        var prot = frameCapProtected(f, r);
        if (frameCap.size > limit && !prot) candidates.push([f, r.seen]);
      });
    }
    candidates.sort(function (a, b) { return a[1] - b[1]; });
    for (var i = 0; frameCap.size > limit && i < candidates.length; i++) {
      var f = candidates[i][0];
      f.wbCapEvicting = true;
      unmountFrame(f);
      delete f.wbCapEvicting;
    }
    reenter.forEach(function (p) { if (frameShown(p) && frameNear(p)) mountFramesPaced(p.parentNode); });
  }
  function frameCapScan(n) {
    if (!n || n.nodeType !== 1) return;
    function added(f) {
      if (frameCap.has(f)) frameCapSchedule();
      else frameCapMount(f);
    }
    if (n.matches("iframe.doc-frame")) added(n);
    q("iframe.doc-frame", n).forEach(added);
  }
  // Match a whole delivery against current ancestry. A moved row can still
  // own a connected frame whose protection leases now need to change.
  function frameCapAffected(nodes, roots, removed) {
    for (var node of nodes.keys()) {
      if (removed && !node.isConnected) return true;
      for (var n = node; n; n = n.parentNode) {
        if (roots.has(n)) return true;
      }
    }
    return false;
  }
  // One observer per session, installed by the first tracked mount: boot hooks
  // run only after an in-place swap, never at the page load. frameCapReset
  // disconnects it, and the next mount or boot installs it again.
  function frameCapObserve() {
    if (!window.MutationObserver || frameCapChanges) return;
    var changes = frameCapChanges = new MutationObserver(function (records) {
      if (frameCapChanges !== changes) return;
      var roots = new Set(), removed = false;
      records.forEach(function (r) {
        if (r.type === "childList") {
          Array.prototype.forEach.call(r.addedNodes, frameCapScan);
          for (var node of r.removedNodes) {
            if (node.nodeType !== 1) continue;
            roots.add(node);
            removed = true;
          }
        } else roots.add(r.target);
      });
      if (!roots.size) return;
      // Rows can leave without unmountFrame. Release their image requests
      // now, not at reclaim; a moved frame is connected again by delivery.
      if (removed) frameCap.forEach(function (_, f) {
        if (!f.isConnected && f.wbRelay) f.wbRelay.drop(f);
      });
      if (frameCapAffected(frameCap, roots, removed) ||
          frameCapAffected(frameCapParked, roots, removed) ||
          frameCapAffected(frameCapPaused, roots, removed)) frameCapSchedule();
    });
    frameCapChanges.observe(doc.body, { childList: true, subtree: true, attributes: true,
      attributeFilter: ["data-docked", "data-active", "data-overview-live", "data-max", "data-has-panel-max", "hidden", "open", "aria-pressed"] });
  }
  onSessionBoot(function () {
    q("iframe.doc-frame").forEach(frameCapMount);
    frameCapObserve();
  });
  // Ledger reset releases leases before the cap's reset hook runs. Drop
  // paused candidates first so that release cannot restart outgoing mounts.
  function frameCapPrepareReset() {
    frameCapPaused.clear();
    boardLandingGuard = null;
  }
  doc.addEventListener("ws-session-reset", frameCapPrepareReset);
  function frameCapReset() {
    frameCapPrepareReset();
    if (frameCapChanges) { frameCapChanges.disconnect(); frameCapChanges = null; }
    if (frameCapIO) { frameCapIO.disconnect(); frameCapIO.takeRecords(); }
    if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner(frameCap);
    if (frameCapTask) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(frameCapTask);
      frameCapTask = 0;
    }
    var ledger = frameLedger();
    frameCap.forEach(function (_, f) {
      if (ledger) {
        ledger.setFrameMounted(frameCapKey(f), false);
        ledger.disposeOwner(frameCapOwner(f));
      }
    });
    frameCap.clear();
    frameCapParked.forEach(function (p) { p.wbCapBlocked = false; });
    frameCapParked.clear();
  }
  if (typeof onSessionReset === "function") onSessionReset(frameCapReset);
  ["focusin", "focusout", "selectionchange", "pointerup", "keyup", "toggle"].forEach(function (name) {
    doc.addEventListener(name, function () { if (frameCap.size > frameCapLimit() || (frameLedger() && frameCap.size)) frameCapSchedule(); }, true);
  });
  window.addEventListener("focus", function () { if (frameCap.size > frameCapLimit() || (frameLedger() && frameCap.size)) frameCapSchedule(); });
  if (!frameCapIO) {
    doc.addEventListener("scroll", function () {
      if (frameCap.size > frameCapLimit() || frameCapParked.size) frameCapSchedule();
    }, true);
    window.addEventListener("resize", frameCapSchedule);
  }
