const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");
const { installModelPicker } = require("./testdata/model-picker-fixture.cjs");

function read(name) {
  return fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
}

function readSettingsSource() {
  return ["dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"].map(read).join("\n;\n");
}


function readRowsSource() {
  return ["dashboard-settings-rows-controls.js", "dashboard-settings-rows.js"].map(read).join("\n;\n");
}


function runSettingsCore(ctx) {
  for (const name of ["rows-controls", "rows", "tier-matrix", "nav", "search"]) vm.runInContext(read(`dashboard-settings-${name}.js`), ctx);
}

function readLocale(name) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, "..", "wsi18n", "tables", name + ".json"), "utf8"));
}

const origin = "http://localhost:19544";
const context = vm.createContext({window: {}, URLSearchParams});
vm.runInContext(read("shell.js"), context);
const shell = context.window.WsShell;

const preferenceWindow = {};
vm.runInNewContext(read("dashboard-settings-preferences.js"), {window: preferenceWindow});
const preferences = preferenceWindow.WsSettingsPreferences;
const reviewRules = preferenceWindow.WsSettingsReviewRules;

test("persona.md byte meter counts UTF-8 bytes with and without TextEncoder", () => {
  const samples = ["", "abc", "é", "가", "😀", "가나다😀ab", "a\u{1F468}‍\u{1F469}"];
  for (const withEncoder of [true, false]) {
    const win = { WsSettingsCompanionShared: { state: {} } };
    const sandbox = { window: win };
    if (withEncoder) sandbox.TextEncoder = TextEncoder;
    vm.runInNewContext(read("dashboard-settings-companion-soul.js"), sandbox);
    const soul = win.WsSettingsCompanionSoul;
    assert.equal(soul.PERSONA_LAUNCH_BUDGET_BYTES, 8192);
    for (const s of samples) {
      assert.equal(soul.utf8ByteLength(s), Buffer.byteLength(s), `${withEncoder ? "encoder" : "fallback"}: ${JSON.stringify(s)}`);
    }
    assert.equal(soul.utf8ByteLength("가".repeat(3)), 9, "Korean syllables are 3 B");
    assert.equal(soul.utf8ByteLength("😀😀"), 8, "emoji are 4 B");
  }
});

test("persona.md byte meter matches TextEncoder on lone surrogates in both code paths", () => {
  const samples = [
    "abc", "é", "가", "😀",
    "\uD800", "a\uD800", "\uD800a", "\uD800가", "\uD800\uD800", "\uD800é", "\uD800😀",
    "\uDC00", "a\uDC00b", "\uDC00\uD800", "가􏿿가", "😀\uD83D"
  ];
  const enc = new TextEncoder();
  for (const withEncoder of [true, false]) {
    const win = { WsSettingsCompanionShared: { state: {} } };
    const sandbox = { window: win, TextEncoder: withEncoder ? TextEncoder : undefined };
    vm.runInNewContext(read("dashboard-settings-companion-soul.js"), sandbox);
    const soul = win.WsSettingsCompanionSoul;
    for (const s of samples) {
      assert.equal(soul.utf8ByteLength(s), enc.encode(s).length, `${withEncoder ? "encoder" : "fallback"}: ${JSON.stringify(s)}`);
    }
  }
});

test("preference names follow the config key grammar and reject duplicates", () => {
  const keys = new Set(["preference.in-use"]);
  for (const name of ["default", "0", "1-a_2", "a_", "a--"]) {
    assert.equal(preferences.nameError(name, keys), "", name);
  }
  for (const name of ["_first", "-first", "Upper", "é", "a.b", "a b", "a\n"]) {
    assert.equal(preferences.nameError(name, keys), "name_invalid", name);
  }
  assert.equal(preferences.nameError("", keys), "name_required");
  assert.equal(preferences.nameError("in-use", keys), "name_duplicate");
});

test("preference slots use manual order and distinguish hidden overrides from reset", () => {
  const layer = (scope, value) => ({scope, value, selected: value, present: true});
  const entry = (name, ...layers) => ({key: "preference." + name, selectors: {}, layers});
  const inputs = [
    entry("z", layer("global", "Z")),
    entry("masked", layer("global", "kept text"), layer("repo", "")),
    entry("a", layer("repo", "A")),
    entry("default", layer("global", "Default")),
    entry("a-2", layer("global", "A dash 2")),
    entry("a_1", layer("global", "A underscore 1")),
    entry("unused"),
  ];
  const selection = {scope: "repo"};
  const initial = preferences.slotModel(inputs, selection, [], () => null);
  assert.equal(initial.rows.map(row => row.key.slice(11)).join(" "), "default a a-2 a_1 z masked");
  assert.equal(initial.rows.at(-1).winner.value, "");
  assert.equal(initial.rows.at(-1).masked, "kept text");
  assert.equal(initial.rows[1].resetTo, undefined);
  const key = "preference.masked";
  const hide = preferences.slotOperation(key, "hide");
  const reset = preferences.slotOperation(key, "reset");
  assert.equal(hide.action, "set");
  assert.equal(hide.value, "");
  assert.equal(reset.action, "reset");
  assert(!Object.hasOwn(reset, "value"));
  assert.equal(JSON.stringify(preferences.slotOperation(key, "restore")), JSON.stringify(reset));
  const restored = preferences.slotModel(inputs, selection, [reset], entry => entry.key === key ? reset : null);
  assert.equal(restored.rows.find(row => row.key === key).winner.value, "kept text");
});

test("moving the legacy preference copies its value before resetting its bucket", () => {
  const selections = [{harness: "*"}, {}];
  for (const selectors of selections) {
    const ops = preferences.migrationOperations("legacy", selectors, false);
    assert.deepEqual(JSON.parse(JSON.stringify(ops)), [
      {key: "preference.default", selectors: {}, action: "set", value: "legacy"},
      {key: "prompt.UserPreferenceSection", selectors, action: "reset"}
    ]);
    assert.deepEqual(JSON.parse(JSON.stringify(preferences.migrationOperations("legacy", selectors, true))),
      [JSON.parse(JSON.stringify(ops[1]))]);
  }
  const common = {
    key: "prompt.UserPreferenceSection", selectors: {harness: "*"}, seed: "seed",
    layers: [{scope: "global", bucket: "all", value: "legacy", selected: "legacy", present: true}]
  };
  const state = preferences.slotModel([common], {scope: "global"}, [], () => null);
  assert.equal(state.rows[0].current.value, "legacy");
  assert.equal(state.rows[0].current.legacy, true);
  assert.equal(state.move.copied, false);
  const inherited = preferences.slotModel([common], {scope: "repo"}, [], () => null);
  assert.equal(inherited.rows[0].current.scope, "global");
  assert.equal(inherited.move, undefined);
});

test("review rules editor keeps preferences API intact and handles 5 built-in slots, custom slots, Hide tombstones, Reset/Restore, and preview", () => {
  assert.deepEqual(Object.keys(preferences).sort(),
    ["legacyKey", "migrationOperations", "nameError", "render", "replaces", "slotModel", "slotOperation"]);
  assert.deepEqual(Object.keys(reviewRules).sort(),
    ["nameError", "prefix", "render", "replaces", "slotModel", "slotOperation"]);
  assert.equal(reviewRules.prefix, "review.rules.");
  assert.equal(reviewRules.replaces("review.rules.default_posture"), true);
  assert.equal(reviewRules.replaces("preference.default"), false);
  assert.equal(reviewRules.replaces("prompt.UserPreferenceSection"), false);

  const builtins = [
    ["sweep", "sweep rule"],
    ["sage", "sage rule"],
    ["lenses", "lenses rule"],
    ["high_risk", "high risk rule"],
    ["default_posture", "default posture rule"],
  ];
  const entries = builtins.map(([name, seed]) => ({
    key: "review.rules." + name,
    selectors: {},
    default: seed,
    seed,
    layers: [{scope: "builtin", present: true, value: seed}]
  }));
  const initial = reviewRules.slotModel(entries, {scope: "project"}, [], () => null);
  assert.deepEqual(Array.from(initial.rows, row => row.key.slice("review.rules.".length)),
    ["default_posture", "high_risk", "lenses", "sage", "sweep"]);
  assert.equal(initial.move, undefined);
  for (const row of initial.rows) {
    assert.equal(row.winner.scope, "builtin");
    assert.equal(row.current.value, row.entry.seed);
  }
  assert.equal(reviewRules.nameError("default_posture", initial.keys), "name_duplicate");
  assert.equal(reviewRules.nameError("custom-rule_1", initial.keys), "");
  assert.equal(reviewRules.nameError("Bad", initial.keys), "name_invalid");

  // Hide tombstone masks built-in default; Reset/Restore reveals it again.
  const hideKey = "review.rules.high_risk";
  const hideOp = reviewRules.slotOperation(hideKey, "hide");
  assert.deepEqual(JSON.parse(JSON.stringify(hideOp)), {key: hideKey, selectors: {}, action: "set", value: ""});
  const withHidden = entries.map(entry => entry.key === hideKey
    ? {...entry, layers: [...entry.layers, {scope: "project", present: true, value: "", selected: ""}]}
    : entry);
  const hiddenModel = reviewRules.slotModel(withHidden, {scope: "project"}, [], () => null);
  assert.equal(hiddenModel.rows.at(-1).key, hideKey);
  assert.equal(hiddenModel.rows.at(-1).winner.value, "");
  assert.equal(hiddenModel.rows.at(-1).masked, "high risk rule");
  assert.equal(hiddenModel.rows.at(-1).resetTo.scope, "builtin");
  const resetOp = reviewRules.slotOperation(hideKey, "restore");
  const restoredModel = reviewRules.slotModel(withHidden, {scope: "project"}, [resetOp], e => e.key === hideKey ? resetOp : null);
  const restoredRow = restoredModel.rows.find(row => row.key === hideKey);
  assert.equal(restoredRow.winner.scope, "builtin");
  assert.equal(restoredRow.winner.value, "high risk rule");

  // Render preview lines and empty-fallback hint when every slot is hidden.
  const {doc, win, FakeEvent} = createFakeDOM();
  win.wsT = (key, ...args) => {
    const table = readLocale("en");
    let out = Object.prototype.hasOwnProperty.call(table, key) ? table[key] : key;
    args.forEach((arg, idx) => { out = out.replaceAll(`{${idx}}`, String(arg)); });
    return out;
  };
  const origCreate = doc.createElement.bind(doc);
  doc.createElement = tag => {
    const el = origCreate(tag);
    el.replaceWith = next => {
      const p = el.parentNode;
      if (!p) return;
      p.insertBefore(next, el);
      el.remove();
    };
    Object.defineProperty(el, "firstElementChild", {
      get() { return el.children.find(c => c.tagName) || null; }
    });
    Object.defineProperty(el, "nextElementSibling", {
      get() {
        const p = el.parentNode;
        if (!p) return null;
        const elems = p.children.filter(c => c.tagName);
        const i = elems.indexOf(el);
        return i >= 0 ? elems[i + 1] || null : null;
      }
    });
    return el;
  };
  const renderCtx = {window: win, document: doc, Event: FakeEvent};
  vm.runInNewContext(read("dashboard-settings-preferences.js"), renderCtx);
  const rr = win.WsSettingsReviewRules;
  const renderCard = rows => rr.render({
    selection: {scope: "project"},
    entries: () => rows,
    matches: () => true,
    unfiltered: true,
    targetFor: name => ({scope: name, target: "p1", context: {}}),
    scopeName: name => name,
    scopeHref: () => "",
    navigate: () => {},
    submit: async () => {},
    pending: () => null,
    drafts: () => [],
    discard: () => {},
    statusText: code => code
  });
  const activeView = renderCard(entries);
  assert.equal(activeView.card.dataset.configKey, "review.rules.*");
  assert.equal(activeView.card.querySelector(".preferences-legacy"), null);
  assert.equal(activeView.card.querySelector(".preferences-preview-heading").textContent, "{{.ReviewRules}}");
  const previewParagraphs = activeView.card.querySelectorAll(".preferences-paragraph p");
  assert.equal(previewParagraphs[0].textContent, "- default_posture [scope:builtin]: default posture rule");
  assert.equal(activeView.card.querySelector(".preferences-preview-body .hint").hidden, true);

  const allHidden = entries.map(entry => ({
    ...entry,
    layers: [...entry.layers, {scope: "project", present: true, value: "", selected: ""}]
  }));
  const emptyView = renderCard(allHidden);
  assert.equal(emptyView.card.querySelector(".preferences-preview-body .hint").hidden, false);
  assert.equal(emptyView.card.querySelector(".preferences-preview-body .hint").textContent,
    readLocale("en")["js.settings.review_rules.preview_empty"]);
});

test("companion director labels use key-specific translations and retain translated off", () => {
  const source = readSettingsSource();
  const settingsContext = {document: {querySelector: () => null}};
  vm.runInNewContext(read("dashboard-settings.js"), settingsContext);
  assert.equal(JSON.stringify(settingsContext.wsSettingsChoiceLabels), JSON.stringify({
    "dashboard.companion_messenger_theme": {
      default: "js.settings.key.dashboard.companion_messenger_theme.default",
      butter: "js.settings.key.dashboard.companion_messenger_theme.butter",
      skyline: "js.settings.key.dashboard.companion_messenger_theme.skyline",
      channel: "js.settings.key.dashboard.companion_messenger_theme.channel",
      mint: "js.settings.key.dashboard.companion_messenger_theme.mint",
      forest: "js.settings.key.dashboard.companion_messenger_theme.forest"
    },
    "dashboard.companion_level": {
      off: "js.settings.key.dashboard.companion_level.off",
      messenger: "js.settings.key.dashboard.companion_level.messenger",
      avatar: "js.settings.key.dashboard.companion_level.avatar"
    },
    "dashboard.companion_director": {
      rules: "js.settings.key.dashboard.companion_director.rules",
      agent: "js.settings.key.dashboard.companion_director.agent"
    },
    "prepare.mode": {
      off: "js.controls.prepare.off",
      shadow: "js.controls.prepare.shadow",
      warn: "js.controls.prepare.warn",
      enforce: "js.controls.prepare.enforce"
    }
  }));
  assert.match(readRowsSource(), /shownValue\(choice, entry\.key\)/);
  assert.match(source, /value === false \|\| value === "off"\) return tr\("js\.settings\.off"\)/);
});

test("companion labels are present in every supported locale", () => {
  const locales = ["en", "ko", "ja", "zh-Hans", "zh-Hant", "de", "es", "fr", "it", "pt-BR", "ru"];
  const modeKeys = [
    "js.settings.key.dashboard.companion_director.rules",
    "js.settings.key.dashboard.companion_director.agent"
  ];
  const stageKeys = [
    "js.companion.character",
    "js.companion.return_home",
    "js.companion.hide",
    "js.companion.reload",
    "js.companion.reload_denied",
    "js.companion.reload_failed",
    "js.companion.preset",
    "js.companion.preset_failed",
    "js.companion.pack_failed",
    "js.companion.settings",
    "js.companion.close",
    "js.companion.persona",
    "js.companion.persona_none",
    "js.companion.settings_failed",
    "js.companion.settings_readonly"
  ];
  for (const locale of locales) {
    const table = readLocale(locale);
    for (const key of [...modeKeys, ...stageKeys]) {
      assert.equal(typeof table[key], "string", `${locale} is missing ${key}`);
      assert.notEqual(table[key].trim(), "", `${locale} has an empty ${key}`);
    }
  }
  assert.match(readLocale("ko")[modeKeys[0]], /기본값/);
  assert.match(readLocale("ko")[modeKeys[1]], /퍼페티어/);
});

test("settings panel includes all active companion keys and skips deprecated rows", () => {
  const catalog = JSON.parse(fs.readFileSync(path.join(__dirname, "assets", "dashboard-settings-catalog.json"), "utf8"));
  const specs = new Map(catalog.map(spec => [spec.key, spec]));
  const method = readSettingsSource().match(/\n    function sectionEntries\(name\) \{[\s\S]*?\n    \}/)[0];
  const keys = catalog.filter(spec => spec.key.startsWith("dashboard.companion_")).map(spec => spec.key);
  const sectionEntries = vm.runInNewContext(method + "\nsectionEntries", {
    window: {},
    state: {snapshot: {entries: keys.map(key => ({key}))}},
    specFor: key => specs.get(key),
    adapters: ["claude", "pi", "agy", "dashboard"]
  });
  const shown = sectionEntries("companion").map(entry => entry.key).sort();
  assert.deepEqual(shown, [
    "dashboard.companion_agent_cooldown_seconds", "dashboard.companion_agent_hourly_cap",
    "dashboard.companion_body_tier", "dashboard.companion_director",
    "dashboard.companion_level", "dashboard.companion_pack",
    "dashboard.companion_soul", "dashboard.companion_soul_dir",
    "dashboard.companion_sources", "dashboard.companion_stage_scene", "dashboard.companion_stage_scene_quality", "dashboard.companion_stage_scene_tod", "dashboard.companion_stage_scene_view", "dashboard.companion_window_mode", "dashboard.companion_work_binding", "dashboard.companion_work_tier"
  ]);
  // The private Work binding is a catalog row for config inspection only: the
  // Companion panel renders explicit keys, so it never becomes a visible row.
  assert.doesNotMatch(read("dashboard-settings-companion.js") + read("dashboard-settings-companion-agents.js"), /companion_work_binding/);
  const legacyModal = catalog.filter(spec => spec.surface === "companion-modal");
  assert.deepEqual(legacyModal, [], "retired companion-modal surface has no remaining rows");
  // Legacy keys stay declared for compatibility and count toward no Settings tab.
  const deprecated = catalog.filter(spec => spec.surface === "deprecated").map(spec => spec.key);
  assert.deepEqual(deprecated, [
    "workflow.profile",
    "agent.tier_routing_dynamic_classifier", "agent.tier_aliases", "agent.user_message_pre_router",
    "agent.tiny", "compaction.summary_mode", "git.merge_size_soft_lines", "git.merge_size_hard_lines",
    "dashboard.companion_enabled", "dashboard.companion_mode",
    "dashboard.companion_preset", "dashboard.companion_outfit", "dashboard.companion_hair",
    "dashboard.companion_eyes", "dashboard.companion_attachments", "dashboard.companion_palette"
  ]);
  const companionDeprecated = deprecated.filter(key => key.startsWith("dashboard.companion_"));
  // Companion-prefixed keys owned by another section (Appearance's Messenger
  // theme) are counted there, not here.
  const companionSection = keys.filter(key => specs.get(key).section === "companion");
  assert.equal(companionSection.length, shown.length + companionDeprecated.length);
});

test("settings links and frames keep the exact inspection identifiers", () => {
  const origins = [
    {scope: "global", target: "", context: {worktree: "", session: ""}},
    {scope: "project", target: "project-a", context: {worktree: "", session: ""}},
    {scope: "repo", target: "tree-a", context: {worktree: "tree-a", session: ""}},
    {scope: "session", target: "session-a", context: {worktree: "tree-a", session: "session-a"}}
  ];
  for (const selection of origins) {
    const href = shell.settingsScopeHref("builtin", selection, () => "");
    const url = new URL(href, origin);
    const frame = shell.settingsFrame(url, origin);
    const src = new URL(frame.src, origin);
    assert.equal(shell.framed(url, origin), null);
    assert.equal(shell.settingsFrame(url, "https://other.example"), null);
    assert.equal(src.pathname, "/settings");
    assert.equal(src.searchParams.get("scope"), "builtin");
    assert.equal(src.searchParams.get("target"), null);
    assert.equal(src.searchParams.get("worktree"), selection.context.worktree || null);
    assert.equal(src.searchParams.get("session"), selection.context.session || null);
    assert.equal(src.searchParams.get("frame"), "1");
    assert.equal(shell.pagePath(src) + src.hash, href);
    assert.equal(src.searchParams.get("modal"), "1");
    assert.equal(shell.settingsFrame(src, origin).href, href);
    assert.equal(frame.href, href);
  }
});

