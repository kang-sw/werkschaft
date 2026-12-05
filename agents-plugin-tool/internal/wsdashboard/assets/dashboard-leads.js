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
    if (status === "closed" || status === "handed_off") { running = false; process = false; }
    var payload = {
      wsCompanionCompact: "agent-state", rid: String(rid || ""), status: status,
      process: process, running: running,
      canControl: st ? !!st.can_control : !!(root && root.hasAttribute("data-can-edit-settings")),
      safeStop: st ? !!st.safe_stop : false
    };
    var key = JSON.stringify(payload);
    if (key === compactAgentStateKey) return;
    compactAgentStateKey = key;
    window.parent.postMessage(payload, location.origin);
  }
  // leadGone reports a state with no process to control: closed for good,
  // or handed to a terminal.
  function leadGone(st) { return !st || st.status === "closed" || st.status === "handed_off"; }
  function leadCan() { var st = lead.st; return !!(st && st.can_control && !leadGone(st)); }
  // leadFetch reads the viewed session's state and draws it; a read asked
  // for while one is in flight runs once after it.
  function leadFetch() {
    if ((!hostedPage && !handedPage) || !window.fetch) return;
    if (lead.busy) { lead.again = true; return; }
    lead.busy = true;
    var live = typeof sessionCurrent === "function" ? sessionCurrent() : null;
    tkFetch("/agents/" + encodeURIComponent(rid), undefined, function (status, v) {
      lead.busy = false;
      if (live && !live()) {
        lead.again = false;
        return;
      }
      // A daemon that no longer runs the session answers 404: the page then
      // shows it as any session it only watches.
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
    function sync() { [allow, deny, back, send, msg].forEach(function (x) { x.disabled = C.busy; }); }
    function denying(on) {
      var pin = pinned();
      dn.hidden = !on;
      act.hidden = on;
      deny.setAttribute("aria-expanded", String(on));
      (on ? msg : deny).focus();
      if (pin) (typeof queuePinConvo === "function" ? queuePinConvo() : pinConvo());
    }
    function answer(behavior) {
      if (C.busy) return;
      notifAsk();
      var body = { behavior: behavior }, why = msg.value.trim();
      if (behavior === "deny" && why) body.message = why;
      C.busy = true;
      err.hidden = true;
      sync();
      railPost("/agents/" + encodeURIComponent(rid) + "/approvals/" + encodeURIComponent(String(a.id)), body, function (st, v, s) {
        C.busy = false;
        sync();
        if (st === 200 && v.id) { apAnswered(a, behavior, body.message, el); lead.st = v; leadDraw(); return; }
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
    composerSync(st);
    if (rp.P && rp.kind === "sess") {
      if (leadCan()) rp.P.draw();
      else railPopClose(false);
    }
    handedDraw(st);
    harnessDraw(st);
    quotaDraw(st);
    if (!box) return;
    var open = !leadGone(st), pin = pinned(), keep = {}, changed = apMountAnswered() || !!lead.approvalChanged;
    lead.approvalChanged = false;
    var list = open && Array.isArray(st.approvals) ? st.approvals.filter(function (a) { return a && a.id; }) : [];
    var need = open && !list.length && st.action_needed ? String(st.action_needed) : "";
    list.forEach(function (a) { keep[a.id] = true; });
    Object.keys(lead.cards).forEach(function (id) {
      if (keep[id]) return;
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
    railPost(url, {}, function (st, v, s) {
      quotaState.busy = false;
      if (st === 200 && v && v.id) {
        lead.st = v;
        leadDraw();
        quotaToast(wsT(kind === "cancel" ? "js.quota.cancelled_toast" : "js.quota.scheduled_toast"), "info");
        return;
      }
      if (st === 409) leadFetch();
      quotaToast(leadErr(st, s), "warn");
      leadDraw();
    });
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
    }
    if (name === "head" || name === "convlive") refresh = leadStateChanged();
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

  // --- composer footer 2-control strip (Model + Effort only, decision (38)) --
  var composerPills = $("composer-pills"), composerPop = { slot: "", portal: null, busy: false };
  function composerHarness() {
    if (lead.st && lead.st.backend) return String(lead.st.backend);
    var h = region("head"), el = h && h.querySelector(".tph-id[data-h]");
    return el ? el.getAttribute("data-h") || "" : "";
  }
  function composerHarnessLabel(k) {
    if (k === "claude") return "Claude";
    if (k === "codex") return "Codex";
    if (k === "agy") return "AGY";
    return k || "";
  }
  function composerCurrent(slot) {
    if (lead.st) return String(slot === "model" ? (lead.st.model || "") : (lead.st.effort || ""));
    var btn = composerPills && composerPills.querySelector('[data-pop="' + slot + '"]');
    if (!btn) return "";
    var v = btn.getAttribute("data-val");
    if (v !== null) return v;
    var pv = btn.querySelector(".pv"), txt = pv ? pv.textContent.trim() : "";
    return txt === wsT("js.sup.default") ? "" : txt;
  }
  function composerEnsurePortal() {
    if (composerPop.portal) return composerPop.portal;
    var el = mk("div", "fpop");
    el.id = "fpop-portal";
    el.setAttribute("role", "listbox");
    el.hidden = true;
    doc.body.appendChild(el);
    composerPop.portal = el;
    return el;
  }
  function composerPlacePop() {
    var pop = composerPop.portal;
    if (!pop || pop.hidden || !composerPop.slot || !composerPills) return;
    var btn = composerPills.querySelector('[data-pop="' + composerPop.slot + '"]');
    if (!btn) return;
    var r = btn.getBoundingClientRect(), pw = pop.offsetWidth, ph = pop.offsetHeight;
    var left = Math.max(8, Math.min(r.left, window.innerWidth - pw - 8));
    var top = r.top - ph - 6;
    if (top < 8) top = Math.min(window.innerHeight - ph - 8, r.bottom + 6);
    pop.style.left = left + "px";
    pop.style.top = Math.max(8, top) + "px";
  }
  function composerClosePop(restoreFocus) {
    var was = composerPop.slot;
    composerPop.slot = "";
    if (composerPills) q("[data-pop]", composerPills).forEach(function (b) { b.setAttribute("aria-expanded", "false"); });
    if (composerPop.portal) { composerPop.portal.hidden = true; composerPop.portal.removeAttribute("data-sig"); composerPop.portal.textContent = ""; }
    if (restoreFocus && was && composerPills) {
      var btn = composerPills.querySelector('[data-pop="' + was + '"]');
      if (btn && !btn.disabled) btn.focus();
    }
  }
  function composerDrawPop() {
    var slot = composerPop.slot;
    if (!slot || !composerPills) return;
    var pop = composerEnsurePortal(), harness = composerHarness(), cur = composerCurrent(slot);
    var provider = lead.st && lead.st.provider;
    var list = slot === "model" ? leadModels(harness, provider) : leadEfforts(harness, composerCurrent("model"), provider);
    var labels = slot === "model" ? leadModelLabels(harness, provider, false) : {};
    var all = list.slice();
    if (cur && all.indexOf(cur) < 0) all.push(cur);
    var sig = JSON.stringify([slot, harness, cur, all, labels]);
    if (!pop.hidden && pop.getAttribute("data-sig") === sig) {
      composerPlacePop();
      return;
    }
    pop.setAttribute("data-sig", sig);
    pop.textContent = "";
    var hdText = (composerHarnessLabel(harness) ? composerHarnessLabel(harness) + " " : "") + wsT(slot === "model" ? "js.sup.model" : "js.sup.effort");
    pop.appendChild(mk("div", "fpop-hd", hdText));
    var opts = (slot === "model" && harness === "werk" ? [] : [{ val: "", label: wsT("js.sup.default") }]).concat(all.map(function (v) { return { val: v, label: labels[v] || v }; }));
    opts.forEach(function (o) {
      var opt = mk("button", "fpop-opt");
      opt.type = "button";
      opt.setAttribute("role", "option");
      opt.setAttribute("data-slot", slot);
      opt.setAttribute("data-val", o.val);
      opt.setAttribute("aria-selected", String(o.val === cur));
      opt.appendChild(mk("span", null, o.label));
      pop.appendChild(opt);
    });
    pop.hidden = false;
    composerPlacePop();
  }
  function composerPick(slot, val) {
    if (composerPop.busy) return;
    var body = {};
    body[slot] = val;
    composerPop.busy = true;
    composerClosePop(true);
    composerSync(lead.st);
    railPost("/agents/" + encodeURIComponent(rid) + "/settings", body, function (st, v, s) {
      composerPop.busy = false;
      if (st === 200 && v.id) { lead.st = v; lead.gone = false; leadDraw(); return; }
      toast(leadErr(st, s));
      leadDraw();
      leadFetch();
    });
  }
  function composerSync(st) {
    if (!composerPills) return;
    if ((st && leadGone(st)) || (!st && lead.gone)) {
      composerPills.hidden = true;
      composerClosePop(false);
      return;
    }
    composerPills.hidden = false;
    var isChild = !!(root.hasAttribute("data-child") || (st && st.is_child));
    var canEdit = !isChild && !composerPop.busy && (st ? !!st.can_control : root.hasAttribute("data-can-edit-settings"));
    [["model", "js.lead.controls.model"], ["effort", "js.lead.controls.effort"]].forEach(function (pair) {
      var slot = pair[0], tipKey = pair[1], btn = composerPills.querySelector('[data-pop="' + slot + '"]');
      if (!btn) return;
      if (st) {
        var raw = String(slot === "model" ? (st.model || "") : (st.effort || ""));
        btn.setAttribute("data-val", raw);
        var pv = btn.querySelector(".pv");
        if (pv) pv.textContent = raw || wsT("js.sup.default");
      }
      btn.disabled = !canEdit;
      btn.title = isChild ? wsT("js.lead.controls.child") : (!canEdit && !(st ? false : composerPop.busy) ? wsT("js.lead.controls.host") : wsT(tipKey));
      if (!canEdit && composerPop.busy && !isChild && (st ? !!st.can_control : root.hasAttribute("data-can-edit-settings"))) btn.title = wsT(tipKey);
      var tail = btn.lastElementChild, wantLock = isChild;
      if (tail && tail.classList.contains("lock") !== wantLock) {
        var nextTail = luIcon(wantLock ? "lock" : "chevron-down");
        nextTail.setAttribute("class", "i li " + (wantLock ? "lock" : "chev"));
        btn.replaceChild(nextTail, tail);
      }
    });
    if (composerPop.slot) {
      if (!canEdit) composerClosePop(false);
      else composerDrawPop();
    }
  }
  if (composerPills) {
    composerPills.addEventListener("click", function (e) {
      var btn = e.target && e.target.closest && e.target.closest("[data-pop]");
      if (!btn || btn.disabled) return;
      var slot = btn.getAttribute("data-pop");
      if (composerPop.slot === slot) { composerClosePop(true); return; }
      composerClosePop(false);
      composerPop.slot = slot;
      btn.setAttribute("aria-expanded", "true");
      composerDrawPop();
      leadChoices(composerDrawPop, composerDrawPop, function () { return composerPop.slot === slot; });
    });
    doc.addEventListener("click", function (e) {
      if (!composerPop.slot) return;
      var t = e.target;
      if (t && t.closest) {
        var opt = t.closest("#fpop-portal .fpop-opt");
        if (opt) { composerPick(opt.getAttribute("data-slot"), opt.getAttribute("data-val")); return; }
        if (t.closest("#fpop-portal") || t.closest("#composer-pills")) return;
      }
      composerClosePop(false);
    });
    doc.addEventListener("keydown", function (e) {
      if (!composerPop.slot) return;
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); composerClosePop(true); return; }
      if ((e.key === "ArrowDown" || e.key === "ArrowUp") && composerPop.portal) {
        var opts = q(".fpop-opt", composerPop.portal);
        if (!opts.length) return;
        e.preventDefault();
        var idx = opts.indexOf(doc.activeElement);
        var next = e.key === "ArrowDown" ? (idx + 1) % opts.length : (idx <= 0 ? opts.length - 1 : idx - 1);
        opts[next].focus();
      }
    });
    window.addEventListener("resize", composerPlacePop);
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    compactAgentStateKey = "";
    compactLeadWorking = false;
    compactProcessSeen = false;
    compactProcessRunning = null;
    compactLeadStale = false;
    composerPop.busy = false;
    composerClosePop(false);
    var apbox = $("apbox");
    if (apbox) { apbox.textContent = ""; apbox.hidden = true; }
    if (typeof convo !== "undefined" && convo) convo.classList.remove("ap-on");
    var qcbox = $("qcbox");
    if (qcbox) { qcbox.textContent = ""; qcbox.hidden = true; }
    quotaState.busy = false;
    quotaState.sig = "";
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

