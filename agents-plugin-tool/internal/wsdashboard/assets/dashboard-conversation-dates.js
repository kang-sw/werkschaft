  // --- row-owned quiet date separators ---------------------------------------
  // Pure local-calendar boundary planning lives in the generated classic
  // module conv-date-separator-classic.mjs (WsConvDateSeparator), loaded ahead
  // of this fragment. Rows stay the only direct children of .centries: the
  // header is the row's first child (never a spacer or unkeyed .centries
  // child), its text stays accessible, and its hairlines are presentational.
  // Timeline mutations set convoDateScan; the residency read/write pass plans
  // headers from resident rows and applies them in the write phase using the
  // same geometry snapshot, retaining logical timestamps and measured
  // separator height in scalar range items.
  var WsDateSep = (function () {
    var c = typeof WsConvDateSeparator !== "undefined" ? WsConvDateSeparator
      : (typeof window !== "undefined" ? window.WsConvDateSeparator : null);
    return c && typeof c.planDateHeaders === "function" && typeof c.parseTimestamp === "function" ? c : null;
  })();
  var convoDateScan = true, convoOlderAnchorKey = "";
  var CONVO_DATE_CLASS = "conv-date-sep";
  var CONVO_DATE_BODY_CLASS = "conv-date-body";
  function convoDateRowTime(row) {
    if (!WsDateSep || !row) return null;
    var time = row.querySelector ? row.querySelector("time[data-ms]") : null;
    return WsDateSep.parseTimestamp(row.getAttribute ? row.getAttribute("data-at") : "", time ? time.getAttribute("data-ms") : null);
  }
  function convoDateRowHidden(row) {
    if (!row) return true;
    if (row.hidden || (row.hasAttribute && row.hasAttribute("hidden"))) return true;
    var style = typeof window.getComputedStyle === "function" ? window.getComputedStyle(row) : null;
    return !!(style && style.display === "none");
  }
  function convoDateWrapsBody(row) {
    return !!(row && row.classList && (row.classList.contains("cardref") || row.classList.contains("d-pdeny")));
  }
  function convoDateHeaderOf(row) {
    for (var c = row && row.firstElementChild; c; c = c.nextElementSibling) {
      if (c.classList && c.classList.contains(CONVO_DATE_CLASS)) return c;
    }
    return null;
  }
  function convoDateHeaderMake(day, label) {
    var box = doc.createElement("div");
    box.className = CONVO_DATE_CLASS;
    box.setAttribute("data-conv-date", day);
    var left = doc.createElement("span");
    left.className = "conv-date-rule";
    left.setAttribute("aria-hidden", "true");
    var text = doc.createElement("span");
    text.className = "conv-date-label";
    text.textContent = label;
    var right = doc.createElement("span");
    right.className = "conv-date-rule";
    right.setAttribute("aria-hidden", "true");
    box.appendChild(left); box.appendChild(text); box.appendChild(right);
    return box;
  }
  // Cardref roots paint card chrome and lay children in a flex row; with a
  // header the original children move into a body wrapper that keeps the card
  // while the row root stacks header above it vertically.
  function convoDateWrapBody(row) {
    if (childByClass(row, CONVO_DATE_BODY_CLASS)) return;
    var hdr = convoDateHeaderOf(row);
    var body = doc.createElement("div");
    body.className = CONVO_DATE_BODY_CLASS;
    var nodes = [];
    for (var c = row.firstChild; c; c = c.nextSibling) if (c !== hdr) nodes.push(c);
    for (var i = 0; i < nodes.length; i++) body.appendChild(nodes[i]);
    row.appendChild(body);
  }
  function convoDateUnwrapBody(row) {
    var body = childByClass(row, CONVO_DATE_BODY_CLASS);
    if (!body) return;
    while (body.firstChild) row.insertBefore(body.firstChild, body);
    row.removeChild(body);
  }
  function convoDateApply(row, plan) {
    var hdr = convoDateHeaderOf(row), changed = false;
    var body = childByClass(row, CONVO_DATE_BODY_CLASS);
    var isWrapped = convoDateWrapsBody(row);
    if (!plan) {
      if (hdr) { row.removeChild(hdr); changed = true; }
      if (row.hasAttribute && row.hasAttribute("data-date-sep")) { row.removeAttribute("data-date-sep"); changed = true; }
      if (body) { convoDateUnwrapBody(row); changed = true; }
      return changed;
    }
    if (row.getAttribute("data-date-sep") !== plan.day) { row.setAttribute("data-date-sep", plan.day); changed = true; }
    if (!hdr) {
      if (isWrapped && !body) { convoDateWrapBody(row); body = childByClass(row, CONVO_DATE_BODY_CLASS); changed = true; }
      hdr = convoDateHeaderMake(plan.day, plan.label);
      row.insertBefore(hdr, row.firstChild);
      changed = true;
    } else {
      if (hdr.getAttribute("data-conv-date") !== plan.day) { hdr.setAttribute("data-conv-date", plan.day); changed = true; }
      var label = hdr.querySelector ? hdr.querySelector(".conv-date-label") : null;
      if (label && label.textContent !== plan.label) { label.textContent = plan.label; changed = true; }
      if (isWrapped && !body) { convoDateWrapBody(row); changed = true; }
      else if (!isWrapped && body) { convoDateUnwrapBody(row); changed = true; }
    }
    return changed;
  }
  function convoDateFormat(ms) {
    if (typeof wsDtf !== "function") return "";
    var f = wsDtf("d");
    return f && typeof f.format === "function" ? f.format(ms) : "";
  }
  // Header flow height inside row (margin + box + row gap), measured only in
  // read phases. Zero when no header is present. Gap applies only when the
  // row is actually a column flex or grid container: block rows can retain a
  // computed row-gap that creates no spacing.
  function convoDateFlowGap(style) {
    if (!style) return 0;
    var display = style.display || "";
    if (display !== "grid" && display !== "inline-grid") {
      if (display !== "flex" && display !== "inline-flex") return 0;
      var dir = style.flexDirection || "row";
      if (dir === "row" || dir === "row-reverse") return 0;
    }
    return parseFloat(style.rowGap) || 0;
  }
  function convoDateHeaderFlow(row) {
    var hdr = convoDateHeaderOf(row);
    if (!hdr) return 0;
    var hs = window.getComputedStyle(hdr), hr = hdr.getBoundingClientRect();
    var rs = window.getComputedStyle(row);
    return hr.height + (parseFloat(hs.marginTop) || 0) + (parseFloat(hs.marginBottom) || 0) + convoDateFlowGap(rs);
  }
  function convoReadingAnchorFlow(row) {
    // A continuation break exposes the topic bar as well as a possible date
    // header. Keep the reading body fixed while either leading surface changes.
    var topic = row.classList.contains("wbupdate") && childByClass(row, "wbupdate-topic");
    var body = topic && childByClass(topic, "wbupdate-rows");
    return body ? body.getBoundingClientRect().top - row.getBoundingClientRect().top : convoDateHeaderFlow(row);
  }
  function convoDateAnchor(box, view) {
    for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
      if (c.wsRange || !c.getAttribute("data-entry")) continue;
      var r = c.getBoundingClientRect();
      if (!r.width && !r.height) continue;
      if (r.bottom > view.top) return { node: c, rect: r };
    }
    return null;
  }
  // Plan headers for the resident sequence after this pass's evictions and
  // restorations. Restored rows take their logical timestamp from the range
  // item scalar metadata; spacers themselves never stand in for a day.
  function convoDatePlan(box, evict, restoreKeys) {
    var want = Object.create(null), ops = [], layoutChange = false;
    if (!WsDateSep) return { want: want, ops: ops, layoutChange: false };
    var evicted = Object.create(null);
    for (var i = 0; i < evict.length; i++) evicted[evict[i].k] = true;
    // Restore keys mount from the byte cache only; a cold/missing entry stays
    // represented by its spacer and must not claim a header off resident rows.
    // Resolve each restored key with a binary search instead of walking every
    // historical spacer item on ordinary appends/prepends.
    var restoreBySpacer = new Map();
    if (restoreKeys.length) {
      var rkeys = entryKeys(box);
      for (var r = 0; r < restoreKeys.length; r++) {
        var rk = restoreKeys[r];
        if (!convoEntryHTML || typeof convoEntryHTML.get(rk) !== "string") continue;
        var rsp = rkeys[rk];
        if (!rsp || !rsp.wsRange || rsp.parentNode !== box) continue;
        var ritems = rsp.wsRange.items, ri = convoBound(ritems, rk);
        if (!ritems[ri] || ritems[ri].k !== rk) continue;
        var bucket = restoreBySpacer.get(rsp);
        if (!bucket) { bucket = []; restoreBySpacer.set(rsp, bucket); }
        bucket.push(ritems[ri]);
      }
      restoreBySpacer.forEach(function (bucket) {
        bucket.sort(function (a, b) { return a.k < b.k ? -1 : a.k > b.k ? 1 : 0; });
      });
    }
    var items = [];
    for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
      if (c.wsRange) {
        var bucket = restoreBySpacer.get(c);
        if (!bucket) continue;
        for (var j = 0; j < bucket.length; j++) {
          var it = bucket[j];
          var rts = typeof it.ts === "number" && isFinite(it.ts) && it.ts > 0
            ? it.ts : WsDateSep.parseTimestamp(it.at, null);
          items.push({ key: it.k, ts: rts, hidden: it.v === 0, virtual: true });
        }
        continue;
      }
      var k = c.getAttribute("data-entry");
      if (!k || evicted[k]) continue;
      var ts = convoDateRowTime(c);
      if (ts === null) { items.push({ key: k, ts: null, hidden: false, row: c }); continue; }
      items.push({ key: k, ts: ts, hidden: convoDateRowHidden(c), row: c });
    }
    var plan = WsDateSep.planDateHeaders(items.map(function (x) {
      return { key: x.key, at: x.ts === null ? "" : x.ts, hidden: x.hidden };
    }), convoDateFormat);
    plan.forEach(function (p) { want[p.key] = p; });
    items.forEach(function (x) {
      if (x.virtual) { if (want[x.key]) layoutChange = true; return; }
      var p = want[x.key] || null;
      var hdr = convoDateHeaderOf(x.row);
      var body = childByClass(x.row, CONVO_DATE_BODY_CLASS);
      var rowDay = x.row.getAttribute("data-date-sep") || "";
      var lbl = hdr && hdr.querySelector ? hdr.querySelector(".conv-date-label") : null;
      var changed;
      if (p) {
        changed = !hdr || rowDay !== p.day || (hdr.getAttribute("data-conv-date") || "") !== p.day ||
          !lbl || lbl.textContent !== p.label ||
          (convoDateWrapsBody(x.row) && !body);
        if (changed && !hdr) layoutChange = true;
      } else {
        changed = !!hdr || !!rowDay || !!body;
        if (changed && hdr) layoutChange = true;
      }
      if (changed) ops.push({ row: x.row, key: x.key, plan: p });
    });
    return { want: want, ops: ops, layoutChange: layoutChange };
  }

  // Off-screen entries fold into scalar range spacers; no detached row survives.
  // Adjacent evicted rows share one spacer, so a pinned session's spacer count
  // stays bounded however much history it evicts.
  var ENTRY_CAP = 150, CONVO_RESTORE_MARGIN = 600;
  var convoResidencyLedger = window.wsResidencyLedger;
  // /history?n=50&before=<next key> can recover either edge of the window.
  // Cache pressure may therefore drop HTML without making history unreachable.
  var convoEntryHTML = convoResidencyLedger && convoResidencyLedger.createByteCache("conversation", { name: "conversation-entries", droppable: true });
  var convoResidencyBox = null, convoResidencyEpoch = 0, convoResidencyObserver = null;
  // Mounted rows only (its size is the mounted count): key -> { node, count, sig }.
  // A row is counted once when its node appears; leases move only when its
  // protection signature changes. Only dirty, selected and leased rows are
  // rechecked, and rows are rescanned only after membership changes.
  var convoResidencyRows = new Map(), convoColdPending = "", convoManualLoad = null;
  // Maps keyed and valued by the same item read like sets without .add, which
  // the frontend contract checker reads as a DOM write in read phases.
  var convoSpacers = new Map(), convoDirty = new Map(), convoLeased = new Set(), convoScan = true, convoSpacerNodes = 0;
  function convoEntrySpacer(node) { return node.hasAttribute("data-convo-spacer"); }
  function convoEntryOwner(key) { return "convo:" + key; }
  function convoResidencyClear(box) {
    var wbBox = box || convoResidencyBox;
    if (wbBox && wbBox.wsWBNeighbors) { wbBox.wsWBNeighbors.clear(); delete wbBox.wsWBNeighbors; }
    if (wbBox) delete wbBox.wsWBReady;
    if (box && box !== convoResidencyBox) return;
    convoResidencyEpoch++;
    window.wsLayoutScheduler.cancelOwner("conversation-residency");
    if (convoManualLoad) convoManualLoad.remove();
    convoManualLoad = null;
    if (convoResidencyObserver) convoResidencyObserver.disconnect();
    convoResidencyObserver = null; convoResidencyBox = null; convoColdPending = "";
    if (convoEntryHTML) convoEntryHTML.clear();
    if (convoResidencyLedger) {
      convoResidencyRows.forEach(function (_, key) {
        convoResidencyLedger.deleteSurfaceItemNodes("conversation", key);
        convoResidencyLedger.disposeOwner(convoEntryOwner(key));
      });
      convoResidencyLedger.deleteSurfaceItemNodes("conversation", "~spacers");
    }
    convoResidencyRows.clear(); convoSpacers.clear(); convoDirty.clear(); convoLeased.clear();
    convoScan = true; convoSpacerNodes = 0; convoDateScan = true; convoOlderAnchorKey = "";
  }
  // sel, when given, is the read pass's set of selected rows.
  function convoEntryProtection(row, sel) {
    var reasons = [], focus = doc.activeElement, selected = !!sel && sel.has(row);
    if (row.wsConvoComposing || focus && row.contains(focus)) reasons.push("focus-ime");
    var draft = Array.from(row.querySelectorAll("textarea, input, [contenteditable]")).some(function (input) {
      if (input.matches('input[type="checkbox"], input[type="radio"], input[type="button"], input[type="submit"], input[type="hidden"]')) return false;
      return !!String(input.value || (input.isContentEditable ? input.textContent : "") || "").trim();
    });
    if (draft && reasons.indexOf("focus-ime") < 0) reasons.push("focus-ime");
    var selection = !sel && window.getSelection && window.getSelection();
    if (selection && !selection.isCollapsed) {
      selected = row.contains(selection.anchorNode) || row.contains(selection.focusNode);
      for (var i = 0; !selected && i < selection.rangeCount; i++) {
        try { selected = selection.getRangeAt(i).intersectsNode(row); } catch (_) {}
      }
    }
    if (selected) reasons.push("selection");
    if (row.querySelector('.wb-asks, .card.ask:not(.done):not(.answered), [data-ask-open], [data-status="open"], .perm-actions, .approval-actions, .permwait, [data-approval-pending]')) reasons.push("open-ask");
    return reasons;
  }
  function convoRowOf(box, node) {
    while (node && node.parentNode !== box) node = node.parentNode;
    return node && !node.wsRange && node.getAttribute && node.getAttribute("data-entry") ? node : null;
  }
  // The first or last mounted row of box.
  function convoEndRow(box, first) {
    var c = first ? box.firstElementChild : box.lastElementChild;
    while (c && (c.wsRange || !c.getAttribute("data-entry"))) c = first ? c.nextElementSibling : c.previousElementSibling;
    return c;
  }
  // Whether a non-collapsed selection touches box, ends or ranges alike.
  function convoSelIn(box, sel) {
    if (!box || !sel || sel.isCollapsed) return false;
    if (box.contains(sel.anchorNode) || box.contains(sel.focusNode)) return true;
    for (var i = 0; i < sel.rangeCount; i++) { try { if (sel.getRangeAt(i).intersectsNode(box)) return true; } catch (_) {} }
    return false;
  }
  // Rows holding a non-collapsed selection's ends, and every row between them;
  // a range that starts before box or ends after it runs to its first or last row.
  function convoSelected(box) {
    var sel = window.getSelection && window.getSelection(), out = new Map(), ends = [];
    if (!sel || sel.isCollapsed) return out;
    [sel.anchorNode, sel.focusNode].forEach(function (n) { if ((n = convoRowOf(box, n))) ends.push(n); });
    for (var i = 0; i < sel.rangeCount; i++) {
      try {
        var r = sel.getRangeAt(i), a = convoRowOf(box, r.startContainer), b = convoRowOf(box, r.endContainer);
        if ((!a || !b) && r.intersectsNode(box)) { a = a || convoEndRow(box, true); b = b || convoEndRow(box, false); }
        [a, b].forEach(function (n) { if (n) ends.push(n); });
      } catch (_) {}
    }
    if (!ends.length) return out;
    ends.sort(function (a, b) { return a.getAttribute("data-entry") < b.getAttribute("data-entry") ? -1 : 1; });
    for (var c = ends[0]; c; c = c.nextElementSibling) {
      if (!c.wsRange) out.set(c, c);
      if (c === ends[ends.length - 1]) break;
    }
    return out;
  }
  // A range spacer stands for consecutive evicted rows. wsRange.items holds
  // { k, at, s, m, v } per row in key order: key, data-at, flow height including
  // margins, top margin, and whether it took flex space (ConvoScroll reads
  // these to place a key inside the range). In a flex column the range
  // occupies exactly sum + (vis - 1) * gap, and nothing when no row was shown.
  function convoSpacerSync(sp) {
    var r = sp.wsRange, items = r.items, h = r.vis ? r.sum + (r.vis - 1) * r.gap : 0;
    sp.setAttribute("data-entry", items[0].k);
    sp.setAttribute("data-cursor", items[0].k);
    sp.setAttribute("data-last", items[items.length - 1].k);
    sp.setAttribute("data-count", String(items.length));
    sp.setAttribute("data-height", String(h));
    if (items[0].at) sp.setAttribute("data-at", items[0].at); else sp.removeAttribute("data-at");
    sp.style.height = h + "px";
    sp.hidden = !r.vis;
  }
  function convoRangeAdd(r, items, sign) {
    items.forEach(function (it) { r.sum += sign * it.s; r.vis += sign * it.v; });
  }
  function convoSpacerMake(box, items, gap) {
    var sp = doc.createElement("div"), keys = entryKeys(box);
    sp.setAttribute("data-convo-spacer", ""); sp.setAttribute("aria-hidden", "true");
    sp.style.marginTop = "0px"; sp.style.marginBottom = "0px";
    sp.wsRange = { items: items, sum: 0, vis: 0, gap: gap };
    convoRangeAdd(sp.wsRange, items, 1);
    items.forEach(function (it) { keys[it.k] = sp; });
    convoSpacers.set(sp, sp); convoSpacerSync(sp);
    return sp;
  }
  // First item index whose key is >= key (keys sort in time order).
  function convoBound(items, key) {
    var lo = 0, hi = items.length;
    while (lo < hi) { var mid = (lo + hi) >> 1; if (items[mid].k < key) lo = mid + 1; else hi = mid; }
    return lo;
  }
  // convoSplit cuts sp before item i: the larger half keeps the node and only
  // the smaller half's keys move. Returns [before, after]; either may be null.
  function convoSplit(box, sp, i) {
    var r = sp.wsRange, n = r.items.length;
    if (i <= 0 || i >= n) return i <= 0 ? [null, sp] : [sp, null];
    convoWBRemove(box, sp);
    var tail = n - i >= i, moved = tail ? r.items.splice(0, i) : r.items.splice(i);
    convoRangeAdd(r, moved, -1); convoSpacerSync(sp);
    var other = convoSpacerMake(box, moved, r.gap);
    box.insertBefore(other, tail ? sp : sp.nextSibling);
    convoWBPut(box, sp); convoWBPut(box, other);
    return tail ? [other, sp] : [sp, other];
  }
  // convoIsolate returns a spacer holding only key, splitting sp around it.
  function convoIsolate(box, sp, key) {
    var i = convoBound(sp.wsRange.items, key);
    if (!sp.wsRange.items[i] || sp.wsRange.items[i].k !== key) return null;
    return convoSplit(box, convoSplit(box, sp, i)[1], 1)[0];
  }
  function convoJoin(box, a, b) {
    var big = a.wsRange.items.length >= b.wsRange.items.length ? a : b, small = big === a ? b : a, keys = entryKeys(box);
    convoWBRemove(box, a); convoWBRemove(box, b);
    small.wsRange.items.forEach(function (it) { keys[it.k] = big; });
    big.wsRange.items = a.wsRange.items.concat(b.wsRange.items);
    convoRangeAdd(big.wsRange, small.wsRange.items, 1);
    convoSpacers.delete(small); box.removeChild(small);
    convoSpacerSync(big);
    convoWBPut(box, big);
    return big;
  }
  function convoEvictInto(box, row, item, gap) {
    var prev = row.previousElementSibling, next = row.nextElementSibling, sp;
    prev = prev && prev.wsRange ? prev : null; next = next && next.wsRange ? next : null;
    convoWBRemove(box, row);
    if (!prev && !next) {
      sp = convoSpacerMake(box, [item], gap); box.replaceChild(sp, row);
      convoWBPut(box, sp); return;
    }
    sp = prev || next;
    convoWBRemove(box, sp);
    if (prev) sp.wsRange.items.push(item); else sp.wsRange.items.unshift(item);
    convoRangeAdd(sp.wsRange, [item], 1);
    entryKeys(box)[item.k] = sp; box.removeChild(row);
    if (prev && next) sp = convoJoin(box, prev, next);
    convoSpacerSync(sp);
    convoWBPut(box, sp);
  }
  // The key after item i of sp: where /history?before= recovers that item.
  function convoAfter(sp, key) {
    var items = sp.wsRange.items, i = convoBound(items, key) + 1, next = sp.nextElementSibling;
    return i < items.length ? items[i].k : next ? next.getAttribute("data-entry") || "" : "";
  }
  function convoResidencyWatch(box) {
    if (convoResidencyBox === box) return;
    convoResidencyClear();
    convoResidencyBox = box;
    if (window.MutationObserver) {
      // Rows are replaced whole, so row membership is the only signal; streamed
      // text inside a row must not queue a residency pass.
      convoResidencyObserver = new window.MutationObserver(function () { convoScan = true; queueConvoResidency(box); });
      convoResidencyObserver.observe(box, { childList: true });
    }
  }
  // An edge walk yields the next unprotected mounted row wholly outside the
  // viewport, from the top (down) or bottom, and stops at the first row that
  // is not; the top walk records that row as the anchor when it is visible.
  // A row with no box (display: none) reads a zero rect, not its place: it
  // leaves with the next laid-out row past it (hid), or stays by the viewport.
  function convoEdge(box, view, held, down, pass) {
    var c = down ? box.firstElementChild : box.lastElementChild, center = (view.top + view.bottom) / 2;
    return function () {
      var hid = [];
      for (; c; c = down ? c.nextElementSibling : c.previousElementSibling) {
        var k = c.getAttribute("data-entry");
        if (!k || c.wsRange || held.has(k)) continue;
        var row = c, r = row.getBoundingClientRect();
        if (!r.width && !r.height) { hid.push({ node: row, k: k, down: down, item: { k: k, at: row.getAttribute("data-at") || "", ts: convoDateRowTime(row), s: 0, m: 0, v: 0, sep: 0 } }); continue; }
        if (down ? r.bottom > view.top : r.top < view.bottom) {
          if (down && r.top < view.bottom) pass.anchor = { node: row, rect: r };
          c = null; return null;
        }
        c = down ? c.nextElementSibling : c.previousElementSibling;
        return { node: row, k: k, rect: r, down: down, d: down ? center - r.bottom : r.top - center, hid: hid };
      }
      return null;
    };
  }
  // A spacer of hidden rows has no box (a zero rect at 0, not its place): it
  // sits where a laid-out neighbour ends or starts, else it is not placed.
  function convoBesideRect(sp) {
    var p = sp.previousElementSibling, n = sp.nextElementSibling, r = p && p.getBoundingClientRect();
    if (r && (r.width || r.height)) return { top: r.bottom, bottom: r.bottom };
    r = n && n.getBoundingClientRect();
    return r && (r.width || r.height) ? { top: r.top, bottom: r.top } : null;
  }
  // Restore cursors per near spacer, split at the viewport center: items above
  // it hydrate upward, items below it downward, each nearest first.
  function convoCursors(view) {
    var center = (view.top + view.bottom) / 2, out = [];
    convoSpacers.forEach(function (sp) {
      var R = sp.wsRange, items = R.items, i = 0, r = R.vis ? sp.getBoundingClientRect() : convoBesideRect(sp), y;
      if (!r || r.bottom < view.top - CONVO_RESTORE_MARGIN || r.top > view.bottom + CONVO_RESTORE_MARGIN) return;
      y = r.top;
      if (r.bottom <= center) { i = items.length; y = r.bottom + (R.vis ? R.gap : 0); }
      else while (i < items.length && y + items[i].s <= center) { y += items[i].s + (items[i].v ? R.gap : 0); i++; }
      out.push({ sp: sp, up: i - 1, ub: y - (i > 0 && items[i - 1].v ? R.gap : 0), dn: i, dt: y });
    });
    return out;
  }
  function convoNearest(cursors, view) {
    var center = (view.top + view.bottom) / 2, best = null;
    cursors.forEach(function (c) {
      var items = c.sp.wsRange.items, u = items[c.up], w = items[c.dn];
      if (u && c.ub >= view.top - CONVO_RESTORE_MARGIN) {
        var du = Math.max(0, center - c.ub, c.ub - u.s - center);
        if (!best || du < best.d) best = { c: c, up: true, it: u, d: du };
      }
      if (w && c.dt <= view.bottom + CONVO_RESTORE_MARGIN) {
        var dw = Math.max(0, center - c.dt - w.s, c.dt - center);
        if (!best || dw < best.d) best = { c: c, up: false, it: w, d: dw };
      }
    });
    return best;
  }
