const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const { makeEnv, tick, readLocale } = require("./frontend-fake-dom.testutil.js");
const body = env => env.doc.body;

async function startNative(env, sel) {
  const native = env.win.WsSettingsAccountPiNative.create(env.uiCtx);
  const opener = env.button("", "opener");
  env.doc.body.append(opener);
  await native.start(Object.assign({ provider: "deepseek", providerName: "DeepSeek", method: "api_key", label: "", slotId: "", slotLabel: "" }, sel), opener);
  await tick();
  return { native, opener, es: env.sources[env.sources.length - 1] };
}
const startRoute = () => b => ({ attempt: "att-1", slot_id: b.slot_id || "new-1", label: "New", existing: !!b.slot_id, events_path: "/api/account/pi/native-login/events?attempt=att-1" });

test("native modal title names the provider and the secret field has a show/hide eye that resets after submit", async () => {
  const SECRET = "sk-live-ZZZ-999";
  const env = makeEnv({ routes: { "pi/native-login/start": startRoute(), "pi/native-login/respond": () => ({ ok: true }) } });
  const { es } = await startNative(env, {});
  assert.match(body(env).querySelector(".acc-nat-title").textContent, /Sign in to DeepSeek/);
  es.emit("prompt", { prompt_id: "p1", kind: "secret", message: "Enter key" });
  const input = body(env).querySelector('[data-pi-native-input="secret"]');
  const eye = body(env).querySelector("[data-pi-native-reveal]");
  assert.ok(eye, "secret prompts get an eye toggle");
  assert.equal(input.type, "password");
  assert.equal(eye.getAttribute("aria-label"), readLocale("en")["js.settings.account.pi_native_secret_show"]);
  eye.click();
  assert.equal(input.type, "text");
  assert.equal(eye.getAttribute("aria-label"), readLocale("en")["js.settings.account.pi_native_secret_hide"]);
  assert.equal(eye.getAttribute("aria-pressed"), "true");
  eye.click();
  assert.equal(input.type, "password");
  eye.click();
  input.value = SECRET;
  body(env).querySelector("[data-pi-native-prompt]").dispatchEvent({ type: "submit" });
  await tick();
  assert.equal(input.type, "password", "the field is masked again after the secret is sent");
  assert.equal(input.value, "");
  assert.ok(!JSON.stringify(body(env).textContent).includes(SECRET));

  es.emit("prompt", { prompt_id: "p2", kind: "text", message: "Name" });
  assert.equal(body(env).querySelector("[data-pi-native-reveal]"), null, "plain text prompts have no eye");
});

test("pagehide cancels a running attempt through sendBeacon, or a keepalive fetch when beacons are unavailable", async () => {
  const env = makeEnv({ routes: { "pi/native-login/start": startRoute(), "pi/native-login/cancel": () => ({ state: "cancelled" }) } });
  const { native } = await startNative(env, {});
  env.win.dispatchEvent({ type: "pagehide" });
  assert.equal(env.beacons.length, 1);
  assert.equal(env.beacons[0].url, "/api/account/pi/native-login/cancel");
  assert.equal(JSON.parse(await env.beacons[0].blob.text()).attempt, "att-1");
  assert.equal(env.beacons[0].blob.type, "application/json");
  assert.ok(native.isRunning());

  const fb = makeEnv({ noBeacon: true, routes: { "pi/native-login/start": startRoute(), "pi/native-login/cancel": () => ({ state: "cancelled" }) } });
  await startNative(fb, {});
  fb.win.dispatchEvent({ type: "pagehide" });
  await tick();
  const call = fb.calls.find(c => c.path === "pi/native-login/cancel");
  assert.ok(call && call.keepalive === true, "the fallback uses a keepalive fetch");
  assert.deepEqual(call.body, { attempt: "att-1" });

  const done = makeEnv({ routes: { "pi/native-login/start": startRoute() } });
  const d = await startNative(done, {});
  d.es.emit("done", { slot_id: "new-1", label: "New", providers: [] });
  await tick();
  done.win.dispatchEvent({ type: "pagehide" });
  assert.equal(done.beacons.length, 0, "a finished attempt is not cancelled again");
  assert.equal((done.winListeners.pagehide || []).length, 0, "the pagehide listener is removed on teardown");
});

test("a permanently lost stream cancels the attempt; abandon() drops the modal and cancels without a reply", async () => {
  const env = makeEnv({ routes: { "pi/native-login/start": startRoute(), "pi/native-login/cancel": () => ({ state: "cancelled" }) } });
  const { es } = await startNative(env, {});
  es.readyState = 2;
  es.onerror();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/native-login/cancel")?.body, { attempt: "att-1" }, "stream loss frees the daemon child");

  const ab = makeEnv({ routes: { "pi/native-login/start": startRoute() } });
  const { native } = await startNative(ab, {});
  native.abandon();
  assert.equal(body(ab).querySelector("[data-pi-native-modal]"), null);
  assert.equal(ab.beacons.length, 1);
  assert.equal(native.isRunning(), false);
  native.abandon(); // idempotent with no modal
  assert.equal(ab.beacons.length, 1);
});

test("slot provider chips use the server-supplied display name with no catalog fetch", async () => {
  const env = makeEnv({ routes: {} });
  const nav = { status: { loopback_peer: true, pi_runtime: { installed: true, version: "1.5.2", installing: false, error: "" },
    slots: { "pi-rpc": [{ id: "default", harness: "pi-rpc", active: true, pi_providers: [{ id: "openai", type: "oauth", name: "OpenAI (ChatGPT)" }, { id: "weird", type: "api_key" }] }] } } };
  const ctx = { nav, refreshStatus: async () => {}, el: env.el, append: env.append, t: env.t, h: env.h, accountRequest: env.win.WsSettingsAccountShared.accountRequest };
  const pirpc = env.win.WsSettingsAccountPiRPC.create(ctx);
  env.doc.body.append(pirpc.element);
  pirpc.render();
  await tick();
  const txt = id => pirpc.element.querySelector(`[data-pi-providers="default"] [data-pi-provider="${id}"]`).textContent;
  assert.match(txt("openai"), /OpenAI \(ChatGPT\)/);
  assert.match(txt("weird"), /weird/, "a missing name falls back to the id");
  assert.equal(env.calls.filter(c => c.path === "pi/providers").length, 0, "rendering chips fetches nothing");
  pirpc.destroy();
});

test("every locale carries the eye aria-labels", () => {
  const dir = path.join(__dirname, "..", "wsi18n", "tables");
  for (const f of fs.readdirSync(dir).filter(n => n.endsWith(".json"))) {
    const tbl = JSON.parse(fs.readFileSync(path.join(dir, f), "utf8"));
    for (const k of ["pi_native_secret_show", "pi_native_secret_hide", "pi_native_title"]) {
      assert.ok(tbl["js.settings.account." + k]?.trim(), `${f} lacks ${k}`);
    }
    assert.match(tbl["js.settings.account.pi_native_title"], /\{0\}/, `${f} title keeps the provider placeholder`);
  }
});
