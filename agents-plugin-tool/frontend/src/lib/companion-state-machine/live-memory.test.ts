import { test } from "node:test";
import assert from "node:assert/strict";
import { createLiveMemory } from "./live-memory.ts";
import {
  MEMORY_EXPIRES_AT_HEADER, MEMORY_SAVED_AT_HEADER, stampMemoryWrite,
} from "./memory.ts";
import type { MemoryCommit } from "./types.ts";

const T0 = 1700000000000;
const PACK = "pack";

type FetchCall = {
  url: string;
  init?: RequestInit;
  signal: AbortSignal | undefined;
  resolve(response: Response): void;
  reject(err: unknown): void;
};

function fakeResponse(
  status: number, body: string, headers: Record<string, string> = {}, text?: () => Promise<string>,
): Response {
  return {
    ok: status >= 200 && status < 300, status,
    headers: { get: (key: string) => headers[key] ?? null },
    text: text ?? (async () => body),
  } as unknown as Response;
}

function fixture(startNow = T0) {
  let now = startNow;
  let nextId = 1;
  const timers = new Map<number, { at: number; fn(): void }>();
  const calls: FetchCall[] = [];
  const mem = createLiveMemory({
    now: () => now,
    fetch: (input, init) => new Promise<Response>((resolve, reject) => {
      calls.push({ url: String(input), init, signal: init?.signal as AbortSignal | undefined, resolve, reject });
    }),
    setTimeout(fn, ms) {
      const id = nextId++;
      timers.set(id, { at: now + Math.max(0, ms), fn });
      return id;
    },
    clearTimeout(handle) { timers.delete(handle as number); },
  });
  const flush = async (): Promise<void> => { for (let i = 0; i < 40; i++) await Promise.resolve(); };
  async function advance(ms: number): Promise<void> {
    const target = now + ms;
    for (;;) {
      const due = [...timers.entries()].filter(([, t]) => t.at <= target)
        .sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (!due) break;
      timers.delete(due[0]);
      now = due[1].at;
      due[1].fn();
      await flush();
    }
    now = target;
    await flush();
  }
  return {
    mem, calls, timers, flush, advance,
    get now(): number { return now; },
    respond(call: FetchCall, status = 200, body = "", headers: Record<string, string> = {}): void {
      call.resolve(fakeResponse(status, body, headers));
    },
    async settle(call: FetchCall, status = 200, body = "", headers: Record<string, string> = {}): Promise<void> {
      call.resolve(fakeResponse(status, body, headers));
      await flush();
    },
    method(call: FetchCall): string { return String(call.init?.method ?? "GET"); },
    posts(): FetchCall[] { return calls.filter(c => c.init?.method === "POST"); },
    gets(): FetchCall[] { return calls.filter(c => (c.init?.method ?? "GET") === "GET"); },
    headersOf(call: FetchCall): Record<string, string> {
      return (call.init?.headers ?? {}) as Record<string, string>;
    },
    bodyOf(call: FetchCall): unknown { return JSON.parse(String(call.init?.body)); },
  };
}
type Fixture = ReturnType<typeof fixture>;

const commitOf = (value: Record<string, unknown>, savedAtMs: number, ttlMs?: number): MemoryCommit => {
  const commit = stampMemoryWrite(ttlMs === undefined ? { schema: 1, value } : { schema: 1, value, ttlMs }, savedAtMs);
  assert.notEqual(commit, null);
  return commit;
};
const snap = (value: Record<string, unknown>, savedAtMs: number) => ({ schema: 1, value, savedAtMs });
async function seedViaGet(f: Fixture, packId: string, snapshot: unknown, expiresAtMs: number): Promise<unknown> {
  const pending = f.mem.bootstrap(packId);
  f.respond(f.calls.at(-1)!, 200, JSON.stringify(snapshot), { [MEMORY_EXPIRES_AT_HEADER]: String(expiresAtMs) });
  return pending;
}

