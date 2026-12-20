import { test } from "node:test";
import assert from "node:assert/strict";
import {
  MEMORY_EXPIRES_AT_HEADER, MEMORY_INVALID_WARNING, MEMORY_SAVED_AT_HEADER, MEMORY_TTL_DEFAULT_MS,
  MEMORY_TTL_MAX_MS, stampMemoryWrite, validateMemoryBootstrapSnapshot, validateMemorySnapshot,
  validateMemoryTimestampPair, validateMemoryWrite,
} from "./memory.ts";
import type { MemoryWrite } from "./types.ts";

const SAVED = 1700000000000;
const byteLength = (value: unknown): number =>
  new TextEncoder().encode(JSON.stringify(value)).length;
const writeOf = (value: unknown, ttlMs?: unknown): unknown =>
  ttlMs === undefined ? { schema: 1, value } : { schema: 1, value, ttlMs };
/** A write whose serialized envelope is exactly `target` UTF-8 bytes. */
const exactWrite = (target: number): MemoryWrite => {
  const overhead = byteLength({ schema: 1, value: { s: "" } });
  return { schema: 1, value: { s: "x".repeat(target - overhead) } };
};
/** A snapshot whose serialized form is exactly `target` UTF-8 bytes. */
const exactSnapshot = (target: number): unknown => {
  const overhead = byteLength({ schema: 1, value: { s: "" }, savedAtMs: SAVED });
  return { schema: 1, value: { s: "x".repeat(target - overhead) }, savedAtMs: SAVED };
};

test("memory wire constants are the documented header names, TTL bound, and a payload-free warning", () => {
  assert.equal(MEMORY_TTL_DEFAULT_MS, 1800000);
  assert.equal(MEMORY_TTL_MAX_MS, 1800000);
  assert.equal(MEMORY_SAVED_AT_HEADER, "X-Companion-Memory-Saved-At-Ms");
  assert.equal(MEMORY_EXPIRES_AT_HEADER, "X-Companion-Memory-Expires-At-Ms");
  assert.equal(MEMORY_INVALID_WARNING.includes("{"), false);
});

test("validateMemoryWrite accepts minimal, TTL'd and fractional-TTL writes as fresh clones", () => {
  assert.deepEqual(validateMemoryWrite({ schema: 1, value: { a: 1 } }),
    { ok: true, value: { schema: 1, value: { a: 1 } } });
  assert.deepEqual(validateMemoryWrite({ schema: 1, value: {}, ttlMs: 1500.9 }),
    { ok: true, value: { schema: 1, value: {}, ttlMs: 1500.9 } });
  assert.deepEqual(validateMemoryWrite({ schema: 1, value: {}, ttlMs: 1800000 }).ok, true);
  const original = { schema: 1, value: { nested: { list: [1, "two", null, true] } } };
  const checked = validateMemoryWrite(original);
  assert.equal(checked.ok, true);
  if (!checked.ok) return;
  original.value.nested.list.push("mutated");
  assert.deepEqual(checked.value.value, { nested: { list: [1, "two", null, true] } });
  assert.notEqual(checked.value.value, original.value);
});

