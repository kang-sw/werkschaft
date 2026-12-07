import type { HostAdapter } from "./adapters.ts";
import type { BrokerChange } from "./broker.ts";
import type { RemoteChatStore } from "./storage.ts";
import type {
  ChatMessage, ConversationRecord, DeviceEnvelope, FanoutMode, HostRecord, MemberRef,
  RoomManifest, RoomSyncEventEnvelope, RoomSyncManifestEnvelope,
} from "./types.ts";
import { validateRoomManifest } from "./room-wire.ts";

export interface RoomFanoutEligibility {
  eligible: boolean;
  reason?: "dm" | "host_unsupported" | "not_account_host";
  hosts?: string[];
}
interface RoomSyncContext {
  store: RemoteChatStore;
  host(id: string): HostRecord | undefined;
  adapter(id: string): HostAdapter | undefined;
  rooms(): ConversationRecord[];
  label(member: MemberRef): string;
  save(room: ConversationRecord): Promise<void>;
  publish(room: ConversationRecord): void;
  message(message: ChatMessage): void;
  emit(change: BrokerChange): void;
  stamp(): string;
  newId(): string;
}
export interface RoomTraffic { hosts: string[]; envelope: DeviceEnvelope; }
function content(room: ConversationRecord): string {
  return JSON.stringify([room.room_title, room.members, room.fanout_mode, room.hop_unlimited, room.forwarding_stopped]);
}

export class RoomSync {
  private readonly context: RoomSyncContext;
  private gapCounts = new Map<string, number>();
  private capabilities = new Map<string, boolean>();
  constructor(context: RoomSyncContext) { this.context = context; }

  capability(hostId: string, value: boolean | undefined, snapshot: boolean): void {
    if (!snapshot && value === undefined) return;
    const next = value ?? false;
    const prior = this.capabilities.get(hostId) ?? false;
    this.capabilities.set(hostId, next);
    if (next !== prior) this.context.emit({ type: "room_capability", hostId, daemon_room_fanout: next });
  }

  eligibility(room: ConversationRecord): RoomFanoutEligibility {
    if (room.conv_kind !== "group") return { eligible: false, reason: "dm" };
    const hosts = [...new Set(room.members.map(m => m.host_id))].sort();
    const nonAccount = hosts.filter(id => !this.ownerHost(id));
    if (nonAccount.length) return { eligible: false, reason: "not_account_host", hosts: nonAccount };
    const unsupported = hosts.filter(id => this.capabilities.get(id) !== true);
    return unsupported.length ? { eligible: false, reason: "host_unsupported", hosts: unsupported } : { eligible: true };
  }
  private ownerHost(id: string): HostRecord | undefined {
    const host = this.context.host(id);
    return host && !host.is_local && this.context.adapter(id)?.isLocal === false && host.status === "paired"
      && host.account_id && host.slot_id && host.relay_url ? host : undefined;
  }

  private async author(room: ConversationRecord, prior?: ConversationRecord): Promise<RoomManifest> {
    const current = await this.context.store.getConversation(room.conv_id);
    const hosts = [...room.members, ...(prior?.members ?? [])].map(m => this.ownerHost(m.host_id)).filter(h => h !== undefined);
    const slot = hosts[0]?.slot_id;
    if (!slot || hosts.some(h => h.slot_id !== slot)) throw new Error("Room requires this device's account slot");
    room.manifest_rev = Math.max(room.manifest_rev ?? 0, current?.manifest_rev ?? 0, prior?.manifest_rev ?? 0) + 1;
    room.updated_by_device = slot;
    const manifest: RoomManifest = {
      conv_id: room.conv_id, manifest_rev: room.manifest_rev, updated_by_device: slot, title: room.room_title,
      fanout_mode: room.fanout_mode ?? "pwa", members: room.members.map(m => ({
        host_id: m.host_id, session_reply_id: m.session_reply_id, label: this.context.label(m), muted: !!m.muted,
      })), hop_budget: room.hop_unlimited ? 0 : 12, paused: !!room.forwarding_stopped,
    };
    validateRoomManifest(manifest);
    room.hop_budget = manifest.hop_budget;
    return manifest;
  }

  private traffic(room: ConversationRecord, prior: ConversationRecord | undefined, envelope: DeviceEnvelope): RoomTraffic {
    return { hosts: [...new Set([...room.members, ...(prior?.members ?? [])].map(m => m.host_id))], envelope };
  }
  async send(traffic?: RoomTraffic): Promise<void> {
    if (!traffic) return;
    // A local drawer and host-scoped guest slot can never author room traffic.
    const results = await Promise.allSettled(traffic.hosts.filter(id => this.ownerHost(id)).map(async id => {
      await this.context.adapter(id)!.send(traffic.envelope);
    }));
    for (const result of results) if (result.status === "rejected") this.context.emit({ type: "error", error: result.reason });
  }

  /** Called only for local mutations. Runtime capability loss never authors a downgrade. */
  async prepare(room: ConversationRecord, prior?: ConversationRecord): Promise<RoomTraffic | undefined> {
    if (!prior && this.eligibility(room).eligible) { room.fanout_mode = "daemon"; room.hop_budget = 12; }
    if (prior?.fanout_mode === "daemon" && room.members.some(m => !prior.members.some(p => p.host_id === m.host_id && p.session_reply_id === m.session_reply_id))
      && !this.eligibility(room).eligible) room.fanout_mode = "pwa";
    if (room.fanout_mode !== "daemon" && prior?.fanout_mode !== "daemon") return;
    if (prior && content(room) === content(prior)) return;
    const manifest = await this.author(room, prior);
    room.pending_flush_event_ids = [];
    room.forward_pending_event_ids = [];
    const paused = prior && room.forwarding_stopped !== prior.forwarding_stopped;
    return this.traffic(room, prior, paused ? {
      v: 1, type: "room_control", conv_id: room.conv_id, action: room.forwarding_stopped ? "pause" : "resume",
      control_id: this.context.newId(), manifest, ts: this.context.stamp(),
    } : { v: 1, type: "room_manifest_upsert", manifest, ts: this.context.stamp() });
  }

