// Shared pure validation for companion state-machine ephemeral memory.
//
// The pack-visible write envelope is `{ schema: 1, value, ttlMs? }` and the
// host-stamped snapshot is `{ schema: 1, value, savedAtMs }`. Both envelopes
// are validated strictly (own enumerable data keys only, no extra keys, no
// accessors) at every layer that touches them: the Worker before relay, the
// host before commit, `buildContext` before a snapshot reaches a script, and
// the dashboard page when it bootstraps or mirrors a snapshot.
//
// Adversarial inputs are handled without invoking getters or serializing the
// original: traversal reads property descriptors only, builds a fresh plain
// clone, and accounts a lower-bound serialized size as it goes so unbounded
// inputs abort early. Exact UTF-8 JSON sizes are then measured on the clone
// with `JSON.stringify` semantics (no `<>&` escaping, Unicode as-is). Depth
// counts containers: the `value` object is depth 1, nested objects/arrays add
// one each, so scalar leaves inside a depth-4 container are allowed.

import type { MemoryCommit, MemorySnapshot, MemoryWrite } from "./types.ts";

export const MEMORY_SCHEMA = 1;
/** Maximum UTF-8 JSON byte length of either memory envelope. */
export const MEMORY_MAX_BYTES = 1024;
/** Maximum container nesting depth of `value` (its root object is depth 1). */
export const MEMORY_DEPTH_MAX = 4;
/** Default write lifetime when `ttlMs` is omitted (30 minutes). */
export const MEMORY_TTL_DEFAULT_MS = 1800000;
/** Maximum accepted `ttlMs` when provided. */
export const MEMORY_TTL_MAX_MS = 1800000;
/** Constant diagnostic for a dropped invalid write; never carries payload data. */
export const MEMORY_INVALID_WARNING = "companion state machine memory write dropped: invalid payload";
export const MEMORY_SAVED_AT_HEADER = "X-Companion-Memory-Saved-At-Ms";
export const MEMORY_EXPIRES_AT_HEADER = "X-Companion-Memory-Expires-At-Ms";

const DANGEROUS_KEYS = new Set(["__proto__", "constructor", "prototype"]);
const INVALID = Symbol("invalid-memory-value");

export type MemoryValueValidation = { ok: true; value: Record<string, unknown> } | { ok: false };
export type MemoryWriteValidation = { ok: true; value: MemoryWrite } | { ok: false };
export type MemorySnapshotValidation = { ok: true; value: MemorySnapshot } | { ok: false };
export type MemoryTimestampPairValidation =
  | { ok: true; savedAtMs: number; expiresAtMs: number }
  | { ok: false };
export type MemoryBootstrapValidation =
  | { ok: true; snapshot: MemorySnapshot; savedAtMs: number; expiresAtMs: number }
  | { ok: false };

type Budget = { minBytes: number };

function charge(budget: Budget, bytes: number): boolean {
  budget.minBytes += bytes;
  return budget.minBytes <= MEMORY_MAX_BYTES;
}

function isPlainObject(value: unknown): value is { [key: string]: unknown } {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return false;
  const proto: unknown = Object.getPrototypeOf(value);
  if (proto === null || proto === Object.prototype) return true;
  // Cross-realm plain objects: their Object.prototype itself has no prototype.
  return proto !== null && typeof proto === "object" && Object.getPrototypeOf(proto) === null;
}

type Entry = { key: string; value: unknown };

/** Own enumerable data entries of a plain object; null on any violation. */
function objectEntries(value: object, budget: Budget): Entry[] | null {
  const keys = Reflect.ownKeys(value);
  const entries: Entry[] = [];
  for (const key of keys) {
    if (typeof key !== "string" || DANGEROUS_KEYS.has(key)) return null;
    const desc = Object.getOwnPropertyDescriptor(value, key);
    if (!desc || !("value" in desc) || desc.enumerable !== true) return null;
    // Lower-bound charge: quoted key + colon, plus a separator between entries.
    if (!charge(budget, key.length + 3 + (entries.length > 0 ? 1 : 0))) return null;
    entries.push({ key, value: desc.value });
  }
  return entries;
}

