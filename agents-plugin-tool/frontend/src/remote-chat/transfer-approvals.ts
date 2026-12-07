import type { RemoteChatStore } from "./storage.ts";
import type { DeviceEnvelope, TransferApprovalRecord, TransferApprovalRequestEnvelope, TransferApprovalStatusEnvelope } from "./types.ts";

const retention = 7 * 24 * 60 * 60 * 1000;
export function transferRecordID(hostId: string, transferId: string): string { return "transfer:" + hostId + ":" + transferId; }
export function terminalTransfer(status: TransferApprovalRecord["status"]): boolean {
  return status !== "pending_approval" && status !== "approved";
}
interface ApprovalOptions {
  store: RemoteChatStore;
  send(hostId: string, envelope: DeviceEnvelope): Promise<void>;
  now?: () => number;
}
/** Memory-first cards, backed by namespaced rows in the existing vapid store. */
export class TransferApprovals {
  readonly ready: Promise<void>;
  private readonly options: ApprovalOptions;
  private readonly rows = new Map<string, TransferApprovalRecord>();
  private readonly listeners = new Set<() => void>();
  private tail: Promise<unknown> = Promise.resolve();
  private closed = false;
  constructor(options: ApprovalOptions) {
    this.options = options;
    this.ready = this.restore();
  }
  private now(): number { return this.options.now?.() ?? Date.now(); }
  private async restore(): Promise<void> {
    for (const row of await this.options.store.listTransferApprovals()) {
      delete row.deciding; this.rows.set(row.id, row);
    }
    await this.prune();
  }
  private queue<T>(operation: () => Promise<T>): Promise<T> {
    const pending = this.tail.then(async () => { await this.ready; return operation(); });
    this.tail = pending.catch(() => {}); return pending;
  }
  private changed(): void {
    if (this.closed) return;
    for (const listener of this.listeners) { try { listener(); } catch { /* View observers cannot break ACK persistence. */ } }
  }
  list(hostId?: string): TransferApprovalRecord[] {
    return structuredClone([...this.rows.values()].filter(r => hostId === undefined || r.host_id === hostId)
      .sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at)));
  }
  subscribe(listener: () => void): () => void { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; }
  private async save(row: TransferApprovalRecord): Promise<void> {
    const durable = structuredClone(row); delete durable.deciding;
    await this.options.store.putTransferApproval(durable);
    this.rows.set(row.id, structuredClone(row)); this.changed();
  }
  private async prune(): Promise<void> {
    let removed = false;
    for (const row of this.rows.values()) {
      const expires = Date.parse(row.request?.expires_at ?? row.updated_at);
      const cutoff = terminalTransfer(row.status) ? Date.parse(row.updated_at) : expires;
      if (Number.isFinite(cutoff) && cutoff + retention < this.now()) {
        await this.options.store.deleteTransferApproval(row.id); this.rows.delete(row.id); removed = true;
      }
    }
    if (removed) this.changed();
  }
  receive(hostId: string, event: TransferApprovalRequestEnvelope | TransferApprovalStatusEnvelope): Promise<void> {
    return this.queue(async () => {
      const id = transferRecordID(hostId, event.transfer_id), prior = this.rows.get(id);
      if (event.type === "transfer_approval_request") {
        // A replayed request fills metadata but never resurrects a resolved card.
        await this.save({ id, host_id: hostId, transfer_id: event.transfer_id, status: "pending_approval", decided_by: "", reason: "", skipped: [],
          updated_at: event.ts, ...prior, request: structuredClone(event) });
      } else {
        const stale = prior && (Date.parse(event.ts) < Date.parse(prior.updated_at)
          || terminalTransfer(prior.status) && !terminalTransfer(event.status)
          || prior.status === "approved" && event.status === "pending_approval");
        if (!stale) await this.save({ ...prior, deciding: undefined, id, host_id: hostId, transfer_id: event.transfer_id,
          status: event.status, decided_by: event.decided_by, reason: event.reason, skipped: structuredClone(event.skipped), updated_at: event.ts });
      }
      await this.prune();
    });
  }
  decide(hostId: string, transferId: string, decision: "approve" | "deny"): Promise<void> {
    return this.queue(async () => {
      if (decision !== "approve" && decision !== "deny") throw new Error("Invalid transfer decision");
      const row = this.rows.get(transferRecordID(hostId, transferId)), request = row?.request;
      if (!row || !request || row.status !== "pending_approval" || row.deciding || Date.parse(request.expires_at) <= this.now()) throw new Error("transfer_not_pending");
      row.deciding = true; this.changed();
      try {
        await this.options.send(hostId, { v: 1, type: "transfer_approval_decision", transfer_id: transferId, decision,
          sha256: request.attachments.map(a => a.sha256),
          recipients: request.recipients.map(r => ({ host_id: r.host_id, session_reply_id: r.session_reply_id })),
          ts: new Date(this.now()).toISOString() });
      } catch (error) { delete row.deciding; this.changed(); throw error; }
    });
  }
  destroy(): void { this.closed = true; this.listeners.clear(); }
}
