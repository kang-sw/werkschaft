import assert from "node:assert/strict";
import type { AdapterEvent, HostAdapter } from "./adapters.ts";
import { RemoteChatBroker } from "./broker.ts";
import type { BrokerChange, BrokerClock } from "./broker.ts";
import { MemoryStore } from "./storage.ts";
import type { BindingMode, DeviceEnvelope, HostRecord, MemberRef, MessageEnvelope, SessionDirectoryEntry } from "./types.ts";

export class FakeClock implements BrokerClock {
  time = Date.parse("2026-01-01T00:00:00Z");
  next = 0;
  jobs = new Map<number, { due: number; fn: () => void }>();
  now(): number { return this.time; }
  setTimeout(fn: () => void, ms: number): number {
    const id = ++this.next;
    this.jobs.set(id, { due: this.time + ms, fn });
    return id;
  }
  clearTimeout(id: unknown): void { this.jobs.delete(id as number); }
  async advance(ms: number, broker: RemoteChatBroker): Promise<void> {
    const target = this.time + ms;
    for (;;) {
      const job = [...this.jobs].sort((a, b) => a[1].due - b[1].due || a[0] - b[0])[0];
      if (!job || job[1].due > target) break;
      this.time = job[1].due;
      this.jobs.delete(job[0]);
      job[1].fn();
      await broker.idle();
    }
    this.time = target;
    await broker.idle();
  }
}

export function entry(id: string, overrides: Partial<SessionDirectoryEntry> = {}): SessionDirectoryEntry {
  return { session_reply_id: id, session_label: id.toUpperCase(), dir_name: `dir-${id}`, branch_name: `branch-${id}`,
    harness: "codex", hosted: true, binding_mode: "local_only", delivery_mode: "auto-wake", turn_state: "idle",
    status: "active", updated_at: "2026-01-01T00:00:00Z", ...overrides };
}

export class MockAdapter implements HostAdapter {
  readonly hostId: string;
  readonly isLocal: boolean;
  owned = new Set<string>();
  sent: DeviceEnvelope[] = [];
  bindings: { id: string; mode: BindingMode }[] = [];
  directory = new Map<string, SessionDirectoryEntry>();
  observers = new Set<(event: AdapterEvent) => Promise<void> | void>();
  fail = false;
  connected = false;
  constructor(hostId: string, local: boolean) { this.hostId = hostId; this.isLocal = local; }
  connect(): void { this.connected = true; }
  disconnect(): void { this.connected = false; }
  async send(envelope: DeviceEnvelope): Promise<void> {
    if (this.fail) throw new Error("offline");
    this.sent.push(structuredClone(envelope));
  }
  subscribe(listener: (event: AdapterEvent) => Promise<void> | void): () => void {
    this.observers.add(listener);
    return () => { this.observers.delete(listener); };
  }
  ownConversation(id: string): void { this.owned.add(id); }
  async ack(_conv: string, _seq: number): Promise<void> {}
  async setSessionBinding(id: string, mode: BindingMode): Promise<SessionDirectoryEntry> {
    this.bindings.push({ id, mode });
    const result = { ...(this.directory.get(id) ?? entry(id)), binding_mode: mode };
    this.directory.set(id, result);
    return result;
  }
  async emit(event: AdapterEvent): Promise<void> { for (const listener of this.observers) await listener(event); }
  messages(): MessageEnvelope[] { return this.sent.filter((m) => m.type === "message"); }
}

export async function fixture(localEntries = [entry("a"), entry("b")], remoteEntries = [entry("c", { binding_mode: "remote_bound" })]) {
  const store = new MemoryStore();
  const localHost: HostRecord = { host_id: "local", host_name: "Desk\n[PC]", relay_url: "", is_local: true,
    status: "local", last_seq: 0, updated_at: "2026-01-01T00:00:00Z" };
  await store.putHost(localHost);
  await store.putHost({ ...localHost, host_id: "remote", host_name: "Laptop", relay_url: "https://relay.example", is_local: false, status: "paired" });
  const clock = new FakeClock();
  let ids = 0;
  const broker = new RemoteChatBroker({ store, clock, newId: () => `generated-${++ids}` });
  const local = new MockAdapter("local", true);
  const remote = new MockAdapter("remote", false);
  await broker.addAdapter(local);
  await broker.addAdapter(remote);
  const ts = new Date(clock.now()).toISOString();
  for (const e of localEntries) local.directory.set(e.session_reply_id, e);
  await local.emit({ v: 1, type: "directory_snapshot", entries: localEntries, ts });
  await remote.emit({ v: 1, type: "directory_snapshot", entries: remoteEntries, ts });
  const changes: BrokerChange[] = [];
  broker.subscribe((change) => changes.push(change));
  const members: MemberRef[] = [...localEntries.map((e) => ({ host_id: "local", session_reply_id: e.session_reply_id })),
    ...remoteEntries.map((e) => ({ host_id: "remote", session_reply_id: e.session_reply_id }))];
  const room = await broker.createConversation(members, "Review\n[room]| test");
  async function reply(id: string, session: string, text = id, fromFlush = false, tsOffset = 0): Promise<void> {
    await (session === "c" ? remote : local).emit({ v: 1, type: "reply", event_id: id, conv_id: room.conv_id,
      session_reply_id: session, handle: "id:remote-fixture", text, ts: new Date(clock.now() + tsOffset).toISOString(), fromFlush });
  }
  async function turn(session: string, status: "turn_busy" | "turn_idle" | "turn_ended_no_reply", convId = ""): Promise<void> {
    await (session === "c" ? remote : local).emit({ v: 1, type: "turn_status", event_id: `turn-${++ids}`, conv_id: convId,
      session_reply_id: session, status, ts: new Date(clock.now()).toISOString() });
  }
  return { store, broker, clock, local, remote, room, changes, reply, turn };
}
