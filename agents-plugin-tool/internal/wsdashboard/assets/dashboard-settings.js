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
  var sections = ["account", "http_auth", "voice", "tiers", "tier_routing", "agents", "workflow", "execution", "compaction", "review", "prompts", "appearance", "scenery", "companion", "companion_avatars", "companion_soul", "hosted", "adapters", "extensions", "about"];
  var adapters = ["claude", "agy", "dashboard"];
  // Scenery rides the companion machinery: machine-global scope, no scope or
  // filter chrome, and WsSettingsCompanion.render owns its panel. Its keys are
  // catalog section "companion" or "appearance"; sectionEntries routes them.
  function isCompanionSection(name) {
    return name === "companion" || name === "companion_avatars" || name === "companion_soul" || name === "scenery";
  }
  function isMachineSection(name) {
    return name === "account" || name === "http_auth" || name === "voice" || name === "extensions" || name === "about" || isCompanionSection(name);
  }
  var filterLabels = {all: "js.settings.filter.all", overridden: "js.settings.filter.overridden", shadowed: "js.settings.filter.shadowed", editable: "js.settings.filter.editable"};
  var scopeLabels = {builtin: "js.settings.scope.builtin", synced: "js.settings.scope.synced", global: "js.settings.scope.global", repo: "js.settings.scope.repo", project: "js.settings.scope.project", session: "js.settings.scope.session"};
  var sectionLabels = {
    workflow: "js.settings.section.workflow", appearance: "js.settings.section.appearance", scenery: "js.settings.section.scenery", tiers: "js.settings.section.tiers", agents: "js.settings.section.agents", tier_routing: "js.settings.section.tier_routing",
    account: "js.settings.section.account", voice: "js.settings.section.voice", compaction: "js.settings.section.compaction",
    adapters: "js.settings.section.adapters", extensions: "js.settings.section.extensions", about: "js.settings.section.about", http_auth: "js.settings.section.http_auth", companion: "js.settings.section.companion", companion_avatars: "js.settings.section.companion_avatars",
    companion_soul: "js.settings.section.companion_soul", execution: "js.settings.section.execution", review: "js.settings.section.review", hosted: "js.settings.section.hosted", prompts: "js.settings.section.prompts",
    claude: "js.settings.section.claude", agy: "js.settings.section.agy", dashboard: "js.settings.section.dashboard"
  };
  var sectionNotes = {
    workflow: "js.settings.section_note.workflow", appearance: "js.settings.section_note.appearance", scenery: "js.settings.section_note.scenery", tiers: "js.settings.section_note.tiers", agents: "js.settings.section_note.agents", tier_routing: "js.settings.section_note.tier_routing",
    account: "js.settings.section_note.account", voice: "js.settings.section_note.voice", compaction: "js.settings.section_note.compaction",
    adapters: "js.settings.section_note.adapters", extensions: "js.settings.section_note.extensions", about: "js.settings.section_note.about", http_auth: "js.settings.section_note.http_auth", companion: "js.settings.section_note.companion", companion_avatars: "js.settings.section_note.companion_avatars",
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
  // Both factories observe the boot closure through live bindings, including
  // account/voice modules created after the section helpers are available.
  var state = {
    get scope() { return scope; }, set scope(value) { scope = value; },
    get selection() { return selection; }, set selection(value) { selection = value; },
    get snapshot() { return snapshot; }, set snapshot(value) { snapshot = value; },
    get projectWorkflowSnapshot() { return projectWorkflowSnapshot; }, set projectWorkflowSnapshot(value) { projectWorkflowSnapshot = value; },
    get projectWorkflowInfo() { return projectWorkflowInfo; }, set projectWorkflowInfo(value) { projectWorkflowInfo = value; },
    get failure() { return failure; }, set failure(value) { failure = value; },
    get activeSection() { return activeSection; }, set activeSection(value) { activeSection = value; },
    get adapterTouched() { return adapterTouched; }, set adapterTouched(value) { adapterTouched = value; },
    get adapter() { return adapter; }, set adapter(value) { adapter = value; },
    get filter() { return filter; }, set filter(value) { filter = value; },
    get focusedTierProvider() { return focusedTierProvider; }, set focusedTierProvider(value) { focusedTierProvider = value; },
    get compactionRole() { return compactionRole; }, set compactionRole(value) { compactionRole = value; },
    get preferenceEditor() { return preferenceEditor; }, set preferenceEditor(value) { preferenceEditor = value; },
    get account() { return account; },
    get voice() { return voice; },
    get voicePanel() { return voicePanel; },
    get extensionsPanel() { return extensionsPanel; },
    get aboutPanel() { return aboutPanel; },
    get httpAuthPanel() { return httpAuthPanel; },
    get appearancePanel() { return appearancePanel; }, set appearancePanel(value) { appearancePanel = value; },
    get adapterPolicy() { return adapterPolicy; },
  };
  var shared = {
    state, syncShell, view, query, requestedProvider, scopes, adapters, filterLabels, scopeLabels,
    sectionLabels, sectionNotes, compactionThresholdKeys, buckets, warnings, openLayers, catalog,
    specs, families, extension, preferences, content, search, count, tr, el, button, append, send,
    navigate, workspaceName, globalContextWorktree, projectForWorktree, rememberedProject,
    transferProjectInfo, workflowContextInfo, effectiveWorkflowSnapshot, refreshWorkflowModeSnapshot,
    loadProjectWorkflowSnapshot, publishWorkflowModeState, projectWorkflowRequestUrl,
    isCompanionSection, isMachineSection, renderContent, openTransfer,
  };
  var sectionsUI = window.WsSettingsSections.create(shared);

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
  var aboutPanel = window.WsSettingsAbout && typeof window.WsSettingsAbout.create === "function"
    ? window.WsSettingsAbout.create({el, button, append, tr})
    : null;
  if (!aboutPanel && activeSection === "about") activeSection = "account";
  var httpAuthPanel = window.WsSettingsHTTPAuth && typeof window.WsSettingsHTTPAuth.create === "function"
    ? window.WsSettingsHTTPAuth.create({el, button, tr, svgIcon, selectSection: function (name, provider) { selectSection(name, provider); }})
    : null;
  if (!httpAuthPanel && activeSection === "http_auth") activeSection = "account";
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
  // Mirrors wsredact.Credentials rule for rule, in order (pinned by the shared
  // wsredact/testdata/http_redaction.json parity fixture): a grouped rule masks only its
  // trailing capture group, an ungrouped rule its whole match.
  var dcSettingsRedactRules = [
    /\bgh[pousr]_[A-Za-z0-9]{8,}/g,
    /\bgithub_pat_[A-Za-z0-9_]{8,}/g,
    /\bglpat-[A-Za-z0-9_-]{8,}/g,
    /\bsk-ant-[A-Za-z0-9_-]{8,}/g,
    /\bsk-(?:proj-)?[A-Za-z0-9_-]{20,}/g,
    /\bAIza[0-9A-Za-z_-]{16,}/g,
    /\bauthorization["']?\s*[:=]\s*["']?(?:bearer|basic|token)\s+([^\s"',;]+)/gi,
    /\bprivate[-_]token["']?\s*[:=]\s*(?:"((?:[^"\\]|\\.)+)|'([^']+)|([^\s"',;&]+))/gi,
    /[?&](?:token|login)=([^&#\s"'<>]+)/g,
    /\bBearer\s+([A-Za-z0-9._~+/=-]{8,})/gi,
    /ws_dashboard_(?:localhost|token|screenshot_render)=([^;\s"'<>]+)/g,
    /\bsk-[A-Za-z0-9_-]{16,}/g
  ];
  function dcSettingsRedact(s) {
    var out = String(s || "");
    for (var i = 0; i < dcSettingsRedactRules.length; i++) {
      out = out.replace(dcSettingsRedactRules[i], function (m) {
        var groups = Array.prototype.slice.call(arguments, 1, -2);
        for (var j = 0; j < groups.length; j++) {
          if (groups[j]) return m.slice(0, m.length - groups[j].length) + "[REDACTED]";
        }
        return groups.length ? m : "[REDACTED]";
      });
    }
    return out;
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

  function request() { return sectionsUI.request.apply(null, arguments); }
  function svgIcon() { return sectionsUI.svgIcon.apply(null, arguments); }
  function sectionVisible() { return sectionsUI.sectionVisible.apply(null, arguments); }
  function selectSection() { return sectionsUI.selectSection.apply(null, arguments); }
  function showTiers() { return sectionsUI.showTiers.apply(null, arguments); }
  function renderAccountCount() { return sectionsUI.renderAccountCount.apply(null, arguments); }
  function syncAccountRemedy() { return sectionsUI.syncAccountRemedy.apply(null, arguments); }
  function renderContent() { return renderer.renderContent.apply(null, arguments); }
  function openTransfer() { return renderer.openTransfer.apply(null, arguments); }
  function load() { return renderer.load.apply(null, arguments); }

  var renderer = window.WsSettingsRender.create(shared, sectionsUI);
  sectionsUI.init();
  renderer.start();
  document.addEventListener("keydown", function (e) {
    if (e.code !== "Backquote" || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey ||
        e.defaultPrevented || e.repeat || e.isComposing || e.keyCode === 229) return;
    var el = e.target instanceof Element ? e.target : document.activeElement;
    if (el && (el.isContentEditable || (el.closest && el.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), .xterm, .tm-host')))) return;
    e.preventDefault();
    send("key", {key: "locks"});
  });

})();