  async setMode(room: ConversationRecord, mode: FanoutMode): Promise<ConversationRecord> {
    if (mode !== "daemon" && mode !== "pwa") throw new Error("Invalid room fanout mode");
    const eligibility = this.eligibility(room);
    if (mode === "daemon" && !eligibility.eligible) throw new Error("Room is ineligible: " + eligibility.reason);
    const prior = structuredClone(room);
    room.fanout_mode = mode;
    const manifest = await this.author(room, prior);
    room.pending_flush_event_ids = [];
    room.forward_pending_event_ids = [];
    await this.context.save(room);
    await this.send(this.traffic(room, prior, { v: 1, type: "room_manifest_upsert", manifest, ts: this.context.stamp() }));
    return structuredClone(room);
  }

  async unlimited(room: ConversationRecord, enabled: boolean): Promise<void> {
    const prior = structuredClone(room);
    room.hop_unlimited = enabled;
    const traffic = await this.prepare(room, prior);
    await this.context.save(room);
    await this.send(traffic);
  }
  async reset(room: ConversationRecord): Promise<void> {
    room.hop_count = 0;
    room.hop_paused = false;
    await this.context.save(room);
    await this.send(this.traffic(room, undefined, { v: 1, type: "room_control", conv_id: room.conv_id,
      action: "reset_hops", control_id: this.context.newId(), ts: this.context.stamp() }));
  }

  async manifest(event: RoomSyncManifestEnvelope): Promise<void> {
    const m = event.manifest;
    const current = await this.context.store.getConversation(m.conv_id);
    const apply = (prior?: ConversationRecord): ConversationRecord => ({
      ...prior, conv_id: m.conv_id, conv_kind: "group", room_title: m.title,
      members: structuredClone(m.members), fanout_mode: m.fanout_mode, manifest_rev: m.manifest_rev,
      updated_by_device: m.updated_by_device, hop_unlimited: m.hop_budget === 0, hop_budget: m.hop_budget,
      hop_count: prior?.hop_count ?? 0, hop_paused: false, forwarding_stopped: m.paused,
      muted: prior?.muted ?? false, auto_flush: prior?.auto_flush ?? false,
      pending_flush_event_ids: [], forward_pending_event_ids: [],
      created_at: prior?.created_at ?? event.ts, updated_at: event.ts,
    });
    await this.context.store.commitEvent(event.event_id, { conversation: apply(current), room_manifest: true });
    const room = await this.context.store.getConversation(m.conv_id);
    if (room) this.context.publish(room);
  }

  async event(event: RoomSyncEventEnvelope): Promise<void> {
    const current = await this.context.store.getConversation(event.conv_id);
    // A relay replay may expose an event before its manifest. Persist a
    // display-only placeholder so the cursor can advance; the later manifest
    // fills its metadata without replacing the retained message.
    const members = event.origin_host_id && (event.session_reply_id || event.role === "human") ? [{
      host_id: event.origin_host_id, session_reply_id: event.session_reply_id,
    }] : [];
    const room: ConversationRecord = current ?? {
      conv_id: event.conv_id, conv_kind: "group", room_title: "", members,
      fanout_mode: "daemon", manifest_rev: 0, updated_by_device: "",
      hop_count: 0, hop_budget: 12, hop_paused: false, muted: false, auto_flush: false,
      pending_flush_event_ids: [], forward_pending_event_ids: [], created_at: event.ts, updated_at: event.ts,
    };
    if (await this.context.store.hasSeen(event.origin_event_id)) return;
    const message: ChatMessage = {
      event_id: event.origin_event_id, origin_event_id: event.origin_event_id, conv_id: event.conv_id,
      display_only: true, role: event.role, sender_label: event.sender_label, text: event.text,
      host_id: event.origin_host_id, session_reply_id: event.session_reply_id, ts: event.ts, updated_at: event.ts,
      forwarding_stopped: event.forwarding_stopped, stop_reason: event.stop_reason,
      skipped_hosts: [...event.skipped_hosts], receipts: [],
    };
    const updated = { ...room, updated_at: Date.parse(event.ts) > Date.parse(room.updated_at) ? event.ts : room.updated_at };
    if (!await this.context.store.commitEvent(event.origin_event_id, { message, conversation: updated, append_reply: true })) return;
    const latest = await this.context.store.getConversation(room.conv_id);
    if (latest) this.context.publish(latest);
    this.context.message(message);
  }

  async gap(hostId: string): Promise<void> {
    for (const room of this.context.rooms()) {
      if (room.fanout_mode !== "daemon" || !room.members.some(m => m.host_id === hostId)) continue;
      const timeline = await this.context.store.listMessages(room.conv_id);
      const priorCount = this.gapCounts.get(room.conv_id);
      if (priorCount === timeline.length || (priorCount === undefined && timeline.at(-1)?.marker === "gap")) continue;
      const ts = new Date(Math.max(Date.parse(this.context.stamp()), (Date.parse(timeline.at(-1)?.ts ?? "") || 0) + 1)).toISOString();
      const message: ChatMessage = { event_id: this.context.newId(), conv_id: room.conv_id, role: "system",
        text: "", marker: "gap", display_only: true, host_id: hostId, ts, updated_at: ts, receipts: [] };
      if (await this.context.store.commitEvent(message.event_id, { message })) {
        this.gapCounts.set(room.conv_id, timeline.length + 1);
        this.context.message(message);
      }
    }
  }
}