test("bootstrap seeds synchronously with the exact absolute deadline (no TTL restart, no echo POST)", async () => {
  const f = fixture();
  const snapshot = snap({ n: 1 }, T0 - 45000);
  const result = await seedViaGet(f, PACK, snapshot, T0 + 15000);
  assert.deepEqual(result, snapshot);
  assert.deepEqual(f.mem.snapshot(PACK), snapshot);
  assert.equal(f.calls.length, 1);
  assert.equal(f.method(f.calls[0]!), "GET");
  assert.equal(f.calls[0]!.init?.credentials, "same-origin");
  await f.advance(14999);
  assert.deepEqual(f.mem.snapshot(PACK), snapshot);
  await f.advance(1);
  assert.equal(f.mem.snapshot(PACK), undefined, "expires at the original deadline, not bootstrap+TTL");
  assert.equal(f.calls.length, 1);
});

test("bootstrap treats 204 without reading a body, and 404/503/500/network failure as empty (never rejects)", async () => {
  const f204 = fixture();
  let textCalls = 0;
  const p204 = f204.mem.bootstrap(PACK);
  f204.calls[0]!.resolve(fakeResponse(204, "", {}, async () => { textCalls++; return ""; }));
  assert.equal(await p204, undefined);
  assert.equal(textCalls, 0);
  assert.equal(f204.mem.snapshot(PACK), undefined);

  for (const status of [404, 503, 500, 403]) {
    const f = fixture();
    const pending = f.mem.bootstrap(PACK);
    f.respond(f.calls[0]!, status, "nope");
    assert.equal(await pending, undefined, `status ${status}`);
    assert.equal(f.mem.snapshot(PACK), undefined);
    assert.equal(f.calls.length, 1);
  }
  const f = fixture();
  const pending = f.mem.bootstrap(PACK);
  f.calls[0]!.reject(new Error("network down"));
  assert.equal(await pending, undefined);
  assert.equal(f.mem.snapshot(PACK), undefined);
});

test("bootstrap drops malformed bodies, snapshots and expiry metadata", async () => {
  const good = snap({ n: 1 }, T0 - 1000);
  const cases: Array<[string, string, Record<string, string>]> = [
    ["not json", "not-json", { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 60000) }],
    ["schema 2", JSON.stringify({ schema: 2, value: {}, savedAtMs: T0 - 1000 }), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 60000) }],
    ["array root", "[]", { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 60000) }],
    ["dangerous key", '{"schema":1,"value":{"__proto__":{}},"savedAtMs":1699999999000}', { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 60000) }],
    ["oversized", JSON.stringify(snap({ s: "x".repeat(1100) }, T0 - 1000)), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 60000) }],
    ["missing expiry header", JSON.stringify(good), {}],
    ["non-numeric expiry", JSON.stringify(good), { [MEMORY_EXPIRES_AT_HEADER]: "soon" }],
    ["fractional expiry", JSON.stringify(good), { [MEMORY_EXPIRES_AT_HEADER]: `${T0 + 60000}.5` }],
    ["expiry not after saved", JSON.stringify(good), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 - 1000) }],
    ["expiry beyond max TTL", JSON.stringify(good), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 - 1000 + 1800001) }],
    ["future saved", JSON.stringify(snap({ n: 1 }, T0 + 10000)), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 70000) }],
    ["already expired", JSON.stringify(good), { [MEMORY_EXPIRES_AT_HEADER]: String(T0) }],
  ];
  for (const [label, body, headers] of cases) {
    const f = fixture();
    const pending = f.mem.bootstrap(PACK);
    f.respond(f.calls[0]!, 200, body, headers);
    assert.equal(await pending, undefined, label);
    assert.equal(f.mem.snapshot(PACK), undefined, label);
  }
});

