"use strict";
// Unit tests for Step 1 Option A inline 4-tier & effort mapping drawer
// (dashboard-onboarding-tiers.js + dashboard-onboarding-harness.js).
const test = require("node:test");
const assert = require("node:assert/strict");
const { h, page, flush, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const DONE = "dashboard.onboarding_completed";
const TIER_KEY = "agents.tier";

function makeTierEntries(overrides) {
  const specs = {
    claude: {
      small: { backend: "claude", model: "haiku", effort: "low" },
      medium: { backend: "claude", model: "sonnet", effort: "medium" },
      large: { backend: "claude", model: "opus", effort: "high" },
      xlarge: { backend: "claude", model: "opus", effort: "xhigh" }
    },
    codex: {
      small: { backend: "codex", model: "gpt-5.1-codex-mini", effort: "low" },
      medium: { backend: "codex", model: "gpt-5.3-codex", effort: "medium" },
      large: { backend: "codex", model: "gpt-5.3-codex", effort: "high" },
      xlarge: { backend: "codex", model: "gpt-5.4", effort: "xhigh" }
    },
    agy: {
      small: { backend: "agy", model: "gemini-2.5-flash", effort: "low" },
      medium: { backend: "agy", model: "gemini-2.5-pro", effort: "medium" },
      large: { backend: "agy", model: "gemini-2.5-pro", effort: "high" },
      xlarge: { backend: "agy", model: "gemini-2.5-pro", effort: "high" }
    }
  };
  const out = [];
  for (const harness of Object.keys(specs)) {
    for (const tier of ["small", "medium", "large", "xlarge"]) {
      const def = specs[harness][tier];
      const ov = overrides && overrides[harness + ":" + tier];
      const val = ov ? ov.value : Object.assign({}, def);
      const editable = ov && "editable" in ov ? ov.editable : true;
      const source_scope = ov ? "global" : "builtin";
      const layers = [{ scope: "builtin", selected: Object.assign({}, def) }];
      if (ov) layers.push({ scope: "global", selected: Object.assign({}, val) });
      out.push({
        key: TIER_KEY,
        selectors: { harness, tier },
        value: val,
        default: Object.assign({}, def),
        editable,
        disabled_reason: (ov && ov.disabled_reason) || "",
        source_scope,
        layers
      });
    }
  }
  return out;
}

function choicesPayload(opts) {
  opts = opts || {};
  return {
    harnesses: [
      {
        harness: "claude",
        available: opts.claudeReady !== false,
        lead: true,
        models: [
          { id: "haiku", display_name: "Claude Haiku", thinking: false },
          { id: "sonnet", display_name: "Claude Sonnet", thinking: true },
          { id: "opus", display_name: "Claude Opus", thinking: true }
        ],
        efforts: ["low", "medium", "high", "xhigh"]
      },
      {
        harness: "codex",
        available: false,
        error: "codex: not found"
      },
      {
        harness: "agy",
        available: opts.agyAvailable !== false,
        models: [
          { id: "gemini-2.5-flash", thinking: true },
          { id: "gemini-2.5-pro", thinking: true }
        ],
        efforts: ["low", "medium", "high"]
      }
    ]
  };
}

function openHarnessPage(opts) {
  opts = opts || {};
  const snap = {
    scope: "global",
    entries: [{ key: DONE, value: !!opts.completed }].concat(makeTierEntries(opts.tierOverrides))
  };
  return page({
    mode: "index",
    local: true,
    routes: Object.assign({
      "GET /api/config/snapshot": () => snap,
      "/support/choices": () => choicesPayload(opts.choices),
      "/api/account/status": () => ({
        harness_auth: [{ harness: "agy", available: true, auth_required: opts.agyAuth !== false, sign_in: opts.agySign || { state: "idle" } }],
        pi_runtime: { installed: false }
      }),
      "POST /api/config/set": (url, reqOpts) => {
        const body = JSON.parse(reqOpts.body);
        const match = snap.entries.find((e) => e.key === body.key && e.selectors && e.selectors.harness === body.selectors.harness && e.selectors.tier === body.selectors.tier);
        if (match) {
          match.value = body.value;
          match.source_scope = "global";
          match.layers = match.layers.filter((l) => l.scope !== "global").concat([{ scope: "global", selected: body.value }]);
          return { entry: match, affected_entries: [match], warnings: [] };
        }
        return { ok: true };
      },
      "POST /api/config/reset": (url, reqOpts) => {
        const body = JSON.parse(reqOpts.body);
        const match = snap.entries.find((e) => e.key === body.key && e.selectors && e.selectors.harness === body.selectors.harness && e.selectors.tier === body.selectors.tier);
        if (match) {
          match.value = Object.assign({}, match.default);
          match.source_scope = "builtin";
          match.layers = match.layers.filter((l) => l.scope !== "global");
          return { entry: match, affected_entries: [match], warnings: [] };
        }
        return { ok: true };
      },
      "/api/companion/packs": { packs: [] }
    }, opts.routes || {}),
    build: (doc, win) => {
      doc.body.appendChild(h(doc, "main#grid.dgrid", [h(doc, "div.dlanding", [h(doc, "div.dlogo")])]));
      if (opts.storage) opts.storage.forEach(([k, v]) => win.localStorage.setItem(k, v));
      if (opts.build) opts.build(doc, win);
    },
    files: ONBOARDING_FILES
  });
}

const q = (p, sel) => p.doc.querySelector(sel);
const qa = (p, sel) => p.doc.querySelectorAll(sel);
const reads = (p, pathPrefix) => p.log.filter((c) => c.url.split("?")[0] === pathPrefix);

test("Option A drawer expands on ready harness, reuses snapshot with no extra GET, and lists 4 tiers with defaults and notice", async () => {
  const p = openHarnessPage();
  await flush();
  p.win.WsOnboarding.open("harness");
  await flush();

  assert.deepEqual(reads(p, "/api/config/snapshot").map(c => c.url).sort(),
    ["/api/config/snapshot?scope=global"], "one cached global snapshot when no workspace exists, no drawer refetch and no 404 project call");
  assert.equal(q(p, ".wob-card[data-harness=claude]").getAttribute("data-tier-open"), "true");
  assert.equal(q(p, "[data-onboarding-tier-toggle=claude]").getAttribute("aria-expanded"), "true");
  assert.equal(q(p, "[data-onboarding-tier-drawer]").getAttribute("data-onboarding-tier-drawer"), "claude");
  assert.equal(q(p, ".wob-ht-notice").textContent, "js.onboarding.tiers.notice");

  const tiers = qa(p, "[data-onboarding-tier-row]").map((r) => r.getAttribute("data-onboarding-tier-row"));
  assert.deepEqual(tiers, ["small", "medium", "large", "xlarge"]);
  assert.equal(q(p, "[data-onboarding-tier-model=small]").value, "haiku");
  assert.equal(q(p, "[data-onboarding-tier-effort=small]").value, "low");
  assert.equal(q(p, "[data-onboarding-tier-model=medium]").value, "sonnet");
  assert.equal(q(p, "[data-onboarding-tier-effort=medium]").value, "medium");
  assert.equal(q(p, "[data-onboarding-tier-model=large]").value, "opus");
  assert.equal(q(p, "[data-onboarding-tier-effort=large]").value, "high");
  assert.equal(q(p, "[data-onboarding-tier-model=xlarge]").value, "opus");
  assert.equal(q(p, "[data-onboarding-tier-effort=xlarge]").value, "xhigh");
  assert.match(q(p, "[data-onboarding-tier-row=medium] .wob-ht-def").textContent, /default_ref\|sonnet,medium/);
  assert.equal(q(p, "[data-onboarding-tier-save]").disabled, true);
  assert.equal(q(p, ".wob-ht-status").textContent, "js.onboarding.tiers.all_default");
});

test("when no harness is ready, drawer defaults collapsed and toggles open for uninstalled harness preserving built-in values", async () => {
  const p = openHarnessPage({ choices: { claudeReady: false, agyAvailable: false } });
  await flush();
  assert.equal(q(p, ".wob").getAttribute("data-chapter"), "harness");
  assert.equal(q(p, "[data-onboarding-tier-drawer]"), null, "collapsed initially when no harness is ready");
  assert.equal(q(p, "[data-onboarding-tier-toggle=codex]").getAttribute("aria-expanded"), "false");

  q(p, "[data-onboarding-tier-toggle=codex]").click();
  assert.equal(q(p, "[data-onboarding-tier-drawer]").getAttribute("data-onboarding-tier-drawer"), "codex");
  assert.equal(q(p, ".wob-ht-subnote").textContent, "js.onboarding.tiers.no_choices");
  assert.equal(q(p, "[data-onboarding-tier-model=small]").value, "gpt-5.1-codex-mini");
  assert.equal(q(p, "[data-onboarding-tier-effort=xlarge]").value, "xhigh");
  assert.equal(q(p, ".wob-card[data-harness=codex]").getAttribute("data-tier-open"), "true");

  q(p, "[data-onboarding-tier-close]").click();
  assert.equal(q(p, "[data-onboarding-tier-drawer]"), null);
  assert.equal(q(p, "[data-onboarding-tier-toggle=codex]").getAttribute("aria-expanded"), "false");
});

test("editing, saving via /api/config/set, updating snapshot/digest, resetting via /api/config/reset, and Settings deep link", async () => {
  let openedSettings = "";
  const p = openHarnessPage({
    build: (doc, win) => { win.wsOpenSettings = (href) => { openedSettings = href; }; }
  });
  await flush();
  p.win.WsOnboarding.open("harness");
  await flush();

  const medModel = q(p, "[data-onboarding-tier-model=medium]");
  const medEffort = q(p, "[data-onboarding-tier-effort=medium]");
  medModel.value = "haiku";
  medModel.dispatchEvent({ type: "change" });
  medEffort.value = "low";
  medEffort.dispatchEvent({ type: "change" });

  assert.equal(q(p, "[data-onboarding-tier-row=medium]").getAttribute("data-dirty"), "true");
  assert.equal(q(p, "[data-onboarding-tier-row=medium] .wob-ht-state").textContent, "js.onboarding.tiers.state_modified");
  assert.equal(q(p, ".wob-ht-status").textContent, "js.onboarding.tiers.dirty_count|1");
  assert.equal(q(p, "[data-onboarding-tier-save]").disabled, false);

  // Switching to another tab and back preserves unsaved edits.
  q(p, "[data-onboarding-tier-tab=agy]").click();
  assert.equal(q(p, "[data-onboarding-tier-drawer]").getAttribute("data-onboarding-tier-drawer"), "agy");
  q(p, "[data-onboarding-tier-tab=claude]").click();
  assert.equal(q(p, "[data-onboarding-tier-model=medium]").value, "haiku");

  q(p, "[data-onboarding-tier-save]").click();
  await flush();

  const sets = p.log.filter((c) => c.method === "POST" && c.url === "/api/config/set");
  assert.equal(sets.length, 1);
  assert.deepEqual(sets[0].body, {
    scope: "global",
    key: "agents.tier",
    selectors: { harness: "claude", tier: "medium" },
    value: { backend: "claude", model: "haiku", effort: "low" }
  });
  assert.equal(q(p, ".wob-ht-status").textContent, "js.onboarding.tiers.saved");
  assert.equal(q(p, "[data-onboarding-tier-row=medium] .wob-ht-state").textContent, "js.onboarding.tiers.state_custom");
  assert.equal(q(p, "[data-onboarding-tier-save]").disabled, true);
  assert.match(q(p, ".wob-card[data-harness=claude] .wob-card-digest").textContent, /haiku · opus/);

  // Reverts dirty non-overridden row locally with zero network call.
  const smEffort = q(p, "[data-onboarding-tier-effort=small]");
  smEffort.value = "medium";
  smEffort.dispatchEvent({ type: "change" });
  const resetsBefore = p.log.filter((c) => c.url === "/api/config/reset").length;
  q(p, "[data-onboarding-tier-reset=small]").click();
  assert.equal(q(p, "[data-onboarding-tier-effort=small]").value, "low");
  assert.equal(p.log.filter((c) => c.url === "/api/config/reset").length, resetsBefore, "local-only revert avoids API reset");

  // Resetting saved global override posts /api/config/reset and restores default.
  q(p, "[data-onboarding-tier-reset=medium]").click();
  await flush();
  const resets = p.log.filter((c) => c.method === "POST" && c.url === "/api/config/reset");
  assert.equal(resets.length, 1);
  assert.deepEqual(resets[0].body, { scope: "global", key: "agents.tier", selectors: { harness: "claude", tier: "medium" } });
  assert.equal(q(p, "[data-onboarding-tier-model=medium]").value, "sonnet");
  assert.equal(q(p, "[data-onboarding-tier-effort=medium]").value, "medium");
  assert.equal(q(p, "[data-onboarding-tier-row=medium] .wob-ht-state").textContent, "js.onboarding.tiers.state_default");

  q(p, "[data-onboarding-tiers-settings]").click();
  assert.equal(openedSettings, "/settings?section=agents");
});

test("save error preserves draft and surfaces status; read-only rows lock inputs; cached done syncs snapshot", async () => {
  const p = openHarnessPage({
    completed: true,
    storage: [["ws.onboarding.done", "1"]],
    tierOverrides: {
      "claude:small": { value: { backend: "claude", model: "haiku", effort: "low" }, editable: false, disabled_reason: "locked by policy" }
    },
    routes: {
      "POST /api/config/set": { status: 500, body: { error: "disk full" } }
    }
  });
  await flush();
  assert.equal(q(p, ".wob").getAttribute("data-chapter"), "harness");
  assert.equal(q(p, "[data-onboarding-tier-model=small]").disabled, true);
  assert.equal(q(p, "[data-onboarding-tier-reset=small]").disabled, true);
  assert.equal(q(p, "[data-onboarding-tier-row=small] .wob-ht-state").textContent, "js.onboarding.tiers.state_locked");
  assert.equal(q(p, "[data-onboarding-tier-row=small] .wob-ht-locked-note").textContent, "locked by policy");

  const lm = q(p, "[data-onboarding-tier-model=large]");
  lm.value = "sonnet";
  lm.dispatchEvent({ type: "change" });
  q(p, "[data-onboarding-tier-save]").click();
  await flush();

  assert.equal(q(p, ".wob-ht-status").getAttribute("data-kind"), "err");
  assert.match(q(p, ".wob-ht-status").textContent, /save_failed\|disk full/);
  assert.equal(q(p, "[data-onboarding-tier-model=large]").value, "sonnet", "failed save keeps edited draft");
  assert.equal(q(p, "[data-onboarding-tier-save]").disabled, false);
});

test("busy lock persists across Close/Reopen during delayed save and preserves newer draft revisions", async () => {
  let resolveSet = null;
  let setCalls = 0;
  const p = openHarnessPage();
  // Override fetch only for delayed POST /api/config/set so the promise can be held open cleanly.
  const origFetch = p.win.fetch;
  p.win.fetch = (url, opts) => {
    if (opts && opts.method === "POST" && url === "/api/config/set") {
      setCalls++;
      p.log.push({ url, method: "POST", opts, body: JSON.parse(opts.body) });
      return new Promise((resolve) => {
        resolveSet = () => resolve({
          ok: true,
          status: 200,
          text: () => Promise.resolve(JSON.stringify({
            affected_entries: [{
              key: TIER_KEY,
              selectors: { harness: "claude", tier: "medium" },
              value: { backend: "claude", model: "haiku", effort: "medium" },
              default: { backend: "claude", model: "sonnet", effort: "medium" },
              editable: true,
              source_scope: "global",
              layers: [
                { scope: "builtin", selected: { backend: "claude", model: "sonnet", effort: "medium" } },
                { scope: "global", selected: { backend: "claude", model: "haiku", effort: "medium" } }
              ]
            }]
          }))
        });
      });
    }
    return origFetch(url, opts);
  };

  await flush();
  p.win.WsOnboarding.open("harness");
  await flush();

  const medModel = q(p, "[data-onboarding-tier-model=medium]");
  medModel.value = "haiku";
  medModel.dispatchEvent({ type: "change" });
  q(p, "[data-onboarding-tier-save]").click();
  await Promise.resolve();
  assert.equal(setCalls, 1, "first save starts in-flight request");

  // Busy while in-flight: close drawer then reopen it.
  q(p, "[data-onboarding-tier-close]").click();
  assert.equal(q(p, "[data-onboarding-tier-drawer]"), null);
  q(p, "[data-onboarding-tier-toggle=claude]").click();
  assert.ok(q(p, "[data-onboarding-tier-drawer=claude]"));
  assert.equal(q(p, "[data-onboarding-tier-save]").disabled, true, "Save stays locked after reopen while busy");
  assert.equal(q(p, "[data-onboarding-tier-model=medium]").disabled, true, "Model select stays locked after reopen");
  assert.equal(q(p, ".wob-ht-status").textContent, "js.onboarding.tiers.saving");
  q(p, "[data-onboarding-tier-save]").click();
  await Promise.resolve();
  assert.equal(setCalls, 1, "reopened drawer blocks duplicate save while in-flight");

  // Simulate newer draft revision created while original save is still in flight.
  const newMed = q(p, "[data-onboarding-tier-model=medium]");
  newMed.value = "opus";
  newMed.dispatchEvent({ type: "change" });

  resolveSet();
  await flush();

  assert.equal(q(p, "[data-onboarding-tier-save]").disabled, false, "newer revision remains unsaved & enabled after unlock");
  assert.equal(q(p, "[data-onboarding-tier-model=medium]").value, "opus", "newer revision draft was not clobbered");
  assert.equal(q(p, "[data-onboarding-tier-row=medium] .wob-ht-state").textContent, "js.onboarding.tiers.state_modified");
});

test("harness tabs support roving tabindex, ARIA tabpanel linkage, and Arrow/Home/End keyboard switching", async () => {
  const p = openHarnessPage();
  await flush();
  p.win.WsOnboarding.open("harness");
  await flush();

  const tab = (id) => q(p, `[data-onboarding-tier-tab=${id}]`);
  const panel = () => q(p, "#wob-ht-panel");
  assert.equal(panel().getAttribute("role"), "tabpanel");
  assert.equal(panel().getAttribute("aria-labelledby"), "wob-ht-tab-claude");
  assert.equal(tab("claude").getAttribute("aria-controls"), "wob-ht-panel");
  assert.equal(tab("claude").getAttribute("tabindex"), "0");
  assert.equal(tab("codex").getAttribute("tabindex"), "-1");
  assert.equal(tab("agy").getAttribute("tabindex"), "-1");

  tab("claude").dispatchEvent({ type: "keydown", key: "ArrowRight" });
  assert.equal(q(p, "[data-onboarding-tier-drawer]").getAttribute("data-onboarding-tier-drawer"), "codex");
  assert.equal(p.doc.activeElement, tab("codex"));
  assert.equal(panel().getAttribute("aria-labelledby"), "wob-ht-tab-codex");
  assert.equal(tab("codex").getAttribute("tabindex"), "0");
  assert.equal(tab("claude").getAttribute("tabindex"), "-1");

  tab("codex").dispatchEvent({ type: "keydown", key: "End" });
  assert.equal(q(p, "[data-onboarding-tier-drawer]").getAttribute("data-onboarding-tier-drawer"), "agy");
  assert.equal(p.doc.activeElement, tab("agy"));

  tab("agy").dispatchEvent({ type: "keydown", key: "Home" });
  assert.equal(q(p, "[data-onboarding-tier-drawer]").getAttribute("data-onboarding-tier-drawer"), "claude");
  assert.equal(p.doc.activeElement, tab("claude"));

  tab("claude").dispatchEvent({ type: "keydown", key: "ArrowLeft" });
  assert.equal(q(p, "[data-onboarding-tier-drawer]").getAttribute("data-onboarding-tier-drawer"), "agy");
  assert.equal(p.doc.activeElement, tab("agy"));
});
