// Display-only projection: execution items keep their original routing identity.
export interface LockSlot {
  key: string; lane?: string; slot_index?: number; capacity?: number;
  capacity_known?: boolean; retired?: boolean; [key: string]: unknown;
}
export interface LockHost {
  id: string; name: string; queue_id?: string; queue_verified_live?: boolean; capacity_known?: boolean;
  domain?: string; status?: string; retired?: boolean; slots?: LockSlot[]; [key: string]: unknown;
}
export interface LockItem {
  host_id: string; attempt_id?: string; slot?: string; profile?: string;
  [key: string]: unknown;
}
export interface LockView {
  hosts: LockHost[]; active: LockItem[]; queued: LockItem[]; history: LockItem[];
  summary?: Record<string, unknown>; [key: string]: unknown;
}
export interface PoolHost extends LockHost { aliases: string[]; profile_names: string[]; shared: boolean }
const isQueueOnlyHistory = (it: LockItem) =>
  (it.outcome === 'cancelled' || typeof it.enqueued_at === 'number' && it.enqueued_at > 0) &&
  typeof it.lane === 'string' && it.lane.length > 0 && it.slot === it.lane &&
  !(typeof it.started_at === 'number' && it.started_at > 0) &&
  it.slot_index == null &&
  (!Array.isArray(it.slots) || it.slots.length === 0);

// Match lkSpanGeom's open edges, including point bars inside the window.
// Work addresses the original alias even after groupLockView merges its rows.
export function idleElasticKeys(host: LockHost, active: readonly LockItem[], history: readonly LockItem[],
  window: { viewStart: number; viewEnd: number }): Set<string> {
  const idle = new Set<string>();
  if (host.retired || host.capacity_known === false) return idle;
  const lanes = new Map<string, Map<number, string>>();
  for (const slot of host.slots || []) {
    const base = Number(slot.base_capacity), index = slot.slot_index;
    if (slot.retired || slot.capacity_known !== true || !(base > 0) || index == null ||
        index < base || index >= (slot.capacity || 1)) continue;
    idle.add(slot.key);
    const lane = slot.lane || slot.key;
    let keys = lanes.get(lane);
    if (!keys) {
      keys = new Map();
      lanes.set(lane, keys);
    }
    keys.set(index, slot.key);
  }
  if (!idle.size) return idle;
  const aliases = new Set(Array.isArray(host.aliases) ? host.aliases : [host.id]);
  function protect(item: LockItem) {
    if (item.slot) idle.delete(item.slot);
    if (typeof item.lane !== 'string') return;
    const keys = lanes.get(item.lane);
    if (!keys) return;
    if (typeof item.slot_index === 'number') {
      const primary = keys.get(item.slot_index);
      if (primary) idle.delete(primary);
    }
    if (Array.isArray(item.slots) && item.slots.length) {
      for (const index of item.slots) {
        const key = keys.get(index);
        if (key) idle.delete(key);
      }
    } else if (item.exclusive) {
      // Legacy exclusive attempts without a slot list cover the entire lane.
      for (const key of keys.values()) idle.delete(key);
    }
  }
  for (const item of active) if (aliases.has(item.host_id)) protect(item);
  for (const item of history) {
    if (!idle.size) break;
    if (!aliases.has(item.host_id) || isQueueOnlyHistory(item)) continue;
    const start = Number(item.started_at || item.enqueued_at || item.finished_at);
    const end = Number(item.finished_at || start);
    if (start && end > window.viewStart && start < window.viewEnd) protect(item);
  }
  return idle;
}

