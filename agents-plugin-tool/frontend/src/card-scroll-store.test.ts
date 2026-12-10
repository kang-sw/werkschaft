import test from "node:test";
import assert from "node:assert/strict";
import { createCardScrollStore, installCardScrollStore, DB_NAME, DB_VERSION, STORE_NAME, TS_INDEX, LEGACY_SESSION_KEY, LEGACY_BYTE_CAP } from "./card-scroll-store.ts";
import type { StoredRecord, LegacyDoc } from "./card-scroll-store.ts";

const value = (y = 1): string => JSON.stringify({ x: 0, y });
const row = (key: string, ts: number): StoredRecord => ({ key, ts, v: { x: 0, y: ts } });
function storage(initial?: string) {
  const data = new Map<string, string>(initial ? [[LEGACY_SESSION_KEY, initial]] : []);
  const writes: string[] = [], removed: string[] = [];
  return {
    data, writes, removed,
    getItem: (key: string) => data.get(key) ?? null,
    setItem(key: string, text: string) { writes.push(text); data.set(key, text); },
    removeItem(key: string) { removed.push(key); data.delete(key); },
    clear() { data.clear(); },
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    get length() { return data.size; },
  };
}
const legacy = (): string => JSON.stringify({
  v: 1, global: { ts: 1, cards: { "c:g": { x: 0, y: 1 }, invalid: null } },
  sessions: { "session:/한": { ts: 2, cards: { "f:file": { x: 0, y: 2 } } }, bad: { cards: [] } },
});

interface Request<T> { result?: T; onsuccess?: () => void; onerror?: () => void; }
interface OpenRequest extends Request<typeof fakeDB> { onblocked?: () => void; onupgradeneeded?: () => void; }
// This shape is only used for the open request's structural annotation.
const fakeDB = { close() {}, onversionchange: null as (() => void) | null };

function indexedDBMock(initial: StoredRecord[] = [], options: { heldOpen?: boolean; heldHydration?: boolean; failure?: "error" | "blocked" | "throw"; noCommit?: boolean } = {}) {
  const records = new Map(initial.map((r) => [r.key, structuredClone(r)]));
  const puts: StoredRecord[] = [], deletes: string[] = [], pruneCounts: number[] = [];
  const transactions: string[] = [];
  let opens = 0, commits = 0, closes = 0, active = 0, exists = initial.length > 0;
  let nextWriteFailure: "abort" | "error" | undefined;
  let releaseHydration = (): void => {};
  let releaseOpen = (): void => {};
  const idleWaiters: (() => void)[] = [];
  const leave = (): void => {
    active--;
    if (!active) for (const resolve of idleWaiters.splice(0)) resolve();
  };
  const db = {
    onversionchange: null as (() => void) | null,
    objectStoreNames: { contains: (name: string) => { assert.equal(name, STORE_NAME); return exists; } },
    createObjectStore(name: string, opts: { keyPath: string }) {
      assert.equal(name, STORE_NAME); assert.equal(opts.keyPath, "key"); exists = true;
      return { createIndex(name: string, key: string) { assert.equal(name, TS_INDEX); assert.equal(key, "ts"); } };
    },
    close() { closes++; },
    transaction(name: string, mode: string) {
      assert.equal(name, STORE_NAME);
      transactions.push(mode); active++;
      const failure = mode === "readwrite" ? nextWriteFailure : undefined;
      if (mode === "readwrite") nextWriteFailure = undefined;
      const ops: (() => void)[] = [];
      let pending = 0, version = 0, ended = false;
      const tx = {
        oncomplete: null as (() => void) | null,
        onabort: null as (() => void) | null,
        onerror: null as (() => void) | null,
        commit: options.noCommit ? undefined : () => { commits++; settle(); },
        abort: () => end("abort"),
        objectStore: (name: string) => { assert.equal(name, STORE_NAME); return store; },
      };
      function end(outcome?: "abort" | "error"): void {
        if (ended) return;
        ended = true;
        if (!outcome) { for (const op of ops) op(); tx.oncomplete?.(); }
        else if (outcome === "abort") tx.onabort?.();
        else tx.onerror?.();
        leave();
      }
      function settle(): void {
        const at = ++version;
        queueMicrotask(() => { if (!pending && at === version) end(failure); });
      }
      function request<T>(read: () => T, held = false): Request<T> {
        const req: Request<T> = {};
        pending++; version++;
        const run = (): void => {
          if (ended) return;
          req.result = read();
          req.onsuccess?.();
          pending--; settle();
        };
        if (held) releaseHydration = () => queueMicrotask(run);
        else queueMicrotask(run);
        return req;
      }
      const sorted = (): StoredRecord[] => Array.from(records.values()).sort((a, b) => a.ts - b.ts);
      const store = {
        index(name: string) {
          assert.equal(name, TS_INDEX);
          return {
            getAll: () => request(() => structuredClone(sorted()), options.heldHydration),
            getAllKeys: (query: null, count: number) => {
              assert.equal(query, null); pruneCounts.push(count);
              return request(() => sorted().slice(0, count).map((r) => r.key));
            },
          };
        },
        get: (key: string) => request(() => structuredClone(records.get(key))),
        put(record: StoredRecord) {
          puts.push(structuredClone(record));
          ops.push(() => records.set(record.key, structuredClone(record)));
          return request(() => record.key);
        },
        delete(key: string) { deletes.push(key); ops.push(() => { records.delete(key); }); return request(() => undefined); },
      };
      settle();
      return tx;
    },
  };
  const factory = {
    open(name: string, version: number) {
      assert.equal(name, DB_NAME); assert.equal(version, DB_VERSION); opens++;
      if (options.failure === "throw") throw new Error("unavailable");
      const req: OpenRequest = {};
      active++;
      const run = (): void => {
        if (options.failure === "error") req.onerror?.();
        else if (options.failure === "blocked") req.onblocked?.();
        else { req.result = db; if (!exists) req.onupgradeneeded?.(); req.onsuccess?.(); }
        leave();
      };
      releaseOpen = () => queueMicrotask(run);
      if (!options.heldOpen) releaseOpen();
      return req;
    },
  } as unknown as IDBFactory;
  return {
    factory, records, puts, deletes, pruneCounts, transactions, db,
    get opens() { return opens; }, get commits() { return commits; }, get closes() { return closes; },
    releaseOpen: () => releaseOpen(), releaseHydration: () => releaseHydration(),
    failNextWrite: (outcome: "abort" | "error") => { nextWriteFailure = outcome; },
    idle: () => active ? new Promise<void>((resolve) => idleWaiters.push(resolve)) : Promise.resolve(),
  };
}

