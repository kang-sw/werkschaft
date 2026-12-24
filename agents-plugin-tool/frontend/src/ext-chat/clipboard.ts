/** Copies source text, including in hosts where the clipboard API is unavailable. */
export async function copyText(text: string): Promise<boolean> {
  try { await navigator.clipboard.writeText(text); return true; } catch { /* The desktop host may only support the selection API. */ }
  const focus = document.activeElement as HTMLElement | null, selection = document.getSelection(), ranges: Range[] = [];
  if (selection) for (let i = 0; i < selection.rangeCount; i++) ranges.push(selection.getRangeAt(i).cloneRange());
  const input = focus instanceof HTMLInputElement || focus instanceof HTMLTextAreaElement ? focus : null;
  const start = input?.selectionStart, end = input?.selectionEnd, direction = input?.selectionDirection;
  const area = document.createElement('textarea');
  try {
    area.value = text; area.tabIndex = -1; area.setAttribute('aria-hidden', 'true');
    area.style.cssText = 'position:fixed;inset:0 auto auto 0;opacity:0;pointer-events:none';
    document.body.append(area); area.select(); return document.execCommand('copy') === true;
  } catch { return false; } finally {
    area.remove(); focus?.focus({ preventScroll: true });
    if (input && start != null && end != null) input.setSelectionRange(start, end, direction || undefined);
    if (selection) { selection.removeAllRanges(); for (const range of ranges) selection.addRange(range); }
  }
}
