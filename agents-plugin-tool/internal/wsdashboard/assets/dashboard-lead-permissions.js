  // --- daemon-hosted lead sessions ----------------------------------------------
  // A lead session the daemon spawned and feeds (the lead routes under
  // /agents) starts from the rail: the "+ session" at the end of a worktree
  // row or a plain-folder bar opens the spawn popover, a rail popover like
  // the two above. On such a session's page (the server marks it
  // data-hosted) the page reads the session's state from GET
  // /agents/<reply-id> on load, after a head update, and after a
  // conversation update that changed the permission line (the daemon
  // restamps that line on every approval change); no timer polls. From the
  // state it draws the approval cards, in a box under the conversation and
  // outside the regions so a card's typed deny message survives an update,
  // with session controls available in the rail row menu. The controls
  // show only when the state says this
  // viewer holds them (can_control: a browser on the daemon's machine); the
  // routes refuse anyone else whatever the page shows. A session handed to
  // a terminal (status handed_off) has no process here: it shows no
  // controls, only a notice with the command that resumes it there. The
  // server marks the page of such a session nothing runs now data-handed;
  // that page reads the state too, on load and after a head update.
  var hostedPage = mode !== "index" && root.hasAttribute("data-hosted");
  var handedPage = mode !== "index" && root.hasAttribute("data-handed");
  var LEAD_MODES = ["auto", "default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"];
  var LEAD_MODE_NOTE = {
    auto: "js.lead.mode.auto", "default": "js.lead.mode.default", acceptEdits: "js.lead.mode.acceptedits",
    plan: "js.lead.mode.plan", dontAsk: "js.lead.mode.dontask", bypassPermissions: "js.lead.mode.bypass"
  };
  // The effort levels when the daemon's choices name none.
  var LEAD_EFFORTS = { claude: ["low", "medium", "high", "xhigh", "max"] };
  // lead is the viewed hosted session: its last read state, the read in
  // flight, the permission line the state was last read for, and the
  // approval cards by request id.
  var lead = { st: null, busy: false, again: false, gone: false, key: "", cards: {}, answered: {}, need: null };
  // toolLabel is a tool's name as the server's rows show it: an MCP tool
  // without its server prefix.
  function toolLabel(name) {
    var m = /^mcp__.*?__(.+)$/.exec(name);
    return m ? m[1] : name;
  }
  function leadErr(status, text) { return text || (status ? "HTTP " + status : wsT("js.post.unreachable")); }
  // Keep pending and recently closed IDs across keyed replacements. Bound
  // suppression in long-lived shells and forget a successful reopen.
  var subagentClosing = Object.create(null), recentRailClosed = new Map();
  var preCloseRows = new WeakSet();
  function clearRailClosed(id) {
    recentRailClosed.delete(id);
    if (subagentClosing[id] === "closed") delete subagentClosing[id];
  }
  // A changed region can reuse the target row when a different session
  // changes. Neither that row nor a local redraw proves a reopen.
  function reconcileRailClosed(rows, coldHash) {
    if (!recentRailClosed.size) return;
    var reopened = new Set();
    rows.forEach(function (row) {
      var id = row.getAttribute("data-rid");
      if (!recentRailClosed.has(id) || (coldHash && recentRailClosed.get(id) === coldHash) || preCloseRows.has(row)) return;
      var section = WsRail.rowSection(row);
      if (section === "active" || section === "arch") {
        clearRailClosed(id);
        reopened.add(id);
      }
    });
    if (!reopened.size) return;
    document.querySelectorAll("[data-subagent-closed], [data-child-close]").forEach(function (el) {
      if (!reopened.has(el.getAttribute("data-reply-id"))) return;
      el.removeAttribute("data-subagent-closed");
      if (el.hasAttribute("data-child-close")) markChildCloseButton(el, true);
    });
    document.dispatchEvent(new CustomEvent("ws:subagent-reopened"));
  }
  if (typeof document !== "undefined") document.addEventListener("ws:rail-close-rows", function (e) {
    reconcileRailClosed(e.detail.rows, e.detail.coldHash);
  });
  function markChildCloseButton(el, reopened) {
    var label = wsT(reopened ? "js.subagent.close" : "js.subagent.closed");
    el.disabled = !reopened;
    el.title = label;
    el.setAttribute("aria-label", label);
    var lbl = el.querySelector && el.querySelector(".tph-close-lbl");
    if (lbl) lbl.textContent = label;
    else el.textContent = label;
  }
  function markRailClosed(ids) {
    var closed = new Set(ids);
    var rail = framed ? shParentDoc().getElementById("r-rail") : region("rail");
    var hash = rail && rail.getAttribute("data-h");
    if (rail) rail.querySelectorAll(".rs[data-rid]").forEach(function (row) {
      if (closed.has(row.getAttribute("data-rid"))) preCloseRows.add(row);
    });
    document.querySelectorAll("[data-reply-id]").forEach(function (el) {
      if (!closed.has(el.getAttribute("data-reply-id"))) return;
      el.setAttribute("data-subagent-closed", "1");
      if (el.hasAttribute("data-child-close")) markChildCloseButton(el);
    });
    closed.forEach(function (id) {
      if (recentRailClosed.size >= 1024) clearRailClosed(recentRailClosed.keys().next().value);
      recentRailClosed.set(id, hash);
      subagentClosing[id] = "closed";
      document.dispatchEvent(new CustomEvent("ws:subagent-closed", { detail: { replyId: id } }));
    });
  }
  function railCloseRow(id) {
    var r = region("rail");
    return r && WsRail.refind(r, { cls: "rs", attr: "data-rid", val: id });
  }
  function railCloseRefind(id, opener) {
    var key = CSS.escape(id);
    var named = opener?.id && document.getElementById(opener.id);
    if (named) return named;
    if (opener?.matches('[data-ov-action="delete"]')) {
      var pop = document.querySelector(".d-ov-agent-pop");
      if (pop?.querySelector('[data-ov-action="open"]')?.getAttribute("href") === "/s/" + encodeURIComponent(id)) {
        return pop.querySelector('[data-ov-action="delete"]');
      }
    }
    var child = ["[data-child-close]", ".aclose", ".hud-close"].find(function (sel) { return opener?.matches(sel); });
    if (child) return document.querySelector(child + '[data-reply-id="' + key + '"]') || document.getElementById("sbadge");
    var trash = opener?.matches(".d-rarchive-trash");
    var row = trash ? document.querySelector('.rfpop:not([hidden]) .rs[data-rid="' + key + '"]') : railCloseRow(id);
    if (!row) return trash && rp.kind === "fold" ? railPopBtn() : railBtn;
    var sel = trash ? ".d-rarchive-trash" : opener?.matches(".rc-rail-more") ? ".rc-rail-more" : ".rl";
    var button = row.querySelector(sel) || row.querySelector(".rl");
    if (button?.closest(".d-rhover")) {
      // The pointer has left the row for the dialog. Reveal its controls
      // until :focus-within can take over from the temporary focus mark.
      root.removeAttribute("data-rail-ptr");
      row.classList.add("d-rfocus");
      try { button.focus({ preventScroll: true }); }
      finally { row.classList.remove("d-rfocus"); }
    }
    return button;
  }
  function refreshRailCloseView() {
    leadEpoch++;
    leadFetch();
    connect();
  }
  // The shell owns the rail stream and the active frame owns the session.
  // Ask each to reconcile its own current state, including on unknown outcome.
  if (typeof document !== "undefined") document.addEventListener("ws:rail-close-refresh", refreshRailCloseView);
  function refreshRailClose() {
    refreshRailCloseView();
    var other = framed ? shParentDoc() : shell && shOn && shOn.el.contentDocument;
    if (other && other !== document) other.dispatchEvent(new CustomEvent("ws:rail-close-refresh"));
  }
  function railCloseToast(lines, ok) {
    window.WsToast.show(lines.join("\n"), { kind: ok ? "info" : "warn" });
  }
  async function requestRailClose(id, opener, eligible) {
    if (!id || !root.hasAttribute("data-can-control") || subagentClosing[id] || leadActions.has(id)) return;
    if (!window.WsRailClose) { railCloseToast([wsT("js.rail.close.unavailable")], false); return; }
    var current = sessionCurrent();
    subagentClosing[id] = true;
    leadActions.add(id);
    try {
      await window.WsRailClose.request(id, opener, {
        guard: function (target) {
          if (target === id && current() && root.hasAttribute("data-can-control") &&
              subagentClosing[id] === true && !lifeBusy[id] && archBusy !== id && stopBusy !== id &&
              (rid !== id || !lead.st || (!leadGone(lead.st) && lead.st.can_control)) &&
              (!eligible || eligible(id))) return true;
          railCloseToast([wsT("js.rail.close.unavailable")], false);
          return false;
        },
        markClosed: markRailClosed,
        refresh: refreshRailClose,
        refind: function (target) { return railCloseRefind(target, opener); },
        t: wsT, toast: railCloseToast
      });
    } finally {
      if (subagentClosing[id] === true) delete subagentClosing[id];
      leadActions.delete(id);
      if (rid === id && lead.st) composerSync(lead.st);
      if (rp.P && rp.kind === "sess" && rp.P.rid === id) rp.P.draw();
      if (rp.P && rp.kind === "row" && rp.ws === id && rp.P.sess) rp.P.sess.fetch();
    }
  }
  // Preserve the overview and HUD callback. Labels and state for confirmation
  // come from the preview, even when a child looks idle in the current DOM.
  function subagentClose(replyId, label, state, trigger) {
    return requestRailClose(replyId, trigger);
  }
  if (typeof document !== "undefined") document.addEventListener("click", function (e) {
    var b = e.target && e.target.closest && e.target.closest("[data-child-close]");
    if (!b) return;
    subagentClose(b.getAttribute("data-reply-id"), b.getAttribute("data-label"), b.getAttribute("data-state"), b);
  });
  // leadChoices reads the harness choices the support chat's popover uses,
  // then runs done. It reads them on every open, as that popover does: the
  // daemon's lists change while the page lives (a CLI update adds models). A
  // list already held answers at once, and refresh runs when the newer one
  // arrives.
  // A list read here is stamped with the connection and account epochs it was
  // read in; only a list of the current epochs can offer common permission
  // levels. The request generation also rejects an older retry after a newer
  // read has started. A manual reload reserves its generation before POST
  // and waits for a complete GET. Partial lists can erase staged efforts.
  // The rail observes fresh responses only, never the initially held list.
  function wsChoiceFresh(accountGen, policyGen) {
    return accountGen === (typeof supChoicesGen === "number" ? supChoicesGen : 0) &&
      (policyGen === undefined || typeof wsHarnessPolicyGen !== "function" || policyGen === wsHarnessPolicyGen());
  }
  function leadChoices(done, refresh, active, observe, reload) {
    var held = !reload && !!supChoices && !supChoices.error && !supChoices.wsStale;
    // The daemon bounds one catalog listing at 15 seconds. Leave time for
    // the final publication, and keep polling light on a slow provider.
    var deadline = Date.now() + 18000, delay = 250;
    if (held) done();
    if (active && !active()) return;
    var request = reload || beginLeadChoices();
    function loadChoices() {
      if (!request.current() || (active && !active())) return;
      var epoch = permEpoch, accountGen = typeof supChoicesGen === "number" ? supChoicesGen : 0;
      var policyGen = typeof wsHarnessPolicyGen === "function" ? wsHarnessPolicyGen() : undefined;
      tkFetch("/support/choices", undefined, function (status, v) {
        if (!request.current() || (reload && active && !active())) return;
        // Another picker can adopt a newer policy without an account event.
        // Discard the stale reply but release this card's reload button.
        if (!wsChoiceFresh(accountGen, policyGen)) {
          if (reload) done(false);
          return;
        }
        var ok = status === 200 && v && Array.isArray(v.harnesses) && !v.error;
        var pending = ok && v.pickers_pending;
        if (ok) wsAdoptChoicesDisabled(v, policyGen);
        if (ok && !(reload && pending)) { v.wsEpoch = epoch; supChoices = v; }
        else if (!ok && supChoices) supChoices.wsEpoch = -1;
        if (observe && epoch === permEpoch && (!active || active())) {
          observe(ok ? v.harnesses : undefined);
        }
        var retry = pending && (reload || refresh) && Date.now() < deadline;
        if (reload) {
          if (!retry) done(!!ok && !pending);
        } else if (!held) { held = true; done(); }
        else if (refresh) refresh();
        if (retry) {
          setTimeout(loadChoices, delay);
          delay = Math.min(delay * 2, 2000);
        }
      });
    }
    loadChoices();
  }

  // Shared disabled-harness policy across pickers, badges, and warnings. The
  // global Account toggle emits ws-account-changed detail.disabled_harnesses;
  // /support/choices also carries the authoritative disabled_harnesses list.
  // A stale choices callback must not re-enable a harness after a newer event.
  var wsDisabledHarnesses = [];
  var wsDisabledPolicyGen = 0;
  function wsNormalizeDisabledHarnesses(names) {
    var raw = Array.isArray(names) ? names : String(names == null ? "" : names).split(",");
    var out = [];
    raw.forEach(function (item) {
      var name = String(item == null ? "" : item).trim().toLowerCase();
      if (name && out.indexOf(name) < 0) out.push(name);
    });
    return out;
  }
  function wsApplyDisabledPolicy(names) {
    var next = wsNormalizeDisabledHarnesses(names);
    var changed = next.join(",") !== wsDisabledHarnesses.join(",");
    wsDisabledHarnesses = next;
    if (changed) {
      wsDisabledPolicyGen++;
      if (typeof wsApplyDisabledHarnessBadges === "function") wsApplyDisabledHarnessBadges();
    }
    return changed;
  }
  function wsSetDisabledHarnesses(names) {
    wsApplyDisabledPolicy(names);
    return wsDisabledHarnesses.slice();
  }
  function wsAdoptChoicesDisabled(choices, expectedGen) {
    if (expectedGen !== undefined && expectedGen !== wsDisabledPolicyGen) return false;
    if (!choices || !Array.isArray(choices.disabled_harnesses)) return false;
    wsApplyDisabledPolicy(choices.disabled_harnesses);
    return true;
  }
  function wsDisabledHarness(name) {
    var key = String(name == null ? "" : name).trim().toLowerCase();
    if (!key) return false;
    if (key === "pi") key = "werk"; // Historical session metadata uses the retired backend.
    return wsDisabledHarnesses.indexOf(key) >= 0;
  }
  function wsDisabledHarnessNames() { return wsDisabledHarnesses.slice(); }
  function wsHarnessPolicyGen() { return wsDisabledPolicyGen; }

  // Superseding a reload also releases its button, even if the old GET
  // never returns. All retry callbacks share the original generation.
  var supLeadChoicesGen = 0, cancelLeadReload = null;
  function beginLeadChoices(cancel) {
    if (cancelLeadReload) cancelLeadReload();
    cancelLeadReload = cancel || null;
    var gen = ++supLeadChoicesGen;
    var account = typeof supChoicesGen === "number" ? supChoicesGen : 0;
    return {
      current: function () {
        return gen === supLeadChoicesGen && account === (typeof supChoicesGen === "number" ? supChoicesGen : 0);
      },
      release: function () { if (gen === supLeadChoicesGen) cancelLeadReload = null; }
    };
  }
  // --- common permission level ------------------------------------------------
  // A hosted lead may carry a common permission level (read-only,
  // workdir-write, full) beside its native permission mode. The level is
  // intent, not a sandbox: the state reports how it is carried (partial,
  // advisory) apart from the native mode the harness reports. A level is
  // offered and sent only on positive support from the current daemon: the
  // harness's permission_levels in a /support/choices list read since the
  // live stream last (re)connected (permEpoch counts the drops; a daemon
  // replaced underneath drops the stream). Every selection-bearing request
  // re-reads the list first, goes only to a /permission route, and a refusal
  // is shown, never resent on a legacy route. Without support the native
  // controls work as before, and nothing selects a level for the user.
  var PERM_LEVELS = ["read-only", "workdir-write", "full"];
  var PERM_LABEL = { "": "js.perm.level.default", "read-only": "js.perm.level.readonly", "workdir-write": "js.perm.level.workdir", auto: "js.perm.level.auto", full: "js.perm.level.full" };
  var PERM_WHAT = { "": "js.perm.what.default", "read-only": "js.perm.what.readonly", "workdir-write": "js.perm.what.workdir", auto: "js.perm.what.auto", full: "js.perm.what.full" };
  var PERM_Q = { partial: "js.perm.q.partial", advisory: "js.perm.q.advisory", pending: "js.perm.q.pending", enforced: "js.perm.q.enforced" };
  // The native mode the daemon maps each level to, where it has one.
  var PERM_NATIVE = {
    claude: { "read-only": "plan", "workdir-write": "acceptEdits", auto: "auto", full: "bypassPermissions" },
    codex: { "read-only": "read-only", "workdir-write": "workspace-write", full: "danger-full-access" }
  };
  var permEpoch = 0, permDlg = null;
  function permHarness(k) { return k === "claude" ? "Claude" : k; }
  // permLevels is harness's offered levels in order: null while unknown (no
  // list of the current epoch), empty when the daemon offers none.
  function permLevels(harness) {
    if (!supChoices || supChoices.error || supChoices.wsEpoch !== permEpoch) return null;
    var h = supHarness(harness), have = h && Array.isArray(h.permission_levels) ? h.permission_levels : [];
    return PERM_LEVELS.filter(function (l) { return have.indexOf(l) >= 0; });
  }
  // Auto is a selector choice, not a fourth authority level: it is the
  // workdir-write ceiling with the harness's native classifier deciding
  // (approval_strategy native_auto). It is offered only by a daemon that
  // advertises approval_capabilities (an older one would silently drop the
  // strategy), enabled only where the harness classifies natively, and
  // never for a companion lead, whose authority stays fixed.
  function permAutoCaps(harness) {
    var h = supHarness(harness), c = h && h.approval_capabilities;
    return c && typeof c === "object" ? c : null;
  }
  function permAutoOK(harness) { var c = permAutoCaps(harness); return !!c && c.native_classification === true; }
  // permWithAuto is levels with Auto after workdir-write where it applies.
  function permWithAuto(harness, levels, st) {
    var i = levels ? levels.indexOf("workdir-write") : -1;
    if (i < 0 || !permAutoCaps(harness) || (st && st.companion_role)) return levels;
    return levels.slice(0, i + 1).concat(["auto"], levels.slice(i + 1));
  }
  // permAutoOn reports a lead running Auto, chosen or carried over from a
  // legacy native auto mode.
  function permAutoOn(st) {
    return !!st && String(st.permission_level || "") === "workdir-write" && (st.approval_strategy === "native_auto" || st.approval_strategy_effective === "native_auto");
  }
  // permCur is the choice a lead's segment checks: Auto, an explicit
  // level, or none for a derived one.
  function permCur(st) { return permAutoOn(st) ? "auto" : st.permission_source === "explicit" ? String(st.permission_level || "") : ""; }
  // permWire is the authority level a choice sends; permBody the settings
  // request. A plain level carries no strategy, which opts out of Auto.
  function permWire(level) { return level === "auto" ? "workdir-write" : level; }
  function permBody(level) {
    return level === "auto" ? { permission_level: "workdir-write", approval_strategy: "native_auto" } : { permission_level: level };
  }
  function leadAccountEpoch() {
    return typeof supChoicesGen === "number" ? supChoicesGen : 0;
  }
  // A native creation with opt-ins needs the same fresh harness as a
  // common level. Never let a late answer replace a newer catalog.
  function leadPreflight(harness, level, done, signal) {
    var epoch = permEpoch, request = beginLeadChoices();
    var accountGen = typeof supChoicesGen === "number" ? supChoicesGen : 0;
    var policyGen = typeof wsHarnessPolicyGen === "function" ? wsHarnessPolicyGen() : undefined;
    tkFetch("/support/choices", undefined, function (status, v) {
      if (signal && signal.aborted) return;
      if (epoch !== permEpoch || !request.current() || !wsChoiceFresh(accountGen, policyGen)) {
        done(false);
        return;
      }
      if (status !== 200 || !v || v.error || !Array.isArray(v.harnesses)) {
        if (supChoices) supChoices.wsEpoch = -1;
        done(false);
        return;
      }
      wsAdoptChoicesDisabled(v, policyGen);
      v.wsEpoch = epoch;
      supChoices = v;
      var h = supHarness(harness);
      done(!!h && h.lead === true && h.available === true &&
        !wsDisabledHarness(harness) &&
        (!level || (permLevels(harness) || []).indexOf(level) >= 0), h);
    }, false, signal);
  }
