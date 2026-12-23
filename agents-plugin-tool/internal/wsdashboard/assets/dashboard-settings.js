var wsSettingsChoiceLabels = {
  "dashboard.companion_messenger_theme": {
    "default": "js.settings.key.dashboard.companion_messenger_theme.default",
    "butter": "js.settings.key.dashboard.companion_messenger_theme.butter",
    "skyline": "js.settings.key.dashboard.companion_messenger_theme.skyline",
    "channel": "js.settings.key.dashboard.companion_messenger_theme.channel",
    "mint": "js.settings.key.dashboard.companion_messenger_theme.mint",
    "forest": "js.settings.key.dashboard.companion_messenger_theme.forest"
  },
  "dashboard.companion_level": {
    off: "js.settings.key.dashboard.companion_level.off",
    messenger: "js.settings.key.dashboard.companion_level.messenger",
    avatar: "js.settings.key.dashboard.companion_level.avatar"
  },
  "dashboard.companion_director": {
    rules: "js.settings.key.dashboard.companion_director.rules",
    agent: "js.settings.key.dashboard.companion_director.agent"
  }
};

(function () {
  "use strict";
  var view = document.querySelector("[data-settings-view]");
  if (!view) return;
  var query = new URLSearchParams(location.search);
  var modal = query.get("frame") === "1" && query.get("modal") === "1";
  query.delete("frame");
  query.delete("modal");
  var requestedSection = query.get("section");
  if (requestedSection === "profiles") requestedSection = "execution";
  var requestedProvider = query.get("provider");
  query.delete("section");
  query.delete("provider");
  if (window.parent === window) {
    location.replace(window.WsShell.pagePath(location));
    return;
  }

  if (modal) document.documentElement.setAttribute("data-settings-modal", "");

  var scopes = ["builtin", "synced", "global", "repo", "project", "session"];
  var sections = ["account", "voice", "tiers", "tier_routing", "agents", "workflow", "execution", "compaction", "review", "prompts", "appearance", "scenery", "companion", "companion_avatars", "companion_soul", "hosted", "adapters", "extensions"];
  var adapters = ["claude", "agy", "dashboard"];
  // Scenery rides the companion machinery: machine-global scope, no scope or
  // filter chrome, and WsSettingsCompanion.render owns its panel. Its keys are
  // catalog section "companion" or "appearance"; sectionEntries routes them.
  function isCompanionSection(name) {
    return name === "companion" || name === "companion_avatars" || name === "companion_soul" || name === "scenery";
  }
  function isMachineSection(name) {
    return name === "account" || name === "voice" || name === "extensions" || isCompanionSection(name);
  }
  var filterLabels = {all: "js.settings.filter.all", overridden: "js.settings.filter.overridden", shadowed: "js.settings.filter.shadowed", editable: "js.settings.filter.editable"};
  var scopeLabels = {builtin: "js.settings.scope.builtin", synced: "js.settings.scope.synced", global: "js.settings.scope.global", repo: "js.settings.scope.repo", project: "js.settings.scope.project", session: "js.settings.scope.session"};
  var sectionLabels = {
    workflow: "js.settings.section.workflow", appearance: "js.settings.section.appearance", scenery: "js.settings.section.scenery", tiers: "js.settings.section.tiers", agents: "js.settings.section.agents", tier_routing: "js.settings.section.tier_routing",
    account: "js.settings.section.account", voice: "js.settings.section.voice", compaction: "js.settings.section.compaction",
    adapters: "js.settings.section.adapters", extensions: "js.settings.section.extensions", companion: "js.settings.section.companion", companion_avatars: "js.settings.section.companion_avatars",
    companion_soul: "js.settings.section.companion_soul", execution: "js.settings.section.execution", review: "js.settings.section.review", hosted: "js.settings.section.hosted", prompts: "js.settings.section.prompts",
    claude: "js.settings.section.claude", agy: "js.settings.section.agy", dashboard: "js.settings.section.dashboard"
  };
  var sectionNotes = {
    workflow: "js.settings.section_note.workflow", appearance: "js.settings.section_note.appearance", scenery: "js.settings.section_note.scenery", tiers: "js.settings.section_note.tiers", agents: "js.settings.section_note.agents", tier_routing: "js.settings.section_note.tier_routing",
    account: "js.settings.section_note.account", voice: "js.settings.section_note.voice", compaction: "js.settings.section_note.compaction",
    adapters: "js.settings.section_note.adapters", extensions: "js.settings.section_note.extensions", companion: "js.settings.section_note.companion", companion_avatars: "js.settings.section_note.companion_avatars",
    companion_soul: "js.settings.section_note.companion_soul", execution: "js.settings.section_note.execution", review: "js.settings.section_note.review", hosted: "js.settings.section_note.hosted", prompts: "js.settings.section_note.prompts"
  };
  var scope = query.get("scope") || "global";
  var selection = {
    scope: scope,
    target: query.get("target") || "",
    context: {worktree: query.get("worktree") || "", session: query.get("session") || ""}
  };
  if (requestedSection === "account" && requestedProvider === "voice") {
    requestedSection = "voice";
    requestedProvider = "";
  }
  var snapshot = null, projectWorkflowSnapshot = null, projectWorkflowInfo = null, failure = "", activeSection = sections.includes(requestedSection) ? requestedSection : "account";
  var adapterTouched = false;
  var adapter = "claude", filter = "all", focusedTierProvider = "";
  var compactionRole = "lead";
  var compactionThresholdKeys = [
    "compaction.lead_advisory",
    "compaction.lead_hard",
    "compaction.worker_advisory",
    "compaction.worker_hard"
  ];
  var buckets = new Map(), warnings = new Map(), openLayers = new Set();
  var catalog = window.WsSettingsCatalog;
  var specs = new Map(catalog.map(function (spec) { return [spec.key, spec]; }));
  var families = catalog.filter(function (spec) { return spec.key.endsWith(".*"); });
  var extension = window.WsSettingsExtension || {};
  var preferences = window.WsSettingsPreferences;
  var preferenceEditor;
  var content = view.querySelector("[data-settings-content]");
  var search = view.querySelector("[data-settings-search]");
  var count = view.querySelector("[data-settings-count]");

  // Scenery strings land in wsi18n with the backend contract lock; until the
  // running daemon carries them wsT echoes the key, so fall back to ko/en here.
  var sceneryFallback = window.WsSettingsCompanion && window.WsSettingsCompanion.sceneryText || {};
  var wsTranslate = window.wsT;
  function tr(key) {
    var text = wsTranslate.apply(null, arguments);
    var fb = text === key && sceneryFallback[key];
    if (!fb) return text;
    // The dashboard roots carry data-lang (the resolved locale), not lang.
    var root = document.documentElement;
    return String(root.dataset.lang || root.lang || "").toLowerCase().startsWith("ko") ? fb[0] : fb[1];
  }
  var accountSpec = catalog.find(function (spec) { return spec.control === "werk_endpoints"; });
  var voice = null;
  var voicePanel = null;
  var account = view.hasAttribute("data-settings-account") && accountSpec && window.WsSettingsAccount && window.WsSettingsAccount.create({
    el, button, append, svgIcon, request, showTiers, endpointSpec: accountSpec,
    openVoice: function (provider) { selectSection("voice", provider); },
    isVoiceOpenRouterShared: function () {
      return !!(voice && typeof voice.isSharedOpenRouterKey === "function" && voice.isSharedOpenRouterKey());
    },
    onStatusChange: function () {
      if (voice) voice.render();
    },
    onConfigSnapshot: function (cfg) {
      if (voice) {
        voice.applyConfigSnapshot(cfg);
        if (account && typeof account.syncVoiceState === "function") account.syncVoiceState();
      }
    },
    onChange: function () {
      renderAccountCount();
      content.querySelectorAll("[data-account-tier-provider]").forEach(syncAccountRemedy);
    }
  });
  var adapterPolicy = window.WsSettingsAdapters && typeof window.WsSettingsAdapters.create === "function"
    ? window.WsSettingsAdapters.create({
      el, append, t: tr, request,
      getScope: function () { return scope; }
    })
    : null;
  if (account && typeof account.voiceDeps === "function" && window.WsSettingsVoice && typeof window.WsSettingsVoice.create === "function") {
    voice = window.WsSettingsVoice.create(Object.assign(account.voiceDeps(), {
      onChange: function () {
        if (typeof account.syncVoiceState === "function") account.syncVoiceState();
        renderAccountCount();
      },
      onOpenLocal: function () { selectSection("account", "local"); },
      onOpenAccount: function () { selectSection("account", "openrouter"); }
    }));
    voicePanel = append(el("div", "voice-panel"), voice.element);
  }
  if (!voice && activeSection === "voice") activeSection = "account";
  var extensionsPanel = window.WsSettingsExtensions && typeof window.WsSettingsExtensions.create === "function"
    ? window.WsSettingsExtensions.create({
      el, button, append, svgIcon, tr,
      onSourcesSaved: function () { return load(); }
    })
    : null;
  if (!extensionsPanel && activeSection === "extensions") activeSection = "account";
  if (!sectionVisible(activeSection)) activeSection = sections.find(sectionVisible);
  var appearancePanel = null;
  window.WsShell.settingsSelect(selection, activeSection, send);

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function button(cls, text, handler) {
    var node = el("button", cls, text);
    node.type = "button";
    if (handler) node.addEventListener("click", handler);
    return node;
  }

  function append(parent, ...children) {
    parent.append(...children);
    return parent;
  }

  function send(kind, fields) {
    window.parent.postMessage(Object.assign({wsShell: kind}, fields), location.origin);
  }

  function navigate(href) {
    send(modal ? "settings-navigate" : "nav", {href: href});
  }

  var close = view.querySelector("[data-settings-close]");
  if (close) close.addEventListener("click", function () {
    if (modal) send("settings-close");
  });

  function syncShell() {
    send("head", {html: null, qs: "", pad: 0, top: 0});
    send("title", {title: document.title});
  }

  function publishCompanionContext() {
    send("companion-context", window.WsShell.companionContext("settings"));
  }

  var dcSettingsGen = 0;
  var dcSettingsRefs = new Map();
  window.wsDaemonGuideRef = function (gen, ref) {
    var g = Number(gen) || 0;
    if (!dcSettingsGen || (g && g !== dcSettingsGen)) return { error: "stale_ref" };
    var el = dcSettingsRefs.get(String(ref || ""));
    if (!el) return { error: "ref_not_found" };
    if (!el.isConnected) return { error: "stale_ref" };
    if (el.closest && el.closest('[data-ws-dom-exclude="1"]')) return { error: "target_excluded" };
    return { el: el };
  };
  var dcSettingsSensitiveRe = /(?:password|passwd|secret|token|api[-_\s]?key|credential|cookie|bearer|private[-_\s]?key|auth[-_\s]?key)/i;
  function dcSettingsRedact(s) {
    return String(s || "")
      .replace(/([?&](?:token|login)=)[^&#\s"'<>]+/g, "$1[REDACTED]")
      .replace(/\bBearer\s+[A-Za-z0-9._~+/=-]{8,}/gi, "Bearer [REDACTED]")
      .replace(/(ws_dashboard_(?:localhost|token|screenshot_render)=)[^;\s"'<>]+/g, "$1[REDACTED]")
      .replace(/\b(?:sk-[A-Za-z0-9_-]{16,}|ghp_[A-Za-z0-9]{20,}|AIza[A-Za-z0-9_-]{20,})\b/g, "[REDACTED]");
  }
  function dcSettingsSensitiveInput(el) {
    if (!el || (el.tagName !== "INPUT" && el.tagName !== "TEXTAREA")) return false;
    var t = el.tagName === "INPUT" ? String(el.getAttribute("type") || el.type || "text").toLowerCase() : "textarea";
    if (t === "password") return true;
    if ([el.getAttribute("name"), el.getAttribute("id"), el.getAttribute("autocomplete"), el.getAttribute("placeholder"), el.getAttribute("aria-label"), el.getAttribute("title")].some(function (v) {
      return !!(v && dcSettingsSensitiveRe.test(v));
    })) return true;
    if (el.attributes) {
      for (var i = 0; i < el.attributes.length; i++) {
        var a = el.attributes[i];
        if (a && a.name && a.name.indexOf("data-ws-") === 0 && (dcSettingsSensitiveRe.test(a.name) || dcSettingsSensitiveRe.test(a.value || ""))) return true;
      }
    }
    return false;
  }
  function dcSettingsDataWS(el) {
    if (!el.attributes) return null;
    var out = null;
    for (var i = 0; i < el.attributes.length; i++) {
      var a = el.attributes[i];
      if (a && a.name && a.name.indexOf("data-ws-") === 0) {
        if (!out) out = {};
        out[a.name] = dcSettingsRedact(String(a.value || "").slice(0, 200));
      }
    }
    return out;
  }
  function handleSettingsDaemonBridgeReq(msg) {
    var id = msg.id, op = msg.op, params = msg.params || {};
    function reply(ok, payload, err) {
      send("daemon-bridge-res", { id: id, ok: !!ok, payload: payload || null, error: err || null });
    }
    if (op === "dom.snapshot") {
      dcSettingsGen = Number(params.generation) || 1;
      dcSettingsRefs.clear();
      var maxNodes = Math.min(1500, Math.max(1, Number(params.max_nodes) || 1500));
      var refSeq = Number(params.ref_start) || 0;
      var nodes = [];
      var truncated = false;
      var selector = "button, a[href], input, textarea, select, h1, h2, h3, [role='button'], [role='switch'], [role='tab'], [data-ws-panel]";
      var list = document.body ? document.body.querySelectorAll(selector) : [];
      for (var i = 0; i < list.length; i++) {
        var node = list[i];
        if (node.closest && node.closest('[data-ws-dom-exclude="1"]')) continue;
        if (node.hidden || (node.getClientRects && node.getClientRects().length === 0)) continue;
        if (nodes.length >= maxNodes) { truncated = true; break; }
        var tag = node.tagName.toLowerCase();
        var interactive = tag === "button" || tag === "a" || tag === "input" || tag === "textarea" || tag === "select" || node.hasAttribute("role");
        var entry = { scope: "settings", tag: tag };
        if (node.getAttribute("role")) entry.role = node.getAttribute("role");
        if (interactive) {
          refSeq += 1;
          entry.ref = "g" + dcSettingsGen + "-r" + refSeq;
          dcSettingsRefs.set(entry.ref, node);
        }
        var label = node.getAttribute("aria-label") || node.getAttribute("placeholder") || node.getAttribute("title") || node.textContent || "";
        label = dcSettingsRedact(label.replace(/\s+/g, " ").trim().slice(0, 160));
        if (label) entry.name = label;
        var dws = dcSettingsDataWS(node);
        if (dws) entry.data_ws = dws;
        if (tag === "input" || tag === "textarea" || tag === "select") {
          if (tag === "input") entry.input_type = String(node.getAttribute("type") || node.type || "text").toLowerCase();
          if (dcSettingsSensitiveInput(node)) {
            entry.masked = true;
            if (node.value) entry.value = "[REDACTED]";
          } else if (tag === "input" && (entry.input_type === "checkbox" || entry.input_type === "radio")) {
            entry.checked = !!node.checked;
          } else if (node.value) {
            entry.value = dcSettingsRedact(String(node.value).slice(0, 240));
          }
        }
        if (node.disabled || node.getAttribute("aria-disabled") === "true") entry.disabled = true;
        nodes.push(entry);
      }
      reply(true, { nodes: nodes, truncated: truncated, ref_end: refSeq }, null);
      return;
    }
    if (op === "ui.click_ref" || op === "ui.fill_ref") {
      var gen = Number(params.generation) || 0;
      if (!dcSettingsGen || (gen && gen !== dcSettingsGen)) { reply(false, null, "stale_ref"); return; }
      var el = dcSettingsRefs.get(String(params.ref || ""));
      if (!el) { reply(false, null, "ref_not_found"); return; }
      if (!el.isConnected) { reply(false, null, "stale_ref"); return; }
      if (el.closest && el.closest('[data-ws-dom-exclude="1"]')) { reply(false, null, "denied"); return; }
      if (el.disabled || el.getAttribute("aria-disabled") === "true") { reply(false, null, "denied"); return; }
      if (typeof el.scrollIntoView === "function") el.scrollIntoView({ block: "nearest", inline: "nearest" });
      if (typeof el.focus === "function") el.focus({ preventScroll: true });
      if (op === "ui.click_ref") {
        el.click();
        reply(true, { route: location.pathname }, null);
      } else {
        if (el.readOnly) { reply(false, null, "denied"); return; }
        var masked = dcSettingsSensitiveInput(el);
        el.value = String(params.value === undefined || params.value === null ? "" : params.value);
        el.dispatchEvent(new Event("input", { bubbles: true }));
        el.dispatchEvent(new Event("change", { bubbles: true }));
        reply(true, { route: location.pathname, masked: masked }, null);
      }
      return;
    }
    reply(false, null, "invalid_request");
  }

  // Appearance controls call set; the shell owns cookie persistence and fan-out.
  window.WsAppearanceTheme = {
    set: function (value) {
      var theme = value === "light" ? "light" : "dark";
      document.documentElement.dataset.theme = theme;
      send("theme", {theme: theme});
    },
    get: function () { return document.documentElement.dataset.theme === "light" ? "light" : "dark"; }
  };

  window.addEventListener("message", function (event) {
    if (event.source !== window.parent || event.origin !== location.origin) return;
    var message = window.WsShell.message(event.data);
    if (!message) return;
    switch (message.wsShell) {
      case "sync": syncShell(); break;
      case "badge-style": document.documentElement.dataset.hbStyle = message.badgeStyle; break;
      case "companion-gate": if (message.active) publishCompanionContext(); break;
      case "theme":
        document.documentElement.dataset.theme = message.theme === "light" ? "light" : "dark";
        break;
      case "search": search.focus(); break;
      case "daemon-bridge-req": handleSettingsDaemonBridgeReq(message); break;
    }
  });
  document.addEventListener("keydown", function (e) {
    if (e.ctrlKey && !e.altKey && !e.shiftKey && !e.metaKey && e.key === "F12" && !e.repeat) {
      e.preventDefault(); send("key", {key: "frontend-dump"});
    }
  });
  document.addEventListener("pointerdown", function () { send("press"); }, true);
  document.addEventListener("keydown", function (event) {
    if (event.code === "Backquote" && event.ctrlKey && !event.altKey && !event.metaKey && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      if (!modal) send("key", {key: "rail"});
    } else if (event.key === "Escape" && !modal) {
      send("key", {key: "esc"});
    }
  });

  document.addEventListener("keydown", function (e) {

    if (!e.defaultPrevented && !e.isComposing && e.keyCode !== 229 && (e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey && (e.code === "Digit1" || e.key === "1"))) {
      var ct = e.target;
      if (ct && ct.closest && ct.closest(".xterm, .tm-host")) return;

      e.preventDefault();
      send("key", {key: "companion"});
      return;
    }
    if (e.defaultPrevented || e.isComposing || e.keyCode === 229 || e.ctrlKey || e.altKey || e.metaKey || !e.shiftKey || !(e.code === "Space" || e.key === " ")) return;
    var t = e.target;
    if (t && (t.isContentEditable || (t.closest && t.closest("input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), .xterm, .tm-host")))) return;
    e.preventDefault();
    send("key", {key: "companion"});
  });

  window.WsCommandShortcut?.bind(document, {
    route: function (match) { send("key", {key: "command-modal", mode: match.mode, shortcut: match.key}); }
  });
  if (modal) document.addEventListener("keydown", function (event) {
    if (event.key !== "Escape" || event.isComposing || event.defaultPrevented) return;
    var combo = window.WsSettingsCombobox;
    if (combo && combo.closeActive && combo.closeActive()) {
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (appearancePanel && appearancePanel.closeDropdowns && appearancePanel.closeDropdowns()) {
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (document.querySelector("dialog[open]")) return;
    if (event.target === search && search.value) {
      event.preventDefault();
      event.stopPropagation();
      search.value = "";
      search.dispatchEvent(new Event("input", {bubbles: true}));
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    if (!event.repeat) send("settings-close");
  }, true);

  function rememberedProject() {
    return new URLSearchParams((modal ? location.hash : window.parent.location.hash).slice(1)).get("project") || "";
  }
  function projectForWorktree(worktree) {
    return window.WsShell.railProjectForWorktree(window.parent.document, worktree);
  }
  function selectedWorkspaceInfo() {
    var target = selection.scope === "project" ? selection.target : rememberedProject();
    if (!window.WsShell || typeof window.WsShell.railWorkspaceInfo !== "function") {
      return {target: target || "", name: "", worktree: selection.context.worktree || ""};
    }
    return window.WsShell.railWorkspaceInfo(window.parent.document, target, selection.context.worktree);
  }
  function workspaceName() { return selectedWorkspaceInfo().name; }
  function globalContextWorktree() { return selectedWorkspaceInfo().worktree; }
  function transferProjectInfo() {
    var info = selectedWorkspaceInfo();
    return info.target ? info : window.WsShell.railActiveWorkspace(window.parent.document);
  }
  function hasPrimaryWorkspaceContext() {
    return scope === "project" || Boolean(selection && selection.context && selection.context.worktree);
  }
  function workflowContextInfo(baseInfo) {
    var base = baseInfo || {target: selection.scope === "project" ? selection.target : "", name: "", worktree: selection.context && selection.context.worktree || ""};
    if (!baseInfo && window.WsShell && typeof window.WsShell.railWorkspaceInfo === "function" && typeof window.WsShell.railActiveWorkspace === "function") {
      try { base = transferProjectInfo() || base; } catch (_) {}
    }
    var pdoc = null;
    try { pdoc = window.parent && window.parent.document; } catch (_) {}
    var W = window.WsWorkflowModeUI;
    var info = W && typeof W.resolveActiveProjectInfo === "function"
      ? W.resolveActiveProjectInfo(pdoc, base)
      : {target: base.target || "", name: base.name || "", worktree: base.worktree || "", session: ""};
    if (selection && selection.context && selection.context.worktree) {
      info.worktree = selection.context.worktree;
      info.session = selection.context.session || "";
    }
    return info;
  }
  function effectiveWorkflowSnapshot() {
    var W = window.WsWorkflowModeUI;
    if (W && typeof W.mergeWorkflowModeSnapshot === "function") {
      return W.mergeWorkflowModeSnapshot(snapshot, projectWorkflowSnapshot, hasPrimaryWorkspaceContext());
    }
    return snapshot;
  }
  function publishWorkflowModeState() {
    var W = window.WsWorkflowModeUI;
    if (!W || typeof W.postWorkflowModeState !== "function") return;
    W.postWorkflowModeState(window, projectWorkflowInfo || workflowContextInfo(), effectiveWorkflowSnapshot());
  }
  function projectWorkflowRequestUrl(info) {
    if (hasPrimaryWorkspaceContext()) return "";
    var W = window.WsWorkflowModeUI;
    return W && typeof W.projectSnapshotUrl === "function" ? W.projectSnapshotUrl(info) : "";
  }
  function projectWorkflowModeMeta(loaded) {
    if (!loaded || !loaded.workspace_workflow_mode) return null;
    var meta = {workspace_workflow_mode: loaded.workspace_workflow_mode};
    if (Array.isArray(loaded.modes)) meta.modes = loaded.modes;
    return meta;
  }
  function sameWorkflowContext(a, b) {
    if (!a || !b) return false;
    var aTarget = typeof a.target === "string" ? a.target.trim() : "";
    var bTarget = typeof b.target === "string" ? b.target.trim() : "";
    if (!aTarget || aTarget !== bTarget) return false;
    var aWt = typeof a.worktree === "string" ? a.worktree.trim() : "";
    var bWt = typeof b.worktree === "string" ? b.worktree.trim() : "";
    if (aWt !== bWt) return false;
    var aSess = aWt && typeof a.session === "string" ? a.session.trim() : "";
    var bSess = bWt && typeof b.session === "string" ? b.session.trim() : "";
    return aSess === bSess;
  }
  async function loadProjectWorkflowSnapshot(preflightInfo, preflightUrl, preloaded) {
    var info = preflightInfo || workflowContextInfo();
    projectWorkflowInfo = info;
    var url = preflightUrl !== undefined ? preflightUrl : projectWorkflowRequestUrl(info);
    if (!url) {
      projectWorkflowSnapshot = null;
      return null;
    }
    if (preloaded && preloaded.snapshot && sameWorkflowContext(preloaded, info)) {
      projectWorkflowSnapshot = projectWorkflowModeMeta(preloaded.snapshot);
      return projectWorkflowSnapshot;
    }
    try {
      var loaded = await request(url);
      projectWorkflowSnapshot = projectWorkflowModeMeta(loaded);
    } catch (_) {
      projectWorkflowSnapshot = null;
    }
    return projectWorkflowSnapshot;
  }
  async function refreshWorkflowModeSnapshot() {
    var primaryP = request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
    var projP = hasPrimaryWorkspaceContext() ? Promise.resolve(null) : loadProjectWorkflowSnapshot();
    var results = await Promise.all([primaryP, projP]);
    var loaded = results[0];
    if (snapshot && loaded) {
      if ("global_workflow_mode" in loaded) snapshot.global_workflow_mode = loaded.global_workflow_mode;
      if ("workspace_workflow_mode" in loaded) snapshot.workspace_workflow_mode = loaded.workspace_workflow_mode;
      if ("modes" in loaded) snapshot.modes = loaded.modes;
    }
    publishWorkflowModeState();
    return effectiveWorkflowSnapshot();
  }
  function scopeHref(name) {
    if (name === "synced") return "";
    return window.WsShell.settingsScopeHref(name, selection, projectForWorktree, rememberedProject());
  }

  function scopeName(name) {
    return scopes.includes(name) ? tr(scopeLabels[name]) : name;
  }

  function contextMissing(name) {
    if (name !== "repo" && name !== "session") return false;
    if (snapshot && snapshot.entries.length) {
      return snapshot.entries[0].layers.some(function (layer) {
        return layer.scope === name && layer.status === "context_missing";
      });
    }
    return name === "repo" ? !selection.context.worktree : !selection.context.session;
  }

  function svgIcon(name) {
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "i");
    svg.setAttribute("aria-hidden", "true");
    var use = document.createElementNS("http://www.w3.org/2000/svg", "use");
    use.setAttribute("href", "#" + name);
    svg.append(use);
    return svg;
  }

  function scopeButton(name) {
    var active = name === scope, planned = name === "synced";
    var href = scopeHref(name);
    var cls = "prec-node" + (planned ? " synced" : "") + (active ? " active " + name + "-mode" : "");
    var node = button(cls, scopeName(name), function () { navigate(scopeHref(name)); });
    node.dataset.settingsScope = name;
    node.setAttribute("aria-current", active ? "page" : "false");
    node.disabled = !href;
    if (planned) node.title = tr("js.settings.sync.planned");
    else if (contextMissing(name)) node.title = tr("js.settings.context_missing") + (!href ? " · " + tr("js.settings.target_required") : "");
    else if (!href) node.title = tr("js.settings.target_required");
    if (planned || contextMissing(name)) {
      node.append(el("span", "sub", planned ? tr("js.settings.sync.planned") : tr("js.settings.context_missing_short")));
    }
    return node;
  }

  function renderHeader() {
    var display = view.querySelector("[data-settings-target-display]");
    var machineActive = isMachineSection(activeSection);
    view.classList.toggle("account-active", machineActive);
    view.classList.toggle("appearance-active", activeSection === "appearance");
    display.className = "scope-target-pill" + (machineActive ? " scope-machine" : scopes.includes(scope) ? " scope-" + scope : "");
    var label = display.querySelector("span");
    var machine = display.querySelector(".i");
    label.textContent = machineActive ? tr("js.settings.account.machine_target") : scopeName(scope);
    if (machineActive && !machine) display.prepend(svgIcon("i-hosted"));
    if (!machineActive && machine) machine.remove();
    var path = display.querySelector("code");
    path.textContent = machineActive ? "" : snapshot && snapshot.path || (scope === "session" ? selection.target : "");
    path.title = path.textContent;
    path.hidden = !path.textContent;
    var strip = view.querySelector("[data-settings-precedence]");
    var filters = search.closest(".filter-bar");
    if (filters) filters.hidden = machineActive;
    strip.hidden = machineActive;
    if (machineActive) {
      strip.replaceChildren();
      return;
    }
    strip.replaceChildren(el("strong", "prec-lbl", tr("js.settings.precedence")));
    scopes.forEach(function (name, i) {
      if (i) {
        var arrow = el("span", "prec-arrow", "→");
        arrow.setAttribute("aria-hidden", "true");
        strip.append(arrow);
      }
      strip.append(scopeButton(name));
    });
    strip.append(el("span", "prec-hint", tr("js.settings.precedence_hint")));
  }

  function specFor(key) {
    return specs.get(key) || families.find(function (spec) { return key.startsWith(spec.key.slice(0, -1)); });
  }

  function enabledWhenMet(spec) {
    if (!spec || !spec.enabled_when) return true;
    var controller = snapshot && snapshot.entries && snapshot.entries.find(function (item) {
      return item.key === spec.enabled_when.key;
    });
    return !!controller && controller.value === spec.enabled_when.equals;
  }

  function baseEditable(entry) {
    if (isCompanionSection(activeSection)) {
      return entry.editable || entry.disabled_reason === "global_only" || entry.disabled_reason === "builtin_read_only" || entry.disabled_reason === "repo_read_only";
    }
    if (scope === "repo") {
      return entry.editable && !!extension.editable && extension.editable(entry, selection) === true;
    }
    return entry.editable;
  }

  function editable(entry, spec) {
    if (spec.control === "profile" || (!isCompanionSection(activeSection) && scope === "builtin")) return false;
    return baseEditable(entry) && enabledWhenMet(spec);
  }

  function sectionName(name) { return tr(sectionLabels[name]); }

  function shownValue(value, key) {
    if (key === "workflow.mode" && typeof value === "string" && window.WsWorkflowModeUI && typeof window.WsWorkflowModeUI.localizedModeTitle === "function") {
      return window.WsWorkflowModeUI.localizedModeTitle(effectiveWorkflowSnapshot(), tr, value);
    }
    var choiceKey = key && typeof value === "string" && wsSettingsChoiceLabels[key] && wsSettingsChoiceLabels[key][value];
    if (key === "dashboard.companion_stage_scene") choiceKey = window.WsSettingsCompanion?.stageSceneLabels?.[value];
    if (key === "dashboard.companion_stage_scene_quality") choiceKey = window.WsSettingsCompanion?.stageSceneQualityLabels?.[value];
    if (key === "dashboard.companion_stage_scene_tod") choiceKey = window.WsSettingsCompanion?.stageSceneTodLabels?.[value];
    if (key === "dashboard.companion_stage_scene_view") choiceKey = window.WsCompanionScenes?.viewLabelKey(value);
    if (key === "dashboard.companion_window_mode") choiceKey = window.WsSettingsCompanion?.windowModeLabels?.[value];
    if (choiceKey) return tr(choiceKey);
    if (value === null || value === undefined || value === "") return tr("js.settings.empty_value");
    if (typeof value === "object") {
      if ("backend" in value || "model" in value || "effort" in value) {
        return [value.backend, value.provider, value.model, value.effort].filter(Boolean).join(" · ") || tr("js.settings.empty_value");
      }
      return JSON.stringify(value);
    }
    if (value === true || value === "on") return tr("js.settings.on");
    if (value === false || value === "off") return tr("js.settings.off");
    return String(value);
  }

  async function request(path, body) {
    var opts = {credentials: "same-origin", cache: "no-store"};
    if (body) Object.assign(opts, {
      method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(Object.assign({}, body, {section: undefined}))
    });
    var response = await fetch(path, opts), result;
    try { result = await response.json(); } catch (error) { /* Older daemons send a plain 404. */ }
    if (response.ok && result) return result;
    var err = new Error();
    err.code = result && result.error && result.error.code ||
      (response.status === 404 ? "upgrade_required" : "config_error");
    throw err;
  }

  function sectionVisible(name) {
    return name === "account" ? !!account : name === "voice" ? !!voice : name === "extensions" ? !!extensionsPanel : true;
  }

  var moduleCtx = {
    el, button, append, svgIcon, tr, request, navigate, scopeHref, scopeName, sectionName,
    workspaceName, globalContextWorktree,
    shownValue, enabledWhenMet, baseEditable, editable, matches, sectionEntries, isCompanionSection,
    renderCounts, renderContent, syncAccountRemedy, openTransfer, specFor, selectSection,
    visible: sectionVisible, callerState: {},
    extraSearchEntries: function () {
      var entries = window.WsSettingsAppearance && typeof window.WsSettingsAppearance.searchEntries === "function"
        ? window.WsSettingsAppearance.searchEntries(tr)
        : [];
      // Weather and ShaderPack dev folders live in the Scenery section.
      if (window.WsSettingsAppearanceWeather) entries = entries.concat(window.WsSettingsAppearanceWeather.searchEntries(tr));
      if (window.WsSettingsAppearanceShaderDev) entries = entries.concat(window.WsSettingsAppearanceShaderDev.searchEntries(tr));
      return entries;
    },
    view, search, catalog, content, buckets, warnings, openLayers, extension, preferences,
    adapters, scopes, filterLabels, sectionNotes,
    getScope: () => scope, getSelection: () => selection, getSnapshot: () => snapshot,
    getEffectiveWorkflowSnapshot: () => effectiveWorkflowSnapshot(),
    refreshWorkflowModeSnapshot,
    getActiveSection: () => activeSection, getAccount: () => account, getFilter: () => filter,
    getPreferenceEditor: () => preferenceEditor, getFocusedTierProvider: () => focusedTierProvider,
    setFocusedTierProvider: v => { focusedTierProvider = v; },
    setAdapter: v => { adapter = v; adapterTouched = true; },
    setCompactionRole: v => { compactionRole = v; }
  };
  var rows = window.WsSettingsRows.create(moduleCtx);
  moduleCtx.rows = rows;
  var tierMatrix = window.WsSettingsTierMatrix.create(moduleCtx);
  moduleCtx.tierMatrix = tierMatrix;
  var searchUI = window.WsSettingsSearch.create(moduleCtx);
  appearancePanel = window.WsSettingsAppearance && typeof window.WsSettingsAppearance.create === "function"
    ? window.WsSettingsAppearance.create({
      el, button, append, tr, view,
      setBadgeStyle: function (value) {
        window.WsBadgeStyle.save(value);
        send("badge-style", {badgeStyle: value});
      },
      getSnapshot: function () { return snapshot; },
      getScope: function () { return scope; },
      getSelection: function () { return selection; },
      getFailure: function () { return failure; },
      getRows: function () { return rows; },
      specFor: specFor,
      editable: editable
    })
    : null;

  function accountLink(label, action) {
    return append(button("account-link", tr(label), action), svgIcon("l-chevron-right"));
  }

  function selectSection(name, provider) {
    if (name === "profiles") name = "execution";
    if (name === "account" && provider === "voice") { name = "voice"; provider = ""; }
    if (!sectionVisible(name)) return;
    if (searchUI.query()) searchUI.clear(true);
    var wasAccount = activeSection === "account", wasVoice = activeSection === "voice";
    var wasAuth = wasAccount || wasVoice, wasMachine = isMachineSection(activeSection);
    var goingToAccount = name === "account", goingToVoice = name === "voice";
    var goingToAuth = goingToAccount || goingToVoice, goingToMachine = isMachineSection(name);
    if (wasAccount && !goingToAccount && account) account.closeEditors();
    if (wasVoice && !goingToVoice && voice) voice.closeEditors();
    if (activeSection === "appearance" && name !== "appearance" && appearancePanel) appearancePanel.closeDropdowns();
    if (!wasAuth && goingToAuth && account) { account.refreshStatus(); account.ensureEndpoints(true); }
    activeSection = name;
    view.classList.toggle("appearance-active", name === "appearance");
    window.WsShell.settingsSelect(selection, name, send);
    if (name !== "tiers") focusedTierProvider = "";
    view.querySelectorAll("[data-settings-section]").forEach(function (item) {
      item.setAttribute("aria-current", String(item.dataset.settingsSection === name));
    });
    if (wasMachine !== goingToMachine) renderHeader();
    probeCompanionAttention();
    renderContent();
    content.scrollTop = 0;
    if (goingToAccount && provider && account) account.focus(provider);
    if (goingToVoice && provider && voice) voice.focus(provider);
  }

  function showTierRouting() {
    search.value = "";
    filter = "all";
    view.querySelector("[data-settings-filters]").querySelectorAll("button").forEach(function (node, i) {
      node.setAttribute("aria-pressed", String(i === 0));
    });
    selectSection("tier_routing");
  }

  function showTiers(provider) {
    focusedTierProvider = provider;
    search.value = "";
    filter = "all";
    view.querySelector("[data-settings-filters]").querySelectorAll("button").forEach(function (node, i) {
      node.setAttribute("aria-pressed", String(i === 0));
    });
    buckets.set("agents.tier", "werk");
    selectSection("tiers");
    var row = content.querySelector("tr.account-focus");
    var tab = content.querySelector("[data-bucket-key='agents.tier'][data-settings-bucket='werk']");
    var destination = row || tab;
    if (destination) {
      destination.focus({preventScroll: true});
      destination.scrollIntoView({block: "nearest"});
    }
  }

  function syncAccountRemedy(remedy) {
    var provider = remedy.dataset.accountTierProvider;
    var issue = provider ? account.providerIssue(provider) : "";
    remedy.hidden = !issue;
    if (remedy.firstChild?.textContent === issue || (!issue && !remedy.firstChild)) return;
    remedy.replaceChildren();
    if (issue) remedy.append(el("span", "", issue), " ",
      accountLink("js.settings.account.manage", function () { selectSection("account", provider); }));
  }

  function matches(entry, spec) { return searchUI.matches(entry, spec); }

  function sectionEntries(name) {
    if (name === "appearance") return [];
    var sceneryKeys = window.WsSettingsCompanion && window.WsSettingsCompanion.sceneryKeys || [];
    if (name === "scenery") {
      return snapshot ? snapshot.entries.filter(function (entry) { return sceneryKeys.includes(entry.key); }) : [];
    }
    var target = name === "companion_avatars" || name === "companion_soul" ? "companion" : name;
    return snapshot ? snapshot.entries.filter(function (entry) {
      var spec = specFor(entry.key);
      if (target === "companion" && sceneryKeys.includes(entry.key)) return false;
      return spec && !spec.surface && (target === "adapters" ? adapters.includes(spec.section) : spec.section === target);
    }) : [];
  }

  // Weather rows stay catalog section "appearance" (T0 catalog); the Scenery
  // panel owns them, so they count there rather than under Appearance.
  function isWeatherKey(key) { return key.startsWith("dashboard.weather_"); }

  function renderCounts() {
    var n = snapshot ? snapshot.entries.filter(function (entry) { return rows.selected(entry) !== undefined; }).length : 0;
    count.textContent = snapshot ? tr("js.settings.override_count", n) : "";
    renderAccountCount();
    renderCompanionSoulCount();
    for (var node of view.querySelectorAll("[data-settings-section]")) {
      var sec = node.dataset.settingsSection;
      if (isMachineSection(sec) && sec !== "scenery") continue;
      var counted = sec === "scenery"
        ? (snapshot ? snapshot.entries.filter(function (entry) { return isWeatherKey(entry.key); }).concat(sectionEntries("scenery")) : [])
        : sec === "appearance"
        ? (snapshot ? snapshot.entries.filter(function (entry) {
          var spec = specFor(entry.key);
          return spec && !spec.surface && spec.section === "appearance" && !isWeatherKey(entry.key);
        }) : [])
        : sectionEntries(sec);
      var total = counted.filter(function (entry) { return rows.selected(entry) !== undefined; }).length;
      node.querySelector(".cnt").textContent = total || "";
      node.querySelector(".dot").classList.toggle("none", !total);
    }
  }

  function companionLevel() {
    var find = function (key) { return snapshot && snapshot.entries.find(function (e) { return e.key === key; }); };
    var level = find("dashboard.companion_level");
    if (level && ["off", "messenger", "avatar"].includes(level.value)) return level.value;
    var enabled = find("dashboard.companion_enabled");
    return enabled && (enabled.value === true || enabled.value === "true") ? "avatar" : "off";
  }

  function probeCompanionAttention() {
    if (companionLevel() !== "off" && window.WsSettingsCompanion && typeof window.WsSettingsCompanion.refreshAttention === "function") {
      window.WsSettingsCompanion.refreshAttention(renderCompanionSoulCount);
    }
  }

  function renderCompanionSoulCount() {
    var node = view.querySelector("[data-settings-section='companion_soul']");
    if (!node) return;
    var total = window.WsSettingsCompanion && typeof window.WsSettingsCompanion.attention === "function" ? window.WsSettingsCompanion.attention() : 0;
    node.querySelector(".cnt").textContent = total || "";
    node.querySelector(".dot").classList.toggle("none", !total);
  }

  function renderAccountCount() {
    if (!account) return;
    var node = view.querySelector("[data-settings-section='account']");
    if (!node) return;
    var total = account.attention();
    node.querySelector(".cnt").textContent = total || "";
    node.querySelector(".dot").classList.toggle("none", !total);
  }

  function renderSections() {
    var nav = view.querySelector("[data-settings-sections]");
    nav.replaceChildren(...window.WsSettingsNav.render({
      el, button, append, tr, sectionName, active: activeSection, select: selectSection, visible: sectionVisible
    }));
    var bar = view.querySelector("[data-settings-filters]");
    bar.replaceChildren(...Object.keys(filterLabels).map(function (name) {
      var node = button("fchip", tr(filterLabels[name]), function () {
        filter = name;
        for (var item of bar.children) item.setAttribute("aria-pressed", String(item === node));
        renderContent();
      });
      node.setAttribute("aria-pressed", String(name === filter));
      return node;
    }));
    renderCounts();
  }

  var legacyNoticeModule = null;
  var legacyNoticeHost = view.querySelector("[data-settings-legacy-notice]");
  var harnessInstructionsModule = null;
  var harnessInstructionsHandle = null;
  function teardownHarnessInstructions() {
    if (harnessInstructionsHandle) {
      harnessInstructionsHandle.destroy();
      harnessInstructionsHandle = null;
    }
  }
  function refreshHarnessInstructionsAfterTransfer() {
    return harnessInstructionsHandle ? harnessInstructionsHandle.refresh(true) : false;
  }
  async function reloadSnapshot() {
    var loaded = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
    if (!Array.isArray(loaded.entries)) throw new Error();
    snapshot = loaded;
    selection = {scope: loaded.scope, target: loaded.target, context: loaded.context, section: activeSection};
    scope = selection.scope;
    await loadProjectWorkflowSnapshot();
    publishWorkflowModeState();
    if (adapterPolicy && loaded.scope === "global" && typeof adapterPolicy.applySnapshot === "function") adapterPolicy.applySnapshot(loaded);
    renderHeader();
    renderLegacyNotice();
    renderCounts();
    renderContent();
  }
  function renderLegacyNotice() {
    if (!legacyNoticeHost) return;
    if (scope !== "project" || !snapshot || !snapshot.legacy_copy) {
      legacyNoticeHost.hidden = true;
      legacyNoticeHost.replaceChildren();
      return;
    }
    var url = view.dataset.settingsLegacyNoticeModule;
    if (!url) return;
    var snap = snapshot, sel = selection;
    Promise.resolve(legacyNoticeModule || import(url)).then(function (mod) {
      legacyNoticeModule = mod;
      if (snapshot !== snap) return;
      mod.renderLegacyCopyNotice({
        host: legacyNoticeHost, legacyCopy: snap.legacy_copy, scope: scope, selection: sel,
        tr: tr, request: request, statusText: rows.statusText, onResolved: reloadSnapshot
      });
    }).catch(function () {});
  }

  function renderContent() {
    tierMatrix.dispose();
    if (activeSection !== "extensions" && extensionsPanel && typeof extensionsPanel.teardownPanels === "function") {
      extensionsPanel.teardownPanels();
    }
    if (activeSection !== "appearance" && appearancePanel && typeof appearancePanel.closeDropdowns === "function") {
      appearancePanel.closeDropdowns();
    }
    if (searchUI.query()) {
      preferenceEditor = null;
      teardownHarnessInstructions();
      searchUI.renderResults();
      return;
    }
    searchUI.syncNav();
    if (activeSection === "appearance" && appearancePanel) {
      if (!appearancePanel.element.isConnected) {
        preferenceEditor = null;
        teardownHarnessInstructions();
        content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("appearance")),
          el("p", "", tr(sectionNotes.appearance))), appearancePanel.element);
      }
      appearancePanel.sync();
      searchUI.reapplyJump();
      return;
    }
    if (activeSection === "account") {
      if (!account.panel.isConnected) {
        preferenceEditor = null;
        teardownHarnessInstructions();
        content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("account")),
          el("p", "", tr(sectionNotes.account))), account.panel);
      }
      account.ensureEndpoints();
      return;
    }
    if (activeSection === "voice" && voice && voicePanel) {
      if (!voicePanel.isConnected) {
        preferenceEditor = null;
        teardownHarnessInstructions();
        content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("voice")),
          el("p", "", tr(sectionNotes.voice))), voicePanel);
      }
      if (account) account.ensureEndpoints();
      return;
    }
    if (activeSection === "extensions" && extensionsPanel) {
      if (!extensionsPanel.element.isConnected) {
        preferenceEditor = null;
        teardownHarnessInstructions();
        content.replaceChildren(append(el("header", "sec-head"), el("h2", "", sectionName("extensions")),
          el("p", "", tr(sectionNotes.extensions))), extensionsPanel.element);
        extensionsPanel.refresh();
      }
      return;
    }
    preferenceEditor = null;
    teardownHarnessInstructions();
    content.replaceChildren();
    if (!snapshot) {
      var note = el("p", "info-note", failure ? rows.statusText(failure) : tr("js.settings.loading"));
      note.setAttribute("role", failure ? "alert" : "status");
      content.append(note);
      return;
    }
    if (!isCompanionSection(activeSection)) {
      if (scope === "project") content.append(el("p", "info-note", tr("js.settings.project_path")));
      if (scope === "repo" || scope === "builtin") {
        var banner = scope + "-banner";
        var left = el("div", banner + "-left");
        left.append(
          append(el("div", banner + "-title"), svgIcon("i-lock"), el("b", "", tr(scope === "repo" ? "js.settings.repo_title" : "js.settings.builtin_title"))),
          el("span", banner + "-desc", tr(scope === "builtin" ? "js.settings.builtin_description" : extension.editable ? "js.settings.repo_proposal_description" : "js.settings.repo_description"))
        );
        content.append(append(el("div", banner), left));
      }
    }
    var heading = append(el("header", "sec-head"), el("h2", "", sectionName(activeSection)),
      el("p", "", tr(sectionNotes[activeSection])));
    if (activeSection === "workflow" && scope === "global") content.append(window.WsSettingsNav.syncCard(moduleCtx));
    content.append(heading);
    if (activeSection === "appearance") return;
    if (activeSection === "tiers" && account) content.append(append(el("p", "info-note account-tier-note"),
      tr("js.settings.account.tiers_note"), " ", accountLink("js.settings.account.manage", function () { selectSection("account"); })));
    if (activeSection === "tier_routing") {
      var aliasesBanner = tierMatrix.tierAliasesBanner();
      if (aliasesBanner) content.append(aliasesBanner);
    }
    if (activeSection === "adapters") {
      if (!adapterTouched) {
        var sessionAdapter = window.WsSettingsRows.sessionHarness(snapshot);
        adapter = adapters.includes(requestedProvider) ? requestedProvider :
          (["claude", "agy"].includes(sessionAdapter) ? sessionAdapter : "claude");
      }
      if (adapterPolicy) {
        adapterPolicy.sync();
        content.append(adapterPolicy.element);
      }
      var tabs = append(el("div", "subtabs"), ...adapters.map(function (name) {
        var tab = button("subtab", sectionName(name), function () {
          adapterTouched = true;
          adapter = name;
          renderContent();
          content.querySelector(".subtab[aria-pressed=true]").focus();
        });
        tab.setAttribute("aria-pressed", String(adapter === name));
        var size = catalog.filter(function (spec) { return spec.section === name && !spec.surface; }).length;
        return append(tab, el("span", "scnt", size));
      }));
      content.append(tabs);
    }
    var entries = sectionEntries(activeSection);
    if (activeSection === "compaction") {
      var compaction = entries.filter(function (entry) { return entry.key.startsWith("compaction."); });
      content.append(append(el("div", "info-note compaction-buckets"), el("span", "", tr("js.settings.compaction_precedence")),
        rows.bucketPicker("compaction", compaction, "seg bucket-seg")));
    }
    var byKey = new Map();
    for (var entry of entries) {
      if (!byKey.has(entry.key)) byKey.set(entry.key, []);
      byKey.get(entry.key).push(entry);
    }
    var list = el("div", "klist");
    if (isCompanionSection(activeSection) && window.WsSettingsCompanion) {
      var companionPanel = window.WsSettingsCompanion.render({
        section: activeSection,
        el: el, button: button, append: append, svgIcon: svgIcon, tr: tr,
        scope: "global", entries: entries, specFor: specFor,
        selectSection: selectSection,
        getSnapshot: function () { return snapshot; },
        getRows: function () { return rows; },
        matches: function () { return true; }, editable: editable, selected: rows.selectedGlobal,
        filter: "all", searchTerm: "",
        renderRow: rows.renderRow,
        renderKeyProvenance: rows.renderKeyProvenance,
        submitConfig: rows.submitConfig,
        rerender: renderContent,
        onAttentionChange: renderCompanionSoulCount,
        notifyPacksChanged: function () { send("companion-packs-changed", {}); },
        notifyStageAction: function (action) { send("companion-stage-action", { action: action }); }
      });
      if (companionPanel) list.append(companionPanel);
      content.append(list.children.length ? list : el("p", "info-note", tr("js.settings.no_results")));
      searchUI.reapplyJump();
      return;
    }
    if (activeSection === "prompts" && preferences) {
      preferenceEditor = preferences.render({
        selection, entries: () => sectionEntries("prompts"),
        matches: entry => matches(entry, specFor(entry.key)),
        unfiltered: filter === "all" && !search.value.trim(),
        targetFor: rows.preferenceTarget, scopeName, scopeHref, navigate, submit: rows.changePreferences, statusText: rows.statusText,
        pending: entry => extension.hasDraft(entry, selection),
        drafts: () => extension.operations(selection),
        discard: entry => extension.discard(entry, selection)
      });
      if (preferenceEditor) list.append(preferenceEditor.card);
    }
    if (activeSection === "prompts") {
      var showHarnessInstructions = filter === "all" ||
        (filter === "editable" && scope === "global") ||
        (filter === "overridden" && entries.some(function (entry) {
          return entry.key.startsWith("agent.harness_instructions.") && rows.selected(entry) !== undefined;
        }));
      if (showHarnessInstructions) {
        var hiCard = el("section", "settings-harness-instructions");
        hiCard.dataset.settingsPromptCard = "agent.harness_instructions.*";
        hiCard.dataset.configKey = "agent.harness_instructions.*";
        hiCard.append(el("p", "hi-status-note", tr("js.settings.harness_instructions.loading")));
        list.append(hiCard);
        var hiUrl = view.dataset.settingsHarnessInstructionsModule;
        if (hiUrl) {
          var hiScope = scope;
          Promise.resolve(harnessInstructionsModule || import(hiUrl)).then(function (mod) {
            harnessInstructionsModule = mod;
            if (!hiCard.isConnected) return;
            teardownHarnessInstructions();
            harnessInstructionsHandle = mod.mountHarnessInstructionsSettings({
              host: hiCard,
              scope: hiScope,
              tr: tr,
              request: request,
              statusText: rows.statusText,
              onEditGlobal: function () {
                var href = scopeHref("global");
                navigate(href + (href.includes("?") ? "&" : "?") + "prompt=" + encodeURIComponent("agent.harness_instructions.*"));
              },
              onChanged: function () {
                void request("/api/config/snapshot" + (query.size ? "?" + query.toString() : "")).then(function (loaded) {
                  if (!Array.isArray(loaded.entries)) return;
                  snapshot = loaded;
                  renderCounts();
                  if (extension.onMutate) {
                    extension.onMutate({
                      section: activeSection,
                      list: content.querySelector(".klist"),
                      entries: sectionEntries(activeSection),
                      bucketState: rows.bucketState,
                      bucketTitle: rows.bucketTitle
                    });
                  }
                }).catch(function () {});
              }
            });
          }).catch(function () {
            if (!hiCard.isConnected) return;
            var err = el("p", "hi-status-note err", tr("js.settings.harness_instructions.load_failed"));
            err.setAttribute("role", "alert");
            hiCard.replaceChildren(err);
          });
        }
      }
    }
    var grouper = searchUI.createGrouper(list);
    var cmpMounted = false;
    for (var spec of catalog) {
      if (spec.section !== (activeSection === "adapters" ? adapter : activeSection)) continue;
      if (spec.control === "harness_instructions") continue;
      for (var [key, listRows] of byKey) {
        if (specFor(key) !== spec) continue;
        if (preferences && preferences.replaces(key, listRows)) continue;
        if (activeSection === "compaction" && compactionThresholdKeys.includes(key) && window.WsCompactionWidget) {
          if (!cmpMounted) {
            cmpMounted = true;
            var cmp = window.WsSettingsNav.buildCompactionWidget(moduleCtx, compaction, byKey, compactionRole);
            if (cmp) grouper.add(spec, cmp, "block");
          }
          continue;
        }
        if (spec.control === "tier") {
          if (listRows.some(function (entry) { return matches(entry, spec); })) {
            grouper.add(spec, tierMatrix.renderTier(listRows, spec), "block");
          }
          continue;
        }
        var groupKey = activeSection === "compaction" ? "compaction" : key;
        var bucket = rows.activeBucket(groupKey, activeSection === "compaction" ? compaction : listRows);
        var selectedRow = listRows.find(function (entry) { return entry.selectors.harness === bucket; });
        if (selectedRow && matches(selectedRow, spec)) {
          if (spec.control === "tier_routing" && window.WsSettingsTierRouting) {
            grouper.add(spec, tierMatrix.tierRoutingRow(selectedRow, spec), "block");
          } else if (spec.control === "profile" || spec.control === "prompt") {
            grouper.add(spec, rows.renderRow(selectedRow, spec), "block");
          } else {
            grouper.add(spec, rows.renderRow(selectedRow, spec), "row");
            if (key === "agent.worker_supervisor") {
              grouper.add(spec, append(el("div", "info-note"), accountLink("js.settings.supervisor.tier_routing", showTierRouting), el("span", "", " " + tr("js.settings.supervisor.stages"))), "note");
            }
          }
        }
      }
    }
    if (extension.afterRender) extension.afterRender({section: activeSection, list, entries, bucketState: rows.bucketState, bucketTitle: rows.bucketTitle});
    content.append(list.children.length ? list : el("p", "info-note", tr("js.settings.no_results")));
  }

  var transferModule;
  var transferLoading = false;
  var transferDraftSelector = "input, textarea, select, .tg, .settings-choice";
  var transferDraftInputs = new WeakSet();
  content.addEventListener("input", function (event) {
    if (event.target.matches(transferDraftSelector)) transferDraftInputs.add(event.target);
  });
  async function refreshAfterTransfer() {
    var cards = Array.from(content.querySelectorAll("[data-tier-routing]"));
    var graphConflicts = await Promise.all(cards.map(function (card) {
      var inputDraft = Array.from(card.querySelectorAll(transferDraftSelector)).some(function (input) { return transferDraftInputs.has(input); });
      return card.wsRefreshAfterTransfer ? card.wsRefreshAfterTransfer(inputDraft) : false;
    }));
    var projInfo = typeof transferProjectInfo === "function" ? transferProjectInfo() : {target: selection.scope === "project" ? selection.target : "", worktree: selection.context.worktree || ""};
    var refreshScopes = ["global"].concat(projInfo.target || selection.context.worktree ? ["project"] : []);
    var loadedEntries = await Promise.all(refreshScopes.map(function (targetScope) {
      var params = new URLSearchParams({scope: targetScope});
      if (targetScope === "project" && projInfo.target) params.set("target", projInfo.target);
      var wt = selection.context.worktree || (targetScope === "global" ? "" : projInfo.worktree);
      if (wt) params.set("worktree", wt);
      var sess = selection.context.session && wt === selection.context.worktree ? selection.context.session : "";
      if (sess) params.set("session", sess);
      return request("/api/config/snapshot?" + params).then(function (item) {
        return {
          scope: targetScope,
          target: targetScope === "project" ? (projInfo.target || "") : "",
          worktree: wt || "",
          session: sess,
          snapshot: item
        };
      });
    }));
    var hiDraftConflict = typeof refreshHarnessInstructionsAfterTransfer === "function" ? await refreshHarnessInstructionsAfterTransfer() : false;
    var drafts = hiDraftConflict || graphConflicts.some(Boolean) ||
      Array.from(content.querySelectorAll(transferDraftSelector)).some(function (input) { return transferDraftInputs.has(input); }) ||
      !!(extension.operations && extension.operations(selection).length);
    var currentEntry = loadedEntries.find(function (entry) { return entry.snapshot && entry.snapshot.scope === scope; });
    var current = currentEntry ? currentEntry.snapshot : null;
    if (!current) {
      current = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
    }
    snapshot = current;
    var preloadedProject = loadedEntries.find(function (entry) { return entry.scope === "project"; }) || null;
    await loadProjectWorkflowSnapshot(workflowContextInfo(projInfo), undefined, preloadedProject);
    publishWorkflowModeState();
    if (typeof renderLegacyNotice === "function") renderLegacyNotice();
    renderCounts();
    if (!drafts) renderContent();
    var notice = view.querySelector("[data-settings-transfer-notice]");
    if (!notice) {
      notice = el("p", "settings-transfer-notice");
      notice.dataset.settingsTransferNotice = "1";
      notice.setAttribute("role", "status");
      view.querySelector(".shd").append(notice);
    }
    notice.hidden = !drafts;
    notice.textContent = drafts ? tr("js.settings.transfer.draft_conflict") : "";
    return drafts;
  }
  async function openTransfer(mode, initialCategories, trigger) {
    if (transferLoading) return;
    transferLoading = true;
    try {
      var url = view.dataset.settingsTransferModule;
      if (!url) throw new Error();
      transferModule = transferModule || await import(url);
      var projInfo = transferProjectInfo();
      var wt = selection.context.worktree || projInfo.worktree || "";
      await transferModule.openSettingsTransfer({
        mode: mode,
        selection: {scope: scope === "project" ? "project" : "global", target: scope === "project" ? (selection.target || projInfo.target) : "",
          context: {worktree: wt, session: wt === selection.context.worktree ? (selection.context.session || "") : ""}},
        projectTarget: projInfo.target || "",
        initialCategories: initialCategories, trigger: trigger,
        onApplied: refreshAfterTransfer
      });
    } catch (error) {
      failure = "config_error";
      var notice = view.querySelector("[data-settings-transfer-notice]");
      if (!notice) {
        notice = el("p", "settings-transfer-notice");
        notice.dataset.settingsTransferNotice = "1";
        notice.setAttribute("role", "alert");
        view.querySelector(".shd").append(notice);
      }
      notice.hidden = false;
      notice.textContent = tr("js.settings.transfer.error");
    } finally { transferLoading = false; }
  }
  view.querySelectorAll("[data-settings-transfer]").forEach(function (control) {
    control.addEventListener("click", function () { openTransfer(control.dataset.settingsTransfer, undefined, control); });
  });

  content.addEventListener("change", function (event) {
    if (event.target && event.target.matches && event.target.matches(transferDraftSelector)) transferDraftInputs.add(event.target);
  });
  function hasUnsavedDrafts() {
    return Boolean(harnessInstructionsHandle && harnessInstructionsHandle.hasDrafts()) ||
      Array.from(content.querySelectorAll(transferDraftSelector)).some(function (input) { return transferDraftInputs.has(input); }) ||
      Array.from(content.querySelectorAll(".save-btn")).some(function (btn) { return !btn.disabled; }) ||
      !!(extension.operations && extension.operations(selection).length);
  }
  var companionRefreshing = true, companionPending = false;
  async function syncCompanion() {
    if (companionRefreshing) { companionPending = true; return; }
    companionRefreshing = true;
    try {
      do {
        companionPending = false;
        var loaded = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
        if (Array.isArray(loaded.entries)) {
          snapshot = loaded;
          renderCounts();
          if (isCompanionSection(activeSection) && !hasUnsavedDrafts()) renderContent();
          else if (activeSection === "appearance" && appearancePanel) appearancePanel.sync();
        }
      } while (companionPending);
    } catch (_) { /* Keep the last snapshot on a transient failure. */ }
    finally { companionRefreshing = false; }
  }
  if (window.parent && window.parent !== window) {
    window.parent.document.addEventListener("ws-companion-config", syncCompanion);
    window.addEventListener("pagehide", function () {
      window.parent.document.removeEventListener("ws-companion-config", syncCompanion);
    });
  }

  async function load() {
    renderHeader();
    renderSections();
    renderContent();
    window.addEventListener("pagehide", teardownHarnessInstructions);
    if (extensionsPanel && typeof extensionsPanel.destroy === "function") {
      window.addEventListener("pagehide", function () {
        extensionsPanel.destroy();
      });
    }
    if (appearancePanel && typeof appearancePanel.destroy === "function") {
      window.addEventListener("pagehide", function () {
        appearancePanel.destroy();
      });
    }
    if (window.WsSettingsCompanion && typeof window.WsSettingsCompanion.destroy === "function") {
      window.addEventListener("pagehide", function () {
        window.WsSettingsCompanion.destroy();
      });
    }
    if (account || adapterPolicy) {
      var onAccountChanged = function (event) {
        if (account) account.refreshStatus();
        var detail = event && event.detail;
        if (detail && Array.isArray(detail.disabled_harnesses)) {
          if (adapterPolicy && typeof adapterPolicy.applyDisabledHarnesses === "function") adapterPolicy.applyDisabledHarnesses(detail.disabled_harnesses);
          if (snapshot && Array.isArray(snapshot.entries)) {
            var policyEntry = snapshot.entries.find(function (item) { return item && item.key === "agent.disabled_harnesses"; });
            if (policyEntry) policyEntry.value = detail.disabled_harnesses.join(",");
            renderCounts();
          }
        }
      };
      if (account) account.refreshStatus();
      if (account) window.parent.document.addEventListener("ws-openai-consent", account.refreshStatus);
      window.parent.document.addEventListener("ws-account-changed", onAccountChanged);
      window.addEventListener("pagehide", function () {
        if (account) window.parent.document.removeEventListener("ws-openai-consent", account.refreshStatus);
        window.parent.document.removeEventListener("ws-account-changed", onAccountChanged);
        if (account && typeof account.destroy === "function") account.destroy();
        if (adapterPolicy && typeof adapterPolicy.destroy === "function") adapterPolicy.destroy();
        if (voice && typeof voice.destroy === "function") voice.destroy();
      });
      if (activeSection === "account" && requestedProvider && account) account.focus(requestedProvider);
      if (activeSection === "voice" && voice && requestedProvider) voice.focus(requestedProvider);
    }
    try {
      var loaded = await request("/api/config/snapshot" + (query.size ? "?" + query.toString() : ""));
      if (!Array.isArray(loaded.entries)) throw new Error();
      snapshot = loaded;
      selection = {scope: loaded.scope, target: loaded.target, context: loaded.context, section: activeSection};
      scope = selection.scope;
      var wfInfo = workflowContextInfo();
      var wfUrl = projectWorkflowRequestUrl(wfInfo);
      if (wfUrl) await loadProjectWorkflowSnapshot(wfInfo, wfUrl);
      else { projectWorkflowInfo = wfInfo; projectWorkflowSnapshot = null; }
      publishWorkflowModeState();
    } catch (error) {
      failure = error.code || "config_error";
    }
    probeCompanionAttention();
    renderHeader();
    renderLegacyNotice();
    renderCounts();
    renderContent();
    if (extension.mount && snapshot) extension.mount({
      proposal: view.querySelector("[data-settings-proposal]"), selection, snapshot, rerender: renderContent
    });
  }

  search.addEventListener("input", renderContent);
  syncShell();
  load().finally(function () {
    companionRefreshing = false;
    if (companionPending) syncCompanion();
  });
  document.addEventListener("keydown", function (e) {
    if (e.code !== "Backquote" || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey ||
        e.defaultPrevented || e.repeat || e.isComposing || e.keyCode === 229) return;
    var el = e.target instanceof Element ? e.target : document.activeElement;
    if (el && (el.isContentEditable || (el.closest && el.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), .xterm, .tm-host')))) return;
    e.preventDefault();
    send("key", {key: "locks"});
  });

})();
