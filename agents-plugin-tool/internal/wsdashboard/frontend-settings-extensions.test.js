const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const read = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");

function makeNode(tag, cls, text) {
  const attrs = {};
  const listeners = {};
  const n = {
    tagName: tag.toUpperCase(),
    className: cls || "",
    textContent: text !== undefined ? String(text) : "",
    value: "",
    type: "",
    src: "",
    alt: "",
    placeholder: "",
    checked: false,
    disabled: false,
    hidden: false,
    children: [],
    attrs,
    style: {},
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k]; },
    addEventListener(ev, fn) { (listeners[ev] = listeners[ev] || []).push(fn); },
    async click() { for (const fn of (listeners.click || [])) await fn(); },
    append(...kids) { this.children.push(...kids); },
    replaceChildren(...kids) { this.children = [...kids]; },
    remove() { this._removed = true; }
  };
  return n;
}

function findAll(root, pred, out = []) {
  if (!root || typeof root !== "object") return out;
  if (pred(root)) out.push(root);
  for (const child of (root.children || [])) findAll(child, pred, out);
  return out;
}

function loadExtensionsModule(fetchImpl, extra) {
  const winListeners = new Map();
  const win = {
    addEventListener(ev, fn) {
      if (!winListeners.has(ev)) winListeners.set(ev, new Set());
      winListeners.get(ev).add(fn);
    },
    removeEventListener(ev, fn) {
      if (winListeners.has(ev)) winListeners.get(ev).delete(fn);
    },
    dispatchMessage(ev) {
      for (const fn of Array.from(winListeners.get("message") || [])) fn(ev);
    },
    messageListenerCount() {
      return (winListeners.get("message") || new Set()).size;
    }
  };
  let nextTimerId = 1;
  const activeTimers = new Map();
  const ctx = Object.assign({
    window: win,
    navigator: {},
    fetch: fetchImpl,
    encodeURIComponent,
    URLSearchParams,
    console,
    setTimeout(fn, ms) {
      const id = nextTimerId++;
      activeTimers.set(id, {fn, ms});
      return id;
    },
    clearTimeout(id) {
      activeTimers.delete(id);
    }
  }, extra || {});
  vm.runInNewContext(read("dashboard-settings-extensions.js"), ctx);
  const tr = (k, ...args) => args.length ? `${k}(${args.join(",")})` : k;
  const el = makeNode;
  const button = (cls, text, fn) => {
    const b = makeNode("button", cls, text);
    b.type = "button";
    if (fn) b.addEventListener("click", fn);
    return b;
  };
  const append = (parent, ...kids) => { parent.append(...kids); return parent; };
  const panel = win.WsSettingsExtensions.create({el, button, append, tr, svgIcon: () => makeNode("svg")});
  panel._win = win;
  panel._activeTimers = activeTimers;
  return panel;
}

test("empty sources shows add-source prompt with no embedded official catalog", async () => {
  const panel = loadExtensionsModule(async () => ({
    ok: true,
    status: 200,
    json: async () => ({sources: [], extensions: [], cache_enabled: true, port: 4123})
  }));
  await panel.refresh();
  const texts = findAll(panel.element, () => true).map(n => n.textContent);
  assert.ok(texts.includes("js.settings.extensions.sources.empty_title"));
  assert.ok(texts.includes("js.settings.extensions.sources.empty_desc"));
  assert.equal(findAll(panel.element, n => n.attrs["data-ext-source-row"] !== undefined).length, 0);
});