test("strict 10,000 RAM ceiling, oldest eviction and get/set MRU promotion", async () => {
  const s = createCardScrollStore({});
  assert.equal(s.mode(), "memory"); assert.equal(s.hydrated(), true);
  assert.equal(s.scope(), "g:"); assert.equal(s.scope(""), "g:");
  assert.equal(s.scope("a:b/한"), "s:a%3Ab%2F%ED%95%9C:");
  for (let i = 0; i < 10000; i++) s.set("g:" + i, value(i));
  assert.equal(s.size(), 10000);
  s.get("g:0"); s.set("g:1", value(1)); s.set("g:new", value());
  assert.equal(s.has("g:2"), false);
  assert.deepEqual(s.keys("g:").slice(-3), ["g:0", "g:1", "g:new"]);
  assert.equal(s.size(), 10000);
  assert.equal(await s.getAsync("absent"), undefined);
  await s.flush();
});

test("delta flush: exact changed puts/deletes, unchanged set is clean, touched timestamp rewrite", async () => {
  const m = indexedDBMock(), s = createCardScrollStore({ indexedDB: m.factory, now: () => 5 });
  await s.ready();
  s.set("a", value()); s.set("b", value(2));
  await s.flush();
  assert.deepEqual(m.puts.map((r) => r.key), ["a", "b"]);
  const txCount = m.transactions.length;
  s.set("a", value()); await s.flush();
  assert.equal(m.transactions.length, txCount);
  s.get("a"); s.delete("b"); s.set("c", value(3)); s.set("bad", "invalid JSON");
  await s.flush();
  assert.deepEqual(m.puts.map((r) => r.key), ["a", "b", "c", "a"]);
  assert.deepEqual(m.deletes, ["b"]);
  assert.deepEqual(m.puts.map((r) => r.ts), [5, 6, 7, 8]);
  s.delete("c"); s.set("c", value(4)); await s.flush();
  assert.equal(m.records.get("c")?.v.y, 4);
  assert.deepEqual(m.deletes, ["b"]);
});

