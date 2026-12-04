    /* ---- Account slot pills, provider rows, sessions drawer, Group 1 (fragment of the usage.js closure) ---- */
    function buildSlotPills(harness) {
      var list = slotsOf(harness);
      if (list.length < 2) return null;
      var wrap = el("span", "up-slots");
      wrap.setAttribute("role", "group");
      wrap.setAttribute("aria-label", harness);
      list.forEach(function (slot) {
        var lbl = slot.id === "default" ? t("defaultSlot") : (slot.label || slot.id);
        var isBusy = busyHarness === harness && busySlotId === slot.id;
        var b = el("button", "up-sp" + (isBusy ? " busy" : ""), lbl);
        b.type = "button";
        b.setAttribute("data-slot-harness", harness);
        b.setAttribute("data-slot-id", slot.id);
        b.setAttribute("aria-pressed", String(!!slot.active));
        b.disabled = switchBusy;
        b.title = slot.active ? t("slotActiveTip", lbl) : t("slotSwitchTip", lbl);
        b.addEventListener("click", function (ev) {
          if (ev && ev.stopPropagation) ev.stopPropagation();
          if (slot.active || switchBusy) return;
          setPreview(null, null);
          switchHarnessSlot(harness, slot.id, lbl);
        });
        var hDef = defForHarness(harness, "");
        // Antigravity keeps one probed quota set (the active slot's), so inactive slots have no cached preview.
        if (!slot.active && harness !== "agy" && !(hDef && hDef.noQuota)) {
          b.addEventListener("mouseenter", function () { setPreview(harness, slot.id); });
          b.addEventListener("mouseleave", function () { setPreview(null, null); });
          b.addEventListener("focus", function () { setPreview(harness, slot.id); });
          b.addEventListener("blur", function () { setPreview(null, null); });
        }
        wrap.appendChild(b);
      });
      return wrap;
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
    function buildProviderRow(def, now, withSlots) {
      var e = entryOf(def);
      var slots = withSlots && switcherOn ? slotsOf(def.harness) : [];
      if (!e && !slots.some(function (s) { return s && !s.implicit; })) return null;
      var r = el("div", "up-hr");
      r.setAttribute("data-k", def.k);
      var rec = { k: def.k, el: r, liveCells: [], liveStatus: [], prevCells: [], nocacheEls: [] };
      var id = el("div", "up-hr-id");
      id.appendChild(hbadge(def, false));
      var displayName = def.harness === "codex" && e && e.harness === "codex_openai" ? localizedEntryName(e)
        : (def.group && e && e.label ? e.label : def.name);
      id.appendChild(el("span", "up-hr-name", displayName));
      if (withSlots && switcherOn) {
        var pills = buildSlotPills(def.harness);
        if (pills) id.appendChild(pills);
      }
      r.appendChild(id);
      var s5 = activeSeries(def, "five_hour", now);
      var s7 = activeSeries(def, "seven_day", now);
      if (e && e.pending) {
        var pendEl = el("div", "up-hr-status up-hr-status-live");
        pendEl.setAttribute("aria-busy", "true");
        var sp = el("span", "spin"); sp.setAttribute("aria-hidden", "true");
        pendEl.appendChild(sp);
        pendEl.appendChild(el("span", "", t("pending")));
        r.appendChild(pendEl);
        rec.liveStatus.push(pendEl);
      } else if (!s5 && !s7) {
        var st = el("div", "up-hr-status up-hr-status-live");
        st.appendChild(el("span", "", e ? statusText(e.status) : t("unavailable")));
        if (e && e.status === "sign-in required" && !def.group) st.appendChild(buildAuthCta());
        r.appendChild(st);
        rec.liveStatus.push(st);
      } else {
        var l5 = buildNumCell(s5, "five_hour", now, "up-nc-live", null);
        var l7 = buildNumCell(s7, "seven_day", now, "up-nc-live", null);
        r.appendChild(l5);
        r.appendChild(l7);
        rec.liveCells.push(l5, l7);
      }
      // Pre-built inactive slot preview cells (hidden until pill hover/focus).
      if (withSlots && switcherOn && slots.length > 1) {
        slots.forEach(function (slot) {
          if (slot.active) return;
          var p5 = previewSeries(def, slot.id, "five_hour", now);
          var p7 = previewSeries(def, slot.id, "seven_day", now);
          if (p5 || p7) {
            var c5 = buildNumCell(p5, "five_hour", now, "up-nc-prev", { "data-preview-slot": slot.id });
            var c7 = buildNumCell(p7, "seven_day", now, "up-nc-prev", { "data-preview-slot": slot.id });
            c5.hidden = true; c7.hidden = true;
            r.appendChild(c5); r.appendChild(c7);
            rec.prevCells.push({ slot: slot.id, el: c5 }, { slot: slot.id, el: c7 });
          } else {
            var nc = el("div", "up-hr-status up-hr-nocache", t("previewNoCache"));
            nc.setAttribute("data-preview-slot", slot.id);
            nc.hidden = true;
            r.appendChild(nc);
            rec.nocacheEls.push({ slot: slot.id, el: nc });
          }
        });
      }
      if (rowCache) rowCache.push(rec);
      return r;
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
      hd.appendChild(el("span", "up-grp-n", "\u2460"));
      var titleWrap = el("span", "up-grp-t", t("group1Title"));
      titleWrap.appendChild(el("small", "", t("group1Hint")));
      hd.appendChild(titleWrap);
      g.appendChild(hd);
      var rows = el("div", "up-rows");
      var clRow = buildProviderRow(DEFS[0], now, true);
      if (clRow) {
        rows.appendChild(clRow);
        var b1 = buildRowBanner("claude");
        if (b1) rows.appendChild(b1);
      }
      var cxRow = buildProviderRow(DEFS[1], now, true);
      if (cxRow) {
        rows.appendChild(cxRow);
        var b2 = buildRowBanner("codex");
        if (b2) rows.appendChild(b2);
      }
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
        var agyPills = agyMulti ? buildSlotPills("agy") : null;
        if (agyPills) hh.appendChild(agyPills);
        if (authReq) {
          hh.appendChild(buildAuthCta());
        } else if (!agyMulti) {
          hh.appendChild(el("span", "up-pill ok sm dot", t("singleAccount")));
        }
        hg.appendChild(hh);
        var kids = el("div", "up-hg-kids");
        if (agyG) { var gr = buildProviderRow(DEFS[2], now, false); if (gr) kids.appendChild(gr); }
        if (agyC) { var cr = buildProviderRow(DEFS[3], now, false); if (cr) kids.appendChild(cr); }
        if (agyBare && !agyG && !agyC) {
          var bareRow = el("div", "up-hr");
          var bId = el("div", "up-hr-id"); bId.appendChild(el("span", "up-hr-name", localizedEntryName(agyBare)));
          bareRow.appendChild(bId);
          var bSt = el("div", "up-hr-status", statusText(agyBare.status));
          bareRow.appendChild(bSt);
          kids.appendChild(bareRow);
        }
        if (kids.children.length) hg.appendChild(kids);
        rows.appendChild(hg);
      }
      // Managed Pi (pi-rpc) compact switcher row without data-k so hover/click never
      // locks or dims Claude/Codex/Agy quota charts or rows.
      var piSlots = switcherOn ? slotsOf("pi-rpc") : [];
      if (switcherOn && piSlots.length > 0 && ((accountData && accountData.pi_runtime && accountData.pi_runtime.installed) || piSlots.length > 1)) {
        var piDef = defForHarness("pi-rpc", "");
        var piRow = el("div", "up-hr up-hr-noquota");
        piRow.setAttribute("data-slot-harness", "pi-rpc");
        var piId = el("div", "up-hr-id");
        if (piDef) piId.appendChild(hbadge(piDef, false));
        piId.appendChild(el("span", "up-hr-name", "Pi"));
        if (piSlots.length >= 2) {
          var piPills = buildSlotPills("pi-rpc");
          if (piPills) piId.appendChild(piPills);
        } else {
          var activePi = piSlots.filter(function (s) { return s.active; })[0] || piSlots[0];
          var piLbl = activePi.id === "default" ? t("defaultSlot") : (activePi.label || activePi.id);
          piId.appendChild(el("span", "up-pill sm", piLbl));
        }
        piRow.appendChild(piId);
        var piSt = el("div", "up-hr-status");
        piSt.appendChild(el("span", "", t("piNoQuotaNote")));
        if (piSlots.length < 2) {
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
        }
        piRow.appendChild(piSt);
        rows.appendChild(piRow);
        var bPi = buildRowBanner("pi-rpc");
        if (bPi) rows.appendChild(bPi);
      }
      g.appendChild(rows);
      drawSessions(savedSessScroll);
    }
