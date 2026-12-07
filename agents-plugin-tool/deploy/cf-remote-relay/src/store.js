// Type 2 pair/slot/bucket records and Type 3 queues share the DO's held SQLite
// connection. Cache envelope metadata only; replay reads bounded SQL pages.
export const PAIR_TOMBSTONE_GRACE_MS = 10 * 60 * 1000;

export class RelayStore {
  constructor(storage) {
    this.storage = storage;
    // Even IF NOT EXISTS DDL consumes the platform's write quota on wake.
    const exists = [...storage.sql.exec("SELECT 1 FROM sqlite_master WHERE type='table' AND name='relay_records' LIMIT 1")];
    if (!exists.length) storage.sql.exec("CREATE TABLE IF NOT EXISTS relay_records (kind TEXT NOT NULL, id TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(kind,id))");
    this.rows = new Map();
    this.queues = new Map();
    this.pairs = new Map();
    let kind = "", id = "";
    for (;;) {
      const page = [...storage.sql.exec(
        "SELECT kind,id,CASE WHEN kind='envelope' THEN json_remove(value,'$.ciphertext') ELSE value END AS value FROM relay_records WHERE (kind,id)>(?,?) ORDER BY kind,id LIMIT ?",
        kind, id, 256)];
      for (const row of page) this.cache(row);
      if (page.length < 256) break;
      ({ kind, id } = page.at(-1));
    }
  }

  cache(row) {
    const key = this.key(row.kind, row.id);
    const old = this.rows.get(key);
    if (row.kind === "pair") {
      if (row.value === undefined) this.pairs.delete(row.id);
      else this.pairs.set(row.id, JSON.parse(row.value).expires);
    }
    if (row.kind === "envelope") {
      if (old) this.queues.get(JSON.parse(old.value).queue)?.delete(row.id);
      if (row.value !== undefined) {
        const value = JSON.parse(row.value);
        delete value.ciphertext;
        row = { ...row, value: JSON.stringify(value) };
        if (!this.queues.has(value.queue)) this.queues.set(value.queue, new Map());
        this.queues.get(value.queue).set(row.id, row);
      }
      if (old) {
        const queue = JSON.parse(old.value).queue;
        if (!this.queues.get(queue)?.size) this.queues.delete(queue);
      }
    }
    if (row.value === undefined) this.rows.delete(key);
    else this.rows.set(key, row);
  }
  *drain(key, after) {
    const prefix = key + "/";
    let cursor = prefix + after.toString().padStart(20, "0");
    for (;;) {
      // The existing (kind,id) primary key bounds each page to this queue.
      const page = [...this.storage.sql.exec(
        "SELECT id,value FROM relay_records WHERE kind=? AND id>? AND id<? ORDER BY id LIMIT ?",
        "envelope", cursor, key + "0", 16)];
      if (!page.length) return;
      for (const row of page) yield JSON.parse(row.value);
      cursor = page.at(-1).id;
      if (page.length < 16) return;
    }
  }
  nextPairExpiry() {
    let next = null;
    for (const expires of this.pairs.values()) {
      if (next === null || expires + PAIR_TOMBSTONE_GRACE_MS < next) next = expires + PAIR_TOMBSTONE_GRACE_MS;
    }
    return next;
  }
  async prunePairs(now) {
    const changes = [];
    for (const [id, expires] of this.pairs) {
      if (expires + PAIR_TOMBSTONE_GRACE_MS <= now) changes.push(["pair", id, undefined]);
    }
    await this.commit(changes);
  }
  key(kind, id) { return JSON.stringify([kind, id]); }
  get(kind, id) {
    const row = this.rows.get(this.key(kind, id));
    return row ? JSON.parse(row.value) : undefined;
  }
  list(kind) {
    return [...this.rows.values()].filter(row => row.kind === kind)
      .sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0)
      .map(row => ({ id: row.id, value: JSON.parse(row.value) }));
  }
  async commit(changes) {
    if (this.failed) throw new Error("store unavailable");
    const delta = changes.map(([kind, id, value]) => ({
      kind, id, value: value === undefined ? undefined : JSON.stringify(value),
    })).filter(row => this.rows.get(this.key(row.kind, row.id))?.value !== row.value);
    if (!delta.length) return;
    this.storage.transactionSync(() => {
      for (const row of delta) {
        if (row.value === undefined) {
          this.storage.sql.exec("DELETE FROM relay_records WHERE kind=? AND id=?", row.kind, row.id);
        } else {
          this.storage.sql.exec("INSERT INTO relay_records(kind,id,value) VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET value=excluded.value", row.kind, row.id, row.value);
        }
      }
    });
    // Hold the operation queue until durability is confirmed, before publishing.
    try { await this.storage.sync(); }
    catch (cause) {
      this.failed = true; // A failed durability barrier has an uncertain outcome.
      throw cause;
    }
    for (const row of delta) {
      this.cache(row);
    }
  }
  bucket(key, capacity, perSecond, now) {
    const old = this.get("bucket", key) ?? { tokens: capacity, at: now };
    const at = Math.max(now, old.at);
    const tokens = Math.min(capacity, old.tokens + (at - old.at) / 1000 * perSecond);
    const allowed = tokens >= 1;
    return { allowed, change: ["bucket", key, { tokens: tokens - (allowed ? 1 : 0), at }] };
  }
  queue(toHost, slot, now) {
    const key = toHost ? "host" : "device/" + slot;
    const all = [...(this.queues.get(key)?.values() ?? [])].map(row => ({ id: row.id, value: JSON.parse(row.value) }));
    const live = all.filter(row => now - row.value.at < 7 * 86400000)
      .sort((a, b) => BigInt(a.value.seq) < BigInt(b.value.seq) ? -1 : 1);
    const head = BigInt(this.get("head", key) ?? "0");
    const changes = all.filter(row => now - row.value.at >= 7 * 86400000)
      .map(row => ["envelope", row.id, undefined]);
    return { key, live, head, earliest: live.length ? BigInt(live[0].value.seq) : head + 1n, changes };
  }
}
