  function convoResidencyRead(box) {
    if (box.isConnected === false || doc.hidden) return;
    var pane = $("convo");
    if (!pane || !pane.contains(box)) return;
    var epoch = convoResidencyEpoch, ledger = convoResidencyLedger, rows = convoResidencyRows;
    var cap = ledger ? ledger.limits().convoEntries : ENTRY_CAP;
    var dirty = convoDirty, acct = [], gone = [], leases = [], held = new Map();
    var wbMembership = [], wbRemoved = [];
    convoDirty = new Map();
    // Records pending here come from other writers: rescan membership.
    if (convoResidencyObserver && convoResidencyObserver.takeRecords().length) convoScan = true;
    if (convoScan || !convoResidencyObserver) {
      var next = new Map(), spacers = new Map();
      convoScan = false;
      for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
        var k = c.getAttribute("data-entry"), prev = k && rows.get(k);
        if (!k) continue;
        if (c.wsRange) {
          spacers.set(c, c);
          if (!convoSpacers.has(c)) wbMembership.push({ row: c, hidden: false });
          continue;
        }
        if (prev && prev.node === c) { next.set(k, prev); continue; }
        next.set(k, { node: c, count: ledger ? ledger.countDomNodes(c) : 0, sig: prev ? prev.sig : "", fresh: true });
        acct.push(k); dirty.set(c, c);
        wbMembership.push({ row: c, hidden: convoDateRowHidden(c) });
      }
      rows.forEach(function (old, k) {
        if (!next.has(k)) { gone.push(k); wbRemoved.push(old.node); }
      });
      convoSpacers.forEach(function (old) { if (!spacers.has(old)) wbRemoved.push(old); });
      convoResidencyRows = rows = next; convoSpacers = spacers;
    }
    var sel = convoSelected(box), check = new Map(dirty);
    // The write pass re-checks rows through the Selection API only while a
    // selection is open: after each eviction or restore write, isCollapsed
    // forces a layout. With none open, the read pass's empty set is exact.
    var liveSel = window.getSelection && window.getSelection(), writeSel = liveSel && !liveSel.isCollapsed ? null : sel;
    sel.forEach(function (row) { check.set(row, row); });
    convoLeased.forEach(function (k) { var e = rows.get(k); if (e) check.set(e.node, e.node); });
    check.forEach(function (row) {
      var k = row.getAttribute("data-entry"), e = rows.get(k);
      if (!e || e.node !== row) return;
      var reasons = convoEntryProtection(row, sel), sig = reasons.join(",");
      if (sig) held.set(k, k);
      if (sig !== e.sig || sig && e.fresh) leases.push({ k: k, reasons: reasons, sig: sig });
      e.fresh = false;
    });
    var M = rows.size, evict = [], restore = [], pass = { anchor: null }, view = null, top = 0;
    // Within the cap and with nothing to restore, no row can move: skip geometry.
    if (M > cap || convoSpacers.size) view = pane.getBoundingClientRect();
    if (view && view.bottom > view.top) {
      var nextTop = convoEdge(box, view, held, true, pass), nextBot = convoEdge(box, view, held, false, pass);
      var t = nextTop(), b = nextBot(), cursors = convoCursors(view);
      for (;;) {
        var far = t && (!b || t.d >= b.d) ? t : b, near = convoNearest(cursors, view);
        if (far && (M > cap || near && M >= cap && near.d < far.d)) {
          var style = window.getComputedStyle(far.node), v = style.display === "none" ? 0 : 1, m = v ? parseFloat(style.marginTop) || 0 : 0;
          var item = { k: far.k, at: far.node.getAttribute("data-at") || "", ts: convoDateRowTime(far.node), v: v, m: m,
            s: v ? far.rect.height + m + (parseFloat(style.marginBottom) || 0) : 0, sep: 0 };
          if (v) {
            var eh = convoDateHeaderOf(far.node);
            if (eh) {
              var ehs = window.getComputedStyle(eh), ehr = eh.getBoundingClientRect();
              var sep = ehr.height + (parseFloat(ehs.marginTop) || 0) + (parseFloat(ehs.marginBottom) || 0) + convoDateFlowGap(style);
              if (sep > 0) { item.sep = sep; item.s = Math.max(0, item.s - sep); }
            }
          }
          far.item = item;
          Array.prototype.push.apply(evict, far.hid); evict.push(far); M -= far.hid.length + 1;
          if (far === t) t = nextTop(); else b = nextBot();
        } else if (near && M < cap) {
          var cur = near.c, step = near.it.s + (near.it.v ? cur.sp.wsRange.gap : 0);
          restore.push(near.it.k); M++;
          if (near.up) { cur.up--; cur.ub -= step; } else { cur.dn++; cur.dt += step; }
        } else break;
      }
      var gap = evict.length ? parseFloat(window.getComputedStyle(box).rowGap) || 0 : 0;
    }
    var wbInitial = box.hasAttribute("data-wb-init") || (!box.wsWBReady && !box.wsWBNeighbors);
    var wbRows = wbInitial ? Array.prototype.map.call(box.children, function (row) {
      return { row: row, hidden: convoDateRowHidden(row) };
    }) : null;
    var dateWork = null, dateLayout = false;
    if (WsDateSep && (convoDateScan || acct.length || gone.length || evict.length || restore.length)) {
      dateWork = convoDatePlan(box, evict, restore);
      convoDateScan = false;
      dateLayout = dateWork.layoutChange;
      for (var ei = 0; ei < evict.length; ei++) if (evict[ei].item && evict[ei].item.sep > 0) dateLayout = true;
    } else if (convoDateScan) {
      convoDateScan = false;
    }
    var olderKey = convoOlderAnchorKey;
    if (restore.length || dateLayout || evict.length) {
      if (restore.length) while (t) t = nextTop();
      top = pane.scrollTop;
      // A prepended row can now peek into the gap above the reader's
      // original row. Hold the same reading body as the resize observer
      // for the pass that takes the date off that original row.
      var older = olderKey && dateLayout && top > 0 && !dateWork.want[olderKey] && rows.get(olderKey);
      if (older && convoDateHeaderOf(older.node)) {
        if (!view) view = pane.getBoundingClientRect();
        var rect = older.node.getBoundingClientRect();
        if (rect.bottom > view.top && rect.top < view.bottom) pass.anchor = { node: older.node, rect: rect };
      }
      if ((dateLayout || evict.length) && top > 0 && !pass.anchor) {
        if (!view) view = pane.getBoundingClientRect();
        if (view && view.bottom > view.top) pass.anchor = convoDateAnchor(box, view);
      }
      if (pass.anchor) pass.anchor.offset = convoReadingAnchorFlow(pass.anchor.node);
    }
    var exhausted = !!ledger && !ledger.canAutoExpand("conversation");
    if (!olderKey && !acct.length && !gone.length && !leases.length && !evict.length && !restore.length &&
        !wbInitial && !(dateWork && dateWork.ops.length) &&
        exhausted === !!convoManualLoad && convoSpacers.size === convoSpacerNodes) return;
    // Evict in document order so runs append to their neighbouring spacer.
    evict = evict.filter(function (x) { return x.down; }).concat(evict.filter(function (x) { return !x.down; }).reverse());
    var anchor = pass.anchor;
    wsWritePhase(function () {
      if (epoch !== convoResidencyEpoch || box.isConnected === false) return;
      if (olderKey === convoOlderAnchorKey) convoOlderAnchorKey = "";
      // Records pending before this write come from other writers; records
      // after it are this pass's own replacements and are discarded below.
      var external = convoResidencyObserver ? convoResidencyObserver.takeRecords().length : 0;
      // Hold planned restore HTML before eviction inserts can trim the
      // droppable cache; get() only refreshes LRU, it does not pin the entry.
      var restoreHTML = null;
      if (restore.length && convoEntryHTML) {
        restoreHTML = new Map();
        for (var ri = 0; ri < restore.length; ri++) {
          var rh = convoEntryHTML.get(restore[ri]);
          if (typeof rh === "string") restoreHTML.set(restore[ri], rh);
        }
      }
      wbRemoved.forEach(function (row) { if (row.parentNode !== box) convoWBRemove(box, row); });
      wbMembership.forEach(function (item) {
        if (item.row.parentNode === box) convoWBPut(box, item.row, item.hidden);
      });
      if (dateWork) dateWork.ops.forEach(function (op) {
        if (!convoDateApply(op.row, op.plan)) return;
        convoWBPut(box, op.row);
        if (ledger) {
          var de = rows.get(op.key);
          if (de && de.node === op.row) {
            de.count = ledger.countDomNodes(op.row);
            ledger.setSurfaceItemNodes("conversation", op.key, de.count);
          }
        }
      });
      function lease(k, reasons, sig) {
        var e = rows.get(k);
        if (!e) return;
        e.sig = sig; if (sig) convoLeased.add(k); else convoLeased.delete(k);
        ledger.syncOwnerLeases(convoEntryOwner(k), "conversation", reasons.map(function (reason) { return { reason: reason, nodes: e.count }; }));
      }
      if (ledger) {
        gone.forEach(function (k) {
          convoLeased.delete(k);
          ledger.deleteSurfaceItemNodes("conversation", k); ledger.disposeOwner(convoEntryOwner(k));
        });
        acct.forEach(function (k) { var e = rows.get(k); if (e) ledger.setSurfaceItemNodes("conversation", k, e.count); });
        leases.forEach(function (l) { lease(l.k, l.reasons, l.sig); });
      }
      evict.forEach(function (item) {
        var row = item.node;
        if (!convoEntryHTML || row.parentNode !== box || convoEntryProtection(row, writeSel).length) return;
        convoDateApply(row, null);
        var html = row.outerHTML;
        convoEntryHTML.set(item.k, html, { bytes: html.length * 2 });
        convoEvictInto(box, row, item.item, gap);
        rows.delete(item.k); convoLeased.delete(item.k);
        if (ledger) { ledger.deleteSurfaceItemNodes("conversation", item.k); ledger.disposeOwner(convoEntryOwner(item.k)); }
      });
      var cold = null, dateReconcile = false, overflowAnchor = pane.style.overflowAnchor, keys = entryKeys(box);
      var compensate = restore.length || ((dateLayout || evict.length) && pass.anchor && top > 0);
      if (compensate) pane.style.overflowAnchor = "none";
      restore.forEach(function (k) {
        var sp = keys[k], html = restoreHTML && restoreHTML.get(k);
        // Only a key that was assigned a planned header needs a follow-up
        // reconciliation pass when it cannot mount; cold entries excluded by
        // the planner must not requeue residency.
        var planned = !!(dateWork && dateWork.want[k]);
        if (!sp || !sp.wsRange || sp.parentNode !== box) { if (planned) dateReconcile = true; return; }
        if (typeof html !== "string") {
          if (planned) dateReconcile = true;
          if (!cold) cold = { k: k, cursor: convoAfter(sp, k) };
          return;
        }
        var row = entryRowNode(html, k);
        if (!row || !(sp = convoIsolate(box, sp, k))) { if (planned) dateReconcile = true; return; }
        if (dateWork) convoDateApply(row, dateWork.want[k] || null);
        convoWBRemove(box, sp);
        box.replaceChild(row, sp); convoSpacers.delete(sp); keys[k] = row;
        convoWBPut(box, row);
        convoEntryHTML.delete(k);
        rows.set(k, { node: row, count: ledger ? ledger.countDomNodes(row) : 0, sig: "" });
        if (ledger) {
          ledger.setSurfaceItemNodes("conversation", k, rows.get(k).count);
          var reasons = convoEntryProtection(row, writeSel);
          if (reasons.length) lease(k, reasons, reasons.join(","));
        }
        if (typeof convoFrameScan === "function") convoFrameScan(row);
        if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(row);
      });
      if (wbRows) {
        var wbIndex = convoWBIndex(box);
        wbRows.forEach(function (item) {
          if (item.row.parentNode === box) convoWBPut(box, item.row, item.hidden);
        });
        // Missing generated modules degrade to separate cards, never a wrong
        // cross-midnight seam, and must not leave the feed hidden.
        if (!wbIndex) Array.prototype.forEach.call(box.children, function (row) {
          convoWBFlag(row, "data-wb-cont", false); convoWBFlag(row, "data-wb-cont-next", false);
        });
        box.wsWBReady = true;
        box.removeAttribute("data-wb-init");
      }
      if (ledger && convoSpacers.size !== convoSpacerNodes) {
        convoSpacerNodes = convoSpacers.size;
        ledger.setSurfaceItemNodes("conversation", "~spacers", convoSpacerNodes);
      }
      if (compensate) {
        // Read after the restored/date-adjusted HTML lays out; never measure in the write.
        wsReadPhase(function () {
          if (epoch !== convoResidencyEpoch) return;
          var current = pane.scrollTop, delta = 0;
          if (anchor && anchor.node.parentNode === box) {
            var after = anchor.node.getBoundingClientRect();
            delta = after.top + convoReadingAnchorFlow(anchor.node) - (anchor.rect.top + (anchor.offset || 0));
          }
          wsWritePhase(function () {
            if (epoch !== convoResidencyEpoch) return;
            if (delta && current === top && (top > 0 || restore.length)) pane.scrollTop = current + delta;
            pane.style.overflowAnchor = overflowAnchor;
          });
        });
      }
      exhausted = convoResidencyLedger && !convoResidencyLedger.canAutoExpand("conversation");
      if (exhausted && !convoManualLoad) {
        convoManualLoad = doc.createElement("button");
        convoManualLoad.type = "button";
        convoManualLoad.className = "rp";
        convoManualLoad.textContent = wsT("js.wb.stream.older");
        convoManualLoad.addEventListener("click", function () {
          var opts = { force: true, skipNearTop: true };
          if (typeof convoManualLoad.wsCursor === "string") opts.residencyCursor = convoManualLoad.wsCursor;
          fetchHistoryPage(opts);
        });
        box.parentNode.insertBefore(convoManualLoad, box);
      } else if (!exhausted && convoManualLoad) { convoManualLoad.remove(); convoManualLoad = null; }
      if (convoManualLoad) convoManualLoad.wsCursor = cold ? cold.cursor : undefined;
      if (cold && !convoColdPending && (!convoResidencyLedger || convoResidencyLedger.canAutoExpand("conversation"))) {
        convoColdPending = cold.k;
        fetchHistoryPage({ force: true, skipNearTop: true, residencyCursor: cold.cursor }).then(function () {
          if (epoch === convoResidencyEpoch) convoColdPending = "";
        });
      }
      if (convoResidencyObserver) convoResidencyObserver.takeRecords();
      if (dateReconcile && WsDateSep) { convoDateScan = true; queueConvoResidency(box); }
      if (external) { convoScan = true; queueConvoResidency(box); }
    });
  }
  function queueConvoResidency(box) {
    box = box || entriesBox();
    if (!box) return;
    if (box !== convoResidencyBox) {
      wsWritePhase(function () { convoResidencyWatch(box); queueConvoResidency(box); }, { owner: "conversation-residency", key: "watch" });
      return;
    }
    wsReadPhase(function () { if (box === convoResidencyBox) convoResidencyRead(box); }, { owner: "conversation-residency", key: "rolling" });
  }
  // The tracker also uses merge/evict with a separate box and no history route.
  // Preserve its existing newest-only cap.
  function trimTrackerEntries(box) {
    var keys = entryKeys(box), n = Object.keys(keys).length - ENTRY_CAP;
    if (n <= 0) return false;
    for (; n > 0; n--) {
      var c = box.firstElementChild;
      while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.nextSibling;
      if (!c) break;
      while (c.previousElementSibling) box.removeChild(c.previousElementSibling);
      delete keys[c.getAttribute("data-entry")];
      convoWBRemove(box, c); box.removeChild(c);
    }
    var oldest = box.firstElementChild;
    while (oldest && (!oldest.getAttribute || !oldest.getAttribute("data-entry"))) oldest = oldest.nextSibling;
    if (oldest) {
      while (oldest.previousElementSibling) box.removeChild(oldest.previousElementSibling);
    }
    return true;
  }
  function evictEntries(box) {
    if (box !== entriesBox()) return trimTrackerEntries(box);
    queueConvoResidency(box);
    return false; // Spacers preserve the history floor/cursor: no histReset.
  }
  if (typeof onSessionReset === "function") onSessionReset(function () { convoResidencyClear(); });
  if (typeof onSessionBoot === "function") onSessionBoot(function () { queueConvoResidency(); });
  if (typeof doc !== "undefined" && doc.addEventListener) {
    ["focusin", "focusout", "input", "change", "selectionchange", "compositionstart", "compositionend", "ws-entries-merged", "ws-history-page", "visibilitychange"].forEach(function (name) {
      doc.addEventListener(name, function (event) {
        // Protection only changes for rows of this box (or while one holds a
        // lease): unrelated document events queue no residency work.
        var box = convoResidencyBox, sel = name === "selectionchange" && window.getSelection && window.getSelection();
        if (/^(focus|input|change|compo)/.test(name)) {
          var row = box && convoRowOf(box, event.target);
          if (row) {
            convoDirty.set(row, row);
            if (name.indexOf("composition") === 0) row.wsConvoComposing = name === "compositionstart";
          } else if (!convoLeased.size) return;
        } else if (name === "selectionchange" && !convoLeased.size && !convoSelIn(box, sel)) return;
        queueConvoResidency();
      });
    });
    if (convoResidencyLedger) convoResidencyLedger.onExhaustionChange(function () { queueConvoResidency(); });
    queueConvoResidency();
  }
  // Canonical transport inputs never come from the formatted, history-extended
  // live DOM. A full event establishes the shell and newest window; a delta
  // replaces complete single keyed rows and may advance the server window.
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
      rows[key] = { html: n.outerHTML, node: n }; order.push(key);
      n.replaceWith(doc.createComment("ws-entry-row-" + (order.length - 1)));
      return false;
    })) return null;
    var holder = doc.createElement("div"); holder.appendChild(src);
    return { shell: holder.innerHTML, order: order, rows: rows, shellNode: { node: holder }, entrySource: {} };
  }
  function entryRowNode(html, key) {
    if (typeof html !== "string" || html.indexOf("<!--ws-entry-row-") >= 0) return null;
    var src = frag(html), n = src.firstElementChild;
    return src.childNodes.length === 1 && n && n.getAttribute("data-entry") === key && !n.matches(".centries") && !n.querySelector(".centries") ? n : null;
  }
  function entryInputPatch(base, ev) { return entryInputDelta(base, ev); }
  function entryInputHTML(input) { return keyedInputHTML(input, ENTRY_SLOT); }

  // mergeEntriesRegion applies an entries region event: the title bar (its
  // counts and model-history source) is synced, and the entries are merged.
  // A window past a gap starts the box over. Every merge rolls the mounted
  // window around the reading anchor; scalar spacers preserve its cursors.
  function mergeEntriesRegion(el, html, pin, previous) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convo", "mergeEntriesRegion") : null;
    try {
      var next = typeof html === "string" ? null : html, box = entriesBox(), changed = Object.create(null);
      // Without a rendered baseline, the differing full's same-key rows may
      // have changed since page render (or an unparseable full). The swap owner
      // already bypasses this merge for equal hashes, preserving no-remount.
      if (next) next.order.forEach(function (key) {
        if (!previous || !previous.rows[key] || previous.rows[key].html !== next.rows[key].html) changed[key] = true;
      });
      // A full followed by a delta before this frame still owns gap detection.
      // Only deltas descended from the displayed full can extend its history.
      if (box && next && previous && ((next.delta && next.entrySource === previous.entrySource) || (next.shell === previous.shell && keyedSame(next.order, previous.order)))) {
        if (next.shell !== previous.shell) {
          var shell = next.shellNode && next.shellNode.node;
          if (next.shellNode) next.shellNode.node = null;
          if (!shell) { shell = doc.createElement("div"); shell.innerHTML = next.shell; }
          var oldHead = el.querySelector(".thead"), newHead = shell.querySelector(".thead");
          if (oldHead && newHead) { oldHead.replaceWith(newHead); fmtTimes(newHead); }
        }
        if (gappedKey(box, next.order[0])) { resetEntries(box); histReset(); }
        var incoming = doc.createElement("div"), have = entryKeys(box), floor = entryFloor(box);
        next.order.forEach(function (key) {
          if ((!have[key] || changed[key]) && !underFloor(key, next.rows[key].html, floor)) incoming.appendChild(keyedRowTake(next.rows[key], key, entryRowNode));
        });
        // entryKeys is mutable: capture only incoming fresh keys before merging.
        var fresh = Object.create(null);
        Array.prototype.forEach.call(incoming.children, function (n) {
          var k = n.getAttribute("data-entry"); if (k && !have[k]) fresh[k] = true;
        });
        var inserted = mergeEntries(box, incoming, changed);
        inserted.forEach(sweepOutImgs); mermaid(inserted); math(inserted);
        if (typeof convMotionSync === "function") convMotionSync("entries", inserted.filter(function (n) { return !!fresh[n.getAttribute("data-entry")]; }));
        if (evictEntries(box)) histReset();
        var oldestA = firstEntryEl(box);
        emitAuditEvent("ws-entries-merged", { oldestAt: oldestA ? (oldestA.getAttribute("data-at") || "") : "", empty: !oldestA });
        return;
      }
      var src = next ? keyedInputNodes(next, "ws-entry-row-", entryRowNode) : frag(html), head = el.querySelector(".thead"), nhead = src.querySelector(".thead");
      var nbox = src.querySelector(".centries");
      if (!box || !nbox) {
        el.replaceChildren.apply(el, Array.from(src.childNodes)); restoreOpen(el); fmtTimes(el); sweepOutImgs(el); mermaid(el); math(el); if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(el); hydrateRestoreBundles(el); syncPairedToolRows(entriesBox()); histReset();
        var freshBox = entriesBox(), freshOld = firstEntryEl(freshBox);
        convoDateScan = true;
        if (freshBox) queueConvoResidency(freshBox);
        if (typeof convMotionEngine !== "undefined" && convMotionEngine) convMotionEngine.syncEntries([freshBox], false);
        emitAuditEvent("ws-entries-merged", { oldestAt: freshOld ? (freshOld.getAttribute("data-at") || "") : "", empty: !freshOld });
        return;
      }
      if (head && nhead) { head.parentNode.replaceChild(nhead, head); fmtTimes(nhead); }
      if (gapped(box, nbox)) { resetEntries(box); histReset(); }
      var floor = entryFloor(box);
      if (floor) Array.prototype.slice.call(nbox.children).forEach(function (n) { var k = n.getAttribute("data-entry"); if (k && underFloor(k, n, floor)) nbox.removeChild(n); });
      var had = entryKeys(box), fresh = Object.create(null);
      Array.prototype.forEach.call(nbox.children, function (n) {
        var k = n.getAttribute("data-entry"); if (k && !had[k]) fresh[k] = true;
      });
      var added = mergeEntries(box, nbox, changed);
      added.forEach(sweepOutImgs);
      mermaid(added);
      math(added);
      if (typeof convMotionSync === "function") convMotionSync("entries", added.filter(function (n) { return !!fresh[n.getAttribute("data-entry")]; }));
      if (evictEntries(box)) histReset();
      var oldestB = firstEntryEl(box);
      emitAuditEvent("ws-entries-merged", { oldestAt: oldestB ? (oldestB.getAttribute("data-at") || "") : "", empty: !oldestB });
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }

