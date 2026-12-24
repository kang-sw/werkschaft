  function agCopy(btn) {
    var rid = btn.getAttribute("data-agp-copy"), clip = navigator.clipboard;
    if (!rid) return;
    function copied() {
      if (agCopied[rid]) clearTimeout(agCopied[rid]);
      agCopied[rid] = setTimeout(function () { delete agCopied[rid]; agPanelState(); }, 1500);
      agPanelState();
    }
    if (clip && clip.writeText) { clip.writeText(rid).then(copied, function () {}); return; }
    // No async clipboard outside a secure context (plain-http LAN access):
    // copy through a transient selection instead.
    var ta = doc.createElement("textarea");
    ta.value = rid;
    ta.setAttribute("readonly", "");
    ta.style.cssText = "position:fixed;top:0;left:0;opacity:0;pointer-events:none";
    doc.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = doc.execCommand("copy"); } catch (_) { ok = false; }
    ta.remove();
    btn.focus();
    if (ok) copied();
  }
  function agSwapped() {
    agAwaitingBoot = false;
    if (sbadge) sbadge.disabled = false;
    if (!agpop) return;
    q("details[data-key]", agpop).forEach(function (d) { d.classList.toggle("d-full", !!agFull[d.getAttribute("data-key")]); });
    agPanelState();
    agProject();
    syncBadge();
  }
  function agReset() {
    agRestoreTransition();
    agMeasureGen++;
    agMeasureQueued = false;
    agBootQueued = false;
    agDirtyHidden = false;
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(agPhaseOwner);
    agUnwatch();
    agAwaitingBoot = true;
    if (sbadge) sbadge.disabled = true;
    if (agpop && !agpop.hidden) agpop.hidden = true;
    [sbadge, agcompact, agidle].forEach(function (el) {
      if (el && el.getAttribute("aria-expanded") !== "false") el.setAttribute("aria-expanded", "false");
    });
    agFull = {};
    Object.keys(agCopied).forEach(function (rid) { clearTimeout(agCopied[rid]); });
    agCopied = {};
    agRunning = 0;
    agSeen = false;
    agDismissed = false;
    agBox = undefined;
    agDone = "";
    if (typeof hudReset === "function") hudReset();
    agClearInlineSize();
    if (agisland) {
      var ld = ensureAgLoading();
      var sp = ld && ld.querySelector ? ld.querySelector(".spin") : null;
      if (sp) { sp.wsAnimationStamp = ""; if (sp.style) sp.style.animationDelay = ""; }
      if (agisland.hidden) agisland.hidden = false;
      if (agisland.getAttribute("data-mode") !== "loading") agisland.setAttribute("data-mode", "loading");
      if (typeof syncSpinnerPhases === "function") syncSpinnerPhases(ld || agisland);
    }
  }
  if (agpop && sbadge && agpin) {
    sbadge.addEventListener("click", function () { agDismissed = !agpop.hidden; agOpen(agpop.hidden); });
    if (agidle) {
      // The idle pill stays above the open panel, so it toggles like the strip.
      agidle.addEventListener("click", function () { agOpen(agpop.hidden); });
      agidle.addEventListener("keydown", function (e) { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); agOpen(agpop.hidden); } });
    }
    agpin.addEventListener("click", function () { agPin(!agPinned()); if (typeof treeMaterialize === "function") treeMaterialize(); });
    $("agclose").addEventListener("click", function () { agPin(false); agOpen(false); sbadge.focus(); });
    var agw = parseInt(load(AGW_KEY), 10);
    if (agw > 0) agSetW(agClampW(agw));
    var agGrip = $("agpgrip");
    if (agGrip && agisland) agGrip.addEventListener("pointerdown", function (e) {
      if (e.button !== 0) return;
      e.preventDefault();
      var x0 = e.clientX, w0 = agisland.getBoundingClientRect().width, w = agClampW(w0), moved = false, done = false;
      agGrip.classList.add("is-dragging");
      if (agGrip.setPointerCapture) agGrip.setPointerCapture(e.pointerId);
      function move(ev) {
        var next = agClampW(w0 + x0 - ev.clientX);
        if (next !== w) { w = next; moved = true; agSetW(w); }
      }
      // end runs once: on release, cancel, or a capture lost when the panel
      // hides mid-drag. Only a drag that changed the width is saved.
      function end() {
        if (done) return;
        done = true;
        agGrip.classList.remove("is-dragging");
        agGrip.removeEventListener("pointermove", move);
        agGrip.removeEventListener("pointerup", end);
        agGrip.removeEventListener("pointercancel", end);
        agGrip.removeEventListener("lostpointercapture", end);
        if (moved) save(AGW_KEY, String(w));
      }
      agGrip.addEventListener("pointermove", move);
      agGrip.addEventListener("pointerup", end);
      agGrip.addEventListener("pointercancel", end);
      agGrip.addEventListener("lostpointercapture", end);
    });
    // Card actions. A linked card's summary opens its session; any other
    // card's summary toggles its batches as a details does. The chevron
    // toggles without navigating, copy writes the reply-id, and expand-all
    // opens or closes every running card. dashboard-hud.js handles permanent close (.aclose).
    agpop.addEventListener("click", function (e) {
      var t = e.target && e.target.closest ? e.target : null;
      if (!t) return;
      var b = t.closest("[data-full]"), d = b && b.closest("details[data-key]");
      if (d) {
        agFull[d.getAttribute("data-key")] = true;
        d.classList.add("d-full");
        return;
      }
      var chev = t.closest("[data-agp-chev]");
      if (chev) {
        e.preventDefault();
        var cd = chev.closest("details");
        if (cd) cd.open = !cd.open;
        return;
      }
      var cp = t.closest("[data-agp-copy]");
      if (cp) { e.preventDefault(); agCopy(cp); return; }
      var all = t.closest("[data-agp-all]");
      if (all) {
        var open = all.getAttribute("aria-pressed") !== "true";
        agRunCards().forEach(function (rd) { if (rd.open !== open) rd.open = open; });
        all.setAttribute("aria-pressed", open ? "true" : "false");
        return;
      }
      var link = t.closest("a.agp-open");
      var card = !link && !t.closest("button, a") && t.closest("summary.agp-sum") ? t.closest(".agp-card") : null;
      var href = link ? link.getAttribute("href") : card && card.getAttribute("data-href");
      if (!href || e.button || e.altKey) return;
      if (e.ctrlKey || e.metaKey || e.shiftKey) {
        // The link keeps the browser's own new-tab handling; a card summary
        // opens the session in a new tab instead of toggling.
        if (card) { e.preventDefault(); window.open(href, "_blank", "noopener"); }
        return;
      }
      e.preventDefault();
      if (typeof go === "function") go(href);
      else if (window.location) window.location.href = href;
    });
    var agToggleT = 0;
    agpop.addEventListener("toggle", function () {
      if (agToggleT) return;
      agToggleT = setTimeout(function () { agToggleT = 0; agPanelState(); agSize(); }, 0);
    }, true);
    doc.addEventListener("keydown", function (e) {
      // A pinned panel stays open; its close button still closes it.
      if (e.key !== "Escape" || e.defaultPrevented || agpop.hidden || agPinned()) return;
      var inside = agpop.contains(doc.activeElement);
      agDismissed = true;
      agOpen(false);
      if (inside) sbadge.focus();
    });
    doc.addEventListener("pointerdown", function (e) {
      if (agpop.hidden || agPinned() || (agisland || agpop).contains(e.target) || sbadge.contains(e.target) ||
          e.target.closest?.("dialog.ws-confirm:has(.rail-close)")) return;
      agOpen(false);
    }, true);
    window.addEventListener("resize", function () { agDone = ""; agBox = undefined; agSize(); });
    if (doc && doc.addEventListener) {
      doc.addEventListener("ws-page-visibility", function () {
        if (!agPageHidden() && agDirtyHidden) { agDirtyHidden = false; agDone = ""; agBox = undefined; agSize(); }
      });
    }
    if (agisland) agisland.hidden = true;
    if (load(AGPIN_KEY) === "1") agPin(true);
    agProject();
    if (!agisland && agPinned()) agOpen(true);
  }
  if (typeof onSessionReset === "function") onSessionReset(agReset);
  if (typeof onSessionBoot === "function") onSessionBoot(agSwapped);
  function interruptTurn(done) {
    if (interrupting) { if (done) done(true, "", true); return; }
    interrupting = true;
    var turn = leadTurn();
    interruptedTurn = null;
    syncBadge();
    var originRow = rid, originLive = sessionCurrent(), originals = cancelOriginals(rid);
    post("/s/" + originRow + "/interrupt", {}, trackCancelResponse(function (ok, res) {
      try {
        if (originLive()) {
          interruptedTurn = turn;
          if (!ok) interrupting = false;
          syncBadge();
        }
        if (!ok) { noteWarn(wsT("js.interrupt.fail", res)); return; }
        var list = res.held || [];
        if (!list.length) {
          if (originLive()) noteOk(wsT("js.interrupt.ok"));
          return;
        }
        if (!originLive() || !cancelRestoreBooted || list.some(hasWindowCapture) ||
            list.length > 1 && heldFilePrefix(list) < list.length) {
          queueCancelRestoreList(originRow, list.map(function (item) { return { id: item.id, payload: item }; }), originals);
          return;
        }
        if (restoreHeld(list) !== false) {
          noteOk(wsT("js.interrupt.restored"));
          ctext.focus();
        }
      } finally {
        if (done) done(ok, ok ? "" : String(res || wsT("js.interrupt.fail", "")));
      }
    }));
  }
  if (typeof compact !== "undefined" && compact && window.parent && window.parent !== window) {
    window.addEventListener("message", function (e) {
      if (e.origin !== location.origin || e.source !== window.parent || !e.data) return;
      // The Messenger asks its Brain frame to show the model picker
      // (dashboard-leads.js owns it); it never opens on its own.
      if (e.data.wsCompanionCompact === "open-picker") {
        if (typeof companionRequestPicker === "function") companionRequestPicker();
        return;
      }
      if (e.data.wsCompanionCompact !== "interrupt") return;
      function completed(ok, error, pending) {
        var result = { wsCompanionCompact: "interrupt-result", rid: String(rid || ""), ok: !!ok, error: error || "" };
        if (pending) result.pending = true;
        window.parent.postMessage(result, location.origin);
        compactRelayAgentState();
      }
      if (!interrupting && (!liveMode || !leadWorking())) { completed(true, ""); return; }
      interruptTurn(completed);
    });
  }
  // steerHeld promotes a held message to steering: the session receives it
  // at its next tool call instead of when its turn ends. The convlive
  // region's next swap shows the steer marker in place of the button.
  function steerHeld(btn) {
    if (!composerCanSteer()) return;
    btn.disabled = true;
    var id = btn.getAttribute("data-steer");
    post("steer", { id: id }, function (ok, res) {
      if (!ok) { btn.disabled = false; noteWarn(wsT("js.steer.fail", res)); return; }
      outboxAdoptSteered(id, res && res.id);
    });
  }
  function composerCanSteer() {
    return doc.querySelector("#r-convlive .clive")?.getAttribute("data-can-steer") !== "0";
  }
  var steerAllBtn = $("convo-steer-all-btn");
  var steerAllLbl = steerAllBtn && steerAllBtn.querySelector ? steerAllBtn.querySelector(".d-convo-steer-all-lbl") : null;
  if (steerAllBtn) {
    var steerAllKbd = steerAllBtn.querySelector(".d-convo-steer-all-kbd");
    var steerAllShortcut = isMacPlatform ? "⌘⇧↵" : "Ctrl+Shift+↵";
    if (steerAllKbd) steerAllKbd.textContent = steerAllShortcut;
    steerAllBtn.title = wsT("js.steer_all.title") + " (" + steerAllShortcut + ")";
    steerAllBtn.setAttribute("aria-keyshortcuts", isMacPlatform ? "Meta+Shift+Enter" : "Control+Shift+Enter");
  }
  var steeringAll = false;
  function syncSteerAll() {
    if (!steerAllBtn) return;
    var count = liveMode && composerCanSteer() ? doc.querySelectorAll("#r-convlive [data-steer]").length : 0;
    if (count < 1) {
      steeringAll = false;
      if (!steerAllBtn.hidden) steerAllBtn.hidden = true;
      if (steerAllBtn.disabled) steerAllBtn.disabled = false;
      return;
    }
    var label = count === 1 ? wsT("js.steer_all") : wsT("js.steer_all.count", String(count));
    if (steerAllLbl) {
      if (steerAllLbl.textContent !== label) steerAllLbl.textContent = label;
    } else if (steerAllBtn.textContent !== label) {
      steerAllBtn.textContent = label;
    }
    if (steerAllBtn.hidden) steerAllBtn.hidden = false;
    if (steerAllBtn.disabled !== steeringAll) steerAllBtn.disabled = steeringAll;
  }
  function steerAllHeld(btn, onDone) {
    if (!composerCanSteer()) {
      syncSteerAll();
      if (onDone) onDone(false);
      return;
    }
    if (!btn || btn.disabled || steeringAll) { if (onDone) onDone(false); return; }
    steeringAll = true;
    btn.disabled = true;
    var heldBtns = doc.querySelectorAll ? Array.prototype.slice.call(doc.querySelectorAll("#r-convlive [data-steer]")) : [];
    heldBtns.forEach(function (b) { b.disabled = true; });
    var heldOutbox = outbox.filter(function (m) { return m.acked && m.el && m.el.querySelector("[data-steer]"); });
    post("steer-all", {}, function (ok, res) {
      steeringAll = false;
      if (!ok) {
        btn.disabled = false;
        heldBtns.forEach(function (b) { b.disabled = false; });
        noteWarn(wsT("js.steer_all.fail", res));
        syncSteerAll();
        if (onDone) onDone(false);
        return;
      }
      if (res && res.remapped && typeof res.remapped === "object") {
        Object.keys(res.remapped).forEach(function (id) { outboxAdoptSteered(id, res.remapped[id]); });
      } else {
        heldOutbox.forEach(outboxDrop);
        outboxSync();
      }
      syncSteerAll();
      if (onDone) onDone(true);
    });
  }
  if (steerAllBtn && typeof MutationObserver === "function") {
    var steerAllLive = $("r-convlive");
    if (steerAllLive) new MutationObserver(function () { syncSteerAll(); }).observe(steerAllLive, { childList: true, subtree: true, attributes: true, attributeFilter: ["data-can-steer"] });
  }
  // applySent marks each board item the session was sent an answer for, or
  // holds one for, from the inbox records the conversation region carries,
  // and dims the item's answer area (sent-sent, sent-held) until the board
  // re-renders it answered; each run recomputes both from scratch. A run
  // over the same records as the last (sentSig) leaves the board alone unless
  // a board swap asks (force): putting back the same classes would only wake
  // the open-question pill's class observer.
  var sentSig = null;
  var sentLive = doc.getElementsByClassName ? doc.getElementsByClassName("sentdata") : null;
  var sentIndex = new Map();
  var sentIndexBoxes = new Map();
  function sentIndexAdd(rows, el) {
    if (el.tagName !== "I") return;
    var id = el.getAttribute("data-id");
    if (!id) return;
    var rec = {
      el: el, id: id,
      state: el.getAttribute("data-state") || "",
      answer: el.getAttribute("data-answer") || "",
      note: el.getAttribute("data-note") || ""
    };
    rows.set(el, rec);
    var list = sentIndex.get(id);
    if (!list) { list = []; sentIndex.set(id, list); }
    var after = list.findIndex(function (other) { return el.compareDocumentPosition(other.el) & 4; });
    if (after < 0) list.push(rec);
    else list.splice(after, 0, rec);
  }
  function sentIndexRemove(rows, el) {
    var rec = rows.get(el);
    if (!rec) return;
    rows.delete(el);
    var list = sentIndex.get(rec.id);
    list.splice(list.indexOf(rec), 1);
    if (!list.length) sentIndex.delete(rec.id);
  }
  function sentIndexApplyRecords(box, rows, records) {
    var changed = new Set();
    records.forEach(function (record) {
      if (record.type === "attributes") changed.add(record.target);
      else if (record.target === box) {
        record.removedNodes.forEach(function (el) { changed.add(el); });
        record.addedNodes.forEach(function (el) { changed.add(el); });
      }
    });
    changed.forEach(function (el) {
      sentIndexRemove(rows, el);
      if (el.parentNode === box) sentIndexAdd(rows, el);
    });
  }
  // Conversation swaps reconcile sent boxes here. The observers handle row
  // edits between swaps, so hydrating a topic only reads the index.
  function sentIndexRefresh() {
    var boxes = new Set(sentLive || q(".sentdata"));
    sentIndexBoxes.forEach(function (entry, box) {
      if (!boxes.has(box)) {
        if (entry.observer) entry.observer.disconnect();
        entry.rows.forEach(function (_, el) { sentIndexRemove(entry.rows, el); });
        sentIndexBoxes.delete(box);
      }
    });
    boxes.forEach(function (box) {
      var entry = sentIndexBoxes.get(box);
      if (!entry) {
        var rows = new Map();
        var observer = window.MutationObserver && new MutationObserver(function (records) {
          sentIndexApplyRecords(box, rows, records);
        });
        sentIndexBoxes.set(box, { rows: rows, observer: observer });
        if (observer) observer.observe(box, {
          childList: true, subtree: true, attributes: true,
          attributeFilter: ["data-id", "data-state", "data-answer", "data-note"]
        });
        Array.prototype.forEach.call(box.children, function (el) { sentIndexAdd(rows, el); });
      } else if (entry.observer) {
        sentIndexApplyRecords(box, entry.rows, entry.observer.takeRecords());
      } else {
        entry.rows.forEach(function (_, el) { sentIndexRemove(entry.rows, el); });
        Array.prototype.forEach.call(box.children, function (el) { sentIndexAdd(entry.rows, el); });
      }
    });
  }
  function applySent(force) {
    var scope = arguments[1];
    var b = region("board");
    if (!b) return;
    function appendMark(item, head, rec) {
      var state = rec.state, m = doc.createElement("span");
      item.classList.add(state === "held" ? "sent-held" : "sent-sent");
      m.className = "sentmark " + state;
      m.textContent = state + " · " + (rec.answer || "note");
      m.title = wsT(state === "held" ? "js.sent.held.title" : "js.sent.sent.title") + (rec.note ? ": " + rec.note : "");
      var idEl = head.querySelector(".id");
      head.insertBefore(m, idEl ? idEl.nextSibling : head.firstChild);
    }
    var index;
    if (typeof sentIndexRefresh === "function") {
      if (!scope) sentIndexRefresh();
      index = sentIndex;
    } else {
      index = new Map();
      q(".sentdata i[data-id]").forEach(function (n) {
        var id = n.getAttribute("data-id");
        if (!id) return;
        var list = index.get(id);
        if (!list) { list = []; index.set(id, list); }
        list.push({ state: n.getAttribute("data-state") || "sent", answer: n.getAttribute("data-answer") || "", note: n.getAttribute("data-note") || "" });
      });
    }
    if (scope && scope.querySelectorAll) {
      var touched = Object.create(null), touchedList = [];
      function noteTouched(el) {
        var id = el && el.getAttribute && el.getAttribute("data-id");
        if (id && !touched[id]) { touched[id] = el; touchedList.push(id); }
      }
      q(".sentmark", scope).forEach(function (m) { if (m.parentNode) m.parentNode.removeChild(m); });
      q(".sent-sent, .sent-held", scope).forEach(function (el) { noteTouched(el); el.classList.remove("sent-sent", "sent-held"); });
      if (!index.size) {
        if (touchedList.length && typeof syncWbUpdateItems === "function") {
          var clearHints = Object.create(null);
          touchedList.forEach(function (k) { clearHints[k] = { openEl: touched[k], skipVirtual: true }; });
          syncWbUpdateItems(touchedList, clearHints);
        }
        return;
      }
      var scopedItems = new Map();
      q(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]", scope).forEach(function (item) {
        var id = item.getAttribute("data-id");
        if (id && !scopedItems.has(id)) scopedItems.set(id, item);
      });
      if (!scopedItems.size) return;
      scopedItems.forEach(function (item, id) {
        var recs = index.get(id);
        if (!recs || !recs.length) return;
        var head = item.querySelector(".head, .stext");
        if (!head) return;
        noteTouched(item);
        for (var r = 0; r < recs.length; r++) appendMark(item, head, recs[r]);
      });
      if (touchedList.length && typeof syncWbUpdateItems === "function") {
        var scopedHints = Object.create(null);
        touchedList.forEach(function (k) { scopedHints[k] = { openEl: touched[k], skipVirtual: true }; });
        syncWbUpdateItems(touchedList, scopedHints);
      }
      return;
    }
    var sigParts = [];
    index.forEach(function (recs, id) {
      for (var r = 0; r < recs.length; r++) {
        sigParts.push([id, recs[r].state, recs[r].answer, recs[r].note].join("\u0001"));
      }
    });
    var sig = sigParts.join("\u0002");
    if (!force && sig === sentSig) return;
    sentSig = sig;
    var prevSent = Object.create(null);
    boardQ(".sentmark").forEach(function (m) { m.parentNode.removeChild(m); });
    boardQ(".sent-sent, .sent-held").forEach(function (el) {
      var eid = el.getAttribute("data-id");
      if (eid) prevSent[eid] = true;
      el.classList.remove("sent-sent", "sent-held");
    });
    // One pass over the board finds every item; the first match per ID wins.
    var items = new Map();
    if (index.size || Object.keys(prevSent).length) boardQ(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]").forEach(function (item) {
      var id = item.getAttribute("data-id");
      if (id && !items.has(id)) items.set(id, item);
    });
    var changedSent = [], sentHints = Object.create(null);
    index.forEach(function (recs, id) {
      var item = items.get(id), head = item && item.querySelector(".head, .stext");
      if (!head) return;
      delete prevSent[id];
      changedSent.push(id);
      sentHints[id] = { openEl: item, skipVirtual: true };
      for (var r = 0; r < recs.length; r++) appendMark(item, head, recs[r]);
    });
    Object.keys(prevSent).forEach(function (id) {
      changedSent.push(id);
      sentHints[id] = { openEl: items.get(id) || null, skipVirtual: true };
    });
    if (changedSent.length && typeof syncWbUpdateItems === "function") syncWbUpdateItems(changedSent, sentHints);
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    interrupting = false;
    interruptedTurn = badgeTurn = "";
    if (interruptHold) interruptHold.cancel();
    steeringAll = false;
    sentSig = null;
    if (ibadge) { ibadge.hidden = true; ibadge.disabled = false; if (ibadge.classList) ibadge.classList.remove("busy"); }
    if (bgbadge) {
      bgbadge.hidden = !liveMode;
      if (bgbadge.classList) { bgbadge.classList.add("idle"); bgbadge.classList.remove("has-exec", "active"); }
      var bgResetLabel = wsTn("js.bgtasks", 0), bgResetText = bgbadge.querySelector(".blabel");
      if (bgResetText) bgResetText.textContent = "0";
      bgbadge.setAttribute("aria-label", bgResetLabel);
      bgbadge.title = bgResetLabel;
    }
    if (monbadge) monbadge.hidden = true;
    if (steerAllBtn) { steerAllBtn.hidden = true; steerAllBtn.disabled = false; }
    if (sbadge && !sbadge.hidden) subBadge(sbadge, null, !!agpop, !!agpop);
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    if (interruptHold) interruptHold.cancel();
    if (typeof mode !== "undefined") liveMode = mode === "live";
  });