test("validateMemoryWrite rejects every malformed envelope and leaf class", () => {
  const dangerous = JSON.parse('{"__proto__":{"polluted":true},"ok":1}') as unknown;
  const depth5 = { a: { b: { c: { d: { e: 1 } } } } };
  const depth5Array = { a: [[[["x"]]]] };
  const circular: Record<string, unknown> = {};
  circular["self"] = circular;
  const holey: unknown[] = [1, 2];
  holey.length = 4;
  class Instance { a = 1; }
  const invalid: unknown[] = [
    null, undefined, 1, "x", true, [], [1],
    {}, { value: {} }, { schema: 1 }, { schema: 2, value: {} }, { schema: "1", value: {} },
    { schema: 1, value: null }, { schema: 1, value: [] }, { schema: 1, value: "x" },
    { schema: 1, value: {}, extra: 1 }, { schema: 1, value: {}, savedAtMs: SAVED },
    writeOf({ a: undefined }), writeOf({ a: () => 1 }), writeOf({ a: Symbol("s") }),
    writeOf({ a: 10n }), writeOf({ a: NaN }), writeOf({ a: Infinity }), writeOf({ a: -Infinity }),
    writeOf({ a: new Date(0) }), writeOf(new Instance()), writeOf(new Map()),
    writeOf([undefined]), writeOf(holey), writeOf(Object.assign([1], { extra: 1 })),
    writeOf(dangerous),
    writeOf({ nested: JSON.parse('{"constructor":1}') as unknown }),
    writeOf({ nested: JSON.parse('{"a":{"prototype":1}}') as unknown }),
    ({} as Record<string, unknown>)["__proto__"],
    writeOf(depth5), writeOf(depth5Array), writeOf(circular),
    writeOf({ a: { b: { c: { d: [{}] } } } }),
  ];
  invalid.forEach((payload, index) => {
    assert.deepEqual(validateMemoryWrite(payload), { ok: false }, `case ${index}`);
  });
  assert.equal(({} as Record<string, unknown>)["polluted"], undefined, "no prototype pollution");
});

test("depth boundary: scalar leaves inside a depth-4 container pass, depth-5 containers fail", () => {
  assert.equal(validateMemoryWrite(writeOf({ a: { b: { c: { d: 1 } } } })).ok, true);
  assert.equal(validateMemoryWrite(writeOf({ a: [[[1]]] })).ok, true);
  assert.equal(validateMemoryWrite(writeOf({ a: { b: { c: [1] } } })).ok, true);
  assert.equal(validateMemoryWrite(writeOf({ a: { b: { c: { d: {} } } } })).ok, false);
});

test("validateMemoryWrite reads descriptors only: accessors, non-enumerables and symbol keys never fire", () => {
  let calls = 0;
  const value: Record<string, unknown> = {};
  Object.defineProperty(value, "a", { enumerable: true, get: () => { calls++; return 1; } });
  const hidden: Record<string, unknown> = {};
  Object.defineProperty(hidden, "a", { enumerable: false, value: 1 });
  const symbolKeyed: Record<string, unknown> = { a: 1 };
  Object.defineProperty(symbolKeyed, Symbol("k"), { enumerable: true, value: 2 });
  let envelopeCalls = 0;
  const accessorEnvelope: Record<string, unknown> = { schema: 1 };
  Object.defineProperty(accessorEnvelope, "value", { enumerable: true, get: () => { envelopeCalls++; return {}; } });
  for (const payload of [writeOf(value), writeOf(hidden), writeOf(symbolKeyed), accessorEnvelope]) {
    assert.deepEqual(validateMemoryWrite(payload), { ok: false });
  }
  assert.equal(calls, 0);
  assert.equal(envelopeCalls, 0);
});

test("ttlMs is validated, never clamped: invalid provided values reject, omission passes", () => {
  for (const ttlMs of [0, -1, -0.5, 1800001, NaN, Infinity, -Infinity, "500", null, true, {}, Number.MAX_SAFE_INTEGER]) {
    assert.deepEqual(validateMemoryWrite({ schema: 1, value: {}, ttlMs }), { ok: false }, String(ttlMs));
  }
  assert.equal(validateMemoryWrite({ schema: 1, value: {} }).ok, true);
  assert.equal(validateMemoryWrite({ schema: 1, value: {}, ttlMs: 0.5 }).ok, true);
});

test("write envelope 1024-byte bound is exact in UTF-8 bytes, including multibyte text", () => {
  const exact = exactWrite(1024);
  assert.equal(byteLength(exact), 1024);
  assert.equal(validateMemoryWrite(exact).ok, true);
  const over = exactWrite(1025);
  assert.equal(byteLength(over), 1025);
  assert.deepEqual(validateMemoryWrite(over), { ok: false });
  // Fill to exactly 1024 bytes with 2-byte runes plus a 1-byte remainder.
  const overhead = byteLength({ schema: 1, value: { s: "" } });
  const fillBytes = 1024 - overhead;
  const multibyte: MemoryWrite = {
    schema: 1,
    value: { s: "é".repeat(Math.floor(fillBytes / 2)) + "x".repeat(fillBytes % 2) },
  };
  assert.equal(byteLength(multibyte), 1024);
  assert.equal(validateMemoryWrite(multibyte).ok, true);
  const multibyteOver: MemoryWrite = { schema: 1, value: { s: (multibyte.value["s"] as string) + "é" } };
  assert.equal(byteLength(multibyteOver), 1026);
  assert.deepEqual(validateMemoryWrite(multibyteOver), { ok: false });
});

