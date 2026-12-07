import { setAutoFlushPreference, setUnlimitedForwarding } from "./forwarding.ts";
import type { RoomSync } from "./room-sync.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { ConversationRecord, FanoutMode, MemberRef } from "./types.ts";

function sameMember(a: MemberRef, b: MemberRef): boolean {
  return a.host_id === b.host_id && a.session_reply_id === b.session_reply_id;
}

/** Local edits operate on persisted rooms; a tab's view is never a write base. */
export class BrokerRoomWrites {
  private readonly store: RemoteChatStore;
  private readonly sync: RoomSync;
  private readonly stamp: () => string;
  private readonly publish: (room: ConversationRecord) => void;
  private readonly onPending: () => void;
  constructor(store: RemoteChatStore, sync: RoomSync, stamp: () => string,
    publish: (room: ConversationRecord) => void, onPending: () => void = () => {}) {
    this.store = store; this.sync = sync; this.stamp = stamp; this.publish = publish; this.onPending = onPending;
  }

  async update(id: string, mutate: (room: ConversationRecord) => void,
    initial?: ConversationRecord, mode?: FanoutMode, reset = false): Promise<ConversationRecord> {
    let hasTraffic = false;
    const committed = await this.store.updateConversation(id, current => {
      const room = structuredClone(current ?? initial);
      if (!room) throw new Error("Unknown conversation");
      mutate(room);
      // Manifest authorship and pending queue persistence share the same
      // transaction as the edit, before local authority publishes to UI.
      let traffic = mode === undefined ? this.sync.prepare(room, current) : this.sync.changeMode(room, current, mode);
      if (reset && room.fanout_mode === "daemon") traffic = this.sync.resetTraffic(room);
      if (traffic) { this.sync.enqueue(room, traffic); hasTraffic = true; }
      room.updated_at = this.stamp();
      return room;
    });
    if (!committed) throw new Error("Unknown conversation");
    this.publish(committed);
    if (hasTraffic && await this.sync.flushConversation(id)) this.onPending();
    return committed;
  }

  members(id: string, members: MemberRef[], remove = false): Promise<ConversationRecord> {
    return this.update(id, room => {
      if (remove) room.members = room.members.filter(m => !members.some(other => sameMember(m, other)));
      else for (const member of members) if (!room.members.some(m => sameMember(m, member))) room.members.push({ ...member });
      if (!room.members.length) throw new Error("Cannot remove the last member");
      room.conv_kind = room.members.length > 1 || room.fanout_mode === "daemon" ? "group" : "dm";
    });
  }

  autoFlush(id: string, enabled: boolean): Promise<ConversationRecord> {
    return this.update(id, room => { if (room.fanout_mode !== "daemon") setAutoFlushPreference(room, enabled); });
  }

  unlimited(id: string, enabled: boolean): Promise<ConversationRecord> {
    return this.update(id, room => {
      if (room.conv_kind !== "group") return;
      if (room.fanout_mode === "daemon") {
        room.hop_unlimited = enabled;
        if (enabled) room.hop_paused = false;
      } else setUnlimitedForwarding(room, enabled);
    });
  }

  continue(id: string, delta: number): Promise<ConversationRecord> {
    return this.update(id, room => {
      if (room.fanout_mode === "daemon") room.hop_count = 0;
      else {
        if (!Number.isSafeInteger(delta) || delta <= 0) throw new Error("Hop extension must be positive");
        room.hop_budget += delta;
      }
      room.hop_paused = false;
    }, undefined, undefined, true);
  }
}
