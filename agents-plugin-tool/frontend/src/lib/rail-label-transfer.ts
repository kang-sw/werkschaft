import { moveLabel, type LabelLayoutOp } from "./rail-label-folders.ts";

export interface RailLabelSnapshot {
  label: string;
  /** null means authoritative top-level ownership, not an unavailable snapshot. */
  parentRid: string | null;
}
export interface RailWriteResult {
  ok: boolean;
  /** 0 means unknown outcome, including a thrown transport error. */
  status: number;
  reason?: string;
}
export interface RailLabelTransferPorts {
  writeLabel(rid: string, label: string): Promise<RailWriteResult>;
  layout(op: LabelLayoutOp): Promise<RailWriteResult>;
  /** Must bypass the held DOM and return fresh authoritative label AND ownership. */
  refresh(rid: string): Promise<RailLabelSnapshot>;
  cancelled?(): boolean;
}
export interface RailLabelTransferRequest {
  rid: string;
  label: string;
  destinationPath: string;
  isChild: boolean;
  /** Required for children. Protects against detaching a concurrently moved child. */
  parentRid?: string;
  /** Planner-produced detach, with a faithful before/after reference. */
  placement?: LabelLayoutOp | null;
}
export type RailLabelTransferStatus = "done" | "noop" | "cancelled" | "invalid" | "conflict" | "failed" | "unknown";
export interface RailLabelTransferResult {
  status: RailLabelTransferStatus;
  label: string;
  reason: string;
  rollback: "none" | "restored" | "failed" | "unknown" | "conflict";
  snapshot?: RailLabelSnapshot;
}

/**
 * Caller holds rail swaps before invoking and through this promise, including
 * authoritative refresh and restoration. No reattach or entitlement changes.
 * These two writes are not atomic; failures and uncertain rollback are returned.
 * Caller serializes transfers for a RID and surfaces every non-success result.
 */
export async function transferRailLabel(
  request: RailLabelTransferRequest, ports: RailLabelTransferPorts,
): Promise<RailLabelTransferResult> {
  let intended: string;
  const result = (status: RailLabelTransferStatus, reason = "", snapshot?: RailLabelSnapshot): RailLabelTransferResult => ({
    status, reason, label: snapshot?.label ?? request.label, rollback: "none", ...(snapshot ? { snapshot } : {}),
  });
  try { intended = moveLabel(request.label, request.destinationPath, request.isChild); }
  catch { return result("invalid", "folder-path"); }
  if (Array.from(intended).length > 64 || !intended || intended.includes('"')) return result("invalid", "label");
  const op = request.placement;
  if (request.isChild && (!request.parentRid || !op || op.op !== "detach" || op.rid !== request.rid ||
      (!op.before && !op.after) || (op.before && op.after) || op.before === request.rid || op.after === request.rid)) {
    return result("invalid", "detach-position");
  }
  if (ports.cancelled?.()) return result("cancelled");
  if (!request.isChild && intended === request.label) return result("noop");
  const read = async (): Promise<RailLabelSnapshot | undefined> => {
    try { return await ports.refresh(request.rid); } catch { return undefined; }
  };
  const write = async (label: string): Promise<RailWriteResult> => {
    try { return await ports.writeLabel(request.rid, label); }
    catch { return { ok: false, status: 0, reason: "transport" }; }
  };
  const original = await read();
  if (!original) return result("unknown", "initial-refresh");
  const expectedParent = request.isChild ? request.parentRid! : null;
  if (original.label !== request.label || original.parentRid !== expectedParent) return result("conflict", "source-changed", original);
  if (ports.cancelled?.()) return result("cancelled", "", original);

  // Restoration is conditional on both original ownership and our label still
  // being present. A concurrent value is evidence to stop, never to overwrite.
  async function restore(status: RailLabelTransferStatus, reason: string): Promise<RailLabelTransferResult> {
    const current = await read();
    if (!current) return { ...result("unknown", reason), rollback: "unknown" };
    if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
    if (current.label === request.label) return { ...result(status, reason, current), rollback: "restored" };
    if (current.label !== intended) return { ...result("conflict", "label-changed", current), rollback: "conflict" };
    const answer = await write(request.label);
    const final = await read();
    if (!final) return { ...result("unknown", reason), rollback: "unknown" };
    if (final.parentRid !== expectedParent || (final.label !== intended && final.label !== request.label)) {
      return { ...result("conflict", "rollback-conflict", final), rollback: "conflict" };
    }
    if (final.label === request.label) return { ...result(status, reason, final), rollback: "restored" };
    return { ...result(answer.status === 0 ? "unknown" : "failed", reason, final), rollback: answer.status === 0 ? "unknown" : "failed" };
  }

  const changed = intended !== request.label;
  if (changed) {
    const answer = await write(intended);
    if (!answer.ok && answer.status !== 0) return result("failed", answer.reason || "label-write", original);
    const current = await read();
    if (!current) return result("unknown", "label-refresh");
    if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
    if (current.label !== intended) {
      return result(current.label === request.label ? "failed" : "conflict", "label-not-confirmed", current);
    }
    if (ports.cancelled?.()) return restore("cancelled", "cancelled");
    if (!request.isChild) return result("done", "", current);
  } else if (ports.cancelled?.()) return result("cancelled", "", original);

  // Refresh again immediately before detach: the label write may have raced
  // another client moving this ownership unit.
  const before = await read();
  if (!before) return result("unknown", "detach-refresh");
  if (before.parentRid !== expectedParent || before.label !== intended) return result("conflict", "source-changed", before);
  if (ports.cancelled?.()) return changed ? restore("cancelled", "cancelled") : result("cancelled", "", before);
  let answer: RailWriteResult;
  try { answer = await ports.layout(op!); }
  catch { answer = { ok: false, status: 0, reason: "transport" }; }
  const current = await read();
  if (!current) return result("unknown", "ownership-refresh");
  if (current.parentRid === null) {
    // Even a transport failure may have applied; never restore a detached label.
    if (current.label !== intended) return result("conflict", "label-changed", current);
    return answer.ok || answer.status === 0
      ? result("done", "", current)
      : result("conflict", "ownership-changed", current);
  }
  if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
  if (answer.ok) return result("conflict", "detach-not-observed", current);
  if (changed) return restore("failed", answer.reason || "detach-refused");
  return result("failed", answer.reason || "detach-refused", current);
}