/** Dense own enumerable data elements of an array; null for holes/extras/accessors. */
function arrayEntries(value: unknown[], budget: Budget): Entry[] | null {
  const lengthDesc = Object.getOwnPropertyDescriptor(value, "length");
  if (!lengthDesc || !("value" in lengthDesc) || typeof lengthDesc.value !== "number" ||
    !Number.isSafeInteger(lengthDesc.value) || lengthDesc.value < 0) return null;
  const len: number = lengthDesc.value;
  // Each element costs at least one serialized byte plus a separator; a longer
  // array can never fit the byte budget, so reject before walking it.
  if (len > MEMORY_MAX_BYTES) return null;
  const keys = Reflect.ownKeys(value);
  if (keys.length !== len + 1) return null;
  const entries: Entry[] = new Array(len) as Entry[];
  let filled = 0;
  for (const key of keys) {
    if (key === "length") continue;
    if (typeof key !== "string") return null;
    const index = Number(key);
    if (!Number.isSafeInteger(index) || String(index) !== key || index < 0 || index >= len) return null;
    const desc = Object.getOwnPropertyDescriptor(value, key);
    if (!desc || !("value" in desc) || desc.enumerable !== true) return null;
    if (!charge(budget, filled > 0 ? 1 : 0)) return null;
    entries[index] = { key, value: desc.value };
    filled++;
  }
  return filled === len ? entries : null;
}

function sanitizeNode(node: unknown, depth: number, budget: Budget): unknown {
  if (node === null) return charge(budget, 4) ? null : INVALID;
  const kind = typeof node;
  if (kind === "string") {
    const text = node as string;
    return charge(budget, text.length + 2) ? text : INVALID;
  }
  if (kind === "number") {
    const num = node as number;
    if (!Number.isFinite(num)) return INVALID;
    return charge(budget, String(num).length) ? num : INVALID;
  }
  if (kind === "boolean") return charge(budget, node === true ? 4 : 5) ? node : INVALID;
  if (kind !== "object") return INVALID;
  if (depth > MEMORY_DEPTH_MAX) return INVALID;
  if (!charge(budget, 2)) return INVALID;
  if (Array.isArray(node)) {
    const entries = arrayEntries(node, budget);
    if (!entries) return INVALID;
    const out: unknown[] = [];
    for (const entry of entries) {
      const child = sanitizeNode(entry.value, depth + 1, budget);
      if (child === INVALID) return INVALID;
      out.push(child);
    }
    return out;
  }
  if (!isPlainObject(node)) return INVALID;
  const entries = objectEntries(node, budget);
  if (!entries) return INVALID;
  const out: { [key: string]: unknown } = {};
  for (const entry of entries) {
    const child = sanitizeNode(entry.value, depth + 1, budget);
    if (child === INVALID) return INVALID;
    out[entry.key] = child;
  }
  return out;
}

/** Sanitized fresh clone of a memory `value`, or null when invalid/oversized. */
function sanitizeMemoryValue(value: unknown): Record<string, unknown> | null {
  if (!isPlainObject(value)) return null;
  const budget: Budget = { minBytes: 0 };
  const cloned = sanitizeNode(value, 1, budget);
  if (cloned === INVALID || cloned === null || typeof cloned !== "object") return null;
  return cloned as Record<string, unknown>;
}

/** UTF-8 byte length of a string, counted per code point (surrogates included). */
function utf8ByteLength(text: string): number {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code < 0x80) bytes += 1;
    else if (code < 0x800) bytes += 2;
    else if (code >= 0xd800 && code <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        bytes += 4;
        i++;
      } else bytes += 3;
    } else bytes += 3;
  }
  return bytes;
}

/**
 * Exact UTF-8 length of the `JSON.stringify` form of a value (Infinity when
 * the value is not stringifiable). Callers pass already-validated, bounded
 * clones; this never stringifies an unvalidated pack payload.
 */
export function memoryJsonByteLength(value: unknown): number {
  let json: string | undefined;
  try {
    json = JSON.stringify(value);
  } catch {
    return Number.POSITIVE_INFINITY;
  }
  return json === undefined ? Number.POSITIVE_INFINITY : utf8ByteLength(json);
}

function withinByteBudget(value: unknown): boolean {
  return memoryJsonByteLength(value) <= MEMORY_MAX_BYTES;
}

