  // Keep fetched previews and reader disclosure state when a live call flushes.
  function callSummary(d) {
    var s = d.firstElementChild;
    return s && s.tagName === "SUMMARY" ? s : null;
  }
  function childByClass(el, cls) {
    for (var c = el.firstElementChild; c; c = c.nextElementSibling) if (c.classList && c.classList.contains(cls)) return c;
    return null;
  }
  function liveCallStore() { var h = typeof doc !== "undefined" && doc ? doc : globalThis; return h._wsLiveCallStore || (h._wsLiveCallStore = { map: Object.create(null), order: [] }); }
  function liveCallStashPut(k, d) {
    if (!k || !d) return;
    var s = liveCallStore(); if (!s.map[k]) s.order.push(k); s.map[k] = d;
    // Pending output markers alone must not evict a reader's open preview.
    // One complete live snapshot names at most 5 batches * 32 calls. Keep
    // that full handoff, including a snapshot with more than 64 open calls.
    while (s.order.length > 160) {
      var victim = s.order[0], priority = liveCallPriority(s.map[victim]);
      for (var i = 1; i < s.order.length; i++) {
        var next = liveCallPriority(s.map[s.order[i]]);
        if (next < priority) { victim = s.order[i]; priority = next; }
      }
      delete s.map[victim]; s.order.splice(s.order.indexOf(victim), 1);
    }
  }
  function liveCallPriority(d) {
    var items = childByClass(d, "conv-audit-items");
    return d.open ? 3 : d.hasAttribute("data-au-preview") || (items && items.children.length) ? 2 : 1;
  }
  // Read the bounded mounted entry window, rather than retaining an unbounded
  // tombstone set. Persisted calls win even when a later live SSE is stale.
  function suppressPersistedLiveCalls(fresh) {
    var entries = typeof region === "function" ? region("entries") : null;
    var byKey = Object.create(null);
    collectCallDetails(entries, byKey);
    var calls = fresh && fresh.querySelectorAll ? fresh.querySelectorAll("details.au-call-details[data-key]") : [];
    for (var i = 0; i < calls.length; i++) {
      var d = calls[i];
      if (!byKey[d.getAttribute("data-key")]) continue;
      var row = d.parentNode;
      if (row && row.tagName === "LI") row.remove();
      else d.remove();
    }
  }
  function pruneEmptyLiveGroups(root) {
    var heads = root && root.querySelectorAll ? root.querySelectorAll(".au-do-head[data-do-group]") : [];
    for (var i = 0; i < heads.length; i++) {
      var head = heads[i], row = head.parentNode, list = row && row.parentNode;
      if (!list) continue;
      var children = list.querySelectorAll(".au-do-child[data-do-id]"), keep = false;
      for (var j = 0; j < children.length; j++) {
        if (children[j].getAttribute("data-do-id") === head.getAttribute("data-do-group")) { keep = true; break; }
      }
      if (!keep) row.remove();
    }
  }
  function liveCallStashTake(k) {
    var s = liveCallStore(), d = s.map[k] || null;
    if (d) { delete s.map[k]; var i = s.order.indexOf(k); if (i >= 0) s.order.splice(i, 1); }
    return d;
  }
  function flushCallDetailsUpdated(updated) { for (var i = 0; updated && i < updated.length; i++) emitAuditEvent(updated[i].synced ? "ws-call-summary-synced" : "ws-call-details-updated", updated[i]); }
  function collectCallDetails(root, byKey) {
    var list = root && root.querySelectorAll ? root.querySelectorAll("details.au-call-details[data-key]") : [];
    for (var i = 0; i < list.length; i++) { var k = list[i].getAttribute("data-key"); if (!byKey[k]) byKey[k] = list[i]; }
  }
  // A hydrated token cell keeps its node and tooltip. Only a server estimate not
  // seen before (a call that completed) replaces the text, in the labeled form.
  function syncHydratedTok(o, f) {
    var next = f.textContent.trim();
    if (!next) return false;
    var seen = o.getAttribute("data-au-ssr-seen");
    var known = o.getAttribute("data-au-ssr-tok") || (o.textContent.match(/[+-]?\d+(\.\d+)?[kM]?/) || [""])[0];
    o.setAttribute("data-au-ssr-seen", next);
    if (next === known || next === seen) return false;
    var audit = typeof window !== "undefined" && window.WsAudit;
    o.textContent = audit && typeof audit.formatEstLabel === "function" ? audit.formatEstLabel(next) : "~" + next + " est.";
    o.setAttribute("data-au-ssr-tok", next);
    return true;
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
        if (sel === ".au-tok") { if (syncHydratedTok(o, f)) changed = true; return; }
        if (sel === ".au-dur" && o.textContent.trim() && !f.textContent.trim()) return;
      }
      o.parentNode.replaceChild(f, o); changed = true;
    });
    return changed;
  }
  function syncCallDetails(cur, fresh, updated, completed) {
    var cs = callSummary(cur), fs = callSummary(fresh);
    if (!cs || !fs) return;
    function settled() { return cs.classList.contains("au-done") || cs.classList.contains("au-fail"); }
    function tokText() { var t = cs.querySelector(".au-tok"); return t ? t.textContent : ""; }
    var wasSettled = settled(), wasTok = tokText();
    var changed = syncCallSummary(cs, fs);
    var justDone = !wasSettled && settled(), tokChanged = tokText() !== wasTok;
    if (cs.hasAttribute("data-au-hydrated") && (justDone || tokChanged) && updated) updated.push({ el: cur, completed: justDone, tokChanged: tokChanged, synced: true });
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
    var turnCompleted = !!(n.classList.contains("au-tools") && n.hasAttribute("data-entry") && n.getAttribute("data-key") !== "tools-live");
    for (var i = 0; i < fresh.length; i++) {
      var f = fresh[i], k = f.getAttribute("data-key"), cur = byKey[k] || liveCallStashTake(k);
      if (!cur || cur === f) continue;
      delete byKey[k]; liveCallStashTake(k);
      syncCallDetails(cur, f, updated, turnCompleted);
      var previous = cur.parentNode;
      f.parentNode.replaceChild(cur, f);
      if (previous && previous.tagName === "LI" && !previous.children.length) previous.remove();
      res.grafted++;
    }
    pruneEmptyLiveGroups(extra);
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
        cur.getAttribute("data-key") !== fresh.getAttribute("data-key")) {
      cur.parentNode.replaceChild(fresh, cur); return;
    }
    Array.from(cur.attributes).forEach(function (a) {
      if (!fresh.hasAttribute(a.name)) cur.removeAttribute(a.name);
    });
    Array.from(fresh.attributes).forEach(function (a) {
      if (cur.getAttribute(a.name) !== a.value) cur.setAttribute(a.name, a.value);
    });
    var old = Array.from(cur.childNodes), next = Array.from(fresh.childNodes);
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
    });
    unused.forEach(function (n) { n.remove(); });
  }
  function liveReplyKey(node) {
    if (node.classList.contains("au-tools") && node.getAttribute("data-key") === "tools-live") return "tools-live";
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
    var updated = [], oldTurn = el.querySelector ? el.querySelector(".au-tools[data-key=\"tools-live\"]") : null;
    var src = typeof frag === "function" ? frag(html) : null;
    if (!src) { el.innerHTML = html; restoreOpen(el); fmtTimes(el); if (typeof sweepOutImgs === "function") sweepOutImgs(el); return; }
    var clive = src.querySelector ? src.querySelector(".clive") : null;
    var newTurn = src.querySelector ? src.querySelector(".au-tools[data-key=\"tools-live\"]") : null;
    suppressPersistedLiveCalls(newTurn);
    pruneEmptyLiveGroups(newTurn);
    if (newTurn) graftLiveCalls(el, newTurn, updated);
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
    var liveTurn = liveReg && liveReg.querySelector ? liveReg.querySelector(".au-tools[data-key=\"tools-live\"]") : null;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convo", "mergeEntries") : null;
    try {
      var have = entryKeys(box);
      convoWBIndex(box);
      Array.prototype.slice.call(src.children).forEach(function (n) {
        var k = n.getAttribute("data-entry");
        if (!k) return;
        var old = have[k], isLiveHandoff = n.classList.contains("au-tools") && n.hasAttribute("data-entry");
        if (old && old.wsRange) old = convoIsolate(box, old, k) || old;
        if (old) {
          // Full refreshes may cross a renderer upgrade without a keyed baseline.
          // Replace a literal reply once; preserve mounted/lazy frames thereafter.
          var missingView = n.querySelector(".doc-frame") && !old.querySelector(".doc-frame");
          if (!convoEntrySpacer(old) && !missingView && !(changed && changed[k]) &&
              old.getAttribute("data-mail-wake") === n.getAttribute("data-mail-wake")) return;
          graftLiveCalls(old, n, updated, isLiveHandoff ? liveTurn : null);
          convoWBRemove(box, old);
          box.replaceChild(n, old);
          if (old.wsRange) convoSpacers.delete(old);
          if (convoEntryHTML) convoEntryHTML.delete(k);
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
          // A range spacer spanning k splits so n lands between its halves.
          if (c && c.wsRange && c.getAttribute("data-last") > k) c = convoSplit(box, c, convoBound(c.wsRange.items, k))[0];
          var nextSib = c ? c.nextSibling : box.firstChild;
          if (isLiveHandoff) graftLiveCalls(null, n, updated, liveTurn);
          box.insertBefore(n, nextSib);
        }
        have[k] = n; convoWBPut(box, n); added.push(n); restoreOpen(n); fmtTimes(n);
        // Register finished reply frames at insertion, including an empty-band boot.
        if (typeof convoFramesSync === "function") convoFramesSync();
        if (typeof convoFrameScan === "function") convoFrameScan(n);
        if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(n);
        hydrateRestoreBundles(n);
      });
      syncPairedToolRows(box);
      flushCallDetailsUpdated(updated);
      if (added.length) convoDateScan = true;
      if (box === entriesBox()) queueConvoResidency(box);
      return added;
    } finally {
      if (jTok) WsJank.end(jTok, { count: added.length });
    }
  }
  // gapped reports a newest window (nbox) that does not reach what box
  // holds: its oldest entry is newer than box's newest, so entries between
  // them, missed while a stream was down, are in neither.
  function gapped(box, nbox) {
    var first = firstEntryEl(nbox);
    return gappedKey(box, first && first.getAttribute("data-entry"));
  }
  function gappedKey(box, oldest) {
    var last = lastEntryEl(box);
    return !!(last && oldest && oldest > (last.getAttribute("data-last") || last.getAttribute("data-entry")));
  }

