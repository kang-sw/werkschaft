  var compactAgentStateKey = "";
  var compactLeadWorking = false, compactProcessSeen = false, compactProcessRunning = null, compactLeadStale = false;
  // Both head and convlive swaps feed this relay; refreshes are edge-triggered,
  // so streaming token swaps do not poll or burst duplicate reads.
  function compactRelayAgentState() {
    if (!(typeof compact !== "undefined" && compact && window.parent && window.parent !== window)) return;
    if (typeof hostedPage !== "undefined" && !hostedPage && !(typeof handedPage !== "undefined" && handedPage)) return;
    var st = typeof lead !== "undefined" && lead ? lead.st : null;
    var gone = !!(typeof lead !== "undefined" && lead && lead.gone);
    var running = !!((st && st.status === "running") || (typeof leadWorking === "function" && leadWorking()));
    var headEl = doc.querySelector("#r-head .tph-id[data-process-running]");
    var status = st ? String(st.status || "") : gone ? "closed" : running ? "running" : "idle";
    var process = st ? !!st.process : headEl ? headEl.getAttribute("data-process-running") === "1" : running;
    var compacting = st ? !!st.compacting : !!(headEl && headEl.getAttribute("data-compacting") === "1");
    if (status === "closed" || status === "handed_off") { running = false; process = false; compacting = false; }
    var payload = {
      wsCompanionCompact: "agent-state", rid: String(rid || ""), status: status,
      process: process, running: running, compacting: compacting,
      canControl: st ? !!st.can_control : !!(root && root.hasAttribute("data-can-edit-settings")),
      safeStop: st ? !!st.safe_stop : false
    };
    var key = JSON.stringify(payload);
    if (key === compactAgentStateKey) return;
    compactAgentStateKey = key;
    window.parent.postMessage(payload, location.origin);
    if (typeof miniFrameSyncState === "function") miniFrameSyncState();
  }
  // leadGone reports a state with no process to control: closed for good,
  // or handed to a terminal.
  function leadGone(st) { return !st || st.status === "closed" || st.status === "handed_off"; }
  function leadCan() { var st = lead.st; return !!(st && st.can_control && !leadGone(st)); }
  // leadEpoch advances when a model choice starts and when it settles; a
  // state read or action answer begun under another epoch may predate the
  // accepted choice, so it reads again instead of publishing over it.
  var leadEpoch = 0;
  // leadFetch reads the viewed session's state and draws it; a read asked
  // for while one is in flight runs once after it.
  function leadFetch() {
    if ((!hostedPage && !handedPage) || !window.fetch) return;
    if (lead.busy) { lead.again = true; return; }
    lead.busy = true;
    var updateControls = typeof wbControls !== "undefined" && wbControls && wbControls.beginRead();
    var live = typeof sessionCurrent === "function" ? sessionCurrent() : null, epoch = leadEpoch;
    tkFetch("/agents/" + encodeURIComponent(rid), undefined, function (status, v) {
      if (live && !live()) {
        return;
      }
      lead.busy = false;
      if (epoch !== leadEpoch) { lead.again = false; leadFetch(); return; }
      // A daemon that no longer runs the session answers 404: the page then
      // shows it as any session it only watches.
      if (updateControls && (status === 200 || status === 404)) {
        v = updateControls(status === 200 ? v : null);
        if (v === undefined) return;
        status = v ? 200 : 404;
      }
      if (status === 200 && v.id) { lead.st = v; lead.gone = false; }
      else if (status === 404) { lead.st = null; lead.gone = true; }
      if (status === 200 || status === 404) leadDraw();
      if (lead.again) { lead.again = false; leadFetch(); }
    });
  }
  function apChanged() {
    document.dispatchEvent(new CustomEvent("ws-approval-rows-changed"));
  }
  function apMetadata(el, a) {
    el.setAttribute("data-audit-owner", "approval");
    el.setAttribute("data-approval-id", String(a.id));
    if (a.tool_use_id) el.setAttribute("data-approval-call", String(a.tool_use_id));
    if (a.started_at) el.setAttribute("data-at", new Date(a.started_at).toISOString());
  }
  // State contains pending prompts only; disappearance cannot prove a decision.
  // Client-owned rows have no data-entry, so transcript merges retain them.
  function apMountAnswered() {
    var convo = $("convo"), changed = false;
    if (!convo) return false;
    var box = convo.querySelector(".centries");
    if (!box) return false;
    var oldest = box.querySelector("[data-entry][data-at]");
    var cutoff = oldest ? Date.parse(oldest.getAttribute("data-at")) : NaN;
    Object.keys(lead.answered).forEach(function (id) {
      var row = lead.answered[id], at = Date.parse(row.getAttribute("data-at"));
      if (isFinite(at) && isFinite(cutoff) && at < cutoff) {
        if (row.parentNode) { row.remove(); changed = true; }
        delete lead.answered[id];
        return;
      }
      var before = null;
      Array.prototype.some.call(box.children, function (child) {
        if (child === row) return false;
        var stamp = Date.parse(child.getAttribute("data-at"));
        var other = child.getAttribute("data-approval-id");
        if (stamp > at || (stamp === at && other && other > id)) { before = child; return true; }
        return false;
      });
      if (row.parentNode !== box || row.nextSibling !== before) {
        box.insertBefore(row, before);
        changed = true;
      }
    });
    return changed;
  }
  function apAnswered(a, behavior, message, pending) {
    if (lead.answered[a.id]) return;
    var row = mk("details", "apanswered");
    apMetadata(row, a);
    var h = row.appendChild(mk("summary", "conv-row"));
    h.appendChild(mk("span", "row-icon")).appendChild(gIcon(behavior === "allow" ? "check" : "x"));
    var content = h.appendChild(mk("span", "row-content"));
    content.appendChild(mk("b", null, wsT("js.ap.answered")));
    content.appendChild(mk("code", null, toolLabel(String(a.tool || ""))));
    content.appendChild(mk("span", null, wsT(behavior === "allow" ? "js.ap.allow" : "js.ap.deny")));
    if (a.started_at) content.appendChild(mk("span", "apwait", Math.max(0, Math.round((Date.now() - a.started_at) / 1000)) + "s"));
    var time = h.appendChild(mk("span", "row-time"));
    if (a.started_at) {
      var t = time.appendChild(mk("time", "t"));
      t.setAttribute("data-ms", String(a.started_at));
      t.setAttribute("data-f", "clock");
    }
    h.appendChild(mk("span", "row-chevron")).appendChild(gIcon("chev"));
    var body = row.appendChild(mk("div", "row-details"));
    if (a.description) body.appendChild(mk("div", "apdesc", String(a.description)));
    var text = WsRail.approvalText(a.input);
    if (text) body.appendChild(mk("pre", "apin", text));
    if (message) body.appendChild(mk("div", "apdesc", message));
    // Preserve already-linked audit nodes when the pending card becomes a trace.
    var audit = pending.querySelector(".conv-audit-items") || mk("div", "conv-audit-items");
    row.appendChild(audit);
    lead.answered[a.id] = row;
    apMountAnswered();
    fmtTimes(row);
    lead.approvalChanged = true;
  }
  document.addEventListener("ws-entries-merged", function () {
    if (apMountAnswered()) apChanged();
  });
  // apCard builds the card of approval request a: the tool, the request's
  // description, a readable preview of the input, and Allow and Deny (Deny
  // opens an optional message to send with it). A viewer without the
  // controls (can false) gets the card with one line saying where it is
  // answered. An answer that comes too late (409: another page answered, or
  // the harness withdrew the request) only reads the state again.
  function apCard(a, can) {
    var C = { busy: false };
    var el = C.el = mk("div", "apcard");
    apMetadata(el, a);
    var h = el.appendChild(mk("div", "aph conv-row"));
    h.appendChild(mk("span", "row-icon")).appendChild(gIcon("lock"));
    var content = h.appendChild(mk("span", "row-content"));
    content.appendChild(mk("b", null, wsT("js.ap.title")));
    content.appendChild(mk("code", null, toolLabel(String(a.tool || "")))).title = String(a.tool || "");
    if (a.agent_id) content.appendChild(mk("span", "apsub", wsT("js.ap.agent")));
    C.n = content.appendChild(mk("span", "apn"));
    var time = h.appendChild(mk("span", "row-time"));
    if (a.started_at) {
      var t = time.appendChild(mk("time", "t"));
      t.setAttribute("data-ms", String(a.started_at));
      t.setAttribute("data-f", "since");
    }
    h.appendChild(mk("span", "row-chevron"));
    el.appendChild(mk("div", "conv-audit-items"));
    var b = el.appendChild(mk("div", "apb")), text = WsRail.approvalText(a.input);
    if (a.description) b.appendChild(mk("div", "apdesc", String(a.description)));
    if (text) b.appendChild(mk("pre", "apin", text));
    // A child's folded escalation carries a deadline and a nonce.
    var F = C.fold = apFold(a, el, content, b);
    if (!can) {
      var ro = el.appendChild(mk("div", "apro"));
      ro.appendChild(gIcon("lock"));
      ro.appendChild(mk("span", null, wsT("js.ap.readonly")));
      return C;
    }
    function btn(box, cls, icon, label) {
      var x = box.appendChild(rpBtn(cls));
      if (icon) x.appendChild(gIcon(icon));
      x.appendChild(mk("span", null, label));
      return x;
    }
    var act = el.appendChild(mk("div", "apact"));
    var allow = btn(act, "btn allow", "check", wsT("js.ap.allow")), deny = btn(act, "btn deny", "x", wsT("js.ap.deny"));
    deny.setAttribute("aria-expanded", "false");
    var dn = el.appendChild(mk("div", "apdeny"));
    dn.hidden = true;
    var msg = dn.appendChild(mk("textarea", "apmsg"));
    msg.rows = 2;
    msg.placeholder = wsT("js.ap.deny.placeholder");
    msg.setAttribute("aria-label", wsT("js.ap.deny.placeholder"));
    var dr = dn.appendChild(mk("div", "aprow"));
    dr.appendChild(mk("span", "apnote", wsT("js.ap.deny.note")));
    var back = btn(dr, "btn", "", wsT("js.rail.cancel")), send = btn(dr, "btn go deny", "", wsT("js.ap.deny.send"));
    var err = el.appendChild(mk("p", "aperr"));
    err.hidden = true;
    err.setAttribute("aria-live", "polite");
    function sync() { [allow, deny, back, send, msg].forEach(function (x) { x.disabled = C.busy || !!(F && F.done); }); }
    if (F) {
      F.onSettle = function () { dn.hidden = true; act.hidden = false; sync(); };
      if (F.done) F.onSettle();
    }
    function denying(on) {
      var pin = pinned();
      dn.hidden = !on;
      act.hidden = on;
      deny.setAttribute("aria-expanded", String(on));
      (on ? msg : deny).focus();
      if (pin) (typeof queuePinConvo === "function" ? queuePinConvo() : pinConvo());
    }
    function answer(behavior) {
      if (C.busy || F && F.done) return;
      notifAsk();
      var body = { behavior: behavior }, why = msg.value.trim();
      if (behavior === "deny" && why) body.message = why;
      if (a.nonce) body.nonce = String(a.nonce);
      C.busy = true;
      err.hidden = true;
      sync();
      var epoch = leadEpoch;
      railPost("/agents/" + encodeURIComponent(rid) + "/approvals/" + encodeURIComponent(String(a.id)), body, function (st, v, s) {
        C.busy = false;
        sync();
        // A switch or newer read since the post owns lead.st; refetch instead.
        if (st === 200 && v.id) { apAnswered(a, behavior, body.message, el); if (epoch === leadEpoch) lead.st = v; else leadFetch(); leadDraw(); return; }
        // A folded card refused (403) or settled elsewhere (409) ends here.
        if (F && (st === 403 || st === 409)) { F.settle(wsT(st === 403 ? "js.ap.fold.refused" : "js.ap.fold.late")); leadFetch(); return; }
        if (st === 409) { leadFetch(); return; }
        err.textContent = leadErr(st, s);
        err.hidden = false;
      });
    }
    allow.addEventListener("click", function () { answer("allow"); });
    deny.addEventListener("click", function () { denying(true); });
    back.addEventListener("click", function () { denying(false); });
    send.addEventListener("click", function () { answer("deny"); });
    msg.addEventListener("keydown", function (e) {
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.isComposing) { e.preventDefault(); answer("deny"); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); denying(false); }
    });
    return C;
  }
  // leadDraw shows the read state: the open session menu, one
  // card per waiting approval (oldest first, numbered when several wait),
  // and, when the harness waits on an answer no card can give, a notice in
  // their place. While the box shows anything, the conversation's own
  // permission line (the same wait, as text) is hidden.
  function leadDraw() {
    compactRelayAgentState();
    var st = lead.st, box = $("apbox");
    if (typeof wbControls !== "undefined" && wbControls && (st || lead.gone)) wbControls.sync(st);
    composerSync(st);
    if (rp.P && rp.kind === "sess") {
      if (leadCan()) rp.P.draw();
      else railPopClose(false);
    }
    handedDraw(st);
    harnessDraw(st);
    quotaDraw(st);
    authRefreshDraw(st);
    workflowModeBannerDraw(st);
    modelMetadataWarningDraw(st);
    if (!box) return;
    var open = !leadGone(st), pin = pinned(), keep = {}, changed = apMountAnswered() || !!lead.approvalChanged;
    lead.approvalChanged = false;
    var list = open && Array.isArray(st.approvals) ? st.approvals.filter(function (a) { return a && a.id; }) : [];
    var need = open && !list.length && st.action_needed ? String(st.action_needed) : "";
    list.forEach(function (a) { keep[a.id] = true; });
    Object.keys(lead.cards).forEach(function (id) {
      if (keep[id]) return;
      if (lead.cards[id].fold) lead.cards[id].fold.stop();
      lead.cards[id].el.remove();
      changed = true;
      delete lead.cards[id];
    });
    list.forEach(function (a, i) {
      var c = lead.cards[a.id] || (lead.cards[a.id] = apCard(a, !!st.can_control));
      if (box.children[i] !== c.el) { box.insertBefore(c.el, box.children[i] || null); changed = true; }
      c.n.textContent = (i + 1) + "/" + list.length;
      c.n.hidden = list.length < 2;
    });
    if (need && !lead.need) {
      lead.need = mk("div", "apneed");
      lead.need.appendChild(gIcon("lock"));
      lead.need.appendChild(mk("span", null, wsT("js.ap.needed")));
    }
    if (lead.need) {
      // the daemon's own wording, in English, stays readable on hover
      lead.need.title = need;
      if (need) box.appendChild(lead.need);
      else lead.need.remove();
    }
    box.hidden = !list.length && !need;
    if (convo) convo.classList.toggle("ap-on", !box.hidden);
    fmtTimes(box);
    if (changed) apChanged();
    if (pin) (typeof queuePinConvo === "function" ? queuePinConvo() : pinConvo());
  }
  // handedDraw shows, while st says the session was handed to a terminal,
  // the notice that says so under the banner, with the command that resumes
  // it there and its copy button when the state carries one; any other
  // state takes the notice away. The notice is outside the regions, so an
  // update leaves it.
  var handedEl = null;
  function handedDraw(st) {
    var n = WsRail ? WsRail.handedNotice(st) : null;
    if (!n) { if (handedEl) { handedEl.remove(); handedEl = null; } return; }
    if (handedEl && handedEl.wsKey === n.command) return;
    var banner = $("dash-banner");
    if (!banner) return;
    var el = mk("div", "handed");
    el.wsKey = n.command;
    el.setAttribute("role", "status");
    el.appendChild(luIcon("square-terminal"));
    var body = el.appendChild(mk("div", "hdbody"));
    body.appendChild(mk("span", "hdtext", wsT("js.lead.handed")));
    if (n.command) {
      body.appendChild(mk("span", "hdlbl", wsT("js.lead.handed.resume")));
      var line = body.appendChild(mk("span", "hdcmd"));
      line.appendChild(mk("code", null, n.command));
      var copy = line.appendChild(rpBtn("hdcopy"));
      copy.title = wsT("js.lead.handed.copy");
      copy.setAttribute("aria-label", wsT("js.lead.handed.copy"));
      copy.appendChild(gIcon("copy"));
      copy.addEventListener("click", function () { copyText(n.command); });
    }
    if (handedEl) handedEl.remove();
    banner.parentNode.insertBefore(el, banner.nextSibling);
    handedEl = el;
  }
  // Warn once per distinct harness notice for the lifetime of this page,
  // even when state updates clear a notice and later bring it back.
  var harnessNotices = new Set();
  function harnessDraw(st) {
    var c = !leadGone(st) && st.capabilities, lines = [];
    if (c && Array.isArray(c.demoted) && c.demoted.length) lines.push(wsT("js.lead.harness.demoted", c.demoted.map(String).join(", ")));
    if (!lines.length || !window.WsToast) return;
    var key = lines.join(" ");
    if (harnessNotices.has(key)) return;
    window.WsToast.show(key, { kind: "warn" });
    harnessNotices.add(key);
  }
  // quotaDraw renders a hosted lead's post-usage-limit continuation status and,
  // only for viewers holding control authority (st.can_control), manual
  // schedule / cancel buttons. Resume timestamps use static <time data-f="dt">
  // with zero countdown timers or idle animations.
  var quotaState = { busy: false, sig: "" };
  function quotaToast(text, kind) {
    if (window.WsToast) window.WsToast.show(text, { kind: kind || "info" });
    else toast(text);
  }
  function quotaAction(kind) {
    if (quotaState.busy || !leadCan()) return;
    quotaState.busy = true;
    quotaDraw(lead.st);
    var url = "/agents/" + encodeURIComponent(rid) + (kind === "cancel" ? "/quota-continuation/cancel" : "/quota-continuation");
    var epoch = leadEpoch;
    railPost(url, {}, function (st, v, s) {
      quotaState.busy = false;
      if (st === 200 && v && v.id) {
        if (epoch === leadEpoch) lead.st = v;
        else leadFetch();
        leadDraw();
        quotaToast(wsT(kind === "cancel" ? "js.quota.cancelled_toast" : "js.quota.scheduled_toast"), "info");
        return;
      }
      if (st === 409) leadFetch();
      quotaToast(leadErr(st, s), "warn");
      leadDraw();
    });
  }
  // The account re-authentication card (frontend/src/auth-refresh.ts) sits
  // above the quota card. One controller serves the page; a session swap
  // resets it, so a click or answer from the previous session never lands.
  var authRefresh = null;
  var authPostGen = 0;
  var authPostSnap = null;
  function authRefreshCtl() {
    if (authRefresh) return authRefresh;
    var mod = window.WsAuthRefresh;
    if (!mod || typeof mod.createAuthRefresh !== "function") return null;
    authRefresh = mod.createAuthRefresh({
      doc: doc,
      anchor: function () { return $("qcbox"); },
      t: function () { return wsT.apply(null, arguments); },
      wsTn: function (key, n) { return wsTn(key, n); },
      icon: function (name) { return gIcon(name); },
      post: function (body, done) {
        var page = rid, st = lead.st, epoch = leadEpoch, postGen = authPostGen;
        var live = typeof sessionCurrent === "function" ? sessionCurrent() : null;
        var snap = { page: page, st: st, epoch: epoch, postGen: postGen, live: live };
        railPost("/agents/" + encodeURIComponent(page) + "/auth-refresh", body, function (status, v, txt) {
          var obj = v && typeof v === "object" ? v : null;
          if (postGen !== authPostGen || page !== rid || (live && !live())) {
            if (authPostSnap === snap) authPostSnap = null;
            return;
          }
          authPostSnap = snap;
          try {
            done(status, obj, txt || "");
          } finally {
            if (authPostSnap === snap) authPostSnap = null;
          }
        });
      },
      current: function () {
        var page = rid, live = typeof sessionCurrent === "function" ? sessionCurrent() : null;
        return function () { return page === rid && (!live || live()); };
      },
      apply: function (v) {
        var snap = authPostSnap;
        authPostSnap = null;
        if (snap) {
          if (snap.postGen !== authPostGen || snap.page !== rid || (snap.live && !snap.live())) return;
          if (lead.st !== snap.st || leadEpoch !== snap.epoch) {
            leadFetch();
            leadDraw();
            return;
          }
        }
        leadEpoch++;
        lead.st = v;
        lead.gone = false;
        leadDraw();
      },
      refresh: function () { leadFetch(); },
      error: function (status, txt) { toast(leadErr(status, txt)); },
      openSettings: authRefreshSettings,
      pinned: function () { return pinned(); },
      queuePin: function () { queuePinConvo(); }
    });
    return authRefresh;
  }
  function authRefreshDraw(st) { var c = authRefreshCtl(); if (c) c.draw(st); }
  function authRefreshSettings(href) {
    if (typeof window.wsOpenSettings === "function") window.wsOpenSettings(href);
    else location.href = href;
  }
  // authRefreshReveal answers the head's login badge (here or mirrored in
  // the shell): it shows and focuses the card, or opens the account settings
  // when this page has no card to show.
  function authRefreshReveal() {
    var c = authRefreshCtl();
    if (c && c.reveal()) return;
    var st = lead.st, h = st && typeof st.backend === "string" && st.backend ? "&provider=" + encodeURIComponent(st.backend) : "";
    authRefreshSettings("/settings?section=account" + h);
  }
  doc.addEventListener("click", function (e) {
    var t = e.target;
    // The shell's mirrored head forwards its badge to the shown frame instead.
    if (e.defaultPrevented || (typeof shell !== "undefined" && shell)) return;
    if (!t || !t.closest || !t.closest("[data-auth-badge]")) return;
    e.preventDefault();
    authRefreshReveal();
  });
  // The workflow-mode mismatch banner (frontend/src/workflow-mode-banner.ts)
  // sits before #qcbox. It reacts immediately to SSE #r-head swaps and to
  // GET /agents/<id> state updates, with generation guards across session swaps.
  var wmBanner = null;
  var wmPostGen = 0;
  function workflowModeBannerCtl() {
    if (wmBanner) return wmBanner;
    var mod = window.WsWorkflowModeBanner;
    if (!mod || typeof mod.createWorkflowModeBanner !== "function") return null;
    wmBanner = mod.createWorkflowModeBanner({
      doc: doc,
      anchor: function () { return $("qcbox"); },
      t: function () { return wsT.apply(null, arguments); },
      post: function (body, done) {
        var page = rid, postGen = wmPostGen;
        var live = typeof sessionCurrent === "function" ? sessionCurrent() : null;
        railPost("/agents/" + encodeURIComponent(page) + "/apply-workflow-mode", body, function (status, v, txt) {
          var obj = v && typeof v === "object" ? v : null;
          if (postGen !== wmPostGen || page !== rid || (live && !live())) return;
          done(status, obj, txt || "");
        });
      },
      current: function () {
        var page = rid, postGen = wmPostGen, live = typeof sessionCurrent === "function" ? sessionCurrent() : null;
        return function () { return postGen === wmPostGen && page === rid && (!live || live()); };
      },
      refresh: function () { leadFetch(); },
      formatError: function (status, txt) { return leadErr(status, txt); },
      error: function (status, txt) { toast(leadErr(status, txt)); },
      pinned: function () { return pinned(); },
      queuePin: function () { queuePinConvo(); }
    });
    return wmBanner;
  }
  function workflowModeHeadState() {
    var mod = window.WsWorkflowModeBanner;
    if (!mod || typeof mod.workflowModeStateFromHead !== "function") return null;
    var r = typeof root !== "undefined" && root ? root : doc.documentElement;
    var isChild = !!(r && r.hasAttribute && r.hasAttribute("data-child"));
    var canControl = !!(r && r.hasAttribute && (r.hasAttribute("data-can-control") || r.hasAttribute("data-can-edit-settings")));
    return mod.workflowModeStateFromHead(doc, {
      rid: String(rid || ""),
      hosted: typeof hostedPage !== "undefined" && !!hostedPage,
      handed: typeof handedPage !== "undefined" && !!handedPage,
      isChild: isChild,
      canControl: canControl
    });
  }
  function workflowModeBannerSyncHead() {
    var c = workflowModeBannerCtl();
    if (!c) return;
    if (lead.gone || (lead.st && (leadGone(lead.st) || !lead.st.lead || lead.st.is_child || lead.st.can_control === false))) {
      c.draw(lead.gone ? null : lead.st);
      return;
    }
    c.drawHead(workflowModeHeadState());
  }
  function workflowModeBannerDraw(st) {
    var c = workflowModeBannerCtl();
    if (!c) return;
    if (lead.gone) { c.draw(null); return; }
    if (st) { c.draw(st); return; }
    c.drawHead(workflowModeHeadState());
  }
  var mmwState = { sig: "" };
  function mmwFormatCount(n) {
    var v = Number(n);
    if (!isFinite(v) || v <= 0) return "";
    var lang = typeof wsI18n === "object" && wsI18n && wsI18n.lang || undefined;
    try { return Math.floor(v).toLocaleString(lang); } catch (e) { return String(Math.floor(v)); }
  }
  // modelMetadataWarningDraw renders a single nonfatal current-session warning
  // row for provisional or stale OpenRouter model metadata on both hosted leads
  // and hosted workers, and clears it on recovery, session switch, or close.
  function modelMetadataWarningDraw(st) {
    var box = $("mmwbox");
    if (!box) return;
    var w = !leadGone(st) && st && st.model_metadata_warning && typeof st.model_metadata_warning === "object"
      ? st.model_metadata_warning : null;
    var source = w && typeof w.source === "string" ? w.source : "";
    var model = w && typeof w.model === "string" ? w.model : "";
    if (!w || !model || (source !== "stale" && source !== "provisional")) {
      var had = !box.hidden || (box.children && box.children.length > 0);
      if (had) {
        var pinClear = typeof pinned === "function" && pinned();
        box.hidden = true;
        box.textContent = "";
        if (pinClear) (typeof queuePinConvo === "function" ? queuePinConvo() : pinConvo());
      }
      mmwState.sig = "";
      return;
    }
    var ctx = Number(w.contextWindow);
    if (!isFinite(ctx) || ctx < 0) ctx = 0;
    var maxOut = Number(w.maxTokens);
    if (!isFinite(maxOut) || maxOut < 0) maxOut = 0;
    var pricingKnown = w.pricingKnown === true;
    var lang = typeof wsI18n === "object" && wsI18n && wsI18n.lang || "";
    var sig = JSON.stringify([model, source, ctx, maxOut, pricingKnown, lang]);
    if (mmwState.sig === sig && !box.hidden && box.children && box.children.length === 1) return;
    mmwState.sig = sig;
    var pin = typeof pinned === "function" && pinned();
    box.textContent = "";
    var row = mk("div", "mmwrow mmwrow-" + source);
    row.setAttribute("role", "status");
    row.setAttribute("aria-live", "polite");
    row.setAttribute("data-mmw-source", source);
    row.setAttribute("data-mmw-model", model);
    var ico = row.appendChild(mk("span", "mmwicon"));
    ico.setAttribute("aria-hidden", "true");
    ico.appendChild(gIcon("warn"));
    var body = row.appendChild(mk("div", "mmwbody"));
    var hd = body.appendChild(mk("div", "mmwhd"));
    hd.appendChild(mk("b", "mmwtitle", wsT(source === "stale" ? "js.model_warn.title.stale" : "js.model_warn.title.provisional")));
    hd.appendChild(mk("code", "mmwmodel", model));
    var priceTag = hd.appendChild(mk("span", pricingKnown ? "mmwprice" : "mmwprice is-unknown",
      wsT(pricingKnown ? "js.model_warn.pricing.cached" : "js.model_warn.pricing.unknown")));
    priceTag.setAttribute("data-mmw-pricing", pricingKnown ? "known" : "unknown");
    var ctxStr = mmwFormatCount(ctx) || "0";
    var maxStr = mmwFormatCount(maxOut) || "0";
    body.appendChild(mk("div", "mmwdesc",
      wsT(source === "stale" ? "js.model_warn.body.stale" : "js.model_warn.body.provisional", ctxStr, maxStr)));
    box.appendChild(row);
    box.hidden = false;
    if (pin) (typeof queuePinConvo === "function" ? queuePinConvo() : pinConvo());
  }
  function quotaDraw(st) {
    var box = $("qcbox");
    if (!box) return;
    if (!st || !st.lead || st.is_child || leadGone(st)) {
      if (!box.hidden || box.childNodes.length) { box.hidden = true; box.textContent = ""; }
      quotaState.sig = "";
      return;
    }
    var qc = st.quota_continuation || null;
    if (qc && qc.status === "in_flight") {
      if (!box.hidden || box.childNodes.length) { box.hidden = true; box.textContent = ""; }
      quotaState.sig = "";
      return;
    }
    var fail = st.failure && st.failure.kind === "usage_limit" ? st.failure : null;
    var can = !!st.can_control;
    var mode = "";
    if (qc && qc.status === "scheduled" && qc.resume_at > 0) mode = "scheduled";
    else if (qc && qc.status === "exhausted") mode = "exhausted";
    else if (fail && can && st.status !== "running") mode = "ready";
    if (!mode) {
      if (!box.hidden || box.childNodes.length) { box.hidden = true; box.textContent = ""; }
      quotaState.sig = "";
      return;
    }
    var canSwitch = can && (typeof harnessSwitchCurrentSupported !== "function" || harnessSwitchCurrentSupported(st.backend));
    var sig = JSON.stringify([
      mode, can, canSwitch, quotaState.busy, String(st.backend || ""),
      fail ? Number(fail.resetsAt || 0) : 0,
      qc ? [qc.status || "", Number(qc.resume_at || 0), Number(qc.attempts || 0), Number(qc.max_attempts || 0)] : null
    ]);
    if (quotaState.sig === sig && !box.hidden) return;
    quotaState.sig = sig;
    var pin = pinned();
    box.textContent = "";
    var card = mk("div", "qccard qccard-" + mode);
    card.setAttribute("role", "status");
    card.setAttribute("data-qc-mode", mode);
    var body = card.appendChild(mk("div", "qcbody"));
    var hd = body.appendChild(mk("div", "qchd"));
    hd.appendChild(gIcon(mode === "scheduled" ? "clock" : "x"));
    var titleKey = mode === "scheduled" ? "js.quota.title.scheduled" : (mode === "exhausted" ? "js.quota.title.exhausted" : "js.quota.title.ready");
    hd.appendChild(mk("b", "qctitle", wsT(titleKey)));
    if (mode === "scheduled") {
      var meta = hd.appendChild(mk("span", "qcmeta"));
      meta.appendChild(doc.createTextNode(wsT("js.quota.resume_at") + " "));
      var tm = meta.appendChild(mk("time", "t"));
      tm.setAttribute("data-ms", String(qc.resume_at));
      tm.setAttribute("data-f", "dt");
      if (qc.max_attempts > 0) {
        var attText = qc.attempts > 0
          ? wsT("js.quota.attempt", String(qc.attempts), String(qc.max_attempts))
          : wsT("js.quota.fallback_hourly", String(qc.max_attempts));
        hd.appendChild(mk("span", "qcatt", attText));
      }
    } else if (mode === "ready") {
      if (fail && fail.resetsAt > 0) {
        var rmeta = hd.appendChild(mk("span", "qcmeta"));
        rmeta.appendChild(doc.createTextNode(wsT("js.quota.resets_at") + " "));
        var rtm = rmeta.appendChild(mk("time", "t"));
        rtm.setAttribute("data-ms", String(fail.resetsAt));
        rtm.setAttribute("data-f", "dt");
      }
      body.appendChild(mk("div", "qcdesc", wsT("js.quota.ready_hint")));
    } else if (mode === "exhausted") {
      var maxA = Number(qc.max_attempts || 6);
      var attA = Number(qc.attempts || maxA);
      body.appendChild(mk("div", "qcdesc", wsT("js.quota.exhausted_hint", String(attA), String(maxA))));
    }
    if (can) {
      var act = card.appendChild(mk("div", "qcact"));
      if (mode === "scheduled") {
        var cancelBtn = act.appendChild(rpBtn("btn qccancel", wsT("js.quota.cancel")));
        cancelBtn.setAttribute("data-qc-act", "cancel");
        cancelBtn.disabled = quotaState.busy;
        cancelBtn.addEventListener("click", function () { quotaAction("cancel"); });
      } else {
        var schedBtn = act.appendChild(rpBtn("btn go qcsched", wsT("js.quota.schedule")));
        schedBtn.setAttribute("data-qc-act", "schedule");
        schedBtn.disabled = quotaState.busy;
        schedBtn.addEventListener("click", function () { quotaAction("schedule"); });
      }
      if (canSwitch) {
        var swBtn = act.appendChild(rpBtn("btn qcswitch", wsT("js.quota.switch_harness")));
        swBtn.setAttribute("data-qc-act", "switch-harness");
        swBtn.disabled = quotaState.busy;
        swBtn.addEventListener("click", function () {
          if (typeof openHarnessSwitcher === "function") openHarnessSwitcher(swBtn);
        });
      }
    }
    box.appendChild(card);
    box.hidden = false;
    fmtTimes(box);
    if (pin) (typeof queuePinConvo === "function" ? queuePinConvo() : pinConvo());
  }
  // leadKey is the conversation's live host/permission state as the state
  // follows it: permission slot, quota state, and turn activity while a
  // usage-limit alert can expose manual scheduling.
  function leadKey() {
    var c = region("convlive"), clive = c && c.querySelector(".clive");
    var quotaFailure = clive && clive.getAttribute("data-qc-fail") || "";
    var slot = c && c.querySelector(".apslot");
    var t = slot && slot.querySelector("time[data-ms]"), code = slot && slot.querySelector("code"), args = slot && slot.querySelector(".args");
    var parts = [
      t ? t.getAttribute("data-ms") : "",
      code ? code.title : "",
      args ? args.textContent : "",
      quotaFailure,
      quotaFailure === "usage_limit" && clive.hasAttribute("data-turn") ? "running" : "",
      clive ? (clive.getAttribute("data-qc-reset") || "") : "",
      clive ? (clive.getAttribute("data-qc-status") || "") : "",
      clive ? (clive.getAttribute("data-qc-resume") || "") : "",
      clive ? (clive.getAttribute("data-qc-att") || "") : ""
    ];
    return parts.join("\n");
  }
  function leadStateChanged() {
    var working = typeof leadWorking === "function" && leadWorking();
    var headEl = doc.querySelector("#r-head .tph-id[data-process-running]");
    var process = headEl ? headEl.getAttribute("data-process-running") === "1" : null;
    var workingChanged = working !== compactLeadWorking;
    var processChanged = compactProcessSeen && process !== compactProcessRunning;
    var stale = !!(working && lead.st && !lead.st.process);
    var staleChanged = stale && !compactLeadStale;
    compactLeadWorking = working;
    compactProcessSeen = true;
    compactProcessRunning = process;
    compactLeadStale = stale;
    var refresh = workingChanged || processChanged || staleChanged;
    compactRelayAgentState();
    harnessPopoverDraw();
    if (refresh) leadFetch();
    return refresh;
  }
  // leadSwapped runs after an update of a region the state follows.
  function leadSwapped(name) {
    var refresh = false;
    if (name === "head") {
      document.querySelectorAll("[data-child-close]").forEach(function (b) {
        if (subagentClosing[b.getAttribute("data-reply-id")] === "closed") markChildCloseButton(b);
      });
      workflowModeBannerSyncHead();
    }
    if (name === "head" || name === "convlive") refresh = leadStateChanged();
    if (name === "head" && lead.st) composerSync(lead.st);
    if (handedPage && !hostedPage) {
      if (name === "head" && !refresh) leadFetch();
      return;
    }
    if (!hostedPage) return;
    if (name === "head") {
      if (rp.P && rp.kind === "sess") railPopSync();
      if (!refresh) leadFetch();
      return;
    }
    var key = leadKey();
    if (key === lead.key) return;
    lead.key = key;
    if (!refresh) leadFetch();
  }

  // The footer trigger stays outside swapped regions.
  var composerTrigger = $("composer-harness"), composerRequest = false, composerGeneration = 0;
  // Generations whose /harness switch started as a Companion Brain choice:
  // their answers never announce a switch once that session is gone.
  var companionSwitchGens = new Set();
  var composerBase = hostedHarnessAdapter({
    getState: function () { return lead.st; },
    getId: function () { return rid; },
    isBusy: function () { return composerRequest; },
    getGen: function () { return composerGeneration; },
    isLive: function (gen) { return gen === composerGeneration; },
    apply: function (body) {
      var gen = composerGeneration, id = rid;
      if (composerRequest || leadActions.has(id)) return;
      composerRequest = true;
      leadActions.add(id);
      leadEpoch++;
      composerSync(lead.st);
      railPost("/agents/" + encodeURIComponent(id) + "/settings", body, function (status, v, txt) {
        leadActions.delete(id);
        if (gen !== composerGeneration) return;
        leadEpoch++;
        composerRequest = false;
        if (status === 200 && v && v.id) { lead.st = v; lead.gone = false; }
        else { toast(leadErr(status, txt)); leadFetch(); }
        leadDraw();
      });
    },
    onStart: function () {
      leadEpoch++;
      companionPick.switching = companionOn();
      if (companionPick.switching) { companionPick.error = ""; companionPick.lost = false; companionSwitchGens.add(composerGeneration); }
      composerSync(lead.st);
    },
    onDone: function () { leadEpoch++; },
    onUpdated: function (id, v, gen) {
      var brain = companionSwitchGens.delete(gen);
      if (id !== rid || gen !== composerGeneration) return brain ? { quiet: true } : null;
      var was = companionPick.switching;
      companionPick.switching = false;
      // A Companion switch answered without the role cannot be shown as
      // the saved Brain choice (nor completed as a switch); read the
      // session again instead.
      if (was && v.companion_role !== "companion-work") {
        companionPick.lost = true;
        companionPick.error = wsT("js.lmenu.choice.err.role");
        leadFetch();
        leadDraw();
        return { error: companionPick.error };
      }
      lead.st = v;
      lead.gone = false;
      // The switch saved the target profile's binding as a direct choice.
      if (was) { companionAccept(v, ""); companionSaved(); }
      leadDraw();
      return null;
    },
    onError: function (id, status, msg, gen) {
      companionSwitchGens.delete(gen);
      if (gen !== composerGeneration) return;
      companionPick.switching = false;
      leadFetch();
    },
    onResize: harnessPopoverPlace
  });

  // Compact Companion Brain choice. Only a served State naming the
  // companion-work role saves through /companion-choice (an older daemon
  // lacks the role and keeps the ordinary session controls). Presets and
  // the saved readback come from /api/companion/agents.
  var companionPick = { pending: false, switching: false, lost: false, error: "", data: null, seq: 0, loading: false, want: false };
  function companionOn() {
    return typeof compact !== "undefined" && !!compact && !!(lead.st && lead.st.companion_role === "companion-work");
  }
  function companionWork() { var d = companionPick.data; return d && d.work && typeof d.work === "object" ? d.work : null; }
  function companionLoad() {
    if (!companionOn()) return;
    var seq = ++companionPick.seq, gen = composerGeneration;
    companionPick.loading = true;
    tkFetch("/api/companion/agents", undefined, function (status, v) {
      if (seq !== companionPick.seq || gen !== composerGeneration) return;
      companionPick.loading = false;
      if (status === 200 && v && v.resolved_agents && typeof v.resolved_agents === "object") companionPick.data = v.resolved_agents;
      harnessPopoverDraw();
      harnessPopoverPlace();
    });
  }
  // companionSaved reloads the saved readback and tells open Settings and
  // Guide views to read theirs again.
  function companionSaved() {
    companionLoad();
    try {
      if (typeof BroadcastChannel === "function") {
        var ch = new BroadcastChannel("ws-companion-choice");
        ch.postMessage({ saved: true });
        ch.close();
      }
    } catch (e) { /* no channel: views refresh when reopened */ }
  }
  // companionAccept shows an accepted save as the saved readback at once:
  // the binding the session now runs, under the submitted preset ("" for a
  // direct choice). The re-read replaces it; a failed re-read keeps it.
  function companionAccept(v, preset) {
    var d = companionPick.data && typeof companionPick.data === "object" ? companionPick.data : {};
    var work = { direct: !preset, configured: preset || "", harness: String(v.backend || ""), model: String(v.model || ""), effort: String(v.effort || ""), available: true };
    if (v.provider) work.provider = String(v.provider);
    companionPick.data = Object.assign({}, d, { work: work });
  }
  function companionBindingText(item) {
    return [permHarnessName(item.harness), item.model || wsT("js.lmenu.model.harness_default"), item.provider, item.effort].filter(Boolean).join(" · ");
  }
  function permHarnessName(h) { return h ? (typeof permHarness === "function" ? permHarness(String(h)) : String(h)) : ""; }
  function companionPresets() {
    var d = companionPick.data, opts = d && Array.isArray(d.options) ? d.options : [];
    return opts.filter(function (op) { return op && typeof op.value === "string" && op.value && !(op.harness && composerHarnessDisabled(op.harness)); }).map(function (op) {
      var name = op.kind === "auto" ? wsT("js.lmenu.choice.auto") : op.kind === "alias" && op.target ? op.value + " → " + op.target : op.value;
      return {
        value: op.value, label: name, sub: op.harness ? companionBindingText(op) : "",
        harness: String(op.harness || ""), provider: String(op.provider || ""), model: String(op.model || ""), effort: String(op.effort || ""),
        available: !!op.harness
      };
    });
  }
  function companionPresetCurrent() {
    var w = companionWork();
    if (!w || w.direct) return "";
    var cur = String(w.configured || "").toLowerCase() || "auto";
    return companionPresets().some(function (p) { return p.value === cur; }) ? cur : "auto";
  }
  function composerHarnessDisabled(name) {
    if (typeof wsDisabledHarness === "function" && wsDisabledHarness(name)) return true;
    if (typeof harnessSwitchDisabled === "function" && harnessSwitchDisabled(name)) return true;
    var list = typeof supChoices !== "undefined" && supChoices && Array.isArray(supChoices.disabled_harnesses) ? supChoices.disabled_harnesses : [];
    var key = String(name == null ? "" : name).trim().toLowerCase();
    if (key === "pi") key = "werk";
    return !!key && list.some(function (item) { return String(item == null ? "" : item).trim().toLowerCase() === key; });
  }
  // companionModelProvider names the provider of a picked model among the
  // entries the card lists for that provider (model IDs can repeat across a
  // portable harness's providers): the session's own provider on its
  // harness, a target's listed entries otherwise; a portable harness keeps
  // the listing's provider. The default model has none.
  function companionModelProvider(harness, model, provider) {
    if (!model || composerHarnessDisabled(harness)) return "";
    var m = composerBase.models(harness, provider).filter(function (en) { return String(en.id) === model; })[0];
    if (m && m.provider) return String(m.provider);
    var h = supHarness(harness);
    return m && provider && h && Array.isArray(h.model_providers) ? String(provider) : "";
  }
  // An entry without a provider runs on the portable harness's default
  // route, as leadModelEntries reads it.
  function companionEffProvider(harness, provider) {
    if (provider) return String(provider);
    var h = supHarness(harness);
    return h && Array.isArray(h.model_providers) ? "openrouter" : "";
  }
  // companionEffortLevels reads what the listing says about a model's
  // effort levels: a known list ([] = unsupported), or null when it carries
  // no level data (pending, missing, or a partial listing) and only the
  // server can validate a kept effort.
  function companionEffortLevels(harness, model, provider) {
    if (composerHarnessDisabled(harness)) return [];
    var h = supHarness(harness), ok = h && h.available !== false;
    var m = ok ? leadModelEntries(harness, provider, false).filter(function (en) { return String(en.id) === model; })[0] : null;
    if (m && m.thinking === false) return [];
    if (m && Array.isArray(m.efforts)) return m.efforts.map(String);
    return ok && Array.isArray(h.efforts) && h.efforts.length ? composerBase.efforts(harness, model, provider) : null;
  }
  // companionPost saves one Brain choice: a {preset} or an exact direct
  // {harness, model, provider?, effort?} whose empty model is the harness
  // default. Only an answer carrying the role is published as saved.
  function companionPost(body, done) {
    if (body && body.harness && composerHarnessDisabled(body.harness)) return;
    var gen = composerGeneration, id = rid;
    if (composerRequest || leadActions.has(id)) return;
    composerRequest = true;
    leadActions.add(id);
    leadEpoch++;
    companionPick.pending = true;
    companionPick.error = "";
    companionPick.lost = false;
    composerSync(lead.st);
    railPost("/agents/" + encodeURIComponent(id) + "/companion-choice", body, function (status, v, txt) {
      leadActions.delete(id);
      if (gen !== composerGeneration) return;
      leadEpoch++;
      composerRequest = false;
      companionPick.pending = false;
      var msg = "";
      if (!(status === 200 && v && v.id)) msg = status === 409 || status === 422 ? harnessSwitchErr(status, txt) : leadErr(status, txt);
      else if (v.companion_role !== "companion-work") { msg = wsT("js.lmenu.choice.err.role"); companionPick.lost = true; }
      if (msg) {
        companionPick.error = msg;
        if (done) done(msg, true);
        leadFetch();
      } else {
        lead.st = v;
        lead.gone = false;
        companionAccept(v, body.preset ? String(body.preset) : "");
        companionSaved();
        if (done) done("", true);
      }
      leadDraw();
    });
  }
  function companionGates() { var g = composerBase.gates(); return !g.inFlight && g.canControl && !g.isChild ? g : null; }
  // The status line: saving, then a saved choice the session does not run
  // yet (an import awaiting its launch) apart from the accepted live one.
  function companionStatus() {
    if (!companionOn()) return null;
    if (companionPick.pending || companionPick.switching) return { pending: true };
    if (companionPick.error) return { error: companionPick.error };
    var w = companionWork(), st = lead.st;
    if (!w || companionPick.loading || !st || !w.available) return {};
    var wp = companionEffProvider(w.harness, w.provider), sp = companionEffProvider(st.backend, st.provider);
    var same = String(w.harness || "") === String(st.backend || "") && String(w.model || "") === String(st.model || "") &&
      String(w.effort || "") === String(st.effort || "") && (!wp || !sp || wp === sp);
    return same ? {} : { note: wsT("js.lmenu.choice.pending", companionBindingText(w)) };
  }
  // The reload belongs to this card. A later open has a different card even
  // if the trigger and the session are unchanged.
  function composerModelReload(title, el) {
    var button = title.appendChild(rpBtn("lmenu-model-reload"));
    button.setAttribute("data-hs-refresh", "1");
    button.appendChild(luIcon("refresh-cw"));
    var error = el.appendChild(mk("p", "lmenu-hs-err"));
    error.setAttribute("data-hs-refresh-error", "1");
    error.setAttribute("role", "alert");
    function state(busy, failed) {
      button.disabled = busy;
      button.setAttribute("aria-busy", String(busy));
      button.setAttribute("aria-label", wsT(busy ? "js.lmenu.models.reload.loading" : "js.lmenu.models.reload"));
      button.title = wsT(busy ? "js.lmenu.models.reload.loading" : "js.lmenu.models.reload.tip");
      error.hidden = !failed;
      error.textContent = failed ? wsT("js.lmenu.models.reload.error") : "";
    }
    state(false, false);
    button.addEventListener("click", function () {
      var session = composerGeneration;
      function open() {
        var p = harnessPopover;
        return session === composerGeneration && p && !p.el.hidden && p.card.el === el;
      }
      if (button.disabled || !open()) return;
      var reload = beginLeadChoices(function () { if (open()) state(false, false); });
      function live() {
        if (open() && reload.current()) return true;
        reload.release();
        return false;
      }
      function finish(ok) {
        if (!live()) return;
        reload.release();
        state(false, !ok);
        if (ok) harnessPopoverDraw();
        harnessPopoverPlace();
      }
      state(true, false);
      // Allow the daemon's one-minute refresh deadline plus response time.
      railPost("/support/choices/refresh", {}, function (status, v) {
        if (!live()) return;
        if (status !== 200 || !v || v.ok !== true) { finish(false); return; }
        leadChoices(finish, null, live, null, reload);
      }, 65000);
    });
  }
  var composerAdapter = Object.assign({}, composerBase, {
    mountModelReload: composerModelReload,
    presets: function () { return companionOn() ? companionPresets() : null; },
    presetCurrent: function () { return companionOn() ? companionPresetCurrent() : ""; },
    isDirect: function () { var w = companionOn() ? companionWork() : null; return !w || !!w.direct; },
    status: companionStatus,
    effortUnknown: function (harness, model, provider) { return companionOn() && companionEffortLevels(harness, model, provider) === null; },
    choosePreset: function (value, done) {
      var g = companionGates(), sel = composerBase.selection();
      if (!companionOn() || !value || !g) return;
      var p = companionPresets().filter(function (x) { return x.value === value; })[0];
      if (!p || (p.harness && (composerHarnessDisabled(p.harness) || (p.harness !== sel.harness && g.turnBusy)))) return;
      if (!p.harness && composerHarnessDisabled(sel.harness)) return;
      companionPost({ preset: value }, done);
    },
    apply: function (body, choice) {
      if (!companionOn()) { composerBase.apply(body); return; }
      if (!companionGates()) return;
      var sel = composerBase.selection(), harness = sel.harness;
      if (composerHarnessDisabled(harness)) return;
      var picked = Object.prototype.hasOwnProperty.call(body, "model");
      var model = picked ? String(body.model || "") : sel.model;
      var provider = picked ? (choice && choice.provider) || companionModelProvider(harness, model, sel.provider) : sel.provider;
      var effort = Object.prototype.hasOwnProperty.call(body, "effort") ? String(body.effort || "") : sel.effort;
      // A kept effort under unknown level data goes to the server to validate.
      var levels = companionEffortLevels(harness, model, provider);
      if (effort && levels && levels.indexOf(effort) < 0) effort = "";
      var out = { harness: harness, model: model };
      if (provider) out.provider = provider;
      if (effort) out.effort = effort;
      companionPost(out);
    },
    commit: function (target, model, effort, done, extra) {
      // The target profile's fallback stays the ordinary switch; a picked
      // model (the harness default included) is an exact direct choice.
      if (!companionOn() || !(extra && extra.explicitModel)) { composerBase.commit(target, model, effort, done, extra); return; }
      var g = companionGates();
      if (!g || g.turnBusy || composerHarnessDisabled(target) || !composerBase.targets().some(function (h) { return h.harness === target && h.available; })) return;
      var out = { harness: target, model: String(model || "") }, provider = extra.provider || companionModelProvider(target, out.model, "");
      if (provider) out.provider = provider;
      if (effort) out.effort = effort;
      companionPost(out, done);
    },
    load: function (refresh) { composerBase.load(refresh); companionLoad(); }
  });
  // The parent Messenger asks for the picker (Settings and the Guide link
  // here): it opens once the session state has loaded, never toggling closed.
  function companionOpenPicker() {
    if (!companionPick || !companionPick.want || !composerTrigger) return;
    if (!lead.st) { if (!lead.gone) leadFetch(); return; }
    companionPick.want = false;
    if (composerTrigger.disabled || composerTrigger.hidden) return;
    if (harnessPopover && !harnessPopover.el.hidden && harnessPopover.trigger === composerTrigger) return;
    harnessPopoverOpen(composerTrigger, composerAdapter);
  }
  // Asked by the parent Messenger through the compact frame's message
  // listener (dashboard-composer-status.js); compact frames only.
  function companionRequestPicker() {
    if (typeof compact === "undefined" || !compact) return;
    companionPick.want = true;
    companionOpenPicker();
  }
  function composerSync(st) {
    if (!composerTrigger) return;
    var gone = (st && (leadGone(st) || !st.lead)) || (!st && lead.gone);
    lmenuHide(composerTrigger, gone);
    var child = root.hasAttribute("data-child") || !!(st && st.is_child);
    var can = !child && (st ? st.can_control : root.hasAttribute("data-can-edit-settings"));
    var disabled = !can || composerRequest || (st && leadActions.has(st.id));
    if (composerTrigger.disabled !== !!disabled) composerTrigger.disabled = !!disabled;
    var title = wsT(child ? "js.lead.controls.child" : !can ? "js.lead.controls.host" : "js.lmenu.hero.model");
    if (composerTrigger.title !== title) composerTrigger.title = title;
    if (st) {
      var label = (st.model || wsT("js.sup.default")) + " · " + (st.effort || wsT("js.sup.default"));
      var value = composerTrigger.querySelector(".harness-value");
      if (value && value.textContent !== label) value.textContent = label;
      var emblem = composerTrigger.querySelector(".hud-emblem");
      if (emblem && emblem.getAttribute("data-h") !== st.backend) {
        if (typeof wsRestoreDisabledHarnessBadge === "function") wsRestoreDisabledHarnessBadge(emblem);
        emblem.setAttribute("data-h", st.backend || "");
      }
      // The footer is never re-rendered, so its badge comes from the head
      // region's carrier, which re-renders when the Global badge map changes.
      // A manual override leaves the bundle slot (the server clears
      // tier_bundle): drop the badge while it is in flight; a failure or
      // rollback keeps the slug and the carrier, so the badge comes back.
      var bb = window.WsBundleBadge, src = $("head-hb");
      var bundle = composerRequest || harnessSwitchingIds.has(st.id) ? "" : String(st.tier_bundle || "");
      var tier = bundle ? String(st.tier_bundle_tier || "") : "";
      var backend = String(st.backend || "");
      var cur = bb && bundle && src ? bb.carried(src) : null;
      var srcBackend = src ? src.getAttribute("data-h") : null;
      var matched = !!(cur && cur.slug === bundle && String(cur.tier || "") === tier && (srcBackend === null || srcBackend === backend));
      if (emblem && bb) bb.sync(emblem, bundle, matched ? cur : null, bundle ? wsT("js.hb.bundle.title", bundle, backend) : "", tier);
      if (emblem && typeof wsApplyDisabledHarnessBadges === "function") wsApplyDisabledHarnessBadges(emblem);
    }
    if (gone || !can) harnessPopoverClose(false);
    else harnessPopoverDraw();
    companionOpenPicker();
  }
  if (composerTrigger) composerTrigger.addEventListener("click", function () {
    if (!composerTrigger.disabled) harnessPopoverOpen(composerTrigger, composerAdapter);
  });
  // permAccountChanged invalidates the shared catalog before this listener.
  // Refresh an open composer in place, preserving its search and staged target.
  if (composerTrigger) document.addEventListener("ws-account-changed", function () {
    var p = harnessPopover;
    if (!p || p.el.hidden || p.trigger !== composerTrigger) return;
    var card = p.card;
    composerBase.load(function () {
      if (p.card !== card) return;
      card.draw();
      harnessPopoverPlace();
    });
  });
  if (typeof onSessionReset === "function") onSessionReset(function () {
    compactAgentStateKey = "";
    compactLeadWorking = false;
    compactProcessSeen = false;
    compactProcessRunning = null;
    compactLeadStale = false;
    composerGeneration++;
    composerRequest = false;
    companionPick.pending = companionPick.switching = companionPick.lost = companionPick.loading = companionPick.want = false;
    companionPick.error = "";
    companionPick.data = null;
    companionPick.seq++;
    leadEpoch++;
    harnessPopoverClose(false);
    var mmwbox = $("mmwbox");
    if (mmwbox) { mmwbox.textContent = ""; mmwbox.hidden = true; }
    mmwState.sig = "";
    var apbox = $("apbox");
    if (apbox) { apbox.textContent = ""; apbox.hidden = true; }
    if (typeof convo !== "undefined" && convo) convo.classList.remove("ap-on");
    var qcbox = $("qcbox");
    if (qcbox) { qcbox.textContent = ""; qcbox.hidden = true; }
    quotaState.busy = false;
    quotaState.sig = "";
    authPostGen++;
    authPostSnap = null;
    if (authRefresh) authRefresh.reset();
    wmPostGen++;
    if (wmBanner) wmBanner.reset();
    if (handedEl) { handedEl.remove(); handedEl = null; }
    if (typeof lead !== "undefined") {
      lead.st = lead.need = null;
      lead.busy = lead.again = lead.gone = false;
      lead.key = "";
      lead.cards = {};
      lead.answered = {};
      lead.approvalChanged = false;
    }
  });
  if (typeof onSessionBoot === "function") onSessionBoot(workflowModeBannerSyncHead);
  workflowModeBannerSyncHead();

