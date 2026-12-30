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
  // Explicit answer controls only (option press, ack/ck checkbox, data-no);
  // drafts, notes and sent marks are not explicit and never auto-unhold.
  function explicitAnswer(el) {
    var box = el.querySelector("label.ack > input, label.ck > input");
    return !!(el.querySelector('.opt[data-opt][aria-pressed="true"]') || (box && box.checked) || el.hasAttribute("data-no"));
  }
  function responded(el) {
    return explicitAnswer(el) || noted(el);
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
      if (p.classList && p.classList.contains("entry-panel") && !p.classList.contains("msg") && !(p.hasAttribute && p.hasAttribute("data-open"))) return true;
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
        syncHoldDOM(el, !!set[nid] && !explicitAnswer(el));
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
        syncHoldDOM(el, !!prevHeld && !explicitAnswer(el));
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
  // data-th. A stamp change also keeps the button and its pending pose.
  // holdOnly(prev, next) says two rendered topics differ in nothing
  // else, so the board swap keeps the live section (its frames stay mounted
  // and the free canvas keeps its layout) and adoptHolds takes the item
  // markers; the re-run of this script then redraws the chips.
  function holdAttrSkip(el, name) {
    if (el.classList.contains("bpc-pill-slot") && name === "data-bpc-kind") return true;
    if (el.hasAttribute("data-bpc-trigger") && (name === "data-bpc-has-note" || name === "aria-expanded")) return true;
    if (name === "data-th") return el.matches("section.topic");
    if (el.classList.contains("wb-topic-rubber-stamp") && (name === "hidden" || name === "disabled" ||
        name === "data-stamp-committed" || name === "aria-pressed" || name === "title" || name === "aria-label")) return true;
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
    // A hydrated history row can change inside an otherwise identical gap.
    // Template children live in the fragment, outside childNodes.
    if (a.tagName === "TEMPLATE" && a.hasAttribute("data-history-gap")) return a.content.isEqualNode(b.content);
    var ac = a.childNodes, bc = b.childNodes;
    if (ac.length !== bc.length) return false;
    for (i = 0; i < ac.length; i++) if (!holdSame(ac[i], bc[i])) return false;
    return true;
  }
  st.holdOnly = function (prev, next) { return !!(prev && next && prev.nodeType === 1 && holdSame(prev, next)); };
  st.adoptHolds = function (live, next) {
    var stamp = live.querySelector(".wb-topic-rubber-stamp"), incoming = next.querySelector(".wb-topic-rubber-stamp");
    if (stamp && incoming && stamp.getAttribute("data-stamp-committed") !== incoming.getAttribute("data-stamp-committed")) {
      stamp.setAttribute("data-stamp-committed", incoming.getAttribute("data-stamp-committed"));
      stamp.setAttribute("aria-pressed", incoming.getAttribute("aria-pressed"));
      // Only a registered composer exposes an enabled button. Keep its
      // pending pose and action label across echoes, even during delivery.
      if (stamp.hidden || stamp.disabled) {
        stamp.hidden = incoming.hidden;
        stamp.disabled = incoming.disabled;
        stamp.title = incoming.title;
        stamp.setAttribute("aria-label", incoming.getAttribute("aria-label"));
      } else if (!stamp.hasAttribute("data-stamp-pending")) {
        stamp.title = incoming.hidden ? incoming.title : wsT("js.wb.stamp.disable");
        stamp.setAttribute("aria-label", stamp.title);
      }
    }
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
      if (explicitAnswer(el)) {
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
          els.forEach(function (el) { syncHoldDOM(el, prev && !explicitAnswer(el)); });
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
  // Hold all is server-backed (all_open), so folded, virtualized and closed
  // <details> asks are held too. A topic counts its mounted unheld asks that
  // carry no explicit answer (one the server holds gets cleared again below),
  // or, with none mounted, its server-rendered head chip counts. Topics the
  // state filter hides narrow the scope to the shown stems only while they
  // still hold unheld asks; hidden is that excluded count. bound is what the
  // server checks before holding: every unheld ask in scope (explicit
  // answers too) and, when every counted topic is mounted, the highest ID.
  function holdAllScope() {
    var shown = {}, n = {}, e = {}, top = {}, chips = {}, seenIDs = {}, seenTopics = [];
    scanRoots().forEach(function (root) {
      if (!root || !root.querySelectorAll) return;
      Array.prototype.forEach.call(root.querySelectorAll("section.topic[data-topic]"), function (topic) {
        if (seenTopics.indexOf(topic) >= 0) return;
        seenTopics.push(topic);
        var name = topic.getAttribute("data-topic");
        shown[name] = shown[name] || !(topic.hidden || topic.hasAttribute("data-state-filtered"));
        var asks = topic.querySelectorAll(ASK_SELECTOR);
        Array.prototype.forEach.call(asks, function (el) {
          var nid = normItemId(itemKey(el));
          if (!nid || seenIDs[nid]) return;
          seenIDs[nid] = true;
          n[name] = n[name] || 0;
          e[name] = e[name] || 0;
          if (isHeldExternal(el)) return;
          e[name]++;
          top[name] = Math.max(top[name] || 0, parseInt(nid, 10) || 0);
          if (!explicitAnswer(el)) n[name]++;
        });
        if (asks.length) return;
        var c = 0;
        Array.prototype.forEach.call(topic.querySelectorAll(".tophead .chip.policy, .tophead .chip.ok"), function (chip) {
          c += parseInt(chip.getAttribute("data-status-count"), 10) || 0;
        });
        chips[name] = Math.max(chips[name] || 0, c);
      });
    });
    var scope = { count: 0, hidden: 0, topics: [] };
    Object.keys(shown).forEach(function (name) {
      var c = name in n ? n[name] : chips[name] || 0;
      if (shown[name]) { scope.count += c; scope.topics.push(name); }
      else scope.hidden += c;
    });
    if (!scope.hidden) scope.topics = null;
    var bound = scope.bound = { count: 0, max: 0 };
    Object.keys(shown).forEach(function (name) {
      if (scope.topics && !shown[name]) return;
      var c = name in n ? e[name] : chips[name] || 0;
      bound.count += c;
      if (!(name in n) && c) bound.max = -1;
      else if (bound.max >= 0) bound.max = Math.max(bound.max, top[name] || 0);
    });
    return scope;
  }
  function holdAllOpen(topics, opts) {
    var seq = ++st._holdSeq, reqRid = currentRid, url = holdBatchRouteURL();
    function fail(err) {
      if (opts && typeof opts.onError === "function") opts.onError(err);
      return { ok: false, error: err };
    }
    if (!url || typeof window.fetch !== "function") return Promise.resolve(fail(new Error("batch hold unavailable")));
    var body = { all_open: true, held: true }, bound = opts && opts.bound;
    if (Array.isArray(topics)) body.topics = topics;
    if (bound) {
      body.expect_count = bound.count;
      if (bound.max > 0) body.max_id = bound.max;
    }
    return window.fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body)
    }).then(function (resp) {
      // 409: the scope changed since the confirm; nothing was held and the
      // body names the current {count, max_id} for a re-confirm.
      if (bound && resp && resp.status === 409) {
        return resp.json().then(function (data) {
          return data && typeof data.count === "number" ? { ok: false, conflict: data } : fail(new Error("HTTP 409"));
        }, function (err) { return fail(err); });
      }
      if (!resp || !resp.ok) return fail(new Error("HTTP " + (resp ? resp.status : 0)));
      return resp.json().then(function (data) {
        if (st._holdRid !== reqRid) return { ok: false, error: new Error("session changed") };
        var list = data && Array.isArray(data.held) ? data.held : [];
        var changed = data && Array.isArray(data.changed) ? data.changed : [];
        // Same guards as a batch: pending or newer per-item flips win.
        (st._applyServerHeld || applyServerHeld)(list, seq, changed);
        // An explicit answer outranks Hold all: clear its new hold once.
        var byId = collectAskElsById();
        changed.forEach(function (id) {
          var nid = normItemId(id);
          if (!nid || !(byId[nid] || []).some(explicitAnswer)) return;
          holdDraftCleared[nid] = true;
          postHold(nid, false, false, true);
        });
        return { ok: true, held: list, changed: changed };
      }, function (err) { return fail(err || new Error("invalid batch hold response")); });
    }, function (err) { return fail(err || new Error("batch hold request failed")); });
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

