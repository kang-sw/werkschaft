import { validateDescriptors } from "./attachments-model.ts";
import { forwardDeliveryId, messageEnvelope, sanitizeAttribution } from "./forwarding.ts";
import type { HostAdapter } from "./adapters.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { AttachmentDescriptor, ChatMessage, ContactSession, ConversationRecord, HostRecord, MemberReceipt, MemberRef, ReceiptEnvelope } from "./types.ts";

interface HumanMessageContext {
  store: RemoteChatStore;
  maxHops: number;
  room(id: string): ConversationRecord;
  activeMembers(room: ConversationRecord): MemberRef[];
  canUpload(room: ConversationRecord): boolean;
  stamp(): string;
  newId(): string;
  publishRoom(room: ConversationRecord): void;
  message(message: ChatMessage): void;
  host(id: string): HostRecord | undefined;
  contact(member: MemberRef): ContactSession | undefined;
  adapter(id: string): HostAdapter | undefined;
  scheduleWave(room: ConversationRecord): Promise<void>;
}

// Human sends share the broker queue and atomically publish local echoes before
// transport delivery. Attachment descriptors follow that same message path.
export class BrokerMessages {
  private readonly context: HumanMessageContext;
  constructor(context: HumanMessageContext) { this.context = context; }

  async sendHumanMessage(convId: string, text: string, attachments?: AttachmentDescriptor[]): Promise<ChatMessage> {
    const room = this.context.room(convId);
    if (attachments?.length) { validateDescriptors(attachments); if (!this.context.canUpload(room)) throw new Error("attachment_unavailable"); }
    const recipients = this.context.activeMembers(room);
    if (recipients.length === 0) throw new Error("Conversation is read-only");
    room.hop_count = 0;
    if (room.fanout_mode !== "daemon") room.hop_budget = this.context.maxHops;
    room.hop_paused = false;
    const ts = this.context.stamp();
    const message: ChatMessage = { event_id: this.context.newId(), conv_id: convId, role: "human", text, ts, updated_at: ts,
      receipts: recipients.map((m) => ({ ...m, status: "queued", updated_at: ts })),
      ...(attachments?.length ? { attachments: structuredClone(attachments), host_id: recipients[0]!.host_id } : {}) };
    room.updated_at = ts;
    await this.context.store.commitEvent(message.event_id, { message, conversation: room, reset_hops: true });
    Object.assign(room, await this.context.store.getConversation(convId));
    this.context.publishRoom(room);
    this.context.message(message);
    for (const member of recipients) await this.sendTo(room, member, message, text, "Human");
    await this.context.scheduleWave(room);
    return message;
  }

  memberLabel(member: MemberRef): string {
    const host = this.context.host(member.host_id)?.host_name ?? member.host_id;
    return `${sanitizeAttribution(host)}/${sanitizeAttribution(this.context.contact(member)?.session_label ?? member.session_reply_id)}`;
  }

  private async sendTo(room: ConversationRecord, member: MemberRef, message: ChatMessage, text: string, sender: string): Promise<void> {
    const envelope = messageEnvelope(room, member, message, text, sender, m => this.memberLabel(m));
    if (message.attachments) envelope.attachments = message.attachments;
    try {
      const adapter = this.context.adapter(member.host_id);
      if (!adapter) throw new Error("Host unavailable");
      await adapter.send(envelope);
    } catch (error) {
      if (error instanceof Error && error.message === "Host is disconnected") this.context.adapter(member.host_id)?.reconnectNow?.();
      const receipt = message.receipts.find((r) => r.host_id === member.host_id && r.session_reply_id === member.session_reply_id);
      if (receipt) { receipt.status = "rejected"; receipt.reason = "transport_unavailable"; receipt.updated_at = this.context.stamp(); }
      await this.context.store.putMessage(message);
      this.context.message(message);
    }
  }

  async receiveReceipt(hostId: string, event: ReceiptEnvelope): Promise<boolean> {
    const message = await this.context.store.getMessage(event.orig_event_id);
    if (!message || message.conv_id !== event.conv_id) { await this.context.store.markSeen(event.event_id); return false; }
    const index = message.receipts.findIndex((r) => r.host_id === hostId && r.session_reply_id === event.session_reply_id);
    const prior = message.receipts[index];
    if (!prior) { await this.context.store.markSeen(event.event_id); return false; }
    const terminal = prior.status === "consumed_by_cli" || prior.status === "rejected";
    const receipt: MemberReceipt = terminal ? prior : { ...prior, status: event.status, reason: event.reason, updated_at: event.ts };
    message.receipts[index] = receipt;
    message.updated_at = this.context.stamp();
    // Wave receipts also update the original visible replies, excluding self-fanout.
    for (const id of message.forwarded_event_ids ?? []) {
      const source = await this.context.store.getMessage(id);
      if (!source || (source.host_id === hostId && source.session_reply_id === event.session_reply_id)) continue;
      const i = source.receipts.findIndex((r) => r.host_id === receipt.host_id && r.session_reply_id === receipt.session_reply_id);
      if (i < 0) source.receipts.push(receipt); else source.receipts[i] = receipt;
      source.updated_at = this.context.stamp();
      await this.context.store.putMessage(source);
      this.context.message(source);
    }
    if (await this.context.store.commitEvent(event.event_id, { message, completed_forward_ids: [forwardDeliveryId(event.orig_event_id, { host_id: hostId, session_reply_id: event.session_reply_id })] })) this.context.message(message);
    return true;
  }
}
