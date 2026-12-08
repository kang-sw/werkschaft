import assert from "node:assert/strict";
// Only the IndexedDB subset used by IndexedDBStore: queued request events,
// serialized transactions, structured clones, key paths/indexes, and rollback.
// This is a deterministic storage fixture, not a browser conformance polyfill.
type TestRow = Record<string, unknown>;
type TestTable = {
  keyPath?: string | string[];
  indexes: Map<string, string>;
  rows: Map<string, { key: unknown; value: unknown }>;
};
type TestRequest = { result?: unknown; error?: Error; onsuccess?: () => void };
type TestTransaction = {
  error?: Error;
  oncomplete?: () => void;
  onabort?: () => void;
  onerror?: () => void;
  objectStore: (name: string) => unknown;
};

export function indexedDBFixture(): { factory: IDBFactory; failNextPut: (table: string) => void; onNextGet: (callback: () => void) => void } {
  const tables = new Map<string, TestTable>();
  const transactions: Array<() => void> = [];
  let active = false;
  let nextGet: (() => void) | undefined;
  let failTable: string | undefined;
  const startNext = (): void => {
    if (active || transactions.length === 0) return;
    active = true;
    queueMicrotask(transactions.shift()!);
  };
  const transaction = (names: string | string[], mode: string): TestTransaction => {
    const scope = typeof names === "string" ? [names] : names;
    let working: Map<string, TestTable>;
    const pending: Array<() => void> = [];
    const tx: TestTransaction = {
      objectStore(name) {
        assert.ok(scope.includes(name), "object store must belong to transaction scope");
        const enqueue = (operation: () => unknown): TestRequest => {
          const req: TestRequest = {};
          pending.push(() => {
            req.result = structuredClone(operation());
            req.onsuccess?.();
          });
          return req;
        };
        const table = (): TestTable => working.get(name)!;
        return {
          get: (key: unknown) => enqueue(() => {
            const value = table().rows.get(JSON.stringify(key))?.value;
            const callback = nextGet; nextGet = undefined; callback?.();
            return value;
          }),
          getKey: (key: unknown) => enqueue(() => table().rows.get(JSON.stringify(key))?.key),
          getAll: () => enqueue(() => [...table().rows.values()].map((row) => row.value)),
          getAllKeys: () => enqueue(() => [...table().rows.values()].map((row) => row.key)),
          put(value: unknown, explicitKey?: unknown) {
            assert.equal(mode, "readwrite");
            const copy = structuredClone(value);
            return enqueue(() => {
              if (failTable === name) {
                failTable = undefined;
                throw new Error("Injected " + name + " write failure");
              }
              const path = table().keyPath;
              const row = copy as TestRow;
              const key = path === undefined ? explicitKey :
                typeof path === "string" ? row[path] : path.map((field) => row[field]);
              assert.notEqual(key, undefined, "a stored row needs a key");
              table().rows.set(JSON.stringify(key), { key, value: copy });
              return key;
            });
          },
          delete(key: unknown) {
            assert.equal(mode, "readwrite");
            return enqueue(() => { table().rows.delete(JSON.stringify(key)); });
          },
          index(index: string) {
            return {
              getAll: (key: unknown) => enqueue(() => {
                const path = table().indexes.get(index);
                assert.ok(path, "index must exist");
                return [...table().rows.values()].map((row) => row.value as TestRow)
                  .filter((row) => row[path] === key);
              }),
            };
          },
        };
      },
    };
    transactions.push(() => {
      working = new Map(scope.map((name) => {
        assert.ok(tables.has(name), "object store must exist");
        return [name, structuredClone(tables.get(name)!)];
      }));
      const finish = (): void => {
        active = false;
        startNext();
      };
      const step = (): void => {
        try {
          const operation = pending.shift();
          if (operation) {
            operation();
            queueMicrotask(step);
          } else {
            if (mode === "readwrite") for (const [name, table] of working) tables.set(name, table);
            tx.oncomplete?.();
            finish();
          }
        } catch (error) {
          tx.error = error as Error;
          tx.onabort?.();
          finish();
        }
      };
      step();
    });
    startNext();
    return tx;
  };
  let initialized = false;
  const factory = {
    open() {
      const request: { result?: unknown; onupgradeneeded?: () => void; onsuccess?: () => void } = {};
      let closed = false;
      request.result = {
        createObjectStore(name: string, options?: { keyPath: string | string[] }) {
          assert.ok(!tables.has(name));
          const table: TestTable = { keyPath: options?.keyPath, indexes: new Map(), rows: new Map() };
          tables.set(name, table);
          return { createIndex: (index: string, path: string) => table.indexes.set(index, path) };
        },
        transaction(names: string | string[], mode: string) {
          assert.equal(closed, false, "database connection must be open");
          return transaction(names, mode);
        },
        close() { closed = true; },
      };
      queueMicrotask(() => {
        if (!initialized) {
          initialized = true;
          request.onupgradeneeded?.();
        }
        request.onsuccess?.();
      });
      return request;
    },
  } as unknown as IDBFactory;
  return { factory, onNextGet: callback => { nextGet = callback; }, failNextPut: (table) => { failTable = table; } };
}

