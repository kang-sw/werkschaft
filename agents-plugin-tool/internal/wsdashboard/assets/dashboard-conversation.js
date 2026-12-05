  // --- conversation entries: merged by key ----------------------------------
  // Each entry element carries data-entry, its ring entry name; names sort in
  // time order. Only the entries container is searched: held bubbles in the
  // convlive region carry data-entry too (their inbox id) and are not
  // entries. A box keeps the names it holds (entryKeys) across merges, so a
  // merge reads only the incoming entries.
  function entriesBox() { var r = region("entries"); return r && r.querySelector(".centries"); }
  function frag(html) { var t = doc.createElement("template"); t.innerHTML = html; return t.content; }
  function entryKeys(box) {
    if (!box.wsKeys) {
      box.wsKeys = Object.create(null);
      Array.prototype.forEach.call(box.children, function (c) { var k = c.getAttribute("data-entry"); if (k) box.wsKeys[k] = c; });
    }
    return box.wsKeys;
  }
  function firstEntryEl(box) {
    var c = box && box.firstElementChild;
    while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.nextSibling;
    return c || null;
  }
  function lastEntryEl(box) {
    var c = box && box.lastElementChild;
    while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.previousElementSibling;
    return c || null;
  }
  function emitAuditEvent(name, detail) {
    if (typeof CustomEvent === "function" && doc && typeof doc.dispatchEvent === "function") {
      doc.dispatchEvent(new CustomEvent(name, { detail: detail || {} }));
    }
  }
  function resetEntries(box) { box.textContent = ""; box.wsKeys = Object.create(null); }
  // A framed page draws only its newest rows (data-trimmed, frame_window.go):
  // a stream window's rows older than the box's oldest are left to the
  // history route, which pages from that row, so they never land above it.
  function entryFloor(box) {
    var o = box && box.hasAttribute && box.hasAttribute("data-trimmed") ? firstEntryEl(box) : null;
    return o ? o.getAttribute("data-entry") || "" : "";
  }
  // underFloor reports a row (its markup or node) the floor leaves out. A
  // completed turn's summary stands at the turn's first row, under the floor
  // when the page opened mid-turn: it comes in while the turn's closing row
  // (data-turn-key) is at or above the floor, as the server's window keeps it
  // (frame_window.go entryWindowStart), so the turn never loses its summary.
  function underFloor(key, row, floor) {
    if (!floor || key >= floor) return false;
    var tk = typeof row === "string" ? (/^<[^>]*\sdata-turn-key="([^"]*)"/.exec(row) || [])[1] : row.getAttribute("data-turn-key");
    return !(tk && tk >= floor);
  }
  // One completed turn is one summary. The server anchors a completed turn's
  // summary (data-turn-key = the closing turn entry) at the first folded entry
  // it can still see, so a newest window or history page that truncates the
  // turn's head re-anchors it at a later entry. The box keeps the earliest
  // anchor (the fullest counts) and turns every other row of the turn,
  // including the closing .turnline footer, into a hidden absorbed marker.
  function turnSummaryEl(box, tk, except) {
    var all = box.querySelectorAll("[data-turn-key]");
    for (var i = 0; i < all.length; i++) {
      if (all[i] !== except && all[i].getAttribute("data-turn-key") === tk) return all[i];
    }
    return null;
  }
  function absorbedMarker(n, k) {
    var m = doc.createElement("span"), at = n.getAttribute("data-at");
    m.setAttribute("hidden", ""); m.setAttribute("data-entry", k); m.setAttribute("data-turn-absorbed", "1");
    if (at) m.setAttribute("data-at", at);
    return m;
  }
  // dedupTurn returns the node to merge for incoming n: n itself, or its
  // absorbed marker when the box already shows the turn elsewhere. It retires
  // a later anchor or a visible footer the incoming summary supersedes.
  function dedupTurn(box, have, n, k) {
    var tk = n.getAttribute("data-turn-key"), cur = have[k], foot;
    if (tk) {
      if (cur && cur.getAttribute("data-turn-key") === tk && cur.getAttribute("data-turn-rev") === n.getAttribute("data-turn-rev")) return n;
      var rival = turnSummaryEl(box, tk, cur);
      if (rival) {
        var rk = rival.getAttribute("data-entry");
        if (rk < k) return absorbedMarker(n, k);
        var rm = absorbedMarker(rival, rk);
        box.replaceChild(rm, rival); have[rk] = rm;
      }
      foot = have[tk];
      if (foot && foot.matches(".turnline")) {
        var mk = absorbedMarker(foot, tk);
        box.replaceChild(mk, foot); have[tk] = mk;
      } else if (foot && foot.matches(".turn-with-summary")) {
        var fl = foot.querySelector(".turnline");
        if (fl) fl.parentNode.removeChild(fl);
      }
    } else if (cur && !cur.hasAttribute("data-turn-absorbed")) {
      return n;
    } else if (n.matches(".turnline") && turnSummaryEl(box, k)) {
      return absorbedMarker(n, k);
    } else if (n.matches(".turn-with-summary") && turnSummaryEl(box, k)) {
      var nl = n.querySelector(".turnline");
      if (nl) nl.parentNode.removeChild(nl);
    }
    return n;
  }
  // A turn summary's data-turn-rev moves on nearly every event of a running
  // turn, so its node is replaced often. The tool-call details inside it carry
  // reader state the server markup cannot (the open preview with its fetched
  // input/output, the audit rows reconciled into it, scroll position), and
  // rebuilding them re-fires toggle, refetches the preview and collapses then
  // regrows the row. graftLiveCalls moves each live details[data-key] of the
  // outgoing node into the incoming one, in place of its fresh twin, after
  // syncing the summary in place; calls new to the turn stay fresh markup.
  function callSummary(d) {
    var s = d.firstElementChild;
    return s && s.tagName === "SUMMARY" ? s : null;
  }
  function childByClass(el, cls) {
    for (var c = el.firstElementChild; c; c = c.nextElementSibling) if (c.classList && c.classList.contains(cls)) return c;
    return null;
  }
  function liveCallStore() { var h = typeof doc !== "undefined" && doc ? doc : globalThis; return h._wsLiveCallStore || (h._wsLiveCallStore = { map: Object.create(null), order: [], wbSeen: Object.create(null) }); }
  function liveCallStashPut(k, d) {
    if (!k || !d) return;
    var s = liveCallStore(); if (!s.map[k]) s.order.push(k); s.map[k] = d;
    while (s.order.length > 64) delete s.map[s.order.shift()];
  }
  function liveCallStashTake(k) {
    var s = liveCallStore(), d = s.map[k] || null;
    if (d) { delete s.map[k]; var i = s.order.indexOf(k); if (i >= 0) s.order.splice(i, 1); }
    return d;
  }
  // preserveTurnOpen carries an open turn onto its replacement. A running
  // turn's fold is transient and never stored; a completed turn's is the
  // reader's choice and stays in openState.
  function preserveTurnOpen(n, wasOpen) {
    if (!wasOpen || !n || n.tagName !== "DETAILS") return;
    n.open = true; if (typeof syncTurnAria === "function") syncTurnAria(n);
    if (n.classList && n.classList.contains("d-turn-live")) return;
    if (typeof openState !== "undefined" && typeof openKey === "function") { var ok = openKey(n); if (ok) openState[ok] = true; }
  }
  function flushCallDetailsUpdated(updated) { for (var i = 0; updated && i < updated.length; i++) emitAuditEvent("ws-call-details-updated", updated[i]); }
  function collectCallDetails(root, byKey) {
    var list = root && root.querySelectorAll ? root.querySelectorAll("details.au-call-details[data-key]") : [];
    for (var i = 0; i < list.length; i++) { var k = list[i].getAttribute("data-key"); if (!byKey[k]) byKey[k] = list[i]; }
  }
  // applyHandoffOpen runs when a finished turn replaces the live one. The
  // completed turn starts folded whatever the live turn's fold was and
  // never writes openState; only the calls inside are carried over. The
  // next live turn starts with no answered whiteboard_update calls.
  function applyHandoffOpen(store) {
    store.wbSeen = Object.create(null);
  }
  // A finished whiteboard_update closes the running turn once, while no tool
  // is executing (the live region's data-phase is not "tool"); while one is,
  // the call stays unanswered. wbSeen holds the calls already answered, so a
  // reader's reopen afterwards stays open.
  function wbUpdateCall(d) {
    var t = callSummary(d) && callSummary(d).querySelector(".au-tool");
    return !!t && /whiteboard[_.]update$/.test(t.getAttribute("title") || t.textContent || "");
  }
  function wbUpdateCollapse(turn, store, busy) {
    if (busy) return false;
    var list = turn.querySelectorAll("details.au-call-details[data-key]"), fresh = 0;
    for (var i = 0; i < list.length; i++) {
      var k = list[i].getAttribute("data-key");
      if (wbUpdateCall(list[i]) && !store.wbSeen[k]) { store.wbSeen[k] = true; fresh++; }
    }
    return fresh > 0;
  }
  // syncCallSummary patches the live summary to the fresh one field by
  // field: status class, icon, name, and the duration and token cells. The
  // attached-events count (+N) cell and the keyboard cursor/selection classes
  // (au-cur, au-sel) belong to the live node.
  function syncCallSummary(cur, fresh) {
    var hydrated = cur.hasAttribute("data-au-hydrated"), keepFail = hydrated && cur.classList.contains("au-fail") && !fresh.classList.contains("au-fail");
    var changed = false, cls = fresh.getAttribute("class") || "";
    if (keepFail) cls = cls.replace(/\bau-done\b/g, "").replace(/\s+/g, " ").trim() + " au-fail";
    if (cur.classList.contains("au-cur")) cls += " au-cur";
    if (cur.classList.contains("au-sel")) cls += " au-sel";
    if ((cur.getAttribute("class") || "") !== cls) { cur.setAttribute("class", cls); changed = true; }
    [".row-icon", ".row-content", ".au-dur", ".au-tok"].forEach(function (sel) {
      var o = cur.querySelector(sel), f = fresh.querySelector(sel);
      if (!o || !f || o.outerHTML === f.outerHTML) return;
      if (hydrated) {
        if (sel === ".row-icon" && keepFail) return;
        if ((sel === ".au-dur" || sel === ".au-tok") && o.textContent.trim() && !f.textContent.trim()) return;
        if (sel === ".au-tok" && o.getAttribute("title") && !f.getAttribute("title")) {
          if (o.textContent !== f.textContent) { o.textContent = f.textContent; changed = true; }
          return;
        }
      }
      o.parentNode.replaceChild(f, o); changed = true;
    });
    return changed;
  }
  function syncCallDetails(cur, fresh, updated, completed) {
    var cs = callSummary(cur), fs = callSummary(fresh);
    if (!cs || !fs) return;
    var changed = syncCallSummary(cs, fs);
    // A preview already loaded in the live node may be longer than the
    // server's argument preview; only an input it never had is added.
    var fin = childByClass(fresh, "au-call-input");
    if (fin && !childByClass(cur, "au-call-input")) { cur.insertBefore(fin, cs.nextSibling); changed = true; }
    if ((changed || completed) && (cur.hasAttribute("data-au-out-pending") || cur.hasAttribute("data-au-out-inflight")) && updated) updated.push({ el: cur, completed: !!completed });
  }
  function graftLiveCalls(old, n, updated, extra) {
    var res = { grafted: 0 };
    if (!n || !n.querySelectorAll) return res;
    if (old && old.querySelectorAll) {
      var oldItems = childByClass(old, "conv-audit-items"), newItems = childByClass(n, "conv-audit-items");
      if (oldItems && newItems && oldItems !== newItems) n.replaceChild(oldItems, newItems);
    }
    var fresh = n.querySelectorAll("details.au-call-details[data-key]");
    if (!fresh.length) return res;
    var byKey = Object.create(null);
    collectCallDetails(old, byKey); collectCallDetails(extra, byKey);
    var turnCompleted = !!(n.tagName === "DETAILS" && n.hasAttribute && n.hasAttribute("data-conv-turn") && !n.classList.contains("d-turn-live"));
    for (var i = 0; i < fresh.length; i++) {
      var f = fresh[i], k = f.getAttribute("data-key"), cur = byKey[k] || liveCallStashTake(k);
      if (!cur || cur === f) continue;
      delete byKey[k];
      syncCallDetails(cur, f, updated, turnCompleted || !!(f.closest && f.closest(".d-turn:not(.d-turn-live)")));
      f.parentNode.replaceChild(cur, f);
      res.grafted++;
    }
    return res;
  }
  function patchLiveBubble(cur, fresh) {
    var body = childByClass(cur, "bub"), next = childByClass(fresh, "bub");
    if (body.getAttribute("data-live-h") !== next.getAttribute("data-live-h")) {
      cur.replaceChild(next, body);
      return;
    }
    var caret = childByClass(body, "caret"), nextCaret = childByClass(next, "caret");
    if (caret && !nextCaret) caret.remove();
    else if (!caret && nextCaret) body.appendChild(nextCaret);
  }
  // Held snapshots change metadata independently of their decoded images.
  function patchHeldNode(cur, fresh) {
    if (cur.isEqualNode(fresh)) return;
    if (cur.nodeType !== fresh.nodeType || cur.nodeName !== fresh.nodeName) {
      cur.parentNode.replaceChild(fresh, cur); return;
    }
    if (cur.nodeType !== 1) { cur.textContent = fresh.textContent; return; }
    // A cached tool-call node keeps its identity even after its live turn ends.
    // Positional reconciliation must not turn it into a different keyed call.
    if (cur.hasAttribute("data-key") && fresh.hasAttribute("data-key") &&
        cur.getAttribute("data-key") !== fresh.getAttribute("data-key") &&
        !(cur.hasAttribute("data-conv-turn") && fresh.hasAttribute("data-conv-turn"))) {
      cur.parentNode.replaceChild(fresh, cur); return;
    }
    Array.from(cur.attributes).forEach(function (a) {
      if (!fresh.hasAttribute(a.name)) cur.removeAttribute(a.name);
    });
    Array.from(fresh.attributes).forEach(function (a) {
      if (cur.getAttribute(a.name) !== a.value) cur.setAttribute(a.name, a.value);
    });
    // Edge decorations belong to the client, not the incoming snapshot.
    function decoration(n) { return n.nodeType === 1 && (n.hasAttribute("data-edge-track") || n.hasAttribute("data-edge-anchor") || n.classList.contains("d-optb-inline-strip")); }
    var old = Array.from(cur.childNodes).filter(function (n) { return !decoration(n); }), next = Array.from(fresh.childNodes);
    var unused = new Set(old), cursor = old[0] || null;
    var reserved = new Set(old.filter(function (o) { return next.some(function (n) { return o.isEqualNode(n); }); }));
    next.forEach(function (n, i) {
      var match = old.find(function (o) { return unused.has(o) && o.isEqualNode(n); });
      if (!match && unused.has(old[i]) && !reserved.has(old[i])) match = old[i];
      if (!match) { cur.insertBefore(n, cursor); return; }
      unused.delete(match);
      if (match !== cursor) cur.insertBefore(match, cursor);
      patchHeldNode(match, n);
      cursor = (match.parentNode === cur ? match : n).nextSibling;
      while (cursor && decoration(cursor)) cursor = cursor.nextSibling;
    });
    unused.forEach(function (n) { n.remove(); });
  }
  function liveReplyKey(node) {
    if (node.hasAttribute("data-conv-turn")) return "turn:" + (node.getAttribute("data-turn-key") || node.getAttribute("data-key"));
    var seg = node.getAttribute("data-live-seg");
    if (seg !== null) return "seg:" + seg;
    if (node.classList.contains("held") && node.hasAttribute("data-entry")) return "held:" + node.getAttribute("data-entry");
    if (node.classList.contains("sentdata")) return "sent";
    return null;
  }
  // The composer owns optimistic bubbles until a snapshot includes their ID.
  function clientOutboxNode(node) {
    return typeof outbox !== "undefined" && outbox.some(function (m) { return m.el === node; });
  }
  function patchLiveReply(cur, fresh) {
    if (!cur || !fresh) return false;
    var incoming = Array.from(fresh.children), byKey = new Map(), steeredFrom = new Set();
    incoming.forEach(function (node) {
      var key = liveReplyKey(node);
      if (key !== null) byKey.set(key, node);
      var sf = node.getAttribute && node.getAttribute("data-steered-from");
      if (sf) steeredFrom.add(sf);
    });
    var sameReply = byKey.get("seg:0")?.getAttribute("data-live-start") ===
      cur.querySelector('[data-live-seg="0"]')?.getAttribute("data-live-start");
    var kept = new Map();
    Array.from(cur.children).forEach(function (node) {
      if (node.hasAttribute("data-edge-anchor")) return;
      var key = liveReplyKey(node);
      var id = key && key.indexOf("held:") === 0 ? key.slice(5) : "";
      if (id && steeredFrom.has(id) && clientOutboxNode(node)) {
        var pending = outbox.find(function (m) { return m.el === node; });
        if (pending) { pending.el = null; outboxDrop(pending); }
        node.remove();
      } else if (byKey.has(key) && (sameReply || !node.hasAttribute("data-live-seg")) && (key !== "sent" || node.isEqualNode(byKey.get(key)))) kept.set(key, node);
      else if (!clientOutboxNode(node) || byKey.has(key)) node.remove();
    });
    var cursor = cur.firstElementChild;
    incoming.forEach(function (node) {
      var live = kept.get(liveReplyKey(node));
      if (!live) { cur.insertBefore(node, cursor); return; }
      if (node.hasAttribute("data-live-seg")) patchLiveBubble(live, node);
      else {
        patchHeldNode(live, node);
        if (clientOutboxNode(live)) {
          var pending = outbox.find(function (m) { return m.el === live; });
          pending.el = null;
          outboxDrop(pending);
        }
      }
      // Keep the sibling anchor adjacent when the keyed turn stays in place.
      if (cursor && cursor.hasAttribute("data-edge-anchor") && cursor.nextElementSibling === live) cursor = live;
      if (live !== cursor) cur.insertBefore(live, cursor);
      cursor = live.nextElementSibling;
    });
    Array.from(cur.attributes).forEach(function (attr) {
      if (!fresh.hasAttribute(attr.name)) cur.removeAttribute(attr.name);
    });
    Array.from(fresh.attributes).forEach(function (attr) {
      if (cur.getAttribute(attr.name) !== attr.value) cur.setAttribute(attr.name, attr.value);
    });
    return true;
  }
  function swapConvLive(el, html) {
    var store = liveCallStore(), updated = [], oldTurn = el.querySelector ? el.querySelector("details.d-turn-live") : null;
    var src = typeof frag === "function" ? frag(html) : null;
    if (!src) { el.innerHTML = html; restoreOpen(el); fmtTimes(el); if (typeof sweepOutImgs === "function") sweepOutImgs(el); return; }
    var clive = src.querySelector ? src.querySelector(".clive") : null;
    var newTurn = src.querySelector ? src.querySelector("details.d-turn-live") : null;
    if (newTurn) {
      if (typeof wbFoldCarryLive === "function") wbFoldCarryLive(oldTurn, newTurn);
      graftLiveCalls(el, newTurn, updated);
      var collapse = wbUpdateCollapse(newTurn, store, !!clive && clive.getAttribute("data-phase") === "tool");
      if (oldTurn && oldTurn.open && !collapse) preserveTurnOpen(newTurn, true);
    } else store.wbSeen = Object.create(null);
    if (oldTurn) {
      var leftovers = el.querySelectorAll ? el.querySelectorAll("details.au-call-details[data-key]") : [];
      for (var i = 0; i < leftovers.length; i++) {
        var d = leftovers[i], items = childByClass(d, "conv-audit-items");
        if (d.open || d.hasAttribute("data-au-preview") || d.hasAttribute("data-au-out-pending") ||
            d.hasAttribute("data-au-out-inflight") || (items && items.children && items.children.length)) liveCallStashPut(d.getAttribute("data-key"), d);
      }
    }
    if (!patchLiveReply(el.querySelector && el.querySelector(".clive"), clive)) {
      el.textContent = ""; el.appendChild(src);
    }
    restoreOpen(el); fmtTimes(el); if (typeof sweepOutImgs === "function") sweepOutImgs(el);
    flushCallDetailsUpdated(updated);
  }
  // mergeEntries inserts each node of src whose name box lacks at its sorted
  // place and returns inserted/replaced nodes, in order. Existing entries
  // stay put unless their mail-wake presentation changes: a hidden mail
  // marker must replace its row (and restore it when the association expires).
  function mergeEntries(box, src, changed) {
    var added = [], updated = [], liveReg = typeof region === "function" ? region("convlive") : null;
    var liveTurn = liveReg && liveReg.querySelector ? liveReg.querySelector("details.d-turn-live") : null, store = liveCallStore();
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convo", "mergeEntries") : null;
    try {
      var have = entryKeys(box);
      Array.prototype.slice.call(src.children).forEach(function (n) {
        var k = n.getAttribute("data-entry");
        if (!k) return;
        n = dedupTurn(box, have, n, k);
        var old = have[k], isTurn = n.tagName === "DETAILS" && n.hasAttribute("data-conv-turn");
        var isLiveHandoff = isTurn && !n.classList.contains("d-turn-live") && (!old || old.tagName !== "DETAILS" || !old.hasAttribute("data-conv-turn"));
        if (old) {
          // Full refreshes may cross a renderer upgrade without a keyed baseline.
          // Replace a literal reply once; preserve mounted/lazy frames thereafter.
          var missingView = n.querySelector(".doc-frame") && !old.querySelector(".doc-frame");
          if (!missingView && !(changed && changed[k]) &&
              old.getAttribute("data-mail-wake") === n.getAttribute("data-mail-wake") &&
              old.getAttribute("data-turn-absorbed") === n.getAttribute("data-turn-absorbed") &&
              old.getAttribute("data-turn-live-absorbed") === n.getAttribute("data-turn-live-absorbed") &&
              old.getAttribute("data-conv-turn") === n.getAttribute("data-conv-turn") &&
              old.getAttribute("data-turn-rev") === n.getAttribute("data-turn-rev")) return;
          var g = graftLiveCalls(old, n, updated, isLiveHandoff ? liveTurn : null);
          if (isTurn && old.open) preserveTurnOpen(n, true);
          else if (isLiveHandoff && (g.grafted > 0 || (old.hasAttribute && old.hasAttribute("data-turn-live-absorbed")))) applyHandoffOpen(store);
          box.replaceChild(n, old);
        } else {
          // New entries are usually the newest (live) or the oldest (history),
          // so walk back from the end strictly over [data-entry] siblings.
          var c = box.lastElementChild;
          while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.previousElementSibling;
          while (c && c.getAttribute("data-entry") > k) {
            var prev = c.previousElementSibling;
            while (prev && (!prev.getAttribute || !prev.getAttribute("data-entry"))) prev = prev.previousElementSibling;
            c = prev;
          }
          var nextSib = c ? c.nextSibling : box.firstChild;
          var gNew = isLiveHandoff ? graftLiveCalls(null, n, updated, liveTurn) : { grafted: 0 };
          if (isLiveHandoff && (gNew.grafted > 0 || (typeof convoSwapping === "number" && convoSwapping > 0 && !nextSib))) applyHandoffOpen(store);
          box.insertBefore(n, nextSib);
        }
        have[k] = n; added.push(n); restoreOpen(n); fmtTimes(n);
        // Register finished reply frames at insertion, including an empty-band boot.
        if (typeof convoFramesSync === "function") convoFramesSync();
        if (typeof convoFrameScan === "function") convoFrameScan(n);
        if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(n);
      });
      flushCallDetailsUpdated(updated);
      return added;
    } finally {
      if (jTok) WsJank.end(jTok, { count: added.length });
    }
  }
  // gapped reports a newest window (nbox) that does not reach what box
  // holds: its oldest entry is newer than box's newest, so entries between
  // them, missed while a stream was down, are in neither.
  function gapped(box, nbox) {
    var last = box && box.lastElementChild;
    while (last && (!last.getAttribute || !last.getAttribute("data-entry"))) last = last.previousElementSibling;
    var first = nbox && nbox.firstElementChild;
    while (first && (!first.getAttribute || !first.getAttribute("data-entry"))) first = first.nextSibling;
    return !!(last && first && first.getAttribute("data-entry") > last.getAttribute("data-entry"));
  }
  // ENTRY_CAP bounds a conversation box while the user keeps it at the
  // bottom: three of the server's newest windows (its ring size, 50).
  // evictEntries drops the oldest entries past it and reports whether it
  // dropped any, removing any preceding non-entry nodes before the new oldest entry.
  var ENTRY_CAP = 150;
  function evictEntries(box) {
    var keys = entryKeys(box), n = Object.keys(keys).length - ENTRY_CAP;
    if (n <= 0) return false;
    for (; n > 0; n--) {
      var c = box.firstElementChild;
      while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.nextSibling;
      if (!c) break;
      while (c.previousElementSibling) box.removeChild(c.previousElementSibling);
      delete keys[c.getAttribute("data-entry")];
      box.removeChild(c);
    }
    var oldest = box.firstElementChild;
    while (oldest && (!oldest.getAttribute || !oldest.getAttribute("data-entry"))) oldest = oldest.nextSibling;
    if (oldest) {
      while (oldest.previousElementSibling) box.removeChild(oldest.previousElementSibling);
    }
    return true;
  }
  // Canonical transport inputs never come from the formatted, history-extended
  // live DOM. A full event establishes the shell and newest window; a delta
  // must prove the same order and replace only complete single keyed rows.
  var ENTRY_SLOT = /<!--ws-entry-row-(\d+)-->/g;
  function entryInputFull(html) {
    if (typeof html !== "string" || html.indexOf("<!--ws-entry-row-") >= 0) return null;
    var src = frag(html), boxes = src.querySelectorAll(".centries");
    if (boxes.length !== 1) return null;
    var box = boxes[0], rows = Object.create(null), order = [];
    if (Array.from(box.childNodes).some(function (n) { return n.nodeType !== 1 && (n.nodeType !== 3 || n.textContent.trim()); })) return null;
    if (Array.from(box.children).some(function (n) {
      var key = n.getAttribute("data-entry");
      if (!key || rows[key]) return true;
      rows[key] = { html: n.outerHTML }; order.push(key);
      n.replaceWith(doc.createComment("ws-entry-row-" + (order.length - 1)));
      return false;
    })) return null;
    var holder = doc.createElement("div"); holder.appendChild(src);
    return { shell: holder.innerHTML, order: order, rows: rows };
  }
  function entryRowNode(html, key) {
    if (typeof html !== "string" || html.indexOf("<!--ws-entry-row-") >= 0) return null;
    var src = frag(html), n = src.firstElementChild;
    return src.childNodes.length === 1 && n && n.getAttribute("data-entry") === key && !n.matches(".centries") && !n.querySelector(".centries") ? n : null;
  }
  function entryInputPatch(base, ev) { return keyedInputPatch(base, ev, entryRowNode); }
  function entryInputHTML(input) { return keyedInputHTML(input, ENTRY_SLOT); }

  // mergeEntriesRegion applies an entries region event: the title bar (its
  // counts and model-history source) is synced, and the entries are merged. A window
  // past a gap starts the box over; a box at the bottom (pin) sheds its oldest
  // entries past the cap. Either way the older history is loaded again from
  // what the box then holds.
  function mergeEntriesRegion(el, html, pin, previous) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convo", "mergeEntriesRegion") : null;
    try {
      var next = typeof html === "string" ? null : html, box = entriesBox(), changed = Object.create(null);
      // Without a rendered baseline, the differing full's same-key rows may
      // have changed since page render (or an unparseable full). The swap owner
      // already bypasses this merge for equal hashes, preserving no-remount.
      if (next) next.order.forEach(function (key) {
        if (!previous || (previous.rows[key] && previous.rows[key].html !== next.rows[key].html)) changed[key] = true;
      });
      if (box && next && previous && next.shell === previous.shell && keyedSame(next.order, previous.order)) {
        var incoming = doc.createElement("div"), have = entryKeys(box), floor = entryFloor(box);
        next.order.forEach(function (key) {
          if ((!have[key] || changed[key]) && !underFloor(key, next.rows[key].html, floor)) incoming.appendChild(entryRowNode(next.rows[key].html, key));
        });
        var inserted = mergeEntries(box, incoming, changed);
        inserted.forEach(sweepOutImgs); mermaid(inserted); math(inserted);
        if (pin && evictEntries(box)) histReset();
        var oldestA = firstEntryEl(box);
        emitAuditEvent("ws-entries-merged", { oldestAt: oldestA ? (oldestA.getAttribute("data-at") || "") : "", empty: !oldestA });
        return;
      }
      html = next ? entryInputHTML(next) : html;
      var src = frag(html), head = el.querySelector(".thead"), nhead = src.querySelector(".thead");
      var nbox = src.querySelector(".centries");
      if (!box || !nbox) {
        el.innerHTML = html; restoreOpen(el); fmtTimes(el); sweepOutImgs(el); mermaid(el); math(el); if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(el); histReset();
        var freshBox = entriesBox(), freshOld = firstEntryEl(freshBox);
        emitAuditEvent("ws-entries-merged", { oldestAt: freshOld ? (freshOld.getAttribute("data-at") || "") : "", empty: !freshOld });
        return;
      }
      if (head && nhead) { head.parentNode.replaceChild(nhead, head); fmtTimes(nhead); }
      if (gapped(box, nbox)) { resetEntries(box); histReset(); }
      var floor = entryFloor(box);
      if (floor) Array.prototype.slice.call(nbox.children).forEach(function (n) { var k = n.getAttribute("data-entry"); if (k && underFloor(k, n, floor)) nbox.removeChild(n); });
      var added = mergeEntries(box, nbox, changed);
      added.forEach(sweepOutImgs);
      mermaid(added);
      math(added);
      if (pin && evictEntries(box)) histReset();
      var oldestB = firstEntryEl(box);
      emitAuditEvent("ws-entries-merged", { oldestAt: oldestB ? (oldestB.getAttribute("data-at") || "") : "", empty: !oldestB });
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }

  // Model history is a click-only popover sourced by the entries title bar.
  // The popover lives outside the swapped region; syncChead calls
  // modelHistorySync after each entries refresh so an open popover keeps its
  // state while its source and anchor are replaced.
  var modelHistoryPop = null, modelHistoryOpen = false;
  function modelHistoryTrigger() { return doc.querySelector(".modelhistory-trigger"); }
  function modelHistorySource(btn) {
    return btn && btn.parentNode && btn.parentNode.querySelector("template.modelhistory-source");
  }
  function modelHistoryPlace() {
    var btn = modelHistoryTrigger();
    if (!modelHistoryPop || modelHistoryPop.hidden || !btn || !window.WsRail) return;
    var a = btn.getBoundingClientRect();
    var at = window.WsRail.popPlace(a, modelHistoryPop.offsetWidth, modelHistoryPop.offsetHeight,
      root.clientWidth || window.innerWidth, root.clientHeight || window.innerHeight);
    modelHistoryPop.style.top = at.top + "px";
    modelHistoryPop.style.left = at.left + "px";
  }
  function modelHistoryClose(refocus) {
    modelHistoryOpen = false;
    if (modelHistoryPop) modelHistoryPop.hidden = true;
    var btn = modelHistoryTrigger();
    if (btn) {
      btn.setAttribute("aria-expanded", "false");
      if (refocus) btn.focus();
    }
  }
  function modelHistorySync() {
    var btn = modelHistoryTrigger(), src = modelHistorySource(btn);
    if (!btn || !src) {
      if (modelHistoryPop) modelHistoryPop.hidden = true;
      return;
    }
    btn.setAttribute("aria-expanded", String(!!modelHistoryOpen));
    if (!modelHistoryOpen) return;
    if (!modelHistoryPop) {
      modelHistoryPop = doc.createElement("div");
      modelHistoryPop.id = "modelhistory-popover";
      modelHistoryPop.className = "rpop modelhistory-popover";
      modelHistoryPop.setAttribute("role", "dialog");
      modelHistoryPop.setAttribute("aria-label", btn.getAttribute("aria-label") || "");
      doc.body.appendChild(modelHistoryPop);
    }
    modelHistoryPop.innerHTML = src.innerHTML;
    modelHistoryPop.hidden = false;
    fmtTimes(modelHistoryPop);
    modelHistoryPlace();
  }
  function modelHistoryToggle(btn) {
    if (modelHistoryOpen) { modelHistoryClose(true); return; }
    modelHistoryOpen = true;
    btn.setAttribute("aria-expanded", "true");
    modelHistorySync();
  }
  doc.addEventListener("click", function (e) {
    var btn = e.target && e.target.closest && e.target.closest(".modelhistory-trigger");
    if (btn) { e.preventDefault(); modelHistoryToggle(btn); return; }
    if (modelHistoryOpen && (!modelHistoryPop || !modelHistoryPop.contains(e.target))) modelHistoryClose(false);
  }, true);
  window.addEventListener("keydown", function (e) {
    if (e.key !== "Escape" || !modelHistoryOpen) return;
    e.preventDefault();
    e.stopPropagation();
    modelHistoryClose(true);
  }, true);
  window.addEventListener("resize", modelHistoryPlace);
  doc.addEventListener("scroll", modelHistoryPlace, true);
  if (typeof onSessionReset === "function") onSessionReset(function () {
    modelHistoryClose(false);
    if (modelHistoryPop) modelHistoryPop.textContent = "";
  });

