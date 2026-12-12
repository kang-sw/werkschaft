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
    // Alias snapshots may disagree after a resize. Choose one complete verified
    // layout conservatively; a union could resurrect stale idle capacity.
    const current = pool.slots || [];
    const offered = host.slots || [];
    const known = (rows: LockSlot[]) => rows.some(s => !s.retired) && rows.filter(s => !s.retired).every(s => s.capacity_known === true);
    if (!current.length || known(offered) && (!known(current) || offered.length < current.length)) {
      pool.slots = offered.filter((s, i, all) => all.findIndex(x => x.key === s.key) === i).map(s => ({ ...s }));
    }
    pool.capacity_known = known(pool.slots || []);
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
  // Observed work outside a resized layout stays visible without claiming idle capacity.
  for (const it of [...active, ...history]) {
    const host = byAlias.get(it.host_id);
    if (host && it.slot && !host.slots!.some(s => s.key === it.slot)) {
      const original = view.hosts.find(h => h.id === it.host_id)?.slots?.find(s => s.key === it.slot);
      host.slots!.push({ ...original, key: it.slot, capacity_known: false });
    }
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
