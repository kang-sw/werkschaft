import { moveLabel, type LabelLayoutOp } from "./rail-label-folders.ts";

export interface RailLabelSnapshot {
  label: string;
  /** null is authoritative top-level ownership. */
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
  /** Return fresh authoritative state, bypassing the caller's held DOM. */
  refresh(rid: string): Promise<RailLabelSnapshot>;
  cancelled?(): boolean;
}
export interface RailLabelTransferRequest {
  rid: string;
  /** Stored label, possibly empty; folder moves then use the reply-ID fallback. */
  label: string;
  destinationPath: string;
  isChild: boolean;
  parentRid?: string;
  /** Planner-produced detach with a faithful before/after reference. */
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
 * Caller holds rail swaps for the entire promise and serializes each RID.
 * Explicit write success is authoritative. Refresh only uncertain outcomes
 * and guarded restoration; these writes are not an atomic transaction.
 * Caller surfaces failure/unknown outcomes and reconciles before releasing an
 * unresolved hold. No reattach or hiring metadata writes are performed.
 */
export async function transferRailLabel(
  request: RailLabelTransferRequest, ports: RailLabelTransferPorts,
): Promise<RailLabelTransferResult> {
  let intended: string;
  let knownLabel = request.label;
  const result = (status: RailLabelTransferStatus, reason = "", snapshot?: RailLabelSnapshot): RailLabelTransferResult => ({
    status, reason, label: snapshot?.label ?? knownLabel, rollback: "none", ...(snapshot ? { snapshot } : {}),
  });
  try { intended = moveLabel(request.destinationPath ? request.label || request.rid : request.label, request.destinationPath, request.isChild); }
  catch { return result("invalid", "folder-path"); }
  if (Array.from(intended).length > 64 || intended.includes('"')) return result("invalid", "label");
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
  const expectedParent = request.isChild ? request.parentRid! : null;
  async function restore(status: RailLabelTransferStatus, reason: string, observed?: RailLabelSnapshot): Promise<RailLabelTransferResult> {
    const current = observed || await read();
    if (!current) return { ...result("unknown", reason), rollback: "unknown" };
    if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
    if (current.label === request.label) return { ...result(status, reason, current), rollback: "restored" };
    if (current.label !== intended) return { ...result("conflict", "label-changed", current), rollback: "conflict" };
    const answer = await write(request.label);
    if (answer.ok) {
      knownLabel = request.label;
      return { ...result(status, reason), rollback: "restored" };
    }
    if (answer.status !== 0) return { ...result("failed", reason, current), rollback: "failed" };
    const final = await read();
    if (!final) return { ...result("unknown", reason), rollback: "unknown" };
    if (final.parentRid !== expectedParent || (final.label !== intended && final.label !== request.label)) {
      return { ...result("conflict", "rollback-conflict", final), rollback: "conflict" };
    }
    return { ...result(final.label === request.label ? status : "unknown", reason, final),
      rollback: final.label === request.label ? "restored" : "unknown" };
  }

  const changed = intended !== request.label;
  if (changed) {
    const answer = await write(intended);
    if (!answer.ok) {
      if (answer.status !== 0) return result("failed", answer.reason || "label-write");
      const current = await read();
      if (!current) return result("unknown", "label-refresh");
      if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
      if (current.label !== intended) return result(current.label === request.label ? "failed" : "conflict", "label-not-confirmed", current);
    }
    knownLabel = intended;
    if (ports.cancelled?.()) return restore("cancelled", "cancelled");
    if (!request.isChild) return result("done");
  } else if (ports.cancelled?.()) return result("cancelled");

  let answer: RailWriteResult;
  try { answer = await ports.layout(op!); }
  catch { answer = { ok: false, status: 0, reason: "transport" }; }
  if (answer.ok) return result("done");
  if (answer.status !== 0) {
    return changed ? restore("failed", answer.reason || "detach-refused") : result("failed", answer.reason || "detach-refused");
  }
  const current = await read();
  if (!current) return result("unknown", "ownership-refresh");
  if (current.parentRid === null) {
    return result(current.label === intended ? "done" : "conflict", current.label === intended ? "" : "label-changed", current);
  }
  if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
  if (changed) return restore("failed", answer.reason || "detach-refused", current);
  return result(current.label === intended ? "failed" : "conflict", answer.reason || "detach-refused", current);
}