test("stampMemoryWrite stamps the absolute deadline once and keeps write/snapshot clones independent", () => {
  const write = { schema: 1, value: { nested: { n: 1 } }, ttlMs: 1500.9 };
  const commit = stampMemoryWrite(write, SAVED);
  assert.deepEqual(commit, {
    write: { schema: 1, value: { nested: { n: 1 } }, ttlMs: 1500.9 },
    snapshot: { schema: 1, value: { nested: { n: 1 } }, savedAtMs: SAVED },
    expiresAtMs: SAVED + 1500.9,
  });
  if (!commit) return;
  commit.write.value["nested"] = { n: 99 };
  assert.deepEqual(commit.snapshot.value, { nested: { n: 1 } });
  write.value.nested.n = 42;
  assert.deepEqual(commit.snapshot.value, { nested: { n: 1 } });
  // Omitted ttlMs uses the 30-minute default, with no ttlMs key materialized.
  assert.deepEqual(stampMemoryWrite({ schema: 1, value: {} }, SAVED), {
    write: { schema: 1, value: {} },
    snapshot: { schema: 1, value: {}, savedAtMs: SAVED },
    expiresAtMs: SAVED + MEMORY_TTL_DEFAULT_MS,
  });
});

test("stampMemoryWrite drops writes whose stamped snapshot overflows even when the envelope fits", () => {
  const fitsAlone = exactWrite(1024);
  assert.equal(validateMemoryWrite(fitsAlone).ok, true);
  assert.equal(stampMemoryWrite(fitsAlone, SAVED), null);
  // One byte of slack in the envelope is still consumed by the savedAtMs field.
  assert.equal(stampMemoryWrite(exactWrite(1000), SAVED), null);
  const stamped = stampMemoryWrite({ schema: 1, value: { s: "x".repeat(100) } }, SAVED);
  assert.notEqual(stamped, null);
});

test("stampMemoryWrite rejects invalid stamps and safe-integer overflow instead of clamping", () => {
  const write = { schema: 1, value: {} };
  for (const savedAtMs of [-1, 0.5, NaN, Infinity, "1700000000000", null, undefined, 2 ** 53]) {
    assert.equal(stampMemoryWrite(write, savedAtMs), null, String(savedAtMs));
  }
  assert.equal(stampMemoryWrite({ ...write, ttlMs: 0 }, SAVED), null);
  assert.equal(stampMemoryWrite(write, Number.MAX_SAFE_INTEGER), null);
  assert.notEqual(stampMemoryWrite(write, 0), null);
});

test("stampMemoryWrite accepts a valid tiny TTL that rounds to savedAtMs at epoch scale", () => {
  for (const ttlMs of [0.00001, Number.MIN_VALUE]) {
    // Precondition: at this epoch the float spacing swallows the TTL, so
    // the addition rounds back to the stamp itself. Every ttlMs in
    // (0, MEMORY_TTL_MAX_MS] is valid input; this is not ttlMs 0.
    assert.equal(SAVED + ttlMs, SAVED, `ttlMs ${ttlMs} rounds at epoch scale`);
    assert.deepEqual(stampMemoryWrite({ schema: 1, value: { n: 2 }, ttlMs }, SAVED), {
      write: { schema: 1, value: { n: 2 }, ttlMs },
      snapshot: { schema: 1, value: { n: 2 }, savedAtMs: SAVED },
      expiresAtMs: SAVED,
    });
  }
  // The equal pair stays invalid on the safe-integer wire/bootstrap path;
  // only the host stamp accepts the already-expired rounded deadline.
  assert.deepEqual(validateMemoryTimestampPair(SAVED, SAVED), { ok: false });
  assert.equal(stampMemoryWrite({ schema: 1, value: {}, ttlMs: 0 }, SAVED), null);
});

