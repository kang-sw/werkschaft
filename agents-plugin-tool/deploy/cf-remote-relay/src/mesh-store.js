import { RelayStore } from "./store.js";

export const MESH_TTL = 7 * 86400000;
// Logical TTL remains exact; idle physical reclamation coalesces within one hour.
export const MESH_ALARM_SLACK = 3600000;
export const meshAlarmAt = expiry => Math.ceil(expiry / MESH_ALARM_SLACK) * MESH_ALARM_SLACK;
const compare = (a, b) => a < b ? -1 : a > b ? 1 : 0;

// Type 3 inboxes and Type 2 heads/effect markers use separate kinds. Older
// RelayStore readers ignore them and preserve them across their own writes.
export class MeshStore extends RelayStore {
  constructor(storage) {
    super(storage);
    this.meshQueues ??= new Map();
  }
  cache(row) {
    this.meshQueues ??= new Map();
    if (row.kind === "mesh-envelope") {
      const old = this.get(row.kind, row.id);
      if (old) this.meshQueues.get(old.src_host)?.delete(row.id);
      if (row.value !== undefined) {
        const value = JSON.parse(row.value);
        delete value.ciphertext;
        row = { ...row, value: JSON.stringify(value) };
        if (!this.meshQueues.has(value.src_host)) this.meshQueues.set(value.src_host, new Map());
        this.meshQueues.get(value.src_host).set(row.id, value);
      }
      if (old && !this.meshQueues.get(old.src_host)?.size) this.meshQueues.delete(old.src_host);
    }
    super.cache(row);
  }
  meshQueue(src, now) {
    const all = [...(this.meshQueues.get(src)?.entries() ?? [])].map(([id, value]) => ({ id, value }));
    const live = all.filter(row => now - row.value.at < MESH_TTL).sort((a, b) => compare(a.value.seq, b.value.seq));
    const head = this.get("mesh-head", src) ?? 0;
    return { head, live, earliest: live[0]?.value.seq ?? head + 1,
      changes: all.filter(row => now - row.value.at >= MESH_TTL).map(row => ["mesh-envelope", row.id, undefined]) };
  }
  meshSources() { return this.list("mesh-head").map(row => row.id); }
  *meshDrain(src, after) {
    let cursor = src + "/" + String(after).padStart(20, "0");
    for (;;) {
      const page = [...this.storage.sql.exec(
        "SELECT id,value FROM relay_records WHERE kind=? AND id>? AND id<? ORDER BY id LIMIT ?",
        "mesh-envelope", cursor, src + "0", 16)];
      for (const row of page) yield JSON.parse(row.value);
      if (page.length < 16) return;
      cursor = page.at(-1).id;
    }
  }
  meshExpiry() {
    let at = Infinity;
    for (const queue of this.meshQueues.values()) for (const value of queue.values()) at = Math.min(at, value.at + MESH_TTL);
    return at;
  }
  async pruneMesh(now) {
    const changes = [];
    for (const src of this.meshQueues.keys()) changes.push(...this.meshQueue(src, now).changes);
    for (const row of this.list("bucket")) {
      if (row.id.startsWith("mesh/") && now - row.value.at >= 20000) changes.push(["bucket", row.id, undefined]);
    }
    await this.commit(changes);
  }
}