export function groupLockView(view: LockView): LockView & { hosts: PoolHost[] } {
  const currentSlots = (slots: LockSlot[]) => {
    const unique = new Map<string, LockSlot>();
    for (const slot of slots) {
      if (slot.retired) continue;
      const previous = unique.get(slot.key);
      if (!previous || previous.capacity_known !== true && slot.capacity_known === true) unique.set(slot.key, slot);
    }
    return [...unique.values()];
  };
  const hosts: PoolHost[] = [], queues = new Map<string, PoolHost>();
  for (const host of view.hosts) {
    // IDs are verified opaque identities; do not merge by endpoint or profile name.
    const queue = typeof host.queue_id === 'string' && host.queue_id.trim() ? host.queue_id : '';
    let pool = queue ? queues.get(queue) : undefined;
    if (!pool) {
      pool = { ...host, queue_verified_live: !!queue, slots: [], aliases: [], profile_names: [], shared: false };
      hosts.push(pool);
      if (queue) queues.set(queue, pool);
    } else if (pool.retired && !host.retired) {
      pool.retired = false;
      pool.status = host.status;
    }
    if (!host.retired) {
      if (host.status === 'connected') pool.status = 'connected';
      else if (host.status === 'online' && pool.status !== 'connected') pool.status = 'online';
    }
    // Legacy local views predate the flag. A remote alias needs explicit
    // evidence even if another member of this pool is local or connected.
    pool.queue_verified_live &&= host.queue_verified_live === true || host.domain === 'local';
    pool.aliases.push(host.id);
    if (!pool.profile_names.includes(host.name)) pool.profile_names.push(host.name);
    pool.shared = pool.aliases.length > 1;
    // Choose current capacity independently from retired history: a resized
    // alias can have fewer current slots but the same total row count.
    const current = currentSlots(pool.slots || []);
    const offered = currentSlots(host.slots || []);
    const known = (rows: LockSlot[]) => rows.length > 0 && rows.every(s => s.capacity_known === true);
    const selected = !current.length || known(offered) && (!known(current) || offered.length < current.length) ? offered : current;
    const rows = new Map<string, LockSlot>();
    for (const slot of selected) if (!rows.has(slot.key)) rows.set(slot.key, { ...slot });
    // History rows survive either encounter order, but cannot add idle capacity
    // or override a slot in the selected current declaration.
    for (const slot of [...(pool.slots || []), ...(host.slots || [])]) {
      if (slot.retired && !rows.has(slot.key)) rows.set(slot.key, { ...slot });
    }
    pool.slots = [...rows.values()];
    pool.capacity_known = known(selected);
  }
  const byAlias = new Map(hosts.flatMap(h => h.aliases.map(id => [id, h] as const)));
  const itemKey = (it: LockItem) => (byAlias.get(it.host_id)?.id || it.host_id) + ':' + (it.attempt_id || String(it.exec_id || ''));
  const score = (it: LockItem) => Number(!it.external) * 8 + Number(!!it.profile) * 4 + Number(!!it.owner) * 2 + Number(!!it.call_reason);
  function unique(items: LockItem[]): LockItem[] {
    const chosen = new Map<string, LockItem>();
    const anonymous: LockItem[] = [];
    for (const it of items) {
      if (!it.attempt_id && !it.exec_id) { anonymous.push(it); continue; }
      const key = itemKey(it), prev = chosen.get(key);
      if (!prev || score(it) > score(prev)) chosen.set(key, it);
    }
    return [...chosen.values(), ...anonymous];
  }
  const active = unique(view.active), running = new Set(active.map(itemKey));
  const queued = unique(view.queued).filter(it => !running.has(itemKey(it)));
  const pending = new Set(queued.map(itemKey));
  const history = unique(view.history).filter(it => !running.has(itemKey(it)) && !pending.has(itemKey(it)));
  const observeSlot = (it: LockItem) => {
    const host = byAlias.get(it.host_id);
    if (host && it.slot && !host.slots!.some(s => s.key === it.slot)) {
      const original = view.hosts.find(h => h.id === it.host_id)?.slots?.find(s => s.key === it.slot);
      host.slots!.push({ ...original, key: it.slot, capacity_known: false });
    }
  };
  // Observed work outside a resized layout stays visible without claiming idle capacity.
  // Queue-only history carries the bare lane only as queue identity, never as a slot.
  for (const it of active) observeSlot(it);
  for (const it of history) {
    if (!isQueueOnlyHistory(it)) observeSlot(it);
  }
  return { ...view, hosts, active, queued, history, summary: { ...view.summary,
    active: active.length, queued: queued.length,
    remote_active: active.filter(it => byAlias.get(it.host_id)?.domain === 'remote').length } };
}
export interface PoolMetricSample {
  status?: string;
  sampled_at?: string;
  error?: string;
  unavailable_reason?: string;
  [key: string]: unknown;
}
export type PoolConnectionState =
  | 'retired'
  | 'connected'
  | 'online'
  | 'connected_idle'
  | 'partial_idle'
  | 'disconnected';