test("scope navigation requires an exact target and never chooses a sibling", () => {
  const projectFor = tree => tree === "tree-a" ? "project-a" : "";
  let selection = {scope: "builtin", target: "", context: {worktree: "tree-a", session: "session-a"}};
  assert.equal(shell.settingsScopeHref("project", selection, projectFor),
    "/settings?scope=project&target=project-a&worktree=tree-a&session=session-a");
  assert.equal(shell.settingsScopeHref("repo", selection, projectFor),
    "/settings?scope=repo&target=tree-a&worktree=tree-a&session=session-a");
  assert.equal(shell.settingsScopeHref("session", selection, projectFor),
    "/settings?scope=session&target=session-a&worktree=tree-a&session=session-a");
  selection.context = {worktree: "stale", session: ""};
  assert.equal(shell.settingsScopeHref("project", selection, projectFor), "");
  assert.equal(shell.settingsScopeHref("session", selection, projectFor), "");
  assert.equal(shell.settingsScopeHref("global", selection, projectFor), "/settings?scope=global&worktree=stale");
  selection.context = {worktree: "", session: ""};
  assert.equal(shell.settingsScopeHref("repo", selection, projectFor), "");
});

test("settings distinguishes an older daemon from a missing target and never posts on load", async () => {
  const calls = [];
  const replies = [
    {status: 404, ok: false, json: async () => { throw new Error("text response"); }},
    {status: 404, ok: false, json: async () => ({error: {code: "target_not_found"}})},
    {status: 400, ok: false, json: async () => ({error: {code: "invalid_context"}})}
  ];
  const source = readSettingsSource();
  const method = source.match(/\n    async function request\(path, body\) \{[\s\S]*?\n    \}/)[0];
  const load = vm.runInNewContext(method + "\nrequest", {
    fetch: async (url, options) => {
      calls.push([url, options.method]);
      return replies.shift();
    }
  });
  for (const code of ["upgrade_required", "target_not_found", "invalid_context"]) {
    await assert.rejects(load("/api/config/snapshot"), {code});
  }
  assert.deepEqual(calls, Array(3).fill(["/api/config/snapshot", undefined]));
});

test("rail gears preserve native activation and separate it from row actions", () => {
  const markup = read("dashboard.tmpl");
  assert.match(markup, /<button type="button" class="r-config-gear"[^>]*data-scope-entry=/);
  assert.match(markup, /<a class="settings-page-link" href="\/settings">/);
  assert.match(readAssetSource("wsdashboard", "dashboard-rail-interactions.js"), /gear && root.hasAttribute\("data-can-control"\)\) \{\s+e.preventDefault\(\);\s+e.stopPropagation\(\);/);
  const css = readAssetSource("wsdashboard", "dashboard.css");
  assert.match(css, /\.r-config-gear \{[^}]*opacity: 0;/);
  assert.match(css, /\.r-config-gear:hover,\n:root\[data-can-control\] \.rail \.r-config-gear:focus-visible,\n:root\[data-can-control\] \.rail \.r-config-gear\[aria-current="page"\] \{ opacity: 1; \}/);
  assert.match(markup, /class="ws-tray">.*class="rmore" data-scope-entry="project" data-settings-target="\{\{\.SettingsID\}\}"/);
  assert.match(css, /\.rail \.ws-tray .+position: absolute;/s);
});

test("project rail target survives standalone scope traversal without becoming inspection context", () => {
  const context = {worktree: "", session: ""};
  const project = {scope: "project", target: "project-a", context};
  const unbound = {scope: "builtin", target: "", context};
  const builtin = shell.settingsScopeHref("builtin", project, () => "");
  assert.equal(builtin, "/settings?scope=builtin#project=project-a");
  const remembered = new URLSearchParams(new URL(builtin, origin).hash.slice(1)).get("project");
  assert.equal(shell.settingsScopeHref("global", unbound, () => "", remembered), "/settings?scope=global#project=project-a");
  assert.equal(shell.settingsScopeHref("project", unbound, () => "", remembered), "/settings?scope=project&target=project-a");
});

test("companion settings section supports ?section=companion, 3 sub-pages, agent gating, disabled-but-editable packs, WsHoldConfirm delete, empty-state, sources, and shell bridge", async () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const holdConfirmSource = read("hold-confirm.js");
  const rowsSource = readRowsSource();
  const tierMatrixSource = read("dashboard-settings-tier-matrix.js");
  const settingsSource = readSettingsSource();
  const companionSource = [
    "dashboard-companion-scenes.js", "dashboard-settings-companion.js",
    "dashboard-vrm-discovery.js",
    "dashboard-settings-companion-packs.js",
    "dashboard-settings-companion-sources.js",
    "dashboard-settings-companion-soul.js",
    "dashboard-settings-companion-memory-queue.js"
  ].map(read).join("\n;\n");
  const flush = () => new Promise(resolve => setImmediate(resolve));

  const { doc, win, FakeEvent } = createFakeDOM();
  let nextTimerId = 1;
  const timers = new Map();
  const fakeSetTimeout = (fn, ms) => { const id = nextTimerId++; timers.set(id, { fn, ms }); return id; };
  const fakeClearTimeout = id => { timers.delete(id); };
  const flushTimers = () => {
    for (const [id, t] of [...timers.entries()]) {
      timers.delete(id);
      t.fn();
    }
  };
  const holdConfirm = btn => {
    btn.dispatchEvent(new FakeEvent("pointerdown", { button: 0, isPrimary: true, pointerId: 1 }));
    flushTimers();
    win.dispatchEvent(new FakeEvent("pointerup", { pointerId: 1, clientX: 50, clientY: 115 }));
  };
  doc.createElementNS = (_ns, tag) => doc.createElement(tag);
  const origCreate = doc.createElement.bind(doc);
  doc.createElement = tag => {
    const el = origCreate(tag);
    if (tag === "select") {
      el.add = opt => el.appendChild(opt);
    }
    return el;
  };
  class Option {
    constructor(text, value, _defaultSelected, selected) {
      const opt = origCreate("option");
      opt.textContent = text;
      opt.value = value;
      opt.selected = !!selected;
      return opt;
    }
  }

  const view = doc.createElement("main");
  view.setAttribute("data-settings-view", "1");
  const search = doc.createElement("input");
  search.setAttribute("data-settings-search", "1");
  const count = doc.createElement("span");
  count.setAttribute("data-settings-count", "1");
  const targetDisplay = doc.createElement("div");
  targetDisplay.setAttribute("data-settings-target-display", "1");
  targetDisplay.append(doc.createElement("span"), doc.createElement("code"));
  const precedence = doc.createElement("div");
  precedence.setAttribute("data-settings-precedence", "1");
  const sectionsNav = doc.createElement("nav");
  sectionsNav.setAttribute("data-settings-sections", "1");
  const filtersBar = doc.createElement("div");
  filtersBar.setAttribute("data-settings-filters", "1");
  const content = doc.createElement("div");
  content.setAttribute("data-settings-content", "1");
  view.append(search, count, targetDisplay, precedence, sectionsNav, filtersBar, content);
  doc.body.appendChild(view);

  const values = {
    "dashboard.companion_level": "off",
    "dashboard.companion_director": "rules",
    "dashboard.companion_agent_cooldown_seconds": 30,
    "dashboard.companion_agent_hourly_cap": 20,
    "dashboard.companion_pack": "studio-vrm",
    "dashboard.companion_preset": "",
    "dashboard.companion_outfit": "",
    "dashboard.companion_hair": "",
    "dashboard.companion_eyes": "",
    "dashboard.companion_attachments": "",
    "dashboard.companion_palette": "",
    "dashboard.companion_sources": "https://example.invalid/packs.git"
  };
  const makeEntry = key => {
    const spec = catalog.find(s => s.key === key);
    const val = values[key];
    return {
      key,
      value: val,
      default: key === "dashboard.companion_level" ? "off" : (key === "dashboard.companion_director" ? "rules" : ""),
      type: spec?.control === "toggle" ? "boolean" : (spec?.control === "number" ? "integer" : "string"),
      enum: key === "dashboard.companion_window_mode" ? ["bottom", "scene-front", "menu-slot", "menu-full"] : key === "dashboard.companion_director" ? ["rules", "agent"] : (key === "dashboard.companion_level" ? ["off", "messenger", "avatar"] : undefined),
      editable: true,
      selectors: {},
      layers: [{ scope: "builtin", value: "" }, { scope: "global", value: val, selected: val }]
    };
  };
  const makeEntries = () => Object.keys(values).map(makeEntry);

  let packsCatalog = {
    resolvedAuto: { packId: "studio-vrm" },
    packs: [
      { id: "studio-vrm", name: "Studio Avatar", renderer: "vrm", rev: "v1", version: "1.2.0", source: "local", origin: { kind: "local", source: "studio.vrm" } }
    ]
  };

  const postedMessages = [], apiCalls = [], configWrites = [], removedStorageKeys = [];
  win.window = win;
  win.wsT = key => key;
  win.localStorage = { removeItem(k) { removedStorageKeys.push(k); }, getItem: () => null, setItem() {} };
  win.parent = {
    location: { hash: "" },
    document: doc,
    postMessage(msg) { postedMessages.push(msg); }
  };
  win.WsShell = shell;
  win.WsSettingsCatalog = catalog;
  win.WsSettingsExtension = {};

  const ctx = vm.createContext({
    window: win, document: doc, location: new URL("http://localhost:19544/settings?scope=global&section=companion&frame=1"),
    URL, URLSearchParams, Map, Set, Option, Event: FakeEvent,
    setTimeout: fakeSetTimeout, clearTimeout: fakeClearTimeout,
    fetch: async (reqUrl, opts = {}) => {
      const url = String(reqUrl);
      apiCalls.push({ url, method: opts.method || "GET", body: opts.body });
      if (url.startsWith("/api/config/snapshot")) {
        return { ok: true, status: 200, json: async () => ({ scope: "global", target: "", context: { worktree: "", session: "" }, entries: makeEntries() }) };
      }
      if (url === "/api/config/set" || url === "/api/config/reset") {
        const body = JSON.parse(opts.body);
        configWrites.push({ op: url.endsWith("/reset") ? "reset" : "set", ...body });
        values[body.key] = url.endsWith("/reset") ? "" : body.value;
        return { ok: true, status: 200, json: async () => ({ entry: makeEntry(body.key) }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, status: 200, json: async () => packsCatalog };
      }
      if (url === "/api/companion/soul") {
        return { ok: true, status: 200, json: async () => ({ soulId: "default", pendingCount: 0, episodeCount: 0, persona: "", profile: "" }) };
      }
      if (url === "/api/companion/packs/studio-vrm/uninstall") {
        packsCatalog = { resolvedAuto: { packId: "" }, packs: [] };
        return { ok: true, status: 200, json: async () => packsCatalog };
      }
      if (url === "/api/companion/sources/fetch") {
        return {
          ok: true, status: 200, json: async () => ({
            listing: {
              source: "official", official: true, name: "Official Packs", owner: { name: "WS" },
              packs: [{ id: "fox-vrm", name: "Fox VRM", version: "1.0.0", renderer: "vrm", status: "available" }],
              errors: []
            }
          })
        };
      }
      if (url === "/api/companion/sources/install") {
        packsCatalog.packs.push({ id: "fox-vrm", name: "Fox VRM", renderer: "vrm", rev: "f1", origin: { official: true } });
        return {
          ok: true, status: 200, json: async () => ({
            catalog: packsCatalog,
            listing: {
              source: "official", official: true, name: "Official Packs", owner: { name: "WS" },
              packs: [{ id: "fox-vrm", name: "Fox VRM", version: "1.0.0", renderer: "vrm", status: "installed", installed: true }],
              errors: []
            }
          })
        };
      }
      throw new Error("unexpected fetch " + url);
    }
  });
  vm.runInContext(holdConfirmSource, ctx);
  runSettingsCore(ctx);
  vm.runInContext(companionSource, ctx);
  vm.runInContext(settingsSource, ctx);
  await flush();
  await flush();

  // 1. ?section=companion deep-link selects Companion immediately, hides scope/filter bar, and shows 3 left-rail sub-pages.
  const panel = content.querySelector("[data-companion-settings-panel]");
  assert.ok(panel, "?section=companion renders WsSettingsCompanion directly");
  assert.equal(panel.dataset.subpage, "companion");
  assert.equal(view.classList.contains("account-active"), true, "companion sub-page activates machine-wide chrome (hides scope/filter bar)");
  assert.ok(sectionsNav.querySelector('[data-settings-section="companion"]'));
  assert.ok(sectionsNav.querySelector('[data-settings-section="companion_avatars"]'));
  assert.ok(sectionsNav.querySelector('[data-settings-section="companion_soul"]'));
  assert.ok(content.querySelector("[data-companion-disabled-banner]"), "companion_level=off shows the off banner");
  assert.equal(panel.dataset.companionLevel, "off");
  const offChoice = content.querySelector('[data-companion-level-choice="off"]');
  assert.equal(offChoice.getAttribute("aria-checked"), "true", "off is the checked radio");
  assert.equal(content.querySelector('[data-companion-level-choice="avatar"]').getAttribute("aria-checked"), "false");
  assert.equal(content.querySelector("[data-companion-body-controls]").dataset.dim, "1", "off dims the Body controls");

  assert.ok(content.querySelector('[data-settings-option="agent"]'));
  const cooldownRow = content.querySelector('.krow[data-config-key="dashboard.companion_agent_cooldown_seconds"]');
  const capRow = content.querySelector('.krow[data-config-key="dashboard.companion_agent_hourly_cap"]');
  assert.equal(cooldownRow.querySelector("input").disabled, true, "cooldown disabled in rules mode");
  assert.equal(capRow.querySelector("input").disabled, true, "hourly cap disabled in rules mode");

  // 3. Stage reset buttons emit companion-stage-action postMessages and clear persisted VRM height.
  content.querySelector('[data-companion-action="reset-size"]').click();
  content.querySelector('[data-companion-action="return-home"]').click();
  assert.ok(removedStorageKeys.includes("ws.companion.vrmHeight"), "reset-size removes ws.companion.vrmHeight from localStorage");
  assert.ok(postedMessages.some(m => m.wsShell === "companion-stage-action" && m.action === "reset-size"));
  assert.ok(postedMessages.some(m => m.wsShell === "companion-stage-action" && m.action === "return-home"));

  // 4. Switch to Avatars & Packs sub-page via left rail -> resets scrollTop, keeps VRM dropzone editable while disabled.
  content.scrollTop = 240;
  sectionsNav.querySelector('[data-settings-section="companion_avatars"]').click();
  await flush();
  await flush();
  assert.equal(content.scrollTop, 0, "switching companion sub-pages resets content scrollTop to 0");
  assert.equal(view.classList.contains("account-active"), true, "companion_avatars stays in machine-wide chrome");
  assert.equal(content.querySelector("[data-companion-settings-panel]").dataset.subpage, "companion_avatars");
  assert.equal(content.querySelector("[data-companion-vrm-choose]").disabled, false, "VRM dropzone stays editable while companion is disabled");
  assert.equal(content.querySelector("[data-companion-wardrobe-grid]"), null);
  assert.equal(content.querySelector("[data-companion-wardrobe-vrm-note]"), null);

  // 5. Custom VRM pack uses WsHoldConfirm (radial): short click does not uninstall; full hold degrades cleanly to empty-state.
  const delBtn = content.querySelector('[data-companion-pack-delete="studio-vrm"]');
  assert.ok(delBtn, "installed VRM pack offers hold-confirm delete");
  assert.equal(delBtn.getAttribute("data-hold-mode"), "radial");
  delBtn.click();
  await flush();
  assert.equal(apiCalls.some(c => c.url === "/api/companion/packs/studio-vrm/uninstall"), false, "short click must not uninstall");
  holdConfirm(delBtn);
  await flush();
  await flush();
  assert.ok(apiCalls.some(c => c.url === "/api/companion/packs/studio-vrm/uninstall" && c.method === "POST"));
  assert.ok(postedMessages.some(m => m.wsShell === "companion-packs-changed"), "uninstall notifies shell via companion-packs-changed");
  assert.ok(configWrites.some(w => w.key === "dashboard.companion_pack" && w.op === "reset"), "deleting last active pack resets companion_pack to default empty string");
  assert.equal(values["dashboard.companion_pack"], "");

  // 6. With no VRM packs installed, clean empty-state hero and official VRM banner render.
  await flush();
  assert.ok(content.querySelector("[data-companion-empty-state]"), "empty catalog renders clean empty-state hero");
  assert.ok(content.querySelector("[data-companion-official-vrm-banner]"), "empty catalog renders official VRM guidance banner");

  // 7. Pack Sources: browse official source -> install pack -> updates catalog & notifies shell.
  content.querySelector('[data-companion-source-fetch="official"]').click();
  await flush();
  await flush();
  assert.ok(content.querySelector('[data-companion-catalog-pack="fox-vrm"]'));
  content.querySelector('[data-companion-source-install="fox-vrm"]').click();
  await flush();
  await flush();
  assert.ok(apiCalls.some(c => c.url === "/api/companion/sources/install" && c.method === "POST"));
  assert.ok(content.querySelector('[data-companion-pack-row="fox-vrm"]'), "installed pack appears in installed list");

  // 8. Advanced accordion toggles open to reveal .zip bundle import & 3 authoring docs.
  assert.equal(content.querySelector("[data-companion-zip-choose]"), null, "Advanced accordion starts collapsed");
  content.querySelector("[data-companion-advanced-toggle]").click();
  assert.ok(content.querySelector("[data-companion-zip-choose]"), "expanding Advanced reveals styled .zip picker");
  const docLinks = content.querySelectorAll(".cs-doc-link").map(a => a.href);
  assert.deepEqual(docLinks, [
    "/api/companion/authoring/guide.md",
    "/api/companion/authoring/pack.schema.json",
    "/api/companion/authoring/marketplace.schema.json"
  ]);
});

