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
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k]; },
    addEventListener(ev, fn) { (listeners[ev] = listeners[ev] || []).push(fn); },
    async click() { for (const fn of (listeners.click || [])) await fn(); },
    append(...kids) { this.children.push(...kids); },
    replaceChildren(...kids) { this.children = [...kids]; }
  };
  return n;
}

function findAll(root, pred, out = []) {
  if (!root || typeof root !== "object") return out;
  if (pred(root)) out.push(root);
  for (const child of (root.children || [])) findAll(child, pred, out);
  return out;
}

function loadExtensionsModule(fetchImpl) {
  const win = {};
  const ctx = {
    window: win,
    navigator: {},
    fetch: fetchImpl,
    encodeURIComponent,
    URLSearchParams,
    console
  };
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
  return win.WsSettingsExtensions.create({el, button, append, tr, svgIcon: () => makeNode("svg")});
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
