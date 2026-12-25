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
    apBody(body, a);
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
    var b = el.appendChild(mk("div", "apb"));
    apBody(b, a);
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
  // apBody shows approval a's description and input preview in box. The
  // daemon's directory grant card gets localized copy and its complete
  // directory list instead; every other approval keeps the daemon's
  // description and the capped preview.
  function apBody(box, a) {
    var g = ownerGrantAsk(a);
    if (g) {
      box.appendChild(mk("div", "apdesc", wsT("js.ap.grant.ask", grantPathText(g.child))));
      box.appendChild(grantPaths(g.dirs));
      box.appendChild(mk("div", "apdesc", wsT("js.ap.grant.reach")));
      box.appendChild(mk("div", "apdesc", wsT("js.ap.grant.lasts")));
      return;
    }
    if (a.description) box.appendChild(mk("div", "apdesc", String(a.description)));
    var text = WsRail.approvalText(a.input);
    if (text) box.appendChild(mk("pre", "apin", text));
  }
  // ownerGrantAsk reads a when it is the daemon's own directory grant card
  // (tool ws/agent.grant, id grant-<hex>, no child fold, input {child,
  // directories}): {child, dirs}; null for any other approval, so a harness
  // tool call can never show as a grant.
  function ownerGrantAsk(a) {
    var x = a && a.input;
    if (!a || a.tool !== "ws/agent.grant" || !/^grant-[0-9a-f]+$/.test(String(a.id)) || a.agent_id || a.nonce ||
        !x || typeof x !== "object" || Array.isArray(x) || typeof x.child !== "string" || !x.child ||
        !Array.isArray(x.directories) || !x.directories.length) return null;
    if (!x.directories.every(function (d) { return typeof d === "string" && d; })) return null;
    return { child: x.child, dirs: x.directories };
  }
  // grantPathText is a path or address as plain text with every control,
  // line-break and bidi-format character spelled \uXXXX, so one entry can
  // neither pose as several nor reorder what is shown around it.
  function grantPathText(s) {
    return String(s).replace(/[\u{0}-\u{1f}\u{7f}-\u{9f}\u{61c}\u{200e}\u{200f}\u{2028}-\u{202e}\u{2066}-\u{2069}]/gu, function (c) {
      return "\\u" + ("000" + c.charCodeAt(0).toString(16)).slice(-4);
    });
  }
  // grantPaths lists every path in full (no preview cap), one per line.
  function grantPaths(paths) {
    var ul = mk("ul", "grant-paths");
    paths.forEach(function (p) { ul.appendChild(mk("li")).appendChild(mk("code", null, grantPathText(p))); });
    return ul;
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