test("companion settings uninstalling active pack with remaining VRM pack switches to auto and resolves remaining[0]", async () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const rowsSource = readRowsSource();
  const tierMatrixSource = read("dashboard-settings-tier-matrix.js");
  const settingsSource = readSettingsSource();
  const companionSource = [
    "dashboard-companion-scenes.js", "dashboard-settings-companion.js",
    "dashboard-vrm-discovery.js",
    "dashboard-settings-companion-packs.js",
    "dashboard-settings-companion-sources.js",
    "dashboard-settings-companion-soul.js",
    "dashboard-settings-companion-memory-queue.js"
  ].map(read).join("\n;\n");
  const flush = () => new Promise(resolve => setImmediate(resolve));
  const { doc, win, FakeEvent } = createFakeDOM();
  doc.createElementNS = (_ns, tag) => doc.createElement(tag);
  const origCreate = doc.createElement.bind(doc);
  doc.createElement = tag => {
    const el = origCreate(tag);
    if (tag === "select") el.add = opt => el.appendChild(opt);
    return el;
  };
  class Option {
    constructor(text, value, _defaultSelected, selected) {
      const opt = origCreate("option");
      opt.textContent = text;
      opt.value = value;
      opt.selected = !!selected;
      return opt;
    }
  }
  const view = doc.createElement("main");
  view.setAttribute("data-settings-view", "1");
  const search = doc.createElement("input");
  search.setAttribute("data-settings-search", "1");
  const count = doc.createElement("span");
  count.setAttribute("data-settings-count", "1");
  const targetDisplay = doc.createElement("div");
  targetDisplay.setAttribute("data-settings-target-display", "1");
  targetDisplay.append(doc.createElement("span"), doc.createElement("code"));
  const precedence = doc.createElement("div");
  precedence.setAttribute("data-settings-precedence", "1");
  const sectionsNav = doc.createElement("nav");
  sectionsNav.setAttribute("data-settings-sections", "1");
  const filtersBar = doc.createElement("div");
  filtersBar.setAttribute("data-settings-filters", "1");
  const content = doc.createElement("div");
  content.setAttribute("data-settings-content", "1");
  view.append(search, count, targetDisplay, precedence, sectionsNav, filtersBar, content);
  doc.body.appendChild(view);

  const configWrites = [];
  const postedMessages = [];
  win.window = win;
  win.wsT = key => key;
  win.localStorage = { removeItem() {}, getItem: () => null, setItem() {} };
  win.parent = { location: { hash: "" }, document: doc, postMessage: msg => postedMessages.push(msg) };
  win.WsShell = shell;

  const values = {
    "dashboard.companion_level": "avatar",
    "dashboard.companion_director": "rules",
    "dashboard.companion_pack": "alpha-vrm",
    "dashboard.companion_agent_cooldown_seconds": 30,
    "dashboard.companion_agent_hourly_cap": 20,
    "dashboard.companion_sources": "",
    "dashboard.companion_soul": "",
    "dashboard.companion_soul_dir": ""
  };
  let packsCatalog = {
    resolvedAuto: { packId: "alpha-vrm", matchedBy: "fallback" },
    packs: [
      { id: "alpha-vrm", name: "Alpha VRM", renderer: "vrm", rev: "a1", origin: { kind: "local", source: "alpha.vrm" } },
      { id: "beta-vrm", name: "Beta VRM", renderer: "vrm", rev: "b1", origin: { kind: "local", source: "beta.vrm" } }
    ]
  };
  const makeEntry = key => {
    const spec = catalog.find(s => s.key === key);
    const val = values[key];
    return {
      key,
      value: val,
      default: key === "dashboard.companion_level" ? "off" : (key === "dashboard.companion_director" ? "rules" : ""),
      type: spec?.control === "toggle" ? "boolean" : (spec?.control === "number" ? "integer" : "string"),
      enum: key === "dashboard.companion_window_mode" ? ["bottom", "scene-front", "menu-slot", "menu-full"] : key === "dashboard.companion_director" ? ["rules", "agent"] : (key === "dashboard.companion_level" ? ["off", "messenger", "avatar"] : undefined),
      editable: true,
      selectors: {},
      layers: [{ scope: "builtin", value: "" }, { scope: "global", value: val, selected: val }]
    };
  };
  const makeEntries = () => Object.keys(values).map(makeEntry);
  win.WsSettingsCatalog = catalog;
  win.WsSettingsExtension = {};

  const ctx = vm.createContext({
    window: win, document: doc, location: new URL("http://localhost:19544/settings?scope=global&section=companion_avatars&frame=1"),
    URL, URLSearchParams, Map, Set, Option, Event: FakeEvent,
    fetch: async (reqUrl, opts = {}) => {
      const url = String(reqUrl);
      if (url.startsWith("/api/config/snapshot")) {
        return { ok: true, status: 200, json: async () => ({ scope: "global", target: "", context: { worktree: "", session: "" }, entries: makeEntries() }) };
      }
      if (url === "/api/config/set" || url === "/api/config/reset") {
        const body = JSON.parse(opts.body);
        configWrites.push({ op: url.endsWith("/reset") ? "reset" : "set", ...body });
        values[body.key] = url.endsWith("/reset") ? "" : body.value;
        return { ok: true, status: 200, json: async () => ({ entry: makeEntry(body.key) }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, status: 200, json: async () => packsCatalog };
      }
      if (url === "/api/companion/soul") {
        return { ok: true, status: 200, json: async () => ({ soulId: "default", pendingCount: 0, episodeCount: 0 }) };
      }
      if (url === "/api/companion/packs/alpha-vrm/uninstall") {
        packsCatalog = {
          resolvedAuto: { packId: "beta-vrm", matchedBy: "fallback" },
          packs: [
            { id: "beta-vrm", name: "Beta VRM", renderer: "vrm", rev: "b1", origin: { kind: "local", source: "beta.vrm" } }
          ]
        };
        return { ok: true, status: 200, json: async () => packsCatalog };
      }
      throw new Error("unexpected fetch " + url);
    }
  });
  runSettingsCore(ctx);
  vm.runInContext(companionSource, ctx);
  vm.runInContext(settingsSource, ctx);
  await flush();
  await flush();

  content.querySelector('[data-companion-pack-delete="alpha-vrm"]').click();
  await flush();
  await flush();

  assert.ok(configWrites.some(w => w.key === "dashboard.companion_pack" && w.op === "set" && w.value === "auto"),
    "deleting active pack with remaining VRM pack sets companion_pack to auto");
  assert.equal(values["dashboard.companion_pack"], "auto");
  assert.ok(postedMessages.some(m => m.wsShell === "companion-packs-changed"), "notifies shell to reload pack");
  const hero = content.querySelector("[data-companion-avatar-hero]");
  assert.equal(hero.dataset.activeRenderer, "vrm", "hero stays VRM-active via remaining[0] auto fallback");
  assert.equal(content.querySelector("[data-companion-empty-state]"), null, "must not show empty state while beta-vrm remains");
  assert.ok(content.querySelector('[data-companion-pack-row="beta-vrm"].is-active'), "remaining pack beta-vrm is marked active");
});

function createFakeDOM() {
  class FakeClassList {
    constructor(el) { this.el = el; this.set = new Set(); }
    _sync() { this.el._className = [...this.set].join(" "); }
    add(...names) { names.forEach(n => n && this.set.add(n)); this._sync(); }
    remove(...names) { names.forEach(n => this.set.delete(n)); this._sync(); }
    toggle(name, force) {
      const on = force === undefined ? !this.set.has(name) : !!force;
      if (on) this.set.add(name); else this.set.delete(name);
      this._sync();
      return on;
    }
    contains(name) { return this.set.has(name); }
    setFromString(str) { this.set = new Set(String(str || "").split(/\s+/).filter(Boolean)); this.el._className = [...this.set].join(" "); }
  }
  class FakeEvent {
    constructor(type, opts = {}) {
      this.type = type;
      this.bubbles = !!opts.bubbles;
      this.defaultPrevented = false;
      this.propagationStopped = false;
      this.key = opts.key || "";
      this.isComposing = !!opts.isComposing;
      this.target = opts.target || null;
      this.relatedTarget = opts.relatedTarget || null;
      this.button = opts.button !== undefined ? opts.button : 0;
      this.isPrimary = opts.isPrimary !== undefined ? opts.isPrimary : true;
      this.pointerId = opts.pointerId;
      this.clientX = opts.clientX || 0;
      this.clientY = opts.clientY || 0;
    }
    preventDefault() { this.defaultPrevented = true; }
    stopPropagation() { this.propagationStopped = true; }
    stopImmediatePropagation() { this.propagationStopped = true; this.immediateStopped = true; }
  }
  function matchSelector(el, sel) {
    return sel.split(",").some(part => {
      const tokens = part.trim().split(/\s+/).filter(Boolean);
      if (!tokens.length) return false;
      if (!matchCompound(el, tokens[tokens.length - 1])) return false;
      let cur = el.parentNode;
      for (let i = tokens.length - 2; i >= 0; i--) {
        while (cur && !matchCompound(cur, tokens[i])) cur = cur.parentNode;
        if (!cur) return false;
        cur = cur.parentNode;
      }
      return true;
    });
  }
  function matchCompound(el, compound) {
    if (!el || !el.tagName) return false;
    let rest = compound.trim();
    if (!rest) return false;
    const nots = [];
    rest = rest.replace(/:not\(([^)]*)\)/g, (_, inner) => { nots.push(inner); return ""; });
    if (nots.some(n => matchSelector(el, n))) return false;
    if (/:disabled\b/.test(rest)) {
      if (!el.disabled) return false;
      rest = rest.replace(/:disabled\b/g, "");
    }
    const attrs = [];
    rest = rest.replace(/\[([^\]]+)\]/g, (_, inner) => { attrs.push(inner); return ""; });
    const idm = rest.match(/#([\w-]+)/);
    if (idm) {
      if (el.id !== idm[1]) return false;
      rest = rest.replace(idm[0], "");
    }
    const classes = [...rest.matchAll(/\.([\w-]+)/g)].map(m => m[1]);
    if (classes.some(c => !el.classList.contains(c))) return false;
    rest = rest.replace(/\.[\w-]+/g, "");
    const tag = rest.trim();
    if (tag && tag !== "*" && el.tagName !== tag.toUpperCase()) return false;
    for (const attr of attrs) {
      const m = attr.match(/^([^\s=~]+)\s*(?:=\s*(?:"([^"]*)"|'([^']*)'|([^\]]*)))?$/);
      if (!m) return false;
      const name = m[1];
      const expected = m[2] !== undefined ? m[2] : m[3] !== undefined ? m[3] : m[4];
      let got = el.getAttribute(name);
      if (got === null && name.startsWith("data-")) {
        const camel = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        if (Object.prototype.hasOwnProperty.call(el.dataset, camel)) got = String(el.dataset[camel]);
      }
      if (expected === undefined) {
        if (got === null) return false;
      } else if (got !== expected) return false;
    }
    return true;
  }
  class FakeElement {
    constructor(tag, doc) {
      this.tagName = tag.toUpperCase();
      this.ownerDocument = doc;
      this.parentNode = null;
      this.children = [];
      this.attrs = {};
      this.dataset = {};
      this.style = { setProperty(k, v) { this[k] = v; }, removeProperty(k) { delete this[k]; } };
      this.listeners = {};
      this.hidden = false;
      this.disabled = false;
      this.readOnly = false;
      this.value = "";
      this.tabIndex = 0;
      this.scrollTop = 0;
      this.classList = new FakeClassList(this);
      this._className = "";
      this._textContent = "";
      this.tag = String(tag || "div").toLowerCase();
      this.nodeType = 1;
    }
    get className() { return this._className; }
    set className(v) { this.classList.setFromString(v); }
    get textContent() { return this._textContent || this.children.map(c => c.textContent).join(""); }
    set textContent(v) { this.children = []; this._textContent = String(v); }
    get isConnected() {
      let cur = this;
      while (cur) {
        if (cur === this.ownerDocument.body || cur === this.ownerDocument.documentElement) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    get firstChild() { return this.children[0] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const arr = this.parentNode.children;
      const idx = arr.indexOf(this);
      return idx >= 0 ? arr[idx + 1] || null : null;
    }
    setAttribute(k, v) {
      const val = String(v);
      this.attrs[k] = val;
      if (k === "class") this.className = val;
      if (k === "id") this.id = val;
      if (k.startsWith("data-")) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        this.dataset[camel] = val;
      }
    }
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); }
    getAttribute(k) {
      if (k === "class") return this._className || null;
      if (k === "id") return this.id || null;
      return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
    }
    removeAttribute(k) {
      delete this.attrs[k];
      if (k === "class") this.className = "";
      if (k.startsWith("data-")) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        delete this.dataset[camel];
      }
    }
    toggleAttribute(k, force) {
      const on = force === undefined ? !this.hasAttribute(k) : !!force;
      if (on) this.setAttribute(k, ""); else this.removeAttribute(k);
      return on;
    }
    appendChild(child) {
      if (typeof child === "string") {
        const txt = this.ownerDocument.createTextNode(child);
        this.children.push(txt);
        return txt;
      }
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.children.push(child);
      return child;
    }
    append(...nodes) {
      nodes.forEach(n => this.appendChild(n));
    }
    prepend(...nodes) {
      for (let i = nodes.length - 1; i >= 0; i--) {
        const child = typeof nodes[i] === "string" ? this.ownerDocument.createTextNode(nodes[i]) : nodes[i];
        if (child.parentNode) child.parentNode.removeChild(child);
        child.parentNode = this;
        this.children.unshift(child);
      }
    }
    remove() {
      if (this.parentNode) this.parentNode.removeChild(this);
    }
    replaceWith(...nodes) {
      const parent = this.parentNode;
      if (!parent) return;
      const idx = parent.children.indexOf(this);
      this.parentNode = null;
      if (idx < 0) return;
      const inserted = [];
      for (const n of nodes) {
        if (typeof n === "string") {
          inserted.push(this.ownerDocument.createTextNode(n));
        } else {
          if (n.parentNode) n.parentNode.removeChild(n);
          n.parentNode = parent;
          inserted.push(n);
        }
      }
      parent.children.splice(idx, 1, ...inserted);
    }
    matches(sel) { return matchSelector(this, sel); }
    querySelectorAll(sel) {
      const out = [];
      const visit = node => {
        for (const ch of node.children) {
          if (ch.tagName && ch.matches(sel)) out.push(ch);
          if (ch.children) visit(ch);
        }
      };
      visit(this);
      return out;
    }
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null;
    }
    removeChild(child) {
      const i = this.children.indexOf(child);
      if (i >= 0) { this.children.splice(i, 1); child.parentNode = null; }
      return child;
    }
    insertBefore(node, ref) {
      if (node.parentNode) node.parentNode.removeChild(node);
      const i = this.children.indexOf(ref);
      node.parentNode = this;
      if (i < 0) this.children.push(node); else this.children.splice(i, 0, node);
      return node;
    }
    replaceChildren(...nodes) {
      this.children.forEach(c => { c.parentNode = null; });
      this.children = [];
      this._textContent = "";
      nodes.forEach(n => this.appendChild(n));
    }
    contains(target) {
      let cur = target;
      while (cur) {
        if (cur === this) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    closest(sel) {
      let cur = this;
      while (cur && cur.tagName) {
        if (matchSelector(cur, sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    addEventListener(type, fn, options) {
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      const signal = options && typeof options === "object" ? options.signal : null;
      if (signal && signal.aborted) return;
      const entry = { fn, capture };
      (this.listeners[type] ||= []).push(entry);
      if (signal) signal.addEventListener("abort", () => this.removeEventListener(type, fn, capture));
    }
    removeEventListener(type, fn, options) {
      if (!this.listeners[type]) return;
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      this.listeners[type] = this.listeners[type].filter(e => !(e.fn === fn && e.capture === capture));
    }
    dispatchEvent(ev) {
      if (!ev.target) ev.target = this;
      if (!ev.preventDefault) ev.preventDefault = function () { this.defaultPrevented = true; };
      if (!ev.stopPropagation) ev.stopPropagation = function () { this.propagationStopped = true; };
      const path = [];
      let node = this;
      while (node) {
        path.push(node);
        if (node === this.ownerDocument) break;
        node = node.parentNode;
      }
      if (this.ownerDocument && path[path.length - 1] !== this.ownerDocument) path.push(this.ownerDocument);
      for (let i = path.length - 1; i >= 0 && !ev.propagationStopped; i--) {
        const cur = path[i];
        ev.currentTarget = cur;
        for (const entry of (cur.listeners[ev.type] || []).slice()) {
          if (!entry.capture) continue;
          entry.fn.call(cur, ev);
          if (ev.immediateStopped) break;
        }
      }
      ev.currentTarget = this;
      for (const entry of (this.listeners[ev.type] || []).slice()) {
        if (entry.capture) continue;
        entry.fn.call(this, ev);
        if (ev.immediateStopped) break;
      }
      if (ev.bubbles && !ev.propagationStopped) {
        for (let i = 1; i < path.length && !ev.propagationStopped; i++) {
          const cur = path[i];
          ev.currentTarget = cur;
          for (const entry of (cur.listeners[ev.type] || []).slice()) {
            if (entry.capture) continue;
            entry.fn.call(cur, ev);
            if (ev.immediateStopped) break;
          }
        }
      }
      return !ev.defaultPrevented;
    }
    focus() { this.ownerDocument.activeElement = this; this.dispatchEvent(new FakeEvent("focus")); }
    click() { this.dispatchEvent(new FakeEvent("click", { bubbles: true })); }
    getBoundingClientRect() { return { left: 20, top: 100, right: 220, bottom: 130, width: 200, height: 30 }; }
    getClientRects() { return [this.getBoundingClientRect()]; }
    scrollIntoView() {}
  }
  class FakeInputElement { static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === "INPUT"; } }
  const doc = {
    title: "Settings",
    activeElement: null,
    listeners: {},
    querySelector: sel => doc.documentElement.querySelector(sel),
    querySelectorAll: sel => doc.documentElement.querySelectorAll(sel),
    createTextNode: text => ({ textContent: String(text) }),
    createElement(tag) { return new FakeElement(tag, doc); },
    createElementNS(_ns, tag) { return new FakeElement(tag, doc); },
    addEventListener(type, fn, options) {
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      const signal = options && typeof options === "object" ? options.signal : null;
      if (signal && signal.aborted) return;
      (this.listeners[type] ||= []).push({ fn, capture });
      if (signal) signal.addEventListener("abort", () => this.removeEventListener(type, fn, capture));
    },
    removeEventListener(type, fn, options) {
      if (!this.listeners[type]) return;
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      this.listeners[type] = this.listeners[type].filter(e => !(e.fn === fn && e.capture === capture));
    },
    dispatchEvent(ev) {
      ev.currentTarget = this;
      for (const entry of (this.listeners[ev.type] || []).slice()) {
        entry.fn.call(this, ev);
        if (ev.immediateStopped) break;
      }
      return !ev.defaultPrevented;
    }
  };
  doc.hidden = false;
  doc.documentElement = new FakeElement("html", doc);
  doc.body = new FakeElement("body", doc);
  doc.documentElement.appendChild(doc.body);
  const win = {
    innerWidth: 1280,
    innerHeight: 800,
    listeners: {},
    wsT: k => k,
    addEventListener(type, fn, options) {
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      const signal = options && typeof options === "object" ? options.signal : null;
      if (signal && signal.aborted) return;
      (this.listeners[type] ||= []).push({ fn, capture });
      if (signal) signal.addEventListener("abort", () => this.removeEventListener(type, fn, capture));
    },
    removeEventListener(type, fn, options) {
      if (!this.listeners[type]) return;
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      this.listeners[type] = this.listeners[type].filter(e => !(e.fn === fn && e.capture === capture));
    },
    dispatchEvent(ev) {
      ev.currentTarget = this;
      for (const entry of (this.listeners[ev.type] || []).slice()) {
        entry.fn.call(this, ev);
        if (ev.immediateStopped) break;
      }
      return !ev.defaultPrevented;
    }
  };
  doc.defaultView = win;
  return { doc, win, FakeEvent, classes: { Node: FakeElement, Element: FakeElement, HTMLInputElement: FakeInputElement } };
}

test("settings combobox lazy-loads /support/choices once, filters, preserves custom text, and mounts in dialog", async () => {
  const { doc, win, FakeEvent } = createFakeDOM();
  let fetchCount = 0;
  let resolveFetch;
  const fetchPromise = new Promise(r => { resolveFetch = r; });
  const ctx = {
    window: win,
    document: doc,
    Event: FakeEvent,
    fetch: async (url) => {
      assert.equal(url, "/support/choices");
      fetchCount++;
      return fetchPromise;
    }
  };
  win.window = win;
  vm.runInNewContext(read("dashboard-settings-combobox.js"), ctx);
  const cb = win.WsSettingsCombobox;
  assert.ok(cb, "WsSettingsCombobox is exported on window");
  assert.equal(fetchCount, 0, "must not fetch /support/choices until opened or focused");

  const container = doc.createElement("div");
  doc.body.appendChild(container);
  let backendValue = "claude";
  const input = doc.createElement("input");
  input.className = "inp mono";
  input.setAttribute("aria-label", "small · Model");
  container.appendChild(input);

  let dirtyCount = 0;
  container.addEventListener("input", () => { dirtyCount++; });

  const ctrl = cb.attach(input, {
    getOptions: () => cb.modelOptions(backendValue).map(o => ({ ...o, tag: o.thinking ? "thinking" : "" }))
  });

  // Concurrent opens before fetch resolves trigger only one request.
  ctrl.button.click();
  ctrl.open(true);
  assert.equal(fetchCount, 1);

  resolveFetch({
    ok: true,
    json: async () => ({
      harnesses: [
        { harness: "claude", available: true, models: [{ id: "sonnet" }, { id: "opus" }, { id: "haiku" }], efforts: ["low", "medium", "high"] },
        { harness: "pi", available: true, models: [{ id: "anthropic/claude-sonnet-4-5", thinking: true }], efforts: ["off", "minimal", "high"] }
      ]
    })
  });
  await new Promise(r => setTimeout(r, 10));

  assert.equal(input.getAttribute("role"), "combobox");
  assert.equal(input.getAttribute("aria-autocomplete"), "list");
  assert.equal(input.getAttribute("aria-expanded"), "true");
  assert.equal(ctrl.popup.parentNode, doc.body, "outside dialog mounts to document.body");
  assert.equal(ctrl.popup.children.length, 3);

  // Typing filters live and preserves custom text on Enter when nothing is highlighted.
  input.value = "op";
  input.dispatchEvent(new FakeEvent("input", { bubbles: true }));
  assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), ["opus"]);

  input.value = "my-custom-model";
  input.dispatchEvent(new FakeEvent("input", { bubbles: true }));
  assert.equal(input.getAttribute("aria-expanded"), "false");
  input.dispatchEvent(new FakeEvent("keydown", { key: "Enter" }));
  assert.equal(input.value, "my-custom-model", "custom unlisted text is never overwritten");

  // Chevron toggles full unfiltered list even with existing text.
  ctrl.button.click();
  assert.equal(input.getAttribute("aria-expanded"), "true");
  assert.equal(ctrl.popup.children.length, 3);

  // Escape closes popup without reverting typed text and stops propagation.
  const esc = new FakeEvent("keydown", { key: "Escape" });
  input.dispatchEvent(esc);
  assert.equal(esc.defaultPrevented, true);
  assert.equal(esc.propagationStopped, true);
  assert.equal(input.getAttribute("aria-expanded"), "false");
  assert.equal(input.value, "my-custom-model");

  // Backend switch updates options dynamically and strips thinking badge when selecting.
  backendValue = "  PI  ";
  ctrl.button.click();
  assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), ["anthropic/claude-sonnet-4-5"]);
  assert.equal(ctrl.popup.children[0].children.length, 2, "renders option tag beside model id");
  assert.equal(ctrl.popup.children[0].children[1].textContent, "thinking", "generic option tags render beside the id");
  const dirtyBeforeSelect = dirtyCount;
  input.dispatchEvent(new FakeEvent("keydown", { key: "ArrowDown" }));
  assert.equal(input.getAttribute("aria-activedescendant"), ctrl.popup.children[0].id);
  input.dispatchEvent(new FakeEvent("keydown", { key: "Enter" }));
  assert.equal(input.value, "anthropic/claude-sonnet-4-5");
  assert.equal(dirtyCount, dirtyBeforeSelect + 1, "selecting option fires bubbling input event");
  assert.equal(fetchCount, 1, "still only one /support/choices fetch");

  // Inside <dialog>, popup mounts on the dialog itself (top layer).
  const dialog = doc.createElement("dialog");
  doc.body.appendChild(dialog);
  const dlgInput = doc.createElement("input");
  dlgInput.className = "inp mono tr-bundle-model";
  dialog.appendChild(dlgInput);
  const dlgCtrl = cb.attach(dlgInput, { getOptions: () => cb.modelOptions("claude") });
  dlgCtrl.button.click();
  assert.equal(dlgCtrl.popup.parentNode, dialog, "popup inside dialog mounts inside dialog");

  // Disabled input suppresses opening and disables chevron.
  const roInput = doc.createElement("input");
  roInput.disabled = true;
  doc.body.appendChild(roInput);
  const roCtrl = cb.attach(roInput, { getOptions: () => cb.modelOptions("claude") });
  assert.equal(roCtrl.button.disabled, true);
  roCtrl.button.click();
  roInput.dispatchEvent(new FakeEvent("keydown", { key: "ArrowDown" }));
  assert.equal(roInput.getAttribute("aria-expanded"), "false");
});

