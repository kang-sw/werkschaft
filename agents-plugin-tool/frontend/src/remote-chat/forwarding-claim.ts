import { forwardDeliveries } from "./forwarding.ts";
import type { RemoteChatStore, EventPatch } from "./storage.ts";
import type { ChatMessage, ConversationRecord, MemberRef } from "./types.ts";

/** Build only from the current persisted room, inside the store's atomic claim. */
export function claimForwardWave(store: RemoteChatStore, convId: string, candidates: ChatMessage[], ts: string,
  newId: () => string, eligible: (room: ConversationRecord, member: MemberRef) => boolean,
  label: (member: MemberRef) => string): Promise<EventPatch | undefined> {
  return store.updateForwarding(convId, room => {
    if (room.muted || room.hop_paused || room.forwarding_stopped ||
      (!room.hop_unlimited && room.hop_count >= room.hop_budget)) return;
    const pending = new Set([...(room.forward_pending_event_ids ?? []), ...room.pending_flush_event_ids]);
    const replies = candidates.filter(reply => pending.has(reply.event_id));
    if (!replies.length) return;
    const events = new Set(replies.map(reply => reply.event_id));
    const recipients = room.members.filter(member => eligible(room, member) &&
      replies.some(reply => reply.host_id !== member.host_id || reply.session_reply_id !== member.session_reply_id));
    room.pending_flush_event_ids = room.pending_flush_event_ids.filter(id => !events.has(id));
    room.forward_pending_event_ids = room.forward_pending_event_ids?.filter(id => !events.has(id));
    room.updated_at = ts;
    if (!recipients.length) return { conversation: room };
    const message: ChatMessage = { event_id: newId(), conv_id: convId, role: "forward", text: "", ts, updated_at: ts,
      forwarded_event_ids: replies.map(reply => reply.event_id),
      receipts: recipients.map(member => ({ ...member, status: "queued", updated_at: ts })) };
    room.hop_count++;
    room.hop_paused = !room.hop_unlimited && room.hop_count >= room.hop_budget;
    return { conversation: room, message, forward_deliveries: forwardDeliveries(room, message, replies, recipients, label) };
  });
}
