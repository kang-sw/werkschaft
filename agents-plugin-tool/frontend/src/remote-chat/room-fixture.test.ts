import { RemoteChatBroker } from "./broker.ts";
import { FakeClock, MockAdapter, entry } from "./broker-fixture.test.ts";
import { MemoryStore } from "./storage.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { BrokerChange } from "./broker.ts";
import type { HostRecord, RoomManifest, RoomSyncEventEnvelope } from "./types.ts";

export const ts = "2026-01-01T00:00:00.000Z";
export const members = [{ host_id: "host_one", session_reply_id: "alpha" }, { host_id: "host_two", session_reply_id: "beta" }];
export function manifest(patch: Partial<RoomManifest> = {}): RoomManifest {
  return { conv_id: "remote-room", manifest_rev: 1, updated_by_device: "device-one", title: "Remote room",
    fanout_mode: "daemon", members: members.map(m => ({ ...m, label: m.session_reply_id.toUpperCase(), muted: false })),
    hop_budget: 12, paused: false, ...patch };
}
export function syncEvent(patch: Partial<RoomSyncEventEnvelope> = {}): RoomSyncEventEnvelope {
  return { v: 1, type: "room_sync_event", event_id: "wire-event", origin_event_id: "origin-event", conv_id: "remote-room",
    display_only: true, role: "agent", origin_host_id: "host_one", session_reply_id: "alpha", sender_label: "Alpha",
    text: "answer", hop: 1, manifest_rev: 1, forwarding_stopped: false, stop_reason: "", skipped_hosts: [], ts, ...patch };
}
export async function setup(eligible = true, store: RemoteChatStore = new MemoryStore()) {
  const clock = new FakeClock();
  let ids = 0;
  const hosts: HostRecord[] = ["host_one", "host_two"].map(host_id => ({
    host_id, host_name: host_id, relay_url: "https://relay.example", account_id: "account-one", slot_id: "device-one",
    status: "paired", is_local: false, last_seq: 0, updated_at: ts,
  }));
  for (const host of hosts) await store.putHost(host);
  const broker = new RemoteChatBroker({ store, clock, newId: () => "generated-" + ++ids });
  const adapters = hosts.map(h => new MockAdapter(h.host_id, false));
  for (const [i, adapter] of adapters.entries()) {
    await broker.addAdapter(adapter);
    await adapter.emit({ v: 1, type: "directory_snapshot", entries: [entry(i ? "beta" : "alpha", { binding_mode: "remote_bound" })],
      ...(eligible || i === 0 ? { daemon_room_fanout: true } : {}), ts });
  }
  const changes: BrokerChange[] = [];
  broker.subscribe(change => changes.push(change));
  return { store, broker, clock, adapters, changes };
}