test("settings combobox degrades gracefully when /support/choices fails", async () => {
  const { doc, win, FakeEvent } = createFakeDOM();
  const ctx = {
    window: win,
    document: doc,
    Event: FakeEvent,
    fetch: async () => ({ ok: false, status: 500 })
  };
  win.window = win;
  vm.runInNewContext(read("dashboard-settings-combobox.js"), ctx);
  const cb = win.WsSettingsCombobox;
  const input = doc.createElement("input");
  doc.body.appendChild(input);
  const ctrl = cb.attach(input, { getOptions: () => cb.modelOptions("claude") });
  ctrl.button.click();
  await new Promise(r => setTimeout(r, 10));
  assert.equal(input.getAttribute("aria-expanded"), "false");
  input.value = "sonnet";
  input.dispatchEvent(new FakeEvent("input", { bubbles: true }));
  assert.equal(input.value, "sonnet");
});

test("settings stage caps width at 1280px and centers cleanly at wide and ultrawide viewports", () => {
  const css = readAssetSource("wsdashboard", "dashboard-settings.css");
  const stageBlock = css.match(/\.stage\s*\{([^}]*)\}/);
  assert.ok(stageBlock, "expected .stage rule in dashboard-settings.css");
  assert.match(stageBlock[1], /width:\s*100%/);
  assert.match(stageBlock[1], /max-width:\s*1280px/);
  assert.match(stageBlock[1], /box-sizing:\s*border-box/);
  assert.match(stageBlock[1], /margin-inline:\s*auto/);

  const wideStage = css.match(/@media\s*\(min-width:\s*1600px\)\s*\{[\s\S]*?:root\[data-mode="settings"\]\s+\.stage\s*\{([^}]*)\}/);
  assert.ok(wideStage, 'expected >=1600px :root[data-mode="settings"] .stage rule');
  assert.match(wideStage[1], /grid-column:\s*2/);
  assert.match(wideStage[1], /justify-self:\s*center/);
  assert.match(wideStage[1], /align-self:\s*stretch/);
});

test("agy subagent settings catalog, translations, enabled_when precedence, and dependent row updates", () => {
  const catalog = JSON.parse(fs.readFileSync(path.join(__dirname, "assets", "dashboard-settings-catalog.json"), "utf8"));
  const specs = new Map(catalog.map(spec => [spec.key, spec]));
  const preferSpec = specs.get("agy.prefer_native_subagent");
  const avoidSpec = specs.get("agy.avoid_agy_subagent");
  assert.ok(preferSpec && preferSpec.section === "agy" && preferSpec.control === "toggle");
  assert.ok(avoidSpec && avoidSpec.section === "agy" && avoidSpec.control === "toggle");
  assert.deepEqual(avoidSpec.enabled_when, {
    key: "agy.prefer_native_subagent",
    equals: false,
    reason: "requires_native_subagent_off"
  });

  const requiredKeys = [
    "js.settings.disabled.dependency_unmet",
    "js.settings.disabled.requires_native_subagent_off",
    "js.settings.key.agy.prefer_native_subagent.label",
    "js.settings.key.agy.prefer_native_subagent.description",
    "js.settings.key.agy.avoid_agy_subagent.label",
    "js.settings.key.agy.avoid_agy_subagent.description"
  ];
  for (const locale of ["en", "de", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) {
    const table = readLocale(locale);
    for (const k of requiredKeys) {
      assert.equal(typeof table[k], "string", `${locale} missing ${k}`);
      assert.ok(table[k].length > 0, `${locale} empty ${k}`);
    }
  }

  const source = readSettingsSource();
  const rowsSource = readRowsSource();
  const extract = fn => source.match(new RegExp(`\\n {2,4}function ${fn}\\([^)]*\\) \\{[\\s\\S]*?\\n {2,4}\\}`))[0];
  const snippet = [
    extract("isCompanionSection"),
    extract("enabledWhenMet"),
    extract("baseEditable"),
    extract("editable"),
    "({enabledWhenMet, baseEditable, editable})"
  ].join("\n");

  const makeEntry = (key, value, overrides = {}) => Object.assign({
    key, value, type: "boolean", editable: true, selectors: {}, layers: []
  }, overrides);

  const evalCase = (opts) => {
    const scope = opts.scope;
    const selection = opts.selection || {scope, target: "t"};
    const extension = opts.extension || {};
    const snapshot = {entries: opts.entries};
    const content = opts.content || {querySelectorAll: () => []};
    const renderRow = opts.renderRow || (() => ({}));
    const matches = opts.matches || (() => true);
    const activeSection = opts.section || "agy";
    const core = vm.runInNewContext(snippet, { state: {scope, selection, snapshot, activeSection}, extension });
    const rowsWin = { wsT: k => k };
    vm.runInNewContext(rowsSource, { window: rowsWin, document: {}, Map, Set });
    const rowsMod = rowsWin.WsSettingsRows.create({
      getScope: () => scope,
      getSelection: () => selection,
      getSnapshot: () => snapshot,
      extension,
      catalog,
      content,
      renderRow,
      matches,
      baseEditable: core.baseEditable,
      enabledWhenMet: core.enabledWhenMet,
      editable: core.editable
    });
    return {
      enabledWhenMet: core.enabledWhenMet,
      baseEditable: core.baseEditable,
      editable: core.editable,
      refreshDependentRows: rowsMod.refreshDependentRows,
      rowReason: rowsMod.rowReason
    };
  };

  // Builtin beats enabled_when.
  let h = evalCase({scope: "builtin", entries: [makeEntry("agy.prefer_native_subagent", true), makeEntry("agy.avoid_agy_subagent", true)]});
  assert.equal(h.editable(h_entry(true), avoidSpec), false);
  assert.equal(h.rowReason(h_entry(true), avoidSpec), "builtin_read_only");

  function h_entry(ed, disabled_reason = "") {
    return makeEntry("agy.avoid_agy_subagent", true, {editable: ed, disabled_reason});
  }

  // Server entry.disabled_reason (session scope_unsupported) beats enabled_when.
  h = evalCase({scope: "session", entries: [makeEntry("agy.prefer_native_subagent", true), h_entry(false, "scope_unsupported")]});
  assert.equal(h.editable(h_entry(false, "scope_unsupported"), avoidSpec), false);
  assert.equal(h.rowReason(h_entry(false, "scope_unsupported"), avoidSpec), "scope_unsupported");

  // Repo inspection without extension.editable beats enabled_when.
  h = evalCase({scope: "repo", entries: [makeEntry("agy.prefer_native_subagent", true), h_entry(true)]});
  assert.equal(h.editable(h_entry(true), avoidSpec), false);
  assert.equal(h.rowReason(h_entry(true), avoidSpec), "repo_read_only");

  // Editable repo/project with prefer_native_subagent === true triggers dependency lock.
  for (const [scope, extension] of [["project", {}], ["repo", {editable: () => true}]]) {
    h = evalCase({scope, extension, entries: [makeEntry("agy.prefer_native_subagent", true), h_entry(true)]});
    assert.equal(h.editable(h_entry(true), avoidSpec), false);
    assert.equal(h.rowReason(h_entry(true), avoidSpec), "requires_native_subagent_off");
  }

  // Effective value === false unlocks agy.avoid_agy_subagent.
  h = evalCase({scope: "project", entries: [makeEntry("agy.prefer_native_subagent", false), h_entry(true)]});
  assert.equal(h.editable(h_entry(true), avoidSpec), true);

  // refreshDependentRows replaces only the dependent row, not unrelated rows.
  let replaced = 0, unrelatedReplaced = 0;
  const avoidRow = {dataset: {configKey: "agy.avoid_agy_subagent"}, replaceWith(n) { replaced++; avoidRow._next = n; }};
  const unrelatedRow = {dataset: {configKey: "agy.stall_log_check"}, replaceWith() { unrelatedReplaced++; }};
  h = evalCase({
    scope: "project",
    entries: [makeEntry("agy.prefer_native_subagent", false), h_entry(true)],
    content: {querySelectorAll: () => [avoidRow, unrelatedRow]},
    renderRow: (entry, spec) => ({entry, spec})
  });
  h.refreshDependentRows("agy.prefer_native_subagent");
  assert.equal(replaced, 1);
  assert.equal(unrelatedReplaced, 0);
  assert.equal(avoidRow._next.entry.key, "agy.avoid_agy_subagent");
});

test("agy subagent settings DOM lifecycle: renderRow lock badge, makeSubmit toggle off/on, editable filter, and repo draft deferral", async () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const rowsSource = readRowsSource();
  const tierMatrixSource = read("dashboard-settings-tier-matrix.js");
  const source = readSettingsSource();
  const flush = () => new Promise(r => setImmediate(r));

  async function mountSettings({ scope, initialPrefer = true, extension = {}, onSet }) {
    const { doc, win, FakeEvent } = createFakeDOM();
    const view = doc.createElement("div");
    view.setAttribute("data-settings-view", "1");
    const search = doc.createElement("input");
    search.setAttribute("data-settings-search", "1");
    const count = doc.createElement("span");
    count.setAttribute("data-settings-count", "1");
    const targetDisplay = doc.createElement("span");
    targetDisplay.setAttribute("data-settings-target-display", "1");
    targetDisplay.append(doc.createElement("span"), doc.createElement("code"));
    const precedence = doc.createElement("div");
    precedence.setAttribute("data-settings-precedence", "1");
    const sectionsNav = doc.createElement("nav");
    sectionsNav.setAttribute("data-settings-sections", "1");
    const filtersBar = doc.createElement("div");
    filtersBar.setAttribute("data-settings-filters", "1");
    const content = doc.createElement("div");
    content.setAttribute("data-settings-content", "1");
    const proposal = doc.createElement("div");
    proposal.setAttribute("data-settings-proposal", "1");
    view.append(search, count, targetDisplay, precedence, sectionsNav, filtersBar, content, proposal);
    doc.body.appendChild(view);

    const makeSnapEntry = (key, value, overrides = {}) => Object.assign({
      key,
      value,
      default: true,
      type: "boolean",
      editable: true,
      selectors: {},
      layers: [{ scope: "builtin", value: true }, { scope, selected: value === true ? undefined : value }]
    }, overrides);

    let preferVal = initialPrefer;
    const initialEntries = [
      makeSnapEntry("agy.prefer_native_subagent", initialPrefer),
      makeSnapEntry("agy.avoid_agy_subagent", true),
      makeSnapEntry("agy.stall_log_check", false, { default: false })
    ];

    win.window = win;
    win.parent = {
      location: { hash: "" },
      document: doc,
      postMessage() {}
    };
    win.WsShell = shell;
    win.WsSettingsCatalog = catalog;
    win.WsSettingsExtension = extension;

    const url = new URL(`http://localhost:19544/settings?scope=${scope}&target=t1&worktree=wt1&frame=1`);
    const ctx = {
      window: win,
      document: doc,
      location: url,
      URLSearchParams,
      Map,
      Set,
      Event: FakeEvent,
      fetch: async (reqUrl, opts) => {
        if (String(reqUrl).startsWith("/api/config/snapshot")) {
          return {
            ok: true,
            status: 200,
            json: async () => ({
              scope,
              target: "t1",
              context: { worktree: "wt1", session: "" },
              entries: initialEntries
            })
          };
        }
        if (String(reqUrl) === "/api/config/set") {
          const body = JSON.parse(opts.body);
          preferVal = body.value;
          if (onSet) onSet(body);
          const fresh = makeSnapEntry(body.key, preferVal, {
            layers: [{ scope: "builtin", value: true }, { scope, selected: preferVal }]
          });
          return { ok: true, status: 200, json: async () => ({ entry: fresh, warnings: [] }) };
        }
        throw new Error("unexpected fetch " + reqUrl);
      }
    };
    vm.createContext(ctx);
    runSettingsCore(ctx);
    vm.runInContext(source, ctx);
    await flush();

    // Navigate to adapters -> agy.
    const adaptersBtn = sectionsNav.querySelectorAll("[data-settings-section]")
      .find(b => b.dataset.settingsSection === "adapters");
    adaptersBtn.click();
    const agyTab = content.querySelectorAll(".subtab")
      .find(b => b.textContent.includes("js.settings.section.agy"));
    agyTab.click();

    const rowFor = key => content.querySelectorAll(".krow").find(r => r.dataset.configKey === key);
    const submitToggle = async (key) => {
      const row = rowFor(key);
      const toggle = row.querySelector(".tg");
      const form = row.querySelector("form");
      toggle.click();
      form.dispatchEvent(new FakeEvent("submit", { bubbles: true }));
      await flush();
    };
    return { content, filtersBar, rowFor, submitToggle, FakeEvent };
  }

  // 1. Project scope: initially prefer=true locks avoid row with requires_native_subagent_off badge;
  //    toggling false -> unlocks in DOM without rebuilding unrelated row; toggling true -> locks again.
  const proj = await mountSettings({ scope: "project", initialPrefer: true });
  let avoidRow = proj.rowFor("agy.avoid_agy_subagent");
  const stallBefore = proj.rowFor("agy.stall_log_check");
  assert.equal(avoidRow.querySelector(".tg").disabled, true);
  assert.equal(avoidRow.querySelector(".tag.lock").textContent, "js.settings.disabled.requires_native_subagent_off");

  await proj.submitToggle("agy.prefer_native_subagent");
  avoidRow = proj.rowFor("agy.avoid_agy_subagent");
  assert.equal(avoidRow.querySelector(".tg").disabled, false);
  assert.equal(avoidRow.querySelector(".tag.lock"), null);
  assert.equal(proj.rowFor("agy.stall_log_check"), stallBefore, "unrelated row must not be rebuilt");

  await proj.submitToggle("agy.prefer_native_subagent");
  avoidRow = proj.rowFor("agy.avoid_agy_subagent");
  assert.equal(avoidRow.querySelector(".tg").disabled, true);
  assert.equal(avoidRow.querySelector(".tag.lock").textContent, "js.settings.disabled.requires_native_subagent_off");

  // 2. Editable filter: toggling prefer false inserts avoid row, toggling back removes it.
  const editableFilterBtn = proj.filtersBar.querySelectorAll(".fchip")
    .find(b => b.textContent === "js.settings.filter.editable");
  editableFilterBtn.click();
  assert.equal(proj.rowFor("agy.avoid_agy_subagent"), undefined);
  await proj.submitToggle("agy.prefer_native_subagent");
  assert.ok(proj.rowFor("agy.avoid_agy_subagent"), "dependent row appears under editable filter");
  await proj.submitToggle("agy.prefer_native_subagent");
  assert.equal(proj.rowFor("agy.avoid_agy_subagent"), undefined, "dependent row disappears under editable filter");

  // 3. Repo draft proposal queueing (extension.submit returns Promise.resolve({})):
  //    must not mutate snapshot.entries or prematurely unlock agy.avoid_agy_subagent.
  const queuedOps = [];
  const repo = await mountSettings({
    scope: "repo",
    initialPrefer: true,
    extension: {
      editable: () => true,
      submit: (op) => {
        queuedOps.push(op);
        return Promise.resolve({});
      }
    }
  });
  let repoAvoid = repo.rowFor("agy.avoid_agy_subagent");
  assert.equal(repoAvoid.querySelector(".tg").disabled, true);
  await repo.submitToggle("agy.prefer_native_subagent");
  assert.equal(queuedOps.length, 1);
  assert.equal(queuedOps[0].value, false);
  repoAvoid = repo.rowFor("agy.avoid_agy_subagent");
  assert.equal(repoAvoid.querySelector(".tg").disabled, true, "draft queueing must not unlock dependent row before snapshot update");
  assert.equal(repoAvoid.querySelector(".tag.lock").textContent, "js.settings.disabled.requires_native_subagent_off");
});

test("modal settings iframe owns navigation, close, and Escape precedence", () => {
  function mount(modal) {
    const messages = [], keys = [], close = {};
    const search = {value: "", dispatchEvent() { this.cleared = true; }};
    const root = {setAttribute(name) { this[name] = true; }};
    const doc = {
      documentElement: root,
      querySelector(selector) {
        if (selector === "[data-settings-view]") return view;
        if (selector === "dialog[open]") return this.dialog;
        return null;
      },
      addEventListener(type, fn, capture) {
        if (type === "keydown") keys.push({fn, capture});
      }
    };
    const view = {
      hasAttribute: () => false,
      querySelector(selector) {
        if (selector === "[data-settings-search]") return search;
        if (selector === "[data-settings-close]") return {addEventListener(type, fn) { close.click = fn; }};
        return {};
      }
    };
    const win = {
      parent: {
        location: {hash: "#project=parent"},
        document: doc,
        postMessage(message, target) { messages.push({message, target}); }
      },
      WsShell: shell, WsSettingsCatalog: [], addEventListener() {}
    };
    const location = new URL(origin + "/settings?frame=1" + (modal ? "&modal=1" : "") + "#project=iframe");
    let source = readSettingsSource().split("  var renderer = window.WsSettingsRender.create(shared, sectionsUI);")[0];
    source += "window.testScopeHref = sectionsUI.scopeHref; window.testNavigate = navigate; })();";
    vm.runInNewContext(source, {window: win, document: doc, location, URLSearchParams, Map, Set,
      Event: class {constructor(type) { this.type = type; }}});
    function key(fields = {}) {
      const event = Object.assign({key: "Escape", preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this.stopped = true; }}, fields);
      for (const listener of keys.filter(k => k.capture)) listener.fn(event);
      if (!event.stopped) for (const listener of keys.filter(k => !k.capture)) listener.fn(event);
      return event;
    }
    return {win, doc, root, search, close, messages, key};
  }

  const m = mount(true);
  assert.equal(m.root["data-settings-modal"], true);
  assert.equal(new URL(m.win.testScopeHref("project"), origin).searchParams.get("target"), "iframe");
  m.win.testNavigate("/settings?scope=global#project=iframe");
  assert.deepEqual(JSON.parse(JSON.stringify(m.messages.pop())), {
    message: {wsShell: "settings-navigate", href: "/settings?scope=global#project=iframe"}, target: origin
  });
  m.close.click();
  assert.equal(m.messages.pop().message.wsShell, "settings-close");
  m.key({key: "`", code: "Backquote", ctrlKey: true});
  assert.equal(m.messages.length, 0);
  let open = true;
  m.win.WsSettingsCombobox = {closeActive() { const was = open; open = false; return was; }};
  assert.equal(m.key().defaultPrevented, true);
  assert.equal(m.messages.length, 0);
  m.doc.dialog = {};
  m.key(); // Native dialog cancel owns this key.
  assert.equal(m.messages.length, 0);
  m.doc.dialog = null;
  m.search.value = "filter";
  m.key({target: m.search});
  assert.equal(m.search.value, "");
  assert.equal(m.search.cleared, true);
  assert.equal(m.messages.length, 0);
  m.key({repeat: true});
  assert.equal(m.messages.length, 0);
  m.key();
  assert.deepEqual(JSON.parse(JSON.stringify(m.messages.pop().message)), {wsShell: "settings-close"});

  const frame = mount(false);
  assert.equal(frame.root["data-settings-modal"], undefined);
  assert.equal(new URL(frame.win.testScopeHref("project"), origin).searchParams.get("target"), "parent");
  frame.key();
  assert.equal(frame.messages.pop().message.key, "esc");
  frame.win.testNavigate("/settings?scope=global");
  assert.equal(frame.messages.pop().message.wsShell, "nav");
});