test("validateMemorySnapshot is strict about shape, savedAtMs and its own byte budget", () => {
  assert.deepEqual(validateMemorySnapshot({ schema: 1, value: { a: 1 }, savedAtMs: SAVED }),
    { ok: true, value: { schema: 1, value: { a: 1 }, savedAtMs: SAVED } });
  assert.equal(byteLength(exactSnapshot(1024)), 1024);
  assert.equal(validateMemorySnapshot(exactSnapshot(1024)).ok, true);
  assert.equal(validateMemorySnapshot(exactSnapshot(1025)).ok, false);
  for (const payload of [
    null, [], { schema: 2, value: {}, savedAtMs: SAVED },
    { schema: 1, value: {}, savedAtMs: SAVED + 0.5 }, { schema: 1, value: {}, savedAtMs: -1 },
    { schema: 1, value: {}, savedAtMs: "1700000000000" }, { schema: 1, value: {} },
    { schema: 1, value: {}, savedAtMs: SAVED, ttlMs: 5 },
    { schema: 1, value: {}, savedAtMs: SAVED, expiresAtMs: SAVED + 5 },
    { schema: 1, value: [], savedAtMs: SAVED },
  ]) assert.deepEqual(validateMemorySnapshot(payload), { ok: false }, JSON.stringify(payload));
});

test("validateMemoryTimestampPair enforces saved < expires <= saved + max TTL on safe integers", () => {
  assert.deepEqual(validateMemoryTimestampPair(SAVED, SAVED + 1800000),
    { ok: true, savedAtMs: SAVED, expiresAtMs: SAVED + 1800000 });
  assert.equal(validateMemoryTimestampPair(SAVED, SAVED + 1).ok, true);
  for (const [saved, expires] of [
    [SAVED, SAVED], [SAVED, SAVED - 1], [SAVED, SAVED + 1800001],
    [-1, 5], [SAVED + 0.5, SAVED + 5], [SAVED, SAVED + 5.5],
    ["1700000000000", SAVED + 5], [SAVED, "1700000000005"], [NaN, SAVED],
  ] as unknown[][]) {
    assert.deepEqual(validateMemoryTimestampPair(saved, expires), { ok: false }, `${saved}..${expires}`);
  }
});

test("validateMemoryBootstrapSnapshot preserves the original deadline and rejects future/expired data", () => {
  const snapshot = { schema: 1, value: { a: 1 }, savedAtMs: SAVED };
  const expires = SAVED + 60000;
  assert.deepEqual(validateMemoryBootstrapSnapshot(snapshot, String(expires), SAVED + 45000),
    { ok: true, snapshot, savedAtMs: SAVED, expiresAtMs: expires });
  // Accepted as a number header too, and still valid one millisecond before expiry.
  assert.equal(validateMemoryBootstrapSnapshot(snapshot, expires, expires - 1).ok, true);
  for (const [header, now] of [
    [null, SAVED + 1], [undefined, SAVED + 1], ["", SAVED + 1], ["abc", SAVED + 1],
    ["12.5", SAVED + 1], ["-1", SAVED + 1], ["0012", SAVED + 1], ["99999999999999999999", SAVED + 1],
    [String(SAVED), SAVED + 1], [String(SAVED + 1800001), SAVED + 1],
    [String(expires), SAVED - 1], [String(expires), expires], [String(expires), expires + 1],
    [String(expires), NaN], [String(expires), SAVED + 0.5],
  ] as unknown[][]) {
    assert.deepEqual(validateMemoryBootstrapSnapshot(snapshot, header, now), { ok: false }, `${header}@${now}`);
  }
  assert.deepEqual(validateMemoryBootstrapSnapshot({ schema: 1, value: [], savedAtMs: SAVED }, String(expires), SAVED + 1),
    { ok: false });
});
