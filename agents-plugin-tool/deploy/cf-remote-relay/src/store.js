// Type 2 pair/slot/bucket records and Type 3 queues share the DO's held SQLite
// connection. Reads use this cache; each mutation commits only changed rows.
export class RelayStore {
  constructor(storage) {
    this.storage = storage;
    storage.sql.exec("CREATE TABLE IF NOT EXISTS relay_records (kind TEXT NOT NULL, id TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(kind,id))");
    this.rows = new Map();
    for (const row of storage.sql.exec("SELECT kind,id,value FROM relay_records")) {
      this.rows.set(this.key(row.kind, row.id), row);
    }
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
    catch {
      this.failed = true; // A failed durability barrier has an uncertain outcome.
      throw new Error("store unavailable");
    }
    for (const row of delta) {
      const key = this.key(row.kind, row.id);
      if (row.value === undefined) this.rows.delete(key);
      else this.rows.set(key, row);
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
    const all = this.list("envelope").filter(row => row.value.queue === key);
    const live = all.filter(row => now - row.value.at < 7 * 86400000)
      .sort((a, b) => BigInt(a.value.seq) < BigInt(b.value.seq) ? -1 : 1);
    const head = BigInt(this.get("head", key) ?? "0");
    const changes = all.filter(row => now - row.value.at >= 7 * 86400000)
      .map(row => ["envelope", row.id, undefined]);
    return { key, live, head, earliest: live.length ? BigInt(live[0].value.seq) : head + 1n, changes };
  }
}
