import assert from "node:assert/strict";
import test from "node:test";
import { sanitize, validBatch } from "./wire.ts";

const entry = { seq: 1, t: 1, kind: "error", message: "load" };

test("wire requires flat, known fields and strictly advancing safe sequence numbers", () => {
  const next = { ...entry, seq: 2 };
  for (const kind of ["console.error", "console.warn", "resource-error", "error", "unhandledrejection",
    "csp", "webgl", "canvas", "lifecycle", "boot", "intervention", "unclean-exit"]) {
    assert.ok(validBatch({ entries: [{ ...entry, kind }, next], fatal: false }), kind);
  }
  assert.ok(validBatch({ entries: [next], fatal: true }, 1));
  assert.equal(validBatch({ entries: [next] }, 2), false);
  for (const bad of [null, {}, { entries: [] }, { entries: [entry], fatal: 1 }, { entries: [entry], extra: 1 },
    { entries: [entry, entry] }, { entries: [next, entry] }, { entries: new Array(1) },
    { entries: Array.from({ length: 33 }, (_, i) => ({ ...entry, seq: i + 1 })) }]) {
    assert.equal(validBatch(bad), false);
  }
  for (const bad of [null, Object.create(entry), { ...entry, stack: "no" }, { ...entry, kind: "log" },
    { ...entry, source: null }, { ...entry, message: { raw: "data" } }, { ...entry, session: 1 },
    { ...entry, tab: ["a"] }, { ...entry, t: 8_640_000_000_000_001 },
    ...[0, -1, NaN, 1.5, "1", Number.MAX_SAFE_INTEGER + 1].flatMap(n => [{ ...entry, seq: n }, { ...entry, t: n }]),
    ...Object.keys(entry).map(k => Object.fromEntries(Object.entries(entry).filter(([key]) => key !== k)))]) {
    assert.equal(validBatch({ entries: [bad] }), false, JSON.stringify(bad));
  }
  const getter = Object.defineProperty({ ...entry }, "message", { get: () => assert.fail("getter ran") });
  assert.equal(validBatch({ entries: [getter] }), false);
});

test("wire limits count UTF-8 bytes including JSON escaping and permit the exact boundary", () => {
  for (const [field, max] of Object.entries({ message: 2048, source: 512, session: 128, tab: 128 })) {
    const value = "😎".repeat(max / 4);
    assert.ok(validBatch({ entries: [{ ...entry, [field]: value }] }), field);
    assert.equal(validBatch({ entries: [{ ...entry, [field]: value + "!" }] }), false, field);
    assert.equal(sanitize(value + "끝", max), value);
    assert.equal(sanitize(value, max - 1), value.slice(0, -2));
  }
  const entries = Array.from({ length: 32 }, (_, i) => ({ ...entry, seq: i + 1, message: "한".repeat(660) }));
  const batch = { entries };
  const remaining = 65_536 - Buffer.byteLength(JSON.stringify(batch));
  for (let i = 0; i < remaining; i++) entries[i % entries.length]!.message += "x";
  assert.equal(Buffer.byteLength(JSON.stringify(batch)), 65_536);
  assert.ok(validBatch(batch));
  entries[0]!.message = entries[0]!.message.slice(0, -1) + '"';
  assert.equal(Buffer.byteLength(JSON.stringify(batch)), 65_537);
  assert.equal(validBatch(batch), false);
});

test("automatic reports mask manual dump credential families before clipping", () => {
  const fields = ["access_token", "password", "passwd", "secret", "authorization", "credential", "signature",
    "ticket", "session.key", "session-link", "api_key", "access-key", "private key", "code_challenge",
    "user_code", "devicecode", "verifier", "code", "key", "session", "link", "sig", "state", "otp",
    "private", "ws_dashboard_localhost", "ws_dashboard_screenshot_render"];
  for (const message of [
    ...fields.map(key => 'failed {"' + key + '":"privateValue"}'),
    "request https://privateUser:privateValue@example.test/a", "load /bundle?x=privateValue#privateFragment",
    "/bundle#privateFragment", "Cookie: a=privateValue; b=privateValue", "Set-Cookie: sid=privateValue",
    "Bearer privateValue", "Basic ajph; trailing", "eyJprivateValue.abcdefgh.privateValue",
    "0123456789abcdef0123456789abcdef", "data:text/plain,privateValue", "blob:privateValue",
    '<input type="password" value="privateValue">', '<script>privateValue</script>', '<style>privateValue</style>',
    "https://privateUser:privateValue…(+20)",
  ]) {
    assert.doesNotMatch(sanitize(message, 2048), /privateUser|privateValue|privateFragment|0123456789abcdef|ajph/, message);
  }
  assert.equal(sanitize("bundle failed at /app.js", 2048), "bundle failed at /app.js");
});