test("settings combobox offers the pickers' models beside the harnesses, with their availability", async () => {
  const { doc, win, FakeEvent } = createFakeDOM();
  const ctx = {
    window: win,
    document: doc,
    Event: FakeEvent,
    fetch: async () => ({
      ok: true,
      json: async () => ({
        harnesses: [{ harness: "claude", available: true, models: [{ id: "sonnet" }], efforts: ["low"] }],
        pickers: [{ harness: "werk", available: false, error: "no key", models: [{ id: "vendor/m", thinking: true }], efforts: ["low", "high"] }]
      })
    })
  };
  win.window = win;
  vm.runInNewContext(read("dashboard-settings-combobox.js"), ctx);
  const cb = win.WsSettingsCombobox;
  await cb.loadChoices();
  assert.equal(JSON.stringify(cb.backendOptions().map(o => o.id)), JSON.stringify(["claude", "werk"]));
  assert.equal(cb.backendOptions()[1].unavailable, true, "a picker harness that is not available yet says so");
  assert.equal(JSON.stringify(cb.modelOptions("werk")), JSON.stringify([{ id: "openrouter vendor/m", thinking: true }]));
  assert.equal(JSON.stringify(cb.effortOptions("werk").map(e => e.id)), JSON.stringify(["", "low", "high"]));
});

test("settings combobox asks again when a picker's model list is still being fetched and refreshes the open list", async () => {
  const { doc, win, FakeEvent } = createFakeDOM();
  const answers = [
    { harnesses: [{ harness: "claude", available: true, models: [], efforts: [] }], pickers_pending: true },
    { harnesses: [{ harness: "claude", available: true, models: [], efforts: [] }], pickers: [{ harness: "werk", available: true, models: [{ id: "vendor/m" }, { id: "vendor/n" }], efforts: ["low"] }] }
  ];
  let fetches = 0;
  const timers = [];
  const ctx = {
    window: win,
    document: doc,
    Event: FakeEvent,
    setTimeout: fn => { timers.push(fn); },
    fetch: async () => ({ ok: true, json: async () => answers[Math.min(fetches++, answers.length - 1)] })
  };
  win.window = win;
  vm.runInNewContext(read("dashboard-settings-combobox.js"), ctx);
  const cb = win.WsSettingsCombobox;

  const container = doc.createElement("div");
  doc.body.appendChild(container);
  const input = doc.createElement("input");
  input.className = "inp mono";
  input.setAttribute("aria-label", "werk · Model");
  container.appendChild(input);
  const ctrl = cb.attach(input, { getOptions: () => cb.modelOptions("werk") });

  // The picker is opened while the first, pending answer has no models.
  ctrl.button.click();
  await new Promise(r => setImmediate(r));
  assert.equal(fetches, 1);
  assert.equal(cb.modelOptions("werk").length, 0, "the first answer has no picker yet");
  assert.equal(input.getAttribute("aria-expanded"), "false", "nothing to list yet");
  assert.equal(timers.length, 1, "a pending answer schedules one retry");

  // The retry fires on its own; the open picker re-renders with no further
  // interaction from the test or the user.
  timers.shift()();
  await new Promise(r => setImmediate(r));
  assert.equal(fetches, 2);
  assert.equal(input.getAttribute("aria-expanded"), "true", "the open picker opens once its models arrive");
  assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), ["openrouter vendor/m", "openrouter vendor/n"]);
  assert.equal(timers.length, 0, "an answer that is not pending schedules no retry");
});


test("tier models distinguish endpoints and preserve inherited providers", async () => {
  const win = {};
  vm.runInNewContext(read("dashboard-settings-combobox.js"), {window: win,
    fetch: async () => ({ok: true, json: async () => ({harnesses: [{harness: "werk",
      model_providers: ["openrouter", "openai", "local/office", "local/home"],
      models: [{id: "same", provider: "local/office"}, {id: "same", provider: "local/home"},
        {id: "same", provider: "openai"}, {id: "same", provider: "openrouter"}]}]})})});
  const cb = win.WsSettingsCombobox;
  await cb.loadChoices();
  assert.deepEqual(Array.from(cb.modelOptions("werk"), m => m.id),
    ["local/office same", "local/home same", "openai same", "openrouter same"]);
  for (const provider of ["local/office", "local/home", "openai", "openrouter"]) {
    assert.equal(cb.modelSelection(cb.modelKey("same", provider)).provider, provider);
    assert.equal(cb.modelSelection("edited-model", provider).provider, provider);
    assert.equal(cb.modelSelection("openrouter same", provider).provider, "openrouter");
  }
});

test("lead model picks retain endpoint identity for spawning and active-lead switching", () => {
  const source = readAssetSource("wsdashboard", "dashboard-lead-permissions.js");
  const helpers = source.slice(source.indexOf("  function leadModelKey("), source.indexOf("  function leadEfforts("));
  const harness = {model_providers: ["openrouter", "local/office", "local/home"], models: [
    {id: "same"}, {id: "same", provider: "local/office"}, {id: "same", provider: "local/home"}
  ]};
  const ctx = {supHarness: () => harness};
  vm.createContext(ctx);
  vm.runInContext(helpers, ctx);
  assert.deepEqual(Array.from(ctx.leadModels("werk", "", true)), ["same", "local/office same", "local/home same"]);
  for (const provider of ["local/office", "local/home"]) {
    const chosen = ctx.leadModelPick(ctx.leadModelKey("same", provider));
    assert.equal(chosen.provider, provider);
    assert.equal(chosen.model, "same");
    assert.deepEqual(Array.from(ctx.leadModels("werk", provider, false)), ["same"]);
    assert.match(ctx.leadModelChoices("werk", "", true).find(m => m.value === provider + " same").provider, new RegExp(provider));
  }
});

test("werk bundle and profile provider choices and i18n keys are wired across locales", async () => {
  const win = {};
  vm.runInNewContext(read("dashboard-settings-combobox.js"), {window: win,
    fetch: async () => ({ok: true, json: async () => ({harnesses: [
      {harness: "claude", models: [{id: "sonnet"}]},
      {harness: "werk",
        model_providers: ["openrouter", "openai", "local/office"],
        models: [{id: "m1", provider: "local/home"}, {id: "m2", provider: "openai"}]}
    ]})})});
  const cb = win.WsSettingsCombobox;
  await cb.loadChoices();
  assert.deepEqual(Array.from(cb.providerOptions("werk")), ["openrouter", "openai", "local/office", "local/home"]);
  assert.deepEqual(Array.from(cb.providerOptions("claude")), []);

  const locales = ["en", "ko", "ja", "zh-Hans", "zh-Hant", "de", "es", "fr", "it", "pt-BR", "ru"];
  const keys = [
    "js.settings.tier_routing.provider",
    "js.settings.tier_routing.provider.default",
    "js.settings.profile.provider"
  ];
  for (const locale of locales) {
    const table = readLocale(locale);
    for (const key of keys) {
      assert.equal(typeof table[key], "string", `${locale} missing ${key}`);
      assert.ok(table[key].trim().length > 0, `${locale} empty ${key}`);
    }
  }
  const tiersJS = read("dashboard-settings-tiers-bundle-modal.js");
  assert.match(tiersJS, /tr-bundle-provider/);
  assert.match(tiersJS, /providerOptions\("werk"\)/);
  const extrasJS = read("dashboard-settings-extras.js");
  assert.match(extrasJS, /js\.settings\.profile\.provider/);
});

test("tier routing is its own settings page with the graph editor above the expose toggle and guidance", () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const rows = catalog.filter(spec => spec.section === "tier_routing").map(spec => [spec.key, spec.control, spec.surface || ""]);
  assert.deepEqual(rows, [
    ["agent.tier_routing", "tier_routing", ""],
    ["agent.tier_routing_badges", "text", "tier_routing"],
    ["agent.tier_routing_tier_badges", "text", "tier_routing"],
    ["agent.tier_routing_expose", "toggle", ""],
    ["agent.tier_routing_guidance", "textarea", ""],
    ["agent.reject_bare_spawn_tier", "toggle", ""],
    ["agent.tier_routing_dynamic", "toggle", "unimplemented"],
    ["agent.tier_routing_dynamic_classifier", "text", "deprecated"],
    ["agent.tier_aliases", "text", "deprecated"]
  ]);
  assert.equal(catalog.filter(spec => spec.section === "agents" && spec.key.startsWith("agent.tier_")).length, 0);
  const source = readSettingsSource();
  assert.match(source, /var sections = \["account", "http_auth", "voice", "tiers", "tier_routing", "agents", "workflow", "execution", "compaction", "review", "prompts", "appearance", "scenery",/);
  const keys = [
    "js.settings.section.tier_routing",
    "js.settings.section_note.tier_routing",
    "js.settings.key.agent.tier_routing_expose.label",
    "js.settings.key.agent.tier_routing_expose.description",
    "js.settings.key.agent.tier_routing_guidance.label",
    "js.settings.key.agent.tier_routing_guidance.description",
    "js.settings.key.agent.reject_bare_spawn_tier.label",
    "js.settings.key.agent.reject_bare_spawn_tier.description",
    "js.settings.key.agent.tier_routing_dynamic.label",
    "js.settings.key.agent.tier_routing_dynamic.description",
    "js.settings.key.agent.tier_routing_dynamic_classifier.label",
    "js.settings.key.agent.tier_routing_dynamic_classifier.description",
    "js.settings.tier_routing.aliases_banner",
    "js.settings.tier_routing.aliases_clear"
  ];
  for (const locale of ["en", "ko", "ja", "zh-Hans", "zh-Hant", "de", "es", "fr", "it", "pt-BR", "ru"]) {
    const table = readLocale(locale);
    for (const key of keys) {
      assert.equal(typeof table[key], "string", `${locale} is missing ${key}`);
      assert.notEqual(table[key].trim(), "", `${locale} has an empty ${key}`);
    }
    assert.match(table["js.settings.tier_routing.aliases_banner"], /\{0\}/, `${locale} banner drops its placeholder`);
    assert.doesNotMatch(table["js.settings.key.agent.tier_aliases.description"], /pi\.large/, `${locale} names the retired pi harness`);
  }
  assert.equal(readLocale("ko")["js.settings.section.tier_routing"], "티어 라우팅");
  assert.equal(readLocale("ko")["js.settings.tier_routing.aliases_clear"], "비우기");
  assert.equal(readLocale("en")["js.settings.tier_routing.aliases_clear"], "Clear");

  const l1UxKeys = [
    "js.settings.tier_routing.bare_bypass.label",
    "js.settings.tier_routing.bare_bypass.locked_hint",
    "js.settings.tier_routing.legend.dest",
    "js.settings.tier_routing.tip.final_dest",
    "js.settings.tier_routing.insp.follow",
    "js.settings.tier_routing.insp.none",
    "js.settings.tier_routing.group.nodes",
    "js.settings.tier_routing.kind.user",
    "js.settings.tier_routing.caller_node_hint",
    "js.settings.tier_routing.caller_node_project_hint",
    "js.settings.tier_routing.caller_parent_hint",
    "js.settings.tier_routing.drop.node_caller",
    "js.settings.tier_routing.read_only_discover",
    "js.settings.tier_routing.group.new_hint",
    "js.settings.tier_routing.open_scope",
    "js.settings.tier_routing.group.initial_target",
    "js.settings.tier_routing.group.target_caller",
    "js.settings.tier_routing.group.caller_hint",
    "js.settings.tier_routing.group.caller_project_hint",
    "js.settings.tier_routing.group.target_hint",
    "js.settings.tier_routing.name_reserved"
  ];
  const harnessNeutralKeys = [
    "js.settings.tier_routing.caller.title",
    "js.settings.tier_routing.caller.sub",
    "js.settings.tier_routing.bare.caller",
    "js.settings.tier_routing.live_trace",
    "js.settings.tier_routing.trace_caller",
    "js.settings.tier_routing.group.target_caller",
    "js.settings.tier_routing.caller_node_hint",
    "js.settings.tier_routing.caller_node_project_hint",
    "js.settings.tier_routing.group.caller_hint",
    "js.settings.tier_routing.group.caller_project_hint",
    "js.settings.tier_routing.drop.caller"
  ];
  for (const locale of ["en", "ko", "ja", "zh-Hans", "zh-Hant", "de", "es", "fr", "it", "pt-BR", "ru"]) {
    const table = readLocale(locale);
    for (const key of l1UxKeys) {
      assert.equal(typeof table[key], "string", `${locale} is missing ${key}`);
      assert.notEqual(table[key].trim(), "", `${locale} has an empty ${key}`);
    }
    for (const key of harnessNeutralKeys) {
      assert.doesNotMatch(table[key], /\{[01]\}/, `${locale} ${key} still interpolates a harness`);
    }
    for (const key of ["js.settings.tier_routing.caller_parent_hint", "js.settings.tier_routing.drop.node_caller"]) {
      assert.match(table[key], /\{0\}/, `${locale} ${key} drops its pointer placeholder`);
      assert.doesNotMatch(table[key], /\{1\}/, `${locale} ${key} still interpolates a harness`);
    }
  }
  assert.equal(readLocale("en")["js.settings.tier_routing.insp.follow"], "Inherit default (*)");
  assert.equal(readLocale("ko")["js.settings.tier_routing.insp.follow"], "기본값(*) 따름");
  assert.equal(readLocale("en")["js.settings.tier_routing.insp.none"], "Caller (no pointer)");
  assert.equal(readLocale("ko")["js.settings.tier_routing.insp.none"], "Caller (호출자 하네스 유지)");
});

test("tier routing page hides agent.tier_aliases and offers a clear banner only while a value is stored", async () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const rowsSource = readRowsSource();
  const tierMatrixSource = read("dashboard-settings-tier-matrix.js");
  const source = readSettingsSource();
  const flush = () => new Promise(r => setImmediate(r));

  async function mount({ aliases }) {
    const { doc, win, FakeEvent } = createFakeDOM();
    const view = doc.createElement("div");
    view.setAttribute("data-settings-view", "1");
    const search = doc.createElement("input");
    search.setAttribute("data-settings-search", "1");
    const count = doc.createElement("span");
    count.setAttribute("data-settings-count", "1");
    const targetDisplay = doc.createElement("span");
    targetDisplay.setAttribute("data-settings-target-display", "1");
    targetDisplay.append(doc.createElement("span"), doc.createElement("code"));
    const precedence = doc.createElement("div");
    precedence.setAttribute("data-settings-precedence", "1");
    const sectionsNav = doc.createElement("nav");
    sectionsNav.setAttribute("data-settings-sections", "1");
    const filtersBar = doc.createElement("div");
    filtersBar.setAttribute("data-settings-filters", "1");
    const content = doc.createElement("div");
    content.setAttribute("data-settings-content", "1");
    view.append(search, count, targetDisplay, precedence, sectionsNav, filtersBar, content);
    doc.body.appendChild(view);

    const entry = (key, value, extra = {}) => Object.assign({
      key, value, default: value, type: "string", editable: true, selectors: {},
      layers: [{ scope: "builtin", value }, { scope: "global" }]
    }, extra);
    const aliasEntry = selected => entry("agent.tier_aliases", selected || "", {
      default: "",
      layers: [{ scope: "builtin", value: "" }, { scope: "global", selected, value: selected }]
    });
    const entries = [
      entry("agent.tier_routing_expose", "off", { enum: ["on", "off"] }),
      entry("agent.tier_routing_guidance", ""),
      entry("agent.reject_bare_spawn_tier", false, {type: "boolean"}),
      entry("agent.tier_routing_dynamic", false, { type: "boolean" }),
      entry("agent.tier_routing_dynamic_classifier", ""),
      entry("agent.tier_routing", {}, { type: "object" }),
      aliasEntry(aliases),
      entry("agent.child_waiting_days", 15, { type: "integer" })
    ];

    const resets = [];
    win.window = win;
    win.parent = { location: { hash: "" }, document: doc, postMessage() {} };
    win.WsShell = shell;
    win.WsSettingsCatalog = catalog;
    win.WsSettingsExtension = {};
    win.WsSettingsTierRouting = {
      render: () => { const node = doc.createElement("div"); node.dataset.tierRoutingEditor = "1"; return node; }
    };
    const url = new URL("http://localhost:19544/settings?scope=global&frame=1");
    const ctx = {
      window: win, document: doc, location: url, URLSearchParams, Map, Set, Event: FakeEvent,
      fetch: async (reqUrl, opts) => {
        if (String(reqUrl).startsWith("/api/config/snapshot")) {
          return { ok: true, status: 200, json: async () => ({ scope: "global", target: "", context: { worktree: "", session: "" }, entries }) };
        }
        if (String(reqUrl) === "/api/config/reset") {
          const body = JSON.parse(opts.body);
          resets.push(body);
          return { ok: true, status: 200, json: async () => ({ entry: aliasEntry(undefined) }) };
        }
        throw new Error("unexpected fetch " + reqUrl);
      }
    };
    vm.createContext(ctx);
    runSettingsCore(ctx);
    vm.runInContext(source, ctx);
    await flush();
    const nav = name => sectionsNav.querySelectorAll("[data-settings-section]").find(b => b.dataset.settingsSection === name);
    const open = name => nav(name).click();
    const rowKeys = () => content.querySelectorAll(".krow").map(r => r.dataset.configKey);
    const banner = () => content.querySelector("[data-settings-tier-aliases]");
    return { sectionsNav, content, nav, open, rowKeys, banner, resets, count };
  }

  // Unset: no banner, no aliases row on any page, and the page order holds.
  const unset = await mount({ aliases: undefined });
  const order = unset.sectionsNav.querySelectorAll("[data-settings-section]").map(b => b.dataset.settingsSection);
  assert.equal(order[order.indexOf("tiers") + 1], "tier_routing");
  unset.open("tier_routing");
  assert.deepEqual(unset.rowKeys(), ["agent.tier_routing_expose", "agent.tier_routing_guidance", "agent.reject_bare_spawn_tier"]);
  assert.ok(unset.content.querySelector("[data-tier-routing-editor]"), "the graph editor renders above the knobs");
  assert.equal(unset.banner(), null);
  unset.open("agents");
  assert.ok(!unset.rowKeys().some(key => key.startsWith("agent.tier_")), "no tier routing row is left on the agents page");
  assert.ok(unset.rowKeys().includes("agent.child_waiting_days"));
  assert.equal(unset.banner(), null);

  // Set: the banner shows the value and scope, the row stays hidden and
  // uncounted, and Clear resets the key, patches the snapshot, and hides it.
  const set = await mount({ aliases: "mockup=werk.large" });
  set.open("tier_routing");
  assert.ok(!set.rowKeys().includes("agent.tier_aliases"));
  assert.equal(set.nav("tier_routing").querySelector(".cnt").textContent, "", "a deprecated row adds no section badge");
  const banner = set.banner();
  assert.ok(banner, "a stored alias shows the clear banner");
  assert.ok(banner.classList.contains("tier-legacy"));
  const clear = banner.querySelector("[data-settings-tier-aliases-clear]");
  assert.equal(clear.textContent, "js.settings.tier_routing.aliases_clear");
  assert.equal(clear.disabled, false);
  clear.click();
  await flush();
  await flush();
  assert.equal(set.resets.length, 1);
  assert.equal(set.resets[0].key, "agent.tier_aliases");
  assert.equal(set.resets[0].scope, "global");
  assert.deepEqual(set.resets[0].selectors, {});
  assert.equal(set.banner(), null, "the banner hides once the value is cleared");
  set.open("agents");
  set.open("tier_routing");
  assert.equal(set.banner(), null, "the cleared value stays cleared in the patched snapshot");
});

