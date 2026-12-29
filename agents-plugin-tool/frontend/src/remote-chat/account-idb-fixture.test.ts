import assert from "node:assert/strict";

// Deterministic IDB subset: request events, ordered cursors and atomic transactions.
// Connections share a serial queue per database; factories and names are isolated.
// Clone at request boundaries. Write journals avoid cloning all ciphertext on
// every metadata access, including the 1,000-entry retention cases.
type Key = string | number | Key[];
type Path = string | string[];
type Row = { key: Key; value: unknown };
type Table = { keyPath?: Path; indexes: Map<string, Path>; rows: Map<string, Row> };
type Database = { tables: Map<string, Table>; queue: Array<() => void>; active: boolean; version: number };
type Request = {
  result?: unknown; error?: Error; readyState: "pending" | "done";
  onsuccess?: (event: Event) => void; onerror?: (event: Event) => void;
};
type Hook = { method: string; table: string; callback: () => void };
const encoded = (key: Key): string => JSON.stringify(key);
const compare = (a: Key, b: Key): number => {
  const rank = (v: Key): number => typeof v === "number" ? 0 : typeof v === "string" ? 1 : 2;
  if (rank(a) !== rank(b)) return rank(a) - rank(b);
  if (Array.isArray(a) && Array.isArray(b)) {
    for (let i = 0; i < Math.min(a.length, b.length); i++) {
      const order = compare(a[i]!, b[i]!); if (order) return order;
    }
    return a.length - b.length;
  }
  return a < b ? -1 : a > b ? 1 : 0;
};
const validKey = (v: unknown): v is Key => typeof v === "string" ||
  (typeof v === "number" && !Number.isNaN(v)) || (Array.isArray(v) && v.every(validKey));
const keyAt = (value: unknown, path: Path): unknown => {
  const field = (p: string): unknown => p.split(".").reduce<unknown>((v, name) =>
    typeof v === "object" && v !== null ? (v as Record<string, unknown>)[name] : undefined, value);
  return typeof path === "string" ? field(path) : path.map(field);
};
const matches = (key: Key, query?: unknown): boolean => query === undefined || query === null ||
  (typeof query === "object" && !Array.isArray(query) && "includes" in query ? (query as IDBKeyRange).includes(key as IDBValidKey) :
    compare(key, query as Key) === 0);
const range = (lower?: Key, upper?: Key, lowerOpen = false, upperOpen = false): IDBKeyRange => ({
  lower, upper, lowerOpen, upperOpen,
  includes: (key: Key) => (lower === undefined || compare(key, lower) >= (lowerOpen ? 1 : 0)) &&
    (upper === undefined || compare(key, upper) <= (upperOpen ? -1 : 0)),
}) as unknown as IDBKeyRange;

