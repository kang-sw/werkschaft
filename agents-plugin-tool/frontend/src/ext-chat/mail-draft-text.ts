export type DraftField = 'to' | 'cc' | 'bcc' | 'subject' | 'body';
export const draftFields: readonly DraftField[] = ['to', 'cc', 'bcc', 'subject', 'body'];
export const recipientFields: readonly ('to' | 'cc' | 'bcc')[] = ['to', 'cc', 'bcc'];
const isRecipients = (field: DraftField): field is 'to' | 'cc' | 'bcc' => field === 'to' || field === 'cc' || field === 'bcc';

/** Splits an address line on , ; and newlines outside quotes and angle brackets. */
export function parseRecipients(text: string): string[] {
  const out: string[] = []; let current = '', quoted = false, angle = false;
  const push = (): void => { const value = current.trim(); if (value) out.push(value); current = ''; };
  for (let i = 0; i < text.length; i++) {
    const c = text[i]!;
    if (quoted && c === '\\' && i + 1 < text.length) { current += c + text[++i]!; continue; }
    if (c === '"') quoted = !quoted;
    else if (!quoted && c === '<') angle = true;
    else if (!quoted && c === '>') angle = false;
    // A newline always ends an address, so an unclosed quote cannot swallow the rest.
    if (c === '\n' || !quoted && !angle && (c === ',' || c === ';')) { push(); quoted = angle = false; } else current += c;
  }
  push(); return out;
}

export function wireValue(field: DraftField, text: string): string | string[] { return isRecipients(field) ? parseRecipients(text) : text; }

/** Whether two field texts save to the same value. */
export function sameField(field: DraftField, a: string, b: string): boolean {
  return a === b || isRecipients(field) && JSON.stringify(parseRecipients(a)) === JSON.stringify(parseRecipients(b));
}

export function recipientChanges(before: readonly string[], after: readonly string[]): { added: string[]; removed: string[] } {
  return { added: after.filter(a => !before.includes(a)), removed: before.filter(a => !after.includes(a)) };
}

export interface DiffLine { kind: 'add' | 'del' | 'ctx'; text: string }
const diffCells = 250_000;

/** Line diff. Texts too large to align show the changed block as removed, then added. */
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = before.split('\n'), b = after.split('\n'), out: DiffLine[] = []; let start = 0, endA = a.length, endB = b.length;
  while (start < endA && start < endB && a[start] === b[start]) out.push({ kind: 'ctx', text: a[start++]! });
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }
  const rows = endA - start, cols = endB - start; let i = 0, j = 0;
  if (rows * cols <= diffCells) {
    const width = cols + 1, lcs = new Uint32Array((rows + 1) * width);
    for (let y = rows - 1; y >= 0; y--) for (let x = cols - 1; x >= 0; x--) lcs[y * width + x] = a[start + y] === b[start + x] ? lcs[(y + 1) * width + x + 1]! + 1 : Math.max(lcs[(y + 1) * width + x]!, lcs[y * width + x + 1]!);
    while (i < rows && j < cols) {
      if (a[start + i] === b[start + j]) { out.push({ kind: 'ctx', text: a[start + i]! }); i++; j++; }
      else if (lcs[(i + 1) * width + j]! >= lcs[i * width + j + 1]!) out.push({ kind: 'del', text: a[start + i++]! });
      else out.push({ kind: 'add', text: b[start + j++]! });
    }
  }
  while (i < rows) out.push({ kind: 'del', text: a[start + i++]! });
  while (j < cols) out.push({ kind: 'add', text: b[start + j++]! });
  for (let k = endA; k < a.length; k++) out.push({ kind: 'ctx', text: a[k]! });
  return out;
}
