// Snap only rendered offsets; camera state keeps its full logical precision.
export function cameraTransform(tx: number, ty: number, scale: number, dpr: number): string {
  const ratio = dpr || 1;
  const snap = (value: number) => Math.round(value * ratio) / ratio;
  // A 3D translation forces a composited SVG bitmap that may survive zoom.
  return `translate(${snap(tx)}px, ${snap(ty)}px) scale(${scale})`;
}

export function settleCamera(world: HTMLElement, target: EventTarget | null, property: string): void {
  if (target === world && property === "transform") world.classList.remove("wsv-cam-anim");
}

export function cleanPreviewRasterHints(root: HTMLElement): void {
  for (const el of [root, ...root.querySelectorAll<HTMLElement | SVGElement>("*")]) {
    el.style.removeProperty("will-change");
    el.classList.remove("wsv-cam-anim");
  }
}
