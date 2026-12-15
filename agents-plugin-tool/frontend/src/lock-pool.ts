// Display-only projection: execution items keep their original routing identity.
export interface LockSlot {
  key: string; lane?: string; slot_index?: number; capacity?: number;
  capacity_known?: boolean; retired?: boolean; [key: string]: unknown;
}
export interface LockHost {
  id: string; name: string; queue_id?: string; capacity_known?: boolean;
  domain?: string; slots?: LockSlot[]; [key: string]: unknown;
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
      pool = { ...host, slots: [], aliases: [], profile_names: [], shared: false };
      hosts.push(pool);
      if (queue) queues.set(queue, pool);
    }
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
  const isQueueOnlyHistory = (it: LockItem) =>
    (it.outcome === 'cancelled' || typeof it.enqueued_at === 'number' && it.enqueued_at > 0) &&
    typeof it.lane === 'string' && it.lane.length > 0 && it.slot === it.lane &&
    !(typeof it.started_at === 'number' && it.started_at > 0) &&
    it.slot_index == null &&
    (!Array.isArray(it.slots) || it.slots.length === 0);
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
// Prefer one complete live observation, never sum copies of the same resource.
export function poolMetric<T extends { status?: string; sampled_at?: string }>(host: PoolHost, metrics: Record<string, T>): T | null {
  return host.aliases.map(id => Object.hasOwn(metrics, id) ? metrics[id] : undefined).filter((m): m is T => !!m)
    .sort((a, b) => Number((b.status || 'ok') === 'ok') - Number((a.status || 'ok') === 'ok') ||
      (Date.parse(b.sampled_at || '') || 0) - (Date.parse(a.sampled_at || '') || 0))[0] || null;
}