export interface PoolConnectionDetail {
  alias: string;
  status: 'connecting' | 'error' | 'unavailable';
  message?: string;
}
export interface PoolConnection {
  state: PoolConnectionState;
  key: string;
  healthy: number;
  total: number;
  details: PoolConnectionDetail[];
}
// Prefer one complete live observation, never sum copies of the same resource.
export function poolMetric<T extends { status?: string; sampled_at?: string }>(host: PoolHost, metrics: Record<string, T>): T | null {
  return host.aliases.map(id => Object.hasOwn(metrics, id) ? metrics[id] : undefined).filter((m): m is T => !!m)
    .sort((a, b) => Number((b.status || 'ok') === 'ok') - Number((a.status || 'ok') === 'ok') ||
      (Date.parse(b.sampled_at || '') || 0) - (Date.parse(a.sampled_at || '') || 0))[0] || null;
}
// Aggregate header connection state across pool aliases without masking per-alias
// error/pending details or coupling connection state to queue_verified_live.
export function poolConnection(
  host: LockHost,
  hostsMetrics?: Record<string, PoolMetricSample> | null,
): PoolConnection {
  const aliases = Array.isArray(host.aliases) && host.aliases.length ? host.aliases : [host.id];
  if (host.retired) {
    return { state: 'retired', key: '', healthy: 0, total: aliases.length, details: [] };
  }
  const messageOf = (entry: PoolMetricSample): string | undefined => {
    if (typeof entry.error === 'string' && entry.error.trim()) return entry.error.trim();
    if (typeof entry.unavailable_reason === 'string' && entry.unavailable_reason.trim()) return entry.unavailable_reason.trim();
    return undefined;
  };
  let healthy = 0;
  for (const alias of aliases) {
    const entry = hostsMetrics && Object.hasOwn(hostsMetrics, alias) ? hostsMetrics[alias] : undefined;
    if (entry && entry.status === 'ok') healthy++;
  }
  const collectDetails = (includeMissing: boolean): PoolConnectionDetail[] => {
    const details: PoolConnectionDetail[] = [];
    for (const alias of aliases) {
      const entry = hostsMetrics && Object.hasOwn(hostsMetrics, alias) ? hostsMetrics[alias] : undefined;
      if (entry && entry.status === 'ok') continue;
      if (!entry) {
        if (includeMissing) details.push({ alias, status: 'unavailable' });
        continue;
      }
      const msg = messageOf(entry);
      if (entry.status === 'connecting') {
        details.push(msg ? { alias, status: 'connecting', message: msg } : { alias, status: 'connecting' });
      } else if (entry.status === 'error' || entry.status === 'unavailable' || msg || includeMissing) {
        const status = entry.status === 'error' || (typeof entry.error === 'string' && entry.error.trim() && entry.status !== 'unavailable')
          ? 'error'
          : 'unavailable';
        details.push(msg ? { alias, status, message: msg } : { alias, status });
      }
    }
    return details;
  };
  if (host.status === 'connected') {
    return { state: 'connected', key: 'js.lk.status.connected', healthy, total: aliases.length, details: collectDetails(false) };
  }
  if (host.status === 'online') {
    return { state: 'online', key: 'js.lk.status.online', healthy: aliases.length, total: aliases.length, details: [] };
  }
  if (healthy === aliases.length && aliases.length > 0) {
    return { state: 'connected_idle', key: 'js.lk.tele.connected_idle', healthy, total: aliases.length, details: [] };
  }
  if (healthy > 0) {
    return { state: 'partial_idle', key: 'js.lk.tele.partial_idle', healthy, total: aliases.length, details: collectDetails(true) };
  }
  return { state: 'disconnected', key: 'js.lk.tele.disconnected', healthy: 0, total: aliases.length, details: collectDetails(false) };
}