test("companion settings Memory / Soul drawer supports persona/profile edits, scrubber approval queue, episodes FTS5 search & prune, and ZIP sync", async () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const rowsSource = readRowsSource();
  const tierMatrixSource = read("dashboard-settings-tier-matrix.js");
  const settingsSource = readSettingsSource();
  const companionSource = [
    "dashboard-companion-scenes.js", "dashboard-settings-companion.js",
    "dashboard-vrm-discovery.js",
    "dashboard-settings-companion-packs.js",
    "dashboard-settings-companion-sources.js",
    "dashboard-settings-companion-soul.js",
    "dashboard-settings-companion-memory-queue.js"
  ].map(read).join("\n;\n");
  const flush = () => new Promise(resolve => setImmediate(resolve));

  const { doc, win, FakeEvent } = createFakeDOM();
  doc.createElementNS = (_ns, tag) => doc.createElement(tag);
  const origCreate = doc.createElement.bind(doc);
  doc.createElement = tag => {
    const el = origCreate(tag);
    if (tag === "select") {
      el.add = opt => el.appendChild(opt);
    }
    return el;
  };
  class Option {
    constructor(text, value, _defaultSelected, selected) {
      const opt = origCreate("option");
      opt.textContent = text;
      opt.value = value;
      opt.selected = !!selected;
      return opt;
    }
  }

  const view = doc.createElement("main");
  view.setAttribute("data-settings-view", "1");
  const search = doc.createElement("input");
  search.setAttribute("data-settings-search", "1");
  const count = doc.createElement("span");
  count.setAttribute("data-settings-count", "1");
  const targetDisplay = doc.createElement("div");
  targetDisplay.setAttribute("data-settings-target-display", "1");
  targetDisplay.append(doc.createElement("span"), doc.createElement("code"));
  const precedence = doc.createElement("div");
  precedence.setAttribute("data-settings-precedence", "1");
  const sectionsNav = doc.createElement("nav");
  sectionsNav.setAttribute("data-settings-sections", "1");
  const filtersBar = doc.createElement("div");
  filtersBar.setAttribute("data-settings-filters", "1");
  const content = doc.createElement("div");
  content.setAttribute("data-settings-content", "1");
  view.append(search, count, targetDisplay, precedence, sectionsNav, filtersBar, content);
  doc.body.appendChild(view);

  const values = {
    "dashboard.companion_level": "avatar",
    "dashboard.companion_director": "rules",
    "dashboard.companion_pack": "default",
    "dashboard.companion_preset": "werkschaft-d1",
    "dashboard.companion_soul": "default",
    "dashboard.companion_soul_dir": ""
  };
  const makeEntry = key => {
    const spec = catalog.find(s => s.key === key);
    const val = values[key];
    return {
      key,
      value: val,
      default: key === "dashboard.companion_level" ? "off" : "",
      type: spec?.control === "toggle" ? "boolean" : "string",
      enum: key === "dashboard.companion_window_mode" ? ["bottom", "scene-front", "menu-slot", "menu-full"] : key === "dashboard.companion_director" ? ["rules", "agent"] : (key === "dashboard.companion_level" ? ["off", "messenger", "avatar"] : undefined),
      editable: true,
      selectors: {},
      layers: [{ scope: "builtin", value: "" }, { scope: "global", value: val, selected: val }]
    };
  };

  let soulState = {
    soulId: "default",
    soulDir: "/home/dev/.ws/companion-soul",
    defaultSoulDir: "/home/dev/.ws/companion-soul",
    machineId: "m-local1234",
    souls: ["default"],
    persona: "# Mina\n\nWarm and concise.\n",
    personaSource: "user",
    personaInherited: false,
    presets: [
      { id: "official-default", name: "Companion", title: "Default", titleByLang: { en: "Default", ko: "기본" }, summary: "Warm colleague.", summaryByLang: { en: "Warm colleague." } },
      { id: "crisp-partner", name: "Companion", title: "Crisp Partner", titleByLang: { en: "Crisp Partner", ko: "깔끔한 파트너" }, summary: "Dry, direct, and ultra-concise.", summaryByLang: { en: "Dry, direct, and ultra-concise." } },
      { id: "chill-buddy", name: "Companion", title: "Chill Buddy", titleByLang: { en: "Chill Buddy", ko: "동네 친구" }, summary: "Best-friend vibe.", summaryByLang: { en: "Best-friend vibe." } },
      { id: "cheeky-imp", name: "Imp", title: "Cheeky Imp", titleByLang: { en: "Cheeky Imp" }, summary: "Playful.", summaryByLang: { en: "Playful." } },
      { id: "loyal-marine", name: "Companion", title: "Loyal Marine", titleByLang: { en: "Loyal Marine", ko: "충성 해병" }, summary: "Reads orders back.", summaryByLang: { en: "Reads orders back." } },
      { id: "lethargic", name: "Companion", title: "Low-Battery", titleByLang: { en: "Low-Battery", ko: "무기력" }, summary: "3% battery.", summaryByLang: { en: "3% battery." } },
      { id: "machine-logic", name: "Companion", title: "Machine Logic", titleByLang: { en: "Machine Logic", ko: "기계 논리체" }, summary: "Telegraphic noun-clause logic.", summaryByLang: { en: "Telegraphic noun-clause logic." } }
    ],
    activePresetId: "official-default",
    launchSheetBudgetBytes: 8192,
    profile: "Prefers brief status notes.\n",
    recentEntries: [
      { id: "se-1", ts: "2026-11-28T12:00:00Z", machine_id: "m-local1234", kind: "rapport", content: "Likes dark themes." }
    ],
    totalEntries: 1,
    shardCount: 1,
    pendingCount: 1,
    episodeCount: 2
  };
  let pendingItems = [
    {
      id: 7,
      soulId: "default",
      target: "shard",
      category: "rapport",
      content: "Send weekly recap to dev@corp.example",
      findings: [{ category: "email", rule: "email_address", sample: "dev@corp.example" }],
      createdAt: "2026-11-28T12:05:00Z"
    }
  ];
  let episodes = [
    { id: 11, projectKey: "devenv", createdAt: "2026-11-28T11:00:00Z", summary: "SQLite FTS5 indexing", tags: ["sqlite"] },
    { id: 12, projectKey: "webapp", createdAt: "2026-11-28T10:00:00Z", summary: "Theme polish", tags: ["ui"] }
  ];
  const calls = [];

  win.window = win;
  win.wsT = (key, ...args) => args.length ? `${key}:${args.join(",")}` : key;
  win.localStorage = { removeItem() {}, getItem: () => null, setItem() {} };
  win.parent = { location: { hash: "" }, document: doc, postMessage() {} };
  win.WsShell = shell;
  win.WsSettingsCatalog = catalog;
  win.WsSettingsExtension = {};

  const holdConfirmSource = read("hold-confirm.js");
  let nextTimerId = 1;
  const timers = new Map();
  const fakeSetTimeout = (fn, ms) => { const id = nextTimerId++; timers.set(id, { fn, ms }); return id; };
  const fakeClearTimeout = id => { timers.delete(id); };
  const flushTimers = () => {
    for (const [id, t] of [...timers.entries()]) {
      timers.delete(id);
      t.fn();
    }
  };
  const holdConfirm = btn => {
    btn.dispatchEvent(new FakeEvent("pointerdown", { button: 0, isPrimary: true, pointerId: 1 }));
    flushTimers();
    win.dispatchEvent(new FakeEvent("pointerup", { pointerId: 1, clientX: 50, clientY: 115 }));
  };

  const ctx = vm.createContext({
    window: win,
    document: doc,
    location: new URL("http://localhost:19544/settings?scope=global&section=companion_soul&frame=1"),
    URL, URLSearchParams, Map, Set, Option, Event: FakeEvent, TextEncoder,
    setTimeout: fakeSetTimeout, clearTimeout: fakeClearTimeout,
    fetch: async (reqUrl, opts = {}) => {
      const url = String(reqUrl);
      calls.push({ url, method: opts.method || "GET", body: opts.body });
      if (url.startsWith("/api/config/snapshot")) {
        return { ok: true, status: 200, json: async () => ({ scope: "global", target: "", context: { worktree: "", session: "" }, entries: Object.keys(values).map(makeEntry) }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, status: 200, json: async () => ({ resolvedAuto: { packId: "studio-vrm" }, packs: [{ id: "studio-vrm", name: "Studio Avatar", renderer: "vrm", rev: "v1" }] }) };
      }
      if (url.includes("/pack.json")) {
        return { ok: true, status: 200, json: async () => ({ schema: "ws-companion-vrm/v1", id: "studio-vrm", model: "model.vrm" }) };
      }
      if (url === "/api/companion/soul" && (!opts.method || opts.method === "GET")) {
        return { ok: true, status: 200, json: async () => ({ ...soulState, pendingCount: pendingItems.length, episodeCount: episodes.length }) };
      }
      if (url === "/api/companion/soul" && opts.method === "POST") {
        const body = JSON.parse(opts.body);
        if (body.action === "reset") {
          soulState.persona = "# Companion\n\n## Voice\nOfficial default.\n";
          soulState.personaSource = "official";
          soulState.personaInherited = true;
          soulState.activePresetId = "official-default";
          return { ok: true, status: 200, json: async () => ({ status: "reset", removed: true }) };
        }
        if (body.action === "preset") {
          soulState.persona = body.presetId === "crisp-partner" ? "# Companion\n\n## Voice\nDry.\n" : "# Imp\n\n## Voice\nPlayful.\n";
          soulState.personaSource = body.presetId === "official-default" ? "official" : "preset";
          soulState.personaInherited = true;
          soulState.activePresetId = body.presetId;
          return { ok: true, status: 200, json: async () => ({ status: "preset", presetId: body.presetId, removed: false }) };
        }
        if (body.content.includes("@")) {
          pendingItems.push({ id: 8, soulId: "default", target: body.target, content: body.content, findings: [{ category: "email", rule: "email_address", sample: "a@b.test" }], createdAt: "2026-11-28T12:10:00Z" });
          return { ok: true, status: 202, json: async () => ({ status: "held_pending", pending: pendingItems[pendingItems.length - 1] }) };
        }
        if (body.target === "persona.md") soulState.persona = body.content;
        else soulState.profile = body.content;
        return { ok: true, status: 200, json: async () => ({ status: "saved" }) };
      }
      if (url === "/api/companion/memory/pending" || url.startsWith("/api/companion/memory/pending?")) {
        const parsed = new URL(url, origin);
        const soulFilter = parsed.searchParams.get("soul") || "";
        const filtered = soulFilter ? pendingItems.filter(p => p.soulId === soulFilter) : pendingItems;
        return { ok: true, status: 200, json: async () => ({ items: filtered }) };
      }
      if (url.endsWith("/approve")) {
        const id = Number(url.split("/")[5]);
        const body = JSON.parse(opts.body);
        pendingItems = pendingItems.filter(p => p.id !== id);
        soulState.recentEntries.unshift({ id: "se-approved", ts: "2026-11-28T12:15:00Z", machine_id: "m-local1234", kind: "rapport", content: body.content });
        soulState.totalEntries = soulState.recentEntries.length;
        return { ok: true, status: 200, json: async () => ({ approved: { id, content: body.content } }) };
      }
      if (url.endsWith("/discard")) {
        const id = Number(url.split("/")[5]);
        pendingItems = pendingItems.filter(p => p.id !== id);
        return { ok: true, status: 200, json: async () => ({ discarded: id }) };
      }
      if (url.startsWith("/api/companion/memory/episodes") && (!opts.method || opts.method === "GET")) {
        const parsed = new URL(url, origin);
        const q = (parsed.searchParams.get("q") || "").toLowerCase();
        const proj = parsed.searchParams.get("project") || "";
        const filtered = episodes.filter(ep =>
          (!proj || ep.projectKey === proj) &&
          (!q || ep.summary.toLowerCase().includes(q))
        );
        return { ok: true, status: 200, json: async () => ({ episodes: filtered, projects: ["devenv", "webapp"], total: episodes.length }) };
      }
      if (url === "/api/companion/memory/episodes/prune") {
        const body = JSON.parse(opts.body);
        const before = episodes.length;
        if (body.id) episodes = episodes.filter(e => e.id !== body.id);
        else if (body.project) episodes = episodes.filter(e => e.projectKey !== body.project);
        else if (body.all) episodes = [];
        return { ok: true, status: 200, json: async () => ({ deleted: before - episodes.length }) };
      }
      throw new Error("unexpected fetch " + url);
    }
  });
  vm.runInContext(holdConfirmSource, ctx);
  runSettingsCore(ctx);
  vm.runInContext(companionSource, ctx);
  vm.runInContext(settingsSource, ctx);
  await flush();
  await flush();
  await flush();

  // 1. Memory group renders Soul tab with persona.md, profile.md, recent shards, pending badge, and left-rail .cnt badge.
  assert.ok(content.querySelector('[data-companion-group="memory"]'), "Memory / Soul group renders");
  assert.equal(content.querySelector('[data-companion-memory-pending-badge]')?.dataset.companionMemoryPendingBadge, "1");
  const railSoulBtn = sectionsNav.querySelector('[data-settings-section="companion_soul"]');
  assert.equal(railSoulBtn.querySelector(".cnt")?.textContent, "1", "left-rail companion_soul .cnt shows pendingApprovals");
  assert.equal(content.querySelector('.krow[data-config-key="dashboard.companion_soul_dir"]'), null, "companion_soul_dir must not duplicate outside Sync & Backup tab");
  const personaEditor = content.querySelector('[data-companion-soul-editor="persona.md"]');
  const profileEditor = content.querySelector('[data-companion-soul-editor="profile.md"]');
  assert.ok(personaEditor && personaEditor.value.includes("# Mina"));
  assert.ok(profileEditor && profileEditor.value.includes("Prefers brief status notes."));
  assert.ok(content.querySelector("[data-companion-soul-shards]"), "recent Soul shards list renders");

  // 1b. A customized persona shows its source and a WsHoldConfirm Reset button; short click does not reset, hold removes persona.md.
  assert.equal(content.querySelector("[data-companion-persona-source]")?.dataset.companionPersonaSource, "user");
  assert.equal(content.querySelector('[data-companion-soul-save="persona.md"]').disabled, false);
  assert.ok(content.querySelector("[data-companion-persona-presets]"), "preset picker renders");
  assert.equal(content.querySelector('[data-companion-persona-preset="official-default"]').className.includes("active"), false);
  assert.equal(content.querySelectorAll("[data-companion-persona-preset]").length, 7, "every preset renders a pick");
  for (const id of ["official-default", "crisp-partner", "chill-buddy", "cheeky-imp", "loyal-marine", "lethargic", "machine-logic"]) {
    assert.ok(content.querySelector(`[data-companion-persona-preset="${id}"]`), `preset ${id} renders a pick`);
  }
  // The persona.md byte meter is seeded on load and stays under budget.
  const loadMeter = content.querySelector("[data-companion-persona-bytes]");
  assert.equal(loadMeter?.dataset.bytes, String(Buffer.byteLength(soulState.persona)), "meter seeds UTF-8 bytes on load");
  assert.ok(loadMeter.textContent.startsWith("js.settings.companion.memory.persona_bytes:"));
  assert.equal(content.querySelector("[data-companion-persona-bytes-warn]").hidden, true, "no warning under budget");
  assert.equal(content.querySelectorAll("[data-companion-persona-bytes]").length, 1, "only persona.md carries the meter");
  const resetBtn = content.querySelector("[data-companion-persona-reset]");
  assert.equal(resetBtn.getAttribute("data-hold-mode"), "bar", "persona reset uses bar WsHoldConfirm");
  resetBtn.click();
  await flush();
  assert.equal(calls.some(c => c.url === "/api/companion/soul" && c.method === "POST"), false, "short click must not reset persona");
  holdConfirm(resetBtn);
  await flush();
  await flush();
  await flush();
  const resetCall = calls.find(c => c.url === "/api/companion/soul" && c.method === "POST");
  assert.deepEqual(JSON.parse(resetCall.body), { action: "reset", soulId: "default", target: "persona.md" });
  assert.equal(content.querySelector("[data-companion-persona-source]")?.dataset.companionPersonaSource, "official");
  assert.equal(content.querySelector("[data-companion-persona-reset]"), null, "inherited persona has nothing to reset");
  const inheritedEditor = content.querySelector('[data-companion-soul-editor="persona.md"]');
  assert.ok(inheritedEditor.value.includes("Official default."));
  const inheritedSave = content.querySelector('[data-companion-soul-save="persona.md"]');
  assert.equal(inheritedSave.disabled, true, "an untouched inherited persona is not saved");
  inheritedEditor.value = inheritedEditor.value + "Tweaked.\n";
  inheritedEditor.dispatchEvent(new FakeEvent("input"));
  assert.equal(inheritedSave.disabled, false, "editing an inherited persona enables Save");

  // 1c. The default preset is active while inherited; picking another
  // preset posts it, marks it active, and offers Reset to default.
  assert.ok(content.querySelector('[data-companion-persona-preset="official-default"]').className.includes("active"));
  const impBtn = content.querySelector('[data-companion-persona-preset="cheeky-imp"]');
  assert.ok(impBtn.textContent.includes("Cheeky Imp") && impBtn.textContent.includes("Playful."));
  impBtn.click();
  await flush();
  await flush();
  await flush();
  const presetCall = calls.find(c => c.url === "/api/companion/soul" && c.method === "POST" && JSON.parse(c.body).action === "preset");
  assert.deepEqual(JSON.parse(presetCall.body), { action: "preset", soulId: "default", presetId: "cheeky-imp" });
  assert.equal(content.querySelector("[data-companion-persona-source]")?.dataset.companionPersonaSource, "preset");
  assert.ok(content.querySelector('[data-companion-persona-preset="cheeky-imp"]').className.includes("active"));
  assert.ok(content.querySelector("[data-companion-persona-reset]"), "a picked preset can be reset to default");
  assert.ok(content.querySelector('[data-companion-soul-editor="persona.md"]').value.includes("# Imp"));
  // crisp-partner is a working pick too: it posts and becomes the active one.
  const crispBtn = content.querySelector('[data-companion-persona-preset="crisp-partner"]');
  assert.ok(crispBtn.textContent.includes("Crisp Partner") && crispBtn.textContent.includes("Dry, direct, and ultra-concise."));
  crispBtn.click();
  await flush();
  await flush();
  await flush();
  const crispCall = calls.filter(c => c.url === "/api/companion/soul" && c.method === "POST" && JSON.parse(c.body).action === "preset").pop();
  assert.deepEqual(JSON.parse(crispCall.body), { action: "preset", soulId: "default", presetId: "crisp-partner" });
  assert.ok(content.querySelector('[data-companion-persona-preset="crisp-partner"]').className.includes("active"));
  assert.equal(content.querySelector('[data-companion-persona-preset="cheeky-imp"]').className.includes("active"), false);
  // A preset pick reseeds the meter from the new persona.
  assert.equal(content.querySelector("[data-companion-persona-bytes]").dataset.bytes, String(Buffer.byteLength("# Companion\n\n## Voice\nDry.\n")));

  // 1d. The meter counts UTF-8 bytes live (Korean 3 B, emoji 4 B): exactly
  // 8192 B does not warn, one byte past does, and Save still posts.
  const byteEditor = content.querySelector('[data-companion-soul-editor="persona.md"]');
  const byteMeter = content.querySelector("[data-companion-persona-bytes]");
  const byteWarn = content.querySelector("[data-companion-persona-bytes-warn]");
  byteEditor.value = "가".repeat(2730) + "ab"; // 8190 + 2 = 8192 B
  byteEditor.dispatchEvent(new FakeEvent("input"));
  assert.equal(byteMeter.dataset.bytes, "8192");
  assert.equal(byteWarn.hidden, true, "exactly 8192 B is within budget");
  assert.equal(byteMeter.classList.contains("over"), false);
  byteEditor.value = "가".repeat(2730) + "a😀"; // 8190 + 1 + 4 = 8195 B
  byteEditor.dispatchEvent(new FakeEvent("input"));
  assert.equal(byteMeter.dataset.bytes, "8195");
  assert.equal(byteWarn.hidden, false, "over 8192 B shows the warning");
  assert.ok(byteMeter.classList.contains("over"));
  assert.ok(byteWarn.textContent.startsWith("js.settings.companion.memory.persona_bytes_over:"));
  const overSave = content.querySelector('[data-companion-soul-save="persona.md"]');
  assert.equal(overSave.disabled, false, "over budget never blocks Save");
  overSave.click();
  await flush();
  await flush();
  await flush();
  const overCall = calls.filter(c => c.url === "/api/companion/soul" && c.method === "POST" && JSON.parse(c.body).target === "persona.md" && !JSON.parse(c.body).action).pop();
  assert.equal(Buffer.byteLength(JSON.parse(overCall.body).content), 8195, "over-budget persona.md is posted whole");
  assert.equal(content.querySelector("[data-companion-memory-feedback]")?.dataset.companionMemoryFeedback, "ok");
  assert.equal(content.querySelector("[data-companion-persona-bytes]").dataset.bytes, "8195", "reload reseeds the meter");
  assert.equal(content.querySelector("[data-companion-persona-bytes-warn]").hidden, false);

  // 2. Saving profile.md with suspicious email triggers scrubber hold_pending notice and updates left-rail .cnt to 2.
  profileEditor.value = "Mail a@b.test";
  profileEditor.dispatchEvent(new FakeEvent("input"));
  content.querySelector('[data-companion-soul-save="profile.md"]').click();
  await flush();
  await flush();
  await flush();
  assert.equal(content.querySelector("[data-companion-memory-feedback]")?.dataset.companionMemoryFeedback, "warn");
  assert.equal(railSoulBtn.querySelector(".cnt")?.textContent, "2", "left-rail .cnt increments when scrubber holds a new pending item");

  // 3. Switch to Approvals tab: edit & approve item 7, hold-discard item 8 -> rail .cnt clears when 0.
  content.querySelector('[data-companion-memory-tab="approvals"]').click();
  await flush();
  await flush();
  assert.ok(content.querySelector('[data-companion-pending-id="7"]'));
  assert.ok(content.querySelector('[data-companion-pending-id="8"]'));
  const pendingEditor = content.querySelector('[data-companion-pending-editor="7"]');
  pendingEditor.value = "Prefers concise weekly recaps.";
  pendingEditor.dispatchEvent(new FakeEvent("input"));
  content.querySelector('[data-companion-pending-approve="7"]').click();
  await flush();
  await flush();
  assert.ok(calls.some(c => c.url === "/api/companion/memory/pending/7/approve" && c.body.includes("Prefers concise weekly recaps.")));
  const discardBtn = content.querySelector('[data-companion-pending-discard="8"]');
  assert.equal(discardBtn.getAttribute("data-hold-mode"), "bar", "pending discard uses bar WsHoldConfirm");
  discardBtn.click();
  await flush();
  assert.equal(calls.some(c => c.url === "/api/companion/memory/pending/8/discard"), false, "short click must not discard pending item");
  holdConfirm(discardBtn);
  await flush();
  await flush();
  assert.ok(calls.some(c => c.url === "/api/companion/memory/pending/8/discard"));
  assert.equal(content.querySelector("[data-companion-pending-list]"), null, "approval queue empties after approve & discard");
  assert.equal(railSoulBtn.querySelector(".cnt").textContent, "", "left-rail .cnt clears when pendingApprovals reaches 0");
  assert.equal(railSoulBtn.querySelector(".dot").classList.contains("none"), true, "left-rail .dot hides when pendingApprovals reaches 0");

  // 4. Switch to Local Episodes tab: search FTS5 and radial hold-delete.
  content.querySelector('[data-companion-memory-tab="episodes"]').click();
  await flush();
  await flush();
  assert.ok(content.querySelector('[data-companion-episode-id="11"]'));
  assert.ok(content.querySelector('[data-companion-episode-id="12"]'));
  const epSearch = content.querySelector("[data-companion-episodes-search]");
  epSearch.value = "SQLite";
  epSearch.dispatchEvent(new FakeEvent("input"));
  epSearch.parentNode.dispatchEvent(new FakeEvent("submit"));
  await flush();
  await flush();
  assert.ok(content.querySelector('[data-companion-episode-id="11"]'));
  assert.equal(content.querySelector('[data-companion-episode-id="12"]'), null, "FTS5 query filters episodes");
  const epDelBtn = content.querySelector('[data-companion-episode-delete="11"]');
  assert.equal(epDelBtn.getAttribute("data-hold-mode"), "radial", "episode delete uses radial WsHoldConfirm");
  epDelBtn.click();
  await flush();
  assert.equal(calls.some(c => c.url === "/api/companion/memory/episodes/prune"), false, "short click must not delete episode");
  holdConfirm(epDelBtn);
  await flush();
  await flush();
  assert.ok(calls.some(c => c.url === "/api/companion/memory/episodes/prune" && c.body.includes('"id":11')));

  // 5. Switch to Sync & Backup tab: companion_soul_dir renders here exclusively, plus export & import controls.
  content.querySelector('[data-companion-memory-tab="sync"]').click();
  await flush();
  assert.ok(content.querySelector('.krow[data-config-key="dashboard.companion_soul_dir"]'), "companion_soul_dir renders inside Sync & Backup tab");
  assert.ok(content.querySelector("[data-companion-soul-export]"));
  assert.ok(content.querySelector("[data-companion-soul-import]"));
});

