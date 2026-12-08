/** Safari gestures and trackpad pinch must never resize the PWA shell. */
export function installZoomGuard(doc: Document) {
  const guard = (event: Event) => {
    const target = event.target as Element | null;
    if (target?.closest?.(".rc-lightbox-stage")) return;
    if (event.type !== "wheel" || (event as WheelEvent).ctrlKey) event.preventDefault();
  };
  const events = ["gesturestart", "gesturechange", "gestureend", "wheel"];
  for (const type of events) doc.addEventListener(type, guard, { passive: false });
  return () => { for (const type of events) doc.removeEventListener(type, guard); };
}
