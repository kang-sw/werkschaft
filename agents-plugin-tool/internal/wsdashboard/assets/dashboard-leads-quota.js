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