test("companion 3 sub-pages stay editable and write to global scope from repo scope, hide scope/filter chrome, and bypass extension.submit", async () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const rowsSource = readRowsSource();
  const tierMatrixSource = read("dashboard-settings-tier-matrix.js");
  const settingsSource = readSettingsSource();
  const companionSource = [
    "dashboard-companion-scenes.js", "dashboard-settings-companion.js",
    "dashboard-vrm-discovery.js",
    "dashboard-settings-companion-packs.js",
    "dashboard-settings-companion-sources.js",
    "dashboard-settings-companion-soul.js",
    "dashboard-settings-companion-memory-queue.js"
  ].map(read).join("\n;\n");
  const flush = () => new Promise(resolve => setImmediate(resolve));

  const { doc, win, FakeEvent } = createFakeDOM();
  doc.createElementNS = (_ns, tag) => doc.createElement(tag);
  const origCreate = doc.createElement.bind(doc);
  doc.createElement = tag => {
    const el = origCreate(tag);
    if (tag === "select") el.add = opt => el.appendChild(opt);
    return el;
  };
  class Option {
    constructor(text, value, _defaultSelected, selected) {
      const opt = origCreate("option");
      opt.textContent = text;
      opt.value = value;
      opt.selected = !!selected;
      return opt;
    }
  }

  const view = doc.createElement("main");
  view.setAttribute("data-settings-view", "1");
  const search = doc.createElement("input");
  search.setAttribute("data-settings-search", "1");
  const count = doc.createElement("span");
  count.setAttribute("data-settings-count", "1");
  const targetDisplay = doc.createElement("div");
  targetDisplay.setAttribute("data-settings-target-display", "1");
  targetDisplay.append(doc.createElement("span"), doc.createElement("code"));
  const precedence = doc.createElement("div");
  precedence.setAttribute("data-settings-precedence", "1");
  const sectionsNav = doc.createElement("nav");
  sectionsNav.setAttribute("data-settings-sections", "1");
  const filtersBar = doc.createElement("div");
  filtersBar.setAttribute("data-settings-filters", "1");
  const content = doc.createElement("div");
  content.setAttribute("data-settings-content", "1");
  view.append(search, count, targetDisplay, precedence, sectionsNav, filtersBar, content);
  doc.body.appendChild(view);

  const values = {
    "workflow.lang": "en",
    "dashboard.companion_level": "avatar",
    "dashboard.companion_director": "rules",
    "dashboard.companion_agent_cooldown_seconds": 30,
    "dashboard.companion_agent_hourly_cap": 20,
    "dashboard.companion_pack": "studio-vrm",
    "dashboard.companion_sources": "",
    "dashboard.companion_soul": "default",
    "dashboard.companion_soul_dir": ""
  };
  const makeEntry = key => {
    const spec = catalog.find(s => s.key === key);
    const isCompanion = key.startsWith("dashboard.companion");
    const val = values[key];
    return {
      key,
      value: val,
      default: key === "dashboard.companion_level" ? "off" : (key === "dashboard.companion_director" ? "rules" : ""),
      type: spec?.control === "toggle" ? "boolean" : (spec?.control === "number" ? "integer" : "string"),
      enum: key === "dashboard.companion_window_mode" ? ["bottom", "scene-front", "menu-slot", "menu-full"] : key === "dashboard.companion_director" ? ["rules", "agent"] : (key === "dashboard.companion_level" ? ["off", "messenger", "avatar"] : undefined),
      // Simulate backend repo-scope snapshot where global-only companion keys arrive read-only!
      editable: false,
      disabled_reason: isCompanion ? "global_only" : "repo_read_only",
      selectors: {},
      layers: [{ scope: "builtin", value: "" }, { scope: "global", value: val, selected: val }]
    };
  };

  const configWrites = [];
  const extensionSubmits = [];
  win.window = win;
  win.wsT = k => k;
  win.localStorage = { removeItem() {}, getItem: () => null, setItem() {} };
  win.parent = { location: { hash: "" }, document: doc, postMessage() {} };
  win.WsShell = shell;
  win.WsSettingsCatalog = catalog;
  win.WsSettingsExtension = {
    editable: () => false,
    submit: async (...args) => { extensionSubmits.push(args); return true; }
  };

  const ctx = vm.createContext({
    window: win, document: doc,
    location: new URL("http://localhost:19544/settings?scope=repo&target=my-repo&section=companion&frame=1"),
    URL, URLSearchParams, Map, Set, Option, Event: FakeEvent,
    fetch: async (reqUrl, opts = {}) => {
      const url = String(reqUrl);
      if (url.startsWith("/api/config/snapshot")) {
        return { ok: true, status: 200, json: async () => ({ scope: "repo", target: "my-repo", context: { worktree: "", session: "" }, entries: Object.keys(values).map(makeEntry) }) };
      }
      if (url === "/api/config/set" || url === "/api/config/reset") {
        const body = JSON.parse(opts.body);
        configWrites.push({ op: url.endsWith("/reset") ? "reset" : "set", ...body });
        values[body.key] = url.endsWith("/reset") ? "" : body.value;
        return { ok: true, status: 200, json: async () => ({ entry: makeEntry(body.key) }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, status: 200, json: async () => ({ resolvedAuto: { packId: "studio-vrm" }, packs: [{ id: "studio-vrm", name: "Studio Avatar", renderer: "vrm", rev: "v1", origin: { kind: "local" } }] }) };
      }
      if (url === "/api/companion/soul") {
        return { ok: true, status: 200, json: async () => ({ soulId: "default", persona: "# Test\n", personaSource: "user", profile: "hi", recentEntries: [], presets: [], pendingCount: 3, episodeCount: 0 }) };
      }
      throw new Error("unexpected fetch " + url);
    }
  });
  runSettingsCore(ctx);
  vm.runInContext(companionSource, ctx);
  vm.runInContext(settingsSource, ctx);
  await flush();
  await flush();

  // 1. Companion General opened from ?scope=repo: machine-wide mode active, no repo banner, controls editable & write to global scope!
  assert.equal(view.classList.contains("account-active"), true, "companion hides top scope/filter chrome");
  assert.equal(content.querySelector(".repo-banner"), null, "companion suppresses repo read-only banner");
  assert.equal(content.querySelector('.krow[data-config-key="dashboard.companion_enabled"]'), null, "no row writes the legacy companion_enabled key");
  const messengerChoice = content.querySelector('[data-companion-level-choice="messenger"]');
  assert.ok(messengerChoice && !messengerChoice.disabled, "the companion level radio stays editable from repo scope");
  messengerChoice.click();
  await flush();
  await flush();
  assert.equal(extensionSubmits.length, 0, "companion writes must bypass repo extension.submit");
  assert.equal(configWrites.length, 1);
  assert.equal(configWrites[0].scope, "global", "companion write forces scope=global");
  assert.equal(configWrites[0].target, "", "companion write clears non-global target");
  assert.equal(configWrites[0].key, "dashboard.companion_level");
  assert.equal(configWrites[0].value, "messenger");
  content.querySelector('[data-companion-level-choice="avatar"]').click();
  await flush();
  await flush();
  assert.equal(configWrites.length, 2);
  assert.deepEqual([configWrites[1].key, configWrites[1].value, configWrites[1].scope], ["dashboard.companion_level", "avatar", "global"]);

  // 2. Left-rail companion_soul attention badge populated proactively via refreshAttention even while on companion General.
  const soulNavBtn = sectionsNav.querySelector('[data-settings-section="companion_soul"]');
  assert.equal(soulNavBtn.querySelector(".cnt").textContent, "3");

  // 3. Switch to companion_avatars: scrollTop resets, VRM & source inputs stay enabled from repo scope.
  content.scrollTop = 180;
  sectionsNav.querySelector('[data-settings-section="companion_avatars"]').click();
  await flush();
  await flush();
  assert.equal(content.scrollTop, 0);
  assert.equal(view.classList.contains("account-active"), true);
  assert.equal(content.querySelector("[data-companion-vrm-choose]").disabled, false);
  assert.equal(content.querySelector("[data-companion-source-input]").disabled, false);
  assert.equal(content.querySelector('[data-companion-pack-delete="studio-vrm"]').disabled, false);

  // 4. Switch to companion_soul: scrollTop resets, Soul editor stays enabled from repo scope.
  content.scrollTop = 90;
  sectionsNav.querySelector('[data-settings-section="companion_soul"]').click();
  await flush();
  await flush();
  assert.equal(content.scrollTop, 0);
  assert.equal(view.classList.contains("account-active"), true);
  assert.equal(content.querySelector('[data-companion-soul-editor="persona.md"]').readOnly, false);

  // 5. Switch to a scoped section (workflow): exits machine-wide mode and restores repo read-only banner.
  sectionsNav.querySelector('[data-settings-section="workflow"]').click();
  await flush();
  assert.equal(view.classList.contains("account-active"), false, "leaving companion restores scope/filter chrome");
  assert.ok(content.querySelector(".repo-banner"), "repo read-only banner returns on scoped sections");
});

// mountCompanionLevel boots the real settings bundle (rows, nav, agents,
// companion sub-pages) on the fake DOM at a given dashboard.companion_level.
function mountCompanionLevel(level, section = "companion", scene = "off") {
  return mountGlobalSettings(section, { level, scene });
}

async function mountGlobalSettings(section, { level = "off", scene = "off", extraEntries = [] } = {}) {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  const flush = () => new Promise(resolve => setImmediate(resolve));
  const { doc, win, FakeEvent } = createFakeDOM();
  doc.createElementNS = (_ns, tag) => doc.createElement(tag);
  const origCreate = doc.createElement.bind(doc);
  doc.createElement = tag => {
    const el = origCreate(tag);
    if (tag === "select") el.add = opt => el.appendChild(opt);
    return el;
  };
  class Option {
    constructor(text, value, _defaultSelected, selected) {
      const opt = origCreate("option");
      opt.textContent = text;
      opt.value = value;
      opt.selected = !!selected;
      return opt;
    }
  }
  const view = doc.createElement("main");
  view.setAttribute("data-settings-view", "1");
  const parts = ["data-settings-search", "data-settings-count", "data-settings-target-display", "data-settings-precedence", "data-settings-sections", "data-settings-filters", "data-settings-content"]
    .map(attr => {
      const node = doc.createElement(attr === "data-settings-search" ? "input" : "div");
      node.setAttribute(attr, "1");
      return node;
    });
  parts[2].append(doc.createElement("span"), doc.createElement("code"));
  view.append(...parts);
  doc.body.appendChild(view);
  const sectionsNav = parts[4];
  const content = parts[6];

  const values = {
    "dashboard.companion_level": level,
    "dashboard.companion_stage_scene": scene,
    "dashboard.companion_window_mode": "bottom",
    "dashboard.companion_stage_scene_view": "arch-portal",
    "dashboard.companion_stage_scene_tod": "auto",
    "dashboard.companion_stage_scene_quality": "balanced",
    "dashboard.companion_body_tier": "",
    "dashboard.companion_work_tier": "",
    "dashboard.companion_director": "rules",
    "dashboard.companion_agent_cooldown_seconds": 30,
    "dashboard.companion_agent_hourly_cap": 20,
    "dashboard.companion_pack": "studio-vrm",
    "dashboard.companion_sources": "",
    "dashboard.companion_soul": "default",
    "dashboard.companion_soul_dir": ""
  };
  const makeEntry = key => {
    const spec = catalog.find(s => s.key === key);
    const val = values[key];
    return {
      key,
      value: val,
      default: key === "dashboard.companion_level" ? "off" : (key === "dashboard.companion_director" ? "rules" : ""),
      type: spec?.control === "number" ? "integer" : "string",
      enum: key === "dashboard.companion_window_mode" ? ["bottom", "scene-front", "menu-slot", "menu-full"] : key === "dashboard.companion_director" ? ["rules", "agent"] : (key === "dashboard.companion_level" ? ["off", "messenger", "avatar"] : undefined),
      editable: true,
      selectors: {},
      layers: [{ scope: "builtin", value: "" }, { scope: "global", value: val, selected: val }]
    };
  };
  const fetches = [];
  const configWrites = [];
  const agents = {
    body: { configured: "", harness: "claude", tier: "small", model: "claude-small", available: true },
    work: { configured: "", harness: "claude", tier: "medium", model: "claude-medium", available: true },
    options: [{ value: "auto", kind: "auto" }]
  };
  win.window = win;
  win.wsT = k => k;
  win.localStorage = { removeItem() {}, getItem: () => null, setItem() {} };
  win.parent = { location: { hash: "" }, document: doc, postMessage() {} };
  win.WsShell = shell;
  win.WsSettingsCatalog = catalog;
  const ctx = vm.createContext({
    window: win, document: doc,
    location: new URL("http://localhost:19544/settings?scope=global&section=" + section + "&frame=1"),
    URL, URLSearchParams, Map, Set, Option, Event: FakeEvent,
    fetch: async (reqUrl, opts = {}) => {
      const url = String(reqUrl);
      fetches.push(url);
      if (url.startsWith("/api/config/snapshot")) {
        return { ok: true, status: 200, json: async () => ({ scope: "global", target: "", context: { worktree: "", session: "" }, entries: Object.keys(values).map(makeEntry).concat(extraEntries) }) };
      }
      if (url === "/api/config/set") {
        const body = JSON.parse(opts.body);
        configWrites.push(body);
        values[body.key] = body.value;
        return { ok: true, status: 200, json: async () => ({ entry: makeEntry(body.key) }) };
      }
      if (url === "/api/companion/agents") return { ok: true, status: 200, json: async () => ({ resolved_agents: agents }) };
      if (url === "/api/companion/packs") {
        return { ok: true, status: 200, json: async () => ({ resolvedAuto: { packId: "studio-vrm" }, packs: [{ id: "studio-vrm", name: "Studio Avatar", renderer: "vrm", rev: "v1", origin: { kind: "local" } }] }) };
      }
      if (url === "/api/companion/soul") {
        return { ok: true, status: 200, json: async () => ({ soulId: "default", persona: "# Test\n", personaSource: "user", profile: "", recentEntries: [], presets: [], pendingCount: 2, episodeCount: 0 }) };
      }
      throw new Error("unexpected fetch " + url);
    }
  });
  for (const name of ["settings-rows-controls", "settings-rows", "settings-tier-matrix", "settings-nav", "settings-search",
    "settings-companion-agents", "companion-scenes", "settings-companion", "vrm-discovery",
    "settings-companion-packs", "settings-companion-sources", "settings-companion-soul",
    "settings-companion-memory-queue", "settings-sections", "settings-render", "settings"]) {
    vm.runInContext(read(`dashboard-${name}.js`), ctx);
  }
  for (let i = 0; i < 4; i++) await flush();
  const group = id => content.querySelector(`[data-companion-group="${id}"]`);
  return { content, sectionsNav, values, fetches, configWrites, group, flush, win, doc };
}

