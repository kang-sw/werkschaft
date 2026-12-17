import { transferRailLabel, type RailLabelSnapshot, type RailLabelTransferRequest, type RailWriteResult } from "./rail-label-transfer.ts";
import type { LabelLayoutOp } from "./rail-label-folders.ts";

interface Host {
  timeout: number;
  post(route: string, body: { label: string }, done: (status: number, value: { label?: string }, text: string) => void, timeout: number): void;
  layout(op: LabelLayoutOp, done: (status: number, value: { applied?: boolean; reason?: string; gen?: number }) => void): void;
  generation(gen: number): void;
  message(key: string, detail?: string): string;
  refusal(reason: string): string;
  toast(text: string): void;
  /** False means the live target disappeared and the host already reported it. */
  apply(label: string, op?: LabelLayoutOp | null): void | false;
  reconcile(html: string): void;
  retain(matches: (html: RailInput) => boolean): void;
}

type RailInput = string | {
  order: string[];
  slots: { parent: string | null }[];
  rows: Record<string, { html: string }>;
};

function snapshot(root: ParentNode, rid: string): RailLabelSnapshot {
  const row = root.querySelector<HTMLElement>(`.rs[data-rid="${CSS.escape(rid)}"]`);
  const label = row?.querySelector<HTMLElement>(".drren")?.dataset.label;
  if (!row || label === undefined || row.closest(".rended, .archived, .ended")) throw new Error("Missing active row");
  return { label, parentRid: row.closest<HTMLElement>(".rkids")?.dataset.parent ?? null };
}

function matches(input: RailInput, rid: string, label: string, parent: string | null): boolean {
  try {
    const html = typeof input === "string" ? input : input.rows[rid]!.html;
    const row = snapshot(new DOMParser().parseFromString(html, "text/html"), rid);
    const owner = typeof input === "string" ? row.parentRid : input.slots[input.order.indexOf(rid)]!.parent;
    return row.label === label && owner === parent;
  } catch { return false; }
}

// The layout generation alone cannot distinguish a held label-only update
// from the final result of a refused detach followed by restoration.
export async function commitLabelDrop(request: RailLabelTransferRequest, host: Host): Promise<void> {
  let fresh = "";
  let labelError = "", layoutError = "";
  const rid = request.source.rid;
  const result = await transferRailLabel(request, {
    writeLabel(id, label) {
      return new Promise<RailWriteResult>(resolve => {
        host.post("/s/" + encodeURIComponent(id) + "/label", { label }, (status, value, text) => {
          const ok = status >= 200 && status < 300;
          // An explicit rollback refusal leaves the pre-rollback snapshot valid.
          if (ok || !status) fresh = "";
          if (!ok) labelError = text || host.message("js.post.unreachable");
          resolve({ ok: ok && value.label === label, status: ok && value.label !== label ? 0 : status });
        }, host.timeout);
      });
    },
    layout(op) {
      fresh = "";
      return new Promise<RailWriteResult>(resolve => {
        host.layout(op, (status, value) => {
          const applied = value.applied === true;
          if (applied) host.generation(value.gen ?? 0);
          else layoutError = host.message(status ? host.refusal(value.reason ?? "") : "js.post.unreachable");
          resolve({ ok: applied, status, reason: value.reason });
        });
      });
    },
    async refresh(id) {
      const response = await window.fetch("/", {
        mode: "same-origin", credentials: "same-origin", cache: "no-store", signal: AbortSignal.timeout(host.timeout),
      });
      if (!response.ok) throw new Error("Rail refresh failed");
      const rail = new DOMParser().parseFromString(await response.text(), "text/html").getElementById("r-rail");
      if (!rail) throw new Error("Missing rail");
      const state = snapshot(rail, id);
      fresh = rail.innerHTML;
      host.generation(Number(rail.querySelector<HTMLElement>("#rlist")?.dataset.lgen) || 0);
      return state;
    },
  });
  const done = result.status === "done";
  const parent = done ? null : request.source.kind === "child" ? request.source.parentRid : null;
  if (fresh && result.snapshot) host.reconcile(fresh);
  else if (result.status === "unknown") host.retain(() => false);
  else if (done || result.rollback === "restored") {
    host.retain(input => matches(input, rid, result.label, parent));
    if (done && host.apply(result.label, request.op) === false) return;
  }
  if (result.status === "cancelled") return;
  if (result.status === "noop") {
    host.toast(host.message("js.rail.drag.unchanged", result.label || rid));
    return;
  }
  if (done) {
    host.toast(host.message("js.rail.drag.success", result.label || rid));
    return;
  }
  // Only the label endpoint returns display text. Transfer reasons include
  // internal reconciliation codes that must never be interpolated in a toast.
  const detail = labelError || host.message("js.rail.layout.retry");
  const reason = layoutError || (result.status === "invalid"
    ? host.message(host.refusal(result.reason === "source" ? "missing-source" : result.reason))
    : host.message("js.label.fail", detail));
  if (result.rollback !== "none" && result.rollback !== "restored") {
    const rollback = labelError || host.message("js.rail.layout.invalid");
    host.toast(reason + " · " + host.message("js.label.fail", "↶ " + (request.source.label || rid) + " · " + rollback));
  } else host.toast(reason);
}
