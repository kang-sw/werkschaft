// Pure decisions for the protected Desktop draft store. No storage or UI effects.
export type RecoveryProof = {
  stamp: string | null; projection: string | null; hash: string;
  deliveries: string[]; cancels: string[]; text: string; at: number;
};
export type CaptureHandoff = {
  handoff: "pending" | "done" | "retiring";
  supersedes: RecoveryProof;
  transferId?: string; transferHash?: string;
};
export function classifyCaptureRecovery(
  record: CaptureHandoff, regular: RecoveryProof, transfer: string | null,
): "restore" | "finish" | "held" | "retired" {
  if (record.handoff === "done") return "restore";
  if (record.handoff === "retiring") {
    // Absence (including an empty old autosave) never proves a transfer.
    return regular.projection !== null && !!record.transferId &&
      transfer === record.transferId && regular.hash === record.transferHash ? "retired" : "held";
  }
  const old = record.supersedes;
  return regular.projection !== null && old.projection === regular.projection &&
    old.hash === regular.hash && old.stamp === regular.stamp &&
    JSON.stringify(old.deliveries) === JSON.stringify(regular.deliveries) &&
    JSON.stringify(old.cancels) === JSON.stringify(regular.cancels) ? "finish" : "held";
}
type Capsule = {
  start: number; end: number; kind: string; key?: string; id?: string;
  payload?: { capture?: { card?: string; image?: number | null; raster?: string }; [key: string]: unknown };
  [key: string]: unknown;
};
export type CaptureDraft = {
  text?: string; capsules?: Capsule[]; refs?: { id?: string; n: number; ref: string; name?: string }[];
  lost?: number[]; [key: string]: unknown;
};
export function captureIdentity(row: Capsule): string {
  return row.key || row.id || "";
}
export function captureKeys(draft: CaptureDraft | null | undefined): string[] {
  return (draft?.capsules || []).filter(r => r.kind === "capture" && r.payload?.capture?.card === "window")
    .map(captureIdentity).filter(Boolean);
}
export function removeCaptureVersions(draft: CaptureDraft, removed: readonly string[]): CaptureDraft {
  const gone = new Set(removed);
  let text = draft.text || "", ranges = (draft.capsules || []).map(r => ({ ...r }));
  const cuts = ranges.filter(r => gone.has(captureIdentity(r))).sort((a,b) => b.start-a.start);
  for (const cut of cuts) {
    text = text.slice(0, cut.start) + text.slice(cut.end);
    ranges = ranges.filter(r => r !== cut && (r.end <= cut.start || r.start >= cut.end)).map(r =>
      r.start >= cut.end ? { ...r, start: r.start-(cut.end-cut.start), end: r.end-(cut.end-cut.start) } : r);
  }
  return { ...draft, text, capsules: ranges };
}
// A foreign version is retained as a complete snapshot when text overlaps.
// For independent insertions, carry both inline ranges with their own offsets.
export function mergeCaptureDraft(current: CaptureDraft, incoming: CaptureDraft, base: CaptureDraft | null): {
  draft: CaptureDraft; conflict: CaptureDraft | null;
} {
  const a = current.text || "", b = incoming.text || "", was = base?.text || "";
  if (a === b || a === was) return { draft: incoming, conflict: null };
  if (b === was) return { draft: { ...incoming, text: a, capsules: current.capsules }, conflict: null };
  if (!a) return { draft: incoming, conflict: null };
  if (!b) return { draft: incoming, conflict: current };
  const change = (text: string): { start: number; end: number; insert: string } => {
    let start = 0, tail = 0;
    while (start < was.length && start < text.length && was[start] === text[start]) start++;
    while (tail < was.length-start && tail < text.length-start &&
      was[was.length-1-tail] === text[text.length-1-tail]) tail++;
    return { start, end: was.length-tail, insert: text.slice(start, text.length-tail) };
  };
  const ca = change(a), cb = change(b);
  if (ca.end <= cb.start || cb.end <= ca.start) {
    const shift = ca.end <= cb.start ? ca.insert.length-(ca.end-ca.start) : 0;
    const start = cb.start+shift, end = cb.end+shift;
    const delta = cb.insert.length-(end-start);
    const ranges = (current.capsules || []).filter(r => r.end <= start || r.start >= end).map(r =>
      r.start >= end ? { ...r, start: r.start+delta, end: r.end+delta } : r);
    const keys = new Set(ranges.map(captureIdentity));
    for (const r of incoming.capsules || []) {
      if (keys.has(captureIdentity(r))) continue;
      const offset = cb.end <= ca.start ? 0 : ca.insert.length-(ca.end-ca.start);
      ranges.push({ ...r, start: r.start+offset, end: r.end+offset });
    }
    return { draft: { ...incoming, text: a.slice(0,start)+cb.insert+a.slice(end),
      capsules: ranges.sort((x,y) => x.start-y.start) }, conflict: null };
  }
  // Overlapping edits retain the complete other version. The caller pauses
  // uncertain deliveries and offers explicit recovery; it never guesses.
  return { draft: incoming, conflict: current };
}
export function exactCaptureEvidence(shared: string, at: number, messages: readonly {
  text: string; at: number; id: string;
}[]): string {
  if (!shared || shared.length > 65536) return "";
  return messages.slice(-100).find(m => m.id && m.at > at && m.text === shared)?.text || "";
}
