type Point = { x: number; y: number };
/** Transforms are relative to the centered, CSS-fitted image. */
export function lightboxGestures(stage: HTMLElement, img: HTMLImageElement, changed: (actual: boolean) => void) {
  let scale = 1, tx = 0, ty = 0, moved = false, tap = 0, touchClick = false, startedOnImg = false;
  const pointers = new Map<number, Point>();
  const disposers: (() => void)[] = [];
  function on(type: string, listener: EventListener) {
    stage.addEventListener(type, listener, { passive: false });
    disposers.push(() => stage.removeEventListener(type, listener));
  }
  function apply() {
    if (scale === 1) tx = ty = 0;
    else {
      const limitX = Math.max(0, ((img.offsetWidth || stage.clientWidth) * scale - stage.clientWidth) / 2);
      const limitY = Math.max(0, ((img.offsetHeight || stage.clientHeight) * scale - stage.clientHeight) / 2);
      tx = Math.max(-limitX, Math.min(limitX, tx)); ty = Math.max(-limitY, Math.min(limitY, ty));
    }
    img.style.transform = `translate(${tx}px, ${ty}px) scale(${scale})`;
    changed(scale > 1);
  }
  function local(p: Point): Point {
    const r = stage.getBoundingClientRect();
    return { x: p.x - r.left - r.width / 2, y: p.y - r.top - r.height / 2 };
  }
  function actualScale() {
    // offset dimensions stay fitted under transforms; cap extreme native ratios at 64x.
    const ratio = Math.max(img.naturalWidth / img.offsetWidth, img.naturalHeight / img.offsetHeight);
    return Number.isFinite(ratio) && ratio > 0 ? Math.max(1, Math.min(64, ratio)) : 2;
  }
  function capture(id: number) {
    try { stage.setPointerCapture(id); } catch { /* Synthetic or cancelled pointer. */ }
  }
  function zoom(next: number, from: Point, to = from) {
    next = Math.max(1, Math.min(Math.max(5, actualScale()), next));
    tx = to.x - (from.x - tx) * next / scale;
    ty = to.y - (from.y - ty) * next / scale;
    scale = next; apply();
  }
  function toggle() { scale = scale > 1 ? 1 : actualScale(); tx = ty = 0; apply(); }
  on("pointerdown", (raw) => {
    const e = raw as PointerEvent;
    if (img.hidden || e.button > 0) return;
    if (!pointers.size) { moved = false; touchClick = e.pointerType === "touch"; startedOnImg = e.target === img; }
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.size > 1) { moved = true; tap = 0; for (const id of pointers.keys()) capture(id); }
  });
  on("pointermove", (raw) => {
    const e = raw as PointerEvent, old = pointers.get(e.pointerId);
    if (!old) return;
    const before = [...pointers.values()];
    const next = { x: e.clientX, y: e.clientY };
    if (pointers.size === 1 && !moved && Math.hypot(next.x - old.x, next.y - old.y) < 4) return;
    pointers.set(e.pointerId, next);
    if (pointers.size >= 2) {
      const after = [...pointers.values()];
      const midpoint = (a: Point, b: Point) => local({ x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 });
      const distance = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y);
      zoom(scale * distance(after[0]!, after[1]!) / Math.max(1, distance(before[0]!, before[1]!)),
        midpoint(before[0]!, before[1]!), midpoint(after[0]!, after[1]!));
      moved = true;
    } else {
      moved = true; tap = 0;
      if (scale > 1) { capture(e.pointerId); tx += next.x - old.x; ty += next.y - old.y; apply(); }
    }
  });
  const release: EventListener = (raw) => {
    const e = raw as PointerEvent;
    // Transferring implicit capture from the image bubbles its capture loss here.
    if (e.type === "lostpointercapture" && e.target !== stage) return;
    if (!pointers.has(e.pointerId)) return;
    pointers.delete(e.pointerId);
    if (e.type !== "pointerup") { moved = true; tap = 0; }
    if (!pointers.size && !moved && e.pointerType === "touch" && startedOnImg) {
      if (tap && e.timeStamp - tap < 350) { toggle(); tap = 0; }
      else tap = e.timeStamp;
    }
    try { if (stage.hasPointerCapture?.(e.pointerId)) stage.releasePointerCapture(e.pointerId); } catch { /* Already released. */ }
  };
  for (const type of ["pointerup", "pointercancel", "lostpointercapture"]) on(type, release);
  on("wheel", (raw) => {
    const e = raw as WheelEvent; e.preventDefault();
    if (img.hidden) return;
    const dy = e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? stage.clientHeight : 1);
    zoom(scale * Math.exp(-dy * (e.ctrlKey ? .01 : .002)), local({ x: e.clientX, y: e.clientY }));
  });
  for (const type of ["gesturestart", "gesturechange", "gestureend", "dragstart"]) on(type, e => e.preventDefault());
  // Keep the existing single-click toggle for mouse/keyboard. Touch uses double tap.
  on("click", (raw) => {
    const e = raw as PointerEvent;
    if (moved || startedOnImg && (touchClick || e.pointerType === "touch")) { e.preventDefault(); e.stopImmediatePropagation(); return; }
  });
  const imageClick = (e: MouseEvent) => {
    if (!moved && !touchClick && (e as PointerEvent).pointerType !== "touch" && (e.detail ?? 0) < 2) toggle();
  };
  img.addEventListener("click", imageClick);
  disposers.push(() => img.removeEventListener("click", imageClick));
  on("dblclick", e => { e.preventDefault(); }); // The first click already toggled.
  apply();
  return {
    toggle,
    reset() { scale = 1; tx = ty = 0; pointers.clear(); tap = 0; moved = touchClick = startedOnImg = false; apply(); },
    destroy() { for (const dispose of disposers) dispose(); pointers.clear(); scale = 1; tx = ty = 0; apply(); },
  };
}