test("renders status badges (rate_limited, reauth_required), masked config_schema without prefill, and challenge blob image", async () => {
  const overview = {
    sources: [{url: "https://git.example.com/org/ext#main", token_configured: true}],
    cache_enabled: true,
    port: 4123,
    extensions: [
      {
        id: "demo-ext",
        manifest: {
          id: "demo-ext",
          name: "Demo Extension",
          version: "1.0.0",
          runtime: "python",
          webhook_ingress: true,
          config_schema: {
            fields: [
              {key: "endpoint", type: "external_url", label: "Endpoint"},
              {key: "api_key", type: "secret", label: "API Key"},
              {key: "pem", type: "multiline_secret", label: "Private PEM"}
            ]
          }
        },
        state: {
          instance_id: "inst-1",
          enabled: true,
          effective_run_mode: "background",
          config: {endpoint: "https://api.example.com"}
        },
        auth: {
          plugin_id: "demo-ext",
          config_secrets: [
            {key: "api_key", configured: true, masked: "••••1234"},
            {key: "pem", configured: true, masked: "••••KEY"}
          ],
          has_webhook_secret: true
        },
        runtime: {
          plugin_id: "demo-ext",
          enabled: true,
          running: true,
          pid: 9999,
          status: "rate_limited",
          retry_after_ms: 42000,
          active_challenge: {
            challenge_id: "chg-1",
            message: "Scan QR image",
            qr_text: "qr://demo",
            challenge_asset_blob_id: "blob_0123456789abcdef0123456789abcdef",
            fields_schema: [{key: "otp", type: "secret", label: "OTP"}]
          }
        },
        oauth_callback_url: "http://127.0.0.1:4123/api/ext/demo-ext/oauth/callback"
      }
    ]
  };
  const panel = loadExtensionsModule(async () => ({ok: true, status: 200, json: async () => overview}));
  await panel.refresh();

  const badge = findAll(panel.element, n => n.attrs["data-ext-status-badge"] === "demo-ext")[0];
  assert.ok(badge, "status badge rendered");
  assert.equal(badge.textContent, "js.settings.extensions.status.rate_limited_retry(42)");

  // Secret and multiline_secret fields must NEVER be prefilled.
  const apiKeyInput = findAll(panel.element, n => n.attrs["data-ext-config-field"] === "api_key")[0];
  assert.equal(apiKeyInput.type, "password");
  assert.equal(apiKeyInput.value, "");
  const pemInput = findAll(panel.element, n => n.attrs["data-ext-config-field"] === "pem")[0];
  assert.equal(pemInput.tagName, "TEXTAREA");
  assert.equal(pemInput.value, "");
  const endpointInput = findAll(panel.element, n => n.attrs["data-ext-config-field"] === "endpoint")[0];
  assert.equal(endpointInput.type, "url");
  assert.equal(endpointInput.value, "https://api.example.com");

  // Re-auth challenge renders committed challenge_asset_blob_id image and qr_text.
  const img = findAll(panel.element, n => n.attrs["data-ext-reauth-img"] === "blob_0123456789abcdef0123456789abcdef")[0];
  assert.ok(img, "challenge_asset_blob_id image rendered");
  assert.equal(img.src, "/api/extensions/demo-ext/blobs/blob_0123456789abcdef0123456789abcdef");
});

test("extensions script loads before dashboard-settings.js in pages.go", () => {
  const pages = fs.readFileSync(path.join(__dirname, "pages.go"), "utf8");
  const extIdx = pages.indexOf('get("dashboard-settings-extensions.js")');
  const mainIdx = pages.indexOf('get("dashboard-settings.js")');
  assert.ok(extIdx > 0 && extIdx < mainIdx);
  assert.ok(pages.includes('get("dashboard-settings-extensions.css")'));
});

