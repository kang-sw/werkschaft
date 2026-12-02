import { test } from "node:test";
import assert from "node:assert/strict";
import { INTENT_MS_MAX, INTENT_STEPS_MAX, sanitizeQuip, shouldDropScriptIntent, validateIntent, WARNINGS_MAX } from "./intent.ts";
import type { IntentCatalog } from "./intent.ts";

const EMPTY: IntentCatalog = { clips: [], expressions: [], gestures: [] };
const PACK: IntentCatalog = { clips: ["bow_v2", "spin"], expressions: ["happy", "oo", "focused"], gestures: ["wave", "point"] };

function ok(raw: unknown, catalog = EMPTY) {
  const result = validateIntent(raw, catalog);
  assert.equal(result.ok, true, result.ok ? "" : result.error);
  return result as Extract<typeof result, { ok: true }>;
}

function violation(raw: unknown, catalog = EMPTY): string {
  const result = validateIntent(raw, catalog);
  assert.equal(result.ok, false, "expected a protocol violation for " + JSON.stringify(raw));
  return (result as Extract<typeof result, { ok: false }>).error;
}

test("null and undefined are a valid fall-through", () => {
  assert.deepEqual(validateIntent(null, EMPTY), { ok: true, intent: null, warnings: [] });
  assert.deepEqual(validateIntent(undefined, EMPTY), { ok: true, intent: null, warnings: [] });
});

test("full beat vocabulary with a clip overlay survives validation", () => {
  const raw = {
    id: "my_beat", pose: "stand", expression: "happy", gesture: "wave", gaze: "prop:drone", fx: "sparkle",
    clip: "bow_v2", stage: "double-hop", prop: { id: "drone", motion: "hand-liftoff", action: "launch", from: "hand", to: "hud-roster" },
    durationMs: 1200, speech: "Done!", priority: 30,
    steps: [
      { ms: 400, pose: "stand", expression: "oo", gesture: "point", gaze: "up", fx: "ponder", clip: "spin", stage: "hop-bounce", prop: "mail" },
      { ms: 800, expression: "focused", gaze: "whiteboard-ask" },
    ],
  };
  const { intent, warnings } = ok(raw, PACK);
  assert.deepEqual(intent, raw);
  assert.deepEqual(warnings, []);
  assert.notEqual(intent, raw);
  assert.notEqual(intent!.prop, raw.prop);
});

test("priority clamps into the script band 1..55", () => {
  const cases: Array<[unknown, number]> = [[62, 55], [100, 55], [55, 55], [56, 55], [0, 1], [-5, 1], [1, 1], [30, 30], [12.5, 12.5], [undefined, 1]];
  for (const [priority, expected] of cases) {
    assert.equal(ok({ pose: "stand", priority }).intent!.priority, expected, String(priority));
  }
  for (const priority of [NaN, Infinity, -Infinity, "10"]) assert.match(violation({ pose: "stand", priority }), /priority/);
});

test("speech follows the 140-code-point quip rule", () => {
  assert.equal(sanitizeQuip("  hi\u0000\u0007there\n\u009f!  "), "hi there !");
  const emoji = "😀".repeat(150);
  assert.equal(Array.from(sanitizeQuip(emoji)).length, 140);
  assert.equal(sanitizeQuip("a".repeat(139) + " b"), "a".repeat(139));
  assert.equal(ok({ speech: "  line\r\nbreak  " }).intent!.speech, "line break");
  assert.equal(ok({ pose: "stand", speech: "\u0001\u0002 " }).intent!.speech, undefined);
  assert.equal(ok({ speech: "   " }).intent, null);
  assert.match(violation({ speech: 42 }), /speech/);
});

