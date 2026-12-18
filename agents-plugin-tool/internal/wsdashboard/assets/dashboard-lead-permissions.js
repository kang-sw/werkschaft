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
  function permPreflight(harness, level, done) {
    leadPreflight(harness, level, function (ok) { done(!!level && ok); });
  }
  // permRefused reports a selection route the daemon does not have: an
  // older daemon answers 404 or 405 before any creation or change.
  function permRefused(status) { return status === 404 || status === 405; }
  function permQ(kind) {
    var k = String(kind || "");
    return mk("span", "pmq " + (PERM_Q[k] ? k : "pending"), PERM_Q[k] ? wsT(PERM_Q[k]) : k);
  }
  // permCoded appends text to el with its \u0001 marker replaced by the
  // harness name and the native mode as code.
  function permCoded(el, text, harness, mode) {
    text.split("\u0001").forEach(function (part, i) {
      if (i) { el.appendChild(mk("span", null, permHarness(harness))); el.appendChild(mk("code", null, mode)); }
      if (part.trim()) el.appendChild(mk("span", null, part.trim()));
    });
  }
  // permMap fills el with how harness carries level: the native mode it
  // runs in (mode; for no level the native pick) and the quality to expect.
  function permMap(el, harness, level, mode, change) {
    el.textContent = "";
    if (PERM_NATIVE[harness] && mode) {
      permCoded(el, wsT(!level ? "js.perm.map.default" : change ? "js.perm.map.switch" : "js.perm.map.run", "\u0001"), harness, mode);
      if (level) {
        el.appendChild(mk("span", null, "·"));
        el.appendChild(permQ(level === "read-only" ? "partial" : "advisory"));
        if (level === "read-only") el.appendChild(mk("span", null, wsT("js.perm.map.partial")));
      }
    }
    el.hidden = !el.children.length;
  }
  // permSeg is the level segment under box; picked(level) runs on a click.
  // set shows levels (a leading "" is the default), cur checked, derived
  // dashed and tagged (a level derived from older settings, not chosen).
  function permSeg(box, picked) {
    var S = { el: box.appendChild(mk("div", "spseg pmseg")), sig: null, btn: {} };
    S.el.setAttribute("role", "radiogroup");
    S.el.setAttribute("aria-label", wsT("js.perm.title"));
    S.el.addEventListener("click", function (e) {
      var b = e.target && e.target.closest && e.target.closest("[data-level]");
      if (b && !b.disabled) picked(b.getAttribute("data-level"));
    });
    S.set = function (levels, cur, derived, off, autoOff) {
      var sig = levels.join("\n") + "\n" + derived;
      if (S.sig !== sig) {
        S.sig = sig;
        S.el.textContent = "";
        S.btn = {};
        levels.forEach(function (l) {
          var dashed = !!derived && l === derived;
          var b = S.btn[l] = S.el.appendChild(rpBtn([l === "full" ? "full" : "", dashed ? "derived" : ""].join(" ").trim(), wsT(PERM_LABEL[l])));
          b.setAttribute("role", "radio");
          b.setAttribute("data-level", l);
          if (dashed) b.appendChild(mk("span", "pmtag", wsT("js.perm.tag.derived")));
        });
      }
      levels.forEach(function (l) {
        S.btn[l].setAttribute("aria-checked", String(l === cur));
        S.btn[l].disabled = !!off || (l === "auto" && !!autoOff);
        if (l === "auto") S.btn[l].title = wsT(autoOff ? "js.perm.auto.unsupported" : "js.perm.what.auto");
      });
    };
    return S;
  }
  // permFullAsk opens the full-permission warning for harness (o.path
  // names the target; o.change a running session's change). Its grant
  // enables only once the box is ticked; ok runs on that grant, no on
  // cancel (button, Escape), which sends nothing.
  function permFullAsk(o, ok, no) {
    var D = permDlg;
    if (!D) {
      D = permDlg = { el: mk("dialog", "rdeldlg pmdlg"), ok: null, no: null };
      var dl = D.el, hd = dl.appendChild(mk("h2", "rdhd"));
      hd.id = rpId();
      dl.setAttribute("aria-labelledby", hd.id);
      hd.appendChild(gIcon("lock")).setAttribute("class", "i pmlock");
      D.title = hd.appendChild(mk("span"));
      D.path = dl.appendChild(mk("div", "rdpath"));
      D.facts = dl.appendChild(mk("div", "rdfacts"));
      var ack = dl.appendChild(mk("label", "pmack"));
      D.box = ack.appendChild(mk("input"));
      D.box.type = "checkbox";
      ack.appendChild(mk("span", null, wsT("js.perm.full.ack")));
      var row = dl.appendChild(mk("div", "rdrow"));
      D.cancel = row.appendChild(rpBtn("pbtn", wsT("js.rail.cancel")));
      D.go = row.appendChild(rpBtn("pbtn danger"));
      D.box.addEventListener("change", function () { D.go.disabled = !D.box.checked; });
      D.cancel.addEventListener("click", function () { D.end(false); });
      dl.addEventListener("cancel", function (e) { e.preventDefault(); D.end(false); });
      D.go.addEventListener("click", function () { if (D.box.checked) D.end(true); });
      D.end = function (yes) {
        var f = yes ? D.ok : D.no;
        D.ok = D.no = null;
        if (D.el.open) D.el.close();
        if (f) f();
      };
    }
    function fact(cls, icon, text, mode) {
      var f = D.facts.appendChild(mk("div", "rdfact" + (cls ? " " + cls : "")));
      f.appendChild(gIcon(icon));
      var s = f.appendChild(mk("span"));
      if (!mode) { s.textContent = text; return; }
      text.split("\u0001").forEach(function (part, i) {
        if (i) s.appendChild(mk("span", "pmc", mode));
        if (part) s.appendChild(mk("span", null, part));
      });
    }
    if (D.no) D.end(false);
    D.facts.textContent = "";
    var native = PERM_NATIVE[o.harness] && PERM_NATIVE[o.harness].full;
    if (native) fact("bad", "lock", wsT("js.perm.full.native", permHarness(o.harness), "\u0001"), native);
    else fact("bad", "lock", wsT("js.perm.full.plain", permHarness(o.harness)));
    fact("warn", "folder", wsT("js.perm.full.outside"));
    fact("", "wrench", wsT("js.perm.full.caps"));
    fact("", "agents", wsT("js.perm.full.agents"));
    D.title.textContent = wsT(o.change ? "js.perm.full.title.change" : "js.perm.full.title");
    D.path.textContent = o.path || "";
    D.path.hidden = !o.path;
    D.go.textContent = wsT(o.change ? "js.perm.full.go.change" : "js.perm.full.go");
    D.box.checked = false;
    D.go.disabled = true;
    D.ok = ok;
    D.no = no;
    if (!D.el.parentNode) doc.body.appendChild(D.el);
    if (!D.el.open) D.el.showModal();
    D.cancel.focus();
  }
  // permStreamSync follows the live stream: a drop advances the epoch (the
  // support read before it no longer counts), and an open lead or session
  // popover redraws, reading the choices again once the stream is back.
  function permStreamSync(on) {
    if (!on) permEpoch++;
    if (typeof wbControls !== "undefined" && wbControls) wbControls.support(on);
    var sp = rp.P && (rp.P.permSync ? rp.P : rp.P.sess && rp.P.sess.permSync ? rp.P.sess : null);
    if (sp) sp.permSync(on);
  }
  // permAccountChanged marks or clears cached choices on account/binary changes
  // and immediately re-fetches /support/choices for any open popover.
  function permAccountChanged(event) {
    var detail = event && event.detail;
    if (detail && Array.isArray(detail.disabled_harnesses)) wsSetDisabledHarnesses(detail.disabled_harnesses);
    if (typeof wbControls !== "undefined" && wbControls) wbControls.support(true);
    var sp = rp.P && (rp.P.permSync ? rp.P : rp.P.sess && rp.P.sess.permSync ? rp.P.sess : null);
    // An open session form can queue its own recheck behind the initial load.
    if (!sp || cancelLeadReload) beginLeadChoices();
    if (supChoices) supChoices.wsStale = true;
    if (typeof supAccountChanged === "function") supAccountChanged();
    else if (typeof supChoicesGen === "number") supChoicesGen++;
    if (sp) sp.permSync(true);
    else supChoices = null;
  }
  if (typeof doc !== "undefined" && doc && typeof doc.addEventListener === "function") {
    doc.addEventListener("ws-account-changed", permAccountChanged);
  } else if (typeof document !== "undefined" && document && typeof document.addEventListener === "function") {
    document.addEventListener("ws-account-changed", permAccountChanged);
  }
  // permFullOpen reports the warning open; permFullDrop cancels it.
  function permFullOpen() { return !!(permDlg && permDlg.el.open); }
  function permFullDrop() { if (permDlg && (permDlg.el.open || permDlg.no)) permDlg.end(false); }
  // permObserved reports whether st carries a native mode the running
  // harness reported; a harness without native modes has none to report.
  function permObserved(st) { return !!(st.process && st.active_mode); }
  // permEvidence is the quality pill's kind for st: pending while a native
  // mode is asked for but not yet reported, else the daemon's own grade.
  function permEvidence(st) {
    return st.permission_mode && !permObserved(st) ? "pending" : String(st.permission_enforcement || "");
  }
  // permState fills box with st's permission state: the intent and its
  // source, the native mode (asked for, or as reported), and the evidence,
  // never merged into one claim. note is a closing line (may be empty).
  function permState(box, st, note) {
    box.textContent = "";
    var level = st && String(st.permission_level || "");
    box.hidden = !level;
    if (!level) return;
    var harness = String(st.backend || ""), explicit = st.permission_source === "explicit";
    function row(key) {
      box.appendChild(mk("span", "pmk", wsT(key)));
      return box.appendChild(mk("span", "pmv"));
    }
    var v = row("js.perm.k.intent"), shown = permAutoOn(st) ? "auto" : level;
    v.appendChild(mk("b", null, PERM_LABEL[shown] ? wsT(PERM_LABEL[shown]) : level));
    v.appendChild(mk("span", "pmsrc", wsT(explicit ? "js.perm.src.explicit" : "js.perm.src.derived")));
    v = row("js.perm.k.native");
    var asked = String(st.permission_mode || ""), seen = permObserved(st) ? String(st.active_mode) : "";
    if (!asked && !seen) v.appendChild(mk("span", "pmsrc", wsT("js.perm.native.none", permHarness(harness))));
    else {
      v.appendChild(mk("span", null, permHarness(harness)));
      v.appendChild(mk("code", null, seen || asked));
      if (seen && asked && seen !== asked) v.appendChild(mk("span", "pmq mismatch", wsT("js.perm.native.asked", asked)));
      else v.appendChild(mk("span", "pmsrc", wsT(seen ? "js.perm.native.reported" : st.process ? "js.perm.native.next" : "js.perm.native.waiting")));
    }
    v = row("js.perm.k.evidence");
    var q = permEvidence(st);
    v.appendChild(permQ(q));
    var why = q === "pending" ? "js.perm.ev.pending" : seen && asked && seen !== asked ? "js.perm.ev.mismatch" : q === "partial" ? "js.perm.ev.partial" : !asked && !seen ? "js.perm.ev.plain" : "js.perm.ev.advisory";
    if (q === "pending" || q === "partial" || q === "advisory") v.appendChild(mk("span", "pmsrc", wsT(why, permHarness(harness))));
    if (note) box.appendChild(mk("p", "pmnote", note));
  }
  // An older daemon may omit lead markers.
  function leadHarnesses() {
    var hs = ((supChoices && supChoices.harnesses) || []).filter(function (h) {
      return h && h.lead === true && h.harness !== "pi" && !wsDisabledHarness(h.harness);
    });
    if (hs.length) return hs;
    if (!wsDisabledHarness("claude")) return [supHarness("claude") || { harness: "claude" }];
    return [];
  }
  function leadModes(harness) {
    var h = supHarness(harness);
    if (leadHarnesses().some(function (x) { return x.lead === true; })) return h && Array.isArray(h.permission_modes) ? h.permission_modes : [];
    return harness === "claude" ? LEAD_MODES : [];
  }
  function leadModelKey(id, provider) { return provider && provider !== "openrouter" && id ? provider + " " + id : id; }
  function leadModelPick(key) {
    var match = /^(openai|openrouter|local\/[a-z0-9-]+) (.+)$/.exec(key);
    return match ? { model: match[2], provider: match[1] } : { model: key, provider: "" };
  }
  function leadModelEntries(harness, provider, spawn) {
    var h = supHarness(harness), entries = ((h && h.models) || []);
    if (harness !== "werk") return entries;
    if (!spawn) return entries.filter(function (m) { return (m.provider || "openrouter") === (provider || "openrouter"); });
    var providers = (h && h.model_providers) || [];
    return entries.filter(function (m) { return providers.indexOf(m.provider || "openrouter") >= 0; });
  }
  function leadModels(harness, provider, spawn) {
    return leadModelEntries(harness, provider, spawn).map(function (m) { return spawn ? leadModelKey(String(m.id), m.provider) : String(m.id); });
  }
  // Spawn fields encode the endpoint in their value. The session menu
  // already scopes its catalog to the active provider and submits bare IDs.
  function leadModelChoices(harness, provider, spawn) {
    return leadModelEntries(harness, provider, spawn).map(function (m) {
      var id = String(m.id);
      return {
        harness: harness, provider: m.provider || (harness === "werk" ? "openrouter" : undefined),
        id: id, label: m.display_name, value: spawn ? leadModelKey(id, m.provider) : id,
        thinking: m.thinking, available: m.available, isDefault: m.is_default
      };
    });
  }
  function leadEfforts(harness, model, provider) {
    var h = supHarness(harness);
    var picked = harness === "werk" ? leadModelPick(model || "") : { model: model || "", provider: "" };
    var entry = h && Array.isArray(h.models) && h.models.find(function (m) {
      return m && m.id === picked.model && (m.provider || (harness === "werk" ? "openrouter" : "")) === (picked.provider || provider || (harness === "werk" ? "openrouter" : ""));
    });
    if (entry && Array.isArray(entry.efforts) && entry.efforts.length) return entry.efforts.map(String);
    return h && Array.isArray(h.efforts) && h.efforts.length ? h.efforts.map(String) : (harness === "claude" ? LEAD_EFFORTS.claude : []);
  }
  // leadOptions lists "default" and list in sel with cur picked (added when
  // the list lacks it). An unchanged list is left alone, so a redraw never
  // closes an open select.
  function leadOptions(sel, list, cur) {
    var all = list.slice();
    if (cur && all.indexOf(cur) < 0) all.push(cur);
    var sig = JSON.stringify(all);
    if (sel.wsSig !== sig) {
      sel.wsSig = sig;
      sel.textContent = "";
      sel.appendChild(mk("option", null, wsT("js.sup.default"))).value = "";
      all.forEach(function (v) { sel.appendChild(mk("option", null, v)).value = v; });
    }
    if (sel.value !== (cur || "")) sel.value = cur || "";
  }
  // Hire and the session menu share a model button and native mode and
  // effort selects. changed(control) runs on a pick. With adv, inline(false)
  // moves the mode row into the disclosure. own(mode, note) fixes the mode
  // while free() remembers the user's own pick. Hire (keep) can submit a
  // held value even when the catalog lists no models or efforts.
  function leadRows(box, changed, adv, keep) {
    var R = {}, own = "", ownNote = "", free = "", extra = "", inline = true, busyNow = false, cur = { harness: "", active: "", modes: [] };
    function row(label, control) {
      var r = box.appendChild(mk("div", "sprc")), l = r.appendChild(mk("label", null, label));
      var s = r.appendChild(control || mk("select", "spsm"));
      s.id = rpId();
      l.htmlFor = s.id;
      s.addEventListener("change", function () { changed(s); });
      return { row: r, sel: s };
    }
    var choices = [];
    var m = row(wsT("js.sup.model"), window.WsModelPicker ? rpBtn("spsm mono") : mk("select", "spsm mono"));
    m.sel.value = "";
    m.sel.disabled = true;
    R.picker = window.WsModelPicker?.attach(m.sel, {
      label: wsT("js.sup.model"), tr: wsT,
      choices: function () { return choices; },
      onPick: function (value) {
        if (value !== cur.model) m.sel.dispatchEvent(new Event("change", { bubbles: true }));
      },
      onOpen: function (popup) {
        if (!keep) lmenuLayerSet({ el: popup, anchor: m.sel, close: R.picker.close });
      },
      onClose: function (popup) { if (!keep) lmenuLayerDrop(popup); }
    });
    var modelNote = keep && box.appendChild(mk("p", "spdesc"));
    if (modelNote) {
      modelNote.id = rpId();
      modelNote.hidden = true;
      m.sel.setAttribute("aria-describedby", modelNote.id);
    }
    var p = row(wsT("js.lead.mode"));
    var pd = box.appendChild(mk("p", "spdesc"));
    var e = row(wsT("js.sup.effort"));
    var ed = box.appendChild(mk("p", "spdesc"));
    pd.id = rpId();
    p.sel.setAttribute("aria-describedby", pd.id);
    R.model = m.sel; R.mode = p.sel; R.effort = e.sel;
    R.inline = function (on) {
      if (!adv || inline === on) return;
      inline = on;
      if (on) { box.insertBefore(p.row, e.row); box.insertBefore(pd, e.row); }
      else { adv.appendChild(p.row); adv.appendChild(pd); }
    };
    R.own = function (mode, note) {
      mode = mode || "";
      note = note || "";
      if (mode === own && note === ownNote) return;
      if (mode && !own) free = p.sel.value;
      else if (!mode && own) p.sel.value = free;
      own = mode;
      ownNote = note;
      if (own) {
        if (cur.modes.indexOf(own) < 0) { p.sel.appendChild(mk("option", null, own)).value = own; p.sel.wsSig = null; }
        p.sel.value = own;
      }
      if (R.disable) R.disable(busyNow);
      R.notes(cur.harness, cur.active);
    };
    R.free = function () { return own ? free : p.sel.disabled ? "" : p.sel.value; };
    // mark adds text to the native mode's line.
    R.mark = function (text) {
      if ((text || "") === extra) return;
      extra = text || "";
      R.notes(cur.harness, cur.active);
    };
    // set shows harness's choices with v's model, effort, and mode picked.
    R.set = function (harness, v) {
      var h = supHarness(harness), models = leadModelChoices(harness, v.provider, keep), efforts = leadEfforts(harness, v.model, v.provider), modes = leadModes(harness);
      own = ownNote = extra = "";
      cur.modes = modes;
      cur.model = v.model || "";
      if (!R.picker) leadOptions(m.sel, models.map(function (item) { return item.value; }), cur.model);
      else if (m.sel.value !== cur.model) m.sel.value = cur.model;
      choices = [{ harness: harness, id: "", isDefault: true }].concat(models);
      if (cur.model && !models.some(function (item) { return item.value === cur.model; })) {
        var held = keep ? leadModelPick(cur.model) : { model: cur.model, provider: v.provider };
        choices.push({ harness: harness, id: held.model, provider: held.provider, value: cur.model });
      }
      if (modelNote) {
        var notice = h && h.model_notice || "";
        if (modelNote.textContent !== notice) modelNote.textContent = notice;
        modelNote.hidden = !notice;
      }
      leadOptions(e.sel, efforts, v.effort);
      var sig = modes.join("\n");
      if (p.sel.wsSig !== sig) {
        p.sel.wsSig = sig;
        p.sel.textContent = "";
        modes.forEach(function (mode) { p.sel.appendChild(mk("option", null, mode)).value = mode; });
      }
      p.row.classList.toggle("off", !modes.length);
      var initial = harness === "claude" && modes.indexOf("auto") >= 0 ? "auto" : modes[0] || "";
      p.sel.value = modes.indexOf(v.mode) >= 0 ? v.mode : initial;
      R.disable = function (busy) {
        var unavailable = wsDisabledHarness(harness) || (!!h && (h.lead === true ? h.available !== true : h.available === false));
        busyNow = !!busy;
        var disabled = busyNow || unavailable || (!models.length && !(keep && cur.model));
        if (m.sel.disabled !== disabled) {
          m.sel.disabled = disabled;
          R.picker?.refresh();
        }
        e.sel.disabled = busy || unavailable || (!efforts.length && !v.effort);
        p.sel.disabled = busy || unavailable || !modes.length || !!own;
      };
      R.disable(false);
      R.picker?.refresh();
      R.notes(harness, v.active);
    };
    // notes writes the lines under the mode and the effort; active is the
    // mode a running harness reported, named when it is not the picked one.
    R.notes = function (harness, active) {
      var claude = harness === "claude", mode = p.sel.value;
      cur.harness = harness;
      cur.active = active || "";
      pd.hidden = !mode;
      pd.textContent = own ? ownNote : (!mode ? "" : (claude && LEAD_MODE_NOTE[mode] ? wsT(LEAD_MODE_NOTE[mode]) : mode) + (active && active !== mode ? " " + wsT("js.lead.mode.active", active) : "")) + (extra && !own ? " " + extra : "");
      pd.classList.toggle("warn", !own && claude && mode === "bypassPermissions");
      ed.textContent = e.sel.value ? (claude ? "--effort " : "") + e.sel.value : wsT("js.lead.effort.default");
    };
    return R;
  }