test("sandboxed UI panel enforces allow-scripts, non-secret postMessage bridge, and leak-free teardown", async () => {
  const calls = [];
  const overview = {
    sources: [],
    cache_enabled: true,
    port: 4123,
    extensions: [
      {
        id: "panel-ext",
        manifest: {
          id: "panel-ext",
          name: "Panel Ext",
          version: "1.0.0",
          runtime: "python",
          config_schema: {
            fields: [
              {key: "endpoint", type: "external_url", label: "Endpoint"},
              {key: "api_key", type: "secret", label: "API Key"}
            ]
          },
          ui_panels: [
            {id: "status", title: "Status Panel", entry: "ui/panel.html", height: 280}
          ]
        },
        state: {
          instance_id: "inst-secret-internal",
          enabled: true,
          effective_run_mode: "on-demand",
          config: {endpoint: "https://api.example.org"}
        },
        auth: {
          plugin_id: "panel-ext",
          config_secrets: [{key: "api_key", configured: true, masked: "••••9999"}],
          has_webhook_secret: true
        },
        runtime: {
          plugin_id: "panel-ext",
          enabled: true,
          running: true,
          status: "connected"
        },
        oauth_callback_url: "http://127.0.0.1:4123/api/ext/panel-ext/oauth/callback"
      }
    ]
  };

  const panel = loadExtensionsModule(async (url, opts) => {
    calls.push({url, keepalive: !!(opts && opts.keepalive), body: opts && opts.body ? JSON.parse(opts.body) : null});
    if (url === "/api/extensions") {
      return {ok: true, status: 200, json: async () => overview};
    }
    if (url === "/api/extensions/panel-ext/panels/status/session") {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          cap: "0123456789abcdef0123456789abcdef",
          channel: "fedcba9876543210fedcba9876543210",
          frame_url: "/api/ext-panel/0123456789abcdef0123456789abcdef/ui/panel.html",
          panel: overview.extensions[0].manifest.ui_panels[0],
          context: {}
        })
      };
    }
    if (url === "/api/extensions/panel-ext/config") {
      const req = JSON.parse(opts.body);
      return {
        ok: true,
        status: 200,
        json: async () => ({
          state: {config: req.config},
          auth: {config_secrets: [{key: "api_key", configured: true, masked: "••••9999"}]}
        })
      };
    }
    if (url === "/api/extensions/panel-ext/panels/status/revoke") {
      return {ok: true, status: 200, json: async () => ({revoked: true})};
    }
    return {ok: false, status: 404, json: async () => ({error: "not_found"})};
  });

  await panel.refresh();
  assert.equal(panel._win.messageListenerCount(), 0, "no message listener before opening a panel");

  const toggleBtn = findAll(panel.element, n => n.attrs["data-ext-panel-toggle"] === "panel-ext:status")[0];
  assert.ok(toggleBtn, "open panel toggle rendered");
  await toggleBtn.click();

  assert.equal(panel._win.messageListenerCount(), 1, "single message listener attached while panel open");
  assert.equal(panel._activeTimers.size, 1, "ready fallback timer scheduled");

  const iframe = findAll(panel.element, n => n.attrs["data-ext-panel-frame"] === "panel-ext:status")[0];
  assert.ok(iframe, "sandboxed iframe mounted");
  assert.equal(iframe.attrs.sandbox, "allow-scripts", "sandbox must be strictly allow-scripts");
  assert.equal(iframe.attrs.referrerpolicy, "no-referrer");
  assert.equal(iframe.src, "/api/ext-panel/0123456789abcdef0123456789abcdef/ui/panel.html");

  const posted = [];
  const fakeWin = {postMessage(msg, targetOrigin) { posted.push({msg, targetOrigin}); }};
  iframe.contentWindow = fakeWin;

  // 1. Handshake "ready" from opaque origin clears timer and delivers strictly non-secret init context.
  panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", type: "ready"}});
  assert.equal(panel._activeTimers.size, 0, "ready handshake clears fallback timer");
  assert.equal(posted.length, 1);
  assert.equal(posted[0].targetOrigin, "*");
  assert.equal(posted[0].msg.type, "init");
  assert.equal(posted[0].msg.channel, "fedcba9876543210fedcba9876543210");
  const initRaw = JSON.stringify(posted[0].msg);
  assert.ok(initRaw.includes("https://api.example.org"), "non-secret config present");
  assert.ok(!initRaw.includes("9999") && !initRaw.includes("inst-secret-internal") && !initRaw.includes("oauth_callback_url") && !initRaw.includes("config_secrets"), "zero secrets or auth metadata in init");

  // 2. Non-null origin, foreign source, and wrong channel are silently dropped.
  panel._win.dispatchMessage({source: fakeWin, origin: "http://127.0.0.1:4123", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "bad1", type: "get_context"}});
  panel._win.dispatchMessage({source: {}, origin: "null", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "bad2", type: "get_context"}});
  panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", channel: "wrong-channel", id: "bad3", type: "get_context"}});
  assert.equal(posted.length, 1, "rejected messages must produce no replies");

  // 3. set_height clamps valid positive numbers to [120, 800] and rejects non-numbers/non-positive values.
  for (const badH of [null, "", true, 0, -50, "400"]) {
    panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "hbad", type: "set_height", height: badH}});
    assert.equal(posted[posted.length - 1].msg.ok, false, `bad height ${JSON.stringify(badH)} must fail`);
    assert.equal(posted[posted.length - 1].msg.error, "invalid_height");
  }
  panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "h1", type: "set_height", height: 9999}});
  assert.equal(iframe.style.height, "800px");
  assert.equal(posted[posted.length - 1].msg.result.height, 800);

  // 4. notify updates in-place notice without detaching iframe.
  panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "n1", type: "notify", level: "ok", message: "Panel ok"}});
  const notice = findAll(panel.element, n => n.attrs["data-ext-notice"] !== undefined)[0];
  assert.equal(notice.textContent, "Panel ok");
  assert.ok(!iframe._removed, "notify must not reload or detach open iframe");

  // 5. save_config refuses secret keys, undeclared keys, and secrets payloads; accepts non-secret keys.
  panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "s1", type: "save_config", config: {api_key: "leak"}}});
  assert.equal(posted[posted.length - 1].msg.ok, false);
  assert.equal(posted[posted.length - 1].msg.error, "secret_or_undeclared_key_denied");

  panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "s2", type: "save_config", config: {endpoint: "https://new.example.org"}}});
  await new Promise(r => setImmediate(r));
  const saveReply = posted[posted.length - 1].msg;
  assert.equal(saveReply.ok, true);
  assert.deepEqual(JSON.parse(JSON.stringify(saveReply.result)), {config: {endpoint: "https://new.example.org"}});
  assert.ok(!JSON.stringify(saveReply).includes("9999"), "save_config reply strips auth");

  // 6. Unknown capability rejected.
  panel._win.dispatchMessage({source: fakeWin, origin: "null", data: {wsExtPanel: "v1", channel: "fedcba9876543210fedcba9876543210", id: "u1", type: "get_secrets"}});
  assert.equal(posted[posted.length - 1].msg.ok, false);
  assert.equal(posted[posted.length - 1].msg.error, "unsupported_capability");

  // 7. teardownPanels (warm swap / section switch) cleans up iframe, listeners, timers, and revokes cap with keepalive.
  panel.teardownPanels();
  assert.equal(iframe.src, "about:blank");
  assert.equal(iframe._removed, true);
  assert.equal(panel._win.messageListenerCount(), 0, "message listener removed on teardown");
  assert.equal(panel._activeTimers.size, 0, "timers cleared on teardown");
  const revokeCall = calls.find(c => c.url === "/api/extensions/panel-ext/panels/status/revoke");
  assert.ok(revokeCall, "revoke endpoint called on teardown");
  assert.equal(revokeCall.keepalive, true, "revoke fetch must set keepalive: true for pagehide safety");

  // 8. Re-open and verify destroy() (pagehide) also tears down cleanly with keepalive revoke.
  await toggleBtn.click();
  assert.equal(panel._win.messageListenerCount(), 1);
  assert.equal(panel._activeTimers.size, 1);
  const revokeCountBefore = calls.filter(c => c.url === "/api/extensions/panel-ext/panels/status/revoke").length;
  panel.destroy();
  assert.equal(panel._win.messageListenerCount(), 0, "message listener removed on destroy");
  assert.equal(panel._activeTimers.size, 0, "timers cleared on destroy");
  assert.equal(calls.filter(c => c.url === "/api/extensions/panel-ext/panels/status/revoke" && c.keepalive).length, revokeCountBefore + 1);
});