/** Strict envelope entries: plain object, allowed own enumerable data keys only. */
function envelopeEntries(
  value: unknown,
  allowed: ReadonlySet<string>,
  required: readonly string[],
): Map<string, unknown> | null {
  if (!isPlainObject(value)) return null;
  const keys = Reflect.ownKeys(value);
  const entries = new Map<string, unknown>();
  for (const key of keys) {
    if (typeof key !== "string" || !allowed.has(key)) return null;
    const desc = Object.getOwnPropertyDescriptor(value, key);
    if (!desc || !("value" in desc) || desc.enumerable !== true) return null;
    entries.set(key, desc.value);
  }
  for (const key of required) {
    if (!entries.has(key)) return null;
  }
  return entries;
}

/** A provided `ttlMs` must be a finite number in `(0, 1800000]`; never clamped. */
export function isValidMemoryTtlMs(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 && value <= MEMORY_TTL_MAX_MS;
}

/** Validates a memory `value`, returning a fresh plain clone when accepted. */
export function validateMemoryValue(value: unknown): MemoryValueValidation {
  try {
    const cloned = sanitizeMemoryValue(value);
    if (!cloned || !withinByteBudget(cloned)) return { ok: false };
    return { ok: true, value: cloned };
  } catch {
    return { ok: false };
  }
}

const WRITE_KEYS = new Set(["schema", "value", "ttlMs"]);
const SNAPSHOT_KEYS = new Set(["schema", "value", "savedAtMs"]);

/**
 * Validates a `setMemory` write envelope (`{ schema: 1, value, ttlMs? }`)
 * strictly and returns a fresh clone. An explicitly present but invalid
 * `ttlMs` rejects the write; omission is allowed. The serialized write
 * envelope must fit the UTF-8 byte budget.
 */
export function validateMemoryWrite(payload: unknown): MemoryWriteValidation {
  try {
    if (payload === null) return { ok: false };
    const entries = envelopeEntries(payload, WRITE_KEYS, ["schema", "value"]);
    if (!entries || entries.get("schema") !== MEMORY_SCHEMA) return { ok: false };
    let ttlMs: number | undefined;
    if (entries.has("ttlMs")) {
      const ttl = entries.get("ttlMs");
      if (!isValidMemoryTtlMs(ttl)) return { ok: false };
      ttlMs = ttl;
    }
    const value = sanitizeMemoryValue(entries.get("value"));
    if (!value) return { ok: false };
    const write: MemoryWrite = ttlMs === undefined
      ? { schema: 1, value }
      : { schema: 1, value, ttlMs };
    if (!withinByteBudget(write)) return { ok: false };
    return { ok: true, value: write };
  } catch {
    return { ok: false };
  }
}

