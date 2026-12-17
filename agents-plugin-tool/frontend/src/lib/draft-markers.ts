import type { CaptureDraft } from "./capture-recovery.ts";

type Span = { start: number; end: number };
type MarkerDraft = CaptureDraft & {
  sel?: number[];
  mentions?: (Span & { text?: string; [key: string]: unknown })[];
};
type VisitMarker = (mark: string, digits: string, at: number) => string;

/**
 * Scan the complete draft so attachment tags stay opaque. The scanner visits
 * visible markers in order, with UTF-16 offsets in the original text.
 */
export function renumberDraftMarkers(
  draft: MarkerDraft,
  scan: (text: string, visit: VisitMarker) => string,
  replace: (mark: string, n: number) => string,
): MarkerDraft {
  const changes: (Span & { width: number })[] = [];
  const capsules = draft.capsules ?? [];
  let index = 0;
  const text = scan(draft.text ?? "", (mark, digits, at) => {
    let range = capsules[index];
    while (range && range.end <= at) range = capsules[++index];
    if (range?.kind === "capture" && range.start <= at) return mark;

    const value = replace(mark, Number(digits));
    if (value !== mark) changes.push({ start: at, end: at + mark.length, width: value.length });
    return value;
  });
  if (!changes.length) return draft;

  function offset(pos: number): number {
    let shift = 0;
    for (const { start, end, width } of changes) {
      if (pos <= start) break;
      if (pos < end) return start + shift + Math.min(pos - start, width);
      shift += width - (end - start);
    }
    return pos + shift;
  }

  function move({ start, end }: Span): Span {
    return { start: offset(start), end: offset(end) };
  }

  return {
    ...draft,
    text,
    sel: Array.isArray(draft.sel) ? draft.sel.map(offset) : [text.length, text.length],
    mentions: (draft.mentions ?? []).map(mention => {
      const { start, end } = move(mention);
      return { ...mention, start, end, text: text.slice(start, end) };
    }),
    capsules: capsules.map(range => {
      const moved = { ...range, ...move(range) };
      if (range.kind !== "capture" && range.payload) {
        moved.payload = { ...range.payload, anchor: text.slice(moved.start, moved.end) };
      }
      return moved;
    }),
  };
}
