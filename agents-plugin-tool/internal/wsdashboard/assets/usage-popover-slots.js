    /* ---- Group 1 account tree, 0.75s hold-to-switch, provider rows, sessions drawer (fragment of the usage.js closure) ---- */
    var HOLD_DURATION_MS = 750, HOLD_TIP_MS = 2200;
    var holdState = null, holdTipEl = null, holdTipTimer = null, holdBlurBound = false;
    var RST_PATH = ["M13 2L4.5 13H12l-1 9 8.5-11H12l1-9z"];
    var RM_CLOSE_PATH = ["M6 6l12 12", "M18 6l-12 12"];
    var resetCache = {}, resetCounts = {};
    function tr(key) { return window.wsT ? window.wsT.apply(null, Array.prototype.slice.call(arguments)) : key; }
    function countAvailableResets(snap) {
      if (!snap || typeof snap !== "object") return 0;
      if (typeof snap.available_count === "number" && snap.available_count >= 0) return snap.available_count;
      return (Array.isArray(snap.credits) ? snap.credits : []).filter(function (c) {
        return c && String(c.status || "available").toLowerCase() === "available";
      }).length;
    }
    function mergeResetSummary(payload) {
      var sum = payload && payload.codex_reset_credits;
      if (!sum || typeof sum !== "object") return;
      Object.keys(sum).forEach(function (sid) {
        var row = sum[sid];
        if (!row || typeof row.available_count !== "number") return;
        resetCounts[sid] = row.available_count;
        if (resetCache[sid] && (!row.fetched_at || !resetCache[sid].fetched_at || row.fetched_at >= resetCache[sid].fetched_at)) {
          resetCache[sid].available_count = row.available_count;
        }
      });
    }
    function syncResetTrigger(btn) {
      if (!btn) return;
      var sid = btn.getAttribute("data-resets-slot-id") || "default", sname = btn.getAttribute("data-resets-slot-label") || "Codex";
      var cnt = Object.prototype.hasOwnProperty.call(resetCounts, sid) && typeof resetCounts[sid] === "number" ? resetCounts[sid] : 0;
      toggleCls(btn, "has-credits", cnt > 0);
      if (cnt > 0) btn.setAttribute("data-resets-count", String(cnt));
      else if (typeof btn.removeAttribute === "function") btn.removeAttribute("data-resets-count");
      var badge = btn.querySelector ? btn.querySelector(".up-rst-cnt") : null;
      if (cnt > 0) {
        if (!badge) btn.appendChild(el("span", "up-rst-cnt", String(cnt)));
        else badge.textContent = String(cnt);
      } else if (badge && badge.parentNode) {
        badge.parentNode.removeChild(badge);
      }
      var lbl = cnt > 0 ? tr("js.usage.rst_trigger_count_aria", sname, cnt) : tr("js.usage.rst_trigger_aria", sname);
      btn.setAttribute("aria-label", lbl);
      btn.title = lbl;
    }
    function syncAllResetTriggers() {
      if (popover) queryAll(popover, "up-rst-btn").forEach(syncResetTrigger);
    }
    function applyResetSnapshot(slotId, snap) {
      if (!slotId || !snap || typeof snap !== "object") return;
      resetCache[slotId] = snap;
      resetCounts[slotId] = countAvailableResets(snap);
      syncAllResetTriggers();
    }
    function attachCodexResetTrigger(row, slotId, slotName) {
      var sid = slotId || "default", sname = slotName || "Codex";
      var btn = el("button", "up-rst-btn");
      btn.type = "button";
      btn.setAttribute("data-resets-slot-id", sid);
      btn.setAttribute("data-resets-slot-label", sname);
      btn.appendChild(svgIcon(RST_PATH, "up-rst-ic"));
      syncResetTrigger(btn);
      btn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        if (typeof openResetsModal === "function") openResetsModal(sid, sname, btn);
      });
      var ncs = queryAll(row, "up-nc"), host = null;
      for (var i = ncs.length - 1; i >= 0; i--) {
        var top = ncs[i].querySelector(".up-nc-t");
        if (top && top.querySelector(".up-nc-r")) { host = top; break; }
      }
      if (!host && ncs.length) host = ncs[ncs.length - 1].querySelector(".up-nc-t");
      if (!host) host = row.querySelector(".up-hr-status-live") || row.querySelector(".up-acct-nocache-wrap") || row;
      host.appendChild(btn);
    }
    function formatResetTs(v) {
      if (!v) return "";
      var ms = typeof v === "number" ? v : (/^\d+$/.test(String(v)) ? Number(v) : Date.parse(String(v)));
      if (ms > 0 && ms < 1e12) ms *= 1000;
      return Number.isFinite(ms) && ms > 0 ? new Date(ms).toLocaleString(locale(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "";
    }
    function formatResetWindows(arr) {
      if (!Array.isArray(arr) || !arr.length) return "";
      var out = [], seen = {};
      arr.forEach(function (w) {
        var raw = typeof w === "string" ? w : (w && (w.window || w.kind || w.name || w.id || w.label) || "");
        var norm = String(raw).toLowerCase();
        var lbl = (norm === "five_hour" || norm === "5h" || norm === "primary") ? tr("js.usage.rst_win_5h")
          : ((norm === "seven_day" || norm === "7d" || norm === "weekly" || norm === "secondary") ? tr("js.usage.rst_win_7d") : String(raw));
        if (lbl && !seen[lbl]) { seen[lbl] = true; out.push(lbl); }
      });
      return out.join(", ");
    }
    var RM_ERR_MAP = {
      account_slot_not_found: "js.usage.rst_err_slot_not_found", credit_not_found: "js.usage.rst_out_not_found",
      auth_missing: "js.usage.rst_err_auth_missing", api_key_mode: "js.usage.rst_err_api_key",
      auth_expired: "js.usage.rst_err_auth_expired", redeem_in_progress: "js.usage.rst_consume_err_busy",
      credential_changed: "js.usage.rst_consume_err_cred_changed", reset_credits_not_loaded: "js.usage.rst_consume_err_cred_changed"
    };
    function resetErrorText(errCode, statusCode, isConsume) {
      if (RM_ERR_MAP[errCode]) return tr(RM_ERR_MAP[errCode]);
      if (errCode === "auth_rejected") return tr("js.usage.rst_err_auth_rejected", statusCode || 403);
      if (isConsume) return tr("js.usage.rst_consume_err_failed", statusCode || tr("js.usage.unknown"));
      return statusCode ? tr("js.usage.rst_err_unavailable_code", statusCode) : tr("js.usage.rst_err_unavailable");
    }
    var RM_OUT_MAP = {
      redeemed: ["ok", "js.usage.rst_out_redeemed"], nothingtoreset: ["warn", "js.usage.rst_out_nothing"],
      nocredit: ["warn", "js.usage.rst_out_no_credit"], alreadyredeemed: ["warn", "js.usage.rst_out_already"],
      notready: ["warn", "js.usage.rst_out_not_ready"], notfound: ["warn", "js.usage.rst_out_not_found"],
      canceled: ["warn", "js.usage.rst_out_canceled"]
    };
    function resetOutcomeMeta(outcome) {
      var m = RM_OUT_MAP[String(outcome || "").replace(/_/g, "").toLowerCase()];
      return m ? { tone: m[0], text: tr(m[1]) } : { tone: "warn", text: String(outcome || tr("js.usage.rst_err_unavailable")) };
    }
    function renderResetCard(c, slotName, busyCreditId) {
      var cid = (c && (c.credit_id || c.id)) || "", st = String((c && c.status) || "available").toLowerCase();
      var card = el("div", "up-rm-card" + (st === "available" ? " is-avail" : ""));
      if (cid) card.setAttribute("data-credit-id", cid);
      var top = card.appendChild(el("div", "up-rm-card-h"));
      top.appendChild(el("div", "up-rm-card-title", (c && c.title) || tr("js.usage.rst_credit_default_title")));
      var stKey = st === "available" ? "js.usage.rst_status_available" : (st === "redeemed" ? "js.usage.rst_status_redeemed" : (st === "expired" ? "js.usage.rst_status_expired" : "js.usage.rst_status_unavailable"));
      top.appendChild(el("span", st === "available" ? "up-pill ok sm" : (st === "expired" ? "up-pill warn sm" : "up-pill sm"), tr(stKey)));
      if (c && c.description) card.appendChild(el("div", "up-rm-card-desc", c.description));
      var meta = [], win = formatResetWindows(c && c.windows_reset), g = formatResetTs(c && c.granted_at), e = formatResetTs(c && c.expires_at);
      if (win) meta.push(tr("js.usage.rst_windows", win));
      if (c && c.reset_type) meta.push(String(c.reset_type));
      if (g) meta.push(tr("js.usage.rst_granted", g));
      if (e) meta.push(tr("js.usage.rst_expires", e));
      if (meta.length) card.appendChild(el("div", "up-rm-card-meta", meta.join(" \u00b7 ")));
      if (st === "available" && cid) {
        var actRow = card.appendChild(el("div", "up-rm-card-act")), isThis = busyCreditId === cid;
        var btn = actRow.appendChild(el("button", "up-rm-redeem d-hold-btn" + (isThis ? " is-busy" : "")));
        btn.type = "button";
        btn.setAttribute("data-credit-id", cid);
        btn.setAttribute("data-hold-mode", "bar");
        btn.setAttribute("aria-label", tr("js.usage.rst_hold_aria", slotName || "Codex"));
        btn.disabled = !!busyCreditId;
        if (isThis) btn.setAttribute("aria-busy", "true");
        if (busyCreditId && !isThis) btn.title = tr("js.usage.rst_busy_other");
        btn.appendChild(el("span", "up-rm-redeem-lbl", tr(isThis ? "js.usage.rst_redeeming" : "js.usage.rst_hold_btn")));
      }
      return card;
    }
    function renderResetModal(ui, st) {
      if (!ui || !ui.body || !ui.sub) return;
      var sid = st.slotId || "default", snap = resetCache[sid] || null;
      var cnt = snap ? countAvailableResets(snap) : (Object.prototype.hasOwnProperty.call(resetCounts, sid) ? resetCounts[sid] : null);
      ui.sub.textContent = "";
      ui.sub.appendChild(el("span", "up-rm-slot", st.slotLabel || sid));
      if (typeof cnt === "number") ui.sub.appendChild(el("span", cnt > 0 ? "up-pill ok sm" : "up-pill sm", tr("js.usage.rst_available_badge", cnt)));
      var fTxt = snap && snap.fetched_at ? formatResetTs(snap.fetched_at) : "";
      if (fTxt) ui.sub.appendChild(el("span", "up-rm-fetched", tr("js.usage.rst_fetched_at", fTxt)));
      if (ui.refreshBtn) {
        ui.refreshBtn.disabled = !!(st.loading || st.refreshing || st.consumingCreditId);
        toggleCls(ui.refreshBtn, "spinning", !!(st.loading || st.refreshing));
      }
      var body = ui.body, hadFocus = !!(doc.activeElement && body.contains && body.contains(doc.activeElement));
      var focusCid = hadFocus && doc.activeElement.getAttribute ? doc.activeElement.getAttribute("data-credit-id") : null;
      body.textContent = "";
      function addMsg(tone, txt, hint) {
        var m = el("div", "up-rm-msg " + tone + (hint ? " is-hint" : ""), txt);
        m.setAttribute("role", tone === "err" ? "alert" : "status");
        m.setAttribute("aria-live", "polite");
        body.appendChild(m);
      }
      if (st.feedback && st.feedback.text) addMsg(st.feedback.tone === "ok" ? "ok" : (st.feedback.tone === "err" ? "err" : "warn"), st.feedback.text, st.feedback.isHoldHint);
      if (st.fetchError) addMsg("err", st.fetchError, false);
      else if (snap && snap.error_code) addMsg(snap.error_code === "auth_rejected" || snap.error_code === "unavailable" ? "err" : "warn", resetErrorText(snap.error_code, snap.status_code, false), false);
      if (st.loading && !snap) {
        var ld = el("div", "up-rm-loading"); ld.setAttribute("aria-busy", "true");
        var sp = el("span", "spin"); sp.setAttribute("aria-hidden", "true");
        ld.appendChild(sp); ld.appendChild(el("span", "", tr("js.usage.rst_loading")));
        body.appendChild(ld);
      } else if (snap) {
        var credits = Array.isArray(snap.credits) ? snap.credits : [];
        if (!credits.length && !snap.error_code) body.appendChild(el("div", "up-rm-empty", tr("js.usage.rst_empty")));
        else if (credits.length) {
          var list = el("div", "up-rm-list");
          credits.forEach(function (c) { list.appendChild(renderResetCard(c, st.slotLabel, st.consumingCreditId)); });
          body.appendChild(list);
        }
      }
      if (st.open && hadFocus) {
        var btns = queryAll(body, "up-rm-redeem"), next = null;
        for (var i = 0; i < btns.length; i++) {
          if (focusCid && btns[i].getAttribute("data-credit-id") === focusCid && !btns[i].disabled) { next = btns[i]; break; }
        }
        if (next && next.focus) next.focus();
        else if (ui.dialog && ui.dialog.focus) ui.dialog.focus();
      }
    }
    function buildResetModalDom(onRefresh, onClose) {
      var bd = el("div", "up-rm-backdrop"); bd.hidden = true;
      var dlg = bd.appendChild(el("div", "up-rm"));
      dlg.hidden = true;
      dlg.setAttribute("role", "dialog"); dlg.setAttribute("aria-modal", "true");
      dlg.setAttribute("aria-labelledby", "up-rm-title"); dlg.setAttribute("tabindex", "-1");
      var hd = dlg.appendChild(el("div", "up-rm-hd")), titles = hd.appendChild(el("div", "up-rm-titles"));
      var titleEl = titles.appendChild(el("h2", "up-rm-title", tr("js.usage.rst_title"))); titleEl.id = "up-rm-title";
      var sub = titles.appendChild(el("div", "up-rm-sub")), act = hd.appendChild(el("div", "up-rm-hd-act"));
      var rBtn = act.appendChild(el("button", "up-rm-iconbtn up-rm-refresh")); rBtn.type = "button";
      rBtn.setAttribute("aria-label", t("refresh")); rBtn.title = t("refresh"); rBtn.appendChild(svgIcon(REFRESH_PATH, "up-ic"));
      rBtn.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); onRefresh(); });
      var cBtn = act.appendChild(el("button", "up-rm-iconbtn up-rm-close")); cBtn.type = "button";
      cBtn.setAttribute("aria-label", tr("js.usage.rst_close")); cBtn.title = tr("js.usage.rst_close"); cBtn.appendChild(svgIcon(RM_CLOSE_PATH, "up-ic"));
      cBtn.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); onClose(); });
      var body = dlg.appendChild(el("div", "up-rm-body"));
      return { backdrop: bd, dialog: dlg, sub: sub, refreshBtn: rBtn, body: body };
    }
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
