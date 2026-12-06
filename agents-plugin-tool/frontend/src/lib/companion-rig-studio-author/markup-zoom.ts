export interface MarkupView { s: number; x: number; y: number }
export interface MarkupBounds { sheet: number; width: number; height: number }

function axisLimit(viewport: number, rendered: number): number {
  const margin = 0.5 * Math.min(viewport, rendered);
  return Math.max(0, (rendered - viewport) / 2) + margin;
}

export function clampView(view: MarkupView, bounds: MarkupBounds): MarkupView {
  view.s = Math.max(1, Math.min(4, view.s));
  const rendered = bounds.sheet * view.s;
  const bx = axisLimit(bounds.width, rendered);
  const by = axisLimit(bounds.height, rendered);
  view.x = (bx > 0 ? Math.max(-bx, Math.min(bx, view.x)) : 0) || 0;
  view.y = (by > 0 ? Math.max(-by, Math.min(by, view.y)) : 0) || 0;
  return view;
}

/** Anchor coordinates are relative to the stage center, in CSS pixels. */
export function zoomAt(view: MarkupView, factor: number, x: number, y: number, bounds: MarkupBounds) {
  const s = Math.max(1, Math.min(4, view.s * factor)), ratio = s / view.s;
  view.x = x - (x - view.x) * ratio;
  view.y = y - (y - view.y) * ratio;
  view.s = s;
  return clampView(view, bounds);
}

export function wheelZoom(deltaY: number, deltaMode: number, ctrlKey: boolean, height: number) {
  const delta = deltaY * (deltaMode === 1 ? 16 : deltaMode === 2 ? height : 1);
  return Math.exp(Math.max(-.3, Math.min(.3, -delta * (ctrlKey ? .01 : .002))));
}

export function gestureZoom(scale: number, previous: number) {
  return Number.isFinite(scale) && scale > 0 && Number.isFinite(previous) && previous > 0 ? scale / previous : 1;
}