test("bootstrap is bounded to 500ms including the body read; late bodies never seed", async () => {
  const f = fixture();
  let settled = false;
  const pending = f.mem.bootstrap(PACK).then(v => { settled = true; return v; });
  await f.advance(499);
  assert.equal(settled, false);
  await f.advance(1);
  assert.equal(await pending, undefined);
  assert.equal(f.calls[0]!.signal?.aborted, true);

  const f2 = fixture();
  let resolveText: (text: string) => void = () => {};
  const bodyPromise = new Promise<string>(resolve => { resolveText = resolve; });
  const snapshot = snap({ n: 9 }, T0 - 1000);
  const pending2 = f2.mem.bootstrap(PACK);
  f2.calls[0]!.resolve(fakeResponse(200, "", { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 59000) }, () => bodyPromise));
  await f2.flush();
  await f2.advance(500);
  assert.equal(await pending2, undefined);
  resolveText(JSON.stringify(snapshot));
  await f2.flush();
  assert.equal(f2.mem.snapshot(PACK), undefined, "a body arriving after the deadline is dropped");
});

test("bootstrap never overwrites local writes/clears, a superseded bootstrap, or a newer seeded record", async () => {
  // Local commit during the GET wins over the daemon snapshot.
  const f = fixture();
  const pending = f.mem.bootstrap(PACK);
  const local = commitOf({ n: 1 }, T0, 60000);
  f.mem.commit(PACK, local);
  assert.deepEqual(f.mem.snapshot(PACK), local!.snapshot, "synchronous host-RAM read while mirror is in flight");
  f.respond(f.gets()[0]!, 200, JSON.stringify(snap({ n: 2 }, T0 - 1000)), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 59000) });
  assert.deepEqual(await pending, local!.snapshot);
  assert.deepEqual(f.mem.snapshot(PACK), local!.snapshot);

  // Local clear during the GET wins too.
  const f2 = fixture();
  const pending2 = f2.mem.bootstrap(PACK);
  f2.mem.commit(PACK, null);
  f2.respond(f2.gets()[0]!, 200, JSON.stringify(snap({ n: 2 }, T0 - 1000)), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 59000) });
  assert.equal(await pending2, undefined);
  assert.equal(f2.mem.snapshot(PACK), undefined);

  // A local write ever (already mirrored) blocks seeding entirely.
  const f3 = fixture();
  const local3 = commitOf({ n: 3 }, T0 - 50000, 60000)!;
  f3.mem.commit(PACK, local3);
  await f3.settle(f3.posts()[0]!, 200);
  assert.deepEqual(await seedViaGet(f3, PACK, snap({ n: 4 }, T0 - 1000), T0 + 59000), local3.snapshot);

  // Latest-started bootstrap wins; the earlier one resolves to the seeded record.
  const f4 = fixture();
  const first = f4.mem.bootstrap(PACK);
  const second = f4.mem.bootstrap(PACK);
  const newer = snap({ n: 5 }, T0 - 10000);
  f4.respond(f4.gets()[1]!, 200, JSON.stringify(newer), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 50000) });
  assert.deepEqual(await second, newer);
  f4.respond(f4.gets()[0]!, 200, JSON.stringify(snap({ n: 6 }, T0 - 20000)), { [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 40000) });
  assert.deepEqual(await first, newer);
  assert.deepEqual(f4.mem.snapshot(PACK), newer);
  // A later bootstrap carrying an older snapshot does not replace the newer record.
  assert.deepEqual(await seedViaGet(f4, PACK, snap({ n: 7 }, T0 - 30000), T0 + 30000), newer);
});

test("first commit mirrors immediately with exact wire body, saved header and floor(ttl) expiry header", async () => {
  const f = fixture();
  const packId = "a/b c";
  f.mem.commit(packId, commitOf({ n: 1 }, T0));
  assert.equal(f.calls.length, 1, "mirror starts synchronously on first commit");
  const call = f.calls[0]!;
  assert.equal(call.url, "/api/companion/packs/a%2Fb%20c/state-machine/memory");
  assert.equal(f.method(call), "POST");
  assert.equal(call.init?.credentials, "same-origin");
  assert.deepEqual(f.bodyOf(call), { schema: 1, value: { n: 1 } }, "omitted ttlMs stays omitted on the wire");
  assert.deepEqual(f.headersOf(call), {
    "Content-Type": "application/json",
    [MEMORY_SAVED_AT_HEADER]: String(T0),
    [MEMORY_EXPIRES_AT_HEADER]: String(T0 + 1800000),
  });
  await f.settle(call, 200);
  await f.advance(60000);
  assert.equal(f.calls.length, 1, "mirrored record sends nothing more");
});

