import {
  labelViolation, parseLabel,
  type LabelEffect, type LabelLayoutOp, type LabelSource, type LabelTarget,
  type LabelViolation,
} from "./rail-label-folders.ts";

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
export type RailLabelTransferRequest = Omit<LabelEffect, "op"> & { op?: LabelLayoutOp | null };
export type RailLabelTransferStatus = "done" | "noop" | "cancelled" | "invalid" | "conflict" | "failed" | "unknown";
export interface RailLabelTransferResult {
  status: RailLabelTransferStatus;
  label: string;
  reason: string;
  rollback: "none" | "restored" | "failed" | "unknown" | "conflict";
  snapshot?: RailLabelSnapshot;
}

const MAX_LABEL = 64;
const DESTINATIONS: ReadonlySet<LabelTarget["kind"]> = new Set(["row", "folder", "header", "background", "root"]);

function validDestinationPath(path: string): boolean {
  return path === "" || path.split("/").every(part => part !== "" && part.trim() === part);
}

function limitedViolation(label: string): LabelViolation | "" {
  if (Array.from(label).length > MAX_LABEL) return "too-long";
  if (label.includes('"')) return "quote";
  return "";
}

// Inherited (5068) exception: malformed flat top-level labels stay verbatim
// when prefixed with a folder, so only the new-entry length/quote limits apply.
function malformedTopLabel(label: string): boolean {
  if (label === "") return false;
  return !parseLabel(label).foldered && labelViolation(label, false, MAX_LABEL) !== "";
}

function candidateViolation(source: LabelSource, destinationPath: string, label: string): LabelViolation | "" {
  if (source.kind === "restore") return "";
  if (source.kind === "child") {
    if (destinationPath !== "") return labelViolation(label, false, MAX_LABEL);
    return limitedViolation(label);
  }
  if (malformedTopLabel(source.label)) return limitedViolation(label);
  return labelViolation(label, false, MAX_LABEL);
}

function validSource(source: LabelSource | undefined | null): source is LabelSource {
  if (!source || typeof source.rid !== "string" || source.rid === "" || typeof source.label !== "string") return false;
  if (source.kind === "top") return true;
  if (source.kind === "child") return typeof source.parentRid === "string" && source.parentRid !== "";
  if (source.kind === "restore") return typeof source.storedChild === "boolean";
  return false;
}

function expectedOpKind(source: LabelSource): "move" | "detach" {
  if (source.kind === "child") return "detach";
  if (source.kind === "restore") return source.storedChild ? "detach" : "move";
  return "move";
}

function validOp(op: LabelLayoutOp | null, source: LabelSource): boolean {
  if (op === null) return source.kind === "top";
  if (typeof op !== "object" || typeof op.rid !== "string" || op.rid !== source.rid) return false;
  if (op.op !== "move" && op.op !== "detach") return false;
  if (op.op !== expectedOpKind(source)) return false;
  if (op.before !== undefined && typeof op.before !== "string") return false;
  if (op.after !== undefined && typeof op.after !== "string") return false;
  const before = typeof op.before === "string" && op.before !== "";
  const after = typeof op.after === "string" && op.after !== "";
  if (before === after) return false;
  const ref = before ? op.before : op.after;
  return ref !== source.rid;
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
  const source = request?.source;
  const known = typeof source?.label === "string" ? source.label : "";
  let knownLabel = known;
  const result = (status: RailLabelTransferStatus, reason = "", snapshot?: RailLabelSnapshot): RailLabelTransferResult => ({
    status, reason, label: snapshot?.label ?? knownLabel, rollback: "none", ...(snapshot ? { snapshot } : {}),
  });
  if (!validSource(source) || typeof request.label !== "string") return result("invalid", "source");
  if (typeof request.destinationPath !== "string" || !validDestinationPath(request.destinationPath)) {
    return result("invalid", "folder-path");
  }
  if (!DESTINATIONS.has(request.destination)) return result("invalid", "destination");
  const violation = candidateViolation(source, request.destinationPath, request.label);
  if (violation) return result("invalid", "label");
  const op = request.op ?? null;
  if (!validOp(op, source)) {
    return result("invalid", source.kind === "child" ? "detach-position" : "position");
  }
  if (ports.cancelled?.()) return result("cancelled");
  if (request.label === source.label && !op) return result("noop");

  const rid = source.rid;
  const original = source.label;
  const intended = request.label;
  const read = async (): Promise<RailLabelSnapshot | undefined> => {
    try { return await ports.refresh(rid); } catch { return undefined; }
  };
  const write = async (label: string): Promise<RailWriteResult> => {
    try { return await ports.writeLabel(rid, label); }
    catch { return { ok: false, status: 0, reason: "transport" }; }
  };
  const expectedParent = source.kind === "child" ? source.parentRid : null;

  async function restore(status: RailLabelTransferStatus, reason: string, observed?: RailLabelSnapshot): Promise<RailLabelTransferResult> {
    const current = observed || await read();
    if (!current) return { ...result("unknown", reason), rollback: "unknown" };
    if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
    if (current.label === original) return { ...result(status, reason, current), rollback: "restored" };
    if (current.label !== intended) return { ...result("conflict", "label-changed", current), rollback: "conflict" };
    const answer = await write(original);
    if (answer.ok) {
      knownLabel = original;
      return { ...result(status, reason), rollback: "restored" };
    }
    if (answer.status !== 0) return { ...result("failed", reason, current), rollback: "failed" };
    const final = await read();
    if (!final) return { ...result("unknown", reason), rollback: "unknown" };
    if (final.parentRid !== expectedParent || (final.label !== intended && final.label !== original)) {
      return { ...result("conflict", "rollback-conflict", final), rollback: "conflict" };
    }
    return { ...result(final.label === original ? status : "unknown", reason, final),
      rollback: final.label === original ? "restored" : "unknown" };
  }

  const changed = intended !== original;
  if (changed) {
    const answer = await write(intended);
    if (!answer.ok) {
      if (answer.status !== 0) return result("failed", answer.reason || "label-write");
      const current = await read();
      if (!current) return result("unknown", "label-refresh");
      if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
      if (current.label !== intended) {
        return result(current.label === original ? "failed" : "conflict", "label-not-confirmed", current);
      }
    }
    knownLabel = intended;
    if (ports.cancelled?.()) return restore("cancelled", "cancelled");
    if (!op) return result("done");
  } else if (ports.cancelled?.()) return result("cancelled");

  if (!op) return result(changed ? "done" : "noop");
  let answer: RailWriteResult;
  try { answer = await ports.layout(op); }
  catch { answer = { ok: false, status: 0, reason: "transport" }; }
  if (answer.ok) return result("done");
  const layoutReason = answer.reason || "layout-refused";
  if (answer.status !== 0) {
    return changed ? restore("failed", layoutReason) : result("failed", layoutReason);
  }
  const current = await read();
  if (!current) return result("unknown", "ownership-refresh");

  // A top-level/restored row stays unowned before and after a move, so its
  // authoritative label and ownership cannot prove the refreshed order.
  if (op.op === "move") {
    if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
    if (current.label !== intended) return result("conflict", "label-changed", current);
    return result("unknown", "layout-unconfirmed", current);
  }
  if (current.parentRid === null) {
    return result(current.label === intended ? "done" : "conflict", current.label === intended ? "" : "label-changed", current);
  }
  if (current.parentRid !== expectedParent) return result("conflict", "ownership-changed", current);
  if (changed) return restore("failed", answer.reason || "detach-refused", current);
  return result(current.label === intended ? "failed" : "conflict", answer.reason || "detach-refused", current);
}
