;(function () {
  // Open-question pill and topic-header ask breakdown. Items awaiting the user
  // (open policy, ack, check) scrolled out of the board's scroll area show a
  // floating pill at that edge, split into still-open items, daemon-held items,
  // and items already answered (the form holds a reply, or the dashboard marked
  // one sent or held). Each topic's .tophead .tbar mirrors the policy+check
  // open/answered/held split, and the tab title carries the still-open total.
  // The dashboard re-runs this after every board swap, so it tears down what
  // the previous run attached.
  var d = document;
  if (!window.IntersectionObserver) return;
  var host = d.getElementById("bcol") || d.querySelector(".wrap");
  var sessionID = d.documentElement && d.documentElement.getAttribute ?
    (d.documentElement.getAttribute("data-rid") || d.documentElement.getAttribute("data-wb-reply") || "") : "";
  var st = window.wbPill || (window.wbPill = {});
  if (!host) {
    if (st.host && st.host.isConnected === false && st.off) st.off();
    return;
  }
  if (st.host && (st.host !== host || st.sessionID !== sessionID)) {
    if (st.off) st.off();
  } else if (st.host === host && st.sessionID === sessionID && st.refresh) {
    st.refresh();
    return;
  } else if (st.off) st.off();
  st.host = host;
  st.sessionID = sessionID;

  var ASK_SELECTOR = '.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])';
  var items = Array.prototype.slice.call(d.querySelectorAll(ASK_SELECTOR));

  function itemKey(el) {
    if (!el || !el.getAttribute) return "";
    return el.getAttribute("data-id") || el.getAttribute("id") || "";
  }

  // An item's draft state, read from the same form controls form.js builds
  // the reply from: a pick, a ticked ack, or a non-empty note is a reply
  // segment ("responded"); a note alone also counts as "noted". Item fields
  // keep their class attribute, so each control is selected by what a field
  // cannot carry (a data-* attribute, a textarea or label element), as
  // form.js does.
  function noted(el) {
    return !!(window.WsBoardNotes && window.WsBoardNotes.has("item:" + el.getAttribute("data-id")));
  }
  function responded(el) {
    var box = el.querySelector("label.ack > input, label.ck > input");
    return !!(el.querySelector('.opt[data-opt][aria-pressed="true"]') || (box && box.checked) || el.hasAttribute("data-no") || noted(el));
  }
  // The dashboard marks an item it already sent, or holds, a reply for with
  // sent-sent / sent-held; that item is no longer open either.
  function answered(el) {
    return responded(el) || el.classList.contains("sent-sent") || el.classList.contains("sent-held");
  }
  function folded(el, topic) {
    for (var p = el.parentElement || el.parentNode; p && p !== topic; p = p.parentElement || p.parentNode) {
      var tag = (p.tagName || p.tag || "").toUpperCase();
      if (tag === "DETAILS" && (typeof p.open === "boolean" ? !p.open : !(p.hasAttribute && p.hasAttribute("open")))) return true;
    }
    return false;
  }

  function sessionReplyId() {
    var html = d.documentElement;
    if (!html || !html.getAttribute) return "";
    return html.getAttribute("data-rid") || html.getAttribute("data-wb-reply") || "";
  }
  function holdRouteURL() {
    var rid = sessionReplyId();
    return rid ? "/s/" + encodeURIComponent(rid) + "/board/hold" : "";
  }
  function holdBatchRouteURL() {
    var u = holdRouteURL();
    return u ? u.replace(/\/board\/hold$/, "/board/holds") : "";
  }
  function normItemId(k) {
    var s = String(k || "").trim();
    if (/^item-([0-9]+)$/.test(s)) s = s.slice(5);
    if (/^[0-9]+$/.test(s)) return String(parseInt(s, 10));
    return s;
  }
  var currentRid = sessionReplyId();
  if (st._holdRid !== currentRid) {
    st._holdRid = currentRid;
    st.held = {};
    st._holdPending = {};
    st._holdDraftCleared = {};
    st._holdItemSeq = {};
    st._holdSeq = 0;
    st._holdAppliedSeq = 0;
  }
  var heldMap = st.held || (st.held = {});
  var holdPending = st._holdPending || (st._holdPending = {});
  var holdDraftCleared = st._holdDraftCleared || (st._holdDraftCleared = {});
  var holdItemSeq = st._holdItemSeq || (st._holdItemSeq = {});
  var bulkHoldListeners = st._bulkHoldListeners || (st._bulkHoldListeners = []);
  function notifyBulkHold() {
    bulkHoldListeners.slice().forEach(function (fn) {
      try { fn(); } catch (e) {}
    });
  }
  function onBulkHoldState(fn) {
    if (typeof fn !== "function") return function () {};
    if (bulkHoldListeners.indexOf(fn) < 0) bulkHoldListeners.push(fn);
    return function () {
      var i = bulkHoldListeners.indexOf(fn);
      if (i >= 0) bulkHoldListeners.splice(i, 1);
    };
  }
  function scanRoots() {
    var boardEl = d.getElementById ? d.getElementById("r-board") : null;
    var galEl = d.getElementById ? d.getElementById("bgal") : null;
    var roots = [];
    if (boardEl) roots.push(boardEl);
    if (galEl) roots.push(galEl);
    if (!roots.length) roots.push(d);
    return roots;
  }
  function collectAskElsById() {
    var byId = {}, seen = [];
    function addEl(el) {
      if (!el || seen.indexOf(el) >= 0) return;
      seen.push(el);
      var nid = normItemId(itemKey(el));
      if (!nid) return;
      if (!byId[nid]) byId[nid] = [];
      byId[nid].push(el);
    }
    items.forEach(addEl);
    scanRoots().forEach(function (root) {
      if (!root || !root.querySelectorAll) return;
      Array.prototype.forEach.call(root.querySelectorAll(ASK_SELECTOR), addEl);
    });
    return byId;
  }
  function holdButton(el) {
    var b = el && el.querySelector ? el.querySelector(".wb-hold-toggle") : null;
    return b && b.hasAttribute && b.hasAttribute("data-wb-hold") ? b : null;
  }
  function domHeld(el) {
    if (!el || !el.classList) return false;
    if (el.classList.contains("wb-held")) return true;
    var b = holdButton(el);
    return !!(b && b.getAttribute("aria-pressed") === "true");
  }
  function syncHoldDOM(el, on) {
    var nid = normItemId(itemKey(el));
    if (nid) {
      if (on) heldMap[nid] = true;
      else delete heldMap[nid];
    }
    if (el.classList && el.classList.contains("wb-held") !== on) el.classList.toggle("wb-held", on);
    var b = holdButton(el);
    if (!b) return;
    var pressed = on ? "true" : "false";
    if (b.getAttribute("aria-pressed") !== pressed) b.setAttribute("aria-pressed", pressed);
    var tip = on ? wsT("js.pill.unhold") : wsT("js.pill.hold");
    if (b.title !== tip) b.title = tip;
    if (b.getAttribute("aria-label") !== tip) b.setAttribute("aria-label", tip);
  }
  function applyServerHeld(list, seq, scopedIDs) {
    if (!Array.isArray(list)) return;
    var set = {};
    list.forEach(function (id) {
      var nid = normItemId(id);
      if (nid) set[nid] = true;
    });
    var scoped = null;
    if (Array.isArray(scopedIDs)) {
      scoped = {};
      scopedIDs.forEach(function (id) {
        var nid = normItemId(id);
        if (nid) scoped[nid] = true;
      });
    }
    var appliedSeq = st._holdAppliedSeq || 0;
    var allowUnscoped = typeof seq !== "number" || seq >= appliedSeq;
    var byId = collectAskElsById();
    Object.keys(byId).forEach(function (nid) {
      if (!nid || holdPending[nid]) return;
      if (typeof seq === "number") {
        if ((holdItemSeq[nid] || 0) > seq) return;
        if (!allowUnscoped && (!scoped || !scoped[nid])) return;
      }
      if (!set[nid]) delete heldMap[nid];
      byId[nid].forEach(function (el) {
        syncHoldDOM(el, !!set[nid] && !answered(el));
      });
    });
    if (typeof seq === "number" && seq > appliedSeq) st._holdAppliedSeq = seq;
    syncTopicBars();
    retitle();
    redrawSoon();
  }
  function revertHold(nid, prevHeld) {
    var byId = collectAskElsById();
    if (!holdPending[nid]) {
      if (prevHeld) heldMap[nid] = true;
      else delete heldMap[nid];
      (byId[nid] || []).forEach(function (el) {
        syncHoldDOM(el, !!prevHeld && !answered(el));
      });
    }
    syncTopicBars();
    retitle();
    redrawSoon();
  }
  st._applyServerHeld = applyServerHeld;
  st._revertHold = revertHold;
  // A hold flip re-renders its topic, and page.tmpl changes only the hold
  // markers there: the item's wb-held class, its toggle's pressed state and
  // labels, the topic bar's ask chips (hidden, count) and the section's
  // data-th. holdOnly(prev, next) says two rendered topics differ in nothing
  // else, so the board swap keeps the live section (its frames stay mounted
  // and the free canvas keeps its layout) and adoptHolds takes the item
  // markers; the re-run of this script then redraws the chips.
  function holdAttrSkip(el, name) {
    if (el.classList.contains("bpc-pill-slot") && name === "data-bpc-kind") return true;
    if (el.hasAttribute("data-bpc-trigger") && (name === "data-bpc-has-note" || name === "aria-expanded")) return true;
    if (name === "data-th") return el.matches("section.topic");
    if (el.classList.contains("wb-topic-hold") && (name === "disabled" || name === "data-hold-action" || name === "aria-pressed" || name === "title" || name === "aria-label")) return true;
    if (el.hasAttribute("data-tbar-ask") && (name === "hidden" || name === "title" || name === "aria-label" || name === "data-status-count")) return true;
    return el.hasAttribute("data-wb-hold") && (name === "aria-pressed" || name === "title" || name === "aria-label");
  }
  function holdClass(el) {
    return (el.getAttribute("class") || "").split(/\s+/).filter(function (c) { return c && c !== "wb-held" && !(el.classList.contains("wb-topic-hold") && (c === "wb-hold-held" || c === "wb-hold-empty")); }).join(" ");
  }
  function holdSame(a, b) {
    if (a.nodeType !== b.nodeType) return false;
    if (a.nodeType !== 1) {
      if (a.nodeValue === b.nodeValue) return true;
      var p = a.parentNode;
      return a.nodeType === 3 && !!p && p.classList.contains("n") && !!p.parentNode && p.parentNode.hasAttribute("data-tbar-ask");
    }
    if (a.tagName !== b.tagName) return false;
    var names = {}, i;
    for (i = 0; i < a.attributes.length; i++) names[a.attributes[i].name] = true;
    for (i = 0; i < b.attributes.length; i++) names[b.attributes[i].name] = true;
    for (var name in names) {
      if (holdAttrSkip(a, name)) continue;
      if (name === "class" ? holdClass(a) !== holdClass(b) : a.getAttribute(name) !== b.getAttribute(name)) return false;
    }
    if (a.classList.contains("bpc-pill-slot")) return true;
    var ac = a.childNodes, bc = b.childNodes;
    if (ac.length !== bc.length) return false;
    for (i = 0; i < ac.length; i++) if (!holdSame(ac[i], bc[i])) return false;
    return true;
  }
  st.holdOnly = function (prev, next) { return !!(prev && next && prev.nodeType === 1 && holdSame(prev, next)); };
  st.adoptHolds = function (live, next) {
    var at = {};
    Array.prototype.forEach.call(live.querySelectorAll('[id^="item-"]'), function (el) { at[el.id] = el; });
    Array.prototype.forEach.call(next.querySelectorAll(".wb-hold-toggle[data-wb-hold]"), function (b) {
      var src = b.closest('[id^="item-"]'), el = src && at[src.id];
      if (el) syncHoldDOM(el, domHeld(src));
    });
    notifyBulkHold();
  };
  function postHold(rawId, next, prevHeld, acceptGone) {
    var nid = normItemId(rawId);
    if (!nid) return;
    var seq = ++st._holdSeq;
    var reqRid = currentRid;
    holdItemSeq[nid] = seq;
    holdPending[nid] = { seq: seq, held: !!next };
    var url = holdRouteURL();
    if (!url || typeof window.fetch !== "function") {
      delete holdPending[nid];
      return;
    }
    window.fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id: String(rawId), held: !!next })
    }).then(function (resp) {
      if (st._holdRid !== reqRid) return;
      var stillCurrent = holdPending[nid] && holdPending[nid].seq === seq;
      if (stillCurrent) delete holdPending[nid];
      if (resp && resp.ok) {
        return resp.json().then(function (data) {
          if (st._holdRid !== reqRid || st._holdSeq !== seq) return;
          if (data && Array.isArray(data.held) && st._applyServerHeld) st._applyServerHeld(data.held, seq, [nid]);
        }, function () {});
      }
      if (acceptGone && resp && (resp.status === 404 || resp.status === 409)) return;
      if (stillCurrent && !acceptGone && st._revertHold) st._revertHold(nid, prevHeld);
    }, function () {
      if (st._holdRid !== reqRid) return;
      var stillCurrent = holdPending[nid] && holdPending[nid].seq === seq;
      if (stillCurrent) {
        delete holdPending[nid];
        if (!acceptGone && st._revertHold) st._revertHold(nid, prevHeld);
      }
    });
  }
  // Sync DOM to server-rendered held state (plus any in-flight optimistic
  // toggle); when a draft or sent mark lands on a held item, clear the hold
  // once through the daemon route (404/409 treated as already cleared).
  function applyHoldDOM() {
    items.forEach(function (el) {
      var rawId = itemKey(el);
      var nid = normItemId(rawId);
      if (!nid) return;
      var pend = holdPending[nid];
      var currentlyHeld = pend ? !!pend.held : domHeld(el);
      if (answered(el)) {
        if (currentlyHeld || domHeld(el)) {
          syncHoldDOM(el, false);
          if (!holdDraftCleared[nid]) {
            holdDraftCleared[nid] = true;
            postHold(rawId, false, false, true);
          }
        }
        return;
      }
      if (pend) {
        syncHoldDOM(el, !!pend.held);
      } else {
        var on = domHeld(el);
        if (on) delete holdDraftCleared[nid];
        syncHoldDOM(el, on);
      }
    });
  }
  function held(el) {
    if (!el || answered(el)) return false;
    var nid = normItemId(itemKey(el));
    if (nid && holdPending[nid]) return !!holdPending[nid].held;
    return domHeld(el);
  }
  function isHeldExternal(el) {
    if (!el) return false;
    var nid = normItemId(itemKey(el));
    if (nid && holdPending[nid]) return !!holdPending[nid].held;
    return domHeld(el);
  }
  function isTopicAsk(el) {
    return !!(el && el.classList && (el.classList.contains("policy") || el.classList.contains("ckrow")));
  }
  function topicBarOf(topic) {
    if (!topic || !topic.querySelector) return null;
    try {
      var direct = topic.querySelector(":scope > .tophead > .tbar");
      if (direct) return direct;
    } catch (e) {}
    return topic.querySelector(".tbar");
  }
  function patchAskChip(bar, sel, count) {
    var chip = bar.querySelector(sel);
    if (!chip) return false;
    var changed = false;
    var hide = count <= 0;
    if (chip.hidden !== hide) { chip.hidden = hide; changed = true; }
    if (chip.getAttribute("data-status-count") !== String(count)) { chip.setAttribute("data-status-count", String(count)); changed = true; }
    var label = chip.getAttribute("data-status-label") + " · " + count;
    ["title", "aria-label"].forEach(function (attr) {
      if (chip.getAttribute(attr) !== label) { chip.setAttribute(attr, label); changed = true; }
    });
    return changed;
  }
  // Sync each topic's .tophead .tbar policy+check open/answered/held chips
  // and acknowledgement chips, mirroring updates to any active
  // Overview placeholder. Performs zero layout reads.
  function syncTopicBars() {
    var byTopic = new Map();
    items.forEach(function (el) {
      var ack = el.classList.contains("arow");
      if (!ack && !isTopicAsk(el)) return;
      var topic = el.closest ? el.closest("section.topic") : null;
      if (!topic) return;
      var c = byTopic.get(topic);
      if (!c) { c = { open: 0, ans: 0, held: 0, ack: 0 }; byTopic.set(topic, c); }
      if (ack) { if (!answered(el) && !held(el)) c.ack++; }
      else if (answered(el)) c.ans++;
      else if (held(el)) c.held++;
      else c.open++;
    });
    var openChanged = false;
    byTopic.forEach(function (c, topic) {
      var bar = topicBarOf(topic);
      if (!bar) return;
      var toggle = bar.querySelector(".wb-topic-hold");
      if (toggle) {
        var resume = c.open === 0 && c.held > 0;
        var key = resume ? "js.wb.topic.resume.title" : "js.wb.topic.hold.title";
        var empty = c.open + c.held === 0;
        toggle.classList.toggle("wb-hold-held", resume);
        toggle.classList.toggle("wb-hold-empty", empty);
        toggle.setAttribute("data-hold-action", empty ? "empty" : resume ? "resume" : "hold");
        toggle.disabled = empty || !!toggle._wbHoldPending;
        if (toggle.title !== wsT(key)) toggle.title = wsT(key);
        if (toggle.getAttribute("aria-label") !== toggle.title) toggle.setAttribute("aria-label", toggle.title);
        if (toggle.getAttribute("aria-pressed") !== String(resume)) toggle.setAttribute("aria-pressed", String(resume));
      }
      var polChanged = patchAskChip(bar, ".chip.policy", c.open);
      var ansChanged = patchAskChip(bar, ".chip.wb-chip-ans", c.ans);
      var heldChanged = patchAskChip(bar, ".chip.wb-chip-held", c.held);
      var ackChanged = patchAskChip(bar, ".chip.ok", c.ack);
      if (polChanged || ackChanged) openChanged = true;
      if ((polChanged || ansChanged || heldChanged || ackChanged) && window.WsOverview && window.WsOverview.syncPlaceholder) {
        window.WsOverview.syncPlaceholder(topic);
      }
    });
    if (openChanged && window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
  }
  // Held asks stay readable via whiteboard.query without triggering agent nudges.
  function isTopicRevealed(topic) {
    if (!topic) return false;
    if (topic.hasAttribute && (topic.hasAttribute("data-max") || topic.hasAttribute("data-overview-live"))) return true;
    return !!(topic.closest && topic.closest("[data-max], [data-overview-live]"));
  }
  function visibleOpenAsks() {
    var out = [], seenIDs = {}, seenTopics = [];
    scanRoots().forEach(function (root) {
      if (!root || !root.querySelectorAll) return;
      Array.prototype.forEach.call(root.querySelectorAll('section.topic[data-topic]'), function (topic) {
        if (!topic || seenTopics.indexOf(topic) >= 0) return;
        seenTopics.push(topic);
        if (topic.hidden) return;
        if (topic.hasAttribute && (topic.hasAttribute("hidden") || topic.hasAttribute("data-state-filtered"))) return;
        if (topic.getAttribute && topic.getAttribute("data-size") === "fold" && !isTopicRevealed(topic)) return;
        if (!topic.querySelectorAll) return;
        Array.prototype.forEach.call(topic.querySelectorAll(ASK_SELECTOR), function (el) {
          if (folded(el, topic) || answered(el) || held(el)) return;
          var nid = normItemId(itemKey(el));
          if (!nid || seenIDs[nid]) return;
          seenIDs[nid] = true;
          out.push({ id: nid, el: el });
        });
      });
    });
    return out;
  }
  function holdVisibleOpenAsks(ids, opts) {
    var nextHeld = !opts || opts.held !== false;
    var reqIDs = [], reqSeen = {};
    (Array.isArray(ids) ? ids : []).forEach(function (entry) {
      var nid = normItemId(entry && typeof entry === "object" ? entry.id : entry);
      if (!nid || reqSeen[nid]) return;
      reqSeen[nid] = true;
      reqIDs.push(nid);
    });
    if (!reqIDs.length) return Promise.resolve({ ok: true, changed: [], held: [] });
    var byId = collectAskElsById();
    var targetIDs = reqIDs.filter(function (nid) {
      var els = byId[nid];
      if (!els || !els.length) return false;
      if (els.some(answered)) return false;
      return els.some(function (el) { return held(el) !== nextHeld; });
    });
    if (!targetIDs.length) return Promise.resolve({ ok: true, changed: [], held: [] });

    var seq = ++st._holdSeq;
    var reqRid = currentRid;
    var snapshots = {};
    targetIDs.forEach(function (nid) {
      var els = byId[nid] || [];
      snapshots[nid] = {
        prevHeld: !!(heldMap[nid] || els.some(domHeld)),
        prevDraftCleared: !!holdDraftCleared[nid]
      };
      if (nextHeld) heldMap[nid] = true;
      else delete heldMap[nid];
      holdItemSeq[nid] = seq;
      holdPending[nid] = { seq: seq, held: nextHeld };
      delete holdDraftCleared[nid];
      els.forEach(function (el) { syncHoldDOM(el, nextHeld); });
    });
    syncTopicBars();
    retitle();
    redrawSoon();

    function rollbackBatch(err) {
      if (st._holdRid === reqRid) {
        var liveById = collectAskElsById();
        targetIDs.forEach(function (nid) {
          var pend = holdPending[nid];
          if (!pend || pend.seq !== seq) return;
          delete holdPending[nid];
          var snap = snapshots[nid] || {};
          var prev = !!snap.prevHeld;
          if (prev) heldMap[nid] = true;
          else delete heldMap[nid];
          if (snap.prevDraftCleared) holdDraftCleared[nid] = true;
          else delete holdDraftCleared[nid];
          var els = liveById[nid] || byId[nid] || [];
          els.forEach(function (el) { syncHoldDOM(el, prev && !answered(el)); });
        });
        syncTopicBars();
        retitle();
        redrawSoon();
      }
      if (opts && typeof opts.onError === "function") opts.onError(err);
      return { ok: false, error: err };
    }

    var url = holdBatchRouteURL();
    if (!url || typeof window.fetch !== "function") {
      return Promise.resolve(rollbackBatch(new Error("batch hold unavailable")));
    }
    return window.fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids: targetIDs, held: nextHeld })
    }).then(function (resp) {
      if (!resp || !resp.ok) {
        var httpErr = new Error("HTTP " + (resp ? resp.status : 0));
        httpErr.status = resp ? resp.status : 0;
        return rollbackBatch(httpErr);
      }
      return resp.json().then(function (data) {
        if (st._holdRid !== reqRid) return { ok: false, error: new Error("session changed") };
        targetIDs.forEach(function (nid) {
          if (holdPending[nid] && holdPending[nid].seq === seq) delete holdPending[nid];
        });
        if (data && Array.isArray(data.held)) {
          (st._applyServerHeld || applyServerHeld)(data.held, seq, targetIDs);
        } else {
          syncTopicBars();
          retitle();
          redrawSoon();
        }
        return {
          ok: true,
          held: (data && Array.isArray(data.held)) ? data.held : [],
          changed: (data && Array.isArray(data.changed)) ? data.changed : []
        };
      }, function (parseErr) {
        return rollbackBatch(parseErr || new Error("invalid batch hold response"));
      });
    }, function (netErr) {
      return rollbackBatch(netErr || new Error("batch hold request failed"));
    });
  }
  function toggleHold(el) {
    var rawId = itemKey(el);
    var nid = normItemId(rawId);
    if (!nid) return false;
    var wasHeld = holdPending[nid] ? !!holdPending[nid].held : domHeld(el);
    if (!wasHeld && answered(el)) return false;
    var next = !wasHeld;
    if (next) {
      heldMap[nid] = true;
      delete holdDraftCleared[nid];
    } else {
      delete heldMap[nid];
    }
    syncHoldDOM(el, next);
    postHold(rawId, next, wasHeld, !next);
    syncTopicBars();
    retitle();
    redrawSoon();
    return next;
  }

  applyHoldDOM();
  syncTopicBars();

  // The dashboard owns the document title; report the still-open total to
  // its hook when one is installed. Held items leave the open total.
  function retitle() {
    var n = items.filter(function (el) { return !answered(el) && !held(el); }).length;
    if (window.wbTitleCount) window.wbTitleCount(n);
    notifyBulkHold();
  }

  // Two zero-height sticky wrappers, first and last in the host, carry the
  // pills so showing one never moves the board. A pill is a card-coloured
  // capsule holding the edge's arrow and one button per state, in the order
  // open, held, answered, noted; show() fills their counts and hides an empty
  // one. The buttons are built once, so a redraw never drops a focused one.
  var KINDS = ["open", "held", "ans", "nt"];
  function segLabel(k) {
    return k === "open" ? wsT("js.pill.open")
      : k === "held" ? wsT("js.pill.held")
      : k === "ans" ? wsT("js.pill.answered")
      : wsT("js.pill.noted");
  }
  function segTitle(edge, k) {
    if (edge === "top") {
      return k === "open" ? wsT("js.pill.up")
        : k === "held" ? wsT("js.pill.upheld")
        : k === "ans" ? wsT("js.pill.upanswered")
        : wsT("js.pill.upnoted");
    }
    return k === "open" ? wsT("js.pill.down")
      : k === "held" ? wsT("js.pill.downheld")
      : k === "ans" ? wsT("js.pill.downanswered")
      : wsT("js.pill.downnoted");
  }
  var unread = null, unreadLabel = null, unreadDivider = null, botArrow = null, botHasQuestions = false;
  function wrapper(edge) {
    // Edge modifiers must not share the page header's bare .top class.
    var modifier = edge === "top" ? "wb-oq-top" : "wb-oq-bot";
    var w = host.querySelector(".oq-wrap." + modifier);
    if (!w) {
      w = d.createElement("div");
      w.className = "oq-wrap " + modifier;
      var p = d.createElement("div");
      p.className = "oq-pill";
      p.hidden = true;
      var arr = d.createElement(edge === "top" ? "button" : "span");
      arr.className = "oq-arr";
      if (edge === "top") {
        arr.type = "button";
        arr.title = wsT("js.board.hold.pill.title");
        arr.setAttribute("aria-label", arr.title);
      } else arr.setAttribute("aria-hidden", "true");
      arr.textContent = edge === "top" ? "↑" : "↓";
      if (edge === "top") arr.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg>';
      if (edge === "bot") {
        var unreadBtn = d.createElement("button");
        unreadBtn.type = "button";
        unreadBtn.className = "oq-unread";
        unreadBtn.title = wsT("js.convo.jump.bottom");
        unreadBtn.hidden = true;
        var uarr = d.createElement("span");
        uarr.className = "oq-unread-arr";
        uarr.setAttribute("aria-hidden", "true");
        uarr.textContent = "↓";
        unreadLabel = d.createElement("span");
        unreadLabel.className = "oq-unread-label";
        unreadBtn.appendChild(uarr);
        unreadBtn.appendChild(unreadLabel);
        unreadBtn.onclick = function () { if (st.tail) st.tail(); };
        p.appendChild(unreadBtn);
        unreadDivider = d.createElement("span");
        unreadDivider.className = "oq-div";
        unreadDivider.hidden = true;
        unreadDivider.setAttribute("aria-hidden", "true");
        p.appendChild(unreadDivider);
        unread = unreadBtn;
        botArrow = arr;
      }
      p.appendChild(arr);
      if (edge === "top") {
        var updates = d.createElement("button");
        updates.type = "button";
        updates.className = "oq-updates";
        updates.hidden = true;
        updates.title = arr.title;
        p.appendChild(updates);
        var pull = d.createElement("button");
        pull.type = "button";
        pull.className = "oq-pull";
        pull.hidden = true;
        pull.title = wsT("js.board.hold.pull");
        pull.setAttribute("aria-label", pull.title);
        pull.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4v11M7 11l5 5 5-5M5 20h14"/></svg>';
        p.appendChild(pull);
      }
      KINDS.forEach(function (k) {
        var b = d.createElement("button");
        b.type = "button";
        b.className = "oq-seg " + (k === "held" ? "wb-oq-held" : k);
        b.setAttribute("data-k", k);
        b.hidden = true;
        var label = d.createElement("span");
        label.textContent = segLabel(k);
        var n = d.createElement("span");
        n.className = "n";
        b.appendChild(label);
        b.appendChild(n);
        b.title = segTitle(edge, k);
        p.appendChild(b);
      });
      w.appendChild(p);
      if (edge === "top") host.insertBefore(w, host.firstChild); else host.appendChild(w);
    }
    return w;
  }
  var wraps = { top: wrapper("top"), bot: wrapper("bot") };
  var pills = { top: wraps.top.firstChild, bot: wraps.bot.firstChild };
  var target = { top: {}, bot: {} };

  // The new-arrival segment shares the bottom capsule with the question
  // segments. The viewport publishes a scalar, so a count change updates the
  // segment and capsule visibility without reading layout, then schedules one
  // redraw so the capsule width and segment counts reconcile together.
  function syncUnread() {
    if (!unread) return;
    var on = st.unread > 0;
    if (unread.hidden !== !on) unread.hidden = !on;
    if (on) {
      var label = wsT("js.pill.unread_arrivals", st.unread);
      if (unreadLabel.textContent !== label) unreadLabel.textContent = label;
      var aria = label + " · " + unread.title;
      if (unread.getAttribute("aria-label") !== aria) unread.setAttribute("aria-label", aria);
    }
    var separated = on && botHasQuestions;
    if (unreadDivider.hidden !== !separated) unreadDivider.hidden = !separated;
    if (botArrow && botArrow.hidden !== on) botArrow.hidden = on;
  }
  st.showUnread = function () {
    syncUnread();
    var hide = !botHasQuestions && !(st.unread > 0);
    if (pills.bot.hidden !== hide) pills.bot.hidden = hide;
    redrawSoon();
  };
  st.showUnread();
  function clearUnread() {
    if (unread) unread.onclick = null;
    st.showUnread = null;
    st.unread = 0;
  }

  // The host is the scroll root when it scrolls on its own (the dashboard's
  // board column); otherwise the window scrolls.
  var setupRedraw = null;
  function redrawSoon() { if (setupRedraw) setupRedraw(); }
  var setupCancelled = false;
  st.off = function () {
    setupCancelled = true;
    clearUnread();
    [wraps.top, wraps.bot].forEach(function (w) { if (w.parentNode) w.parentNode.removeChild(w); });
  };
  function setup() {
    if (setupCancelled) return;
  var root = /auto|scroll/.test(getComputedStyle(host).overflowY) ? host : null;
  // Observers only invalidate the display; they are not the pending-item
  // inventory. Their reports can describe layout before a frame height (or
  // a scroll compensation) landed. Mixing that snapshot with current topic
  // rects made static counts depend on observer delivery order.
  var positions = new Set();
  function rebuildPositions() {
    positions.clear();
    items.forEach(function (el) { positions.add(el.closest("section.topic") || el); });
  }
  rebuildPositions();

  // list is ordered top to bottom; the nearest item at the top edge is the
  // last one, at the bottom edge the first. Each segment jumps to the nearest
  // item of its own state: still open, locally held, answered, or answered
  // with a note (noted items are a subset of the answered ones).
  function atTop() { return (root ? root.scrollTop : window.scrollY) <= 4; }
  function show(edge, list, width, home, goal) {
    var p = pills[edge], pending = edge === "top" && st.pending > 0;
    if (edge === "bot") botHasQuestions = list.length > 0;
    var unreadOn = edge === "bot" && st.unread > 0;
    // The top capsule has nothing to offer at the very top with no board
    // update pending (no item above either); a latched change keeps it.
    var hide = edge === "top" ? !pending && !list.length && home : !list.length && !unreadOn;
    var label = pending ? wsT("js.board.hold.pill") + " " + st.pending : "";
    var groups = { open: [], held: [], ans: [], nt: [] };
    list.forEach(function (el) {
      if (answered(el)) {
        groups.ans.push(el);
        if (noted(el)) groups.nt.push(el);
        return;
      }
      if (held(el)) { groups.held.push(el); return; }
      groups.open.push(el);
    });
    target[edge] = {};
    KINDS.forEach(function (k) { var g = groups[k]; if (g.length) target[edge][k] = edge === "top" ? g[g.length - 1] : g[0]; });
    var shape = [hide, label, edge === "bot" && st.unread > 0 ? st.unread : 0, groups.open.length, groups.held.length, groups.ans.length, groups.nt.length].join("|");
    if (shape === p.wbShape) {
      // The invisible copy supplies the new intrinsic width while the real
      // capsule still presents its old width. Both were read before writes.
      if (p.wbMeasure) {
        p.wbMeasure.parentNode.removeChild(p.wbMeasure);
        p.wbMeasure = null;
        p.style.width = "";
        p.style.overflow = "";
        var from = p.wbFrom;
        if (from && goal && Math.round(from) !== Math.round(goal)) {
          // The separate CSS translate keeps the intrinsic box centered.
          // Scale only its painted width so scroll reads see stable layout.
          p.wbGrow = p.animate([{ transform: "scaleX(" + (from / goal) + ")" }, { transform: "scaleX(1)" }],
            { duration: 420, easing: "cubic-bezier(.34,1.56,.64,1)" });
          // Anchor to this paint even when compositor startup takes a frame.
          p.wbGrow.startTime = d.timeline.currentTime;
        }
      }
      return;
    }
    if (p.hidden !== hide) p.hidden = hide;
    if (edge === "bot") syncUnread();
    p.classList.toggle("board-updated", !!pending);
    if (edge === "top") {
      var updates = p.querySelector(".oq-updates");
      if (updates.hidden !== !pending) updates.hidden = !pending;
      if (updates.textContent !== label) updates.textContent = label;
      var pull = p.querySelector(".oq-pull");
      if (pull.hidden !== !pending) pull.hidden = !pending;
    }
    Array.prototype.forEach.call(p.querySelectorAll(".oq-seg"), function (b) {
      var k = b.getAttribute("data-k"), g = groups[k] || [];
      if (b.hidden !== !g.length) b.hidden = !g.length;
      var count = b.querySelector(".n"), text = String(g.length), label = b.title + " (" + g.length + ")";
      if (count.textContent !== text) count.textContent = text;
      if (b.getAttribute("aria-label") !== label) b.setAttribute("aria-label", label);
    });
    // Measure the destination next frame, without flashing it before the
    // grow starts. Only the real capsule holds a width; the hidden copy is
    // intrinsic and cannot receive focus or duplicate accessible controls.
    if (p.wbGrow) { p.wbGrow.cancel(); p.wbGrow = null; }
    if (p.wbMeasure) p.wbMeasure.parentNode.removeChild(p.wbMeasure);
    p.wbMeasure = null;
    p.style.width = "";
    if (p.style.overflow) p.style.overflow = "";
    p.wbShape = shape;
    if (p.animate && width && !hide && !(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches)) {
      var copy = p.cloneNode(true);
      copy.style.visibility = "hidden";
      copy.style.animation = "none";
      copy.style.pointerEvents = "none";
      copy.setAttribute("aria-hidden", "true");
      copy.inert = true;
      wraps[edge].appendChild(copy);
      p.wbMeasure = copy; p.wbFrom = width;
      p.style.width = width + "px";
      p.style.overflow = "clip";
      redrawSoon();
    }
  }
  function pillWidth(p) {
    // A superseding shape starts from the visible size mid-animation.
    return p.wbGrow && p.wbGrow.playState === "running" ? p.getBoundingClientRect().width : p.offsetWidth;
  }
  // Avoid reading every far item's rect: an item in a topic wholly above
  // or below the view takes its side from the topic's rect, read once per
  // update, unless a closed fold hides it. Only an item in a topic crossing
  // the view reads its own rect.
  function update() {
    if (stopped) return;
    var rt = 0, rb = window.innerHeight, boardVisible = true;
    if (root) { var rr = root.getBoundingClientRect(); rt = rr.top; rb = rr.bottom; boardVisible = !!(rr.width || rr.height); }
    var freeInfo = (host.hasAttribute && host.hasAttribute("data-board-free") && window.WsBoardAnchor && window.WsBoardAnchor.windowInfo) ? window.WsBoardAnchor.windowInfo() : null;
    if (freeInfo && !freeInfo.active) freeInfo = null;
    var above = [], below = [], topics = new Map();
    items.forEach(function (el) {
      var topic = el.closest("section.topic");
      if (topic && topic.hasAttribute && topic.hasAttribute("data-wb-offwindow")) {
        if (!boardVisible || topic.hidden || topic.hasAttribute("data-state-filtered") || folded(el, topic)) return;
        if (freeInfo) {
          var idx = freeInfo.indexOf(topic);
          if (idx >= 0 && idx < freeInfo.start) above.push(el);
          else if (idx > freeInfo.end) below.push(el);
        }
        return;
      }
      var tr = topic && topics.get(topic);
      if (topic && !tr) { tr = topic.getBoundingClientRect(); topics.set(topic, tr); }
      if (tr && (tr.bottom <= rt || tr.top >= rb)) {
        if ((tr.width || tr.height) && !folded(el, topic)) (tr.bottom <= rt ? above : below).push(el);
        return;
      }
      var r = el.getBoundingClientRect();
      if (!r.width && !r.height) return; // not rendered, e.g. the board tab is hidden
      if (r.bottom > rt && r.top < rb) return; // currently in view
      (r.top < rt ? above : below).push(el);
    });
    // Read reply clearance before either capsule writes.
    var reply = host.querySelector(".reply"), replyHeight = reply ? reply.offsetHeight : 0;
    var bottom = "calc(" + (replyHeight ? replyHeight + 18 : 10) + "px + var(--wb-rail-bot, 0px))";
    var topWidth = pillWidth(pills.top), botWidth = pillWidth(pills.bot), home = atTop();
    // Keep subpixel precision here: the scale ratio magnifies rounding on shrink.
    var topGoal = pills.top.wbMeasure ? pills.top.wbMeasure.getBoundingClientRect().width : 0;
    var botGoal = pills.bot.wbMeasure ? pills.bot.wbMeasure.getBoundingClientRect().width : 0;
    // Write phase: sync server-rendered holds (and clear any newly answered),
    // update topic header open/answered/held chips, then update pills.
    window.wsWritePhase(function () {
      if (stopped) return;
      applyHoldDOM();
      syncTopicBars();
      show("top", above, topWidth, home, topGoal);
      show("bot", below, botWidth, home, botGoal);
      retitle();
      if (wraps.bot.style.bottom !== bottom) wraps.bot.style.bottom = bottom;
    });
  }

  // Watch topic positions, not every far control's rendered visibility.
  // Counts always come from the data-backed items and one current layout.
  var io = new IntersectionObserver(redrawSoon, { root: root });
  positions.forEach(function (el) { io.observe(el); });

  // A jump scroll can carry an item past the view without a crossing the
  // observer reports, and a hidden board column changes size without one; a
  // scroll or resize refresh covers both, coalesced to one pending frame.
  function later() { redrawSoon(); }
  var scroller = root || window;
  scroller.addEventListener("scroll", later, { passive: true });
  window.addEventListener("resize", later);
  var ro = window.ResizeObserver ? new ResizeObserver(later) : null;
  if (ro) {
    ro.observe(host);
    // The host's border box need not resize when a mounted body changes
    // its topic's height. Refresh even if no topic crosses an IO threshold.
    positions.forEach(function (el) { ro.observe(el); });
  }

  // A pick, a ticked ack, or a typed note changes an item's draft state; the
  // host-level listeners run after form.js's own control handlers.
  // Typing redraws once a frame at most (redrawSoon): read right after
  // form.js grew the note, every item's rect forced a second layout per
  // keystroke.
  function redraw() { redrawSoon(); }
  var typed = 0;
  function redrawSoon() {
    if (stopped || typed) return;
    var read = function () { typed = 0; if (!stopped) update(); };
    typed = -1; window.wsReadPhase(read);
  }
  function onHostClick(e) {
    var t = e && e.target;
    var topicToggle = t && t.closest ? t.closest(".wb-topic-hold") : null;
    if (topicToggle) {
      e.preventDefault();
      if (topicToggle.disabled) return;
      var topic = topicToggle.closest("section.topic");
      var nextHeld = topicToggle.getAttribute("aria-pressed") !== "true";
      var ids = items.filter(function (el) {
        return el.closest("section.topic") === topic && isTopicAsk(el) && !answered(el) && held(el) !== nextHeld;
      }).map(itemKey);
      topicToggle._wbHoldPending = true;
      topicToggle.disabled = true;
      holdVisibleOpenAsks(ids, { held: nextHeld }).then(function (result) {
        topicToggle._wbHoldPending = false;
        syncTopicBars();
        if (!result.ok && window.WsToast && window.WsToast.show) window.WsToast.show(wsT("js.board.hold_all.error"), { kind: "warn" });
      });
      return;
    }
    var btn = t && t.closest ? t.closest(".wb-hold-toggle") : null;
    if (btn && btn.hasAttribute && btn.hasAttribute("data-wb-hold")) {
      var item = btn.closest(".card.policy, .arow, .ckrow");
      if (item && items.indexOf(item) >= 0) {
        if (e.preventDefault) e.preventDefault();
        toggleHold(item);
        return;
      }
    }
    redraw();
  }
  // Listen on both #bcol and #bgal (docked gallery + Overview Quick Look stage)
  // so hold toggles, picks, notes, and bulk picks inside previewed or docked
  // topics update .tbar chips and Overview placeholders live.
  // Only item draft presence changes ask state. Topic/panel prose and edits
  // within an already nonempty note do not invalidate any ask counts.
  var notePresence = new Map();
  items.forEach(function (el) {
    notePresence.set("item:" + el.getAttribute("data-id"), noted(el));
  });
  var offNotes = window.WsBoardNotes ? window.WsBoardNotes.subscribe(function (ev) {
    var key = ev && ev.key;
    if (key) {
      if (!notePresence.has(key)) return;
      var next = window.WsBoardNotes.has(key);
      if (notePresence.get(key) === next) return;
      notePresence.set(key, next);
    } else {
      notePresence.forEach(function (_, k) { notePresence.set(k, window.WsBoardNotes.has(k)); });
    }
    redrawSoon();
    notifyBulkHold();
  }) : function () {};
  function onAskInput(e) {
    var t = e && e.target;
    if (!t || !t.matches || !t.matches("label.ack > input, label.ck > input")) return;
    redrawSoon();
    notifyBulkHold();
  }
  function listen(target) {
    if (!target || !target.addEventListener) return;
    if (target === host) {
      host.addEventListener("click", onHostClick);
      host.addEventListener("input", onAskInput);
      host.addEventListener("change", redraw);
      host.addEventListener("change", notifyBulkHold);
    } else {
      target.addEventListener("click", onHostClick);
      target.addEventListener("input", onAskInput);
      target.addEventListener("change", redraw);
      target.addEventListener("change", notifyBulkHold);
    }
  }
  function unlisten(target) {
    if (!target || !target.removeEventListener) return;
    if (target === host) {
      host.removeEventListener("click", onHostClick);
      host.removeEventListener("input", onAskInput);
      host.removeEventListener("change", redraw);
      host.removeEventListener("change", notifyBulkHold);
    } else {
      target.removeEventListener("click", onHostClick);
      target.removeEventListener("input", onAskInput);
      target.removeEventListener("change", redraw);
      target.removeEventListener("change", notifyBulkHold);
    }
  }
  var galHost = null;
  function syncGalleryHost() {
    var gal = d.getElementById ? d.getElementById("bgal") : null;
    var next = gal && gal !== host && (!host.contains || !host.contains(gal)) && gal.addEventListener ? gal : null;
    if (next === galHost) return;
    unlisten(galHost);
    galHost = next;
    listen(galHost);
  }
  listen(host);
  syncGalleryHost();
  // The dashboard's sent marks land after its region swaps, including a
  // conversation-only swap that does not re-run this script, so watch the
  // items' class attributes rather than wait for a board swap.
  var mo = window.MutationObserver ? new MutationObserver(redraw) : null;
  if (mo) items.forEach(function (el) { mo.observe(el, { attributes: true, attributeFilter: ["class"] }); });
  retitle();

  function click(edge) {
    function findItem(key) {
      if (!key) return null;
      var direct = d.getElementById && d.getElementById(key);
      if (direct) return direct;
      var list = d.querySelectorAll ? d.querySelectorAll(ASK_SELECTOR) : [];
      for (var i = 0; i < list.length; i++) if (itemKey(list[i]) === key) return list[i];
      return null;
    }
    function jump(id, topic) {
      // A swap can replace both the button and its nearest ask. Retry only
      // the original ID, even if this segment now points at another card.
      var gate = st.beforeNavigate;
      if (gate && !gate(jump.bind(null, id, topic), { topic: topic })) return;
      var el = findItem(id);
      if (el) navigate(el);
      else {
        // The row may now be in an inert history gap.
        var history = window.wbHistory;
        if (history && history.loadTarget) history.loadTarget(d, id, window.WsCards && window.WsCards.unfoldTopic);
      }
    }
    function navigate(el) {
      var w = window.wbHistory;
      if (w && w.navigate) w.navigate(el, { behavior: "instant" });
      else {
        if (window.WsCards && window.WsCards.activate) window.WsCards.activate(el);
        var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(el);
        if (card) { anchor.select(card, { smooth: false }); if (el === card) return; }
        el.scrollIntoView({ block: "center", behavior: "instant" });
      }
    }
    return function activate(e) {
      if (edge === "top" && e.target.closest && e.target.closest(".oq-pull")) {
        if (st.apply) st.apply();
        return;
      }
      if (edge === "top" && e.target.closest && e.target.closest(".oq-arr, .oq-updates")) {
        if (st.home) st.home();
        else if (window.wbHistory && window.wbHistory.jump) window.wbHistory.jump(pills.top, { top: 0, behavior: "instant" });
        else (root || window).scrollTo({ top: 0, behavior: "instant" });
        return;
      }
      var b = e.target.closest && e.target.closest(".oq-seg");
      var el = b && target[edge][b.getAttribute("data-k")];
      if (!el) return;
      var section = el.closest && el.closest("section.topic[data-topic]");
      // History resolves DOM ids. The displayed answer number is only a
      // fallback for rows without a DOM id.
      var id = el.id || itemKey(el), gate = st.beforeNavigate;
      if (id) jump(id, section && section.getAttribute("data-topic"));
      else {
        var land = function () { var fresh = el.isConnected === false ? null : el; if (fresh) navigate(fresh); };
        if (!gate || gate(land, { topic: section && section.getAttribute("data-topic") })) land();
      }
    };
  }
  pills.top.onclick = click("top");
  pills.bot.onclick = click("bot");

  setupRedraw = redrawSoon;
  st.update = redrawSoon;
  st.syncTopicBars = syncTopicBars;
  st.isHeld = isHeldExternal;
  st.toggleHold = toggleHold;
  st.visibleOpenAsks = visibleOpenAsks;
  st.holdVisibleOpenAsks = holdVisibleOpenAsks;
  st.onBulkHoldState = onBulkHoldState;
  if (window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
  var stopped = false;
  st.refresh = function () {
    if (stopped) return;
    if (st.host !== host || host.isConnected === false || st.sessionID !== sessionID) {
      st.off();
      return;
    }
    var nextRoot = /auto|scroll/.test(getComputedStyle(host).overflowY) ? host : null;
    if (nextRoot !== root) {
      scroller.removeEventListener("scroll", later);
      root = nextRoot;
      scroller = root || window;
      scroller.addEventListener("scroll", later, { passive: true });
      if (io) {
        io.disconnect();
        io = new IntersectionObserver(redrawSoon, { root: root });
      }
    }
    items = Array.prototype.slice.call(d.querySelectorAll(ASK_SELECTOR));
    notePresence.clear();
    items.forEach(function (el) { notePresence.set("item:" + el.getAttribute("data-id"), noted(el)); });
    rebuildPositions();
    if (io) {
      io.disconnect();
      positions.forEach(function (el) { io.observe(el); });
    }
    if (ro) {
      ro.disconnect();
      ro.observe(host);
      positions.forEach(function (el) { ro.observe(el); });
    }
    if (mo) {
      mo.disconnect();
      items.forEach(function (el) { mo.observe(el, { attributes: true, attributeFilter: ["class"] }); });
    }
    syncGalleryHost();
    syncTopicBars();
    retitle();
    redrawSoon();
  };
  redrawSoon();
  st.off = function () {
    if (stopped) return;
    stopped = true;
    clearUnread();
    offNotes();
    st.update = st.syncTopicBars = st.isHeld = st.toggleHold = st.visibleOpenAsks = st.holdVisibleOpenAsks = st.onBulkHoldState = null;
    io.disconnect();
    if (ro) ro.disconnect();
    if (mo) mo.disconnect();
    if (typed > 0) cancelAnimationFrame(typed);
    typed = 0;
    [pills.top, pills.bot].forEach(function (p) {
      if (p.wbGrow) { p.wbGrow.cancel(); p.wbGrow = null; }
      if (p.wbMeasure) p.wbMeasure.parentNode.removeChild(p.wbMeasure);
      p.wbMeasure = null;
      p.style.width = "";
      if (p.style.overflow) p.style.overflow = "";
    });
    [wraps.top, wraps.bot].forEach(function (w) {
      if (w.parentNode) w.parentNode.removeChild(w);
    });
    pills.top.onclick = pills.bot.onclick = null;
    scroller.removeEventListener("scroll", later);
    window.removeEventListener("resize", later);
    if (galHost) {
      unlisten(galHost);
    }
    unlisten(host);
    st.host = null;
    st.sessionID = null;
  };
  }
  window.wsReadPhase(setup);
})();