test("fractional TTL: host deadline stays exact while the wire expiry floors; no POST starts at/after wire expiry", async () => {
  const f = fixture();
  const commit = commitOf({ n: 1 }, T0, 1000.9)!;
  assert.equal(commit.expiresAtMs, T0 + 1000.9);
  f.mem.commit(PACK, commit);
  const first = f.posts()[0]!;
  assert.deepEqual(f.bodyOf(first), { schema: 1, value: { n: 1 }, ttlMs: 1000.9 }, "fractional ttlMs preserved in body");
  assert.equal(f.headersOf(first)[MEMORY_EXPIRES_AT_HEADER], String(T0 + 1000), "wire deadline is savedAtMs + floor(ttlMs)");
  await f.settle(first, 500);
  await f.advance(1000.2);
  assert.deepEqual(f.mem.snapshot(PACK), commit.snapshot, "exact fractional host deadline still serves the value");
  // Heartbeat at/after the floored wire expiry but before the exact host deadline: never sent.
  f.mem.commit(PACK, commit);
  await f.flush();
  assert.equal(f.posts().length, 1);
  f.mem.commit(PACK, commit);
  await f.flush();
  assert.equal(f.posts().length, 1, "expiry-marked records are not retried");
  assert.deepEqual(f.mem.snapshot(PACK), commit.snapshot);
  await f.advance(1);
  assert.equal(f.mem.snapshot(PACK), undefined);
  assert.equal(f.posts().length, 1, "post-expiry: no sends ever");
});

test("sub-millisecond fractional TTL never starts a wire POST but serves RAM until its exact deadline", async () => {
  const f = fixture();
  const commit = commitOf({ n: 1 }, T0, 0.5)!;
  f.mem.commit(PACK, commit);
  await f.flush();
  assert.equal(f.calls.length, 0);
  assert.deepEqual(f.mem.snapshot(PACK), commit.snapshot);
  await f.advance(0.5);
  assert.equal(f.mem.snapshot(PACK), undefined);
  assert.equal(f.calls.length, 0);
});

test("tiny TTL rounding to savedAtMs supersedes earlier host state, expires immediately, and starts no POST", async () => {
  for (const ttlMs of [0.00001, Number.MIN_VALUE]) {
    const f = fixture();
    f.mem.commit(PACK, commitOf({ n: 1 }, T0, 60000));
    await f.settle(f.posts()[0]!, 200);
    assert.deepEqual(f.mem.snapshot(PACK)?.value, { n: 1 }, `ttlMs ${ttlMs}: earlier value is live`);
    const tiny = commitOf({ n: 2 }, T0, ttlMs)!;
    assert.equal(tiny.expiresAtMs, T0, `ttlMs ${ttlMs} rounds to the stamp at T0`);
    f.mem.commit(PACK, tiny);
    await f.flush();
    assert.equal(f.mem.snapshot(PACK), undefined,
      `ttlMs ${ttlMs}: accepted tiny-TTL commit supersedes the earlier value instead of leaving it live`);
    assert.equal(f.posts().length, 1, `ttlMs ${ttlMs}: already-expired commit is never mirrored`);
    await f.advance(1000);
    assert.equal(f.mem.snapshot(PACK), undefined);
    assert.equal(f.posts().length, 1, `ttlMs ${ttlMs}: no delayed POST revives it`);
  }
});

test("canonical change detection: identical heartbeats (any key order) cost no HTTP after success; a new TTL sends", async () => {
  const f = fixture();
  f.mem.commit(PACK, commitOf({ a: 1, b: { x: 1, y: 2 } }, T0, 60000));
  await f.settle(f.posts()[0]!, 200);
  const before = f.mem.snapshot(PACK);
  f.mem.commit(PACK, commitOf({ b: { y: 2, x: 1 }, a: 1 }, T0 + 100, 60000));
  await f.advance(5000);
  assert.equal(f.posts().length, 1);
  assert.equal(f.mem.snapshot(PACK)?.savedAtMs, T0, "first record's stamps are kept");
  assert.deepEqual(f.mem.snapshot(PACK), before);
  // Same value, different TTL: canonical form differs, so a new mirror owes.
  f.mem.commit(PACK, commitOf({ a: 1, b: { x: 1, y: 2 } }, T0 + 5000, 30000));
  assert.equal(f.posts().length, 2);
  assert.equal(f.headersOf(f.posts()[1]!)[MEMORY_SAVED_AT_HEADER], String(T0 + 5000));
  assert.equal(f.headersOf(f.posts()[1]!)[MEMORY_EXPIRES_AT_HEADER], String(T0 + 35000));
  await f.settle(f.posts()[1]!, 200);
});

