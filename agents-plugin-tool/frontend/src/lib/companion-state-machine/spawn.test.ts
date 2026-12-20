import { test } from "node:test";
import assert from "node:assert/strict";
import { SPAWN_PRESET_IDS, validateSpawn, validateSpawns, Violation } from "./spawn.ts";
import { validateIntent } from "./intent.ts";
import { validateMixerState } from "./mixer-state.ts";
import { buildContext, sanitizeEvent } from "./dto.ts";
import { scriptCatalog } from "./catalog.ts";
import { createLayeredClipMixer } from "../companion-clip-v2/layered-mixer.ts";
const catalog = { clips: [], expressions: [], gestures: [], stickers: ["custom", "hearts"] };
const base = { id: "instance", assetId: "hearts", ttlMs: 1200 };
const read = (extra: object = {}) => validateSpawn({ ...base, ...extra }, catalog, () => {});

test("all presets supply defaults; anchors and clamps survive normalization", () => {
  for (const [i, assetId] of SPAWN_PRESET_IDS.entries()) assert.equal(read({ assetId })?.anchor, i < 4 ? "laptop#top" : "head#side");
  for (const anchor of ["laptop#top", "head#top", "head#side", ["midpoint", "hand_l", "hand_r"]]) assert.deepEqual(read({ anchor })?.anchor, anchor);
  assert.deepEqual(read({ offset: [-5, .1, 5], scale: 8, ttlMs: 1 }), { ...base, action: "spawn", kind: "particle", anchor: "head#side", offset: [-.5, .1, .5], scale: 4, ttlMs: 100 });
  assert.equal(read({ scale: -1, ttlMs: 20000 })?.scale, .25);
  assert.equal(read({ ttlMs: 20000 })?.ttlMs, 10000);
});
test("bad types violate; unusable names and absent required values warn and drop", () => {
  for (const extra of [{ id: 1 }, { action: 1 }, { kind: 1 }, { assetId: 1 }, { anchor: 1 }, { offset: [] }, { offset: [1, 2, NaN] }, { scale: "1" }, { ttlMs: Infinity }]) assert.throws(() => read(extra), Violation);
  for (const extra of [{ id: "bad/id" }, { action: "other" }, { kind: "other" }, { assetId: undefined }, { assetId: "missing" }, { ttlMs: undefined }, { anchor: "camera" }, { anchor: "camera#top" }, { anchor: "bad/name" }, { anchor: ["midpoint", "head", "camera"] }, { kind: "sticker", assetId: "custom" }, { kind: "sticker", assetId: "unknown", anchor: "head" }]) {
    const warnings: string[] = [];
    assert.equal(validateSpawn({ ...base, ...extra }, catalog, m => warnings.push(m)), null);
    assert.ok(warnings.length);
  }
  assert.equal(read({ kind: "sticker" })?.anchor, "head#side");
  assert.equal(read({ kind: "sticker", assetId: "custom", anchor: "head" })?.assetId, "custom");
});
test("despawn needs only id; unknown keys strip; intent and step cap is four", () => {
  assert.deepEqual(validateSpawn({ id: "one", action: "despawn" }, {}, () => {}), { id: "one", action: "despawn" });
  const warnings: string[] = [];
  const entry = validateSpawn({ ...base, secret: 1 }, catalog, m => warnings.push(m));
  assert.ok(entry && !("secret" in entry)); assert.equal(warnings.length, 1);
  for (const raw of [null, 1, "spawn", true]) assert.throws(() => validateSpawns(raw, catalog, () => {}), Violation);
  assert.equal(validateMixerState({ spawns: base }, catalog).ok, false);
  assert.equal(validateSpawns(Array(4).fill(base), catalog, () => {}).length, 4);
  assert.throws(() => validateSpawns(Array(5).fill(base), catalog, () => {}), Violation);
  for (const raw of [{ spawn: base }, { steps: [{ ms: 10, spawn: base }] }, { spawn: [base] }, { steps: [{ ms: 10, spawn: [base] }] }]) {
    const result = validateIntent(raw, catalog); assert.ok(result.ok && result.intent);
    assert.deepEqual(result.intent.spawn ?? result.intent.steps?.[0]?.spawn, [read()]);
  }
  for (const raw of [{ spawn: Array(5).fill(base) }, { steps: [{ ms: 1, spawn: Array(5).fill(base) }] }]) assert.equal(validateIntent(raw, catalog).ok, false);
});
test("omitted scale defaults to 0.75 only for Group 1 particles; stickers, Group 2, explicit and clamped scales stay authoritative", () => {
  for (const assetId of SPAWN_PRESET_IDS.slice(0, 4)) {
    assert.equal(read({ assetId })?.scale, .75, assetId);
    assert.equal(read({ assetId, kind: "particle" })?.scale, .75, assetId);
  }
  for (const assetId of SPAWN_PRESET_IDS.slice(4)) assert.equal(read({ assetId })?.scale, 1, assetId);
  assert.equal(read({ kind: "sticker", assetId: "custom", anchor: "head" })?.scale, 1);
  const collisionCatalog = { ...catalog, stickers: ["mail_sent", "agent_done"] };
  for (const assetId of ["mail_sent", "agent_done"]) {
    assert.equal(validateSpawn({ ...base, kind: "sticker", assetId, anchor: "head" }, collisionCatalog, () => {})?.scale, 1, assetId);
    assert.equal(validateSpawn({ ...base, kind: "sticker", assetId }, collisionCatalog, () => {})?.scale, 1, assetId);
  }
  assert.equal(read({ assetId: "mail_sent", scale: 2 })?.scale, 2);
  assert.equal(read({ assetId: "mail_sent", scale: .5 })?.scale, .5);
  assert.equal(read({ assetId: "mail_sent", scale: 8 })?.scale, 4);
  assert.equal(read({ assetId: "mail_sent", scale: -1 })?.scale, .25);
  assert.equal(read({ assetId: "hearts", scale: 2 })?.scale, 2);
  const mixed = validateMixerState({ spawns: [{ id: "cue", assetId: "mail_new", ttlMs: 1200, seq: 3 }] }, catalog);
  assert.ok(mixed.ok && mixed.state && !("fallback" in mixed.state), JSON.stringify(mixed));
  assert.equal(mixed.state.spawns?.[0]?.scale, .75);
  assert.equal(mixed.state.spawns?.[0]?.seq, 3);
  const intent = validateIntent({ spawn: { id: "cue", assetId: "agent_spawn", ttlMs: 1200 } }, catalog);
  assert.ok(intent.ok && intent.intent?.spawn?.[0]?.scale === .75, JSON.stringify(intent));
});
test("validated mixer spawn reaches callback intact once per sequence", () => {
  const result = validateMixerState({ spawns: [{ ...base, seq: 2 }] }, catalog);
  assert.ok(result.ok && result.state && !("fallback" in result.state));
  const fired: unknown[] = [];
  const mixer = createLayeredClipMixer(() => undefined, { onSpawn: value => fired.push(value) });
  mixer.setState(result.state); mixer.setState(result.state);
  assert.deepEqual(fired, result.state.spawns);
  assert.equal((fired[0] as typeof base).assetId, "hearts");
});
test("context catalogs and clip marks expose bounded sanitized data", () => {
  assert.deepEqual(buildContext({ catalog: { stickers: { custom: {} } } }).catalog.stickers, ["custom"]);
  assert.deepEqual(buildContext({}).catalog.particles, [...SPAWN_PRESET_IDS]);
  assert.deepEqual(scriptCatalog({ stickers: { custom: {} } }, {}).stickers, ["custom"]);
  const event = (payload: object) => sanitizeEvent({ kind: "clip:mark", atMs: 1, payload });
  assert.deepEqual(event({ clip: "idle", mark: "pop", timeSec: .12345, secret: 1 })?.payload, { clip: "idle", mark: "pop", timeSec: .123 });
  for (const timeSec of [-1, 601, Infinity, "1", undefined]) assert.equal(event({ clip: "idle", mark: "pop", timeSec }), null);
  assert.equal(event({ clip: "bad/path", mark: "pop", timeSec: 1 }), null);
  assert.equal(event({ clip: "idle", mark: "bad/path", timeSec: 1 }), null);
});
