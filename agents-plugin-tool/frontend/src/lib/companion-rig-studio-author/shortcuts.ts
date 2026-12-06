/** Match the classic playback shortcut guard, including interactive ancestors. */
export function canUseStudioShortcut(event: KeyboardEvent, doc: Document): boolean {
  if (event.defaultPrevented || event.repeat || event.ctrlKey || event.metaKey || event.altKey) return false;
  const target = event.target as HTMLElement | null;
  if (target?.closest?.("button, a, summary, input, textarea, select, [role='button'], [role='tab'], [role='link'], [role='checkbox'], [role='switch'], [role='slider'], [contenteditable]")) return false;
  return !studioOverlayOpen(doc);
}

/** Visible modal overlays own keyboard input before Studio shortcuts. */
export function studioOverlayOpen(doc: Document): boolean {
  const modals = doc.querySelectorAll?.(".rs-modal-scrim:not([hidden]), dialog[open], [aria-modal='true']:not([hidden])");
  return Array.from(modals ?? []).some(modal => !modal.closest("[hidden]") && modal.getAttribute("aria-hidden") !== "true");
}
