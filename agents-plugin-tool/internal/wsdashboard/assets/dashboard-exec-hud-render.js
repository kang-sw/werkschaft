  // xhLayoutNow schedules a phase-pure layout pass (wsReadPhase -> wsWritePhase,
  // with an out-of-flow visibility:hidden probe write phase only on width cache
  // misses) so ResizeObserver callbacks never force synchronous reflows or flash
  // overflow chips.
  function xhLayoutNow() {
    var list = xhVis, st = xhStrip, all = st ? st.total : list.length, quiet = !all;
    var gen = typeof xhLayoutGen === "number" ? ++xhLayoutGen : 1;
    var owner = typeof xhPhaseOwner !== "undefined" ? xhPhaseOwner : xhLayoutNow;
    if (quiet && !xhHidden) {
      wsWritePhase(function () {
        if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
        if (typeof xhClearProbes === "function") xhClearProbes();
        xhMore.hidden = true;
        xhShown = [];
        xhFoldN = 0;
        xhFoldSet(null);
        xhAgg.classList.remove("compact");
        xhAgg.hidden = true;
        xhGroup.hidden = true;
        xhGroup.classList.remove("fresh");
        xhLastDecision = "empty";
        xhPendingHeld = null;
        if (typeof xhPendingHeldFrom !== "undefined") xhPendingHeldFrom = null;
        if (typeof xhTipFollowPending !== "undefined" && xhTipFollowPending) { xhTipFollowPending = false; if (typeof xhTipFollow === "function") xhTipFollow(); }
      }, { owner: owner, key: "layout", gen: gen });
      return;
    }
    var attn = quiet ? null : xhWorst(st.worst), lead = quiet ? null : (st.lead || list[0]);
    var moreKey = quiet ? "" : "+" + all;
    var aggKey = quiet ? "q:" + xhHidden : "a:" + all + "|" + (attn ? attn[0] : "") + "|" + (lead ? lead.id + ":" + (typeof xhSt === "function" ? xhSt(lead) : "") + ":" + (lead.origin || "") : "");
    var uncachedSlots = [], probeSlots = [], needMore = !quiet && (!(xhMoreW > 0) || xhMoreWKey !== moreKey);
    var needAgg = !(xhAggW > 0) || xhAggWKey !== aggKey;
    if (!quiet) {
      for (var u = 0; u < xhSlots.length; u++) {
        if (!(xhSlots[u].w > 0)) {
          uncachedSlots.push(xhSlots[u]);
          if (xhGroup.hidden || xhSlots[u].el.hidden) probeSlots.push(xhSlots[u]);
        }
      }
    }
    var needProbe = probeSlots.length > 0 || needMore || needAgg;
    function buildAgg() {
      if (xhAggBuiltKey === aggKey) return;
      xhAggBuiltKey = aggKey;
      xhAgg.textContent = "";
      if (quiet) {
        xhAgg.className = "xchip xagg quiet";
        var qn = xhEl("span", "xnode");
        qn.appendChild(xhEl("span", "xemb", ">_"));
        xhAgg.appendChild(qn);
        xhAgg.appendChild(xhEl("span", "xst mute", wsT("js.xhud.agg.ended", String(xhHidden))));
        xhAgg.setAttribute("aria-label", wsT("js.xhud.agg.aria", String(xhHidden)));
      } else {
        xhAgg.className = "xchip xagg";
        xhAgg.appendChild(xhNode(lead));
        xhAgg.appendChild(xhEl("span", "xn", String(all)));
        if (attn) xhAgg.appendChild(xhEl("span", "xst " + attn[0], attn[1]));
        xhAgg.setAttribute("aria-label", wsT("js.xhud.agg.aria", String(all)));
      }
    }
    function runRead(probed) {
      wsReadPhase(function () {
        if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
        if (probed || uncachedSlots.length) {
          for (var j = 0; j < uncachedSlots.length; j++) {
            var sw = uncachedSlots[j].el.offsetWidth;
            if (sw > 0) uncachedSlots[j].w = sw;
          }
        }
        if (probed) {
          if (needMore) {
            var mw0 = xhMore.offsetWidth;
            if (mw0 > 0) { xhMoreW = mw0; xhMoreWKey = moreKey; }
          }
          if (needAgg) {
            var aw0 = xhAgg.offsetWidth;
            if (aw0 > 0) {
              var node = xhAgg.firstChild, ast = window.getComputedStyle(xhAgg);
              xhAggW = aw0;
              xhCompactW = (node ? node.offsetWidth : 0) + (parseFloat(ast.paddingLeft) || 0) + (parseFloat(ast.borderLeftWidth) || 0) + (parseFloat(ast.borderRightWidth) || 0);
              xhAggWKey = aggKey;
            }
          }
        }
        var cb = ((composer.parentNode && composer.parentNode.querySelector(".cbadges")) || composer.querySelector(".cbadges")), ib = $("ibadge"), sib = 0, cnt = 0;
        [$("bgbadge"), $("monbadge"), $("sbadge"), $("hbadge"), $("cronbadge"), $("ucmdbadge"), $("scbadge")].forEach(function (x) { if (x && !x.hidden) { sib += Math.max(x.offsetWidth, x.scrollWidth); cnt++; } });
        // Only the viewport of the stamp scroller competes with exec pills.
        var stamps = $("rsbadges");
        if (stamps && !stamps.hidden) { sib += stamps.offsetWidth; cnt++; }
        var avail = (cb ? cb.clientWidth : composer.clientWidth) - (ib ? ib.offsetWidth + 8 : 0) - sib - cnt * XH_GAP;
        var narrow = composer.clientWidth <= XH_NARROW_PX;
        var mw = quiet ? 0 : (xhMoreW || 0), aggW = xhAggW || 0, compactW = xhCompactW || 0;
        var n = 0;
        if (!quiet) {
          n = xhSlots.length;
          var total = function (k) { var sum = 0; for (var i = 0; i < k; i++) sum += (xhSlots[i].w || 0) + (i ? XH_GAP : 0); if (k < all) sum += (k ? XH_GAP : 0) + mw; return sum; };
          while (n > 1 && total(n) > avail) n--;
          if (n === 1 && total(1) > avail) n = 0;
          if (narrow) n = 0;
        }
        var foldN = quiet ? xhHidden : all - n;
        var aggCompact = n === 0 && aggW > avail;
        var hideGroup = aggCompact && compactW > avail;
        var decision = (quiet ? "q" : "a") + "|" + n + "|" + foldN + "|" + aggKey + "|" + (aggCompact ? 1 : 0) + "|" + (hideGroup ? 1 : 0);
        wsWritePhase(function () {
          if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
          var held = xhGroup.contains && xhGroup.contains(doc.activeElement) ? doc.activeElement : null;
          var hadProbes = !!(probed || (typeof xhProbed !== "undefined" && xhProbed.length));
          if (hadProbes && typeof xhClearProbes === "function") xhClearProbes();
          var fold = foldN ? xhFoldKey(xhNow, quiet ? 0 : n) : null;
          var foldMark = fold ? fold.key[1] : "";
          var fullDecision = decision + "|" + foldMark;
          if (!hadProbes && fullDecision === xhLastDecision && xhAggBuiltKey === aggKey && !xhGroup.classList.contains("fresh")) {
            xhShown = quiet ? [] : list.slice(0, n);
            xhFoldN = foldN;
            xhFoldSet(fold);
            if (xhPendingHeld !== null && xhGroup.contains && !xhGroup.contains(doc.activeElement) && (typeof xhPendingHeldFrom === "undefined" || doc.activeElement === xhPendingHeldFrom || !doc.activeElement || doc.activeElement === doc.body)) {
              var backSame = (xhPendingHeld && xhGroup.querySelector('.xchip[data-xid="' + xhPendingHeld + '"], [data-xkind="' + xhPendingHeld + '"]')) || null;
              if (!backSame || backSame.hidden || (backSame.closest && backSame.closest("[hidden]"))) backSame = typeof xhButtons === "function" ? xhButtons()[0] : null;
              if (backSame && backSame.focus) backSame.focus();
            }
            xhPendingHeld = null;
            if (typeof xhPendingHeldFrom !== "undefined") xhPendingHeldFrom = null;
            if (typeof xhTipFollowPending !== "undefined" && xhTipFollowPending) { xhTipFollowPending = false; if (typeof xhTipFollow === "function") xhTipFollow(); }
            return;
          }
          xhLastDecision = fullDecision;
          buildAgg();
          if (quiet) {
            xhShown = [];
            xhFoldN = xhHidden;
            xhFoldSet(fold);
            xhMore.hidden = true;
            xhAgg.hidden = hideGroup;
            xhGroup.hidden = hideGroup;
          } else {
            xhShown = list.slice(0, n);
            xhFoldN = foldN;
            xhFoldSet(fold);
            xhSlots.forEach(function (s, k) { s.el.hidden = k >= n; });
            xhMore.hidden = n === 0 || !foldN;
            xhAgg.hidden = n !== 0 || hideGroup;
            xhGroup.hidden = hideGroup;
            if (n > 0 && foldN) xhMoreDraw(foldMark);
          }
          if (aggCompact) xhAgg.classList.add("compact"); else xhAgg.classList.remove("compact");
          xhGroup.classList.remove("fresh");
          xhRove();
          if (typeof xhTipFollowPending !== "undefined" && xhTipFollowPending) {
            xhTipFollowPending = false;
            if (typeof xhTipFollow === "function") xhTipFollow();
          } else if (xhTip && !xhTip.hidden) {
            if (xhTipKind === "job") {
              var hs = xhSlotById[xhTipFor];
              if (!hs || hs.el.hidden || xhGroup.hidden) xhHideTip();
            } else if ((xhTipKind === "more" && xhMore.hidden) || (xhTipKind === "agg" && xhAgg.hidden) || xhGroup.hidden) {
              xhHideTip();
            }
          }
          if (held && (held.hidden || held.isConnected === false || (held.closest && held.closest("[hidden]")))) {
            if (typeof xhFocusStrip === "function") xhFocusStrip("");
          } else if (xhPendingHeld !== null && xhGroup.contains && !xhGroup.contains(doc.activeElement) && (typeof xhPendingHeldFrom === "undefined" || doc.activeElement === xhPendingHeldFrom || !doc.activeElement || doc.activeElement === doc.body)) {
            var back = (xhPendingHeld && xhGroup.querySelector('.xchip[data-xid="' + xhPendingHeld + '"], [data-xkind="' + xhPendingHeld + '"]')) || null;
            if (!back || back.hidden || (back.closest && back.closest("[hidden]"))) back = typeof xhButtons === "function" ? xhButtons()[0] : null;
            if (back && back.focus) back.focus();
          }
          xhPendingHeld = null;
          if (typeof xhPendingHeldFrom !== "undefined") xhPendingHeldFrom = null;
        }, { owner: owner, key: "write", gen: gen });
      }, { owner: owner, key: "read", gen: gen });
    }
    if (needProbe) {
      wsWritePhase(function () {
        if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
        if (xhGroup.hidden && typeof xhProbeOn === "function") xhProbeOn(xhGroup);
        if (needAgg) {
          buildAgg();
          xhAgg.classList.remove("compact");
          if (typeof xhProbeOn === "function") xhProbeOn(xhAgg); else xhAgg.hidden = false;
        }
        if (needMore) {
          xhMore.textContent = moreKey;
          if (typeof xhProbeOn === "function") xhProbeOn(xhMore); else xhMore.hidden = false;
        }
        for (var p = 0; p < probeSlots.length; p++) {
          if (typeof xhProbeOn === "function") xhProbeOn(probeSlots[p].el); else probeSlots[p].el.hidden = false;
        }
        runRead(true);
      }, { owner: owner, key: "prep", gen: gen });
    } else {
      runRead(false);
    }
  }
  // foldKey: what the fold draws at the drawn count n, as plain values
  // compared one by one: the folded rows' corner mark (the model's failure and
  // warning totals past n) and the tooltip's few rows, the first of which is
  // what a click on +N or the aggregate opens. Output counters are not among
  // them, so output alone redraws nothing. Bounded: the model's fold totals
  // and six rows, never the history.
  function xhFoldKey(now, n) {
    var key = [n, xoModel.strip(now, 0, n).worst || ""], rows = xoModel.foldedJobs(n, 6);
    rows.forEach(function (j) { key.push(j.id, j.origin || "", j.command || "", xhSt(j), j.exit_code, j.signal); });
    return { key: key, jobs: rows };
  }
  function xhFoldSet(k) {
    xhFoldSeen = k ? k.key : null;
    xhFolded = k ? k.jobs : [];
  }
  // refold: the fold follows the model between layouts. A folded job can be
  // replaced or changed while the strip's counts, lead, first chip and overall
  // mark stay; its target, corner mark and rows are read again at the drawn
  // count and written only where a value differs. Nothing is measured: +N is
  // measured without its corner mark. Returns whether the fold changed.
  function xhRefold(now) {
    if (!xhFoldN || !xoModel) return false;
    var k = xhFoldKey(now, xhShown.length), old = xhFoldSeen, i;
    if (old && old.length === k.key.length) {
      for (i = 0; i < old.length && old[i] === k.key[i]; i++);
      if (i === old.length) return false;
    }
    xhFoldSet(k);
    if (xhMore && !xhMore.hidden && (!old || old[1] !== k.key[1])) xhMoreDraw(k.key[1]);
    return true;
  }
  // moreDraw: +N's count and the corner mark of its folded rows.
  function xhMoreDraw(worst) {
    var at = xhWorst(worst);
    xhMore.textContent = "+" + xhFoldN;
    xhMore.setAttribute("aria-label", wsT("js.xhud.more.aria", String(xhFoldN)));
    if (at) xhMore.appendChild(xhEl("span", "xbadge " + at[0], at[1]));
  }
  // The group is a toolbar: one tab stop (the active chip), arrows move.
  function xhButtons() {
    return xhGroup ? q(".xchip, .xmore", xhGroup).filter(function (b) { return !b.hidden && !b.closest("[hidden]"); }) : [];
  }
  function xhRove() {
    var btns = xhButtons();
    if (!btns.length) return;
    var cur = btns.filter(function (b) { return b === doc.activeElement; })[0] || btns.filter(function (b) { return b.getAttribute("data-xid") === xhActive && xhActive; })[0] || btns[0];
    btns.forEach(function (b) { b.tabIndex = b === cur ? 0 : -1; });
  }
  // --- tooltip -----------------------------------------------------------------
  function xhTipEl() {
    if (xhTip) return xhTip;
    xhTip = xhEl("div", "xtip");
    xhTip.hidden = true;
    xhTip.setAttribute("role", "tooltip");
    xhTip.id = "xtip";
    composer.appendChild(xhTip);
    return xhTip;
  }
  function xhShowTip(kind, id, anchor) {
    var tip = xhTipEl();
    xhTipFor = id || kind;
    xhTipKind = kind;
    tip.textContent = "";
    if (kind === "job") {
      var j = xoModel && xoModel.get(id);
      if (!j) return xhHideTip();
      var head = xhEl("div", "xtt-head");
      head.appendChild(xhNode(j));
      head.appendChild(xhEl("span", "xtt-title", j.id));
      head.appendChild(xhEl("span", "xtt-own", xhOwnerLabel(j)));
      head.appendChild(xhEl("span", "xtt-pill " + xhTone(j), xhStateText(j)));
      if (j.lock_priority === "user") head.appendChild(xhEl("span", "xtt-pill", wsT("js.lk.prio.user")));
      if (j.lock_exclusive) head.appendChild(xhEl("span", "xtt-pill warn", wsT("js.lk.exclusive")));
      if (j.lock_job_breakaway) head.appendChild(xhEl("span", "xtt-pill warn", wsT("js.lk.breakaway")));
      tip.appendChild(head);
      var box = xhEl("div", "xtt-cmdbox");
      box.appendChild(xhEl("pre", "xtt-cmd", j.command));
      tip.appendChild(box);
      var kv = xhEl("dl", "xtt-kv");
      function row(k, v, mono) { kv.appendChild(xhEl("dt", null, wsT(k))); var dd = xhEl("dd", mono ? "mono" : null, v); kv.appendChild(dd); return dd; }
      if (j.cwd) row("js.xhud.k.cwd", j.cwd, true);
      var ended = xhEnded(j), elapsed = row(ended ? "js.xhud.k.ran" : "js.xhud.k.el", xhFmtElapsed((ended ? xhEndedAt(j) : Date.now()) - j.started_at));
      if (!ended) elapsed.setAttribute("data-xsince", String(j.started_at));
      row("js.xhud.k.started", xhFmtClock(j.started_at));
      row("js.xhud.k.owner", j.origin === "user" ? wsT("js.xhud.own.user.long") : wsT("js.xhud.own.agent"));
      tip.appendChild(kv);
      var s = xhSt(j), note = "";
      if (s === "lost") note = wsT("js.xhud.tt.lost");
      else if (s === "nostart") note = wsT("js.xhud.tt.nostart");
      // The backend's reason (e.g. "timed out after timeout_sec=30") when present; else the generic explanation.
      else if (s === "timed_out") note = j.error || wsT("js.xhud.tt.timed_out");
      else if (s === "stopped" && j.stopped_by_user) note = xhStoppedNote(j);
      if (note) tip.appendChild(xhEl("div", "xtt-note", note));
      if (j.lock_notice) tip.appendChild(xhEl("div", "xtt-note", wsT("js.lk.tip.notice", j.lock_notice)));
      tip.appendChild(xhEl("div", "xtt-hint", j.origin === "user" ? wsT("js.xhud.tt.hint.user") : wsT("js.xhud.tt.hint.run")));
    } else {
      var list = xhFolded, h2 = xhEl("div", "xtt-head");
      h2.appendChild(xhEl("span", "xtt-title", kind === "agg" ? wsT("js.xhud.tt.agg", String(xhFoldN)) : wsT("js.xhud.tt.more", String(xhFoldN))));
      tip.appendChild(h2);
      var kv2 = xhEl("dl", "xtt-kv");
      list.slice(0, 6).forEach(function (j) {
        kv2.appendChild(xhEl("dt", null, xhOwnerLabel(j)));
        kv2.appendChild(xhEl("dd", "mono", xhCmdHead(j.command) + " · " + (xhEnded(j) ? xhShortText(j) : xhFmtElapsed(Date.now() - j.started_at))));
      });
      tip.appendChild(kv2);
      tip.appendChild(xhEl("div", "xtt-hint", wsT("js.xhud.tt.hint.run")));
    }
    var wasHidden = tip.hidden;
    if (wasHidden && tip.style) tip.style.visibility = "hidden";
    tip.hidden = false;
    if (anchor) anchor.setAttribute("aria-describedby", tip.id);
    var tipGen = ++xhTipGen;
    wsReadPhase(function () {
      if (tipGen !== xhTipGen || !xhTip || xhTip.hidden) return;
      var ref = anchor && anchor.isConnected !== false ? anchor : xhGroup;
      if (!ref || !composer) return;
      var a = ref.getBoundingClientRect(), c = composer.getBoundingClientRect(), bound = (composer.parentElement || composer).getBoundingClientRect(), tr = xhTip.getBoundingClientRect();
      var left = a.left - c.left + a.width / 2 - tr.width / 2;
      left = Math.max(bound.left - c.left + 8, Math.min(left, bound.right - c.left - tr.width - 8));
      var top = Math.round(a.top - c.top - tr.height - 10);
      var leftPx = Math.round(left) + "px", topPx = top + "px";
      wsWritePhase(function () {
        if (tipGen !== xhTipGen || !xhTip || xhTip.hidden) return;
        xhTip.style.left = leftPx;
        xhTip.style.top = topPx;
        if (xhTip.style.visibility) xhTip.style.visibility = "";
      }, { owner: xhTipPhaseOwner, key: "place", gen: tipGen });
    }, { owner: xhTipPhaseOwner, key: "measure", gen: tipGen });
    if (!xhTick) xhRender(false);
  }
  // The tooltip's stop line: whether the owning agent was told.
  function xhStoppedNote(j) {
    if (j.origin === "user") return wsT("js.xhud.tt.stopped.user.none");
    if (j.stop_notice === "sent") return wsT("js.xhud.tt.stopped.user");
    if (j.stop_notice === "pending") return wsT("js.xhud.nt.sending");
    if (j.stop_notice === "closed") return wsT("js.xhud.nt.closed");
    if (j.stop_notice === "failed") return wsT("js.xhud.nt.failed");
    return wsT("js.xhud.st.stopped.user");
  }
  function xhHideTip() {
    xhTipGen++;
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(xhTipPhaseOwner);
    xhTipFor = "";
    xhTipKind = "";
    if (xhTip) {
      xhTip.hidden = true;
      if (xhTip.style && xhTip.style.visibility) xhTip.style.visibility = "";
    }
    if (xhGroup) q("[aria-describedby]", xhGroup).forEach(function (n) { n.removeAttribute("aria-describedby"); });
  }
  function xhTipFrom(c) {
    var kind = c.getAttribute("data-xkind") || "job";
    if (kind === "job" && xhPeekOpen() && xhPeekId() === c.getAttribute("data-xid")) return;
    if (kind === "job") xhShowTip("job", c.getAttribute("data-xid"), c);
    else xhShowTip(kind, "", c);
  }
  function xhChipOf(target) { return target && target.closest ? target.closest(".xchip, .xmore") : null; }
  function xhBindGroup(g) {
    g.addEventListener("mouseover", function (e) { var c = xhChipOf(e.target); if (c) { c.classList.add("is-hovered"); xhTipFrom(c); } });
    g.addEventListener("mouseout", function (e) { var c = xhChipOf(e.target); if (c && (!e.relatedTarget || !c.contains(e.relatedTarget))) { c.classList.remove("is-hovered"); xhHideTip(); } });
    g.addEventListener("focusin", function (e) { var c = xhChipOf(e.target); if (c) { xhActive = c.getAttribute("data-xid") || ""; xhRove(); xhTipFrom(c); } });
    g.addEventListener("focusout", function (e) { if (!e.relatedTarget || !g.contains(e.relatedTarget)) xhHideTip(); });
    g.addEventListener("click", function (e) {
      var st = e.target.closest && e.target.closest(".xstop");
      if (st) {
        e.preventDefault();
        var id = st.getAttribute("data-xid");
        if (st.getAttribute("data-xact") === "dismiss") xhDismiss(id);
        else xhAskStop(id, id);
        return;
      }
      var c = xhChipOf(e.target);
      if (!c) return;
      var kind = c.getAttribute("data-xkind"), id2 = kind ? (xhFolded[0] || (xoModel && xoModel.jobs("list", 0, 1)[0]) || {}).id : c.getAttribute("data-xid");
      if (!id2) return;
      if (xhPeekOpen() && xhPeekId() === id2 && !kind) { xhClosePeek(false); return; }
      xhOpenPeek(id2, kind ? "" : id2);
    });
    g.addEventListener("keydown", function (e) {
      var keys = { ArrowLeft: -1, ArrowRight: 1, Home: "first", End: "last" };
      if (!(e.key in keys)) return;
      var btns = xhButtons(), i = btns.indexOf(doc.activeElement);
      if (i < 0) return;
      e.preventDefault();
      var nx = keys[e.key] === "first" ? btns[0] : keys[e.key] === "last" ? btns[btns.length - 1] : btns[(i + keys[e.key] + btns.length) % btns.length];
      nx.focus();
    });
  }
  function xhDismiss(id) {
    xhDismissed[id] = true;
    xhSaveDismissed();
    xhHideTip();
    var ch = xoModel ? xoModel.dismiss(id) : [];
    var focusNext = xhGroup && xhGroup.contains(doc.activeElement);
    xhRender(false);
    if (ch.length) xhPeekJobsChanged({ reset: false, changed: ch, removed: [] });
    if (focusNext && !xhGroup.contains(doc.activeElement)) { var b = xhButtons()[0]; if (b) b.focus(); }
  }
  // --- the list ----------------------------------------------------------------
  // The owner model (dashboard-composer-exec.js) reads /exec/changes and calls
  // xhOnList with the model's update: only changed and removed IDs, so an idle
  // 304 or an empty delta draws nothing. Stale replies are the model's: every
  // list, output and stop read is issued a token, and a reply only lands while
  // its token is current (exec-hud-model.ts).
  function xhOnList(u) {
    if (!xhEnabled || xhAbsent || !u) return;
    if (u.removed.length) xhRetire(u.removed);
    // A full reset rebuilt every entry: in-flight stops are still in flight.
    if (u.reset) Object.keys(xhStopReq).forEach(function (id) { xoModel.setStopping(id, true); });
    if (u.reset || u.changed.length || u.removed.length) {
      xhRender(u.reset ? true : false, u.removed);
      xhPeekJobsChanged(u);
    }
    xhStopSettle();
  }
  // retire forgets what the page held for a job lifetime that left the list:
  // an eviction, or an ID a newer job reuses (the model then lists it both
  // removed and changed). Its stop in flight, its dismissal, its chip, and in
  // the peek its output offsets, confirmation, notice and toast go with it; a
  // late answer for it finds its marker gone and leaves the new row alone. A
  // reset lists as removed only the IDs it did not bring back, so the jobs it
  // kept keep all of this.
  function xhRetire(ids) {
    var dis = false;
    ids.forEach(function (id) {
      delete xhStopReq[id];
      if (xhDismissed[id]) { delete xhDismissed[id]; dis = true; }
      if (xhSlotById[id]) { xhSlotById[id].sig = ""; xhSig = ""; }
    });
    if (dis) xhSaveDismissed();
    if (typeof xhPeekRetire === "function") xhPeekRetire(ids);
  }
  function xhOnAbsent() {
    xhAbsent = true;
    xhUnmount();
  }
  // xhGet is a bounded GET: a request that never answers is aborted, so the
  // in-flight flag of its caller is released.
  var XH_REQ_MS = 10000;
  function xhGet(url) {
    var ac = window.AbortController ? new AbortController() : null, t = setTimeout(function () { if (ac) ac.abort(); }, XH_REQ_MS);
    var opts = { credentials: "same-origin", cache: "no-store" };
    if (ac) opts.signal = ac.signal;
    return fetch(url, opts).then(function (r) {
      if (r.status === 404 || r.status === 403) return { status: r.status, body: null };
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json().then(function (b) { return { status: r.status, body: b }; });
    }).then(function (v) { clearTimeout(t); return v; }, function (e) { clearTimeout(t); throw e; });
  }
  function xhFetch() {
    if (!xhEnabled || xhAbsent || typeof xoRefresh !== "function") return;
    xoRefresh("hud");
  }
  // unmount ends the strip for a session that left (a swap) or a list that is
  // refused (xhOnAbsent): no stop of it is in flight for this page any more, so
  // a late answer finds its marker gone and shows nothing (xhDoStop).
  function xhUnmount() {
    clearInterval(xhTick); clearTimeout(xhFadeTimer);
    xhTick = xhFadeTimer = 0;
    xhLayoutGen++;
    xhDirtyHidden = false;
    xhPendingHeld = null;
    xhPendingHeldFrom = null;
    xhTipFollowPending = false;
    xhTipGen++;
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) {
      window.wsLayoutScheduler.cancelOwner(xhPhaseOwner);
      window.wsLayoutScheduler.cancelOwner(xhTipPhaseOwner);
    }
    xhClearProbes();
    xhResetWidths();
    xhAggBuiltKey = "";
    xhLastDecision = "";
    if (xhRoSizes) xhRoSizes = new WeakMap();
    xhHideTip();
    xhSlots = []; xhSlotById = Object.create(null); xhVis = []; xhSig = ""; xhStrip = null;
    xhShown = []; xhFolded = []; xhFoldN = 0; xhFoldSeen = null;
    xhBuilt = Object.create(null);
    xhStopReq = Object.create(null);
    if (xhGroup) { xhGroup.hidden = true; xhGroup.textContent = ""; }
    xhPeekDestroy();
  }
  if (doc && doc.addEventListener) {
    doc.addEventListener("ws-page-visibility", function () {
      if (!xhPageHidden() && xhDirtyHidden) { xhDirtyHidden = false; if (xhGroup && !xhAbsent) xhLayout(); }
    });
  }
  // execWake is the stream's `execjobs` event: the revision moved (or the
  // stream just connected), so read the changes, coalesced to one in flight and
  // one queued.
  function execWake(rev) {
    if (!xhEnabled || xhAbsent) return;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("exec", "execWake") : null;
    try {
      xhFetch();
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  // A swap (dashboard-session-swap.js) ends the old session's HUD: its chips,
  // timers and stops go (the owner model and its in-flight reads are dropped
  // by dashboard-composer-exec.js); the next session's stream wakes its own
  // read, under its own dismissals.
  if (typeof onSessionReset === "function") onSessionReset(function () {
    xhUnmount();
    xhAbsent = false;
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    xhDismissKey = "ws.xhud.dismissed." + rid;
    xhDismissed = Object.create(null);
    try {
      var saved = JSON.parse(window.sessionStorage.getItem(xhDismissKey) || "[]");
      if (Array.isArray(saved)) saved.forEach(function (id) { if (typeof id === "string") xhDismissed[id] = true; });
    } catch (e) {}
  });