test("protocol violations reject the intent", () => {
  for (const raw of ["wave", 5, true, [], [{ pose: "stand" }]]) violation(raw);
  assert.match(violation({ pose: 5 }), /pose/);
  assert.match(violation({ gaze: {} }), /gaze/);
  assert.match(violation({ clip: ["a"] }), /clip/);
  assert.match(violation({ id: 7, pose: "stand" }), /id/);
  assert.match(violation({ durationMs: Infinity, pose: "stand" }), /durationMs/);
  assert.match(violation({ durationMs: "100", pose: "stand" }), /durationMs/);
  assert.match(violation({ steps: {} }), /steps/);
  assert.match(violation({ steps: [5] }), /steps\[0\]/);
  assert.match(violation({ steps: [{ pose: "stand" }] }), /ms/);
  assert.match(violation({ steps: [{ ms: NaN }] }), /ms/);
  assert.match(violation({ steps: Array.from({ length: INTENT_STEPS_MAX + 1 }, () => ({ ms: 10 })) }), /steps/);
  assert.match(violation({ prop: 5 }), /prop/);
  assert.match(violation({ prop: { id: 5 } }), /prop\.id/);
  assert.match(violation({ prop: { id: "drone", motion: 3 } }), /prop\.motion/);
  ok({ steps: Array.from({ length: INTENT_STEPS_MAX }, () => ({ ms: 10 })) });
});

test("unknown catalog names and malformed IDs drop with a warning, not a violation", () => {
  const { intent, warnings } = ok({
    pose: "stand", expression: "smirk", gesture: "salute", clip: "missing_clip", fx: "bad id!",
    gaze: "prop:", prop: { id: "drone", colour: "red" }, extra: "SECRET",
    steps: [{ ms: 100, clip: "nope", expression: "happy", note: "x" }],
  }, PACK);
  assert.deepEqual(intent, { pose: "stand", prop: { id: "drone" }, priority: 1, steps: [{ ms: 100, expression: "happy" }] });
  assert.equal(warnings.length, 9);
  assert.ok(warnings.some(w => w.includes("smirk")));
  assert.ok(warnings.some(w => w.includes("missing_clip")));
  assert.ok(warnings.some(w => w.includes("steps[0].clip")));
  assert.ok(warnings.some(w => w.includes("intent.extra")));
  // An empty catalog list does not constrain its field.
  assert.deepEqual(ok({ expression: "smirk", clip: "any_clip", gesture: "salute" }).intent,
    { expression: "smirk", clip: "any_clip", gesture: "salute", priority: 1 });
});

test("ms values clamp and empty intents fall through", () => {
  const { intent } = ok({ pose: "stand", durationMs: 1e9, steps: [{ ms: -5 }, { ms: 1e9 }] });
  assert.equal(intent!.durationMs, INTENT_MS_MAX);
  assert.deepEqual(intent!.steps, [{ ms: 0 }, { ms: INTENT_MS_MAX }]);
  const empty = ok({ priority: 20, durationMs: 100 });
  assert.equal(empty.intent, null);
  assert.equal(empty.warnings.length, 1);
  assert.deepEqual(ok({ pose: undefined, gaze: null, expression: "oo" }).intent, { expression: "oo", priority: 1 });
});

test("warnings stay bounded", () => {
  const raw: { [key: string]: unknown } = { pose: "stand" };
  for (let i = 0; i < 40; i++) raw["junk" + i] = i;
  const { warnings } = ok(raw);
  assert.equal(warnings.length, WARNINGS_MAX);
  assert.match(warnings[WARNINGS_MAX - 1]!, /more warnings omitted/);
});

test("urgent posture guard drops script intents", () => {
  assert.equal(shouldDropScriptIntent({ activity: "permission", now: 10, alertUntil: 0 }), true);
  assert.equal(shouldDropScriptIntent({ activity: "error", now: 10, alertUntil: 0 }), true);
  assert.equal(shouldDropScriptIntent({ activity: "idle", now: 10, alertUntil: 11 }), true);
  assert.equal(shouldDropScriptIntent({ activity: "idle", now: 11, alertUntil: 11 }), false);
  assert.equal(shouldDropScriptIntent({ activity: "tool", now: 10, alertUntil: undefined }), false);
  assert.equal(shouldDropScriptIntent({ activity: "replying", now: 10, alertUntil: -Infinity }), false);
  assert.equal(shouldDropScriptIntent({}), false);
});