test("flush waits for open and hydration; local set/delete beat stored state", async () => {
  const m = indexedDBMock([row("a", 1), row("b", 2), row("c", 3)], { heldOpen: true, heldHydration: true });
  const s = createCardScrollStore({ indexedDB: m.factory });
  s.set("a", value(9)); s.delete("b");
  const flushed = s.flush();
  assert.equal(s.mode(), "pending"); assert.equal(m.puts.length, 0);
  m.releaseOpen();
  await Promise.resolve();
  assert.equal(s.hydrated(), false);
  s.set("d", value(4)); m.releaseHydration();
  await flushed;
  assert.deepEqual(s.keys(""), ["c", "a", "d"]);
  assert.equal(s.get("a"), value(9)); assert.equal(s.has("b"), false);
  assert.equal(m.records.get("a")?.v.y, 9); assert.equal(m.records.has("b"), false);
});

test("hydration caps oldest records and preserves local eviction over stored state", async () => {
  const m = indexedDBMock([row("a", 1), row("b", 2), row("c", 3)], { heldOpen: true });
  const s = createCardScrollStore({ indexedDB: m.factory }, { maxEntries: 2 });
  s.set("a", value(8)); s.set("d", value(4)); s.set("e", value(5));
  m.releaseOpen(); await s.ready();
  assert.deepEqual(s.keys(""), ["d", "e"]);
  await s.flush(true);
  assert.equal(m.records.get("a")?.v.y, 8, "evicted dirty values still persist");
});

test("hysteresis uses a separate bounded index prune; final flush commits and skips pruning", async () => {
  const m = indexedDBMock(), s = createCardScrollStore({ indexedDB: m.factory, now: () => 1 }, { maxEntries: 2, slack: 1 });
  await s.ready();
  for (const key of ["a", "b", "c"]) s.set(key, value());
  await s.flush();
  assert.equal(m.records.size, 3); assert.deepEqual(m.pruneCounts, []);
  s.get("b"); s.set("d", value()); await s.flush();
  assert.equal(m.records.size, 2); assert.deepEqual(m.pruneCounts, [2]);
  assert.deepEqual(Array.from(m.records.keys()).sort(), ["b", "d"]);
  assert.deepEqual(m.transactions, ["readonly", "readwrite", "readwrite", "readwrite"]);
  s.set("e", value()); s.set("f", value()); await s.flush(true);
  assert.equal(m.records.size, 4); assert.deepEqual(m.pruneCounts, [2]); assert.equal(m.commits, 4);
});

for (const failure of ["missing", "error", "blocked", "throw"] as const) {
  test("session fallback " + failure + " hydrates valid legacy state and writes one bounded MRU document", async () => {
    const st = storage(legacy());
    const m = indexedDBMock([], failure === "missing" ? {} : { failure });
    const s = createCardScrollStore({ sessionStorage: st, indexedDB: failure === "missing" ? undefined : m.factory });
    await s.ready(); assert.equal(s.mode(), "session");
    assert.equal(s.get("g:c:g"), value(1));
    assert.equal(s.get(s.scope("session:/한") + "f:file"), value(2));
    for (let i = 0; i < 1000; i++) s.set("g:c:" + i, JSON.stringify({ x: 0, y: i, k: "한".repeat(300) }));
    s.set(s.scope("special:/한") + "__proto__", value(99));
    await s.flush();
    assert.equal(st.writes.length, 1);
    assert.ok(new TextEncoder().encode(st.writes[0]!).length <= LEGACY_BYTE_CAP);
    const doc = JSON.parse(st.writes[0]!) as LegacyDoc;
    assert.equal(doc.sessions["special:/한"]?.cards["__proto__"]?.y, 99);
    assert.equal(doc.global.cards["c:999"]?.y, 999);
    assert.equal(doc.global.cards["c:0"], undefined);
  });
}

test("no-storage memory mode and denied storage calls never reject", async () => {
  const s = createCardScrollStore({ indexedDB: indexedDBMock([], { failure: "error" }).factory });
  await s.ready(); assert.equal(s.mode(), "memory"); await s.flush();
  const st = storage(); st.setItem = () => { throw new Error("quota"); };
  st.getItem = () => { throw new Error("privacy"); };
  const fallback = createCardScrollStore({ sessionStorage: st });
  fallback.set("g:a", value()); await fallback.flush();
  assert.equal(fallback.size(), 1);
});