export function indexedDBFixture() {
  const databases = new Map<string, Database>();
  const connections: IDBDatabase[] = [];
  let nextGet: (() => void) | undefined;
  let hook: Hook | undefined;
  let fault: { method: string; table: string; error: Error } | undefined;
  let openFault: "blocked" | Error | undefined;
  let nextOpen: (() => void) | undefined;
  const startNext = (db: Database): void => {
    if (db.active || !db.queue.length) return;
    db.active = true; queueMicrotask(db.queue.shift()!);
  };
  const transaction = (db: Database, names: string | string[], mode = "readonly"): IDBTransaction => {
    const scope = typeof names === "string" ? [names] : names;
    for (const name of scope) assert.ok(db.tables.has(name), "object store must exist");
    const journals = new Map<string, { cleared: boolean; writes: Map<string, Row | null> }>();
    for (const name of scope) journals.set(name, { cleared: false, writes: new Map() });
    const pending: Array<() => void> = [];
    let ended = false, aborted = false, released = false;
    const tx = {
      error: null as Error | null,
      oncomplete: null as ((event: Event) => void) | null,
      onabort: null as ((event: Event) => void) | null,
      onerror: null as ((event: Event) => void) | null,
      abort() {
        if (ended) throw new DOMException("Transaction is finished", "InvalidStateError");
        aborted = true;
        tx.error ??= new DOMException("Transaction aborted", "AbortError");
      },
      objectStore(name: string) {
        assert.ok(scope.includes(name), "object store must belong to transaction scope");
        const table = db.tables.get(name)!, journal = journals.get(name)!;
        const get = (key: Key): Row | undefined => {
          const id = encoded(key);
          return journal.writes.has(id) ? journal.writes.get(id) ?? undefined : journal.cleared ? undefined : table.rows.get(id);
        };
        const rows = (): Row[] => {
          const result = journal.cleared ? new Map<string, Row>() : new Map(table.rows);
          for (const [id, row] of journal.writes) { if (row) result.set(id, row); else result.delete(id); }
          return [...result.values()];
        };
        const writable = (): void => {
          if (mode !== "readwrite") throw new DOMException("Readonly transaction", "ReadOnlyError");
        };
        const enqueue = (method: string, operation: () => unknown, request?: Request, clone = true): Request => {
          if (ended || aborted) throw new DOMException("Transaction is inactive", "TransactionInactiveError");
          const req = request ?? { readyState: "pending" };
          req.readyState = "pending";
          pending.push(() => {
            try {
              if (fault?.method === method && fault.table === name) {
                const error = fault.error; fault = undefined; throw error;
              }
              const value = operation();
              req.result = clone ? structuredClone(value) : value;
              req.readyState = "done";
              if (method === "get") { const callback = nextGet; nextGet = undefined; callback?.(); }
              if (hook?.method === method && hook.table === name) {
                const callback = hook.callback; hook = undefined; callback();
              }
              if (!aborted) req.onsuccess?.(new Event("success"));
            } catch (error) {
              req.error = error as Error; req.readyState = "done";
              const event = new Event("error", { cancelable: true });
              req.onerror?.(event);
              if (!event.defaultPrevented) {
                tx.error = error as Error; aborted = true;
                tx.onerror?.(event);
              }
            }
          });
          return req;
        };
        const entries = (query?: unknown, path?: Path): Array<{ key: Key; row: Row }> => rows()
          .map(row => ({ key: path === undefined ? row.key : keyAt(row.value, path), row }))
          .filter((e): e is { key: Key; row: Row } => validKey(e.key) && matches(e.key, query))
          .sort((a, b) => compare(a.key, b.key) || compare(a.row.key, b.row.key));
        const cursor = (query?: unknown, direction: IDBCursorDirection = "next", path?: Path): Request => {
          const req: Request = { readyState: "pending" };
          let last: { key: Key; primary: Key } | undefined;
          const advance = (target?: Key): void => {
            enqueue("openCursor", () => {
              const list = entries(query, path);
              const reverse = direction.startsWith("prev");
              if (reverse) list.reverse();
              const entry = list.find(e => {
                const order = last ? compare(e.key, last.key) || compare(e.row.key, last.primary) : 1;
                return (!last || (reverse ? order < 0 : order > 0)) &&
                  (target === undefined || (reverse ? compare(e.key, target) <= 0 : compare(e.key, target) >= 0));
              });
              if (!entry) return null;
              last = { key: entry.key, primary: entry.row.key };
              let continued = false;
              return {
                key: structuredClone(entry.key), primaryKey: structuredClone(entry.row.key), value: structuredClone(entry.row.value),
                continue(key?: Key) {
                  if (continued) throw new DOMException("Cursor already advancing", "InvalidStateError");
                  continued = true; advance(key);
                },
                delete() { writable(); return enqueue("delete", () => { journal.writes.set(encoded(entry.row.key), null); }); },
                update(value: unknown) {
                  writable(); const copy = structuredClone(value);
                  return enqueue("put", () => { journal.writes.set(encoded(entry.row.key), { key: entry.row.key, value: copy }); return entry.row.key; });
                },
              };
            }, req, false);
          };
          advance(); return req;
        };
        return {
          keyPath: table.keyPath ?? null,
          get: (key: Key) => enqueue("get", () => get(key)?.value),
          getKey: (key: Key) => enqueue("getKey", () => get(key)?.key),
          getAll: (query?: unknown) => enqueue("getAll", () => entries(query).map(e => e.row.value)),
          getAllKeys: (query?: unknown) => enqueue("getAllKeys", () => entries(query).map(e => e.row.key)),
          count: (query?: unknown) => enqueue("count", () => entries(query).length),
          clear() { writable(); return enqueue("clear", () => { journal.cleared = true; journal.writes.clear(); }); },
          put(value: unknown, explicitKey?: Key) {
            writable(); const copy = structuredClone(value);
            if (table.keyPath !== undefined && explicitKey !== undefined) throw new DOMException("Inline key", "DataError");
            const key = table.keyPath === undefined ? explicitKey : keyAt(copy, table.keyPath);
            if (!validKey(key)) throw new DOMException("Missing key", "DataError");
            const storedKey = structuredClone(key);
            return enqueue("put", () => { journal.writes.set(encoded(storedKey), { key: storedKey, value: copy }); return storedKey; });
          },
          delete(query: unknown) {
            writable(); return enqueue("delete", () => {
              for (const e of entries(query)) journal.writes.set(encoded(e.row.key), null);
            });
          },
          openCursor: (query?: unknown, direction?: IDBCursorDirection) => cursor(query, direction),
          index(index: string) {
            const path = table.indexes.get(index); assert.ok(path, "index must exist");
            return {
              getAll: (query?: unknown) => enqueue("getAll", () => entries(query, path).map(e => e.row.value)),
              getAllKeys: (query?: unknown) => enqueue("getAllKeys", () => entries(query, path).map(e => e.row.key)),
              count: (query?: unknown) => enqueue("count", () => entries(query, path).length),
              openCursor: (query?: unknown, direction?: IDBCursorDirection) => cursor(query, direction, path),
            };
          },
        };
      },
    };
    const finish = (): void => {
      if (released) return; released = true; db.active = false; startNext(db);
    };
    const step = (): void => {
      if (aborted) { ended = true; tx.onabort?.(new Event("abort")); finish(); return; }
      const operation = pending.shift();
      if (operation) { operation(); queueMicrotask(step); return; }
      ended = true;
      if (mode === "readwrite") for (const [name, journal] of journals) {
        const table = db.tables.get(name)!;
        if (journal.cleared) table.rows.clear();
        for (const [id, row] of journal.writes) { if (row) table.rows.set(id, row); else table.rows.delete(id); }
      }
      tx.oncomplete?.(new Event("complete")); finish();
    };
    db.queue.push(step); startNext(db);
    return tx as unknown as IDBTransaction;
  };
  const factory = {
    cmp: compare,
    open(name: string, version = 1) {
      let db = databases.get(name);
      const isNew = !db;
      if (!db) { db = { tables: new Map(), queue: [], active: false, version }; databases.set(name, db); }
      const backing = db;
      let closed = false, upgradeAborted = false;
      const connection = {
        name, version,
        onclose: null, onversionchange: null,
        get objectStoreNames() { return [...backing.tables.keys()]; },
        createObjectStore(store: string, options?: IDBObjectStoreParameters) {
          assert.ok(!backing.tables.has(store));
          const table: Table = { keyPath: options?.keyPath ?? undefined, indexes: new Map(), rows: new Map() };
          backing.tables.set(store, table);
          return { createIndex: (index: string, path: Path) => table.indexes.set(index, path) };
        },
        transaction(names: string | string[], mode?: IDBTransactionMode) {
          if (closed) throw new DOMException("Connection closed", "InvalidStateError");
          return transaction(backing, names, mode);
        },
        close() { closed = true; },
      } as unknown as IDBDatabase;
      connections.push(connection);
      // Historical account fixture callers inspect open.result synchronously.
      const req = { result: connection, error: null as Error | null, readyState: "pending",
        transaction: { abort() { upgradeAborted = true; } },
        onupgradeneeded: null as (() => void) | null, onsuccess: null as (() => void) | null,
        onblocked: null as (() => void) | null, onerror: null as (() => void) | null };
      const failure = openFault; openFault = undefined;
      queueMicrotask(() => {
        const callback = nextOpen; nextOpen = undefined; callback?.();
        if (failure instanceof Error) { req.error = failure; req.onerror?.(); return; }
        if (failure === "blocked") req.onblocked?.();
        queueMicrotask(() => {
          if (version < backing.version) { req.error = new DOMException("Old version", "VersionError"); req.onerror?.(); return; }
          if (isNew) req.onupgradeneeded?.();
          if (upgradeAborted) {
            if (isNew) databases.delete(name);
            req.error = new DOMException("Upgrade aborted", "AbortError"); req.onerror?.(); return;
          }
          req.readyState = "done"; req.onsuccess?.();
        });
      });
      return req;
    },
  } as unknown as IDBFactory;
  return {
    factory, connections,
    keyRange: {
      only: (key: Key) => range(key, key),
      bound: range,
      lowerBound: (key: Key, open = false) => range(key, undefined, open),
      upperBound: (key: Key, open = false) => range(undefined, key, false, open),
    },
    onNextGet: (callback: () => void): void => { nextGet = callback; },
    onNextRequest: (method: string, table: string, callback: () => void): void => { hook = { method, table, callback }; },
    failNextPut: (table: string): void => { fault = { method: "put", table, error: new Error("Injected " + table + " write failure") }; },
    failNextRequest: (method: string, table: string, error: Error): void => { fault = { method, table, error }; },
    failNextOpen: (failure: "blocked" | Error): void => { openFault = failure; },
    onNextOpen: (callback: () => void): void => { nextOpen = callback; },
    snapshot(name: string, table: string): Row[] {
      return structuredClone([...databases.get(name)!.tables.get(table)!.rows.values()]);
    },
    // Direct cap-test setup: one linear seed, no 1,000-transaction loop.
    seed(name: string, table: string, rows: Row[]): void {
      const target = databases.get(name)!.tables.get(table)!;
      for (const row of rows) { const copy = structuredClone(row); target.rows.set(encoded(copy.key), copy); }
    },
  };
}
