    /* ---- Group 1 account tree, 0.75s hold-to-switch, provider rows, sessions drawer (fragment of the usage.js closure) ---- */
    var HOLD_DURATION_MS = 750, HOLD_TIP_MS = 2200;
    var holdState = null, holdTipEl = null, holdTipTimer = null, holdBlurBound = false;
    function slotLabel(slot) { return slot.id === "default" ? t("defaultSlot") : (slot.label || slot.id); }
    function inInteractive(node, stop) {
      for (var n = node; n && n !== stop; n = n.parentNode) {
        var tag = n.tagName ? String(n.tagName).toLowerCase() : "";
        if (tag === "a" || tag === "button") return true;
      }
      return false;
    }
    // One hold at a time. Completion is time-based (Date.now), frames only paint
    // --hold-p, so a dropped frame or an early pointerup past 750ms still switches.
    function holdFrame(h) {
      h.raf = h.useRaf ? window.requestAnimationFrame(holdTick) : window.setTimeout(holdTick, 16);
    }
    function holdStop(h) {
      if (h.raf !== null) {
        if (h.useRaf) window.cancelAnimationFrame(h.raf);
        else window.clearTimeout(h.raf);
      }
      h.raf = null;
      setVar(h.el, "--hold-p", "0");
      h.el.removeAttribute("data-hold-state");
      if (h.captured && h.pointerId != null && typeof h.el.releasePointerCapture === "function") {
        try { h.el.releasePointerCapture(h.pointerId); } catch (_) { /* already released by pointerup */ }
      }
    }
    function holdTick() {
      var h = holdState;
      if (!h) return;
      h.raf = null;
      var p = Math.min(1, (Date.now() - h.t0) / HOLD_DURATION_MS);
      if (p >= 1) { finishHold(); return; }
      setVar(h.el, "--hold-p", p.toFixed(3));
      holdFrame(h);
    }
    function finishHold() {
      var h = holdState;
      holdState = null;
      holdStop(h);
      setPreview(null, null);
      switchHarnessSlot(h.harness, h.slotId);
    }
    // Returns true only when a hold was active, so back() can consume Escape.
    function cancelHold() {
      var h = holdState;
      if (!h) return false;
      holdState = null;
      holdStop(h);
      return true;
    }
    function releaseHold(node) {
      var h = holdState;
      if (!h || h.el !== node) return;
      if (Date.now() - h.t0 >= HOLD_DURATION_MS) { finishHold(); return; }
      cancelHold();
      showHoldTip(node);
    }
    function clearHoldTip() {
      if (holdTipTimer !== null) window.clearTimeout(holdTipTimer);
      holdTipTimer = null;
      if (holdTipEl && holdTipEl.parentNode) holdTipEl.parentNode.removeChild(holdTipEl);
      holdTipEl = null;
    }
    // Absolutely positioned overlay on the row/block, never inside .up-acct-id or
    // .up-ag-acct-hd, so the account label never shrinks when the hint appears.
    function showHoldTip(node) {
      clearHoldTip();
      holdTipEl = node.appendChild(el("span", "up-hold-tip", t("holdHint")));
      holdTipEl.setAttribute("role", "status");
      holdTipEl.setAttribute("aria-live", "polite");
      holdTipTimer = window.setTimeout(clearHoldTip, HOLD_TIP_MS);
    }
    function startHold(node, harness, slotId, ev, keyName) {
      if (switchBusy || inInteractive(ev.target, node)) return;
      cancelHold();
      clearHoldTip();
      var h = holdState = {
        el: node, harness: harness, slotId: slotId, src: keyName ? "key" : "pointer",
        pointerId: keyName ? null : ev.pointerId, captured: false, keyName: keyName || null, t0: Date.now(), raf: null, rect: null,
        useRaf: typeof window.requestAnimationFrame === "function" && typeof window.cancelAnimationFrame === "function"
      };
      if (!keyName) {
        // One rect read per press; the hold never shifts layout, so it stays valid.
        if (typeof node.getBoundingClientRect === "function") h.rect = node.getBoundingClientRect();
        if (h.pointerId != null && typeof node.setPointerCapture === "function") {
          try { node.setPointerCapture(h.pointerId); h.captured = true; } catch (_) { /* synthetic pointer */ }
        }
      }
      node.setAttribute("data-hold-state", "holding");
      setVar(node, "--hold-p", "0");
      if (!holdBlurBound && typeof window.addEventListener === "function") {
        holdBlurBound = true;
        window.addEventListener("blur", function () { cancelHold(); });
      }
      holdFrame(h);
    }
    function wireHold(node, harness, hName, slot) {
      node.setAttribute("data-hold-target", "true");
      node.setAttribute("role", "button");
      node.setAttribute("tabindex", "0");
      node.setAttribute("aria-label", t("holdAria", hName, slotLabel(slot)));
      if (switchBusy) node.setAttribute("aria-disabled", "true");
      if (busyHarness === harness && busySlotId === slot.id) node.setAttribute("aria-busy", "true");
      ["up-hold-wash", "up-hold-bar"].forEach(function (cls) {
        node.appendChild(el("span", cls)).setAttribute("aria-hidden", "true");
      });
      function matchPointer(e) {
        var h = holdState;
        return !!(h && h.el === node && h.src === "pointer" && (h.pointerId == null || (e && e.pointerId === h.pointerId)));
      }
      node.addEventListener("pointerdown", function (e) {
        if (e && e.button === 0 && !e.ctrlKey && !e.metaKey && !e.altKey) startHold(node, harness, slot.id, e, null);
      });
      node.addEventListener("pointermove", function (e) {
        if (!matchPointer(e)) return;
        var r = holdState.rect;
        if (r && (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom)) cancelHold();
      });
      node.addEventListener("pointerup", function (e) { if (matchPointer(e)) releaseHold(node); });
      ["pointercancel", "pointerleave"].forEach(function (name) {
        node.addEventListener(name, function (e) { if (matchPointer(e)) cancelHold(); });
      });
      node.addEventListener("keydown", function (e) {
        if (!e || (e.key !== " " && e.key !== "Enter") || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
        if (e.preventDefault) e.preventDefault();
        if (!e.repeat) startHold(node, harness, slot.id, e, e.key);
      });
      node.addEventListener("keyup", function (e) { if (holdState && e && holdState.keyName === e.key) releaseHold(node); });
      // Focus moving away (Tab, click elsewhere) sends the key release to another element.
      node.addEventListener("blur", function () { if (holdState && holdState.el === node) cancelHold(); });
    }
    function buildAuthCta() {
      var a = el("a", "up-pill fail sm", t("signInRequired"));
      a.href = "/settings?section=account";
      if (openSettings) {
        a.addEventListener("click", function (e) {
          if (e && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button)) return;
          if (e && e.preventDefault) e.preventDefault();
          if (e && e.stopPropagation) e.stopPropagation();
          openSettings("/settings?section=account", a);
        });
      }
      return a;
    }
    function buildRowBanner(harness) {
      var b = banners[harness];
      if (!b || !b.text) return null;
      var n = el("div", "up-rbanner" + (b.tone ? " " + b.tone : ""));
      n.setAttribute("role", "status");
      n.appendChild(svgIcon(b.tone === "warn" || b.tone === "fail" ? WARN_PATH : CHECK_PATH, "up-ic"));
      n.appendChild(el("span", "", b.text));
      return n;
    }
    function harnessName(def) {
      var e = entryOf(def);
      return def.harness === "codex" && e && e.harness === "codex_openai" ? localizedEntryName(e)
        : (def.group && e && e.label ? e.label : def.name);
    }
    function pushRow(node, k, h, slotId, g) {
      if (rowCache) rowCache.push({ el: node, k: k, h: h, slot: slotId, g: g });
    }
    function appendLiveCells(r, def, now) {
      var e = entryOf(def);
      var s5 = activeSeries(def, "five_hour", now);
      var s7 = activeSeries(def, "seven_day", now);
      if (e && e.pending) {
        var pendEl = el("div", "up-hr-status up-hr-status-live");
        pendEl.setAttribute("aria-busy", "true");
        var sp = el("span", "spin"); sp.setAttribute("aria-hidden", "true");
        pendEl.appendChild(sp);
        pendEl.appendChild(el("span", "", t("pending")));
        r.appendChild(pendEl);
      } else if (!s5 && !s7) {
        var st = el("div", "up-hr-status up-hr-status-live");
        st.appendChild(el("span", "", e ? statusText(e.status) : t("unavailable")));
        if (e && e.status === "sign-in required" && !def.group) st.appendChild(buildAuthCta());
        r.appendChild(st);
      } else {
        r.appendChild(buildNumCell(s5, "five_hour", now, "up-nc-live", null));
        r.appendChild(buildNumCell(s7, "seven_day", now, "up-nc-live", null));
      }
    }
    // Inactive-account cells come only from the cached slotPreviews payload.
    function appendCachedCells(r, def, slotId, now) {
      var c5 = previewSeries(def, slotId, "five_hour", now);
      var c7 = previewSeries(def, slotId, "seven_day", now);
      if (!c5 && !c7) return false;
      r.appendChild(buildNumCell(c5, "five_hour", now, "up-nc-cached", null));
      r.appendChild(buildNumCell(c7, "seven_day", now, "up-nc-cached", null));
      return true;
    }
    function buildProviderRow(def, now, withSlots, cls) {
      var slots = withSlots && switcherOn ? slotsOf(def.harness) : [];
      if (!entryOf(def) && !slots.some(function (s) { return s && !s.implicit; })) return null;
      var r = el("div", cls || "up-hr");
      r.setAttribute("data-k", def.k);
      var id = el("div", "up-hr-id");
      id.appendChild(hbadge(def, false));
      id.appendChild(el("span", "up-hr-name", harnessName(def)));
      r.appendChild(id);
      appendLiveCells(r, def, now);
      pushRow(r, def.k, null, null, null);
      return r;
    }
    function previewHover(node, h, slotId, g, focusable) {
      node.addEventListener("mouseenter", function () { setPreview(h, slotId, g); });
      // Leaving a bucket sub-row lands in its block, so it reverts to the block preview.
      node.addEventListener("mouseleave", function () { if (g) setPreview(h, slotId); else setPreview(null, null); });
      if (!focusable) return;
      node.addEventListener("focus", function () { setPreview(h, slotId, g); });
      node.addEventListener("blur", function () { setPreview(null, null); });
    }
    // Label column holds only dot + name + active badge; hold UI lives in overlays.
    function acctHead(cls, slot) {
      var id = el("div", cls);
      id.appendChild(el("span", "up-acct-dot"));
      var lbl = slotLabel(slot), nm = id.appendChild(el("span", "up-acct-name", lbl));
      nm.title = lbl;
      if (slot.active) id.appendChild(el("span", "up-acct-badge active", t("acctActive")));
      return id;
    }
    function acctShell(cls, harness, hName, slot) {
      var r = el("div", cls);
      r.setAttribute("data-slot-harness", harness);
      r.setAttribute("data-slot-id", slot.id);
      r.setAttribute("data-active", String(!!slot.active));
      if (!slot.active) wireHold(r, harness, hName, slot);
      return r;
    }
    function buildAcctRow(def, hName, slot, now) {
      var h = def.harness, r = acctShell("up-acct-row", h, hName, slot);
      r.appendChild(acctHead("up-acct-id", slot));
      if (def.noQuota) {
        // Non-quota rows never carry data-k nor drive setFocus/setPreview.
        r.appendChild(el("div", "up-hr-status", t("piNoQuotaNote")));
      } else if (slot.active) {
        r.setAttribute("data-k", def.k);
        appendLiveCells(r, def, now);
        pushRow(r, def.k, null, null, null);
      } else {
        if (!appendCachedCells(r, def, slot.id, now)) r.appendChild(el("div", "up-acct-nocache", t("previewNoCache")));
        previewHover(r, h, slot.id, null, true);
        pushRow(r, def.k, h, slot.id, null);
      }
      return r;
    }
    function buildAcctGroup(def, hName, list, now) {
      var hg = el("div", "up-hg");
      hg.setAttribute("data-slot-harness", def.harness);
      var hh = hg.appendChild(el("div", "up-hg-h"));
      hh.appendChild(hbadge(def, false));
      hh.appendChild(el("span", "up-hr-name", hName));
      hh.appendChild(el("span", "up-hg-count", t("acctCount", list.length)));
      var kids = hg.appendChild(el("div", "up-hg-kids"));
      list.forEach(function (slot) { kids.appendChild(buildAcctRow(def, hName, slot, now)); });
      return hg;
    }
    function buildAgyBareRow(agyBare) {
      var bareRow = el("div", "up-hr");
      var bId = bareRow.appendChild(el("div", "up-hr-id"));
      bId.appendChild(el("span", "up-hr-name", localizedEntryName(agyBare)));
      bareRow.appendChild(el("div", "up-hr-status", statusText(agyBare.status)));
      return bareRow;
    }
    // The whole block is the hold hitbox; an unprobed inactive account collapses to one line.
    function buildAgyBlock(slot, agyBare, now) {
      var b = acctShell("up-ag-acct-block", "agy", "Antigravity", slot);
      b.appendChild(acctHead("up-ag-acct-hd", slot));
      var subs = el("div", "up-ag-acct-subrows");
      [DEFS[2], DEFS[3]].forEach(function (def) {
        if (slot.active) {
          var live = buildProviderRow(def, now, false, "up-ag-subrow");
          if (live) subs.appendChild(live);
          return;
        }
        var r = el("div", "up-ag-subrow");
        r.setAttribute("data-preview-group", def.group);
        var id = r.appendChild(el("div", "up-hr-id"));
        id.appendChild(hbadge(def, false));
        id.appendChild(el("span", "up-hr-name", def.name));
        if (!appendCachedCells(r, def, slot.id, now)) return;
        previewHover(r, "agy", slot.id, def.group, false);
        pushRow(r, def.k, "agy", slot.id, def.group);
        subs.appendChild(r);
      });
      if (slot.active && !subs.children.length && agyBare) subs.appendChild(buildAgyBareRow(agyBare));
      if (!slot.active) {
        if (!subs.children.length) subs.appendChild(el("div", "up-acct-nocache", t("previewNoCache")));
        previewHover(b, "agy", slot.id, null, true);
        pushRow(b, null, "agy", slot.id, null);
      }
      if (subs.children.length) b.appendChild(subs);
      return b;
    }
    function eligibleConversations() {
      if (!accountData || !Array.isArray(accountData.conversations)) return [];
      return accountData.conversations.filter(function (c) {
        if (!c || c.hidden === true) return false;
        if (c.status === "closed" || c.status === "handed_off") return false;
        if (c.lifecycle && c.lifecycle !== "active_on") return false;
        var live = c.process === true || c.status === "running" || c.lifecycle === "active_on";
        if (!live) return false;
        var list = slotsOf(c.backend);
        return list.length > 1 || !!c.pending_account_slot;
      });
    }
    function drawSessions(preserveScrollTop, revealConfirm) {
      if (!popover) return;
      var box = popover.querySelector(".up-sess");
      if (!box) return;
      var prevBody = box.querySelector(".up-sess-body");
      var savedScrollTop = typeof preserveScrollTop === "number" ? preserveScrollTop : (prevBody ? prevBody.scrollTop : 0);
      box.textContent = "";
      if (!switcherOn || !accountData) { box.hidden = true; toggleCls(box, "open", false); return; }
      var list = eligibleConversations();
      var hasMultiSlots = Object.keys((accountData && accountData.slots) || {}).some(function (h) { return slotsOf(h).length > 1; });
      if (!hasMultiSlots && !list.length) { box.hidden = true; toggleCls(box, "open", false); return; }
      box.hidden = false;
      toggleCls(box, "open", !!sessOpen);
      var pendCount = list.filter(function (c) { return !!c.pending_account_slot; }).length;
      var hd = el("button", "up-sess-hd");
      hd.type = "button";
      hd.setAttribute("aria-expanded", String(sessOpen));
      hd.appendChild(svgIcon(CHEV_PATH, "up-ic"));
      hd.appendChild(el("span", "", t("activeSessions") + " (" + list.length + ")"));
      if (pendCount > 0) hd.appendChild(el("span", "up-pill warn sm", t("sessQueuedBadge", pendCount)));
      hd.appendChild(el("span", "up-rsp"));
      hd.appendChild(el("span", "up-sub", t(sessOpen ? "sessCollapse" : "sessExpand")));
      hd.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        sessUserTouched = true;
        sessOpen = !sessOpen;
        drawSessions();
        place();
      });
      box.appendChild(hd);
      if (!sessOpen) return;
      var body = el("div", "up-sess-body");
      if (!list.length) {
        body.appendChild(el("div", "up-sess-empty", t("sessEmpty")));
      }
      var confirmRow = null;
      list.forEach(function (conv) {
        var row = el("div", "up-srow");
        row.setAttribute("data-conv-id", conv.id);
        var top = el("div", "up-srow-t");
        var bDef = defForHarness(conv.backend, "");
        if (bDef) top.appendChild(hbadge(bDef, true));
        var titleText = conv.label || conv.id;
        var ttl = el("span", "up-ttl", titleText);
        ttl.title = titleText;
        top.appendChild(ttl);
        top.appendChild(el("span", "up-pill sm", conv.backend));
        row.appendChild(top);
        var slotsWrap = el("div", "up-srow-slots");
        var curSlot = conv.account_slot_id || "default";
        slotsOf(conv.backend).forEach(function (slot) {
          var isCur = slot.id === curSlot, isQueued = conv.pending_account_slot === slot.id;
          var lbl = slot.id === "default" ? t("defaultSlot") : (slot.label || slot.id);
          var sb = el("button", "up-sp" + (isQueued ? " queued" : ""), lbl);
          sb.type = "button";
          sb.setAttribute("data-slot-id", slot.id);
          sb.setAttribute("aria-pressed", String(isCur));
          sb.disabled = switchBusy;
          if (isQueued) {
            var qTag = el("span", "up-qtag", t("queuedShort"));
            sb.appendChild(qTag);
          }
          sb.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            if (isCur || switchBusy) return;
            confirmConv = { convId: conv.id, backend: conv.backend, slotId: slot.id, slotLabel: lbl, convTitle: titleText };
            drawSessions(null, true);
            place();
          });
          slotsWrap.appendChild(sb);
        });
        if (conv.pending_account_slot) {
          slotsWrap.appendChild(el("span", "up-pend", "\u2192 " + t("queuedSlot", slotDisplayLabel(conv.backend, conv.pending_account_slot))));
          var quickNow = el("button", "up-cbtn primary", t("switchNow"));
          quickNow.type = "button";
          quickNow.setAttribute("data-mode", "now");
          quickNow.disabled = switchBusy;
          quickNow.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            switchSessionSlot(conv, conv.pending_account_slot, "now");
          });
          slotsWrap.appendChild(quickNow);
        }
        row.appendChild(slotsWrap);
        if (confirmConv && confirmConv.convId === conv.id) {
          var cf = el("div", "up-confirm");
          cf.setAttribute("role", "group");
          cf.appendChild(el("span", "", t("switchConfirm", confirmConv.slotLabel, confirmConv.convTitle)));
          [[t("switchNow"), "now", "primary"], [t("switchBoundary"), "queue", ""]].forEach(function (cfg) {
            var cb = el("button", "up-cbtn" + (cfg[2] ? " " + cfg[2] : ""), cfg[0]);
            cb.type = "button";
            cb.setAttribute("data-mode", cfg[1]);
            cb.disabled = switchBusy;
            cb.addEventListener("click", function (ev) {
              if (ev && ev.stopPropagation) ev.stopPropagation();
              switchSessionSlot(conv, confirmConv.slotId, cfg[1]);
            });
            cf.appendChild(cb);
          });
          var cancelBtn = el("button", "up-cbtn", t("cancel"));
          cancelBtn.type = "button";
          cancelBtn.disabled = switchBusy;
          cancelBtn.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            confirmConv = null;
            drawSessions();
            place();
          });
          cf.appendChild(cancelBtn);
          row.appendChild(cf);
          confirmRow = row;
        }
        body.appendChild(row);
      });
      box.appendChild(body);
      if (savedScrollTop > 0) body.scrollTop = savedScrollTop;
      if (revealConfirm && confirmRow && typeof confirmRow.scrollIntoView === "function") {
        confirmRow.scrollIntoView({ block: "nearest" });
      }
    }
    function drawGroup1(now) {
      if (!popover) return;
      var g = popover.querySelector(".up-grp1");
      if (!g) return;
      var prevSess = popover.querySelector(".up-sess");
      var prevSessBody = prevSess ? prevSess.querySelector(".up-sess-body") : null;
      var savedSessScroll = prevSessBody ? prevSessBody.scrollTop : 0;
      g.textContent = "";
      rowCache = [];
      lastAppliedVisSig = null;
      var hd = el("div", "up-grp-h");
      hd.appendChild(el("span", "up-grp-n", "①"));
      var titleWrap = el("span", "up-grp-t", t("group1Title"));
      titleWrap.appendChild(el("small", "", t("group1Hint")));
      hd.appendChild(titleWrap);
      g.appendChild(hd);
      var rows = el("div", "up-rows");
      // Claude / Codex: one compact row for a single account, a header + one row per account otherwise.
      [DEFS[0], DEFS[1]].forEach(function (def) {
        var list = switcherOn ? slotsOf(def.harness) : [];
        var node = list.length > 1 ? buildAcctGroup(def, harnessName(def), list, now) : buildProviderRow(def, now, true);
        if (!node) return;
        rows.appendChild(node);
        var bn = buildRowBanner(def.harness);
        if (bn) rows.appendChild(bn);
      });
      // Antigravity nested group (handles gemini + claude_gpt, or single bare agy entry, or harness_auth single_slot)
      var agyG = entryOf(DEFS[2]), agyC = entryOf(DEFS[3]);
      var agyBare = (data.entries || []).filter(function (e) { return e.harness === "agy" && !e.group; })[0] || null;
      var agyAuth = accountData && Array.isArray(accountData.harness_auth)
        ? accountData.harness_auth.filter(function (item) { return item && item.harness === "agy" && item.single_slot && (item.available || item.probed || item.auth_required); })[0] || null
        : null;
      var agySlotList = switcherOn ? slotsOf("agy") : [];
      var agyMulti = agySlotList.length > 1;
      if (agyG || agyC || agyBare || agyAuth || agyMulti) {
        var hg = el("div", "up-hg");
        hg.setAttribute("data-slot-harness", "agy");
        if (!agyMulti) hg.setAttribute("data-readonly-slot", "1");
        var hh = el("div", "up-hg-h");
        var ab = el("span", "up-hb", "Ag"); ab.setAttribute("data-k", "agy");
        hh.appendChild(ab);
        hh.appendChild(el("span", "up-hr-name", "Antigravity"));
        var authReq = (agyAuth && agyAuth.auth_required) ||
          ((agyBare && agyBare.status === "sign-in required") && !agyG && !agyC) ||
          ((agyG && agyG.status === "sign-in required") && (!agyC || agyC.status === "sign-in required"));
        if (authReq) {
          hh.appendChild(buildAuthCta());
        } else if (agyMulti) {
          hh.appendChild(el("span", "up-hg-count", t("agyAcctCount", agySlotList.length, 2)));
        } else {
          hh.appendChild(el("span", "up-pill ok sm dot", t("singleAccount")));
        }
        hg.appendChild(hh);
        var kids = el("div", "up-hg-kids");
        if (agyMulti) {
          var acctList = kids.appendChild(el("div", "up-ag-acct-list"));
          agySlotList.forEach(function (slot) { acctList.appendChild(buildAgyBlock(slot, agyBare, now)); });
        } else {
          if (agyG) { var gr = buildProviderRow(DEFS[2], now, false); if (gr) kids.appendChild(gr); }
          if (agyC) { var cr = buildProviderRow(DEFS[3], now, false); if (cr) kids.appendChild(cr); }
          if (agyBare && !agyG && !agyC) kids.appendChild(buildAgyBareRow(agyBare));
        }
        if (kids.children.length) hg.appendChild(kids);
        rows.appendChild(hg);
      }
      // Managed Pi (pi-rpc) rows carry no data-k so hover/click never
      // locks or dims Claude/Codex/Agy quota charts or rows.
      var piSlots = switcherOn ? slotsOf("pi-rpc") : [];
      if (switcherOn && piSlots.length > 0 && ((accountData && accountData.pi_runtime && accountData.pi_runtime.installed) || piSlots.length > 1)) {
        var piDef = defForHarness("pi-rpc", "");
        if (piSlots.length > 1) {
          rows.appendChild(buildAcctGroup(piDef, "Pi", piSlots, now));
        } else {
          var piRow = el("div", "up-hr up-hr-noquota");
          piRow.setAttribute("data-slot-harness", "pi-rpc");
          var piId = el("div", "up-hr-id");
          piId.appendChild(hbadge(piDef, false));
          piId.appendChild(el("span", "up-hr-name", "Pi"));
          piId.appendChild(el("span", "up-pill sm", slotLabel(piSlots[0])));
          piRow.appendChild(piId);
          var piSt = el("div", "up-hr-status");
          piSt.appendChild(el("span", "", t("piNoQuotaNote")));
          var piManage = el("a", "usage-manage-link", t("manageAccounts"));
          piManage.href = "/settings?section=account&provider=pi-rpc";
          if (openSettings) {
            piManage.addEventListener("click", function (ev) {
              if (ev && (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button)) return;
              if (ev && ev.preventDefault) ev.preventDefault();
              if (ev && ev.stopPropagation) ev.stopPropagation();
              openSettings("/settings?section=account&provider=pi-rpc", piManage);
            });
          }
          piSt.appendChild(piManage);
          piRow.appendChild(piSt);
          rows.appendChild(piRow);
        }
        var bPi = buildRowBanner("pi-rpc");
        if (bPi) rows.appendChild(bPi);
      }
      g.appendChild(rows);
      drawSessions(savedSessScroll);
    }