test("identical heartbeat after a failed mirror retries with the original stamps at the 750ms boundary", async () => {
  const f = fixture();
  f.mem.commit(PACK, commitOf({ n: 1 }, T0, 5000));
  const first = f.posts()[0]!;
  await f.settle(first, 500);
  await f.advance(100);
  f.mem.commit(PACK, commitOf({ n: 1 }, T0 + 100, 5000));
  await f.flush();
  assert.equal(f.posts().length, 1, "retry waits for the minimum interval from the first start");
  await f.advance(649);
  assert.equal(f.posts().length, 1);
  await f.advance(1);
  assert.equal(f.posts().length, 2);
  const retry = f.posts()[1]!;
  assert.deepEqual(f.headersOf(retry), f.headersOf(first), "original saved/expiry headers, never restamped");
  assert.deepEqual(f.bodyOf(retry), f.bodyOf(first));
  await f.settle(retry, 200);
  await f.advance(4000);
  assert.equal(f.posts().length, 2);
});

test("ABC coalescing: an in-flight A does not swallow B/C; only the latest trails at +750ms", async () => {
  const f = fixture();
  f.mem.commit(PACK, commitOf({ v: "A" }, T0, 60000));
  await f.advance(100);
  f.mem.commit(PACK, commitOf({ v: "B" }, T0 + 100, 60000));
  const cCommit = commitOf({ v: "C" }, T0 + 100, 60000)!;
  f.mem.commit(PACK, cCommit);
  assert.equal(f.posts().length, 1, "serialized per pack: no parallel POST while A is in flight");
  await f.settle(f.posts()[0]!, 200);
  await f.advance(649);
  assert.equal(f.posts().length, 1);
  await f.advance(1);
  assert.equal(f.posts().length, 2);
  assert.deepEqual(f.bodyOf(f.posts()[1]!), { schema: 1, value: { v: "C" }, ttlMs: 60000 }, "B was coalesced away, C kept its own stamps");
  assert.equal(f.headersOf(f.posts()[1]!)[MEMORY_SAVED_AT_HEADER], String(T0 + 100));
  assert.deepEqual(f.mem.snapshot(PACK), cCommit.snapshot);
  await f.settle(f.posts()[1]!, 200);
  await f.advance(5000);
  assert.equal(f.posts().length, 2);
});

test("a failed in-flight POST still trails the newer desired value with its own stamps", async () => {
  const f = fixture();
  f.mem.commit(PACK, commitOf({ v: "A" }, T0, 60000));
  f.mem.commit(PACK, commitOf({ v: "B" }, T0, 60000));
  await f.settle(f.posts()[0]!, 500);
  await f.advance(750);
  assert.equal(f.posts().length, 2);
  assert.deepEqual(f.bodyOf(f.posts()[1]!), { schema: 1, value: { v: "B" }, ttlMs: 60000 });
});

