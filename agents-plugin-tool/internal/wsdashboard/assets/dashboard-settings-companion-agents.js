(function () {
  "use strict";

  // Companion Agents card: the Lightweight Cosmetic Puppeteer (body) and
  // High-Tier Mobile Full Lead (brain / work) tier selectors with a readback
  // of what each launches with now. The readback comes from /api/companion/agents,
  // which resolves exactly as the next companion launch does (the global value,
  // fallback to auto). Both keys are global-only, so other scopes show the card
  // read-only like its siblings.
  var ROUTE = "/api/companion/agents";
  var ROLES = [
    { id: "body", key: "dashboard.companion_body_tier", hint: "js.settings.companion.agents.body_hint" },
    { id: "work", key: "dashboard.companion_work_tier", hint: "js.settings.companion.agents.work_hint", readOnly: true }
  ];
  var AUTO = "auto";
  // The harness whose supported ACP usage note the lead modal shows
  // (dashboard-new-session.js shows js.lead.agy.terms for the same name).
  var TERMS_HARNESS = "agy";

  var state = { data: null, loading: false, error: "", seq: 0, rerender: null, channel: null };

  // A choice saved in the Messenger's picker tells every open Settings view
  // to read the readback again (the stale one stays shown until then).
  var CHANNEL = "ws-companion-choice";
  function listen(ctx) {
    state.rerender = ctx.rerender;
    if (state.channel || typeof BroadcastChannel !== "function") return;
    try {
      state.channel = new BroadcastChannel(CHANNEL);
      state.channel.onmessage = function () {
        if (!state.rerender) return;
        refresh(state.rerender);
        state.rerender(); // marks the kept readback as re-reading
      };
    } catch (e) { state.channel = null; }
  }

  function load(rerender) {
    if (state.loading) return;
    var seq = ++state.seq;
    state.loading = true;
    state.error = "";
    fetch(ROUTE, { credentials: "same-origin", cache: "no-store" }).then(function (response) {
      return response.ok ? response.json() : Promise.reject(new Error(String(response.status)));
    }).then(function (body) {
      if (seq !== state.seq) return;
      state.loading = false;
      state.data = body && body.resolved_agents && typeof body.resolved_agents === "object" ? body.resolved_agents : null;
      if (!state.data) state.error = "load_failed";
      rerender();
    }).catch(function () {
      if (seq !== state.seq) return;
      state.loading = false;
      state.error = "load_failed";
      rerender();
    });
  }

  // Reload after a save, keeping the last readback on screen until the new
  // one lands so the selectors do not flicker back to auto.
  function refresh(rerender) {
    state.seq++;
    state.loading = false;
    load(rerender);
  }

  function normalized(value) {
    return typeof value === "string" ? value.trim().toLowerCase() : "";
  }

  // The value shown for the selected scope: its own layer, else the
  // effective value (as the other companion fields show it).
  function currentValue(ctx, entry) {
    if (ctx.scope === "builtin") return normalized(entry.default);
    var own = ctx.selected(entry);
    return normalized(own !== undefined ? own : entry.value);
  }

  function bindingText(tr, item) {
    return [item.model || tr("js.settings.companion.agents.default_model"), item.effort].filter(Boolean).join(" · ");
  }

  function isPinToken(value) {
    var pins = typeof window !== "undefined" ? window.WsTierPins : null;
    return !!(pins && typeof pins.isPinToken === "function" && pins.isPinToken(value));
  }

  function optionLabel(tr, option) {
    if (option.kind === "auto") return tr("js.settings.companion.agents.auto");
    if (isPinToken(option.value)) return bindingText(tr, option);
    var name = option.kind === "alias" && option.target ? option.value + " → " + option.target : option.value;
    return name + " — " + bindingText(tr, option);
  }

  function readbackText(tr, res) {
    if (!res || !res.available) return tr("js.settings.companion.agents.unavailable");
    // A direct choice names its raw provider: model IDs repeat across them.
    return [res.harness, res.model || tr("js.settings.companion.agents.default_model"), res.direct ? res.provider : "", res.effort].filter(Boolean).join(" · ");
  }

  function readbackPill(ctx, role) {
    var res = state.data && state.data[role.id];
    var kind = "";
    var text = ctx.tr("js.settings.companion.agents.loading");
    if (state.error) {
      kind = "warn";
      text = ctx.tr("js.settings.companion.agents.load_failed");
    } else if (res) {
      kind = !res.available ? "fail" : res.fallback_reason ? "warn" : "ok";
      text = readbackText(ctx.tr, res);
    }
    // A refresh keeps the last readback on screen, marked as re-reading.
    var refreshing = !!(res && state.loading && !state.error);
    var pill = ctx.el("span", "cs-pill cs-agent-readback" + (kind ? " " + kind : "") + (refreshing ? " is-pending" : ""), text);
    pill.dataset.companionAgentReadback = role.id;
    pill.setAttribute("role", "status");
    if (refreshing) pill.setAttribute("aria-busy", "true");
    if (res && res.bundle && !state.error) pill.title = res.bundle;
    return pill;
  }

  function buildSelect(ctx, entry, spec, canEdit, current) {
    var select = ctx.el("select", "sel mono cs-agent-select");
    select.disabled = !canEdit;
    select.setAttribute("aria-label", ctx.tr(spec.label));
    var options = state.data && Array.isArray(state.data.options) && state.data.options.length
      ? state.data.options
      : [{ value: AUTO, kind: "auto" }];
    var shown = current === AUTO ? "" : current;
    var known = false;
    for (var option of options) {
      if (!option || typeof option.value !== "string") continue;
      var value = option.kind === "auto" ? "" : option.value;
      if (isPinToken(value) && value !== shown) continue;
      if (value === shown) known = true;
      select.add(new Option(optionLabel(ctx.tr, option), value, false, value === shown));
    }
    if (!known && shown) {
      // A value the options do not list (unavailable now, or typed in
      // config) stays selectable so the readback can explain it.
      select.add(new Option(ctx.tr("js.settings.companion.agents.custom", shown), shown, false, true), 1);
    }
    select.addEventListener("change", function () {
      if (!canEdit) return;
      // Both keys are global-only: auto resets the global value, and any
      // other scope is read-only (canEdit above), so no project pin exists.
      var action = select.value ? "set" : "reset";
      Promise.resolve(ctx.submitConfig(entry, action, select.value)).catch(function () { /* surfaced by settings */ })
        .then(function () { refresh(ctx.rerender); });
    });
    return select;
  }

  // The picker in the Companion Messenger's session owns the Brain choice;
  // a framed Settings links there on a click, a standalone page cannot.
  function pickerHost() {
    try {
      var host = window.parent && window.parent !== window ? window.parent.WsCompanionPicker : null;
      return host && typeof host.open === "function" && typeof host.available === "function" && host.available() ? host : null;
    } catch (e) { return null; }
  }

  // workSource names the saved choice behind the readback: a direct pick,
  // a listed preset, or auto (also after a fallback). The stored selector
  // is never shown, so a private pairing marker cannot leak here.
  function workSource(tr, res) {
    if (!res || state.error) return "";
    if (res.direct) return tr("js.settings.companion.agents.direct");
    var configured = normalized(res.configured);
    var options = state.data && Array.isArray(state.data.options) ? state.data.options : [];
    var hit = !res.fallback_reason && configured && configured !== AUTO && options.find(function (option) {
      return option && option.kind !== "auto" && option.value === configured;
    });
    if (!hit) return tr("js.settings.companion.agents.auto");
    if (isPinToken(hit.value)) return bindingText(tr, hit);
    return hit.kind === "alias" && hit.target ? hit.value + " → " + hit.target : hit.value;
  }

  // The Brain (work) row reads back only: no selector, provenance marker or
  // reset, just the saved choice and a link to the picker that changes it.
  function renderWorkRole(ctx, role, spec) {
    var row = ctx.el("div", "cs-agent-row cs-agent-readonly");
    row.dataset.configKey = role.key;
    row.dataset.companionAgentRole = role.id;
    row.dataset.companionAgentReadonly = "1";
    var titles = ctx.append(ctx.el("div", "cs-agent-titles"),
      ctx.el("span", "cs-agent-label", ctx.tr(spec.label)),
      ctx.el("span", "cs-agent-hint", ctx.tr(role.hint)));
    row.append(ctx.append(ctx.el("div", "cs-agent-head"), titles));
    var res = state.data && state.data[role.id];
    var control = ctx.el("div", "cs-agent-control");
    var source = workSource(ctx.tr, res);
    if (source) {
      var src = ctx.el("span", "cs-agent-source", source);
      src.dataset.companionAgentSource = role.id;
      control.append(src);
    }
    control.append(readbackPill(ctx, role));
    var host = pickerHost();
    if (host) {
      var open = ctx.el("button", "cs-btn soft-pri sm cs-agent-open", ctx.tr("js.settings.companion.agents.open_picker"));
      open.type = "button";
      open.dataset.companionAgentOpen = role.id;
      open.addEventListener("click", function () { host.open(); });
      control.append(open);
    }
    row.append(control);
    if (res && res.fallback_reason && !state.error) {
      var reason = ctx.el("p", "cs-agent-reason", ctx.tr("js.settings.companion.agents.fallback", res.fallback_reason));
      reason.dataset.companionAgentFallback = role.id;
      row.append(reason);
    }
    return row;
  }

  function renderRole(ctx, role) {
    var entry = ctx.byKey.get(role.key);
    var spec = ctx.specFor(role.key);
    if (!entry || !spec || !ctx.matches(entry, spec)) return null;
    if (role.readOnly) return renderWorkRole(ctx, role, spec);
    var canEdit = ctx.editable(entry, spec);
    var row = ctx.el("div", "cs-agent-row");
    row.dataset.configKey = role.key;
    row.dataset.companionAgentRole = role.id;

    var prov = ctx.renderKeyProvenance(entry, spec);
    var titles = ctx.append(ctx.el("div", "cs-agent-titles"),
      ctx.el("span", "cs-agent-label", ctx.tr(spec.label)),
      ctx.el("span", "cs-agent-hint", ctx.tr(role.hint)));
    var head = ctx.append(ctx.el("div", "cs-agent-head"), titles, prov.node);
    var control = ctx.append(ctx.el("div", "cs-agent-control"),
      buildSelect(ctx, entry, spec, canEdit, currentValue(ctx, entry)),
      readbackPill(ctx, role));
    row.append(head, control);

    var res = state.data && state.data[role.id];
    if (res && res.fallback_reason) {
      var reason = ctx.el("p", "cs-agent-reason", ctx.tr("js.settings.companion.agents.fallback", res.fallback_reason));
      reason.dataset.companionAgentFallback = role.id;
      row.append(reason);
    }
    if (prov.drawer) row.append(prov.drawer);
    return row;
  }

  // The harness a shown value launches on, from the readback options (which
  // resolve aliases and bundles); a dotted value is read by its prefix only
  // while no readback has loaded. Auto never lands on the terms harness.
  function valueHarness(value) {
    if (!value || value === AUTO) return "";
    var options = state.data && Array.isArray(state.data.options) ? state.data.options : null;
    var hit = options && options.find(function (option) { return option && option.value === value; });
    if (hit) return hit.harness || "";
    return !options && value.indexOf(".") > 0 ? value.split(".")[0] : "";
  }

  // The agy ACP usage note of the lead modal (same text), shown once
  // when either listed role is set to launch on it.
  function termsNotice(ctx, roles) {
    var used = roles.some(function (role) {
      if (role.readOnly) {
        // Only an explicit choice (direct or a preset) is consent; auto is not.
        // A failed re-read shows no earlier choice.
        var res = !state.error && state.data && state.data[role.id];
        var configured = res ? normalized(res.configured) : "";
        var explicit = res && (res.direct || (!res.fallback_reason && configured && configured !== AUTO));
        return !!(explicit && res.available && res.harness === TERMS_HARNESS);
      }
      var entry = ctx.byKey.get(role.key);
      return entry && valueHarness(currentValue(ctx, entry)) === TERMS_HARNESS;
    });
    if (!used) return null;
    var note = ctx.el("p", "cs-agent-reason cs-agent-terms", ctx.tr("js.lead.agy.terms"));
    note.dataset.companionAgentTerms = "1";
    note.setAttribute("role", "note");
    return note;
  }

  function render(ctx) {
    listen(ctx);
    var shown = [], rows = [];
    ROLES.forEach(function (role) {
      var row = renderRole(ctx, role);
      if (row) { shown.push(role); rows.push(row); }
    });
    if (!rows.length) return null;
    if (!state.data && !state.loading && !state.error) load(ctx.rerender);
    var card = ctx.el("div", "cs-agents-card");
    card.dataset.companionAgents = "1";
    var head = ctx.append(ctx.el("div", "cs-agents-head"),
      ctx.el("span", "cs-agents-title", ctx.tr("js.settings.companion.agents.title")),
      ctx.el("span", "cs-agents-sub", ctx.tr("js.settings.companion.agents.sub")));
    card.append(head, ...rows);
    var terms = termsNotice(ctx, shown);
    if (terms) card.append(terms);
    return card;
  }

  // renderRoleBlock answers one role's row (and its agy ACP usage note) for a
  // host card: the level-aware Companion page puts the Brain (work) role in
  // the Brain card and the Puppeteer (body) role in the avatar-only Body card.
  function renderRoleBlock(ctx, id) {
    var role = ROLES.find(function (item) { return item.id === id; });
    listen(ctx);
    var row = role ? renderRole(ctx, role) : null;
    if (!row) return null;
    if (!state.data && !state.loading && !state.error) load(ctx.rerender);
    var terms = termsNotice(ctx, [role]);
    return terms ? [row, terms] : [row];
  }

  window.WsSettingsCompanionAgents = {
    keys: ROLES.map(function (role) { return role.key; }),
    render: render,
    renderRoleBlock: renderRoleBlock,
    refresh: refresh,
    resetState: function () {
      state.seq++;
      state.data = null;
      state.loading = false;
      state.error = "";
    }
  };
})();