/** Epoch milliseconds: a non-negative safe integer. */
export function isValidMemoryEpochMs(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

/**
 * Validates a host-stamped snapshot (`{ schema: 1, value, savedAtMs }`)
 * strictly and returns a fresh clone. `savedAtMs` must be a safe-integer
 * epoch millisecond value and the serialized snapshot must fit the budget.
 */
export function validateMemorySnapshot(payload: unknown): MemorySnapshotValidation {
  try {
    const entries = envelopeEntries(payload, SNAPSHOT_KEYS, ["schema", "value", "savedAtMs"]);
    if (!entries || entries.get("schema") !== MEMORY_SCHEMA) return { ok: false };
    const savedAtMs = entries.get("savedAtMs");
    if (!isValidMemoryEpochMs(savedAtMs)) return { ok: false };
    const value = sanitizeMemoryValue(entries.get("value"));
    if (!value) return { ok: false };
    const snapshot: MemorySnapshot = { schema: 1, value, savedAtMs };
    if (!withinByteBudget(snapshot)) return { ok: false };
    return { ok: true, value: snapshot };
  } catch {
    return { ok: false };
  }
}

export function isMemoryWrite(value: unknown): value is MemoryWrite {
  return validateMemoryWrite(value).ok;
}

export function isMemorySnapshot(value: unknown): value is MemorySnapshot {
  return validateMemorySnapshot(value).ok;
}

/** Parses an epoch-millisecond header value; null unless a safe integer string/number. */
export function parseMemoryEpochHeader(value: unknown): number | null {
  if (typeof value === "number") return isValidMemoryEpochMs(value) ? value : null;
  if (typeof value !== "string") return null;
  const text = value.trim();
  if (!/^(0|[1-9]\d*)$/.test(text)) return null;
  const parsed = Number(text);
  return isValidMemoryEpochMs(parsed) ? parsed : null;
}

/** Formats a safe-integer epoch millisecond value for a header; null when invalid. */
export function formatMemoryEpochHeader(value: unknown): string | null {
  return isValidMemoryEpochMs(value) ? String(value) : null;
}

/** `savedAtMs < expiresAtMs <= savedAtMs + MEMORY_TTL_MAX_MS`, both safe integers. */
export function validateMemoryTimestampPair(
  savedAtMs: unknown,
  expiresAtMs: unknown,
): MemoryTimestampPairValidation {
  if (!isValidMemoryEpochMs(savedAtMs) || !isValidMemoryEpochMs(expiresAtMs)) return { ok: false };
  if (expiresAtMs <= savedAtMs) return { ok: false };
  if (expiresAtMs - savedAtMs > MEMORY_TTL_MAX_MS) return { ok: false };
  return { ok: true, savedAtMs, expiresAtMs };
}

/**
 * Bootstrap validation for a daemon snapshot plus its expiry header: the
 * snapshot and the timestamp pair must be valid, the saved time must not be
 * in the future relative to `nowMs`, and the deadline must not have passed.
 * The original deadline is preserved, never restarted.
 */
export function validateMemoryBootstrapSnapshot(
  snapshot: unknown,
  expiresAtHeader: unknown,
  nowMs: unknown,
): MemoryBootstrapValidation {
  try {
    const checked = validateMemorySnapshot(snapshot);
    if (!checked.ok || !isValidMemoryEpochMs(nowMs)) return { ok: false };
    const expiresAtMs = parseMemoryEpochHeader(expiresAtHeader);
    if (expiresAtMs === null) return { ok: false };
    const pair = validateMemoryTimestampPair(checked.value.savedAtMs, expiresAtMs);
    if (!pair.ok) return { ok: false };
    if (pair.savedAtMs > nowMs || pair.expiresAtMs <= nowMs) return { ok: false };
    return { ok: true, snapshot: checked.value, savedAtMs: pair.savedAtMs, expiresAtMs: pair.expiresAtMs };
  } catch {
    return { ok: false };
  }
}

function cloneValidatedValue(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(cloneValidatedValue);
  if (value !== null && typeof value === "object") {
    const out: { [key: string]: unknown } = {};
    for (const key of Object.keys(value)) out[key] = cloneValidatedValue((value as { [key: string]: unknown })[key]);
    return out;
  }
  return value;
}

/**
 * Stamps a validated write once: `expiresAtMs = savedAtMs + (ttlMs ??
 * MEMORY_TTL_DEFAULT_MS)`, with no clamping or extension of a provided TTL.
 * Returns null when the write or stamp is invalid, when the resulting
 * deadline is not a safe-integer epoch millisecond value (a fractional TTL
 * cannot be stamped without rounding), or when the stamped snapshot exceeds
 * the byte budget even though the write envelope fit. The returned write and
 * snapshot hold independent clones of the value.
 */
export function stampMemoryWrite(write: unknown, savedAtMs: unknown): MemoryCommit {
  try {
    const checked = validateMemoryWrite(write);
    if (!checked.ok || !isValidMemoryEpochMs(savedAtMs)) return null;
    const ttlMs = checked.value.ttlMs ?? MEMORY_TTL_DEFAULT_MS;
    const expiresAtMs = savedAtMs + ttlMs;
    if (!validateMemoryTimestampPair(savedAtMs, expiresAtMs).ok) return null;
    const snapshot: MemorySnapshot = {
      schema: 1,
      value: cloneValidatedValue(checked.value.value) as Record<string, unknown>,
      savedAtMs,
    };
    if (!withinByteBudget(snapshot)) return null;
    return { write: checked.value, snapshot, expiresAtMs };
  } catch {
    return null;
  }
}