test("clear is synchronous, DELETEs coalesced on the same interval, is idempotent, and re-commit works after it", async () => {
  const f = fixture();
  f.mem.commit(PACK, commitOf({ n: 1 }, T0, 60000));
  await f.settle(f.posts()[0]!, 200);
  f.mem.commit(PACK, null);
  assert.equal(f.mem.snapshot(PACK), undefined, "clear applies to RAM synchronously");
  assert.equal(f.calls.length, 1, "DELETE respects the 750ms minimum interval");
  await f.advance(750);
  assert.equal(f.calls.length, 2);
  assert.equal(f.method(f.calls[1]!), "DELETE");
  assert.equal(f.calls[1]!.init?.credentials, "same-origin");
  await f.settle(f.calls[1]!, 200);
  f.mem.commit(PACK, null);
  await f.advance(5000);
  assert.equal(f.calls.length, 2, "repeated clear after a successful DELETE sends nothing");
  f.mem.commit(PACK, commitOf({ n: 2 }, T0 + 5750, 60000));
  await f.flush();
  assert.equal(f.posts().length, 2, "a later set mirrors again");
  await f.settle(f.posts()[1]!, 200);
});

test("clear during an in-flight POST trails a DELETE; clearing an empty slot still DELETEs once", async () => {
  const f = fixture();
  f.mem.commit(PACK, commitOf({ n: 1 }, T0, 60000));
  f.mem.commit(PACK, null);
  assert.equal(f.calls.length, 1);
  await f.settle(f.posts()[0]!, 200);
  await f.advance(750);
  assert.equal(f.method(f.calls[1]!), "DELETE");
  await f.settle(f.calls[1]!, 200);

  const f2 = fixture();
  f2.mem.commit(PACK, null);
  assert.equal(f2.calls.length, 1);
  assert.equal(f2.method(f2.calls[0]!), "DELETE");
  await f2.settle(f2.calls[0]!, 200);
  f2.mem.commit(PACK, null);
  await f2.advance(5000);
  assert.equal(f2.calls.length, 1);
});

test("mirror failures and timeouts are swallowed, RAM stays authoritative, and heartbeat retries after an aborted POST", async () => {
  const f = fixture();
  const commit = commitOf({ n: 1 }, T0, 60000)!;
  f.mem.commit(PACK, commit);
  const first = f.posts()[0]!;
  await f.advance(4999);
  assert.equal(first.signal?.aborted, false);
  f.mem.commit(PACK, commitOf({ n: 1 }, T0 + 4999, 60000));
  await f.advance(1);
  assert.equal(first.signal?.aborted, true, "5000ms mirror bound aborts the signal");
  assert.equal(f.posts().length, 2, "armed heartbeat retries immediately once the interval has elapsed");
  assert.deepEqual(f.headersOf(f.posts()[1]!), f.headersOf(first));
  await f.settle(f.posts()[1]!, 500);
  assert.deepEqual(f.mem.snapshot(PACK), commit.snapshot, "failed mirrors never drop the RAM record");

  const f2 = fixture();
  f2.mem.commit(PACK, commit);
  f2.calls[0]!.reject(new Error("socket gone"));
  await f2.flush();
  assert.deepEqual(f2.mem.snapshot(PACK), commit.snapshot, "network rejection is swallowed");
});

test("hidden suspends trailing timers and coalesces writes; visible resumes only the latest with original stamps", async () => {
  const f = fixture();
  f.mem.commit(PACK, commitOf({ v: "A" }, T0, 60000));
  await f.settle(f.posts()[0]!, 200);
  f.mem.commit(PACK, commitOf({ v: "B" }, T0, 60000));
  assert.equal(f.timers.size, 1, "trailing B timer armed");
  f.mem.setHidden(true);
  assert.equal(f.timers.size, 0, "hidden clears mirror timers");
  const cCommit = commitOf({ v: "C" }, T0 + 500, 60000)!;
  await f.advance(500);
  f.mem.commit(PACK, cCommit);
  assert.equal(f.posts().length, 1);
  assert.deepEqual(f.mem.snapshot(PACK), cCommit.snapshot, "RAM keeps serving while hidden");
  await f.advance(10000);
  assert.equal(f.posts().length, 1);
  f.mem.setHidden(false);
  assert.equal(f.posts().length, 2, "visible resumes the pending mirror immediately (interval elapsed)");
  assert.deepEqual(f.bodyOf(f.posts()[1]!), { schema: 1, value: { v: "C" }, ttlMs: 60000 });
  assert.equal(f.headersOf(f.posts()[1]!)[MEMORY_SAVED_AT_HEADER], String(T0 + 500));
  await f.settle(f.posts()[1]!, 200);
});

