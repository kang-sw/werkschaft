import type { HostAdapter } from "./adapters.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { ChatMessage, ConversationRecord, MemberRef, MessageEnvelope } from "./types.ts";

/** Keep the finite-room preference separate from Unlimited HOP's forced value. */
export function setUnlimitedForwarding(room: ConversationRecord, enabled: boolean): void {
  if (enabled && !room.hop_unlimited) room.auto_flush_preference = room.auto_flush;
  if (!enabled && room.hop_unlimited) {
    // Older unlimited rooms have no saved preference: return to manual confirmation.
    room.auto_flush = room.auto_flush_preference ?? false;
    delete room.auto_flush_preference;
  }
  room.hop_unlimited = enabled;
  if (enabled) { room.auto_flush = true; room.hop_paused = false; }
  else room.hop_paused = room.hop_count >= room.hop_budget;
}
export function setAutoFlushPreference(room: ConversationRecord, enabled: boolean): void {
  if (room.hop_unlimited) room.auto_flush_preference = enabled;
  room.auto_flush = !!room.hop_unlimited || enabled;
}

export interface ForwardDelivery {
  id: string;
  conv_id: string;
  member: MemberRef;
  envelope: MessageEnvelope;
  state: "pending" | "sent";
}
export function forwardDeliveryId(eventId: string, member: MemberRef): string {
  return JSON.stringify(["forward", eventId, member.host_id, member.session_reply_id]);
}
// Attribution is plain single-line data, including when labels contain delimiters.
export function sanitizeAttribution(value: string): string {
  return value.replace(/[\[\]|\r\n\u0000-\u001f\u007f\u2028\u2029]/g, " ").replace(/\s+/g, " ").trim().slice(0, 200);
}
export function messageEnvelope(room: ConversationRecord, member: MemberRef, message: ChatMessage, text: string, sender: string, label: (member: MemberRef) => string): MessageEnvelope {
  return { v: 1, type: "message", event_id: message.event_id, conv_id: room.conv_id,
    conv_kind: room.conv_kind, session_reply_id: member.session_reply_id, room_title: sanitizeAttribution(room.room_title),
    sender, members: room.members.map(label).join(", "), text, ts: message.ts };
}
export function forwardDeliveries(room: ConversationRecord, message: ChatMessage, replies: ChatMessage[], members: MemberRef[], label: (member: MemberRef) => string): ForwardDelivery[] {
  return members.map(member => {
    const others = replies.filter(m => m.host_id !== member.host_id || m.session_reply_id !== member.session_reply_id);
    const author = (m: ChatMessage) => label({ host_id: m.host_id ?? "", session_reply_id: m.session_reply_id ?? "" });
    const digest = others.map(m => `[Group: ${sanitizeAttribution(room.room_title)} | From: ${author(m)}]\n${m.text}`).join("\n\n");
    return { id: forwardDeliveryId(message.event_id, member), conv_id: room.conv_id, member,
      envelope: messageEnvelope(room, member, message, digest, others.map(author).join(", "), label), state: "pending" };
  });
}

/** A socket write is not delivery: retain each recipient until its durable receipt. */
export async function retryForwardDeliveries(store: RemoteChatStore, context: {
  room(id: string): ConversationRecord | undefined;
  eligible(room: ConversationRecord, member: MemberRef): boolean | undefined;
  adapter(hostId: string): HostAdapter | undefined;
  stopped(id: string): boolean;
  closed(): boolean;
}): Promise<boolean> {
  for (const delivery of await store.listForwardDeliveries()) {
    if (context.closed()) return false;
    const room = await store.getConversation(delivery.conv_id) ?? context.room(delivery.conv_id);
    const eligible = room && context.eligible(room, delivery.member);
    if (!room || room.fanout_mode === "daemon" || room.forwarding_stopped || context.stopped(delivery.conv_id) || room.muted || eligible === false) {
      await store.deleteForwardDelivery(delivery.id); continue;
    }
    if (eligible === undefined) continue;
    const adapter = context.adapter(delivery.member.host_id);
    if (!adapter || (adapter.connectionState !== undefined && adapter.connectionState !== "connected")) continue;
    // Stop can arrive while an earlier recipient's send is awaiting transport.
    if (context.stopped(room.conv_id) || context.closed()) continue;
    try {
      await adapter.send(delivery.envelope);
      await store.putForwardDelivery({ ...delivery, state: "sent" });
    } catch {
      adapter.reconnectNow?.();
    }
  }
  return !context.closed() && (await store.listForwardDeliveries()).length > 0;
}