test("empty IDB seeds legacy once and removes legacy only after seed transaction completes", async () => {
  const st = storage(legacy()), m = indexedDBMock();
  const s = createCardScrollStore({ indexedDB: m.factory, sessionStorage: st });
  await s.ready();
  assert.equal(st.removed.length, 0);
  await m.idle();
  assert.deepEqual(st.removed, [LEGACY_SESSION_KEY]); assert.equal(m.records.size, 2);
  assert.equal(s.get("g:c:g"), value());
  st.data.set(LEGACY_SESSION_KEY, legacy());
  const next = indexedDBMock(Array.from(m.records.values()));
  const restored = createCardScrollStore({ indexedDB: next.factory, sessionStorage: st });
  await restored.ready(); await next.idle();
  assert.equal(next.puts.length, 0); assert.equal(st.removed.length, 1);
});

test("getAsync single-key hit/miss/tombstone and concurrent local edits", async () => {
  const m = indexedDBMock([row("a", 1), row("b", 2), row("c", 3)]);
  const s = createCardScrollStore({ indexedDB: m.factory }, { maxEntries: 1 });
  await s.ready();
  assert.equal(s.has("a"), false);
  assert.equal(await s.getAsync("a"), value(1));
  assert.equal(s.size(), 1); assert.equal(await s.getAsync("missing"), undefined);
  s.delete("b");
  const before = m.transactions.length;
  assert.equal(await s.getAsync("b"), undefined); assert.equal(m.transactions.length, before);
  const pending = s.getAsync("c"); s.delete("c");
  await s.flush(true);
  assert.equal(await pending, undefined); assert.equal(s.has("c"), false);
  const changed = s.getAsync("b"); s.set("b", value(9));
  assert.equal(await changed, value(9), "local set wins over an in-flight persisted miss");
});

test("aborted/error transactions resolve without replay; absent commit auto-completes", async () => {
  const m = indexedDBMock([], { noCommit: true });
  const s = createCardScrollStore({ indexedDB: m.factory }); await s.ready();
  for (const failure of ["abort", "error"] as const) {
    m.failNextWrite(failure); s.set("a", value(failure === "abort" ? 1 : 2)); await s.flush();
    assert.equal(m.records.size, 0);
    const txs = m.transactions.length; await s.flush(); assert.equal(m.transactions.length, txs);
  }
  s.set("b", value()); await s.flush(); assert.equal(m.records.size, 1); assert.equal(m.commits, 0);
});

test("versionchange closes and preserves RAM; owner lifecycle flushes only hidden visibility", async () => {
  const m = indexedDBMock(), handlers = new Map<string, () => void>();
  let visibility = "visible";
  const s = createCardScrollStore({ indexedDB: m.factory, lifecycle: {
    addEventListener: (type, fn) => { handlers.set(type, fn); }, visibilityState: () => visibility,
  } }, { maxEntries: 1, slack: 0 });
  await s.ready(); s.set("g:a", value());
  handlers.get("visibilitychange")!(); assert.equal(m.puts.length, 0);
  visibility = "hidden"; handlers.get("visibilitychange")!();
  assert.equal(m.puts.length, 1); assert.equal(m.commits, 1); await m.idle();
  s.set("g:b", value()); handlers.get("pagehide")!(); await m.idle();
  assert.equal(m.records.size, 2); assert.deepEqual(m.pruneCounts, []);
  m.db.onversionchange!(); assert.equal(m.closes, 1); assert.equal(s.mode(), "memory");
  assert.equal(s.get("g:b"), value()); await s.flush();
});

test("install is idempotent and same-origin top adoption opens no new DB or lifecycle", async () => {
  const m = indexedDBMock(), events: string[] = [];
  const win = { indexedDB: m.factory, document: { visibilityState: "visible", addEventListener: (t: string) => events.push("document:" + t) },
    addEventListener: (t: string) => events.push("window:" + t) } as unknown as Window;
  Object.defineProperty(win, "top", { value: win });
  Object.defineProperty(win, "sessionStorage", { get() { throw new Error("denied"); } });
  const s = installCardScrollStore(win);
  assert.equal(installCardScrollStore(win), s); assert.equal(m.opens, 1);
  assert.deepEqual(events, ["window:pagehide", "document:visibilitychange"]);
  const frame = { top: win } as Window;
  assert.equal(installCardScrollStore(frame), s); assert.equal(frame.WsCardScrollStore, s);
  assert.equal(m.opens, 1); await s.ready();
});

test("cross-origin top safely creates a local owner", async () => {
  const win = { addEventListener() {}, document: { addEventListener() {} } } as unknown as Window;
  Object.defineProperty(win, "top", { get() { throw new Error("cross origin"); } });
  const s = installCardScrollStore(win); await s.ready(); assert.equal(s.mode(), "memory");
});