test("a write committed while hidden and expired before visible is dropped, never revived", async () => {
  const f = fixture();
  f.mem.setHidden(true);
  f.mem.commit(PACK, commitOf({ n: 1 }, T0, 1000));
  await f.advance(1000);
  f.mem.setHidden(false);
  await f.flush();
  assert.equal(f.calls.length, 0);
  assert.equal(f.mem.snapshot(PACK), undefined);
  await f.advance(5000);
  assert.equal(f.calls.length, 0);
});

test("packs are isolated slots with independent mirror intervals and clears", async () => {
  const f = fixture();
  f.mem.commit("p1", commitOf({ v: 1 }, T0, 60000));
  f.mem.commit("p2", commitOf({ v: 2 }, T0, 60000));
  assert.equal(f.posts().length, 2, "per-pack serialization does not block other packs");
  assert.match(f.posts()[0]!.url, /\/p1\//);
  assert.match(f.posts()[1]!.url, /\/p2\//);
  await f.settle(f.posts()[0]!, 200);
  await f.settle(f.posts()[1]!, 200);
  f.mem.commit("p1", null);
  await f.advance(750);
  const deletes = f.calls.filter(c => f.method(c) === "DELETE");
  assert.equal(deletes.length, 1);
  assert.match(deletes[0]!.url, /\/p1\//);
  assert.equal(f.mem.snapshot("p1"), undefined);
  assert.deepEqual(f.mem.snapshot("p2"), snap({ v: 2 }, T0));
  await f.settle(deletes[0]!, 200);
});

test("the slot map is bounded at 64 packs, evicting the oldest idle slot", async () => {
  const f = fixture();
  f.mem.setHidden(true);
  for (let i = 0; i < 65; i++) f.mem.commit("pack-" + i, commitOf({ i }, T0, 60000));
  assert.equal(f.calls.length, 0);
  assert.equal(f.mem.snapshot("pack-0"), undefined, "oldest idle slot evicted");
  assert.deepEqual(f.mem.snapshot("pack-1"), snap({ i: 1 }, T0));
  assert.deepEqual(f.mem.snapshot("pack-64"), snap({ i: 64 }, T0));
});

test("reload: a fresh page instance restores the captured absolute deadline; an identical heartbeat does not re-POST", async () => {
  const first = fixture();
  const commit = commitOf({ n: 5 }, T0, 60000)!;
  first.mem.commit(PACK, commit);
  const sent = first.posts()[0]!;
  const sentHeaders = first.headersOf(sent);

  const reloaded = fixture(T0 + 45000);
  const pending = reloaded.mem.bootstrap(PACK);
  reloaded.respond(reloaded.gets()[0]!, 200, JSON.stringify(commit.snapshot),
    { [MEMORY_EXPIRES_AT_HEADER]: sentHeaders[MEMORY_EXPIRES_AT_HEADER]! });
  assert.deepEqual(await pending, commit.snapshot);
  assert.equal(reloaded.calls.length, 1, "bootstrap seed is already mirrored: no echo POST");
  reloaded.mem.commit(PACK, commitOf({ n: 5 }, T0 + 45000, 60000));
  await reloaded.flush();
  assert.equal(reloaded.calls.length, 1, "heartbeat identical to the seeded canonical form sends nothing");
  assert.equal(reloaded.mem.snapshot(PACK)?.savedAtMs, T0, "seeded stamps survive the heartbeat");
  await reloaded.advance(14999);
  assert.deepEqual(reloaded.mem.snapshot(PACK), commit.snapshot);
  await reloaded.advance(1);
  assert.equal(reloaded.mem.snapshot(PACK), undefined, "deadline is the original T0+60000, never extended by reload");
});

test("empty pack ids are no-ops and unknown packs read empty", async () => {
  const f = fixture();
  assert.equal(f.mem.snapshot("nope"), undefined);
  assert.equal(await f.mem.bootstrap(""), undefined);
  f.mem.commit("", commitOf({ n: 1 }, T0, 60000));
  f.mem.commit("", null);
  assert.equal(f.calls.length, 0);
});
