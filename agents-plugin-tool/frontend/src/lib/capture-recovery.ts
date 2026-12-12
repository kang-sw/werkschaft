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
  payload?: { capture?: { card?: string; image?: number | null; raster?: string; [key: string]: unknown }; [key: string]: unknown };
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
  const cuts = ranges.filter(r => r.kind === "capture" && gone.has(captureIdentity(r))).sort((a,b) => b.start-a.start);
  for (const cut of cuts) {
    // Match the editor's remove button, including its one following separator.
    const end = cut.end + (text[cut.end] === " " ? 1 : 0), width = end-cut.start;
    text = text.slice(0, cut.start) + text.slice(end);
    ranges = ranges.filter(r => r !== cut && (r.end <= cut.start || r.start >= end)).map(r =>
      r.start >= end ? { ...r, start: r.start-width, end: r.end-width } : r);
  }
  return { ...draft, text, capsules: ranges };
}
type Edit = { start: number; end: number; insert: string[] };
const equal = (a: unknown, b: unknown): boolean => canonical(a) === canonical(b);
function canonical(value: unknown): string {
  if (value && typeof value === "object" && !Array.isArray(value)) {
    return JSON.stringify(Object.keys(value).sort().map(k => [k, canonical((value as Record<string,unknown>)[k])]));
  }
  return JSON.stringify(value);
}
function edits(base: string[], value: string[]): Edit[] {
  let start = 0, tail = 0;
  while (start < base.length && start < value.length && base[start] === value[start]) start++;
  while (tail < base.length-start && tail < value.length-start && base[base.length-1-tail] === value[value.length-1-tail]) tail++;
  const a = base.slice(start,base.length-tail), b = value.slice(start,value.length-tail);
  if (!a.length && !b.length) return [];
  // Bound memory and work. A large irreconcilable edit becomes one splice;
  // overlap is held in full by the caller, never silently guessed.
  if ((a.length+1)*(b.length+1) > 262144) return [{start,end:base.length-tail,insert:b}];
  const width = b.length+1, table = new Uint32Array((a.length+1)*width);
  for (let i=a.length-1;i>=0;i--) for (let j=b.length-1;j>=0;j--)
    table[i*width+j] = a[i] === b[j] ? 1+table[(i+1)*width+j+1]! :
      Math.max(table[(i+1)*width+j]!,table[i*width+j+1]!);
  const out: Edit[] = [];
  let i=0,j=0, edit: Edit | null = null;
  while (i<a.length || j<b.length) {
    if (i<a.length && j<b.length && a[i] === b[j]) {
      if (edit) { out.push(edit); edit=null; }
      i++;j++;
    } else {
      if (!edit) edit={start:start+i,end:start+i,insert:[]};
      if (j<b.length && (i===a.length || table[i*width+j+1]! >= table[(i+1)*width+j]!)) edit.insert.push(b[j++]!);
      else { i++;edit.end=start+i; }
    }
  }
  if (edit) out.push(edit);
  return out;
}
function mergeTokens(a: string[], b: string[], base: string[]): string[] | null {
  const first=edits(base,a), second=edits(base,b), changes=first.slice();
  for (const edit of second) {
    if (first.some(other => equal(other,edit))) continue;
    if (first.some(other =>
      Math.max(other.start,edit.start) < Math.min(other.end,edit.end) ||
      other.start < edit.start && edit.start < other.end ||
      edit.start < other.start && other.start < edit.end)) return null;
    changes.push(edit);
  }
  changes.sort((x,y) => {
    const order=x.start-y.start || x.end-y.end;
    if (order) return order;
    // A local insertion at the end of its known text precedes a foreign
    // suffix it has never seen. Two independent captures keep commit order.
    if (x.insert.some(t=>t.startsWith("capsule:")) && y.insert.some(t=>t.startsWith("capsule:"))) return 0;
    return Number(second.includes(y))-Number(second.includes(x));
  });
  const out: string[]=[];
  let cursor=0;
  for (const edit of changes) {
    for (let i=cursor;i<edit.start;i++) out.push(base[i]!);
    for (const token of edit.insert) out.push(token);
    cursor=edit.end;
  }
  for (let i=cursor;i<base.length;i++) out.push(base[i]!);
  return out;
}
function tokenized(draft: CaptureDraft): { tokens: string[]; rows: Map<string,Capsule> } {
  const tokens: string[]=[], rows=new Map<string,Capsule>();
  const text=draft.text || "";
  let cursor=0;
  for (const row of (draft.capsules || []).slice().sort((a,b) => a.start-b.start)) {
    if (row.start<cursor || row.end>text.length || row.end<=row.start) continue;
    const key=captureIdentity(row);
    if (!key) continue;
    const token="capsule:"+row.kind+":"+key;
    for (let i=cursor;i<row.start;i++) tokens.push(text[i]!);
    tokens.push(token);
    rows.set(token,row);
    cursor=row.end;
  }
  for (let i=cursor;i<text.length;i++) tokens.push(text[i]!);
  return {tokens,rows};
}
function mergeValue(a: unknown, b: unknown, base: unknown): { value: unknown; conflict: boolean } {
  if (equal(a,b) || equal(a,base)) return {value:b,conflict:false};
  if (equal(b,base)) return {value:a,conflict:false};
  if (typeof a === "string" && typeof b === "string" && typeof base === "string") {
    const merged=mergeTokens(a.split(""),b.split(""),base.split(""));
    if (merged) return {value:merged.join(""),conflict:false};
  }
  if (a && b && base && typeof a === "object" && typeof b === "object" && typeof base === "object" &&
      !Array.isArray(a) && !Array.isArray(b) && !Array.isArray(base)) {
    const aa=a as Record<string,unknown>, bb=b as Record<string,unknown>, old=base as Record<string,unknown>;
    const result: Record<string,unknown>={};
    let conflict=false;
    for (const key of new Set([...Object.keys(aa),...Object.keys(bb),...Object.keys(old)])) {
      const merged=mergeValue(aa[key],bb[key],old[key]);
      result[key]=merged.value;conflict ||= merged.conflict;
    }
    return {value:result,conflict};
  }
  return {value:b,conflict:true};
}
function mergeRow(a: Capsule, b: Capsule, base: Capsule | undefined): { row: Capsule; conflict: boolean } {
  if (!base) return {row:b,conflict:!equal(a.payload,b.payload)};
  let aa=a, bb=b, was=base;
  const removed=[a,b].find(r => r.payload?.capture?.image === null && r.payload.capture.raster === "image-removed");
  if (removed && base.payload?.capture?.image != null) {
    const withoutImage=(r: Capsule): Capsule => ({...r,payload:{...r.payload,
      capture:{...r.payload?.capture,image:null,raster:"image-removed"},captureImageId:null}});
    aa=withoutImage(a);bb=withoutImage(b);was=withoutImage(base);
  }
  const merged=mergeValue(aa.payload,bb.payload,was.payload);
  return {row:{...b,payload:merged.value as Capsule["payload"]},conflict:merged.conflict};
}
// Capsules are atomic text tokens identified by key, never by their display
// anchor. Payload edits merge independently from surrounding text and offsets.
export function mergeCaptureDraft(current: CaptureDraft, incoming: CaptureDraft, base: CaptureDraft | null): {
  draft: CaptureDraft; conflict: CaptureDraft | null;
} {
  const removed=new Set<string>();
  const currentKeys=new Set(captureKeys(current)), incomingKeys=new Set(captureKeys(incoming));
  for (const key of captureKeys(base)) if (!currentKeys.has(key) || !incomingKeys.has(key)) removed.add(key);
  const removedImages=new Set<string>();
  for (const row of [...(current.capsules || []),...(incoming.capsules || [])]) {
    if (row.payload?.capture?.image === null && row.payload.capture.raster === "image-removed" &&
        base?.capsules?.some(old=>captureIdentity(old) === captureIdentity(row) && old.payload?.capture?.image != null))
      removedImages.add(captureIdentity(row));
  }
  const omitImages=(draft: CaptureDraft): CaptureDraft => ({...draft,capsules:(draft.capsules || []).map(row=>
    removedImages.has(captureIdentity(row)) ? {...row,payload:{...row.payload,captureImageId:null,
      capture:{...row.payload?.capture,image:null,raster:"image-removed"}}} : row)});
  if (removedImages.size) {
    current=omitImages(current);incoming=omitImages(incoming);if (base) base=omitImages(base);
  }
  const a=tokenized(removeCaptureVersions(current,[...removed]));
  const b=tokenized(removeCaptureVersions(incoming,[...removed]));
  const old=tokenized(removeCaptureVersions(base || {},[...removed]));
  const tokens=mergeTokens(a.tokens,b.tokens,old.tokens);
  const fallback={draft:removeCaptureVersions(incoming,[...removed]),conflict:removeCaptureVersions(current,[...removed])};
  if (!tokens) return fallback;
  let text="", conflict=false;
  const capsules: Capsule[]=[];
  for (const token of tokens) {
    const ar=a.rows.get(token), br=b.rows.get(token);
    let row=br || ar;
    if (!row) { text+=token;continue; }
    if (ar && br) {
      const merged=mergeRow(ar,br,old.rows.get(token));row=merged.row;conflict ||= merged.conflict;
    }
    const anchor=(typeof row.payload?.anchor === "string" ? row.payload.anchor :
      (br ? incoming : current).text?.slice(row.start,row.end)) || "";
    capsules.push({...row,start:text.length,end:text.length+anchor.length});
    text+=anchor;
  }
  if (conflict) return fallback;
  return {draft:{...incoming,text,capsules},conflict:null};
}
export function exactCaptureEvidence(shared: string, at: number, messages: readonly {
  text: string; at: number; id: string;
}[]): string {
  if (!shared || shared.length > 65536) return "";
  return messages.slice(-100).find(m => m.id && m.at > at && m.text === shared)?.text || "";
}