const settle = async h => { for (let i = 0; i < 4; i++) await h.flush(); };

test("Execution renders visible controls and omits configured hidden file settings", async () => {
  const configured = (key, type, value, builtin) => ({
    key, type, value, default: builtin, editable: true, selectors: {},
    layers: [{ scope: "builtin", value: builtin }, { scope: "global", value, selected: value }]
  });
  const { content } = await mountGlobalSettings("execution", { extraEntries: [
    configured("code_index.enabled", "boolean", true, false),
    { ...configured("fs.read_confinement", "enum", "enforce", "off"), enum: ["off", "warn", "enforce"] },
    configured("fs.pipe.enabled", "boolean", true, false)
  ] });
  assert.ok(content.querySelector('[data-config-key="code_index.enabled"]'));
  for (const key of ["fs.read_confinement", "fs.pipe.enabled"]) {
    assert.equal(content.querySelector(`[data-config-key="${key}"]`), null);
  }
});

test("companion panel cards follow the ctx search term and filter like other settings cards", async () => {
  const h = await mountCompanionLevel("messenger");
  const entries = Object.entries(h.values).map(([key, value]) => ({ key, value, default: "", layers: [] }));
  const el = (tag, cls, text) => { const n = h.doc.createElement(tag); if (cls) n.className = cls; if (text !== undefined && text !== "") n.textContent = String(text); return n; };
  const ctxFor = over => Object.assign({
    section: "companion", el, append: (p, ...kids) => { p.append(...kids.filter(Boolean)); return p; },
    button: (cls, text, fn) => { const b = el("button", cls, text); b.addEventListener("click", fn); return b; },
    svgIcon: () => el("span", "icon"), tr: k => k, scope: "global", entries,
    specFor: k => JSON.parse(read("dashboard-settings-catalog.json")).find(s => s.key === k),
    editable: () => true, selected: e => e.value, renderRow: e => el("article", "srow", e.key),
    renderKeyProvenance: () => ({ node: el("span", "prov"), drawer: null }), submitConfig: async () => {}, rerender() {},
    notifyStageAction() {}
  }, over);
  const panel = over => h.win.WsSettingsCompanion.render(ctxFor(over));
  assert.equal(panel({ matches: () => false, filter: "all", searchTerm: "zzz-no-match" }), null, "a search that matches nothing hides every companion card");
  assert.equal(panel({ matches: () => false, filter: "overridden", searchTerm: "" }), null, "a non-all filter with no matching key hides every card, stage reset included");
  const resetOnly = panel({ matches: () => false, filter: "all", searchTerm: "reset" });
  assert.ok(resetOnly, "the stage reset row still answers its own search terms");
  assert.equal(resetOnly.querySelector('[data-companion-group="core"]'), null, "the level card hides when its key does not match");
  assert.ok(resetOnly.querySelector("[data-companion-stage-reset]"), "the Body card carries only the reset row");
  const full = panel({ matches: () => true, filter: "all", searchTerm: "" });
  assert.ok(full.querySelector('[data-companion-group="core"]') && full.querySelector("[data-companion-stage-reset]"), "unfiltered shows the level card and reset row");
});

test("companion level radio writes dashboard.companion_level and re-renders the tier cards", async () => {
  const h = await mountCompanionLevel("off");
  const radios = h.content.querySelectorAll("[data-companion-level-choice]");
  assert.deepEqual(radios.map(b => b.dataset.companionLevelChoice), ["off", "messenger", "avatar"]);
  assert.deepEqual(radios.map(b => b.getAttribute("role")), ["radio", "radio", "radio"]);
  assert.deepEqual(radios.map(b => b.getAttribute("aria-checked")), ["true", "false", "false"]);
  assert.equal(h.content.querySelector("[data-companion-status-pill]").dataset.companionStatusPill, "off");

  h.content.querySelector('[data-companion-level-choice="messenger"]').click();
  await settle(h);
  assert.deepEqual(h.configWrites.map(w => [w.key, w.value, w.scope]), [["dashboard.companion_level", "messenger", "global"]]);
  assert.equal(h.content.querySelector('[data-companion-level-choice="messenger"]').getAttribute("aria-checked"), "true");
  assert.equal(h.content.querySelector("[data-companion-status-pill]").dataset.companionStatusPill, "messenger");
  assert.equal(h.content.querySelector("[data-companion-disabled-banner]"), null, "the off banner leaves with off");

  h.content.querySelector('[data-companion-level-choice="messenger"]').click();
  await settle(h);
  assert.equal(h.configWrites.length, 1, "re-picking the current level writes nothing");
  assert.ok(!h.configWrites.some(w => w.key === "dashboard.companion_enabled"), "no UI writes the legacy companion_enabled key");
});

test("companion off dims Brain and Body and the off banner switches to messenger", async () => {
  const h = await mountCompanionLevel("off");
  const banner = h.content.querySelector("[data-companion-disabled-banner]");
  assert.ok(banner, "off shows the banner");
  assert.equal(banner.querySelector("[data-companion-switch-level]").dataset.companionSwitchLevel, "messenger");
  assert.equal(h.group("brain").dataset.dim, "1", "off dims the Brain card");
  assert.equal(h.group("brain").getAttribute("inert"), "");
  assert.equal(h.content.querySelector("[data-companion-body-controls]").dataset.dim, "1", "off dims the Body controls");
  assert.equal(h.group("core").dataset.dim, undefined, "the level card itself stays live");
  assert.ok(!h.fetches.includes("/api/companion/soul"), "off skips the companion attention probe");
  banner.querySelector("[data-companion-switch-level]").click();
  await settle(h);
  assert.deepEqual(h.configWrites.map(w => [w.key, w.value]), [["dashboard.companion_level", "messenger"]]);
});

test("companion messenger keeps Brain live and gates Body behind the avatar-only badge and switch", async () => {
  const h = await mountCompanionLevel("messenger");
  assert.equal(h.content.querySelector("[data-companion-disabled-banner]"), null);
  assert.equal(h.group("brain").dataset.dim, undefined, "Brain runs at the messenger level");
  assert.ok(h.group("brain").querySelector('[data-companion-agent-role="work"]'), "Brain hosts the work tier");
  const body = h.group("body");
  assert.equal(body.dataset.dim, undefined, "the Body header stays crisp");
  assert.equal(body.querySelector("[data-companion-avatar-only]").dataset.companionAvatarOnly, "1", "the avatar-only badge shows");
  const toAvatar = body.querySelector('[data-companion-switch-level="avatar"]');
  assert.ok(toAvatar, "the Body header offers the 1-click switch");
  const controls = body.querySelector("[data-companion-body-controls]");
  assert.equal(controls.dataset.dim, "1", "the Body controls dim");
  assert.ok(controls.querySelector('[data-companion-agent-role="body"]'), "the Body tier lives inside the dimmed block");
  assert.ok(h.fetches.includes("/api/companion/soul"), "messenger probes companion attention");
  assert.equal(h.sectionsNav.querySelector('[data-settings-section="companion_soul"]').querySelector(".cnt").textContent, "2");
  toAvatar.click();
  await settle(h);
  assert.deepEqual(h.configWrites.map(w => [w.key, w.value]), [["dashboard.companion_level", "avatar"]]);
  assert.equal(h.group("body").querySelector("[data-companion-body-controls]").dataset.dim, undefined, "avatar wakes the Body controls");
  assert.equal(h.group("body").querySelector("[data-companion-switch-level]"), null);
});

test("companion avatar runs every card; cooldown and cap still follow the director", async () => {
  const h = await mountCompanionLevel("avatar");
  assert.equal(h.group("brain").dataset.dim, undefined);
  const body = h.group("body");
  assert.equal(body.querySelector("[data-companion-avatar-only]").dataset.companionAvatarOnly, "0");
  assert.equal(body.querySelector("[data-companion-body-controls]").dataset.dim, undefined);
  assert.equal(body.querySelector("[data-companion-switch-level]"), null);
  const cooldown = h.content.querySelector('.krow[data-config-key="dashboard.companion_agent_cooldown_seconds"]');
  assert.equal(cooldown.querySelector("input").disabled, true, "rules director keeps the cooldown off");
  assert.ok(h.fetches.includes("/api/companion/soul"), "avatar probes companion attention");
});

test("companion avatars page shows the level callout above the dimmed pack grid below the avatar level", async () => {
  for (const [level, key] of [["messenger", "js.settings.companion.avatars.callout_messenger"], ["off", "js.settings.companion.avatars.callout_off"]]) {
    const h = await mountCompanionLevel(level, "companion_avatars");
    const box = h.content.querySelector("[data-companion-avatar-callout]");
    assert.ok(box, level + " shows the avatars callout");
    assert.ok(box.textContent.includes(key), level + " callout copy");
    assert.equal(box.querySelector("[data-companion-switch-level]").dataset.companionSwitchLevel, "avatar");
    const groups = h.content.querySelectorAll("[data-companion-group]");
    assert.ok(groups.length > 0);
    assert.ok(groups.every(g => g.dataset.dim === "1"), level + " dims every avatars card");
    box.querySelector("[data-companion-switch-level]").click();
    await settle(h);
    assert.deepEqual(h.configWrites.map(w => [w.key, w.value]), [["dashboard.companion_level", "avatar"]]);
  }
  const live = await mountCompanionLevel("avatar", "companion_avatars");
  assert.equal(live.content.querySelector("[data-companion-avatar-callout]"), null);
  assert.ok(live.content.querySelectorAll("[data-companion-group]").every(g => g.dataset.dim === undefined));
});

test("companion soul page dims only at the off level", async () => {
  const off = await mountCompanionLevel("off", "companion_soul");
  const box = off.content.querySelector("[data-companion-soul-callout]");
  assert.ok(box);
  assert.equal(box.querySelector("[data-companion-switch-level]").dataset.companionSwitchLevel, "messenger");
  assert.ok(off.content.querySelectorAll("[data-companion-group]").every(g => g.dataset.dim === "1"));
  const messenger = await mountCompanionLevel("messenger", "companion_soul");
  assert.equal(messenger.content.querySelector("[data-companion-soul-callout]"), null);
  assert.ok(messenger.content.querySelector("[data-companion-soul-live]"), "Soul shows the live pill once the Brain runs");
  assert.ok(messenger.content.querySelectorAll("[data-companion-group]").every(g => g.dataset.dim === undefined));
});

test("3D scene controls couple to Colosseum and Moraine and expose translated choices", async () => {
  for (const scene of ["off", "ocean", "midwater", "meadow", "city", "cloud", "forest", "earth", "colosseum", "moraine"]) {
    const h = await mountCompanionLevel("avatar", "scenery", scene);
    const modeRow = h.content.querySelector('[data-config-key="dashboard.companion_window_mode"]');
    assert.ok(modeRow);
    assert.equal(modeRow.dataset.dim, scene === "off" ? "1" : undefined);
    assert.ok(modeRow.classList.contains("cs-coupled"));
    for (const suffix of ["tod", "quality"]) {
      const row = h.content.querySelector(`[data-config-key="dashboard.companion_stage_scene_${suffix}"]`);
      assert.ok(row, suffix);
      const enabled = scene === "colosseum" || scene === "moraine";
      assert.equal(row.dataset.dim, enabled ? undefined : "1", scene + suffix);
      assert.equal(row.getAttribute("aria-disabled"), enabled ? null : "true");
    }
    const mod = h.win.WsSettingsCompanion;
    for (const [labels, values] of [[mod.windowModeLabels, ["bottom", "scene-front", "menu-slot", "menu-full"]], [mod.stageSceneLabels, ["colosseum", "moraine"]], [mod.stageSceneTodLabels, ["auto", "day", "golden", "blue"]], [mod.stageSceneQualityLabels, ["low", "balanced", "high"]]]) {
      for (const value of values) for (const locale of ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) assert.ok(readLocale(locale)[labels[value]], locale + value);
    }
  }
});

test("scene view settings follow scene saves and parent live config without rewriting foreign views", async () => {
  const h = await mountCompanionLevel("avatar", "scenery", "colosseum");
  const row = () => h.content.querySelector('[data-config-key="dashboard.companion_stage_scene_view"]');
  const rows = h.group("scenery-stage").querySelectorAll("[data-config-key]");
  const keys = Array.from(rows).map(r => r.dataset.configKey);
  assert.equal(keys[keys.indexOf("dashboard.companion_stage_scene") + 1], "dashboard.companion_window_mode");
  assert.equal(row().querySelector("select").children.length, 5);
  for (const scene of ["moraine", "off", "ocean", "colosseum"]) {
    h.values["dashboard.companion_stage_scene"] = scene;
    h.doc.dispatchEvent({type: "ws-companion-config"}); await settle(h);
    assert.equal(row().dataset.dim === "1", scene !== "colosseum");
    assert.equal(row().querySelector("select").children.length, scene === "colosseum" ? 5 : scene === "moraine" ? 1 : 0);
  }
  assert.equal(h.values["dashboard.companion_stage_scene_view"], "arch-portal");
  assert.equal(h.configWrites.length, 0);
  const sceneRow = h.content.querySelector('[data-config-key="dashboard.companion_stage_scene"]');
  const input = sceneRow.querySelector("input");
  input.value = "moraine";
  sceneRow.querySelector("form").dispatchEvent({type: "input"});
  sceneRow.querySelector("form").dispatchEvent({type: "submit", preventDefault() {}});
  await settle(h);
  assert.equal(row().dataset.dim, "1");
});

test("live companion config sync preserves unsaved settings drafts and non-companion sections", async () => {
  const h = await mountCompanionLevel("avatar", "scenery", "colosseum");
  const sceneRow = h.content.querySelector('[data-config-key="dashboard.companion_stage_scene"]');
  const input = sceneRow.querySelector("input");
  const save = sceneRow.querySelector(".save-btn");
  input.value = "moraine";
  sceneRow.querySelector("form").dispatchEvent({type: "input"});
  h.content.dispatchEvent({type: "input", target: input});
  assert.equal(save.disabled, false);
  h.values["dashboard.companion_stage_scene"] = "ocean";
  h.doc.dispatchEvent({type: "ws-companion-config"});
  await settle(h);
  const afterRow = h.content.querySelector('[data-config-key="dashboard.companion_stage_scene"]');
  assert.equal(afterRow, sceneRow, "unsaved companion draft row survives ws-companion-config");
  assert.equal(afterRow.querySelector("input").value, "moraine");
  assert.equal(afterRow.querySelector(".save-btn").disabled, false);

  const nonComp = await mountCompanionLevel("avatar", "workflow", "colosseum");
  const before = nonComp.content.children[0];
  nonComp.values["dashboard.companion_stage_scene"] = "moraine";
  nonComp.doc.dispatchEvent({type: "ws-companion-config"});
  await settle(nonComp);
  assert.equal(nonComp.content.children[0], before, "non-companion section is not re-rendered by ws-companion-config");
});

test("window mode settings expose translated choices and follow live config", async () => {
  const h = await mountCompanionLevel("avatar", "scenery", "ocean");
  const row = () => h.content.querySelector('[data-config-key="dashboard.companion_window_mode"]');
  assert.equal(row().querySelector("select").children.length, 4);
  h.values["dashboard.companion_window_mode"] = "menu-full";
  h.doc.dispatchEvent({type: "ws-companion-config"}); await settle(h);
  assert.equal(row().querySelector("select").children.find(option => option.selected).value, "menu-full");
  h.values["dashboard.companion_stage_scene"] = "off";
  h.doc.dispatchEvent({type: "ws-companion-config"}); await settle(h);
  assert.equal(row().dataset.dim, "1");
});

test("per-model efforts match provider and model, with harness fallback and retained overrides", async () => {
  const harness = {harness: "werk", efforts: ["low", "high"], models: [
    {id: "same", provider: "openai", efforts: ["none", "xhigh"]},
    {id: "same", provider: "local/office", efforts: ["medium"]},
    {id: "same", efforts: ["minimal"]},
    {id: "empty", provider: "openai", efforts: []},
    {id: "legacy", provider: "openai"}
  ]};
  const win = {};
  vm.runInNewContext(read("dashboard-settings-combobox.js"), {window: win,
    fetch: async () => ({ok: true, json: async () => ({harnesses: [harness]})})});
  const cb = win.WsSettingsCombobox;
  await cb.loadChoices();
  const source = readAssetSource("wsdashboard", "dashboard-lead-permissions.js");
  const ctx = {supHarness: () => harness, LEAD_EFFORTS: {claude: ["max"]}};
  vm.createContext(ctx);
  vm.runInContext(source.slice(source.indexOf("  function leadModelKey("), source.indexOf('  // leadOptions lists')), ctx);
  for (const [model, provider, expected] of [
    ["same", "openai", ["none", "xhigh"]],
    ["openai same", "local/office", ["none", "xhigh"]],
    ["same", "local/office", ["medium"]],
    ["same", "", ["minimal"]],
    ["empty", "openai", ["low", "high"]],
    ["legacy", "openai", ["low", "high"]],
    ["unknown", "openai", ["low", "high"]],
    ["same", "local/home", ["low", "high"]]
  ]) {
    assert.deepEqual(Array.from(cb.effortOptions("werk", model, provider), v => v.id), ["", ...expected]);
    assert.deepEqual(Array.from(ctx.leadEfforts("werk", model, provider)), expected);
    assert.deepEqual(Array.from(cb.effortOptions("werk", model, provider, "old-effort"), v => v.id), ["", ...expected, "old-effort"]);
  }
  assert.deepEqual(Array.from(cb.effortOptions("missing"), v => v.id), [""]);
  assert.deepEqual(Array.from(cb.effortOptions("werk", "same", "openai", "none"), v => v.id), ["", "none", "xhigh"]);
});

test("bundle effort options refresh after model and provider changes without dropping saved effort", async () => {
  const {doc, win, FakeEvent, classes} = createFakeDOM();
  win.window = win;
  win.Event = FakeEvent;
  const ctx = {window: win, document: doc, Event: FakeEvent,
    fetch: async () => ({ok: true, json: async () => ({harnesses: [{harness: "werk", efforts: ["low"], models: [
      {id: "a", provider: "openai", efforts: ["none"]},
      {id: "b", provider: "openai", efforts: ["high"]},
      {id: "b", provider: "openrouter", efforts: ["medium"]}
    ]}]})})};
  vm.createContext(ctx);
  installModelPicker(ctx, { classes });
  vm.runInContext(read("dashboard-settings-combobox.js"), ctx);
  await win.WsSettingsCombobox.loadChoices();
  win.wsT = k => k;
  for (const name of ["model-reach", "model", "graph-layout", "graph", "bundle-ops", "bundle-modal-controls", "bundle-modal-render", "bundle-modal"]) {
    vm.runInContext(read("dashboard-settings-tiers-" + name + ".js"), ctx);
  }
  const slot = {harness: "werk", model: "a", provider: "openai", effort: "max"};
  const {providerSel: provider, modelInput: model, effortSel: effort} =
    win.WsTierBundleModal.buildSlotControls(slot, {});
  const ids = () => effort.children.map(o => o.value);
  assert.deepEqual(ids(), ["", "none", "max"]);
  model.value = "openai b";
  model.dispatchEvent(new FakeEvent("change"));
  assert.deepEqual(ids(), ["", "high", "max"]);
  assert.equal(slot.effort, "max");
  provider.value = "openrouter";
  provider.dispatchEvent(new FakeEvent("change"));
  assert.deepEqual(ids(), ["", "medium", "max"]);
  effort.value = "";
  effort.dispatchEvent(new FakeEvent("change"));
  assert.equal(slot.effort, "");
  assert.equal(win.WsTierBundleOps.toPersisted({mode: "single", single: slot}).effort, undefined);
});
